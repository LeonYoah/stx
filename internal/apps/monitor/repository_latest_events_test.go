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
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestListLatestEventsByTypesUsesCreatedAtThenID(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&ProcessEvent{}); err != nil {
		t.Fatalf("migrate process events: %v", err)
	}
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	events := []ProcessEvent{
		{ClusterID: 1, NodeID: 1, HostID: 1, EventType: EventTypeStarted, ProcessName: "worker", CreatedAt: base.Add(2 * time.Hour)},
		{ClusterID: 1, NodeID: 1, HostID: 1, EventType: EventTypeStarted, ProcessName: "worker", CreatedAt: base},
	}
	for index := range events {
		if err := database.Create(&events[index]).Error; err != nil {
			t.Fatalf("create event %d: %v", index, err)
		}
	}
	repo := NewRepository(database)
	latest, err := repo.ListLatestEventsByTypes(context.Background(), 1, []ProcessEventType{EventTypeStarted})
	if err != nil {
		t.Fatalf("list latest events: %v", err)
	}
	if len(latest) != 1 {
		t.Fatalf("expected one latest event, got %d", len(latest))
	}
	if latest[0].ID != events[0].ID {
		t.Fatalf("expected newest created_at event %d, got %d", events[0].ID, latest[0].ID)
	}
}
