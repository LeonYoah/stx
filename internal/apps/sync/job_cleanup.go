/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
)

const (
	JobCleanupModeInherit = "inherit"
	JobCleanupModeCustom  = "custom"
	JobCleanupModeNever   = "never"

	jobCleanupDefinitionKey  = "job_cleanup"
	jobCleanupInterval       = time.Hour
	jobCleanupInitialDelay   = 5 * time.Minute
	jobCleanupScheduledLimit = 500
	jobCleanupManualLimit    = 5000

	jobCleanupSetOperationID  = "sync.job-cleanup.set"
	jobCleanupRunOperationID  = "sync.job-cleanup.run"
	jobCleanupSetImpact       = "修改作业实例清理设置会改变后续自动清理作业历史的保留策略；开启后已结束的作业实例会按保留规则被永久删除。"
	jobCleanupRunImpact       = "立即按当前清理规则永久删除已结束作业实例的数据库记录；运行中的作业会被跳过，不删除 Agent 本地日志。"
	jobCleanupDeleteChunk     = 200
	jobCleanupScanPage        = 500
	defaultJobCleanupMinKeep  = 10
	maxJobCleanupRetentionDay = 3650
	maxJobCleanupInstances    = 100000

	JobCleanupReasonSuccess      = "success"
	JobCleanupReasonCanceled     = "canceled"
	JobCleanupReasonFailed       = "failed"
	JobCleanupReasonPreview      = "preview"
	JobCleanupReasonMaxInstances = "max_instances"
)

var (
	ErrInvalidJobCleanupRequest   = errors.New("sync: invalid job cleanup request")
	ErrJobCleanupPermissionDenied = errors.New("sync: job cleanup requires administrator")
	ErrJobCleanupRunning          = errors.New("sync: job cleanup is already running")
)

var jobCleanupRunning atomic.Bool

// JobCleanupSettings 三个维度：时间（RetentionDays 通用天数，状态天数为 nil 时跟随它）、状态（按状态覆盖天数）、
// 数量（MaxInstancesPerTask 上限）；MinKeepPerTask 保证时间规则不会清空任务的最近 K 条历史。
// JobCleanupSettings has three dimensions: time (RetentionDays, used by any status whose own days are nil),
// status (per-status day overrides) and count (MaxInstancesPerTask); MinKeepPerTask stops the time rule from
// emptying a task's newest K instances.
type JobCleanupSettings struct {
	ID                    uint       `json:"-" gorm:"primaryKey;autoIncrement"`
	Enabled               bool       `json:"enabled" gorm:"not null;default:false"`
	RetentionDays         int        `json:"retention_days" gorm:"not null;default:0"`
	SuccessRetentionDays  *int       `json:"success_retention_days"`
	CanceledRetentionDays *int       `json:"canceled_retention_days"`
	FailedRetentionDays   *int       `json:"failed_retention_days"`
	PreviewRetentionDays  int        `json:"preview_retention_days" gorm:"not null;default:0"`
	MaxInstancesPerTask   int        `json:"max_instances_per_task" gorm:"not null;default:0"`
	MinKeepPerTask        int        `json:"min_keep_per_task" gorm:"not null;default:0"`
	FollowDefaultDays     bool       `json:"follow_default_days" gorm:"not null;default:false"`
	DefaultDays           int        `json:"default_days" gorm:"-"`
	LastRunAt             *time.Time `json:"last_run_at,omitempty"`
	LastRunDeleted        int        `json:"last_run_deleted" gorm:"not null;default:0"`
	UpdatedAt             time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (JobCleanupSettings) TableName() string {
	return "sync_job_cleanup_settings"
}

func defaultJobCleanupSettings() *JobCleanupSettings {
	return &JobCleanupSettings{
		RetentionDays:        30,
		PreviewRetentionDays: 1,
		MinKeepPerTask:       defaultJobCleanupMinKeep,
	}
}

// UpdateJobCleanupSettingsRequest 整体替换设置；状态天数传 null 表示跟随 retention_days。
// UpdateJobCleanupSettingsRequest replaces the settings as a whole; a null status day field follows retention_days.
type UpdateJobCleanupSettingsRequest struct {
	Enabled               *bool `json:"enabled"`
	RetentionDays         *int  `json:"retention_days"`
	SuccessRetentionDays  *int  `json:"success_retention_days"`
	CanceledRetentionDays *int  `json:"canceled_retention_days"`
	FailedRetentionDays   *int  `json:"failed_retention_days"`
	PreviewRetentionDays  *int  `json:"preview_retention_days"`
	MaxInstancesPerTask   *int  `json:"max_instances_per_task"`
	MinKeepPerTask        *int  `json:"min_keep_per_task"`
	FollowDefaultDays     *bool `json:"follow_default_days"`
}

type RunJobCleanupRequest struct {
	DryRun bool `json:"dry_run"`
}

type JobCleanupRunResult struct {
	DryRun    bool           `json:"dry_run"`
	Matched   int            `json:"matched"`
	Deleted   int            `json:"deleted"`
	Truncated bool           `json:"truncated"`
	ByReason  map[string]int `json:"by_reason"`
}

type JobCleanupSettingsResponse struct {
	ErrorMsg string              `json:"error_msg,omitempty"`
	Data     *JobCleanupSettings `json:"data,omitempty"`
}

type JobCleanupRunResponse struct {
	ErrorMsg string               `json:"error_msg,omitempty"`
	Data     *JobCleanupRunResult `json:"data,omitempty"`
}

// jobCleanupPolicy 保存已解析的生效天数：状态覆盖优先，缺省时取通用天数。
// jobCleanupPolicy holds resolved effective days: a status override wins, otherwise the general days apply.
type jobCleanupPolicy struct {
	SuccessRetentionDays  int
	CanceledRetentionDays int
	FailedRetentionDays   int
	MaxInstancesPerTask   int
	MinKeepPerTask        int
}

func (p jobCleanupPolicy) key() string {
	return fmt.Sprintf("%d/%d/%d/%d", p.SuccessRetentionDays, p.CanceledRetentionDays, p.FailedRetentionDays, p.MinKeepPerTask)
}

func effectiveJobCleanupDays(override *int, general int) int {
	if override != nil {
		return *override
	}
	return general
}

func globalJobCleanupPolicy(settings *JobCleanupSettings) jobCleanupPolicy {
	return jobCleanupPolicy{
		SuccessRetentionDays:  effectiveJobCleanupDays(settings.SuccessRetentionDays, settings.RetentionDays),
		CanceledRetentionDays: effectiveJobCleanupDays(settings.CanceledRetentionDays, settings.RetentionDays),
		FailedRetentionDays:   effectiveJobCleanupDays(settings.FailedRetentionDays, settings.RetentionDays),
		MaxInstancesPerTask:   settings.MaxInstancesPerTask,
		MinKeepPerTask:        settings.MinKeepPerTask,
	}
}

func jobCleanupInt(raw interface{}) int {
	switch value := raw.(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case json.Number:
		parsed, _ := value.Int64()
		return int(parsed)
	default:
		return 0
	}
}

func clampJobCleanupValue(value, max int) int {
	if value < 0 {
		return 0
	}
	if value > max {
		return max
	}
	return value
}

func parseTaskJobCleanup(definition JSONMap) (string, jobCleanupPolicy) {
	raw, ok := definition[jobCleanupDefinitionKey].(map[string]interface{})
	if !ok {
		return JobCleanupModeInherit, jobCleanupPolicy{}
	}
	mode, _ := raw["mode"].(string)
	switch strings.TrimSpace(mode) {
	case JobCleanupModeNever:
		return JobCleanupModeNever, jobCleanupPolicy{}
	case JobCleanupModeCustom:
		general := clampJobCleanupValue(jobCleanupInt(raw["retention_days"]), maxJobCleanupRetentionDay)
		statusDays := func(key string) int {
			value, ok := raw[key]
			if !ok || value == nil {
				return general
			}
			return clampJobCleanupValue(jobCleanupInt(value), maxJobCleanupRetentionDay)
		}
		// 缺少 min_keep_per_task 时按默认值保底，避免旧配置被时间规则清空历史。
		// A missing min_keep_per_task falls back to the default so older configs never lose all history to the time rule.
		minKeep := defaultJobCleanupMinKeep
		if value, ok := raw["min_keep_per_task"]; ok && value != nil {
			minKeep = clampJobCleanupValue(jobCleanupInt(value), maxJobCleanupInstances)
		}
		maxInstances := clampJobCleanupValue(jobCleanupInt(raw["max_instances_per_task"]), maxJobCleanupInstances)
		// 任务定义保存时不校验清理规则；最少保留大于数量上限时以最少保留为准，数量规则不会删到保底以下。
		// Task definitions are saved without validating cleanup rules; when the minimum exceeds the cap the minimum
		// wins, so the count rule never deletes below it.
		if maxInstances > 0 && minKeep > maxInstances {
			maxInstances = minKeep
		}
		return JobCleanupModeCustom, jobCleanupPolicy{
			SuccessRetentionDays:  statusDays("success_retention_days"),
			CanceledRetentionDays: statusDays("canceled_retention_days"),
			FailedRetentionDays:   statusDays("failed_retention_days"),
			MaxInstancesPerTask:   maxInstances,
			MinKeepPerTask:        minKeep,
		}
	default:
		return JobCleanupModeInherit, jobCleanupPolicy{}
	}
}

func (r *Repository) GetJobCleanupSettings(ctx context.Context) (*JobCleanupSettings, error) {
	var row JobCleanupSettings
	err := r.db.WithContext(ctx).Order("id ASC").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return defaultJobCleanupSettings(), nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) SaveJobCleanupSettings(ctx context.Context, row *JobCleanupSettings) error {
	return r.db.WithContext(ctx).Save(row).Error
}

type jobCleanupCandidate struct {
	job    *JobInstance
	reason string
}

type jobCleanupCollector struct {
	repo      *Repository
	now       time.Time
	limit     int
	seen      map[uint]struct{}
	items     []jobCleanupCandidate
	capped    bool
	protected map[uint]map[uint]struct{}
}

func (c *jobCleanupCollector) remaining() int {
	return c.limit - len(c.items)
}

func (c *jobCleanupCollector) add(jobs []*JobInstance, reason string) {
	for _, job := range jobs {
		if _, ok := c.seen[job.ID]; ok {
			continue
		}
		if c.remaining() <= 0 {
			c.capped = true
			return
		}
		c.seen[job.ID] = struct{}{}
		c.items = append(c.items, jobCleanupCandidate{job: job, reason: reason})
	}
}

func (c *jobCleanupCollector) baseQuery(ctx context.Context) *gorm.DB {
	return c.repo.db.WithContext(ctx).Model(&JobInstance{}).
		Select("id", "task_id", "cluster_id", "engine_job_id", "status", "run_type").
		Where("status IN ?", []JobStatus{JobStatusSuccess, JobStatusSavepointDone, JobStatusFailed, JobStatusCanceled})
}

// protectedIDs 返回任务最近 keep 条已结束非预览实例，时间规则不删除它们。
// protectedIDs returns a task's newest keep finished non-preview instances, which the time rule never deletes.
func (c *jobCleanupCollector) protectedIDs(ctx context.Context, taskID uint, keep int) (map[uint]struct{}, error) {
	if ids, ok := c.protected[taskID]; ok {
		return ids, nil
	}
	var newest []uint
	if err := c.baseQuery(ctx).Where("task_id = ? AND run_type <> ?", taskID, RunTypePreview).
		Order("id DESC").Limit(keep).Pluck("id", &newest).Error; err != nil {
		return nil, err
	}
	ids := make(map[uint]struct{}, len(newest))
	for _, id := range newest {
		ids[id] = struct{}{}
	}
	if c.protected == nil {
		c.protected = map[uint]map[uint]struct{}{}
	}
	c.protected[taskID] = ids
	return ids, nil
}

func (c *jobCleanupCollector) collectExpired(ctx context.Context, scope func(*gorm.DB) *gorm.DB, statuses []JobStatus, days, minKeep int, reason string) error {
	if days <= 0 {
		return nil
	}
	cutoff := c.now.Add(-time.Duration(days) * 24 * time.Hour)
	var lastID uint
	for {
		if c.remaining() <= 0 {
			c.capped = true
			return nil
		}
		var jobs []*JobInstance
		err := scope(c.baseQuery(ctx)).
			Where("status IN ?", statuses).
			Where("COALESCE(finished_at, updated_at) < ?", cutoff).
			Where("id > ?", lastID).
			Order("id ASC").Limit(jobCleanupScanPage).Find(&jobs).Error
		if err != nil {
			return err
		}
		eligible := make([]*JobInstance, 0, len(jobs))
		for _, job := range jobs {
			lastID = job.ID
			// task_id 为 0 的外部作业不属于任何任务，不适用每任务保底。
			// External jobs with task_id 0 belong to no task, so the per-task minimum does not apply.
			if minKeep > 0 && job.TaskID > 0 {
				keep, err := c.protectedIDs(ctx, job.TaskID, minKeep)
				if err != nil {
					return err
				}
				if _, ok := keep[job.ID]; ok {
					continue
				}
			}
			eligible = append(eligible, job)
		}
		c.add(eligible, reason)
		if c.capped || len(jobs) < jobCleanupScanPage {
			return nil
		}
	}
}

func (c *jobCleanupCollector) collectPolicy(ctx context.Context, scope func(*gorm.DB) *gorm.DB, policy jobCleanupPolicy) error {
	nonPreview := func(db *gorm.DB) *gorm.DB { return scope(db).Where("run_type <> ?", RunTypePreview) }
	if err := c.collectExpired(ctx, nonPreview, []JobStatus{JobStatusSuccess, JobStatusSavepointDone}, policy.SuccessRetentionDays, policy.MinKeepPerTask, JobCleanupReasonSuccess); err != nil {
		return err
	}
	if err := c.collectExpired(ctx, nonPreview, []JobStatus{JobStatusCanceled}, policy.CanceledRetentionDays, policy.MinKeepPerTask, JobCleanupReasonCanceled); err != nil {
		return err
	}
	return c.collectExpired(ctx, nonPreview, []JobStatus{JobStatusFailed}, policy.FailedRetentionDays, policy.MinKeepPerTask, JobCleanupReasonFailed)
}

func (s *Service) collectJobCleanupCandidates(ctx context.Context, settings *JobCleanupSettings, limit int, now time.Time) (*jobCleanupCollector, error) {
	collector := &jobCleanupCollector{repo: s.repo, now: now, limit: limit, seen: map[uint]struct{}{}}
	tasks, err := s.repo.ListAllTasks(ctx)
	if err != nil {
		return nil, err
	}
	global := globalJobCleanupPolicy(settings)
	excluded := []uint{}
	neverIDs := []uint{}
	customGroups := map[string][]uint{}
	customPolicies := map[string]jobCleanupPolicy{}
	maxByTask := map[uint]int{}
	for _, task := range tasks {
		if task == nil || task.NodeType != TaskNodeTypeFile {
			continue
		}
		mode, policy := parseTaskJobCleanup(task.Definition)
		switch mode {
		case JobCleanupModeNever:
			excluded = append(excluded, task.ID)
			neverIDs = append(neverIDs, task.ID)
		case JobCleanupModeCustom:
			excluded = append(excluded, task.ID)
			customGroups[policy.key()] = append(customGroups[policy.key()], task.ID)
			customPolicies[policy.key()] = policy
			if policy.MaxInstancesPerTask > 0 {
				maxByTask[task.ID] = policy.MaxInstancesPerTask
			}
		default:
			if settings.Enabled && global.MaxInstancesPerTask > 0 {
				maxByTask[task.ID] = global.MaxInstancesPerTask
			}
		}
	}

	customKeys := make([]string, 0, len(customGroups))
	for key := range customGroups {
		customKeys = append(customKeys, key)
	}
	sort.Strings(customKeys)
	for _, key := range customKeys {
		ids := customGroups[key]
		scope := func(db *gorm.DB) *gorm.DB { return db.Where("task_id IN ?", ids) }
		if err := collector.collectPolicy(ctx, scope, customPolicies[key]); err != nil {
			return nil, err
		}
	}
	if settings.Enabled {
		inherit := func(db *gorm.DB) *gorm.DB {
			if len(excluded) == 0 {
				return db
			}
			return db.Where("task_id NOT IN ?", excluded)
		}
		if err := collector.collectPolicy(ctx, inherit, global); err != nil {
			return nil, err
		}
		preview := func(db *gorm.DB) *gorm.DB {
			db = db.Where("run_type = ?", RunTypePreview)
			if len(neverIDs) == 0 {
				return db
			}
			return db.Where("task_id NOT IN ?", neverIDs)
		}
		if err := collector.collectExpired(ctx, preview, []JobStatus{JobStatusSuccess, JobStatusSavepointDone, JobStatusFailed, JobStatusCanceled}, settings.PreviewRetentionDays, 0, JobCleanupReasonPreview); err != nil {
			return nil, err
		}
	}
	if len(maxByTask) > 0 && collector.remaining() > 0 {
		if err := s.collectOverflowInstances(ctx, collector, maxByTask); err != nil {
			return nil, err
		}
	}
	return collector, nil
}

func (s *Service) collectOverflowInstances(ctx context.Context, collector *jobCleanupCollector, maxByTask map[uint]int) error {
	type taskCount struct {
		TaskID uint
		Total  int
	}
	var counts []taskCount
	err := s.repo.db.WithContext(ctx).Model(&JobInstance{}).
		Select("task_id, COUNT(*) AS total").
		Where("run_type <> ?", RunTypePreview).
		Group("task_id").Scan(&counts).Error
	if err != nil {
		return err
	}
	for _, count := range counts {
		keep, ok := maxByTask[count.TaskID]
		if !ok || count.Total <= keep {
			continue
		}
		if collector.remaining() <= 0 {
			collector.capped = true
			return nil
		}
		var newest []uint
		if err := s.repo.db.WithContext(ctx).Model(&JobInstance{}).
			Where("task_id = ? AND run_type <> ?", count.TaskID, RunTypePreview).
			Order("id DESC").Limit(keep).Pluck("id", &newest).Error; err != nil {
			return err
		}
		query := collector.baseQuery(ctx).Where("task_id = ? AND run_type <> ?", count.TaskID, RunTypePreview)
		if len(newest) > 0 {
			query = query.Where("id NOT IN ?", newest)
		}
		var jobs []*JobInstance
		if err := query.Order("id ASC").Limit(collector.remaining() + 1).Find(&jobs).Error; err != nil {
			return err
		}
		collector.add(jobs, JobCleanupReasonMaxInstances)
	}
	return nil
}

func (s *Service) SetDefaultRetentionDaysProvider(provider func(context.Context) (int, error)) {
	s.defaultRetentionDays = provider
}

func (s *Service) loadJobCleanupSettings(ctx context.Context) (*JobCleanupSettings, error) {
	settings, err := s.repo.GetJobCleanupSettings(ctx)
	if err != nil || s.defaultRetentionDays == nil {
		return settings, err
	}
	days, err := s.defaultRetentionDays(ctx)
	if err != nil {
		return nil, err
	}
	settings.DefaultDays = days
	if settings.FollowDefaultDays {
		settings.RetentionDays = days
	}
	return settings, nil
}

func (s *Service) GetJobCleanupSettings(ctx context.Context) (*JobCleanupSettings, error) {
	return s.loadJobCleanupSettings(ctx)
}

func (s *Service) GetJobCleanupSettingsForActor(ctx context.Context, actor executionapp.Actor) (*JobCleanupSettings, error) {
	if !actor.IsAdmin {
		return nil, ErrJobCleanupPermissionDenied
	}
	return s.loadJobCleanupSettings(ctx)
}

func validateJobCleanupRequest(req *UpdateJobCleanupSettingsRequest) error {
	if req == nil || req.Enabled == nil || req.RetentionDays == nil || req.PreviewRetentionDays == nil ||
		req.MaxInstancesPerTask == nil || req.MinKeepPerTask == nil {
		return fmt.Errorf("%w: enabled, retention_days, preview_retention_days, max_instances_per_task and min_keep_per_task are required", ErrInvalidJobCleanupRequest)
	}
	days := map[string]*int{
		"retention_days":          req.RetentionDays,
		"success_retention_days":  req.SuccessRetentionDays,
		"canceled_retention_days": req.CanceledRetentionDays,
		"failed_retention_days":   req.FailedRetentionDays,
		"preview_retention_days":  req.PreviewRetentionDays,
	}
	for name, value := range days {
		if value != nil && (*value < 0 || *value > maxJobCleanupRetentionDay) {
			return fmt.Errorf("%w: %s must be between 0 and %d", ErrInvalidJobCleanupRequest, name, maxJobCleanupRetentionDay)
		}
	}
	for name, value := range map[string]int{"max_instances_per_task": *req.MaxInstancesPerTask, "min_keep_per_task": *req.MinKeepPerTask} {
		if value < 0 || value > maxJobCleanupInstances {
			return fmt.Errorf("%w: %s must be between 0 and %d", ErrInvalidJobCleanupRequest, name, maxJobCleanupInstances)
		}
	}
	if *req.MaxInstancesPerTask > 0 && *req.MinKeepPerTask > *req.MaxInstancesPerTask {
		return fmt.Errorf("%w: min_keep_per_task must not exceed max_instances_per_task", ErrInvalidJobCleanupRequest)
	}
	return nil
}

func (s *Service) SaveJobCleanupSettingsForActor(ctx context.Context, actor executionapp.Actor, req *UpdateJobCleanupSettingsRequest) (*JobCleanupSettings, *JobCleanupSettings, error) {
	if !actor.IsAdmin {
		return nil, nil, ErrJobCleanupPermissionDenied
	}
	if err := validateJobCleanupRequest(req); err != nil {
		return nil, nil, err
	}
	row, err := s.repo.GetJobCleanupSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	before := *row
	row.Enabled = *req.Enabled
	row.RetentionDays = *req.RetentionDays
	row.SuccessRetentionDays = req.SuccessRetentionDays
	row.CanceledRetentionDays = req.CanceledRetentionDays
	row.FailedRetentionDays = req.FailedRetentionDays
	row.PreviewRetentionDays = *req.PreviewRetentionDays
	row.MaxInstancesPerTask = *req.MaxInstancesPerTask
	row.MinKeepPerTask = *req.MinKeepPerTask
	if req.FollowDefaultDays != nil {
		row.FollowDefaultDays = *req.FollowDefaultDays
	}
	if err := s.repo.SaveJobCleanupSettings(ctx, row); err != nil {
		return nil, nil, err
	}
	return &before, row, nil
}

func (s *Service) RunJobCleanupForActor(ctx context.Context, actor executionapp.Actor, dryRun bool) (*JobCleanupRunResult, error) {
	if !actor.IsAdmin {
		return nil, ErrJobCleanupPermissionDenied
	}
	return s.runJobCleanup(ctx, dryRun, jobCleanupManualLimit)
}

func (s *Service) runJobCleanup(ctx context.Context, dryRun bool, limit int) (*JobCleanupRunResult, error) {
	if !dryRun {
		if !jobCleanupRunning.CompareAndSwap(false, true) {
			return nil, ErrJobCleanupRunning
		}
		defer jobCleanupRunning.Store(false)
	}
	settings, err := s.loadJobCleanupSettings(ctx)
	if err != nil {
		return nil, err
	}
	collector, err := s.collectJobCleanupCandidates(ctx, settings, limit, time.Now())
	if err != nil {
		return nil, err
	}
	result := &JobCleanupRunResult{DryRun: dryRun, Matched: len(collector.items), Truncated: collector.capped, ByReason: map[string]int{}}
	for _, item := range collector.items {
		result.ByReason[item.reason]++
	}
	if dryRun || len(collector.items) == 0 {
		return result, nil
	}
	jobs := make([]*JobInstance, 0, len(collector.items))
	for _, item := range collector.items {
		jobs = append(jobs, item.job)
	}
	for start := 0; start < len(jobs); start += jobCleanupDeleteChunk {
		end := start + jobCleanupDeleteChunk
		if end > len(jobs) {
			end = len(jobs)
		}
		if err := s.repo.DeleteJobInstancesCascade(ctx, jobs[start:end], time.Now()); err != nil {
			logger.WarnF(ctx, "[Sync] job cleanup delete failed: %v", err)
			break
		}
		for _, job := range jobs[start:end] {
			s.forgetCDCDelayJob(job.ID)
		}
		result.Deleted += end - start
	}
	now := time.Now().UTC()
	settings.LastRunAt = &now
	settings.LastRunDeleted = result.Deleted
	if settings.ID != 0 {
		if err := s.repo.db.WithContext(ctx).Model(&JobCleanupSettings{}).Where("id = ?", settings.ID).
			Updates(map[string]interface{}{"last_run_at": now, "last_run_deleted": result.Deleted}).Error; err != nil {
			logger.WarnF(ctx, "[Sync] record job cleanup run failed: %v", err)
		}
	}
	return result, nil
}

func (s *Service) StartJobCleanupRuntime(ctx context.Context) {
	go func() {
		timer := time.NewTimer(jobCleanupInitialDelay)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				result, err := s.runJobCleanup(ctx, false, jobCleanupScheduledLimit)
				if err != nil && !errors.Is(err, ErrJobCleanupRunning) {
					logger.WarnF(ctx, "[Sync] scheduled job cleanup failed: %v", err)
				} else if result != nil && result.Deleted > 0 {
					logger.InfoF(ctx, "[Sync] scheduled job cleanup deleted %d job instances", result.Deleted)
				}
				timer.Reset(jobCleanupInterval)
			}
		}
	}()
}

// GetJobCleanupSettings 处理 GET /api/v1/sync/job-cleanup-settings。
// GetJobCleanupSettings handles GET /api/v1/sync/job-cleanup-settings.
// @Summary 获取作业实例自动清理设置
// @Tags Sync
// @Produce json
// @Success 200 {object} JobCleanupSettingsResponse
// @Router /api/v1/sync/job-cleanup-settings [get]
func (h *Handler) GetJobCleanupSettings(c *gin.Context) {
	data, err := h.service.GetJobCleanupSettingsForActor(c.Request.Context(), currentExecutionActor(c))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobCleanupSettingsResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobCleanupSettingsResponse{Data: data})
}

// PutJobCleanupSettings 处理 PUT /api/v1/sync/job-cleanup-settings。
// PutJobCleanupSettings handles PUT /api/v1/sync/job-cleanup-settings.
// @Summary 更新作业实例自动清理设置
// @Tags Sync
// @Accept json
// @Produce json
// @Param request body UpdateJobCleanupSettingsRequest true "清理设置"
// @Success 200 {object} JobCleanupSettingsResponse
// @Failure 400 {object} JobCleanupSettingsResponse
// @Router /api/v1/sync/job-cleanup-settings [put]
func (h *Handler) PutJobCleanupSettings(c *gin.Context) {
	var req UpdateJobCleanupSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, JobCleanupSettingsResponse{ErrorMsg: err.Error()})
		return
	}
	actor := currentExecutionActor(c)
	if !actor.IsAdmin {
		c.JSON(http.StatusForbidden, JobCleanupSettingsResponse{ErrorMsg: ErrJobCleanupPermissionDenied.Error()})
		return
	}
	item, reused, err := h.beginSyncSynchronousWrite(c, actor, jobCleanupSetOperationID, "", executionapp.RiskLevelR1, jobCleanupSetImpact, req)
	if err != nil {
		executionapp.WriteError(c, err)
		return
	}
	if reused {
		data, getErr := h.service.GetJobCleanupSettings(c.Request.Context())
		if getErr != nil {
			c.JSON(h.getStatusCodeForError(getErr), JobCleanupSettingsResponse{ErrorMsg: getErr.Error()})
			return
		}
		c.JSON(http.StatusOK, JobCleanupSettingsResponse{Data: data})
		return
	}
	before, after, err := h.service.SaveJobCleanupSettingsForActor(c.Request.Context(), actor, &req)
	h.finishSyncSynchronousWrite(c, item, "", err)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobCleanupSettingsResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "sync_job_cleanup_settings", "", "", audit.AuditDetails{
			"operation_id": jobCleanupSetOperationID,
			"before":       before,
			"after":        after,
		})
	c.JSON(http.StatusOK, JobCleanupSettingsResponse{Data: after})
}

// RunJobCleanup 处理 POST /api/v1/sync/job-cleanup/run。
// RunJobCleanup handles POST /api/v1/sync/job-cleanup/run.
// @Summary 立即执行或试算作业实例清理
// @Tags Sync
// @Accept json
// @Produce json
// @Param request body RunJobCleanupRequest true "dry_run=true 时只试算"
// @Success 200 {object} JobCleanupRunResponse
// @Failure 400 {object} JobCleanupRunResponse
// @Router /api/v1/sync/job-cleanup/run [post]
func (h *Handler) RunJobCleanup(c *gin.Context) {
	var req RunJobCleanupRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, JobCleanupRunResponse{ErrorMsg: err.Error()})
		return
	}
	actor := currentExecutionActor(c)
	if !actor.IsAdmin {
		c.JSON(http.StatusForbidden, JobCleanupRunResponse{ErrorMsg: ErrJobCleanupPermissionDenied.Error()})
		return
	}
	var item *executionapp.Execution
	if !req.DryRun {
		var reused bool
		var err error
		item, reused, err = h.beginSyncSynchronousWrite(c, actor, jobCleanupRunOperationID, "", executionapp.RiskLevelR1, jobCleanupRunImpact, req)
		if err != nil {
			executionapp.WriteError(c, err)
			return
		}
		if reused {
			c.JSON(http.StatusOK, JobCleanupRunResponse{Data: &JobCleanupRunResult{ByReason: map[string]int{}}})
			return
		}
	}
	result, err := h.service.RunJobCleanupForActor(c.Request.Context(), actor, req.DryRun)
	h.finishSyncSynchronousWrite(c, item, "", err)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobCleanupRunResponse{ErrorMsg: err.Error()})
		return
	}
	if !req.DryRun {
		_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
			"delete", "sync_job", "", "", audit.AuditDetails{
				"operation_id": jobCleanupRunOperationID,
				"deleted":      result.Deleted,
				"by_reason":    result.ByReason,
			})
	}
	c.JSON(http.StatusOK, JobCleanupRunResponse{Data: result})
}
