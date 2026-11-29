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

package k8s

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestTransport_ReusesSingletonDirectTransport(t *testing.T) {
	t1 := NewTransport(nil, 1, "ns1", AccessModeInCluster, "")
	t2 := NewTransport(nil, 2, "ns2", AccessModeExternal, "http://10.0.0.1:30080")

	rt1, err := t1.RoundTripper(context.Background())
	if err != nil {
		t.Fatalf("t1 RoundTripper error: %v", err)
	}
	rt2, err := t2.RoundTripper(context.Background())
	if err != nil {
		t.Fatalf("t2 RoundTripper error: %v", err)
	}
	ht1, ok := rt1.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", rt1)
	}
	ht2, ok := rt2.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", rt2)
	}
	if ht1 != ht2 {
		t.Fatalf("expected singleton *http.Transport reuse, got distinct pointers %p vs %p", ht1, ht2)
	}
	if ht1.IdleConnTimeout != 90*time.Second || ht1.MaxIdleConnsPerHost != 16 {
		t.Fatalf("unexpected transport pool settings: idle=%v maxIdlePerHost=%d", ht1.IdleConnTimeout, ht1.MaxIdleConnsPerHost)
	}
}

func TestSessionPods_AvoidsNamespaceWideScanForSTXDeployedStatefulSet(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "demo-master-0",
				Namespace: "ns1",
				Labels:    map[string]string{LabelClusterCodeKey: "demo", LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "demo-master"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "demo-worker-0",
				Namespace: "ns1",
				Labels:    map[string]string{LabelClusterCodeKey: "demo", LabelComponentKey: "worker"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "demo-worker"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
	)

	var podLists int32
	var rsLists int32
	cs.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		atomic.AddInt32(&podLists, 1)
		if la, ok := action.(k8stesting.ListAction); ok {
			if la.GetListRestrictions().Labels.String() == "" {
				t.Errorf("stx_deployed SessionPods must not perform unfiltered namespace-wide pod list")
			}
		}
		return false, nil, nil
	})
	cs.PrependReactor("list", "replicasets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		atomic.AddInt32(&rsLists, 1)
		return false, nil, nil
	})

	sm := NewSessionManager(newTestManager(cs))
	cfg := testSessionConfig()
	cfg.Namespace = "ns1"
	cfg.ManagementSource = ManagementSourceSTXDeployed
	cfg.MasterWorkloadKind = "StatefulSet"
	cfg.MasterWorkloadName = "demo-master"
	cfg.WorkerWorkloadKind = "StatefulSet"
	cfg.WorkerWorkloadName = "demo-worker"

	pods, err := sm.SessionPods(ctx, cfg, "demo")
	if err != nil {
		t.Fatalf("SessionPods failed: %v", err)
	}
	if len(pods) != 2 {
		t.Fatalf("expected 2 pods, got %d", len(pods))
	}
	if got := atomic.LoadInt32(&podLists); got != 1 {
		t.Fatalf("expected exactly 1 label-filtered pod list, got %d", got)
	}
	if got := atomic.LoadInt32(&rsLists); got != 0 {
		t.Fatalf("expected 0 replicaset lists for StatefulSet cluster, got %d", got)
	}
}

func TestGetApplicationEvents_UsesFieldSelectorAndFallbackLimit(t *testing.T) {
	ctx := context.Background()
	t.Run("uses involvedObject.name FieldSelector for small object set", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "app-fs-master",
					Namespace: "ns1",
					Labels:    map[string]string{AppLabelApplicationID: "app-fs", AppLabelRole: AppRoleMaster},
				},
			},
			&corev1.Event{
				ObjectMeta:     metav1.ObjectMeta{Name: "ev-app", Namespace: "ns1", UID: "u-1"},
				InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "app-fs-master"},
				Type:           "Normal",
				Reason:         "Started",
				Message:        "Started container",
			},
			&corev1.Event{
				ObjectMeta:     metav1.ObjectMeta{Name: "ev-other", Namespace: "ns1", UID: "u-2"},
				InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "unrelated-pod"},
				Type:           "Warning",
				Reason:         "BackOff",
				Message:        "Other pod",
			},
		)
		var fieldSelectors []string
		cs.PrependReactor("list", "events", func(action k8stesting.Action) (bool, runtime.Object, error) {
			if la, ok := action.(k8stesting.ListAction); ok {
				fieldSelectors = append(fieldSelectors, la.GetListRestrictions().Fields.String())
			}
			return false, nil, nil
		})
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		events, err := mgr.GetApplicationEvents(ctx, 1, "ns1", "app-fs")
		if err != nil {
			t.Fatalf("GetApplicationEvents failed: %v", err)
		}
		if len(events) != 1 || events[0].Reason != "Started" {
			t.Fatalf("unexpected events: %+v", events)
		}
		if len(fieldSelectors) != 2 {
			t.Fatalf("expected 2 targeted field-selector event queries, got %v", fieldSelectors)
		}
		joined := strings.Join(fieldSelectors, ",")
		if !strings.Contains(joined, "involvedObject.name=app-fs") || !strings.Contains(joined, "involvedObject.name=app-fs-master") {
			t.Fatalf("expected involvedObject.name selectors, got %v", fieldSelectors)
		}
	})

	t.Run("falls back to bounded list when pods exceed threshold", func(t *testing.T) {
		objs := make([]runtime.Object, 0, 25)
		for i := 0; i < 22; i++ {
			objs = append(objs, &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      fmt.Sprintf("app-big-worker-%d", i),
					Namespace: "ns1",
					Labels:    map[string]string{AppLabelApplicationID: "app-big", AppLabelRole: AppRoleWorker},
				},
			})
		}
		objs = append(objs, &corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-big", Namespace: "ns1", UID: "u-big"},
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "app-big-worker-0"},
			Reason:         "Scheduled",
		})
		cs := fake.NewSimpleClientset(objs...)
		var eventLists int32
		cs.PrependReactor("list", "events", func(action k8stesting.Action) (bool, runtime.Object, error) {
			atomic.AddInt32(&eventLists, 1)
			return false, nil, nil
		})
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		events, err := mgr.GetApplicationEvents(ctx, 1, "ns1", "app-big")
		if err != nil {
			t.Fatalf("GetApplicationEvents fallback failed: %v", err)
		}
		if len(events) != 1 || atomic.LoadInt32(&eventLists) != 1 {
			t.Fatalf("expected 1 bounded fallback list and 1 event, got lists=%d events=%+v", eventLists, events)
		}
	})
}

func TestGetApplicationLogs_StreamsWithLimit(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-log-master",
			Namespace: "ns1",
			Labels:    map[string]string{AppLabelApplicationID: "app-log", AppLabelRole: AppRoleMaster},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	})
	mgr := NewApplicationManager(newFakeAppClientManager(cs))
	res, err := mgr.GetApplicationLogs(ctx, 1, "ns1", "app-log", AppRoleMaster, "", 100)
	if err != nil {
		t.Fatalf("GetApplicationLogs failed: %v", err)
	}
	if res.PodName != "app-log-master" || res.Logs == "" {
		t.Fatalf("expected streamed fake logs from app-log-master, got %+v", res)
	}
}

func TestRetryOnConflict_HealsTransient409AcrossUpserts(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	mgr := newTestManager(cs)
	sm := NewSessionManager(mgr)
	pm := NewJavaProxyManager(mgr, fakeJarLoader)
	am := NewApplicationManager(mgr)

	cfg := testSessionConfig()
	if _, err := sm.Deploy(ctx, &DeployOptions{Config: cfg, ClusterCode: "e2e", ClusterID: 42}); err != nil {
		t.Fatalf("initial deploy failed: %v", err)
	}
	if _, err := pm.EnsureProxy(ctx, cfg, "e2e", 42, "v3"); err != nil {
		t.Fatalf("initial proxy ensure failed: %v", err)
	}
	if err := am.EnsureManagedAppConfigMap(ctx, 1, "e2e-ns", "app-cfg-e2e", "e2e", 42, map[string]string{"seatunnel.yaml": "v: 1"}); err != nil {
		t.Fatalf("initial app configmap failed: %v", err)
	}

	failOnce := func(resource string) *int32 {
		var attempts int32
		cs.PrependReactor("update", resource, func(k8stesting.Action) (bool, runtime.Object, error) {
			if atomic.AddInt32(&attempts, 1) == 1 {
				return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: resource}, "conflict", fmt.Errorf("optimistic lock"))
			}
			return false, nil, nil
		})
		return &attempts
	}

	stsAttempts := failOnce("statefulsets")
	svcAttempts := failOnce("services")
	cmAttempts := failOnce("configmaps")
	depAttempts := failOnce("deployments")

	cfg.MasterReplicas = 2
	if _, err := sm.Deploy(ctx, &DeployOptions{Config: cfg, ClusterCode: "e2e", ClusterID: 42}); err != nil {
		t.Fatalf("redeploy should heal 409 conflicts: %v", err)
	}
	if atomic.LoadInt32(stsAttempts) < 2 || atomic.LoadInt32(svcAttempts) < 2 || atomic.LoadInt32(cmAttempts) < 2 {
		t.Fatalf("expected conflict retries on sts=%d svc=%d cm=%d", *stsAttempts, *svcAttempts, *cmAttempts)
	}

	if err := sm.WriteConfigMapFile(ctx, cfg, "seatunnel.yaml", "updated: true", false); err != nil {
		t.Fatalf("WriteConfigMapFile should succeed after conflict: %v", err)
	}

	if _, err := pm.EnsureProxy(ctx, cfg, "e2e", 42, "v3"); err != nil {
		t.Fatalf("EnsureProxy should heal 409 conflict on deployment: %v", err)
	}
	if atomic.LoadInt32(depAttempts) < 2 {
		t.Fatalf("expected deployment retry count >= 2, got %d", *depAttempts)
	}

	appCMAttempts := failOnce("configmaps")
	if err := am.EnsureManagedAppConfigMap(ctx, 1, "e2e-ns", "app-cfg-e2e", "e2e", 42, map[string]string{"seatunnel.yaml": "v: 2"}); err != nil {
		t.Fatalf("EnsureManagedAppConfigMap should heal 409 conflict: %v", err)
	}
	if atomic.LoadInt32(appCMAttempts) < 2 {
		t.Fatalf("expected app configmap retry count >= 2, got %d", *appCMAttempts)
	}
}

func TestPrecheckRBAC_CachesFor30sAndClearsOnInvalidateOrExpiry(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	var ssarCalls int32
	cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		atomic.AddInt32(&ssarCalls, 1)
		review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview).DeepCopy()
		review.Status.Allowed = true
		return true, review, nil
	})

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	mgr := newTestManager(cs)
	mgr.nowFn = func() time.Time { return now }

	first, err := mgr.PrecheckRBAC(ctx, 1, "seatunnel")
	if err != nil {
		t.Fatalf("first PrecheckRBAC failed: %v", err)
	}
	firstCount := atomic.LoadInt32(&ssarCalls)
	if firstCount == 0 || len(first) == 0 {
		t.Fatalf("expected SSAR calls on first precheck, got calls=%d items=%d", firstCount, len(first))
	}

	first[0].Allowed = false
	second, err := mgr.PrecheckRBAC(ctx, 1, "seatunnel")
	if err != nil {
		t.Fatalf("second PrecheckRBAC failed: %v", err)
	}
	if atomic.LoadInt32(&ssarCalls) != firstCount {
		t.Fatalf("expected cache hit with 0 extra SSAR calls, got %d vs %d", atomic.LoadInt32(&ssarCalls), firstCount)
	}
	if !second[0].Allowed {
		t.Fatalf("mutating caller slice must not corrupt cached RBAC result")
	}

	caps, err := mgr.InspectNamespaceRBACCapabilities(ctx, 1, "seatunnel")
	if err != nil || len(caps) != 1 || caps[0] != "manage_secrets" {
		t.Fatalf("expected cached capability hit manage_secrets, got caps=%v err=%v", caps, err)
	}
	if atomic.LoadInt32(&ssarCalls) != firstCount {
		t.Fatalf("InspectNamespaceRBACCapabilities should reuse valid RBAC cache, got %d vs %d", atomic.LoadInt32(&ssarCalls), firstCount)
	}

	mgr.Invalidate(1)
	if _, err := mgr.PrecheckRBAC(ctx, 1, "seatunnel"); err != nil {
		t.Fatalf("PrecheckRBAC after Invalidate failed: %v", err)
	}
	afterInvalidate := atomic.LoadInt32(&ssarCalls)
	if afterInvalidate <= firstCount {
		t.Fatalf("Invalidate must clear RBAC cache, calls=%d first=%d", afterInvalidate, firstCount)
	}

	now = now.Add(31 * time.Second)
	if _, err := mgr.PrecheckRBAC(ctx, 1, "seatunnel"); err != nil {
		t.Fatalf("PrecheckRBAC after TTL expiry failed: %v", err)
	}
	if atomic.LoadInt32(&ssarCalls) <= afterInvalidate {
		t.Fatalf("TTL expiry must re-run SSAR, calls=%d prev=%d", atomic.LoadInt32(&ssarCalls), afterInvalidate)
	}
}

func TestAutomountServiceAccountTokenDisabledForSessionAndCompanionProxy(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	mgr := newTestManager(cs)
	sm := NewSessionManager(mgr)
	pm := NewJavaProxyManager(mgr, fakeJarLoader)

	cfg := testSessionConfig()
	cfg.ServiceAccount = ""
	if _, err := sm.Deploy(ctx, &DeployOptions{Config: cfg, ClusterCode: "sec", ClusterID: 7, CreateRBAC: false}); err != nil {
		t.Fatalf("Deploy failed: %v", err)
	}
	for _, stsName := range []string{"sec-master", "sec-worker"} {
		sts, err := cs.AppsV1().StatefulSets("e2e-ns").Get(ctx, stsName, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get %s: %v", stsName, err)
		}
		if sts.Spec.Template.Spec.AutomountServiceAccountToken == nil || *sts.Spec.Template.Spec.AutomountServiceAccountToken {
			t.Fatalf("%s must disable AutomountServiceAccountToken when no custom SA is specified", stsName)
		}
	}
	if roles, err := cs.RbacV1().Roles("e2e-ns").List(ctx, metav1.ListOptions{}); err != nil || len(roles.Items) != 0 {
		t.Fatalf("expected 0 Roles created for default session deploy, got %d err=%v", len(roles.Items), err)
	}

	cfg.MasterWorkloadName = "sec-master"
	cfg.WorkerWorkloadName = "sec-worker"
	if _, err := pm.EnsureProxy(ctx, cfg, "sec", 7, "v3"); err != nil {
		t.Fatalf("EnsureProxy session failed: %v", err)
	}
	dep, err := cs.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-sec", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get proxy deployment: %v", err)
	}
	if dep.Spec.Template.Spec.AutomountServiceAccountToken == nil || *dep.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Fatalf("session companion proxy must disable AutomountServiceAccountToken")
	}
}

func TestListNamespaceObjects_FiltersSystemAndSTXConfigMaps(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "my-seatunnel-cfg", Namespace: "app-ns"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "team-hadoop-conf", Namespace: "app-ns", Labels: map[string]string{"app.kubernetes.io/managed-by": "helm"}}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "kube-root-ca.crt", Namespace: "app-ns"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "istio-ca-root-cert", Namespace: "app-ns"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "stx-java-proxy-jar-demo", Namespace: "app-ns"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "stx-app-cfg-demo", Namespace: "app-ns"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "stx-app-runtime-demo", Namespace: "app-ns"}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "custom-managed-by-stx", Namespace: "app-ns", Labels: map[string]string{LabelManagedByKey: LabelManagedByValue}}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "legacy-job-runtime", Namespace: "app-ns", Labels: map[string]string{AppLabelApplicationID: "job-abc"}}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "session-cluster-cm", Namespace: "app-ns", Labels: map[string]string{LabelClusterCodeKey: "prod"}}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "template-labeled-cm", Namespace: "app-ns", Labels: map[string]string{AppLabelSTXTemplateID: "12"}}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "proxy-component-cm", Namespace: "app-ns", Labels: map[string]string{LabelComponentKey: "stx-java-proxy"}}},
	)
	mgr := newTestManager(cs)
	names, err := mgr.ListNamespaceObjects(ctx, 1, "app-ns", "configmaps")
	if err != nil {
		t.Fatalf("ListNamespaceObjects(configmaps) failed: %v", err)
	}
	sort.Strings(names)
	want := []string{"my-seatunnel-cfg", "team-hadoop-conf"}
	if !slices.Equal(names, want) {
		t.Fatalf("ListNamespaceObjects(configmaps) = %v, want %v", names, want)
	}
}
