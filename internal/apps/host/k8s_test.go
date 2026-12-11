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

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"github.com/gin-gonic/gin"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func setupK8sHostHandlerForTest(t *testing.T, clientset *fake.Clientset) (*Handler, *Service, uint) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	secretbox.SetSecret("test-secret-k8s-handler")
	t.Cleanup(func() { secretbox.SetSecret("") })

	db, cleanup := setupServiceTestDB(t)
	t.Cleanup(cleanup)

	repo := NewRepository(db)
	svc := NewService(repo, cluster.NewRepository(db), nil)
	ctx := context.Background()

	created, err := svc.Create(ctx, &CreateHostRequest{
		Name:                     "k8s-handler-test",
		HostType:                 HostTypeKubernetes,
		K8sAuthMode:              "token",
		K8sAPIURL:                "https://10.0.0.10:6443",
		K8sNamespace:             "seatunnel-min",
		K8sToken:                 "bearer-tok",
		K8sDefaultServiceAccount: "seatunnel-runner",
	})
	if err != nil {
		t.Fatalf("create k8s host: %v", err)
	}

	mgr := k8s.NewClientManagerWithFactory(
		K8sCredentialsLoaderFromRepository(repo),
		func(*rest.Config) (kubernetes.Interface, error) { return clientset, nil },
	)
	handler := NewHandler(svc, nil)
	handler.SetK8sClientManager(mgr)
	return handler, svc, created.ID
}

func TestK8sDefaultServiceAccountPersistence(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	_, svc, hostID := setupK8sHostHandlerForTest(t, clientset)
	ctx := context.Background()

	info, err := svc.GetHostByID(ctx, hostID)
	if err != nil {
		t.Fatalf("GetHostByID: %v", err)
	}
	if info.K8sNamespace != "seatunnel-min" || info.K8sDefaultServiceAccount != "seatunnel-runner" {
		t.Fatalf("unexpected GetHostByID fields: %+v", info)
	}

	updatedSA := "custom-st-runner"
	updated, err := svc.Update(ctx, hostID, &UpdateHostRequest{K8sDefaultServiceAccount: &updatedSA})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.K8sDefaultServiceAccount != "custom-st-runner" {
		t.Fatalf("updated default SA = %q, want custom-st-runner", updated.K8sDefaultServiceAccount)
	}
}

func TestListK8sNamespacesForbiddenFallback(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "namespaces"}, "", nil)
	})
	handler, _, hostID := setupK8sHostHandlerForTest(t, clientset)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/hosts/%d/k8s/namespaces", hostID), nil)
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}}
	handler.ListK8sNamespaces(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var payload struct {
		ErrorMsg string   `json:"error_msg"`
		Data     []string `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Data) != 1 || payload.Data[0] != "seatunnel-min" {
		t.Fatalf("fallback namespaces = %#v, want [seatunnel-min]", payload.Data)
	}
}

func TestTestK8sConnectionPermissionModes(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("full=%v", full), func(t *testing.T) {
			clientset := fake.NewSimpleClientset(&corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      k8s.DefaultSeaTunnelRunnerServiceAccount,
					Namespace: "seatunnel-min",
				},
			})
			clientset.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
				review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
				attr := review.Spec.ResourceAttributes
				allowed := true
				if !full && attr != nil {
					if attr.Resource == "namespaces" || attr.Resource == "roles" || attr.Resource == "rolebindings" || attr.Resource == "endpoints" ||
						(attr.Resource == "serviceaccounts" && attr.Verb == "create") {
						allowed = false
					}
				}
				out := review.DeepCopy()
				out.Status.Allowed = allowed
				return true, out, nil
			})
			handler, svc, hostID := setupK8sHostHandlerForTest(t, clientset)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/hosts/%d/test-connection", hostID), nil)
			c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}}
			handler.TestK8sConnection(c)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			var payload struct {
				Data K8sTestConnectionResult `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if !payload.Data.Connected {
				t.Fatalf("expected connected=true, message=%q", payload.Data.Message)
			}
			wantMode := k8s.PermissionModeMinimal
			if full {
				wantMode = k8s.PermissionModeFull
			}
			if payload.Data.PermissionMode != wantMode {
				t.Fatalf("permission_mode = %q, want %q", payload.Data.PermissionMode, wantMode)
			}
			if payload.Data.CanManageRBAC != full || payload.Data.CanListNamespaces != full {
				t.Fatalf("unexpected capabilities flags: %+v", payload.Data)
			}
			if len(payload.Data.ServiceAccounts) != 1 || payload.Data.ServiceAccounts[0] != k8s.DefaultSeaTunnelRunnerServiceAccount {
				t.Fatalf("expected service_accounts=[seatunnel-runner], got %#v", payload.Data.ServiceAccounts)
			}
			persisted, err := svc.Get(context.Background(), hostID)
			if err != nil {
				t.Fatalf("get persisted host: %v", err)
			}
			if persisted.K8sPermissionMode != string(wantMode) || persisted.Status != HostStatusConnected {
				t.Fatalf("persisted permission_mode=%q status=%q, want mode=%q status=%q", persisted.K8sPermissionMode, persisted.Status, wantMode, HostStatusConnected)
			}
		})
	}
}

func TestTestK8sConnectionSSARTimeoutAndIdentity(t *testing.T) {
	t.Run("ssar timeout surfaces error_code=timeout", func(t *testing.T) {
		clientset := fake.NewSimpleClientset()
		clientset.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, context.DeadlineExceeded
		})
		handler, _, hostID := setupK8sHostHandlerForTest(t, clientset)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/hosts/%d/test-connection", hostID), nil)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}}
		handler.TestK8sConnection(c)

		var payload struct {
			Data K8sTestConnectionResult `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload.Data.Connected {
			t.Fatalf("expected connected=false on SSAR timeout, got %+v", payload.Data)
		}
		if payload.Data.ErrorCode != "timeout" {
			t.Fatalf("error_code=%q, want timeout", payload.Data.ErrorCode)
		}
		if payload.Data.PermissionMode != "" {
			t.Fatalf("permission_mode=%q, want empty on timeout", payload.Data.PermissionMode)
		}
	})

	t.Run("custom jwt control_plane_sa detected", func(t *testing.T) {
		clientset := fake.NewSimpleClientset()
		clientset.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
			out := review.DeepCopy()
			out.Status.Allowed = true
			return true, out, nil
		})
		handler, svc, hostID := setupK8sHostHandlerForTest(t, clientset)
		customJWT := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJzeXN0ZW06c2VydmljZWFjY291bnQ6c2VhdHVubmVsLW1pbjpvcHMtc3R4LWN0cmwifQ.sig"
		if _, err := svc.Update(context.Background(), hostID, &UpdateHostRequest{K8sToken: &customJWT}); err != nil {
			t.Fatalf("update custom jwt: %v", err)
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/hosts/%d/test-connection", hostID), nil)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}}
		handler.TestK8sConnection(c)

		var payload struct {
			Data K8sTestConnectionResult `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !payload.Data.Connected || payload.Data.ControlPlaneSA != "ops-stx-ctrl" {
			t.Fatalf("expected connected=true control_plane_sa=ops-stx-ctrl, got %+v", payload.Data)
		}
	})
}

func TestTestK8sDraftConnectionAndInspectKubeconfig(t *testing.T) {
	clientset := fake.NewSimpleClientset(&corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-runner", Namespace: "seatunnel-min"},
	})
	clientset.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
		out := review.DeepCopy()
		out.Status.Allowed = true
		return true, out, nil
	})
	handler, svc, hostID := setupK8sHostHandlerForTest(t, clientset)

	jwtTok := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJzeXN0ZW06c2VydmljZWFjY291bnQ6c2VhdHVubmVsLW1pbjpzdHgtZHJhZnQiLCJleHAiOjE4OTM0NTYwMDB9.sig"
	draftBody, _ := json.Marshal(K8sDraftTestRequest{
		K8sAuthMode:  "token",
		K8sNamespace: "seatunnel-min",
		K8sAPIURL:    "https://10.0.0.50:6443",
		K8sToken:     jwtTok,
	})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/hosts/k8s/test-connection", bytes.NewReader(draftBody))
	c.Request.Header.Set("Content-Type", "application/json")
	handler.TestK8sDraftConnection(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("draft status = %d body=%s", rec.Code, rec.Body.String())
	}
	var probeResp struct {
		Data K8sTestConnectionResult `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probeResp); err != nil {
		t.Fatalf("unmarshal draft probe: %v", err)
	}
	if !probeResp.Data.Connected || probeResp.Data.ControlPlaneSA != "stx-draft" || probeResp.Data.CredentialExpiresAt == nil {
		t.Fatalf("unexpected draft probe data: %+v", probeResp.Data)
	}
	before, _ := svc.Get(context.Background(), hostID)
	if before.K8sAPIURL != "https://10.0.0.10:6443" {
		t.Fatalf("draft probe unexpectedly mutated persisted host: %+v", before)
	}

	inspectBody, _ := json.Marshal(InspectK8sKubeconfigRequest{
		Kubeconfig: `apiVersion: v1
kind: Config
clusters:
- name: local
  cluster:
    server: https://127.0.0.1:6443
contexts:
- name: local
  context:
    cluster: local
    user: admin
    namespace: seatunnel
current-context: local
users:
- name: admin
  user:
    token: ` + jwtTok,
	})
	rec2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(rec2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/api/v1/hosts/k8s/inspect-kubeconfig", bytes.NewReader(inspectBody))
	c2.Request.Header.Set("Content-Type", "application/json")
	handler.InspectK8sKubeconfig(c2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("inspect status = %d body=%s", rec2.Code, rec2.Body.String())
	}
	var inspectResp struct {
		Data k8s.KubeconfigInspectResult `json:"data"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &inspectResp); err != nil {
		t.Fatalf("unmarshal inspect: %v", err)
	}
	if !inspectResp.Data.Valid || inspectResp.Data.SelectedContext != "local" || len(inspectResp.Data.Contexts) != 1 || !inspectResp.Data.Contexts[0].HasLoopbackServer {
		t.Fatalf("unexpected inspect response: %+v", inspectResp.Data)
	}
}

func TestListK8sNamespaceObjectsAllSecretsAndForbiddenFallback(t *testing.T) {
	t.Run("filters managed secrets and service account tokens", func(t *testing.T) {
		clientset := fake.NewSimpleClientset(
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "app-db-secret", Namespace: "seatunnel-min"}, Type: corev1.SecretTypeOpaque},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "sa-token", Namespace: "seatunnel-min"}, Type: corev1.SecretTypeServiceAccountToken},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "temp-job-secret", Namespace: "seatunnel-min", Labels: map[string]string{k8s.AppLabelApplicationID: "app-7"}}, Type: corev1.SecretTypeOpaque},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "stx-managed", Namespace: "seatunnel-min", Labels: map[string]string{"stx.seatunnel.apache.org/managed-by": "stx"}}, Type: corev1.SecretTypeOpaque},
		)
		handler, _, hostID := setupK8sHostHandlerForTest(t, clientset)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/hosts/%d/k8s/namespaces/seatunnel-min/objects?kind=all_secrets", hostID), nil)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}, {Key: "namespace", Value: "seatunnel-min"}}
		handler.ListK8sNamespaceObjects(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var payload struct {
			ErrorMsg string   `json:"error_msg"`
			Data     []string `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(payload.Data) != 1 || payload.Data[0] != "app-db-secret" {
			t.Fatalf("all_secrets = %#v, want [app-db-secret]", payload.Data)
		}
	})

	t.Run("forbidden list secrets falls back to empty 200", func(t *testing.T) {
		clientset := fake.NewSimpleClientset()
		clientset.PrependReactor("list", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "", nil)
		})
		handler, _, hostID := setupK8sHostHandlerForTest(t, clientset)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/hosts/%d/k8s/namespaces/seatunnel-min/objects?kind=all_secrets", hostID), nil)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}, {Key: "namespace", Value: "seatunnel-min"}}
		handler.ListK8sNamespaceObjects(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var payload struct {
			ErrorMsg string   `json:"error_msg"`
			Data     []string `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(payload.Data) != 0 {
			t.Fatalf("expected empty list on 403, got %#v", payload.Data)
		}
	})
}

func TestGetK8sNodeScheduling(t *testing.T) {
	t.Run("returns aggregated node labels and taints", func(t *testing.T) {
		clientset := fake.NewSimpleClientset(
			&corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "worker-1",
					Labels: map[string]string{"workload": "seatunnel", "kubernetes.io/hostname": "worker-1"},
				},
				Spec: corev1.NodeSpec{
					Taints: []corev1.Taint{{Key: "dedicated", Value: "seatunnel", Effect: corev1.TaintEffectNoSchedule}},
				},
				Status: corev1.NodeStatus{
					Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
				},
			},
		)
		handler, _, hostID := setupK8sHostHandlerForTest(t, clientset)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/hosts/%d/k8s/node-scheduling", hostID), nil)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}}
		handler.GetK8sNodeScheduling(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var payload struct {
			ErrorMsg string                     `json:"error_msg"`
			Data     *k8s.NodeSchedulingCatalog `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload.Data == nil || !payload.Data.Available || payload.Data.NodeCount != 1 {
			t.Fatalf("unexpected catalog: %+v", payload.Data)
		}
		if len(payload.Data.Labels) == 0 || payload.Data.Labels[0].Pair != "workload=seatunnel" {
			t.Fatalf("unexpected labels: %+v", payload.Data.Labels)
		}
		if len(payload.Data.Taints) != 1 || payload.Data.Taints[0].Key != "dedicated" {
			t.Fatalf("unexpected taints: %+v", payload.Data.Taints)
		}
	})

	t.Run("forbidden nodes list falls back to available=false 200", func(t *testing.T) {
		clientset := fake.NewSimpleClientset()
		clientset.PrependReactor("list", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "nodes"}, "", nil)
		})
		handler, _, hostID := setupK8sHostHandlerForTest(t, clientset)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/hosts/%d/k8s/node-scheduling", hostID), nil)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", hostID)}}
		handler.GetK8sNodeScheduling(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
		}
		var payload struct {
			ErrorMsg string                     `json:"error_msg"`
			Data     *k8s.NodeSchedulingCatalog `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload.Data == nil || payload.Data.Available || payload.Data.Reason != "forbidden" {
			t.Fatalf("expected forbidden fallback, got %+v", payload.Data)
		}
	})
}

func TestProbeK8sHostsUpdatesConnectionStatusAndLastCheck(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	_, svc, hostID := setupK8sHostHandlerForTest(t, clientset)
	mgr := k8s.NewClientManagerWithFactory(
		K8sCredentialsLoaderFromRepository(svc.repo),
		func(*rest.Config) (kubernetes.Interface, error) { return clientset, nil },
	)

	original := runK8sHostPeriodicProbe
	t.Cleanup(func() { runK8sHostPeriodicProbe = original })
	connected := false
	runK8sHostPeriodicProbe = func(_ context.Context, _ *k8s.ClientManager, _ uint, _ string, _ *k8s.Credentials) *K8sTestConnectionResult {
		return &K8sTestConnectionResult{
			Connected:      connected,
			ServerVersion:  "v1.29.0",
			PermissionMode: k8s.PermissionModeMinimal,
		}
	}

	if err := svc.ProbeK8sHosts(context.Background(), mgr); err != nil {
		t.Fatalf("ProbeK8sHosts offline: %v", err)
	}
	stored, err := svc.repo.GetByID(context.Background(), hostID)
	if err != nil {
		t.Fatalf("reload offline host: %v", err)
	}
	if stored.Status != HostStatusOffline || stored.LastCheck == nil {
		t.Fatalf("expected offline status with last_check, got status=%q last_check=%v", stored.Status, stored.LastCheck)
	}

	connected = true
	if err := svc.ProbeK8sHosts(context.Background(), mgr); err != nil {
		t.Fatalf("ProbeK8sHosts online: %v", err)
	}
	stored, err = svc.repo.GetByID(context.Background(), hostID)
	if err != nil {
		t.Fatalf("reload online host: %v", err)
	}
	if stored.Status != HostStatusConnected || stored.K8sVersion != "v1.29.0" || stored.K8sPermissionMode != string(k8s.PermissionModeMinimal) || stored.LastCheck == nil {
		t.Fatalf("expected connected probe state, got %+v", stored)
	}
}
