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
	"hash/fnv"
	"strconv"
	"strings"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

const (
	submitSpecAppBackendKey      = "execution_backend"
	submitSpecAppIDKey           = "application_id"
	submitSpecAppNamespaceKey    = "application_namespace"
	submitSpecEphemeralClusterID = "ephemeral_cluster_id"
	submitSpecRestoreJobIDKey    = "restore_job_id"
	appBackendNameK8s            = "kubernetes_application"
)

type ApplicationClusterProvider interface {
	Get(ctx context.Context, id uint) (*clusterapp.Cluster, error)
	RegisterEphemeralAppCluster(ctx context.Context, req *clusterapp.RegisterEphemeralAppClusterRequest) (*clusterapp.Cluster, error)
	UpdateEphemeralAppClusterStatus(ctx context.Context, clusterID uint, status clusterapp.ClusterStatus, masterPodName, masterPodIP string, finishedAt *time.Time) error
}

type ApplicationSubmitInput struct {
	Cluster         *clusterapp.Cluster
	Task            *Task
	PlatformJobID   string
	RestoreJobID    string
	JobName         string
	JobConfig       string
	Overrides       *k8s.ApplicationJobOverrides
	SyncJobInstance uint
}

type ApplicationSubmitOutput struct {
	ApplicationID  string
	Namespace      string
	EngineJobID    string
	MasterHTTPPort int
	AccessMode     k8s.AccessMode
	Warnings       []string
}

type ApplicationObserveResult struct {
	JobID          uint
	Status         JobStatus
	RuntimeStatus  string
	ErrorMessage   string
	MasterPodName  string
	MasterPodIP    string
	EngineJobInfo  *EngineJobInfo
	FinishedAt     *time.Time
	ClusterStatus  clusterapp.ClusterStatus
	ObserveMissing bool
}

type ApplicationCancelOutput struct {
	// Completed 为 true 表示作业已在平台侧立即终止；false 表示正在 Savepoint 停止中需等对账确认。
	// Completed=true means the application was terminated immediately; false means stop-with-savepoint is in progress.
	Completed bool
}

type ApplicationK8sEvent struct {
	Type           string `json:"type"`
	Reason         string `json:"reason"`
	Message        string `json:"message"`
	InvolvedKind   string `json:"involved_kind"`
	InvolvedName   string `json:"involved_name"`
	Count          int32  `json:"count"`
	FirstTimestamp string `json:"first_timestamp,omitempty"`
	LastTimestamp  string `json:"last_timestamp,omitempty"`
}

type JobK8sEventsResult struct {
	ApplicationID string                `json:"application_id,omitempty"`
	Namespace     string                `json:"namespace,omitempty"`
	Events        []ApplicationK8sEvent `json:"events"`
}

type ApplicationBackend interface {
	Name() string
	Supports(infraType string) bool
	Submit(ctx context.Context, input *ApplicationSubmitInput) (*ApplicationSubmitOutput, error)
	ReconcileBatch(ctx context.Context, template *clusterapp.Cluster, jobs []*JobInstance) ([]*ApplicationObserveResult, error)
	Cancel(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, stopWithSavepoint bool) (*ApplicationCancelOutput, error)
	GetLogs(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, role, podName string, tailLines int, keyword, level string) (*JobLogsResult, error)
	GetEvents(ctx context.Context, template *clusterapp.Cluster, job *JobInstance) ([]ApplicationK8sEvent, error)
}

func (s *Service) SetApplicationClusterProvider(provider ApplicationClusterProvider) {
	s.appClusterProvider = provider
}

func (s *Service) RegisterApplicationBackend(backend ApplicationBackend) {
	if backend == nil {
		return
	}
	s.appBackends = append(s.appBackends, backend)
}

func submitSpecApplicationBackend(spec JSONMap) string {
	return strings.TrimSpace(stringValue(spec, submitSpecAppBackendKey))
}

func isApplicationJob(job *JobInstance) bool {
	return job != nil && submitSpecApplicationBackend(job.SubmitSpec) != ""
}

func (s *Service) validateTargetClusterAllowed(ctx context.Context, clusterID uint) error {
	if s == nil || s.appClusterProvider == nil || clusterID == 0 {
		return nil
	}
	clusterObj, err := s.appClusterProvider.Get(ctx, clusterID)
	if err != nil || clusterObj == nil {
		return nil
	}
	if clusterObj.AutoRegistered || clusterObj.IsK8sAppInstance() {
		return ErrEphemeralClusterTargetForbidden
	}
	return nil
}

func (s *Service) applicationBackendForCluster(ctx context.Context, clusterID uint) (ApplicationBackend, *clusterapp.Cluster) {
	if s == nil || s.appClusterProvider == nil || len(s.appBackends) == 0 || clusterID == 0 {
		return nil, nil
	}
	clusterObj, err := s.appClusterProvider.Get(ctx, clusterID)
	if err != nil || clusterObj == nil {
		return nil, nil
	}
	for _, b := range s.appBackends {
		if b != nil && b.Supports(clusterObj.InfraType) {
			return b, clusterObj
		}
	}
	return nil, clusterObj
}

func (s *Service) applicationBackendForJob(ctx context.Context, job *JobInstance) (ApplicationBackend, *clusterapp.Cluster) {
	if s == nil || job == nil {
		return nil, nil
	}
	backendName := submitSpecApplicationBackend(job.SubmitSpec)
	if backendName == "" {
		return nil, nil
	}
	clusterID := clusterIDForJob(ctx, s, job, nil)
	var clusterObj *clusterapp.Cluster
	if s.appClusterProvider != nil && clusterID > 0 {
		if c, err := s.appClusterProvider.Get(ctx, clusterID); err == nil {
			clusterObj = c
		}
	}
	for _, b := range s.appBackends {
		if b != nil && b.Name() == backendName {
			return b, clusterObj
		}
	}
	return nil, clusterObj
}

func extractTaskApplicationOverrides(def JSONMap, runtimeOv *k8s.ApplicationJobOverrides) *k8s.ApplicationJobOverrides {
	var merged k8s.ApplicationJobOverrides
	hasAny := false
	if def != nil {
		if raw, ok := def["k8s_application"]; ok && raw != nil {
			if data, err := json.Marshal(raw); err == nil {
				if err := json.Unmarshal(data, &merged); err == nil {
					hasAny = true
				}
			}
		}
	}
	if runtimeOv != nil {
		if data, err := json.Marshal(runtimeOv); err == nil {
			_ = json.Unmarshal(data, &merged)
			hasAny = true
		}
	}
	if !hasAny {
		return nil
	}
	return &merged
}

func (s *Service) submitApplicationTaskInstance(
	ctx context.Context,
	backend ApplicationBackend,
	template *clusterapp.Cluster,
	task *Task,
	createdBy uint,
	runType RunType,
	platformJobID string,
	startWithSavepoint bool,
	recoveredFrom *uint,
	submitBody []byte,
	submitFormat string,
	jobName string,
	opts *SubmitOptions,
) (*JobInstance, error) {
	ctx = context.WithoutCancel(ctx)
	restoreJobID := ""
	if opts != nil {
		restoreJobID = strings.TrimSpace(opts.RestoreJobID)
	}
	var runtimeOverrides *k8s.ApplicationJobOverrides
	if opts != nil {
		runtimeOverrides = opts.ApplicationOverrides
	}
	overrides := extractTaskApplicationOverrides(task.Definition, runtimeOverrides)

	out, err := backend.Submit(ctx, &ApplicationSubmitInput{
		Cluster:       template,
		Task:          task,
		PlatformJobID: platformJobID,
		RestoreJobID:  restoreJobID,
		JobName:       jobName,
		JobConfig:     string(submitBody),
		Overrides:     overrides,
	})
	if err != nil {
		failedInst := &JobInstance{
			TaskID:        task.ID,
			RunType:       runType,
			PlatformJobID: platformJobID,
			SubmitSpec: JSONMap{
				"cluster_id":     task.ClusterID,
				"trigger_source": triggerSourceForSubmit(runType, opts),
			},
		}
		s.recordFailedDolphinSubmit(ctx, failedInst, err)
		s.reportSubmitFailed(ctx, task, failedInst, err)
		return nil, err
	}

	now := time.Now()
	spec := JSONMap{
		"mode":                    task.Mode,
		"engine_version":          defaultString(task.EngineVersion, template.Version),
		"cluster_id":              task.ClusterID,
		"format":                  submitFormat,
		"submitted_content":       string(submitBody),
		"submitted_format":        submitFormat,
		"job_name":                jobName,
		"trigger_source":          triggerSourceForSubmit(runType, opts),
		"platform_job_id":         platformJobID,
		"start_with_savepoint":    startWithSavepoint,
		submitSpecAppBackendKey:   backend.Name(),
		submitSpecAppIDKey:        out.ApplicationID,
		submitSpecAppNamespaceKey: out.Namespace,
		submitStopTimeoutSecsKey:  int(effectiveStopTimeout(task) / time.Second),
	}
	if restoreJobID != "" {
		spec[submitSpecRestoreJobIDKey] = restoreJobID
	}
	if len(out.Warnings) > 0 {
		spec["application_warnings"] = out.Warnings
	}

	instance := &JobInstance{
		TaskID:                  task.ID,
		TaskVersion:             task.CurrentVersion,
		RunType:                 runType,
		PlatformJobID:           platformJobID,
		EngineJobID:             out.EngineJobID,
		RecoveredFromInstanceID: recoveredFrom,
		Status:                  JobStatusPending,
		SubmitSpec:              spec,
		ResultPreview: JSONMap{
			"job_id":     out.EngineJobID,
			"job_name":   jobName,
			"job_status": "DEPLOYING",
		},
		StartedAt: &now,
		CreatedBy: createdBy,
	}
	applySubmitOptionsToInstance(instance, opts)
	if err := s.repo.CreateJobInstance(ctx, instance); err != nil {
		return nil, err
	}

	// 自动注册临时实例记录（Boundary #3：sync_job_instances.cluster_id 仍指向父模板，临时实例 ID 放 submit_spec）。
	// Register ephemeral cluster row (Boundary #3: job.cluster_id stays on the parent template).
	if s.appClusterProvider != nil && template != nil {
		tplCfg := template.K8sApplicationConfig()
		retentionHours := 24
		image := ""
		hostID := uint(0)
		if tplCfg != nil {
			retentionHours = tplCfg.EphemeralRetentionHours
			image = tplCfg.Image
			hostID = tplCfg.HostID
		} else if template.K8sHostID != nil {
			hostID = *template.K8sHostID
		}
		if eph, regErr := s.appClusterProvider.RegisterEphemeralAppCluster(ctx, &clusterapp.RegisterEphemeralAppClusterRequest{
			TemplateClusterID:       template.ID,
			SyncJobInstanceID:       instance.ID,
			ApplicationID:           out.ApplicationID,
			HostID:                  hostID,
			Namespace:               out.Namespace,
			AccessMode:              out.AccessMode,
			Version:                 template.Version,
			Image:                   image,
			MasterHTTPPort:          out.MasterHTTPPort,
			JobMode:                 string(task.Mode),
			EphemeralRetentionHours: retentionHours,
		}); regErr == nil && eph != nil {
			instance.SubmitSpec[submitSpecEphemeralClusterID] = eph.ID
			_ = s.repo.UpdateJobStatus(ctx, instance.ID, []JobStatus{JobStatusPending, JobStatusRunning}, map[string]any{
				"submit_spec": instance.SubmitSpec,
			})
		} else if regErr != nil {
			logger.WarnF(ctx, "[Sync] register ephemeral cluster for app %s failed: %v", out.ApplicationID, regErr)
		}
	}

	s.reportSubmitSucceeded(ctx, task, instance)
	return instance, nil
}

func (s *Service) reconcileApplicationClusterJobs(ctx context.Context, clusterID uint, jobs []*JobInstance) error {
	if len(jobs) == 0 {
		return nil
	}
	backend, template := s.applicationBackendForCluster(ctx, clusterID)
	if backend == nil || template == nil {
		for _, job := range jobs {
			s.recordJobSyncFailure(ctx, job)
		}
		return errReconcileNoEndpoint
	}
	results, err := backend.ReconcileBatch(ctx, template, jobs)
	if err != nil {
		for _, job := range jobs {
			s.recordJobSyncFailure(ctx, job)
		}
		return err
	}
	byID := make(map[uint]*JobInstance, len(jobs))
	for _, j := range jobs {
		if j != nil {
			byID[j.ID] = j
		}
	}
	for _, obs := range results {
		if obs == nil {
			continue
		}
		job := byID[obs.JobID]
		if job == nil {
			continue
		}
		_, _ = s.applyApplicationObservation(ctx, job, obs)
	}
	return nil
}

func (s *Service) refreshApplicationJob(ctx context.Context, instance *JobInstance) (*JobInstance, error) {
	if instance == nil || isFinalNormalizedJobStatus(instance.Status) {
		return instance, nil
	}
	backend, template := s.applicationBackendForJob(ctx, instance)
	if backend == nil || template == nil {
		return instance, nil
	}
	results, err := backend.ReconcileBatch(ctx, template, []*JobInstance{instance})
	if err != nil || len(results) == 0 || results[0] == nil {
		if err != nil {
			s.recordJobSyncFailure(ctx, instance)
		}
		return instance, nil
	}
	return s.applyApplicationObservation(ctx, instance, results[0])
}

func (s *Service) applyApplicationObservation(ctx context.Context, instance *JobInstance, obs *ApplicationObserveResult) (*JobInstance, error) {
	if instance == nil || obs == nil {
		return instance, nil
	}
	previousStatus := instance.Status
	nextStatus := obs.Status
	if isFinalNormalizedJobStatus(previousStatus) {
		return instance, nil
	}
	// 状态防倒退保护（遵循 execution-security-guidelines.md §1.1）。
	// Status regression guard per execution-security-guidelines.md §1.1.
	if previousStatus == JobStatusRunning && nextStatus == JobStatusPending {
		nextStatus = JobStatusRunning
	}
	if isCancellingJobStatus(previousStatus) && (nextStatus == JobStatusPending || nextStatus == JobStatusRunning) {
		nextStatus = previousStatus
	}
	if obs.ObserveMissing {
		if isCancellingJobStatus(previousStatus) {
			nextStatus = JobStatusCanceled
		} else {
			nextStatus = JobStatusFailed
			if obs.ErrorMessage == "" {
				obs.ErrorMessage = "Kubernetes Application Job not found (deleted or expired)"
			}
		}
	}

	now := time.Now().UTC()
	updates := map[string]any{
		"last_synced_at":  &now,
		"sync_state":      JobSyncStateOK,
		"sync_fail_count": 0,
	}
	if obs.EngineJobInfo != nil {
		instance.ResultPreview = mergeJobRuntimeInfo(instance.ResultPreview, obs.EngineJobInfo)
	} else {
		if instance.ResultPreview == nil {
			instance.ResultPreview = JSONMap{}
		}
		if obs.RuntimeStatus != "" {
			instance.ResultPreview["job_status"] = obs.RuntimeStatus
		}
		if obs.MasterPodName != "" {
			instance.ResultPreview["master_pod_name"] = obs.MasterPodName
		}
		if obs.MasterPodIP != "" {
			instance.ResultPreview["master_pod_ip"] = obs.MasterPodIP
		}
	}
	updates["result_preview"] = instance.ResultPreview
	updates["status"] = nextStatus
	if obs.ErrorMessage != "" {
		updates["error_message"] = obs.ErrorMessage
		instance.ErrorMessage = obs.ErrorMessage
	}
	var finishedAt *time.Time
	if isFinalNormalizedJobStatus(nextStatus) {
		if obs.FinishedAt != nil {
			finishedAt = obs.FinishedAt
		} else {
			finishedAt = &now
		}
		updates["finished_at"] = finishedAt
		instance.FinishedAt = finishedAt
	}

	if err := s.repo.UpdateJobStatus(ctx, instance.ID, []JobStatus{previousStatus}, updates); err != nil {
		if errors.Is(err, ErrJobStatusChanged) {
			return s.repo.GetJobInstanceByID(ctx, instance.ID)
		}
		return instance, err
	}
	instance.Status = nextStatus
	instance.LastSyncedAt = &now
	instance.SyncState = JobSyncStateOK
	instance.SyncFailCount = 0

	if ephID := uintValue(instance.SubmitSpec, submitSpecEphemeralClusterID); ephID > 0 && s.appClusterProvider != nil {
		clusterStatus := obs.ClusterStatus
		if clusterStatus == "" {
			switch nextStatus {
			case JobStatusRunning, JobStatusDoingSavepoint, JobStatusCancelling:
				clusterStatus = clusterapp.ClusterStatusRunning
			case JobStatusSuccess, JobStatusCanceled, JobStatusSavepointDone:
				clusterStatus = clusterapp.ClusterStatusStopped
			case JobStatusFailed:
				clusterStatus = clusterapp.ClusterStatusError
			default:
				clusterStatus = clusterapp.ClusterStatusDeploying
			}
		}
		_ = s.appClusterProvider.UpdateEphemeralAppClusterStatus(ctx, ephID, clusterStatus, obs.MasterPodName, obs.MasterPodIP, finishedAt)
	}

	_ = s.syncExecutionFromJob(ctx, instance)
	if previousStatus != nextStatus {
		s.reportJobTransition(ctx, instance, previousStatus)
	}
	return instance, nil
}

func (s *Service) GetJobK8sEventsForActor(ctx context.Context, actor executionapp.Actor, id uint) (*JobK8sEventsResult, error) {
	instance, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.GetJobK8sEvents(ctx, instance)
}

func (s *Service) GetJobK8sEvents(ctx context.Context, instance *JobInstance) (*JobK8sEventsResult, error) {
	res := &JobK8sEventsResult{Events: []ApplicationK8sEvent{}}
	if instance == nil {
		return res, nil
	}
	res.ApplicationID = strings.TrimSpace(stringValue(instance.SubmitSpec, submitSpecAppIDKey))
	res.Namespace = strings.TrimSpace(stringValue(instance.SubmitSpec, submitSpecAppNamespaceKey))
	backend, template := s.applicationBackendForJob(ctx, instance)
	if backend == nil || template == nil {
		return res, nil
	}
	events, err := backend.GetEvents(ctx, template, instance)
	if err != nil {
		return nil, err
	}
	if events != nil {
		res.Events = events
	}
	return res, nil
}

func (s *Service) GetJobLogsWithAppOptions(ctx context.Context, actor executionapp.Actor, id uint, offset string, limitBytes int, keyword, level, role, podName string, tailLines int) (*JobLogsResult, error) {
	instance, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	s.markJobWatched(id)
	if isApplicationJob(instance) {
		backend, template := s.applicationBackendForJob(ctx, instance)
		if backend != nil && template != nil {
			res, logErr := backend.GetLogs(ctx, template, instance, role, podName, tailLines, keyword, level)
			if logErr != nil {
				return nil, logErr
			}
			return attachJobMetricsLog(res, instance), nil
		}
	}
	return s.GetJobLogs(ctx, id, offset, limitBytes, keyword, level)
}


// K8sApplicationBackend 实现基于纯 Go STIP-41 提交器的 Kubernetes Application 执行后端。
// K8sApplicationBackend implements ApplicationBackend using the pure-Go STIP-41 K8s submitter.
type K8sApplicationBackend struct {
	k8sManager   *k8s.ClientManager
	engineClient EngineClient
}

func NewK8sApplicationBackend(k8sManager *k8s.ClientManager, engineClient EngineClient) *K8sApplicationBackend {
	return &K8sApplicationBackend{k8sManager: k8sManager, engineClient: engineClient}
}

func (b *K8sApplicationBackend) Name() string { return appBackendNameK8s }

func (b *K8sApplicationBackend) Supports(infraType string) bool {
	return infra.Effective(infraType) == string(infra.TypeK8sAppTemplate)
}

func parsePositiveEngineJobID(raw string) int64 {
	if v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && v > 0 {
		return v
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(raw))
	val := int64(h.Sum64() & 0x7fffffffffffffff)
	if val <= 0 {
		val = time.Now().UnixNano()
	}
	return val
}

func (b *K8sApplicationBackend) Submit(ctx context.Context, input *ApplicationSubmitInput) (*ApplicationSubmitOutput, error) {
	if b.k8sManager == nil {
		return nil, errors.New("sync: k8s client manager not configured")
	}
	if input == nil || input.Cluster == nil {
		return nil, errors.New("sync: application template cluster is required")
	}
	tplCfg := input.Cluster.K8sApplicationConfig()
	if tplCfg == nil {
		return nil, errors.New("sync: cluster does not carry valid kubernetes_application config")
	}
	jobIDNum := parsePositiveEngineJobID(input.PlatformJobID)
	var restorePtr *int64
	if strings.TrimSpace(input.RestoreJobID) != "" {
		rid := parsePositiveEngineJobID(input.RestoreJobID)
		restorePtr = &rid
	}
	appName := strings.TrimSpace(input.JobName)
	if appName == "" && input.Task != nil {
		appName = strings.TrimSpace(input.Task.Name)
	}
	if appName == "" {
		appName = "seatunnel"
	}

	appMgr := k8s.NewApplicationManager(b.k8sManager)
	res, err := appMgr.SubmitApplication(ctx, &k8s.ApplicationSubmitRequest{
		Template:          tplCfg,
		Overrides:         input.Overrides,
		ApplicationName:   appName,
		JobID:             jobIDNum,
		RestoreJobID:      restorePtr,
		JobConfig:         input.JobConfig,
		TemplateClusterID: input.Cluster.ID,
		SyncJobInstanceID: input.SyncJobInstance,
	})
	if err != nil {
		return nil, err
	}
	httpPort := 0
	effective := tplCfg.CloneWithOverrides(input.Overrides)
	if effective.MasterHTTPPort != nil && *effective.MasterHTTPPort > 0 {
		httpPort = *effective.MasterHTTPPort
	}
	return &ApplicationSubmitOutput{
		ApplicationID:  res.ApplicationID,
		Namespace:      res.Namespace,
		EngineJobID:    strconv.FormatInt(jobIDNum, 10),
		MasterHTTPPort: httpPort,
		AccessMode:     effective.AccessMode,
		Warnings:       res.Warnings,
	}, nil
}

func (b *K8sApplicationBackend) ReconcileBatch(ctx context.Context, template *clusterapp.Cluster, jobs []*JobInstance) ([]*ApplicationObserveResult, error) {
	if b.k8sManager == nil || template == nil {
		return nil, errors.New("sync: k8s application reconciler dependencies missing")
	}
	tplCfg := template.K8sApplicationConfig()
	if tplCfg == nil {
		return nil, errors.New("sync: invalid kubernetes application template config")
	}
	appMgr := k8s.NewApplicationManager(b.k8sManager)
	listed, err := appMgr.ListApplications(ctx, tplCfg.HostID, tplCfg.Namespace, "")
	if err != nil {
		return nil, err
	}
	out := make([]*ApplicationObserveResult, 0, len(jobs))
	for _, job := range jobs {
		if job == nil {
			continue
		}
		appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
		if appID == "" {
			continue
		}
		st, found := listed[appID]
		if !found || st == nil {
			ns := defaultString(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)), tplCfg.Namespace)
			if single, getErr := appMgr.GetApplicationStatus(ctx, tplCfg.HostID, ns, appID); getErr == nil && single != nil && single.State != k8s.AppStateUnknown {
				st = single
				found = true
			}
		}
		if !found || st == nil {
			out = append(out, &ApplicationObserveResult{
				JobID:          job.ID,
				Status:         JobStatusFailed,
				RuntimeStatus:  "UNKNOWN",
				ClusterStatus:  clusterapp.ClusterStatusStopped,
				ObserveMissing: true,
			})
			continue
		}

		obs := &ApplicationObserveResult{
			JobID:         job.ID,
			RuntimeStatus: string(st.State),
			MasterPodName: st.MasterPodName,
			MasterPodIP:   st.MasterPodIP,
			ErrorMessage:  st.FailureReason,
			FinishedAt:    st.CompletionTime,
		}
		switch st.State {
		case k8s.AppStateRunning:
			obs.Status = JobStatusRunning
			obs.ClusterStatus = clusterapp.ClusterStatusRunning
		case k8s.AppStateSucceeded:
			obs.Status = JobStatusSuccess
			obs.ClusterStatus = clusterapp.ClusterStatusStopped
		case k8s.AppStateFailed:
			obs.Status = JobStatusFailed
			obs.ClusterStatus = clusterapp.ClusterStatusError
		default:
			obs.Status = JobStatusPending
			obs.ClusterStatus = clusterapp.ClusterStatusDeploying
		}

		// 若处于 in_cluster 模式且开启了 Master HTTP 端口，尝试直连 Master /job-info/{jobId} 补齐实时指标与 Savepoint 状态；
		// 不可达时静默降级为 K8s Job/Pod 状态，绝不阻塞对账。
		// When in_cluster + MasterHTTPPort is enabled and MasterPodIP is live, best-effort enrich via /job-info/{jobId};
		// failures degrade silently to K8s Job/Pod state.
		if b.engineClient != nil && tplCfg.AccessMode == k8s.AccessModeInCluster && tplCfg.MasterHTTPPort != nil && *tplCfg.MasterHTTPPort > 0 && st.MasterPodIP != "" && strings.TrimSpace(job.EngineJobID) != "" {
			ep := &EngineEndpoint{
				BaseURL: fmt.Sprintf("http://%s:%d", st.MasterPodIP, *tplCfg.MasterHTTPPort),
				APIMode: "v2",
			}
			if info, infoErr := b.engineClient.GetJobInfo(ctx, ep, job.EngineJobID); infoErr == nil && info != nil {
				obs.EngineJobInfo = info
				if normalized, ok := normalizeEngineStatusIfPresent(info.JobStatus); ok {
					obs.Status = normalized
					obs.RuntimeStatus = info.JobStatus
				}
				if info.ErrorMsg != nil {
					if msg := strings.TrimSpace(fmt.Sprint(info.ErrorMsg)); msg != "" && msg != "<nil>" {
						obs.ErrorMessage = msg
					}
				}
			}
		}

		out = append(out, obs)
	}
	return out, nil
}

func normalizeEngineStatusIfPresent(raw string) (JobStatus, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "RUNNING":
		return JobStatusRunning, true
	case "DOING_SAVEPOINT":
		return JobStatusDoingSavepoint, true
	case "SAVEPOINT_DONE":
		return JobStatusSavepointDone, true
	case "FINISHED", "SUCCESS":
		return JobStatusSuccess, true
	case "FAILED":
		return JobStatusFailed, true
	case "FAILING":
		return JobStatusFailing, true
	case "CANCELED", "CANCELLED":
		return JobStatusCanceled, true
	case "CANCELLING", "CANCELING":
		return JobStatusCancelling, true
	default:
		return "", false
	}
}

func (b *K8sApplicationBackend) Cancel(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, stopWithSavepoint bool) (*ApplicationCancelOutput, error) {
	if b.k8sManager == nil || template == nil || job == nil {
		return nil, ErrExecutionTargetUnavailable
	}
	tplCfg := template.K8sApplicationConfig()
	if tplCfg == nil {
		return nil, ErrExecutionTargetUnavailable
	}
	appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
	ns := defaultString(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)), tplCfg.Namespace)
	if appID == "" {
		return nil, ErrExecutionTargetUnavailable
	}

	if stopWithSavepoint {
		if tplCfg.AccessMode != k8s.AccessModeInCluster || tplCfg.MasterHTTPPort == nil || *tplCfg.MasterHTTPPort <= 0 || b.engineClient == nil {
			return nil, ErrApplicationSavepointUnavailable
		}
		targetHost := fmt.Sprintf("%s.%s.svc.cluster.local", appID, ns)
		if podIP := strings.TrimSpace(stringValue(job.ResultPreview, "master_pod_ip")); podIP != "" {
			targetHost = podIP
		}
		ep := &EngineEndpoint{
			BaseURL: fmt.Sprintf("http://%s:%d", targetHost, *tplCfg.MasterHTTPPort),
			APIMode: "v2",
		}
		if err := b.engineClient.StopJob(ctx, ep, job.EngineJobID, true); err != nil {
			return nil, err
		}
		return &ApplicationCancelOutput{Completed: false}, nil
	}

	if err := k8s.NewApplicationManager(b.k8sManager).CancelApplication(ctx, tplCfg.HostID, ns, appID); err != nil {
		return nil, err
	}
	return &ApplicationCancelOutput{Completed: true}, nil
}

func (b *K8sApplicationBackend) GetLogs(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, role, podName string, tailLines int, keyword, level string) (*JobLogsResult, error) {
	if b.k8sManager == nil || template == nil || job == nil {
		return nil, ErrJobLogsUnavailable
	}
	tplCfg := template.K8sApplicationConfig()
	if tplCfg == nil {
		return nil, ErrJobLogsUnavailable
	}
	appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
	ns := defaultString(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)), tplCfg.Namespace)
	if appID == "" {
		return nil, ErrJobLogsUnavailable
	}
	if tailLines <= 0 {
		tailLines = 500
	}
	res, err := k8s.NewApplicationManager(b.k8sManager).GetApplicationLogs(ctx, tplCfg.HostID, ns, appID, role, podName, int64(tailLines))
	if err != nil {
		// Pod 刚调度或尚未启动时降级为空结果，不报错。
		// Degrade cleanly when Pod is still scheduling / container creating.
		return &JobLogsResult{
			Mode:        "application",
			Source:      "k8s-pod",
			Logs:        "",
			EmptyReason: "logs_not_ready",
			ClusterID:   template.ID,
			PodName:     resPodName(res),
			Role:        defaultString(strings.ToLower(strings.TrimSpace(role)), k8s.AppRoleMaster),
			Pods:        resPods(res),
			UpdatedAt:   time.Now().Format(time.RFC3339),
		}, nil
	}
	logsText := filterLogLines(res.Logs, keyword, level)
	emptyReason := ""
	if strings.TrimSpace(logsText) == "" {
		emptyReason = "logs_not_ready"
	}
	return &JobLogsResult{
		Mode:        "application",
		Source:      "k8s-pod",
		Logs:        logsText,
		EmptyReason: emptyReason,
		ClusterID:   template.ID,
		PodName:     res.PodName,
		Role:        res.Role,
		Pods:        res.Pods,
		UpdatedAt:   time.Now().Format(time.RFC3339),
	}, nil
}

func resPodName(res *k8s.ApplicationLogResult) string {
	if res == nil {
		return ""
	}
	return res.PodName
}

func resPods(res *k8s.ApplicationLogResult) []k8s.ApplicationPodSummary {
	if res == nil || res.Pods == nil {
		return []k8s.ApplicationPodSummary{}
	}
	return res.Pods
}

func filterLogLines(raw, keyword, level string) string {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	lv := strings.ToUpper(strings.TrimSpace(level))
	if kw == "" && lv == "" {
		return raw
	}
	lines := strings.Split(raw, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if kw != "" && !strings.Contains(strings.ToLower(line), kw) {
			continue
		}
		if lv != "" && !strings.Contains(strings.ToUpper(line), lv) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func (b *K8sApplicationBackend) GetEvents(ctx context.Context, template *clusterapp.Cluster, job *JobInstance) ([]ApplicationK8sEvent, error) {
	if b.k8sManager == nil || template == nil || job == nil {
		return []ApplicationK8sEvent{}, nil
	}
	tplCfg := template.K8sApplicationConfig()
	if tplCfg == nil {
		return []ApplicationK8sEvent{}, nil
	}
	appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
	ns := defaultString(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)), tplCfg.Namespace)
	if appID == "" {
		return []ApplicationK8sEvent{}, nil
	}
	rawEvents, err := k8s.NewApplicationManager(b.k8sManager).GetApplicationEvents(ctx, tplCfg.HostID, ns, appID)
	if err != nil {
		return nil, err
	}
	out := make([]ApplicationK8sEvent, 0, len(rawEvents))
	for _, ev := range rawEvents {
		out = append(out, ApplicationK8sEvent{
			Type:           ev.Type,
			Reason:         ev.Reason,
			Message:        ev.Message,
			InvolvedKind:   ev.InvolvedKind,
			InvolvedName:   ev.InvolvedName,
			Count:          ev.Count,
			FirstTimestamp: ev.FirstTimestamp,
			LastTimestamp:  ev.LastTimestamp,
		})
	}
	return out, nil
}
