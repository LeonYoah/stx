# 技术设计：离线包导入优化、手工落盘指引和节点运行组件同步

## 1. 架构和契约概览

本设计在保持既有 STX 服务端存储结构、安装向导和跨版本自升级交接机制兼容的前提下，补齐以下四条链路：
1. **路径透出**：后端按运行期生效配置返回真实目录路径，前端统一使用折叠指引展示目录、命名规则和本机 CLI 命令。
2. **免上传本地导入和扫描**：`offline-bundles` 支持直接按文件名导入本地已放盘压缩包；`selfupgrade` 支持扫描 `./data/self-upgrade/` 中的升级包直接完成预置。
3. **纯离线自升级和无超时上传**：解除 `ImportOffline` 对在线 `Check` 状态的强依赖；所有大文件上传放开 60 秒默认超时。
4. **同版本运行期 JAR 差异同步**：扩展 `RolloutOutdatedAgents` 支持仅同步运行期 JAR 模式，Agent 按 SHA-256 幂等对比后再决定是否覆盖和重启 proxy。

---

## 2. 接口、DTO 和 CLI 契约设计

### 2.1 安装包和离线资产包（`internal/apps/installer`）

1. **`GET /api/v1/packages` 扩展字段**
   - 在 `AvailableVersions` 新增可选结构体字段：
     ```go
     type StoragePathsInfo struct {
         PackagesDir       string `json:"packages_dir"`
         PluginsDir        string `json:"plugins_dir"`
         OfflineBundlesDir string `json:"offline_bundles_dir"`
     }
     ```
   - `AvailableVersions.StoragePaths *StoragePathsInfo`（JSON key `storage_paths,omitempty`），由 `s.packageDir`、`s.pluginsDir()` 和 `s.offlineBundlesDir()` 返回清理后的绝对路径或相对路径，尊重 `config.yaml`。

2. **新增 `POST /api/v1/packages/offline-bundles/import-local`**
   - 请求体：`{"file_name": "stx-seatunnel-offline-2.3.13.tar.gz"}`。
   - 权限和审计中间件：与 `ImportOfflineBundle` 一致（登录认证 + 幂等键 / `X-STX-Confirm`）。
   - **安全校验**：
     - 拒绝空文件名、`file_name` 包含路径分隔符（`/`、`\`）或 `..`；
     - 拼接 `filepath.Join(s.offlineBundlesDir(), cleanBase)` 后要求后缀为 `.tar.gz`；
     - 使用 `os.Lstat` 拒绝符号链接，并使用 `filepath.EvalSymlinks` 确认最终路径严格落在 `offlineBundlesDir` 内；
     - 复用 `s.ImportOfflineBundle(ctx, resolvedPath)`，在导入包内 `packages/`、`plugins/` 和提取内置 connector 后返回 `OfflineBundleInfo`。
   - **Operation 注册和 CLI**：
     - 在 `internal/operation/registry.go` 注册 `package.offline-bundle.import-local`（风险等级与 `package.offline-bundle.import` 一致，更新 `route_baseline.json`）。
     - 在 `internal/cmd/package.go` 的 `stx package offline-bundle import` 支持 `--local <file_name>`（当传入 `--local` 时允许省略位置文件参数并改调 `import-local` 端点，要求传 `--confirm`）。

3. **手工放入运行包惰性提取内置连接器**
   - `installer.Service` 维护内存缓存 `extractedBinState map[string]binArchiveStamp`（`sync.Mutex` 保护），`binArchiveStamp` 记录 `size` 和 `modTimeUnixNano`。
   - `ListAvailableVersions` 在扫描 `s.packageDir` 发现每个合法 `apache-seatunnel-<ver>-bin.tar.gz` 时，比对时间戳和大小；未提取过或文件发生变化时，触发幂等 `extractBundledConnectors(version, localPath)`（目标 `connectors/*.jar` 已存在则跳过不覆写），成功或记录后更新缓存。
   - 同步提供内部单测覆盖：手工写入 bin 包后首次调用 `ListAvailableVersions` 即能在 `plugins_dir/{ver}/connectors/` 看到解压出的 connector JAR，再次调用命中缓存不重复解压。

### 2.2 插件市场路径透出（`internal/apps/plugin`）

1. **`GET /api/v1/plugins` 扩展字段**
   - `GET /api/v1/plugins/local` 当前 `Data` 为直接数组 `[]LocalPlugin`，为避免修改数组结构破坏现有调用方和 CLI 解析，`AvailablePluginsResponse` 新增：
     ```go
     PluginsDir string `json:"plugins_dir,omitempty"`
     ```
   - `Service.ListAvailablePlugins` 填充 `s.downloader.GetPluginsDir()`，前端在 `PluginMain.tsx`「本地插件」和 `DependencyConfigDialog.tsx` 中统一复用该路径展示手工放入指引（如 `{plugins_dir}/{version}/connectors/{artifactId}-{version}.jar`、`{plugins_dir}/{version}/lib/`、2.3.12+ 的 `{plugins_dir}/{version}/plugins/{plugin-mapping}/`）。

### 2.3 STX 自升级纯离线预置和目录扫描（`internal/apps/selfupgrade`）

1. **增强 `GET /api/v1/self-upgrade/status`**
   - `StatusResponse` 新增：
     ```go
     StagingDir       string                  `json:"staging_dir,omitempty"`
     StagedCandidates []StagedBundleCandidate `json:"staged_candidates,omitempty"`
     ```
   - `StagedBundleCandidate` 包含 `file_name`、`relative_path`（相对 `staging_dir`，仅允许根目录或 `v<ver>/` 一级子目录）、`size`、`mod_time`、`inferred_version`、`valid_version`。
   - 扫描规则：遍历 `s.stagingDir` 根目录和一级 `v*` 子目录中的 `.tar.gz` / `.tgz` / `.zip` 常规文件（跳过目录、符号链接和 `history.json` / `agent-pending.json` 等状态文件），并过滤体积为 0 的半截文件。

2. **放开 `POST /api/v1/self-upgrade/stage/import` 纯离线限制**
   - 新增可选表单字段 `target_version`。
   - **目标版本解析顺序**：
     1. 若表单传入 `target_version`，优先使用；
     2. 否则尝试从上传归档内元数据文件（如根目录或单层包目录内的 `VERSION` / `manifest.json`）读取版本；
     3. 再否则从上传文件名正则提取版本号（支持 `stx-upgrade-v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z._-]+)?)-(?:linux|darwin)` 及 `stx-upgrade-v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z._-]+)?)\.(?:tar\.gz|tgz|zip)`）；
     4. 若以上均未提取到，最后回退到内存里 `s.checked && s.updateAvailable` 时记录的 `s.latestVersion`。
   - **校验规则**：
     - 仍然阻止 Docker / Kubernetes 部署执行宿主机离线导入（非 `mockMode` 下保持报错）。
     - 不再因 `!s.checked || !s.updateAvailable` 拒绝离线导入。
     - 对解析出的 `target` 执行 `validateTargetVersion(target)`，并校验 `stxversion.Compare(cur, target) < 0`（若目标版本不高于当前版本则返回 `ErrAlreadyLatest`）。
     - 单请求上传读取上限从 `500<<20` 提升到 `2<<30`（2 GiB）或按 `config.GetMaxPackageSize()` 取最大值；写入采用先写临时文件校验解压后再切换状态，失败时清理半截文件。

3. **新增 `POST /api/v1/self-upgrade/stage/scan`**
   - 请求体：`{"file_name": "stx-upgrade-1.8.0-linux-amd64.tar.gz", "target_version": ""}`（`file_name` 为空时当目录下唯一候选包存在则自动选中，多包时要求显式指定）。
   - **路径安全**：严格限制在 `s.stagingDir` 内（仅允许根目录或一级 `v<ver>/` 下文件名），拒绝 `..` 和符号链接，复用与 `ImportOffline` 相同的版本提取、大于当前版本校验和解压/资产刷新逻辑；支持 `target_version` 回填。
   - **Operation 注册和 CLI**：
     - 在 `internal/operation/self_upgrade.go` 注册 `self_upgrade.stage.scan`（`RiskR1`，需要 `--confirm`，更新 `route_baseline.json`）。
     - 在 `internal/cmd/self_upgrade.go` 增加 `stx self-upgrade stage scan [--file <relative_path>] [--target-version <ver>] --confirm`。

### 2.4 物理机运行期 JAR 同版本同步（`internal/apps/selfupgrade` + `agent`）

1. **STX 服务端扩展 `POST /api/v1/self-upgrade/agents/rollout`**
   - `RolloutAgentsRequest` 新增 `SyncJarsOnly bool`（JSON key `sync_jars_only`）。
   - `Service.RolloutOutdatedAgents` 分支逻辑：
     - 当 `!req.SyncJarsOnly` 时保持原有行为（仅升级落后 Agent，`outdated == 0 && !dryRun` 返回 `ErrAlreadyLatest`）。
     - 当 `req.SyncJarsOnly == true` 时：
       - `nodes` 不按版本号过滤，面向所有**在线**节点（含纯 Worker 节点）执行；离线节点记为 `offline` 或 `skipped` 并说明重连后补推。
       - 跳过 `StepAgent` 二进制替换（步骤标记为 `skipped` 并写明“仅同步运行期 JAR”），直接构造节点列表执行 `rolloutProxyJars`。
       - `rolloutProxyJars` 原先只对 `n.Status == NodeUpgradeSucceeded` 的节点推送，在 `sync_jars_only` 模式下放行所有在线节点，推送 `s.proxyJarsFor(target)`（已包含 `stx-java-proxy-*.jar` 和 `stx-preview-sink*.jar`），同时继续调用 `k8sProxyReconciler`。
   - **Operation 和 CLI**：
     - 更新 `internal/operation/self_upgrade.go` 中 `self_upgrade.agents.rollout` 描述和参数文档，在 `internal/cmd/self_upgrade.go` 的 `rollout-agents` 增加 `--sync-jars` 布尔参数。

2. **Agent 侧幂等校验（`agent/cmd/self_update_commands.go`）**
   - `handleAgentUpdateProxyJars` 在覆写每个 `dst` 前计算源文件 `src` 和目标文件 `dst` 的 SHA-256：
     - 若目标文件存在且哈希完全相等，跳过替换并跳过备份，不计入 `result.Updated`。
     - 记录本次实际发生替换的文件名列表；仅当实际更新的文件中**包含 `stx-java-proxy-*.jar`**（而不只是 `stx-preview-sink*.jar`）且 `restart_running == "true"`、节点存在 proxy 安装时，才调用 `proxyRestartFn`。
     - 若所有文件哈希均一致，返回 `Skipped=true` 和 `"all support jars already up to date"`。
     - 保持纯 Worker 节点（`!hasProxyInstallation`）对 `stx-preview-sink*.jar` 独立落盘到 `resolvePreviewSinkInstallDir()` 且不重启任何进程的行为。

---

## 3. 前端交互和组件设计

遵循 `.trellis/spec/frontend/ui-conventions.md`「收敛复杂度，按需披露」原则：

1. **共享折叠组件 `OfflineManualGuide`**
   - 位置：`frontend/components/common/layout/OfflineManualGuide.tsx`（或在公共布局/工具目录统一导出）。
   - 默认收起为一行低调交互摘要（如「网络较差？查看手工放入服务器目录或本机 CLI 导入方式」）；点击展开后展示：
     - 实际服务端目录路径 + `CopyButton`
     - 严格文件名和子目录格式示例
     - 本机 CLI 一键复制命令 + `CopyButton`
   - 安装包上传弹窗、离线资产包弹窗、插件本地插件/自定义驱动、系统升级离线导入共 4 处复用该组件。

2. **大文件上传超时配置和静态约束**
   - `installer.service.ts` `uploadSourcePackage`、`plugin.service.ts` `uploadDependency`、`self-upgrade.service.ts` `importOffline` 均配置 `timeout: 0`（并可透传 `onUploadProgress`）。
   - `importOffline` 允许传入可选 `targetVersion?: string`；前端在表单文件选择后先尝试从文件名自动提取版本号并允许编辑（识别不到时提示必填）。
   - 补充 Vitest 单测：静态扫描或 spy 校验 `frontend/lib/services/` 中所有发送 `multipart/form-data` 的上传方法均显式设置了 `timeout: 0`（或使用分片上传）。

3. **系统升级页改造（`StageSection.tsx` / `shared.tsx` / `SystemUpgradeMain.tsx` / `AgentNodesPanel.tsx`）**
   - **解除离线死锁**：在 `shared.tsx` 新增 `offlineStageBlockKind(status, newerThanStaged)`（或区分 `mode: 'online' | 'offline'` 的阻塞判断）：在线下载仍要求先检查有新版，离线导入仅受 `docker` / `kubernetes` / `upgrading` / `staging` / `completed` 约束，不再被 `checkFirst` 或 `alreadyStaged` 拦截（离线包覆盖替换也允许重新导入）。
   - **服务器目录扫描列表**：`StageSection` 的「离线导入」标签页上方或下方收拢展示「服务器目录扫描」（显示 `staging_dir` 和候选文件列表，支持「刷新扫描」和「直接预置」；无文件时显示简洁引导）。
   - **同版本运行期组件同步**：`AgentVersionsPanel.tsx` 当存在在线节点且未处于升级中时，若 `outdated === 0` 则在原有同步按钮位置显示次级按钮「同步节点运行组件（Proxy / Preview Sink）」并弹出影响面确认框（明确说明仅比对哈希更新 JAR，仅在 Proxy JAR 变更时重启 Proxy，绝不影响 SeaTunnel 作业）。

4. **主机页落后 Agent 提示（`HostMain.tsx`）**
   - 主机管理页在读取 STX 服务端状态或主机 Agent 版本字段后，若发现存在落后于当前 STX 服务端版本的在线物理机节点，在列表上方展示可关闭或轻量的提示条，附带跳转 `/system-upgrade` 的链接按钮（无落后节点时不渲染）。

---

## 4. Docker Compose 挂载边界设计

- 在 `deploy/docker/compose.base.yml` 的 `stx-backend.volumes` 中新增：
  `- ./data/stx-lib/offline-bundles:/opt/stx/lib/offline-bundles`
- 仍禁止挂载 `/opt/stx/lib` 根路径，确保镜像启动时 `.github/docker/backend-entrypoint.sh` 能正常用 `/opt/stx/default-lib` 刷新 `stx-agent-*`、`stx-java-proxy-*.jar` 和 `stx-preview-sink*.jar`。
- 更新 `internal/dockercompose/compose_assets_test.go` 校验三个挂载路径（`packages`、`plugins`、`offline-bundles`）和禁止裸挂载 `/opt/stx/lib` 的断言。

---

## 5. 部署和集群形态兼容矩阵

| 部署 / 升级形态 | 离线包导入和扫描 | 运行期 JAR 同步 | 引擎进程影响 |
| :--- | :--- | :--- | :--- |
| **裸机单机 / 混合节点** | 支持界面上传（`timeout: 0`）、手工放 `packages_dir` / `plugins_dir` / `self-upgrade/` 目录扫描和本机 CLI 导入 | 支持落盘并同步 `stx-java-proxy` 和 `stx-preview-sink`；仅 Proxy 变更时重启 Proxy | SeaTunnel 引擎进程和作业不中断 |
| **裸机 Master + 纯 Worker 分离** | 同上；纯 Worker 无 proxy 安装目录时 `stx-preview-sink.jar` 落盘到 `~/.stx/agent/lib/` | 仅推送 `stx-preview-sink*.jar` 到纯 Worker 并按 SHA-256 跳过重复，不触发 Proxy 重启 | SeaTunnel 作业不中断 |
| **Docker Compose** | `packages`、`plugins`、`offline-bundles` 均有宿主机挂载卷；宿主机自升级入口保持禁用并提示拉取新镜像 | 换镜像重启自动刷新容器内 `/opt/stx/lib/`；远端虚拟机 Agent 可通过「同步升级落后 Agent / 同步节点运行组件」同步 | 容器内引擎无影响 |
| **K8s Session（STX 部署）** | K8s 部署以镜像/Helm 管理 STX 自身，禁用宿主机自升级导入 | 启动 2 秒对账和同步操作继续按 SHA-256 热更新已挂载集群的 Proxy 和 Preview Sink ConfigMap；存量未挂载 Preview Sink 集群不改 StatefulSet | 不触发引擎 Pod 静默重启 |
| **K8s Session（接入型） / Application** | 支持安装包/离线资产包导入（用于控制台管理） | 不修改外部 Workload；K8s Java Proxy 按配置模式对账 | 不修改外部集群资源 |

---

## 6. 回滚策略

- **接口向后兼容**：`AvailableVersions`、`AvailablePluginsResponse`、`StatusResponse`、`RolloutAgentsRequest` 新增字段均为可选字段（`omitempty`），旧版客户端、旧版 CLI 无需改动即可继续工作。
- **Agent 幂等回滚**：Agent 侧 `handleAgentUpdateProxyJars` 仍保留 `.bak` 备份；`stx-preview-sink*.jar` 更新失败时可通过 `undo()` 原地恢复。
- **局部回退点**：若某项前端展示或扫描功能发现异常，可独立开关或回退对应提交，不影响 STX 服务端核心任务调度和已有安装升级流程。
