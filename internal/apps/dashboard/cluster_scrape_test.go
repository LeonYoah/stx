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
package dashboard

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
)

type dashboardMetricsTransport struct{}

func (dashboardMetricsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	code := http.StatusOK
	if req.URL.Port() == "5801" {
		code = http.StatusNotFound
	}
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("node_state 1\n"))}, nil
}

type dashboardMetricsNodes struct{ fakeClusterNodes }

func (d dashboardMetricsNodes) GetNodes(ctx context.Context, id uint) ([]*cluster.NodeInfo, error) {
	nodes, err := d.fakeClusterNodes.GetNodes(ctx, id)
	if id == 1 {
		nodes[0].APIPort = 28080
	}
	return nodes, err
}

func TestDashboardLatestScrapeIsSeparateFromHistoricalAvailability(t *testing.T) {
	withPrometheus(t, true)
	ctx := context.Background()
	var queries []string
	service := newTestClusterService(&queries)
	nodes := dashboardMetricsNodes{}
	service.clusters = nodes
	before, err := service.GetClusterDashboard(ctx, 1, "1h", nil)
	require.NoError(t, err)
	require.Len(t, before.Nodes, 2)
	require.Nil(t, before.Nodes[0].LatestScrape)
	inventory, err := nodes.GetNodes(ctx, 1)
	require.NoError(t, err)
	c := cluster.Cluster{ID: 1, Version: "3.0.0"}
	route := c.StandaloneMetricsRoute(inventory[0])
	target := route.Target()
	target.Labels = map[string]string{"job": "seatunnel_engine_http", "instance": route.Instance, "cluster_id": "1"}
	target.Transport = dashboardMetricsTransport{}
	provider := embedts.MetricsTargetProviderFunc(func(context.Context) ([]embedts.ScrapeTarget, error) { return []embedts.ScrapeTarget{target}, nil })
	require.NoError(t, embedts.StartScraper(ctx, provider, embedts.ScrapeOptions{Interval: time.Hour}))
	require.Eventually(t, func() bool { _, ok := target.State(); return ok }, 3*time.Second, 10*time.Millisecond)
	after, err := service.GetClusterDashboard(ctx, 1, "1h", nil)
	require.NoError(t, err)
	require.Equal(t, before.Series, after.Series)
	require.Equal(t, before.Nodes[0].Instance, after.Nodes[0].Instance)
	require.NotNil(t, after.Nodes[0].LatestScrape)
	require.Equal(t, "http://10.0.0.1:28080/metrics", after.Nodes[0].LatestScrape.URL)
	require.NotNil(t, after.Nodes[0].LatestScrape.SwitchedFrom)
	require.Equal(t, "hazelcast", after.Nodes[0].LatestScrape.SwitchedFrom.Kind)
	require.Nil(t, after.Nodes[1].LatestScrape)
}
