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

	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/stretchr/testify/require"
)

type legacyHostEnvironment struct {
	ID       uint          `gorm:"primaryKey;autoIncrement"`
	Name     string        `gorm:"size:100;uniqueIndex;not null"`
	HostType host.HostType `gorm:"size:20;not null;default:bare_metal;index"`
	K8sToken string        `gorm:"type:text"`
}

func (legacyHostEnvironment) TableName() string { return "hosts" }

func TestHostEnvironmentUpgrade(t *testing.T) {
	databases := getTestDatabaseDialectors(t)
	if os.Getenv("GITHUB_ACTIONS") == "true" && os.Getenv("TEST_MYSQL_HOST") != "" && os.Getenv("TEST_POSTGRES_HOST") != "" {
		require.Contains(t, databases, db.DatabaseTypeMySQL)
		require.Contains(t, databases, db.DatabaseTypePostgres)
	}
	for dialect, database := range databases {
		t.Run(dialect, func(t *testing.T) {
			old := []legacyHostEnvironment{
				{Name: "prod-legacy-physical", HostType: host.HostTypeBareMetal},
				{Name: "test-legacy-container", HostType: host.HostTypeDocker},
				{Name: "dev-legacy-kubernetes", HostType: host.HostTypeKubernetes, K8sToken: "enc:v1:unchanged"},
			}
			if !database.Migrator().HasTable(&legacyHostEnvironment{}) {
				require.NoError(t, database.AutoMigrate(&legacyHostEnvironment{}))
			}
			if os.Getenv("STX_TEST_FRESH_HOST_SCHEMA") == "1" || dialect == db.DatabaseTypeSQLite {
				require.False(t, database.Migrator().HasColumn(&host.Host{}, "Environment"))
			}
			for i := range old {
				row := &old[i]
				require.NoError(t, database.Create(row).Error)
				t.Cleanup(func() { require.NoError(t, database.Delete(row).Error) })
			}
			for _, expected := range []string{"dev", "prod"} {
				require.NoError(t, database.AutoMigrate(&host.Host{}))
				require.True(t, database.Migrator().HasIndex(&host.Host{}, "idx_hosts_environment"))
				for _, row := range old {
					var current host.Host
					require.NoError(t, database.First(&current, row.ID).Error)
					require.Equal(t, row.Name, current.Name)
					require.Equal(t, row.K8sToken, current.K8sToken)
					require.Equal(t, row.HostType, current.HostType)
					require.Equal(t, expected, current.Environment)
					require.NoError(t, database.Model(&current).Update("environment", "prod").Error)
				}
			}
		})
	}
}
