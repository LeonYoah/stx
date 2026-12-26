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
	"encoding/json"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/config"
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
			require.NoError(t, db.Model(c).Update("version", tc.version).Error)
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
