# STX Helm 部署与本集群自动接入

## Goal

用户执行一条 `helm install` 就能把 STX 装进 Kubernetes。装好后，STX 会自动识别自己所在的集群，登记为「本集群」，并提示用户这个集群里已经存在、但还没纳管的 SeaTunnel 集群，用户确认后才纳管。面向用户的 K8s 接入概念收敛为两件互不相干的事：「安装形态」和「集群接入」。用户不需要同时理解认证方式和访问方式两套枚举。

## Confirmed Facts

- 仓库里还没有 STX 自身的 Helm Chart 或 K8s 清单，现有部署资产只有 `deploy/docker/`。镜像已经有 `stx-backend`、`stx-frontend`、`stx-all-in-one` 三种。
- 后端存在以下有状态组件，所以只能单副本运行：内嵌 TSDB（`data/tsdb`）、内存会话、Reconciler、gRPC Agent 连接。
- `internal/pkg/k8s/client_manager.go` 目前只支持 `kubeconfig` 和 `token` 两种认证；`in_cluster` 认证已在 `e0ecc18b` 下线，测试里断言会拒绝它。
- `k8s_access_mode` 取值是 `in_cluster` 或 `external`，空值时默认 `in_cluster`。这对裸机或 Docker 部署的 STX 不合理。
- `apiserver_proxy` 访问模式已在 `8cad61b4b` 移除。控制面 RBAC 明确不包含 `pods/proxy` 和 `services/proxy`，有测试守护。本任务不恢复它。
- `Discoverer` 已经能识别 SeaTunnel 的 StatefulSet 和 Deployment。纳管去重逻辑在 `internal/apps/cluster/k8s.go` 的 `checkDuplicateAdoptedK8sWorkload`。
- `config.applyEnvironmentOverrides` 目前只覆盖数据库和时区。
- `router.Serve()` 直接调用 `r.Run()`，没有处理 SIGTERM 来优雅退出。
- selfupgrade 检测到 `kubepods` 时返回 `deployment_type=docker` 和 compose 提示。
- RBAC 模板在 Go 端（`rbac_templates.go`）和前端（`frontend/lib/k8s-rbac-templates.ts`）各有一份。现有 RoleBinding 的 subject 和 Role 在同一个命名空间，不支持跨命名空间授权。

## Decisions (confirmed with user)

1. Helm 只部署 STX，不部署 SeaTunnel。
2. 发现的 SeaTunnel 集群只做提示，用户手动确认后才纳管，不自动纳管。
3. RBAC 默认按命名空间授权（Role + RoleBinding），可以列出多个目标命名空间，不默认使用 ClusterRole。
4. 给新命名空间授权的方式：UI 提供可复制的 YAML 和 kubectl 命令。Helm 也可以通过 `rbac.targetNamespaces` 预先授权。
5. 数据库默认 SQLite + PVC，也支持外部 MySQL 或 PostgreSQL（使用已有的 Secret）。前后端分离和 all-in-one 两种形态都要支持。
6. STX 所在的集群在 UI 上叫「本集群」。其他集群只叫「Kubernetes 集群」，不叫「外部集群」。
7. 访问方式不再作为主表单上的平级选项，改为系统推断：本集群用直连；其他集群用集群外入口；直连作为高级选项保留。
8. 不恢复 apiserver 代理访问模式。

## Requirements

### R1 Helm Chart（`deploy/helm/stx/`）
- `values.yaml` 的默认配置：前后端分离。backend 是一个 Deployment，`replicas: 1`、`strategy: Recreate`；frontend 是一个 Deployment；数据库用 SQLite，数据放在 PVC 里。
- 设置 `allInOne.enabled=true` 时切换到 all-in-one 镜像，只运行一个 Pod，PVC 和 RBAC 语义保持不变。
- `database.type` 支持 `sqlite|mysql|postgres`。外部数据库的密码从 `database.existingSecret` 读取。
- `session_secret` 和初始管理员密码放在 Secret 里。首次安装时随机生成，升级时用 `lookup` 保留原值。也支持 `existingSecret`。
- `app.external_url` 默认是 backend Service 的集群内 DNS 地址，`console_url` 可以自行配置。
- Service 包括 frontend 17880、backend 17800 和 gRPC 17890，默认都是 ClusterIP。frontend 可以选 NodePort 或 LoadBalancer，也可以开启 Ingress。
- ServiceAccount 加上每个 `rbac.targetNamespaces` 里的 Role 和 RoleBinding（RoleBinding 的 subject 指向 STX 自己所在的命名空间）。规则与 `RenderMinimalRBACYAMLWithOptions` 一致，用 `rbac.allowDelete`、`rbac.allowSecrets`、`rbac.allowApplication` 三个开关分别控制可选块。`targetNamespaces` 为空时默认取 Release 所在的命名空间。
- 通过环境变量把 Pod 的命名空间、ServiceAccount 名、目标命名空间列表和本集群自动登记开关注入后端。
- `helm lint` 和 `helm template` 在所有组合下都通过。

### R2 后端运行时与配置
- 新增以下环境变量覆盖：`STX_SESSION_SECRET`、`STX_DEFAULT_ADMIN_PASSWORD`、`STX_EXTERNAL_URL`、`STX_CONSOLE_URL`。
- 收到 SIGINT 或 SIGTERM 时，HTTP 服务调用 `Shutdown`，现有的 defer（gRPC、embedts 等）都要正常执行。
- selfupgrade 在 K8s 环境下返回 `deployment_type=kubernetes`，并给出 `helm upgrade` 提示。

### R3 本集群认证与登记
- 恢复 `k8s_auth_mode=in_cluster`，底层使用 `rest.InClusterConfig()`，支持 token 文件自动轮换。只有 STX 运行在 Pod 内时才允许创建；否则仍然返回 `ErrK8sAuthModeInvalid`。
- `WhoAmIServiceAccountRef` 在只有 `BearerTokenFile` 时也要能正常工作。
- 启动时自动登记本集群：开关打开且检测到运行在 Pod 内时，如果还没有 `in_cluster` 主机、并且用户没有主动删除过，就创建一个名为「本集群」的 K8s 主机。访问方式为 `in_cluster`，命名空间取目标命名空间列表的第一个，然后执行一次连通性和 RBAC 探测。
- 用户删除本集群主机后，重启时不会再自动重建。用户可以通过 API、UI 或 CLI 主动重新接入。
- 对 in_cluster 主机列出命名空间时，如果因为没有权限被拒绝（403），回退为返回完整的目标命名空间列表。
- 新建 K8s 主机时如果没有指定访问方式：`in_cluster` 认证对应 `in_cluster` 访问；其他认证方式对应 `external` 访问。已有主机的数据不变。

### R4 发现与纳管提示
- 发现接口返回的每个集群新增 `already_adopted`、`adopted_cluster_id`、`adopted_cluster_name` 三个字段，匹配规则和 `checkDuplicateAdoptedK8sWorkload` 一致。
- 新增接口 `GET /api/v1/hosts/k8s/local`，返回本集群的运行时信息和登记状态。
- 新增接口 `POST /api/v1/hosts/k8s/local`，用于主动接入或重新接入本集群，可以重复调用。

### R5 前端
- 主机列表和详情页给本集群主机显示「本集群」标签。本集群主机隐藏凭据轮换和凭据到期提示。
- 新建 K8s 主机：如果 STX 在 Pod 内且本集群还没登记，提供「接入本集群」一键入口。访问方式选择从主表单移到折叠的高级选项里，默认值按推断规则显示。
- 集群列表页：本集群里发现未纳管的 SeaTunnel 集群时，显示一条提示横幅，点击后进入现有的纳管流程，并预先选好主机和命名空间。用户确认后才真正纳管。
- 纳管列表里，已纳管的候选项标注「已纳管（集群名）」并置灰。
- 本集群主机详情页提供「授权新命名空间」，生成可复制的跨命名空间 Role 和 RoleBinding YAML，以及对应的 kubectl 命令。
- 所有文案走 next-intl，中英文都要有。

### R6 CLI
- `stx host k8s local`：查看本集群信息。
- `stx host k8s local register`：主动接入本集群。
- 现有的 `host create` 支持 `--k8s-auth-mode in_cluster`，访问方式默认值和后端保持一致。
- discover 命令的输出包含已纳管字段。

## Acceptance Criteria

- [ ] 所有组合（分离/合一 × SQLite/MySQL/PG × 单个/多个目标命名空间 × 是否开启 Ingress）下，`helm lint deploy/helm/stx` 和 `helm template` 都通过。
- [ ] 在本机 OrbStack 上执行 `helm install`，命名空间为 `stx`，目标命名空间为 `seatunnel-e2e-session`：Pod 就绪；登录后主机列表自动出现「本集群」，状态为 connected；集群页提示发现了 `e2esess`。
- [ ] 删除本集群主机后执行 `kubectl rollout restart`，本集群主机不会被自动重建。调用 `POST /api/v1/hosts/k8s/local` 后可以重新接入。
- [ ] `helm upgrade` 之后 `session_secret` 不变，已有的加密凭据仍然可以正常解密。
- [ ] Pod 收到 SIGTERM 后日志显示优雅退出，embedts 正常关闭。
- [ ] 运行在 Pod 外时创建 `in_cluster` 主机仍然返回 400。在 Pod 内（通过测试注入）可以创建。
- [ ] 不指定访问方式新建 kubeconfig 或 token 主机时，默认 `external`。
- [ ] 发现结果正确标注已纳管的集群。
- [ ] 以下检查全部通过：`go test ./...`、`(cd agent && go test ./...)`、`cd frontend && pnpm test && pnpm exec tsc --noEmit && pnpm lint`。

## Out of Scope

- Helm 部署 SeaTunnel；自动纳管。
- 默认使用 ClusterRole，或支持动态发现所有命名空间。
- 恢复 apiserver 代理访问模式。
- 在 Chart 里内置 MySQL 或 PostgreSQL；后端多副本或高可用。
- 发布流程推送 OCI Chart，以及 `values-cn.yaml`（后续再做）。
- 预建引擎 ServiceAccount（`seatunnel-application`），继续沿用现有 UI 生成的 YAML。
- 修复 external 模式下 WebUI 和 job endpoint 可能调用 pods/proxy 的不一致。只记录，后续单独核实。

## Open Questions

- 无阻塞问题。用户删除本集群主机后，重启时不再自动重建。为此需要持久化一个标记文件 `data/k8s-local-cluster.dismissed`（Helm 部署时 `data/` 位于 PVC 上）。
