# CI P1：静态门禁修补、Schema 校验与 Go 双底座契约测试

> 父任务：[12-01-k8s-dual-mode-ci](../12-01-k8s-dual-mode-ci/prd.md)
> 总体设计参考：[../12-01-k8s-dual-mode-ci/design.md](../12-01-k8s-dual-mode-ci/design.md)
> 本任务技术边界与执行清单：[design.md](./design.md) | [implement.md](./implement.md)
> 前置依赖：无（首个可独立交付子任务）

## 1. 目标

在不拉起重量级容器集群的前提下，修补现有 CI 的 3 处漏检缺口，并在秒/分钟级门禁层（`ci-main.yml` + `e2e.yml smoke`）建立 **K8s 多版本 Schema 强校验、前端 K8s 隔离边界模板 E2E、Go 共享业务双底座表驱动测试与真实 APIServer（`envtest`）最小 RBAC 零 403 契约测试**。

## 2. 需求范围

1. **修补现有工作流与 E2E 选择器漏检**
   - `frontend/scripts/e2e/select-e2e-specs.mjs`：将 `e2e/k8s-host-onboarding-template.spec.ts`（以及同样遗漏的 `diagnostics-*-template.spec.ts`）纳入 `allSpecs`，并新增 `k8s` 匹配分组（覆盖 `frontend/components/common/{k8s,host}/**`、`frontend/components/common/cluster/K8s*`、`frontend/lib/k8s-*.ts`）与 `diagnostics` 分组。
   - `.github/workflows/ci-main.yml`：`changes.helm` 路径过滤器补入 `internal/pkg/k8s/rbac_templates*.go`；`install-scripts-test` 的 `actionlint` 改为检查 `.github/workflows/*.yml` 全量工作流文件。
2. **补充 K8s 集群与 App 隔离边界前端模板 E2E**
   - 新增 Playwright Route-Mock 模板用例（如 `frontend/e2e/k8s-cluster-app-isolation-template.spec.ts`），守护：
     - Session 集群发现纳管（`already_adopted` 置灰标识与本集群未纳管横幅跳转预填）；
     - App 模板配置三选一交互（`image_default` / `stx_managed` / `external_ref`）；
     - 临时集群（`auto_registered=true`）的硬隔离边界（`/clusters` 默认主列表不可见、「App 运行实例」分段可见、工作台目标集群下拉框排除临时实例）。
3. **K8s 资源清单双版本 `kubeconform` 离线门禁**
   - 在 `helm-chart-test` 中引入 `kubeconform`，同时针对 K8s `1.22.0`（最低承诺版本）与 `1.32.0` 开启 `-strict` 校验：
     - `deploy/helm/stx` 的 6 组代表性组合渲染结果；
     - `internal/pkg/k8s` 导出的 Session（Hybrid/Separated）与 STIP-41 Application 标准渲染清单。
4. **Go 跨形态双底座 `Subtest Harness` 与 `envtest` 真 RBAC 契约**
   - 为共享业务适配入口（`sync` 日志读取/作业提交对账、`config` 读写、`diagnostics` 错误采集与 Thread Dump 路由、`monitoring` 指标目标与可用性告警门控）建立统一的 `bare_metal × kubernetes_session × kubernetes_application` 表驱动测试夹具。
   - 基于 `envtest` 启动真实 `kube-apiserver + etcd`，验证 `RenderMinimalRBACYAMLWithOptions` 各开关组合签发的真实受限 SA Token：开启对应开关时执行伴生 Proxy / Session / App 操作零 `403`，关闭开关时精准返回 `403` 且与 `VerifyPermissions` 预检结果严格一致。

## 3. 验收标准

- [ ] **AC-1**：运行 `node frontend/scripts/e2e/select-e2e-specs.mjs --changed-file frontend/components/common/k8s/K8sImagePicker.tsx` 命中 `k8s` 组并输出两份 K8s 模板 spec；`--all` 模式包含全部非 `smokeExcludedSpecs` 模板用例。
- [ ] **AC-2**：`actionlint .github/workflows/*.yml` 全量通过；单改 `internal/pkg/k8s/rbac_templates.go` 时 `changes.outputs.helm == 'true'`。
- [ ] **AC-3**：故意在 Chart 或 Go K8s 渲染模板注入非法字段或高于 `1.22` 的不兼容字段时，`kubeconform -strict` 立即报错拦截。
- [ ] **AC-4**：`envtest` 集成测试在 CI（缓存二进制后 < 15s）稳定通过，真实证明最小 RBAC 模板无遗漏 verb/resource、无 `pods/proxy` 或 `services/proxy`。
- [ ] **AC-5**：`go test ./...`、`(cd agent && go test ./...)`、前端 `pnpm lint && pnpm exec tsc --noEmit && pnpm test` 与新增 Playwright 模板 spec 全部通过。

## 4. 明确非目标

- 不在本子任务启动 `kind` 节点或拉取容器镜像（归属 P2 / P3）。
