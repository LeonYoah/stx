# Design: CI P2 Helm 控制面与外部 Agent 升级门禁

> 父任务设计：[../12-01-k8s-dual-mode-ci/design.md](../12-01-k8s-dual-mode-ci/design.md)

## 1. 镜像与基线获取策略（兼容冷启动与重发 Tag）
- **TARGET 侧**：直接复用工作流当次 `package-release.sh` + `Dockerfile.{backend,frontend,all-in-one}` 构建出的本地镜像（如 `stx-backend:ci-amd64`），经 `kind load docker-image` 导入，不依赖外部推送。
- **FROM（升级基线）侧**：
  - 优先查询 GHCR 已发布的最新稳定版 Chart（`oci://ghcr.io/<owner>/charts/stx`）及对应 GHCR 镜像（用于真实检验跨历史正式版的 Selector 不可变性，如 `1.6.0-beta.1+`）；
  - 当远端尚无可用稳定版 Chart 或同版本号重发（`FROM == TARGET`）时，自动回退为「以同一份镜像打 `v0.0.0-base` tag + 注入哨兵旧 proxy/agent 文件模拟旧版 → `helm upgrade` 到 `v0.0.0-ci.<run>`」模式，确保任何环境 100% 可执行不空转。

## 2. `kind` 网络映射契约
```yaml
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
    extraPortMappings:
      - containerPort: 30880
        hostPort: 30880
        listenAddress: "127.0.0.1"
      - containerPort: 30890
        hostPort: 30890
        listenAddress: "127.0.0.1"
```
- 前端开启 `service.type=NodePort, service.nodePort=30880`（避免 `kubectl port-forward` 在 Pod 重启期间断连导致脚本脆弱）；
- gRPC 开启 `grpc.service.type=NodePort, grpc.service.nodePort=30890, grpc.externalAddr=127.0.0.1:30890`；
- 宿主机 `stx-agent` 使用独立临时工作目录 `$WORK_DIR/ext-agent` 直接连 `127.0.0.1:30890`，避免污染 Runner `/opt/stx`。

## 3. 工作流编排位置
- 挂接在 `.github/workflows/docker-build-check.yml`（补充 `deploy/helm/**`、`internal/db/**`、`internal/config/**`、`internal/apps/selfupgrade/**`、`internal/pkg/k8s/incluster*`、`internal/apps/host/{local_cluster,agent_endpoint}*` 触发路径）：直接复用已有 `package-release` 与 `build-images (amd64)` 产物，避免重复编译 Go/Java/Next.js！
- 同时提供 `workflow_call` 入口（或脚本直接消费 `release-on-tag.yml` 已构建好的镜像与 `dist/releases`），供 `release-on-tag.yml` 在 `publish-helm-chart` 前调用。
