# Research: 现有 CI 覆盖审计与主机/K8s 双形态代码分叉矩阵

> 调研日期：2026-12-01
> 关联父任务：[../prd.md](../prd.md)

---

## 1. 仓库现有 CI 现状与 3 处漏检事实

### 1.1 已有防线
- **`.github/workflows/ci-main.yml`**：
  - `backend-core-test` 在 SQLite + PostgreSQL 18 + MySQL 8.0 三套真库上执行 `go test ./... -count=1`，包含 `internal/pkg/k8s`（`fake.Clientset` 单元测试、`rbac_templates_parity_test.go` 守护 Go↔TS RBAC 模板逐字对齐、STIP-41 清单渲染黄金测试）。
  - `helm-chart-test` 安装 Helm `v3.17.3`，执行 `helm lint deploy/helm/stx` 与 `go test ./deploy/helm/...`（`chart_test.go` 校验 RBAC 对齐、单 PVC `subPath` 挂载、Selector 不可变性、内置 MySQL/PG、gRPC NodePort/LoadBalancer、Ingress）。
  - `frontend-lint` 执行 ESLint 门禁，禁止业务代码绕过 `frontend/lib/infra.ts` 直接硬判 `infra_type === 'bare_metal'` 或 `'kubernetes'`。
- **`.github/workflows/docker-build-check.yml`**：
  - 消费 `install/package-release.sh` 分体产物构建 `stx-backend`、`stx-frontend`、`stx-all-in-one`（amd64 + arm64 原生 Runner），并对 `all-in-one` 执行 `scripts/docker-smoke-all-in-one.sh`。
- **`.github/workflows/release-on-tag.yml` & `upgrade-from-latest.yml`**：
  - `upgrade-from-latest.yml` 通过 `scripts/ci-upgrade-from-latest.sh` 守护二进制 `systemd` 形态下 `latest -> current` 应用内自升级（全程 CLI 优先，验证 Token 免重登有效、通知渠道与工作台目录保留、前端文件替换、无 panic）。
  - `publish-helm-chart` 打包 Chart 推送 GHCR OCI 并上传 Release `.tgz`，但仅做了 `helm lint`，无真集群升级门禁。

### 1.2 审计发现的 3 个立即可修漏洞
1. **`frontend/scripts/e2e/select-e2e-specs.mjs` 遗漏 K8s 前端模板 E2E**：
   - `frontend/e2e/k8s-host-onboarding-template.spec.ts` 已存在，但既未列入 `allSpecs`（第 27–36 行），也未在 `groups`（第 66–134 行）配置 `k8s`/`host` 路径匹配（同样遗漏的还有 `diagnostics-*-template.spec.ts`）。
   - 结果：修改 `frontend/components/common/{host,k8s}/**`、`frontend/components/common/cluster/K8s*`、`frontend/lib/k8s-*.ts` 或手动全量跑 `--all` 时，`E2E Smoke` 均不会执行该用例。
2. **`ci-main.yml` 的 `helm` 路径过滤器漏绑后端 RBAC 模板真源**：
   - `changes` Job 的 `helm` 过滤器（第 206–208 行）仅包含 `deploy/helm/**` 和 `.github/workflows/ci-main.yml`。
   - 但 `deploy/helm/stx/chart_test.go` 直接 import `internal/pkg/k8s` 调用 `RenderMinimalRBACYAMLWithOptions` 断言规则一致；而 `backend-core-test` 未固定安装 `helm` 二进制（缺失时 `chart_test.go` 会 `t.Skip("helm binary not available")`）。单改 `internal/pkg/k8s/rbac_templates.go` 可能不触发 `helm-chart-test`。
3. **`ci-main.yml` 的 `actionlint` 列表不完整**：
   - `install-scripts-test`（第 120–121 行）只检查了 `release-deps.yml`、`release-on-tag.yml`、`ci-main.yml`、`docker-build-check.yml`，漏掉了高频改动的 `e2e.yml`、`upgrade-from-latest.yml`、`seatunnel-package-cache.yml`、`bench-weekly.yml`。

### 1.3 结构性盲区（全静态渲染 + `fake.Clientset`）
- **`fake.Clientset` 不执行真实 RBAC 鉴权与 API Schema/CEL 校验**：业务侧新增 API 调用但 `rbac_templates.go` 漏加 verb/resource 时，`fake.Clientset` 100% 放行，真实集群 `stx-manager` SA 返回 `403 Forbidden`。
- **`helm template` 中 `lookup` 永远返回空对象 `{}`**：无法验证 `helm upgrade` 跨版本保留 `stx-auth` Secret（`session-secret` 变化会导致已落库的 AES-GCM K8s 凭据无法解密、存量登录态失效）。
- **单 PVC `subPath` 与 `backend-entrypoint.sh` `cp -rn /opt/stx/default-lib/*` 交互未经真升级检验**：需在真实容器升级中验证 `/opt/stx/data` 保留的同时，`/opt/stx/lib/stx-java-proxy-v{2,3}.jar` 与 `/opt/stx/lib/agent/*` 未被持久化卷遮蔽而成功更新。
- **混合管控链路无自动化回归**：K8s Pod 内 STX 通过 gRPC `NodePort` 接入集群外 VM Agent（`internal/apps/host/agent_endpoint.go`）及 `helm upgrade` 后触发 `agent_rollout` 升级外部 Agent 尚无 CI 守护。

---

## 2. 主机形态 vs K8s 形态代码分叉全景与扩展性约束

### 2.1 多底座扩展前提
- `internal/pkg/infra/capabilities.go` 已定义 `TypeBareMetal`、`TypeK8sSession`、`TypeK8sAppTemplate`、`TypeK8sAppInstance` 以及预留的 `TypeYarnSession`、`TypeYarnAppTemplate`、`TypeYarnAppInstance`。
- 现有 `e2e.yml` 包含 7 个重型主机实机套件（`installer-real` 60m、`workbench-real` 90m、`config-real` 75m、`upgrade-real` ×2 各 90m、`plugin-real` 75m、`scheduler-real` 20m、`runtime-storage-real` 45m）。若将每个重套件简单乘以底座数（`×2` 乃至引入 YARN 后 `×4`），Runner 时长与失败率将不可接受。
- 参考仓库成熟先例（多数据库 CI）：`ci-main.yml` 在 Go 测试层一次跑齐 SQLite + MySQL + PostgreSQL，而 `e2e.yml` 默认单跑 SQLite，避免 UI 重套件 `×3` 膨胀。

### 2.2 三层代码归类与测试策略映射

| 代码分层 | 涉及模块 | 主机 vs K8s 差异事实 | 对应 CI 策略 |
| --- | --- | --- | --- |
| **A. 纯上层业务层（~80%）** | 工作台任务树、草稿防丢、HOCON 解析、100 表 MySQL DAG、多 Source/Transform、Cron/DolphinScheduler 调度、告警评估与通知路由、`stx-java-proxy` Jar 内部 OptionRule/Catalog/校验/Smart Repair 算法 | 零差异（HTTP 到达 `:8080` 与 `:18080` 后执行完全相同的 Go/Java 代码与引擎 REST API） | **重套件单跑**：保留在启动最快、无容器开销的主机形态执行，不在 K8s 重复跑 100 表或 HDFS HA 切主 |
| **B. 异构底座适配层（~15%）** | ① **通信**：直连主机 IP vs `K8sTransport` + 272KB CM 伴生 Proxy<br>② **日志**：Agent 文件流 vs K8s `PodLogs` + `K8sErrorLogCollector`<br>③ **配置与存储**：Agent 落盘节点文件 vs `ConfigMap` 同步 + 伴生 Proxy 存储探测<br>④ **诊断**：Agent 本地 `jcmd` vs 控制面 `pods/exec`<br>⑤ **STX 自身部署升级**：`systemd` 二进制自升级 vs `helm upgrade` + 外部 Agent 滚动 | 同业务接口、双底层实现；改公共入口极易顾此失彼 | **双份必跑**：<br>1) Go 层用双底座 `Subtest Harness` 每次 PR 全量双跑；<br>2) E2E 层抽 1 个 ~12–15m 的 `k8s-engine-real` 契约套件，改共享模块时与主机套件**并行陪跑** |
| **C. 形态独有层（~5%）** | 主机独有：SSH/Agent 安装向导、tar 包跨版本升级、动态装卸插件；<br>K8s 独有：发现与纳管已有 STS（解绑不删原集群）、镜像 Tag 滚动升级、STIP-41 App 临时集群与 4 条隔离边界、`local` 本集群自动接入 | 能力位本身互斥（由 `infra.Capabilities` 控制） | **按路径精准分流**：改纯主机只跑主机套件，改纯 K8s 只跑 K8s 套件 |

---

## 3. 可直接复用的仓库现有资产

1. **真实 SeaTunnel 3.1.0 容器镜像已在 CI 验证可用**：`scripts/e2e/seatunnel-metrics-real/docker-compose.yml`（第 42 行）已直接使用 `apache/seatunnel:3.1.0`（支持 `:8080` REST v2 与 STIP-41 Application 模式），可沿用 `scheduler-real` / `runtime-storage-real` 的 `actions/cache` 镜像归档预热模式导入 `kind`。
2. **Playwright E2E 业务 Helper 天然解耦底座**：`frontend/e2e/workbench-real.spec.ts` 在 `beforeAll` 获取 `clusterId` 后，后续 `createSyncTask` / `validateSyncTask` / `testSyncConnections` / `runSyncTask` / `getSyncJobLogs` 均只消费 `clusterId`，可直接复用于 K8s Session 与 App 模板契约验证。
3. **跨版本升级 CLI 种子与通用断言可抽公共库**：`scripts/ci-upgrade-from-latest.sh` 中的 `cli_login`、`seed_data`（渠道 + 工作台目录）与通用升级后断言（Token 存活、数据保留、版本号一致、前端 200、日志无 panic）完全与 `systemd` 解耦，抽出后可同时驱动主机二进制自升级和 `kind` Helm 升级。
