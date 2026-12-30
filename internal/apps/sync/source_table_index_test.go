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
	"fmt"
	"strings"
	"testing"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/stretchr/testify/require"
)

func sourceIndexJob(t *testing.T, s *Service, engine string) *JobInstance {
	t.Helper()
	started := time.Now().Add(-10 * time.Second).UTC().Truncate(time.Millisecond)
	job := &JobInstance{
		TaskID: 7, CreatedBy: 42, ClusterID: 11, RunType: RunTypeRun, Status: JobStatusRunning,
		EngineJobID: engine, ExecutionID: "execution-" + engine, StartedAt: &started,
		SubmitSpec: JSONMap{"submitted_content": `source { MySQL-CDC { format="compatible_debezium_json", table-pattern="app.*" } }`},
	}
	require.NoError(t, s.repo.CreateJobInstance(context.Background(), job))
	return job
}

func indexedSource(index int, names ...string) SourceMetadata {
	n := len(names)
	m := SourceMetadata{Source: SourceIdentity{ConfigIndex: index, Plugin: "MySQL-CDC", ActionName: fmt.Sprintf("Source[%d]-MySQL-CDC", index)}, Origin: "catalog", Scope: "selected", Coverage: "complete", KnownCount: n, TotalCount: &n}
	for _, name := range names {
		m.Objects = append(m.Objects, SourceObject{Kind: "table", Name: name, Database: "app", FullName: "app." + name, Schema: SourceObjectSchema{Columns: []SourceColumn{{Name: "private_column"}}}})
	}
	return m
}

func sourcePlanFixture(metadata ...SourceMetadata) *ConfigToolWebUIDAGResponse {
	vertices := make(map[string]ConfigToolWebUIDAGVertexInfo)
	for i, m := range metadata {
		vertices[fmt.Sprint(i)] = ConfigToolWebUIDAGVertexInfo{Type: "source", ConnectorType: m.Source.ActionName, SourceMetadata: &m, TablePaths: []string{"default.default.default"}}
	}
	return &ConfigToolWebUIDAGResponse{JobDag: ConfigToolWebUIJobDAG{VertexInfoMap: vertices}}
}

func sourceIndexRows(t *testing.T, s *Service, job *JobInstance) []JobTable {
	t.Helper()
	var rows []JobTable
	require.NoError(t, s.repo.db.Where("job_instance_id = ?", job.ID).Order("id ASC").Find(&rows).Error)
	return rows
}

func checkJobMatches(t *testing.T, s *Service, user uint64, filter JobFilter, expected ...uint) {
	t.Helper()
	filter.Page, filter.Size = 1, 50
	list, err := s.ListJobsWithOptions(context.Background(), executionapp.Actor{UserID: user}, &filter, JobListOptions{WithCounts: true})
	require.NoError(t, err)
	require.EqualValues(t, len(expected), list.Total)
	var ids []uint
	for _, item := range list.Items {
		ids = append(ids, item.ID)
	}
	require.ElementsMatch(t, expected, ids)
}

func sourceCKFixture(job *JobInstance, index int, partial bool, names ...string) *sourceTableUpdate {
	m := indexedSource(index, names...)
	if partial {
		m.Coverage, m.TotalCount = "partial", nil
	}
	m.PipelineID, m.CheckpointID, m.EngineJobID = index+1, "100", job.EngineJobID
	m.CompletedAt = job.StartedAt.Add(3 * time.Second).UTC().Format(time.RFC3339Nano)
	m.Scope, m.Origin = "assigned", "checkpoint"
	update := &sourceTableUpdate{job: job}
	update.add(&m, JobTableDiscoveryCheckpoint)
	return update
}

func TestSourceTableIndexLifecycle(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	job := sourceIndexJob(t, s, "9007199254740993")
	other := sourceIndexJob(t, s, "9007199254740994")
	m := indexedSource(0, "cdc_meta_orders", "only_selected")
	m.Configured = &SourceConfiguration{TableNames: []string{"unknown_table"}, TablePattern: "app.*"}
	plan := planTableUpdate(job, sourcePlanFixture(m, indexedSource(1, "second_source")))
	require.True(t, s.saveSourceTables(ctx, plan))
	before := sourceIndexRows(t, s, job)
	require.Len(t, before, 3)
	require.Equal(t, JobTableDiscoveryPlan, before[0].DiscoverySource)
	require.True(t, s.saveSourceTables(ctx, plan))
	require.Equal(t, before, sourceIndexRows(t, s, job))
	for _, term := range []string{"cdc_meta_orders", "APP.CDC_META_ORDERS"} {
		for _, filter := range []JobFilter{{Keyword: term}, {SourceTable: term}, {Keyword: term, TaskID: job.TaskID}, {SourceTable: term, ClusterID: job.ClusterID}} {
			checkJobMatches(t, s, 42, filter, job.ID)
			checkJobMatches(t, s, 43, filter)
		}
		checkJobMatches(t, s, 42, JobFilter{SinkTable: term})
	}
	for _, term := range []string{"private_column", "unknown_table", "app.*", "default.default.default"} {
		checkJobMatches(t, s, 42, JobFilter{Keyword: term})
	}
	require.Empty(t, sourceIndexRows(t, s, other))
	preview := JSONMap{"job_dag": JSONMap{"vertexInfoMap": []any{
		JSONMap{"type": "source", "vertexName": "Source[0]-MySQL-CDC", "tablePaths": []string{"default.default.default"}},
		JSONMap{"type": "sink", "vertexName": "Sink[0]-Doris", "tablePaths": []string{"dw.sink_orders"}},
	}}}
	require.NoError(t, s.repo.UpdateJobSyncMetadata(ctx, job.ID, map[string]any{"result_preview": preview}))
	require.Len(t, sourceIndexRows(t, s, job), 4)
	checkJobMatches(t, s, 42, JobFilter{SinkTable: "sink_orders", SourceTable: "cdc_meta_orders"}, job.ID)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "sink_orders"})
	partial := sourceCKFixture(job, 0, true, "cdc_meta_orders", "observed")
	require.True(t, s.saveSourceTables(ctx, partial))
	require.Len(t, sourceIndexRows(t, s, job), 5)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "only_selected"}, job.ID)
	complete := sourceCKFixture(job, 0, false, "cdc_meta_orders", "late_arrival")
	require.True(t, s.saveSourceTables(ctx, complete))
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "only_selected"})
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "second_source"}, job.ID)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "observed"}, job.ID)
	rows := sourceIndexRows(t, s, job)
	require.Len(t, rows, 5)
	require.Equal(t, JobTableDiscoveryCheckpoint, findJobTableRow(rows, JobTableSideSource, "app.cdc_meta_orders", nil).DiscoverySource)
	require.True(t, s.saveSourceTables(ctx, complete))
	require.Equal(t, rows, sourceIndexRows(t, s, job))
	require.NoError(t, s.repo.UpdateJobStatus(ctx, job.ID, []JobStatus{JobStatusRunning}, map[string]any{"result_preview": JSONMap{}, "status": JobStatusSuccess}))
	require.Len(t, sourceIndexRows(t, s, job), 4)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "late_arrival"}, job.ID)
	require.NoError(t, s.repo.db.AutoMigrate(&EngineEvent{}))
	result, err := s.DeleteJobsForActor(ctx, executionapp.Actor{UserID: 42}, []uint{job.ID})
	require.NoError(t, err)
	require.Equal(t, []uint{job.ID}, result.Deleted)
	s.saveSourceTables(ctx, complete)
	require.NoError(t, SyncJobTablesWithDB(s.repo.db, job.ID, rows))
	require.Empty(t, sourceIndexRows(t, s, job))
}

func TestSourceTableIndexDollarInResolvedNames(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	job := sourceIndexJob(t, s, "1002")
	m := indexedSource(0, "orders$2026")
	m.Configured = &SourceConfiguration{TablePattern: "app.orders.*$"}
	for _, update := range []*sourceTableUpdate{
		planTableUpdate(job, sourcePlanFixture(m)),
		sourceCKFixture(job, 0, false, "orders$2026"),
	} {
		require.Len(t, update.rows, 1)
		require.True(t, s.saveSourceTables(ctx, update))
		rows := sourceIndexRows(t, s, job)
		require.Len(t, rows, 1)
		require.Equal(t, update.rows[0].DiscoverySource, rows[0].DiscoverySource)
		for _, term := range []string{"orders$2026", "app.orders$2026"} {
			checkJobMatches(t, s, 42, JobFilter{Keyword: term}, job.ID)
			checkJobMatches(t, s, 42, JobFilter{SourceTable: term}, job.ID)
			checkJobMatches(t, s, 42, JobFilter{SinkTable: term})
		}
	}
}

func TestSourceTableIndexRejectsUnprovenIdentities(t *testing.T) {
	s := newTestSyncService(t)
	job := sourceIndexJob(t, s, "1001")
	for _, bad := range []string{"\nname", "${topic}", "app.${table}", "app.orders.*$", "default.default.default", "db.*", "db.(one|two)", "db.a[0-9]", "password=bad", "https://example.invalid/key", "db..lost", "default", "db.******"} {
		m := indexedSource(0, "temp")
		m.Objects[0].FullName, m.Objects[0].Name = bad, bad
		require.Empty(t, planTableUpdate(job, sourcePlanFixture(m)).rows)
	}
	for _, mutate := range []func(*SourceMetadata){
		func(m *SourceMetadata) { m.Origin = "configuration" },
		func(m *SourceMetadata) { m.Objects[0].Kind = "topic" },
		func(m *SourceMetadata) { m.Source.ActionName = "Source[1]-MySQL-CDC" },
		func(m *SourceMetadata) { m.Source.Plugin = "Kafka"; m.Source.ActionName = "Source[0]-Kafka" },
		func(m *SourceMetadata) { m.Scope = "configured" },
		func(m *SourceMetadata) { m.Coverage = "unknown" },
		func(m *SourceMetadata) { m.KnownCount = 0 },
		func(m *SourceMetadata) { m.Objects[0].Name = "other" },
	} {
		m := indexedSource(0, "orders")
		mutate(&m)
		require.Empty(t, planTableUpdate(job, sourcePlanFixture(m)).rows)
	}
	u := sourceCKFixture(job, 0, false, "verified")
	ctx := context.Background()
	require.NoError(t, s.repo.db.Model(&JobInstance{}).Where("id = ?", job.ID).Update("execution_id", "changed").Error)
	s.saveSourceTables(ctx, u)
	require.Empty(t, sourceIndexRows(t, s, job))
	require.NoError(t, s.repo.db.Model(&JobInstance{}).Where("id = ?", job.ID).Update("execution_id", job.ExecutionID).Error)
	sourceIndexJob(t, s, job.EngineJobID)
	s.saveSourceTables(ctx, u)
	require.Empty(t, sourceIndexRows(t, s, job))
}

func TestSourceTableIndexBudgetAndLongPath(t *testing.T) {
	s := newTestSyncService(t)
	job := sourceIndexJob(t, s, "1003")
	ctx := context.Background()
	long := strings.Repeat("实体", 270) + "尾部"
	m := indexedSource(0, long)
	require.True(t, s.saveSourceTables(ctx, planTableUpdate(job, sourcePlanFixture(m))))
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "app." + long}, job.ID)
	checkJobMatches(t, s, 42, JobFilter{Keyword: "尾部"}, job.ID)
	var names []string
	for i := 0; i < maxJobTablesPerJob+5; i++ {
		names = append(names, fmt.Sprintf("t_%04d", i))
	}
	lots := sourceCKFixture(job, 0, false, names...)
	require.True(t, s.saveSourceTables(ctx, lots))
	engine := ExtractJobTablesFromParts(job.ID, job.TaskID, job.ClusterID, nil, JSONMap{"TableSinkWriteCount": JSONMap{"Sink[0].dw.out": 10}})
	require.NoError(t, SyncJobTablesWithDB(s.repo.db, job.ID, engine))
	rows := sourceIndexRows(t, s, job)
	require.Len(t, rows, maxJobTablesPerJob)
	require.NotNil(t, findJobTableRow(rows, JobTableSideSink, "dw.out", nil))
	require.Nil(t, findJobTableRow(rows, JobTableSideSource, "app.t_1999", nil))
	require.True(t, s.saveSourceTables(ctx, lots))
	require.Equal(t, rows, sourceIndexRows(t, s, job))
}

type gatedSourcePlan struct {
	*stubConfigToolClient
	entered chan string
	release chan struct{}
}

func (g *gatedSourcePlan) InspectWebUIDAG(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolContentRequest) (*ConfigToolWebUIDAGResponse, error) {
	g.entered <- req.Content
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-g.release:
		return g.webuiResp, nil
	}
}

func TestSourceTableIndexSubmitAndReadNeverWaitForCatalog(t *testing.T) {
	s := newTestSyncService(t)
	engine := &outcomeEngineClient{}
	s.engineClient = engine
	s.runtimeResolver = staticRuntimeResolver{endpoint: &EngineEndpoint{BaseURL: "http://engine"}}
	s.configToolResolver = &stubConfigToolResolver{endpoint: "http://proxy"}
	gate := &gatedSourcePlan{stubConfigToolClient: &stubConfigToolClient{webuiResp: sourcePlanFixture(indexedSource(0, "orders"))}, entered: make(chan string, 2), release: make(chan struct{})}
	s.configToolClient = gate
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.runSourceTableIndexer(ctx, 50*time.Millisecond) }()
	defer func() { cancel(); <-done }()
	job, err := s.submitTaskInstanceWithPayload(ctx, &Task{ID: 1, ClusterID: 11, Mode: TaskModeStreaming}, 42, RunTypeRun, "12345", false, nil, []byte(`source { MySQL-CDC { format="compatible_debezium_json", table-pattern="app.*" } }`), "hocon", "sample", nil)
	require.NoError(t, err)
	select {
	case content := <-gate.entered:
		require.Contains(t, content, "table-pattern")
	case <-time.After(2 * time.Second):
		t.Fatal("no source index work after submission")
	}
	checkJobMatches(t, s, 42, JobFilter{Keyword: "orders"})
	_, err = s.GetJobForActor(ctx, executionapp.Actor{UserID: 42}, job.ID, false)
	require.NoError(t, err)
	close(gate.release)
	require.Eventually(t, func() bool { return len(sourceIndexRows(t, s, job)) == 1 }, 2*time.Second, 10*time.Millisecond)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "app.orders"}, job.ID)
}

func TestSourceTableIndexExistingJobsAndRetry(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	job := sourceIndexJob(t, s, "9007199254740993")
	plan := &stubConfigToolClient{webuiResp: sourcePlanFixture(indexedSource(0, "added_later"))}
	s.configToolClient = plan
	s.configToolResolver = &stubConfigToolResolver{endpoint: "http://proxy"}
	backend := &metadataBackend{calls: make(chan clusterapp.CheckpointMetadataTarget, 4), stubEngineClient: &stubEngineClient{}, overview: &EngineCheckpointOverview{JobID: job.EngineJobID}}
	s.appClusterProvider, s.runtimeResolver, s.engineClient = backend, backend, backend
	worker := sourceTableIndexer{service: s, retries: make(map[uint]sourceIndexRetry)}
	worker.scan(ctx, &worker.activeCursor, false, 4)
	require.Empty(t, sourceIndexRows(t, s, job))
	require.Nil(t, plan.lastWebUIReq)
	require.Equal(t, 15*time.Second, worker.retries[job.ID].delay)
	backend.overview.Pipelines = []*EngineCheckpointPipeline{{PipelineID: 1, LatestCompleted: &EngineCheckpoint{Status: "COMPLETED", CheckpointID: 91, CompletedTimestamp: job.StartedAt.Add(time.Second).UnixMilli()}}}
	worker.scan(ctx, &worker.activeCursor, false, 4)
	require.Empty(t, backend.calls)
	delete(worker.retries, job.ID)
	worker.scan(ctx, &worker.activeCursor, false, 4)
	require.Len(t, backend.calls, 1)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "orders"}, job.ID)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "added_later"})
	require.Nil(t, plan.lastWebUIReq)
	require.Equal(t, JobTableDiscoveryCheckpoint, sourceIndexRows(t, s, job)[0].DiscoverySource)
	require.NoError(t, s.repo.UpdateJobStatus(ctx, job.ID, []JobStatus{JobStatusRunning}, map[string]any{"status": JobStatusSuccess, "finished_at": time.Now().UTC()}))
	ids, err := s.repo.sourceIndexCandidates(ctx, s.reconcileOwner(), 0, true)
	require.NoError(t, err)
	require.Equal(t, []uint{job.ID}, ids)
	require.NoError(t, s.repo.db.Model(&JobInstance{}).Where("id = ?", job.ID).Update("finished_at", time.Now().UTC().Add(-25*time.Hour)).Error)
	ids, err = s.repo.sourceIndexCandidates(ctx, s.reconcileOwner(), 0, true)
	require.NoError(t, err)
	require.Empty(t, ids)
}

type gatedCheckpointIndex struct {
	*metadataBackend
	entered chan struct{}
	release chan struct{}
}

func (g *gatedCheckpointIndex) ReadCheckpointMetadata(_ context.Context, _ uint, t clusterapp.CheckpointMetadataTarget, _ clusterapp.RuntimeStorageCheckpointInspectJobConfig) (*clusterapp.RuntimeStorageCheckpointSourceStateInspectResult, string) {
	g.entered <- struct{}{}
	<-g.release
	return metadataFixture(t), ""
}

func TestSourceTableIndexHungCheckpointAndRecovery(t *testing.T) {
	s := newTestSyncService(t)
	job := sourceIndexJob(t, s, "12345678")
	backend := &metadataBackend{calls: make(chan clusterapp.CheckpointMetadataTarget, 2), stubEngineClient: &stubEngineClient{}, overview: &EngineCheckpointOverview{JobID: job.EngineJobID, Pipelines: []*EngineCheckpointPipeline{{PipelineID: 1, LatestCompleted: &EngineCheckpoint{Status: "COMPLETED", CheckpointID: 4, CompletedTimestamp: job.StartedAt.Add(time.Second).UnixMilli()}}}}}
	gate := &gatedCheckpointIndex{metadataBackend: backend, entered: make(chan struct{}, 2), release: make(chan struct{})}
	s.appClusterProvider, s.runtimeResolver, s.engineClient = gate, backend, backend
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		if gate.release != nil {
			close(gate.release)
		}
	}()
	done := make(chan struct{})
	go func() { defer close(done); s.refreshSourceTables(ctx, job, false) }()
	select {
	case <-gate.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("checkpoint not started")
	}
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "orders"})
	_, err := s.GetJobForActor(ctx, executionapp.Actor{UserID: 42}, job.ID, false)
	require.NoError(t, err)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancellation waited on checkpoint")
	}
	require.Empty(t, sourceIndexRows(t, s, job))
	s.appClusterProvider = backend
	manual := s.jobSourceMetadata(context.Background(), executionapp.Actor{UserID: 42}, job, metadataQuery{})
	require.Len(t, manual.Pipelines[0].Sources, 1)
	require.Empty(t, sourceIndexRows(t, s, job))
	backend.overview.Pipelines[0].LatestCompleted.CheckpointID++
	require.False(t, s.refreshSourceTables(context.Background(), job, false))
	require.Len(t, backend.calls, 1)
	close(gate.release)
	require.Eventually(t, func() bool {
		s.sourceMetadata.mu.Lock()
		defer s.sourceMetadata.mu.Unlock()
		return len(s.sourceMetadata.active) == 0
	}, time.Second, 5*time.Millisecond)
	gate.release = nil
	s.refreshSourceTables(context.Background(), job, false)
	require.Len(t, backend.calls, 2)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "orders"}, job.ID)
}

func TestSourceTableIndexPreservesRuntimeEvidence(t *testing.T) {
	s := newTestSyncService(t)
	job := sourceIndexJob(t, s, "777")
	ctx := context.Background()
	ck := sourceCKFixture(job, 0, false, "confirmed")
	require.True(t, s.saveSourceTables(ctx, ck))
	latePlan := planTableUpdate(job, sourcePlanFixture(indexedSource(0, "created_later")))
	s.saveSourceTables(ctx, latePlan)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "created_later"})
	dag := JSONMap{"vertexInfoMap": []any{
		JSONMap{"type": "source", "vertexName": "Source[0]-MySQL-CDC", "tablePaths": []string{"app.confirmed", "app.*", "${table}", "default.default.default"}},
		JSONMap{"type": "source", "vertexName": "Source[1]-Kafka", "tablePaths": []string{"private_topic"}},
		JSONMap{"type": "sink", "vertexName": "Sink[0]-Doris", "tablePaths": []string{"dw.target"}},
	}}
	engine := ExtractJobTablesFromParts(job.ID, job.TaskID, job.ClusterID, dag, JSONMap{"TableSourceReceivedCount": JSONMap{"Source[1].private_topic": 1}})
	require.Len(t, engine, 2)
	require.NoError(t, SyncJobTablesWithDB(s.repo.db, job.ID, engine))
	rows := sourceIndexRows(t, s, job)
	require.Len(t, rows, 2)
	require.Equal(t, JobTableDiscoveryCheckpoint, findJobTableRow(rows, JobTableSideSource, "app.confirmed", nil).DiscoverySource)
	require.NoError(t, SyncJobTablesWithDB(s.repo.db, job.ID, nil))
	require.Len(t, sourceIndexRows(t, s, job), 1)
	checkJobMatches(t, s, 42, JobFilter{SourceTable: "confirmed"}, job.ID)
	checkJobMatches(t, s, 42, JobFilter{Keyword: "private_topic"})
	checkJobMatches(t, s, 42, JobFilter{SinkTable: "dw.target"})
}

func TestSourceTableIndexLegacyProxyAndStalePlan(t *testing.T) {
	s := newTestSyncService(t)
	job := sourceIndexJob(t, s, "12345")
	plan := &stubConfigToolClient{webuiResp: newPlanDAGWebUIResponse()}
	s.configToolClient = plan
	s.configToolResolver = &stubConfigToolResolver{endpoint: "http://proxy"}
	ctx := context.Background()
	require.False(t, s.refreshSourceTables(ctx, job, true))
	require.NotNil(t, plan.lastWebUIReq)
	require.Empty(t, sourceIndexRows(t, s, job))
	plan.lastWebUIReq = nil
	plan.webuiResp = sourcePlanFixture(indexedSource(0, "created_later"))
	started := time.Now().UTC().Add(-2 * time.Minute)
	job.StartedAt = &started
	require.False(t, s.refreshSourceTables(ctx, job, true))
	require.Nil(t, plan.lastWebUIReq)
	require.Empty(t, sourceIndexRows(t, s, job))
	job.SubmitSpec["submitted_content"] = "source { Kafka {} }"
	require.False(t, sourceIndexEligible(job))
	job.SubmitSpec["submitted_content"] = "source { Jdbc {} }"
	job.ResultPreview = JSONMap{"job_dag": JSONMap{"vertexInfoMap": []any{JSONMap{"type": "source", "vertexName": "Source[0]-Jdbc", "tablePaths": []string{"default.default.default"}}}}}
	require.True(t, sourceIndexEligible(job))
	job.Source = JobSourceExternal
	require.False(t, sourceIndexEligible(job))
}

func TestSourceTableIndexScanBudgetAndClusterOwnership(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	var first uint
	for i := 0; i < 6; i++ {
		job := sourceIndexJob(t, s, fmt.Sprint(100+i))
		if i == 0 {
			first = job.ID
		}
	}
	worker := sourceTableIndexer{service: s, retries: make(map[uint]sourceIndexRetry)}
	worker.scan(ctx, &worker.activeCursor, false, 4)
	require.Len(t, worker.retries, 4)
	require.NotContains(t, worker.retries, first)
	worker.scan(ctx, &worker.activeCursor, false, 4)
	require.Len(t, worker.retries, 6)
	require.Contains(t, worker.retries, first)
	ok, err := s.repo.AcquireClusterReconcileLease(ctx, 11, "other-server", time.Minute, time.Now().UTC())
	require.NoError(t, err)
	require.True(t, ok)
	ids, err := s.repo.sourceIndexCandidates(ctx, s.reconcileOwner(), 0, false)
	require.NoError(t, err)
	require.Empty(t, ids)
	ids, err = s.repo.sourceIndexCandidates(ctx, "other-server", 0, false)
	require.NoError(t, err)
	require.Len(t, ids, 6)
}
