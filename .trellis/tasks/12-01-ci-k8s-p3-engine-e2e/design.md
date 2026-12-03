# Design: CI P3 SeaTunnel 引擎跨形态契约与 `k8s-engine-real`

> 父任务设计：[../12-01-k8s-dual-mode-ci/design.md](../12-01-k8s-dual-mode-ci/design.md)

## 1. `ClusterFixtureProvider` 抽象接口
在 `frontend/e2e/helpers/cluster-provider.ts` 定义统一契约：
```ts
export interface ClusterFixtureContext {
  clusterId: number;
  infraType: 'bare_metal' | 'kubernetes_session' | 'kubernetes_application_template';
  engineVersion: string;
}
```
把作业创建/校验/连接探测/提交/状态对账/日志游标与流式下载抽为接受 `ClusterFixtureContext` 的共享断言套件，避免 `k8s-engine-real.spec.ts` 与 `workbench-real.spec.ts` 复制粘贴 API 断言代码；未来新增 `yarn_session` 时直接复用同一断言集。

## 2. Runner 内存与端口规划
- 在宿主机直接启动当前仓库源码编译的 `stx server` + Next.js（与 `run-real-installer.sh` 一致，方便 Playwright 调试与采集后端日志），将 `kind` API Server 与 NodePort 暴露给宿主机 `stx server`（`external` 访问模式，同时覆盖 NodePort 指标/Master HTTP 通路）。
- 内存峰值控制：
  - 阶段 1 `st-deployed`：Master (`512Mi`) + Worker (`512Mi`) + 伴生 Proxy (`256Mi`) ≈ `1.3Gi`，阶段末调用卸载 API 彻底清空 Pod；
  - 阶段 2 `st-adopted`：单 Hybrid Pod (`512Mi`) + 伴生 Proxy (`256Mi`) ≈ `0.8Gi`，阶段末解绑后再由脚本 `kubectl delete ns st-adopted` 回收；
  - 阶段 3 `st-apps`：伴生 Proxy (`256Mi`) + 单作业 Master (`512Mi`) + 1 Worker (`512Mi`) ≈ `1.3Gi`。
  - 任意时刻容器总内存 < `2.5Gi`（含 `kind` 控制面），在 GitHub 标准 Runner 上留有充足余量。

## 3. 镜像预热与派生 Tag 技巧
- 缓存路径：`/tmp/seatunnel-3.1.0-k8s-e2e.tar`（key: `k8s-e2e-seatunnel-image-3.1.0-v1`）。
- 导入前在宿主机执行 `docker tag apache/seatunnel:3.1.0 apache/seatunnel:3.1.0-rollout-ci`，一次性 `kind load docker-image apache/seatunnel:3.1.0 apache/seatunnel:3.1.0-rollout-ci`，零网络开销测试 Session 集群不可变镜像滚动升级与伴生 Proxy 联动重建。
