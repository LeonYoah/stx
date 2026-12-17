# 全局 CI 和界面测试断网验证改造

## Goal

让全局 CI 和真实界面端到端测试（除显式测试在线下载、镜像拉取和在线检测的用例外）在可重复、内核级隔离的真断网环境下执行，确保任何前端外链资源、后端隐式外网调用、离线导入或离线自升级退化都能在 PR 阶段被及时发现和拦下。

## Confirmed Facts (from Codebase Inspection on `origin/main` v1.7.1)

1. **`frontend/e2e/offline-runtime.check.ts`（跑在 `.github/workflows/ci-main.yml` 的 `frontend-build` 任务）**：
   - 使用 `context.route` 拦截浏览器层非同源请求并 mock 4 个接口响应，但仅巡检了登录后的 `/dashboard`、`/clusters`、`/hosts` 和 `/workbench?task=1` 四个页面；
   - 未覆盖 `/packages`、`/plugins`、`/system-upgrade`、`/monitoring`、`/diagnostics`、`/admin/users` 以及集群升级子页面；
   - 完全未验证真实后端在断网时的响应和降级行为。
2. **`frontend/e2e/offline-assets.spec.ts`（跑在 `.github/workflows/e2e.yml` 的 `smoke` 任务）**：
   - 仅验证单运行包分片上传、导出离线包和上传导入离线包，但运行期间前后端处于完全联网环境；
   - 测试代码中显式取消了 `includePlugins` 勾选（`offline-assets.spec.ts`），未覆盖带插件的离线资产包导入；
   - 未覆盖手工放盘识别和源码包导入。
3. **STX 自升级前端 E2E 空白和跨版本自升级 CI（`upgrade-from-latest.yml` / `scripts/ci-upgrade-from-latest.sh`）**：
   - `frontend/e2e/` 中尚无覆盖 `/system-upgrade` 的端到端测试；
   - `scripts/ci-upgrade-from-latest.sh` 虽然在宿主机跑 N-1 到 N 升级，但升级阶段通过 CLI 传 `--force-latest` 直接调 `check` 和 `import`，绕过了 Web 界面流程，也未在无外网环境下运行，导致“断网检查更新失败后离线导入按钮被禁用”长期未在 CI 中暴露。
4. **`scripts/smoke-offline-bundle.sh`（跑在 `.github/workflows/release-on-tag.yml`）**：
   - 虽然测试离线安装包部署，但 `docker run` 未配置 `--network=none`（为了在容器内通过 `apt-get install curl` 做 HTTP 校验而保留了宿主机网络），无法阻止安装脚本或运行期 STX 发起意外外网请求；实际上离线安装包内已自带 `/opt/stx/runtime/node/bin/node`。
5. **真机 E2E（`.github/workflows/e2e.yml`）和 `HTTP_PROXY` 局限性**：
   - `installer-real`、`workbench-real`、`config-real`、`scheduler-real`、`runtime-storage-real` 虽然由 `prepare-package` 预先缓存安装包，但执行阶段未在浏览器层或内核网络层断网。
   - Go 源码中部分外部 HTTP 客户端（如 `internal/apps/installer/service.go` 的 `fetchVersionsFromApache`、`internal/apps/selfupgrade/service.go` 的 `pClient`）未配置 `http.ProxyFromEnvironment`，因此仅靠设置假 `HTTP_PROXY` 环境变量无法真正阻断后端外网访问。

## Dependency

- 本任务中的“离线导入专项回归”和“系统自升级 Web UI 断网验证”依赖前置任务 `12-16-offline-import-and-asset-sync` 先行合入 `main`。

## Requirements

### R1 浏览器层全局外网拦截（全 Playwright E2E 默认启用）
- 在 Playwright 共享 fixture 中拦截所有非 `127.0.0.1` / `localhost` 的 HTTP、HTTPS 和 WebSocket 请求，直接返回 `blockedbyclient` 并在每个测试用例结束后断言拦截到的外网请求列表为空。
- 默认对 `frontend/e2e/` 下全部测试启用（含 `smoke` 和真机 E2E 的浏览器交互部分）；为明确需要访问公网资源的用例提供显式用例级标记（如 `@online-browser` 或环境变量允许列表），默认不允许放行。

### R2 扩展独立离线巡检页面覆盖（`offline-runtime.check.ts`）
- 在 `frontend/e2e/offline-runtime.check.ts` 保持现有静态 CSS 外链扫描的基础上，将运行时巡检从 4 个核心页面扩展到全部主要工作台和管理路由：
  `/dashboard`、`/clusters`、`/hosts`、`/workbench?task=1`、`/packages`、`/plugins`、`/system-upgrade`、`/monitoring`、`/diagnostics`、`/admin/users`，以及集群升级准备页（`/clusters/1/upgrade/prepare`）。
- 保证在浏览器断网且后端返回空数据或离线数据时页面可正常渲染，无未捕获异常、无外链字体/脚本/图片请求。

### R3 内核级进程断网执行框架（`unshare -rn` 和 `--network=none`）
- 提供统一封装脚本 `scripts/ci/run-offline-netns.sh`，在 Linux 下利用独立网络命名空间（仅启动 `lo` 回环接口）拉起被测 STX 控制面、前端、Agent 和 Playwright，从内核层切断 DNS、TCP、UDP 出网能力；外部 GitHub Actions runner 保持正常网络以完成源码检出、缓存恢复和报告上传。
- 若运行宿主机不支持无特权 `unshare`（如 Ubuntu 24.04 AppArmor 限制），尝试受控提权调用 `sudo -n unshare -n`；二者均不可用时必须明确报错退出，严禁静默退化回联网执行。
- 改造 `scripts/smoke-offline-bundle.sh`：将容器运行切换为 `docker run --network=none`，改用安装包内置的 `/opt/stx/runtime/node/bin/node` 执行健康检查、首页状态校验和登录接口验证，移除容器内 `apt-get install curl`。

### R4 全量 CI 和 E2E 断网分层
按真实场景把现有和新增测试拆分为三类并严格执行：
- **A 类（全程双层真断网：浏览器拦截 + 无外网 netns / `--network=none`）**：
  - `e2e.yml` 的 `smoke` 全量模板用例（全部 `allSpecs`）；
  - 离线导入和自升级专项 E2E（覆盖单运行包 + 源码包上传、带插件离线资产包导入、服务器 `offline-bundles/` 目录本地导入、手工放盘识别 bin/插件/依赖 JAR、断网系统升级离线导入和目录扫描）；
  - `scripts/smoke-offline-bundle.sh` 离线安装和重装冒烟。
- **B 类（两段式：准备阶段联网，执行阶段切真断网）**：
  - `installer-real`、`config-real`、`scheduler-real`、`observability-real`、`runtime-storage-real`：在 `prepare-package` 或前置容器镜像拉取完成后，进入测试执行和浏览器验证时切入无外网环境；
  - `upgrade-from-latest.yml`（`ci-upgrade-from-latest.sh`）：下载完旧版 `vN-1` 和离线升级包后，安装、升级执行和 Web UI 离线自升级验证阶段在无外网环境运行。
- **C 类（显式在线白名单：保留后端外网，维持浏览器外网断言）**：
  - `plugin-real`（验证从 Maven 和阿里云镜像在线拉取插件目录和下载依赖）；
  - `workbench-real`（执行前需通过 `downloadPluginApi` 在线拉取 Maven 驱动依赖并拉起 MySQL 测试容器，设置 `E2E_ONLINE_WHITELIST="maven,docker-hub"`，同时继续保留浏览器 `offline-guard` 外网断言）；
  - `upgrade-real` 和 `upgrade-real-profiles-missing` 中必须从远端下载目标版本依赖的步骤（同时补充至少一条全离线准备好的集群升级验证路径）；
  - 单元测试/集成测试中显式测试 Apache 版本刷新、在线下载安装包、在线补拉源码包、在线检查 GitHub 更新的功能用例；
  - `ci-install-smoke.sh` 的 `online` 拉取阶段、`preview-sink-compat-weekly.yml`、`k8s-engine-real` / `metrics-real` 的外部镜像准备阶段。

### R5 断网响应时长和路由注册完整性
- 为断网场景补齐端到端耗时验证：当外网不可达时，打开 `/packages`、`/plugins` 和 `/system-upgrade` 不得因外部探测阻塞超过规定超时阈值，并能快速回退至本地包、内置参考清单或离线导入模式。
- 所有新增 `.spec.ts` 和辅助脚本必须纳入 `frontend/scripts/e2e/select-e2e-specs.mjs`、`scripts/test-e2e-scope-routing.sh` 和 `ci-main.yml` shellcheck 列表。

## Non-Goals

- 不切断 GitHub Actions runner 本身的依赖安装（`pnpm install`、`actions/cache`）和产物上传网络。
- 不删除或削弱 `plugin-real`、`ci-install-smoke`、`preview-sink-compat-weekly` 等本就需要测试外网下载能力的流水线。

## Acceptance Criteria

1. 具备自证负向测试：在 `run-offline-netns.sh` 中访问公网 IP 或域名必然快速失败、访问 `127.0.0.1` 正常连通；在任意受保护 Playwright 用例中注入一条外链请求必然触发断言失败。
2. `frontend/e2e/offline-runtime.check.ts` 在 `pnpm run test:offline` 中覆盖全部 11 个核心页面路由，全部通过且外网请求数为 0。
3. `scripts/smoke-offline-bundle.sh` 在 `docker run --network=none` 下全项检查通过（含首次安装、端口/密码校验、重装保留配置）。
4. `e2e.yml` 的 `smoke` 全部 spec（含离线导入和自升级离线用例）在无外网命名空间内全部跑通。
5. `upgrade-from-latest.yml` 的宿主机升级阶段切换至无外网执行，并完成基于 Web 界面或模拟界面请求路径的离线自升级验证。
6. 所有脚本通过 `bash -n`、`shellcheck -x -S error`、`actionlint` 和 `scripts/test-e2e-scope-routing.sh`。
