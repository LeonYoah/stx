# PR 1 实施清单

## 开始前

- [ ] 以 PR #271、PR #272 的最新主线为基础重新检查共享文件差异。
- [ ] 阅读 `.trellis/spec/guides/external-jobs-adaptation.md`。该文件在实现阶段新增，内容来自本设计。
- [ ] 确认本 PR 不改动 PR #271 的 `sync_job_tables` 检索、迁移回填和 API 参数分支。
- [ ] 确认本 PR 不改动 PR #272 的恢复模式判断、引擎恢复参数和错误分类。
- [ ] 列出测试夹具、i18n 键、CLI 类型和服务接口的同步范围。

## 后端

- [ ] 提取统一的后端名称回退函数，并让 `ComputeJobListColumns`、`fillJobListColumns`、首页、事件标注和大盘摘要复用。
- [ ] 修改 `mergeJobRuntimeInfo` 与 `applyEngineJobInfoUpdate`，让非空引擎名称同步到结果预览、列表列和内存对象。
- [ ] 在 `JobTombstone` 增加 `job_instance_id`、`job_name`，补唯一冲突更新和名称读取。
- [ ] 修改 `DeleteJobInstancesCascade`，在作业删除前写完整墓碑。
- [ ] 修改 `DescribeJobsForDashboard`，按未命中作业 ID补墓碑摘要，并对墓碑过期使用“已清理作业”占位。
- [ ] 修改 `internal/db/migrator/migrator.go` 和迁移测试，验证三库重复迁移。
- [ ] 修改 `volume.go`，把 `split=task` 的任务 ID 0归一为稳定的外部作业分组键。
- [ ] 修改 `job_permissions.go`、列表响应和批量调用方，确保服务端权限字段完整透传。
- [ ] 修改外部发现与对账器，让事件模式下 `externalDiscoveryDue` 和 `wake` 强制完整发现。
- [ ] 在引擎信息更新后回填外部作业模式。
- [ ] 修改 `parseJobPlugins`，覆盖 map 和数组两种 DAG形态。
- [ ] 修改实时观测资格判断、采集器、时序查询和负缓存。
- [ ] 修改 Triage 非管理员作业过滤。
- [ ] 核查外部作业清理、事件关联、告警信号和 CDC 延迟边界。

## 前端

- [ ] 修改名称回退和列表索引展示。
- [ ] 修改首页 AttentionStrip 外部作业链接。
- [ ] 在 `JobListTab` 增加 `query.job` 的当前页查找、单条拉取和详情打开。
- [ ] 在 `DataSyncStudio` 将外部作业深链转到全局列表。
- [ ] 修改批量动作的状态、来源和权限过滤。恢复调用兼容 PR #272 的 `restore_mode`。
- [ ] 修改事件页签门控、外部作业元信息和计划 DAG请求门控。
- [ ] 修改实时入口，使外部作业能尝试实时观测并自然显示无数据状态。
- [ ] 修改数据量按任务分组的外部作业名称。
- [ ] 增加来源、权限、深链和外部作业空态所需的中英文键。

## 测试与检查

- [ ] `go test ./internal/apps/sync/... ./internal/apps/dashboard/... ./internal/apps/diagnostics/... ./internal/db/migrator/... ./internal/cmd/... ./internal/operation/...`
- [ ] `go test -race ./internal/apps/sync/...`
- [ ] `python3 scripts/check_db_compatibility.py`
- [ ] `cd frontend && pnpm test -- ...`，覆盖名称、批量动作、深链、详情和大盘相关测试
- [ ] `cd frontend && pnpm exec tsc --noEmit`
- [ ] `cd frontend && pnpm lint`
- [ ] `python3 scripts/check_no_plain_comments.py`
- [ ] 对中文和英文页面检查外部作业名称、权限按钮、空态、深链和多宽度布局。
- [ ] 按跨层检查项验证空值、数组和 map 两种形态、引擎不可用、墓碑过期和权限边界。

## 合入前

- [ ] 只提交 PR 1 文件范围。
- [ ] 检查 `git diff --check`。
- [ ] 记录与 PR #271、PR #272 的冲突解决位置。
- [ ] 使用中文提交信息。
