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
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

type syncAnalysisSpec struct {
	label           string
	startOperation  string
	legacyOperation string
	startPath       string
	legacyPath      string
	result          func(syncAnalysisSnapshot) any
}

func syncConnectionTestSpec(taskID uint) syncAnalysisSpec {
	return syncAnalysisSpec{
		label:           "connection test",
		startOperation:  "sync.task.connection-test.start",
		legacyOperation: "sync.task.test-connections",
		startPath:       fmt.Sprintf("/api/v1/sync/tasks/%d/connection-tests", taskID),
		legacyPath:      fmt.Sprintf("/api/v1/sync/tasks/%d/test-connections", taskID),
		result:          func(snapshot syncAnalysisSnapshot) any { return snapshot.Result },
	}
}

func syncDAGAnalysisSpec(taskID uint) syncAnalysisSpec {
	return syncAnalysisSpec{
		label:           "dag analysis",
		startOperation:  "sync.task.dag-analysis.start",
		legacyOperation: "sync.task.dag",
		startPath:       fmt.Sprintf("/api/v1/sync/tasks/%d/dag-analyses", taskID),
		legacyPath:      fmt.Sprintf("/api/v1/sync/tasks/%d/dag", taskID),
		result:          func(snapshot syncAnalysisSnapshot) any { return snapshot.DAG },
	}
}

func syncSinkSaveModeAnalysisSpec(taskID uint) syncAnalysisSpec {
	return syncAnalysisSpec{
		label:           "save mode preview",
		startOperation:  "sync.task.sink-savemode-analysis.start",
		legacyOperation: "sync.task.preview-savemode",
		startPath:       fmt.Sprintf("/api/v1/sync/tasks/%d/sink-savemode-analyses", taskID),
		legacyPath:      fmt.Sprintf("/api/v1/sync/tasks/%d/preview/sink-savemode", taskID),
		result:          func(snapshot syncAnalysisSnapshot) any { return snapshot.SaveModePreview },
	}
}

var syncConnectionTestPollInterval = time.Second

type syncConnectionTestNode struct {
	NodeID        string `json:"node_id"`
	Kind          string `json:"kind"`
	ConnectorType string `json:"connector_type"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	TableTotal    int    `json:"table_total,omitempty"`
	TableChecked  int    `json:"table_checked,omitempty"`
	TableVerified int    `json:"table_verified,omitempty"`
	DurationMs    int64  `json:"duration_ms,omitempty"`
}

type syncAnalysisSnapshot struct {
	AnalysisID      string                   `json:"analysis_id"`
	ExecutionID     string                   `json:"execution_id,omitempty"`
	Status          string                   `json:"status"`
	Nodes           []syncConnectionTestNode `json:"nodes"`
	Result          any                      `json:"result,omitempty"`
	DAG             any                      `json:"dag,omitempty"`
	SaveModePreview any                      `json:"save_mode_preview,omitempty"`
	Error           string                   `json:"error,omitempty"`
}

func (s syncAnalysisSnapshot) terminal() bool {
	return s.Status == "succeeded" || s.Status == "failed" || s.Status == "cancelled"
}

func runSyncConnectionTest(command *cobra.Command, client *cliClient.Client, events *clioutput.EventWriter, taskID uint, body any) error {
	return runSyncAnalysis(command, client, events, syncConnectionTestSpec(taskID), body)
}

func runSyncAnalysis(command *cobra.Command, client *cliClient.Client, events *clioutput.EventWriter, spec syncAnalysisSpec, body any) error {
	ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := checkSpecialOperation(command, client, spec.startOperation); err != nil {
		var cliErr *clioutput.CLIError
		if !errors.As(err, &cliErr) || cliErr.Code != clioutput.CodeNotFound {
			return err
		}
		var data any
		requestID, legacyErr := client.Request(command.Context(), http.MethodPost, spec.legacyPath, body, &data)
		if legacyErr != nil {
			return legacyErr
		}
		return renderCommandResultWithRequestID(command, spec.legacyOperation, requestID, data)
	}

	var snapshot syncAnalysisSnapshot
	requestID, err := client.Request(ctx, http.MethodPost, spec.startPath, body, &snapshot)
	if err != nil {
		return err
	}
	_ = events.Emit(clioutput.Event{
		Event:       "analysis_started",
		OperationID: spec.startOperation,
		RequestID:   requestID,
		ExecutionID: snapshot.ExecutionID,
		Level:       "info",
		Status:      snapshot.Status,
		Message:     spec.label + " " + snapshot.AnalysisID + " started",
	})
	reported := map[string]string{}
	started := time.Now()
	for {
		emitSyncAnalysisProgress(events, spec, snapshot, reported, started)
		if snapshot.terminal() {
			return finishSyncAnalysis(command, spec, requestID, snapshot)
		}
		select {
		case <-ctx.Done():
			cancelSyncAnalysis(client, snapshot.AnalysisID)
			return clioutput.NewError(clioutput.CodeConflict, spec.label+" cancelled: "+snapshot.AnalysisID, clioutput.ExitConflict, false)
		case <-time.After(syncConnectionTestPollInterval):
		}
		next := syncAnalysisSnapshot{}
		if _, err := client.Request(ctx, http.MethodGet, "/api/v1/sync/analyses/"+url.PathEscape(snapshot.AnalysisID), nil, &next); err != nil {
			if ctx.Err() != nil {
				cancelSyncAnalysis(client, snapshot.AnalysisID)
			}
			return err
		}
		snapshot = next
	}
}

func emitSyncAnalysisProgress(events *clioutput.EventWriter, spec syncAnalysisSpec, snapshot syncAnalysisSnapshot, reported map[string]string, started time.Time) {
	for _, node := range snapshot.Nodes {
		message := node.ConnectorType + " " + node.Status
		if node.Kind == "savemode" {
			message = node.ConnectorType + " SaveMode " + node.Status
		}
		if node.TableTotal > 0 {
			checked := node.TableChecked
			if node.TableVerified > checked {
				checked = node.TableVerified
			}
			message += fmt.Sprintf(" %d/%d tables", checked, node.TableTotal)
		}
		if node.DurationMs > 0 {
			message += fmt.Sprintf(" %.1fs", float64(node.DurationMs)/1000)
		}
		key := node.Kind + "/" + node.NodeID
		if reported[key] == message {
			continue
		}
		reported[key] = message
		elapsed := int(time.Since(started).Seconds())
		_ = events.Emit(clioutput.Event{
			Event:       "analysis_progress",
			OperationID: spec.startOperation,
			Level:       "info",
			Status:      node.Status,
			Progress:    &elapsed,
			Message:     message,
		})
	}
}

func finishSyncAnalysis(command *cobra.Command, spec syncAnalysisSpec, requestID string, snapshot syncAnalysisSnapshot) error {
	result := spec.result(snapshot)
	switch {
	case snapshot.Status == "cancelled":
		return &clioutput.CLIError{Code: clioutput.CodeConflict, Message: spec.label + " cancelled: " + snapshot.AnalysisID, ExitCode: clioutput.ExitConflict, RequestID: requestID}
	case result == nil:
		message := snapshot.Error
		if message == "" {
			message = spec.label + " failed without a result"
		}
		return &clioutput.CLIError{Code: clioutput.CodeServer, Message: message, ExitCode: clioutput.ExitServer, RequestID: requestID}
	}
	return renderCommandResultWithRequestID(command, spec.startOperation, requestID, result)
}

func cancelSyncAnalysis(client *cliClient.Client, analysisID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = client.Request(ctx, http.MethodPost, "/api/v1/sync/analyses/"+url.PathEscape(analysisID)+"/cancel", map[string]any{}, nil)
}
