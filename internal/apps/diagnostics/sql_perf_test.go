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

package diagnostics

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestSQLQueryCount_TroubleshootingMemoriesNoWriteOnRepeatRead(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&TroubleshootingMemory{}); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}

	var writes atomic.Int64
	incWrite := func(_ *gorm.DB) { writes.Add(1) }
	for _, register := range []func(string, func(*gorm.DB)) error{
		database.Callback().Create().After("gorm:create").Register,
		database.Callback().Update().After("gorm:update").Register,
		database.Callback().Delete().After("gorm:delete").Register,
	} {
		if err := register("diag_sql_perf_w", incWrite); err != nil {
			t.Fatalf("register write callback failed: %v", err)
		}
	}

	service := NewServiceWithRepository(NewRepository(database), nil, nil, nil)
	ctx := context.Background()

	if _, _, err := service.ListTroubleshootingMemories(ctx, &TroubleshootingMemoryQuery{Page: 1, PageSize: 20}); err != nil {
		t.Fatalf("first ListTroubleshootingMemories failed: %v", err)
	}

	writes.Store(0)
	if _, _, err := service.ListTroubleshootingMemories(ctx, &TroubleshootingMemoryQuery{Page: 1, PageSize: 20}); err != nil {
		t.Fatalf("second ListTroubleshootingMemories failed: %v", err)
	}
	if w := writes.Load(); w != 0 {
		t.Fatalf("repeat ListTroubleshootingMemories executed %d writes, want 0", w)
	}
}
