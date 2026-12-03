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
	"crypto/rand"
	"encoding/hex"
	"errors"
	gosync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

type ConnectionTestStatus string

const (
	ConnectionTestStatusRunning         ConnectionTestStatus = "running"
	ConnectionTestStatusCancelRequested ConnectionTestStatus = "cancel_requested"
	ConnectionTestStatusSucceeded       ConnectionTestStatus = "succeeded"
	ConnectionTestStatusFailed          ConnectionTestStatus = "failed"
	ConnectionTestStatusCancelled       ConnectionTestStatus = "cancelled"
)

const (
	connectionTestMaxDuration = 10 * time.Minute
	connectionTestRetention   = 10 * time.Minute
)

func (s ConnectionTestStatus) Terminal() bool {
	return s == ConnectionTestStatusSucceeded || s == ConnectionTestStatusFailed || s == ConnectionTestStatusCancelled
}

type ConnectionTestSnapshot struct {
	TestID     string               `json:"test_id"`
	TaskID     uint                 `json:"task_id"`
	Status     ConnectionTestStatus `json:"status"`
	StartedAt  time.Time            `json:"started_at"`
	FinishedAt *time.Time           `json:"finished_at,omitempty"`
	Nodes      []ValidateCheck      `json:"nodes"`
	Result     *ValidateResult      `json:"result,omitempty"`
	Error      string               `json:"error,omitempty"`
}

type connectionTestRun struct {
	snapshot    ConnectionTestSnapshot
	ownerID     uint64
	cancel      context.CancelFunc
	subscribers map[int]chan ConnectionTestSnapshot
	nextSubID   int
}

type connectionTestRegistry struct {
	mu   gosync.Mutex
	runs map[string]*connectionTestRun
	now  func() time.Time
}

func newConnectionTestRegistry() *connectionTestRegistry {
	return &connectionTestRegistry{runs: map[string]*connectionTestRun{}, now: time.Now}
}

func (s *Service) connectionTestRegistry() *connectionTestRegistry {
	s.connectionTestsOnce.Do(func() {
		if s.connectionTests == nil {
			s.connectionTests = newConnectionTestRegistry()
		}
	})
	return s.connectionTests
}

func newConnectionTestID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buf)
}

func cloneConnectionTestSnapshot(snapshot ConnectionTestSnapshot) ConnectionTestSnapshot {
	cloned := snapshot
	cloned.Nodes = append([]ValidateCheck{}, snapshot.Nodes...)
	if snapshot.FinishedAt != nil {
		finishedAt := *snapshot.FinishedAt
		cloned.FinishedAt = &finishedAt
	}
	return cloned
}

func (r *connectionTestRegistry) create(taskID uint, ownerID uint64, cancel context.CancelFunc) ConnectionTestSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked()
	run := &connectionTestRun{
		snapshot: ConnectionTestSnapshot{
			TestID:    newConnectionTestID(),
			TaskID:    taskID,
			Status:    ConnectionTestStatusRunning,
			StartedAt: r.now(),
			Nodes:     []ValidateCheck{},
		},
		ownerID:     ownerID,
		cancel:      cancel,
		subscribers: map[int]chan ConnectionTestSnapshot{},
	}
	r.runs[run.snapshot.TestID] = run
	return cloneConnectionTestSnapshot(run.snapshot)
}

func (r *connectionTestRegistry) pruneLocked() {
	cutoff := r.now().Add(-connectionTestRetention)
	for id, run := range r.runs {
		if run.snapshot.FinishedAt != nil && run.snapshot.FinishedAt.Before(cutoff) {
			delete(r.runs, id)
		}
	}
}

func (r *connectionTestRegistry) lookupLocked(testID string, actor executionapp.Actor) (*connectionTestRun, error) {
	run, ok := r.runs[testID]
	if !ok || (!actor.IsAdmin && run.ownerID != actor.UserID) {
		return nil, ErrConnectionTestNotFound
	}
	return run, nil
}

func (r *connectionTestRegistry) get(testID string, actor executionapp.Actor) (ConnectionTestSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, err := r.lookupLocked(testID, actor)
	if err != nil {
		return ConnectionTestSnapshot{}, err
	}
	return cloneConnectionTestSnapshot(run.snapshot), nil
}

func (r *connectionTestRegistry) update(testID string, mutate func(*ConnectionTestSnapshot)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[testID]
	if !ok || run.snapshot.Status.Terminal() {
		return
	}
	mutate(&run.snapshot)
	snapshot := cloneConnectionTestSnapshot(run.snapshot)
	terminal := snapshot.Status.Terminal()
	for id, ch := range run.subscribers {
		select {
		case ch <- snapshot:
		default:
		}
		if terminal {
			close(ch)
			delete(run.subscribers, id)
		}
	}
}

func (r *connectionTestRegistry) subscribe(testID string, actor executionapp.Actor) (ConnectionTestSnapshot, <-chan ConnectionTestSnapshot, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, err := r.lookupLocked(testID, actor)
	if err != nil {
		return ConnectionTestSnapshot{}, nil, nil, err
	}
	snapshot := cloneConnectionTestSnapshot(run.snapshot)
	ch := make(chan ConnectionTestSnapshot, 32)
	if snapshot.Status.Terminal() {
		close(ch)
		return snapshot, ch, func() {}, nil
	}
	id := run.nextSubID
	run.nextSubID++
	run.subscribers[id] = ch
	unsubscribe := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if existing, ok := run.subscribers[id]; ok {
			delete(run.subscribers, id)
			close(existing)
		}
	}
	return snapshot, ch, unsubscribe, nil
}

func (r *connectionTestRegistry) requestCancel(testID string, actor executionapp.Actor) (ConnectionTestSnapshot, error) {
	r.mu.Lock()
	run, err := r.lookupLocked(testID, actor)
	if err != nil {
		r.mu.Unlock()
		return ConnectionTestSnapshot{}, err
	}
	cancel := run.cancel
	needsCancel := !run.snapshot.Status.Terminal()
	r.mu.Unlock()
	if needsCancel {
		r.update(testID, func(snapshot *ConnectionTestSnapshot) {
			snapshot.Status = ConnectionTestStatusCancelRequested
		})
		if cancel != nil {
			cancel()
		}
	}
	return r.get(testID, actor)
}

func redactedValidateChecks(items []ConfigToolValidationCheck) []ValidateCheck {
	checks := toValidateChecks(items)
	for index := range checks {
		checks[index].Target = audit.RedactText(checks[index].Target)
		checks[index].Message = audit.RedactText(checks[index].Message)
	}
	return checks
}

func applyConnectionTestEvent(snapshot *ConnectionTestSnapshot, event ConfigToolValidateStreamEvent) {
	switch event.Type {
	case "plan":
		snapshot.Nodes = redactedValidateChecks(event.Nodes)
		if snapshot.Nodes == nil {
			snapshot.Nodes = []ValidateCheck{}
		}
	case "progress", "node":
		if event.Node == nil {
			return
		}
		checks := redactedValidateChecks([]ConfigToolValidationCheck{*event.Node})
		for i := range snapshot.Nodes {
			if snapshot.Nodes[i].NodeID == checks[0].NodeID && snapshot.Nodes[i].Kind == checks[0].Kind {
				snapshot.Nodes[i] = checks[0]
				return
			}
		}
		snapshot.Nodes = append(snapshot.Nodes, checks[0])
	}
}

func (s *Service) StartTaskConnectionTestForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload) (*ConnectionTestSnapshot, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserRun(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	prepared, err := s.prepareTaskConnectionTest(ctx, id, draft)
	if err != nil {
		return nil, err
	}
	registry := s.connectionTestRegistry()
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), connectionTestMaxDuration)
	snapshot := registry.create(id, actor.UserID, cancel)
	testID := snapshot.TestID
	if prepared.earlyResult != nil {
		cancel()
		registry.finish(testID, prepared.earlyResult, nil, false)
		final, err := registry.get(testID, actor)
		return &final, err
	}
	go func() {
		defer cancel()
		validateResp, runErr := s.configToolClient.ValidateConfigStream(runCtx, prepared.endpoint, prepared.request, func(event ConfigToolValidateStreamEvent) {
			registry.update(testID, func(snapshot *ConnectionTestSnapshot) {
				applyConnectionTestEvent(snapshot, event)
			})
		})
		var result *ValidateResult
		if runErr == nil && validateResp != nil {
			result = prepared.result(validateResp)
		}
		registry.finish(testID, result, runErr, errors.Is(runCtx.Err(), context.Canceled))
	}()
	return &snapshot, nil
}

func (r *connectionTestRegistry) finish(testID string, result *ValidateResult, runErr error, cancelled bool) {
	r.update(testID, func(snapshot *ConnectionTestSnapshot) {
		finishedAt := r.now()
		snapshot.FinishedAt = &finishedAt
		switch {
		case cancelled:
			snapshot.Status = ConnectionTestStatusCancelled
		case runErr != nil:
			snapshot.Status = ConnectionTestStatusFailed
			snapshot.Error = runErr.Error()
		default:
			snapshot.Status = ConnectionTestStatusSucceeded
			if result != nil {
				sanitized := sanitizeValidateResultForResponse(result)
				snapshot.Result = sanitized
				if len(sanitized.Checks) > 0 {
					snapshot.Nodes = append([]ValidateCheck{}, sanitized.Checks...)
				}
			}
		}
	})
}

func (s *Service) GetConnectionTestForActor(actor executionapp.Actor, testID string) (*ConnectionTestSnapshot, error) {
	snapshot, err := s.connectionTestRegistry().get(testID, actor)
	if err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (s *Service) CancelConnectionTestForActor(actor executionapp.Actor, testID string) (*ConnectionTestSnapshot, error) {
	snapshot, err := s.connectionTestRegistry().requestCancel(testID, actor)
	if err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (s *Service) SubscribeConnectionTestForActor(actor executionapp.Actor, testID string) (ConnectionTestSnapshot, <-chan ConnectionTestSnapshot, func(), error) {
	return s.connectionTestRegistry().subscribe(testID, actor)
}
