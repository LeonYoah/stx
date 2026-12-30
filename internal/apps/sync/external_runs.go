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
	"sort"
	"strings"
	stdsync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"gorm.io/gorm"
)

type ExternalRun struct {
	ID         uint       `json:"id"`
	Status     JobStatus  `json:"status"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

func (r *Repository) externalRuns(ctx context.Context, job *JobInstance) ([]ExternalRun, error) {
	var runs []ExternalRun
	err := r.db.WithContext(ctx).Model(&JobInstance{}).Select("id,status,started_at,finished_at").Where("cluster_id = ? AND engine_job_id = ? AND source = ? AND task_id = 0", job.ClusterID, job.EngineJobID, JobSourceExternal).Order("id DESC").Scan(&runs).Error
	return runs, err
}

func externalForceStopUnconfirmed(job *JobInstance) bool {
	return job.Source == JobSourceExternal && job.Status == JobStatusCanceled && stringValue(job.ResultPreview, forceStoppedAtKey) != "" && job.ResultPreview["force_stop_verified"] != true
}

func engineStart(ctx context.Context, clusterID uint, raw string) int64 {
	if t := parseEngineJobTime(ctx, raw, clusterID); t != nil && t.Unix() > 0 {
		return t.Unix()
	}
	return 0
}

func runStart(job *JobInstance) int64 {
	if job == nil || job.StartedAt == nil {
		return 0
	}
	return job.StartedAt.Unix()
}

func trustedRunStart(ctx context.Context, job *JobInstance) bool {
	start := runStart(job)
	return start > 0 && (job.ExternalRunKey != nil || engineStart(ctx, job.ClusterID, stringValue(job.ResultPreview, "create_time")) == start)
}

func sameExternalRun(ctx context.Context, job *JobInstance, info *EngineJobInfo) bool {
	if info == nil || strings.TrimSpace(info.JobStatus) == "" || (info.JobID != "" && strings.TrimSpace(info.JobID) != job.EngineJobID) {
		return false
	}
	return trustedRunStart(ctx, job) && engineStart(ctx, job.ClusterID, info.CreateTime) == runStart(job)
}

func (s *Service) acceptEngineRun(ctx context.Context, job *JobInstance, info *EngineJobInfo) bool {
	if job.Source != JobSourceExternal {
		return true
	}
	if job.ExternalNextID != nil || job.ExternalRunPending || job.Status == JobStatusEndedUnknown {
		return false
	}
	if !sameExternalRun(ctx, job, info) {
		s.requestExternalDiscovery(job.ClusterID)
		return false
	}
	if isFinalNormalizedJobStatus(job.Status) && !externalForceStopUnconfirmed(job) {
		if normalizeJobStatus(info.JobStatus) != job.Status {
			s.requestExternalDiscovery(job.ClusterID)
			return false
		}
	}
	return true
}

func (s *Service) verifyExternalRun(ctx context.Context, job *JobInstance) error {
	return s.verifyExternalObservation(ctx, job, false)
}

func (s *Service) verifyExternalObservation(ctx context.Context, job *JobInstance, allowTerminal bool) error {
	if job.Source != JobSourceExternal {
		return nil
	}
	if job.ExternalNextID != nil || job.ExternalRunPending || job.Status == JobStatusEndedUnknown || (!allowTerminal && isFinalNormalizedJobStatus(job.Status)) {
		return ErrJobStatusChanged
	}
	ep := s.resolveJobEngineEndpoint(ctx, job)
	if ep == nil || s.engineClient == nil {
		return errReconcileNoEndpoint
	}
	info, err := s.engineClient.GetJobInfo(ctx, ep, job.EngineJobID)
	if err != nil {
		s.recordJobSyncFailure(ctx, job)
		return ErrJobStatusChanged
	}
	if !sameExternalRun(ctx, job, info) || (isFinalEngineJobStatus(info.JobStatus) || isFinalNormalizedJobStatus(job.Status)) && (!allowTerminal || job.Status != normalizeJobStatus(info.JobStatus)) {
		s.requestExternalDiscovery(job.ClusterID)
		return ErrJobStatusChanged
	}
	var current JobInstance
	if err := s.repo.db.WithContext(ctx).Select("id,external_revision").Where("id = ? AND external_next_id IS NULL AND external_run_pending = ?", job.ID, false).Take(&current).Error; err != nil || current.ExternalRevision != job.ExternalRevision {
		return ErrJobStatusChanged
	}
	return nil
}

func (r *Repository) discoveryHeads(ctx context.Context, clusterID uint, ids []string) (map[string]*JobInstance, error) {
	heads := make(map[string]*JobInstance)
	for begin := 0; begin < len(ids); begin += 500 {
		batch := ids[begin:min(begin+500, len(ids))]
		var jobs []*JobInstance
		if err := r.db.WithContext(ctx).Select("id,source,task_id,cluster_id,engine_job_id,status,started_at,finished_at,external_revision,external_run_pending,external_run_key").Where("cluster_id IN ? AND engine_job_id IN ? AND external_next_id IS NULL", []uint{0, clusterID}, batch).Order("id DESC").Find(&jobs).Error; err != nil {
			return nil, err
		}
		for _, job := range jobs {
			id := job.EngineJobID
			if job.ClusterID != clusterID || job.Source != JobSourceExternal || job.TaskID != 0 {
				heads[id] = nil
			} else if _, exists := heads[id]; !exists {
				heads[id] = job
			}
		}
		deleted, err := r.tombstonedEngineJobIDs(ctx, clusterID, batch)
		if err != nil {
			return nil, err
		}
		for _, id := range deleted {
			if _, ok := heads[id]; !ok {
				heads[id] = nil
			}
		}
	}
	return heads, nil
}

type externalObservation struct {
	item     *EngineJobListItem
	start    int64
	conflict bool
}

func externalObservations(ctx context.Context, clusterID uint, running, finished []*EngineJobListItem) ([]string, map[string][]externalObservation) {
	var ids []string
	groups := map[string][]externalObservation{}
	for _, items := range [][]*EngineJobListItem{running, finished} {
		for _, item := range items {
			if item == nil || strings.TrimSpace(item.JobID) == "" || strings.TrimSpace(item.JobStatus) == "" {
				continue
			}
			id := strings.TrimSpace(item.JobID)
			if len(groups[id]) == 0 {
				ids = append(ids, id)
			}
			start := engineStart(ctx, clusterID, item.CreateTime)
			groups[id] = append(groups[id], externalObservation{item: item, start: start})
		}
	}
	for id, rows := range groups {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].start < rows[j].start })
		unique := rows[:0]
		for _, row := range rows {
			if n := len(unique); n > 0 && unique[n-1].start == row.start {
				if !strings.EqualFold(unique[n-1].item.JobStatus, row.item.JobStatus) {
					unique[n-1].conflict = true
				}
				continue
			}
			unique = append(unique, row)
		}
		if len(unique) > 1 && unique[0].start == 0 {
			unique[0].conflict = true
			unique = unique[:1]
		}
		groups[id] = unique
	}
	return ids, groups
}

func (s *Service) discoverExternalJobs(ctx context.Context, clusterID uint, ep *EngineEndpoint, running, finished []*EngineJobListItem) error {
	if clusterID == 0 || s.repo == nil {
		return nil
	}
	ids, groups := externalObservations(ctx, clusterID, running, finished)
	return s.discoverExternalObservations(ctx, clusterID, ep, ids, groups, true)
}

func (s *Service) discoverExternalObservations(ctx context.Context, clusterID uint, ep *EngineEndpoint, ids []string, groups map[string][]externalObservation, allowNewIDs bool) error {
	state := &s.external
	value, _ := state.passes.LoadOrStore(clusterID, &stdsync.Mutex{})
	lock := value.(*stdsync.Mutex)
	lock.Lock()
	defer lock.Unlock()
	heads, err := s.repo.discoveryHeads(ctx, clusterID, ids)
	if err != nil {
		return err
	}
	state.mu.Lock()
	if state.firstSeen == nil {
		state.firstSeen = map[uint]map[string][]int64{}
	}
	if state.probeCursor == nil {
		state.probeCursor = map[uint]string{}
	}
	cursor := state.probeCursor[clusterID]
	previous := state.firstSeen[clusterID]
	next := map[string][]int64{}
	state.mu.Unlock()
	pass := externalPass{clusterID: clusterID, endpoint: ep, previous: previous, next: next, now: time.Now(), remaining: externalDiscoveryMaxPerPass()}
	offset := max(0, slices.Index(ids, cursor))
	for i := range ids {
		id := ids[(offset+i)%len(ids)]
		head, exists := heads[id]
		if head != nil {
			state.missing.Delete(head.ID)
		}
		state.mu.Lock()
		busy := state.inflight[id] > 0
		state.mu.Unlock()
		if busy || (head == nil && (exists || !allowNewIDs)) {
			continue
		}
		if err := s.observeExternalID(ctx, &pass, id, head, groups[id]); err != nil && !errors.Is(err, ErrJobStatusChanged) {
			logger.WarnF(ctx, "[Sync] external run observation failed: cluster=%d engine_job_id=%s err=%v", clusterID, id, err)
		}
	}
	state.mu.Lock()
	state.firstSeen[clusterID] = next
	state.probeCursor[clusterID] = pass.deferredProbe
	state.mu.Unlock()
	return nil
}

type externalPass struct {
	clusterID         uint
	endpoint          *EngineEndpoint
	previous, next    map[string][]int64
	now               time.Time
	remaining, probes int
	deferredProbe     string
}

func (p *externalPass) confirmed(id string, start int64) bool {
	p.next[id] = append(p.next[id], start)
	return slices.Contains(p.previous[id], start)
}

func observationFromDetail(ctx context.Context, clusterID uint, id string, detail *EngineJobInfo) externalObservation {
	item := &EngineJobListItem{JobID: id, JobName: detail.JobName, CreateTime: detail.CreateTime, FinishedTime: detail.FinishedTime, JobStatus: detail.JobStatus, Metrics: detail.Metrics, JobDag: detail.JobDag, ErrorMsg: detail.ErrorMsg}
	return externalObservation{item: item, start: engineStart(ctx, clusterID, detail.CreateTime)}
}

func (p *externalPass) deferProbe(id string) bool {
	if p.probes < reconcileDetailWorkerLimit {
		return false
	}
	if p.deferredProbe == "" {
		p.deferredProbe = id
	}
	return true
}

func (s *Service) probeExternalRun(ctx context.Context, p *externalPass, id string) *EngineJobInfo {
	if p.deferProbe(id) || s.engineClient == nil || p.endpoint == nil {
		return nil
	}
	p.probes++
	detail, err := s.engineClient.GetJobInfo(ctx, p.endpoint, id)
	if err != nil || detail == nil || (detail.JobID != "" && strings.TrimSpace(detail.JobID) != id) || strings.TrimSpace(detail.JobStatus) == "" {
		return nil
	}
	return detail
}

func (s *Service) resolveExternalConflict(ctx context.Context, p *externalPass, id string, head *JobInstance, row externalObservation) (externalObservation, error) {
	if row.start == 0 && !row.conflict && p.deferProbe(id) {
		if prior := p.previous[id]; len(prior) > 0 {
			p.next[id] = prior
		}
		if isFinalNormalizedJobStatus(head.Status) != isFinalEngineJobStatus(row.item.JobStatus) {
			return externalObservation{}, s.setRunPending(ctx, head, true)
		}
		return externalObservation{}, nil
	}
	stored, err := s.repo.GetJobInstanceByID(ctx, head.ID)
	if err != nil {
		return externalObservation{}, err
	}
	if stored.ExternalNextID != nil || head.ExternalRevision != stored.ExternalRevision {
		return externalObservation{}, nil
	}
	info := engineListItemToInfo(row.item)
	confirmForceStop := func(observed *EngineJobInfo) error {
		if !isFinalEngineJobStatus(observed.JobStatus) && !p.confirmed(id, runStart(stored)) {
			return nil
		}
		delete(p.next, id)
		_, err := s.applyConfirmedExternalRun(ctx, stored, observed)
		return err
	}
	if externalForceStopUnconfirmed(stored) && !row.conflict && sameExternalRun(ctx, stored, info) {
		return externalObservation{}, confirmForceStop(info)
	}
	detail := s.probeExternalRun(ctx, p, id)
	if detail != nil {
		start := engineStart(ctx, p.clusterID, detail.CreateTime)
		compatible := !isFinalNormalizedJobStatus(stored.Status) || stored.Status == normalizeJobStatus(detail.JobStatus)
		if runStart(stored) == 0 && start > 0 && !row.conflict && start <= stored.CreatedAt.Unix() && compatible &&
			normalizeJobStatus(info.JobStatus) == normalizeJobStatus(detail.JobStatus) && (row.start == start || row.start == 0 && p.confirmed(id, start)) {
			delete(p.next, id)
			stored.StartedAt = parseEngineJobTime(ctx, detail.CreateTime, p.clusterID)
			if stored.ResultPreview == nil {
				stored.ResultPreview = JSONMap{}
			}
			stored.ResultPreview["create_time"] = detail.CreateTime
			_, err = s.applyConfirmedExternalRun(ctx, stored, detail)
			return externalObservation{}, err
		}
		consistent := !row.conflict && (row.start == 0 || row.start == start) && isFinalEngineJobStatus(info.JobStatus) == isFinalEngineJobStatus(detail.JobStatus)
		if consistent && runStart(head) > 0 && start > runStart(head) {
			return observationFromDetail(ctx, p.clusterID, id, detail), nil
		}
		if consistent && sameExternalRun(ctx, stored, detail) {
			if externalForceStopUnconfirmed(stored) {
				return externalObservation{}, confirmForceStop(detail)
			}
			if compatible {
				_, err = s.applyConfirmedExternalRun(ctx, stored, detail)
				return externalObservation{}, err
			}
		}
	}
	return externalObservation{}, s.setRunPending(ctx, head, true)
}

func (s *Service) observeExternalID(ctx context.Context, p *externalPass, id string, head *JobInstance, rows []externalObservation) error {
	var oldEnd *EngineJobListItem
	for i, row := range rows {
		if head == nil {
			if prior := p.previous[id]; row.start == 0 && !row.conflict && len(prior) > 0 && prior[0] > 0 && p.deferProbe(id) {
				p.next[id] = prior
				continue
			}
			if row.start == 0 || row.conflict {
				detail := s.probeExternalRun(ctx, p, id)
				if detail != nil && !row.conflict && isFinalEngineJobStatus(detail.JobStatus) == isFinalEngineJobStatus(row.item.JobStatus) {
					row = observationFromDetail(ctx, p.clusterID, id, detail)
				} else if row.conflict {
					continue
				}
			}
			if !p.confirmed(id, row.start) && (row.start == 0 || p.now.Sub(time.Unix(row.start, 0)) < globalSubmitTimeout()) {
				continue
			}
		} else {
			start := runStart(head)
			if row.start != 0 && row.start < start {
				if i == len(rows)-1 && !isFinalEngineJobStatus(row.item.JobStatus) {
					return s.setRunPending(ctx, head, true)
				}
				continue
			}
			terminal := isFinalEngineJobStatus(row.item.JobStatus)
			same := row.start == start
			conflict := row.conflict || start == 0 || row.start == 0 || (same && isFinalNormalizedJobStatus(head.Status) && !terminal)
			if conflict || (same && head.ExternalRunPending && i == len(rows)-1) {
				resolved, err := s.resolveExternalConflict(ctx, p, id, head, row)
				if err != nil {
					return err
				}
				if resolved.item == nil {
					continue
				}
				row = resolved
			}
			if row.start == start {
				if terminal {
					oldEnd = row.item
				}
				if i == len(rows)-1 {
					return s.setRunPending(ctx, head, false)
				}
				continue
			}
			if oldEnd != nil && engineStart(ctx, p.clusterID, oldEnd.FinishedTime) > row.start {
				return s.setRunPending(ctx, head, true)
			}
			if !p.confirmed(id, row.start) || p.remaining <= 0 {
				if err := s.setRunPending(ctx, head, true); err != nil {
					return err
				}
				continue
			}
		}
		if p.remaining <= 0 {
			continue
		}
		job, err := s.insertExternalRun(ctx, p.clusterID, p.endpoint, row.item, head, oldEnd)
		if err != nil {
			return err
		}
		delete(p.next, id)
		head = job
		oldEnd = nil
		p.remaining--
	}
	return nil
}

func (s *Service) setRunPending(ctx context.Context, job *JobInstance, pending bool) error {
	if job.ExternalRunPending == pending {
		return nil
	}
	if err := s.repo.updateObservedJob(ctx, job, []JobStatus{job.Status}, map[string]any{"external_run_pending": pending}); err != nil {
		return err
	}
	job.ExternalRunPending = pending
	return nil
}

func (s *Service) insertExternalRun(ctx context.Context, clusterID uint, ep *EngineEndpoint, item *EngineJobListItem, head *JobInstance, oldEnd *EngineJobListItem) (*JobInstance, error) {
	var previousID uint
	if head != nil {
		previousID = head.ID
	}
	job := newExternalJob(ctx, clusterID, ep, item, previousID)
	var old *JobInstance
	var before JobStatus
	err := s.repo.Transaction(ctx, func(tx *Repository) error {
		heads, err := tx.discoveryHeads(ctx, clusterID, []string{job.EngineJobID})
		if err != nil {
			return err
		}
		current, exists := heads[job.EngineJobID]
		if exists != (head != nil) || (exists && (current == nil || current.ID != previousID)) {
			return ErrJobStatusChanged
		}
		if head != nil {
			old, err = tx.GetJobInstanceByID(ctx, head.ID)
			if err != nil {
				return err
			}
			if head.ExternalRevision != old.ExternalRevision || runStart(job) <= runStart(old) || !trustedRunStart(ctx, old) {
				return ErrJobStatusChanged
			}
			if end := engineStart(ctx, clusterID, stringValue(old.ResultPreview, "finished_time")); end > runStart(job) && !externalForceStopUnconfirmed(old) {
				return ErrJobStatusChanged
			}
		}
		if err = tx.CreateJobInstance(ctx, job); err != nil {
			return err
		}
		if old == nil {
			return nil
		}
		before = old.Status
		updates := map[string]any{}
		if !isFinalNormalizedJobStatus(before) || externalForceStopUnconfirmed(old) {
			if oldEnd != nil && sameExternalRun(ctx, old, engineListItemToInfo(oldEnd)) {
				updates = prepareEngineUpdate(ctx, old, engineListItemToInfo(oldEnd), false)
			} else {
				old.Status = JobStatusEndedUnknown
				old.FinishedAt = nil
				updates = applyJobDerivedUpdates(old, map[string]any{"status": old.Status, "finished_at": nil})
			}
		}
		updates["external_next_id"] = job.ID
		updates["external_run_pending"] = false
		return tx.updateObservedJob(ctx, old, []JobStatus{before}, updates)
	})
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return nil, ErrJobStatusChanged
	}
	if err != nil {
		return nil, err
	}
	if old != nil {
		old.ExternalRunPending = false
		old.ExternalNextID = &job.ID
		if err := s.reconcileExternalEvents(ctx, old, job); err != nil {
			logger.WarnF(ctx, "[Sync] external event reassignment failed: job=%d err=%v", job.ID, err)
		}
	}
	if old != nil && before != old.Status {
		s.reportJobTransition(ctx, old, before)
		getJobPrometheusExporter().observeJobMetrics(old, mapValue(old.ResultPreview, "metrics"))
	}
	s.reportJobTransition(ctx, job, JobStatusPending)
	getJobPrometheusExporter().observeJobMetrics(job, item.Metrics)
	if err := s.assignExternalEvents(ctx, job, false); err != nil {
		logger.WarnF(ctx, "[Sync] external events: job=%d err=%v", job.ID, err)
	}
	return job, nil
}

func (s *Service) endMissingExternalRun(ctx context.Context, job *JobInstance) error {
	if job.ExternalNextID != nil || job.Source != JobSourceExternal {
		return nil
	}
	if isFinalNormalizedJobStatus(job.Status) && !externalForceStopUnconfirmed(job) {
		return s.setRunPending(ctx, job, false)
	}
	before := job.Status
	updates := applyJobDerivedUpdates(job, map[string]any{"status": JobStatusEndedUnknown, "finished_at": nil, "external_run_pending": false, "sync_fail_count": 0, "sync_state": JobSyncStateOK})
	if err := s.repo.updateObservedJob(ctx, job, []JobStatus{before}, updates); err != nil {
		return err
	}
	job.Status = JobStatusEndedUnknown
	job.FinishedAt = nil
	job.ExternalRunPending = false
	s.reportJobTransition(ctx, job, before)
	getJobPrometheusExporter().observeJobMetrics(job, mapValue(job.ResultPreview, "metrics"))
	return nil
}
