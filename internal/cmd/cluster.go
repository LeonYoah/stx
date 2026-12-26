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

func addClusterWriteCommands(root *cobra.Command, storeProvider authStoreProvider) {
	clusterCommand := childCommand(root, "cluster")
	if clusterCommand == nil {
		panic("generated cluster command is missing")
	}
	clusterCommand.AddCommand(newClusterCreateCommand(storeProvider), newClusterUpdateCommand(storeProvider), newClusterTriageCommand(storeProvider))
	clusterCommand.AddCommand(
		newClusterKubernetesCreateCommand(storeProvider),
		newClusterK8sPodLogsCommand(storeProvider),
		newClusterK8sPodLogsDownloadCommand(storeProvider),
		newClusterK8sConfigmapUpdateCommand(storeProvider),
		newClusterK8sAppConfigResetCommand(storeProvider),
		newClusterK8sPrecheckCommand(storeProvider),
		newClusterK8sAppTemplateCreateCommand(storeProvider),
		newClusterK8sAppTemplateUpdateCommand(storeProvider),
		newClusterK8sAppPrecheckCommand(storeProvider),
		newClusterK8sEphemeralCleanupCommand(storeProvider),
		newClusterK8sWorkloadSpecUpdateCommand(storeProvider),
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
		newClusterNodeLogsDownloadCommand(storeProvider),
	)
}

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
	var environment, name, description, deploymentMode, version, installDir, requestFile, configFile, nodesFile string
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
				setChangedString(command, body, "environment", environment)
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
	command.Flags().StringVar(&environment, "environment", "", "Cluster environment (dev, test, prod or empty to clear)")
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
	var environment, name, description, version, installDir, requestFile, configFile string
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
				setChangedString(command, body, "environment", environment)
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
	command.Flags().StringVar(&environment, "environment", "", "Cluster environment (dev, test, prod or empty to clear)")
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

func newClusterKubernetesCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var environment, name, k8sNamespace, managementSource, accessMode, image, version, deploymentMode string
	var hybridWorkloadName, masterWorkloadName, workerWorkloadName, masterWorkloadKind, workerWorkloadKind string
	var masterServiceName, clusterServiceName, labelSelector, externalBaseURL, javaProxyMode, requestFile string
	var hostID int64
	var hybridReplicas, masterNodePort, javaProxyNodePort int
	bindings := &bodyFlagSet{}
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
				if strings.TrimSpace(name) == "" || strings.TrimSpace(k8sNamespace) == "" || strings.TrimSpace(managementSource) == "" || hostID <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--name, --k8s-namespace, --management-source, and --host-id are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{
					"name":              strings.TrimSpace(name),
					"namespace":         strings.TrimSpace(k8sNamespace),
					"management_source": strings.TrimSpace(managementSource),
					"host_id":           hostID,
				}
				if err := bindings.applyChanged(command, body); err != nil {
					return err
				}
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
	bindings.bindString(command, &environment, "environment", "", "Cluster environment (dev, test, prod or empty)")
	bindings.bindString(command, &accessMode, "access-mode", "", "Kubernetes access mode (in_cluster or external)")
	command.Flags().Int64Var(&hostID, "host-id", 0, "Kubernetes host ID")
	bindings.bindString(command, &image, "image", "", "SeaTunnel image")
	bindings.bindString(command, &version, "version", "", "SeaTunnel version")
	bindings.bindString(command, &deploymentMode, "deployment-mode", "", "Deployment mode (separated or hybrid)")
	bindings.bindString(command, &hybridWorkloadName, "hybrid-workload-name", "", "Hybrid StatefulSet or Deployment workload name (required for hybrid adoption)")
	bindings.bindInt(command, &hybridReplicas, "hybrid-replicas", 0, "Hybrid workload replicas")
	bindings.bindString(command, &masterWorkloadName, "master-workload-name", "", "Master workload name")
	bindings.bindString(command, &workerWorkloadName, "worker-workload-name", "", "Worker workload name")
	bindings.bindString(command, &masterWorkloadKind, "master-workload-kind", "", "Master or hybrid workload kind (StatefulSet or Deployment)")
	bindings.bindString(command, &workerWorkloadKind, "worker-workload-kind", "", "Worker workload kind (StatefulSet or Deployment)")
	bindings.bindString(command, &masterServiceName, "master-service-name", "", "Master Service name")
	bindings.bindString(command, &clusterServiceName, "cluster-service-name", "", "Cluster Service name")
	bindings.bindString(command, &labelSelector, "label-selector", "", "Pod label selector for engine workload")
	bindings.bindString(command, &externalBaseURL, "external-base-url", "", "External base URL for Master HTTP access in external mode")
	bindings.bindString(command, &javaProxyMode, "java-proxy-mode", "", "STX Java Proxy mode (managed, reuse_cluster, external, disabled)")
	command.Flags().IntVar(&masterNodePort, "master-node-port", 0, "Optional Master HTTP NodePort (30000-32767) in external mode")
	command.Flags().IntVar(&javaProxyNodePort, "java-proxy-node-port", 0, "Optional STX Java Proxy NodePort (30000-32767) in external mode")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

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

func newClusterK8sWorkloadSpecUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var requestFile string
	command := &cobra.Command{
		Use:     "k8s-workload-spec-update <cluster-id>",
		Short:   "Partially update live kubernetes session workload sizing, scheduling, and ServiceAccount",
		Example: "stx cluster k8s-workload-spec-update 1 --request-file workload-spec.json --confirm",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				return clioutput.NewError(clioutput.CodeUsage, "--request-file is required", clioutput.ExitUsage, false)
			}
			route := "/api/v1/clusters/" + url.PathEscape(args[0]) + "/k8s/workload-spec"
			return executeClusterWrite(command, storeProvider, "cluster.k8s-workload-spec-update", &options, http.MethodPut, route, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the partial workload spec update body")
	return command
}

func newClusterK8sAppConfigResetCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var fileName, requestFile string
	command := &cobra.Command{
		Use:   "k8s-app-config-reset <cluster-id> [file]",
		Short: "Reset one Kubernetes Application template configmap file back to image default",
		Example: "stx cluster k8s-app-config-reset 1 --file-name hazelcast-worker.yaml --confirm\n" +
			"stx cluster k8s-app-config-reset 1 hazelcast-worker.yaml --confirm",
		Args: usageArgs(cobra.RangeArgs(1, 2)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				resolvedFile := strings.TrimSpace(fileName)
				if len(args) == 2 {
					posFile := strings.TrimSpace(args[1])
					if resolvedFile != "" && resolvedFile != posFile {
						return clioutput.NewError(clioutput.CodeUsage, "positional file argument and --file-name must match when both are provided", clioutput.ExitUsage, false)
					}
					resolvedFile = posFile
				}
				if resolvedFile == "" {
					return clioutput.NewError(clioutput.CodeUsage, "--file-name, positional file argument, or --request-file is required", clioutput.ExitUsage, false)
				}
				body = map[string]any{"file_name": resolvedFile}
			}
			route := "/api/v1/clusters/" + url.PathEscape(args[0]) + "/k8s/configmap/reset"
			return executeClusterWrite(command, storeProvider, "cluster.k8s-app-config-reset", &options, http.MethodPost, route, body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().StringVar(&fileName, "file-name", "", "ConfigMap file name to reset to image default")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

func newClusterK8sPrecheckCommand(storeProvider authStoreProvider) *cobra.Command {
	var hostID int64
	var masterReplicas, hybridReplicas int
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
					"master_replicas":     masterReplicas,
					"hybrid_replicas":     hybridReplicas,
				}
			}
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
	command.Flags().IntVar(&masterReplicas, "master-replicas", 0, "Planned master replicas")
	command.Flags().IntVar(&hybridReplicas, "hybrid-replicas", 0, "Planned hybrid replicas")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}

type k8sAppTemplateOptions struct {
	environment             string
	name                    string
	description             string
	clusterCode             string
	hostID                  int64
	k8sNamespace            string
	image                   string
	version                 string
	serviceAccount          string
	accessMode              string
	externalBaseURL         string
	stxCallbackURL          string
	enableEventChannel      bool
	enableHazelcastRestV1   bool
	exposeMasterNodePort    bool
	imagePullPolicy         string
	pullStrategy            string
	pullSecrets             string
	checkpointPVC           string
	secretRef               string
	startupTimeoutMillis    int64
	masterCPUCores          int
	masterMemoryMB          int
	masterPort              int
	masterHTTPPort          int
	workerCount             int
	workerCPUCores          int
	workerMemoryMB          int
	workerSlots             int
	ephemeralRetentionHours int
	javaProxyMode           string
	javaProxyPort           int
	javaProxyNodePort       int
	requestFile             string
}

func addK8sAppTemplateFlags(command *cobra.Command, opts *k8sAppTemplateOptions, omitEmptyPullSecrets bool) *bodyFlagSet {
	bindings := &bodyFlagSet{}
	bindings.bindString(command, &opts.name, "name", "", "Template cluster name")
	bindings.bindString(command, &opts.environment, "environment", "", "Cluster environment (dev, test, prod or empty)")
	bindings.bindString(command, &opts.description, "description", "", "Template description")
	bindings.bindString(command, &opts.clusterCode, "cluster-code", "", "Optional Kubernetes cluster code")
	bindings.bindInt64(command, &opts.hostID, "host-id", 0, "Kubernetes host ID")
	bindings.bindString(command, &opts.k8sNamespace, "k8s-namespace", "", "Target Kubernetes namespace", "namespace")
	bindings.bindString(command, &opts.image, "image", "", "SeaTunnel container image")
	bindings.bindString(command, &opts.version, "version", "", "SeaTunnel engine version")
	bindings.bindString(command, &opts.serviceAccount, "service-account", "", "Required Application Engine ServiceAccount")
	bindings.bindString(command, &opts.accessMode, "access-mode", "", "Kubernetes access mode (in_cluster or external)")
	bindings.bindString(command, &opts.externalBaseURL, "external-base-url", "", "External base URL for NodePort/Ingress access")
	bindings.bindString(command, &opts.stxCallbackURL, "stx-callback-url", "", "STX callback URL reachable from engine Pods")
	bindings.bindBool(command, &opts.enableEventChannel, "enable-event-channel", false, "Enable template-level engine event reporting channel")
	bindings.bindBool(command, &opts.enableHazelcastRestV1, "enable-hazelcast-rest-v1", false, "Enable Hazelcast REST V1 on Master port (5801, default on for 3.1.0, in-cluster Headless Service only without Basic Auth)")
	bindings.bindBool(command, &opts.exposeMasterNodePort, "expose-master-node-port", false, "Expose a temporary NodePort Service (<appID>-rest) in external mode for metrics and REST access (default on in external mode; auto-deleted on job completion)")
	bindings.bindString(command, &opts.imagePullPolicy, "image-pull-policy", "", "Image pull policy (Always, IfNotPresent, Never)")
	bindings.bindString(command, &opts.pullStrategy, "image-pull-strategy", "", "Image pull credential strategy (auto, cluster_global, manual)")
	bindings.bindCSV(command, &opts.pullSecrets, "image-pull-secrets", "", "Comma separated pull secret names", omitEmptyPullSecrets)
	bindings.bindString(command, &opts.checkpointPVC, "checkpoint-pvc", "", "Optional Checkpoint PVC name")
	bindings.bindString(command, &opts.secretRef, "secret-ref", "", "Optional existing Kubernetes Secret reference")
	bindings.bindInt64(command, &opts.startupTimeoutMillis, "startup-timeout-millis", 0, "Application startup timeout in milliseconds")
	bindings.bindIntAliases(command, &opts.masterCPUCores, "master-cpu", []string{"master-cpu-cores"}, 0, "Master CPU cores", "master_cpu_cores")
	bindings.bindIntAliases(command, &opts.masterMemoryMB, "master-memory", []string{"master-memory-mb"}, 0, "Master memory in MB", "master_memory_mb")
	bindings.bindInt(command, &opts.masterPort, "master-port", 0, "Master Hazelcast port")
	bindings.bindInt(command, &opts.masterHTTPPort, "master-http-port", 0, "Master REST HTTP port")
	bindings.bindInt(command, &opts.workerCount, "worker-count", 0, "Worker Pod count per job")
	bindings.bindIntAliases(command, &opts.workerCPUCores, "worker-cpu", []string{"worker-cpu-cores"}, 0, "Worker CPU cores", "worker_cpu_cores")
	bindings.bindIntAliases(command, &opts.workerMemoryMB, "worker-memory", []string{"worker-memory-mb"}, 0, "Worker memory in MB", "worker_memory_mb")
	bindings.bindInt(command, &opts.workerSlots, "worker-slots", 0, "Worker execution slots")
	bindings.bindInt(command, &opts.ephemeralRetentionHours, "ephemeral-retention-hours", 0, "Hours to retain finished ephemeral instances")
	bindings.bindString(command, &opts.javaProxyMode, "java-proxy-mode", "", "STX Java Proxy mode (managed, reuse_cluster, external, disabled)")
	bindings.bindInt(command, &opts.javaProxyPort, "java-proxy-port", 0, "STX Java Proxy port (30000-32767 auto-aligns NodePort in external mode)")
	bindings.bindInt(command, &opts.javaProxyNodePort, "java-proxy-node-port", 0, "Optional NodePort (30000-32767) override for STX Java Proxy in external mode")
	command.Flags().StringVar(&opts.requestFile, "request-file", "", "JSON file containing the complete request body")
	return bindings
}

func newClusterK8sAppTemplateCreateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var opts k8sAppTemplateOptions
	var bindings *bodyFlagSet
	command := &cobra.Command{
		Use:   "k8s-app-template-create",
		Short: "Create a Kubernetes Application template",
		Long:  "Create a Kubernetes Application template cluster backed by a registered Kubernetes host. A dedicated Application Engine ServiceAccount is required.",
		Example: "stx cluster k8s-app-template-create --name demo-app --host-id 1 --k8s-namespace seatunnel --image apache/seatunnel:3.1.0 --service-account seatunnel-application --access-mode external --confirm\n" +
			"stx cluster k8s-app-template-create --request-file app-template.json --confirm",
		Args: usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(opts.requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				if strings.TrimSpace(opts.name) == "" || strings.TrimSpace(opts.k8sNamespace) == "" || strings.TrimSpace(opts.image) == "" || strings.TrimSpace(opts.serviceAccount) == "" || opts.hostID <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--name, --host-id, --k8s-namespace, --image, and --service-account are required", clioutput.ExitUsage, false)
				}
				body = map[string]any{}
				if err := bindings.applyChanged(command, body); err != nil {
					return err
				}
			}
			return executeClusterWrite(command, storeProvider, "cluster.k8s-app-template-create", &options, http.MethodPost, "/api/v1/clusters/kubernetes/application-templates", body)
		},
	}
	addSecureWriteFlags(command, &options)
	bindings = addK8sAppTemplateFlags(command, &opts, true)
	return command
}

func newClusterK8sAppTemplateUpdateCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var opts k8sAppTemplateOptions
	var bindings *bodyFlagSet
	command := &cobra.Command{
		Use:   "k8s-app-template-update <id>",
		Short: "Update a Kubernetes Application template",
		Long:  "Update a Kubernetes Application template via --request-file or field flags. When using field flags, existing template settings are fetched and merged before sending the update.",
		Example: "stx cluster k8s-app-template-update 1 --access-mode external --worker-count 2 --confirm\n" +
			"stx cluster k8s-app-template-update 1 --request-file app-template.json --confirm",
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			body, err := requestBodyFromFile(opts.requestFile)
			if err != nil {
				return err
			}
			clusterID := url.PathEscape(args[0])
			updatePath := fmt.Sprintf("/api/v1/clusters/%s/k8s/application-template", clusterID)
			if body != nil {
				return executeClusterWrite(command, storeProvider, "cluster.k8s-app-template-update", &options, http.MethodPut, updatePath, body)
			}
			if !bindings.anyChanged(command) {
				return clioutput.NewError(clioutput.CodeUsage, "at least one update flag or --request-file is required", clioutput.ExitUsage, false)
			}
			if command.Flags().Changed("host-id") && opts.hostID <= 0 {
				return clioutput.NewError(clioutput.CodeUsage, "--host-id must be positive", clioutput.ExitUsage, false)
			}

			operationID := "cluster.k8s-app-template-update"
			client, headers, err := prepareSecureWrite(command, storeProvider, operationID, &options, clusterOperationImpact(operationID))
			if err != nil {
				return err
			}

			body = map[string]any{}
			var existing clusterTemplateSnapshot
			_, getErr := client.Request(command.Context(), http.MethodGet, "/api/v1/clusters/"+clusterID, nil, &existing)
			if getErr == nil {
				populateAppTemplateRequestFromCluster(body, existing)
			}
			if err := bindings.applyChanged(command, body); err != nil {
				return err
			}
			if getErr != nil && !hasRequiredK8sAppTemplateFields(body) {
				return getErr
			}

			var data any
			requestID, err := client.RequestWithHeaders(command.Context(), http.MethodPut, updatePath, body, headers, &data)
			if err != nil {
				return handleSecureWriteError(command, operationID, err)
			}
			return renderWriteResult(command, operationID, requestID, data, "")
		},
	}
	addSecureWriteFlags(command, &options)
	bindings = addK8sAppTemplateFlags(command, &opts, false)
	return command
}

type clusterTemplateSnapshot struct {
	Name        string         `json:"name"`
	ClusterCode string         `json:"cluster_code"`
	Description string         `json:"description"`
	Version     string         `json:"version"`
	K8sHostID   uint           `json:"k8s_host_id"`
	Config      map[string]any `json:"config"`
}

func populateAppTemplateRequestFromCluster(body map[string]any, clusterData clusterTemplateSnapshot) {
	if strings.TrimSpace(clusterData.Name) != "" {
		body["name"] = strings.TrimSpace(clusterData.Name)
	}
	if strings.TrimSpace(clusterData.ClusterCode) != "" {
		body["cluster_code"] = strings.TrimSpace(clusterData.ClusterCode)
	}
	if strings.TrimSpace(clusterData.Description) != "" {
		body["description"] = strings.TrimSpace(clusterData.Description)
	}
	if strings.TrimSpace(clusterData.Version) != "" {
		body["version"] = strings.TrimSpace(clusterData.Version)
	}
	if clusterData.K8sHostID > 0 {
		body["host_id"] = clusterData.K8sHostID
	}
	rawApp, ok := clusterData.Config["kubernetes_application"].(map[string]any)
	if !ok {
		return
	}
	for key, value := range rawApp {
		if key == "java_proxy" {
			if proxy, ok := value.(map[string]any); ok {
				copyNonNilMapField(body, "java_proxy_mode", proxy["mode"])
				copyNonNilMapField(body, "java_proxy_reuse_cluster_id", proxy["reuse_cluster_id"])
				copyNonNilMapField(body, "java_proxy_jvm_opts", proxy["jvm_opts"])
				copyNonNilMapField(body, "java_proxy_external_url", proxy["external_url"])
				copyNonNilMapField(body, "java_proxy_port", proxy["port"])
				copyNonNilMapField(body, "java_proxy_node_port", proxy["node_port"])
			}
			continue
		}
		body[key] = value
	}
}

func copyNonNilMapField(dst map[string]any, key string, value any) {
	if value != nil {
		dst[key] = value
	}
}

func hasRequiredK8sAppTemplateFields(body map[string]any) bool {
	for _, key := range []string{"name", "namespace", "image", "service_account"} {
		text, _ := body[key].(string)
		if strings.TrimSpace(text) == "" {
			return false
		}
	}
	switch v := body["host_id"].(type) {
	case int64:
		return v > 0
	case uint:
		return v > 0
	case int:
		return v > 0
	case float64:
		return v > 0
	default:
		return false
	}
}

func newClusterK8sAppPrecheckCommand(storeProvider authStoreProvider) *cobra.Command {
	var hostID int64
	var templateClusterID uint
	var exposeMasterNodePort bool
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
				if command.Flags().Changed("expose-master-node-port") {
					body["expose_master_node_port"] = exposeMasterNodePort
				}
				if command.Flags().Changed("template-cluster-id") && templateClusterID > 0 {
					body["template_cluster_id"] = templateClusterID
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
	command.Flags().BoolVar(&exposeMasterNodePort, "expose-master-node-port", false, "Check services delete RBAC required to reclaim temporary <appID>-rest NodePort Services")
	command.Flags().UintVar(&templateClusterID, "template-cluster-id", 0, "Optional existing Application template cluster ID to inherit expose_master_node_port setting")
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

func newClusterK8sEphemeralCleanupCommand(storeProvider authStoreProvider) *cobra.Command {
	var options secureWriteOptions
	var parentClusterID, clusterID uint
	var olderThanHours int
	var onlyExpired, all, deleteK8sJobs bool
	var requestFile string
	command := &cobra.Command{
		Use:   "k8s-ephemeral-cleanup",
		Short: "Clean up finished ephemeral Kubernetes Application instances",
		Long: "Clean up terminal auto-registered Kubernetes Application instances. " +
			"By default, only expired instances (only_expired=true) are removed. " +
			"Specify --older-than-hours to filter by finished age, or pass --all to clean every terminal instance.",
		Example: "stx cluster k8s-ephemeral-cleanup --confirm\n" +
			"stx cluster k8s-ephemeral-cleanup --parent-cluster-id 18 --older-than-hours 24 --confirm\n" +
			"stx cluster k8s-ephemeral-cleanup --all --confirm",
		Args: usageArgs(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			body, err := requestBodyFromFile(requestFile)
			if err != nil {
				return err
			}
			if body == nil {
				body = map[string]any{}
				parentChanged := command.Flags().Changed("parent-cluster-id")
				clusterChanged := command.Flags().Changed("cluster-id")
				if parentChanged && parentClusterID == 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--parent-cluster-id must be positive", clioutput.ExitUsage, false)
				}
				if clusterChanged && clusterID == 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--cluster-id must be positive", clioutput.ExitUsage, false)
				}
				if parentChanged && clusterChanged && parentClusterID != clusterID {
					return clioutput.NewError(clioutput.CodeUsage, "--parent-cluster-id and --cluster-id must match when both are provided", clioutput.ExitUsage, false)
				}
				resolvedParentID := parentClusterID
				if !parentChanged && clusterChanged {
					resolvedParentID = clusterID
				}
				if resolvedParentID > 0 {
					body["parent_cluster_id"] = resolvedParentID
				}

				olderChanged := command.Flags().Changed("older-than-hours")
				if olderChanged && olderThanHours <= 0 {
					return clioutput.NewError(clioutput.CodeUsage, "--older-than-hours must be positive", clioutput.ExitUsage, false)
				}
				onlyExpiredChanged := command.Flags().Changed("only-expired")
				if all && (olderChanged || (onlyExpiredChanged && onlyExpired)) {
					return clioutput.NewError(clioutput.CodeUsage, "--all cannot be combined with --older-than-hours or --only-expired=true", clioutput.ExitUsage, false)
				}
				if olderChanged {
					body["older_than_hours"] = olderThanHours
				}
				switch {
				case onlyExpiredChanged:
					body["only_expired"] = onlyExpired
				case all:
					body["only_expired"] = false
				case !olderChanged:
					body["only_expired"] = true
				}
				if command.Flags().Changed("delete-k8s-jobs") {
					body["delete_k8s_jobs"] = deleteK8sJobs
				}
			}
			return executeClusterWrite(command, storeProvider, "cluster.k8s-ephemeral-cleanup", &options, http.MethodPost, "/api/v1/clusters/k8s/ephemeral/cleanup", body)
		},
	}
	addSecureWriteFlags(command, &options)
	command.Flags().UintVar(&parentClusterID, "parent-cluster-id", 0, "Optional parent template cluster ID to scope cleanup")
	command.Flags().UintVar(&clusterID, "cluster-id", 0, "Alias of --parent-cluster-id to scope cleanup to one template cluster")
	command.Flags().IntVar(&olderThanHours, "older-than-hours", 0, "Optional minimum finished age in hours before cleanup")
	command.Flags().BoolVar(&onlyExpired, "only-expired", false, "Restrict cleanup to instances past retention hours (defaults to true unless --older-than-hours or --all is passed)")
	command.Flags().BoolVar(&all, "all", false, "Clean up all finished ephemeral instances regardless of retention hours")
	command.Flags().BoolVar(&deleteK8sJobs, "delete-k8s-jobs", false, "Also delete Kubernetes Job resources for cleaned instances")
	command.Flags().StringVar(&requestFile, "request-file", "", "JSON file containing the complete request body")
	return command
}
