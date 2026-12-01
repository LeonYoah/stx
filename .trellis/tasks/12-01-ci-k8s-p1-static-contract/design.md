# Design: CI P1 静态门禁、Schema 校验与双底座契约

> 父任务设计：[../12-01-k8s-dual-mode-ci/design.md](../12-01-k8s-dual-mode-ci/design.md)

## 1. E2E Smoke 选择器防漏检不变量
- 在 `frontend/scripts/e2e/select-e2e-specs.mjs` 中补齐 `k8s` 与 `diagnostics` 分组外，新增一条单元测试（或在 CI step 自检）：扫描 `frontend/e2e/*.spec.ts` 目录下所有文件，断言**每一个文件要么在 `allSpecs` 中，要么显式登记在 `smokeExcludedSpecs`（重型 `*-real`）或 `auth.setup.ts` 中**，从根源杜绝以后新增 `.spec.ts` 再次沦为孤儿文件。

## 2. `kubeconform` 校验矩阵
- 固定二进制版本（如 `v0.6.7`），在 `ci-main.yml -> helm-chart-test` 下载校验 SHA256 后对以下渲染流执行 `kubeconform -strict -summary -kubernetes-version <1.22.0|1.32.0>`：
  1. `helm template stx deploy/helm/stx -n stx`（默认分离 + SQLite）
  2. `--set allInOne.enabled=true`
  3. `--set mysql.enabled=true`
  4. `--set allInOne.enabled=true --set postgresql.enabled=true`
  5. `--set database.type=postgres --set database.host=db.example.com --set ingress.enabled=true --set ingress.host=stx.example.com`
  6. `--set grpc.service.type=NodePort --set grpc.service.nodePort=30890 --set rbac.allowDelete=true --set rbac.allowSecrets=true --set rbac.allowApplication=true`
  7. Go 测试导出的 SeaTunnel Session（Hybrid/Separated）与 STIP-41 Application YAML 文档流。

## 3. `envtest` 最小 RBAC 真鉴权设计
- 通过环境变量 `KUBEBUILDER_ASSETS` 检测二进制：CI 的 `backend-core-test` 通过 `setup-envtest` 注入并缓存资产目录（未配置本地环境时仅在本地开发机优雅 `t.Skip`，CI 上通过显式环境变量 `STX_REQUIRE_ENVTEST=1` 强制不得跳过，防静默失效）。
- 使用 `adminConfig` 创建 Namespace `seatunnel-rbac-test`、`ServiceAccount/stx-manager` 及由 `RenderMinimalRBACYAMLWithOptions` 反序列化生成的 `Role` + `RoleBinding`，调用 `AuthenticationV1().ServiceAccounts().CreateToken` 签发短期 Token，构造受限 `kubernetes.Interface` 执行真实资源操作与 `VerifyPermissions` 对拍。
