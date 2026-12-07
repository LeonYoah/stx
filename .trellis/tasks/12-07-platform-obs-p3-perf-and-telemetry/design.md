# 技术设计：阶段 3（快照查询性能优化、自抓取解耦与 OTel 修复）

## 1. `GetPlatformSnapshot` 并发化与 `singleflight`

- 在 `internal/apps/monitoring/platform_snapshot.go`：
  - 引入标准/已有并发控制（`golang.org/x/sync/errgroup` 已在仓库依赖中，如 `embedts/scraper.go`），对 `platformServerSnapshot`、`platformAgentSnapshots`、`platformTrends` 内部独立的 PromQL 查询设置并发上限（如 `8`），每个子查询写入独立局部变量/预分配槽位，避免共享 map 竞争。
  - 在 `monitoring.Service` 中加入 `platformSnapCache`（互斥锁 + 3s TTL + `singleflight.Group` 合并并发回源），多标签同时刷新平台页时只执行一轮 TSDB 查询。

## 2. `GetStorageStatus()` 单次 `Gather()`

- `internal/pkg/embedts/self_metrics.go`：
  - 将 `GetStorageStatus()` 中连续两次 `registryCounterValue` 替换为一次 `mfs, err := inst.registry.Gather()`，复用 `sumCounterFamilies(mfs, ...)` 分别读取 `prometheus_tsdb_compactions_failed_total` 与 `prometheus_tsdb_size_retentions_total`。

## 3. `SelfScrapeOnce` 与外部抓取解耦

- `internal/pkg/embedts/scraper.go`：
  - 方案：在 `scrapeRound` 中并发启动 `SelfScrapeOnce` 与 `scrapeTargets`（或为 `SelfScrapeOnce` 建立独立 ticker goroutine 随 `scrapeCtx` 一起退出），推荐独立 ticker goroutine，因为即使某轮 `scrapeTargets` 因多目标超时耗时接近或超过 `Interval`，自指标仍能严格按 `Interval` 写入不缺点。
  - 注意 `SelfScrapeOnce` 已有独立的 `selfMu` 与 `selfTs` 水位线，天然与 `scraper.ts` 隔离，并发写入 Prometheus TSDB `Appender` 是线程安全的。

## 4. OTel `telemetry.endpoint` 修复

- `internal/otel_trace/trace_provider.go`：
  - 读取 `strings.TrimSpace(config.Config.Telemetry.Endpoint)`：
    - 若非空，且未设置 `OTEL_EXPORTER_OTLP_ENDPOINT`（或配置显式优先），构造 `otlptracegrpc.WithEndpoint(endpoint)`；
    - 兼容 `http://` / `https://` 前缀（自动识别是否传入 `WithEndpointURL` 或 `WithInsecure()`），避免 `localhost:4317` 在无 TLS 的本地 collector 上握手失败。
  - 提供纯函数 `buildOTLPExporterOptions(cfg config.TelemetryConfig) []otlptracegrpc.Option` 便于单测直接覆盖。
