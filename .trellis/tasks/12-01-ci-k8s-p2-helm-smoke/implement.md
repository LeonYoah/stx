# Implement: CI P2 Helm 控制面与外部 Agent 升级门禁

## 执行清单
1. **抽取升级验证公共库**
   - [ ] 新建 `scripts/lib/upgrade-verify-common.sh`，迁入 `cli_has`、`cli_call`、`cli_token`、`api_call`、`start_webhook_sink`、`seed_common_data`、`assert_common_post_upgrade`。
   - [ ] 改造 `scripts/ci-upgrade-from-latest.sh` source 公共库，自检语法与本地模拟执行。
2. **实现 `scripts/ci-helm-kind-smoke.sh`**
   - [ ] 实现 `kind` 集群创建/销毁与失败 `collect_k8s_diagnostics` trap。
   - [ ] 实现 Leg A：`helm install` → `local` 主机自动登记/删除防重建/重新注册断言 → 宿主机 `stx-agent` NodePort 接入 → `seed_common_data` → `helm upgrade` → Secret `lookup` 不变、加密凭据可解密、单 PVC `subPath` 资产刷新 SHA256 对拍、`deployment_type=kubernetes` 与外部 Agent 滚动升级断言。
   - [ ] 实现 Leg B：`allInOne + postgresql.enabled=true` 部署就绪、健康登录与 SIGTERM 优雅关闭断言。
3. **接入 GitHub Actions 工作流**
   - [ ] 更新 `.github/workflows/docker-build-check.yml`：补齐触发路径，新增 `helm-kind-smoke` Job（依赖 amd64 镜像产物）。
   - [ ] 更新 `.github/workflows/release-on-tag.yml`：在 `publish-helm-chart` 前增加 Helm 升级冒烟门禁。
   - [ ] 将新脚本加入 `ci-main.yml` 的 `shellcheck` 列表。

## 验证命令
```bash
bash -n scripts/lib/upgrade-verify-common.sh scripts/ci-upgrade-from-latest.sh scripts/ci-helm-kind-smoke.sh
shellcheck -x -S error scripts/lib/upgrade-verify-common.sh scripts/ci-upgrade-from-latest.sh scripts/ci-helm-kind-smoke.sh
actionlint .github/workflows/docker-build-check.yml .github/workflows/release-on-tag.yml .github/workflows/ci-main.yml
```
