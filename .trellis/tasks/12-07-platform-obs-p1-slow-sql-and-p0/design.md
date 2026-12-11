# 技术设计：阶段 1（慢 SQL 全链路可见、SQLite 读池与 P0 修复）

## 1. DB 观测与慢 SQL 环形缓冲

### 1.1 `internal/db/gorm_logger.go`

- 扩展 `QueryObserver` 或新增结构化回调 `QueryEvent`：
  ```go
  type QueryEvent struct {
      Elapsed      time.Duration
      Err          error
      Slow         bool
      Rows         int64
      Op           string
      SQL          string
      RequestID    string
      Timestamp    time.Time
  }
  ```
- 仅在 `Slow || isErr` 时调用 `fc()` 并经 `sanitizeSQLForLog` 脱敏，避免正常快 SQL 产生字符串格式化与正则开销；快 SQL 仅按需提取极轻量 `Op` 或由 GORM 回调/语句首词识别（需基准验证零分配/低开销）。
- 修复日志分支：当 `isErr` 命中时，附加 `zap.Bool("slow", isSlow)`，确保慢且失败的 SQL 可被日志检索命中。

### 1.2 进程内慢 SQL 环形缓冲

- 在 `internal/pkg/selfmetrics` 新增线程安全定长环形缓冲 `SlowSQLRing`（默认容量 `100`，`sync.Mutex` 保护，覆盖最旧记录）：
  - 字段：`Timestamp`、`ElapsedMs`、`Rows`、`Op`、`SQL`（已脱敏、截断 ≤ 1024 字符）、`Error`（可选，脱敏截断）、`RequestID`。
  - 提供 `RecentSlowSQL(limit int) []SlowSQLRecord`（按时间倒序返回副本）。
- 直方图桶扩展：`dbDurationBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.5, 1, 2.5, 5, 10, 30}`。

### 1.3 SQLite 读写双池指标

- 在 `internal/db` 提供辅助函数 `DBStatsTargets(database *gorm.DB) []NamedSQLDB`：
  - 若 `ConnPool` 实现 `ReadDB() *sql.DB`（即 `sqliteSplitConnPool`）且 `readDB != nil`：
    - 返回 `writeDB`（`db_name="stx"` 保持旧查询兼容，或同时暴露 `stx_write` / `stx_read`；推荐 `stx_write` + `stx_read` 并在 `platform_snapshot.go` 按 `db_name=~"stx|stx_write|stx_read"` 聚合与分池展示）。
  - MySQL / PostgreSQL 单池模式：保持 `db_name="stx"`。
- `internal/router/router.go` 遍历 `db.DBStatsTargets(globalDB)` 注册 `promcollectors.NewDBStatsCollector`。

## 2. 快照接口与 Top 慢路由

- 扩展 `PlatformServerSnapshot`（`internal/apps/monitoring/platform_snapshot.go`）：
  - 新增：`DBP95Seconds`、`DBSlowQueries1h`、`DBErrors1h`、`DBWaitDurationRate`、`DBSlowThresholdMs`、`DBPools`（读写池明细列表，单池模式下 1 项，SQLite 双池 2 项）。
  - `PlatformSnapshot` 新增：`RecentSlowSQL []SlowSQLRecord`（默认最多返回 20 条）、`SlowRoutes []PlatformRouteStat`（按 `histogram_quantile(0.95, ...)` Top 5 慢路由）。
  - `PlatformTrends` 可选补充 `DBP95Seconds` 或 `DBSlowQueriesRate` 趋势。
- 权限注意：`/api/v1/monitoring/platform` 已在 `monitoringRouter`（需 `auth.LoginRequired()`）；若普通用户不应查看脱敏 SQL 文本，可仅对管理员填充 `RecentSlowSQL` 或确认当前平台页的访问角色契约。

## 3. 中间件顺序与健康探针

### 3.1 Panic 500 计数修复

- `internal/router/router.go` 调整中间件链顺序：
  `otelgin` → `self.GinMiddleware()` → `loggerMiddleware()` → `recoveryMiddleware()` → `localeMiddleware()`。
- `recoveryMiddleware()` 在捕获非 broken-pipe panic 时调用 `self.RecordHTTPPanic()`（对应 `stx_server_http_panics_total`），写回 500 后正常返回到外层 `loggerMiddleware()` 和 `self.GinMiddleware()`，自动完成 5xx 指标与错误日志记录。

### 3.2 就绪探针 `/api/v1/health/ready`

- `internal/apps/health/routers.go` 保持 `GET /api/v1/health` 恒返 200（存活探针）。
- 新增 `GET /api/v1/health/ready`：
  - 使用 2s 超时 context 执行 `sqlDB.PingContext`（SQLite 双池时同时探测 `writeDB` 与 `readDB`）。
  - 检查 `observability.enabled` 时 `embedts.Ready()` 状态（作为 degraded 信息而非强阻断，或按部署契约明确）。
  - DB 不可用返回 `503 Service Unavailable`，响应体包含各组件状态（`db: ok/failed`、`tsdb: ready/disabled/unavailable`）。

## 4. 前端与 CLI 契约

- 前端 `frontend/components/common/dashboard/PlatformTab.tsx`：
  - 控制面 `PanelList` 补充：DB P95、慢 SQL（1h）、DB 错误（1h）、读写连接池（SQLite 显示读/写双行，MySQL/PG 显示单行）与等锁耗时。
  - 新增可折叠/按需披露区块：「慢 SQL 与慢接口」（默认无慢 SQL 时收敛为单行"近 1 小时无慢 SQL"，有记录时展示脱敏 SQL、耗时、行数、时间与 `request_id`，遵循 `ui-conventions.md` 与 `TruncatedText`/`ExpandableTextPanel`）。
- CLI：`stx monitoring platform` 同步展示上述新增字段，补充 `stx health ready`（如已有 `health` 子命令则同步）。
