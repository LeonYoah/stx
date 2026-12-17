# PR 3 技术设计

## 文案层分工

前端组件负责决定信息是否应该出现。i18n 文件负责中英文文本。后端返回稳定的区块 key、事件类型和数值，不能为了一个页面把接口枚举改成某种语言。

用户可见信息分成三层。

1. 主界面层。只放标题、状态、单位、主要结果和少量必要的失败说明。
2. 解释层。通过 `HelpHint`、Tooltip 或状态卡提供确实影响判断的说明。
3. 技术层。通过已有的原始数据展开显示内部事件和请求内容，但必须有明确入口，不在主标签中出现。

## `partial_errors` 映射

增加共享的 `formatPartialErrorKeys` 或各页面共用的受控映射。映射值如下。

| key | 中文 | English |
| --- | --- | --- |
| `calendar` | 运行日历 | Run calendar |
| `annotations` | 事件标注 | Event markers |
| `read` | 读取趋势 | Read throughput |
| `write` | 写入趋势 | Write throughput |
| `read_bytes` | 读取字节趋势 | Read byte throughput |
| `write_bytes` | 写入字节趋势 | Write byte throughput |
| `written` | 写入排行 | Write ranking |
| `cdc` | CDC 延迟 | CDC delay |
| `ckpt_duration` | Checkpoint 耗时 | Checkpoint duration |
| `ckpt_failed` | Checkpoint 失败数 | Failed checkpoints |
| `busy` | 算子忙碌度 | Operator busy ratio |
| `backpressure` | 背压 | Backpressure |
| `jobs` | 作业信息 | Job details |
| 其他 | 部分数据 | Partial data |

页面文案使用“部分数据暂时不可用：读取趋势、写入趋势”这一类短句。只有区块名进入文案，原始 key 不进入 DOM。

## 事件标签映射

增加一个共享事件标签函数，输入稳定事件类型，输出 `label`、`family` 和可选的动作。

- `JOB_STATUS` → 作业状态
- `SCHEMA_CHANGE_ADD_COLUMN` → 表结构变更，新增列
- `SCHEMA_CHANGE_DROP_COLUMN` → 表结构变更，删除列
- `SCHEMA_CHANGE_UPDATE_COLUMN` → 表结构变更，修改列
- `SCHEMA_CHANGE_*` → 表结构变更
- `LIFECYCLE_STARTED` → 生命周期变化，已开始
- `LIFECYCLE_RUNNING` → 生命周期变化，运行中
- `LIFECYCLE_FINISHED` → 生命周期变化，已完成
- `LIFECYCLE_FAILED` → 生命周期变化，失败
- `LIFECYCLE_*` → 生命周期变化
- `READER_MESSAGE_DELAYED` → 读取延迟
- 未知值 → 其他事件

`JobEventTimelineDialog` 继续用原始类型做分组和图标判断，显示文本改用映射结果。`MetricsTrendView` 的 `annotationLabel` 只从 i18n 取受控 key，找不到时使用“其他事件”，不能返回原始 kind。

Checkpoint DDL 和历史状态使用相同的状态函数。原始数据展开保留完整字段，主行不显示内部枚举。

## 提交配置字段

`SUBMIT_SPEC_FIELDS` 改成带元数据的字段描述，或使用字段到 i18n key 的映射。

保留字段建议如下。

- `job_name`
- `format`
- `cluster_id`
- `execution_backend`
- `application_id`
- `namespace`
- `service_account`
- `ephemeral_cluster_id`
- `engine_version`
- `trigger_source`
- `start_with_savepoint`
- `stop_timeout_seconds`
- `target_host_id`
- PR #272 新增的 `restore_mode`、`restore_source_job_id`

隐藏或移入技术详情的字段如下。

- `engine_base_url`
- `engine_legacy_base_url`
- `engine_context_path`
- `observability` 注入细节
- `submitted_content`
- `submitted_format` 的调试副本
- 仅用于对账、回调和内部关联的字段

秘钥、密码和完整提交脚本不能因为配置页而显示。字段有值时使用标签，值仍按现有脱敏规则处理。

## 直接删除的界面改动

`JobsTab` 继续使用后端 `partial` 和 `no_data` 来决定空柱和数据值，但删除 `hasPartial`、`hasNoData` 只用于渲染说明的分支。桶标签只保留时间标签。i18n 中删除对应的四个提示键，避免后续再次引用。

`DashboardPanel` 的数据量 `hint` 只在确实有数据起点时显示 `since`。没有数据起点时不传通用自动分桶说明。KPI 的当前合计文案去掉采集周期。

## 集群与主机删除确认交互与全局术语清理

- `frontend/components/common/cluster/useClusterLifecycle.tsx` 新增 `getClusterDeleteDialogMeta(cluster, forceDelete, t)` 作为单集群删除弹窗的唯一文案与按钮变体裁决源，`ClusterDetail.tsx` 直接复用；`ClusterDeleteConfirmBody` 移除重复 `<p>` 段落，仅保留复选框与 K8s 纳管待删资源清单。
- `frontend/components/common/cluster/ClusterMain.tsx` 的批量删除弹窗随 `batchForceDelete` 与选中集合类型（含纯临时实例 / 应用模板）动态切换标题、正文、确认按钮文案和 `primary`/`danger` 变体。
- `internal/apps/cluster/write_execution.go` 同步重写中英文删除确认影响说明，移除 `控制面登记`、`解绑`、`control-plane record`、`Unbinding`。
- 全站 `zh.json` / `en.json`、`frontend/lib/k8s-rbac-templates.ts` 与 `.trellis/spec/` 清理全部 `控制面`、`control plane`、`伴生` 与 `节点登记`，改为 `STX` / `STX 服务端`（英文 `STX` / `STX server`）与 `附带` / `运行期组件`。

## 文案门禁实现

在 `scripts/check_copy_conventions.py` 增加面向 TSX 和 locale JSON 的扫描函数。扫描前先去除许可证头、机器指令、注释和测试专用段落，避免误报。

规则输出包含文件、行号、规则名和修复建议。建议的规则名如下。

- `FORBIDDEN_PARTIAL_ERRORS_JOIN`
- `FORBIDDEN_VISIBLE_RATE_UNIT`
- `FORBIDDEN_VISIBLE_ENGINE_KEY`
- `FORBIDDEN_RAW_ENGINE_EVENT_LABEL`
- `FORBIDDEN_ZH_CONTROL_PLANE_TERM` / `FORBIDDEN_EN_CONTROL_PLANE_TERM`（阻止 locale 与非测试 `.ts/.tsx` 出现 `控制面` 和 locale 出现 `control plane` / `control-plane`）
- `FORBIDDEN_ZH_COMPANION_TERM`（由 locale 扩展到非测试 `.ts/.tsx`）
- `节点登记` 纳入用户可见术语黑名单

白名单只允许以下情况。

- 变量名、TypeScript 类型、服务端请求参数和 API 类型。
- 原始事件展开组件的 JSON key。
- 单元测试为验证旧问题而保留的输入字符串，测试断言必须确认不会渲染。
- 合法连接器或存储配置词，例如 `s3.bucket`。
- 已有机器解析字段和 linter 指令。

测试文件增加正例和反例，至少覆盖四个大盘组件、映射未知 key、技术展开、i18n 值和 `s3.bucket` 豁免。
