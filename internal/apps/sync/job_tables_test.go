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
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func findJobTableRow(rows []JobTable, side JobTableSide, fullPath string, pipelineID *int) *JobTable {
	for i := range rows {
		row := &rows[i]
		if row.Side != side {
			continue
		}
		if effectiveJobTableFullPath(row) != fullPath {
			continue
		}
		if pipelineID != nil && row.PipelineID != *pipelineID {
			continue
		}
		return row
	}
	return nil
}

func TestExtractJobTablesMultiPipelineAndDynamicMetrics(t *testing.T) {
	job := &JobInstance{
		ID:        88,
		TaskID:    12,
		ClusterID: 0,
		SubmitSpec: JSONMap{
			"cluster_id": 7,
			"job_name":   "multi_pipe_cdc",
		},
		ResultPreview: JSONMap{
			"job_dag": JSONMap{
				"pipelineEdges": JSONMap{
					"1": []any{map[string]any{"inputVertexId": 1, "targetVertexId": 2}},
					"3": []any{map[string]any{"inputVertexId": 3, "targetVertexId": 4}},
				},
				"vertexInfoMap": map[string]any{
					"1": map[string]any{
						"vertexId":      1,
						"type":          "source",
						"vertexName":    "pipeline-1 [Source[0]-MySQL-CDC]",
						"connectorType": "MySQL-CDC",
						"tablePaths":    []string{"shop.public.orders", "Optional[default.default.default]"},
					},
					"2": map[string]any{
						"vertexId":      2,
						"type":          "sink",
						"vertexName":    "pipeline-1 [Sink[1]-StxPreview-MultiTableSink]",
						"connectorType": "StxPreview-MultiTableSink",
						"tablePaths":    []string{"dw.ods.orders_copy", "`analytics`.`events`"},
					},
					"3": map[string]any{
						"vertexId":   3,
						"type":       "source",
						"vertexName": "pipeline-3 [Source[0]-Postgres-CDC]",
						"tablePaths": []string{"crm.public.users"},
					},
					"4": map[string]any{
						"vertexId":   4,
						"type":       "sink",
						"vertexName": "pipeline-3 [Sink[0]-Doris-MultiTableSink]",
						"tablePaths": []string{"dw.ods.users_copy"},
					},
				},
			},
			"metrics": JSONMap{
				"TableSinkWriteCount": JSONMap{
					"Sink[1].dw.ods.orders_copy":               100,
					"Sink[1].Optional[dw.ods.dynamic_refunds]": 5,
					"dw.ods.users_copy":                        20,
				},
				"TableSourceReceivedCount": JSONMap{
					"Source[0].crm.public.users":         33,
					"Source[0].shop.public.ambig_source": 9,
				},
			},
		},
	}

	rows := ExtractJobTables(job)
	if len(rows) != 7 {
		t.Fatalf("expected 7 deduplicated job tables, got %d: %+v", len(rows), rows)
	}
	if findJobTableRow(rows, JobTableSideSource, "default.default.default", nil) != nil {
		t.Fatalf("expected default.default.default to be excluded: %+v", rows)
	}

	p1 := 1
	ordersSink := findJobTableRow(rows, JobTableSideSink, "dw.ods.orders_copy", &p1)
	if ordersSink == nil || ordersSink.DiscoverySource != JobTableDiscoveryBoth || ordersSink.Connector != "StxPreview" || ordersSink.DatabaseName != "dw" || ordersSink.SchemaName != "ods" || ordersSink.Name != "orders_copy" || ordersSink.ClusterID != 7 || ordersSink.TaskID != 12 {
		t.Fatalf("unexpected orders_copy row: %+v", ordersSink)
	}

	eventsSink := findJobTableRow(rows, JobTableSideSink, "analytics.events", &p1)
	if eventsSink == nil || eventsSink.DiscoverySource != JobTableDiscoveryDAG || eventsSink.DatabaseName != "analytics" || eventsSink.SchemaName != "" || eventsSink.Name != "events" {
		t.Fatalf("unexpected analytics.events row: %+v", eventsSink)
	}

	dynSink := findJobTableRow(rows, JobTableSideSink, "dw.ods.dynamic_refunds", &p1)
	if dynSink == nil || dynSink.DiscoverySource != JobTableDiscoveryMetrics || dynSink.Connector != "StxPreview" || dynSink.VertexKey != "Sink[1]" {
		t.Fatalf("unexpected dynamic_refunds row: %+v", dynSink)
	}

	p3 := 3
	usersSink := findJobTableRow(rows, JobTableSideSink, "dw.ods.users_copy", &p3)
	if usersSink == nil || usersSink.DiscoverySource != JobTableDiscoveryBoth || usersSink.Connector != "Doris" {
		t.Fatalf("unexpected unprefixed metric upgrade for users_copy: %+v", usersSink)
	}

	usersSource := findJobTableRow(rows, JobTableSideSource, "crm.public.users", &p3)
	if usersSource == nil || usersSource.DiscoverySource != JobTableDiscoveryBoth {
		t.Fatalf("expected pipeline-3 Source[0] crm.public.users to upgrade to both: %+v", usersSource)
	}
	if findJobTableRow(rows, JobTableSideSource, "crm.public.users", &p1) != nil {
		t.Fatalf("must not duplicate pipeline-3 vertexKey collision under pipeline-1: %+v", rows)
	}

	p0 := 0
	ambigSource := findJobTableRow(rows, JobTableSideSource, "shop.public.ambig_source", &p0)
	if ambigSource == nil || ambigSource.DiscoverySource != JobTableDiscoveryMetrics || ambigSource.VertexKey != "Source[0]" || ambigSource.Connector != "" {
		t.Fatalf("ambiguous Source[0] must keep pipeline_id=0 and empty connector: %+v", ambigSource)
	}
}

func TestJobTablesLifecycleSearchFilterDeleteAndPlan(t *testing.T) {
	service := newTestSyncService(t)
	db := service.repo.db
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}

	var tableWriteOps atomic.Int64
	if err := db.Callback().Create().Before("gorm:create").Register("test_count_job_table_create", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "sync_job_tables" {
			tableWriteOps.Add(1)
		}
	}); err != nil {
		t.Fatalf("register create callback: %v", err)
	}
	if err := db.Callback().Delete().Before("gorm:delete").Register("test_count_job_table_delete", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "sync_job_tables" {
			tableWriteOps.Add(1)
		}
	}); err != nil {
		t.Fatalf("register delete callback: %v", err)
	}

	stxTask := &Task{Name: "stx_task_alpha", NodeType: TaskNodeTypeFile, ClusterID: 12, ContentFormat: ContentFormatHOCON, CreatedBy: 1}
	if err := db.Create(stxTask).Error; err != nil {
		t.Fatal(err)
	}

	extJob := &JobInstance{
		TaskID:        0,
		ClusterID:     11,
		RunType:       RunTypeRun,
		Source:        JobSourceExternal,
		EngineJobID:   "ext-eng-9001",
		PlatformJobID: "ext-plat-9001",
		Status:        JobStatusRunning,
		CreatedBy:     1,
		SubmitSpec:    JSONMap{"job_name": "ext_sync_main", "cluster_id": 11},
		ResultPreview: JSONMap{
			"job_dag": JSONMap{
				"vertexInfoMap": []any{
					map[string]any{"vertexId": 1, "type": "source", "vertexName": "pipeline-1 [Source[0]-MySQL]", "tablePaths": []string{"src_db.orders_src"}},
					map[string]any{"vertexId": 2, "type": "sink", "vertexName": "pipeline-1 [Sink[0]-Doris-MultiTableSink]", "tablePaths": []string{"dw_db.ods_orders", "dw_db.ods_items"}},
				},
			},
		},
	}
	if err := db.Create(extJob).Error; err != nil {
		t.Fatal(err)
	}

	stxJob := &JobInstance{
		TaskID:        stxTask.ID,
		ClusterID:     12,
		RunType:       RunTypeRun,
		Source:        JobSourceSTX,
		EngineJobID:   "stx-eng-9002",
		PlatformJobID: "stx-plat-9002",
		Status:        JobStatusSuccess,
		CreatedBy:     1,
		SubmitSpec:    JSONMap{"job_name": "stx_job_beta", "cluster_id": 12},
		ResultPreview: JSONMap{
			"job_dag": JSONMap{
				"vertexInfoMap": []any{
					map[string]any{"vertexId": 1, "type": "source", "vertexName": "pipeline-1 [Source[0]-Postgres]", "tablePaths": []string{"crm_db.users"}},
					map[string]any{"vertexId": 2, "type": "sink", "vertexName": "pipeline-1 [Sink[0]-Doris]", "tablePaths": []string{"dw_db.dwd_users"}},
				},
			},
		},
	}
	if err := db.Create(stxJob).Error; err != nil {
		t.Fatal(err)
	}

	longTablePath := "longdb.longschema." + strings.Repeat("tbl_part_", 65)
	longJob := &JobInstance{
		TaskID:        stxTask.ID,
		ClusterID:     12,
		RunType:       RunTypeRun,
		Source:        JobSourceSTX,
		EngineJobID:   "stx-eng-9003",
		PlatformJobID: "stx-plat-9003",
		Status:        JobStatusFailed,
		CreatedBy:     1,
		SubmitSpec:    JSONMap{"job_name": "long_path_job", "cluster_id": 12},
		ResultPreview: JSONMap{
			"job_dag": JSONMap{
				"vertexInfoMap": []any{
					map[string]any{"vertexId": 2, "type": "sink", "vertexName": "pipeline-1 [Sink[0]-Doris]", "tablePaths": []string{longTablePath}},
				},
			},
		},
	}
	if err := db.Create(longJob).Error; err != nil {
		t.Fatal(err)
	}

	wildcardJob := &JobInstance{
		TaskID:        0,
		ClusterID:     11,
		RunType:       RunTypeRun,
		Source:        JobSourceExternal,
		EngineJobID:   "ext-eng-9004",
		PlatformJobID: "ext-plat-9004",
		Status:        JobStatusCanceled,
		CreatedBy:     1,
		SubmitSpec:    JSONMap{"job_name": "wildcard_job", "cluster_id": 11},
		ResultPreview: JSONMap{
			"job_dag": JSONMap{
				"vertexInfoMap": []any{
					map[string]any{"vertexId": 2, "type": "sink", "vertexName": "pipeline-1 [Sink[0]-Doris]", "tablePaths": []string{"my_db.pub%lic.user!_events", "my_db.pubXlic.other_events"}},
				},
			},
		},
	}
	if err := db.Create(wildcardJob).Error; err != nil {
		t.Fatal(err)
	}

	var longRows []JobTable
	if err := db.Where("job_instance_id = ?", longJob.ID).Find(&longRows).Error; err != nil {
		t.Fatal(err)
	}
	if len(longRows) != 1 || longRows[0].TablePath != "" || longRows[0].LongTablePath == nil || *longRows[0].LongTablePath != longTablePath {
		t.Fatalf("expected long table path overflow handling, got %+v", longRows)
	}

	extKeywordRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Keyword: "ODS_ORDERS", Page: 1, Size: 20}, JobListOptions{WithCounts: true})
	if err != nil || extKeywordRes.Total != 1 || len(extKeywordRes.Items) != 1 || extKeywordRes.Items[0].ID != extJob.ID || extKeywordRes.StatusCounts[JobStatusGroupRunning] != 1 {
		t.Fatalf("keyword search for external sink table failed: %+v err=%v", extKeywordRes, err)
	}

	extMultiRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Source: JobSourceExternal, Keyword: "ods", Page: 1, Size: 20}, JobListOptions{WithCounts: true})
	if err != nil || extMultiRes.Total != 1 || len(extMultiRes.Items) != 1 || extMultiRes.Items[0].ID != extJob.ID || extMultiRes.StatusCounts[JobStatusGroupRunning] != 1 {
		t.Fatalf("multi-table external job should not duplicate in results or counts: %+v err=%v", extMultiRes, err)
	}

	wrongSideRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{SinkTable: "orders_src", Page: 1, Size: 20}, JobListOptions{})
	if err != nil || wrongSideRes.Total != 0 {
		t.Fatalf("sink_table must not match source table: %+v err=%v", wrongSideRes, err)
	}

	sourceSideRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{SourceTable: "orders_src", Page: 1, Size: 20}, JobListOptions{})
	if err != nil || sourceSideRes.Total != 1 || sourceSideRes.Items[0].ID != extJob.ID {
		t.Fatalf("source_table filter failed: %+v err=%v", sourceSideRes, err)
	}

	comboRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Keyword: "ext_sync_main", SinkTable: "ods_items", Page: 1, Size: 20}, JobListOptions{})
	if err != nil || comboRes.Total != 1 || comboRes.Items[0].ID != extJob.ID {
		t.Fatalf("combined keyword + sink_table failed: %+v err=%v", comboRes, err)
	}

	mismatchRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Keyword: "ext_sync_main", SinkTable: "dwd_users", Page: 1, Size: 20}, JobListOptions{})
	if err != nil || mismatchRes.Total != 0 {
		t.Fatalf("expected 0 when sink_table belongs to another job: %+v err=%v", mismatchRes, err)
	}

	longRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{SinkTable: "tbl_part_tbl_part", Page: 1, Size: 20}, JobListOptions{})
	if err != nil || longRes.Total != 1 || longRes.Items[0].ID != longJob.ID {
		t.Fatalf("long_table_path filter failed: %+v err=%v", longRes, err)
	}

	wildcardRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{SinkTable: "pub%lic.user!_events", Page: 1, Size: 20}, JobListOptions{})
	if err != nil || wildcardRes.Total != 1 || wildcardRes.Items[0].ID != wildcardJob.ID {
		t.Fatalf("wildcard escaping filter failed: %+v err=%v", wildcardRes, err)
	}

	tableWriteOps.Store(0)
	samePreview := JSONMap{
		"job_dag": extJob.ResultPreview["job_dag"],
	}
	if err := service.repo.UpdateJobStatus(ctx, extJob.ID, []JobStatus{JobStatusRunning}, map[string]any{
		"result_preview": samePreview,
	}); err != nil {
		t.Fatalf("UpdateJobStatus same tables failed: %v", err)
	}
	if ops := tableWriteOps.Load(); ops != 0 {
		t.Fatalf("expected 0 writes to sync_job_tables when tables unchanged, got %d", ops)
	}

	expandedPreview := JSONMap{
		"job_dag": extJob.ResultPreview["job_dag"],
		"metrics": JSONMap{
			"TableSinkWriteCount": JSONMap{
				"Sink[0].dw_db.ods_refunds": 12,
			},
		},
	}
	if err := service.repo.UpdateJobStatus(ctx, extJob.ID, []JobStatus{JobStatusRunning}, map[string]any{
		"result_preview": expandedPreview,
	}); err != nil {
		t.Fatalf("UpdateJobStatus with dynamic table failed: %v", err)
	}
	if ops := tableWriteOps.Load(); ops == 0 {
		t.Fatal("expected write to sync_job_tables when new table added")
	}
	dynamicRes, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Keyword: "ods_refunds", Page: 1, Size: 20}, JobListOptions{})
	if err != nil || dynamicRes.Total != 1 || dynamicRes.Items[0].ID != extJob.ID {
		t.Fatalf("expected newly discovered table to be searchable: %+v err=%v", dynamicRes, err)
	}

	zeroClusterJob := &JobInstance{
		TaskID:        stxTask.ID,
		ClusterID:     0,
		RunType:       RunTypeRun,
		Source:        JobSourceSTX,
		EngineJobID:   "stx-eng-9005",
		PlatformJobID: "stx-plat-9005",
		Status:        JobStatusSuccess,
		CreatedBy:     1,
		SubmitSpec:    JSONMap{"job_name": "backfill_dim_job", "cluster_id": 12, "job_mode": "BATCH"},
		ResultPreview: JSONMap{
			"job_dag": JSONMap{
				"vertexInfoMap": []any{
					map[string]any{"vertexId": 2, "type": "sink", "vertexName": "pipeline-1 [Sink[0]-Doris]", "tablePaths": []string{"dw_db.backfill_tbl"}},
				},
			},
		},
	}
	if err := db.Create(zeroClusterJob).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&JobInstance{}).Where("id = ?", zeroClusterJob.ID).UpdateColumns(map[string]any{"cluster_id": 0, "job_mode": ""}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&JobTable{}).Where("job_instance_id = ?", zeroClusterJob.ID).UpdateColumn("cluster_id", 0).Error; err != nil {
		t.Fatal(err)
	}
	updatedDims, err := service.repo.BackfillJobDimensions(ctx, 100)
	if err != nil || updatedDims == 0 {
		t.Fatalf("BackfillJobDimensions failed: updated=%d err=%v", updatedDims, err)
	}
	var syncedClusterID uint
	if err := db.Model(&JobTable{}).Select("cluster_id").Where("job_instance_id = ?", zeroClusterJob.ID).Take(&syncedClusterID).Error; err != nil || syncedClusterID != 12 {
		t.Fatalf("expected cluster_id=12 propagated to sync_job_tables, got %d err=%v", syncedClusterID, err)
	}

	gin.SetMode(gin.TestMode)
	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true})
		c.Next()
	})
	router.GET("/api/v1/sync/jobs", handler.ListJobs)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sync/jobs?keyword=ods_refunds&sink_table=ods_items&source_table=orders_src", nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("ListJobs handler returned %d: %s", resp.Code, resp.Body.String())
	}
	var apiResp struct {
		Data JobListData `json:"data"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &apiResp); err != nil {
		t.Fatalf("decode handler response: %v", err)
	}
	if apiResp.Data.Total != 1 || len(apiResp.Data.Items) != 1 || apiResp.Data.Items[0].ID != extJob.ID {
		t.Fatalf("unexpected ListJobs API response: %+v", apiResp)
	}

	if db.Dialector.Name() == "sqlite" {
		planGlobal := explainSQLiteQueryPlan(t, db, "SELECT job_instance_id FROM sync_job_tables WHERE side IN ('sink', 'source') AND table_path <> '' AND LOWER(table_path) LIKE LOWER(?) ESCAPE '!'", "%ods%")
		if !strings.Contains(planGlobal, "idx_sync_job_tables_side_path_job") {
			t.Fatalf("global table query did not use idx_sync_job_tables_side_path_job:\n%s", planGlobal)
		}

		planCluster := explainSQLiteQueryPlan(t, db, "SELECT job_instance_id FROM sync_job_tables WHERE cluster_id = ? AND side IN ('sink', 'source') AND table_path <> '' AND LOWER(table_path) LIKE LOWER(?) ESCAPE '!'", 11, "%ods%")
		if !strings.Contains(planCluster, "idx_sync_job_tables_cluster_side_path") {
			t.Fatalf("cluster table query did not use idx_sync_job_tables_cluster_side_path:\n%s", planCluster)
		}
	}

	if err := db.AutoMigrate(&EngineEvent{}); err != nil {
		t.Fatal(err)
	}
	deletedIDs := []uint{extJob.ID}
	if err := service.repo.DeleteJobInstancesCascade(ctx, []*JobInstance{extJob}, extJob.CreatedAt); err != nil {
		t.Fatalf("DeleteJobInstancesCascade failed: %v", err)
	}
	var remainingDeleted int64
	if err := db.Model(&JobTable{}).Where("job_instance_id IN ?", deletedIDs).Count(&remainingDeleted).Error; err != nil || remainingDeleted != 0 {
		t.Fatalf("expected 0 job tables after cascade delete, got %d err=%v", remainingDeleted, err)
	}
	var remainingStx int64
	if err := db.Model(&JobTable{}).Where("job_instance_id = ?", stxJob.ID).Count(&remainingStx).Error; err != nil || remainingStx != 2 {
		t.Fatalf("unrelated job tables should remain intact (want 2), got %d err=%v", remainingStx, err)
	}
	_ = fmt.Sprintf("verified %d job table rows remain for stx job", remainingStx)
}
