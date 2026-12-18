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
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql"
)

type fakeJobSource struct {
	asked []uint
}

func (f *fakeJobSource) DescribeJobsForDashboard(_ context.Context, _ executionapp.Actor, ids []uint) (map[uint]syncapp.JobBrief, error) {
	f.asked = ids
	return map[uint]syncapp.JobBrief{
		1: {ID: 1, TaskID: 10, ClusterID: 1, Name: "orders", Sources: []string{"MySQL-CDC"}, Sinks: []string{"Doris", "Console"}, Viewable: true},
		2: {ID: 2, TaskID: 20, ClusterID: 1, Name: "ledger", Sources: []string{"Postgres-CDC"}, Sinks: []string{"Doris"}},
	}, nil
}

func (f *fakeJobSource) JobRunCalendar(context.Context, uint, int, time.Time) (*syncapp.JobCalendar, error) {
	return &syncapp.JobCalendar{Weeks: 16, EndDate: "2026-11-15"}, nil
}

func (f *fakeJobSource) JobAnnotationsBetween(context.Context, executionapp.Actor, uint, time.Time, time.Time) ([]syncapp.JobAnnotation, error) {
	return []syncapp.JobAnnotation{{TsMs: 1, Kind: "job_failed", JobID: 2}}, nil
}

func newTestJobService(source *fakeJobSource, queries *[]string) *JobDashboardService {
	svc := NewJobDashboardService(source)
	svc.now = func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(queries, q)
		if strings.Contains(q, "bytes") {
			return nil, errors.New("boom")
		}
		return []promquery.Series{{Metric: map[string]string{}, Points: [][2]float64{{1000, 5}}}}, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(queries, q)
		job := func(id string, v float64, extra ...string) promquery.Sample {
			m := map[string]string{"job_id": id}
			for i := 0; i+1 < len(extra); i += 2 {
				m[extra[i]] = extra[i+1]
			}
			return promquery.Sample{Metric: m, Value: v}
		}
		switch {
		case strings.Contains(q, "topk(8") && strings.Contains(q, "count_over_time"):
			return []promquery.Sample{job("1", 250), job("2", 10), job("3", 0)}, nil
		case strings.Contains(q, "increase(stx_job_sink_write_rows_total"):
			return []promquery.Sample{job("1", 7200), job("2", 3600), job("3", 0)}, nil
		case strings.Contains(q, "cdc_delay"):
			return []promquery.Sample{job("2", 74), job("1", 3)}, nil
		case strings.Contains(q, "checkpoint_duration"):
			return []promquery.Sample{job("1", 2.5)}, nil
		case strings.Contains(q, "checkpoint_failed"):
			return []promquery.Sample{job("1", 2)}, nil
		case strings.Contains(q, "busy_ratio"):
			return []promquery.Sample{job("1", 0.4, "vertex", "Source[0]"), job("2", 0.4, "vertex", "Sink[0]")}, nil
		case strings.Contains(q, "backpressure"):
			return []promquery.Sample{job("1", 0.82, "edge", "Sink[0]")}, nil
		}
		return nil, nil
	}
	return svc
}

func TestJobDashboardAggregatesOverTheWindow(t *testing.T) {
	withPrometheus(t, true)
	source := &fakeJobSource{}
	var queries []string
	got, err := newTestJobService(source, &queries).GetJobDashboard(context.Background(), executionapp.Actor{UserID: 2}, 0, "1h", nil, 16)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if got.WindowSeconds != 3600 || len(got.Throughput) != 4 || len(got.Throughput[1].Points) != 1 || len(got.Throughput[2].Points) != 0 {
		t.Fatalf("throughput = %+v", got.Throughput)
	}
	if len(got.TopWrite) != 2 || got.TopWrite[0].JobID != 1 || got.TopWrite[0].Value != 250 || got.TopWrite[1].Value != 10 {
		t.Fatalf("top write = %+v", got.TopWrite)
	}
	if got.TopWrite[1].Name != "ledger" || got.TopWrite[1].Viewable || !got.TopWrite[0].Viewable {
		t.Fatalf("names / viewable = %+v", got.TopWrite)
	}
	if got.TopCDC[0].JobID != 2 || got.TopCDC[0].Value != 74 {
		t.Fatalf("top cdc = %+v", got.TopCDC)
	}
	if len(got.Checkpoints) != 1 || *got.Checkpoints[0].MaxSeconds != 2.5 || *got.Checkpoints[0].Failures != 2 {
		t.Fatalf("checkpoints = %+v", got.Checkpoints)
	}
	if len(got.Hotspots) != 3 || got.Hotspots[0].Kind != "backpressure" || got.Hotspots[0].Vertex != "Sink[0]" {
		t.Fatalf("hotspots = %+v", got.Hotspots)
	}
	for _, item := range got.Hotspots {
		if item.Kind == "busy" && ((item.JobID == 1 && item.Vertex != "Source[0]") || (item.JobID == 2 && item.Vertex != "Sink[0]")) {
			t.Fatalf("equal values must keep their own vertex: %+v", got.Hotspots)
		}
	}
	flow := map[string]float64{}
	for _, link := range got.Flow {
		flow[link.Source+">"+link.Sink] = link.Value
	}
	if flow["MySQL-CDC>Doris"] != 3600 || flow["MySQL-CDC>Console"] != 3600 || flow["Postgres-CDC>Doris"] != 3600 || len(flow) != 3 {
		t.Fatalf("flow = %v", flow)
	}
	if len(got.PartialErrors) != 2 || got.Calendar == nil || len(got.Annotations) != 1 {
		t.Fatalf("partial %v calendar %v annotations %v", got.PartialErrors, got.Calendar, got.Annotations)
	}
	for _, q := range queries {
		if strings.Contains(q, "increase(") && !strings.Contains(q, "[3600s]") {
			t.Fatalf("window aggregate %q must use the window span", q)
		}
	}
}

func TestJobDashboardScopesAndDegrades(t *testing.T) {
	withPrometheus(t, true)
	var queries []string
	if _, err := newTestJobService(&fakeJobSource{}, &queries).GetJobDashboard(context.Background(), executionapp.Actor{}, 3, "15m", nil, 16); err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id="3"`) {
			t.Fatalf("query %q not scoped", q)
		}
	}
	withPrometheus(t, false)
	queries = nil
	got, err := newTestJobService(&fakeJobSource{}, &queries).GetJobDashboard(context.Background(), executionapp.Actor{}, 0, "", nil, 16)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if got.Source != "none" || len(queries) != 0 || got.Calendar == nil || len(got.TopWrite) != 0 || got.TopWrite == nil {
		t.Fatalf("no-prometheus dashboard = %+v", got)
	}
	if _, err := newTestJobService(&fakeJobSource{}, &queries).GetJobDashboard(context.Background(), executionapp.Actor{}, 0, "3h", nil, 16); !errors.Is(err, ErrInvalidJobDashboardQuery) {
		t.Fatalf("bad range err = %v", err)
	}
}

func TestJobDashboardUsesCleanedUpPlaceholderForMissingJob(t *testing.T) {
	withPrometheus(t, true)
	source := &fakeJobSource{}
	svc := NewJobDashboardService(source)
	svc.now = func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(context.Context, string, time.Time, time.Time, int) ([]promquery.Series, error) {
		return nil, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		if strings.Contains(q, "increase(stx_job_sink_write_rows_total") {
			return []promquery.Sample{{Metric: map[string]string{"job_id": "99"}, Value: 1800}}, nil
		}
		return nil, nil
	}

	gotZh, err := svc.GetJobDashboard(context.Background(), executionapp.Actor{UserID: 2}, 0, "1h", nil, 16)
	if err != nil {
		t.Fatalf("zh dashboard: %v", err)
	}
	if len(gotZh.TopWrite) != 1 || gotZh.TopWrite[0].Name != "已清理作业" || gotZh.TopWrite[0].Viewable {
		t.Fatalf("zh top write = %+v", gotZh.TopWrite)
	}

	gotEn, err := svc.GetJobDashboard(locale.WithLocale(context.Background(), locale.EN), executionapp.Actor{UserID: 2}, 0, "1h", nil, 16)
	if err != nil {
		t.Fatalf("en dashboard: %v", err)
	}
	if len(gotEn.TopWrite) != 1 || gotEn.TopWrite[0].Name != "Cleaned-up job" || gotEn.TopWrite[0].Viewable {
		t.Fatalf("en top write = %+v", gotEn.TopWrite)
	}
}

func TestTopWriteQueryWithEmbeddedTSDB(t *testing.T) {
	ctx := context.Background()
	_ = embedts.Close()
	requireStart := func() {
		if err := embedts.Start(ctx, embedts.Options{
			Dir:               t.TempDir(),
			RetentionDuration: 40 * 24 * time.Hour,
			QueryTimeout:      10 * time.Second,
			MaxSamples:        2_000_000,
		}); err != nil {
			t.Fatalf("start tsdb: %v", err)
		}
	}
	requireStart()
	t.Cleanup(func() { _ = embedts.Close() })

	end := time.Now().UTC().Truncate(15 * time.Second).Add(-time.Minute)
	appendSeries := func(jobID string, start time.Time, step time.Duration, values []float64) {
		app := embedts.Appender(ctx)
		if app == nil {
			t.Fatal("appender is nil")
		}
		set := labels.FromStrings(labels.MetricName, "stx_job_sink_write_rows_total", "job_id", jobID)
		for i, value := range values {
			if _, err := app.Append(0, set, start.Add(time.Duration(i)*step).UnixMilli(), value); err != nil {
				t.Fatalf("append %s: %v", jobID, err)
			}
		}
		if err := app.Commit(); err != nil {
			t.Fatalf("commit %s: %v", jobID, err)
		}
	}
	continuous := make([]float64, 241)
	for i := range continuous {
		continuous[i] = float64(i * 150)
	}
	long := make([]float64, 769)
	for i := range long {
		long[i] = float64(i * 3600)
	}
	appendSeries("long", end.Add(-32*24*time.Hour), time.Hour, long)
	appendSeries("continuous", end.Add(-time.Hour), 15*time.Second, continuous)
	appendSeries("reset", end.Add(-45*time.Second), 15*time.Second, []float64{0, 100, 20, 50})
	appendSeries("single", end.Add(-30*time.Second), 15*time.Second, []float64{15000})
	appendSeries("short", end.Add(-time.Minute), 15*time.Second, []float64{0, 3750, 7500, 11250, 15000})

	evaluate := func(expr string, at time.Time, longWindow bool) promql.Vector {
		engine, queryable := embedts.QueryEngine()
		if longWindow {
			engine, queryable = embedts.QueryEngineLong()
		}
		query, err := engine.NewInstantQuery(ctx, queryable, nil, expr, at)
		if err != nil {
			t.Fatalf("new query %q: %v", expr, err)
		}
		defer query.Close()
		result := query.Exec(ctx)
		if result.Err != nil {
			t.Fatalf("query %q: %v", expr, result.Err)
		}
		vector, ok := result.Value.(promql.Vector)
		if !ok {
			t.Fatalf("query %q returned %T", expr, result.Value)
		}
		return vector
	}
	valueFor := func(vector promql.Vector, jobID string) (float64, bool) {
		for _, sample := range vector {
			if sample.Metric.Get("job_id") == jobID {
				return sample.F, true
			}
		}
		return 0, false
	}

	tests := []struct {
		name     string
		jobID    string
		window   string
		span     int
		interval float64
		long     bool
		want     float64
		present  bool
	}{
		{name: "one minute active in one hour", jobID: "short", window: "3600s", span: 3600, interval: 15, want: 250, present: true},
		{name: "continuous one hour", jobID: "continuous", window: "3600s", span: 3600, interval: 15, want: 10, present: true},
		{name: "single point", jobID: "single", window: "3600s", span: 3600, interval: 15, want: 0, present: false},
		{name: "counter reset", jobID: "reset", window: "3600s", span: 3600, interval: 15, want: 10.0 / 3, present: true},
		{name: "long window", jobID: "long", window: "2764800s", span: 32 * 24 * 3600, interval: 3600, long: true, want: 1, present: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			vector := evaluate(topWriteQuery("", test.window, test.span, test.interval), end, test.long)
			got, present := valueFor(vector, test.jobID)
			if present != test.present {
				t.Fatalf("present=%v want %v vector=%v", present, test.present, vector)
			}
			if present && math.Abs(got-test.want) > 0.1 {
				t.Fatalf("rate=%v want %v", got, test.want)
			}
		})
	}
}
