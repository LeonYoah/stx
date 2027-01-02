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
	"io"
	"net/http"
	"os"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

const bundleRoute = "/api/v1/sync/bundles/"

func newSyncBundleCommand(provider authStoreProvider) *cobra.Command {
	root := &cobra.Command{Use: "bundle", Short: "Export and import sync task bundles"}
	root.PersistentFlags().Bool("json", false, "Use JSON output")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if enabled, _ := cmd.Flags().GetBool("json"); enabled && cmd.Flag("output") != nil {
			return cmd.Flags().Set("output", "json")
		}
		return nil
	}
	var ids []uint
	var all, includeVariableValues bool
	var output, namespace string
	export := &cobra.Command{Use: "export", Short: "Export tasks or folders including descendants", Example: "stx sync bundle export --ids 4,8 -o tasks.json", Args: usageArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		if all == (len(ids) > 0) {
			return clioutput.NewError(clioutput.CodeUsage, "choose --ids or --all", clioutput.ExitUsage, false)
		}
		client, err := clientForNamespace(provider, namespace)
		if err != nil {
			return err
		}
		reqBody := map[string]any{"ids": ids, "all": all}
		if includeVariableValues {
			reqBody["include_variable_values"] = true
		}
		var data json.RawMessage
		requestID, err := client.Request(cmd.Context(), http.MethodPost, bundleRoute+"export", reqBody, &data)
		if err != nil {
			return err
		}
		if output == "" || output == "-" {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(data)
		}
		f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		var meta struct {
			ValuesOmitted        *bool    `json:"variable_values_omitted"`
			RedactedContentTasks []string `json:"redacted_content_tasks"`
			Entries              []struct {
				Schedule *struct {
					CronExpr string `json:"cron_expr"`
				} `json:"schedule"`
			} `json:"entries"`
		}
		_ = json.Unmarshal(data, &meta)
		valuesOmitted := !includeVariableValues
		if meta.ValuesOmitted != nil {
			valuesOmitted = *meta.ValuesOmitted
		}
		scheduledCount := 0
		for _, entry := range meta.Entries {
			if entry.Schedule != nil && entry.Schedule.CronExpr != "" {
				scheduledCount++
			}
		}
		result := map[string]any{
			"file":                    output,
			"variable_values_omitted": valuesOmitted,
		}
		if scheduledCount > 0 {
			result["scheduled_task_count"] = scheduledCount
		}
		if len(meta.RedactedContentTasks) > 0 {
			result["redacted_content_tasks"] = meta.RedactedContentTasks
		}
		return renderCommandResultWithRequestID(cmd, "sync.bundle.export", requestID, result)
	}}
	export.Flags().UintSliceVar(&ids, "ids", nil, "Task and folder IDs, comma separated")
	export.Flags().BoolVar(&all, "all", false, "Export all visible tasks")
	export.Flags().BoolVar(&includeVariableValues, "include-variable-values", false, "Include dev/test/prod values for referenced non-secret shared variables")
	export.Flags().StringVarP(&output, "file", "o", "", "New file, defaults to stdout")
	export.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	root.AddCommand(export, newBundleImportCommand(provider, true), newBundleImportCommand(provider, false))
	return root
}

func newBundleImportCommand(provider authStoreProvider, preview bool) *cobra.Command {
	var file, conflict string
	var cluster, parent uint
	var dry, importVariableValues bool
	var options secureWriteOptions
	name := "import"
	example := "stx sync bundle import -f tasks.json --conflict rename --confirm"
	if preview {
		name = "preflight"
		example = "stx sync bundle preflight -f tasks.json --json"
	}
	cmd := &cobra.Command{Use: name, Short: "Check a task bundle before importing drafts", Example: example, Args: usageArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		if file == "" || conflict != "skip" && conflict != "rename" && conflict != "overwrite" {
			return clioutput.NewError(clioutput.CodeUsage, "require -f and a valid --conflict strategy", clioutput.ExitUsage, false)
		}
		if !preview && !dry && !options.confirmed {
			return clioutput.NewError(clioutput.CodeConflict, "import requires --confirm or --dry-run", clioutput.ExitConflict, false)
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		const maxSize = 32 << 20
		raw, err := io.ReadAll(io.LimitReader(f, maxSize+1))
		if err != nil {
			return err
		}
		if len(raw) > maxSize || !json.Valid(raw) {
			return clioutput.NewError(clioutput.CodeUsage, "expected JSON task bundle up to 32 MiB", clioutput.ExitUsage, false)
		}
		body := map[string]any{"bundle": json.RawMessage(raw), "cluster_id": cluster, "parent_id": parent, "conflict": conflict}
		if importVariableValues {
			body["import_variable_values"] = true
		}
		client, err := clientForNamespace(provider, options.namespace)
		if err != nil {
			return err
		}
		var summary map[string]any
		id, err := client.Request(cmd.Context(), http.MethodPost, bundleRoute+"preflight", body, &summary)
		if err != nil {
			return err
		}
		if preview || dry {
			return renderCommandResultWithRequestID(cmd, "sync.bundle.preflight", id, summary)
		}
		const op = "sync.bundle.import"
		promptDesc := "Import task drafts with conflict policy: " + conflict
		if warn, _ := summary["prod_overwrite_warning"].(bool); warn {
			promptDesc = "Overwrite existing tasks on production cluster with conflict policy: " + conflict
		}
		client, headers, err := prepareSecureWrite(cmd, provider, op, &options, promptDesc)
		if err != nil {
			return err
		}
		body["preflight"] = summary["preflight"]
		body["confirm"] = true
		var data any
		id, err = client.RequestWithHeaders(cmd.Context(), http.MethodPost, bundleRoute+"import", body, headers, &data)
		if err != nil {
			return handleSecureWriteError(cmd, op, err)
		}
		return renderCommandResultWithRequestID(cmd, op, id, data)
	}}
	if preview {
		cmd.Flags().StringVar(&options.namespace, "namespace", "", "Local namespace to use")
	} else {
		addSecureWriteFlags(cmd, &options)
		cmd.Flags().BoolVar(&dry, "dry-run", false, "Run read-only preflight")
	}
	cmd.Flags().String("format", "", "Alias for --output")
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON task bundle")
	cmd.Flags().UintVar(&cluster, "cluster", 0, "Destination cluster ID (0 = leave unbound)")
	cmd.Flags().UintVar(&parent, "parent", 0, "Destination folder ID (default root)")
	cmd.Flags().StringVar(&conflict, "conflict", "skip", "skip, rename or overwrite")
	cmd.Flags().BoolVar(&importVariableValues, "import-variable-values", false, "Create missing non-secret shared variable values from the bundle (never overwrites existing)")
	return cmd
}
