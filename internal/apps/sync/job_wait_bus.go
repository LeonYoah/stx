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
	"strconv"
	"strings"
	gosync "sync"
	"sync/atomic"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

const (
	defaultJobWaitTimeout = 25 * time.Second
	maxJobWaitTimeout     = 30 * time.Second
	minJobWaitTimeout     = 100 * time.Millisecond
)

type JobStatusBroadcaster interface {
	Subscribe(jobID uint) (<-chan struct{}, func())
	Publish(jobID uint)
}

type InMemoryJobBroadcaster struct {
	mu          gosync.RWMutex
	subscribers map[uint]map[uint64]chan struct{}
	nextSubID   atomic.Uint64
}

func NewInMemoryJobBroadcaster() *InMemoryJobBroadcaster {
	return &InMemoryJobBroadcaster{
		subscribers: make(map[uint]map[uint64]chan struct{}),
	}
}

func (b *InMemoryJobBroadcaster) Subscribe(jobID uint) (<-chan struct{}, func()) {
	if b == nil || jobID == 0 {
		ch := make(chan struct{})
		return ch, func() {}
	}
	subID := b.nextSubID.Add(1)
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	if b.subscribers == nil {
		b.subscribers = make(map[uint]map[uint64]chan struct{})
	}
	group := b.subscribers[jobID]
	if group == nil {
		group = make(map[uint64]chan struct{})
		b.subscribers[jobID] = group
	}
	group[subID] = ch
	b.mu.Unlock()

	var once gosync.Once
	unsubscribe := func() {
		once.Do(func() {
			b.mu.Lock()
			if group := b.subscribers[jobID]; group != nil {
				delete(group, subID)
				if len(group) == 0 {
					delete(b.subscribers, jobID)
				}
			}
			b.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

func (b *InMemoryJobBroadcaster) Publish(jobID uint) {
	if b == nil || jobID == 0 {
		return
	}
	b.mu.RLock()
	group := b.subscribers[jobID]
	for _, ch := range group {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	b.mu.RUnlock()
}

func (b *InMemoryJobBroadcaster) SubscriberCount(jobID uint) int {
	if b == nil || jobID == 0 {
		return 0
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subscribers[jobID])
}

type JobWaitOptions struct {
	Timeout        time.Duration
	SinceStatus    string
	SinceUpdatedAt string
}

func normalizeJobWaitTimeout(raw time.Duration) time.Duration {
	if raw <= 0 {
		return defaultJobWaitTimeout
	}
	if raw > maxJobWaitTimeout {
		return maxJobWaitTimeout
	}
	if raw < minJobWaitTimeout {
		return minJobWaitTimeout
	}
	return raw
}

func parseWaitTimeoutQuery(raw string) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultJobWaitTimeout
	}
	if seconds, err := strconv.Atoi(trimmed); err == nil {
		if seconds <= 0 {
			return defaultJobWaitTimeout
		}
		return normalizeJobWaitTimeout(time.Duration(seconds) * time.Second)
	}
	if parsed, err := time.ParseDuration(trimmed); err == nil {
		return normalizeJobWaitTimeout(parsed)
	}
	return defaultJobWaitTimeout
}

func parseSinceUpdatedAt(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.UTC(), true
		}
	}
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil && n > 0 {
		if n > 1e12 {
			return time.UnixMilli(n).UTC(), true
		}
		return time.Unix(n, 0).UTC(), true
	}
	return time.Time{}, false
}

func shouldReturnWaitJobImmediately(job *JobInstance, sinceStatus string, sinceUpdatedAt time.Time, hasSinceUpdatedAt bool) bool {
	if job == nil {
		return true
	}
	if isFinalNormalizedJobStatus(job.Status) {
		return true
	}
	if trimmed := strings.TrimSpace(sinceStatus); trimmed != "" && !strings.EqualFold(trimmed, strings.TrimSpace(string(job.Status))) {
		return true
	}
	if hasSinceUpdatedAt && job.UpdatedAt.UTC().After(sinceUpdatedAt) {
		return true
	}
	return false
}

func (s *Service) SetJobStatusBroadcaster(broadcaster JobStatusBroadcaster) {
	if s == nil {
		return
	}
	s.jobBroadcasterMu.Lock()
	s.jobBroadcaster = broadcaster
	s.jobBroadcasterMu.Unlock()
}

func (s *Service) jobStatusBroadcaster() JobStatusBroadcaster {
	if s == nil {
		return nil
	}
	s.jobBroadcasterMu.RLock()
	broadcaster := s.jobBroadcaster
	s.jobBroadcasterMu.RUnlock()
	if broadcaster != nil {
		return broadcaster
	}
	s.jobBroadcasterMu.Lock()
	defer s.jobBroadcasterMu.Unlock()
	if s.jobBroadcaster == nil {
		s.jobBroadcaster = NewInMemoryJobBroadcaster()
	}
	return s.jobBroadcaster
}

func (s *Service) WaitJobForActor(ctx context.Context, actor executionapp.Actor, id uint, opts JobWaitOptions) (*JobInstance, error) {
	if err := s.enforceSchedulerScope(ctx, 0, id); err != nil {
		return nil, err
	}
	sinceUpdatedAt, hasSinceUpdatedAt := parseSinceUpdatedAt(opts.SinceUpdatedAt)
	timeout := normalizeJobWaitTimeout(opts.Timeout)

	instance, err := s.getJobInstanceForActorCached(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if shouldReturnWaitJobImmediately(instance, opts.SinceStatus, sinceUpdatedAt, hasSinceUpdatedAt) {
		s.decorateJobRuntime(instance)
		return instance, nil
	}

	ch, unsubscribe := s.jobStatusBroadcaster().Subscribe(id)
	defer unsubscribe()

	reloaded, err := s.getJobInstanceForActorCached(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if shouldReturnWaitJobImmediately(reloaded, opts.SinceStatus, sinceUpdatedAt, hasSinceUpdatedAt) {
		s.decorateJobRuntime(reloaded)
		return reloaded, nil
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ch:
		latest, loadErr := s.getJobInstanceForActorCached(ctx, actor, id)
		if loadErr != nil {
			return nil, loadErr
		}
		s.decorateJobRuntime(latest)
		return latest, nil
	case <-timer.C:
		latest, loadErr := s.getJobInstanceForActorCached(ctx, actor, id)
		if loadErr != nil {
			return nil, loadErr
		}
		s.decorateJobRuntime(latest)
		return latest, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
