# STX 升级时 K8s 伴生 Proxy 自动跟升与双端 Proxy CI 补齐

## Goal

补齐 STX 控制面升级后两类受管 `stx-java-proxy` 的跟升链路和真机 CI 断言：一方面修复 K8s 伴生 `stx-java-proxy` 因 `SubPath` 挂载缺少 Pod 模板哈希注解以及缺少控制面自动对账而停留在旧 jar 的问题；另一方面在 `scripts/ci-helm-kind-smoke.sh` 中补齐宿主机外部 VM Proxy jar 更新和重启断言，以及 K8s 伴生 Proxy 跨 `helm upgrade` 自动滚动换新 jar 断言。

## Confirmed Facts

- `internal/pkg/k8s/java_proxy.go` 中 `ensureJarConfigMap` 已向 `ConfigMap/stx-java-proxy-jar-<clusterCode>` 写入 `stx.seatunnel.apache.org/jar-sha256` 注解，但 `ensureProxyDeploymentForSpec` 构建 `Deployment.Spec.Template.ObjectMeta` 时只带 `Labels`、未写入 `stx.seatunnel.apache.org/jar-sha256` 注解；同时 `Deployment` 通过 `SubPath: stx-java-proxy.jar` 挂载该 ConfigMap。在 Kubernetes 中，kubelet 不会向 `SubPath` 挂载同步 ConfigMap 变更，且 Pod 模板未变化时不会触发重建。
- `ensureProxyDeploymentForSpec` 更新已有 `Deployment` 时固定写回 `replicas=1`，若在自动对账中直接复用，会把用户经 `StopProxyWithSpec` 显式停用的伴生 Proxy（`replicas=0`）重新拉起。
- `internal/router/router.go` 启动阶段已挂载 `EnsureLocalCluster` 异步登记，但尚未挂载任何扫描并更新存量 K8s 伴生 `stx-java-proxy` 的启动对账逻辑；`internal/apps/selfupgrade/agent_rollout.go` 的 `RolloutOutdatedAgents` 当前只通过 `AgentFleet` 向物理机/VM 节点下发 Agent 和 `stx-java-proxy-*.jar`，未顺带对账 K8s 伴生 Proxy。
- `agent/cmd/self_update_commands.go` 的 `handleAgentUpdateProxyJars` 通过 `resolveProxyJarDir()` 查找 `proxyLibDirs()` 中已包含 `stx-java-proxy-*.jar` 的目录，并经 `proxyRunningJarsFn` 检测运行中的受管 proxy，替换同名 jar（保留 `.bak`）后在 `restart_running=true` 时调用 `proxyRestartFn` 按原 `argv`/`env`/`cwd` 重启，健康检查失败时会调用 `undo()` 恢复 `.bak`。
- `scripts/ci-helm-kind-smoke.sh` 的 Leg A 目前只验证了控制面容器 `/opt/stx/lib/stx-java-proxy-v{2,3}.jar` 和外部 VM `stx-agent` 二进制 SHA256，但未在 `$agent_dir` 预置旧 VM proxy jar 或运行态进程（导致 `StepProxy` 被跳过），也未在 `helm upgrade` 前部署任何 K8s 伴生 Proxy 并验证跨升级自动换新。

## Decisions

1. `Deployment.Spec.Template.ObjectMeta.Annotations` 统一携带 `stx.seatunnel.apache.org/jar-sha256`（键名复用 `proxySHAAnnotation`），更新时保留模板上原有的非托管注解（例如 `kubectl.kubernetes.io/restartedAt`）。
2. 控制面启动时在后台异步幂等对账所有非临时（`auto_registered=false`）且 `java_proxy.mode=managed`（含空值默认）的 K8s Session 集群和 Application 模板；跳过 `auto_registered=true` 临时实例和 `disabled`/`external`/`reuse_cluster` 模式；单集群失败只记录告警日志，不中断其余集群。
3. 若用户已显式停止伴生 Proxy（`Deployment.Spec.Replicas == 0`），自动对账只更新 `ConfigMap` 二进制内容和 `Deployment.Spec.Template`（含新 `jar-sha256` 注解），保持 `replicas=0` 不意外拉起；其余情况触发零中断 `RollingUpdate`。
4. `self-upgrade rollout-agents` 同步挂载该 K8s 伴生 Proxy 对账作为手动兜底入口，保持无 K8s 依赖注入时原有 `selfupgrade` 单测行为不变。
5. `scripts/ci-helm-kind-smoke.sh` 保持在无外网环境下稳定运行：K8s 伴生 Proxy 采用基于本机 `stx-backend` 镜像和轻量静态 Go `/usr/local/bin/java` 桩构建的 `local.stx.ci/stx/fake-seatunnel-proxy:ci`（无需拉取完整 SeaTunnel 镜像）；VM 侧按 `agent` 真实查找目录和 `undo()` 边界预置旧 jar（及合规可重启进程或安全跳过状态），兼顾 `remote-oci` 和 `local-base` 两种基线模式。

## Requirements

### R1 K8s 伴生 Proxy 模板哈希与停用保护
- `ensureProxyDeploymentForSpec` 在 Pod 模板注解写入 `stx.seatunnel.apache.org/jar-sha256`，更新时保留既有非托管注解。
- 提供幂等对账方法（如 `ReconcileProxyJarWithSpec`）：`ConfigMap` 和 `Deployment` 均存在且注解哈希均已一致时直接跳过、零写请求；若已有 `Deployment` 且 `replicas=0`，仅更新 `ConfigMap` 和 Pod 模板注解并保持 `replicas=0`；其余情况更新配置并触发 `RollingUpdate`。
- `internal/pkg/k8s/java_proxy_test.go` 覆盖：首次创建带注解、同 jar 幂等跳过、换新 jar 触发滚动更新、`replicas=0` 保持停用。

### R2 控制面启动异步对账与 `rollout-agents` 兜底
- 在 `internal/apps/cluster/k8s_proxy_reconcile.go` 为 `cluster.Service` 实现 `ReconcileManagedK8sJavaProxies(ctx)`，按 `auto_registered=false` 和 `managed` 模式过滤集群，按 `seatunnel.ProxyEpochForVersion(c.Version)` 选择 `v2`/`v3` jar 并补齐 `enrichStandaloneProxyPullSecrets`，单集群出错不阻塞其他集群。
- `internal/router/router.go` 在 DB 初始化和 `clusterService` 依赖注入完成后，启动带超时和短暂启动避让的后台 goroutine 执行一次全量对账，同时向 `selfUpgradeService` 注入 K8s Proxy 对账回调。
- `internal/apps/selfupgrade/agent_rollout.go` 在 `rolloutProxyJars` 中顺带触发注入的 K8s 伴生 Proxy 对账并汇总结果进 `StepProxy` 消息。
- `k8s_proxy_reconcile_test.go` 和 `agent_rollout_test.go` 覆盖上述路径并保持存量单测全部通过。

### R3 CI 补齐 VM Proxy 更新和重启断言
- `scripts/ci-helm-kind-smoke.sh` 在 Leg A 启动外部 `stx-agent` 前，在 `resolveProxyJarDir()` 命中的目录下预置与目标版不同的旧 `stx-java-proxy-v2.jar` 和 `stx-java-proxy-v3.jar`（以及合规运行态进程或受控可重启状态，确保不因缺少完整 SeaTunnel starter 误触发 `undo()` 回滚）。
- 执行 `stx self-upgrade rollout-agents --confirm --wait` 后断言：`StepProxy` 状态为 `succeeded`，`agent_nodes` 对应节点 `proxy_status == "updated"`（有运行进程时同时断言 `proxy_restart == "restarted"` 和进程切换后 `/healthz` 返回 200），`.bak` 备份保留且新 jar SHA256 与 `dist/releases/` 一致。

### R4 CI 补齐 K8s 伴生 Proxy 跨 `helm upgrade` 自动换新断言
- `scripts/ci-helm-kind-smoke.sh` 在 Leg A 预置独立命名空间 `stx-proxy-smoke`（随 `rbac.targetNamespaces` 一起授权并在跨升级时保留），在 `FROM` 版本期间基于轻量本地桩镜像 `local.stx.ci/stx/fake-seatunnel-proxy:ci` 注册 `version: "3.1.0"`、`java_proxy.mode: "managed"` 的 K8s Application 模板并等待伴生 Proxy `Deployment` 就绪。
- 执行 `helm upgrade` 后不做任何手动 Proxy 重启操作，轮询断言：
  - `ConfigMap/stx-java-proxy-jar-<code>` 的 `stx.seatunnel.apache.org/jar-sha256` 更新为 `EXPECTED_PROXY_V3_SHA`；
  - `Deployment/stx-java-proxy-<code>` 的 `.spec.template.metadata.annotations["stx.seatunnel.apache.org/jar-sha256"]` 等于 `EXPECTED_PROXY_V3_SHA` 且 `rollout status` 就绪；
  - 升级前后 jar SHA 不同时，运行中的 Pod UID 发生变化；
  - 新 Pod 容器内 `/opt/stx-proxy/stx-java-proxy.jar` 文件的 `sha256sum` 严格等于 `EXPECTED_PROXY_V3_SHA`。

## Acceptance Criteria

- [ ] `.trellis/spec/guides/deployment-mode-model.md` 已补充第 5 节「STX 升级与双端 stx-java-proxy 跟升契约」，清晰覆盖 VM 节点和 K8s `managed` 伴生 Proxy 两端约定。
- [ ] `python3 ./.trellis/scripts/task.py validate 12-02-k8s-proxy-selfupgrade` 校验通过。
- [ ] `go test ./internal/pkg/k8s/... ./internal/apps/cluster/... ./internal/apps/selfupgrade/... -count=1` 与 `go vet ./internal/router/...` 全部通过，且新增和修改文件符合仓库零普通代码注释规范。
- [ ] `scripts/ci-helm-kind-smoke.sh` 通过 `bash -n`、`shellcheck -x -S error`、`--dry-run` 以及仓库合规检查（`check_license.py`、`check_brand_name.py`、`check_copy_conventions.py`），并在远端 `helm-kind-smoke` 实机跑通 VM Proxy 更新和 K8s 伴生 Proxy 跨 `helm upgrade` 自动换新双重断言。

## Out of Scope

- 修改 `stx-java-proxy` Java 源码、HTTP 接口协议或 `v2`/`v3` 打包规则。
- 自动拉起或升级已处于 `disabled`、`external`、`reuse_cluster` 模式或用户显式停止（`replicas=0`）的 K8s 伴生 Proxy。
- 在 `ci-helm-kind-smoke.sh` 中拉取完整 `apache/seatunnel` 官方引擎镜像（由 `e2e.yml` 的 `k8s-engine-real` 负责）。

## Open Questions

- 无阻塞问题；需注意 `ci-helm-kind-smoke.sh` 在 `helm upgrade --reset-then-reuse-values` 时必须确认 `rbac.targetNamespaces` 列表保留 `stx-proxy-smoke`，避免升级后 `stx-backend` 操作伴生 Proxy 时遇到 403。
