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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

type diagnosticResourceCollectedResult struct {
	Path   string `json:"path"`
	Result any    `json:"result"`
}

const maxDiagnosticCLIArtifactBytes = 1 << 20

type diagnosticArtifactListItem struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
}

func diagnosticResourceConfirmationRequired(code string, body map[string]any) bool {
	switch strings.TrimSpace(code) {
	case "error_context", "process_events", "alert_snapshot", "config_snapshot", "log_sample", "gc_stat", "vm_info":
		return false
	case "thread_cpu":
		return cliBoolValue(body["with_thread_dump"])
	default:
		return true
	}
}

func diagnosticResourceImpact(code string, confirmationRequired bool) string {
	if confirmationRequired {
		return "线程 CPU 关联栈或线程快照会执行 jcmd/jstack，JVM Dump 可能暂停目标 JVM；请确认业务低峰期执行。"
	}
	return "只读诊断资源会读取集群、JVM、配置或日志信息，不修改 SeaTunnel 运行状态。"
}

func cliBoolValue(value any) bool {
	switch item := value.(type) {
	case bool:
		return item
	case string:
		parsed, _ := strconv.ParseBool(strings.TrimSpace(item))
		return parsed
	case json.Number:
		parsed, _ := strconv.ParseBool(item.String())
		return parsed
	default:
		return false
	}
}

func waitForDiagnosticResourceResults(command *cobra.Command, client *cliClient.Client, executionID, code string, initialData any, timeout time.Duration) ([]diagnosticResourceCollectedResult, string, error) {
	ctx, cancel := context.WithTimeout(command.Context(), timeout)
	defer cancel()
	taskID := diagnosticTaskIDFromValue(initialData)
	events := clioutput.NewEventWriter(command.ErrOrStderr())
	lastStatus := ""
	lastProgress := -1
	var execution cliClient.ExecutionData
	requestID := ""
	for {
		currentRequestID, data, err := client.WaitExecution(ctx, executionID, executionWaitChunkSeconds)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				hint := "stx execution wait " + executionID
				if taskID != "" {
					hint = "stx diagnostics task get " + taskID
				}
				return nil, requestID, clioutput.WrapError(err, clioutput.CodeTimeout, fmt.Sprintf("timed out waiting for %s; check status with: %s", code, hint), clioutput.ExitTimeout, true)
			}
			return nil, requestID, err
		}
		requestID = currentRequestID
		execution = data.Execution
		if execution.Status != lastStatus || execution.Progress != lastProgress {
			progress := execution.Progress
			if err := events.Emit(clioutput.Event{
				Event:       "execution_progress",
				OperationID: "diagnostics.resource.run",
				RequestID:   requestID,
				ExecutionID: execution.ExecutionID,
				Message:     execution.Status,
				Progress:    &progress,
			}); err != nil {
				return nil, requestID, clioutput.WrapError(err, clioutput.CodeServer, "write execution progress event", clioutput.ExitServer, false)
			}
			lastStatus, lastProgress = execution.Status, execution.Progress
		}
		if executionStatusTerminal(execution.Status) {
			break
		}
	}
	if execution.Status != "succeeded" {
		message := execution.ErrorMessage
		if strings.TrimSpace(message) == "" {
			message = "diagnostic resource execution finished with status " + execution.Status
		}
		return nil, requestID, clioutput.NewError(clioutput.CodeExecution, message, clioutput.ExitExecution, false)
	}
	if taskID == "" {
		taskID = strings.TrimSpace(execution.ModuleRef)
	}
	if taskID == "" {
		return nil, requestID, clioutput.NewError(clioutput.CodeServer, "diagnostic execution did not expose task id", clioutput.ExitServer, false)
	}
	var artifactData struct {
		Items []diagnosticArtifactListItem `json:"items"`
	}
	artifactRequestID, err := client.Request(command.Context(), http.MethodGet, "/api/v1/diagnostics/tasks/"+url.PathEscape(taskID)+"/artifacts", nil, &artifactData)
	if err != nil {
		return nil, artifactRequestID, err
	}
	requestID = artifactRequestID
	results := make([]diagnosticResourceCollectedResult, 0, len(artifactData.Items))
	for _, artifact := range artifactData.Items {
		if !diagnosticArtifactMatchesResource(code, artifact.Path) {
			continue
		}
		if err := validatePreviewableDiagnosticArtifact(taskID, artifact); err != nil {
			return nil, requestID, err
		}
		var content bytes.Buffer
		downloadRequestID, err := client.Download(command.Context(), "/api/v1/diagnostics/tasks/"+url.PathEscape(taskID)+"/files/"+escapeArtifactPath(artifact.Path), &content)
		if err != nil {
			return nil, downloadRequestID, err
		}
		requestID = downloadRequestID
		raw := content.Bytes()
		if len(raw) > maxDiagnosticCLIArtifactBytes {
			return nil, requestID, clioutput.NewError(clioutput.CodeConflict, fmt.Sprintf("artifact %s exceeds 1MiB stdout limit; download with: stx diagnostics task file %s %s --file %s", artifact.Path, taskID, artifact.Path, filepath.Base(artifact.Path)), clioutput.ExitConflict, false)
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			decoded = string(raw)
		}
		results = append(results, diagnosticResourceCollectedResult{Path: artifact.Path, Result: decoded})
	}
	if len(results) == 0 {
		return nil, requestID, clioutput.NewError(clioutput.CodeServer, "diagnostic task completed without matching artifacts", clioutput.ExitServer, false)
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Path < results[j].Path })
	return results, requestID, nil
}

func validatePreviewableDiagnosticArtifact(taskID string, artifact diagnosticArtifactListItem) error {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(artifact.Path)))
	media := strings.ToLower(strings.TrimSpace(artifact.MediaType))
	if ext == ".hprof" || (media == "application/octet-stream" && ext != ".json" && ext != ".log" && ext != ".txt" && ext != ".yaml" && ext != ".yml" && ext != ".properties" && ext != ".html") {
		return clioutput.NewError(clioutput.CodeConflict, fmt.Sprintf("binary artifact %s cannot be printed to stdout; download with: stx diagnostics task file %s %s --file %s", artifact.Path, taskID, artifact.Path, filepath.Base(artifact.Path)), clioutput.ExitConflict, false)
	}
	if artifact.Size > maxDiagnosticCLIArtifactBytes {
		return clioutput.NewError(clioutput.CodeConflict, fmt.Sprintf("artifact %s exceeds 1MiB stdout limit; download with: stx diagnostics task file %s %s --file %s", artifact.Path, taskID, artifact.Path, filepath.Base(artifact.Path)), clioutput.ExitConflict, false)
	}
	return nil
}

func diagnosticTaskIDFromValue(data any) string {
	item, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	return taskIDString(item["id"])
}

func diagnosticArtifactMatchesResource(code, path string) bool {
	normalized := strings.ReplaceAll(strings.TrimSpace(code), "_", "-")
	cleaned := strings.Trim(strings.ToLower(strings.TrimSpace(path)), "/")
	base := cleaned
	if index := strings.LastIndex(cleaned, "/"); index >= 0 {
		base = cleaned[index+1:]
	}
	if strings.HasPrefix(cleaned, "jvm-live/") {
		return strings.HasPrefix(base, normalized+"-")
	}
	fileNames := map[string][]string{
		"error_context":   {"error-context.json"},
		"process_events":  {"process-events.json"},
		"alert_snapshot":  {"alert-snapshot.json"},
		"config_snapshot": {"config"},
		"log_sample":      {"logs/"},
		"thread_dump":     {"thread-dumps/"},
		"jvm_dump":        {"jvm-dumps/"},
	}
	for _, prefix := range fileNames[strings.TrimSpace(code)] {
		if strings.HasPrefix(cleaned, prefix) || strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

func explicitStructuredOutputRequested(command *cobra.Command) bool {
	if command == nil {
		return false
	}
	outputFlag := command.Flag("output")
	formatFlag := command.Flag("format")
	return (outputFlag != nil && outputFlag.Changed) || (formatFlag != nil && formatFlag.Changed)
}

func renderDiagnosticResourceResults(command *cobra.Command, operationID, requestID, code string, results []diagnosticResourceCollectedResult) error {
	options, err := clioutput.OptionsFromCommand(command)
	if err != nil {
		return err
	}
	if !explicitStructuredOutputRequested(command) {
		return writeDiagnosticResourceRaw(command.OutOrStdout(), code, results)
	}
	switch options.Format {
	case clioutput.FormatRaw:
		return writeDiagnosticResourceRaw(command.OutOrStdout(), code, results)
	case clioutput.FormatTable:
		return writeDiagnosticResourceTable(command.OutOrStdout(), code, results)
	default:
		return renderWriteResult(command, operationID, requestID, map[string]any{"results": results}, "")
	}
}

func writeDiagnosticResourceRaw(writer io.Writer, code string, results []diagnosticResourceCollectedResult) error {
	for index, item := range results {
		if len(results) > 1 {
			if index > 0 {
				if _, err := fmt.Fprintln(writer); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(writer, "== %s ==\n", sanitizeTerminalRawText(item.Path)); err != nil {
				return err
			}
		}
		object := diagnosticResultObject(item.Result)
		writeDiagnosticCollectionHeader(writer, code, object)
		if status := diagnosticStringValue(object["status"]); status == "limited" {
			if _, err := fmt.Fprintf(writer, "[restricted] code=%s\nmessage: %s\n", sanitizeTerminalRawText(diagnosticStringValue(object["reason_code"])), sanitizeTerminalRawText(diagnosticStringValue(object["message"]))); err != nil {
				return err
			}
			if code != "thread_cpu" || len(objectRows(object["rows"])) == 0 {
				continue
			}
		} else if status == "failed" {
			if _, err := fmt.Fprintf(writer, "[failed] code=%s\nmessage: %s\n", sanitizeTerminalRawText(diagnosticStringValue(object["reason_code"])), sanitizeTerminalRawText(diagnosticStringValue(object["message"]))); err != nil {
				return err
			}
			continue
		}
		switch code {
		case "thread_cpu":
			if err := writeDiagnosticThreadCPUTable(writer, []diagnosticResourceCollectedResult{item}, true); err != nil {
				return err
			}
		case "gc_stat":
			if raw := diagnosticStringValue(object["raw_output"]); raw != "" {
				if _, err := fmt.Fprintln(writer, strings.TrimSpace(sanitizeTerminalRawText(raw))); err != nil {
					return err
				}
			}
			if err := writeDiagnosticGCSummary(writer, object); err != nil {
				return err
			}
		case "vm_info":
			if err := writeDiagnosticVMInfoRaw(writer, object); err != nil {
				return err
			}
		default:
			if text, ok := item.Result.(string); ok {
				if _, err := fmt.Fprintln(writer, strings.TrimRight(sanitizeTerminalRawText(text), "\n")); err != nil {
					return err
				}
				continue
			}
			encoded, err := json.MarshalIndent(item.Result, "", "  ")
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(writer, sanitizeTerminalRawText(string(encoded))); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeDiagnosticCollectionHeader(writer io.Writer, code string, object map[string]any) {
	status := diagnosticStringValue(object["status"])
	if status == "limited" || status == "failed" {
		return
	}
	target := sanitizeTerminalRawText(diagnosticTargetLabel(object, ""))
	if target == "" {
		return
	}
	pid := numberValue(object["pid"])
	tool := sanitizeTerminalRawText(diagnosticStringValue(object["tool"]))
	pidLabel := ""
	if pid != "" && pid != "0" {
		pidLabel = " (PID " + sanitizeTerminalRawText(pid) + ")"
	}
	switch code {
	case "thread_cpu":
		_, _ = fmt.Fprintf(writer, "[ok] %s%s · window=%ss · sort_by=%s · %s\n", target, pidLabel, decimalValue(object["duration_seconds"]), sanitizeTerminalRawText(firstNonEmptyCLIString(diagnosticStringValue(object["sort_by"]), "cpu_percent")), tool)
	case "gc_stat":
		_, _ = fmt.Fprintf(writer, "[ok] %s%s · jstat -gccause %s %s %s\n", target, pidLabel, sanitizeTerminalRawText(pid), numberValue(object["interval_ms"]), numberValue(object["count"]))
	case "vm_info":
		_, _ = fmt.Fprintf(writer, "[ok] %s%s · %s\n", target, pidLabel, tool)
	}
}

func diagnosticTargetLabel(object map[string]any, fallback string) string {
	target := firstNonEmptyCLIString(diagnosticStringValue(object["pod_name"]), diagnosticStringValue(object["host_name"]))
	if target != "" {
		return target
	}
	if nodeID := numberValue(object["node_id"]); nodeID != "" && nodeID != "0" {
		return "node-" + nodeID
	}
	return fallback
}

func writeDiagnosticResourceTable(writer io.Writer, code string, results []diagnosticResourceCollectedResult) error {
	switch code {
	case "thread_cpu":
		return writeDiagnosticThreadCPUTable(writer, results, true)
	case "gc_stat":
		return writeDiagnosticGCStatTable(writer, results)
	case "vm_info":
		return writeDiagnosticVMInfoTable(writer, results)
	default:
		table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
		if _, err := fmt.Fprintln(table, "PATH\tSTATUS\tPID\tTOOL"); err != nil {
			return err
		}
		for _, item := range results {
			object := diagnosticResultObject(item.Result)
			if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", sanitizeTerminalRawText(item.Path), sanitizeTerminalRawText(diagnosticStringValue(object["status"])), numberValue(object["pid"]), sanitizeTerminalRawText(diagnosticStringValue(object["tool"]))); err != nil {
				return err
			}
		}
		return table.Flush()
	}
}

func writeDiagnosticThreadCPUTable(writer io.Writer, results []diagnosticResourceCollectedResult, includeStacks bool) error {
	multiTarget := len(results) > 1
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	if multiTarget {
		if _, err := fmt.Fprintln(table, "TARGET\tTID\tNID\tCPU%\tCPU_TIME_S\tSTATE\tTHREAD"); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(table, "TID\tNID\tCPU%\tCPU_TIME_S\tSTATE\tTHREAD"); err != nil {
			return err
		}
	}
	type stackRow struct {
		target string
		nid    string
		cpu    string
		stack  string
	}
	stacks := make([]stackRow, 0)
	for _, item := range results {
		object := diagnosticResultObject(item.Result)
		target := sanitizeTerminalRawText(diagnosticTargetLabel(object, item.Path))
		for _, row := range objectRows(object["rows"]) {
			nid := sanitizeTerminalRawText(diagnosticStringValue(row["nid"]))
			cpu := formatPercentValue(row["cpu_percent"])
			if multiTarget {
				if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", target, numberValue(row["tid"]), nid, cpu, decimalValue(row["total_cpu_seconds"]), sanitizeTerminalRawText(diagnosticStringValue(row["state"])), sanitizeTerminalRawText(diagnosticStringValue(row["name"]))); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", numberValue(row["tid"]), nid, cpu, decimalValue(row["total_cpu_seconds"]), sanitizeTerminalRawText(diagnosticStringValue(row["state"])), sanitizeTerminalRawText(diagnosticStringValue(row["name"]))); err != nil {
					return err
				}
			}
			if includeStacks && strings.TrimSpace(diagnosticStringValue(row["stack"])) != "" {
				stacks = append(stacks, stackRow{target: target, nid: nid, cpu: cpu, stack: sanitizeTerminalRawText(diagnosticStringValue(row["stack"]))})
			}
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	for index, item := range stacks {
		if multiTarget && item.target != "" {
			if _, err := fmt.Fprintf(writer, "\n--- Matched Stack for Top #%d (%s · nid=%s, %s CPU) ---\n%s\n", index+1, item.target, item.nid, item.cpu, strings.TrimSpace(item.stack)); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintf(writer, "\n--- Matched Stack for Top #%d (nid=%s, %s CPU) ---\n%s\n", index+1, item.nid, item.cpu, strings.TrimSpace(item.stack)); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeDiagnosticGCStatTable(writer io.Writer, results []diagnosticResourceCollectedResult) error {
	multiTarget := len(results) > 1
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	if multiTarget {
		if _, err := fmt.Fprintln(table, "TARGET\tIDX\tS0\tS1\tE\tO\tM\tYGC\tYGCT\tFGC\tFGCT\tLGCC\tGCC"); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(table, "IDX\tS0\tS1\tE\tO\tM\tYGC\tYGCT\tFGC\tFGCT\tLGCC\tGCC"); err != nil {
			return err
		}
	}
	for _, item := range results {
		object := diagnosticResultObject(item.Result)
		target := sanitizeTerminalRawText(diagnosticTargetLabel(object, item.Path))
		for _, row := range objectRows(object["samples"]) {
			if multiTarget {
				if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					target, numberValue(row["index"]), decimalValue(row["s0"]), decimalValue(row["s1"]), decimalValue(row["e"]), decimalValue(row["o"]), decimalValue(row["m"]),
					numberValue(row["ygc"]), decimalValue(row["ygct"]), numberValue(row["fgc"]), decimalValue(row["fgct"]), sanitizeTerminalRawText(diagnosticStringValue(row["lgcc"])), sanitizeTerminalRawText(diagnosticStringValue(row["gcc"]))); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					numberValue(row["index"]), decimalValue(row["s0"]), decimalValue(row["s1"]), decimalValue(row["e"]), decimalValue(row["o"]), decimalValue(row["m"]),
					numberValue(row["ygc"]), decimalValue(row["ygct"]), numberValue(row["fgc"]), decimalValue(row["fgct"]), sanitizeTerminalRawText(diagnosticStringValue(row["lgcc"])), sanitizeTerminalRawText(diagnosticStringValue(row["gcc"]))); err != nil {
					return err
				}
			}
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	for _, item := range results {
		if err := writeDiagnosticGCSummary(writer, diagnosticResultObject(item.Result)); err != nil {
			return err
		}
	}
	return nil
}

func writeDiagnosticGCSummary(writer io.Writer, object map[string]any) error {
	summary := mapValue(object["summary"])
	if len(summary) == 0 {
		return nil
	}
	_, err := fmt.Fprintf(writer, "\nSummary: Old %.1f%% | ΔYGC %s (%ss) | ΔFGC %s (%ss) | Last cause: %s\n",
		floatValue(firstNonZeroValue(summary["peak_o"], summary["o"])), signedNumberValue(summary["ygc_delta"]), decimalValue(summary["ygct_delta"]), signedNumberValue(summary["fgc_delta"]), decimalValue(summary["fgct_delta"]), sanitizeTerminalRawText(diagnosticStringValue(summary["last_gcc"])))
	return err
}

func firstNonZeroValue(values ...any) any {
	for _, value := range values {
		if floatValue(value) != 0 {
			return value
		}
	}
	if len(values) > 0 {
		return values[len(values)-1]
	}
	return nil
}

func writeDiagnosticVMInfoTable(writer io.Writer, results []diagnosticResourceCollectedResult) error {
	multiTarget := len(results) > 1
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	if multiTarget {
		if _, err := fmt.Fprintln(table, "TARGET\tFIELD\tVALUE"); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(table, "FIELD\tVALUE"); err != nil {
			return err
		}
	}
	for _, item := range results {
		object := diagnosticResultObject(item.Result)
		target := sanitizeTerminalRawText(diagnosticTargetLabel(object, item.Path))
		summary := mapValue(object["summary"])
		rows := [][2]string{
			{"pid", numberValue(object["pid"])},
			{"jdk", firstNonEmptyCLIString(diagnosticStringValue(summary["java_version"]), "unknown")},
			{"java_home", diagnosticStringValue(summary["java_home"])},
			{"uptime", firstNonEmptyCLIString(diagnosticStringValue(summary["uptime"]), diagnosticStringValue(object["uptime"]))},
			{"flags", diagnosticStringValue(object["flags"])},
			{"command_line", diagnosticStringValue(object["command_line"])},
			{"system_properties_note", diagnosticStringValue(object["system_properties_note"])},
			{"system_properties", diagnosticStringValue(object["system_properties"])},
		}
		for _, row := range rows {
			if strings.TrimSpace(row[1]) == "" {
				continue
			}
			val := sanitizeTerminalRawText(row[1])
			if multiTarget {
				if _, err := fmt.Fprintf(table, "%s\t%s\t%s\n", target, row[0], val); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(table, "%s\t%s\n", row[0], val); err != nil {
					return err
				}
			}
		}
	}
	return table.Flush()
}

func writeDiagnosticVMInfoRaw(writer io.Writer, object map[string]any) error {
	summary := mapValue(object["summary"])
	jdk := sanitizeTerminalRawText(firstNonEmptyCLIString(diagnosticStringValue(summary["java_version"]), "unknown"))
	if home := sanitizeTerminalRawText(diagnosticStringValue(summary["java_home"])); home != "" {
		jdk += " (" + home + ")"
	}
	if _, err := fmt.Fprintf(writer, "JDK      %s\n", jdk); err != nil {
		return err
	}
	if uptime := sanitizeTerminalRawText(firstNonEmptyCLIString(diagnosticStringValue(summary["uptime"]), diagnosticStringValue(object["uptime"]))); uptime != "" {
		if _, err := fmt.Fprintf(writer, "UPTIME   %s\n", uptime); err != nil {
			return err
		}
	}
	if heap := sanitizeTerminalRawText(diagnosticHeapSummary(diagnosticStringValue(object["flags"]))); heap != "" {
		if _, err := fmt.Fprintf(writer, "HEAP     %s\n", heap); err != nil {
			return err
		}
	}
	if commandLine := sanitizeTerminalRawText(diagnosticStringValue(object["command_line"])); commandLine != "" {
		if _, err := fmt.Fprintf(writer, "COMMAND  %s\n", commandLine); err != nil {
			return err
		}
	}
	if note := sanitizeTerminalRawText(diagnosticStringValue(object["system_properties_note"])); note != "" {
		if _, err := fmt.Fprintf(writer, "PROPS    %s\n", note); err != nil {
			return err
		}
	}
	if props := sanitizeTerminalRawText(diagnosticStringValue(object["system_properties"])); props != "" {
		if _, err := fmt.Fprintf(writer, "--- System Properties ---\n%s\n", strings.TrimSpace(props)); err != nil {
			return err
		}
	}
	return nil
}

func diagnosticHeapSummary(flags string) string {
	tokens := strings.Fields(flags)
	xms := ""
	xmx := ""
	gc := ""
	for _, token := range tokens {
		switch {
		case strings.HasPrefix(token, "-Xms"):
			xms = strings.TrimPrefix(token, "-Xms")
		case strings.HasPrefix(token, "-Xmx"):
			xmx = strings.TrimPrefix(token, "-Xmx")
		case strings.HasPrefix(token, "-XX:InitialHeapSize="):
			if xms == "" {
				xms = formatJVMBytesFlag(strings.TrimPrefix(token, "-XX:InitialHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:MaxHeapSize="):
			if xmx == "" {
				xmx = formatJVMBytesFlag(strings.TrimPrefix(token, "-XX:MaxHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:+Use") && strings.HasSuffix(token, "GC"):
			gc = strings.TrimSuffix(strings.TrimPrefix(token, "-XX:+Use"), "GC")
		}
	}
	heap := make([]string, 0, 2)
	if xms != "" {
		heap = append(heap, "xms="+xms)
	}
	if xmx != "" {
		heap = append(heap, "xmx="+xmx)
	}
	if len(heap) == 0 {
		return gc
	}
	if gc != "" {
		return strings.Join(heap, " ") + " (" + gc + ")"
	}
	return strings.Join(heap, " ")
}

func formatJVMBytesFlag(raw string) string {
	trimmed := strings.TrimSpace(raw)
	bytes, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || bytes <= 0 {
		return trimmed
	}
	const (
		kib = int64(1024)
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case bytes%gib == 0:
		return fmt.Sprintf("%dg", bytes/gib)
	case bytes%mib == 0:
		return fmt.Sprintf("%dm", bytes/mib)
	case bytes%kib == 0:
		return fmt.Sprintf("%dk", bytes/kib)
	default:
		return trimmed
	}
}

func diagnosticResultObject(value any) map[string]any {
	if object, ok := value.(map[string]any); ok {
		return object
	}
	return map[string]any{}
}

func sanitizeTerminalRawText(text string) string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	var builder strings.Builder
	builder.Grow(len(normalized))
	for _, r := range normalized {
		if r == '\n' || r == '\t' {
			builder.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			fmt.Fprintf(&builder, "\\x%02x", r)
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func objectRows(value any) []map[string]any {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if object, ok := item.(map[string]any); ok {
			rows = append(rows, object)
		}
	}
	return rows
}

func mapValue(value any) map[string]any {
	if object, ok := value.(map[string]any); ok {
		return object
	}
	return map[string]any{}
}

func diagnosticStringValue(value any) string {
	switch item := value.(type) {
	case string:
		return item
	case fmt.Stringer:
		return item.String()
	case nil:
		return ""
	default:
		return fmt.Sprint(item)
	}
}

func numberValue(value any) string {
	switch item := value.(type) {
	case float64:
		return strconv.FormatFloat(item, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(item), 'f', -1, 64)
	case int:
		return strconv.Itoa(item)
	case int64:
		return strconv.FormatInt(item, 10)
	case json.Number:
		return item.String()
	case nil:
		return ""
	default:
		return fmt.Sprint(item)
	}
}

func signedNumberValue(value any) string {
	text := numberValue(value)
	if text == "" || strings.HasPrefix(text, "-") {
		return text
	}
	return "+" + text
}

func decimalValue(value any) string {
	switch item := value.(type) {
	case float64:
		return strconv.FormatFloat(item, 'f', 2, 64)
	case float32:
		return strconv.FormatFloat(float64(item), 'f', 2, 64)
	case json.Number:
		parsed, err := item.Float64()
		if err == nil {
			return strconv.FormatFloat(parsed, 'f', 2, 64)
		}
	}
	return numberValue(value)
}

func floatValue(value any) float64 {
	switch item := value.(type) {
	case float64:
		return item
	case float32:
		return float64(item)
	case int:
		return float64(item)
	case json.Number:
		parsed, _ := item.Float64()
		return parsed
	default:
		return 0
	}
}

func formatPercentValue(value any) string {
	return decimalValue(value) + "%"
}

func firstNonEmptyCLIString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
