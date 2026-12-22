# 外部接入地址（`app.external_url`）解析与防回退契约

> 覆盖 `config.yaml` / 环境变量加载、Docker / 主机 / K8s 部署默认行为、运行时解析优先级与下游消费联动。

---

## 1. 配置语义

- `app.external_url`（环境变量 `STX_EXTERNAL_URL`）**允许留空**（`config.example.yaml` 默认 `""`），启动校验只检查**非空时**是否为合法 `http://` 或 `https://` URL，不再与 `observability.enabled` 绑定。
- `app.public_url`（环境变量 `STX_PUBLIC_URL`）表示外部用户 / 集群外 VM 可访问的控制面建议入口，目前由 Helm Chart 在开启 `ingress.enabled` 且配置 `ingress.host` 时自动推导并注入，用于外部接入建议，不覆盖同集群回调地址。
- 启动日志防呆：`internal/router/router.go` 在 API Server 启动时记录：
  - 为空：打 `INFO`，说明当前使用运行时自动推导。
  - 为回环地址（`controlplaneurl.IsLoopbackURL` 判定为 `true`）：打 `WARN`，提示远端主机与容器无法访问该地址。

---

## 2. 运行时解析优先级

控制面外部 URL 的规范化、网关前缀校验、回环和集群内地址判断、回调地址选择与拼接统一使用 `internal/pkg/controlplaneurl`。该包只依赖 Go 标准库，配置和持久化值由调用方传入。反向代理须覆盖客户端提供的转发头。HTTP 自动探测保留合法的 `X-Forwarded-Prefix`，gRPC 只取主机名和端口。检测到前缀且没有显式地址时，提示用户确认 gRPC 是否可直连。

### 2.1 Agent 安装命令与脚本（`host.Service.ResolveAgentEndpoint`）

按以下顺序取 HTTP 地址（首项命中生效）：

1. DB 覆写（`host_agent_endpoint_settings.external_url`），`http_source = "override"`
2. 环境变量 / 配置 `app.external_url`，**仅当非空且非回环 / 非集群内域名**（`!controlplaneurl.IsLoopbackOrClusterInternalURL(envHTTP)`），`http_source = "env"`
3. 非回环、非集群内的请求来源（`Origin` / `X-Forwarded-Host` / `X-Original-Host` / `Host`），`http_source = "request"`
4. 非回环、非集群内的 `STX_PUBLIC_URL`，`http_source = "public_env"`
5. 仍有的回环或集群内 `app.external_url`（如主机显式只配 `127.0.0.1` 或 K8s 无请求来源/无 Ingress），`http_source = "env"`
6. 兜底 `http://localhost:17800`，`http_source = "default"`

`AgentEndpointStatus.HTTPLoopback` 标识最终结果是否为回环地址；非 K8s 下若为回环，置 `NeedsSetup = true` 并返回本地化告警。

### 2.2 动态下发 `AssetBaseURL`（`host.Service.ResolveAgentAssetBaseURL`）

- 由 `cluster.ServiceConfig.AssetBaseURLProvider` 实时读取 `ResolveAgentEndpoint(ctx, "")`，禁止在 `router.go` 启动期静态拼接字符串写死。
- 当解析结果为 `default`（`localhost:17800`）或空时返回 `""`，避免向远端 Agent 下发不可达回环资产地址。

### 2.3 引擎异步回调（事件通道与预览 HTTP / PreviewSink）

通过 `sync.Service.SetControlPlaneCallbackBaseURLProvider` 隔离 **K8s 集群** 和 **物理机/VM 集群**：

- **K8s 集群（`isK8s = true`）**：集群级 `stx_callback_url` 覆写 > `config.GetExternalURL()`（Helm 默认注入 `.svc.cluster.local:17800`）。**严禁读取外部 VM 的 `host_agent_endpoint_settings`**，防止同集群 Pod 回调走公网 Ingress / hair-pinning。
- **物理机 / VM 集群（`isK8s = false`）**：走 `host.Service.ResolveVMCallbackBaseURL`，顺序为：DB 覆写（`host_agent_endpoint_settings.external_url`） > 非回环/非集群内 `app.external_url` > 非回环/非集群内 `STX_PUBLIC_URL` > 原 `app.external_url`。

事件通道和预览共用 `resolveClusterCallbackBaseURL`。显式覆盖优先，其次取持久化配置和 `app.external_url`，配置为空时可读取 `STX_EXTERNAL_URL`。仅物理机或 VM 可用 `app.public_url` 替代空、回环或集群内地址。事件通道禁用请求来源回退。

前端禁止把浏览器 origin 写入服务端回调地址，CLI 也不得自动写入当前 namespace 的地址。预览保留用户指定的非回环自定义 URL。以 `/api/v1/sync/preview/collect` 结尾的路径（含任意网关前缀）统一按平台默认路径处理。运行时优先用非回环基址重新拼接，缺少可用基址时依次沿用任务已有 URL、当前请求的 `ExtractRequestBaseURL`。仍无地址才返回 `ErrPreviewHTTPSinkEmpty`。缺省 `array_mode` 为 `false`，运行时补出的值不写回任务。

---

## 3. 三类部署默认行为

| 部署方式 | 默认行为 |
| --- | --- |
| **主机安装**（`install/install-core.sh` / `install.sh`） | `stx_list_host_ips` 先取默认路由出口 IP，失败退到非虚拟网卡全局 IPv4（过滤 `lo`/`docker*`/`br-*`/`veth*`/`cni*`/`flannel*`/`cali*`/`kube*`/`virbr*`/`tun*`/`tap*`/`utun*`/`wg*`/`tailscale*` 及 `127.*`/`169.254.*`），多网卡交互列出编号选项 |
| **Docker Compose**（`deploy/docker/compose.base.yml`） | 透传 `STX_EXTERNAL_URL` / `STX_CONSOLE_URL` / `STX_GRPC_EXTERNAL_ADDR`；`frontend/middleware.ts` 转发 `/api/*` 时补齐 `X-Forwarded-Host` 与 `X-Forwarded-Proto`，不覆盖已有上游代理头；`HostInstallGuideContent` 提供非 K8s 原位一键确认保存 |
| **K8s Helm**（`deploy/helm/stx/templates/_helpers.tpl`） | `STX_EXTERNAL_URL` 默认集群内 Service DNS；开启 `ingress.enabled` 且设 `ingress.host` 时自动推导 `STX_PUBLIC_URL`（按 `ingress.tls` 判定 `http`/`https`）并在 `app.consoleURL` 为空时复用为 `STX_CONSOLE_URL` |

---

## 4. 防回退门禁

`internal/config/external_url_guard_test.go` 使用 Go AST 检查 `internal/` 下所有非测试代码，禁止在白名单之外直接调用 `config.GetExternalURL()` 或读取 `Config.App.ExternalURL`。新增外部地址读取必须经由 `host.Service` 解析器并在 `router.go` 注入。
