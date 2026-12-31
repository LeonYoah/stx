# UI 约定

> STX 控制台（`frontend/`）的全局界面、通用组件、交互契约与技术防坑规范。本文件为当前唯一有效的前端 UI 规范，已移除迁移前的旧版 shadcn 样式与过渡期写法。

---

## 1. 页面布局、头部与图标

- **主框架与容器**：`app/(main)/layout.tsx` 提供底部常驻 Dock（`ManagementBar`）、顶部路由进度条（`RouteProgressBar`）与全宽自适应内容区（已含 `pb-28` 避让 Dock）。`app/(main)/*` 单页**严禁**再套自带 `max-w-*` 居中或大 padding 的外层 `container`；控制台业务页根容器统一挂 `.arc-compact`。
- **统一页头与模块图标单一真源**：主页面头部统一使用 `components/common/layout/WorkspaceHeader`，同域切换用 `ModuleNavTabs`，二级页面域用 Arc `TabsList` 放入 `actions`（参考 `MonitoringWorkspace`、`DiagnosticsWorkspace`）。模块图标必须从 `components/icons/semantic.ts` 的 `MODULE_ICONS` 通过 `iconKey` 获取，不在调用方重复挑图标或手写 `h-5 w-5 text-primary` 覆盖；品牌图形统一从 `components/icons/brand` 引入。
- **图标依赖与命名**：业务代码只允许使用 `lucide-react`、`@/components/icons/animated` 与 `@/components/icons/brand`，禁止重新引入 `@tabler/icons-react`；状态图标统一使用 Lucide 新版语义名 `TriangleAlert` / `CircleAlert` / `CircleCheck` / `CircleX` / `CircleHelp`，禁止旧名与 `*Icon` 后缀别名。动作图标统一收敛为 `Pencil` / `RefreshCw` / `Settings` / `SlidersHorizontal` / `MoreHorizontal` / `Globe` / `Clock3`；弹窗详情用 `SquareArrowOutUpRight`、站内跳转用 `ArrowUpRight`、站外链接用 `ExternalLink`、只读预览用 `Eye`。
- **动效图标边界**：动效图标只在用户可触发的高频交互上使用，状态徽标、只读标识、被动展示与结果反馈保持静态 `lucide-react`（TreeView 只读 `Eye` / `Lock` 契约不得改动）。共享实现统一放在 `components/icons/animated/`，不得复制零散 SVG 动效；悬停/聚焦触发必须同时排除 `:disabled`、`[aria-disabled='true']`、`[data-disabled]`，并尊重 `prefers-reduced-motion`。
- **框内几何与小尺寸**：`PanelLeft*` / `PanelRight*` / `PanelBottomOpen` / `SquareTerminal` 等受边框约束的图标，悬停位移不得超过 1.5 SVG 单位；`<=12px` 的多笔画图标应升至 `size-3.5`（14px）或按语义改为 `size-1.5 rounded-full` 状态点，避免糊边。
- **图标选型先确认，再改代码**：新增模块语义或没有既定语义的新图标前，先在已安装的 `lucide-react` 中检索（Arc 无图标集，HeroUI 文档用 Gravity UI），按实际显示尺寸列出至少 3 个候选及取舍原因，等开发者确认后再改；仅用单枚未装库图标时内联 SVG，不引整包。
- **禁用状态光标**：点不了的按钮保持默认箭头，**禁止** `cursor: not-allowed`（避免系统红色禁止图标遮挡按钮）；禁用靠视觉变淡，原因放 `Tooltip` 或 `DisabledReasonTooltip`。
- **侧栏收纳归属**：工作台侧栏展开时，收起按钮放在面板自身标题栏靠近分割线的内侧边缘，不挂在独立的顶部通栏卡片两端；收起后才在顶栏对应侧浮现展开入口（或宽屏保留贴边窄图标条、点击即开即合），避免触发按钮与被控区域空间割裂。

---

## 2. 单层画布、圆角、排版与信息密度

- **单层扁平画布 + `0.5px` 细线（核心视觉约束）**：
  - 详情页、右侧详情栏（`DetailHost`）、Tab 主面板与管理类弹窗一律**压平为单层卡片/画布**，去掉内部多余的嵌套 `<Card>`、`rounded-lg border bg-card shadow-xs`、多余阴影及虚线占位盒。
  - 各信息分组通过统一留白（如 `16px` / 首组 `pb-5`、后续各组 `py-5`、末组 `pt-5`）配合一条 **`0.5px` 细线**（`list-detail.module.css` 的 `.detailSection` / `.detailKvGrid` 或 `border-t-[0.5px] border-border/80` / `border-b-[0.5px] border-border/80`）自然分隔。
  - 画布内嵌表格不额外包一层 `rounded-lg border` 或虚线外框，直接落在画布上并使用 `[&_tr]:border-b-[0.5px] [&_tr]:border-border/70` 分行。
  - 指标条、键值网格与提示文案均保持轻盈无框；单行路径、Maven 坐标、命令摘要、多行日志/代码块用轻底色承托（如 `rounded-md bg-muted/50 px-3 py-2`），不额外套描边或阴影。
- **递进圆角与 Token 一致性**：
  - 容器与控件消费 `--radius-panel`（16px）/ `--radius-control`（14px）/ `--radius-popover`（12px），内层嵌套容器遵循 `inner = outer - padding`（不低于 4px）；状态表达统一用语义 Token 与 `SoftChip` / `NeutralChip` / §9 的 `Badge`，禁止业务组件硬编码 `bg-green-500` / `bg-yellow-500` / 散落色值。
- **排版与原子信息防碎裂**：
  - 计数、版本号、端口、PID、内存、进度、时间等数字字段一律加 `tabular-nums`，防止更新时列宽跳动。
  - 计数、百分比、速率、容量等业务数字使用 `font-sans tabular-nums`，默认 `text-xs`（12px），紧凑布局至少 11px。小号计数避免 `font-mono`，JetBrains Mono 的点零在小尺寸下容易看成 `8`。代码、日志、命令、标识符可保留等宽字体。验收时在 100% 缩放、深浅主题下并排检查 `0` 和 `8`，并在 390px 宽度检查多位数是否被裁切。
  - ID / Key / 路径 / URL / 命令 / 状态胶囊等原子信息**禁止** `break-all` 硬折断；表格列与紧凑详情中的截断文本/路径统一复用 `components/common/layout/TruncatedText`（长路径使用 `mode='path'` 中间省略保留尾部关键段，并按需开启 `copyable` 一键复制），截断胶囊统一复用 `SoftChip`（传 `truncate`）/ `NeutralChip`；两者共享零静止开销的 `useOverflowTooltip`（静止态零 Radix/Portal 实例，仅在溢出后悬停 180ms 弹出主题化浮层），禁止仅靠原生 HTML `title` 属性兜底。单行长文本也可按场景选用 `overflow-x-auto whitespace-nowrap`，或弹性流整体换行（`inline-flex items-center flex-wrap` + `shrink-0 whitespace-nowrap`）。
  - **表格长文本列规范（ESLint 硬门禁）**：固定宽表使用 `<Table className='table-fixed'>` + 明确列宽（`<TableHead className='w-[...]'>`），长文本列单元格加 `overflow-hidden` 并统一使用 `@/components/common/layout` 的 `<TruncatedText>`（单行 `...` 省略 + 悬停 `OverflowTooltipPortal` 展开全部，不换行撑高行高）；确需多行换行时，必须在 `<TableCell>` 上显式同时写 `whitespace-normal break-words`（覆盖底层 `ui/table.tsx` 默认 `whitespace-nowrap`），禁止裸写 `<TableCell className='max-w-*'>` 或仅写 `break-all`/`break-words` 漏写 `whitespace-normal`（已由 `frontend/eslint.config.mjs` 的 `no-restricted-syntax` 守卫静态拦截）。
  - **Radix `ScrollArea` 内截断坑**：`ScrollArea` 内部默认 `display: table; min-width: 100%`，弹性子项只写 `min-w-0 flex-1` + `truncate` 仍会被撑宽；截断子项须用 `w-0 min-w-0 flex-1`（或固定 `max-w-*`），树视口需覆写为 `display: block; min-width: 0`。
- **反噪音与渐进式披露**：
  - 严禁在列表或卡片顶部堆砌静态长说明；各类描述、提示与长文案严格按 §3「描述与提示全局标准」分级选型，同一字段禁止在底部行内说明与 `?` 问号里重复表达。
  - 同一告警只能选择一种呈现方式：toast 或页面内告警二选一，禁止同时弹出并展示；瞬时操作结果用 toast，需要持续上下文或阻断决策的告警用页面内告警。
  - 严禁在单屏内平铺过多同级 Tab（一般 ≤6 个）或把基础属性、重型明细表与表单全量堆叠；关联子视角通过内部 Arc `SegmentedControl`、Drawer 或 Dialog 折叠分流。

---

## 3. 控件语义与浮层分工

- **输入减负与默认值收敛（设计第一优先级的落地口径）**：
  - **能推断的不询问**：系统已持有或可推导的值（上下文已选集群/命名空间、可继承的回调地址、已登记的镜像凭据）自动回填或直接使用，不在表单里重复追问；向导跨步骤保持已填信息，不让用户二次输入。
  - **能安全默认的不留空**：默认值取多数场景的最佳答案且选错代价低（内存规格、副本数、常用端口、超时时长），用户可一键改但不必填；**删除、付费、对外暴露、秘钥明文等无安全默认的决策必须显式选择，不得预勾选、不得替用户默认**。
  - **封闭值域不自由输入**：枚举与受控集合（模式、版本、节点、命名空间）一律用选择控件，用户从可见选项中识别而非凭记忆拼写；自由文本只留给真正开放的值域（名称、路径、注释）。
  - **低频高级项不进主干**：高级/罕见配置收进折叠区、「高级设置」二级入口或向导后续步骤；每个屏幕只保留完成当前这一步所需的最少决策点，其余不抢注意力。
- **选择控件选型（按语义而非外观）**：
  - **即时开关 vs 表单勾选**：`Switch` 仅用于**拨动后立即持久化生效**的设置项（旁置轻量保存态，失败回滚）；需要点底部「保存 / 提交」才生效的布尔选项一律用 `Checkbox`。禁止用两个 Radio 表示开/关。
  - **单选数量规则**：2–5 个固定短选项一律用 Arc `SegmentedControl`（一目了然、一次点击，禁止藏进 `Select`）；**超过 2 个且选项为长文案**（如含英文枚举与括号中文说明的策略项，容易在窄列或弹窗内横向溢出/截断）或 ≥6 项、或选项会动态增长（如集群列表、版本号、主机）用 Arc `Select` / 可搜索 `Combobox`；带说明行的 2–5 个选项用竖排 Radio。
  - **值选择 vs 动作菜单**：选值用 `Select` / `Combobox`（选中后回显当前值）；执行动作（编辑、重启、升级、删除）用 Arc `DropdownMenu`（触发按钮保持原名，不放进表单字段区）。
  - **`StatPillsBar` 已弃用**：新代码严禁使用（仅历史未迁页面暂留，最后一处迁走后删除）。状态筛选统一走 Arc `SegmentedControl`（单选，2–5 项或后端仅接单值）或 Arc `chip-group`（多选，如作业 7 态），严禁将 `StatPillsBar` 用作跨 Tab 跳转或往搜索框写字符串的混杂控件。
- **浮层与确认分级**：
  - `Tooltip`：仅承载单行短提示（约 ≤35 字）与纯文本补充（图标按钮说明、截断全文、禁用原因、单句释义），严禁放可点击操作或可交互内容；共享底座（含 `HelpHint` / `DisabledReasonTooltip`）统一遵循 500ms 悬停延迟 / 400ms 组内切换与 `pointer-events-none`，禁止单点 `delayDuration={0}` 覆盖（已由 `frontend/eslint.config.mjs` 的 `no-restricted-syntax` 拦截）。
  - `<HelpPopover>`（`@/components/common/layout/HelpPopover`，基于 `@uiarc/popover`）：多行解释、风险说明、参数细则、回收/隔离机制采用「Hover 预览 + 点击固定/操作」——桌面鼠标移入 `?` 经过 120ms 防抖自动展开预览，移入内容区保持展开便于阅读与复制，点击 `?` 固定后可稳定操作；触屏与键盘以点击触发为准，`Esc` 或外部点击关闭，严禁用悬停 Tooltip 或 `HelpHint` 模拟多段解释。表单控件下方行内说明最多保留 1 句短话。
  - 二次确认统一使用基于 Arc `Dialog` 的 `ConfirmDialog`（`@/components/common/layout/ConfirmDialog`，自带 `role='alertdialog'`、`.arc-compact`、禁遮罩误关与 `z-[70]!` 浮层层级，覆盖 Drawer `51` 与 Popover/Select `60`），禁止新增 `@/components/ui/alert-dialog` 引入（仅存量老页面暂留，已由 `frontend/eslint.config.mjs` 拦截）。高危、不可逆、批量或跨节点/跨人影响的二次确认必须写清受影响对象与不可逆后果，确认按钮使用**具名动作**（如「停止集群」「删除集群」），禁止泛化的「确定」；用普通 `Dialog` 承载的纯确认应改为 `ConfirmDialog`。全站浮层层级严格遵循 `Arc Drawer / Dialog 51 < Popover / Dropdown / Select 60 < ConfirmDialog / 放大弹窗 / 存量 AlertDialog 70 < Tooltip 90`。
  - Arc `ConfirmMorph`：单条、不可撤回、只涉及自身且有按钮可锚定的轻量行内确认（每行最多锚定 1 个）；能撤回的操作可不确认。**全站禁止 `window.confirm`**。
  - Arc `Dialog`（`@/components/arc/dialog/dialog`）：短表单、独立配置或聚焦查看；内容节点必挂 `.arc-compact`，尺寸显式写 `w-[min(...)]!` / `max-h-[85vh]!`。
  - `DetailHost`（≥1080px 常驻栏 / <1080px 贴边 Arc `Drawer`）：管理列表行详情与长表单标准宿主（禁止新造宿主；`ui/sheet` 只留给审计 `AuditTraceSheet` 等临时覆盖层，主机 `/hosts/[id]` 走列表深链接打开常驻栏，不再用 Sheet-only 详情页；集群列表卡片网格与多 Tab 整页集群详情不硬套 `DetailHost`）。严禁用抽屉做确认弹窗。
  - 独立整页路由：多域重型工作台或需独立分享 URL 的主流程（如单集群深度控制台、三阶段升级流）。
- **未保存脏态拦截**：所有含编辑态的 `Dialog`、`Drawer`、常驻详情栏及 Tab / 子视角切换，统一走 `components/common/layout/UnsavedChangesDialog` / `DirtyCloseDialog`（支持两/三动作、禁用遮罩误点、默认焦点落在安全留守按钮）；仅编辑脏态触发，新建取消直接退出，禁止底栏内联替换条或遮罩硬盖。
- **零写入防呆与结果直达**：带预检的导入、迁移等提交弹窗在待写入项为 `0`（如全部同名跳过）时，必须禁用主提交按钮并在底栏原位说明原因与处理路径，禁止放行空提交导致假成功结果页；真正写入完成后，结果态底栏主动作应直达首个目标项（如「查看导入任务」）。
- **shadcn 弹窗兜底要求**：存量未迁至 Arc 的 `ui/dialog` / `ui/alert-dialog` 底座自带 `sm:max-w-lg`，宽弹窗宽度一律写 `sm:max-w-*`（受 `components/ui/__tests__/dialog-width-classes.test.ts` 门禁保护）；重内容弹窗显式放宽至 `sm:max-w-4xl` 以上并采用 `flex flex-col overflow-hidden` + 内部 `overflow-auto min-h-0 flex-1`。
- **只读长文本与日志**：错误堆栈、节点/升级日志、JSON 样本使用 `components/common/layout/ExpandableTextPanel`（原生双向 `overflow-auto`，放大走 `WorkbenchDialogContent`）或原生双向 `overflow-auto` 容器，**严禁**对长 mono 日志再包 Radix `ScrollArea`。

### 描述与提示全局标准

所有描述、提示与长文案按 **「是否影响当前操作决策 × 信息长度/是否需交互」** 分级选型，不按视觉偏好混用：

| 场景 / 信息类型 | 可见性要求 | 长度与形态 | 标准组件 / 写法 |
| --- | --- | --- | --- |
| **高风险 / 阻断性后果** | 强常驻、不可忽略 | 1–2 句，可带操作 | Arc `Alert`（`components/arc/alert/alert.tsx`） |
| **影响填写的规则 / 实时生效摘要** | 必须常驻可见 | 最多 1 句短话（或动态结果预览） | 表单控件下方行内说明（`description`） |
| **输入格式示例** | 空值时弱提示 | 极短格式示例，填完即消失 | `placeholder`（严禁放规则或必填说明） |
| **按钮不可用原因** | 悬停/聚焦可见 | 1 句原因（≤35 字） | `DisabledReasonTooltip`（`components/common/DisabledReasonTooltip.tsx`） |
| **单句低频概念释义 / 图标名** | 按需披露（500ms 延迟） | 单行纯文本（≤35 字；`t()` 文案长度由 `scripts/check_copy_conventions.py` 按中文 locale 静态拦截） | `HelpHint`（`components/common/HelpHint.tsx`）或 Arc `Tooltip` |
| **多段说明 / 参数细则 / 需复制或含链接** | 按需披露（120ms Hover 预览 + 点击固定） | ≥2 行、分段、带标题或可复制 | `HelpPopover`（`components/common/layout/HelpPopover.tsx`） |
| **列表/详情单行超长数据** | 溢出时自动披露 | 单行省略（路径支持 `mode='path'` 中间省略）+ 可选复制 | `TruncatedText`（`components/common/layout/TruncatedText.tsx`） |
| **只读大段长文本 / 日志 / JSON** | 固定高度滚动 + 弹窗放大 | 多行等宽文本 + 一键复制 | `ExpandableTextPanel`（`components/common/layout/ExpandableTextPanel.tsx`） |

**五条强制约束**：
1. **能自解释就不写提示**：标签本身已说清的字段（如“集群名称”“备注”）不加问号或底部说明。
2. **同一字段二选一，禁止重复表达**：底部行内说明与 `?` 问号不讲同一件事；只要底部已有实时生效摘要或规则说明，即去掉 `?`；仅当「底部 1 句结果摘要 + `?` 里深层机制/边界细节」明确互补时才允许共存。
3. **影响填写的规则不藏进 `?`**：魔法值（如 `0` 表示不限制）、取值范围、生效条件，优先通过控件形态消灭（开关 / 预设下拉枚举），其次写进常驻底部 1 句说明，不得只藏在悬停提示里。
4. **`placeholder` 只放格式示例，不放规则**：用户输入后 placeholder 会消失，校验规则与含义不得只依赖 placeholder。
5. **长短提示硬切边界**：单行纯文本 ≤35 字走 `HelpHint` / `DisabledReasonTooltip` / `Tooltip`；多句、含换行、带标题或需复制一律走 `HelpPopover`（`frontend/eslint.config.mjs` 静态拦截 `Tooltip delayDuration={0}` 及 `HelpHint` / `DisabledReasonTooltip` 多行/超长字面量，`scripts/check_copy_conventions.py` 按中文 locale 静态拦截超 35 字与多行文案）。

---

## 4. 列表、筛选、加载、空态与详情分栏

- **单行工具栏（`layout.toolbar`）**：
  - **数据保留 / 清理设置入口**：列表工具栏里的清理或保留设置入口统一为 `layout.toolbarRight` 内的 Arc `Button`（`variant='secondary'` + `size='sm'` + `iconOnly`）+ lucide `CalendarClock` 图标 + `Tooltip` 与 `aria-label`，禁止文字按钮或其他图标（如 `Settings2` / `Eraser`）；通用保留领域直接复用 `components/common/admin/retention/RetentionToolbarButton`，作业实例、巡检记录等专用弹窗也保持同一按钮形态。
  - 保持左对齐，状态/短枚举筛选用 Arc `SegmentedControl`（或 Arc `chip-group`），搜索用 Arc `SearchField`（支持 `/` 快捷键聚焦、`Esc` 清空、Enter 或防抖触发查询且不误触发清空/关闭等次要动作，**不再配冗余的独立「搜索」按钮**），排序与视图切换放右侧 `layout.toolbarRight`。
  - 筛选与页码支持 URL 查询参数双向同步；任意筛选变化重置 `page = 1`；异步拉取必须带请求序号竞态保护（忽略过期响应）。
  - **筛选计数约束**：只有后端（或客户端已持有的**全集**）能给出与列表总数一致的分桶统计时，才在 `SegmentedControl` / `chip-group` 上显示计数（等宽数字、固定最小宽度；危险类 >0 用 `tone='danger'`）；**禁止**仅按当前页条目拼凑与总数矛盾的假状态数字（无全集分桶时展示纯文字分段，如主机分段；令牌用全量计数）。
- **唯一主卡片与零塌陷加载（`TableCard`）**：
  - 带分页或独立加载态的列表统一复用 **`components/common/layout/TableCard.tsx`**（卡片根挂 `data-slot='table-card'`，分页底栏挂 `data-slot='table-card-footer'`）：
    - 首屏无数据时走 `TableSkeletonRows`（加载超过 **300ms** 才显现，显现后至少驻留 **500ms** 防闪烁）；
    - 刷新/翻页保留旧数据与可交互性，只亮顶部 `TableLoadingBar`（一次等待只留一种指示，**禁止**整表加 `opacity-60 pointer-events-none` 压暗禁点）；
    - 请求失败保留已有旧数据，在卡片顶部或卡片内展示错误与「重试」按钮（仅无旧数据时占满卡片）；
    - 独立表单/详情卡首次加载使用同构骨架屏，严禁居中单个 Spinner 替换整卡。
- **空态（Arc `EmptyState`）**：
  - 统一使用 `@/components/arc/empty-state/empty-state`，必须区分「首次无数据（配功能微缩示意与创建主动作）」与「筛选无结果（配一键清空筛选）」；严禁使用虚线边框 + 一行居中灰字占位。
- **分页规范**：分页器整合在 `TableCard` 底部 footer（`border-t bg-muted/10`），统一使用 `@/components/ui/pagination`，左总数/每页条数、右页码，**严禁**在卡片外悬浮孤立分页条，**严禁**使用「上一步 / 下一步」文案。
- **响应式列宽与 `table-fixed` 防溢出**：
  - CSS Grid 表格列使用 `data-*` 属性选择器配合 `@media` 隐藏窄屏列，**禁止**在行节点内联 `--cols` 样式（会覆盖 `@media` 回退导致列错位）。
  - 使用 `table-fixed` 的表格（含 `ui/table`）必须显式声明合理的 `min-w-*`（保障窄屏通过横向滚动承接，不压碎固定列），截断文本所在的 `<TableCell>` 必须加 `overflow-hidden`（`ui/table.tsx` 默认 `whitespace-nowrap` 且不裁剪溢出），内部弹性截断子项挂 `min-w-0 truncate`；**严禁**把多个 `shrink-0` 状态胶囊与双段截断标识挤在同一单列行内导致跨列覆盖（状态胶囊归属到对应的状态/进度列内换行展示）。同时需要限高粘顶表头与横向滚动时，使用单层 `overflow-auto` 外壳并配合 `[&>[data-slot=table-container]]:overflow-visible`，避免双层滚动容器使 `sticky` 失效。
  - 含多 Tab 与右侧操作/分段开关的横条（如弹窗页签栏）必须启用 `flex-wrap gap-y-2`，长分段条外包 `max-w-full overflow-x-auto`，防止中窄屏或英文文案下裁切右侧控件。
- **列表 + 常驻详情分栏（`DetailHost` + #178 克制联动）**：
  - 统一复用 `components/common/layout/DetailHost` + `common/layout/list-detail.module.css`（`.page` / `.pageViewport` / `.split` / `.listCol[data-mcols]` / `.row`）。
  - **联动外观（克制版）**：≥1080px 下 `.split` 存在 `> .rail[data-state='open']` 且本页有 `.rowActive` 时，列表自动退为底层色面板（卡片无框、行线消失、间距收 0）、选中行浮起并与详情栏 10px 凹圆角相接、其余行按距离逐级变淡（不模糊）、工具栏降透明；关闭时播完退出动画再卸载（600ms 兜底）。翻页后本页无选中行时不进入联动。
  - **接入约束**：行必须是 `.tableScroll` 的**直接子元素**，选中行挂 `.rowActive`；`rowHead`、`[data-slot='table-card-footer']` 与 `.tableScroll` 须同卡片。**禁止**在使用 `DetailHost` 的页面中混用 Arc `SortableDataTable`（独立 `<table>` 无法匹配 `.tableScroll > .rowActive` 联动规则，已由 `frontend/eslint.config.mjs` 的 `no-restricted-syntax` 硬门禁拦截）。
  - **名称飞入**：行内名称节点挂 `data-detail-name`，仅在**行点击 / 行内 Enter 打开或切换**时写入 `flyOriginRef`（J/K、头部 `↑↓`、深链恢复不写）；`DetailHost` 配 `nameSlot='title' | 'meta'`；窄屏、`prefers-reduced-motion`、来源与落点文字不一致时自动降级不飞。

---

## 5. 动效、表卡切换与浮动批量条

- **语义缓动与克制时长**：
  - 禁止给整页或列表套用 500–600ms 的慢级联入场动画（不再新增整页 GSAP / Motion stagger 入场）；动效优先服务于状态连续性（`useViewMorph`、#178 联动与名称飞入、按钮图标就地反馈）。
  - 统一时长与曲线：小组件/悬浮/按压 100–200ms、面板/分栏/弹窗 150–300ms；入场与快速落位用 `cubic-bezier(0.22, 1, 0.36, 1)`（`--detail-ease`），退场用 `ease-in` 且短于入场，屏幕内位移/分段滑块用 `ease-in-out`，`linear` 仅用于旋转加载图标与进度条。必须尊重 `prefers-reduced-motion`。
- **表卡切换与共享形变（`ViewToggle` + `useViewMorph`）**：
  - 列表在表格与卡片网格间切换统一用 `components/common/ViewToggle.tsx`（16px 图标 + `ariaLabel`），直接并入卡片头或工具栏右侧。
  - 共享元素形变调用 `lib/animations/view-morph.ts` 的 `useViewMorph(scope)`：同一 item 在双视图使用相同 `part` 锚点生成 `layoutId`，Motion 以 200ms tween 做 FLIP 形变，外层包 `LayoutGroup`，`useReducedMotion` 自动退化。
- **面板与页签切换动效（Arc `Tabs` 与 `SegmentedPanelTransition` 分工）**：
  - 标准页签一律使用 `@/components/arc/tabs/tabs`（自带滑动选中胶囊与 `±8px` 方向面板过渡，**禁止**引入旧版 `@/components/ui/tabs`，由 `frontend/eslint.config.mjs` 的 `no-restricted-syntax` 硬门禁拦截）；在滚动容器内承载 `TabsContent` 时外层加 `overflow-x-clip` 防横向滚动条闪烁，图标与文字并排时在 `TabsTrigger` 内包 `<span className='inline-flex items-center gap-1.5'>`。
  - `SegmentedControl` / `StatPillsBar` 驱动的**多面板 / 多视图切换**（切换后表头列结构、主体组件或空态整体变化，如 `/clusters` 作用域、`K8sAppTemplateDrawer` 子面板、`ClusterDetail` 运行时/运维子视图、`RulesPanel` 集群级/作业级、`/packages`、`/plugins`、首页指标分组、模板库视图等），统一使用 `components/common/layout/SegmentedPanelTransition.tsx`（复用 Arc `Tabs` 同套 `motionTokens`：`±8px` 方向轻推、`0.2s` 淡入、`popLayout`、退场 `inert` 防误点、`useReducedMotion` 自动降级为原位淡入淡出）。
  - 与 `DetailHost` 常驻栏同屏时，`DetailHost` 与 `BatchBar` 必须留在 `SegmentedPanelTransition` 之外，且常驻栏打开态给过渡容器挂 `overflow-visible!` 避免裁切 `#178` 悬浮行阴影；若切面板会触发异步拉取，需按当前 key 对齐/缓存快照，避免新面板滑入瞬间闪现旧作用域行或假空态。
  - **克制边界（不加面板滑动）**：同表状态/时间/日志级别筛选（如主机状态、`CompactTimeFilter`、错误/巡检/日志过滤）、表单或向导内的选项单选、以及跨路由 `ModuleNavTabs` 均不套面板滑动。
- **底部浮动批量操作条（`BatchBar`）与列表多选**：
  - 多选批量操作统一复用 `components/common/layout/batch-bar.tsx`（搭配 `usePagedSelection`），浮于底部 Dock 上方（`bottom-24`）且仅在 `selectedCount > 0`（或展示刚结束的 `result`）时出现（清除收敛为紧凑 X 图标按钮）；**禁止**在表格头部或上方插入占位横条顶高表格；分栏页面与底部分页共存时定位在分页栏上方，不遮挡页码。
  - **表/卡多选一致契约**：表格在 `list-detail.module.css` 首列预留 `24px` 放 `@/components/arc/checkbox/checkbox`（表头全选当前页，响应式 `@media` 同步调整隐藏列的 `:nth-child` 索引）；表/卡切换页面（如 `/clusters`）必须在卡片视图同步提供勾选框；行与卡片的 `onClick` 必须拦截 `[role="checkbox"]` 防止勾选误触打开详情；切换主作用域/Tab（如 `scope`）时自动 `clear()` 选中集合。
  - **批量执行结果语义**：批量确认弹窗必须明确展示选中数量与破坏性影响（高危附加清理如裸机 `forceDelete` 不得预勾选）；不可操作项自动计入 `skipped` 并给出可读提示，不阻塞其余项；执行结束刷新列表并将选中集合收敛为仅保留 `failedIds`，便于一键重试。

---

## 6. 凭据安全与异步引导

- **敏感凭据（Secret / Password / Token）**：查询与列表严禁回显明文（脱敏展示）；编辑框默认留空表示保留原值，仅显式输入新值时覆盖；工作台任务变量密文存 `custom_variables`、类型元数据存 `custom_variable_types`。
- **异步资源引导**：主机接入等涉及异步外部步骤的创建动作，提交后必须接续带一键复制命令与实时心跳侦听的状态闭环向导（如 `HostInstallGuideDialog`）。

---

## 7. 国际化、时间与产品文案

- **单语言与防缺键**：所有可见文案走 `lib/i18n/locales/{zh,en}.json`，**严禁**同屏出现「中文 / English」双语拼接；请求后端本地化文本时显式传 `lang`；后端动态枚举在调用翻译前必须先用 `t.has(key)` 检查，缺失时回落原值或兜底文案（不能靠 `try/catch`）。改动语言包后必须运行：
  ```bash
  cd frontend && pnpm exec vitest run lib/i18n/__tests__/translation-coverage.test.ts
  ```
- **时间显示**：时间格式化一律使用 `lib/timezone`（`formatDateTimeMinuteTz` / `formatDateTimeTz` / `formatTimeTz`），不直接调用 `next-intl` 的 `format.dateTime`，也禁止调用 `new Date(...).toLocale*String()` / `.toLocaleDateString()` / `.toLocaleTimeString()`（已由 `frontend/eslint.config.mjs` 的 `no-restricted-syntax` 静态拦截）。
- **产品语言（不暴露底层实现名）**：界面、提示与错误文案禁止出现 `Prometheus` / `Alertmanager` / `Grafana` / `PromQL`（SeaTunnel 配置键如 `metrics.prometheus.enabled` 除外）；接口实现枚举（`source:"prometheus"`、`reason:"prometheus_unavailable"`）只在代码内映射文案。监控中心面向用户只分 **集群级 / 作业级**（`scope=cluster|job`），底层及诊断自动策略仍保留 `source_type`（`platform_health` / `metric` / `job`）；判断 sync 告警阶段一律看 `alert_id` 的 `sync:` 前缀。

---

## 8. Arc 与 beUI 组件约定

- **安装与许可**：免费 Arc 组件装入 `frontend/components/arc/`（`cd frontend && pnpm dlx shadcn@latest add @uiarc/<name> --yes`），不覆盖 `components/ui/`，不安装 `@uiarc-pro`；beUI 放在 `components/motion/` / `components/charts/`（不覆盖仓库 `lib/i18n/`、`lib/utils.ts`、`lib/ease.ts`）。两类 vendored 文件均须保留 MIT 头、登记 `licenses/third_party_mit_files.txt`。
- **主题与全局半胶囊尺度**：`app/layout.tsx` 引入一次 `@/components/arc/foundation.css`，`ThemeProvider` 的 `ArcThemeAttribute` 同步 `html[data-theme]`。`foundation.css` `:root` 与 `app/globals.css` `.arc-compact` 统一半胶囊控制台尺度（`ConfirmMorph` / `Switch` 保持胶囊；不叠 `corner-shape: superellipse`）：
  - `--radius-control: 0.875rem`（**14px**）、`--radius-panel: 1rem`（**16px**）、`--radius-popover: 0.75rem`（**12px**）、`--control-height-sm: 1.875rem`（**30px**）、`--control-height-md: 2.125rem`（**34px**）；
  - 挂到 `<body>` 下的独立 Portal 表面（如自定义内容节点或抽屉/弹窗内容区）仍推荐显式附带 `.arc-compact` 以保证紧凑密度一致。
- **同一块区域优先统一复用 Arc 组件**：同一行筛选栏、同一个对话框、同一张表里，已有 Arc 封装的交互控件（`Button` / `Input` / `Select` / `Combobox` / `Switch` / `Checkbox` / `SegmentedControl` / `Dialog`）统一走 `@/components/arc/*`；Arc 未封装的控件（如 `Textarea`、`ui/alert-dialog`）以及 §9 的 `ui/badge` 可配合使用。
- **控件选型**：

  | 场景 | 组件 |
  |---|---|
  | 少量选项下拉 | Arc `Select`；2–5 个短选项且互斥的筛选用 `SegmentedControl` |
  | 页签与多面板切换 | 标准页签统一用 Arc `Tabs`（禁止 `@/components/ui/tabs`）；`SegmentedControl` / `StatPillsBar` 驱动的多面板切换搭配 `SegmentedPanelTransition`（同表筛选不加滑动） |
  | 可搜索 / 长列表 / 数量不固定的数据 | Arc `Combobox` |
  | 短提示 / 多行帮助 | 单行短提示（≤35 字）用 Arc `Tooltip`；多行解释/参数细则用 `HelpPopover`（`@uiarc/popover`） |
  | 行内操作 | 统一走 Arc `Button` ghost + `iconOnly`（`MoreHorizontal`）+ Arc `DropdownMenu`（破坏性项 `destructive` + `separatorBefore`，对齐告警中心）；不在表尾手拼零散定制图标按钮组 |
  | 行内轻确认 | Arc `ConfirmMorph`（§3） |
  | 复制文本 | Arc `CopyButton`（`components/arc/copy-button`）；需要自定义触发形态时至少复用 `writeClipboard`（`components/arc/lib/use-copy-feedback`） |
  | 破坏性确认 | `ui/alert-dialog` |
  | 命令面板 | `ui/command`（不要拿它拼可搜索下拉） |
  | 状态标签 | 见 §9 |

- **可访问名称（强制）**：`Select` / `Combobox` 的可见 `label` 可为可选，但**去掉可见标签后必须仍有可见标签或 `aria-label` 之一**，控件不得缺少可访问名称；纯图标按钮同理必须传 `aria-label`（含大盘头部范围选择）。
- **Arc `Select` 弹层自适应宽度与触发器预留（防挤压换行）**：`components/arc/select/select.module.css` 的 `.content` 必须保持 `width: max-content; min-width: var(--radix-select-trigger-width); max-width: min(24rem, calc(100vw - 20px))`，`.item` 保持单行 `white-space: nowrap`（超长文本在 `max-width` 处省略），禁止将 `.content` 宽度锁死等于触发器宽度（受 `components/arc/select/__tests__/select-width.test.ts` 回归门禁保护）；工具栏中的窄 `Select` 触发器也应为最长选中态文案预留足够宽度，避免触发器自身高频出现 `...` 截断。
- **表单控件同行与操作按钮对齐（外层标签 + 内层 `items-center` + `size='md'`）**：
  - `Input` / `Select` / `Combobox` 表单区默认且唯一控件高度为 `--control-height-md`（**34px**）；当它们与 `Button`、`CopyButton` 或 `SegmentedControl`（**38px**）同处一行时，同行操作按钮统一传 `size='md'`（**34px**）；`CopyButton` 默认 `size='sm'`（**30px**）仅用于密集工具栏与卡片头部，与表单控件同行配对时必须传 `size='md'`。
  - **禁止**把自带内部上 `label` + 下 `error/description` 的表单控件直接与裸按钮并排并用 `pt-5` / `sm:pt-5` 等固定顶距硬猜标签高度（实际标签与间距约 `27.6px`，底部 `error/description` 还会把 `items-end` 按钮拽偏），也**禁止**依赖空 `label=''` 占位。
  - **标准结构**：外层放统一排版的 `<label htmlFor={...}>`（或组标题 `<span>`，保持与 Arc 标签一致的 `text-sm font-medium leading-[var(--leading-body)] text-foreground` 与 `8px` 间距，不给内层 `Input`/`Select` 再传 `label`），内层 `flex items-center` / `grid items-center` 仅包裹等高 `34px` 控件与 `Button size='md'` / `CopyButton size='md'`，校验错误与说明文案统一落在内层行下方；若双列表单各自带标题且混排 `SegmentedControl`（`38px`）与 `Input`（`34px`），使用两行网格（`grid-flow-col grid-rows-[auto_auto] items-center`）对齐标签基线并让控件行垂直居中。
- **`SegmentedControl` 跨挂载点共享 `layoutGroup`**：同一逻辑分段开关渲染在两个互斥挂载点时（如「通知渠道 | 投递记录」「巡检记录 | 自动」），两处必须传相同的 `layoutGroup` 字符串，确保选中胶囊跨实例平滑形变而非瞬移。
- **日期范围选择**：全局起止日期走 `components/common/layout/ArcDateRangePicker`（默认 `months={1}`、`maxDate` 用 `useToday()` 避免首帧水合差异、Apply 闭区间写到 `:59.999`）；需分钟精度时开 `withTime`（内置 24h `ClockField`，不用原生 `<input type="time">`）。
- **剪贴板统一入口**：所有复制一律走 `writeClipboard` / Arc `CopyButton`，**禁止**裸调 `navigator.clipboard.writeText`。CopyButton 的 idle 默认、成功与失败反馈文案由组件内部统一走 i18n（`common.copy/copied/copyFailed`），**业务侧不要再传 `copiedLabel`/`failedLabel`**（特殊场景才允许覆盖）；idle 的 `label` 在同屏多个复制按钮并存时用于区分复制对象（如「复制全文」「复制错误」）。违规由双门禁拦截：eslint `no-restricted-syntax`（裸 clipboard、copiedLabel/failedLabel JSX 属性）+ CI `scripts/check_copy_conventions.py`（`make check_i18n` 同步执行），确需覆盖用 `copy-lint:ignore` 行内注明理由——clipboard API 仅在安全上下文（HTTPS / localhost）存在，HTTP+IP 部署时裸调会静默失败甚至同步抛错（连错误 toast 都不弹）。`writeClipboard` 回落用隐藏 textarea + `execCommand('copy')`，且 textarea 必须挂在打开中的 `[role="dialog"]` 内并显式 `focus()`（Radix 焦点圈禁下挂 body 会让选区不进页面选区，`execCommand` 空复制仍返回 true）。验证此类修复要用内网 IP（非 localhost）访问并用 `xclip -o -selection clipboard` 读回真实剪贴板内容。
- **技术防坑**：
  - `localStorage` 状态首帧必须使用服务端一致的默认值，挂载后再同步，避免水合报错。
  - 整页 `html` 状态锁（如拖拽光标 `html[data-studio-resizing]`）必须写在非 CSS Module 文件中，否则 Next 生产构建报错。
  - 引入 Arc CSS Module 的单测依赖 `vitest.config.ts` 中 `css.postcss.plugins: []`。
  - beUI 图表进入视口才播放生长动画；多序列图表显式按语义色板（`TREND_COLORS` / `colorForLabels` / `SERIES_PALETTE`）着色，不依赖 Arc 默认灰阶。
  - **时序折线统一走数据工具与时间窗/刻度/配色契约**：
    - Arc `LineChart` 的时序数据**禁止**手写 `LineChartDatum` / `LineChartSeries`；一律用 `job-detail/metrics-trend-data.ts` 的 `toLineChartData`（单序列也要传语义色，如 `TREND_COLORS.cpu` / `TREND_COLORS.memory`），并**必须透传后端返回的真实时间窗 `window?: {startMs, endMs, stepSeconds}`**（无采样时段保留 `undefined` 自然断线，严禁 `?? 0` 假填，避免时间轴被压缩或拉出假 0 线）。
    - **横轴刻度统一走 `lib/timezone`**：全站所有图表 X 轴刻度统一使用 `createAxisTickFormatter` / `formatAxisTick`（按跨度自适应 `HH:mm` / `MM/DD HH:mm` / `MM/DD` / `YYYY/MM/DD` 并复用模块级 `Intl.DateTimeFormat` 缓存）；**禁止**对 `formatDateTimeMinuteTz` / `formatDateTimeTz` 硬截取 `.slice(-5)`，也**禁止**在图表与业务组件内直接调用 `new Intl.DateTimeFormat(...)`（已由 `frontend/eslint.config.mjs` 的 `no-restricted-syntax` 静态拦截）。
    - **多实例多指标内存图统一走语义色板**：同一张内存图并列多节点/容器内存与 JVM 堆等实线序列时，必须使用 `@/components/common/observability/memory-chart` 的 `allocateMemorySeriesColors` 按「实例 × 指标类型」分配互不撞色的语义色板，禁止把多条实线硬编码到同一色值或与同节点堆内存共用同一颜色。
    - 作业详情内的趋势卡片复用 `MetricsTrendView` 导出的 `TrendSection`（标题 + 单位）；字节、内存类刻度只输出数字并把单位放在 `TrendSection` 的 `unit`，避免 `762.9 MB` 这类长刻度撑出横向滚动。同一面板在「快照 / 趋势」子视图按职责拆分（快照放峰值与实时明细，趋势放折线），不得整块重复挂载。K8s App 作业资源趋势按 `k8s_resource_summary.samples[].pods[].key`（`master`、`worker-N`）每个 Pod 一条线、`colorByTable` 配色、不画总量线；历史样本没有 `pods` 时回退为作业汇总单线。
  - `/monitoring` 旧子路由与旧参数重定向并收敛至 `/monitoring?tab=alerts|rules|notify`。

---

## 9. 状态标签（Badge）

- **保留原本 shadcn `ui/badge` 不动**：列表、详情与卡片里的状态标签及中性标签继续沿用 `@/components/ui/badge`，不做向 Arc `Badge` 的批量替换，也不修改 `components/ui/badge.tsx` 本身。
- **已有 Arc `Badge` 维持现状**：工作台定时侧栏、作业详情、升级向导以及 `SegmentedControl` / `chip-group` 计数处已使用的 Arc `Badge` 保持不动。
- **一致性与深色可读性**：同一域内配色与尺寸保持统一；新增或顺手修改时必须同时带好浅色与 `dark:` 对比度变体。
- **文案走 next-intl**：未知后端状态值用 `t.has()` 兜底。
- **K8s Pod 状态与阶段徽章**：禁止在组件内手写 `pod.ready` 二分标红或 `pod.ready && pod.phase === 'Running'` 这类漏判终态的内联判断（已由 `frontend/eslint.config.mjs` 的 `no-restricted-syntax` 硬门禁拦截）；必须统一复用 `frontend/lib/k8s-pod-status.ts`（`resolveK8sPhaseTone` / `isK8sPodReadyHealthy` / `isK8sPodAbnormal` / `getK8sPodBadgeTone`），确保 `Succeeded` / `Finished` / `Success` 呈绿色且不落入异常筛选。

---

## 10. 控制台首页（监控大盘 + 全局作业列表）

> 本节为大盘既定布局契约，迁移类任务不得借故重排。`HomeDashboard` 头部 Combobox 若清理历史 `[&_label]:sr-only`，须保留可见 label 或 `aria-label`（§8）。

- **结构**：`app/(main)/dashboard/page.tsx` 只装配 `HomeDashboard`（`components/common/dashboard/`）。顶部 `WorkspaceHeader`（操作区放范围选择与刷新）→ `KpiStrip` 指标条 → 「需要处理」横条 → Arc `Tabs`（集群 / 作业 / 主机 / 平台 / 作业列表）。页签、范围（`cluster`）与列表筛选写在 URL（`useDashboardQuery`）。区块页签按内容宽度：Arc `listShell` 是 `inline-flex`，在 `flex-col` 父级里外包 `<div className='flex'>`。
- **头部集群范围**：Arc `Combobox`（集群名不固定，需搜索）。`label` 可选；去掉历史 `[&_label]:sr-only` 后必须保留可见标签或 `aria-label`（§8）。`data-testid='home-scope'` 透传到输入框；`all` → `clusterId: undefined`；当前 `cluster` 不在已加载列表时保留 `clusterFallback`。
- **指标条（`KpiStrip`）**：一底板 7 格，格间「右 + 下」1px inset 分隔（`DASHBOARD_CELL_DIVIDER`）；数字 24px 量级；`tone` 只染数字：失败 / CDC 超阈 / 严重告警 / 集群异常 → danger，仅降级 → warning。涨跌符号只给「越大越好」的写入速率。首屏用 `KpiStripSkeleton`。
- **面板层级（`DashboardPanel`）**：`primary` / `secondary` 两档；`empty` 收成 `h-11` 矮条；`flush` 去内边距用于指标页签行与表格。
- **吞吐页签（`ThroughputTabs`）**：读 / 写 × 行 / 字节 4 格驱动 `BrushChart`，**不再**使用分段控件；与 `ClusterScopeStrip` 共用 `use-roving-keys.ts`。
- **集群范围条（`ClusterScopeStrip`）**：替代大圆角 `RadioCards`；底板 + 分隔线格子，`radiogroup` + roving tabindex，选中格顶部 accent 色条；保留健康徽标与节点 / 运行 / 堆 / 告警说明。
- **作业列表**：**不要**恢复已删除的「全部 / 正式 / 预览」运行类型分段控件；状态筛选保留现状（`StatPillsBar`，计数来自 `with_counts`），后续迁移时按 §3 统一走 `chip-group` 多选。详情就地走 `JobDetailHost`，不复刻工作台整页。
- **作业恢复**：作业大盘与调试工作台的单个和批量恢复属于同一流程，必须共用 `JobRecoverConfirmDialog`、`job-recovery.ts` 的版本与执行后端判断、默认模式 `AUTO` 和 `restore_mode` 参数映射。批量预览和执行必须按同一规则统计并跳过不兼容作业。
- **需要处理**：无事项时只渲染无框单行文字，不留空边框。
- **图表选型 / 配色 / 时间窗 / 轮询 / 空态 / 产品文案**：延续既有大盘约定（一个指标一种图；`colorForLabels` / `SERIES_PALETTE`；自定义窗口写 URL `start`/`end`，前端截取 366 天；`usePolledResource` 30s；`TrendEmptyState` 按 `reason` 区分；界面不出现底层实现名）。
- **平台页签**：`tab=platform`，主体 `PlatformTab`；快照 `getPlatformSnapshotSafe()`；降级用 `TrendEmptyState`；Agent 表用 `StudioTable`。

---

## 11. 提交前检查

- [ ] 设计第一优先级落地：表单与流程中系统能推断的字段未重复询问；有安全默认的字段已预置默认值（高危/付费/暴露类无预勾选）；封闭值域用枚举选择控件而非自由输入；低频高级项收进折叠或后续步骤，首屏决策点最少。
- [ ] 业务页根容器挂 `.arc-compact`，未使用冲突的外层 `max-w-*` 容器；头部用 `WorkspaceHeader` 且图标与 Dock 对齐；新/改图标已列出候选并经确认。
- [ ] 详情页、右侧详情栏与管理类弹窗均压平为单层画布 + `0.5px` 细线分隔，无嵌套 `<Card>`、无冗余阴影与虚线占位盒；原子字段有防被迫换行保护（`ScrollArea` 内截断用 `w-0 min-w-0 flex-1`）。
- [ ] 控件与浮层语义准确：`Switch` 即时生效、表单布尔用 `Checkbox`、2–5 短选项用 `SegmentedControl`、`Select`/`Combobox`/纯图标按钮具备可见标签或 `aria-label`、同一区域控件统一（`ui/badge` 豁免）、表单同行操作按钮使用 `size='md'`（`34px`）配外层标签 + 内层 `items-center`（禁止 `pt-5` 猜高度）、弹层走 `--radius-popover`；同一告警只选 toast 或页面内告警一种呈现；`Tooltip` / `HelpHint` 仅承接 ≤35 字纯文本并遵循 500ms 悬停延迟 / 400ms 组内切换与 `pointer-events-none`（无单点 `delayDuration={0}` 覆盖），多段解释或含操作项走 `HelpPopover`；同一字段底部说明与 `?` 不重复表达，影响填写的规则与魔法值不藏进 `?`，`placeholder` 只放格式示例；高危确认用具名动作 `AlertDialog`（无 `window.confirm`）；编辑态离开走 `UnsavedChangesDialog` / `DirtyCloseDialog`。
- [ ] 响应式与防溢出：`table-fixed` 表格声明了 `min-w-*` 且截断列挂 `overflow-hidden`（无 `shrink-0` 胶囊越界压到相邻列），多 Tab / 右侧分段栏允许 `flex-wrap`，在宽/中/窄屏下均无列重叠或控件裁切。
- [ ] **页面与复杂面板 `kubai-design-tips` 自审查（长期约束）**：每新增或大幅改版一个前端页面、弹窗或复杂面板，提交前必须执行一次 `kubai-design-tips` skill 自审查（核查浮层分工 009、悬停时机 025、选择控件 020、加载/空态 017/022、缓动连续性 011/015 及多宽度响应式表现），确认无列溢出、控件裁切或交互噪音后再提交。
- [ ] 列表工具栏的清理 / 数据保留入口均为 `CalendarClock` 图标按钮（`iconOnly` + `Tooltip` + `aria-label`），与其他列表一致。
- [ ] 列表页采用单行左对齐工具栏（Arc `SearchField` 支持 Enter、无冗余「搜索」按钮）+ `TableCard`（300/500ms 骨架、刷新保留旧数据可交互只亮 `TableLoadingBar`、卡片内错条重试、区分场景的 Arc `EmptyState`、底部分页）；不新引入 `StatPillsBar`，无按当前页拼凑的假状态计数；筛选/页码同步 URL 并具竞态保护。
- [ ] 列表 + 详情分栏复用 `DetailHost` 与 #178 联动约束；表/卡切换用 `ViewToggle` + `useViewMorph`；标准页签统一用 Arc `Tabs`（无 `@/components/ui/tabs`），多面板 `SegmentedControl` 切换统一套 `SegmentedPanelTransition`（同表筛选不加滑动）；多选批量条用底部浮动 `BatchBar` + `usePagedSelection`（`24px` 首列 & 卡片 Checkbox 均拦截 `[role="checkbox"]` 防误触、切 Scope 清空选择、高危 `forceDelete` 默认不预勾、仅保留失败项重试）；互斥挂载的 `SegmentedControl` 传共享 `layoutGroup`。
- [ ] 状态标签保留原本 `@/components/ui/badge`（或既有 Arc `Badge`），兼顾浅/深色对比度；K8s Pod 状态徽章与过滤统一走 `frontend/lib/k8s-pod-status.ts`（禁止手写 `pod.ready` 漏判 `Succeeded`）。
- [ ] 数值统一 `tabular-nums`，路径/标识符/日志无 `break-all` 硬折；长文本表格列用 `table-fixed` + `<TruncatedText>` + `overflow-hidden`（或显式 `whitespace-normal break-words`），长 mono 日志不包 Radix `ScrollArea`；Arc `Tooltip` 仅限 ≤35 字单行短提示，多行帮助用 `<HelpPopover>`，行内副标题最多 1 句短话；Arc 弹窗显式声明宽度（`w-[min(...)]!`）且 Portal 节点挂 `.arc-compact`（存量 shadcn 弹窗宽度写 `sm:max-w-*`）。
- [ ] 敏感凭据不回显明文、编辑留空保留原值；异步资源创建后有心跳闭环向导。
- [ ] 中英文文案完整且单语展示，动态后端值先 `t.has()` 检查，`translation-coverage.test.ts` 通过；时间走 `lib/timezone`；无底层实现名泄露。
- [ ] 未新增普通代码注释且已清理编辑文件中的旧注释（仅保留 License 头与 linter/类型指令）；vendored 组件保留 MIT 头。
- [ ] 大盘保持 `KpiStrip` / `ThroughputTabs` / `DashboardPanel` / `ClusterScopeStrip`，且未恢复「全部/正式/预览」分段；指标条涨跌符号仅用于「越大越好」的写入速率。
