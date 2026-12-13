# STX Helm Chart

STX 是 SeaTunnel 的运维管理平台。本 Chart 将 STX 部署到 Kubernetes，支持前后端分离与 all-in-one 两种形态、SQLite / 内置数据库 / 外部数据库三种存储方式，并可自动纳管 STX 所在的集群。

## 1. 前置条件

- Kubernetes 最低版本（1.23 及以下未经完整回归测试）：
  - 仅部署 STX 及管理 Session 集群：≥ 1.18（不开 Chart Ingress）；启用 Chart Ingress（`networking.k8s.io/v1`）需 ≥ 1.19
  - 使用 K8s Application 模式（依赖 `Job.spec.suspend` 与 `ttlSecondsAfterFinished`）：需 ≥ 1.22（1.24+ 全量 GA）
- Helm ≥ 3.8（用到 `lookup` 函数与 OCI registry 支持，`< 3.8` 需 `HELM_EXPERIMENTAL_OCI=1`）
- 集群有默认 StorageClass（持久化默认开启）；若无，用 `--set persistence.enabled=false`（数据不持久）
- 镜像默认从 `ghcr.io` 拉取；国内环境见第 4 节

## 2. 获取 Chart

```bash
# 方式一：GHCR OCI（推荐）
helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> -n stx --create-namespace

# 方式二：GitHub Release 页面下载的离线包 stx-<version>.tgz
helm install stx stx-<version>.tgz -n stx --create-namespace

# 方式三：仓库源码
helm install stx deploy/helm/stx -n stx --create-namespace
```

镜像 tag 默认取 Chart 的 appVersion（与发版镜像 tag 一致，如 `1.6.0-beta.1`）。

## 3. 部署形态与命令

下面所有命令中的 `<version>` 替换为发布版本号（不带 `v` 前缀）。安装涉及**两个命名空间**：`-n stx` 运行 STX 控制面，`rbac.targetNamespaces` 指定 STX 要管理的 SeaTunnel 业务命名空间（不写时默认复用 `-n stx`；若指定独立命名空间，需先 `kubectl create ns <ns>`，或按第 6 节显式开启 `--set rbac.createTargetNamespaces=true`）。

### ① 前后端分离 + 内置 MySQL（默认）

```bash
helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace \
  --set "rbac.targetNamespaces={seatunnel-prod}"
```

### ② 国内环境一键加速（华为云 SWR 多架构镜像）

```bash
helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace \
  --set image.mirror=cn \
  --set "rbac.targetNamespaces={seatunnel-prod}"
```

`image.mirror=cn` 自动将 STX 与内置数据库镜像切换为 `swr.cn-east-3.myhuaweicloud.com/stx`（与 Docker Compose `.env.cn.example` 保持完全一致的 tag：`mysql:8.4`、`postgres:16-alpine`，均提供 `linux/amd64` + `linux/arm64` 双架构）；也可通过 `image.registry`、`mysql.image.repository`、`postgresql.image.repository` 单独覆写。安装提示默认输出中文，传入 `--set locale=en` 可切换为英文。

### ③ 分离 + 内置 PostgreSQL

```bash
helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace \
  --set postgresql.enabled=true \
  --set "rbac.targetNamespaces={seatunnel-prod}"
```

内置数据库（默认内置 MySQL，或 `--set postgresql.enabled=true` 自动切换为内置 PostgreSQL）面向**试用和小规模部署**，单副本、无 HA、无自动备份；两者只能启用一个，生产请使用外部数据库。

### ④ 轻量 SQLite（关闭内置 MySQL）

```bash
helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace \
  --set database.type=sqlite \
  --set "rbac.targetNamespaces={seatunnel-prod}"
```

### ⑤ 分离 + 外部 MySQL

数据库与账号需预先创建好（Chart 不执行建库），密码放进 Secret（配置 `database.host` 后会自动关闭内置 MySQL）：

```bash
kubectl -n stx create secret generic stx-db-secret --from-literal=password='<db密码>'

helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace \
  --set database.type=mysql \
  --set database.host=<mysql地址> \
  --set database.name=stx \
  --set database.username=stx \
  --set database.existingSecret=stx-db-secret \
  --set "rbac.targetNamespaces={seatunnel-prod}"
```

`database.port` 缺省自动取 3306。`database.passwordKey` 可改 Secret 里的键名（默认 `password`）。

### ⑥ 外部 PostgreSQL

```bash
kubectl -n stx create secret generic stx-db-secret --from-literal=password='<db密码>'

helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace \
  --set database.type=postgres \
  --set database.host=<postgres地址> \
  --set database.name=stx \
  --set database.username=stx \
  --set database.existingSecret=stx-db-secret \
  --set "rbac.targetNamespaces={seatunnel-prod}"
```

注意 `database.type` 必须是 `postgres`（不是 `postgresql`，后端只识别 `sqlite|mysql|postgres`），端口缺省 5432。

### ⑦ All-in-One 与数据库的组合

`--set allInOne.enabled=true` 可与上面任意数据库方式叠加（内置 MySQL / 内置 PostgreSQL / SQLite / 外部数据库），互斥校验规则相同。

### 使用 values 文件

```yaml
# my-values.yaml
locale: zh
image:
  mirror: cn
database:
  type: mysql
  host: mysql.infra.svc.cluster.local
  name: stx
  username: stx
  existingSecret: stx-db-secret
rbac:
  targetNamespaces: ["seatunnel-prod", "seatunnel-dev"]
```

```bash
helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace -f my-values.yaml
```

## 4. 国内环境与私有镜像仓库

国内直连推荐一键参数 `--set image.mirror=cn`，会统一使用华为云 SWR（`swr.cn-east-3.myhuaweicloud.com/stx`）拉取 STX 与内置数据库镜像。如需指向企业私有仓库，可显式覆盖：

```bash
helm install stx oci://ghcr.io/leonyoah/charts/stx --version <version> \
  -n stx --create-namespace \
  --set image.registry=registry.internal.example/stx \
  --set mysql.image.repository=registry.internal.example/library/mysql \
  --set postgresql.image.repository=registry.internal.example/library/postgres
```

## 5. 访问暴露

默认 `ClusterIP`，用 port-forward 访问：

```bash
kubectl -n stx port-forward svc/stx-frontend 17880:17880   # allInOne 时 svc/stx
```

- **NodePort**：`--set service.type=NodePort --set service.nodePort=30880`（留空则随机分配）
- **Ingress**：`--set ingress.enabled=true --set ingress.host=stx.example.com`，可选 `ingress.className`、`ingress.tls`（数组）、`ingress.annotations`（map）。路径 `/` 指向前端 Service。

## 6. 命名空间划分与 RBAC 授权（rbac.targetNamespaces）

STX 在 Kubernetes 中区分**两个命名空间角色**：

1. **STX 控制面命名空间**（`helm install ... -n stx --create-namespace` 中的 `stx`）：运行 STX 自身的 backend、frontend、内置数据库和 PVC，由 `--create-namespace` 自动创建。
2. **SeaTunnel 目标命名空间**（`rbac.targetNamespaces`）：用于部署或纳管 SeaTunnel 引擎集群。
   - **不填 `rbac.targetNamespaces`**：默认复用 STX 控制面所在的 release 命名空间（`stx`），无需额外建命名空间。
   - **指定独立目标命名空间**（如 `--set "rbac.targetNamespaces={seatunnel-prod}"`）：默认**不会**自动创建目标命名空间（`rbac.createTargetNamespaces: false`），避免 Helm 接管已有业务命名空间导致冲突，也防止误操作影响真实集群。请先由管理员执行 `kubectl create ns seatunnel-prod`。
   - **全新环境按需自动补建**：确需安装时自动创建尚未存在的目标命名空间，可显式开启 `--set rbac.createTargetNamespaces=true`。该开关会自动跳过 release 自身命名空间及集群中已存在的命名空间，且创建的 `Namespace` 固定带 `"helm.sh/resource-policy": keep` 注解，执行 `helm uninstall` 时**不会删除**目标命名空间及其中的 SeaTunnel 集群和 PVC（离线 `helm template` / GitOps 渲染无法调用 `lookup` 探测集群现存状态，不建议在已有命名空间的 GitOps 流程中开启）。

STX 会在每个目标命名空间创建 `<release>-manager` Role 和 RoleBinding，绑定到 release 命名空间的 STX ServiceAccount。核心权限只读 Pod/Pod 日志并管理 services/configmaps/statefulsets/deployments/replicasets，**不含 `pods/proxy` / `services/proxy`**。可选开关：

- `rbac.createTargetNamespaces`（默认 `false`）：按需自动创建 `rbac.targetNamespaces` 中尚未存在的非 release 命名空间（带 `helm.sh/resource-policy: keep`，卸载保留）
- `rbac.allowDelete`（默认 `true`）：仅限授权命名空间内删除 SeaTunnel 工作负载、Service 和受管 ConfigMap 所需的删除权；若希望禁止 STX 删除任何 K8s 资源可设 `--set rbac.allowDelete=false`
- `rbac.allowSecrets`（默认 `false`）：读写 secrets（保存 kubeconfig 等敏感凭据）
- `rbac.allowApplication`（默认 `false`）：Kubernetes Application 模式提交作业所需的 batch/jobs 管理、pods 删除回收、events 读取、secrets 读写

追加命名空间：先 `helm get values stx -n stx -o yaml > stx-values.yaml`（把新命名空间追加到 `rbac.targetNamespaces`），再 `helm upgrade stx <chart> -n stx -f stx-values.yaml`；Helm ≥ 3.14 也可直接用 `helm upgrade stx <chart> -n stx --reset-then-reuse-values --set "rbac.targetNamespaces={旧ns,新ns}"`。或在主机详情页复制界面给出的授权命令由管理员手工执行。

## 7. 持久化布局

单个 PVC（`<release>-data`）按子路径挂载，重启/升级不丢数据：

| 挂载路径（PVC 内 subPath） | 内容 |
| --- | --- |
| `/opt/stx/data`（PVC 根） | `stx.db` SQLite、`storage/`（上传文件与临时产物）、`tsdb/`（内置监控数据）、`k8s-local-cluster.dismissed`（删除 STX 所在集群主机后的防重建标记） |
| `/opt/stx/lib/packages`（`lib/packages`） | SeaTunnel 安装包，单版本可达数 GB |
| `/opt/stx/lib/plugins`（`lib/plugins`） | 连接器插件 jar |
| `/opt/stx/logs`（`logs`） | `stx.log` 等日志 |

**不持久化的内容**：`/opt/stx/lib` 其余部分（`lib/agent/*`、`lib/stx-java-proxy-v2/v3.jar`）随镜像发布，刻意不做持久挂载——否则升级后 `cp -rn` 种子机制会保留旧 jar。

- 默认 `persistence.size=50Gi`；计划保存多个 SeaTunnel 版本安装包/插件时建议 ≥100Gi
- 内置数据库各自独立 PVC（`<release>-mysql-data` / `<release>-postgresql-data`，默认 20Gi）
- `persistence.storageClass` / `persistence.existingClaim`（数据库为 `mysql.persistence.*` / `postgresql.persistence.*`）可复用已有存储
- **`helm uninstall` 会删除 Chart 创建的 PVC 及其数据**——卸载前先备份；只删应用不删数据可用 `persistence.existingClaim` 指向手工创建的 PVC

## 8. 管理员密码与 Session Secret

首次安装随机生成，存于 `<release>-auth` Secret（`helm upgrade` 通过 `lookup` 保留不变）：

```bash
kubectl -n stx get secret stx-auth -o jsonpath='{.data.admin-password}' | base64 -d
```

自带凭据：`auth.existingSecret=<secret名>`，需含键 `session-secret`、`admin-password`（可用 `auth.sessionSecretKey` / `auth.adminPasswordKey` 改键名），此时 Chart 不再创建 auth Secret。

## 9. 升级、回滚、卸载

```bash
# 推荐：把当前生效的自定义值落盘，再带 -f 升级
helm get values stx -n stx -o yaml > stx-values.yaml
helm upgrade stx oci://ghcr.io/leonyoah/charts/stx --version <新版本> \
  -n stx -f stx-values.yaml

# 或单步（需要 Helm ≥ 3.14）：新 Chart 默认值 + 旧自定义值 + 命令行覆盖
helm upgrade stx oci://ghcr.io/leonyoah/charts/stx --version <新版本> \
  -n stx --reset-then-reuse-values

# 回滚
helm rollback stx -n stx

# 卸载（注意会删除 Chart 创建的 PVC，数据一并丢失）
helm uninstall stx -n stx
```

- `image.tag` 默认跟随新版 Chart 的 appVersion，**不要**常规地 `--set image.tag=<版本>`——除非确实要锁死镜像版本，否则它会把 tag 钉死在旧值上。
- 不要用 `--reuse-values`：它只复用旧 release 的已存值、不会并入新 Chart 新增的 values 默认值（新键缺失会直接渲染报错）。

auth / 内置数据库 Secret 在升级中保持不变，登录态与数据不受影响。注意：K8s 部署形态下**应用内自升级被禁用**，版本变更只能走 `helm upgrade`。

## 10. 完整参数表

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `locale` | `zh` | 安装后 `NOTES.txt` 提示语言（`zh` / `en`） |
| `image.mirror` | `""`（等同 `global`） | 镜像源快捷切换：`""`/`global` 使用 GHCR + Docker Hub；`cn` 统一使用华为云 SWR（`swr.cn-east-3.myhuaweicloud.com/stx`） |
| `image.registry` | `""`（按 `image.mirror` 解析） | 显式覆写 STX 镜像 registry |
| `image.backend` | `stx-backend` | 后端镜像名 |
| `image.frontend` | `stx-frontend` | 前端镜像名 |
| `image.allInOne` | `stx-all-in-one` | 合一镜像名 |
| `image.tag` | `""`（取 Chart appVersion） | 镜像 tag |
| `image.pullPolicy` | `IfNotPresent` | 拉取策略 |
| `imagePullSecrets` | `[]` | 私有 registry 拉取凭据（适用于 STX 和内置数据库 pod） |
| `podAnnotations` / `podLabels` | `{}` / `{}` | 附加到全部工作负载 Pod 的注解和标签（不影响 `selector.matchLabels`） |
| `allInOne.enabled` | `false` | 合一形态：单 Deployment+单 Service 暴露 17880/17800/17890 |
| `backend.resources` / `extraEnv` | `{}` / `[]` | 后端/合一容器 resources 和自定义额外环境变量 |
| `backend.podSecurityContext` / `securityContext` | `{}` / `{}` | 后端/合一（含等待数据库 initContainer）安全上下文 |
| `backend.nodeSelector` / `tolerations` / `affinity` | `{}` / `[]` / `{}` | 后端/合一 pod 调度约束 |
| `frontend.replicas` | `1` | 前端副本数（分离形态） |
| `frontend.resources` / `extraEnv` | `{}` / `[]` | 前端容器 resources 和自定义额外环境变量 |
| `frontend.podSecurityContext` / `securityContext` | `{}` / `{}` | 前端安全上下文 |
| `frontend.nodeSelector` / `tolerations` / `affinity` | `{}` / `[]` / `{}` | 前端 pod 调度约束 |
| `persistence.enabled` | `true` | 数据 PVC；为 false 时改挂 emptyDir（数据随 pod 重建丢失） |
| `persistence.size` | `50Gi` | 数据 PVC 容量 |
| `persistence.accessModes` | `["ReadWriteOnce"]` | 数据 PVC 访问模式 |
| `persistence.storageClass` | `""`（默认 SC） | 存储类 |
| `persistence.existingClaim` | `""` | 复用已有 PVC |
| `database.type` | `""`（自动） | `""`（默认内置 MySQL）/ `sqlite` / `mysql` / `postgres` |
| `database.host` | `""` | 外部库地址；填写后自动关闭内置 MySQL，启用内置库时必须为空 |
| `database.port` | `0` | 缺省按类型取 3306/5432 |
| `database.name` | `stx` | 库名（内置库也用它建库） |
| `database.username` | `""` | 外部库用户名；内置库默认 `stx` |
| `database.existingSecret` | `""` | 外部库密码 Secret |
| `database.passwordKey` | `password` | 上述 Secret 中的键名 |
| `mysql.enabled` | `null`（自动启用） | 内置 MySQL（试用/小规模，无 HA/备份）；设为 `false` 可切回 SQLite |
| `mysql.image.repository` / `tag` / `pullPolicy` | `""`（按 `image.mirror` 解析）/ `8.4` / `IfNotPresent` | 内置 MySQL 镜像 |
| `mysql.auth.existingSecret` / `passwordKey` / `rootPasswordKey` | `""` / `password` / `root-password` | 自带凭据 Secret 及其键名 |
| `mysql.persistence.enabled` / `size` / `accessModes` / `storageClass` / `existingClaim` | `true` / `20Gi` / `["ReadWriteOnce"]` / `""` / `""` | 内置 MySQL 存储（挂载 `subPath: mysql`） |
| `mysql.resources` / `podSecurityContext` / `securityContext` | `{}` / `{}` / `{}` | MySQL 资源和安全上下文 |
| `mysql.nodeSelector` / `tolerations` / `affinity` | `{}` / `[]` / `{}` | MySQL pod 调度约束 |
| `postgresql.enabled` | `false` | 内置 PostgreSQL（设为 `true` 自动关闭默认内置 MySQL） |
| `postgresql.image.repository` / `tag` / `pullPolicy` | `""`（按 `image.mirror` 解析）/ `16-alpine` / `IfNotPresent` | 内置 PostgreSQL 镜像 |
| `postgresql.auth.existingSecret` / `passwordKey` | `""` / `password` | 自带凭据 Secret 及其密码键名 |
| `postgresql.persistence.enabled` / `size` / `accessModes` / `storageClass` / `existingClaim` | `true` / `20Gi` / `["ReadWriteOnce"]` / `""` / `""` | 内置 PostgreSQL 存储 |
| `postgresql.resources` / `podSecurityContext` / `securityContext` | `{}` / `{}` / `{}` | PostgreSQL 资源和安全上下文 |
| `postgresql.nodeSelector` / `tolerations` / `affinity` | `{}` / `[]` / `{}` | PostgreSQL pod 调度约束 |
| `auth.existingSecret` | `""` | 自带 session/admin 凭据 Secret |
| `auth.sessionSecretKey` / `adminPasswordKey` | `session-secret` / `admin-password` | 上述 Secret 键名 |
| `app.externalURL` | `""`（默认集群内 DNS 指向后端） | 后端集群内回调地址，写入 `STX_EXTERNAL_URL` |
| `app.consoleURL` | `""`（开启 `ingress.enabled` 且设 `ingress.host` 时自动推导） | 控制台外部访问地址，写入 `STX_CONSOLE_URL`；开启 Ingress 时同步推导 `STX_PUBLIC_URL` 供外部主机接入建议，不覆盖 `STX_EXTERNAL_URL` |
| `service.type` | `ClusterIP` | 前端/合一 Service 类型 |
| `service.frontendPort` | `17880` | Service 暴露端口 |
| `service.nodePort` | `""` | NodePort 模式下指定端口 |
| `service.annotations` | `{}` | 前端/合一 Service 注解（如云厂商 LoadBalancer 注解） |
| `ingress.enabled` | `false` | 生成 Ingress |
| `ingress.className` / `host` / `tls` / `annotations` | `""` / `""` / `[]` / `{}` | Ingress 配置，路径 `/api` → 后端、`/` → 前端 |
| `rbac.create` | `true` | 创建 Role/RoleBinding |
| `rbac.targetNamespaces` | `[]`（=release 命名空间） | STX 可管理的 SeaTunnel 目标命名空间列表 |
| `rbac.createTargetNamespaces` | `false` | 自动补建尚未存在的非 release 目标命名空间（带 `helm.sh/resource-policy: keep`，卸载不删） |
| `rbac.allowDelete` | `true` | 允许删除授权命名空间内的 SeaTunnel 工作负载/Service/受管 ConfigMap |
| `rbac.allowSecrets` / `allowApplication` | `false` | 见第 6 节 |
| `serviceAccount.create` | `true` | 创建 STX ServiceAccount |
| `serviceAccount.name` | `""` | 自定义 SA 名；`create=true` 时默认为 `<release>`，`create=false` 且留空时用 `default` |
| `localCluster.autoRegister` | `true` | 自动接入 STX 所在集群（主机名 `local`） |
| `timezone` | `Asia/Shanghai` | 容器时区（`TZ`） |

## 11. STX 所在集群自动接入

容器内检测到 in-pod 环境后，STX 自动把所在集群登记为主机 **`local`**（重名时 `local-2` 递增；`localCluster.autoRegister=false` 可关闭）。删除这台主机后写入 `data/k8s-local-cluster.dismissed` 标记，重启不再重建；需要恢复时执行：

```bash
curl -X POST http://<stx>/api/v1/hosts/k8s/local   # 需登录态与写操作确认头
stx host k8s local register                        # 或 CLI
```
