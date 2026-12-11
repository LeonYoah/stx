# 执行计划：平台自监控增强（v2 父任务）

本父任务不直接作为代码实现目标，按以下顺序逐个启动、实现、验收并归档子任务：

## 执行顺序

1. **阶段 1**：`12-07-platform-obs-p1-slow-sql-and-p0`
   - 启动命令：`python3 ./.trellis/scripts/task.py start 12-07-platform-obs-p1-slow-sql-and-p0`
   - 交付：慢 SQL 指标与明细缓冲、SQLite 读写池监控、Panic 500 补计、`/api/v1/health/ready`、前端平台页与 CLI 同步。
2. **阶段 2**：`12-07-platform-obs-p2-alerts-and-subsystems`
   - 启动命令：`python3 ./.trellis/scripts/task.py start 12-07-platform-obs-p2-alerts-and-subsystems`
   - 交付：平台自监控告警规则恢复与扩展、gRPC Stream/Unary 拆分、`rules.Manager` 自指标注册、核心后台子系统与缺失字段补齐。
3. **阶段 3**：`12-07-platform-obs-p3-perf-and-telemetry`
   - 启动命令：`python3 ./.trellis/scripts/task.py start 12-07-platform-obs-p3-perf-and-telemetry`
   - 交付：`GetPlatformSnapshot` 并发化、`GetStorageStatus` 单次 `Gather`、`SelfScrapeOnce` 解耦、OTel `telemetry.endpoint` 修复。

## 最终集成检查（全部子任务完成后）

- [ ] 核对 `.trellis/spec/backend/platform-self-monitoring.md` 与实际指标、接口、告警规则完全一致。
- [ ] 全量验证：`go test ./...`、`(cd agent && go test ./...)`、`cd frontend && pnpm exec tsc --noEmit && pnpm test && pnpm lint`。
- [ ] 检查无普通注释违规：`python3 scripts/check_no_plain_comments.py`。
- [ ] 归档全部子任务与本父任务。
