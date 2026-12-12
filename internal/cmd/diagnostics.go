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
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/LeonYoah/stx/internal/operation"
	"github.com/spf13/cobra"
)

func addDiagnosticsWriteCommands(root *cobra.Command, storeProvider authStoreProvider) {
	diagnosticsCommand := childCommand(root, "diagnostics")
	if diagnosticsCommand == nil {
		panic("generated diagnostics command is missing")
	}
	taskCommand := childCommand(diagnosticsCommand, "task")
	if taskCommand == nil {
		panic("generated diagnostics task command is missing")
	}
	taskCommand.AddCommand(
		newDiagnosticsTaskCreateCommand(storeProvider),
		newDiagnosticsTaskStartCommand(storeProvider),
		newDiagnosticsTaskDownloadCommand(storeProvider, diagnosticsTaskDownloadOptions{
			use: "bundle <task-id>", short: "Download a diagnostic task bundle", operationID: "diagnostics.task.bundle.download",
			path: func(taskID string, _ []string) string {
				return "/api/v1/diagnostics/tasks/" + url.PathEscape(taskID) + "/bundle"
			},
			defaultFile: func(taskID string, _ []string) string { return "diagnostics-" + taskID + ".zip" },
		}),
		newDiagnosticsTaskDownloadCommand(storeProvider, diagnosticsTaskDownloadOptions{
			use: "html <task-id>", short: "Download a diagnostic task HTML report", operationID: "diagnostics.task.html.download",
			path: func(taskID string, _ []string) string {
				return "/api/v1/diagnostics/tasks/" + url.PathEscape(taskID) + "/html"
			},
			defaultFile: func(taskID string, _ []string) string { return "diagnostics-" + taskID + ".html" },
		}),
		newDiagnosticsTaskDownloadCommand(storeProvider, diagnosticsTaskDownloadOptions{
			use: "file <task-id> <artifact-path>", short: "Download one diagnostic task file", operationID: "diagnostics.task.file.download", exactArgs: 2,
			path: func(taskID string, args []string) string {
				return "/api/v1/diagnostics/tasks/" + url.PathEscape(taskID) + "/files/" + escapeArtifactPath(args[1])
			},
			defaultFile: func(_ string, args []string) string { return filepath.Base(strings.TrimSpace(args[1])) },
		}),
	)
	diagnosticsCommand.AddCommand(newDiagnosticsTriageCommand(storeProvider))
	resourceCommand := childCommand(diagnosticsCommand, "resource")
	if resourceCommand == nil {
		panic("generated diagnostics resource command is missing")
	}
	resourceCommand.AddCommand(newDiagnosticsResourceRunCommand(storeProvider))
	inspectionCommand := childCommand(diagnosticsCommand, "inspection")
	if inspectionCommand == nil {
		panic("generated diagnostics inspection command is missing")
	}
	inspectionCommand.AddCommand(newDiagnosticsInspectionRunCommand(storeProvider))

	autoPolicyCommand := childCommand(diagnosticsCommand, "auto-policy")
	if autoPolicyCommand == nil {
		panic("generated diagnostics auto-policy command is missing")
	}
	autoPolicyCommand.AddCommand(
		newDiagnosticsAutoPolicyCreateCommand(storeProvider),
		newDiagnosticsAutoPolicyUpdateCommand(storeProvider),
	)

	memoryCommand := childCommand(diagnosticsCommand, "troubleshooting-memory")
	if memoryCommand == nil {
		panic("generated diagnostics troubleshooting-memory command is missing")
	}
	memoryCommand.AddCommand(
		newTroubleshootingMemoryCreateCommand(storeProvider),
		newTroubleshootingMemoryUpdateCommand(storeProvider),
	)
}

func newDiagnosticsInspectionRunCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile, triggerSource string
	var clusterID uint
	var lookbackMinutes, errorThreshold int
	command := &cobra.Command{
		Use:     "run",
		Short:   "Run an inspection immediately",
		Example: "stx diagnostics inspection run --cluster-id 6 --lookback-minutes 30 --error-threshold 1 --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
			}
			if command.Flags().Changed("cluster-id") {
				body["cluster_id"] = clusterID
			}
			if command.Flags().Changed("trigger-source") || requestFile == "" {
				body["trigger_source"] = strings.TrimSpace(triggerSource)
			}
			if command.Flags().Changed("lookback-minutes") {
				body["lookback_minutes"] = lookbackMinutes
			}
			if command.Flags().Changed("error-threshold") {
				body["error_threshold"] = errorThreshold
			}
			if requestFile == "" && clusterID == 0 {
				return clioutput.NewError(clioutput.CodeUsage, "--cluster-id or --request-file is required", clioutput.ExitUsage, false)
			}
			return executeDiagnosticsWrite(command, storeProvider, "diagnostics.inspection.run", &options, http.MethodPost, "/api/v1/diagnostics/inspections", body, diagnosticsInspectionNextCommand)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "SeaTunnel cluster ID")
	command.Flags().StringVar(&triggerSource, "trigger-source", "manual", "Inspection source: manual, cluster_detail, or diagnostics_workspace")
	command.Flags().IntVar(&lookbackMinutes, "lookback-minutes", 0, "Recent time window to inspect, in minutes")
	command.Flags().IntVar(&errorThreshold, "error-threshold", 0, "Recent error count threshold")
	return command
}

func newDiagnosticsAutoPolicyCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile, name string
	var clusterID uint
	var conditions, alertRuleKeys, resources []string
	var cooldownMinutes, jvmDumpMinFreeMB int
	var enabled, autoCreateTask, autoStartTask bool
	var resourceParams diagnosticsResourceParamFlagValues
	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a diagnostic auto policy",
		Example: "stx diagnostics auto-policy create --cluster-id 6 --name 'daily inspection' --condition SCHEDULED --resource config_snapshot --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if err := validateDiagnosticsResourceParamFlags(command, resourceParams); err != nil {
				return err
			}
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
			}
			if command.Flags().Changed("cluster-id") {
				body["cluster_id"] = clusterID
			}
			if command.Flags().Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if command.Flags().Changed("condition") || command.Flags().Changed("alert-rule-key") {
				if requestFile == "" && containsConditionCode(conditions, "ALERT_FIRING") && len(alertRuleKeys) == 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--alert-rule-key is required when --condition ALERT_FIRING is used", clioutput.ExitUsage, false)
				}
				body["conditions"] = diagnosticsConditionBody(conditions, alertRuleKeys)
			}
			if command.Flags().Changed("enabled") || requestFile == "" {
				body["enabled"] = enabled
			}
			if command.Flags().Changed("cooldown-minutes") || requestFile == "" {
				body["cooldown_minutes"] = cooldownMinutes
			}
			if command.Flags().Changed("auto-create-task") || requestFile == "" {
				body["auto_create_task"] = autoCreateTask
			}
			if command.Flags().Changed("auto-start-task") || requestFile == "" {
				body["auto_start_task"] = autoStartTask
			}
			mergeAutoPolicyTaskOptions(command, body, resources, jvmDumpMinFreeMB, resourceParams)
			if requestFile == "" && (clusterID == 0 || strings.TrimSpace(name) == "" || len(conditions) == 0) {
				return clioutput.NewError(clioutput.CodeUsage, "--cluster-id, --name, and at least one --condition are required unless --request-file is used", clioutput.ExitUsage, false)
			}
			return executeDiagnosticsWrite(command, storeProvider, "diagnostics.auto-policy.create", &options, http.MethodPost, "/api/v1/diagnostics/auto-policies", body, diagnosticsAutoPolicyNextCommand)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "SeaTunnel cluster ID")
	command.Flags().StringVar(&name, "name", "", "Policy name")
	command.Flags().StringSliceVar(&conditions, "condition", nil, "Condition template code: JAVA_OOM, JAVA_STACKOVERFLOW, JAVA_METASPACE, ERROR_SPIKE, ALERT_FIRING, SCHEDULED; may be repeated")
	command.Flags().StringSliceVar(&alertRuleKeys, "alert-rule-key", nil, "Alert rule key watched by the ALERT_FIRING condition; may be repeated")
	command.Flags().BoolVar(&enabled, "enabled", true, "Enable the policy")
	command.Flags().IntVar(&cooldownMinutes, "cooldown-minutes", 30, "Minimum minutes between triggers")
	command.Flags().BoolVar(&autoCreateTask, "auto-create-task", true, "Create a diagnostic task when the policy matches")
	command.Flags().BoolVar(&autoStartTask, "auto-start-task", false, "Start the created diagnostic task automatically")
	command.Flags().StringSliceVar(&resources, "resource", nil, "Diagnostic resource code for auto-created tasks; may be repeated")
	command.Flags().IntVar(&jvmDumpMinFreeMB, "jvm-dump-min-free-mb", 0, "Minimum free memory required for JVM dump collection")
	bindDiagnosticsResourceParamFlags(command, &resourceParams)
	return command
}

func newDiagnosticsAutoPolicyUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile, name string
	var conditions, alertRuleKeys, resources []string
	var cooldownMinutes, jvmDumpMinFreeMB int
	var enabled, autoCreateTask, autoStartTask bool
	var resourceParams diagnosticsResourceParamFlagValues
	command := &cobra.Command{
		Use:     "update <policy-id>",
		Short:   "Update a diagnostic auto policy",
		Example: "stx diagnostics auto-policy update 1 --enabled=false --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			if err := validateDiagnosticsResourceParamFlags(command, resourceParams); err != nil {
				return err
			}
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
			}
			if command.Flags().Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if command.Flags().Changed("condition") || command.Flags().Changed("alert-rule-key") {
				if requestFile == "" && containsConditionCode(conditions, "ALERT_FIRING") && len(alertRuleKeys) == 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--alert-rule-key is required when --condition ALERT_FIRING is used", clioutput.ExitUsage, false)
				}
				body["conditions"] = diagnosticsConditionBody(conditions, alertRuleKeys)
			}
			if command.Flags().Changed("enabled") {
				body["enabled"] = enabled
			}
			if command.Flags().Changed("cooldown-minutes") {
				body["cooldown_minutes"] = cooldownMinutes
			}
			if command.Flags().Changed("auto-create-task") {
				body["auto_create_task"] = autoCreateTask
			}
			if command.Flags().Changed("auto-start-task") {
				body["auto_start_task"] = autoStartTask
			}
			needsExistingTaskOptions := requestFile == "" && !command.Flags().Changed("resource") && (command.Flags().Changed("jvm-dump-min-free-mb") || diagnosticsResourceParamFlagsChanged(command))
			if !needsExistingTaskOptions {
				mergeAutoPolicyTaskOptions(command, body, resources, jvmDumpMinFreeMB, resourceParams)
			}
			if len(body) == 0 && !needsExistingTaskOptions {
				return clioutput.NewError(clioutput.CodeUsage, "provide at least one update flag or --request-file", clioutput.ExitUsage, false)
			}
			path := "/api/v1/diagnostics/auto-policies/" + url.PathEscape(args[0])
			if needsExistingTaskOptions {
				client, headers, err := prepareSecureWrite(command, storeProvider, "diagnostics.auto-policy.update", &options, diagnosticsWriteImpact("diagnostics.auto-policy.update"))
				if err != nil {
					return err
				}
				var existing map[string]any
				if _, err := client.RequestWithHeaders(command.Context(), http.MethodGet, path, nil, nil, &existing); err != nil {
					return handleSecureWriteError(command, "diagnostics.auto-policy.update", err)
				}
				if existingOptions, ok := existing["task_options"].(map[string]any); ok {
					body["task_options"] = existingOptions
				}
				mergeAutoPolicyTaskOptions(command, body, resources, jvmDumpMinFreeMB, resourceParams)
				var data any
				requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPut, path, body, headers, &data)
				if err != nil {
					return handleSecureWriteError(command, "diagnostics.auto-policy.update", err)
				}
				return renderWriteResult(command, "diagnostics.auto-policy.update", requestID, data, diagnosticsAutoPolicyNextCommand(data))
			}
			return executeDiagnosticsWrite(command, storeProvider, "diagnostics.auto-policy.update", &options, http.MethodPut, path, body, diagnosticsAutoPolicyNextCommand)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	command.Flags().StringVar(&name, "name", "", "Policy name")
	command.Flags().StringSliceVar(&conditions, "condition", nil, "Condition template code: JAVA_OOM, JAVA_STACKOVERFLOW, JAVA_METASPACE, ERROR_SPIKE, ALERT_FIRING, SCHEDULED; may be repeated")
	command.Flags().StringSliceVar(&alertRuleKeys, "alert-rule-key", nil, "Alert rule key watched by the ALERT_FIRING condition; may be repeated")
	command.Flags().BoolVar(&enabled, "enabled", false, "Enable or disable the policy")
	command.Flags().IntVar(&cooldownMinutes, "cooldown-minutes", 0, "Minimum minutes between triggers")
	command.Flags().BoolVar(&autoCreateTask, "auto-create-task", false, "Create a diagnostic task when the policy matches")
	command.Flags().BoolVar(&autoStartTask, "auto-start-task", false, "Start the created diagnostic task automatically")
	command.Flags().StringSliceVar(&resources, "resource", nil, "Diagnostic resource code for auto-created tasks; may be repeated")
	command.Flags().IntVar(&jvmDumpMinFreeMB, "jvm-dump-min-free-mb", 0, "Minimum free memory required for JVM dump collection")
	bindDiagnosticsResourceParamFlags(command, &resourceParams)
	return command
}

func newDiagnosticsTaskStartCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	command := &cobra.Command{
		Use:     "start <task-id>",
		Short:   "Start an existing diagnostic task",
		Example: "stx diagnostics task start 42 --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			path := "/api/v1/diagnostics/tasks/" + url.PathEscape(args[0]) + "/start"
			return executeDiagnosticsWrite(command, storeProvider, "diagnostics.task.start", &options, http.MethodPost, path, nil, diagnosticsStartedTaskNextCommand)
		},
	}
	addSecureWriteFlags(command, &options)
	return command
}

func diagnosticsConditionBody(codes []string, alertRuleKeys []string) []map[string]any {
	result := make([]map[string]any, 0, len(codes)+1)
	ruleKeys := normalizedCLIList(alertRuleKeys)
	hasAlertFiring := false
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if code == "ALERT_FIRING" {
			hasAlertFiring = true
		}
		item := map[string]any{"template_code": code, "enabled": true}
		if code == "ALERT_FIRING" && len(ruleKeys) > 0 {
			item["rule_keys"] = ruleKeys
		}
		result = append(result, item)
	}
	if len(ruleKeys) > 0 && !hasAlertFiring {
		result = append(result, map[string]any{"template_code": "ALERT_FIRING", "enabled": true, "rule_keys": ruleKeys})
	}
	return result
}

func containsConditionCode(codes []string, want string) bool {
	for _, code := range codes {
		if strings.EqualFold(strings.TrimSpace(code), want) {
			return true
		}
	}
	return false
}

func normalizedCLIList(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}

type diagnosticsResourceParamFlagValues struct {
	durationSeconds         float64
	top                     int
	withThreadDump          bool
	sortBy                  string
	intervalMS              int
	count                   int
	includeSystemProperties bool
}

func bindDiagnosticsResourceParamFlags(command *cobra.Command, values *diagnosticsResourceParamFlagValues) {
	command.Flags().Float64Var(&values.durationSeconds, "duration-seconds", 2, "thread_cpu sampling window in seconds (max 10)")
	command.Flags().IntVar(&values.top, "top", 20, "thread_cpu row limit (max 100)")
	command.Flags().BoolVar(&values.withThreadDump, "with-thread-dump", false, "Correlate thread_cpu rows with a thread dump")
	command.Flags().StringVar(&values.sortBy, "sort-by", "cpu_percent", "thread_cpu sort order: cpu_percent or cpu_time")
	command.Flags().IntVar(&values.intervalMS, "interval-ms", 1000, "gc_stat sampling interval in milliseconds")
	command.Flags().IntVar(&values.count, "count", 5, "gc_stat sample count")
	command.Flags().BoolVar(&values.includeSystemProperties, "include-system-properties", false, "Include JVM system properties in vm_info output")
}

func diagnosticsResourceParamFlagsChanged(command *cobra.Command) bool {
	for _, name := range []string{"duration-seconds", "top", "with-thread-dump", "sort-by", "interval-ms", "count", "include-system-properties"} {
		if command.Flags().Changed(name) {
			return true
		}
	}
	return false
}

func validateDiagnosticsResourceParamFlags(command *cobra.Command, values diagnosticsResourceParamFlagValues) error {
	if command.Flags().Changed("sort-by") && values.sortBy != "cpu_percent" && values.sortBy != "cpu_time" {
		return clioutput.NewError(clioutput.CodeUsage, "--sort-by must be cpu_percent or cpu_time", clioutput.ExitUsage, false)
	}
	return nil
}

func mergeDiagnosticsResourceParamFlags(command *cobra.Command, target map[string]any, values diagnosticsResourceParamFlagValues) {
	if !diagnosticsResourceParamFlagsChanged(command) {
		return
	}
	params := make(map[string]any)
	if existing, ok := target["resource_params"].(map[string]any); ok {
		for key, value := range existing {
			params[key] = value
		}
	}
	if command.Flags().Changed("duration-seconds") {
		params["duration_seconds"] = values.durationSeconds
	}
	if command.Flags().Changed("top") {
		params["top"] = values.top
	}
	if command.Flags().Changed("with-thread-dump") {
		params["with_thread_dump"] = values.withThreadDump
	}
	if command.Flags().Changed("sort-by") {
		params["sort_by"] = values.sortBy
	}
	if command.Flags().Changed("interval-ms") {
		params["interval_ms"] = values.intervalMS
	}
	if command.Flags().Changed("count") {
		params["count"] = values.count
	}
	if command.Flags().Changed("include-system-properties") {
		params["include_system_properties"] = values.includeSystemProperties
	}
	target["resource_params"] = params
}

func mergeAutoPolicyTaskOptions(command *cobra.Command, body map[string]any, resources []string, jvmDumpMinFreeMB int, resourceParams diagnosticsResourceParamFlagValues) {
	if !command.Flags().Changed("resource") && !command.Flags().Changed("jvm-dump-min-free-mb") && !diagnosticsResourceParamFlagsChanged(command) {
		return
	}
	taskOptions := make(map[string]any)
	if existing, ok := body["task_options"].(map[string]any); ok {
		for key, value := range existing {
			taskOptions[key] = value
		}
	}
	if command.Flags().Changed("resource") {
		deduped := make([]string, 0, len(resources))
		seen := make(map[string]struct{}, len(resources))
		for _, item := range resources {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			deduped = append(deduped, trimmed)
		}
		taskOptions["selected_resources"] = deduped
		delete(taskOptions, "include_thread_dump")
		delete(taskOptions, "include_jvm_dump")
	}
	if command.Flags().Changed("jvm-dump-min-free-mb") {
		taskOptions["jvm_dump_min_free_mb"] = jvmDumpMinFreeMB
	}
	mergeDiagnosticsResourceParamFlags(command, taskOptions, resourceParams)
	body["task_options"] = taskOptions
}

func executeDiagnosticsWrite(command *cobra.Command, storeProvider authStoreProvider, operationID string, options *secureWriteOptions, method, path string, body map[string]any, nextCommand func(any) string) error {
	client, headers, err := prepareSecureWrite(command, storeProvider, operationID, options, diagnosticsWriteImpact(operationID))
	if err != nil {
		return err
	}
	var data any
	requestID, err := client.RequestWithHeaders(command.Context(), method, path, body, headers, &data)
	if err != nil {
		return handleSecureWriteError(command, operationID, err)
	}
	next := ""
	if nextCommand != nil {
		next = nextCommand(data)
	}
	return renderWriteResult(command, operationID, requestID, data, next)
}

func diagnosticsWriteImpact(operationID string) string {
	for _, spec := range operation.Registry() {
		if spec.ID == operationID && spec.Impact != nil {
			return spec.Impact.Message
		}
	}
	return "this operation changes diagnostics data"
}

func diagnosticsInspectionNextCommand(data any) string {
	item, ok := data.(map[string]any)
	if !ok {
		return "stx diagnostics inspection list"
	}
	report, ok := item["report"].(map[string]any)
	if !ok {
		return "stx diagnostics inspection list"
	}
	return "stx diagnostics inspection get " + taskIDString(report["id"])
}

func diagnosticsAutoPolicyNextCommand(data any) string {
	item, ok := data.(map[string]any)
	if !ok {
		return "stx diagnostics auto-policy list"
	}
	return "stx diagnostics auto-policy get " + taskIDString(item["id"])
}

func diagnosticsStartedTaskNextCommand(data any) string {
	item, ok := data.(map[string]any)
	if !ok {
		return "stx diagnostics task list"
	}
	if executionID, ok := item["execution_id"].(string); ok && strings.TrimSpace(executionID) != "" {
		return "stx execution wait " + strings.TrimSpace(executionID)
	}
	return diagnosticsTaskNextCommand(data)
}

func newTroubleshootingMemoryCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile string
	var targetType, fingerprint, language, title, errorSummary, rootCause, solution string
	var preventiveTips, clusterName, author string
	var actionsTaken, tags []string
	var clusterID uint
	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a troubleshooting memory entry",
		Example: "stx diagnostics troubleshooting-memory create --target-type error --fingerprint network-timeout --title 'Network timeout' --solution 'Check network connectivity' --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if strings.TrimSpace(targetType) == "" || strings.TrimSpace(fingerprint) == "" || strings.TrimSpace(title) == "" || strings.TrimSpace(solution) == "" {
					return clioutput.NewError(clioutput.CodeUsage, "--target-type, --fingerprint, --title, and --solution are required unless --request-file is used", clioutput.ExitUsage, false)
				}
				body = map[string]any{
					"target_type": strings.TrimSpace(targetType),
					"fingerprint": strings.TrimSpace(fingerprint),
					"title":       strings.TrimSpace(title),
					"solution":    strings.TrimSpace(solution),
				}
				setChangedString(command, body, "language", language)
				setChangedString(command, body, "error-summary", errorSummary)
				setChangedString(command, body, "root-cause", rootCause)
				setChangedString(command, body, "preventive-tips", preventiveTips)
				setChangedString(command, body, "cluster-name", clusterName)
				setChangedString(command, body, "author", author)
				if command.Flags().Changed("action") {
					body["actions_taken"] = actionsTaken
				}
				if command.Flags().Changed("tag") {
					body["tags"] = tags
				}
				if command.Flags().Changed("cluster-id") {
					body["cluster_id"] = clusterID
				}
			}
			return executeTroubleshootingMemoryWrite(command, storeProvider, "diagnostics.troubleshooting-memory.create", &options, http.MethodPost, "/api/v1/diagnostics/troubleshooting-memories", body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	command.Flags().StringVar(&targetType, "target-type", "", "Target type: error or alert")
	command.Flags().StringVar(&fingerprint, "fingerprint", "", "Stable problem fingerprint")
	command.Flags().StringVar(&language, "language", "", "Content language")
	command.Flags().StringVar(&title, "title", "", "Experience title")
	command.Flags().StringVar(&errorSummary, "error-summary", "", "Error summary")
	command.Flags().StringVar(&rootCause, "root-cause", "", "Root cause")
	command.Flags().StringVar(&solution, "solution", "", "Solution steps")
	command.Flags().StringSliceVar(&actionsTaken, "action", nil, "Action taken; may be repeated")
	command.Flags().StringVar(&preventiveTips, "preventive-tips", "", "Preventive suggestions")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "Related cluster ID")
	command.Flags().StringVar(&clusterName, "cluster-name", "", "Related cluster name")
	command.Flags().StringSliceVar(&tags, "tag", nil, "Tag; may be repeated")
	command.Flags().StringVar(&author, "author", "", "Author name")
	return command
}

func newTroubleshootingMemoryUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile, title, errorSummary, rootCause, solution, preventiveTips, author string
	var actionsTaken, tags []string
	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update a troubleshooting memory entry",
		Example: "stx diagnostics troubleshooting-memory update 1 --solution 'Updated steps' --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
				setChangedString(command, body, "title", title)
				setChangedString(command, body, "error-summary", errorSummary)
				setChangedString(command, body, "root-cause", rootCause)
				setChangedString(command, body, "solution", solution)
				setChangedString(command, body, "preventive-tips", preventiveTips)
				setChangedString(command, body, "author", author)
				if command.Flags().Changed("action") {
					body["actions_taken"] = actionsTaken
				}
				if command.Flags().Changed("tag") {
					body["tags"] = tags
				}
				if len(body) == 0 {
					return clioutput.NewError(clioutput.CodeUsage, "at least one update flag or --request-file is required", clioutput.ExitUsage, false)
				}
			}
			path := "/api/v1/diagnostics/troubleshooting-memories/" + url.PathEscape(args[0])
			return executeTroubleshootingMemoryWrite(command, storeProvider, "diagnostics.troubleshooting-memory.update", &options, http.MethodPut, path, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	command.Flags().StringVar(&title, "title", "", "Experience title")
	command.Flags().StringVar(&errorSummary, "error-summary", "", "Error summary")
	command.Flags().StringVar(&rootCause, "root-cause", "", "Root cause")
	command.Flags().StringVar(&solution, "solution", "", "Solution steps")
	command.Flags().StringSliceVar(&actionsTaken, "action", nil, "Action taken; may be repeated")
	command.Flags().StringVar(&preventiveTips, "preventive-tips", "", "Preventive suggestions")
	command.Flags().StringSliceVar(&tags, "tag", nil, "Tag; may be repeated")
	command.Flags().StringVar(&author, "author", "", "Author name")
	return command
}

func executeTroubleshootingMemoryWrite(command *cobra.Command, storeProvider authStoreProvider, operationID string, options *secureWriteOptions, method, path string, body map[string]any) error {
	client, headers, err := prepareSecureWrite(command, storeProvider, operationID, options, diagnosticsOperationImpact(operationID))
	if err != nil {
		return err
	}
	var data any
	requestID, err := client.RequestWithHeaders(command.Context(), method, path, body, headers, &data)
	if err != nil {
		return handleSecureWriteError(command, operationID, err)
	}
	nextCommand := "stx diagnostics troubleshooting-memory list"
	if item, ok := data.(map[string]any); ok {
		if id := taskIDString(item["id"]); id != "" {
			nextCommand = "stx diagnostics troubleshooting-memory get " + id
		}
	}
	return renderWriteResult(command, operationID, requestID, data, nextCommand)
}

func diagnosticsOperationImpact(operationID string) string {
	for _, spec := range operation.Registry() {
		if spec.ID == operationID && spec.Impact != nil {
			return spec.Impact.Message
		}
	}
	return "this operation changes diagnostics data"
}

type diagnosticsTaskDownloadOptions struct {
	use         string
	short       string
	operationID string
	exactArgs   int
	path        func(taskID string, args []string) string
	defaultFile func(taskID string, args []string) string
}

func newDiagnosticsTaskDownloadCommand(storeProvider authStoreProvider, commandOptions diagnosticsTaskDownloadOptions) *cobra.Command {
	var namespace, outputPath string
	exactArgs := commandOptions.exactArgs
	if exactArgs == 0 {
		exactArgs = 1
	}
	command := &cobra.Command{
		Use:   commandOptions.use,
		Short: commandOptions.short,
		Args:  usageArgs(cobra.ExactArgs(exactArgs)),
		RunE: func(command *cobra.Command, args []string) error {
			if exactArgs == 2 {
				if err := validateArtifactPath(args[1]); err != nil {
					return err
				}
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			if err := checkSpecialOperation(command, client, commandOptions.operationID); err != nil {
				return err
			}
			if strings.TrimSpace(outputPath) == "" {
				outputPath = commandOptions.defaultFile(args[0], args)
			}
			if strings.TrimSpace(outputPath) == "" || outputPath == "." {
				return clioutput.NewError(clioutput.CodeUsage, "download destination file is required", clioutput.ExitUsage, false)
			}
			finalPath, err := filepath.Abs(outputPath)
			if err != nil {
				return clioutput.WrapError(err, clioutput.CodeUsage, "resolve output path", clioutput.ExitUsage, false)
			}
			if _, err := os.Stat(finalPath); err == nil {
				return clioutput.NewError(clioutput.CodeConflict, "download target already exists", clioutput.ExitConflict, false)
			} else if !os.IsNotExist(err) {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "inspect download target", clioutput.ExitFileTransfer, false)
			}
			if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "create download directory", clioutput.ExitFileTransfer, false)
			}
			tempFile, err := os.CreateTemp(filepath.Dir(finalPath), ".stx-diagnostics-*.part")
			if err != nil {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "create temporary download file", clioutput.ExitFileTransfer, false)
			}
			tempPath := tempFile.Name()
			defer func() { _ = os.Remove(tempPath) }()
			requestID, err := client.Download(command.Context(), commandOptions.path(args[0], args), tempFile)
			if closeErr := tempFile.Close(); err == nil && closeErr != nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			if err := os.Rename(tempPath, finalPath); err != nil {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "store downloaded diagnostics file", clioutput.ExitFileTransfer, false)
			}
			checksum, size, err := checksumFile(finalPath)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, commandOptions.operationID, requestID, map[string]any{
				"task_id": args[0], "file": finalPath, "size": size, "sha256": checksum,
			})
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&outputPath, "file", "", "Destination file path")
	return command
}

func escapeArtifactPath(path string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/")
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		escaped = append(escaped, url.PathEscape(part))
	}
	return strings.Join(escaped, "/")
}

func validateArtifactPath(path string) error {
	trimmed := strings.Trim(strings.TrimSpace(path), "/")
	if trimmed == "" {
		return clioutput.NewError(clioutput.CodeUsage, "artifact path is required", clioutput.ExitUsage, false)
	}
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." || part == ".." {
			return clioutput.NewError(clioutput.CodeUsage, "artifact path must not contain empty, '.' or '..' segments", clioutput.ExitUsage, false)
		}
	}
	return nil
}

func newDiagnosticsTaskCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile string
	var clusterID uint
	var triggerSource, nodeScope string
	var selectedNodeIDs []uint
	var selectedResources []string
	var errorGroupID, inspectionReportID, inspectionFindingID uint
	var alertID string
	var includeThreadDump, includeJVMDump, autoStart bool
	var jvmDumpMinFreeMB, lookbackMinutes int
	var summary string
	var resourceParams diagnosticsResourceParamFlagValues

	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a diagnostic task",
		Long:    "Create a diagnostic task. It stays ready by default; use --auto-start with --confirm to start collection.",
		Example: "stx diagnostics task create --cluster-id 6 --summary 'check recent errors' --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if err := validateDiagnosticsResourceParamFlags(command, resourceParams); err != nil {
				return err
			}
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
			}
			if command.Flags().Changed("cluster-id") {
				body["cluster_id"] = clusterID
			}
			if command.Flags().Changed("trigger-source") {
				body["trigger_source"] = strings.TrimSpace(triggerSource)
			}
			if command.Flags().Changed("node-scope") {
				body["node_scope"] = strings.TrimSpace(nodeScope)
			}
			if command.Flags().Changed("selected-node-id") {
				body["selected_node_ids"] = selectedNodeIDs
			}
			if command.Flags().Changed("lookback-minutes") {
				body["lookback_minutes"] = lookbackMinutes
			}
			if command.Flags().Changed("summary") {
				body["summary"] = summary
			}
			if command.Flags().Changed("auto-start") || requestFile == "" {
				body["auto_start"] = autoStart
			}
			if err := setDiagnosticsSourceRefFlags(command, body, errorGroupID, inspectionReportID, inspectionFindingID, alertID); err != nil {
				return err
			}
			if err := setDiagnosticsOptionsFlags(command, body, includeThreadDump, includeJVMDump, jvmDumpMinFreeMB, selectedResources, resourceParams); err != nil {
				return err
			}
			if len(body) == 0 {
				return clioutput.NewError(clioutput.CodeUsage, "diagnostic task request is empty; provide --cluster-id or --request-file", clioutput.ExitUsage, false)
			}
			if requestFile == "" && !command.Flags().Changed("cluster-id") && triggerSource == "" {
				return clioutput.NewError(clioutput.CodeUsage, "--cluster-id or --request-file is required", clioutput.ExitUsage, false)
			}
			return executeDiagnosticsTaskCreate(command, storeProvider, &options, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "SeaTunnel cluster ID")
	command.Flags().StringVar(&triggerSource, "trigger-source", "", "Task source: manual, error_group, inspection_finding, or alert")
	command.Flags().StringVar(&nodeScope, "node-scope", "", "Node scope: all, related, or custom")
	command.Flags().UintSliceVar(&selectedNodeIDs, "selected-node-id", nil, "Selected node ID; repeat for multiple nodes; on Kubernetes, 1 is the first pod in sorted runtime pod order")
	command.Flags().UintVar(&errorGroupID, "error-group-id", 0, "Related error group ID")
	command.Flags().UintVar(&inspectionReportID, "inspection-report-id", 0, "Related inspection report ID")
	command.Flags().UintVar(&inspectionFindingID, "inspection-finding-id", 0, "Related inspection finding ID")
	command.Flags().StringVar(&alertID, "alert-id", "", "Related alert ID")
	command.Flags().BoolVar(&includeThreadDump, "include-thread-dump", false, "Include thread dump collection")
	command.Flags().BoolVar(&includeJVMDump, "include-jvm-dump", false, "Include JVM dump collection; the server restricts this to administrators")
	command.Flags().IntVar(&jvmDumpMinFreeMB, "jvm-dump-min-free-mb", 0, "Minimum free memory required for JVM dump collection")
	command.Flags().StringSliceVar(&selectedResources, "resource", nil, "Diagnostic resource code to include; may be repeated")
	bindDiagnosticsResourceParamFlags(command, &resourceParams)
	command.Flags().IntVar(&lookbackMinutes, "lookback-minutes", 0, "Recent time window to inspect, in minutes")
	command.Flags().StringVar(&summary, "summary", "", "Task summary")
	command.Flags().BoolVar(&autoStart, "auto-start", false, "Start collection immediately after task creation")
	return command
}

func setDiagnosticsSourceRefFlags(command *cobra.Command, body map[string]any, errorGroupID, inspectionReportID, inspectionFindingID uint, alertID string) error {
	if !command.Flags().Changed("error-group-id") && !command.Flags().Changed("inspection-report-id") &&
		!command.Flags().Changed("inspection-finding-id") && !command.Flags().Changed("alert-id") {
		return nil
	}
	sourceRef := make(map[string]any)
	if existing, ok := body["source_ref"].(map[string]any); ok {
		for key, value := range existing {
			sourceRef[key] = value
		}
	}
	if command.Flags().Changed("error-group-id") {
		sourceRef["error_group_id"] = errorGroupID
	}
	if command.Flags().Changed("inspection-report-id") {
		sourceRef["inspection_report_id"] = inspectionReportID
	}
	if command.Flags().Changed("inspection-finding-id") {
		sourceRef["inspection_finding_id"] = inspectionFindingID
	}
	if command.Flags().Changed("alert-id") {
		sourceRef["alert_id"] = strings.TrimSpace(alertID)
	}
	body["source_ref"] = sourceRef
	return nil
}

func setDiagnosticsOptionsFlags(command *cobra.Command, body map[string]any, includeThreadDump, includeJVMDump bool, jvmDumpMinFreeMB int, selectedResources []string, resourceParams diagnosticsResourceParamFlagValues) error {
	if !command.Flags().Changed("include-thread-dump") && !command.Flags().Changed("include-jvm-dump") && !command.Flags().Changed("jvm-dump-min-free-mb") && !command.Flags().Changed("resource") && !diagnosticsResourceParamFlagsChanged(command) {
		return nil
	}
	options := make(map[string]any)
	if existing, ok := body["options"].(map[string]any); ok {
		for key, value := range existing {
			options[key] = value
		}
	}
	if command.Flags().Changed("include-thread-dump") {
		options["include_thread_dump"] = includeThreadDump
	}
	if command.Flags().Changed("include-jvm-dump") {
		options["include_jvm_dump"] = includeJVMDump
	}
	if command.Flags().Changed("jvm-dump-min-free-mb") {
		options["jvm_dump_min_free_mb"] = jvmDumpMinFreeMB
	}
	if command.Flags().Changed("resource") {
		options["selected_resources"] = selectedResources
	}
	mergeDiagnosticsResourceParamFlags(command, options, resourceParams)
	body["options"] = options
	return nil
}

func newDiagnosticsResourceRunCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile string
	var clusterID uint
	var nodeScope string
	var nodeIDs []uint
	var podNames []string
	var lookbackMinutes, jvmDumpMinFreeMB int
	var durationSeconds float64
	var top, intervalMS, count int
	var sortBy string
	var withThreadDump, includeSystemProperties, wait bool
	var timeout time.Duration
	var summary string
	command := &cobra.Command{
		Use:     "run <code>",
		Short:   "Run one diagnostic resource",
		Long:    "Run exactly one registered diagnostic resource. The task starts immediately and does not generate a full bundle report.",
		Example: "stx diagnostics resource run thread_dump --cluster-id 6 --node-id 6 --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
			}
			if command.Flags().Changed("cluster-id") {
				body["cluster_id"] = clusterID
			}
			if command.Flags().Changed("node-scope") {
				body["node_scope"] = strings.TrimSpace(nodeScope)
			}
			if command.Flags().Changed("node-id") {
				body["selected_node_ids"] = nodeIDs
			}
			if command.Flags().Changed("pod") {
				body["pod_names"] = podNames
			}
			if command.Flags().Changed("lookback-minutes") {
				body["lookback_minutes"] = lookbackMinutes
			}
			if command.Flags().Changed("jvm-dump-min-free-mb") {
				body["jvm_dump_min_free_mb"] = jvmDumpMinFreeMB
			}
			if command.Flags().Changed("summary") {
				body["summary"] = summary
			}
			if command.Flags().Changed("duration-seconds") {
				body["duration_seconds"] = durationSeconds
			}
			if command.Flags().Changed("top") {
				body["top"] = top
			}
			if command.Flags().Changed("with-thread-dump") {
				body["with_thread_dump"] = withThreadDump
			}
			if command.Flags().Changed("sort-by") {
				if sortBy != "cpu_percent" && sortBy != "cpu_time" {
					return clioutput.NewError(clioutput.CodeUsage, "--sort-by must be cpu_percent or cpu_time", clioutput.ExitUsage, false)
				}
				body["sort_by"] = strings.TrimSpace(sortBy)
			}
			if command.Flags().Changed("interval-ms") {
				body["interval_ms"] = intervalMS
			}
			if command.Flags().Changed("count") {
				body["count"] = count
			}
			if command.Flags().Changed("include-system-properties") {
				body["include_system_properties"] = includeSystemProperties
			}
			if requestFile == "" && !command.Flags().Changed("cluster-id") {
				return clioutput.NewError(clioutput.CodeUsage, "--cluster-id or --request-file is required", clioutput.ExitUsage, false)
			}
			return executeDiagnosticsResourceRun(command, storeProvider, &options, strings.TrimSpace(args[0]), body, wait, timeout)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "Read the complete JSON request body from a file")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "SeaTunnel cluster ID")
	command.Flags().StringVar(&nodeScope, "node-scope", "", "Node scope: all, related, or custom")
	command.Flags().UintSliceVar(&nodeIDs, "node-id", nil, "Selected node ID; repeat for multiple nodes; on Kubernetes, 1 is the first pod in sorted runtime pod order")
	command.Flags().StringArrayVar(&podNames, "pod", nil, "Kubernetes pod name to target; repeat for multiple pods")
	command.Flags().IntVar(&lookbackMinutes, "lookback-minutes", 0, "Recent time window to inspect, in minutes")
	command.Flags().IntVar(&jvmDumpMinFreeMB, "jvm-dump-min-free-mb", 0, "Minimum free memory required for JVM dump collection")
	command.Flags().StringVar(&summary, "summary", "", "Task summary")
	command.Flags().Float64Var(&durationSeconds, "duration-seconds", 2, "thread_cpu sampling window in seconds (max 10)")
	command.Flags().IntVar(&top, "top", 20, "thread_cpu row limit (max 100)")
	command.Flags().BoolVar(&withThreadDump, "with-thread-dump", false, "Correlate thread_cpu rows with a thread dump (may briefly pause the JVM)")
	command.Flags().StringVar(&sortBy, "sort-by", "cpu_percent", "thread_cpu sort order: cpu_percent or cpu_time")
	command.Flags().IntVar(&intervalMS, "interval-ms", 1000, "gc_stat sampling interval in milliseconds")
	command.Flags().IntVar(&count, "count", 5, "gc_stat sample count")
	command.Flags().BoolVar(&includeSystemProperties, "include-system-properties", false, "Include JVM system properties in vm_info output")
	command.Flags().BoolVar(&wait, "wait", false, "Wait for completion and print collected results")
	command.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "Maximum time to wait when --wait is used")
	return command
}

func executeDiagnosticsResourceRun(command *cobra.Command, storeProvider authStoreProvider, options *secureWriteOptions, code string, body map[string]any, wait bool, timeout time.Duration) error {
	const operationID = "diagnostics.resource.run"
	if wait && timeout <= 0 {
		return clioutput.NewError(clioutput.CodeUsage, "--timeout must be greater than zero", clioutput.ExitUsage, false)
	}
	confirmationRequired := diagnosticResourceConfirmationRequired(code, body)
	client, headers, err := prepareSecureWriteWithConfirmation(command, storeProvider, operationID, options,
		diagnosticResourceImpact(code, confirmationRequired), confirmationRequired)
	if err != nil {
		return err
	}
	var data any
	requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost,
		"/api/v1/diagnostics/resources/"+url.PathEscape(code)+"/run", body, headers, &data)
	if err != nil {
		return handleSecureWriteError(command, operationID, err)
	}
	nextCommand := diagnosticsTaskNextCommand(data)
	executionID := ""
	if item, ok := data.(map[string]any); ok {
		if value, ok := item["execution_id"].(string); ok && strings.TrimSpace(value) != "" {
			executionID = strings.TrimSpace(value)
			nextCommand = "stx execution wait " + executionID
		}
	}
	if !wait {
		return renderWriteResult(command, operationID, requestID, data, nextCommand)
	}
	if executionID == "" {
		return clioutput.NewError(clioutput.CodeServer, "diagnostic resource response did not include execution_id", clioutput.ExitServer, false)
	}
	results, finalRequestID, err := waitForDiagnosticResourceResults(command, client.WithTimeout(timeout+30*time.Second), executionID, code, data, timeout)
	if err != nil {
		return err
	}
	return renderDiagnosticResourceResults(command, operationID, firstNonEmptyCLIString(finalRequestID, requestID), code, results)
}

func executeDiagnosticsTaskCreate(command *cobra.Command, storeProvider authStoreProvider, options *secureWriteOptions, body map[string]any) error {
	const operationID = "diagnostics.task.create"
	client, headers, err := prepareSecureWrite(command, storeProvider, operationID, options,
		"默认只创建诊断任务；启动后会读取集群资源，JVM Dump 可能影响目标 Java 进程。")
	if err != nil {
		return err
	}
	var data any
	requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/diagnostics/tasks", body, headers, &data)
	if err != nil {
		return handleSecureWriteError(command, operationID, err)
	}
	return renderWriteResult(command, operationID, requestID, data, diagnosticsTaskNextCommand(data))
}

func diagnosticsTaskNextCommand(data any) string {
	item, ok := data.(map[string]any)
	if !ok {
		return "stx diagnostics task list"
	}
	id, ok := item["id"]
	if !ok {
		return "stx diagnostics task list"
	}
	return "stx diagnostics task get " + strings.TrimSpace(taskIDString(id))
}

func taskIDString(value any) string {
	switch item := value.(type) {
	case string:
		return item
	case json.Number:
		return item.String()
	case float64:
		return strconv.FormatFloat(item, 'f', -1, 64)
	default:
		return ""
	}
}
