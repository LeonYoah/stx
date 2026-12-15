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
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

func TestJobListMetricSort(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	add := func(status JobStatus, metrics JSONMap) uint {
		t.Helper()
		job := &JobInstance{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: status, ResultPreview: JSONMap{"metrics": metrics}}
		if err := s.repo.db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
		return job.ID
	}
	a := add(JobStatusRunning, JSONMap{"SourceReceivedCount": "100", "SinkWriteCount": 0, "SinkCommittedCount": 300, "SourceReceivedQPS": "90", "SinkWriteQPS": 1})
	b := add(JobStatusRunning, JSONMap{"TableSourceReceivedCount": JSONMap{"x": 5, "y": 8}, "TableSinkCommittedCount": JSONMap{"x": 10, "y": 7}, "TableSourceReceivedQPS": JSONMap{"x": 4}, "SinkCommittedQPS": 80})
	c := add(JobStatusSuccess, JSONMap{"SourceReceivedCount": 40, "SinkCommittedCount": 17})
	d := add(JobStatusRunning, nil)
	running, _ := ResolveJobStatusGroups(JobStatusGroupRunning)
	for _, tc := range []struct {
		key, order string
		statuses   []JobStatus
		want       []uint
	}{
		{"read_total", "desc", nil, []uint{a, c, b, d}},
		{"write_total", "asc", nil, []uint{a, c, b, d}},
		{"write_total", "desc", nil, []uint{c, b, a, d}},
		{"read_total", "asc", running, []uint{b, a, d}},
		{"read_rate", "desc", running, []uint{a, b, d}},
		{"write_rate", "desc", running, []uint{b, a, d}},
		{"rate", "asc", running, []uint{a, b, d}},
	} {
		for i, want := range tc.want {
			data, err := s.ListJobsWithOptions(ctx, actor, &JobFilter{Statuses: tc.statuses, Sort: tc.key, Order: tc.order, Page: i + 1, Size: 1}, JobListOptions{WithLive: true})
			if err != nil || data.Total != int64(len(tc.want)) || len(data.Items) != 1 || data.Items[0].ID != want {
				t.Fatalf("%s %s page %d: want id %d, got %+v, err %v", tc.key, tc.order, i+1, want, data, err)
			}
		}
	}
}

func TestJobNameSearchAndAverageRateSort(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	start := time.Date(2026, 11, 14, 8, 0, 0, 0, time.UTC)
	end := start.Add(10 * time.Second)
	jobs := []*JobInstance{
		{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusSuccess, StartedAt: &start, FinishedAt: &end, SubmitSpec: JSONMap{"job_name": "Bank_7022"}, ResultPreview: JSONMap{"metrics": JSONMap{"SourceReceivedCount": 100, "SinkWriteCount": 15, "SinkWriteQPS": 999}}},
		{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusRunning, SubmitSpec: JSONMap{"job_name": "bankX7022"}, ResultPreview: JSONMap{"metrics": JSONMap{"SourceReceivedQPS": 5, "SinkWriteQPS": 8}}},
		{TaskID: 0, Source: JobSourceExternal, RunType: RunTypeExternal, Status: JobStatusFailed, SubmitSpec: JSONMap{"job_name": "My%Import"}},
	}
	if err := s.repo.db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key, query string
		want       []uint
	}{
		{"read_rate", "", []uint{jobs[0].ID, jobs[1].ID, jobs[2].ID}},
		{"write_rate", "", []uint{jobs[1].ID, jobs[0].ID, jobs[2].ID}},
		{"write_rate", "bank_70", []uint{jobs[0].ID}},
		{"read_total", "%im", []uint{jobs[2].ID}},
		{"started_at", "not-found", nil},
	} {
		data, err := s.ListJobsWithOptions(ctx, actor, &JobFilter{Sort: tc.key, Keyword: tc.query, Size: 50}, JobListOptions{WithLive: true, WithCounts: true})
		if err != nil {
			t.Fatal(err)
		}
		var ids []uint
		for _, job := range data.Items {
			ids = append(ids, job.ID)
		}
		var count int64
		for _, n := range data.StatusCounts {
			count += n
		}
		if count != int64(len(tc.want)) || data.Total != count || !equalUints(ids, tc.want) {
			t.Fatalf("%s %q: got ids %v, count %d, want %v", tc.key, tc.query, ids, count, tc.want)
		}
	}
	for _, source := range []JobSource{"", JobSourceExternal, JobSourceSTX} {
		data, err := s.ListJobsWithOptions(ctx, executionapp.Actor{UserID: 9}, &JobFilter{Source: source, Keyword: "IMPORT"}, JobListOptions{WithCounts: true})
		if err != nil {
			t.Fatal(err)
		}
		if source == JobSourceSTX {
			if data.Total != 0 {
				t.Fatalf("STX search included external job: %+v", data)
			}
		} else if data.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != jobs[2].ID || data.StatusCounts[JobStatusGroupFailed] != 1 {
			t.Fatalf("external job missing for source %q: %+v", source, data)
		}
	}
}

func TestJobMetricSortIncludesJobsBeyondFirstTwoThousand(t *testing.T) {
	service := newTestSyncService(t)
	jobs := make([]JobInstance, jobListInMemorySortLimit+1)
	for i := range jobs {
		jobs[i] = JobInstance{TaskID: 1, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1}
	}
	jobs[0].ResultPreview = JSONMap{"metrics": JSONMap{"SourceReceivedQPS": 90, "SinkWriteCount": 100}}
	if err := service.repo.db.CreateInBatches(&jobs, 25).Error; err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"read_rate", "write_total"} {
		data, err := service.ListJobsWithOptions(context.Background(), executionapp.Actor{IsAdmin: true}, &JobFilter{Sort: key, Size: 2, Statuses: []JobStatus{JobStatusRunning}}, JobListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if data.Total != int64(len(jobs)) || len(data.Items) != 2 || data.Items[0].ID != jobs[0].ID || data.Items[1].ID != jobs[len(jobs)-1].ID {
			t.Fatalf("%s did not rank the oldest job first: %+v", key, data)
		}
	}
}
