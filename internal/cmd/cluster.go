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
	"net/url"
	"os"
	"strings"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/LeonYoah/stx/internal/operation"
	"github.com/spf13/cobra"
)

// addClusterWriteCommands 将复杂 JSON 正文的集群写命令挂到生成命令树。
// addClusterWriteCommands attaches cluster writes with complex JSON bodies to the generated command tree.
func addClusterWriteCommands(root *cobra.Command, storeProvider authStoreProvider) {
	clusterCommand := childCommand(root, "cluster")
	if clusterCommand == nil {
		panic("generated cluster command is missing")
	}
	clusterCommand.AddCommand(newClusterCreateCommand(storeProvider), newClusterUpdateCommand(storeProvider))
	clusterCommand.AddCommand(
		newClusterKubernetesCreateCommand(storeProvider),
		newClusterK8sConfigmapUpdateCommand(storeProvider),
		newClusterK8sPrecheckCommand(storeProvider),
		newClusterK8sAppTemplateCreateCommand(storeProvider),
		newClusterK8sAppTemplateUpdateCommand(storeProvider),
		newClusterK8sAppPrecheckCommand(storeProvider),
		newClusterK8sEphemeralCleanupCommand(storeProvider),
	)

	logModeCommand := &cobra.Command{
		Use:   "log-mode",
		Short: "Manage cluster job log mode",
	}
	logModeCommand.AddCommand(newClusterLogModeUpdateCommand(storeProvider))
	clusterCommand.AddCommand(logModeCommand)

	nodeCommand := childCommand(clusterCommand, "node")
	if nodeCommand == nil {
		panic("generated cluster node command is missing")
	}
	nodeCommand.AddCommand(
		newClusterNodeAddCommand(storeProvider),
		newClusterNodeAddBatchCommand(storeProvider),
		newClusterNodeUpdateCommand(storeProvider),
		newClusterNodePrecheckCommand(storeProvider),
	)
}

// newClusterLogModeUpdateCommand 切换生成的 log4j2 作业日志配置。
// newClusterLogModeUpdateCommand switches the generated log4j2 job-log configuration.
func newClusterLogModeUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var mode string
	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update cluster job log mode",
		Long:    "Switch between per-job logs and a shared mixed log. The change creates a new configuration version and requires a cluster restart to take effect.",
		Example: "stx cluster log-mode update 6 --mode per_job --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			normalizedMode := strings.ToLower(strings.TrimSpace(mode))
			if normalizedMode != "per_job" && normalizedMode != "mixed" {
				return clioutput.NewError(clioutput.CodeUsage, "--mode must be per_job or mixed", clioutput.ExitUsage, false)
			}
			operationID := "cluster.log-mode.update"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, clusterOperationImpact(operationID))
			if err != nil {
				return err
			}
			path := fmt.Sprintf("/api/v1/clusters/%s/log-mode", url.PathEscape(args[0]))
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, path, map[string]any{"mode": normalizedMode}, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderWriteResult(command, operationID, requestID, data, fmt.Sprintf("stx cluster restart %s --confirm", args[0]))
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&mode, "mode", "", "Job log mode: per_job or mixed")
	_ = command.MarkFlagRequired("mode")
	return command
}

func newClusterCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, description, deploymentMode, version, installDir, requestFile, configFile, nodesFile string
	command := &cobra.Command{
		Use:     "create",
		Short:   "Create a cluster",
		Long:    "Create a cluster definition. This does not start SeaTunnel processes automatically.",
		Example: "stx cluster create --name demo --deployment-mode hybrid --version 2.3.13 --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if strings.TrimSpace(name) == "" || strings.TrimSpace(deploymentMode) == "" || strings.TrimSpace(version) == "" {
					return clioutput.NewError(clioutput.CodeUsage, "--name, --deployment-mode, and --version are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{"name": strings.TrimSpace(name), "deployment_mode": strings.TrimSpace(deploymentMode), "version": strings.TrimSpace(version)}
				setChangedString(command, body, "description", description)
				setChangedString(command, body, "install-dir", installDir)
				if err := setJSONFileValue(body, "config", configFile); err != nil {
					return err
				}
				if err := setJSONFileValue(body, "nodes", nodesFile); err != nil {
					return err
				}
			}
			return executeClusterWrite(command, storeProvider, "cluster.create", &options, http.MethodPost, "/api/v1/clusters", body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Cluster name")
	command.Flags().StringVar(&description, "description", "", "Cluster description")
	command.Flags().StringVar(&deploymentMode, "deployment-mode", "", "Deployment mode: separate or hybrid")
	command.Flags().StringVar(&version, "version", "", "SeaTunnel version")
	command.Flags().StringVar(&installDir, "install-dir", "", "Default SeaTunnel installation directory")
	command.Flags().StringVar(&configFile, "config-file", "", "JSON file containing the cluster config object")
	command.Flags().StringVar(&nodesFile, "nodes-file", "", "JSON file containing discovery node entries")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func newClusterUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, description, version, installDir, requestFile, configFile string
	command := &cobra.Command{
		Use:     "update <id>",
		Short:   "Update a cluster",
		Example: "stx cluster update 6 --description test --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
				setChangedString(command, body, "name", name)
				setChangedString(command, body, "description", description)
				setChangedString(command, body, "version", version)
				setChangedString(command, body, "install-dir", installDir)
				if err := setJSONFileValue(body, "config", configFile); err != nil {
					return err
				}
				if len(body) == 0 {
					return clioutput.NewError(clioutput.CodeUsage, "at least one update flag or --request-file is required", clioutput.ExitUsage, false)
				}
			}
			path := "/api/v1/clusters/" + url.PathEscape(args[0])
			return executeClusterWrite(command, storeProvider, "cluster.update", &options, http.MethodPut, path, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Cluster name")
	command.Flags().StringVar(&description, "description", "", "Cluster description")
	command.Flags().StringVar(&version, "version", "", "SeaTunnel version")
	command.Flags().StringVar(&installDir, "install-dir", "", "Default SeaTunnel installation directory")
	command.Flags().StringVar(&configFile, "config-file", "", "JSON file containing the cluster config object")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func newClusterNodeAddCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var hostID uint
	var role, installDir, overridesFile, javaHome, requestFile string
	var hazelcastPort, apiPort, workerPort int
	var skipPrecheck bool
	command := &cobra.Command{
		Use:     "add <cluster-id>",
		Short:   "Add a cluster node",
		Example: "stx cluster node add 6 --host-id 10 --role master/worker --skip-precheck --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if hostID == 0 || strings.TrimSpace(role) == "" {
					return clioutput.NewError(clioutput.CodeUsage, "--host-id and --role are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{"host_id": hostID, "role": strings.TrimSpace(role), "skip_precheck": skipPrecheck}
				setChangedString(command, body, "install-dir", installDir)
				setChangedInt(command, body, "hazelcast-port", hazelcastPort)
				setChangedInt(command, body, "api-port", apiPort)
				setChangedInt(command, body, "worker-port", workerPort)
				setChangedString(command, body, "java-home", javaHome)
				if err := setJSONFileValue(body, "overrides", overridesFile); err != nil {
					return err
				}
			}
			path := fmt.Sprintf("/api/v1/clusters/%s/nodes", url.PathEscape(args[0]))
			return executeClusterWrite(command, storeProvider, "cluster.node.add", &options, http.MethodPost, path, body)
		},
	}
	addSecureWriteFlags(command, &options)
	addNodeDefinitionFlags(command, &hostID, &role, &installDir, &hazelcastPort, &apiPort, &workerPort)
	command.Flags().BoolVar(&skipPrecheck, "skip-precheck", false, "Skip the remote node precheck")
	command.Flags().StringVar(&overridesFile, "overrides-file", "", "JSON file containing node overrides")
	command.Flags().StringVar(&javaHome, "java-home", "", "Node JDK directory; <java-home>/bin/java is used, empty keeps auto detection")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func newClusterNodeAddBatchCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var hostID uint
	var installDir, entriesFile, javaHome, requestFile string
	var skipPrecheck bool
	command := &cobra.Command{
		Use:     "add-batch <cluster-id>",
		Short:   "Add multiple logical nodes for one host",
		Example: "stx cluster node add-batch 6 --host-id 10 --entries-file nodes.json --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if hostID == 0 || strings.TrimSpace(entriesFile) == "" {
					return clioutput.NewError(clioutput.CodeUsage, "--host-id and --entries-file are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{"host_id": hostID, "skip_precheck": skipPrecheck}
				setChangedString(command, body, "install-dir", installDir)
				setChangedString(command, body, "java-home", javaHome)
				if err := setJSONFileValue(body, "entries", entriesFile); err != nil {
					return err
				}
			}
			path := fmt.Sprintf("/api/v1/clusters/%s/nodes/batch", url.PathEscape(args[0]))
			return executeClusterWrite(command, storeProvider, "cluster.node.add-batch", &options, http.MethodPost, path, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().UintVar(&hostID, "host-id", 0, "Host ID")
	command.Flags().StringVar(&installDir, "install-dir", "", "Default node installation directory")
	command.Flags().StringVar(&entriesFile, "entries-file", "", "JSON file containing the node entry array")
	command.Flags().StringVar(&javaHome, "java-home", "", "Node JDK directory; <java-home>/bin/java is used, empty keeps auto detection")
	command.Flags().BoolVar(&skipPrecheck, "skip-precheck", false, "Skip the remote node precheck")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func newClusterNodeUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var installDir, overridesFile, requestFile, javaHome string
	var hazelcastPort, apiPort, workerPort int
	command := &cobra.Command{
		Use:     "update <cluster-id> <node-id>",
		Short:   "Update a cluster node",
		Example: "stx cluster node update 6 1 --hazelcast-port 5801 --confirm",
		Args:    usageArgs(cobra.ExactArgs(2)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = make(map[string]any)
				setChangedString(command, body, "install-dir", installDir)
				setChangedString(command, body, "java-home", javaHome)
				setChangedInt(command, body, "hazelcast-port", hazelcastPort)
				setChangedInt(command, body, "api-port", apiPort)
				setChangedInt(command, body, "worker-port", workerPort)
				if err := setJSONFileValue(body, "overrides", overridesFile); err != nil {
					return err
				}
				if len(body) == 0 {
					return clioutput.NewError(clioutput.CodeUsage, "at least one update flag or --request-file is required", clioutput.ExitUsage, false)
				}
			}
			path := fmt.Sprintf("/api/v1/clusters/%s/nodes/%s", url.PathEscape(args[0]), url.PathEscape(args[1]))
			return executeClusterWrite(command, storeProvider, "cluster.node.update", &options, http.MethodPut, path, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&installDir, "install-dir", "", "SeaTunnel installation directory")
	command.Flags().StringVar(&javaHome, "java-home", "", "Node JDK directory; an explicit empty string clears the custom path back to auto detection")
	command.Flags().IntVar(&hazelcastPort, "hazelcast-port", 0, "Hazelcast port")
	command.Flags().IntVar(&apiPort, "api-port", 0, "REST API port")
	command.Flags().IntVar(&workerPort, "worker-port", 0, "Worker Hazelcast port")
	command.Flags().StringVar(&overridesFile, "overrides-file", "", "JSON file containing node overrides")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func newClusterNodePrecheckCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var hostID uint
	var role, installDir, requestFile string
	var hazelcastPort, apiPort, workerPort int
	command := &cobra.Command{
		Use:     "precheck <cluster-id>",
		Short:   "Precheck a cluster node",
		Example: "stx cluster node precheck 6 --host-id 10 --role master/worker --hazelcast-port 5801 --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if hostID == 0 || strings.TrimSpace(role) == "" || hazelcastPort <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--host-id, --role, and --hazelcast-port are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{"host_id": hostID, "role": strings.TrimSpace(role), "hazelcast_port": hazelcastPort}
				setChangedString(command, body, "install-dir", installDir)
				setChangedInt(command, body, "api-port", apiPort)
				setChangedInt(command, body, "worker-port", workerPort)
			}
			path := fmt.Sprintf("/api/v1/clusters/%s/nodes/precheck", url.PathEscape(args[0]))
			return executeClusterWrite(command, storeProvider, "cluster.node.precheck", &options, http.MethodPost, path, body)
		},
	}
	addSecureWriteFlags(command, &options)
	addNodeDefinitionFlags(command, &hostID, &role, &installDir, &hazelcastPort, &apiPort, &workerPort)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

// executeClusterWrite 通过统一确认和结果格式执行集群写请求。
// executeClusterWrite runs a cluster write through common confirmation and result rendering.
func executeClusterWrite(command *cobra.Command, storeProvider authStoreProvider, operationID string, options *secureWriteOptions, method, path string, body map[string]any) error {
	client, headers, err := prepareSecureWrite(command, storeProvider, operationID, options, clusterOperationImpact(operationID))
	if err != nil {
		return err
	}
	var data any
	requestID, err := client.RequestWithHeaders(command.Context(), method, path, body, headers, &data)
	if err != nil {
		return handleSecureWriteError(command, operationID, err)
	}
	return renderWriteResult(command, operationID, requestID, data, "")
}

func clusterOperationImpact(operationID string) string {
	for _, spec := range operation.Registry() {
		if spec.ID == operationID && spec.Impact != nil {
			return spec.Impact.Message
		}
	}
	return "this operation changes cluster state"
}

func addNodeDefinitionFlags(command *cobra.Command, hostID *uint, role, installDir *string, hazelcastPort, apiPort, workerPort *int) {
	command.Flags().UintVar(hostID, "host-id", 0, "Host ID")
	command.Flags().StringVar(role, "role", "", "Node role: master, worker, or master/worker")
	command.Flags().StringVar(installDir, "install-dir", "", "SeaTunnel installation directory")
	command.Flags().IntVar(hazelcastPort, "hazelcast-port", 0, "Hazelcast port")
	command.Flags().IntVar(apiPort, "api-port", 0, "REST API port")
	command.Flags().IntVar(workerPort, "worker-port", 0, "Worker Hazelcast port")
}

func requestBodyFromFile(path string) (map[string]any, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	var body map[string]any
	if err := readJSONFile(path, &body); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, clioutput.NewError(clioutput.CodeUsage, "request file must contain a JSON object", clioutput.ExitUsage, false)
	}
	return body, nil
}

func setJSONFileValue(body map[string]any, field, path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	var value any
	if err := readJSONFile(path, &value); err != nil {
		return err
	}
	body[field] = value
	return nil
}

func readJSONFile(path string, target any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return clioutput.WrapError(err, clioutput.CodeUsage, "read JSON file", clioutput.ExitUsage, false)
	}
	if err := json.Unmarshal(content, target); err != nil {
		return clioutput.WrapError(err, clioutput.CodeUsage, "decode JSON file", clioutput.ExitUsage, false)
	}
	return nil
}

func setChangedString(command *cobra.Command, body map[string]any, flagName, value string) {
	if command.Flags().Changed(flagName) {
		body[strings.ReplaceAll(flagName, "-", "_")] = strings.TrimSpace(value)
	}
}

func setChangedInt(command *cobra.Command, body map[string]any, flagName string, value int) {
	if command.Flags().Changed(flagName) {
		body[strings.ReplaceAll(flagName, "-", "_")] = value
	}
}

// newClusterKubernetesCreateCommand 创建 K8s 集群（纳管或一键部署）。
// 正文字段多且嵌套深，主路径是 --request-file，常用字段提供便捷 flag。
// newClusterKubernetesCreateCommand creates a kubernetes cluster (adopt or deploy).
// The body is deep and wide, so --request-file is the primary path with convenience
// flags for the common fields.
func newClusterKubernetesCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, k8sNamespace, managementSource, accessMode, image, version, requestFile string
	var hostID int64
	var masterNodePort, javaProxyNodePort int
	command := &cobra.Command{
		Use:     "kubernetes-create",
		Short:   "Create a kubernetes cluster (adopt or deploy)",
		Long:    "Create a kubernetes cluster by adopting an existing SeaTunnel workload or deploying a new one.",
		Example: "stx cluster kubernetes-create --request-file cluster.json --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				// 目标 K8s Namespace 使用独立旗标，避免覆盖 STX CLI 本地凭据库的 --namespace。
				// Target K8s namespace uses its own flag so it never collides with the STX CLI auth store's --namespace.
				if strings.TrimSpace(name) == "" || strings.TrimSpace(k8sNamespace) == "" || strings.TrimSpace(managementSource) == "" || hostID <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--name, --k8s-namespace, --management-source, and --host-id are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{
					"name":              strings.TrimSpace(name),
					"namespace":         strings.TrimSpace(k8sNamespace),
					"management_source": strings.TrimSpace(managementSource),
					"host_id":           hostID,
				}
				setChangedString(command, body, "access_mode", accessMode)
				setChangedString(command, body, "image", image)
				setChangedString(command, body, "version", version)
				if masterNodePort > 0 {
					body["master_node_port"] = masterNodePort
				}
				if javaProxyNodePort > 0 {
					body["java_proxy_node_port"] = javaProxyNodePort
				}
			}
			return executeClusterWrite(command, storeProvider, "cluster.kubernetes-create", &options, http.MethodPost, "/api/v1/clusters/kubernetes", body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Cluster name")
	command.Flags().StringVar(&k8sNamespace, "k8s-namespace", "", "Target Kubernetes namespace")
	command.Flags().StringVar(&managementSource, "management-source", "", "adopted or stx_deployed")
	command.Flags().StringVar(&accessMode, "access-mode", "", "Kubernetes access mode (in_cluster or external)")
	command.Flags().Int64Var(&hostID, "host-id", 0, "Kubernetes host ID")
	command.Flags().StringVar(&image, "image", "", "SeaTunnel image")
	command.Flags().StringVar(&version, "version", "", "SeaTunnel version")
	command.Flags().IntVar(&masterNodePort, "master-node-port", 0, "Optional Master HTTP NodePort (30000-32767) in external mode")
	command.Flags().IntVar(&javaProxyNodePort, "java-proxy-node-port", 0, "Optional STX Java Proxy NodePort (30000-32767) in external mode")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

// newClusterK8sConfigmapUpdateCommand 更新 K8s 集群 ConfigMap 单个文件并可滚动重启。
// newClusterK8sConfigmapUpdateCommand updates one configmap file of a kubernetes
// cluster with optional rolling restart.
func newClusterK8sConfigmapUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var contentFile, requestFile string
	var restart bool
	command := &cobra.Command{
		Use:     "k8s-configmap-update <cluster-id> <file>",
		Short:   "Update one configmap file with optional rolling restart",
		Example: "stx cluster k8s-configmap-update 1 seatunnel.yaml --content-file seatunnel.yaml --restart --confirm",
		Args:    usageArgs(cobra.ExactArgs(2)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if strings.TrimSpace(contentFile) == "" {
					return clioutput.NewError(clioutput.CodeUsage, "--content-file or --request-file is required", clioutput.ExitUsage, false)
				}
				raw, err := os.ReadFile(contentFile)
				if err != nil {
					return err
				}
				body = map[string]any{"content": string(raw), "restart": restart}
			}
			route := "/api/v1/clusters/" + url.PathEscape(args[0]) + "/k8s/configmap/" + url.PathEscape(args[1])
			return executeClusterWrite(command, storeProvider, "cluster.k8s-configmap-update", &options, http.MethodPut, route, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&contentFile, "content-file", "", "File whose content replaces the configmap entry")
	command.Flags().BoolVar(&restart, "restart", false, "Roll restart master/worker after the update")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

// newClusterK8sPrecheckCommand 创建向导 K8s 预检（只读校验，无需 --confirm）。
// newClusterK8sPrecheckCommand runs the deploy-wizard precheck (read-only validation,
// no confirmation needed).
func newClusterK8sPrecheckCommand(storeProvider authStoreProvider) *cobra.Command {
	var hostID int64
	var namespace, clusterName, deploymentMode, image, pullStrategy, pullSecrets, serviceAccount, checkpointPVC, requestFile string
	command := &cobra.Command{
		Use:     "k8s-precheck",
		Short:   "Pre-deploy validation for a Kubernetes cluster",
		Example: "stx cluster k8s-precheck --host-id 1 --namespace default",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if hostID <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--host-id is required", clioutput.ExitUsage, false)
				}
				body = map[string]any{
					"host_id":             hostID,
					"namespace":           namespace,
					"cluster_name":        clusterName,
					"deployment_mode":     deploymentMode,
					"image":               strings.TrimSpace(image),
					"image_pull_strategy": strings.TrimSpace(pullStrategy),
					"image_pull_secrets":  pullSecrets,
					"service_account":     serviceAccount,
					"checkpoint_pvc":      checkpointPVC,
				}
			}
			// 预检是只读校验（R0），不走写操作确认链。
			// Precheck is a read-only validation (R0) and bypasses the write confirmation chain.
			client, err := clientForNamespace(storeProvider, "")
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/clusters/k8s/precheck", body, nil, &data)
			if err != nil {
				return err
			}
			return renderWriteResult(command, "cluster.k8s-precheck", requestID, data, "")
		},
	}
	command.Flags().Int64Var(&hostID, "host-id", 0, "Kubernetes host ID")
	command.Flags().StringVar(&namespace, "namespace", "", "Target namespace")
	command.Flags().StringVar(&clusterName, "cluster-name", "", "Planned cluster name for conflict checks")
	command.Flags().StringVar(&deploymentMode, "deployment-mode", "", "separated or hybrid")
	command.Flags().StringVar(&image, "image", "", "SeaTunnel container image")
	command.Flags().StringVar(&pullStrategy, "image-pull-strategy", "", "Image pull credential strategy (auto, cluster_global, manual)")
	command.Flags().StringVar(&pullSecrets, "image-pull-secrets", "", "Comma separated pull secret names")
	command.Flags().StringVar(&serviceAccount, "service-account", "", "Service account name")
	command.Flags().StringVar(&checkpointPVC, "checkpoint-pvc", "", "Checkpoint PVC name")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

// newClusterK8sAppTemplateCreateCommand 创建 Kubernetes Application 模板登记。
// newClusterK8sAppTemplateCreateCommand creates a Kubernetes Application template registration.
func newClusterK8sAppTemplateCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var name, k8sNamespace, image, version, serviceAccount, accessMode, pullStrategy, pullSecrets, requestFile string
	var hostID int64
	var javaProxyPort, javaProxyNodePort int
	command := &cobra.Command{
		Use:     "k8s-app-template-create",
		Short:   "Create a Kubernetes Application template",
		Long:    "Create a Kubernetes Application template cluster backed by a registered Kubernetes host. A dedicated Application Engine ServiceAccount is required.",
		Example: "stx cluster k8s-app-template-create --request-file app-template.json --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if strings.TrimSpace(name) == "" || strings.TrimSpace(k8sNamespace) == "" || strings.TrimSpace(image) == "" || strings.TrimSpace(serviceAccount) == "" || hostID <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--name, --host-id, --k8s-namespace, --image, and --service-account are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{
					"name":            strings.TrimSpace(name),
					"host_id":         hostID,
					"namespace":       strings.TrimSpace(k8sNamespace),
					"image":           strings.TrimSpace(image),
					"service_account": strings.TrimSpace(serviceAccount),
				}
				setChangedString(command, body, "version", version)
				setChangedString(command, body, "access_mode", accessMode)
				setChangedString(command, body, "image_pull_strategy", pullStrategy)
				if secrets := splitCSVFlags(pullSecrets); len(secrets) > 0 {
					body["image_pull_secrets"] = secrets
				}
				if javaProxyPort > 0 {
					body["java_proxy_port"] = javaProxyPort
				}
				if javaProxyNodePort > 0 {
					body["java_proxy_node_port"] = javaProxyNodePort
				}
			}
			return executeClusterWrite(command, storeProvider, "cluster.k8s-app-template-create", &options, http.MethodPost, "/api/v1/clusters/kubernetes/application-templates", body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&name, "name", "", "Template cluster name")
	command.Flags().Int64Var(&hostID, "host-id", 0, "Kubernetes host ID")
	command.Flags().StringVar(&k8sNamespace, "k8s-namespace", "", "Target Kubernetes namespace")
	command.Flags().StringVar(&image, "image", "", "SeaTunnel container image")
	command.Flags().StringVar(&version, "version", "", "SeaTunnel engine version")
	command.Flags().StringVar(&serviceAccount, "service-account", "", "Required Application Engine ServiceAccount")
	command.Flags().StringVar(&accessMode, "access-mode", "", "Kubernetes access mode (in_cluster or external)")
	command.Flags().StringVar(&pullStrategy, "image-pull-strategy", "", "Image pull credential strategy (auto, cluster_global, manual)")
	command.Flags().StringVar(&pullSecrets, "image-pull-secrets", "", "Comma separated pull secret names")
	command.Flags().IntVar(&javaProxyPort, "java-proxy-port", 0, "STX Java Proxy port (30000-32767 auto-aligns NodePort in external mode)")
	command.Flags().IntVar(&javaProxyNodePort, "java-proxy-node-port", 0, "Optional NodePort (30000-32767) override for STX Java Proxy in external mode")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

// newClusterK8sAppTemplateUpdateCommand 更新已登记的 Kubernetes Application 模板。
// newClusterK8sAppTemplateUpdateCommand updates an existing Kubernetes Application template.
func newClusterK8sAppTemplateUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile string
	command := &cobra.Command{
		Use:     "k8s-app-template-update <id>",
		Short:   "Update a Kubernetes Application template",
		Example: "stx cluster k8s-app-template-update 1 --request-file app-template.json --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				return clioutput.NewError(clioutput.CodeUsage, "--request-file is required", clioutput.ExitUsage, false)
			}
			path := fmt.Sprintf("/api/v1/clusters/%s/k8s/application-template", url.PathEscape(args[0]))
			return executeClusterWrite(command, storeProvider, "cluster.k8s-app-template-update", &options, http.MethodPut, path, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the updated template payload")
	return command
}

// newClusterK8sAppPrecheckCommand 执行 Kubernetes Application 提交前只读预检（R0，无需确认）。
// newClusterK8sAppPrecheckCommand runs read-only precheck for Kubernetes Application submission (R0).
func newClusterK8sAppPrecheckCommand(storeProvider authStoreProvider) *cobra.Command {
	var hostID int64
	var k8sNamespace, image, serviceAccount, checkpointPVC, pullStrategy, pullSecrets, requestFile string
	command := &cobra.Command{
		Use:     "k8s-app-precheck",
		Short:   "Precheck Kubernetes Application submission readiness",
		Example: "stx cluster k8s-app-precheck --host-id 1 --k8s-namespace default --service-account seatunnel-application",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if hostID <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--host-id is required", clioutput.ExitUsage, false)
				}
				body = map[string]any{
					"host_id":             hostID,
					"namespace":           strings.TrimSpace(k8sNamespace),
					"image":               strings.TrimSpace(image),
					"service_account":     strings.TrimSpace(serviceAccount),
					"checkpoint_pvc":      strings.TrimSpace(checkpointPVC),
					"image_pull_strategy": strings.TrimSpace(pullStrategy),
				}
				if secrets := splitCSVFlags(pullSecrets); len(secrets) > 0 {
					body["image_pull_secrets"] = secrets
				}
			}
			client, err := clientForNamespace(storeProvider, "")
			if err != nil {
				return err
			}
			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPost, "/api/v1/clusters/k8s/application-precheck", body, nil, &data)
			if err != nil {
				return err
			}
			return renderWriteResult(command, "cluster.k8s-app-precheck", requestID, data, "")
		},
	}
	command.Flags().Int64Var(&hostID, "host-id", 0, "Kubernetes host ID")
	command.Flags().StringVar(&k8sNamespace, "k8s-namespace", "", "Target Kubernetes namespace")
	command.Flags().StringVar(&image, "image", "", "SeaTunnel container image")
	command.Flags().StringVar(&serviceAccount, "service-account", "", "Required Application Engine ServiceAccount")
	command.Flags().StringVar(&checkpointPVC, "checkpoint-pvc", "", "Optional Checkpoint PVC name")
	command.Flags().StringVar(&pullStrategy, "image-pull-strategy", "", "Image pull credential strategy (auto, cluster_global, manual)")
	command.Flags().StringVar(&pullSecrets, "image-pull-secrets", "", "Comma separated pull secret names")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func splitCSVFlags(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// newClusterK8sEphemeralCleanupCommand 清理已完成的临时 Kubernetes Application 实例登记。
// newClusterK8sEphemeralCleanupCommand cleans up finished ephemeral Kubernetes Application instances.
func newClusterK8sEphemeralCleanupCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var clusterID uint
	var olderThanHours int
	var requestFile string
	command := &cobra.Command{
		Use:     "k8s-ephemeral-cleanup",
		Short:   "Clean up finished ephemeral Kubernetes Application instances",
		Example: "stx cluster k8s-ephemeral-cleanup --confirm",
		Args:    usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = map[string]any{}
				if command.Flags().Changed("cluster-id") && clusterID > 0 {
					body["cluster_id"] = clusterID
				}
				if command.Flags().Changed("older-than-hours") && olderThanHours > 0 {
					body["older_than_hours"] = olderThanHours
				}
			}
			return executeClusterWrite(command, storeProvider, "cluster.k8s-ephemeral-cleanup", &options, http.MethodPost, "/api/v1/clusters/k8s/ephemeral/cleanup", body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "Optional specific ephemeral cluster ID to clean up")
	command.Flags().IntVar(&olderThanHours, "older-than-hours", 0, "Optional minimum age in hours before cleanup")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}
