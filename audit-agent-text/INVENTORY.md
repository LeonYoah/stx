# Agent 面向文本盘点与分类

生成时间：2026-12-05。总量：**220 个文件，2,420,050 字节（约 2.4MB / 60 万+ token）**。

## 0. 上下文成本模型

文本只有两条进入上下文的路径：

1. **自动注入**（每次会话都付成本）：`AGENTS.md` 全文（7,916 B）、`.agents/skills/*/SKILL.md` 的 name+description 元数据。
2. **按需读取**（只有被读才付成本）：`.trellis/spec/**`、`docs/**`、skill 正文与 references。

因此「是否删除」对两类文本的意义不同：自动注入文本 directly 占用每会话窗口；按需文本的成本是维护负担 + 误导风险 + 被指引性流程强制读取时的窗口占用。消融实验（见 EVAL-PREREG.md）测的正是整套指引体制的边际价值。

## 1. 总量分布

| 类别 | 文件数 | 字节 | 性质 |
|---|---:|---:|---|
| `.agents/skills/` | 95 | 612,352 | 技能层（Devin/Codex 平台） |
| `.claude/skills/` | 56 | 300,239 | **同一批技能的 Claude Code 副本** |
| `.codex/` | 9 | 36,605 | 技能的 Codex 副本（部分） |
| `.trellis/spec/` | 30 | 402,902 | 领域规范文档 |
| `.trellis/workflow.md` + scripts + agents | 4 | 38,153 | Trellis 流程编排 |
| `docs/*.md`（架构/设计） | 18 | 995,183 | 设计文档（混有用户文档） |
| `AGENTS.md` | 1 | 7,916 | 根指令（自动注入） |
| `.claude/agents` + `.claude/commands` | 6 | 27,223 | 平台流程入口 |

关键冗余：`.claude/skills` 与 `.agents/skills` 是同一份技能文本的两份拷贝（diff 抽样一致），三分平台拷贝合计 ~95 万字节为重复存储。

## 2. AGENTS.md 逐条分类（自动注入，每会话必付）

| 条款 | 字节(约) | 分类 | 处置 |
|---|---:|---|---|
| 1. 使用中文 git 提交 | 30 | **可机械执行** | 已转化为 `check_pr_title.py` CI 门禁 → 删散文 |
| 2. 改动前查阅 spec | 150 | 流程指引（判断类） | 是 spec 体系唯一发现入口，暂留，等实验证据 |
| 3. bug 修复须讨论规则检查 | 200 | 不可约判断（与用户交互策略） | 保留候选——但属于交互偏好非领域知识 |
| 4. 设计第一优先级 | 400 | 不可约判断（设计哲学） | 保留候选（凝练后） |
| 5. 不写代码注释 | 350 | **可机械执行** | 已转化为 `check_no_comments.py` + ratchet 基线 → 删散文 |
| 规范查阅与开发流程 整节 | 700 | 流程指引 | 大部分重复条款 2；kubai 自审查要求等实验裁决 |
| 最小变更与范围纪律 整节 | 900 | 通用工程判断（非 stx 领域） | 任何 competent agent 默认行为；实验 C 组将验证其价值 |
| 注释约定 整节 | 600 | **可机械执行** | 与条款 5 重复，已由 lint 覆盖 → 删 |
| CLI 约定 整节 | 80 | **重述架构** | OperationSpec.GeneratedCLI 声明式生成 + `Validate()` + `TestRouteBaselineMatchesRepository` 已结构性强制 → 删 |
| Protobuf 变更说明 | 150 | 可机械执行 | 待转 CI（protoc 重生成 diff 检查），转换前暂留 |
| Arc UI 段 | 350 | 领域事实（注册表位置/安装方式） | 凝练保留——`components.json` 已有注册表配置，部分重述代码 |
| Trellis 块 | 800 | 流程编排 | 等实验裁决（A vs B 对比的核心对象） |
| Cursor Cloud 环境段 | 700 | 环境事实 | 大部分重述 `go.mod`/`package.json`/蓝图；端口号与密码属有效信息，凝练 |

## 3. `.trellis/spec/` 分类（402,902 B，按需读取）

按节标题模式机扫 + 抽样校准的構成：

| 内容类型 | 字节(约) | 分类 |
|---|---:|---|
| `### 签名` / 接口签名节 | 25,000 | **重述代码** —— 签名以代码为准，散文必然腐坏 |
| `校验与错误对应表` | 15,000 | **可转为测试** —— 就是测试用例表 |
| `必须有的测试` 节 | 26,500 | **可转为测试** —— 字面意义的测试规格 |
| `Good/Base/Bad` + 正误示例 | 26,600 | 大部分可转为 lint 规则或测试夹具 |
| 行为规则/契约节 | 79,600 | 混合：架构契约（判断类，保留候选）+ 已实现行为描述（重述代码） |
| 其余叙述 | 230,000 | 混合，多为系统行为叙述 |

文件级判断（抽样校准后）：

- **`backend/quality-guidelines.md`** (12KB)：注释禁令（已转 lint）、License 头（已被 `check_license.py` 强制）、i18n（已被 `check_i18n_policy.py` 强制）——**大半重述已存在的门禁，可删**；剩余凭证/敏感字段契约为判断类。
- **`backend/cli-guidelines.md`** (34KB)：重述 OperationSpec 生成架构（代码即真相）——**大部分可删**。
- **`backend/sync-alerts.md` / `job-status-reconciler.md` / `cluster-alert-rules.md` / `engine-events-and-realtime.md` / `dolphin-scheduler-shell.md` / `embedded-tsdb-*` / `platform-self-monitoring.md` / `job-plan-dag.md` / `managed-process-identity.md` / `engine-timezone.md` / `pprof.md`**（合计 ~150KB）：**系统行为叙述**——描述已实现系统如何工作。对 agent 的价值在于「不读代码就知道契约」；风险是腐坏后 actively misleading。属实验 B 组被测对象。
- **`frontend/ui-conventions.md`** (43KB，最大的单文件)：设计契约判断类为主；其中已被 eslint 强制的条款（clipboard、cursor-not-allowed、CopyButton 文案）属重述可删。
- **`frontend/index.md` / `backend/index.md`**：索引 + 检查清单——是发现入口，凝练保留候选。
- **`guides/cross-layer-thinking-guide.md`**：跨层思考方法——判断类。

## 4. skills 层分类（三平台合计 ~950KB，含重复）

| 技能 | 字节 | 性质 | 处置方向 |
|---|---:|---|---|
| trellis-* 系列（start/check/brainstorm/break-loop/continue/finish-work/update-spec/before-dev/meta/channel/session-insight/spec-bootstrap，含 references） | ~450KB | **流程编排散文**：教 agent 如何使用 trellis 任务系统/workspace/spec 流程 | 既非领域知识也不可 lint 化；价值=实验 R3 对比对象 |
| `arc/`（14 文件含示例） | ~90KB | 设计参考（按需） | 按需文本，保留成本低；自动注入的只有 description |
| `kubai-design-tips/`（25+ tips + catalog） | ~110KB | 设计参考（按需） | 同上 |
| `compare-seatunnel-plugin-baseline` | 12KB | 领域程序性知识 | 按需，保留候选 |
| `.claude/skills` + `.codex` 副本 | ~340KB | **纯重复存储** | 去重（symlink 或单一真源生成） |

## 5. docs/ 分类（995KB）

- `release-notes/`、`00-快速开始.md`、`二次开发.md` 等：**用户文档**，不是 agent 面向文本，移出审计范围。
- `seatunnel-3.0-adaptation-architecture.md` / `checkpoint-inspection-and-normalization-architecture.md` / `timezone-design.md` / `告警中心…设计说明.md` / `一键安装与部署设计.md` 等：**设计历史文档**——记录决策时点的设计。一旦实现完成，内容被代码+spec 双重覆盖，属**重述代码**候选；留存价值仅限「为什么这样决策」的历史脉络。建议移到 `docs/design-history/` 并明确标注冻结日期，退出 spec 指引路径。
- `全量功能文档与目录规划.md`：规划性散文，大概率已腐坏，待验证后删除。

## 6. 已完成执行化转化（本审计分支）

| 原散文规则 | 转化产物 | 门禁 |
|---|---|---|
| 不写代码注释（AGENTS 条款 5 + 注释约定整节 + quality-guidelines 整节） | `scripts/check_no_comments.py`（Go/TS 词法扫描，license/指令/swagger 豁免，27,807 行存量进 ratchet 基线） | ci-main license-check job，增量即失败 |
| 中文提交 | `scripts/check_pr_title.py`（PR 标题须含 CJK，squash 合并即提交信息） | ci-main license-check job |
| CLI 对齐 | （无需新增）`Validate()` + `TestRouteBaselineMatchesRepository` 已结构性强制 | 已存在 |
| License 头 / i18n / 文案 / 日志 / 品牌名 | 已存在门禁，散文删除依据 | 已存在 |

## 7. 待实验裁决的问题

1. spec 体系（B vs C）：领域文档是否提升产出质量 ≥2 分？
2. skills+trellis 流程层（A vs B）：流程编排是否提升 ≥2 分？
3. 全量文本（A vs C）：整体边际价值？
EOF
wc -c /home/ubuntu/repos/stx/audit-agent-text/INVENTORY.md