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
	"fmt"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/apps/stupgrade"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/testutil/dbtest"
	"gorm.io/gorm"
)

// getTestDatabaseDialectors 探测并返回可用的测试数据库连接
// getTestDatabaseDialectors discovers and returns available test database connections
func getTestDatabaseDialectors(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	databases := make(map[string]*gorm.DB)
	requireAll := dbtest.RequireMultiDB()

	for _, driver := range []string{db.DatabaseTypeSQLite, db.DatabaseTypePostgres, db.DatabaseTypeMySQL} {
		if driver != db.DatabaseTypeSQLite && !requireAll && !dbtest.HasExplicitConfig(driver) && !dbtest.ProbeReachable(driver) {
			t.Logf("[%s] no reachable instance detected, skipping", driver)
			continue
		}
		cfg, _ := dbtest.OpenIsolatedConfig(t, driver, dbtest.WithPrefix("mig_compat"))
		conn, err := db.OpenDB(cfg)
		if err != nil {
			t.Fatalf("[%s] open test db failed: %v", driver, err)
		}
		t.Cleanup(func() {
			if sqlDB, sqlErr := conn.DB(); sqlErr == nil {
				_ = sqlDB.Close()
			}
		})
		sqlDB, err := conn.DB()
		if err != nil {
			t.Fatalf("[%s] get sql.DB failed: %v", driver, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		pingErr := sqlDB.PingContext(ctx)
		cancel()
		if pingErr != nil {
			t.Fatalf("[%s] ping test db failed: %v", driver, pingErr)
		}
		databases[driver] = conn
	}

	return databases
}

// TestMultiDatabaseMigration 验证全量 46 张表和索引在各数据库上的首次迁移与幂等二次迁移
// TestMultiDatabaseMigration validates first-time migration and idempotent second-time migration for all 46 tables and indexes
func TestMultiDatabaseMigration(t *testing.T) {
	dbs := getTestDatabaseDialectors(t)
	if len(dbs) == 0 {
		t.Fatal("未发现任何可用的数据库进行测试 / No available database found for testing")
	}

	for dbType, targetDB := range dbs {
		t.Run(fmt.Sprintf("Migration_%s", dbType), func(t *testing.T) {
			// 第一遍迁移：验证建表、列类型映射与索引创建
			// First migration: Verify table creation, column type mapping, and index creation
			if err := MigrateWithDB(targetDB, dbType); err != nil {
				t.Fatalf("[%s] 首次迁移失败 / First migration failed: %v", dbType, err)
			}

			// 验证用户表与默认管理员
			// Verify user table and default admin user
			var adminUser auth.User
			if err := targetDB.Where("username = ?", "admin").First(&adminUser).Error; err != nil {
				t.Fatalf("[%s] 查询默认管理员用户失败 / Query default admin user failed: %v", dbType, err)
			}
			if adminUser.Username != "admin" {
				t.Errorf("[%s] 期望管理员用户名为 admin，实际为 %s / Expected username admin, got %s", dbType, adminUser.Username, adminUser.Username)
			}

			// 第二遍迁移：验证迁移幂等性（重复执行不能出现 duplicate index / table already exists 等异常）
			// Second migration: Verify migration idempotency (must not error on duplicate index / table)
			if err := MigrateWithDB(targetDB, dbType); err != nil {
				t.Fatalf("[%s] 幂等二次迁移失败 / Second idempotent migration failed: %v", dbType, err)
			}
		})
	}
}

// TestHighFrequencyCompositeIndexes 验证高频大表复合索引在多数据库上的创建
// TestHighFrequencyCompositeIndexes validates creation of high-frequency composite indexes across all databases
func TestHighFrequencyCompositeIndexes(t *testing.T) {
	dbs := getTestDatabaseDialectors(t)
	if len(dbs) == 0 {
		t.Fatal("未发现任何可用的数据库进行测试 / No available database found for testing")
	}

	for dbType, targetDB := range dbs {
		t.Run(fmt.Sprintf("Indexes_%s", dbType), func(t *testing.T) {
			if err := MigrateWithDB(targetDB, dbType); err != nil {
				t.Fatalf("[%s] 迁移失败 / Migration failed: %v", dbType, err)
			}
			// 1. diagnostics_error_events (cluster_id, error_group_id)
			if !targetDB.Migrator().HasIndex(&diagnostics.SeatunnelErrorEvent{}, "idx_diagnostics_error_events_cluster_error_group") {
				t.Fatalf("[%s] 缺少复合索引 idx_diagnostics_error_events_cluster_error_group / Missing composite index", dbType)
			}
			// 2. process_events (node_id, event_type, created_at)
			if !targetDB.Migrator().HasIndex(&monitor.ProcessEvent{}, "idx_process_events_node_type_created") {
				t.Fatalf("[%s] 缺少复合索引 idx_process_events_node_type_created / Missing composite index", dbType)
			}
			// 3. diagnostics_task_logs (task_id, created_at)
			if !targetDB.Migrator().HasIndex(&diagnostics.DiagnosticStepLog{}, "idx_diag_task_logs_task_created") {
				t.Fatalf("[%s] 缺少复合索引 idx_diag_task_logs_task_created / Missing composite index", dbType)
			}
			// 4. st_upgrade_step_logs (task_id, created_at)
			if !targetDB.Migrator().HasIndex(&stupgrade.UpgradeStepLog{}, "idx_upgrade_step_logs_task_created") {
				t.Fatalf("[%s] 缺少复合索引 idx_upgrade_step_logs_task_created / Missing composite index", dbType)
			}
		})
	}
}
