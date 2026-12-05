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

package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestListCriticalEventsFiringOnly(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&monitor.ProcessEvent{}, &host.Host{}, &cluster.Cluster{}); err != nil {
		t.Fatalf("migrate process events: %v", err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	events := []monitor.ProcessEvent{
		{ClusterID: 1, NodeID: 11, HostID: 21, EventType: monitor.EventTypeCrashed, CreatedAt: base},
		{ClusterID: 1, NodeID: 11, HostID: 21, EventType: monitor.EventTypeStarted, CreatedAt: base.Add(time.Minute)},
		{ClusterID: 1, NodeID: 12, HostID: 21, EventType: monitor.EventTypeCrashed, CreatedAt: base.Add(2 * time.Minute)},
		{ClusterID: 1, NodeID: 13, HostID: 22, EventType: monitor.EventTypeAgentOffline, CreatedAt: base.Add(3 * time.Minute)},
		{ClusterID: 1, NodeID: 13, HostID: 22, EventType: monitor.EventTypeAgentRecovered, CreatedAt: base.Add(4 * time.Minute)},
		{ClusterID: 1, NodeID: 14, HostID: 22, EventType: monitor.EventTypeAgentOffline, CreatedAt: base.Add(5 * time.Minute)},
		{ClusterID: 1, NodeID: 15, HostID: 23, EventType: monitor.EventTypeNodeOffline, CreatedAt: base.Add(6 * time.Minute)},
		{ClusterID: 1, NodeID: 15, HostID: 23, EventType: monitor.EventTypeNodeRecovered, CreatedAt: base.Add(7 * time.Minute)},
		{ClusterID: 1, NodeID: 0, HostID: 24, ProcessName: "pod-a", EventType: monitor.EventTypeNodeOffline, CreatedAt: base.Add(8 * time.Minute)},
		{ClusterID: 1, NodeID: 0, HostID: 24, ProcessName: "pod-a", EventType: monitor.EventTypeNodeRecovered, CreatedAt: base.Add(9 * time.Minute)},
		{ClusterID: 1, NodeID: 0, HostID: 24, ProcessName: "pod-b", EventType: monitor.EventTypeNodeOffline, CreatedAt: base.Add(10 * time.Minute)},
		{ClusterID: 1, NodeID: 16, HostID: 25, EventType: monitor.EventTypeNodeRestartRequested, CreatedAt: base.Add(11 * time.Minute)},
	}
	for i := range events {
		if err := database.Create(&events[i]).Error; err != nil {
			t.Fatalf("create event %d: %v", i, err)
		}
	}

	rows, total, err := NewRepository(database).ListCriticalEvents(context.Background(), &AlertEventQueryFilter{FiringOnly: true})
	if err != nil {
		t.Fatalf("list firing events: %v", err)
	}
	if total != 3 || len(rows) != 3 {
		t.Fatalf("expected 3 firing rows, total=%d rows=%+v", total, rows)
	}
	got := map[uint]monitor.ProcessEventType{}
	for _, row := range rows {
		got[row.NodeID] = row.EventType
		if row.EventType == monitor.EventTypeNodeRestartRequested {
			t.Fatalf("instant resolved event should not be firing: %+v", row)
		}
	}
	if got[12] != monitor.EventTypeCrashed || got[14] != monitor.EventTypeAgentOffline || got[0] != monitor.EventTypeNodeOffline {
		t.Fatalf("unexpected firing rows: %+v", rows)
	}
}

func TestListCriticalEventsFiringOnlyKeepsClusterFilterAcrossBranches(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&monitor.ProcessEvent{}, &host.Host{}, &cluster.Cluster{}); err != nil {
		t.Fatalf("migrate process events: %v", err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	events := []monitor.ProcessEvent{
		{ClusterID: 1, NodeID: 11, HostID: 21, EventType: monitor.EventTypeCrashed, CreatedAt: base},
		{ClusterID: 2, NodeID: 12, HostID: 22, EventType: monitor.EventTypeNodeOffline, CreatedAt: base.Add(time.Minute)},
		{ClusterID: 2, NodeID: 13, HostID: 23, EventType: monitor.EventTypeAgentOffline, CreatedAt: base.Add(2 * time.Minute)},
	}
	for i := range events {
		if err := database.Create(&events[i]).Error; err != nil {
			t.Fatalf("create event %d: %v", i, err)
		}
	}
	rows, total, err := NewRepository(database).ListCriticalEvents(context.Background(), &AlertEventQueryFilter{ClusterID: 1, FiringOnly: true})
	if err != nil {
		t.Fatalf("list firing events: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ClusterID != 1 {
		t.Fatalf("expected only cluster 1 firing row, total=%d rows=%+v", total, rows)
	}
}
