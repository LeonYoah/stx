# Implement: CI P1 静态门禁、Schema 校验与双底座契约

## 执行清单
1. **修补 E2E 选择器与防孤儿守卫**
   - [ ] 更新 `frontend/scripts/e2e/select-e2e-specs.mjs`：补齐 `allSpecs`、`k8s` 组与 `diagnostics` 组，增加未分类 `.spec.ts` 硬校验。
   - [ ] 新增 `frontend/e2e/k8s-cluster-app-isolation-template.spec.ts`，覆盖纳管置灰、本集群发现横幅、App 模板三选一与临时集群 4 条隔离边界。
2. **修补 `ci-main.yml` 路径过滤与 `kubeconform`**
   - [ ] `ci-main.yml`：`actionlint` 覆盖 `.github/workflows/*.yml`；`changes.helm` 增加 `internal/pkg/k8s/rbac_templates*.go`。
   - [ ] 编写 `scripts/check-k8s-manifests-schema.sh` 并在 `helm-chart-test` 与 `install-scripts-test (shellcheck)` 中接入，对 Helm 6 种组合 + Go 导出的引擎清单执行 `1.22.0` / `1.32.0` `kubeconform -strict`。
3. **Go 双底座表驱动夹具与 `envtest` 真 RBAC 测试**
   - [ ] 新增双底座测试辅助夹具，补齐跨形态共享入口（日志、配置、存储探测、诊断、监控告警跳过 `agent_offline`）的三形态表驱动断言。
   - [ ] 在 `internal/pkg/k8s/` 新增 `rbac_envtest_test.go`，并在 `ci-main.yml -> backend-core-test` 缓存 `setup-envtest` 二进制、注入 `STX_REQUIRE_ENVTEST=1`。

## 验证命令
```bash
node frontend/scripts/e2e/select-e2e-specs.mjs --all
(cd frontend && pnpm lint && pnpm exec tsc --noEmit && pnpm test)
(cd frontend && pnpm exec playwright test e2e/k8s-host-onboarding-template.spec.ts e2e/k8s-cluster-app-isolation-template.spec.ts)
bash scripts/check-k8s-manifests-schema.sh
go test ./internal/pkg/k8s/... ./deploy/helm/... -count=1 -v
go test ./... -count=1
```
