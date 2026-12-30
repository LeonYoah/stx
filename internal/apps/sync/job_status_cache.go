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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	gosync "sync"
	"time"
)

const (
	jobStatusCacheTTL        = 1500 * time.Millisecond
	jobStatusCacheMaxEntries = 4096
)

type jobStatusCacheEntry struct {
	job       *JobInstance
	expiresAt time.Time
}

type jobStatusCache struct {
	mu      gosync.RWMutex
	entries map[uint]jobStatusCacheEntry
	now     func() time.Time
	ttl     time.Duration
}

func (c *jobStatusCache) clock() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *jobStatusCache) effectiveTTL() time.Duration {
	if c != nil && c.ttl > 0 {
		return c.ttl
	}
	return jobStatusCacheTTL
}

func (c *jobStatusCache) get(jobID uint) (*JobInstance, bool) {
	if c == nil || jobID == 0 {
		return nil, false
	}
	now := c.clock()
	c.mu.RLock()
	entry, ok := c.entries[jobID]
	c.mu.RUnlock()
	if !ok || !now.Before(entry.expiresAt) || entry.job == nil {
		return nil, false
	}
	return cloneJobInstance(entry.job), true
}

func (c *jobStatusCache) set(job *JobInstance) {
	if c == nil || job == nil || job.ID == 0 {
		return
	}
	cloned := cloneJobInstance(job)
	now := c.clock()
	expiresAt := now.Add(c.effectiveTTL())
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[uint]jobStatusCacheEntry)
	}
	if len(c.entries) >= jobStatusCacheMaxEntries {
		for id, entry := range c.entries {
			if !now.Before(entry.expiresAt) {
				delete(c.entries, id)
			}
		}
		if len(c.entries) >= jobStatusCacheMaxEntries {
			for id := range c.entries {
				delete(c.entries, id)
				if len(c.entries) < jobStatusCacheMaxEntries/2 {
					break
				}
			}
		}
	}
	c.entries[cloned.ID] = jobStatusCacheEntry{
		job:       cloned,
		expiresAt: expiresAt,
	}
	c.mu.Unlock()
}

func (c *jobStatusCache) invalidate(jobID uint) {
	if c == nil || jobID == 0 {
		return
	}
	c.mu.Lock()
	delete(c.entries, jobID)
	c.mu.Unlock()
}

func computeJobETag(job *JobInstance) string {
	if job == nil {
		return ""
	}
	hasher := sha256.New()
	writeField := func(label, value string) {
		_, _ = hasher.Write([]byte(label))
		_, _ = hasher.Write([]byte("="))
		_, _ = hasher.Write([]byte(value))
		_, _ = hasher.Write([]byte("\n"))
	}
	writeField("id", strconv.FormatUint(uint64(job.ID), 10))
	writeField("status", string(job.Status))
	writeField("external_run_pending", strconv.FormatBool(job.ExternalRunPending))
	if len(job.ExternalRuns) > 0 {
		if raw, err := json.Marshal(job.ExternalRuns); err == nil {
			_, _ = hasher.Write(raw)
		}
	}
	writeField("sync_state", string(job.SyncState))
	writeField("sync_fail_count", strconv.Itoa(job.SyncFailCount))
	writeField("updated_at", strconv.FormatInt(job.UpdatedAt.UTC().UnixNano(), 10))
	if job.LastSyncedAt != nil {
		writeField("last_synced_at", strconv.FormatInt(job.LastSyncedAt.UTC().UnixNano(), 10))
	}
	if job.StartedAt != nil {
		writeField("started_at", strconv.FormatInt(job.StartedAt.UTC().UnixNano(), 10))
	}
	if job.FinishedAt != nil {
		writeField("finished_at", strconv.FormatInt(job.FinishedAt.UTC().UnixNano(), 10))
	}
	writeField("attach_generation", strconv.Itoa(job.AttachGeneration))
	writeField("cancel_overdue", strconv.FormatBool(job.CancelOverdue))
	writeField("error_message", job.ErrorMessage)
	writeField("mode", job.Mode)
	writeField("perms", strconv.FormatBool(job.CanStop)+strconv.FormatBool(job.CanRecover)+strconv.FormatBool(job.CanDelete)+strconv.FormatBool(job.CanForceStop))
	if job.ResultPreview != nil {
		if raw, err := json.Marshal(job.ResultPreview); err == nil {
			_, _ = hasher.Write(raw)
		}
	}
	if job.CDCDelay != nil {
		if raw, err := json.Marshal(job.CDCDelay); err == nil {
			_, _ = hasher.Write(raw)
		}
	}
	sum := hasher.Sum(nil)
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`
}

func etagMatches(ifNoneMatch, etag string) bool {
	if strings.TrimSpace(ifNoneMatch) == "" || strings.TrimSpace(etag) == "" {
		return false
	}
	normalize := func(tag string) string {
		tag = strings.TrimSpace(tag)
		tag = strings.TrimPrefix(tag, "W/")
		tag = strings.TrimPrefix(tag, "w/")
		return strings.TrimSpace(tag)
	}
	target := normalize(etag)
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "*" {
			return true
		}
		if normalize(trimmed) == target {
			return true
		}
	}
	return false
}
