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
	"reflect"
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

func jobDag(names ...string) JSONMap {
	vertices := make([]interface{}, 0, len(names))
	for _, name := range names {
		vertices = append(vertices, map[string]interface{}{"vertexName": name})
	}
	return JSONMap{"job_dag": map[string]interface{}{"vertexInfoMap": vertices}}
}

func TestParseJobPluginsFromVertexNames(t *testing.T) {
	sources, sinks := parseJobPlugins(&JobInstance{ResultPreview: jobDag(
		"pipeline-1 [Source[0]-MySQL-CDC]",
		"pipeline-1 [Transform[0]-Sql]",
		"pipeline-1 [Sink[0]-Doris-MultiTableSink]",
		"pipeline-2 [Sink[1]-Doris]",
		"pipeline-2 [Sink[2]-Console]",
	)})
	if !reflect.DeepEqual(sources, []string{"MySQL-CDC"}) || !reflect.DeepEqual(sinks, []string{"Doris", "Console"}) {
		t.Fatalf("sources %v sinks %v", sources, sinks)
	}
	if s, k := parseJobPlugins(&JobInstance{}); s != nil || k != nil {
		t.Fatalf("empty dag = %v %v", s, k)
	}
	mapDag := JSONMap{"job_dag": JSONMap{"vertexInfoMap": map[string]any{
		"source": map[string]any{"vertexName": "pipeline [Source[0]-Kafka]"},
		"sink":   map[string]any{"vertexName": "pipeline [Sink[0]-Doris]"},
	}}}
	sources, sinks = parseJobPlugins(&JobInstance{ResultPreview: mapDag})
	if !reflect.DeepEqual(sources, []string{"Kafka"}) || !reflect.DeepEqual(sinks, []string{"Doris"}) {
		t.Fatalf("map sources %v sinks %v", sources, sinks)
	}
}

func TestJobRunCalendarBucketsByDisplayDay(t *testing.T) {
	service := newTestSyncService(t)
	db := service.repo.db
	previous := timex.DisplayTimezone()
	if err := timex.SetDisplayTimezone("Asia/Shanghai"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = timex.SetDisplayTimezone(previous) })
	now := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	at := func(v time.Time) *time.Time { return &v }
	jobs := []*JobInstance{
		{TaskID: 1, RunType: RunTypeRun, Status: JobStatusSuccess, StartedAt: at(time.Date(2026, 11, 15, 2, 0, 0, 0, time.UTC)), SubmitSpec: JSONMap{"cluster_id": uint(1)}},
		{TaskID: 1, RunType: RunTypeRun, Status: JobStatusFailed, StartedAt: at(time.Date(2026, 11, 15, 3, 0, 0, 0, time.UTC)), SubmitSpec: JSONMap{"cluster_id": uint(1)}},
		{TaskID: 1, RunType: RunTypeRun, Status: JobStatusSuccess, StartedAt: at(time.Date(2026, 11, 9, 16, 30, 0, 0, time.UTC)), SubmitSpec: JSONMap{"cluster_id": uint(2)}},
		{TaskID: 1, RunType: RunTypePreview, Status: JobStatusSuccess, StartedAt: at(time.Date(2026, 11, 15, 3, 0, 0, 0, time.UTC))},
	}
	for _, job := range jobs {
		if err := db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
	}
	cal, err := service.JobRunCalendar(context.Background(), 0, 2, now)
	if err != nil {
		t.Fatalf("calendar: %v", err)
	}
	if cal.EndDate != "2026-11-15" || len(cal.Runs) != 2 {
		t.Fatalf("calendar = %+v", cal)
	}
	if cal.Runs[1][6] != 2 || cal.Failed[1][6] != 1 || cal.Runs[1][1] != 1 || cal.Runs[1][0] != 0 || cal.Runs[0][1] != 0 {
		t.Fatalf("runs = %v failed = %v", cal.Runs, cal.Failed)
	}
	scoped, err := service.JobRunCalendar(context.Background(), 2, 2, now)
	if err != nil || scoped.Runs[1][6] != 0 || scoped.Runs[1][1] != 1 {
		t.Fatalf("cluster 2 calendar = %+v %v", scoped, err)
	}
}

func TestJobAnnotationsAndDescribe(t *testing.T) {
	service := newTestSyncService(t)
	_, privateTask := seedJobListFixture(t, service)
	db := service.repo.db
	if err := db.AutoMigrate(&EngineEvent{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	start := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	if err := db.Model(&JobInstance{}).Where("status IN ?", []JobStatus{JobStatusFailed, JobStatusFailing}).
		Update("finished_at", start.Add(2*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	recover := &JobInstance{TaskID: privateTask.ID, RunType: RunTypeRecover, Status: JobStatusRunning, StartedAt: ptrTime(start.Add(3 * time.Hour))}
	if err := db.Create(recover).Error; err != nil {
		t.Fatal(err)
	}
	jobID := recover.ID
	viewableJobID := uint(2)
	tombstoneExtID := uint(777)
	tombstonePrivateID := uint(778)
	missingJobID := uint(999)
	tombstones := []*JobTombstone{
		{JobInstanceID: tombstoneExtID, ClusterID: 1, EngineJobID: "ext-777", JobName: "ext-finance-sync", DeletedAt: start},
		{JobInstanceID: tombstonePrivateID, ClusterID: 1, EngineJobID: "priv-778", JobName: "", DeletedAt: start},
	}
	for _, tombstone := range tombstones {
		if err := db.Create(tombstone).Error; err != nil {
			t.Fatal(err)
		}
	}
	schemaEvents := []*EngineEvent{
		{ClusterID: 1, EventType: "SCHEMA_CHANGE_ADD_COLUMN", EventTimeMs: start.Add(4 * time.Hour).UnixMilli(),
			JobInstanceID: &jobID, DedupeKey: "k1", ReceivedAt: start},
		{ClusterID: 1, EventType: "SCHEMA_CHANGE_ADD_COLUMN", EventTimeMs: start.Add(5 * time.Hour).UnixMilli(),
			JobInstanceID: &viewableJobID, DedupeKey: "k2", ReceivedAt: start},
		{ClusterID: 1, EventType: "SCHEMA_CHANGE_ADD_COLUMN", EventTimeMs: start.Add(6 * time.Hour).UnixMilli(),
			JobInstanceID: &tombstoneExtID, DedupeKey: "k3", ReceivedAt: start},
		{ClusterID: 1, EventType: "SCHEMA_CHANGE_ADD_COLUMN", EventTimeMs: start.Add(7 * time.Hour).UnixMilli(),
			JobInstanceID: &tombstonePrivateID, DedupeKey: "k4", ReceivedAt: start},
		{ClusterID: 1, EventType: "SCHEMA_CHANGE_ADD_COLUMN", EventTimeMs: start.Add(8 * time.Hour).UnixMilli(),
			JobInstanceID: &missingJobID, DedupeKey: "k5", ReceivedAt: start},
	}
	for _, event := range schemaEvents {
		if err := db.Create(event).Error; err != nil {
			t.Fatal(err)
		}
	}
	other := executionapp.Actor{UserID: 2}
	items, err := service.JobAnnotationsBetween(ctx, other, 0, start, end)
	if err != nil {
		t.Fatalf("annotations: %v", err)
	}
	kinds := map[string]int{}
	schemaTitles := map[uint]JobAnnotation{}
	for _, item := range items {
		kinds[item.Kind]++
		if item.Kind == "job_recovered" && (item.Viewable || item.Title != "无权查看的作业") {
			t.Fatalf("recover of a private task must be redacted for user 2: %+v", item)
		}
		if item.Kind == "job_failed" && item.TaskID == privateTask.ID && (item.Viewable || item.Title != "无权查看的作业") {
			t.Fatalf("failed private task must be redacted for user 2: %+v", item)
		}
		if item.Kind == "job_failed" && item.TaskID != privateTask.ID && (!item.Viewable || item.Title != "orders-cdc") {
			t.Fatalf("failed public task must keep name: %+v", item)
		}
		if item.Kind == "schema_change" {
			schemaTitles[item.JobID] = item
		}
	}
	if privateItem, ok := schemaTitles[jobID]; !ok || privateItem.Title != "SCHEMA_CHANGE_ADD_COLUMN" || privateItem.Viewable {
		t.Fatalf("private schema event must not expose job name or cleaned placeholder: %+v", privateItem)
	}
	if viewableItem, ok := schemaTitles[viewableJobID]; !ok || viewableItem.Title != "SCHEMA_CHANGE_ADD_COLUMN · orders-cdc" || !viewableItem.Viewable {
		t.Fatalf("viewable schema event = %+v", viewableItem)
	}
	if tombstoneExtItem, ok := schemaTitles[tombstoneExtID]; !ok || tombstoneExtItem.Title != "SCHEMA_CHANGE_ADD_COLUMN · ext-finance-sync" || tombstoneExtItem.Viewable {
		t.Fatalf("tombstone external schema event = %+v", tombstoneExtItem)
	}
	if tombstonePrivateItem, ok := schemaTitles[tombstonePrivateID]; !ok || tombstonePrivateItem.Title != "SCHEMA_CHANGE_ADD_COLUMN · 已清理作业" || tombstonePrivateItem.Viewable {
		t.Fatalf("tombstone private schema event = %+v", tombstonePrivateItem)
	}
	if missingItem, ok := schemaTitles[missingJobID]; !ok || missingItem.Title != "SCHEMA_CHANGE_ADD_COLUMN · 已清理作业" || missingItem.Viewable {
		t.Fatalf("missing schema event = %+v", missingItem)
	}
	if kinds["job_failed"] != 2 || kinds["job_recovered"] != 1 || kinds["schema_change"] != 5 {
		t.Fatalf("annotation kinds = %v", kinds)
	}

	briefs, err := service.DescribeJobsForDashboard(ctx, other, []uint{2, jobID, tombstoneExtID, tombstonePrivateID, 999})
	if err != nil {
		t.Fatalf("describe: %v", err)
	}
	if len(briefs) != 4 || !briefs[2].Viewable || briefs[2].Name != "orders-cdc" || briefs[2].ClusterID != 1 {
		t.Fatalf("viewable brief = %+v", briefs)
	}
	if briefs[jobID].Viewable || briefs[jobID].Name != "无权查看的作业" {
		t.Fatalf("private brief must redact name = %+v", briefs[jobID])
	}
	if briefs[tombstoneExtID].Viewable || !briefs[tombstoneExtID].Tombstoned || briefs[tombstoneExtID].Name != "ext-finance-sync" {
		t.Fatalf("tombstone external brief = %+v", briefs[tombstoneExtID])
	}
	if briefs[tombstonePrivateID].Viewable || !briefs[tombstonePrivateID].Tombstoned || briefs[tombstonePrivateID].Name != "已清理作业" {
		t.Fatalf("tombstone private brief = %+v", briefs[tombstonePrivateID])
	}
}

func ptrTime(v time.Time) *time.Time { return &v }
