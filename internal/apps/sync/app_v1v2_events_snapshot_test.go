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
	"fmt"
	"io"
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

func splitTestServerHostPort(t *testing.T, serverURL string) (string, int) {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse url %q: %v", serverURL, err)
	}
	host, portStr, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split host port %q: %v", parsed.Host, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parse port %q: %v", portStr, err)
	}
	return host, port
}

func newVersionedAppTemplateCluster(id uint, version string, accessMode k8s.AccessMode, httpPort *int, masterPort int, enableRestV1 bool) *clusterapp.Cluster {
	appCfg := map[string]interface{}{
		"host_id":                  1,
		"namespace":                "app-ns",
		"access_mode":              string(accessMode),
		"version":                  version,
		"image":                    "apache/seatunnel:" + version,
		"service_account":          "seatunnel-application",
		"master_port":              masterPort,
		"enable_hazelcast_rest_v1": enableRestV1,
		"java_proxy": map[string]interface{}{
			"mode": "disabled",
		},
	}
	if httpPort != nil {
		appCfg["master_http_port"] = *httpPort
	}
	return &clusterapp.Cluster{
		ID:             id,
		Name:           fmt.Sprintf("app-tpl-%d", id),
		ClusterCode:    fmt.Sprintf("apptpl%d", id),
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        version,
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		Config: clusterapp.ClusterConfig{
			"kubernetes_application": appCfg,
		},
	}
}

func TestAppMasterEndpointResolution_V2ToV1AutoFallbackAndRBAC(t *testing.T) {
	ctx := context.Background()

	v2Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/overview" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"projectVersion":"3.2.0"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer v2Server.Close()
	v2Host, v2Port := splitTestServerHostPort(t, v2Server.URL)

	v1Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hazelcast/rest/maps/overview" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"projectVersion":"3.1.0"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer v1Server.Close()
	v1Host, v1Port := splitTestServerHostPort(t, v1Server.URL)

	closedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	closedHost, closedPort := splitTestServerHostPort(t, closedServer.URL)
	closedServer.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("K8s API pods/proxy must never be called, got %s %s", r.Method, r.URL.Path)
	}))
	defer apiServer.Close()

	cs := fake.NewSimpleClientset()
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: apiServer.URL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	zero := 0
	tpl320V2 := newVersionedAppTemplateCluster(101, "3.2.0", k8s.AccessModeInCluster, &v2Port, v1Port, false)
	tpl320Fallback := newVersionedAppTemplateCluster(102, "3.2.0", k8s.AccessModeInCluster, &closedPort, v1Port, false)
	tpl310RestV1Flag := newVersionedAppTemplateCluster(103, "3.1.0", k8s.AccessModeInCluster, &zero, v1Port, true)
	tpl310ProbeV1 := newVersionedAppTemplateCluster(104, "3.1.0", k8s.AccessModeInCluster, nil, v1Port, false)
	tpl310Unreachable := newVersionedAppTemplateCluster(105, "3.1.0", k8s.AccessModeInCluster, nil, closedPort, false)
	tplExt := newVersionedAppTemplateCluster(106, "3.2.0", k8s.AccessModeExternal, &v2Port, v1Port, true)

	svc := &Service{}
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{
		101: tpl320V2,
		102: tpl320Fallback,
		103: tpl310RestV1Flag,
		104: tpl310ProbeV1,
		105: tpl310Unreachable,
		106: tplExt,
	}})

	makeJob := func(id, clusterID uint, appID, podIP string) *JobInstance {
		return &JobInstance{
			ID:          id,
			ClusterID:   clusterID,
			EngineJobID: strconv.FormatUint(uint64(9000+id), 10),
			Status:      JobStatusRunning,
			SubmitSpec: JSONMap{
				"cluster_id":              clusterID,
				submitSpecAppBackendKey:   appBackendNameK8s,
				submitSpecAppIDKey:        appID,
				submitSpecAppNamespaceKey: "app-ns",
			},
			ResultPreview: JSONMap{
				"master_pod_name": appID + "-master",
				"master_pod_ip":   podIP,
			},
		}
	}

	ep320 := svc.resolveJobRuntimeEndpoint(ctx, makeJob(1, 101, "app-320-v2", v2Host))
	if ep320 == nil || ep320.APIMode != "v2" || ep320.BaseURL != fmt.Sprintf("http://%s:%d", v2Host, v2Port) {
		t.Fatalf("expected 3.2.0 V2 endpoint, got %+v", ep320)
	}

	epFallback := svc.resolveJobRuntimeEndpoint(ctx, makeJob(2, 102, "app-320-fallback", v1Host))
	if epFallback == nil || epFallback.APIMode != "v1" || epFallback.LegacyURL != fmt.Sprintf("http://%s:%d", v1Host, v1Port) {
		t.Fatalf("expected 3.2.0 V2-unreachable fallback to V1, got %+v", epFallback)
	}

	ep310Flag := svc.resolveJobRuntimeEndpoint(ctx, makeJob(3, 103, "app-310-flag", v1Host))
	if ep310Flag == nil || ep310Flag.APIMode != "v1" || ep310Flag.LegacyURL != fmt.Sprintf("http://%s:%d", v1Host, v1Port) {
		t.Fatalf("expected 3.1.0 EnableHazelcastRestV1=true to select V1, got %+v", ep310Flag)
	}

	ep310Probe := svc.resolveJobRuntimeEndpoint(ctx, makeJob(4, 104, "app-310-probe", v1Host))
	if ep310Probe == nil || ep310Probe.APIMode != "v1" || ep310Probe.LegacyURL != fmt.Sprintf("http://%s:%d", v1Host, v1Port) {
		t.Fatalf("expected 3.1.0 overview probe 200 to select V1, got %+v", ep310Probe)
	}

	if epDead := svc.resolveJobRuntimeEndpoint(ctx, makeJob(5, 105, "app-310-dead", closedHost)); epDead != nil {
		t.Fatalf("expected nil when 3.1.0 has neither V2 nor reachable V1, got %+v", epDead)
	}

	if epExt := svc.resolveJobRuntimeEndpoint(ctx, makeJob(6, 106, "app-ext", v2Host)); epExt != nil {
		t.Fatalf("external access mode must always return nil without pods/proxy, got %+v", epExt)
	}
}

func TestAppJobV1Mode_JobInfoStopSavepointPrometheusAndGracefulDegradation(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	var sawV1Overview, sawV1JobInfo, sawV1StopSavepoint, sawV1Prom bool
	v1Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hazelcast/rest/maps/overview":
			sawV1Overview = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"projectVersion":"3.1.0"}`))
		case "/hazelcast/rest/maps/job-info/9101":
			sawV1JobInfo = true
			_ = json.NewEncoder(w).Encode(EngineJobInfo{
				JobID:     "9101",
				JobName:   "app-v1-stream",
				JobStatus: "RUNNING",
				JobDag: map[string]interface{}{
					"vertexInfoMap": []interface{}{
						map[string]interface{}{"vertexId": 1, "type": "SOURCE", "vertexName": "FakeSource"},
						map[string]interface{}{"vertexId": 2, "type": "SINK", "vertexName": "Console"},
					},
				},
				Metrics: map[string]interface{}{
					"SourceReceivedCount": "880",
					"SinkWriteCount":      "880",
					"SinkWriteQPS":        "88.0",
				},
			})
		case "/hazelcast/rest/maps/stop-job":
			if r.Method != http.MethodPost {
				t.Fatalf("expected POST on stop-job, got %s", r.Method)
			}
			body, _ := io.ReadAll(r.Body)
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatalf("decode v1 stop-job json body: %v (raw=%q)", err, string(body))
			}
			if payload["jobId"] != "9101" || payload["isStopWithSavePoint"] != true || r.URL.Query().Get("jobId") != "9101" {
				t.Fatalf("unexpected v1 stop-job request: query=%q payload=%+v", r.URL.RawQuery, payload)
			}
			sawV1StopSavepoint = true
			w.WriteHeader(http.StatusOK)
		case "/hazelcast/rest/instance/metrics":
			sawV1Prom = true
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = w.Write([]byte("seatunnel_job_count 1\n"))
		case "/jobs/checkpoints/9101", "/metrics/realtime/jobs":
			t.Fatalf("V1 mode must never call V2-only endpoint %s", r.URL.Path)
		default:
			http.NotFound(w, r)
		}
	}))
	defer v1Server.Close()
	v1Host, v1Port := splitTestServerHostPort(t, v1Server.URL)

	closedV2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	_, closedV2Port := splitTestServerHostPort(t, closedV2.URL)
	closedV2.Close()

	cs := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-v1-run",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "app-v1-run"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-v1-run-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-v1-run",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: v1Host,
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

	tpl := newVersionedAppTemplateCluster(18, "3.1.0", k8s.AccessModeInCluster, &closedV2Port, v1Port, false)
	eph := newAppInstanceCluster(24, 18, "app-v1-run", clusterapp.ClusterStatusRunning, k8s.AccessModeInCluster, "app-v1-run-master", v1Host)
	provider := &multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl, 24: eph}}

	engineClient := NewSeaTunnelEngineClient()
	svc := NewService(NewRepository(db))
	svc.SetEngineClient(engineClient)
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(provider)
	svc.SetClusterVersionProvider(fixedClusterVersionProvider{version: "3.1.0"})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, engineClient))

	now := time.Now().UTC()
	job := &JobInstance{
		TaskID:        20,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "9101",
		EngineJobID:   "9101",
		Status:        JobStatusPending,
		StartedAt:     &now,
		SubmitSpec: JSONMap{
			"cluster_id":                   18,
			"engine_version":               "3.1.0",
			submitSpecAppBackendKey:        appBackendNameK8s,
			submitSpecAppIDKey:             "app-v1-run",
			submitSpecAppNamespaceKey:      "app-ns",
			submitSpecEphemeralClusterID:   24,
			submitSpecAppAccessModeKey:     string(k8s.AccessModeInCluster),
			submitSpecAppMasterHTTPPortKey: closedV2Port,
			submitSpecAppMasterPortKey:     v1Port,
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
	if !sawV1Overview || !sawV1JobInfo {
		t.Fatalf("expected V1 overview probe and V1 job-info, got overview=%v jobInfo=%v", sawV1Overview, sawV1JobInfo)
	}

	reloaded, err := svc.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if reloaded.Status != JobStatusRunning || mapValue(reloaded.ResultPreview, "metrics") == nil || mapValue(reloaded.ResultPreview, "job_dag") == nil {
		t.Fatalf("expected V1 job-info metrics and DAG persisted, got status=%s preview=%+v", reloaded.Status, reloaded.ResultPreview)
	}

	ep := svc.resolveJobRuntimeEndpoint(ctx, reloaded)
	if ep == nil || ep.APIMode != "v1" {
		t.Fatalf("expected resolved V1 endpoint, got %+v", ep)
	}
	promBody, err := engineClient.GetPrometheusMetrics(ctx, ep)
	if err != nil || !sawV1Prom || !strings.Contains(promBody, "seatunnel_job_count 1") {
		t.Fatalf("expected V1 Prometheus metrics from /hazelcast/rest/instance/metrics, err=%v saw=%v body=%q", err, sawV1Prom, promBody)
	}

	gin.SetMode(gin.TestMode)
	handler := NewHandler(svc)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true})
		c.Next()
	})
	router.GET("/api/v1/sync/jobs/:id/checkpoint", handler.GetJobCheckpointSnapshot)
	router.GET("/api/v1/sync/jobs/:id/realtime", handler.GetJobRealtime)

	cpRec := httptest.NewRecorder()
	router.ServeHTTP(cpRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/checkpoint", reloaded.ID), nil))
	if cpRec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for V1 checkpoint snapshot, got %d body=%s", cpRec.Code, cpRec.Body.String())
	}
	var cpResp CheckpointSnapshotResponse
	if err := json.Unmarshal(cpRec.Body.Bytes(), &cpResp); err != nil {
		t.Fatalf("decode checkpoint response: %v", err)
	}
	if cpResp.ErrorMsg != "" || cpResp.Data == nil || cpResp.Data.Available || cpResp.Data.EmptyReason != "checkpoint_v1_unsupported" || !strings.Contains(cpResp.Data.Message, "3.1.0 后续版本") || strings.Contains(cpResp.Data.Message, "3.2.0") {
		t.Fatalf("unexpected V1 checkpoint graceful response: %+v", cpResp)
	}

	cpEn, err := svc.GetJobCheckpointSnapshot(locale.WithLocale(ctx, locale.EN), reloaded.ID, nil, 10, "")
	if err != nil || cpEn.Available || !strings.Contains(cpEn.Message, "versions after 3.1.0") || strings.Contains(cpEn.Message, "3.2.0") || !strings.Contains(cpEn.Message, "REST V1") {
		t.Fatalf("unexpected EN V1 checkpoint message: err=%v snap=%+v", err, cpEn)
	}

	rtRec := httptest.NewRecorder()
	router.ServeHTTP(rtRec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/realtime", reloaded.ID), nil))
	if rtRec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for V1 realtime, got %d body=%s", rtRec.Code, rtRec.Body.String())
	}
	var rtResp struct {
		ErrorMsg string             `json:"error_msg"`
		Data     *JobRealtimeResult `json:"data"`
	}
	if err := json.Unmarshal(rtRec.Body.Bytes(), &rtResp); err != nil {
		t.Fatalf("decode realtime response: %v", err)
	}
	if rtResp.ErrorMsg != "" || rtResp.Data == nil || rtResp.Data.Available || rtResp.Data.Reason != RealtimeReasonV1Unsupported || rtResp.Data.WebUIPath != "" || !strings.Contains(rtResp.Data.Message, "3.1.0 后续版本") || strings.Contains(rtResp.Data.Message, "3.2.0") {
		t.Fatalf("unexpected V1 realtime graceful response: %+v", rtResp)
	}
	if rtResp.Data.Vertices == nil || rtResp.Data.Edges == nil || rtResp.Data.Hints == nil {
		t.Fatalf("V1 realtime slices must be non-nil empty arrays, got %+v", rtResp.Data)
	}

	stopped, err := svc.CancelJob(ctx, reloaded.ID, true)
	if err != nil {
		t.Fatalf("V1 CancelJob stop-with-savepoint failed: %v", err)
	}
	if !sawV1StopSavepoint || stopped.Status != JobStatusDoingSavepoint {
		t.Fatalf("expected V1 savepoint stop to call /hazelcast/rest/maps/stop-job and enter doing_savepoint, saw=%v status=%s", sawV1StopSavepoint, stopped.Status)
	}
}

func TestAppTemplateEventChannel_PrepareSubmitInjectAndIngest(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	origSecret := config.Config.App.SessionSecret
	origExtURL := config.Config.App.ExternalURL
	t.Cleanup(func() {
		config.Config.App.SessionSecret = origSecret
		config.Config.App.ExternalURL = origExtURL
	})
	config.Config.App.SessionSecret = "app-event-hmac-secret"
	config.Config.App.ExternalURL = "http://stx.example.com:17800"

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

	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(clusterSvc)
	svc.SetClusterVersionProvider(clusterSvc)
	svc.SetClusterK8sCallbackProvider(clusterSvc)
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))
	clusterSvc.SetK8sEventChannelEnabler(svc)

	sessionCluster := &clusterapp.Cluster{
		Name:           "k8s-sess-prep",
		ClusterCode:    "k8ssessprep",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		InfraType:      string(infra.TypeK8sSession),
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":   1,
				"namespace": "sess-ns",
			},
		},
	}
	if err := clusterRepo.Create(ctx, sessionCluster); err != nil {
		t.Fatalf("create session cluster: %v", err)
	}
	prepared, err := svc.PrepareEventChannelForK8sDeploy(ctx, sessionCluster.ID, "3.1.0", "http://stx.internal:17800")
	if err != nil {
		t.Fatalf("PrepareEventChannelForK8sDeploy session failed: %v", err)
	}
	wantSessURL := fmt.Sprintf("http://stx.internal:17800/api/v1/sync/engine-events/%d", sessionCluster.ID)
	if prepared.CallbackURL != wantSessURL || strings.TrimSpace(prepared.AuthToken) == "" || !prepared.ReportNonTerminal {
		t.Fatalf("unexpected prepared session event settings: %+v", prepared)
	}
	sessStatus, err := svc.GetEventChannel(ctx, sessionCluster.ID)
	if err != nil || !sessStatus.Enabled || sessStatus.RestartRequired || sessStatus.State != EventChannelStateWaitingEvents {
		t.Fatalf("expected prepared session channel waiting_events without restart_required, err=%v status=%+v", err, sessStatus)
	}
	if _, err := svc.PrepareEventChannelForK8sDeploy(ctx, sessionCluster.ID, "3.1.0", "http://127.0.0.1:17800"); !errors.Is(err, ErrEventChannelCallbackLoopback) {
		t.Fatalf("expected ErrEventChannelCallbackLoopback, got %v", err)
	}

	trueVal := true
	tplRes, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:                  "app-event-tpl",
		HostID:                1,
		Namespace:             "app-ns",
		Image:                 "apache/seatunnel:3.1.0",
		ServiceAccount:        "seatunnel-application",
		STXCallbackURL:        "http://stx.control-plane.svc.cluster.local:17800",
		EnableEventChannel:    true,
		EnableHazelcastRestV1: &trueVal,
		JavaProxyMode:         string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate: %v", err)
	}
	if tplRes.EventChannelWarning != "" {
		t.Fatalf("expected zero event channel warning on template create, got %q", tplRes.EventChannelWarning)
	}
	tpl := tplRes.Cluster

	chStatus, err := svc.GetEventChannel(ctx, tpl.ID)
	if err != nil {
		t.Fatalf("GetEventChannel on template: %v", err)
	}
	if !chStatus.Supported || !chStatus.Enabled || !chStatus.TokenSet || chStatus.RestartRequired || chStatus.State != EventChannelStateWaitingEvents {
		t.Fatalf("unexpected app template event channel status: %+v", chStatus)
	}

	folder, err := svc.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "event-folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := svc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "cdc-app-events",
		ClusterID:     tpl.ID,
		Mode:          string(TaskModeStreaming),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = STREAMING }\nsource { FakeSource {} }\nsink { Console {} }\n",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, _, err := svc.PublishTask(ctx, task.ID, "v1", 1); err != nil {
		t.Fatalf("publish task: %v", err)
	}

	job, err := svc.SubmitTask(ctx, task.ID, 1, nil)
	if err != nil {
		t.Fatalf("SubmitTask: %v", err)
	}
	appID := stringValue(job.SubmitSpec, submitSpecAppIDKey)
	if v, ok := mapBoolValue(job.SubmitSpec, submitSpecAppEnableRestV1Key); !ok || !v {
		t.Fatalf("expected enable_hazelcast_rest_v1=true persisted in submit_spec, got %+v", job.SubmitSpec)
	}
	if mp, ok := intValue(job.SubmitSpec, submitSpecAppMasterPortKey); !ok || mp != 5801 {
		t.Fatalf("expected master_port=5801 persisted in submit_spec, got %+v", job.SubmitSpec)
	}
	if mode := stringValue(job.SubmitSpec, "engine_api_mode"); mode != "v1" {
		t.Fatalf("expected engine_api_mode=v1 persisted in submit_spec, got %+v", job.SubmitSpec)
	}

	if _, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, appID+"-runtime", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected no per-job runtime ConfigMap %s-runtime when template identity exists, got err=%v", appID, err)
	}
	wantRuntimeCM := k8s.TemplateRuntimeConfigMapName(tpl.EffectiveClusterCode())
	runtimeCM, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, wantRuntimeCM, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected template runtime ConfigMap %s: %v", wantRuntimeCM, err)
	}
	if len(runtimeCM.OwnerReferences) != 0 {
		t.Fatalf("expected template runtime ConfigMap without Job OwnerReferences, got %+v", runtimeCM.OwnerReferences)
	}
	if runtimeCM.Labels[k8s.LabelManagedByKey] != k8s.LabelManagedByValue ||
		runtimeCM.Labels[k8s.LabelComponentKey] != k8s.AppComponentRuntimeConfig ||
		runtimeCM.Labels[k8s.LabelClusterCodeKey] != tpl.EffectiveClusterCode() ||
		runtimeCM.Labels[k8s.AppLabelSTXTemplateID] != strconv.FormatUint(uint64(tpl.ID), 10) {
		t.Fatalf("unexpected template runtime ConfigMap labels: %+v", runtimeCM.Labels)
	}
	seatunnelYAML := runtimeCM.Data["seatunnel.yaml"]
	wantCallbackURL := fmt.Sprintf("http://stx.control-plane.svc.cluster.local:17800/api/v1/sync/engine-events/%d", tpl.ID)
	if !strings.Contains(seatunnelYAML, "event-report-http") ||
		!strings.Contains(seatunnelYAML, wantCallbackURL) ||
		!strings.Contains(seatunnelYAML, "Authorization: Bearer ") ||
		!strings.Contains(seatunnelYAML, "report-non-terminal-job-state: true") {
		t.Fatalf("expected seatunnel.yaml to carry injected event-report-http config, got:\n%s", seatunnelYAML)
	}

	chRow, err := svc.repo.GetEngineEventChannel(ctx, tpl.ID)
	if err != nil {
		t.Fatalf("load channel row: %v", err)
	}
	authHeader := "Bearer " + buildEngineEventToken(tpl.ID, chRow.TokenNonce)
	nowMs := time.Now().UnixMilli()
	batch := fmt.Sprintf(`[
		{"eventType":"JOB_STATUS","jobId":"%s","jobStatus":"RUNNING","createdTime":%d},
		{"eventType":"READER_MESSAGE_DELAYED","jobId":"%s","delayTime":1250,"createdTime":%d},
		{"eventType":"SCHEMA_CHANGE_UPDATE_COLUMNS","jobId":"%s","createdTime":%d,"tableIdentifier":{"tableName":"orders"}}
	]`, job.EngineJobID, nowMs, job.EngineJobID, nowMs, job.EngineJobID, nowMs+1)
	ingestRes, err := svc.IngestEngineEvents(ctx, tpl.ID, authHeader, []byte(batch))
	if err != nil {
		t.Fatalf("IngestEngineEvents failed: %v", err)
	}
	if ingestRes.Accepted != 3 {
		t.Fatalf("expected 3 accepted events, got %+v", ingestRes)
	}
	timeline, err := svc.ListJobEventsForActor(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, job.ID, nil, 1, 20)
	if err != nil || timeline.Total != 3 {
		t.Fatalf("expected 3 events bound to App job, err=%v res=%+v", err, timeline)
	}
	if delay := svc.jobCDCDelay(job.ID); delay == nil || delay.LatestMs != 1250 {
		t.Fatalf("expected CDCDelay recorded for App job, got %+v", delay)
	}
}

func TestAppTerminalSnapshots_ArchiveRedactAndFallbackAfterPodAndEventsGone(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	var logBuilder strings.Builder
	for i := 1; i <= 520; i++ {
		fmt.Fprintf(&logBuilder, "2026-11-28 12:00:%02d INFO  [Master] batch-line-%04d token=secret_val_%d password=supersecret123 payload=%s\n", i%60, i, i, strings.Repeat("x", 180))
	}
	fullMasterLogs := logBuilder.String()

	rawCS := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-snap-1",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "app-snap-1"},
			},
			Status: batchv1.JobStatus{
				Succeeded: 1,
				Conditions: []batchv1.JobCondition{{
					Type:   batchv1.JobComplete,
					Status: corev1.ConditionTrue,
				}},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-snap-1-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-snap-1",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodSucceeded, PodIP: "10.0.2.5"},
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-pulled", Namespace: "app-ns"},
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "app-snap-1-master"},
			Type:           "Normal",
			Reason:         "Pulled",
			Message:        "Pulled image with password=supersecret123",
			Count:          1,
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-completed", Namespace: "app-ns"},
			InvolvedObject: corev1.ObjectReference{Kind: "Job", Name: "app-snap-1"},
			Type:           "Normal",
			Reason:         "Completed",
			Message:        "Job completed",
			Count:          1,
		},
	)

	podLogsMap := map[string]string{"app-snap-1-master": fullMasterLogs}
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return &podLogFakeClientset{Interface: rawCS, logs: podLogsMap}, nil
		},
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 0)
	eph := newAppInstanceCluster(26, 18, "app-snap-1", clusterapp.ClusterStatusRunning, k8s.AccessModeExternal, "app-snap-1-master", "10.0.2.5")
	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl, 26: eph}})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	now := time.Now().UTC()
	job := &JobInstance{
		TaskID:        30,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "9301",
		EngineJobID:   "9301",
		Status:        JobStatusRunning,
		StartedAt:     &now,
		SubmitSpec: JSONMap{
			"cluster_id":                 18,
			submitSpecAppBackendKey:      appBackendNameK8s,
			submitSpecAppIDKey:           "app-snap-1",
			submitSpecAppNamespaceKey:    "app-ns",
			submitSpecEphemeralClusterID: 26,
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	svc.trackFastReconcileAppJob(job)
	if !svc.hasDueFastReconcileAppJobs(now.Add(10 * time.Second)) {
		t.Fatal("expected young App job to be tracked for fast reconcile")
	}

	if err := svc.reconcileApplicationClusterJobs(ctx, 18, []*JobInstance{job}); err != nil {
		t.Fatalf("reconcile terminal: %v", err)
	}
	if svc.hasDueFastReconcileAppJobs(now.Add(10 * time.Second)) {
		t.Fatal("terminal App job must be untracked from fast reconcile")
	}

	reloaded, err := svc.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if reloaded.Status != JobStatusSuccess {
		t.Fatalf("expected success status, got %s", reloaded.Status)
	}
	snapLogs := rawStringValue(reloaded.ResultPreview, resultPreviewFinalLogsSnapshotKey)
	if strings.TrimSpace(snapLogs) == "" {
		t.Fatalf("expected final_logs_snapshot persisted in result_preview, got %+v", reloaded.ResultPreview)
	}
	if len(snapLogs) > appFinalLogSnapshotMaxBytes {
		t.Fatalf("final_logs_snapshot exceeded 64KB cap: %d bytes", len(snapLogs))
	}
	if lines := strings.Split(strings.TrimSuffix(snapLogs, "\n"), "\n"); len(lines) > appFinalLogSnapshotMaxLines {
		t.Fatalf("final_logs_snapshot exceeded 500 lines cap: %d lines", len(lines))
	}
	if strings.Contains(snapLogs, "supersecret123") {
		t.Fatalf("final_logs_snapshot must redact secrets, got %q", snapLogs[:min(200, len(snapLogs))])
	}
	if !strings.Contains(snapLogs, "batch-line-0520") {
		t.Fatalf("expected tail line batch-line-0520 in snapshot")
	}
	snapEvents := archivedK8sEventsFromPreview(reloaded.ResultPreview)
	if len(snapEvents) != 2 {
		t.Fatalf("expected 2 archived k8s_events_snapshot entries, got %+v", snapEvents)
	}
	for _, ev := range snapEvents {
		if strings.Contains(ev.Message, "supersecret123") {
			t.Fatalf("k8s_events_snapshot must redact secrets, got %+v", ev)
		}
	}

	_ = rawCS.CoreV1().Pods("app-ns").Delete(ctx, "app-snap-1-master", metav1.DeleteOptions{})
	_ = rawCS.CoreV1().Events("app-ns").Delete(ctx, "ev-pulled", metav1.DeleteOptions{})
	_ = rawCS.CoreV1().Events("app-ns").Delete(ctx, "ev-completed", metav1.DeleteOptions{})

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	p1, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "0", 1024, "", "", "master", "", 200)
	if err != nil {
		t.Fatalf("GetJobLogs fallback page 1: %v", err)
	}
	if p1.Source != appArchivedSnapshotLogSource || p1.FileSize != int64(len(snapLogs)) || p1.Logs == "" || p1.NextOffset == "" || p1.NextOffset == "0" {
		t.Fatalf("unexpected archived snapshot page 1: %+v", p1)
	}
	p2, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, p1.NextOffset, 65536, "", "", "master", "", 200)
	if err != nil {
		t.Fatalf("GetJobLogs fallback page 2: %v", err)
	}
	if p2.Source != appArchivedSnapshotLogSource || !strings.Contains(p2.Logs, "batch-line-0520") {
		t.Fatalf("unexpected archived snapshot page 2: source=%q len=%d", p2.Source, len(p2.Logs))
	}
	if p1.Logs+p2.Logs != snapLogs {
		t.Fatalf("paginated archived snapshot chunks did not reconstruct full snapshot")
	}

	workerRes, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "0", 4096, "", "", "worker", "", 200)
	if err != nil {
		t.Fatalf("worker logs fallback check: %v", err)
	}
	if workerRes.Source == appArchivedSnapshotLogSource || workerRes.Logs != "" || workerRes.EmptyReason != "no_worker_pods" {
		t.Fatalf("worker role must not fall back to master archived snapshot, got %+v", workerRes)
	}

	evRes, err := svc.GetJobK8sEventsForActor(ctx, admin, job.ID)
	if err != nil {
		t.Fatalf("GetJobK8sEvents fallback: %v", err)
	}
	if len(evRes.Events) != 2 {
		t.Fatalf("expected 2 archived K8s events after K8s event expiration, got %+v", evRes)
	}

	_ = rawCS.CoreV1().Events("app-ns").Delete(ctx, "ev-pulled", metav1.DeleteOptions{})
	if _, createErr := rawCS.CoreV1().Events("app-ns").Create(ctx, &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: "ev-completed", Namespace: "app-ns"},
		InvolvedObject: corev1.ObjectReference{Kind: "Job", Name: "app-snap-1"},
		Type:           "Normal",
		Reason:         "Completed",
		Message:        "Job completed",
		Count:          1,
	}, metav1.CreateOptions{}); createErr != nil {
		t.Fatalf("recreate job event failed: %v", createErr)
	}
	mergedRes, err := svc.GetJobK8sEventsForActor(ctx, admin, job.ID)
	if err != nil {
		t.Fatalf("GetJobK8sEvents partial live merge: %v", err)
	}
	if len(mergedRes.Events) != 2 {
		t.Fatalf("expected deleted pod event merged with live job event (2 total, no loss/duplication), got %+v", mergedRes.Events)
	}
}

func TestAppFastReconcileTracker_WindowAndYoungDispatch(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	rawCS := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-fast-1",
				Namespace: "app-ns",
				Labels:    map[string]string{k8s.AppLabelApplicationID: "app-fast-1"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-fast-1-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-fast-1",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.0.2.9",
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
		func(_ *rest.Config) (kubernetes.Interface, error) { return rawCS, nil },
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 0)
	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl}})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	baseTime := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	currentTime := baseTime
	svc.appFastReconcile.now = func() time.Time { return currentTime }

	job := &JobInstance{
		TaskID:        40,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "9401",
		EngineJobID:   "9401",
		Status:        JobStatusPending,
		StartedAt:     &baseTime,
		SubmitSpec: JSONMap{
			"cluster_id":              18,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-fast-1",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	svc.trackFastReconcileAppJob(job)
	if !svc.hasDueFastReconcileAppJobs(baseTime.Add(5 * time.Second)) {
		t.Fatal("expected young job due within 60s window")
	}
	if err := svc.reconcileYoungApplicationJobs(ctx); err != nil {
		t.Fatalf("reconcileYoungApplicationJobs: %v", err)
	}
	svc.reconcile.wait()

	reloaded, err := svc.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if reloaded.Status != JobStatusRunning {
		t.Fatalf("expected young reconcile to transition job to running, got %s", reloaded.Status)
	}

	currentTime = baseTime.Add(appFastReconcileWindow + time.Second)
	if svc.hasDueFastReconcileAppJobs(currentTime) {
		t.Fatal("expected fast reconcile entry to expire after 60s window")
	}
}

func TestAppApplyApplicationObservation_ClearsTransientContainerCreatingOnRunningAndSuccess(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)
	svc := NewService(NewRepository(db))

	createPendingJob := func(platformID string) *JobInstance {
		startedAt := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
		job := &JobInstance{
			TaskID:        41,
			TaskVersion:   1,
			ClusterID:     18,
			RunType:       RunTypeRun,
			PlatformJobID: platformID,
			EngineJobID:   platformID,
			Status:        JobStatusPending,
			StartedAt:     &startedAt,
			SubmitSpec:    JSONMap{"cluster_id": 18},
			ResultPreview: JSONMap{},
			CreatedBy:     1,
		}
		if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
			t.Fatalf("create job %s: %v", platformID, err)
		}
		return job
	}

	assertReloaded := func(jobID uint, wantStatus JobStatus, wantErr string) {
		t.Helper()
		reloaded, err := svc.GetJob(ctx, jobID)
		if err != nil {
			t.Fatalf("GetJob(%d): %v", jobID, err)
		}
		if reloaded.Status != wantStatus {
			t.Fatalf("job %d DB status = %s, want %s", jobID, reloaded.Status, wantStatus)
		}
		if reloaded.ErrorMessage != wantErr {
			t.Fatalf("job %d DB error_message = %q, want %q", jobID, reloaded.ErrorMessage, wantErr)
		}
	}

	job1 := createPendingJob("9501")
	transientMsg := "h14-batch-ok-e0aaf3efa694-rwx77: ContainerCreating "

	updated, err := svc.applyApplicationObservation(ctx, job1, &ApplicationObserveResult{
		JobID:         job1.ID,
		Status:        JobStatusPending,
		RuntimeStatus: "DEPLOYING",
		ErrorMessage:  transientMsg,
	})
	if err != nil {
		t.Fatalf("apply pending observation: %v", err)
	}
	if updated.ErrorMessage != transientMsg {
		t.Fatalf("pending instance ErrorMessage = %q, want %q", updated.ErrorMessage, transientMsg)
	}
	assertReloaded(job1.ID, JobStatusPending, transientMsg)

	updated, err = svc.applyApplicationObservation(ctx, updated, &ApplicationObserveResult{
		JobID:         job1.ID,
		Status:        JobStatusRunning,
		RuntimeStatus: "RUNNING",
		ErrorMessage:  "",
	})
	if err != nil {
		t.Fatalf("apply running observation: %v", err)
	}
	if updated.ErrorMessage != "" {
		t.Fatalf("running instance ErrorMessage = %q, want empty", updated.ErrorMessage)
	}
	assertReloaded(job1.ID, JobStatusRunning, "")

	fin := time.Date(2026, 11, 28, 12, 1, 0, 0, time.UTC)
	updated, err = svc.applyApplicationObservation(ctx, updated, &ApplicationObserveResult{
		JobID:         job1.ID,
		Status:        JobStatusSuccess,
		RuntimeStatus: "FINISHED",
		ErrorMessage:  "",
		FinishedAt:    &fin,
	})
	if err != nil {
		t.Fatalf("apply success observation: %v", err)
	}
	if updated.ErrorMessage != "" {
		t.Fatalf("success instance ErrorMessage = %q, want empty", updated.ErrorMessage)
	}
	assertReloaded(job1.ID, JobStatusSuccess, "")

	job2 := createPendingJob("9502")
	updated2, err := svc.applyApplicationObservation(ctx, job2, &ApplicationObserveResult{
		JobID:         job2.ID,
		Status:        JobStatusPending,
		RuntimeStatus: "DEPLOYING",
		ErrorMessage:  transientMsg,
	})
	if err != nil {
		t.Fatalf("apply job2 pending observation: %v", err)
	}
	assertReloaded(job2.ID, JobStatusPending, transientMsg)

	updated2, err = svc.applyApplicationObservation(ctx, updated2, &ApplicationObserveResult{
		JobID:         job2.ID,
		Status:        JobStatusSuccess,
		RuntimeStatus: "FINISHED",
		ErrorMessage:  transientMsg,
		FinishedAt:    &fin,
	})
	if err != nil {
		t.Fatalf("apply job2 success observation: %v", err)
	}
	if updated2.ErrorMessage != "" {
		t.Fatalf("job2 success instance ErrorMessage = %q, want empty", updated2.ErrorMessage)
	}
	assertReloaded(job2.ID, JobStatusSuccess, "")
}

func TestAppSubmitEngineAPIModeInSubmitSpec(t *testing.T) {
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

	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(clusterSvc)
	svc.SetClusterVersionProvider(clusterSvc)
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	folder, err := svc.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "mode-folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}

	falseVal := false
	trueVal := true
	cases := []struct {
		name         string
		image        string
		enableRestV1 *bool
		wantMode     string
	}{
		{name: "tpl-310-none", image: "apache/seatunnel:3.1.0", enableRestV1: &falseVal, wantMode: "none"},
		{name: "tpl-310-v1", image: "apache/seatunnel:3.1.0", enableRestV1: &trueVal, wantMode: "v1"},
		{name: "tpl-311-v2", image: "apache/seatunnel:3.1.1", enableRestV1: &falseVal, wantMode: "v2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tplRes, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
				Name:                  tc.name,
				HostID:                1,
				Namespace:             "app-ns",
				Image:                 tc.image,
				ServiceAccount:        "seatunnel-application",
				EnableHazelcastRestV1: tc.enableRestV1,
				JavaProxyMode:         string(k8s.JavaProxyModeDisabled),
			})
			if err != nil {
				t.Fatalf("CreateK8sApplicationTemplate(%s): %v", tc.name, err)
			}
			task, err := svc.CreateTask(ctx, &CreateTaskRequest{
				ParentID:      &folder.ID,
				NodeType:      string(TaskNodeTypeFile),
				Name:          "task-" + tc.name,
				ClusterID:     tplRes.Cluster.ID,
				Mode:          string(TaskModeBatch),
				ContentFormat: string(ContentFormatHOCON),
				Content:       "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
			}, 1)
			if err != nil {
				t.Fatalf("create task(%s): %v", tc.name, err)
			}
			if _, _, err := svc.PublishTask(ctx, task.ID, "v1", 1); err != nil {
				t.Fatalf("publish task(%s): %v", tc.name, err)
			}
			job, err := svc.SubmitTask(ctx, task.ID, 1, nil)
			if err != nil {
				t.Fatalf("SubmitTask(%s): %v", tc.name, err)
			}
			if got := stringValue(job.SubmitSpec, "engine_api_mode"); got != tc.wantMode {
				t.Fatalf("submit_spec.engine_api_mode = %q, want %q (submit_spec=%+v)", got, tc.wantMode, job.SubmitSpec)
			}
		})
	}
}

func TestAppExternalCompanionNodePort_SubmitResolveAndReclaim(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	var v1Hits, v2Hits int
	v1Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v1Hits++
		switch {
		case r.URL.Path == "/hazelcast/rest/maps/overview":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"projectVersion":"3.1.0"}`))
		case strings.HasPrefix(r.URL.Path, "/hazelcast/rest/maps/job-info/"):
			jobID := strings.TrimPrefix(r.URL.Path, "/hazelcast/rest/maps/job-info/")
			_ = json.NewEncoder(w).Encode(EngineJobInfo{
				JobID:     jobID,
				JobName:   "ext-v1-job",
				JobStatus: "RUNNING",
				Metrics: map[string]interface{}{
					"SourceReceivedCount": "420",
					"SinkWriteCount":      "420",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer v1Server.Close()
	v1Host, v1Port := splitTestServerHostPort(t, v1Server.URL)

	v2Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v2Hits++
		switch {
		case r.URL.Path == "/overview":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"projectVersion":"3.1.1"}`))
		case strings.HasPrefix(r.URL.Path, "/job-info/"):
			jobID := strings.TrimPrefix(r.URL.Path, "/job-info/")
			_ = json.NewEncoder(w).Encode(EngineJobInfo{
				JobID:     jobID,
				JobName:   "ext-v2-job",
				JobStatus: "RUNNING",
				Metrics: map[string]interface{}{
					"SourceReceivedCount": "950",
					"SinkWriteCount":      "950",
				},
			})
		case strings.HasPrefix(r.URL.Path, "/jobs/checkpoints/history/"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		case strings.HasPrefix(r.URL.Path, "/jobs/checkpoints/"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"pipelines":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer v2Server.Close()
	v2Host, v2Port := splitTestServerHostPort(t, v2Server.URL)

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("external companion NodePort must never call K8s API pods/proxy, got %s %s", r.Method, r.URL.Path)
	}))
	defer apiServer.Close()

	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
		j.UID = types.UID("uid-" + j.Name)
		j.Status.Active = 1
		return false, j, nil
	})
	cs.PrependReactor("create", "services", func(action k8stesting.Action) (bool, runtime.Object, error) {
		svcObj := action.(k8stesting.CreateAction).GetObject().(*corev1.Service)
		if svcObj.Spec.Type == corev1.ServiceTypeNodePort && len(svcObj.Spec.Ports) > 0 {
			if svcObj.Spec.Ports[0].Port == 8080 {
				svcObj.Spec.Ports[0].NodePort = int32(v2Port)
			} else {
				svcObj.Spec.Ports[0].NodePort = int32(v1Port)
			}
		}
		return false, svcObj, nil
	})

	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: apiServer.URL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	clusterRepo := clusterapp.NewRepository(db)
	clusterSvc := clusterapp.NewService(clusterRepo, nil, &clusterapp.ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	clusterSvc.SetK8sDependencies(k8sMgr, func(string) ([]byte, error) { return []byte("jar"), nil }, func(context.Context, uint) (bool, error) { return true, nil })

	engineClient := NewSeaTunnelEngineClient()
	svc := NewService(NewRepository(db))
	svc.SetEngineClient(engineClient)
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(clusterSvc)
	svc.SetClusterVersionProvider(clusterSvc)
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, engineClient))

	folder, err := svc.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "ext-np-folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}

	tplV1Res, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:           "ext-np-v1",
		HostID:         1,
		Namespace:      "app-ns",
		AccessMode:     string(k8s.AccessModeExternal),
		Image:          "apache/seatunnel:3.1.0",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create v1 template: %v", err)
	}
	taskV1, err := svc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "task-ext-v1",
		ClusterID:     tplV1Res.Cluster.ID,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
	}, 1)
	if err != nil {
		t.Fatalf("create v1 task: %v", err)
	}
	if _, _, err := svc.PublishTask(ctx, taskV1.ID, "v1", 1); err != nil {
		t.Fatalf("publish v1 task: %v", err)
	}
	jobV1, err := svc.SubmitTask(ctx, taskV1.ID, 1, nil)
	if err != nil {
		t.Fatalf("submit v1 task: %v", err)
	}
	appIDV1 := stringValue(jobV1.SubmitSpec, submitSpecAppIDKey)
	wantRestV1 := k8s.ApplicationRestNodePortServiceName(appIDV1)
	if exposed, ok := mapBoolValue(jobV1.SubmitSpec, submitSpecAppExposeMasterNodePortKey); !ok || !exposed {
		t.Fatalf("expected submit_spec.expose_master_node_port=true, got %+v", jobV1.SubmitSpec)
	}
	if gotSvc := stringValue(jobV1.SubmitSpec, submitSpecAppRestNodePortServiceKey); gotSvc != wantRestV1 {
		t.Fatalf("expected submit_spec.rest_node_port_service=%q, got %q", wantRestV1, gotSvc)
	}
	if gotMode := stringValue(jobV1.SubmitSpec, submitSpecAppRestNodePortAPIModeKey); gotMode != "v1" {
		t.Fatalf("expected submit_spec.rest_node_port_api_mode=v1, got %q", gotMode)
	}

	if _, err := cs.CoreV1().Pods("app-ns").Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      appIDV1 + "-master",
			Namespace: "app-ns",
			Labels:    map[string]string{k8s.AppLabelApplicationID: appIDV1, k8s.AppLabelRole: k8s.AppRoleMaster},
		},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			PodIP:      "10.244.0.10",
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create v1 master pod: %v", err)
	}

	epV1 := svc.resolveJobRuntimeEndpoint(ctx, jobV1)
	if epV1 == nil || epV1.APIMode != "v1" || epV1.LegacyURL != fmt.Sprintf("http://%s:%d", v1Host, v1Port) {
		t.Fatalf("expected external companion V1 NodePort endpoint via APIHost fallback, got %+v", epV1)
	}

	if err := svc.reconcileApplicationClusterJobs(ctx, tplV1Res.Cluster.ID, []*JobInstance{jobV1}); err != nil {
		t.Fatalf("reconcile running v1 job: %v", err)
	}
	reloadedV1, err := svc.GetJob(ctx, jobV1.ID)
	if err != nil {
		t.Fatalf("GetJob v1: %v", err)
	}
	if reloadedV1.Status != JobStatusRunning || mapValue(reloadedV1.ResultPreview, "metrics") == nil || v1Hits == 0 {
		t.Fatalf("expected live V1 metrics collected over NodePort while running, status=%s hits=%d preview=%+v", reloadedV1.Status, v1Hits, reloadedV1.ResultPreview)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, wantRestV1, metav1.GetOptions{}); err != nil {
		t.Fatalf("companion NodePort service must remain while job is running: %v", err)
	}

	k8sJobV1, err := cs.BatchV1().Jobs("app-ns").Get(ctx, appIDV1, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get k8s job v1: %v", err)
	}
	k8sJobV1.Status = batchv1.JobStatus{
		Succeeded:  1,
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
	}
	if _, err := cs.BatchV1().Jobs("app-ns").UpdateStatus(ctx, k8sJobV1, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update k8s job v1 status: %v", err)
	}
	if err := svc.reconcileApplicationClusterJobs(ctx, tplV1Res.Cluster.ID, []*JobInstance{reloadedV1}); err != nil {
		t.Fatalf("reconcile terminal v1 job: %v", err)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, wantRestV1, metav1.GetOptions{}); err == nil {
		t.Fatalf("expected companion NodePort service %q reclaimed immediately on terminal status", wantRestV1)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, appIDV1, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected headless service %q reclaimed immediately on terminal status, got err=%v", appIDV1, err)
	}
	if _, err := cs.BatchV1().Jobs("app-ns").Get(ctx, appIDV1, metav1.GetOptions{}); err != nil {
		t.Fatalf("Master Job must be retained for log TTL after reclaiming NodePort service: %v", err)
	}
	if _, err := cs.CoreV1().Pods("app-ns").Get(ctx, appIDV1+"-master", metav1.GetOptions{}); err != nil {
		t.Fatalf("Master Pod must be retained for log TTL after reclaiming NodePort service: %v", err)
	}

	trueVal := true
	tplV2Res, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:                 "ext-np-v2",
		HostID:               1,
		Namespace:            "app-ns",
		AccessMode:           string(k8s.AccessModeExternal),
		ExternalBaseURL:      "http://" + net.JoinHostPort(v2Host, "30080"),
		Image:                "apache/seatunnel:3.1.1",
		ServiceAccount:       "seatunnel-application",
		ExposeMasterNodePort: &trueVal,
		JavaProxyMode:        string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create v2 template: %v", err)
	}
	taskV2, err := svc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "task-ext-v2",
		ClusterID:     tplV2Res.Cluster.ID,
		Mode:          string(TaskModeStreaming),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = STREAMING }\nsource { FakeSource {} }\nsink { Console {} }\n",
	}, 1)
	if err != nil {
		t.Fatalf("create v2 task: %v", err)
	}
	if _, _, err := svc.PublishTask(ctx, taskV2.ID, "v1", 1); err != nil {
		t.Fatalf("publish v2 task: %v", err)
	}
	jobV2, err := svc.SubmitTask(ctx, taskV2.ID, 1, nil)
	if err != nil {
		t.Fatalf("submit v2 task: %v", err)
	}
	appIDV2 := stringValue(jobV2.SubmitSpec, submitSpecAppIDKey)
	wantRestV2 := k8s.ApplicationRestNodePortServiceName(appIDV2)
	if gotMode := stringValue(jobV2.SubmitSpec, submitSpecAppRestNodePortAPIModeKey); gotMode != "v2" {
		t.Fatalf("expected submit_spec.rest_node_port_api_mode=v2, got %q", gotMode)
	}

	epV2 := svc.resolveJobRuntimeEndpoint(ctx, jobV2)
	if epV2 == nil || epV2.APIMode != "v2" || epV2.BaseURL != fmt.Sprintf("http://%s:%d", v2Host, v2Port) {
		t.Fatalf("expected external companion V2 NodePort endpoint via external_base_url host, got %+v", epV2)
	}

	cpSnap, err := svc.GetJobCheckpointSnapshot(ctx, jobV2.ID, nil, 10, "")
	if err != nil {
		t.Fatalf("GetJobCheckpointSnapshot over external V2 NodePort failed: %v", err)
	}
	if cpSnap.EmptyReason == "checkpoint_endpoint_unreachable" {
		t.Fatalf("external job with companion NodePort must not be short-circuited as unreachable: %+v", cpSnap)
	}
	if v2Hits == 0 {
		t.Fatalf("expected V2 NodePort endpoint called during checkpoint lookup")
	}

	if _, err := svc.CancelJob(ctx, jobV2.ID, false); err != nil {
		t.Fatalf("CancelJob v2 failed: %v", err)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, wantRestV2, metav1.GetOptions{}); err == nil {
		t.Fatalf("expected companion NodePort service %q reclaimed immediately on CancelJob", wantRestV2)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, appIDV2, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected headless service %q reclaimed immediately on CancelJob, got err=%v", appIDV2, err)
	}

	jobFail, err := svc.SubmitTask(ctx, taskV1.ID, 1, nil)
	if err != nil {
		t.Fatalf("submit fail-reclaim task: %v", err)
	}
	appIDFail := stringValue(jobFail.SubmitSpec, submitSpecAppIDKey)
	wantRestFail := k8s.ApplicationRestNodePortServiceName(appIDFail)
	k8sJobFail, err := cs.BatchV1().Jobs("app-ns").Get(ctx, appIDFail, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get k8s job fail: %v", err)
	}
	k8sJobFail.Status = batchv1.JobStatus{
		Failed:     1,
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "BackoffLimitExceeded"}},
	}
	if _, err := cs.BatchV1().Jobs("app-ns").UpdateStatus(ctx, k8sJobFail, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update k8s job fail status: %v", err)
	}
	if err := svc.reconcileApplicationClusterJobs(ctx, tplV1Res.Cluster.ID, []*JobInstance{jobFail}); err != nil {
		t.Fatalf("reconcile failed job: %v", err)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, wantRestFail, metav1.GetOptions{}); err == nil {
		t.Fatalf("expected companion NodePort service %q reclaimed immediately on failed status", wantRestFail)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, appIDFail, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected headless service %q reclaimed immediately on failed status, got err=%v", appIDFail, err)
	}
}

func TestAppTerminalReclaimsHeadlessServiceWithoutNodePortAndToleratesForbidden(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
		j.UID = types.UID("job-uid-" + j.Name)
		return false, j, nil
	})

	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)
	clusterSvc := clusterapp.NewService(clusterapp.NewRepository(db), nil, &clusterapp.ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	clusterSvc.SetK8sDependencies(k8sMgr, func(string) ([]byte, error) { return []byte("jar"), nil }, func(context.Context, uint) (bool, error) { return true, nil })

	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(clusterSvc)
	svc.SetClusterVersionProvider(clusterSvc)
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	folder, err := svc.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "headless-folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	inClusterTpl, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:           "incluster-headless-reclaim",
		ClusterCode:    "inclhd",
		HostID:         1,
		Namespace:      "app-ns",
		AccessMode:     string(k8s.AccessModeInCluster),
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create in_cluster template: %v", err)
	}
	task, err := svc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "task-headless",
		ClusterID:     inClusterTpl.Cluster.ID,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, _, err := svc.PublishTask(ctx, task.ID, "v1", 1); err != nil {
		t.Fatalf("publish task: %v", err)
	}

	jobOK, err := svc.SubmitTask(ctx, task.ID, 1, nil)
	if err != nil {
		t.Fatalf("submit success job: %v", err)
	}
	appIDOK := stringValue(jobOK.SubmitSpec, submitSpecAppIDKey)
	if restNodePortServiceForJob(jobOK) != "" {
		t.Fatalf("expected no restNodePortService for in_cluster job, got %q", restNodePortServiceForJob(jobOK))
	}
	if _, err := cs.CoreV1().Pods("app-ns").Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      appIDOK + "-master",
			Namespace: "app-ns",
			Labels:    map[string]string{k8s.AppLabelApplicationID: appIDOK, k8s.AppLabelRole: k8s.AppRoleMaster},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.244.0.20", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create master pod: %v", err)
	}

	k8sJobOK, _ := cs.BatchV1().Jobs("app-ns").Get(ctx, appIDOK, metav1.GetOptions{})
	k8sJobOK.Status = batchv1.JobStatus{Active: 1}
	_, _ = cs.BatchV1().Jobs("app-ns").UpdateStatus(ctx, k8sJobOK, metav1.UpdateOptions{})
	if err := svc.reconcileApplicationClusterJobs(ctx, inClusterTpl.Cluster.ID, []*JobInstance{jobOK}); err != nil {
		t.Fatalf("reconcile running job: %v", err)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, appIDOK, metav1.GetOptions{}); err != nil {
		t.Fatalf("headless service must stay while job is running: %v", err)
	}

	k8sJobOK.Status = batchv1.JobStatus{
		Succeeded:  1,
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
	}
	_, _ = cs.BatchV1().Jobs("app-ns").UpdateStatus(ctx, k8sJobOK, metav1.UpdateOptions{})
	reloadedOK, _ := svc.GetJob(ctx, jobOK.ID)
	if err := svc.reconcileApplicationClusterJobs(ctx, inClusterTpl.Cluster.ID, []*JobInstance{reloadedOK}); err != nil {
		t.Fatalf("reconcile succeeded job: %v", err)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, appIDOK, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected headless service %q deleted on success without NodePort, got err=%v", appIDOK, err)
	}
	if _, err := cs.BatchV1().Jobs("app-ns").Get(ctx, appIDOK, metav1.GetOptions{}); err != nil {
		t.Fatalf("Master Job must be retained after headless reclaim: %v", err)
	}
	if _, err := cs.CoreV1().Pods("app-ns").Get(ctx, appIDOK+"-master", metav1.GetOptions{}); err != nil {
		t.Fatalf("Master Pod must be retained after headless reclaim: %v", err)
	}

	jobCancel, err := svc.SubmitTask(ctx, task.ID, 1, nil)
	if err != nil {
		t.Fatalf("submit cancel job: %v", err)
	}
	appIDCancel := stringValue(jobCancel.SubmitSpec, submitSpecAppIDKey)
	if _, err := svc.CancelJob(ctx, jobCancel.ID, false); err != nil {
		t.Fatalf("CancelJob failed: %v", err)
	}
	if _, err := cs.CoreV1().Services("app-ns").Get(ctx, appIDCancel, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected headless service %q deleted on cancel without NodePort, got err=%v", appIDCancel, err)
	}

	cs.PrependReactor("delete", "services", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "services"}, "denied", errors.New("zero-delete rbac"))
	})
	jobZeroDelete, err := svc.SubmitTask(ctx, task.ID, 1, nil)
	if err != nil {
		t.Fatalf("submit zero-delete job: %v", err)
	}
	appIDZD := stringValue(jobZeroDelete.SubmitSpec, submitSpecAppIDKey)
	k8sJobZD, _ := cs.BatchV1().Jobs("app-ns").Get(ctx, appIDZD, metav1.GetOptions{})
	k8sJobZD.Status = batchv1.JobStatus{
		Failed:     1,
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "BackoffLimitExceeded"}},
	}
	_, _ = cs.BatchV1().Jobs("app-ns").UpdateStatus(ctx, k8sJobZD, metav1.UpdateOptions{})
	if err := svc.reconcileApplicationClusterJobs(ctx, inClusterTpl.Cluster.ID, []*JobInstance{jobZeroDelete}); err != nil {
		t.Fatalf("reconcile on zero-delete RBAC host must tolerate services delete Forbidden, got %v", err)
	}
	reloadedZD, err := svc.GetJob(ctx, jobZeroDelete.ID)
	if err != nil || reloadedZD.Status != JobStatusFailed {
		t.Fatalf("expected job to transition to failed on zero-delete RBAC host, status=%v err=%v", reloadedZD, err)
	}
}
