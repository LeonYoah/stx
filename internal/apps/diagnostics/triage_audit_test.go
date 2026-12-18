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
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestCollectTriageErrorGroupsOrdersByOccurrenceCount(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&SeatunnelErrorGroup{}, &SeatunnelErrorEvent{}); err != nil {
		t.Fatalf("migrate diagnostics tables: %v", err)
	}
	now := time.Now().UTC()
	recentLow := &SeatunnelErrorGroup{Fingerprint: "low", FingerprintVersion: "v1", Title: "low", OccurrenceCount: 2, FirstSeenAt: now.Add(-time.Hour), LastSeenAt: now, LastClusterID: 6}
	oldHigh := &SeatunnelErrorGroup{Fingerprint: "high", FingerprintVersion: "v1", Title: "high", OccurrenceCount: 99, FirstSeenAt: now.Add(-24 * time.Hour), LastSeenAt: now.Add(-time.Hour), LastClusterID: 6}
	if err := database.Create(recentLow).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(oldHigh).Error; err != nil {
		t.Fatal(err)
	}
	for _, item := range []*SeatunnelErrorEvent{
		{ErrorGroupID: recentLow.ID, Fingerprint: "low", ClusterID: 6, AgentID: "agent", OccurredAt: now},
		{ErrorGroupID: oldHigh.ID, Fingerprint: "high", ClusterID: 6, AgentID: "agent", OccurredAt: now.Add(-time.Hour)},
	} {
		if err := database.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	snapshot := &DiagnosticTriageSnapshot{Notes: []string{}}
	items := collectTriageErrorGroups(context.Background(), &Service{repo: NewRepository(database)}, 6, snapshot)
	if len(items) != 2 || items[0].OccurrenceCount != 99 || items[1].OccurrenceCount != 2 {
		t.Fatalf("error groups are not ordered by occurrence count: %#v", items)
	}
}

func TestGetClusterTriageRecordsAuditWithoutRawContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&audit.AuditLog{}); err != nil {
		t.Fatalf("migrate audit log: %v", err)
	}
	repo := audit.NewRepository(database)
	handler := &Handler{service: &Service{}, auditRepo: repo}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("GET", "/api/v1/diagnostics/triage/6", nil)
	c.Request.Header.Set("X-Request-ID", "request-triage-1")
	c.Request.Header.Set("X-STX-Client", "cli")
	c.Params = gin.Params{{Key: "id", Value: "6"}}
	auth.SetUserToContext(c, &auth.User{ID: 17, Username: "operator", IsActive: true})

	handler.GetClusterTriage(c)
	logs, total, err := repo.ListAuditLogs(c.Request.Context(), &audit.AuditLogFilter{Action: "diagnostics.triage.read", IncludeAll: true})
	if err != nil {
		t.Fatalf("list triage audit logs: %v", err)
	}
	if total != 1 || len(logs) != 1 {
		t.Fatalf("expected one triage audit log, total=%d len=%d", total, len(logs))
	}
	log := logs[0]
	if log.UserID == nil || *log.UserID != 17 || log.RiskLevel != "R0" || log.ClientType != "cli" || log.ResourceType != "cluster_triage" || log.ResourceID != "6" {
		t.Fatalf("unexpected triage audit linkage: %+v", log)
	}
	if _, exists := log.Details["logs"]; exists {
		t.Fatalf("triage audit details must not contain raw logs: %#v", log.Details)
	}
	if log.Details["result_status"] != "failed" {
		t.Fatalf("unavailable dependencies should record failed status: %#v", log.Details)
	}
}

func TestCollectTriageJobsRespectsActorScopeAndSeparateLimits(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.Exec(`CREATE TABLE sync_job_instances (
		id INTEGER PRIMARY KEY,
		task_id INTEGER,
		cluster_id INTEGER,
		platform_job_id TEXT,
		engine_job_id TEXT,
		status TEXT,
		error_message TEXT,
		started_at DATETIME,
		finished_at DATETIME,
		created_at DATETIME,
		updated_at DATETIME,
		created_by INTEGER,
		source TEXT
	)`).Error; err != nil {
		t.Fatalf("create sync_job_instances: %v", err)
	}
	now := time.Now().UTC()
	for i := 1; i <= 6; i++ {
		if err := database.Exec(
			`INSERT INTO sync_job_instances (id, task_id, cluster_id, status, error_message, created_at, updated_at, created_by) VALUES (?, ?, 6, 'running', '', ?, ?, 11)`,
			i, i, now, now.Add(time.Duration(i)*time.Second),
		).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Exec(
		`INSERT INTO sync_job_instances (id, task_id, cluster_id, status, error_message, created_at, updated_at, created_by, source) VALUES (7, 7, 6, 'failed', 'password=secret', ?, ?, 11, 'stx'), (8, 8, 6, 'failed', 'other user', ?, ?, 22, 'stx'), (9, 9, 7, 'running', '', ?, ?, 22, 'external')`,
		now, now, now, now, now, now,
	).Error; err != nil {
		t.Fatal(err)
	}
	service := &Service{repo: NewRepository(database)}
	snapshot := &DiagnosticTriageSnapshot{Notes: []string{}}
	jobs := collectTriageJobs(context.Background(), service, executionapp.Actor{UserID: 11, IsAdmin: false}, 6, snapshot)
	if !jobs.Available || jobs.Running != 6 || len(jobs.RunningItems) != 5 || jobs.Failed != 1 || len(jobs.FailedItems) != 1 {
		t.Fatalf("unexpected actor-scoped jobs summary: %+v", jobs)
	}
	if strings.Contains(jobs.FailedItems[0].ErrorMessage, "secret") {
		t.Fatalf("expected error message redacted: %s", jobs.FailedItems[0].ErrorMessage)
	}
}

func TestCollectK8sTriagePodEventsIncludesRecentOOMKilled(t *testing.T) {
	now := time.Now().UTC()
	events := collectK8sTriagePodEvents([]*k8s.PodInfo{
		{
			Name: "st-worker-0",
			Role: "worker",
			LastTerminated: &k8s.PodTerminationInfo{
				Reason:     "OOMKilled",
				ExitCode:   137,
				FinishedAt: now.Add(-5 * time.Minute),
			},
		},
	}, now)
	if len(events) != 1 || events[0].EventType != "OOMKilled" || events[0].ProcessName != "st-worker-0" {
		t.Fatalf("expected OOMKilled pod event, got %#v", events)
	}
}
