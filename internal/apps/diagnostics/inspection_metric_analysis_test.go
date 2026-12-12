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

package diagnostics

import (
	"math"
	"testing"
	"time"
)

func buildUniformPoints(end time.Time, step time.Duration, values ...float64) []diagnosticPrometheusPoint {
	start := end.Add(-time.Duration(len(values)-1) * step)
	points := make([]diagnosticPrometheusPoint, 0, len(values))
	for i, v := range values {
		points = append(points, diagnosticPrometheusPoint{
			Timestamp: start.Add(time.Duration(i) * step),
			Value:     v,
		})
	}
	return points
}

func TestEvaluateOldGenTrendSeriesZeroFalsePositives(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	sparse := buildUniformPoints(now, 3*time.Minute, 0.90, 0.91, 0.92, 0.93, 0.94, 0.95)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", sparse, nil, now); ok {
		t.Fatal("sparse series (<12 points) must not trigger")
	}

	shortSpan := buildUniformPoints(now, time.Minute, 0.90, 0.91, 0.91, 0.92, 0.92, 0.93, 0.93, 0.94, 0.94, 0.95, 0.95, 0.96)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", shortSpan, nil, now); ok {
		t.Fatal("short span (<25m) must not trigger")
	}

	gapped := buildUniformPoints(now, 3*time.Minute, 0.86, 0.87, 0.88, 0.89, 0.90, 0.91, 0.92, 0.92, 0.93, 0.93, 0.94, 0.95)
	gapped[0].Timestamp = gapped[0].Timestamp.Add(-15 * time.Minute)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", gapped, nil, now); ok {
		t.Fatal("series with gap > 10m must not trigger")
	}

	briefSpikeRecovered := buildUniformPoints(now, 3*time.Minute, 0.40, 0.50, 0.70, 0.95, 0.96, 0.95, 0.92, 0.88, 0.65, 0.45, 0.42, 0.40)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", briefSpikeRecovered, nil, now); ok {
		t.Fatal("brief spike that recovered must not trigger")
	}

	restartDrop := buildUniformPoints(now, 3*time.Minute, 0.92, 0.93, 0.94, 0.95, 0.20, 0.86, 0.88, 0.90, 0.91, 0.92, 0.93, 0.94)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", restartDrop, nil, now); ok {
		t.Fatal("series containing >35pp restart drop must not trigger")
	}

	withNaNs := buildUniformPoints(now, 3*time.Minute, math.NaN(), 0.91, 0.92, 0.93, 0.93, 0.94, 0.94, 0.95, 0.95, 0.96, 0.96, 0.97)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", withNaNs, nil, now); ok {
		t.Fatal("filtered valid count dropping below 12 due to NaN must not trigger")
	}

	healthy := buildUniformPoints(now, 3*time.Minute, 0.65, 0.68, 0.70, 0.71, 0.69, 0.70, 0.72, 0.71, 0.70, 0.69, 0.71, 0.70)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", healthy, nil, now); ok {
		t.Fatal("healthy 70% steady series must not trigger")
	}

	moderateWithoutGCPressure := buildUniformPoints(now, 3*time.Minute, 0.80, 0.81, 0.82, 0.83, 0.84, 0.85, 0.86, 0.87, 0.87, 0.88, 0.88, 0.88)
	lowGC := buildUniformPoints(now, 3*time.Minute, 1.0, 2.0, 2.0, 2.0, 3.0, 3.0, 3.0, 3.0, 3.0, 3.0, 4.0, 4.0)
	if _, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", moderateWithoutGCPressure, lowGC, now); ok {
		t.Fatal("85%-89% plateau without >=10% GC overhead must not trigger")
	}

	highGC := buildUniformPoints(now, 3*time.Minute, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0, 8.0, 9.0, 11.0, 12.5, 13.0, 14.0)
	match, ok := evaluateOldGenTrendSeries("10.0.0.1:8080", moderateWithoutGCPressure, highGC, now)
	if !ok || !match.HasGCPress {
		t.Fatalf("expected >=85%% Old Gen with >=10%% GC overhead to trigger, ok=%v match=%+v", ok, match)
	}

	severePlateau := buildUniformPoints(now, 3*time.Minute, 0.82, 0.84, 0.86, 0.88, 0.89, 0.90, 0.91, 0.91, 0.92, 0.92, 0.93, 0.94)
	match, ok = evaluateOldGenTrendSeries("10.0.0.1:8080", severePlateau, nil, now)
	if !ok || match.TailMinValue < 0.90 {
		t.Fatalf("expected >=90%% sustained 15m plateau to trigger, ok=%v match=%+v", ok, match)
	}
}

func TestEvaluateFDSaturationSeriesZeroFalsePositives(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	healthy := buildUniformPoints(now, 3*time.Minute, 0.40, 0.50, 0.60, 0.70, 0.75, 0.78, 0.80, 0.81, 0.80, 0.79, 0.78, 0.77)
	if _, ok := evaluateFDSaturationSeries("10.0.0.2:8080", healthy, now); ok {
		t.Fatal("FD usage below 85% must not trigger")
	}

	sustained := buildUniformPoints(now, 3*time.Minute, 0.75, 0.78, 0.80, 0.82, 0.84, 0.85, 0.86, 0.87, 0.88, 0.89, 0.90, 0.91)
	match, ok := evaluateFDSaturationSeries("10.0.0.2:8080", sustained, now)
	if !ok || match.TailMinValue < 0.85 {
		t.Fatalf("expected sustained FD >=85%% to trigger, ok=%v match=%+v", ok, match)
	}
}
