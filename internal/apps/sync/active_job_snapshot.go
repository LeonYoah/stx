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
	stdsync "sync"
	"time"
)

const activeJobSnapshotTTL = 2 * time.Second

type activeJobSnapshotContextKey struct{}

func withActiveJobSnapshot(ctx context.Context) context.Context {
	return context.WithValue(ctx, activeJobSnapshotContextKey{}, true)
}

type activeJobSnapshotState struct {
	mu    stdsync.Mutex
	at    time.Time
	limit int
	jobs  []*JobInstance
}

func (s *Service) listActiveJobInstances(ctx context.Context, limit int) ([]*JobInstance, error) {
	if s == nil || s.repo == nil {
		return nil, nil
	}
	if shared, _ := ctx.Value(activeJobSnapshotContextKey{}).(bool); !shared {
		return s.repo.ListNonTerminalJobInstances(ctx, limit)
	}
	now := time.Now()
	s.activeJobs.mu.Lock()
	if now.Sub(s.activeJobs.at) < activeJobSnapshotTTL && (len(s.activeJobs.jobs) < s.activeJobs.limit || limit <= s.activeJobs.limit) {
		jobs := append([]*JobInstance(nil), s.activeJobs.jobs...)
		if limit > 0 && len(jobs) > limit {
			jobs = jobs[:limit]
		}
		s.activeJobs.mu.Unlock()
		return jobs, nil
	}
	s.activeJobs.mu.Unlock()

	jobs, err := s.repo.ListNonTerminalJobInstances(ctx, limit)
	if err != nil {
		return nil, err
	}
	s.activeJobs.mu.Lock()
	s.activeJobs.at = time.Now()
	s.activeJobs.limit = limit
	s.activeJobs.jobs = append([]*JobInstance(nil), jobs...)
	s.activeJobs.mu.Unlock()
	return jobs, nil
}
