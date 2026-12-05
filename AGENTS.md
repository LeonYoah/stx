## 强制遵循
1. 使用中文进行git提交
2. **改动前查阅 Spec 规范**：进行任何前端、后端和 UI 改动前，必须先根据 `.trellis/spec/` 对应目录的 `index.md` 索引查阅相关 spec 文档，遵循既定架构契约与设计规范自检无误后再提交。
3. **设计第一优先级——收敛复杂度，按需披露**：任何面向用户的交互与流程设计，先在全局视角替用户收敛决策，再呈现界面：**能推断的不询问、能安全默认的不留空、值域封闭的用枚举选择而非自由输入、低频高级选项收进下一层**；每个屏幕只保留完成当前这一步所需的最少决策点，不散射用户注意力。删除、付费、对外暴露、秘钥等无安全默认的决策必须显式询问，不得预勾选。落地口径见 `.trellis/spec/frontend/ui-conventions.md` §3 与 `.trellis/spec/frontend/index.md` 原则 1。
4. **不写代码注释，编辑时移除旧注释**：新增或修改代码时禁止添加任何普通注释，实际逻辑必须通过清晰的命名、结构与代码本身表达；编辑文件时顺手移除已有普通注释。仅保留机器解析必需项：License 头、`//go:build` / `//go:embed` / `//go:generate`、`eslint-disable` / `@ts-*` / `i18n-lint:ignore` / `copy-lint:ignore`、Swagger `@Router` 等注解、生成文件。
5. 不主动新建或更新文档文件（README、CHANGELOG、说明页等），除非任务明确要求。

## CLI约定
- 每次新增接口要补充 cli能力
- 每次修复或者优化功能需要检查 对应cli是否受影响

## Protobuf 变更说明

当修改 `.proto` 后，需要重新生成并确认以下文件更新：

- `internal/proto/agent/agent.pb.go`
- `internal/proto/agent/agent_grpc.pb.go`

## Arc UI

组件从 `frontend/` 用 shadcn CLI 安装，注册表已写在 `frontend/components.json` 的 `@uiarc`。不要手写或仿造 Pro 组件。界面文案仍走 next-intl。`@/components/arc/foundation.css` 已在根布局引入，新装组件无需重复引入。

## 环境与检查命令

- API：在仓库根目录执行 `go run main.go api`，监听 **17800**。
- Web UI：`cd frontend && pnpm dev`，监听 **3000**。页面上的 `/api` 会代理到 `http://127.0.0.1:17800`。
- 配置：若没有 `config.yaml`，从 `config.example.yaml` 复制。默认 SQLite，文件在 `data/stx.db`。
- 登录账号：`admin` / `admin123`。
- 工具链：Go 以 `go.mod` 为准。前端使用 Node 22 与 pnpm **10.10.0**。
- 检查命令：`go test ./...`；`cd agent && go test ./...`；`cd frontend && pnpm test`；`cd frontend && pnpm exec tsc --noEmit`。`pnpm lint` 是 CI 硬门禁（Frontend Lint job），失败会阻塞合并。
