# 阶段 1：慢 SQL 全链路可见、SQLite 读池监控与 P0 缺陷修复

> 父任务：`12-07-platform-self-monitoring-v2` · 依赖：无

## 背景

目前 STX 已在 `internal/db/gorm_logger.go` 采集了 `stx_server_db_query_duration_seconds`、`stx_server_db_slow_queries_total`、`stx_server_db_errors_total`，但它们完全没有进入 `PlatformSnapshot`、前端「平台」页签与 CLI；同时存在 SQLite 读连接池未采集、慢且报错的 SQL 漏打慢标记、Panic 500 漏计、`/api/v1/health` 恒绿等 P0 缺陷。

## 需求

1. **慢 SQL 指标全链路可见**
   - `selfmetrics` 扩展 DB 直方图桶上界至 `30s`（覆盖 SQLite 10s `busy_timeout` 与 MySQL/PG 30s IO 超时），为 DB 查询指标补充低基数 `op`（`select`/`insert`/`update`/`delete`/`tx`/`other`）维度（或保持兼容聚合）。
   - `PlatformServerSnapshot` 与 `PlatformTrends` 接入：DB 查询 P95 延迟、慢 SQL 计数（最近 1h 增量 + 当前阈值 `slow_threshold_ms`）、DB 错误数（最近 1h 增量）、DB 等锁耗时速率（`go_sql_wait_duration_seconds_total`）。
   - `gorm_logger.go` 修复 `isErr` 遮蔽 `isSlow` 的问题：既慢又报错时在错误日志中同时携带 `slow=true`，且不漏报慢 SQL 计数与明细。
   - 在 `config.example.yaml` 补齐 `database.slow_threshold_ms` 配置项与默认说明（默认 200ms）。
2. **进程内慢 SQL 明细缓冲与 Top 慢路由**
   - 新增进程内有界环形缓冲（默认 100 条），记录最近慢 SQL 脱敏摘要（时间、耗时 ms、影响行数、操作类型、脱敏 SQL、错误摘要、`request_id`），支持在 `GET /api/v1/monitoring/platform`（或独立受鉴权子端点）与 `stx monitoring platform` 查阅。
   - 平台快照补充最近 5m 的 HTTP Top-N 慢路由（基于已有 `stx_server_http_request_duration_seconds_bucket` 按 `method, route` 计算 P95）与 Top-N 5xx 路由。
3. **SQLite 读写双池连接池监控**
   - 当数据库为 SQLite 读写分离模式（`sqliteSplitConnPool`）时，分别注册 `writeDB`（`db_name="stx_write"` 或保留 `stx` 兼容）与 `readDB`（`db_name="stx_read"`）的 `DBStatsCollector`，并在 `PlatformServerSnapshot` 与前端平台页清晰呈现读写池占用与等待。
4. **P0 中间件与探活修复**
   - 修复 `internal/router/router.go` 中 `recoveryMiddleware()` 与 `self.GinMiddleware()` / `loggerMiddleware()` 的顺序问题，并新增 `stx_server_http_panics_total` 计数，确保 panic 500 不再漏计。
   - 保留 `GET /api/v1/health` 轻量存活语义，新增 `GET /api/v1/health/ready` 就绪探针（探测 DB `PingContext` 及核心组件状态；不可用时返回 503 并附降级明细），CLI 同步。
5. **前端「平台」页签与 CLI 同步**
   - 前端 `PlatformTab.tsx` 遵循 `.trellis/spec/frontend/ui-conventions.md`（收敛复杂度、渐进式披露、零塌陷）：在控制面信号格补齐慢 SQL / DB P95 / DB 错误 / 读写连接池，慢 SQL 明细与 Top 慢路由按需展开或以轻量表格展示。
   - `stx monitoring platform` 同步输出 DB/慢 SQL 摘要与 `--slow-sql`（或 `--json`）明细。

## 非目标

- 本阶段不恢复平台告警评估（留给阶段 2）。
- 本阶段不改动 `GetPlatformSnapshot` 并发调度与 `embedts` 抓取解耦（留给阶段 3）。
- 不把原始 SQL 文本或参数写入 Prometheus 标签。

## 验收标准

- **AC1**：构造一条耗时 > `slow_threshold_ms` 的 SQL 后，`GET /api/v1/monitoring/platform` 返回 `db_slow_queries_1h >= 1`、`db_p95_seconds > 0` 以及脱敏后的慢 SQL 明细条目；`stx monitoring platform` 可看到同等数据。
- **AC2**：既慢又报错的 SQL 同时记录 `slow=true` 与错误日志，并递增 `db_slow_queries_total` 和 `db_errors_total`（单测锁定）。
- **AC3**：SQLite 模式下 TSDB 可查到读池与写池各自的 `go_sql_open_connections` / `go_sql_in_use_connections` / `go_sql_wait_duration_seconds_total`，前端正确展示读写池状态。
- **AC4**：触发路由 handler panic 后，`stx_server_http_requests_total{code="5xx"}` 与 `stx_server_http_panics_total` 均递增（单测锁定）。
- **AC5**：`GET /api/v1/health/ready` 在 DB 正常时返回 200，在 DB 关闭/异常时返回 503（单测锁定）。
- **AC6**：前端 `PlatformTab.test.tsx`、`pnpm exec tsc --noEmit`、`pnpm test`、`pnpm lint`、`go test ./...` 全部通过；无新增普通代码注释。
