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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

type deleteConfirmEnv struct {
	db      *gorm.DB
	svc     *Service
	handler *Handler
	user    *auth.User
	execSvc *executionapp.Service
	cluster *Cluster
	node    *ClusterNode
	router  *gin.Engine
}

func newDeleteConfirmEnv(t *testing.T) *deleteConfirmEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:cluster-delete-confirm-%s?mode=memory&cache=shared", t.Name())
	database, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.AutoMigrate(
		&Cluster{}, &ClusterNode{}, &auth.User{},
		&executionapp.Execution{}, &executionapp.Confirmation{}, &audit.AuditLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	user := &auth.User{Username: "admin", IsActive: true, IsAdmin: true}
	if err := user.SetPassword("secret", 4); err != nil {
		t.Fatal(err)
	}
	if err := database.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(database)
	svc := NewService(repo, NewMockHostProvider(), nil)
	execSvc := executionapp.NewService(executionapp.NewRepository(database), executionapp.NewProviderRegistry())
	execSvc.SetAuditRepository(audit.NewRepository(database))
	handler := NewHandler(svc, audit.NewRepository(database))
	handler.SetExecutionService(execSvc)

	cluster, err := svc.Create(t.Context(), &CreateClusterRequest{
		Name: "delete-confirm-" + t.Name(), DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if err := svc.UpdateStatus(t.Context(), cluster.ID, ClusterStatusStopped); err != nil {
		t.Fatalf("stop cluster: %v", err)
	}
	node := &ClusterNode{
		ClusterID: cluster.ID, HostID: 1, Role: NodeRoleMasterWorker,
		InstallDir: "/opt/seatunnel", HazelcastPort: 5801, Status: NodeStatusStopped,
	}
	if err := repo.AddNode(t.Context(), node); err != nil {
		t.Fatalf("add node: %v", err)
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, user)
		c.Next()
	})
	router.DELETE("/clusters/:id", handler.DeleteCluster)
	router.DELETE("/clusters/:id/nodes/:nodeId", handler.RemoveNode)

	return &deleteConfirmEnv{
		db: database, svc: svc, handler: handler, user: user, execSvc: execSvc,
		cluster: cluster, node: node, router: router,
	}
}

func performClusterDeleteRequest(router http.Handler, method, path, idempotencyKey, confirmationID string, confirmed bool, clientType string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBuffer(nil))
	if clientType == "" {
		clientType = "web"
	}
	request.Header.Set("X-STX-Client", clientType)
	request.Header.Set("Idempotency-Key", idempotencyKey)
	if confirmed {
		request.Header.Set("X-STX-Confirm", "true")
	}
	if confirmationID != "" {
		request.Header.Set("X-STX-Confirmation-ID", confirmationID)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func parseConfirmationID(t *testing.T, body []byte) string {
	t.Helper()
	var payload struct {
		Data struct {
			ConfirmationID string `json:"confirmation_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Data.ConfirmationID == "" {
		t.Fatalf("confirmation payload: err=%v body=%s", err, string(body))
	}
	return payload.Data.ConfirmationID
}

func TestDeleteClusterRequiresR2ConfirmationForWeb(t *testing.T) {
	env := newDeleteConfirmEnv(t)
	path := fmt.Sprintf("/clusters/%d", env.cluster.ID)

	missingKey := performClusterDeleteRequest(env.router, http.MethodDelete, path, "", "", true, "web")
	if missingKey.Code != http.StatusBadRequest {
		t.Fatalf("missing idempotency key: status=%d body=%s", missingKey.Code, missingKey.Body.String())
	}

	first := performClusterDeleteRequest(env.router, http.MethodDelete, path, "cluster-del-1", "", true, "web")
	if first.Code != http.StatusPreconditionRequired {
		t.Fatalf("first delete should require confirmation: status=%d body=%s", first.Code, first.Body.String())
	}
	confirmationID := parseConfirmationID(t, first.Body.Bytes())
	if _, err := env.svc.Get(t.Context(), env.cluster.ID); err != nil {
		t.Fatalf("cluster must remain after confirmation challenge: %v", err)
	}

	if _, err := env.svc.Get(t.Context(), env.cluster.ID); err != nil {
		t.Fatalf("cancel must not delete: %v", err)
	}

	wrongTarget := performClusterDeleteRequest(env.router, http.MethodDelete,
		fmt.Sprintf("/clusters/%d", env.cluster.ID+999), "cluster-del-1", confirmationID, true, "web")
	if wrongTarget.Code != http.StatusConflict {
		t.Fatalf("confirmation bound to request hash must reject mismatched target: status=%d body=%s", wrongTarget.Code, wrongTarget.Body.String())
	}

	second := performClusterDeleteRequest(env.router, http.MethodDelete, path, "cluster-del-1", confirmationID, true, "web")
	if second.Code != http.StatusOK {
		t.Fatalf("confirmed delete failed: status=%d body=%s", second.Code, second.Body.String())
	}
	if _, err := env.svc.Get(t.Context(), env.cluster.ID); err == nil {
		t.Fatal("cluster should be deleted after confirmed request")
	}

	retry := performClusterDeleteRequest(env.router, http.MethodDelete, path, "cluster-del-1", confirmationID, true, "web")
	if retry.Code != http.StatusOK {
		t.Fatalf("idempotent retry of successful delete: status=%d body=%s", retry.Code, retry.Body.String())
	}
}

func TestDeleteClusterRejectsExpiredOrReusedConfirmation(t *testing.T) {
	env := newDeleteConfirmEnv(t)
	path := fmt.Sprintf("/clusters/%d", env.cluster.ID)

	first := performClusterDeleteRequest(env.router, http.MethodDelete, path, "cluster-del-expire", "", true, "cli")
	if first.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected confirmation: status=%d body=%s", first.Code, first.Body.String())
	}
	confirmationID := parseConfirmationID(t, first.Body.Bytes())

	var row executionapp.Confirmation
	if err := env.db.Where("owner_user_id = ?", env.user.ID).Order("id desc").Take(&row).Error; err != nil {
		t.Fatalf("load confirmation: %v", err)
	}
	expired := time.Now().UTC().Add(-time.Minute)
	if err := env.db.Model(&row).Update("expires_at", expired).Error; err != nil {
		t.Fatalf("expire confirmation: %v", err)
	}

	expiredResp := performClusterDeleteRequest(env.router, http.MethodDelete, path, "cluster-del-expire", confirmationID, true, "cli")
	if expiredResp.Code != http.StatusConflict {
		t.Fatalf("expired confirmation must be rejected: status=%d body=%s", expiredResp.Code, expiredResp.Body.String())
	}
	if _, err := env.svc.Get(t.Context(), env.cluster.ID); err != nil {
		t.Fatalf("expired confirmation must not delete: %v", err)
	}
}

func TestRemoveNodeRequiresR2Confirmation(t *testing.T) {
	env := newDeleteConfirmEnv(t)
	path := fmt.Sprintf("/clusters/%d/nodes/%d", env.cluster.ID, env.node.ID)

	first := performClusterDeleteRequest(env.router, http.MethodDelete, path, "node-rm-1", "", true, "web")
	if first.Code != http.StatusPreconditionRequired {
		t.Fatalf("first remove should require confirmation: status=%d body=%s", first.Code, first.Body.String())
	}
	confirmationID := parseConfirmationID(t, first.Body.Bytes())
	if _, err := env.svc.repo.GetNodeByID(t.Context(), env.node.ID); err != nil {
		t.Fatalf("node must remain after challenge: %v", err)
	}

	second := performClusterDeleteRequest(env.router, http.MethodDelete, path, "node-rm-1", confirmationID, true, "web")
	if second.Code != http.StatusOK {
		t.Fatalf("confirmed remove failed: status=%d body=%s", second.Code, second.Body.String())
	}
	if _, err := env.svc.repo.GetNodeByID(t.Context(), env.node.ID); err == nil {
		t.Fatal("node should be removed after confirmed request")
	}
}

func TestDeleteClusterAllowsRunningClusterAfterConfirmForUnbindAndForceDelete(t *testing.T) {
	env := newDeleteConfirmEnv(t)
	if err := env.svc.repo.RemoveNode(t.Context(), env.node.ID); err != nil {
		t.Fatalf("remove fixture node: %v", err)
	}
	if err := env.svc.repo.UpdateStatus(t.Context(), env.cluster.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	forcePath := fmt.Sprintf("/clusters/%d?force_delete=true", env.cluster.ID)

	first := performClusterDeleteRequest(env.router, http.MethodDelete, forcePath, "cluster-del-running-force", "", true, "web")
	if first.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 confirmation challenge, got %d: %s", first.Code, first.Body.String())
	}
	confirmationID := parseConfirmationID(t, first.Body.Bytes())
	second := performClusterDeleteRequest(env.router, http.MethodDelete, forcePath, "cluster-del-running-force", confirmationID, true, "web")
	if second.Code != http.StatusOK {
		t.Fatalf("running cluster force delete must succeed after confirm: status=%d body=%s", second.Code, second.Body.String())
	}
	if _, err := env.svc.Get(t.Context(), env.cluster.ID); err == nil {
		t.Fatal("running cluster should be removed after confirmed force delete")
	}

	secondCluster, err := env.svc.Create(t.Context(), &CreateClusterRequest{
		Name:           "confirm-running-unbind",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create second cluster: %v", err)
	}
	if err := env.svc.repo.UpdateStatus(t.Context(), secondCluster.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("mark second running: %v", err)
	}
	unbindPath := fmt.Sprintf("/clusters/%d", secondCluster.ID)
	unbindFirst := performClusterDeleteRequest(env.router, http.MethodDelete, unbindPath, "cluster-del-running-unbind", "", true, "web")
	unbindConfirmID := parseConfirmationID(t, unbindFirst.Body.Bytes())
	unbindSecond := performClusterDeleteRequest(env.router, http.MethodDelete, unbindPath, "cluster-del-running-unbind", unbindConfirmID, true, "web")
	if unbindSecond.Code != http.StatusOK {
		t.Fatalf("running cluster unbind must succeed after confirm: status=%d body=%s", unbindSecond.Code, unbindSecond.Body.String())
	}
	if _, err := env.svc.Get(t.Context(), secondCluster.ID); err == nil {
		t.Fatal("running cluster should be removed after unbind")
	}
}

func parseConfirmationImpact(t *testing.T, body []byte) string {
	t.Helper()
	var payload struct {
		Data struct {
			Impact string `json:"impact"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Data.Impact == "" {
		t.Fatalf("confirmation impact payload: err=%v body=%s", err, string(body))
	}
	return payload.Data.Impact
}

func TestDeleteClusterConfirmationImpactDistinguishesK8sAndBareMetal(t *testing.T) {
	env := newDeleteConfirmEnv(t)

	bareResp := performClusterDeleteRequest(env.router, http.MethodDelete, fmt.Sprintf("/clusters/%d?force_delete=true", env.cluster.ID), "impact-bare-1", "", true, "web")
	if bareResp.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 for bare metal delete, got %d: %s", bareResp.Code, bareResp.Body.String())
	}
	bareImpact := parseConfirmationImpact(t, bareResp.Body.Bytes())
	if !strings.Contains(bareImpact, "Agent") || !strings.Contains(bareImpact, "安装目录") {
		t.Fatalf("expected bare-metal delete impact to mention Agent install dir, got %q", bareImpact)
	}

	hostID := uint(1)
	k8sDeployed := &Cluster{
		Name:           "k8s-deployed-impact",
		DeploymentMode: DeploymentModeSeparated,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]any{
				"host_id":           1,
				"namespace":         "seatunnel",
				"management_source": string(k8s.ManagementSourceSTXDeployed),
			},
		},
	}
	if err := env.svc.repo.Create(t.Context(), k8sDeployed); err != nil {
		t.Fatalf("create k8s deployed cluster: %v", err)
	}
	k8sDeployedResp := performClusterDeleteRequest(env.router, http.MethodDelete, fmt.Sprintf("/clusters/%d?force_delete=true", k8sDeployed.ID), "impact-k8s-dep-1", "", true, "web")
	if k8sDeployedResp.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 for k8s deployed delete, got %d: %s", k8sDeployedResp.Code, k8sDeployedResp.Body.String())
	}
	k8sDeployedImpact := parseConfirmationImpact(t, k8sDeployedResp.Body.Bytes())
	if strings.Contains(k8sDeployedImpact, "Agent") || strings.Contains(k8sDeployedImpact, "安装目录") {
		t.Fatalf("k8s deployed delete impact must not mention bare-metal Agent install dir, got %q", k8sDeployedImpact)
	}
	if !strings.Contains(k8sDeployedImpact, "Kubernetes") || !strings.Contains(k8sDeployedImpact, "StatefulSet") {
		t.Fatalf("expected k8s deployed delete impact to describe Kubernetes resources, got %q", k8sDeployedImpact)
	}

	k8sAdopted := &Cluster{
		Name:           "k8s-adopted-impact",
		DeploymentMode: DeploymentModeHybrid,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]any{
				"host_id":              1,
				"namespace":            "seatunnel",
				"management_source":    string(k8s.ManagementSourceAdopted),
				"master_workload_name": "st-master",
				"worker_workload_name": "st-worker",
				"master_service_name":  "st-master-svc",
			},
		},
	}
	if err := env.svc.repo.Create(t.Context(), k8sAdopted); err != nil {
		t.Fatalf("create k8s adopted cluster: %v", err)
	}
	k8sAdoptedResp := performClusterDeleteRequest(env.router, http.MethodDelete, fmt.Sprintf("/clusters/%d", k8sAdopted.ID), "impact-k8s-adopt-1", "", true, "web")
	if k8sAdoptedResp.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 for k8s adopted delete, got %d: %s", k8sAdoptedResp.Code, k8sAdoptedResp.Body.String())
	}
	k8sAdoptedImpact := parseConfirmationImpact(t, k8sAdoptedResp.Body.Bytes())
	if strings.Contains(k8sAdoptedImpact, "Agent") || strings.Contains(k8sAdoptedImpact, "安装目录") {
		t.Fatalf("k8s adopted delete impact must not mention bare-metal Agent install dir, got %q", k8sAdoptedImpact)
	}
	if !strings.Contains(k8sAdoptedImpact, "仅从 STX 移除") || !strings.Contains(k8sAdoptedImpact, "STX Java Proxy") || strings.Contains(k8sAdoptedImpact, "控制面") {
		t.Fatalf("expected k8s adopted delete impact to describe STX removal and proxy cleanup without jargon, got %q", k8sAdoptedImpact)
	}

	k8sAdoptedForceResp := performClusterDeleteRequest(env.router, http.MethodDelete, fmt.Sprintf("/clusters/%d?force_delete=true", k8sAdopted.ID), "impact-k8s-adopt-force-1", "", true, "web")
	if k8sAdoptedForceResp.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 for k8s adopted force delete, got %d: %s", k8sAdoptedForceResp.Code, k8sAdoptedForceResp.Body.String())
	}
	k8sAdoptedForceImpact := parseConfirmationImpact(t, k8sAdoptedForceResp.Body.Bytes())
	if !strings.Contains(k8sAdoptedForceImpact, "statefulset/st-master") || !strings.Contains(k8sAdoptedForceImpact, "service/st-master-svc") {
		t.Fatalf("expected k8s adopted force delete impact to list exact target resources, got %q", k8sAdoptedForceImpact)
	}

	k8sAppTpl := &Cluster{
		Name:           "k8s-app-tpl-impact",
		DeploymentMode: DeploymentModeSeparated,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &hostID,
		Config:         ClusterConfig{},
	}
	if err := env.svc.repo.Create(t.Context(), k8sAppTpl); err != nil {
		t.Fatalf("create k8s app template: %v", err)
	}
	k8sAppTplResp := performClusterDeleteRequest(env.router, http.MethodDelete, fmt.Sprintf("/clusters/%d", k8sAppTpl.ID), "impact-k8s-app-1", "", true, "web")
	if k8sAppTplResp.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 for k8s app template delete, got %d: %s", k8sAppTplResp.Code, k8sAppTplResp.Body.String())
	}
	k8sAppTplImpact := parseConfirmationImpact(t, k8sAppTplResp.Body.Bytes())
	if strings.Contains(k8sAppTplImpact, "Agent") || strings.Contains(k8sAppTplImpact, "安装目录") {
		t.Fatalf("k8s app template delete impact must not mention bare-metal Agent install dir, got %q", k8sAppTplImpact)
	}
	if !strings.Contains(k8sAppTplImpact, "Application") {
		t.Fatalf("expected k8s app template delete impact to mention Application template, got %q", k8sAppTplImpact)
	}
}

func TestDeleteClusterK8sForceDeletePropagatesForbiddenAndPreservesRecord(t *testing.T) {
	env := newDeleteConfirmEnv(t)
	client := fake.NewSimpleClientset()
	replicas := int32(1)
	if _, err := client.AppsV1().StatefulSets("seatunnel").Create(t.Context(), &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "demo-master",
			Namespace: "seatunnel",
			Labels: map[string]string{
				k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
				k8s.LabelClusterCodeKey: "demo",
			},
		},
		Spec: appsv1.StatefulSetSpec{Replicas: &replicas},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.PrependReactor("delete", "statefulsets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(appsv1.Resource("statefulsets"), "demo-master", fmt.Errorf("rbac denied"))
	})
	mgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://k8s.local", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return client, nil
		},
	)
	env.svc.k8sManager = mgr

	hostID := uint(1)
	k8sCluster := &Cluster{
		Name:           "k8s-forbidden-del",
		ClusterCode:    "demo",
		DeploymentMode: DeploymentModeSeparated,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]any{
				"host_id":           1,
				"namespace":         "seatunnel",
				"management_source": string(k8s.ManagementSourceSTXDeployed),
			},
		},
	}
	if err := env.svc.repo.Create(t.Context(), k8sCluster); err != nil {
		t.Fatalf("create k8s cluster: %v", err)
	}

	path := fmt.Sprintf("/clusters/%d?force_delete=true", k8sCluster.ID)
	first := performClusterDeleteRequest(env.router, http.MethodDelete, path, "k8s-forbid-1", "", true, "web")
	if first.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428, got %d: %s", first.Code, first.Body.String())
	}
	confirmID := parseConfirmationID(t, first.Body.Bytes())
	second := performClusterDeleteRequest(env.router, http.MethodDelete, path, "k8s-forbid-1", confirmID, true, "web")
	if second.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden when K8s uninstall is denied, got %d: %s", second.Code, second.Body.String())
	}
	if _, err := env.svc.Get(t.Context(), k8sCluster.ID); err != nil {
		t.Fatalf("cluster record must remain intact when K8s force delete fails: %v", err)
	}

	unbindPath := fmt.Sprintf("/clusters/%d", k8sCluster.ID)
	unbindFirst := performClusterDeleteRequest(env.router, http.MethodDelete, unbindPath, "k8s-unbind-1", "", true, "web")
	unbindConfirmID := parseConfirmationID(t, unbindFirst.Body.Bytes())
	unbindSecond := performClusterDeleteRequest(env.router, http.MethodDelete, unbindPath, "k8s-unbind-1", unbindConfirmID, true, "web")
	if unbindSecond.Code != http.StatusOK {
		t.Fatalf("expected unbind without force_delete to succeed even without delete RBAC, got %d: %s", unbindSecond.Code, unbindSecond.Body.String())
	}
	if _, err := env.svc.Get(t.Context(), k8sCluster.ID); err == nil {
		t.Fatal("cluster record should be deleted after unbind")
	}
}
