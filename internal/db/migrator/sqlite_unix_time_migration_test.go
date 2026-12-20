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
	"time"

	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMigrateSQLiteUnixTimesAfterUTC(t *testing.T) {
	database := openTestSQLiteDB(t)
	require.NoError(t, database.AutoMigrate(&SchemaFlag{}, &host.Host{}, &installer.ContainerRegistry{}))
	require.NoError(t, markSchemaMigrationApplied(database, TimeUTCMigrationName, db.DatabaseTypeSQLite))

	const text = "2026-10-14 13:31:03.96+08:00"
	require.NoError(t, database.Exec(`INSERT INTO hosts
		(id, name, last_heartbeat, created_at, k8s_credential_expires_at, updated_at, last_check, cpu_usage)
		VALUES (1, ?, 1797765386, 1797765386123, 1797765386456.25, ?, NULL, 23.5)`, "legacy", text).Error)
	require.NoError(t, database.Exec(`INSERT INTO container_registries (host, is_system, created_at)
		VALUES (?, 1, 1797765386)`, installer.DockerHubRegistryHost).Error)

	require.NoError(t, MigrateWithDB(database, db.DatabaseTypeSQLite))
	var h host.Host
	require.NoError(t, database.First(&h, 1).Error)
	require.NotNil(t, h.LastHeartbeat)
	require.Equal(t, time.Unix(1797765386, 0).UTC(), *h.LastHeartbeat)
	require.Equal(t, time.UnixMilli(1797765386123).UTC(), h.CreatedAt)
	require.NotNil(t, h.K8sCredentialExpiresAt)
	require.Equal(t, time.UnixMilli(1797765386456).UTC(), *h.K8sCredentialExpiresAt)
	require.Nil(t, h.LastCheck)
	require.Equal(t, 23.5, h.CPUUsage)
	var heartbeat, updated string
	require.NoError(t, database.Raw(`SELECT CAST(last_heartbeat AS TEXT), CAST(updated_at AS TEXT) FROM hosts WHERE id = 1`).Row().Scan(&heartbeat, &updated))
	require.Equal(t, "2026-12-20T11:16:26.000Z", heartbeat)
	require.Equal(t, text, updated)

	var registry installer.ContainerRegistry
	require.NoError(t, database.Where("host = ?", installer.DockerHubRegistryHost).Take(&registry).Error)
	require.Equal(t, time.Unix(1797765386, 0).UTC(), registry.CreatedAt)
	require.Equal(t, installer.DockerHubOfficialRepo, registry.DefaultRepo)
}

func TestMigrateSQLiteUnixTimesConcurrentAndRepeated(t *testing.T) {
	database := openTestSQLiteDB(t)
	models := []interface{}{&legacyTimeRow{}}
	require.NoError(t, database.AutoMigrate(&SchemaFlag{}, &legacyTimeRow{}))
	require.NoError(t, database.Exec(`INSERT INTO legacy_time_rows (id, created_at, finished_at) VALUES
		(1, 1797765386.125, -1234567890123), (2, 0, 1797765386123456789)`).Error)

	capture := newMigrationSQLCaptureLogger()
	database = database.Session(&gorm.Session{Logger: capture})
	start := make(chan struct{})
	results := make(chan error, 4)
	for range cap(results) {
		go func() {
			<-start
			results <- migrateSQLiteUnixTimes(database, models)
		}()
	}
	close(start)
	for range cap(results) {
		require.NoError(t, <-results)
	}
	require.NoError(t, migrateSQLiteUnixTimes(database, models))
	require.Equal(t, 1, capture.countContaining("UPDATE", "legacy_time_rows", "created_at"))
	var row legacyTimeRow
	require.NoError(t, database.First(&row, 1).Error)
	require.Equal(t, time.UnixMilli(1797765386125).UTC(), row.CreatedAt)
	require.NotNil(t, row.FinishedAt)
	require.Equal(t, time.UnixMilli(-1234567890123).UTC(), *row.FinishedAt)
	var epoch string
	var unsupported int64
	require.NoError(t, database.Raw(`SELECT CAST(created_at AS TEXT), finished_at FROM legacy_time_rows WHERE id = 2`).Row().Scan(&epoch, &unsupported))
	require.Equal(t, "1970-01-01T00:00:00.000Z", epoch)
	require.Equal(t, int64(1797765386123456789), unsupported)
}

func TestMigrateSQLiteUnixTimesRollbackAndRetry(t *testing.T) {
	database := openTestSQLiteDB(t)
	models := []interface{}{&legacyTimeRow{}}
	require.NoError(t, database.AutoMigrate(&SchemaFlag{}, &legacyTimeRow{}))
	require.NoError(t, database.Exec(`INSERT INTO legacy_time_rows (id, created_at, finished_at)
		VALUES (1, 1797765386, 1797765386123)`).Error)
	require.NoError(t, database.Exec(`CREATE TRIGGER fail_created BEFORE UPDATE OF created_at ON legacy_time_rows
		BEGIN SELECT RAISE(ABORT, 'migration failed'); END`).Error)

	require.ErrorContains(t, migrateSQLiteUnixTimes(database, models), "legacy_time_rows.created_at")
	applied, err := schemaMigrationApplied(database, sqliteUnixTimeMigrationName)
	require.NoError(t, err)
	require.False(t, applied)
	var finished int64
	require.NoError(t, database.Raw("SELECT finished_at FROM legacy_time_rows WHERE id = 1").Row().Scan(&finished))
	require.Equal(t, int64(1797765386123), finished)

	require.NoError(t, database.Exec("DROP TRIGGER fail_created").Error)
	require.NoError(t, migrateSQLiteUnixTimes(database, models))
	var row legacyTimeRow
	require.NoError(t, database.First(&row, 1).Error)
	require.Equal(t, time.Unix(1797765386, 0).UTC(), row.CreatedAt)
	require.NotNil(t, row.FinishedAt)
	require.Equal(t, time.UnixMilli(1797765386123).UTC(), *row.FinishedAt)
}
