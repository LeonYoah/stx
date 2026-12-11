# 阶段 3：快照查询性能优化、自抓取解耦与 OTel 链路修复

> 父任务：`12-07-platform-self-monitoring-v2` · 依赖：建议在阶段 1/2 后执行（也可独立合入）

## 背景

1. `GetPlatformSnapshot()` 目前串行执行 23 条以上 PromQL 查询（阶段 1/2 扩充后会更多）以及 1 次全表 hosts 查询；前端每 30s 轮询一次，在多浏览器标签同时打开时会放大内嵌 TSDB 查询压力。
2. `embedts.GetStorageStatus()` 为读取 `prometheus_tsdb_compactions_failed_total` 与 `prometheus_tsdb_size_retentions_total` 两个 counter，连续调用了两次全量 `inst.registry.Gather()`。
3. `embedts/scraper.go` 中 `SelfScrapeOnce` 串行排在 `scrapeTargets` 之后；当外部 SeaTunnel 节点网络抖动或慢响应拖满单轮 10s 超时时，STX 自身监控样本也会被迫延迟或错拍。
4. `internal/otel_trace/trace_provider.go` 调用 `otlptracegrpc.New(context.Background())` 时未传入 `config.Config.Telemetry.Endpoint`，导致 `config.yaml` 中配置的 OTLP 地址实际被静默忽略（仅 `OTEL_EXPORTER_OTLP_ENDPOINT` 环境变量生效）。

## 需求

1. **快照接口并发查询与轻缓存**
   - `GetPlatformSnapshot()` 将相互独立的 instant / range PromQL 查询与 `hosts` 查询并发化（使用有界并发如 `errgroup.SetLimit(8)`，单条查询失败仍独立降级）。
   - 为 `GetPlatformSnapshot()` 增加极短 TTL（如 3~5s）的 `singleflight` / 内存快照合并，避免多页面并发轮询重复打击内嵌 TSDB。
2. **`GetStorageStatus()` 单次 `Gather()`**
   - 合并 `internal/pkg/embedts/self_metrics.go` 中的两次 `registryCounterValue` 调用为一次 `inst.registry.Gather()` 后统一提取多个指标值。
3. **自抓取与外部目标抓取解耦**
   - `SelfScrapeOnce` 与 `scrapeTargets` 解耦（独立 goroutine 节拍或在单轮内并发执行，互不阻塞），保证外部 SeaTunnel 目标超时不影响 STX 自监控时间线连续性。
4. **修复 OTel `telemetry.endpoint` 透传**
   - `internal/otel_trace/trace_provider.go` 当 `config.Config.Telemetry.Endpoint` 非空时显式传入 `otlptracegrpc.WithEndpoint(...)`（以及按需支持 insecure/TLS 配置，默认保持与 `config.example.yaml` 兼容），并补充单测验证配置生效。

## 非目标

- 不引入外部缓存（Redis 等），全部保持进程内零依赖实现。
- 不开放无鉴权的 `/metrics` 端点（维持 #146 安全边界）。

## 验收标准

- **AC1**：`GetPlatformSnapshot()` 并发执行且在多并发请求下通过 `singleflight` 合并查询；单测验证单条查询失败不影响其余字段且并发安全（`-race` 通过）。
- **AC2**：`GetStorageStatus()` 每次调用仅执行 1 次 `Gather()`，返回 `CompactionsFailed` 与 `SizeRetentions` 数值与原行为一致。
- **AC3**：模拟一个耗时 2s 的慢 SeaTunnel scrape target 时，`SelfScrapeOnce` 仍按 `scrape_interval` 准时写入样本，不被慢目标阻塞（单测锁定）。
- **AC4**：配置 `telemetry.endpoint` 后，OTLP exporter 实际使用该地址（单测锁定）。
- **AC5**：`go test -race ./internal/pkg/embedts/... ./internal/apps/monitoring/... ./internal/otel_trace/...` 与全量测试通过。
