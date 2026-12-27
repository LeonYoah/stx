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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

func TestPushDolphinReuseDetectsCycleAndSkipsWrite(t *testing.T) {
	var wrote bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") && request.Method == http.MethodGet && !strings.Contains(request.URL.Path, "/1") {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		if strings.HasSuffix(request.URL.Path, "/process-definition") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{
				"processDefinition": map[string]any{"code": 9, "name": "wf", "version": 3, "releaseState": "OFFLINE"},
				"taskDefinitionList": []map[string]any{
					{"code": 1, "name": "a", "taskType": "SHELL", "version": 1},
					{"code": 2, "name": "b", "taskType": "SHELL", "version": 1},
				},
				"processTaskRelationList": []map[string]any{
					{"preTaskCode": 1, "postTaskCode": 2},
				},
			})
			return
		}
		if request.Method == http.MethodPut || request.Method == http.MethodPost {
			wrote = true
		}
		writeDolphinOK(writer, map[string]any{})
	}))
	defer server.Close()

	service, task, connID := newBoundPushService(t, server)
	_, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode:         "reuse",
		ConnectionID: connID,
		ProjectCode:  7,
		WorkflowCode: 9,
		Upstreams:    []int64{2},
		Downstreams:  []int64{1},
		DryRun:       true,
	})
	if !errors.Is(err, ErrDolphinCycle) {
		t.Fatalf("expected cycle, got %v", err)
	}
	if wrote {
		t.Fatal("cycle check wrote to Dolphin")
	}
}

func TestPushDolphinVersionConflict(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			http.NotFound(writer, request)
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") {
			writeDolphinOK(writer, map[string]any{
				"processDefinition":       map[string]any{"code": 9, "name": "wf", "version": 4, "releaseState": "ONLINE"},
				"taskDefinitionList":      []map[string]any{{"code": 88, "name": "node", "taskType": "SHELL", "version": 1, "taskParams": map[string]any{"rawScript": "old"}}},
				"processTaskRelationList": []map[string]any{},
			})
			return
		}
		if strings.HasSuffix(request.URL.Path, "/process-definition") {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		writeDolphinOK(writer, map[string]any{})
	}))
	defer server.Close()

	service, task, connID := newBoundPushService(t, server)
	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	_, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode:            "update",
		ConnectionID:    connID,
		ExpectedVersion: 3,
	})
	if !errors.Is(err, ErrDolphinVersionConflict) {
		t.Fatalf("expected version conflict, got %v", err)
	}
}

func TestPushDolphinUpdateDryRunKeepsEdges(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			http.NotFound(writer, request)
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") {
			writeDolphinOK(writer, map[string]any{
				"processDefinition": map[string]any{"code": 9, "name": "wf", "version": 3, "releaseState": "ONLINE"},
				"taskDefinitionList": []map[string]any{
					{"code": 88, "name": "node", "taskType": "SHELL", "version": 1, "taskParams": map[string]any{"rawScript": "old"}},
				},
				"processTaskRelationList": []map[string]any{{"preTaskCode": 1, "postTaskCode": 88}},
			})
			return
		}
		if strings.HasSuffix(request.URL.Path, "/process-definition") {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		// 预览只读取定时，供告知「沿用工作流定时」；任何写请求仍然失败。
		// The preview only reads schedules to tell the user the workflow's schedule takes over; any write still fails.
		if strings.HasSuffix(request.URL.Path, "/schedules") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{"totalList": []any{
				map[string]any{"id": 11, "crontab": "0 0 2 * * ? *", "timezoneId": "Asia/Shanghai", "releaseState": "ONLINE"},
			}})
			return
		}
		t.Fatalf("dry-run should not write: %s %s", request.Method, request.URL.Path)
	}))
	defer server.Close()

	service, task, connID := newBoundPushService(t, server)
	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	result, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID, DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry-run update: %v", err)
	}
	if !result.WouldOffline || result.TaskCode != 88 {
		t.Fatalf("unexpected dry-run result: %+v", result)
	}
	if len(result.Schedules) != 1 || result.Schedules[0].Crontab != "0 0 2 * * ? *" || result.Schedules[0].ReleaseState != "ONLINE" {
		t.Fatalf("dry-run should report the workflow schedules: %+v", result.Schedules)
	}
}

func TestDolphinClientSwitchesProcessAndWorkflowPaths(t *testing.T) {
	var sawProcess, sawWorkflow bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			sawWorkflow = true
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		if strings.Contains(request.URL.Path, "process-definition") {
			sawProcess = true
			http.Error(writer, "missing", http.StatusNotFound)
			return
		}
		writeDolphinOK(writer, map[string]any{"totalList": []any{}})
	}))
	defer server.Close()

	client := newDolphinClient(&SchedulerConnection{BaseURL: server.URL, Token: "t", APIStyle: SchedulerAPIStyleAuto}, server.Client())
	if _, err := client.ListWorkflows(context.Background(), 1); err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	if !sawWorkflow {
		t.Fatal("expected workflow-definition probe")
	}
	if client.style != SchedulerAPIStyleWorkflow {
		t.Fatalf("style = %s", client.style)
	}

	processServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			http.Error(writer, "missing", http.StatusNotFound)
			return
		}
		if strings.Contains(request.URL.Path, "process-definition") {
			sawProcess = true
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		writeDolphinOK(writer, map[string]any{})
	}))
	defer processServer.Close()
	processClient := newDolphinClient(&SchedulerConnection{BaseURL: processServer.URL, Token: "t", APIStyle: SchedulerAPIStyleAuto}, processServer.Client())
	if _, err := processClient.ListWorkflows(context.Background(), 1); err != nil {
		t.Fatalf("list process workflows: %v", err)
	}
	if processClient.style != SchedulerAPIStyleProcess {
		t.Fatalf("process style = %s", processClient.style)
	}
	if !sawProcess {
		t.Fatal("expected process-definition probe")
	}
}

func TestPushDolphinNewWorkflowOn31And32UsesProcessPaths(t *testing.T) {
	for _, version := range []string{"3.1.9", "3.2.2"} {
		t.Run(version, func(t *testing.T) {
			server, fake := newDolphinFakeServer(t, dolphinFakeProcess)
			service, task, connID := newPushServiceWithDolphin(t, server, version, SchedulerAPIStyleAuto)
			result, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
				Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "orders",
			})
			if err != nil {
				t.Fatalf("push %s: %v", version, err)
			}
			if result.TaskCode == 0 || result.Binding == nil || result.Binding.TaskVersion != task.CurrentVersion {
				t.Fatalf("result = %+v", result)
			}
			if fake.saw("workflow-definition") {
				t.Fatalf("%s push used 3.3 paths: %v", version, fake.paths)
			}
			if !fake.saw("POST /projects/7/process-definition") {
				t.Fatalf("%s push missed create: %v", version, fake.paths)
			}
			if !strings.Contains(result.Binding.ConsoleURL, "/dolphinscheduler/ui/projects/7/workflow/definitions/") {
				t.Fatalf("%s console url = %s", version, result.Binding.ConsoleURL)
			}
		})
	}
}

func TestPushDolphinNewWorkflowOn33UsesWorkflowPaths(t *testing.T) {
	server, fake := newDolphinFakeServer(t, dolphinFakeWorkflow)
	service, task, connID := newPushServiceWithDolphin(t, server, "3.3.1", SchedulerAPIStyleAuto)
	result, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "orders",
	})
	if err != nil {
		t.Fatalf("push 3.3: %v", err)
	}
	if fake.saw("process-definition") {
		t.Fatalf("3.3 push used 3.2 paths: %v", fake.paths)
	}
	if !fake.saw("POST /projects/7/workflow-definition") {
		t.Fatalf("3.3 push missed create: %v", fake.paths)
	}
	if !strings.Contains(result.Binding.ConsoleURL, "/dolphinscheduler/ui/projects/7/workflow/definitions/") {
		t.Fatalf("console url = %s", result.Binding.ConsoleURL)
	}
}

func TestPushDolphinUpdateOn33KeepsWorkflowRelations(t *testing.T) {
	server, fake := newDolphinFakeServer(t, dolphinFakeWorkflow)
	service, task, connID := newPushServiceWithDolphin(t, server, "3.3.1", SchedulerAPIStyleAuto)
	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	result, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID,
	})
	if err != nil {
		t.Fatalf("update 3.3: %v", err)
	}
	if result.TaskCode != 88 {
		t.Fatalf("task code = %d", result.TaskCode)
	}
	if fake.saw("process-definition") {
		t.Fatalf("3.3 update used 3.2 paths: %v", fake.paths)
	}
	if !fake.saw("PUT /projects/7/workflow-definition/9") {
		t.Fatalf("3.3 update missed PUT definition: %v", fake.paths)
	}
	var relations []dolphinRelation
	if err := json.Unmarshal([]byte(fake.lastForm.Get("taskRelationJson")), &relations); err != nil {
		t.Fatalf("decode taskRelationJson: %v form=%v", err, fake.lastForm)
	}
	if len(relations) != 1 || relations[0].PreTaskCode != 1 || relations[0].PostTaskCode != 88 {
		t.Fatalf("3.3 update dropped workflowTaskRelationList: %+v", relations)
	}
}

func TestPushDolphinUpdatePreservesSiblingNodesAfterOffline(t *testing.T) {
	sparkNode := json.RawMessage(`{"code":11,"name":"spark_job","taskType":"SPARK","version":3,"taskGroupId":7,"taskGroupPriority":2,"cpuQuota":2,"taskParams":{"sparkVersion":"3.3","mainClass":"com.acme.Job","deployMode":"cluster"}}`)
	shellNode := json.RawMessage(`{"code":88,"name":"stx","taskType":"SHELL","version":1,"isCache":"NO","taskExecuteType":"BATCH","taskParams":{"rawScript":"old","localParams":[{"prop":"dt","direct":"IN","type":"VARCHAR","value":"x"}]}}`)
	conditionNode := json.RawMessage(`{"code":99,"name":"gate","taskType":"CONDITIONS","version":4,"flag":"YES","taskParams":{"conditionResult":{"successNode":["a"],"failedNode":["b"]}}}`)
	locations := `[{"taskCode":11,"x":12.5,"y":80,"extra":"pin"},{"taskCode":88,"x":240,"y":160},{"taskCode":99,"x":400,"y":80}]`
	relationJSON := json.RawMessage(`[{"id":55,"name":"e1","preTaskCode":11,"preTaskVersion":3,"postTaskCode":88,"postTaskVersion":1,"conditionType":"NONE","operator":1},{"preTaskCode":88,"preTaskVersion":1,"postTaskCode":99,"postTaskVersion":4,"conditionType":"NONE"}]`)
	gets := 0
	var putForm url.Values
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			http.NotFound(writer, request)
			return
		}
		if strings.HasSuffix(request.URL.Path, "/process-definition") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") && request.Method == http.MethodGet {
			gets++
			payload := map[string]any{
				"processDefinition": map[string]any{
					"code": 9, "name": "wf", "version": 6, "releaseState": "ONLINE", "executionType": "SERIAL",
					"locations": locations, "globalParams": `[{"prop":"biz","value":"keep"}]`,
				},
				"taskDefinitionList": []json.RawMessage{sparkNode, shellNode, conditionNode},
			}
			var relations any
			_ = json.Unmarshal(relationJSON, &relations)
			payload["processTaskRelationList"] = relations
			if gets > 1 {
				payload["processDefinition"] = map[string]any{
					"code": 9, "name": "wf", "version": 6, "releaseState": "OFFLINE", "executionType": "SERIAL",
					"locations": "", "globalParams": `[{"prop":"biz","value":"keep"}]`,
				}
			}
			writeDolphinOK(writer, payload)
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") && request.Method == http.MethodPut {
			body, _ := io.ReadAll(request.Body)
			putForm, _ = url.ParseQuery(string(body))
			writeDolphinOK(writer, map[string]any{})
			return
		}
		if strings.Contains(request.URL.Path, "/release") {
			writeDolphinOK(writer, true)
			return
		}
		if strings.Contains(request.URL.Path, "/schedules") {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		writeDolphinOK(writer, map[string]any{})
	}))
	defer server.Close()

	service, task, connID := newBoundPushService(t, server)
	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	if _, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID,
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if putForm == nil {
		t.Fatal("expected PUT definition")
	}
	var tasks []json.RawMessage
	if err := json.Unmarshal([]byte(putForm.Get("taskDefinitionJson")), &tasks); err != nil {
		t.Fatalf("tasks: %v", err)
	}
	if len(tasks) != 3 {
		t.Fatalf("update dropped sibling nodes: %s", putForm.Get("taskDefinitionJson"))
	}
	if string(tasks[0]) != string(sparkNode) {
		t.Fatalf("SPARK node was rewritten: %s", tasks[0])
	}
	if string(tasks[2]) != string(conditionNode) {
		t.Fatalf("CONDITIONS node was rewritten: %s", tasks[2])
	}
	if !strings.Contains(string(tasks[1]), `"rawScript"`) || strings.Contains(string(tasks[1]), `"rawScript":"old"`) {
		t.Fatalf("bound SHELL script was not updated: %s", tasks[1])
	}
	if !strings.Contains(string(tasks[1]), `"localParams"`) {
		t.Fatalf("bound SHELL lost taskParams extras: %s", tasks[1])
	}
	if !strings.Contains(putForm.Get("taskRelationJson"), `"id":55`) || !strings.Contains(putForm.Get("taskRelationJson"), `"operator":1`) {
		t.Fatalf("relation extras dropped: %s", putForm.Get("taskRelationJson"))
	}
	if !strings.Contains(putForm.Get("taskRelationJson"), `"postTaskVersion":1`) {
		t.Fatalf("bound relation version must stay untouched for DS server bump: %s", putForm.Get("taskRelationJson"))
	}
	if !strings.Contains(string(tasks[1]), `"version":1`) {
		t.Fatalf("bound SHELL must preserve server version 1: %s", tasks[1])
	}
	if !strings.Contains(putForm.Get("locations"), `"extra":"pin"`) || !strings.Contains(putForm.Get("locations"), `"taskCode":11`) {
		t.Fatalf("OFFLINE empty locations wiped canvas: %s", putForm.Get("locations"))
	}
	if putForm.Get("executionType") != "SERIAL" {
		t.Fatalf("executionType overwritten: %s", putForm.Get("executionType"))
	}
	if !strings.Contains(putForm.Get("globalParams"), `"biz"`) {
		t.Fatalf("globalParams dropped: %s", putForm.Get("globalParams"))
	}
}

func TestPushDolphinReusePreservesExistingGraph(t *testing.T) {
	existingTask := json.RawMessage(`{"code":11,"name":"up","taskType":"SPARK","version":2,"taskGroupId":9,"taskParams":{"mainClass":"Keep"}}`)
	var putForm url.Values
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			http.NotFound(writer, request)
			return
		}
		if strings.Contains(request.URL.Path, "gen-task-codes") {
			writeDolphinOK(writer, []int64{88001})
			return
		}
		if strings.HasSuffix(request.URL.Path, "/process-definition") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{
				"processDefinition": map[string]any{
					"code": 9, "name": "wf", "version": 3, "releaseState": "OFFLINE",
					"locations": `[{"taskCode":11,"x":10,"y":20,"name":"up"}]`,
				},
				"taskDefinitionList":      []json.RawMessage{existingTask},
				"processTaskRelationList": []map[string]any{{"preTaskCode": 0, "postTaskCode": 11, "id": 7}},
			})
			return
		}
		if request.Method == http.MethodPut {
			body, _ := io.ReadAll(request.Body)
			putForm, _ = url.ParseQuery(string(body))
			writeDolphinOK(writer, map[string]any{})
			return
		}
		writeDolphinOK(writer, map[string]any{})
	}))
	defer server.Close()

	service, task, connID := newBoundPushService(t, server)
	if _, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "reuse", ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, Upstreams: []int64{11},
	}); err != nil {
		t.Fatalf("reuse: %v", err)
	}
	var tasks []json.RawMessage
	if err := json.Unmarshal([]byte(putForm.Get("taskDefinitionJson")), &tasks); err != nil {
		t.Fatalf("tasks: %v", err)
	}
	if len(tasks) != 2 || string(tasks[0]) != string(existingTask) {
		t.Fatalf("reuse rewrote existing node: %s", putForm.Get("taskDefinitionJson"))
	}
	if !strings.Contains(putForm.Get("locations"), `"name":"up"`) || !strings.Contains(putForm.Get("locations"), `"taskCode":88001`) {
		t.Fatalf("reuse locations = %s", putForm.Get("locations"))
	}
	if !strings.Contains(putForm.Get("taskRelationJson"), `"id":7`) {
		t.Fatalf("reuse dropped relation extras: %s", putForm.Get("taskRelationJson"))
	}
}

func TestPushDolphinUpdateRestoresSiblingsWhenOfflineGetDropsThem(t *testing.T) {
	sparkNode := json.RawMessage(`{"code":11,"name":"spark_job","taskType":"SPARK","version":3,"taskGroupId":7,"taskParams":{"sparkVersion":"3.3"}}`)
	shellNode := json.RawMessage(`{"code":88,"name":"stx","taskType":"SHELL","version":1,"isCache":"NO","taskExecuteType":"BATCH","taskParams":{"rawScript":"old"}}`)
	conditionNode := json.RawMessage(`{"code":99,"name":"gate","taskType":"CONDITIONS","version":4,"taskParams":{}}`)
	locations := `[{"taskCode":11,"x":12.5,"y":80,"extra":"pin"},{"taskCode":88,"x":240,"y":160},{"taskCode":99,"x":400,"y":80}]`
	gets := 0
	var putForm url.Values
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			http.NotFound(writer, request)
			return
		}
		if strings.HasSuffix(request.URL.Path, "/process-definition") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") && request.Method == http.MethodGet {
			gets++
			payload := map[string]any{
				"processDefinition": map[string]any{
					"code": 9, "name": "wf", "version": 6, "releaseState": "ONLINE", "executionType": "SERIAL",
					"locations": locations, "globalParams": `[{"prop":"biz","value":"keep"}]`,
				},
				"taskDefinitionList":      []json.RawMessage{sparkNode, shellNode, conditionNode},
				"processTaskRelationList": []map[string]any{{"preTaskCode": 11, "preTaskVersion": 3, "postTaskCode": 88, "postTaskVersion": 1, "id": 55}},
			}
			if gets > 1 {
				// 模拟 3.2 OFFLINE 后再 GET：locations 被清空，兄弟节点也丢了。
				// Simulate 3.2 GET after OFFLINE: locations emptied and sibling nodes dropped.
				payload["processDefinition"] = map[string]any{
					"code": 9, "name": "wf", "version": 6, "releaseState": "OFFLINE",
					"locations": "", "globalParams": "[]",
				}
				payload["taskDefinitionList"] = []json.RawMessage{shellNode}
				payload["processTaskRelationList"] = []any{}
			}
			writeDolphinOK(writer, payload)
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") && request.Method == http.MethodPut {
			body, _ := io.ReadAll(request.Body)
			putForm, _ = url.ParseQuery(string(body))
			writeDolphinOK(writer, map[string]any{})
			return
		}
		if strings.Contains(request.URL.Path, "/release") || strings.Contains(request.URL.Path, "/schedules") {
			writeDolphinOK(writer, true)
			return
		}
		writeDolphinOK(writer, map[string]any{})
	}))
	defer server.Close()

	service, task, connID := newBoundPushService(t, server)
	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	if _, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID,
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	var tasks []json.RawMessage
	if err := json.Unmarshal([]byte(putForm.Get("taskDefinitionJson")), &tasks); err != nil {
		t.Fatalf("tasks: %v", err)
	}
	if len(tasks) != 3 || string(tasks[0]) != string(sparkNode) || string(tasks[2]) != string(conditionNode) {
		t.Fatalf("incomplete OFFLINE GET dropped siblings on PUT: %s", putForm.Get("taskDefinitionJson"))
	}
	if !strings.Contains(putForm.Get("locations"), `"extra":"pin"`) {
		t.Fatalf("incomplete OFFLINE GET wiped locations: %s", putForm.Get("locations"))
	}
	if !strings.Contains(putForm.Get("globalParams"), `"biz"`) {
		t.Fatalf("incomplete OFFLINE GET wiped globalParams: %s", putForm.Get("globalParams"))
	}
	if !strings.Contains(putForm.Get("taskRelationJson"), `"id":55`) {
		t.Fatalf("incomplete OFFLINE GET wiped relations: %s", putForm.Get("taskRelationJson"))
	}
}

func TestPushDolphinReuseRestoresGraphAfterOnlineOffline(t *testing.T) {
	existingTask := json.RawMessage(`{"code":11,"name":"up","taskType":"SPARK","version":2,"taskGroupId":9,"taskParams":{"mainClass":"Keep"}}`)
	locations := `[{"taskCode":11,"x":10,"y":20,"name":"up"}]`
	gets := 0
	var putForm url.Values
	wrotePut := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "workflow-definition") {
			http.NotFound(writer, request)
			return
		}
		if strings.Contains(request.URL.Path, "gen-task-codes") {
			writeDolphinOK(writer, []int64{88001})
			return
		}
		if strings.HasSuffix(request.URL.Path, "/process-definition") && request.Method == http.MethodGet {
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			return
		}
		if strings.Contains(request.URL.Path, "/process-definition/9") && request.Method == http.MethodGet {
			gets++
			payload := map[string]any{
				"processDefinition": map[string]any{
					"code": 9, "name": "wf", "version": 3, "releaseState": "ONLINE",
					"locations": locations, "globalParams": `[{"prop":"k","value":"v"}]`,
				},
				"taskDefinitionList":      []json.RawMessage{existingTask},
				"processTaskRelationList": []map[string]any{{"preTaskCode": 0, "postTaskCode": 11, "id": 7}},
			}
			if gets > 1 {
				payload["processDefinition"] = map[string]any{
					"code": 9, "name": "wf", "version": 3, "releaseState": "OFFLINE", "locations": "[]",
				}
				payload["taskDefinitionList"] = []json.RawMessage{}
				payload["processTaskRelationList"] = []any{}
			}
			writeDolphinOK(writer, payload)
			return
		}
		if request.Method == http.MethodPut {
			wrotePut = true
			body, _ := io.ReadAll(request.Body)
			putForm, _ = url.ParseQuery(string(body))
			writeDolphinOK(writer, map[string]any{})
			return
		}
		if strings.Contains(request.URL.Path, "/release") || strings.Contains(request.URL.Path, "/schedules") {
			writeDolphinOK(writer, true)
			return
		}
		writeDolphinOK(writer, map[string]any{})
	}))
	defer server.Close()

	service, task, connID := newBoundPushService(t, server)
	if _, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "reuse", ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, Upstreams: []int64{11},
	}); err != nil {
		t.Fatalf("reuse: %v", err)
	}
	if !wrotePut {
		t.Fatal("expected PUT definition")
	}
	var tasks []json.RawMessage
	if err := json.Unmarshal([]byte(putForm.Get("taskDefinitionJson")), &tasks); err != nil {
		t.Fatalf("tasks: %v", err)
	}
	if len(tasks) != 2 || string(tasks[0]) != string(existingTask) {
		t.Fatalf("reuse after OFFLINE dropped existing node: %s", putForm.Get("taskDefinitionJson"))
	}
	if !strings.Contains(putForm.Get("locations"), `"name":"up"`) || !strings.Contains(putForm.Get("locations"), `"taskCode":88001`) {
		t.Fatalf("reuse after OFFLINE locations = %s", putForm.Get("locations"))
	}
	if !strings.Contains(putForm.Get("taskRelationJson"), `"id":7`) {
		t.Fatalf("reuse after OFFLINE dropped relation extras: %s", putForm.Get("taskRelationJson"))
	}
	if !strings.Contains(putForm.Get("globalParams"), `"k"`) {
		t.Fatalf("reuse after OFFLINE dropped globalParams: %s", putForm.Get("globalParams"))
	}
}

func TestRestoreGraphForWriteBackKeepsSavedPayload(t *testing.T) {
	saved := &dolphinGraph{
		Code: 9, Name: "wf", TenantCode: "default", ExecutionType: "SERIAL", Timeout: 30,
		GlobalParams: `[{"prop":"biz","value":"keep"}]`,
		Locations:    `[{"taskCode":11,"x":1,"y":2,"extra":"pin"}]`,
		Tasks:        []json.RawMessage{json.RawMessage(`{"code":11,"taskGroupId":7}`), json.RawMessage(`{"code":88}`)},
		Relations:    []json.RawMessage{json.RawMessage(`{"id":55,"preTaskCode":11,"postTaskCode":88}`)},
	}
	refreshed := &dolphinGraph{
		Code: 9, Version: 8, ReleaseState: dolphinReleaseOffline, Name: "wf",
		GlobalParams: "[]", Locations: "[]",
		Tasks:     []json.RawMessage{json.RawMessage(`{"code":88}`)},
		Relations: []json.RawMessage{},
	}
	restoreGraphForWriteBack(refreshed, saved)
	if err := assertGraphSafeToWrite(refreshed, saved); err != nil {
		t.Fatalf("restored graph rejected: %v", err)
	}
	if len(refreshed.Tasks) != 2 || string(refreshed.Tasks[0]) != `{"code":11,"taskGroupId":7}` {
		t.Fatalf("tasks not restored: %s", refreshed.Tasks)
	}
	if !strings.Contains(refreshed.Locations, `"extra":"pin"`) {
		t.Fatalf("locations not restored: %s", refreshed.Locations)
	}
	if refreshed.ExecutionType != "SERIAL" || !strings.Contains(refreshed.GlobalParams, `"biz"`) {
		t.Fatalf("metadata not restored: %+v", refreshed)
	}
	if err := assertGraphSafeToWrite(&dolphinGraph{Tasks: []json.RawMessage{json.RawMessage(`{"code":88}`)}}, saved); err == nil {
		t.Fatal("expected refusal when PUT would drop a sibling node")
	}
}

func newPushServiceWithDolphin(t *testing.T, server *httptest.Server, version, style string) (*Service, *Task, uint) {
	t.Helper()
	service := newTestSyncService(t)
	service.SetDolphinHTTPClient(server.Client())
	ctx := context.Background()
	conn := &SchedulerConnection{
		Name: "ds", Kind: SchedulerKindDolphin, BaseURL: server.URL, Token: "secret", APIStyle: style, DolphinVersion: version,
	}
	if err := service.repo.CreateSchedulerConnection(ctx, conn); err != nil {
		t.Fatalf("create connection: %v", err)
	}
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "root", ContentFormat: string(ContentFormatHOCON)}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID: uintPtr(folder.ID), NodeType: string(TaskNodeTypeFile), Name: "orders", Mode: string(TaskModeBatch), ContentFormat: string(ContentFormatHOCON), Content: "env {}",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	published, _, err := service.PublishTask(ctx, task.ID, "dolphin", 1)
	if err != nil {
		t.Fatalf("publish task: %v", err)
	}
	return service, published, conn.ID
}

func newBoundPushService(t *testing.T, server *httptest.Server) (*Service, *Task, uint) {
	t.Helper()
	service := newTestSyncService(t)
	service.SetDolphinHTTPClient(server.Client())
	ctx := context.Background()
	conn := &SchedulerConnection{
		Name: "ds", Kind: SchedulerKindDolphin, BaseURL: server.URL, Token: "secret", APIStyle: SchedulerAPIStyleProcess,
	}
	if err := service.repo.CreateSchedulerConnection(ctx, conn); err != nil {
		t.Fatalf("create connection: %v", err)
	}
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "root", ContentFormat: string(ContentFormatHOCON)}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID: uintPtr(folder.ID), NodeType: string(TaskNodeTypeFile), Name: "orders", Mode: string(TaskModeBatch), ContentFormat: string(ContentFormatHOCON), Content: "env {}",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	published, _, err := service.PublishTask(ctx, task.ID, "dolphin", 1)
	if err != nil {
		t.Fatalf("publish task: %v", err)
	}
	return service, published, conn.ID
}

func TestMergeDolphinLocationKeepsExistingNodes(t *testing.T) {
	merged := mergeDolphinLocation(`{"11":{"x":240,"y":160,"targetarr":"","name":"up"}}`, 22)
	var locs map[string]json.RawMessage
	if err := json.Unmarshal([]byte(merged), &locs); err != nil {
		t.Fatalf("unmarshal locations: %v", err)
	}
	if !strings.Contains(string(locs["11"]), `"targetarr"`) || locs["22"] == nil {
		t.Fatalf("expected extra keys and both nodes, got %s", merged)
	}
	arrayMerged := mergeDolphinLocation(`[{"taskCode":11,"x":240.5,"y":160,"extra":"keep"}]`, 22)
	if !strings.Contains(arrayMerged, `"extra":"keep"`) || !strings.Contains(arrayMerged, `"taskCode":22`) {
		t.Fatalf("array merge dropped fields: %s", arrayMerged)
	}
	empty := mergeDolphinLocation("{}", 33)
	if !strings.Contains(empty, `"taskCode":33`) {
		t.Fatalf("empty locations should still place the new node: %s", empty)
	}
	invalid := mergeDolphinLocation(`not-json`, 44)
	if invalid != "not-json" {
		t.Fatalf("invalid locations must not be rewritten: %s", invalid)
	}
}

func TestPushDolphinRejectsUnpublishedTask(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		t.Fatalf("unpublished push must not call Dolphin: %s %s", request.Method, request.URL.Path)
	}))
	defer server.Close()

	service := newTestSyncService(t)
	service.SetDolphinHTTPClient(server.Client())
	ctx := context.Background()
	conn := &SchedulerConnection{
		Name: "ds", Kind: SchedulerKindDolphin, BaseURL: server.URL, Token: "secret", APIStyle: SchedulerAPIStyleProcess,
	}
	if err := service.repo.CreateSchedulerConnection(ctx, conn); err != nil {
		t.Fatalf("create connection: %v", err)
	}
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "root", ContentFormat: string(ContentFormatHOCON)}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID: uintPtr(folder.ID), NodeType: string(TaskNodeTypeFile), Name: "draft", Mode: string(TaskModeBatch), ContentFormat: string(ContentFormatHOCON), Content: "env {}",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	_, err = service.PushDolphin(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: conn.ID, ProjectCode: 7, WorkflowName: "draft", DryRun: true,
	})
	if !errors.Is(err, ErrTaskNotPublished) {
		t.Fatalf("expected unpublished, got %v", err)
	}
}

func TestPushDolphinAllowsUpdateOnSamePublishedVersion(t *testing.T) {
	server, _ := newDolphinFakeServer(t, dolphinFakeProcess)
	service, task, connID := newPushServiceWithDolphin(t, server, "3.2.2", SchedulerAPIStyleAuto)
	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88, TaskVersion: task.CurrentVersion,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	samePreview, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", DryRun: true,
	})
	if err != nil {
		t.Fatalf("same-version dry-run should be allowed, got %v", err)
	}
	if !samePreview.DryRun {
		t.Fatal("expected dry-run preview on same published version")
	}
	if _, _, err := service.PublishTask(context.Background(), task.ID, "v2", 1); err != nil {
		t.Fatalf("publish v2: %v", err)
	}
	preview, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", DryRun: true,
	})
	if err != nil {
		t.Fatalf("new version dry-run: %v", err)
	}
	if !preview.DryRun {
		t.Fatal("expected dry-run preview")
	}
}

func writeDolphinOK(writer http.ResponseWriter, data any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{"code": 0, "msg": "success", "data": data})
}

func TestDolphinCrontab(t *testing.T) {
	cases := map[string]string{
		"*/5 * * * *":   "0 */5 * ? * *",
		"0 9 * * 1":     "0 0 9 ? * 2",
		"0 9 * * 0":     "0 0 9 ? * 1",
		"0 9 * * 7":     "0 0 9 ? * 1",
		"0 9 * * 1-5":   "0 0 9 ? * 2-6",
		"0 9 1 * *":     "0 0 9 1 * ?",
		"0 9 1 * 3":     "0 0 9 1 * ?",
		"0 9 * * 1,3,5": "0 0 9 ? * 2,4,6",
		"0 9 * * 0-6/2": "0 0 9 ? * 1-7/2",
		"0 9 * * */2":   "0 0 9 ? * */2",
		"0 0 9 * * ? *": "0 0 9 * * ? *",
	}
	for in, want := range cases {
		if got := dolphinCrontab(in); got != want {
			t.Fatalf("dolphinCrontab(%q) = %q, want %q", in, got, want)
		}
	}
	if w := domDowWarning(context.Background(), "0 9 1 * 3"); w == "" {
		t.Fatal("expected dom+dow restricted warning")
	}
	if w := domDowWarning(context.Background(), "0 9 * * 3"); w != "" {
		t.Fatalf("unexpected warning %q", w)
	}
}

func TestPushDolphinUpdateLocksBoundConnectionAndProject(t *testing.T) {
	server, _ := newDolphinFakeServer(t, dolphinFakeProcess)
	service, task, boundConnID := newPushServiceWithDolphin(t, server, "3.1.9", SchedulerAPIStyleAuto)
	ctx := context.Background()
	otherConn := &SchedulerConnection{
		Name: "ds-other", Kind: SchedulerKindDolphin, BaseURL: server.URL, Token: "secret2", APIStyle: SchedulerAPIStyleProcess,
	}
	if err := service.repo.CreateSchedulerConnection(ctx, otherConn); err != nil {
		t.Fatalf("create other connection: %v", err)
	}
	if err := service.repo.SaveSchedulerBinding(ctx, &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: boundConnID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}

	_, err := service.PushDolphin(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: otherConn.ID, DryRun: true,
	})
	if !errors.Is(err, ErrDolphinPushInvalid) {
		t.Fatalf("expected ErrDolphinPushInvalid for mismatched connection, got %v", err)
	}

	_, err = service.PushDolphin(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: boundConnID, ProjectCode: 99, DryRun: true,
	})
	if !errors.Is(err, ErrDolphinPushInvalid) {
		t.Fatalf("expected ErrDolphinPushInvalid for mismatched project, got %v", err)
	}

	preview, err := service.PushDolphin(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
		Mode: "update", DryRun: true,
	})
	if err != nil || !preview.DryRun {
		t.Fatalf("expected dry-run with omitted connection/project to use binding, got %+v err=%v", preview, err)
	}
}

func TestPushDolphinNewWorkflowTenantResolution(t *testing.T) {
	t.Run("uses explicit tenant code", func(t *testing.T) {
		var createdTenant string
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch {
			case strings.Contains(request.URL.Path, "gen-task-codes"):
				writeDolphinOK(writer, []int64{88001})
			case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/process-definition"):
				body, _ := io.ReadAll(request.Body)
				form, _ := url.ParseQuery(string(body))
				createdTenant = form.Get("tenantCode")
				writeDolphinOK(writer, map[string]any{"code": 90001, "version": 1})
			case strings.HasSuffix(request.URL.Path, "/schedules") && request.Method == http.MethodGet:
				writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			default:
				writeDolphinOK(writer, true)
			}
		}))
		defer server.Close()
		service, task, connID := newBoundPushService(t, server)
		if _, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "wf-explicit", TenantCode: "biz_team",
		}); err != nil {
			t.Fatalf("push with explicit tenant: %v", err)
		}
		if createdTenant != "biz_team" {
			t.Fatalf("tenantCode = %q, want biz_team", createdTenant)
		}
	})

	t.Run("picks first available tenant when default does not exist", func(t *testing.T) {
		var createdTenant string
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch {
			case strings.HasSuffix(request.URL.Path, "/tenants/list"):
				writeDolphinOK(writer, []map[string]any{{"id": 2, "tenantCode": "biz_team", "description": "biz"}})
			case strings.Contains(request.URL.Path, "gen-task-codes"):
				writeDolphinOK(writer, []int64{88001})
			case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/process-definition"):
				body, _ := io.ReadAll(request.Body)
				form, _ := url.ParseQuery(string(body))
				createdTenant = form.Get("tenantCode")
				writeDolphinOK(writer, map[string]any{"code": 90002, "version": 1})
			case strings.HasSuffix(request.URL.Path, "/schedules") && request.Method == http.MethodGet:
				writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			default:
				writeDolphinOK(writer, true)
			}
		}))
		defer server.Close()
		service, task, connID := newBoundPushService(t, server)
		if _, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "wf-auto-first",
		}); err != nil {
			t.Fatalf("push auto tenant: %v", err)
		}
		if createdTenant != "biz_team" {
			t.Fatalf("tenantCode = %q, want biz_team", createdTenant)
		}
	})

	t.Run("rejects with 400 when Dolphin has zero tenants", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if strings.HasSuffix(request.URL.Path, "/tenants/list") {
				writeDolphinOK(writer, []any{})
				return
			}
			writeDolphinOK(writer, map[string]any{})
		}))
		defer server.Close()
		service, task, connID := newBoundPushService(t, server)
		_, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "wf-empty-tenants",
		})
		if !errors.Is(err, ErrDolphinPushInvalid) {
			t.Fatalf("expected ErrDolphinPushInvalid for empty tenant list, got %v", err)
		}
	})

	t.Run("falls back to default when tenant listing fails", func(t *testing.T) {
		var createdTenant string
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch {
			case strings.HasSuffix(request.URL.Path, "/tenants/list"):
				http.Error(writer, "forbidden", http.StatusForbidden)
			case strings.Contains(request.URL.Path, "gen-task-codes"):
				writeDolphinOK(writer, []int64{88001})
			case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/process-definition"):
				body, _ := io.ReadAll(request.Body)
				form, _ := url.ParseQuery(string(body))
				createdTenant = form.Get("tenantCode")
				writeDolphinOK(writer, map[string]any{"code": 90003, "version": 1})
			case strings.HasSuffix(request.URL.Path, "/schedules") && request.Method == http.MethodGet:
				writeDolphinOK(writer, map[string]any{"totalList": []any{}})
			default:
				writeDolphinOK(writer, true)
			}
		}))
		defer server.Close()
		service, task, connID := newBoundPushService(t, server)
		if _, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "wf-fallback",
		}); err != nil {
			t.Fatalf("push fallback tenant: %v", err)
		}
		if createdTenant != "default" {
			t.Fatalf("tenantCode = %q, want default", createdTenant)
		}
	})
}

func TestPushDolphinDryRunMessagesLocalized(t *testing.T) {
	server, _ := newDolphinFakeServer(t, dolphinFakeProcess)
	service, task, connID := newPushServiceWithDolphin(t, server, "3.1.9", SchedulerAPIStyleAuto)
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}

	zhCtx := locale.WithLocale(context.Background(), locale.ZH)
	enCtx := locale.WithLocale(context.Background(), locale.EN)

	newZH, err := service.PushDolphin(zhCtx, actor, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "orders", DryRun: true,
	})
	if err != nil {
		t.Fatalf("new zh dry-run: %v", err)
	}
	if newZH.Message != "预演通过：将新建单节点 SHELL 工作流" {
		t.Fatalf("new zh message = %q", newZH.Message)
	}

	newEN, err := service.PushDolphin(enCtx, actor, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: connID, ProjectCode: 7, WorkflowName: "orders", DryRun: true,
	})
	if err != nil {
		t.Fatalf("new en dry-run: %v", err)
	}
	if newEN.Message != "Dry run passed: will create a one-node SHELL workflow" {
		t.Fatalf("new en message = %q", newEN.Message)
	}

	reuseZH, err := service.PushDolphin(zhCtx, actor, task.ID, &DolphinPushRequest{
		Mode: "reuse", ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, DryRun: true,
	})
	if err != nil {
		t.Fatalf("reuse zh dry-run: %v", err)
	}
	if reuseZH.Message != "预演通过：将向已有工作流追加 SHELL 节点及所选连线" {
		t.Fatalf("reuse zh message = %q", reuseZH.Message)
	}

	reuseEN, err := service.PushDolphin(enCtx, actor, task.ID, &DolphinPushRequest{
		Mode: "reuse", ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, DryRun: true,
	})
	if err != nil {
		t.Fatalf("reuse en dry-run: %v", err)
	}
	if reuseEN.Message != "Dry run passed: will add a SHELL node and selected edges to the workflow" {
		t.Fatalf("reuse en message = %q", reuseEN.Message)
	}

	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}

	updateZH, err := service.PushDolphin(zhCtx, actor, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID, DryRun: true,
	})
	if err != nil {
		t.Fatalf("update zh dry-run: %v", err)
	}
	if updateZH.Message != "预演通过：将覆盖已绑定 SHELL 节点并保留现有连线" {
		t.Fatalf("update zh message = %q", updateZH.Message)
	}

	updateEN, err := service.PushDolphin(enCtx, actor, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID, DryRun: true,
	})
	if err != nil {
		t.Fatalf("update en dry-run: %v", err)
	}
	if updateEN.Message != "Dry run passed: will overwrite the bound SHELL node and keep existing edges" {
		t.Fatalf("update en message = %q", updateEN.Message)
	}
}

func TestPushDolphinNewWorkflowCustomSchedule(t *testing.T) {
	newTrackingServer := func(t *testing.T) (*httptest.Server, *[]string, *string) {
		t.Helper()
		var calls []string
		var lastScheduleJSON string
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			calls = append(calls, request.Method+" "+request.URL.Path)
			switch {
			case strings.HasSuffix(request.URL.Path, "/tenants/list"):
				writeDolphinOK(writer, []map[string]any{{"id": 1, "tenantCode": "default"}})
			case strings.Contains(request.URL.Path, "gen-task-codes"):
				writeDolphinOK(writer, []int64{88001})
			case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/process-definition"):
				writeDolphinOK(writer, map[string]any{"code": 91001, "version": 1})
			case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/schedules"):
				body, _ := io.ReadAll(request.Body)
				form, _ := url.ParseQuery(string(body))
				lastScheduleJSON = form.Get("schedule")
				writeDolphinOK(writer, map[string]any{"id": 77})
			case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/schedules"):
				writeDolphinOK(writer, map[string]any{"totalList": []map[string]any{{"id": 77, "releaseState": "OFFLINE"}}})
			case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/schedules/77/online"):
				writeDolphinOK(writer, true)
			default:
				writeDolphinOK(writer, true)
			}
		}))
		t.Cleanup(server.Close)
		return server, &calls, &lastScheduleJSON
	}

	hasCall := func(calls []string, needle string) bool {
		for _, c := range calls {
			if strings.Contains(c, needle) {
				return true
			}
		}
		return false
	}

	t.Run("custom schedule online by default", func(t *testing.T) {
		server, calls, schedJSON := newTrackingServer(t)
		service, task, connID := newBoundPushService(t, server)
		res, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode:             "new",
			ConnectionID:     connID,
			ProjectCode:      7,
			WorkflowName:     "wf-sched-on",
			ScheduleCron:     "0 9 * * MON-FRI",
			ScheduleTimezone: "Asia/Shanghai",
		})
		if err != nil {
			t.Fatalf("push custom schedule online: %v", err)
		}
		if res.Warning != "" {
			t.Fatalf("unexpected warning: %q", res.Warning)
		}
		if !strings.Contains(*schedJSON, `"crontab":"0 0 9 ? * MON-FRI"`) || !strings.Contains(*schedJSON, `"timezoneId":"Asia/Shanghai"`) {
			t.Fatalf("unexpected schedule payload: %s", *schedJSON)
		}
		if !hasCall(*calls, "POST /projects/7/schedules/77/online") {
			t.Fatalf("expected schedule to be brought online, calls=%v", *calls)
		}
	})

	t.Run("custom schedule paused when schedule_online is false", func(t *testing.T) {
		server, calls, schedJSON := newTrackingServer(t)
		service, task, connID := newBoundPushService(t, server)
		online := false
		_, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode:             "new",
			ConnectionID:     connID,
			ProjectCode:      7,
			WorkflowName:     "wf-sched-off",
			ScheduleCron:     "0 9 * * MON-FRI",
			ScheduleTimezone: "UTC",
			ScheduleOnline:   &online,
		})
		if err != nil {
			t.Fatalf("push custom schedule paused: %v", err)
		}
		if !strings.Contains(*schedJSON, `"timezoneId":"UTC"`) {
			t.Fatalf("unexpected schedule payload: %s", *schedJSON)
		}
		if hasCall(*calls, "/online") {
			t.Fatalf("did not expect OnlineSchedules when schedule_online=false, calls=%v", *calls)
		}
	})

	t.Run("no schedule skips OnlineSchedules", func(t *testing.T) {
		server, calls, _ := newTrackingServer(t)
		service, task, connID := newBoundPushService(t, server)
		_, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode:         "new",
			ConnectionID: connID,
			ProjectCode:  7,
			WorkflowName: "wf-no-sched",
		})
		if err != nil {
			t.Fatalf("push without schedule: %v", err)
		}
		if hasCall(*calls, "/schedules") {
			t.Fatalf("expected no schedule calls when no schedule requested, calls=%v", *calls)
		}
	})

	t.Run("invalid cron and timezone return 400 ErrDolphinPushInvalid", func(t *testing.T) {
		server, _, _ := newTrackingServer(t)
		service, task, connID := newBoundPushService(t, server)
		actor := executionapp.Actor{UserID: 1, IsAdmin: true}

		_, err := service.PushDolphin(context.Background(), actor, task.ID, &DolphinPushRequest{
			Mode:         "new",
			ConnectionID: connID,
			ProjectCode:  7,
			WorkflowName: "wf-bad-cron",
			ScheduleCron: "invalid cron",
			DryRun:       true,
		})
		if !errors.Is(err, ErrDolphinPushInvalid) {
			t.Fatalf("expected ErrDolphinPushInvalid for bad cron, got %v", err)
		}

		_, err = service.PushDolphin(context.Background(), actor, task.ID, &DolphinPushRequest{
			Mode:             "new",
			ConnectionID:     connID,
			ProjectCode:      7,
			WorkflowName:     "wf-bad-tz",
			ScheduleCron:     "0 9 * * *",
			ScheduleTimezone: "Mars/Olympus",
			DryRun:           true,
		})
		if !errors.Is(err, ErrDolphinPushInvalid) {
			t.Fatalf("expected ErrDolphinPushInvalid for bad timezone, got %v", err)
		}
	})

	t.Run("dry run validates custom schedule and emits dom/dow warning and localized message", func(t *testing.T) {
		server, calls, _ := newTrackingServer(t)
		service, task, connID := newBoundPushService(t, server)
		zhCtx := locale.WithLocale(context.Background(), locale.ZH)
		res, err := service.PushDolphin(zhCtx, executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode:             "new",
			ConnectionID:     connID,
			ProjectCode:      7,
			WorkflowName:     "wf-dry-dom-dow",
			ScheduleCron:     "0 9 1 * 3",
			ScheduleTimezone: "Asia/Shanghai",
			DryRun:           true,
		})
		if err != nil {
			t.Fatalf("dry-run custom schedule: %v", err)
		}
		if !strings.Contains(res.Message, "0 0 9 1 * ?") || !strings.Contains(res.Message, "Asia/Shanghai") {
			t.Fatalf("unexpected dry-run message: %q", res.Message)
		}
		if !strings.Contains(res.Warning, "日期与星期") {
			t.Fatalf("expected dom/dow warning, got %q", res.Warning)
		}
		if hasCall(*calls, "POST /projects/7/process-definition") {
			t.Fatalf("dry-run must not write workflow, calls=%v", *calls)
		}
	})

	t.Run("backward compatible use_builtin_schedule and reuse warning", func(t *testing.T) {
		server, calls, schedJSON := newTrackingServer(t)
		service, task, connID := newBoundPushService(t, server)
		task.Definition = JSONMap{"schedule": map[string]any{"enabled": true, "cron_expr": "0 8 * * *", "timezone": "Asia/Tokyo"}}
		if err := service.repo.UpdateTask(context.Background(), task); err != nil {
			t.Fatalf("update task def: %v", err)
		}
		if _, _, err := service.PublishTask(context.Background(), task.ID, "with schedule", 1); err != nil {
			t.Fatalf("publish task: %v", err)
		}
		_, err := service.PushDolphin(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{
			Mode:               "new",
			ConnectionID:       connID,
			ProjectCode:        7,
			WorkflowName:       "wf-builtin",
			UseBuiltinSchedule: true,
		})
		if err != nil {
			t.Fatalf("push use_builtin_schedule: %v", err)
		}
		if !strings.Contains(*schedJSON, `"crontab":"0 0 8 ? * *"`) || !strings.Contains(*schedJSON, `"timezoneId":"Asia/Tokyo"`) {
			t.Fatalf("unexpected builtin schedule payload: %s", *schedJSON)
		}
		if !hasCall(*calls, "POST /projects/7/schedules/77/online") {
			t.Fatalf("expected builtin schedule online, calls=%v", *calls)
		}
	})
}

func TestPushDolphinUpdatePreservesTaskVersionAndSupportsRepeatedEdits(t *testing.T) {
	server, fake := newDolphinFakeServer(t, dolphinFakeProcess)
	fake.definition["releaseState"] = "ONLINE"
	service, task, connID := newBoundPushService(t, server)
	if err := service.repo.SaveSchedulerBinding(context.Background(), &TaskSchedulerBinding{
		TaskID: task.ID, Kind: SchedulerKindDolphin, ConnectionID: connID, ProjectCode: 7, WorkflowCode: 9, TaskCode: 88,
	}); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}

	if _, err := service.PushDolphin(context.Background(), actor, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID, WorkerGroup: "wg-a",
	}); err != nil {
		t.Fatalf("first STX update failed: %v", err)
	}
	if len(fake.tasks) != 2 {
		t.Fatalf("expected 2 unique task rows after first STX update, got %d: %+v", len(fake.tasks), fake.tasks)
	}
	if jsonNumberInt(fake.tasks[1]["version"]) != 2 {
		t.Fatalf("expected DS to bump task 88 to version 2, got %v", fake.tasks[1]["version"])
	}
	if jsonNumberInt(fake.relations[0]["postTaskVersion"]) != 2 {
		t.Fatalf("expected DS to sync postTaskVersion to 2, got %v", fake.relations[0]["postTaskVersion"])
	}

	client := newDolphinClient(&SchedulerConnection{BaseURL: server.URL, Token: "tok"}, nil)
	if err := client.Release(context.Background(), 7, 9, "OFFLINE"); err != nil {
		t.Fatalf("canvas offline failed: %v", err)
	}
	canvasDef, err := client.GetDefinition(context.Background(), 7, 9)
	if err != nil {
		t.Fatalf("canvas get failed: %v", err)
	}
	var editedTasks []json.RawMessage
	for _, raw := range canvasDef.Tasks {
		var obj map[string]any
		_ = json.Unmarshal(raw, &obj)
		if fakeInt64(obj["code"]) == 88 {
			obj["description"] = "edited in DS canvas"
		}
		editedTasks = append(editedTasks, marshalRaw(obj))
	}
	canvasDef.Tasks = editedTasks
	if err := client.UpdateDefinition(context.Background(), 7, canvasDef); err != nil {
		t.Fatalf("simulated DS canvas save failed: %v", err)
	}
	if err := client.Release(context.Background(), 7, 9, "ONLINE"); err != nil {
		t.Fatalf("canvas online failed: %v", err)
	}
	if len(fake.tasks) != 2 || jsonNumberInt(fake.tasks[1]["version"]) != 3 {
		t.Fatalf("expected single task row at version 3 after canvas save, got len=%d ver=%v", len(fake.tasks), fake.tasks[1]["version"])
	}

	if _, err := service.PushDolphin(context.Background(), actor, task.ID, &DolphinPushRequest{
		Mode: "update", ConnectionID: connID, WorkerGroup: "wg-b",
	}); err != nil {
		t.Fatalf("second STX update failed: %v", err)
	}
	if len(fake.tasks) != 2 || jsonNumberInt(fake.tasks[1]["version"]) != 4 {
		t.Fatalf("expected single task row at version 4 after second STX update, got len=%d ver=%v", len(fake.tasks), fake.tasks[1]["version"])
	}
	if fake.definition["releaseState"] != "ONLINE" {
		t.Fatalf("expected workflow restored to ONLINE, got %v", fake.definition["releaseState"])
	}
}
