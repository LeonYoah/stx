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
	"fmt"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/schedulex"
	"go.uber.org/zap"
)

const (
	scheduleTriggerSource = "schedule"
	dolphinTriggerSource  = "dolphin"
)

type taskScheduleConfig struct {
	Enabled  bool
	CronExpr string
	Timezone string
}

func parseTaskSchedule(definition JSONMap) (*taskScheduleConfig, error) {
	cfg := &taskScheduleConfig{Enabled: false, Timezone: schedulex.NormalizeTimezone("")}
	if len(definition) == 0 {
		return cfg, nil
	}
	var raw map[string]interface{}
	switch value := definition["schedule"].(type) {
	case JSONMap:
		raw = map[string]interface{}(value)
	case map[string]interface{}:
		raw = value
	}
	if len(raw) == 0 {
		return cfg, nil
	}
	if value, ok := raw["enabled"].(bool); ok {
		cfg.Enabled = value
	}
	cfg.CronExpr = strings.TrimSpace(stringValue(raw, "cron_expr", "cron", "expression"))
	if tz := strings.TrimSpace(stringValue(raw, "timezone", "time_zone")); tz != "" {
		cfg.Timezone = tz
	}
	if err := validateTaskScheduleConfig(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func validateTaskScheduleConfig(cfg *taskScheduleConfig) error {
	if cfg == nil {
		return nil
	}
	if strings.TrimSpace(cfg.Timezone) == "" {
		cfg.Timezone = schedulex.NormalizeTimezone("")
	}
	if _, err := time.LoadLocation(cfg.Timezone); err != nil {
		return fmt.Errorf("%w: invalid timezone %q", ErrInvalidTaskSchedule, cfg.Timezone)
	}
	if !cfg.Enabled {
		if strings.TrimSpace(cfg.CronExpr) == "" {
			return nil
		}
		if err := schedulex.Validate(cfg.CronExpr); err != nil {
			return fmt.Errorf("%w: invalid cron expression: %v", ErrInvalidTaskSchedule, err)
		}
		return nil
	}
	if strings.TrimSpace(cfg.CronExpr) == "" {
		return fmt.Errorf("%w: cron expression is required when schedule is enabled", ErrInvalidTaskSchedule)
	}
	if err := schedulex.Validate(cfg.CronExpr); err != nil {
		return fmt.Errorf("%w: invalid cron expression: %v", ErrInvalidTaskSchedule, err)
	}
	return nil
}

func (cfg *taskScheduleConfig) matches(now time.Time) (bool, time.Time, time.Time, error) {
	if cfg == nil || !cfg.Enabled {
		return false, time.Time{}, time.Time{}, nil
	}
	return schedulex.MatchMinuteWindow(cfg.CronExpr, now, cfg.Timezone)
}

func (s *Service) rejectEnabledScheduleWhenBound(ctx context.Context, taskID uint, definition JSONMap) error {
	binding, err := s.repo.GetSchedulerBindingByTaskID(ctx, taskID)
	if err != nil {
		return err
	}
	if binding == nil {
		return nil
	}
	cfg, err := parseTaskSchedule(definition)
	if err != nil {
		return err
	}
	if cfg != nil && cfg.Enabled {
		return ErrScheduleLockedByDolphin
	}
	return nil
}

func (s *Service) disableTaskBuiltinSchedule(ctx context.Context, taskID uint) error {
	task, err := s.repo.GetTaskByID(ctx, taskID)
	if err != nil {
		return err
	}
	definition := cloneJSONMap(task.Definition)
	if definition == nil {
		definition = JSONMap{}
	}
	raw := map[string]interface{}{}
	switch value := definition["schedule"].(type) {
	case JSONMap:
		raw = map[string]interface{}(value)
	case map[string]interface{}:
		raw = value
	}
	raw["enabled"] = false
	definition["schedule"] = raw
	task.Definition = definition
	return s.repo.UpdateTask(ctx, task)
}

func validateTaskDefinition(definition JSONMap) error {
	if err := validateVariableKeyConflicts(extractDefinitionVariables(definition, "custom_variables")); err != nil {
		return err
	}
	if err := validateTaskTimeouts(definition); err != nil {
		return err
	}
	if _, err := parseTaskSchedule(definition); err != nil {
		return err
	}
	return validateDefinitionAccessLevel(definition)
}

func validateDefinitionAccessLevel(definition JSONMap) error {
	if definition == nil {
		return nil
	}
	raw, exists := definition["access_level"]
	if !exists || raw == nil {
		return nil
	}
	s, ok := raw.(string)
	if !ok {
		return ErrInvalidTaskAccessLevel
	}
	if strings.TrimSpace(s) == "" {
		return nil
	}
	_, err := normalizeTaskAccessLevel(s)
	return err
}

func triggerSourceForRunType(runType RunType) string {
	switch runType {
	case RunTypeSchedule:
		return scheduleTriggerSource
	default:
		return "manual"
	}
}

func triggerSourceForSubmit(runType RunType, opts *SubmitOptions) string {
	if _, _, ok := parseDolphinExternalRef(opts.externalRef()); ok {
		return dolphinTriggerSource
	}
	return triggerSourceForRunType(runType)
}

func (s *Service) recordFailedDolphinSubmit(ctx context.Context, instance *JobInstance, submitErr error) {
	if s == nil || s.repo == nil || instance == nil || submitErr == nil {
		return
	}
	if _, _, ok := parseDolphinExternalRef(instance.ExternalRef); !ok {
		return
	}
	now := time.Now()
	instance.Status = JobStatusFailed
	instance.FinishedAt = &now
	instance.ErrorMessage = submitErr.Error()
	if instance.SubmitSpec == nil {
		instance.SubmitSpec = JSONMap{}
	}
	instance.SubmitSpec["engine_error"] = submitErr.Error()
	_ = s.repo.CreateJobInstance(ctx, instance)
}

func (s *Service) taskFromCurrentPublishedVersion(ctx context.Context, task *Task) (*Task, error) {
	if task == nil || task.CurrentVersion <= 0 {
		return nil, ErrTaskNotPublished
	}
	version, err := s.repo.GetTaskVersionByVersion(ctx, task.ID, task.CurrentVersion)
	if err != nil {
		return nil, err
	}
	if version.Draft {
		return nil, ErrTaskNotPublished
	}
	snapshot := taskFromVersionSnapshot(task, version)
	if snapshot == nil {
		return nil, ErrTaskNotPublished
	}
	return snapshot, nil
}

func taskFromVersionSnapshot(task *Task, version *TaskVersion) *Task {
	if task == nil || version == nil {
		return nil
	}
	return &Task{
		ID:             task.ID,
		ParentID:       task.ParentID,
		NodeType:       task.NodeType,
		Name:           version.NameSnapshot,
		Description:    version.DescriptionSnapshot,
		ClusterID:      version.ClusterIDSnapshot,
		EngineVersion:  version.EngineVersionSnapshot,
		Mode:           version.ModeSnapshot,
		Status:         TaskStatusPublished,
		ContentFormat:  version.ContentFormatSnapshot,
		Content:        version.ContentSnapshot,
		JobName:        version.JobNameSnapshot,
		Definition:     cloneJSONMap(version.DefinitionSnapshot),
		SortOrder:      task.SortOrder,
		CurrentVersion: version.Version,
		CreatedBy:      task.CreatedBy,
		CreatedAt:      task.CreatedAt,
		UpdatedAt:      task.UpdatedAt,
	}
}

func (s *Service) StartTaskScheduleRuntime(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				if err := s.triggerScheduledTasks(ctx, now); err != nil {
					logger.Warn(ctx, "sync schedule tick failed", zap.Error(err))
				}
			}
		}
	}()
}

type scheduledTaskCandidate struct {
	task *Task
	cfg  *taskScheduleConfig
}

func (s *Service) triggerScheduledTasks(ctx context.Context, now time.Time) error {
	tasks, err := s.repo.ListAllTaskMetadata(ctx)
	if err != nil {
		return err
	}
	candidates := make([]scheduledTaskCandidate, 0)
	candidateIDs := make([]uint, 0)
	clusterEnvCache := map[uint]string{}
	resolveClusterEnv := func(clusterID uint) string {
		if clusterID == 0 {
			return ""
		}
		if env, ok := clusterEnvCache[clusterID]; ok {
			return env
		}
		env, envErr := s.targetEnvironment(ctx, clusterID)
		if envErr != nil {
			clusterEnvCache[clusterID] = ""
			return ""
		}
		clusterEnvCache[clusterID] = env
		return env
	}
	for _, item := range tasks {
		if item == nil {
			continue
		}
		s.applyTaskDefaults(item)
		if item.NodeType != TaskNodeTypeFile || item.CurrentVersion <= 0 || item.Status != TaskStatusPublished {
			continue
		}
		scheduleDef := item.Definition
		if productionEnvironment(resolveClusterEnv(item.ClusterID)) {
			published, pubErr := s.taskFromCurrentPublishedVersion(ctx, item)
			if pubErr != nil || published == nil {
				continue
			}
			scheduleDef = published.Definition
		}
		cfg, cfgErr := parseTaskSchedule(scheduleDef)
		if cfgErr != nil || cfg == nil || !cfg.Enabled {
			continue
		}
		candidates = append(candidates, scheduledTaskCandidate{task: item, cfg: cfg})
		candidateIDs = append(candidateIDs, item.ID)
	}
	if len(candidates) == 0 {
		return nil
	}
	boundTaskIDs, err := s.repo.ListBoundTaskIDs(ctx, candidateIDs)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		item := candidate.task
		if _, bound := boundTaskIDs[item.ID]; bound {
			continue
		}
		matched, windowStart, windowEnd, err := candidate.cfg.matches(now)
		if err != nil {
			logger.Warn(ctx, "sync schedule match failed", zap.Uint("task_id", item.ID), zap.Error(err))
			continue
		}
		if !matched {
			continue
		}
		exists, err := s.repo.HasScheduledJobInstanceInWindow(ctx, item.ID, windowStart.UTC(), windowEnd.UTC())
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if err := s.submitScheduledTask(ctx, item); err != nil {
			logger.Error(ctx, "sync scheduled task submit failed",
				zap.Uint("task_id", item.ID),
				zap.Uint("cluster_id", item.ClusterID),
				zap.Time("window_start", windowStart),
				zap.Time("window_end", windowEnd),
				zap.Error(err),
			)
		} else {
			logger.Info(ctx, "sync scheduled task submitted",
				zap.Uint("task_id", item.ID),
				zap.Uint("cluster_id", item.ClusterID),
				zap.Time("window_start", windowStart),
				zap.Time("window_end", windowEnd),
			)
		}
	}
	return nil
}

func (s *Service) submitScheduledTask(ctx context.Context, task *Task) error {
	task, err := s.repo.GetTaskByID(ctx, task.ID)
	if err != nil {
		return err
	}
	scheduledTask, err := s.taskFromCurrentPublishedVersion(ctx, task)
	if err != nil {
		return err
	}
	if err := s.requirePublishedProduction(ctx, task, scheduledTask, false); err != nil {
		return err
	}
	if err := validateTaskDefinition(scheduledTask.Definition); err != nil {
		return err
	}
	unlock := s.lockTaskSubmit(scheduledTask.ID)
	defer unlock()
	if err := s.guardSubmitOutcomePending(ctx, scheduledTask.ID); err != nil {
		return err
	}
	if err := s.guardTaskActiveJob(ctx, scheduledTask.ID); err != nil {
		return err
	}
	platformJobID := s.nextJobID()
	if taskExecutionMode(scheduledTask) == "local" {
		body, format, jobName, buildErr := s.buildSubmitPayload(ctx, scheduledTask, buildTaskVariableRuntime(scheduledTask, platformJobID))
		if buildErr != nil {
			return buildErr
		}
		_, err = s.submitLocalTaskInstance(ctx, scheduledTask, 0, RunTypeSchedule, platformJobID, body, format, jobName, nil)
		return err
	}
	_, err = s.submitTaskInstance(ctx, scheduledTask, 0, RunTypeSchedule, platformJobID, false, nil, nil, nil)
	return err
}
