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
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"
)

const realtimeRequestTimeout = 3 * time.Second

var (
	ErrEngineNotMaster             = errors.New("sync: engine node is not the active master")
	ErrEngineRealtimeDisabled      = errors.New("sync: engine realtime metrics service is unavailable")
	ErrEngineRealtimeV1Unsupported = errors.New("sync: realtime metrics are not supported on REST V1")
)

type EngineRealtimeClient interface {
	GetRealtimeJobs(ctx context.Context, endpoint *EngineEndpoint) (*EngineRealtimeJobs, error)
	GetRealtimeVertices(ctx context.Context, endpoint *EngineEndpoint, jobID string, windowMs int64) (*EngineRealtimeSeries, error)
	GetRealtimeEdges(ctx context.Context, endpoint *EngineEndpoint, jobID string, windowMs int64) (*EngineRealtimeSeries, error)
}

type EngineRealtimeJobs struct {
	Jobs      []EngineRealtimeJobMeta `json:"jobs"`
	Collector map[string]any          `json:"collector"`
}

type EngineRealtimeJobMeta struct {
	JobID               json.Number `json:"jobId"`
	Enabled             bool        `json:"enabled"`
	BucketMs            int64       `json:"bucketMs"`
	RetentionMinutes    int         `json:"retentionMinutes"`
	LatestBucketStartMs int64       `json:"latestBucketStartMs"`
}

type EngineRealtimeSeries struct {
	Known    bool                   `json:"-"`
	Enabled  *bool                  `json:"enabled,omitempty"`
	BucketMs int64                  `json:"bucketMs"`
	FromMs   int64                  `json:"fromMs"`
	ToMs     int64                  `json:"toMs"`
	Vertices []EngineRealtimeVertex `json:"vertices"`
	Edges    []EngineRealtimeEdge   `json:"edges"`
}

type EngineRealtimeVertex struct {
	VertexID int64            `json:"vertexId"`
	Points   []map[string]any `json:"points"`
}

type EngineRealtimeEdge struct {
	QueueID        int64            `json:"queueId"`
	TargetVertexID int64            `json:"targetVertexId"`
	Points         []map[string]any `json:"points"`
}

func (c *SeaTunnelEngineClient) GetRealtimeJobs(ctx context.Context, endpoint *EngineEndpoint) (*EngineRealtimeJobs, error) {
	body, err := c.getRealtime(ctx, endpoint, "/metrics/realtime/jobs", nil)
	if err != nil {
		return nil, err
	}
	var result EngineRealtimeJobs
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("sync: decode realtime jobs: %w", err)
	}
	if result.Jobs == nil {
		result.Jobs = []EngineRealtimeJobMeta{}
	}
	return &result, nil
}

func (c *SeaTunnelEngineClient) GetRealtimeVertices(ctx context.Context, endpoint *EngineEndpoint, jobID string, windowMs int64) (*EngineRealtimeSeries, error) {
	return c.getRealtimeSeries(ctx, endpoint, jobID, "vertices", windowMs)
}

func (c *SeaTunnelEngineClient) GetRealtimeEdges(ctx context.Context, endpoint *EngineEndpoint, jobID string, windowMs int64) (*EngineRealtimeSeries, error) {
	return c.getRealtimeSeries(ctx, endpoint, jobID, "edges", windowMs)
}

func (c *SeaTunnelEngineClient) getRealtimeSeries(ctx context.Context, endpoint *EngineEndpoint, jobID, kind string, windowMs int64) (*EngineRealtimeSeries, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return nil, fmt.Errorf("sync: engine job id is required")
	}
	path := "/metrics/realtime/jobs/" + neturl.PathEscape(jobID) + "/" + kind
	body, err := c.getRealtime(ctx, endpoint, path, map[string]string{"windowMs": strconv.FormatInt(windowMs, 10)})
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("sync: decode realtime %s: %w", kind, err)
	}
	result := &EngineRealtimeSeries{Vertices: []EngineRealtimeVertex{}, Edges: []EngineRealtimeEdge{}}
	if len(raw) == 0 {
		return result, nil
	}
	if err := json.Unmarshal(body, result); err != nil {
		return nil, fmt.Errorf("sync: decode realtime %s: %w", kind, err)
	}
	result.Known = true
	if result.Vertices == nil {
		result.Vertices = []EngineRealtimeVertex{}
	}
	if result.Edges == nil {
		result.Edges = []EngineRealtimeEdge{}
	}
	return result, nil
}

func (c *SeaTunnelEngineClient) getRealtime(ctx context.Context, endpoint *EngineEndpoint, path string, params map[string]string) ([]byte, error) {
	if isEngineEndpointV1(endpoint) {
		return nil, ErrEngineRealtimeV1Unsupported
	}
	if c == nil || c.httpClient == nil {
		return nil, fmt.Errorf("sync: engine client is not configured")
	}
	targetURL, err := buildEngineURL(endpoint, path, params)
	if err != nil {
		return nil, err
	}
	requestCtx, cancel := context.WithTimeout(ctx, realtimeRequestTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(requestCtx, http.MethodGet, targetURL, nil)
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
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return body, nil
	case resp.StatusCode == http.StatusNotFound && strings.Contains(strings.ToLower(string(body)), "not a master node"):
		return nil, ErrEngineNotMaster
	case resp.StatusCode == http.StatusServiceUnavailable:
		return nil, ErrEngineRealtimeDisabled
	default:
		return nil, fmt.Errorf("sync: realtime request failed: status=%d", resp.StatusCode)
	}
}
