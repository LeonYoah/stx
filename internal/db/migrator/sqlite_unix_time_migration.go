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
	"fmt"

	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const sqliteUnixTimeMigrationName = "sqlite_unix_time_columns_v1"

func migrateSQLiteUnixTimes(database *gorm.DB, models []interface{}) error {
	if database.Dialector.Name() != db.DatabaseTypeSQLite {
		return nil
	}
	applied, err := schemaMigrationApplied(database, sqliteUnixTimeMigrationName)
	if err != nil || applied {
		return err
	}

	return database.Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&SchemaFlag{
			Name:      sqliteUnixTimeMigrationName,
			Detail:    "convert SQLite Unix timestamps to UTC text",
			AppliedAt: timex.Now(),
		})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}

		targets, err := timeColumns(tx, models)
		if err != nil {
			return err
		}
		for table, columns := range targets {
			for _, column := range columns {
				if err := migrateSQLiteUnixColumn(tx, table, column); err != nil {
					return fmt.Errorf("migrate %s.%s: %w", table, column, err)
				}
			}
		}
		return nil
	})
}

func migrateSQLiteUnixColumn(tx *gorm.DB, table, column string) error {
	const unixMillisThreshold int64 = 10_000_000_000
	field := clause.Column{Name: column}
	seconds := gorm.Expr("CASE WHEN abs(CAST(? AS REAL)) >= ? THEN ? / 1000.0 ELSE ? END", field, unixMillisThreshold, field, field)
	utc := gorm.Expr("COALESCE(strftime('%Y-%m-%dT%H:%M:%fZ', ?, 'unixepoch'), ?)", seconds, field)
	return tx.Table(table).Where("typeof(?) IN ('integer', 'real')", field).UpdateColumn(column, utc).Error
}
