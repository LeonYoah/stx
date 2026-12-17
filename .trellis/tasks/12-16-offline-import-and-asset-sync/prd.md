# 离线包导入优化、手工落盘指引和节点运行组件同步

## Goal

解决弱网和纯离线场景下 Apache SeaTunnel 安装包、源码包、离线资产包、自定义驱动 JAR 和 STX 自升级包的导入卡点；在所有界面导入入口按需展示服务端实际生效目录和本机 CLI 导入命令；解决直接重装 STX 服务端后，物理机节点上 `stx-java-proxy-*.jar` 和 `stx-preview-sink*.jar` 在 Agent 版本号未变或刚重装时无法一键补推的问题。

## Confirmed Facts (from Codebase Inspection on `origin/main` v1.7.1)

1. **服务端存储目录和容器挂载**：
   - `config.example.yaml` 和 `internal/config/config.go` 默认定义 `storage.packages_dir=./lib/packages`、`storage.plugins_dir=./lib/plugins`、`storage.temp_dir=./data/storage/temp`。
   - 离线资产包存放在与 `packages_dir` 同级的 `offline-bundles` 目录（`internal/apps/installer/offline_bundle.go` `offlineBundlesDir()`）。`deploy/docker/compose.base.yml` 仅挂载了 `./data/stx-lib/packages:/opt/stx/lib/packages` 和 `./data/stx-lib/plugins:/opt/stx/lib/plugins`，未挂载 `/opt/stx/lib/offline-bundles`。
   - STX 自升级暂存目录写死在 `internal/router/router.go` 的 `selfupgrade.NewService("./data")`，对应 `./data/self-upgrade/v<version>/`；Docker Compose 默认挂载 `./data/stx:/opt/stx/data`。
2. **界面指引缺失**：
   - 安装包上传（`UploadPackageDialog.tsx`）、离线资产导入（`OfflineBundleDialog.tsx`）、插件市场（`PluginMain.tsx` / `DependencyConfigDialog.tsx`）和系统升级（`StageSection.tsx`）均未展示服务端存放目录、文件名规则和本机 CLI 导入命令；仅 `PackageTable.tsx` 对已经存在于本地的安装包展示 `local_path`。
3. **浏览器上传超时**：
   - 仅单个 Apache SeaTunnel 运行包采用 8MB 分片上传（`POST /api/v1/packages/upload/chunk`，`frontend/lib/services/installer/installer.service.ts`）。
   - `uploadSourcePackage`（`installer.service.ts`）、`PluginService.uploadDependency`（`plugin.service.ts`）和 `SelfUpgradeService.importOffline`（`self-upgrade.service.ts`）均走单请求 `multipart/form-data`，且未覆写 `frontend/lib/services/core/api-client.ts` 默认的 60 秒请求超时（`timeout: 60000`）。
   - `internal/apps/selfupgrade/service.go` `ImportOffline` 固定用 `io.LimitReader(r, 500<<20)` 截断上传流。
4. **STX 自升级离线死锁和无法扫描本地目录**：
   - 后端 `Service.ImportOffline`（`internal/apps/selfupgrade/service.go`）要求 `s.checked && s.updateAvailable`，否则返回错误；前端 `stageBlockKind`（`frontend/components/common/self-upgrade/shared.tsx`）在 `!status?.checked || !status.update_available` 时返回 `'checkFirst'`，导致 `StageSection.tsx` 禁用 `self-upgrade-import` 按钮和上传区域。
   - 无外网环境下点击「检查更新」失败后，`SystemUpgradeMain.tsx` 虽然自动切换到「离线导入」标签页，但因 `update_available` 仍为 `false`，用户无法导入离线升级包。
   - `selfupgrade.Service` 的 `stage` 状态仅保存在内存中，将升级包手工放入 `./data/self-upgrade/` 后刷新页面或重启服务不会自动识别。
5. **手工放入运行包缺少内置连接器提取**：
   - `savePackageFromReader`、`ImportOfflineBundle` 和在线下载完成后都会调用 `extractBundledConnectors`，将 `connectors/connector-*.jar` 提取到 `{plugins_dir}/{version}/connectors/`；手工拷贝 `apache-seatunnel-<version>-bin.tar.gz` 到 `packages_dir` 后调用 `ListAvailableVersions` 仅扫描 `.tar.gz` 文件，不会触发提取。
6. **重装 STX 服务端后的节点运行组件同步边界**：
   - 直接重装 STX 服务端（覆盖二进制、脚本重装或 Docker/Helm 换新镜像重启）后，K8s 托管集群会在 STX 服务端启动 2 秒后自动运行 `ReconcileManagedK8sJavaProxies` 和 `ReconcileManagedK8sPreviewSinks`，按 SHA-256 刷新已挂载集群的 ConfigMap（存量未挂载 `stx-preview-sink` 集群为防静默重启保持不改 StatefulSet）。
   - 物理机节点不会自动升级或覆盖已有 `stx-java-proxy-*.jar` / `stx-preview-sink*.jar`：Agent 在 `EnsureSTXJavaProxySupportAssets` / `ensureOptionalPreviewSinkAssets` 中只检查本地文件是否存在，不校验哈希。
   - 页面和 CLI 的「同步升级落后 Agent」（`RolloutOutdatedAgents`）在 `outdated == 0 && !dryRun` 时直接返回 `ErrAlreadyLatest`，且在 `rolloutProxyJars` 中跳过 `n.Status != NodeUpgradeSucceeded` 的节点，导致 Agent 版本已一致或同版本号重打构建时无法补推运行期 JAR。

## Core Decisions

1. **按需披露的指引方式**：遵循前端设计规则，所有目录和 CLI 指引默认折叠收起，不增加默认屏幕决策点；目录路径一律由后端按实际生效配置返回，不在前端写死默认值。
2. **弱网免传浏览器**：对于大体积文件（离线资产包、STX 自升级包），优先支持“直接读取服务器本地目录中的文件并导入/预置”，同时把所有上传请求放开 60 秒默认超时。
3. **同版本运行期 JAR 补推和代理安全边界**：允许在所有节点 Agent 版本一致时显式触发 Proxy 和 Preview Sink 同步；节点侧按 SHA-256 对比，仅对实际发生替换的 `stx-java-proxy-*.jar` 触发 running proxy 重启，`stx-preview-sink*.jar` 变更或无变动时均不重启任何运行进程，绝不停止或重启 SeaTunnel 作业。
4. **插件上传页保持不变**：不在本次扩展插件市场「自定义插件」上传连接器本体功能，仅在现有「本地插件」和「自定义驱动」区域提供实际目录和手工放入规则指引。

## Requirements

### R1（P0）STX 自升级纯离线解锁和弱网上传修复
- 宿主机部署模式下，`ImportOffline` 和前端离线导入标签页不再依赖「检查更新」成功；即使未检查或检查更新网络不可达，用户也可以直接导入离线升级包（Docker 和 Kubernetes 模式仍按现有规则禁止宿主机包导入）。
- 支持从请求显式参数 `target_version`、归档内版本信息或文件名（如 `stx-upgrade-<ver>-linux-<arch>.tar.gz`）提取目标版本号；无法提取时支持在界面输入目标版本；校验版本格式合法且严格高于当前 STX 服务端版本。
- `SelfUpgradeService.importOffline` 显式设置 `timeout: 0`；后端上传流读取上限提升至可配置或与大包场景匹配的合理阈值（不低于 `2 GiB`），超限时返回清晰可读错误，避免静默截断。

### R2（P0）STX 自升级本地目录扫描预置
- 允许运维手工将 `stx-upgrade-*.tar.gz` / `.tgz` / `.zip` 放入 STX 服务端自升级暂存目录（`./data/self-upgrade/` 或其版本子目录）。
- `GET /api/v1/self-upgrade/status` 返回当前 `staging_dir` 路径及目录内扫描到的候选升级包清单（文件名、大小、修改时间、推断版本）。
- 提供 `POST /api/v1/self-upgrade/stage/scan` 接口和对应 `stx self-upgrade stage scan` CLI 命令；用户可在界面或 CLI 选中候选包直接完成解压校验并进入 `staged` 状态，无需通过浏览器重新上传。

### R3（P0）大文件上传放开 60 秒默认超时和配套校验
- `installer.service.ts` 的 `uploadSourcePackage`、`plugin.service.ts` 的 `uploadDependency` 和 `self-upgrade.service.ts` 的 `importOffline` 均显式设置 `timeout: 0`。
- 新增前端单元测试，校验所有使用 `multipart/form-data` 上传离线包、源码包、驱动 JAR 和升级包的 service 方法均显式关闭默认 60 秒超时（或走分片上传）。

### R4（P1）界面导入入口补齐折叠式手工落盘和 CLI 指引
- 后端通过现有列表或状态接口透出真实生效路径：
  - `GET /api/v1/packages` 返回 `storage_paths`（`packages_dir`、`plugins_dir`、`offline_bundles_dir`）；
  - `GET /api/v1/plugins` 返回 `plugins_dir`；
  - `GET /api/v1/self-upgrade/status` 返回 `staging_dir`。
- 前端在以下 4 个入口增加默认折叠的「网络较差时可手工放入目录或使用本机 CLI 导入」指引卡片，含可复制目录路径、文件名规则和本机 CLI 命令：
  - 安装包上传弹窗（`UploadPackageDialog.tsx`）
  - 离线资产导入标签页（`OfflineBundleDialog.tsx`）
  - 插件市场「本地插件」标签页和自定义驱动上传区（`PluginMain.tsx` / `DependencyConfigDialog.tsx`）
  - 系统升级「离线导入」标签页（`StageSection.tsx`）

### R5（P1）离线资产包服务器目录直导和 Docker Compose 挂载补齐
- `OfflineBundleDialog.tsx` 的「导入」标签页除了本地文件选择框外，展示服务器 `offline-bundles/` 目录中已扫描到的 `.tar.gz` 离线资产包列表，提供一键「本地导入」操作直接触发导入，绕过浏览器上传。
- 新增 `POST /api/v1/packages/offline-bundles/import-local` 接口并同步更新 `stx package offline-bundle import --local <file_name> --confirm`。
- `deploy/docker/compose.base.yml` 的 `stx-backend` 服务新增 `./data/stx-lib/offline-bundles:/opt/stx/lib/offline-bundles` 挂载，并在 `internal/dockercompose/compose_assets_test.go` 补充断言：要求挂载 `offline-bundles` 且禁止整目录挂载 `/opt/stx/lib`。

### R6（P1）手工放入运行包惰性提取内置连接器
- `installer.Service.ListAvailableVersions` 扫描 `packages_dir` 发现本地 `apache-seatunnel-<version>-bin.tar.gz` 时，对尚未处理或文件大小/修改时间发生变化的运行包，幂等执行一次 `extractBundledConnectors`（目标 JAR 已存在则跳过）。
- 提取失败不使版本列表接口报错，仅记录告警日志，保证手工拷贝运行包后进入插件市场「本地插件」即可看到对应内置连接器。

### R7（P2）重装 STX 服务端后的物理机运行组件同步和提醒
- 扩展 `POST /api/v1/self-upgrade/agents/rollout`（`RolloutAgentsRequest`）支持 `sync_jars_only` / `force_sync_jars` 模式（CLI 同步补充 `stx self-upgrade rollout-agents --sync-jars`）：
  - 当 `outdated == 0` 且处于强制同步运行期 JAR 模式时，不再返回 `ErrAlreadyLatest`，而是跳过二进制替换步骤，直接向在线节点（包含纯 Worker 节点）推送 STX 服务端 `./lib/` 中的 `stx-java-proxy-*.jar` 和 `stx-preview-sink*.jar`。
  - 节点 Agent 在 `handleAgentUpdateProxyJars` 中按 SHA-256 对比目标文件；内容完全一致的 JAR 跳过覆盖并不写入变更列表；仅当至少一个 `stx-java-proxy-*.jar` 实际更新且 `restart_running=true` 时才重启运行中的 proxy；`stx-preview-sink*.jar` 更新不触发任何重启。
- 前端「系统升级」页 `AgentVersionsPanel.tsx` 在存在在线节点时提供次级操作「同步节点运行组件（Proxy / Preview Sink）」并展示清晰的执行范围确认。
- 前端主机列表或详情页检测到存在在线但版本号落后于 STX 服务端的 Agent 时，展示轻量提示并提供跳转「系统升级」页的入口。

## Non-Goals

- 不改造插件市场「自定义插件」标签页，不新增连接器本体上传接口和上传表单。
- 不修改 K8s 存量未挂载 `stx-preview-sink` 集群在启动对账中的行为（维持维护窗口按需补挂原则，防止触发引擎 Pod 静默重启）。
- 不在本任务中改造 GitHub Actions CI 的网络命名空间隔离（归属 `12-16-ci-offline-verification`）。

## Acceptance Criteria

1. 断网状态下（无需先点「检查更新」或检查更新报错后），在系统升级页「离线导入」标签页上传离线升级包或扫描 `./data/self-upgrade/` 候选包可直接完成预置并使「开始升级」或「演练」可用。
2. 源码包、自定义驱动 JAR 和 STX 自升级包的浏览器上传方法均配置 `timeout: 0`，且有单元测试覆盖拦截回归。
3. 4 个导入入口展开折叠指引后均显示后端实际配置目录、命名要求和可直接复制的本机 CLI 命令，且中英文 i18n 完整。
4. 将 `stx-seatunnel-offline-<ver>.tar.gz` 放入 `offline-bundles/` 目录（含 Docker Compose 挂载目录）后，在界面导入页可直接选中并完成本地导入；`compose_assets_test.go` 测试通过。
5. 将 `apache-seatunnel-<ver>-bin.tar.gz` 手工放入 `packages_dir` 并刷新安装包页后，对应版本的内置连接器可在 `plugins_dir/{ver}/connectors/` 和「本地插件」列表中查到。
6. 在所有物理机 Agent 版本号均与 STX 服务端一致的情况下，通过界面「同步节点运行组件」或 `stx self-upgrade rollout-agents --sync-jars --confirm` 可按 SHA-256 差异同步更新 STX 服务端新版 `stx-java-proxy-*.jar` 和 `stx-preview-sink*.jar`，且内容未变时不重启 proxy。
7. 新增或扩展 E2E：`offline-assets.spec.ts` 覆盖带插件离线包和服务器目录本地导入，`self-upgrade-offline.spec.ts` 覆盖无外网场景下离线导入和目录扫描预置全流程。
