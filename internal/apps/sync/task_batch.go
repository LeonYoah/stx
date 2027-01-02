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
	"sort"
	"strings"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/schedulex"
)

const (
	taskBatchMaxItems      = 500
	taskBatchStartMaxItems = 50
)

type TaskBatchAction string

const (
	TaskBatchActionSetCluster      TaskBatchAction = "set_cluster"
	TaskBatchActionPublish         TaskBatchAction = "publish"
	TaskBatchActionStart           TaskBatchAction = "start"
	TaskBatchActionEnableSchedule  TaskBatchAction = "enable_schedule"
	TaskBatchActionDisableSchedule TaskBatchAction = "disable_schedule"
	TaskBatchActionMove            TaskBatchAction = "move"
	TaskBatchActionDelete          TaskBatchAction = "delete"
)

type TaskBatchRequest struct {
	Action            TaskBatchAction `json:"action" binding:"required"`
	TaskIDs           []uint          `json:"task_ids" binding:"required"`
	DryRun            bool            `json:"dry_run"`
	ClusterID         uint            `json:"cluster_id,omitempty"`
	ParentID          uint            `json:"parent_id,omitempty"`
	Comment           string          `json:"comment,omitempty"`
	ConfirmProduction bool            `json:"confirm_production,omitempty"`
}

type TaskBatchSkippedItem struct {
	ID     uint   `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type TaskBatchFailedItem struct {
	ID      uint   `json:"id"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

type TaskBatchResult struct {
	Action                   TaskBatchAction        `json:"action"`
	DryRun                   bool                   `json:"dry_run"`
	TotalCount               int                    `json:"total_count"`
	EligibleCount            int                    `json:"eligible_count"`
	SucceededCount           int                    `json:"succeeded_count"`
	SkippedCount             int                    `json:"skipped_count"`
	FailedCount              int                    `json:"failed_count"`
	RequiresProdConfirm      bool                   `json:"requires_prod_confirm"`
	ProdClusterNames         []string               `json:"prod_cluster_names"`
	DropK8sOverrideIDs       []uint                 `json:"drop_k8s_override_ids"`
	PublishedVersionStartIDs []uint                 `json:"published_version_start_ids"`
	SkipReasons              map[string]int         `json:"skip_reasons"`
	SucceededIDs             []uint                 `json:"succeeded_ids"`
	Skipped                  []TaskBatchSkippedItem `json:"skipped"`
	Failures                 []TaskBatchFailedItem  `json:"failures"`
}

func newTaskBatchResult(action TaskBatchAction, dryRun bool, total int) *TaskBatchResult {
	return &TaskBatchResult{
		Action:                   action,
		DryRun:                   dryRun,
		TotalCount:               total,
		ProdClusterNames:         []string{},
		DropK8sOverrideIDs:       []uint{},
		PublishedVersionStartIDs: []uint{},
		SkipReasons:              map[string]int{},
		SucceededIDs:             []uint{},
		Skipped:                  []TaskBatchSkippedItem{},
		Failures:                 []TaskBatchFailedItem{},
	}
}

func (r *TaskBatchResult) addSkip(id uint, name, reason string) {
	r.Skipped = append(r.Skipped, TaskBatchSkippedItem{ID: id, Name: name, Reason: reason})
	r.SkipReasons[reason]++
	r.SkippedCount++
}

func (r *TaskBatchResult) addFailure(id uint, name, message string) {
	r.Failures = append(r.Failures, TaskBatchFailedItem{ID: id, Name: name, Message: message})
	r.FailedCount++
}

func validTaskBatchAction(action TaskBatchAction) bool {
	switch action {
	case TaskBatchActionSetCluster,
		TaskBatchActionPublish,
		TaskBatchActionStart,
		TaskBatchActionEnableSchedule,
		TaskBatchActionDisableSchedule,
		TaskBatchActionMove,
		TaskBatchActionDelete:
		return true
	default:
		return false
	}
}

func hasNonEmptyK8sOverrides(def JSONMap) bool {
	if len(def) == 0 {
		return false
	}
	switch raw := def["k8s_application"].(type) {
	case map[string]any:
		return len(raw) > 0
	case JSONMap:
		return len(raw) > 0
	default:
		return false
	}
}

func (s *Service) ListTasksWithMetadataForActor(ctx context.Context, actor executionapp.Actor, filter *TaskFilter) ([]*Task, int64, map[string]int64, error) {
	if filter == nil {
		filter = &TaskFilter{}
	}
	allTasks, err := s.repo.ListAllTasks(ctx)
	if err != nil {
		return nil, 0, nil, err
	}
	uid := uint(actor.UserID)
	byID := make(map[uint]*Task, len(allTasks))
	for _, t := range allTasks {
		if t == nil {
			continue
		}
		s.applyTaskDefaults(t)
		t.DecoratePermissions(uid, actor.IsAdmin)
		byID[t.ID] = t
	}

	folderPathCache := make(map[uint]string)
	var resolveFolderPath func(id uint, depth int) string
	resolveFolderPath = func(id uint, depth int) string {
		if id == 0 || depth > 64 {
			return ""
		}
		if cached, ok := folderPathCache[id]; ok {
			return cached
		}
		node := byID[id]
		if node == nil {
			return ""
		}
		if node.ParentID == nil || *node.ParentID == 0 {
			folderPathCache[id] = node.Name
			return node.Name
		}
		parentPath := resolveFolderPath(*node.ParentID, depth+1)
		if parentPath == "" {
			folderPathCache[id] = node.Name
			return node.Name
		}
		full := parentPath + "/" + node.Name
		folderPathCache[id] = full
		return full
	}

	folderScope := map[uint]bool{}
	if filter.FolderID > 0 {
		children := make(map[uint][]uint)
		for _, t := range allTasks {
			if t != nil && t.ParentID != nil {
				children[*t.ParentID] = append(children[*t.ParentID], t.ID)
			}
		}
		queue := []uint{filter.FolderID}
		for len(queue) > 0 {
			curr := queue[0]
			queue = queue[1:]
			if folderScope[curr] {
				continue
			}
			folderScope[curr] = true
			queue = append(queue, children[curr]...)
		}
	}

	idSet := map[uint]bool{}
	for _, id := range filter.IDs {
		if id > 0 {
			idSet[id] = true
		}
	}

	visible := make([]*Task, 0, len(allTasks))
	fileIDs := make([]uint, 0, len(allTasks))
	publishedIDs := make([]uint, 0)
	clusterIDSet := make(map[uint]struct{})
	ownerIDSet := make(map[uint]struct{})
	for _, t := range allTasks {
		if t == nil || !t.CanUserView(uid, actor.IsAdmin) {
			continue
		}
		if filter.NodeType != "" && t.NodeType != filter.NodeType {
			continue
		}
		if len(idSet) > 0 && !idSet[t.ID] {
			continue
		}
		if filter.FolderID > 0 {
			if t.ParentID == nil || !folderScope[*t.ParentID] {
				continue
			}
		}
		if t.ParentID != nil {
			t.FolderPath = resolveFolderPath(*t.ParentID, 0)
		}
		visible = append(visible, t)
		if t.NodeType == TaskNodeTypeFile {
			fileIDs = append(fileIDs, t.ID)
			if t.Status == TaskStatusPublished && t.CurrentVersion > 0 {
				publishedIDs = append(publishedIDs, t.ID)
			}
		}
		if t.ClusterID > 0 {
			clusterIDSet[t.ClusterID] = struct{}{}
		}
		if t.CreatedBy > 0 {
			ownerIDSet[t.CreatedBy] = struct{}{}
		}
	}

	if err := s.decorateTaskScheduleMetadata(ctx, visible); err != nil {
		return nil, 0, nil, err
	}

	publishedSnapshots := s.loadPublishedVersionSnapshots(ctx, publishedIDs)
	bindings := s.loadSchedulerBindingsByTaskIDs(ctx, fileIDs)
	latestJobs := s.loadLatestRunJobsByTaskIDs(ctx, fileIDs)
	clusters := s.loadClusterSummaries(ctx, clusterIDSet)
	owners := s.loadOwnerDisplayNames(ctx, ownerIDSet)

	for _, t := range visible {
		if t.Status == TaskStatusPublished && t.CurrentVersion > 0 {
			snap := publishedSnapshots[t.ID]
			if snap == nil || snap.Version != t.CurrentVersion || snap.Draft {
				t.UnpublishedChanges = true
			} else {
				published := taskFromVersionSnapshot(t, snap)
				t.UnpublishedChanges = !publishedContentMatches(t, published)
			}
		}
		if binding := bindings[t.ID]; binding != nil {
			t.DolphinBound = true
			t.DolphinWorkflowName = binding.WorkflowName
		}
		if job := latestJobs[t.ID]; job != nil {
			t.LastJobID = job.ID
			t.LastJobStatus = job.Status
			if job.StartedAt != nil {
				started := *job.StartedAt
				t.LastJobStartedAt = &started
			} else {
				created := job.CreatedAt
				t.LastJobStartedAt = &created
			}
		}
		if c := clusters[t.ClusterID]; c != nil {
			t.ClusterName = c.Name
			t.ClusterEnvironment = clusterEnvironment(c)
		}
		if name := owners[t.CreatedBy]; name != "" {
			t.OwnerName = name
		}
	}

	keyword := strings.TrimSpace(filter.Keyword)
	if keyword == "" {
		keyword = strings.TrimSpace(filter.Name)
	}
	var tableMatchIDs map[uint]bool
	if keyword != "" && len(fileIDs) > 0 {
		tableMatchIDs = s.findTaskIDsMatchingJobTables(ctx, fileIDs, keyword)
	}
	keywordLower := strings.ToLower(keyword)

	prePublish := make([]*Task, 0, len(visible))
	for _, t := range visible {
		if filter.Status != "" && t.Status != filter.Status {
			continue
		}
		if filter.Mode != "" && t.Mode != filter.Mode {
			continue
		}
		if filter.HasClusterID && t.ClusterID != filter.ClusterID {
			continue
		}
		if envFilter := strings.ToLower(strings.TrimSpace(filter.Environment)); envFilter != "" && envFilter != "all" {
			actualEnv := t.ClusterEnvironment
			if actualEnv == "" {
				actualEnv = "unset"
			}
			if actualEnv != envFilter {
				continue
			}
		}
		if schedFilter := strings.ToLower(strings.TrimSpace(filter.ScheduleState)); schedFilter != "" && schedFilter != "all" {
			switch schedFilter {
			case "builtin_on":
				if t.DolphinBound || !t.ScheduleEnabled {
					continue
				}
			case "builtin_off":
				if t.DolphinBound || t.ScheduleEnabled || strings.TrimSpace(t.ScheduleCronExpr) == "" {
					continue
				}
			case "dolphin":
				if !t.DolphinBound {
					continue
				}
			case "none":
				if t.DolphinBound || strings.TrimSpace(t.ScheduleCronExpr) != "" {
					continue
				}
			}
		}
		if keywordLower != "" {
			matched := strings.Contains(strings.ToLower(t.Name), keywordLower) ||
				strings.Contains(strings.ToLower(t.FolderPath), keywordLower) ||
				strings.Contains(strings.ToLower(t.JobName), keywordLower) ||
				strings.Contains(strings.ToLower(t.Description), keywordLower) ||
				strings.Contains(strings.ToLower(t.OwnerName), keywordLower) ||
				strings.Contains(strings.ToLower(t.ScheduleCronExpr), keywordLower) ||
				strings.Contains(strings.ToLower(t.ClusterName), keywordLower) ||
				tableMatchIDs[t.ID]
			if !matched {
				continue
			}
		}
		prePublish = append(prePublish, t)
	}

	var publishCounts map[string]int64
	if filter.WithCounts {
		publishCounts = map[string]int64{
			"all":       int64(len(prePublish)),
			"draft":     0,
			"dirty":     0,
			"published": 0,
		}
		for _, t := range prePublish {
			switch taskPublishBucket(t) {
			case "draft":
				publishCounts["draft"]++
			case "dirty":
				publishCounts["dirty"]++
			case "published":
				publishCounts["published"]++
			}
		}
	}

	filtered := prePublish
	if pb := strings.ToLower(strings.TrimSpace(filter.PublishStatus)); pb != "" && pb != "all" {
		filtered = make([]*Task, 0, len(prePublish))
		for _, t := range prePublish {
			if taskPublishBucket(t) == pb {
				filtered = append(filtered, t)
			}
		}
	}

	sort.Slice(filtered, func(i, j int) bool {
		if !filtered[i].UpdatedAt.Equal(filtered[j].UpdatedAt) {
			return filtered[i].UpdatedAt.After(filtered[j].UpdatedAt)
		}
		return filtered[i].ID > filtered[j].ID
	})

	total := int64(len(filtered))
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	size := filter.Size
	if size > 0 {
		start := (page - 1) * size
		if start >= len(filtered) {
			filtered = []*Task{}
		} else {
			end := min(start+size, len(filtered))
			filtered = filtered[start:end]
		}
	}

	if filter.Lite {
		for _, t := range filtered {
			t.Content = ""
			t.Definition = nil
		}
	}

	return filtered, total, publishCounts, nil
}

func taskPublishBucket(t *Task) string {
	if t == nil || t.Status != TaskStatusPublished {
		return "draft"
	}
	if t.UnpublishedChanges {
		return "dirty"
	}
	return "published"
}

func (s *Service) loadPublishedVersionSnapshots(ctx context.Context, taskIDs []uint) map[uint]*TaskVersion {
	out := make(map[uint]*TaskVersion)
	if len(taskIDs) == 0 || s == nil || s.repo == nil || s.repo.db == nil {
		return out
	}
	for start := 0; start < len(taskIDs); start += 500 {
		end := min(start+500, len(taskIDs))
		var versions []*TaskVersion
		if err := s.repo.db.WithContext(ctx).
			Where("task_id IN ? AND draft = ?", taskIDs[start:end], false).
			Order("version DESC").
			Find(&versions).Error; err != nil {
			continue
		}
		for _, v := range versions {
			if v == nil {
				continue
			}
			if _, exists := out[v.TaskID]; !exists {
				out[v.TaskID] = v
			}
		}
	}
	return out
}

func (s *Service) loadSchedulerBindingsByTaskIDs(ctx context.Context, taskIDs []uint) map[uint]*TaskSchedulerBinding {
	out := make(map[uint]*TaskSchedulerBinding)
	if len(taskIDs) == 0 || s == nil || s.repo == nil || s.repo.db == nil {
		return out
	}
	for start := 0; start < len(taskIDs); start += 500 {
		end := min(start+500, len(taskIDs))
		var rows []*TaskSchedulerBinding
		if err := s.repo.db.WithContext(ctx).
			Where("task_id IN ?", taskIDs[start:end]).
			Find(&rows).Error; err != nil {
			continue
		}
		for _, row := range rows {
			if row != nil {
				out[row.TaskID] = row
			}
		}
	}
	return out
}

func (s *Service) loadLatestRunJobsByTaskIDs(ctx context.Context, taskIDs []uint) map[uint]*JobInstance {
	out := make(map[uint]*JobInstance)
	if len(taskIDs) == 0 || s == nil || s.repo == nil || s.repo.db == nil {
		return out
	}
	type latestRow struct {
		TaskID   uint
		LatestID uint
	}
	for start := 0; start < len(taskIDs); start += 500 {
		end := min(start+500, len(taskIDs))
		var latest []latestRow
		if err := s.repo.db.WithContext(ctx).Model(&JobInstance{}).
			Select("task_id, MAX(id) AS latest_id").
			Where("task_id IN ?", taskIDs[start:end]).
			Where("run_type <> ?", RunTypePreview).
			Group("task_id").
			Scan(&latest).Error; err != nil {
			continue
		}
		ids := make([]uint, 0, len(latest))
		for _, row := range latest {
			if row.LatestID > 0 {
				ids = append(ids, row.LatestID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		var instances []*JobInstance
		if err := s.repo.db.WithContext(ctx).
			Select("id", "task_id", "status", "started_at", "created_at").
			Where("id IN ?", ids).
			Find(&instances).Error; err != nil {
			continue
		}
		for _, item := range instances {
			if item != nil {
				out[item.TaskID] = item
			}
		}
	}
	return out
}

func (s *Service) loadClusterSummaries(ctx context.Context, clusterIDs map[uint]struct{}) map[uint]*clusterapp.Cluster {
	out := make(map[uint]*clusterapp.Cluster)
	if len(clusterIDs) == 0 || s == nil {
		return out
	}
	ids := make([]uint, 0, len(clusterIDs))
	for id := range clusterIDs {
		if id == 0 {
			continue
		}
		if s.appClusterProvider != nil {
			if c, err := s.appClusterProvider.Get(ctx, id); err == nil && c != nil {
				out[id] = c
				continue
			}
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 || s.repo == nil || s.repo.db == nil {
		return out
	}
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		var rows []*clusterapp.Cluster
		if err := s.repo.db.WithContext(ctx).
			Select("id", "name", "environment", "version", "deployment_mode").
			Where("id IN ?", ids[start:end]).
			Find(&rows).Error; err != nil {
			continue
		}
		for _, row := range rows {
			if row != nil {
				out[row.ID] = row
			}
		}
	}
	return out
}

func (s *Service) loadOwnerDisplayNames(ctx context.Context, ownerIDs map[uint]struct{}) map[uint]string {
	out := make(map[uint]string)
	if len(ownerIDs) == 0 || s == nil || s.repo == nil || s.repo.db == nil {
		return out
	}
	ids := make([]uint, 0, len(ownerIDs))
	for id := range ownerIDs {
		if id > 0 {
			ids = append(ids, id)
		}
	}
	type userRow struct {
		ID       uint
		Username string
		Nickname string
	}
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		var rows []userRow
		if err := s.repo.db.WithContext(ctx).
			Table("auth_users").
			Select("id, username, nickname").
			Where("id IN ?", ids[start:end]).
			Scan(&rows).Error; err != nil {
			continue
		}
		for _, row := range rows {
			name := strings.TrimSpace(row.Nickname)
			if name == "" {
				name = strings.TrimSpace(row.Username)
			}
			if name != "" {
				out[row.ID] = name
			}
		}
	}
	return out
}

func (s *Service) findTaskIDsMatchingJobTables(ctx context.Context, taskIDs []uint, keyword string) map[uint]bool {
	out := make(map[uint]bool)
	if len(taskIDs) == 0 || strings.TrimSpace(keyword) == "" || s == nil || s.repo == nil || s.repo.db == nil {
		return out
	}
	pattern := "%" + strings.ToLower(strings.TrimSpace(keyword)) + "%"
	for start := 0; start < len(taskIDs); start += 500 {
		end := min(start+500, len(taskIDs))
		var matched []uint
		if err := s.repo.db.WithContext(ctx).Model(&JobTable{}).
			Distinct("task_id").
			Where("task_id IN ?", taskIDs[start:end]).
			Where("LOWER(table_path) LIKE ? OR LOWER(table_name) LIKE ?", pattern, pattern).
			Pluck("task_id", &matched).Error; err != nil {
			continue
		}
		for _, id := range matched {
			out[id] = true
		}
	}
	return out
}

func (s *Service) loadActiveTaskIDs(ctx context.Context, taskIDs []uint) map[uint]bool {
	out := make(map[uint]bool)
	if len(taskIDs) == 0 || s == nil || s.repo == nil || s.repo.db == nil {
		return out
	}
	for start := 0; start < len(taskIDs); start += 500 {
		end := min(start+500, len(taskIDs))
		var active []uint
		if err := s.repo.db.WithContext(ctx).Model(&JobInstance{}).
			Distinct("task_id").
			Where("task_id IN ? AND status IN ?", taskIDs[start:end], activeJobStatuses).
			Pluck("task_id", &active).Error; err != nil {
			continue
		}
		for _, id := range active {
			out[id] = true
		}
	}
	return out
}

func (s *Service) BatchTasksForActor(ctx context.Context, actor executionapp.Actor, req *TaskBatchRequest) (*TaskBatchResult, error) {
	return s.BatchTasksForActorWithExecution(ctx, actor, req, ExecutionRequest{})
}

func (s *Service) BatchTasksForActorWithExecution(ctx context.Context, actor executionapp.Actor, req *TaskBatchRequest, execReq ExecutionRequest) (*TaskBatchResult, error) {
	if actor.UserID == 0 && !actor.IsAdmin {
		return nil, ErrTaskPermissionDenied
	}
	if req == nil || !validTaskBatchAction(req.Action) || len(req.TaskIDs) == 0 || len(req.TaskIDs) > taskBatchMaxItems {
		return nil, ErrInvalidTaskBatchRequest
	}
	uniqueIDs := make([]uint, 0, len(req.TaskIDs))
	seenID := make(map[uint]bool, len(req.TaskIDs))
	for _, id := range req.TaskIDs {
		if id == 0 {
			return nil, ErrInvalidTaskBatchRequest
		}
		if seenID[id] {
			continue
		}
		seenID[id] = true
		uniqueIDs = append(uniqueIDs, id)
	}

	if req.Action == TaskBatchActionStart && len(uniqueIDs) > taskBatchStartMaxItems {
		return nil, ErrTaskBatchStartLimitExceeded
	}

	uid := uint(actor.UserID)
	var targetCluster *clusterapp.Cluster
	if req.Action == TaskBatchActionSetCluster {
		if req.ClusterID == 0 {
			return nil, ErrInvalidTaskBatchRequest
		}
		if err := s.validateTargetClusterAllowed(ctx, req.ClusterID); err != nil {
			return nil, err
		}
		if s.appClusterProvider != nil {
			c, err := s.appClusterProvider.Get(ctx, req.ClusterID)
			if err != nil || c == nil {
				return nil, clusterapp.ErrClusterNotFound
			}
			targetCluster = c
		} else {
			targetCluster = s.getClusterByID(ctx, req.ClusterID)
			if targetCluster == nil {
				targetCluster = s.loadClusterSummaries(ctx, map[uint]struct{}{req.ClusterID: {}})[req.ClusterID]
			}
			if targetCluster == nil {
				return nil, clusterapp.ErrClusterNotFound
			}
		}
		if targetCluster.AutoRegistered || targetCluster.IsK8sAppInstance() {
			return nil, ErrEphemeralClusterTargetForbidden
		}
	}

	var targetFolder *Task
	existingTargetNames := make(map[string]bool)
	if req.Action == TaskBatchActionMove {
		if req.ParentID == 0 {
			return nil, ErrRootFileNotAllowed
		}
		folder, err := s.repo.GetTaskByID(ctx, req.ParentID)
		if err != nil {
			return nil, err
		}
		if folder.NodeType != TaskNodeTypeFolder {
			return nil, ErrParentTaskNotFolder
		}
		if !folder.CanUserEdit(uid, actor.IsAdmin) {
			return nil, ErrTaskPermissionDenied
		}
		targetFolder = folder
		var siblings []*Task
		if err := s.repo.db.WithContext(ctx).
			Select("id", "name").
			Where("parent_id = ?", targetFolder.ID).
			Find(&siblings).Error; err != nil {
			return nil, err
		}
		for _, sib := range siblings {
			if sib != nil {
				existingTargetNames[strings.ToLower(strings.TrimSpace(sib.Name))] = true
			}
		}
	}

	var fetched []*Task
	for start := 0; start < len(uniqueIDs); start += 500 {
		end := min(start+500, len(uniqueIDs))
		var chunk []*Task
		if err := s.repo.db.WithContext(ctx).Where("id IN ?", uniqueIDs[start:end]).Find(&chunk).Error; err != nil {
			return nil, err
		}
		fetched = append(fetched, chunk...)
	}
	taskByID := make(map[uint]*Task, len(fetched))
	clusterIDSet := make(map[uint]struct{})
	publishedIDs := make([]uint, 0)
	for _, t := range fetched {
		if t == nil {
			continue
		}
		s.applyTaskDefaults(t)
		t.DecoratePermissions(uid, actor.IsAdmin)
		taskByID[t.ID] = t
		if t.ClusterID > 0 {
			clusterIDSet[t.ClusterID] = struct{}{}
		}
		if t.Status == TaskStatusPublished && t.CurrentVersion > 0 {
			publishedIDs = append(publishedIDs, t.ID)
		}
	}
	if targetCluster != nil {
		clusterIDSet[targetCluster.ID] = struct{}{}
	}
	clusters := s.loadClusterSummaries(ctx, clusterIDSet)
	publishedSnapshots := s.loadPublishedVersionSnapshots(ctx, publishedIDs)
	boundIDs, err := s.repo.ListBoundTaskIDs(ctx, uniqueIDs)
	if err != nil {
		return nil, err
	}
	var activeJobTaskIDs map[uint]bool
	if req.Action == TaskBatchActionDelete || req.Action == TaskBatchActionStart {
		activeJobTaskIDs = s.loadActiveTaskIDs(ctx, uniqueIDs)
	}

	result := newTaskBatchResult(req.Action, req.DryRun, len(uniqueIDs))
	prodClusterSet := make(map[string]bool)
	recordProdCluster := func(c *clusterapp.Cluster) {
		if c != nil && productionEnvironment(clusterEnvironment(c)) {
			result.RequiresProdConfirm = true
			name := strings.TrimSpace(c.Name)
			if name == "" {
				name = fmt.Sprintf("cluster#%d", c.ID)
			}
			prodClusterSet[name] = true
		}
	}

	eligible := make([]*Task, 0, len(uniqueIDs))
	plannedMoveNames := make(map[string]bool)

	for _, id := range uniqueIDs {
		t := taskByID[id]
		if t == nil || !t.CanUserView(uid, actor.IsAdmin) {
			result.addSkip(id, fmt.Sprintf("#%d", id), "not_found")
			continue
		}
		if t.NodeType != TaskNodeTypeFile {
			result.addSkip(t.ID, t.Name, "not_file")
			continue
		}
		if t.Status == TaskStatusArchived {
			result.addSkip(t.ID, t.Name, "archived")
			continue
		}
		if t.Status == TaskStatusPublished && t.CurrentVersion > 0 {
			snap := publishedSnapshots[t.ID]
			if snap == nil || snap.Version != t.CurrentVersion || snap.Draft {
				t.UnpublishedChanges = true
			} else {
				t.UnpublishedChanges = !publishedContentMatches(t, taskFromVersionSnapshot(t, snap))
			}
		}

		switch req.Action {
		case TaskBatchActionSetCluster:
			if !t.CanUserEdit(uid, actor.IsAdmin) {
				result.addSkip(t.ID, t.Name, "no_permission")
				continue
			}
			if t.ClusterID == targetCluster.ID {
				result.addSkip(t.ID, t.Name, "same_cluster")
				continue
			}
			if !targetCluster.IsK8sAppTemplate() && hasNonEmptyK8sOverrides(t.Definition) {
				result.DropK8sOverrideIDs = append(result.DropK8sOverrideIDs, t.ID)
			}
			recordProdCluster(clusters[t.ClusterID])
			recordProdCluster(targetCluster)
			eligible = append(eligible, t)

		case TaskBatchActionPublish:
			if !t.CanUserEdit(uid, actor.IsAdmin) {
				result.addSkip(t.ID, t.Name, "no_permission")
				continue
			}
			if t.ClusterID == 0 {
				result.addSkip(t.ID, t.Name, "no_cluster")
				continue
			}
			if t.Status == TaskStatusPublished && !t.UnpublishedChanges {
				result.addSkip(t.ID, t.Name, "already_published")
				continue
			}
			recordProdCluster(clusters[t.ClusterID])
			eligible = append(eligible, t)

		case TaskBatchActionStart:
			if !t.CanUserRun(uid, actor.IsAdmin) {
				result.addSkip(t.ID, t.Name, "no_permission")
				continue
			}
			if t.ClusterID == 0 {
				result.addSkip(t.ID, t.Name, "no_cluster")
				continue
			}
			if t.Status != TaskStatusPublished || t.CurrentVersion <= 0 {
				result.addSkip(t.ID, t.Name, "not_published")
				continue
			}
			if err := s.guardSubmitOutcomePending(ctx, t.ID); err != nil {
				result.addSkip(t.ID, t.Name, "submit_outcome_pending")
				continue
			}
			if activeJobTaskIDs[t.ID] {
				result.addSkip(t.ID, t.Name, "running_job")
				continue
			}
			if t.UnpublishedChanges {
				if productionEnvironment(clusterEnvironment(clusters[t.ClusterID])) {
					result.addSkip(t.ID, t.Name, "unpublished_changes")
					continue
				}
				result.PublishedVersionStartIDs = append(result.PublishedVersionStartIDs, t.ID)
			}
			recordProdCluster(clusters[t.ClusterID])
			eligible = append(eligible, t)

		case TaskBatchActionEnableSchedule, TaskBatchActionDisableSchedule:
			enable := req.Action == TaskBatchActionEnableSchedule
			if !t.CanUserEdit(uid, actor.IsAdmin) {
				result.addSkip(t.ID, t.Name, "no_permission")
				continue
			}
			if _, bound := boundIDs[t.ID]; bound {
				result.addSkip(t.ID, t.Name, "dolphin_bound")
				continue
			}
			cfg, cfgErr := parseTaskSchedule(t.Definition)
			if cfgErr != nil || cfg == nil || strings.TrimSpace(cfg.CronExpr) == "" {
				result.addSkip(t.ID, t.Name, "no_cron")
				continue
			}
			if enable && t.ClusterID == 0 {
				result.addSkip(t.ID, t.Name, "no_cluster")
				continue
			}
			if enable && t.Status != TaskStatusPublished {
				result.addSkip(t.ID, t.Name, "not_published")
				continue
			}
			if t.Status == TaskStatusPublished && t.UnpublishedChanges {
				result.addSkip(t.ID, t.Name, "unpublished_changes")
				continue
			}
			if enable && cfg.Enabled {
				result.addSkip(t.ID, t.Name, "already_enabled")
				continue
			}
			if !enable && !cfg.Enabled {
				result.addSkip(t.ID, t.Name, "already_disabled")
				continue
			}
			recordProdCluster(clusters[t.ClusterID])
			eligible = append(eligible, t)

		case TaskBatchActionMove:
			if !t.CanUserEdit(uid, actor.IsAdmin) {
				result.addSkip(t.ID, t.Name, "no_permission")
				continue
			}
			if t.ParentID != nil && *t.ParentID == targetFolder.ID {
				result.addSkip(t.ID, t.Name, "same_folder")
				continue
			}
			lowerName := strings.ToLower(strings.TrimSpace(t.Name))
			if existingTargetNames[lowerName] || plannedMoveNames[lowerName] {
				result.addSkip(t.ID, t.Name, "name_conflict")
				continue
			}
			plannedMoveNames[lowerName] = true
			eligible = append(eligible, t)

		case TaskBatchActionDelete:
			if !t.CanDelete {
				result.addSkip(t.ID, t.Name, "no_permission")
				continue
			}
			if _, bound := boundIDs[t.ID]; bound {
				result.addSkip(t.ID, t.Name, "dolphin_bound")
				continue
			}
			if err := s.guardSubmitOutcomePending(ctx, t.ID); err != nil {
				result.addSkip(t.ID, t.Name, "submit_outcome_pending")
				continue
			}
			if activeJobTaskIDs[t.ID] {
				result.addSkip(t.ID, t.Name, "running_job")
				continue
			}
			recordProdCluster(clusters[t.ClusterID])
			eligible = append(eligible, t)
		}
	}

	result.EligibleCount = len(eligible)
	for name := range prodClusterSet {
		result.ProdClusterNames = append(result.ProdClusterNames, name)
	}
	sort.Strings(result.ProdClusterNames)

	if req.DryRun {
		return result, nil
	}
	if result.RequiresProdConfirm && !req.ConfirmProduction {
		return nil, ErrProductionConfirmRequired
	}

	for _, t := range eligible {
		var execErr error
		switch req.Action {
		case TaskBatchActionSetCluster:
			execErr = s.batchSetTaskCluster(ctx, t, targetCluster)
		case TaskBatchActionPublish:
			comment := strings.TrimSpace(req.Comment)
			if comment == "" {
				comment = "Batch publish"
			}
			_, _, execErr = s.PublishTaskForActor(ctx, actor, t.ID, comment, uid)
		case TaskBatchActionStart:
			taskExecReq := execReq
			if strings.TrimSpace(taskExecReq.IdempotencyKey) != "" {
				taskExecReq.IdempotencyKey = fmt.Sprintf("%s:task:%d", strings.TrimSpace(taskExecReq.IdempotencyKey), t.ID)
			}
			_, execErr = s.SubmitTaskForActorWithOptions(ctx, actor, t.ID, &SubmitOptions{}, taskExecReq)
		case TaskBatchActionEnableSchedule:
			execErr = s.batchToggleTaskSchedule(ctx, actor, t, true)
		case TaskBatchActionDisableSchedule:
			execErr = s.batchToggleTaskSchedule(ctx, actor, t, false)
		case TaskBatchActionMove:
			execErr = s.batchMoveTask(ctx, t, targetFolder.ID)
		case TaskBatchActionDelete:
			execErr = s.DeleteTaskForActor(ctx, actor, t.ID)
		}
		if execErr != nil {
			result.addFailure(t.ID, t.Name, execErr.Error())
		} else {
			result.SucceededIDs = append(result.SucceededIDs, t.ID)
			result.SucceededCount++
		}
	}

	return result, nil
}

func (s *Service) batchSetTaskCluster(ctx context.Context, task *Task, targetCluster *clusterapp.Cluster) error {
	def := cloneJSONMap(task.Definition)
	if def == nil {
		def = JSONMap{}
	}
	if !targetCluster.IsK8sAppTemplate() && hasNonEmptyK8sOverrides(def) {
		delete(def, "k8s_application")
	}
	task.ClusterID = targetCluster.ID
	task.EngineVersion = strings.TrimSpace(targetCluster.Version)
	task.Definition = def
	if err := s.checkScheduleLocals(ctx, task); err != nil {
		return err
	}
	if err := validateTaskDefinition(task.Definition); err != nil {
		return err
	}
	return s.repo.UpdateTask(ctx, task)
}

func (s *Service) batchToggleTaskSchedule(ctx context.Context, actor executionapp.Actor, task *Task, enable bool) error {
	cfg, err := parseTaskSchedule(task.Definition)
	if err != nil {
		return err
	}
	def := cloneJSONMap(task.Definition)
	if def == nil {
		def = JSONMap{}
	}
	def["schedule"] = JSONMap{
		"enabled":   enable,
		"cron_expr": strings.TrimSpace(cfg.CronExpr),
		"timezone":  schedulex.NormalizeTimezone(cfg.Timezone),
	}
	if enable {
		if err := s.rejectEnabledScheduleWhenBound(ctx, task.ID, def); err != nil {
			return err
		}
	}
	task.Definition = def
	if err := s.checkScheduleLocals(ctx, task); err != nil {
		return err
	}
	if err := validateTaskDefinition(task.Definition); err != nil {
		return err
	}
	if err := s.repo.UpdateTask(ctx, task); err != nil {
		return err
	}
	if task.Status == TaskStatusPublished {
		comment := "Batch disable schedule"
		if enable {
			comment = "Batch enable schedule"
		}
		_, _, err = s.PublishTaskForActor(ctx, actor, task.ID, comment, uint(actor.UserID))
		return err
	}
	return nil
}

func (s *Service) batchMoveTask(ctx context.Context, task *Task, parentID uint) error {
	pid := parentID
	if err := s.ensureSiblingTaskNameAvailable(ctx, &pid, task.Name, &task.ID); err != nil {
		return err
	}
	task.ParentID = &pid
	return s.repo.UpdateTask(ctx, task)
}
