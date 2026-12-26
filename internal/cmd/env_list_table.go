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
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type envListTableSpec struct {
	path     []string
	itemsKey string
	headers  []string
	row      func(map[string]any) []string
}

var envListTableSpecs = []envListTableSpec{
	{
		path:     []string{"monitoring", "alert-instance", "list"},
		itemsKey: "alerts",
		headers:  []string{"ALERT_ID", "ENV", "SEVERITY", "STATUS", "CLUSTER", "NAME"},
		row: func(item map[string]any) []string {
			return []string{
				tableCellText(item["alert_id"]),
				envTableCell(item["environment"]),
				tableCellText(item["severity"]),
				tableCellText(item["status"]),
				firstNonEmptyCLIString(tableCellText(item["cluster_name"]), tableCellText(item["cluster_id"])),
				tableCellText(item["alert_name"]),
			}
		},
	},
	{
		path:     []string{"monitoring", "notification-delivery", "list"},
		itemsKey: "deliveries",
		headers:  []string{"ID", "ENV", "STATUS", "EVENT_TYPE", "CLUSTER", "CHANNEL"},
		row: func(item map[string]any) []string {
			return []string{
				tableCellText(item["id"]),
				envTableCell(item["environment"]),
				tableCellText(item["status"]),
				tableCellText(item["event_type"]),
				firstNonEmptyCLIString(tableCellText(item["cluster_name"]), tableCellText(item["cluster_id"])),
				firstNonEmptyCLIString(tableCellText(item["channel_name"]), tableCellText(item["channel_id"])),
			}
		},
	},
	{
		path:     []string{"diagnostics", "error", "group", "list"},
		itemsKey: "items",
		headers:  []string{"ID", "ENV", "CLUSTER_ID", "COUNT", "TITLE"},
		row: func(item map[string]any) []string {
			return []string{
				tableCellText(item["id"]),
				envTableCell(item["cluster_environment"]),
				tableCellText(item["last_cluster_id"]),
				tableCellText(item["occurrence_count"]),
				tableCellText(item["title"]),
			}
		},
	},
	{
		path:     []string{"diagnostics", "inspection", "list"},
		itemsKey: "items",
		headers:  []string{"ID", "ENV", "CLUSTER", "STATUS", "TRIGGER", "SUMMARY"},
		row: func(item map[string]any) []string {
			return []string{
				tableCellText(item["id"]),
				envTableCell(item["cluster_environment"]),
				firstNonEmptyCLIString(tableCellText(item["cluster_name"]), tableCellText(item["cluster_id"])),
				tableCellText(item["status"]),
				tableCellText(item["trigger_source"]),
				tableCellText(item["summary"]),
			}
		},
	},
	{
		path:     []string{"diagnostics", "task", "list"},
		itemsKey: "items",
		headers:  []string{"ID", "ENV", "CLUSTER_ID", "STATUS", "TRIGGER", "SUMMARY"},
		row: func(item map[string]any) []string {
			return []string{
				tableCellText(item["id"]),
				envTableCell(item["cluster_environment"]),
				tableCellText(item["cluster_id"]),
				tableCellText(item["status"]),
				tableCellText(item["trigger_source"]),
				tableCellText(item["summary"]),
			}
		},
	},
	{
		path:     []string{"diagnostics", "auto-policy", "list"},
		itemsKey: "items",
		headers:  []string{"ID", "ENV", "CLUSTER_ID", "ENABLED", "NAME"},
		row: func(item map[string]any) []string {
			env := firstNonEmptyCLIString(tableCellText(item["cluster_environment"]), tableCellText(item["environment"]))
			return []string{
				tableCellText(item["id"]),
				envTableCell(env),
				tableCellText(item["cluster_id"]),
				tableCellText(item["enabled"]),
				tableCellText(item["name"]),
			}
		},
	},
	{
		path:     []string{"audit", "list"},
		itemsKey: "logs",
		headers:  []string{"ID", "ENV", "ACTION", "RESOURCE", "USER", "STATUS"},
		row: func(item map[string]any) []string {
			resource := tableCellText(item["resource_type"])
			if resourceID := tableCellText(item["resource_id"]); resourceID != "" {
				if resource != "" {
					resource += ":" + resourceID
				} else {
					resource = resourceID
				}
			}
			return []string{
				tableCellText(item["id"]),
				envTableCell(item["environment"]),
				tableCellText(item["action"]),
				resource,
				tableCellText(item["username"]),
				tableCellText(item["result_status"]),
			}
		},
	},
	{
		path:     []string{"audit", "command", "list"},
		itemsKey: "commands",
		headers:  []string{"ID", "ENV", "HOST_ID", "TYPE", "STATUS", "COMMAND_ID"},
		row: func(item map[string]any) []string {
			return []string{
				tableCellText(item["id"]),
				envTableCell(item["host_environment"]),
				tableCellText(item["host_id"]),
				tableCellText(item["command_type"]),
				tableCellText(item["status"]),
				tableCellText(item["command_id"]),
			}
		},
	},
	{
		path:     []string{"sync", "job", "list"},
		itemsKey: "items",
		headers:  []string{"ID", "ENV", "CLUSTER_ID", "STATUS", "MODE", "SOURCE", "STARTED_AT"},
		row: func(item map[string]any) []string {
			return []string{
				tableCellText(item["id"]),
				envTableCell(item["cluster_environment"]),
				tableCellText(item["cluster_id"]),
				tableCellText(item["status"]),
				tableCellText(item["mode"]),
				tableCellText(item["source"]),
				firstNonEmptyCLIString(tableCellText(item["started_at"]), tableCellText(item["created_at"])),
			}
		},
	},
}

func attachEnvListTableRenderers(roots []*cobra.Command) {
	for _, spec := range envListTableSpecs {
		target := findCommandByPath(roots, spec.path)
		if target == nil || target.RunE == nil {
			continue
		}
		origRunE := target.RunE
		tableSpec := spec
		target.RunE = func(command *cobra.Command, args []string) error {
			options, err := clioutput.OptionsFromCommand(command)
			if err != nil {
				return err
			}
			if options.Format != clioutput.FormatTable || len(options.Pick) > 0 {
				return origRunE(command, args)
			}
			restoreFlags := forceJSONOutputFlags(command)
			defer restoreFlags()

			origOut := command.OutOrStdout()
			var buf bytes.Buffer
			command.SetOut(&buf)
			runErr := origRunE(command, args)
			command.SetOut(origOut)
			if runErr != nil {
				return runErr
			}

			var result clioutput.Result
			decoder := json.NewDecoder(bytes.NewReader(buf.Bytes()))
			decoder.UseNumber()
			if err := decoder.Decode(&result); err != nil {
				_, writeErr := origOut.Write(buf.Bytes())
				return writeErr
			}
			if ok, renderErr := writeEnvListTable(origOut, tableSpec, result); renderErr != nil {
				return renderErr
			} else if !ok {
				renderer := clioutput.NewRenderer(origOut, clioutput.NewEventWriter(command.ErrOrStderr()))
				return renderer.Render(result, options)
			}
			return nil
		}
	}
}

func findCommandByPath(roots []*cobra.Command, path []string) *cobra.Command {
	if len(path) == 0 {
		return nil
	}
	var current *cobra.Command
	for _, root := range roots {
		if root.Name() == path[0] {
			current = root
			break
		}
	}
	for _, part := range path[1:] {
		if current == nil {
			return nil
		}
		current = childCommand(current, part)
	}
	return current
}

func forceJSONOutputFlags(command *cobra.Command) func() {
	type flagState struct {
		flag    *pflag.Flag
		value   string
		changed bool
	}
	saved := make([]flagState, 0, 2)
	for _, name := range []string{"output", "format"} {
		flag := command.Flag(name)
		if flag == nil {
			continue
		}
		saved = append(saved, flagState{flag: flag, value: flag.Value.String(), changed: flag.Changed})
		if name == "output" || flag.Changed {
			_ = flag.Value.Set(string(clioutput.FormatJSON))
		}
	}
	return func() {
		for _, state := range saved {
			_ = state.flag.Value.Set(state.value)
			state.flag.Changed = state.changed
		}
	}
}

func writeEnvListTable(writer io.Writer, spec envListTableSpec, result clioutput.Result) (bool, error) {
	payload, ok := result.Data.(map[string]any)
	if !ok {
		return false, nil
	}
	rawItems, exists := payload[spec.itemsKey]
	if !exists || rawItems == nil {
		return false, nil
	}
	items, ok := rawItems.([]any)
	if !ok {
		return false, nil
	}

	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	if len(items) == 0 {
		if _, err := fmt.Fprintln(table, "NO RESULTS"); err != nil {
			return true, err
		}
	} else {
		if _, err := fmt.Fprintln(table, strings.Join(spec.headers, "\t")); err != nil {
			return true, err
		}
		for _, raw := range items {
			object, ok := raw.(map[string]any)
			if !ok {
				return false, nil
			}
			cells := spec.row(object)
			for index, cell := range cells {
				cells[index] = sanitizeTerminalRawText(cell)
			}
			if _, err := fmt.Fprintln(table, strings.Join(cells, "\t")); err != nil {
				return true, err
			}
		}
	}
	if _, err := fmt.Fprintln(table); err != nil {
		return true, err
	}
	if total, hasTotal := payload["total"]; hasTotal && total != nil {
		if _, err := fmt.Fprintf(table, "TOTAL\t%s\n", tableCellText(total)); err != nil {
			return true, err
		}
	}
	metadata := [][2]string{
		{"API_VERSION", result.APIVersion},
		{"OPERATION_ID", result.OperationID},
		{"REQUEST_ID", result.RequestID},
		{"COMPLETE", fmt.Sprintf("%t", result.ResultMeta.Complete)},
	}
	if result.ResultMeta.Reason != "" {
		metadata = append(metadata, [2]string{"REASON", result.ResultMeta.Reason})
	}
	if result.ResultMeta.NextCommand != "" {
		metadata = append(metadata, [2]string{"NEXT_COMMAND", result.ResultMeta.NextCommand})
	}
	for _, entry := range metadata {
		if _, err := fmt.Fprintf(table, "%s\t%s\n", entry[0], entry[1]); err != nil {
			return true, err
		}
	}
	return true, table.Flush()
}

func envTableCell(value any) string {
	text := strings.TrimSpace(tableCellText(value))
	if text == "" {
		return "-"
	}
	return text
}

func tableCellText(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		return fmt.Sprintf("%t", typed)
	default:
		content, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(content)
	}
}
