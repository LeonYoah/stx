# PRD：STX 全局可观测性内嵌总览、通用侧边抽屉与跨页双向带参联动

- **任务 ID**：`12-10-global-observability-linking`
- **状态**：设计已确认，待通知启动代码落地
- **关联分支 / PR**：`devin/1796650160-k8s-ops-monitoring-hardening`（[PR #255](https://github.com/LeonYoah/stx/pull/255)）
- **适用范围**：集群详情（4 类形态）、主机详情、首页监控大盘、告警中心、数据同步作业详情

---

## 1. 背景与现状断点排查

运维在 STX 中查看集群详情、主机详情或作业详情时，一旦发现异常指标（如内存 > 80%、宿主机磁盘告急、Pod 重启或收到告警），需要确认趋势与直接上下文。当前全站存在 5 处明显的观察与跳转断点：

| 模块 | 现有文件 | 现状断点 |
| --- | --- | --- |
| **集群详情 (`/clusters/:id`)** | `ClusterOverviewTab.tsx`、`ClusterDetail.tsx` | 总览页仅展示活跃告警数（跳 `/monitoring?tab=alerts&cluster_id=`）和错误分组（跳 `/diagnostics`），**无内嵌核心监控面板，且无任何入口通向 `/dashboard?tab=cluster&cluster=<id>`**（物理机、K8s Session、K8s App 均缺失）。 |
| **主机详情 (`/hosts/:id`)** | `frontend/components/common/host/*` | 主机模块下 **0 处**通向 `/dashboard?tab=hosts` 或 `/monitoring`，既看不到自身核心趋势也无法带参直达主机大盘。 |
| **首页监控大盘 (`/dashboard`)** | `ClusterTab.tsx`、`HostsTab.tsx`、`AttentionStrip.tsx` | 单向孤岛：在大盘看到异常节点或宿主机后**无法反向跳回 `/clusters/:id?tab=nodes` 或 `/hosts/:id`**；`AttentionStrip` 点告警仅跳裸 `/monitoring`（未携带 `cluster_id`）。 |
| **告警中心 (`/monitoring/alerts`)** | `AlertsPanel.tsx` | 虽支持 `?cluster_id=` 过滤，但单条告警详情只有作业链接，**不能按标签一键直达对应集群/主机监控大盘（锚定触发时间窗）或集群详情**。 |
| **作业详情 (`JobDetailDialog`)** | `JobDetailDialog.tsx` | 作业出现背压或吞吐下降时，**无法一键对齐作业运行时间窗查看所属集群资源与 GC**。 |

---

## 2. 产品目标与设计边界

### 2.1 核心目标
1. **同一窗口掌握核心信息**：在集群总览页和主机详情页直接开放轻量核心监控面板；在节点/Pod 表和页头告警角标处使用通用右侧抽屉原地查看趋势、日志与告警列表，减少打断上下文的页面跳转。
2. **全产品双向免重选闭环**：建立全站统一 URL 参数契约，从任意对象跳往大盘/告警中心，或从大盘/告警中心反向跳回集群/主机详情，自动带入上下文参数，消除「跳过去再重新筛选」的摩擦。
3. **复用既有资产**：直接复用首页大盘现有图表工具（`toLineChartData`、`TREND_COLORS`、`TrendSection`）与后端监控接口，不另起炉灶。

### 2.2 明确非目标（设计边界）
- **不做规则级硬编码的「就地排查」**：任意 PromQL / 自定义告警规则难以通用映射到固定排查动作，避免过度设计；告警抽屉仅展示标准活跃告警列表，并基于告警自带标签（`cluster_id`、`node`、`host`）提供通用趋势切换与深链。
- **不把大盘全量面板搬进详情页**：总览页只保留 2–3 张高信噪比核心图（默认近 1h），长周期（7d/30d/90d）与跨集群对比统一由首页大盘承接。
- **不新增冗长顶部告警横幅**：页头仅用紧凑的 `告警 N` 数字角标提示，无活跃告警时不占位。

---

## 3. 产品级三层可观测性架构

### 3.1 第一层：对象总览页内嵌核心监控（按形态自适应）

| 对象形态 | 总览页内嵌的核心监控区（默认 1h，支持 `15m / 1h / 6h`） | 头部直达入口 |
| --- | --- | --- |
| **物理机 / VM 集群** | CPU & JVM Heap 趋势（带 80% 警戒线）、GC 耗时 & 活跃线程、节点在线摘要 | `大盘展开` → `/dashboard?tab=cluster&cluster=:id&range=:range` |
| **K8s Session 集群** | 多 Pod 内存趋势（按 Pod 多线 + 80% 线）、多 Pod CPU 趋势、宿主机/PVC 磁盘摘要 | 同上 |
| **K8s App 模板** | 近 24h 运行次数（成功/失败堆叠柱图）、临时实例峰值内存趋势（无常驻节点，不展示节点图） | `作业大盘` → `/dashboard?tab=jobs&cluster=:id` |
| **K8s App 临时实例** | 本次运行的 Master/Worker 实时资源快照 + 多 Pod CPU/内存趋势（复用作业采样数据） | `查看源作业` → `/workbench?job=:jobId` |
| **主机详情 (`/hosts/:id`)** | 主机 CPU & 内存趋势、磁盘 & 文件句柄/Inode 趋势、部署在此主机上的集群快捷列表 | `主机大盘` → `/dashboard?tab=hosts&host=:hostId&range=:range` |

### 3.2 第二层：通用右侧抽屉（`Sheet`，当前窗口 0 跳转）

适用于物理机节点表、K8s Pod 表、总览页峰值卡片及集群/主机页头告警角标，统一复用同一个右侧抽屉容器，包含 3 种通用视图：

1. **节点 / Pod 视图（`node`）**
   - 触发：点击节点/Pod 表的 `CPU %`、`内存 / Heap %` 或总览峰值卡片；点击 `重启次数 > 0` 直接定位到「实时日志」Tab。
   - 内容：`指标趋势`（`内存 / CPU` 切换 + `15m / 1h / 6h` + 80% 警戒线 + JVM Old Gen / Full GC / 重启数 3 项摘要）与 `实时日志` 两个 Tab。
   - 底部逃生口：`在大盘打开`（携带 `cluster`、`node`、`range`、`focus`）。
2. **宿主机视图（`host`）**
   - 触发：点击节点表中的宿主机磁盘/负载异常值。
   - 内容：宿主机磁盘 & 文件句柄趋势 + 根分区 / Inode / TCP 连接摘要。
   - 底部逃生口：`进主机详情`（`/hosts/:id`）与 `在大盘打开`（`/dashboard?tab=hosts&host=:id&range=:range`）。
3. **当前对象活跃告警列表（`alerts`）**
   - 触发：点击集群/主机页头 `告警 N` 角标。
   - 内容：按当前对象过滤的标准 `firing` 告警列表（级别、摘要、规则名、目标节点/主机、触发时间与持续时长）。
   - 抽屉内联动：每条告警按自带标签提供 `看节点趋势` / `看主机趋势`，点击后在**同一抽屉内**切换到对应视图，并在抽屉顶部保留 `← 返回告警` 返回路径。
   - 底部逃生口：`去告警中心`（`/monitoring?tab=alerts&cluster_id=:id&status=firing`）。

### 3.3 第三层：全产品统一 URL 深链契约（双向闭环）

在 `use-dashboard-query.ts` 及告警/集群路由中统一支持并透传以下参数：

| 参数 | 含义 | 支持页面 |
| --- | --- | --- |
| `tab` | 子视图（`cluster` / `hosts` / `jobs` / `alerts` / `nodes` / `overview`） | `/dashboard`、`/monitoring`、`/clusters/:id` |
| `cluster` / `cluster_id` | 集群 ID | `/dashboard`、`/monitoring` |
| `node` | 节点实例名或 Pod 名（缺省或 `all` 表示全部节点） | `/dashboard?tab=cluster` |
| `host` | 宿主机 ID 或主机名 | `/dashboard?tab=hosts` |
| `range` | 预设时间窗（`15m` / `1h` / `6h` / `24h` 等） | `/dashboard` |
| `start` & `end` | 精确时间窗（毫秒时间戳），优先级高于 `range` | `/dashboard`（作业对齐、告警锚定） |
| `focus` | 目标面板锚点（`cpu` / `mem` / `disk`），进入后滚动定位并短暂高亮 | `/dashboard` |

**双向闭环清单**：
- 集群详情（总览 / 抽屉）→ `/dashboard?tab=cluster&cluster=:id&node=:node&range=:range&focus=:metric`
- 主机详情（总览 / 抽屉）→ `/dashboard?tab=hosts&host=:hostId&range=:range`
- 集群/主机页头告警角标（或抽屉底部）→ `/monitoring?tab=alerts&cluster_id=:id&status=firing`
- 作业详情（指标/趋势页）→ `/dashboard?tab=cluster&cluster=:id&start=:jobStart&end=:jobEnd`
- 告警中心单条告警 → `/dashboard?tab=cluster|hosts&cluster=:id&node=:node&start=:firedAt-30m&end=:now` 及 `/clusters/:id?tab=nodes` 或 `/hosts/:id`
- 首页大盘节点表 / 主机卡片 → 反向跳转 `/clusters/:id?tab=nodes`、`/hosts/:id`；`AttentionStrip` 告警项携带 `cluster_id` 跳转告警中心

---

## 4. UI 质感与交互规范（全量纳入 8 项 `kubai-design-tips` 审查项）

代码落地时，以下 8 项规范作为硬性验收条件，随组件一并实施：

1. **去 AI 味与精简界面文案（Note: Design system pass）**
   - 禁止在总览监控区、抽屉标题和卡片下写教学式副标题或括号解释（如「内嵌总览 · 复用大盘组件」「当前窗口内查看，不打断浏览上下文」）。
   - 标题、图例与按钮直接使用高信噪比名词（如 `核心监控`、`多 Pod 内存 (%)`、`大盘展开`）。
   - 全部样式走现有 Arc UI / Tailwind token，不手写散落色值与随意间距。
2. **中英文排版与等宽数字（007 Type switches）**
   - 节点表、总览 `StatsRow`、抽屉指标卡、告警持续时长与图表刻度全部使用 `tabular-nums`，防止 10s/30s 静默轮询刷新时列宽左右抖动。
   - 卡片与抽屉主标题配置 `text-wrap: balance`，保持中英文混排换行均衡。
3. **嵌套圆角递进（004 Continuous corners）**
   - 外层容器 `Card`、内嵌监控子面板、抽屉内小指标块与 `Chip` 按 `R_outer = R_inner + padding` 递进收口，禁止父子嵌套容器重复套用相同圆角。
4. **密集表格悬停延时（025 Hover timing）**
   - 节点/Pod 表中密集排列的 CPU / 内存 / 磁盘 / 重启 `Chip` 的 `Tooltip` 统一配置开启延时（约 350ms）与同组 `skipDelayDuration`，防止鼠标横扫多列时浮层频繁闪现。
5. **浮层组件职责边界（009 Overlays）**
   - `Tooltip`：仅承载纯文字说明，不放可点击操作。
   - `Sheet`（右侧抽屉）：统一承接单节点/宿主机趋势、Pod 日志与当前对象活跃告警列表。
   - `Dialog`：仅用于破坏性/高风险操作的二次确认（如删 Pod、清理实例），不与抽屉混用。
6. **界面连续性与落点反馈（015 UI continuity）**
   - 抽屉内从「告警列表」点击 `看节点趋势` / `看主机趋势` 后，抽屉头部保留 `← 返回告警` 回退按钮，避免丢失告警列表上下文。
   - 通过带 `focus` 参数的深链跳入 `/dashboard` 后，自动将对应指标面板滚入视口并执行一次短暂的柔和焦点边框高亮淡出。
7. **零塌陷加载态（017 Loading states）**
   - 总览监控面板与抽屉图表容器固定高度，首次加载展示同尺寸 `Skeleton`，杜绝数据返回时页面高度跳动。
   - 切换 `15m / 1h / 6h` 或静默刷新时保留上一帧曲线并仅在角落显示轻量加载指示，不整块白屏闪烁。
8. **语义化空状态与单卡故障隔离（022 Empty states）**
   - 明确区分三类空态并给出下一步引导：
     - **监控存储/TSDB 未就绪**：提示监控不可用并提供前往「监控集成状态」入口；
     - **新集群/刚启动暂无采样**：提示预计 30 秒内生成首批采样点并自动刷新；
     - **单卡查询失败**：仅在当前卡片显示轻量重试，不阻塞整页节点表与集群操作。

---

## 5. 分期落地计划（待通知启动）

### Phase 1：统一 URL 契约与全站 5 处双向深链
- 扩展 `use-dashboard-query.ts` 支持 `node`、`host`、`focus`（并实现 `focus` 面板滚动定位与短暂高亮，落实 015）。
- 补齐 5 处双向跳转：集群详情 ↔ 大盘、主机详情 ↔ 大盘、作业详情 → 集群大盘（对齐 `start/end`）、告警中心 → 大盘/集群/主机、大盘 `ClusterTab`/`HostsTab`/`AttentionStrip` → 集群/主机/带参告警中心。
- 补齐路由参数解析与跳转单测。

### Phase 2：集群总览页（4 类形态）与主机详情页内嵌核心监控
- 在 `ClusterOverviewTab.tsx` 按 `getClusterCapabilitiesFromCluster` 分形态渲染轻量核心监控区（复用 `toLineChartData`、`TREND_COLORS`、`TrendSection`）。
- 在 `HostDetail.tsx` 增加轻量主机核心监控区与所属集群快捷直达。
- 完整落实 004（递进圆角）、007（`tabular-nums`）、017（零塌陷骨架屏与切窗保帧）、022（三类空态与单卡隔离）及 Design system pass（精简文案）。

### Phase 3：通用右侧抽屉（节点/Pod/宿主机/告警）
- 抽取共享右侧抽屉组件 `ObjectObservabilitySheet`，接入物理机节点表、`K8sNodesPanel`、总览峰值卡片与页头 `告警 N` 角标。
- 完整落实 009（浮层边界）、015（抽屉内 `← 返回告警`）、025（表格 Tooltip 350ms 延时 + `skipDelayDuration`）。
- 在 1440px 与 900px 宽度下进行真实集群（物理机 + K8s Session + K8s App）端到端验收。

---

## 6. 验收标准
- **功能闭环**：4 类集群形态 + 主机详情 + 首页大盘 + 告警中心 + 作业详情的双向带参深链全部打通且无需二次筛选。
- **图表规范**：严格遵循 `.trellis/spec/frontend/ui-conventions.md` 趋势图规范（统一 `toLineChartData`、`TREND_COLORS`、`TrendSection`，单位置于标题旁，无横向滚动溢出）。
- **质量门禁**：前端 Vitest 单测、`pnpm exec tsc --noEmit`、`pnpm lint`、`python3 scripts/check_no_plain_comments.py` 全部通过；多宽度（1440px / 900px）无布局塌陷与控制台报错。
