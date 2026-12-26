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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitoring"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

type envClusterSource struct {
	items []*cluster.Cluster
	nodes map[uint][]*cluster.NodeInfo
}

func (f envClusterSource) List(context.Context, *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	return f.items, int64(len(f.items)), nil
}

func (f envClusterSource) Get(_ context.Context, id uint) (*cluster.Cluster, error) {
	for _, item := range f.items {
		if item != nil && item.ID == id {
			return item, nil
		}
	}
	return nil, nil
}

func (f envClusterSource) GetNodes(_ context.Context, clusterID uint) ([]*cluster.NodeInfo, error) {
	return f.nodes[clusterID], nil
}

type envHomeJobs struct {
	calls     []uint
	byCluster map[uint]*syncapp.HomeJobSummary
	briefs    map[uint]syncapp.JobBrief
}

func (f *envHomeJobs) GetHomeJobSummary(_ context.Context, _ executionapp.Actor, clusterID uint, _ time.Time) (*syncapp.HomeJobSummary, error) {
	f.calls = append(f.calls, clusterID)
	if f.byCluster != nil {
		if s, ok := f.byCluster[clusterID]; ok {
			return s, nil
		}
	}
	return emptyHomeJobSummary(), nil
}

func (f *envHomeJobs) DescribeJobsForDashboard(_ context.Context, _ executionapp.Actor, ids []uint) (map[uint]syncapp.JobBrief, error) {
	out := map[uint]syncapp.JobBrief{}
	for _, id := range ids {
		if brief, ok := f.briefs[id]; ok {
			out[id] = brief
		}
	}
	return out, nil
}

type envHomeMonitoring struct {
	healthCalls int
	alertCalls  []*monitoring.AlertInstanceFilter
	health      *monitoring.ClusterHealthData
	alerts      map[string][]*monitoring.AlertInstance
}

func (f *envHomeMonitoring) GetClustersHealthFor(context.Context, uint) (*monitoring.ClusterHealthData, error) {
	f.healthCalls++
	return f.health, nil
}

func (f *envHomeMonitoring) ListAlertInstances(_ context.Context, filter *monitoring.AlertInstanceFilter) (*monitoring.AlertInstanceListData, error) {
	copyFilter := *filter
	f.alertCalls = append(f.alertCalls, &copyFilter)
	if f.alerts != nil {
		return &monitoring.AlertInstanceListData{Alerts: f.alerts[filter.ClusterID]}, nil
	}
	return &monitoring.AlertInstanceListData{}, nil
}

type envJobDashboardSource struct {
	calendarCalls   []uint
	annotationCalls []uint
	calendars       map[uint]*syncapp.JobCalendar
	annotations     map[uint][]syncapp.JobAnnotation
	briefs          map[uint]syncapp.JobBrief
}

func (f *envJobDashboardSource) DescribeJobsForDashboard(_ context.Context, _ executionapp.Actor, ids []uint) (map[uint]syncapp.JobBrief, error) {
	out := map[uint]syncapp.JobBrief{}
	for _, id := range ids {
		if brief, ok := f.briefs[id]; ok {
			out[id] = brief
		}
	}
	return out, nil
}

func (f *envJobDashboardSource) JobRunCalendar(_ context.Context, clusterID uint, _ int, _ time.Time) (*syncapp.JobCalendar, error) {
	f.calendarCalls = append(f.calendarCalls, clusterID)
	if cal, ok := f.calendars[clusterID]; ok {
		return cal, nil
	}
	return &syncapp.JobCalendar{Weeks: 1, EndDate: "2026-11-15", Runs: [][]int{{0}}, Failed: [][]int{{0}}}, nil
}

func (f *envJobDashboardSource) JobAnnotationsBetween(_ context.Context, _ executionapp.Actor, clusterID uint, _, _ time.Time) ([]syncapp.JobAnnotation, error) {
	f.annotationCalls = append(f.annotationCalls, clusterID)
	return f.annotations[clusterID], nil
}

type envHostInventory struct {
	hosts []*host.Host
}

func (f envHostInventory) List(context.Context, *host.HostFilter) ([]*host.Host, int64, error) {
	return f.hosts, int64(len(f.hosts)), nil
}

func TestParseEnvironmentQueryAndPriority(t *testing.T) {
	cases := map[string]string{
		"":            "",
		"   ":         "",
		"dev":         "dev",
		"Development": "dev",
		"开发":          "dev",
		"test":        "test",
		"TESTING":     "test",
		"测试":          "test",
		"prod":        "prod",
		" PRD ":       "prod",
		"生产":          "prod",
		"unset":       "unset",
		" UNSET ":     "unset",
	}
	for raw, want := range cases {
		got, err := parseEnvironmentQuery(raw)
		if err != nil {
			t.Fatalf("parseEnvironmentQuery(%q) unexpected err: %v", raw, err)
		}
		if got != want {
			t.Fatalf("parseEnvironmentQuery(%q) = %q, want %q", raw, got, want)
		}
	}
	for _, invalid := range []string{"staging", "preprod", "unknown"} {
		if _, err := parseEnvironmentQuery(invalid); err == nil {
			t.Fatalf("parseEnvironmentQuery(%q) expected error", invalid)
		}
	}

	if !(environmentPriority("prod") < environmentPriority("test") &&
		environmentPriority("test") < environmentPriority("dev") &&
		environmentPriority("dev") < environmentPriority("")) {
		t.Fatal("expected prod < test < dev < unset priority")
	}
	if !matchesEnvironment("", "unset") || matchesEnvironment("dev", "unset") {
		t.Fatal("unset matching failed")
	}
	if !matchesEnvironment("prod", "prod") || matchesEnvironment("dev", "prod") {
		t.Fatal("exact matching failed")
	}
	if !matchesEnvironment("anything", "") {
		t.Fatal("empty filter must match all")
	}
}

func TestDashboardHandlersInvalidEnvironmentReturns400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	homeSvc := NewHomeService(nil, nil)
	clusterSvc := NewClusterDashboardService(nil, nil, nil)
	jobSvc := NewJobDashboardService(nil)
	volSvc := NewVolumeService(nil, nil)
	hostSvc := NewHostDashboardService(envHostInventory{}, nil)

	r.GET("/home", NewHomeHandler(homeSvc).GetHomeSummary)
	r.GET("/volume", NewVolumeHandler(volSvc).GetVolume)
	r.GET("/clusters", NewClusterDashboardHandler(clusterSvc).GetClusterDashboard)
	r.GET("/clusters/detail", NewClusterDetailHandler(clusterSvc).GetClusterDetail)
	r.GET("/jobs", NewJobDashboardHandler(jobSvc).GetJobDashboard)
	r.GET("/hosts", NewHostDashboardHandler(hostSvc).GetHostDashboard)

	paths := []string{
		"/home?environment=staging",
		"/volume?environment=staging",
		"/clusters?environment=staging",
		"/clusters/detail?group=jvm&cluster_id=1&environment=staging",
		"/jobs?environment=staging",
		"/hosts?environment=staging",
	}
	for _, tc := range []struct {
		loc  locale.Locale
		want string
	}{
		{locale.ZH, "无效的 environment 参数"},
		{locale.EN, "Invalid environment parameter"},
	} {
		for _, path := range paths {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req = req.WithContext(locale.WithLocale(req.Context(), tc.loc))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s (%s) status = %d, want 400 (body=%s)", path, tc.loc, rec.Code, rec.Body.String())
			}
			var body DashboardDataResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal %s: %v", path, err)
			}
			if !strings.Contains(body.ErrorMsg, tc.want) {
				t.Fatalf("%s (%s) error_msg = %q, want substring %q", path, tc.loc, body.ErrorMsg, tc.want)
			}
		}
	}
}

func TestHomeSummaryEnvironmentFilterAndSorting(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	clusters := envClusterSource{items: []*cluster.Cluster{
		{ID: 1, Name: "c-unset", Environment: ""},
		{ID: 2, Name: "c-dev", Environment: "dev"},
		{ID: 3, Name: "c-test", Environment: "test"},
		{ID: 4, Name: "c-prod-a", Environment: "prod"},
		{ID: 5, Name: "c-prod-b", Environment: "prod"},
	}}
	cdcA, cdcB := 12.0, 25.0
	jobs := &envHomeJobs{
		briefs: map[uint]syncapp.JobBrief{
			101: {ID: 101, ClusterID: 1},
			102: {ID: 102, ClusterID: 2},
			103: {ID: 103, ClusterID: 3},
			104: {ID: 104, ClusterID: 4},
			105: {ID: 105, ClusterID: 5},
		},
		byCluster: map[uint]*syncapp.HomeJobSummary{
			0: {Running: 5, Attention: []syncapp.HomeAttentionItem{
				{Kind: "job_failed", Severity: "critical", Title: "unset-fail", JobID: 101, At: now.Add(-1 * time.Minute)},
				{Kind: "job_failed", Severity: "critical", Title: "dev-fail", JobID: 102, At: now.Add(-2 * time.Minute)},
				{Kind: "job_failed", Severity: "critical", Title: "test-fail", JobID: 103, At: now.Add(-3 * time.Minute)},
				{Kind: "job_failed", Severity: "critical", Title: "prod-fail", JobID: 104, At: now.Add(-4 * time.Minute)},
			}},
			4: {Running: 2, RunningStreaming: 2, Failed24h: 1, WriteQPS: 10, ReadQPS: 12, MaxCDCDelaySeconds: &cdcA, WriteTrend: [][2]float64{{1000, 3}}, CDCTrend: [][2]float64{{1000, 4}}, TrendSource: promquery.SourcePrometheus},
			5: {Running: 3, RunningBatch: 3, Failed24h: 2, WriteQPS: 20, ReadQPS: 25, MaxCDCDelaySeconds: &cdcB, MaxCDCJobID: 105, WriteTrend: [][2]float64{{1000, 7}}, CDCTrend: [][2]float64{{1000, 9}}, TrendSource: promquery.SourcePrometheus},
			2: {Running: 1, Attention: []syncapp.HomeAttentionItem{{Kind: "job_failed", Severity: "warning", Title: "dev-only", JobID: 102, At: now}}},
			1: {Running: 4},
		},
	}
	mon := &envHomeMonitoring{
		health: &monitoring.ClusterHealthData{Clusters: []*monitoring.ClusterHealthItem{
			{ClusterID: 1, HealthStatus: "healthy", TotalNodes: 1, OnlineNodes: 1},
			{ClusterID: 2, HealthStatus: "degraded", TotalNodes: 2, OnlineNodes: 1, ActiveAlerts: 1},
			{ClusterID: 3, HealthStatus: "healthy", TotalNodes: 2, OnlineNodes: 2},
			{ClusterID: 4, HealthStatus: "healthy", TotalNodes: 3, OnlineNodes: 3, ActiveAlerts: 2, CriticalAlerts: 1},
			{ClusterID: 5, HealthStatus: "unhealthy", TotalNodes: 2, OnlineNodes: 1, ActiveAlerts: 3, CriticalAlerts: 2},
		}},
		alerts: map[string][]*monitoring.AlertInstance{
			"4": {{AlertID: "a4", AlertName: "prod-alert", ClusterID: "4", Severity: monitoring.AlertSeverityCritical, FiringAt: now.Add(-10 * time.Minute)}},
			"5": {{AlertID: "a5", AlertName: "prod-b-alert", ClusterID: "5", Severity: monitoring.AlertSeverityWarning, FiringAt: now.Add(-5 * time.Minute)}},
			"2": {{AlertID: "a2", AlertName: "dev-alert", ClusterID: "2", Severity: monitoring.AlertSeverityCritical, FiringAt: now}},
		},
	}

	svc := NewHomeService(jobs, mon)
	svc.SetClusterSource(clusters)
	svc.now = func() time.Time { return now }

	all := svc.GetHomeSummaryForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 0, "")
	if len(all.Attention) != 4 {
		t.Fatalf("all attention len = %d, want 4", len(all.Attention))
	}
	wantTitles := []string{"prod-fail", "test-fail", "dev-fail", "unset-fail"}
	wantEnvs := []string{"prod", "test", "dev", ""}
	for i := range wantTitles {
		if all.Attention[i].Title != wantTitles[i] || all.Attention[i].ClusterEnvironment != wantEnvs[i] {
			t.Fatalf("attention[%d] = (%s, %q), want (%s, %q)", i, all.Attention[i].Title, all.Attention[i].ClusterEnvironment, wantTitles[i], wantEnvs[i])
		}
	}
	raw, err := json.Marshal(all.Attention[3])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "cluster_environment") {
		t.Fatalf("unset cluster_environment must be omitted: %s", raw)
	}

	jobs.calls = nil
	mon.alertCalls = nil
	prod := svc.GetHomeSummaryForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 0, "prod")
	if prod.Clusters.Total != 2 || prod.Clusters.Healthy != 1 || prod.Clusters.Unhealthy != 1 || prod.Alerts.Active != 5 || prod.Alerts.Critical != 3 {
		t.Fatalf("prod clusters/alerts = %+v / %+v", prod.Clusters, prod.Alerts)
	}
	if prod.Jobs.Running != 5 || prod.Jobs.RunningStreaming != 2 || prod.Jobs.RunningBatch != 3 || prod.Jobs.Failed24h != 3 || prod.Jobs.WriteQPS != 30 {
		t.Fatalf("prod jobs = %+v", prod.Jobs)
	}
	if prod.Jobs.MaxCDCDelaySeconds == nil || *prod.Jobs.MaxCDCDelaySeconds != 25 || prod.Jobs.WriteTrend[0][1] != 10 || prod.Jobs.CDCTrend[0][1] != 9 {
		t.Fatalf("prod cdc/trends = %+v", prod.Jobs)
	}
	if len(prod.Attention) != 2 || prod.Attention[0].AlertID != "a4" || prod.Attention[0].ClusterEnvironment != "prod" {
		t.Fatalf("prod attention = %+v", prod.Attention)
	}

	jobs.calls = nil
	mon.alertCalls = nil
	mon.healthCalls = 0
	unset := svc.GetHomeSummaryForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 0, "unset")
	if unset.Clusters.Total != 1 || unset.Jobs.Running != 4 {
		t.Fatalf("unset summary = %+v", unset)
	}

	jobs.calls = nil
	mon.alertCalls = nil
	mon.healthCalls = 0
	mismatch := svc.GetHomeSummaryForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 2, "prod")
	if mismatch.Clusters.Total != 0 || mismatch.Jobs.Running != 0 || len(mismatch.Attention) != 0 || len(jobs.calls) != 0 || mon.healthCalls != 0 {
		t.Fatalf("mismatch must return empty without calling providers: %+v calls=%v health=%d", mismatch, jobs.calls, mon.healthCalls)
	}

	svcEmpty := NewHomeService(jobs, mon)
	svcEmpty.SetClusterSource(envClusterSource{items: []*cluster.Cluster{{ID: 1, Name: "only-prod", Environment: "prod"}}})
	jobs.calls = nil
	mon.healthCalls = 0
	empty := svcEmpty.GetHomeSummaryForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 0, "dev")
	if empty.Clusters.Total != 0 || empty.Jobs.Running != 0 || len(empty.Attention) != 0 || len(jobs.calls) != 0 || mon.healthCalls != 0 {
		t.Fatalf("empty env match must skip providers: %+v calls=%v health=%d", empty, jobs.calls, mon.healthCalls)
	}
}

func TestClusterDashboardEnvironmentFilterSortingAndEmptyMatch(t *testing.T) {
	withPrometheus(t, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	clusters := envClusterSource{
		items: []*cluster.Cluster{
			{ID: 1, Name: "c-unset", Environment: ""},
			{ID: 2, Name: "c-dev", Environment: "dev"},
			{ID: 3, Name: "c-test", Environment: "test"},
			{ID: 4, Name: "c-prod-a", Environment: "prod"},
			{ID: 5, Name: "c-prod-b", Environment: "prod"},
		},
		nodes: map[uint][]*cluster.NodeInfo{
			1: {{ID: 11, HostIP: "10.0.0.1", HazelcastPort: 5801}},
			2: {{ID: 21, HostIP: "10.0.0.2", HazelcastPort: 5801}},
			4: {{ID: 41, HostIP: "10.0.0.4", HazelcastPort: 5801}},
			5: {{ID: 51, HostIP: "10.0.0.5", HazelcastPort: 5801}},
		},
	}
	var queries []string
	svc := NewClusterDashboardService(fakeHealth{}, clusters, fakeRunning{})
	svc.now = func() time.Time { return now }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(&queries, q)
		return nil, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(&queries, q)
		return nil, nil
	}

	all, err := svc.GetClusterDashboardForEnvironment(context.Background(), 0, "1h", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []uint{4, 5, 3, 2, 1}
	for i, want := range wantIDs {
		if all.Clusters[i].ID != want {
			t.Fatalf("clusters[%d].ID = %d, want %d", i, all.Clusters[i].ID, want)
		}
	}
	if all.Clusters[0].Environment != "prod" || all.Clusters[4].Environment != "" {
		t.Fatalf("unexpected envs: %+v", all.Clusters)
	}

	queries = nil
	prod, err := svc.GetClusterDashboardForEnvironment(context.Background(), 0, "1h", nil, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if len(prod.Clusters) != 2 || prod.Clusters[0].ID != 4 || prod.Clusters[1].ID != 5 {
		t.Fatalf("prod clusters = %+v", prod.Clusters)
	}
	if len(queries) == 0 {
		t.Fatal("expected scoped PromQL queries for matching prod clusters")
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id=~"4|5"`) {
			t.Fatalf("unscoped PromQL query under environment=prod: %s", q)
		}
	}

	queries = nil
	unset, err := svc.GetClusterDashboardForEnvironment(context.Background(), 0, "1h", nil, "unset")
	if err != nil {
		t.Fatal(err)
	}
	if len(unset.Clusters) != 1 || unset.Clusters[0].ID != 1 {
		t.Fatalf("unset clusters = %+v", unset.Clusters)
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id="1"`) {
			t.Fatalf("unscoped PromQL query under environment=unset: %s", q)
		}
	}

	queries = nil
	mismatch, err := svc.GetClusterDashboardForEnvironment(context.Background(), 2, "1h", nil, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if len(mismatch.Nodes) != 0 || len(mismatch.Series) != 0 || len(queries) != 0 {
		t.Fatalf("mismatched cluster_id+env must skip PromQL: nodes=%d series=%d queries=%d", len(mismatch.Nodes), len(mismatch.Series), len(queries))
	}

	emptySvc := NewClusterDashboardService(fakeHealth{}, envClusterSource{items: []*cluster.Cluster{{ID: 1, Name: "only-prod", Environment: "prod"}}}, fakeRunning{})
	emptySvc.now = func() time.Time { return now }
	emptySvc.rangeQuery = svc.rangeQuery
	emptySvc.instantQuery = svc.instantQuery
	queries = nil
	empty, err := emptySvc.GetClusterDashboardForEnvironment(context.Background(), 0, "1h", nil, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Clusters) != 0 || len(empty.Nodes) != 0 || len(empty.Series) != 0 || len(queries) != 0 || empty.Signals == nil {
		t.Fatalf("empty env match must return zeroed payload without PromQL: %+v queries=%d", empty, len(queries))
	}
}

func TestClusterDetailEnvironmentFilterAndMismatch(t *testing.T) {
	withPrometheus(t, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	clusters := envClusterSource{items: []*cluster.Cluster{
		{ID: 1, Name: "prod-1", Environment: "prod"},
		{ID: 2, Name: "dev-1", Environment: "dev"},
		{ID: 3, Name: "prod-2", Environment: "prod"},
	}}
	var queries []string
	svc := NewClusterDashboardService(fakeHealth{}, clusters, fakeRunning{})
	svc.now = func() time.Time { return now }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(&queries, q)
		return nil, nil
	}

	okDetail, err := svc.GetClusterDetailForEnvironment(context.Background(), 1, "1h", nil, "jvm", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if okDetail.Environment != "prod" || len(queries) == 0 {
		t.Fatalf("expected matching prod detail, got env=%q queries=%d", okDetail.Environment, len(queries))
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id="1"`) {
			t.Fatalf("expected cluster_id=1 in %s", q)
		}
	}

	queries = nil
	mismatch, err := svc.GetClusterDetailForEnvironment(context.Background(), 2, "1h", nil, "jvm", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if mismatch.Reason != "environment_mismatch" || len(mismatch.Panels) != 0 || len(mismatch.Events) != 0 || len(queries) != 0 {
		t.Fatalf("unexpected mismatch detail: %+v queries=%d", mismatch, len(queries))
	}

	queries = nil
	allProd, err := svc.GetClusterDetailForEnvironment(context.Background(), 0, "1h", nil, "jvm", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if allProd.Environment != "prod" || len(queries) == 0 {
		t.Fatalf("expected prod detail queries, got %+v queries=%d", allProd, len(queries))
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id=~"1|3"`) {
			t.Fatalf("expected multi-cluster selector in %s", q)
		}
	}

	queries = nil
	empty, err := svc.GetClusterDetailForEnvironment(context.Background(), 0, "1h", nil, "jvm", "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Panels) != 0 || len(empty.Events) != 0 || len(queries) != 0 {
		t.Fatalf("empty env match must skip PromQL: %+v queries=%d", empty, len(queries))
	}
}

func TestJobDashboardEnvironmentFilterAndEmptyMatch(t *testing.T) {
	withPrometheus(t, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	clusters := envClusterSource{items: []*cluster.Cluster{
		{ID: 1, Name: "prod-1", Environment: "prod"},
		{ID: 2, Name: "dev-1", Environment: "dev"},
		{ID: 3, Name: "prod-2", Environment: "prod"},
	}}
	source := &envJobDashboardSource{
		briefs: map[uint]syncapp.JobBrief{
			10: {ID: 10, TaskID: 1, ClusterID: 1, Name: "orders", Viewable: true},
		},
		calendars: map[uint]*syncapp.JobCalendar{
			1: {Weeks: 1, EndDate: "2026-12-01", Runs: [][]int{{2}}, Failed: [][]int{{1}}},
			3: {Weeks: 1, EndDate: "2026-12-01", Runs: [][]int{{4}}, Failed: [][]int{{0}}},
		},
		annotations: map[uint][]syncapp.JobAnnotation{
			1: {{TsMs: 100, Kind: "job_failed", JobID: 10}},
			3: {{TsMs: 200, Kind: "job_recovered", JobID: 30}},
		},
	}
	var queries []string
	svc := NewJobDashboardService(source)
	svc.SetClusterSource(clusters)
	svc.now = func() time.Time { return now }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(&queries, q)
		return nil, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(&queries, q)
		if strings.Contains(q, "count_over_time") {
			return []promquery.Sample{{Metric: map[string]string{"job_id": "10"}, Value: 42}}, nil
		}
		return nil, nil
	}

	prod, err := svc.GetJobDashboardForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 0, "1h", nil, 1, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if prod.Calendar == nil || prod.Calendar.Runs[0][0] != 6 || prod.Calendar.Failed[0][0] != 1 {
		t.Fatalf("merged calendar = %+v", prod.Calendar)
	}
	if len(prod.Annotations) != 2 || prod.Annotations[0].TsMs != 200 {
		t.Fatalf("merged annotations = %+v", prod.Annotations)
	}
	if len(prod.TopWrite) != 1 || prod.TopWrite[0].ClusterEnvironment != "prod" {
		t.Fatalf("top write env missing: %+v", prod.TopWrite)
	}
	if len(queries) == 0 {
		t.Fatal("expected PromQL queries")
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id=~"1|3"`) {
			t.Fatalf("unscoped job PromQL under prod: %s", q)
		}
	}

	queries = nil
	source.calendarCalls = nil
	source.annotationCalls = nil
	empty, err := svc.GetJobDashboardForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 0, "1h", nil, 1, "test")
	if err != nil {
		t.Fatal(err)
	}
	if empty.Calendar != nil || len(empty.Annotations) != 0 || len(queries) != 0 || len(source.calendarCalls) != 0 || len(source.annotationCalls) != 0 {
		t.Fatalf("empty job env match must skip queries and source calls: %+v queries=%d", empty, len(queries))
	}

	queries = nil
	source.calendarCalls = nil
	mismatch, err := svc.GetJobDashboardForEnvironment(context.Background(), executionapp.Actor{IsAdmin: true}, 2, "1h", nil, 1, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if mismatch.Calendar != nil || len(queries) != 0 || len(source.calendarCalls) != 0 {
		t.Fatalf("mismatch job query must skip PromQL: %+v queries=%d", mismatch, len(queries))
	}
}

func TestVolumeEnvironmentFilterAndEmptyMatch(t *testing.T) {
	withPrometheus(t, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	clusters := envClusterSource{items: []*cluster.Cluster{
		{ID: 1, Name: "prod-1", Environment: "prod"},
		{ID: 2, Name: "dev-1", Environment: "dev"},
		{ID: 3, Name: "prod-2", Environment: "prod"},
		{ID: 4, Name: "unset-1", Environment: ""},
	}}
	var queries []string
	svc := NewVolumeService(&fakeVolumeTasks{}, clusters)
	svc.now = func() time.Time { return now }
	svc.oldestSample = func() (time.Time, bool) { return time.Time{}, false }
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(&queries, q)
		return nil, nil
	}
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(&queries, q)
		return nil, nil
	}

	if _, err := svc.GetVolumeForEnvironment(context.Background(), executionapp.Actor{}, 0, "1h", nil, "", "none", "prod"); err != nil {
		t.Fatal(err)
	}
	if len(queries) == 0 {
		t.Fatal("expected volume PromQL queries for prod")
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id=~"1|3"`) {
			t.Fatalf("unscoped volume PromQL under prod: %s", q)
		}
	}

	queries = nil
	if _, err := svc.GetVolumeForEnvironment(context.Background(), executionapp.Actor{}, 0, "1h", nil, "", "none", "unset"); err != nil {
		t.Fatal(err)
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id="4"`) {
			t.Fatalf("unscoped volume PromQL under unset: %s", q)
		}
	}

	queries = nil
	empty, err := svc.GetVolumeForEnvironment(context.Background(), executionapp.Actor{}, 0, "1h", nil, "hour", "cluster", "test")
	if err != nil {
		t.Fatal(err)
	}
	if empty.Totals == nil || empty.Totals.Window.ReadRows != 0 || len(empty.Buckets) != 0 || len(empty.Series) != 0 || len(queries) != 0 {
		t.Fatalf("empty volume env match must return zeroed payload without PromQL: %+v queries=%d", empty, len(queries))
	}

	queries = nil
	mismatch, err := svc.GetVolumeForEnvironment(context.Background(), executionapp.Actor{}, 2, "1h", nil, "", "none", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if mismatch.Totals == nil || mismatch.Totals.Window.WriteRows != 0 || len(queries) != 0 {
		t.Fatalf("mismatched cluster_id+env volume must skip PromQL: %+v queries=%d", mismatch, len(queries))
	}
}

func TestHostDashboardEnvironmentFilterAndSorting(t *testing.T) {
	withPrometheus(t, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	hosts := envHostInventory{hosts: []*host.Host{
		{ID: 1, Name: "h-unset", Environment: "", HostType: host.HostTypeBareMetal, AgentID: "a1"},
		{ID: 2, Name: "h-dev", Environment: "dev", HostType: host.HostTypeBareMetal, AgentID: "a2"},
		{ID: 3, Name: "h-test", Environment: "test", HostType: host.HostTypeBareMetal, AgentID: "a3"},
		{ID: 4, Name: "h-prod", Environment: "prod", HostType: host.HostTypeBareMetal, AgentID: "a4"},
	}}
	clusters := envClusterSource{
		items: []*cluster.Cluster{
			{ID: 1, Name: "prod-c", Environment: "prod"},
			{ID: 2, Name: "dev-c", Environment: "dev"},
		},
		nodes: map[uint][]*cluster.NodeInfo{
			1: {{ID: 10, HostID: 1}},
		},
	}
	var queries []string
	svc := NewHostDashboardService(hosts, clusters)
	svc.now = func() time.Time { return now }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(&queries, q)
		return nil, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(&queries, q)
		return nil, nil
	}

	all, err := svc.GetHostDashboardForEnvironment(context.Background(), 0, "1h", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []uint{4, 3, 2, 1}
	for i, want := range wantIDs {
		if all.Hosts[i].ID != want {
			t.Fatalf("hosts[%d].ID = %d, want %d", i, all.Hosts[i].ID, want)
		}
	}
	if all.Hosts[0].Environment != "prod" || all.Hosts[3].Environment != "" {
		t.Fatalf("unexpected host envs: %+v", all.Hosts)
	}

	queries = nil
	prod, err := svc.GetHostDashboardForEnvironment(context.Background(), 0, "1h", nil, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if len(prod.Hosts) != 1 || prod.Hosts[0].ID != 4 {
		t.Fatalf("prod hosts = %+v", prod.Hosts)
	}
	for _, q := range queries {
		if !strings.Contains(q, `host_id=~"4"`) {
			t.Fatalf("unscoped host PromQL under prod: %s", q)
		}
	}

	queries = nil
	byCluster, err := svc.GetHostDashboardForEnvironment(context.Background(), 1, "1h", nil, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if len(byCluster.Hosts) != 1 || byCluster.Hosts[0].ID != 1 {
		t.Fatalf("cluster-scoped matching env should return cluster hosts, got %+v", byCluster.Hosts)
	}

	queries = nil
	mismatch, err := svc.GetHostDashboardForEnvironment(context.Background(), 2, "1h", nil, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if len(mismatch.Hosts) != 0 || len(queries) != 0 {
		t.Fatalf("mismatched cluster_id+env host dashboard must skip PromQL: %+v queries=%d", mismatch, len(queries))
	}

	emptySvc := NewHostDashboardService(envHostInventory{hosts: []*host.Host{{ID: 4, Name: "h-prod", Environment: "prod", HostType: host.HostTypeBareMetal, AgentID: "a4"}}}, clusters)
	emptySvc.now = func() time.Time { return now }
	emptySvc.rangeQuery = svc.rangeQuery
	emptySvc.instantQuery = svc.instantQuery
	queries = nil
	empty, err := emptySvc.GetHostDashboardForEnvironment(context.Background(), 0, "1h", nil, "unset")
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Hosts) != 0 || len(queries) != 0 {
		t.Fatalf("empty host env match must skip PromQL: %+v queries=%d", empty, len(queries))
	}
}

func TestOverviewClusterAndHostSummariesEnvironment(t *testing.T) {
	svc := NewOverviewService(nil, nil, nil, 30*time.Second, time.Time{})
	clusters := []*cluster.Cluster{
		{ID: 1, Name: "unset", Environment: "", DeploymentMode: cluster.DeploymentModeSeparated},
		{ID: 2, Name: "dev", Environment: "dev", DeploymentMode: cluster.DeploymentModeSeparated},
		{ID: 3, Name: "test", Environment: "test", DeploymentMode: cluster.DeploymentModeSeparated},
		{ID: 4, Name: "prod", Environment: "prod", DeploymentMode: cluster.DeploymentModeSeparated},
	}
	summaries := svc.buildClusterSummaries(context.Background(), clusters, map[uint]bool{}, 10)
	wantIDs := []uint{4, 3, 2, 1}
	for i, want := range wantIDs {
		if summaries[i].ID != want {
			t.Fatalf("summaries[%d].ID = %d, want %d", i, summaries[i].ID, want)
		}
	}
	if summaries[0].Environment != "prod" || summaries[3].Environment != "" {
		t.Fatalf("unexpected cluster summary envs: %+v", summaries)
	}
	hostSummaries := svc.buildHostSummaries(context.Background(), []*host.Host{{ID: 9, Name: "h9", Environment: "prod"}}, clusters, 10)
	if len(hostSummaries) != 1 || hostSummaries[0].Environment != "prod" {
		t.Fatalf("unexpected host summary envs: %+v", hostSummaries)
	}
}
