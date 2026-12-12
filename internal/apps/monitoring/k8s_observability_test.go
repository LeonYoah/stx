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

package monitoring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	hostapp "github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
)

func newFakeK8sManagerForMonitoring(clientset kubernetes.Interface) *k8s.ClientManager {
	loader := func(context.Context, uint) (*k8s.Credentials, error) {
		return &k8s.Credentials{
			AuthMode: k8s.AuthModeToken,
			APIURL:   "https://127.0.0.1:6443",
			Token:    "test-token",
		}, nil
	}
	return k8s.NewClientManagerWithFactory(loader, func(*rest.Config) (kubernetes.Interface, error) {
		return clientset, nil
	})
}

func makeK8sPod(namespace, clusterCode, name, role, podIP string, ready bool, phase corev1.PodPhase, waitingReason string) *corev1.Pod {
	condStatus := corev1.ConditionFalse
	if ready {
		condStatus = corev1.ConditionTrue
	}
	var cs []corev1.ContainerStatus
	if waitingReason != "" {
		cs = []corev1.ContainerStatus{
			{
				Name: name,
				State: corev1.ContainerState{
					Waiting: &corev1.ContainerStateWaiting{Reason: waitingReason},
				},
				RestartCount: 3,
			},
		}
	}
	workloadName := clusterCode + "-" + role
	if role == "hybrid" {
		workloadName = clusterCode + "-master-hybrid"
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels: map[string]string{
				k8s.LabelClusterCodeKey:  clusterCode,
				k8s.LabelComponentKey:    role,
				k8s.LabelEngineMemberKey: "true",
			},
			OwnerReferences: []metav1.OwnerReference{
				{Kind: "StatefulSet", Name: workloadName},
			},
		},
		Status: corev1.PodStatus{
			Phase: podIPPhaseOrDefault(phase),
			PodIP: podIP,
			Conditions: []corev1.PodCondition{
				{Type: corev1.PodReady, Status: condStatus},
			},
			ContainerStatuses: cs,
		},
	}
}

func podIPPhaseOrDefault(phase corev1.PodPhase) corev1.PodPhase {
	if phase == "" {
		return corev1.PodRunning
	}
	return phase
}

func makeK8sSTS(namespace, name string, replicas int32) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: &replicas,
		},
	}
}

func seedK8sSessionCluster(t *testing.T, svc *Service, dbCtx context.Context, accessMode k8s.AccessMode, externalURL string, hybrid bool) *clusterapp.Cluster {
	t.Helper()
	hostID := uint(15)
	k8sCfg := map[string]interface{}{
		"host_id":              hostID,
		"namespace":            "st-ns",
		"management_source":    string(k8s.ManagementSourceSTXDeployed),
		"access_mode":          string(accessMode),
		"external_base_url":    externalURL,
		"master_workload_kind": "StatefulSet",
		"master_workload_name": "e2esess-master",
		"master_replicas":      1,
		"worker_workload_kind": "StatefulSet",
		"worker_workload_name": "e2esess-worker",
		"worker_replicas":      2,
		"master_service_name":  "e2esess-master",
		"master_http_port":     8080,
		"hazelcast_port":       5801,
		"metrics_port":         8080,
		"metrics_path":         "/metrics",
	}
	deployMode := clusterapp.DeploymentModeSeparated
	if hybrid {
		deployMode = clusterapp.DeploymentModeHybrid
		k8sCfg["deployment_mode"] = "hybrid"
		k8sCfg["hybrid_replicas"] = 2
		k8sCfg["hybrid_workload_name"] = "e2esess-master-hybrid"
	}
	item := &clusterapp.Cluster{
		Name:           "e2e-sess",
		ClusterCode:    "e2esess",
		DeploymentMode: deployMode,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: clusterapp.ClusterConfig{
			"env":        "staging",
			"kubernetes": k8sCfg,
		},
		CreatedBy: 1,
	}
	if err := svc.repo.db.WithContext(dbCtx).Create(item).Error; err != nil {
		t.Fatalf("create k8s cluster: %v", err)
	}
	return item
}

func TestCollectK8sMetricsTargets_externalSurvivesSessionPodsFailure(t *testing.T) {
	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("pods list forbidden")
	})
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))

	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeExternal, "http://127.0.0.1:31398", false)

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("expected 1 external target despite SessionPods failure, got %d: %+v", len(targets), targets)
	}
	got := targets[0]
	if got.ClusterID != c.ID || got.Target != "e2esess" || got.ProbeURL != "http://127.0.0.1:31398/metrics" || got.Scope != metricsTargetScopeMasterService {
		t.Fatalf("unexpected external target: %+v", got)
	}
}

func TestCollectK8sMetricsTargets_inClusterScrapesAllPods(t *testing.T) {
	t.Run("separated master and worker pods", func(t *testing.T) {
		service, _, ctx := setupIntegrationStatusService(t, nil)
		clientset := fake.NewSimpleClientset(
			makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.0.10", true, corev1.PodRunning, ""),
			makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.0.11", true, corev1.PodRunning, ""),
			makeK8sPod("st-ns", "e2esess", "e2esess-worker-1", "worker", "10.244.0.12", true, corev1.PodRunning, ""),
		)
		service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
		seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)

		targets, err := service.collectManagedMetricsTargets(ctx)
		if err != nil {
			t.Fatalf("collectManagedMetricsTargets: %v", err)
		}
		if len(targets) != 3 {
			t.Fatalf("expected 3 pod targets, got %d: %+v", len(targets), targets)
		}
		want := map[string]string{
			"e2esess-master-0": "http://10.244.0.10:8080/metrics",
			"e2esess-worker-0": "http://10.244.0.11:8080/metrics",
			"e2esess-worker-1": "http://10.244.0.12:8080/metrics",
		}
		for _, target := range targets {
			if want[target.Target] != target.ProbeURL || target.Scope != metricsTargetScopePod {
				t.Fatalf("unexpected pod target: %+v", target)
			}
		}
	})

	t.Run("hybrid pods", func(t *testing.T) {
		service, _, ctx := setupIntegrationStatusService(t, nil)
		clientset := fake.NewSimpleClientset(
			makeK8sPod("st-ns", "e2esess", "e2esess-master-hybrid-0", "hybrid", "10.244.1.10", true, corev1.PodRunning, ""),
			makeK8sPod("st-ns", "e2esess", "e2esess-master-hybrid-1", "hybrid", "10.244.1.11", true, corev1.PodRunning, ""),
		)
		service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
		seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", true)

		targets, err := service.collectManagedMetricsTargets(ctx)
		if err != nil {
			t.Fatalf("collectManagedMetricsTargets: %v", err)
		}
		if len(targets) != 2 {
			t.Fatalf("expected 2 hybrid pod targets, got %d: %+v", len(targets), targets)
		}
	})
}

func resetK8sPodProxyPermCacheForTest(t *testing.T) {
	t.Helper()
	clearCache := func() {
		k8sPodProxyPermMu.Lock()
		k8sPodProxyPermCache = map[string]k8sPodProxyPermEntry{}
		k8sPodProxyPermMu.Unlock()
	}
	clearCache()
	t.Cleanup(clearCache)
}

func TestCanProxyK8sPods_doesNotCacheTransientError(t *testing.T) {
	resetK8sPodProxyPermCacheForTest(t)

	clientset := fake.NewSimpleClientset()
	calls := 0
	clientset.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls == 1 {
			return true, nil, errors.New("connection refused")
		}
		return true, &authorizationv1.SelfSubjectAccessReview{
			Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true},
		}, nil
	})

	mgr := newFakeK8sManagerForMonitoring(clientset)
	ctx := context.Background()

	allowed, permErr := canProxyK8sPods(ctx, mgr, 77, "st-ns")
	if allowed || permErr == nil {
		t.Fatalf("expected transient error to return false with non-nil error, got allowed=%v err=%v", allowed, permErr)
	}
	allowed, permErr = canProxyK8sPods(ctx, mgr, 77, "st-ns")
	if !allowed || permErr != nil {
		t.Fatalf("expected subsequent allowed check not to be poisoned by cached transient error, got allowed=%v err=%v", allowed, permErr)
	}
	if calls != 2 {
		t.Fatalf("expected 2 SSAR calls when first failed, got %d", calls)
	}
}

func TestCollectK8sMetricsTargets_externalTransientSSARErrorDoesNotFallback(t *testing.T) {
	resetK8sPodProxyPermCacheForTest(t)

	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset(
		makeK8sPod("st-ns", "e2esess", "e2esess-master-hybrid-0", "hybrid", "10.244.0.10", true, corev1.PodRunning, ""),
	)
	calls := 0
	clientset.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls == 1 {
			return true, nil, context.DeadlineExceeded
		}
		return true, &authorizationv1.SelfSubjectAccessReview{
			Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true},
		}, nil
	})
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	seedK8sSessionCluster(t, service, ctx, k8s.AccessModeExternal, "http://127.0.0.1:31398", true)

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets first cycle: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("expected 0 targets on transient SSAR error instead of master_service fallback, got %+v", targets)
	}

	targets, err = service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets second cycle: %v", err)
	}
	if len(targets) != 1 || targets[0].Target != "e2esess-master-hybrid-0" || targets[0].Scope != metricsTargetScopePod {
		t.Fatalf("expected pod target after recovery without poisoned cache, got %+v", targets)
	}
}

func TestCollectK8sMetricsTargets_externalTransientListPodsErrorDoesNotFallback(t *testing.T) {
	resetK8sPodProxyPermCacheForTest(t)

	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authorizationv1.SelfSubjectAccessReview{
			Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true},
		}, nil
	})
	clientset.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, context.DeadlineExceeded
	})
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	seedK8sSessionCluster(t, service, ctx, k8s.AccessModeExternal, "http://127.0.0.1:31398", true)

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("expected 0 targets on transient pods list error, got %+v", targets)
	}
}

func TestCollectK8sMetricsTargets_externalForbiddenListPodsFallsBackToMasterService(t *testing.T) {
	resetK8sPodProxyPermCacheForTest(t)

	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authorizationv1.SelfSubjectAccessReview{
			Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true},
		}, nil
	})
	clientset.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("forbidden"))
	})
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeExternal, "http://127.0.0.1:31398", true)

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].ClusterID != c.ID || targets[0].Target != "e2esess" || targets[0].Scope != metricsTargetScopeMasterService {
		t.Fatalf("expected master_service fallback on forbidden pods list, got %+v", targets)
	}
}

func TestCollectK8sMetricsTargets_externalWithPodProxyAndZeroPodsDoesNotFallback(t *testing.T) {
	resetK8sPodProxyPermCacheForTest(t)

	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authorizationv1.SelfSubjectAccessReview{
			Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true},
		}, nil
	})
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	seedK8sSessionCluster(t, service, ctx, k8s.AccessModeExternal, "http://127.0.0.1:31398", true)

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("expected 0 targets when pod proxy is allowed and 0 pods exist, got %+v", targets)
	}
}

func TestSeatunnelMetricsComponent_exposesPerTargetStatuses(t *testing.T) {
	originalEnabled := config.Config.Observability.Enabled
	t.Cleanup(func() {
		config.Config.Observability.Enabled = originalEnabled
		_ = embedts.Close()
	})
	config.Config.Observability.Enabled = true

	dir := t.TempDir()
	_ = embedts.Close()
	if err := embedts.Start(context.Background(), embedts.Options{Dir: dir, MaxSamples: 10000}); err != nil {
		t.Fatalf("start embedts: %v", err)
	}

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("node_state 1\n"))
	}))
	defer okSrv.Close()

	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset()
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeExternal, okSrv.URL+"?token=secret-value", false)

	data, err := service.GetIntegrationStatus(ctx)
	if err != nil {
		t.Fatalf("GetIntegrationStatus: %v", err)
	}
	metricsComp := componentsByName(data.Components)["seatunnel_metrics"]
	if metricsComp == nil {
		t.Fatal("missing seatunnel_metrics component")
	}
	if len(metricsComp.Targets) != 1 {
		t.Fatalf("expected 1 target status, got %d", len(metricsComp.Targets))
	}
	item := metricsComp.Targets[0]
	if item.ClusterID != c.ID || item.Target != "e2esess" || item.Scope != metricsTargetScopeMasterService || item.State != "pending" {
		t.Fatalf("unexpected target status: %+v", item)
	}
	if strings.Contains(item.URL, "secret-value") {
		t.Fatalf("expected target url to be redacted, got %q", item.URL)
	}
	if metricsComp.Meta["k8s_master_service_clusters"] != "1" {
		t.Fatalf("expected k8s_master_service_clusters meta, got %+v", metricsComp.Meta)
	}
}

func TestGetOverview_alignsHealthAndAlertsWithPlatformHealth(t *testing.T) {
	now := time.Now().UTC()
	hosts := map[uint]*clusterapp.HostInfo{
		1: {
			ID:            1,
			Name:          "host-1",
			IPAddress:     "10.0.0.1",
			AgentID:       "agent-1",
			AgentStatus:   "installed",
			LastHeartbeat: &now,
		},
		2: {
			ID:            2,
			Name:          "host-2",
			IPAddress:     "10.0.0.2",
			AgentID:       "agent-2",
			AgentStatus:   "installed",
			LastHeartbeat: &now,
		},
	}
	service, database, ctx := setupIntegrationStatusService(t, hosts)

	c1 := &clusterapp.Cluster{
		Name:           "warn-cluster",
		DeploymentMode: clusterapp.DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InstallDir:     "/opt/seatunnel",
		CreatedBy:      1,
	}
	c2 := &clusterapp.Cluster{
		Name:           "crit-cluster",
		DeploymentMode: clusterapp.DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InstallDir:     "/opt/seatunnel",
		CreatedBy:      1,
	}
	for _, c := range []*clusterapp.Cluster{c1, c2} {
		if err := database.WithContext(ctx).Create(c).Error; err != nil {
			t.Fatalf("create cluster %s: %v", c.Name, err)
		}
	}
	for _, node := range []*clusterapp.ClusterNode{
		{ClusterID: c1.ID, HostID: 1, Role: clusterapp.NodeRoleMasterWorker, InstallDir: "/opt/seatunnel", HazelcastPort: 5801, Status: clusterapp.NodeStatusRunning, ProcessPID: 101},
		{ClusterID: c2.ID, HostID: 2, Role: clusterapp.NodeRoleMasterWorker, InstallDir: "/opt/seatunnel", HazelcastPort: 5801, Status: clusterapp.NodeStatusRunning, ProcessPID: 102},
	} {
		if err := database.WithContext(ctx).Create(node).Error; err != nil {
			t.Fatalf("create node: %v", err)
		}
	}

	for _, rec := range []*RemoteAlertRecord{
		{
			Fingerprint:    "fp-warn",
			Status:         "firing",
			AlertName:      "MemoryUsageHigh",
			Severity:       "warning",
			ClusterID:      "1",
			ClusterName:    c1.Name,
			StartsAt:       now.Add(-5 * time.Minute).Unix(),
			LastReceivedAt: now,
		},
		{
			Fingerprint:    "fp-crit",
			Status:         "firing",
			AlertName:      "SplitBrainRisk",
			Severity:       "critical",
			ClusterID:      "2",
			ClusterName:    c2.Name,
			StartsAt:       now.Add(-5 * time.Minute).Unix(),
			LastReceivedAt: now,
		},
	} {
		if err := database.WithContext(ctx).Create(rec).Error; err != nil {
			t.Fatalf("create remote alert: %v", err)
		}
	}

	overview, err := service.GetOverview(ctx)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	platformHealth, err := service.GetPlatformHealth(ctx)
	if err != nil {
		t.Fatalf("GetPlatformHealth: %v", err)
	}

	if overview.Stats.HealthyClusters != platformHealth.HealthyClusters ||
		overview.Stats.DegradedClusters != platformHealth.DegradedClusters ||
		overview.Stats.UnhealthyClusters != platformHealth.UnhealthyClusters ||
		overview.Stats.ActiveAlerts1h != platformHealth.ActiveAlerts {
		t.Fatalf("overview stats %+v diverge from platform health %+v", overview.Stats, platformHealth)
	}
	if overview.Stats.DegradedClusters != 1 || overview.Stats.UnhealthyClusters != 1 || overview.Stats.ActiveAlerts1h != 2 {
		t.Fatalf("unexpected overview stats: %+v", overview.Stats)
	}
	if len(overview.Clusters) != 2 || overview.Clusters[0].HealthStatus != "unhealthy" || overview.Clusters[1].HealthStatus != "degraded" {
		t.Fatalf("unexpected cluster sort/health: %+v", overview.Clusters)
	}
}

func TestEvaluateAvailabilityAlerts_k8sSeparatedNodeOfflineWorkerAndMasterLifecycle(t *testing.T) {
	service, database, ctx := setupIntegrationStatusService(t, nil)

	k8sHost := &hostapp.Host{
		ID:        15,
		Name:      "k8s-prod",
		HostType:  hostapp.HostTypeKubernetes,
		Status:    hostapp.HostStatusConnected,
		K8sAPIURL: "https://127.0.0.1:6443",
	}
	if err := database.WithContext(ctx).Create(k8sHost).Error; err != nil {
		t.Fatalf("create k8s host: %v", err)
	}

	masterPod := makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.0.10", true, corev1.PodRunning, "")
	worker0 := makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.0.11", false, corev1.PodRunning, "CrashLoopBackOff")
	worker1 := makeK8sPod("st-ns", "e2esess", "e2esess-worker-1", "worker", "10.244.0.12", false, corev1.PodPending, "ImagePullBackOff")
	clientset := fake.NewSimpleClientset(
		makeK8sSTS("st-ns", "e2esess-master", 1),
		makeK8sSTS("st-ns", "e2esess-worker", 2),
		masterPod,
		worker0,
		worker1,
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)

	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("first eval: %v", err)
	}
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: AlertRuleKeyNodeOffline, ClusterID: c.ID, NodeID: 0, HostID: 15, ProcessName: "e2esess-worker-0",
	}, time.Hour)
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: AlertRuleKeyNodeOffline, ClusterID: c.ID, NodeID: 0, HostID: 15, ProcessName: "e2esess-worker-1",
	}, time.Hour)
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: clusterRuleKeyWorkerInsufficient, ClusterID: c.ID,
	}, time.Hour)

	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("second eval: %v", err)
	}

	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeAgentOffline); got != 0 {
		t.Fatalf("expected 0 agent_offline events for k8s, got %d", got)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeNodeOffline); got != 2 {
		t.Fatalf("expected 2 node_offline events (one per unhealthy worker pod), got %d", got)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeWorkerInsufficient); got != 1 {
		t.Fatalf("expected 1 worker_insufficient event, got %d", got)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeMasterUnavailable); got != 0 {
		t.Fatalf("expected 0 master_unavailable events while master is ready, got %d", got)
	}

	recoveredWorker0 := makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.0.11", true, corev1.PodRunning, "")
	if _, err := clientset.CoreV1().Pods("st-ns").Update(ctx, recoveredWorker0, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update worker-0: %v", err)
	}
	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("eval after worker-0 recovery: %v", err)
	}

	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeNodeRecovered); got != 1 {
		t.Fatalf("expected 1 node_recovered event for worker-0, got %d", got)
	}

	instances, err := service.ListAlertInstances(ctx, &AlertInstanceFilter{
		ClusterID: "1",
		Unbounded: true,
	})
	if err != nil {
		t.Fatalf("ListAlertInstances: %v", err)
	}
	podStatus := map[string]AlertLifecycleStatus{}
	for _, inst := range instances.Alerts {
		if inst.RuleKey == AlertRuleKeyNodeOffline && inst.SourceRef != nil {
			podStatus[inst.SourceRef.ProcessName] = inst.LifecycleStatus
			if !strings.Contains(inst.Summary, inst.SourceRef.ProcessName) {
				t.Fatalf("expected summary to include pod name %q, got %q", inst.SourceRef.ProcessName, inst.Summary)
			}
		}
	}
	if podStatus["e2esess-worker-0"] != AlertLifecycleStatusResolved {
		t.Fatalf("expected worker-0 alert resolved, got %+v", podStatus)
	}
	if podStatus["e2esess-worker-1"] != AlertLifecycleStatusFiring {
		t.Fatalf("expected worker-1 alert still firing, got %+v", podStatus)
	}

	downMaster := makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.0.10", false, corev1.PodFailed, "")
	if _, err := clientset.CoreV1().Pods("st-ns").Update(ctx, downMaster, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update master-0: %v", err)
	}
	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("eval master down 1: %v", err)
	}
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: clusterRuleKeyMasterUnavailable, ClusterID: c.ID,
	}, time.Hour)
	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("eval master down 2: %v", err)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeMasterUnavailable); got != 1 {
		t.Fatalf("expected 1 master_unavailable event, got %d", got)
	}

	upMaster := makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.0.10", true, corev1.PodRunning, "")
	if _, err := clientset.CoreV1().Pods("st-ns").Update(ctx, upMaster, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("restore master-0: %v", err)
	}
	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("eval master restored: %v", err)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeMasterRecovered); got != 1 {
		t.Fatalf("expected 1 master_recovered event, got %d", got)
	}
}

func TestEvaluateAvailabilityAlerts_k8sMissingMasterPodStillFiresMasterUnavailable(t *testing.T) {
	service, database, ctx := setupIntegrationStatusService(t, nil)

	clientset := fake.NewSimpleClientset(
		makeK8sSTS("st-ns", "e2esess-master", 1),
		makeK8sSTS("st-ns", "e2esess-worker", 1),
		makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.0.11", true, corev1.PodRunning, ""),
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeExternal, "http://127.0.0.1:31398", false)

	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("eval 1: %v", err)
	}
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: clusterRuleKeyMasterUnavailable, ClusterID: c.ID,
	}, time.Hour)
	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("eval 2: %v", err)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeMasterUnavailable); got != 1 {
		t.Fatalf("expected master_unavailable when desired master replicas=1 but 0 pods exist, got %d", got)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeWorkerInsufficient); got != 0 {
		t.Fatalf("expected 0 worker_insufficient when live worker replicas=1 and 1 worker healthy, got %d", got)
	}
}

func TestEvaluateAvailabilityAlerts_k8sHybridAndTSDBSignals(t *testing.T) {
	service, database, ctx := setupIntegrationStatusService(t, nil)

	clientset := fake.NewSimpleClientset(
		makeK8sSTS("st-ns", "e2esess-master-hybrid", 2),
		makeK8sPod("st-ns", "e2esess", "e2esess-master-hybrid-0", "hybrid", "10.244.2.10", true, corev1.PodRunning, ""),
		makeK8sPod("st-ns", "e2esess", "e2esess-master-hybrid-1", "hybrid", "10.244.2.11", false, corev1.PodRunning, "CrashLoopBackOff"),
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", true)

	signals := &availabilityMetricSignals{
		endpointDown: map[string]struct{}{
			availabilitySignalKey(c.ID, "e2esess-master-hybrid-0"): {},
		},
		endpointUp:       map[string]struct{}{},
		nodeStateDown:    map[string]struct{}{},
		nodeStatePresent: map[string]struct{}{},
		jvmMetricsSeen:   map[string]struct{}{},
	}
	evaluated := map[uint]struct{}{}
	seen := map[availabilityPendingKey]struct{}{}
	now := timeNowUTC()
	if err := service.evaluateK8sClusterAvailability(ctx, c, signals, evaluated, seen, now); err != nil {
		t.Fatalf("evaluateK8sClusterAvailability 1: %v", err)
	}
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: AlertRuleKeyNodeOffline, ClusterID: c.ID, NodeID: 0, HostID: 15, ProcessName: "e2esess-master-hybrid-0",
	}, time.Hour)
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: clusterRuleKeyMasterUnavailable, ClusterID: c.ID,
	}, time.Hour)
	ageAvailabilityPending(service, availabilityPendingKey{
		RuleKey: clusterRuleKeyWorkerInsufficient, ClusterID: c.ID,
	}, time.Hour)

	if err := service.evaluateK8sClusterAvailability(ctx, c, signals, evaluated, seen, now); err != nil {
		t.Fatalf("evaluateK8sClusterAvailability 2: %v", err)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeNodeOffline); got != 1 {
		t.Fatalf("expected node_offline for hybrid-0 on metrics_endpoint_down, got %d", got)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeMasterUnavailable); got != 1 {
		t.Fatalf("expected master_unavailable when both hybrid pods unhealthy, got %d", got)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeWorkerInsufficient); got != 1 {
		t.Fatalf("expected worker_insufficient for hybrid cluster, got %d", got)
	}
}

func TestReconcileStaleK8sAppSyncAlertEpisodes(t *testing.T) {
	service, database, ctx := setupIntegrationStatusService(t, nil)
	hostID := uint(15)

	appTpl := &clusterapp.Cluster{
		Name:           "st-app",
		ClusterCode:    "stapp",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &hostID,
		CreatedBy:      1,
	}
	appInst := &clusterapp.Cluster{
		Name:           "st-app-run-1",
		ClusterCode:    "stapp1",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppInstance),
		AutoRegistered: true,
		K8sHostID:      &hostID,
		CreatedBy:      1,
	}
	sess := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)
	for _, c := range []*clusterapp.Cluster{appTpl, appInst} {
		if err := database.WithContext(ctx).Create(c).Error; err != nil {
			t.Fatalf("create cluster %s: %v", c.Name, err)
		}
	}

	now := time.Now().UTC()
	epTpl := &SyncAlertEpisode{
		Scope:           SyncAlertEpisodeScopeCluster,
		ClusterID:       appTpl.ID,
		RuleKey:         syncalert.RuleStatusUnavailable,
		Status:          SyncAlertEpisodeFiring,
		Severity:        AlertSeverityWarning,
		ClusterName:     appTpl.Name,
		OccurrenceCount: 72,
		FirstFiredAt:    now.Add(-2 * time.Hour),
		LastOccurredAt:  now.Add(-1 * time.Minute),
		LastMessage:     "sync: no usable engine endpoint",
	}
	epInst := &SyncAlertEpisode{
		Scope:           SyncAlertEpisodeScopeCluster,
		ClusterID:       appInst.ID,
		RuleKey:         syncalert.RuleStatusUnavailable,
		Status:          SyncAlertEpisodeFiring,
		Severity:        AlertSeverityWarning,
		ClusterName:     appInst.Name,
		OccurrenceCount: 3,
		FirstFiredAt:    now.Add(-30 * time.Minute),
		LastOccurredAt:  now.Add(-1 * time.Minute),
		LastMessage:     "sync: no usable engine endpoint",
	}
	epSess := &SyncAlertEpisode{
		Scope:           SyncAlertEpisodeScopeCluster,
		ClusterID:       sess.ID,
		RuleKey:         syncalert.RuleStatusUnavailable,
		Status:          SyncAlertEpisodeFiring,
		Severity:        AlertSeverityWarning,
		ClusterName:     sess.Name,
		OccurrenceCount: 2,
		FirstFiredAt:    now.Add(-20 * time.Minute),
		LastOccurredAt:  now.Add(-1 * time.Minute),
		LastMessage:     "connection refused",
	}
	for _, ep := range []*SyncAlertEpisode{epTpl, epInst, epSess} {
		if err := service.repo.CreateSyncAlertEpisode(ctx, ep); err != nil {
			t.Fatalf("create episode: %v", err)
		}
	}

	hubCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	hub := service.NewSyncAlertHub()
	hub.Start(hubCtx)

	gotTpl, err := service.repo.GetSyncAlertEpisodeByID(ctx, epTpl.ID)
	if err != nil {
		t.Fatalf("reload epTpl: %v", err)
	}
	if gotTpl.Status != SyncAlertEpisodeResolved || gotTpl.ResolveReason != syncAlertResolveClosed || gotTpl.ResolvedAt == nil {
		t.Fatalf("expected app template episode auto-resolved, got %+v", gotTpl)
	}
	gotInst, err := service.repo.GetSyncAlertEpisodeByID(ctx, epInst.ID)
	if err != nil {
		t.Fatalf("reload epInst: %v", err)
	}
	if gotInst.Status != SyncAlertEpisodeResolved || gotInst.ResolveReason != syncAlertResolveClosed {
		t.Fatalf("expected app instance episode auto-resolved, got %+v", gotInst)
	}
	gotSess, err := service.repo.GetSyncAlertEpisodeByID(ctx, epSess.ID)
	if err != nil {
		t.Fatalf("reload epSess: %v", err)
	}
	if gotSess.Status != SyncAlertEpisodeFiring {
		t.Fatalf("expected k8s session episode to stay firing, got %+v", gotSess)
	}

	if err := hub.handle(ctx, syncalert.Signal{
		Kind:       syncalert.KindObserve,
		RuleKey:    syncalert.RuleStatusUnavailable,
		ClusterID:  appTpl.ID,
		Message:    "sync: no usable engine endpoint",
		OccurredAt: now,
		Since:      now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("hub handle observe for app template: %v", err)
	}
	firingTpl, err := service.repo.FindFiringSyncAlertEpisode(ctx, SyncAlertEpisodeScopeCluster, appTpl.ID, 0, syncalert.RuleStatusUnavailable)
	if err != nil {
		t.Fatalf("find firing for app template: %v", err)
	}
	if firingTpl != nil {
		t.Fatalf("expected no firing episode recreated for app template, got %+v", firingTpl)
	}

	if err := database.WithContext(ctx).Delete(epSess).Error; err != nil {
		t.Fatalf("delete session episode: %v", err)
	}
	overview, err := service.GetOverview(ctx)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	if overview.Stats.TotalClusters != 1 || overview.Stats.DegradedClusters != 0 {
		t.Fatalf("expected TotalClusters=1 and DegradedClusters=0 after app template convergence, got %+v", overview.Stats)
	}
	health, err := service.GetPlatformHealth(ctx)
	if err != nil {
		t.Fatalf("GetPlatformHealth: %v", err)
	}
	if health.TotalClusters != 1 || health.DegradedClusters != 0 || health.ActiveAlerts != 0 {
		t.Fatalf("expected TotalClusters=1 with no degraded clusters or active alerts, got %+v", health)
	}
}

func TestOverviewPlatformHealthAndScrape_excludeK8sAppTemplatesAndInstances(t *testing.T) {
	now := time.Now().UTC()
	hosts := map[uint]*clusterapp.HostInfo{
		1: {
			ID:            1,
			Name:          "bm-1",
			IPAddress:     "10.0.0.1",
			AgentID:       "agent-1",
			AgentStatus:   "installed",
			LastHeartbeat: &now,
		},
	}
	service, database, ctx := setupIntegrationStatusService(t, hosts)
	clientset := fake.NewSimpleClientset(
		makeK8sSTS("st-ns", "e2esess-master", 1),
		makeK8sSTS("st-ns", "e2esess-worker", 1),
		makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.0.10", true, corev1.PodRunning, ""),
		makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.0.11", true, corev1.PodRunning, ""),
	)
	k8sMgr := newFakeK8sManagerForMonitoring(clientset)
	service.SetK8sClientManager(k8sMgr)

	bmCluster := &clusterapp.Cluster{
		Name:           "bm-runtime",
		DeploymentMode: clusterapp.DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InstallDir:     "/opt/seatunnel",
		InfraType:      string(infra.TypeBareMetal),
		CreatedBy:      1,
	}
	if err := database.WithContext(ctx).Create(bmCluster).Error; err != nil {
		t.Fatalf("create bmCluster: %v", err)
	}
	if err := database.WithContext(ctx).Create(&clusterapp.ClusterNode{
		ClusterID:     bmCluster.ID,
		HostID:        1,
		Role:          clusterapp.NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		Status:        clusterapp.NodeStatusRunning,
		ProcessPID:    1001,
	}).Error; err != nil {
		t.Fatalf("create bm node: %v", err)
	}

	sessCluster := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)

	hostID := uint(15)
	appTpl1 := &clusterapp.Cluster{
		Name:           "app-tpl-1",
		ClusterCode:    "apptpl1",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &hostID,
		CreatedBy:      1,
	}
	appTpl2 := &clusterapp.Cluster{
		Name:           "app-tpl-2",
		ClusterCode:    "apptpl2",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &hostID,
		CreatedBy:      1,
	}
	appInst := &clusterapp.Cluster{
		Name:           "app-inst-1",
		ClusterCode:    "appinst1",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusError,
		InfraType:      string(infra.TypeK8sAppInstance),
		AutoRegistered: true,
		K8sHostID:      &hostID,
		CreatedBy:      1,
	}
	for _, c := range []*clusterapp.Cluster{appTpl1, appTpl2, appInst} {
		if err := database.WithContext(ctx).Create(c).Error; err != nil {
			t.Fatalf("create %s: %v", c.Name, err)
		}
	}

	if err := database.WithContext(ctx).Create(&RemoteAlertRecord{
		Fingerprint:    "fp-sess-warn",
		Status:         "firing",
		AlertName:      "MemoryUsageHigh",
		Severity:       "warning",
		ClusterID:      "2",
		ClusterName:    sessCluster.Name,
		StartsAt:       now.Add(-5 * time.Minute).Unix(),
		LastReceivedAt: now,
	}).Error; err != nil {
		t.Fatalf("create warning alert: %v", err)
	}

	overview, err := service.GetOverview(ctx)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	if overview.Stats.TotalClusters != 2 || len(overview.Clusters) != 2 {
		t.Fatalf("expected only 2 runtime clusters in monitoring overview, got stats=%+v clusters=%+v", overview.Stats, overview.Clusters)
	}
	if overview.Stats.HealthyClusters != 1 || overview.Stats.DegradedClusters != 1 || overview.Stats.UnhealthyClusters != 0 {
		t.Fatalf("unexpected overview health breakdown: %+v", overview.Stats)
	}
	for _, item := range overview.Clusters {
		if item.ClusterID == appTpl1.ID || item.ClusterID == appTpl2.ID || item.ClusterID == appInst.ID {
			t.Fatalf("app template or instance leaked into overview: %+v", item)
		}
	}

	platformHealth, err := service.GetPlatformHealth(ctx)
	if err != nil {
		t.Fatalf("GetPlatformHealth: %v", err)
	}
	if platformHealth.TotalClusters != 2 || platformHealth.HealthyClusters != 1 || platformHealth.DegradedClusters != 1 || platformHealth.UnhealthyClusters != 0 || platformHealth.HealthStatus != "degraded" {
		t.Fatalf("unexpected platform health: %+v", platformHealth)
	}

	clustersHealth, err := service.GetClustersHealth(ctx)
	if err != nil {
		t.Fatalf("GetClustersHealth: %v", err)
	}
	if clustersHealth.Total != 2 || len(clustersHealth.Clusters) != 2 {
		t.Fatalf("expected 2 runtime clusters in clusters health, got %+v", clustersHealth)
	}

	for _, excludedID := range []uint{appTpl1.ID, appInst.ID} {
		scopedHealth, err := service.GetClustersHealthFor(ctx, excludedID)
		if err != nil {
			t.Fatalf("GetClustersHealthFor(%d): %v", excludedID, err)
		}
		if scopedHealth.Total != 0 || len(scopedHealth.Clusters) != 0 {
			t.Fatalf("expected empty clusters health for non-runtime cluster %d, got %+v", excludedID, scopedHealth)
		}
	}

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets: %v", err)
	}
	for _, target := range targets {
		if target.ClusterID == appTpl1.ID || target.ClusterID == appTpl2.ID || target.ClusterID == appInst.ID {
			t.Fatalf("app cluster leaked into scrape targets: %+v", target)
		}
	}
	if len(targets) != 3 {
		t.Fatalf("expected 1 bare-metal + 2 k8s session targets, got %d: %+v", len(targets), targets)
	}

	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("EvaluateAvailabilityAlerts: %v", err)
	}
	for _, excludedID := range []uint{appTpl1.ID, appTpl2.ID, appInst.ID} {
		if got := countAvailabilityEvents(t, database, excludedID, monitor.EventTypeNodeOffline); got != 0 {
			t.Fatalf("expected 0 availability events for cluster %d, got %d", excludedID, got)
		}
	}
}

func TestCollectK8sMetricsTargets_followsCustomMasterHTTPPort(t *testing.T) {
	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset(
		makeK8sPod("st-ns", "stprod", "stprod-master-0", "master", "10.244.2.10", true, corev1.PodRunning, ""),
		makeK8sPod("st-ns", "stprod", "stprod-worker-0", "worker", "10.244.2.11", true, corev1.PodRunning, ""),
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))

	hostID := uint(22)
	item := &clusterapp.Cluster{
		Name:           "st-prod",
		ClusterCode:    "stprod",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              hostID,
				"namespace":            "st-ns",
				"management_source":    string(k8s.ManagementSourceSTXDeployed),
				"access_mode":          string(k8s.AccessModeInCluster),
				"master_workload_kind": "StatefulSet",
				"master_workload_name": "stprod-master",
				"master_replicas":      1,
				"worker_workload_kind": "StatefulSet",
				"worker_workload_name": "stprod-worker",
				"worker_replicas":      1,
				"master_service_name":  "stprod-master",
				"master_http_port":     18080,
				"hazelcast_port":       15801,
				"metrics_port":         8080,
				"metrics_path":         "/metrics",
			},
		},
		CreatedBy: 1,
	}
	if err := service.repo.db.WithContext(ctx).Create(item).Error; err != nil {
		t.Fatalf("create k8s cluster: %v", err)
	}

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected 2 pod targets, got %d: %+v", len(targets), targets)
	}
	want := map[string]string{
		"stprod-master-0": "http://10.244.2.10:18080/metrics",
		"stprod-worker-0": "http://10.244.2.11:18080/metrics",
	}
	for _, target := range targets {
		if want[target.Target] != target.ProbeURL {
			t.Fatalf("target %s probe URL = %q, want %q", target.Target, target.ProbeURL, want[target.Target])
		}
	}
}

func TestEvaluateK8sClusterAvailability_skipsDeployingClusters(t *testing.T) {
	service, database, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset(
		makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "", false, corev1.PodPending, "ContainerCreating"),
		makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "", false, corev1.PodPending, "ContainerCreating"),
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))

	item := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)
	if err := database.WithContext(ctx).Model(item).Update("status", clusterapp.ClusterStatusDeploying).Error; err != nil {
		t.Fatalf("set deploying status: %v", err)
	}

	if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
		t.Fatalf("EvaluateAvailabilityAlerts: %v", err)
	}
	if got := countAvailabilityEvents(t, database, item.ID, monitor.EventTypeNodeOffline); got != 0 {
		t.Fatalf("deploying cluster must not fire node_offline alerts, got %d", got)
	}
}

func TestCollectK8sMetricsTargets_supportsPerRole5801And5802ForAdoptedCluster(t *testing.T) {
	service, _, ctx := setupIntegrationStatusService(t, nil)
	clientset := fake.NewSimpleClientset(
		makeK8sPod("st-ns", "legacy", "legacy-master-0", "master", "10.244.3.10", true, corev1.PodRunning, ""),
		makeK8sPod("st-ns", "legacy", "legacy-worker-0", "worker", "10.244.3.11", true, corev1.PodRunning, ""),
		makeK8sPod("st-ns", "legacy", "legacy-worker-1", "worker", "10.244.3.12", true, corev1.PodRunning, ""),
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))

	hostID := uint(23)
	item := &clusterapp.Cluster{
		Name:           "legacy-adopted",
		ClusterCode:    "legacy",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "2.3.13",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              hostID,
				"namespace":            "st-ns",
				"management_source":    string(k8s.ManagementSourceAdopted),
				"access_mode":          string(k8s.AccessModeInCluster),
				"master_workload_kind": "StatefulSet",
				"master_workload_name": "legacy-master",
				"master_replicas":      1,
				"worker_workload_kind": "StatefulSet",
				"worker_workload_name": "legacy-worker",
				"worker_replicas":      2,
				"master_service_name":  "legacy-master",
				"master_http_port":     8080,
				"hazelcast_port":       5801,
				"metrics_port":         5801,
				"worker_metrics_port":  5802,
				"metrics_path":         "/hazelcast/rest/instance/metrics",
			},
		},
		CreatedBy: 1,
	}
	if err := service.repo.db.WithContext(ctx).Create(item).Error; err != nil {
		t.Fatalf("create adopted cluster: %v", err)
	}

	targets, err := service.collectManagedMetricsTargets(ctx)
	if err != nil {
		t.Fatalf("collectManagedMetricsTargets: %v", err)
	}
	if len(targets) != 3 {
		t.Fatalf("expected 3 pod targets, got %d: %+v", len(targets), targets)
	}
	want := map[string]string{
		"legacy-master-0": "http://10.244.3.10:5801/hazelcast/rest/instance/metrics",
		"legacy-worker-0": "http://10.244.3.11:5802/hazelcast/rest/instance/metrics",
		"legacy-worker-1": "http://10.244.3.12:5802/hazelcast/rest/instance/metrics",
	}
	for _, target := range targets {
		if want[target.Target] != target.ProbeURL {
			t.Fatalf("target %s probe URL = %q, want %q", target.Target, target.ProbeURL, want[target.Target])
		}
	}
}

func TestEvaluateAvailabilityAlerts_k8sAPIServerFailureFiresAndRecoversAgentOffline(t *testing.T) {
	service, database, ctx := setupIntegrationStatusService(t, nil)

	k8sHost := &hostapp.Host{
		ID:        15,
		Name:      "k8s-prod",
		HostType:  hostapp.HostTypeKubernetes,
		Status:    hostapp.HostStatusConnected,
		K8sAPIURL: "https://127.0.0.1:6443",
	}
	if err := database.WithContext(ctx).Create(k8sHost).Error; err != nil {
		t.Fatalf("create k8s host: %v", err)
	}

	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("apiserver unavailable")
	})
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)

	if err := service.evaluateK8sClusterAvailability(ctx, c, &availabilityMetricSignals{}, map[uint]struct{}{}, map[availabilityPendingKey]struct{}{}, timeNowUTC()); err == nil {
		t.Fatal("expected apiserver list failure")
	}
	ageAvailabilityPending(service, availabilityPendingKey{RuleKey: clusterRuleKeyAgentOffline, ClusterID: c.ID, HostID: 15}, time.Hour)
	if err := service.evaluateK8sClusterAvailability(ctx, c, &availabilityMetricSignals{}, map[uint]struct{}{}, map[availabilityPendingKey]struct{}{}, timeNowUTC()); err == nil {
		t.Fatal("expected apiserver list failure on second evaluation")
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeAgentOffline); got != 1 {
		t.Fatalf("expected 1 agent_offline event for apiserver failure, got %d", got)
	}

	clientset = fake.NewSimpleClientset(
		makeK8sSTS("st-ns", "e2esess-master", 1),
		makeK8sSTS("st-ns", "e2esess-worker", 1),
		makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.0.10", true, corev1.PodRunning, ""),
		makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.0.11", true, corev1.PodRunning, ""),
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	if err := service.evaluateK8sClusterAvailability(ctx, c, &availabilityMetricSignals{}, map[uint]struct{}{}, map[availabilityPendingKey]struct{}{}, timeNowUTC()); err != nil {
		t.Fatalf("recovery eval: %v", err)
	}
	if got := countAvailabilityEvents(t, database, c.ID, monitor.EventTypeAgentRecovered); got != 1 {
		t.Fatalf("expected 1 agent_recovered event after apiserver recovery, got %d", got)
	}
}

func TestEvaluateK8sClusterAvailability_recoversDisappearedPodZombieAlert(t *testing.T) {
	service, database, ctx := setupIntegrationStatusService(t, nil)

	k8sHost := &hostapp.Host{
		ID:        15,
		Name:      "k8s-prod",
		HostType:  hostapp.HostTypeKubernetes,
		Status:    hostapp.HostStatusConnected,
		K8sAPIURL: "https://127.0.0.1:6443",
	}
	if err := database.WithContext(ctx).Create(k8sHost).Error; err != nil {
		t.Fatalf("create k8s host: %v", err)
	}

	clientset := fake.NewSimpleClientset(
		makeK8sSTS("st-ns", "e2esess-master", 1),
		makeK8sSTS("st-ns", "e2esess-worker", 1),
		makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.0.10", true, corev1.PodRunning, ""),
		makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.0.11", true, corev1.PodRunning, ""),
	)
	service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
	c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)

	firing := &monitor.ProcessEvent{
		ClusterID:   c.ID,
		HostID:      15,
		EventType:   monitor.EventTypeNodeOffline,
		ProcessName: "e2esess-worker-old",
		Details:     `{"reason":"pod_not_ready"}`,
	}
	if err := database.WithContext(ctx).Create(firing).Error; err != nil {
		t.Fatalf("seed firing zombie event: %v", err)
	}

	if err := service.evaluateK8sClusterAvailability(ctx, c, &availabilityMetricSignals{}, map[uint]struct{}{}, map[availabilityPendingKey]struct{}{}, timeNowUTC()); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	var recovered monitor.ProcessEvent
	err := database.WithContext(ctx).
		Where("cluster_id = ? AND event_type = ? AND process_name = ?", c.ID, monitor.EventTypeNodeRecovered, "e2esess-worker-old").
		Take(&recovered).Error
	if err != nil {
		t.Fatalf("expected node_recovered for disappeared pod: %v", err)
	}
	if !strings.Contains(recovered.Details, "firing_event_id") {
		t.Fatalf("recovery details must link firing event: %s", recovered.Details)
	}
}
