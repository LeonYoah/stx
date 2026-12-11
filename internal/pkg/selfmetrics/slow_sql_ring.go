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
	"strings"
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
	rec.SQL = truncateRunes(fingerprintSQLLiterals(rec.SQL), maxRingSQLLength)
	rec.Error = truncateRunes(rec.Error, maxRingErrorLength)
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

func truncateRunes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		end = i
	}
	return s[:end]
}

func fingerprintSQLLiterals(sql string) string {
	var out strings.Builder
	out.Grow(len(sql))
	inLiteral := false
	for i := 0; i < len(sql); i++ {
		c := sql[i]
		if inLiteral {
			if c == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					i++
					continue
				}
				inLiteral = false
			}
			if c == '\\' && i+1 < len(sql) {
				i++
			}
			continue
		}
		if c == '\'' {
			inLiteral = true
			out.WriteByte('?')
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}
