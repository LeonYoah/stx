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
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

const (
	realtimeDefaultWindowMs int64 = 180000
	realtimeMaxWindowMs     int64 = 600000

	realtimeMasterCacheTTL = 60 * time.Second

	realtimeResultCacheTTL   = 2 * time.Second
	realtimeNegativeCacheTTL = 15 * time.Second

	jobWatchWindow = 30 * time.Second

	realtimeHintBuckets = 3

	realtimeSingleEndpointNotMasterRetries = 6
)

const (
	RealtimeReasonVersionUnsupported = "version_unsupported"
	RealtimeReasonV1Unsupported      = "v1_unsupported"
	RealtimeReasonNotClusterMode     = "not_cluster_mode"
	RealtimeReasonNotRunning         = "not_running"
	RealtimeReasonNotEnabled         = "not_enabled"
	RealtimeReasonMasterUnreachable  = "master_unreachable"
	RealtimeReasonNoEngineJob        = "no_engine_job"
	RealtimeReasonCollecting         = "collecting"
	RealtimeReasonClientUnsupported  = "client_unsupported"
)

const (
	RealtimeHintSinkSlow               = "sink_slow"
	RealtimeHintTransformBusy          = "transform_busy"
	RealtimeHintDownstreamBackpressure = "downstream_backpressure"
	RealtimeHintSourceIdle             = "source_idle"
	RealtimeHintSourceBusy             = "source_busy"

	realtimeBusyThreshold        = 0.8
	realtimeBackpressureWarning  = 0.2
	realtimeBackpressureCritical = 0.5
	realtimeQueueFullThreshold   = 0.8
	realtimeQueueEmptyThreshold  = 0.1
	realtimeIdleThreshold        = 0.8
	realtimeNoBackpressure       = 0.05
)

type JobRealtimeResult struct {
	Available     bool             `json:"available"`
	Reason        string           `json:"reason"`
	Message       string           `json:"message,omitempty"`
	JobID         uint             `json:"job_id"`
	EngineJobID   string           `json:"engine_job_id"`
	ClusterID     uint             `json:"cluster_id"`
	BucketMs      int64            `json:"bucket_ms"`
	WindowMs      int64            `json:"window_ms"`
	FromMs        int64            `json:"from_ms"`
	ToMs          int64            `json:"to_ms"`
	FetchedAtMs   int64            `json:"fetched_at_ms"`
	WebUIPath     string           `json:"webui_path"`
	Observability JSONMap          `json:"observability"`
	Vertices      []RealtimeVertex `json:"vertices"`
	Edges         []RealtimeEdge   `json:"edges"`
	Hints         []RealtimeHint   `json:"hints"`
}

type RealtimeVertex struct {
	VertexID int64            `json:"vertex_id"`
	Type     string           `json:"type"`
	Name     string           `json:"name"`
	Points   []map[string]any `json:"points"`
}

type RealtimeEdge struct {
	QueueID        int64            `json:"queue_id"`
	TargetVertexID int64            `json:"target_vertex_id"`
	Points         []map[string]any `json:"points"`
}

type RealtimeHint struct {
	Code     string  `json:"code"`
	Severity string  `json:"severity"`
	VertexID *int64  `json:"vertex_id,omitempty"`
	QueueID  *int64  `json:"queue_id,omitempty"`
	Buckets  int     `json:"buckets"`
	Value    float64 `json:"value"`
}

type realtimeState struct {
	mu       gosync.Mutex
	masters  map[string]realtimeMasterEntry
	results  map[string]realtimeResultEntry
	inflight map[string]*realtimeCall
	watched  gosync.Map
	now      func() time.Time
}

type realtimeMasterEntry struct {
	endpoint  *EngineEndpoint
	expiresAt time.Time
}

type realtimeResultEntry struct {
	result    *JobRealtimeResult
	expiresAt time.Time
}

type realtimeCall struct {
	done   chan struct{}
	result *JobRealtimeResult
	err    error
}

func (r *realtimeState) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (s *Service) markJobWatched(jobID uint) {
	if s == nil || jobID == 0 {
		return
	}
	s.realtime.watched.Store(jobID, s.realtime.clock())
}

func (s *Service) jobWatchedRecently(jobID uint) bool {
	if s == nil || jobID == 0 {
		return false
	}
	value, ok := s.realtime.watched.Load(jobID)
	if !ok {
		return false
	}
	at, _ := value.(time.Time)
	if s.realtime.clock().Sub(at) > jobWatchWindow {
		s.realtime.watched.Delete(jobID)
		return false
	}
	return true
}

func normalizeRealtimeWindow(windowMs int64) int64 {
	if windowMs <= 0 {
		return realtimeDefaultWindowMs
	}
	if windowMs > realtimeMaxWindowMs {
		return realtimeMaxWindowMs
	}
	return windowMs
}

func (s *Service) GetJobRealtimeForActor(ctx context.Context, actor executionapp.Actor, id uint, windowMs int64) (*JobRealtimeResult, error) {
	job, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	s.markJobWatched(job.ID)
	result, err := s.getJobRealtime(ctx, job, normalizeRealtimeWindow(windowMs))
	if err == nil && result != nil && result.Available && job.Source == JobSourceExternal && s.verifyExternalRun(ctx, job) != nil {
		return &JobRealtimeResult{JobID: job.ID, EngineJobID: job.EngineJobID, Reason: RealtimeReasonNotRunning}, nil
	}
	return result, err
}

func isRealtimeObservableStatus(status JobStatus) bool {
	switch status {
	case JobStatusRunning, JobStatusCancelRequested, JobStatusCancelling, JobStatusDoingSavepoint:
		return true
	default:
		return false
	}
}

func (s *Service) getJobRealtime(ctx context.Context, job *JobInstance, windowMs int64) (*JobRealtimeResult, error) {
	result := &JobRealtimeResult{
		JobID:         job.ID,
		EngineJobID:   strings.TrimSpace(job.EngineJobID),
		WindowMs:      windowMs,
		Observability: JSONMap(mapValue(job.SubmitSpec, "observability")),
		Vertices:      []RealtimeVertex{},
		Edges:         []RealtimeEdge{},
		Hints:         []RealtimeHint{},
	}
	if result.Observability == nil {
		result.Observability = JSONMap{}
	}
	if submitSpecExecutionMode(job.SubmitSpec) == "local" {
		result.Reason = RealtimeReasonNotClusterMode
		return result, nil
	}
	if result.EngineJobID == "" {
		result.Reason = RealtimeReasonNoEngineJob
		return result, nil
	}
	clusterID := clusterIDForJob(ctx, s, job, map[uint]uint{})
	result.ClusterID = clusterID
	result.WebUIPath = s.resolveJobWebUIPath(ctx, job, clusterID, result.EngineJobID)
	version := strings.TrimSpace(stringValue(job.SubmitSpec, "engine_version"))
	if s.clusterVersionProvider != nil && clusterID > 0 {
		if resolved, err := s.clusterVersionProvider.GetClusterVersion(ctx, clusterID); err == nil && strings.TrimSpace(resolved) != "" {
			version = strings.TrimSpace(resolved)
		}
	}
	if !seatunnel.SupportsRealtimeObservability(version) {
		result.Reason = RealtimeReasonVersionUnsupported
		return result, nil
	}
	if !isRealtimeObservableStatus(job.Status) || job.ExternalNextID != nil || job.ExternalRunPending {
		result.Reason = RealtimeReasonNotRunning
		return result, nil
	}
	client, ok := s.engineClient.(EngineRealtimeClient)
	if !ok || client == nil {
		result.Reason = RealtimeReasonClientUnsupported
		return result, nil
	}
	return s.fetchRealtimeCoalesced(ctx, client, job, clusterID, result)
}

func (s *Service) fetchRealtimeCoalesced(ctx context.Context, client EngineRealtimeClient, job *JobInstance, clusterID uint, base *JobRealtimeResult) (*JobRealtimeResult, error) {
	key := strconv.FormatUint(uint64(job.ID), 10) + ":" + strconv.FormatInt(base.WindowMs, 10)
	state := &s.realtime
	state.mu.Lock()
	if entry, ok := state.results[key]; ok && state.clock().Before(entry.expiresAt) {
		state.mu.Unlock()
		return entry.result, nil
	}
	if call, ok := state.inflight[key]; ok {
		state.mu.Unlock()
		select {
		case <-call.done:
			return call.result, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if state.inflight == nil {
		state.inflight = map[string]*realtimeCall{}
	}
	call := &realtimeCall{done: make(chan struct{})}
	state.inflight[key] = call
	state.mu.Unlock()

	call.result, call.err = s.fetchRealtime(ctx, client, job, clusterID, base)

	state.mu.Lock()
	delete(state.inflight, key)
	if call.err == nil && call.result != nil {
		if state.results == nil {
			state.results = map[string]realtimeResultEntry{}
		}
		now := state.clock()
		for cachedKey, entry := range state.results {
			if !now.Before(entry.expiresAt) {
				delete(state.results, cachedKey)
			}
		}
		ttl := realtimeResultCacheTTL
		if !call.result.Available {
			ttl = realtimeNegativeCacheTTL
		}
		state.results[key] = realtimeResultEntry{result: call.result, expiresAt: now.Add(ttl)}
	}
	state.mu.Unlock()
	close(call.done)
	return call.result, call.err
}

func allEndpointsV1(candidates []*EngineEndpoint) bool {
	if len(candidates) == 0 {
		return false
	}
	for _, candidate := range candidates {
		if !isEngineEndpointV1(candidate) {
			return false
		}
	}
	return true
}

func (s *Service) fetchRealtime(ctx context.Context, client EngineRealtimeClient, job *JobInstance, clusterID uint, base *JobRealtimeResult) (*JobRealtimeResult, error) {
	result := *base
	candidates := s.realtimeCandidates(ctx, job, clusterID)
	if allEndpointsV1(candidates) {
		result.Available = false
		result.Reason = RealtimeReasonV1Unsupported
		result.Message = locale.Pick(
			ctx,
			"当前作业运行在 REST V1（5801）兼容模式，不含实时算子背压指标接口，需 SeaTunnel 3.1.0 后续版本开启 REST V2 端口。",
			"This job is using REST V1 (5801) compatibility mode, which does not expose realtime operator backpressure endpoints; SeaTunnel versions after 3.1.0 support enabling the REST V2 port.",
		)
		result.WebUIPath = ""
		return &result, nil
	}
	cacheKey := realtimeMasterCacheKey(job, clusterID, candidates)
	singleEndpoint := len(candidates) == 1
	maxAttempts := 2
	if singleEndpoint {
		maxAttempts = 1
	}
	for attempt := 0; attempt < maxAttempts; attempt++ {
		master := s.locateRealtimeMaster(ctx, client, cacheKey, candidates)
		if master == nil {
			result.Reason = RealtimeReasonMasterUnreachable
			if isApplicationJob(job) {
				result.WebUIPath = ""
			}
			return &result, nil
		}
		vertices, edges, err := fetchRealtimeSeriesWithRetry(ctx, client, master, result.EngineJobID, result.WindowMs, singleEndpoint)
		if err != nil {
			s.forgetRealtimeMaster(cacheKey)
			if !singleEndpoint && errors.Is(err, ErrEngineNotMaster) && attempt == 0 {
				continue
			}
			result.Reason = RealtimeReasonMasterUnreachable
			if isApplicationJob(job) {
				result.WebUIPath = ""
			}
			return &result, nil
		}
		result.FetchedAtMs = s.realtime.clock().UnixMilli()
		return interpretRealtimeSeries(&result, job, vertices, edges), nil
	}
	result.Reason = RealtimeReasonMasterUnreachable
	if isApplicationJob(job) {
		result.WebUIPath = ""
	}
	return &result, nil
}

func fetchRealtimeSeriesWithRetry(ctx context.Context, client EngineRealtimeClient, endpoint *EngineEndpoint, engineJobID string, windowMs int64, retrySingleOnNotMaster bool) (*EngineRealtimeSeries, *EngineRealtimeSeries, error) {
	var (
		wg                 gosync.WaitGroup
		vertices, edges    *EngineRealtimeSeries
		vertexErr, edgeErr error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		vertices, vertexErr = callRealtimeWithNotMasterRetry(ctx, retrySingleOnNotMaster, func() (*EngineRealtimeSeries, error) {
			return client.GetRealtimeVertices(ctx, endpoint, engineJobID, windowMs)
		})
	}()
	go func() {
		defer wg.Done()
		edges, edgeErr = callRealtimeWithNotMasterRetry(ctx, retrySingleOnNotMaster, func() (*EngineRealtimeSeries, error) {
			return client.GetRealtimeEdges(ctx, endpoint, engineJobID, windowMs)
		})
	}()
	wg.Wait()
	if vertexErr != nil {
		return nil, nil, vertexErr
	}
	if edgeErr != nil {
		return nil, nil, edgeErr
	}
	return vertices, edges, nil
}

func callRealtimeWithNotMasterRetry[T any](ctx context.Context, retryOnNotMaster bool, fn func() (T, error)) (T, error) {
	maxAttempts := 1
	if retryOnNotMaster {
		maxAttempts = realtimeSingleEndpointNotMasterRetries
	}
	var zero T
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		res, err := fn()
		if err == nil || !errors.Is(err, ErrEngineNotMaster) {
			return res, err
		}
	}
	return zero, ErrEngineNotMaster
}

func interpretRealtimeSeries(result *JobRealtimeResult, job *JobInstance, vertices, edges *EngineRealtimeSeries) *JobRealtimeResult {
	if !vertices.Known && !edges.Known {

		result.Reason = RealtimeReasonCollecting
		return result
	}
	if (vertices.Enabled != nil && !*vertices.Enabled) || (edges.Enabled != nil && !*edges.Enabled) {
		result.Reason = RealtimeReasonNotEnabled
		return result
	}
	result.BucketMs = vertices.BucketMs
	if result.BucketMs == 0 {
		result.BucketMs = edges.BucketMs
	}
	result.FromMs = vertices.FromMs
	result.ToMs = vertices.ToMs
	types, names := realtimeVertexMeta(job)
	for _, vertex := range vertices.Vertices {
		points := realtimePointsInRun(job, vertex.Points)
		vertexType := types[vertex.VertexID]
		if vertexType == "" {
			vertexType = inferRealtimeVertexType(points)
		}
		result.Vertices = append(result.Vertices, RealtimeVertex{VertexID: vertex.VertexID, Type: vertexType, Name: names[vertex.VertexID], Points: points})
	}
	for _, edge := range edges.Edges {
		points := realtimePointsInRun(job, edge.Points)
		for _, point := range points {
			if _, ok := point["bpRatio"]; ok {
				point["bpRatio"] = clampRatio01(realtimeFloat(point, "bpRatio"))
			}
		}
		result.Edges = append(result.Edges, RealtimeEdge{QueueID: edge.QueueID, TargetVertexID: edge.TargetVertexID, Points: points})
	}
	if !hasRealtimePoints(result) {
		result.Reason = RealtimeReasonCollecting
		return result
	}
	result.Available = true
	result.Hints = computeRealtimeHints(result.Vertices, result.Edges, realtimeDownstream(job))
	return result
}

func hasRealtimePoints(result *JobRealtimeResult) bool {
	for _, vertex := range result.Vertices {
		if len(vertex.Points) > 0 {
			return true
		}
	}
	for _, edge := range result.Edges {
		if len(edge.Points) > 0 {
			return true
		}
	}
	return false
}

func (s *Service) resolveJobWebUIPath(ctx context.Context, job *JobInstance, clusterID uint, engineJobID string) string {
	if strings.TrimSpace(engineJobID) == "" || job == nil {
		return ""
	}
	if isApplicationJob(job) {
		if !isRealtimeObservableStatus(job.Status) {
			return ""
		}
		ephID := uintValue(job.SubmitSpec, submitSpecEphemeralClusterID)
		if ephID == 0 {
			return ""
		}
		ephCluster := s.getClusterByID(ctx, ephID)
		if ephCluster == nil || !ephCluster.Capabilities().SupportsClusterWebUI || ephCluster.Status != clusterapp.ClusterStatusRunning {
			return ""
		}
		ep := s.resolveJobRuntimeEndpoint(ctx, job)
		if ep == nil || isEngineEndpointV1(ep) {
			return ""
		}
		return fmt.Sprintf("/api/v1/clusters/%d/webui/#/jobs/%s", ephID, engineJobID)
	}
	if clusterID == 0 {
		return ""
	}
	if clusterObj := s.getClusterByID(ctx, clusterID); clusterObj != nil && !clusterObj.Capabilities().SupportsClusterWebUI {
		return ""
	}
	return fmt.Sprintf("/api/v1/clusters/%d/webui/#/jobs/%s", clusterID, engineJobID)
}

func (s *Service) realtimeCandidates(ctx context.Context, job *JobInstance, _ uint) []*EngineEndpoint {
	return s.resolveJobRuntimeEndpoints(ctx, job)
}

func realtimeMasterCacheKey(job *JobInstance, clusterID uint, candidates []*EngineEndpoint) string {
	if isApplicationJob(job) {
		if appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey)); appID != "" {
			return "app:" + appID
		}
		if job.ID > 0 {
			return "job:" + strconv.FormatUint(uint64(job.ID), 10)
		}
	}
	if clusterID > 0 {
		return "cluster:" + strconv.FormatUint(uint64(clusterID), 10)
	}
	if len(candidates) > 0 && candidates[0] != nil {
		return "endpoint:" + strings.TrimSpace(candidates[0].BaseURL)
	}
	return ""
}

func (s *Service) locateRealtimeMaster(ctx context.Context, client EngineRealtimeClient, cacheKey string, candidates []*EngineEndpoint) *EngineEndpoint {
	if cacheKey == "" || len(candidates) == 0 {
		return nil
	}
	state := &s.realtime
	state.mu.Lock()
	if entry, ok := state.masters[cacheKey]; ok && state.clock().Before(entry.expiresAt) {
		state.mu.Unlock()
		return entry.endpoint
	}
	state.mu.Unlock()
	singleCandidate := len(candidates) == 1
	for _, candidate := range candidates {
		if candidate == nil || strings.TrimSpace(candidate.BaseURL) == "" {
			continue
		}
		if _, err := callRealtimeWithNotMasterRetry(ctx, singleCandidate, func() (*EngineRealtimeJobs, error) {
			return client.GetRealtimeJobs(ctx, candidate)
		}); err != nil {
			continue
		}
		state.mu.Lock()
		if state.masters == nil {
			state.masters = map[string]realtimeMasterEntry{}
		}
		state.masters[cacheKey] = realtimeMasterEntry{endpoint: candidate, expiresAt: state.clock().Add(realtimeMasterCacheTTL)}
		state.mu.Unlock()
		return candidate
	}
	return nil
}

func (s *Service) forgetRealtimeMaster(cacheKey string) {
	state := &s.realtime
	state.mu.Lock()
	delete(state.masters, cacheKey)
	state.mu.Unlock()
}

func realtimeVertexMeta(job *JobInstance) (map[int64]string, map[int64]string) {
	types := map[int64]string{}
	names := map[int64]string{}
	dag := mapValue(job.ResultPreview, "job_dag")
	if dag == nil {
		return types, names
	}
	visit := func(raw any) {
		entry, ok := raw.(map[string]any)
		if !ok {
			return
		}
		id, ok := anyToInt64(entry["vertexId"])
		if !ok {
			return
		}
		types[id] = strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", entry["type"])))

		for _, key := range []string{"connectorType", "vertexName"} {
			if name, ok := entry[key].(string); ok && strings.TrimSpace(name) != "" {
				names[id] = strings.TrimSpace(name)
				break
			}
		}
	}
	switch infoMap := dag["vertexInfoMap"].(type) {
	case map[string]any:
		for _, raw := range infoMap {
			visit(raw)
		}
	case []any:
		for _, raw := range infoMap {
			visit(raw)
		}
	}
	return types, names
}

func realtimeDownstream(job *JobInstance) map[int64][]int64 {
	downstream := map[int64][]int64{}
	dag := mapValue(job.ResultPreview, "job_dag")
	if dag == nil {
		return downstream
	}
	pipelines, ok := dag["pipelineEdges"].(map[string]any)
	if !ok {
		return downstream
	}
	for _, raw := range pipelines {
		edges, ok := raw.([]any)
		if !ok {
			continue
		}
		for _, rawEdge := range edges {
			edge, ok := rawEdge.(map[string]any)
			if !ok {
				continue
			}
			from, okFrom := anyToInt64(edge["inputVertexId"])
			to, okTo := anyToInt64(edge["targetVertexId"])
			if okFrom && okTo {
				downstream[from] = append(downstream[from], to)
			}
		}
	}
	return downstream
}

func inferRealtimeVertexType(points []map[string]any) string {
	for _, point := range points {
		switch {
		case realtimeFloat(point, "sourceReadNs") > 0 || realtimeFloat(point, "sourceIdleNs") > 0:
			return "source"
		case realtimeFloat(point, "sinkRecordsIn") > 0 || realtimeFloat(point, "sinkWriteNs") > 0:
			return "sink"
		case realtimeFloat(point, "transformRecordsIn") > 0 || realtimeFloat(point, "transformProcessNs") > 0:
			return "transform"
		}
	}
	return ""
}

func realtimePointsInRun(job *JobInstance, points []map[string]any) []map[string]any {
	if job.Source == JobSourceExternal && externalHasPrevious(job) {
		start := float64((runStart(job) + 1) * 1000)
		filtered := make([]map[string]any, 0, len(points))
		for _, point := range points {
			if realtimeFloat(point, "ts") >= start {
				filtered = append(filtered, point)
			}
		}
		points = filtered
	}
	return sortRealtimePoints(points)
}

func sortRealtimePoints(points []map[string]any) []map[string]any {
	if points == nil {
		return []map[string]any{}
	}
	sort.SliceStable(points, func(i, j int) bool {
		return realtimeFloat(points[i], "ts") < realtimeFloat(points[j], "ts")
	})
	return points
}

func clampRatio01(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func realtimeFloat(point map[string]any, key string) float64 {
	switch value := point[key].(type) {
	case float64:
		return value
	case int64:
		return float64(value)
	case int:
		return float64(value)
	default:
		if parsed, ok := anyToInt64(value); ok {
			return float64(parsed)
		}
		return 0
	}
}

func anyToInt64(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		return int64(typed), true
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return parsed, err == nil
	case interface{ Int64() (int64, error) }:
		parsed, err := typed.Int64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func lastRealtimePoints(points []map[string]any, n int) []map[string]any {
	if len(points) < n {
		return nil
	}
	return points[len(points)-n:]
}

func allPoints(points []map[string]any, predicate func(map[string]any) bool) bool {
	if len(points) == 0 {
		return false
	}
	for _, point := range points {
		if !predicate(point) {
			return false
		}
	}
	return true
}

func vertexBusyRatio(vertexType string, point map[string]any) float64 {
	switch vertexType {
	case "sink":
		return realtimeFloat(point, "sinkBusyRatio")
	case "transform":
		return realtimeFloat(point, "transformBusyRatio")
	case "source":
		return realtimeFloat(point, "sourceReadRatio")
	default:
		return 0
	}
}

func edgeBackpressured(minBP float64) func(map[string]any) bool {
	return func(point map[string]any) bool {
		return realtimeFloat(point, "bpRatio") >= minBP && realtimeFloat(point, "queueFillRatio") >= realtimeQueueFullThreshold
	}
}

func int64Ptr(value int64) *int64 { return &value }

func computeRealtimeHints(vertices []RealtimeVertex, edges []RealtimeEdge, downstream map[int64][]int64) []RealtimeHint {
	hints := []RealtimeHint{}
	inputEdges := map[int64][]RealtimeEdge{}
	for _, edge := range edges {
		inputEdges[edge.TargetVertexID] = append(inputEdges[edge.TargetVertexID], edge)
	}
	vertexByID := map[int64]RealtimeVertex{}
	for _, vertex := range vertices {
		vertexByID[vertex.VertexID] = vertex
	}
	explained := map[int64]bool{}

	for _, vertex := range vertices {
		recent := lastRealtimePoints(vertex.Points, realtimeHintBuckets)
		if recent == nil {
			continue
		}
		latest := recent[len(recent)-1]
		switch vertex.Type {
		case "sink", "transform":
			busy := allPoints(recent, func(p map[string]any) bool { return vertexBusyRatio(vertex.Type, p) >= realtimeBusyThreshold })
			if !busy {
				continue
			}
			for _, edge := range inputEdges[vertex.VertexID] {
				edgeRecent := lastRealtimePoints(edge.Points, realtimeHintBuckets)
				if !allPoints(edgeRecent, edgeBackpressured(realtimeBackpressureWarning)) {
					continue
				}
				code := RealtimeHintTransformBusy
				if vertex.Type == "sink" {
					code = RealtimeHintSinkSlow
				}
				severity := "warning"
				if realtimeFloat(edgeRecent[len(edgeRecent)-1], "bpRatio") >= realtimeBackpressureCritical {
					severity = "critical"
				}
				hints = append(hints, RealtimeHint{Code: code, Severity: severity, VertexID: int64Ptr(vertex.VertexID), QueueID: int64Ptr(edge.QueueID), Buckets: realtimeHintBuckets, Value: vertexBusyRatio(vertex.Type, latest)})
				explained[vertex.VertexID] = true
				break
			}
		case "source":
			observable := firstObservableEdges(vertex.VertexID, downstream, inputEdges)
			if allPoints(recent, func(p map[string]any) bool { return realtimeFloat(p, "sourceIdleRatio") >= realtimeIdleThreshold }) &&
				edgesAll(observable, func(p map[string]any) bool { return realtimeFloat(p, "queueFillRatio") <= realtimeQueueEmptyThreshold }) {
				hints = append(hints, RealtimeHint{Code: RealtimeHintSourceIdle, Severity: "info", VertexID: int64Ptr(vertex.VertexID), Buckets: realtimeHintBuckets, Value: realtimeFloat(latest, "sourceIdleRatio")})
				continue
			}
			if allPoints(recent, func(p map[string]any) bool { return realtimeFloat(p, "sourceReadRatio") >= realtimeBusyThreshold }) &&
				edgesAll(observable, func(p map[string]any) bool { return realtimeFloat(p, "bpRatio") < realtimeNoBackpressure }) {
				hints = append(hints, RealtimeHint{Code: RealtimeHintSourceBusy, Severity: "warning", VertexID: int64Ptr(vertex.VertexID), Buckets: realtimeHintBuckets, Value: realtimeFloat(latest, "sourceReadRatio")})
			}
		}
	}

	for _, edge := range edges {
		if explained[edge.TargetVertexID] {
			continue
		}
		recent := lastRealtimePoints(edge.Points, realtimeHintBuckets)
		if !allPoints(recent, edgeBackpressured(realtimeBackpressureCritical)) {
			continue
		}
		target, ok := vertexByID[edge.TargetVertexID]
		if ok {
			targetRecent := lastRealtimePoints(target.Points, 1)
			if targetRecent != nil && vertexBusyRatio(target.Type, targetRecent[0]) >= realtimeBusyThreshold {
				continue
			}
		}
		hints = append(hints, RealtimeHint{Code: RealtimeHintDownstreamBackpressure, Severity: "critical", VertexID: int64Ptr(edge.TargetVertexID), QueueID: int64Ptr(edge.QueueID), Buckets: realtimeHintBuckets, Value: realtimeFloat(recent[len(recent)-1], "bpRatio")})
	}

	severityRank := map[string]int{"critical": 0, "warning": 1, "info": 2}
	sort.SliceStable(hints, func(i, j int) bool {
		if severityRank[hints[i].Severity] != severityRank[hints[j].Severity] {
			return severityRank[hints[i].Severity] < severityRank[hints[j].Severity]
		}
		return derefInt64(hints[i].VertexID) < derefInt64(hints[j].VertexID)
	})
	return hints
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func firstObservableEdges(sourceID int64, downstream map[int64][]int64, inputEdges map[int64][]RealtimeEdge) []RealtimeEdge {
	visited := map[int64]bool{sourceID: true}
	frontier := []int64{sourceID}
	for len(frontier) > 0 {
		var found []RealtimeEdge
		var next []int64
		for _, vertexID := range frontier {
			for _, target := range downstream[vertexID] {
				if visited[target] {
					continue
				}
				visited[target] = true
				if edges := inputEdges[target]; len(edges) > 0 {
					found = append(found, edges...)
					continue
				}
				next = append(next, target)
			}
		}
		if len(found) > 0 {
			return found
		}
		frontier = next
	}
	return nil
}

func edgesAll(edges []RealtimeEdge, predicate func(map[string]any) bool) bool {
	for _, edge := range edges {
		if !allPoints(lastRealtimePoints(edge.Points, realtimeHintBuckets), predicate) {
			return false
		}
	}
	return true
}
