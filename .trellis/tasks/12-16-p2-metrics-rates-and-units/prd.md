# PR 2 大盘与作业速率指标口径统一及全站单位规范化

## 目标

让首页、作业列表、作业详情趋势图、工作台弹窗和作业大盘使用同一套读写指标回退顺序和速率单位。修复短作业在长时间范围内被严重摊薄的问题，同时避免缺值和无穷值拼出 `-/s`、`- 行/秒`、`- / 5/s`。

## 已确认的现状

- `job_list.go` 已有作业级计数器优先、提交计数器回退、表级求和的实现。写入顺序为 `SinkWriteCount`、`SinkCommittedCount`、`TableSinkWriteCount`、`TableSinkCommittedCount`。写入速率顺序为 `SinkWriteQPS`、`SinkCommittedQPS`、`TableSinkWriteQPS`。Source 侧有对应链路。
- `job_prometheus.go` 的 `applyJobMetrics` 只写入 `SourceReceivedCount`、`SinkWriteCount`、`SinkCommittedCount` 和表级写入量，缺少提交计数器或表级指标的对等回退。
- `GetHomeJobSummary` 只读取 `SinkWriteQPS` 和 `SourceReceivedQPS`，没有读提交 QPS或表级 QPS回退。
- 作业大盘使用 `increase(counter[window]) / window_seconds` 生成 TopWrite。一个运行一分钟、写入 1.5 万行的作业在一小时窗口中会变成约 4.2 行每秒，无法代表实际运行速率。
- 作业大盘已经为超过 31 天的窗口设置长查询引擎。TopWrite 需要在不把每个作业长时间窗口改成大量 Range 查询的前提下修正口径。
- `job-table-format.ts` 的 `formatRatePair` 把单位只加在写入侧，单边缺值时会生成 `- / 5/s` 或 `5 / -/s`。
- `JobsTab.tsx` 的 `formatRate` 对无穷值和非有限值缺少单独处理。Tooltip 需要和主数值使用同一单位。
- `StudioDialogs.tsx` 通过文案拼接速率，缺值会产生 `- 行/秒`。
- `MetricsTrendView.tsx` 直接写死 `records/s` 和 `rec/s`。中文页面还存在 `行/秒`、`行/s`、`/秒` 等多种形式。

## 产品要求

- 所有作业读写指标按以下顺序取值。

```text
Source total  = SourceReceivedCount → TableSourceReceivedCount → TableSourceCommittedCount
Sink total    = SinkWriteCount → SinkCommittedCount → TableSinkWriteCount → TableSinkCommittedCount
Source rate   = SourceReceivedQPS → TableSourceReceivedQPS
Sink rate     = SinkWriteQPS → SinkCommittedQPS → TableSinkWriteQPS
```

表级汇总只在作业级字段都不存在时使用。表级同一逻辑表不能重复相加。

- 首页、列表、Prometheus 导出和详情趋势图对同一份引擎指标做相同判断。零值是有效值，只有字段不存在、类型无效或没有任何表级值时才继续回退。
- TopWrite 表示窗口内作业真实有指标样本期间的平均写入速率。窗口外的空白时间不参与除法。短批作业不因为选择了 1 小时窗口而被压低。
- TopWrite 的总写入量仍用于数据流向图。TopWrite 的排序和柱值使用有效活跃时长平均速率。
- 全站行速率中文统一为“行/秒”，英文统一为 `rows/s`。字节速率使用 `B/s`、`KB/s`、`MB/s` 等 IEC 单位。不能出现 `records/s`、`rec/s`、`行/s` 和裸 `/s` 作为用户可见单位。
- 读写双值缺一侧时，缺失侧独立显示 `-`，单位放在完整的单位标签上。两侧都缺失时只显示 `-`。

## 验收标准

- [ ] `applyJobMetrics`、`GetHomeJobSummary` 和 `job_list.go` 对同一指标返回相同的优先级结果。
- [ ] Source 和 Sink 的提交量、提交速率、表级量和表级速率均有单元测试。零值和无效类型有测试。
- [ ] TopWrite 不再使用整个 `window_seconds` 直接除以总量。
- [ ] TopWrite 采用有效活跃时长平均速率。有效时长至少为一个采集间隔，单点短批不会产生无界尖峰。
- [ ] TopWrite 的 PromQL、总量查询、Top 8 限制和 31 天长查询均有测试或查询字符串检查。
- [ ] 1 分钟作业在 1 小时窗口中按实际样本时段计算，结果不会接近 `总量 / 3600`。
- [ ] `JobsTab` 的横向柱状图坐标、作业名截断和 Tooltip 使用同一单位，作业名不会挤压数值单位。
- [ ] `formatRatePair(undefined, 5)`、`formatRatePair(5, undefined)` 和两个缺值分别得到可读结果，不出现重复单位或 `-/s`。
- [ ] `StudioDialogs`、`DashboardKpiRow`、`JobsTab`、`MetricsTrendView` 和作业列表的单位统一。
- [ ] 所有非有限值先转成缺值占位，Tooltip 不显示 `NaN`、`Infinity` 或错误单位。
- [ ] 中英文 i18n 键完整，翻译覆盖测试通过。
- [ ] PR 2 不修改 PR 1 的外部名称、权限、深链和观测资格区域，也不修改 PR 3 的文案删除和枚举映射区域。

## 规则检查决策

本 PR 属于同类格式问题多处并存。推荐增加一组前端测试和文案静态扫描，检查 TSX 中直接写入 `records/s`、`rec/s`、`行/s` 和裸 `/s` 的用户可见位置。静态检查的具体实现放在 PR 3，PR 2 先补齐统一格式函数和测试。

## 范围外

- 外部作业发现、权限和实时观测资格。
- 图表颜色、布局风格和非速率指标的产品改版。
- 事件枚举和 `partial_errors` 文案映射。
