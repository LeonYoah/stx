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
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func indexCleanupDBConfig(t *testing.T, dialect string) config.DatabaseConfig {
	t.Helper()
	if dialect == db.DatabaseTypeSQLite {
		return config.DatabaseConfig{Enabled: true, Type: dialect, SQLitePath: filepath.Join(t.TempDir(), "indexes.db"), LogLevel: "silent"}
	}
	prefix := "TEST_" + strings.ToUpper(dialect) + "_"
	host, port := os.Getenv(prefix+"HOST"), os.Getenv(prefix+"PORT")
	if host == "" && port == "" {
		t.Skipf("%sHOST and %sPORT unset", prefix, prefix)
	}
	cfg := config.DatabaseConfig{Enabled: true, Type: dialect, Host: cmp.Or(host, "127.0.0.1"), LogLevel: "silent"}
	if dialect == db.DatabaseTypeMySQL {
		cfg.Port, cfg.Username, cfg.Password, cfg.Database = 3306, "root", "root", "stx_test"
	} else {
		cfg.Port, cfg.Username, cfg.Password, cfg.Database = 5432, "stx", "stx_password_2026", "stx"
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		require.NoError(t, err)
		cfg.Port = n
	}
	cfg.Username = cmp.Or(os.Getenv(prefix+"USER"), cfg.Username)
	cfg.Password = cmp.Or(os.Getenv(prefix+"PASSWORD"), cfg.Password)
	cfg.Database = cmp.Or(os.Getenv(prefix+"DB"), cfg.Database)
	admin, err := db.OpenDB(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.CloseDB(admin)) })
	cfg.Database = fmt.Sprintf("stx_index_cleanup_%d", time.Now().UnixNano())
	require.NoError(t, admin.Exec("CREATE DATABASE "+cfg.Database).Error)
	t.Cleanup(func() { assert.NoError(t, admin.Exec("DROP DATABASE "+cfg.Database).Error) })
	return cfg
}

func openIndexCleanupDB(t *testing.T, cfg config.DatabaseConfig) *gorm.DB {
	t.Helper()
	database, err := db.OpenDB(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.CloseDB(database)) })
	return database
}

func TestDropRedundantSyncJobIndexes(t *testing.T) {
	for _, dialect := range []string{db.DatabaseTypeSQLite, db.DatabaseTypeMySQL, db.DatabaseTypePostgres} {
		t.Run(dialect, func(t *testing.T) {
			database := openIndexCleanupDB(t, indexCleanupDBConfig(t, dialect))
			require.NoError(t, database.AutoMigrate(&SchemaFlag{}))
			require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
			requireCleanupFlag(t, database, false)
			require.NoError(t, database.AutoMigrate(&syncapp.JobInstance{}))
			requireRunTypeIndex(t, database)
			for _, tc := range []struct {
				name string
				run  func(*testing.T, *gorm.DB)
			}{
				{"cleanup", checkIndexCleanup},
				{"previously_cleaned", checkPreviouslyCleanedIndexes},
				{"missing_replacements", checkMissingReplacements},
				{"partial_failure", checkPartialDrop},
				{"concurrent_flag", checkConcurrentCleanupFlag},
			} {
				t.Run(tc.name, func(t *testing.T) {
					require.NoError(t, database.Where("name = ?", syncJobRedundantIndexCleanupMigrationName).Delete(&SchemaFlag{}).Error)
					tc.run(t, database)
				})
			}
		})
	}
}

func requireCleanupFlag(t *testing.T, database *gorm.DB, want bool) {
	t.Helper()
	applied, err := schemaMigrationApplied(database, syncJobRedundantIndexCleanupMigrationName)
	require.NoError(t, err)
	require.Equal(t, want, applied)
}

const runTypeIndex = "idx_sync_job_instances_run_type"

func requireRunTypeIndex(t *testing.T, database *gorm.DB) {
	t.Helper()
	indexes, err := database.Migrator().GetIndexes(&syncapp.JobInstance{})
	require.NoError(t, err)
	var names []string
	for _, index := range indexes {
		if slices.Equal(index.Columns(), []string{"run_type"}) {
			names = append(names, index.Name())
		}
	}
	require.Equal(t, []string{runTypeIndex}, names)
}

func checkPreviouslyCleanedIndexes(t *testing.T, database *gorm.DB) {
	job := &syncapp.JobInstance{}
	require.NoError(t, database.Migrator().DropIndex(job, runTypeIndex))
	const name = syncJobRedundantIndexCleanupMigrationName
	require.NoError(t, markSchemaMigrationApplied(database, name, "previous cleanup"))
	var before, after SchemaFlag
	require.NoError(t, database.Where("name = ?", name).Take(&before).Error)
	for range 2 {
		require.NoError(t, database.AutoMigrate(job))
		require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
		requireRunTypeIndex(t, database)
		require.False(t, database.Migrator().HasIndex(job, "idx_sync_job_instances_started_at"))
	}
	require.NoError(t, database.Where("name = ?", name).Take(&after).Error)
	require.Equal(t, before, after)
}

func checkIndexCleanup(t *testing.T, database *gorm.DB) {
	capture := newMigrationSQLCaptureLogger()
	database = database.Session(&gorm.Session{Logger: capture})
	legacyIndexColumns := map[string]string{
		"idx_sync_job_instances_task_id":                    "task_id",
		"idx_sync_job_instances_status":                     "status",
		"idx_sync_job_instances_cluster_id":                 "cluster_id",
		"idx_sync_job_instances_source":                     "source",
		"idx_sync_job_instances_external_ref":               "external_ref",
		"idx_sync_job_instances_job_mode":                   "job_mode",
		"idx_sync_job_instances_sync_state":                 "sync_state",
		"idx_sync_job_instances_task_deleted_at":            "task_deleted_at",
		"idx_sync_job_instances_recovered_from_instance_id": "recovered_from_instance_id",
		"idx_sync_job_instances_execution_id":               "execution_id",
		"idx_sync_job_instances_started_at":                 "started_at",
		"idx_sync_job_instances_created_by":                 "created_by",
	}
	require.Len(t, legacyIndexColumns, 12)
	require.Len(t, redundantSyncJobInstanceIndexes, 12)

	for idxName, col := range legacyIndexColumns {
		require.NoError(t, database.Exec(fmt.Sprintf("CREATE INDEX %s ON sync_job_instances (%s)", idxName, col)).Error)
		require.True(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, idxName), "expected legacy index %s to exist before cleanup", idxName)
	}

	capture.reset()
	require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
	assert.Equal(t, 12, capture.countContaining("DROP INDEX"))
	requireCleanupFlag(t, database, true)
	requireRunTypeIndex(t, database)

	for idxName := range legacyIndexColumns {
		assert.False(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, idxName), "expected redundant index %s to be dropped", idxName)
	}

	preservedIndexes := []string{
		"idx_cluster_engine_job",
		"idx_sync_jobs_status_updated",
		"idx_sync_jobs_status_finished",
		"idx_sync_jobs_task_status_id",
		"idx_sync_jobs_task_run_created",
		"idx_sync_jobs_extref_status",
		"idx_sync_jobs_cluster_status_run",
		"idx_sync_jobs_sort_started_id",
		"idx_sync_jobs_task_sort_started_id",
		"idx_sync_jobs_status_sort_started_id",
		"idx_sync_jobs_cluster_sort_started_id",
		"idx_sync_jobs_read_total_id",
		"idx_sync_jobs_write_total_id",
		"idx_sync_jobs_read_rate_id",
		"idx_sync_jobs_write_rate_id",
		"idx_sync_jobs_source_job_name_id",
		"idx_sync_job_instances_engine_job_id",
		"idx_sync_job_instances_platform_job_id",
		"idx_sync_job_instances_finished_at",
		"idx_sync_job_instances_created_at",
	}
	for _, idxName := range preservedIndexes {
		assert.True(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, idxName), "expected index %s to be preserved", idxName)
	}

	capture.reset()
	require.NoError(t, database.AutoMigrate(&syncapp.JobInstance{}))
	require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
	requireRunTypeIndex(t, database)
	assert.Zero(t, capture.countContaining("CREATE INDEX", runTypeIndex))
	assert.Zero(t, capture.countContaining("DROP INDEX"))

	var flag SchemaFlag
	require.NoError(t, database.Where("name = ?", syncJobRedundantIndexCleanupMigrationName).Take(&flag).Error)
	require.Contains(t, flag.Detail, "drop 12 ")
}

func checkMissingReplacements(t *testing.T, database *gorm.DB) {
	m := database.Migrator()
	job := &syncapp.JobInstance{}
	missing := map[string]string{
		"task_id":      "idx_sync_jobs_task_status_id",
		"status":       "idx_sync_jobs_status_updated",
		"cluster_id":   "idx_sync_jobs_cluster_status_run",
		"source":       "idx_sync_jobs_source_job_name_id",
		"external_ref": "idx_sync_jobs_extref_status",
		"started_at":   "idx_sync_jobs_sort_started_id",
	}
	for column, replacement := range missing {
		require.NoError(t, database.Exec(fmt.Sprintf("CREATE INDEX idx_sync_job_instances_%s ON sync_job_instances (%s)", column, column)).Error)
		require.NoError(t, m.DropIndex(job, replacement))
	}
	require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
	requireCleanupFlag(t, database, false)
	for column, replacement := range missing {
		require.True(t, m.HasIndex(job, "idx_sync_job_instances_"+column), column)
		require.NoError(t, m.CreateIndex(job, replacement))
	}
	require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
	requireCleanupFlag(t, database, true)
	for column := range missing {
		require.False(t, m.HasIndex(job, "idx_sync_job_instances_"+column), column)
	}
}

func checkPartialDrop(t *testing.T, database *gorm.DB) {
	const blocked = "idx_sync_job_instances_job_mode"
	const removed = "idx_sync_job_instances_created_by"
	require.NoError(t, database.Exec("CREATE INDEX "+blocked+" ON sync_job_instances (job_mode)").Error)
	require.NoError(t, database.Exec("CREATE INDEX "+removed+" ON sync_job_instances (created_by)").Error)
	var attempts int
	require.NoError(t, database.Callback().Raw().Before("gorm:raw").Register("test:drop_failure", func(tx *gorm.DB) {
		sql := tx.Statement.SQL.String()
		if !strings.HasPrefix(sql, "DROP INDEX") || !strings.Contains(sql, blocked) {
			return
		}
		attempts++
		if attempts == 1 {
			tx.AddError(errors.New("drop denied"))
		}
		if attempts == 2 {
			require.NoError(t, database.Migrator().DropIndex(&syncapp.JobInstance{}, blocked))
		}
	}))
	t.Cleanup(func() { require.NoError(t, database.Callback().Raw().Remove("test:drop_failure")) })
	require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
	requireCleanupFlag(t, database, false)
	require.True(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, blocked))
	require.False(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, removed))
	require.NoError(t, dropRedundantSyncJobIndexes(t.Context(), database))
	require.Equal(t, 3, attempts)
	requireCleanupFlag(t, database, true)
	require.False(t, database.Migrator().HasIndex(&syncapp.JobInstance{}, blocked))
}

func checkConcurrentCleanupFlag(t *testing.T, database *gorm.DB) {
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- markSyncJobIndexCleanupApplied(database)
		}()
	}
	close(start)
	for range 2 {
		assert.NoError(t, <-results)
	}
	requireCleanupFlag(t, database, true)
	untranslated := database.Session(&gorm.Session{})
	untranslated.Config.TranslateError = false
	require.NoError(t, markSyncJobIndexCleanupApplied(untranslated))
}

func TestIndexCleanupFlagRequiresConfirmedDuplicate(t *testing.T) {
	database := openTestSQLiteDB(t)
	require.NoError(t, database.AutoMigrate(&SchemaFlag{}))
	failure := gorm.ErrDuplicatedKey
	require.NoError(t, database.Callback().Create().Before("gorm:create").Register("test:flag_write", func(tx *gorm.DB) {
		if failure != nil {
			tx.AddError(failure)
		}
	}))
	require.ErrorIs(t, markSyncJobIndexCleanupApplied(database), gorm.ErrDuplicatedKey)
	failure = nil
	require.NoError(t, markSyncJobIndexCleanupApplied(database))
	failure = errors.New("write failed")
	require.ErrorIs(t, markSyncJobIndexCleanupApplied(database), failure)
	failure = gorm.ErrDuplicatedKey
	readErr := errors.New("read failed")
	require.NoError(t, database.Callback().Query().Before("gorm:query").Register("test:flag_read", func(tx *gorm.DB) { tx.AddError(readErr) }))
	err := markSyncJobIndexCleanupApplied(database)
	require.ErrorIs(t, err, readErr)
	require.ErrorIs(t, err, gorm.ErrDuplicatedKey)
}

func TestConcurrentSyncJobRunTypeIndexUpgrade(t *testing.T) {
	for _, dialect := range []string{db.DatabaseTypeSQLite, db.DatabaseTypeMySQL, db.DatabaseTypePostgres} {
		t.Run(dialect, func(t *testing.T) {
			cfg := indexCleanupDBConfig(t, dialect)
			first, second := openIndexCleanupDB(t, cfg), openIndexCleanupDB(t, cfg)
			require.NoError(t, MigrateWithDB(first, dialect))
			requireRunTypeIndex(t, first)
			requireCleanupFlag(t, first, true)
			require.NoError(t, first.Migrator().DropIndex(&syncapp.JobInstance{}, runTypeIndex))

			var attempts atomic.Int32
			release := make(chan struct{})
			waitForBoth := func(tx *gorm.DB) {
				sql := tx.Statement.SQL.String()
				if !strings.HasPrefix(sql, "CREATE INDEX") || !strings.Contains(sql, runTypeIndex) {
					return
				}
				if attempts.Add(1) == 2 {
					close(release)
				}
				select {
				case <-release:
				case <-time.After(30 * time.Second):
					tx.AddError(errors.New("both migrations must reach CREATE INDEX"))
				}
			}
			results := make(chan error, 2)
			for _, database := range []*gorm.DB{first, second} {
				require.NoError(t, database.Callback().Raw().Before("gorm:raw").Register("test:race_run_type", waitForBoth))
				go func() {
					if dialect == db.DatabaseTypeSQLite {
						results <- ensureSyncJobRunTypeIndex(database.WithContext(t.Context()))
					} else {
						results <- MigrateWithDB(database, dialect)
					}
				}()
			}
			for range 2 {
				assert.NoError(t, <-results)
			}
			requireRunTypeIndex(t, first)
			require.NoError(t, MigrateWithDB(second, dialect))
			require.Equal(t, int32(2), attempts.Load())
			requireRunTypeIndex(t, second)
		})
	}
}

func TestSyncJobRunTypeIndexCreationErrors(t *testing.T) {
	for _, dialect := range []string{db.DatabaseTypeSQLite, db.DatabaseTypeMySQL, db.DatabaseTypePostgres} {
		t.Run(dialect, func(t *testing.T) {
			database := openIndexCleanupDB(t, indexCleanupDBConfig(t, dialect))
			job := &syncapp.JobInstance{}
			require.NoError(t, database.AutoMigrate(job))
			require.NoError(t, database.Migrator().DropIndex(job, runTypeIndex))
			var failure error = gorm.ErrDuplicatedKey
			if dialect == db.DatabaseTypeMySQL {
				failure = &mysql.MySQLError{Number: 1061}
			}
			const callback = "test:index_failure"
			require.NoError(t, database.Callback().Raw().Before("gorm:raw").Register(callback, func(tx *gorm.DB) {
				if !strings.HasPrefix(tx.Statement.SQL.String(), "CREATE INDEX") {
					return
				}
				if failure != nil {
					tx.AddError(failure)
				} else {
					tx.Statement.SQL.WriteString(" INVALID SYNTAX")
				}
			}))
			require.ErrorIs(t, MigrateWithDB(database, dialect), failure)
			failure = nil
			require.ErrorContains(t, MigrateWithDB(database, dialect), "syntax")
			require.NoError(t, database.Callback().Raw().Remove(callback))
			denied := errors.New("permission denied")
			require.NoError(t, database.Callback().Raw().After("gorm:raw").Register("test:index_denied", func(tx *gorm.DB) {
				if strings.HasPrefix(tx.Statement.SQL.String(), "CREATE INDEX") {
					tx.AddError(denied)
				}
			}))
			require.ErrorIs(t, MigrateWithDB(database, dialect), denied)
			requireRunTypeIndex(t, database)
		})
	}
}
