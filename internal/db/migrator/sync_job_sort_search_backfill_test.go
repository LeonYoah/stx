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
package migrator

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"gorm.io/gorm"
)

func openTestSQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := db.OpenDB(config.DatabaseConfig{
		Enabled:    true,
		Type:       db.DatabaseTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "backfill_test.db"),
		LogLevel:   "silent",
	})
	if err != nil {
		t.Fatalf("open sqlite db failed: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return database
}

func TestBackfillSyncJobSortAndSearchColumns_LegacyMigrationAndIdempotency(t *testing.T) {
	database := openTestSQLiteDB(t)
	if err := database.AutoMigrate(&syncapp.JobInstance{}, &syncapp.JobTable{}, &SchemaFlag{}); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}

	base := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	end10s := base.Add(10 * time.Second)
	earlyEnd := base.Add(-5 * time.Second)
	updatedLater := base.Add(20 * time.Second)

	jobs := []*syncapp.JobInstance{
		{
			TaskID:        1,
			RunType:       syncapp.RunTypeRun,
			Status:        syncapp.JobStatusRunning,
			StartedAt:     &base,
			CreatedAt:     base.Add(-time.Minute),
			UpdatedAt:     updatedLater,
			SubmitSpec:    syncapp.JSONMap{"job_name": "Running_Job"},
			ResultPreview: syncapp.JSONMap{"metrics": syncapp.JSONMap{"SourceReceivedCount": "100", "SinkWriteCount": 0, "SourceReceivedQPS": "20", "SinkWriteQPS": 12}},
		},
		{
			TaskID:        1,
			RunType:       syncapp.RunTypeRun,
			Status:        syncapp.JobStatusRunning,
			CreatedAt:     base.Add(2 * time.Minute),
			UpdatedAt:     updatedLater,
			SubmitSpec:    syncapp.JSONMap{},
			ResultPreview: syncapp.JSONMap{"job_name": "PreviewFallback_Job", "metrics": syncapp.JSONMap{"TableSourceReceivedCount": syncapp.JSONMap{"a": 5, "b": 7}, "TableSinkCommittedCount": syncapp.JSONMap{"a": 9}, "TableSourceReceivedQPS": syncapp.JSONMap{"a": 3}, "TableSinkWriteQPS": syncapp.JSONMap{"a": 4}}},
		},
		{
			TaskID:        1,
			RunType:       syncapp.RunTypeRun,
			Status:        syncapp.JobStatusSuccess,
			StartedAt:     &base,
			FinishedAt:    &end10s,
			CreatedAt:     base.Add(-time.Minute),
			UpdatedAt:     updatedLater,
			SubmitSpec:    syncapp.JSONMap{"job_name": "Finished_Avg"},
			ResultPreview: syncapp.JSONMap{"metrics": syncapp.JSONMap{"SourceReceivedCount": 100, "SinkWriteCount": 25, "SinkWriteQPS": 999}},
		},
		{
			TaskID:        1,
			RunType:       syncapp.RunTypeRun,
			Status:        syncapp.JobStatusSuccess,
			StartedAt:     &base,
			FinishedAt:    &earlyEnd,
			CreatedAt:     base.Add(-time.Minute),
			UpdatedAt:     updatedLater,
			SubmitSpec:    syncapp.JSONMap{"job_name": "ClockSkew_Avg"},
			ResultPreview: syncapp.JSONMap{"metrics": syncapp.JSONMap{"SourceReceivedCount": 200, "SinkCommittedCount": 40}},
		},
		{
			TaskID:        0,
			Source:        syncapp.JobSourceExternal,
			RunType:       syncapp.RunTypeExternal,
			Status:        syncapp.JobStatusFailed,
			StartedAt:     &base,
			CreatedAt:     base,
			UpdatedAt:     updatedLater,
			SubmitSpec:    syncapp.JSONMap{"job_name": "Ext%Wild_100!"},
			ResultPreview: nil,
		},
		{
			TaskID:     1,
			RunType:    syncapp.RunTypeRun,
			Status:     syncapp.JobStatusRunning,
			StartedAt:  &base,
			CreatedAt:  base,
			UpdatedAt:  updatedLater,
			SubmitSpec: syncapp.JSONMap{"job_name": strings.Repeat("x", 300)},
		},
	}
	for _, job := range jobs {
		if err := database.Create(job).Error; err != nil {
			t.Fatalf("create job failed: %v", err)
		}
	}

	if err := database.Exec(
		"UPDATE sync_job_instances SET job_name = NULL, sort_started_at = NULL, read_total = NULL, write_total = NULL, read_rate = NULL, write_rate = NULL, updated_at = ?",
		updatedLater,
	).Error; err != nil {
		t.Fatalf("simulate legacy rows failed: %v", err)
	}
	if err := database.Exec(
		"UPDATE sync_job_instances SET result_preview = ? WHERE id = ?",
		"{malformed-json",
		jobs[5].ID,
	).Error; err != nil {
		t.Fatalf("inject malformed json failed: %v", err)
	}

	updatedCount, err := backfillPendingSyncJobSortAndSearchColumns(database, 2)
	if err != nil {
		t.Fatalf("batched backfill failed: %v", err)
	}
	if updatedCount != len(jobs) {
		t.Fatalf("updated = %d, want %d", updatedCount, len(jobs))
	}

	load := func(id uint) syncapp.JobInstance {
		t.Helper()
		var got syncapp.JobInstance
		if err := database.First(&got, id).Error; err != nil {
			t.Fatalf("load job %d failed: %v", id, err)
		}
		return got
	}

	checkFloat := func(label string, got *float64, want float64) {
		t.Helper()
		if got == nil || math.Abs(*got-want) > 1e-6 {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}

	r0 := load(jobs[0].ID)
	if r0.JobName != "Running_Job" || r0.SortStartedAt == nil || !r0.SortStartedAt.Equal(base) {
		t.Fatalf("job 0 header mismatch: %+v", r0)
	}
	checkFloat("job0 read_total", r0.ReadTotal, 100)
	checkFloat("job0 write_total", r0.WriteTotal, 0)
	checkFloat("job0 read_rate", r0.ReadRate, 20)
	checkFloat("job0 write_rate", r0.WriteRate, 12)
	if !r0.UpdatedAt.Equal(updatedLater) {
		t.Fatalf("job0 updated_at altered: got %v want %v", r0.UpdatedAt, updatedLater)
	}

	r1 := load(jobs[1].ID)
	if r1.JobName != "PreviewFallback_Job" || r1.SortStartedAt == nil || !r1.SortStartedAt.Equal(base.Add(2*time.Minute)) {
		t.Fatalf("job 1 header mismatch: %+v", r1)
	}
	checkFloat("job1 read_total", r1.ReadTotal, 12)
	checkFloat("job1 write_total", r1.WriteTotal, 9)
	checkFloat("job1 read_rate", r1.ReadRate, 3)
	checkFloat("job1 write_rate", r1.WriteRate, 4)

	r2 := load(jobs[2].ID)
	if r2.JobName != "Finished_Avg" {
		t.Fatalf("job 2 name = %q", r2.JobName)
	}
	checkFloat("job2 read_rate", r2.ReadRate, 10)
	checkFloat("job2 write_rate", r2.WriteRate, 2.5)

	r3 := load(jobs[3].ID)
	checkFloat("job3 read_rate", r3.ReadRate, 10)
	checkFloat("job3 write_rate", r3.WriteRate, 2)
	if !r3.UpdatedAt.Equal(updatedLater) {
		t.Fatalf("job3 updated_at altered: got %v want %v", r3.UpdatedAt, updatedLater)
	}

	r4 := load(jobs[4].ID)
	if r4.JobName != "Ext%Wild_100!" || r4.ReadTotal != nil || r4.WriteTotal != nil || r4.ReadRate != nil || r4.WriteRate != nil {
		t.Fatalf("external job 4 mismatch: %+v", r4)
	}

	var r5 syncapp.JobInstance
	if err := database.Select("id", "job_name", "long_job_name", "sort_started_at", "read_total", "write_total", "read_rate", "write_rate", "updated_at").First(&r5, jobs[5].ID).Error; err != nil {
		t.Fatalf("load job 5 derived columns failed: %v", err)
	}
	if r5.LongJobName == nil || *r5.LongJobName != strings.Repeat("x", 300) || r5.SortStartedAt == nil || !r5.SortStartedAt.Equal(base) || r5.ReadTotal != nil || r5.WriteRate != nil {
		t.Fatalf("malformed json / long name job 5 mismatch: %+v", r5)
	}

	again, err := backfillPendingSyncJobSortAndSearchColumns(database, 2)
	if err != nil || again != 0 {
		t.Fatalf("second batched backfill = (%d, %v), want (0, nil)", again, err)
	}
}

func TestBackfillSyncJobSortAndSearchColumns_ResumeAndIndexes(t *testing.T) {
	database := openTestSQLiteDB(t)
	if err := MigrateWithDB(database, db.DatabaseTypeSQLite); err != nil {
		t.Fatalf("initial MigrateWithDB failed: %v", err)
	}

	for _, idx := range []string{
		"idx_sync_jobs_sort_started_id",
		"idx_sync_jobs_task_sort_started_id",
		"idx_sync_jobs_status_sort_started_id",
		"idx_sync_jobs_cluster_sort_started_id",
		"idx_sync_jobs_read_total_id",
		"idx_sync_jobs_write_total_id",
		"idx_sync_jobs_read_rate_id",
		"idx_sync_jobs_write_rate_id",
		"idx_sync_jobs_source_job_name_id",
	} {
		if !database.Migrator().HasIndex(&syncapp.JobInstance{}, idx) {
			t.Fatalf("missing composite index %s", idx)
		}
	}

	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	first := &syncapp.JobInstance{TaskID: 1, RunType: syncapp.RunTypeRun, Status: syncapp.JobStatusRunning, StartedAt: &base, SubmitSpec: syncapp.JSONMap{"job_name": "First"}}
	second := &syncapp.JobInstance{TaskID: 0, Source: syncapp.JobSourceExternal, RunType: syncapp.RunTypeExternal, Status: syncapp.JobStatusRunning, StartedAt: &base, SubmitSpec: syncapp.JSONMap{"job_name": "Second_Ext"}}
	if err := database.Create(first).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(second).Error; err != nil {
		t.Fatal(err)
	}

	if err := database.Where("name = ?", syncJobSortSearchBackfillMigrationName).Delete(&SchemaFlag{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Exec("UPDATE sync_job_instances SET job_name = '', sort_started_at = NULL WHERE id = ?", second.ID).Error; err != nil {
		t.Fatal(err)
	}

	if err := MigrateWithDB(database, db.DatabaseTypeSQLite); err != nil {
		t.Fatalf("resume MigrateWithDB failed: %v", err)
	}
	var gotSecond syncapp.JobInstance
	if err := database.First(&gotSecond, second.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotSecond.JobName != "Second_Ext" || gotSecond.SortStartedAt == nil || !gotSecond.SortStartedAt.Equal(base) {
		t.Fatalf("resumed row not backfilled: %+v", gotSecond)
	}
	applied, err := schemaMigrationApplied(database, syncJobSortSearchBackfillMigrationName)
	if err != nil || !applied {
		t.Fatalf("migration flag not recorded: applied=%v err=%v", applied, err)
	}
}
