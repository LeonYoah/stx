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

	"github.com/LeonYoah/stx/internal/apps/plugin"
	"github.com/LeonYoah/stx/internal/apps/stupgrade"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMigrateStartupUniqueIndexesRunsOnce(t *testing.T) {
	capture := newMigrationSQLCaptureLogger()
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: capture})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(
		&stupgrade.UpgradeTaskStep{},
		&plugin.PluginDependencyConfig{},
		&plugin.PluginDependencyDisable{},
	))
	capture.reset()

	require.NoError(t, migrateStartupUniqueIndexes(database))
	assert.Equal(t, 3, capture.countContaining("DROP INDEX"))
	assert.Equal(t, 3, capture.countContaining("CREATE UNIQUE INDEX"))

	capture.reset()
	require.NoError(t, migrateStartupUniqueIndexes(database))
	assert.Zero(t, capture.countContaining("DROP INDEX"))
	assert.Zero(t, capture.countContaining("CREATE UNIQUE INDEX"))

	var flag SchemaFlag
	require.NoError(t, database.Where("name = ?", startupUniqueIndexRebuildMigrationName).First(&flag).Error)
}
