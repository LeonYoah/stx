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
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/db"
)

type legacyVariable struct {
	ID        uint   `gorm:"primaryKey"`
	Key       string `gorm:"size:120;not null;uniqueIndex"`
	Value     string `gorm:"type:text"`
	ValueType string `gorm:"size:32;not null;default:'string'"`
}

func (legacyVariable) TableName() string { return "sync_global_variables" }

func TestVariableEnvironmentMigration(t *testing.T) {
	for dialect, database := range getTestDatabaseDialectors(t) {
		t.Run(dialect, func(t *testing.T) {
			require.NoError(t, database.AutoMigrate(&legacyVariable{}))
			old := legacyVariable{Key: "MIGRATE_ENV_KEY", Value: "enc:v1:unchanged", ValueType: "secret"}
			require.NoError(t, database.Create(&old).Error)
			t.Cleanup(func() {
				require.NoError(t, database.Where(&legacyVariable{Key: old.Key}).Delete(&legacyVariable{}).Error)
			})
			require.True(t, database.Migrator().HasIndex(&legacyVariable{}, "idx_sync_global_variables_key"))
			for range 2 {
				require.NoError(t, MigrateWithDB(database, dialect))
			}
			require.False(t, database.Migrator().HasIndex(&legacyVariable{}, "idx_sync_global_variables_key"))
			var v syncapp.GlobalVariable
			require.NoError(t, database.First(&v, old.ID).Error)
			require.Empty(t, v.Env)
			require.Equal(t, old.Value, v.Value)
			listed, total, err := syncapp.NewService(syncapp.NewRepository(database)).ListGlobalVariablesPaginated(context.Background(), 1, 50, "needs_resolution")
			require.NoError(t, err)
			require.GreaterOrEqual(t, total, int64(1))
			foundLegacy := false
			for _, item := range listed {
				if item.ID == old.ID {
					foundLegacy = true
					require.True(t, item.NeedsResolution)
					require.Empty(t, item.Env)
				}
			}
			require.True(t, foundLegacy)
			require.NoError(t, database.Create(&syncapp.GlobalVariable{Key: v.Key, Env: "prod"}).Error)
			require.Error(t, database.Create(&syncapp.GlobalVariable{Key: v.Key, Env: "prod"}).Error)
		})
	}
}

func TestEnvironmentBackfillAndPreservation(t *testing.T) {
	databases := getTestDatabaseDialectors(t)
	if os.Getenv("GITHUB_ACTIONS") == "true" && os.Getenv("TEST_MYSQL_HOST") != "" && os.Getenv("TEST_POSTGRES_HOST") != "" {
		require.Contains(t, databases, db.DatabaseTypeMySQL)
		require.Contains(t, databases, db.DatabaseTypePostgres)
	}
	for dialect, database := range databases {
		t.Run(dialect, func(t *testing.T) {
			require.NoError(t, database.AutoMigrate(&cluster.Cluster{}, &SchemaFlag{}, &syncapp.GlobalVariable{}))
			tx := database.Begin()
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			require.NoError(t, tx.Where("name IN ?", []string{"cluster_environment_v1", "resource_environment_default_dev_v1"}).Delete(&SchemaFlag{}).Error)
			entries := []cluster.Cluster{
				{Name: "legacy-primary", Config: cluster.ClusterConfig{"env": "test", "environment": " PRD "}},
				{Name: "legacy-dev", Config: cluster.ClusterConfig{"env": "development"}},
				{Name: "legacy-test", Config: cluster.ClusterConfig{"environment": "测试"}},
				{Name: "legacy-other", Config: cluster.ClusterConfig{"env": "staging"}},
				{Name: "legacy-empty"},
				{Name: "prior-choice", Environment: "test", Config: cluster.ClusterConfig{"environment": "prod"}},
			}
			for i := range entries {
				origEnv := entries[i].Environment
				require.NoError(t, tx.Create(&entries[i]).Error)
				if origEnv == "" {
					require.NoError(t, tx.Model(&entries[i]).UpdateColumn("environment", "").Error)
				}
			}
			var old []syncapp.GlobalVariable
			for i, env := range []string{"", "production", "prd", "staging"} {
				row := syncapp.GlobalVariable{Key: "MIXED_LEGACY_ENV", Env: env, ValueType: "secret", Value: "enc:v1:unchanged-" + env, CreatedBy: uint(i)}
				require.NoError(t, tx.Create(&row).Error)
				old = append(old, row)
			}
			require.NoError(t, migrateClusterEnvironment(tx))
			for i, want := range []string{"prod", "dev", "test", "", "", "test"} {
				var got cluster.Cluster
				require.NoError(t, tx.First(&got, entries[i].ID).Error)
				require.Equal(t, want, got.Environment)
			}
			require.NoError(t, migrateResourceEnvironmentDefaultDev(tx))
			for i, want := range []string{"prod", "dev", "test", "dev", "dev", "test"} {
				var got cluster.Cluster
				require.NoError(t, tx.First(&got, entries[i].ID).Error)
				require.Equal(t, want, got.Environment)
			}
			require.NoError(t, tx.Model(&entries[0]).UpdateColumn("environment", "").Error)
			require.NoError(t, migrateClusterEnvironment(tx))
			require.NoError(t, migrateResourceEnvironmentDefaultDev(tx))
			var cleared cluster.Cluster
			require.NoError(t, tx.First(&cleared, entries[0].ID).Error)
			require.Empty(t, cleared.Environment)
			require.Equal(t, " PRD ", cleared.Config["environment"])
			for _, previous := range old {
				var row syncapp.GlobalVariable
				require.NoError(t, tx.First(&row, previous.ID).Error)
				require.Equal(t, previous.Value, row.Value)
				require.Equal(t, previous.CreatedBy, row.CreatedBy)
				require.Equal(t, previous.Env, row.Env)
			}
		})
	}
}
