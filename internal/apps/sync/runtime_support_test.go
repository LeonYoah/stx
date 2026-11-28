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
	if err := db.AutoMigrate(&Task{}, &TaskVersion{}, &JobInstance{}, &TaskSchedulerBinding{}, &GlobalVariable{}); err != nil {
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
