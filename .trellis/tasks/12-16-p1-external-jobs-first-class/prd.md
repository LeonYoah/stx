# PR 1 外部作业一等公民适配与 `#id` / `#0` 根治

## 目标

在保留 STX 托管与外部提交身份差异的前提下，让外部作业使用同一套列表、详情、事件、日志、Checkpoint、趋势、实时观测、首页和大盘入口。彻底消除外部作业因为 `task_id=0`、缺少任务脚本或名称回填延迟而出现的 `#0`、`#117`、错误深链和无效请求。

## 当前问题

- 后端 `jobDisplayName` 只读 `submit_spec.job_name`，前端 `jobDisplayName` 只读提交作业名和任务名。`result_preview.job_name`、`engine_job_id` 没有形成共同回退顺序。
- `mergeJobRuntimeInfo` 会更新 `result_preview.job_name`，但 `applyEngineJobInfoUpdate` 没有同步 `JobInstance.JobName`、`LongJobName` 和搜索索引列。
- `DescribeJobsForDashboard`、`JobAnnotationsBetween`、首页需要处理条目、告警条目和前端表格各自调用名称逻辑。某次对账拿到引擎作业名后，不同入口可能仍显示旧名称。
- `JobTombstone` 已存在但没有 `job_instance_id` 和 `job_name`，删除后的历史名称无法恢复。墓碑过期后又会回退到内部 ID。
- `internal/apps/dashboard/volume.go` 把空任务分组和任务 ID 0 都作为字符串 `0`，前端 `JobsTab.tsx` 因此显示 `#0`。
- 批量操作按状态筛选，不看服务端权限字段。外部作业会被批量恢复请求命中后端拒绝。`savepoint_done` 没有进入可恢复状态。
- 首页需要处理条目使用工作台深链。外部作业没有任务节点，工作台无法打开。
- `DataSyncStudio.tsx` 的 `?job=<id>` 路径要求作业带任务，外部作业会错误提示找不到。
- `JobDetailDialog.tsx` 用 `realtimeEntry.supported || isK8sAppJob` 控制事件页签。外部作业即使已有引擎事件，也会被提交时观测标记挡住。
- `jobHasEngineObservability`、`collectJobObservabilityMetrics`、`job_timeseries.go` 和前端实时入口都依赖 STX 注入标记。外部作业在 SeaTunnel 3.0+ 集群上无法进入实时观测。
- 事件模式下，`reconcileActiveJobs` 会在集群已有作业时直接走轻轮询，忽略外部发现到期和 `wake` 信号。
- `externalJobMode` 只在初次发现时读取 DAG。作业初次列表项没有 DAG，后续 `jobDag` 到达时不会回填 `job_mode`。
- `parseJobPlugins` 只支持 `[]interface{}`，外部作业列表中的 `vertexInfoMap` 可能是 `map[string]any`。
- 诊断 Triage 的非管理员查询只按 `created_by`，普通用户看不到按权限规则应可见的外部作业。

## 产品要求

- 外部作业列表、首页、大盘、详情、日志、Checkpoint、事件、趋势和实时流程图都使用统一作业对象。
- 外部作业的恢复能力继续禁用，因为 STX 没有原始提交内容。页面隐藏恢复按钮或显示清楚的禁用状态，接口返回已有明确错误。
- 外部作业没有 `platform_job_id` 时，详情顶栏直接省略该字段，不显示 `作业 ID: -`。
- 没有 `submitted_content` 的外部作业不请求 `/plan-dag`。已有运行时 `job_dag` 继续用于流程图。
- 外部作业告警边界保持收敛。继续跳过依赖 STX 任务或 `task_id` 的作业告警。全局或集群级规则若已经能从统一指标判断，则允许继续工作，但本 PR 不新增外部作业专属规则，不改变已有 `task_id` 策略表。
- 外部作业清理继续遵守现有终态和保留期规则。清理数据库记录前写墓碑，墓碑有效期内阻止再次发现同一 `(cluster_id, engine_job_id)`。

## 验收标准

- [ ] 所有作业展示入口使用 `submit_spec.job_name`、`result_preview.job_name`、`TaskName`、`engine_job_id`、`#id` 的固定顺序。
- [ ] 引擎返回非空 `JobName` 后，内存对象、`result_preview`、`job_name`、`long_job_name`、排序和搜索索引在同一次更新中保持一致。
- [ ] `DescribeJobsForDashboard` 能按本地作业 ID读取墓碑名称。墓碑过期或不存在时展示“已清理作业”类占位，不展示 `#id`。
- [ ] Tombstone 迁移在 SQLite、MySQL、PostgreSQL 上可重复运行，并通过现有数据库兼容脚本。
- [ ] `split=task` 下的外部作业分组显示中文“外部作业”或英文 `External Jobs`。有任务 ID的分组名称保持原样。
- [ ] 批量恢复过滤外部作业，`savepoint_done` 纳入 STX 可恢复状态。停止、强制停止和删除按 `can_stop`、`can_force_stop`、`can_delete` 判断。恢复按 `can_recover` 判断并兼容 PR #272 的 `restore_mode`。
- [ ] 首页外部作业条目进入 `/dashboard?tab=list&job=<id>`。列表当前页无该作业时调用 `getJob(id)` 并打开详情。
- [ ] 工作台收到外部作业 `?job=<id>` 时转到全局列表，不再显示 `deepLinkJobNotFound`。
- [ ] 非本地作业都可以打开事件页签。后端已有事件可以展示，事件接口失败只显示已有统一错误状态。
- [ ] SeaTunnel 3.0+、REST V2 的外部作业能请求实时指标。接口无数据、未开启引擎观测或集群版本不满足时，使用短缓存返回不可用状态，不刷错误日志。
- [ ] 事件模式下收到外部发现 `wake` 或发现周期到期时执行完整集群发现，不被轻轮询跳过。
- [ ] DAG 后到时外部作业的 `job_mode` 会写回数据库和 `submit_spec.mode`，首页模式计数和列表筛选一致。
- [ ] `vertexInfoMap` 的 map、数组两种形态都能解析插件名。事件标注使用作业名，不回退成 `#id`。
- [ ] 非管理员 Triage 查询使用 `source = 'external' OR created_by = ?`，并与 `EvaluateJobPermissions` 一致。
- [ ] CLI 现有 `stx sync job list`、停止、删除、恢复参数不被破坏。恢复命令继续由 PR #272 负责 `restore_mode` 校验，本 PR 只检查外部作业的调用方行为。

## 规则检查决策

本 PR 会新增跨入口行为和墓碑字段，回归测试必须覆盖。是否增加 ESLint、CI 脚本或额外规则检查属于实现阶段的讨论项。当前推荐把外部作业适配约定写入 `.trellis/spec/guides/external-jobs-adaptation.md`，用 Go、前端和数据库测试守住行为，暂不增加只针对单个文件的静态规则。

## 范围外

- 外部作业恢复流程。
- 从外部作业生成可编辑 STX 任务。
- 外部作业专属告警目录。
- 改动 PR #272 的恢复模式算法。

## 直接修改位置与接口边界

- `internal/apps/sync/job_delete.go` 扩展 `sync_job_tombstones` 的字段和删除前写入逻辑，保留现有唯一键和清理接口。
- `internal/db/migrator/migrator.go` 注册新增字段的自动迁移检查，并在迁移测试中覆盖 SQLite、MySQL、PostgreSQL。
- `internal/apps/sync/repository.go` 增加按 `job_instance_id` 和 `(cluster_id, engine_job_id)` 查询墓碑摘要的仓储方法，不改 PR #271 的 `sync_job_tables` 检索分支。
- `internal/apps/sync/job_cleanup.go` 继续只清理符合现有终态和保留期的作业。外部作业清理前必须写墓碑，运行中的外部作业仍跳过。清理后的大盘摘要使用墓碑名称，墓碑过期后使用“已清理作业”。
- `frontend/components/common/sync/job-table/use-job-bulk-actions.ts` 过滤外部恢复，并按服务端 `can_stop`、`can_force_stop`、`can_delete`、`can_recover` 决定批量动作。恢复请求继续兼容 PR #272 的 `recover_mode`，不复制恢复算法。
- `frontend/components/common/sync/job-detail/JobDetailDialog.tsx` 只修改事件页签、外部作业元信息和计划 DAG 请求门控，保留 PR #272 的 `restore_mode` 与 `restore_source_job_id` 展示。

## 墓碑迁移验收

- [ ] 旧版 `sync_job_tombstones` 只有三列时，升级会补齐 `job_instance_id` 和 `job_name`，已有行允许为空且不阻断查询。
- [ ] 新墓碑的唯一键仍是 `(cluster_id, engine_job_id)`，重复删除同一作业不会产生重复墓碑。
- [ ] 删除 STX 和外部作业都能记录名称。若删除时名称已经缺失，写入 `engine_job_id` 作为历史名称来源，展示层仍优先使用更友好的已清理作业占位。
- [ ] `PurgeJobTombstonesBefore` 只按现有 `deleted_at` 保留期删除，不影响当前引擎历史防重复逻辑。
- [ ] `job_cleanup.go` 的外部作业保护、墓碑写入和过期行为有独立回归测试。

## PR #272 兼容验收

- [ ] 外部作业不会调用恢复接口。
- [ ] STX `savepoint_done` 批量恢复会进入 PR #272 已有的自动恢复模式。
- [ ] 批量恢复请求携带的类型和 `restore_mode` 与 PR #272 当前接口一致。
- [ ] 不修改 `recover_mode.go`、`resolveRestorePlan`、Checkpoint/Savepoint 错误分类和 CLI `--restore-mode` 校验。
