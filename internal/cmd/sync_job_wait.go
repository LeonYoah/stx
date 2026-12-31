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
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

const defaultJobWaitPollInterval = 5 * time.Second

var jobWaitPollInterval = defaultJobWaitPollInterval

var jobWaitPollDelayFn func(elapsed time.Duration) time.Duration

var jobWaitReconnectDelayFn func(attempt int) time.Duration

const defaultJobUnreachableTimeout = 15 * time.Minute

var submitRateLimitDelayFn func(base time.Duration, attempt int) time.Duration

const (
	defaultLongPollTimeoutSeconds = 25
	streamLongPollTimeoutSeconds  = 3
	maxSubmitRateLimitRetries     = 8
)

var jobLogFollowInterval = 3 * time.Second

const jobLogFollowChunkBytes = 64 * 1024

var jobMetricsLogInterval = 30 * time.Second

const jobObservationWarningDelay = 3 * time.Minute

const maxDrainJobLogAttempts = 8

const (
	cliLogModeStream    = "stream"
	cliLogModeOnFailure = "on-failure"
	cliLogModeSummary   = "summary"
)

type syncJobWaitResult struct {
	ID               uint                   `json:"id"`
	TaskID           uint                   `json:"task_id"`
	Status           string                 `json:"status"`
	Mode             string                 `json:"mode,omitempty"`
	RunType          string                 `json:"run_type,omitempty"`
	ExecutionID      string                 `json:"execution_id,omitempty"`
	ExternalRef      string                 `json:"external_ref,omitempty"`
	AttachGeneration int                    `json:"attach_generation"`
	ErrorMessage     string                 `json:"error_message,omitempty"`
	SyncState        string                 `json:"sync_state,omitempty"`
	SyncLagMs        *int64                 `json:"sync_lag_ms,omitempty"`
	UpdatedAt        string                 `json:"updated_at,omitempty"`
	ResultPreview    map[string]interface{} `json:"result_preview,omitempty"`
	SubmitSpec       map[string]interface{} `json:"submit_spec,omitempty"`
}

func (r syncJobWaitResult) resolvedMode(fallback string) string {
	if m := strings.ToLower(strings.TrimSpace(r.Mode)); m != "" {
		return m
	}
	if r.SubmitSpec != nil {
		if raw, ok := r.SubmitSpec["mode"].(string); ok {
			if m := strings.ToLower(strings.TrimSpace(raw)); m != "" {
				return m
			}
		}
	}
	return strings.ToLower(strings.TrimSpace(fallback))
}

func writeOutcomeWarning(jobID uint, submitSpec, resultPreview map[string]interface{}) string {
	if outcome, _ := submitSpec["submit_outcome"].(string); strings.TrimSpace(outcome) == "unknown" {
		deadline, _ := submitSpec["submit_deadline"].(string)
		return fmt.Sprintf("submit request timed out; the engine may already have job %d. STX confirms it automatically before %s; do not resubmit",
			jobID, strings.TrimSpace(deadline))
	}
	if outcome, _ := resultPreview["cancel_outcome"].(string); strings.TrimSpace(outcome) == "unknown" {
		return fmt.Sprintf("stop request timed out; job %d stays cancelling while STX confirms that the engine stopped it", jobID)
	}
	return ""
}

func emitWriteOutcomeWarning(command *cobra.Command, operationID, requestID string, jobID uint, submitSpec, resultPreview map[string]interface{}) {
	message := writeOutcomeWarning(jobID, submitSpec, resultPreview)
	if message == "" {
		return
	}
	_ = stderrEventWriter(command).Emit(clioutput.Event{
		Event:       "warning",
		Code:        "outcome_unknown",
		OperationID: operationID,
		RequestID:   requestID,
		Level:       "warning",
		Message:     message,
	})
}

type jobWaitLimits struct {
	ObservationTimeout time.Duration
	UnreachableTimeout time.Duration
}

func (limits *jobWaitLimits) addFlags(command *cobra.Command) {
	command.Flags().DurationVar(&limits.ObservationTimeout, "observation-timeout", 0, "Exit without cancelling after this much stale engine status. By default (0), warn after 3m and keep waiting")
	command.Flags().DurationVar(&limits.UnreachableTimeout, "unreachable-timeout", defaultJobUnreachableTimeout, "Exit without cancelling after this much continuous STX unavailability during --wait")
}

func (limits jobWaitLimits) validate() error {
	if limits.ObservationTimeout < 0 {
		return clioutput.NewError(clioutput.CodeUsage, "--observation-timeout must be zero or positive", clioutput.ExitUsage, false)
	}
	if limits.UnreachableTimeout <= 0 {
		return clioutput.NewError(clioutput.CodeUsage, "--unreachable-timeout must be positive", clioutput.ExitUsage, false)
	}
	return nil
}

type syncJobWaitConfig struct {
	jobWaitLimits
	Mode       string
	Timeout    time.Duration
	CloseJob   bool
	FollowLogs bool
	LogMode    string
	EventsJSON bool
	Pipe       *os.File
	Guard      jobGuardTarget
}

func parseRetryAfterDuration(raw string) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Second
	}
	if seconds, err := strconv.Atoi(trimmed); err == nil {
		if seconds <= 0 || int64(seconds) > (1<<63-1)/int64(time.Second) {
			return time.Second
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(trimmed); err == nil {
		delay := time.Until(when)
		if delay <= 0 {
			return time.Second
		}
		return delay
	}
	return time.Second
}

func nextSubmitRateLimitDelay(retryAfter string, attempt int) time.Duration {
	base := parseRetryAfterDuration(retryAfter)
	if submitRateLimitDelayFn != nil {
		return submitRateLimitDelayFn(base, attempt)
	}
	window := min(time.Second<<min(max(attempt-1, 0), 3), time.Duration(1<<63-1)-base)
	return base + time.Duration(rand.Float64()*float64(window))
}

func submitTaskWithRateLimitRetry(
	command *cobra.Command,
	client *cliClient.Client,
	operationID string,
	taskID uint,
	body map[string]any,
	headers map[string]string,
	out *syncJobWaitResult,
) (string, error) {
	endpoint := fmt.Sprintf("/api/v1/sync/tasks/%d/submit", taskID)
	ctx := command.Context()
	for attempt := 0; ; attempt++ {
		requestID, err := client.RequestWithHeaders(ctx, http.MethodPost, endpoint, body, headers, out)
		if err == nil {
			return requestID, nil
		}
		var apiErr *cliClient.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests || attempt >= maxSubmitRateLimitRetries {
			return requestID, err
		}
		delay := nextSubmitRateLimitDelay(apiErr.RetryAfter, attempt+1)
		_ = stderrEventWriter(command).Emit(clioutput.Event{
			Event:       "warning",
			Code:        "rate_limited",
			OperationID: operationID,
			RequestID:   requestID,
			Level:       "warning",
			Message:     fmt.Sprintf("submit rate limited (429), retrying %d/%d after %s", attempt+1, maxSubmitRateLimitRetries, delay.Round(time.Millisecond)),
		})
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return requestID, err
		case <-timer.C:
		}
	}
}

func controlPlaneReconnectBaseDelay(attempt int) time.Duration {
	switch {
	case attempt <= 1:
		return 2 * time.Second
	case attempt == 2:
		return 5 * time.Second
	case attempt == 3:
		return 10 * time.Second
	default:
		return 20 * time.Second
	}
}

func nextControlPlaneReconnectDelay(attempt int) time.Duration {
	if jobWaitReconnectDelayFn != nil {
		return jobWaitReconnectDelayFn(attempt)
	}
	return applyJitter(controlPlaneReconnectBaseDelay(attempt), 0.20, rand.Float64())
}

func isLongPollUnsupportedError(err error) bool {
	var apiErr *cliClient.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return true
	default:
		return false
	}
}

func isTransientControlPlaneError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *cliClient.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
			http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout,
			520, 521, 522, 523, 524, 598, 599:
			return true
		default:
			return false
		}
	}
	var cliErr *clioutput.CLIError
	if errors.As(err, &cliErr) {
		if cliErr.Code == clioutput.CodeNetwork || cliErr.Code == clioutput.CodeTimeout {
			return true
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

func waitLongPollTimeoutSeconds(logMode string) int {
	if logMode == cliLogModeStream {
		if jobLogFollowInterval > 0 && jobLogFollowInterval < time.Second {
			return 1
		}
		return streamLongPollTimeoutSeconds - rand.IntN(2)
	}
	return defaultLongPollTimeoutSeconds - rand.IntN(6)
}

func resolveCLILogMode(command *cobra.Command, rawMode string, noFollowLogs bool) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(rawMode))
	logModeChanged := command != nil && command.Flags().Changed("log-mode")
	if noFollowLogs && !logModeChanged {
		return cliLogModeSummary, nil
	}
	if mode == "" {
		if noFollowLogs {
			return cliLogModeSummary, nil
		}
		return cliLogModeStream, nil
	}
	switch mode {
	case cliLogModeStream, cliLogModeOnFailure, cliLogModeSummary:
		return mode, nil
	default:
		return "", clioutput.NewError(clioutput.CodeUsage, "--log-mode must be one of stream, on-failure, or summary", clioutput.ExitUsage, false)
	}
}

func effectiveWaitLogMode(cfg syncJobWaitConfig) string {
	mode := strings.ToLower(strings.TrimSpace(cfg.LogMode))
	switch mode {
	case cliLogModeStream, cliLogModeOnFailure, cliLogModeSummary:
		return mode
	}
	if cfg.FollowLogs {
		return cliLogModeStream
	}
	return cliLogModeSummary
}

func steppedPollBaseInterval(elapsed time.Duration) time.Duration {
	switch {
	case elapsed < 30*time.Second:
		return 3 * time.Second
	case elapsed < 5*time.Minute:
		return 10 * time.Second
	default:
		return 20 * time.Second
	}
}

func applyJitter(base time.Duration, fraction float64, unitRand float64) time.Duration {
	if base <= 0 || fraction <= 0 {
		return base
	}
	if unitRand < 0 {
		unitRand = 0
	} else if unitRand > 1 {
		unitRand = 1
	}
	multiplier := 1.0 + (unitRand*2.0-1.0)*fraction
	delay := time.Duration(float64(base) * multiplier)
	if delay <= 0 {
		return time.Millisecond
	}
	return delay
}

func nextJobWaitPollDelay(elapsed time.Duration) time.Duration {
	if jobWaitPollDelayFn != nil {
		return jobWaitPollDelayFn(elapsed)
	}
	if jobWaitPollInterval != defaultJobWaitPollInterval {
		return jobWaitPollInterval
	}
	return applyJitter(steppedPollBaseInterval(elapsed), 0.20, rand.Float64())
}

func buildSTXJobDetailLink(server string, taskID, jobID uint) string {
	base := strings.TrimRight(strings.TrimSpace(server), "/")
	base = strings.TrimSuffix(base, "/api")
	if base == "" {
		if taskID > 0 {
			return fmt.Sprintf("/sync?task=%d&job=%d", taskID, jobID)
		}
		return fmt.Sprintf("/sync?job=%d", jobID)
	}
	if taskID > 0 {
		return fmt.Sprintf("%s/sync?task=%d&job=%d", base, taskID, jobID)
	}
	return fmt.Sprintf("%s/sync?job=%d", base, jobID)
}

func parseCLIWaitTimeout(raw string) (time.Duration, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	timeout, err := time.ParseDuration(value)
	if err != nil || timeout <= 0 {
		return 0, clioutput.NewError(clioutput.CodeUsage, "--timeout must be a duration such as 6h", clioutput.ExitUsage, false)
	}
	return timeout, nil
}

func renderWaitJobResult(command *cobra.Command, operationID, requestID string, job syncJobWaitResult, eventsJSON bool) error {
	if !eventsJSON {
		line := fmt.Sprintf("[stx] done job_id=%d status=%s", job.ID, strings.TrimSpace(job.Status))
		if ref := strings.TrimSpace(job.ExternalRef); ref != "" {
			line += " external_ref=" + ref
		}
		_, _ = fmt.Fprintln(command.OutOrStdout(), line)
		return nil
	}
	return renderCommandResultWithRequestID(command, operationID, requestID, job)
}

func waitSyncJob(command *cobra.Command, client *cliClient.Client, operationID string, job syncJobWaitResult, cfg syncJobWaitConfig) error {
	if job.ID == 0 {
		return clioutput.NewError(clioutput.CodeServer, "submit succeeded without a job id", clioutput.ExitServer, false)
	}
	streaming := strings.EqualFold(strings.TrimSpace(cfg.Mode), "streaming")
	ctx := command.Context()
	var cancel context.CancelFunc
	if cfg.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
	}

	signalCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	var events *clioutput.EventWriter
	if cfg.EventsJSON {
		events = clioutput.NewEventWriter(command.ErrOrStderr())
	} else {
		events = clioutput.NewTextEventWriter(command.ErrOrStderr())
	}
	logMode := effectiveWaitLogMode(cfg)
	logState := newJobLogFollowState()
	var staleSince time.Time
	observationWarned := false
	observationLimit := cfg.ObservationTimeout
	if observationLimit == 0 {
		observationLimit = jobObservationWarningDelay
	}
	var lastMetricsAt time.Time
	var lastMetricsBlock string
	var unreachableSince time.Time
	transientAttempts := 0
	unreachableWindow := cfg.UnreachableTimeout
	if unreachableWindow <= 0 {
		unreachableWindow = defaultJobUnreachableTimeout
	}
	waitStartedAt := time.Now()
	useLongPoll := true
	maxPollSeconds := defaultLongPollTimeoutSeconds
	if logMode == cliLogModeStream {
		maxPollSeconds = streamLongPollTimeoutSeconds
	}
	waitClient := client.WithTimeout(time.Duration(maxPollSeconds+15) * time.Second)
	writeGuardGeneration(cfg.Pipe, job.AttachGeneration)

	if logMode == cliLogModeOnFailure {
		_ = events.Emit(clioutput.Event{
			Event:       "log_notice",
			OperationID: operationID,
			Level:       "info",
			JobID:       job.ID,
			Message:     fmt.Sprintf("log-mode=on-failure: streaming logs disabled while running; view details at %s", buildSTXJobDetailLink(client.Server(), job.TaskID, job.ID)),
		})
	}

	for {
		var (
			latest    syncJobWaitResult
			requestID string
			err       error
		)
		pollCtx := signalCtx
		var stopPoll context.CancelFunc
		if !unreachableSince.IsZero() {
			pollCtx, stopPoll = context.WithDeadline(signalCtx, unreachableSince.Add(unreachableWindow))
		}
		if useLongPoll {
			waitPath := jobWaitLongPollPath(job.ID, waitLongPollTimeoutSeconds(logMode), job.Status, job.UpdatedAt)
			requestID, err = waitClient.Request(pollCtx, http.MethodGet, waitPath, nil, &latest)
		} else {
			requestID, err = client.Request(pollCtx, http.MethodGet, jobPollPath(job.ID), nil, &latest)
		}
		if stopPoll != nil {
			stopPoll()
		}
		if useLongPoll && isLongPollUnsupportedError(err) {
			useLongPoll = false
			continue
		}
		if err != nil {
			if isWaitTimeout(signalCtx, cfg.Timeout) {
				if cfg.CloseJob {
					cfg.cancelOnExit(command.Context(), client, job.ID)
				}
				writeGuardDone(cfg.Pipe)
				_ = renderWaitJobResult(command, operationID, requestID, job, cfg.EventsJSON)
				return clioutput.NewError(clioutput.CodeTimeout, "wait timeout; job cancel requested", clioutput.ExitTimeout, false)
			}
			if signalCtx.Err() != nil {
				if cfg.CloseJob {
					cfg.cancelOnExit(command.Context(), client, job.ID)
				}
				writeGuardDone(cfg.Pipe)
				_ = renderWaitJobResult(command, operationID, requestID, job, cfg.EventsJSON)
				return clioutput.NewError(clioutput.CodeExecution, "job cancelled", clioutput.ExitExecution, false)
			}
			if isTransientControlPlaneError(err) {
				now := time.Now()
				if unreachableSince.IsZero() {
					unreachableSince = now
				}
				transientAttempts++
				elapsedUnreachable := now.Sub(unreachableSince)
				if elapsedUnreachable >= unreachableWindow {
					message := fmt.Sprintf("STX control plane unreachable for %s; exiting without cancelling engine job %d: %v", formatCLIDuration(elapsedUnreachable.Round(time.Second)), job.ID, err)
					_ = events.Emit(clioutput.Event{
						Event:       "warning",
						Code:        "control_plane_unreachable",
						OperationID: operationID,
						RequestID:   requestID,
						Level:       "error",
						JobID:       job.ID,
						Message:     message,
					})
					writeGuardDone(cfg.Pipe)
					return clioutput.WrapError(err, clioutput.CodeNetwork, message, clioutput.ExitNetwork, true)
				}
				delay := nextControlPlaneReconnectDelay(transientAttempts)
				var apiErr *cliClient.APIError
				if errors.As(err, &apiErr) && apiErr.RetryAfter != "" {
					delay = max(delay, parseRetryAfterDuration(apiErr.RetryAfter)+time.Duration(rand.IntN(1000))*time.Millisecond)
				}
				delay = min(delay, unreachableWindow-elapsedUnreachable)
				_ = events.Emit(clioutput.Event{
					Event:       "warning",
					Code:        "control_plane_unreachable",
					OperationID: operationID,
					RequestID:   requestID,
					Level:       "warning",
					JobID:       job.ID,
					Message:     fmt.Sprintf("STX control plane transient error (%v); keeping engine job %d running and reconnecting in %s", err, job.ID, delay.Round(time.Millisecond)),
				})
				timer := time.NewTimer(delay)
				select {
				case <-signalCtx.Done():
					timer.Stop()
					if cfg.CloseJob {
						cfg.cancelOnExit(command.Context(), client, job.ID)
					}
					writeGuardDone(cfg.Pipe)
					_ = renderWaitJobResult(command, operationID, requestID, job, cfg.EventsJSON)
					if isWaitTimeout(signalCtx, cfg.Timeout) {
						return clioutput.NewError(clioutput.CodeTimeout, "wait timeout; job cancel requested", clioutput.ExitTimeout, false)
					}
					return clioutput.NewError(clioutput.CodeExecution, "job cancelled", clioutput.ExitExecution, false)
				case <-timer.C:
					continue
				}
			}
			writeGuardDone(cfg.Pipe)
			return err
		}
		unreachableSince = time.Time{}
		transientAttempts = 0
		if latest.ID == 0 {
			latest.ID = job.ID
		}
		emitJobStatusEvent(events, operationID, requestID, job, latest)
		job = latest

		if logMode == cliLogModeStream {
			_ = followJobLogsOnce(signalCtx, client, events, operationID, job.ID, logState)
		}
		lastMetricsAt, lastMetricsBlock = maybeEmitJobMetricsLog(events, operationID, requestID, job, lastMetricsAt, lastMetricsBlock, false)

		status := strings.ToLower(strings.TrimSpace(job.Status))
		stale := strings.EqualFold(strings.TrimSpace(job.SyncState), "stale")
		if !stale {
			observationWarned = false
		}
		if !isSyncJobTerminal(status) && staleObservationExceeded(job, observationLimit, &staleSince) && !observationWarned {
			level, action := "warning", "continuing to wait"
			if cfg.ObservationTimeout > 0 {
				level, action = "error", "exiting without cancelling the job"
			}
			message := fmt.Sprintf("engine observation stale for at least %s while job %d status is %s, %s", formatCLIDuration(observationLimit), job.ID, status, action)
			_ = events.Emit(clioutput.Event{
				Event:       "job_observation_lost",
				OperationID: operationID,
				RequestID:   requestID,
				Level:       level,
				JobID:       job.ID,
				Status:      status,
				SyncState:   strings.TrimSpace(job.SyncState),
				SyncLagMs:   job.SyncLagMs,
				Message:     message,
			})
			if cfg.ObservationTimeout > 0 {
				writeGuardDone(cfg.Pipe)
				_ = renderWaitJobResult(command, operationID, requestID, job, cfg.EventsJSON)
				return clioutput.NewError(clioutput.CodeTimeout, message, clioutput.ExitTimeout, true)
			}
			observationWarned = true
		}
		if streaming && status == "running" && !stale {
			if logMode == cliLogModeStream {
				drainJobLogs(signalCtx, client, events, operationID, job.ID, logState, maxDrainJobLogAttempts)
			}
			lastMetricsAt, lastMetricsBlock = maybeEmitJobMetricsLog(events, operationID, requestID, job, lastMetricsAt, lastMetricsBlock, false)
			writeGuardDone(cfg.Pipe)
			if err := renderWaitJobResult(command, operationID, requestID, job, cfg.EventsJSON); err != nil {
				return err
			}
			return nil
		}
		if isSyncJobTerminal(status) {
			writeGuardDone(cfg.Pipe)
			switch logMode {
			case cliLogModeStream:
				drainJobLogs(signalCtx, client, events, operationID, job.ID, logState, maxDrainJobLogAttempts)
			case cliLogModeOnFailure:
				if status == "failed" {
					_ = pullFailureTailLogs(signalCtx, client, events, operationID, job.ID)
				}
			}
			_, lastMetricsBlock = maybeEmitJobMetricsLog(events, operationID, requestID, job, lastMetricsAt, lastMetricsBlock, true)
			if err := renderWaitJobResult(command, operationID, requestID, job, cfg.EventsJSON); err != nil {
				return err
			}
			if status == "success" || isPreviewTruncatedSuccess(operationID, status, job) {
				return nil
			}
			message := strings.TrimSpace(job.ErrorMessage)
			if message == "" {
				message = "job ended with status " + status
			}
			return clioutput.NewError(clioutput.CodeExecution, message, clioutput.ExitExecution, false)
		}

		if useLongPoll {
			continue
		}

		timer := time.NewTimer(nextJobWaitPollDelay(time.Since(waitStartedAt)))
		select {
		case <-signalCtx.Done():
			timer.Stop()
			if cfg.CloseJob {
				cfg.cancelOnExit(command.Context(), client, job.ID)
			}
			writeGuardDone(cfg.Pipe)
			_ = renderWaitJobResult(command, operationID, requestID, job, cfg.EventsJSON)
			if isWaitTimeout(signalCtx, cfg.Timeout) {
				return clioutput.NewError(clioutput.CodeTimeout, "wait timeout; job cancel requested", clioutput.ExitTimeout, false)
			}
			return clioutput.NewError(clioutput.CodeExecution, "job cancelled", clioutput.ExitExecution, false)
		case <-timer.C:
		}
	}
}

func emitJobStatusEvent(writer *clioutput.EventWriter, operationID, requestID string, previous, latest syncJobWaitResult) {
	if writer == nil {
		return
	}
	status := strings.TrimSpace(latest.Status)
	syncState := strings.TrimSpace(latest.SyncState)
	if status == strings.TrimSpace(previous.Status) && syncState == strings.TrimSpace(previous.SyncState) {
		return
	}
	_ = writer.Emit(clioutput.Event{
		Event:       "job_status",
		OperationID: operationID,
		RequestID:   requestID,
		Level:       "info",
		JobID:       latest.ID,
		Status:      status,
		SyncState:   syncState,
		SyncLagMs:   latest.SyncLagMs,
		Message:     status,
	})
}

func (cfg syncJobWaitConfig) cancelOnExit(ctx context.Context, client *cliClient.Client, jobID uint) {
	var err error
	if cfg.Pipe != nil && cfg.Guard.ExternalRef != "" && cfg.Guard.AttachGeneration > 0 {
		err = cfg.Guard.cancel(ctx, client)
	} else {
		err = cancelSyncJob(ctx, client, jobID)
	}
	if err != nil && cfg.Pipe != nil && !isIgnorableGuardCancelError(err) {
		_ = cfg.Pipe.Close()
	}
}

func cancelSyncJob(ctx context.Context, client *cliClient.Client, jobID uint) error {
	if client == nil || jobID == 0 {
		return nil
	}
	headers := map[string]string{
		"Idempotency-Key": "cli-wait-cancel-" + time.Now().UTC().Format("20060102150405.000000000"),
		"X-STX-Confirm":   "true",
	}
	var data any
	_, err := client.RequestWithHeaders(ctx, http.MethodPost, jobPath(jobID)+"/cancel", map[string]any{"stop_with_savepoint": false}, headers, &data)
	return err
}

func jobPath(id uint) string {
	return "/api/v1/sync/jobs/" + itoaUint(id)
}

func jobPollPath(id uint) string {
	return jobPath(id) + "?watch=0"
}

func jobWaitLongPollPath(id uint, timeoutSeconds int, sinceStatus, sinceUpdatedAt string) string {
	params := url.Values{}
	if timeoutSeconds > 0 {
		params.Set("timeout", strconv.Itoa(timeoutSeconds))
	}
	if status := strings.TrimSpace(sinceStatus); status != "" {
		params.Set("since_status", status)
	}
	if updatedAt := strings.TrimSpace(sinceUpdatedAt); updatedAt != "" {
		params.Set("since_updated_at", updatedAt)
	}
	return jobPath(id) + "/wait?" + params.Encode()
}

func jobLogsPath(id uint, offset string, limitBytes int) string {
	path := "/api/v1/sync/jobs/" + itoaUint(id) + "/logs?limit_bytes=" + itoaUint(uint(limitBytes))
	offset = strings.TrimSpace(offset)
	if offset != "" {
		path += "&offset=" + url.QueryEscape(offset)
	}
	return path
}

func isPreviewTruncatedSuccess(operationID, status string, job syncJobWaitResult) bool {
	if status != "canceled" && status != "cancelled" {
		return false
	}
	isPreview := operationID == "sync.task.preview" || strings.EqualFold(strings.TrimSpace(job.RunType), "preview")
	if !isPreview || job.ResultPreview == nil {
		return false
	}
	truncated, ok := job.ResultPreview["preview_truncated"].(bool)
	return ok && truncated
}

func isSyncJobTerminal(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success", "failed", "canceled", "cancelled", "savepoint_done", "ended_unknown":
		return true
	default:
		return false
	}
}

func isWaitTimeout(ctx context.Context, timeout time.Duration) bool {
	if timeout <= 0 || ctx == nil {
		return false
	}
	return ctx.Err() == context.DeadlineExceeded
}

func staleObservationExceeded(job syncJobWaitResult, limit time.Duration, staleSince *time.Time) bool {
	if limit <= 0 {
		if staleSince != nil {
			*staleSince = time.Time{}
		}
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(job.SyncState), "stale") {
		if staleSince != nil {
			*staleSince = time.Time{}
		}
		return false
	}
	if job.SyncLagMs != nil && *job.SyncLagMs >= limit.Milliseconds() {
		return true
	}
	if staleSince == nil {
		return false
	}
	if staleSince.IsZero() {
		*staleSince = time.Now()
		return false
	}
	return time.Since(*staleSince) >= limit
}

func formatCLIDuration(value time.Duration) string {
	if value <= 0 {
		return "0s"
	}
	return value.String()
}

func loadTaskMode(ctx context.Context, client *cliClient.Client, taskID uint) string {
	if client == nil || taskID == 0 {
		return ""
	}
	var task struct {
		Mode string `json:"mode"`
	}
	_, err := client.Request(ctx, http.MethodGet, "/api/v1/sync/tasks/"+itoaUint(taskID), nil, &task)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(task.Mode))
}

func itoaUint(value uint) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 20)
	for value > 0 {
		digits = append(digits, byte('0'+value%10))
		value /= 10
	}
	for i, j := 0, len(digits)-1; i < j; i, j = i+1, j-1 {
		digits[i], digits[j] = digits[j], digits[i]
	}
	return string(digits)
}

func maybeEmitJobMetricsLog(events *clioutput.EventWriter, operationID, requestID string, job syncJobWaitResult, lastEmit time.Time, lastBlock string, force bool) (time.Time, string) {
	if events == nil || job.ID == 0 {
		return lastEmit, lastBlock
	}
	now := time.Now()
	if !force && !lastEmit.IsZero() && now.Sub(lastEmit) < jobMetricsLogInterval {
		return lastEmit, lastBlock
	}
	block := formatCLIJobMetricsBlock(job.ResultPreview, now, force || isSyncJobTerminal(strings.ToLower(strings.TrimSpace(job.Status))))
	if strings.TrimSpace(block) == "" {
		return lastEmit, lastBlock
	}
	if jobMetricsFingerprint(block) == jobMetricsFingerprint(lastBlock) {
		return lastEmit, lastBlock
	}
	emitNormalizedLogChunk(events, operationID, requestID, job.ID, "", block)
	_ = events.Emit(clioutput.Event{
		Event:       "job_metrics",
		OperationID: operationID,
		RequestID:   requestID,
		Level:       "info",
		JobID:       job.ID,
		Status:      strings.TrimSpace(job.Status),
		Message:     "metrics snapshot",
	})
	return now, block
}

func jobMetricsFingerprint(block string) string {
	var builder strings.Builder
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "time:") {
			continue
		}
		builder.WriteString(trimmed)
		builder.WriteByte('\n')
	}
	return builder.String()
}

func formatCLIJobMetricsBlock(preview map[string]interface{}, at time.Time, final bool) string {
	if preview == nil {
		return ""
	}
	if raw, ok := preview["stx_metrics_log"].(string); ok {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" {
			for _, marker := range []string{"========== STX metrics", "---------- STX metrics"} {
				if idx := strings.LastIndex(trimmed, marker); idx >= 0 {
					return strings.TrimSpace(trimmed[idx:])
				}
			}
			return trimmed
		}
	}
	metrics, _ := preview["metrics"].(map[string]interface{})
	if len(metrics) == 0 {
		return ""
	}
	title := "STX metrics snapshot"
	if final {
		title = "STX metrics final"
	}
	read := cliMetricString(metrics, "SourceReceivedCount")
	write := cliMetricString(metrics, "SinkWriteCount")
	if write == "-" {
		write = cliMetricString(metrics, "SinkCommittedCount")
	}
	lines := []string{
		"",
		"========== " + title + " ==========",
		fmt.Sprintf("%-22s %s", "time:", at.UTC().Format(time.RFC3339)),
		fmt.Sprintf("%-22s %s", "read_count:", read),
		fmt.Sprintf("%-22s %s", "write_count:", write),
		fmt.Sprintf("%-22s %s", "read_qps:", cliMetricString(metrics, "SourceReceivedQPS")),
		fmt.Sprintf("%-22s %s", "write_qps:", cliMetricString(metrics, "SinkWriteQPS")),
		"==============================================",
		"",
	}
	return strings.Join(lines, "\n")
}

func cliMetricString(metrics map[string]interface{}, key string) string {
	if metrics == nil {
		return "-"
	}
	raw, ok := metrics[key]
	if !ok || raw == nil {
		return "-"
	}
	switch typed := raw.(type) {
	case float64:
		if typed == float64(int64(typed)) {
			return fmt.Sprintf("%d", int64(typed))
		}
		return fmt.Sprintf("%.3f", typed)
	case float32:
		return fmt.Sprintf("%.3f", typed)
	case int:
		return fmt.Sprintf("%d", typed)
	case int64:
		return fmt.Sprintf("%d", typed)
	case string:
		if strings.TrimSpace(typed) == "" {
			return "-"
		}
		return strings.TrimSpace(typed)
	default:
		text := strings.TrimSpace(fmt.Sprintf("%v", raw))
		if text == "" || text == "<nil>" {
			return "-"
		}
		return text
	}
}
