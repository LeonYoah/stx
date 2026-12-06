# STX 全局图标体系统一、部分更换与微动效全面铺开

## 1. 背景与现状

此前在 PR #241（`feat/workbench-animated-icons`）中，已经在底部 Dock 和数据同步工作台接入了基于 `lucide-react` 24×24 原生描边的纯 CSS GPU 微动效图标方案（`frontend/components/icons/animated-icons.tsx` + `animated-icons.module.css`）。对 `frontend/` 非测试源码全量盘点后，发现全站图标仍存在以下系统性问题：

1. **冗余图标依赖**：`@tabler/icons-react` 整包依赖仅被 1 处使用（`frontend/components/ui/floating-dock.tsx` 的 `IconLayoutNavbarCollapse`）。
2. **微动效覆盖断层与单文件膨胀**：`animated-icons.tsx`（802 行）与 `animated-icons.module.css`（699 行）目前仅覆盖 Dock 与工作台，集群、主机、安装包、插件、监控告警、诊断巡检、审计、用户管理等 11 个业务域均为静态图标；继续往单文件追加会迅速超过 2000 行。
3. **Lucide 命名与别名分裂（79 个非 Arc 业务文件）**：
   - 状态图标混用旧名与新版前缀：`AlertTriangle`(28) 与 `TriangleAlert`(2)、`AlertCircle`(17) 与 `CircleAlert`(3)、`CheckCircle2`(24) 与 `CheckCircle`(4) 与 `CircleCheck`(2)、`XCircle`(15) 与 `CircleX`(3)、`HelpCircle`(9)；而仓内 Arc UI（`components/arc/`）已全面使用 Lucide 新版前缀。
   - 15 个带 `*Icon` 后缀的别名与基础名混用（`SearchIcon`、`CalendarIcon`、`LogOutIcon`、`BarChartIcon`、`GithubIcon`、`XIcon`、`CheckIcon`、`ChevronDownIcon`、`ChevronUpIcon`、`ChevronLeftIcon`、`ChevronRightIcon`、`CircleIcon`、`PanelLeftIcon`、`SunIcon`、`MoonIcon`）。
4. **同义动作图标不统一**：
   - 编辑：`Pencil`(10)、`Edit3`(3)、`Edit`(2)、`PencilLine`(1)。
   - 刷新与重试：`RefreshCw`(36)、`RotateCcw`(13)、`RotateCw`(3)。
   - 配置与筛选：`SlidersHorizontal`(6)、`Settings`(3)、`Sliders`(2)、`Settings2`(1)。
   - 更多操作：`MoreHorizontal`(17) 与 `MoreVertical`(1)。
   - 时钟：`Clock`(9) 与 `Clock3`(1 + 工作台)。
   - 糊边地球残留：`Globe2` 在 `frontend/components/common/sync/GlobalVariablesSidebarPanel.tsx:237` 仍有 1 处。
5. **导航域图标与文档规范脱节**：
   - 底部 Dock 的「数据同步工作台」使用 `BugPlay`（语义偏 Debug），与数据同步工作台定位不符。
   - 插件在代码中为 `Puzzle`、`ui-conventions.md` §1 记为 `Boxes`；审计在代码中为 `ScrollText`、文档记为 `FileText`；首页为 `STXMark`、文档记为 `LayoutDashboard`。
   - 部分页面 `WorkspaceHeader`（如 `PluginMain.tsx`、`SystemUpgradeMain.tsx`）手动传 `h-5 w-5 text-primary`，与其他页面写法不一致。
6. **12px 密集图标糊边**：全站共有 199 处 `<=12px`（`size-3` / `h-3 w-3` / `size-2.5`）图标，其中包含 `Activity`、`Eye`、`Pencil`、`Server`、`Cpu`、`HardDrive`、`Wrench`、`Crown` 等多笔画图形，小尺寸下笔画粘连。

---

## 2. 前置依赖与分支基线

- **前置 PR**：PR #241（`feat/workbench-animated-icons`）。
- 实施代理启动前先确认 PR #241 是否已合入 `main`：
  - 若已合入，直接基于最新 `origin/main` 拉取功能分支实施；
  - 若尚未合入，基于 `origin/feat/workbench-animated-icons` rebase 到最新 `origin/main` 后开展实施，确保不丢失 PR #241 中工作台与 Dock 的全部改动。

---

## 3. 已拍板的全部设计决策（无需再确认）

| 决策项 | 最终结论 |
| --- | --- |
| 底部 Dock「数据同步工作台」主图标 | **`SquareTerminal`**（替换 `BugPlay`，悬停时 `>` 轻右移 + 下划线光标轻闪） |
| 移动端 Dock 折叠按钮 | **`PanelBottomOpen`**（替换 `@tabler/icons-react` 的 `IconLayoutNavbarCollapse`，随后卸载 `@tabler/icons-react`） |
| 模块图标规范对齐 | 首页 `STXMark`、工作台 `SquareTerminal`、插件 `Puzzle`、审计 `ScrollText`、时钟 `Clock3`；同步更新 `.trellis/spec/frontend/ui-conventions.md` §1 |
| 状态图标命名体系 | **全部切换至 Lucide 新版前缀**：`TriangleAlert`、`CircleAlert`、`CircleCheck`、`CircleX`、`CircleHelp`（与 `components/arc/` 保持一致） |
| 边缘图标口径 | `Eraser`（作业清理弹窗 1 处，语义明确为「清空历史」）与 `Wrench`（主机角色/K8s 修复提示 2 处，语义明确为「维护/修复」）保留原图标，仅将 `<=12px` 处升至 `14px` |
| 防回退规则检查 | 启用：在 `frontend/eslint.config.mjs` 增加 `no-restricted-imports` 规则检查（豁免 `components/arc/**`）+ 更新 `ui-conventions.md` + 补充 `components/icons/animated/__tests__/` 契约测试 |
| 推进节奏 | **全面推进**：在单次实施任务内按 M1 → M4 完整实施（不留半成品过渡态） |

---

## 4. 目标架构设计

### 4.1 三层图标体系

1. **Layer 1：静态与品牌底座**
   - 唯一 UI 图标库：`lucide-react`（彻底移除 `@tabler/icons-react`）。
   - 品牌与生态图标归口 `frontend/components/icons/brand/`（迁移现有 `logo.tsx` 并在旧路径保留兼容性重导出或同步更新引用）。
   - 被动/非交互场景保持静态 `lucide-react`：状态反馈图标（`TriangleAlert`、`CircleAlert`、`CircleCheck`、`CircleX`、`CircleHelp`、`Info`）、表单前缀、面包屑分隔符、只读徽章、文件树节点类型图标、`Loader2` 加载旋转。
2. **Layer 2：模块化微动效交互层（`frontend/components/icons/animated/`）**
   - 拆分原单体 `animated-icons.tsx` / `animated-icons.module.css`：
     ```text
     frontend/components/icons/
     ├── animated/
     │   ├── base.tsx                # BASE_SVG_PROPS、AnimatedIconProps
     │   ├── motion.module.css       # 通用触发器、keyframes、prefers-reduced-motion
     │   ├── navigation.tsx          # 全站导航图标（含 SquareTerminal、PanelBottomOpen、Puzzle、ScanSearch、Terminal、KeyRound、Server 等）
     │   ├── actions.tsx             # 全站高频按钮动作（含 SlidersHorizontal、ArrowUpRight、SquareArrowOutUpRight、LogOut 等）
     │   ├── workbench.tsx           # 工作台专属图标（Activity、Share2、CloudUpload、FileStack、Tags、Braces、Panel* 等）
     │   ├── index.ts                # 统一出口
     │   └── __tests__/
     │       └── animated-icons.test.tsx
     ├── semantic.ts                 # MODULE_ICONS 单一真源（页头静态版 + 导航动效版）
     └── animated-icons.tsx          # 轻量 re-export `./animated`（或全站切完后删除并统一从 `@/components/icons/animated` 导入）
     ```
   - **动效硬约束**：
     - 仅用于**可点击交互元素**（导航、工具栏按钮、表格行操作、下拉/右键菜单项、弹窗/抽屉主操作按钮）。
     - 触发器统一屏蔽禁用态：`button:not(:disabled):not([aria-disabled='true']):hover`、`:focus-visible`、`a:hover`、`[data-icon-hover]:hover`、`[role='menuitem']:not([data-disabled]):hover`、`[role='menuitem']:not([data-disabled])[data-highlighted]`。
     - `24×24` 视口缩至 `14px–16px` 时，常规位移 `2.2–3.0` 单位或采用旋转/描边动画；**框内受限几何**（如 `PanelLeft*`、`PanelRight*`、`PanelBottomOpen`、`SquareTerminal` 内部符号）位移必须控制在 `<=1.5` 单位，严禁悬停时触碰或越过外框。
     - 全局遵循 `@media (prefers-reduced-motion: reduce) { .svg * { transition: none !important; animation: none !important; transform: none !important; } }`。
     - 所有源文件严禁普通代码注释，新增 `.tsx` / `.css` 文件必须包含 Apache 2.0 License 头。
3. **Layer 3：语义注册与尺寸阶梯（`frontend/components/icons/semantic.ts`）**
   - 建立 `MODULE_ICONS` 统一映射表，供 `ManagementBar`、`WorkspaceHeader`、`ModuleNavTabs` 与上手引导（Onboarding）共同消费：
     - `dashboard`: `STXMark`（品牌图，`iconTint={false}`）
     - `workbench`: `SquareTerminal`
     - `clusters`: `Layers`
     - `hosts`: `Server`
     - `packages`: `Package`
     - `plugins`: `Puzzle`
     - `monitoring`: `BellRing`
     - `diagnostics`: `ScanSearch`
     - `audit`: `ScrollText`
     - `commands`: `Terminal`
     - `users`: `Users`
     - `tokens`: `KeyRound`
     - `retention`: `CalendarClock`
     - `config`: `Settings`
     - `selfUpgrade`: `ArrowUpCircle`
   - **四档尺寸阶梯**：
     - `20px`（`size-5`）：`WorkspaceHeader` 页头主图标——由 `WorkspaceHeader.tsx` 图标容器统一控制 `[&_svg]:size-5` 与主色，移除 `PluginMain.tsx`、`SystemUpgradeMain.tsx` 等调用方手写的 `h-5 w-5 text-primary`。
     - `16px`（`size-4`）：标准按钮、侧栏图标轨、弹窗标题图标、常规菜单项。
     - `14px`（`size-3.5`）：紧凑工具栏、`ModuleNavTabs`、表格行内操作按钮、状态胶囊——作为**多笔画图标的最小允许尺寸**。
     - `<=12px`（`size-3`）：**仅允许极简几何**（`Chevron*`、`Check`、`X`、`Plus`、`Loader2`）；其余多笔画图标在 `<=12px` 位置一律升级为 `size-3.5`（14px）或改用 `size-1.5`（6px）语义圆点。

---

## 5. 全站替换与收口清单

### 5.1 依赖与导航更换

| 位置 | 替换前 | 替换后 | 说明 |
| --- | --- | --- | --- |
| `frontend/components/ui/floating-dock.tsx` | `IconLayoutNavbarCollapse`（`@tabler/icons-react`） | `AnimatedPanelBottomOpenIcon` | 随后从 `frontend/package.json` 与 `frontend/pnpm-lock.yaml` 卸载 `@tabler/icons-react` |
| `frontend/components/common/layout/ManagementBar.tsx` | `AnimatedBugPlayIcon` | `AnimatedSquareTerminalIcon` | 同步在 `animated/navigation.tsx` 替换/移除不再使用的 `AnimatedBugPlayIcon` |
| `frontend/components/common/layout/ManagementBar.tsx` | `BarChartIcon` / `LogOutIcon` / `GithubIcon` | `BarChart3` / `AnimatedLogOutIcon` / `Github` | 消除 `*Icon` 后缀并为退出登录补微动效 |
| `frontend/components/common/plugin/PluginMain.tsx` 等 | `<Puzzle className='h-5 w-5 text-primary' />` | `<Puzzle />`（或 `MODULE_ICONS.plugins`） | 尺寸与颜色统一交由 `WorkspaceHeader` 容器控制 |

### 5.2 高频动作与语义收口（非 Arc 业务源码）

| 语义类别 | 拟替换图标（现状处数） | 统一目标 | 说明 |
| --- | --- | --- | --- |
| 编辑 / 重命名 | `Edit`(2)、`Edit3`(3)、`PencilLine`(1) | `Pencil`（交互按钮用 `AnimatedPencilIcon`） | 涉及 `TroubleshootingMemoryCenter.tsx`、`TroubleshootingMemoryCard.tsx`、`markdown/Editor.tsx`、`LoginBrandPanel.tsx` 等 |
| 刷新 / 重新检测 | `RotateCw`(3) | `RefreshCw`（交互按钮用 `AnimatedRefreshCwIcon`） | 涉及 `ClusterPrecheckStep.tsx`、`ClusterDeployStep.tsx`、`K8sNodesPanel.tsx` |
| 通用设置 | `Settings2`(1) | `Settings`（交互按钮用 `AnimatedSettingsIcon`） | 涉及 `RuntimeAdvancedConfigCard.tsx` |
| 筛选 / 参数调优 | `Sliders`(2) | `SlidersHorizontal`（交互按钮用 `AnimatedSlidersHorizontalIcon`） | 统一横向滑块图标 |
| 更多操作 | `MoreVertical`(1) | `MoreHorizontal`（交互按钮用 `AnimatedMoreHorizontalIcon`） | 涉及 `motion/table/row-handle.tsx` |
| 全局 / 全球 | `Globe2`(1) | `Globe`（交互按钮用 `AnimatedGlobeIcon`） | 涉及 `GlobalVariablesSidebarPanel.tsx:237` |
| 时钟 / 定时 | `Clock`(9) | `Clock3`（交互按钮用 `AnimatedClock3Icon`） | 统一表盘三点钟造型与 360°/60° 走针动效 |
| 详情 / 跳转 / 外链 / 预览 | 混用区域 | 弹窗/抽屉详情：`SquareArrowOutUpRight`；站内跳转：`ArrowUpRight`；站外链接：`ExternalLink`；只读预览：`Eye` | 按四分界逐项核对列表操作列与卡片入口 |

### 5.3 状态图标与 `*Icon` 后缀全量切换（79 个非 Arc 文件，静态 Lucide）

以下目标名称均已在当前安装的 `lucide-react@0.511.0` 中验证存在：

- **状态图标全面切至 Lucide 新版前缀**：
  - `AlertTriangle` (28) → `TriangleAlert`
  - `AlertCircle` (17) → `CircleAlert`
  - `CheckCircle2` (24) & `CheckCircle` (4) → `CircleCheck`（注意原 `CheckCircle` 为开口圆对勾，`CircleCheck` 统一为闭合圆居中对勾）
  - `XCircle` (15) → `CircleX`
  - `HelpCircle` (9) → `CircleHelp`
- **清理全部 `*Icon` 后缀别名**：
  - `SearchIcon` (2) → `Search`
  - `CalendarIcon` (1) → `Calendar`
  - `LogOutIcon` (1) → `LogOut`（或 `AnimatedLogOutIcon`）
  - `BarChartIcon` (1) → `BarChart3`
  - `GithubIcon` (1) → `Github`
  - `XIcon` (2) → `X`
  - `CheckIcon` (3) → `Check`
  - `ChevronDownIcon` (2) → `ChevronDown`
  - `ChevronUpIcon` (1) → `ChevronUp`
  - `ChevronLeftIcon` (1) → `ChevronLeft`
  - `ChevronRightIcon` (2) → `ChevronRight`
  - `CircleIcon` (1) → `Circle`
  - `PanelLeftIcon` (1) → `PanelLeft`
  - `SunIcon` (1) → `Sun`
  - `MoonIcon` (1) → `Moon`

### 5.4 `<=12px` 多笔画糊边清理

扫描全站 `size-3` / `h-3 w-3` / `size-2.5` 使用点（非 `Chevron*` / `Check` / `X` / `Plus` / `Loader2`）：
- 多笔画图标（如 `Activity`、`Eye`、`Pencil`、`Server`、`Cpu`、`HardDrive`、`Wrench`、`Crown`、`Clock3`、`ExternalLink`、`Copy`、`RefreshCw`、`RotateCcw`、`Play`、`Square`、`Tag`、`Code2`、`TriangleAlert`、`CircleAlert`、`CircleCheck`、`CircleX`、`CircleHelp`）按容器语义升至 `size-3.5`（14px），或对纯状态指示（如无操作含义的集群/在线标记）改为 `size-1.5 rounded-full` 语义圆点。

---

## 6. 全站微动效铺开范围

除工作台与 Dock 外，按以下优先级覆盖全站高频交互位：

1. **公共壳层与通用组件（改一处覆盖 10+ 页面）**：
   - `ManagementBar.tsx`、`floating-dock.tsx`（含 `SquareTerminal`、`PanelBottomOpen`、`LogOut`）
   - `ModuleNavTabs.tsx`（各业务域顶层切换 Tab 图标）
   - `RetentionToolbarButton`（`CalendarClock`）
   - `ViewToggle.tsx`（表格/卡片切换图标）
   - `DetailHost` 关闭/展开/外链按钮、`TableCard` 刷新/重试按钮、`BatchBar` 批量操作按钮
2. **核心业务页面高频交互按钮**（刷新、新建、编辑、删除、启停、重启、下载、上传、详情、更多菜单、筛选）：
   - 集群管理与详情（`components/common/cluster/**`）
   - 主机管理（`components/common/host/**`）
   - 安装包与插件（`components/common/installer/**`、`components/common/plugin/**`）
   - 监控告警与诊断巡检（`components/common/monitoring/**`、`components/common/diagnostics/**`）
   - 审计日志、命令历史与用户/令牌/保留策略管理（`components/common/audit/**`、`components/common/admin/**`）

---

## 7. 配套防回退规则检查

1. **ESLint 静态拦截（`frontend/eslint.config.mjs`）**：
   - 针对 `frontend/` 业务代码（显式豁免 `components/arc/**` 第三方 vendored 源码）配置 `no-restricted-imports`：
     - 禁止导入 `@tabler/icons-react`，提示改用 `lucide-react` 或 `@/components/icons/animated`。
     - 禁止从 `lucide-react` 导入已淘汰旧名、重复动作名与 `*Icon` 后缀：
       - 状态旧名：`AlertTriangle`、`AlertCircle`、`CheckCircle`、`CheckCircle2`、`XCircle`、`HelpCircle`（分别提示使用 `TriangleAlert`、`CircleAlert`、`CircleCheck`、`CircleX`、`CircleHelp`）。
       - 重复动作名：`Edit`、`Edit3`、`PencilLine`、`RotateCw`、`Settings2`、`Sliders`、`MoreVertical`、`Globe2`、`Clock`（分别给出唯一推荐图标名）。
       - `*Icon` 后缀：`SearchIcon`、`CalendarIcon`、`LogOutIcon`、`BarChartIcon`、`GithubIcon`、`XIcon`、`CheckIcon`、`ChevronDownIcon`、`ChevronUpIcon`、`ChevronLeftIcon`、`ChevronRightIcon`、`CircleIcon`、`PanelLeftIcon`、`SunIcon`、`MoonIcon`。
2. **规范文档同步（`.trellis/spec/frontend/ui-conventions.md` §1）**：
   - 同步更新模块图标唯一映射表（首页 `STXMark`、工作台 `SquareTerminal`、插件 `Puzzle`、审计 `ScrollText` 等）。
   - 明确单一图标源（仅 `lucide-react` + `components/icons/animated/`）、动效边界、四档尺寸阶梯与 ESLint 规则检查说明。
3. **契约单测（`frontend/components/icons/animated/__tests__/animated-icons.test.tsx`）**：
   - 遍历 `components/icons/animated/index.ts` 全部导出组件，校验每个组件均可正常渲染为 `<svg>`，且包含 `viewBox="0 0 24 24"` 与 `aria-hidden="true"`，无未定义 CSS module className（`undefined`）。

---

## 8. 全面推进执行顺序

1. **M1 底座拆构与依赖清理**：
   - 拆分 `frontend/components/icons/animated/`（`base.tsx`、`motion.module.css`、`navigation.tsx`、`actions.tsx`、`workbench.tsx`、`index.ts`），新增 `SquareTerminal`、`PanelBottomOpen`、`Puzzle`、`ScanSearch`、`Terminal`、`KeyRound`、`Server`、`SlidersHorizontal`、`ArrowUpRight`、`LogOut` 等动效图标。
   - 建立 `frontend/components/icons/semantic.ts`（`MODULE_ICONS`）。
   - `floating-dock.tsx` 替换 `IconLayoutNavbarCollapse` 为 `AnimatedPanelBottomOpenIcon`，并执行 `pnpm remove @tabler/icons-react` 更新 `package.json` 与 `pnpm-lock.yaml`。
   - `ManagementBar.tsx` 切工作台为 `AnimatedSquareTerminalIcon`；`WorkspaceHeader.tsx` 统一收口页头图标尺寸与主色。
2. **M2 公共壳层全站铺开**：
   - 接入 `ModuleNavTabs`、`WorkspaceHeader`、`RetentionToolbarButton`、`ViewToggle`、`DetailHost`、`TableCard`、`BatchBar` 等共享组件。
3. **M3 语义、状态前缀与 12px 糊边全量收口**：
   - 完成 79 个非 Arc 文件的状态新版前缀迁移、`*Icon` 后缀清理、同义动作统一（编辑/刷新/设置/筛选/更多/时钟/Globe2/详情四分界）以及 `<=12px` 多笔画图标升级或圆点化。
4. **M4 核心业务域高频动效补齐 + 规则检查与规范更新**：
   - 补齐集群、主机、安装包、插件、监控告警、诊断巡检、审计与用户管理页面高频按钮微动效。
   - 接入 `frontend/eslint.config.mjs` 的 `no-restricted-imports`、`animated-icons.test.tsx` 契约单测与 `.trellis/spec/frontend/ui-conventions.md` §1 更新。

---

## 9. 实施防坑提示（务必核查）

- **测试 CSS 选择器兼容**：`frontend/components/common/sync/__tests__/TreeView.test.tsx` 第 237、240 行断言 `svg.lucide-eye` 与 `svg.lucide-lock`，树节点内的只读标识必须保持静态 `lucide-react` 图标，不可换成 `AnimatedEyeIcon` / `AnimatedLockIcon`。
- **禁止修改 vendored Arc 组件**：`frontend/components/arc/**` 为上游 `@uiarc` 源码，不纳入本次批量改写，ESLint 规则须对该目录豁免。
- **Arc 禁用态拦截**：`ExpandingButtonGroup` 与 `ButtonGroup` 使用 `aria-disabled="true"` 而非原生 `disabled`，微动效 CSS 触发器必须保留 `:not([aria-disabled='true'])`。
- **框内受限图标振幅**：`PanelLeft*`、`PanelRight*`、`PanelBottomOpen`、`SquareTerminal` 等内嵌元素的位移不得超过 `1.5` SVG 单位，防止悬停撞框。
- **仓库硬约束**：所有新增与编辑的代码文件严禁编写普通代码注释，编辑已有文件时顺手清理旧普通注释；新增源码文件须带 Apache 2.0 License 头；Git 提交信息使用中文。

---

## 10. 验收标准

- [ ] `frontend/package.json` 与 `frontend/pnpm-lock.yaml` 不再包含 `@tabler/icons-react`，全仓库 grep `@tabler/icons-react` 为 0。
- [ ] `frontend/components/icons/animated/` 按模块拆分完成并通过 `animated-icons.test.tsx` 契约测试；`semantic.ts` 作为全站模块图标单一真源被 Dock / `WorkspaceHeader` / `ModuleNavTabs` 共同消费。
- [ ] 底部 Dock「工作台」已更换为 `SquareTerminal`（悬停有清晰微动效），移动端折叠按钮已更换为 `PanelBottomOpen`。
- [ ] 全站非 Arc 代码不再存在 `AlertTriangle` / `AlertCircle` / `CheckCircle` / `CheckCircle2` / `XCircle` / `HelpCircle`、`Edit` / `Edit3` / `PencilLine`、`RotateCw`、`Settings2`、`Sliders`、`MoreVertical`、`Globe2`、`Clock` 以及 15 个 `*Icon` 后缀导入。
- [ ] 全站 `<=12px` 图标仅保留极简几何，多笔画糊边已升档至 `14px` 或改为 `6px` 语义圆点。
- [ ] `frontend/eslint.config.mjs` 已启用 `no-restricted-imports` 规则检查（豁免 `components/arc/**`），`.trellis/spec/frontend/ui-conventions.md` §1 已同步更新。
- [ ] 以下全部验证命令返回 0：
  - `python3 scripts/check_license.py --base-ref origin/main --head-ref HEAD`
  - `python3 scripts/check_copy_conventions.py`
  - `cd frontend && pnpm exec tsc --noEmit`
  - `cd frontend && pnpm lint`
  - `cd frontend && pnpm test`
  - `cd frontend && pnpm build`
- [ ] 桌面与窄屏抽检工作台、首页、集群、主机、插件、监控、诊断、审计与用户页，确认深浅主题下图标清晰、微动效无撞框且 `prefers-reduced-motion` 下静止无异常。
