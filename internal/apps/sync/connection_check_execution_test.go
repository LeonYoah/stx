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
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func attachConnectionTestExecution(t *testing.T, service *Service) (*executionapp.Service, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:connection-test-execution-%s?mode=memory&cache=shared", t.Name())
	database, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.AutoMigrate(&auth.User{}, &audit.AuditLog{}, &executionapp.Execution{}, &executionapp.Confirmation{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	providers := executionapp.NewProviderRegistry()
	providers.Register(syncConnectionTestExecutionModule, service.ConnectionTestCancellationProvider())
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

func connectionTestAuditActions(t *testing.T, database *gorm.DB) []string {
	t.Helper()
	var actions []string
	if err := database.Model(&audit.AuditLog{}).Order("id").Pluck("action", &actions).Error; err != nil {
		t.Fatalf("list audit actions: %v", err)
	}
	return actions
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
	if item.Status != executionapp.StatusSucceeded || item.OperationID != syncConnectionTestOperationID || item.ModuleRef != started.TestID || item.OwnerUserID != 1 {
		t.Fatalf("unexpected execution: %#v", item)
	}
	if got := fmt.Sprint(connectionTestAuditActions(t, database)); got != "[execution.create execution.start execution.result]" {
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
	if _, err := service.CancelConnectionTestForActor(context.Background(), owner, started.TestID); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	item := waitExecutionTerminal(t, execService, started.ExecutionID)
	if item.Status != executionapp.StatusCancelled {
		t.Fatalf("expected cancelled execution, got %s", item.Status)
	}
	final := waitConnectionTestTerminal(t, service, owner, started.TestID)
	if final.Status != ConnectionTestStatusCancelled {
		t.Fatalf("unexpected final snapshot: %#v", final)
	}
	actions := connectionTestAuditActions(t, database)
	if fmt.Sprint(actions) != "[execution.create execution.start execution.cancel execution.result]" && fmt.Sprint(actions) != "[execution.create execution.start execution.result execution.cancel]" {
		t.Fatalf("unexpected audit actions: %v", actions)
	}
}
