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
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

const (
	inspectionCheckAssistedOldGenPressure = "assisted_old_gen_pressure"
	inspectionCheckAssistedFDSaturation   = "assisted_fd_saturation"

	assistedAnalysisLookback          = 60 * time.Minute
	assistedAnalysisStepSeconds       = 120
	assistedMinSamples                = 12
	assistedMinSpan                   = 25 * time.Minute
	assistedMaxAdjacentGap            = 10 * time.Minute
	assistedTailWindow                = 15 * time.Minute
	assistedTailMinSamples            = 3
	assistedRestartDropThresholdRatio = 0.35
	assistedUtilizationWarnThreshold  = 0.85
	assistedOldGenSeverePlateauRatio  = 0.90
	assistedGCTimePressurePercent     = 10.0
	assistedMonotonicSlackRatio       = 0.02
)

type assistedMetricTrendMatch struct {
	Instance     string
	SampleCount  int
	SpanMinutes  int
	FirstValue   float64
	LastValue    float64
	TailMinValue float64
	GCPeak       float64
	HasGCPress   bool
}

func EvaluateAssistedMetricTrends(ctx context.Context, clusterID uint, statusInfo *cluster.ClusterStatusInfo, now time.Time) []*ClusterInspectionFinding {
	if clusterID == 0 || promquery.UnavailableReason() != "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var oldGenSpec, gcRatioSpec, fdSpec *diagnosticPrometheusSignalSpec
	for _, spec := range buildDiagnosticPrometheusSignalSpecs(clusterID) {
		copySpec := spec
		switch spec.Key {
		case "old_gen_usage_high":
			oldGenSpec = &copySpec
		case "gc_time_ratio_high":
			gcRatioSpec = &copySpec
		case "fd_usage_high":
			fdSpec = &copySpec
		}
	}
	if oldGenSpec == nil && fdSpec == nil {
		return nil
	}

	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	windowStart := now.Add(-assistedAnalysisLookback)

	oldGenMap := queryAssistedSeriesPoints(queryCtx, oldGenSpec, windowStart, now)
	gcRatioMap := queryAssistedSeriesPoints(queryCtx, gcRatioSpec, windowStart, now)
	fdMap := queryAssistedSeriesPoints(queryCtx, fdSpec, windowStart, now)

	findings := make([]*ClusterInspectionFinding, 0)

	oldGenInstances := sortedAssistedInstances(oldGenMap)
	for _, instance := range oldGenInstances {
		match, ok := evaluateOldGenTrendSeries(instance, oldGenMap[instance], gcRatioMap[instance], now)
		if !ok {
			continue
		}
		nodeID, hostID := resolveAssistedTargetNode(statusInfo, instance)
		gcSuffixZH := ""
		gcSuffixEN := ""
		if match.HasGCPress {
			gcSuffixZH = fmt.Sprintf("，近期 GC 耗时占比峰值 %.1f%%", match.GCPeak)
			gcSuffixEN = fmt.Sprintf(", recent GC time ratio peak %.1f%%", match.GCPeak)
		}
		findings = append(findings, &ClusterInspectionFinding{
			ClusterID: clusterID,
			Severity:  InspectionFindingSeverityWarning,
			Category:  "assisted_resource_trend",
			CheckCode: inspectionCheckAssistedOldGenPressure,
			CheckName: bilingualText("辅助分析：JVM 老年代持续承压", "Assisted Analysis: Sustained JVM Old Gen Pressure"),
			Summary: bilingualText(
				fmt.Sprintf("实例 %s 近 %d 分钟老年代持续高位（近 15 分钟最低 %.1f%%，最新 %.1f%%%s）",
					match.Instance, match.SpanMinutes, match.TailMinValue*100, match.LastValue*100, gcSuffixZH),
				fmt.Sprintf("Instance %s sustained high Old Gen utilization over %dm (15m floor %.1f%%, latest %.1f%%%s)",
					match.Instance, match.SpanMinutes, match.TailMinValue*100, match.LastValue*100, gcSuffixEN),
			),
			Recommendation: bilingualText(
				"建议仅针对异常节点执行 GC 采样（gc_stat）或线程 CPU（thread_cpu）进一步确认回收效率与内存占用来源。",
				"Run gc_stat or thread_cpu targeted only at the affected node to inspect collection efficiency and allocation sources.",
			),
			EvidenceSummary: fmt.Sprintf("instance=%s, samples=%d, span=%dm, first=%.1f%%, tail_min_15m=%.1f%%, latest=%.1f%%",
				match.Instance, match.SampleCount, match.SpanMinutes, match.FirstValue*100, match.TailMinValue*100, match.LastValue*100),
			RelatedNodeID: nodeID,
			RelatedHostID: hostID,
		})
	}

	fdInstances := sortedAssistedInstances(fdMap)
	for _, instance := range fdInstances {
		match, ok := evaluateFDSaturationSeries(instance, fdMap[instance], now)
		if !ok {
			continue
		}
		nodeID, hostID := resolveAssistedTargetNode(statusInfo, instance)
		findings = append(findings, &ClusterInspectionFinding{
			ClusterID: clusterID,
			Severity:  InspectionFindingSeverityWarning,
			Category:  "assisted_resource_trend",
			CheckCode: inspectionCheckAssistedFDSaturation,
			CheckName: bilingualText("辅助分析：文件句柄使用率持续高位", "Assisted Analysis: Sustained File Descriptor Saturation"),
			Summary: bilingualText(
				fmt.Sprintf("实例 %s 近 %d 分钟文件句柄使用率持续高于 85%%（近 15 分钟最低 %.1f%%，最新 %.1f%%）",
					match.Instance, match.SpanMinutes, match.TailMinValue*100, match.LastValue*100),
				fmt.Sprintf("Instance %s sustained file descriptor utilization >= 85%% over %dm (15m floor %.1f%%, latest %.1f%%)",
					match.Instance, match.SpanMinutes, match.TailMinValue*100, match.LastValue*100),
			),
			Recommendation: bilingualText(
				"建议针对该节点检查连接池/文件句柄泄漏（lsof/ulimit -n）及运行参数（vm_info）。",
				"Inspect open connections/files (lsof/ulimit -n) and runtime parameters (vm_info) on the affected node.",
			),
			EvidenceSummary: fmt.Sprintf("instance=%s, samples=%d, span=%dm, first=%.1f%%, tail_min_15m=%.1f%%, latest=%.1f%%",
				match.Instance, match.SampleCount, match.SpanMinutes, match.FirstValue*100, match.TailMinValue*100, match.LastValue*100),
			RelatedNodeID: nodeID,
			RelatedHostID: hostID,
		})
	}

	return findings
}

func queryAssistedSeriesPoints(ctx context.Context, spec *diagnosticPrometheusSignalSpec, start, end time.Time) map[string][]diagnosticPrometheusPoint {
	result := make(map[string][]diagnosticPrometheusPoint)
	if spec == nil {
		return result
	}
	seriesList, err := promquery.Range(ctx, spec.PromQL, start, end, assistedAnalysisStepSeconds)
	if err != nil {
		return result
	}
	for _, series := range seriesList {
		instance := firstNonEmptyString(strings.TrimSpace(series.Metric["instance"]), strings.TrimSpace(series.Metric["cluster"]))
		if instance == "" {
			continue
		}
		for _, sample := range series.Points {
			result[instance] = append(result[instance], diagnosticPrometheusPoint{
				Timestamp: time.UnixMilli(int64(sample[0])).UTC(),
				Value:     sample[1],
			})
		}
	}
	return result
}

func sortedAssistedInstances(items map[string][]diagnosticPrometheusPoint) []string {
	keys := make([]string, 0, len(items))
	for k := range items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func evaluateOldGenTrendSeries(instance string, oldGenPoints, gcRatioPoints []diagnosticPrometheusPoint, now time.Time) (*assistedMetricTrendMatch, bool) {
	match, ok := evaluateSustainedHighRatioSeries(instance, oldGenPoints, now)
	if !ok {
		return nil, false
	}
	lastTS := filterValidAssistedPoints(oldGenPoints, now)[len(filterValidAssistedPoints(oldGenPoints, now))-1].Timestamp
	tailStart := lastTS.Add(-assistedTailWindow)
	gcPeak := 0.0
	hasGCPress := false
	for _, pt := range filterValidAssistedPoints(gcRatioPoints, now) {
		if pt.Timestamp.Before(tailStart) || pt.Timestamp.After(lastTS) {
			continue
		}
		if pt.Value > gcPeak {
			gcPeak = pt.Value
		}
		if pt.Value >= assistedGCTimePressurePercent {
			hasGCPress = true
		}
	}
	if !hasGCPress && match.TailMinValue < assistedOldGenSeverePlateauRatio {
		return nil, false
	}
	match.GCPeak = gcPeak
	match.HasGCPress = hasGCPress
	return match, true
}

func evaluateFDSaturationSeries(instance string, fdPoints []diagnosticPrometheusPoint, now time.Time) (*assistedMetricTrendMatch, bool) {
	return evaluateSustainedHighRatioSeries(instance, fdPoints, now)
}

func evaluateSustainedHighRatioSeries(instance string, rawPoints []diagnosticPrometheusPoint, now time.Time) (*assistedMetricTrendMatch, bool) {
	points := filterValidAssistedPoints(rawPoints, now)
	if len(points) < assistedMinSamples {
		return nil, false
	}
	first := points[0]
	last := points[len(points)-1]
	span := last.Timestamp.Sub(first.Timestamp)
	if span < assistedMinSpan {
		return nil, false
	}
	if now.Sub(last.Timestamp) > assistedMaxAdjacentGap {
		return nil, false
	}
	for i := 1; i < len(points); i++ {
		if points[i].Timestamp.Sub(points[i-1].Timestamp) > assistedMaxAdjacentGap {
			return nil, false
		}
		if points[i-1].Value-points[i].Value > assistedRestartDropThresholdRatio {
			return nil, false
		}
	}

	tailStart := last.Timestamp.Add(-assistedTailWindow)
	tailCount := 0
	tailMin := math.MaxFloat64
	for _, pt := range points {
		if pt.Timestamp.Before(tailStart) {
			continue
		}
		tailCount++
		if pt.Value < tailMin {
			tailMin = pt.Value
		}
	}
	if tailCount < assistedTailMinSamples || tailMin < assistedUtilizationWarnThreshold {
		return nil, false
	}
	if last.Value < assistedUtilizationWarnThreshold {
		return nil, false
	}
	if last.Value < first.Value-assistedMonotonicSlackRatio {
		return nil, false
	}

	return &assistedMetricTrendMatch{
		Instance:     instance,
		SampleCount:  len(points),
		SpanMinutes:  int(span.Minutes()),
		FirstValue:   first.Value,
		LastValue:    last.Value,
		TailMinValue: tailMin,
	}, true
}

func filterValidAssistedPoints(raw []diagnosticPrometheusPoint, now time.Time) []diagnosticPrometheusPoint {
	windowStart := now.Add(-assistedAnalysisLookback)
	valid := make([]diagnosticPrometheusPoint, 0, len(raw))
	for _, pt := range raw {
		if math.IsNaN(pt.Value) || math.IsInf(pt.Value, 0) || pt.Value < 0 {
			continue
		}
		if pt.Timestamp.IsZero() || pt.Timestamp.Before(windowStart) || pt.Timestamp.After(now.Add(time.Minute)) {
			continue
		}
		valid = append(valid, pt)
	}
	sort.Slice(valid, func(i, j int) bool {
		return valid[i].Timestamp.Before(valid[j].Timestamp)
	})
	return valid
}

func resolveAssistedTargetNode(statusInfo *cluster.ClusterStatusInfo, instance string) (uint, uint) {
	if statusInfo == nil || len(statusInfo.Nodes) == 0 {
		return 0, 0
	}
	hostPart := strings.TrimSpace(instance)
	if idx := strings.LastIndexByte(hostPart, ':'); idx > 0 {
		hostPart = hostPart[:idx]
	}
	if hostPart == "" {
		return 0, 0
	}
	var matchedNodeID, matchedHostID uint
	matches := 0
	for _, node := range statusInfo.Nodes {
		if node == nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(node.HostIP), hostPart) ||
			strings.EqualFold(strings.TrimSpace(node.HostName), hostPart) {
			matchedNodeID = node.NodeID
			matchedHostID = node.HostID
			matches++
		}
	}
	if matches != 1 {
		return 0, 0
	}
	return matchedNodeID, matchedHostID
}
