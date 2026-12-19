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
	"sync/atomic"
	"testing"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func attachSyncSQLCounter(t *testing.T, database *gorm.DB) *atomic.Int64 {
	t.Helper()
	var count atomic.Int64
	inc := func(_ *gorm.DB) { count.Add(1) }
	for _, register := range []func(string, func(*gorm.DB)) error{
		database.Callback().Query().After("gorm:query").Register,
		database.Callback().Create().After("gorm:create").Register,
		database.Callback().Update().After("gorm:update").Register,
		database.Callback().Delete().After("gorm:delete").Register,
		database.Callback().Raw().After("gorm:raw").Register,
		database.Callback().Row().After("gorm:row").Register,
	} {
		if err := register("sql_perf_count", inc); err != nil {
			t.Fatalf("register callback failed: %v", err)
		}
	}
	return &count
}

func TestSQLQueryCount_GetTaskTreeAndListJobs(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&Task{}, &TaskVersion{}, &JobInstance{}, &JobTable{}, &GlobalVariable{}, &TaskSchedulerBinding{}); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}

	ctx := context.Background()
	folder := &Task{Name: "root", NodeType: TaskNodeTypeFolder, ContentFormat: ContentFormatHOCON, CreatedBy: 1}
	if err := database.Create(folder).Error; err != nil {
		t.Fatalf("create folder failed: %v", err)
	}

	for i := 0; i < 20; i++ {
		task := &Task{
			ParentID:      &folder.ID,
			Name:          fmt.Sprintf("task-%02d", i),
			NodeType:      TaskNodeTypeFile,
			ContentFormat: ContentFormatHOCON,
			Content:       "env { job.mode = BATCH }",
			Mode:          TaskModeBatch,
			Status:        TaskStatusPublished,
			CreatedBy:     1,
		}
		if err := database.Create(task).Error; err != nil {
			t.Fatalf("create task failed: %v", err)
		}
		for j := 0; j < 3; j++ {
			job := &JobInstance{
				TaskID:        task.ID,
				TaskVersion:   1,
				RunType:       RunTypeRun,
				Status:        JobStatusSuccess,
				PlatformJobID: fmt.Sprintf("p-%d-%d", i, j),
				SubmitSpec:    JSONMap{"trigger": "schedule"},
				CreatedBy:     1,
			}
			if err := database.Create(job).Error; err != nil {
				t.Fatalf("create job failed: %v", err)
			}
		}
	}

	service := NewService(NewRepository(database))
	counter := attachSyncSQLCounter(t, database)
	actor := executionapp.Actor{UserID: 1, IsAdmin: false}

	counter.Store(0)
	tree, err := service.GetTaskTreeForActor(ctx, actor)
	if err != nil {
		t.Fatalf("GetTaskTreeForActor failed: %v", err)
	}
	if len(tree) == 0 {
		t.Fatal("expected non-empty task tree")
	}
	if q := counter.Load(); q > 6 {
		t.Fatalf("GetTaskTreeForActor executed %d SQL queries for 20 tasks/60 jobs, want <= 6", q)
	}

	counter.Store(0)
	jobsData, err := service.ListJobsWithOptions(ctx, actor, &JobFilter{Page: 1, Size: 20}, JobListOptions{})
	if err != nil {
		t.Fatalf("ListJobsWithOptions failed: %v", err)
	}
	if len(jobsData.Items) != 20 {
		t.Fatalf("expected 20 jobs, got %d", len(jobsData.Items))
	}
	if q := counter.Load(); q > 5 {
		t.Fatalf("ListJobsWithOptions executed %d SQL queries for 20 jobs across 20 tasks, want <= 5", q)
	}
}
