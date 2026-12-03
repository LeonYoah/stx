# Implement: STX 升级时 K8s 伴生 Proxy 自动跟升与双端 Proxy CI 补齐

各阶段按任务包拆分并行或顺序执行，设计细则以 `design.md` 和 `.trellis/spec/guides/deployment-mode-model.md` 为准。

## 阶段 1：规范与任务建档（`spec-task`）
- [x] 在 `.trellis/spec/guides/deployment-mode-model.md` 末尾补充第 5 节「STX 升级与双端 stx-java-proxy 跟升契约」。
- [x] 新建 `.trellis/tasks/12-02-k8s-proxy-selfupgrade/` 下 `task.json`、`prd.md`、`design.md`、`implement.md`、`implement.jsonl`、`check.jsonl`。
- 验证：`python3 ./.trellis/scripts/task.py validate 12-02-k8s-proxy-selfupgrade`

## 阶段 2：K8s 伴生 Proxy 自动跟升与 `rollout-agents` 兜底（`proxy-reconcile`）
- [ ] `internal/pkg/k8s/java_proxy.go`：`ensureProxyDeploymentForSpec` 写入 `stx.seatunnel.apache.org/jar-sha256` Pod 模板注解并保留非托管注解；新增 `ReconcileProxyJarWithSpec` 实现幂等跳过和 `replicas=0` 停用态保护。
- [ ] `internal/pkg/k8s/java_proxy_test.go`：补充注解写入、同哈希幂等跳过、新 jar 触发更新、`replicas=0` 不误拉起测试。
- [ ] 新建 `internal/apps/cluster/k8s_proxy_reconcile.go` 与 `k8s_proxy_reconcile_test.go`：实现 `ReconcileManagedK8sJavaProxies` 过滤非临时且 `managed` 模式的 K8s Session 集群和 App 模板，单集群错误不中断其余集群。
- [ ] `internal/apps/selfupgrade/agent_rollout.go` 与 `agent_rollout_test.go`：注入 `SetK8sProxyReconciler` 并在 `rolloutProxyJars` 汇总结果；保持无注入时存量单测不变。
- [ ] `internal/router/router.go`：在 `clusterService` 就绪后启动带 2s 避让和 3 分钟超时的后台对账 goroutine，并向 `selfUpgradeService` 注入对账回调。
- 约束：遵守 `AGENTS.md` 零普通代码注释要求（修改已有 `.go` 文件时顺手清理旧普通注释，仅保留 License 头和工具/Swagger 指令）；不修改 `go.mod`/`go.sum`。
- 验证：`go test ./internal/pkg/k8s/... ./internal/apps/cluster/... ./internal/apps/selfupgrade/... -count=1` 与 `go vet ./internal/router/...`

## 阶段 3：双端 Proxy CI 断言补齐（`helm-proxy-ci`）
- [ ] `scripts/ci-helm-kind-smoke.sh`：
  - Leg A.3 预置外部 VM `$agent_dir/lib/stx-java-proxy-v{2,3}.jar` 及运行态受管 proxy（或防 `undo()` 回滚的合规状态），在 Leg A.5 断言 `rollout-agents` 更新 jar、保留 `.bak` 并热重启运行中 VM proxy。
  - Leg A 构建 `local.stx.ci/stx/fake-seatunnel-proxy:ci` 轻量静态 Go `/healthz` 桩镜像，新增 `stx-proxy-smoke` 命名空间并随 `rbac.targetNamespaces` 跨升级保留；升级前创建 `version: "3.1.0"`、`java_proxy_mode: "managed"` 的 K8s App 模板，在 `helm upgrade` 后无手工干预断言 ConfigMap 注解、Deployment PodTemplate 注解、Pod UID 变更及 Pod 内 `/opt/stx-proxy/stx-java-proxy.jar` SHA256 一致。
  - 若扩展 `dry-run` 渲染，同步校验 `stx-proxy-smoke` 多命名空间 RBAC 渲染。
- 约束：严禁在本机启动 `kind` 或 Docker；遵守零普通代码注释要求（保留 License 头与 `# shellcheck` 指令）。
- 验证：`bash -n scripts/ci-helm-kind-smoke.sh`、`shellcheck -x -S error scripts/ci-helm-kind-smoke.sh`、`bash scripts/ci-helm-kind-smoke.sh --dry-run`

## 阶段 4：跨分支合规与质量审查（`qa-reviewer`）
- [ ] 核查 3 条分支共同基点为 `db6f16e3f`，文件范围互不重叠，主工作区未受影响。
- [ ] 核查所有修改和新建文件零普通代码注释，且 `jar-sha256` 注解键名、请求 JSON 字段、Helm `--reset-then-reuse-values` 下 `rbac.targetNamespaces` 跨分支契约完全对齐。
- [ ] 执行合规与单测检查：`python3 scripts/check_license.py`、`python3 scripts/check_brand_name.py`、`python3 scripts/check_copy_conventions.py`、`python3 ./.trellis/scripts/task.py validate 12-02-k8s-proxy-selfupgrade`。
