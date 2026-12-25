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

package operation

func k8sOperationSpecs() []OperationSpec {
	return []OperationSpec{
		k8sReadOperation(
			"host.test-connection", []string{"host", "test-connection"}, "Test kubernetes host connectivity and RBAC",
			"POST", "/api/v1/hosts/:id/test-connection",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Host ID"}},
			"stx host test-connection 1",
		),
		k8sManualReadOperation(
			"host.k8s-test-draft", []string{"host", "test-k8s"}, "Probe draft or rotation kubernetes credentials without saving",
			"POST", "/api/v1/hosts/k8s/test-connection",
			[]InputSpec{},
			"stx host test-k8s --request-file k8s-draft.json",
		),
		k8sManualReadOperation(
			"host.k8s-inspect-kubeconfig", []string{"host", "inspect-kubeconfig"}, "Inspect kubeconfig contexts and portability warnings",
			"POST", "/api/v1/hosts/k8s/inspect-kubeconfig",
			[]InputSpec{},
			"stx host inspect-kubeconfig --kubeconfig @~/.kube/config",
		),
		k8sReadOperation(
			"host.k8s-namespaces", []string{"host", "k8s-namespaces"}, "List visible kubernetes namespaces",
			"GET", "/api/v1/hosts/:id/k8s/namespaces",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Host ID"}},
			"stx host k8s-namespaces 1",
		),
		k8sReadOperation(
			"host.k8s-namespace-objects", []string{"host", "k8s-namespace-objects"}, "List existing namespace objects (secrets/all_secrets/serviceaccounts/pvcs/configmaps/sa_pull_secrets)",
			"GET", "/api/v1/hosts/:id/k8s/namespaces/:namespace/objects",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Host ID"},
				{Name: "namespace", Location: InputPath, Required: true, Description: "Namespace"},
				{Name: "kind", Location: InputQuery, Required: true, Description: "secrets|all_secrets|serviceaccounts|pvcs|configmaps|sa_pull_secrets"},
				{Name: "sa", Location: InputQuery, Required: false, Description: "ServiceAccount name when kind=sa_pull_secrets"},
			},
			"stx host k8s-namespace-objects 1 seatunnel --kind secrets",
		),
		k8sReadOperation(
			"host.k8s-node-scheduling", []string{"host", "k8s-node-scheduling"}, "Inspect Kubernetes cluster node labels and taints for pod scheduling",
			"GET", "/api/v1/hosts/:id/k8s/node-scheduling",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Host ID"}},
			"stx host k8s-node-scheduling 1",
		),
		k8sReadOperation(
			"host.k8s-discover", []string{"host", "k8s-discover"}, "Discover adoptable SeaTunnel clusters in a namespace",
			"GET", "/api/v1/hosts/:id/k8s/discover",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Host ID"},
				{Name: "namespace", Flag: "k8s-namespace", Location: InputQuery, Required: false, Description: "Target Kubernetes namespace"},
			},
			"stx host k8s-discover 1 --k8s-namespace seatunnel",
		),
		k8sReadOperation(
			"host.k8s-local", []string{"host", "k8s", "local"}, "Show local in-cluster runtime and registration state",
			"GET", "/api/v1/hosts/k8s/local",
			[]InputSpec{},
			"stx host k8s local",
		),
		clusterGeneratedOperation(
			"host.k8s-local-register", []string{"host", "k8s", "local", "register"}, "Register the local in-cluster kubernetes host",
			"POST", "/api/v1/hosts/k8s/local", RiskR1,
			"登记本集群会创建一条 kubernetes 主机登记记录（in_cluster 认证），仅在 STX 运行于 Pod 内时可用。",
			"stx host k8s local register --confirm",
			[]InputSpec{{Name: "environment", Location: InputBody, Description: "Initial host environment: dev, test or prod"}},
		),
		k8sReadOperation(
			"host.agent-endpoint.get", []string{"host", "agent-endpoint", "get"}, "Inspect external HTTP and gRPC endpoints resolved across K8s, Docker, and host deployments",
			"GET", "/api/v1/hosts/agent-endpoint",
			[]InputSpec{},
			"stx host agent-endpoint get",
		),
		clusterGeneratedOperation(
			"host.agent-endpoint.update", []string{"host", "agent-endpoint", "set"}, "Configure or clear runtime external HTTP and gRPC overrides across K8s, Docker, and host deployments",
			"PUT", "/api/v1/hosts/agent-endpoint", RiskR1,
			"更新接入地址覆盖值会立即影响后续生成的 Agent 安装命令、下发参数以及非 K8s 集群事件/预览回调。",
			"stx host agent-endpoint set --external-url https://stx.example.com --grpc-addr 10.0.1.5:30890 --confirm",
			[]InputSpec{
				{Name: "external_url", Flag: "external-url", Location: InputBody, Required: false, Description: "External HTTP(S) base URL reachable by remote VMs (empty clears override)"},
				{Name: "grpc_addr", Flag: "grpc-addr", Location: InputBody, Required: false, Description: "External gRPC host:port reachable by remote VMs (empty clears override)"},
			},
		),

		clusterBodyOperation(
			"cluster.kubernetes-create", []string{"cluster", "kubernetes-create"}, "Create a kubernetes cluster (adopt or deploy)",
			"POST", "/api/v1/clusters/kubernetes", RiskR1,
			"创建 K8s 集群会写入集群登记；stx_deployed 会在目标 Namespace 创建 StatefulSet/Service/ConfigMap 与 STX Java Proxy。",
			[]InputSpec{
				{Name: "name", Location: InputBody, Required: true, Description: "Cluster name"},
				{Name: "host_id", Location: InputBody, Required: true, Description: "Kubernetes host ID"},
				{Name: "management_source", Location: InputBody, Required: true, Description: "adopted or stx_deployed"},
				{Name: "namespace", Location: InputBody, Required: true, Description: "Target namespace"},
				{Name: "deployment_mode", Flag: "deployment-mode", Location: InputBody, Required: false, Description: "Deployment mode (separated or hybrid)"},
				{Name: "hybrid_workload_name", Flag: "hybrid-workload-name", Location: InputBody, Required: false, Description: "Hybrid StatefulSet or Deployment workload name"},
				{Name: "node_selector", Flag: "node-selector", Location: InputBody, Required: false, Description: "Shared Kubernetes nodeSelector label map"},
				{Name: "master_node_selector", Flag: "master-node-selector", Location: InputBody, Required: false, Description: "Master-only Kubernetes nodeSelector label map"},
				{Name: "worker_node_selector", Flag: "worker-node-selector", Location: InputBody, Required: false, Description: "Worker-only Kubernetes nodeSelector label map"},
				{Name: "tolerations", Location: InputBody, Required: false, Description: "Shared Kubernetes pod tolerations"},
				{Name: "master_tolerations", Flag: "master-tolerations", Location: InputBody, Required: false, Description: "Master-only Kubernetes pod tolerations"},
				{Name: "worker_tolerations", Flag: "worker-tolerations", Location: InputBody, Required: false, Description: "Worker-only Kubernetes pod tolerations"},
			},
			"stx cluster kubernetes-create --request-file cluster.json --confirm",
		),
		clusterGeneratedOperation(
			"cluster.k8s-scale", []string{"cluster", "k8s-scale"}, "Scale kubernetes cluster master/worker replicas",
			"POST", "/api/v1/clusters/:id/k8s/scale", RiskR1,
			"扩缩容直接修改 StatefulSet 副本数，可能影响正在执行的作业。",
			"stx cluster k8s-scale 1 --component worker --replicas 3 --confirm",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "component", Location: InputBody, Required: true, Description: "master, worker, or hybrid"},
				{Name: "replicas", Location: InputBody, Type: "int", Required: true, Description: "Target replicas"},
			},
		),
		clusterGeneratedOperation(
			"cluster.k8s-rollout-restart", []string{"cluster", "k8s-rollout-restart"}, "Rolling restart kubernetes cluster components",
			"POST", "/api/v1/clusters/:id/k8s/rollout-restart", RiskR1,
			"滚动重启会逐个重建 Pod，期间作业可能 failover。",
			"stx cluster k8s-rollout-restart 1 --component worker --confirm",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "component", Location: InputBody, Required: true, Description: "master, worker, or hybrid"},
			},
		),
		clusterNonCLIWriteOperation(
			"cluster.k8s-pod-delete", "Delete one engine pod for controller recreation",
			"DELETE", "/api/v1/clusters/:id/k8s/pods/:pod", RiskR1,
			"删除后由工作负载控制器自动重建，该 Pod 上正在执行的作业会 failover。",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "pod", Location: InputPath, Required: true, Description: "Pod name"},
			},
		),
		clusterGeneratedOperation(
			"cluster.k8s-upgrade-image", []string{"cluster", "k8s-upgrade-image"}, "Rolling upgrade kubernetes cluster image tag",
			"POST", "/api/v1/clusters/:id/k8s/upgrade-image", RiskR1,
			"镜像滚动升级会重建全部引擎 Pod 与 STX Java Proxy，是唯一合法的插件变更路径。",
			"stx cluster k8s-upgrade-image 1 --image apache/seatunnel:3.1.1 --confirm",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "image", Location: InputBody, Required: true, Description: "New image tag"},
				{Name: "target_version", Flag: "target-version", Location: InputBody, Required: false, Description: "Optional target SeaTunnel version"},
			},
		),
		k8sClusterReadOperation(
			"cluster.k8s-workload-spec", []string{"cluster", "k8s-workload-spec"}, "Read live kubernetes session workload sizing, scheduling, and ServiceAccount spec",
			"GET", "/api/v1/clusters/:id/k8s/workload-spec",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"}},
			"stx cluster k8s-workload-spec 1",
		),
		clusterBodyOperation(
			"cluster.k8s-workload-spec-update", []string{"cluster", "k8s-workload-spec-update"}, "Partially update live kubernetes session workload sizing, scheduling, and ServiceAccount",
			"PUT", "/api/v1/clusters/:id/k8s/workload-spec", RiskR1,
			"修改工作负载规格、节点调度或 ServiceAccount 会触发 Pod 滚动重建，托管 STX Java Proxy 会同步继承主节点调度配置。",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "request", Location: InputBody, Required: true, Description: "Partial workload spec update payload"},
			},
			"stx cluster k8s-workload-spec-update 1 --request-file workload-spec.json --confirm",
		),
		clusterGeneratedOperation(
			"cluster.k8s-java-proxy-retry", []string{"cluster", "k8s-java-proxy-retry"}, "Retry STX Java Proxy provisioning",
			"POST", "/api/v1/clusters/:id/k8s/java-proxy/retry", RiskR1,
			"重试会重建 STX Java Proxy 工作负载，不影响引擎集群本身。",
			"stx cluster k8s-java-proxy-retry 1 --confirm",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"}},
		),
		k8sClusterReadOperation(
			"cluster.k8s-pods", []string{"cluster", "k8s-pods"}, "List kubernetes cluster pod projection",
			"GET", "/api/v1/clusters/:id/k8s/pods",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"}},
			"stx cluster k8s-pods 1",
		),
		k8sManualReadOperation(
			"cluster.k8s-pod-logs", []string{"cluster", "k8s-pod-logs"}, "Fetch kubernetes pod logs",
			"GET", "/api/v1/clusters/:id/k8s/pods/:pod/logs",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "pod", Location: InputPath, Required: true, Description: "Pod name"},
				{Name: "tail_lines", Flag: "tail-lines", Aliases: []string{"tail_lines"}, Location: InputQuery, Required: false, Description: "Line count (tail or head)"},
				{Name: "mode", Location: InputQuery, Required: false, Description: "Read mode: tail (default) or head"},
				{Name: "previous", Type: "bool", Location: InputQuery, Required: false, Description: "Read logs from the previous container instance"},
				{Name: "since", Location: InputQuery, Required: false, Description: "Only include logs since this RFC3339 time or positive duration such as 1h"},
				{Name: "filter", Location: InputQuery, Required: false, Description: "Log filter pattern"},
				{Name: "context", Location: InputQuery, Required: false, Description: "Context lines around each match"},
			},
			"stx cluster k8s-pod-logs 1 seatunnel-worker-0 --tail-lines 200 --mode tail",
		),
		k8sClusterDownloadOperation(
			"cluster.k8s-pod-logs-download", []string{"cluster", "k8s-pod-logs-download"}, "Download full kubernetes pod logs",
			"/api/v1/clusters/:id/k8s/pods/:pod/logs/download",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "pod", Location: InputPath, Required: true, Description: "Pod name"},
			},
			"stx cluster k8s-pod-logs-download 1 seatunnel-worker-0 --file ./stx-cluster-1-seatunnel-worker-0.log",
		),
		k8sClusterReadOperation(
			"cluster.k8s-configmap", []string{"cluster", "k8s-configmap"}, "Read kubernetes cluster configmap entries",
			"GET", "/api/v1/clusters/:id/k8s/configmap",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"}},
			"stx cluster k8s-configmap 1",
		),
		clusterBodyOperation(
			"cluster.k8s-configmap-update", []string{"cluster", "k8s-configmap-update"}, "Update one configmap file with optional rolling restart",
			"PUT", "/api/v1/clusters/:id/k8s/configmap/:file", RiskR1,
			"修改 ConfigMap 影响全部引擎节点配置；勾选 restart 会触发滚动重启。",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Cluster ID"},
				{Name: "file", Location: InputPath, Required: true, Description: "ConfigMap file key"},
				{Name: "content", Location: InputBody, Required: true, Description: "File content"},
				{Name: "restart", Location: InputBody, Required: false, Description: "Roll restart after update"},
			},
			"stx cluster k8s-configmap-update 1 seatunnel.yaml --request-file cm.json --confirm",
		),
		clusterBodyOperation(
			"cluster.k8s-app-config-reset", []string{"cluster", "k8s-app-config-reset"}, "Reset one Kubernetes Application template configmap file back to image default",
			"POST", "/api/v1/clusters/:id/k8s/configmap/reset", RiskR1,
			"从模板托管 ConfigMap 移除指定文件覆盖并恢复镜像默认；若无剩余文件则同步清理空 ConfigMap 并回退为 image_default。",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Template cluster ID"},
				{Name: "file_name", Flag: "file-name", Location: InputBody, Required: true, Description: "ConfigMap file name to reset"},
			},
			"stx cluster k8s-app-config-reset 1 --file-name hazelcast-worker.yaml --confirm",
		),

		clusterBodyOperation(
			"cluster.k8s-app-template-create", []string{"cluster", "k8s-app-template-create"}, "Create a Kubernetes Application template",
			"POST", "/api/v1/clusters/kubernetes/application-templates", RiskR1,
			"创建 Kubernetes Application 模板登记；选择 STX 托管配置时将创建对应 ConfigMap，并按配置部署 STX Java Proxy。",
			[]InputSpec{
				{Name: "name", Location: InputBody, Required: true, Description: "Template name"},
				{Name: "host_id", Location: InputBody, Required: true, Description: "Kubernetes host ID"},
				{Name: "namespace", Location: InputBody, Required: true, Description: "Target namespace"},
				{Name: "image", Location: InputBody, Required: true, Description: "SeaTunnel image"},
				{Name: "service_account", Location: InputBody, Required: true, Description: "Required Application Engine ServiceAccount"},
				{Name: "image_pull_policy", Flag: "image-pull-policy", Location: InputBody, Required: false, Description: "Image pull policy (Always, IfNotPresent, Never)"},
				{Name: "checkpoint_pvc", Flag: "checkpoint-pvc", Location: InputBody, Required: false, Description: "Optional Checkpoint PVC name"},
				{Name: "stx_callback_url", Flag: "stx-callback-url", Location: InputBody, Required: false, Description: "STX callback URL reachable from engine Pods"},
				{Name: "enable_event_channel", Flag: "enable-event-channel", Type: "bool", Location: InputBody, Required: false, Description: "Enable template-level engine event reporting channel"},
				{Name: "enable_hazelcast_rest_v1", Flag: "enable-hazelcast-rest-v1", Type: "bool", Location: InputBody, Required: false, Description: "Enable Hazelcast REST V1 on Master port (5801, default on for 3.1.0, in-cluster Headless Service only without Basic Auth)"},
				{Name: "expose_master_node_port", Flag: "expose-master-node-port", Type: "bool", Location: InputBody, Required: false, Description: "Expose a temporary NodePort Service (<appID>-rest) in external mode for metrics and REST access (default on in external mode; auto-deleted on job completion)"},
				{Name: "startup_timeout_millis", Flag: "startup-timeout-millis", Type: "int", Location: InputBody, Required: false, Description: "Application startup timeout in milliseconds"},
				{Name: "secret_ref", Flag: "secret-ref", Location: InputBody, Required: false, Description: "Optional existing Kubernetes Secret reference"},
			},
			"stx cluster k8s-app-template-create --request-file app-template.json --confirm",
		),
		clusterBodyOperation(
			"cluster.k8s-app-template-update", []string{"cluster", "k8s-app-template-update"}, "Update a Kubernetes Application template",
			"PUT", "/api/v1/clusters/:id/k8s/application-template", RiskR1,
			"更新 Kubernetes Application 模板配置，将应用于后续新提交的 Application 作业。",
			[]InputSpec{
				{Name: "id", Location: InputPath, Required: true, Description: "Template cluster ID"},
				{Name: "request", Location: InputBody, Required: true, Description: "Updated Application template payload"},
			},
			"stx cluster k8s-app-template-update 1 --request-file app-template.json --confirm",
		),
		k8sManualReadOperation(
			"cluster.k8s-app-precheck", []string{"cluster", "k8s-app-precheck"}, "Precheck Kubernetes Application submission readiness",
			"POST", "/api/v1/clusters/k8s/application-precheck",
			[]InputSpec{
				{Name: "host_id", Location: InputBody, Required: true, Description: "Kubernetes host ID"},
				{Name: "namespace", Location: InputBody, Required: false, Description: "Target namespace"},
				{Name: "service_account", Location: InputBody, Required: false, Description: "Required Application Engine ServiceAccount"},
				{Name: "checkpoint_pvc", Location: InputBody, Required: false, Description: "Optional Checkpoint PVC name"},
				{Name: "image_pull_secrets", Location: InputBody, Required: false, Description: "Optional image pull secrets"},
				{Name: "expose_master_node_port", Flag: "expose-master-node-port", Type: "bool", Location: InputBody, Required: false, Description: "Check services delete RBAC required to reclaim temporary <appID>-rest NodePort Services"},
				{Name: "template_cluster_id", Flag: "template-cluster-id", Type: "int", Location: InputBody, Required: false, Description: "Optional existing Application template cluster ID to inherit expose_master_node_port"},
			},
			"stx cluster k8s-app-precheck --host-id 1 --k8s-namespace default --service-account seatunnel-application",
		),
		k8sClusterReadOperation(
			"cluster.k8s-config-defaults", []string{"cluster", "k8s-config-defaults"}, "Read default engine config files from the STX Java Proxy image",
			"GET", "/api/v1/clusters/:id/k8s/config-defaults",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Cluster or template ID"}},
			"stx cluster k8s-config-defaults 1",
		),
		k8sClusterReadOperation(
			"cluster.k8s-applications", []string{"cluster", "k8s-applications"}, "List live Kubernetes Application jobs under a template",
			"GET", "/api/v1/clusters/:id/k8s/applications",
			[]InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Template cluster ID"}},
			"stx cluster k8s-applications 1",
		),
		clusterBodyOperation(
			"cluster.k8s-ephemeral-cleanup", []string{"cluster", "k8s-ephemeral-cleanup"}, "Clean up finished ephemeral Kubernetes Application instances",
			"POST", "/api/v1/clusters/k8s/ephemeral/cleanup", RiskR1,
			"清理已完成且超过保留期的临时 Application 实例登记记录，不影响父模板和历史作业记录。",
			[]InputSpec{
				{Name: "parent_cluster_id", Flag: "parent-cluster-id", Aliases: []string{"cluster-id"}, Type: "int", Location: InputBody, Required: false, Description: "Optional parent template cluster ID to scope cleanup"},
				{Name: "older_than_hours", Type: "int", Location: InputBody, Required: false, Description: "Optional minimum finished age in hours"},
				{Name: "only_expired", Flag: "only-expired", Type: "bool", Location: InputBody, Required: false, Description: "Restrict cleanup to instances past retention hours"},
				{Name: "delete_k8s_jobs", Flag: "delete-k8s-jobs", Type: "bool", Location: InputBody, Required: false, Description: "Also delete Kubernetes Job resources for cleaned instances"},
			},
			"stx cluster k8s-ephemeral-cleanup --confirm",
		),
	}
}

func k8sReadOperation(id string, commandPath []string, summary, method, route string, inputs []InputSpec, example string) OperationSpec {
	return OperationSpec{
		ID: id, CommandPath: commandPath, Summary: summary, GeneratedCLI: true, Method: method, Route: route,
		Mode: ModeNormal, AuthRequired: true, Risk: RiskR0, Revision: 1, SupportsPick: true,
		Input:         inputs,
		OutputExample: `{"api_version":"v1","operation_id":"` + id + `","request_id":"req_example","data":{},"result_meta":{"complete":true}}`,
		Example:       example,
	}
}

func k8sClusterReadOperation(id string, commandPath []string, summary, method, route string, inputs []InputSpec, example string) OperationSpec {
	spec := k8sReadOperation(id, commandPath, summary, method, route, inputs, example)
	return spec
}

func k8sManualReadOperation(id string, commandPath []string, summary, method, route string, inputs []InputSpec, example string) OperationSpec {
	return OperationSpec{
		ID: id, CommandPath: commandPath, Summary: summary, GeneratedCLI: false, Method: method, Route: route,
		Mode: ModeNormal, AuthRequired: true, Risk: RiskR0, Revision: 1, SupportsPick: true,
		Input:         inputs,
		OutputExample: `{"api_version":"v1","operation_id":"` + id + `","request_id":"req_example","data":{},"result_meta":{"complete":true}}`,
		Example:       example,
	}
}

func k8sClusterDownloadOperation(id string, commandPath []string, summary, route string, inputs []InputSpec, example string) OperationSpec {
	return OperationSpec{
		ID: id, CommandPath: commandPath, Summary: summary, GeneratedCLI: false, Method: "GET", Route: route,
		Mode: ModeDownload, AuthRequired: true, Risk: RiskR0, Revision: 1,
		Input:         inputs,
		OutputExample: `{"api_version":"v1","operation_id":"` + id + `","request_id":"req_example","data":{"cluster_id":1,"pod":"seatunnel-worker-0","file":"/tmp/stx-cluster-1-seatunnel-worker-0.log","size":1024,"sha256":"..."},"result_meta":{"complete":true}}`,
		Example:       example,
	}
}
