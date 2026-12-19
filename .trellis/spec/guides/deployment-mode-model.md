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

---

## 5. STX 升级与双端 stx-java-proxy 跟升契约

STX 控制面升级后（二进制原地升级、Docker 镜像替换或 `helm upgrade`），两类受管 `stx-java-proxy` 必须按各自底座契约完成版本对齐，且不得中断或重启运行中的 SeaTunnel/Hazelcast 引擎进程：

- **物理机/VM 节点 `stx-java-proxy`**：
  - 随主机形态 `self-upgrade execute`（及离线节点重连补升级 `HandleAgentReady`）或 K8s 控制面 `self-upgrade rollout-agents` 的 `StepProxy` 步骤，由控制面经 gRPC 向在线节点推送新版 `stx-java-proxy-v2.jar` 和 `stx-java-proxy-v3.jar`。
  - Agent 原地替换默认目录及运行中进程实际加载路径下的同名 jar（保留 `.bak` 备份），并以原启动参数热重启运行中的 `stx-java-proxy` 进程；健康检查失败时自动恢复 `.bak` 并回启。
- **K8s 托管 `stx-java-proxy`（`managed` 模式）**：
  - **Pod 模板哈希注解**：`Deployment.Spec.Template.ObjectMeta.Annotations` 必须携带 `stx.seatunnel.apache.org/jar-sha256`（与 jar `ConfigMap` 同键同值），解决 `SubPath` 挂载 `ConfigMap` 更新后 kubelet 不自动同步文件、且 Pod 模板未变更不触发重建的问题；更新已有 `Deployment` 时保留模板上原有的非托管注解。
  - **STX 服务端启动异步幂等对账**：STX 服务端每次启动在 DB 初始化和 K8s 依赖注入完成后，后台异步幂等对账所有非临时（`auto_registered=false`）且 `java_proxy.mode=managed`（含历史空值）的 K8s Session 集群和 Application 模板（跳过 `auto_registered=true` 临时实例及 `disabled`/`external`/`reuse_cluster` 模式）。当 `ConfigMap` 或 `Deployment` 模板注解的 `stx.seatunnel.apache.org/jar-sha256` 与 STX 服务端当前对应代际（`v2`/`v3`）jar 不一致时，自动更新 `ConfigMap` 并触发 `Deployment` 零中断 `RollingUpdate`；单集群出错只记录告警日志，不中断其余集群对账。
  - **停用状态保护（`replicas=0`）**：若用户已显式停止托管 Proxy（`Deployment.Spec.Replicas == 0`），对账仅更新 `ConfigMap` 和 Pod 模板注解，保持 `replicas=0` 不意外拉起，待用户后续手动启动时再以新 jar 运行。
  - **手动兜底入口**：`self-upgrade rollout-agents`（`POST /api/v1/self-upgrade/agents/rollout` 和 CLI `stx self-upgrade rollout-agents`）同步挂载上述 K8s 托管 Proxy 对账作为手动兜底入口。

---

## 6. 多底座主机就绪与横切流程自检契约

新增基础设施底座（如 Kubernetes、YARN）或新的集群执行模式（如 Application 模板）时，除主业务表单与详情页外，必须同步排查以下横切逻辑，避免沿用物理机/常驻节点假设导致死锁或误判：

- **主机就绪判定按底座区分**：仅 `bare_metal` 主机要求同时满足「在线且 `agent_status === 'installed'`」；`kubernetes` / `docker` 主机不安装 Agent，应按在线与凭证有效状态判定就绪（前端上手引导统一走 `isHostAgentReady`，尊重后端显式 `is_online: false`）。
- **无本地安装包的镜像底座豁免**：依赖容器镜像部署的底座（Kubernetes 等）不得阻塞在本地 `.tar.gz` 安装包与本地插件缓存检查上；上手引导 `resources` 步骤按目标集群或底座上下文自动识别镜像模式并免阻。
- **空常驻节点模式（Application 模板）兼容**：`kubernetes_application_template` 等无常驻节点的模板，其节点列表为空（`nodes: []`）属常态；主机覆盖检查在节点列表为空时需回退到 `k8s_host_id`，健康度与完成态判定需以模板自身 `health_status` 为准，而非要求 `nodes.length > 0`。
- **横切入口与引导目标绑定同步覆盖**：每新增集群详情形态（如独立抽屉 `K8sAppTemplateDrawer`、右侧速览栏 `DetailHost`）或主机/集群/模板增删改入口时，同步检查 `bindTargetCluster` 绑定、实时刷新事件 `notifyOnboardingResourcesChanged()` 及中英文文案覆盖。

---

## 7. 全局集群解绑与物理删除契约（Unbind vs Physical Delete）

所有部署模式（`bare_metal`、`kubernetes_session`、`kubernetes_application_template`、`kubernetes_application_instance`、`yarn_session`）的集群删除接口（`DELETE /api/v1/clusters/:id?force_delete=false|true`）统一遵循 **「默认解绑、显式勾选才物理清理」** 契约：

- **默认从 STX 移除（`force_delete=false`，非物理删除）**：
  - **任意状态均允许执行**（包括 `running`、`deploying`、`stopped`、`error`、`created`），不得因集群处于运行中或卡在部署中而阻止用户从 STX 列表移除纳管。
  - **不触碰业务引擎本体**：物理机不停止运行中的 SeaTunnel 引擎进程、不卸载 Agent、不删除主机安装目录；K8s Session 不删除或修改命名空间内的 SeaTunnel `StatefulSet` / `Deployment` / `Service` / `ConfigMap`。
  - **清理 STX 托管组件**：物理机仅停止 STX 托管的 `stx-java-proxy`；K8s Session / Application 模板清理 `java_proxy.mode=managed` 的托管 `stx-java-proxy`（无删除权限时缩容至 0，不影响 `reuse_cluster` / `external` / `disabled`）；Application 模板同步清理其 STX 托管 ConfigMap。
  - 移除 STX 数据库中的集群与节点记录。
- **物理删除 / 卸载（`force_delete=true`，前端默认不勾选、必须由用户显式勾选）**：
  - **任意状态均允许执行**，不再要求用户先手工停机再删除。
  - **物理机 / 非 K8s 底座**：自动先向各节点 Agent 发送停止命令（停止 SeaTunnel 引擎进程与托管 `stx-java-proxy`），再删除各节点安装目录（不卸载 Agent），最后移除 STX 记录。单节点移除（`RemoveNode`）仍保留运行态保护（`ErrNodeStillRunning`），防止集群存续期间误移除仍在运行的成员节点。
  - **K8s Session（STX 部署 / 纳管已有）**：STX 部署集群卸载受管部署、Service 与受管 ConfigMap，纳管已有集群仅删除已登记部署与 Master Service，均**严禁删除外部 PVC**；卸载失败或 403 时透传错误并保留 STX 记录。
  - **K8s Application 临时实例**：删除时取消仍在运行的对应 K8s Job（不影响父模板、STX Java Proxy 与历史作业记录）。
- **前端单一真源与文案/按钮状态联动**：集群删除可用性与物理删除选项统一由 `frontend/components/common/cluster/useClusterLifecycle.tsx` 的 `getClusterActionFlags`、`resolveClusterDeleteForce`、`getClusterDeleteDialogMeta` 和 `ClusterDeleteConfirmBody` 裁决，禁止在详情页或列表页各自手写分叉状态判断；`ConfirmDialog` 仅保留一段不重复的正文，且物理机/K8s Session 未勾选时标题与主按钮为「移除集群 / 仅从 STX 移除」（`primary`），勾选后升级为「删除集群 / 停止并删除集群（或移除并删除部署）」（`danger`），批量删除在 `ClusterMain.tsx` 中遵循同一联动语义。用户可见文案禁止出现「控制面」「解绑」「伴生」「节点登记」。
