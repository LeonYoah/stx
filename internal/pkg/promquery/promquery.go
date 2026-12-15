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
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/util/annotations"
)

const (
	SourcePrometheus = "prometheus"
	SourceNone       = "none"

	ReasonObservabilityDisabled = "observability_disabled"
	ReasonPrometheusUnavailable = "prometheus_unavailable"
)

var errNotReady = errors.New("embedded tsdb is not ready")

type Series struct {
	Metric map[string]string
	Points [][2]float64
}

type Sample struct {
	Metric map[string]string
	TsMs   int64
	Value  float64
}

func UnavailableReason() string {
	if config.Config == nil || !config.Config.Observability.Enabled {
		return ReasonObservabilityDisabled
	}
	if !embedts.Ready() {
		return ReasonPrometheusUnavailable
	}
	return ""
}

func OldestSampleMs() int64 {
	if oldest, ok := embedts.OldestSampleTime(); ok {
		return oldest.UnixMilli()
	}
	return 0
}

const longRangeSpan = 31 * 24 * time.Hour

const LongWindowSpan = longRangeSpan

var longQuerySlots = make(chan struct{}, 2)

func acquireLongSlot(ctx context.Context) (func(), error) {
	select {
	case longQuerySlots <- struct{}{}:
		return func() { <-longQuerySlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func Range(ctx context.Context, promQL string, start, end time.Time, stepSeconds int) ([]Series, error) {
	engine, queryable := embedts.QueryEngine()
	long := end.Sub(start) > longRangeSpan
	if long {
		engine, queryable = embedts.QueryEngineLong()
		release, err := acquireLongSlot(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	if engine == nil || queryable == nil {
		return nil, errNotReady
	}
	qry, err := engine.NewRangeQuery(ctx, queryable, nil, promQL, start.UTC(), end.UTC(), time.Duration(stepSeconds)*time.Second)
	if err != nil {
		return nil, err
	}
	defer qry.Close()
	res := qry.Exec(ctx)
	if res.Err != nil {
		return nil, res.Err
	}
	logWarnings(ctx, promQL, res.Warnings)
	matrix, ok := res.Value.(promql.Matrix)
	if !ok {
		return nil, fmt.Errorf("embedded range query returned %s instead of matrix", valueTypeName(res.Value))
	}
	out := make([]Series, 0, len(matrix))
	for _, item := range matrix {
		series := Series{Metric: item.Metric.Map(), Points: make([][2]float64, 0, len(item.Floats))}
		for _, point := range item.Floats {
			if !isFiniteFloat(point.F) {
				continue
			}
			series.Points = append(series.Points, [2]float64{float64(point.T), point.F})
		}
		if len(series.Points) == 0 {
			continue
		}
		out = append(out, series)
	}
	return out, nil
}

func Instant(ctx context.Context, promQL string, at time.Time) ([]Sample, error) {
	return instant(ctx, promQL, at, false)
}

func InstantLong(ctx context.Context, promQL string, at time.Time) ([]Sample, error) {
	return instant(ctx, promQL, at, true)
}

func instant(ctx context.Context, promQL string, at time.Time, long bool) ([]Sample, error) {
	engine, queryable := embedts.QueryEngine()
	if long {
		engine, queryable = embedts.QueryEngineLong()
		release, err := acquireLongSlot(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	if engine == nil || queryable == nil {
		return nil, errNotReady
	}
	if at.IsZero() {
		at = time.Now()
	}
	qry, err := engine.NewInstantQuery(ctx, queryable, nil, promQL, at.UTC())
	if err != nil {
		return nil, err
	}
	defer qry.Close()
	res := qry.Exec(ctx)
	if res.Err != nil {
		return nil, res.Err
	}
	logWarnings(ctx, promQL, res.Warnings)
	vector, ok := res.Value.(promql.Vector)
	if !ok {
		return nil, fmt.Errorf("embedded instant query returned %s instead of vector", valueTypeName(res.Value))
	}
	out := make([]Sample, 0, len(vector))
	for _, sample := range vector {
		if !isFiniteFloat(sample.F) {
			continue
		}
		out = append(out, Sample{Metric: sample.Metric.Map(), TsMs: sample.T, Value: sample.F})
	}
	return out, nil
}

func logWarnings(ctx context.Context, promQL string, warnings annotations.Annotations) {
	if len(warnings) == 0 {
		return
	}
	logger.WarnF(ctx, "query warnings expr=%q warnings=%v", promQL, warnings.AsErrors())
}

func valueTypeName(v parser.Value) string {
	if v == nil {
		return "none"
	}
	return string(v.Type())
}

func CoerceSample(raw interface{}) (float64, bool) {
	switch typed := raw.(type) {
	case float64:
		if !isFiniteFloat(typed) {
			return 0, false
		}
		return typed, true
	case json.Number:
		v, err := typed.Float64()
		if err != nil || !isFiniteFloat(v) {
			return 0, false
		}
		return v, true
	case string:
		v, err := strconv.ParseFloat(typed, 64)
		if err != nil || !isFiniteFloat(v) {
			return 0, false
		}
		return v, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	default:
		return 0, false
	}
}

func QuoteLabelRegex(ids []uint) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatUint(uint64(id), 10))
	}
	return strconv.Quote(strings.Join(parts, "|"))
}
