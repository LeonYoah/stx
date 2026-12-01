# K8s 与主机双形态分层 CI 体系建设

> 状态：Planning Ready（待评审确认后按子任务顺序启动）
> 类型：父任务（协调 3 个可独立实施、独立验收的子任务）
> 关联调研：[research/ci-audit-and-substrate-matrix.md](./research/ci-audit-and-substrate-matrix.md)
> 完整技术设计：[design.md](./design.md)
> 总体执行计划：[implement.md](./implement.md)

## 1. 背景与目标

STX 已完成 Kubernetes 双运行形态（`kubernetes_session` 纳管/一键部署 + STIP-41 `kubernetes_application` 模板与临时集群）、无 Agent 诊断采集、STX 自身 Helm Chart 部署（含内置试用 MySQL/PostgreSQL、单 PVC `subPath` 持久化、`local` 本集群自动接入）以及 K8s 控制面接入集群外虚拟机 Agent 与滚动升级闭环。

对上层业务而言，Kubernetes 与主机（`bare_metal`）本质上是同一产品能力下的两种运行与部署底座（且 `internal/pkg/infra/capabilities.go` 已预留未来 `yarn_session` / `yarn_application`）。当前 CI 存在两方面突出问题：
1. **已有防线存在漏检缺口**：K8s 前端模板 E2E 未接入增量选择器、`helm-chart-test` 路径过滤漏绑后端 RBAC 模板真源、`actionlint` 漏检部分高频工作流。
2. **缺乏真实 K8s 与跨形态双跑验证**：所有 K8s 逻辑仅停留在 `fake.Clientset` 与静态 `helm template`，既测不到真实最小 RBAC 是否 403、Helm `lookup` 跨升级保密文、PVC `subPath` 升级不遮蔽内置资产，也无法在修改共享功能代码（同步、日志、配置、存储探测、诊断、自升级）时自动验证「主机形态 + K8s 形态」双端不回归。

**总目标**：在不将现有 7 个重型主机 E2E 无脑翻倍（避免 Runner 时长爆炸与未来接入 YARN 时线性失控）的前提下，建立 **「单测层全量双跑 + 静态 Schema/RBAC 强契约 + Helm 控制面真集群升级门禁 + 共享功能改动并行陪跑精炼 K8s 引擎契约」** 的 4 层 CI 体系。

---

## 2. 已确认事实（Confirmed Facts）

1. `frontend/e2e/k8s-host-onboarding-template.spec.ts` 未被 `frontend/scripts/e2e/select-e2e-specs.mjs` 的 `allSpecs` 与 `groups` 收录，常规前端改动与 `--all` 全量模式均不会触发执行。
2. `.github/workflows/ci-main.yml` 的 `helm` 过滤器未包含 `internal/pkg/k8s/rbac_templates*.go`，而 `backend-core-test` 未固定安装 `helm`（缺失时 `chart_test.go` 执行 `t.Skip`）；`actionlint` 未覆盖 `e2e.yml` 与 `upgrade-from-latest.yml`。
3. 约 80% 上层业务代码（任务树、100 表 DAG、多 Transform、DolphinScheduler、告警评估、`stx-java-proxy` 内部校验与探测算法）与部署底座完全无关；真正因「主机 vs K8s」分叉的异构适配层集中在 **通信通道、日志读写、配置与存储探测、诊断执行、STX 自身安装升级** 5 个切面。
4. `apache/seatunnel:3.1.0` 官方镜像已在 `.github/workflows/e2e.yml` 的 `metrics-real` 套件中实测可用；`scripts/ci-upgrade-from-latest.sh` 的 CLI 种子与通用升级断言天然独立于 `systemd`，可抽公共库复用于 Helm 升级测试。

---

## 3. 核心需求与子任务映射

| 顺序 | 子任务目录 | 核心需求交付 | 独立验收价值 |
| --- | --- | --- | --- |
| 1 | `12-01-ci-k8s-p1-static-contract` | 修补现有 CI 3 处漏检；新增 `kubeconform` K8s 最低/主流双版本（1.22 / 1.32）离线 Schema 门禁；补齐 K8s 集群与 App 隔离边界前端 Mock E2E；落地 Go 共享模块双底座 `Subtest Harness` 与真实 APIServer（`envtest`）最小 RBAC 零 403 契约测试 | 每次 PR < 3 分钟内拦截 90% 跨形态回归、Schema 不兼容与 RBAC 漏配 |
| 2 | `12-01-ci-k8s-p2-helm-smoke` | 抽出部署形态无关的 CLI 升级验证公共脚本；基于 `kind` 落地 STX Helm 控制面安装、`local` 本集群自动接入与 `dismissed` 防重建、宿主机外部 VM Agent（NodePort）接入、`helm upgrade`（`lookup` 保密文 + 单 PVC `subPath` 不遮蔽新 jar/agent + 外部 Agent 滚动升级）及内置数据库冒烟，并接入 `release-on-tag.yml` 发版前置门禁 | 完整守护 STX 自身容器化/Helm 部署形态与混合管控升级闭环（~7–10 分钟） |
| 3 | `12-01-ci-k8s-p3-engine-e2e` | 抽象 E2E `ClusterFixtureProvider`，复用现有工作台/配置业务断言落地单 `kind` 集群 `k8s-engine-real` 套件（覆盖 5 大异构适配切面 + Session 部署/纳管解绑保护 + STIP-41 App 模式与 GC）；配置 `apache/seatunnel:3.1.0` 镜像缓存与 JVM 内存预算；在 `e2e.yml` 打通「改共享代码 → 主机套件 + `k8s-engine-real` 并行双跑」路由 | 修改任意跨底座共享功能自动跑双份真环境，并行执行不增加 PR 总墙钟等待时间 |

---

## 4. 跨子任务总验收标准（Cross-Child Acceptance Criteria）

- [ ] **AC-1（静态与选择器零漏检）**：修改 `frontend/components/common/{host,k8s,cluster}` 自动触发 K8s 前端 Smoke E2E；修改 `internal/pkg/k8s/rbac_templates.go` 自动触发 `helm-chart-test`；全仓库 `.github/workflows/*.yml` 通过 `actionlint`；Chart 全组合与引擎渲染清单通过 K8s 1.22 与 1.32 `kubeconform -strict` 校验。
- [ ] **AC-2（Go 层双形态与真 RBAC 契约）**：跨形态共享模块的核心适配入口具备 `bare_metal` + `kubernetes_session` + `kubernetes_application` 表驱动测试；真实 APIServer 下最小 RBAC 角色执行受支持操作零 `403`，关闭可选权限开关时准确拦截。
- [ ] **AC-3（STX 自身双部署形态升级对拍）**：主机 `upgrade-from-latest` 与 K8s `helm-upgrade-smoke` 共享同一套 CLI 数据植入与升级后业务存活断言；`helm upgrade` 后 `session-secret` 不变、PVC 数据保留且镜像内置 `stx-java-proxy` / `stx-agent` 资产成功刷新，宿主机外部 VM Agent 完成滚动升级；`release-on-tag.yml` 发布 Chart 前受该门禁保护。
- [ ] **AC-4（SeaTunnel 引擎跨形态并行双跑）**：
  - 改动纯主机代码仅触发主机 `*-real`，改动纯 K8s 代码仅触发 `k8s-engine-real`；
  - 改动跨形态共享业务代码（`sync` / `config` / `diagnostics` / `monitoring` / `runtime_storage` / `stx-java-proxy`）时，`e2e.yml` 自动**并行触发**对应主机 `*-real` 与 `k8s-engine-real`；
  - `k8s-engine-real` 在单 GitHub Actions Ubuntu Runner 上稳定跑通 Session 一键部署、纳管解绑不误删原 STS、伴生 Proxy、日志/配置/诊断双通道及 STIP-41 App 闭环，缓存热态耗时 ≤ 18 分钟，失败自动归档 `kind` 集群日志与事件。

---

## 5. 明确非目标（Out of Scope）

- **不将重型业务套件按底座全量克隆**：不在 K8s 环境重复运行 100 表 MySQL 同步、HDFS HA 故障切主、DolphinScheduler 独立集群或物理机节点变体包升级等底座无关/主机专属重套件。
- **不在 CI 中引入付费云厂商托管 K8s（EKS/ACK/CCE）或自建常驻 Runner**：全部基于 GitHub Actions 标准 Ubuntu Runner + `kind` / `envtest` 闭环运行。
- **不在本次任务实现 YARN CI 套件**：仅在 `ClusterFixtureProvider`、Go `Subtest Harness` 与 `paths-filter` 结构上预留 `yarn` 扩展槽位。

---

## 6. 待评审确认项（Open Questions）

- 无代码事实类阻塞项；进入实施前请确认三阶段子任务边界与 `release-on-tag.yml` 是否将 `helm-upgrade-smoke` 设为 `publish-helm-chart` 的硬阻塞门禁（默认推荐设为硬门禁，与二进制 `upgrade-gate` 对齐）。
