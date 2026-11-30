# Design: STX Helm 部署与本集群自动接入

## 1. 概念边界

| 维度 | 何时决定 | 何处呈现 |
| --- | --- | --- |
| 安装形态（二进制/Compose/Helm × 分离/合一 × SQLite/外部 DB） | 安装时 | Helm values / 文档，产品 UI 不出现 |
| 集群接入（本集群 / Kubernetes 集群） | 运行时 | 主机列表 |

底层字段 `k8s_auth_mode`、`k8s_access_mode` 保留。UI 不再把两者作为平级决策：

| 场景 | auth | access |
| --- | --- | --- |
| 本集群（STX 在 Pod 内，自动登记） | `in_cluster` | `in_cluster` |
| 其他 Kubernetes 集群（默认） | `kubeconfig` / `token` | `external` |
| 其他集群 + 网络已打通（高级） | `kubeconfig` / `token` | `in_cluster` |

## 2. 运行时探测（`internal/pkg/k8s/incluster.go`，新文件）

```go
type LocalRuntime struct {
    InPod            bool
    Namespace        string
    ServiceAccount   string
    APIURL           string
    TargetNamespaces []string
    AutoRegister     bool
}
func DetectLocalRuntime() LocalRuntime
var inClusterConfigFn = rest.InClusterConfig
```
- 判断是否在 Pod 内：`KUBERNETES_SERVICE_HOST` 非空，且 `inClusterConfigFn()` 返回成功。
- Namespace 优先取 `STX_POD_NAMESPACE`（Downward API 注入），否则读 `/var/run/secrets/kubernetes.io/serviceaccount/namespace`。
- ServiceAccount 取 `STX_SERVICE_ACCOUNT`；为空时由后续的 WhoAmI 探测补齐，此处可以为空。
- TargetNamespaces 取 `STX_K8S_TARGET_NAMESPACES`（逗号分隔，去空、去重）。为空时取 `[Namespace]`。
- AutoRegister 取 `STX_K8S_LOCAL_AUTO_REGISTER`，值为 `true` 或 `1` 时开启，默认关闭。Helm 默认会注入 `true`。
- 测试通过包级变量 `inClusterConfigFn` 和环境变量注入，不依赖真实 Pod。

## 3. in_cluster 认证

- `client_manager.go` 新增 `AuthModeInCluster AuthMode = "in_cluster"`，`BuildRESTConfig` 增加对应分支，直接返回 `inClusterConfigFn()`。指纹只包含 mode，token 轮换由 client-go 的 `BearerTokenFile` 自动处理。
- `WhoAmIServiceAccountRef`：`BearerToken` 为空且 `BearerTokenFile` 非空时，读取该文件后再按现有逻辑解析 JWT `sub`。
- `host/service.go` 的 `validateK8sHost` 和 `Update`：
  - `authMode == "in_cluster"` 时要求 `k8s.DetectLocalRuntime().InPod`，否则返回 `ErrK8sAuthModeInvalid`。
  - 认证通过后清空 kubeconfig、token、CA 字段，`K8sAPIURL` 设为 runtime 的 APIURL，`K8sCredentialExpiresAt=nil`。
- 访问方式默认值：`accessMode == ""` 时，`in_cluster` 认证对应 `in_cluster` 访问，其他认证对应 `external`。只影响新建主机和 Update 中显式切换认证方式的情况，不迁移存量数据。
- `ErrK8sAuthModeInvalid` 文案更新为包含 in_cluster（仅 Pod 内可用）。
- `service_test.go` 中“in_cluster 必须拒绝”的用例改成在 Pod 外断言拒绝，再新增一个注入 InPod 后断言成功的用例。

## 4. 本集群登记（`internal/apps/host/local_cluster.go`，新文件）

```go
const LocalClusterHostName = "本集群"
type LocalClusterInfo struct {
    Available        bool     `json:"available"`
    Namespace        string   `json:"namespace,omitempty"`
    ServiceAccount   string   `json:"service_account,omitempty"`
    APIURL           string   `json:"api_url,omitempty"`
    TargetNamespaces []string `json:"target_namespaces"`
    HostID           uint     `json:"host_id,omitempty"`
    HostName         string   `json:"host_name,omitempty"`
    Dismissed        bool     `json:"dismissed"`
}
func (s *Service) LocalClusterInfo(ctx) (*LocalClusterInfo, error)
func (s *Service) EnsureLocalCluster(ctx, explicit bool) (*Host, error)
```
- 已存在的本集群通过 `host_type=kubernetes AND k8s_auth_mode='in_cluster'` 查找第一条，不依赖主机名，用户改名后仍然能找到。
- 主机名默认取 `LocalClusterHostName`。如果名称已被占用，依次尝试 `本集群-2`、`本集群-3` 等。
- 新建的本集群主机：命名空间取 TargetNamespaces[0]，access 为 `in_cluster`，`K8sDefaultServiceAccount` 留空。保存后同步执行一次现有的连通性和 RBAC 探测（`runK8sProbe` 的链路），用结果回写 status、version、permission_mode。探测失败不影响登记成功。
- 删除标记文件：`STX_DATA_DIR`（默认 `data`）下的 `k8s-local-cluster.dismissed`。
  - `Delete` 删除的主机如果是 in_cluster 主机，就写入这个标记文件。
  - `EnsureLocalCluster(explicit=true)` 会先删掉标记，再登记。
  - 启动时调用的 `EnsureLocalCluster(explicit=false)`：标记存在就跳过。
- 启动入口：`router.Serve()` 在 DB 初始化和 host service 构造完成后调用。条件是 `rt.InPod && rt.AutoRegister`。调用放在 goroutine 里，带 30s 超时，只记录日志，不阻塞启动。
- 列出命名空间：`ListK8sNamespaces` 遇到 403 时，如果主机是 in_cluster 主机，就返回 runtime 的 TargetNamespaces，否则维持现有行为。

## 5. 发现结果标注已纳管

- `k8s.DiscoveredCluster` 新增三个字段：`AlreadyAdopted bool json:"already_adopted"`、`AdoptedClusterID uint json:"adopted_cluster_id,omitempty"`、`AdoptedClusterName string json:"adopted_cluster_name,omitempty"`。
- host 包不能 import cluster 包，否则会出现循环依赖。因此在 host.Handler 上增加注入点：
  ```go
  type AdoptedK8sWorkloadLookup func(ctx context.Context, hostID uint, namespace string) (map[string]AdoptedRef, error)
  func (h *Handler) SetAdoptedK8sWorkloadLookup(fn AdoptedK8sWorkloadLookup)
  ```
  key 是工作负载名，AdoptedRef 包含集群的 `{ID, Name}`。由 cluster.Service 提供实现，复用 `checkDuplicateAdoptedK8sWorkload` 的匹配口径（同 host、同 namespace，master/worker/hybrid 任一工作负载名命中即可）。router 负责完成注入。
- `DiscoverK8sSeaTunnelClusters` 拿到发现结果后逐个回填这三个字段。lookup 未注入或调用出错时，字段保持零值，不影响主流程。

## 6. API 与 CLI

| API | 说明 | CLI |
| --- | --- | --- |
| `GET /api/v1/hosts/k8s/local` | 返回 LocalClusterInfo | `stx host k8s local` |
| `POST /api/v1/hosts/k8s/local` | `EnsureLocalCluster(explicit=true)`，返回 Host。不在 Pod 内时返回 400 | `stx host k8s local register` |
| `GET /api/v1/hosts/:id/k8s/discover` | 新增已纳管字段 | 现有 discover 输出加列 |

- 路由注册在 `hostRouter` 下，必须放在 `/:id` 路由之前或与之不冲突（现有的 `/k8s/test-connection` 已经是这种写法）。
- 两个新接口都要补 Swagger 注解，并同步到 `internal/operation` 的路由基线（`route_baseline.json`）和 capability registry（具体按仓库现有约定执行）。

## 7. 运行时与配置

- `applyEnvironmentOverrides` 新增 `STX_SESSION_SECRET`、`STX_DEFAULT_ADMIN_PASSWORD`（映射到 `c.Auth`，对应的嵌套字段以 model 为准）、`STX_EXTERNAL_URL`、`STX_CONSOLE_URL`。环境变量非空时才覆盖。
- 优雅退出：`r.Run` 改为 `&http.Server{Addr, Handler: r}`，在 goroutine 里 `ListenAndServe`，主协程等待 `signal.NotifyContext(ctx, SIGINT, SIGTERM)`，收到信号后调用 `srv.Shutdown(15s)`，然后 return，让现有 defer 依次执行。`ListenAndServe` 返回非 `ErrServerClosed` 的错误时仍然 `log.Fatalf`。
- selfupgrade：判断条件 `os.Getenv("KUBERNETES_SERVICE_HOST") != ""` 的检查放在 docker 判定之前。命中时返回 `deployment_type=kubernetes`，提示文案为 `helm upgrade <release> <chart> --reuse-values --set image.tag=<version>` 这一类。`types.go` 中对应的注释同步更新为三值。CLI 的 self-upgrade 输出也要兼容 `kubernetes`。

## 8. Helm Chart（`deploy/helm/stx/`）

```
Chart.yaml values.yaml values.schema.json(可选不做) templates/
  _helpers.tpl NOTES.txt
  configmap.yaml          # config.yaml：log.output=stdout、database 段、external_url
  secret.yaml             # session-secret / admin-password（lookup 保持）
  pvc.yaml                # data（RWO，默认 10Gi），可 existingClaim
  serviceaccount.yaml
  rbac.yaml               # range targetNamespaces → Role + RoleBinding(subject ns = .Release.Namespace)
  backend-deployment.yaml # allInOne=false 时
  frontend-deployment.yaml# allInOne=false 时
  allinone-deployment.yaml# allInOne=true 时
  services.yaml           # frontend / backend(http+grpc)
  ingress.yaml            # ingress.enabled
```

关键 values：
```yaml
image: {registry: ghcr.io/leonyoah, tag: "", pullPolicy: IfNotPresent}
allInOne: {enabled: false}
backend: {resources: {}, nodeSelector: {}, tolerations: [], affinity: {}}
frontend: {replicas: 1, resources: {}}
persistence: {enabled: true, size: 10Gi, storageClass: "", existingClaim: ""}
database: {type: sqlite, host: "", port: 0, name: stx, username: "", existingSecret: "", passwordKey: password}
auth: {existingSecret: "", sessionSecretKey: session-secret, adminPasswordKey: admin-password}
app: {externalURL: "", consoleURL: ""}
service: {type: ClusterIP, frontendPort: 17880, nodePort: ""}
grpc: {exposed: false}
ingress: {enabled: false, className: "", host: "", tls: [], annotations: {}}
rbac: {create: true, targetNamespaces: [], allowDelete: false, allowSecrets: false, allowApplication: false}
serviceAccount: {create: true, name: ""}
localCluster: {autoRegister: true}
```
- 后端 Pod 的 env：
  - `STX_POD_NAMESPACE`：通过 fieldRef 取值。
  - `STX_SERVICE_ACCOUNT`、`STX_K8S_TARGET_NAMESPACES`（join ","）、`STX_K8S_LOCAL_AUTO_REGISTER`。
  - `STX_SESSION_SECRET`、`STX_DEFAULT_ADMIN_PASSWORD`：取自 secretKeyRef。
  - `STX_DATABASE_*`：仅在使用外部 DB 时注入。
  - `STX_EXTERNAL_URL`：默认 `http://<fullname>-backend.<ns>.svc.cluster.local:17800`；all-in-one 时为 `<fullname>.<ns>`。
- 后端 Pod：`strategy: Recreate`；`terminationGracePeriodSeconds: 30`；readiness 和 liveness 都用 `/api/v1/health:17800`；PVC 挂到 `/opt/stx/data`；`/opt/stx/lib` 用 emptyDir，由 entrypoint 从 default-lib 补齐。
- 前端 Pod：env `BACKEND_BASE_URL=http://<fullname>-backend:17800`，探针打 `/` 的 17880 端口。
- rbac.yaml 的规则必须与 `RenderMinimalRBACYAMLWithOptions` 的三个可选块逐条一致，并且不允许包含 `pods/proxy`、`services/proxy`。另外为 STX 自身所在的 Release 命名空间增加只读规则：`selfsubjectaccessreviews` 不需要单独授权；`namespaces` 的 list 权限需要 ClusterRole，所以不授予，由 403 回退逻辑兜底。

## 9. 前端

- `frontend/lib/services/host/`：新增 `getLocalCluster()` 和 `registerLocalCluster()`；`K8sAuthMode` 类型增加 `'in_cluster'`；DiscoveredCluster 类型增加三个已纳管字段。
- 判断是否为本集群用 `host.host_type === 'kubernetes' && host.k8s_auth_mode === 'in_cluster'`，抽成 `isLocalK8sHost(host)` 放在 host-status.ts 或同级 util。
- HostTable / HostDetail：本集群主机显示「本集群」Badge；隐藏凭据轮换、到期提示和凭据编辑。
- CreateHostDialog（K8s 分支）：
  - `getLocalCluster()` 返回 `available && !host_id` 时，在顶部显示「接入本集群」卡片。点击后调用 register，然后关闭对话框并刷新列表。
  - 访问方式 RadioCards 移进「高级选项」折叠区，默认值为 `external`。
- 集群列表页（ClusterMain）：`available && host_id` 时，遍历 `target_namespaces` 调用 discover，统计 `!already_adopted` 的数量。数量大于 0 时显示 Info 横幅，点击「查看并纳管」后打开 CreateClusterDialog 的纳管分支，并预选 host 和 namespace（需要给 CreateClusterDialog 和 K8sAdoptClusterSection 增加初始值 props）。横幅的显隐要做到零塌陷。
- K8sAdoptClusterSection：`already_adopted` 的候选项置灰，并显示「已纳管（{name}）」。
- 本集群主机详情页增加「授权新命名空间」小节：输入命名空间后，用 `frontend/lib/k8s-rbac-templates.ts` 新增的 `renderNamespaceGrantYAML(targetNs, subjectNs, subjectSA, opts)` 生成 Role 和跨命名空间 RoleBinding，不包含 SA 定义。同时提供两个复制按钮：复制 YAML、复制 `kubectl apply -f - <<'EOF' … EOF` 命令。规则复用已有的 manager 规则块。
- Go 端 `rbac_templates.go` 同步新增 `RenderNamespaceGrantYAML`，保持两端模板对称，并补对应的 Go 测试。
- i18n 的 zh 和 en 都要补齐，访问方式相关文案改为「直连集群网络（高级）」「集群外入口」。

## 10. 兼容与回滚

- 存量主机的 access/auth 字段不变。存量 in_cluster 访问的主机行为不变。
- 不改表结构，也不需要 DB 迁移。
- Chart 是新增文件，不影响 compose 部署。
- 回滚方式：撤销 `localCluster.autoRegister`，或者直接删掉本集群主机（删除时会写入标记文件，重启后不会重建）。
