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
	"slices"
	"strings"
	gosync "sync"
	"sync/atomic"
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
	reconcileActiveJobsPageSize      = 500
	reconcileDetailWorkerLimit       = 8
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
	go func() {
		if err := s.repairExternalEventHistory(ctx); err != nil && ctx.Err() == nil {
			logger.WarnF(ctx, "[Sync] repairing external event history failed: %v", err)
		}
	}()
	interval := time.Duration(intervalSeconds) * time.Second
	go s.runSourceTableIndexer(ctx, sourceIndexInterval)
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
		if !s.tryAcquireClusterReconcileLease(ctx, cid) {
			continue
		}
		batch := items
		s.reconcile.tryDispatch(ctx, cid, func(ctx context.Context) error {
			return s.reconcileApplicationClusterJobs(ctx, cid, batch)
		}, func(err error) {
			s.finishClusterReconcile(ctx, cid, err)
		})
	}
	return nil
}

func (s *Service) listAllActiveJobInstances(ctx context.Context, pageSize int) ([]*JobInstance, error) {
	if s == nil || s.repo == nil {
		return nil, nil
	}
	if pageSize <= 0 {
		pageSize = reconcileActiveJobsPageSize
	}
	var (
		all    []*JobInstance
		cursor uint
	)
	for {
		page, err := s.repo.listReconcileJobsAfterID(ctx, cursor, pageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		lastID := page[len(page)-1].ID
		if len(page) < pageSize || lastID <= cursor {
			break
		}
		cursor = lastID
	}
	return all, nil
}

func (s *Service) reconcileActiveJobs(ctx context.Context) error {
	startedAt := time.Now()
	defer func() {
		s.observeReconcilerRound(time.Since(startedAt))
	}()
	s.backfillFailedJobErrors(ctx, time.Now())
	jobs, err := s.listAllActiveJobInstances(ctx, reconcileActiveJobsPageSize)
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
	leased := map[uint]bool{}
	hasClusterLease := func(clusterID uint) bool {
		if clusterID == 0 {
			return true
		}
		if ok, checked := leased[clusterID]; checked {
			return ok
		}
		ok := s.tryAcquireClusterReconcileLease(ctx, clusterID)
		leased[clusterID] = ok
		return ok
	}
	for clusterID, items := range appGrouped {
		cid := clusterID
		if !hasClusterLease(cid) {
			continue
		}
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
		if !hasClusterLease(clusterID) {
			continue
		}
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
		if !hasClusterLease(clusterID) {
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
		if job == nil || job.ExternalRunPending || job.Status != JobStatusRunning || strings.TrimSpace(job.EngineJobID) == "" {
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
	previousMissing := map[uint]uint64{}
	known := map[string]bool{}
	for _, job := range jobs {
		if job != nil && job.Source == JobSourceExternal {
			if job.ClusterID == clusterID && job.TaskID == 0 && job.ExternalNextID == nil {
				known[job.EngineJobID] = true
			}
			if rev, ok := s.external.missing.LoadAndDelete(job.ID); ok {
				previousMissing[job.ID] = rev.(uint64)
			}
		}
	}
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

	finished, complete, finErr := s.listFinishedJobsOnce(ctx, endpoint)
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
	var observations map[string][]externalObservation
	if discover || (clusterID > 0 && len(known) != 0) {
		var ids []string
		ids, observations = externalObservations(ctx, clusterID, running, finished)
		if !discover {
			ids = slices.DeleteFunc(ids, func(id string) bool { return !known[id] })
		}
		defer func() {
			if err := s.discoverExternalObservations(ctx, clusterID, endpoint, ids, observations, discover); err != nil {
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

	type reconcileDetailKind uint8
	const (
		reconcileDetailRunning reconcileDetailKind = iota
		reconcileDetailFinished
		reconcileDetailOrphanCheck
	)
	type reconcileDetailTask struct {
		kind        reconcileDetailKind
		job         *JobInstance
		listItem    *EngineJobListItem
		engineJobID string
		endpoint    *EngineEndpoint
	}

	var detailTasks []reconcileDetailTask
	for _, job := range jobs {
		if job == nil {
			continue
		}
		engineJobID := strings.TrimSpace(job.EngineJobID)
		if engineJobID == "" {
			continue
		}
		active, end := runningMap[engineJobID], finishedMap[engineJobID]
		if job.Source == JobSourceExternal && (active != nil || end != nil) {
			if job.ExternalRunPending {
				continue
			}
			if observations == nil {
				_, observations = externalObservations(ctx, clusterID, running, finished)
			}
			rows := observations[engineJobID]
			if len(rows) == 0 {
				continue
			}
			latest := rows[len(rows)-1]
			if latest.start == 0 && !latest.conflict && known[engineJobID] && clusterID > 0 {
				continue
			}
			if latest.conflict || latest.start == 0 || runStart(job) == 0 {
				_ = s.setRunPending(ctx, job, true)
				continue
			}
			if latest.start > runStart(job) {
				for _, previous := range rows[:len(rows)-1] {
					if previous.start != runStart(job) || previous.conflict || !isFinalEngineJobStatus(previous.item.JobStatus) || engineStart(ctx, clusterID, previous.item.FinishedTime) > latest.start {
						continue
					}
					if _, err := s.applyEngineJobInfoUpdate(ctx, job, engineListItemToInfo(previous.item)); err != nil {
						s.recordJobSyncFailure(ctx, job)
					}
					break
				}
				continue
			}
			if !sameExternalRun(ctx, job, engineListItemToInfo(latest.item)) {
				continue
			}
			active, end = latest.item, nil
			if isFinalEngineJobStatus(latest.item.JobStatus) {
				active, end = nil, latest.item
			}
		}
		if item := active; item != nil {
			if item.Metrics != nil || !s.jobWatchedRecently(job.ID) {
				if _, err := s.applyEngineJobInfoUpdate(ctx, job, engineListItemToInfo(item)); err != nil {
					s.recordJobSyncFailure(ctx, job)
				}
				continue
			}
			detailTasks = append(detailTasks, reconcileDetailTask{
				kind:        reconcileDetailRunning,
				job:         job,
				listItem:    item,
				engineJobID: engineJobID,
				endpoint:    jobDetailEndpoint(job),
			})
			continue
		}
		if item := end; item != nil {
			if item.Metrics != nil {
				if _, err := s.applyEngineJobInfoUpdate(ctx, job, engineListItemToInfo(item)); err != nil {
					s.recordJobSyncFailure(ctx, job)
				}
				continue
			}
			detailTasks = append(detailTasks, reconcileDetailTask{
				kind:        reconcileDetailFinished,
				job:         job,
				listItem:    item,
				engineJobID: engineJobID,
				endpoint:    jobDetailEndpoint(job),
			})
			continue
		}
		if time.Since(job.UpdatedAt) < 15*time.Second {
			continue
		}
		detailTasks = append(detailTasks, reconcileDetailTask{
			kind:        reconcileDetailOrphanCheck,
			job:         job,
			engineJobID: engineJobID,
			endpoint:    jobDetailEndpoint(job),
		})
	}
	if len(detailTasks) == 0 {
		return nil
	}

	workers := reconcileDetailWorkerLimit
	if len(detailTasks) < workers {
		workers = len(detailTasks)
	}
	poolCtx, cancelPool := context.WithCancel(ctx)
	defer cancelPool()

	var (
		nextIdx        atomic.Int64
		aborted        atomic.Bool
		transportErrMu gosync.Mutex
		transportErr   error
		wg             gosync.WaitGroup
	)
	recordTransportAbort := func(err error) {
		transportErrMu.Lock()
		if transportErr == nil {
			transportErr = err
		}
		transportErrMu.Unlock()
		aborted.Store(true)
		cancelPool()
	}

	wg.Add(workers)
	for worker := 0; worker < workers; worker++ {
		go func() {
			defer wg.Done()
			for {
				idx := int(nextIdx.Add(1) - 1)
				if idx >= len(detailTasks) {
					return
				}
				task := detailTasks[idx]
				if aborted.Load() {
					s.recordJobSyncFailure(ctx, task.job)
					continue
				}
				detail, detailErr := s.engineClient.GetJobInfo(poolCtx, task.endpoint, task.engineJobID)
				if detailErr != nil {
					if aborted.Load() && errors.Is(detailErr, context.Canceled) && ctx.Err() == nil {
						s.recordJobSyncFailure(ctx, task.job)
						continue
					}
					switch task.kind {
					case reconcileDetailRunning:
						if _, err := s.applyEngineJobInfoUpdate(ctx, task.job, engineListItemToInfo(task.listItem)); err != nil {
							s.recordJobSyncFailure(ctx, task.job)
						}
					case reconcileDetailFinished:
						s.recordJobSyncFailure(ctx, task.job)
						giveUp := hasFinalMetricsLog(task.job.ResultPreview) ||
							task.job.SyncFailCount >= jobFinalMetricsGiveUpFails ||
							time.Since(task.job.UpdatedAt) >= jobFinalMetricsGiveUpAge
						if giveUp {
							if _, err := s.applyEngineJobInfoUpdate(ctx, task.job, engineListItemToInfo(task.listItem)); err != nil {
								s.recordJobSyncFailure(ctx, task.job)
							}
						}
					case reconcileDetailOrphanCheck:
						s.recordJobSyncFailure(ctx, task.job)
					}
					if isEngineTransportError(detailErr) {
						recordTransportAbort(detailErr)
					}
					continue
				}
				if task.job.Source == JobSourceExternal && task.listItem != nil && !sameExternalRun(ctx, task.job, detail) {
					detail = engineListItemToInfo(task.listItem)
				}
				if task.kind == reconcileDetailOrphanCheck && engineJobInfoLooksOrphaned(detail) {
					if task.job.Source == JobSourceExternal {
						if complete && detail != nil && detail.JobID == task.engineJobID && detail.JobName == "" && detail.ErrorMsg == nil && poolCtx.Err() == nil {
							rev, seen := previousMissing[task.job.ID]
							if seen && rev == task.job.ExternalRevision {
								if err := s.endMissingExternalRun(ctx, task.job); err != nil && !errors.Is(err, ErrJobStatusChanged) {
									s.recordJobSyncFailure(ctx, task.job)
								}
							} else {
								s.external.missing.Store(task.job.ID, task.job.ExternalRevision)
							}
						} else {
							s.recordJobSyncFailure(ctx, task.job)
						}
						continue
					}
					if submitOutcomeIsUnknown(task.job) {
						if submitOutcomePending(task.job, time.Now()) {
							continue
						}
						s.expireUnknownSubmit(ctx, task.job, task.engineJobID)
						continue
					}
					if time.Since(task.job.CreatedAt) < 30*time.Second {
						continue
					}
					orphaned := &EngineJobInfo{
						JobID:        task.engineJobID,
						JobStatus:    "FAILED",
						ErrorMsg:     locale.Pick(ctx, "引擎已无此作业（集群重启或历史过期）", "engine no longer has this job (cluster restart or history expired)"),
						FinishedTime: time.Now().UTC().Format(time.RFC3339),
					}
					if _, err := s.applyEngineJobInfoUpdate(ctx, task.job, orphaned); err != nil {
						s.recordJobSyncFailure(ctx, task.job)
					}
					continue
				}
				if _, err := s.applyEngineJobInfoUpdate(ctx, task.job, detail); err != nil {
					s.recordJobSyncFailure(ctx, task.job)
				}
			}
		}()
	}
	wg.Wait()
	return transportErr
}

func (s *Service) listFinishedJobsOnce(ctx context.Context, endpoint *EngineEndpoint) ([]*EngineJobListItem, bool, error) {
	items, err := s.engineClient.ListFinishedJobs(ctx, endpoint, "")
	if err == nil {
		return items, true, nil
	}
	if isEngineTransportError(err) {
		return nil, false, err
	}
	var out []*EngineJobListItem
	for _, state := range []string{"FINISHED", "FAILED", "CANCELED", "CANCELLED", "SAVEPOINT_DONE"} {
		stateItems, stateErr := s.engineClient.ListFinishedJobs(ctx, endpoint, state)
		if stateErr != nil {
			if isEngineTransportError(stateErr) {
				return nil, false, stateErr
			}
			continue
		}
		out = append(out, stateItems...)
	}
	return out, false, nil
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
	if job.ExternalRunPending || !isCancelOverdue(job, now) || strings.TrimSpace(stringValue(job.ResultPreview, cancelOverdueAtKey)) != "" {
		return
	}
	job.ResultPreview[cancelOverdueAtKey] = now.UTC().Format(time.RFC3339)
	if err := s.repo.updateObservedJob(ctx, job, []JobStatus{job.Status}, applyJobDerivedUpdates(job, map[string]any{"result_preview": job.ResultPreview})); err != nil {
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
		if job == nil || job.ExternalNextID != nil || job.ExternalRunPending || isApplicationJob(job) || hasFinalMetricsLog(job.ResultPreview) {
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
