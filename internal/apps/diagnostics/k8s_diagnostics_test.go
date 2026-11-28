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

package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

func withTempDiagnosticsStorageDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := config.Config.Storage.BaseDir
	config.Config.Storage.BaseDir = dir
	t.Cleanup(func() {
		config.Config.Storage.BaseDir = prev
	})
	return dir
}

func waitDiagnosticTaskTerminal(t *testing.T, svc *Service, taskID uint) *DiagnosticTask {
	t.Helper()
	var result *DiagnosticTask
	require.Eventually(t, func() bool {
		task, err := svc.GetDiagnosticTaskDetail(t.Context(), taskID)
		if err != nil || task == nil {
			return false
		}
		if !isTerminalDiagnosticTaskStatus(task.Status) {
			return false
		}
		if task.ManifestPath != "" {
			raw, readErr := os.ReadFile(task.ManifestPath)
			if readErr != nil || !strings.Contains(string(raw), `"status": "`+string(task.Status)+`"`) {
				return false
			}
		}
		result = task
		return true
	}, 5*time.Second, 20*time.Millisecond)
	return result
}

func TestK8sDiagnostics_ControlPlaneResourcesSucceedWithoutManagedNodes(t *testing.T) {
	withTempDiagnosticsStorageDir(t)
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()

	bareMetalEmpty := &cluster.Cluster{
		ID:        20,
		Name:      "empty-bm",
		InfraType: string(infra.TypeBareMetal),
		Status:    cluster.ClusterStatusCreated,
	}
	k8sZeroPods := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{bareMetalEmpty, k8sZeroPods},
	}
	alerts := &fakeInspectionAlertReader{
		data: &monitoringapp.AlertInstanceListData{
			Alerts: []*monitoringapp.AlertInstance{
				{
					AlertID:    "alert-k8s-1",
					ClusterID:  "14",
					AlertName:  "SeatunnelMasterUnavailable",
					Severity:   monitoringapp.AlertSeverityCritical,
					Status:     monitoringapp.AlertDisplayStatusFiring,
					FiringAt:   time.Now().UTC().Add(-5 * time.Minute),
					LastSeenAt: time.Now().UTC(),
					Summary:    "master pod not ready",
				},
			},
		},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, alerts)
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{},
	})

	for _, tc := range []struct {
		name      string
		clusterID uint
		resource  DiagnosticResourceCode
		artifact  string
	}{
		{"k8s alert_snapshot", 14, DiagnosticResourceAlertSnapshot, "alert-snapshot.json"},
		{"k8s error_context", 14, DiagnosticResourceErrorContext, "error-context.json"},
		{"k8s process_events", 14, DiagnosticResourceProcessEvents, "process-events.json"},
		{"bare-metal zero-nodes alert_snapshot", 20, DiagnosticResourceAlertSnapshot, "alert-snapshot.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task, err := svc.CreateDiagnosticResourceTask(ctx, tc.resource, &RunDiagnosticResourceRequest{
				ClusterID: tc.clusterID,
			}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
			require.NoError(t, err)
			finalTask := waitDiagnosticTaskTerminal(t, svc, task.ID)
			assert.Equal(t, DiagnosticTaskStatusSucceeded, finalTask.Status)

			artifacts, err := svc.ListDiagnosticTaskArtifacts(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, finalTask.ID)
			require.NoError(t, err)
			found := false
			for _, art := range artifacts {
				if art.Name == tc.artifact {
					found = true
					break
				}
			}
			assert.True(t, found, "expected artifact %s in %+v", tc.artifact, artifacts)
		})
	}

	_, err := svc.CreateDiagnosticTask(ctx, &CreateDiagnosticTaskRequest{
		ClusterID:     20,
		TriggerSource: DiagnosticTaskSourceManual,
	}, 1, "admin")
	require.ErrorIs(t, err, ErrInvalidDiagnosticTaskRequest)
}

func TestK8sDiagnostics_FullTaskAndMultiReplicaPodsProduceRedactedArtifacts(t *testing.T) {
	withTempDiagnosticsStorageDir(t)
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()

	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{clusters: []*cluster.Cluster{k8sCluster}}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)

	k8sClient := &fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10"},
				{Name: "e2esess-master-1", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.11"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.12"},
				{Name: "e2esess-worker-1", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.13"},
			},
		},
		configMapData: map[string]string{
			"seatunnel.yaml":        "seatunnel:\n  engine:\n    backup-count: 1\n    http:\n      port: 8080\n    secret:\n      password: super-secret-password\n",
			"hazelcast-master.yaml": "hazelcast:\n  cluster-name: e2esess\n  network:\n    port:\n      port: 5801\n",
			"jvm_master_options":    "-Xms512m\n-Xmx1g\n",
			"log4j2.properties":     "rootLogger.level = INFO\n",
		},
		podLogsFn: func(_ context.Context, _ *k8s.SessionConfig, podName string, _ int64, sinceTime *time.Time) (string, error) {
			if podName == "e2esess-worker-1" && sinceTime != nil {
				return "", nil
			}
			return "2026-11-28 08:00:00,000 INFO  [SeaTunnel] - pod " + podName + " started with token=top-secret-token\n", nil
		},
	}
	svc.setK8sDiagnosticsClient(k8sClient)

	task, err := svc.CreateDiagnosticTask(ctx, &CreateDiagnosticTaskRequest{
		ClusterID:     14,
		TriggerSource: DiagnosticTaskSourceManual,
		AutoStart:     true,
	}, 1, "admin")
	require.NoError(t, err)
	require.Len(t, task.SelectedNodes, 4)
	require.Len(t, task.NodeExecutions, 4)

	finalTask := waitDiagnosticTaskTerminal(t, svc, task.ID)
	require.Equal(t, DiagnosticTaskStatusSucceeded, finalTask.Status, "failure_reason=%s", finalTask.FailureReason)

	artifacts, err := svc.ListDiagnosticTaskArtifacts(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, finalTask.ID)
	require.NoError(t, err)

	paths := make(map[string]DiagnosticArtifact, len(artifacts))
	for _, art := range artifacts {
		paths[art.Path] = art
	}
	assert.Contains(t, paths, "alert-snapshot.json")
	assert.Contains(t, paths, "error-context.json")
	assert.Contains(t, paths, "process-events.json")
	assert.Contains(t, paths, "config-snapshot.json")
	assert.Contains(t, paths, "manifest.json")
	assert.Contains(t, paths, "index.html")

	var foundConfigYAML, foundMasterLog, foundWorkerFallbackLog bool
	for _, art := range artifacts {
		fullPath := filepath.Join(finalTask.BundleDir, filepath.FromSlash(art.Path))
		contentBytes, readErr := os.ReadFile(fullPath)
		require.NoError(t, readErr)
		content := string(contentBytes)
		assert.NotContains(t, content, "super-secret-password", "config secret must be redacted in %s", art.Path)
		assert.NotContains(t, content, "top-secret-token", "log secret must be redacted in %s", art.Path)

		if strings.HasSuffix(art.Path, "/seatunnel.yaml") {
			foundConfigYAML = true
			assert.Contains(t, content, "backup-count: 1")
		}
		if strings.Contains(art.Path, "e2esess-master-0") && strings.HasPrefix(art.Path, "logs/") {
			foundMasterLog = true
		}
		if strings.Contains(art.Path, "e2esess-worker-1") && strings.HasPrefix(art.Path, "logs/") {
			foundWorkerFallbackLog = true
		}
	}
	assert.True(t, foundConfigYAML, "expected ConfigMap seatunnel.yaml artifact")
	assert.True(t, foundMasterLog, "expected master pod log artifact")
	assert.True(t, foundWorkerFallbackLog, "expected worker-1 fallback pod log artifact")

	htmlBytes, err := os.ReadFile(finalTask.IndexPath)
	require.NoError(t, err)
	assert.Contains(t, string(htmlBytes), "e2esess-master-0")
	assert.Contains(t, string(htmlBytes), "e2esess-worker-1")
}

func TestK8sDiagnostics_ThreadDumpAndJVMDumpSkipGracefully(t *testing.T) {
	withTempDiagnosticsStorageDir(t)
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()

	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{clusters: []*cluster.Cluster{k8sCluster}}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.11"},
			},
		},
		configMapData: map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 1\n"},
		podLogsFn: func(_ context.Context, _ *k8s.SessionConfig, podName string, _ int64, _ *time.Time) (string, error) {
			return "2026-11-28 08:00:00,000 INFO - " + podName + " ready\n", nil
		},
	})

	fullTask, err := svc.CreateDiagnosticTask(ctx, &CreateDiagnosticTaskRequest{
		ClusterID:     14,
		TriggerSource: DiagnosticTaskSourceManual,
		Options: DiagnosticTaskOptions{
			IncludeThreadDump: true,
			IncludeJVMDump:    true,
		},
		AutoStart: true,
	}, 1, "admin")
	require.NoError(t, err)

	finalFull := waitDiagnosticTaskTerminal(t, svc, fullTask.ID)
	require.Equal(t, DiagnosticTaskStatusSucceeded, finalFull.Status, "failure_reason=%s", finalFull.FailureReason)

	stepsByCode := map[DiagnosticStepCode]DiagnosticTaskStep{}
	for _, st := range finalFull.Steps {
		stepsByCode[st.Code] = st
	}
	assert.Equal(t, DiagnosticTaskStatusSucceeded, stepsByCode[DiagnosticStepCodeCollectConfigSnapshot].Status)
	assert.Equal(t, DiagnosticTaskStatusSucceeded, stepsByCode[DiagnosticStepCodeCollectLogSample].Status)
	assert.Equal(t, DiagnosticTaskStatusSkipped, stepsByCode[DiagnosticStepCodeCollectThreadDump].Status)
	assert.Contains(t, stepsByCode[DiagnosticStepCodeCollectThreadDump].Message, "Kubernetes")
	assert.Equal(t, DiagnosticTaskStatusSkipped, stepsByCode[DiagnosticStepCodeCollectJVMDump].Status)
	assert.Contains(t, stepsByCode[DiagnosticStepCodeCollectJVMDump].Message, "Kubernetes")

	for _, res := range []DiagnosticResourceCode{DiagnosticResourceThreadDump, DiagnosticResourceJVMDump} {
		t.Run("resource_"+string(res), func(t *testing.T) {
			task, createErr := svc.CreateDiagnosticResourceTask(ctx, res, &RunDiagnosticResourceRequest{
				ClusterID: 14,
			}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
			require.NoError(t, createErr)
			done := waitDiagnosticTaskTerminal(t, svc, task.ID)
			assert.Equal(t, DiagnosticTaskStatusSucceeded, done.Status)

			var targetStep *DiagnosticTaskStep
			for i := range done.Steps {
				if (res == DiagnosticResourceThreadDump && done.Steps[i].Code == DiagnosticStepCodeCollectThreadDump) ||
					(res == DiagnosticResourceJVMDump && done.Steps[i].Code == DiagnosticStepCodeCollectJVMDump) {
					targetStep = &done.Steps[i]
					break
				}
			}
			require.NotNil(t, targetStep)
			assert.Equal(t, DiagnosticTaskStatusSkipped, targetStep.Status)
			assert.Contains(t, targetStep.Message, "STX Agent")
			for _, nodeExec := range done.NodeExecutions {
				assert.Equal(t, DiagnosticTaskStatusSkipped, nodeExec.Status)
			}
		})
	}
}

func TestK8sDiagnostics_HTTPHandlerRoutesForK8sSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	withTempDiagnosticsStorageDir(t)
	repo, database := newFullDiagnosticsTestDB(t)
	require.NoError(t, database.AutoMigrate(&executionapp.Execution{}, &executionapp.Confirmation{}))

	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{clusters: []*cluster.Cluster{k8sCluster}}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	providers := executionapp.NewProviderRegistry()
	execSvc := executionapp.NewService(executionapp.NewRepository(database), providers)
	svc.SetExecutionService(execSvc)
	providers.Register(diagnosticExecutionModule, svc)
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.11"},
			},
		},
		configMapData: map[string]string{
			"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 1\n",
		},
		podLogsFn: func(_ context.Context, _ *k8s.SessionConfig, podName string, _ int64, _ *time.Time) (string, error) {
			return "2026-11-28 08:00:00,000 INFO - " + podName + " healthy\n", nil
		},
	})

	handler := NewHandler(svc)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsAdmin: true, IsActive: true})
		c.Next()
	})
	router.POST("/api/v1/diagnostics/tasks", handler.CreateDiagnosticTask)
	router.POST("/api/v1/diagnostics/resources/:code/run", handler.RunDiagnosticResource)

	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{"create task", "/api/v1/diagnostics/tasks", `{"cluster_id":14,"trigger_source":"manual","auto_start":true}`},
		{"run alert_snapshot", "/api/v1/diagnostics/resources/alert_snapshot/run", `{"cluster_id":14}`},
		{"run config_snapshot", "/api/v1/diagnostics/resources/config_snapshot/run", `{"cluster_id":14}`},
		{"run log_sample", "/api/v1/diagnostics/resources/log_sample/run", `{"cluster_id":14}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusCreated, rec.Code, "response=%s", rec.Body.String())

			var resp struct {
				ErrorMsg string         `json:"error_msg"`
				Data     DiagnosticTask `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			require.Empty(t, resp.ErrorMsg)
			require.NotZero(t, resp.Data.ID)

			finalTask := waitDiagnosticTaskTerminal(t, svc, resp.Data.ID)
			assert.Equal(t, DiagnosticTaskStatusSucceeded, finalTask.Status, "failure_reason=%s", finalTask.FailureReason)
			artifacts, err := svc.ListDiagnosticTaskArtifacts(t.Context(), executionapp.Actor{UserID: 1, IsAdmin: true}, finalTask.ID)
			require.NoError(t, err)
			assert.NotEmpty(t, artifacts)
		})
	}
}

func TestK8sClientManagerAdapter_FakeClientsetAnd403Events(t *testing.T) {
	now := time.Now().UTC()
	fakeCS := k8sfake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-master-0",
				Namespace: "seatunnel-e2e-session",
				Labels: map[string]string{
					k8s.LabelClusterCodeKey: "e2esess",
					k8s.LabelComponentKey:   "master",
				},
				OwnerReferences: []metav1.OwnerReference{{Kind: "StatefulSet", Name: "e2esess-master"}},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.42.0.10",
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-config",
				Namespace: "seatunnel-e2e-session",
			},
			Data: map[string]string{
				"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 1\n",
			},
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-warn", Namespace: "seatunnel-e2e-session"},
			Type:           corev1.EventTypeWarning,
			Reason:         "FailedScheduling",
			Message:        "insufficient cpu",
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "e2esess-worker-0"},
			Count:          2,
			LastTimestamp:  metav1.NewTime(now),
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-normal", Namespace: "seatunnel-e2e-session"},
			Type:           corev1.EventTypeNormal,
			Reason:         "Started",
			Message:        "Started container",
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "e2esess-master-0"},
			Count:          1,
			LastTimestamp:  metav1.NewTime(now),
		},
	)

	mgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{
				AuthMode: k8s.AuthModeToken,
				APIURL:   "https://127.0.0.1:6443",
				Token:    "test-token",
			}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return fakeCS, nil
		},
	)
	adapter := newK8sDiagnosticsClient(mgr)
	cfg := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session").K8sSessionConfig()

	pods, err := adapter.SessionPods(t.Context(), cfg, "e2esess")
	require.NoError(t, err)
	require.Len(t, pods, 1)
	assert.Equal(t, "e2esess-master-0", pods[0].Name)
	assert.Equal(t, "master", pods[0].Role)

	cm, err := adapter.ReadConfigMap(t.Context(), cfg)
	require.NoError(t, err)
	assert.Contains(t, cm["seatunnel.yaml"], "backup-count: 1")

	events, forbidden, err := adapter.ListNamespaceWarningEvents(t.Context(), cfg)
	require.NoError(t, err)
	assert.False(t, forbidden)
	require.Len(t, events, 1)
	assert.Equal(t, "FailedScheduling", events[0].Reason)

	fakeCS.PrependReactor("list", "events", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "events"}, "", nil)
	})
	events, forbidden, err = adapter.ListNamespaceWarningEvents(t.Context(), cfg)
	require.NoError(t, err)
	assert.True(t, forbidden)
	assert.Nil(t, events)
}
