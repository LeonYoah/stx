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
	"testing"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestDropRedundantSyncJobIndexesRunsOnceAndPreservesCompositeIndexes(t *testing.T) {
	capture := newMigrationSQLCaptureLogger()
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: capture})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(&syncapp.JobInstance{}))
	ensureCompositeIndexes(context.Background(), database)

	legacyIndexColumns := map[string]string{
		"idx_sync_job_instances_task_id":                    "task_id",
		"idx_sync_job_instances_status":                     "status",
		"idx_sync_job_instances_cluster_id":                 "cluster_id",
		"idx_sync_job_instances_source":                     "source",
		"idx_sync_job_instances_external_ref":               "external_ref",
		"idx_sync_job_instances_run_type":                   "run_type",
		"idx_sync_job_instances_job_mode":                   "job_mode",
		"idx_sync_job_instances_sync_state":                 "sync_state",
		"idx_sync_job_instances_task_deleted_at":            "task_deleted_at",
		"idx_sync_job_instances_recovered_from_instance_id": "recovered_from_instance_id",
		"idx_sync_job_instances_execution_id":               "execution_id",
		"idx_sync_job_instances_started_at":                 "started_at",
		"idx_sync_job_instances_created_by":                 "created_by",
	}
	require.Equal(t, len(redundantSyncJobInstanceIndexes), len(legacyIndexColumns))

	for idxName, col := range legacyIndexColumns {
		require.NoError(t, database.Exec(fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON sync_job_instances (%s)", idxName, col)).Error)
		require.True(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, idxName), "expected legacy index %s to exist before cleanup", idxName)
	}

	capture.reset()
	require.NoError(t, dropRedundantSyncJobIndexes(context.Background(), database))
	assert.Equal(t, len(redundantSyncJobInstanceIndexes), capture.countContaining("DROP INDEX"))

	for _, idxName := range redundantSyncJobInstanceIndexes {
		assert.False(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, idxName), "expected redundant index %s to be dropped", idxName)
	}

	preservedIndexes := []string{
		"idx_cluster_engine_job",
		"idx_sync_jobs_status_updated",
		"idx_sync_jobs_status_finished",
		"idx_sync_jobs_task_status_id",
		"idx_sync_jobs_task_run_created",
		"idx_sync_jobs_extref_status",
		"idx_sync_jobs_cluster_status_run",
		"idx_sync_jobs_sort_started_id",
		"idx_sync_jobs_task_sort_started_id",
		"idx_sync_jobs_status_sort_started_id",
		"idx_sync_jobs_cluster_sort_started_id",
		"idx_sync_jobs_read_total_id",
		"idx_sync_jobs_write_total_id",
		"idx_sync_jobs_read_rate_id",
		"idx_sync_jobs_write_rate_id",
		"idx_sync_jobs_source_job_name_id",
		"idx_sync_job_instances_engine_job_id",
		"idx_sync_job_instances_platform_job_id",
		"idx_sync_job_instances_finished_at",
		"idx_sync_job_instances_created_at",
	}
	for _, idxName := range preservedIndexes {
		assert.True(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, idxName), "expected index %s to be preserved", idxName)
	}

	capture.reset()
	require.NoError(t, dropRedundantSyncJobIndexes(context.Background(), database))
	assert.Zero(t, capture.countContaining("DROP INDEX"))

	var flag SchemaFlag
	require.NoError(t, database.Where("name = ?", syncJobRedundantIndexCleanupMigrationName).Take(&flag).Error)
}
