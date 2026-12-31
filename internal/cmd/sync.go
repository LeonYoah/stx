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
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func addSyncWriteCommands(root *cobra.Command, storeProvider authStoreProvider) {
	syncCommand := childCommand(root, "sync")
	if syncCommand == nil {
		panic("generated sync command is missing")
	}

	syncCommand.AddCommand(newSyncBundleCommand(storeProvider))
	taskCommand := childCommand(syncCommand, "task")
	if taskCommand == nil {
		panic("generated sync task command is missing")
	}
	taskCommand.AddCommand(
		newSyncTaskCreateCommand(storeProvider),
		newSyncTaskUpdateCommand(storeProvider),
		newSyncTaskPermissionsCommand(storeProvider),
		newSyncTaskPublishCommand(storeProvider),
		newSyncTaskValidateCommand(storeProvider),
		newSyncTaskTestConnectionsCommand(storeProvider),
		newSyncTaskDAGCommand(storeProvider),
		newSyncTaskPreviewCommand(storeProvider),
		newSyncTaskPreviewSaveModeCommand(storeProvider),
		newSyncTaskSubmitCommand(storeProvider),
	)

	dolphinCommand := childCommand(taskCommand, "dolphin")
	if dolphinCommand == nil {
		dolphinCommand = &cobra.Command{Use: "dolphin", Short: "STX DolphinScheduler commands"}
		taskCommand.AddCommand(dolphinCommand)
	}
	dolphinCommand.AddCommand(newSyncTaskDolphinPushCommand(storeProvider))

	alertCommand := childCommand(taskCommand, "alert")
	if alertCommand == nil {
		alertCommand = &cobra.Command{Use: "alert", Short: "Job alert configuration of a sync task"}
		taskCommand.AddCommand(alertCommand)
	}
	alertCommand.AddCommand(newSyncTaskAlertSetCommand(storeProvider))

	eventChannelCommand := childCommand(syncCommand, "event-channel")
	if eventChannelCommand == nil {
		eventChannelCommand = &cobra.Command{Use: "event-channel", Short: "SeaTunnel event report channel commands"}
		syncCommand.AddCommand(eventChannelCommand)
	}
	eventChannelCommand.AddCommand(newSyncEventChannelUpdateCommand(storeProvider))

	schedulerCommand := childCommand(syncCommand, "scheduler")
	if schedulerCommand == nil {
		schedulerCommand = &cobra.Command{Use: "scheduler", Short: "STX scheduler connection commands"}
		syncCommand.AddCommand(schedulerCommand)
	}
	connectionCommand := childCommand(schedulerCommand, "connection")
	if connectionCommand == nil {
		connectionCommand = &cobra.Command{Use: "connection", Short: "STX scheduler connection commands"}
		schedulerCommand.AddCommand(connectionCommand)
	}
	connectionCommand.AddCommand(
		newSchedulerConnectionCreateCommand(storeProvider),
		newSchedulerConnectionTestCommand(storeProvider),
		newSchedulerConnectionUpdateCommand(storeProvider),
	)

	root.AddCommand(newJobGuardCommand())

	versionCommand := childCommand(taskCommand, "version")
	if versionCommand == nil {
		panic("generated sync task version command is missing")
	}
	versionCommand.AddCommand(
		newSyncTaskVersionRollbackCommand(storeProvider),
	)

	jobCommand := childCommand(syncCommand, "job")
	if jobCommand == nil {
		panic("generated sync job command is missing")
	}
	jobCommand.AddCommand(
		newSyncJobLogsDownloadCommand(storeProvider),
		newSyncJobCancelCommand(storeProvider),
		newSyncJobForceStopCommand(storeProvider),
		newSyncJobCancelByRefCommand(storeProvider),
		newSyncJobRecoverCommand(storeProvider),
	)

	variableCommand := childCommand(syncCommand, "variable")
	if variableCommand == nil {
		panic("generated sync variable command is missing")
	}
	variableCommand.AddCommand(
		newSyncVariableCreateCommand(storeProvider),
		newSyncVariableUpdateCommand(storeProvider),
		newSyncVariableReplaceCommand(storeProvider),
	)

	pluginCommand := childCommand(syncCommand, "plugin")
	if pluginCommand == nil {
		pluginCommand = &cobra.Command{
			Use:   "plugin",
			Short: "STX sync plugin commands",
		}
		syncCommand.AddCommand(pluginCommand)
	}
	pluginCommand.AddCommand(
		newSyncPluginListCommand(storeProvider),
		newSyncPluginOptionsCommand(storeProvider),
		newSyncPluginTemplateCommand(storeProvider),
		newSyncPluginEnumValuesCommand(storeProvider),
		newSyncPluginEnumCatalogCommand(storeProvider),
	)

	curatedCommand := childCommand(syncCommand, "curated")
	if curatedCommand == nil {
		curatedCommand = &cobra.Command{
			Use:   "curated",
			Short: "STX sync curated template commands",
		}
		syncCommand.AddCommand(curatedCommand)
	}
	curatedCommand.AddCommand(
		newSyncCuratedListCommand(storeProvider),
		newSyncCuratedCreateCommand(storeProvider),
		newSyncCuratedUpdateCommand(storeProvider),
		newSyncCuratedForkCommand(storeProvider),
		newSyncCuratedRenderCommand(storeProvider),
		newSyncCuratedParseComboCommand(storeProvider),
	)
}

func newSyncTaskPermissionsCommand(storeProvider authStoreProvider) *cobra.Command {
	command := &cobra.Command{
		Use:   "permissions",
		Short: "View or update sync task sharing permissions",
		Long:  "View or update whether a task is public and which users may collaborate on it.",
	}
	command.AddCommand(
		newSyncTaskPermissionsGetCommand(storeProvider),
		newSyncTaskPermissionsUpdateCommand(storeProvider),
	)
	return command
}

func newSyncTaskPermissionsGetCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace string

	command := &cobra.Command{
		Use:     "get <id>",
		Short:   "Get sync task sharing permissions",
		Example: "stx sync task permissions get 1",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			operationID := "sync.task.permissions.get"
			if err := checkSpecialOperation(command, client, operationID); err != nil {
				return err
			}

			var data any
			requestID, err := client.Request(command.Context(), http.MethodGet, fmt.Sprintf("/api/v1/sync/tasks/%d/permissions", taskID), nil, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	return command
}

func newSyncTaskPermissionsUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var public, private, clearCollaborators bool
	var accessLevel string
	var collaboratorIDs []uint

	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update sync task sharing permissions",
		Long:    "Replace the sharing level and/or collaborator list for a sync task. Only the owner or an administrator may change these fields.",
		Example: "stx sync task permissions update 1 --access-level public_editable --collaborator-id 2 --collaborator-id 3 --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			if public && private {
				return clioutput.NewError(clioutput.CodeUsage, "--public and --private cannot be used together", clioutput.ExitUsage, false)
			}
			accessLevelChanged := command.Flags().Changed("access-level")
			normalizedAccessLevel := strings.ToLower(strings.TrimSpace(accessLevel))
			if accessLevelChanged {
				switch normalizedAccessLevel {
				case "private", "public_readonly", "public_editable":
				default:
					return clioutput.NewError(clioutput.CodeUsage, "--access-level must be one of private, public_readonly, or public_editable", clioutput.ExitUsage, false)
				}
				if public || private {
					return clioutput.NewError(clioutput.CodeUsage, "--access-level cannot be used with --public or --private", clioutput.ExitUsage, false)
				}
			}
			if clearCollaborators && command.Flags().Changed("collaborator-id") {
				return clioutput.NewError(clioutput.CodeUsage, "--clear-collaborators cannot be used with --collaborator-id", clioutput.ExitUsage, false)
			}
			if !accessLevelChanged && !public && !private && !command.Flags().Changed("collaborator-id") && !clearCollaborators {
				return clioutput.NewError(clioutput.CodeUsage, "one of --access-level, --public, --private, --collaborator-id, or --clear-collaborators is required", clioutput.ExitUsage, false)
			}

			operationID := "sync.task.permissions.update"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "修改工作台任务的共享级别或协作者列表，不会修改任务正文。")
			if err != nil {
				return err
			}

			body := make(map[string]any, 3)
			if accessLevelChanged {
				body["access_level"] = normalizedAccessLevel
			}
			if public || private {
				body["is_public"] = public
			}
			if clearCollaborators {
				body["collaborator_ids"] = []uint{}
			} else if command.Flags().Changed("collaborator-id") {
				body["collaborator_ids"] = collaboratorIDs
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPut, fmt.Sprintf("/api/v1/sync/tasks/%d/permissions", taskID), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&accessLevel, "access-level", "", "Set the sharing level: private, public_readonly, or public_editable")
	command.Flags().BoolVar(&public, "public", false, "Make the task visible to all users (read-only unless --access-level is used)")
	command.Flags().BoolVar(&private, "private", false, "Make the task visible only to permitted users")
	command.Flags().UintSliceVar(&collaboratorIDs, "collaborator-id", nil, "Replace collaborators with this user ID; repeat the flag for multiple users")
	command.Flags().BoolVar(&clearCollaborators, "clear-collaborators", false, "Remove all collaborators")
	return command
}

func newSyncTaskCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, nodeType, description, configFile, contentFormat, mode, definitionFile string
	var clusterID uint
	var parentID uint

	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a sync task or folder",
		Long:    "Create a sync task node in the workspace. Supported types are 'file' and 'folder'.",
		Example: "stx sync task create --name my-task --cluster-id 1 --config-file task.conf --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return clioutput.NewError(clioutput.CodeUsage, "--name is required", clioutput.ExitUsage, false)
			}
			content := ""
			if strings.TrimSpace(configFile) != "" {
				data, err := os.ReadFile(configFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read config file", clioutput.ExitUsage, false)
				}
				content = string(data)
			}

			definition := map[string]any{
				"execution_mode":          "cluster",
				"preview_mode":            "unified",
				"preview_output_format":   "hocon",
				"preview_row_limit":       100,
				"preview_timeout_minutes": 10,
			}
			if strings.TrimSpace(definitionFile) != "" {
				defData, err := os.ReadFile(definitionFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read definition file", clioutput.ExitUsage, false)
				}
				if err := json.Unmarshal(defData, &definition); err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "decode definition file", clioutput.ExitUsage, false)
				}
			}

			body := map[string]any{
				"name":           name,
				"node_type":      nodeType,
				"description":    description,
				"cluster_id":     clusterID,
				"mode":           mode,
				"content_format": contentFormat,
				"content":        content,
				"definition":     definition,
			}
			if command.Flags().Changed("parent-id") {
				body["parent_id"] = parentID
			}

			operationID := "sync.task.create"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "创建同步任务或目录节点。")
			if err != nil {
				return err
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/sync/tasks", body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Task or folder name")
	command.Flags().StringVar(&nodeType, "type", "file", "Node type: file or folder")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "Associated SeaTunnel cluster ID")
	command.Flags().UintVar(&parentID, "parent-id", 0, "Parent folder ID")
	command.Flags().StringVar(&description, "description", "", "Task description")
	command.Flags().StringVar(&configFile, "config-file", "", "Path to SeaTunnel V2 configuration file (.conf/.json/.yaml)")
	command.Flags().StringVar(&contentFormat, "content-format", "hocon", "Configuration content format (hocon/json)")
	command.Flags().StringVar(&mode, "mode", "batch", "Job execution mode: batch or streaming")
	command.Flags().StringVar(&definitionFile, "definition-file", "", "Path to JSON file containing task definition options")
	return command
}

func newSyncTaskUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, description, configFile, contentFormat, mode, definitionFile string
	var clusterID uint

	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update a sync task",
		Long:    "Update properties or configuration content of an existing sync task.",
		Example: "stx sync task update 1 --name updated-task --config-file new.conf --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}

			operationID := "sync.task.update"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "更新同步任务的基础信息或配置内容。")
			if err != nil {
				return err
			}

			var existing struct {
				Name          string         `json:"name"`
				Description   string         `json:"description"`
				ClusterID     uint           `json:"cluster_id"`
				NodeType      string         `json:"node_type"`
				ParentID      *uint          `json:"parent_id"`
				Mode          string         `json:"mode"`
				ContentFormat string         `json:"content_format"`
				Content       string         `json:"content"`
				Definition    map[string]any `json:"definition"`
			}
			_, _ = client.Request(command.Context(), http.MethodGet, fmt.Sprintf("/api/v1/sync/tasks/%d", taskID), nil, &existing)

			body := map[string]any{
				"name":           existing.Name,
				"description":    existing.Description,
				"cluster_id":     existing.ClusterID,
				"node_type":      existing.NodeType,
				"mode":           existing.Mode,
				"content_format": existing.ContentFormat,
				"content":        existing.Content,
				"definition":     existing.Definition,
			}
			if existing.ParentID != nil {
				body["parent_id"] = *existing.ParentID
			}

			if command.Flags().Changed("name") {
				body["name"] = name
			}
			if command.Flags().Changed("description") {
				body["description"] = description
			}
			if command.Flags().Changed("cluster-id") {
				body["cluster_id"] = clusterID
			}
			if command.Flags().Changed("mode") {
				body["mode"] = mode
			}
			if command.Flags().Changed("content-format") {
				body["content_format"] = contentFormat
			}
			if strings.TrimSpace(configFile) != "" {
				data, err := os.ReadFile(configFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read config file", clioutput.ExitUsage, false)
				}
				body["content"] = string(data)
			}
			if strings.TrimSpace(definitionFile) != "" {
				defData, err := os.ReadFile(definitionFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read definition file", clioutput.ExitUsage, false)
				}
				var definition map[string]any
				if err := json.Unmarshal(defData, &definition); err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "decode definition file", clioutput.ExitUsage, false)
				}
				body["definition"] = definition
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPut, fmt.Sprintf("/api/v1/sync/tasks/%d", taskID), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Task name")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "Associated SeaTunnel cluster ID")
	command.Flags().StringVar(&description, "description", "", "Task description")
	command.Flags().StringVar(&configFile, "config-file", "", "Path to SeaTunnel V2 configuration file")
	command.Flags().StringVar(&contentFormat, "content-format", "hocon", "Configuration content format")
	command.Flags().StringVar(&mode, "mode", "batch", "Job execution mode: batch or streaming")
	command.Flags().StringVar(&definitionFile, "definition-file", "", "Path to JSON file containing task definition options")
	return command
}

func newSyncTaskPublishCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var comment string

	command := &cobra.Command{
		Use:     "publish <id>",
		Short:   "Publish a sync task version",
		Long:    "Freeze current sync task configuration into a new immutable historical version.",
		Example: "stx sync task publish 1 --comment 'Release v1.0' --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}

			body := map[string]any{"comment": comment}
			operationID := "sync.task.publish"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "将当前任务配置冻结发布为一个新的历史版本。")
			if err != nil {
				return err
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/publish", taskID), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&comment, "comment", "", "Publish commit comment or release note")
	return command
}

func newSyncTaskValidateCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, configFile string
	command := &cobra.Command{
		Use:     "validate <id>",
		Short:   "Validate a sync task configuration",
		Long:    "Validate whether a sync task configuration conforms to SeaTunnel grammar and plugin schemas.",
		Example: "stx sync task validate 1",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			var body any
			if strings.TrimSpace(configFile) != "" {
				data, err := os.ReadFile(configFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read config file", clioutput.ExitUsage, false)
				}
				body = map[string]any{"draft": map[string]any{"content": string(data)}}
			}

			var data any
			operationID := "sync.task.validate"
			requestID, err := client.Request(command.Context(), http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/validate", taskID), body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&configFile, "config-file", "", "Optional configuration file to validate instead of saved content")
	return command
}

func newSyncTaskTestConnectionsCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, configFile string
	var eventsJSON bool
	command := &cobra.Command{
		Use:     "test-connections <id>",
		Short:   "Test data source connections in a sync task",
		Long:    "Proactively test reachability and authentication for all source and sink data sources in the task.",
		Example: "stx sync task test-connections 1",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			var body any
			if strings.TrimSpace(configFile) != "" {
				data, err := os.ReadFile(configFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read config file", clioutput.ExitUsage, false)
				}
				body = map[string]any{"draft": map[string]any{"content": string(data)}}
			}

			events := clioutput.NewTextEventWriter(command.ErrOrStderr())
			if eventsJSON {
				events = clioutput.NewEventWriter(command.ErrOrStderr())
			}
			return runSyncConnectionTest(command, client, events, taskID, body)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&configFile, "config-file", "", "Optional configuration file to test instead of saved content")
	command.Flags().BoolVar(&eventsJSON, "events-json", false, "Emit progress as NDJSON events on stderr (default: plain human-readable text)")
	return command
}

func newSyncTaskDAGCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, configFile string
	var eventsJSON bool
	command := &cobra.Command{
		Use:     "dag <id>",
		Short:   "Get DAG graph for a sync task",
		Long:    "Parse and generate visual Directed Acyclic Graph (DAG) nodes and edges for the sync task.",
		Example: "stx sync task dag 1",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			var body any
			if strings.TrimSpace(configFile) != "" {
				data, err := os.ReadFile(configFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read config file", clioutput.ExitUsage, false)
				}
				body = map[string]any{"draft": map[string]any{"content": string(data)}}
			}

			events := clioutput.NewTextEventWriter(command.ErrOrStderr())
			if eventsJSON {
				events = clioutput.NewEventWriter(command.ErrOrStderr())
			}
			return runSyncAnalysis(command, client, events, syncDAGAnalysisSpec(taskID), body)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&configFile, "config-file", "", "Optional configuration file to parse instead of saved content")
	command.Flags().BoolVar(&eventsJSON, "events-json", false, "Emit progress as NDJSON events on stderr (default: plain human-readable text)")
	return command
}

func newSyncTaskPreviewCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var rowLimit, timeoutMinutes int
	var wait, noFollowLogs, eventsJSON bool
	var timeoutRaw, previewMode, logMode string
	var observationTimeout time.Duration

	command := &cobra.Command{
		Use:     "preview <id>",
		Short:   "Start a preview sampling session for a sync task",
		Long:    "Execute a lightweight sampling run to preview transformed and extracted records before submitting.",
		Example: "stx sync task preview 1 --mode unified --row-limit 10 --wait --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			resolvedLogMode, err := resolveCLILogMode(command, logMode, noFollowLogs)
			if err != nil {
				return err
			}

			body := map[string]any{
				"row_limit":       rowLimit,
				"timeout_minutes": timeoutMinutes,
			}
			if trimmedMode := strings.TrimSpace(previewMode); trimmedMode != "" {
				body["mode"] = trimmedMode
			}

			operationID := "sync.task.preview"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "启动一次轻量数据抽样预览会话，消耗短暂的引擎计算资源。")
			if err != nil {
				return err
			}

			var data syncJobWaitResult
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/preview", taskID), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}

			if wait && data.ID != 0 {
				timeout, parseErr := parseCLIWaitTimeout(timeoutRaw)
				if parseErr != nil {
					return parseErr
				}
				if timeout == 0 {
					timeout = 10 * time.Minute
				}
				waitEvents := clioutput.NewTextEventWriter(command.ErrOrStderr())
				if eventsJSON {
					waitEvents = clioutput.NewEventWriter(command.ErrOrStderr())
				}
				_ = waitEvents.Emit(clioutput.Event{
					Event:       "job_wait",
					OperationID: operationID,
					RequestID:   requestID,
					Level:       "info",
					Message:     fmt.Sprintf("waiting for preview job %d", data.ID),
				})
				return waitSyncJob(command, client, operationID, data, syncJobWaitConfig{
					Mode:               "batch",
					Timeout:            timeout,
					ObservationTimeout: observationTimeout,
					CloseJob:           false,
					FollowLogs:         resolvedLogMode == cliLogModeStream,
					LogMode:            resolvedLogMode,
					EventsJSON:         eventsJSON,
				})
			}

			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&previewMode, "mode", "", "Preview derivation mode: unified, source, or transform (default: task/server default unified)")
	command.Flags().IntVar(&rowLimit, "row-limit", 10, "Maximum number of rows to sample")
	command.Flags().IntVar(&timeoutMinutes, "timeout-minutes", 2, "Preview session timeout in minutes")
	command.Flags().BoolVar(&wait, "wait", false, "Poll GET /api/v1/sync/jobs/{id} until the preview job finishes")
	command.Flags().StringVar(&timeoutRaw, "timeout", "", "Optional --wait ceiling such as 30m; omit to use preview defaults")
	command.Flags().DurationVar(&observationTimeout, "observation-timeout", defaultJobObservationTimeout, "Fail --wait when sync_state stays stale longer than this; 0 disables")
	command.Flags().StringVar(&logMode, "log-mode", cliLogModeStream, "Job log mode while --wait is active: stream, on-failure, or summary")
	command.Flags().BoolVar(&noFollowLogs, "no-follow-logs", false, "Disable incremental job log streaming on stderr while --wait is active (alias of --log-mode summary)")
	command.Flags().BoolVar(&eventsJSON, "events-json", false, "Emit --wait progress/logs as NDJSON events on stderr (default: plain human-readable text)")
	return command
}

func newSyncTaskPreviewSaveModeCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, configFile string
	var clusterID uint
	var eventsJSON bool

	command := &cobra.Command{
		Use:     "preview-savemode <id>",
		Short:   "Preview sink SaveMode SQL and actions for a sync task",
		Long:    "Inspect generated DDL, table-drop, or table-create SQL generated by SeaTunnel sink SaveMode.",
		Example: "stx sync task preview-savemode 1 --cluster-id 1",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			if clusterID == 0 {
				clusterID = 1
			}

			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			body := map[string]any{
				"cluster_id": clusterID,
			}
			if strings.TrimSpace(configFile) != "" {
				data, err := os.ReadFile(configFile)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeUsage, "read config file", clioutput.ExitUsage, false)
				}
				body["draft"] = map[string]any{"content": string(data)}
			}

			events := clioutput.NewTextEventWriter(command.ErrOrStderr())
			if eventsJSON {
				events = clioutput.NewEventWriter(command.ErrOrStderr())
			}
			return runSyncAnalysis(command, client, events, syncSinkSaveModeAnalysisSpec(taskID), body)
		},
	}
	command.Flags().BoolVar(&eventsJSON, "events-json", false, "Emit progress as NDJSON events on stderr (default: plain human-readable text)")
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().UintVar(&clusterID, "cluster-id", 1, "Target SeaTunnel cluster ID")
	command.Flags().StringVar(&configFile, "config-file", "", "Optional configuration file to test")
	return command
}

func newSyncTaskSubmitCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var wait, closeJobFlag, noFollowLogs, eventsJSON bool
	var timeoutRaw, externalRef, scheduleTime, appOverridesFile, logMode string
	var observationTimeout time.Duration
	var varFlags []string

	command := &cobra.Command{
		Use:     "submit <id>",
		Short:   "Submit a sync task to execute on the cluster",
		Long:    "Submit a SeaTunnel synchronization task to the assigned cluster and create an active job instance.",
		Example: "stx sync task submit 1 --wait --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			resolvedLogMode, err := resolveCLILogMode(command, logMode, noFollowLogs)
			if err != nil {
				return err
			}
			variables, err := parseVarFlags(varFlags)
			if err != nil {
				return err
			}
			if _, err := parseCLIScheduleTime(scheduleTime); err != nil {
				return err
			}

			operationID := "sync.task.submit"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "提交分布式 SeaTunnel 作业运行，占用集群 Worker 槽位与资源。")
			if err != nil {
				return err
			}

			explicitCloseJob := command.Flags().Changed("close-job")
			closeJob := wait
			if explicitCloseJob {
				closeJob = closeJobFlag
			}
			timeout, err := parseCLIWaitTimeout(timeoutRaw)
			if err != nil {
				return err
			}

			body := map[string]any{}
			if len(variables) > 0 {
				body["variables"] = variables
			}
			if strings.TrimSpace(externalRef) != "" {
				body["external_ref"] = strings.TrimSpace(externalRef)
			}
			if strings.TrimSpace(scheduleTime) != "" {
				body["schedule_time"] = strings.TrimSpace(scheduleTime)
			}
			if explicitCloseJob {
				body["close_job"] = closeJob
			}
			if strings.TrimSpace(appOverridesFile) != "" {
				if err := setJSONFileValue(body, "application_overrides", appOverridesFile); err != nil {
					return err
				}
			}

			var pipe *os.File
			if explicitCloseJob && closeJob && strings.TrimSpace(externalRef) != "" {
				pipe, err = startJobGuard(client, externalRef)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeServer, "start job guard: "+err.Error(), clioutput.ExitServer, false)
				}
				defer writeGuardDone(pipe)
			}

			var data syncJobWaitResult
			requestID, err := submitTaskWithRateLimitRetry(command, client, operationID, taskID, body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			emitWriteOutcomeWarning(command, operationID, requestID, data.ID, data.SubmitSpec, data.ResultPreview)
			mode := data.resolvedMode("")
			if wait && mode == "" {
				mode = loadTaskMode(command.Context(), client, taskID)
			}
			if !explicitCloseJob {
				if wait {
					closeJob = !strings.EqualFold(mode, "streaming")
				} else {
					closeJob = false
				}
			}
			if wait && closeJob && pipe == nil && strings.TrimSpace(externalRef) != "" {
				pipe, err = startJobGuard(client, externalRef)
				if err != nil {
					return clioutput.WrapError(err, clioutput.CodeServer, "start job guard: "+err.Error(), clioutput.ExitServer, false)
				}
				defer writeGuardDone(pipe)
			}

			if wait && data.ID != 0 {
				waitEvents := clioutput.NewTextEventWriter(command.ErrOrStderr())
				if eventsJSON {
					waitEvents = clioutput.NewEventWriter(command.ErrOrStderr())
				}
				_ = waitEvents.Emit(clioutput.Event{
					Event:       "job_wait",
					OperationID: operationID,
					RequestID:   requestID,
					Level:       "info",
					Message:     fmt.Sprintf("waiting for job %d", data.ID),
				})
				return waitSyncJob(command, client, operationID, data, syncJobWaitConfig{
					Mode:               mode,
					Timeout:            timeout,
					ObservationTimeout: observationTimeout,
					CloseJob:           closeJob,
					FollowLogs:         resolvedLogMode == cliLogModeStream,
					LogMode:            resolvedLogMode,
					EventsJSON:         eventsJSON,
					Pipe:               pipe,
				})
			}
			writeGuardDone(pipe)
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().BoolVar(&wait, "wait", false, "Poll GET /api/v1/sync/jobs/{id} until the job reaches the expected state")
	command.Flags().BoolVar(&closeJobFlag, "close-job", false, "Cancel the job when this CLI exits; when omitted with --wait, defaults to false for streaming tasks and true for batch tasks")
	command.Flags().StringVar(&timeoutRaw, "timeout", "", "Optional --wait ceiling such as 6h; omit to wait until the job ends")
	command.Flags().DurationVar(&observationTimeout, "observation-timeout", defaultJobObservationTimeout, "Fail --wait when sync_state stays stale longer than this; 0 disables")
	command.Flags().StringVar(&logMode, "log-mode", cliLogModeStream, "Job log mode while --wait is active: stream, on-failure, or summary")
	command.Flags().BoolVar(&noFollowLogs, "no-follow-logs", false, "Disable incremental job log streaming on stderr while --wait is active (alias of --log-mode summary)")
	command.Flags().BoolVar(&eventsJSON, "events-json", false, "Emit --wait progress/logs as NDJSON events on stderr (default: plain human-readable text)")
	command.Flags().StringVar(&externalRef, "external-ref", "", "External scheduler reference such as ds:{workflowInstance}:{taskCode}")
	command.Flags().StringVar(&scheduleTime, "schedule-time", "", "Reference time as RFC3339 or yyyyMMddHHmmss")
	command.Flags().StringArrayVar(&varFlags, "var", nil, "Runtime Parameters: repeat --var key=value for this run only")
	command.Flags().StringVar(&appOverridesFile, "application-overrides-file", "", "JSON file containing per-run Kubernetes Application overrides")
	return command
}

func newSyncTaskVersionRollbackCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	command := &cobra.Command{
		Use:     "rollback <task_id> <version_id>",
		Short:   "Rollback a sync task to a historical version",
		Long:    "Restore a sync task's draft content from a specific historical version.",
		Example: "stx sync task version rollback 1 2 --confirm",
		Args:    usageArgs(cobra.ExactArgs(2)),
		RunE: func(command *cobra.Command, args []string) error {
			taskID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			versionID, err := parseTaskID(args[1])
			if err != nil {
				return err
			}

			operationID := "sync.task.version.rollback"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "将任务当前草稿内容回滚至指定历史版本。")
			if err != nil {
				return err
			}

			var data any
			path := fmt.Sprintf("/api/v1/sync/tasks/%d/versions/%d/rollback", taskID, versionID)
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, path, map[string]any{}, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	return command
}

func newSyncJobCancelCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var savepoint bool

	command := &cobra.Command{
		Use:     "cancel <id>",
		Short:   "Cancel a running SeaTunnel job",
		Long:    "Request graceful termination of a running SeaTunnel job. Use --savepoint to trigger a savepoint before stopping.",
		Example: "stx sync job cancel 1 --savepoint --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			jobID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}

			operationID := "sync.job.cancel"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "终止集群中正在运行的作业，可指定 --savepoint 保存当前状态。")
			if err != nil {
				return err
			}

			body := map[string]any{"stop_with_savepoint": savepoint}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, fmt.Sprintf("/api/v1/sync/jobs/%d/cancel", jobID), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			if job, ok := data.(map[string]any); ok {
				resultPreview, _ := job["result_preview"].(map[string]any)
				emitWriteOutcomeWarning(command, operationID, requestID, uint(jobID), nil, resultPreview)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().BoolVar(&savepoint, "savepoint", false, "Trigger SeaTunnel Savepoint before stopping the job")
	return command
}

func newSyncJobForceStopCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions

	command := &cobra.Command{
		Use:     "force-stop <id>",
		Short:   "Force a job into canceled",
		Long:    "Send a best-effort stop to the engine, then mark the job canceled without waiting for confirmation. The engine-side job may keep running; check the cluster afterwards.",
		Example: "stx sync job force-stop 1 --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			jobID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}

			operationID := "sync.job.force-stop"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "尽力向引擎发送停止后，不等确认直接把作业标记为已取消；引擎上的作业可能仍在运行，需要到集群确认。")
			if err != nil {
				return err
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, fmt.Sprintf("/api/v1/sync/jobs/%d/force-stop", jobID), map[string]any{}, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	return command
}

func newSyncJobRecoverCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var wait, noFollowLogs, eventsJSON bool
	var timeoutRaw, restoreMode, logMode string
	var observationTimeout time.Duration

	command := &cobra.Command{
		Use:     "recover <id>",
		Short:   "Recover a stopped or failed job from checkpoint or savepoint",
		Long:    "Resume a SeaTunnel job from its last recorded checkpoint or savepoint state.",
		Example: "stx sync job recover 1 --restore-mode auto --wait --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			jobID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			resolvedLogMode, err := resolveCLILogMode(command, logMode, noFollowLogs)
			if err != nil {
				return err
			}
			normalizedRestoreMode := strings.ToLower(strings.TrimSpace(restoreMode))
			switch normalizedRestoreMode {
			case "", "auto", "checkpoint", "savepoint":
			default:
				return clioutput.NewError(clioutput.CodeUsage, "--restore-mode must be one of auto, checkpoint, or savepoint", clioutput.ExitUsage, false)
			}

			operationID := "sync.job.recover"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "从最后 Checkpoint 或 Savepoint 恢复作业，重新提交至集群运行。")
			if err != nil {
				return err
			}

			timeout, err := parseCLIWaitTimeout(timeoutRaw)
			if err != nil {
				return err
			}
			if wait && timeout == 0 {
				timeout = 6 * time.Hour
			}

			body := map[string]any{}
			if normalizedRestoreMode != "" && normalizedRestoreMode != "auto" {
				body["restore_mode"] = normalizedRestoreMode
			}

			var data syncJobWaitResult
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, fmt.Sprintf("/api/v1/sync/jobs/%d/recover", jobID), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			emitWriteOutcomeWarning(command, operationID, requestID, data.ID, data.SubmitSpec, data.ResultPreview)

			if wait && data.ID != 0 {
				waitEvents := clioutput.NewTextEventWriter(command.ErrOrStderr())
				if eventsJSON {
					waitEvents = clioutput.NewEventWriter(command.ErrOrStderr())
				}
				_ = waitEvents.Emit(clioutput.Event{
					Event:       "job_wait",
					OperationID: operationID,
					RequestID:   requestID,
					Level:       "info",
					Message:     fmt.Sprintf("waiting for recovered job %d", data.ID),
				})
				return waitSyncJob(command, client, operationID, data, syncJobWaitConfig{
					Mode:               "batch",
					Timeout:            timeout,
					ObservationTimeout: observationTimeout,
					CloseJob:           false,
					FollowLogs:         resolvedLogMode == cliLogModeStream,
					LogMode:            resolvedLogMode,
					EventsJSON:         eventsJSON,
				})
			}

			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&restoreMode, "restore-mode", "auto", "Restore mode: auto (default: savepoint for savepoint_done, checkpoint for failed/canceled), checkpoint, or savepoint")
	command.Flags().BoolVar(&wait, "wait", false, "Poll GET /api/v1/sync/jobs/{id} until the recovery job finishes")
	command.Flags().StringVar(&timeoutRaw, "timeout", "", "Optional --wait ceiling such as 6h; omit to use recovery defaults")
	command.Flags().DurationVar(&observationTimeout, "observation-timeout", defaultJobObservationTimeout, "Fail --wait when sync_state stays stale longer than this; 0 disables")
	command.Flags().StringVar(&logMode, "log-mode", cliLogModeStream, "Job log mode while --wait is active: stream, on-failure, or summary")
	command.Flags().BoolVar(&noFollowLogs, "no-follow-logs", false, "Disable incremental job log streaming on stderr while --wait is active (alias of --log-mode summary)")
	command.Flags().BoolVar(&eventsJSON, "events-json", false, "Emit --wait progress/logs as NDJSON events on stderr (default: plain human-readable text)")
	return command
}

func newSyncVariableCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var key, value, valueType, description, env string

	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a shared variable",
		Long:    "Define a new shared variable accessible by all synchronization tasks.",
		Example: "stx sync variable create --key DEFAULT_BATCH --value 1000 --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if strings.TrimSpace(key) == "" {
				return clioutput.NewError(clioutput.CodeUsage, "--key is required", clioutput.ExitUsage, false)
			}
			body := map[string]any{
				"key":         key,
				"value":       value,
				"value_type":  valueType,
				"description": description,
			}

			body["env"] = env
			operationID := "sync.variable.create"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "创建共享变量，供所有同步任务引用。")
			if err != nil {
				return err
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/sync/global-variables", body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&env, "env", "", "Shared value (dev, test, prod or empty for common)")
	command.Flags().StringVar(&key, "key", "", "Variable key name")
	command.Flags().StringVar(&value, "value", "", "Variable value string")
	command.Flags().StringVar(&valueType, "type", "string", "Variable type (string/secret)")
	command.Flags().StringVar(&description, "description", "", "Variable description")
	return command
}

func newSyncVariableUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var key, value, valueType, description, env string

	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update a shared variable",
		Long:    "Modify value or description of an existing shared variable.",
		Example: "stx sync variable update 1 --value 2000 --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			varID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}

			body := map[string]any{}
			if command.Flags().Changed("key") {
				body["key"] = key
			}
			if command.Flags().Changed("value") {
				body["value"] = value
			}
			if command.Flags().Changed("type") {
				body["value_type"] = valueType
			}
			if command.Flags().Changed("description") {
				body["description"] = description
			}

			if command.Flags().Changed("env") {
				body["env"] = env
			}
			operationID := "sync.variable.update"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "更新共享变量值，会影响后续引用该变量的任务运行。")
			if err != nil {
				return err
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPut, fmt.Sprintf("/api/v1/sync/global-variables/%d", varID), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&env, "env", "", "Shared value (dev, test, prod or empty for common)")
	command.Flags().StringVar(&key, "key", "", "Variable key name")
	command.Flags().StringVar(&value, "value", "", "Variable value string")
	command.Flags().StringVar(&valueType, "type", "string", "Variable type")
	command.Flags().StringVar(&description, "description", "", "Variable description")
	return command
}

func newSyncPluginListCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, pluginType string
	var clusterID uint

	command := &cobra.Command{
		Use:     "list",
		Short:   "List supported sync plugin factories",
		Long:    "Query connectors and transform plugins supported by the SeaTunnel engine.",
		Example: "stx sync plugin list --cluster-id 1 --type source",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if strings.TrimSpace(pluginType) == "" {
				pluginType = "source"
			}
			if clusterID == 0 {
				clusterID = 1
			}

			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			body := map[string]any{
				"cluster_id":  clusterID,
				"plugin_type": pluginType,
			}

			var data any
			operationID := "sync.plugin.list"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/plugins/list", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().UintVar(&clusterID, "cluster-id", 1, "Target SeaTunnel cluster ID")
	command.Flags().StringVar(&pluginType, "type", "source", "Filter by plugin type: source, transform, or sink")
	return command
}

func newSyncPluginOptionsCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, factoryIdentifier, pluginType string
	var clusterID uint
	var includeSupplement bool

	command := &cobra.Command{
		Use:     "options",
		Short:   "Get plugin option configuration schema",
		Long:    "Inspect option schemas, defaults, and descriptions for a specific SeaTunnel connector.",
		Example: "stx sync plugin options --cluster-id 1 --plugin MySQL-CDC --type source",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if strings.TrimSpace(factoryIdentifier) == "" {
				return clioutput.NewError(clioutput.CodeUsage, "--plugin is required", clioutput.ExitUsage, false)
			}
			if strings.TrimSpace(pluginType) == "" {
				pluginType = "source"
			}
			if clusterID == 0 {
				clusterID = 1
			}

			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			body := map[string]any{
				"cluster_id":         clusterID,
				"plugin_type":        pluginType,
				"factory_identifier": factoryIdentifier,
				"include_supplement": includeSupplement,
			}

			var data any
			operationID := "sync.plugin.options"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/plugins/options", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().UintVar(&clusterID, "cluster-id", 1, "Target SeaTunnel cluster ID")
	command.Flags().StringVar(&factoryIdentifier, "plugin", "", "Plugin factory identifier (e.g. MySQL-CDC, Jdbc, FakeSource)")
	command.Flags().StringVar(&pluginType, "type", "source", "Plugin type: source, transform, or sink")
	command.Flags().BoolVar(&includeSupplement, "include-supplement", true, "Include supplemental schema annotations")
	return command
}

func newSyncPluginTemplateCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, factoryIdentifier, pluginType string
	var clusterID uint
	var includeSupplement, includeComments, includeAdvanced bool

	command := &cobra.Command{
		Use:     "template",
		Short:   "Render plugin configuration template",
		Long:    "Generate template configuration for a SeaTunnel plugin factory.",
		Example: "stx sync plugin template --cluster-id 1 --plugin FakeSource --type source",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if strings.TrimSpace(factoryIdentifier) == "" {
				return clioutput.NewError(clioutput.CodeUsage, "--plugin is required", clioutput.ExitUsage, false)
			}
			if strings.TrimSpace(pluginType) == "" {
				pluginType = "source"
			}
			if clusterID == 0 {
				clusterID = 1
			}

			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			body := map[string]any{
				"cluster_id":         clusterID,
				"plugin_type":        pluginType,
				"factory_identifier": factoryIdentifier,
				"include_supplement": includeSupplement,
				"include_comments":   includeComments,
				"include_advanced":   includeAdvanced,
			}

			var data any
			operationID := "sync.plugin.template"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/plugins/template", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().UintVar(&clusterID, "cluster-id", 1, "Target SeaTunnel cluster ID")
	command.Flags().StringVar(&factoryIdentifier, "plugin", "", "Plugin factory identifier")
	command.Flags().StringVar(&pluginType, "type", "source", "Plugin type: source, transform, or sink")
	command.Flags().BoolVar(&includeSupplement, "include-supplement", true, "Include supplemental comments")
	command.Flags().BoolVar(&includeComments, "include-comments", true, "Include option description comments")
	command.Flags().BoolVar(&includeAdvanced, "include-advanced", false, "Include advanced options")
	return command
}

func newSyncPluginEnumValuesCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, factoryIdentifier, pluginType, optionKey string
	var clusterID uint

	command := &cobra.Command{
		Use:     "enum-values",
		Short:   "Get dynamic enum values for plugin options",
		Long:    "Retrieve allowable enumeration values for a plugin option field.",
		Example: "stx sync plugin enum-values --cluster-id 1 --plugin Jdbc --type sink --field primary_keys",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if strings.TrimSpace(factoryIdentifier) == "" || strings.TrimSpace(optionKey) == "" {
				return clioutput.NewError(clioutput.CodeUsage, "--plugin and --field are required", clioutput.ExitUsage, false)
			}
			if strings.TrimSpace(pluginType) == "" {
				pluginType = "source"
			}
			if clusterID == 0 {
				clusterID = 1
			}

			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			body := map[string]any{
				"cluster_id":         clusterID,
				"plugin_type":        pluginType,
				"factory_identifier": factoryIdentifier,
				"option_key":         optionKey,
			}

			var data any
			operationID := "sync.plugin.enum-values"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/plugins/enum-values", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().UintVar(&clusterID, "cluster-id", 1, "Target SeaTunnel cluster ID")
	command.Flags().StringVar(&factoryIdentifier, "plugin", "", "Plugin factory identifier")
	command.Flags().StringVar(&pluginType, "type", "source", "Plugin type: source, transform, or sink")
	command.Flags().StringVar(&optionKey, "field", "", "Option key/field name")
	return command
}

func newSyncPluginEnumCatalogCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace string
	var clusterID uint
	var includeSupplement bool

	command := &cobra.Command{
		Use:     "enum-catalog",
		Short:   "Get dynamic enum catalog for plugin options",
		Long:    "Retrieve catalog of all option enumerations available for connectors on a cluster.",
		Example: "stx sync plugin enum-catalog --cluster-id 1",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if clusterID == 0 {
				clusterID = 1
			}

			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}

			body := map[string]any{
				"cluster_id":         clusterID,
				"include_supplement": includeSupplement,
			}

			var data any
			operationID := "sync.plugin.enum-catalog"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/plugins/enum-catalog", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().UintVar(&clusterID, "cluster-id", 1, "Target SeaTunnel cluster ID")
	command.Flags().BoolVar(&includeSupplement, "include-supplement", true, "Include supplemental catalog entries")
	return command
}

func newSyncCuratedListCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, section, query, origin string

	command := &cobra.Command{
		Use:     "list",
		Short:   "List curated sync templates",
		Long:    "List built-in and user curated sync templates, optionally filtered by section or keyword.",
		Example: "stx sync curated list --section source",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if strings.TrimSpace(section) != "" {
				body["section"] = strings.TrimSpace(section)
			}
			if strings.TrimSpace(query) != "" {
				body["q"] = strings.TrimSpace(query)
			}
			if strings.TrimSpace(origin) != "" {
				body["origin"] = strings.TrimSpace(origin)
			}
			var data any
			operationID := "sync.curated.list"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/curated-templates/list", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&section, "section", "", "Filter by section: env|source|transform|sink|combo")
	command.Flags().StringVar(&query, "q", "", "Keyword search against name/description")
	command.Flags().StringVar(&origin, "origin", "", "Filter by origin: builtin|user|all")
	return command
}

func newSyncCuratedCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, description, section, mode, pattern, content, contentFile, builtinID string

	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a curated sync template",
		Long:    "Save HOCON content as a user curated template for Studio reuse.",
		Example: "stx sync curated create --name my-jdbc --section source --content-file ./fragment.conf --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return clioutput.NewError(clioutput.CodeUsage, "--name is required", clioutput.ExitUsage, false)
			}
			bodyContent, err := resolveCuratedContent(content, contentFile)
			if err != nil {
				return err
			}
			body := map[string]any{
				"name":    name,
				"content": bodyContent,
			}
			if strings.TrimSpace(description) != "" {
				body["description"] = description
			}
			if strings.TrimSpace(section) != "" {
				body["section"] = section
			}
			if strings.TrimSpace(mode) != "" {
				body["mode"] = mode
			}
			if strings.TrimSpace(pattern) != "" {
				body["pattern"] = pattern
			}
			if strings.TrimSpace(builtinID) != "" {
				body["builtin_id"] = builtinID
			}

			operationID := "sync.curated.create"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "创建精选模板，供工作台复用。")
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/sync/curated-templates", body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Template name")
	command.Flags().StringVar(&description, "description", "", "Template description")
	command.Flags().StringVar(&section, "section", "", "Section: env|source|transform|sink|combo")
	command.Flags().StringVar(&mode, "mode", "", "Mode hint: BATCH|STREAMING|ANY")
	command.Flags().StringVar(&pattern, "pattern", "", "Pattern hint")
	command.Flags().StringVar(&content, "content", "", "Inline HOCON content")
	command.Flags().StringVar(&contentFile, "content-file", "", "File containing HOCON content")
	command.Flags().StringVar(&builtinID, "builtin-id", "", "Optional source built-in template id")
	return command
}

func newSyncCuratedUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, description, section, mode, pattern, content, contentFile string
	var enabled bool

	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update a curated sync template",
		Long:    "Update a personal curated template.",
		Example: "stx sync curated update 12 --content-file ./fragment.conf --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			id, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			body := map[string]any{}
			if command.Flags().Changed("name") {
				body["name"] = name
			}
			if command.Flags().Changed("description") {
				body["description"] = description
			}
			if command.Flags().Changed("section") {
				body["section"] = section
			}
			if command.Flags().Changed("mode") {
				body["mode"] = mode
			}
			if command.Flags().Changed("pattern") {
				body["pattern"] = pattern
			}
			if command.Flags().Changed("content") || command.Flags().Changed("content-file") {
				bodyContent, readErr := resolveCuratedContent(content, contentFile)
				if readErr != nil {
					return readErr
				}
				body["content"] = bodyContent
			}
			if command.Flags().Changed("enabled") {
				body["enabled"] = enabled
			}
			if len(body) == 0 {
				return clioutput.NewError(clioutput.CodeUsage, "at least one update field is required", clioutput.ExitUsage, false)
			}

			operationID := "sync.curated.update"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "更新精选模板内容。")
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPut, fmt.Sprintf("/api/v1/sync/curated-templates/%d", id), body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Template name")
	command.Flags().StringVar(&description, "description", "", "Template description")
	command.Flags().StringVar(&section, "section", "", "Section: env|source|transform|sink|combo")
	command.Flags().StringVar(&mode, "mode", "", "Mode hint")
	command.Flags().StringVar(&pattern, "pattern", "", "Pattern hint")
	command.Flags().StringVar(&content, "content", "", "Inline HOCON content")
	command.Flags().StringVar(&contentFile, "content-file", "", "File containing HOCON content")
	command.Flags().BoolVar(&enabled, "enabled", true, "Enable or disable the template")
	return command
}

func curatedSourceBody(builtinID string, id uint) (map[string]any, error) {
	builtinID = strings.TrimSpace(builtinID)
	if (builtinID == "") == (id == 0) {
		return nil, clioutput.NewError(clioutput.CodeUsage, "specify exactly one of --builtin-id or --id", clioutput.ExitUsage, false)
	}
	if id > 0 {
		return map[string]any{"id": id}, nil
	}
	return map[string]any{"builtin_id": builtinID}, nil
}

func newSyncCuratedForkCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var id uint
	var builtinID, name, description string

	command := &cobra.Command{
		Use:     "fork",
		Short:   "Copy a curated template",
		Long:    "Create an independent personal template from a built-in or your own template.",
		Example: "stx sync curated fork --builtin-id source-fake --confirm\nstx sync curated fork --id 12 --name my-source --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := curatedSourceBody(builtinID, id)
			if err != nil {
				return err
			}
			if strings.TrimSpace(name) != "" {
				body["name"] = name
			}
			if strings.TrimSpace(description) != "" {
				body["description"] = description
			}
			operationID := "sync.curated.fork"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, "创建独立的个人精选模板。")
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/sync/curated-templates/fork", body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().UintVar(&id, "id", 0, "Personal curated template id")
	command.Flags().StringVar(&builtinID, "builtin-id", "", "Built-in curated template id")
	command.Flags().StringVar(&name, "name", "", "Optional copy name")
	command.Flags().StringVar(&description, "description", "", "Optional copy description")
	return command
}

func newSyncCuratedRenderCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, builtinID string
	var id, clusterID uint

	command := &cobra.Command{
		Use:     "render",
		Short:   "Render curated template content for insert",
		Long:    "Render curated content, rewriting plugin_input/output keys for legacy clusters when needed.",
		Example: "stx sync curated render --builtin-id env-batch --cluster-id 1",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := curatedSourceBody(builtinID, id)
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			if clusterID > 0 {
				body["cluster_id"] = clusterID
			}
			var data any
			operationID := "sync.curated.render"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/curated-templates/render", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&builtinID, "builtin-id", "", "Built-in curated template id")
	command.Flags().UintVar(&id, "id", 0, "User curated template id")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "Optional cluster id for legacy plugin IO rewrite")
	return command
}

func newSyncCuratedParseComboCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, content, contentFile string

	command := &cobra.Command{
		Use:     "parse-combo",
		Short:   "Parse env/source/transform/sink sections",
		Long:    "Parse a full HOCON job into the four top-level sections used by combo save-as.",
		Example: "stx sync curated parse-combo --content-file ./job.conf",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			bodyContent, err := resolveCuratedContent(content, contentFile)
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			body := map[string]any{"content": bodyContent}
			var data any
			operationID := "sync.curated.parse-combo"
			requestID, err := client.Request(command.Context(), http.MethodPost, "/api/v1/sync/curated-templates/parse-combo", body, &data)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, operationID, requestID, data)
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&content, "content", "", "Inline HOCON content")
	command.Flags().StringVar(&contentFile, "content-file", "", "File containing HOCON content")
	return command
}

func resolveCuratedContent(content, contentFile string) (string, error) {
	filePath := strings.TrimSpace(contentFile)
	inline := strings.TrimSpace(content)
	switch {
	case filePath != "" && inline != "":
		return "", clioutput.NewError(clioutput.CodeUsage, "use either --content or --content-file, not both", clioutput.ExitUsage, false)
	case filePath != "":
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return "", clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("read content file: %v", err), clioutput.ExitUsage, false)
		}
		text := strings.TrimSpace(string(raw))
		if text == "" {
			return "", clioutput.NewError(clioutput.CodeUsage, "content file is empty", clioutput.ExitUsage, false)
		}
		return text, nil
	case inline != "":
		return inline, nil
	default:
		return "", clioutput.NewError(clioutput.CodeUsage, "--content or --content-file is required", clioutput.ExitUsage, false)
	}
}

func parseTaskID(raw string) (uint, error) {
	parsed, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || parsed == 0 {
		return 0, clioutput.NewError(clioutput.CodeUsage, fmt.Sprintf("invalid ID %q: must be a positive integer", raw), clioutput.ExitUsage, false)
	}
	return uint(parsed), nil
}

func newSyncVariableReplaceCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var file string
	command := &cobra.Command{Use: "replace", Short: "Save shared variable values in one transaction", Long: `Use the revision from sync variable list when editing. Set convert to true to remove existing environments, switch between common and environment values or resolve legacy conflicts. Omit value to retain an existing secret in the same environment. New keys need no revision.
Example file: {"key":"LIMIT","value_type":"string","values":[{"env":"dev","value":"1"},{"env":"prod","value":"2"}]}`, Example: "stx sync variable replace --request-file values.json --confirm", Args: usageArgs(cobra.NoArgs), RunE: func(command *cobra.Command, _ []string) error {
		body, err := requestBodyFromFile(file)
		if err != nil {
			return err
		}
		const op = "sync.variable.replace"
		client, headers, err := prepareSecureWrite(command, storeProvider, op, &options, "保存共享变量，转换配置方式会替换原值。")
		if err != nil {
			return err
		}
		var data any
		rid, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/sync/global-variables/replace", body, headers, &data)
		if err != nil {
			return handleSecureWriteError(command, op, err)
		}
		return renderCommandResultWithRequestID(command, op, rid, data)
	}}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&file, "request-file", "", "JSON file containing the shared variable values")
	_ = command.MarkFlagRequired("request-file")
	return command
}
