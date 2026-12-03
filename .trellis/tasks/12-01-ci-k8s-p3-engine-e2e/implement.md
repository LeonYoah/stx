# Implement: CI P3 SeaTunnel 引擎跨形态契约与 `k8s-engine-real`

## 执行清单
1. **抽取跨底座共享 E2E Helper**
   - [ ] 新增 `frontend/e2e/helpers/cluster-provider.ts` 与跨底座核心契约断言助手（校验/连接测试/批流提交/日志与流式下载/指标/恢复）。
2. **编写 `k8s-engine-real` 执行环境与用例**
   - [ ] 新建 `scripts/e2e/run-real-k8s-engine.sh`（负责起 `kind`、导入缓存镜像与派生 Tag、拉起宿主机 `stx server` + 前端 + 可选 MinIO、退出时导出 `kind` 全量排障日志）。
   - [ ] 新建 `frontend/e2e/k8s-engine-real.spec.ts`（串行覆盖 `st-deployed`、`st-adopted`、`st-apps` 三阶段），并在 `frontend/package.json` 增加 `test:e2e:k8s-engine-real` 脚本、在 `select-e2e-specs.mjs` 加入 `smokeExcludedSpecs`。
3. **接入 `.github/workflows/e2e.yml` 双形态并行路由**
   - [ ] 在 `workflow_dispatch.inputs.suites`、`Detect E2E Scope`（`paths-filter` 区分纯主机 / 纯 K8s / 共享模块并行双跑）、新增 `k8s-engine-real` Job（含 `apache/seatunnel:3.1.0` Tarball 缓存）与 `gate` Job 中完成闭环接线。

## 验证命令
```bash
bash -n scripts/e2e/run-real-k8s-engine.sh
shellcheck -x -S error scripts/e2e/run-real-k8s-engine.sh
node frontend/scripts/e2e/select-e2e-specs.mjs --all
(cd frontend && pnpm lint && pnpm exec tsc --noEmit)
actionlint .github/workflows/e2e.yml
```
