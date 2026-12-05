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

package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	inspectionReconcileStaleWindow = 24 * time.Hour
	inspectionSweepBatchLimit      = 200
	defaultInspectionRetentionDays = 90
)

func interruptedInspectionMessage() string {
	return bilingualText("进程重启，巡检被中断。", "The inspection was interrupted by a restart.")
}
func interruptedDiagnosticTaskMessage() string {
	return bilingualText("进程重启，诊断任务被中断。", "The diagnostic task was interrupted by a restart.")
}

func (s *Service) GetInspectionCleanupSettings(ctx context.Context) (*InspectionCleanupSettingsInfo, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	row, err := s.loadInspectionCleanupSettings(ctx)
	if err != nil {
		return nil, err
	}
	info := row.ToInfo()
	info.DefaultDays = row.defaultDays
	return info, nil
}

func (s *Service) SetDefaultRetentionDaysProvider(provider func(context.Context) (int, error)) {
	s.defaultRetentionDays = provider
}

type resolvedInspectionCleanupSettings struct {
	*InspectionCleanupSettings
	defaultDays int
}

func (s *Service) loadInspectionCleanupSettings(ctx context.Context) (*resolvedInspectionCleanupSettings, error) {
	row, err := s.repo.GetInspectionCleanupSettings(ctx)
	if err != nil {
		return nil, err
	}
	resolved := &resolvedInspectionCleanupSettings{
		InspectionCleanupSettings: row,
		defaultDays:               defaultInspectionRetentionDays,
	}
	if s.defaultRetentionDays != nil {
		days, err := s.defaultRetentionDays(ctx)
		if err != nil {
			return nil, err
		}
		resolved.defaultDays = days
	}
	if row.FollowDefaultDays {
		row.RetentionDays = resolved.defaultDays
	}
	return resolved, nil
}

func (s *Service) SaveInspectionCleanupSettings(ctx context.Context, req *UpdateInspectionCleanupSettingsRequest) (*InspectionCleanupSettingsInfo, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if req == nil || req.RetentionDays == nil || req.MaxReports == nil {
		return nil, fmt.Errorf("%w: retention_days and max_reports are required", ErrInvalidInspectionCleanupRequest)
	}
	if *req.RetentionDays < 0 || *req.RetentionDays > maxInspectionRetentionDays {
		return nil, fmt.Errorf("%w: retention_days must be between 0 and %d", ErrInvalidInspectionCleanupRequest, maxInspectionRetentionDays)
	}
	if *req.MaxReports < 0 || *req.MaxReports > maxInspectionReportKeep {
		return nil, fmt.Errorf("%w: max_reports must be between 0 and %d", ErrInvalidInspectionCleanupRequest, maxInspectionReportKeep)
	}
	current, err := s.repo.GetInspectionCleanupSettings(ctx)
	if err != nil {
		return nil, err
	}
	follow := current.FollowDefaultDays
	if req.FollowDefaultDays != nil {
		follow = *req.FollowDefaultDays
	} else if current.ID == 0 {
		follow = false
	}
	if _, err := s.repo.SaveInspectionCleanupSettings(ctx, *req.RetentionDays, *req.MaxReports, follow); err != nil {
		return nil, err
	}
	return s.GetInspectionCleanupSettings(ctx)
}

func (s *Service) DeleteInspectionReports(ctx context.Context, ids []uint) ([]*InspectionDeleteResult, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	unique := dedupeUintIDs(ids)
	results := make([]*InspectionDeleteResult, 0, len(unique))
	if len(unique) == 0 {
		return results, nil
	}
	if len(unique) > inspectionDeleteBatchLimit {
		return nil, fmt.Errorf("%w: at most %d ids per request", ErrInvalidInspectionCleanupRequest, inspectionDeleteBatchLimit)
	}

	reports := make(map[uint]*ClusterInspectionReport, len(unique))
	for _, id := range unique {
		report, err := s.repo.GetInspectionReportByID(ctx, id)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, ErrInspectionReportNotFound) {
				results = append(results, &InspectionDeleteResult{ID: id, Result: InspectionDeleteResultNotFound})
				continue
			}
			return nil, err
		}
		reports[id] = report
	}

	candidateIDs := make([]uint, 0, len(unique))
	for _, id := range unique {
		report := reports[id]
		if report == nil {
			continue
		}
		if report.Status == InspectionReportStatusPending || report.Status == InspectionReportStatusRunning {
			results = append(results, &InspectionDeleteResult{
				ID:     id,
				Result: InspectionDeleteResultReportRunning,
				Reason: "inspection report is not finished yet",
			})
			continue
		}
		candidateIDs = append(candidateIDs, id)
	}

	boundTasks, err := s.repo.ListDiagnosticTasksByInspectionReportIDs(ctx, candidateIDs)
	if err != nil {
		return nil, err
	}
	blocked := map[uint]*DiagnosticTask{}
	terminalTasksByReport := map[uint][]uint{}
	for _, task := range boundTasks {
		if task == nil {
			continue
		}
		reportID := task.SourceRef.InspectionReportID
		if !isTerminalDiagnosticTaskStatus(task.Status) {
			if _, seen := blocked[reportID]; !seen {
				blocked[reportID] = task
			}
			continue
		}
		terminalTasksByReport[reportID] = append(terminalTasksByReport[reportID], task.ID)
	}

	deletableReportIDs := make([]uint, 0, len(candidateIDs))
	deletableTaskIDs := make([]uint, 0, len(boundTasks))
	for _, id := range candidateIDs {
		if task, blockedBy := blocked[id]; blockedBy {
			results = append(results, &InspectionDeleteResult{
				ID:     id,
				Result: InspectionDeleteResultTaskRunning,
				Reason: fmt.Sprintf("bound diagnostic task #%d is %s", task.ID, task.Status),
				TaskID: task.ID,
			})
			continue
		}
		deletableReportIDs = append(deletableReportIDs, id)
		deletableTaskIDs = append(deletableTaskIDs, terminalTasksByReport[id]...)
	}

	var bundleDirs []string
	if len(deletableReportIDs) > 0 {
		err = s.repo.Transaction(ctx, func(tx *Repository) error {
			var cascadeErr error
			bundleDirs, cascadeErr = tx.DeleteInspectionReportsCascade(ctx, deletableReportIDs, deletableTaskIDs)
			return cascadeErr
		})
		if err != nil {
			return nil, err
		}
		for _, dir := range bundleDirs {
			if removeErr := removeDiagnosticBundleDir(dir); removeErr != nil {
				logger.WarnF(ctx, "[Diagnostics] 删除诊断 bundle 目录失败: dir=%s err=%v", dir, removeErr)
			}
		}
		for _, id := range deletableReportIDs {
			results = append(results, &InspectionDeleteResult{ID: id, Result: InspectionDeleteResultDeleted})
		}
	}

	byID := make(map[uint]*InspectionDeleteResult, len(results))
	for _, item := range results {
		byID[item.ID] = item
	}
	ordered := make([]*InspectionDeleteResult, 0, len(unique))
	for _, id := range unique {
		if item := byID[id]; item != nil {
			ordered = append(ordered, item)
		}
	}
	return ordered, nil
}

func removeDiagnosticBundleDir(dir string) error {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "." || clean == "" {
		return nil
	}
	base := strings.TrimSpace(config.GetStorageConfig().BaseDir)
	if base == "" {
		base = "./data/storage"
	}
	tasksRoot := filepath.Clean(filepath.Join(base, "diagnostics", "tasks"))
	if !strings.HasPrefix(clean, tasksRoot+string(filepath.Separator)) {
		return fmt.Errorf("refuse to remove path outside diagnostics task root: %s", clean)
	}
	return os.RemoveAll(clean)
}

func (s *Service) sweepExpiredInspectionReports(ctx context.Context, now time.Time) {
	if s == nil || s.repo == nil {
		return
	}
	settings, err := s.loadInspectionCleanupSettings(ctx)
	if err != nil {
		logger.WarnF(ctx, "[DiagnosticsCleanup] 读取清理设置失败: %v", err)
		return
	}
	if settings.RetentionDays <= 0 && settings.MaxReports <= 0 {
		return
	}
	ids, err := s.repo.ListExpiredInspectionReportIDs(ctx, settings.RetentionDays, settings.MaxReports, now, inspectionSweepBatchLimit)
	if err != nil {
		logger.WarnF(ctx, "[DiagnosticsCleanup] 计算待清理巡检记录失败: %v", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	results, err := s.DeleteInspectionReports(ctx, ids)
	if err != nil {
		logger.WarnF(ctx, "[DiagnosticsCleanup] 自动清理巡检记录失败: %v", err)
		return
	}
	var deleted, skipped int
	for _, item := range results {
		if item != nil && item.Result == InspectionDeleteResultDeleted {
			deleted++
		} else {
			skipped++
		}
	}
	if deleted > 0 || skipped > 0 {
		logger.InfoF(ctx, "[DiagnosticsCleanup] 巡检记录清理完成: deleted=%d skipped=%d", deleted, skipped)
	}
}

func (s *Service) ReconcileInterruptedDiagnostics(ctx context.Context, processStartedAt time.Time) {
	if s == nil || s.repo == nil {
		return
	}
	staleBefore := timex.Now().Add(-inspectionReconcileStaleWindow)

	reportIDs, err := s.repo.ReconcileInterruptedInspectionReports(ctx, processStartedAt, staleBefore, interruptedInspectionMessage())
	if err != nil {
		logger.WarnF(ctx, "[Diagnostics] 收尾中断巡检记录失败: %v", err)
	} else if len(reportIDs) > 0 {
		logger.InfoF(ctx, "[Diagnostics] 已收尾 %d 条重启中断的巡检记录", len(reportIDs))
	}

	taskIDs, err := s.repo.ReconcileInterruptedDiagnosticTasks(ctx, processStartedAt, staleBefore, interruptedDiagnosticTaskMessage())
	if err != nil {
		logger.WarnF(ctx, "[Diagnostics] 收尾中断诊断任务失败: %v", err)
		return
	}
	if len(taskIDs) == 0 {
		return
	}
	logger.InfoF(ctx, "[Diagnostics] 已收尾 %d 个重启中断的诊断任务", len(taskIDs))
	for _, taskID := range taskIDs {
		task, loadErr := s.repo.GetDiagnosticTaskByID(ctx, taskID)
		if loadErr != nil || task == nil {
			continue
		}
		if syncErr := s.syncExecutionFromDiagnosticTask(ctx, task); syncErr != nil {
			logger.WarnF(ctx, "[Diagnostics] 同步执行终态失败: task_id=%d err=%v", taskID, syncErr)
		}
		s.publishDiagnosticTaskEvent(newDiagnosticTaskUpdatedEvent(task))
	}
}

func dedupeUintIDs(ids []uint) []uint {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (s *Service) DeleteErrorGroups(ctx context.Context, ids []uint) (*BatchDeleteErrorGroupsData, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	unique := dedupeUintIDs(ids)
	if len(unique) == 0 || len(unique) > errorGroupBatchDeleteLimit {
		return nil, fmt.Errorf("%w: ids must contain 1-%d error group ids", ErrInvalidSeatunnelErrorRequest, errorGroupBatchDeleteLimit)
	}
	deleted, err := s.repo.DeleteErrorGroupsCascade(ctx, unique)
	if err != nil {
		return nil, err
	}
	deletedSet := make(map[uint]struct{}, len(deleted))
	for _, id := range deleted {
		deletedSet[id] = struct{}{}
	}
	data := &BatchDeleteErrorGroupsData{Results: make([]*ErrorGroupDeleteResult, 0, len(unique))}
	for _, id := range unique {
		if _, ok := deletedSet[id]; ok {
			data.Results = append(data.Results, &ErrorGroupDeleteResult{ID: id, Result: InspectionDeleteResultDeleted})
			data.Deleted++
			continue
		}
		data.Results = append(data.Results, &ErrorGroupDeleteResult{ID: id, Result: InspectionDeleteResultNotFound})
		data.Skipped++
	}
	return data, nil
}

const errorGroupBatchDeleteLimit = 500
