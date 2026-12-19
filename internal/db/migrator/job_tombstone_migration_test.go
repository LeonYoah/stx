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
	"testing"

	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"gorm.io/gorm"
)

func TestJobTombstoneMigrationAddsFieldsAndIndexesIdempotently(t *testing.T) {
	databases := getTestDatabaseDialectors(t)
	if len(databases) == 0 {
		t.Fatal("未发现可用数据库")
	}

	for dbType, database := range databases {
		t.Run(fmt.Sprintf("%s", dbType), func(t *testing.T) {
			if err := MigrateWithDB(database, dbType); err != nil {
				t.Fatalf("首次迁移失败: %v", err)
			}
			assertJobTombstoneSchema(t, database)
			if err := MigrateWithDB(database, dbType); err != nil {
				t.Fatalf("重复迁移失败: %v", err)
			}
			assertJobTombstoneSchema(t, database)
		})
	}
}

func assertJobTombstoneSchema(t *testing.T, database *gorm.DB) {
	t.Helper()
	migrator := database.Migrator()
	if !migrator.HasColumn(&syncapp.JobTombstone{}, "job_instance_id") {
		t.Fatal("缺少 job_instance_id 字段")
	}
	if !migrator.HasColumn(&syncapp.JobTombstone{}, "job_name") {
		t.Fatal("缺少 job_name 字段")
	}
	if !migrator.HasIndex(&syncapp.JobTombstone{}, "idx_sync_job_tombstones_instance") {
		t.Fatal("缺少 idx_sync_job_tombstones_instance 索引")
	}
	if !migrator.HasIndex(&syncapp.JobTombstone{}, "idx_sync_job_tombstone") {
		t.Fatal("缺少 idx_sync_job_tombstone 唯一索引")
	}
}
