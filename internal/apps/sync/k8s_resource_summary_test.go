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

package sync

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestDownsampleK8sResourceSamples(t *testing.T) {
	samples := make([]map[string]any, 0, maxK8sResourceSummaryPoints)
	for i := 0; i < 250; i++ {
		samples = append(samples, map[string]any{
			"ts":        fmt.Sprintf("2026-12-08T08:%02d:%02dZ", i/60, i%60),
			"cpu_cores": float64(i),
		})
		if len(samples) > maxK8sResourceSummaryPoints {
			samples = downsampleK8sResourceSamples(samples, maxK8sResourceSummaryPoints/2)
		}
	}
	if len(samples) > maxK8sResourceSummaryPoints {
		t.Fatalf("len(samples) = %d, want <= %d", len(samples), maxK8sResourceSummaryPoints)
	}
	if samples[0]["cpu_cores"] != float64(0) {
		t.Fatalf("first sample lost: got %v", samples[0]["cpu_cores"])
	}
	if samples[len(samples)-1]["cpu_cores"] != float64(249) {
		t.Fatalf("last sample lost: got %v", samples[len(samples)-1]["cpu_cores"])
	}
	hasMiddle := false
	for _, s := range samples {
		if v, _ := s["cpu_cores"].(float64); v >= 80 && v <= 160 {
			hasMiddle = true
			break
		}
	}
	if !hasMiddle {
		t.Fatalf("middle history missing after repeated downsampling")
	}
}

func TestRecordK8sAppResourcePeakSQLiteLookupAndSamples(t *testing.T) {
	prevObs := config.Config.Observability.Enabled
	config.Config.Observability.Enabled = true
	t.Cleanup(func() {
		config.Config.Observability.Enabled = prevObs
	})
	database, err := gorm.Open(
		sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())),
		&gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)},
	)
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&JobInstance{}, &JobTable{}); err != nil {
		t.Fatalf("automigrate failed: %v", err)
	}
	repo := NewRepository(database)
	svc := NewService(repo)
	ctx := context.Background()

	job := &JobInstance{
		TaskID:        1,
		PlatformJobID: "platform-job-k8s-app-1",
		ClusterID:     2,
		Status:        JobStatusRunning,
		SubmitSpec: JSONMap{
			submitSpecAppBackendKey:   "kubernetes_application",
			submitSpecAppIDKey:        "app-verify-sqlite-blob-001",
			submitSpecAppNamespaceKey: "st-apps",
			"cluster_id":              2,
		},
	}
	if err := repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job failed: %v", err)
	}

	t1 := time.Date(2026, 12, 8, 8, 30, 0, 0, time.UTC)
	t2 := t1.Add(30 * time.Second)
	svc.RecordK8sAppResourcePeak(ctx, 2, "st-apps", "app-verify-sqlite-blob-001", 2, 0.35, 300<<20, 42.5, false, nil, t1)
	svc.RecordK8sAppResourcePeak(ctx, 2, "st-apps", "app-verify-sqlite-blob-001", 2, 0.62, 512<<20, 68.0, false, []K8sAppPodUsage{
		{Key: "master", Role: "master", CPUCores: 0.2004, MemoryBytes: 200 << 20},
		{Key: "worker-1", Role: "worker", CPUCores: 0.4196, MemoryBytes: 312 << 20},
		{Key: " "},
	}, t2)

	reloaded, err := repo.GetJobInstanceByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("reload job failed: %v", err)
	}
	summary, ok := reloaded.ResultPreview[k8sResourceSummaryKey].(map[string]any)
	if !ok {
		t.Fatalf("expected k8s_resource_summary in result_preview, got %#v", reloaded.ResultPreview)
	}
	if got := k8sSummaryFloat64(summary, "peak_cpu_cores"); got != 0.62 {
		t.Fatalf("peak_cpu_cores = %v, want 0.62", got)
	}
	samples := extractK8sResourceSamples(summary["samples"])
	if len(samples) != 2 {
		t.Fatalf("len(samples) = %d, want 2 (%#v)", len(samples), summary["samples"])
	}
	if _, ok := samples[0]["pods"]; ok {
		t.Fatalf("first sample should not carry pods: %#v", samples[0])
	}
	pods, ok := samples[1]["pods"].([]any)
	if !ok || len(pods) != 2 {
		t.Fatalf("second sample pods = %#v, want 2 entries", samples[1]["pods"])
	}
	worker, _ := pods[1].(map[string]any)
	if worker["key"] != "worker-1" || worker["role"] != "worker" || k8sSummaryFloat64(worker, "cpu_cores") != 0.42 {
		t.Fatalf("worker pod point = %#v", worker)
	}
}
