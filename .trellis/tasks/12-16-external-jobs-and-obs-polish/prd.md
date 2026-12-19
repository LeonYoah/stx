# 外部作业与观测体验完善

## 目标

让外部提交的 SeaTunnel 作业在 STX 中拥有清楚的身份、名称、状态、权限、观测入口和大盘统计。外部作业与 STX 托管作业在页面上明确区分来源，能够共用的功能共用同一套入口和数据模型。依赖 STX 任务脚本的能力在页面上隐藏或自然降级，避免发送必然失败的请求。

本任务拆成三个可独立合入的 PR。PR 1 处理外部作业适配和身份名称。PR 2 处理速率算法和单位。PR 3 处理工程术语、内部键和文案检查。

## 已确认的代码事实

- `JobInstance` 已有 `source`、`task_id`、`engine_job_id`、`job_mode`、`job_name`、`long_job_name` 和服务端权限字段。外部作业通过 `external_discovery.go` 写入 `task_id=0`、`run_type=external`，初始名称来自引擎列表项。
- `jobDisplayName` 目前只读 `submit_spec.job_name`，再回退到 `TaskName` 和 `#id`。前端 `job-table-format.ts` 也只读提交作业名、任务名和 `#id`，因此外部作业的名称回填没有贯穿所有入口。
- `mergeJobRuntimeInfo` 会把非空 `EngineJobInfo.JobName` 写进 `result_preview.job_name`，但当前对账更新没有同时维护作业列表的索引列和展示列。
- `sync_job_tombstones` 已存在，当前只有 `cluster_id`、`engine_job_id`、`deleted_at`。删除作业时会写入墓碑，墓碑用于防止引擎历史保留期内再次发现同一作业。删除后无法通过墓碑恢复原名称。
- `GetHomeJobSummary` 只直接读取 `SinkWriteQPS` 和 `SourceReceivedQPS`。作业列表已经实现作业级指标优先、提交量回退、表级求和的顺序，首页和 Prometheus 导出还没有完全采用同一顺序。
- 作业大盘 `TopWrite` 使用 `increase(stx_job_sink_write_rows_total[window]) / window_seconds`。短作业在长窗口中会被明显摊薄。
- 作业详情的实时观测入口由 `submit_spec.observability` 决定。外部作业没有 STX 注入标记，因此即使集群支持 SeaTunnel 3.0+ 的实时接口，也无法进入流程图叠层、算子热点和趋势图忙碌度或背压曲线。
- 事件模式下，`job_reconciler.go` 在完整对账未到期时会走轻轮询。此分支没有把 `externalDiscoveryDue` 和 `wake` 作为强制完整发现条件，可能延迟外部作业创建和事件归属。
- `parseJobPlugins` 只接受 `vertexInfoMap` 的 `[]interface{}`，实时路径已经同时兼容 `map[string]any` 和 `[]any`，所以大盘对外部作业的插件解析存在数据形态差异。
- `collectTriageJobs` 的非管理员查询只使用 `created_by = ?`，与 `EvaluateJobPermissions` 对外部作业可见的规则不一致。
- 前端大盘的 `split=task` 将任务 ID `0` 显示成 `#0`。外部作业深链当前进入工作台，而工作台只接受有任务的作业，因此会报 `deepLinkJobNotFound`。
- 批量动作当前只按状态判断，没有读取 `can_stop`、`can_force_stop`、`can_delete`、`can_recover`。恢复状态也漏掉 `savepoint_done`，外部作业会被送到必然失败的恢复接口。
- 页面文案存在直接显示 `partial_errors` key、`SCHEMA_CHANGE_*` 等枚举、工程配置键、不同速率单位和带解释角标的情况。当前静态检查没有覆盖这些类别。

## 两条用户红线

### 外部作业是平台中的完整作业对象

页面和接口要明确区分 STX 托管与外部提交。名称、状态、权限、事件、日志、Checkpoint、实时指标、趋势、首页汇总、大盘排名和停止操作应尽量共用同一条路径。历史恢复、原始脚本、计划 DAG、数据预览等依赖 STX 任务内容的能力，外部作业要隐藏或显示自然的不可用状态，不得报错，也不得发出必然失败的请求。

### 页面能直接理解的提示直接删掉

如果图表或控件本身已经表达了信息，就删除额外提示和角标。窗口首尾桶的 `*`、最早样本之前的 `·`、自动分桶说明、十秒对账说明都属于优先删除项。内部枚举和字段名在信息确实必要时才做本地化映射。`partial_errors` 不能直接把英文 key 列表展示给用户。

## 三个 PR 的文件归属与避让表

### PR 1

分支为 `feat/external-jobs-first-class`。负责外部作业名称、墓碑名称、外部作业权限和可用入口、深链、事件、实时观测、外部发现、大盘对象归属、诊断权限和清理边界。

后端文件范围如下。

- `internal/apps/sync/home_summary.go`
- `internal/apps/sync/dashboard_jobs.go`
- `internal/apps/sync/job_prometheus.go`，只负责外部作业观测资格和外部作业导出资格
- `internal/apps/sync/job_metrics_collector.go`
- `internal/apps/sync/job_timeseries.go`
- `internal/apps/sync/realtime.go`
- `internal/apps/sync/job_list.go`
- `internal/apps/sync/job_dimensions.go`
- `internal/apps/sync/job_delete.go`
- `internal/apps/sync/job_cleanup.go`
- `internal/apps/sync/job_reconciler.go`
- `internal/apps/sync/external_discovery.go`
- `internal/apps/sync/engine_events.go`
- `internal/apps/sync/alert_signals.go`
- `internal/apps/sync/cdc_delay_alert.go`
- `internal/apps/sync/job_permissions.go`
- `internal/apps/sync/job_engine_sync.go`
- `internal/apps/sync/service.go`
- `internal/apps/sync/handler.go`
- `internal/apps/sync/repository.go`
- `internal/apps/sync/model.go`
- `internal/apps/dashboard/volume.go`
- `internal/apps/diagnostics/triage.go`
- `internal/db/migrator/migrator.go`
- `internal/cmd/sync.go`
- `internal/operation/registry_sync.go`

前端文件范围如下。

- `frontend/components/common/dashboard/HomeDashboard.tsx`
- `frontend/components/common/dashboard/AttentionStrip.tsx`
- `frontend/components/common/dashboard/JobListTab.tsx`
- `frontend/components/common/dashboard/JobsTab.tsx`，只负责外部作业分组名
- `frontend/components/common/sync/DataSyncStudio.tsx`
- `frontend/components/common/sync/JobEventTimelineDialog.tsx`，只负责事件页签可见性接入
- `frontend/components/common/sync/job-detail/JobDetailDialog.tsx`，只负责事件页签、外部作业 ID 展示和计划 DAG 请求门控
- `frontend/components/common/sync/job-detail/JobTopology.tsx`
- `frontend/components/common/sync/job-detail/use-job-realtime.ts`
- `frontend/components/common/sync/sync-studio-utils.ts`
- `frontend/components/common/sync/job-table/use-job-bulk-actions.ts`
- `frontend/components/common/sync/job-table/job-table-format.ts`，只负责名称回退
- `frontend/lib/services/sync/types.ts`
- `frontend/lib/services/sync/sync.service.ts`，只有深链所需的既有接口类型或调用调整
- 相关 Go、React、服务层测试文件
- `.trellis/spec/guides/external-jobs-adaptation.md` 及 `.trellis/spec/guides/index.md` 的索引项

### PR 2

分支为 `fix/dashboard-rates-and-units`。负责指标回退、TopWrite 口径、单位格式化和所有速率展示。

- `internal/apps/sync/job_prometheus.go`，只负责 `applyJobMetrics` 的指标名称回退
- `internal/apps/sync/home_summary.go`，只负责首页读写速率回退
- `internal/apps/dashboard/jobs.go`
- `frontend/components/common/dashboard/JobsTab.tsx`，只负责速率格式、TopWrite 坐标和 Tooltip
- `frontend/components/common/dashboard/dashboard-format.ts`
- `frontend/components/common/sync/StudioDialogs.tsx`
- `frontend/components/common/sync/job-detail/MetricsTrendView.tsx`
- `frontend/components/common/sync/job-table/job-table-format.ts`，只负责 `formatRatePair`
- `frontend/lib/i18n/locales/zh.json` 和 `frontend/lib/i18n/locales/en.json` 中速率、单位和当前合计区域
- 相关指标算法、PromQL、前端渲染测试

### PR 3

分支为 `fix/frontend-copy-jargon-and-raw-keys`。负责删减冗余提示、内部键映射、事件枚举映射和文案静态检查。

- `frontend/components/common/dashboard/JobsTab.tsx`，只负责删除数据量面板的多余提示、角标和 `partial_errors` 裸显示
- `frontend/components/common/dashboard/ClusterTab.tsx`
- `frontend/components/common/dashboard/ClusterDetailGroups.tsx`
- `frontend/components/common/dashboard/HostsTab.tsx`
- `frontend/components/common/dashboard/PlatformTab.tsx`
- `frontend/components/common/sync/JobEventTimelineDialog.tsx`，只负责事件枚举的人话映射
- `frontend/components/common/sync/CheckpointPanels.tsx`
- `frontend/components/common/sync/job-detail/JobDetailDialog.tsx`，只负责配置字段标签和内部字段隐藏
- `frontend/components/common/sync/job-detail/MetricsTrendView.tsx`，只负责趋势事件标注映射
- `frontend/lib/i18n/locales/zh.json` 和 `frontend/lib/i18n/locales/en.json` 中文案、枚举映射、字段标签和门禁词表区域
- `scripts/check_copy_conventions.py`
- `scripts/check_copy_conventions_test.py`
- 相关组件和文案测试

### 共享文件的具体避让约定

| 文件 | PR 1 负责区域 | PR 2 负责区域 | PR 3 负责区域 |
| --- | --- | --- | --- |
| `frontend/lib/i18n/locales/zh.json`、`en.json` | 外部来源、权限、深链、恢复限制、已清理作业 | 速率单位、速率 Tooltip、当前合计 | 数据量提示删除、`partial_errors` 汇总、事件枚举、配置字段、人话术语 |
| `frontend/components/common/dashboard/JobsTab.tsx` | `split=task` 的外部作业分组名 | `formatRate`、TopWrite 坐标和 Tooltip | `partial_errors` 映射、删除 `partialHint`、`noDataHint`、角标和冗余说明 |
| `internal/apps/sync/job_prometheus.go` | 外部作业观测资格、实时指标采集资格、无指标时的短暂降级 | `applyJobMetrics` 的计数器回退链 | 不修改 |
| `internal/apps/sync/home_summary.go` | 作业名称、首页需要处理条目和外部作业深链字段 | 首页读写速率回退 | 不修改 |
| `frontend/components/common/sync/job-table/job-table-format.ts` | 作业名称回退到 `result_preview.job_name`、`TaskName`、`engine_job_id`、`#id` | `formatRatePair` 的单位和缺值处理 | 不修改 |
| `frontend/components/common/sync/job-detail/JobDetailDialog.tsx` | 事件页签、外部作业 ID、计划 DAG 请求门控 | 不修改 | 配置字段白名单、标签和内部字段隐藏 |
| `frontend/components/common/sync/job-detail/MetricsTrendView.tsx` | 不修改 | 速率单位走 i18n | 事件标注和枚举映射 |

同一文件的修改必须保持上述区域分离。若 PR #271 或 PR #272 已经改动同一函数，优先以合入后的主线为基础重新应用本表对应区域，禁止整文件覆盖。

## 与 PR #271、PR #272 的兼容安排

- PR #271 新增 `sync_job_tables`、历史回填、表检索参数和列表查询分支。PR 1 允许在 `repository.go` 增加墓碑名称查询，但不得改动 `sync_job_tables` 的关键字检索分支、分页分支、表名筛选和迁移回填逻辑。PR 1 的迁移只扩展已有 `sync_job_tombstones` 字段和索引，并补三库迁移测试。
- PR #272 新增 `recover_mode`、`restore_source_job_id`、恢复错误分类、CLI 参数和前端恢复字段。PR 1 的批量动作只过滤外部恢复、补 `savepoint_done`、读取服务端权限字段，并按 PR #272 的请求类型传 `restore_mode=auto`。不得重新实现恢复模式判断，也不得修改 `resolveRestorePlan` 的状态逻辑。
- PR #272 改动 `JobDetailDialog.tsx` 的恢复字段展示。PR 1 只修改事件页签和外部作业元信息区。PR 3 只修改配置字段映射区。三者合入时按函数区域保留已有恢复字段。
- PR #271 和 PR #272 都修改 `zh.json`、`en.json`。三项工作必须按本表追加不同键区，禁止重排整个 JSON 文件。推荐先合入 PR #271 和 PR #272 的已审改动，再依次合入 PR 1、PR 2、PR 3。

## 跨 PR 数据流

1. 引擎列表、事件通道和作业详情提供 `job_name`、`engine_job_id`、`job_dag`、`metrics` 与事件记录。
2. 对账层把外部作业写入或更新 `JobInstance`，同步名称索引、展示名、模式和事件关联。
3. 权限层根据 `source`、任务关系和操作者计算服务端权限字段。
4. 查询层为列表、首页、大盘、诊断、实时观测和趋势提供同一作业对象。
5. 前端根据 `source` 和权限字段决定按钮、深链、页签和优雅降级。
6. 指标层先统一回退链，再由大盘按有效活跃时长计算速率，前端统一显示单位。
7. 文案层只保留用户需要的内容，并把必要的内部枚举映射成人话。

## 跨 PR 集成验收标准

- [ ] 外部作业在列表、首页需要处理、大盘 TopWrite、流向、趋势、事件、Checkpoint、日志和实时流程图中拥有稳定名称，名称优先级始终为 `submit_spec.job_name`、`result_preview.job_name`、`TaskName`、`engine_job_id`、`#id`。
- [ ] 外部作业与 STX 作业的来源和权限清楚可见。普通用户可以只读查看外部作业，管理员可以停止和清理，任何人不能恢复外部作业。
- [ ] 外部作业进入批量恢复选择时会被跳过，批量动作不会向后端发送必然失败的恢复请求。`savepoint_done` 的 STX 作业可以按 PR #272 的 `recover_mode=auto` 继续恢复。
- [ ] 首页需要处理条目对外部作业进入 `/dashboard?tab=list&job=<id>`。列表当前页没有该作业时会调用 `getJob(id)` 并打开详情。工作台收到外部作业深链时会转到全局列表，不再提示深链不存在。
- [ ] 外部作业在 SeaTunnel 3.0+、REST V2 且集群提供实时接口时可以进入实时流程图、算子热点、高背压提示和趋势曲线。引擎没有开启观测或接口没有数据时只显示空态，不刷错误日志。
- [ ] 事件页签不再依赖 STX 提交时的 `submit_spec.observability`。已有 `JOB_STATUS`、`SCHEMA_CHANGE_*`、`READER_MESSAGE_DELAYED` 等事件可以被读取并由前端映射。
- [ ] 删除作业会把 `job_instance_id`、`job_name`、`cluster_id`、`engine_job_id`、`deleted_at` 写入墓碑，SQLite、MySQL、PostgreSQL 迁移均可重复执行。墓碑有效期内大盘能还原名称，过期后展示“已清理作业”类占位，不展示莫名的 `#id`。
- [ ] `split=task` 的外部作业分组显示为中文“外部作业”或英文 `External Jobs`，有任务归属的作业继续使用任务名。
- [ ] 首页、列表、导出、趋势和大盘的读写指标采用同一回退顺序。TopWrite 的短作业不会被整个时间窗秒数严重摊薄。
- [ ] 页面速率单位只使用统一的中英文形式。缺值显示为单独的 `-`，不会出现 `-/s`、`- 行/秒`、`- / 5/s`。
- [ ] 数据量图不再显示首尾桶 `*`、无数据桶 `·` 和对应解释段落。必要的部分错误以中英文友好汇总显示，不直接展示 `partial_errors` key。
- [ ] 配置字段、事件枚举、Checkpoint 枚举和趋势标注不再把内部键直接交给普通用户。静态检查可以捕获工程术语、硬编码英文速率单位和 `partial_errors.join`。
- [ ] 根 Go 测试、`agent` 测试、前端类型检查、前端测试、`pnpm lint`、数据库兼容检查、文案检查和无普通注释检查通过。

## 推荐合入顺序

1. PR 1 `feat/external-jobs-first-class`
2. PR 2 `fix/dashboard-rates-and-units`
3. PR 3 `fix/frontend-copy-jargon-and-raw-keys`

PR 2 依赖 PR 1 对外部作业名称和观测数据流的稳定处理。PR 3 最后合入，避免前两项新增文案被再次改写时产生大量冲突。

## 范围外

- 外部作业反向生成可编辑的 STX 任务。
- 外部作业历史恢复和原始提交脚本补录流程。
- 为外部作业新增单独的告警策略体系。
- 集群读取权限模型改造。
