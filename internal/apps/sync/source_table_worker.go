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
	"strings"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"go.uber.org/zap"
)

const (
	sourcePlanWindow    = time.Minute
	sourceIndexInterval = 5 * time.Second
	sourceIndexRefresh  = 15 * time.Minute
	sourceIndexTimeout  = 5 * time.Second
)

type sourceIndexRetry struct {
	next  time.Time
	delay time.Duration
}

type sourceTableIndexer struct {
	service        *Service
	retries        map[uint]sourceIndexRetry
	activeCursor   uint
	terminalCursor uint
}

func (s *Service) runSourceTableIndexer(ctx context.Context, interval time.Duration) {
	index := sourceTableIndexer{service: s, retries: make(map[uint]sourceIndexRetry)}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var submitted []uint
			for range min(4, len(s.sourceIndexSubmitted)) {
				submitted = append(submitted, <-s.sourceIndexSubmitted)
			}
			index.refreshBatch(ctx, submitted, true)
			index.scan(ctx, &index.activeCursor, false, 4)
			index.scan(ctx, &index.terminalCursor, true, 1)
		}
	}
}

func (r *Repository) sourceIndexCandidates(ctx context.Context, owner string, cursor uint, terminal bool) ([]uint, error) {
	leased := r.db.WithContext(ctx).Model(&SyncClusterReconcileLease{}).Select("1").
		Where("cluster_id = sync_job_instances.cluster_id AND owner_id <> ? AND lease_until >= ?", owner, timex.Now())
	q := r.db.WithContext(ctx).Model(&JobInstance{}).
		Where("source = ? AND run_type IN ? AND engine_job_id <> '' AND cluster_id > 0", JobSourceSTX, []RunType{RunTypeRun, RunTypeRecover, RunTypeSchedule}).
		Where("NOT EXISTS (?)", leased)
	if terminal {
		q = q.Where("status IN ? AND finished_at >= ?", []JobStatus{JobStatusSuccess, JobStatusFailed, JobStatusCanceled, JobStatusSavepointDone}, timex.Bound(time.Now().Add(-jobTerminalMetricsBackfillWindow)))
	} else {
		q = q.Where("status = ?", JobStatusRunning)
	}
	if cursor > 0 {
		q = q.Where("id < ?", cursor)
	}
	var ids []uint
	err := q.Order("id DESC").Limit(64).Pluck("id", &ids).Error
	return ids, err
}

func (w *sourceTableIndexer) scan(ctx context.Context, cursor *uint, terminal bool, budget int) {
	ids, err := w.service.repo.sourceIndexCandidates(ctx, w.service.reconcileOwner(), *cursor, terminal)
	if err != nil {
		return
	}
	var due []uint
	for _, id := range ids {
		*cursor = id
		if time.Now().Before(w.retries[id].next) {
			continue
		}
		due = append(due, id)
		if len(due) == budget {
			break
		}
	}
	if len(ids) < 64 && (len(ids) == 0 || *cursor == ids[len(ids)-1]) {
		*cursor = 0
	}
	w.refreshBatch(ctx, due, false)
}

func (w *sourceTableIndexer) refreshBatch(ctx context.Context, ids []uint, submitted bool) {
	jobs, err := w.service.repo.ListJobInstancesByIDs(ctx, ids)
	if err != nil {
		return
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return
		}
		w.refresh(ctx, job, submitted)
	}
}

func (w *sourceTableIndexer) refresh(ctx context.Context, job *JobInstance, submitted bool) {
	id := job.ID
	complete := false
	terminal := isFinalNormalizedJobStatus(job.Status)
	defer func() {
		if recover() != nil {
			logger.Warn(ctx, "sync source index read failed", zap.Uint("job_id", id))
		}
		delay := sourceIndexRefresh
		if !complete {
			delay = min(5*time.Minute, max(15*time.Second, w.retries[id].delay*2))
		}
		if terminal {
			if complete {
				delay = jobTerminalMetricsBackfillWindow
			} else {
				delay = max(5*time.Minute, min(sourceIndexRefresh, w.retries[id].delay*2))
			}
		}
		if len(w.retries) >= 8192 {
			for key, entry := range w.retries {
				if time.Now().After(entry.next) {
					delete(w.retries, key)
				}
			}
		}
		if len(w.retries) < 8192 {
			w.retries[id] = sourceIndexRetry{next: time.Now().Add(delay), delay: delay}
		}
	}()
	if !sourceIndexEligible(job) {
		complete = true
		return
	}
	complete = w.service.refreshSourceTables(ctx, job, submitted)
}

func sourceIndexEligible(job *JobInstance) bool {
	if job.Source != JobSourceSTX || job.RunType == RunTypePreview || job.CreatedBy == 0 || job.ClusterID == 0 || job.EngineJobID == "" || job.StartedAt == nil ||
		isApplicationJob(job) || submitSpecExecutionMode(job.SubmitSpec) == "local" || job.RecoveredFromInstanceID != nil && job.ExecutionID == "" {
		return false
	}
	if job.FinishedAt != nil && time.Since(*job.FinishedAt) > jobTerminalMetricsBackfillWindow {
		return false
	}
	if id := uintValue(job.SubmitSpec, "cluster_id"); id != 0 && id != job.ClusterID {
		return false
	}
	content := stringValue(job.SubmitSpec, "submitted_content")
	if content == "" {
		return false
	}
	if strings.Contains(strings.ToLower(content), "compatible_debezium_json") {
		return true
	}
	for _, v := range extractDAGVertices(asJobStringAnyMap(job.ResultPreview["job_dag"])) {
		if !strings.EqualFold(asJobTableString(v["type"]), "source") {
			continue
		}
		_, _, plugin := parseJobTableVertexInfo(defaultString(asJobTableString(v["vertexName"]), asJobTableString(v["connectorType"])))
		if !tableSourcePlugin(plugin) {
			continue
		}
		paths := extractVertexTablePaths(v["tablePaths"])
		if len(paths) == 0 || len(paths) == 1 && strings.EqualFold(paths[0], "default.default.default") {
			return true
		}
	}
	return false
}

func tableSourcePlugin(plugin string) bool {
	switch strings.ToLower(plugin) {
	case "mysql-cdc", "oracle-cdc", "postgres-cdc", "sqlserver-cdc", "db2-cdc", "opengauss-cdc", "mongodb-cdc", "tidb-cdc", "jdbc", "iceberg", "paimon", "tablestore":
		return true
	}
	return false
}

func (s *Service) refreshSourceTables(ctx context.Context, job *JobInstance, submitted bool) bool {
	actor := executionapp.Actor{UserID: uint64(job.CreatedBy)}
	if !EvaluateJobPermissions(job, nil, actor).CanView {
		return false
	}
	read, cancel := context.WithTimeout(ctx, sourceIndexTimeout)
	result := s.jobSourceMetadata(read, actor, job, metadataQuery{background: true})
	cancel()
	update, complete := checkpointTableUpdate(job, result)
	if len(update.rows) > 0 {
		return s.saveSourceTables(ctx, update) && complete
	}
	if submitted && job.Status == JobStatusRunning && job.FinishedAt == nil && time.Since(*job.StartedAt) <= sourcePlanWindow &&
		s.configToolClient != nil && s.configToolResolver != nil && s.repo.uniqueMetadataRun(ctx, job, job.ClusterID) {
		planCtx, stop := context.WithTimeout(ctx, sourceIndexTimeout)
		defer stop()
		endpoint := s.resolveJobPlanEndpoint(planCtx, job.ClusterID, nil)
		if endpoint == nil {
			return false
		}
		plan, err := s.configToolClient.InspectWebUIDAG(planCtx, endpoint, &ConfigToolContentRequest{
			Content:       stringValue(job.SubmitSpec, "submitted_content"),
			ContentFormat: normalizeSubmitFormat(stringValue(job.SubmitSpec, "submitted_format", "format")),
		})
		if err == nil && planCtx.Err() == nil {
			s.saveSourceTables(ctx, planTableUpdate(job, plan))
		}
	}
	return false
}

func (s *Service) saveSourceTables(ctx context.Context, update *sourceTableUpdate) bool {
	if len(update.rows) == 0 || ctx.Err() != nil {
		return false
	}
	if err := writeJobTables(s.repo.db.WithContext(ctx), update.job.ID, nil, update); err != nil {
		if err != ErrJobStatusChanged {
			logger.Warn(ctx, "sync source index update failed", zap.Uint("job_id", update.job.ID))
		}
		return false
	}
	return true
}
