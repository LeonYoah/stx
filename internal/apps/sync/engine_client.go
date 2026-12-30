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
	"fmt"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	hostapp "github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/config"
)

const engineEndpointHeartbeatTimeout = 30 * time.Second

type EngineClient interface {
	Submit(ctx context.Context, req *EngineSubmitRequest) (*EngineSubmitResponse, error)
	GetJobInfo(ctx context.Context, endpoint *EngineEndpoint, jobID string) (*EngineJobInfo, error)
	ListRunningJobs(ctx context.Context, endpoint *EngineEndpoint) ([]*EngineJobListItem, error)
	ListFinishedJobs(ctx context.Context, endpoint *EngineEndpoint, state string) ([]*EngineJobListItem, error)
	GetJobCheckpointOverview(ctx context.Context, endpoint *EngineEndpoint, jobID string) (*EngineCheckpointOverview, error)
	GetJobCheckpointHistory(ctx context.Context, endpoint *EngineEndpoint, jobID string, pipelineID *int, limit int, status string) ([]*EngineCheckpointRecord, error)
	StopJob(ctx context.Context, endpoint *EngineEndpoint, jobID string, stopWithSavepoint bool) error
	GetJobLogs(ctx context.Context, endpoint *EngineEndpoint, jobID string) (string, error)
}

type EngineEndpoint struct {
	BaseURL     string
	ContextPath string
	LegacyURL   string
	APIMode     string

	Transport http.RoundTripper
}

type EngineSubmitRequest struct {
	Endpoint           *EngineEndpoint
	Format             string
	JobID              string
	JobName            string
	StartWithSavepoint bool
	RestoreMode        string
	RestoreSourceJobID string
	Body               []byte
}

type EngineSubmitResponse struct {
	JobID           string `json:"jobId"`
	JobName         string `json:"jobName"`
	APIMode         string `json:"apiMode,omitempty"`
	EndpointBaseURL string `json:"endpointBaseUrl,omitempty"`
	EngineURL       string `json:"engineUrl,omitempty"`
	EngineMethod    string `json:"engineMethod,omitempty"`
}

type EngineJobListItem struct {
	JobID        string      `json:"jobId"`
	JobName      string      `json:"jobName"`
	JobStatus    string      `json:"jobStatus"`
	CreateTime   string      `json:"createTime"`
	FinishedTime string      `json:"finishTime"`
	ErrorMsg     interface{} `json:"errorMsg"`

	JobDag  map[string]interface{} `json:"jobDag"`
	Metrics map[string]interface{} `json:"metrics"`
}

type EngineJobInfo struct {
	JobID        string                 `json:"jobId"`
	JobName      string                 `json:"jobName"`
	JobStatus    string                 `json:"jobStatus"`
	CreateTime   string                 `json:"createTime"`
	FinishedTime string                 `json:"finishTime"`
	ErrorMsg     interface{}            `json:"errorMsg"`
	JobDag       map[string]interface{} `json:"jobDag"`
	Metrics      map[string]interface{} `json:"metrics"`
}

type EngineCheckpointOverview struct {
	JobID     string                      `json:"jobId"`
	UpdatedAt int64                       `json:"updatedAt"`
	Pipelines []*EngineCheckpointPipeline `json:"pipelines"`
}

type EngineCheckpointPipeline struct {
	PipelineID      int                           `json:"pipelineId"`
	Counts          map[string]int64              `json:"counts"`
	LatestCompleted *EngineCheckpoint             `json:"latestCompleted,omitempty"`
	LatestFailed    *EngineCheckpoint             `json:"latestFailed,omitempty"`
	LatestSavepoint *EngineCheckpoint             `json:"latestSavepoint,omitempty"`
	InProgress      []*EngineCheckpointInProgress `json:"inProgress,omitempty"`
	History         []*EngineCheckpointRecord     `json:"history,omitempty"`
}

type EngineCheckpoint struct {
	emptyObject        bool
	CheckpointID       int64  `json:"checkpointId"`
	CheckpointType     string `json:"checkpointType"`
	Status             string `json:"status"`
	TriggerTimestamp   int64  `json:"triggerTimestamp"`
	CompletedTimestamp int64  `json:"completedTimestamp,omitempty"`
	DurationMillis     int64  `json:"durationMillis,omitempty"`
	StateSize          int64  `json:"stateSize,omitempty"`
	FailureReason      string `json:"failureReason,omitempty"`
}

func (cp *EngineCheckpoint) UnmarshalJSON(data []byte) error {
	type checkpoint EngineCheckpoint
	var value checkpoint
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*cp = EngineCheckpoint(value)
	cp.emptyObject = len(data) >= 2 && data[0] == '{' && len(bytes.TrimSpace(data[1:len(data)-1])) == 0
	return nil
}

type EngineCheckpointInProgress struct {
	CheckpointID     int64  `json:"checkpointId"`
	CheckpointType   string `json:"checkpointType"`
	TriggerTimestamp int64  `json:"triggerTimestamp"`
	Acknowledged     int64  `json:"acknowledged"`
	Total            int64  `json:"total"`
}

type EngineCheckpointRecord struct {
	PipelineID int               `json:"pipelineId"`
	Checkpoint *EngineCheckpoint `json:"checkpoint"`
}

type ClusterRuntimeResolver interface {
	ResolveEngineEndpoint(ctx context.Context, clusterID uint, taskDefinition JSONMap) (*EngineEndpoint, error)
}

type SeaTunnelEngineClient struct {
	httpClient *http.Client
}

const defaultEngineRequestTimeout = 15 * time.Second

const defaultEngineDialTimeoutCap = 5 * time.Second

func engineDialTimeout(requestTimeout time.Duration) time.Duration {
	if requestTimeout <= 0 {
		return defaultEngineDialTimeoutCap
	}
	half := requestTimeout / 2
	if half <= 0 {
		return requestTimeout
	}
	if half < defaultEngineDialTimeoutCap {
		return half
	}
	return defaultEngineDialTimeoutCap
}

func newSeaTunnelEngineClientWithTimeout(timeout time.Duration) *SeaTunnelEngineClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{
		Timeout:   engineDialTimeout(timeout),
		KeepAlive: 30 * time.Second,
	}).DialContext
	return &SeaTunnelEngineClient{
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
	}
}

func NewSeaTunnelEngineClient() *SeaTunnelEngineClient {
	return newSeaTunnelEngineClientWithTimeout(engineRequestTimeout())
}

func engineRequestTimeout() time.Duration {
	if config.Config == nil || config.Config.Sync.EngineRequestTimeoutSeconds <= 0 {
		return defaultEngineRequestTimeout
	}
	return time.Duration(config.Config.Sync.EngineRequestTimeoutSeconds) * time.Second
}

func (c *SeaTunnelEngineClient) clientForEndpoint(endpoint *EngineEndpoint) *http.Client {
	if endpoint == nil || endpoint.Transport == nil {
		return c.httpClient
	}
	return &http.Client{Transport: endpoint.Transport, Timeout: c.httpClient.Timeout}
}

func (c *SeaTunnelEngineClient) Submit(ctx context.Context, req *EngineSubmitRequest) (*EngineSubmitResponse, error) {
	if req == nil || req.Endpoint == nil {
		return nil, fmt.Errorf("sync: engine endpoint is required")
	}
	if strings.EqualFold(strings.TrimSpace(req.Endpoint.APIMode), "v1") {
		return c.submitV1(ctx, req)
	}
	params := map[string]string{
		"format":  normalizeSubmitFormat(req.Format),
		"jobName": strings.TrimSpace(req.JobName),
	}
	if jobID := strings.TrimSpace(req.JobID); jobID != "" {
		params["jobId"] = jobID
	}
	applyEngineRestoreParams(params, req)
	targetURL, err := buildEngineURL(req.Endpoint, "/submit-job", params)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err := c.clientForEndpoint(req.Endpoint).Do(httpReq)
	if err != nil {

		if engineTransportErrorIsAmbiguous(err) {
			return nil, newEngineCallUnknownError(err, "v2", req.Endpoint.BaseURL, targetURL)
		}
		if req.Endpoint != nil && strings.TrimSpace(req.Endpoint.LegacyURL) != "" {
			if normalizeSubmitFormat(req.Format) != "json" {
				return nil, fmt.Errorf("sync: engine REST v2 is unavailable and legacy REST v1 fallback only supports json payloads")
			}
			return c.submitV1(ctx, req)
		}
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, newEngineCallUnknownError(err, "v2", req.Endpoint.BaseURL, targetURL)
	}
	if resp.StatusCode == http.StatusGatewayTimeout {
		return nil, newEngineCallUnknownError(
			fmt.Errorf("sync: submit job failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body))),
			"v2", req.Endpoint.BaseURL, targetURL,
		)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fallbackResp, fallbackErr := c.trySubmitLegacy(ctx, req, resp.StatusCode, body)
		if fallbackErr == nil && fallbackResp != nil {
			return fallbackResp, nil
		}
		if fallbackErr != nil {
			return nil, fallbackErr
		}
		return nil, fmt.Errorf("sync: submit job failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	result := decodeAcceptedSubmitResponse(body)
	if strings.TrimSpace(result.JobID) == "" {
		result.JobID = strings.TrimSpace(req.JobID)
	}
	if strings.TrimSpace(result.JobID) == "" {
		return nil, fmt.Errorf("sync: submit job succeeded but returned empty jobId")
	}
	if strings.TrimSpace(result.JobName) == "" {
		result.JobName = strings.TrimSpace(req.JobName)
	}
	result.APIMode = "v2"
	result.EndpointBaseURL = strings.TrimSpace(req.Endpoint.BaseURL)
	result.EngineURL = targetURL
	result.EngineMethod = http.MethodPost
	return result, nil
}

func decodeAcceptedSubmitResponse(body []byte) *EngineSubmitResponse {
	var result EngineSubmitResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return &EngineSubmitResponse{}
	}
	return &result
}

func (c *SeaTunnelEngineClient) ListRunningJobs(ctx context.Context, endpoint *EngineEndpoint) ([]*EngineJobListItem, error) {
	return c.listEngineJobs(ctx, endpoint, []string{
		"/running-jobs",
		"/hazelcast/rest/maps/running-jobs",
	})
}

func (c *SeaTunnelEngineClient) ListFinishedJobs(ctx context.Context, endpoint *EngineEndpoint, state string) ([]*EngineJobListItem, error) {
	trimmedState := strings.TrimSpace(state)
	if trimmedState == "" {
		return c.listEngineJobs(ctx, endpoint, []string{
			"/finished-jobs",
			"/hazelcast/rest/maps/finished-jobs",
		})
	}
	escaped := neturl.PathEscape(trimmedState)
	return c.listEngineJobs(ctx, endpoint, []string{
		"/finished-jobs/" + escaped,
		"/hazelcast/rest/maps/finished-jobs/" + escaped,
	})
}

func (c *SeaTunnelEngineClient) listEngineJobs(ctx context.Context, endpoint *EngineEndpoint, paths []string) ([]*EngineJobListItem, error) {
	var lastErr error
	for _, path := range paths {
		items, err := c.getEngineJobListOnce(ctx, endpoint, path)
		if err == nil {
			return items, nil
		}
		if engineTransportErrorIsAmbiguous(err) {
			return nil, err
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, fmt.Errorf("sync: list engine jobs failed")
	}
	return nil, lastErr
}

func (c *SeaTunnelEngineClient) getEngineJobListOnce(ctx context.Context, endpoint *EngineEndpoint, path string) ([]*EngineJobListItem, error) {
	var targetURL string
	var err error
	if strings.HasPrefix(path, "/hazelcast/") {
		targetURL, err = buildLegacyEngineURL(endpoint, path, nil)
	} else if endpoint != nil && strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1") {
		targetURL, err = buildLegacyEngineURL(endpoint, "/hazelcast/rest/maps"+path, nil)
	} else {
		targetURL, err = buildEngineURL(endpoint, path, nil)
	}
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sync: list engine jobs failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var items []*EngineJobListItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *SeaTunnelEngineClient) GetJobInfo(ctx context.Context, endpoint *EngineEndpoint, jobID string) (*EngineJobInfo, error) {
	if endpoint != nil && strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1") {
		return c.getJobInfoV1(ctx, endpoint, jobID)
	}
	targetURL, err := buildEngineURL(endpoint, "/job-info/"+neturl.PathEscape(strings.TrimSpace(jobID)), nil)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sync: get job info failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var result EngineJobInfo
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

type engineHTTPStatusError struct {
	operation  string
	statusCode int
	body       string
}

func (e *engineHTTPStatusError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("sync: %s failed: status=%d body=%s", e.operation, e.statusCode, e.body)
}

func (c *SeaTunnelEngineClient) GetJobCheckpointOverview(ctx context.Context, endpoint *EngineEndpoint, jobID string) (*EngineCheckpointOverview, error) {
	if endpoint != nil && strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1") {
		return nil, fmt.Errorf("sync: checkpoint overview is not supported by legacy engine api")
	}
	if c == nil || c.httpClient == nil {
		return nil, fmt.Errorf("sync: engine client is not configured")
	}
	targetURL, err := buildEngineURL(endpoint, "/jobs/checkpoints/"+neturl.PathEscape(strings.TrimSpace(jobID)), nil)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &engineHTTPStatusError{
			operation:  "get checkpoint overview",
			statusCode: resp.StatusCode,
			body:       strings.TrimSpace(string(body)),
		}
	}
	var result EngineCheckpointOverview
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	if result.Pipelines == nil {
		result.Pipelines = []*EngineCheckpointPipeline{}
	}
	return &result, nil
}

func (c *SeaTunnelEngineClient) GetJobCheckpointHistory(ctx context.Context, endpoint *EngineEndpoint, jobID string, pipelineID *int, limit int, status string) ([]*EngineCheckpointRecord, error) {
	if endpoint != nil && strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1") {
		return nil, fmt.Errorf("sync: checkpoint history is not supported by legacy engine api")
	}
	if c == nil || c.httpClient == nil {
		return nil, fmt.Errorf("sync: engine client is not configured")
	}
	params := map[string]string{}
	if pipelineID != nil && *pipelineID > 0 {
		params["pipelineId"] = strconv.Itoa(*pipelineID)
	}
	if limit > 0 {
		params["limit"] = strconv.Itoa(limit)
	}
	if trimmed := strings.ToUpper(strings.TrimSpace(status)); trimmed != "" {
		params["status"] = trimmed
	}
	targetURL, err := buildEngineURL(endpoint, "/jobs/checkpoints/history/"+neturl.PathEscape(strings.TrimSpace(jobID)), params)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &engineHTTPStatusError{
			operation:  "get checkpoint history",
			statusCode: resp.StatusCode,
			body:       strings.TrimSpace(string(body)),
		}
	}
	records := make([]*EngineCheckpointRecord, 0)
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, err
	}
	return records, nil
}

func (c *SeaTunnelEngineClient) StopJob(ctx context.Context, endpoint *EngineEndpoint, jobID string, stopWithSavepoint bool) error {
	if endpoint != nil && strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1") {
		return c.stopJobV1(ctx, endpoint, jobID, stopWithSavepoint)
	}
	targetURL, err := buildEngineURL(endpoint, "/stop-job", nil)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]interface{}{
		"jobId":               strings.TrimSpace(jobID),
		"isStopWithSavePoint": stopWithSavepoint,
	})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		if engineTransportErrorIsAmbiguous(err) {
			return newEngineCallUnknownError(err, "v2", endpointBaseURL(endpoint), targetURL)
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		stopErr := fmt.Errorf("sync: stop job failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
		if resp.StatusCode == http.StatusGatewayTimeout {
			return newEngineCallUnknownError(stopErr, "v2", endpointBaseURL(endpoint), targetURL)
		}
		return stopErr
	}
	return nil
}

func endpointLegacyURL(endpoint *EngineEndpoint) string {
	if endpoint == nil {
		return ""
	}
	return endpoint.LegacyURL
}

func (c *SeaTunnelEngineClient) GetJobLogs(ctx context.Context, endpoint *EngineEndpoint, jobID string) (string, error) {
	if endpoint != nil && strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1") {
		return c.getJobLogsV1(ctx, endpoint, jobID)
	}
	targetURL, err := buildEngineURL(endpoint, "/logs/"+neturl.PathEscape(strings.TrimSpace(jobID)), nil)
	if err != nil {
		return "", err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("sync: get job logs failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return c.resolveJobLogPayload(ctx, endpoint, body)
}

type DefaultClusterRuntimeResolver struct {
	clusterRepo *clusterapp.Repository
	hostRepo    *hostapp.Repository
	k8sManager  *k8s.ClientManager
}

func NewDefaultClusterRuntimeResolver(clusterRepo *clusterapp.Repository, hostRepo *hostapp.Repository) *DefaultClusterRuntimeResolver {
	return &DefaultClusterRuntimeResolver{clusterRepo: clusterRepo, hostRepo: hostRepo}
}

func (r *DefaultClusterRuntimeResolver) SetK8sClientManager(mgr *k8s.ClientManager) {
	r.k8sManager = mgr
}

func (r *DefaultClusterRuntimeResolver) resolveK8sEndpoints(ctx context.Context, clusterObj *clusterapp.Cluster) ([]*EngineEndpoint, error) {
	if r.k8sManager == nil {
		return nil, fmt.Errorf("sync: k8s client manager not configured")
	}
	if !clusterObj.Capabilities().IsSession {
		return nil, fmt.Errorf("sync: cluster %d is not a kubernetes session cluster", clusterObj.ID)
	}
	cfg := clusterObj.K8sSessionConfig()
	if cfg == nil {
		return nil, fmt.Errorf("sync: cluster %d has invalid kubernetes session config", clusterObj.ID)
	}
	transport := k8s.NewTransport(r.k8sManager, cfg.HostID, cfg.Namespace, cfg.AccessMode, cfg.ExternalBaseURL)
	rt, err := transport.RoundTripper(ctx)
	if err != nil {
		return nil, err
	}
	if transport.AccessMode() == k8s.AccessModeInCluster {
		if podEndpoints := r.resolveInClusterMasterPodEndpoints(ctx, transport, rt, cfg, clusterObj.EffectiveClusterCode()); len(podEndpoints) > 1 {
			return podEndpoints, nil
		}
	}
	baseURL, err := k8s.ResolveMasterBaseURL(ctx, r.k8sManager, cfg, clusterObj.EffectiveClusterCode())
	if err != nil {
		return nil, err
	}
	return []*EngineEndpoint{{BaseURL: baseURL, Transport: rt}}, nil
}

func (r *DefaultClusterRuntimeResolver) resolveInClusterMasterPodEndpoints(ctx context.Context, transport *k8s.Transport, rt http.RoundTripper, cfg *k8s.SessionConfig, clusterCode string) []*EngineEndpoint {
	pods, err := k8s.NewSessionManager(r.k8sManager).SessionPods(ctx, cfg, clusterCode)
	if err != nil || len(pods) == 0 {
		return nil
	}
	masterPods := make([]*k8s.PodInfo, 0, len(pods))
	for _, pod := range pods {
		if !isMasterCapableK8sPod(cfg, pod) || strings.TrimSpace(pod.PodIP) == "" {
			continue
		}
		masterPods = append(masterPods, pod)
	}
	if len(masterPods) <= 1 {
		return nil
	}
	sort.SliceStable(masterPods, func(i, j int) bool {
		if masterPods[i].Ready != masterPods[j].Ready {
			return masterPods[i].Ready
		}
		return masterPods[i].Name < masterPods[j].Name
	})
	port := cfg.MasterHTTPPort
	if port <= 0 {
		port = 8080
	}
	endpoints := make([]*EngineEndpoint, 0, len(masterPods))
	for _, pod := range masterPods {
		podURL, urlErr := transport.PodBaseURL(ctx, pod.Name, pod.PodIP, port)
		if urlErr != nil || strings.TrimSpace(podURL) == "" {
			continue
		}
		endpoints = append(endpoints, &EngineEndpoint{BaseURL: podURL, Transport: rt})
	}
	return endpoints
}

func isMasterCapableK8sPod(cfg *k8s.SessionConfig, pod *k8s.PodInfo) bool {
	if cfg == nil || pod == nil {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(pod.Role))
	if role == "" {
		switch {
		case cfg.HybridWorkloadName != "" && pod.WorkloadName == cfg.HybridWorkloadName:
			role = "hybrid"
		case cfg.MasterWorkloadName != "" && pod.WorkloadName == cfg.MasterWorkloadName:
			role = "master"
		case cfg.WorkerWorkloadName != "" && pod.WorkloadName == cfg.WorkerWorkloadName:
			role = "worker"
		case strings.Contains(strings.ToLower(pod.Name), "-hybrid"):
			role = "hybrid"
		case strings.Contains(strings.ToLower(pod.Name), "-master"):
			role = "master"
		case strings.Contains(strings.ToLower(pod.Name), "-worker"):
			role = "worker"
		}
	}
	if cfg.IsHybrid() {
		return role == "hybrid" || role == "master"
	}
	return role == "master"
}

type ClusterEngineEndpointLister interface {
	ListEngineEndpoints(ctx context.Context, clusterID uint, taskDefinition JSONMap) ([]*EngineEndpoint, error)
}

func (r *DefaultClusterRuntimeResolver) ResolveEngineEndpoint(ctx context.Context, clusterID uint, taskDefinition JSONMap) (*EngineEndpoint, error) {
	endpoints, err := r.ListEngineEndpoints(ctx, clusterID, taskDefinition)
	if err != nil {
		return nil, err
	}
	return endpoints[0], nil
}

func (r *DefaultClusterRuntimeResolver) ListEngineEndpoints(ctx context.Context, clusterID uint, taskDefinition JSONMap) ([]*EngineEndpoint, error) {
	if endpoint := endpointFromTaskDefinition(taskDefinition); endpoint != nil {
		return []*EngineEndpoint{endpoint}, nil
	}
	if r == nil || r.clusterRepo == nil {
		return nil, fmt.Errorf("sync: runtime resolver is not configured")
	}
	clusterObj, err := r.clusterRepo.GetByID(ctx, clusterID, true)
	if err != nil {
		return nil, err
	}
	if clusterObj.IsKubernetes() {
		return r.resolveK8sEndpoints(ctx, clusterObj)
	}
	if r.hostRepo == nil {
		return nil, fmt.Errorf("sync: runtime resolver is not configured")
	}
	endpoints := make([]*EngineEndpoint, 0, len(clusterObj.Nodes))
	for _, node := range clusterObj.Nodes {
		if node.APIPort <= 0 {
			continue
		}
		hostObj, err := r.hostRepo.GetByID(ctx, node.HostID)
		if err != nil {
			continue
		}
		if hostObj == nil || strings.TrimSpace(hostObj.AgentID) == "" || !hostObj.IsOnline(engineEndpointHeartbeatTimeout) {
			continue
		}
		hostIP := strings.TrimSpace(hostObj.IPAddress)
		if hostIP == "" {
			continue
		}
		endpoint := &EngineEndpoint{BaseURL: fmt.Sprintf("http://%s:%d", hostIP, node.APIPort)}
		if node.HazelcastPort > 0 {
			endpoint.LegacyURL = fmt.Sprintf("http://%s:%d", hostIP, node.HazelcastPort)
		}
		endpoints = append(endpoints, endpoint)
	}
	if len(endpoints) == 0 {
		return nil, fmt.Errorf("sync: no cluster node with api_port configured for cluster %d", clusterID)
	}
	return endpoints, nil
}

func endpointFromTaskDefinition(definition JSONMap) *EngineEndpoint {
	if definition == nil {
		return nil
	}
	baseURL := strings.TrimSpace(stringValue(definition, "engine_base_url", "rest_api_base_url"))
	if baseURL == "" {
		return nil
	}
	return &EngineEndpoint{
		BaseURL:     baseURL,
		ContextPath: strings.TrimSpace(stringValue(definition, "engine_context_path", "rest_api_context_path")),
		LegacyURL:   strings.TrimSpace(stringValue(definition, "engine_legacy_base_url", "legacy_rest_api_base_url")),
		APIMode:     strings.TrimSpace(stringValue(definition, "engine_api_mode", "api_mode")),
	}
}

func (c *SeaTunnelEngineClient) trySubmitLegacy(ctx context.Context, req *EngineSubmitRequest, statusCode int, responseBody []byte) (*EngineSubmitResponse, error) {
	if req == nil || req.Endpoint == nil || strings.TrimSpace(req.Endpoint.LegacyURL) == "" {
		return nil, nil
	}
	if !shouldFallbackToLegacy(statusCode, strings.TrimSpace(string(responseBody))) {
		return nil, nil
	}
	if normalizeSubmitFormat(req.Format) != "json" {
		return nil, fmt.Errorf("sync: engine REST v2 is unavailable and legacy REST v1 fallback only supports json payloads")
	}
	return c.submitV1(ctx, req)
}

func shouldFallbackToLegacy(statusCode int, responseBody string) bool {
	body := strings.ToLower(strings.TrimSpace(responseBody))
	if statusCode == http.StatusNotFound && (strings.Contains(body, "no context found") || strings.Contains(body, "404")) {
		return true
	}

	if statusCode == http.StatusBadGateway || statusCode == http.StatusServiceUnavailable {
		return true
	}
	return false
}

func applyEngineRestoreParams(params map[string]string, req *EngineSubmitRequest) {
	if params == nil || req == nil {
		return
	}
	if mode := strings.ToUpper(strings.TrimSpace(req.RestoreMode)); mode != "" {
		params["restoreMode"] = mode
		if src := strings.TrimSpace(req.RestoreSourceJobID); src != "" {
			params["restoreSourceJobId"] = src
		}
		return
	}
	if req.StartWithSavepoint {
		params["isStartWithSavePoint"] = "true"
	}
}

func (c *SeaTunnelEngineClient) submitV1(ctx context.Context, req *EngineSubmitRequest) (*EngineSubmitResponse, error) {
	params := map[string]string{
		"jobName": strings.TrimSpace(req.JobName),
	}
	if jobID := strings.TrimSpace(req.JobID); jobID != "" {
		params["jobId"] = jobID
	}
	applyEngineRestoreParams(params, req)
	targetURL, err := buildLegacyEngineURL(req.Endpoint, "/hazelcast/rest/maps/submit-job", params)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.clientForEndpoint(req.Endpoint).Do(httpReq)
	if err != nil {
		if engineTransportErrorIsAmbiguous(err) {
			return nil, newEngineCallUnknownError(err, "v1", req.Endpoint.LegacyURL, targetURL)
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, newEngineCallUnknownError(err, "v1", req.Endpoint.LegacyURL, targetURL)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		submitErr := fmt.Errorf("sync: legacy submit job failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
		if resp.StatusCode == http.StatusGatewayTimeout {
			return nil, newEngineCallUnknownError(submitErr, "v1", req.Endpoint.LegacyURL, targetURL)
		}
		return nil, submitErr
	}
	result := decodeAcceptedSubmitResponse(body)
	if strings.TrimSpace(result.JobID) == "" {
		result.JobID = strings.TrimSpace(req.JobID)
	}
	if strings.TrimSpace(result.JobName) == "" {
		result.JobName = strings.TrimSpace(req.JobName)
	}
	result.APIMode = "v1"
	result.EndpointBaseURL = strings.TrimSpace(req.Endpoint.LegacyURL)
	result.EngineURL = targetURL
	result.EngineMethod = http.MethodPost
	return result, nil
}

func (c *SeaTunnelEngineClient) getJobInfoV1(ctx context.Context, endpoint *EngineEndpoint, jobID string) (*EngineJobInfo, error) {
	targetURL, err := buildLegacyEngineURL(endpoint, "/hazelcast/rest/maps/job-info/"+neturl.PathEscape(strings.TrimSpace(jobID)), nil)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sync: legacy get job info failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var result EngineJobInfo
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *SeaTunnelEngineClient) stopJobV1(ctx context.Context, endpoint *EngineEndpoint, jobID string, stopWithSavepoint bool) error {
	trimmedJobID := strings.TrimSpace(jobID)
	payload, err := json.Marshal(map[string]interface{}{
		"jobId":               trimmedJobID,
		"isStopWithSavePoint": stopWithSavepoint,
	})
	if err != nil {
		return err
	}
	targetURL, err := buildLegacyEngineURL(endpoint, "/hazelcast/rest/maps/stop-job", map[string]string{"jobId": trimmedJobID})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		if engineTransportErrorIsAmbiguous(err) {
			return newEngineCallUnknownError(err, "v1", endpointLegacyURL(endpoint), targetURL)
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		stopErr := fmt.Errorf("sync: legacy stop job failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
		if resp.StatusCode == http.StatusGatewayTimeout {
			return newEngineCallUnknownError(stopErr, "v1", endpointLegacyURL(endpoint), targetURL)
		}
		return stopErr
	}
	return nil
}

func EnginePrometheusMetricsURL(endpoint *EngineEndpoint) (string, error) {
	if isEngineEndpointV1(endpoint) {
		return buildLegacyEngineURL(endpoint, "/hazelcast/rest/instance/metrics", nil)
	}
	return buildEngineURL(endpoint, "/metrics", nil)
}

func (c *SeaTunnelEngineClient) GetPrometheusMetrics(ctx context.Context, endpoint *EngineEndpoint) (string, error) {
	if c == nil || c.httpClient == nil {
		return "", fmt.Errorf("sync: engine client is not configured")
	}
	targetURL, err := EnginePrometheusMetricsURL(endpoint)
	if err != nil {
		return "", err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("sync: get prometheus metrics failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return string(body), nil
}

func (c *SeaTunnelEngineClient) getJobLogsV1(ctx context.Context, endpoint *EngineEndpoint, jobID string) (string, error) {
	targetURL, err := buildLegacyEngineURL(endpoint, "/hazelcast/rest/maps/logs/"+neturl.PathEscape(strings.TrimSpace(jobID)), nil)
	if err != nil {
		return "", err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("sync: legacy get job logs failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return c.resolveJobLogPayload(ctx, endpoint, body)
}

var htmlLogLinkPattern = regexp.MustCompile(`href="([^"]+job-[^"]+\.log[^"]*)"`)

func (c *SeaTunnelEngineClient) resolveJobLogPayload(ctx context.Context, endpoint *EngineEndpoint, body []byte) (string, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return "", nil
	}
	if !looksLikeHTMLLogIndex(trimmed) {
		return formatLogPayload(body), nil
	}
	logURL, ok := extractJobLogURL(endpoint, trimmed)
	if !ok {
		return formatLogPayload(body), nil
	}
	content, err := c.fetchPlainLog(ctx, endpoint, logURL)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(content) == "" {
		return formatLogPayload(body), nil
	}
	return content, nil
}

func (c *SeaTunnelEngineClient) fetchPlainLog(ctx context.Context, endpoint *EngineEndpoint, targetURL string) (string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.clientForEndpoint(endpoint).Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("sync: fetch job log file failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return strings.TrimSpace(string(body)), nil
}

func looksLikeHTMLLogIndex(body string) bool {
	body = strings.TrimSpace(strings.ToLower(body))
	return strings.Contains(body, "<html") && strings.Contains(body, "<a href=") && strings.Contains(body, ".log")
}

func extractJobLogURL(endpoint *EngineEndpoint, html string) (string, bool) {
	match := htmlLogLinkPattern.FindStringSubmatch(html)
	if len(match) < 2 {
		return "", false
	}
	link := strings.TrimSpace(match[1])
	if link == "" {
		return "", false
	}
	parsed, err := neturl.Parse(link)
	if err != nil {
		return "", false
	}
	if parsed.IsAbs() {
		base := strings.TrimSpace(endpointBaseURL(endpoint))
		if base == "" {
			return parsed.String(), true
		}
		baseURL, err := neturl.Parse(base)
		if err != nil {
			return parsed.String(), true
		}
		parsed.Scheme = baseURL.Scheme
		parsed.Host = baseURL.Host
		return parsed.String(), true
	}
	base := strings.TrimSpace(endpointBaseURL(endpoint))
	if base == "" {
		return "", false
	}
	baseURL, err := neturl.Parse(base)
	if err != nil {
		return "", false
	}
	return baseURL.ResolveReference(parsed).String(), true
}

func endpointBaseURL(endpoint *EngineEndpoint) string {
	if endpoint == nil {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1") && strings.TrimSpace(endpoint.LegacyURL) != "" {
		return strings.TrimSpace(endpoint.LegacyURL)
	}
	if strings.TrimSpace(endpoint.BaseURL) != "" {
		return strings.TrimSpace(endpoint.BaseURL)
	}
	return strings.TrimSpace(endpoint.LegacyURL)
}

func formatLogPayload(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}
	var pretty interface{}
	if json.Unmarshal(body, &pretty) == nil {

		if asString, ok := pretty.(string); ok {
			return normalizeLogNewlines(asString)
		}
		formatted, err := json.MarshalIndent(pretty, "", "  ")
		if err == nil {
			return string(formatted)
		}
	}
	return normalizeLogNewlines(trimmed)
}

func normalizeLogNewlines(raw string) string {
	if raw == "" {
		return ""
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.Contains(normalized, "\n") && strings.Contains(normalized, `\n`) {
		normalized = strings.ReplaceAll(normalized, `\n`, "\n")
	}
	return normalized
}

func buildLegacyEngineURL(endpoint *EngineEndpoint, path string, params map[string]string) (string, error) {
	if endpoint == nil {
		return "", fmt.Errorf("sync: legacy engine base url is required")
	}
	base := strings.TrimSpace(endpoint.LegacyURL)
	if base == "" && isEngineEndpointV1(endpoint) {
		base = strings.TrimSpace(endpoint.BaseURL)
	}
	if base == "" {
		return "", fmt.Errorf("sync: legacy engine base url is required")
	}
	legacyEndpoint := &EngineEndpoint{BaseURL: base}
	return buildEngineURL(legacyEndpoint, path, params)
}

func buildEngineURL(endpoint *EngineEndpoint, path string, params map[string]string) (string, error) {
	if endpoint == nil || strings.TrimSpace(endpoint.BaseURL) == "" {
		return "", fmt.Errorf("sync: engine base url is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/")
	contextPath := strings.TrimSpace(endpoint.ContextPath)
	if contextPath != "" {
		if !strings.HasPrefix(contextPath, "/") {
			contextPath = "/" + contextPath
		}
		baseURL += strings.TrimRight(contextPath, "/")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	parsed, err := neturl.Parse(baseURL + path)
	if err != nil {
		return "", err
	}
	if len(params) > 0 {
		query := parsed.Query()
		for key, value := range params {
			if strings.TrimSpace(value) == "" {
				continue
			}
			query.Set(key, value)
		}
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}

func normalizeSubmitFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		return "json"
	case "sql":
		return "sql"
	case "hocon", "":
		return "hocon"
	default:
		return "hocon"
	}
}

func normalizeJobStatus(status string) JobStatus {
	trimmed := strings.ToUpper(strings.TrimSpace(status))
	if trimmed == "" {
		return JobStatusFailed
	}
	switch trimmed {
	case "RUNNING":
		return JobStatusRunning
	case "DOING_SAVEPOINT":

		return JobStatusDoingSavepoint
	case "SAVEPOINT_DONE":
		return JobStatusSavepointDone
	case "FINISHED", "SUCCESS":
		return JobStatusSuccess
	case "FAILING":

		return JobStatusFailing
	case "FAILED":
		return JobStatusFailed
	case "CANCELED", "CANCELLED":
		return JobStatusCanceled
	case "CANCELING", "CANCELLING", "CANCEL_REQUESTED":
		return JobStatusCancelling
	case "CREATED", "STARTING", "SCHEDULED", "SUBMITTED", "PENDING":
		return JobStatusPending
	default:
		return JobStatusRunning
	}
}

func safeParseInt64(value string) int64 {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}
