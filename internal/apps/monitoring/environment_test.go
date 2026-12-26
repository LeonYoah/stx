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
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func ptrFloat64(value float64) *float64 {
	return &value
}

func createMonitoringTestCluster(t *testing.T, repo *Repository, name, env string) *clusterapp.Cluster {
	t.Helper()
	item := &clusterapp.Cluster{
		Name:           name,
		Description:    "env test cluster",
		DeploymentMode: clusterapp.DeploymentModeHybrid,
		Version:        "2.3.13",
		Status:         clusterapp.ClusterStatusRunning,
		InstallDir:     "/tmp/seatunnel",
		Environment:    env,
		CreatedBy:      1,
	}
	require.NoError(t, repo.db.Create(item).Error)
	return item
}

func newMonitoringEnvTestRouter(service *Service, lastAuditEnv *string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		switch c.GetHeader("X-Test-Role") {
		case "admin":
			auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsAdmin: true})
		case "member":
			auth.SetUserToContext(c, &auth.User{ID: 2, Username: "member", IsAdmin: false})
		}
		c.Next()
		if lastAuditEnv != nil {
			*lastAuditEnv = c.GetString(AuditEnvironmentContextKey)
		}
	})
	h := NewHandler(service)
	router.GET("/api/v1/monitoring/alert-instances", h.ListAlertInstances)
	router.POST("/api/v1/monitoring/alert-instances/:id/ack", h.AcknowledgeAlertInstance)
	router.POST("/api/v1/monitoring/alert-instances/:id/silence", h.SilenceAlertInstance)
	router.POST("/api/v1/monitoring/alert-instances/:id/close", h.CloseAlertInstance)
	router.GET("/api/v1/monitoring/notification-deliveries", h.ListNotificationDeliveries)
	router.GET("/api/v1/monitoring/cluster-rules", h.ListClusterRuleViews)
	router.GET("/api/v1/monitoring/cluster-rules/:key", h.GetClusterRuleView)
	router.PUT("/api/v1/monitoring/cluster-rules/:key", h.PutClusterRule)
	router.DELETE("/api/v1/monitoring/cluster-rules/:key", h.DeleteClusterRule)
	router.PUT("/api/v1/monitoring/cluster-rules/:key/environments/:env", h.PutClusterRuleEnvironmentOverride)
	router.DELETE("/api/v1/monitoring/cluster-rules/:key/environments/:env", h.DeleteClusterRuleEnvironmentOverride)
	router.PUT("/api/v1/monitoring/cluster-rules/:key/clusters/:clusterId", h.PutClusterRuleOverride)
	router.DELETE("/api/v1/monitoring/cluster-rules/:key/clusters/:clusterId", h.DeleteClusterRuleOverride)
	router.PUT("/api/v1/monitoring/alert-notification-defaults", h.PutAlertNotificationDefaults)
	router.POST("/api/v1/monitoring/notification-channels", h.CreateNotificationChannel)
	router.PUT("/api/v1/monitoring/notification-channels/:id", h.UpdateNotificationChannel)
	router.DELETE("/api/v1/monitoring/notification-channels/:id", h.DeleteNotificationChannel)
	return router
}

func doEnvJSONReq(t *testing.T, router http.Handler, method, path, role, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestClusterRuleThreeLayerEnvironmentPrecedence(t *testing.T) {
	service, repo, unsetCluster, ctx := setupMonitoringAlertPolicyService(t)
	devCluster := createMonitoringTestCluster(t, repo, "dev-c", "dev")
	prodClusterA := createMonitoringTestCluster(t, repo, "prod-a", "prod")
	prodClusterB := createMonitoringTestCluster(t, repo, "prod-b", "prod")

	chGlobal := &NotificationChannel{Name: "global-ch", Type: NotificationChannelTypeWebhook, Enabled: true, Endpoint: "http://global.example.com"}
	chProd := &NotificationChannel{Name: "prod-ch", Type: NotificationChannelTypeWebhook, Enabled: true, Endpoint: "http://prod.example.com"}
	chCluster := &NotificationChannel{Name: "cluster-ch", Type: NotificationChannelTypeWebhook, Enabled: true, Endpoint: "http://cluster.example.com"}
	require.NoError(t, repo.CreateNotificationChannel(ctx, chGlobal))
	require.NoError(t, repo.CreateNotificationChannel(ctx, chProd))
	require.NoError(t, repo.CreateNotificationChannel(ctx, chCluster))

	globalChannels, _ := marshalAlertPolicyChannelIDs([]uint{chGlobal.ID})
	prodChannels, _ := marshalAlertPolicyChannelIDs([]uint{chProd.ID})
	clusterChannels, _ := marshalAlertPolicyChannelIDs([]uint{chCluster.ID})

	severityCritical := string(AlertSeverityCritical)
	severityWarning := string(AlertSeverityWarning)

	_, err := service.SaveClusterRuleConfig(ctx, "cpu_usage_high", &clusterRuleFields{
		Enabled:        ptrBool(true),
		Threshold:      ptrFloat64(85),
		ForSeconds:     ptrInt(600),
		Severity:       &severityWarning,
		NotifyMode:     clusterRuleNotifyModeCustom,
		ChannelIDsJSON: globalChannels,
	})
	require.NoError(t, err)

	_, err = service.SaveClusterRuleEnvironmentOverride(ctx, "cpu_usage_high", "prod", &clusterRuleFields{
		Threshold:      ptrFloat64(70),
		ForSeconds:     ptrInt(300),
		Severity:       &severityCritical,
		NotifyMode:     clusterRuleNotifyModeCustom,
		ChannelIDsJSON: prodChannels,
	})
	require.NoError(t, err)

	_, err = service.SaveClusterRuleEnvironmentOverride(ctx, "cpu_usage_high", "dev", &clusterRuleFields{
		Enabled:   ptrBool(false),
		Threshold: ptrFloat64(95),
	})
	require.NoError(t, err)

	_, err = service.SaveClusterRuleOverride(ctx, "cpu_usage_high", prodClusterA.ID, &clusterRuleFields{
		Threshold:      ptrFloat64(60),
		NotifyMode:     clusterRuleNotifyModeCustom,
		ChannelIDsJSON: clusterChannels,
	})
	require.NoError(t, err)

	unsetResolved, err := service.ResolveClusterRule(ctx, "cpu_usage_high", unsetCluster.ID)
	require.NoError(t, err)
	require.True(t, unsetResolved.Enabled)
	require.InDelta(t, 85, *unsetResolved.Threshold, 1e-9)
	require.Equal(t, 600, unsetResolved.ForSeconds)
	require.Equal(t, AlertSeverityWarning, unsetResolved.Severity)
	require.Equal(t, []uint{chGlobal.ID}, unsetResolved.ChannelIDs)

	devResolved, err := service.ResolveClusterRule(ctx, "cpu_usage_high", devCluster.ID)
	require.NoError(t, err)
	require.False(t, devResolved.Enabled)
	require.InDelta(t, 95, *devResolved.Threshold, 1e-9)
	require.Equal(t, 600, devResolved.ForSeconds)
	require.Equal(t, []uint{chGlobal.ID}, devResolved.ChannelIDs)

	prodBResolved, err := service.ResolveClusterRule(ctx, "cpu_usage_high", prodClusterB.ID)
	require.NoError(t, err)
	require.True(t, prodBResolved.Enabled)
	require.InDelta(t, 70, *prodBResolved.Threshold, 1e-9)
	require.Equal(t, 300, prodBResolved.ForSeconds)
	require.Equal(t, AlertSeverityCritical, prodBResolved.Severity)
	require.Equal(t, []uint{chProd.ID}, prodBResolved.ChannelIDs)

	prodAResolved, err := service.ResolveClusterRule(ctx, "cpu_usage_high", prodClusterA.ID)
	require.NoError(t, err)
	require.True(t, prodAResolved.Enabled)
	require.InDelta(t, 60, *prodAResolved.Threshold, 1e-9)
	require.Equal(t, 300, prodAResolved.ForSeconds)
	require.Equal(t, AlertSeverityCritical, prodAResolved.Severity)
	require.Equal(t, []uint{chCluster.ID}, prodAResolved.ChannelIDs)

	view, err := service.GetClusterRuleView(ctx, "cpu_usage_high")
	require.NoError(t, err)
	require.Len(t, view.EnvironmentOverrides, 2)
	require.Equal(t, "dev", view.EnvironmentOverrides[0].Environment)
	require.Equal(t, "prod", view.EnvironmentOverrides[1].Environment)
	require.Equal(t, AlertSeverityCritical, view.EnvironmentOverrides[1].Effective.Severity)
	require.InDelta(t, 70, *view.EnvironmentOverrides[1].Effective.Threshold, 1e-9)
	require.Len(t, view.Overrides, 1)
	require.Equal(t, "prod", view.Overrides[0].ClusterEnvironment)
	require.InDelta(t, 60, *view.Overrides[0].Effective.Threshold, 1e-9)
	require.Equal(t, 300, view.Overrides[0].Effective.ForSeconds)

	evaluator := &MetricEvaluator{service: service}
	groups, err := evaluator.buildManagedRuleGroups(ctx)
	require.NoError(t, err)
	require.Len(t, groups.Groups, 1)
	var cpuRules []string
	for _, r := range groups.Groups[0].Rules {
		if r.Alert == "cpu_usage_high" {
			cpuRules = append(cpuRules, r.Expr)
		}
	}
	require.Len(t, cpuRules, 3)
	require.Contains(t, cpuRules[0], fmt.Sprintf(`cluster_id!~"%d|%d|%d"`, devCluster.ID, prodClusterA.ID, prodClusterB.ID))
	require.Contains(t, strings.Join(cpuRules, "\n"), fmt.Sprintf(`cluster_id="%d"`, prodClusterA.ID))
	require.Contains(t, strings.Join(cpuRules, "\n"), fmt.Sprintf(`cluster_id="%d"`, prodClusterB.ID))
	require.NotContains(t, strings.Join(cpuRules[1:], "\n"), fmt.Sprintf(`cluster_id="%d"`, devCluster.ID))

	require.NoError(t, service.DeleteClusterRuleEnvironmentOverride(ctx, "cpu_usage_high", "prod"))
	prodBAfterDelete, err := service.ResolveClusterRule(ctx, "cpu_usage_high", prodClusterB.ID)
	require.NoError(t, err)
	require.InDelta(t, 85, *prodBAfterDelete.Threshold, 1e-9)
	require.Equal(t, AlertSeverityWarning, prodBAfterDelete.Severity)

	_, err = service.SaveClusterRuleEnvironmentOverride(ctx, "stx_server_memory_high", "prod", &clusterRuleFields{Enabled: ptrBool(false)})
	require.ErrorIs(t, err, ErrClusterRuleUnsupportedField)
}

func TestClusterRuleEnvironmentOverrideCRUD(t *testing.T) {
	_, repo, _, ctx := setupMonitoringAlertPolicyService(t)

	row := &ClusterRuleEnvironmentOverride{
		RuleKey:     "memory_usage_high",
		Environment: "test",
		Enabled:     ptrBool(true),
		Threshold:   ptrFloat64(82),
	}
	require.NoError(t, repo.UpsertClusterRuleEnvironmentOverride(ctx, row))

	got, err := repo.GetClusterRuleEnvironmentOverride(ctx, "memory_usage_high", "test")
	require.NoError(t, err)
	require.NotNil(t, got)
	require.InDelta(t, 82, *got.Threshold, 1e-9)

	row2 := &ClusterRuleEnvironmentOverride{
		RuleKey:     "memory_usage_high",
		Environment: "test",
		Enabled:     ptrBool(false),
		Threshold:   ptrFloat64(90),
	}
	require.NoError(t, repo.UpsertClusterRuleEnvironmentOverride(ctx, row2))

	list, err := repo.ListClusterRuleEnvironmentOverrides(ctx, "memory_usage_high")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.False(t, *list[0].Enabled)
	require.InDelta(t, 90, *list[0].Threshold, 1e-9)

	require.NoError(t, repo.DeleteClusterRuleEnvironmentOverride(ctx, "memory_usage_high", "test"))
	missing, err := repo.GetClusterRuleEnvironmentOverride(ctx, "memory_usage_high", "test")
	require.NoError(t, err)
	require.Nil(t, missing)
}

func TestNotificationMessagesCarryEnvironmentTags(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	policy := &AlertPolicy{ID: 5, Name: "CPU High", Severity: AlertSeverityCritical, TemplateKey: "cpu_usage_high"}

	cases := []struct {
		env    string
		prefix string
		label  string
	}{
		{env: "prod", prefix: "[生产]", label: "生产"},
		{env: "test", prefix: "[测试]", label: "测试"},
		{env: "dev", prefix: "[开发]", label: "开发"},
	}

	for _, tc := range cases {
		t.Run("remote_"+tc.env, func(t *testing.T) {
			rec := &RemoteAlertRecord{
				Fingerprint: "fp-1",
				ClusterID:   "7",
				ClusterName: "c7",
				AlertName:   "cpu_usage_high",
				Severity:    "critical",
				Status:      "firing",
				StartsAt:    now.Unix(),
			}
			fields := buildRemoteAlertMessageFieldsForEnv(rec, NotificationDeliveryEventTypeFiring, tc.env)
			require.Equal(t, "集群", fields[1].Label)
			require.Equal(t, "环境", fields[2].Label)
			require.Equal(t, tc.label, fields[2].Value)

			title := buildRemoteAlertMessageTitleForEnv(rec, NotificationDeliveryEventTypeFiring, tc.env)
			require.True(t, strings.HasPrefix(title, tc.prefix))

			html := buildRemoteAlertMessageHTMLForEnv(rec, NotificationDeliveryEventTypeFiring, tc.env)
			require.Contains(t, html, tc.prefix)
			require.Contains(t, html, ">环境<")
			require.Contains(t, html, tc.label)

			wh, err := buildManagedRemoteAlertPolicyPayloadForEnv(&NotificationChannel{Type: NotificationChannelTypeWebhook}, rec, policy, NotificationDeliveryEventTypeFiring, nil, tc.env)
			require.NoError(t, err)
			alertMap := wh.(map[string]interface{})["alert"].(map[string]interface{})
			require.Equal(t, tc.env, alertMap["environment"])

			feishu, err := buildManagedRemoteAlertPolicyPayloadForEnv(&NotificationChannel{Type: NotificationChannelTypeFeishu}, rec, policy, NotificationDeliveryEventTypeFiring, nil, tc.env)
			require.NoError(t, err)
			content := feishu.(map[string]interface{})["content"].(map[string]string)["text"]
			require.True(t, strings.HasPrefix(content, tc.prefix))
			require.Contains(t, content, "环境："+tc.label)
		})

		t.Run("local_"+tc.env, func(t *testing.T) {
			ev := &monitor.ProcessEvent{
				ID:        1,
				ClusterID: 7,
				EventType: monitor.EventTypeNodeOffline,
				CreatedAt: now,
			}
			fields := buildLocalAlertPolicyMessageFieldsForEnv(ev, nil, "c7", tc.env, policy, NotificationDeliveryEventTypeFiring)
			require.Equal(t, "集群", fields[1].Label)
			require.Equal(t, "环境", fields[2].Label)
			require.Equal(t, tc.label, fields[2].Value)

			wh, err := buildLocalAlertPolicyPayloadForEnv(&NotificationChannel{Type: NotificationChannelTypeWebhook}, ev, nil, "c7", tc.env, policy, NotificationDeliveryEventTypeFiring, nil)
			require.NoError(t, err)
			payloadMap := wh.(map[string]interface{})
			require.True(t, strings.HasPrefix(payloadMap["title"].(string), tc.prefix))
			require.Equal(t, tc.env, payloadMap["alert"].(map[string]interface{})["environment"])
		})

		t.Run("sync_"+tc.env, func(t *testing.T) {
			ep := &SyncAlertEpisode{
				ID:              11,
				Scope:           SyncAlertEpisodeScopeTask,
				TaskID:          3,
				TaskName:        "orders",
				ClusterID:       7,
				ClusterName:     "c7",
				RuleKey:         syncalert.RuleJobFailed,
				Severity:        AlertSeverityCritical,
				OccurrenceCount: 1,
				FirstFiredAt:    now,
				LastOccurredAt:  now,
			}
			msg := buildSyncAlertMessageForEnv(ep, policy, NotificationDeliveryEventTypeFiring, nil, now, false, tc.env)
			wh, err := msg.Build(&NotificationChannel{Type: NotificationChannelTypeWebhook}, nil)
			require.NoError(t, err)
			payloadMap := wh.(map[string]interface{})
			require.True(t, strings.HasPrefix(payloadMap["title"].(string), tc.prefix))
			require.Contains(t, payloadMap["message"].(string), "环境："+tc.label)
			require.Equal(t, tc.env, payloadMap["alert"].(map[string]interface{})["environment"])

			mail, err := msg.Build(&NotificationChannel{Type: NotificationChannelTypeEmail}, []string{"a@example.com"})
			require.NoError(t, err)
			emailPayload := mail.(*emailNotificationPayload)
			require.True(t, strings.HasPrefix(emailPayload.Subject, tc.prefix))
			require.Contains(t, emailPayload.HTML, ">环境<")
		})
	}

	epUnset := &SyncAlertEpisode{ID: 12, Scope: SyncAlertEpisodeScopeTask, TaskID: 3, ClusterID: 7, RuleKey: syncalert.RuleJobFailed, Severity: AlertSeverityWarning, OccurrenceCount: 1, FirstFiredAt: now, LastOccurredAt: now}
	msgUnset := buildSyncAlertMessageForEnv(epUnset, policy, NotificationDeliveryEventTypeFiring, nil, now, false, "")
	whUnset, err := msgUnset.Build(&NotificationChannel{Type: NotificationChannelTypeWebhook}, nil)
	require.NoError(t, err)
	alertUnset := whUnset.(map[string]interface{})["alert"].(map[string]interface{})
	_, exists := alertUnset["environment"]
	require.False(t, exists)
	require.NotContains(t, whUnset.(map[string]interface{})["message"].(string), "环境：")
}

func TestMonitoringListEnvironmentFilteringAndInvalid400(t *testing.T) {
	service, repo, unsetCluster, ctx := setupMonitoringAlertPolicyService(t)
	prodCluster := createMonitoringTestCluster(t, repo, "prod-c", "prod")
	devCluster := createMonitoringTestCluster(t, repo, "dev-c", "dev")
	now := time.Now().UTC()

	for idx, cid := range []string{
		strconv.FormatUint(uint64(prodCluster.ID), 10),
		strconv.FormatUint(uint64(devCluster.ID), 10),
		strconv.FormatUint(uint64(unsetCluster.ID), 10),
		"non-numeric",
		"",
	} {
		require.NoError(t, repo.db.Create(&RemoteAlertRecord{
			Fingerprint:    fmt.Sprintf("fp-%d", idx),
			ClusterID:      cid,
			ClusterName:    "c-" + cid,
			AlertName:      "cpu_usage_high",
			Severity:       "warning",
			Status:         "firing",
			StartsAt:       now.Add(-time.Duration(idx) * time.Minute).Unix(),
			LastReceivedAt: now,
		}).Error)
		require.NoError(t, repo.CreateNotificationDelivery(ctx, &NotificationDelivery{
			AlertID:      fmt.Sprintf("alert-%d", idx),
			SourceType:   "metric",
			SourceKey:    fmt.Sprintf("src-%d", idx),
			ClusterID:    cid,
			AlertName:    "cpu_usage_high",
			ChannelID:    1,
			EventType:    string(NotificationDeliveryEventTypeFiring),
			Status:       string(NotificationDeliveryStatusSent),
			AttemptCount: 1,
		}))
	}

	router := newMonitoringEnvTestRouter(service, nil)

	rec := doEnvJSONReq(t, router, http.MethodGet, "/api/v1/monitoring/alert-instances?environment=staging", "member", "")
	require.Equal(t, http.StatusBadRequest, rec.Code)

	rec = doEnvJSONReq(t, router, http.MethodGet, "/api/v1/monitoring/notification-deliveries?environment=staging", "member", "")
	require.Equal(t, http.StatusBadRequest, rec.Code)

	checkAlertEnv := func(query string, wantCount int, wantEnv string) {
		t.Helper()
		r := doEnvJSONReq(t, router, http.MethodGet, "/api/v1/monitoring/alert-instances"+query, "member", "")
		require.Equal(t, http.StatusOK, r.Code, r.Body.String())
		var resp struct {
			Data AlertInstanceListData `json:"data"`
		}
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &resp))
		require.Equal(t, int64(wantCount), resp.Data.Total)
		for _, item := range resp.Data.Alerts {
			require.Equal(t, wantEnv, item.Environment)
		}
	}
	checkAlertEnv("?environment=prod", 1, "prod")
	checkAlertEnv("?environment=dev", 1, "dev")
	checkAlertEnv("?environment=test", 0, "test")
	checkAlertEnv("?environment=unset", 3, "")

	checkDeliveryEnv := func(query string, wantCount int, wantEnv string) {
		t.Helper()
		r := doEnvJSONReq(t, router, http.MethodGet, "/api/v1/monitoring/notification-deliveries"+query, "member", "")
		require.Equal(t, http.StatusOK, r.Code, r.Body.String())
		var resp struct {
			Data NotificationDeliveryListData `json:"data"`
		}
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &resp))
		require.Equal(t, int64(wantCount), resp.Data.Total)
		for _, item := range resp.Data.Deliveries {
			require.Equal(t, wantEnv, item.Environment)
		}
	}
	checkDeliveryEnv("?environment=prod", 1, "prod")
	checkDeliveryEnv("?environment=dev", 1, "dev")
	checkDeliveryEnv("?environment=test", 0, "test")
	checkDeliveryEnv("?environment=unset", 3, "")
}

func TestMonitoringSchemeARBACAndAuditEnv(t *testing.T) {
	service, repo, _, ctx := setupMonitoringAlertPolicyService(t)
	prodCluster := createMonitoringTestCluster(t, repo, "prod-rbac", "prod")
	devCluster := createMonitoringTestCluster(t, repo, "dev-rbac", "dev")

	ch := &NotificationChannel{Name: "ops-wh", Type: NotificationChannelTypeWebhook, Enabled: true, Endpoint: "http://example.com"}
	require.NoError(t, repo.CreateNotificationChannel(ctx, ch))

	now := time.Now().UTC()
	require.NoError(t, repo.db.Create(&RemoteAlertRecord{
		Fingerprint:    "rbac-fp",
		ClusterID:      strconv.FormatUint(uint64(prodCluster.ID), 10),
		ClusterName:    prodCluster.Name,
		AlertName:      "cpu_usage_high",
		Severity:       "warning",
		Status:         "firing",
		StartsAt:       now.Unix(),
		LastReceivedAt: now,
	}).Error)
	alertID := buildRemoteAlertSourceKey("rbac-fp", now.Unix())

	var lastAuditEnv string
	router := newMonitoringEnvTestRouter(service, &lastAuditEnv)

	for _, role := range []string{"member", ""} {
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/cluster-rules/cpu_usage_high", role, `{"enabled":true}`).Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodDelete, "/api/v1/monitoring/cluster-rules/cpu_usage_high", role, "").Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/prod", role, `{"threshold":75}`).Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodDelete, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/prod", role, "").Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodPut, fmt.Sprintf("/api/v1/monitoring/cluster-rules/cpu_usage_high/clusters/%d", prodCluster.ID), role, `{"threshold":75}`).Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodDelete, fmt.Sprintf("/api/v1/monitoring/cluster-rules/cpu_usage_high/clusters/%d", prodCluster.ID), role, "").Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/alert-notification-defaults", role, `{"channel_ids":[]}`).Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodPost, "/api/v1/monitoring/notification-channels", role, `{"name":"x","type":"webhook","endpoint":"http://example.com"}`).Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodPut, fmt.Sprintf("/api/v1/monitoring/notification-channels/%d", ch.ID), role, `{"name":"x","type":"webhook","endpoint":"http://example.com"}`).Code)
		require.Equal(t, http.StatusForbidden, doEnvJSONReq(t, router, http.MethodDelete, fmt.Sprintf("/api/v1/monitoring/notification-channels/%d", ch.ID), role, "").Code)
	}

	require.Equal(t, http.StatusBadRequest, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/unset", "admin", `{}`).Code)
	require.Equal(t, http.StatusBadRequest, doEnvJSONReq(t, router, http.MethodDelete, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/staging", "admin", "").Code)

	lastAuditEnv = ""
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/dev", "member", `{"threshold":90}`).Code)
	require.Equal(t, "dev", lastAuditEnv)

	lastAuditEnv = ""
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/test", "member", `{"threshold":88}`).Code)
	require.Equal(t, "test", lastAuditEnv)

	lastAuditEnv = ""
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPut, fmt.Sprintf("/api/v1/monitoring/cluster-rules/cpu_usage_high/clusters/%d", devCluster.ID), "member", `{"threshold":92}`).Code)
	require.Equal(t, "dev", lastAuditEnv)

	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodDelete, fmt.Sprintf("/api/v1/monitoring/cluster-rules/cpu_usage_high/clusters/%d", devCluster.ID), "member", "").Code)

	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPost, fmt.Sprintf("/api/v1/monitoring/alert-instances/%s/ack", alertID), "member", `{"note":"checking"}`).Code)
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPost, fmt.Sprintf("/api/v1/monitoring/alert-instances/%s/silence", alertID), "member", `{"duration_minutes":10,"note":"quiet"}`).Code)
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPost, fmt.Sprintf("/api/v1/monitoring/alert-instances/%s/close", alertID), "member", `{"note":"done"}`).Code)

	lastAuditEnv = ""
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/prod", "admin", `{"threshold":72}`).Code)
	require.Equal(t, "prod", lastAuditEnv)
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPut, fmt.Sprintf("/api/v1/monitoring/cluster-rules/cpu_usage_high/clusters/%d", prodCluster.ID), "admin", `{"threshold":68}`).Code)
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodDelete, fmt.Sprintf("/api/v1/monitoring/cluster-rules/cpu_usage_high/clusters/%d", prodCluster.ID), "admin", "").Code)
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodDelete, "/api/v1/monitoring/cluster-rules/cpu_usage_high/environments/prod", "admin", "").Code)
	require.Equal(t, http.StatusOK, doEnvJSONReq(t, router, http.MethodPut, "/api/v1/monitoring/alert-notification-defaults", "admin", fmt.Sprintf(`{"channel_ids":[%d],"cooldown_minutes":5,"send_recovery":true}`, ch.ID)).Code)
}

func TestClusterRuleOverrideExistenceAndFailClosed(t *testing.T) {
	service, repo, _, ctx := setupMonitoringAlertPolicyService(t)
	var lastAuditEnv string
	router := newMonitoringEnvTestRouter(service, &lastAuditEnv)

	const missingClusterID uint = 999999

	for _, role := range []string{"admin", "member"} {
		lastAuditEnv = "stale"
		rec := doEnvJSONReq(t, router, http.MethodPut, fmt.Sprintf("/api/v1/monitoring/cluster-rules/master_unavailable/clusters/%d", missingClusterID), role, `{"enabled":false}`)
		require.Equal(t, http.StatusNotFound, rec.Code, "role=%s body=%s", role, rec.Body.String())
		require.Equal(t, "", lastAuditEnv)
	}
	stored, err := repo.GetClusterRuleOverride(ctx, "master_unavailable", missingClusterID)
	require.NoError(t, err)
	require.Nil(t, stored)

	_, err = service.SaveClusterRuleOverride(ctx, "master_unavailable", missingClusterID, &clusterRuleFields{Enabled: ptrBool(false)})
	require.ErrorIs(t, err, ErrClusterRuleClusterNotFound)
	require.Equal(t, http.StatusNotFound, clusterRuleErrorStatusCode(err))
	stored, err = repo.GetClusterRuleOverride(ctx, "master_unavailable", missingClusterID)
	require.NoError(t, err)
	require.Nil(t, stored)

	require.NoError(t, repo.UpsertClusterRuleOverride(ctx, &ClusterRuleOverride{
		RuleKey:   "master_unavailable",
		ClusterID: missingClusterID,
		Enabled:   ptrBool(false),
	}))

	lastAuditEnv = "stale"
	rec := doEnvJSONReq(t, router, http.MethodDelete, fmt.Sprintf("/api/v1/monitoring/cluster-rules/master_unavailable/clusters/%d", missingClusterID), "member", "")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Equal(t, "", lastAuditEnv)
	stored, err = repo.GetClusterRuleOverride(ctx, "master_unavailable", missingClusterID)
	require.NoError(t, err)
	require.NotNil(t, stored)

	lastAuditEnv = "stale"
	rec = doEnvJSONReq(t, router, http.MethodDelete, fmt.Sprintf("/api/v1/monitoring/cluster-rules/master_unavailable/clusters/%d", missingClusterID), "admin", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "", lastAuditEnv)
	stored, err = repo.GetClusterRuleOverride(ctx, "master_unavailable", missingClusterID)
	require.NoError(t, err)
	require.Nil(t, stored)

	errDB, cleanup := setupMonitoringAlertPolicyTestDB(t)
	sqlDB, err := errDB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	cleanup()
	service.clusterService = clusterapp.NewService(clusterapp.NewRepository(errDB), nil, nil)

	const errClusterID uint = 42
	lastAuditEnv = "stale"
	rec = doEnvJSONReq(t, router, http.MethodPut, fmt.Sprintf("/api/v1/monitoring/cluster-rules/master_unavailable/clusters/%d", errClusterID), "admin", `{"enabled":false}`)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	require.Equal(t, "", lastAuditEnv)
	stored, err = repo.GetClusterRuleOverride(ctx, "master_unavailable", errClusterID)
	require.NoError(t, err)
	require.Nil(t, stored)

	_, err = service.SaveClusterRuleOverride(ctx, "master_unavailable", errClusterID, &clusterRuleFields{Enabled: ptrBool(false)})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrClusterRuleClusterNotFound)
	stored, err = repo.GetClusterRuleOverride(ctx, "master_unavailable", errClusterID)
	require.NoError(t, err)
	require.Nil(t, stored)

	lastAuditEnv = "stale"
	rec = doEnvJSONReq(t, router, http.MethodDelete, fmt.Sprintf("/api/v1/monitoring/cluster-rules/master_unavailable/clusters/%d", errClusterID), "admin", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	require.Equal(t, "", lastAuditEnv)
}
