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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type fakeLogDownloadHostProvider struct {
	hosts map[uint]*HostInfo
}

func (p *fakeLogDownloadHostProvider) GetHostByID(_ context.Context, id uint) (*HostInfo, error) {
	if h, ok := p.hosts[id]; ok {
		return h, nil
	}
	return nil, ErrClusterNotFound
}

type recordingNodeLogSender struct {
	lastParams map[string]string
	output     string
}

func (s *recordingNodeLogSender) SendCommand(_ context.Context, _, _ string, params map[string]string) (bool, string, error) {
	copied := make(map[string]string, len(params))
	for k, v := range params {
		copied[k] = v
	}
	s.lastParams = copied
	return true, s.output, nil
}

func TestDownloadK8sPodLogsHandler_SessionAndAppInstance(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sess-master-0",
				Namespace: "sess-ns",
				Labels: map[string]string{
					k8s.LabelClusterCodeKey: "sesscode",
					k8s.LabelComponentKey:   "master",
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "run-app-01-master-xyz",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "run-app-01",
					k8s.AppLabelRole:          "master",
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: k8s.AppContainerName}},
			},
		},
	)

	svc := setupK8sAppTestService(t, cs)
	hostID := uint(1)
	sessCluster := &Cluster{
		Name:        "sess-dl",
		ClusterCode: "sesscode",
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":   1,
				"namespace": "sess-ns",
			},
		},
	}
	if err := svc.repo.Create(ctx, sessCluster); err != nil {
		t.Fatalf("create session cluster: %v", err)
	}

	appCluster := &Cluster{
		Name:        "app-dl",
		ClusterCode: "appcode",
		InfraType:   string(infra.TypeK8sAppInstance),
		K8sHostID:   &hostID,
		Config: ClusterConfig{
			"kubernetes_application_instance": map[string]interface{}{
				"host_id":        1,
				"namespace":      "app-ns",
				"application_id": "run-app-01",
			},
		},
	}
	if err := svc.repo.Create(ctx, appCluster); err != nil {
		t.Fatalf("create app cluster: %v", err)
	}

	handler := NewHandler(svc, nil)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/clusters/:id/k8s/pods/:pod/logs", handler.GetK8sPodLogsHandler)
	router.GET("/api/v1/clusters/:id/k8s/pods/:pod/logs/download", handler.DownloadK8sPodLogsHandler)

	recHead := httptest.NewRecorder()
	reqHead := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/k8s/pods/sess-master-0/logs?mode=head&tail_lines=200", nil)
	router.ServeHTTP(recHead, reqHead)
	if recHead.Code != http.StatusOK {
		t.Fatalf("session pod head logs failed: code=%d body=%s", recHead.Code, recHead.Body.String())
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/k8s/pods/sess-master-0/logs/download", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("session pod download failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-STX-Log-Source") != "k8s-session-pod" {
		t.Fatalf("unexpected source header: %q", rec.Header().Get("X-STX-Log-Source"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected cache header: %q", rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="stx-cluster-1-sess-master-0.log"`) {
		t.Fatalf("unexpected disposition header: %q", rec.Header().Get("Content-Disposition"))
	}

	recForeign := httptest.NewRecorder()
	reqForeign := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/k8s/pods/foreign-pod/logs/download", nil)
	router.ServeHTTP(recForeign, reqForeign)
	if recForeign.Code == http.StatusOK {
		t.Fatalf("expected foreign pod download to fail, got 200")
	}

	recApp := httptest.NewRecorder()
	reqApp := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/2/k8s/pods/run-app-01-master-xyz/logs/download", nil)
	router.ServeHTTP(recApp, reqApp)
	if recApp.Code != http.StatusOK {
		t.Fatalf("app pod download failed: code=%d body=%s", recApp.Code, recApp.Body.String())
	}
	if recApp.Header().Get("X-STX-Log-Source") != "k8s-application-pod" {
		t.Fatalf("unexpected app source header: %q", recApp.Header().Get("X-STX-Log-Source"))
	}
}

func TestGetK8sPodLogsHandlerRecordsAuditWithoutRawLogDetails(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sess-master-0",
			Namespace: "sess-ns",
			Labels: map[string]string{
				k8s.LabelClusterCodeKey: "sesscode",
				k8s.LabelComponentKey:   "master",
			},
		},
	})
	svc := setupK8sAppTestService(t, cs)
	hostID := uint(1)
	c := &Cluster{
		Name:        "sess-audit",
		ClusterCode: "sesscode",
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{"host_id": 1, "namespace": "sess-ns"},
		},
	}
	if err := svc.repo.Create(ctx, c); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&audit.AuditLog{}); err != nil {
		t.Fatalf("migrate audit logs: %v", err)
	}
	auditRepo := audit.NewRepository(database)
	handler := NewHandler(svc, auditRepo)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 7, Username: "admin"})
		c.Next()
	})
	router.GET("/api/v1/clusters/:id/k8s/pods/:pod/logs", handler.GetK8sPodLogsHandler)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/k8s/pods/sess-master-0/logs?tail_lines=10&filter=ERROR&context=2&previous=true", nil)
	request.Header.Set("X-STX-Client", "cli")
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("pod logs failed: code=%d body=%s", recorder.Code, recorder.Body.String())
	}
	logs, total, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{Action: "cluster.k8s.pod.logs.read", IncludeAll: true})
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	if total != 1 || len(logs) != 1 {
		t.Fatalf("expected one audit row, total=%d len=%d", total, len(logs))
	}
	item := logs[0]
	if item.UserID == nil || *item.UserID != 7 || item.RiskLevel != "R0" || item.ResultStatus != "succeeded" || item.ClientType != "cli" {
		t.Fatalf("unexpected audit linkage: %+v", item)
	}
	for key := range item.Details {
		if key == "logs" || key == "log_content" || key == "raw_logs" {
			t.Fatalf("audit details must not contain raw log content: %#v", item.Details)
		}
	}
}

func TestDownloadNodeLogs_DefaultsToAllAndRedactsSecrets(t *testing.T) {
	ctx := context.Background()
	svc := setupK8sAppTestService(t, fake.NewSimpleClientset())
	now := time.Now()
	svc.hostProvider = &fakeLogDownloadHostProvider{
		hosts: map[uint]*HostInfo{
			10: {ID: 10, AgentID: "agent-10", LastHeartbeat: &now},
		},
	}
	sender := &recordingNodeLogSender{
		output: "2026-11-29 INFO start\npassword=super-secret-value\n",
	}
	svc.agentSender = sender

	c := &Cluster{
		Name:           "bm-1",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "3.1.0",
		InstallDir:     "/opt/seatunnel",
	}
	if err := svc.repo.Create(ctx, c); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	node := &ClusterNode{
		ClusterID: c.ID,
		HostID:    10,
		Role:      NodeRoleMasterWorker,
	}
	if err := svc.repo.AddNode(ctx, node); err != nil {
		t.Fatalf("add node: %v", err)
	}

	handler := NewHandler(svc, nil)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/clusters/:id/nodes/:nodeId/logs/download", handler.DownloadNodeLogs)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/nodes/1/logs/download", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("node download failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if sender.lastParams["mode"] != "all" {
		t.Fatalf("expected default mode=all, got %+v", sender.lastParams)
	}
	if strings.Contains(rec.Body.String(), "super-secret-value") || !strings.Contains(rec.Body.String(), "******") {
		t.Fatalf("expected secret redaction in downloaded node logs, got %q", rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), `filename="stx-cluster-1-node-1.log"`) {
		t.Fatalf("unexpected disposition header: %q", rec.Header().Get("Content-Disposition"))
	}

	recFiltered := httptest.NewRecorder()
	reqFiltered := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/nodes/1/logs/download?mode=tail&lines=1000&filter=WARN&date=2026-11-29", nil)
	router.ServeHTTP(recFiltered, reqFiltered)
	if recFiltered.Code != http.StatusOK {
		t.Fatalf("filtered node download failed: code=%d body=%s", recFiltered.Code, recFiltered.Body.String())
	}
	if sender.lastParams["mode"] != "tail" || sender.lastParams["lines"] != "1000" || sender.lastParams["filter"] != "WARN" || sender.lastParams["date"] != "2026-11-29" {
		t.Fatalf("unexpected filtered params: %+v", sender.lastParams)
	}
}

type chunkedNodeLogSender struct {
	fullContent string
	calls       int
}

func (s *chunkedNodeLogSender) SendCommand(_ context.Context, _, _ string, params map[string]string) (bool, string, error) {
	s.calls++
	if params["mode"] != "chunk" {
		return true, s.fullContent, nil
	}
	offset, _ := strconv.ParseInt(params["offset"], 10, 64)
	limit, _ := strconv.ParseInt(params["limit_bytes"], 10, 64)
	total := int64(len(s.fullContent))
	if offset >= total {
		b, _ := json.Marshal(nodeLogChunkPayload{Offset: offset, NextOffset: total, FileSize: total, EOF: true})
		return true, string(b), nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	b, _ := json.Marshal(nodeLogChunkPayload{
		Logs:       s.fullContent[offset:end],
		Offset:     offset,
		NextOffset: end,
		FileSize:   total,
		EOF:        end >= total,
	})
	return true, string(b), nil
}

func TestDownloadNodeLogs_ChunkedStreamExceeds500KBAndRedacts(t *testing.T) {
	ctx := context.Background()
	svc := setupK8sAppTestService(t, fake.NewSimpleClientset())
	now := time.Now()
	svc.hostProvider = &fakeLogDownloadHostProvider{
		hosts: map[uint]*HostInfo{
			10: {ID: 10, AgentID: "agent-10", LastHeartbeat: &now},
		},
	}

	var large strings.Builder
	for i := 0; i < 18000; i++ {
		if i == 15000 {
			large.WriteString("2026-11-29 INFO token=secret-past-500kb-boundary\n")
		} else {
			large.WriteString("2026-11-29 INFO cluster node line payload 0123456789abcdef0123456789abcdef\n")
		}
	}
	sender := &chunkedNodeLogSender{fullContent: large.String()}
	svc.agentSender = sender

	c := &Cluster{
		Name:           "bm-chunk",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "3.1.0",
		InstallDir:     "/opt/seatunnel",
	}
	if err := svc.repo.Create(ctx, c); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if err := svc.repo.AddNode(ctx, &ClusterNode{ClusterID: c.ID, HostID: 10, Role: NodeRoleMasterWorker}); err != nil {
		t.Fatalf("add node: %v", err)
	}

	handler := NewHandler(svc, nil)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/clusters/:id/nodes/:nodeId/logs/download", handler.DownloadNodeLogs)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/nodes/1/logs/download", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("chunked node download failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if sender.calls < 3 {
		t.Fatalf("expected multi-chunk fetches (>1MB), got %d calls", sender.calls)
	}
	if rec.Body.Len() <= 1024*1024 {
		t.Fatalf("expected downloaded body > 1MB (breaking 500KB limit), got %d bytes", rec.Body.Len())
	}
	if strings.Contains(rec.Body.String(), "secret-past-500kb-boundary") || !strings.Contains(rec.Body.String(), "token=******") {
		t.Fatalf("expected secret past 500KB boundary to be redacted")
	}
}

func TestGetNodeLogsPassesPreciseSearchParamsAndRejectsTraversal(t *testing.T) {
	ctx := context.Background()
	svc := setupK8sAppTestService(t, fake.NewSimpleClientset())
	now := time.Now()
	svc.hostProvider = &fakeLogDownloadHostProvider{
		hosts: map[uint]*HostInfo{
			10: {ID: 10, AgentID: "agent-10", LastHeartbeat: &now},
		},
	}
	sender := &recordingNodeLogSender{output: "password=super-secret-value\n"}
	svc.agentSender = sender
	c := &Cluster{
		Name:           "bm-search",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "3.1.0",
		InstallDir:     "/opt/seatunnel",
	}
	if err := svc.repo.Create(ctx, c); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if err := svc.repo.AddNode(ctx, &ClusterNode{ClusterID: c.ID, HostID: 10, Role: NodeRoleMasterWorker}); err != nil {
		t.Fatalf("add node: %v", err)
	}

	logs, err := svc.GetNodeLogs(ctx, c.ID, 1, &GetNodeLogsRequest{
		Lines: 20, Mode: "tail", Filter: "OutOfMemory", Level: "ERROR", Regex: true, Context: 2,
		StartTime: "2026-01-01T00:00:00Z", EndTime: "2026-01-01T01:00:00Z", File: "gc.log",
	})
	if err != nil {
		t.Fatalf("GetNodeLogs: %v", err)
	}
	if strings.Contains(logs, "super-secret-value") || !strings.Contains(logs, "******") {
		t.Fatalf("expected redacted node logs, got %q", logs)
	}
	expected := map[string]string{
		"log_file":   "/opt/seatunnel/logs/gc.log",
		"lines":      "20",
		"mode":       "tail",
		"filter":     "OutOfMemory",
		"level":      "ERROR",
		"regex":      "true",
		"context":    "2",
		"start_time": "2026-01-01T00:00:00Z",
		"end_time":   "2026-01-01T01:00:00Z",
	}
	for key, value := range expected {
		if sender.lastParams[key] != value {
			t.Fatalf("param %s=%q, want %q; all=%#v", key, sender.lastParams[key], value, sender.lastParams)
		}
	}

	if _, err := svc.GetNodeLogs(ctx, c.ID, 1, &GetNodeLogsRequest{File: "../gc.log"}); err == nil {
		t.Fatal("expected sibling log path traversal rejection")
	}
	if _, err := svc.GetNodeLogs(ctx, c.ID, 1, &GetNodeLogsRequest{Date: "../secret"}); err == nil {
		t.Fatal("expected log date path traversal rejection")
	}
}

func TestFilterClusterLogLinesWithContext(t *testing.T) {
	raw := "info before\nerror target\nstack line\ninfo after\n"
	filtered, err := filterClusterLogLinesWithContext(raw, "target", 1, false)
	if err != nil {
		t.Fatalf("filterClusterLogLinesWithContext: %v", err)
	}
	if !strings.Contains(filtered, "info before") || !strings.Contains(filtered, "error target") || !strings.Contains(filtered, "stack line") || strings.Contains(filtered, "info after") {
		t.Fatalf("unexpected filtered logs: %q", filtered)
	}

	literalRaw := "2026-01-01 10:00:00 INFO ok\n2026-01-01 10:00:01 ERROR Outer$Inner failed\n\tat Frame.java:1\n"
	literalFiltered, err := filterClusterLogLinesWithContext(literalRaw, "Outer$Inner", 0, false)
	if err != nil {
		t.Fatalf("literal filter failed: %v", err)
	}
	if !strings.Contains(literalFiltered, "Outer$Inner") || !strings.Contains(literalFiltered, "Frame.java:1") {
		t.Fatalf("literal filter with $ must match and preserve stack: %q", literalFiltered)
	}
	if _, err := filterClusterLogLinesWithContext(literalRaw, "[", 0, true); err == nil {
		t.Fatal("expected invalid regex to return error")
	}
}

func TestGetNodeLogsHandlerRecordsAuditWithoutRawLogDetails(t *testing.T) {
	ctx := context.Background()
	svc := setupK8sAppTestService(t, fake.NewSimpleClientset())
	now := time.Now()
	svc.hostProvider = &fakeLogDownloadHostProvider{
		hosts: map[uint]*HostInfo{
			10: {ID: 10, AgentID: "agent-10", LastHeartbeat: &now},
		},
	}
	sender := &recordingNodeLogSender{output: "ERROR token=raw-secret\n"}
	svc.agentSender = sender
	c := &Cluster{
		Name:           "bm-audit",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "3.1.0",
		InstallDir:     "/opt/seatunnel",
	}
	if err := svc.repo.Create(ctx, c); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if err := svc.repo.AddNode(ctx, &ClusterNode{ClusterID: c.ID, HostID: 10, Role: NodeRoleMasterWorker}); err != nil {
		t.Fatalf("add node: %v", err)
	}
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&audit.AuditLog{}); err != nil {
		t.Fatalf("migrate audit logs: %v", err)
	}
	auditRepo := audit.NewRepository(database)
	handler := NewHandler(svc, auditRepo)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 8, Username: "operator"})
		c.Next()
	})
	router.GET("/api/v1/clusters/:id/nodes/:nodeId/logs", handler.GetNodeLogs)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/nodes/1/logs?lines=10&filter=ERROR&context=2&file=gc.log", nil)
	request.Header.Set("X-STX-Client", "cli")
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("node logs failed: code=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "raw-secret") {
		t.Fatalf("response must redact log content: %s", recorder.Body.String())
	}
	logs, total, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{Action: "cluster.node.logs.read", IncludeAll: true})
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	if total != 1 || len(logs) != 1 {
		t.Fatalf("expected one audit row, total=%d len=%d", total, len(logs))
	}
	item := logs[0]
	if item.UserID == nil || *item.UserID != 8 || item.RiskLevel != "R0" || item.ResultStatus != "succeeded" || item.ClientType != "cli" {
		t.Fatalf("unexpected audit linkage: %+v", item)
	}
	for key := range item.Details {
		if key == "logs" || key == "log_content" || key == "raw_logs" {
			t.Fatalf("audit details must not contain raw log content: %#v", item.Details)
		}
	}
}

func TestFilterClusterLogLinesWithContextSupportsRegularExpressions(t *testing.T) {
	raw := "before\nWARN direct memory\nERROR OutOfDirectMemoryError\nafter\nother\nTerminated: Reason=OOMKilled\noutside\nfar\n"
	filtered, err := filterClusterLogLinesWithContext(raw, "OutOfDirectMemoryError|OOM", 1, true)
	if err != nil {
		t.Fatalf("filterClusterLogLinesWithContext regex: %v", err)
	}
	if !strings.Contains(filtered, "WARN direct memory") || !strings.Contains(filtered, "Terminated: Reason=OOMKilled") || strings.Contains(filtered, "far") {
		t.Fatalf("regex log filtering mismatch: %q", filtered)
	}
}

func TestSearchClusterNodeLogsRejectsMissingAndK8sAndInvalidMode(t *testing.T) {
	ctx := context.Background()
	svc := setupK8sAppTestService(t, fake.NewSimpleClientset())
	hostID := uint(1)
	k8sCluster := &Cluster{
		Name:      "k8s-search",
		InfraType: string(infra.TypeK8sSession),
		K8sHostID: &hostID,
		Config:    ClusterConfig{"kubernetes": map[string]interface{}{"host_id": 1, "namespace": "ns"}},
	}
	if err := svc.repo.Create(ctx, k8sCluster); err != nil {
		t.Fatalf("create k8s cluster: %v", err)
	}
	handler := NewHandler(svc, nil)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/clusters/:id/logs/search", handler.SearchClusterNodeLogs)
	router.GET("/api/v1/clusters/:id/nodes/:nodeId/logs", handler.GetNodeLogs)

	recMissing := httptest.NewRecorder()
	router.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/999/logs/search", nil))
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing cluster search, got %d body=%s", recMissing.Code, recMissing.Body.String())
	}

	recK8s := httptest.NewRecorder()
	router.ServeHTTP(recK8s, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/"+strconv.Itoa(int(k8sCluster.ID))+"/logs/search", nil))
	if recK8s.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for k8s cluster search, got %d body=%s", recK8s.Code, recK8s.Body.String())
	}

	recList := httptest.NewRecorder()
	router.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/v1/clusters/1/nodes/1/logs?mode=list", nil))
	if recList.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed mode=list, got %d body=%s", recList.Code, recList.Body.String())
	}
}
