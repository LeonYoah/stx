# 日志规范

> 本项目（主后端 `internal/` 与 Runtime Agent `agent/`）的统一结构化日志规范。

---

## 概述

- **统一日志底座**：主后端（`internal/logger`）与 Agent（`agent/internal/logger`）均基于 `go.uber.org/zap` + `lumberjack` 构建，共享 `internal/pkg/logx` 的编码器与上下文字段容器。
- **启动边界**：仅在 `stx server`（`internal/cmd/api.go`）与 `stx-agent`（`agent/cmd/main.go`）启动时显式调用 `logger.Init(...)`，严禁在 `func init()` 中提前创建日志文件，确保 `stx` CLI 客户端命令不产生本地服务端日志文件。服务端与 Agent 均在 `Init` 时通过 `zap.RedirectStdLog` 兜底接管第三方库标准库输出，并在进程优雅退出时调用 `logger.Sync()`。
- **推荐调用风格**：新代码与修改代码统一使用强类型结构化字段 API：
  ```go
  logger.Info(ctx, "agent registered",
      zap.String("agent_id", agentID),
      zap.Uint("host_id", hostID),
      zap.String("match_by", matchBy),
  )
  ```
  历史代码保留 `DebugF` / `InfoF` / `WarnF` / `ErrorF` 兼容，新逻辑优先用 `Debug` / `Info` / `Warn` / `Error` + `zap.Field`。
- **语言约定**：内部运行日志与 `agent/` 日志统一使用纯英文单行描述，禁止 `中文 / English` 双语拼接。

---

## 输出格式与分流策略

主后端（`config.yaml` 的 `log` 段）与 Agent（`agent/config.yaml` 的 `log` 段）统一采用相同的 `format` 契约：

| `format` | 终端（`stdout`） | 日志文件（`file_path` / `log.file`） | 适用场景 |
| :--- | :--- | :--- | :--- |
| `console`（默认） | 紧凑单行 `key=value`（真实 TTY 自动级别着色） | 紧凑单行 `key=value`（无 ANSI 颜色转义码） | 私有化部署直接 `tail -f`、`grep`、`pm2 logs` 排障 |
| `json` | 单行结构化 JSON | 单行结构化 JSON | 接入 ELK / Loki 等集中式日志采集系统 |

主后端同时支持通过 `log.output` 控制输出目标（`stdout` / `file` / `both`）；Agent 固定通过 `NewTee` 同时输出到终端和 `log.file`。

---

## 上下文传播与链路关联

1. **上下文字段绑定（`WithFields`）**：长链路或异步任务（如节点安装、扩容、升级）入口通过 `ctx = logger.WithFields(ctx, zap.String("install_id", id), zap.Uint("host_id", hostID), ...)` 注入公共维度，下游所有日志自动携带这些字段；调用处传入同名 key 时以调用处字段为准。
2. **TraceID 与 RequestID**：
   - 当 OpenTelemetry 启用且 `SpanContext.IsValid()` 为 `true` 时，自动注入 `trace_id` 与 `span_id`；**未启用 OTel 时严禁输出全零 `00000000...` 占位串**。
   - 未启用 OTel 的 HTTP 请求由 `loggerMiddleware` 提取或生成 `X-Request-ID`，通过 `logger.WithRequestID(ctx, reqID)` 注入 `req_id` 并写回 `c.Request`。
3. **子模块 `*zap.Logger` 注入**：需要 `*zap.Logger` 实例的组件（如 gRPC Server）统一调用 `logger.Named("grpc")`，严禁私自调用 `zap.NewProduction()` / `zap.NewDevelopment()`（会导致绕过文件落盘与日志级别配置）。

---

## 日志级别与防刷屏规则

- **Debug**：高频轮询与内部诊断。
- **Info**：关键业务状态跃迁与写操作（服务启停、Agent 注册/断连、主机绑定、安装开始/步骤切换/完成、配置变更）。
- **Warn**：可恢复异常、客户端 4xx、慢请求（`>= 1s`）、慢 SQL（`>= 200ms`）、心跳超时离线、并发冲突拒绝（如 `ErrInstallationInProgress`）。
- **Error**：服务端 5xx、命令下发/执行失败、关键持久化失败。

### HTTP 请求日志（`loggerMiddleware`）与 Panic 兜底（`recoveryMiddleware`）契约
- `status >= 500`：`Error`
- `400 <= status < 500`：`Warn`
- `latency >= 1s`（非 SSE / WebSocket 流式请求）：`Warn`（`http slow request`）；`Content-Type: text/event-stream`、`Accept: text/event-stream` 与 WebSocket 升级请求豁免慢请求告警，避免长连接正常关闭误报。
- 正常快速的只读请求（`GET` / `HEAD` / `OPTIONS` 且 `status < 400`）：**统一降为 `Debug`**，避免前端轮询刷屏淹没业务日志。
- 写请求（`POST` / `PUT` / `DELETE` / `PATCH` 且 `status < 400`）：`Info`。
- Query 参数中包含 `token`、`access_token`、`refresh_token`、`password`、`secret`、`client_secret`、`code` 时自动脱敏为 `***`。
- **4xx/5xx 错误原因自动提取**：`loggerMiddleware` 通过轻量 `errorBodyCaptureWriter` 包装 `c.Writer`（完整透传 `gin.ResponseWriter`、`http.Flusher`、`http.Hijacker` 等接口，不破坏 SSE / WebSocket）；仅在 `status >= 400` 时缓冲最多 2KB 响应体（2xx/3xx 零分配零缓冲）。当 `status >= 400` 且 `len(c.Errors) == 0` 时，自动从响应 JSON 中提取 `error_msg` / `error` / `message`（非 JSON 则取裁剪后的单行文本，最长 512 字符），写入 `WARN`/`ERROR http request` 日志的 `error` 字段。
- HTTP Panic 由自定义 `recoveryMiddleware` 捕获并通过 `internal/logger` 输出结构化 `Error`（附带 `req_id`、`method`、`path`、`panic`、`stack`；客户端断连 broken pipe 记为 `Warn`），禁止使用绕过统一日志的裸 `gin.Recovery()`。除客户端断连外，响应统一返回本地化 HTTP 500 JSON（`{"error_msg": ...}`），当上下文存在 `req_id` 时在文案中附带 `（请求 ID: xxx）` / ` (request ID: xxx)`，便于前端提示与运维检索日志。

---

## 关键链路埋点要求（注册与安装）

1. **合并碎片日志，单事件高信息量**：同一动作禁止连续拆成多条无上下文碎日志（如 gRPC `Register`、`HandleProcessEventReport` 只输出 1 条完整汇总 `Info`）。
2. **Agent 安装与注册必带字段**：
   - 下发 `install.sh`：记录 `host_id`、`client_ip`、`control_plane_url`、`grpc_addr`、`tls_enabled`。
   - 主机匹配与注册：记录 `agent_id`、`host_id`、`host_name`、`match_by`（`host_id` / `ip` / `hostname` / `auto_created`）、`ip`、`local_ips`、`version`；发生 IP 自动修正时必须记录 `old_ip` 与 `new_ip`。
3. **SeaTunnel 与插件安装必带字段**：
   - 开始安装：通过 `WithFields` 绑定 `install_id`、`host_id`、`cluster_id`、`role`、`version`，首条汇总日志记录 `mode`、`deployment_mode`、`install_dir`、`java_home`、端口、节点地址列表与选中插件。
   - 并发冲突拒绝（`ErrInstallationInProgress`）：必须打印 `Warn` 说明当前占用主机的 `existing_install_id`、`existing_cluster_id`、`existing_step`、`existing_progress` 与 `existing_elapsed`。
   - 步骤推进：轮询期间仅在 `step` 发生切换时记录 `Info`（含 `prev_step`、`prev_step_elapsed`、`step`、`progress`），500ms 常规轮询不打日志；Agent 端同步绑定 `command_id` 并记录每步耗时 `step_elapsed`。

---

## 禁止模式与 CI 门禁

以下规则由 `scripts/check_logging_policy.py`（`make check_logging`）自动检查：

1. **禁止裸建 Zap 实例（`RAW_ZAP_CTOR`）**：非测试代码中（除 `internal/logger/` 与 `agent/internal/logger/` 外）严禁调用 `zap.NewProduction` 或 `zap.NewDevelopment`。
2. **禁止多行日志消息（`MULTILINE_LOG_MSG`）**：严禁在 `logger.*` 调用的消息/格式字符串字面量中拼接 `\n` 换行符，所有扩展信息一律拆分为结构化 `zap.Field`。
3. **禁止新增标准库裸日志（`STDLIB_LOG_CALL`）**：业务代码中严禁新增 `log.Print*` / `log.Fatal*` / `log.Panic*`；历史遗留文件受 `scripts/logging_baseline.json` 棘轮约束，只减不增。
4. **严禁记录敏感信息**：密码、私钥、Token、Session Secret 及含凭据的请求/响应体严禁写入任何级别日志。
