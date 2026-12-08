# 执行计划：阶段 2（平台告警恢复与后台子系统观测）

## 实施清单

- [x] **1. gRPC 指标拆分与后台子系统指标定义**
  - 修改 `internal/pkg/selfmetrics/selfmetrics.go`：拆分 Stream/Unary 拦截器指标；新增对账器、告警投递队列计数/Gauge/Histogram。
  - 补充 `selfmetrics_test.go` 验证流式 RPC 不污染延迟直方图。
- [x] **2. `rules.Manager` 指标接入 `embedts` 与后台埋点**
  - 修改 `internal/apps/monitoring/metric_evaluator.go`：将 `rules.Manager` 指标注册到 `embedts`；在投递缓冲队列处记录队列长度与丢弃计数。
  - 修改 `internal/apps/monitoring/notification_delivery_service.go` 记录渠道投递成功/失败计数。
  - 修改 `internal/apps/sync` 作业对账器记录轮次耗时、错误数与退避集群数。
- [x] **3. 平台告警规则组恢复与扩展**
  - 在 `internal/apps/monitoring/` 建立 `platformRuleCatalog` 并在 `MetricEvaluator` 加载 `stx-platform-self-monitoring` 规则组。
  - 打通平台告警在告警实例列表与通知投递缝中的 `scope="platform"` 展示与路由。
  - 更新 `platform_alert_rules_test.go` 增加端到端规则评估触发单测。
- [x] **4. 快照、CLI 与前端补齐**
  - 更新 `internal/apps/monitoring/platform_snapshot.go` 与 `platform_snapshot_test.go`。
  - 同步 CLI 与前端 `PlatformTab.tsx` / i18n / `PlatformTab.test.tsx`。
- [x] **5. 规范更新与验证**
  - 更新 `.trellis/spec/backend/platform-self-monitoring.md`（修正"这 5 条模板不再评估"的旧描述）。

## 偏差说明

- Java proxy 为集群内 k8s 组件（随集群创建），控制面没有架构上合理的全局探针口径，本期不实现 Java proxy 指标；平台告警目录以 Server / TSDB / Agent 三类为准。

## 验证命令

```bash
go test ./internal/pkg/selfmetrics/... ./internal/pkg/embedts/... ./internal/apps/monitoring/... ./internal/apps/sync/...
go test ./...
cd agent && go test ./...
cd frontend && pnpm exec tsc --noEmit && pnpm test && pnpm lint
python3 scripts/check_no_plain_comments.py
```

## 回滚点

- 平台告警规则组独立于 SeaTunnel 集群规则组，可通过单独配置开关或回退本阶段 PR 完整回滚，不影响既有集群与作业告警。
