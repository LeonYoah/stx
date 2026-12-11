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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	appsv1 "k8s.io/api/apps/v1"
	authv1 "k8s.io/api/authorization/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func setupK8sAppTestService(t *testing.T, cs *fake.Clientset) *Service {
	t.Helper()
	return setupK8sAppTestServiceWithAPI(t, cs, "https://127.0.0.1:6443", nil)
}

func setupK8sAppTestServiceWithAPI(t *testing.T, cs *fake.Clientset, apiURL string, rt http.RoundTripper) *Service {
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
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: apiURL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return cs, nil
		},
	)
	if rt != nil {
		mgr.SetTransportFactory(func(_ *rest.Config) (http.RoundTripper, error) {
			return rt, nil
		})
	}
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

	if _, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:          "missing-sa",
		HostID:        1,
		Namespace:     "app-ns",
		Image:         "apache/seatunnel:3.0.0",
		JavaProxyMode: string(k8s.JavaProxyModeDisabled),
	}); err == nil || !strings.Contains(err.Error(), "service_account") {
		t.Fatalf("expected service_account error, got %v", err)
	}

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
	past := time.Now().UTC().Add(-25 * time.Hour)
	_ = svc.UpdateEphemeralAppClusterStatus(ctx, finishedInst.ID, ClusterStatusStopped, "batch-run-bbb111222333-master", "10.0.0.6", &past)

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

	managedList, managedTotal, err := svc.List(ctx, &ClusterFilter{Scope: "managed", Page: 1, PageSize: 20})
	if err != nil || managedTotal != 1 || len(managedList) != 1 || managedList[0].ID != tpl.ID {
		t.Fatalf("managed scope should return only template, got total=%d len=%d", managedTotal, len(managedList))
	}
	appList, appTotal, err := svc.List(ctx, &ClusterFilter{Scope: "app_instances", Page: 1, PageSize: 20})
	if err != nil || appTotal != 2 || len(appList) != 2 {
		t.Fatalf("app_instances scope should return 2 instances, got total=%d len=%d", appTotal, len(appList))
	}

	tplStatus, err := svc.GetStatus(ctx, tpl.ID)
	if err != nil {
		t.Fatalf("GetStatus for template failed: %v", err)
	}
	if tplStatus.HealthStatus != HealthStatusHealthy || tplStatus.Status != ClusterStatusRunning {
		t.Fatalf("expected template running+healthy, got status=%s health=%s (reasons=%v)", tplStatus.Status, tplStatus.HealthStatus, tplStatus.HealthReasons)
	}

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

	if _, err := cs.CoreV1().ConfigMaps("app-ns").Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      k8s.TemplateRuntimeConfigMapName("prodapp"),
			Namespace: "app-ns",
			Labels: map[string]string{
				k8s.LabelManagedByKey:     k8s.LabelManagedByValue,
				k8s.LabelComponentKey:     k8s.AppComponentRuntimeConfig,
				k8s.LabelClusterCodeKey:   "prodapp",
				k8s.AppLabelSTXTemplateID: strconv.FormatUint(uint64(tpl.ID), 10),
			},
		},
		Data: map[string]string{"seatunnel.yaml": "seatunnel: {}"},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed template runtime ConfigMap failed: %v", err)
	}

	if err := svc.Delete(ctx, tpl.ID, false); err != nil {
		t.Fatalf("Delete template failed: %v", err)
	}
	if _, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-prodapp", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected managed ConfigMap to be deleted on template removal, err=%v", err)
	}
	if _, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, k8s.TemplateRuntimeConfigMapName("prodapp"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected template runtime ConfigMap to be deleted on template removal, err=%v", err)
	}

	imgTplRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "img-runtime-cleanup",
		ClusterCode:    "imgrt",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.0",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create image_default template failed: %v", err)
	}
	if _, err := cs.CoreV1().ConfigMaps("app-ns").Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      k8s.TemplateRuntimeConfigMapName("imgrt"),
			Namespace: "app-ns",
			Labels: map[string]string{
				k8s.LabelManagedByKey:     k8s.LabelManagedByValue,
				k8s.LabelComponentKey:     k8s.AppComponentRuntimeConfig,
				k8s.LabelClusterCodeKey:   "imgrt",
				k8s.AppLabelSTXTemplateID: strconv.FormatUint(uint64(imgTplRes.Cluster.ID), 10),
			},
		},
		Data: map[string]string{"hazelcast-master.yaml": "hazelcast: {}"},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed image_default template runtime ConfigMap failed: %v", err)
	}
	if err := svc.DeleteManagedAppTemplateConfigMap(ctx, imgTplRes.Cluster); err != nil {
		t.Fatalf("DeleteManagedAppTemplateConfigMap for image_default failed: %v", err)
	}
	if _, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, k8s.TemplateRuntimeConfigMapName("imgrt"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected image_default template runtime ConfigMap deleted, err=%v", err)
	}
	if err := svc.DeleteManagedAppTemplateConfigMap(ctx, imgTplRes.Cluster); err != nil {
		t.Fatalf("DeleteManagedAppTemplateConfigMap must be idempotent on NotFound: %v", err)
	}
}

func TestK8sApplicationPrecheckHandlerPartialPayloadAndCreateContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
		&rbacv1.Role{
			ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application-role", Namespace: "app-ns"},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch", "create", "delete"}},
				{APIGroups: []string{"batch"}, Resources: []string{"jobs"}, Verbs: []string{"get"}},
			},
		},
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application-rb", Namespace: "app-ns"},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "seatunnel-application-role"},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "seatunnel-application", Namespace: "app-ns"}},
		},
	)
	cs.PrependReactor("create", "subjectaccessreviews", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "authorization.k8s.io", Resource: "subjectaccessreviews"}, "", nil)
	})
	svc := setupK8sAppTestService(t, cs)
	h := NewHandler(svc, nil)
	r := gin.New()
	r.POST("/api/v1/clusters/k8s/application-precheck", h.K8sApplicationPrecheckHandler)
	r.POST("/api/v1/clusters/k8s/application-templates", h.CreateK8sApplicationTemplateHandler)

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
	foundRBACPass := false
	for _, item := range precheckResp.Data.Items {
		if item.Name == "service_account_rbac" && item.Passed && item.Level == "info" {
			foundRBACPass = true
		}
	}
	if !foundRBACPass {
		t.Fatalf("expected service_account_rbac info pass item, got %+v", precheckResp.Data.Items)
	}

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

func TestK8sApplicationPrecheckRBACRejectionAndDegradation(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects stx-manager SA lacking pods create", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "stx-manager", Namespace: "app-ns"}},
		)
		cs.PrependReactor("create", "subjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SubjectAccessReview).DeepCopy()
			ra := review.Spec.ResourceAttributes
			review.Status.Allowed = !(ra != nil && ra.Resource == "pods" && ra.Verb == "create")
			return true, review, nil
		})
		svc := setupK8sAppTestService(t, cs)
		res, err := svc.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:         1,
			Namespace:      "app-ns",
			ServiceAccount: "stx-manager",
		})
		if err != nil {
			t.Fatalf("K8sApplicationPrecheck returned err: %v", err)
		}
		if res.Passed {
			t.Fatalf("expected precheck Passed=false when SA lacks pods:create, got %+v", res)
		}
		foundErr := false
		for _, item := range res.Items {
			if item.Name == "service_account_rbac" && !item.Passed && item.Level == "error" {
				foundErr = true
			}
		}
		if !foundErr {
			t.Fatalf("expected error service_account_rbac item, got %+v", res.Items)
		}
	})

	t.Run("degrades to warning when SAR and RoleBindings are 403", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
		)
		cs.PrependReactor("create", "subjectaccessreviews", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "authorization.k8s.io", Resource: "subjectaccessreviews"}, "", nil)
		})
		cs.PrependReactor("list", "rolebindings", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "rbac.authorization.k8s.io", Resource: "rolebindings"}, "", nil)
		})
		svc := setupK8sAppTestService(t, cs)
		res, err := svc.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:         1,
			Namespace:      "app-ns",
			ServiceAccount: "seatunnel-application",
		})
		if err != nil {
			t.Fatalf("K8sApplicationPrecheck returned err: %v", err)
		}
		if !res.Passed {
			t.Fatalf("expected graceful warning pass on 403 RBAC read, got %+v", res)
		}
		foundWarn := false
		for _, item := range res.Items {
			if item.Name == "service_account_rbac" && item.Passed && item.Level == "warning" {
				foundWarn = true
			}
		}
		if !foundWarn {
			t.Fatalf("expected warning service_account_rbac item, got %+v", res.Items)
		}
	})

	t.Run("checks services delete RBAC when expose_master_node_port is enabled", func(t *testing.T) {
		newSSARFake := func(allowServicesDelete bool) *fake.Clientset {
			cs := fake.NewSimpleClientset(
				&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
			)
			cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
				review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview).DeepCopy()
				ra := review.Spec.ResourceAttributes
				if ra != nil && ra.Resource == "services" && ra.Verb == "delete" {
					review.Status.Allowed = allowServicesDelete
				} else {
					review.Status.Allowed = true
				}
				return true, review, nil
			})
			cs.PrependReactor("create", "subjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
				review := action.(k8stesting.CreateAction).GetObject().(*authv1.SubjectAccessReview).DeepCopy()
				review.Status.Allowed = true
				return true, review, nil
			})
			return cs
		}

		trueVal := true
		svcDenied := setupK8sAppTestService(t, newSSARFake(false))
		deniedRes, err := svcDenied.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:               1,
			Namespace:            "app-ns",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &trueVal,
		})
		if err != nil {
			t.Fatalf("precheck with denied services:delete failed: %v", err)
		}
		if deniedRes.Passed {
			t.Fatalf("expected precheck Passed=false when expose_master_node_port=true and services:delete denied, got %+v", deniedRes)
		}
		foundCleanupErr := false
		for _, item := range deniedRes.Items {
			if item.Name == "rbac_rest_nodeport_cleanup" && !item.Passed && item.Level == "error" && strings.Contains(item.Message, "services (delete)") {
				foundCleanupErr = true
			}
		}
		if !foundCleanupErr {
			t.Fatalf("expected rbac_rest_nodeport_cleanup error item mentioning services (delete), got %+v", deniedRes.Items)
		}

		tplRes, err := svcDenied.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
			Name:                 "tpl-expose-nodeport",
			HostID:               1,
			Namespace:            "app-ns",
			AccessMode:           string(k8s.AccessModeExternal),
			Image:                "apache/seatunnel:3.1.0",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &trueVal,
			JavaProxyMode:        string(k8s.JavaProxyModeDisabled),
		})
		if err != nil {
			t.Fatalf("create template with expose_master_node_port failed: %v", err)
		}
		inheritedRes, err := svcDenied.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:            1,
			Namespace:         "app-ns",
			ServiceAccount:    "seatunnel-application",
			TemplateClusterID: tplRes.Cluster.ID,
		})
		if err != nil {
			t.Fatalf("precheck inheriting template_cluster_id failed: %v", err)
		}
		if inheritedRes.Passed {
			t.Fatalf("expected precheck Passed=false when template has expose_master_node_port=true and services:delete denied, got %+v", inheritedRes)
		}

		falseVal := false
		explicitFalseOverride, err := svcDenied.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:               1,
			Name:                 "tpl-expose-nodeport",
			Namespace:            "app-ns",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &falseVal,
			TemplateClusterID:    tplRes.Cluster.ID,
		})
		if err != nil {
			t.Fatalf("edit precheck with explicit expose_master_node_port=false failed: %v", err)
		}
		if !explicitFalseOverride.Passed {
			t.Fatalf("expected edit precheck Passed=true when own name matches template_cluster_id and expose_master_node_port explicitly disabled, got %+v", explicitFalseOverride)
		}

		tplOffRes, err := svcDenied.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
			Name:                 "tpl-expose-nodeport-off",
			HostID:               1,
			Namespace:            "app-ns",
			AccessMode:           string(k8s.AccessModeExternal),
			Image:                "apache/seatunnel:3.1.0",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &falseVal,
			JavaProxyMode:        string(k8s.JavaProxyModeDisabled),
		})
		if err != nil {
			t.Fatalf("create template with expose_master_node_port=false failed: %v", err)
		}
		offPrecheck, err := svcDenied.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:            1,
			Namespace:         "app-ns",
			ServiceAccount:    "seatunnel-application",
			TemplateClusterID: tplOffRes.Cluster.ID,
		})
		if err != nil {
			t.Fatalf("precheck inheriting explicit-false template failed: %v", err)
		}
		if !offPrecheck.Passed {
			t.Fatalf("expected precheck Passed=true when template explicitly disables expose_master_node_port, got %+v", offPrecheck)
		}

		renameConflict, err := svcDenied.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:               1,
			Name:                 "tpl-expose-nodeport-off",
			Namespace:            "app-ns",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &falseVal,
			TemplateClusterID:    tplRes.Cluster.ID,
		})
		if err != nil {
			t.Fatalf("edit precheck with conflicting template name failed: %v", err)
		}
		if renameConflict.Passed {
			t.Fatalf("expected edit precheck Passed=false when renamed to another existing template, got %+v", renameConflict)
		}
		foundDupErr := false
		for _, item := range renameConflict.Items {
			if item.Name == "cluster_name" && !item.Passed && item.Level == "error" {
				foundDupErr = true
			}
		}
		if !foundDupErr {
			t.Fatalf("expected cluster_name error item on conflicting rename, got %+v", renameConflict.Items)
		}

		svcAllowed := setupK8sAppTestService(t, newSSARFake(true))
		allowedRes, err := svcAllowed.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:               1,
			Namespace:            "app-ns",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &trueVal,
		})
		if err != nil {
			t.Fatalf("precheck with allowed services:delete failed: %v", err)
		}
		if !allowedRes.Passed {
			t.Fatalf("expected precheck Passed=true when services:delete allowed, got %+v", allowedRes)
		}
		foundCleanupPass := false
		for _, item := range allowedRes.Items {
			if item.Name == "rbac_rest_nodeport_cleanup" && item.Passed && item.Level == "info" {
				foundCleanupPass = true
			}
		}
		if !foundCleanupPass {
			t.Fatalf("expected rbac_rest_nodeport_cleanup info pass item, got %+v", allowedRes.Items)
		}
	})

	t.Run("host_not_found returns dedicated error instead of API unreachable in both session and application precheck", func(t *testing.T) {
		svc := setupK8sAppTestService(t, fake.NewSimpleClientset())
		svc.SetK8sDependencies(k8s.NewClientManagerWithFactory(
			func(context.Context, uint) (*k8s.Credentials, error) {
				return nil, fmt.Errorf("%w: host: host not found", k8s.ErrHostNotFound)
			},
			func(*rest.Config) (kubernetes.Interface, error) {
				return fake.NewSimpleClientset(), nil
			},
		), nil, nil)

		appRes, err := svc.K8sApplicationPrecheck(ctx, &K8sAppPrecheckRequest{
			HostID:         999,
			Namespace:      "app-ns",
			ServiceAccount: "seatunnel-application",
		})
		if err != nil {
			t.Fatalf("K8sApplicationPrecheck returned unexpected error: %v", err)
		}
		if appRes.Passed || len(appRes.Items) != 1 || appRes.Items[0].Name != "host_not_found" {
			t.Fatalf("expected single host_not_found item, got %+v", appRes)
		}
		if strings.Contains(appRes.Items[0].Message, "Kubernetes API 不可达") {
			t.Fatalf("host_not_found must not masquerade as API unreachable: %q", appRes.Items[0].Message)
		}

		sessRes, err := svc.K8sPrecheck(ctx, &K8sPrecheckRequest{
			HostID:    999,
			Namespace: "seatunnel",
		})
		if err != nil {
			t.Fatalf("K8sPrecheck returned unexpected error: %v", err)
		}
		if sessRes.Passed || len(sessRes.Items) != 1 || sessRes.Items[0].Name != "host_not_found" {
			t.Fatalf("expected single host_not_found item for session precheck, got %+v", sessRes)
		}
	})
}

func TestUpdateK8sApplicationTemplateReconcilesProxyAndValidatesSA(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "sa-one", Namespace: "app-ns"}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "sa-two", Namespace: "app-ns"}},
	)
	svc := setupK8sAppTestService(t, cs)

	created, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "reconcile-tpl",
		ClusterCode:    "rectpl",
		HostID:         1,
		Namespace:      "app-ns",
		AccessMode:     string(k8s.AccessModeInCluster),
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "sa-one",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeManaged),
		JavaProxyPort:  18080,
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate failed: %v", err)
	}
	_, proxySvcName, _ := k8s.ProxyResourceNames("rectpl")
	svcObj, err := cs.CoreV1().Services("app-ns").Get(ctx, proxySvcName, metav1.GetOptions{})
	if err != nil || svcObj.Spec.Type != corev1.ServiceTypeClusterIP {
		t.Fatalf("expected initial ClusterIP proxy service, got svc=%+v err=%v", svcObj, err)
	}

	if _, err := svc.UpdateK8sApplicationTemplate(ctx, created.Cluster.ID, &K8sAppTemplateRequest{
		Name:           "reconcile-tpl",
		HostID:         1,
		Namespace:      "app-ns",
		AccessMode:     string(k8s.AccessModeExternal),
		Image:          "apache/seatunnel:3.1.2",
		ServiceAccount: "nonexistent-sa",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeManaged),
		JavaProxyPort:  18080,
	}); err == nil {
		t.Fatalf("expected UpdateK8sApplicationTemplate to reject missing ServiceAccount")
	}

	updated, err := svc.UpdateK8sApplicationTemplate(ctx, created.Cluster.ID, &K8sAppTemplateRequest{
		Name:              "reconcile-tpl",
		HostID:            1,
		Namespace:         "app-ns",
		AccessMode:        string(k8s.AccessModeExternal),
		Image:             "apache/seatunnel:3.1.2",
		ServiceAccount:    "sa-two",
		ConfigSource:      k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:     string(k8s.JavaProxyModeManaged),
		JavaProxyPort:     18082,
		JavaProxyNodePort: 31082,
	})
	if err != nil {
		t.Fatalf("UpdateK8sApplicationTemplate failed: %v", err)
	}
	if updated.ProxyStatus == nil {
		t.Fatalf("expected proxy reconciliation result on access mode / port / SA update")
	}
	svcObj, err = cs.CoreV1().Services("app-ns").Get(ctx, proxySvcName, metav1.GetOptions{})
	if err != nil || svcObj.Spec.Type != corev1.ServiceTypeNodePort || len(svcObj.Spec.Ports) == 0 || svcObj.Spec.Ports[0].NodePort != 31082 {
		t.Fatalf("expected reconciled NodePort=31082 proxy service, got %+v err=%v", svcObj, err)
	}
	depName, _, _ := k8s.ProxyResourceNames("rectpl")
	depObj, err := cs.AppsV1().Deployments("app-ns").Get(ctx, depName, metav1.GetOptions{})
	if err != nil || depObj.Spec.Template.Spec.Containers[0].Image != "apache/seatunnel:3.1.2" {
		t.Fatalf("expected reconciled proxy deployment image 3.1.2, got %+v err=%v", depObj, err)
	}
}

func TestCleanupEphemeralAppClustersContract(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	svc := setupK8sAppTestService(t, cs)
	tplRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "cleanup-tpl",
		ClusterCode:    "clntpl",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}

	register := func(appID string, status ClusterStatus, finishedAgo *time.Duration, retention int) *Cluster {
		inst, regErr := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
			TemplateClusterID:       tplRes.Cluster.ID,
			SyncJobInstanceID:       1,
			ApplicationID:           appID,
			HostID:                  1,
			Namespace:               "app-ns",
			AccessMode:              k8s.AccessModeInCluster,
			Version:                 "3.1.1",
			Image:                   "apache/seatunnel:3.1.1",
			EphemeralRetentionHours: retention,
		})
		if regErr != nil {
			t.Fatalf("register %s: %v", appID, regErr)
		}
		var fin *time.Time
		if finishedAgo != nil {
			ts := time.Now().UTC().Add(-*finishedAgo)
			fin = &ts
		}
		if err := svc.UpdateEphemeralAppClusterStatus(ctx, inst.ID, status, appID+"-master", "10.0.0.1", fin); err != nil {
			t.Fatalf("update status %s: %v", appID, err)
		}
		return inst
	}

	d30m := 30 * time.Minute
	d3h := 3 * time.Hour
	d30h := 30 * time.Hour
	register("run-active", ClusterStatusRunning, nil, 24)
	register("run-fresh", ClusterStatusStopped, &d30m, 24)
	register("run-3h", ClusterStatusStopped, &d3h, 24)
	register("run-expired", ClusterStatusStopped, &d30h, 24)

	gin.SetMode(gin.TestMode)
	h := NewHandler(svc, nil)
	r := gin.New()
	r.POST("/api/v1/clusters/k8s/ephemeral/cleanup", h.CleanupEphemeralAppClustersHandler)

	postCleanup := func(body string) CleanupEphemeralResult {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/k8s/ephemeral/cleanup", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("cleanup %s returned %d: %s", body, w.Code, w.Body.String())
		}
		var resp struct {
			Data CleanupEphemeralResult `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal cleanup response: %v", err)
		}
		return resp.Data
	}

	resDefault := postCleanup(`{}`)
	if resDefault.DeletedCount != 1 || resDefault.SkippedCount != 3 {
		t.Fatalf("empty {} must only delete expired instance (1), keep fresh & active (3), got %+v", resDefault)
	}

	resOlder := postCleanup(`{"cluster_id":1,"older_than_hours":2}`)
	if resOlder.DeletedCount != 1 || resOlder.SkippedCount != 2 {
		t.Fatalf("older_than_hours=2 with cluster_id alias should delete run-3h only, got %+v", resOlder)
	}

	resAll := postCleanup(`{"parent_cluster_id":1,"only_expired":false}`)
	if resAll.DeletedCount != 1 || resAll.SkippedCount != 1 {
		t.Fatalf("explicit only_expired=false should delete remaining terminal run-fresh and skip active, got %+v", resAll)
	}
}

func TestK8sAppWebUIAndRuntimeStorageAndHealth(t *testing.T) {
	ctx := context.Background()
	gin.SetMode(gin.TestMode)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/namespaces/app-ns/pods/http:live-app-master:8080/proxy/overview") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"projectVersion":"3.1.1"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer apiSrv.Close()

	now := metav1.NewTime(time.Now().UTC().Add(-2 * time.Minute))
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "live-app",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "live-app"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "live-app-master",
				Namespace:         "app-ns",
				CreationTimestamp: now,
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "live-app",
					k8s.AppLabelRole:          "master",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodRunning,
				PodIP:     "10.244.0.99",
				StartTime: &now,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "done-batch-app",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "done-batch-app"},
			},
			Status: batchv1.JobStatus{Succeeded: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "done-batch-app-master",
				Namespace:         "app-ns",
				CreationTimestamp: now,
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "done-batch-app",
					k8s.AppLabelRole:          "master",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodSucceeded,
				PodIP:     "10.244.0.100",
				StartTime: &now,
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "done-batch-app-worker-0",
				Namespace:         "app-ns",
				CreationTimestamp: now,
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "done-batch-app",
					k8s.AppLabelRole:          "worker",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodSucceeded,
				PodIP:     "10.244.0.101",
				StartTime: &now,
			},
		},
	)

	svc := setupK8sAppTestServiceWithAPI(t, cs, apiSrv.URL, apiSrv.Client().Transport)
	h := NewHandler(svc, nil)
	r := gin.New()
	r.GET("/api/v1/clusters/:id/webui-endpoints", h.GetWebUIEndpoints)
	r.Any("/api/v1/clusters/:id/webui/*proxyPath", h.ProxyWebUI)
	r.GET("/api/v1/clusters/:id/runtime-storage", h.GetRuntimeStorage)

	tplRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "img-health-tpl",
		ClusterCode:    "imghlt",
		HostID:         1,
		Namespace:      "app-ns",
		AccessMode:     string(k8s.AccessModeInCluster),
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeManaged),
		JavaProxyPort:  18080,
	})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	tplID := tplRes.Cluster.ID

	unreadyStatus, err := svc.GetStatus(ctx, tplID)
	if err != nil {
		t.Fatalf("GetStatus unready proxy: %v", err)
	}
	if unreadyStatus.HealthStatus != HealthStatusUnhealthy || len(unreadyStatus.HealthReasonDetails) == 0 || unreadyStatus.HealthReasonDetails[0].Code != ClusterHealthReasonProxyUnhealthy {
		t.Fatalf("expected unhealthy proxy status before deployment ready, got %+v", unreadyStatus)
	}

	depName, _, _ := k8s.ProxyResourceNames("imghlt")
	dep, err := cs.AppsV1().Deployments("app-ns").Get(ctx, depName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get proxy deployment: %v", err)
	}
	dep.Status = appsv1.DeploymentStatus{Replicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
	if _, err := cs.AppsV1().Deployments("app-ns").UpdateStatus(ctx, dep, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update proxy deployment status: %v", err)
	}
	readyStatus, err := svc.GetStatus(ctx, tplID)
	if err != nil || readyStatus.HealthStatus != HealthStatusHealthy || readyStatus.Status != ClusterStatusRunning {
		t.Fatalf("expected healthy running template once proxy ready, got %+v err=%v", readyStatus, err)
	}

	wWebUI := httptest.NewRecorder()
	r.ServeHTTP(wWebUI, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/webui-endpoints", nil))
	var tplWebUI WebUIEndpointsResponse
	_ = json.Unmarshal(wWebUI.Body.Bytes(), &tplWebUI)
	if wWebUI.Code != http.StatusOK || tplWebUI.Data == nil || tplWebUI.Data.Available || tplWebUI.Data.Reason != "unsupported_infra_type" {
		t.Fatalf("expected template webui available=false unsupported_infra_type, got code=%d body=%s", wWebUI.Code, wWebUI.Body.String())
	}

	wTplProxy := httptest.NewRecorder()
	r.ServeHTTP(wTplProxy, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/webui/overview", nil))
	if wTplProxy.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 proxying webui on app template, got %d: %s", wTplProxy.Code, wTplProxy.Body.String())
	}

	wStorage := httptest.NewRecorder()
	r.ServeHTTP(wStorage, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/runtime-storage", nil))
	if wStorage.Code != http.StatusOK || !strings.Contains(wStorage.Body.String(), `"config_source":"image_default"`) {
		t.Fatalf("expected 200 image_default runtime-storage for app template, got %d: %s", wStorage.Code, wStorage.Body.String())
	}

	liveInst, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID: tplID,
		SyncJobInstanceID: 201,
		ApplicationID:     "live-app",
		HostID:            1,
		Namespace:         "app-ns",
		AccessMode:        k8s.AccessModeExternal,
		Version:           "3.1.1",
		Image:             "apache/seatunnel:3.1.1",
		MasterHTTPPort:    8080,
	})
	if err != nil {
		t.Fatalf("register live instance: %v", err)
	}
	_ = svc.UpdateEphemeralAppClusterStatus(ctx, liveInst.ID, ClusterStatusRunning, "live-app-master", "10.244.0.99", nil)

	wLiveWebUI := httptest.NewRecorder()
	r.ServeHTTP(wLiveWebUI, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/2/webui-endpoints", nil))
	var liveWebUI WebUIEndpointsResponse
	_ = json.Unmarshal(wLiveWebUI.Body.Bytes(), &liveWebUI)
	if wLiveWebUI.Code != http.StatusOK || liveWebUI.Data == nil || !liveWebUI.Data.Available {
		t.Fatalf("expected running external app instance webui available=true via APIServer proxy, got code=%d body=%s", wLiveWebUI.Code, wLiveWebUI.Body.String())
	}

	routerSrv := httptest.NewServer(r)
	defer routerSrv.Close()
	proxyResp, err := routerSrv.Client().Get(routerSrv.URL + "/api/v1/clusters/2/webui/overview")
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer proxyResp.Body.Close()
	proxyBody, _ := io.ReadAll(proxyResp.Body)
	if proxyResp.StatusCode != http.StatusOK || !strings.Contains(string(proxyBody), `"projectVersion":"3.1.1"`) {
		t.Fatalf("expected proxied overview response from running app instance, got %d: %s", proxyResp.StatusCode, string(proxyBody))
	}

	wInstStorage := httptest.NewRecorder()
	r.ServeHTTP(wInstStorage, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/2/runtime-storage", nil))
	if wInstStorage.Code != http.StatusOK || !strings.Contains(wInstStorage.Body.String(), `"config_source":"image_default"`) {
		t.Fatalf("expected 200 image_default runtime-storage for app instance, got %d: %s", wInstStorage.Code, wInstStorage.Body.String())
	}

	doneInst, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID: tplID,
		SyncJobInstanceID: 202,
		ApplicationID:     "done-batch-app",
		HostID:            1,
		Namespace:         "app-ns",
		AccessMode:        k8s.AccessModeExternal,
		Version:           "3.1.1",
		Image:             "apache/seatunnel:3.1.1",
		MasterHTTPPort:    8080,
	})
	if err != nil {
		t.Fatalf("register done batch instance: %v", err)
	}
	_ = svc.UpdateEphemeralAppClusterStatus(ctx, doneInst.ID, ClusterStatusStopped, "done-batch-app-master", "10.244.0.100", nil)

	wDoneWebUI := httptest.NewRecorder()
	r.ServeHTTP(wDoneWebUI, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/3/webui-endpoints", nil))
	var doneWebUI WebUIEndpointsResponse
	_ = json.Unmarshal(wDoneWebUI.Body.Bytes(), &doneWebUI)
	if wDoneWebUI.Code != http.StatusOK || doneWebUI.Data == nil || doneWebUI.Data.Available || doneWebUI.Data.Reason != "application_not_running" {
		t.Fatalf("expected stopped app instance webui available=false, got code=%d body=%s", wDoneWebUI.Code, wDoneWebUI.Body.String())
	}

	doneStatus, err := svc.GetStatus(ctx, doneInst.ID)
	if err != nil {
		t.Fatalf("GetStatus done batch instance: %v", err)
	}
	if len(doneStatus.Nodes) != 2 || doneStatus.TotalNodes != 2 || doneStatus.OfflineNodes != 0 || doneStatus.HealthStatus != HealthStatusHealthy || doneStatus.Status != ClusterStatusStopped {
		t.Fatalf("expected 2 populated Nodes with 0 offline_nodes and healthy+stopped for Succeeded batch job, got %+v", doneStatus)
	}
}

func TestK8sAppCanceledZeroDeleteStatusAndList(t *testing.T) {
	ctx := context.Background()
	deadlineOne := int64(1)
	now := metav1.NewTime(time.Now().UTC().Add(-1 * time.Minute))
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "canceled-zd-app",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "canceled-zd-app",
					k8s.AppLabelSTXTemplateID: "1",
				},
				Annotations: map[string]string{k8s.AppCanceledAnnotationKey: "true"},
			},
			Spec: batchv1.JobSpec{ActiveDeadlineSeconds: &deadlineOne},
			Status: batchv1.JobStatus{
				Failed: 1,
				Conditions: []batchv1.JobCondition{{
					Type:    batchv1.JobFailed,
					Status:  corev1.ConditionTrue,
					Reason:  "DeadlineExceeded",
					Message: "Job was active longer than specified deadline",
				}},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "canceled-zd-app-master",
				Namespace:         "app-ns",
				CreationTimestamp: now,
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "canceled-zd-app",
					k8s.AppLabelRole:          "master",
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodFailed,
				PodIP: "10.244.0.120",
			},
		},
	)

	svc := setupK8sAppTestService(t, cs)
	tplRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "cancel-tpl",
		ClusterCode:    "cncltpl",
		HostID:         1,
		Namespace:      "app-ns",
		AccessMode:     string(k8s.AccessModeExternal),
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	canceledInst, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID: tplRes.Cluster.ID,
		SyncJobInstanceID: 301,
		ApplicationID:     "canceled-zd-app",
		HostID:            1,
		Namespace:         "app-ns",
		AccessMode:        k8s.AccessModeExternal,
		Version:           "3.1.1",
		Image:             "apache/seatunnel:3.1.1",
		MasterHTTPPort:    8080,
	})
	if err != nil {
		t.Fatalf("register canceled instance: %v", err)
	}
	_ = svc.UpdateEphemeralAppClusterStatus(ctx, canceledInst.ID, ClusterStatusError, "canceled-zd-app-master", "10.244.0.120", nil)

	canceledStatus, err := svc.GetStatus(ctx, canceledInst.ID)
	if err != nil {
		t.Fatalf("GetStatus canceled instance: %v", err)
	}
	if canceledStatus.Status != ClusterStatusStopped || canceledStatus.HealthStatus != HealthStatusHealthy || canceledStatus.OfflineNodes != 0 || len(canceledStatus.HealthReasons) != 0 {
		t.Fatalf("expected stopped/healthy with 0 offline nodes and empty HealthReasons for canceled job, got %+v", canceledStatus)
	}

	runs, err := svc.ListK8sApplications(ctx, tplRes.Cluster.ID)
	if err != nil {
		t.Fatalf("ListK8sApplications failed: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runs))
	}
	if runs[0].Status != ClusterStatusStopped || runs[0].K8sState != k8s.AppStateCanceled || runs[0].FailureReason != "" {
		t.Fatalf("expected stopped + CANCELED + empty FailureReason, got %+v", runs[0])
	}
}

func TestK8sAppTemplateConfigMapValidationAndReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "ext-cm", Namespace: "app-ns"},
			Data:       map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 0\n"},
		},
	)
	svc := setupK8sAppTestService(t, cs)
	h := NewHandler(svc, nil)
	r := gin.New()
	r.PUT("/api/v1/clusters/:id/k8s/configmap/:file", h.UpdateK8sConfigMapFile)
	r.POST("/api/v1/clusters/:id/k8s/configmap/reset", h.ResetK8sAppConfigMapFileHandler)

	tplRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "cfg-guard-tpl",
		ClusterCode:    "cfgguard",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	tpl := tplRes.Cluster

	for _, badName := range []string{"", "   ", ".", "..", "../secret", "a/b.yaml", `a\b.yaml`, "foo..bar", "bad name.yaml", strings.Repeat("a", 254)} {
		err := svc.WriteK8sConfigMapFile(ctx, tpl, badName, "k: v\n", false)
		if !errors.Is(err, ErrInvalidK8sConfigMapFileName) {
			t.Fatalf("expected ErrInvalidK8sConfigMapFileName for %q, got %v", badName, err)
		}
		if gotCode := h.getStatusCodeForError(err); gotCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid file name %q, got %d", badName, gotCode)
		}
	}

	invalidYAMLPayloads := []struct {
		file    string
		content string
	}{
		{file: "seatunnel.yaml", content: "seatunnel:\n  engine: [broken\n"},
		{file: "hazelcast-worker.yaml", content: "cluster-name: no-root\n"},
		{file: "custom.yml", content: "key: [unclosed\n"},
		{file: "empty.yaml", content: "   \n"},
	}
	for _, tc := range invalidYAMLPayloads {
		err := svc.WriteK8sConfigMapFile(ctx, tpl, tc.file, tc.content, false)
		if !errors.Is(err, ErrInvalidK8sConfigMapContent) {
			t.Fatalf("expected ErrInvalidK8sConfigMapContent for %s, got %v", tc.file, err)
		}
		if gotCode := h.getStatusCodeForError(err); gotCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid YAML %s, got %d", tc.file, gotCode)
		}
	}
	if _, getErr := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-cfgguard", metav1.GetOptions{}); !apierrors.IsNotFound(getErr) {
		t.Fatalf("invalid writes must not create ConfigMap, got err=%v", getErr)
	}

	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/clusters/"+strconv.FormatUint(uint64(tpl.ID), 10)+"/k8s/configmap/hazelcast-worker.yaml", bytes.NewBufferString(`{"content":"hazelcast:\n  cluster-name: custom\n"}`))
	putReq.Header.Set("Content-Type", "application/json")
	putW := httptest.NewRecorder()
	r.ServeHTTP(putW, putReq)
	if putW.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid hazelcast-worker.yaml PUT, got %d: %s", putW.Code, putW.Body.String())
	}

	if err := svc.WriteK8sConfigMapFile(ctx, tpl, "krb5.conf", "[libdefaults]\n  default_realm = EXAMPLE.COM\n", false); err != nil {
		t.Fatalf("expected custom non-yaml file write to succeed, got %v", err)
	}
	if err := svc.WriteK8sConfigMapFile(ctx, tpl, "extra.yml", "custom:\n  enabled: true\n", false); err != nil {
		t.Fatalf("expected valid custom yml file write to succeed, got %v", err)
	}

	resetURL := "/api/v1/clusters/" + strconv.FormatUint(uint64(tpl.ID), 10) + "/k8s/configmap/reset"
	doReset := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, resetURL, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	if w := doReset(`{"file_name":"../etc/passwd"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal reset file_name, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReset(`{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing file_name, got %d: %s", w.Code, w.Body.String())
	}

	w1 := doReset(`{"file_name":"hazelcast-worker.yaml"}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200 resetting hazelcast-worker.yaml, got %d: %s", w1.Code, w1.Body.String())
	}
	var resp1 struct {
		ErrorMsg string                     `json:"error_msg"`
		Data     K8sAppConfigMapResetResult `json:"data"`
	}
	if err := json.Unmarshal(w1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("unmarshal reset resp1: %v", err)
	}
	if resp1.Data.ClusterID != tpl.ID || resp1.Data.FileName != "hazelcast-worker.yaml" || resp1.Data.Mode != string(k8s.ConfigSourceSTXManaged) || resp1.Data.ConfigMapName != "stx-app-cfg-cfgguard" {
		t.Fatalf("unexpected reset resp1: %+v", resp1.Data)
	}
	if strings.Join(resp1.Data.Files, ",") != "extra.yml,krb5.conf" {
		t.Fatalf("unexpected remaining files after first reset: %v", resp1.Data.Files)
	}
	cmAfter1, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-cfgguard", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected ConfigMap to still exist with remaining files: %v", err)
	}
	if _, exists := cmAfter1.Data["hazelcast-worker.yaml"]; exists {
		t.Fatalf("hazelcast-worker.yaml should have been removed from ConfigMap")
	}

	if w := doReset(`{"file_name":"extra.yml"}`); w.Code != http.StatusOK {
		t.Fatalf("expected 200 resetting extra.yml, got %d: %s", w.Code, w.Body.String())
	}
	wLast := doReset(`{"file_name":"krb5.conf"}`)
	if wLast.Code != http.StatusOK {
		t.Fatalf("expected 200 resetting last file krb5.conf, got %d: %s", wLast.Code, wLast.Body.String())
	}
	if !strings.Contains(wLast.Body.String(), `"files":[]`) {
		t.Fatalf("expected empty JSON array for files on fallback, got %s", wLast.Body.String())
	}
	var respLast struct {
		ErrorMsg string                     `json:"error_msg"`
		Data     K8sAppConfigMapResetResult `json:"data"`
	}
	if err := json.Unmarshal(wLast.Body.Bytes(), &respLast); err != nil {
		t.Fatalf("unmarshal reset respLast: %v", err)
	}
	if respLast.Data.Mode != string(k8s.ConfigSourceImageDefault) || respLast.Data.ConfigMapName != "" || len(respLast.Data.Files) != 0 {
		t.Fatalf("expected fallback to image_default, got %+v", respLast.Data)
	}
	if _, getErr := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-cfgguard", metav1.GetOptions{}); !apierrors.IsNotFound(getErr) {
		t.Fatalf("expected empty managed ConfigMap to be deleted on last file reset, err=%v", getErr)
	}
	reloaded, err := svc.repo.GetByID(ctx, tpl.ID, false)
	if err != nil {
		t.Fatalf("reload template after reset: %v", err)
	}
	reloadedCfg := reloaded.K8sApplicationConfig()
	if reloadedCfg == nil || reloadedCfg.ConfigSource.Mode != k8s.ConfigSourceImageDefault || reloadedCfg.ConfigSource.ConfigMapName != "" || len(reloadedCfg.ConfigSource.Files) != 0 {
		t.Fatalf("expected DB template config_source reverted to image_default, got %+v", reloadedCfg)
	}

	if wIdem := doReset(`{"file_name":"seatunnel.yaml"}`); wIdem.Code != http.StatusOK {
		t.Fatalf("expected idempotent 200 when resetting already image_default template, got %d: %s", wIdem.Code, wIdem.Body.String())
	}

	extRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "ext-ref-tpl",
		ClusterCode:    "extreftpl",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceExternalRef, ConfigMapName: "ext-cm"},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create external_ref template: %v", err)
	}
	extReq := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/"+strconv.FormatUint(uint64(extRes.Cluster.ID), 10)+"/k8s/configmap/reset", bytes.NewBufferString(`{"file_name":"seatunnel.yaml"}`))
	extReq.Header.Set("Content-Type", "application/json")
	extW := httptest.NewRecorder()
	r.ServeHTTP(extW, extReq)
	if extW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 read-only error for external_ref reset, got %d: %s", extW.Code, extW.Body.String())
	}

	sessionCluster := &Cluster{
		Name:           "k8s-session-cluster",
		ClusterCode:    "k8ssess",
		DeploymentMode: DeploymentModeSeparated,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		Config:         ClusterConfig{},
	}
	if err := svc.repo.Create(ctx, sessionCluster); err != nil {
		t.Fatalf("create session cluster: %v", err)
	}
	sessReq := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/"+strconv.FormatUint(uint64(sessionCluster.ID), 10)+"/k8s/configmap/reset", bytes.NewBufferString(`{"file_name":"seatunnel.yaml"}`))
	sessReq.Header.Set("Content-Type", "application/json")
	sessW := httptest.NewRecorder()
	r.ServeHTTP(sessW, sessReq)
	if sessW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-app-template cluster reset, got %d: %s", sessW.Code, sessW.Body.String())
	}

	if err := svc.WriteK8sConfigMapFile(ctx, reloaded, "jvm_options", "-Xmx2g\n", false); err != nil {
		t.Fatalf("re-seed managed file for zero-delete RBAC test: %v", err)
	}
	cs.PrependReactor("delete", "configmaps", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "", Resource: "configmaps"}, "stx-app-cfg-cfgguard", errors.New("forbidden"))
	})
	wZeroDelete := doReset(`{"file_name":"jvm_options"}`)
	if wZeroDelete.Code != http.StatusOK {
		t.Fatalf("expected 200 fallback on zero-delete RBAC when clearing last file, got %d: %s", wZeroDelete.Code, wZeroDelete.Body.String())
	}
	cmCleared, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-cfgguard", metav1.GetOptions{})
	if err != nil || len(cmCleared.Data) != 0 {
		t.Fatalf("expected zero-delete RBAC fallback to clear ConfigMap data, err=%v data=%v", err, cmCleared.Data)
	}
}

func TestCleanupEphemeralAppClustersUsesParentTemplateLatestRetention(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	svc := setupK8sAppTestService(t, cs)
	tplRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:                    "retention-tpl",
		ClusterCode:             "rettpl",
		HostID:                  1,
		Namespace:               "app-ns",
		Image:                   "apache/seatunnel:3.1.1",
		ServiceAccount:          "seatunnel-application",
		ConfigSource:            k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:           string(k8s.JavaProxyModeDisabled),
		EphemeralRetentionHours: 24,
	})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}

	inst, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID:       tplRes.Cluster.ID,
		SyncJobInstanceID:       1,
		ApplicationID:           "ret-app-18h",
		HostID:                  1,
		Namespace:               "app-ns",
		AccessMode:              k8s.AccessModeInCluster,
		Version:                 "3.1.1",
		Image:                   "apache/seatunnel:3.1.1",
		EphemeralRetentionHours: 24,
		WorkerCount:             3,
	})
	if err != nil {
		t.Fatalf("register ephemeral: %v", err)
	}
	runs, err := svc.ListK8sApplications(ctx, tplRes.Cluster.ID)
	if err != nil || len(runs) != 1 || runs[0].ConfiguredWorkers != 3 {
		t.Fatalf("expected configured_workers=3 in ListK8sApplications, err=%v runs=%+v", err, runs)
	}
	finishedAt := time.Now().UTC().Add(-18 * time.Hour)
	if err := svc.UpdateEphemeralAppClusterStatus(ctx, inst.ID, ClusterStatusStopped, "ret-app-18h-master", "10.0.0.1", &finishedAt); err != nil {
		t.Fatalf("update status: %v", err)
	}

	res24, err := svc.CleanupEphemeralAppClusters(ctx, &CleanupEphemeralRequest{OnlyExpired: true})
	if err != nil {
		t.Fatalf("cleanup at 24h failed: %v", err)
	}
	if res24.DeletedCount != 0 || res24.SkippedCount != 1 {
		t.Fatalf("at 24h retention expected deleted=0 skipped=1, got %+v", res24)
	}

	if _, err := svc.UpdateK8sApplicationTemplate(ctx, tplRes.Cluster.ID, &K8sAppTemplateRequest{
		Name:                    "retention-tpl",
		ClusterCode:             "rettpl",
		HostID:                  1,
		Namespace:               "app-ns",
		Image:                   "apache/seatunnel:3.1.1",
		ServiceAccount:          "seatunnel-application",
		ConfigSource:            k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:           string(k8s.JavaProxyModeDisabled),
		EphemeralRetentionHours: 12,
	}); err != nil {
		t.Fatalf("update template retention to 12h: %v", err)
	}

	res12, err := svc.CleanupEphemeralAppClusters(ctx, &CleanupEphemeralRequest{OnlyExpired: true})
	if err != nil {
		t.Fatalf("cleanup at 12h failed: %v", err)
	}
	if res12.DeletedCount != 1 || res12.SkippedCount != 0 {
		t.Fatalf("at 12h retention expected deleted=1 skipped=0, got %+v", res12)
	}
}
