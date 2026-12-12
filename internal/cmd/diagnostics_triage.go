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
	"fmt"
	"io"
	"net/http"
	"strings"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

type diagnosticsTriageCLICluster struct {
	Name           string `json:"name"`
	Status         string `json:"status"`
	HealthStatus   string `json:"health_status"`
	DeploymentMode string `json:"deployment_mode"`
	InfraType      string `json:"infra_type"`
	TotalNodes     int    `json:"total_nodes"`
	OnlineNodes    int    `json:"online_nodes"`
	RunningNodes   int    `json:"running_nodes"`
}

type diagnosticsTriageCLIAlert struct {
	Name     string `json:"name"`
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
}

type diagnosticsTriageCLIEvent struct {
	EventType string `json:"event_type"`
	Role      string `json:"role"`
	CreatedAt string `json:"created_at"`
}

type diagnosticsTriageCLIError struct {
	ID              uint   `json:"id"`
	Title           string `json:"title"`
	ExceptionClass  string `json:"exception_class"`
	OccurrenceCount int64  `json:"occurrence_count"`
}

type diagnosticsTriageCLISnapshot struct {
	Cluster diagnosticsTriageCLICluster `json:"cluster"`
	Nodes   []struct {
		HostName string `json:"host_name"`
		Role     string `json:"role"`
		Status   string `json:"status"`
		IsOnline bool   `json:"is_online"`
		Restarts int32  `json:"restarts"`
	} `json:"nodes"`
	Alerts struct {
		Firing int                         `json:"firing"`
		Items  []diagnosticsTriageCLIAlert `json:"items"`
	} `json:"alerts"`
	Events      []diagnosticsTriageCLIEvent `json:"events"`
	ErrorGroups []diagnosticsTriageCLIError `json:"error_groups"`
	Jobs        struct {
		Running int `json:"running"`
		Failed  int `json:"failed"`
	} `json:"jobs"`
	Resources struct {
		PrometheusAvailable bool   `json:"prometheus_available"`
		DegradedReason      string `json:"degraded_reason"`
		Signals             []struct {
			Title     string  `json:"title"`
			Status    string  `json:"status"`
			MaxValue  float64 `json:"max_value"`
			LastValue float64 `json:"last_value"`
			Instance  string  `json:"instance"`
		} `json:"signals"`
	} `json:"resources"`
	Degraded bool     `json:"degraded"`
	Notes    []string `json:"notes"`
}

func newDiagnosticsTriageCommand(storeProvider authStoreProvider) *cobra.Command {
	return newDiagnosticsTriageCommandWithUse(storeProvider, "triage <cluster-id>", "Get a compact cluster troubleshooting snapshot")
}

func newClusterTriageCommand(storeProvider authStoreProvider) *cobra.Command {
	return newDiagnosticsTriageCommandWithUse(storeProvider, "triage <cluster-id>", "Get a compact cluster troubleshooting snapshot")
}

func newDiagnosticsTriageCommandWithUse(storeProvider authStoreProvider, use, short string) *cobra.Command {
	var namespace string
	command := &cobra.Command{
		Use:     use,
		Short:   short,
		Example: "stx diagnostics triage 6",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			clusterID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			var data diagnosticsTriageCLISnapshot
			requestID, err := client.Request(command.Context(), http.MethodGet, fmt.Sprintf("/api/v1/diagnostics/triage/%d", clusterID), nil, &data)
			if err != nil {
				return err
			}
			options, err := clioutput.OptionsFromCommand(command)
			if err != nil {
				return err
			}
			if !explicitStructuredOutputRequested(command) || options.Format == clioutput.FormatRaw || options.Format == clioutput.FormatTable {
				return writeDiagnosticsTriageText(command.OutOrStdout(), &data)
			}
			return renderWriteResult(command, "diagnostics.triage.read", requestID, data, "")
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	return command
}

func writeDiagnosticsTriageText(writer io.Writer, data *diagnosticsTriageCLISnapshot) error {
	if data == nil {
		return nil
	}
	clusterMode := sanitizeTerminalRawText(firstNonEmptyCLIString(data.Cluster.DeploymentMode, data.Cluster.InfraType, "unknown"))
	if _, err := fmt.Fprintf(writer, "CLUSTER  %s (%s · %s · %d/%d nodes)\n", sanitizeTerminalRawText(data.Cluster.Name), clusterMode, sanitizeTerminalRawText(data.Cluster.Status), data.Cluster.OnlineNodes, data.Cluster.TotalNodes); err != nil {
		return err
	}
	offline := []string{}
	totalRestarts := int32(0)
	for _, node := range data.Nodes {
		totalRestarts += node.Restarts
		if !node.IsOnline || (node.Status != "running" && node.Status != "") {
			offline = append(offline, fmt.Sprintf("%s(%s/%s, restarts=%d)", sanitizeTerminalRawText(firstNonEmptyCLIString(node.HostName, "unknown")), sanitizeTerminalRawText(node.Role), sanitizeTerminalRawText(node.Status), node.Restarts))
		}
	}
	if len(offline) > 0 {
		if _, err := fmt.Fprintf(writer, "NODES    attention: %s\n", strings.Join(offline, ", ")); err != nil {
			return err
		}
	} else if len(data.Nodes) > 0 {
		if _, err := fmt.Fprintln(writer, "NODES    all registered nodes online"); err != nil {
			return err
		}
	}
	if data.Alerts.Firing == 0 {
		if _, err := fmt.Fprintln(writer, "ALERTS   none firing"); err != nil {
			return err
		}
	} else {
		first := ""
		if len(data.Alerts.Items) > 0 {
			first = ": " + sanitizeTerminalRawText(firstNonEmptyCLIString(data.Alerts.Items[0].Name, data.Alerts.Items[0].Summary))
		}
		if _, err := fmt.Fprintf(writer, "ALERTS   %d firing%s\n", data.Alerts.Firing, first); err != nil {
			return err
		}
	}
	restartNote := ""
	if totalRestarts > 0 {
		restartNote = fmt.Sprintf(" · pod/container restarts=%d", totalRestarts)
	}
	if len(data.Events) == 0 {
		if totalRestarts > 0 {
			if _, err := fmt.Fprintf(writer, "EVENTS   no process events in last 1h%s\n", restartNote); err != nil {
				return err
			}
		} else if _, err := fmt.Fprintln(writer, "EVENTS   no restart or exit events in last 1h"); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintf(writer, "EVENTS   %d recent restart/exit events; latest: %s %s%s\n", len(data.Events), sanitizeTerminalRawText(data.Events[0].EventType), sanitizeTerminalRawText(data.Events[0].Role), restartNote); err != nil {
			return err
		}
	}
	if len(data.ErrorGroups) == 0 {
		if _, err := fmt.Fprintln(writer, "ERRORS   no active grouped errors"); err != nil {
			return err
		}
	} else {
		parts := make([]string, 0, len(data.ErrorGroups))
		for _, item := range data.ErrorGroups {
			label := sanitizeTerminalRawText(firstNonEmptyCLIString(item.ExceptionClass, item.Title, "error"))
			parts = append(parts, fmt.Sprintf("#%d %s (%dx)", item.ID, label, item.OccurrenceCount))
		}
		if _, err := fmt.Fprintf(writer, "ERRORS   %s\n", strings.Join(parts, " · ")); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(writer, "JOBS     %d running · %d failed in last 24h\n", data.Jobs.Running, data.Jobs.Failed); err != nil {
		return err
	}
	if !data.Resources.PrometheusAvailable {
		if _, err := fmt.Fprintf(writer, "METRICS  degraded: %s\n", sanitizeTerminalRawText(firstNonEmptyCLIString(data.Resources.DegradedReason, "prometheus unavailable"))); err != nil {
			return err
		}
	} else {
		for _, signal := range data.Resources.Signals {
			if _, err := fmt.Fprintf(writer, "METRICS  %s %s last=%.2f max=%.2f instance=%s\n", sanitizeTerminalRawText(signal.Title), sanitizeTerminalRawText(signal.Status), signal.LastValue, signal.MaxValue, sanitizeTerminalRawText(signal.Instance)); err != nil {
				return err
			}
		}
	}
	if data.Degraded && len(data.Notes) > 0 {
		sanitizedNotes := make([]string, 0, len(data.Notes))
		for _, note := range data.Notes {
			sanitizedNotes = append(sanitizedNotes, sanitizeTerminalRawText(note))
		}
		if _, err := fmt.Fprintf(writer, "NOTES    %s\n", strings.Join(sanitizedNotes, " · ")); err != nil {
			return err
		}
	}
	return nil
}
