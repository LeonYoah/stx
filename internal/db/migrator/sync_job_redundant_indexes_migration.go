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
	"errors"
	"fmt"
	"slices"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/db"
	appLogger "github.com/LeonYoah/stx/internal/logger"
	"github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const syncJobRedundantIndexCleanupMigrationName = "sync_job_redundant_indexes_cleanup_v1"

var redundantSyncJobInstanceIndexes = []string{
	"idx_sync_job_instances_task_id",
	"idx_sync_job_instances_status",
	"idx_sync_job_instances_cluster_id",
	"idx_sync_job_instances_source",
	"idx_sync_job_instances_external_ref",
	"idx_sync_job_instances_job_mode",
	"idx_sync_job_instances_sync_state",
	"idx_sync_job_instances_task_deleted_at",
	"idx_sync_job_instances_recovered_from_instance_id",
	"idx_sync_job_instances_execution_id",
	"idx_sync_job_instances_started_at",
	"idx_sync_job_instances_created_by",
}

var syncJobIndexReplacements = map[string][]string{
	"idx_sync_job_instances_task_id":      {"idx_sync_jobs_task_status_id", "idx_sync_jobs_task_run_created", "idx_sync_jobs_task_sort_started_id"},
	"idx_sync_job_instances_status":       {"idx_sync_jobs_status_updated", "idx_sync_jobs_status_finished", "idx_sync_jobs_status_sort_started_id"},
	"idx_sync_job_instances_cluster_id":   {"idx_cluster_engine_job", "idx_sync_jobs_cluster_status_run", "idx_sync_jobs_cluster_sort_started_id"},
	"idx_sync_job_instances_source":       {"idx_sync_jobs_source_job_name_id"},
	"idx_sync_job_instances_external_ref": {"idx_sync_jobs_extref_status"},
	"idx_sync_job_instances_started_at":   {"idx_sync_jobs_sort_started_id", "idx_sync_jobs_cluster_sort_started_id"},
}

const syncJobRunTypeIndex = "idx_sync_job_instances_run_type"

func ensureSyncJobRunTypeIndex(database *gorm.DB) error {
	m := database.Migrator()
	job := &syncapp.JobInstance{}
	if m.HasIndex(job, syncJobRunTypeIndex) || !m.HasColumn(job, "run_type") {
		return nil
	}
	var err error
	if database.Dialector.Name() == db.DatabaseTypeSQLite {
		err = database.Exec("CREATE INDEX IF NOT EXISTS " + syncJobRunTypeIndex + " ON sync_job_instances (run_type)").Error
	} else {
		err = m.CreateIndex(job, syncJobRunTypeIndex)
	}
	if err != nil && !isDuplicateRunTypeIndex(database.Dialector.Name(), err) {
		return err
	}
	indexes, checkErr := m.GetIndexes(job)
	if checkErr != nil {
		return errors.Join(err, checkErr)
	}
	for _, index := range indexes {
		if index.Name() == syncJobRunTypeIndex && slices.Equal(index.Columns(), []string{"run_type"}) {
			return nil
		}
	}
	return errors.Join(err, fmt.Errorf("expected %s on sync_job_instances (run_type)", syncJobRunTypeIndex))
}

func isDuplicateRunTypeIndex(dialect string, err error) bool {
	switch dialect {
	case db.DatabaseTypeMySQL:
		mysqlErr, ok := errors.AsType[*mysql.MySQLError](err)
		return ok && mysqlErr.Number == 1061
	case db.DatabaseTypePostgres:
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return true
		}
		var pgErr interface{ SQLState() string }
		return errors.As(err, &pgErr) && (pgErr.SQLState() == "23505" || pgErr.SQLState() == "42P07")
	}
	return false
}

func dropRedundantSyncJobIndexes(ctx context.Context, database *gorm.DB) error {
	if database == nil {
		return nil
	}
	database = database.WithContext(ctx)
	m := database.Migrator()
	job := &syncapp.JobInstance{}
	if !m.HasTable(job) {
		return nil
	}
	if err := database.AutoMigrate(&SchemaFlag{}); err != nil {
		return err
	}
	applied, err := schemaMigrationApplied(database, syncJobRedundantIndexCleanupMigrationName)
	if err != nil || applied {
		return err
	}

	failed := make(map[string]error)
indexes:
	for _, name := range redundantSyncJobInstanceIndexes {
		if !m.HasIndex(job, name) {
			continue
		}
		for _, replacement := range syncJobIndexReplacements[name] {
			if !m.HasIndex(job, replacement) {
				appLogger.Warn(ctx, "keeping sync job index until replacement exists", zap.String("index", name), zap.String("replacement", replacement))
				continue indexes
			}
		}
		if err := m.DropIndex(job, name); err != nil {
			failed[name] = err
		}
	}
	remaining, err := m.GetIndexes(job)
	if err != nil {
		return err
	}
	pending := false
	for _, index := range remaining {
		name := index.Name()
		if !slices.Contains(redundantSyncJobInstanceIndexes, name) {
			continue
		}
		pending = true
		if err := failed[name]; err != nil {
			appLogger.Warn(ctx, "failed to drop redundant sync job index", zap.String("index", name), zap.Error(err))
		}
	}
	if pending {
		return nil
	}
	return markSyncJobIndexCleanupApplied(database)
}

func markSyncJobIndexCleanupApplied(database *gorm.DB) error {
	const name = syncJobRedundantIndexCleanupMigrationName
	err := markSchemaMigrationApplied(database, name, "drop 12 redundant single-column indexes on sync_job_instances")
	if err == nil {
		return nil
	}
	conflict := err
	if translator, ok := database.Dialector.(gorm.ErrorTranslator); ok && !database.TranslateError {
		conflict = translator.Translate(err)
	}
	if !errors.Is(conflict, gorm.ErrDuplicatedKey) {
		return err
	}
	applied, checkErr := schemaMigrationApplied(database, name)
	if checkErr != nil || !applied {
		return errors.Join(err, checkErr)
	}
	return nil
}
