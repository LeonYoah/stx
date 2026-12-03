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
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

func createConnectionTestFile(t *testing.T, service *Service) *Task {
	t.Helper()
	ctx := context.Background()
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "workspace", ContentFormat: string(ContentFormatHOCON)}, 1)
	if err != nil {
		t.Fatalf("create folder failed: %v", err)
	}
	file, err := service.CreateTask(ctx, &CreateTaskRequest{ParentID: uintPtr(folder.ID), NodeType: string(TaskNodeTypeFile), Name: "demo_job", ContentFormat: string(ContentFormatHOCON), Content: "env {}", Definition: JSONMap{}, ClusterID: 11}, 1)
	if err != nil {
		t.Fatalf("create file failed: %v", err)
	}
	return file
}

func waitConnectionTestTerminal(t *testing.T, service *Service, actor executionapp.Actor, analysisID string) *AnalysisSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := service.GetAnalysisForActor(actor, analysisID)
		if err != nil {
			t.Fatalf("get connection test failed: %v", err)
		}
		if snapshot.Status.Terminal() {
			return snapshot
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("connection test did not finish")
	return nil
}

func TestStartTaskConnectionTestStreamsProgressAndResult(t *testing.T) {
	service := newTestSyncService(t)
	file := createConnectionTestFile(t, service)
	node := ConfigToolValidationCheck{NodeID: "source-0", Kind: "source", ConnectorType: "Source[0]-Jdbc", Target: "jdbc:mysql://db/demo", Status: "running", TableTotal: 45, TableChecked: 20}
	service.SetConfigToolClient(&stubConfigToolClient{
		streamEvents: []ConfigToolStreamEvent{
			{Type: "plan", Nodes: []ConfigToolValidationCheck{{NodeID: "source-0", Kind: "source", ConnectorType: "Source[0]-Jdbc", Status: "pending", TableTotal: 45}}},
			{Type: "progress", Node: &node},
		},
		validateResp: &ConfigToolValidateResponse{Valid: true, Summary: "ok", Checks: []ConfigToolValidationCheck{{NodeID: "source-0", Kind: "source", ConnectorType: "Source[0]-Jdbc", Status: "success", TableTotal: 45, TableVerified: 45, DurationMs: 1200}}},
	})
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
	owner := executionapp.Actor{UserID: 1}

	started, err := service.StartTaskConnectionTestForActor(context.Background(), owner, file.ID, nil, ExecutionRequest{})
	if err != nil {
		t.Fatalf("start connection test failed: %v", err)
	}
	final := waitConnectionTestTerminal(t, service, owner, started.AnalysisID)
	if final.Status != AnalysisStatusSucceeded || final.Result == nil || !final.Result.Valid {
		t.Fatalf("unexpected final snapshot: %#v", final)
	}
	if len(final.Nodes) != 1 || final.Nodes[0].TableVerified != 45 || final.Nodes[0].DurationMs != 1200 {
		t.Fatalf("unexpected nodes: %#v", final.Nodes)
	}
	if _, err := service.GetAnalysisForActor(executionapp.Actor{UserID: 2}, started.AnalysisID); !errors.Is(err, ErrAnalysisNotFound) {
		t.Fatalf("expected other users to be denied, got %v", err)
	}
	if _, err := service.GetAnalysisForActor(executionapp.Actor{UserID: 2, IsAdmin: true}, started.AnalysisID); err != nil {
		t.Fatalf("expected admin access, got %v", err)
	}
}

func TestCancelConnectionTestStopsRunningProbe(t *testing.T) {
	service := newTestSyncService(t)
	file := createConnectionTestFile(t, service)
	block := make(chan struct{})
	defer close(block)
	service.SetConfigToolClient(&stubConfigToolClient{
		streamEvents: []ConfigToolStreamEvent{{Type: "plan", Nodes: []ConfigToolValidationCheck{{NodeID: "source-0", Kind: "source", Status: "pending"}}}},
		streamBlock:  block,
		validateResp: &ConfigToolValidateResponse{Valid: true},
	})
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
	owner := executionapp.Actor{UserID: 1}

	started, err := service.StartTaskConnectionTestForActor(context.Background(), owner, file.ID, nil, ExecutionRequest{})
	if err != nil {
		t.Fatalf("start connection test failed: %v", err)
	}
	_, events, unsubscribe, err := service.SubscribeAnalysisForActor(owner, started.AnalysisID)
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer unsubscribe()
	if _, err := service.CancelAnalysisForActor(context.Background(), executionapp.Actor{UserID: 2}, started.AnalysisID); !errors.Is(err, ErrAnalysisNotFound) {
		t.Fatalf("expected other users to be denied, got %v", err)
	}
	if _, err := service.CancelAnalysisForActor(context.Background(), owner, started.AnalysisID); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	final := waitConnectionTestTerminal(t, service, owner, started.AnalysisID)
	if final.Status != AnalysisStatusCancelled || final.FinishedAt == nil {
		t.Fatalf("unexpected final snapshot: %#v", final)
	}
	var last AnalysisSnapshot
	for snapshot := range events {
		last = snapshot
	}
	if last.Status != AnalysisStatusCancelled {
		t.Fatalf("subscriber did not receive the cancelled snapshot: %#v", last)
	}
}

func TestStartTaskConnectionTestRejectsReadOnlyUser(t *testing.T) {
	service := newTestSyncService(t)
	file := createConnectionTestFile(t, service)
	if _, err := service.StartTaskConnectionTestForActor(context.Background(), executionapp.Actor{UserID: 99}, file.ID, nil, ExecutionRequest{}); !errors.Is(err, ErrTaskReadOnly) {
		t.Fatalf("expected read-only error, got %v", err)
	}
}

func TestConnectionTestRegistryPrunesFinishedRuns(t *testing.T) {
	registry := newAnalysisRegistry()
	now := time.Now()
	registry.now = func() time.Time { return now }
	snapshot := registry.create(1, 1, AnalysisKindConnectionTest, nil)
	registry.finish(snapshot.AnalysisID, applyConnectionTestResult(&ValidateResult{Valid: true}), nil, false)
	now = now.Add(analysisRetention + time.Minute)
	registry.create(1, 1, AnalysisKindConnectionTest, nil)
	if _, err := registry.get(snapshot.AnalysisID, executionapp.Actor{UserID: 1}); !errors.Is(err, ErrAnalysisNotFound) {
		t.Fatalf("expected finished run to be pruned, got %v", err)
	}
}
