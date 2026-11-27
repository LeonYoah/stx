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

package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func setupK8sAppTestService(t *testing.T, cs *fake.Clientset) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Cluster{}, &ClusterNode{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRepository(db)
	svc := NewService(repo, nil, &ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	mgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return cs, nil
		},
	)
	svc.SetK8sDependencies(mgr, func(string) ([]byte, error) { return []byte("fake-jar-bytes"), nil }, func(context.Context, uint) (bool, error) {
		return true, nil
	})
	return svc
}

func TestK8sApplicationTemplateManagedConfigMapAndEphemeralIsolation(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	svc := setupK8sAppTestService(t, cs)

	// 1) 未传必填 service_account 时拒绝创建 / Reject missing required ServiceAccount
	if _, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:          "missing-sa",
		HostID:        1,
		Namespace:     "app-ns",
		Image:         "apache/seatunnel:3.0.0",
		JavaProxyMode: string(k8s.JavaProxyModeDisabled),
	}); err == nil || !strings.Contains(err.Error(), "service_account") {
		t.Fatalf("expected service_account error, got %v", err)
	}

	// 2) 创建 STX 托管 ConfigMap 模式的 Application 模板 / Create template with stx_managed ConfigMap
	mockProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/v1/config/defaults":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"files":{"seatunnel.yaml":"seatunnel:\n  engine:\n    backup-count: 0\n"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockProxy.Close()

	res, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:                 "prod-app-tpl",
		ClusterCode:          "prodapp",
		HostID:               1,
		Namespace:            "app-ns",
		Image:                "apache/seatunnel:3.0.0",
		ServiceAccount:       "seatunnel-application",
		ConfigSource:         k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceSTXManaged},
		ManagedFiles:         map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 0\n"},
		JavaProxyMode:        string(k8s.JavaProxyModeExternal),
		JavaProxyExternalURL: mockProxy.URL,
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate failed: %v", err)
	}
	tpl := res.Cluster
	if tpl.InfraType != string(infra.TypeK8sAppTemplate) {
		t.Fatalf("expected infra_type=%s, got %s", infra.TypeK8sAppTemplate, tpl.InfraType)
	}
	if res.ProxyStatus == nil || !res.ProxyStatus.Healthy {
		t.Fatalf("expected healthy companion proxy, got %+v", res.ProxyStatus)
	}

	// 校验 ConfigMap 读写与镜像默认配置拉取 / Verify managed ConfigMap read/write and image defaults fetch
	defaults, err := svc.GetK8sConfigDefaults(ctx, tpl.ID)
	if err != nil || !strings.Contains(defaults["seatunnel.yaml"], "backup-count: 0") {
		t.Fatalf("GetK8sConfigDefaults failed: err=%v defaults=%+v", err, defaults)
	}
	if err := svc.WriteK8sConfigMapFile(ctx, tpl, "jvm_options", "-Xmx1g\n", false); err != nil {
		t.Fatalf("WriteK8sConfigMapFile failed: %v", err)
	}
	cmFiles, err := svc.ReadK8sConfigMap(ctx, tpl)
	if err != nil || cmFiles["jvm_options"] != "-Xmx1g\n" {
		t.Fatalf("ReadK8sConfigMap mismatch: err=%v files=%+v", err, cmFiles)
	}

	// 3) 自动注册两个临时实例：1 个运行中、1 个已结束 / Auto-register 1 running + 1 finished ephemeral instance
	runningInst, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID:       tpl.ID,
		SyncJobInstanceID:       101,
		ApplicationID:           "orders-run-aaa111222333",
		HostID:                  1,
		Namespace:               "app-ns",
		AccessMode:              k8s.AccessModeInCluster,
		Version:                 "3.0.0",
		Image:                   "apache/seatunnel:3.0.0",
		MasterHTTPPort:          8080,
		JobMode:                 "streaming",
		EphemeralRetentionHours: 24,
	})
	if err != nil {
		t.Fatalf("RegisterEphemeralAppCluster running failed: %v", err)
	}
	_ = svc.UpdateEphemeralAppClusterStatus(ctx, runningInst.ID, ClusterStatusRunning, "orders-run-aaa111222333-master", "10.0.0.5", nil)

	finishedInst, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID:       tpl.ID,
		SyncJobInstanceID:       102,
		ApplicationID:           "batch-run-bbb111222333",
		HostID:                  1,
		Namespace:               "app-ns",
		AccessMode:              k8s.AccessModeInCluster,
		Version:                 "3.0.0",
		Image:                   "apache/seatunnel:3.0.0",
		MasterHTTPPort:          8080,
		JobMode:                 "batch",
		EphemeralRetentionHours: 1,
	})
	if err != nil {
		t.Fatalf("RegisterEphemeralAppCluster finished failed: %v", err)
	}
	past := time.Now().UTC().Add(-2 * time.Hour)
	_ = svc.UpdateEphemeralAppClusterStatus(ctx, finishedInst.ID, ClusterStatusStopped, "batch-run-bbb111222333-master", "10.0.0.6", &past)

	// 在 fake K8s 中塞入 Job 验证 ListK8sApplications 与 DeleteK8sJobs / Seed K8s Job for live listing & cleanup
	_, _ = cs.BatchV1().Jobs("app-ns").Create(ctx, &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "batch-run-bbb111222333",
			Namespace: "app-ns",
			Labels: map[string]string{
				k8s.AppLabelApplicationID: "batch-run-bbb111222333",
				k8s.AppLabelSTXTemplateID: "1",
			},
		},
		Status: batchv1.JobStatus{Succeeded: 1},
	}, metav1.CreateOptions{})

	// 隔离边界 1：默认 scope=managed 隐藏临时实例；scope=app_instances 仅列出临时实例
	// Boundary #1: default scope=managed hides ephemeral instances; scope=app_instances lists only them
	managedList, managedTotal, err := svc.List(ctx, &ClusterFilter{Scope: "managed", Page: 1, PageSize: 20})
	if err != nil || managedTotal != 1 || len(managedList) != 1 || managedList[0].ID != tpl.ID {
		t.Fatalf("managed scope should return only template, got total=%d len=%d", managedTotal, len(managedList))
	}
	appList, appTotal, err := svc.List(ctx, &ClusterFilter{Scope: "app_instances", Page: 1, PageSize: 20})
	if err != nil || appTotal != 2 || len(appList) != 2 {
		t.Fatalf("app_instances scope should return 2 instances, got total=%d len=%d", appTotal, len(appList))
	}

	// 隔离边界 4：模板健康检查不得因为 0 Pod 误报不健康 / Boundary #4: template health ignores 0 pods
	tplStatus, err := svc.GetStatus(ctx, tpl.ID)
	if err != nil {
		t.Fatalf("GetStatus for template failed: %v", err)
	}
	if tplStatus.HealthStatus != HealthStatusHealthy {
		t.Fatalf("expected template health=healthy, got %s (reasons=%v)", tplStatus.HealthStatus, tplStatus.HealthReasons)
	}

	// 过期清理仅删终态且过期实例，跳过运行中实例 / Cleanup deletes expired terminal instance and skips running one
	cleanupRes, err := svc.CleanupEphemeralAppClusters(ctx, &CleanupEphemeralRequest{
		ParentClusterID: tpl.ID,
		OnlyExpired:     true,
		DeleteK8sJobs:   true,
	})
	if err != nil {
		t.Fatalf("CleanupEphemeralAppClusters failed: %v", err)
	}
	if cleanupRes.DeletedCount != 1 || cleanupRes.SkippedCount != 1 {
		t.Fatalf("unexpected cleanup result: %+v", cleanupRes)
	}
	if _, err := cs.BatchV1().Jobs("app-ns").Get(ctx, "batch-run-bbb111222333", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected cleaned K8s Job to be deleted, err=%v", err)
	}

	// 删除模板同时回收 STX 托管 ConfigMap / Deleting template reclaims managed ConfigMap
	if err := svc.Delete(ctx, tpl.ID, false); err != nil {
		t.Fatalf("Delete template failed: %v", err)
	}
	if _, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-prodapp", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected managed ConfigMap to be deleted on template removal, err=%v", err)
	}
}

// TestK8sApplicationPrecheckHandlerPartialPayloadAndCreateContract 验证：
// 1) 提交前预检 HTTP 接口仅传 host_id/namespace/service_account（不传 name/image）返回 200 结构化体检项；
// 2) 创建模板 HTTP 接口兼容前端表单发出的完整 JSON 契约（managed_files + java_proxy_mode=managed + port + jvm_opts）。
// TestK8sApplicationPrecheckHandlerPartialPayloadAndCreateContract verifies:
// 1) Precheck HTTP handler accepts partial payloads without name/image and returns HTTP 200 items;
// 2) Create template HTTP handler accepts the exact frontend JSON contract (managed_files + managed Java Proxy).
func TestK8sApplicationPrecheckHandlerPartialPayloadAndCreateContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	svc := setupK8sAppTestService(t, cs)
	h := NewHandler(svc, nil)
	r := gin.New()
	r.POST("/api/v1/clusters/k8s/application-precheck", h.K8sApplicationPrecheckHandler)
	r.POST("/api/v1/clusters/k8s/application-templates", h.CreateK8sApplicationTemplateHandler)

	// 1) 仅传 host_id / namespace / service_account（无 name / image）应成功返回 200
	precheckBody := `{"host_id":1,"namespace":"app-ns","service_account":"seatunnel-application"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/k8s/application-precheck", bytes.NewBufferString(precheckBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for partial precheck payload, got %d: %s", w.Code, w.Body.String())
	}
	var precheckResp struct {
		ErrorMsg string            `json:"error_msg"`
		Data     K8sPrecheckResult `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &precheckResp); err != nil {
		t.Fatalf("unmarshal precheck response: %v", err)
	}
	if !precheckResp.Data.Passed || len(precheckResp.Data.Items) == 0 {
		t.Fatalf("expected passed precheck with items, got %+v", precheckResp.Data)
	}

	// 2) 前端创建模板完整 JSON 契约校验（无 active_deadline_seconds=0，使用 managed_files 与 managed Java Proxy）
	createBody := `{
		"name":"ui-app-tpl",
		"host_id":1,
		"namespace":"app-ns",
		"image":"apache/seatunnel:3.1.1",
		"version":"3.1.1",
		"service_account":"seatunnel-application",
		"master_cpu_cores":1,
		"master_memory_mb":2048,
		"master_port":5801,
		"master_http_port":8080,
		"worker_count":1,
		"worker_cpu_cores":1,
		"worker_memory_mb":2048,
		"worker_slots":2,
		"config_source":{"mode":"stx_managed","files":["seatunnel.yaml"]},
		"managed_files":{"seatunnel.yaml":"seatunnel:\n  engine:\n    backup-count: 0\n"},
		"master_node_selector":{"workload":"seatunnel"},
		"worker_node_selector":{"workload":"seatunnel"},
		"retention_seconds":3600,
		"ephemeral_retention_hours":24,
		"java_proxy_mode":"managed",
		"java_proxy_port":18080,
		"java_proxy_jvm_opts":"-Xmx512m"
	}`
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/k8s/application-templates", bytes.NewBufferString(createBody))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 for create application template, got %d: %s", w2.Code, w2.Body.String())
	}

	// 3) image_default 模板在详情页「配置管理」首次编辑保存时自动升级为 stx_managed 并落盘托管 ConfigMap
	// 3) An image_default template auto-promotes to stx_managed on first write from Configs workbench
	imgDefaultRes, err := svc.CreateK8sApplicationTemplate(context.Background(), &K8sAppTemplateRequest{
		Name:           "img-default-tpl",
		ClusterCode:    "imgdef",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create image_default template failed: %v", err)
	}
	if err := svc.WriteK8sConfigMapFile(context.Background(), imgDefaultRes.Cluster, "seatunnel.yaml", "seatunnel:\n  engine:\n    backup-count: 0\n", false); err != nil {
		t.Fatalf("expected image_default template to auto-promote on first config write, got %v", err)
	}
	promoted, err := svc.repo.GetByID(context.Background(), imgDefaultRes.Cluster.ID, false)
	if err != nil {
		t.Fatalf("reload promoted template: %v", err)
	}
	if promotedCfg := promoted.K8sApplicationConfig(); promotedCfg == nil || promotedCfg.ConfigSource.Mode != k8s.ConfigSourceSTXManaged || promotedCfg.ConfigSource.ConfigMapName != "stx-app-cfg-imgdef" {
		t.Fatalf("expected promoted stx_managed config source, got %+v", promotedCfg)
	}
}
