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
	"strings"
	"testing"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	hostapp "github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

type dualSubstrateSyncEngineClient struct {
	submitEndpoints []string
	infoStatus      string
	getInfoCalls    int
}

func (c *dualSubstrateSyncEngineClient) Submit(_ context.Context, req *EngineSubmitRequest) (*EngineSubmitResponse, error) {
	base := ""
	if req != nil && req.Endpoint != nil {
		base = req.Endpoint.BaseURL
	}
	c.submitEndpoints = append(c.submitEndpoints, base)
	return &EngineSubmitResponse{
		JobID:           req.JobID,
		JobName:         req.JobName,
		APIMode:         "v2",
		EndpointBaseURL: base,
	}, nil
}

func (c *dualSubstrateSyncEngineClient) GetJobInfo(_ context.Context, _ *EngineEndpoint, jobID string) (*EngineJobInfo, error) {
	c.getInfoCalls++
	status := c.infoStatus
	if status == "" {
		status = "FINISHED"
	}
	return &EngineJobInfo{
		JobID:        jobID,
		JobName:      "dual-substrate-job",
		JobStatus:    status,
		FinishedTime: "2026-12-01 10:00:00",
	}, nil
}

func (c *dualSubstrateSyncEngineClient) ListRunningJobs(context.Context, *EngineEndpoint) ([]*EngineJobListItem, error) {
	return nil, nil
}

func (c *dualSubstrateSyncEngineClient) ListFinishedJobs(context.Context, *EngineEndpoint, string) ([]*EngineJobListItem, error) {
	return nil, nil
}

func (c *dualSubstrateSyncEngineClient) GetJobCheckpointOverview(context.Context, *EngineEndpoint, string) (*EngineCheckpointOverview, error) {
	return nil, nil
}

func (c *dualSubstrateSyncEngineClient) GetJobCheckpointHistory(context.Context, *EngineEndpoint, string, *int, int, string) ([]*EngineCheckpointRecord, error) {
	return nil, nil
}

func (c *dualSubstrateSyncEngineClient) StopJob(context.Context, *EngineEndpoint, string, bool) error {
	return nil
}

func (c *dualSubstrateSyncEngineClient) GetJobLogs(context.Context, *EngineEndpoint, string) (string, error) {
	return "", nil
}

type dualSubstrateRecordingAgentSender struct {
	calls   []string
	handler func(agentID, commandType string, params map[string]string) (bool, string, error)
}

func (s *dualSubstrateRecordingAgentSender) SendCommand(_ context.Context, agentID, commandType string, params map[string]string) (bool, string, error) {
	s.calls = append(s.calls, commandType)
	if s.handler != nil {
		return s.handler(agentID, commandType, params)
	}
	return true, `{"success":true,"message":"ok"}`, nil
}

func dualSubstrateSyncMatrix() []infra.Type {
	return []infra.Type{
		infra.TypeBareMetal,
		infra.TypeK8sSession,
		infra.TypeK8sAppTemplate,
		infra.TypeYarnSession,
	}
}

func newDualSubstrateSyncHarness(t *testing.T, pods []runtime.Object, logsByPod map[string]string) (*gorm.DB, *clusterapp.Service, *Service, *fake.Clientset, *dualSubstrateSyncEngineClient, *dualSubstrateRecordingAgentSender) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&hostapp.Host{},
		&clusterapp.Cluster{},
		&clusterapp.ClusterNode{},
		&Task{},
		&TaskVersion{},
		&JobInstance{},
		&JobTable{},
		&TaskSchedulerBinding{},
		&GlobalVariable{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	rawCS := fake.NewSimpleClientset(pods...)
	rawCS.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		job := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
		job.UID = types.UID("uid-" + job.Name)
		return false, job, nil
	})
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			if logsByPod != nil {
				return &podLogFakeClientset{Interface: rawCS, logs: logsByPod}, nil
			}
			return rawCS, nil
		},
	)

	clusterRepo := clusterapp.NewRepository(db)
	hostRepo := hostapp.NewRepository(db)
	clusterSvc := clusterapp.NewService(clusterRepo, nil, &clusterapp.ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	clusterSvc.SetK8sDependencies(k8sMgr, func(string) ([]byte, error) { return []byte("jar"), nil }, func(context.Context, uint) (bool, error) { return true, nil })

	resolver := NewDefaultClusterRuntimeResolver(clusterRepo, hostRepo)
	resolver.SetK8sClientManager(k8sMgr)

	engineClient := &dualSubstrateSyncEngineClient{infoStatus: "FINISHED"}
	agentSender := &dualSubstrateRecordingAgentSender{}

	syncSvc := NewService(NewRepository(db))
	syncSvc.engineClient = engineClient
	syncSvc.SetRuntimeResolver(resolver)
	syncSvc.SetK8sClientManager(k8sMgr)
	syncSvc.SetApplicationClusterProvider(clusterSvc)
	syncSvc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, engineClient))
	syncSvc.SetAgentCommandSender(agentSender)
	syncSvc.SetExecutionTargetResolver(&stubExecutionTargetResolver{
		targets: []*ExecutionTarget{{
			AgentID:    "agent-bm-1",
			InstallDir: "/opt/seatunnel",
			HostID:     1,
		}},
	})
	return db, clusterSvc, syncSvc, rawCS, engineClient, agentSender
}

func seedDualSubstrateSyncClusters(t *testing.T, ctx context.Context, db *gorm.DB, clusterSvc *clusterapp.Service) map[infra.Type]*clusterapp.Cluster {
	t.Helper()
	now := time.Now().UTC()
	bmHost := &hostapp.Host{
		Name:          "bm-host-1",
		HostType:      hostapp.HostTypeBareMetal,
		IPAddress:     "10.20.0.10",
		AgentID:       "agent-bm-1",
		AgentStatus:   hostapp.AgentStatusInstalled,
		LastHeartbeat: &now,
	}
	if err := db.WithContext(ctx).Create(bmHost).Error; err != nil {
		t.Fatalf("create bm host: %v", err)
	}

	bmCluster := &clusterapp.Cluster{
		Name:           "sync-bm",
		ClusterCode:    "syncbm",
		DeploymentMode: clusterapp.DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InstallDir:     "/opt/seatunnel",
		InfraType:      string(infra.TypeBareMetal),
	}
	if err := db.WithContext(ctx).Create(bmCluster).Error; err != nil {
		t.Fatalf("create bm cluster: %v", err)
	}
	if err := db.WithContext(ctx).Create(&clusterapp.ClusterNode{
		ClusterID:     bmCluster.ID,
		HostID:        bmHost.ID,
		Role:          clusterapp.NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		Status:        clusterapp.NodeStatusRunning,
	}).Error; err != nil {
		t.Fatalf("create bm node: %v", err)
	}

	hostID := uint(20)
	k8sSess := &clusterapp.Cluster{
		Name:           "sync-k8s-sess",
		ClusterCode:    "syncksess",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: clusterapp.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              hostID,
				"namespace":            "st-sync",
				"access_mode":          "external",
				"external_base_url":    "http://127.0.0.1:31880",
				"master_workload_kind": "StatefulSet",
				"master_workload_name": "syncksess-master",
				"worker_workload_kind": "StatefulSet",
				"worker_workload_name": "syncksess-worker",
				"master_service_name":  "syncksess-master",
				"master_http_port":     8080,
			},
		},
	}
	if err := db.WithContext(ctx).Create(k8sSess).Error; err != nil {
		t.Fatalf("create k8s session cluster: %v", err)
	}

	tplRes, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:           "sync-k8s-app-tpl",
		HostID:         hostID,
		Namespace:      "st-sync",
		Image:          "apache/seatunnel:3.1.0",
		ServiceAccount: k8s.DefaultSeaTunnelAppServiceAccount,
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create k8s app template: %v", err)
	}

	yarnCluster := &clusterapp.Cluster{
		Name:           "sync-yarn-sess",
		ClusterCode:    "syncyarn",
		DeploymentMode: clusterapp.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         clusterapp.ClusterStatusRunning,
		InfraType:      string(infra.TypeYarnSession),
	}
	if err := db.WithContext(ctx).Create(yarnCluster).Error; err != nil {
		t.Fatalf("create yarn cluster: %v", err)
	}

	return map[infra.Type]*clusterapp.Cluster{
		infra.TypeBareMetal:      bmCluster,
		infra.TypeK8sSession:     k8sSess,
		infra.TypeK8sAppTemplate: tplRes.Cluster,
		infra.TypeYarnSession:    yarnCluster,
	}
}

func createPublishedSyncTask(t *testing.T, ctx context.Context, syncSvc *Service, clusterID uint, name string, definition JSONMap) *Task {
	t.Helper()
	folder, err := syncSvc.CreateTask(ctx, &CreateTaskRequest{
		NodeType: string(TaskNodeTypeFolder),
		Name:     "folder-" + name,
	}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := syncSvc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          name,
		ClusterID:     clusterID,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
		Definition:    definition,
	}, 1)
	if err != nil {
		t.Fatalf("create task %s: %v", name, err)
	}
	if _, _, err := syncSvc.PublishTask(ctx, task.ID, "v1", 1); err != nil {
		t.Fatalf("publish task %s: %v", name, err)
	}
	return task
}

func TestDualSubstrate_SubmitAndReconcileRouting(t *testing.T) {
	ctx := context.Background()

	for _, substrate := range dualSubstrateSyncMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			saObj := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{Name: k8s.DefaultSeaTunnelAppServiceAccount, Namespace: "st-sync"},
			}
			db, clusterSvc, syncSvc, rawCS, engineClient, _ := newDualSubstrateSyncHarness(t, []runtime.Object{saObj}, nil)
			clusters := seedDualSubstrateSyncClusters(t, ctx, db, clusterSvc)
			target := clusters[substrate]

			switch substrate {
			case infra.TypeBareMetal:
				task := createPublishedSyncTask(t, ctx, syncSvc, target.ID, "bm-submit", JSONMap{})
				job, err := syncSvc.SubmitTask(ctx, task.ID, 1, nil)
				if err != nil {
					t.Fatalf("bare_metal SubmitTask: %v", err)
				}
				if len(engineClient.submitEndpoints) != 1 || engineClient.submitEndpoints[0] != "http://10.20.0.10:8080" {
					t.Fatalf("expected bare_metal submit via host IP endpoint, got %+v", engineClient.submitEndpoints)
				}
				jobsList, _ := rawCS.BatchV1().Jobs("st-sync").List(ctx, metav1.ListOptions{})
				if len(jobsList.Items) != 0 {
					t.Fatalf("bare_metal submit must not create K8s Jobs")
				}
				refreshed, err := syncSvc.RefreshJobByID(ctx, job.ID)
				if err != nil {
					t.Fatalf("bare_metal RefreshJobByID: %v", err)
				}
				if refreshed.Status != JobStatusSuccess || engineClient.getInfoCalls == 0 {
					t.Fatalf("expected bare_metal reconcile via engine REST -> success, got status=%s calls=%d", refreshed.Status, engineClient.getInfoCalls)
				}

			case infra.TypeK8sSession:
				engineClient.infoStatus = "RUNNING"
				task := createPublishedSyncTask(t, ctx, syncSvc, target.ID, "k8s-sess-submit", JSONMap{})
				job, err := syncSvc.SubmitTask(ctx, task.ID, 1, nil)
				if err != nil {
					t.Fatalf("k8s session SubmitTask: %v", err)
				}
				if len(engineClient.submitEndpoints) != 1 || engineClient.submitEndpoints[0] != "http://127.0.0.1:31880" {
					t.Fatalf("expected k8s session submit via external_base_url, got %+v", engineClient.submitEndpoints)
				}
				jobsList, _ := rawCS.BatchV1().Jobs("st-sync").List(ctx, metav1.ListOptions{})
				if len(jobsList.Items) != 0 {
					t.Fatalf("k8s session submit must not create STIP-41 K8s Jobs")
				}
				refreshed, err := syncSvc.RefreshJobByID(ctx, job.ID)
				if err != nil {
					t.Fatalf("k8s session RefreshJobByID: %v", err)
				}
				if refreshed.Status != JobStatusRunning || engineClient.getInfoCalls == 0 {
					t.Fatalf("expected k8s session reconcile via engine REST -> running, got status=%s calls=%d", refreshed.Status, engineClient.getInfoCalls)
				}

			case infra.TypeK8sAppTemplate:
				engineClient.infoStatus = "RUNNING"
				task := createPublishedSyncTask(t, ctx, syncSvc, target.ID, "k8s-app-submit", JSONMap{})
				job, err := syncSvc.SubmitTask(ctx, task.ID, 1, nil)
				if err != nil {
					t.Fatalf("k8s app template SubmitTask: %v", err)
				}
				if len(engineClient.submitEndpoints) != 0 {
					t.Fatalf("k8s app template must bypass REST EngineClient.Submit, got %+v", engineClient.submitEndpoints)
				}
				if job.ClusterID != target.ID {
					t.Fatalf("job.ClusterID=%d must stay bound to template ID %d", job.ClusterID, target.ID)
				}
				appID := stringValue(job.SubmitSpec, submitSpecAppIDKey)
				ephID := uintValue(job.SubmitSpec, submitSpecEphemeralClusterID)
				if appID == "" || ephID == 0 {
					t.Fatalf("expected application_id and ephemeral_cluster_id in submit_spec, got %+v", job.SubmitSpec)
				}
				createdJob, err := rawCS.BatchV1().Jobs("st-sync").Get(ctx, appID, metav1.GetOptions{})
				if err != nil {
					t.Fatalf("expected K8s Job %q created: %v", appID, err)
				}
				createdJob.Status.Active = 1
				_, _ = rawCS.BatchV1().Jobs("st-sync").UpdateStatus(ctx, createdJob, metav1.UpdateOptions{})
				_, _ = rawCS.CoreV1().Pods("st-sync").Create(ctx, &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:      appID + "-master",
						Namespace: "st-sync",
						Labels:    map[string]string{k8s.AppLabelApplicationID: appID, k8s.AppLabelRole: k8s.AppRoleMaster},
					},
					Status: corev1.PodStatus{
						Phase:      corev1.PodRunning,
						PodIP:      "10.244.2.10",
						Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
					},
				}, metav1.CreateOptions{})

				refreshed, err := syncSvc.RefreshJobByID(ctx, job.ID)
				if err != nil {
					t.Fatalf("k8s app template RefreshJobByID: %v", err)
				}
				if refreshed.Status != JobStatusRunning {
					t.Fatalf("expected k8s app job reconciled to running, got %s", refreshed.Status)
				}
				ephCluster, err := clusterSvc.Get(ctx, ephID)
				if err != nil || ephCluster.InfraType != string(infra.TypeK8sAppInstance) || !ephCluster.AutoRegistered {
					t.Fatalf("expected auto-registered kubernetes_application_instance cluster, err=%v cluster=%+v", err, ephCluster)
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || !caps.AllowsJobSubmission || !caps.IsSession || caps.IsKubernetes || caps.IsApplication {
					t.Fatalf("unexpected yarn_session submit capabilities: %+v", caps)
				}
				if NewK8sApplicationBackend(nil, nil).Supports(string(substrate)) {
					t.Fatalf("K8sApplicationBackend must not claim support for yarn_session")
				}
			}
		})
	}
}

func TestDualSubstrate_GetJobLogsRoutingAndCursorPagination(t *testing.T) {
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}

	for _, substrate := range dualSubstrateSyncMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			sessionPod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "syncksess-master-0",
					Namespace: "st-sync",
					Labels:    map[string]string{k8s.LabelClusterCodeKey: "syncksess", k8s.LabelComponentKey: "master"},
					OwnerReferences: []metav1.OwnerReference{
						{Kind: "StatefulSet", Name: "syncksess-master"},
					},
				},
				Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.244.3.10"},
			}
			appMasterPod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "app-logs-run-master",
					Namespace: "st-sync",
					Labels:    map[string]string{k8s.AppLabelApplicationID: "app-logs-run", k8s.AppLabelRole: k8s.AppRoleMaster},
				},
				Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.244.3.20"},
			}
			appWorkerPod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "app-logs-run-worker-0",
					Namespace: "st-sync",
					Labels:    map[string]string{k8s.AppLabelApplicationID: "app-logs-run", k8s.AppLabelRole: k8s.AppRoleWorker},
				},
				Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.244.3.21"},
			}
			sessionLogText := strings.Join([]string{
				"2026-12-01 09:00:01,000 INFO  [JobMaster] - Job 55001 started pipeline stage 1",
				"2026-12-01 09:00:02,000 INFO  [JobMaster] - Job 99999 unrelated job noise",
				"2026-12-01 09:00:03,000 ERROR [TaskExec] - Job 55001 sink write failed with timeout",
			}, "\n")
			appMasterLogText := strings.Join([]string{
				"2026-12-01 09:10:01,000 INFO  [AppMaster] - line-1-application-bootstrap-complete",
				"2026-12-01 09:10:02,000 INFO  [AppMaster] - line-2-application-worker-registered",
				"2026-12-01 09:10:03,000 INFO  [AppMaster] - line-3-application-checkpoint-done",
			}, "\n")
			appWorkerLogText := "2026-12-01 09:10:04,000 INFO  [AppWorker] - worker-chunk-processed\n"

			logsByPod := map[string]string{
				"syncksess-master-0":    sessionLogText,
				"app-logs-run-master":   appMasterLogText,
				"app-logs-run-worker-0": appWorkerLogText,
			}
			saObj := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{Name: k8s.DefaultSeaTunnelAppServiceAccount, Namespace: "st-sync"},
			}
			db, clusterSvc, syncSvc, _, _, agentSender := newDualSubstrateSyncHarness(t, []runtime.Object{saObj, sessionPod, appMasterPod, appWorkerPod}, logsByPod)
			clusters := seedDualSubstrateSyncClusters(t, ctx, db, clusterSvc)
			target := clusters[substrate]

			agentSender.handler = func(_ string, _ string, _ map[string]string) (bool, string, error) {
				inner, _ := json.Marshal(map[string]any{
					"logs":        "2026-12-01 09:00:01 INFO bm job 55000 log line",
					"path":        "/opt/seatunnel/logs/job-55000.log",
					"next_offset": "48",
					"file_size":   48,
				})
				outer, _ := json.Marshal(map[string]any{
					"success": true,
					"message": string(inner),
				})
				return true, string(outer), nil
			}

			switch substrate {
			case infra.TypeBareMetal:
				job := &JobInstance{
					TaskID:        1,
					TaskVersion:   1,
					ClusterID:     target.ID,
					RunType:       RunTypeRun,
					Status:        JobStatusRunning,
					PlatformJobID: "55000",
					EngineJobID:   "55000",
					SubmitSpec:    JSONMap{"cluster_id": target.ID, "target_agent_id": "agent-bm-1", "install_dir": "/opt/seatunnel"},
					ResultPreview: JSONMap{},
					CreatedBy:     1,
				}
				if err := syncSvc.repo.CreateJobInstance(ctx, job); err != nil {
					t.Fatalf("create bm job: %v", err)
				}
				res, err := syncSvc.GetJobLogs(ctx, job.ID, "0", 65536, "", "")
				if err != nil {
					t.Fatalf("bare_metal GetJobLogs: %v", err)
				}
				if len(agentSender.calls) == 0 || res.Source != "agent-file" || !strings.Contains(res.Logs, "bm job 55000") || res.NextOffset == "" || res.FileSize < 48 {
					t.Fatalf("expected bare_metal agent file stream logs with cursor, calls=%v res=%+v", agentSender.calls, res)
				}

			case infra.TypeK8sSession:
				job := &JobInstance{
					TaskID:        2,
					TaskVersion:   1,
					ClusterID:     target.ID,
					RunType:       RunTypeRun,
					Status:        JobStatusFailed,
					PlatformJobID: "55001",
					EngineJobID:   "55001",
					SubmitSpec:    JSONMap{"cluster_id": target.ID, "execution_mode": "cluster"},
					ResultPreview: JSONMap{},
					CreatedBy:     1,
				}
				if err := syncSvc.repo.CreateJobInstance(ctx, job); err != nil {
					t.Fatalf("create k8s session job: %v", err)
				}
				p1, err := syncSvc.GetJobLogs(ctx, job.ID, "0", 75, "", "")
				if err != nil {
					t.Fatalf("k8s session GetJobLogs page1: %v", err)
				}
				if len(agentSender.calls) != 0 {
					t.Fatalf("k8s session GetJobLogs must never call agent sender, got %v", agentSender.calls)
				}
				if p1.Source != "k8s-pod" || p1.NextOffset == "" || p1.NextOffset == "0" || strings.Contains(p1.Logs, "99999") {
					t.Fatalf("unexpected k8s session page1 logs: %+v", p1)
				}
				p2, err := syncSvc.GetJobLogs(ctx, job.ID, p1.NextOffset, 65536, "", "error")
				if err != nil {
					t.Fatalf("k8s session GetJobLogs page2: %v", err)
				}
				if !strings.Contains(p2.Logs, "sink write failed") {
					t.Fatalf("expected error line in k8s session page2, got %+v", p2)
				}

			case infra.TypeK8sAppTemplate:
				job := &JobInstance{
					TaskID:        3,
					TaskVersion:   1,
					ClusterID:     target.ID,
					RunType:       RunTypeRun,
					Status:        JobStatusRunning,
					PlatformJobID: "55002",
					EngineJobID:   "55002",
					SubmitSpec: JSONMap{
						"cluster_id":              target.ID,
						submitSpecAppBackendKey:   appBackendNameK8s,
						submitSpecAppIDKey:        "app-logs-run",
						submitSpecAppNamespaceKey: "st-sync",
					},
					ResultPreview: JSONMap{},
					CreatedBy:     1,
				}
				if err := syncSvc.repo.CreateJobInstance(ctx, job); err != nil {
					t.Fatalf("create k8s app job: %v", err)
				}
				p1, err := syncSvc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "0", 90, "", "", k8s.AppRoleMaster, "", 200)
				if err != nil {
					t.Fatalf("k8s app GetJobLogs page1: %v", err)
				}
				if len(agentSender.calls) != 0 {
					t.Fatalf("k8s app GetJobLogs must never call agent sender, got %v", agentSender.calls)
				}
				if p1.NextOffset == "" || p1.NextOffset == "0" || !strings.Contains(p1.Logs, "line-1-") {
					t.Fatalf("unexpected k8s app page1 result: %+v", p1)
				}
				p2, err := syncSvc.GetJobLogsWithAppOptions(ctx, admin, job.ID, p1.NextOffset, 65536, "", "", k8s.AppRoleMaster, "", 200)
				if err != nil {
					t.Fatalf("k8s app GetJobLogs page2: %v", err)
				}
				if !strings.Contains(p2.Logs, "line-3-") {
					t.Fatalf("expected remaining master log in page2, got %+v", p2)
				}
				workerLogs, err := syncSvc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "0", 65536, "", "", k8s.AppRoleWorker, "", 200)
				if err != nil {
					t.Fatalf("k8s app worker GetJobLogs: %v", err)
				}
				if !strings.Contains(workerLogs.Logs, "worker-chunk-processed") || workerLogs.Role != k8s.AppRoleWorker {
					t.Fatalf("unexpected k8s app worker logs: %+v", workerLogs)
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || caps.HasRuntimePods || caps.IsKubernetes || caps.SupportsPodErrorCollection {
					t.Fatalf("unexpected yarn_session log capabilities: %+v", caps)
				}
			}
		})
	}
}

func TestDualSubstrate_LocalExecutionModeInterception(t *testing.T) {
	ctx := context.Background()

	for _, substrate := range dualSubstrateSyncMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			saObj := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{Name: k8s.DefaultSeaTunnelAppServiceAccount, Namespace: "st-sync"},
			}
			db, clusterSvc, syncSvc, rawCS, _, agentSender := newDualSubstrateSyncHarness(t, []runtime.Object{saObj}, nil)
			clusters := seedDualSubstrateSyncClusters(t, ctx, db, clusterSvc)
			target := clusters[substrate]

			task := createPublishedSyncTask(t, ctx, syncSvc, target.ID, "local-mode-"+string(substrate), JSONMap{
				"execution_mode": "local",
			})
			valRes, err := syncSvc.ValidateTask(ctx, task.ID, nil)
			if err != nil {
				t.Fatalf("ValidateTask failed: %v", err)
			}

			hasK8sLocalErr := false
			for _, msg := range valRes.Errors {
				if strings.Contains(msg, "local execution mode is not supported for kubernetes clusters") {
					hasK8sLocalErr = true
					break
				}
			}

			switch substrate {
			case infra.TypeBareMetal:
				if hasK8sLocalErr {
					t.Fatalf("bare_metal must allow local execution mode, got errors: %+v", valRes.Errors)
				}
				_, _ = syncSvc.SubmitTask(ctx, task.ID, 1, nil)
				if len(agentSender.calls) == 0 {
					t.Fatalf("bare_metal local SubmitTask must reach agent command dispatch")
				}

			case infra.TypeK8sSession, infra.TypeK8sAppTemplate:
				if valRes.Valid || !hasK8sLocalErr {
					t.Fatalf("expected kubernetes ValidateTask to reject local mode, got valid=%v errors=%+v", valRes.Valid, valRes.Errors)
				}
				_, submitErr := syncSvc.SubmitTask(ctx, task.ID, 1, nil)
				if submitErr == nil || !strings.Contains(submitErr.Error(), "local execution mode is not supported for kubernetes clusters") {
					t.Fatalf("expected kubernetes SubmitTask to reject local mode, got %v", submitErr)
				}
				if len(agentSender.calls) != 0 {
					t.Fatalf("kubernetes local mode rejection must not invoke agent sender, got %v", agentSender.calls)
				}
				jobsList, _ := rawCS.BatchV1().Jobs("st-sync").List(ctx, metav1.ListOptions{})
				if len(jobsList.Items) != 0 {
					t.Fatalf("kubernetes local mode rejection must not create K8s Jobs")
				}

			case infra.TypeYarnSession:
				if hasK8sLocalErr {
					t.Fatalf("yarn_session must not be misclassified as kubernetes in local-mode check, got errors=%+v", valRes.Errors)
				}
				if infra.IsK8s(string(substrate)) || !infra.IsYarn(string(substrate)) {
					t.Fatalf("unexpected infra classification for yarn_session")
				}
			}
		})
	}
}
