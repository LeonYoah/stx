# Implement: K8s 与主机双形态分层 CI 体系建设

> 状态：Planning Ready（评审确认后按子任务逐个执行 `python3 ./.trellis/scripts/task.py start <child-dir>`）
> 关联设计：[design.md](./design.md)

---

## 1. 子任务推进顺序与交付门禁

本父任务不直接承载代码改动，全部实施拆分为以下 3 个可独立提 PR、独立验证的子任务按序或并行推进：

### 阶段 1：`12-01-ci-k8s-p1-static-contract`（静态门禁修补 + Schema 校验 + Go 双底座/真 RBAC 契约）
- **前置依赖**：无（推荐最先落地，改动小、见效快）。
- **核心动作**：
  1. 修复 `frontend/scripts/e2e/select-e2e-specs.mjs` 漏收 `k8s-host-onboarding-template.spec.ts`（及现有模板 spec），新增 `k8s` 匹配组并补充集群/App 隔离边界前端模板 E2E；
  2. 修复 `.github/workflows/ci-main.yml` 中 `helm` 过滤器漏绑 `internal/pkg/k8s/rbac_templates*.go` 及 `actionlint` 漏检工作流；
  3. 在 `helm-chart-test` 集成 `kubeconform`（K8s `1.22.0` + `1.32.0` `-strict`）校验 Helm 全组合与 Go 渲染清单；
  4. 建立 Go 共享模块双底座 `Subtest Harness` 与基于 `envtest` 的最小 RBAC 真鉴权契约测试。
- **阶段门禁**：`ci-main.yml` 与 `e2e.yml (smoke)` 全绿，单测覆盖三底座分支且 `envtest` 双向断言通过。

### 阶段 2：`12-01-ci-k8s-p2-helm-smoke`（Helm 控制面生命周期 + 本集群接入 + 外部 Agent 升级门禁）
- **前置依赖**：无硬代码前置（建议在阶段 1 的 `actionlint` 与 Chart Schema 门禁就位后合入）。
- **核心动作**：
  1. 从 `scripts/ci-upgrade-from-latest.sh` 抽离部署无关的 `scripts/lib/upgrade-verify-common.sh`，保持原主机二进制升级脚本零行为退化；
  2. 编写 `scripts/ci-helm-kind-smoke.sh`，在 `kind` 上串起 Leg A（`split + sqlite + grpc NodePort`：首次安装 → `local` 自动接入与 `dismissed` 防重建 → 宿主机外部 VM Agent 接入 → `helm upgrade` 校验 `lookup` 保密文、单 PVC `subPath` 不遮蔽新 jar/agent、外部 Agent 滚动升级）与 Leg B（`allInOne + builtin-postgresql` + SIGTERM 优雅退出）；
  3. 接入 `.github/workflows/docker-build-check.yml`（或独立 `helm-smoke.yml`）消费当次构建镜像，并挂入 `.github/workflows/release-on-tag.yml` 作为 `publish-helm-chart` 前置门禁。
- **阶段门禁**：Shellcheck + Actionlint 通过；本地/CI `kind` 实跑 Leg A + Leg B 全绿，模拟失败时收集目录完整产出 `kind` 日志快照。

### 阶段 3：`12-01-ci-k8s-p3-engine-e2e`（SeaTunnel 引擎跨形态契约与 `k8s-engine-real` 并行陪跑）
- **前置依赖**：阶段 1 完成（复用阶段 1 的选择器与静态门禁规范）。
- **核心动作**：
  1. 在 `frontend/e2e/helpers/` 抽象 `ClusterFixtureProvider`，提炼覆盖 5 大异构适配切面的跨形态契约断言；
  2. 编写 `scripts/e2e/run-real-k8s-engine.sh` 与 `frontend/e2e/k8s-engine-real.spec.ts`，在单 `kind` 集群串行跑通 `st-deployed`（Session 部署 + 伴生 Proxy + 作业/日志/ConfigMap/镜像滚动升级/卸载）、`st-adopted`（发现纳管 + 错误采集 + `pods/exec` Thread Dump + 解绑不删原 STS）、`st-apps`（STIP-41 模板 + 批流作业 + 临时集群隔离 + Savepoint/`restore-job-id` 恢复 + GC）；
  3. 在 `.github/workflows/e2e.yml` 配置 `apache/seatunnel:3.1.0` 镜像归档缓存、更新 `Detect E2E Scope` 实现「纯主机 / 纯 K8s / 共享模块并行双跑」路由，并接入 `E2E Gate`。
- **阶段门禁**：验证 3 类 diff 输入下 `Detect E2E Scope` 输出符合路由表；`k8s-engine-real` 在 GitHub Runner 内存预算内稳定跑通且热缓存耗时 ≤ 18 分钟。

---

## 2. 统一本地验证命令

```bash
# 工作流语法与 Shell 脚本静态检查
actionlint .github/workflows/*.yml
shellcheck -x -S error scripts/*.sh scripts/lib/*.sh scripts/e2e/*.sh frontend/scripts/e2e/*.sh

# Go 全量单测、竞态检查与 Helm 模板单测
go test ./... -count=1
go test -race ./internal/pkg/k8s/... ./internal/apps/sync/... ./internal/apps/cluster/... ./internal/apps/host/... ./internal/apps/selfupgrade/...
(cd agent && go test ./... -count=1)
helm lint deploy/helm/stx && go test ./deploy/helm/... -count=1 -v

# 前端门禁与 E2E 选择器自检
(cd frontend && pnpm lint && pnpm exec tsc --noEmit && pnpm test)
node frontend/scripts/e2e/select-e2e-specs.mjs --changed-file frontend/components/common/k8s/K8sImagePicker.tsx
```

---

## 3. 风险点与回滚预案

| 风险位置 | 潜在风险 | 防护措施与回滚点 |
| --- | --- | --- |
| `scripts/ci-upgrade-from-latest.sh` 抽公共库 | 抽离函数时影响存量二进制升级门禁（`release-on-tag` 硬依赖） | 保持原脚本全部环境变量与退出码契约不变，在 PR 中显式触发一次 `upgrade-from-latest.yml` 实测通过后再合入 |
| `e2e.yml` `Detect E2E Scope` 路由规则 | `paths-filter` 范围过宽导致纯样式改动误跑重套件，或漏配 `E2E Gate` 导致失败被吞 | 为路由脚本或表达式编写覆盖「纯主机 / 纯 K8s / 共享模块 / 纯文档」4 类输入的自检；`gate` Job 严格检查 `!= 'success'` |
| GitHub Runner 内存与镜像拉取抖动 | 多 SeaTunnel JVM Pod 并发触发 OOMKilled，或 Docker Hub 429 导致拉取失败 | 强制注入 `-Xms256m -Xmx512m`、串行回收各阶段 Namespace Workload、全部外部镜像走 `actions/cache` Tarball 缓存 + 3 次指数退避拉取 |
