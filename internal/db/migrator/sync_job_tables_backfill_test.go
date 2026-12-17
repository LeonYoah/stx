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
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"gorm.io/gorm"
)

func openBackfillTestDBs(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	dbs := map[string]*gorm.DB{
		db.DatabaseTypeSQLite: openTestSQLiteDB(t),
	}

	if portStr := os.Getenv("TEST_POSTGRES_PORT"); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil {
			t.Fatalf("invalid TEST_POSTGRES_PORT=%q: %v", portStr, err)
		}
		host := os.Getenv("TEST_POSTGRES_HOST")
		if host == "" {
			host = "127.0.0.1"
		}
		user := os.Getenv("TEST_POSTGRES_USER")
		if user == "" {
			user = "stx"
		}
		password := os.Getenv("TEST_POSTGRES_PASSWORD")
		if password == "" {
			password = "stx_password_2026"
		}
		dbName := os.Getenv("TEST_POSTGRES_DB")
		if dbName == "" {
			dbName = "stx"
		}
		pgDB, openErr := db.OpenDB(config.DatabaseConfig{
			Enabled:  true,
			Type:     db.DatabaseTypePostgres,
			Host:     host,
			Port:     port,
			Username: user,
			Password: password,
			Database: dbName,
			LogLevel: "silent",
		})
		if openErr != nil {
			t.Fatalf("open test postgres: %v", openErr)
		}
		sqlDB, err := pgDB.DB()
		if err != nil {
			t.Fatalf("postgres sqlDB: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := sqlDB.PingContext(ctx); err != nil {
			t.Fatalf("ping test postgres: %v", err)
		}
		dbs[db.DatabaseTypePostgres] = pgDB
	}

	if portStr := os.Getenv("TEST_MYSQL_PORT"); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil {
			t.Fatalf("invalid TEST_MYSQL_PORT=%q: %v", portStr, err)
		}
		host := os.Getenv("TEST_MYSQL_HOST")
		if host == "" {
			host = "127.0.0.1"
		}
		user := os.Getenv("TEST_MYSQL_USER")
		if user == "" {
			user = "root"
		}
		password := os.Getenv("TEST_MYSQL_PASSWORD")
		if password == "" {
			password = "root"
		}
		dbName := os.Getenv("TEST_MYSQL_DB")
		if dbName == "" {
			dbName = "stx_test"
		}
		mysqlDB, openErr := db.OpenDB(config.DatabaseConfig{
			Enabled:  true,
			Type:     db.DatabaseTypeMySQL,
			Host:     host,
			Port:     port,
			Username: user,
			Password: password,
			Database: dbName,
			LogLevel: "silent",
		})
		if openErr != nil {
			t.Fatalf("open test mysql: %v", openErr)
		}
		sqlDB, err := mysqlDB.DB()
		if err != nil {
			t.Fatalf("mysql sqlDB: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := sqlDB.PingContext(ctx); err != nil {
			t.Fatalf("ping test mysql: %v", err)
		}
		dbs[db.DatabaseTypeMySQL] = mysqlDB
	}

	return dbs
}

func TestMigrateBackfillsSyncJobTablesAndIdempotency(t *testing.T) {
	dbs := openBackfillTestDBs(t)

	for dbType, database := range dbs {
		t.Run(fmt.Sprintf("Backfill_%s", dbType), func(t *testing.T) {
			if dbType != db.DatabaseTypeSQLite {
				_ = database.Migrator().DropTable(&syncapp.JobTable{}, &syncapp.JobInstance{}, &SchemaFlag{})
			}
			if err := database.AutoMigrate(&syncapp.JobInstance{}, &SchemaFlag{}); err != nil {
				t.Fatalf("legacy auto migrate failed: %v", err)
			}

			stxJob := &syncapp.JobInstance{
				TaskID:        21,
				ClusterID:     5,
				RunType:       syncapp.RunTypeRun,
				Source:        syncapp.JobSourceSTX,
				EngineJobID:   "bf-stx-1",
				PlatformJobID: "bf-plat-1",
				Status:        syncapp.JobStatusSuccess,
				CreatedBy:     1,
				SubmitSpec:    syncapp.JSONMap{"job_name": "bf_stx_job", "cluster_id": 5},
				ResultPreview: syncapp.JSONMap{
					"job_dag": syncapp.JSONMap{
						"vertexInfoMap": []any{
							map[string]any{"vertexId": 1, "type": "source", "vertexName": "pipeline-1 [Source[0]-MySQL]", "tablePaths": []string{"shop.orders"}},
							map[string]any{"vertexId": 2, "type": "sink", "vertexName": "pipeline-1 [Sink[0]-Doris-MultiTableSink]", "tablePaths": []string{"dw.ods_orders", "dw.ods_items"}},
						},
					},
					"metrics": syncapp.JSONMap{
						"TableSinkWriteCount": map[string]any{
							"Sink[0].dw.ods_orders":  50,
							"Sink[0].dw.ods_refunds": 10,
						},
					},
				},
			}
			extJob := &syncapp.JobInstance{
				TaskID:        0,
				ClusterID:     9,
				RunType:       syncapp.RunTypeRun,
				Source:        syncapp.JobSourceExternal,
				EngineJobID:   "bf-ext-2",
				PlatformJobID: "bf-plat-2",
				Status:        syncapp.JobStatusRunning,
				CreatedBy:     1,
				SubmitSpec:    syncapp.JSONMap{"job_name": "bf_ext_job", "cluster_id": 9},
				ResultPreview: syncapp.JSONMap{
					"job_dag": syncapp.JSONMap{
						"vertexInfoMap": map[string]any{
							"10": map[string]any{"vertexId": 10, "type": "sink", "vertexName": "pipeline-2 [Sink[0]-Doris]", "tablePaths": []string{"analytics.ext_target"}},
						},
					},
				},
			}
			nilJob := &syncapp.JobInstance{
				TaskID:        22,
				ClusterID:     5,
				RunType:       syncapp.RunTypeRun,
				Source:        syncapp.JobSourceSTX,
				EngineJobID:   "bf-nil-3",
				PlatformJobID: "bf-plat-3",
				Status:        syncapp.JobStatusCanceled,
				CreatedBy:     1,
			}

			for _, j := range []*syncapp.JobInstance{stxJob, extJob, nilJob} {
				if err := database.Session(&gorm.Session{SkipHooks: true}).Create(j).Error; err != nil {
					t.Fatalf("create job %s: %v", j.EngineJobID, err)
				}
			}

			if dbType == db.DatabaseTypeSQLite {
				if err := database.Exec(
					"INSERT INTO sync_job_instances (task_id, task_version, cluster_id, job_mode, run_type, source, engine_job_id, platform_job_id, status, result_preview, created_by) VALUES (23, 1, 5, 'batch', 'run', 'stx', 'bf-bad-4', 'bf-plat-4', 'failed', '{bad json', 1)",
				).Error; err != nil {
					t.Fatalf("insert malformed json row: %v", err)
				}
			}

			if err := MigrateWithDB(database, dbType); err != nil {
				t.Fatalf("MigrateWithDB failed: %v", err)
			}

			if !database.Migrator().HasTable(&syncapp.JobTable{}) {
				t.Fatal("missing sync_job_tables after migration")
			}

			for _, idx := range []string{
				"idx_sync_job_tables_job_side",
				"idx_sync_job_tables_side_table_job",
				"idx_sync_job_tables_side_path_job",
				"idx_sync_job_tables_cluster_side_path",
				"idx_sync_job_tables_task_side_job",
			} {
				if !database.Migrator().HasIndex(&syncapp.JobTable{}, idx) {
					t.Fatalf("[%s] missing composite index %s", dbType, idx)
				}
			}

			var stxRows []syncapp.JobTable
			if err := database.Where("job_instance_id = ?", stxJob.ID).Order("id ASC").Find(&stxRows).Error; err != nil {
				t.Fatal(err)
			}
			if len(stxRows) != 4 {
				t.Fatalf("expected 4 backfilled tables for stxJob, got %d: %+v", len(stxRows), stxRows)
			}

			var extRows []syncapp.JobTable
			if err := database.Where("job_instance_id = ?", extJob.ID).Order("id ASC").Find(&extRows).Error; err != nil {
				t.Fatal(err)
			}
			if len(extRows) != 1 || extRows[0].TablePath != "analytics.ext_target" || extRows[0].ClusterID != 9 || extRows[0].PipelineID != 2 || extRows[0].Connector != "Doris" {
				t.Fatalf("unexpected extJob backfilled rows: %+v", extRows)
			}

			var nilCount int64
			if err := database.Model(&syncapp.JobTable{}).Where("job_instance_id = ?", nilJob.ID).Count(&nilCount).Error; err != nil || nilCount != 0 {
				t.Fatalf("expected 0 rows for nil preview job, got %d err=%v", nilCount, err)
			}

			applied, err := schemaMigrationApplied(database, syncJobTablesBackfillMigrationName)
			if err != nil || !applied {
				t.Fatalf("expected schema flag %s applied, got applied=%v err=%v", syncJobTablesBackfillMigrationName, applied, err)
			}

			if err := MigrateWithDB(database, dbType); err != nil {
				t.Fatalf("repeat MigrateWithDB failed: %v", err)
			}
			var afterRows []syncapp.JobTable
			if err := database.Where("job_instance_id = ?", stxJob.ID).Order("id ASC").Find(&afterRows).Error; err != nil {
				t.Fatal(err)
			}
			if len(afterRows) != len(stxRows) || afterRows[0].ID != stxRows[0].ID {
				t.Fatalf("expected idempotent repeat migration, before=%+v after=%+v", stxRows, afterRows)
			}

			repo := syncapp.NewRepository(database)
			ctx := context.Background()

			kwJobs, kwTotal, kwErr := repo.ListJobInstances(ctx, &syncapp.JobFilter{IncludeAll: true, Keyword: "ods_refunds", Page: 1, Size: 10})
			if kwErr != nil || kwTotal != 1 || len(kwJobs) != 1 || kwJobs[0].ID != stxJob.ID {
				t.Fatalf("[%s] keyword table search failed: total=%d items=%+v err=%v", dbType, kwTotal, kwJobs, kwErr)
			}

			sinkJobs, sinkTotal, sinkErr := repo.ListJobInstances(ctx, &syncapp.JobFilter{IncludeAll: true, Source: syncapp.JobSourceExternal, SinkTable: "ext_target", ClusterID: 9, Page: 1, Size: 10})
			if sinkErr != nil || sinkTotal != 1 || len(sinkJobs) != 1 || sinkJobs[0].ID != extJob.ID {
				t.Fatalf("[%s] sink_table search failed: total=%d items=%+v err=%v", dbType, sinkTotal, sinkJobs, sinkErr)
			}

			srcJobs, srcTotal, srcErr := repo.ListJobInstances(ctx, &syncapp.JobFilter{IncludeAll: true, SourceTable: "orders", Page: 1, Size: 10})
			if srcErr != nil || srcTotal != 1 || len(srcJobs) != 1 || srcJobs[0].ID != stxJob.ID {
				t.Fatalf("[%s] source_table search failed: total=%d items=%+v err=%v", dbType, srcTotal, srcJobs, srcErr)
			}
		})
	}
}
