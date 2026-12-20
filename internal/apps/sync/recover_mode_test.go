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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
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

type restoreTestEngineClient struct {
	submitErr       error
	submitRequests  []*EngineSubmitRequest
	overviewByJob   map[string]*EngineCheckpointOverview
	overviewErrByID map[string]error
	jobInfoByJob    map[string]*EngineJobInfo
	stopErr         error
	finished        []*EngineJobListItem
	running         []*EngineJobListItem
}

func (c *restoreTestEngineClient) Submit(ctx context.Context, req *EngineSubmitRequest) (*EngineSubmitResponse, error) {
	copyReq := *req
	c.submitRequests = append(c.submitRequests, &copyReq)
	if c.submitErr != nil {
		return nil, c.submitErr
	}
	return &EngineSubmitResponse{
		JobID:           req.JobID,
		JobName:         req.JobName,
		APIMode:         "v2",
		EndpointBaseURL: req.Endpoint.BaseURL,
	}, nil
}

func (c *restoreTestEngineClient) GetJobInfo(ctx context.Context, endpoint *EngineEndpoint, jobID string) (*EngineJobInfo, error) {
	if info, ok := c.jobInfoByJob[jobID]; ok {
		return info, nil
	}
	return &EngineJobInfo{JobID: jobID}, nil
}

func (c *restoreTestEngineClient) GetJobCheckpointOverview(ctx context.Context, endpoint *EngineEndpoint, jobID string) (*EngineCheckpointOverview, error) {
	if err, ok := c.overviewErrByID[jobID]; ok && err != nil {
		return nil, err
	}
	if ov, ok := c.overviewByJob[jobID]; ok {
		return ov, nil
	}
	return nil, nil
}

func (c *restoreTestEngineClient) GetJobCheckpointHistory(context.Context, *EngineEndpoint, string, *int, int, string) ([]*EngineCheckpointRecord, error) {
	return nil, nil
}

func (c *restoreTestEngineClient) StopJob(context.Context, *EngineEndpoint, string, bool) error {
	return c.stopErr
}

func (c *restoreTestEngineClient) GetJobLogs(context.Context, *EngineEndpoint, string) (string, error) {
	return "", nil
}

func (c *restoreTestEngineClient) ListRunningJobs(context.Context, *EngineEndpoint) ([]*EngineJobListItem, error) {
	return c.running, nil
}

func (c *restoreTestEngineClient) ListFinishedJobs(context.Context, *EngineEndpoint, string) ([]*EngineJobListItem, error) {
	return c.finished, nil
}

func newRestoreTestFixture(t *testing.T, clusterVersion string) (*Service, *restoreTestEngineClient, *Task) {
	t.Helper()
	service := newTestSyncService(t)
	engine := &restoreTestEngineClient{
		overviewByJob:   map[string]*EngineCheckpointOverview{},
		overviewErrByID: map[string]error{},
		jobInfoByJob:    map[string]*EngineJobInfo{},
	}
	service.engineClient = engine
	service.runtimeResolver = staticRuntimeResolver{
		endpoint: &EngineEndpoint{BaseURL: "http://engine:8080", ContextPath: "/api"},
	}
	service.SetClusterVersionProvider(fixedClusterVersionProvider{version: clusterVersion})

	ctx := context.Background()
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{
		NodeType:      string(TaskNodeTypeFolder),
		Name:          "restore_folder",
		ContentFormat: string(ContentFormatHOCON),
	}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      uintPtr(folder.ID),
		NodeType:      string(TaskNodeTypeFile),
		Name:          "restore_task",
		ClusterID:     1,
		EngineVersion: clusterVersion,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       fakeBatchHOCON,
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, _, err := service.PublishTask(ctx, task.ID, "v1", 1); err != nil {
		t.Fatalf("publish task: %v", err)
	}
	return service, engine, task
}

func seedRestoreSourceJob(t *testing.T, service *Service, task *Task, jobID string, status JobStatus, recoveredFrom *uint, startWithSavepoint bool) *JobInstance {
	t.Helper()
	instance := &JobInstance{
		TaskID:                  task.ID,
		TaskVersion:             1,
		RunType:                 RunTypeRun,
		PlatformJobID:           jobID,
		EngineJobID:             jobID,
		RecoveredFromInstanceID: recoveredFrom,
		Status:                  status,
		SubmitSpec: JSONMap{
			"mode":                 string(task.Mode),
			"engine_version":       task.EngineVersion,
			"cluster_id":           task.ClusterID,
			"format":               "hocon",
			"submitted_format":     "hocon",
			"submitted_content":    fakeBatchHOCON,
			"job_name":             "restore_task",
			"platform_job_id":      jobID,
			"start_with_savepoint": startWithSavepoint,
		},
		CreatedBy: 1,
	}
	if recoveredFrom != nil {
		instance.RunType = RunTypeRecover
	}
	if err := service.repo.CreateJobInstance(context.Background(), instance); err != nil {
		t.Fatalf("create source job instance: %v", err)
	}
	return instance
}

func TestRecoverJobRestoreModeByStatusAndVersion(t *testing.T) {
	ctx := context.Background()

	t.Run("3.0+ failed auto uses CHECKPOINT and fresh jobId", func(t *testing.T) {
		service, engine, task := newRestoreTestFixture(t, "3.0.0")
		source := seedRestoreSourceJob(t, service, task, "1001", JobStatusFailed, nil, false)

		recovered, err := service.RecoverJobWithOptions(ctx, source.ID, 1, &RecoverJobOptions{})
		if err != nil {
			t.Fatalf("recover failed: %v", err)
		}
		if len(engine.submitRequests) != 1 {
			t.Fatalf("submit calls = %d, want 1", len(engine.submitRequests))
		}
		req := engine.submitRequests[0]
		if req.RestoreMode != "CHECKPOINT" || req.RestoreSourceJobID != "1001" || req.StartWithSavepoint {
			t.Fatalf("unexpected submit req: %+v", req)
		}
		if req.JobID == "" || req.JobID == "1001" {
			t.Fatalf("expected fresh jobId != 1001, got %q", req.JobID)
		}
		if recovered.PlatformJobID != req.JobID {
			t.Fatalf("recovered.PlatformJobID=%q != req.JobID=%q", recovered.PlatformJobID, req.JobID)
		}
		if got := stringValue(recovered.SubmitSpec, submitSpecRestoreModeKey); got != "CHECKPOINT" {
			t.Fatalf("submit_spec.restore_mode = %q, want CHECKPOINT", got)
		}
		if got := stringValue(recovered.SubmitSpec, submitSpecRestoreSourceJobIDKey); got != "1001" {
			t.Fatalf("submit_spec.restore_source_job_id = %q, want 1001", got)
		}
	})

	t.Run("3.1.0 canceled auto uses CHECKPOINT and fresh jobId", func(t *testing.T) {
		service, engine, task := newRestoreTestFixture(t, "3.1.0")
		source := seedRestoreSourceJob(t, service, task, "1002", JobStatusCanceled, nil, false)

		recovered, err := service.RecoverJobWithOptions(ctx, source.ID, 1, &RecoverJobOptions{RestoreMode: "auto"})
		if err != nil {
			t.Fatalf("recover failed: %v", err)
		}
		req := engine.submitRequests[0]
		if req.RestoreMode != "CHECKPOINT" || req.RestoreSourceJobID != "1002" || req.StartWithSavepoint {
			t.Fatalf("unexpected submit req: %+v", req)
		}
		if req.JobID == "1002" || recovered.PlatformJobID == "1002" {
			t.Fatalf("expected fresh jobId != 1002, got %q", recovered.PlatformJobID)
		}
	})

	t.Run("3.1.0 savepoint_done auto uses SAVEPOINT and reuses jobId", func(t *testing.T) {
		service, engine, task := newRestoreTestFixture(t, "3.1.0")
		source := seedRestoreSourceJob(t, service, task, "1003", JobStatusSavepointDone, nil, false)

		recovered, err := service.RecoverJobWithOptions(ctx, source.ID, 1, nil)
		if err != nil {
			t.Fatalf("recover failed: %v", err)
		}
		req := engine.submitRequests[0]
		if req.RestoreMode != "SAVEPOINT" || req.RestoreSourceJobID != "1003" || !req.StartWithSavepoint {
			t.Fatalf("unexpected submit req: %+v", req)
		}
		if req.JobID != "1003" || recovered.PlatformJobID != "1003" {
			t.Fatalf("expected reused jobId=1003, got req=%q job=%q", req.JobID, recovered.PlatformJobID)
		}
	})

	t.Run("savepoint-recovered failed job before newer periodic checkpoint stays on SAVEPOINT", func(t *testing.T) {
		service, engine, task := newRestoreTestFixture(t, "3.1.0")
		prevID := uint(88)
		source := seedRestoreSourceJob(t, service, task, "1004", JobStatusFailed, &prevID, true)
		engine.overviewByJob["1004"] = &EngineCheckpointOverview{
			JobID: "1004",
			Pipelines: []*EngineCheckpointPipeline{
				{
					PipelineID:      1,
					LatestCompleted: &EngineCheckpoint{CheckpointID: 10, CheckpointType: "SAVEPOINT_TYPE"},
					LatestSavepoint: &EngineCheckpoint{CheckpointID: 10, CheckpointType: "SAVEPOINT_TYPE"},
				},
			},
		}

		recovered, err := service.RecoverJobWithOptions(ctx, source.ID, 1, nil)
		if err != nil {
			t.Fatalf("recover failed: %v", err)
		}
		req := engine.submitRequests[0]
		if req.RestoreMode != "SAVEPOINT" || req.JobID != "1004" || !req.StartWithSavepoint {
			t.Fatalf("expected SAVEPOINT reuse when latest is still savepoint, got req=%+v job=%q", req, recovered.PlatformJobID)
		}
	})

	t.Run("savepoint-recovered failed job after newer periodic checkpoint switches to CHECKPOINT", func(t *testing.T) {
		service, engine, task := newRestoreTestFixture(t, "3.1.0")
		prevID := uint(89)
		source := seedRestoreSourceJob(t, service, task, "1005", JobStatusFailed, &prevID, true)
		engine.overviewByJob["1005"] = &EngineCheckpointOverview{
			JobID: "1005",
			Pipelines: []*EngineCheckpointPipeline{
				{
					PipelineID:      1,
					LatestCompleted: &EngineCheckpoint{CheckpointID: 11, CheckpointType: "CHECKPOINT_TYPE"},
					LatestSavepoint: &EngineCheckpoint{CheckpointID: 10, CheckpointType: "SAVEPOINT_TYPE"},
				},
			},
		}

		recovered, err := service.RecoverJobWithOptions(ctx, source.ID, 1, nil)
		if err != nil {
			t.Fatalf("recover failed: %v", err)
		}
		req := engine.submitRequests[0]
		if req.RestoreMode != "CHECKPOINT" || req.RestoreSourceJobID != "1005" || req.JobID == "1005" || req.StartWithSavepoint {
			t.Fatalf("expected CHECKPOINT fresh jobId when newer periodic checkpoint exists, got req=%+v job=%q", req, recovered.PlatformJobID)
		}
	})

	t.Run("explicit restore_mode overrides auto inference", func(t *testing.T) {
		service, engine, task := newRestoreTestFixture(t, "3.1.0")
		failed := seedRestoreSourceJob(t, service, task, "1006", JobStatusFailed, nil, false)
		recSavepoint, err := service.RecoverJobWithOptions(ctx, failed.ID, 1, &RecoverJobOptions{RestoreMode: "savepoint"})
		if err != nil {
			t.Fatalf("explicit savepoint recover failed: %v", err)
		}
		if req := engine.submitRequests[0]; req.RestoreMode != "SAVEPOINT" || req.JobID != "1006" || !req.StartWithSavepoint {
			t.Fatalf("explicit savepoint req mismatch: %+v", req)
		}
		if err := service.repo.UpdateJobSyncMetadata(ctx, recSavepoint.ID, map[string]any{"status": JobStatusSavepointDone}); err != nil {
			t.Fatalf("mark savepoint_done failed: %v", err)
		}

		recCheckpoint, err := service.RecoverJobWithOptions(ctx, recSavepoint.ID, 1, &RecoverJobOptions{RestoreMode: "checkpoint"})
		if err != nil {
			t.Fatalf("explicit checkpoint recover failed: %v", err)
		}
		if req := engine.submitRequests[1]; req.RestoreMode != "CHECKPOINT" || req.RestoreSourceJobID != "1006" || req.JobID == "1006" || req.StartWithSavepoint {
			t.Fatalf("explicit checkpoint req mismatch: %+v job=%q", req, recCheckpoint.PlatformJobID)
		}
	})

	t.Run("invalid restore_mode returns ErrInvalidRestoreMode", func(t *testing.T) {
		service, _, task := newRestoreTestFixture(t, "3.1.0")
		source := seedRestoreSourceJob(t, service, task, "1007", JobStatusFailed, nil, false)
		_, err := service.RecoverJobWithOptions(ctx, source.ID, 1, &RecoverJobOptions{RestoreMode: "invalid"})
		if !errors.Is(err, ErrInvalidRestoreMode) {
			t.Fatalf("expected ErrInvalidRestoreMode, got %v", err)
		}
	})

	for _, ver := range []string{"2.3.13", ""} {
		name := ver
		if name == "" {
			name = "unknown"
		}
		t.Run("legacy "+name+" falls back to StartWithSavepoint and reused jobId", func(t *testing.T) {
			service, engine, task := newRestoreTestFixture(t, ver)
			failed := seedRestoreSourceJob(t, service, task, "2001", JobStatusFailed, nil, false)
			recFailed, err := service.RecoverJobWithOptions(ctx, failed.ID, 1, &RecoverJobOptions{RestoreMode: "checkpoint"})
			if err != nil {
				t.Fatalf("legacy failed recover: %v", err)
			}
			reqFailed := engine.submitRequests[0]
			if reqFailed.RestoreMode != "" || reqFailed.RestoreSourceJobID != "" || !reqFailed.StartWithSavepoint || reqFailed.JobID != "2001" {
				t.Fatalf("unexpected legacy failed req: %+v", reqFailed)
			}
			if err := service.repo.UpdateJobSyncMetadata(ctx, recFailed.ID, map[string]any{"status": JobStatusSavepointDone}); err != nil {
				t.Fatalf("mark recFailed finished: %v", err)
			}

			recSP, err := service.RecoverJobWithOptions(ctx, recFailed.ID, 1, nil)
			if err != nil {
				t.Fatalf("legacy savepoint_done recover: %v", err)
			}
			reqSP := engine.submitRequests[1]
			if reqSP.RestoreMode != "" || reqSP.RestoreSourceJobID != "" || !reqSP.StartWithSavepoint || reqSP.JobID != "2001" || recSP.PlatformJobID != "2001" {
				t.Fatalf("unexpected legacy savepoint req: %+v", reqSP)
			}
		})
	}
}

func TestCancelJobSavepointSetsDoingSavepointOnZeta(t *testing.T) {
	ctx := context.Background()
	service, _, task := newRestoreTestFixture(t, "3.1.0")
	zeta := seedRestoreSourceJob(t, service, task, "4001", JobStatusRunning, nil, false)
	updated, err := service.CancelJob(ctx, zeta.ID, true)
	if err != nil {
		t.Fatalf("zeta savepoint stop failed: %v", err)
	}
	if updated.Status != JobStatusDoingSavepoint {
		t.Fatalf("zeta status = %s, want %s", updated.Status, JobStatusDoingSavepoint)
	}
	if got := stringValue(updated.ResultPreview, "job_status"); got != "DOING_SAVEPOINT" {
		t.Fatalf("zeta job_status = %q, want DOING_SAVEPOINT", got)
	}

	serviceUnknown, engineUnknown, taskUnknown := newRestoreTestFixture(t, "3.1.0")
	engineUnknown.stopErr = newEngineCallUnknownError(context.DeadlineExceeded, "v2", "http://engine:8080", "http://engine:8080/api/stop-job")
	unknown := seedRestoreSourceJob(t, serviceUnknown, taskUnknown, "4003", JobStatusRunning, nil, false)
	updatedUnknown, err := serviceUnknown.CancelJob(ctx, unknown.ID, true)
	if err != nil {
		t.Fatalf("unknown zeta savepoint stop failed: %v", err)
	}
	if updatedUnknown.Status != JobStatusDoingSavepoint || stringValue(updatedUnknown.ResultPreview, "job_status") != "DOING_SAVEPOINT" {
		t.Fatalf("unknown zeta result = status %s, job_status %q", updatedUnknown.Status, stringValue(updatedUnknown.ResultPreview, "job_status"))
	}

	local := seedRestoreSourceJob(t, service, task, "4002", JobStatusRunning, nil, false)
	local.SubmitSpec["execution_mode"] = "local"
	if err := service.repo.UpdateJobSyncMetadata(ctx, local.ID, map[string]any{"submit_spec": local.SubmitSpec}); err != nil {
		t.Fatalf("mark local execution: %v", err)
	}
	if _, err := service.CancelJob(ctx, local.ID, true); !errors.Is(err, ErrLocalSavepointUnsupported) {
		t.Fatalf("local savepoint stop error = %v, want ErrLocalSavepointUnsupported", err)
	}
	stored := reloadJob(t, service, local.ID)
	if stored.Status != JobStatusRunning {
		t.Fatalf("local status = %s, want running", stored.Status)
	}
}

func TestJobCheckpointEnabledDetection(t *testing.T) {
	cases := []struct {
		name string
		mode TaskMode
		body string
		want bool
	}{
		{name: "streaming always enabled", mode: TaskModeStreaming, body: `{"checkpoint":{"interval":0}}`, want: true},
		{name: "hocon flat positive", mode: TaskModeBatch, body: `checkpoint.interval = 5000`, want: true},
		{name: "hocon nested positive", mode: TaskModeBatch, body: `checkpoint { interval = 5000 }`, want: true},
		{name: "hocon nested quoted positive", mode: TaskModeBatch, body: "env {\n  checkpoint { \"interval\" = \"3000\" }\n}", want: true},
		{name: "hocon hash comment ignored", mode: TaskModeBatch, body: "env {\n  # checkpoint.interval = 5000\n}", want: false},
		{name: "hocon slash comment ignored", mode: TaskModeBatch, body: "env {\n  // checkpoint.interval = 5000\n}", want: false},
		{name: "json nested positive", mode: TaskModeBatch, body: `{"checkpoint":{"interval":3000}}`, want: true},
		{name: "json env flat positive", mode: TaskModeBatch, body: `{"env":{"checkpoint.interval":5000}}`, want: true},
		{name: "json env nested positive", mode: TaskModeBatch, body: `{"env":{"checkpoint":{"interval":3000}}}`, want: true},
		{name: "json env string positive", mode: TaskModeBatch, body: `{"env":{"checkpoint.interval":"5000"}}`, want: true},
		{name: "json env flat zero", mode: TaskModeBatch, body: `{"env":{"checkpoint.interval":0}}`, want: false},
		{name: "json env disabled ignores source", mode: TaskModeBatch, body: `{"env":{"checkpoint":{"interval":0}},"source":[{"checkpoint":{"interval":5000}}]}`, want: false},
		{name: "json flat zero", mode: TaskModeBatch, body: `{"checkpoint.interval":0}`, want: false},
		{name: "hocon zero", mode: TaskModeBatch, body: `checkpoint { interval = 0 }`, want: false},
		{name: "batch missing", mode: TaskModeBatch, body: `env {}`, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jobCheckpointEnabled(tc.mode, []byte(tc.body)); got != tc.want {
				t.Fatalf("jobCheckpointEnabled(%s, %q) = %v, want %v", tc.mode, tc.body, got, tc.want)
			}
		})
	}
}

func TestRecoverCheckpointUnknownOutcomeConfirmsImmediateTerminal(t *testing.T) {
	ctx := context.Background()
	service, engine, task := newRestoreTestFixture(t, "3.1.0")
	source := seedRestoreSourceJob(t, service, task, "3001", JobStatusFailed, nil, false)

	engine.submitErr = unknownSubmitErr()
	recovered, err := service.RecoverJobWithOptions(ctx, source.ID, 1, &RecoverJobOptions{RestoreMode: "checkpoint"})
	if err != nil {
		t.Fatalf("unknown checkpoint recover failed: %v", err)
	}
	if isRecoverRun(recovered) || reusesPreviousEngineJobID(recovered) {
		t.Fatalf("checkpoint recover with fresh jobId must not report reusesPreviousEngineJobID=true")
	}
	if !submitOutcomeIsUnknown(recovered) || recovered.EngineJobID == "3001" {
		t.Fatalf("expected unknown outcome with fresh engine jobId, got id=%q status=%s", recovered.EngineJobID, recovered.Status)
	}

	engine.finished = []*EngineJobListItem{{JobID: recovered.EngineJobID, JobStatus: "FAILED", ErrorMsg: "immediate failure"}}
	engine.jobInfoByJob[recovered.EngineJobID] = &EngineJobInfo{JobID: recovered.EngineJobID, JobStatus: "FAILED", ErrorMsg: "immediate failure"}
	service.reconcileClusterJobs(ctx, 1, []*JobInstance{recovered})

	stored := reloadJob(t, service, recovered.ID)
	if stored.Status != JobStatusFailed {
		t.Fatalf("immediate terminal state for fresh checkpoint jobId must confirm immediately, got status=%s", stored.Status)
	}
	if submitOutcomeIsUnknown(stored) {
		t.Fatalf("submit_outcome must no longer be unknown after confirmation")
	}
}

func TestRecoverK8sApplicationRestoreMode(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&clusterapp.Cluster{},
		&clusterapp.ClusterNode{},
		&installerapp.ContainerRegistry{},
		&Task{},
		&TaskVersion{},
		&JobInstance{},
		&JobTable{},
		&TaskSchedulerBinding{},
		&GlobalVariable{},
		&EngineEventChannel{},
		&EngineEvent{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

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

	clusterSvc := clusterapp.NewService(clusterapp.NewRepository(db), nil, &clusterapp.ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	clusterSvc.SetK8sDependencies(k8sMgr, func(string) ([]byte, error) { return []byte("jar"), nil }, func(context.Context, uint) (bool, error) { return true, nil })
	tplRes, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:           "app-tpl-restore",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.0",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create app template: %v", err)
	}

	syncSvc := NewService(NewRepository(db))
	syncSvc.SetApplicationClusterProvider(clusterSvc)
	syncSvc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	folder, err := syncSvc.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "k8s-app-restore"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := syncSvc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "app-restore-job",
		ClusterID:     tplRes.Cluster.ID,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, _, err := syncSvc.PublishTask(ctx, task.ID, "v1", 1); err != nil {
		t.Fatalf("publish: %v", err)
	}

	initial, err := syncSvc.SubmitTask(ctx, task.ID, 1, nil)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	canceled, err := syncSvc.CancelJob(ctx, initial.ID, false)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}

	if _, err := syncSvc.RecoverJobWithOptions(ctx, canceled.ID, 1, &RecoverJobOptions{RestoreMode: "savepoint"}); !errors.Is(err, ErrApplicationSavepointRestoreUnsupported) {
		t.Fatalf("expected ErrApplicationSavepointRestoreUnsupported, got %v", err)
	}

	autoRecovered, err := syncSvc.RecoverJobWithOptions(ctx, canceled.ID, 1, nil)
	if err != nil {
		t.Fatalf("auto recover failed: %v", err)
	}
	if autoRecovered.PlatformJobID == canceled.PlatformJobID {
		t.Fatalf("expected fresh platform_job_id, got %q", autoRecovered.PlatformJobID)
	}
	if got := stringValue(autoRecovered.SubmitSpec, submitSpecRestoreJobIDKey); got != canceled.EngineJobID {
		t.Fatalf("restore_job_id = %q, want %q", got, canceled.EngineJobID)
	}
	if got := stringValue(autoRecovered.SubmitSpec, submitSpecRestoreModeKey); got != "CHECKPOINT" {
		t.Fatalf("restore_mode = %q, want CHECKPOINT", got)
	}
	if got := stringValue(autoRecovered.SubmitSpec, submitSpecRestoreSourceJobIDKey); got != canceled.EngineJobID {
		t.Fatalf("restore_source_job_id = %q, want %q", got, canceled.EngineJobID)
	}

	if err := syncSvc.repo.UpdateJobSyncMetadata(ctx, autoRecovered.ID, map[string]any{"status": JobStatusFailed}); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	cpRecovered, err := syncSvc.RecoverJobWithOptions(ctx, canceled.ID, 1, &RecoverJobOptions{RestoreMode: "checkpoint"})
	if err != nil {
		t.Fatalf("explicit checkpoint recover failed: %v", err)
	}
	if stringValue(cpRecovered.SubmitSpec, submitSpecRestoreModeKey) != "CHECKPOINT" {
		t.Fatalf("restore_mode = %q, want CHECKPOINT", stringValue(cpRecovered.SubmitSpec, submitSpecRestoreModeKey))
	}
}

func TestClassifyRestoreSubmitErrorAndErrorCode(t *testing.T) {
	zhCtx := locale.WithLocale(context.Background(), locale.ZH)
	enCtx := locale.WithLocale(context.Background(), locale.EN)
	rawErr := errors.New("submit failed: No checkpoint found for jobId=100")

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{name: "zh", ctx: zhCtx},
		{name: "en", ctx: enCtx},
	} {
		err := classifyRestoreSubmitError(tc.ctx, RunTypeRecover, "CHECKPOINT", JobStatusCanceled, rawErr)
		if !errors.Is(err, ErrRestoreCheckpointNotFound) {
			t.Fatalf("%s canceled expected ErrRestoreCheckpointNotFound, got %v", tc.name, err)
		}
		if code := syncErrorCode(err); code != ErrorCodeRestoreCheckpointNotFound {
			t.Fatalf("%s syncErrorCode = %q, want %q", tc.name, code, ErrorCodeRestoreCheckpointNotFound)
		}
		if !strings.Contains(err.Error(), "checkpoint.retain-after-job-cancelled=true") {
			t.Fatalf("%s canceled error must mention retain-after-job-cancelled, got %q", tc.name, err.Error())
		}
	}

	failedErr := classifyRestoreSubmitError(zhCtx, RunTypeRecover, "CHECKPOINT", JobStatusFailed, rawErr)
	if !errors.Is(failedErr, ErrRestoreCheckpointNotFound) {
		t.Fatalf("failed expected ErrRestoreCheckpointNotFound, got %v", failedErr)
	}
	if strings.Contains(failedErr.Error(), "retain-after-job-cancelled") {
		t.Fatalf("failed error must not mention retain-after-job-cancelled, got %q", failedErr.Error())
	}
	if !strings.Contains(failedErr.Error(), "Checkpoint") {
		t.Fatalf("failed error must mention Checkpoint, got %q", failedErr.Error())
	}

	spErr := classifyRestoreSubmitError(enCtx, RunTypeRecover, "SAVEPOINT", JobStatusSavepointDone, errors.New("No savepoint found for jobId=100"))
	if !errors.Is(spErr, ErrRestoreCheckpointNotFound) {
		t.Fatalf("savepoint expected ErrRestoreCheckpointNotFound, got %v", spErr)
	}
	if !strings.Contains(strings.ToLower(spErr.Error()), "savepoint") {
		t.Fatalf("savepoint error must mention savepoint, got %q", spErr.Error())
	}

	unknownErr := unknownSubmitErr()
	gotUnknown := classifyRestoreSubmitError(enCtx, RunTypeRecover, "CHECKPOINT", JobStatusFailed, unknownErr)
	if errors.Is(gotUnknown, ErrRestoreCheckpointNotFound) {
		t.Fatalf("EngineCallUnknownError must not be wrapped into RestoreCheckpointNotFoundError")
	}
	if !errors.Is(gotUnknown, unknownErr) {
		t.Fatalf("expected original EngineCallUnknownError, got %v", gotUnknown)
	}
}

func TestRecoverJobHandlerRestoreMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service, engine, task := newRestoreTestFixture(t, "3.1.0")
	source := seedRestoreSourceJob(t, service, task, "4001", JobStatusSavepointDone, nil, false)

	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "owner", IsAdmin: true, IsActive: true})
		c.Next()
	})
	router.POST("/api/v1/sync/jobs/:id/recover", handler.RecoverJob)

	doRecover := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sync/jobs/"+strconv.Itoa(int(source.ID))+"/recover", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp
	}

	badResp := doRecover(`{"restore_mode":"bad"}`)
	if badResp.Code != http.StatusBadRequest {
		t.Fatalf("invalid restore_mode expected 400, got %d: %s", badResp.Code, badResp.Body.String())
	}

	engine.submitErr = errors.New("submit job failed: status=500 body=No checkpoint found for jobId=4001")
	notFoundResp := doRecover(`{"restore_mode":"checkpoint"}`)
	if notFoundResp.Code != http.StatusConflict {
		t.Fatalf("missing checkpoint expected 409, got %d: %s", notFoundResp.Code, notFoundResp.Body.String())
	}
	var errPayload JobResponse
	if err := json.Unmarshal(notFoundResp.Body.Bytes(), &errPayload); err != nil {
		t.Fatalf("decode 409 response: %v", err)
	}
	if errPayload.ErrorCode != ErrorCodeRestoreCheckpointNotFound {
		t.Fatalf("error_code = %q, want %q", errPayload.ErrorCode, ErrorCodeRestoreCheckpointNotFound)
	}

	engine.submitErr = nil
	okResp := doRecover(`{"restore_mode":"checkpoint"}`)
	if okResp.Code != http.StatusOK {
		t.Fatalf("valid checkpoint recover expected 200, got %d: %s", okResp.Code, okResp.Body.String())
	}
	var okPayload JobResponse
	if err := json.Unmarshal(okResp.Body.Bytes(), &okPayload); err != nil {
		t.Fatalf("decode 200 response: %v", err)
	}
	if okPayload.Data == nil || okPayload.Data.PlatformJobID == "4001" {
		t.Fatalf("expected fresh platform_job_id != 4001, got %+v", okPayload.Data)
	}
	if got := stringValue(okPayload.Data.SubmitSpec, submitSpecRestoreModeKey); got != "CHECKPOINT" {
		t.Fatalf("submit_spec.restore_mode = %q, want CHECKPOINT", got)
	}
}
