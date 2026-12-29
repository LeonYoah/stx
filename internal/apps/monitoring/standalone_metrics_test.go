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
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/stretchr/testify/require"
)

func TestStandaloneMetricsScrapeAndAlertUseSameEndpoint(t *testing.T) {
	oldPath := config.Config.Observability.SeatunnelMetric.Path
	t.Cleanup(func() { config.Config.Observability.SeatunnelMetric.Path = oldPath })
	const legacy = "/hazelcast/rest/instance/metrics"
	for _, tc := range []struct {
		name, version             string
		role                      cluster.NodeRole
		api                       int
		configured, address, path string
	}{
		{"3.0.0 hybrid", "3.0.0", cluster.NodeRoleMasterWorker, 28080, legacy, "10.0.0.9:28080", "/metrics"},
		{"custom master", "v2.3.13", cluster.NodeRoleMaster, 29412, "custom/metrics", "10.0.0.9:29412", "/custom/metrics"},
		{"legacy", "2.3.8", cluster.NodeRoleMasterWorker, 28080, legacy, "10.0.0.9:15801", legacy},
		{"unknown", "unknown", cluster.NodeRoleMasterWorker, 28080, legacy, "10.0.0.9:15801", legacy},
		{"worker", "3.0.0", cluster.NodeRoleWorker, 28080, legacy, "10.0.0.9:15801", legacy},
		{"no api", "3.0.0", cluster.NodeRoleMaster, 0, legacy, "10.0.0.9:15801", legacy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config.Config.Observability.SeatunnelMetric.Path = tc.configured
			node := &cluster.ClusterNode{HostID: 9, Role: tc.role, HazelcastPort: 15801, APIPort: tc.api, Status: cluster.NodeStatusRunning, ProcessPID: 4242}
			db, service, _, c, ctx := setupAvailabilityCluster(t, []*cluster.ClusterNode{node}, nil)
			c.Config = cluster.ClusterConfig{"runtime": map[string]any{"enable_http": true}}
			require.NoError(t, db.Model(c).Updates(map[string]any{"version": tc.version, "config": c.Config}).Error)
			targets, err := service.ScrapeTargets(ctx)
			require.NoError(t, err)
			require.Len(t, targets, 1)
			require.Equal(t, "http://"+tc.address+tc.path, targets[0].URL)
			const instance = "10.0.0.9:15801"
			require.Equal(t, instance, targets[0].Labels["instance"])
			nodes, err := service.clusterService.GetNodes(ctx, c.ID)
			require.NoError(t, err)
			signals := &availabilityMetricSignals{endpointDown: map[string]struct{}{availabilitySignalKey(c.ID, instance): {}}}
			now := time.Now().UTC()
			for _, instant := range []time.Time{now, now.Add(time.Hour)} {
				require.NoError(t, service.evaluateClusterAvailability(ctx, c, nodes, signals, map[availabilityPendingKey]struct{}{}, instant))
			}
			var event monitor.ProcessEvent
			require.NoError(t, db.Where("node_id = ? AND event_type = ?", node.ID, monitor.EventTypeNodeOffline).First(&event).Error)
			var detail map[string]string
			require.NoError(t, json.Unmarshal([]byte(event.Details), &detail))
			require.Contains(t, detail["reason"], "metrics_endpoint_down")
			require.Equal(t, tc.address, detail["host_ip"]+":"+detail["metrics_port"])
			require.Equal(t, tc.path, detail["metrics_path"])
		})
	}
}

func TestStandaloneLatestScrapeDrivesStatusAndAlerts(t *testing.T) {
	for _, tc := range []struct {
		name, metrics, reason string
		status                int
	}{
		{"healthy switch", "node_state 1\n", "", 200},
		{"engine not ready", "jvm_threads_current 6\n", availabilityReasonEngineNotReady, 200},
		{"both failed", "private", availabilityReasonMetricsEndpointDown, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := config.Config.Observability
			t.Cleanup(func() { config.Config.Observability = prior })
			config.Config.Observability.Enabled = true
			config.Config.Observability.SeatunnelMetric.Path = "custom/metrics"
			serve := func(status int, body string) *httptest.Server {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.RequestURI != "/custom/metrics" {
						t.Error("lost custom metrics path")
					}
					w.WriteHeader(status)
					_, _ = io.WriteString(w, body)
				}))
				t.Cleanup(srv.Close)
				return srv
			}
			hz, api := serve(404, "private"), serve(tc.status, tc.metrics)
			node := &cluster.ClusterNode{HostID: 9, Role: cluster.NodeRoleMasterWorker, HazelcastPort: hz.Listener.Addr().(*net.TCPAddr).Port, APIPort: api.Listener.Addr().(*net.TCPAddr).Port, Status: cluster.NodeStatusRunning, ProcessPID: 4242}
			now := time.Now().UTC()
			db, service, _, c, ctx := setupAvailabilityCluster(t, []*cluster.ClusterNode{node}, map[uint]*cluster.HostInfo{9: {ID: 9, IPAddress: "127.0.0.1", AgentID: "agent-9", AgentStatus: "installed", LastHeartbeat: &now}})
			require.NoError(t, embedts.Start(ctx, embedts.Options{Dir: t.TempDir()}))
			t.Cleanup(func() { _ = embedts.Close() })
			component := func() *IntegrationComponentStatus {
				status, err := service.GetIntegrationStatus(ctx)
				require.NoError(t, err)
				comp := componentsByName(status.Components)["seatunnel_metrics"]
				require.Len(t, comp.Targets, 1)
				encoded, err := json.Marshal(comp)
				require.NoError(t, err)
				require.NotContains(t, string(encoded), "private")
				require.NotContains(t, string(encoded), "token")
				require.NotContains(t, string(encoded), "hidden")
				return comp
			}
			pending := component().Targets[0]
			require.Equal(t, "pending", pending.State)
			require.Empty(t, pending.URL)
			targets, err := service.ScrapeTargets(ctx)
			require.NoError(t, err)
			require.Len(t, targets, 1)
			require.NoError(t, embedts.StartScraper(ctx, embedts.MetricsTargetProviderFunc(func(context.Context) ([]embedts.ScrapeTarget, error) { return targets, nil }), embedts.ScrapeOptions{Interval: time.Hour}))
			require.Eventually(t, func() bool { _, seen := targets[0].State(); return seen }, 3*time.Second, 10*time.Millisecond)
			comp := component()
			actual := comp.Targets[0]
			require.Equal(t, api.URL+"/custom/metrics", actual.URL)
			require.Equal(t, actual.URL, comp.URL)
			require.Equal(t, "http", actual.Kind)
			require.Equal(t, tc.status, actual.StatusCode)
			require.NotNil(t, actual.LastScrapeAt)
			if tc.status == 200 {
				require.Equal(t, "up", actual.State)
				require.NotNil(t, actual.LastSuccessAt)
				require.Empty(t, actual.LastError)
				require.NotNil(t, actual.SwitchedFrom)
				require.Equal(t, "hazelcast", actual.SwitchedFrom.Kind)
			} else {
				require.Equal(t, "down", actual.State)
				require.Nil(t, actual.LastSuccessAt)
				require.Len(t, actual.Failures, 2)
				require.Equal(t, 404, actual.Failures[0].StatusCode)
				require.Equal(t, 403, actual.Failures[1].StatusCode)
			}
			nodes, err := service.clusterService.GetNodes(ctx, c.ID)
			require.NoError(t, err)
			require.Len(t, nodes, 1)
			require.Equal(t, node.APIPort, c.StandaloneMetricsEndpoint(nodes[0]).Port)
			now = time.Now().UTC().Add(time.Second)
			signals := service.collectAvailabilityMetricSignals(ctx, now)
			for _, instant := range []time.Time{now, now.Add(time.Hour)} {
				require.NoError(t, service.evaluateClusterAvailability(ctx, c, nodes, signals, map[availabilityPendingKey]struct{}{}, instant))
			}
			if tc.reason == "" {
				require.Zero(t, countAvailabilityEvents(t, db, c.ID, monitor.EventTypeNodeOffline))
				return
			}
			var event monitor.ProcessEvent
			require.NoError(t, db.Where("node_id = ? AND event_type = ?", node.ID, monitor.EventTypeNodeOffline).First(&event).Error)
			var detail map[string]string
			require.NoError(t, json.Unmarshal([]byte(event.Details), &detail))
			require.Equal(t, tc.reason, detail["reason"])
			require.Equal(t, strconv.Itoa(node.APIPort), detail["metrics_port"])
			require.Equal(t, "/custom/metrics", detail["metrics_path"])
		})
	}
}

func TestStandalonePrivateEndpointNeverCrossesPorts(t *testing.T) {
	for _, tc := range []struct {
		name, version, path string
		enabled             any
		status              int
		useAPI              bool
	}{
		{"unknown query success", "2.3.13", "/custom/metrics?token=private#hidden", nil, 200, true},
		{"unknown query not found", "2.3.13", "/hazelcast/rest/instance/metrics?key=private", nil, 404, true},
		{"enabled arbitrary query", "3.0.0", "/custom/metrics?tenant=private", true, 404, true},
		{"disabled query", "2.3.13", "/custom/metrics?token=private", false, 404, false},
		{"unsupported version", "2.3.8", "/custom/metrics?token=private", true, 404, false},
		{"escaped hook", "2.3.13", "/custom/%68ooks/private/metrics", nil, 404, true},
		{"encoded separator", "2.3.13", "/custom/api-key%2Fprivate/metrics", nil, 404, true},
		{"long token", "3.0.0", "/custom/private1234567890123456/metrics", nil, 404, true},
		{"encoded token", "2.3.13", "/custom/%70rivate1234567890123456/metrics", nil, 404, true},
		{"redirect", "2.3.13", "/secret/private/metrics", nil, 307, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := config.Config.Observability
			t.Cleanup(func() { config.Config.Observability = prior })
			config.Config.Observability.Enabled = true
			config.Config.Observability.SeatunnelMetric.Path = tc.path
			requestURI, _, _ := strings.Cut(tc.path, "#")
			var hzCalls, apiCalls atomic.Int32
			serve := func(calls *atomic.Int32, redirect string) *httptest.Server {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if r.RequestURI != requestURI {
						t.Error("configured request URI changed")
					}
					if tc.status == http.StatusTemporaryRedirect {
						w.Header().Set("Location", redirect+requestURI)
					}
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, "node_state 1\n")
				}))
				t.Cleanup(srv.Close)
				return srv
			}
			hz := serve(&hzCalls, "")
			api := serve(&apiCalls, hz.URL)
			node := &cluster.ClusterNode{HostID: 9, Role: cluster.NodeRoleMaster, HazelcastPort: hz.Listener.Addr().(*net.TCPAddr).Port, APIPort: api.Listener.Addr().(*net.TCPAddr).Port, Status: cluster.NodeStatusRunning, ProcessPID: 4242}
			now := time.Now().UTC()
			db, service, _, c, ctx := setupAvailabilityCluster(t, []*cluster.ClusterNode{node}, map[uint]*cluster.HostInfo{9: {ID: 9, IPAddress: "127.0.0.1", AgentID: "agent-9", AgentStatus: "installed", LastHeartbeat: &now}})
			c.Version = tc.version
			if tc.enabled != nil {
				c.Config = cluster.ClusterConfig{"runtime": map[string]any{"enable_http": tc.enabled}}
			}
			require.NoError(t, db.Model(c).Updates(map[string]any{"version": c.Version, "config": c.Config}).Error)
			require.NoError(t, embedts.Start(ctx, embedts.Options{Dir: t.TempDir()}))
			t.Cleanup(func() { _ = embedts.Close() })
			targets, err := service.ScrapeTargets(ctx)
			require.NoError(t, err)
			require.Len(t, targets, 1)
			target := targets[0]
			require.NoError(t, embedts.StartScraper(ctx, embedts.MetricsTargetProviderFunc(service.ScrapeTargets), embedts.ScrapeOptions{Interval: time.Hour}))
			require.Eventually(t, func() bool { _, seen := target.State(); return seen }, 3*time.Second, 10*time.Millisecond)
			port := node.HazelcastPort
			if tc.useAPI {
				port = node.APIPort
				require.EqualValues(t, 0, hzCalls.Load())
				require.EqualValues(t, 1, apiCalls.Load())
			} else {
				require.EqualValues(t, 0, apiCalls.Load())
				require.EqualValues(t, 1, hzCalls.Load())
			}
			require.Empty(t, target.Route.Alternate.Kind)
			status, err := service.GetIntegrationStatus(ctx)
			require.NoError(t, err)
			comp := componentsByName(status.Components)["seatunnel_metrics"]
			require.Len(t, comp.Targets, 1)
			actual := comp.Targets[0]
			require.Equal(t, tc.status, actual.StatusCode)
			require.Nil(t, actual.SwitchedFrom)
			nodes, err := service.clusterService.GetNodes(ctx, c.ID)
			require.NoError(t, err)
			require.Len(t, nodes, 1)
			endpoint := c.StandaloneMetricsEndpoint(nodes[0])
			require.Equal(t, port, endpoint.Port)
			require.NotEmpty(t, endpoint.DiagnosticPath())
			output := []any{embedts.TargetStates(), comp, LatestScrape(target), endpoint.DiagnosticPath()}
			if tc.status != 200 {
				require.Len(t, actual.Failures, 1)
				instant := time.Now().UTC().Add(time.Second)
				signals := service.collectAvailabilityMetricSignals(ctx, instant)
				for _, at := range []time.Time{instant, instant.Add(time.Hour)} {
					require.NoError(t, service.evaluateClusterAvailability(ctx, c, nodes, signals, map[availabilityPendingKey]struct{}{}, at))
				}
				var event monitor.ProcessEvent
				require.NoError(t, db.Where("node_id = ? AND event_type = ?", node.ID, monitor.EventTypeNodeOffline).First(&event).Error)
				var detail map[string]string
				require.NoError(t, json.Unmarshal([]byte(event.Details), &detail))
				require.Equal(t, endpoint.DiagnosticPath(), detail["metrics_path"])
				require.Equal(t, strconv.Itoa(port), detail["metrics_port"])
				output = append(output, detail)
			}
			encoded, err := json.Marshal(output)
			require.NoError(t, err)
			for _, marker := range []string{"private", "rivate123", "hidden", "?", "#hidden"} {
				require.NotContains(t, string(encoded), marker)
			}
		})
	}
}
