# 技术设计：全局 CI 和界面测试断网验证改造

## 1. 两层断网验证架构

本改造将离线验证拆为彼此互补的两层：

1. **浏览器层（Playwright 共享夹具）**：拦截浏览器发出的所有非本机环回（`localhost` / `127.0.0.1` / `[::1]`）HTTP、HTTPS 和 WebSocket 请求，阻断外部资源加载并在用例结束时强制校验外网请求数为 0。
2. **进程层（内核级无外网命名空间 / 容器 `--network=none`）**：在独立网络命名空间中拉起被测 STX 控制面、Agent、前端和 Playwright，从 Linux 内核网络栈彻底阻断所有进程（Go / Java / Node / Shell）的出网连接，不受具体 HTTP 客户端是否读取代理环境变量影响。

---

## 2. Playwright 浏览器外网守卫设计

### 2.1 共享 Fixture 集成

1. 新增 `frontend/e2e/fixtures/offline-guard.ts`：
   - 基于 `@playwright/test` 的 `test.extend` 封装共享 `test` 和 `expect`。
   - 对 `context` 自动注入两道拦截：
     - `context.route('**/*', ...)`: 解析请求 URL，允许同源地址、`127.0.0.1`、`localhost`、`[::1]`、`data:`、`blob:`、`about:`；其余 `http:` / `https:` 请求记录进 `blockedRequests` 列表并执行 `route.abort('blockedbyclient')`。
     - `context.routeWebSocket('**/*', ...)`: 非环回域名直接关闭连接并记录。
   - **白名单逃逸口**：仅当用例通过 `test.info().tags` 显式标记 `@allow-external-network`（并配合环境变量 `E2E_ALLOW_EXTERNAL_HOSTS` 精确域名匹配）时才允许放行特定域名，禁止全局放开。
   - 在 fixture teardown 阶段（`use(page)` 之后），断言 `blockedRequests` 为空；若非空则直接使该用例失败并打印触发请求的资源类型和 URL。

2. **覆盖范围和配置**：
   - 将 `frontend/e2e/` 下的 spec 统一从 `import {expect, test} from './fixtures/offline-guard'` 导入（补充前端或脚本检查防止新 spec 绕过共享 fixture）。
   - `auth.setup.ts` 同样接入浏览器层守卫，确保登录页和跳转无任何外部请求。
   - `offline-runtime.check.ts` 补充 `/packages`、`/plugins`、`/system-upgrade`、`/monitoring`、`/diagnostics`、`/admin/users` 和 `/clusters/1/upgrade/prepare` 的路由巡检及对应 GET 接口离线 stub（在 `responses` Map 中补齐无网状态返回，验证渲染和交互零外部请求、零控制台报错）。

---

## 3. 内核级进程断网封装（`scripts/ci/run-offline-netns.sh`）

### 3.1 核心流程

1. **环境检测（Fail-Closed）**：
   - 若直接运行在 `unshare -rn`（需要无特权 userns 支持）下：执行预检命令 `unshare -rn -- bash -c 'ip link set lo up && command -v ip >/dev/null'`；
   - 若 Ubuntu 24.04 等宿主机开启了 AppArmor 限制无特权 userns，回退尝试 `sudo -n unshare -n -- bash -c 'ip link set lo up'`；
   - 若两者均不可用或平台非 Linux：
     - 在 CI 环境（`CI=true` 或 `--require-netns`）直接非零退出报错，绝不静默降级回联网运行；
     - 在本地 macOS 开发环境提供显式标志或输出提示退回“仅浏览器层拦截”模式（并清楚打印未开启内核断网）。

2. **命名空间内部初始化和自证**：
   - 进入新网络命名空间后首先拉起回环网卡：`ip link set lo up`（和 `ip addr` 校验 `127.0.0.1/8` 已就绪）。
   - 支持 `--verify` 自我检测：尝试连接非本机地址（如 `1.1.1.1:80`）必须在 1 秒内返回网络不可达，同时 `127.0.0.1` 监听端口可用。

3. **环境变量、兼容 `sudo-rs` 和进程生命周期**：
   - 在断网命名空间内显式继承缓存目录（如 `E2E_INSTALLER_REAL_PACKAGE_CACHE_DIR`）、报告输出目录和数据库文件路径（文件系统与宿主机共享，执行结束后的 `playwright-report` 等文件天然留在外部 workspace 供 Actions 上传）。
   - Ubuntu 26.04 等 `ubuntu-latest` 镜像默认使用 `sudo-rs`，会忽略 `-E` 并重置环境变量；`run-offline-netns.sh` 通过私有临时目录内的 `env -0` 文件、`netns.env` 和 `exec-with-env.py` 跨 `sudo -n unshare -n` 还原完整调用方环境变量，不依赖 `sudo -E`；`E2E Smoke` 在进入断网命名空间前增加 `go mod download` 和 `go build -o /dev/null .` 预热 Go 模块与构建缓存。
   - `frontend/e2e/self-upgrade-offline.spec.ts` 已随 `main` 合入并迁移至 `./fixtures/offline-guard`。
   - 注册 `trap` 清理后台进程组，防止测试失败后端口或进程残留。

### 3.4 主机依赖端口的文件套接字桥接

正向桥接在主机侧探测目标端口后就绪，命名空间侧监听回环端口并经私有文件套接字连接。需要宿主机服务回连命名空间服务时，`--reverse-netns-port <host[:netns]>` 建立主机 `host-listen` 与命名空间 `netns-forward` 两端，反向桥接只在收到连接后懒连接命名空间端口，因此允许后端服务晚于桥接启动。两类桥接均使用临时目录内的文件名 `AF_UNIX` 套接字，退出时由两侧 trap 清理。

`unshare -n` 只创建独立网络命名空间，并自动提供该命名空间自己的回环设备。主机命名空间中已启动的数据库、对象存储和其他测试服务不会自动出现在隔离命名空间中，因此不使用默认路由、公共地址或 DNS 作为连接方式。

1. `scripts/ci/run-offline-netns.sh` 接受可重复的 `--forward-host-port <port>` 和 `--forward-host-port <listen_port>:<target_port>`，并读取逗号分隔的 `OFFLINE_NETNS_FORWARD_PORTS`。
2. 每个转发端口在主机侧启动 `netns-port-bridge.py host-forward`，只连接主机 `127.0.0.1:<target_port>`，监听私有 `mktemp -d` 目录中的文件名 Unix socket。隔离命名空间侧启动 `netns-port-bridge.py netns-listen`，只监听命名空间 `127.0.0.1:<listen_port>` 并连接该文件 socket。文件名 Unix socket 能跨越网络命名空间，不能改用 Linux 抽象 Unix socket。
3. 主机桥接进程先做 TCP 探测，命名空间监听器成功绑定后才允许被测命令启动。两侧进程和临时目录均由 `trap EXIT` 清理，未转发的主机端口、公共地址、DNS 和任何出网路径继续不可达。

### 3.5 跨版本升级的 systemd 网络命名空间

`upgrade-from-latest` 通过 `install.sh` 安装的 `stx.service` 由 systemd 管理，前端 unit 若已安装也纳入隔离，不能只隔离外层 shell。`--offline-exec` 开启时，脚本创建持久命名空间并启用回环设备，按 `systemctl cat` 检查真实存在的 unit，在对应 drop-in 写入 `NetworkNamespacePath=/run/netns/<name>`，随后执行 `systemctl daemon-reload`。由于自升级 watchdog 通过 `systemd-run --collect --unit stx-self-upgrade-<id>` 创建瞬态 unit，会默认回到宿主机命名空间并导致回环健康探活失败，脚本同时在 `/run/stx-offline-netns-bin-<name>/` 写入带 `-p NetworkNamespacePath=/run/netns/<name>` 的 `systemd-run` 包装脚本并在 `stx.service` drop-in 中置前 `PATH`（启动后即以临时 probe 校验 watchdog 确实进入同一命名空间）。升级前后的 API、CLI、服务重启和页面检查都通过 `ip netns exec <name>` 运行，退出时移除包装脚本目录、drop-in、重新加载 systemd 并删除命名空间。下载 baseline 和构建目标升级包仍在主机联网阶段完成。

---

## 4. `scripts/smoke-offline-bundle.sh` 零联网改造

### 4.1 痛点解决（去掉容器内 `apt-get install curl`）

现状中 `scripts/smoke-offline-bundle.sh` 为了用 `curl` 检查 `127.0.0.1:18000/api/v1/health` 和登录接口，在容器启动后执行 `apt-get update && apt-get install curl`，导致无法加 `--network=none`。

**推荐改造方案**：
- 离线安装包本身已携带可运行的 `/opt/stx/runtime/node/bin/node`（且原有校验第 72 行已验证该二进制可运行）。
- 在容器内编写轻量内置函数，直接使用 `/opt/stx/runtime/node/bin/node` 的原生 `fetch` 执行 GET/POST 校验（校验 `/api/v1/health` 返回 200、首页返回 2xx/3xx、`POST /api/v1/auth/login` 新密码成功且默认密码被拒绝）。
- 移除容器内 `apt-get` 安装步骤和 `STX_SMOKE_NO_APT` 逻辑。
- 将容器启动命令行直接改为：
  ```bash
  $DOCKER run --rm --network=none --name "$name" -v "$bundle:/bundle/b.tar.gz:ro" "$image" bash -c "$inner"
  ```
- 该方案零新增基础镜像依赖，同时兼容 `ubuntu:22.04` 和 `centos:7`，实现安装、重装和健康验证全流程 100% 物理断网。

---

## 5. 两段式 Workflow 拆分和在线白名单边界

### 5.1 `.github/workflows/e2e.yml` 分层

| Job / 阶段 | 网络状态 | 核心执行方式 | 覆盖内容 |
| :--- | :--- | :--- | :--- |
| `prepare-package` | 联网（准备阶段） | 恢复/预热 Apache SeaTunnel 2.3.13 和 3.0.0 缓存并打包上传 artifact | 仅准备基础安装包和镜像依赖 |
| `smoke`（全部 `allSpecs`） | **全程真断网** | `run-offline-netns.sh` 内启动 mock/real 后端 + 前端 + Playwright | 全部模板 spec、离线导入（含带插件离线包、目录本地导入、手工放盘提取）、自升级纯离线导入和目录扫描 |
| `installer-real` | **两段式断网** | 容器拉取和缓存解压在外部完成；运行后端、Agent Supervisor 和 Playwright 时切入 `run-offline-netns.sh` | 物理机集群离线安装、手工放入本地插件后离线安装到集群 |
| `config-real` / `scheduler-real` / `observability-real` / `runtime-storage-real` | **两段式断网** | 先启动所需本地基础设施容器（如 MinIO/DB）或准备包，再在无外网环境下启动 STX 和浏览器验证 | STX 控制台和引擎/Agent 交互不依赖公网 |
| `plugin-real` / `workbench-real` | **在线白名单** | `plugin-real`（`maven,aliyun`）和 `workbench-real`（`maven,docker-hub`）保留后端在线依赖与容器拉取白名单；浏览器继续保持外网请求拦截 | 在线插件目录刷新、多画像依赖下载和工作台真实 MySQL 与 JDBC 插件联调 |
| `upgrade-real` / `upgrade-real-profiles-missing` | **按用例拆段** | 保留需在线下载依赖的跨版本集群升级用例；新增一条“所有目标版本插件已离线预置”的纯断网升级子用例 | 覆盖在线补齐依赖和纯断网集群升级两条路径 |

### 5.2 `.github/workflows/upgrade-from-latest.yml` 和 `scripts/ci-upgrade-from-latest.sh`

1. **Prepare 阶段（联网）**：在宿主机下载 baseline release `vN-1` 安装包和构建目标版本 `vN` 离线升级包。
2. **Execute 阶段（切真断网）**：
   - 增加 `--offline-exec`（在 CI 中默认开启）开关，将安装 baseline、启动旧版控制面+Agent、导入新升级包、执行升级和重启后校验整段包裹在 `run-offline-netns.sh` 内执行。
   - **补齐界面路径验证**：在 `upgrade-host` 任务中新增 Playwright 无头校验或通过同套 API 校验“不先调 `check` 联网检查更新，直接打开系统升级页「离线导入」上传/扫描升级包并进入演练和升级状态”，防止命令行 `--force-latest` 掩盖前端交互死锁。

---

## 6. 断网耗时和增量路由设计

1. **断网耗时上限检查**：在无外网 netns 下对首次访问 `/packages`、`/plugins`（内置参考清单回退）和 `/system-upgrade`（`check` 失败切换离线）增加响应耗时断言（确保不会因长连接探测超时卡住界面）。
2. **增量测试选择同步**：
   - 更新 `frontend/scripts/e2e/select-e2e-specs.mjs`：将 `frontend/e2e/fixtures/offline-guard.ts` 加入 `globalPatterns`，确保守卫代码改动触发全量 `smoke`；新增的离线 E2E spec 分别挂载到 `installer` 和 `self-upgrade`（或独立分组），同步验证 `scripts/test-e2e-scope-routing.sh`。

---

## 7. 回滚策略

- `run-offline-netns.sh` 按 CI job 独立开关控制（如环境变量 `E2E_OFFLINE_NETNS=1`）。若个别宿主机环境（如特殊容器化 runner 无法启用 network namespace）导致特定真机 job 出现环境故障，可针对单个真机 job 临时回退 netns 开关，同时保留 Playwright 浏览器层拦截和 `smoke` / `smoke-offline-bundle.sh` 断网验证，避免整条 CI 流水线被误阻塞。
