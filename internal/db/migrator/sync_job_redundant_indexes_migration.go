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

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	appLogger "github.com/LeonYoah/stx/internal/logger"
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
	"idx_sync_job_instances_run_type",
	"idx_sync_job_instances_job_mode",
	"idx_sync_job_instances_sync_state",
	"idx_sync_job_instances_task_deleted_at",
	"idx_sync_job_instances_recovered_from_instance_id",
	"idx_sync_job_instances_execution_id",
	"idx_sync_job_instances_started_at",
	"idx_sync_job_instances_created_by",
}

func dropRedundantSyncJobIndexes(ctx context.Context, database *gorm.DB) error {
	if database == nil {
		return nil
	}
	if err := database.AutoMigrate(&SchemaFlag{}); err != nil {
		return err
	}
	applied, err := schemaMigrationApplied(database, syncJobRedundantIndexCleanupMigrationName)
	if err != nil || applied {
		return err
	}

	m := database.Migrator()
	if !m.HasTable(&syncapp.JobInstance{}) {
		return markSchemaMigrationApplied(database, syncJobRedundantIndexCleanupMigrationName, "sync_job_instances table absent")
	}

	succeeded := true
	for _, name := range redundantSyncJobInstanceIndexes {
		if !m.HasIndex(&syncapp.JobInstance{}, name) {
			continue
		}
		if err := m.DropIndex(&syncapp.JobInstance{}, name); err != nil {
			succeeded = false
			appLogger.Warn(ctx, "failed to drop redundant sync job index", zap.String("index", name), zap.Error(err))
		}
	}
	if !succeeded {
		return nil
	}
	return markSchemaMigrationApplied(database, syncJobRedundantIndexCleanupMigrationName, "drop 13 redundant single-column indexes on sync_job_instances")
}
