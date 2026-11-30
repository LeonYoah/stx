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

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	pb "github.com/LeonYoah/stx/agent"
	"github.com/LeonYoah/stx/agent/internal/config"
)

type noopLogReporter struct{}

func (noopLogReporter) Report(int32, string) error { return nil }

func TestHandleCollectLogsCommand_ChunkExceeds500KB(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "seatunnel-engine-server.log")

	var expected strings.Builder
	for i := 0; i < 12000; i++ {
		expected.WriteString(fmt.Sprintf("2026-11-29 12:00:00 INFO [main] line-%05d payload=abcdefghijklmnopqrstuvwxyz0123456789\n", i))
	}
	want := expected.String()
	if len(want) <= 500*1024 {
		t.Fatalf("test log fixture should exceed 500KB, got %d bytes", len(want))
	}
	if err := os.WriteFile(logPath, []byte(want), 0o600); err != nil {
		t.Fatalf("write fixture log: %v", err)
	}

	agent := NewAgent(&config.Config{})
	var assembled strings.Builder
	var offset int64
	chunks := 0

	for {
		resp, err := agent.handleCollectLogsCommand(context.Background(), &pb.CommandRequest{
			CommandId: "cmd-chunk",
			Parameters: map[string]string{
				"log_file":    logPath,
				"mode":        "chunk",
				"offset":      strconv.FormatInt(offset, 10),
				"limit_bytes": strconv.Itoa(200 * 1024),
			},
		}, noopLogReporter{})
		if err != nil {
			t.Fatalf("chunk call failed: %v", err)
		}
		if resp.Status != pb.CommandStatus_SUCCESS {
			t.Fatalf("unexpected status=%v err=%s", resp.Status, resp.Error)
		}
		var payload struct {
			Logs       string `json:"logs"`
			Offset     int64  `json:"offset"`
			NextOffset int64  `json:"next_offset"`
			FileSize   int64  `json:"file_size"`
			EOF        bool   `json:"eof"`
		}
		if err := json.Unmarshal([]byte(resp.Output), &payload); err != nil {
			t.Fatalf("unmarshal chunk payload: %v", err)
		}
		assembled.WriteString(payload.Logs)
		chunks++
		offset = payload.NextOffset
		if payload.EOF {
			break
		}
	}

	if chunks < 3 {
		t.Fatalf("expected multi-chunk transfer, got %d chunks", chunks)
	}
	if assembled.String() != want {
		t.Fatalf("assembled length=%d want=%d", assembled.Len(), len(want))
	}
}
