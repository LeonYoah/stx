# PR 2 技术设计

## 指标回退层

### 统一读取函数

将作业列表已经使用的回退逻辑提取为小型共享函数，或者保证首页和 Prometheus 导出复用同一组函数。函数按“字段存在且类型正确”判断，不用 `if value != 0` 判断是否存在，因为 0 是有效的引擎值。

建议的函数边界如下。

- `resolveSourceTotal(metrics)`
- `resolveSinkTotal(metrics)`
- `resolveSourceRate(metrics)`
- `resolveSinkRate(metrics)`
- `sumTableMetric(metrics, keys...)`

表级 map 需要处理 `map[string]interface{}`、`JSONMap` 和空 map。逻辑表键归一化沿用现有 `job_list.go` 规则，避免同一表因 `Source[0]`、连接器前缀或大小写差异重复计数。

### Prometheus 导出

`applyJobMetrics` 对作业级累计量和表级累计量分别使用回退函数。导出的 `stx_job_sink_rows_total` 和 `stx_job_sink_committed_rows_total` 保留现有含义。若只有提交量存在，写入量序列使用提交量作为显示回退，但不把两个序列重复相加。

实时 QPS不直接写入 Prometheus Counter。首页和列表仍从 `JobInstance.ResultPreview.metrics` 读取瞬时指标，使用相同回退函数。详情趋势使用 TSDB Counter 的 `rate`，它不改变本 PR 的字段优先级。

## TopWrite 速率口径

### 定案

TopWrite 使用“窗口内累计写入量 / 作业在窗口内的有效指标样本时长”。Prometheus v0.316.0 不支持 `first_over_time`，`timestamp(last_over_time(...))` 也不能取得原始样本时间，因此有效时长使用窗口内 Counter 样本数量和采集间隔估算。样本数量为 1 时使用一个采集间隔，连续样本按 `(样本数 - 1) * scrape_interval` 计算，分母限制在采样间隔和查询窗口之间。

对每个 `job_id`，最终使用内嵌 tsdb 实测可执行的 PromQL。

```promql
topk(
  8,
  sum by (job_id) (
    increase(stx_job_sink_write_rows_total{<selector>}[<window>])
  )
  /
  clamp_max(
    clamp_min(
      (
        sum by (job_id) (
          count_over_time(stx_job_sink_write_rows_total{<selector>}[<window>])
        ) - 1
      ) * <scrape_interval_seconds>,
      <scrape_interval_seconds>
    ),
    <window_seconds>
  )
)
```

写入总量另用以下查询供 `buildFlow` 使用。

```promql
sum by (job_id) (
  increase(stx_job_sink_write_rows_total{<selector>}[<window>])
)
```

`<scrape_interval_seconds>` 来自观测配置，解析失败或非正数使用 15 秒。窗口大于 31 天时使用 `instantLongQuery`。Counter 重置由 `increase` 负责处理。2026 年 12 月 16 日在真实 embedts 引擎上验证了 1 小时窗口内 1 分钟写入 15000 行、1 小时连续写入 36000 行、单点短批、窗口内 Counter 重置和 32 天长窗口五组数据，查询均执行成功，没有 `partial_errors`。实测结果分别约为 250 行/秒、10 行/秒、单点结果为 0、重置样例约为 3.33 行/秒、长窗口为 1 行/秒。

### 边界值

- `last <= first` 时使用一个采集间隔。
- `scrape_interval_seconds <= 0` 时使用 15 秒默认值。
- `increase` 为负数或非有限值时丢弃该样本。
- 作业只有一个 Counter 样本时使用最小时长，不将整段窗口作为分母。
- 作业在窗口开始前已经结束，但最后一个样本仍在窗口内时，只使用窗口内可见样本的有效时长。排名文案使用“窗口内平均写入速率”，不声称是完整生命周期速率。

### 性能验证

使用现有 embedts 测试数据建立以下样本。

- 一小时窗口内运行一分钟，写入 15000 行。
- 一小时窗口内持续运行，写入 36000 行。
- 只有一个样本的短批作业。
- Counter 在窗口内重置。
- 31 天以上的历史窗口。

验证查询执行时间、最大样本数、Top 8 结果和 `partial_errors`。如果 TopWrite 专用查询比原查询显著增加扫描量，优先缩短样本读取范围或增加导出器时长指标，不能退回整段窗口除法。

## 前端单位模型

### 统一格式函数

在 `dashboard-format.ts` 或现有公共格式模块中提供以下职责。

- 行速率格式化为数字和 `rows/s` 的结构化结果。
- 字节速率格式化为数字和 `B/s`、`KB/s` 等结构化结果。
- 非有限值和负值按现有业务规则转换为缺值。
- 低于最小显示刻度的非零值显示 `<0.1 rows/s` 或等价的中文形式。

组件只负责布局，不再拼接裸单位字符串。Tooltip 和主数值使用同一结构化结果。

### 列表双值

`formatRatePair` 改为分别格式化读和写两侧，再组合为“读 / 写”。单位属于整个组合，而不是只附在写侧。建议结果如下。

| 输入 | 中文显示 | 英文显示 |
| --- | --- | --- |
| 两侧有值 | `1.2K / 500 行/秒` | `1.2K / 500 rows/s` |
| 读缺失 | `- / 5 行/秒` | `- / 5 rows/s` |
| 写缺失 | `5 / - 行/秒` | `5 / - rows/s` |
| 两侧缺失 | `-` | `-` |

如果页面现有布局需要单位单独占列，返回 `{read, write, unit}`，由列组件渲染，禁止再把 `-` 和单位拼成同一侧。

### 图表

`JobsTab` 的 `formatRate`、TopWrite 坐标和 Tooltip 使用 `formatRowRate`。水平柱状图的左侧名称使用截断和悬停展开，坐标单位显示在轴标题或 Tooltip 中，避免每根柱重复长单位。`MetricsTrendView` 的吞吐、表级吞吐和顶部摘要都使用 i18n 单位键。

## 测试设计

- Go 指标回退函数的表驱动测试。
- Go `applyJobMetrics` 的提交量和表级指标测试。
- Go 首页汇总的四条速率链测试。
- Go TopWrite 查询字符串、有效时长、最小采集间隔和长窗口测试。
- 前端 `formatRatePair` 的四种缺值组合测试。
- 前端 `JobsTab` 的非有限值、坐标、Tooltip 和作业名截断测试。
- 前端 `MetricsTrendView` 的中英文单位测试。
- 翻译覆盖和文案静态检查测试。
