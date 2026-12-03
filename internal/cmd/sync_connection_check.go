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

const (
	syncConnectionTestStartOperation  = "sync.task.connection-test.start"
	syncConnectionTestLegacyOperation = "sync.task.test-connections"
)

var syncConnectionTestPollInterval = time.Second

type syncConnectionTestNode struct {
	NodeID        string `json:"node_id"`
	ConnectorType string `json:"connector_type"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	TableTotal    int    `json:"table_total,omitempty"`
	TableChecked  int    `json:"table_checked,omitempty"`
	TableVerified int    `json:"table_verified,omitempty"`
	DurationMs    int64  `json:"duration_ms,omitempty"`
}

type syncConnectionTestSnapshot struct {
	TestID      string                   `json:"test_id"`
	ExecutionID string                   `json:"execution_id,omitempty"`
	Status      string                   `json:"status"`
	Nodes       []syncConnectionTestNode `json:"nodes"`
	Result      any                      `json:"result,omitempty"`
	Error       string                   `json:"error,omitempty"`
}

func (s syncConnectionTestSnapshot) terminal() bool {
	return s.Status == "succeeded" || s.Status == "failed" || s.Status == "cancelled"
}

func runSyncConnectionTest(command *cobra.Command, client *cliClient.Client, events *clioutput.EventWriter, taskID uint, body any) error {
	ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := checkSpecialOperation(command, client, syncConnectionTestStartOperation); err != nil {
		var cliErr *clioutput.CLIError
		if !errors.As(err, &cliErr) || cliErr.Code != clioutput.CodeNotFound {
			return err
		}
		var data any
		requestID, legacyErr := client.Request(command.Context(), http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/test-connections", taskID), body, &data)
		if legacyErr != nil {
			return legacyErr
		}
		return renderCommandResultWithRequestID(command, syncConnectionTestLegacyOperation, requestID, data)
	}

	var snapshot syncConnectionTestSnapshot
	requestID, err := client.Request(ctx, http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/connection-tests", taskID), body, &snapshot)
	if err != nil {
		return err
	}
	_ = events.Emit(clioutput.Event{
		Event:       "connection_test_started",
		OperationID: syncConnectionTestStartOperation,
		RequestID:   requestID,
		ExecutionID: snapshot.ExecutionID,
		Level:       "info",
		Status:      snapshot.Status,
		Message:     "connection test " + snapshot.TestID + " started",
	})
	reported := map[string]string{}
	started := time.Now()
	for {
		emitSyncConnectionTestProgress(events, snapshot, reported, started)
		if snapshot.terminal() {
			return finishSyncConnectionTest(command, requestID, snapshot)
		}
		select {
		case <-ctx.Done():
			cancelSyncConnectionTest(client, snapshot.TestID)
			return clioutput.NewError(clioutput.CodeConflict, "connection test cancelled: "+snapshot.TestID, clioutput.ExitConflict, false)
		case <-time.After(syncConnectionTestPollInterval):
		}
		next := syncConnectionTestSnapshot{}
		if _, err := client.Request(ctx, http.MethodGet, "/api/v1/sync/connection-tests/"+url.PathEscape(snapshot.TestID), nil, &next); err != nil {
			if ctx.Err() != nil {
				cancelSyncConnectionTest(client, snapshot.TestID)
			}
			return err
		}
		snapshot = next
	}
}

func emitSyncConnectionTestProgress(events *clioutput.EventWriter, snapshot syncConnectionTestSnapshot, reported map[string]string, started time.Time) {
	for _, node := range snapshot.Nodes {
		message := node.ConnectorType + " " + node.Status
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
		if reported[node.NodeID] == message {
			continue
		}
		reported[node.NodeID] = message
		elapsed := int(time.Since(started).Seconds())
		_ = events.Emit(clioutput.Event{
			Event:       "connection_test_progress",
			OperationID: syncConnectionTestStartOperation,
			Level:       "info",
			Status:      node.Status,
			Progress:    &elapsed,
			Message:     message,
		})
	}
}

func finishSyncConnectionTest(command *cobra.Command, requestID string, snapshot syncConnectionTestSnapshot) error {
	switch {
	case snapshot.Status == "cancelled":
		return &clioutput.CLIError{Code: clioutput.CodeConflict, Message: "connection test cancelled: " + snapshot.TestID, ExitCode: clioutput.ExitConflict, RequestID: requestID}
	case snapshot.Result == nil:
		message := snapshot.Error
		if message == "" {
			message = "connection test failed without a result"
		}
		return &clioutput.CLIError{Code: clioutput.CodeServer, Message: message, ExitCode: clioutput.ExitServer, RequestID: requestID}
	}
	return renderCommandResultWithRequestID(command, syncConnectionTestStartOperation, requestID, snapshot.Result)
}

func cancelSyncConnectionTest(client *cliClient.Client, testID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = client.Request(ctx, http.MethodPost, "/api/v1/sync/connection-tests/"+url.PathEscape(testID)+"/cancel", map[string]any{}, nil)
}
