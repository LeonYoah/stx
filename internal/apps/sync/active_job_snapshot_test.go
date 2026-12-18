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
	"path/filepath"
	stdsync "sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupActiveJobSnapshotTestService(t *testing.T) *Service {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&JobInstance{}, &JobTable{}); err != nil {
		t.Fatalf("migrate job instances: %v", err)
	}
	job := &JobInstance{
		TaskID:        1,
		RunType:       RunTypeRun,
		PlatformJobID: "platform-1",
		EngineJobID:   "engine-1",
		Status:        JobStatusRunning,
		SubmitSpec: JSONMap{
			"nested": map[string]interface{}{"value": "original"},
		},
		ResultPreview: JSONMap{
			"nested": map[string]interface{}{"value": "original"},
		},
	}
	if err := database.Create(job).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}
	return &Service{repo: NewRepository(database)}
}

func TestActiveJobSnapshotReturnsIndependentCopies(t *testing.T) {
	service := setupActiveJobSnapshotTestService(t)
	ctx := withActiveJobSnapshot(context.Background())
	first, err := service.listActiveJobInstances(ctx, 500)
	if err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("expected one job, got %d", len(first))
	}
	first[0].Status = JobStatusFailed
	first[0].SubmitSpec["nested"].(map[string]interface{})["value"] = "mutated"
	first[0].ResultPreview["nested"].(map[string]interface{})["value"] = "mutated"

	second, err := service.listActiveJobInstances(ctx, 500)
	if err != nil {
		t.Fatalf("second snapshot: %v", err)
	}
	if len(second) != 1 {
		t.Fatalf("expected one job, got %d", len(second))
	}
	if second[0].Status != JobStatusRunning {
		t.Fatalf("cached status was mutated: %s", second[0].Status)
	}
	if got := second[0].SubmitSpec["nested"].(map[string]interface{})["value"]; got != "original" {
		t.Fatalf("cached submit spec was mutated: %v", got)
	}
	if got := second[0].ResultPreview["nested"].(map[string]interface{})["value"]; got != "original" {
		t.Fatalf("cached result preview was mutated: %v", got)
	}
}

func TestActiveJobSnapshotConcurrentMutation(t *testing.T) {
	service := setupActiveJobSnapshotTestService(t)
	ctx := withActiveJobSnapshot(context.Background())
	var wg stdsync.WaitGroup
	for worker := 0; worker < 16; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iteration := 0; iteration < 20; iteration++ {
				jobs, err := service.listActiveJobInstances(ctx, 500)
				if err != nil || len(jobs) != 1 {
					t.Errorf("snapshot err=%v len=%d", err, len(jobs))
					return
				}
				jobs[0].Status = JobStatusFailed
				jobs[0].SubmitSpec["nested"].(map[string]interface{})["value"] = iteration
				jobs[0].ResultPreview["nested"].(map[string]interface{})["value"] = iteration
				_ = jobs[0].Status
			}
		}()
	}
	wg.Wait()
}
