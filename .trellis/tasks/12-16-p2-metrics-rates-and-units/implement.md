# PR 2 实施清单

## 开始前

- [ ] 以 PR 1 合入后的主线为基础检查 `job_prometheus.go`、`home_summary.go`、`JobsTab.tsx` 和 `job-table-format.ts` 的区域边界。
- [ ] 确认 PR #271、PR #272 的改动不被整文件覆盖。
- [ ] 阅读前端单位、图表、表格和加载规范，确认多宽度下作业名、坐标和 Tooltip 不互相挤压。

## 后端

- [ ] 提取或复用作业列表的四条指标回退函数。
- [ ] 修改 `applyJobMetrics`，补齐提交量和表级量回退，避免重复累加。
- [ ] 修改 `GetHomeJobSummary`，补齐 Source、Sink 的 QPS回退。
- [ ] 在 `internal/apps/dashboard/jobs.go` 增加有效活跃时长 TopWrite 查询。
- [ ] 保留写入总量查询供 `buildFlow` 使用，TopWrite 另用速率查询。
- [ ] 解析观测采集间隔，构造安全的最小时长。
- [ ] 用 embedts 样本验证短作业、长作业、单点、Counter 重置和长窗口。

## 前端

- [ ] 修复 `formatRatePair` 的单边缺值和单位组合。
- [ ] 统一 `JobsTab` 主数值、轴标签和 Tooltip 的行速率、字节速率格式。
- [ ] 统一 `StudioDialogs` 的速率缺值显示。
- [ ] 修改 `MetricsTrendView` 的硬编码单位和顶部摘要单位。
- [ ] 修改 `dashboard-format.ts` 的结构化单位格式函数。
- [ ] 更新中英文速率和单位 i18n 键。
- [ ] 保证作业名截断、横向柱状图轴标签和 Tooltip 在窄宽度下可读。

## 测试与检查

- [ ] `go test ./internal/apps/sync/... ./internal/apps/dashboard/... ./internal/pkg/promquery/...`
- [ ] `go test -race ./internal/apps/sync/...`
- [ ] `cd frontend && pnpm test -- ...`，覆盖速率、趋势、大盘和工作台弹窗
- [ ] `cd frontend && pnpm exec tsc --noEmit`
- [ ] `cd frontend && pnpm lint`
- [ ] `python3 scripts/check_copy_conventions.py`
- [ ] `python3 scripts/check_no_plain_comments.py`
- [ ] 检查中英文页面不存在 `records/s`、`rec/s`、`行/s`、`-/s` 和 `- 行/秒`。
- [ ] 运行翻译覆盖测试。

## 合入前

- [ ] 只提交 PR 2 文件范围。
- [ ] 检查 `git diff --check`。
- [ ] 在 PR 说明中记录 TopWrite 的 PromQL、分母口径和性能测试结果。
- [ ] 使用中文提交信息。
