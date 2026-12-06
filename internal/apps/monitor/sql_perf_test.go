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

package monitor

import (
	"context"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"
)

func TestSQLQueryCount_GetEventStats(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	types := []ProcessEventType{
		EventTypeStarted,
		EventTypeStopped,
		EventTypeCrashed,
		EventTypeRestarted,
		EventTypeRestartFailed,
		EventTypeRestartLimitReached,
		EventTypeNodeOffline,
		EventTypeNodeRecovered,
	}
	for i := 0; i < 40; i++ {
		ev := &ProcessEvent{
			ClusterID: 1,
			NodeID:    uint(i%4 + 1),
			HostID:    uint(i%2 + 1),
			EventType: types[i%len(types)],
		}
		if err := database.Create(ev).Error; err != nil {
			t.Fatalf("create event failed: %v", err)
		}
	}

	var count atomic.Int64
	inc := func(_ *gorm.DB) { count.Add(1) }
	if err := database.Callback().Query().After("gorm:query").Register("monitor_sql_perf_q", inc); err != nil {
		t.Fatalf("register query callback failed: %v", err)
	}
	if err := database.Callback().Row().After("gorm:row").Register("monitor_sql_perf_r", inc); err != nil {
		t.Fatalf("register row callback failed: %v", err)
	}

	service := NewService(NewRepository(database))
	count.Store(0)
	stats, err := service.GetEventStats(ctx, 1, nil)
	if err != nil {
		t.Fatalf("GetEventStats failed: %v", err)
	}
	if stats[EventTypeCrashed] != 5 {
		t.Fatalf("expected 5 crashed events, got %d", stats[EventTypeCrashed])
	}
	if q := count.Load(); q != 1 {
		t.Fatalf("GetEventStats executed %d SQL queries, want 1", q)
	}
}
