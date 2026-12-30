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
	"slices"
	"sort"
	"strconv"
	"strings"
	stdsync "sync"
	"time"

	"gorm.io/gorm"
)

func (s *Service) lockExternalEvents(clusterID uint) func() {
	value, _ := s.external.eventLocks.LoadOrStore(clusterID, &stdsync.Mutex{})
	lock := value.(*stdsync.Mutex)
	lock.Lock()
	return lock.Unlock
}

func externalHasPrevious(job *JobInstance) bool {
	return job.ExternalRunKey != nil && !strings.HasSuffix(*job.ExternalRunKey, ":0")
}

func (s *Service) assignExternalEvents(ctx context.Context, job *JobInstance, confirmed bool) error {
	if job.Source != JobSourceExternal || job.ExternalNextID != nil || runStart(job) == 0 || job.ExternalRunPending {
		return nil
	}
	defer s.lockExternalEvents(job.ClusterID)()
	if confirmed && externalHasPrevious(job) {
		var old JobInstance
		if err := s.repo.db.WithContext(ctx).Where("cluster_id = ? AND engine_job_id = ? AND source = ? AND external_next_id = ?", job.ClusterID, job.EngineJobID, JobSourceExternal, job.ID).Take(&old).Error; err != nil {
			return err
		}
		if err := s.repairEventBoundary(ctx, &old, job); err != nil {
			return err
		}
	}
	return s.assignEventRange(ctx, job, externalEventEnd(job))
}

func (s *Service) assignEventRange(ctx context.Context, job *JobInstance, end int64) error {
	start := runStart(job) * 1000
	if externalHasPrevious(job) {
		start += 1000
	}
	if start <= 0 || end <= start {
		return nil
	}
	unassigned := func(r *Repository) *gorm.DB {
		query := r.db.WithContext(ctx).Model(&EngineEvent{}).Where("cluster_id = ? AND engine_job_id = ? AND job_instance_id IS NULL AND event_time_ms >= ? AND event_time_ms < ?", job.ClusterID, job.EngineJobID, start, end)
		if job.ExternalNextID == nil {
			current := r.db.WithContext(ctx).Model(&JobInstance{}).Select("1").Where("id = ? AND external_revision = ? AND external_next_id IS NULL AND external_run_pending = ?", job.ID, job.ExternalRevision, false)
			query = query.Where("EXISTS (?)", current)
		}
		return query
	}
	var samples []EngineEvent
	if err := unassigned(s.repo).Where("event_type = ?", EngineEventTypeMessageDelayed).Order("event_time_ms").Find(&samples).Error; err != nil {
		return err
	}
	if len(samples) == 0 {
		return unassigned(s.repo).UpdateColumn("job_instance_id", job.ID).Error
	}
	var assigned bool
	err := s.repo.Transaction(ctx, func(tx *Repository) error {
		update := unassigned(tx).UpdateColumn("job_instance_id", job.ID)
		if update.Error != nil || update.RowsAffected == 0 {
			return update.Error
		}
		assigned = true
		return tx.finishPendingDelays(ctx, job, samples)
	})
	if err == nil && assigned && !isFinalNormalizedJobStatus(job.Status) {
		s.recordExternalDelayBatch(job.ID, samples)
	}
	return err
}

func (s *Service) reconcileExternalEvents(ctx context.Context, old, job *JobInstance) error {
	defer s.lockExternalEvents(job.ClusterID)()
	boundary := runStart(job) * 1000
	if err := s.repo.db.WithContext(ctx).Model(&EngineEvent{}).Where("cluster_id = ? AND engine_job_id = ? AND job_instance_id = ? AND event_time_ms >= ?", job.ClusterID, job.EngineJobID, old.ID, boundary).UpdateColumn("job_instance_id", nil).Error; err != nil {
		return err
	}
	end := min(boundary, externalEventEnd(old))
	if old.Status == JobStatusEndedUnknown {
		end = boundary
	}
	if err := s.assignEventRange(ctx, old, end); err != nil {
		return err
	}
	return s.repairEventBoundary(ctx, old, job)
}

func eventBoundaryEvidence(events []EngineEvent, old *JobInstance) (int64, int64) {
	var pending, terminal int64
	for _, event := range events {
		if event.EventType != EngineEventTypeJobStatus || event.JobStatus != "PENDING" {
			continue
		}
		if pending != 0 && pending != event.EventTimeMs {
			return 0, 0
		}
		pending = event.EventTimeMs
	}
	if pending == 0 {
		return 0, 0
	}
	for _, event := range events {
		if event.EventTimeMs > pending || event.EventType != EngineEventTypeJobStatus || !isFinalEngineJobStatus(event.JobStatus) {
			continue
		}
		if event.EventTimeMs == pending || (terminal != 0 && terminal != event.EventTimeMs) || (old.Status != JobStatusEndedUnknown && normalizeJobStatus(event.JobStatus) != old.Status) {
			return 0, 0
		}
		terminal = event.EventTimeMs
	}
	return terminal, pending
}

func (s *Service) repairEventBoundary(ctx context.Context, old, job *JobInstance) error {
	start := runStart(job) * 1000
	if start <= 0 || old.ClusterID != job.ClusterID || old.EngineJobID != job.EngineJobID || old.ExternalNextID == nil || *old.ExternalNextID != job.ID || job.ExternalRunPending {
		return nil
	}
	var events []EngineEvent
	if err := s.repo.db.WithContext(ctx).Where("cluster_id = ? AND engine_job_id = ? AND event_time_ms >= ? AND event_time_ms < ? AND (job_instance_id IS NULL OR job_instance_id IN ?)", job.ClusterID, job.EngineJobID, start, start+1000, []uint{old.ID, job.ID}).Order("event_time_ms, id").Find(&events).Error; err != nil {
		return err
	}
	terminal, pending := eventBoundaryEvidence(events, old)
	separate := old.FinishedAt != nil && old.FinishedAt.Unix() < runStart(job)
	changes := map[uint][]uint{}
	samples := map[uint][]EngineEvent{}
	for _, event := range events {
		var owner uint
		switch {
		case separate || (pending != 0 && event.EventTimeMs >= pending):
			owner = job.ID
		case terminal != 0 && event.EventTimeMs <= terminal:
			owner = old.ID
		}
		if owner != 0 && event.EventType == EngineEventTypeMessageDelayed && strings.HasPrefix(event.DedupeKey, pendingDelayPrefix) {
			samples[owner] = append(samples[owner], event)
		}
		if event.JobInstanceID == nil && owner == 0 || event.JobInstanceID != nil && *event.JobInstanceID == owner {
			continue
		}
		changes[owner] = append(changes[owner], event.ID)
	}
	if len(changes) == 0 && len(samples) == 0 {
		return nil
	}
	err := s.repo.Transaction(ctx, func(tx *Repository) error {
		for owner, ids := range changes {
			var target *uint
			if owner != 0 {
				target = &owner
			}
			for i := 0; i < len(ids); i += 500 {
				if err := tx.db.WithContext(ctx).Model(&EngineEvent{}).Where("id IN ?", ids[i:min(i+500, len(ids))]).UpdateColumn("job_instance_id", target).Error; err != nil {
					return err
				}
			}
		}
		for _, run := range []*JobInstance{old, job} {
			if len(samples[run.ID]) > 0 {
				if err := tx.finishPendingDelays(ctx, run, samples[run.ID]); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !isFinalNormalizedJobStatus(job.Status) {
		s.recordExternalDelayBatch(job.ID, samples[job.ID])
	}
	return nil
}

func (s *Service) repairExternalEventHistory(ctx context.Context) error {
	var after uint
	for {
		var previous []JobInstance
		if err := s.repo.db.WithContext(ctx).Select("id,cluster_id,engine_job_id,external_next_id,external_run_key,started_at,finished_at,status").Where("id > ? AND source = ? AND external_next_id IS NOT NULL", after, JobSourceExternal).Order("id").Limit(100).Find(&previous).Error; err != nil {
			return err
		}
		if len(previous) == 0 {
			return nil
		}
		ids := make([]uint, len(previous))
		for i, old := range previous {
			ids[i] = *old.ExternalNextID
		}
		var next []JobInstance
		if err := s.repo.db.WithContext(ctx).Select("id,cluster_id,engine_job_id,external_run_key,started_at,status,external_run_pending").Where("id IN ? AND source = ?", ids, JobSourceExternal).Find(&next).Error; err != nil {
			return err
		}
		var staged []uint
		if err := s.repo.db.WithContext(ctx).Model(&EngineEvent{}).Distinct("job_instance_id").Where("job_instance_id IN ? AND event_type = ? AND LOWER(dedupe_key) LIKE LOWER(?)", ids, EngineEventTypeMessageDelayed, pendingDelayPrefix+"%").Pluck("job_instance_id", &staged).Error; err != nil {
			return err
		}
		jobs := map[uint]*JobInstance{}
		for i := range next {
			jobs[next[i].ID] = &next[i]
		}
		for i := range previous {
			old := &previous[i]
			after = old.ID
			job := jobs[*old.ExternalNextID]
			if job == nil || (old.FinishedAt != nil && old.FinishedAt.Unix() < runStart(job) && !slices.Contains(staged, job.ID)) {
				continue
			}
			unlock := s.lockExternalEvents(old.ClusterID)
			err := s.repairEventBoundary(ctx, old, job)
			unlock()
			if err != nil {
				return err
			}
		}
	}
}

const pendingDelayPrefix = "p:"

func externalDelayDedupeKey(job *JobInstance, at int64) string {
	minute := at - at%60000
	id := job.EngineJobID
	if externalHasPrevious(job) && runStart(job)*1000 == minute {
		id += ":" + strconv.FormatUint(uint64(job.ID), 10)
	}
	return engineEventDedupeKey(job.ClusterID, id, EngineEventTypeMessageDelayed, "", max(runStart(job)*1000, minute), nil)
}

func (r *Repository) finishPendingDelays(ctx context.Context, job *JobInstance, samples []EngineEvent) error {
	buckets := map[int64]*EngineEvent{}
	var staged []string
	for _, sample := range samples {
		if !strings.HasPrefix(sample.DedupeKey, pendingDelayPrefix) {
			continue
		}
		staged = append(staged, sample.DedupeKey)
		minute := max(runStart(job)*1000, sample.EventTimeMs-sample.EventTimeMs%60000)
		if current := buckets[minute]; current != nil && int64Field(current.Payload, "delay_ms") >= int64Field(sample.Payload, "delay_ms") {
			continue
		}
		sample.ID = 0
		sample.JobInstanceID = &job.ID
		sample.DedupeKey = externalDelayDedupeKey(job, sample.EventTimeMs)
		buckets[minute] = &sample
	}
	rows := make([]*EngineEvent, 0, len(buckets))
	for _, row := range buckets {
		rows = append(rows, row)
	}
	if err := r.InsertEngineEventsIgnoreDuplicates(ctx, rows); err != nil {
		return err
	}
	if _, err := r.BumpEngineEventDelayIfGreater(ctx, rows); err != nil {
		return err
	}
	for i := 0; i < len(staged); i += 500 {
		if err := r.db.WithContext(ctx).Where("dedupe_key IN ? AND job_instance_id = ? AND event_type = ?", staged[i:min(i+500, len(staged))], job.ID, EngineEventTypeMessageDelayed).Delete(&EngineEvent{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) recordExternalDelayBatch(jobID uint, samples []EngineEvent) {
	if len(samples) == 0 {
		return
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].EventTimeMs < samples[j].EventTimeMs })
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	now := state.clock()
	s.noteCDCDelayBatch(jobID, samples[len(samples)-1].EventTimeMs, now)
	if state.cdcDelays == nil {
		state.cdcDelays = map[uint]*cdcDelayState{}
	}
	current := state.cdcDelays[jobID]
	if current == nil {
		current = &cdcDelayState{windowStart: now}
	}
	if current.externalSeen == nil {
		current.externalSeen = map[int64]int64{}
	}
	for _, sample := range samples {
		at, delay := sample.EventTimeMs, int64Field(sample.Payload, "delay_ms")
		if previous, seen := current.externalSeen[at]; seen && previous >= delay {
			continue
		}
		if at < current.sampleMs-cdcDelayStaleSample.Milliseconds() || !s.addCDCDelaySample(jobID, delay, at, now) {
			continue
		}
		if now.Sub(current.windowStart) > time.Minute {
			current.windowStart = now
			current.maxMs = 0
			for seen := range current.externalSeen {
				if seen < max(current.sampleMs, at)-cdcDelayStaleSample.Milliseconds() {
					delete(current.externalSeen, seen)
				}
			}
		}
		current.externalSeen[at] = delay
		current.maxMs = max(current.maxMs, delay)
		if at >= current.sampleMs {
			current.sampleMs, current.latestMs = at, delay
		}
		current.at = now
		state.cdcDelays[jobID] = current
	}
}
