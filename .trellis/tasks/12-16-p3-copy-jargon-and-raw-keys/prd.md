# PR 3 移除工程术语、内部键和多余提示并加固文案门禁

## 目标

让普通用户在大盘、作业详情、事件、Checkpoint、集群和平台页面看到可直接理解的中文或英文。能从图表本身理解的信息直接删掉。确实需要保留的信息使用短句和本地化名称，不把内部字段、枚举或查询区块名直接展示。

## 已确认的问题

- `JobsTab.tsx` 直接把 `partial_errors` 数组用 `join(', ')` 展示。`ClusterTab.tsx`、`ClusterDetailGroups.tsx`、`HostsTab.tsx` 也有同样写法。
- 数据量图在 `volume.partialHint`、`volume.noDataHint` 中展示首尾桶和无数据桶说明，图例和柱标签另外使用 `*`、`·`。图表本身已经能表达窗口范围和空柱。
- `volume.hint` 说明自动分桶，`writeContextNow` 说明十秒对账。这些信息对普通查看者帮助很小。
- `JobDetailDialog.tsx` 的 `SUBMIT_SPEC_FIELDS` 直接使用内部字段名作为配置标签。`engine_base_url`、`trigger_source`、`target_host_id` 等可以用人话，纯调试字段应隐藏。
- `JobEventTimelineDialog.tsx` 的生命周期子项直接显示 `LIFECYCLE_*`，事件摘要和详情中的 `SCHEMA_CHANGE_*`、`JOB_STATUS`、`READER_MESSAGE_DELAYED` 没有统一映射。
- `CheckpointPanels.tsx` 直接显示 DDL 事件枚举、Checkpoint 状态和技术字段。`MetricsTrendView.tsx` 的注释直接显示后端事件类型，趋势单位还包含 `records/s` 和 `rec/s`。
- 页面出现 `抓取失败`、`被反压`、`时间窗` 等用词不统一。普通页面还会把 `engine.observability`、`external_url`、`preview_sink_jar` 等配置键交给用户。
- 集群与主机删除确认弹窗的默认行为（仅从 STX 列表移除）与标题/按钮文案（“删除集群”）冲突，物理机与 K8s 共用一段重复提示，且包含 `控制面`、`解绑`、`节点登记`、`工作负载` 等工程术语。
- `zh.json`、`en.json`、K8s RBAC 模板与规范中混用 `控制面` / `control plane` 与 `伴生` 等内部架构词。
- `scripts/check_copy_conventions.py` 当前主要检查剪贴板、品牌、部分中文术语和帮助提示长度，没有检查内部指标键、速率单位、`partial_errors.join`、内部配置键泄露以及 `控制面` / `control plane` / `伴生`（TSX）/ `节点登记`。

## 两张清单

### 看到图表即可理解，直接删除展示

| 位置 | 当前内容 | 决策 | 理由 |
| --- | --- | --- | --- |
| `dashboard.home.jobsTab.volume.partialHint` | `* 首末桶被时间窗裁掉，只统计窗口内部分` | 删除该 i18n 键和段落 | 首尾柱的位置和时间标签已经表达范围边界 |
| `dashboard.home.jobsTab.volume.noDataHint` | `· 早于最早样本的桶没有数据，不计为 0` | 删除该 i18n 键和段落 | 空柱已经表达没有样本 |
| `JobsTab.tsx` 桶标签 `*` | 首尾桶标记 | 删除 | 减少图表符号负担 |
| `JobsTab.tsx` 桶标签 `·` | 无数据桶标记 | 删除 | 空柱和时间标签足够 |
| `dashboard.home.jobsTab.volume.hint` | `窗口内按时间自动分桶的读写量` | 删除 `hint`，保留标题和当前数据起点 | 自动分桶是控件和横轴能直接说明的行为 |
| `dashboard.home.kpi.writeContextNow` | `当前合计（10 秒对账）` | 改为“当前合计”或英文 `Current total` | 十秒采集细节不是用户做决定所需的信息 |
| 其他重复的“窗口内”“自动”“按时间”说明 | 分散在趋势、数据量、日历和 Checkpoint 面板 | 逐项删掉重复短句，只保留影响读数的单位、范围和数据起点 | 让标题、单位和图表承担主要说明职责 |

删除后不改变后端 `partial`、`no_data` 字段和空柱数据逻辑。后端字段继续保留，避免破坏接口和其他客户端。

### 必须保留，但转换为用户能看懂的内容

| 位置 | 当前内容 | 处理方式 |
| --- | --- | --- |
| `JobsTab.tsx`、`ClusterTab.tsx`、`ClusterDetailGroups.tsx`、`HostsTab.tsx` | `partial_errors.join(', ')` | 建立受控 key 映射。显示“部分数据暂时不可用”以及必要的区块名称，不显示英文 key。未知 key只显示“部分数据” |
| `JobDetailDialog.tsx` 的 `SUBMIT_SPEC_FIELDS` | 内部字段名 | 只保留用户能判断作业来源和运行方式的字段。使用中英文标签映射。隐藏端点、注入标记、内部回调、调试 ID 和秘钥相关字段 |
| `JobEventTimelineDialog.tsx` | `JOB_STATUS`、`SCHEMA_CHANGE_*`、`LIFECYCLE_*`、`READER_MESSAGE_DELAYED` | 事件主行映射为“作业状态”“表结构变更”“生命周期变化”“读取延迟”。枚举后缀映射为“新增列”“删除列”“修改列”“开始”“完成”“失败”等 |
| `CheckpointPanels.tsx` | `COMPLETED`、`FAILED`、DDL 事件类型、技术字段 | 状态映射为“已完成”“失败”“进行中”。DDL 事件映射为“新增列”“删除列”“修改列”。原始事件数据只放在已有的明确技术展开区域 |
| `MetricsTrendView.tsx` | `SCHEMA_CHANGE_*`、`LIFECYCLE_*` 和硬编码单位 | 使用共享事件标签函数和 i18n 单位键。主图、Tooltip、顶部摘要一致 |
| 集群和平台页面 | `抓取失败`、`被反压`、`engine.observability`、`external_url`、`preview_sink_jar` | `抓取失败`改为“采集失败”。`被反压`改为“背压”。配置键改为“引擎观测开关”“回调地址”“预览采集插件”等用户能理解的名称 |
| `PlatformTab.tsx` | 过于接近源码的连接器、端点和配置词 | 保留对判断平台状态有用的短标签。低频技术细节放入轻量 `HelpHint` 或技术展开区域 |
| 集群与主机删除确认弹窗及后端删除说明 | `控制面`、`解绑`、`节点登记`、重复描述及与默认行为矛盾的红色按钮 | 删除弹窗只保留一段直白正文；物理机与 K8s Session 未勾选时标题和按钮使用“移除集群 / 仅从 STX 移除”（主按钮），勾选后切换为“删除集群 / 停止并删除集群（或移除并删除部署）”（危险按钮）；同步更新后端 `write_execution.go` |
| 全局 `zh.json` / `en.json` / K8s YAML 模板 / 规范文档 | 70 处 `控制面`、66 处 `control plane`、`伴生` 术语 | 统一替换为 `STX` / `STX 服务端`（英文 `STX` / `STX server`）以及 `附带` / `运行期组件` / `STX Java Proxy 和 stx-preview-sink` |

## 术语表

| 中文 | 英文 | 使用位置 |
| --- | --- | --- |
| 采集失败 | Collection failed | 指标、节点和大盘状态 |
| 背压 | Backpressure | 算子、趋势和热点 |
| 时间窗口 | Time window | 用户可以选择或比较的范围 |
| 速率 | Rate | 所有读写速率 |
| 行/秒 | rows/s | 中文行速率单位 |
| 外部作业 | External Jobs | `task_id=0` 的作业分组和来源 |
| 已清理作业 | Cleared job | 作业记录和墓碑都不存在的历史摘要 |

## 验收标准

- [ ] 四个大盘组件不再直接渲染 `partial_errors.join`，中英文都只显示受控的人话区块名称。
- [ ] 数据量图不显示 `partialHint`、`noDataHint`、`*` 和 `·`。空柱和时间标签行为不变。
- [ ] `volume.hint` 和“十秒对账”说明被删除或压缩为核心信息。
- [ ] `SUBMIT_SPEC_FIELDS` 的用户可见字段有中英文标签。纯内部调试字段不显示。
- [ ] 事件时间线、Checkpoint、趋势图主界面不再裸露 `JOB_STATUS`、`SCHEMA_CHANGE_*`、`LIFECYCLE_*`、`READER_MESSAGE_DELAYED`。技术展开区域的原始数据仍保持可查，但必须明确属于技术信息。
- [ ] 普通页面不出现 `engine.observability`、`external_url`、`preview_sink_jar` 等内部配置键。
- [ ] 用户可见文案统一使用“采集失败”“背压”“时间窗口”。
- [ ] TSX 用户可见位置不再硬编码 `records/s`、`rec/s`、`行/s` 和裸 `/s`。
- [ ] 新增文案门禁可以捕获 `partial_errors.join`、工程指标键、内部配置键和英文速率单位，同时允许合理的源码字段、接口类型、测试夹具和 `s3.bucket` 等合法技术词。
- [ ] 现有剪贴板、帮助提示、品牌、翻译覆盖和无普通注释检查继续通过。
- [ ] 单集群、批量集群、主机删除确认弹窗和后端删除确认说明不再出现 `控制面`、`解绑`、`节点登记`，未勾选与勾选状态在文案和按钮语义上清晰区分。
- [ ] 全站 `zh.json` / `en.json`、非测试 TSX 与文档规范完成 `控制面` / `control plane` 和 `伴生` 清零，并通过静态门禁守卫。

## 规则检查决策

本 PR 本身就是文案门禁加固。新增规则前先把用户可见代码与合法技术上下文分开。规则只扫描 TSX 的 JSX 文本、字符串字面量、i18n 值和明确的用户提示属性，不扫描变量名、接口类型、请求参数、测试原始事件和技术展开数据。

规则建议如下。

- `partial_errors.join` 禁止出现在 TSX。
- `records/s`、`rec/s`、`行/s` 和用户可见的裸 `/s` 禁止出现在 TSX 和 i18n 值。允许测试中用于验证旧问题的字符串，测试必须标记用途并不进入页面。
- `engine.observability`、`preview_sink_jar`、普通页面中的 `external_url` 禁止直接出现在 JSX 文本和 i18n 值。配置编辑器、接口类型和明确的技术展开区域允许。
- 事件枚举只允许出现在映射表、接口类型、测试夹具和技术展开数据，不允许作为普通标签直接渲染。
- `partial_errors` key 映射必须有未知值兜底，不能把原始 key 直接输出。
- `zh.json`、非测试 `.ts/.tsx` 中的 `控制面`、`伴生`、`节点登记` 以及 locale JSON 中的 `control plane` / `control-plane` 均由 `check_copy_conventions.py` 拦截（CLI 参数如 `--control-plane` 和测试文件不误报）。

## 范围外

- 改变后端错误码和 API 字段名称。
- 删除技术展开区域的原始数据。
- 改变 PR 2 的速率算法。
- 改变 PR 1 的外部作业权限和观测资格。
