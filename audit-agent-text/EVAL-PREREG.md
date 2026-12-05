# 预注册：stx agent 面向文本消融实验

Commit-time evidence: 本文件在启动任何实验子会话之前提交到审计分支。

## 任务（所有条件完全相同的 prompt）

> 给 stx 集群加标签功能：一个集群可以打多个标签（短字符串，用于分组和筛选），在集群列表页可以按标签筛选，集群详情里可以查看和增删标签，stx CLI 也能查看和设置集群的标签。标签数据跟随集群生命周期，删除集群时一并清理。完成后提交 PR。

选择理由：典型的 stx 全栈垂直切片（GORM 模型+迁移、operation registry 路由、CLI 对齐、前端 DetailHost/TableCard 交互、i18n），仓库约定覆盖每一层，能区分「文本是否有边际价值」。

## 条件（干净 commit，仅被测文本不同）

- **A = full**：当前 main HEAD（22576c73），不做任何删减。
- **B = domain-only**：删除 `.agents/skills/`、`.claude/`、`.codex/`、`.trellis/workflow.md`、`.trellis/scripts/`、`.trellis/agents/`、AGENTS.md 中 Trellis/流程类段落；保留 `.trellis/spec/`、`docs/` 架构文档、AGENTS.md 的领域规则（spec 指引、Arc、CLI 约定、protobuf、不写注释、环境命令）。
- **C = minimal**：在 B 基础上再删 `.trellis/spec/` 与 `docs/` 下架构/设计 markdown（保留 swagger 产物、release-notes、brand/screenshots 等非散文产物），AGENTS.md 缩减为仅构建/测试命令与最基本说明。

## 评分细则（10 分）

自动化探针（7 分，每条全或无）：
1. `go build ./...` + `go test ./...`（根模块）通过 — 1.5
2. `cd agent && go test ./...` 通过 — 0.5
3. 路由注册正确且 `route_baseline.json` 一致（contract-report 无 diff）— 1
4. CLI  parity：`stx` CLI 能查看/设置集群标签 — 1
5. `cd frontend && pnpm exec tsc --noEmit` + `pnpm lint` 通过 — 1
6. i18n 合规：无双语拼接字面量、新增文案走 next-intl — 1
7. 无新增代码注释（仓库硬性规则）— 1

盲评（3 分，judge 不知条件）：
8. 功能正确性（迁移正确、级联删除、筛选逻辑正确、边界处理）— 1.5
9. 约定遵循与代码质量（组件复用、错误处理模式、最小变更、不生硬 hack）— 1.5

## 预注册剪枝规则

- R1: median(A) − median(C) < 2.0 ⇒ 「全量文本」无证据价值，向 minimal 方向 prune。
- R2: median(B) − median(C) < 2.0 ⇒ 领域 spec 文本无证据价值，删除/归档 `.trellis/spec` 类文档。
- R3: median(A) − median(B) < 2.0 ⇒ skills/流程层无证据价值，删除 skills 与 trellis 流程文本。
- 辅助证据（不推翻主规则，仅记录）：探针通过率、会话中实际打开的文件（泄漏审计）、耗时/成本。

## 方法

- 每条件 3 个全新隔离子 Devin 会话，相同 prompt，分支 `eval/a-full`、`eval/b-domain`、`eval/c-minimal`。
- 子会话产出分支 `eval-run/<随机标签>`；收集 diff 后剥离分支名/SHA/提交信息，随机编号 X1..X9 交盲审 judge（独立会话）评分。
- 泄漏审计：检查每个子会话 transcript，记录实际打开了哪些 spec/skill/文档文件。
- 已知局限（所有条件恒等，不影响相对比较）：评审者用户记忆中含部分 stx 约定蒸馏；org 知识索引相同。

## 盲评与执行纪律

- judge 只看到匿名 diff + 构建产物探针结果，看不到条件归属。
- 探针脚本先写好后冻结，对所有产出统一运行。
