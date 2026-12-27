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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/prometheus/model/labels"

	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

type stubPlatformHostLister struct {
	hosts   []*host.Host
	timeout time.Duration
	since   time.Time
}

func (s *stubPlatformHostLister) List(ctx context.Context, filter *host.HostFilter) ([]*host.Host, int64, error) {
	return s.hosts, int64(len(s.hosts)), nil
}

func (s *stubPlatformHostLister) GetHeartbeatTimeout() time.Duration { return s.timeout }
func (s *stubPlatformHostLister) GetProcessStartedAt() time.Time     { return s.since }

func TestGetPlatformSnapshot_Unavailable(t *testing.T) {
	original := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = original })
	config.Config.Observability.Enabled = false

	service := NewService(nil, nil, nil)
	snap, err := service.GetPlatformSnapshot(context.Background())
	if err != nil {
		t.Fatalf("GetPlatformSnapshot: %v", err)
	}
	if snap.Available {
		t.Fatal("expected available=false")
	}
	if snap.Reason == "" {
		t.Fatal("expected reason")
	}
	if snap.Agents == nil || len(snap.Agents) != 0 {
		t.Fatalf("agents should be an empty array, got %#v", snap.Agents)
	}
}

func TestGetPlatformSnapshot_MergesHostsAndMetrics(t *testing.T) {
	original := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = original })
	config.Config.Observability.Enabled = true

	ctx := context.Background()
	if err := embedts.Start(ctx, embedts.Options{Dir: t.TempDir()}); err != nil {
		t.Fatalf("start embedded tsdb: %v", err)
	}
	t.Cleanup(func() { _ = embedts.Close() })

	recent := time.Now().Add(-5 * time.Second)
	stale := time.Now().Add(-time.Hour)
	service := NewService(nil, nil, nil)
	service.SetPlatformHostLister(&stubPlatformHostLister{
		timeout: 30 * time.Second,
		hosts: []*host.Host{
			{ID: 7, Name: "agent-a", HostType: host.HostTypeBareMetal, AgentVersion: "1.0.0", LastHeartbeat: &recent},
			{ID: 8, Name: "agent-old", HostType: host.HostTypeBareMetal, AgentVersion: "0.9.0", LastHeartbeat: &stale},
		},
	})

	if _, err := host.WriteHostMetrics(ctx, 7, "agent-a", "127.0.0.1:8001", []host.HostMetricSample{
		{Name: "stx_agent_process_resident_memory_bytes", Value: 4096},
		{Name: "stx_agent_goroutines", Value: 12},
		{Name: "stx_agent_uptime_seconds", Value: 60},
		{Name: "stx_agent_build_info", Labels: map[string]string{"version": "1.0.0"}, Value: 1},
		{Name: "stx_agent_commands_total", Labels: map[string]string{"type": "INSTALL", "result": "failed"}, Value: 2},
	}); err != nil {
		t.Fatalf("write agent metrics: %v", err)
	}
	if err := embedts.SelfScrapeOnce(ctx); err != nil {
		t.Fatalf("self scrape: %v", err)
	}

	snap, err := service.GetPlatformSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetPlatformSnapshot: %v", err)
	}
	if !snap.Available {
		t.Fatalf("expected available, got reason %q", snap.Reason)
	}
	if snap.Server == nil {
		t.Fatal("missing server snapshot")
	}
	if snap.Server.RSSBytes <= 0 || snap.Server.Goroutines <= 0 || snap.Server.UptimeSeconds <= 0 {
		t.Fatalf("server process metrics missing: %+v", snap.Server)
	}
	if len(snap.Agents) != 2 {
		t.Fatalf("agents = %+v", snap.Agents)
	}

	online := snap.Agents[0]
	if online.HostID != 7 {
		t.Fatalf("agents not sorted by host_id: %+v", snap.Agents)
	}
	if !online.Online || online.Version != "1.0.0" {
		t.Fatalf("online agent = %+v", online)
	}
	if online.RSSBytes == nil || *online.RSSBytes != 4096 {
		t.Fatalf("rss = %+v", online.RSSBytes)
	}
	if online.Goroutines == nil || *online.Goroutines != 12 {
		t.Fatalf("goroutines = %+v", online.Goroutines)
	}
	if online.UptimeSeconds == nil || *online.UptimeSeconds != 60 {
		t.Fatalf("uptime = %+v", online.UptimeSeconds)
	}
	if online.LastReportAt == nil {
		t.Fatal("expected last_report_at")
	}

	legacy := snap.Agents[1]
	if legacy.HostID != 8 || legacy.Online {
		t.Fatalf("legacy agent = %+v", legacy)
	}
	if legacy.RSSBytes != nil || legacy.UptimeSeconds != nil || legacy.LastReportAt != nil {
		t.Fatalf("legacy agent should keep nil metrics: %+v", legacy)
	}
	if _, err := json.Marshal(snap); err != nil {
		t.Fatalf("json.Marshal(snap): %v", err)
	}
}

func TestGetPlatformSnapshot_JSONMarshalWithZeroRateRatio(t *testing.T) {
	original := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = original })
	config.Config.Observability.Enabled = true

	ctx := context.Background()
	if err := embedts.Start(ctx, embedts.Options{Dir: t.TempDir()}); err != nil {
		t.Fatalf("start embedded tsdb: %v", err)
	}
	t.Cleanup(func() { _ = embedts.Close() })

	now := time.Now().UTC()
	app := embedts.Appender(ctx)
	if app == nil {
		t.Fatal("nil appender")
	}
	for i := 4; i >= 1; i-- {
		ts := now.Add(-time.Duration(i) * time.Minute).UnixMilli()
		for _, code := range []string{"2xx", "5xx"} {
			if _, err := app.Append(0, labels.FromStrings(
				labels.MetricName, "stx_server_http_requests_total",
				"method", "GET",
				"route", "/api/v1/monitoring/platform",
				"code", code,
			), ts, 1); err != nil {
				t.Fatalf("append http_requests_total: %v", err)
			}
		}
		if _, err := app.Append(0, labels.FromStrings(
			labels.MetricName, "process_open_fds",
			"job", "stx_embedded",
		), ts, 10); err != nil {
			t.Fatalf("append process_open_fds: %v", err)
		}
		if _, err := app.Append(0, labels.FromStrings(
			labels.MetricName, "process_max_fds",
			"job", "stx_embedded",
		), ts, 0); err != nil {
			t.Fatalf("append process_max_fds: %v", err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	service := NewService(nil, nil, nil)
	service.SetPlatformHostLister(&stubPlatformHostLister{timeout: 30 * time.Second})

	snap, err := service.GetPlatformSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetPlatformSnapshot: %v", err)
	}
	if !snap.Available {
		t.Fatalf("expected available=true, got reason=%q", snap.Reason)
	}
	if _, err := json.Marshal(snap); err != nil {
		t.Fatalf("json.Marshal(snap) failed with non-finite values: %v", err)
	}
}

func TestGetPlatformSnapshot_CacheAndSingleflight(t *testing.T) {
	original := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = original })
	config.Config.Observability.Enabled = true

	ctx := context.Background()
	if err := embedts.Start(ctx, embedts.Options{Dir: t.TempDir()}); err != nil {
		t.Fatalf("start embedded tsdb: %v", err)
	}
	t.Cleanup(func() { _ = embedts.Close() })

	service := NewService(nil, nil, nil)
	service.SetPlatformHostLister(&stubPlatformHostLister{timeout: 30 * time.Second})

	first, err := service.GetPlatformSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetPlatformSnapshot: %v", err)
	}
	second, err := service.GetPlatformSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetPlatformSnapshot: %v", err)
	}
	if first != second {
		t.Fatal("expected cached snapshot instance within TTL")
	}

	const callers = 8
	results := make(chan *PlatformSnapshot, callers)
	for i := 0; i < callers; i++ {
		go func() {
			snap, err := service.GetPlatformSnapshot(ctx)
			if err != nil {
				t.Errorf("concurrent GetPlatformSnapshot: %v", err)
				return
			}
			results <- snap
		}()
	}
	for i := 0; i < callers; i++ {
		if snap := <-results; snap != first {
			t.Fatal("expected singleflight-shared snapshot instance across concurrent callers")
		}
	}

	service.platformSnapshotCacheMu.Lock()
	for k, entry := range service.platformSnapshotCaches {
		entry.until = time.Now().Add(-time.Second)
		service.platformSnapshotCaches[k] = entry
	}
	service.platformSnapshotCacheMu.Unlock()

	third, err := service.GetPlatformSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetPlatformSnapshot after expiry: %v", err)
	}
	if third == first {
		t.Fatal("expected recomputed snapshot after TTL expiry")
	}
}

func TestGetPlatformSnapshot_WindowParamsAndCacheIsolation(t *testing.T) {
	original := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = original })
	config.Config.Observability.Enabled = true

	ctx := context.Background()
	if err := embedts.Start(ctx, embedts.Options{Dir: t.TempDir()}); err != nil {
		t.Fatalf("start embedded tsdb: %v", err)
	}
	t.Cleanup(func() { _ = embedts.Close() })

	service := NewService(nil, nil, nil)
	service.SetPlatformHostLister(&stubPlatformHostLister{timeout: 30 * time.Second})

	defaultSnap, err := service.GetPlatformSnapshot(ctx)
	if err != nil {
		t.Fatalf("default GetPlatformSnapshot: %v", err)
	}
	if defaultSnap.Trends == nil {
		t.Fatal("expected default trends")
	}
	if defaultSnap.Trends.StepSeconds != 60 {
		t.Fatalf("default step_seconds = %d, want 60", defaultSnap.Trends.StepSeconds)
	}
	defaultSpan := defaultSnap.Trends.EndMs - defaultSnap.Trends.StartMs
	if defaultSpan != int64(time.Hour/time.Millisecond) {
		t.Fatalf("default span = %d, want %d", defaultSpan, time.Hour/time.Millisecond)
	}

	presetCases := []struct {
		rangeKey string
		wantSpan time.Duration
		wantStep int
	}{
		{"24h", 24 * time.Hour, 300},
		{"7d", 7 * 24 * time.Hour, 1800},
		{"30d", 30 * 24 * time.Hour, 14400},
	}
	for _, tc := range presetCases {
		snap, err := service.GetPlatformSnapshotWithWindow(ctx, tc.rangeKey, nil)
		if err != nil {
			t.Fatalf("range %s: %v", tc.rangeKey, err)
		}
		if snap == defaultSnap {
			t.Fatalf("range %s polluted by default cache", tc.rangeKey)
		}
		if snap.Trends == nil {
			t.Fatalf("range %s missing trends", tc.rangeKey)
		}
		if snap.Trends.StepSeconds != tc.wantStep {
			t.Fatalf("range %s step_seconds = %d, want %d", tc.rangeKey, snap.Trends.StepSeconds, tc.wantStep)
		}
		if gotSpan := snap.Trends.EndMs - snap.Trends.StartMs; gotSpan != int64(tc.wantSpan/time.Millisecond) {
			t.Fatalf("range %s span = %d, want %d", tc.rangeKey, gotSpan, tc.wantSpan/time.Millisecond)
		}
	}

	customStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	customEnd := time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)
	customSnap, err := service.GetPlatformSnapshotWithWindow(ctx, "1h", &promquery.Window{
		Start: customStart,
		End:   customEnd,
	})
	if err != nil {
		t.Fatalf("custom window: %v", err)
	}
	if customSnap.Trends == nil {
		t.Fatal("custom window missing trends")
	}
	if customSnap.Trends.StartMs != customStart.UnixMilli() || customSnap.Trends.EndMs != customEnd.UnixMilli() {
		t.Fatalf("custom window bounds = [%d, %d], want [%d, %d]", customSnap.Trends.StartMs, customSnap.Trends.EndMs, customStart.UnixMilli(), customEnd.UnixMilli())
	}
	wantCustomStep := promquery.AutoStep(customEnd.Sub(customStart))
	if customSnap.Trends.StepSeconds != wantCustomStep {
		t.Fatalf("custom step_seconds = %d, want %d", customSnap.Trends.StepSeconds, wantCustomStep)
	}

	reDefault, err := service.GetPlatformSnapshot(ctx)
	if err != nil {
		t.Fatalf("re-fetch default: %v", err)
	}
	if reDefault != defaultSnap {
		t.Fatal("expected default 1h cache entry preserved independently")
	}
}

func TestHandlerGetPlatformSnapshot_InvalidWindowReturns400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := NewService(nil, nil, nil)
	handler := NewHandler(service)
	router := gin.New()
	router.GET("/api/v1/monitoring/platform", handler.GetPlatformSnapshot)

	badQueries := []string{
		"/api/v1/monitoring/platform?range=invalid",
		"/api/v1/monitoring/platform?end=1700000000000",
		"/api/v1/monitoring/platform?start=not-a-time",
		"/api/v1/monitoring/platform?start=1700000005000&end=1700000000000",
	}
	for _, url := range badQueries {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d, want 400; body=%s", url, rec.Code, rec.Body.String())
		}
	}
}
