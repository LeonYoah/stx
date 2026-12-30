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
	"github.com/stretchr/testify/require"
)

func TestSourceMetadataQuery(t *testing.T) {
	for _, invalid := range []string{"pipeline_id=0", "source_index=-1", "checkpoint_id=1", "pipeline_id=1&pipeline_id=2", "path=bad", "pluginJars=x", "source_index=", "checkpoint_id=9223372036854775808&pipeline_id=1"} {
		_, ok := parseMetadataQuery(invalid)
		require.False(t, ok, invalid)
	}
	q, ok := parseMetadataQuery("pipeline_id=9&checkpoint_id=9007199254740993&source_index=0")
	require.True(t, ok)
	require.Equal(t, 9, q.pipeline)
	require.Equal(t, int64(9007199254740993), q.checkpoint)
	require.Zero(t, *q.source)
}

func metadataFixture(t clusterapp.CheckpointMetadataTarget) *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult {
	state := func() map[string]any {
		return map[string]any{"jobId": t.EngineJobID, "pipelineId": float64(t.PipelineID), "checkpointId": t.CheckpointID, "completedTimestamp": float64(t.CompletedTimestamp)}
	}
	source := SourceMetadata{Source: SourceIdentity{ConfigIndex: 0, Plugin: "MySQL-CDC", ActionName: "Source[0]-MySQL-CDC"}, Origin: "checkpoint", EngineJobID: t.EngineJobID, PipelineID: t.PipelineID, CheckpointID: t.CheckpointID, CompletedAt: time.UnixMilli(t.CompletedTimestamp).UTC().Format(time.RFC3339Nano), Scope: "assigned", Coverage: "partial", KnownCount: 1, Objects: []SourceObject{{Kind: "table", Name: "orders", FullName: "app.orders", Schema: SourceObjectSchema{Coverage: "unknown"}}}, Positions: []SourcePosition{{Offset: map[string]string{"pos": "13", "credentials": "hidden"}}}}
	return &clusterapp.RuntimeStorageCheckpointSourceStateInspectResult{PipelineState: state(), CompletedCheckpoint: state(), Sources: []map[string]any{{"actionName": source.Source.ActionName, "pluginName": source.Source.Plugin, "configIndex": 0, "sourceMetadata": source, "options": "hidden"}}}
}

func TestSourceMetadataIdentityAndRedaction(t *testing.T) {
	target := clusterapp.CheckpointMetadataTarget{EngineJobID: "9007199254740993", PipelineID: 1, CheckpointID: "91", CompletedTimestamp: 1770000000123}
	got := verifyMetadata(metadataFixture(target), target, "")
	require.Empty(t, got.Reason)
	require.Len(t, got.Sources, 1)
	require.Nil(t, got.Sources[0].TotalCount)
	body, _ := json.Marshal(got)
	require.NotContains(t, string(body), "hidden")
	require.Contains(t, string(body), `"pos":"13"`)
	for _, mutate := range []func(*clusterapp.RuntimeStorageCheckpointSourceStateInspectResult){
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			m.PipelineState["jobId"] = "9007199254740992"
		},
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			m.CompletedCheckpoint["pipelineId"] = 2
		},
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			m.CompletedCheckpoint["checkpointId"] = "99"
		},
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			m.CompletedCheckpoint["completedTimestamp"] = 1770000000124
		},
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			m.CompletedCheckpoint["restored"] = true
		},
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			m.Sources[0]["actionName"] = "Source[1]-MySQL-CDC"
		},
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			m.Sources = append(m.Sources, m.Sources[0])
		},
		func(m *clusterapp.RuntimeStorageCheckpointSourceStateInspectResult) {
			delete(m.Sources[0], "sourceMetadata")
		},
	} {
		raw := metadataFixture(target)
		mutate(raw)
		result := verifyMetadata(raw, target, "")
		require.NotEmpty(t, result.Reason)
		require.Empty(t, result.Sources)
	}
}

func TestSourceMetadataCacheAndHungWorker(t *testing.T) {
	require.Equal(t, "inspect_failed", loadMetadataSafely(2, func() SourceMetadataPipeline { panic("private failure") }).Reason)
	store := &sourceMetadataStore{}
	key := sourceMetadataKey{actor: executionapp.Actor{UserID: 14}, cluster: 1, execution: "first", checkpoint: 3, pipeline: 1}
	ctx := context.Background()
	load := func() SourceMetadataPipeline { return SourceMetadataPipeline{CheckpointID: "3"} }
	require.Equal(t, "3", store.read(ctx, key, load).CheckpointID)
	require.Equal(t, "3", store.read(ctx, key, func() SourceMetadataPipeline { panic("duplicate read") }).CheckpointID)
	key.actor.UserID++
	require.Equal(t, "unavailable", store.read(ctx, key, func() SourceMetadataPipeline { return SourceMetadataPipeline{Reason: "unavailable"} }).Reason)
	stop := make(chan struct{})
	defer close(stop)
	hang := func() SourceMetadataPipeline { <-stop; return SourceMetadataPipeline{Reason: "timeout"} }
	for _, execution := range []string{"second", "second", "third"} {
		key.execution = execution
		short, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
		require.Equal(t, "timeout", store.read(short, key, hang).Reason)
		cancel()
	}
	key.execution = "fourth"
	require.Equal(t, "busy", store.read(ctx, key, load).Reason)
	key.cluster = 2
	require.Equal(t, "3", store.read(ctx, key, load).CheckpointID)
}

type metadataBackend struct {
	ApplicationClusterProvider
	*stubEngineClient
	calls    chan clusterapp.CheckpointMetadataTarget
	overview *EngineCheckpointOverview
}

func (b *metadataBackend) Get(context.Context, uint) (*clusterapp.Cluster, error) {
	return &clusterapp.Cluster{Version: "3.0.0"}, nil
}
func (b *metadataBackend) ResolveEngineEndpoint(context.Context, uint, JSONMap) (*EngineEndpoint, error) {
	return &EngineEndpoint{APIMode: "v2"}, nil
}
func (b *metadataBackend) GetJobCheckpointOverview(context.Context, *EngineEndpoint, string) (*EngineCheckpointOverview, error) {
	return b.overview, nil
}
func (b *metadataBackend) ReadCheckpointMetadata(_ context.Context, _ uint, target clusterapp.CheckpointMetadataTarget, config clusterapp.RuntimeStorageCheckpointInspectJobConfig) (*clusterapp.RuntimeStorageCheckpointSourceStateInspectResult, string) {
	if !strings.Contains(config.Content, "MySQL-CDC") {
		return nil, "no_submitted_content"
	}
	b.calls <- target
	return metadataFixture(target), ""
}
func TestSourceMetadataRunSelection(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	started := time.UnixMilli(1770000000000)
	job := &JobInstance{EngineJobID: "9007199254740993", ExecutionID: "first", CreatedBy: 7, StartedAt: &started, ClusterID: 4, SubmitSpec: JSONMap{"submitted_content": "source { MySQL-CDC {} }"}}
	require.NoError(t, s.repo.CreateJobInstance(ctx, job))
	actor := executionapp.Actor{UserID: 7}
	_, err := s.getJobInstanceForActor(ctx, executionapp.Actor{UserID: 8}, job.ID)
	require.ErrorIs(t, err, ErrJobInstanceNotFound)
	backend := &metadataBackend{calls: make(chan clusterapp.CheckpointMetadataTarget, 5), stubEngineClient: &stubEngineClient{}, overview: &EngineCheckpointOverview{JobID: job.EngineJobID, Pipelines: []*EngineCheckpointPipeline{
		{PipelineID: 1, LatestCompleted: &EngineCheckpoint{CheckpointID: 4, Status: "COMPLETED", CompletedTimestamp: 1770000001111}},
		{PipelineID: 2, LatestCompleted: &EngineCheckpoint{CheckpointID: 5, Status: "FAILED", CompletedTimestamp: 1770000002222}},
		{PipelineID: 3, LatestCompleted: &EngineCheckpoint{CheckpointID: 6, Status: "COMPLETED", CompletedTimestamp: 1769999999999}},
	}}}
	s.appClusterProvider = backend
	s.runtimeResolver = backend
	s.engineClient = backend
	result := s.jobSourceMetadata(ctx, actor, job, metadataQuery{})
	require.Empty(t, result.Reason)
	require.Len(t, result.Pipelines, 3)
	require.Len(t, result.Pipelines[0].Sources, 1)
	require.Equal(t, "no_checkpoint", result.Pipelines[1].Reason)
	require.Equal(t, "ambiguous_run", result.Pipelines[2].Reason)
	require.Len(t, backend.calls, 1)
	require.NoError(t, s.repo.CreateJobInstance(ctx, &JobInstance{ClusterID: 4, ExecutionID: "other", EngineJobID: job.EngineJobID}))
	require.Equal(t, "ambiguous_run", s.jobSourceMetadata(ctx, actor, job, metadataQuery{}).Reason)
	require.Len(t, backend.calls, 1)
}
