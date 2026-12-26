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
	"errors"
	"fmt"
	"math"
	gosync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/config"
)

const ErrorCodeSubmitRateLimited = "SYNC_SUBMIT_RATE_LIMITED"

var ErrSubmitRateLimited = errors.New("sync: cluster submit rate limit exceeded")

type SubmitRateLimitedError struct {
	ClusterID  uint
	RetryAfter time.Duration
}

func (e *SubmitRateLimitedError) Error() string {
	if e == nil {
		return ErrSubmitRateLimited.Error()
	}
	return fmt.Sprintf("%s (cluster=%d retry_after=%ds)", ErrSubmitRateLimited.Error(), e.ClusterID, e.RetryAfterSeconds())
}

func (e *SubmitRateLimitedError) Unwrap() error {
	return ErrSubmitRateLimited
}

func (e *SubmitRateLimitedError) RetryAfterSeconds() int {
	if e == nil || e.RetryAfter <= 0 {
		return 1
	}
	sec := int(math.Ceil(e.RetryAfter.Seconds()))
	if sec < 1 {
		return 1
	}
	return sec
}

type submitTokenBucket struct {
	tokens     float64
	lastRefill time.Time
	rate       float64
	burst      float64
}

type clusterSubmitRateLimiter struct {
	mu      gosync.Mutex
	buckets map[uint]*submitTokenBucket
	now     func() time.Time
}

func (l *clusterSubmitRateLimiter) clock() time.Time {
	if l != nil && l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *clusterSubmitRateLimiter) allow(clusterID uint, ratePerSec int, burst int) (bool, time.Duration) {
	if l == nil || ratePerSec <= 0 {
		return true, 0
	}
	if burst <= 0 {
		burst = ratePerSec
	}
	rateF := float64(ratePerSec)
	burstF := float64(burst)
	now := l.clock()

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = make(map[uint]*submitTokenBucket)
	}
	bucket, ok := l.buckets[clusterID]
	if !ok {
		bucket = &submitTokenBucket{
			tokens:     burstF,
			lastRefill: now,
			rate:       rateF,
			burst:      burstF,
		}
		l.buckets[clusterID] = bucket
	} else {
		if bucket.rate != rateF || bucket.burst != burstF {
			bucket.rate = rateF
			bucket.burst = burstF
			if bucket.tokens > burstF {
				bucket.tokens = burstF
			}
		}
		elapsed := now.Sub(bucket.lastRefill)
		if elapsed > 0 {
			bucket.tokens += elapsed.Seconds() * bucket.rate
			if bucket.tokens > bucket.burst {
				bucket.tokens = bucket.burst
			}
			bucket.lastRefill = now
		}
	}
	if bucket.tokens >= 1.0 {
		bucket.tokens -= 1.0
		return true, 0
	}
	needed := 1.0 - bucket.tokens
	waitSeconds := needed / bucket.rate
	wait := time.Duration(math.Ceil(waitSeconds * float64(time.Second)))
	if wait < time.Second {
		wait = time.Second
	}
	return false, wait
}

func configuredSubmitRateLimit() (int, int) {
	if config.Config == nil {
		return 0, 0
	}
	return config.Config.Sync.SubmitRateLimitPerCluster, config.Config.Sync.SubmitBurstPerCluster
}

func (s *Service) checkClusterSubmitRateLimit(ctx context.Context, taskID uint, opts *SubmitOptions) error {
	if s == nil {
		return nil
	}
	ratePerSec, burst := configuredSubmitRateLimit()
	if ratePerSec <= 0 {
		return nil
	}
	clusterID := s.resolveSubmitRateLimitClusterID(ctx, taskID, opts)
	allowed, retryAfter := s.submitLimiter.allow(clusterID, ratePerSec, burst)
	if !allowed {
		return &SubmitRateLimitedError{
			ClusterID:  clusterID,
			RetryAfter: retryAfter,
		}
	}
	return nil
}

func (s *Service) resolveSubmitRateLimitClusterID(ctx context.Context, taskID uint, opts *SubmitOptions) uint {
	if opts != nil && opts.Draft != nil && opts.Draft.ClusterID > 0 {
		return opts.Draft.ClusterID
	}
	if s == nil || s.repo == nil || taskID == 0 {
		return 0
	}
	task, err := s.repo.GetTaskByID(ctx, taskID)
	if err != nil || task == nil {
		return 0
	}
	return task.ClusterID
}
