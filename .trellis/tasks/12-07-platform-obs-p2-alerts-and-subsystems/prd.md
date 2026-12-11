# 阶段 2：恢复平台自监控告警与控制面后台子系统观测

> 父任务：`12-07-platform-self-monitoring-v2` · 依赖：`12-07-platform-obs-p1-slow-sql-and-p0`

## 背景

1. `alert_rule_catalog_v1` 迁移后，`MetricEvaluator.buildManagedRuleGroups` 仅加载 `clusterRuleCatalog`（SeaTunnel 集群规则），原有 5 条平台健康告警（Server 内存、HTTP 5xx、TSDB compaction、Agent 内存、Agent 版本不一致）已不再被评估，平台自监控处于"无告警"状态。
2. gRPC `StreamServerInterceptor` 将长连接流（`CommandStream` / `LogStream`）总存活时长写入 10s 上界的延迟直方图，导致 gRPC 延迟失真；`MetricEvaluator` 内部 `rules.Manager` 使用了临时丢弃的 `prometheus.NewRegistry()`；Sync 作业对账器、告警投递队列（容量 1024）、retention 清理、`stx-java-proxy` 缺乏自监控指标。
3. Server CPU / GC / FD 占比、TSDB `head_bytes` / `size_retentions_total` / `oldest_sample`、Agent `heartbeat_failures_total` / `heap_inuse_bytes` 已采集或可采集但未透出到快照与页面。

## 需求

1. **恢复并扩展平台自监控告警规则**
   - 在 `MetricEvaluator` 中引入独立的平台规则组（不混入 `job="seatunnel_engine_http"`，不污染 SeaTunnel 集群规则目录），支持开关、阈值覆写与现有默认通知渠道投递。
   - 首批规则覆盖：
     - 既有 5 条恢复：`stx_server_memory_high`、`stx_server_http_5xx_ratio_high`、`stx_tsdb_compaction_failed`、`stx_agent_memory_high`、`stx_agent_version_mismatch`；
     - 新增核心规则：`stx_server_db_slow_queries_high`（慢 SQL 速率/窗口数突增）、`stx_server_db_errors_high`、`stx_server_db_wait_high`、`stx_tsdb_size_retention_triggered`、`stx_agent_heartbeat_failures_high`。
2. **修复 gRPC 指标口径**
   - `selfmetrics.go` 区分 Unary 与 Stream：
     - Unary 继续计入 `stx_server_grpc_requests_total` 与 `stx_server_grpc_request_duration_seconds`；
     - Stream 改为 `stx_server_grpc_streams_active{method}`（Gauge）与 `stx_server_grpc_streams_closed_total{method,code}`（Counter），不再污染请求延迟直方图。
3. **接入规则评估器与核心后台子系统指标**
   - 将 `MetricEvaluator` 中 `rules.Manager` 的 `Registerer` 接入 `embedts`（而非临时 `prometheus.NewRegistry()`），使规则评估耗时、失败次数、漏评次数可观测。
   - 补齐控制面核心后台任务低基数自指标：
     - Sync 对账器：`stx_server_reconciler_round_duration_seconds`、`stx_server_reconciler_errors_total`、`stx_server_reconciler_backoff_clusters`；
     - 告警投递缝：`stx_server_alert_dispatch_dropped_total`、`stx_server_alert_dispatch_queue_len`、`stx_server_alert_delivery_total{channel_type,result}`；
     - `stx-java-proxy`（启用时）：存活状态与探活延迟。
4. **补齐 Server / TSDB / Agent 缺失展示字段**
   - `PlatformServerSnapshot` 补充：Server CPU 使用率、GC P95/总停顿速率、FD 占用（`open/max`）、TSDB `head_bytes` / `size_retentions` / `oldest_sample_ms`、gRPC 活跃流与错误率、对账器与告警队列摘要。
   - `PlatformAgentSnapshot` 补充：`heartbeat_failures_1h`、`heap_inuse_bytes`。
   - 前端 `PlatformTab.tsx` 与 `stx monitoring platform` CLI 同步展示，遵循渐进式披露不堆砌信息。

## 非目标

- 不改动 SeaTunnel 集群规则（21 条）与作业告警策略的既有语义。
- 不在本阶段优化快照查询并发与自抓取解耦（留给阶段 3）。

## 验收标准

- **AC1**：平台告警规则组进入 `MetricEvaluator` 实际评估，单测验证在注入触发样本（如慢 SQL 计数超阈值或 5xx 比例超阈值）后能产出 firing 告警并通过投递缝记录实例。
- **AC2**：长连接 gRPC `CommandStream` 保持打开并关闭后，不再向 `stx_server_grpc_request_duration_seconds` 写入小时级样本，`stx_server_grpc_streams_active` 正确增减（单测锁定）。
- **AC3**：`embedts` 中可查到 `prometheus_rule_evaluation_failures_total`、`stx_server_reconciler_*`、`stx_server_alert_dispatch_*` 指标。
- **AC4**：`GET /api/v1/monitoring/platform`、`stx monitoring platform` 与前端「平台」页签展示新增的 Server/TSDB/Agent 字段，旧版 Agent 缺失字段仍安全渲染 `-`。
- **AC5**：全量后端/Agent/前端测试与 lint 通过，spec 同步更新。
