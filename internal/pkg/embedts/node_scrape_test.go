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

package embedts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type metricsTransport func(*http.Request) (*http.Response, error)

func (f metricsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func metricsReply(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

func nodeTarget(clusterID uint, transport metricsTransport) ScrapeTarget {
	route := NodeRoute{ClusterID: clusterID, Instance: "example.test:5801", Host: "example.test", VerifyEngine: true,
		Primary:   MetricsEndpoint{Kind: "hazelcast", Port: 5801, Path: "/hazelcast/rest/instance/metrics"},
		Alternate: MetricsEndpoint{Kind: "http", Port: 8080, Path: "/metrics"}}
	return ScrapeTarget{URL: route.Primary.URL(route.Host), Route: route, Transport: transport, Labels: map[string]string{"job": "seatunnel_engine_http", "cluster_id": strconv.Itoa(int(clusterID)), "instance": route.Instance}}
}

func TestNodeScrapeSwitchKeepsOneHistoryAndResetsOnConfigChange(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, Start(ctx, testOptions(t)))
	t.Cleanup(func() { _ = Close() })
	var attempts []string
	livePort := "8080"
	target := nodeTarget(1, func(req *http.Request) (*http.Response, error) {
		port := req.URL.Port()
		attempts = append(attempts, port)
		if port != livePort {
			return metricsReply(404, "private")
		}
		return metricsReply(200, "node_state 1\nup 0\n")
	})
	targets := []ScrapeTarget{target}
	s := newTestScraper(staticProvider(targets))
	round := func(want ...string) TargetState {
		t.Helper()
		attempts = nil
		s.refreshTargets(ctx)
		s.scrapeRound(ctx)
		require.Equal(t, want, attempts)
		state, seen := s.stateFor(targets[0])
		require.True(t, seen)
		return state
	}
	first := round("5801", "8080")
	require.True(t, first.Healthy)
	require.Equal(t, "http://example.test:8080/metrics", first.URL)
	require.Empty(t, first.LastError)
	require.Empty(t, first.Failures)
	require.NotNil(t, first.SwitchedFrom)
	require.Equal(t, 404, first.SwitchedFrom.StatusCode)
	require.Equal(t, first.SwitchedFrom, round("8080").SwitchedFrom)
	targets[0].Route.Alternate.Port = 18080
	_, seen := s.stateFor(targets[0])
	require.False(t, seen)
	livePort = "5801"
	changed := round("5801")
	require.Nil(t, changed.SwitchedFrom)
	livePort = "18080"
	require.True(t, round("5801", "18080").Healthy)
	livePort = "5801"
	last := round("18080", "5801")
	require.Equal(t, "hazelcast", last.Kind)
	require.Equal(t, "http", last.SwitchedFrom.Kind)
	for _, metric := range []string{"up", "node_state"} {
		for _, fn := range []string{"count_over_time", "sum_over_time"} {
			vector := instantVector(t, ctx, fmt.Sprintf(`%s(%s{cluster_id="1",instance="example.test:5801"}[1m])`, fn, metric), time.Now().Add(time.Second))
			require.Len(t, vector, 1)
			require.Equal(t, 5.0, vector[0].F)
		}
	}
	livePort = ""
	failed := round("5801", "18080")
	require.False(t, failed.Healthy)
	require.Equal(t, last.LastSuccessAt, failed.LastSuccessAt)
	require.Len(t, failed.Failures, 2)
	require.Equal(t, "hazelcast", failed.Failures[0].Kind)
	require.Equal(t, "http", failed.Failures[1].Kind)
	encoded, err := json.Marshal(failed)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "private")
	require.Equal(t, 0.0, instantVector(t, ctx, `up{cluster_id="1"}`, time.Now().Add(time.Second))[0].F)
	livePort = "5801"
	require.True(t, round("5801").Healthy)
}

func TestNodeScrapeRetryOnlyAllowedFailures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		expected string
		fallback bool
	}{
		{"both available", 200, "node_state 1\n", "", false},
		{"jvm only", 200, "jvm_threads_current 2\n", "", false},
		{"unauthorized", 401, "", "http", false}, {"forbidden", 403, "", "http", false},
		{"server error", 500, "", "http", false}, {"empty", 200, "", "invalid_metrics", false},
		{"html", 200, "<html>private</html>", "invalid_metrics", false},
		{"other exporter", 200, "up 1\nother_metric 1\n", "invalid_metrics", false},
		{"missing", 404, "", "http", true}, {"connection", 0, "", "connection", true}, {"timeout", -1, "", "timeout", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			target := nodeTarget(8, func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					return metricsReply(200, "node_state 1\n")
				}
				switch tc.status {
				case -1:
					<-req.Context().Done()
					return nil, req.Context().Err()
				case 0:
					return nil, errors.New("private")
				default:
					return metricsReply(tc.status, tc.body)
				}
			})
			s := newTestScraper(staticProvider([]ScrapeTarget{target}))
			s.opts.Interval = 300 * time.Millisecond
			ctx := context.Background()
			s.refreshTargets(ctx)
			start := time.Now()
			result := s.scrapeTarget(ctx, target)
			require.Less(t, time.Since(start), time.Second)
			s.recordState(target, result)
			state, ok := s.stateFor(target)
			require.True(t, ok)
			if tc.fallback {
				require.Equal(t, 2, calls)
				require.True(t, state.Healthy)
				require.NotNil(t, state.SwitchedFrom)
				require.Equal(t, tc.expected, state.SwitchedFrom.Code)
			} else {
				require.Equal(t, 1, calls)
				require.Equal(t, tc.expected, result.code)
				require.Equal(t, tc.expected == "", state.Healthy)
				if !state.Healthy {
					require.True(t, state.LastSuccessAt.IsZero())
					require.Len(t, state.Failures, 1)
				}
			}
			encoded, err := json.Marshal(state)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "private")
		})
	}
}

func TestScrapePathAndDisplayURLProtectCredentials(t *testing.T) {
	for _, tc := range []struct {
		path, display string
		restricted    bool
	}{
		{"/custom/metrics", "/custom/metrics", false},
		{"/custom%20path/metrics", "/custom%20path/metrics", false},
		{"/custom/metrics#private", "/custom/metrics", false},
		{"/custom/metrics?a=private#private", "/custom/metrics", true},
		{"/custom/metrics?", "/custom/metrics", true},
		{"/hooks/private/metrics", "/hooks/***/metrics", true},
		{"/API_key/private/metrics", "/API_key/***/metrics", true},
		{"/custom/private1234567890123456/metrics", "/custom/***/metrics", true},
		{"/custom/%74oken/private%2Fhidden/metrics", "/***", true},
		{"/custom/secret%2Fprivate/metrics", "/***", true},
		{"/custom/%2568ook/private/metrics", "/***", true},
		{"/custom/user%3Aprivate%40host/metrics", "/***", true},
		{"/metrics%3Fkey%3Dprivate", "/***", true},
	} {
		e := MetricsEndpoint{Path: tc.path}
		require.Equal(t, tc.restricted, e.RequiresSinglePort(), tc.path)
		require.Equal(t, tc.display, e.DiagnosticPath(), tc.path)
		require.Equal(t, "http://example.test:5801"+tc.display, ScrapeDisplayURL("http://username:private@example.test:5801"+tc.path))
	}
	require.Equal(t, "http://example.test:5801/hooks/***/metrics", ScrapeDisplayURL("http://example.test:5801/hooks/private/metrics?password=private"))
	require.Equal(t, "http://[::1]:5801/custom/metrics", ScrapeDisplayURL("http://user:private@[::1]:5801/custom/metrics?token=private#private"))
}

func TestNodeScrapeIdenticalInstancesAreIndependent(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, Start(ctx, testOptions(t)))
	t.Cleanup(func() { _ = Close() })
	var calls atomic.Int32
	onlyAPI := nodeTarget(1, func(req *http.Request) (*http.Response, error) {
		if req.URL.Port() == "5801" {
			return nil, errors.New("refused")
		}
		return metricsReply(200, "node_state 1\n")
	})
	disabled := nodeTarget(2, func(req *http.Request) (*http.Response, error) { calls.Add(1); return nil, errors.New("secret-token") })
	disabled.Route.Alternate = MetricsEndpoint{}
	s := newTestScraper(staticProvider([]ScrapeTarget{onlyAPI, disabled}))
	s.refreshTargets(ctx)
	s.scrapeRound(ctx)
	require.Equal(t, int32(1), calls.Load())
	require.Len(t, s.targetStates(), 2)
	for _, target := range []ScrapeTarget{onlyAPI, disabled} {
		state, ok := s.stateFor(target)
		require.True(t, ok)
		require.Equal(t, target.Route.ClusterID == 1, state.Healthy)
		require.NotContains(t, state.LastError, "secret-token")
	}
	require.Len(t, instantVector(t, ctx, `up{instance="example.test:5801"}`, time.Now().Add(time.Second)), 2)
}
