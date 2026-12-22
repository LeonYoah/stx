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
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	fakerest "k8s.io/client-go/rest/fake"
)

func TestUnwrapPrecheckPayloadReturnsInnerMessage(t *testing.T) {
	raw := `{"success":true,"message":"{\"running\":false,\"status\":\"success\",\"exit_code\":0}"}`
	got := unwrapPrecheckPayload(raw)
	want := `{"running":false,"status":"success","exit_code":0}`
	if got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}
}

func TestUnwrapPrecheckPayloadFallsBackToOriginalOutput(t *testing.T) {
	raw := `{"running":true,"status":"running"}`
	got := unwrapPrecheckPayload(raw)
	if got != raw {
		t.Fatalf("expected raw output, got %s", got)
	}
}

type staticK8sClusterProvider struct {
	cluster *clusterapp.Cluster
}

func (p staticK8sClusterProvider) Get(_ context.Context, id uint) (*clusterapp.Cluster, error) {
	if p.cluster != nil && p.cluster.ID == id {
		return p.cluster, nil
	}
	return nil, clusterapp.ErrClusterNotFound
}

func (p staticK8sClusterProvider) RegisterEphemeralAppCluster(context.Context, *clusterapp.RegisterEphemeralAppClusterRequest) (*clusterapp.Cluster, error) {
	return nil, nil
}

func (p staticK8sClusterProvider) UpdateEphemeralAppClusterStatus(context.Context, uint, clusterapp.ClusterStatus, string, string, *time.Time) error {
	return nil
}

type podLogFakeClientset struct {
	kubernetes.Interface
	logs map[string]string
}

func (c *podLogFakeClientset) CoreV1() corev1client.CoreV1Interface {
	return &podLogFakeCoreV1{CoreV1Interface: c.Interface.CoreV1(), logs: c.logs}
}

type podLogFakeCoreV1 struct {
	corev1client.CoreV1Interface
	logs map[string]string
}

func (c *podLogFakeCoreV1) Pods(namespace string) corev1client.PodInterface {
	return &podLogFakePods{PodInterface: c.CoreV1Interface.Pods(namespace), namespace: namespace, logs: c.logs}
}

type podLogFakePods struct {
	corev1client.PodInterface
	namespace string
	logs      map[string]string
}

func (c *podLogFakePods) GetLogs(name string, _ *corev1.PodLogOptions) *rest.Request {
	body := c.logs[name]
	fakeClient := &fakerest.RESTClient{
		Client: fakerest.CreateHTTPClient(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
		NegotiatedSerializer: scheme.Codecs.WithoutConversion(),
		GroupVersion:         corev1.SchemeGroupVersion,
		VersionedAPIPath:     "/api/v1/namespaces/" + c.namespace + "/pods/" + name + "/log",
	}
	return fakeClient.Request()
}

func setupK8sSessionLogsService(t *testing.T, pods []*corev1.Pod, logsByPod map[string]string) (*Service, *clusterapp.Cluster, *JobInstance) {
	t.Helper()
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Task{}, &TaskVersion{}, &JobInstance{}, &JobTable{}, &TaskSchedulerBinding{}, &GlobalVariable{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	objs := make([]runtime.Object, 0, len(pods))
	for _, p := range pods {
		objs = append(objs, p)
	}
	cs := fake.NewSimpleClientset(objs...)
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return &podLogFakeClientset{Interface: cs, logs: logsByPod}, nil
		},
	)

	clusterObj := &clusterapp.Cluster{
		ID:             14,
		Name:           "e2e-sess",
		ClusterCode:    "e2esess",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		InfraType:      string(infra.TypeK8sSession),
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              15,
				"namespace":            "seatunnel-e2e-session",
				"access_mode":          "external",
				"external_base_url":    "http://127.0.0.1:31398",
				"master_workload_kind": "StatefulSet",
				"master_workload_name": "e2esess-master",
				"worker_workload_kind": "StatefulSet",
				"worker_workload_name": "e2esess-worker",
			},
		},
	}

	service := NewService(NewRepository(db))
	service.SetApplicationClusterProvider(staticK8sClusterProvider{cluster: clusterObj})
	service.SetK8sClientManager(k8sMgr)
	job := &JobInstance{
		TaskID:        16,
		TaskVersion:   1,
		RunType:       RunTypeRun,
		Status:        JobStatusFailed,
		ClusterID:     14,
		PlatformJobID: "1200",
		EngineJobID:   "90012",
		SubmitSpec: JSONMap{
			"cluster_id":     14,
			"execution_mode": "cluster",
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := service.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	return service, clusterObj, job
}

func TestGetJobLogsK8sSessionFiltersEngineJobIDAndPaginates(t *testing.T) {
	pods := []*corev1.Pod{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-master-0",
				Namespace: "seatunnel-e2e-session",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "e2esess", k8s.LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "e2esess-master"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.1"},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-worker-0",
				Namespace: "seatunnel-e2e-session",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "e2esess", k8s.LabelComponentKey: "worker"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "e2esess-worker"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.2"},
		},
	}
	masterLog := strings.Join([]string{
		"2026-11-28 07:46:06,100 INFO  [JobMaster] [pool-1] - Job 90012 scheduled on cluster",
		"2026-11-28 07:46:07,100 INFO  [JobMaster] [pool-1] - Job 88888 unrelated line",
	}, "\n")
	workerLog := strings.Join([]string{
		"2026-11-28 07:46:08,200 ERROR [TaskExecution] [pool-2] - Job 90012 failed: AssertConnectorException",
		"\tat org.apache.seatunnel.AssertSink.write(AssertSink.java:42)",
		"Caused by: java.lang.IllegalStateException: expected 9999 rows",
		"2026-11-28 07:46:09,300 INFO  [Heartbeat] [pool-3] - Heartbeat OK",
	}, "\n")
	service, _, job := setupK8sSessionLogsService(t, pods, map[string]string{
		"e2esess-master-0": masterLog,
		"e2esess-worker-0": workerLog,
	})
	ctx := context.Background()

	res, err := service.GetJobLogs(ctx, job.ID, "", 65536, "", "")
	if err != nil {
		t.Fatalf("GetJobLogs failed: %v", err)
	}
	if res.Source != "k8s-pod" {
		t.Fatalf("expected source k8s-pod, got %q", res.Source)
	}
	if res.EmptyReason != "" || res.ClusterJobLogMode == "mixed" {
		t.Fatalf("unexpected empty_reason=%q cluster_job_log_mode=%q", res.EmptyReason, res.ClusterJobLogMode)
	}
	if !strings.Contains(res.Logs, "Job 90012 scheduled") || !strings.Contains(res.Logs, "AssertConnectorException") || !strings.Contains(res.Logs, "Caused by: java.lang.IllegalStateException") {
		t.Fatalf("expected matched job logs and stacktrace, got %q", res.Logs)
	}
	if strings.Contains(res.Logs, "88888") || strings.Contains(res.Logs, "Heartbeat OK") {
		t.Fatalf("unrelated log lines should be filtered out, got %q", res.Logs)
	}

	page1, err := service.GetJobLogs(ctx, job.ID, "0", 70, "", "")
	if err != nil {
		t.Fatalf("page1 GetJobLogs failed: %v", err)
	}
	if page1.FileSize <= 70 || page1.NextOffset == "" || page1.NextOffset == "0" {
		t.Fatalf("expected paginated response with next_offset and file_size, got %+v", page1)
	}
	page2, err := service.GetJobLogs(ctx, job.ID, page1.NextOffset, 65536, "", "error")
	if err != nil {
		t.Fatalf("page2 GetJobLogs failed: %v", err)
	}
	if !strings.Contains(page2.Logs, "AssertConnectorException") {
		t.Fatalf("expected error line in page2, got %q", page2.Logs)
	}

	jobNoMatch := &JobInstance{
		TaskID:        16,
		TaskVersion:   1,
		RunType:       RunTypeRun,
		Status:        JobStatusSuccess,
		ClusterID:     14,
		PlatformJobID: "1201",
		EngineJobID:   "77777",
		SubmitSpec:    JSONMap{"cluster_id": 14, "execution_mode": "cluster"},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := service.repo.CreateJobInstance(ctx, jobNoMatch); err != nil {
		t.Fatalf("create jobNoMatch: %v", err)
	}
	fallback, err := service.GetJobLogsWithAppOptions(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, jobNoMatch.ID, "", 65536, "", "", "master", "", 200)
	if err != nil {
		t.Fatalf("fallback GetJobLogsWithAppOptions failed: %v", err)
	}
	if fallback.Source != "k8s-pod" || !strings.Contains(fallback.Logs, "Job 88888 unrelated line") {
		t.Fatalf("expected fallback to master pod logs, got %+v", fallback)
	}
}

func TestGetJobLogsK8sSessionReturnsLogsNotReadyWhenNoPods(t *testing.T) {
	service, _, job := setupK8sSessionLogsService(t, nil, nil)
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return fake.NewSimpleClientset(), nil
		},
	)
	service.SetK8sClientManager(k8sMgr)

	res, err := service.GetJobLogs(context.Background(), job.ID, "", 65536, "", "")
	if err != nil {
		t.Fatalf("GetJobLogs failed: %v", err)
	}
	if res.Source != "k8s-pod" || res.EmptyReason != "logs_not_ready" || res.ClusterJobLogMode == "mixed" {
		t.Fatalf("expected source=k8s-pod empty_reason=logs_not_ready without mixed_log_mode, got %+v", res)
	}
}

type capturePreviewConfigToolClient struct {
	*stubConfigToolClient
	lastPreviewReq *ConfigToolPreviewRequest
}

func (c *capturePreviewConfigToolClient) DeriveUnifiedPreview(_ context.Context, _ *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error) {
	c.lastPreviewReq = req
	return &ConfigToolPreviewResponse{
		OK:            true,
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Http {} }",
		ContentFormat: "hocon",
	}, nil
}

func (c *capturePreviewConfigToolClient) DeriveSourcePreview(_ context.Context, _ *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error) {
	c.lastPreviewReq = req
	return &ConfigToolPreviewResponse{
		OK:            true,
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Http {} }",
		ContentFormat: "hocon",
	}, nil
}

type capturePreviewEngineClient struct {
	stubEngineClient
}

func (c *capturePreviewEngineClient) Submit(_ context.Context, _ *EngineSubmitRequest) (*EngineSubmitResponse, error) {
	return &EngineSubmitResponse{
		JobID:   "91001",
		APIMode: "v2",
	}, nil
}

func TestPreviewTaskAssignsClusterIDAndRewritesK8sCallbackURL(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Task{}, &TaskVersion{}, &JobInstance{}, &JobTable{}, &TaskSchedulerBinding{}, &GlobalVariable{}, &PreviewSession{}, &PreviewTable{}, &PreviewRow{}, &PreviewSchemaEvent{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	k8sCluster := &clusterapp.Cluster{
		ID:             14,
		Name:           "e2e-sess",
		ClusterCode:    "e2esess",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		InfraType:      string(infra.TypeK8sSession),
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":          15,
				"namespace":        "seatunnel-e2e-session",
				"stx_callback_url": "http://192.168.0.105:17800",
			},
		},
	}

	service := NewService(NewRepository(db))
	service.SetApplicationClusterProvider(staticK8sClusterProvider{cluster: k8sCluster})
	toolClient := &capturePreviewConfigToolClient{stubConfigToolClient: &stubConfigToolClient{}}
	service.SetConfigToolClient(toolClient)
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:32147"})
	service.SetRuntimeResolver(&staticRuntimeResolver{endpoint: &EngineEndpoint{BaseURL: "http://127.0.0.1:31398"}})
	service.SetEngineClient(&capturePreviewEngineClient{})

	folder, err := service.CreateTask(ctx, &CreateTaskRequest{
		NodeType: string(TaskNodeTypeFolder),
		Name:     "preview-folder",
	}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}

	k8sTask, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "k8s-preview-loopback",
		ClusterID:     14,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
		Definition: JSONMap{
			"execution_mode": "cluster",
			"preview_http_sink": map[string]interface{}{
				"array_mode": false,
				"url":        "http://127.0.0.1:17800/api/v1/sync/preview/collect",
			},
		},
	}, 1)
	if err != nil {
		t.Fatalf("create k8s task: %v", err)
	}

	job, err := service.PreviewTask(ctx, k8sTask.ID, 1, nil)
	if err != nil {
		t.Fatalf("PreviewTask k8s: %v", err)
	}
	if job.ClusterID != 14 {
		t.Fatalf("expected job.ClusterID=14, got %d", job.ClusterID)
	}
	persisted, err := service.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if persisted.ClusterID != 14 {
		t.Fatalf("expected persisted ClusterID=14, got %d", persisted.ClusterID)
	}
	if cid, ok := intValue(persisted.SubmitSpec, "cluster_id"); !ok || cid != 14 {
		t.Fatalf("expected submit_spec.cluster_id=14, got %#v", persisted.SubmitSpec)
	}
	if toolClient.lastPreviewReq == nil || toolClient.lastPreviewReq.HttpSink == nil {
		t.Fatalf("expected preview request http sink, got %#v", toolClient.lastPreviewReq)
	}
	gotURL, _ := toolClient.lastPreviewReq.HttpSink["url"].(string)
	if !strings.HasPrefix(gotURL, "http://192.168.0.105:17800/api/v1/sync/preview/collect?") {
		t.Fatalf("expected loopback url rewritten to stx_callback_url, got %q", gotURL)
	}
	if arrayMode, ok := toolClient.lastPreviewReq.HttpSink["array_mode"].(bool); !ok || arrayMode {
		t.Fatalf("expected array_mode=false preserved, got %#v", toolClient.lastPreviewReq.HttpSink["array_mode"])
	}

	emptyURLTask, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "k8s-preview-empty-url",
		ClusterID:     14,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
		Definition: JSONMap{
			"execution_mode": "cluster",
			"preview_http_sink": map[string]interface{}{
				"url": "",
			},
		},
	}, 1)
	if err != nil {
		t.Fatalf("create empty url task: %v", err)
	}
	if _, err := service.PreviewTask(ctx, emptyURLTask.ID, 1, nil); err != nil {
		t.Fatalf("PreviewTask empty url: %v", err)
	}
	gotEmptyURL, _ := toolClient.lastPreviewReq.HttpSink["url"].(string)
	if !strings.HasPrefix(gotEmptyURL, "http://192.168.0.105:17800/api/v1/sync/preview/collect?") {
		t.Fatalf("expected empty url filled from stx_callback_url, got %q", gotEmptyURL)
	}

	explicitURLTask, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "k8s-preview-old-platform-url",
		ClusterID:     14,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
		Definition: JSONMap{
			"execution_mode": "cluster",
			"preview_http_sink": map[string]interface{}{
				"url": "http://10.20.0.8:17800/stx/api/v1/sync/preview/collect",
			},
		},
	}, 1)
	if err != nil {
		t.Fatalf("create explicit url task: %v", err)
	}
	if _, err := service.PreviewTask(ctx, explicitURLTask.ID, 1, nil); err != nil {
		t.Fatalf("PreviewTask explicit url: %v", err)
	}
	gotExplicitURL, _ := toolClient.lastPreviewReq.HttpSink["url"].(string)
	if !strings.HasPrefix(gotExplicitURL, "http://192.168.0.105:17800/api/v1/sync/preview/collect?") {
		t.Fatalf("expected old platform URL replaced by cluster callback, got %q", gotExplicitURL)
	}

	bareCluster := &clusterapp.Cluster{
		ID:        2,
		Name:      "bare-metal",
		InfraType: string(infra.TypeBareMetal),
	}
	service.SetApplicationClusterProvider(staticK8sClusterProvider{cluster: bareCluster})
	bareTask, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "bare-preview-loopback",
		ClusterID:     2,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
		Definition: JSONMap{
			"execution_mode": "cluster",
			"preview_http_sink": map[string]interface{}{
				"url": "http://127.0.0.1:17800/api/v1/sync/preview/collect",
			},
		},
	}, 1)
	if err != nil {
		t.Fatalf("create bare task: %v", err)
	}
	bareJob, err := service.PreviewTask(ctx, bareTask.ID, 1, nil)
	if err != nil {
		t.Fatalf("PreviewTask bare: %v", err)
	}
	if bareJob.ClusterID != 2 {
		t.Fatalf("expected bareJob.ClusterID=2, got %d", bareJob.ClusterID)
	}
	gotBareURL, _ := toolClient.lastPreviewReq.HttpSink["url"].(string)
	if !strings.HasPrefix(gotBareURL, "http://127.0.0.1:17800/api/v1/sync/preview/collect?") {
		t.Fatalf("expected bare-metal loopback url preserved when no callback provider is configured, got %q", gotBareURL)
	}

	service.SetControlPlaneCallbackBaseURLProvider(func(_ context.Context, isK8s bool) string {
		if isK8s {
			return "http://stx-backend.stx.svc.cluster.local:17800"
		}
		return "http://10.0.0.8:17880"
	})
	if _, err := service.PreviewTask(ctx, bareTask.ID, 1, nil); err != nil {
		t.Fatalf("PreviewTask bare with callback provider: %v", err)
	}
	gotRewrittenBareURL, _ := toolClient.lastPreviewReq.HttpSink["url"].(string)
	if !strings.HasPrefix(gotRewrittenBareURL, "http://10.0.0.8:17880/api/v1/sync/preview/collect?") {
		t.Fatalf("expected bare-metal loopback url rewritten via callback provider, got %q", gotRewrittenBareURL)
	}

	bareExplicitTask, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "bare-preview-explicit-url",
		ClusterID:     2,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
		Definition: JSONMap{
			"execution_mode": "cluster",
			"preview_http_sink": map[string]interface{}{
				"url": "http://10.20.0.9:17800/custom/collect",
			},
		},
	}, 1)
	if err != nil {
		t.Fatalf("create bare explicit task: %v", err)
	}
	if _, err := service.PreviewTask(ctx, bareExplicitTask.ID, 1, nil); err != nil {
		t.Fatalf("PreviewTask bare explicit: %v", err)
	}
	gotBareExplicitURL, _ := toolClient.lastPreviewReq.HttpSink["url"].(string)
	if !strings.HasPrefix(gotBareExplicitURL, "http://10.20.0.9:17800/custom/collect?") {
		t.Fatalf("expected bare-metal explicit non-loopback url preserved, got %q", gotBareExplicitURL)
	}
}

func TestPreviewWithoutConfigToolDoesNotReportMissingSink(t *testing.T) {
	service := newTestSyncService(t)
	service.SetControlPlaneCallbackBaseURLProvider(func(context.Context, bool) string { return "https://gateway.example/stx" })
	ctx := t.Context()
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: "folder", Name: "preview"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"local", "cluster"} {
		task, err := service.CreateTask(ctx, &CreateTaskRequest{
			ParentID: &folder.ID, NodeType: "file", Name: mode, ClusterID: 3, Content: "env {}",
			Definition: JSONMap{"execution_mode": mode},
		}, 1)
		if err != nil {
			t.Fatal(err)
		}
		job, err := service.PreviewTask(ctx, task.ID, 1, nil)
		if mode == "local" {
			if !errors.Is(err, ErrLocalExecutionUnavailable) || NewHandler(service).getStatusCodeForError(err) != http.StatusServiceUnavailable {
				t.Fatalf("expected local execution unavailable, got %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		note := stringValue(job.ResultPreview, "note")
		if job.Status != JobStatusSuccess || note == "" || strings.Contains(note, "preview_http_sink") {
			t.Fatalf("unexpected preview placeholder: status=%s note=%q", job.Status, note)
		}
	}
}
