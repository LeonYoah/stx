# CI P3：SeaTunnel 引擎跨形态契约与 K8s Real E2E 并行陪跑

> 父任务：[12-01-k8s-dual-mode-ci](../12-01-k8s-dual-mode-ci/prd.md)
> 总体设计参考：[../12-01-k8s-dual-mode-ci/design.md](../12-01-k8s-dual-mode-ci/design.md)
> 本任务技术边界与执行清单：[design.md](./design.md) | [implement.md](./implement.md)
> 前置依赖：建议在 `12-01-ci-k8s-p1-static-contract` 完成后实施

## 1. 目标

面向「修改一块跨形态业务代码需同时保障主机形态与 K8s 形态」的核心诉求，不盲目克隆 7 个重型主机 E2E，而是抽象可插拔 `ClusterFixtureProvider`，落地单 `kind` 集群 **`k8s-engine-real` 套件**（浓缩覆盖 **5 大异构适配切面 + Session 一键部署/纳管解绑保护 + STIP-41 Application 闭环**），并在 `.github/workflows/e2e.yml` 中实现 **「纯主机单跑、纯 K8s 单跑、共享模块并行双跑」**。

## 2. 需求范围

1. **可插拔 `ClusterFixtureProvider` 与跨形态核心契约复用**
   - 在 `frontend/e2e/helpers/` 提取基于 `clusterId` 的跨底座核心契约助手（插件/OptionRule 探测、连接测试与配置校验、批/流作业提交、实时指标与 WebUI 代理、日志游标与流式下载、Savepoint 停止与恢复、集群配置读写、运行时存储探测、错误日志归组与 Thread Dump），使主机与 K8s 共享同一套业务断言。
2. **单 `kind` 集群三阶段 `k8s-engine-real` 套件（`frontend/e2e/k8s-engine-real.spec.ts` + `scripts/e2e/run-real-k8s-engine.sh`）**
   - 预热缓存 `apache/seatunnel:3.1.0` 镜像归档并导入 `kind`，强制测试级 JVM 堆上限（Engine `-Xms256m -Xmx512m`、伴生 Proxy `-Xmx256m`），串行推进并逐段回收 Pod：
     - **阶段 1（`st-deployed` 一键部署 Session）**：注册 K8s Host（预检通过） → 一键部署 1M+1W StatefulSet → 验证 272KB ConfigMap 伴生 `stx-java-proxy` `/healthz`、只读插件清单、本地/S3 存储探测 → 跑通批/流作业提交、`:8080` 指标抓取、WebUI 代理、`PodLogs` 分页与流式下载 → 修改 `seatunnel.yaml` 同步 `ConfigMap` → 本地派生镜像 Tag（`3.1.0-rollout-ci`）滚动升级 → 勾选清理资源卸载并断言无残留。
     - **阶段 2（`st-adopted` 纳管已有集群与无 Agent 诊断）**：`kubectl apply` 单副本 Hybrid SeaTunnel → 验证发现接口 `already_adopted` 状态与纳管 → 触发 `K8sErrorLogCollector` 错误归组与 `pods/exec` JVM Thread Dump → 在 STX 解绑删除集群，**硬断言原 SeaTunnel StatefulSet 仍正常运行未被删除**且伴生 Proxy 已回收。
     - **阶段 3（`st-apps` STIP-41 Application 模式）**：创建 App 模板（验证 `stx_managed` 从伴生 Proxy 拉默认基线并按 `subPath` 挂载修改文件） → 提交批作业与流作业 → 断言 `auto_registered=true` 临时集群满足 4 条隔离边界、双层融合对账与 K8s Events 采集正常 → 执行流作业取消/Savepoint 停止与 `restore-job-id` 恢复（新 `jobId != oldJobId`） → 执行一键清理后断言 `sync_job_instances` 历史零断链。
3. **`e2e.yml` 镜像缓存、变更双跑路由与 `E2E Gate` 集成**
   - `workflow_dispatch.inputs.suites` 新增 `k8s-engine-real` 选项；
   - `Detect E2E Scope` 新增 `k8s_engine_real` 过滤器：纯 K8s 变更只跑 `k8s-engine-real`；跨形态共享模块（`sync` / `config` / `diagnostics` / `monitoring` / `runtime_storage` / `stx-java-proxy`）变更时与对应主机 `*-real` **并行双跑**；纯主机专属变更不跑 `k8s-engine-real`；
   - `gate` Job 纳入 `k8s-engine-real` 结果门控，失败自动上传 Playwright 报告与 `kind export logs` 快照。

## 3. 验收标准

- [ ] **AC-1**：验证 4 类 PR diff（纯主机安装器、纯 K8s 包、共享 `sync/config`、纯文档）在 `Detect E2E Scope` 下的布尔输出与父任务路由表 100% 一致。
- [ ] **AC-2**：`k8s-engine-real` 在 `ubuntu-24.04` Runner 热缓存下 ≤ 18 分钟稳定通过，全程无容器 `OOMKilled`、无 Docker Hub 裸拉单点失败。
- [ ] **AC-3**：阶段 1/2/3 全部核心断言（特别是纳管解绑不删用户 STS、App 恢复新 `jobId`、临时集群清理不断链、日志与诊断双通道）实测通过。
- [ ] **AC-4**：将 `e2e/k8s-engine-real.spec.ts` 登记入 `select-e2e-specs.mjs` 的 `smokeExcludedSpecs`，通过全部前端/脚本 lint 检查。

## 4. 明确非目标

- 不在 `k8s-engine-real` 中重复执行 100 表 MySQL 同步、HDFS HA 容器集群或 DolphinScheduler 容器集群。
