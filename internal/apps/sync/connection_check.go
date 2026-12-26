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
	"fmt"
	"strings"
	gosync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"go.uber.org/zap"
)

type AnalysisStatus string

const (
	AnalysisStatusRunning         AnalysisStatus = "running"
	AnalysisStatusCancelRequested AnalysisStatus = "cancel_requested"
	AnalysisStatusSucceeded       AnalysisStatus = "succeeded"
	AnalysisStatusFailed          AnalysisStatus = "failed"
	AnalysisStatusCancelled       AnalysisStatus = "cancelled"
)

type AnalysisKind string

const (
	AnalysisKindConnectionTest AnalysisKind = "connection_test"
	AnalysisKindDAG            AnalysisKind = "dag"
	AnalysisKindSinkSaveMode   AnalysisKind = "sink_savemode"
)

const (
	syncAnalysisExecutionModule       = "sync_analysis"
	syncConnectionTestOperationID     = "sync.task.connection-test.start"
	syncDAGAnalysisOperationID        = "sync.task.dag-analysis.start"
	syncSinkSaveModeAnalysisOperation = "sync.task.sink-savemode-analysis.start"
)

func analysisOperationID(kind AnalysisKind) string {
	switch kind {
	case AnalysisKindDAG:
		return syncDAGAnalysisOperationID
	case AnalysisKindSinkSaveMode:
		return syncSinkSaveModeAnalysisOperation
	default:
		return syncConnectionTestOperationID
	}
}

const (
	analysisMaxDuration = 10 * time.Minute
	analysisRetention   = 10 * time.Minute
)

func (s AnalysisStatus) Terminal() bool {
	return s == AnalysisStatusSucceeded || s == AnalysisStatusFailed || s == AnalysisStatusCancelled
}

type AnalysisSnapshot struct {
	AnalysisID      string                         `json:"analysis_id"`
	Kind            AnalysisKind                   `json:"kind"`
	TaskID          uint                           `json:"task_id"`
	ExecutionID     string                         `json:"execution_id,omitempty"`
	Status          AnalysisStatus                 `json:"status"`
	StartedAt       time.Time                      `json:"started_at"`
	FinishedAt      *time.Time                     `json:"finished_at,omitempty"`
	Nodes           []ValidateCheck                `json:"nodes"`
	Result          *ValidateResult                `json:"result,omitempty"`
	DAG             *DAGResult                     `json:"dag,omitempty"`
	SaveModePreview *SyncSinkSaveModePreviewResult `json:"save_mode_preview,omitempty"`
	Error           string                         `json:"error,omitempty"`
}

type analysisRun struct {
	snapshot    AnalysisSnapshot
	ownerID     uint64
	cancel      context.CancelFunc
	subscribers map[int]chan AnalysisSnapshot
	nextSubID   int
}

type analysisRegistry struct {
	mu   gosync.Mutex
	runs map[string]*analysisRun
	now  func() time.Time
}

func newAnalysisRegistry() *analysisRegistry {
	return &analysisRegistry{runs: map[string]*analysisRun{}, now: time.Now}
}

func (s *Service) analysisRegistry() *analysisRegistry {
	s.analysesOnce.Do(func() {
		if s.analyses == nil {
			s.analyses = newAnalysisRegistry()
		}
	})
	return s.analyses
}

func newAnalysisID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buf)
}

func cloneAnalysisSnapshot(snapshot AnalysisSnapshot) AnalysisSnapshot {
	cloned := snapshot
	cloned.Nodes = append([]ValidateCheck{}, snapshot.Nodes...)
	if snapshot.FinishedAt != nil {
		finishedAt := *snapshot.FinishedAt
		cloned.FinishedAt = &finishedAt
	}
	return cloned
}

func (r *analysisRegistry) create(taskID uint, ownerID uint64, kind AnalysisKind, cancel context.CancelFunc) AnalysisSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked()
	run := &analysisRun{
		snapshot: AnalysisSnapshot{
			AnalysisID: newAnalysisID(),
			TaskID:     taskID,
			Kind:       kind,
			Status:     AnalysisStatusRunning,
			StartedAt:  r.now(),
			Nodes:      []ValidateCheck{},
		},
		ownerID:     ownerID,
		cancel:      cancel,
		subscribers: map[int]chan AnalysisSnapshot{},
	}
	r.runs[run.snapshot.AnalysisID] = run
	return cloneAnalysisSnapshot(run.snapshot)
}

func (r *analysisRegistry) pruneLocked() {
	cutoff := r.now().Add(-analysisRetention)
	for id, run := range r.runs {
		if run.snapshot.FinishedAt != nil && run.snapshot.FinishedAt.Before(cutoff) {
			delete(r.runs, id)
		}
	}
}

func (r *analysisRegistry) lookupLocked(analysisID string, actor executionapp.Actor) (*analysisRun, error) {
	run, ok := r.runs[analysisID]
	if !ok || (!actor.IsAdmin && run.ownerID != actor.UserID) {
		return nil, ErrAnalysisNotFound
	}
	return run, nil
}

func (r *analysisRegistry) get(analysisID string, actor executionapp.Actor) (AnalysisSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, err := r.lookupLocked(analysisID, actor)
	if err != nil {
		return AnalysisSnapshot{}, err
	}
	return cloneAnalysisSnapshot(run.snapshot), nil
}

func (r *analysisRegistry) snapshot(analysisID string) (AnalysisSnapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[analysisID]
	if !ok {
		return AnalysisSnapshot{}, false
	}
	return cloneAnalysisSnapshot(run.snapshot), true
}

func (r *analysisRegistry) update(analysisID string, mutate func(*AnalysisSnapshot)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.runs[analysisID]
	if !ok || run.snapshot.Status.Terminal() {
		return
	}
	mutate(&run.snapshot)
	snapshot := cloneAnalysisSnapshot(run.snapshot)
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

func (r *analysisRegistry) subscribe(analysisID string, actor executionapp.Actor) (AnalysisSnapshot, <-chan AnalysisSnapshot, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, err := r.lookupLocked(analysisID, actor)
	if err != nil {
		return AnalysisSnapshot{}, nil, nil, err
	}
	snapshot := cloneAnalysisSnapshot(run.snapshot)
	ch := make(chan AnalysisSnapshot, 32)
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

func (r *analysisRegistry) requestCancel(analysisID string, actor executionapp.Actor) (AnalysisSnapshot, error) {
	r.mu.Lock()
	run, err := r.lookupLocked(analysisID, actor)
	if err != nil {
		r.mu.Unlock()
		return AnalysisSnapshot{}, err
	}
	cancel := run.cancel
	needsCancel := !run.snapshot.Status.Terminal()
	r.mu.Unlock()
	if needsCancel {
		r.update(analysisID, func(snapshot *AnalysisSnapshot) {
			snapshot.Status = AnalysisStatusCancelRequested
		})
		if cancel != nil {
			cancel()
		}
	}
	return r.get(analysisID, actor)
}

func redactedValidateChecks(items []ConfigToolValidationCheck) []ValidateCheck {
	checks := toValidateChecks(items)
	for index := range checks {
		checks[index].Target = audit.RedactText(checks[index].Target)
		checks[index].Message = audit.RedactText(checks[index].Message)
	}
	return checks
}

func applyAnalysisEvent(snapshot *AnalysisSnapshot, event ConfigToolStreamEvent) {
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

type analysisRunner func(ctx context.Context, onEvent func(ConfigToolStreamEvent)) (func(*AnalysisSnapshot), error)

func (s *Service) StartTaskConnectionTestForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload, request ExecutionRequest) (*AnalysisSnapshot, error) {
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
	return s.startAnalysis(ctx, actor, id, AnalysisKindConnectionTest, request, func(runCtx context.Context, onEvent func(ConfigToolStreamEvent)) (func(*AnalysisSnapshot), error) {
		if prepared.earlyResult != nil {
			return applyConnectionTestResult(prepared.earlyResult), nil
		}
		validateResp, err := s.configToolClient.ValidateConfigStream(runCtx, prepared.endpoint, prepared.request, prepared.task.maskConfigEvents(onEvent))
		if err != nil || validateResp == nil {
			return nil, prepared.task.maskRuntimeError(err)
		}
		validateResp, err = maskConfigResponse(prepared.task, validateResp)
		if err != nil {
			return nil, err
		}
		return applyConnectionTestResult(prepared.result(validateResp)), nil
	})
}

func (s *Service) StartTaskDAGAnalysisForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload, request ExecutionRequest) (*AnalysisSnapshot, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskPermissionDenied
	}
	return s.startAnalysis(ctx, actor, id, AnalysisKindDAG, request, func(runCtx context.Context, onEvent func(ConfigToolStreamEvent)) (func(*AnalysisSnapshot), error) {
		dag, err := s.buildTaskDAG(runCtx, id, draft, onEvent)
		if err != nil {
			return nil, err
		}
		return func(snapshot *AnalysisSnapshot) {
			snapshot.DAG = sanitizeDAGResultForResponse(dag)
		}, nil
	})
}

func (s *Service) StartTaskSinkSaveModeAnalysisForActor(ctx context.Context, actor executionapp.Actor, id uint, req *PreviewSyncSinkSaveModeRequest, request ExecutionRequest) (*AnalysisSnapshot, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserRun(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	prepared, err := s.prepareSinkSaveModePreview(ctx, id, req)
	if err != nil {
		return nil, err
	}
	return s.startAnalysis(ctx, actor, id, AnalysisKindSinkSaveMode, request, func(runCtx context.Context, onEvent func(ConfigToolStreamEvent)) (func(*AnalysisSnapshot), error) {
		result, err := s.configToolClient.PreviewSinkSaveModeStream(runCtx, prepared.endpoint, prepared.proxyReq, prepared.task.maskConfigEvents(onEvent))
		if err != nil {
			return nil, prepared.task.maskRuntimeError(err)
		}
		result, err = maskConfigResponse(prepared.task, result)
		if err != nil {
			return nil, err
		}
		preview := mapSyncSinkSaveModePreviewResult(result)
		return func(snapshot *AnalysisSnapshot) {
			snapshot.SaveModePreview = preview
		}, nil
	})
}

func applyConnectionTestResult(result *ValidateResult) func(*AnalysisSnapshot) {
	return func(snapshot *AnalysisSnapshot) {
		if result == nil {
			return
		}
		sanitized := sanitizeValidateResultForResponse(result)
		snapshot.Result = sanitized
		if len(sanitized.Checks) > 0 {
			snapshot.Nodes = append([]ValidateCheck{}, sanitized.Checks...)
		}
	}
}

func (s *Service) startAnalysis(ctx context.Context, actor executionapp.Actor, taskID uint, kind AnalysisKind, request ExecutionRequest, run analysisRunner) (*AnalysisSnapshot, error) {
	registry := s.analysisRegistry()
	backgroundCtx := context.WithoutCancel(ctx)
	runCtx, cancel := context.WithTimeout(backgroundCtx, analysisMaxDuration)
	snapshot := registry.create(taskID, actor.UserID, kind, cancel)
	analysisID := snapshot.AnalysisID
	executionID, err := s.startAnalysisExecution(ctx, actor, kind, analysisID, request)
	if err != nil {
		cancel()
		registry.finish(analysisID, nil, err, false)
		return nil, err
	}
	if executionID != "" {
		registry.update(analysisID, func(item *AnalysisSnapshot) {
			item.ExecutionID = executionID
		})
		snapshot.ExecutionID = executionID
	}
	logCtx := logger.WithFields(backgroundCtx,
		zap.String("analysis_id", analysisID),
		zap.Uint("task_id", taskID),
		zap.String("kind", string(kind)),
		zap.String("execution_id", executionID),
		zap.Uint64("owner_user_id", actor.UserID),
	)
	logger.Info(logCtx, "sync analysis started")
	go func() {
		defer cancel()
		apply, runErr := run(runCtx, func(event ConfigToolStreamEvent) {
			registry.update(analysisID, func(item *AnalysisSnapshot) {
				applyAnalysisEvent(item, event)
			})
		})
		timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
		if timedOut {
			runErr = analysisTimeoutError(logCtx, kind)
		}
		registry.finish(analysisID, apply, runErr, errors.Is(runCtx.Err(), context.Canceled))
		if final, ok := registry.snapshot(analysisID); ok {
			logSyncAnalysisFinished(logCtx, final)
			s.finishAnalysisExecution(backgroundCtx, final, timedOut)
		}
	}()
	return &snapshot, nil
}

func (s *Service) startAnalysisExecution(ctx context.Context, actor executionapp.Actor, kind AnalysisKind, analysisID string, request ExecutionRequest) (string, error) {
	if s.executionService == nil {
		return "", nil
	}
	item, _, err := s.executionService.Create(ctx, executionapp.CreateInput{
		OperationID: analysisOperationID(kind),
		OwnerUserID: actor.UserID,
		ActorType:   executionActorType(uint(actor.UserID)),
		Module:      syncAnalysisExecutionModule,
		ModuleRef:   analysisID,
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

func (s *Service) finishAnalysisExecution(ctx context.Context, snapshot AnalysisSnapshot, timedOut bool) {
	if s.executionService == nil || snapshot.ExecutionID == "" {
		return
	}
	target, updates := analysisExecutionOutcome(snapshot, timedOut)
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

func analysisExecutionOutcome(snapshot AnalysisSnapshot, timedOut bool) (executionapp.Status, map[string]any) {
	updates := map[string]any{"cancellable": false}
	switch {
	case snapshot.Status == AnalysisStatusCancelled:
		return executionapp.StatusCancelled, updates
	case snapshot.Status == AnalysisStatusFailed:
		updates["error_code"] = string(snapshot.Kind) + "_failed"
		updates["error_message"] = audit.RedactText(snapshot.Error)
		if timedOut {
			return executionapp.StatusTimedOut, updates
		}
		return executionapp.StatusFailed, updates
	case snapshot.Result != nil && !snapshot.Result.Valid:
		updates["error_code"] = string(snapshot.Kind) + "_failed"
		updates["error_message"] = audit.RedactText(snapshot.Result.Summary)
		return executionapp.StatusFailed, updates
	default:
		return executionapp.StatusSucceeded, updates
	}
}

func (s *Service) ReconcileInterruptedAnalyses(ctx context.Context, processStartedAt time.Time) {
	if s == nil || s.executionService == nil || s.repo == nil || s.repo.db == nil {
		return
	}
	var executionIDs []string
	if err := s.repo.db.WithContext(ctx).Model(&executionapp.Execution{}).
		Where("module = ? AND status IN ? AND created_at < ?", syncAnalysisExecutionModule, []executionapp.Status{
			executionapp.StatusPending,
			executionapp.StatusRunning,
			executionapp.StatusCancelRequested,
			executionapp.StatusCancelling,
		}, processStartedAt).
		Pluck("execution_id", &executionIDs).Error; err != nil {
		logger.WarnF(ctx, "[Sync] failed to finalize interrupted analysis execution records: %v", err)
		return
	}
	for _, executionID := range executionIDs {
		item, err := s.executionService.Get(ctx, executionapp.Actor{IsAdmin: true}, executionID)
		if err != nil || executionapp.IsTerminal(item.Status) {
			continue
		}
		_ = s.executionService.Transition(ctx, executionID, item.Status, executionapp.StatusFailed, map[string]any{
			"cancellable":   false,
			"error_code":    "analysis_interrupted",
			"error_message": "background analysis interrupted by server restart",
		})
	}
}

type analysisCancellationProvider struct {
	service *Service
}

func (s *Service) AnalysisCancellationProvider() executionapp.CancellationProvider {
	return analysisCancellationProvider{service: s}
}

func (p analysisCancellationProvider) RequestCancel(_ context.Context, item *executionapp.Execution, _ executionapp.Actor) (executionapp.CancelResult, error) {
	if item == nil {
		return executionapp.CancelResult{}, ErrAnalysisNotFound
	}
	snapshot, err := p.service.analysisRegistry().requestCancel(item.ModuleRef, executionapp.Actor{IsAdmin: true})
	if errors.Is(err, ErrAnalysisNotFound) {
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

func analysisTimeoutError(ctx context.Context, kind AnalysisKind) error {
	switch kind {
	case AnalysisKindDAG:
		return fmt.Errorf("%s", locale.Pick(ctx, "DAG 解析超过 10 分钟仍未完成，请检查 stx-java-proxy、集群状态和数据库连通性后重试", "DAG analysis did not finish within 10 minutes; check stx-java-proxy, cluster health and database connectivity, then retry"))
	case AnalysisKindSinkSaveMode:
		return fmt.Errorf("%s", locale.Pick(ctx, "SaveMode 预览超过 10 分钟仍未完成，请检查 stx-java-proxy、集群状态和数据库连通性后重试", "SaveMode preview did not finish within 10 minutes; check stx-java-proxy, cluster health and database connectivity, then retry"))
	default:
		return fmt.Errorf("%s", locale.Pick(ctx, "连接测试超过 10 分钟仍未完成，请检查 stx-java-proxy、集群状态和数据库连通性后重试", "connection test did not finish within 10 minutes; check stx-java-proxy, cluster health and database connectivity, then retry"))
	}
}

func logSyncAnalysisFinished(ctx context.Context, snapshot AnalysisSnapshot) {
	fields := []zap.Field{
		zap.String("status", string(snapshot.Status)),
		zap.Int("node_count", len(snapshot.Nodes)),
	}
	if snapshot.FinishedAt != nil {
		fields = append(fields, zap.Int64("elapsed_ms", snapshot.FinishedAt.Sub(snapshot.StartedAt).Milliseconds()))
	}
	switch snapshot.Status {
	case AnalysisStatusSucceeded:
		logger.Info(ctx, "sync analysis succeeded", fields...)
	case AnalysisStatusCancelled:
		logger.Info(ctx, "sync analysis cancelled", fields...)
	default:
		logger.Warn(ctx, "sync analysis failed", append(fields, zap.String("error", audit.RedactText(snapshot.Error)))...)
	}
}

func (r *analysisRegistry) finish(analysisID string, apply func(*AnalysisSnapshot), runErr error, cancelled bool) {
	r.update(analysisID, func(snapshot *AnalysisSnapshot) {
		finishedAt := r.now()
		snapshot.FinishedAt = &finishedAt
		switch {
		case cancelled:
			snapshot.Status = AnalysisStatusCancelled
		case runErr != nil:
			snapshot.Status = AnalysisStatusFailed
			snapshot.Error = audit.RedactText(runErr.Error())
		default:
			snapshot.Status = AnalysisStatusSucceeded
			if apply != nil {
				apply(snapshot)
			}
		}
	})
}

func (s *Service) GetAnalysisForActor(actor executionapp.Actor, analysisID string) (*AnalysisSnapshot, error) {
	snapshot, err := s.analysisRegistry().get(analysisID, actor)
	if err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (s *Service) CancelAnalysisForActor(ctx context.Context, actor executionapp.Actor, analysisID string) (*AnalysisSnapshot, error) {
	registry := s.analysisRegistry()
	current, err := registry.get(analysisID, actor)
	if err != nil {
		return nil, err
	}
	if s.executionService != nil && current.ExecutionID != "" && !current.Status.Terminal() {
		if _, err := s.executionService.Cancel(ctx, actor, current.ExecutionID); err != nil {
			return nil, err
		}
		snapshot, err := registry.get(analysisID, actor)
		if err != nil {
			return nil, err
		}
		return &snapshot, nil
	}
	snapshot, err := registry.requestCancel(analysisID, actor)
	if err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (s *Service) SubscribeAnalysisForActor(actor executionapp.Actor, analysisID string) (AnalysisSnapshot, <-chan AnalysisSnapshot, func(), error) {
	return s.analysisRegistry().subscribe(analysisID, actor)
}
