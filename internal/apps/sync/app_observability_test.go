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
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

type panicRuntimeResolver struct {
	t *testing.T
}

func (p panicRuntimeResolver) ResolveEngineEndpoint(context.Context, uint, JSONMap) (*EngineEndpoint, error) {
	p.t.Fatalf("ResolveEngineEndpoint must not be called for K8s Application template or job")
	return nil, nil
}

func (p panicRuntimeResolver) ListEngineEndpoints(context.Context, uint, JSONMap) ([]*EngineEndpoint, error) {
	p.t.Fatalf("ListEngineEndpoints must not be called for K8s Application template or job")
	return nil, nil
}

type multiClusterProvider struct {
	clusters map[uint]*clusterapp.Cluster
}

func (p *multiClusterProvider) Get(_ context.Context, id uint) (*clusterapp.Cluster, error) {
	if c, ok := p.clusters[id]; ok {
		return c, nil
	}
	return nil, clusterapp.ErrClusterNotFound
}

func (p *multiClusterProvider) RegisterEphemeralAppCluster(context.Context, *clusterapp.RegisterEphemeralAppClusterRequest) (*clusterapp.Cluster, error) {
	return nil, nil
}

func (p *multiClusterProvider) UpdateEphemeralAppClusterStatus(_ context.Context, id uint, status clusterapp.ClusterStatus, podName, podIP string, _ *time.Time) error {
	if c, ok := p.clusters[id]; ok {
		c.Status = status
		if meta := c.K8sApplicationInstanceInfo(); meta != nil {
			if podName != "" {
				meta.MasterPodName = podName
			}
			if podIP != "" {
				meta.MasterPodIP = podIP
			}
		}
	}
	return nil
}

func newAppTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&clusterapp.Cluster{},
		&clusterapp.ClusterNode{},
		&Task{},
		&TaskVersion{},
		&JobInstance{},
		&JobTable{},
		&TaskSchedulerBinding{},
		&GlobalVariable{},
		&EngineEventChannel{},
		&EngineEvent{},
		&SyncClusterReconcileLease{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func newAppTemplateCluster(id uint, accessMode k8s.AccessMode, httpPort int) *clusterapp.Cluster {
	return &clusterapp.Cluster{
		ID:             id,
		Name:           "app-tpl",
		ClusterCode:    "apptpl",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		Config: clusterapp.ClusterConfig{
			"kubernetes_application": map[string]interface{}{
				"host_id":          1,
				"namespace":        "app-ns",
				"access_mode":      string(accessMode),
				"image":            "apache/seatunnel:3.1.0",
				"service_account":  "seatunnel-application",
				"master_http_port": httpPort,
				"java_proxy": map[string]interface{}{
					"mode": "managed",
					"port": 18080,
				},
			},
		},
	}
}

func newAppInstanceCluster(id, parentID uint, appID string, status clusterapp.ClusterStatus, accessMode k8s.AccessMode, podName, podIP string) *clusterapp.Cluster {
	pid := parentID
	return &clusterapp.Cluster{
		ID:              id,
		Name:            appID,
		ClusterCode:     appID,
		DeploymentMode:  clusterapp.DeploymentModeSeparated,
		Version:         "3.1.0",
		Status:          status,
		InfraType:       string(infra.TypeK8sAppInstance),
		AutoRegistered:  true,
		ParentClusterID: &pid,
		Config: clusterapp.ClusterConfig{
			"kubernetes_application_instance": map[string]interface{}{
				"application_id":   appID,
				"namespace":        "app-ns",
				"host_id":          1,
				"access_mode":      string(accessMode),
				"master_http_port": 8080,
				"master_pod_name":  podName,
				"master_pod_ip":    podIP,
				"template_id":      parentID,
			},
		},
	}
}

func TestResolveJobRuntimeEndpoints_ApplicationInClusterAndExternal(t *testing.T) {
	ctx := context.Background()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer apiServer.Close()

	cs := fake.NewSimpleClientset()
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: apiServer.URL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	inTpl := newAppTemplateCluster(18, k8s.AccessModeInCluster, 8080)
	extTpl := newAppTemplateCluster(19, k8s.AccessModeExternal, 8080)
	disabledTpl := newAppTemplateCluster(20, k8s.AccessModeExternal, 0)

	svc := &Service{}
	svc.SetK8sClientManager(k8sMgr)
	svc.SetRuntimeResolver(panicRuntimeResolver{t: t})
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{
		18: inTpl,
		19: extTpl,
		20: disabledTpl,
	}})

	inJob := &JobInstance{
		ID:          1,
		ClusterID:   18,
		EngineJobID: "5001",
		SubmitSpec: JSONMap{
			"cluster_id":              18,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-in-1",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{
			"master_pod_name": "app-in-1-master",
			"master_pod_ip":   "10.244.0.15",
		},
	}
	inEps := svc.resolveJobRuntimeEndpoints(ctx, inJob)
	if len(inEps) != 1 || inEps[0].BaseURL != "http://10.244.0.15:8080" || inEps[0].APIMode != "v2" {
		t.Fatalf("unexpected in_cluster endpoint: %+v", inEps)
	}

	extJob := &JobInstance{
		ID:          2,
		ClusterID:   19,
		EngineJobID: "5002",
		SubmitSpec: JSONMap{
			"cluster_id":              19,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-ext-1",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{
			"master_pod_name": "app-ext-1-master",
			"master_pod_ip":   "10.244.0.25",
		},
	}
	extEps := svc.resolveJobRuntimeEndpoints(ctx, extJob)
	if len(extEps) != 0 {
		t.Fatalf("external mode must never construct pods/proxy endpoint, got %+v", extEps)
	}

	finishedInJob := &JobInstance{
		ID:          4,
		ClusterID:   18,
		EngineJobID: "5004",
		Status:      JobStatusSuccess,
		SubmitSpec: JSONMap{
			"cluster_id":              18,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-in-done",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{
			"master_pod_name": "app-in-done-master",
			"master_pod_ip":   "10.244.0.16",
		},
	}
	if eps := svc.resolveJobRuntimeEndpoints(ctx, finishedInJob); len(eps) != 0 {
		t.Fatalf("finished K8s Application job must return empty endpoints, got %+v", eps)
	}

	disabledJob := &JobInstance{
		ID:          3,
		ClusterID:   20,
		EngineJobID: "5003",
		SubmitSpec: JSONMap{
			"cluster_id":              20,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-off-1",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{"master_pod_name": "app-off-1-master"},
	}
	if eps := svc.resolveJobRuntimeEndpoints(ctx, disabledJob); len(eps) != 0 {
		t.Fatalf("expected nil endpoints when master_http_port=0, got %+v", eps)
	}
}

func TestK8sApplicationExternalNoPodProxyAndGracefulObservability(t *testing.T) {
	originalObs := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = originalObs })
	config.Config.Observability.Enabled = true

	ctx := context.Background()
	db := newAppTestDB(t)

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/proxy") || strings.Contains(r.URL.RawPath, "/proxy") {
			t.Fatalf("external mode must never request pods/proxy, got %s %s", r.Method, r.URL.Path)
		}
		http.NotFound(w, r)
	}))
	defer apiServer.Close()

	cs := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-stream-ext-1",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "app-stream-ext-1"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-stream-ext-1-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-stream-ext-1",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.244.9.10",
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
	)
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: apiServer.URL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 8080)
	eph := newAppInstanceCluster(24, 18, "app-stream-ext-1", clusterapp.ClusterStatusRunning, k8s.AccessModeExternal, "app-stream-ext-1-master", "10.244.9.10")
	provider := &multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl, 24: eph}}

	engineClient := NewSeaTunnelEngineClient()
	svc := NewService(NewRepository(db))
	svc.SetEngineClient(engineClient)
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(provider)
	svc.SetRuntimeResolver(panicRuntimeResolver{t: t})
	svc.SetClusterVersionProvider(fixedClusterVersionProvider{version: "3.1.0"})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, engineClient))

	now := time.Now().UTC()
	job := &JobInstance{
		TaskID:        10,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "7001",
		EngineJobID:   "7001",
		Status:        JobStatusPending,
		StartedAt:     &now,
		SubmitSpec: JSONMap{
			"cluster_id":                   18,
			"engine_version":               "3.1.0",
			submitSpecAppBackendKey:        appBackendNameK8s,
			submitSpecAppIDKey:             "app-stream-ext-1",
			submitSpecAppNamespaceKey:      "app-ns",
			submitSpecEphemeralClusterID:   24,
			submitSpecAppAccessModeKey:     string(k8s.AccessModeExternal),
			submitSpecAppMasterHTTPPortKey: 8080,
			"observability": map[string]any{
				"injected": true,
				"reason":   observabilityReasonInjected,
			},
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	if err := svc.reconcileApplicationClusterJobs(ctx, 18, []*JobInstance{job}); err != nil {
		t.Fatalf("reconcileApplicationClusterJobs: %v", err)
	}
	reloaded, err := svc.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if reloaded.Status != JobStatusRunning {
		t.Fatalf("expected running status from K8s reconcile, got %s", reloaded.Status)
	}
	if stringValue(reloaded.ResultPreview, "master_pod_name") != "app-stream-ext-1-master" {
		t.Fatalf("expected master_pod_name preserved, got %+v", reloaded.ResultPreview)
	}

	cpSnap, err := svc.GetJobCheckpointSnapshot(ctx, reloaded.ID, nil, 10, "")
	if err != nil {
		t.Fatalf("external GetJobCheckpointSnapshot must degrade without error, got: %v", err)
	}
	if cpSnap.Available || cpSnap.EmptyReason != "checkpoint_endpoint_unreachable" || strings.TrimSpace(cpSnap.Message) == "" {
		t.Fatalf("expected graceful unavailable checkpoint snapshot, got %+v", cpSnap)
	}
	if strings.Contains(cpSnap.Message, "pods/proxy") || strings.Contains(cpSnap.Message, "status=403") {
		t.Fatalf("checkpoint message must not expose raw proxy/403 details, got %q", cpSnap.Message)
	}

	enSnap, err := svc.GetJobCheckpointSnapshot(locale.WithLocale(ctx, locale.EN), reloaded.ID, nil, 10, "")
	if err != nil || enSnap.Available || !strings.Contains(strings.ToLower(enSnap.Message), "external") {
		t.Fatalf("expected english unavailable message for EN locale, err=%v snap=%+v", err, enSnap)
	}

	gin.SetMode(gin.TestMode)
	handler := NewHandler(svc)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true})
		c.Next()
	})
	router.GET("/api/v1/sync/jobs/:id/checkpoint", handler.GetJobCheckpointSnapshot)
	httpResp := httptest.NewRecorder()
	router.ServeHTTP(httpResp, httptest.NewRequest(http.MethodGet, "/api/v1/sync/jobs/"+strconv.FormatUint(uint64(reloaded.ID), 10)+"/checkpoint", nil))
	if httpResp.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for external checkpoint snapshot, got %d body=%s", httpResp.Code, httpResp.Body.String())
	}
	var decoded CheckpointSnapshotResponse
	if err := json.Unmarshal(httpResp.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode checkpoint response: %v", err)
	}
	if decoded.ErrorMsg != "" || decoded.Data == nil || decoded.Data.Available || decoded.Data.EmptyReason != "checkpoint_endpoint_unreachable" {
		t.Fatalf("unexpected HTTP checkpoint response: %+v", decoded)
	}

	rtRes, err := svc.getJobRealtime(ctx, reloaded, realtimeDefaultWindowMs)
	if err != nil {
		t.Fatalf("getJobRealtime: %v", err)
	}
	if rtRes.Available || rtRes.Reason != RealtimeReasonMasterUnreachable || rtRes.WebUIPath != "" {
		t.Fatalf("expected external realtime unavailable without WebUIPath, got %+v", rtRes)
	}

	svc.collectJobObservabilityMetrics(ctx)

	if _, err := svc.CancelJob(ctx, reloaded.ID, true); !errors.Is(err, ErrApplicationSavepointUnavailable) {
		t.Fatalf("expected ErrApplicationSavepointUnavailable for external stop-with-savepoint, got %v", err)
	}
}

func TestK8sApplicationInClusterObservabilityAndGracefulDegradation(t *testing.T) {
	originalObs := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = originalObs })
	config.Config.Observability.Enabled = true

	ctx := context.Background()
	db := newAppTestDB(t)

	var sawJobInfo, sawCheckpoint, sawRealtimeJobs, sawRealtimeVertices, sawRealtimeEdges bool
	podServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/job-info/7001":
			sawJobInfo = true
			_ = json.NewEncoder(w).Encode(EngineJobInfo{
				JobID:     "7001",
				JobName:   "app-stream-job",
				JobStatus: "RUNNING",
				Metrics: map[string]interface{}{
					"SourceReceivedCount": "1200",
					"SourceReceivedBytes": "48000",
					"SinkWriteCount":      "1200",
					"SinkWriteBytes":      "48000",
					"SinkCommittedCount":  "1200",
					"SourceReceivedQPS":   "120.5",
					"SinkWriteQPS":        "120.5",
				},
			})
		case "/jobs/checkpoints/7001":
			sawCheckpoint = true
			_ = json.NewEncoder(w).Encode(EngineCheckpointOverview{
				JobID: "7001",
				Pipelines: []*EngineCheckpointPipeline{{
					PipelineID: 1,
					Counts:     map[string]int64{"COMPLETED": 3, "FAILED": 0},
					LatestCompleted: &EngineCheckpoint{
						CheckpointID:       3,
						CompletedTimestamp: time.Now().UnixMilli(),
						DurationMillis:     350,
					},
				}},
			})
		case "/jobs/checkpoints/history/7001":
			_ = json.NewEncoder(w).Encode([]*EngineCheckpointRecord{})
		case "/metrics/realtime/jobs":
			sawRealtimeJobs = true
			_ = json.NewEncoder(w).Encode(EngineRealtimeJobs{Jobs: []EngineRealtimeJobMeta{}})
		case "/metrics/realtime/jobs/7001/vertices":
			sawRealtimeVertices = true
			enabled := true
			_ = json.NewEncoder(w).Encode(EngineRealtimeSeries{
				Enabled:  &enabled,
				BucketMs: 5000,
				Vertices: []EngineRealtimeVertex{{
					VertexID: 1,
					Points:   repeatPoint(3, map[string]any{"sourceReadRatio": 0.4}),
				}},
			})
		case "/metrics/realtime/jobs/7001/edges":
			sawRealtimeEdges = true
			enabled := true
			_ = json.NewEncoder(w).Encode(EngineRealtimeSeries{
				Enabled:  &enabled,
				BucketMs: 5000,
				Edges:    []EngineRealtimeEdge{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer podServer.Close()

	parsedPodURL, err := url.Parse(podServer.URL)
	if err != nil {
		t.Fatalf("parse podServer URL: %v", err)
	}
	podHost, podPortStr, err := net.SplitHostPort(parsedPodURL.Host)
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	podPort, err := strconv.Atoi(podPortStr)
	if err != nil {
		t.Fatalf("parse pod port: %v", err)
	}

	cs := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-stream-1",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "app-stream-1"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-stream-1-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-stream-1",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: podHost,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
	)
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeInCluster, podPort)
	eph := newAppInstanceCluster(24, 18, "app-stream-1", clusterapp.ClusterStatusRunning, k8s.AccessModeInCluster, "app-stream-1-master", podHost)
	provider := &multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl, 24: eph}}

	engineClient := NewSeaTunnelEngineClient()
	svc := NewService(NewRepository(db))
	svc.SetEngineClient(engineClient)
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(provider)
	svc.SetRuntimeResolver(panicRuntimeResolver{t: t})
	svc.SetClusterVersionProvider(fixedClusterVersionProvider{version: "3.1.0"})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, engineClient))

	now := time.Now().UTC()
	job := &JobInstance{
		TaskID:        10,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "7001",
		EngineJobID:   "7001",
		Status:        JobStatusPending,
		StartedAt:     &now,
		SubmitSpec: JSONMap{
			"cluster_id":                   18,
			"engine_version":               "3.1.0",
			submitSpecAppBackendKey:        appBackendNameK8s,
			submitSpecAppIDKey:             "app-stream-1",
			submitSpecAppNamespaceKey:      "app-ns",
			submitSpecEphemeralClusterID:   24,
			submitSpecAppAccessModeKey:     string(k8s.AccessModeInCluster),
			submitSpecAppMasterHTTPPortKey: podPort,
			"observability": map[string]any{
				"injected": true,
				"reason":   observabilityReasonInjected,
			},
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	if err := svc.reconcileApplicationClusterJobs(ctx, 18, []*JobInstance{job}); err != nil {
		t.Fatalf("reconcileApplicationClusterJobs: %v", err)
	}
	if !sawJobInfo {
		t.Fatal("expected in_cluster mode ReconcileBatch to fetch /job-info directly from Master Pod IP")
	}

	reloaded, err := svc.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if reloaded.Status != JobStatusRunning {
		t.Fatalf("expected running status, got %s", reloaded.Status)
	}
	if stringValue(reloaded.ResultPreview, "master_pod_name") != "app-stream-1-master" {
		t.Fatalf("expected master_pod_name preserved alongside EngineJobInfo, got %+v", reloaded.ResultPreview)
	}
	if latestMetricsBlockFromPreview(reloaded.ResultPreview) == "" {
		t.Fatalf("expected stx_metrics_log recorded in result_preview, got %+v", reloaded.ResultPreview)
	}

	families, err := getJobPrometheusExporter().reg.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	foundWriteRows := false
	for _, mf := range families {
		if mf.GetName() != "stx_job_sink_write_rows_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			labels := map[string]string{}
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if labels["cluster_id"] == "18" && m.GetCounter().GetValue() == 1200 {
				foundWriteRows = true
			}
		}
	}
	if !foundWriteRows {
		t.Fatal("expected stx_job_sink_write_rows_total{cluster_id=\"18\"} = 1200 to be exported")
	}

	cpSnap, err := svc.GetJobCheckpointSnapshot(ctx, reloaded.ID, nil, 10, "")
	if err != nil {
		t.Fatalf("GetJobCheckpointSnapshot: %v", err)
	}
	if !sawCheckpoint || !cpSnap.Available || cpSnap.Overview == nil || len(cpSnap.Overview.Pipelines) != 1 {
		t.Fatalf("expected available checkpoint overview via direct pod IP, saw=%v snap=%+v", sawCheckpoint, cpSnap)
	}

	rtRes, err := svc.getJobRealtime(ctx, reloaded, realtimeDefaultWindowMs)
	if err != nil {
		t.Fatalf("getJobRealtime: %v", err)
	}
	if !sawRealtimeJobs || !sawRealtimeVertices || !sawRealtimeEdges || !rtRes.Available {
		t.Fatalf("expected realtime available via direct pod IP, saw=(%v,%v,%v) res=%+v", sawRealtimeJobs, sawRealtimeVertices, sawRealtimeEdges, rtRes)
	}
	wantWebUI := "/api/v1/clusters/24/webui/#/jobs/7001"
	if rtRes.WebUIPath != wantWebUI {
		t.Fatalf("expected WebUIPath=%q pointing to ephemeral cluster, got %q", wantWebUI, rtRes.WebUIPath)
	}

	podServer.Close()
	refusedSnap, err := svc.GetJobCheckpointSnapshot(ctx, reloaded.ID, nil, 10, "")
	if err != nil {
		t.Fatalf("expected connection refused to degrade gracefully, got error: %v", err)
	}
	if refusedSnap.Available || refusedSnap.EmptyReason != "checkpoint_endpoint_unreachable" || strings.TrimSpace(refusedSnap.Message) == "" {
		t.Fatalf("expected unavailable checkpoint snapshot on connection refused, got %+v", refusedSnap)
	}
	if strings.Contains(strings.ToLower(refusedSnap.Message), "connection refused") {
		t.Fatalf("checkpoint message should stay friendly without raw dial error, got %q", refusedSnap.Message)
	}

	forbiddenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"pods \"http:app:8080\" is forbidden"}`))
	}))
	defer forbiddenServer.Close()
	parsedForbiddenURL, _ := url.Parse(forbiddenServer.URL)
	fHost, fPortStr, _ := net.SplitHostPort(parsedForbiddenURL.Host)
	fPort, _ := strconv.Atoi(fPortStr)
	reloaded.SubmitSpec[submitSpecAppMasterHTTPPortKey] = fPort
	reloaded.ResultPreview["master_pod_ip"] = fHost
	if err := svc.repo.UpdateJobInstance(ctx, reloaded); err != nil {
		t.Fatalf("update job for 403 test: %v", err)
	}
	forbiddenSnap, err := svc.GetJobCheckpointSnapshot(ctx, reloaded.ID, nil, 10, "")
	if err != nil {
		t.Fatalf("expected HTTP 403 to degrade gracefully, got error: %v", err)
	}
	if forbiddenSnap.Available || forbiddenSnap.EmptyReason != "checkpoint_endpoint_unreachable" {
		t.Fatalf("expected unavailable checkpoint snapshot on 403, got %+v", forbiddenSnap)
	}
	if strings.Contains(forbiddenSnap.Message, `"kind":"Status"`) || strings.Contains(forbiddenSnap.Message, "pods/proxy") {
		t.Fatalf("checkpoint message must not leak raw K8s 403 JSON, got %q", forbiddenSnap.Message)
	}

	gin.SetMode(gin.TestMode)
	inHandler := NewHandler(svc)
	inRouter := gin.New()
	inRouter.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true})
		c.Next()
	})
	inRouter.GET("/api/v1/sync/jobs/:id/checkpoint", inHandler.GetJobCheckpointSnapshot)
	forbiddenHTTPResp := httptest.NewRecorder()
	inRouter.ServeHTTP(forbiddenHTTPResp, httptest.NewRequest(http.MethodGet, "/api/v1/sync/jobs/"+strconv.FormatUint(uint64(reloaded.ID), 10)+"/checkpoint", nil))
	if forbiddenHTTPResp.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 when in_cluster checkpoint endpoint returns 403, got %d body=%s", forbiddenHTTPResp.Code, forbiddenHTTPResp.Body.String())
	}
	var forbiddenDecoded CheckpointSnapshotResponse
	if err := json.Unmarshal(forbiddenHTTPResp.Body.Bytes(), &forbiddenDecoded); err != nil {
		t.Fatalf("decode 403 checkpoint response: %v", err)
	}
	if forbiddenDecoded.ErrorMsg != "" || forbiddenDecoded.Data == nil || forbiddenDecoded.Data.Available || forbiddenDecoded.Data.EmptyReason != "checkpoint_endpoint_unreachable" {
		t.Fatalf("unexpected HTTP 403 degraded checkpoint response: %+v", forbiddenDecoded)
	}

	eph.Status = clusterapp.ClusterStatusStopped
	reloaded.Status = JobStatusSuccess
	if err := svc.repo.UpdateJobInstance(ctx, reloaded); err != nil {
		t.Fatalf("update job to finished: %v", err)
	}
	finishedSnap, err := svc.GetJobCheckpointSnapshot(ctx, reloaded.ID, nil, 10, "")
	if err != nil {
		t.Fatalf("GetJobCheckpointSnapshot finished: %v", err)
	}
	if finishedSnap.Available || finishedSnap.EmptyReason != "checkpoint_job_finished" || strings.TrimSpace(finishedSnap.Message) == "" {
		t.Fatalf("expected checkpoint_job_finished for finished app job, got %+v", finishedSnap)
	}
	stoppedRes, err := svc.getJobRealtime(ctx, reloaded, realtimeDefaultWindowMs)
	if err != nil {
		t.Fatalf("getJobRealtime stopped: %v", err)
	}
	if stoppedRes.WebUIPath != "" {
		t.Fatalf("expected empty WebUIPath for finished app job, got %q", stoppedRes.WebUIPath)
	}

	noEphJob := &JobInstance{
		ID:          99,
		ClusterID:   18,
		EngineJobID: "7099",
		Status:      JobStatusRunning,
		SubmitSpec: JSONMap{
			"cluster_id":            18,
			submitSpecAppBackendKey: appBackendNameK8s,
			submitSpecAppIDKey:      "app-no-eph",
		},
	}
	if path := svc.resolveJobWebUIPath(ctx, noEphJob, 18, "7099"); path != "" {
		t.Fatalf("expected empty WebUIPath when ephemeral cluster missing, got %q", path)
	}
	getJobPrometheusExporter().deleteJob(reloaded)
}

func TestExtractApplicationFailureSummaryAndReconcileBackoffFallback(t *testing.T) {
	cases := []struct {
		name string
		logs string
		want string
	}{
		{
			name: "assert connector exception",
			logs: strings.Join([]string{
				"2026-11-28 09:45:00 INFO [JobMaster] - Starting job",
				"2026-11-28 09:45:05 ERROR [JobMaster] - Job failed with exception:",
				"org.apache.seatunnel.engine.common.exception.SeaTunnelEngineException: Job failed",
				"\tat org.apache.seatunnel.engine.server.master.JobMaster.run(JobMaster.java:100)",
				"Caused by: org.apache.seatunnel.connectors.seatunnel.assertion.exception.AssertConnectorException: ErrorCode:[ASSERT-01], ErrorDescription:[Row count check failed] - actual 5 < min 9999",
				"\tat org.apache.seatunnel.connectors.seatunnel.assertion.excecutor.AssertExecutor.fail(AssertExecutor.java:88)",
			}, "\n"),
			want: "AssertConnectorException",
		},
		{
			name: "option validation exception",
			logs: "2026-11-28 09:45:01 ERROR [Main] - org.apache.seatunnel.api.configuration.util.OptionValidationException: ErrorCode:[API-02], ErrorDescription:[Option item validate failed] - int.min must be <= int.max",
			want: "OptionValidationException",
		},
		{
			name: "rbac pods forbidden",
			logs: `io.fabric8.kubernetes.client.KubernetesClientException: Failure executing: POST at: https://10.96.0.1:443/api/v1/namespaces/ns/pods. Message: pods is forbidden: User "system:serviceaccount:ns:stx-manager" cannot create resource "pods" in API group "" in the namespace "ns".`,
			want: "pods is forbidden",
		},
		{
			name: "info only returns empty",
			logs: "2026-11-28 09:45:00 INFO [Main] - Shutting down cleanly",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractApplicationFailureSummary(tc.logs)
			if tc.want == "" {
				if got != "" {
					t.Fatalf("expected empty summary, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected summary containing %q, got %q", tc.want, got)
			}
		})
	}

	ctx := context.Background()
	db := newAppTestDB(t)

	rawCS := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-fail-1",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "app-fail-1"},
			},
			Status: batchv1.JobStatus{
				Failed: 1,
				Conditions: []batchv1.JobCondition{{
					Type:    batchv1.JobFailed,
					Status:  corev1.ConditionTrue,
					Reason:  "BackoffLimitExceeded",
					Message: "Job has reached the specified backoff limit",
				}},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-fail-1-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-fail-1",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodFailed},
		},
	)
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return &podLogFakeClientset{
				Interface: rawCS,
				logs: map[string]string{
					"app-fail-1-master": "Caused by: org.apache.seatunnel.connectors.seatunnel.assertion.exception.AssertConnectorException: ErrorCode:[ASSERT-01], Row count 5 < 9999",
				},
			}, nil
		},
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 8080)
	eph := newAppInstanceCluster(23, 18, "app-fail-1", clusterapp.ClusterStatusRunning, k8s.AccessModeExternal, "app-fail-1-master", "10.0.0.9")
	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl, 23: eph}})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	type hookEvent struct {
		templateID  uint
		ephemeralID uint
		jobID       uint
		appID       string
	}
	hookCh := make(chan hookEvent, 2)
	svc.SetAppJobFailureHook(func(_ context.Context, templateClusterID, ephemeralClusterID, jobID uint, applicationID string) {
		hookCh <- hookEvent{templateClusterID, ephemeralClusterID, jobID, applicationID}
	})

	job := &JobInstance{
		TaskID:        11,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "8001",
		EngineJobID:   "8001",
		Status:        JobStatusRunning,
		SubmitSpec: JSONMap{
			"cluster_id":                 18,
			submitSpecAppBackendKey:      appBackendNameK8s,
			submitSpecAppIDKey:           "app-fail-1",
			submitSpecAppNamespaceKey:    "app-ns",
			submitSpecEphemeralClusterID: 23,
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	if err := svc.reconcileApplicationClusterJobs(ctx, 18, []*JobInstance{job}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	updated, err := svc.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if updated.Status != JobStatusFailed {
		t.Fatalf("expected failed status, got %s", updated.Status)
	}
	if !strings.Contains(updated.ErrorMessage, "AssertConnectorException") || strings.Contains(updated.ErrorMessage, "BackoffLimitExceeded") {
		t.Fatalf("expected extracted real exception instead of BackoffLimitExceeded, got %q", updated.ErrorMessage)
	}

	select {
	case ev := <-hookCh:
		if ev.templateID != 18 || ev.ephemeralID != 23 || ev.jobID != job.ID || ev.appID != "app-fail-1" {
			t.Fatalf("unexpected AppJobFailureHook payload: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for AppJobFailureHook")
	}

	if err := svc.reconcileApplicationClusterJobs(ctx, 18, []*JobInstance{updated}); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	select {
	case ev := <-hookCh:
		t.Fatalf("AppJobFailureHook must not fire twice for terminal job, got %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestPreviewTask_GatedByCapabilitiesOnK8sAppTemplate(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)
	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 8080)

	svc := NewService(NewRepository(db))
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl}})
	svc.SetRuntimeResolver(panicRuntimeResolver{t: t})

	folder, err := svc.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "app-folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := svc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "app-preview-task",
		ClusterID:     18,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	_, err = svc.PreviewTask(ctx, task.ID, 1, nil)
	if !errors.Is(err, ErrPreviewUnsupportedForCluster) {
		t.Fatalf("expected ErrPreviewUnsupportedForCluster, got %v", err)
	}
	h := NewHandler(svc)
	if code := h.getStatusCodeForError(err); code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 for ErrPreviewUnsupportedForCluster, got %d", code)
	}
}

func TestGetApplicationLogs_PaginationAndStrictWorkerRole(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	masterLog := strings.Join([]string{
		"2026-11-28 10:00:01 INFO  [Master] line-1-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"2026-11-28 10:00:02 INFO  [Master] line-2-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"2026-11-28 10:00:03 ERROR [Master] line-3-cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
	}, "\n") + "\n"

	rawCS := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-log-1-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-log-1",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.10"},
		},
	)
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return &podLogFakeClientset{
				Interface: rawCS,
				logs:      map[string]string{"app-log-1-master": masterLog},
			}, nil
		},
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 8080)
	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl}})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	job := &JobInstance{
		TaskID:        12,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "8101",
		EngineJobID:   "8101",
		Status:        JobStatusRunning,
		SubmitSpec: JSONMap{
			"cluster_id":              18,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-log-1",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	p1, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "0", 120, "", "", "master", "", 200)
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if p1.FileSize != int64(len(masterLog)) || p1.NextOffset == "" || p1.NextOffset == "0" {
		t.Fatalf("expected paginated master logs with next_offset and file_size, got %+v", p1)
	}
	if !strings.Contains(p1.Logs, "line-1-") || strings.Contains(p1.Logs, "line-3-") {
		t.Fatalf("page1 should only contain first chunk, got %q", p1.Logs)
	}

	p2, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, p1.NextOffset, 65536, "", "", "master", "", 200)
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if !strings.Contains(p2.Logs, "line-2-") || !strings.Contains(p2.Logs, "line-3-") || strings.Contains(p2.Logs, "line-1-") {
		t.Fatalf("page2 should contain only remaining lines, got %q", p2.Logs)
	}

	eofPage, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, p2.NextOffset, 65536, "", "", "master", "", 200)
	if err != nil {
		t.Fatalf("eof page: %v", err)
	}
	if eofPage.Logs != "" || eofPage.NextOffset != p2.NextOffset || eofPage.EmptyReason != "" {
		t.Fatalf("expected empty delta at EOF without logs_not_ready, got %+v", eofPage)
	}

	workerRes, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "0", 65536, "", "", "worker", "", 200)
	if err != nil {
		t.Fatalf("worker logs: %v", err)
	}
	if workerRes.Logs != "" || workerRes.EmptyReason != "no_worker_pods" || workerRes.Role != k8s.AppRoleWorker || workerRes.PodName != "" {
		t.Fatalf("expected strict empty no_worker_pods when worker pod absent, got %+v", workerRes)
	}
	if len(workerRes.Pods) != 1 || workerRes.Pods[0].Name != "app-log-1-master" {
		t.Fatalf("expected pod summaries preserved, got %+v", workerRes.Pods)
	}
}

func TestCancelJob_ClearsMemoryErrorUTCAndPreservesZeroDeleteCanceledState(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	rawCS := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-cancel-1",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "app-cancel-1"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
	)
	rawCS.PrependReactor("delete", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "jobs"}, "app-cancel-1", errors.New("zero-delete rbac"))
	})
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return rawCS, nil },
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 0)
	eph := newAppInstanceCluster(25, 18, "app-cancel-1", clusterapp.ClusterStatusRunning, k8s.AccessModeExternal, "app-cancel-1-master", "10.0.0.12")
	provider := &multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl, 25: eph}}

	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(provider)
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	hookFired := false
	svc.SetAppJobFailureHook(func(context.Context, uint, uint, uint, string) {
		hookFired = true
	})

	job := &JobInstance{
		TaskID:        13,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "8201",
		EngineJobID:   "8201",
		Status:        JobStatusRunning,
		SubmitSpec: JSONMap{
			"cluster_id":                 18,
			submitSpecAppBackendKey:      appBackendNameK8s,
			submitSpecAppIDKey:           "app-cancel-1",
			submitSpecAppNamespaceKey:    "app-ns",
			submitSpecEphemeralClusterID: 25,
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	if _, err := svc.CancelJob(ctx, job.ID, true); !errors.Is(err, ErrApplicationSavepointUnavailable) {
		t.Fatalf("expected ErrApplicationSavepointUnavailable when master_http_port=0, got %v", err)
	}
	afterFail, _ := svc.GetJob(ctx, job.ID)
	if afterFail.ErrorMessage != "cancel request failed" {
		t.Fatalf("expected cancel request failed after savepoint failure, got %q", afterFail.ErrorMessage)
	}

	canceled, err := svc.CancelJob(ctx, job.ID, false)
	if err != nil {
		t.Fatalf("CancelJob: %v", err)
	}
	if canceled.Status != JobStatusCanceled {
		t.Fatalf("expected canceled status, got %s", canceled.Status)
	}
	if canceled.ErrorMessage != "" {
		t.Fatalf("expected in-memory ErrorMessage cleared on successful cancel, got %q", canceled.ErrorMessage)
	}
	if canceled.FinishedAt == nil || canceled.FinishedAt.Location() != time.UTC {
		t.Fatalf("expected UTC FinishedAt, got %v", canceled.FinishedAt)
	}
	if eph.Status != clusterapp.ClusterStatusStopped {
		t.Fatalf("expected ephemeral cluster stopped, got %s", eph.Status)
	}

	k8sJob, err := rawCS.BatchV1().Jobs("app-ns").Get(ctx, "app-cancel-1", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get k8s job: %v", err)
	}
	if k8sJob.Annotations[k8sAppCanceledAnnotationKey] != "true" {
		t.Fatalf("expected canceled annotation on k8s job, got %+v", k8sJob.Annotations)
	}
	k8sJob.Status.Active = 0
	k8sJob.Status.Failed = 1
	k8sJob.Status.Conditions = []batchv1.JobCondition{{
		Type:    batchv1.JobFailed,
		Status:  corev1.ConditionTrue,
		Reason:  "DeadlineExceeded",
		Message: "Job was active longer than specified deadline",
	}}
	_, _ = rawCS.BatchV1().Jobs("app-ns").UpdateStatus(ctx, k8sJob, metav1.UpdateOptions{})

	cancellingJob := &JobInstance{
		TaskID:        13,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "8202",
		EngineJobID:   "8202",
		Status:        JobStatusCancelRequested,
		SubmitSpec: JSONMap{
			"cluster_id":                 18,
			submitSpecAppBackendKey:      appBackendNameK8s,
			submitSpecAppIDKey:           "app-cancel-1",
			submitSpecAppNamespaceKey:    "app-ns",
			submitSpecEphemeralClusterID: 25,
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, cancellingJob); err != nil {
		t.Fatalf("create cancelling job: %v", err)
	}

	if err := svc.reconcileApplicationClusterJobs(ctx, 18, []*JobInstance{cancellingJob}); err != nil {
		t.Fatalf("reconcile zero-delete deadline exceeded: %v", err)
	}
	reloaded, _ := svc.GetJob(ctx, cancellingJob.ID)
	if reloaded.Status != JobStatusCanceled || reloaded.ErrorMessage != "" {
		t.Fatalf("expected DeadlineExceeded on zero-delete canceled job to remain canceled with empty error, got status=%s err=%q", reloaded.Status, reloaded.ErrorMessage)
	}
	if eph.Status != clusterapp.ClusterStatusStopped {
		t.Fatalf("expected ephemeral cluster to stay stopped, got %s", eph.Status)
	}
	if hookFired {
		t.Fatal("AppJobFailureHook must not fire for zero-delete canceled job")
	}
}

func TestConfigToolResolverAndEventChannel_K8sApplicationCapabilities(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)
	clusterRepo := clusterapp.NewRepository(db)
	clusterSvc := clusterapp.NewService(clusterRepo, nil, nil)

	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return fake.NewSimpleClientset(), nil },
	)
	clusterSvc.SetK8sDependencies(k8sMgr, nil, nil)

	appTpl := &clusterapp.Cluster{
		Name:           "app-tpl-proxy",
		ClusterCode:    "apptplproxy",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		InfraType:      string(infra.TypeK8sAppTemplate),
		Config: clusterapp.ClusterConfig{
			"kubernetes_application": map[string]interface{}{
				"host_id":     1,
				"namespace":   "app-ns",
				"access_mode": "in_cluster",
				"image":       "apache/seatunnel:3.1.0",
				"java_proxy": map[string]interface{}{
					"mode": "managed",
					"port": 18080,
				},
			},
		},
	}
	if err := clusterRepo.Create(ctx, appTpl); err != nil {
		t.Fatalf("create app template: %v", err)
	}
	pid := appTpl.ID
	appInst := &clusterapp.Cluster{
		Name:            "app-run-1",
		ClusterCode:     "apprun1",
		DeploymentMode:  clusterapp.DeploymentModeSeparated,
		Version:         "3.1.0",
		InfraType:       string(infra.TypeK8sAppInstance),
		AutoRegistered:  true,
		ParentClusterID: &pid,
		Config: clusterapp.ClusterConfig{
			"kubernetes_application_instance": map[string]interface{}{
				"application_id": "app-run-1",
				"namespace":      "app-ns",
				"host_id":        1,
				"access_mode":    "in_cluster",
				"template_id":    appTpl.ID,
			},
		},
	}
	if err := clusterRepo.Create(ctx, appInst); err != nil {
		t.Fatalf("create app instance: %v", err)
	}

	resolver := NewDefaultConfigToolResolver(clusterSvc)
	tplEP, err := resolver.ResolveConfigToolEndpoint(ctx, appTpl.ID, nil)
	if err != nil {
		t.Fatalf("ResolveConfigToolEndpoint app template failed: %v", err)
	}
	wantURL := "http://stx-java-proxy-apptplproxy.app-ns.svc.cluster.local:18080"
	if tplEP.BaseURL != wantURL {
		t.Fatalf("app template proxy URL = %q, want %q", tplEP.BaseURL, wantURL)
	}
	instEP, err := resolver.ResolveConfigToolEndpoint(ctx, appInst.ID, nil)
	if err != nil {
		t.Fatalf("ResolveConfigToolEndpoint app instance failed: %v", err)
	}
	if instEP.BaseURL != wantURL {
		t.Fatalf("app instance must reuse parent template proxy URL = %q, want %q", instEP.BaseURL, wantURL)
	}

	svc := NewService(NewRepository(db))
	svc.SetApplicationClusterProvider(clusterSvc)
	svc.SetClusterVersionProvider(clusterSvc)
	svc.SetClusterK8sCallbackProvider(clusterSvc)

	chStatus, err := svc.GetEventChannel(ctx, appTpl.ID)
	if err != nil {
		t.Fatalf("GetEventChannel: %v", err)
	}
	if !chStatus.Supported || chStatus.UnsupportedReason != "" || !chStatus.IsKubernetes {
		t.Fatalf("expected supported k8s event channel status for app template, got %+v", chStatus)
	}

	origSecret := config.Config.App.SessionSecret
	origExtURL := config.Config.App.ExternalURL
	t.Cleanup(func() {
		config.Config.App.SessionSecret = origSecret
		config.Config.App.ExternalURL = origExtURL
	})
	config.Config.App.SessionSecret = "test-app-event-secret"
	config.Config.App.ExternalURL = "http://stx.example.com:17800"

	enabled := true
	cbURL := "http://stx.stx-system.svc.cluster.local:17800"
	updated, err := svc.UpdateEventChannelForActor(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, appTpl.ID, &UpdateEventChannelRequest{
		Enabled:        &enabled,
		STXCallbackURL: &cbURL,
	})
	if err != nil {
		t.Fatalf("UpdateEventChannelForActor on app template failed: %v", err)
	}
	if !updated.Enabled || !updated.TokenSet || updated.RestartRequired || updated.State != EventChannelStateWaitingEvents {
		t.Fatalf("unexpected enabled app template event channel status: %+v", updated)
	}
	wantEventURL := cbURL + "/api/v1/sync/engine-events/" + strconv.FormatUint(uint64(appTpl.ID), 10)
	if updated.URL != wantEventURL {
		t.Fatalf("app template event channel URL = %q, want %q", updated.URL, wantEventURL)
	}

	instStatus, err := svc.GetEventChannel(ctx, appInst.ID)
	if err != nil {
		t.Fatalf("GetEventChannel on app instance: %v", err)
	}
	if instStatus.Supported || instStatus.UnsupportedReason != "unsupported_infra_type" || strings.TrimSpace(instStatus.Message) == "" {
		t.Fatalf("expected unsupported event channel status for ephemeral app instance, got %+v", instStatus)
	}
	_, err = svc.UpdateEventChannelForActor(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, appInst.ID, &UpdateEventChannelRequest{Enabled: &enabled})
	if !errors.Is(err, ErrEventChannelUnsupportedInfra) {
		t.Fatalf("expected ErrEventChannelUnsupportedInfra for ephemeral app instance, got %v", err)
	}
	h := NewHandler(svc)
	if code := h.getStatusCodeForError(err); code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 for ErrEventChannelUnsupportedInfra, got %d", code)
	}
}

func TestSubmitApplicationTaskInstance_InjectsObservabilityForStreaming(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
		j.UID = types.UID("uid-" + j.Name)
		return false, j, nil
	})
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	clusterRepo := clusterapp.NewRepository(db)
	clusterSvc := clusterapp.NewService(clusterRepo, nil, &clusterapp.ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	clusterSvc.SetK8sDependencies(k8sMgr, func(string) ([]byte, error) { return []byte("jar"), nil }, func(context.Context, uint) (bool, error) { return true, nil })
	tplRes, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:           "app-stream-tpl",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.0",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create app template: %v", err)
	}

	svc := NewService(NewRepository(db))
	svc.SetApplicationClusterProvider(clusterSvc)
	svc.SetClusterVersionProvider(clusterSvc)
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	folder, err := svc.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "stream-folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := svc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "cdc-app-stream",
		ClusterID:     tplRes.Cluster.ID,
		Mode:          string(TaskModeStreaming),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = STREAMING }\nsource { FakeSource {} }\nsink { Console {} }\n",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, _, err := svc.PublishTask(ctx, task.ID, "v1", 1); err != nil {
		t.Fatalf("publish: %v", err)
	}

	job, err := svc.SubmitTask(ctx, task.ID, 1, nil)
	if err != nil {
		t.Fatalf("SubmitTask: %v", err)
	}
	if !jobHasEngineObservability(job) {
		t.Fatalf("expected streaming K8s App job to have engine observability injected, spec=%+v", job.SubmitSpec["observability"])
	}
	if !strings.Contains(stringValue(job.SubmitSpec, "submitted_content"), "observability") {
		t.Fatalf("expected submitted_content to carry observability block, got %q", stringValue(job.SubmitSpec, "submitted_content"))
	}
}
