# 总体技术设计：平台自监控增强（v2）

## 1. 架构目标与边界

在保持 `11-18-platform-self-monitoring` 既有零外部依赖架构（进程内 `selfmetrics` → `embedts` 自抓取 → `promquery` → `PlatformSnapshot` → Web UI / CLI）的前提下，补齐"采得到、查得出、看得清、告得响、低开销"五环闭环：

```
GORM Trace ──┬─► selfmetrics (Counter/Histogram, 含 op/pool 标签 & 30s 桶) ──► embedts (独立自抓取节拍)
             └─► SlowSQLRingBuffer (进程内脱敏摘要 Top/Recent) ─────────────────────────┐
                                                                                         ▼
SQLite writeDB + readDB ─► DBStatsCollector(stx_write / stx_read) ──► embedts ──► PlatformSnapshot (并发查询)
Gin/gRPC/Subsystems ─────► selfmetrics + rules.Manager registry ───► embedts ──► MetricEvaluator (平台告警组)
                                                                                         │
                                                                                         ▼
                                                                       Web 平台页签 / stx CLI / 告警通知
```

## 2. 跨阶段核心契约

### 2.1 指标命名与低基数约束

- 所有 Server 自监控指标继续沿用 `stx_server_` 前缀，进入 `job="stx_embedded", instance="stx"`。
- 严格禁止高基数标签：
  - SQL 指标仅允许低基数枚举标签：`op`（`select`/`insert`/`update`/`delete`/`tx`/`other`）、`pool`（`write`/`read`/`default`）；**严禁将原始 SQL、表参数或动态 ID 放入 Prometheus 标签**。
  - 慢 SQL 具体语句与上下文（脱敏指纹、耗时、影响行数、错误摘要、`request_id`、触发时间）走进程内有界环形缓冲（默认容量 100 条），不进入 TSDB。
  - HTTP 路由继续使用 Gin 模板 `c.FullPath()`，未匹配归 `unmatched`；gRPC 拆分 Unary 延迟直方图与 Stream 活跃数/消息数/关闭状态计数。

### 2.2 向后兼容约束

- `GET /api/v1/monitoring/platform` 新增字段全部采用向后兼容的追加模式（JSON `omitempty` 或可空对象），不破坏既有字段语义与前端/CLI 旧版本反序列化。
- `GET /api/v1/health` 保持轻量存活探针语义返回 `200 OK`，新增 `GET /api/v1/health/ready`（或 `?check=ready`）承担依赖就绪检查（DB Ping + 可选依赖状态），避免现有只看 `/api/v1/health` 的部署脚本或安装烟测在初始化窗口误判。
- 平台告警恢复后，明确与 SeaTunnel 集群规则分离（`scope="platform"` 或独立内置规则组），不混入 `job="seatunnel_engine_http"` 匹配器。

### 2.3 安全与脱敏

- 慢 SQL 环形缓冲复用并强化 `sanitizeSQLForLog`（覆盖单引号字面量敏感字段与长文本截断），且接口仅对已登录管理员（或沿用平台页权限策略并在设计阶段明确）可见；不返回敏感凭据值。
- 遵循 AGENTS.md 与项目规范：不新增普通代码注释，用户可见错误通过 `locale.Pick` 单语返回，CLI 同步补齐所有新增或扩展接口能力。

## 3. 分阶段演进与回滚边界

- **阶段 1**（`12-07-platform-obs-p1-slow-sql-and-p0`）：聚焦 DB/慢 SQL 可见性与 P0 缺陷修复，独立可回滚，不改数据库表结构。
- **阶段 2**（`12-07-platform-obs-p2-alerts-and-subsystems`）：恢复平台告警评估并补齐控制面子系统指标，告警规则默认开关与通知冷却沿用现有投递缝，避免告警风暴。
- **阶段 3**（`12-07-platform-obs-p3-perf-and-telemetry`）：纯内部性能与可靠性优化（并发查询、单次 Gather、抓取解耦、OTel endpoint 透传），对外契约不变。
