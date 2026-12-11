# 平台自监控增强：慢 SQL 全链路可观测、控制面告警恢复与性能治理

## 背景

STX 在 `11-18-platform-self-monitoring` 中搭建了进程内自监控骨架（`selfmetrics` + `embedts` 自抓取 + `GET /api/v1/monitoring/platform` + 控制台「平台」页签），但在全链路代码审查后发现存在明显的监控盲区与结构性退化：

1. **慢 SQL 监控"只写不读"且缺少定位能力**
   - `internal/db/gorm_logger.go` 已将 `stx_server_db_query_duration_seconds`、`stx_server_db_slow_queries_total`、`stx_server_db_errors_total` 写入内嵌 TSDB，但 `PlatformServerSnapshot`、`PlatformTrends`、前端 `PlatformTab`、CLI 与告警规则全部未消费这 3 个指标。
   - 指标无任何标签（无操作类型/表/读写池），也无进程内慢 SQL 摘要缓冲，排查只能登机 grep `./logs/stx.log`；且既慢又报错的 SQL（如 SQLite `busy_timeout` 后报 `SQLITE_BUSY`）在日志中只进错误分支不打慢 SQL 标记。
   - SQLite 读写分离后，`sqliteSplitConnPool.GetDBConn()` 仅返回 `writeDB`（`MaxOpenConns=1`），`NewDBStatsCollector` 对承载全部 `SELECT` 的 `readDB`（最多 16 连接）完全失明；同时未展示 `go_sql_wait_duration_seconds_total`，直方图桶上界仅 5s（低于 10s `busy_timeout` / 30s IO 超时），`database.slow_threshold_ms` 也未写入 `config.example.yaml`。
2. **P0 可靠性缺口**
   - `alert_rule_catalog_v1` 迁移后，`MetricEvaluator.buildManagedRuleGroups` 仅加载 `clusterRuleCatalog`，原有 5 条 `platform_health` 平台自监控模板已停止评估，平台监控退化为"纯看图、无告警"。
   - `recoveryMiddleware()` 注册在 `self.GinMiddleware()` 与 `loggerMiddleware()` 外层，handler panic 产生的 500 响应漏计入 `stx_server_http_requests_total{code="5xx"}` 且不走访问日志。
   - `GET /api/v1/health` 恒返回 `200 OK {}`，不探测数据库连通性或核心依赖，外部探活无法发现 DB 死锁或控制面假死。
3. **P1/P2 观测维度与性能缺口**
   - gRPC `StreamServerInterceptor` 把长连接流（`CommandStream` / `LogStream`）总存活时长写入 10s 上界的延迟直方图，污染延迟指标；且 gRPC 指标未展示。
   - Sync 对账器、告警投递队列（容量 1024）、retention 清理、`stx-java-proxy` 无自指标；`MetricEvaluator` 的 `rules.Manager` 使用了临时丢弃的 `prometheus.NewRegistry()`。
   - Server CPU/GC/FD/Top 慢路由、TSDB `head_bytes`/`size_retentions`/`oldest_sample`、Agent `heartbeat_failures_total`/`heap_inuse_bytes` 未透出。
   - `GetPlatformSnapshot()` 串行执行 23 条 PromQL + 全表 hosts 查询；`GetStorageStatus()` 为读 2 个 counter 两次全量 `registry.Gather()`；`SelfScrapeOnce` 排在外部目标抓取之后易被拖慢。
   - `internal/otel_trace/trace_provider.go` 未透传 `config.Config.Telemetry.Endpoint`，导致配置文件端点不生效。

## 任务拆分与子任务地图

本父任务统筹源需求、跨阶段契约与最终集成验收，具体交付拆分为 3 个可独立验证、独立合入的子任务：

| 顺序 | 子任务目录 | 目标 | 依赖 |
| --- | --- | --- | --- |
| 1 | `12-07-platform-obs-p1-slow-sql-and-p0` | 慢 SQL 全链路可见（指标 + 进程内环形缓冲 + 前端/CLI）、SQLite 读写池分别采集、Panic 500 补计、健康检查就绪探针 | 无 |
| 2 | `12-07-platform-obs-p2-alerts-and-subsystems` | 恢复平台自监控告警并新增 DB/慢 SQL/队列告警、拆分 gRPC Unary/Stream、接入 `rules.Manager` 指标、补齐控制面核心后台子系统指标与 Agent/TSDB/Server 缺失字段 | 依赖阶段 1 的 DB/慢 SQL 指标与快照结构 |
| 3 | `12-07-platform-obs-p3-perf-and-telemetry` | `GetPlatformSnapshot` 并发查询与单次 `Gather`、`SelfScrapeOnce` 与外部目标抓取解耦、修复 OTel `telemetry.endpoint` 透传 | 建议在阶段 1/2 后执行，也可独立合入 |

## 非目标

- **不开放无鉴权的 `/metrics` 端点**（延续 #146 与 `11-18-platform-self-monitoring` 的安全决策；若未来接入企业外部 Prometheus，另案设计带管理员/Token 鉴权的导出或 `remote_write`）。
- 不改造多实例 HA 控制面聚合视角。
- 不替换内嵌 `embedts` 引擎，不做面向任意用户的自由 PromQL 查询框。

## 跨子任务验收标准

- **AC-P1**：在本地触发慢 SQL（> `slow_threshold_ms`）后，能在 `GET /api/v1/monitoring/platform`、`stx monitoring platform` 与前端「平台」页签看到慢 SQL 计数/速率、DB 查询 P95、错误数、SQLite 读写双池连接/等锁耗时，以及脱敏后的最近慢 SQL 明细；Panic 500 正确计入 5xx 指标；`/api/v1/health/ready`（或就绪检查）在 DB 不可用时返回 503。
- **AC-P2**：平台自监控告警（含慢 SQL 突增、DB 错误/等锁、Server 内存/5xx、TSDB compaction/容量截断、Agent 内存/版本不一致/心跳失败）真正进入 `MetricEvaluator` 评估并可触发通知；gRPC 长流不再污染延迟直方图；Sync 对账器、告警投递队列与规则评估器自身指标可在 TSDB 中查询并汇总展示。
- **AC-P3**：`GetPlatformSnapshot` 并发查询耗时显著降低，`GetStorageStatus` 单次调用仅触发一次 `Gather()`，慢外部目标不阻塞 `SelfScrapeOnce`；配置 `telemetry.endpoint` 后 OTLP exporter 实际连接到配置地址。
- **AC-Quality**：各子任务合入前满足 `go test ./...`、`(cd agent && go test ./...)`、`cd frontend && pnpm exec tsc --noEmit && pnpm test && pnpm lint`、`scripts/check_no_plain_comments.py`，并同步更新 `.trellis/spec/backend/platform-self-monitoring.md` 与 CLI 能力。
