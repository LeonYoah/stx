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

package cmd

import (
	"context"
	"net/http"
	"strings"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
)

type syncJobLogsPayload struct {
	Logs              string `json:"logs"`
	MetricsLog        string `json:"metrics_log"`
	NextOffset        string `json:"next_offset"`
	CursorReset       bool   `json:"cursor_reset"`
	EmptyReason       string `json:"empty_reason"`
	ClusterJobLogMode string `json:"cluster_job_log_mode"`
}

const maxTrackedEmittedLogLines = 64

type jobLogFollowState struct {
	offset                 string
	lastCursor             string
	lastCursorLog          string
	lastUnpagedLog         string
	lastEmittedTail        []string
	lastMetricsFingerprint string
	lastPoll               time.Time
	notices                map[string]struct{}
	lastFailure            time.Time
	failureBackoff         time.Duration
}

func newJobLogFollowState() *jobLogFollowState {
	return &jobLogFollowState{
		notices:        make(map[string]struct{}),
		failureBackoff: jobLogFollowInterval,
	}
}

func followJobLogsOnce(ctx context.Context, client *cliClient.Client, events *clioutput.EventWriter, operationID string, jobID uint, state *jobLogFollowState) error {
	if client == nil || state == nil || jobID == 0 {
		return nil
	}
	now := time.Now()
	if !state.lastPoll.IsZero() && now.Sub(state.lastPoll) < jobLogFollowInterval {
		return nil
	}
	if !state.lastFailure.IsZero() && now.Sub(state.lastFailure) < state.failureBackoff {
		return nil
	}
	state.lastPoll = now
	return pullAndEmitJobLogs(ctx, client, events, operationID, jobID, state)
}

func drainJobLogs(ctx context.Context, client *cliClient.Client, events *clioutput.EventWriter, operationID string, jobID uint, state *jobLogFollowState, attempts int) {
	if client == nil || state == nil || attempts <= 0 {
		return
	}
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			return
		}
		before := state.offset
		_ = pullAndEmitJobLogs(ctx, client, events, operationID, jobID, state)
		if strings.TrimSpace(state.offset) == strings.TrimSpace(before) {
			return
		}
	}
}

func pullAndEmitJobLogs(ctx context.Context, client *cliClient.Client, events *clioutput.EventWriter, operationID string, jobID uint, state *jobLogFollowState) error {
	var payload syncJobLogsPayload
	prevOffset := strings.TrimSpace(state.offset)
	requestID, err := client.Request(ctx, http.MethodGet, jobLogsPath(jobID, prevOffset, jobLogFollowChunkBytes), nil, &payload)
	if err != nil {
		state.lastFailure = time.Now()
		if state.failureBackoff < 30*time.Second {
			state.failureBackoff *= 2
		}
		return err
	}
	state.lastFailure = time.Time{}
	state.failureBackoff = jobLogFollowInterval

	next := strings.TrimSpace(payload.NextOffset)
	if next != "" {
		state.offset = next
	}

	emitLogNotices(events, operationID, requestID, jobID, state, payload)

	chunk := incrementalLogDelta(state, prevOffset, next, payload.Logs, payload.CursorReset)
	if chunk != "" {
		emitNormalizedLogChunk(events, operationID, requestID, jobID, state.offset, chunk)
		state.recordEmittedTail(chunk)
	}
	if metrics := strings.TrimSpace(payload.MetricsLog); metrics != "" {
		fp := jobMetricsFingerprint(metrics)
		if fp != state.lastMetricsFingerprint {
			state.lastMetricsFingerprint = fp
			emitNormalizedLogChunk(events, operationID, requestID, jobID, state.offset, metrics)
		}
	}
	return nil
}

func incrementalLogDelta(state *jobLogFollowState, prevOffset, nextOffset, raw string, cursorReset bool) string {
	normalized := normalizeCLILogNewlines(raw)
	if strings.TrimSpace(normalized) == "" {
		return ""
	}
	if nextOffset == "" {
		if normalized == state.lastUnpagedLog {
			return ""
		}
		delta := normalized
		if state.lastUnpagedLog != "" && strings.HasPrefix(normalized, state.lastUnpagedLog) {
			delta = normalized[len(state.lastUnpagedLog):]
		}
		state.lastUnpagedLog = normalized
		return delta
	}
	if cursorReset {
		state.lastCursor = nextOffset
		state.lastCursorLog = normalized
		return trimOverlappingPrefixLines(state.lastEmittedTail, normalized)
	}
	if nextOffset == prevOffset && prevOffset != "" && normalized == state.lastCursorLog {
		return ""
	}
	state.lastCursor = nextOffset
	state.lastCursorLog = normalized
	return normalized
}

func (s *jobLogFollowState) recordEmittedTail(chunk string) {
	if s == nil {
		return
	}
	lines := splitCLILogLines(normalizeCLILogNewlines(chunk))
	if len(lines) == 0 {
		return
	}
	combined := append(s.lastEmittedTail, lines...)
	if len(combined) > maxTrackedEmittedLogLines {
		combined = combined[len(combined)-maxTrackedEmittedLogLines:]
	}
	s.lastEmittedTail = append([]string(nil), combined...)
}

func trimOverlappingPrefixLines(previousTail []string, raw string) string {
	incoming := splitCLILogLines(raw)
	if len(incoming) == 0 {
		return ""
	}
	if len(previousTail) == 0 {
		return strings.Join(incoming, "\n")
	}
	maxOverlap := len(previousTail)
	if len(incoming) < maxOverlap {
		maxOverlap = len(incoming)
	}
	for k := maxOverlap; k > 0; k-- {
		match := true
		prevStart := len(previousTail) - k
		for i := 0; i < k; i++ {
			if previousTail[prevStart+i] != incoming[i] {
				match = false
				break
			}
		}
		if match {
			if k >= len(incoming) {
				return ""
			}
			return strings.Join(incoming[k:], "\n")
		}
	}
	return strings.Join(incoming, "\n")
}

func emitNormalizedLogChunk(events *clioutput.EventWriter, operationID, requestID string, jobID uint, nextOffset, raw string) {
	if events == nil {
		return
	}
	chunk := normalizeCLILogNewlines(raw)
	if strings.TrimSpace(chunk) == "" {
		return
	}
	lines := splitCLILogLines(chunk)
	_ = nextOffset
	for _, line := range lines {
		_ = events.Emit(clioutput.Event{
			Event:       "log_line",
			OperationID: operationID,
			RequestID:   requestID,
			Level:       "info",
			JobID:       jobID,
			Message:     line,
		})
	}
}

func normalizeCLILogNewlines(raw string) string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.Contains(normalized, "\n") && strings.Contains(normalized, `\n`) {
		normalized = strings.ReplaceAll(normalized, `\n`, "\n")
	}
	return normalized
}

func splitCLILogLines(chunk string) []string {
	parts := strings.Split(chunk, "\n")
	out := make([]string, 0, len(parts))
	for _, line := range parts {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, strings.TrimRight(line, "\r"))
	}
	return out
}

func pullFailureTailLogs(ctx context.Context, client *cliClient.Client, events *clioutput.EventWriter, operationID string, jobID uint) error {
	if client == nil || jobID == 0 {
		return nil
	}
	var payload syncJobLogsPayload
	requestID, err := client.Request(ctx, http.MethodGet, jobLogsPath(jobID, "", jobLogFollowChunkBytes), nil, &payload)
	if err != nil {
		return err
	}
	raw := payload.Logs
	if len(raw) > jobLogFollowChunkBytes {
		raw = raw[len(raw)-jobLogFollowChunkBytes:]
	}
	if strings.TrimSpace(raw) != "" {
		emitNormalizedLogChunk(events, operationID, requestID, jobID, payload.NextOffset, raw)
	}
	return nil
}

func emitLogNotices(events *clioutput.EventWriter, operationID, requestID string, jobID uint, state *jobLogFollowState, payload syncJobLogsPayload) {
	if events == nil || state == nil {
		return
	}
	reason := strings.TrimSpace(payload.EmptyReason)
	if reason == "mixed_log_mode" || strings.TrimSpace(payload.ClusterJobLogMode) == "mixed" {
		reason = "mixed_log_mode"
	}
	if reason == "" {
		return
	}
	if _, seen := state.notices[reason]; seen {
		return
	}
	state.notices[reason] = struct{}{}
	message := reason
	if reason == "mixed_log_mode" {
		message = "cluster uses mixed log mode; per-job log follow is unavailable"
	}
	_ = events.Emit(clioutput.Event{
		Event:       "log_notice",
		OperationID: operationID,
		RequestID:   requestID,
		Level:       "warning",
		JobID:       jobID,
		EmptyReason: reason,
		Message:     message,
	})
}
