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
	"unicode/utf8"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSlowSQLRing_CapacityAndOrder(t *testing.T) {
	ring := NewSlowSQLRing(3)
	base := time.Now()
	for i := 0; i < 5; i++ {
		ring.Add(SlowSQLRecord{
			Timestamp: base.Add(time.Duration(i) * time.Second),
			SQL:       fmt.Sprintf("select %d", i),
			Op:        "select",
		})
	}
	recent := ring.Recent(10)
	require.Len(t, recent, 3)
	require.Equal(t, "select 4", recent[0].SQL)
	require.Equal(t, "select 3", recent[1].SQL)
	require.Equal(t, "select 2", recent[2].SQL)

	limited := ring.Recent(2)
	require.Len(t, limited, 2)
	require.Equal(t, "select 4", limited[0].SQL)
}

func TestSlowSQLRing_TruncatesLongSQLAndError(t *testing.T) {
	ring := NewSlowSQLRing(1)
	ring.Add(SlowSQLRecord{
		SQL:   strings.Repeat("x", maxRingSQLLength+100),
		Error: strings.Repeat("e", maxRingErrorLength+100),
	})
	recent := ring.Recent(1)
	require.Len(t, recent, 1)
	require.Len(t, recent[0].SQL, maxRingSQLLength)
	require.Len(t, recent[0].Error, maxRingErrorLength)
}

func TestSlowSQLRing_ConcurrentSafe(t *testing.T) {
	ring := NewSlowSQLRing(16)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				ring.Add(SlowSQLRecord{SQL: fmt.Sprintf("g%d-i%d", g, i)})
			}
		}(g)
	}
	wg.Wait()
	recent := ring.Recent(100)
	require.Len(t, recent, 16)
}

func TestRecordDBQueryEvent_SlowAndErrorBothCounted(t *testing.T) {
	resetDefaultSlowSQLRing()
	m := New("1.0.0", nil)
	slowErr := errors.New("database is locked")
	m.RecordDBQueryEvent(DBQueryEvent{
		Elapsed:   300 * time.Millisecond,
		Err:       slowErr,
		Slow:      true,
		Rows:      3,
		Op:        "update",
		SQL:       "update hosts set name='x'",
		RequestID: "req-1",
		Timestamp: time.Now(),
	})
	m.RecordDBQueryEvent(DBQueryEvent{
		Elapsed: 5 * time.Millisecond,
		Err:     gorm.ErrRecordNotFound,
	})
	m.RecordDBQueryEvent(DBQueryEvent{
		Elapsed: 400 * time.Millisecond,
		Slow:    true,
		Op:      "select",
		SQL:     "select * from hosts",
	})

	fams := gather(t, m)
	require.Equal(t, 2.0, fams["stx_server_db_slow_queries_total"].GetMetric()[0].GetCounter().GetValue())
	require.Equal(t, 1.0, fams["stx_server_db_errors_total"].GetMetric()[0].GetCounter().GetValue())
	require.Equal(t, uint64(3), fams["stx_server_db_query_duration_seconds"].GetMetric()[0].GetHistogram().GetSampleCount())

	recent := RecentSlowSQL(10)
	require.Len(t, recent, 2)
	require.Equal(t, "select * from hosts", recent[0].SQL)
	require.Empty(t, recent[0].Error)
	require.Equal(t, "update hosts set name=?", recent[1].SQL)
	require.Equal(t, "database is locked", recent[1].Error)
	require.Equal(t, "req-1", recent[1].RequestID)
	require.Equal(t, "update", recent[1].Op)
	require.Equal(t, int64(300), recent[1].ElapsedMs)
}

func TestRecordHTTPPanic(t *testing.T) {
	m := New("1.0.0", nil)
	m.RecordHTTPPanic()
	m.RecordHTTPPanic()
	fams := gather(t, m)
	mf := fams["stx_server_http_panics_total"]
	require.NotNil(t, mf)
	require.Equal(t, 2.0, mf.GetMetric()[0].GetCounter().GetValue())
}

func TestDBHistogramBucketsExtendTo30s(t *testing.T) {
	require.Contains(t, dbDurationBuckets, 30.0)
	require.Contains(t, dbDurationBuckets, 10.0)
}

func TestTruncateRunesKeepsUTF8Boundary(t *testing.T) {
	multi := strings.Repeat("中", 400)
	out := truncateRunes(multi, maxRingSQLLength)
	require.True(t, utf8.ValidString(out))
	require.LessOrEqual(t, len(out), maxRingSQLLength)
	require.NotEmpty(t, out)

	ascii := strings.Repeat("a", maxRingSQLLength+10)
	require.Len(t, truncateRunes(ascii, maxRingSQLLength), maxRingSQLLength)

	short := "select 1"
	require.Equal(t, short, truncateRunes(short, maxRingSQLLength))
}

func TestFingerprintSQLLiteralsStripsCredentials(t *testing.T) {
	ring := NewSlowSQLRing(4)
	ring.Add(SlowSQLRecord{
		SQL: "INSERT INTO users (name, password, api_key) VALUES ('admin', 'pbkdf2$secret-hash', 'sk-live-key-123')",
	})
	out := ring.Recent(1)
	require.Len(t, out, 1)
	require.NotContains(t, out[0].SQL, "secret-hash")
	require.NotContains(t, out[0].SQL, "sk-live-key-123")
	require.NotContains(t, out[0].SQL, "admin'")
	require.Equal(t, "INSERT INTO users (name, password, api_key) VALUES (?, ?, ?)", out[0].SQL)
}

func TestFingerprintSQLLiteralsHandlesEscapesAndUnterminated(t *testing.T) {
	require.Equal(t, "select ? -- x", fingerprintSQLLiterals("select 'it''s' -- x"))
	require.Equal(t, "select ?", fingerprintSQLLiterals("select 'unterminated"))
	require.Equal(t, "select 1", fingerprintSQLLiterals("select 1"))
	require.Equal(t, "select ?", fingerprintSQLLiterals("select 'a\\'b'"))
}
