# 实施计划：全局 CI 和界面测试断网验证改造

> 前置依赖：`12-16-offline-import-and-asset-sync` 合入 `main` 后，再执行 `python3 ./.trellis/scripts/task.py start 12-16-ci-offline-verification` 进入 Phase 2（Step 1–3 中的通用守卫和 `smoke-offline-bundle.sh` 可并行准备，Step 4–5 依赖前置任务功能就绪）。

## 1. Phase 2 准备（Spec 加载）

执行开发前加载 `trellis-before-dev`，并通读以下规范文档：
- `.trellis/spec/frontend/index.md`
- `.trellis/spec/infra/packaging-and-install.md`
- `.trellis/spec/guides/upgrade-and-asset-continuity.md`

---

## 2. 分步实施清单

### Step 1：Playwright 浏览器全局外网拦截和离线巡检扩面
1. 新增 `frontend/e2e/fixtures/offline-guard.ts`：封装共享 `test` fixture，默认阻断全部非环回域名的 HTTP/HTTPS/WebSocket 请求并在用例结束时断言列表为空；支持 `@allow-external-network` 用例标记。
2. 迁移 `frontend/e2e/*.spec.ts` 和 `frontend/e2e/auth.setup.ts` 使用共享 `offline-guard` fixture。
3. 扩展 `frontend/e2e/offline-runtime.check.ts`：补齐 `/packages`、`/plugins`、`/system-upgrade`、`/monitoring`、`/diagnostics`、`/admin/users` 和 `/clusters/1/upgrade/prepare` 的页面巡检及对应 GET API stub。
4. 新增前端测试或 lint 校验，禁止新建 E2E 用例绕过共享 `offline-guard` fixture。

### Step 2：内核级无外网执行脚本和自证校验
1. 新增 `scripts/ci/run-offline-netns.sh`：
   - 检测 `unshare -rn`（及 `sudo -n unshare -n` 回退），在 Fail-Closed 模式下若无法创建独立网络命名空间直接报错退出。
   - 在命名空间内启用 `lo` 回环网卡，验证外网地址不可达且 `127.0.0.1` 正常通信，透传执行参数并确保退出时清理后台进程。
2. 补充测试脚本 `scripts/test-offline-netns.sh`（或整合进 `install-scripts-test`）：包含正负向自证（在 netns 内访问外网必须失败、访问本机回环 HTTP 服务必须成功）。
   - 主机依赖通过 `netns-port-bridge.py` 的文件名 `AF_UNIX` socket 转发，禁止使用抽象 Unix socket；`--forward-host-port` 和 `OFFLINE_NETNS_FORWARD_PORTS` 只开放明确的主机回环端口。
3. 将新脚本加入 `.github/workflows/ci-main.yml` 的 `bash -n` 和 `shellcheck -x -S error` 校验列表。

### Step 3：离线安装包冒烟改造为 `--network=none`
1. 修改 `scripts/smoke-offline-bundle.sh`：
   - 移除容器内 `apt-get install curl` 和 `STX_SMOKE_NO_APT` 逻辑。
   - 改用安装完成后容器内的 `/opt/stx/runtime/node/bin/node` 执行 HTTP 状态和登录 API 校验。
   - 在 `$DOCKER run` 增加 `--network=none`。
2. 本地使用已打包离线安装包运行 `bash scripts/smoke-offline-bundle.sh` 验证在 `ubuntu:22.04` 下全检查项通过。

### Step 4：`e2e.yml` `smoke` 切真断网和离线专项回归
1. 完善和校验离线专项 E2E 用例（在 `run-offline-netns.sh` 下跑通）：
   - `offline-assets.spec.ts`：覆盖分片上传、带插件离线资产包导入导出、服务器 `offline-bundles/` 本地导入、手工拷入 `packages_dir` 后提取内置 connector、手工拷入 `plugins_dir` 后本地插件列表可见。
   - `self-upgrade-offline.spec.ts`：覆盖无外网未检查或检查失败后直接导入离线升级包、`./data/self-upgrade/` 目录扫描预置并演练升级，同时记录并断言页面切换响应时长。
2. 修改 `.github/workflows/e2e.yml` 的 `smoke` 任务：在外部完成 `pnpm install` 和浏览器安装后，调用 `scripts/ci/run-offline-netns.sh` 启动测试。
3. 同步更新 `frontend/scripts/e2e/select-e2e-specs.mjs` 和 `scripts/test-e2e-scope-routing.sh`。

### Step 5：跨版本自升级 CI 两段式断网改造
1. 修改 `scripts/ci-upgrade-from-latest.sh` 和 `.github/workflows/upgrade-from-latest.yml`：
   - `--offline-exec` 创建持久命名空间和 systemd drop-in，让 `stx.service` 和已存在的 `stx-frontend.service` 在同一命名空间运行；API、CLI、重启和页面验证均通过 `ip netns exec`，退出时移除 drop-in 并删除命名空间。
   - 保持下载 baseline 和目标版安装包阶段在联网环境执行；
   - 安装启动 baseline、执行离线导入、Web UI 离线预置验证、执行升级和重启后节点状态校验切换至 `run-offline-netns.sh` 内执行。
   - 移除对“必须先传 `--force-latest` 调 `check` 才允许离线导入”的假设，补齐不经过在线检查直接走离线导入的真实用例。

### Step 6：真机 E2E 两段式断网迁移和在线白名单收口
1. 依次将 `installer-real`、`config-real`、`workbench-real`、`scheduler-real`、`observability-real`、`runtime-storage-real` 的执行阶段接入 `run-offline-netns.sh`（缓存预加载和外部容器依赖拉取留在准备阶段）。
2. 为 `plugin-real` 和 `upgrade-real` 在线拉依赖步骤保留显式在线白名单登记，并补充纯离线已备插件包场景的集群升级子用例。
3. 在 `.github/workflows/e2e.yml` 增加配置摘要输出，明确标注每个 job 的断网层级和白名单范围。

---

## 3. 验证命令清单

```bash
bash -n scripts/ci/run-offline-netns.sh scripts/smoke-offline-bundle.sh scripts/ci-upgrade-from-latest.sh
shellcheck -x -S error scripts/ci/run-offline-netns.sh scripts/smoke-offline-bundle.sh scripts/ci-upgrade-from-latest.sh
actionlint
bash scripts/test-e2e-scope-routing.sh
bash scripts/test-offline-bundle.sh
cd frontend && pnpm test
cd frontend && pnpm run test:offline
cd frontend && pnpm lint
```
在 Linux CI runner 上额外执行：
```bash
bash scripts/ci/run-offline-netns.sh --verify
bash scripts/ci/run-offline-netns.sh -- bash -lc 'cd frontend && E2E_API_MODE=mock pnpm exec playwright test e2e/dashboard.spec.ts e2e/offline-assets.spec.ts e2e/self-upgrade-offline.spec.ts'
```

---

## 4. 评审检查点和回滚边界

- **检查点 1（Fail-Closed 验证）**：确认在无特权 netns 受限且 `sudo -n` 不可用的环境下，`run-offline-netns.sh` 严格报错而不悄悄回落到联网模式。
- **检查点 2（全页面离线回归）**：`pnpm run test:offline` 覆盖全部核心路由且无任何第三方域名请求。
- **检查点 3（白名单收敛）**：除 `plugin-real`、`upgrade-real` 在线拉包步骤及明确联网测试用例外，其他 E2E 浏览器和进程层均处于拦截状态。
- **回滚点**：Step 1、Step 3、Step 4、Step 5 和 Step 6 彼此解耦，任何真机套件遇到运行器网络命名空间兼容异常时，可通过对应 job 参数单独退回两段式隔离策略而不影响其他套件和 `smoke` 校验。
