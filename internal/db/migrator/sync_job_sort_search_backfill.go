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
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strings"
	"time"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/db"
	"gorm.io/gorm"
)

const (
	syncJobSortSearchBackfillMigrationName = "sync_job_sort_search_columns_v1"
	syncJobSortSearchBackfillBatchSize     = 500
)

type rawJSONObject map[string]interface{}

func (rawJSONObject) GormDataType() string {
	return "json"
}

func (m rawJSONObject) Value() (driver.Value, error) {
	if m == nil {
		return nil, nil
	}
	return json.Marshal(m)
}

func (m *rawJSONObject) Scan(value interface{}) error {
	bytes, err := db.JSONScanBytes(value)
	if err != nil {
		return err
	}
	if len(bytes) == 0 {
		*m = nil
		return nil
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(bytes, &decoded); err != nil {
		*m = nil
		return nil
	}
	*m = decoded
	return nil
}

type syncJobBackfillRow struct {
	ID             uint              `gorm:"column:id"`
	Status         syncapp.JobStatus `gorm:"column:status"`
	StartedAt      *time.Time        `gorm:"column:started_at"`
	CreatedAt      time.Time         `gorm:"column:created_at"`
	FinishedAt     *time.Time        `gorm:"column:finished_at"`
	UpdatedAt      time.Time         `gorm:"column:updated_at"`
	SubmitJobName  string            `gorm:"column:submit_job_name"`
	PreviewJobName string            `gorm:"column:preview_job_name"`
	MetricsJSON    rawJSONObject     `gorm:"column:metrics_json;type:json"`
}

func syncJobBackfillSelectColumns(dialect string) []string {
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case "mysql":
		return []string{
			"id",
			"COALESCE(status, '') AS status",
			"started_at",
			"created_at",
			"finished_at",
			"updated_at",
			"CASE WHEN JSON_VALID(submit_spec) THEN CASE WHEN JSON_TYPE(JSON_EXTRACT(submit_spec, '$.job_name')) = 'STRING' THEN JSON_UNQUOTE(JSON_EXTRACT(submit_spec, '$.job_name')) ELSE '' END ELSE '' END AS submit_job_name",
			"CASE WHEN JSON_VALID(result_preview) THEN CASE WHEN JSON_TYPE(JSON_EXTRACT(result_preview, '$.job_name')) = 'STRING' THEN JSON_UNQUOTE(JSON_EXTRACT(result_preview, '$.job_name')) ELSE '' END ELSE '' END AS preview_job_name",
			"CASE WHEN JSON_VALID(result_preview) THEN CASE WHEN JSON_TYPE(JSON_EXTRACT(result_preview, '$.metrics')) = 'OBJECT' THEN JSON_EXTRACT(result_preview, '$.metrics') ELSE NULL END ELSE NULL END AS metrics_json",
		}
	case "postgres":
		return []string{
			"id",
			"COALESCE(status, '') AS status",
			"started_at",
			"created_at",
			"finished_at",
			"updated_at",
			"CASE WHEN submit_spec IS NOT NULL AND jsonb_typeof(submit_spec::jsonb -> 'job_name') = 'string' THEN submit_spec::jsonb ->> 'job_name' ELSE '' END AS submit_job_name",
			"CASE WHEN result_preview IS NOT NULL AND jsonb_typeof(result_preview::jsonb -> 'job_name') = 'string' THEN result_preview::jsonb ->> 'job_name' ELSE '' END AS preview_job_name",
			"CASE WHEN result_preview IS NOT NULL AND jsonb_typeof(result_preview::jsonb -> 'metrics') = 'object' THEN result_preview::jsonb -> 'metrics' ELSE NULL END AS metrics_json",
		}
	default:
		return []string{
			"id",
			"COALESCE(status, '') AS status",
			"started_at",
			"created_at",
			"finished_at",
			"updated_at",
			"CASE WHEN json_valid(submit_spec) THEN CASE WHEN json_type(submit_spec, '$.job_name') = 'text' THEN json_extract(submit_spec, '$.job_name') ELSE '' END ELSE '' END AS submit_job_name",
			"CASE WHEN json_valid(result_preview) THEN CASE WHEN json_type(result_preview, '$.job_name') = 'text' THEN json_extract(result_preview, '$.job_name') ELSE '' END ELSE '' END AS preview_job_name",
			"CASE WHEN json_valid(result_preview) THEN CASE WHEN json_type(result_preview, '$.metrics') = 'object' THEN json_extract(result_preview, '$.metrics') ELSE NULL END ELSE NULL END AS metrics_json",
		}
	}
}

func nullableBackfillFloat(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func backfillSyncJobSortAndSearchColumns(database *gorm.DB) error {
	if database == nil || !database.Migrator().HasTable(&syncapp.JobInstance{}) {
		return nil
	}
	if err := database.AutoMigrate(&SchemaFlag{}); err != nil {
		return err
	}
	applied, err := schemaMigrationApplied(database, syncJobSortSearchBackfillMigrationName)
	if err != nil || applied {
		return err
	}
	if _, err := backfillPendingSyncJobSortAndSearchColumns(database, syncJobSortSearchBackfillBatchSize); err != nil {
		return err
	}
	if err := markSchemaMigrationApplied(
		database,
		syncJobSortSearchBackfillMigrationName,
		"backfill sync_job_instances job_name, sort_started_at, and metric sort columns",
	); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return nil
		}
		if already, checkErr := schemaMigrationApplied(database, syncJobSortSearchBackfillMigrationName); checkErr == nil && already {
			return nil
		}
		return err
	}
	return nil
}

func backfillPendingSyncJobSortAndSearchColumns(database *gorm.DB, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = syncJobSortSearchBackfillBatchSize
	}
	dialect := ""
	if database.Dialector != nil {
		dialect = database.Dialector.Name()
	}
	selectCols := syncJobBackfillSelectColumns(dialect)
	var (
		lastID  uint
		updated int
	)
	for {
		var rows []syncJobBackfillRow
		if err := database.Model(&syncapp.JobInstance{}).
			Select(selectCols).
			Where("id > ? AND sort_started_at IS NULL", lastID).
			Order("id ASC").
			Limit(batchSize).
			Scan(&rows).Error; err != nil {
			return updated, err
		}
		if len(rows) == 0 {
			return updated, nil
		}
		err := database.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				job := &syncapp.JobInstance{
					ID:         row.ID,
					Status:     row.Status,
					StartedAt:  row.StartedAt,
					CreatedAt:  row.CreatedAt,
					FinishedAt: row.FinishedAt,
					UpdatedAt:  row.UpdatedAt,
				}
				cols := syncapp.ComputeJobListColumns(job, map[string]interface{}(row.MetricsJSON), row.SubmitJobName, row.PreviewJobName)
				sortStartedAt := cols.SortStartedAt
				if err := tx.Model(&syncapp.JobInstance{}).Where("id = ? AND sort_started_at IS NULL", row.ID).UpdateColumns(map[string]any{
					"job_name":        cols.JobName,
					"long_job_name":   cols.LongJobName,
					"sort_started_at": &sortStartedAt,
					"read_total":      nullableBackfillFloat(cols.ReadTotal),
					"write_total":     nullableBackfillFloat(cols.WriteTotal),
					"read_rate":       nullableBackfillFloat(cols.ReadRate),
					"write_rate":      nullableBackfillFloat(cols.WriteRate),
				}).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return updated, err
		}
		updated += len(rows)
		lastID = rows[len(rows)-1].ID
	}
}
