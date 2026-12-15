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

package promquery

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/stretchr/testify/require"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
)

func setObservabilityEnabled(t *testing.T, enabled bool) {
	t.Helper()
	previous := config.Config.Observability.Enabled
	config.Config.Observability.Enabled = enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = previous })
}

func startEmbeddedForTest(t *testing.T, ctx context.Context) {
	t.Helper()
	require.NoError(t, embedts.Start(ctx, embedts.Options{
		Dir:               t.TempDir(),
		RetentionDuration: 24 * time.Hour,
		QueryTimeout:      5 * time.Second,
		MaxSamples:        1000,
	}))
	t.Cleanup(func() { _ = embedts.Close() })
}

func TestUnavailableReason_ObservabilityDisabled(t *testing.T) {
	setObservabilityEnabled(t, false)
	require.Equal(t, ReasonObservabilityDisabled, UnavailableReason())
}

func TestUnavailableReason_NotReady(t *testing.T) {
	setObservabilityEnabled(t, true)
	_ = embedts.Close()
	require.Equal(t, ReasonPrometheusUnavailable, UnavailableReason())
}

func TestUnavailableReason_Ready(t *testing.T) {
	setObservabilityEnabled(t, true)
	ctx := context.Background()
	startEmbeddedForTest(t, ctx)
	require.Empty(t, UnavailableReason())
}

func TestRangeInstant_NotReady(t *testing.T) {
	_ = embedts.Close()
	ctx := context.Background()
	_, err := Range(ctx, "up", time.Now().Add(-time.Hour), time.Now(), 60)
	require.Error(t, err)
	_, err = Instant(ctx, "up", time.Now())
	require.Error(t, err)
}

func TestRange_MatrixExpansion(t *testing.T) {
	setObservabilityEnabled(t, true)
	ctx := context.Background()
	startEmbeddedForTest(t, ctx)

	now := time.Now().UTC()
	baseMs := now.Add(-2 * time.Minute).UnixMilli()
	app := embedts.Appender(ctx)
	require.NotNil(t, app)
	for i := 0; i < 4; i++ {
		for _, instance := range []string{"a", "b"} {
			_, err := app.Append(0,
				labels.FromStrings(labels.MetricName, "stx_promquery_metric", "instance", instance, "job", "stx"),
				baseMs+int64(i)*15*1000, float64(i)+1)
			require.NoError(t, err)
		}
	}
	require.NoError(t, app.Commit())

	series, err := Range(ctx, `sum by (instance) (stx_promquery_metric)`,
		time.UnixMilli(baseMs), time.UnixMilli(baseMs+45*1000), 15)
	require.NoError(t, err)
	require.Len(t, series, 2)
	require.Equal(t, "a", series[0].Metric["instance"])
	require.Equal(t, "b", series[1].Metric["instance"])
	require.Len(t, series[0].Points, 4)
	require.Equal(t, [2]float64{float64(baseMs), 1}, series[0].Points[0])
	require.Equal(t, [2]float64{float64(baseMs + 45*1000), 4}, series[0].Points[3])
}

func TestRangeAndInstant_FilterNonFiniteValues(t *testing.T) {
	setObservabilityEnabled(t, true)
	ctx := context.Background()
	startEmbeddedForTest(t, ctx)

	now := time.Now().UTC()
	baseMs := now.Add(-2 * time.Minute).UnixMilli()
	app := embedts.Appender(ctx)
	require.NotNil(t, app)
	for i := 0; i < 4; i++ {
		ts := baseMs + int64(i)*15*1000
		_, err := app.Append(0,
			labels.FromStrings(labels.MetricName, "stx_promquery_zero", "instance", "a"),
			ts, 0)
		require.NoError(t, err)
		_, err = app.Append(0,
			labels.FromStrings(labels.MetricName, "stx_promquery_one", "instance", "a"),
			ts, 1)
		require.NoError(t, err)
	}
	require.NoError(t, app.Commit())

	nanSeries, err := Range(ctx, `stx_promquery_zero / stx_promquery_zero`,
		time.UnixMilli(baseMs), time.UnixMilli(baseMs+45*1000), 15)
	require.NoError(t, err)
	require.Empty(t, nanSeries)

	infSeries, err := Range(ctx, `stx_promquery_one / stx_promquery_zero`,
		time.UnixMilli(baseMs), time.UnixMilli(baseMs+45*1000), 15)
	require.NoError(t, err)
	require.Empty(t, infSeries)

	nanSamples, err := Instant(ctx, `stx_promquery_zero / stx_promquery_zero`, time.UnixMilli(baseMs+45*1000))
	require.NoError(t, err)
	require.Empty(t, nanSamples)

	infSamples, err := Instant(ctx, `stx_promquery_one / stx_promquery_zero`, time.UnixMilli(baseMs+45*1000))
	require.NoError(t, err)
	require.Empty(t, infSamples)

	_, err = json.Marshal(nanSeries)
	require.NoError(t, err)
	_, err = json.Marshal(infSamples)
	require.NoError(t, err)
}

func TestInstant_VectorExpansion(t *testing.T) {
	setObservabilityEnabled(t, true)
	ctx := context.Background()
	startEmbeddedForTest(t, ctx)

	now := time.Now().UTC()
	app := embedts.Appender(ctx)
	require.NotNil(t, app)
	_, err := app.Append(0, labels.FromStrings(labels.MetricName, "stx_promquery_instant", "instance", "a"), now.Add(-30*time.Second).UnixMilli(), 7.5)
	require.NoError(t, err)
	require.NoError(t, app.Commit())

	samples, err := Instant(ctx, "stx_promquery_instant", now)
	require.NoError(t, err)
	require.Len(t, samples, 1)
	require.Equal(t, "a", samples[0].Metric["instance"])
	require.Equal(t, 7.5, samples[0].Value)
	require.Equal(t, now.UnixMilli(), samples[0].TsMs)
}

func TestInstant_ScalarResultErrors(t *testing.T) {
	setObservabilityEnabled(t, true)
	ctx := context.Background()
	startEmbeddedForTest(t, ctx)
	_, err := Instant(ctx, "42", time.Now())
	require.Error(t, err)
}

func TestRangeWindow(t *testing.T) {
	t.Parallel()
	require.Equal(t, "1m", RangeWindow(30, time.Minute))
	require.Equal(t, "1m", RangeWindow(60, time.Minute))
	require.Equal(t, "5m", RangeWindow(60, 5*time.Minute))
	require.Equal(t, "10m", RangeWindow(600, 5*time.Minute))
	require.Equal(t, "2d", RangeWindow(172800, time.Minute))
}

func TestSampleGauge(t *testing.T) {
	t.Parallel()
	expr := `sum by (instance) (jvm_threads_current{a="1"})`
	require.Equal(t, expr, SampleGauge(300, "avg", expr))
	require.Equal(t, expr, SampleGauge(60, "max", expr))
	require.Equal(t, `sum by (instance) (avg_over_time(jvm_threads_current{a="1"}[1h]))`, SampleGauge(3600, "avg", expr))
	got := SampleGauge(172800, "max", `max by (instance) (process_resident_memory_bytes{a="1"}) - on (instance) max by (instance) (jvm_memory_bytes_used{a="1",area="heap"})`)
	require.Equal(t, `max by (instance) (max_over_time(process_resident_memory_bytes{a="1"}[2d])) - on (instance) max by (instance) (max_over_time(jvm_memory_bytes_used{a="1",area="heap"}[2d]))`, got)
}
