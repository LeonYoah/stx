# Implement: STX Helm 部署与本集群自动接入

各阶段按顺序执行。每个阶段完成后先跑本阶段的验证命令，通过后再进入下一阶段。设计细节以 `design.md` 为准。

## 阶段 1：后端运行时与配置
- [ ] `internal/config/config.go`：在 `applyEnvironmentOverrides` 中补充 4 个环境变量，并在 `config` 包的测试中覆盖。
- [ ] `internal/router/router.go`：改为 `http.Server` 加 `signal.NotifyContext`，收到退出信号时优雅关闭。
- [ ] `internal/apps/selfupgrade`：识别 kubernetes 部署类型并给出对应提示；同步修改测试和 CLI 输出。
- 验证：`go test ./internal/config/... ./internal/apps/selfupgrade/... ./internal/router/... ./internal/cmd/...`

## 阶段 2：in_cluster 认证、本集群登记、发现结果标记已纳管、API 与 CLI
- [ ] 新建 `internal/pkg/k8s/incluster.go`，实现 `DetectLocalRuntime`，并补测试。
- [ ] `client_manager.go`：新增 `AuthModeInCluster`；`WhoAmIServiceAccountRef` 支持 `BearerTokenFile`。补测试。
- [ ] `host/service.go`：in_cluster 认证校验仅在 Pod 内放行；访问方式默认值按推断规则设置；Delete 时写入 dismissed 标记文件。修改 `service_test.go` 中的相关断言。
- [ ] 新建 `host/local_cluster.go`：实现 `LocalClusterInfo` 和 `EnsureLocalCluster`，补测试。测试覆盖首次登记、幂等、dismissed 后跳过、显式调用时清除标记、名称冲突。
- [ ] `host/k8s.go`：namespaces 接口返回 403 时回退；discover 结果回填已纳管字段；新增 local 的 GET 和 POST handler。
- [ ] `cluster`：实现 `AdoptedK8sWorkloadLookup`，并在 router 中注入；router 启动时异步执行 `EnsureLocalCluster`。
- [ ] `internal/pkg/k8s/discovery.go`：新增已纳管相关字段。
- [ ] `rbac_templates.go`：新增 `RenderNamespaceGrantYAML`，补测试。测试需断言不包含 proxy，且 subject 的 namespace 正确。
- [ ] 同步 operation 路由基线和 capability registry，补 Swagger 注解。
- [ ] CLI：新增 `stx host k8s local` 和 `stx host k8s local register`；`host create` 支持 in_cluster；discover 输出增加已纳管列。补 `internal/cmd` 测试。
- 验证：`go test ./...`、`(cd agent && go test ./...)`

## 阶段 3：前端
- [ ] services 和 types 中增加 local 相关接口、`K8sAuthMode` 新增 `in_cluster`、发现结果增加已纳管字段。
- [ ] 新增 `isLocalK8sHost`；在 HostTable 和 HostDetail 中显示「本集群」Badge，并隐藏凭据相关内容。
- [ ] CreateHostDialog：增加「接入本集群」卡片；访问方式收进高级选项，默认 `external`。
- [ ] ClusterMain：增加发现提示横幅；CreateClusterDialog 和 K8sAdoptClusterSection 支持预选 host 和 namespace，已纳管的候选项置灰。
- [ ] 主机详情页增加「授权新命名空间」区块，复用 `renderNamespaceGrantYAML`。
- [ ] 补全 zh 和 en 两套 i18n；在 `frontend/lib/__tests__` 中补模板测试和组件测试。
- 验证：`cd frontend && pnpm test && pnpm exec tsc --noEmit && pnpm lint`

## 阶段 4：Helm Chart 与本机端到端验证
- [ ] 新建 `deploy/helm/stx/`，按 design §8 编写模板。
- [ ] 跑 `helm lint` 和 `helm template`，覆盖以下组合：默认 / allInOne / mysql+existingSecret / postgres / 多个 targetNamespaces / ingress。
- [ ] 本机 OrbStack 端到端验证：
  - 打包 release 产物并在本地构建镜像（`install/package-release.sh` 加 Dockerfile）。OrbStack 的 K8s 可以直接使用本地镜像。
  - `helm install stx deploy/helm/stx -n stx --create-namespace --set rbac.targetNamespaces={seatunnel-e2e-session} --set image.tag=<local>`
  - 检查以下几项：Pod 就绪；`GET /api/v1/hosts/k8s/local` 返回正常；本集群状态为 connected；发现结果中能看到 `e2esess`，且未被标记为已纳管。
  - 删除本集群主机后执行 `rollout restart`，确认不会被重建；再调用 `POST` 重新接入。
  - 执行 `helm upgrade`，确认 session-secret 不变；SIGTERM 时日志显示优雅退出。
  - 完成后保留 release，交给 lead 验收；不要动其他命名空间里已有的工作负载。

## 执行记录
- 阶段 1 到 4 均已完成。本机 OrbStack 端到端验证全部通过，release `stx` 保留在命名空间 `stx` 中。
- macOS 上执行 `install/package-release.sh` 时，脚本默认下载 linux 版 node 去构建前端，在本机无法运行。这次的绕过办法是：构建期间临时把 `.cache/release/build/node-runtime/` 换成 darwin 版 node，构建完成后换回 linux 版再打包。该问题以后单独处理。
- 已知的既有失败（与本任务无关）：
  - `TestDeleteClusterRejectsExpiredOrReusedConfirmation`：非 UTC 时区下 SQLite 按字符串比较时间导致失败。
  - `TestDetectFrontendFallsBackToProcScan`：macOS 的 ps 行为与 Linux 不同。

## 风险与回滚点
- `router.Serve` 的退出路径改动会影响所有部署形态，需要确认 `go run main.go server` 在本地按 Ctrl-C 时能正常退出。
- `service_test.go` 中 in_cluster 的断言语义改变，需确认没有误放行 Pod 外的请求。
- 访问方式默认值改为 `external` 只影响新建的主机。CLI 和前端未显式传值的调用方需要逐一检查。
- 本机端到端验证只允许写 `stx` 命名空间，以及 `seatunnel-e2e-session` 中的 Role 和 RoleBinding。
