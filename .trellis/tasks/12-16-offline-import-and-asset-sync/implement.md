# 实施计划：离线包导入优化、手工落盘指引和节点运行组件同步

> 严格在评审确认 `prd.md`、`design.md` 和本文件后，再执行 `python3 ./.trellis/scripts/task.py start 12-16-offline-import-and-asset-sync` 进入 Phase 2。

## 1. Phase 2 准备（Spec 加载）

执行开发前加载 `trellis-before-dev`，并通读以下规范文档：
- `.trellis/spec/guides/upgrade-and-asset-continuity.md`
- `.trellis/spec/guides/cross-layer-thinking-guide.md`
- `.trellis/spec/backend/index.md`（数据库迁移、错误码、日志、安全执行准则）
- `.trellis/spec/frontend/index.md` 和 `.trellis/spec/frontend/ui-conventions.md`
- `.trellis/spec/backend/cli-guidelines.md`
- `.trellis/spec/infra/packaging-and-install.md`

---

## 2. 分步实施清单

### Step 1：Docker Compose 挂载和校验加固（P1 / 规则检查）
1. 修改 `deploy/docker/compose.base.yml`：`stx-backend.volumes` 增加 `./data/stx-lib/offline-bundles:/opt/stx/lib/offline-bundles`。
2. 修改 `internal/dockercompose/compose_assets_test.go`：在 `TestComposeBackendDoesNotMaskBundledLibAssets` 中补充 `/opt/stx/lib/offline-bundles` 挂载断言，确保不挂载 `/opt/stx/lib` 根路径。

### Step 2：安装包和离线资产包后端/CLI 改造（P1）
1. 修改 `internal/apps/installer/types.go` 和 `service.go`：
   - 为 `AvailableVersions` 新增 `StoragePaths *StoragePathsInfo` 并填充实际生效路径。
   - 在 `installer.Service` 增加 `extractedBinCache` 防抖，使 `ListAvailableVersions` 扫盘发现新或变更的本地 bin 包时幂等调用 `extractBundledConnectors`。
2. 修改 `internal/apps/installer/offline_bundle.go` 和 `handler.go`：
   - 新增 `Service.ImportOfflineBundleByName(ctx, fileName)`，校验常规文件、`.tar.gz` 后缀、无路径穿越和无符号链接逃逸后复用 `ImportOfflineBundle`。
   - 注册路由 `POST /api/v1/packages/offline-bundles/import-local`。
3. 修改 `internal/operation/registry.go`、`internal/operation/testdata/route_baseline.json` 和 `internal/cmd/package.go`：
   - 注册 `package.offline-bundle.import-local`；
   - `stx package offline-bundle import` 支持 `--local <file_name>`，并补充 `internal/cmd/package_test.go`。
4. 修改 `internal/apps/plugin/types.go` 和 `service.go`：`AvailablePluginsResponse` 新增并填充 `PluginsDir`。

### Step 3：STX 自升级纯离线解锁和目录扫描（P0）
1. 修改 `internal/apps/selfupgrade/types.go`、`service.go` 和 `handler.go`：
   - `StatusResponse` 新增 `StagingDir` 和 `StagedCandidates`，实现目录候选包扫描。
   - 放开 `ImportOffline` 对 `s.checked && s.updateAvailable` 的前置拦截；支持 `target_version` 参数、包内清单提取和文件名正则提取版本号；校验目标版本合法且严格高于当前版本；放宽读取流上限至 `2 GiB`。
   - 新增 `Service.ScanOfflineStage(ctx, fileName, targetVersion)` 和路由 `POST /api/v1/self-upgrade/stage/scan`。
2. 修改 `internal/operation/self_upgrade.go`、`internal/operation/testdata/route_baseline.json` 和 `internal/cmd/self_upgrade.go`：
   - 注册 `self_upgrade.stage.scan`；
   - 新增 `stx self-upgrade stage scan` CLI 子命令及 `--file`、`--target-version` 参数，并更新 `stx self-upgrade import` 支持 `--target-version`。
3. 补充 `internal/apps/selfupgrade/service_test.go` 和 `internal/cmd/self_upgrade_test.go`：覆盖无网未 check 直接离线导入、文件名推断版本、低版本拦截、目录扫描、路径穿越拒绝场景。

### Step 4：物理机 Proxy 和 Preview Sink 同版本差异同步（P2）
1. 修改 `agent/cmd/self_update_commands.go` 和 `self_update_commands_test.go`：
   - `handleAgentUpdateProxyJars` 在写文件前校验 `sha256`，内容一致时跳过覆盖且不加入 `result.Updated`。
   - 仅当本次实际更新的列表中包含 `stx-java-proxy-*.jar` 且 `restart_running == "true"` 时重启 running proxy；纯更新 `stx-preview-sink*.jar` 或全部跳过均不重启。
2. 修改 `internal/apps/selfupgrade/types.go`、`agent_rollout.go`、`handler.go`：
   - `RolloutAgentsRequest` 新增 `SyncJarsOnly bool`；
   - 当 `SyncJarsOnly` 为真时跳过 `ErrAlreadyLatest` 和 `StepAgent`，面向在线节点（含纯 Worker）按差异下发 `stx-java-proxy-*.jar` 和 `stx-preview-sink*.jar` 并触发 K8s 对账。
3. 修改 `internal/operation/self_upgrade.go` 和 `internal/cmd/self_upgrade.go`：
   - `stx self-upgrade rollout-agents` 增加 `--sync-jars`；补充 `agent_rollout_test.go` 和 `self_upgrade_test.go`。

### Step 5：前端超时修复、折叠指引组件和界面交互（P0 + P1 + P2）
1. 修改服务层和类型定义：
   - `frontend/lib/services/installer/types.ts`、`installer.service.ts`：补齐 `StoragePathsInfo`、`importLocalOfflineBundle`，`uploadSourcePackage` 显式设置 `timeout: 0`。
   - `frontend/lib/services/plugin/types.ts`、`plugin.service.ts`：补齐 `plugins_dir`，`uploadDependency` 显式设置 `timeout: 0`。
   - `frontend/lib/services/self-upgrade/types.ts`、`self-upgrade.service.ts`：补齐 `staging_dir`、`staged_candidates`、`sync_jars_only`、`scanOfflineStage`，`importOffline` 显式设置 `timeout: 0` 并支持 `targetVersion`。
2. 新增前端配套规则测试：检查上述服务中所有 `multipart/form-data` 上传调用均设置 `timeout: 0`（或分片）。
3. 抽离共享折叠组件 `OfflineManualGuide` 并在 4 个入口接入：
   - `UploadPackageDialog.tsx`
   - `OfflineBundleDialog.tsx`（含服务器目录已有离线包列表和「本地导入」按钮）
   - `PluginMain.tsx`「本地插件」和 `DependencyConfigDialog.tsx`
   - `StageSection.tsx`（含目录扫描候选列表）
4. 调整 `frontend/components/common/self-upgrade/shared.tsx`、`SystemUpgradeMain.tsx`、`AgentNodesPanel.tsx`：
   - 离线标签页不再受 `checkFirst` 禁用，支持文件名版本回显和手动修订；
   - `AgentVersionsPanel` 增加同版本「同步节点运行组件」操作及确认弹窗。
5. 在 `frontend/components/common/host/HostMain.tsx` 补充落后 Agent 轻量跳转提示条。
6. 完整更新 `frontend/lib/i18n/locales/zh.json` 和 `en.json`（禁止遗漏键或直接写中文硬编码）。
7. 运行 `kubai-design-tips` skill 对新增和改动的前端面板执行一次质感及响应式宽度自审。

### Step 6：补齐离线 E2E 用例（P0 + P1）
1. 扩展 `frontend/e2e/offline-assets.spec.ts`：覆盖带插件离线资产包导入导出、服务器 `offline-bundles/` 目录直接本地导入。
2. 新增 `frontend/e2e/self-upgrade-offline.spec.ts`（并登记到 `frontend/scripts/e2e/select-e2e-specs.mjs`）：覆盖检查更新失败或未检查时直接导入离线包、目录扫描预置并进入演练状态。

---

## 3. 验证命令清单

每轮完成和提交前按仓库规定执行全部校验和单测：
```bash
go test ./...
cd agent && go test ./...
cd frontend && pnpm test
cd frontend && pnpm exec tsc --noEmit
cd frontend && pnpm lint
python3 scripts/check_brand_name.py
python3 scripts/check_copy_conventions.py
python3 scripts/check_i18n_policy.py --baseline scripts/i18n_baseline.json
```
以及对应 Playwright E2E（验证界面导入和自升级流程）：
```bash
cd frontend && pnpm exec playwright test e2e/offline-assets.spec.ts e2e/self-upgrade-offline.spec.ts
```

---

## 4. 评审检查点和回滚边界

- **检查点 1（接口和 CLI 对齐）**：确保 `internal/operation/validate_test.go` 和 `internal/cmd/flag_drift_test.go` 全部通过。
- **检查点 2（自升级 N-1 兼容性）**：确保不破坏原有 `stage/import` 老参数和 K8s/Docker 护栏，运行 `internal/apps/selfupgrade/...` 全部测试。
- **检查点 3（UI 规范和 i18n）**：确保无强制换行错位、无禁用弹窗缺失提示、所有新增文案走 `next-intl`、`pnpm lint` 零警告通过。
- **回滚点**：Step 1、Step 2、Step 3、Step 4、Step 5 按独立子模块边界分层提交，出现回归时可按模块单独 revert。
