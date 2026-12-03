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
	"fmt"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"gorm.io/gorm"
)

func attachConnectionTestExecution(t *testing.T, service *Service) (*executionapp.Service, *gorm.DB) {
	t.Helper()
	database := service.repo.db
	if err := database.AutoMigrate(&auth.User{}, &audit.AuditLog{}, &executionapp.Execution{}, &executionapp.Confirmation{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	providers := executionapp.NewProviderRegistry()
	providers.Register(syncAnalysisExecutionModule, service.AnalysisCancellationProvider())
	execService := executionapp.NewService(executionapp.NewRepository(database), providers)
	execService.SetAuditRepository(audit.NewRepository(database))
	service.SetExecutionService(execService)
	return execService, database
}

func waitExecutionTerminal(t *testing.T, execService *executionapp.Service, executionID string) *executionapp.Execution {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		item, err := execService.Get(context.Background(), executionapp.Actor{IsAdmin: true}, executionID)
		if err != nil {
			t.Fatalf("get execution: %v", err)
		}
		if executionapp.IsTerminal(item.Status) {
			return item
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("execution %s did not finish", executionID)
	return nil
}

func connectionTestAuditActions(t *testing.T, database *gorm.DB, want int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var actions []string
		if err := database.Model(&audit.AuditLog{}).Order("id").Pluck("action", &actions).Error; err != nil {
			t.Fatalf("list audit actions: %v", err)
		}
		if len(actions) >= want || time.Now().After(deadline) {
			return actions
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestConnectionTestRecordsSucceededExecutionAndAudit(t *testing.T) {
	service := newTestSyncService(t)
	file := createConnectionTestFile(t, service)
	execService, database := attachConnectionTestExecution(t, service)
	service.SetConfigToolClient(&stubConfigToolClient{validateResp: &ConfigToolValidateResponse{Valid: true}})
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
	owner := executionapp.Actor{UserID: 1}

	started, err := service.StartTaskConnectionTestForActor(context.Background(), owner, file.ID, nil, ExecutionRequest{RequestID: "req-1", ClientType: "cli"})
	if err != nil {
		t.Fatalf("start connection test failed: %v", err)
	}
	if started.ExecutionID == "" {
		t.Fatalf("expected execution id on snapshot: %#v", started)
	}
	item := waitExecutionTerminal(t, execService, started.ExecutionID)
	if item.Status != executionapp.StatusSucceeded || item.OperationID != syncConnectionTestOperationID || item.ModuleRef != started.AnalysisID || item.OwnerUserID != 1 {
		t.Fatalf("unexpected execution: %#v", item)
	}
	if got := fmt.Sprint(connectionTestAuditActions(t, database, 3)); got != "[execution.create execution.start execution.result]" {
		t.Fatalf("unexpected audit actions: %s", got)
	}
}

func TestConnectionTestCancelRecordsCancelledExecution(t *testing.T) {
	service := newTestSyncService(t)
	file := createConnectionTestFile(t, service)
	execService, database := attachConnectionTestExecution(t, service)
	block := make(chan struct{})
	defer close(block)
	service.SetConfigToolClient(&stubConfigToolClient{streamBlock: block, validateResp: &ConfigToolValidateResponse{Valid: true}})
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
	owner := executionapp.Actor{UserID: 1}

	started, err := service.StartTaskConnectionTestForActor(context.Background(), owner, file.ID, nil, ExecutionRequest{})
	if err != nil {
		t.Fatalf("start connection test failed: %v", err)
	}
	if _, err := service.CancelAnalysisForActor(context.Background(), owner, started.AnalysisID); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	item := waitExecutionTerminal(t, execService, started.ExecutionID)
	if item.Status != executionapp.StatusCancelled {
		t.Fatalf("expected cancelled execution, got %s", item.Status)
	}
	final := waitConnectionTestTerminal(t, service, owner, started.AnalysisID)
	if final.Status != AnalysisStatusCancelled {
		t.Fatalf("unexpected final snapshot: %#v", final)
	}
	actions := connectionTestAuditActions(t, database, 4)
	if fmt.Sprint(actions) != "[execution.create execution.start execution.cancel execution.result]" && fmt.Sprint(actions) != "[execution.create execution.start execution.result execution.cancel]" {
		t.Fatalf("unexpected audit actions: %v", actions)
	}
}

func TestConnectionTestBlockedBeforeProbeRecordsFailedExecution(t *testing.T) {
	service := newTestSyncService(t)
	file := createConnectionTestFile(t, service)
	execService, _ := attachConnectionTestExecution(t, service)
	owner := executionapp.Actor{UserID: 1}

	started, err := service.StartTaskConnectionTestForActor(context.Background(), owner, file.ID, nil, ExecutionRequest{})
	if err != nil {
		t.Fatalf("start connection test failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !started.Status.Terminal() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		if started, err = service.GetAnalysisForActor(owner, started.AnalysisID); err != nil {
			t.Fatalf("get analysis: %v", err)
		}
	}
	if started.Result == nil || started.Result.Valid {
		t.Fatalf("expected blocked result: %#v", started)
	}
	item := waitExecutionTerminal(t, execService, started.ExecutionID)
	if item.Status != executionapp.StatusFailed || item.ErrorCode != "connection_test_failed" {
		t.Fatalf("expected failed execution, got %s %s", item.Status, item.ErrorCode)
	}
}

func TestReconcileInterruptedAnalysesFailsOrphanedExecutions(t *testing.T) {
	service := newTestSyncService(t)
	execService, _ := attachConnectionTestExecution(t, service)
	item, _, err := execService.Create(context.Background(), executionapp.CreateInput{
		OperationID: syncConnectionTestOperationID,
		OwnerUserID: 1,
		ActorType:   executionapp.ActorTypeUser,
		Module:      syncAnalysisExecutionModule,
		ModuleRef:   "orphan",
		RiskLevel:   executionapp.RiskLevelR0,
		Status:      executionapp.StatusRunning,
		Cancellable: true,
	})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}

	service.ReconcileInterruptedAnalyses(context.Background(), time.Now().Add(time.Second))

	got, err := execService.Get(context.Background(), executionapp.Actor{IsAdmin: true}, item.ExecutionID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if got.Status != executionapp.StatusFailed || got.ErrorCode != "analysis_interrupted" {
		t.Fatalf("expected interrupted execution, got %s %s", got.Status, got.ErrorCode)
	}
}

func TestCancelOrphanedConnectionTestExecutionFinishes(t *testing.T) {
	service := newTestSyncService(t)
	execService, _ := attachConnectionTestExecution(t, service)
	item, _, err := execService.Create(context.Background(), executionapp.CreateInput{
		OperationID: syncConnectionTestOperationID,
		OwnerUserID: 1,
		ActorType:   executionapp.ActorTypeUser,
		Module:      syncAnalysisExecutionModule,
		ModuleRef:   "missing",
		RiskLevel:   executionapp.RiskLevelR0,
		Status:      executionapp.StatusRunning,
		Cancellable: true,
	})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}
	got, err := execService.Cancel(context.Background(), executionapp.Actor{UserID: 1}, item.ExecutionID)
	if err != nil {
		t.Fatalf("cancel execution: %v", err)
	}
	if got.Status != executionapp.StatusCancelled {
		t.Fatalf("expected cancelled execution, got %s", got.Status)
	}
}

func TestDAGAnalysisStreamsProgressAndRecordsExecution(t *testing.T) {
	service := newTestSyncService(t)
	file := createConnectionTestFile(t, service)
	execService, _ := attachConnectionTestExecution(t, service)
	saveModeNode := ConfigToolValidationCheck{NodeID: "savemode-0", Kind: "savemode", ConnectorType: "Sink[0]-Jdbc", Status: "running", TableTotal: 45, TableChecked: 20}
	service.SetConfigToolClient(&stubConfigToolClient{
		streamEvents: []ConfigToolStreamEvent{
			{Type: "plan", Nodes: []ConfigToolValidationCheck{{NodeID: "source-0", Kind: "source", ConnectorType: "Source[0]-Jdbc", Status: "pending", TableTotal: 45}}},
			{Type: "progress", Node: &saveModeNode},
		},
		webuiResp: &ConfigToolWebUIDAGResponse{SimpleGraph: true},
	})
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
	owner := executionapp.Actor{UserID: 1}

	started, err := service.StartTaskDAGAnalysisForActor(context.Background(), owner, file.ID, nil, ExecutionRequest{})
	if err != nil {
		t.Fatalf("start dag analysis failed: %v", err)
	}
	final := waitConnectionTestTerminal(t, service, owner, started.AnalysisID)
	if final.Kind != AnalysisKindDAG || final.Status != AnalysisStatusSucceeded || final.DAG == nil || final.Result != nil {
		t.Fatalf("unexpected final snapshot: %#v", final)
	}
	if len(final.Nodes) != 2 || final.Nodes[1].NodeID != "savemode-0" || final.Nodes[1].TableChecked != 20 {
		t.Fatalf("savemode progress should be appended: %#v", final.Nodes)
	}
	item := waitExecutionTerminal(t, execService, started.ExecutionID)
	if item.Status != executionapp.StatusSucceeded || item.OperationID != syncDAGAnalysisOperationID {
		t.Fatalf("unexpected execution: %#v", item)
	}
}
