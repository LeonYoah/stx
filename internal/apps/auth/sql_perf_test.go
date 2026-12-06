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

package auth

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestSQLQueryCount_ListCLITokensAndThrottleLastUsedAt(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&User{}, &CLIToken{}); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}

	user := &User{Username: "perf-user", IsActive: true, IsAdmin: true}
	if err := database.Create(user).Error; err != nil {
		t.Fatalf("create user failed: %v", err)
	}

	now := time.Now().UTC()
	var firstRaw string
	for i := 0; i < 10; i++ {
		issued, issueErr := IssueNamedCLIToken(database, user, fmt.Sprintf("tok-%d", i), "7d", now)
		if issueErr != nil {
			t.Fatalf("issue token failed: %v", issueErr)
		}
		if i == 0 {
			firstRaw = issued.Token
		}
	}

	var queries atomic.Int64
	var updates atomic.Int64
	if err := database.Callback().Query().After("gorm:query").Register("auth_sql_perf_q", func(_ *gorm.DB) {
		queries.Add(1)
	}); err != nil {
		t.Fatalf("register query callback failed: %v", err)
	}
	if err := database.Callback().Update().After("gorm:update").Register("auth_sql_perf_u", func(_ *gorm.DB) {
		updates.Add(1)
	}); err != nil {
		t.Fatalf("register update callback failed: %v", err)
	}

	queries.Store(0)
	tokens, total, counts, err := ListCLITokens(database, CLITokenFilter{Page: 1, PageSize: 20}, now)
	if err != nil {
		t.Fatalf("ListCLITokens failed: %v", err)
	}
	if total != 10 || len(tokens) != 10 || counts.Active != 10 {
		t.Fatalf("unexpected token list result: total=%d len=%d active=%d", total, len(tokens), counts.Active)
	}
	if q := queries.Load(); q > 2 {
		t.Fatalf("ListCLITokens executed %d SQL queries, want <= 2", q)
	}

	updates.Store(0)
	for i := 0; i < 5; i++ {
		if _, _, authErr := AuthenticateCLIToken(database, firstRaw, now.Add(time.Duration(i)*time.Second)); authErr != nil {
			t.Fatalf("AuthenticateCLIToken failed on call %d: %v", i, authErr)
		}
	}
	if u := updates.Load(); u != 1 {
		t.Fatalf("5 AuthenticateCLIToken calls within 60s executed %d UPDATEs, want 1", u)
	}
}
