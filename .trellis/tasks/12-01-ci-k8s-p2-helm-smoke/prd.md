# CI P2：Helm 控制面生命周期、本集群接入与外部 Agent 升级门禁

> 父任务：[12-01-k8s-dual-mode-ci](../12-01-k8s-dual-mode-ci/prd.md)
> 总体设计参考：[../12-01-k8s-dual-mode-ci/design.md](../12-01-k8s-dual-mode-ci/design.md)
> 本任务技术边界与执行清单：[design.md](./design.md) | [implement.md](./implement.md)
> 前置依赖：可独立实施（建议在 P1 的 `actionlint` 与 Chart Schema 门禁就位后合入）

## 1. 目标

把 Helm 纳入与 `systemd` 二进制安装/升级对等的 **STX 控制面第一等部署形态门禁**：复用同一套 CLI 种子数据与升级后存活断言，在单节点 `kind` 集群中实测验证 **`helm install` → `local` 本集群自动接入与防重建 → 宿主机外部 VM Agent 经 NodePort 接入 → `helm upgrade`（Secret `lookup` 保密文 + 单 PVC `subPath` 不遮蔽新镜像内置 jar/agent + 外部 Agent 滚动升级）** 以及 **内置数据库 + 合一镜像 + SIGTERM 优雅退出**，并接入发版门禁。

## 2. 需求范围

1. **抽离跨部署形态通用升级验证库（`scripts/lib/upgrade-verify-common.sh`）**
   - 从 `scripts/ci-upgrade-from-latest.sh` 抽离与 `systemd` 无关的 CLI 登录、确认重试调用、通用数据植入（通知渠道 + 工作台目录）及升级后通用断言（Token 免重登有效、数据保留、版本号一致、前端 HTTP 200）。
   - 保持 `scripts/ci-upgrade-from-latest.sh` 对外接口、环境变量与退出码 100% 兼容。
2. **`kind` Helm 控制面与外部 VM Agent 升级冒烟（`scripts/ci-helm-kind-smoke.sh`）**
   - **Leg A（分离形态 + SQLite PVC + gRPC NodePort 混合管控升级）**：
     - 起 `kind` 集群（映射 `30880` HTTP、`30890` gRPC NodePort），安装基线版 Chart + 镜像；
     - 断言 `local` 主机自动登记且 `status=connected`；删除 `local` 后 `rollout restart`，断言 `data/k8s-local-cluster.dismissed` 阻止自动重建；执行 `stx host k8s local register` 恢复；
     - 保存一条带加密 Token 的 K8s 主机记录，调公共 `seed` 植入渠道与目录；
     - 在 GitHub Runner 宿主机（模拟集群外 VM）启动基线版 `stx-agent` 连入 `127.0.0.1:30890`，断言 `/api/v1/hosts/agent-endpoint` 状态正确且 Agent 心跳在线；
     - 执行 `helm upgrade` 升级至当前代码构建的 Chart 与本地镜像：断言 `stx-auth` Secret（`session-secret` / `admin-password`）未变、加密主机凭据正常解密、公共 `assert` 全部通过、容器内 `/opt/stx/lib/stx-java-proxy-v{2,3}.jar` 与 `/opt/stx/lib/agent/*` SHA256 与本次新发版产物完全一致、`stx self-upgrade status` 返回 `deployment_type=kubernetes`，并通过 Agent 滚动升级将宿主机 `stx-agent` 升至目标版本。
   - **Leg B（`allInOne` + 内置 PostgreSQL + SIGTERM 优雅退出）**：
     - 在独立 Namespace 部署 `allInOne.enabled=true, postgresql.enabled=true`，验证 `wait-for-postgresql` InitContainer、StatefulSet PVC、Selector 隔离、健康检查与登录，以及 Pod 重建/终止时 SIGTERM 正常关闭 `embedts` 无 panic。
   - **失败现场自动收集**：脚本 `EXIT` trap 自动执行 `kind export logs` 并导出全 Namespace 资源/事件 YAML 与宿主机 Agent 日志。
3. **CI 工作流与发版门禁接线**
   - 在 PR / `main` 上监听 `deploy/helm/**`、`.github/docker/**`、`install/package-release.sh`、`internal/db/**`、`internal/config/**`、`internal/apps/selfupgrade/**`、`internal/pkg/k8s/incluster*`、`internal/apps/host/{local_cluster,agent_endpoint}*` 自动触发；
   - 在 `.github/workflows/release-on-tag.yml` 中作为 `publish-helm-chart` 的前置门禁守护发版。

## 3. 验收标准

- [ ] **AC-1**：`scripts/ci-upgrade-from-latest.sh` 改造后原有 systemd 跨版本升级测试完全无回归。
- [ ] **AC-2**：`scripts/ci-helm-kind-smoke.sh` 在 `ubuntu-latest` Runner 稳定跑通 Leg A + Leg B（总耗时 ≤ 12 分钟），上述持久化、Secret `lookup`、内置资产不遮蔽与外部 Agent 滚动升级断言全部命中。
- [ ] **AC-3**：人为破坏 `secret.yaml` 的 `lookup` 或在 `pvc.yaml` 错挂 `/opt/stx/lib` 根路径时，脚本能准确失败并指出具体断言项。
- [ ] **AC-4**：通过 `shellcheck -x -S error` 与 `actionlint` 门禁，失败时 Artifact 包含完整 `kind` 导出日志。

## 4. 明确非目标

- 不在本子任务拉取或运行 SeaTunnel 引擎镜像（归属 P3）。
