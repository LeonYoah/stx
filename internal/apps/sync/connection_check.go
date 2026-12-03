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
	"strings"
	gosync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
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
	syncConnectionTestExecutionModule = "sync_connection_test"
	syncConnectionTestOperationID     = "sync.task.connection-test.start"
)

const (
	connectionTestMaxDuration = 10 * time.Minute
	connectionTestRetention   = 10 * time.Minute
)

func (s ConnectionTestStatus) Terminal() bool {
	return s == ConnectionTestStatusSucceeded || s == ConnectionTestStatusFailed || s == ConnectionTestStatusCancelled
}

type ConnectionTestSnapshot struct {
	TestID      string               `json:"test_id"`
	TaskID      uint                 `json:"task_id"`
	ExecutionID string               `json:"execution_id,omitempty"`
	Status      ConnectionTestStatus `json:"status"`
	StartedAt   time.Time            `json:"started_at"`
	FinishedAt  *time.Time           `json:"finished_at,omitempty"`
	Nodes       []ValidateCheck      `json:"nodes"`
	Result      *ValidateResult      `json:"result,omitempty"`
	Error       string               `json:"error,omitempty"`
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

func (r *connectionTestRegistry) snapshot(testID string) (ConnectionTestSnapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[testID]
	if !ok {
		return ConnectionTestSnapshot{}, false
	}
	return cloneConnectionTestSnapshot(run.snapshot), true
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

func (s *Service) StartTaskConnectionTestForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload, request ExecutionRequest) (*ConnectionTestSnapshot, error) {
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
	backgroundCtx := context.WithoutCancel(ctx)
	runCtx, cancel := context.WithTimeout(backgroundCtx, connectionTestMaxDuration)
	snapshot := registry.create(id, actor.UserID, cancel)
	testID := snapshot.TestID
	executionID, err := s.startConnectionTestExecution(ctx, actor, testID, request)
	if err != nil {
		cancel()
		registry.finish(testID, nil, err, false)
		return nil, err
	}
	if executionID != "" {
		registry.update(testID, func(item *ConnectionTestSnapshot) {
			item.ExecutionID = executionID
		})
		snapshot.ExecutionID = executionID
	}
	if prepared.earlyResult != nil {
		cancel()
		registry.finish(testID, prepared.earlyResult, nil, false)
		final, err := registry.get(testID, actor)
		s.finishConnectionTestExecution(backgroundCtx, final, false)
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
		if final, ok := registry.snapshot(testID); ok {
			s.finishConnectionTestExecution(backgroundCtx, final, errors.Is(runCtx.Err(), context.DeadlineExceeded))
		}
	}()
	return &snapshot, nil
}

func (s *Service) startConnectionTestExecution(ctx context.Context, actor executionapp.Actor, testID string, request ExecutionRequest) (string, error) {
	if s.executionService == nil {
		return "", nil
	}
	item, _, err := s.executionService.Create(ctx, executionapp.CreateInput{
		OperationID: syncConnectionTestOperationID,
		OwnerUserID: actor.UserID,
		ActorType:   executionActorType(uint(actor.UserID)),
		Module:      syncConnectionTestExecutionModule,
		ModuleRef:   testID,
		RequestID:   strings.TrimSpace(request.RequestID),
		RequestHash: strings.TrimSpace(request.RequestHash),
		RiskLevel:   executionapp.RiskLevelR0,
		Status:      executionapp.StatusPending,
		Cancellable: true,
		ClientType:  strings.TrimSpace(request.ClientType),
	})
	if err != nil {
		return "", err
	}
	if err := s.executionService.Transition(ctx, item.ExecutionID, executionapp.StatusPending, executionapp.StatusRunning, nil); err != nil {
		return "", err
	}
	return item.ExecutionID, nil
}

func (s *Service) finishConnectionTestExecution(ctx context.Context, snapshot ConnectionTestSnapshot, timedOut bool) {
	if s.executionService == nil || snapshot.ExecutionID == "" {
		return
	}
	target, updates := connectionTestExecutionOutcome(snapshot, timedOut)
	for attempt := 0; attempt < 3; attempt++ {
		item, err := s.executionService.Get(ctx, executionapp.Actor{IsAdmin: true}, snapshot.ExecutionID)
		if err != nil || executionapp.IsTerminal(item.Status) {
			return
		}
		from := item.Status
		if target == executionapp.StatusCancelled && from == executionapp.StatusRunning {
			if err := s.executionService.Transition(ctx, item.ExecutionID, from, executionapp.StatusCancelRequested, nil); err != nil {
				continue
			}
			from = executionapp.StatusCancelRequested
		}
		next := target
		if next == executionapp.StatusTimedOut && from != executionapp.StatusRunning && from != executionapp.StatusCancelling {
			next = executionapp.StatusFailed
		}
		if err := s.executionService.Transition(ctx, item.ExecutionID, from, next, updates); err == nil || !errors.Is(err, executionapp.ErrConcurrentUpdate) {
			return
		}
	}
}

func connectionTestExecutionOutcome(snapshot ConnectionTestSnapshot, timedOut bool) (executionapp.Status, map[string]any) {
	updates := map[string]any{"cancellable": false}
	switch {
	case snapshot.Status == ConnectionTestStatusCancelled:
		return executionapp.StatusCancelled, updates
	case snapshot.Status == ConnectionTestStatusFailed:
		updates["error_code"] = "connection_test_failed"
		updates["error_message"] = audit.RedactText(snapshot.Error)
		if timedOut {
			return executionapp.StatusTimedOut, updates
		}
		return executionapp.StatusFailed, updates
	case snapshot.Result != nil && !snapshot.Result.Valid:
		updates["error_code"] = "connection_test_failed"
		updates["error_message"] = audit.RedactText(snapshot.Result.Summary)
		return executionapp.StatusFailed, updates
	default:
		return executionapp.StatusSucceeded, updates
	}
}

func (s *Service) ReconcileInterruptedConnectionTests(ctx context.Context, processStartedAt time.Time) {
	if s == nil || s.executionService == nil || s.repo == nil || s.repo.db == nil {
		return
	}
	var executionIDs []string
	if err := s.repo.db.WithContext(ctx).Model(&executionapp.Execution{}).
		Where("module = ? AND status IN ? AND created_at < ?", syncConnectionTestExecutionModule, []executionapp.Status{
			executionapp.StatusPending,
			executionapp.StatusRunning,
			executionapp.StatusCancelRequested,
			executionapp.StatusCancelling,
		}, processStartedAt).
		Pluck("execution_id", &executionIDs).Error; err != nil {
		logger.WarnF(ctx, "[Sync] 收尾中断的连接测试执行记录失败: %v", err)
		return
	}
	for _, executionID := range executionIDs {
		item, err := s.executionService.Get(ctx, executionapp.Actor{IsAdmin: true}, executionID)
		if err != nil || executionapp.IsTerminal(item.Status) {
			continue
		}
		_ = s.executionService.Transition(ctx, executionID, item.Status, executionapp.StatusFailed, map[string]any{
			"cancellable":   false,
			"error_code":    "connection_test_interrupted",
			"error_message": "connection test interrupted by server restart",
		})
	}
}

type connectionTestCancellationProvider struct {
	service *Service
}

func (s *Service) ConnectionTestCancellationProvider() executionapp.CancellationProvider {
	return connectionTestCancellationProvider{service: s}
}

func (p connectionTestCancellationProvider) RequestCancel(_ context.Context, item *executionapp.Execution, _ executionapp.Actor) (executionapp.CancelResult, error) {
	if item == nil {
		return executionapp.CancelResult{}, ErrConnectionTestNotFound
	}
	snapshot, err := p.service.connectionTestRegistry().requestCancel(item.ModuleRef, executionapp.Actor{IsAdmin: true})
	if errors.Is(err, ErrConnectionTestNotFound) {
		return executionapp.CancelResult{Status: executionapp.StatusCancelled, Cancellable: false}, nil
	}
	if err != nil {
		return executionapp.CancelResult{}, err
	}
	if snapshot.Status.Terminal() {
		return executionapp.CancelResult{Status: executionapp.StatusCancelRequested, Cancellable: false}, nil
	}
	return executionapp.CancelResult{Status: executionapp.StatusCancelRequested, Cancellable: true}, nil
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

func (s *Service) CancelConnectionTestForActor(ctx context.Context, actor executionapp.Actor, testID string) (*ConnectionTestSnapshot, error) {
	registry := s.connectionTestRegistry()
	current, err := registry.get(testID, actor)
	if err != nil {
		return nil, err
	}
	if s.executionService != nil && current.ExecutionID != "" && !current.Status.Terminal() {
		if _, err := s.executionService.Cancel(ctx, actor, current.ExecutionID); err != nil {
			return nil, err
		}
		snapshot, err := registry.get(testID, actor)
		if err != nil {
			return nil, err
		}
		return &snapshot, nil
	}
	snapshot, err := registry.requestCancel(testID, actor)
	if err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (s *Service) SubscribeConnectionTestForActor(actor executionapp.Actor, testID string) (ConnectionTestSnapshot, <-chan ConnectionTestSnapshot, func(), error) {
	return s.connectionTestRegistry().subscribe(testID, actor)
}
