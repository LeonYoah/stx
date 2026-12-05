# STX

面向 Apache SeaTunnel 的一站式运维管理平台：Go 后端（根模块 + `agent/`）+ Next.js 前端（`frontend/`）。

- 检查命令：`go test ./...`；`cd agent && go test ./...`；`cd frontend && pnpm test`；`cd frontend && pnpm exec tsc --noEmit`；`cd frontend && pnpm lint`
- 本地 API：`go run main.go api`（:17800）；前端：`cd frontend && pnpm dev`（:3000）；登录 `admin` / `admin123`
