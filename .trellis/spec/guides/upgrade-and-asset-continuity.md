# 跨版本升级与运行期附带组件连续性规范

> 防止 N-1 → N 自升级断层、存量引擎静默重启，以及多节点/多拓扑运行期资产遗漏。

---

## 1. Scope / Trigger

涉及以下任一改动时，必须阅读并在设计阶段逐项核对本规范：

1. 新增或变更 STX 服务端、Agent 或 SeaTunnel 引擎节点依赖的运行期附带组件（JAR、脚本、配置模板、本地可执行文件、镜像内置种子目录内容）。
2. 修改 `internal/apps/selfupgrade/`、Agent 自升级指令（`agent/cmd/self_update_commands.go`）、`agent/internal/installer/` 资产分发与校验逻辑。
3. 修改 K8s 附带组件或 Session/Application 挂载卷、ConfigMap、启动/自升级对账逻辑（`internal/pkg/k8s/`、`internal/apps/cluster/k8s_proxy_reconcile.go`）。
4. 修改打包与镜像构建流水线（`install/package-release.sh`、`.github/docker/stage-release-artifacts.sh`、`.github/docker/Dockerfile.*`、`deploy/docker/`、`deploy/helm/`）。

---

## 2. 强制二维推演矩阵

任何新增运行期附带组件或跨版本升级改动，禁止只验证单机全新安装路径，必须按「部署与升级形态 × 集群拓扑」逐格推演落盘、分发、消费与降级行为：

| 部署 / 升级形态 | 裸机单机 / 混合节点 | 裸机 Master + 纯 Worker 分离 | K8s Session（STX 部署：新建 vs 存量） | K8s Session（接入型） / Application |
| :--- | :--- | :--- | :--- | :--- |
| **全新安装（脚本 / Docker / Helm）** | 安装脚本或 `default-lib` 写入 STX 服务端 `./lib/`；Agent 启动代理时按需本地拷贝或 HTTP 拉取到节点 lib 目录 | 同左；纯 Worker 无 `stx-java-proxy`，必须允许附带非 proxy JAR 独立落盘且不要求安装 proxy | 新建集群在部署 ConfigMap 与 StatefulSet 时直接声明只读目录卷挂载 | 接入型与存量无挂载集群需明确声明消费前状态检查，缺失时安全降级并给出可操作提示 |
| **Web / CLI 自升级（N-1 → N）** | **旧版本 STX 服务端**执行解包与 `StepProxy`，不会认识 N 版新增资产；**新版本 STX 服务端**重启后必须在 `finishRestart` 从 `data/self-upgrade/<target>/lib/` 自动补拷并异步向在线节点补推（`restart_running=false`） | 同左；Agent 侧收到新运行期 JAR 时，若节点无 proxy 安装目录，必须按默认 lib 路径直接落盘且不触发 proxy 重启 | 启动/自升级对账仅对**已挂载**集群热更新 ConfigMap；对**未挂载存量集群严禁修改 StatefulSet** | 接入型不得强写外部 Workload；保持安全降级或手工显式配置覆盖 |
| **Docker / Helm 换镜像升级** | 镜像内置 `/opt/stx/default-lib/.` 在 entrypoint 启动时 `cp -rf` 覆盖 `/opt/stx/lib/`；持久化卷仅允许挂 `lib/packages` 与 `lib/plugins`，禁止整目录挂载 `/opt/stx/lib` 遮盖版本资产 | 远端裸机 Agent 通过 `RolloutOutdatedAgents` 或资产下载接口同步；同版本号节点需注意 `ErrAlreadyLatest` 边界（缺失时由 STX 服务端下载端点或显式补推兜底） | STX 服务端新镜像启动对账自动刷新已挂载集群的 ConfigMap | 同上 |

---

## 3. 跨版本交接契约（防 N-1 → N 自升级断层）

自升级执行链路中，下载解包、`StepControlPlane`、`StepAgent`、`StepProxy` 均由 **N-1 旧版二进制** 执行，只有 `StepRestart` 拉起后的 `resumeAfterRestart` / `finishRestart` 才由 **N 新版二进制** 执行。因此禁止假设 `StepProxy` 会处理 N 版首次引入的资产。

### 3.1 新进程自愈原则

1. 凡是 N 版新增的运行期组件（例如 `stx-preview-sink*.jar`）：
   - 发版压缩包必须把资产打入 `<staging>/lib/`，保证 N-1 旧版 `unpackTarGz` 解包时已落盘至 `data/self-upgrade/<target>/lib/`。
   - N 版 STX 服务端在 `internal/apps/selfupgrade/restart_task.go` 的 `finishRestart` 成功收尾路径中，必须调用同步函数扫描 `data/self-upgrade/<target>/lib/` 与 STX 服务端当前 `cpLibDir()`：
     - 缺失或 SHA256 不一致时，以 `.new` 临时文件原子替换到 STX 服务端 `./lib/`。
     - 仅当本次确实发生补拷后，异步触发 K8s 零重启对账，以及向当前在线的裸机 Agent 补推新增 JAR（禁止在已同步情况下重复触发）。

### 3.2 UPGRADE_MANIFEST.json 契约与版本兼容

自升级整合包根目录必须包含 `UPGRADE_MANIFEST.json`。`MANIFEST.json` 只属于 `stx-offline` 全新安装包，不能作为自升级包的协议文件。

清单至少包含以下字段：

- `schema_version` 为整数，当前值为 `1`。
- `bundle_kind` 固定为 `self-upgrade`。
- `version`、`os`、`arch`、`min_upgrader_version`、UTC RFC3339 的 `created_at`。
- `assets` 数组。每个资产有 `role`、相对 `path`、`kind`、`required`。普通文件还必须有 `sha256` 和 `size`。前端目录必须存在 `server.js`。

旧升级器只读取自己认识的字段和资产，未知字段、未知文件和新增可选资产默认忽略。控制面、Agent、Proxy、Preview Sink、前端和 `bin` 脚本等当前执行链路需要的角色必须保持 `required=true`，不能用包内状态文件把必需资产降为可选。

校验器先检查安装包误传、归档格式、目标版本和架构，再按清单核验必需资产的普通文件属性、大小、SHA-256 和 Linux ELF 架构。`min_upgrader_version` 高于当前升级器时，必须拒绝并提示先升级到中间版本。Linux 自升级包只接受 `.tar.gz` 和 `.tgz`。

没有 `UPGRADE_MANIFEST.json` 的历史包只能走严格兼容路径。历史包必须提供 `BUILD_INFO`，其中的 `version` 和 `arch` 参与版本与架构判断，且所有当前必需资产仍需逐项校验。解压必须先进入临时目录，验证成功后再切换到 `data/self-upgrade/v<version>/`。失败时保留之前已验证的目录和状态。

`.staged-state.json` 由升级器在验证成功后原子写入，记录目标版本、导入方式、时间、清单摘要和已验证资产。服务重启时只恢复状态文件存在且重新验证通过、并且目标版本高于当前版本的目录。

### 3.3 运行期组件全链路同步清单（7 处必填）

新增任何运行期组件（Proxy 和 Preview Sink 等）时，必须在同一个变更中核对以下 7 处（缺一不可）：

1. **打包脚本**：`install/package-release.sh` 将资产写入发布包 `lib/` 目录。
2. **Docker Staging 与忽略规则**：`.github/docker/stage-release-artifacts.sh` 列为必填校验项，`.github/docker/Dockerfile.*.dockerignore` 显式放行 `!dist/releases/<asset>`。
3. **镜像同步与卷边界**：`Dockerfile.backend` / `Dockerfile.all-in-one` 同时拷入 `/opt/stx/lib` 与 `/opt/stx/default-lib`；确认 `deploy/docker/compose.base.yml` 与 `deploy/helm/stx/` 未挂载整目录 `/opt/stx/lib` 遮盖版本更新。
4. **宿主机安装与在线脚本**：`install/download-lib.sh` 与 STX 服务端下载资产路由 `internal/apps/agent/handler.go` 支持分发，且不破坏老版本节点容错。
5. **STX 服务端自升级与重启后补拷**：`internal/apps/selfupgrade/service.go`（`StepProxy`）、`internal/apps/selfupgrade/agent_rollout.go`（`proxyJarsFor` / `HandleAgentReady`）与 `restart_task.go`（`finishRestart` 自愈补拷）覆盖全路径。
6. **Agent 白名单与纯 Worker 目录回退**：`agent/cmd/self_update_commands.go` 的白名单同时放行更新（`handleAgentUpdateProxyJars`）与回滚（`handleAgentRollbackProxyJars`）；针对非 `stx-java-proxy` 专属资产，当纯 Worker 节点不存在 `resolveProxyJarDir()` 时，必须落盘到 `DefaultSTXJavaProxyLibDir()` / 已存在目录，且不得调用 `proxyRestartFn`。
7. **校验脚本与发布验证**：`scripts/docker-verify-release-artifacts.sh` 与对应 CI workflow 校验产物存在性、字节码或平台架构兼容。

---

## 4. 存量引擎零静默重启红线

1. **后台启动与自升级对账禁止触发引擎 Pod 重启**：
   - 任何在 `router.go` 启动期或 `selfupgrade` 对账中执行的 K8s 调谐（如 `ReconcileManagedK8sPreviewSinks`），只能热更新附带 ConfigMap 内容，**严禁对尚未挂载新卷的存量引擎 `StatefulSet` 执行修改或 `Patch`**。
2. **K8s 附带组件强制目录挂载**：
   - 需要热刷新的运行期 JAR ConfigMap 一律按目录挂载（例如 `mountPath: /opt/stx-preview`，禁止设置 `SubPath`），确保后续只更新 ConfigMap 数据时 kubelet 自动同步文件而不重建 Pod。
3. **存量集群仅在用户显式维护窗口顺带补挂**：
   - 未挂载新卷的存量 `stx_deployed` K8s 集群，只允许在用户自己选择的显式维护操作且满足真实变更边界时，在同一次变更中附带补挂：
     - `RolloutRestartK8s` / `OperationRestart`：按用户指定的 `component`（或全量）补挂。
     - `OperationStart`：仅对实测 `GetReplicas == 0` 的角色在扩容前补挂；集群已在运行时幂等调用不得触发重启。
     - `UpgradeK8sImage`：仅当目标镜像与当前运行镜像不同时补挂。
     - `UpdateK8sWorkloadSpec`：必须嵌入 `patchLiveWorkload` 内部，在 `applyWorkloadPatchToPodSpec` 对某个具体 StatefulSet 判定 **`podChanged == true`（真实字段变化）** 后，才对该 StatefulSet 单角色顺带补挂；纯扩缩容、全量表单无变更保存、以及分离模式未变更的另一角色均严禁触碰。
4. **裸机运行期 JAR 补推禁止误重启代理**：
   - 自升级重启后补推或只推非 proxy JAR（如 `stx-preview-sink*.jar`）时，必须传递 `restart_running=false`，Agent 侧对纯 Worker 节点也不得调用 `proxyRestartFn`。

---

## 5. 共享本地路径多节点一致性校验

SeaTunnel REST API 提交作业时（见 `RestJobExecutionEnvironment`）不会像 CLI 那样自动上传 `env.jars` 中的 `file://` 本地文件，所有执行节点（Master 与 Worker）会直接按相同路径读取本地文件系统：

1. **K8s 集群**：消费挂载路径前，必须确认附带 ConfigMap 存在且当前全部活跃 `Running` 引擎 Pod 均已完成挂载（不能只看 StatefulSet 模板或 `spec`）；仍在滚动升级或尚未挂载的，必须优雅降级并向用户展示可操作的原因提示。
2. **裸机集群**：消费运行期本地 JAR 前，必须对 `ResolveExecutionTargets` 返回的全部去重 Agent 节点逐一核验**完全一致的绝对路径**均存在；若 Master 有而 Worker 缺失（或路径因宿主用户不同导致 `~` 展开后不一致），必须安全降级并提示“部分节点缺少该 JAR”，严禁仅测第一个 Master 节点就假定 Worker 可读。

---

## 6. 审查与上线前自检清单

- [ ] 是否已逐格过一遍「部署与升级形态 × 集群拓扑」矩阵（含 N-1 → N 自升级与纯 Worker 节点）？
- [ ] 新增运行期组件是否在 `finishRestart`（新进程）端具备从 staging 目录自愈补拷与零重启调谐能力？
- [ ] K8s 启动与自升级对账是否做到对存量未挂载集群 0 写入、0 Pod 重启？
- [ ] 存量维护补挂是否在 `UpdateWorkloadSpec` / `OperationStart` / `UpgradeK8sImage` 上收紧到真实重启角色与真实变更场景？
- [ ] `env.jars` 或节点本地路径依赖是否已做多节点（K8s 全 Running Pod / 裸机全去重 Agent）一致性核验？
