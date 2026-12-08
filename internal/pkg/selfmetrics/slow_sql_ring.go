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

package selfmetrics

import (
	"sync"
	"time"
)

const (
	DefaultSlowSQLRingCapacity = 100
	maxRingSQLLength           = 1024
	maxRingErrorLength         = 512
)

type SlowSQLRecord struct {
	Timestamp time.Time `json:"timestamp"`
	ElapsedMs int64     `json:"elapsed_ms"`
	Rows      int64     `json:"rows"`
	Op        string    `json:"op"`
	SQL       string    `json:"sql"`
	Error     string    `json:"error,omitempty"`
	RequestID string    `json:"request_id,omitempty"`
}

type SlowSQLRing struct {
	mu       sync.Mutex
	buf      []SlowSQLRecord
	capacity int
	head     int
	count    int
}

func NewSlowSQLRing(capacity int) *SlowSQLRing {
	if capacity <= 0 {
		capacity = DefaultSlowSQLRingCapacity
	}
	return &SlowSQLRing{buf: make([]SlowSQLRecord, capacity), capacity: capacity}
}

func (r *SlowSQLRing) Add(rec SlowSQLRecord) {
	if r == nil {
		return
	}
	if len(rec.SQL) > maxRingSQLLength {
		rec.SQL = rec.SQL[:maxRingSQLLength]
	}
	if len(rec.Error) > maxRingErrorLength {
		rec.Error = rec.Error[:maxRingErrorLength]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf[r.head] = rec
	r.head = (r.head + 1) % r.capacity
	if r.count < r.capacity {
		r.count++
	}
}

func (r *SlowSQLRing) Recent(limit int) []SlowSQLRecord {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if limit <= 0 || limit > r.count {
		limit = r.count
	}
	out := make([]SlowSQLRecord, 0, limit)
	for i := 0; i < limit; i++ {
		idx := (r.head - 1 - i + r.capacity) % r.capacity
		out = append(out, r.buf[idx])
	}
	return out
}

func (r *SlowSQLRing) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.head = 0
	r.count = 0
}

var defaultSlowSQLRing = NewSlowSQLRing(DefaultSlowSQLRingCapacity)

func RecentSlowSQL(limit int) []SlowSQLRecord {
	return defaultSlowSQLRing.Recent(limit)
}

func resetDefaultSlowSQLRing() {
	defaultSlowSQLRing.Reset()
}
