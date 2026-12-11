# 技术设计：阶段 2（平台告警恢复与后台子系统观测）

## 1. 平台自监控告警规则组

### 1.1 架构选择

- 在 `internal/apps/monitoring/metric_evaluator.go` 中为 `rules.Manager.Update` 增加独立源 `platformMetricRulesSource = "stx-platform-rules"`（规则组名 `stx-platform-self-monitoring`），与 `managedMetricRulesSource`（SeaTunnel 集群规则）彻底隔离。
- 每条平台规则定义在 `platformRuleCatalog`（结构精简复用 `ThresholdSpec` / `DefaultEnabled` / `DefaultFor` / `Severity` / `Expr`）：
  - 默认全部带 `labels: {managed_by: "stx", scope: "platform", rule_key: "<key>", severity: "<sev>"}`；
  - 严禁带 `job="seatunnel_engine_http"` 或 `cluster_id` 伪标签；
  - 告警进入统一投递缝时，按 `scope="platform"` 归类 `AlertSourceTypePlatformHealth`，复用默认通知渠道与冷却/去重机制。
- 配置与控制入口：评估是否复用既有规则覆写表（以 `cluster_id = 0` + `rule_key` 存储开关与阈值），并在告警规则配置接口与 CLI 同步开放平台规则的查看/启停/调阈。

### 1.2 规则清单

| `rule_key` | 默认级别 | 默认 `for` | PromQL 核心逻辑 |
| --- | --- | --- | --- |
| `stx_server_memory_high` | warning | 5m | `process_resident_memory_bytes{job="stx_embedded"} > <bytes>` |
| `stx_server_http_5xx_ratio_high` | critical | 5m | `5xx rate / total rate > 0.05`（且总请求率 > 0.1/s 防低流量误报） |
| `stx_server_db_slow_queries_high` | warning | 5m | `increase(stx_server_db_slow_queries_total{job="stx_embedded"}[5m]) > <count>` |
| `stx_server_db_errors_high` | critical | 2m | `increase(stx_server_db_errors_total{job="stx_embedded"}[5m]) > 0` |
| `stx_server_db_wait_high` | warning | 5m | `rate(go_sql_wait_duration_seconds_total{job="stx_embedded"}[5m]) > <ratio>` |
| `stx_tsdb_compaction_failed` | critical | 0m | `increase(prometheus_tsdb_compactions_failed_total{job="stx_embedded"}[1h]) > 0` |
| `stx_tsdb_size_retention_triggered` | warning | 0m | `increase(prometheus_tsdb_size_retentions_total{job="stx_embedded"}[1h]) > 0` |
| `stx_agent_memory_high` | warning | 10m | `max by (host_id, host_name) (stx_agent_process_resident_memory_bytes) > <bytes>` |
| `stx_agent_version_mismatch` | warning | 30m | `max by (host_id, host_name, version) (stx_agent_build_info{version!="<ver>"}) == 1` |
| `stx_agent_heartbeat_failures_high` | warning | 5m | `increase(stx_agent_heartbeat_failures_total[15m]) > <count>` |

## 2. gRPC 指标拆分

- `internal/pkg/selfmetrics/selfmetrics.go`：
  - `UnaryServerInterceptor` 保持写入 `stx_server_grpc_requests_total{method,code}` 与 `stx_server_grpc_request_duration_seconds{method}`。
  - `StreamServerInterceptor` 改为维护 `stx_server_grpc_streams_active{method}`（进入 `+1`，退出 `defer -1`）与 `stx_server_grpc_streams_closed_total{method,code}`，彻底移出 `grpcDuration`。

## 3. 规则评估器与后台子系统埋点

- **规则评估器**：`embedts` 暴露 `Registerer() prometheus.Registerer`（或 `MetricEvaluator` 将其 `rules.Manager` 注册器通过 `embedts.RegisterSelfCollectors` 挂入自抓取 registry；需防重名冲突，可用 `prometheus.WrapRegistererWithPrefix` 或共享内嵌 registry）。
- **Sync 对账器**：在 `internal/apps/sync` 对账轮次入口注入可选回调或直接调用 `selfmetrics` 轻量接口，记录单轮耗时、错误数、当前退避中的集群数。
- **告警投递队列**：在 `metric_evaluator.go` 缓冲通道满丢弃处递增 `stx_server_alert_dispatch_dropped_total`，并用 `GaugeFunc` 暴露 `len(dispatchCh)`；在 `notification_delivery_service.go` 投递结果处递增 `stx_server_alert_delivery_total{channel_type,result}`。

## 4. 快照与前端扩展

- `PlatformServerSnapshot` 新增：`CPURatio`、`FDUsageRatio`（`open_fds / max_fds`）、`GCPauseSecondsRate`、`GRPCActiveStreams`、`AlertDispatchDropped1h`、`ReconcilerErrors1h`；`PlatformTSDBSnapshot` 新增 `HeadBytes`、`SizeRetentions`、`OldestSampleMs`。
- `PlatformAgentSnapshot` 新增 `HeapInuseBytes *float64`、`HeartbeatFailures1h *float64`。
- 前端 `PlatformTab.tsx` 保持布局克制：将高频核心指标放入现有卡片，次级指标收进控制面/存储面板行项或折叠区。
