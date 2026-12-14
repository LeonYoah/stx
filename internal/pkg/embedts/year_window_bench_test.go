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
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/tsdb"
	"github.com/stretchr/testify/require"
)

const (
	yearBenchSeriesScrapeInterval    = 15 * time.Second
	yearBenchBlockSize               = 7 * 24 * time.Hour
	yearBenchGateSeriesCount         = 200
	yearBenchObservationSeriesCount  = 1000
	yearBenchGateMaxLatency          = DefaultQueryTimeout * 4
	yearBenchObservationQueryTimeout = 2 * time.Minute
)

type yearWindowBenchProfile struct {
	seriesCount  int
	queryTimeout time.Duration
	maxLatency   time.Duration
}

func yearWindowBenchProfiles(rawMode string) ([]yearWindowBenchProfile, bool) {
	switch strings.TrimSpace(rawMode) {
	case "1":
		return []yearWindowBenchProfile{
			{
				seriesCount:  yearBenchGateSeriesCount,
				queryTimeout: DefaultQueryTimeout,
				maxLatency:   yearBenchGateMaxLatency,
			},
		}, true
	case "full":
		return []yearWindowBenchProfile{
			{
				seriesCount:  yearBenchGateSeriesCount,
				queryTimeout: DefaultQueryTimeout,
				maxLatency:   yearBenchGateMaxLatency,
			},
			{
				seriesCount:  yearBenchObservationSeriesCount,
				queryTimeout: yearBenchObservationQueryTimeout,
			},
		}, true
	default:
		return nil, false
	}
}

func TestYearWindowBenchProfiles(t *testing.T) {
	for _, rawMode := range []string{"", "0", "false", "invalid"} {
		profiles, ok := yearWindowBenchProfiles(rawMode)
		require.False(t, ok, "mode %q should be disabled", rawMode)
		require.Empty(t, profiles)
	}

	for _, rawMode := range []string{"1", " 1 "} {
		profiles, ok := yearWindowBenchProfiles(rawMode)
		require.True(t, ok)
		require.Len(t, profiles, 1)
		require.Equal(t, 200, profiles[0].seriesCount)
		require.Equal(t, DefaultQueryTimeout, profiles[0].queryTimeout)
		require.Equal(t, 32*time.Second, profiles[0].maxLatency)
		require.Equal(t, profiles[0].maxLatency, profiles[0].queryTimeout*4)
	}

	profiles, ok := yearWindowBenchProfiles("full")
	require.True(t, ok)
	require.Len(t, profiles, 2)
	require.Equal(t, 200, profiles[0].seriesCount)
	require.Equal(t, DefaultQueryTimeout, profiles[0].queryTimeout)
	require.Equal(t, 32*time.Second, profiles[0].maxLatency)
	require.Equal(t, 1000, profiles[1].seriesCount)
	require.Equal(t, 2*time.Minute, profiles[1].queryTimeout)
	require.Greater(t, profiles[1].queryTimeout*4, yearBenchGateMaxLatency)
	require.Zero(t, profiles[1].maxLatency)
}

func TestCapacity_YearWindow(t *testing.T) {
	profiles, ok := yearWindowBenchProfiles(os.Getenv("STX_TSDB_YEAR_BENCH"))
	if !ok {
		t.Skip("set STX_TSDB_YEAR_BENCH=1 (200 series gate) or STX_TSDB_YEAR_BENCH=full (200 gate + 1000 observation)")
	}
	ctx := context.Background()
	end := time.Now().UTC()
	start := end.Add(-365 * 24 * time.Hour)
	for _, profile := range profiles {
		t.Run(fmt.Sprintf("series=%d", profile.seriesCount), func(t *testing.T) {
			opts := testOptions(t)
			opts.MaxSamples = DefaultMaxSamples
			opts.QueryTimeout = profile.queryTimeout
			opts.RetentionDuration = 0

			seedYearJobBlocks(t, opts.Dir, profile.seriesCount, start, end)
			require.NoError(t, Start(ctx, opts))
			t.Cleanup(func() { _ = Close() })

			engine, queryable := QueryEngineLong()
			require.NotNil(t, engine)

			for _, qc := range []struct {
				name string
				expr string
				step time.Duration
			}{
				{"jobs_rate_range", `sum(rate(stx_job_sink_write_rows_total[2d]))`, 48 * time.Hour},
				{"jobs_increase_instant", `sum by (job_id) (increase(stx_job_sink_write_rows_total[1y]))`, 0},
				{"volume_daily_range", `increase(stx_job_sink_write_rows_total[1d])`, 24 * time.Hour},
			} {
				t0 := time.Now()
				var (
					res         *promql.Result
					took        time.Duration
					resultCount int
					resultUnit  string
				)
				if qc.step > 0 {
					qry, err := engine.NewRangeQuery(ctx, queryable, nil, qc.expr, start, end, qc.step)
					require.NoError(t, err)
					res = qry.Exec(ctx)
					qry.Close()
					took = time.Since(t0)
					require.NoError(t, res.Err)
					matrix, ok := res.Value.(promql.Matrix)
					require.True(t, ok)
					require.NotEmpty(t, matrix)
					resultCount = len(matrix)
					resultUnit = "series"
				} else {
					qry, err := engine.NewInstantQuery(ctx, queryable, nil, qc.expr, end)
					require.NoError(t, err)
					res = qry.Exec(ctx)
					qry.Close()
					took = time.Since(t0)
					require.NoError(t, res.Err)
					vector, ok := res.Value.(promql.Vector)
					require.True(t, ok)
					require.NotEmpty(t, vector)
					resultCount = len(vector)
					resultUnit = "samples"
				}
				if profile.maxLatency > 0 {
					t.Logf("%s took %s (%d %s)", qc.name, took, resultCount, resultUnit)
					require.Less(t, took, profile.maxLatency,
						"%s exceeded %s gate at %d series", qc.name, profile.maxLatency, profile.seriesCount)
				} else {
					t.Logf("%s took %s (%d %s, observation)", qc.name, took, resultCount, resultUnit)
				}
			}
		})
	}
}

func seedYearJobBlocks(t *testing.T, dir string, seriesCount int, start, end time.Time) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	series := make([]labels.Labels, seriesCount)
	for i := range series {
		series[i] = labels.FromStrings(labels.MetricName, "stx_job_sink_write_rows_total", "job_id", fmt.Sprint(i))
	}
	stepMs := int64(yearBenchSeriesScrapeInterval / time.Millisecond)
	blockMs := int64(yearBenchBlockSize / time.Millisecond)
	startMs, endMs := start.UnixMilli(), end.UnixMilli()
	blocks := 0
	for wStart := startMs; wStart < endMs; wStart += blockMs {
		wEnd := wStart + blockMs
		if wEnd > endMs {
			wEnd = endMs
		}
		w, err := tsdb.NewBlockWriter(logger, dir, blockMs)
		require.NoError(t, err)
		app := w.Appender(context.Background())
		for i, lset := range series {
			base := float64(i) * 1e9
			for ts := wStart; ts < wEnd; ts += stepMs {
				_, err := app.Append(0, lset, ts, base+float64((ts-startMs)/stepMs))
				require.NoError(t, err)
			}
		}
		require.NoError(t, app.Commit())
		_, err = w.Flush(context.Background())
		require.NoError(t, err)
		require.NoError(t, w.Close())
		blocks++
	}
	t.Logf("seeded %d counter series over %s into %d weekly blocks", seriesCount, end.Sub(start), blocks)
}
