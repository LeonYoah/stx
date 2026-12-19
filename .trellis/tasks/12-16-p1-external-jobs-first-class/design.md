# PR 1 技术设计

## 身份与名称数据流

### 写入路径

1. 外部发现从引擎列表项得到 `JobName`、`JobID`、`JobDag`、`Metrics` 和终态。
2. `importExternalJob` 创建 `JobInstance`，保留 `source=external`、`run_type=external`、`task_id=0`、`engine_job_id`、`cluster_id` 和初始 `submit_spec.job_name`。
3. `applyEngineJobInfoUpdate` 收到详情后调用统一的名称解析函数。非空引擎名称写入 `result_preview.job_name`，同时计算完整列表列。
4. `ComputeJobListColumns` 和前端 `jobDisplayName` 使用相同顺序。后端的 `JobInstance.JobName` 和 `LongJobName` 是搜索、排序和列表展示的持久化列，前端回退逻辑用于旧接口或局部对象。

### 名称函数

后端增加一个只依赖作业对象和已装饰任务名的名称函数。优先顺序固定为

```text
submit_spec.job_name
result_preview.job_name
TaskName
engine_job_id
#id
```

`engine_job_id` 进入展示名称前要去空格。只有所有真实来源都为空时才使用 `#id`。在历史大盘对象无法找到作业行时使用“已清理作业”占位，避免把内部行号当成产品名称。

前端 `job-table-format.ts` 同步读取 `result_preview.job_name` 和 `engine_job_id`。类型字段保持可选，旧接口没有 `result_preview` 时仍能工作。

### 对账更新

`mergeJobRuntimeInfo` 继续负责把引擎信息合并进 `result_preview`。`applyEngineJobInfoUpdate` 在形成 `updates` 时增加列表维度更新。更新前先把引擎返回的名称写入副本，再调用 `applyJobDerivedUpdates`，确保并发状态变更时内存对象和数据库字段使用同一份值。

测试覆盖以下场景。

- 只有提交作业名。
- 只有结果预览作业名。
- 详情返回新作业名后搜索列同步变化。
- 长名称同时写入 `job_name` 和 `long_job_name`。
- 无名称但有 `engine_job_id`。
- 全部为空时才回退 `#id`。
- 首页、`DescribeJobsForDashboard`、事件标注和 AttentionStrip 使用同一名称。

## 墓碑设计

### 字段

在已有 `sync_job_tombstones` 上增加

- `job_instance_id`，保存被删除前的 STX 本地作业 ID
- `job_name`，保存删除时解析出的最终展示名称

保留已有字段

- `cluster_id`
- `engine_job_id`
- `deleted_at`

唯一身份仍使用 `(cluster_id, engine_job_id)`。`job_instance_id` 只用于历史查询，不参与唯一约束。`job_name` 使用与 `JobInstance.JobName` 相同的可检索字符串长度，SQLite、MySQL 和 PostgreSQL 都由 GORM 自动迁移。

### 写入与读取

`DeleteJobInstancesCascade` 在删除关联事件、预览数据和作业行之前生成墓碑。名称取统一名称函数的结果。重复 `(cluster_id, engine_job_id)` 使用更新冲突策略，同时更新本地作业 ID、名称和删除时间。

`DescribeJobsForDashboard` 先查询仍存在的作业，再按未命中的本地作业 ID查墓碑。墓碑命中时返回 `JobBrief`，保留 `ID`、名称和集群信息，`Viewable=false`，不生成任务入口。这样历史 Prometheus 排名可以显示名称，但不会把已删除作业链接到不存在的详情。

墓碑保留期继续使用当前 30 天设置。墓碑过期后，排名对象没有可恢复名称，后端返回稳定的“已清理作业”占位。前端对缺失摘要也使用同一占位，不再显示 `#id`。清理策略不改变现有引擎历史防重复行为。

迁移测试覆盖建表、增列、唯一索引、重复执行、插入墓碑、按本地作业 ID查询和过期清理。运行 `scripts/check_db_compatibility.py` 检查字段和索引写法。

## 外部作业权限与批量动作

权限裁决继续集中在 `EvaluateJobPermissions`。

| 来源 | 查看 | 停止 | 强制停止 | 删除 | 恢复 |
| --- | --- | --- | --- | --- | --- |
| 外部作业 | 登录用户 | 管理员 | 管理员 | 管理员 | 始终关闭 |
| STX 作业 | 现有任务规则 | 现有任务规则 | 删除权限 | 现有任务规则 | 现有任务运行权限 |

列表和详情接口都返回权限字段。`canApplyJobBulkAction` 先按权限字段过滤，再按状态过滤。字段缺失时保留旧接口兼容回退，但 PR 1 的全部作业列表入口都应返回字段。

恢复动作调用 PR #272 已有请求类型，默认 `restore_mode=auto`。PR 1 不触碰恢复模式判定、引擎参数和错误分类。

## 深链与页面入口

首页 AttentionStrip 构造链接时检查 `task_id`。外部作业使用 `/dashboard?tab=list&job=<id>`，STX 作业保留工作台链接。

`JobListTab` 读取 `query.job`。列表加载后先从当前页和已知缓存中找，找不到时调用 `services.sync.getJob(id)`。加载成功后打开 `JobDetailHost`，加载失败才显示统一找不到提示。处理后保留 URL 参数，关闭详情只关闭弹窗。

`DataSyncStudio` 处理 `?job=<id>` 时先读取作业来源。外部作业或无任务 ID时通过 `router.replace` 转到全局列表。STX 作业继续展开任务树并打开工作台。

## 实时观测

### 后端资格判定

把“是否由 STX 注入观测配置”和“集群是否具备实时接口”分成两个概念。

- STX 作业沿用 `submit_spec.observability` 的注入结果。
- 外部作业根据当前集群版本是否至少为 SeaTunnel 3.0.0、端点是否为 REST V2、作业状态是否可观测来决定是否尝试请求。
- 外部作业的 `submit_spec.observability` 可回填 `source=external`、`supported`、`injected=false` 和判定原因，供前端和导出层使用。这个字段表示“可以尝试”，不表示引擎一定返回数据。

`jobHasEngineObservability` 需要接受外部作业的能力结果。若现有函数不适合访问集群版本，新增 Service 层的能力函数，避免在无上下文的 Prometheus 导出器中重复查集群。

### 采集与短暂降级

`collectJobObservabilityMetrics` 对外部作业也调用 `collectOneJobRealtime`。`getJobRealtime` 保留现有 2 秒结果缓存和并发合并，再为外部作业的不可用结果增加短暂负缓存，建议 15 秒。负缓存只保存 `version_unsupported`、`v1_unsupported`、`master_unreachable`、`collecting` 和无指标结果，不记录错误日志。

前端 `getRealtimeEntry` 对 `source=external` 的非本地作业返回可尝试状态。实际数据由 `/realtime` 返回。无数据时流程图不显示叠层，趋势图显示空态，页面不把“未开启引擎观测”当成请求错误。

`job_timeseries.go` 对外部作业允许生成 `busy` 和 `backpressure` 查询。查询结果为空时返回空序列。`jobPrometheus.go` 只在观测资格成立时导出顶点忙碌度和边背压数据。

### 事件页签

`JobDetailDialog` 的 `eventsSupported` 改为非本地、有引擎作业 ID且后端事件接口可用时允许打开。不能用 `submit_spec.observability` 作为硬门槛。事件内容仍由 `JobEventTimelineDialog` 读取，事件类型的人话映射由 PR 3 负责。

### 计划 DAG请求门控

`useJobPlanDag` 的启用条件增加 `source !== external` 或 `submitted_content` 非空。外部作业只有运行时 DAG时继续显示流程图。没有运行时 DAG时显示既有空态，不请求一定返回 `no_submitted_content` 的接口。

## 事件发现与模式回填

`reconcileActiveJobs` 计算 `discover` 时同时检查集群开关和 `externalDiscoveryDue(clusterID, now)`。事件模式轻轮询只有在发现没有到期、没有 `wake` 且完整对账未到期时才能运行。

`applyEngineJobInfoUpdate` 在外部作业的 `JobMode` 为空时检查 `info.JobDag`。调用 `externalJobMode` 取得 `streaming` 或 `batch` 后更新 `JobInstance.JobMode` 和 `submit_spec.mode`。模式为空时不覆盖已有值。

`parseJobPlugins` 使用统一的遍历函数，接受 `map[string]any` 和 `[]any`。`JobAnnotationsBetween` 和 `DescribeJobsForDashboard` 都通过统一名称函数生成标题。

## 诊断、清理和告警边界

Triage 的基础查询改为管理员查集群全部作业，普通用户按 `(source = 'external' OR created_by = ?)` 查询。映射响应时继续使用服务端权限规则，避免查询结果和详情接口不一致。

清理逻辑维持现有终态判断和清理设置。外部作业可以由管理员清理，删除前写墓碑。运行中的外部作业仍跳过清理。外部作业的停止超时和失败告警不新增任务级策略绑定。已有按全局指标工作的规则不在本 PR 中禁止，但必须检查不会把 `task_id=0` 当作 STX 任务。

## 测试设计

- Go 名称、索引列、对账更新、墓碑迁移和墓碑查询测试。
- Go 外部发现、事件模式唤醒、模式回填、插件 map/array 解析和 Triage 权限测试。
- Go 实时观测资格、V1 降级、短缓存和无指标结果测试。
- 前端名称回退、批量动作权限、外部分组名、深链、事件页签和计划 DAG 门控测试。
- 三库迁移和现有 `job_delete`、`dashboard_jobs`、`external_discovery`、`realtime` 测试回归。
