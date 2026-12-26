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

package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestMonitoringAuditMiddlewareRecordsSuccessfulCLIWrite(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&audit.AuditLog{}); err != nil {
		t.Fatalf("migrate audit log: %v", err)
	}
	repo := audit.NewRepository(database)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 7, Username: "admin"})
		c.Next()
	})
	router.Use(monitoringAuditMiddleware(repo))
	router.PUT("/api/v1/monitoring/cluster-rules/:key", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"key": "node_offline"}})
	})

	request := httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/cluster-rules/node_offline", nil)
	request.Header.Set("X-STX-Client", "cli")
	request.Header.Set("X-Request-ID", "request-monitoring-audit")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("unexpected response status: %d", response.Code)
	}

	logs, total, err := repo.ListAuditLogs(request.Context(), &audit.AuditLogFilter{RequestID: "request-monitoring-audit", IncludeAll: true})
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	if total != 1 || len(logs) != 1 {
		t.Fatalf("expected one monitoring audit row, total=%d logs=%+v", total, logs)
	}
	item := logs[0]
	if item.Action != "update" || item.ResourceType != "monitoring_cluster_rule" || item.ResourceID != "node_offline" || item.ClientType != "cli" || item.UserID == nil || *item.UserID != 7 {
		t.Fatalf("unexpected monitoring audit row: %+v", item)
	}
	if item.Details["operation_id"] != "monitoring.cluster-rule.update" || item.ResultStatus != "succeeded" || item.RiskLevel != "R1" {
		t.Fatalf("monitoring audit links are incomplete: %+v", item)
	}
}

func TestMonitoringAuditMiddlewareSkipsFailedWrite(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&audit.AuditLog{}); err != nil {
		t.Fatalf("migrate audit log: %v", err)
	}
	repo := audit.NewRepository(database)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(monitoringAuditMiddleware(repo))
	router.POST("/api/v1/monitoring/alert-policies", func(c *gin.Context) {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid"})
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alert-policies", nil))
	logs, total, err := repo.ListAuditLogs(t.Context(), &audit.AuditLogFilter{IncludeAll: true})
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	if total != 0 || len(logs) != 0 {
		t.Fatalf("failed monitoring write must not be recorded as success: total=%d logs=%+v", total, logs)
	}
}

func TestMonitoringAuditMiddlewareRecordsEnvironmentOverrideRoutesAndEnv(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&audit.AuditLog{}); err != nil {
		t.Fatalf("migrate audit log: %v", err)
	}
	repo := audit.NewRepository(database)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 9, Username: "admin"})
		c.Next()
	})
	router.Use(monitoringAuditMiddleware(repo))
	router.PUT("/api/v1/monitoring/cluster-rules/:key/environments/:env", func(c *gin.Context) {
		c.Set(monitoringapp.AuditEnvironmentContextKey, c.Param("env"))
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true}})
	})
	router.DELETE("/api/v1/monitoring/cluster-rules/:key/environments/:env", func(c *gin.Context) {
		c.Set(monitoringapp.AuditEnvironmentContextKey, c.Param("env"))
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true}})
	})

	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/cluster-rules/node_offline/environments/prod", nil)
	putReq.Header.Set("X-Request-ID", "req-env-put")
	putResp := httptest.NewRecorder()
	router.ServeHTTP(putResp, putReq)
	if putResp.Code != http.StatusOK {
		t.Fatalf("unexpected PUT status: %d", putResp.Code)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/cluster-rules/node_offline/environments/test", nil)
	delReq.Header.Set("X-Request-ID", "req-env-del")
	delResp := httptest.NewRecorder()
	router.ServeHTTP(delResp, delReq)
	if delResp.Code != http.StatusOK {
		t.Fatalf("unexpected DELETE status: %d", delResp.Code)
	}

	putLogs, putTotal, err := repo.ListAuditLogs(putReq.Context(), &audit.AuditLogFilter{RequestID: "req-env-put", IncludeAll: true})
	if err != nil || putTotal != 1 || len(putLogs) != 1 {
		t.Fatalf("expected one PUT audit log: total=%d err=%v", putTotal, err)
	}
	item := putLogs[0]
	if item.Action != "update" || item.ResourceType != "monitoring_cluster_rule_override" || item.ResourceID != "node_offline/prod" || item.Environment != "prod" {
		t.Fatalf("unexpected PUT audit log: %+v", item)
	}
	if item.Details["operation_id"] != "monitoring.cluster-rule-env-override.update" || item.Details["environment"] != "prod" {
		t.Fatalf("unexpected PUT audit details: %+v", item.Details)
	}

	delLogs, delTotal, err := repo.ListAuditLogs(delReq.Context(), &audit.AuditLogFilter{RequestID: "req-env-del", IncludeAll: true})
	if err != nil || delTotal != 1 || len(delLogs) != 1 {
		t.Fatalf("expected one DELETE audit log: total=%d err=%v", delTotal, err)
	}
	delItem := delLogs[0]
	if delItem.Action != "delete" || delItem.ResourceType != "monitoring_cluster_rule_override" || delItem.ResourceID != "node_offline/test" || delItem.Environment != "test" {
		t.Fatalf("unexpected DELETE audit log: %+v", delItem)
	}
	if delItem.Details["operation_id"] != "monitoring.cluster-rule-env-override.delete" || delItem.Details["environment"] != "test" {
		t.Fatalf("unexpected DELETE audit details: %+v", delItem.Details)
	}
}
