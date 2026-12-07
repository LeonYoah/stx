# 执行计划：阶段 1（慢 SQL 全链路可见、SQLite 读池与 P0 修复）

## 实施清单

- [ ] **1. DB 日志与观测扩展**
  - 修改 `internal/db/gorm_logger.go`：扩展回调传递慢 SQL 摘要与 `op`/`rows`/`request_id`，修复 `isErr` 遮蔽 `isSlow` 日志标记。
  - 修改 `internal/db/sqlite_split_pool.go` 与 `internal/db/database.go`：暴露 `DBStatsTargets` 返回写池与读池 `*sql.DB`。
  - 更新 `config.example.yaml` 补充 `database.slow_threshold_ms` 配置项。
- [ ] **2. `selfmetrics` 扩展与慢 SQL 环形缓冲**
  - 修改 `internal/pkg/selfmetrics/selfmetrics.go`：扩展 `dbDurationBuckets` 至 30s，新增 `stx_server_http_panics_total` 与 `SlowSQLRing` 缓冲。
  - 补充 `internal/pkg/selfmetrics/selfmetrics_test.go` 单测（环形缓冲容量/倒序/并发安全、panic 计数、DB 慢查询计数）。
- [ ] **3. 中间件顺序与 `/api/v1/health/ready`**
  - 修改 `internal/router/router.go`：调整 `recoveryMiddleware` 置于 `self.GinMiddleware` 与 `loggerMiddleware` 内层；注册双池 `DBStatsCollector`；挂载 `GET /api/v1/health/ready`。
  - 修改 `internal/apps/health/routers.go`：实现就绪检查与单测。
  - 补充 `internal/router/middlewares_test.go` 验证 panic 触发 5xx 与 panic 计数。
- [ ] **4. 平台快照与 CLI 同步**
  - 修改 `internal/apps/monitoring/platform_snapshot.go`：接入 DB P95 / 慢 SQL 1h / DB 错误 1h / 等锁耗时 / 读写池 / 最近慢 SQL / Top 慢路由，补充 `platform_snapshot_test.go`。
  - 更新 CLI 与 OpenAPI / operation registry（按 AGENTS.md CLI 约定）。
- [ ] **5. 前端「平台」页签与 i18n**
  - 更新 `frontend/lib/services/monitoring/types.ts`、`monitoring.service.ts`、`PlatformTab.tsx` 及 `zh.json`/`en.json`。
  - 更新 `PlatformTab.test.tsx`，并用 `kubai-design-tips` 自检响应式与渐进式披露。
- [ ] **6. 规范同步与质量门禁**
  - 更新 `.trellis/spec/backend/platform-self-monitoring.md`。
  - 运行全量检查并提交。

## 验证命令

```bash
go test ./internal/db/... ./internal/pkg/selfmetrics/... ./internal/router/... ./internal/apps/health/... ./internal/apps/monitoring/...
go test ./...
cd frontend && pnpm exec tsc --noEmit && pnpm test && pnpm lint
python3 scripts/check_no_plain_comments.py
```

## 回滚点

- 全部改动不涉及数据库 schema 迁移，API 新增字段均向后兼容，可按单个 PR 完整回滚。
