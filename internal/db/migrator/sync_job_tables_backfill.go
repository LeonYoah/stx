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
	"errors"
	"strings"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"gorm.io/gorm"
)

const (
	syncJobTablesBackfillMigrationName = "sync_job_tables_backfill_v1"
	syncJobTablesBackfillBatchSize     = 500
)

type syncJobTablesBackfillRow struct {
	ID          uint          `gorm:"column:id"`
	TaskID      uint          `gorm:"column:task_id"`
	ClusterID   uint          `gorm:"column:cluster_id"`
	JobDAGJSON  rawJSONObject `gorm:"column:job_dag_json;type:json"`
	MetricsJSON rawJSONObject `gorm:"column:metrics_json;type:json"`
}

func syncJobTablesBackfillSelectColumns(dialect string) []string {
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case "mysql":
		return []string{
			"id",
			"COALESCE(task_id, 0) AS task_id",
			"COALESCE(cluster_id, 0) AS cluster_id",
			"CASE WHEN JSON_VALID(result_preview) THEN CASE WHEN JSON_TYPE(JSON_EXTRACT(result_preview, '$.job_dag')) = 'OBJECT' THEN JSON_EXTRACT(result_preview, '$.job_dag') ELSE NULL END ELSE NULL END AS job_dag_json",
			"CASE WHEN JSON_VALID(result_preview) THEN CASE WHEN JSON_TYPE(JSON_EXTRACT(result_preview, '$.metrics')) = 'OBJECT' THEN JSON_EXTRACT(result_preview, '$.metrics') ELSE NULL END ELSE NULL END AS metrics_json",
		}
	case "postgres":
		return []string{
			"id",
			"COALESCE(task_id, 0) AS task_id",
			"COALESCE(cluster_id, 0) AS cluster_id",
			"CASE WHEN result_preview IS NOT NULL AND jsonb_typeof(result_preview::jsonb -> 'job_dag') = 'object' THEN result_preview::jsonb -> 'job_dag' ELSE NULL END AS job_dag_json",
			"CASE WHEN result_preview IS NOT NULL AND jsonb_typeof(result_preview::jsonb -> 'metrics') = 'object' THEN result_preview::jsonb -> 'metrics' ELSE NULL END AS metrics_json",
		}
	default:
		return []string{
			"id",
			"COALESCE(task_id, 0) AS task_id",
			"COALESCE(cluster_id, 0) AS cluster_id",
			"CASE WHEN json_valid(result_preview) THEN CASE WHEN json_type(result_preview, '$.job_dag') = 'object' THEN json_extract(result_preview, '$.job_dag') ELSE NULL END ELSE NULL END AS job_dag_json",
			"CASE WHEN json_valid(result_preview) THEN CASE WHEN json_type(result_preview, '$.metrics') = 'object' THEN json_extract(result_preview, '$.metrics') ELSE NULL END ELSE NULL END AS metrics_json",
		}
	}
}

func backfillSyncJobTables(database *gorm.DB) error {
	if database == nil || !database.Migrator().HasTable(&syncapp.JobInstance{}) || !database.Migrator().HasTable(&syncapp.JobTable{}) {
		return nil
	}
	if err := database.AutoMigrate(&SchemaFlag{}); err != nil {
		return err
	}
	applied, err := schemaMigrationApplied(database, syncJobTablesBackfillMigrationName)
	if err != nil || applied {
		return err
	}
	if _, err := backfillPendingSyncJobTables(database, syncJobTablesBackfillBatchSize); err != nil {
		return err
	}
	if err := markSchemaMigrationApplied(
		database,
		syncJobTablesBackfillMigrationName,
		"backfill sync_job_tables from sync_job_instances result_preview",
	); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return nil
		}
		if already, checkErr := schemaMigrationApplied(database, syncJobTablesBackfillMigrationName); checkErr == nil && already {
			return nil
		}
		return err
	}
	return nil
}

func backfillPendingSyncJobTables(database *gorm.DB, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = syncJobTablesBackfillBatchSize
	}
	dialect := ""
	if database.Dialector != nil {
		dialect = database.Dialector.Name()
	}
	selectCols := syncJobTablesBackfillSelectColumns(dialect)
	var (
		lastID  uint
		updated int
	)
	for {
		var rows []syncJobTablesBackfillRow
		if err := database.Model(&syncapp.JobInstance{}).
			Select(selectCols).
			Where("id > ? AND result_preview IS NOT NULL", lastID).
			Order("id ASC").
			Limit(batchSize).
			Scan(&rows).Error; err != nil {
			return updated, err
		}
		if len(rows) == 0 {
			return updated, nil
		}
		batchUpdated := 0
		err := database.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				desired := syncapp.ExtractJobTablesFromParts(
					row.ID,
					row.TaskID,
					row.ClusterID,
					map[string]interface{}(row.JobDAGJSON),
					map[string]interface{}(row.MetricsJSON),
				)
				if len(desired) == 0 {
					continue
				}
				if err := syncapp.SyncJobTablesWithDB(tx, row.ID, desired); err != nil {
					return err
				}
				batchUpdated++
			}
			return nil
		})
		if err != nil {
			return updated, err
		}
		updated += batchUpdated
		lastID = rows[len(rows)-1].ID
	}
}
