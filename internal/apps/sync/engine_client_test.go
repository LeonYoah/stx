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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestBuildEngineURLWithContextPath(t *testing.T) {
	url, err := buildEngineURL(&EngineEndpoint{BaseURL: "http://127.0.0.1:8080", ContextPath: "/seatunnel"}, "/submit-job", map[string]string{"format": "sql", "jobName": "demo"})
	if err != nil {
		t.Fatalf("buildEngineURL returned error: %v", err)
	}
	want := "http://127.0.0.1:8080/seatunnel/submit-job?format=sql&jobName=demo"
	if url != want {
		t.Fatalf("expected %s, got %s", want, url)
	}
}

func TestSeaTunnelEngineClientSubmitGetAndStop(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/submit-job", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("format"); got != "sql" {
			t.Fatalf("expected format=sql, got %s", got)
		}
		if got := r.URL.Query().Get("jobName"); got != "demo-task" {
			t.Fatalf("expected jobName=demo-task, got %s", got)
		}
		_ = json.NewEncoder(w).Encode(EngineSubmitResponse{JobID: "123", JobName: "demo-task"})
	})
	mux.HandleFunc("/job-info/123", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(EngineJobInfo{JobID: "123", JobName: "demo-task", JobStatus: "RUNNING"})
	})
	mux.HandleFunc("/stop-job", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST, got %s", r.Method)
		}
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("failed to read stop body: %v", err)
		}
		var request map[string]interface{}
		if err := json.Unmarshal(payload, &request); err != nil {
			t.Fatalf("failed to decode stop body: %v", err)
		}
		if got := request["jobId"]; got != "123" {
			t.Fatalf("expected jobId=123, got %#v", got)
		}
		if got := request["isStopWithSavePoint"]; got != true {
			t.Fatalf("expected isStopWithSavePoint=true, got %#v", got)
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/logs/123", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><ul><li><a href="http://127.0.0.1:18081/logs/job-123.log">job-123.log</a></li></ul></body></html>`))
	})
	mux.HandleFunc("/logs/job-123.log", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("line1\nline2"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewSeaTunnelEngineClient()
	endpoint := &EngineEndpoint{BaseURL: server.URL}

	submitResp, err := client.Submit(context.Background(), &EngineSubmitRequest{Endpoint: endpoint, Format: "sql", JobName: "demo-task", Body: []byte("select 1")})
	if err != nil {
		t.Fatalf("Submit returned error: %v", err)
	}
	if submitResp.JobID != "123" {
		t.Fatalf("expected job id 123, got %s", submitResp.JobID)
	}

	jobInfo, err := client.GetJobInfo(context.Background(), endpoint, "123")
	if err != nil {
		t.Fatalf("GetJobInfo returned error: %v", err)
	}
	if jobInfo.JobStatus != "RUNNING" {
		t.Fatalf("expected RUNNING, got %s", jobInfo.JobStatus)
	}

	if err := client.StopJob(context.Background(), endpoint, "123", true); err != nil {
		t.Fatalf("StopJob returned error: %v", err)
	}
	logs, err := client.GetJobLogs(context.Background(), endpoint, "123")
	if err != nil {
		t.Fatalf("GetJobLogs returned error: %v", err)
	}
	if logs != "line1\nline2" {
		t.Fatalf("expected resolved log content, got %q", logs)
	}
}

func TestSeaTunnelEngineClientFallsBackToLegacyV1(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/submit-job", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "<h1>404 Not Found</h1>No context found for request", http.StatusNotFound)
	})
	mux.HandleFunc("/hazelcast/rest/maps/submit-job", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("jobId"); got != "733" {
			t.Fatalf("expected jobId=733, got %s", got)
		}
		_ = json.NewEncoder(w).Encode(EngineSubmitResponse{JobID: "733", JobName: "legacy-demo"})
	})
	mux.HandleFunc("/hazelcast/rest/maps/job-info/733", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(EngineJobInfo{JobID: "733", JobName: "legacy-demo", JobStatus: "FINISHED"})
	})
	mux.HandleFunc("/hazelcast/rest/maps/stop-job", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("jobId"); got != "733" {
			t.Fatalf("expected legacy stop jobId=733, got %s", got)
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/hazelcast/rest/maps/logs/733", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><ul><li><a href="http://127.0.0.1:5801/hazelcast/rest/maps/logs/job-733.log">job-733.log</a></li></ul></body></html>`))
	})
	mux.HandleFunc("/hazelcast/rest/maps/logs/job-733.log", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("legacy-log-line"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewSeaTunnelEngineClient()
	endpoint := &EngineEndpoint{BaseURL: server.URL, LegacyURL: server.URL}

	submitResp, err := client.Submit(context.Background(), &EngineSubmitRequest{
		Endpoint: endpoint,
		Format:   "json",
		JobID:    "733",
		JobName:  "legacy-demo",
		Body:     []byte(`{"env":{"job.mode":"batch"}}`),
	})
	if err != nil {
		t.Fatalf("Submit returned error: %v", err)
	}
	if submitResp.APIMode != "v1" {
		t.Fatalf("expected api mode v1, got %s", submitResp.APIMode)
	}

	jobInfo, err := client.GetJobInfo(context.Background(), &EngineEndpoint{BaseURL: server.URL, LegacyURL: server.URL, APIMode: "v1"}, "733")
	if err != nil {
		t.Fatalf("GetJobInfo legacy returned error: %v", err)
	}
	if jobInfo.JobStatus != "FINISHED" {
		t.Fatalf("expected FINISHED, got %s", jobInfo.JobStatus)
	}

	if err := client.StopJob(context.Background(), &EngineEndpoint{BaseURL: server.URL, LegacyURL: server.URL, APIMode: "v1"}, "733", true); err != nil {
		t.Fatalf("StopJob legacy returned error: %v", err)
	}
	logs, err := client.GetJobLogs(context.Background(), &EngineEndpoint{BaseURL: server.URL, LegacyURL: server.URL, APIMode: "v1"}, "733")
	if err != nil {
		t.Fatalf("GetJobLogs legacy returned error: %v", err)
	}
	if logs != "legacy-log-line" {
		t.Fatalf("expected resolved legacy log content, got %q", logs)
	}
}

func TestSeaTunnelEngineClient_SeaTunnel30_JobInfoWithMultiTableDagAndMetrics(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/job-info/999", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		raw30JobInfo := `{
			"jobId": "999",
			"jobName": "seatunnel-30-multi-table",
			"jobStatus": "RUNNING",
			"createTime": "2026-09-22 10:00:00",
			"finishTime": "",
			"jobDag": {
				"jobId": "999",
				"pipelineEdges": {
					"1": [
						{"inputVertexId": "1", "targetVertexId": "2"}
					]
				},
				"vertexInfoMap": [
					{
						"vertexId": 1,
						"type": "SOURCE",
						"vertexName": "connector-cdc-mysql",
						"tablePaths": ["mydb.users", "mydb.orders"]
					},
					{
						"vertexId": 2,
						"type": "SINK",
						"vertexName": "connector-jdbc",
						"tablePaths": ["sinkdb.users", "sinkdb.orders"]
					}
				]
			},
			"metrics": {
				"TableSourceReceivedCount": {
					"mydb.users": 1500,
					"mydb.orders": 3200
				},
				"TableSinkWriteCount": {
					"sinkdb.users": 1500,
					"sinkdb.orders": 3198
				},
				"TableSourceReceivedQPS": {
					"mydb.users": 150.5,
					"mydb.orders": 320.0
				},
				"TableSinkWriteQPS": {
					"sinkdb.users": 150.0,
					"sinkdb.orders": 319.5
				}
			}
		}`
		_, _ = w.Write([]byte(raw30JobInfo))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewSeaTunnelEngineClient()
	endpoint := &EngineEndpoint{BaseURL: server.URL, APIMode: "v2"}

	jobInfo, err := client.GetJobInfo(context.Background(), endpoint, "999")
	if err != nil {
		t.Fatalf("GetJobInfo returned error: %v", err)
	}

	if jobInfo.JobID != "999" || jobInfo.JobStatus != "RUNNING" {
		t.Fatalf("unexpected job info: %+v", jobInfo)
	}

	vertices, ok := jobInfo.JobDag["vertexInfoMap"].([]interface{})
	if !ok || len(vertices) != 2 {
		t.Fatalf("expected 2 vertices in vertexInfoMap, got: %v", jobInfo.JobDag["vertexInfoMap"])
	}

	v1, ok := vertices[0].(map[string]interface{})
	if !ok || v1["vertexName"] != "connector-cdc-mysql" {
		t.Fatalf("expected vertexName connector-cdc-mysql, got: %v", vertices[0])
	}
	tablePaths, ok := v1["tablePaths"].([]interface{})
	if !ok || len(tablePaths) != 2 {
		t.Fatalf("expected 2 table paths, got: %v", v1["tablePaths"])
	}

	srcTableCounts, ok := jobInfo.Metrics["TableSourceReceivedCount"].(map[string]interface{})
	if !ok || len(srcTableCounts) != 2 {
		t.Fatalf("expected 2 table counts in TableSourceReceivedCount, got: %v", jobInfo.Metrics["TableSourceReceivedCount"])
	}

	merged := mergeJobRuntimeInfo(nil, jobInfo)
	if merged["job_status"] != "RUNNING" {
		t.Fatalf("expected RUNNING in merged result, got %v", merged["job_status"])
	}
	if merged["job_dag"] == nil || merged["metrics"] == nil {
		t.Fatalf("expected job_dag and metrics to be preserved in merged result")
	}
}

func TestResolveK8sEndpointsMultiMasterInClusterAndExternal(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&clusterapp.Cluster{}, &clusterapp.ClusterNode{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	clusterRepo := clusterapp.NewRepository(db)
	ctx := context.Background()

	inCluster := &clusterapp.Cluster{
		Name:           "k8s-ha-incluster",
		ClusterCode:    "hain",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		InfraType:      string(infra.TypeK8sSession),
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "st-ha",
				"access_mode":          "in_cluster",
				"master_http_port":     8080,
				"master_replicas":      2,
				"master_workload_kind": "StatefulSet",
				"master_workload_name": "hain-master",
				"worker_workload_kind": "StatefulSet",
				"worker_workload_name": "hain-worker",
			},
		},
	}
	if err := clusterRepo.Create(ctx, inCluster); err != nil {
		t.Fatalf("create inCluster: %v", err)
	}

	extCluster := &clusterapp.Cluster{
		Name:           "k8s-ha-ext",
		ClusterCode:    "haext",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		InfraType:      string(infra.TypeK8sSession),
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "st-ha",
				"access_mode":          "external",
				"external_base_url":    "http://127.0.0.1:31398",
				"master_http_port":     8080,
				"master_replicas":      2,
				"master_workload_kind": "StatefulSet",
				"master_workload_name": "haext-master",
				"worker_workload_kind": "StatefulSet",
				"worker_workload_name": "haext-worker",
			},
		},
	}
	if err := clusterRepo.Create(ctx, extCluster); err != nil {
		t.Fatalf("create extCluster: %v", err)
	}

	cs := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "hain-master-0",
				Namespace: "st-ha",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "hain", k8s.LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "hain-master"},
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.244.0.10",
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "hain-master-1",
				Namespace: "st-ha",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "hain", k8s.LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "hain-master"},
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.244.0.11",
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "hain-worker-0",
				Namespace: "st-ha",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "hain", k8s.LabelComponentKey: "worker"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "hain-worker"},
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.244.0.12",
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "haext-master-0",
				Namespace: "st-ha",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "haext", k8s.LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "haext-master"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.244.1.10"},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "haext-master-1",
				Namespace: "st-ha",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "haext", k8s.LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "haext-master"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.244.1.11"},
		},
	)
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	resolver := NewDefaultClusterRuntimeResolver(clusterRepo, nil)
	resolver.SetK8sClientManager(k8sMgr)

	inEndpoints, err := resolver.ListEngineEndpoints(ctx, inCluster.ID, nil)
	if err != nil {
		t.Fatalf("ListEngineEndpoints in_cluster failed: %v", err)
	}
	if len(inEndpoints) != 2 {
		t.Fatalf("expected 2 master pod endpoints, got %d (%+v)", len(inEndpoints), inEndpoints)
	}
	if inEndpoints[0].BaseURL != "http://10.244.0.11:8080" || inEndpoints[1].BaseURL != "http://10.244.0.10:8080" {
		t.Fatalf("expected Ready master pod first, got %s, %s", inEndpoints[0].BaseURL, inEndpoints[1].BaseURL)
	}

	extEndpoints, err := resolver.ListEngineEndpoints(ctx, extCluster.ID, nil)
	if err != nil {
		t.Fatalf("ListEngineEndpoints external failed: %v", err)
	}
	if len(extEndpoints) != 1 || extEndpoints[0].BaseURL != "http://127.0.0.1:31398" {
		t.Fatalf("expected single external master endpoint, got %+v", extEndpoints)
	}
}

func TestSeaTunnelEngineClientSubmitRestoreParams(t *testing.T) {
	type capturedQuery struct {
		path               string
		jobID              string
		restoreMode        string
		restoreSourceJobID string
		startWithSavepoint string
	}
	var captured []capturedQuery
	mux := http.NewServeMux()
	record := func(r *http.Request) {
		q := r.URL.Query()
		captured = append(captured, capturedQuery{
			path:               r.URL.Path,
			jobID:              q.Get("jobId"),
			restoreMode:        q.Get("restoreMode"),
			restoreSourceJobID: q.Get("restoreSourceJobId"),
			startWithSavepoint: q.Get("isStartWithSavePoint"),
		})
	}
	mux.HandleFunc("/submit-job", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_ = json.NewEncoder(w).Encode(EngineSubmitResponse{JobID: r.URL.Query().Get("jobId"), JobName: "demo"})
	})
	mux.HandleFunc("/hazelcast/rest/maps/submit-job", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_ = json.NewEncoder(w).Encode(EngineSubmitResponse{JobID: r.URL.Query().Get("jobId"), JobName: "demo"})
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewSeaTunnelEngineClient()
	v2Endpoint := &EngineEndpoint{BaseURL: server.URL}
	v1Endpoint := &EngineEndpoint{BaseURL: server.URL, LegacyURL: server.URL, APIMode: "v1"}

	if _, err := client.Submit(context.Background(), &EngineSubmitRequest{
		Endpoint:           v2Endpoint,
		Format:             "hocon",
		JobID:              "200",
		JobName:            "demo",
		RestoreMode:        "checkpoint",
		RestoreSourceJobID: "100",
		Body:               []byte("env {}"),
	}); err != nil {
		t.Fatalf("Submit v2 checkpoint failed: %v", err)
	}

	if _, err := client.Submit(context.Background(), &EngineSubmitRequest{
		Endpoint:           v2Endpoint,
		Format:             "hocon",
		JobID:              "100",
		JobName:            "demo",
		RestoreMode:        "savepoint",
		RestoreSourceJobID: "100",
		StartWithSavepoint: true,
		Body:               []byte("env {}"),
	}); err != nil {
		t.Fatalf("Submit v2 savepoint failed: %v", err)
	}

	if _, err := client.Submit(context.Background(), &EngineSubmitRequest{
		Endpoint:           v2Endpoint,
		Format:             "hocon",
		JobID:              "100",
		JobName:            "demo",
		StartWithSavepoint: true,
		Body:               []byte("env {}"),
	}); err != nil {
		t.Fatalf("Submit v2 legacy savepoint failed: %v", err)
	}

	if _, err := client.Submit(context.Background(), &EngineSubmitRequest{
		Endpoint:           v1Endpoint,
		Format:             "json",
		JobID:              "200",
		JobName:            "demo",
		RestoreMode:        "CHECKPOINT",
		RestoreSourceJobID: "100",
		Body:               []byte("{}"),
	}); err != nil {
		t.Fatalf("Submit v1 checkpoint failed: %v", err)
	}

	if _, err := client.Submit(context.Background(), &EngineSubmitRequest{
		Endpoint:           v1Endpoint,
		Format:             "json",
		JobID:              "100",
		JobName:            "demo",
		StartWithSavepoint: true,
		Body:               []byte("{}"),
	}); err != nil {
		t.Fatalf("Submit v1 legacy savepoint failed: %v", err)
	}

	want := []capturedQuery{
		{path: "/submit-job", jobID: "200", restoreMode: "CHECKPOINT", restoreSourceJobID: "100", startWithSavepoint: ""},
		{path: "/submit-job", jobID: "100", restoreMode: "SAVEPOINT", restoreSourceJobID: "100", startWithSavepoint: ""},
		{path: "/submit-job", jobID: "100", restoreMode: "", restoreSourceJobID: "", startWithSavepoint: "true"},
		{path: "/hazelcast/rest/maps/submit-job", jobID: "200", restoreMode: "CHECKPOINT", restoreSourceJobID: "100", startWithSavepoint: ""},
		{path: "/hazelcast/rest/maps/submit-job", jobID: "100", restoreMode: "", restoreSourceJobID: "", startWithSavepoint: "true"},
	}
	if len(captured) != len(want) {
		t.Fatalf("captured %d calls, want %d", len(captured), len(want))
	}
	for i := range want {
		if captured[i] != want[i] {
			t.Fatalf("call %d = %+v, want %+v", i, captured[i], want[i])
		}
	}
}
