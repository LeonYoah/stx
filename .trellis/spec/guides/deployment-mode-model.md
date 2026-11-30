# 全局部署模式领域模型与术语契约

> 本文档定义 STX 全站统一的集群部署模式、集群架构、基础设施判定单一真源与双身份（控制面 / 引擎运行）边界，适用于 Go 后端、Next.js 前端与 CLI。

---

## 1. 正交维度与标准术语

| 维度 | 领域含义 | 规范展示名 | 持久化字段（向后兼容） |
|---|---|---|---|
| **部署模式**（运行底座 × 生命周期） | 面向用户的一等产品概念，直接对齐 Apache Flink 与上游 SeaTunnel `MasterType` | `Standalone`、`Kubernetes Session`、`Kubernetes Application`、`YARN Session`、`YARN Application` | `clusters.infra_type`（空值按 `bare_metal` 处理；兼容历史过渡值 `kubernetes`） |
| **集群架构** | Master 与 Worker 是否同进程（仅 Session 集群生效） | 中文：`集群架构`（`混合架构` / `分离架构`）；英文：`Cluster Architecture`（`Hybrid` / `Separated`） | `clusters.deployment_mode`（`hybrid` / `separated`，接口与 CLI 参数名不变） |
| **管理来源** | Session 集群由 STX 部署还是纳管已有（仅 Session 生效） | 托管部署 / 纳管已有 | `config.kubernetes.management_source`（`stx_deployed` / `adopted`） |

### 术语红线
- **禁止在界面文案中使用「拓扑」一词**：原 `hybrid / separated` 统一称 **集群架构（混合架构 / 分离架构）**；作业执行 DAG 视图统一称 **流程图 / 执行流程图**（英文 `Execution Graph`）。
- **部署模式统一沿用行业通用英文专有名词**：`Standalone`、`Kubernetes Session`、`Kubernetes Application`、`YARN Session`、`YARN Application`，不另造中英斜杠混拼文案。
- **主机管理**暂保持原名称（`/hosts`、`/api/v1/hosts`、`stx host`），待引入 YARN 底座时再评估统一更名。

---

## 2. 单一真源与硬门禁

- **Go 后端**：`internal/pkg/infra`（`IsBareMetal` / `IsK8s` / `IsK8sSession` / `IsYarn` / `IsApplication` / `IsSession` / `PlatformOf` / `ExecutionModeOf` / `DeployModeOf`）。
- **前端**：`frontend/lib/infra.ts`（`isBareMetalInfra` / `isK8sInfra` / `isK8sSessionInfra` / `isYarnInfra` / `isApplicationInfra` / `isSessionInfra` / `getRuntimePlatform` / `getClusterExecutionMode` / `getClusterDeployMode` / `getClusterDeployModeLabel`）。
- **ESLint 硬门禁（`frontend/eslint.config.mjs`）**：禁止业务代码直接写 `infra_type === 'bare_metal'`、`infra_type !== 'bare_metal'` 或 `infra_type === 'kubernetes'`，防止引入 YARN 或 Application 模式时把非 `bare_metal` 全部误判为 Kubernetes。

---

## 3. 权限与双 SA 职责边界

- **控制面身份（STX 用，`stx-manager`）**：仅用于 STX 连接并操作目标命名空间。主机接入 Step 1–2 仅聚焦控制面账号，单命名空间最小权限 YAML 严禁混入引擎 SA 或 `ClusterRole`。
- **引擎运行身份（SeaTunnel Pod 用）**：
  - **Kubernetes Session**：默认采用 `service-dns` 发现，不调用 K8s API；引擎 SA（`seatunnel-runner`）为**可选**（主机保存完成后及详情页支持独立预备并一键检测绑定默认，后续部署自动复用；严禁复用 `stx-manager`）。
  - **Kubernetes Application（P2）**：作业无需提前注册常驻集群，Master Pod 需动态创建/回收 Worker Pod（上游 `seatunnel-application` Role：`pods` 增删查监控 + `batch/jobs` 读取），引擎 SA 为**必填项**（不可静默回退 `default`）。

---

## 4. K8s 主机接入：安装形态与集群接入分离

- **安装形态**指 STX 自身怎么装（二进制 / Compose / Helm、前后端分离或合一、SQLite 或外部数据库）。它只出现在 Helm values 和文档里，产品界面里不出现。
- **集群接入**只有两种叫法：
  - **STX 所在集群**：自动登记的主机名默认 `local`（参照 Rancher；名字冲突时加 `-2` 等后缀，用户可以改名），不额外加标签；说明性文案用「STX 所在集群」或引用实际主机名，不使用「本集群」作为专名。数据特征是 `host_type=kubernetes` 且 `k8s_auth_mode=in_cluster`，前端统一用 `isLocalK8sHost` 判断。
  - **Kubernetes 集群**：除 STX 所在集群以外的所有集群。禁止在文案里使用「外部 K8s 集群」或「外部主机」，因为 STX 的部署位置与这些集群是否在 K8s 上无关。
- **`in_cluster` 认证**只在 `k8s.DetectLocalRuntime().InPod` 为真时允许使用。STX 所在集群由 `EnsureLocalCluster` 幂等登记；用户删除这台主机后，会写入 `data/k8s-local-cluster.dismissed` 标记，之后启动时不再自动重建。
- **访问方式**不作为主表单上的平级选项。默认值按认证方式推断：`in_cluster` 认证对应 `in_cluster`（直连集群网络），其他认证方式对应 `external`（集群外入口）。用户要改时，到折叠的高级选项里改。
- **不提供 apiserver 代理访问模式**：控制面 RBAC（包括 Go 模板、前端模板和 Helm `rbac.yaml`）一律不包含 `pods/proxy` 和 `services/proxy`，这一点由 `rbac_templates_test.go` 和 `deploy/helm/stx/chart_test.go` 守护。
- **Helm 持久化布局契约**：单个数据 PVC 按 subPath 挂载——根挂 `/opt/stx/data`，`lib/packages`→`/opt/stx/lib/packages`、`lib/plugins`→`/opt/stx/lib/plugins`、`logs`→`/opt/stx/logs`；镜像自带的 `/opt/stx/lib` 其余内容（agent、proxy jar）一律不持久化，保证升级后种子文件刷新。
- **内置数据库仅试用定位**：Helm 内置 MySQL/PostgreSQL（`mysql.enabled` / `postgresql.enabled`，互斥）面向试用与小规模部署，无 HA/备份；生产一律用外部数据库（`database.type=mysql|postgres`）。
