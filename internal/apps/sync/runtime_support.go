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
	"encoding/base64"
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
	hostapp "github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type AgentCommandSender interface {
	SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (success bool, output string, err error)
}

type ClusterLogProvider interface {
	GetNodeLogs(ctx context.Context, clusterID uint, nodeID uint, req *clusterapp.GetNodeLogsRequest) (string, error)
	GetJobLogMode(ctx context.Context, clusterID uint) (string, error)
}

type ExecutionTargetResolver interface {
	ResolveExecutionTarget(ctx context.Context, clusterID uint, definition JSONMap) (*ExecutionTarget, error)
	ResolveExecutionTargets(ctx context.Context, clusterID uint, definition JSONMap) ([]*ExecutionTarget, error)
}

type ExecutionTarget struct {
	ClusterID     uint
	NodeID        uint
	HostID        uint
	AgentID       string
	InstallDir    string
	Role          string
	HostIP        string
	APIPort       int
	HazelcastPort int
}

type DefaultExecutionTargetResolver struct {
	clusterRepo *clusterapp.Repository
	hostRepo    *hostapp.Repository
}

func NewDefaultExecutionTargetResolver(clusterRepo *clusterapp.Repository, hostRepo *hostapp.Repository) *DefaultExecutionTargetResolver {
	return &DefaultExecutionTargetResolver{clusterRepo: clusterRepo, hostRepo: hostRepo}
}

func (r *DefaultExecutionTargetResolver) ResolveExecutionTarget(ctx context.Context, clusterID uint, definition JSONMap) (*ExecutionTarget, error) {
	targets, err := r.ResolveExecutionTargets(ctx, clusterID, definition)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, ErrExecutionTargetUnavailable
	}
	return targets[0], nil
}

func (r *DefaultExecutionTargetResolver) ResolveExecutionTargets(ctx context.Context, clusterID uint, definition JSONMap) ([]*ExecutionTarget, error) {
	if r == nil || r.clusterRepo == nil || r.hostRepo == nil {
		return nil, ErrExecutionTargetUnavailable
	}
	if clusterID == 0 {
		return nil, ErrLocalClusterRequired
	}
	if nodeID, ok := intValue(definition, "local_node_id", "node_id"); ok && nodeID > 0 {
		node, err := r.clusterRepo.GetNodeByID(ctx, uint(nodeID))
		if err == nil {
			if node.ClusterID != clusterID {
				return nil, fmt.Errorf(
					"sync: local node %d belongs to cluster %d, expected cluster %d: %w",
					node.ID,
					node.ClusterID,
					clusterID,
					ErrExecutionTargetClusterMismatch,
				)
			}
			target, buildErr := r.buildTarget(ctx, node)
			if buildErr != nil {
				return nil, buildErr
			}
			return []*ExecutionTarget{target}, nil
		}
	}
	nodes, err := r.clusterRepo.GetNodesByClusterID(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, ErrExecutionTargetUnavailable
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		return targetNodePriority(nodes[i]) < targetNodePriority(nodes[j])
	})
	targets := make([]*ExecutionTarget, 0, len(nodes))
	for _, node := range nodes {
		target, buildErr := r.buildTarget(ctx, node)
		if buildErr == nil {
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		return nil, ErrExecutionTargetUnavailable
	}
	return targets, nil
}

func targetNodePriority(node *clusterapp.ClusterNode) int {
	if node == nil {
		return 99
	}
	switch node.Role {
	case clusterapp.NodeRoleMasterWorker:
		return 0
	case clusterapp.NodeRoleMaster:
		return 1
	case clusterapp.NodeRoleWorker:
		return 2
	default:
		return 3
	}
}

func (r *DefaultExecutionTargetResolver) buildTarget(ctx context.Context, node *clusterapp.ClusterNode) (*ExecutionTarget, error) {
	if node == nil {
		return nil, ErrExecutionTargetUnavailable
	}
	hostObj, err := r.hostRepo.GetByID(ctx, node.HostID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(hostObj.AgentID) == "" {
		return nil, ErrExecutionTargetUnavailable
	}
	installDir := strings.TrimSpace(node.InstallDir)
	if installDir == "" {
		installDir = "/opt/seatunnel"
	}
	return &ExecutionTarget{
		ClusterID:     node.ClusterID,
		NodeID:        node.ID,
		HostID:        node.HostID,
		AgentID:       strings.TrimSpace(hostObj.AgentID),
		InstallDir:    installDir,
		Role:          string(node.Role),
		HostIP:        strings.TrimSpace(hostObj.IPAddress),
		APIPort:       node.APIPort,
		HazelcastPort: node.HazelcastPort,
	}, nil
}

type LocalRunResponse struct {
	PID        int    `json:"pid"`
	ConfigFile string `json:"config_file"`
	LogFile    string `json:"log_file,omitempty"`
	StatusFile string `json:"status_file,omitempty"`
}

type LocalStatusResponse struct {
	Running    bool   `json:"running"`
	Status     string `json:"status"`
	ExitCode   int    `json:"exit_code"`
	Message    string `json:"message"`
	FinishedAt string `json:"finished_at,omitempty"`
}

type precheckJSONEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type JobLogsResult struct {
	Mode   string `json:"mode"`
	Source string `json:"source"`
	Logs   string `json:"logs"`

	MetricsLog        string                      `json:"metrics_log,omitempty"`
	EmptyReason       string                      `json:"empty_reason,omitempty"`
	ClusterJobLogMode string                      `json:"cluster_job_log_mode,omitempty"`
	ClusterID         uint                        `json:"cluster_id,omitempty"`
	NextOffset        string                      `json:"next_offset,omitempty"`
	FileSize          int64                       `json:"file_size,omitempty"`
	HasMore           bool                        `json:"has_more"`
	Truncated         bool                        `json:"truncated"`
	CursorReset       bool                        `json:"cursor_reset,omitempty"`
	TailLines         int                         `json:"tail_lines,omitempty"`
	PodName           string                      `json:"pod_name,omitempty"`
	Role              string                      `json:"role,omitempty"`
	Pods              []k8s.ApplicationPodSummary `json:"pods,omitempty"`
	UpdatedAt         string                      `json:"updated_at"`
}

type JobLogsDownloadStream struct {
	Filename string
	Source   string
	PodName  string
	Role     string
	Reader   io.ReadCloser
}

type clusterJobLogPayload struct {
	Logs       string `json:"logs"`
	Path       string `json:"path,omitempty"`
	NextOffset string `json:"next_offset,omitempty"`
	FileSize   int64  `json:"file_size,omitempty"`
}

type PreviewCollectEvent struct {
	Type           string                 `json:"type"`
	TableID        string                 `json:"table_id"`
	RowKind        string                 `json:"row_kind"`
	SchemaVersion  int                    `json:"schema_version"`
	Columns        []string               `json:"columns"`
	Data           map[string]interface{} `json:"data"`
	SchemaMismatch bool                   `json:"schema_mismatch"`
	EventType      string                 `json:"event_type"`
	IsRestore      bool                   `json:"is_restore"`
	Statement      string                 `json:"statement"`
	Detail         map[string]interface{} `json:"detail"`
	BeforeColumns  []string               `json:"before_columns"`
	AfterColumns   []string               `json:"after_columns"`
	OccurredAt     string                 `json:"occurred_at"`
}

type PreviewCollectRequest struct {
	PlatformJobID string                   `json:"platform_job_id"`
	EngineJobID   string                   `json:"engine_job_id"`
	Dataset       string                   `json:"dataset"`
	Catalog       map[string]interface{}   `json:"catalog"`
	Columns       []interface{}            `json:"columns"`
	Rows          []map[string]interface{} `json:"rows"`
	Events        []PreviewCollectEvent    `json:"events,omitempty"`
	RowLimit      int                      `json:"row_limit"`
	Page          int                      `json:"page"`
	PageSize      int                      `json:"page_size"`
	Total         int                      `json:"total"`
	Replace       bool                     `json:"replace"`
}

func (s *Service) SetAgentCommandSender(sender AgentCommandSender) { s.agentSender = sender }
func (s *Service) SetExecutionTargetResolver(resolver ExecutionTargetResolver) {
	s.executionTargetResolver = resolver
}
func (s *Service) SetClusterLogProvider(provider ClusterLogProvider) { s.clusterLogProvider = provider }
func (s *Service) SetClusterVersionProvider(provider ClusterVersionProvider) {
	s.clusterVersionProvider = provider
}

func (s *Service) SetClusterK8sCallbackProvider(provider ClusterK8sCallbackProvider) {
	s.clusterK8sCallbackProvider = provider
}

func (s *Service) SetK8sClientManager(mgr *k8s.ClientManager) {
	s.k8sClientManager = mgr
}

func (s *Service) resolveK8sManager() *k8s.ClientManager {
	if s == nil {
		return nil
	}
	if s.k8sClientManager != nil {
		return s.k8sClientManager
	}
	for _, b := range s.appBackends {
		if kb, ok := b.(*K8sApplicationBackend); ok && kb != nil && kb.k8sManager != nil {
			return kb.k8sManager
		}
	}
	if dr, ok := s.runtimeResolver.(*DefaultClusterRuntimeResolver); ok && dr != nil && dr.k8sManager != nil {
		return dr.k8sManager
	}
	return nil
}

func (s *Service) getClusterByID(ctx context.Context, clusterID uint) *clusterapp.Cluster {
	if s == nil || clusterID == 0 {
		return nil
	}
	if s.appClusterProvider != nil {
		if c, err := s.appClusterProvider.Get(ctx, clusterID); err == nil && c != nil {
			return c
		}
	}
	if getter, ok := s.clusterLogProvider.(interface {
		Get(ctx context.Context, id uint) (*clusterapp.Cluster, error)
	}); ok && getter != nil {
		if c, err := getter.Get(ctx, clusterID); err == nil && c != nil {
			return c
		}
	}
	if dr, ok := s.runtimeResolver.(*DefaultClusterRuntimeResolver); ok && dr != nil && dr.clusterRepo != nil {
		if c, err := dr.clusterRepo.GetByID(ctx, clusterID, false); err == nil && c != nil {
			return c
		}
	}
	return nil
}

func taskExecutionMode(task *Task) string {
	if task == nil {
		return "cluster"
	}
	mode := strings.ToLower(strings.TrimSpace(stringValue(task.Definition, "execution_mode")))
	if mode == "local" {
		return "local"
	}
	return "cluster"
}

func submitSpecExecutionMode(spec JSONMap) string {
	mode := strings.ToLower(strings.TrimSpace(stringValue(spec, "execution_mode")))
	if mode == "local" {
		return "local"
	}
	return "cluster"
}

func (s *Service) submitLocalTaskInstance(ctx context.Context, task *Task, createdBy uint, runType RunType, platformJobID string, body []byte, format, jobName string, opts *SubmitOptions) (result *JobInstance, submitErr error) {
	defer func() {
		if submitErr != nil {
			submitErr = task.maskRuntimeError(submitErr)
			s.reportSubmitFailed(ctx, task, &JobInstance{RunType: runType, SubmitSpec: JSONMap{"cluster_id": task.ClusterID, "trigger_source": triggerSourceForSubmit(runType, opts)}}, submitErr)
		}
	}()
	if s.agentSender == nil || s.executionTargetResolver == nil {
		return nil, ErrLocalExecutionUnavailable
	}
	target, err := s.executionTargetResolver.ResolveExecutionTarget(ctx, task.ClusterID, task.Definition)
	if err != nil {
		return nil, err
	}
	params := map[string]string{
		"sub_command":     "sync_local_run",
		"install_dir":     target.InstallDir,
		"cluster_id":      strconv.FormatUint(uint64(target.ClusterID), 10),
		"node_id":         strconv.FormatUint(uint64(target.NodeID), 10),
		"host_id":         strconv.FormatUint(uint64(target.HostID), 10),
		"platform_job_id": platformJobID,
		"job_name":        jobName,
		"content":         string(body),
		"content_format":  normalizeSubmitFormat(format),
	}
	success, output, err := s.agentSender.SendCommand(ctx, target.AgentID, "sync_local_run", params)
	if err != nil {
		return nil, err
	}
	if !success {
		if isLocalSyncCommandUnsupported(output) {
			return nil, fmt.Errorf("sync: local execution requires an upgraded agent that supports sync_local_run")
		}
		return nil, fmt.Errorf("sync: local run failed: %s", strings.TrimSpace(output))
	}
	decodedOutput := unwrapPrecheckPayload(output)
	var localRun LocalRunResponse
	if err := json.Unmarshal([]byte(decodedOutput), &localRun); err != nil {
		return nil, err
	}
	now := time.Now()
	instance := &JobInstance{
		TaskID:        task.ID,
		TaskVersion:   task.CurrentVersion,
		RunType:       runType,
		PlatformJobID: platformJobID,
		EngineJobID:   platformJobID,
		Status:        JobStatusRunning,
		SubmitSpec: JSONMap{
			"execution_mode":    "local",
			"cluster_id":        task.ClusterID,
			"target_node_id":    target.NodeID,
			"target_host_id":    target.HostID,
			"target_agent_id":   target.AgentID,
			"install_dir":       target.InstallDir,
			"format":            normalizeSubmitFormat(format),
			"submitted_content": task.maskRuntime(string(body)),
			"uses_variables":    task.runtimeVariables,
			"submitted_format":  normalizeSubmitFormat(format),
			"job_name":          jobName,
			"trigger_source":    triggerSourceForSubmit(runType, opts),
			"platform_job_id":   platformJobID,
			"config_file":       localRun.ConfigFile,
			"pid":               localRun.PID,
		},
		ResultPreview: JSONMap{
			"job_status":      "RUNNING",
			"submission_mode": "local",
		},
		StartedAt: &now,
		CreatedBy: createdBy,
	}
	applySubmitOptionsToInstance(instance, opts)
	if err := s.repo.CreateJobInstance(ctx, instance); err != nil {
		return nil, err
	}
	return instance, nil
}

func (s *Service) refreshLocalJob(ctx context.Context, instance *JobInstance) (*JobInstance, error) {
	if instance == nil || s.agentSender == nil {
		return instance, nil
	}
	agentID := strings.TrimSpace(stringValue(instance.SubmitSpec, "target_agent_id"))
	if agentID == "" {
		return instance, nil
	}
	params := map[string]string{
		"sub_command":     "sync_local_status",
		"pid":             strconv.Itoa(intValueOrZero(instance.SubmitSpec, "pid")),
		"platform_job_id": strings.TrimSpace(instance.PlatformJobID),
		"install_dir":     strings.TrimSpace(stringValue(instance.SubmitSpec, "install_dir")),
	}
	success, output, err := s.agentSender.SendCommand(ctx, agentID, "sync_local_status", params)
	if err != nil || !success {
		return instance, nil
	}
	decodedOutput := unwrapPrecheckPayload(output)
	var status LocalStatusResponse
	if err := json.Unmarshal([]byte(decodedOutput), &status); err != nil {
		return instance, nil
	}
	previousStatus := instance.Status
	observedStatus := instance.Status
	switch strings.ToLower(strings.TrimSpace(status.Status)) {
	case "success":
		observedStatus = JobStatusSuccess
	case "failed":
		observedStatus = JobStatusFailed
	case "canceled", "cancelled":
		observedStatus = JobStatusCanceled
	case "running":
		observedStatus = JobStatusRunning
	default:
		if status.Running {
			observedStatus = JobStatusRunning
		}
	}
	if (previousStatus == JobStatusCancelRequested || previousStatus == JobStatusCancelling) && observedStatus == JobStatusRunning {
		observedStatus = previousStatus
	}
	instance.Status = observedStatus
	if instance.ResultPreview == nil {
		instance.ResultPreview = JSONMap{}
	}
	instance.ResultPreview["job_status"] = strings.ToUpper(strings.TrimSpace(status.Status))
	instance.ResultPreview["exit_code"] = status.ExitCode
	if strings.TrimSpace(status.Message) != "" {
		instance.ResultPreview["status_message"] = strings.TrimSpace(status.Message)
	}
	if isFinalNormalizedJobStatus(instance.Status) && instance.FinishedAt == nil {
		now := time.Now()
		instance.FinishedAt = &now
		if strings.TrimSpace(status.Message) != "" && instance.Status == JobStatusFailed {
			instance.ErrorMessage = strings.TrimSpace(status.Message)
		}
	}
	if err := s.repo.UpdateJobStatus(ctx, instance.ID, []JobStatus{previousStatus}, applyJobDerivedUpdates(instance, map[string]any{
		"status":         instance.Status,
		"result_preview": instance.ResultPreview,
		"error_message":  instance.ErrorMessage,
		"finished_at":    instance.FinishedAt,
	})); err != nil {
		if errors.Is(err, ErrJobStatusChanged) {
			return s.repo.GetJobInstanceByID(ctx, instance.ID)
		}
		return nil, err
	}
	if err := s.syncExecutionFromJob(ctx, instance); err != nil {
		return nil, err
	}
	return instance, nil
}

func (s *Service) stopLocalJob(ctx context.Context, instance *JobInstance) error {
	if instance == nil || s.agentSender == nil {
		return ErrLocalExecutionUnavailable
	}
	agentID := strings.TrimSpace(stringValue(instance.SubmitSpec, "target_agent_id"))
	if agentID == "" {
		return ErrLocalExecutionUnavailable
	}
	params := map[string]string{
		"sub_command":     "sync_local_stop",
		"pid":             strconv.Itoa(intValueOrZero(instance.SubmitSpec, "pid")),
		"platform_job_id": strings.TrimSpace(instance.PlatformJobID),
		"install_dir":     strings.TrimSpace(stringValue(instance.SubmitSpec, "install_dir")),
	}
	success, output, err := s.agentSender.SendCommand(ctx, agentID, "sync_local_stop", params)
	if err != nil {
		return err
	}
	if !success {
		if isLocalSyncCommandUnsupported(output) {
			return ErrLocalExecutionUnavailable
		}
		return fmt.Errorf("sync: local stop failed: %s", strings.TrimSpace(output))
	}
	return nil
}

func (s *Service) GetJobLogs(ctx context.Context, id uint, offset string, limitBytes int, keyword string, level string) (*JobLogsResult, error) {
	return s.getJobLogsWithOptions(ctx, id, offset, limitBytes, keyword, level, "", "", 0)
}

func (s *Service) getJobLogsWithOptions(ctx context.Context, id uint, offset string, limitBytes int, keyword, level, role, podName string, tailLines int) (*JobLogsResult, error) {
	instance, err := s.repo.GetJobInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.getJobLogsForInstance(ctx, instance, offset, limitBytes, keyword, level, role, podName, tailLines)
}

func (s *Service) getJobLogsForInstance(ctx context.Context, instance *JobInstance, offset string, limitBytes int, keyword, level, role, podName string, tailLines int) (*JobLogsResult, error) {
	if instance == nil {
		return nil, ErrJobInstanceNotFound
	}
	if limitBytes < 0 {
		limitBytes = 0
	}
	emptyResult := &JobLogsResult{
		Logs:        "",
		NextOffset:  "",
		FileSize:    0,
		EmptyReason: "logs_not_ready",
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	if instance.ExternalNextID != nil || instance.ExternalRunPending {
		return attachJobMetricsLog(emptyResult, instance), nil
	}
	if submitSpecExecutionMode(instance.SubmitSpec) == "local" {
		result, err := s.getLocalJobLogs(ctx, instance, offset, limitBytes, keyword, level)
		if errors.Is(err, ErrJobLogsUnavailable) {
			emptyResult.Mode = "local"
			emptyResult.Source = "agent-file"
			return attachJobMetricsLog(emptyResult, instance), nil
		}
		return attachJobMetricsLog(result, instance), err
	}
	if isApplicationJob(instance) {
		backend, template := s.applicationBackendForJob(ctx, instance)
		if backend != nil && template != nil {
			res, logErr := backend.GetLogs(ctx, template, instance, offset, limitBytes, role, podName, tailLines, keyword, level)
			if logErr != nil {
				return nil, logErr
			}
			return attachJobMetricsLog(res, instance), nil
		}
		reqRole := strings.ToLower(strings.TrimSpace(role))
		if reqRole == "" || reqRole == k8s.AppRoleMaster {
			if archivedLogs := rawStringValue(instance.ResultPreview, resultPreviewFinalLogsSnapshotKey); strings.TrimSpace(archivedLogs) != "" {
				res := buildArchivedApplicationLogsResult(clusterIDForJob(ctx, s, instance, nil), instance, archivedLogs, []k8s.ApplicationPodSummary{}, offset, limitBytes, keyword, level, podName)
				return attachJobMetricsLog(res, instance), nil
			}
		}
	}
	clusterID := clusterIDForJob(ctx, s, instance, nil)
	clusterObj := s.getClusterByID(ctx, clusterID)
	if (clusterObj != nil && clusterObj.IsKubernetes()) || s.clusterIsKubernetes(ctx, clusterID) {
		result, logErr := s.getK8sSessionJobLogs(ctx, clusterObj, clusterID, instance, offset, limitBytes, keyword, level, role, podName, tailLines)
		if logErr != nil {
			return nil, logErr
		}
		return attachJobMetricsLog(result, instance), nil
	}
	result, err := s.getClusterJobLogs(ctx, instance, offset, limitBytes, keyword, level)
	if errors.Is(err, ErrJobLogsUnavailable) {
		emptyResult.Mode = "cluster"
		emptyResult.Source = "agent-file"
		emptyResult.ClusterID = clusterID
		if clusterID > 0 && s.clusterLogProvider != nil {
			if mode, logModeErr := s.clusterLogProvider.GetJobLogMode(ctx, clusterID); logModeErr == nil && strings.TrimSpace(mode) != "" {
				emptyResult.ClusterJobLogMode = mode
				if mode == "mixed" {
					emptyResult.EmptyReason = "mixed_log_mode"
				}
			}
		}
		return attachJobMetricsLog(emptyResult, instance), nil
	}
	if result != nil {
		result.ClusterID = clusterID
		result.ClusterJobLogMode = "per_job"
	}
	return attachJobMetricsLog(result, instance), err
}

const (
	defaultK8sLogTailLines  int64 = k8s.DefaultPodLogTailLines
	maxK8sLogTailLines      int   = int(k8s.MaxPodLogTailLines)
	defaultK8sLogChunkBytes int   = 64 * 1024
	maxK8sLogChunkBytes     int   = int(k8s.MaxPodLogLimitBytes)
	maxJobLogDownloadBytes  int64 = k8s.MaxPodLogDownloadBytes
	jobLogDownloadChunkSize int   = 1024 * 1024
	k8sLogAnchorMaxBytes    int   = 256
)

var seatunnelLogLinePrefixPattern = regexp.MustCompile(`^\d{4}[-/]\d{2}[-/]\d{2}[T\s]\d{2}:\d{2}:\d{2}`)

type k8sPodLogEntry struct {
	pod     *k8s.PodInfo
	content string
}

func (s *Service) getK8sSessionJobLogs(ctx context.Context, clusterObj *clusterapp.Cluster, clusterID uint, instance *JobInstance, offset string, limitBytes int, keyword, level, role, podName string, tailLines int) (*JobLogsResult, error) {
	k8sMgr := s.resolveK8sManager()
	if clusterObj == nil || k8sMgr == nil {
		return emptyK8sSessionPodLogs(clusterID, nil, role, podName), nil
	}
	cfg := clusterObj.K8sSessionConfig()
	if cfg == nil {
		return emptyK8sSessionPodLogs(clusterID, nil, role, podName), nil
	}
	sm := k8s.NewSessionManager(k8sMgr)
	pods, err := sm.SessionPods(ctx, cfg, clusterObj.EffectiveClusterCode())
	if err != nil {
		return nil, err
	}
	selected := selectK8sSessionLogPods(pods, role, podName)
	podSummaries := summarizeK8sSessionPods(selected)
	if len(selected) == 0 {
		return emptyK8sSessionPodLogs(clusterID, podSummaries, role, podName), nil
	}
	fetchTail := k8s.ClampPodLogTailLines(int64(tailLines), defaultK8sLogTailLines)
	podLimitBytes := k8s.PodLogLimitBytesForTailLines(fetchTail)
	entries := make([]k8sPodLogEntry, 0, len(selected))
	var lastErr error
	hitPodWindowLimit := false
	for _, pod := range selected {
		raw, podErr := sm.PodLogs(ctx, cfg, pod.Name, fetchTail, nil)
		if podErr != nil {
			lastErr = podErr
			continue
		}
		normalized := normalizeLogNewlines(raw)
		if k8sPodLogsHitWindowLimit(raw, normalized, fetchTail, podLimitBytes) {
			hitPodWindowLimit = true
		}
		entries = append(entries, k8sPodLogEntry{
			pod:     pod,
			content: normalized,
		})
	}
	if len(entries) == 0 && lastErr != nil {
		if allK8sPodsPendingOrWaiting(selected) {
			return emptyK8sSessionPodLogs(clusterID, podSummaries, role, podName), nil
		}
		return nil, lastErr
	}
	fullText := assembleK8sSessionJobLogs(entries, strings.TrimSpace(instance.EngineJobID))
	effectiveLimit := effectiveK8sLogChunkLimit(offset, limitBytes, fetchTail, podLimitBytes)
	filtered, nextOffset, totalSize, emptyReason, cursorReset, clippedByChunk := paginateK8sPodLogText(fullText, offset, effectiveLimit, keyword, level)
	hitWindow := hitPodWindowLimit || clippedByChunk
	resolvedPodName := strings.TrimSpace(podName)
	resolvedRole := strings.ToLower(strings.TrimSpace(role))
	if resolvedPodName == "" && len(selected) == 1 {
		resolvedPodName = selected[0].Name
		if resolvedRole == "" {
			resolvedRole = selected[0].Role
		}
	}
	return &JobLogsResult{
		Mode:        "cluster",
		Source:      "k8s-pod",
		Logs:        filtered,
		EmptyReason: emptyReason,
		ClusterID:   clusterID,
		NextOffset:  nextOffset,
		FileSize:    totalSize,
		HasMore:     hitWindow && fetchTail < k8s.MaxPodLogTailLines,
		Truncated:   hitWindow,
		CursorReset: cursorReset,
		TailLines:   int(fetchTail),
		PodName:     resolvedPodName,
		Role:        resolvedRole,
		Pods:        podSummaries,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func emptyK8sSessionPodLogs(clusterID uint, pods []k8s.ApplicationPodSummary, role, podName string) *JobLogsResult {
	if pods == nil {
		pods = []k8s.ApplicationPodSummary{}
	}
	normalizedRole := strings.ToLower(strings.TrimSpace(role))
	emptyReason := "logs_not_ready"
	if normalizedRole == k8s.AppRoleWorker {
		emptyReason = "no_worker_pods"
	}
	return &JobLogsResult{
		Mode:        "cluster",
		Source:      "k8s-pod",
		Logs:        "",
		EmptyReason: emptyReason,
		ClusterID:   clusterID,
		PodName:     strings.TrimSpace(podName),
		Role:        normalizedRole,
		Pods:        pods,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
}

func effectiveK8sSessionPodRole(pod *k8s.PodInfo) string {
	if pod == nil {
		return ""
	}
	if role := strings.ToLower(strings.TrimSpace(pod.Role)); role != "" {
		return role
	}
	name := strings.ToLower(strings.TrimSpace(pod.Name))
	workload := strings.ToLower(strings.TrimSpace(pod.WorkloadName))
	for _, role := range []string{"hybrid", "master", "worker"} {
		if strings.Contains(workload, "-"+role) || strings.Contains(name, "-"+role) {
			return role
		}
	}
	return ""
}

func selectK8sSessionLogPods(pods []*k8s.PodInfo, role, podName string) []*k8s.PodInfo {
	targetPod := strings.TrimSpace(podName)
	targetRole := strings.ToLower(strings.TrimSpace(role))
	selected := make([]*k8s.PodInfo, 0, len(pods))
	for _, pod := range pods {
		if pod == nil {
			continue
		}
		if targetPod != "" && pod.Name != targetPod {
			continue
		}
		if targetRole != "" && effectiveK8sSessionPodRole(pod) != targetRole {
			continue
		}
		selected = append(selected, pod)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		pi := k8sPodLogRolePriority(effectiveK8sSessionPodRole(selected[i]))
		pj := k8sPodLogRolePriority(effectiveK8sSessionPodRole(selected[j]))
		if pi != pj {
			return pi < pj
		}
		return selected[i].Name < selected[j].Name
	})
	return selected
}

func k8sPodLogRolePriority(role string) int {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "hybrid":
		return 0
	case "master":
		return 1
	case "worker":
		return 2
	default:
		return 3
	}
}

func summarizeK8sSessionPods(pods []*k8s.PodInfo) []k8s.ApplicationPodSummary {
	out := make([]k8s.ApplicationPodSummary, 0, len(pods))
	for _, pod := range pods {
		if pod == nil {
			continue
		}
		summary := k8s.ApplicationPodSummary{
			Name:          pod.Name,
			Role:          effectiveK8sSessionPodRole(pod),
			Phase:         pod.Phase,
			Ready:         pod.Ready,
			PodIP:         pod.PodIP,
			NodeName:      pod.NodeName,
			RestartCount:  pod.Restarts,
			WaitingReason: pod.WaitingReason,
		}
		if !pod.StartedAt.IsZero() {
			summary.CreatedAt = pod.StartedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, summary)
	}
	return out
}

func allK8sPodsPendingOrWaiting(pods []*k8s.PodInfo) bool {
	if len(pods) == 0 {
		return true
	}
	for _, pod := range pods {
		if pod == nil {
			continue
		}
		if pod.Ready || (strings.EqualFold(pod.Phase, "Running") && strings.TrimSpace(pod.WaitingReason) == "") {
			return false
		}
	}
	return true
}

func assembleK8sSessionJobLogs(entries []k8sPodLogEntry, engineJobID string) string {
	if engineJobID != "" {
		matched := make([]k8sPodLogEntry, 0, len(entries))
		for _, entry := range entries {
			if filtered := filterLinesByEngineJobID(entry.content, engineJobID); strings.TrimSpace(filtered) != "" {
				matched = append(matched, k8sPodLogEntry{pod: entry.pod, content: filtered})
			}
		}
		if len(matched) > 0 {
			return joinK8sPodLogEntries(matched)
		}
	}
	nonEmpty := make([]k8sPodLogEntry, 0, len(entries))
	for _, entry := range entries {
		if strings.TrimSpace(entry.content) != "" {
			nonEmpty = append(nonEmpty, entry)
		}
	}
	return joinK8sPodLogEntries(nonEmpty)
}

func joinK8sPodLogEntries(entries []k8sPodLogEntry) string {
	if len(entries) == 0 {
		return ""
	}
	if len(entries) == 1 {
		return strings.TrimRight(entries[0].content, "\r\n")
	}
	sections := make([]string, 0, len(entries))
	for _, entry := range entries {
		body := strings.TrimRight(entry.content, "\r\n")
		if strings.TrimSpace(body) == "" {
			continue
		}
		role := strings.TrimSpace(entry.pod.Role)
		if role != "" {
			sections = append(sections, fmt.Sprintf("=== %s (%s) ===\n%s", entry.pod.Name, role, body))
		} else {
			sections = append(sections, fmt.Sprintf("=== %s ===\n%s", entry.pod.Name, body))
		}
	}
	return strings.Join(sections, "\n")
}

func filterLinesByEngineJobID(raw string, engineJobID string) string {
	jobID := strings.TrimSpace(engineJobID)
	if jobID == "" || strings.TrimSpace(raw) == "" {
		return ""
	}
	lines := strings.Split(normalizeLogNewlines(raw), "\n")
	kept := make([]string, 0, len(lines))
	inMatch := false
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if strings.Contains(line, jobID) {
			inMatch = true
			kept = append(kept, line)
			continue
		}
		if inMatch {
			if strings.TrimSpace(line) == "" || seatunnelLogLinePrefixPattern.MatchString(line) {
				inMatch = false
				continue
			}
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

type k8sLogCursor struct {
	offset     int64
	anchorLen  int
	anchorHash uint64
	hasAnchor  bool
	clipped    bool
}

func countLogLines(text string) int {
	if text == "" {
		return 0
	}
	trimmed := strings.TrimSuffix(text, "\n")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

func k8sPodLogsHitWindowLimit(raw, normalized string, fetchTail, podLimitBytes int64) bool {
	if fetchTail > 0 && int64(countLogLines(normalized)) >= fetchTail {
		return true
	}
	if podLimitBytes > 0 && int64(len(raw)) >= podLimitBytes {
		return true
	}
	return false
}

func effectiveK8sLogChunkLimit(rawOffset string, limitBytes int, fetchTail, podLimitBytes int64) int {
	if limitBytes <= 0 {
		limitBytes = defaultK8sLogChunkBytes
	}
	if strings.TrimSpace(rawOffset) == "" && fetchTail > defaultK8sLogTailLines && podLimitBytes > int64(limitBytes) {
		limitBytes = int(podLimitBytes)
	}
	if limitBytes > maxK8sLogChunkBytes {
		limitBytes = maxK8sLogChunkBytes
	}
	return limitBytes
}

func k8sLogHeadAnchor(fullText string) (int, uint64) {
	n := len(fullText)
	if n == 0 {
		return 0, 0
	}
	if n > k8sLogAnchorMaxBytes {
		n = k8sLogAnchorMaxBytes
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(fullText[:n]))
	return n, h.Sum64()
}

func parseK8sLogCursor(raw string) (k8sLogCursor, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return k8sLogCursor{}, false
	}
	parts := strings.Split(trimmed, ":")
	offset, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || offset < 0 {
		return k8sLogCursor{}, false
	}
	cursor := k8sLogCursor{offset: offset}
	if len(parts) == 1 {
		return cursor, true
	}
	if len(parts) < 3 || len(parts) > 4 {
		return k8sLogCursor{}, false
	}
	anchorLen, err := strconv.Atoi(parts[1])
	if err != nil || anchorLen < 0 || anchorLen > k8sLogAnchorMaxBytes {
		return k8sLogCursor{}, false
	}
	anchorHash, err := strconv.ParseUint(parts[2], 16, 64)
	if err != nil {
		return k8sLogCursor{}, false
	}
	cursor.anchorLen = anchorLen
	cursor.anchorHash = anchorHash
	cursor.hasAnchor = anchorLen > 0
	if len(parts) == 4 {
		if parts[3] != "c" {
			return k8sLogCursor{}, false
		}
		cursor.clipped = true
	}
	return cursor, true
}

func formatK8sLogCursor(offset int64, fullText string, clipped bool) string {
	anchorLen, anchorHash := k8sLogHeadAnchor(fullText)
	if anchorLen == 0 {
		return strconv.FormatInt(offset, 10)
	}
	if clipped {
		return fmt.Sprintf("%d:%d:%x:c", offset, anchorLen, anchorHash)
	}
	return fmt.Sprintf("%d:%d:%x", offset, anchorLen, anchorHash)
}

func k8sLogCursorAnchorMatches(fullText string, cursor k8sLogCursor) bool {
	if !cursor.hasAnchor {
		return true
	}
	if cursor.anchorLen > len(fullText) {
		return false
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(fullText[:cursor.anchorLen]))
	return h.Sum64() == cursor.anchorHash
}

func alignTailStart(fullText string, start int64) int64 {
	totalSize := int64(len(fullText))
	if start <= 0 || start >= totalSize {
		return start
	}
	if fullText[start-1] == '\n' {
		return start
	}
	if idx := strings.IndexByte(fullText[start:], '\n'); idx >= 0 {
		candidate := start + int64(idx) + 1
		if candidate < totalSize {
			return candidate
		}
	}
	for start < totalSize && !utf8.RuneStart(fullText[start]) {
		start++
	}
	return start
}

func paginateK8sPodLogText(fullText, rawOffset string, limitBytes int, keyword, level string) (string, string, int64, string, bool, bool) {
	chunk, nextOffset, totalSize, cursorReset, clippedByChunk := sliceLogChunkByOffset(fullText, rawOffset, limitBytes)
	filtered := filterLogLines(chunk, keyword, level)
	emptyReason := ""
	if totalSize == 0 {
		emptyReason = "logs_not_ready"
	}
	return filtered, nextOffset, totalSize, emptyReason, cursorReset, clippedByChunk
}

func sliceLogChunkByOffset(fullText string, rawOffset string, limitBytes int) (string, string, int64, bool, bool) {
	totalSize := int64(len(fullText))
	if limitBytes <= 0 {
		limitBytes = defaultK8sLogChunkBytes
	}
	if limitBytes > maxK8sLogChunkBytes {
		limitBytes = maxK8sLogChunkBytes
	}
	var start int64
	cursorReset := false
	clippedByChunk := false
	trimmedOffset := strings.TrimSpace(rawOffset)
	if trimmedOffset == "" {
		start = totalSize - int64(limitBytes)
		if start < 0 {
			start = 0
		}
		if start > 0 {
			start = alignTailStart(fullText, start)
			clippedByChunk = true
		}
	} else {
		cursor, valid := parseK8sLogCursor(trimmedOffset)
		if !valid || cursor.offset > totalSize || !k8sLogCursorAnchorMatches(fullText, cursor) {
			cursorReset = true
			start = totalSize - int64(limitBytes)
			if start < 0 {
				start = 0
			}
			if start > 0 {
				start = alignTailStart(fullText, start)
				clippedByChunk = true
			}
		} else {
			start = cursor.offset
			clippedByChunk = cursor.clipped
		}
	}
	end := start + int64(limitBytes)
	if end > totalSize {
		end = totalSize
	}
	buf := fullText[start:end]
	if end < totalSize && len(buf) > 0 {
		if idx := strings.LastIndexByte(buf, '\n'); idx >= 0 {
			buf = buf[:idx+1]
		} else {
			for len(buf) > 0 && !utf8.RuneStart(fullText[start+int64(len(buf))]) {
				buf = buf[:len(buf)-1]
			}
		}
	}
	nextOffset := start + int64(len(buf))
	return buf, formatK8sLogCursor(nextOffset, fullText, clippedByChunk), totalSize, cursorReset, clippedByChunk
}

func (s *Service) OpenJobLogsDownloadForActor(ctx context.Context, actor executionapp.Actor, id uint, role, podName string) (*JobLogsDownloadStream, error) {
	instance, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.openJobLogsDownloadForInstance(ctx, instance, role, podName)
}

func (s *Service) openJobLogsDownloadForInstance(ctx context.Context, instance *JobInstance, role, podName string) (*JobLogsDownloadStream, error) {
	if instance != nil && (instance.ExternalNextID != nil || instance.ExternalRunPending) {
		return nil, ErrJobLogsUnavailable
	}
	if instance == nil {
		return nil, ErrJobInstanceNotFound
	}
	if submitSpecExecutionMode(instance.SubmitSpec) == "local" {
		return s.openLocalJobLogsDownload(ctx, instance, role)
	}
	if isApplicationJob(instance) {
		return s.openApplicationJobLogsDownload(ctx, instance, role, podName)
	}
	clusterID := clusterIDForJob(ctx, s, instance, nil)
	clusterObj := s.getClusterByID(ctx, clusterID)
	if (clusterObj != nil && clusterObj.IsKubernetes()) || s.clusterIsKubernetes(ctx, clusterID) {
		return s.openK8sSessionJobLogsDownload(ctx, clusterObj, instance, role, podName)
	}
	return s.openClusterJobLogsDownload(ctx, instance, role)
}

func (s *Service) openApplicationJobLogsDownload(ctx context.Context, instance *JobInstance, role, podName string) (*JobLogsDownloadStream, error) {
	reqRole := strings.ToLower(strings.TrimSpace(role))
	allowArchivedFallback := reqRole == "" || reqRole == k8s.AppRoleMaster
	archivedLogs := rawStringValue(instance.ResultPreview, resultPreviewFinalLogsSnapshotKey)
	hasArchivedLogs := allowArchivedFallback && strings.TrimSpace(archivedLogs) != ""

	backend, template := s.applicationBackendForJob(ctx, instance)
	if backend != nil && template != nil {
		if streamer, ok := backend.(ApplicationLogStreamer); ok {
			reader, resolvedPod, resolvedRole, streamErr := streamer.OpenLogStream(ctx, template, instance, role, podName, maxJobLogDownloadBytes)
			if streamErr == nil && reader != nil {
				finalRole := defaultString(strings.ToLower(strings.TrimSpace(resolvedRole)), k8s.AppRoleMaster)
				return &JobLogsDownloadStream{
					Filename: jobLogsDownloadFilename(instance.ID, finalRole),
					Source:   "k8s-pod",
					PodName:  resolvedPod,
					Role:     finalRole,
					Reader:   reader,
				}, nil
			}
			if errors.Is(streamErr, errApplicationLogRoleMismatch) {
				return nil, streamErr
			}
		} else if res, logErr := backend.GetLogs(ctx, template, instance, "0", maxK8sLogChunkBytes, role, podName, maxK8sLogTailLines, "", ""); logErr == nil && res != nil && strings.TrimSpace(res.Logs) != "" {
			finalRole := defaultString(strings.ToLower(strings.TrimSpace(res.Role)), k8s.AppRoleMaster)
			return &JobLogsDownloadStream{
				Filename: jobLogsDownloadFilename(instance.ID, finalRole),
				Source:   defaultString(res.Source, "k8s-pod"),
				PodName:  res.PodName,
				Role:     finalRole,
				Reader:   io.NopCloser(strings.NewReader(normalizeLogNewlines(res.Logs))),
			}, nil
		}
	}
	if hasArchivedLogs {
		resolvedPod := strings.TrimSpace(stringValue(instance.ResultPreview, "master_pod_name"))
		if resolvedPod == "" {
			resolvedPod = strings.TrimSpace(podName)
		}
		return &JobLogsDownloadStream{
			Filename: jobLogsDownloadFilename(instance.ID, k8s.AppRoleMaster),
			Source:   appArchivedSnapshotLogSource,
			PodName:  resolvedPod,
			Role:     k8s.AppRoleMaster,
			Reader:   io.NopCloser(strings.NewReader(normalizeLogNewlines(archivedLogs))),
		}, nil
	}
	return nil, ErrJobLogsUnavailable
}

func (s *Service) openK8sSessionJobLogsDownload(ctx context.Context, clusterObj *clusterapp.Cluster, instance *JobInstance, role, podName string) (*JobLogsDownloadStream, error) {
	archivedLogs := rawStringValue(instance.ResultPreview, resultPreviewFinalLogsSnapshotKey)
	archivedFallback := func() (*JobLogsDownloadStream, error) {
		if strings.TrimSpace(archivedLogs) != "" {
			finalRole := defaultString(strings.ToLower(strings.TrimSpace(role)), "session")
			return &JobLogsDownloadStream{
				Filename: jobLogsDownloadFilename(instance.ID, finalRole),
				Source:   appArchivedSnapshotLogSource,
				PodName:  strings.TrimSpace(podName),
				Role:     finalRole,
				Reader:   io.NopCloser(strings.NewReader(normalizeLogNewlines(archivedLogs))),
			}, nil
		}
		return nil, ErrJobLogsUnavailable
	}
	k8sMgr := s.resolveK8sManager()
	if clusterObj == nil || k8sMgr == nil {
		return archivedFallback()
	}
	cfg := clusterObj.K8sSessionConfig()
	if cfg == nil {
		return archivedFallback()
	}
	sm := k8s.NewSessionManager(k8sMgr)
	pods, err := sm.SessionPods(ctx, cfg, clusterObj.EffectiveClusterCode())
	if err != nil {
		return archivedFallback()
	}
	selected := selectK8sSessionLogPods(pods, role, podName)
	if len(selected) == 0 {
		return archivedFallback()
	}
	if len(selected) == 1 {
		reader, streamErr := sm.StreamPodLogs(ctx, cfg, selected[0].Name, maxJobLogDownloadBytes)
		if streamErr != nil {
			return archivedFallback()
		}
		finalRole := defaultString(strings.ToLower(strings.TrimSpace(role)), effectiveK8sSessionPodRole(selected[0]))
		return &JobLogsDownloadStream{
			Filename: jobLogsDownloadFilename(instance.ID, finalRole),
			Source:   "k8s-pod",
			PodName:  selected[0].Name,
			Role:     finalRole,
			Reader:   reader,
		}, nil
	}
	multiReader, streamErr := newMultiPodLogStream(ctx, sm, cfg, selected, maxJobLogDownloadBytes)
	if streamErr != nil {
		return archivedFallback()
	}
	finalRole := defaultString(strings.ToLower(strings.TrimSpace(role)), "all")
	return &JobLogsDownloadStream{
		Filename: jobLogsDownloadFilename(instance.ID, finalRole),
		Source:   "k8s-pod",
		Role:     finalRole,
		Reader:   multiReader,
	}, nil
}

func (s *Service) openLocalJobLogsDownload(ctx context.Context, instance *JobInstance, role string) (*JobLogsDownloadStream, error) {
	reader, err := newChunkedJobLogsReader("0", maxJobLogDownloadBytes, func(offset string) (*JobLogsResult, bool, error) {
		res, fetchErr := s.getLocalJobLogs(ctx, instance, offset, jobLogDownloadChunkSize, "", "")
		if fetchErr != nil {
			return nil, true, fetchErr
		}
		reachedEOF := res == nil || res.NextOffset == "" || res.NextOffset == offset || (res.FileSize > 0 && parseInt64OrZero(res.NextOffset) >= res.FileSize)
		return res, reachedEOF, nil
	})
	if err != nil {
		return nil, err
	}
	finalRole := defaultString(strings.ToLower(strings.TrimSpace(role)), "local")
	return &JobLogsDownloadStream{
		Filename: jobLogsDownloadFilename(instance.ID, finalRole),
		Source:   "agent-file",
		Role:     finalRole,
		Reader:   reader,
	}, nil
}

func (s *Service) openClusterJobLogsDownload(ctx context.Context, instance *JobInstance, role string) (*JobLogsDownloadStream, error) {
	reader, err := newChunkedJobLogsReader("", maxJobLogDownloadBytes, func(offset string) (*JobLogsResult, bool, error) {
		res, fetchErr := s.getClusterJobLogs(ctx, instance, offset, jobLogDownloadChunkSize, "", "")
		if fetchErr != nil {
			return nil, true, fetchErr
		}
		reachedEOF := res == nil || res.NextOffset == "" || res.NextOffset == offset
		if !reachedEOF && res.FileSize > 0 {
			var sum int64
			for _, v := range decodeClusterLogOffset(res.NextOffset) {
				sum += v
			}
			if sum >= res.FileSize {
				reachedEOF = true
			}
		}
		return res, reachedEOF, nil
	})
	if err != nil {
		if archivedLogs := rawStringValue(instance.ResultPreview, resultPreviewFinalLogsSnapshotKey); strings.TrimSpace(archivedLogs) != "" {
			finalRole := defaultString(strings.ToLower(strings.TrimSpace(role)), "cluster")
			return &JobLogsDownloadStream{
				Filename: jobLogsDownloadFilename(instance.ID, finalRole),
				Source:   appArchivedSnapshotLogSource,
				Role:     finalRole,
				Reader:   io.NopCloser(strings.NewReader(normalizeLogNewlines(archivedLogs))),
			}, nil
		}
		return nil, err
	}
	finalRole := defaultString(strings.ToLower(strings.TrimSpace(role)), "cluster")
	return &JobLogsDownloadStream{
		Filename: jobLogsDownloadFilename(instance.ID, finalRole),
		Source:   "agent-file",
		Role:     finalRole,
		Reader:   reader,
	}, nil
}

type multiPodLogStream struct {
	ctx       context.Context
	sm        *k8s.SessionManager
	cfg       *k8s.SessionConfig
	pods      []*k8s.PodInfo
	nextIndex int
	remaining int64
	headerBuf string
	current   io.ReadCloser
	wroteAny  bool
}

func newMultiPodLogStream(ctx context.Context, sm *k8s.SessionManager, cfg *k8s.SessionConfig, pods []*k8s.PodInfo, maxBytes int64) (io.ReadCloser, error) {
	stream := &multiPodLogStream{
		ctx:       ctx,
		sm:        sm,
		cfg:       cfg,
		pods:      pods,
		remaining: k8s.ClampPodLogDownloadBytes(maxBytes),
	}
	if err := stream.openNext(); err != nil {
		return nil, err
	}
	return stream, nil
}

func (m *multiPodLogStream) openNext() error {
	if m.current != nil {
		_ = m.current.Close()
		m.current = nil
	}
	for m.nextIndex < len(m.pods) && m.remaining > 0 {
		pod := m.pods[m.nextIndex]
		m.nextIndex++
		if pod == nil {
			continue
		}
		reader, err := m.sm.StreamPodLogs(m.ctx, m.cfg, pod.Name, m.remaining)
		if err != nil {
			continue
		}
		role := effectiveK8sSessionPodRole(pod)
		header := fmt.Sprintf("=== %s ===\n", pod.Name)
		if role != "" {
			header = fmt.Sprintf("=== %s (%s) ===\n", pod.Name, role)
		}
		if m.wroteAny {
			header = "\n" + header
		}
		m.headerBuf = header
		m.current = reader
		return nil
	}
	if !m.wroteAny {
		return ErrJobLogsUnavailable
	}
	return io.EOF
}

func (m *multiPodLogStream) Read(p []byte) (int, error) {
	for {
		if m.remaining <= 0 {
			return 0, io.EOF
		}
		if len(m.headerBuf) > 0 {
			limit := len(p)
			if int64(limit) > m.remaining {
				limit = int(m.remaining)
			}
			n := copy(p[:limit], m.headerBuf)
			m.headerBuf = m.headerBuf[n:]
			m.remaining -= int64(n)
			m.wroteAny = true
			return n, nil
		}
		if m.current == nil {
			err := m.openNext()
			if err != nil {
				return 0, err
			}
			continue
		}
		target := p
		if int64(len(target)) > m.remaining {
			target = p[:m.remaining]
		}
		n, err := m.current.Read(target)
		if n > 0 {
			m.remaining -= int64(n)
			m.wroteAny = true
			return n, nil
		}
		if err != nil {
			_ = m.current.Close()
			m.current = nil
			if errors.Is(err, io.EOF) {
				if openErr := m.openNext(); openErr != nil {
					return 0, openErr
				}
				continue
			}
			return 0, err
		}
	}
}

func (m *multiPodLogStream) Close() error {
	if m.current != nil {
		err := m.current.Close()
		m.current = nil
		return err
	}
	return nil
}

type chunkedJobLogsReader struct {
	fetch       func(offset string) (*JobLogsResult, bool, error)
	nextOffset  string
	buf         string
	remaining   int64
	done        bool
	chunksRead  int
	maxChunks   int
	needNewline bool
}

func newChunkedJobLogsReader(initialOffset string, maxBytes int64, fetch func(offset string) (*JobLogsResult, bool, error)) (io.ReadCloser, error) {
	limit := k8s.ClampPodLogDownloadBytes(maxBytes)
	maxChunks := int(limit/int64(jobLogDownloadChunkSize)) + 4
	r := &chunkedJobLogsReader{
		fetch:      fetch,
		nextOffset: initialOffset,
		remaining:  limit,
		maxChunks:  maxChunks,
	}
	if err := r.fill(true); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *chunkedJobLogsReader) fill(initial bool) error {
	for !r.done && len(r.buf) == 0 && r.remaining > 0 {
		if r.chunksRead >= r.maxChunks {
			r.done = true
			return nil
		}
		r.chunksRead++
		res, reachedEOF, err := r.fetch(r.nextOffset)
		if err != nil {
			if initial {
				return err
			}
			r.done = true
			return nil
		}
		if res == nil {
			r.done = true
			return nil
		}
		chunk := normalizeLogNewlines(res.Logs)
		if chunk != "" {
			if r.needNewline {
				chunk = "\n" + chunk
			}
			r.needNewline = !strings.HasSuffix(chunk, "\n")
			r.buf = chunk
		}
		r.nextOffset = res.NextOffset
		if reachedEOF || chunk == "" {
			r.done = true
		}
		if initial {
			return nil
		}
	}
	return nil
}

func (r *chunkedJobLogsReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	if len(r.buf) == 0 {
		if r.done {
			return 0, io.EOF
		}
		if err := r.fill(false); err != nil {
			return 0, err
		}
		if len(r.buf) == 0 {
			return 0, io.EOF
		}
	}
	limit := len(p)
	if int64(limit) > r.remaining {
		limit = int(r.remaining)
	}
	n := copy(p[:limit], r.buf)
	r.buf = r.buf[n:]
	r.remaining -= int64(n)
	return n, nil
}

func (r *chunkedJobLogsReader) Close() error {
	r.done = true
	r.buf = ""
	return nil
}

func sanitizeDownloadFilenamePart(raw string) string {
	var b strings.Builder
	for _, ch := range raw {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			b.WriteRune(ch)
		}
	}
	return b.String()
}

func jobLogsDownloadFilename(jobID uint, role string) string {
	safeRole := sanitizeDownloadFilenamePart(strings.ToLower(strings.TrimSpace(role)))
	if safeRole == "" {
		safeRole = "all"
	}
	return fmt.Sprintf("stx-job-%d-%s.log", jobID, safeRole)
}

func streamRedactedLogs(w io.Writer, r io.Reader, maxBytes int64) (int64, error) {
	return audit.StreamRedactedText(w, r, maxBytes)
}

func (s *Service) getLocalJobLogs(ctx context.Context, instance *JobInstance, offset string, limitBytes int, keyword string, level string) (*JobLogsResult, error) {
	if s.agentSender == nil {
		return nil, ErrLocalExecutionUnavailable
	}
	agentID := strings.TrimSpace(stringValue(instance.SubmitSpec, "target_agent_id"))
	platformJobID := strings.TrimSpace(instance.PlatformJobID)
	if agentID == "" || platformJobID == "" {
		return nil, ErrJobLogsUnavailable
	}
	success, output, err := s.agentSender.SendCommand(ctx, agentID, "sync_local_logs", map[string]string{
		"sub_command":     "sync_local_logs",
		"platform_job_id": platformJobID,
		"keyword":         strings.TrimSpace(keyword),
		"level":           strings.TrimSpace(level),
		"install_dir":     strings.TrimSpace(stringValue(instance.SubmitSpec, "install_dir")),
		"offset":          strings.TrimSpace(offset),
		"limit_bytes":     strconv.Itoa(limitBytes),
	})
	if err != nil {
		return nil, err
	}
	if !success {
		if isLocalSyncCommandUnsupported(output) {
			return nil, ErrLocalExecutionUnavailable
		}
		return nil, fmt.Errorf("sync: get local logs failed: %s", strings.TrimSpace(output))
	}
	decodedOutput := unwrapPrecheckPayload(output)
	var payload struct {
		Logs       string `json:"logs"`
		NextOffset string `json:"next_offset"`
		FileSize   int64  `json:"file_size"`
	}
	if err := json.Unmarshal([]byte(decodedOutput), &payload); err != nil {
		return nil, err
	}
	return &JobLogsResult{Mode: "local", Source: "agent-file", Logs: payload.Logs, NextOffset: payload.NextOffset, FileSize: payload.FileSize, UpdatedAt: time.Now().Format(time.RFC3339)}, nil
}

func (s *Service) getClusterJobLogs(ctx context.Context, instance *JobInstance, offset string, limitBytes int, keyword string, level string) (*JobLogsResult, error) {
	if s.agentSender == nil || strings.TrimSpace(instance.EngineJobID) == "" {
		return nil, ErrJobLogsUnavailable
	}
	targets := s.resolveClusterLogTargets(ctx, instance)
	if len(targets) == 0 {
		return nil, ErrJobLogsUnavailable
	}
	logs, nextOffset, fileSize, found, err := s.readClusterLogsFromTargets(ctx, instance, targets, offset, limitBytes, keyword, level)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrJobLogsUnavailable
	}
	return &JobLogsResult{Mode: "cluster", Source: "agent-file", Logs: logs, NextOffset: nextOffset, FileSize: fileSize, UpdatedAt: time.Now().Format(time.RFC3339)}, nil
}

func (s *Service) resolveClusterLogTargets(ctx context.Context, instance *JobInstance) []*ExecutionTarget {
	targets := make([]*ExecutionTarget, 0, 4)
	seen := make(map[string]struct{})
	appendTarget := func(target *ExecutionTarget) {
		if target == nil {
			return
		}
		agentID := strings.TrimSpace(target.AgentID)
		installDir := strings.TrimSpace(target.InstallDir)
		if agentID == "" || installDir == "" {
			return
		}
		hostKey := strings.TrimSpace(target.HostIP)
		if target.HostID > 0 {
			hostKey = fmt.Sprintf("host:%d", target.HostID)
		}
		if hostKey == "" {
			hostKey = "agent:" + agentID
		}
		key := hostKey + "|" + installDir
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		targets = append(targets, target)
	}
	appendTarget(&ExecutionTarget{
		AgentID:    strings.TrimSpace(stringValue(instance.SubmitSpec, "target_agent_id")),
		InstallDir: strings.TrimSpace(stringValue(instance.SubmitSpec, "install_dir")),
	})
	if s.executionTargetResolver == nil {
		return targets
	}
	clusterID := uintValue(instance.SubmitSpec, "cluster_id")
	resolved, err := s.executionTargetResolver.ResolveExecutionTargets(ctx, clusterID, nil)
	if err != nil {
		return targets
	}
	for _, target := range resolved {
		appendTarget(target)
	}
	return targets
}

func (s *Service) readClusterLogsFromTargets(ctx context.Context, instance *JobInstance, targets []*ExecutionTarget, offset string, limitBytes int, keyword string, level string) (string, string, int64, bool, error) {
	chunks := make([]string, 0, len(targets))
	found := false
	cursor := decodeClusterLogOffset(offset)
	nextCursor := make(map[string]int64)
	var totalFileSize int64
	for _, target := range targets {
		targetKey := buildClusterLogTargetKey(target)
		success, output, err := s.agentSender.SendCommand(ctx, target.AgentID, "sync_job_logs", map[string]string{
			"sub_command":     "sync_job_logs",
			"platform_job_id": strings.TrimSpace(instance.PlatformJobID),
			"engine_job_id":   strings.TrimSpace(instance.EngineJobID),
			"keyword":         strings.TrimSpace(keyword),
			"level":           strings.TrimSpace(level),
			"install_dir":     target.InstallDir,
			"offset":          strconv.FormatInt(cursor[targetKey], 10),
			"limit_bytes":     strconv.Itoa(limitBytes),
		})
		if err != nil || !success {
			continue
		}
		decodedOutput := unwrapPrecheckPayload(output)
		var payload clusterJobLogPayload
		if jsonErr := json.Unmarshal([]byte(decodedOutput), &payload); jsonErr != nil {
			continue
		}
		found = true
		if payload.NextOffset != "" {
			nextCursor[targetKey] = parseInt64OrZero(payload.NextOffset)
		}
		totalFileSize += payload.FileSize
		chunks = append(chunks, payload.Logs)
	}
	if !found {
		return "", "", 0, false, ErrJobLogsUnavailable
	}
	return mergeLogChunks(chunks), encodeClusterLogOffset(nextCursor), totalFileSize, true, nil
}

func buildClusterLogTargetKey(target *ExecutionTarget) string {
	hostKey := strings.TrimSpace(target.HostIP)
	if target.HostID > 0 {
		hostKey = fmt.Sprintf("host:%d", target.HostID)
	}
	if hostKey == "" {
		hostKey = "agent:" + strings.TrimSpace(target.AgentID)
	}
	return hostKey + "|" + strings.TrimSpace(target.InstallDir)
}

func decodeClusterLogOffset(raw string) map[string]int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return map[string]int64{}
	}
	decoded, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		return map[string]int64{}
	}
	result := make(map[string]int64)
	_ = json.Unmarshal(decoded, &result)
	return result
}

func encodeClusterLogOffset(cursor map[string]int64) string {
	if len(cursor) == 0 {
		return ""
	}
	body, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(body)
}

func parseInt64OrZero(raw string) int64 {
	value, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return value
}

func attachJobMetricsLog(result *JobLogsResult, instance *JobInstance) *JobLogsResult {
	if result == nil || instance == nil {
		return result
	}
	result.MetricsLog = latestMetricsBlockFromPreview(instance.ResultPreview)
	if result.MetricsLog == "" && instance.ResultPreview != nil {
		if raw, ok := instance.ResultPreview["metrics"].(map[string]interface{}); ok {
			result.MetricsLog = FormatJobMetricsLogBlock(raw, time.Now().UTC(), isFinalNormalizedJobStatus(instance.Status))
		}
	}
	if result.Logs != "" {
		result.Logs = normalizeLogNewlines(result.Logs)
	}
	return result
}

func mergeLogChunks(chunks []string) string {
	merged := make([]string, 0, 256)
	for _, chunk := range chunks {
		chunk = normalizeLogNewlines(chunk)
		for _, line := range strings.Split(chunk, "\n") {

			if strings.TrimSpace(line) == "" {
				continue
			}
			merged = append(merged, strings.TrimRight(line, "\r"))
		}
	}
	if len(merged) == 0 {
		return ""
	}
	return strings.Join(merged, "\n")
}

func isLocalSyncCommandUnsupported(output string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(output)), "unknown precheck sub-command")
}

func unwrapPrecheckPayload(output string) string {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return trimmed
	}
	var envelope precheckJSONEnvelope
	if err := json.Unmarshal([]byte(trimmed), &envelope); err == nil {
		message := strings.TrimSpace(envelope.Message)
		if message != "" {
			return message
		}
	}
	return trimmed
}

func (s *Service) CollectPreview(ctx context.Context, req *PreviewCollectRequest) error {
	if req == nil {
		return ErrPreviewPayloadInvalid
	}
	instance, err := s.repo.GetPreviewJobInstanceByPlatformOrEngineJobID(ctx, strings.TrimSpace(req.PlatformJobID), strings.TrimSpace(req.EngineJobID))
	if err != nil {
		return err
	}
	session, err := s.repo.GetPreviewSessionByJobInstanceID(ctx, instance.ID)
	if err != nil {
		if !errors.Is(err, ErrPreviewSessionNotFound) && !errors.Is(err, ErrJobInstanceNotFound) {
			return err
		}
		now := time.Now()
		session = &PreviewSession{
			JobInstanceID:  instance.ID,
			TaskID:         instance.TaskID,
			PlatformJobID:  strings.TrimSpace(instance.PlatformJobID),
			EngineJobID:    strings.TrimSpace(instance.EngineJobID),
			RowLimit:       normalizePreviewRowLimit(req.RowLimit),
			TimeoutMinutes: defaultPreviewTimeoutMinutes,
			Status:         "collecting",
			StartedAt:      &now,
		}
		if err := s.repo.CreatePreviewSession(ctx, session); err != nil {
			existing, getErr := s.repo.GetPreviewSessionByJobInstanceID(ctx, instance.ID)
			if getErr != nil {
				return err
			}
			session = existing
		}
	}
	unlock := s.lockPreviewSession(session.ID)
	defer unlock()
	freshSession, err := s.repo.GetPreviewSessionByJobInstanceID(ctx, instance.ID)
	if err == nil && freshSession != nil {
		session = freshSession
	}
	if freshInstance, instErr := s.repo.GetJobInstanceByID(ctx, instance.ID); instErr == nil && freshInstance != nil {
		instance = freshInstance
	}
	if instance.ResultPreview == nil {
		instance.ResultPreview = JSONMap{}
	}
	schemaOrder := extractPreviewSchemaOrderFromJob(instance, "")
	if len(schemaOrder) == 0 && instance.TaskID > 0 {
		if task, taskErr := s.repo.GetTaskByID(ctx, instance.TaskID); taskErr == nil && task != nil {
			schemaOrder = extractPreviewSchemaOrderFromJob(instance, string(task.Content))
		}
	}
	rowLimit := normalizePreviewRowLimit(req.RowLimit)
	if session.RowLimit > 0 {
		rowLimit = normalizePreviewRowLimit(session.RowLimit)
	}
	if len(req.Events) > 0 {
		return s.collectPreviewEvents(ctx, req, instance, session, schemaOrder, rowLimit)
	}
	datasetName := strings.TrimSpace(req.Dataset)
	if datasetName == "" {
		datasetName = "preview_dataset"
	}

	columns := interfaceSliceToStrings(req.Columns)
	if len(columns) == 0 && len(req.Rows) > 0 {
		seen := map[string]struct{}{}
		for _, row := range req.Rows {
			for k := range row {
				trimmed := strings.TrimSpace(k)
				if trimmed == "" {
					continue
				}
				if _, ok := seen[trimmed]; !ok {
					seen[trimmed] = struct{}{}
					columns = append(columns, trimmed)
				}
			}
		}
	}
	columns = alignPreviewColumnsOrder(columns, schemaOrder, nil)
	acceptedRows := req.Rows
	if session.TotalRows >= rowLimit {
		acceptedRows = []map[string]interface{}{}
		session.Truncated = true
	} else if remaining := rowLimit - session.TotalRows; remaining < len(req.Rows) {
		acceptedRows = append([]map[string]interface{}{}, req.Rows[:remaining]...)
		session.Truncated = true
	}
	var table *PreviewTable
	if err := s.repo.Transaction(ctx, func(tx *Repository) error {
		var tableErr error
		table, tableErr = tx.GetPreviewTableByPath(ctx, session.ID, datasetName)
		if tableErr != nil && !errors.Is(tableErr, ErrTaskNotFound) {
			return tableErr
		}
		if table == nil {
			table = &PreviewTable{
				SessionID:   session.ID,
				TablePath:   datasetName,
				DisplayName: datasetName,
				Columns:     append(JSONStringSlice{}, columns...),
			}
			if err := tx.CreatePreviewTable(ctx, table); err != nil {
				return err
			}
			session.TableCount += 1
		} else {
			if len(columns) > 0 {
				mergedCols := alignPreviewColumnsOrder(mergePreviewColumnsUnion(table.Columns, columns), schemaOrder, nil)
				table.Columns = append(JSONStringSlice{}, mergedCols...)
				columns = mergedCols
			} else if len(table.Columns) > 0 && len(schemaOrder) > 0 {
				table.Columns = alignPreviewColumnsOrder(table.Columns, schemaOrder, nil)
			}
			if req.Replace {
				session.TotalRows -= table.RowCount
				if session.TotalRows < 0 {
					session.TotalRows = 0
				}
				session.TotalSchemaChanges -= table.SchemaChangeCount
				if session.TotalSchemaChanges < 0 {
					session.TotalSchemaChanges = 0
				}
				session.SchemaMismatchCount -= table.SchemaMismatchCount
				if session.SchemaMismatchCount < 0 {
					session.SchemaMismatchCount = 0
				}
				table.RowCount = 0
				table.SchemaChangeCount = 0
				table.SchemaMismatchCount = 0
				if err := tx.DeletePreviewRowsByTableID(ctx, table.ID); err != nil {
					return err
				}
				if err := tx.DeletePreviewSchemaEventsByTableID(ctx, table.ID); err != nil {
					return err
				}
			}
		}
		if len(acceptedRows) > 0 {
			batch := make([]*PreviewRow, 0, len(acceptedRows))
			for index, row := range acceptedRows {
				batch = append(batch, &PreviewRow{
					SessionID: session.ID,
					TableID:   table.ID,
					RowIndex:  table.RowCount + index,
					RowData:   cloneJSONMap(row),
				})
			}
			if err := tx.CreatePreviewRows(ctx, batch); err != nil {
				return err
			}
			table.RowCount += len(acceptedRows)
			session.TotalRows += len(acceptedRows)
		}
		if err := tx.UpdatePreviewTable(ctx, table); err != nil {
			return err
		}
		if session.TotalRows >= rowLimit {
			session.Truncated = true
		}
		session.RowLimit = rowLimit
		if session.Truncated {
			session.Status = "truncated"
			finishedAt := time.Now()
			session.FinishedAt = &finishedAt
		} else {
			session.Status = "collecting"
		}
		if err := tx.UpdatePreviewSession(ctx, session); err != nil {
			return err
		}
		datasets := toDatasetSlice(instance.ResultPreview["datasets"])
		dataset := JSONMap{
			"name":                  datasetName,
			"catalog":               cloneAnyMap(req.Catalog),
			"columns":               columns,
			"rows":                  acceptedRows,
			"page":                  normalizePositive(req.Page, 1),
			"page_size":             normalizePositive(req.PageSize, len(acceptedRows)),
			"total":                 normalizePositive(req.Total, len(acceptedRows)),
			"schema_change_count":   table.SchemaChangeCount,
			"schema_mismatch_count": table.SchemaMismatchCount,
			"updated_at":            time.Now().Format(time.RFC3339),
		}
		replaced := false
		for idx, item := range datasets {
			if strings.EqualFold(strings.TrimSpace(stringValue(item, "name")), datasetName) {
				if !req.Replace {
					existingRows := mapRowsValue(item["rows"])
					dataset["rows"] = append(existingRows, acceptedRows...)
					dataset["rows"] = trimPreviewRows(dataset["rows"], rowLimit)
					dataset["page"] = 1
					dataset["page_size"] = len(mapRowsValue(dataset["rows"]))
					dataset["total"] = len(mapRowsValue(dataset["rows"]))
				}
				datasets[idx] = dataset
				replaced = true
				break
			}
		}
		if !replaced {
			dataset["rows"] = trimPreviewRows(dataset["rows"], rowLimit)
			dataset["page_size"] = len(mapRowsValue(dataset["rows"]))
			dataset["total"] = len(mapRowsValue(dataset["rows"]))
			datasets = append(datasets, dataset)
		}
		instance.ResultPreview["datasets"] = datasets
		instance.ResultPreview["columns"] = columns
		aggregatedRows := make([]map[string]interface{}, 0)
		for _, item := range datasets {
			aggregatedRows = append(aggregatedRows, mapRowsValue(item["rows"])...)
		}
		instance.ResultPreview["rows"] = aggregatedRows
		instance.ResultPreview["preview_row_limit"] = rowLimit
		instance.ResultPreview["preview_total_rows"] = session.TotalRows
		instance.ResultPreview["preview_table_count"] = session.TableCount
		instance.ResultPreview["preview_total_schema_changes"] = session.TotalSchemaChanges
		instance.ResultPreview["preview_schema_mismatch_count"] = session.SchemaMismatchCount
		instance.ResultPreview["preview_truncated"] = session.Truncated
		return tx.UpdateJobInstance(ctx, instance)
	}); err != nil {
		return err
	}
	if session.Truncated && (instance.Status == JobStatusPending || instance.Status == JobStatusRunning) {
		_, _ = s.CancelJob(ctx, instance.ID, false)
	}
	return nil
}

func (s *Service) collectPreviewEvents(
	ctx context.Context,
	req *PreviewCollectRequest,
	instance *JobInstance,
	session *PreviewSession,
	schemaOrder []string,
	rowLimit int,
) error {
	if err := s.repo.Transaction(ctx, func(tx *Repository) error {
		tablesByKey := make(map[string]*PreviewTable)
		tableOrder := make([]string, 0, 4)
		pendingRows := make([]*PreviewRow, 0, len(req.Events))
		pendingSchemaEvents := make([]*PreviewSchemaEvent, 0, 4)
		rowsByTableKey := make(map[string][]map[string]interface{})

		ensureTable := func(rawTableID string) (*PreviewTable, string, error) {
			tablePath := strings.TrimSpace(rawTableID)
			if tablePath == "" {
				tablePath = strings.TrimSpace(req.Dataset)
			}
			if tablePath == "" {
				tablePath = "preview_dataset"
			}
			key := strings.ToLower(tablePath)
			if existing, ok := tablesByKey[key]; ok {
				return existing, key, nil
			}
			table, err := tx.GetPreviewTableByPath(ctx, session.ID, tablePath)
			if err != nil && !errors.Is(err, ErrTaskNotFound) {
				return nil, "", err
			}
			if table == nil {
				table = &PreviewTable{
					SessionID:   session.ID,
					TablePath:   tablePath,
					DisplayName: tablePath,
					Columns:     JSONStringSlice{},
				}
				if createErr := tx.CreatePreviewTable(ctx, table); createErr != nil {
					return nil, "", createErr
				}
				session.TableCount += 1
			}
			tablesByKey[key] = table
			tableOrder = append(tableOrder, key)
			return table, key, nil
		}

		var lastColumns []string
		for _, event := range req.Events {
			table, key, err := ensureTable(event.TableID)
			if err != nil {
				return err
			}
			kind := strings.ToLower(strings.TrimSpace(event.Type))
			if kind == "" && strings.TrimSpace(event.EventType) != "" {
				kind = "schema_change"
			}
			if kind == "" {
				kind = "row"
			}

			switch kind {
			case "schema_change":
				mergedCols := mergePreviewColumnsUnion(event.BeforeColumns, event.AfterColumns)
				mergedCols = mergePreviewColumnsUnion(table.Columns, mergedCols)
				mergedCols = alignPreviewColumnsOrder(mergedCols, schemaOrder, nil)
				table.Columns = append(JSONStringSlice{}, mergedCols...)
				lastColumns = mergedCols

				beforeCols := make(JSONStringSlice, len(event.BeforeColumns))
				copy(beforeCols, event.BeforeColumns)
				afterCols := make(JSONStringSlice, len(event.AfterColumns))
				copy(afterCols, event.AfterColumns)
				eventType := strings.TrimSpace(event.EventType)
				if eventType == "" {
					eventType = "SCHEMA_CHANGE"
				}
				pendingSchemaEvents = append(pendingSchemaEvents, &PreviewSchemaEvent{
					SessionID:     session.ID,
					TableID:       table.ID,
					EventIndex:    table.SchemaChangeCount,
					AfterRowIndex: table.RowCount,
					SchemaVersion: maxIntValue(event.SchemaVersion, 1),
					EventType:     eventType,
					IsRestore:     event.IsRestore,
					Statement:     event.Statement,
					Detail:        cloneJSONMap(event.Detail),
					BeforeColumns: beforeCols,
					AfterColumns:  afterCols,
					OccurredAt:    parsePreviewEventTimestamp(event.OccurredAt),
				})
				table.SchemaChangeCount += 1
				session.TotalSchemaChanges += 1
			default:
				if session.TotalRows >= rowLimit {
					session.Truncated = true
					continue
				}
				rowData := cloneAnyMap(event.Data)
				if rowKind := strings.TrimSpace(event.RowKind); rowKind != "" {
					rowData["RowKind"] = rowKind
				}
				incomingCols := make([]string, 0, len(event.Columns)+len(rowData)+1)
				seenCol := map[string]struct{}{}
				if _, hasRowKind := rowData["RowKind"]; hasRowKind {
					incomingCols = append(incomingCols, "RowKind")
					seenCol["RowKind"] = struct{}{}
				}
				for _, col := range event.Columns {
					trimmed := strings.TrimSpace(col)
					if trimmed == "" {
						continue
					}
					if _, ok := seenCol[trimmed]; !ok {
						seenCol[trimmed] = struct{}{}
						incomingCols = append(incomingCols, trimmed)
					}
				}
				for k := range rowData {
					trimmed := strings.TrimSpace(k)
					if trimmed == "" {
						continue
					}
					if _, ok := seenCol[trimmed]; !ok {
						seenCol[trimmed] = struct{}{}
						incomingCols = append(incomingCols, trimmed)
					}
				}
				mergedCols := alignPreviewColumnsOrder(mergePreviewColumnsUnion(table.Columns, incomingCols), schemaOrder, nil)
				table.Columns = append(JSONStringSlice{}, mergedCols...)
				lastColumns = mergedCols

				pendingRows = append(pendingRows, &PreviewRow{
					SessionID: session.ID,
					TableID:   table.ID,
					RowIndex:  table.RowCount,
					RowData:   cloneJSONMap(rowData),
				})
				table.RowCount += 1
				session.TotalRows += 1
				if event.SchemaMismatch {
					table.SchemaMismatchCount += 1
					session.SchemaMismatchCount += 1
				}
				rowsByTableKey[key] = append(rowsByTableKey[key], rowData)
			}
		}

		if len(pendingRows) > 0 {
			if err := tx.CreatePreviewRows(ctx, pendingRows); err != nil {
				return err
			}
		}
		if len(pendingSchemaEvents) > 0 {
			if err := tx.CreatePreviewSchemaEvents(ctx, pendingSchemaEvents); err != nil {
				return err
			}
		}
		for _, key := range tableOrder {
			if err := tx.UpdatePreviewTable(ctx, tablesByKey[key]); err != nil {
				return err
			}
		}
		if session.TotalRows >= rowLimit {
			session.Truncated = true
		}
		session.RowLimit = rowLimit
		if session.Truncated {
			session.Status = "truncated"
			finishedAt := time.Now()
			session.FinishedAt = &finishedAt
		} else {
			session.Status = "collecting"
		}
		if err := tx.UpdatePreviewSession(ctx, session); err != nil {
			return err
		}

		datasets := toDatasetSlice(instance.ResultPreview["datasets"])
		for _, key := range tableOrder {
			table := tablesByKey[key]
			acceptedTableRows := rowsByTableKey[key]
			if acceptedTableRows == nil {
				acceptedTableRows = []map[string]interface{}{}
			}
			replaced := false
			for idx, item := range datasets {
				if strings.EqualFold(strings.TrimSpace(stringValue(item, "name")), table.TablePath) {
					existingRows := mapRowsValue(item["rows"])
					combinedRows := trimPreviewRows(append(existingRows, acceptedTableRows...), rowLimit)
					datasets[idx] = JSONMap{
						"name":                  table.TablePath,
						"catalog":               cloneAnyMap(req.Catalog),
						"columns":               append([]string{}, table.Columns...),
						"rows":                  combinedRows,
						"page":                  1,
						"page_size":             len(combinedRows),
						"total":                 len(combinedRows),
						"schema_change_count":   table.SchemaChangeCount,
						"schema_mismatch_count": table.SchemaMismatchCount,
						"updated_at":            time.Now().Format(time.RFC3339),
					}
					replaced = true
					break
				}
			}
			if !replaced {
				combinedRows := trimPreviewRows(acceptedTableRows, rowLimit)
				datasets = append(datasets, JSONMap{
					"name":                  table.TablePath,
					"catalog":               cloneAnyMap(req.Catalog),
					"columns":               append([]string{}, table.Columns...),
					"rows":                  combinedRows,
					"page":                  1,
					"page_size":             len(combinedRows),
					"total":                 len(combinedRows),
					"schema_change_count":   table.SchemaChangeCount,
					"schema_mismatch_count": table.SchemaMismatchCount,
					"updated_at":            time.Now().Format(time.RFC3339),
				})
			}
		}
		instance.ResultPreview["datasets"] = datasets
		if len(lastColumns) > 0 {
			instance.ResultPreview["columns"] = lastColumns
		}
		aggregatedRows := make([]map[string]interface{}, 0)
		for _, item := range datasets {
			aggregatedRows = append(aggregatedRows, mapRowsValue(item["rows"])...)
		}
		instance.ResultPreview["rows"] = aggregatedRows
		instance.ResultPreview["preview_row_limit"] = rowLimit
		instance.ResultPreview["preview_total_rows"] = session.TotalRows
		instance.ResultPreview["preview_table_count"] = session.TableCount
		instance.ResultPreview["preview_total_schema_changes"] = session.TotalSchemaChanges
		instance.ResultPreview["preview_schema_mismatch_count"] = session.SchemaMismatchCount
		instance.ResultPreview["preview_truncated"] = session.Truncated
		return tx.UpdateJobInstance(ctx, instance)
	}); err != nil {
		return err
	}
	if session.Truncated && (instance.Status == JobStatusPending || instance.Status == JobStatusRunning) {
		_, _ = s.CancelJob(ctx, instance.ID, false)
	}
	return nil
}

func mergePreviewColumnsUnion(existing []string, incoming []string) []string {
	merged := make([]string, 0, len(existing)+len(incoming))
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	for _, list := range [][]string{existing, incoming} {
		for _, col := range list {
			trimmed := strings.TrimSpace(col)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			merged = append(merged, trimmed)
		}
	}
	return merged
}

func parsePreviewEventTimestamp(raw string) time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
			return parsed.UTC()
		}
		if parsed, err := time.Parse(time.RFC3339, trimmed); err == nil {
			return parsed.UTC()
		}
	}
	return time.Now().UTC()
}

func maxIntValue(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

func trimPreviewRows(value interface{}, rowLimit int) []map[string]interface{} {
	rows := mapRowsValue(value)
	limit := normalizePreviewRowLimit(rowLimit)
	if limit <= 0 || len(rows) <= limit {
		return rows
	}
	return rows[:limit]
}

func normalizePreviewRowLimit(value int) int {
	if value <= 0 {
		return defaultPreviewRowLimit
	}
	if value > maxPreviewRowLimit {
		return maxPreviewRowLimit
	}
	return value
}

func normalizePreviewTimeoutMinutes(value int) int {
	if value <= 0 {
		return defaultPreviewTimeoutMinutes
	}
	if value > 24*60 {
		return 24 * 60
	}
	return value
}

func toDatasetSlice(value interface{}) []JSONMap {
	raw, ok := value.([]interface{})
	if !ok {
		if typed, ok := value.([]JSONMap); ok {
			return typed
		}
		return []JSONMap{}
	}
	result := make([]JSONMap, 0, len(raw))
	for _, item := range raw {
		if mapped, ok := item.(map[string]interface{}); ok {
			result = append(result, JSONMap(mapped))
		}
	}
	return result
}

func cloneAnyMap(src map[string]interface{}) map[string]interface{} {
	if src == nil {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func interfaceSliceToStrings(items []interface{}) []string {
	result := make([]string, 0, len(items))
	for _, item := range items {
		switch value := item.(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				result = append(result, strings.TrimSpace(value))
			}
		case map[string]interface{}:
			if name := strings.TrimSpace(stringValue(JSONMap(value), "name", "field", "column")); name != "" {
				result = append(result, name)
			}
		}
	}
	return result
}

func mapRowsValue(value interface{}) []map[string]interface{} {
	raw, ok := value.([]interface{})
	if !ok {
		if typed, ok := value.([]map[string]interface{}); ok {
			return typed
		}
		return []map[string]interface{}{}
	}
	result := make([]map[string]interface{}, 0, len(raw))
	for _, item := range raw {
		if mapped, ok := item.(map[string]interface{}); ok {
			result = append(result, mapped)
		}
	}
	return result
}

func intValueOrZero(src JSONMap, keys ...string) int {
	value, ok := intValue(src, keys...)
	if !ok {
		return 0
	}
	return value
}

func uintValue(src JSONMap, keys ...string) uint {
	value, ok := intValue(src, keys...)
	if !ok || value <= 0 {
		return 0
	}
	return uint(value)
}

func normalizePositive(value int, fallback int) int {
	if value > 0 {
		return value
	}
	if fallback > 0 {
		return fallback
	}
	return 1
}

func mergePreviewDeriveMetadata(existing JSONMap, previewResult *ConfigToolPreviewResponse) JSONMap {
	if existing == nil {
		existing = JSONMap{}
	}
	if previewResult == nil {
		return existing
	}
	if strings.TrimSpace(previewResult.Content) != "" {
		existing["preview_content"] = previewResult.Content
	}
	if previewResult.ContentFormat != "" {
		existing["content_format"] = previewResult.ContentFormat
	}
	if len(previewResult.Warnings) > 0 {
		existing["warnings"] = previewResult.Warnings
	}
	if len(previewResult.Graph.Nodes) > 0 {
		existing["graph"] = map[string]interface{}{"nodes": previewResult.Graph.Nodes, "edges": previewResult.Graph.Edges}
	}
	if strings.TrimSpace(previewResult.PreviewSinkMode) != "" {
		existing["preview_sink_mode"] = strings.TrimSpace(previewResult.PreviewSinkMode)
	}
	return existing
}
