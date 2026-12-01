# Design: K8s 与主机双形态分层 CI 架构与契约设计

> 关联 PRD：[prd.md](./prd.md)
> 关联调研：[research/ci-audit-and-substrate-matrix.md](./research/ci-audit-and-substrate-matrix.md)
> 执行计划：[implement.md](./implement.md)

---

## 1. 总体设计原则与 4 层防线架构

遵循仓库处理「SQLite / MySQL / PostgreSQL 多数据库」的同构思想——**底层差异尽量压在快速测试层全量跑满，重型端到端层只对异构适配切面做精炼陪跑，绝不将上层纯业务重套件乘以底座数**。

```mermaid
flowchart TB
    PR["Pull Request / Tag Push"] --> Filter["paths-filter 变更感知路由"]

    subgraph L0["L0: 秒级静态与 Mock UI 门禁 (< 2 min)"]
        Lint["actionlint 全工作流 + ESLint infra 真源门禁"]
        Schema["helm lint + chart_test.go + kubeconform (K8s 1.22 & 1.32)"]
        MockE2E["Playwright Smoke (k8s-host-onboarding + cluster/app 隔离模板)"]
    end

    subgraph L1["L1: Go 双底座单元与真 RBAC 契约 (2-3 min)"]
        DualUnit["Subtest Harness: bare_metal × k8s_session × k8s_app"]
        Envtest["envtest 真 APIServer: 最小 RBAC 零 403 / 开关关闭精准拦截"]
    end

    subgraph L2["L2: STX 控制面双部署形态升级门禁 (7-10 min, 按需/发版必跑)"]
        HostUpg["upgrade-from-latest.sh (systemd 二进制自升级)"]
        HelmUpg["ci-helm-kind-smoke.sh (kind Helm install/upgrade + local 接入 + 宿主机外部 Agent 滚动)"]
        CommonLib["scripts/lib/upgrade-verify-common.sh (共享 CLI 种子与存活断言)"]
        CommonLib -. 复用 .-> HostUpg & HelmUpg
    end

    subgraph L3["L3: SeaTunnel 引擎双形态 Real E2E (并行, 不增加墙钟等待)"]
        HostReal["既有主机 *-real (workbench / config / runtime-storage 等重业务单跑)"]
        K8sReal["k8s-engine-real (kind + 缓存 seatunnel:3.1.0, 覆盖 5 大异构切面 + Session/App, ~15m)"]
        SharedHelpers["frontend/e2e/helpers (ClusterFixtureProvider 解耦 clusterId 创建)"]
        SharedHelpers -. 复用 .-> HostReal & K8sReal
    end

    Filter --> L0 & L1
    Filter -->|控制面部署/DB/配置/自升级变更| L2
    Filter -->|引擎共享模块变更: 双路并行| HostReal & K8sReal
    Filter -->|纯主机变更| HostReal
    Filter -->|纯 K8s 变更| K8sReal
```

---

## 2. 核心设计契约

### 2.1 变更路由矩阵（`paths-filter` 双形态分流契约）

解决「改一块功能代码何时跑单份、何时跑双份」的精确映射：

| 变更路径类别 | 代表路径 | 触发的主机形态 Job | 触发的 K8s 形态 Job | 设计依据 |
| --- | --- | --- | --- | --- |
| **纯主机专属** | `agent/internal/installer/**`、`frontend/components/common/installer/**`、`internal/apps/stupgrade/**`、`frontend/components/common/plugin/{Install,Batch}*` | 对应 `installer-real` / `upgrade-real` / `plugin-real` | 不触发 `k8s-engine-real` | K8s 无 Agent 装包、无动态写插件 |
| **纯 K8s 引擎专属** | `internal/pkg/k8s/**`（除 `incluster*`）、`internal/apps/*/*k8s*`、`frontend/components/common/k8s/**`、`frontend/components/common/cluster/K8s*` | 不触发 7 个主机 `*-real` | `smoke (k8s 组)` + `k8s-engine-real` | 省去无关主机编译与装包耗时 |
| **跨底座引擎共享业务** | `internal/apps/{sync,config,diagnostics,monitoring}/**`（非纯 K8s 文件）、`internal/apps/cluster/{service,handler,health,webui,runtime_storage,stx_java_proxy}*`、`tools/stx-java-proxy/**`、`frontend/components/common/{sync,diagnostics}/**` | 受影响的 `workbench-real` / `config-real` / `runtime-storage-real` | **并行加跑 `k8s-engine-real`** | 同一业务改动覆盖双通道；因 `k8s-engine-real`（~15m）短于 `workbench-real`（~25m），并行零额外等待 |
| **STX 自身安装/配置/DB/自升级** | `deploy/helm/**`、`.github/docker/**`、`install/**`、`internal/db/**`、`internal/config/**`、`internal/apps/selfupgrade/**`、`internal/pkg/k8s/incluster*`、`internal/apps/host/{local_cluster,agent_endpoint}*` | `install-smoke` / `upgrade-from-latest`（按各自既有条件） | **`helm-kind-smoke`**（含升级与外部 Agent 闭环） | 控制面自身双部署形态对拍 |

---

### 2.2 L0 & L1：静态 Schema 校验与 Go 双底座/真 RBAC 契约

1. **`kubeconform` 双版本离线门禁（`ci-main.yml -> helm-chart-test`）**：
   - 对齐 `deploy/helm/stx/README.md` 声明的最低版本承诺：同时校验 `-kubernetes-version 1.22.0`（Application 模式 `Job.spec.suspend` 下限）与 `1.32.0`（主流新版），开启 `-strict -ignore-missing-schemas`。
   - 输入源包含两部分：
     - `deploy/helm/stx` 的 6 种代表性 values 渲染产物（默认 `split+sqlite`、`allInOne+sqlite`、`split+builtin-mysql`、`allInOne+builtin-postgresql`、`split+external-postgres+ingress`、`split+grpc-nodeport+rbac-all`）；
     - Go 测试导出的 `session_render.go`（Hybrid / Separated StatefulSet + Headless Svc + CM）与 `application.go`（STIP-41 Job + Svc + Secret + CM）渲染清单。
2. **Go 双底座 `Subtest Harness`（`internal/testutil/dualinfra` 或各域内 helper）**：
   - 提供统一的测试集群构造器，一次表驱动循环生成 `bare_metal`、`kubernetes_session`、`kubernetes_application_template` 三种集群上下文，供 `sync`（日志游标/流式下载、作业提交与状态对账、连接测试路由）、`config`（模板初始化与下发）、`diagnostics`（错误采集与 Thread Dump 路由）、`monitoring`（抓取目标生成与 `agent_offline` 告警跳过）直接复用。
   - 结构上预留 `yarn_session` 扩展点，避免未来新增底座时重写测试。
3. **真实 APIServer 最小 RBAC 契约测试（`envtest`）**：
   - 使用 `sigs.k8s.io/controller-runtime/pkg/envtest`（CI 缓存 `setup-envtest` 下载的 `kube-apiserver` + `etcd` 二进制，启动 < 3s，无需 Docker/kubelet）。
   - 在真实 APIServer 中创建目标 Namespace，apply `k8s.RenderMinimalRBACYAMLWithOptions` 生成的 Role + RoleBinding，通过 `TokenRequest` 获取 `stx-manager` 真实受限 JWT，驱动 `K8sClientManager` 执行真实 CRUD：
     - 默认最小权限档：读 Pod、创建/更新 STS/Deployment/Service/ConfigMap（含 272KB 伴生 Proxy binaryData）全部 `200/201`，且删除 STS、读写 Secret、创建 `batch/v1 Job` 必须返回 `403 Forbidden`；
     - 开启 `IncludeDeleteRules` / `IncludeSecretRules` / `IncludeAppSubmitRules` 后：对应删除、Secret 挂载、STIP-41 Job 创建→解挂与 Events 读取全部零 `403`；
     - 同时断言 `VerifyPermissions`（`SelfSubjectAccessReview`）返回的 `allowed` 布尔值与上述真实 API 调用结果 100% 吻合，杜绝「预检显示绿灯、实际执行 403」的漂移。

---

### 2.3 L2：STX Helm 控制面与外部 VM Agent 混合升级门禁（`scripts/ci-helm-kind-smoke.sh`）

充分利用 **GitHub Actions Ubuntu 宿主机天然处于 `kind` 容器集群外部** 的拓扑特征，零成本模拟「K8s 内控制面 + 集群外物理机/VM Agent」混合架构：

```mermaid
flowchart LR
    subgraph RunnerVM["GitHub Actions Ubuntu Runner (模拟集群外 VM)"]
        CLI["stx CLI (跨升级免重登 Token)"]
        ExtAgent["stx-agent 进程<br/>连 127.0.0.1:30890"]
    end

    subgraph KindCluster["kind 单节点集群 (extraPortMappings: 30880->HTTP, 30890->gRPC)"]
        subgraph NsSTX["Namespace: stx"]
            FE["stx-frontend (:17880 / NodePort 30880)"]
            BE["stx-backend (:17800, :17890)"]
            GRPCSvc["stx-grpc Service (NodePort 30890)"]
            PVC["stx-data PVC (subPath: data / packages / plugins / logs)"]
            AuthSec["stx-auth Secret (lookup 跨升级保留)"]
        end
        subgraph NsTarget["Namespace: seatunnel-ci"]
            Role["stx-manager Role & RoleBinding"]
        end
    end

    CLI -->|HTTP :30880| FE --> BE
    ExtAgent -->|gRPC :30890| GRPCSvc --> BE
    BE --> PVC & AuthSec
    BE -. in_cluster SA .-> Role
```

1. **升级基线来源**：
   - 从 GHCR OCI（`oci://ghcr.io/<owner>/charts/stx`）拉取最新已发布 Chart（若尚无稳定版 Chart 或可通过 `--from-chart` 指定最新预发/基线 tag；若首次引入或同版本重发则自动回退为「本地打包 `v0.0.0-base` 安装 → `v0.0.0-target` 升级」双阶段演练，确保任何分支均可独立跑通）。
2. **共享公共升级断言库（`scripts/lib/upgrade-verify-common.sh`）**：
   - 从 `scripts/ci-upgrade-from-latest.sh` 抽离 `cli_login`、`cli_call`、`seed_common_data`（创建 Webhook 通知渠道、工作台文件夹）与 `assert_common_post_upgrade`（校验版本号、前端 HTTP 200、旧 CLI Token 免重登调 `whoami` 成功、渠道与文件夹完整保留）。`ci-upgrade-from-latest.sh` 与 `ci-helm-kind-smoke.sh` 共同 source 该库，消除双维护。
3. **Helm 专属硬断言**：
   - **`local` 本集群自动接入闭环**：首次安装后 `GET /api/v1/hosts` 存在 `host_type=kubernetes, k8s_auth_mode=in_cluster` 主机（`local`）且 `status=connected`；通过 CLI/API 删除该主机后 `kubectl -n stx rollout restart deploy/stx-backend`，等待就绪后断言**未自动重建**（验证 PVC 上的 `data/k8s-local-cluster.dismissed`）；执行 `stx host k8s local register` 后重新恢复 `connected`。
   - **集群外 VM Agent 接入**：查询 `/api/v1/hosts/agent-endpoint` 验证 `grpc_exposed=true`、`service_node_port=30890`；在宿主机拉起 FROM 版 `stx-agent` 连入 `127.0.0.1:30890`，确认主机列表心跳 `online`。
   - **`helm upgrade` 三重持久化与刷新不变量**：
     - 升级前通过 API 保存一条加密 K8s Token 主机记录；`helm upgrade` 切换到当前代码构建并 `kind load` 导入的新镜像后，`stx-auth` 的 `session-secret` 与 `admin-password` 字节级不变，该加密主机仍可正常 `test-connection`/解密；
     - 容器内 `/opt/stx/lib/stx-java-proxy-v2.jar`、`/opt/stx/lib/stx-java-proxy-v3.jar`、`/opt/stx/lib/agent/stx-agent-linux-amd64` 的 SHA256 必须严格等于本次新构建 `dist/releases/` 对应产物（证明未被 PVC 遮蔽）；
     - `stx self-upgrade status` 返回 `deployment_type=kubernetes`；调用 Agent 滚动升级接口/CLI 将宿主机外部 `stx-agent` 升级到 TARGET 版本并断言新版本号生效。
   - **合一 + 内置数据库快检腿（Leg B）**：在独立 Namespace `stx-aio-pg` 执行 `helm install --set allInOne.enabled=true --set postgresql.enabled=true`，验证 `wait-for-postgresql` InitContainer、PostgreSQL StatefulSet 就绪、登录与健康检查 200，以及发送 SIGTERM 后日志无 `embedts` 锁损坏或 panic。

---

### 2.4 L3：SeaTunnel 引擎跨形态契约与 `k8s-engine-real` 设计

1. **Runner 资源预算与防 OOM 纪律（标准 GitHub `ubuntu-24.04`：4 vCPU / 16 GB RAM）**：
   - SeaTunnel 发行版默认 JVM 堆为 `1G–2G`，若多个测试 Namespace 的 Pod 同时常驻必触发容器 OOMKilled 或节点 `MemoryPressure`。
   - **硬约束**：
     - CI 创建 K8s Session 集群与 App 模板时，统一注入测试级 `jvm_options`（Master/Worker `-Xms256m -Xmx512m`）与伴生 Proxy 内存上限（`-Xmx256m`），容器 `requests.cpu=100m, requests.memory=384Mi`；
     - 三个测试场景（`st-deployed` → `st-adopted` → `st-apps`）采用**单 `kind` 集群内串行执行、跑完一段立即回收工作负载**策略，峰值并发 JVM 进程不超过 3 个（总堆 < 1.5 GB）。
2. **镜像预热与离线导入（防 Docker Hub 429 限流）**：
   - 沿用 `e2e.yml` 中 `scheduler-real` / `runtime-storage-real` 的成熟模式：使用 `actions/cache` 缓存 `/tmp/seatunnel-3.1.0-image.tar`（key: `k8s-e2e-seatunnel-image-3.1.0-v1`，拉取带 3 次退避重试），命中后直接 `kind load image-archive` 注入节点，Pod `imagePullPolicy: IfNotPresent` 秒级启动。
3. **可插拔 `ClusterFixtureProvider` 与 5 大异构切面契约覆盖**：
   - 在 `frontend/e2e/helpers/` 抽出 `ClusterFixtureProvider` 接口，使作业校验、连接探测、提交、状态轮询、日志游标与流式下载断言逻辑在主机与 K8s 间复用：
     - **阶段 1（`st-deployed` 一键部署 Session）**：覆盖 K8s Host 创建预检 → 部署 1M+1W StatefulSet → 272KB ConfigMap 伴生 Proxy `/healthz` + 只读插件列表 + 存储探测 → `FakeSource -> Console` 批/流作业提交、`:8080` 指标抓取、WebUI 代理、`PodLogs` 分页与流式下载 → 修改集群 `seatunnel.yaml` 同步至 `ConfigMap` → 镜像 Tag 滚动更新（可用本地 re-tag 的 `apache/seatunnel:3.1.0-ci-next` 秒级验证滚动，无需二次拉网） → 勾选清理资源卸载并断言无残留。
     - **阶段 2（`st-adopted` 纳管已有集群与无 Agent 诊断）**：预先 `kubectl apply` 单副本 Hybrid SeaTunnel → 验证发现接口 `already_adopted` 状态流转与纳管 → 触发 `K8sErrorLogCollector` 错误归组与 `pods/exec` JVM Thread Dump → 解绑删除 STX 集群记录，**硬断言原 StatefulSet 仍处于 Ready 且伴生 Proxy Deployment 已被删除**。
     - **阶段 3（`st-apps` STIP-41 Application 模式）**：创建 App 模板（验证 `stx_managed` 从伴生 Proxy 拉默认配置并按 `subPath` 挂载） → 提交批作业与流作业 → 断言 `auto_registered=true` 临时集群在 `/clusters` 主视图与工作台下拉框隐藏、在「App 运行实例」可见 → 校验双层对账与 K8s Events → 流作业取消/Savepoint 停止与 `restore-job-id` 恢复（断言新 `jobId != oldJobId`） → 执行一键清理后断言 `sync_job_instances` 历史不断链。

---

## 3. 重要权衡与风险控制（Trade-offs & Safeguards）

| 权衡点 | 备选方案 | 选定方案与理由 |
| --- | --- | --- |
| K8s 测试集群选型 | Minikube vs k3s vs `kind` | 选 **`kind`**：GitHub Actions 自带 Docker，`kind` 单二进制 5s 就位、~20s 起集群，原生支持 `kind load docker-image` / `image-archive` 与 `extraPortMappings`（零隧道直通 NodePort 测试宿主机外部 VM Agent） |
| 共享业务回归策略 | 全套 7 个 `*-real` 套 `matrix: [host, k8s]` vs 1 个精炼 `k8s-engine-real` 并行陪跑 | 选 **并行陪跑单套件**：80% 上层纯逻辑在主机已验透；把 5 个异构切面浓缩进单个 15 分钟 `k8s-engine-real`，既守住双形态一致性，又把每次 PR 新增 Runner 消耗控制在 1 个并行 Job 内，且未来可平滑扩展 `yarn-engine-real` |
| 镜像滚动升级测试素材 | 真实拉两个不同版本大镜像（耗时翻倍） vs 本地 `docker tag` 派生 Tag | 选 **本地派生 Tag**（`apache/seatunnel:3.1.0` → `apache/seatunnel:3.1.0-rollout-ci` 导入 `kind`）：完整走通 StatefulSet 滚动重建、Pod 重建与伴生 Proxy 同步滚动逻辑，网络流量与额外磁盘占用为 0 |
| 失败可观测性 | 仅保留测试脚本 stdout | 统一在 `if: always()` 执行 `kind export logs` + 导出全量受测 Namespace 的 `pods/sts/deploy/jobs/svc/cm/events/role/rolebinding` 快照与 STX 后端日志上传 Artifact |
