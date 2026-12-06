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
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	"gorm.io/gorm"
)

const diagnosticsTaskInspectionReportBackfillName = "diagnostics_task_inspection_report_id_v1"

func backfillDiagnosticsTaskInspectionReportIDs(database *gorm.DB) error {
	if database == nil || !database.Migrator().HasTable(&diagnostics.DiagnosticTask{}) {
		return nil
	}
	applied, err := schemaMigrationApplied(database, diagnosticsTaskInspectionReportBackfillName)
	if err != nil || applied {
		return err
	}
	const batchSize = 500
	var lastID uint
	for {
		var rows []diagnostics.DiagnosticTask
		if err := database.
			Select("id", "source_ref").
			Where("id > ? AND trigger_source = ? AND inspection_report_id = 0", lastID, diagnostics.DiagnosticTaskSourceInspectionFinding).
			Order("id ASC").
			Limit(batchSize).
			Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			lastID = row.ID
			if row.SourceRef.InspectionReportID == 0 {
				continue
			}
			if err := database.Model(&diagnostics.DiagnosticTask{}).
				Where("id = ?", row.ID).
				Update("inspection_report_id", row.SourceRef.InspectionReportID).Error; err != nil {
				return err
			}
		}
	}
	return markSchemaMigrationApplied(database, diagnosticsTaskInspectionReportBackfillName, "backfill diagnostics_tasks.inspection_report_id from source_ref")
}
