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

	"github.com/LeonYoah/stx/internal/config"
)

const (
	jobObsCollectorInterval       = 60 * time.Second
	jobObsCollectorWindowMs int64 = 180000
)

func (s *Service) StartJobObservabilityCollector(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(jobObsCollectorInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.collectJobObservabilityMetrics(withActiveJobSnapshot(ctx))
			}
		}
	}()
}

func (s *Service) collectJobObservabilityMetrics(ctx context.Context) {
	if config.Config == nil || !config.Config.Observability.Enabled {
		return
	}
	if s.repo == nil || s.engineClient == nil {
		return
	}
	jobs, err := s.listActiveJobInstances(ctx, 500)
	if err != nil || len(jobs) == 0 {
		return
	}
	exporter := getJobPrometheusExporter()
	external := map[uint][]jobObservation{}
	for _, job := range jobs {
		if job == nil || job.ExternalNextID != nil || job.ExternalRunPending || !isRealtimeObservableStatus(job.Status) {
			continue
		}
		obs := jobObservation{job: job}
		if strings.TrimSpace(job.EngineJobID) != "" && !(job.Source == JobSourceExternal && externalHasPrevious(job)) {
			ep := s.resolveJobRuntimeEndpoint(ctx, job)
			if ep != nil && !isEngineEndpointV1(ep) {
				if overview, err := s.jobCheckpointOverview(ctx, ep, job); err == nil && checkpointInRun(job, overview, nil) {
					obs.overview = overview
				}
			}
		}
		if jobHasEngineObservability(job) {
			if result, err := s.getJobRealtime(ctx, job, jobObsCollectorWindowMs); err == nil && result != nil && result.Available {
				obs.realtime = result
			}
		}
		if job.Source != JobSourceExternal {
			obs.publish(exporter)
			continue
		}
		if obs.overview != nil || obs.realtime != nil {
			external[job.ClusterID] = append(external[job.ClusterID], obs)
		}
	}
	for clusterID, batch := range external {
		s.publishExternalMetrics(ctx, clusterID, batch, exporter)
	}
}

type jobObservation struct {
	job      *JobInstance
	overview *EngineCheckpointOverview
	realtime *JobRealtimeResult
}

func (s *Service) publishExternalMetrics(ctx context.Context, clusterID uint, batch []jobObservation, exporter *jobPrometheusExporter) {
	ep := s.resolveJobRuntimeEndpoint(ctx, batch[0].job)
	if ep == nil {
		return
	}
	running, err := s.engineClient.ListRunningJobs(ctx, ep)
	if err != nil {
		return
	}
	finished, err := s.engineClient.ListFinishedJobs(ctx, ep, "")
	if err != nil {
		return
	}
	_, groups := externalObservations(ctx, clusterID, running, finished)
	ids := make([]uint, len(batch))
	for i, obs := range batch {
		ids[i] = obs.job.ID
	}
	var heads []JobInstance
	if err = s.repo.db.WithContext(ctx).Select("id,external_revision").Where("id IN ? AND external_next_id IS NULL AND external_run_pending = ?", ids, false).Find(&heads).Error; err != nil {
		return
	}
	revisions := map[uint]uint64{}
	for _, head := range heads {
		revisions[head.ID] = head.ExternalRevision
	}
	for _, obs := range batch {
		job := obs.job
		rev, ok := revisions[job.ID]
		rows := groups[job.EngineJobID]
		if !ok || rev != job.ExternalRevision || len(rows) == 0 {
			continue
		}
		latest := rows[len(rows)-1]
		if latest.conflict || isFinalEngineJobStatus(latest.item.JobStatus) || !sameExternalRun(ctx, job, engineListItemToInfo(latest.item)) {
			continue
		}
		if len(rows) > 1 {
			obs.overview = nil
		}
		obs.publish(exporter)
	}
}

func (obs jobObservation) publish(exporter *jobPrometheusExporter) {
	job := obs.job
	if obs.realtime != nil {
		exporter.observeRealtime(job, obs.realtime.Vertices, obs.realtime.Edges)
	}
	overview := obs.overview
	if overview == nil {
		return
	}
	var latestDur float64 = -1
	var failedTotal float64
	var latestTs int64
	for _, pipe := range overview.Pipelines {
		if pipe == nil {
			continue
		}
		if pipe.Counts != nil {
			failedTotal += float64(pipe.Counts["FAILED"] + pipe.Counts["failed"] + pipe.Counts["Failed"])
		}
		if cp := pipe.LatestCompleted; cp != nil {
			if cp.CompletedTimestamp >= latestTs {
				latestTs = cp.CompletedTimestamp
				latestDur = float64(cp.DurationMillis) / 1000.0
			}
		}
		if cp := pipe.LatestFailed; cp != nil {
			if pipe.Counts == nil {
				failedTotal++
			}
		}
	}
	exporter.observeCheckpoint(job, latestDur, failedTotal)
}

func (cp *EngineCheckpoint) withoutPlaceholder() *EngineCheckpoint {
	if cp != nil && cp.emptyObject {
		return nil
	}
	return cp
}

func (s *Service) jobCheckpointOverview(ctx context.Context, endpoint *EngineEndpoint, job *JobInstance) (*EngineCheckpointOverview, error) {
	overview, err := s.engineClient.GetJobCheckpointOverview(ctx, endpoint, job.EngineJobID)
	if err != nil || overview == nil || job.Source != JobSourceExternal {
		return overview, err
	}
	clean := *overview
	clean.Pipelines = make([]*EngineCheckpointPipeline, len(overview.Pipelines))
	for i, pipe := range overview.Pipelines {
		if pipe == nil {
			continue
		}
		p := *pipe
		p.LatestCompleted = p.LatestCompleted.withoutPlaceholder()
		p.LatestFailed = p.LatestFailed.withoutPlaceholder()
		p.LatestSavepoint = p.LatestSavepoint.withoutPlaceholder()
		clean.Pipelines[i] = &p
	}
	return &clean, nil
}

func checkpointInRun(job *JobInstance, overview *EngineCheckpointOverview, history []*EngineCheckpointRecord) bool {
	if job.Source != JobSourceExternal {
		return true
	}
	if externalHasPrevious(job) || job.ExternalRunPending || job.ExternalNextID != nil || runStart(job) == 0 {
		return false
	}
	validTime := func(ms int64) bool {
		return ms >= runStart(job)*1000 && (job.FinishedAt == nil || ms < externalEventEnd(job))
	}
	valid := func(cp *EngineCheckpoint) bool {
		if cp == nil {
			return true
		}
		if cp.TriggerTimestamp == 0 {
			return validTime(cp.CompletedTimestamp)
		}
		return validTime(cp.TriggerTimestamp) && (cp.CompletedTimestamp == 0 || validTime(cp.CompletedTimestamp))
	}
	validRows := func(rows []*EngineCheckpointRecord) bool {
		for _, row := range rows {
			if row == nil || row.Checkpoint == nil || !valid(row.Checkpoint) {
				return false
			}
		}
		return true
	}
	if overview != nil {
		if overview.JobID != "" && overview.JobID != job.EngineJobID {
			return false
		}
		for _, pipe := range overview.Pipelines {
			if pipe == nil {
				continue
			}
			if !valid(pipe.LatestCompleted) || !valid(pipe.LatestFailed) || !valid(pipe.LatestSavepoint) || !validRows(pipe.History) {
				return false
			}
			for _, cp := range pipe.InProgress {
				if cp != nil && !validTime(cp.TriggerTimestamp) {
					return false
				}
			}
		}
	}
	return validRows(history)
}
