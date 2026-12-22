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
	"testing"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/stretchr/testify/require"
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
			require.NoError(t, database.Create(&syncapp.GlobalVariable{Key: v.Key, Env: "prod"}).Error)
			require.Error(t, database.Create(&syncapp.GlobalVariable{Key: v.Key, Env: "prod"}).Error)
		})
	}
}
