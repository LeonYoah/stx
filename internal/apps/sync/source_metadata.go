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
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type SourceIdentity struct {
	ConfigIndex int    `json:"configIndex"`
	Plugin      string `json:"plugin"`
	ActionName  string `json:"actionName"`
}

type SourceColumn struct {
	Name          string `json:"name"`
	Position      int    `json:"position"`
	NativeType    string `json:"nativeType,omitempty"`
	SeaTunnelType string `json:"seaTunnelType,omitempty"`
	Length        *int64 `json:"length"`
	Precision     *int   `json:"precision"`
	Scale         *int   `json:"scale"`
	Nullable      *bool  `json:"nullable"`
}

type SourceObjectSchema struct {
	Coverage   string         `json:"coverage"`
	Columns    []SourceColumn `json:"columns"`
	PrimaryKey []string       `json:"primaryKey"`
	KeyOrigin  string         `json:"keyOrigin,omitempty"`
	Reason     string         `json:"reason,omitempty"`
}

type SourceObject struct {
	Kind       string             `json:"kind"`
	Catalog    string             `json:"catalog,omitempty"`
	Database   string             `json:"database,omitempty"`
	SchemaName string             `json:"schemaName,omitempty"`
	Name       string             `json:"name"`
	FullName   string             `json:"fullName"`
	Schema     SourceObjectSchema `json:"schema"`
}

type SourceConfiguration struct {
	Scope           string   `json:"scope"`
	TableNames      []string `json:"table-names,omitempty"`
	TablePattern    string   `json:"table-pattern,omitempty"`
	DatabasePattern string   `json:"database-pattern,omitempty"`
	Truncated       bool     `json:"truncated,omitempty"`
}

type SourcePosition struct {
	Subtask      *int              `json:"subtask,omitempty"`
	SplitID      string            `json:"splitId,omitempty"`
	Object       string            `json:"object,omitempty"`
	Objects      []string          `json:"objects,omitempty"`
	Partition    *int              `json:"partition,omitempty"`
	StartOffset  string            `json:"startOffset,omitempty"`
	EndOffset    string            `json:"endOffset,omitempty"`
	RecordOffset string            `json:"recordOffset,omitempty"`
	SnapshotID   string            `json:"snapshotId,omitempty"`
	TimestampMS  string            `json:"timestampMs,omitempty"`
	Offset       map[string]string `json:"offset,omitempty"`
}

type SourceMetadata struct {
	Source        SourceIdentity       `json:"source"`
	Origin        string               `json:"origin"`
	ObservedAt    string               `json:"observedAt"`
	EngineJobID   string               `json:"engineJobId,omitempty"`
	PipelineID    int                  `json:"pipelineId,omitempty"`
	CheckpointID  string               `json:"checkpointId,omitempty"`
	CompletedAt   string               `json:"completedAt,omitempty"`
	Configured    *SourceConfiguration `json:"configured,omitempty"`
	Scope         string               `json:"scope"`
	Coverage      string               `json:"coverage"`
	KnownCount    int                  `json:"knownCount"`
	TotalCount    *int                 `json:"totalCount"`
	Objects       []SourceObject       `json:"objects"`
	Positions     []SourcePosition     `json:"positions"`
	RelatedScopes []SourceMetadata     `json:"relatedScopes,omitempty"`
	Reason        string               `json:"reason,omitempty"`
	Truncated     bool                 `json:"truncated"`
}

type SourceMetadataPipeline struct {
	PipelineID   int              `json:"pipelineId"`
	CheckpointID string           `json:"checkpointId,omitempty"`
	CompletedAt  string           `json:"completedAt,omitempty"`
	Sources      []SourceMetadata `json:"sources"`
	Reason       string           `json:"reason,omitempty"`
}

type JobSourceMetadata struct {
	JobID       string                   `json:"jobId"`
	ExecutionID string                   `json:"executionId"`
	EngineJobID string                   `json:"engineJobId"`
	Pipelines   []SourceMetadataPipeline `json:"pipelines"`
	Reason      string                   `json:"reason,omitempty"`
}

type JobSourceMetadataResponse struct {
	ErrorMsg string             `json:"error_msg"`
	Data     *JobSourceMetadata `json:"data"`
}

type metadataQuery struct {
	background bool
	pipeline   int
	checkpoint int64
	source     *int
}

func parseMetadataQuery(raw string) (metadataQuery, bool) {
	q := metadataQuery{}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, false
	}
	for name, items := range values {
		if len(items) != 1 {
			return q, false
		}
		n, err := strconv.ParseUint(items[0], 10, 63)
		if err != nil {
			return q, false
		}
		switch name {
		case "source_index":
			if n > 1<<31-1 {
				return q, false
			}
			i := int(n)
			q.source = &i
		case "pipeline_id":
			if n == 0 || n > 1<<31-1 {
				return q, false
			}
			q.pipeline = int(n)
		case "checkpoint_id":
			if n == 0 {
				return q, false
			}
			q.checkpoint = int64(n)
		default:
			return q, false
		}
	}
	return q, q.checkpoint == 0 || q.pipeline != 0
}

// @Summary 查询已完成检查点记录的源元数据
// @Tags Sync
// @Produce json
// @Param id path int true "作业 ID"
// @Param pipeline_id query int false "运行管道 ID"
// @Param checkpoint_id query string false "检查点 ID，须同时指定管道"
// @Param source_index query int false "提交时的 Source 序号，从 0 开始"
// @Success 200 {object} JobSourceMetadataResponse
// @Failure 400 {object} JobSourceMetadataResponse
// @Failure 403 {object} JobSourceMetadataResponse
// @Failure 404 {object} JobSourceMetadataResponse
// @Router /api/v1/sync/jobs/{id}/source-metadata [get]
func (h *Handler) GetJobSourceMetadata(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	id, ok := parseUintParam(c, "id")
	query, valid := parseMetadataQuery(c.Request.URL.RawQuery)
	if !ok || id == 0 || !valid || c.Request.ContentLength != 0 {
		c.JSON(http.StatusBadRequest, JobSourceMetadataResponse{ErrorMsg: "invalid source metadata query"})
		return
	}
	actor := currentExecutionActor(c)
	if actor.UserID == 0 {
		c.JSON(http.StatusForbidden, JobSourceMetadataResponse{ErrorMsg: "forbidden"})
		return
	}
	job, err := h.service.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobSourceMetadataResponse{ErrorMsg: "job unavailable"})
		return
	}
	start := time.Now()
	result := h.service.jobSourceMetadata(ctx, actor, job, query)
	count := 0
	status := result.Reason
	for _, p := range result.Pipelines {
		count += len(p.Sources)
		if status == "" {
			status = p.Reason
		}
	}
	if status == "" {
		status = "ok"
	}
	logger.Info(ctx, "sync source metadata query", zap.Uint("job_id", id), zap.Int("pipelines", len(result.Pipelines)), zap.Int("sources", count), zap.String("status", status), zap.Int64("elapsed_ms", time.Since(start).Milliseconds()))
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, JobSourceMetadataResponse{Data: result})
}

type checkpointMetadataReader interface {
	ReadCheckpointMetadata(context.Context, uint, clusterapp.CheckpointMetadataTarget, clusterapp.RuntimeStorageCheckpointInspectJobConfig) (*clusterapp.RuntimeStorageCheckpointSourceStateInspectResult, string)
}

type sourceMetadataKey struct {
	background                     bool
	actor                          executionapp.Actor
	cluster, job                   uint
	execution, engine, version     string
	started, completed, checkpoint int64
	pipeline, source, generation   int
}

type sourceMetadataRead struct {
	done    chan struct{}
	result  SourceMetadataPipeline
	expires time.Time
}

type sourceMetadataStore struct {
	mu     gosync.Mutex
	reads  map[sourceMetadataKey]*sourceMetadataRead
	active map[uint]int
}

func loadMetadataSafely(pipeline int, load func() SourceMetadataPipeline) (result SourceMetadataPipeline) {
	defer func() {
		if recover() != nil {
			result = SourceMetadataPipeline{PipelineID: pipeline, Reason: "inspect_failed"}
		}
	}()
	return load()
}

func (store *sourceMetadataStore) read(ctx context.Context, key sourceMetadataKey, load func() SourceMetadataPipeline) SourceMetadataPipeline {
	store.mu.Lock()
	if store.reads == nil {
		store.reads = make(map[sourceMetadataKey]*sourceMetadataRead)
		store.active = make(map[uint]int)
	}
	for k, r := range store.reads {
		if !r.expires.IsZero() && time.Now().After(r.expires) {
			delete(store.reads, k)
		}
	}
	item := store.reads[key]
	if item == nil {
		if store.active[key.cluster] >= 2 || key.background && store.active[key.cluster] > 0 {
			store.mu.Unlock()
			return SourceMetadataPipeline{PipelineID: key.pipeline, Reason: "busy"}
		}
		item = &sourceMetadataRead{done: make(chan struct{})}
		store.reads[key] = item
		store.active[key.cluster]++
		go func() {
			item.result = loadMetadataSafely(key.pipeline, load)
			store.mu.Lock()
			defer store.mu.Unlock()
			store.active[key.cluster]--
			if store.active[key.cluster] == 0 {
				delete(store.active, key.cluster)
			}
			if item.result.Reason != "" || ctx.Err() != nil || len(store.reads) > 64 {
				delete(store.reads, key)
			} else {
				item.expires = time.Now().Add(30 * time.Second)
			}
			close(item.done)
		}()
	}
	store.mu.Unlock()
	select {
	case <-item.done:
		return item.result
	case <-ctx.Done():
		return SourceMetadataPipeline{PipelineID: key.pipeline, Reason: "timeout"}
	}
}

func (s *Service) jobSourceMetadata(ctx context.Context, actor executionapp.Actor, job *JobInstance, q metadataQuery) *JobSourceMetadata {
	result := &JobSourceMetadata{JobID: fmt.Sprint(job.ID), ExecutionID: job.ExecutionID, EngineJobID: job.EngineJobID, Pipelines: []SourceMetadataPipeline{}}
	if submitSpecExecutionMode(job.SubmitSpec) == "local" || isApplicationJob(job) {
		result.Reason = "unsupported"
		return result
	}
	clusterID := job.ClusterID
	if clusterID == 0 {
		clusterID = uintValue(job.SubmitSpec, "cluster_id")
	}
	engine, err := strconv.ParseUint(job.EngineJobID, 10, 63)
	if err != nil || engine == 0 || clusterID == 0 || job.StartedAt == nil || job.StartedAt.IsZero() ||
		job.RecoveredFromInstanceID != nil && job.ExecutionID == "" || job.Source == JobSourceExternal && job.AttachGeneration > 1 {
		result.Reason = "ambiguous_run"
		return result
	}
	if id := uintValue(job.SubmitSpec, "cluster_id"); id != 0 && id != clusterID {
		result.Reason = "ambiguous_run"
		return result
	}
	content := strings.TrimSpace(stringValue(job.SubmitSpec, "submitted_content"))
	external := job.Source == JobSourceExternal && content == ""
	if content == "" && !external {
		result.Reason = "no_submitted_content"
		return result
	}
	reader, ok := s.appClusterProvider.(checkpointMetadataReader)
	if !ok || s.engineClient == nil || s.runtimeResolver == nil {
		result.Reason = "unsupported"
		return result
	}
	cluster := s.getClusterByID(ctx, clusterID)
	if cluster == nil || cluster.IsKubernetes() {
		result.Reason = "unsupported"
		return result
	}
	if !s.repo.uniqueMetadataRun(ctx, job, clusterID) {
		result.Reason = "ambiguous_run"
		return result
	}
	endpoint, err := s.runtimeResolver.ResolveEngineEndpoint(ctx, clusterID, nil)
	if err != nil || endpoint == nil || strings.EqualFold(endpoint.APIMode, "v1") {
		result.Reason = "unsupported"
		return result
	}
	overview, err := s.engineClient.GetJobCheckpointOverview(ctx, endpoint, job.EngineJobID)
	if err != nil || overview == nil {
		result.Reason = "overview_unavailable"
		if ctx.Err() != nil {
			result.Reason = "timeout"
		}
		return result
	}
	if overview.JobID != job.EngineJobID {
		result.Reason = "identity_mismatch"
		return result
	}
	counts := map[int]int{}
	for _, p := range overview.Pipelines {
		if p != nil {
			counts[p.PipelineID]++
		}
	}
	source := -1
	if q.source != nil {
		source = *q.source
	}
	config := clusterapp.RuntimeStorageCheckpointInspectJobConfig{Content: content, ContentFormat: normalizeSubmitFormat(stringValue(job.SubmitSpec, "submitted_format", "format"))}
	bytes := 0
	for _, p := range overview.Pipelines {
		if p == nil || q.pipeline > 0 && q.pipeline != p.PipelineID {
			continue
		}
		group := SourceMetadataPipeline{PipelineID: p.PipelineID, Sources: []SourceMetadata{}}
		ck := p.LatestCompleted
		if p.PipelineID <= 0 || counts[p.PipelineID] != 1 {
			group.Reason = "ambiguous_pipeline"
		} else if q.checkpoint > 0 && (ck == nil || ck.CheckpointID != q.checkpoint) {
			ck = nil
			records, historyErr := s.engineClient.GetJobCheckpointHistory(ctx, endpoint, job.EngineJobID, &q.pipeline, 1000, "COMPLETED")
			if historyErr != nil {
				group.Reason = "overview_unavailable"
			}
			for _, record := range records {
				if record == nil || record.PipelineID != q.pipeline || record.Checkpoint == nil || record.Checkpoint.CheckpointID != q.checkpoint {
					continue
				}
				if ck != nil {
					group.Reason = "ambiguous_checkpoint"
					break
				}
				ck = record.Checkpoint
			}
		}
		if group.Reason == "" {
			switch {
			case ctx.Err() != nil:
				group.Reason = "timeout"
			case ck == nil || ck.Status != "COMPLETED" || ck.CheckpointID <= 0 || ck.CompletedTimestamp <= 0:
				group.Reason = "no_checkpoint"
			case ck.CompletedTimestamp < job.StartedAt.UnixMilli() ||
				ck.TriggerTimestamp > 0 && (ck.TriggerTimestamp < job.StartedAt.UnixMilli() || ck.TriggerTimestamp > ck.CompletedTimestamp) ||
				job.FinishedAt != nil && ck.CompletedTimestamp > job.FinishedAt.UnixMilli():
				group.Reason = "ambiguous_run"
			case bytes >= 2<<20:
				group.Reason = "budget"
			default:
				key := sourceMetadataKey{
					actor:      actor,
					background: q.background,
					cluster:    clusterID,
					job:        job.ID,
					execution:  job.ExecutionID,
					engine:     job.EngineJobID,
					version:    cluster.Version + ":metadata-v1",
					started:    job.StartedAt.UnixMilli(),
					completed:  ck.CompletedTimestamp,
					checkpoint: ck.CheckpointID,
					pipeline:   p.PipelineID,
					source:     source,
					generation: job.AttachGeneration,
				}
				target := clusterapp.CheckpointMetadataTarget{
					EngineJobID:        key.engine,
					PipelineID:         key.pipeline,
					CheckpointID:       strconv.FormatInt(ck.CheckpointID, 10),
					CompletedTimestamp: key.completed,
					SourceIndex:        q.source,
					External:           external,
				}
				group = s.sourceMetadata.read(ctx, key, func() SourceMetadataPipeline {
					raw, reason := reader.ReadCheckpointMetadata(ctx, clusterID, target, config)
					return verifyMetadata(raw, target, reason)
				})
				group.CheckpointID = target.CheckpointID
				group.CompletedAt = time.UnixMilli(key.completed).UTC().Format(time.RFC3339Nano)
				encoded, _ := json.Marshal(group)
				bytes += len(encoded)
				if bytes > 2<<20 {
					group.Sources = nil
					group.Reason = "budget"
				}
			}
		}
		result.Pipelines = append(result.Pipelines, group)
	}
	if len(result.Pipelines) == 0 {
		result.Reason = "no_checkpoint"
	}
	return result
}

func (r *Repository) uniqueMetadataRun(ctx context.Context, job *JobInstance, clusterID uint) bool {
	var count int64
	err := r.db.WithContext(ctx).Model(&JobInstance{}).Where("engine_job_id = ? AND id <> ? AND (cluster_id = ? OR cluster_id = 0 OR cluster_id IS NULL)", job.EngineJobID, job.ID, clusterID).Count(&count).Error
	return err == nil && count == 0
}

var sourcePluginName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var unsafeSourceValue = regexp.MustCompile(`(?i)://|[\x00-\x1f]|(?:password|passwd|secret|token|access[_-]?key)\s*[:=]|\$\{`)

func verifyMetadata(raw *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult, target clusterapp.CheckpointMetadataTarget, reason string) SourceMetadataPipeline {
	result := SourceMetadataPipeline{PipelineID: target.PipelineID, Reason: reason, Sources: []SourceMetadata{}}
	if result.Reason != "" {
		return result
	}
	if raw == nil || raw.ErrorMessage != "" {
		result.Reason = "inspect_failed"
		return result
	}
	if len(raw.Sources) > 0 && raw.Sources[0]["sourceMetadata"] == nil {
		result.Reason = "unsupported"
		return result
	}
	for _, state := range []map[string]any{raw.PipelineState, raw.CompletedCheckpoint} {
		if state["jobId"] != target.EngineJobID || fmt.Sprint(state["pipelineId"]) != strconv.Itoa(target.PipelineID) || state["checkpointId"] != target.CheckpointID {
			result.Reason = "identity_mismatch"
			return result
		}
	}
	timestamp, _ := json.Marshal(raw.CompletedCheckpoint["completedTimestamp"])
	if string(timestamp) != strconv.FormatInt(target.CompletedTimestamp, 10) || raw.CompletedCheckpoint["restored"] == true {
		result.Reason = "identity_mismatch"
		return result
	}
	seen := map[int]bool{}
	for _, item := range raw.Sources {
		var source SourceMetadata
		encoded, err := json.Marshal(item["sourceMetadata"])
		if err != nil || json.Unmarshal(encoded, &source) != nil || !validSourceMetadata(&source, target) ||
			seen[source.Source.ConfigIndex] || item["actionName"] != source.Source.ActionName ||
			item["pluginName"] != source.Source.Plugin || fmt.Sprint(item["configIndex"]) != strconv.Itoa(source.Source.ConfigIndex) {
			result.Reason = "ambiguous_action"
			continue
		}
		seen[source.Source.ConfigIndex] = true
		result.Sources = append(result.Sources, source)
	}
	if result.Reason == "ambiguous_action" {
		result.Sources = nil
		return result
	}
	for _, item := range raw.UnsupportedSources {
		if item["code"] == "DECODE_FAILED" {
			result.Reason = "decode_failed"
		} else if item["code"] == "DESCRIPTOR_MISSING" {
			result.Reason = "unsupported"
		}
	}
	if len(result.Sources) == 0 && result.Reason == "" {
		result.Reason = "action_missing"
	}
	return result
}

func validSourceMetadata(m *SourceMetadata, t clusterapp.CheckpointMetadataTarget) bool {
	id := m.Source
	instant, err := time.Parse(time.RFC3339Nano, m.CompletedAt)
	if err != nil || instant.UnixMilli() != t.CompletedTimestamp || m.Origin != "checkpoint" ||
		m.EngineJobID != t.EngineJobID || m.CheckpointID != t.CheckpointID || m.PipelineID != t.PipelineID || m.Configured != nil {
		return false
	}
	if id.ConfigIndex < 0 || t.SourceIndex != nil && id.ConfigIndex != *t.SourceIndex ||
		!sourcePluginName.MatchString(id.Plugin) || id.ActionName != fmt.Sprintf("Source[%d]-%s", id.ConfigIndex, id.Plugin) {
		return false
	}
	switch m.Scope {
	case "assigned", "snapshotTracked", "tracked", "pending":
	default:
		return false
	}
	if m.KnownCount != len(m.Objects) ||
		m.Coverage == "complete" && (m.TotalCount == nil || *m.TotalCount != m.KnownCount || m.KnownCount == 0) ||
		m.Coverage != "complete" && m.TotalCount != nil {
		return false
	}
	for _, obj := range m.Objects {
		if obj.Kind != "table" && obj.Kind != "topic" || obj.FullName == "" || obj.Name == "" {
			return false
		}
	}
	for _, p := range m.Positions {
		for k := range p.Offset {
			switch k {
			case "file", "pos", "row", "event", "scn", "commit_scn", "lsn", "ts_sec", "change_lsn", "commit_lsn", "resolvedTs", "queueId":
			default:
				delete(p.Offset, k)
			}
		}
	}
	for i := range m.RelatedScopes {
		child := &m.RelatedScopes[i]
		if child.Source != m.Source || len(child.RelatedScopes) > 0 || !validSourceMetadata(child, t) {
			return false
		}
	}
	encoded, err := json.Marshal(m)
	return err == nil && !unsafeSourceValue.Match(encoded)
}
