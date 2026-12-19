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
	"errors"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

const (
	jobFinalMetricsGiveUpFails       = 3
	jobFinalMetricsGiveUpAge         = 2 * time.Minute
	jobTerminalMetricsBackfillWindow = 24 * time.Hour
	appFastReconcileInterval         = 2500 * time.Millisecond
	appFastReconcileWindow           = 60 * time.Second
)

func (s *Service) StartJobReconciler(ctx context.Context) {
	if s == nil || s.repo == nil || s.engineClient == nil {
		return
	}
	intervalSeconds := 10
	if config.Config != nil {
		if config.Config.Sync.JobReconcilerIntervalSeconds < 0 {
			return
		}
		if config.Config.Sync.JobReconcilerIntervalSeconds > 0 {
			intervalSeconds = config.Config.Sync.JobReconcilerIntervalSeconds
		}
	}
	interval := time.Duration(intervalSeconds) * time.Second
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		fastTicker := time.NewTicker(appFastReconcileInterval)
		defer fastTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.reconcileActiveJobs(withActiveJobSnapshot(ctx))
			case <-fastTicker.C:
				if s.hasDueFastReconcileAppJobs(s.appFastReconcile.clock()) {
					_ = s.reconcileYoungApplicationJobs(ctx)
				}
			}
		}
	}()
}

func (s *Service) trackFastReconcileAppJob(job *JobInstance) {
	if s == nil || job == nil || job.ID == 0 || !isApplicationJob(job) || isFinalNormalizedJobStatus(job.Status) {
		return
	}
	started := job.CreatedAt
	if job.StartedAt != nil && !job.StartedAt.IsZero() {
		started = *job.StartedAt
	}
	now := s.appFastReconcile.clock()
	if started.IsZero() {
		started = now
	}
	deadline := started.Add(appFastReconcileWindow)
	if !now.Before(deadline) {
		return
	}
	s.appFastReconcile.track(job.ID, deadline)
}

func (s *Service) untrackFastReconcileAppJob(jobID uint) {
	if s == nil || jobID == 0 {
		return
	}
	s.appFastReconcile.untrack(jobID)
}

func (s *Service) hasDueFastReconcileAppJobs(now time.Time) bool {
	if s == nil {
		return false
	}
	return s.appFastReconcile.hasActive(now)
}

func (s *Service) reconcileYoungApplicationJobs(ctx context.Context) error {
	if s == nil || s.repo == nil {
		return nil
	}
	now := s.appFastReconcile.clock()
	ids := s.appFastReconcile.activeJobIDs(now)
	if len(ids) == 0 {
		return nil
	}
	taskCluster := map[uint]uint{}
	appGrouped := map[uint][]*JobInstance{}
	for _, jobID := range ids {
		job, err := s.repo.GetJobInstanceByID(ctx, jobID)
		if err != nil || job == nil || !isApplicationJob(job) || isFinalNormalizedJobStatus(job.Status) {
			s.appFastReconcile.untrack(jobID)
			continue
		}
		clusterID := clusterIDForJob(ctx, s, job, taskCluster)
		if clusterID == 0 {
			s.appFastReconcile.untrack(jobID)
			continue
		}
		appGrouped[clusterID] = append(appGrouped[clusterID], job)
	}
	for clusterID, items := range appGrouped {
		cid := clusterID
		batch := items
		s.reconcile.tryDispatch(ctx, cid, func(ctx context.Context) error {
			return s.reconcileApplicationClusterJobs(ctx, cid, batch)
		}, func(err error) {
			s.finishClusterReconcile(ctx, cid, err)
		})
	}
	return nil
}

func (s *Service) reconcileActiveJobs(ctx context.Context) error {
	startedAt := time.Now()
	defer func() {
		s.observeReconcilerRound(time.Since(startedAt))
	}()
	s.backfillFailedJobErrors(ctx, time.Now())
	jobs, err := s.listActiveJobInstances(ctx, 500)
	if err != nil {
		s.observeReconcilerError()
		return err
	}
	taskCluster := map[uint]uint{}
	grouped := map[uint][]*JobInstance{}
	appGrouped := map[uint][]*JobInstance{}
	var direct []*JobInstance
	now := time.Now()
	for _, job := range jobs {
		if job == nil {
			continue
		}
		s.markCancelOverdue(ctx, job, now)
		if submitSpecExecutionMode(job.SubmitSpec) == "local" {
			if _, refreshErr := s.refreshLocalJob(ctx, job); refreshErr != nil {
				s.recordJobSyncFailure(ctx, job)
			}
			continue
		}
		clusterID := clusterIDForJob(ctx, s, job, taskCluster)
		if isApplicationJob(job) && clusterID > 0 {
			s.trackFastReconcileAppJob(job)
			appGrouped[clusterID] = append(appGrouped[clusterID], job)
			continue
		}
		if clusterID == 0 {
			if endpointFromSubmitSpec(job.SubmitSpec) == nil {
				continue
			}
			direct = append(direct, job)
			continue
		}
		grouped[clusterID] = append(grouped[clusterID], job)
	}
	if len(direct) > 0 {
		s.reconcile.tryDispatch(ctx, directEndpointReconcileKey, func(ctx context.Context) error {
			for _, job := range direct {
				_ = s.reconcileClusterJobs(ctx, 0, []*JobInstance{job})
			}
			return nil
		}, func(err error) {
			s.reconcile.finish(directEndpointReconcileKey, err, reconcileInterval(), reconcileMaxBackoff())
		})
	}
	for clusterID, items := range appGrouped {
		cid := clusterID
		batch := items
		s.reconcile.tryDispatch(ctx, cid, func(ctx context.Context) error {
			return s.reconcileApplicationClusterJobs(ctx, cid, batch)
		}, func(err error) {
			s.finishClusterReconcile(ctx, cid, err)
		})
	}
	channels := s.eventChannelSnapshot(ctx)
	discovery := s.externalDiscoveryClusters(ctx)
	for clusterID, items := range grouped {
		discover := discovery[clusterID]
		forceDiscovery := discover && s.externalDiscoveryDue(clusterID, now)
		s.reconcile.tryDispatch(ctx, clusterID, func(ctx context.Context) error {
			if s.useEventModeReconcile(ctx, clusterID, channels) && !s.fullReconcileDue(clusterID) && !forceDiscovery {
				return s.reconcileClusterJobsLight(ctx, clusterID, items)
			}
			if err := s.reconcileClusterPass(ctx, clusterID, items, discover); err != nil {
				return err
			}
			s.markFullReconcile(clusterID)
			return nil
		}, func(err error) {
			s.finishClusterReconcile(ctx, clusterID, err)
		})
	}
	for clusterID := range discovery {
		if _, ok := grouped[clusterID]; ok || !s.externalDiscoveryDue(clusterID, now) {
			continue
		}
		s.reconcile.tryDispatch(ctx, clusterID, func(ctx context.Context) error {
			return s.reconcileClusterPass(ctx, clusterID, nil, true)
		}, func(err error) {
			s.finishClusterReconcile(ctx, clusterID, err)
		})
	}
	s.startTerminalMetricsBackfill(ctx)
	return nil
}

func (s *Service) finishClusterReconcile(ctx context.Context, clusterID uint, err error) {
	outcome := s.reconcile.finish(clusterID, err, reconcileInterval(), reconcileMaxBackoff())
	if err != nil {
		s.observeReconcilerError()
	}
	if outcome.EnteredBackoff {
		s.observeReconcilerBackoffDelta(1)
	}
	if outcome.Recovered {
		s.observeReconcilerBackoffDelta(-1)
	}
	s.reportClusterStatus(clusterID, outcome, err)
	switch {
	case outcome.EnteredBackoff:
		logger.WarnF(ctx, "[Sync] cluster engine queries failed, backing off reconcile: cluster=%d reason=%v next_attempt_at=%s",
			clusterID, err, outcome.NextAttemptAt.UTC().Format(time.RFC3339))
	case outcome.Recovered:
		logger.InfoF(ctx, "[Sync] cluster engine queries recovered, reconcile back to normal: cluster=%d failed_passes=%d since=%s",
			clusterID, outcome.ConsecutiveAborts, outcome.FirstFailureAt.UTC().Format(time.RFC3339))
	}
}

func (s *Service) clusterReconcileBackingOff(ctx context.Context, job *JobInstance) bool {
	clusterID := clusterIDForJob(ctx, s, job, map[uint]uint{})
	return clusterID != 0 && s.reconcile.inBackoff(clusterID)
}

func (s *Service) recordRemainingSyncFailures(ctx context.Context, jobs []*JobInstance) {
	for _, job := range jobs {
		if job == nil || strings.TrimSpace(job.EngineJobID) == "" {
			continue
		}
		s.recordJobSyncFailure(ctx, job)
	}
}

const (
	eventModeUnwatchedRefreshInterval = 30 * time.Second
)

func eventModeFullReconcileInterval() time.Duration {
	if config.Config == nil {
		return 0
	}
	seconds := config.Config.Sync.JobReconcilerEventModeIntervalSeconds
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func (s *Service) eventChannelSnapshot(ctx context.Context) map[uint]*EngineEventChannel {
	snapshot := map[uint]*EngineEventChannel{}
	if s == nil || s.repo == nil || eventModeFullReconcileInterval() <= 0 {
		return snapshot
	}
	channels, err := s.repo.ListEngineEventChannels(ctx)
	if err != nil {
		return snapshot
	}
	for _, channel := range channels {
		if channel != nil {
			snapshot[channel.ClusterID] = channel
		}
	}
	return snapshot
}

func (s *Service) useEventModeReconcile(ctx context.Context, clusterID uint, channels map[uint]*EngineEventChannel) bool {
	channel := channels[clusterID]
	if clusterID == 0 || channel == nil || !channel.ReportNonTerminal || eventChannelState(channel) != EventChannelStateHealthy {
		return false
	}
	return seatunnel.SupportsNonTerminalJobStateEvents(s.clusterVersion(ctx, clusterID))
}

func (s *Service) fullReconcileDue(clusterID uint) bool {
	interval := eventModeFullReconcileInterval()
	if interval <= 0 {
		return true
	}
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	last, ok := state.lastFullReconcile[clusterID]
	return !ok || state.clock().Sub(last) >= interval
}

func (s *Service) markFullReconcile(clusterID uint) {
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.lastFullReconcile == nil {
		state.lastFullReconcile = map[uint]time.Time{}
	}
	state.lastFullReconcile[clusterID] = state.clock()
}

func (s *Service) reconcileClusterJobsLight(ctx context.Context, clusterID uint, jobs []*JobInstance) error {
	now := s.events.clock()
	var due []*JobInstance
	for _, job := range jobs {
		if job == nil || job.Status != JobStatusRunning || strings.TrimSpace(job.EngineJobID) == "" {
			continue
		}
		stale := job.LastSyncedAt == nil || now.Sub(*job.LastSyncedAt) >= eventModeUnwatchedRefreshInterval
		if s.jobWatchedRecently(job.ID) || stale {
			due = append(due, job)
		}
	}
	if len(due) == 0 {
		return nil
	}
	endpointCache := newJobEndpointResolveCache()
	if s.runtimeResolver != nil && clusterID > 0 {
		var resolved *EngineEndpoint
		if ep, err := s.runtimeResolver.ResolveEngineEndpoint(ctx, clusterID, nil); err == nil {
			resolved = ep
		}
		endpointCache.clusters[clusterID] = resolved
	}
	for i, job := range due {
		target := s.resolveJobEngineEndpointCached(ctx, job, endpointCache)
		if target == nil {
			s.recordJobSyncFailure(ctx, job)
			continue
		}
		detail, err := s.engineClient.GetJobInfo(ctx, target, strings.TrimSpace(job.EngineJobID))
		if err != nil {
			s.recordJobSyncFailure(ctx, job)
			if isEngineTransportError(err) {
				s.recordRemainingSyncFailures(ctx, due[i+1:])
				return err
			}
			continue
		}
		if _, err := s.applyEngineJobInfoUpdate(ctx, job, detail); err != nil {
			s.recordJobSyncFailure(ctx, job)
		}
	}
	return nil
}

func clusterIDForJob(ctx context.Context, s *Service, job *JobInstance, cache map[uint]uint) uint {
	if job == nil {
		return 0
	}
	if id := uintValue(job.SubmitSpec, "cluster_id"); id > 0 {
		return id
	}
	if job.ClusterID > 0 {
		return job.ClusterID
	}
	if job.TaskID == 0 || s == nil || s.repo == nil {
		return 0
	}
	if cached, ok := cache[job.TaskID]; ok {
		return cached
	}
	task, err := s.repo.GetTaskByID(ctx, job.TaskID)
	if err != nil || task == nil {
		return 0
	}
	if cache != nil {
		cache[job.TaskID] = task.ClusterID
	}
	return task.ClusterID
}

var errReconcileNoEndpoint = errors.New("sync: no usable engine endpoint")

func (s *Service) reconcileClusterJobs(ctx context.Context, clusterID uint, jobs []*JobInstance) error {
	return s.reconcileClusterPass(ctx, clusterID, jobs, false)
}

func (s *Service) reconcileClusterPass(ctx context.Context, clusterID uint, jobs []*JobInstance, discover bool) error {
	discover = discover && clusterID > 0
	if len(jobs) == 0 && !discover {
		return nil
	}
	if discover {
		defer s.markExternalDiscoveryRun(clusterID, time.Now())
	}
	var endpoint *EngineEndpoint
	if s.runtimeResolver != nil {
		resolved, err := s.runtimeResolver.ResolveEngineEndpoint(ctx, clusterID, nil)
		if err == nil {
			endpoint = resolved
		}
	}
	if endpoint == nil {
		for _, job := range jobs {
			endpoint = endpointFromSubmitSpec(job.SubmitSpec)
			if endpoint != nil {
				break
			}
		}
	}
	if endpoint == nil {
		for _, job := range jobs {
			s.recordJobSyncFailure(ctx, job)
		}
		return errReconcileNoEndpoint
	}

	running, runErr := s.engineClient.ListRunningJobs(ctx, endpoint)
	if runErr != nil {
		for _, job := range jobs {
			s.recordJobSyncFailure(ctx, job)
		}
		return runErr
	}
	runningMap := map[string]*EngineJobListItem{}
	for _, item := range running {
		if item == nil {
			continue
		}
		runningMap[strings.TrimSpace(item.JobID)] = item
	}

	finished, finErr := s.listFinishedJobsOnce(ctx, endpoint)
	if finErr != nil {
		s.recordRemainingSyncFailures(ctx, jobs)
		return finErr
	}
	finishedMap := map[string]*EngineJobListItem{}
	for _, item := range finished {
		if item == nil {
			continue
		}
		finishedMap[strings.TrimSpace(item.JobID)] = item
	}
	if discover {
		defer func() {
			if err := s.discoverExternalJobs(ctx, clusterID, endpoint, running, finished); err != nil {
				logger.WarnF(ctx, "[Sync] external job discovery failed: cluster=%d err=%v", clusterID, err)
			}
		}()
	}

	endpointCache := newJobEndpointResolveCache()
	if clusterID > 0 {
		endpointCache.clusters[clusterID] = endpoint
	}
	jobDetailEndpoint := func(job *JobInstance) *EngineEndpoint {
		if resolved := s.resolveJobEngineEndpointCached(ctx, job, endpointCache); resolved != nil {
			return resolved
		}
		return endpoint
	}

	for i, job := range jobs {
		if job == nil {
			continue
		}
		engineJobID := strings.TrimSpace(job.EngineJobID)
		if engineJobID == "" {
			continue
		}
		if item, ok := runningMap[engineJobID]; ok {
			if item.Metrics != nil {
				if _, err := s.applyEngineJobInfoUpdate(ctx, job, engineListItemToInfo(item)); err != nil {
					s.recordJobSyncFailure(ctx, job)
				}
				continue
			}
			detail, detailErr := s.engineClient.GetJobInfo(ctx, jobDetailEndpoint(job), engineJobID)
			if detailErr != nil {
				if _, err := s.applyEngineJobInfoUpdate(ctx, job, engineListItemToInfo(item)); err != nil {
					s.recordJobSyncFailure(ctx, job)
				}
				if isEngineTransportError(detailErr) {
					s.recordRemainingSyncFailures(ctx, jobs[i+1:])
					return detailErr
				}
				continue
			}
			if _, err := s.applyEngineJobInfoUpdate(ctx, job, detail); err != nil {
				s.recordJobSyncFailure(ctx, job)
			}
			continue
		}
		if item, ok := finishedMap[engineJobID]; ok {
			info := engineListItemToInfo(item)
			if item.Metrics != nil {
				if _, err := s.applyEngineJobInfoUpdate(ctx, job, info); err != nil {
					s.recordJobSyncFailure(ctx, job)
				}
				continue
			}
			detail, detailErr := s.engineClient.GetJobInfo(ctx, jobDetailEndpoint(job), engineJobID)
			if detailErr != nil {
				s.recordJobSyncFailure(ctx, job)
				giveUp := hasFinalMetricsLog(job.ResultPreview) ||
					job.SyncFailCount >= jobFinalMetricsGiveUpFails ||
					time.Since(job.UpdatedAt) >= jobFinalMetricsGiveUpAge
				if giveUp {
					if _, err := s.applyEngineJobInfoUpdate(ctx, job, info); err != nil {
						s.recordJobSyncFailure(ctx, job)
					}
				}
				if isEngineTransportError(detailErr) {
					s.recordRemainingSyncFailures(ctx, jobs[i+1:])
					return detailErr
				}
				continue
			}
			if _, err := s.applyEngineJobInfoUpdate(ctx, job, detail); err != nil {
				s.recordJobSyncFailure(ctx, job)
			}
			continue
		}
		if time.Since(job.UpdatedAt) < 15*time.Second {
			continue
		}
		detail, detailErr := s.engineClient.GetJobInfo(ctx, jobDetailEndpoint(job), engineJobID)
		if detailErr != nil {
			s.recordJobSyncFailure(ctx, job)
			if isEngineTransportError(detailErr) {
				s.recordRemainingSyncFailures(ctx, jobs[i+1:])
				return detailErr
			}
			continue
		}
		if engineJobInfoLooksOrphaned(detail) {
			if submitOutcomeIsUnknown(job) {
				if submitOutcomePending(job, time.Now()) {
					continue
				}
				s.expireUnknownSubmit(ctx, job, engineJobID)
				continue
			}
			if time.Since(job.CreatedAt) < 30*time.Second {
				continue
			}
			orphaned := &EngineJobInfo{
				JobID:        engineJobID,
				JobStatus:    "FAILED",
				ErrorMsg:     locale.Pick(ctx, "引擎已无此作业（集群重启或历史过期）", "engine no longer has this job (cluster restart or history expired)"),
				FinishedTime: time.Now().UTC().Format(time.RFC3339),
			}
			if _, err := s.applyEngineJobInfoUpdate(ctx, job, orphaned); err != nil {
				s.recordJobSyncFailure(ctx, job)
			}
			continue
		}
		if _, err := s.applyEngineJobInfoUpdate(ctx, job, detail); err != nil {
			s.recordJobSyncFailure(ctx, job)
		}
	}
	return nil
}

func (s *Service) listFinishedJobsOnce(ctx context.Context, endpoint *EngineEndpoint) ([]*EngineJobListItem, error) {
	items, err := s.engineClient.ListFinishedJobs(ctx, endpoint, "")
	if err == nil {
		return items, nil
	}
	if isEngineTransportError(err) {
		return nil, err
	}
	var out []*EngineJobListItem
	for _, state := range []string{"FINISHED", "FAILED", "CANCELED", "CANCELLED", "SAVEPOINT_DONE"} {
		stateItems, stateErr := s.engineClient.ListFinishedJobs(ctx, endpoint, state)
		if stateErr != nil {
			if isEngineTransportError(stateErr) {
				return nil, stateErr
			}
			continue
		}
		out = append(out, stateItems...)
	}
	return out, nil
}

func (s *Service) expireUnknownSubmit(ctx context.Context, job *JobInstance, engineJobID string) {
	now := time.Now()
	markSubmitOutcome(job, submitOutcomeExpired, now)
	if err := s.repo.UpdateJobSyncMetadata(ctx, job.ID, applyJobDerivedUpdates(job, map[string]any{"submit_spec": job.SubmitSpec})); err != nil {
		s.recordJobSyncFailure(ctx, job)
		return
	}
	expired := &EngineJobInfo{
		JobID:        engineJobID,
		JobStatus:    "FAILED",
		ErrorMsg:     submitOutcomeExpiredMessage(job),
		FinishedTime: now.UTC().Format(time.RFC3339),
	}
	updated, err := s.applyEngineJobInfoUpdate(ctx, job, expired)
	if err != nil {
		s.recordJobSyncFailure(ctx, job)
		return
	}
	logger.WarnF(ctx, "[Sync] unknown submit outcome expired, job marked failed: job=%d task=%d engine_job_id=%s",
		job.ID, job.TaskID, engineJobID)
	if updated != nil && updated.Status == JobStatusFailed {
		s.reportSubmitExpired(ctx, updated)
	}
}

func (s *Service) markCancelOverdue(ctx context.Context, job *JobInstance, now time.Time) {
	if !isCancelOverdue(job, now) || strings.TrimSpace(stringValue(job.ResultPreview, cancelOverdueAtKey)) != "" {
		return
	}
	job.ResultPreview[cancelOverdueAtKey] = now.UTC().Format(time.RFC3339)
	if err := s.repo.UpdateJobStatus(ctx, job.ID, []JobStatus{job.Status}, applyJobDerivedUpdates(job, map[string]any{"result_preview": job.ResultPreview})); err != nil {
		return
	}
	logger.WarnF(ctx, "[Sync] job did not stop before its stop deadline: job=%d task=%d engine_job_id=%s deadline=%s",
		job.ID, job.TaskID, strings.TrimSpace(job.EngineJobID), stringValue(job.ResultPreview, cancelDeadlineKey))
	s.reportStopOverdue(ctx, job)
}

func (s *Service) startTerminalMetricsBackfill(ctx context.Context) {
	if s == nil || s.repo == nil || s.engineClient == nil || !s.reconcile.tryStartBackfill() {
		return
	}
	go func() {
		defer s.reconcile.finishBackfill()
		s.backfillTerminalJobFinalMetrics(ctx)
	}()
}

func (s *Service) backfillTerminalJobFinalMetrics(ctx context.Context) {
	if s == nil || s.repo == nil || s.engineClient == nil {
		return
	}
	jobs, err := s.repo.ListRecentTerminalJobInstances(ctx, 100, time.Now().UTC().Add(-jobTerminalMetricsBackfillWindow))
	if err != nil || len(jobs) == 0 {
		return
	}
	unreachable := map[string]bool{}
	endpointCache := newJobEndpointResolveCache()
	for _, job := range jobs {
		if job == nil || isApplicationJob(job) || hasFinalMetricsLog(job.ResultPreview) {
			continue
		}
		if strings.TrimSpace(job.EngineJobID) == "" {
			continue
		}
		clusterID := clusterIDForJob(ctx, s, job, endpointCache.taskCluster)
		if clusterID > 0 && s.reconcile.inBackoff(clusterID) {
			continue
		}
		endpoint := s.resolveJobEngineEndpointCached(ctx, job, endpointCache)
		if endpoint == nil || unreachable[endpoint.BaseURL] {
			continue
		}
		detail, detailErr := s.engineClient.GetJobInfo(ctx, endpoint, strings.TrimSpace(job.EngineJobID))
		if detailErr != nil || detail == nil {
			if isEngineTransportError(detailErr) {
				unreachable[endpoint.BaseURL] = true
			}
			continue
		}
		if _, applyErr := s.applyEngineJobInfoUpdate(ctx, job, detail); applyErr != nil {
			_ = applyErr
		}
	}
}

func engineJobInfoLooksOrphaned(info *EngineJobInfo) bool {
	if info == nil {
		return true
	}
	if strings.TrimSpace(info.JobStatus) != "" {
		return false
	}
	return strings.TrimSpace(info.CreateTime) == "" &&
		strings.TrimSpace(info.FinishedTime) == "" &&
		info.Metrics == nil &&
		info.JobDag == nil
}
