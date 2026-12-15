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
	"strconv"
	stdsync "sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const activeJobSnapshotTTL = 2 * time.Second

type activeJobSnapshotContextKey struct{}

func withActiveJobSnapshot(ctx context.Context) context.Context {
	return context.WithValue(ctx, activeJobSnapshotContextKey{}, true)
}

type activeJobSnapshotState struct {
	mu       stdsync.Mutex
	group    singleflight.Group
	at       time.Time
	limit    int
	complete bool
	jobs     []*JobInstance
}

func (s *Service) listActiveJobInstances(ctx context.Context, limit int) ([]*JobInstance, error) {
	if s == nil || s.repo == nil {
		return nil, nil
	}
	if shared, _ := ctx.Value(activeJobSnapshotContextKey{}).(bool); !shared {
		return s.repo.ListNonTerminalJobInstances(ctx, limit)
	}
	if limit <= 0 {
		limit = 500
	}
	now := time.Now()
	s.activeJobs.mu.Lock()
	if activeJobSnapshotCanServe(&s.activeJobs, now, limit) {
		jobs := cloneJobInstanceSlice(s.activeJobs.jobs)
		if limit > 0 && len(jobs) > limit {
			jobs = jobs[:limit]
		}
		s.activeJobs.mu.Unlock()
		return jobs, nil
	}
	s.activeJobs.mu.Unlock()

	startedAt := time.Now()
	result, err, _ := s.activeJobs.group.Do(strconv.Itoa(limit), func() (interface{}, error) {
		return s.repo.ListNonTerminalJobInstances(ctx, limit)
	})
	if err != nil {
		return nil, err
	}
	queried, _ := result.([]*JobInstance)
	complete := len(queried) < limit
	finishedAt := time.Now()

	s.activeJobs.mu.Lock()
	if shouldWriteActiveJobSnapshot(&s.activeJobs, startedAt, finishedAt, limit, complete) {
		s.activeJobs.at = finishedAt
		s.activeJobs.limit = limit
		s.activeJobs.complete = complete
		s.activeJobs.jobs = cloneJobInstanceSlice(queried)
	}
	s.activeJobs.mu.Unlock()
	return cloneJobInstanceSlice(queried), nil
}

func activeJobSnapshotCanServe(snapshot *activeJobSnapshotState, now time.Time, limit int) bool {
	if now.Sub(snapshot.at) >= activeJobSnapshotTTL {
		return false
	}
	return snapshot.complete || limit <= 0 || limit <= snapshot.limit
}

func shouldWriteActiveJobSnapshot(snapshot *activeJobSnapshotState, startedAt, finishedAt time.Time, limit int, complete bool) bool {
	if finishedAt.Sub(snapshot.at) >= activeJobSnapshotTTL {
		return true
	}
	if snapshot.complete {
		return false
	}
	if complete {
		return true
	}
	if startedAt.Before(snapshot.at) && limit <= snapshot.limit {
		return false
	}
	return limit >= snapshot.limit
}

func cloneJobInstanceSlice(jobs []*JobInstance) []*JobInstance {
	if jobs == nil {
		return nil
	}
	out := make([]*JobInstance, len(jobs))
	for i, job := range jobs {
		out[i] = cloneJobInstance(job)
	}
	return out
}

func cloneJobInstance(job *JobInstance) *JobInstance {
	if job == nil {
		return nil
	}
	out := *job
	out.RecoveredFromInstanceID = cloneUintPointer(job.RecoveredFromInstanceID)
	if job.LongJobName != nil {
		name := *job.LongJobName
		out.LongJobName = &name
	}
	out.SortStartedAt = cloneTimePointer(job.SortStartedAt)
	out.ReadTotal = cloneFloatPointer(job.ReadTotal)
	out.WriteTotal = cloneFloatPointer(job.WriteTotal)
	out.ReadRate = cloneFloatPointer(job.ReadRate)
	out.WriteRate = cloneFloatPointer(job.WriteRate)
	out.TaskDeletedAt = cloneTimePointer(job.TaskDeletedAt)
	out.LastSyncedAt = cloneTimePointer(job.LastSyncedAt)
	out.StartedAt = cloneTimePointer(job.StartedAt)
	out.FinishedAt = cloneTimePointer(job.FinishedAt)
	out.SubmitSpec = deepCloneJSONMap(job.SubmitSpec)
	out.ResultPreview = deepCloneJSONMap(job.ResultPreview)
	if job.CDCDelay != nil {
		delay := *job.CDCDelay
		out.CDCDelay = &delay
	}
	out.Live = cloneJobLiveMetrics(job.Live)
	return &out
}

func deepCloneJSONMap(input JSONMap) JSONMap {
	if input == nil {
		return nil
	}
	out := make(JSONMap, len(input))
	for key, value := range input {
		out[key] = deepCloneJSONValue(value)
	}
	return out
}

func deepCloneJSONValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case JSONMap:
		out := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			out[key] = deepCloneJSONValue(item)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			out[key] = deepCloneJSONValue(item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(typed))
		for index, item := range typed {
			out[index] = deepCloneJSONValue(item)
		}
		return out
	default:
		return value
	}
}

func cloneUintPointer(value *uint) *uint {
	if value == nil {
		return nil
	}
	out := *value
	return &out
}

func cloneTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	out := *value
	return &out
}

func cloneFloatPointer(value *float64) *float64 {
	if value == nil {
		return nil
	}
	out := *value
	return &out
}

func cloneIntPointer(value *int) *int {
	if value == nil {
		return nil
	}
	out := *value
	return &out
}

func cloneJobLiveMetrics(input *JobLiveMetrics) *JobLiveMetrics {
	if input == nil {
		return nil
	}
	out := *input
	out.ReadQPS = cloneFloatPointer(input.ReadQPS)
	out.WriteQPS = cloneFloatPointer(input.WriteQPS)
	out.ReadTotal = cloneFloatPointer(input.ReadTotal)
	out.WriteTotal = cloneFloatPointer(input.WriteTotal)
	out.CDCDelaySeconds = cloneFloatPointer(input.CDCDelaySeconds)
	out.TableCount = cloneIntPointer(input.TableCount)
	return &out
}
