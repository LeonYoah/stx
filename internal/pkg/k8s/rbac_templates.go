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

package k8s

import (
	"fmt"
	"strings"
)

const (
	DefaultSTXManagerServiceAccount      = "stx-manager"
	DefaultSeaTunnelRunnerServiceAccount = "seatunnel-runner"
	DefaultSeaTunnelAppServiceAccount    = "seatunnel-application"
)

type MinimalRBACOptions struct {
	IncludeDeleteRules    bool
	IncludeSecretRules    bool
	IncludeAppSubmitRules bool
}

func normalizeTemplateNamespace(namespace string) string {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return "seatunnel"
	}
	return ns
}

func normalizeRunnerSA(runnerSA string) string {
	sa := strings.TrimSpace(runnerSA)
	if sa == "" {
		return DefaultSeaTunnelRunnerServiceAccount
	}
	return sa
}

func normalizeManagerSA(managerSA ...string) string {
	if len(managerSA) > 0 {
		if sa := strings.TrimSpace(managerSA[0]); sa != "" {
			return sa
		}
	}
	return DefaultSTXManagerServiceAccount
}

func RenderMinimalRBACYAML(namespace string, managerSA ...string) string {
	return RenderMinimalRBACYAMLWithOptions(
		namespace,
		normalizeManagerSA(managerSA...),
		MinimalRBACOptions{
			IncludeDeleteRules: false,
			IncludeSecretRules: false,
		},
	)
}

func RenderMinimalRBACYAMLWithOptions(namespace, managerSA string, opts MinimalRBACOptions) string {
	ns := normalizeTemplateNamespace(namespace)
	manager := normalizeManagerSA(managerSA)

	var b strings.Builder
	b.WriteString(fmt.Sprintf(`# STX 控制面单命名空间权限模板 / STX single-namespace control-plane RBAC template
# 仅授权 STX 控制面在当前命名空间内部署、更新与读取日志 / Scoped strictly to control-plane deploy, update, and logs in one namespace
apiVersion: v1
kind: ServiceAccount
metadata:
  name: %s
  namespace: %s
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: %s-role
  namespace: %s
rules:
`, manager, ns, manager, ns))

	writeManagerRoleRules(&b, opts)

	b.WriteString(fmt.Sprintf(`---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: %s-binding
  namespace: %s
subjects:
  - kind: ServiceAccount
    name: %s
    namespace: %s
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: %s-role
`, manager, ns, manager, ns, manager))

	return b.String()
}

func writeManagerRoleRules(b *strings.Builder, opts MinimalRBACOptions) {
	b.WriteString(`  # --- Core runtime and deployment permissions ---
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: ["metrics.k8s.io"]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
  - apiGroups: [""]
    resources: ["services", "configmaps"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: [""]
    resources: ["serviceaccounts"]
    verbs: ["get", "list"]
  - apiGroups: ["apps"]
    resources: ["statefulsets", "deployments"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: ["apps"]
    resources: ["replicasets"]
    verbs: ["get", "list"]
`)

	if opts.IncludeDeleteRules {
		b.WriteString(`  # --- 可选块：STX 页面直接卸载、强制删除作业与单 Pod 重建；不勾选时缩容/挂起停机并由 K8s TTL 自动回收 ---
  # --- Optional: UI uninstall, force-delete jobs & single-pod recreate; when omitted, workloads scale to 0 / suspend and GC via TTL ---
  - apiGroups: ["apps"]
    resources: ["statefulsets", "deployments"]
    verbs: ["delete"]
  - apiGroups: ["batch"]
    resources: ["jobs"]
    verbs: ["delete"]
  - apiGroups: [""]
    resources: ["services", "configmaps"]
    verbs: ["delete"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["delete", "deletecollection"]
`)
	}
	if opts.IncludeSecretRules {
		b.WriteString(`  # --- 可选块：STX 自动代建私仓拉取 Secret；由运维预建 imagePullSecrets 时无需勾选 ---
  # --- Optional: STX auto pull-secret provisioning; skip when admins pre-create imagePullSecrets ---
  - apiGroups: [""]
    resources: ["secrets"]
    verbs: ["get", "list", "create", "update", "delete"]
`)
	}
	if opts.IncludeAppSubmitRules {
		b.WriteString(`  # --- 可选块：支持提交、观测与回收 Kubernetes Application 作业（含 job.conf Secret 读取、创建与回滚清理及临时 -rest Service 回收；删除模板 Proxy 或托管 ConfigMap 请同时勾选删除权限）---
  # --- Optional: Submit, observe, and reclaim Kubernetes Application jobs (includes job.conf Secret get/create/delete rollback and temporary -rest Service reclaim; enable Delete rules to delete template Proxy or managed ConfigMaps) ---
  - apiGroups: ["batch"]
    resources: ["jobs"]
    verbs: ["get", "list", "create", "patch", "delete"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["delete", "deletecollection"]
  - apiGroups: [""]
    resources: ["services"]
    verbs: ["delete"]
  - apiGroups: [""]
    resources: ["events"]
    verbs: ["list"]
  - apiGroups: [""]
    resources: ["secrets"]
    verbs: ["get", "create", "delete"]
`)
	}
}

func RenderNamespaceGrantYAML(targetNs, subjectNs, subjectSA string, opts MinimalRBACOptions) string {
	target := normalizeTemplateNamespace(targetNs)
	subject := normalizeManagerSA(subjectSA)
	subjectNamespace := strings.TrimSpace(subjectNs)
	if subjectNamespace == "" {
		subjectNamespace = target
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf(`apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: %s-role
  namespace: %s
rules:
`, subject, target))
	writeManagerRoleRules(&b, opts)
	b.WriteString(fmt.Sprintf(`---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: %s-binding
  namespace: %s
subjects:
  - kind: ServiceAccount
    name: %s
    namespace: %s
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: %s-role
`, subject, target, subject, subjectNamespace, subject))
	return b.String()
}

func RenderSeaTunnelRunnerRBACYAML(namespace, runnerSA string) string {
	ns := normalizeTemplateNamespace(namespace)
	runner := normalizeRunnerSA(runnerSA)
	return fmt.Sprintf(`# SeaTunnel 引擎运行账号权限模板（与 STX 控制面账号完全独立）
# Standalone SeaTunnel engine runner RBAC template (isolated from STX control-plane SA)
# 仅在启用 K8s API 节点发现或需要绑定专属 Pod 身份时应用；默认 DNS 服务发现无需任何 K8s API 权限
# Apply only when using K8s API discovery or dedicated pod identity; default DNS discovery needs zero K8s API permissions
apiVersion: v1
kind: ServiceAccount
metadata:
  name: %s
  namespace: %s
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: %s-role
  namespace: %s
rules:
  - apiGroups: [""]
    resources: ["endpoints", "pods", "services"]
    verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: %s-binding
  namespace: %s
subjects:
  - kind: ServiceAccount
    name: %s
    namespace: %s
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: %s-role
`, runner, ns, runner, ns, runner, ns, runner, ns, runner)
}

func RenderSeaTunnelAppRunnerRBACYAML(namespace, appSA string) string {
	ns := normalizeTemplateNamespace(namespace)
	sa := strings.TrimSpace(appSA)
	if sa == "" {
		sa = DefaultSeaTunnelAppServiceAccount
	}
	return fmt.Sprintf(`# SeaTunnel Kubernetes Application 引擎运行账号权限模板（与 STX 控制面账号完全独立）
# Standalone SeaTunnel Kubernetes Application engine RBAC template (isolated from STX control-plane SA)
# Application 模式下 Master Pod 需按需动态创建与回收 Worker Pod，请提前在目标命名空间应用此模板
# Required in Application mode so the Master Pod can dynamically create and reclaim Worker Pods
apiVersion: v1
kind: ServiceAccount
metadata:
  name: %s
  namespace: %s
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: %s-role
  namespace: %s
rules:
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list", "watch", "create", "delete", "deletecollection"]
  - apiGroups: ["batch"]
    resources: ["jobs"]
    verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: %s-binding
  namespace: %s
subjects:
  - kind: ServiceAccount
    name: %s
    namespace: %s
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: %s-role
`, sa, ns, sa, ns, sa, ns, sa, ns, sa)
}

func RenderNodeMetricsClusterRoleYAML(managerSA string, namespaces ...string) string {
	manager := normalizeManagerSA(managerSA)
	name := manager + "-node-metrics"
	var b strings.Builder
	b.WriteString(fmt.Sprintf(`# STX 控制面节点级资源监控权限模板（可选增强层：Kubelet stats/summary 与 Node Conditions）
# STX control-plane node-level resource monitoring template (optional: kubelet stats/summary and node conditions)
# 仅当需要在 K8s 面板展示 PVC 磁盘用量与节点压力状态时应用；容器 CPU/内存基础层无需此 ClusterRole
# Apply only when PVC usage and node pressure visibility is wanted; container CPU/memory works without it
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: %s
rules:
  - apiGroups: [""]
    resources: ["nodes", "nodes/proxy"]
    verbs: ["get", "list"]
`, name))
	subjects := namespaces
	if len(subjects) == 0 {
		subjects = []string{"seatunnel"}
	}
	for _, ns := range subjects {
		ns = normalizeTemplateNamespace(ns)
		b.WriteString(fmt.Sprintf(`---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: %s-%s
subjects:
  - kind: ServiceAccount
    name: %s
    namespace: %s
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: %s
`, name, ns, manager, ns, name))
	}
	return b.String()
}

func RenderTokenCommand(namespace string, managerSA ...string) string {
	ns := normalizeTemplateNamespace(namespace)
	manager := normalizeManagerSA(managerSA...)
	return fmt.Sprintf("kubectl -n %s create token %s --duration=87600h", ns, manager)
}

func RenderKubeconfigCommand(namespace string, managerSA ...string) string {
	ns := normalizeTemplateNamespace(namespace)
	manager := normalizeManagerSA(managerSA...)
	return fmt.Sprintf(`SERVER=$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')
CA=$(kubectl config view --raw --minify --flatten -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
TOKEN=$(kubectl -n %s create token %s --duration=87600h)
cat <<EOF > stx-kubeconfig.yaml
apiVersion: v1
kind: Config
clusters:
- name: stx-cluster
  cluster:
    server: ${SERVER}
    certificate-authority-data: ${CA}
contexts:
- name: stx-context
  context:
    cluster: stx-cluster
    namespace: %s
    user: %s
current-context: stx-context
users:
- name: %s
  user:
    token: ${TOKEN}
EOF`, ns, manager, ns, manager, manager)
}
