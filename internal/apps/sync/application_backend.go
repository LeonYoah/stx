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
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LeonYoah/stx/internal/apps/audit"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/seatunnel"
	"go.uber.org/zap"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	submitSpecAppBackendKey              = "execution_backend"
	submitSpecAppIDKey                   = "application_id"
	submitSpecAppNamespaceKey            = "application_namespace"
	submitSpecAppMasterPortKey           = "master_port"
	submitSpecAppMasterHTTPPortKey       = "master_http_port"
	submitSpecAppEnableRestV1Key         = "enable_hazelcast_rest_v1"
	submitSpecAppExposeMasterNodePortKey = "expose_master_node_port"
	submitSpecAppRestNodePortServiceKey  = "rest_node_port_service"
	submitSpecAppRestNodePortAPIModeKey  = "rest_node_port_api_mode"
	submitSpecAppAccessModeKey           = "access_mode"
	submitSpecEphemeralClusterID         = "ephemeral_cluster_id"
	submitSpecRestoreJobIDKey            = "restore_job_id"
	appBackendNameK8s                    = "kubernetes_application"

	resultPreviewFinalLogsSnapshotKey = "final_logs_snapshot"
	resultPreviewK8sEventsSnapshotKey = "k8s_events_snapshot"
	appArchivedSnapshotLogSource      = "archived-snapshot"
	appFinalLogSnapshotMaxLines       = 500
	appFinalLogSnapshotMaxBytes       = 64 * 1024
	appTerminalSnapshotTimeout        = 5 * time.Second

	k8sAppCanceledAnnotationKey = k8s.AppCanceledAnnotationKey
	appFailureLogTailLines      = 200
	appFailureSummaryMaxRunes   = 512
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
	EventReport     *k8s.ApplicationEventReportConfig
	SyncJobInstance uint
}

type ApplicationSubmitOutput struct {
	ApplicationID         string
	Namespace             string
	EngineJobID           string
	MasterPort            int
	MasterHTTPPort        int
	EnableHazelcastRestV1 bool
	ExposeMasterNodePort  bool
	RestNodePortService   string
	RestNodePortAPIMode   string
	AccessMode            k8s.AccessMode
	Warnings              []string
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
	GetLogs(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, offset string, limitBytes int, role, podName string, tailLines int, keyword, level string) (*JobLogsResult, error)
	GetEvents(ctx context.Context, template *clusterapp.Cluster, job *JobInstance) ([]ApplicationK8sEvent, error)
}

type ApplicationLogStreamer interface {
	OpenLogStream(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, role, podName string, maxBytes int64) (io.ReadCloser, string, string, error)
}

var errApplicationLogRoleMismatch = errors.New("sync: requested pod does not match role")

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

func (s *Service) resolveApplicationEventReportConfig(ctx context.Context, template *clusterapp.Cluster) *k8s.ApplicationEventReportConfig {
	if s == nil || s.repo == nil || template == nil || template.ID == 0 {
		return nil
	}
	channel, err := s.repo.GetEngineEventChannel(ctx, template.ID)
	if err != nil || channel == nil || !channel.Enabled || strings.TrimSpace(channel.TokenNonce) == "" {
		return nil
	}
	var callbackURL string
	if spec := template.K8sCompanionProxyConfig(); spec != nil && strings.TrimSpace(spec.STXCallbackURL) != "" {
		callbackURL = engineEventsURL(spec.STXCallbackURL, template.ID)
	} else {
		callbackURL = s.resolveEngineEventsURL(ctx, template.ID)
	}
	if callbackURL == "" {
		return nil
	}
	token := buildEngineEventToken(template.ID, channel.TokenNonce)
	if token == "" {
		return nil
	}
	reportNonTerminal := channel.ReportNonTerminal || seatunnel.SupportsNonTerminalJobStateEvents(strings.TrimSpace(template.Version))
	return &k8s.ApplicationEventReportConfig{
		CallbackURL:       callbackURL,
		AuthToken:         token,
		ReportNonTerminal: reportNonTerminal,
	}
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
	taskForObs := *task
	if strings.TrimSpace(taskForObs.EngineVersion) == "" && template != nil {
		taskForObs.EngineVersion = template.Version
	}
	submitBody, observability := s.applyObservabilityInjection(ctx, &taskForObs, submitBody, submitFormat)
	eventReport := s.resolveApplicationEventReportConfig(ctx, template)

	logger.Info(ctx, "sync application job submit started", zap.String("backend", backend.Name()))
	submitStartedAt := time.Now()
	out, err := backend.Submit(ctx, &ApplicationSubmitInput{
		Cluster:       template,
		Task:          task,
		PlatformJobID: platformJobID,
		RestoreJobID:  restoreJobID,
		JobName:       jobName,
		JobConfig:     string(submitBody),
		Overrides:     overrides,
		EventReport:   eventReport,
	})
	if err != nil {
		err = task.maskRuntimeError(err)
		logger.Error(ctx, "sync application job submit failed", zap.String("backend", backend.Name()), zap.Int64("elapsed_ms", time.Since(submitStartedAt).Milliseconds()), zap.Error(err))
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

	engineVersion := strings.TrimSpace(defaultString(task.EngineVersion, template.Version))
	if engineVersion == "" && template != nil {
		if tplCfg := template.K8sApplicationConfig(); tplCfg != nil {
			engineVersion = strings.TrimSpace(tplCfg.Version)
		}
	}
	engineAPIMode := "none"
	if k8s.SupportsAppMasterHTTPV2(engineVersion) {
		engineAPIMode = "v2"
	} else if out.EnableHazelcastRestV1 {
		engineAPIMode = "v1"
	}

	now := time.Now().UTC()
	spec := JSONMap{
		"mode":                         task.Mode,
		"engine_version":               engineVersion,
		"engine_api_mode":              engineAPIMode,
		"cluster_id":                   task.ClusterID,
		"format":                       submitFormat,
		"submitted_content":            task.maskRuntime(string(submitBody)),
		"uses_variables":               task.runtimeVariables,
		"submitted_format":             submitFormat,
		"job_name":                     jobName,
		"trigger_source":               triggerSourceForSubmit(runType, opts),
		"platform_job_id":              platformJobID,
		"start_with_savepoint":         startWithSavepoint,
		"observability":                observability.toMap(),
		"checkpoint_enabled":           jobCheckpointEnabled(task.Mode, submitBody),
		submitSpecAppBackendKey:        backend.Name(),
		submitSpecAppIDKey:             out.ApplicationID,
		submitSpecAppNamespaceKey:      out.Namespace,
		submitSpecAppMasterPortKey:     out.MasterPort,
		submitSpecAppMasterHTTPPortKey: out.MasterHTTPPort,
		submitSpecAppEnableRestV1Key:   out.EnableHazelcastRestV1,
		submitSpecAppAccessModeKey:     string(out.AccessMode),
		submitStopTimeoutSecsKey:       int(effectiveStopTimeout(task) / time.Second),
	}
	if out.ExposeMasterNodePort && strings.TrimSpace(out.RestNodePortService) != "" {
		spec[submitSpecAppExposeMasterNodePortKey] = true
		spec[submitSpecAppRestNodePortServiceKey] = strings.TrimSpace(out.RestNodePortService)
		if strings.TrimSpace(out.RestNodePortAPIMode) != "" {
			spec[submitSpecAppRestNodePortAPIModeKey] = strings.TrimSpace(out.RestNodePortAPIMode)
		}
	} else {
		spec[submitSpecAppExposeMasterNodePortKey] = false
	}
	if restoreJobID != "" {
		spec[submitSpecRestoreJobIDKey] = restoreJobID
	}
	if mode := opts.restoreMode(); mode != "" {
		spec[submitSpecRestoreModeKey] = mode
	}
	if src := opts.restoreSourceJobID(); src != "" {
		spec[submitSpecRestoreSourceJobIDKey] = src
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
		logger.Error(ctx, "sync application job submit persistence failed", zap.String("backend", backend.Name()), zap.String("engine_job_id", instance.EngineJobID), zap.Error(err))
		return nil, err
	}
	logger.Info(ctx, "sync application job submit accepted",
		zap.String("backend", backend.Name()),
		zap.String("engine_job_id", instance.EngineJobID),
		zap.String("application_id", out.ApplicationID),
		zap.Int64("elapsed_ms", time.Since(submitStartedAt).Milliseconds()),
	)

	if s.appClusterProvider != nil && template != nil {
		tplCfg := template.K8sApplicationConfig()
		retentionHours := 24
		image := ""
		hostID := uint(0)
		workerCount := 0
		if tplCfg != nil {
			retentionHours = tplCfg.EphemeralRetentionHours
			image = tplCfg.Image
			hostID = tplCfg.HostID
			workerCount = tplCfg.WorkerCount
		} else if template.K8sHostID != nil {
			hostID = *template.K8sHostID
		}
		if overrides != nil && overrides.WorkerCount != nil && *overrides.WorkerCount > 0 {
			workerCount = *overrides.WorkerCount
		}
		if eph, regErr := s.appClusterProvider.RegisterEphemeralAppCluster(ctx, &clusterapp.RegisterEphemeralAppClusterRequest{
			TemplateClusterID:       template.ID,
			Environment:             template.Environment,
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
			WorkerCount:             workerCount,
		}); regErr == nil && eph != nil {
			instance.SubmitSpec[submitSpecEphemeralClusterID] = eph.ID
			_ = s.repo.UpdateJobStatus(ctx, instance.ID, []JobStatus{JobStatusPending, JobStatusRunning}, applyJobDerivedUpdates(instance, map[string]any{
				"submit_spec": instance.SubmitSpec,
			}))
		} else if regErr != nil {
			logger.WarnF(ctx, "[Sync] register ephemeral cluster for app %s failed: %v", out.ApplicationID, regErr)
		}
	}

	s.registerEventExpectation(ctx, instance, task.ClusterID)
	s.trackFastReconcileAppJob(instance)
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

	if previousStatus == JobStatusRunning && nextStatus == JobStatusPending {
		nextStatus = JobStatusRunning
	}
	if isCancellingJobStatus(previousStatus) {
		switch {
		case nextStatus == JobStatusPending || nextStatus == JobStatusRunning:
			nextStatus = previousStatus
		case nextStatus == JobStatusFailed && isDeadlineExceededFailure(obs.ErrorMessage):
			nextStatus = JobStatusCanceled
			obs.RuntimeStatus = "CANCELED"
			obs.ErrorMessage = ""
			obs.ClusterStatus = clusterapp.ClusterStatusStopped
		case nextStatus == JobStatusSuccess && previousStatus != JobStatusDoingSavepoint:
			nextStatus = JobStatusCanceled
			obs.RuntimeStatus = "CANCELED"
			obs.ErrorMessage = ""
			obs.ClusterStatus = clusterapp.ClusterStatusStopped
		}
	}
	if obs.ObserveMissing {
		if isCancellingJobStatus(previousStatus) {
			nextStatus = JobStatusCanceled
			obs.RuntimeStatus = "CANCELED"
			obs.ErrorMessage = ""
			obs.ClusterStatus = clusterapp.ClusterStatusStopped
		} else {
			nextStatus = JobStatusFailed
			if obs.ErrorMessage == "" {
				obs.ErrorMessage = "Kubernetes Application Job not found (deleted or expired)"
			}
		}
	}

	now := time.Now().UTC()
	terminal := isFinalNormalizedJobStatus(nextStatus)
	updates := map[string]any{
		"last_synced_at":  &now,
		"sync_state":      JobSyncStateOK,
		"sync_fail_count": 0,
	}
	if instance.ResultPreview == nil {
		instance.ResultPreview = JSONMap{}
	}
	if obs.EngineJobInfo != nil {
		instance.ResultPreview = mergeJobRuntimeInfo(instance.ResultPreview, obs.EngineJobInfo)
	} else if obs.RuntimeStatus != "" {
		instance.ResultPreview["job_status"] = obs.RuntimeStatus
	}
	if obs.MasterPodName != "" {
		instance.ResultPreview["master_pod_name"] = obs.MasterPodName
	}
	if obs.MasterPodIP != "" {
		instance.ResultPreview["master_pod_ip"] = obs.MasterPodIP
	}

	var observedMetrics map[string]interface{}
	if obs.EngineJobInfo != nil && obs.EngineJobInfo.Metrics != nil {
		observedMetrics = obs.EngineJobInfo.Metrics
		instance.ResultPreview = maybeRecordMetricsLog(instance.ResultPreview, observedMetrics, now, terminal)
	} else if terminal && !hasFinalMetricsLog(instance.ResultPreview) {
		if existing := mapValue(instance.ResultPreview, "metrics"); len(existing) > 0 {
			observedMetrics = existing
			instance.ResultPreview = maybeRecordMetricsLog(instance.ResultPreview, existing, now, true)
		}
	}

	if terminal {
		s.archiveApplicationTerminalSnapshots(ctx, instance, obs.MasterPodName)
	}

	s.resultPreviewMu.Lock()
	if latest, latestErr := s.repo.GetJobInstanceByID(ctx, instance.ID); latestErr == nil && latest != nil && latest.ResultPreview != nil {
		if existingSummary, ok := latest.ResultPreview[k8sResourceSummaryKey]; ok {
			if instance.ResultPreview == nil {
				instance.ResultPreview = JSONMap{}
			}
			instance.ResultPreview[k8sResourceSummaryKey] = existingSummary
		}
	}
	updates["result_preview"] = instance.ResultPreview
	updates["status"] = nextStatus
	if nextStatus == JobStatusCanceled || nextStatus == JobStatusSuccess || (nextStatus == JobStatusRunning && strings.TrimSpace(obs.ErrorMessage) == "") {
		updates["error_message"] = ""
		instance.ErrorMessage = ""
	} else if obs.ErrorMessage != "" {
		updates["error_message"] = obs.ErrorMessage
		instance.ErrorMessage = obs.ErrorMessage
	}
	var finishedAt *time.Time
	if terminal {
		if obs.FinishedAt != nil {
			fin := obs.FinishedAt.UTC()
			finishedAt = &fin
		} else {
			finishedAt = &now
		}
		updates["finished_at"] = finishedAt
		instance.FinishedAt = finishedAt
	}

	applyJobDerivedUpdates(instance, updates)
	updateErr := s.repo.UpdateJobStatus(ctx, instance.ID, []JobStatus{previousStatus}, updates)
	s.resultPreviewMu.Unlock()
	if updateErr != nil {
		if errors.Is(updateErr, ErrJobStatusChanged) {
			return s.repo.GetJobInstanceByID(ctx, instance.ID)
		}
		return instance, updateErr
	}
	instance.Status = nextStatus
	instance.LastSyncedAt = &now
	instance.SyncState = JobSyncStateOK
	instance.SyncFailCount = 0

	if terminal {
		s.untrackFastReconcileAppJob(instance.ID)
		finalMetrics := observedMetrics
		if finalMetrics == nil {
			finalMetrics = mapValue(instance.ResultPreview, "metrics")
		}
		getJobPrometheusExporter().observeJobMetrics(instance, finalMetrics)
	} else if observedMetrics != nil {
		getJobPrometheusExporter().observeJobMetrics(instance, observedMetrics)
	}

	if ephID := uintValue(instance.SubmitSpec, submitSpecEphemeralClusterID); ephID > 0 && s.appClusterProvider != nil {
		clusterStatus := obs.ClusterStatus
		if clusterStatus == "" || terminal {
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
		if nextStatus == JobStatusFailed {
			s.notifyAppJobFailure(ctx, instance)
		}
	}
	return instance, nil
}

func (s *Service) archiveApplicationTerminalSnapshots(ctx context.Context, instance *JobInstance, masterPodName string) {
	if s == nil || instance == nil || !isApplicationJob(instance) {
		return
	}
	backend, template := s.applicationBackendForJob(ctx, instance)
	if backend == nil || template == nil {
		return
	}
	if instance.ResultPreview == nil {
		instance.ResultPreview = JSONMap{}
	}
	needLogs := strings.TrimSpace(rawStringValue(instance.ResultPreview, resultPreviewFinalLogsSnapshotKey)) == ""
	needEvents := len(archivedK8sEventsFromPreview(instance.ResultPreview)) == 0
	if !needLogs && !needEvents {
		return
	}
	snapCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appTerminalSnapshotTimeout)
	defer cancel()

	if needLogs {
		targetPod := strings.TrimSpace(masterPodName)
		if targetPod == "" {
			targetPod = strings.TrimSpace(stringValue(instance.ResultPreview, "master_pod_name"))
		}
		res, logErr := backend.GetLogs(snapCtx, template, instance, "", appFinalLogSnapshotMaxBytes, k8s.AppRoleMaster, targetPod, appFinalLogSnapshotMaxLines, "", "")
		if (logErr != nil || res == nil || strings.TrimSpace(res.Logs) == "") && targetPod != "" {
			res, logErr = backend.GetLogs(snapCtx, template, instance, "", appFinalLogSnapshotMaxBytes, k8s.AppRoleMaster, "", appFinalLogSnapshotMaxLines, "", "")
		}
		if logErr == nil && res != nil && res.Source != appArchivedSnapshotLogSource && strings.TrimSpace(res.Logs) != "" {
			if snapshot := trimTailSnapshotText(res.Logs, appFinalLogSnapshotMaxLines, appFinalLogSnapshotMaxBytes); strings.TrimSpace(snapshot) != "" {
				instance.ResultPreview[resultPreviewFinalLogsSnapshotKey] = snapshot
			}
		}
	}
	if needEvents {
		events, evErr := backend.GetEvents(snapCtx, template, instance)
		if evErr == nil && len(events) > 0 {
			archived := make([]ApplicationK8sEvent, 0, len(events))
			for _, ev := range events {
				ev.Message = audit.RedactText(ev.Message)
				archived = append(archived, ev)
			}
			instance.ResultPreview[resultPreviewK8sEventsSnapshotKey] = archived
		}
	}
}

func trimTailSnapshotText(raw string, maxLines, maxBytes int) string {
	normalized := normalizeLogNewlines(raw)
	if strings.TrimSpace(normalized) == "" {
		return ""
	}
	redacted := audit.RedactText(normalized)
	if maxLines > 0 {
		hasTrailingNewline := strings.HasSuffix(redacted, "\n")
		trimmed := strings.TrimSuffix(redacted, "\n")
		lines := strings.Split(trimmed, "\n")
		if len(lines) > maxLines {
			lines = lines[len(lines)-maxLines:]
			redacted = strings.Join(lines, "\n")
			if hasTrailingNewline {
				redacted += "\n"
			}
		}
	}
	if maxBytes > 0 && len(redacted) > maxBytes {
		start := len(redacted) - maxBytes
		for start < len(redacted) && !utf8.RuneStart(redacted[start]) {
			start++
		}
		tail := redacted[start:]
		if idx := strings.IndexByte(tail, '\n'); idx >= 0 && idx+1 < len(tail) {
			tail = tail[idx+1:]
		}
		redacted = tail
	}
	return redacted
}

func rawStringValue(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	if value, ok := m[key].(string); ok {
		return value
	}
	return ""
}

func archivedK8sEventsFromPreview(preview JSONMap) []ApplicationK8sEvent {
	if preview == nil {
		return nil
	}
	raw, exists := preview[resultPreviewK8sEventsSnapshotKey]
	if !exists || raw == nil {
		return nil
	}
	if typed, ok := raw.([]ApplicationK8sEvent); ok {
		if len(typed) == 0 {
			return nil
		}
		out := make([]ApplicationK8sEvent, len(typed))
		copy(out, typed)
		return out
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var decoded []ApplicationK8sEvent
	if err := json.Unmarshal(encoded, &decoded); err != nil || len(decoded) == 0 {
		return nil
	}
	return decoded
}

func isTerminalAppJobStatus(status JobStatus) bool {
	switch status {
	case JobStatusSuccess, JobStatusFailed, JobStatusCanceled, JobStatusSavepointDone:
		return true
	default:
		return false
	}
}

func k8sEventMergeKey(ev ApplicationK8sEvent) string {
	return strings.Join([]string{
		strings.ToLower(strings.TrimSpace(ev.InvolvedKind)),
		strings.TrimSpace(ev.InvolvedName),
		strings.TrimSpace(ev.Reason),
		strings.TrimSpace(ev.FirstTimestamp),
	}, "\x00")
}

func mergeApplicationK8sEvents(live, archived []ApplicationK8sEvent) []ApplicationK8sEvent {
	if len(live) == 0 {
		out := make([]ApplicationK8sEvent, len(archived))
		copy(out, archived)
		return out
	}
	if len(archived) == 0 {
		out := make([]ApplicationK8sEvent, len(live))
		copy(out, live)
		return out
	}
	merged := make([]ApplicationK8sEvent, 0, len(live)+len(archived))
	seen := make(map[string]struct{}, len(live)+len(archived))
	for _, ev := range live {
		merged = append(merged, ev)
		seen[k8sEventMergeKey(ev)] = struct{}{}
	}
	for _, ev := range archived {
		key := k8sEventMergeKey(ev)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		merged = append(merged, ev)
	}
	return merged
}

func buildArchivedApplicationLogsResult(
	clusterID uint,
	job *JobInstance,
	archivedLogs string,
	summaries []k8s.ApplicationPodSummary,
	offset string,
	limitBytes int,
	keyword, level, requestedPodName string,
) *JobLogsResult {
	if summaries == nil {
		summaries = []k8s.ApplicationPodSummary{}
	}
	logsText, nextOffset, totalSize, pageEmptyReason, cursorReset, _ := paginateK8sPodLogText(normalizeLogNewlines(archivedLogs), offset, limitBytes, keyword, level)
	podName := ""
	if job != nil {
		podName = strings.TrimSpace(stringValue(job.ResultPreview, "master_pod_name"))
	}
	if podName == "" {
		podName = strings.TrimSpace(requestedPodName)
	}
	return &JobLogsResult{
		Mode:        "application",
		Source:      appArchivedSnapshotLogSource,
		Logs:        logsText,
		EmptyReason: pageEmptyReason,
		ClusterID:   clusterID,
		NextOffset:  nextOffset,
		FileSize:    totalSize,
		HasMore:     false,
		Truncated:   true,
		CursorReset: cursorReset,
		PodName:     podName,
		Role:        k8s.AppRoleMaster,
		Pods:        summaries,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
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
	archived := archivedK8sEventsFromPreview(instance.ResultPreview)
	if backend == nil || template == nil {
		if len(archived) > 0 {
			res.Events = archived
		}
		return res, nil
	}
	events, err := backend.GetEvents(ctx, template, instance)
	if err != nil {
		if len(archived) > 0 {
			res.Events = archived
			return res, nil
		}
		return nil, err
	}
	if len(archived) > 0 && (isTerminalAppJobStatus(instance.Status) || len(events) < len(archived)) {
		res.Events = mergeApplicationK8sEvents(events, archived)
		return res, nil
	}
	if len(events) > 0 {
		res.Events = events
		return res, nil
	}
	return res, nil
}

func (s *Service) GetJobLogsWithAppOptions(ctx context.Context, actor executionapp.Actor, id uint, offset string, limitBytes int, keyword, level, role, podName string, tailLines int) (*JobLogsResult, error) {
	instance, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	s.markJobWatched(id)
	return s.getJobLogsForInstance(ctx, instance, offset, limitBytes, keyword, level, role, podName, tailLines)
}

type K8sApplicationBackend struct {
	k8sManager   *k8s.ClientManager
	engineClient EngineClient
	prober       appEndpointProber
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
		Template:            tplCfg,
		Overrides:           input.Overrides,
		ApplicationName:     appName,
		JobID:               jobIDNum,
		RestoreJobID:        restorePtr,
		JobConfig:           input.JobConfig,
		TemplateClusterID:   input.Cluster.ID,
		TemplateClusterCode: input.Cluster.EffectiveClusterCode(),
		SyncJobInstanceID:   input.SyncJobInstance,
		EventReport:         input.EventReport,
	})
	if err != nil {
		return nil, err
	}
	httpPort := 0
	effective := tplCfg.CloneWithOverrides(input.Overrides)
	effective.ApplyDefaults()
	if effective.MasterHTTPPort != nil && *effective.MasterHTTPPort > 0 {
		httpPort = *effective.MasterHTTPPort
	}
	return &ApplicationSubmitOutput{
		ApplicationID:         res.ApplicationID,
		Namespace:             res.Namespace,
		EngineJobID:           strconv.FormatInt(jobIDNum, 10),
		MasterPort:            effective.MasterPort,
		MasterHTTPPort:        httpPort,
		EnableHazelcastRestV1: effective.EffectiveEnableHazelcastRestV1(effective.Version),
		ExposeMasterNodePort:  strings.TrimSpace(res.RestNodePortService) != "",
		RestNodePortService:   strings.TrimSpace(res.RestNodePortService),
		RestNodePortAPIMode:   strings.TrimSpace(res.RestNodePortAPIMode),
		AccessMode:            effective.AccessMode,
		Warnings:              res.Warnings,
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
		ns := defaultString(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)), tplCfg.Namespace)
		st, found := listed[appID]
		if !found || st == nil {
			if ns != tplCfg.Namespace {
				if single, getErr := appMgr.GetApplicationStatus(ctx, tplCfg.HostID, ns, appID); getErr == nil && single != nil && single.State != k8s.AppStateUnknown {
					st = single
					found = true
				}
			}
		}
		if !found || st == nil {
			b.reclaimTerminalServices(ctx, appMgr, tplCfg.HostID, ns, job)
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
			obs.ErrorMessage = ""
			obs.ClusterStatus = clusterapp.ClusterStatusStopped
		case k8s.AppStateCanceled:
			obs.Status = JobStatusCanceled
			obs.RuntimeStatus = "CANCELED"
			obs.ErrorMessage = ""
			obs.ClusterStatus = clusterapp.ClusterStatusStopped
		case k8s.AppStateFailed:
			if b.isZeroDeleteCanceledJob(ctx, tplCfg.HostID, ns, appID, job, st) {
				obs.Status = JobStatusCanceled
				obs.RuntimeStatus = "CANCELED"
				obs.ErrorMessage = ""
				obs.ClusterStatus = clusterapp.ClusterStatusStopped
			} else {
				obs.Status = JobStatusFailed
				obs.ClusterStatus = clusterapp.ClusterStatusError
			}
		default:
			obs.Status = JobStatusPending
			obs.ClusterStatus = clusterapp.ClusterStatusDeploying
		}

		if b.engineClient != nil && obs.Status != JobStatusCanceled && strings.TrimSpace(job.EngineJobID) != "" && appMasterPodCanServeHTTP(st) {
			if ep := resolveApplicationMasterEndpointWithProber(ctx, b.k8sManager, &b.prober, template, nil, job, st.MasterPodName, st.MasterPodIP); ep != nil {
				if info, infoErr := b.engineClient.GetJobInfo(ctx, ep, job.EngineJobID); infoErr == nil && info != nil {
					obs.EngineJobInfo = info
					if normalized, ok := normalizeEngineStatusIfPresent(info.JobStatus); ok {
						if !isTerminalAppJobStatus(obs.Status) || isTerminalAppJobStatus(normalized) {
							obs.Status = normalized
							obs.RuntimeStatus = info.JobStatus
						}
					}
					if info.ErrorMsg != nil {
						if msg := strings.TrimSpace(fmt.Sprint(info.ErrorMsg)); msg != "" && msg != "<nil>" {
							obs.ErrorMessage = msg
						}
					}
				} else if isEngineTransportError(infoErr) {
					inputs := collectApplicationEndpointInputs(template, nil, job, st.MasterPodName, st.MasterPodIP)
					b.prober.invalidate(appEndpointProbeKey(appID, inputs))
				}
			}
		}

		if obs.Status == JobStatusFailed && isGenericK8sJobFailure(obs.ErrorMessage) {
			if detail := b.extractFailedAppPodError(ctx, appMgr, tplCfg.HostID, ns, appID, st); detail != "" {
				obs.ErrorMessage = detail
			}
		}

		if isTerminalAppJobStatus(obs.Status) {
			b.reclaimTerminalServices(ctx, appMgr, tplCfg.HostID, ns, job)
		}

		out = append(out, obs)
	}
	return out, nil
}

func restNodePortServiceForJob(job *JobInstance) string {
	if job == nil || job.SubmitSpec == nil {
		return ""
	}
	if svc := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppRestNodePortServiceKey)); svc != "" {
		return svc
	}
	if exposed, ok := mapBoolValue(job.SubmitSpec, submitSpecAppExposeMasterNodePortKey); ok && exposed {
		if appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey)); appID != "" {
			return k8s.ApplicationRestNodePortServiceName(appID)
		}
	}
	return ""
}

func (b *K8sApplicationBackend) reclaimTerminalServices(ctx context.Context, appMgr *k8s.ApplicationManager, hostID uint, namespace string, job *JobInstance) {
	if appMgr == nil || hostID == 0 || job == nil {
		return
	}
	if appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey)); appID != "" {
		if err := appMgr.DeleteApplicationService(ctx, hostID, namespace, appID); err != nil {
			logger.WarnF(ctx, "[Sync] reclaim headless service %s/%s for job %d failed: %v", namespace, appID, job.ID, err)
		}
	}
	b.reclaimRestNodePortService(ctx, appMgr, hostID, namespace, job)
}

func (b *K8sApplicationBackend) reclaimRestNodePortService(ctx context.Context, appMgr *k8s.ApplicationManager, hostID uint, namespace string, job *JobInstance) {
	if appMgr == nil || hostID == 0 || job == nil {
		return
	}
	svcName := restNodePortServiceForJob(job)
	if svcName == "" {
		return
	}
	if err := appMgr.DeleteRestNodePortService(ctx, hostID, namespace, svcName); err != nil {
		logger.WarnF(ctx, "[Sync] reclaim rest nodeport service %s/%s for job %d failed: %v", namespace, svcName, job.ID, err)
	}
}

func appMasterPodCanServeHTTP(st *k8s.ApplicationRuntimeStatus) bool {
	if st == nil {
		return false
	}
	if st.State == k8s.AppStateRunning {
		return true
	}
	hasMasterSummary := false
	for _, p := range st.Pods {
		if strings.EqualFold(strings.TrimSpace(p.Role), k8s.AppRoleMaster) {
			hasMasterSummary = true
			if strings.EqualFold(strings.TrimSpace(p.Phase), "Running") {
				return true
			}
		}
	}
	return !hasMasterSummary && st.State != k8s.AppStateFailed && st.State != k8s.AppStateSucceeded && st.State != k8s.AppStateCanceled
}

func isDeadlineExceededFailure(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	return strings.Contains(lower, "deadlineexceeded") || strings.Contains(lower, "active longer than specified deadline")
}

func isGenericK8sJobFailure(msg string) bool {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(lower, "backofflimitexceeded") ||
		strings.Contains(lower, "reached the specified backoff limit") ||
		lower == "kubernetes job failed" ||
		lower == "kubernetes job pod failed"
}

func (b *K8sApplicationBackend) isZeroDeleteCanceledJob(ctx context.Context, hostID uint, namespace, appID string, job *JobInstance, st *k8s.ApplicationRuntimeStatus) bool {
	if st == nil || st.State != k8s.AppStateFailed || !isDeadlineExceededFailure(st.FailureReason) {
		return false
	}
	if job != nil {
		if job.Status == JobStatusCanceled || isCancellingJobStatus(job.Status) {
			return true
		}
		if strings.TrimSpace(stringValue(job.ResultPreview, cancelRequestedAtKey)) != "" {
			return true
		}
	}
	return b.jobHasCanceledAnnotation(ctx, hostID, namespace, appID)
}

func (b *K8sApplicationBackend) jobHasCanceledAnnotation(ctx context.Context, hostID uint, namespace, appID string) bool {
	if b == nil || b.k8sManager == nil || hostID == 0 || strings.TrimSpace(appID) == "" {
		return false
	}
	cs, err := b.k8sManager.Clientset(ctx, hostID)
	if err != nil || cs == nil {
		return false
	}
	k8sJob, err := cs.BatchV1().Jobs(namespace).Get(ctx, appID, metav1.GetOptions{})
	if err != nil || k8sJob == nil || k8sJob.Annotations == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(k8sJob.Annotations[k8sAppCanceledAnnotationKey]), "true")
}

func (b *K8sApplicationBackend) markJobCanceledAnnotation(ctx context.Context, hostID uint, namespace, appID string) {
	if b == nil || b.k8sManager == nil || hostID == 0 || strings.TrimSpace(appID) == "" {
		return
	}
	cs, err := b.k8sManager.Clientset(ctx, hostID)
	if err != nil || cs == nil {
		return
	}
	patchBytes, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				k8sAppCanceledAnnotationKey: "true",
			},
		},
	})
	if err != nil {
		return
	}
	_, _ = cs.BatchV1().Jobs(namespace).Patch(ctx, appID, types.MergePatchType, patchBytes, metav1.PatchOptions{})
}

func (b *K8sApplicationBackend) extractFailedAppPodError(ctx context.Context, appMgr *k8s.ApplicationManager, hostID uint, namespace, appID string, st *k8s.ApplicationRuntimeStatus) string {
	if appMgr == nil || st == nil {
		return ""
	}
	targetPod := strings.TrimSpace(st.MasterPodName)
	if targetPod == "" {
		for _, p := range st.Pods {
			if strings.EqualFold(p.Role, k8s.AppRoleMaster) && strings.TrimSpace(p.Name) != "" {
				targetPod = strings.TrimSpace(p.Name)
				break
			}
		}
	}
	if targetPod == "" {
		for _, p := range st.Pods {
			if strings.EqualFold(p.Phase, "Failed") && strings.TrimSpace(p.Name) != "" {
				targetPod = strings.TrimSpace(p.Name)
				break
			}
		}
	}
	if targetPod != "" {
		if rawLogs, err := appMgr.GetApplicationPodLogs(ctx, hostID, namespace, appID, targetPod, appFailureLogTailLines, nil); err == nil {
			if summary := extractApplicationFailureSummary(rawLogs); summary != "" {
				return summary
			}
		}
	}
	return summarizeFailedAppPodHints(st.Pods)
}

func summarizeFailedAppPodHints(pods []k8s.ApplicationPodSummary) string {
	hints := make([]string, 0, len(pods))
	for _, p := range pods {
		reason := strings.TrimSpace(p.WaitingReason)
		if reason == "" || strings.EqualFold(reason, "Error") || strings.EqualFold(reason, "Completed") {
			continue
		}
		if msg := strings.TrimSpace(p.Message); msg != "" {
			hints = append(hints, fmt.Sprintf("%s: %s (%s)", p.Name, reason, msg))
		} else {
			hints = append(hints, fmt.Sprintf("%s: %s", p.Name, reason))
		}
	}
	if len(hints) == 0 {
		return ""
	}
	return truncateFailureSummary(audit.RedactText(strings.Join(hints, "; ")))
}

var (
	javaExceptionLinePattern = regexp.MustCompile(`([a-zA-Z0-9_.$]+(?:Exception|Error))\s*:\s*(.+)`)
	errorLogPrefixPattern    = regexp.MustCompile(`^\d{4}[-/]\d{2}[-/]\d{2}[T\s]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?\s+(?:ERROR|FATAL)\s+(?:\[[^\]]*\]\s*)*(?:-\s*)?`)
)

func extractApplicationFailureSummary(rawLogs string) string {
	normalized := normalizeLogNewlines(rawLogs)
	if strings.TrimSpace(normalized) == "" {
		return ""
	}
	rawLines := strings.Split(normalized, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, raw := range rawLines {
		line := strings.TrimSpace(raw)
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}

	var causedByCandidate string
	var exceptionCandidate string
	var errorLineCandidate string

	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if strings.HasPrefix(line, "at ") || strings.HasPrefix(line, "... ") {
			continue
		}
		if strings.HasPrefix(line, "Caused by:") {
			detail := strings.TrimSpace(strings.TrimPrefix(line, "Caused by:"))
			if detail != "" {
				if causedByCandidate == "" || (hasConcreteFailureDetail(detail) && !hasConcreteFailureDetail(causedByCandidate)) {
					causedByCandidate = detail
				}
				if hasConcreteFailureDetail(causedByCandidate) {
					break
				}
			}
			continue
		}
		if exceptionCandidate == "" && isExceptionFailureLine(line) {
			exceptionCandidate = stripLeadingLogPrefix(line)
		}
		if errorLineCandidate == "" && isErrorLogLine(line) {
			cleaned := stripLeadingLogPrefix(line)
			if cleaned != "" && !isBoilerplateErrorLine(cleaned) {
				errorLineCandidate = cleaned
			}
		}
	}

	chosen := causedByCandidate
	if chosen == "" {
		chosen = exceptionCandidate
	}
	if chosen == "" {
		chosen = errorLineCandidate
	}
	if chosen == "" {
		return ""
	}
	return truncateFailureSummary(audit.RedactText(chosen))
}

func hasConcreteFailureDetail(line string) bool {
	lower := strings.ToLower(line)
	if strings.Contains(line, "ErrorCode:[") ||
		strings.Contains(lower, "is forbidden") ||
		strings.Contains(lower, "cannot create resource") ||
		strings.Contains(lower, "assertconnectorexception") ||
		strings.Contains(lower, "optionvalidationexception") ||
		strings.Contains(lower, "access denied") {
		return true
	}
	idx := strings.Index(line, ":")
	return idx > 0 && strings.TrimSpace(line[idx+1:]) != ""
}

func isExceptionFailureLine(line string) bool {
	lower := strings.ToLower(line)
	if strings.Contains(lower, "is forbidden") || strings.Contains(lower, "cannot create resource") || strings.Contains(line, "ErrorCode:[") {
		return true
	}
	if match := javaExceptionLinePattern.FindStringSubmatch(line); len(match) >= 3 {
		return strings.TrimSpace(match[2]) != ""
	}
	return false
}

func isErrorLogLine(line string) bool {
	return strings.Contains(line, " ERROR ") || strings.Contains(line, "[ERROR]") || strings.Contains(line, " FATAL ")
}

func isBoilerplateErrorLine(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	return strings.HasSuffix(lower, "failed with exception:") ||
		strings.HasSuffix(lower, "failed with exception") ||
		lower == "exception in thread \"main\""
}

func stripLeadingLogPrefix(line string) string {
	trimmed := strings.TrimSpace(line)
	if loc := errorLogPrefixPattern.FindStringIndex(trimmed); loc != nil && loc[0] == 0 {
		stripped := strings.TrimSpace(trimmed[loc[1]:])
		if stripped != "" {
			return stripped
		}
	}
	return trimmed
}

func truncateFailureSummary(raw string) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	runes := []rune(cleaned)
	if len(runes) <= appFailureSummaryMaxRunes {
		return cleaned
	}
	return string(runes[:appFailureSummaryMaxRunes-3]) + "..."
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
		if b.engineClient == nil {
			return nil, ErrApplicationSavepointUnavailable
		}
		ep := resolveApplicationMasterEndpointWithProber(ctx, b.k8sManager, &b.prober, template, nil, job, "", "")
		if ep == nil {
			return nil, ErrApplicationSavepointUnavailable
		}
		if err := b.engineClient.StopJob(ctx, ep, job.EngineJobID, true); err != nil {
			return nil, err
		}
		return &ApplicationCancelOutput{Completed: false}, nil
	}

	b.markJobCanceledAnnotation(ctx, tplCfg.HostID, ns, appID)
	appMgr := k8s.NewApplicationManager(b.k8sManager)
	if err := appMgr.CancelApplication(ctx, tplCfg.HostID, ns, appID); err != nil {
		return nil, err
	}
	b.reclaimTerminalServices(ctx, appMgr, tplCfg.HostID, ns, job)
	return &ApplicationCancelOutput{Completed: true}, nil
}

func (b *K8sApplicationBackend) GetLogs(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, offset string, limitBytes int, role, podName string, tailLines int, keyword, level string) (*JobLogsResult, error) {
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
	reqRole := strings.ToLower(strings.TrimSpace(role))
	allowArchivedFallback := reqRole == "" || reqRole == k8s.AppRoleMaster
	archivedLogs := rawStringValue(job.ResultPreview, resultPreviewFinalLogsSnapshotKey)
	hasArchivedLogs := allowArchivedFallback && strings.TrimSpace(archivedLogs) != ""

	appMgr := k8s.NewApplicationManager(b.k8sManager)
	pods, err := appMgr.GetApplicationPods(ctx, tplCfg.HostID, ns, appID)
	if err != nil {
		if hasArchivedLogs {
			return buildArchivedApplicationLogsResult(template.ID, job, archivedLogs, []k8s.ApplicationPodSummary{}, offset, limitBytes, keyword, level, podName), nil
		}
		return &JobLogsResult{
			Mode:        "application",
			Source:      "k8s-pod",
			Logs:        "",
			EmptyReason: "logs_not_ready",
			ClusterID:   template.ID,
			PodName:     strings.TrimSpace(podName),
			Role:        defaultString(reqRole, k8s.AppRoleMaster),
			Pods:        []k8s.ApplicationPodSummary{},
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}, nil
	}
	summaries := summarizeAppPodInfos(pods)
	selected, resolvedRole, emptyReason := selectApplicationLogPod(pods, role, podName)
	if selected == nil {
		if hasArchivedLogs {
			return buildArchivedApplicationLogsResult(template.ID, job, archivedLogs, summaries, offset, limitBytes, keyword, level, podName), nil
		}
		return &JobLogsResult{
			Mode:        "application",
			Source:      "k8s-pod",
			Logs:        "",
			EmptyReason: emptyReason,
			ClusterID:   template.ID,
			PodName:     strings.TrimSpace(podName),
			Role:        resolvedRole,
			Pods:        summaries,
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}, nil
	}
	fetchTail := k8s.ClampPodLogTailLines(int64(tailLines), defaultK8sLogTailLines)
	podLimitBytes := k8s.PodLogLimitBytesForTailLines(fetchTail)
	rawLogs, logErr := appMgr.GetApplicationPodLogs(ctx, tplCfg.HostID, ns, appID, selected.Name, fetchTail, nil)
	if logErr != nil {
		if hasArchivedLogs {
			return buildArchivedApplicationLogsResult(template.ID, job, archivedLogs, summaries, offset, limitBytes, keyword, level, selected.Name), nil
		}
		return &JobLogsResult{
			Mode:        "application",
			Source:      "k8s-pod",
			Logs:        "",
			EmptyReason: "logs_not_ready",
			ClusterID:   template.ID,
			TailLines:   int(fetchTail),
			PodName:     selected.Name,
			Role:        resolvedRole,
			Pods:        summaries,
			UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		}, nil
	}
	normalized := normalizeLogNewlines(rawLogs)
	hitPodWindowLimit := k8sPodLogsHitWindowLimit(rawLogs, normalized, fetchTail, podLimitBytes)
	effectiveLimit := effectiveK8sLogChunkLimit(offset, limitBytes, fetchTail, podLimitBytes)
	logsText, nextOffset, totalSize, pageEmptyReason, cursorReset, clippedByChunk := paginateK8sPodLogText(normalized, offset, effectiveLimit, keyword, level)
	hitWindow := hitPodWindowLimit || clippedByChunk
	return &JobLogsResult{
		Mode:        "application",
		Source:      "k8s-pod",
		Logs:        logsText,
		EmptyReason: pageEmptyReason,
		ClusterID:   template.ID,
		NextOffset:  nextOffset,
		FileSize:    totalSize,
		HasMore:     hitWindow && fetchTail < k8s.MaxPodLogTailLines,
		Truncated:   hitWindow,
		CursorReset: cursorReset,
		TailLines:   int(fetchTail),
		PodName:     selected.Name,
		Role:        resolvedRole,
		Pods:        summaries,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (b *K8sApplicationBackend) OpenLogStream(ctx context.Context, template *clusterapp.Cluster, job *JobInstance, role, podName string, maxBytes int64) (io.ReadCloser, string, string, error) {
	if b.k8sManager == nil || template == nil || job == nil {
		return nil, "", "", ErrJobLogsUnavailable
	}
	tplCfg := template.K8sApplicationConfig()
	if tplCfg == nil {
		return nil, "", "", ErrJobLogsUnavailable
	}
	appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
	ns := defaultString(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)), tplCfg.Namespace)
	if appID == "" {
		return nil, "", "", ErrJobLogsUnavailable
	}
	appMgr := k8s.NewApplicationManager(b.k8sManager)
	pods, err := appMgr.GetApplicationPods(ctx, tplCfg.HostID, ns, appID)
	if err != nil {
		return nil, "", "", ErrJobLogsUnavailable
	}
	selected, resolvedRole, emptyReason := selectApplicationLogPod(pods, role, podName)
	if selected == nil {
		if emptyReason == "pod_role_mismatch" {
			return nil, "", resolvedRole, fmt.Errorf("%w: pod %q does not match role %q", errApplicationLogRoleMismatch, strings.TrimSpace(podName), resolvedRole)
		}
		return nil, "", resolvedRole, ErrJobLogsUnavailable
	}
	stream, err := appMgr.StreamApplicationPodLogs(ctx, tplCfg.HostID, ns, appID, selected.Name, maxBytes)
	if err != nil {
		return nil, selected.Name, resolvedRole, ErrJobLogsUnavailable
	}
	return stream, selected.Name, resolvedRole, nil
}

func summarizeAppPodInfos(pods []*k8s.PodInfo) []k8s.ApplicationPodSummary {
	out := make([]k8s.ApplicationPodSummary, 0, len(pods))
	for _, pod := range pods {
		if pod == nil {
			continue
		}
		summary := k8s.ApplicationPodSummary{
			Name:          pod.Name,
			Role:          strings.ToLower(strings.TrimSpace(pod.Role)),
			Phase:         pod.Phase,
			Ready:         pod.Ready,
			PodIP:         pod.PodIP,
			NodeName:      pod.NodeName,
			RestartCount:  pod.Restarts,
			WaitingReason: pod.WaitingReason,
		}
		if !pod.StartedAt.IsZero() {
			ts := pod.StartedAt.UTC().Format(time.RFC3339)
			summary.CreatedAt = ts
			summary.StartedAt = ts
		}
		out = append(out, summary)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Role != out[j].Role {
			return out[i].Role == k8s.AppRoleMaster
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func selectApplicationLogPod(pods []*k8s.PodInfo, role, podName string) (*k8s.PodInfo, string, string) {
	reqRole := strings.ToLower(strings.TrimSpace(role))
	reqPod := strings.TrimSpace(podName)
	if reqPod != "" {
		for _, pod := range pods {
			if pod != nil && pod.Name == reqPod {
				podRole := strings.ToLower(strings.TrimSpace(pod.Role))
				if reqRole != "" && podRole != "" && podRole != reqRole {
					return nil, reqRole, "pod_role_mismatch"
				}
				return pod, defaultString(podRole, reqRole), ""
			}
		}
		return nil, defaultString(reqRole, k8s.AppRoleMaster), "pod_not_found"
	}
	if reqRole != "" {
		for _, pod := range pods {
			if pod != nil && strings.EqualFold(strings.TrimSpace(pod.Role), reqRole) {
				return pod, reqRole, ""
			}
		}
		if reqRole == k8s.AppRoleWorker {
			return nil, k8s.AppRoleWorker, "no_worker_pods"
		}
		return nil, reqRole, "logs_not_ready"
	}
	for _, pod := range pods {
		if pod != nil && strings.EqualFold(strings.TrimSpace(pod.Role), k8s.AppRoleMaster) {
			return pod, k8s.AppRoleMaster, ""
		}
	}
	if len(pods) > 0 && pods[0] != nil {
		return pods[0], defaultString(strings.ToLower(strings.TrimSpace(pods[0].Role)), k8s.AppRoleMaster), ""
	}
	return nil, k8s.AppRoleMaster, "logs_not_ready"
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
		if job != nil {
			if archived := archivedK8sEventsFromPreview(job.ResultPreview); len(archived) > 0 {
				return archived, nil
			}
		}
		return []ApplicationK8sEvent{}, nil
	}
	tplCfg := template.K8sApplicationConfig()
	if tplCfg == nil {
		if archived := archivedK8sEventsFromPreview(job.ResultPreview); len(archived) > 0 {
			return archived, nil
		}
		return []ApplicationK8sEvent{}, nil
	}
	appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
	ns := defaultString(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)), tplCfg.Namespace)
	if appID == "" {
		if archived := archivedK8sEventsFromPreview(job.ResultPreview); len(archived) > 0 {
			return archived, nil
		}
		return []ApplicationK8sEvent{}, nil
	}
	rawEvents, err := k8s.NewApplicationManager(b.k8sManager).GetApplicationEvents(ctx, tplCfg.HostID, ns, appID)
	if err != nil {
		if archived := archivedK8sEventsFromPreview(job.ResultPreview); len(archived) > 0 {
			return archived, nil
		}
		return nil, err
	}
	if len(rawEvents) == 0 {
		if archived := archivedK8sEventsFromPreview(job.ResultPreview); len(archived) > 0 {
			return archived, nil
		}
		return []ApplicationK8sEvent{}, nil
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
	if isTerminalAppJobStatus(job.Status) {
		if archived := archivedK8sEventsFromPreview(job.ResultPreview); len(archived) > 0 {
			return mergeApplicationK8sEvents(out, archived), nil
		}
	}
	return out, nil
}
