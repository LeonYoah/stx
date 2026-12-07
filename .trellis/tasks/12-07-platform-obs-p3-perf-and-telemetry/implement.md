# 执行计划：阶段 3（快照查询性能优化、自抓取解耦与 OTel 修复）

## 实施清单

- [ ] **1. `GetStorageStatus` 单次 `Gather`**
  - 修改 `internal/pkg/embedts/self_metrics.go` 合并重复 `Gather()`，补充单测验证。
- [ ] **2. `SelfScrapeOnce` 独立节拍解耦**
  - 修改 `internal/pkg/embedts/scraper.go` 将自抓取拆至独立循环（与 `stopScraper` 同步等待退出，防止 `Close` 竞态）。
  - 补充 `scraper_test.go` 验证慢目标不阻塞自抓取、且 `Close` 后无残留 goroutine 写入。
- [ ] **3. `GetPlatformSnapshot` 并发化与短 TTL 合并**
  - 修改 `internal/apps/monitoring/platform_snapshot.go` 并发执行子查询并加入 3s 缓存/并发合并。
  - 补充 `platform_snapshot_test.go`（含并发 `-race` 测试）。
- [ ] **4. OTel `telemetry.endpoint` 透传修复**
  - 修改 `internal/otel_trace/trace_provider.go` 正确应用 `config.Config.Telemetry.Endpoint`，新增 `trace_provider_test.go`。
- [ ] **5. 规范核对与验证**
  - 检查 `.trellis/spec/backend/platform-self-monitoring.md` 是否需补充并发/抓取契约。

## 验证命令

```bash
go test -race ./internal/pkg/embedts/... ./internal/apps/monitoring/... ./internal/otel_trace/...
go test ./...
python3 scripts/check_no_plain_comments.py
```

## 回滚点

- 全部改动均为内部实现优化，不改变外部 API 协议与存储结构，可独立回滚。
