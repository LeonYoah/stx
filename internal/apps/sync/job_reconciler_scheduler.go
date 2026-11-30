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
	gosync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/config"
)

const (
	defaultReconcileClusterConcurrency = 4
	defaultReconcileMaxBackoff         = 120 * time.Second
	defaultReconcileInterval           = 10 * time.Second
	directEndpointReconcileKey uint    = 0
)

type appFastReconcileTracker struct {
	mu   gosync.Mutex
	jobs map[uint]time.Time
	now  func() time.Time
}

func (t *appFastReconcileTracker) clock() time.Time {
	if t != nil && t.now != nil {
		return t.now()
	}
	return time.Now()
}

func (t *appFastReconcileTracker) track(jobID uint, deadline time.Time) {
	if t == nil || jobID == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.jobs == nil {
		t.jobs = map[uint]time.Time{}
	}
	t.jobs[jobID] = deadline
}

func (t *appFastReconcileTracker) untrack(jobID uint) {
	if t == nil || jobID == 0 {
		return
	}
	t.mu.Lock()
	delete(t.jobs, jobID)
	t.mu.Unlock()
}

func (t *appFastReconcileTracker) hasActive(now time.Time) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for jobID, deadline := range t.jobs {
		if !now.Before(deadline) {
			delete(t.jobs, jobID)
			continue
		}
		return true
	}
	return false
}

func (t *appFastReconcileTracker) activeJobIDs(now time.Time) []uint {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.jobs) == 0 {
		return nil
	}
	out := make([]uint, 0, len(t.jobs))
	for jobID, deadline := range t.jobs {
		if !now.Before(deadline) {
			delete(t.jobs, jobID)
			continue
		}
		out = append(out, jobID)
	}
	return out
}

type clusterReconcileState struct {
	inFlight          bool
	consecutiveAborts int
	nextAttemptAt     time.Time
	firstFailureAt    time.Time
	succeededOnce     bool
}

type clusterReconcileOutcome struct {
	Aborted           bool
	EnteredBackoff    bool
	Recovered         bool
	FirstSuccess      bool
	ConsecutiveAborts int
	Delay             time.Duration
	NextAttemptAt     time.Time
	FirstFailureAt    time.Time
}

type clusterReconcileScheduler struct {
	mu               gosync.Mutex
	states           map[uint]*clusterReconcileState
	sem              chan struct{}
	backfillInFlight bool
	now              func() time.Time
	wg               gosync.WaitGroup
}

func (r *clusterReconcileScheduler) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *clusterReconcileScheduler) stateLocked(key uint) *clusterReconcileState {
	if r.states == nil {
		r.states = map[uint]*clusterReconcileState{}
	}
	state, ok := r.states[key]
	if !ok {
		state = &clusterReconcileState{}
		r.states[key] = state
	}
	return state
}

func (r *clusterReconcileScheduler) semaphoreLocked() chan struct{} {
	if r.sem == nil {
		r.sem = make(chan struct{}, reconcileClusterConcurrency())
	}
	return r.sem
}

func (r *clusterReconcileScheduler) tryDispatch(ctx context.Context, key uint, run func(context.Context) error, done func(error)) bool {
	r.mu.Lock()
	state := r.stateLocked(key)
	if state.inFlight || r.clock().Before(state.nextAttemptAt) {
		r.mu.Unlock()
		return false
	}
	state.inFlight = true
	sem := r.semaphoreLocked()
	r.wg.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.wg.Done()
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			r.release(key)
			return
		}
		defer func() { <-sem }()
		err := run(ctx)
		done(err)
	}()
	return true
}

func (r *clusterReconcileScheduler) release(key uint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stateLocked(key).inFlight = false
}

func (r *clusterReconcileScheduler) finish(key uint, err error, interval, maxBackoff time.Duration) clusterReconcileOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(key)
	state.inFlight = false
	if key == directEndpointReconcileKey {
		return clusterReconcileOutcome{Aborted: err != nil}
	}
	now := r.clock()
	if err == nil {
		outcome := clusterReconcileOutcome{
			Recovered:         state.consecutiveAborts > 0,
			FirstSuccess:      !state.succeededOnce,
			ConsecutiveAborts: state.consecutiveAborts,
			FirstFailureAt:    state.firstFailureAt,
		}
		state.succeededOnce = true
		state.consecutiveAborts = 0
		state.nextAttemptAt = time.Time{}
		state.firstFailureAt = time.Time{}
		return outcome
	}
	state.consecutiveAborts++
	if state.firstFailureAt.IsZero() {
		state.firstFailureAt = now
	}
	delay := reconcileBackoffDelay(state.consecutiveAborts, interval, maxBackoff)
	state.nextAttemptAt = now.Add(delay)
	return clusterReconcileOutcome{
		Aborted:           true,
		EnteredBackoff:    state.consecutiveAborts == 1,
		ConsecutiveAborts: state.consecutiveAborts,
		Delay:             delay,
		NextAttemptAt:     state.nextAttemptAt,
		FirstFailureAt:    state.firstFailureAt,
	}
}

func (r *clusterReconcileScheduler) inBackoff(key uint) bool {
	if key == directEndpointReconcileKey {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.states[key]
	return ok && r.clock().Before(state.nextAttemptAt)
}

func (r *clusterReconcileScheduler) tryStartBackfill() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.backfillInFlight {
		return false
	}
	r.backfillInFlight = true
	r.wg.Add(1)
	return true
}

func (r *clusterReconcileScheduler) finishBackfill() {
	r.mu.Lock()
	r.backfillInFlight = false
	r.mu.Unlock()
	r.wg.Done()
}

func (r *clusterReconcileScheduler) wait() {
	r.wg.Wait()
}

func reconcileBackoffDelay(consecutiveAborts int, interval, maxBackoff time.Duration) time.Duration {
	if interval <= 0 {
		interval = defaultReconcileInterval
	}
	if maxBackoff < interval {
		maxBackoff = interval
	}
	delay := interval
	for i := 1; i < consecutiveAborts; i++ {
		delay *= 2
		if delay >= maxBackoff {
			return maxBackoff
		}
	}
	return delay
}

func reconcileInterval() time.Duration {
	if config.Config == nil || config.Config.Sync.JobReconcilerIntervalSeconds <= 0 {
		return defaultReconcileInterval
	}
	return time.Duration(config.Config.Sync.JobReconcilerIntervalSeconds) * time.Second
}

func reconcileClusterConcurrency() int {
	if config.Config == nil || config.Config.Sync.JobReconcilerClusterConcurrency <= 0 {
		return defaultReconcileClusterConcurrency
	}
	return config.Config.Sync.JobReconcilerClusterConcurrency
}

func reconcileMaxBackoff() time.Duration {
	if config.Config == nil || config.Config.Sync.JobReconcilerMaxBackoffSeconds <= 0 {
		return defaultReconcileMaxBackoff
	}
	return time.Duration(config.Config.Sync.JobReconcilerMaxBackoffSeconds) * time.Second
}
