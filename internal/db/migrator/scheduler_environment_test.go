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
	"os"
	"testing"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/stretchr/testify/require"
)

type legacySchedulerConnection struct {
	ID                 uint   `gorm:"primaryKey;autoIncrement"`
	Name               string `gorm:"size:120;not null"`
	Kind               string `gorm:"size:32;not null;index;default:dolphin"`
	BaseURL            string `gorm:"size:512;not null"`
	Token              string `gorm:"type:text"`
	DefaultProjectCode int64
	APIStyle           string `gorm:"size:32;not null;default:auto"`
	DolphinVersion     string `gorm:"size:32"`
	CreatedBy          uint
}

func (legacySchedulerConnection) TableName() string { return "sync_scheduler_connections" }

func TestSchedulerEnvironmentUpgrade(t *testing.T) {
	databases := getTestDatabaseDialectors(t)
	if os.Getenv("GITHUB_ACTIONS") == "true" && os.Getenv("TEST_MYSQL_HOST") != "" && os.Getenv("TEST_POSTGRES_HOST") != "" {
		require.Contains(t, databases, db.DatabaseTypeMySQL)
		require.Contains(t, databases, db.DatabaseTypePostgres)
	}
	for dialect, database := range databases {
		t.Run(dialect, func(t *testing.T) {
			old := []legacySchedulerConnection{
				{
					Name:               "legacy-dolphin-prod",
					Kind:               syncapp.SchedulerKindDolphin,
					BaseURL:            "http://dolphin-prod.local:12345",
					Token:              "enc:v1:unchanged",
					DefaultProjectCode: 1001,
					APIStyle:           syncapp.SchedulerAPIStyleAuto,
					DolphinVersion:     "3.2.2",
					CreatedBy:          1,
				},
				{
					Name:           "legacy-dolphin-test",
					Kind:           syncapp.SchedulerKindDolphin,
					BaseURL:        "http://dolphin-test.local:12345",
					Token:          "enc:v1:test-unchanged",
					APIStyle:       syncapp.SchedulerAPIStyleWorkflow,
					DolphinVersion: "3.3.1",
					CreatedBy:      2,
				},
			}
			if !database.Migrator().HasTable(&legacySchedulerConnection{}) {
				require.NoError(t, database.AutoMigrate(&legacySchedulerConnection{}))
			}
			if os.Getenv("STX_TEST_FRESH_SCHEDULER_SCHEMA") == "1" || dialect == db.DatabaseTypeSQLite {
				require.False(t, database.Migrator().HasColumn(&syncapp.SchedulerConnection{}, "Environment"))
			}
			for i := range old {
				row := &old[i]
				require.NoError(t, database.Create(row).Error)
				t.Cleanup(func() { require.NoError(t, database.Delete(row).Error) })
			}
			for _, expected := range []string{"dev", "prod"} {
				require.NoError(t, database.AutoMigrate(&syncapp.SchedulerConnection{}))
				require.True(t, database.Migrator().HasColumn(&syncapp.SchedulerConnection{}, "Environment"))
				require.True(t, database.Migrator().HasIndex(&syncapp.SchedulerConnection{}, "idx_sync_scheduler_connections_environment"))
				for _, row := range old {
					var current syncapp.SchedulerConnection
					require.NoError(t, database.First(&current, row.ID).Error)
					require.Equal(t, row.Name, current.Name)
					require.Equal(t, row.Kind, current.Kind)
					require.Equal(t, row.BaseURL, current.BaseURL)
					require.Equal(t, row.Token, current.Token)
					require.Equal(t, row.DefaultProjectCode, current.DefaultProjectCode)
					require.Equal(t, row.APIStyle, current.APIStyle)
					require.Equal(t, row.DolphinVersion, current.DolphinVersion)
					require.Equal(t, row.CreatedBy, current.CreatedBy)
					require.Equal(t, expected, current.Environment)
					require.NoError(t, database.Model(&current).Update("environment", "prod").Error)
				}
			}
		})
	}
}
