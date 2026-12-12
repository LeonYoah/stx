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
	"net/url"
	"strconv"
	"strings"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func newClusterK8sPodLogsCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, mode, since, filter string
	var tailLines int
	var contextLines int
	var previous, regex bool
	command := &cobra.Command{
		Use:     "k8s-pod-logs <id> <pod>",
		Short:   "Fetch Kubernetes pod logs",
		Long:    "Fetch Kubernetes pod logs with previous-container, time, filter, and context support. Table and raw output print log lines directly.",
		Example: "stx cluster k8s-pod-logs 1 seatunnel-worker-0 --previous --filter \"OutOfDirectMemoryError|OOM\" --regex --context 2",
		Args:    usageArgs(cobra.ExactArgs(2)),
		RunE: func(command *cobra.Command, args []string) error {
			clusterID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			if tailLines < 0 {
				return clioutput.NewError(clioutput.CodeUsage, "--tail-lines must not be negative", clioutput.ExitUsage, false)
			}
			if contextLines < 0 {
				return clioutput.NewError(clioutput.CodeUsage, "--context must not be negative", clioutput.ExitUsage, false)
			}
			podName := strings.TrimSpace(args[1])
			if podName == "" {
				return clioutput.NewError(clioutput.CodeUsage, "pod name is required", clioutput.ExitUsage, false)
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			if err := checkSpecialOperation(command, client, "cluster.k8s-pod-logs"); err != nil {
				return err
			}
			query := url.Values{}
			if tailLines > 0 {
				query.Set("tail_lines", strconv.Itoa(tailLines))
			}
			if strings.TrimSpace(mode) != "" && strings.TrimSpace(mode) != "tail" {
				query.Set("mode", strings.TrimSpace(mode))
			}
			if previous {
				query.Set("previous", "true")
			}
			if strings.TrimSpace(since) != "" {
				query.Set("since", strings.TrimSpace(since))
			}
			if strings.TrimSpace(filter) != "" {
				query.Set("filter", strings.TrimSpace(filter))
			}
			if regex {
				query.Set("regex", "true")
			}
			if contextLines > 0 {
				query.Set("context", strconv.Itoa(contextLines))
			}
			endpoint := fmt.Sprintf("/api/v1/clusters/%d/k8s/pods/%s/logs", clusterID, url.PathEscape(podName))
			if encoded := query.Encode(); encoded != "" {
				endpoint += "?" + encoded
			}
			var data struct {
				Logs string `json:"logs"`
			}
			requestID, err := client.Request(command.Context(), "GET", endpoint, nil, &data)
			if err != nil {
				return err
			}
			options, err := clioutput.OptionsFromCommand(command)
			if err != nil {
				return err
			}
			structuredOutput := explicitStructuredOutputRequested(command)
			if structuredOutput && (options.Format == clioutput.FormatJSON || options.Format == clioutput.FormatYAML) {
				return renderCommandResultWithRequestID(command, "cluster.k8s-pod-logs", requestID, map[string]any{"logs": data.Logs})
			}
			if _, err := fmt.Fprint(command.OutOrStdout(), data.Logs); err != nil {
				return err
			}
			if data.Logs != "" && !strings.HasSuffix(data.Logs, "\n") {
				_, err = fmt.Fprintln(command.OutOrStdout())
			}
			return err
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().IntVar(&tailLines, "tail-lines", 500, "Line count (tail or head)")
	command.Flags().IntVar(&tailLines, "tail_lines", 500, "Line count (tail or head)")
	_ = command.Flags().MarkHidden("tail_lines")
	command.Flags().StringVar(&mode, "mode", "tail", "Read mode: tail or head")
	command.Flags().BoolVar(&previous, "previous", false, "Read logs from the previous container instance")
	command.Flags().StringVar(&since, "since", "", "Only include logs since this RFC3339 time or positive duration such as 1h")
	command.Flags().StringVar(&filter, "filter", "", "Log filter pattern")
	command.Flags().BoolVar(&regex, "regex", false, "Treat filter as a regular expression")
	command.Flags().IntVar(&contextLines, "context", 0, "Context lines around each match")
	return command
}
