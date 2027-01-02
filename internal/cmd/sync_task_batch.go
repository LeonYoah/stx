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
	"net/http"
	"strings"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func newSyncTaskBatchCommand(provider authStoreProvider) *cobra.Command {
	var action, comment string
	var ids []uint
	var clusterID, parentID uint
	var dryRun, confirmProduction bool
	var options secureWriteOptions

	command := &cobra.Command{
		Use:     "batch",
		Short:   "Run batch actions on sync task definitions",
		Example: "stx sync task batch --action publish --ids 1,2,3 --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			normalizedAction := strings.ToLower(strings.TrimSpace(action))
			switch normalizedAction {
			case "set_cluster", "publish", "enable_schedule", "disable_schedule", "move", "delete":
			default:
				return clioutput.NewError(clioutput.CodeUsage, "action must be one of set_cluster, publish, enable_schedule, disable_schedule, move, delete", clioutput.ExitUsage, false)
			}
			if len(ids) == 0 {
				return clioutput.NewError(clioutput.CodeUsage, "require at least one task ID via --ids", clioutput.ExitUsage, false)
			}
			if normalizedAction == "set_cluster" && clusterID == 0 {
				return clioutput.NewError(clioutput.CodeUsage, "set_cluster requires --cluster-id", clioutput.ExitUsage, false)
			}
			if normalizedAction == "move" && parentID == 0 {
				return clioutput.NewError(clioutput.CodeUsage, "move requires --parent-id", clioutput.ExitUsage, false)
			}
			if !dryRun && !options.confirmed {
				return clioutput.NewError(clioutput.CodeConflict, "batch task mutation requires --confirm or --dry-run", clioutput.ExitConflict, false)
			}

			body := map[string]any{
				"action":   normalizedAction,
				"task_ids": ids,
				"dry_run":  dryRun,
			}
			if clusterID > 0 {
				body["cluster_id"] = clusterID
			}
			if parentID > 0 {
				body["parent_id"] = parentID
			}
			if strings.TrimSpace(comment) != "" {
				body["comment"] = strings.TrimSpace(comment)
			}
			if confirmProduction || (!dryRun && options.confirmed) {
				body["confirm_production"] = true
			}

			const op = "sync.task.batch"
			if dryRun {
				client, err := clientForNamespace(provider, options.namespace)
				if err != nil {
					return err
				}
				var data any
				requestID, err := client.Request(cmd.Context(), http.MethodPost, "/api/v1/sync/tasks/batch", body, &data)
				if err != nil {
					return err
				}
				return renderCommandResultWithRequestID(cmd, op, requestID, data)
			}

			desc := fmt.Sprintf("Batch %s on %d sync tasks", normalizedAction, len(ids))
			client, headers, err := prepareSecureWrite(cmd, provider, op, &options, desc)
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(cmd.Context(), http.MethodPost, "/api/v1/sync/tasks/batch", body, headers, &data)
			if err != nil {
				return handleSecureWriteError(cmd, op, err)
			}
			return renderCommandResultWithRequestID(cmd, op, requestID, data)
		},
	}

	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&action, "action", "", "Batch action: set_cluster, publish, enable_schedule, disable_schedule, move, delete")
	command.Flags().UintSliceVar(&ids, "ids", nil, "Task IDs, comma separated")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "Target cluster ID for set_cluster")
	command.Flags().UintVar(&parentID, "parent-id", 0, "Target folder ID for move")
	command.Flags().StringVar(&comment, "comment", "", "Version comment for publish")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "Preview eligible and skipped tasks without writing")
	command.Flags().BoolVar(&confirmProduction, "confirm-production", false, "Explicitly confirm changes on production clusters")
	return command
}
