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
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func makeFakeSAJWT(namespace, sa string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payloadBytes, _ := json.Marshal(map[string]string{
		"sub": "system:serviceaccount:" + namespace + ":" + sa,
	})
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	return header + "." + payload + ".sig"
}

func TestPodProxyBaseURLAndProxyPodHTTP(t *testing.T) {
	if _, err := PodProxyBaseURL("https://10.0.0.1:6443/", "app-ns", "app-master-0", 0); err == nil {
		t.Fatalf("expected error for port 0")
	}
	got, err := PodProxyBaseURL("https://10.0.0.1:6443/", "app-ns", "app-master-0", 8080)
	if err != nil {
		t.Fatalf("PodProxyBaseURL failed: %v", err)
	}
	want := "https://10.0.0.1:6443/api/v1/namespaces/app-ns/pods/http:app-master-0:8080/proxy"
	if got != want {
		t.Fatalf("PodProxyBaseURL got %q want %q", got, want)
	}

	var gotMethod, gotPath, gotBody string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.RequestURI()
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jobStatus":"RUNNING"}`))
	}))
	defer apiSrv.Close()

	cs := fake.NewSimpleClientset()
	mgr := NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*Credentials, error) {
			return &Credentials{AuthMode: AuthModeToken, APIURL: apiSrv.URL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return cs, nil
		},
	)
	mgr.SetTransportFactory(func(_ *rest.Config) (http.RoundTripper, error) {
		return apiSrv.Client().Transport, nil
	})

	ctx := context.Background()
	status, body, err := mgr.ProxyPodHTTP(ctx, 1, "app-ns", "app-master-0", 8080, "/job-info/123?format=json", http.MethodGet, nil)
	if err != nil || status != http.StatusOK || !strings.Contains(string(body), "RUNNING") {
		t.Fatalf("ProxyPodHTTP GET failed: status=%d body=%s err=%v", status, string(body), err)
	}
	if gotMethod != http.MethodGet || gotPath != "/api/v1/namespaces/app-ns/pods/http:app-master-0:8080/proxy/job-info/123?format=json" {
		t.Fatalf("unexpected proxied GET request: method=%s path=%s", gotMethod, gotPath)
	}

	status, _, err = mgr.ProxyPodHTTP(ctx, 1, "app-ns", "app-master-0", 8080, "/stop-job", http.MethodPost, strings.NewReader(`{"isStartWithSavePoint":true}`))
	if err != nil || status != http.StatusOK {
		t.Fatalf("ProxyPodHTTP POST failed: status=%d err=%v", status, err)
	}
	if gotMethod != http.MethodPost || !strings.Contains(gotBody, "isStartWithSavePoint") {
		t.Fatalf("unexpected proxied POST request: method=%s body=%s", gotMethod, gotBody)
	}

	extTransport := NewTransport(mgr, 1, "app-ns", AccessModeExternal, "")
	extBase, extRT, err := extTransport.PodEndpoint(ctx, "app-master-0", "10.244.0.10", 8080)
	if err != nil || extRT == nil || !strings.HasSuffix(extBase, "/api/v1/namespaces/app-ns/pods/http:app-master-0:8080/proxy") {
		t.Fatalf("external PodEndpoint unexpected: base=%q rt=%v err=%v", extBase, extRT != nil, err)
	}

	inTransport := NewTransport(mgr, 1, "app-ns", AccessModeInCluster, "")
	inBase, inRT, err := inTransport.PodEndpoint(ctx, "app-master-0", "10.244.0.10", 8080)
	if err != nil || inRT == nil || inBase != "http://10.244.0.10:8080" {
		t.Fatalf("in_cluster PodEndpoint unexpected: base=%q rt=%v err=%v", inBase, inRT != nil, err)
	}
}

func TestApplicationManagerListApplicationsCountsWorkersAndStartedAt(t *testing.T) {
	ctx := context.Background()
	startMaster := metav1.NewTime(time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC))
	startWorker := metav1.NewTime(time.Date(2026, 11, 28, 8, 0, 15, 0, time.UTC))
	createPending := metav1.NewTime(time.Date(2026, 11, 28, 8, 0, 20, 0, time.UTC))

	cs := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "orders-app-1",
				Namespace: "app-ns",
				Labels: map[string]string{
					AppLabelApplicationID: "orders-app-1",
					AppLabelSTXTemplateID: "42",
				},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "orders-app-1-master-abc",
				Namespace:         "app-ns",
				CreationTimestamp: startMaster,
				Labels: map[string]string{
					AppLabelApplicationID: "orders-app-1",
					AppLabelSTXTemplateID: "42",
					AppLabelRole:          "master",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodRunning,
				PodIP:     "10.244.1.10",
				StartTime: &startMaster,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "orders-app-1-worker-0",
				Namespace:         "app-ns",
				CreationTimestamp: startWorker,
				Labels: map[string]string{
					AppLabelApplicationID: "orders-app-1",
					AppLabelRole:          "worker",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodRunning,
				PodIP:     "10.244.1.11",
				StartTime: &startWorker,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "orders-app-1-worker-1",
				Namespace:         "app-ns",
				CreationTimestamp: createPending,
				Labels: map[string]string{
					AppLabelApplicationID: "orders-app-1",
					AppLabelRole:          "worker",
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
			},
		},
	)

	mgr := NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*Credentials, error) {
			return &Credentials{AuthMode: AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return cs, nil
		},
	)
	appMgr := NewApplicationManager(mgr)

	apps, err := appMgr.ListApplications(ctx, 1, "app-ns", AppLabelSTXTemplateID+"=42")
	if err != nil {
		t.Fatalf("ListApplications failed: %v", err)
	}
	st := apps["orders-app-1"]
	if st == nil {
		t.Fatalf("expected orders-app-1 in ListApplications result")
	}
	if st.MasterPodName != "orders-app-1-master-abc" || st.RunningWorkers != 1 || st.TotalWorkers != 2 {
		t.Fatalf("expected master + 1/2 workers, got master=%q running=%d total=%d", st.MasterPodName, st.RunningWorkers, st.TotalWorkers)
	}

	pods, err := appMgr.GetApplicationPods(ctx, 1, "app-ns", "orders-app-1")
	if err != nil {
		t.Fatalf("GetApplicationPods failed: %v", err)
	}
	if len(pods) != 3 {
		t.Fatalf("expected 3 pods, got %d", len(pods))
	}
	for _, p := range pods {
		if p.StartedAt.IsZero() {
			t.Fatalf("expected non-zero StartedAt for pod %s", p.Name)
		}
	}
}

func TestVerifyApplicationEngineServiceAccountRBAC(t *testing.T) {
	ctx := context.Background()

	t.Run("SAR allows all required rules", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("create", "subjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SubjectAccessReview).DeepCopy()
			review.Status.Allowed = true
			return true, review, nil
		})
		mgr := NewClientManagerWithFactory(
			func(_ context.Context, _ uint) (*Credentials, error) {
				return &Credentials{AuthMode: AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "admin-tok"}, nil
			},
			func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
		)
		res, err := mgr.VerifyApplicationEngineServiceAccountRBAC(ctx, 1, "app-ns", "seatunnel-application")
		if err != nil || res == nil || res.Status != EngineSARBACAllowed || res.Method != "subject_access_review" {
			t.Fatalf("expected allowed via SAR, got res=%+v err=%v", res, err)
		}
	})

	t.Run("SAR denies pods create for stx-manager", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("create", "subjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SubjectAccessReview).DeepCopy()
			ra := review.Spec.ResourceAttributes
			review.Status.Allowed = !(ra != nil && ra.Resource == "pods" && ra.Verb == "create")
			return true, review, nil
		})
		mgr := NewClientManagerWithFactory(
			func(_ context.Context, _ uint) (*Credentials, error) {
				return &Credentials{AuthMode: AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "admin-tok"}, nil
			},
			func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
		)
		res, err := mgr.VerifyApplicationEngineServiceAccountRBAC(ctx, 1, "app-ns", "stx-manager")
		if err != nil || res == nil || res.Status != EngineSARBACDenied || len(res.MissingRules) != 1 || res.MissingRules[0] != "pods (create)" {
			t.Fatalf("expected denied pods(create), got res=%+v err=%v", res, err)
		}
	})

	t.Run("SAR forbidden falls back to RoleBinding verification", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&rbacv1.Role{
				ObjectMeta: metav1.ObjectMeta{Name: "stx-manager-role", Namespace: "app-ns"},
				Rules: []rbacv1.PolicyRule{
					{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "delete"}},
				},
			},
			&rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{Name: "stx-manager-rb", Namespace: "app-ns"},
				RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "stx-manager-role"},
				Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "stx-manager", Namespace: "app-ns"}},
			},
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
		mgr := NewClientManagerWithFactory(
			func(_ context.Context, _ uint) (*Credentials, error) {
				return &Credentials{AuthMode: AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
			},
			func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
		)

		denied, err := mgr.VerifyApplicationEngineServiceAccountRBAC(ctx, 1, "app-ns", "stx-manager")
		if err != nil || denied == nil || denied.Status != EngineSARBACDenied || denied.Method != "rbac_bindings" {
			t.Fatalf("expected denied via rbac_bindings, got res=%+v err=%v", denied, err)
		}
		allowed, err := mgr.VerifyApplicationEngineServiceAccountRBAC(ctx, 1, "app-ns", "seatunnel-application")
		if err != nil || allowed == nil || allowed.Status != EngineSARBACAllowed || allowed.Method != "rbac_bindings" {
			t.Fatalf("expected allowed via rbac_bindings, got res=%+v err=%v", allowed, err)
		}
	})

	t.Run("Self SA token catches missing pods create via SelfSAR even with 403 RBAC", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview).DeepCopy()
			ra := review.Spec.ResourceAttributes
			review.Status.Allowed = !(ra != nil && ra.Resource == "pods" && ra.Verb == "create")
			return true, review, nil
		})
		cs.PrependReactor("create", "subjectaccessreviews", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "authorization.k8s.io", Resource: "subjectaccessreviews"}, "", nil)
		})
		cs.PrependReactor("list", "rolebindings", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "rbac.authorization.k8s.io", Resource: "rolebindings"}, "", nil)
		})
		mgr := NewClientManagerWithFactory(
			func(_ context.Context, _ uint) (*Credentials, error) {
				return &Credentials{AuthMode: AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: makeFakeSAJWT("app-ns", "stx-manager")}, nil
			},
			func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
		)
		res, err := mgr.VerifyApplicationEngineServiceAccountRBAC(ctx, 1, "app-ns", "stx-manager")
		if err != nil || res == nil || res.Status != EngineSARBACDenied || !res.IsControlPlaneSelf || res.Method != "self_subject_access_review" {
			t.Fatalf("expected self SAR denied, got res=%+v err=%v", res, err)
		}
	})

	t.Run("Unreadable SAR and RoleBindings degrades to unverified", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("create", "subjectaccessreviews", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "authorization.k8s.io", Resource: "subjectaccessreviews"}, "", nil)
		})
		cs.PrependReactor("list", "rolebindings", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "rbac.authorization.k8s.io", Resource: "rolebindings"}, "", nil)
		})
		mgr := NewClientManagerWithFactory(
			func(_ context.Context, _ uint) (*Credentials, error) {
				return &Credentials{AuthMode: AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: makeFakeSAJWT("app-ns", "stx-manager")}, nil
			},
			func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
		)
		res, err := mgr.VerifyApplicationEngineServiceAccountRBAC(ctx, 1, "app-ns", "seatunnel-application")
		if err != nil || res == nil || res.Status != EngineSARBACUnverified {
			t.Fatalf("expected unverified, got res=%+v err=%v", res, err)
		}
	})
}
