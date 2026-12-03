# Design: STX 升级时 K8s 伴生 Proxy 自动跟升与双端 Proxy CI 补齐

## 1. 根因分析

1. **Pod 模板缺少哈希注解与 `SubPath` 限制**：
   `internal/pkg/k8s/java_proxy.go` 中 `ensureProxyDeploymentForSpec` 通过 `SubPath: "stx-java-proxy.jar"` 挂载 `ConfigMap/stx-java-proxy-jar-<code>` 到 `/opt/stx-proxy/stx-java-proxy.jar`。Kubernetes kubelet 不会自动把 ConfigMap 变更同步到 `SubPath` 挂载文件，且 `Deployment.Spec.Template.ObjectMeta` 原先未携带 `stx.seatunnel.apache.org/jar-sha256`，导致即使 ConfigMap 内容更新也不会触发 Pod 重建。
2. **控制面升级后缺少对账入口**：
   无论 `helm upgrade` 还是 Docker/二进制控制面重启，容器或安装包中的 `/opt/stx/lib/stx-java-proxy-v{2,3}.jar` 已刷新，但没有任何启动任务或 `rollout-agents` 步骤去扫描存量 K8s 伴生 `stx-java-proxy` 并把新 jar 推入目标集群 ConfigMap 与 Deployment。
3. **已有更新函数直接覆盖副本数**：
   `ensureProxyDeploymentForSpec` 更新已有 Deployment 时直接覆盖 `existing.Spec.Replicas = 1`，若自动对账复用该行为会破坏用户手动停止（`replicas=0`）的状态。
4. **CI 双端验证缺口**：
   `scripts/ci-helm-kind-smoke.sh` 的 Leg A 中外部 VM Agent 工作目录下未预置 `lib/stx-java-proxy-*.jar`，`handleAgentUpdateProxyJars` 因 `resolveProxyJarDir()` 返回空而跳过 `StepProxy`；同时 Leg A 未创建任何 K8s `managed` 伴生 Proxy 资源，无法在 `helm upgrade` 后检验伴生 Proxy 是否自动滚动换新 jar。

---

## 2. K8s 伴生 Proxy 模板注解与幂等对账（`internal/pkg/k8s/java_proxy.go`）

### 2.1 Pod 模板注解透传与非托管注解保留
- `ensureProxyDeploymentForSpec` 增加 `sha256Hex` 参数，构造 `Deployment.Spec.Template.ObjectMeta.Annotations` 时写入 `proxySHAAnnotation: sha256Hex`（`stx.seatunnel.apache.org/jar-sha256`）。
- 更新已有 `Deployment` 时，复制并保留 `existing.Spec.Template.ObjectMeta.Annotations` 中原有其他键（如 `kubectl.kubernetes.io/restartedAt`），再覆盖 `proxySHAAnnotation = sha256Hex`。

### 2.2 幂等对账方法 `ReconcileProxyJarWithSpec`
在 `JavaProxyManager` 上提供 `ReconcileProxyJarWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string, clusterID uint, epoch string) (updated bool, err error)`：
1. 校验 `spec` 与 `p.jarLoader`，加载 `epoch` 对应的 `jarBytes`（检查 `0 < len <= 900*1024`），计算 `sha256Hex`。
2. 读取目标命名空间中 `ConfigMap/stx-java-proxy-jar-<clusterCode>` 和 `Deployment/<deploymentName>`：
   - 若两者均存在，且 `cm.Annotations[proxySHAAnnotation] == sha256Hex`、`len(cm.BinaryData[proxyJarFileKey]) == len(jarBytes)` 且 `dep.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation] == sha256Hex`，直接返回 `(false, nil)`（幂等零写请求）。
3. 若 `dep` 已存在且 `dep.Spec.Replicas != nil && *dep.Spec.Replicas == 0`：
   - 调用 `ensureJarConfigMap` 更新 ConfigMap 二进制内容与 `jar-sha256` 注解；
   - 更新 `Deployment.Spec.Template`（含 `jar-sha256` 注解并保留原有非托管注解），但**保持 `Spec.Replicas = 0`**，不重新拉起 Pod，返回 `(true, nil)`。
4. 其余情况（`Deployment` 运行中或缺失）：
   - 调用 `EnsureProxyWithSpec`（`Replicas = 1`）更新或重建，依靠 `Deployment` 默认 `RollingUpdate` 和 `ReadinessProbe`（`GET /healthz`）完成新 Pod 就绪后再替换旧 Pod 的零中断滚动，返回 `(true, nil)`。

---

## 3. 跨集群对账、启动挂接与 `rollout-agents` 兜底

### 3.1 `cluster.Service.ReconcileManagedK8sJavaProxies`（`internal/apps/cluster/k8s_proxy_reconcile.go`）
- 签名：`func (s *Service) ReconcileManagedK8sJavaProxies(ctx context.Context) (updated int, skipped int, failed int, err error)`。
- 过滤范围：
  1. 查询集群列表并严格过滤 `AutoRegistered == false`（排除 `kubernetes_application_instance` 临时实例）；
  2. 只处理 `infra.IsK8sSession(c.InfraType)` 和 `c.IsK8sAppTemplate()`；
  3. 取 `c.K8sCompanionProxyConfig()`，仅当 `spec != nil` 且 `spec.JavaProxy.Mode == "" || spec.JavaProxy.Mode == k8s.JavaProxyModeManaged` 时进入对账，其余（`disabled`、`external`、`reuse_cluster`）计入 `skipped`。
- 对账执行：
  - 复制 `spec.Clone()` 并调用 `s.enrichStandaloneProxyPullSecrets(ctx, deploySpec)`；
  - 使用 `seatunnel.ProxyEpochForVersion(c.Version)` 解析 `v2`/`v3`；
  - 调用 `proxyMgr.ReconcileProxyJarWithSpec(ctx, deploySpec, c.EffectiveClusterCode(), c.ID, epoch)`；
  - 返回 `updated == true` 计入 `updated`，`updated == false && err == nil` 计入 `skipped`；单集群出错只记录结构化 `WarnF` 日志并累加 `failed`，不中止其余集群，最终仅当整体列表查询失败时返回非 nil `err`。

### 3.2 启动异步对账与 `rollout-agents` 挂载（`internal/router/router.go`、`internal/apps/selfupgrade/agent_rollout.go`）
- **`internal/router/router.go`**：
  - 在 `clusterService.SetK8sDependencies(...)` 注入完成后，基于服务生命周期 `ctx` 启动后台 goroutine：等待 `2s` 避开启动瞬峰并衍生 `3 * time.Minute` 超时上下文，调用 `clusterService.ReconcileManagedK8sJavaProxies`，输出包含 `updated`/`skipped`/`failed` 的结构化日志。
  - 构造 `selfUpgradeService` 时注入 K8s Proxy 对账回调 `selfUpgradeService.SetK8sProxyReconciler(clusterService.ReconcileManagedK8sJavaProxies)`。
- **`internal/apps/selfupgrade/agent_rollout.go`**：
  - `Service` 增加 `k8sProxyReconciler func(ctx context.Context) (updated, skipped, failed int, err error)` 字段和 `SetK8sProxyReconciler` 注入方法。
  - `rolloutProxyJars` 在执行完 VM `AgentFleet` 的 proxy jar 推送后，若 `s.k8sProxyReconciler != nil` 则调用一次，把 `k8s companion proxies: X updated, Y skipped, Z failed` 拼入 `StepProxy` 步骤摘要；若 `failed > 0` 或调用出错则将 `proxyPartial` 置为 `true`。当 `s.k8sProxyReconciler == nil` 时保持原有返回和行为完全不变。

---

## 4. 双端 Proxy CI 补齐（`scripts/ci-helm-kind-smoke.sh`）

### 4.1 宿主机外部 VM Proxy 预置与断言（Leg A.3 → A.5）
- **预置**：在启动 `$agent_dir/bin/stx-agent` 前，从 `FROM_BACKEND_IMAGE` 或注入差异化旧字节在 `$agent_dir/lib/` 放置 `stx-java-proxy-v2.jar` 和 `stx-java-proxy-v3.jar`，并以 `(cd "$agent_dir" && ...)` 工作目录启动 `stx-agent`（确保 `agent/cmd/self_update_commands.go` 的 `resolveProxyJarDir()` 通过相对路径 `lib` 命中 `$agent_dir/lib`）。记录 `PRE_VM_PROXY_V2_SHA` 和 `PRE_VM_PROXY_V3_SHA`。
- **防 `undo()` 误回滚设计**：对照 `agent/internal/installer/proxy_restart.go` 和 `stx_java_proxy_service.go` 判定条件：若拉起测试用受管 VM proxy 进程（或配置 `STX_JAVA_PROXY_HOME="$agent_dir"`），必须保证该进程的命令行携带 `stx-java-proxy` 和目标 jar 路径、监听端口写入 `$agent_dir/logs/stx-java-proxy/service.{pid,port}` 且在被 `launchProxy` 以原 `argv/env/cwd` 重启后 `/healthz` 返回 200，避免 `proxyRestartFn` 健康检查失败触发 `undo()` 回滚已替换的 jar。
- **断言**：`stx self-upgrade rollout-agents --confirm --wait` 成功后，断言 `rollout_out` 中 `proxy` 步骤和对应节点 `proxy_status == "updated"`（运行中进程同时断言 `proxy_restart == "restarted"`、PID 变更且 `/healthz` 为 200）、`$agent_dir/lib/stx-java-proxy-v{2,3}.jar` SHA256 严格等于 `EXPECTED_PROXY_V{2,3}_SHA`，且 `.bak` 备份保留并与 `PRE_VM_PROXY_V{2,3}_SHA` 一致。

### 4.2 K8s 伴生 Proxy 跨 `helm upgrade` 自动换新断言（Leg A.2 → A.4）
- **零外网轻量桩镜像**：在脚本内用本机 Go 标准库编译一个约 2MB 的静态 HTTP `/healthz` 服务作为 `/usr/local/bin/java` 打包在 `FROM ${TARGET_IMAGE_REGISTRY}/stx-backend:${TARGET_IMAGE_TAG}` 之上的 `local.stx.ci/stx/fake-seatunnel-proxy:ci`（解析 `-Dstx.java.proxy.port=<port>` 并对 `GET /healthz` 返回 200 OK），经 `kind_load_images` 导入 `kind`。
- **RBAC 跨升级保留**：Leg A 创建命名空间 `stx-proxy-smoke` 和引擎 `ServiceAccount/seatunnel-application`；`helm install` 传入 `--set "rbac.targetNamespaces={${LEG_A_NS},stx-proxy-smoke}"`，`helm upgrade --reset-then-reuse-values` 同步确保 `rbac.targetNamespaces` 不丢失，使升级后的 `stx-backend` 仍具备更新 `stx-proxy-smoke` 内 ConfigMap/Deployment 的权限。
- **升级前预置**：在 `FROM` 版本运行期间，通过 `POST /api/v1/clusters/kubernetes/application-templates` 在 `LOCAL_HOST_ID` 上创建 `version: "3.1.0"`、`namespace: "stx-proxy-smoke"`、`image: "local.stx.ci/stx/fake-seatunnel-proxy:ci"`、`java_proxy_mode: "managed"` 的 App 模板；等待 `Deployment/stx-java-proxy-<code>` 就绪，记录 `PRE_K8S_PROXY_POD_UID` 和升级前 ConfigMap SHA256。
- **升级后无干预自动断言**：`helm upgrade` 后不调用任何手动重启或 `rollout-agents` 接口，直接轮询（上限 90s）断言：
  1. `ConfigMap/stx-java-proxy-jar-<code>` 的 `stx.seatunnel.apache.org/jar-sha256` 等于 `EXPECTED_PROXY_V3_SHA`；
  2. `Deployment/stx-java-proxy-<code>` 的 `.spec.template.metadata.annotations["stx.seatunnel.apache.org/jar-sha256"]` 等于 `EXPECTED_PROXY_V3_SHA`，且 `rollout status` 就绪；
  3. 升级前后 jar 不同时（`local-base` 必不同），运行中 Pod UID `!= PRE_K8S_PROXY_POD_UID`；
  4. `kubectl exec` 进入新伴生 Proxy Pod 执行 `sha256sum /opt/stx-proxy/stx-java-proxy.jar` 严格等于 `EXPECTED_PROXY_V3_SHA`。

---

## 5. 兼容与回滚

- **向后兼容**：从无 `jar-sha256` Pod 模板注解的历史版本升级到新版时，旧注解为空字符串，必然触发一次且仅一次对账更新和滚动重建；后续重复启动哈希一致，零重启。
- **安全边界**：`auto_registered=true` 临时实例、`disabled`/`external`/`reuse_cluster` 模式以及 `replicas=0` 停用实例均不会被意外新建或拉起。
- **回滚方式**：回退控制面镜像版本后，下一次启动对账会把伴生 Proxy 的 ConfigMap 和 Pod 模板回齐至回退镜像内置 jar 的 SHA256；VM 节点保留 `.bak` 支持随控制面回滚恢复。
