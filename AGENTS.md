## 强制遵循
1. 使用中文进行git提交
2. **改动前查阅 Spec 规范**：进行任何前端、后端和 UI 改动前，必须先根据 `.trellis/spec/` 对应目录的 `index.md` 索引查阅相关 spec 文档，遵循既定架构契约与设计规范自检无误后再提交。
3. **Bug 修复与组件规范必须讨论是否加规则检查**：修复 bug（尤其是「同一类问题多处并存」或「组件/写法不统一」类）或沉淀组件规范时，必须先与用户讨论是否需要配套规则检查（eslint 规则 / CI 检查脚本 / spec 条目），经确认后再决定是否实施；不要默认只修点不设防。
4. **设计第一优先级——收敛复杂度，按需披露**：任何面向用户的交互与流程设计，先在全局视角替用户收敛决策，再呈现界面：**能推断的不询问、能安全默认的不留空、值域封闭的用枚举选择而非自由输入、低频高级选项收进下一层**；每个屏幕只保留完成当前这一步所需的最少决策点，不散射用户注意力。删除、付费、对外暴露、秘钥等无安全默认的决策必须显式询问，不得预勾选。落地口径见 `.trellis/spec/frontend/ui-conventions.md` §3 与 `.trellis/spec/frontend/index.md` 原则 1。
5. **不写代码注释，编辑时移除旧注释**：以后写代码不写注释，实际逻辑必须通过清晰的命名、结构与代码本身表达，而非依赖注释；遇到正在编辑的文件里有普通注释，随手一并移除。仅保留机器解析必需的文件头与工具指令（Apache/MIT License 头、`//go:build` / `//go:embed` / `//go:generate`、`eslint-disable` / `@ts-*` / `i18n-lint:ignore` / `copy-lint:ignore`、Swagger `@Router` 等注解，以及生成文件）。

## 规范查阅与开发流程
- **前端与 UI 改动**：开发前必读 `.trellis/spec/frontend/index.md` 及其索引文档（特别是 `ui-conventions.md` 中的设计第一优先级「收敛复杂度，按需披露」、高信噪比渐进式披露、原子信息防被迫换行、浮层分工与悬停时机、表格防溢出、零塌陷加载等通用美学准则）。每新增或大幅改版一个前端页面或复杂面板后，提交前必须用 `kubai-design-tips` skill 自审查一次并在多宽度下核查响应式布局。
- **后端改动**：开发前必读 `.trellis/spec/backend/index.md` 及其索引文档（如目录结构、数据库规范、日志规范、错误处理与安全执行准则）。
- **跨层流转与契约**：必读 `.trellis/spec/guides/cross-layer-thinking-guide.md`，明确数据流边界、格式转换与空值兜底契约。
- **验证与提交**：开发完成后严格对照 spec 中的一致性检查项（Checklist）自检，验证通过后再进行 commit。

## 最小变更与范围纪律
- **先定范围再动手**：列出改动必须触达的所有位置（调用方、测试、夹具、配置、导出、CLI），并评估对用户的影响（会破坏或暴露什么数据、哪些调用方会失效）。这就是范围，范围之外不做。
- **规范内最小**：取能完整跑通且符合 spec 约定的最小方案。i18n、CLI 对齐、proto 再生成、License 头、E2E 覆盖等仓库约定属于范围的一部分，不是可砍的额外功能；模糊需求取核心功能的最小合规版本。
- **复用优先**：先找代码库已有的 helper / 组件 / 模式，其次标准库与平台能力，再次已安装依赖；不为几行代码新增依赖。
- **不投机**：不做没人要求的特性、选项、配置、抽象和"以后用得上"的代码；删除优于新增；保持代码库既有的分层、接口与约定。
- **修根因**：bug 修复先 grep 全部调用方，在共享代码处修一次；移动或合并的代码保留原有错误处理与校验。
- **不可砍**：信任边界的校验、防数据丢失的错误处理、安全、可访问性，以及用户明确要求的内容。
- **非平凡逻辑留验证**：新增分支、循环、解析器、涉及钱或安全的逻辑，补一个小测试或自检；琐碎改动不需要。

## 注释约定
- **全局不写代码注释**：新增或修改代码时禁止添加任何普通注释（不再写中英双语注释、函数说明注释、行内解释注释等）；实际逻辑应直接由代码本身表达，而非注释。
- **编辑即清理**：修改任何源文件时，顺手移除该文件中已有的普通注释，避免过时注释误导后续改动。
- **仅豁免机器解析必需项**：License 许可证头（Apache 2.0 / vendored MIT 头）、编译器与 linter 指令（`//go:build`、`//go:embed`、`//go:generate`、`eslint-disable`、`@ts-*`、`i18n-lint:ignore`、`copy-lint:ignore`）、Swagger 接口注解（`@Summary` / `@Router` 等）及代码生成器产物。
- 不主动新建或更新文档文件（README、CHANGELOG、说明页等），除非任务明确要求；`.trellis/` 按既定流程更新。

## CLI约定
- 每次新增接口要补充 cli能力
- 每次修复或者优化功能需要检查 对应cli是否受影响


## Protobuf 变更说明

当修改 `.proto` 后，需要重新生成并确认以下文件更新：

- `internal/proto/agent/agent.pb.go`
- `internal/proto/agent/agent_grpc.pb.go`

## Arc UI

工作台改用 [Arc](https://uiarc.dev/docs/ai) 时，先读 `.claude/skills/arc/SKILL.md`（`.agents/skills/arc/` 是同一份）。组件从 `frontend/` 用 shadcn CLI 安装，注册表已写在 `frontend/components.json` 的 `@uiarc`。不要手写或仿造 Pro 组件。界面文案仍走 next-intl。`@/components/arc/foundation.css` 已在根布局引入，新装组件无需重复引入。

<!-- TRELLIS:START -->
# Trellis Instructions

These instructions are for AI assistants working in this project.

This project is managed by Trellis. The working knowledge you need lives under `.trellis/`:

- `.trellis/workflow.md` — development phases, when to create tasks, skill routing
- `.trellis/spec/` — package- and layer-scoped coding guidelines (read before writing code in a given layer)
- `.trellis/workspace/` — per-developer journals and session traces
- `.trellis/tasks/` — active and archived tasks (PRDs, research, jsonl context)

If a Trellis command is available on your platform (e.g. `/trellis:finish-work`, `/trellis:continue`), prefer it over manual steps. Not every platform exposes every command.

If you're using Codex or another agent-capable tool, additional project-scoped helpers may live in:
- `.agents/skills/` — reusable Trellis skills
- `.codex/agents/` — optional custom subagents

Managed by Trellis. Edits outside this block are preserved; edits inside may be overwritten by a future `trellis update`.

<!-- TRELLIS:END -->

## Cursor Cloud specific instructions

Cloud Agent 启动后，API 和 Web UI 由环境 start 拉起，一般不用再手工开进程。

- API：在仓库根目录执行 `go run main.go api`，监听 **17800**。`api` 会提示改用 `server`，进程仍提供接口。
- Web UI：`cd frontend && pnpm dev`，监听 **3000**。页面上的 `/api` 会代理到 `http://127.0.0.1:17800`。
- 配置：若没有 `config.yaml`，从 `config.example.yaml` 复制。默认 SQLite，文件在 `data/stx.db`。登录不需要 MySQL、PostgreSQL、Java 或 stx-java-proxy。
- 登录账号：`admin` / `admin123`。
- 工具链：Go **1.26.10**（以 `go.mod` 为准）。镜像里的 `/usr/bin/go` 更旧，环境会把 1.26.10 装到 `/usr/local/go` 并链接到 `/usr/local/bin/go`。前端使用 Node 22 与 pnpm **10.10.0**（`frontend/package.json` 的 `packageManager`）。
- 检查命令：`go test ./...`；`cd agent && go test ./...`；`cd frontend && pnpm test`；`cd frontend && pnpm exec tsc --noEmit`。`pnpm lint` 是 CI 硬门禁（Frontend Lint job），失败会阻塞合并，不是可忽略的既有噪音。
