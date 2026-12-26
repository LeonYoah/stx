# 数据库规范

> 本项目的数据库使用模式与约定。

---

## 概述

项目使用 **GORM** 做关系型持久化。支持的数据库为 **SQLite**（默认）、**MySQL** 和 **PostgreSQL**。数据库在 `internal/db/database.go` 中初始化并维持单 `*gorm.DB` 实例；统一开启 `SkipDefaultTransaction: true` 与 `TranslateError: true`（三库唯一键冲突统一返回 `gorm.ErrDuplicatedKey`）。迁移通过 `internal/db/migrator/migrator.go` 执行。Repository 接收 `*gorm.DB`，所有查询必须使用 `WithContext(ctx)`，禁止调用已废弃的 `db.DB(ctx)`（统一使用 `db.GetDB(ctx)`）。多步写操作使用事务；部分 repo 提供 `Transaction(ctx, fn)`，在回调中传入基于事务的 repository。

### 连接池与方言配置

- **SQLite（单 `*gorm.DB` + 内部 WAL 单写多读池）**：通过 `sqliteSplitConnPool` 对外维持单 `*gorm.DB` 契约，对内将写连接池固定为 `MaxOpenConns(1)` / `MaxIdleConns(1)`（串行化写操作与事务、消除进程内 `SQLITE_BUSY` 写锁竞争，并启用 `_txlock=immediate`、`journal_mode=WAL`、`busy_timeout=10000`、`synchronous=NORMAL`、`foreign_keys=ON`、`temp_store=MEMORY`、`cache_size=-32000`、`wal_autocheckpoint=1000`），文件库同步开启只读连接池（`query_only(ON)`，默认并发上限 16）承载事务外纯 `SELECT` 查询实现 WAL 单写多读并行；内存库自动退化为单连接池；关闭时通过 `CloseDB` 先关读池再关写池以正常完成 WAL checkpoint。
- **MySQL / PostgreSQL**：MySQL 通过 `mysqldriver.NewConfig().FormatDSN()` 构造 DSN（带 `10s` 连接超时、`30s` 读写超时）；PostgreSQL 通过 `url.URL` + `url.UserPassword` 构造 DSN（支持 `sslmode`、`connect_timeout=10`）。连接池默认值 `MaxOpen=50`、`MaxIdle=10`、`ConnMaxLifetime=30m`、`ConnMaxIdleTime=5m`。
- **可观测与脱敏**：`internal/db/gorm_logger.go` 支持配置慢查询阈值 `slow_threshold_ms`，对超长 SQL 截断并脱敏凭据字面量；无论日志级别如何，通过 `SetQueryObserver` 上报 `stx_server_db_query_duration_seconds`、`stx_server_db_slow_queries_total` 与 `stx_server_db_errors_total` 指标。

---

## 查询模式

- **Context**：每次查询都使用 `r.db.WithContext(ctx)`（或事务内的 `tx`），以便超时与取消能够传递。
- **Preload**：handler 需要关联数据时使用 `Preload("Nodes")`（或其他关联名）；repository 方法可提供选项（如 `GetByID(ctx, id, preloadNodes bool)`）。
- **筛选与分页**：列表方法接收筛选结构体（如带 `Name`、`Status`、`Page`、`PageSize` 的 `ClusterFilter`）。先加 `Where` 条件，再 `Count`，再 `Offset/Limit` 和 `Order`，最后 `Find`。
- **哨兵错误**：「未找到」时，repository 将 `gorm.ErrRecordNotFound` 映射为包内错误（如 `ErrClusterNotFound`）并返回；调用方用 `errors.Is(err, ErrClusterNotFound)` 判断。
- **单条按倒序取最新**：使用 `Order("... DESC").Take(&row)`，严禁 `Order("... DESC").First(&row)`（GORM 会在 `First` 后追加主键 ASC）。
- **关联表更新**：仅更新主表字段时使用 `Omit(clause.Associations).Save(...)` 或按列 `Updates(map[string]any{...})`，避免 `Save` 触发关联表级联 upsert。
- **分页空集短路与批量防 N+1**：`Count(&total)` 返回 `0` 时直接返回空切片；循环内禁止逐条查询，统一批量 `IN ?`（超长列表按 500 分块）或单条条件聚合（`SUM(CASE WHEN ...)` / `GROUP BY`）。
- **列表去大字段**：列表/树形接口使用 `Omit("content")` 或 `Select(...)` 排除大文本与大 JSON 列。
- **确定性排序**：时间列排序须附带主键二级排序（如 `Order("installed_at DESC, id ASC")`），避免不同索引下同时间戳行顺序漂移。

示例（来自 `cluster/repository.go`）：

```go
func (r *Repository) GetByID(ctx context.Context, id uint, preloadNodes bool) (*Cluster, error) {
	var cluster Cluster
	query := r.db.WithContext(ctx)
	if preloadNodes {
		query = query.Preload("Nodes")
	}
	if err := query.First(&cluster, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrClusterNotFound
		}
		return nil, err
	}
	return &cluster, nil
}
```

---

## 迁移

- **工具**：GORM `AutoMigrate`，位于 `internal/db/migrator/migrator.go`。无独立迁移文件；所有 model 在一个 `AutoMigrate(...)` 调用中注册。
- **需要迁移的 Model**：新 GORM model 加入 `migrator.go` 的 `AutoMigrate` 列表（如 `&monitor.ProcessEvent{}`）。表名遵循 GORM 默认（结构体名的 snake_case 复数，除非重写）。
- **迁移时禁用外键**：全局 GORM 配置使用 `DisableForeignKeyConstraintWhenMigrating: true`。
- **迁移幂等标记**：一次性 DDL 或历史数据回填通过 `stx_schema_flags` 记录完成态，避免每次启动重复扫表；新增复合索引须同步登记到 `migrator.go` 的 `ensureCompositeIndexes` 以覆盖老库升级。
- **禁止运行时 Schema 探测**：`Migrator().HasTable(...)` 仅允许在 `internal/db/migrator/` 内调用，禁止在业务查询路径调用。

---

## 命名约定

- **表名**：GORM 默认 — 结构体名 snake_case 复数（如 `Cluster` → `clusters`，`ClusterNode` → `cluster_nodes`）。需要时用 `TableName()` 重写。
- **列名**：由结构体字段名得到 snake_case（如 `ClusterID`、`HostID` → `cluster_id`、`host_id`）。使用 `gorm` 结构体标签指定列名与索引。
- **索引**：通过结构体标签定义，如 `gorm:"index"` 或 `gorm:"uniqueIndex:idx_name"`。业务唯一约束（如集群名）除唯一索引外，在 repository 逻辑中显式检查（插入/更新前检查）。

---

## 事务

- **使用场景**：需要多步写操作要么全成功要么全失败时（如创建集群 + 节点，或更新模板 + 同步节点配置）。
- **写法**：使用 `r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { ... })`，或使用 repository 提供的事务封装：

```go
// 来自 config/repository.go
func (r *Repository) Transaction(ctx context.Context, fn func(tx *Repository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&Repository{db: tx})
	})
}
```

- **在 Service 中的用法**：调用 `repo.Transaction(ctx, func(tx *Repository) error { ... })`，在回调内用 `tx` 做所有读写，保证同一事务。

---

## 常见错误

- 查询时忘记 `WithContext(ctx)`，导致追踪与请求取消无法传递。
- 向 handler 直接返回原始 `gorm.ErrRecordNotFound`；应映射为领域错误（如 `ErrClusterNotFound`）以便 handler 映射为 HTTP 404。
- 需要一致性时在循环中多次更新却未包在事务中。
- 依赖外键级联删除而未考虑项目配置（`DisableForeignKeyConstraintWhenMigrating`）；建议在事务中显式删除（如先删节点再删集群），参见 `cluster/repository.Delete`。
- **多数据库方言不兼容**：
  - 严禁在 GORM tag 中使用 MySQL 独有类型 `gorm:"type:longtext"` 或 `mediumtext`。
  - **长脚本 / 大配置字段例外**：模型字段必须使用 `db.ScriptText`（方言感知类型：MySQL → `MEDIUMTEXT`，PostgreSQL / SQLite → `TEXT`），不要再写 `gorm:"type:text"`（会覆盖方言分流），也不允许裸写 `type:longtext` / `type:mediumtext`。
  - **普通短文本**：仍使用 `gorm:"type:text"`（或省略 type，交给 GORM 默认）。
  - API / DTO 边界保持 `string`：写入模型时用 `db.ScriptText(s)`，读出到 string 时用 `.String()` 或 `string(x)`。
  - 严禁裸写 `Where("col LIKE ?", ...)`（PostgreSQL 默认大小写敏感，会导致查询遗漏），统一使用 `Where("LOWER(col) LIKE LOWER(?)", ...)`。
  - 严禁在原生 SQL 字符串中夹带 MySQL 反引号 \`（PostgreSQL 会直接报语法错误）。
- **静态门禁（CI 强制）**：`python3 scripts/check_db_compatibility.py`（及 `./scripts/test_db_compat.sh`）强制检查：
  - 禁止 `type:longtext` / `type:mediumtext` / `type:tinyint` / `type:datetime`
  - 禁止裸 `LIKE`（须 `LOWER(col) LIKE LOWER(?)`）与 MySQL 反引号
  - 禁止复合索引 VARCHAR 总长超 700 字符（MySQL InnoDB 3072 字节限制，覆盖同一字段上的多组索引标签）
  - 禁止 `bool` 字段使用 `gorm:"default:true"`
  - 禁止调用 `db.DB(ctx)`（统一使用 `db.GetDB(ctx)`）
  - 禁止业务层调用 `Migrator().HasTable(`
  - 禁止 `Order("... DESC").First(`（统一改用 `Take(`）
  - 禁止对含原生 `gorm:"type:json"` 列的表执行整行 `DISTINCT`（`.Distinct("table.*")`、`.Distinct("*")`、`.Select("table.*").Distinct()`、`SELECT DISTINCT table.*`）或对 `json` 列执行 `DISTINCT`（PostgreSQL `json` 无相等操作符，报 `SQLSTATE 42883`；关联过滤去重统一改用 `WHERE EXISTS (...)`）
  - 跨数据库测试统一使用 `internal/testutil/dbtest` 创建隔离临时库/schema，统一环境变量 `STX_TEST_DB_DRIVER` / `STX_TEST_REQUIRE_MULTI_DB` / `STX_TEST_POSTGRES_*` / `STX_TEST_MYSQL_*`（兼容旧 `TEST_*` 与 `STX_TEST_PG_*` 别名）；CI 必须启用 `STX_TEST_REQUIRE_MULTI_DB=1` 禁止静默跳过或吞错。
  - 本地或提交前必须运行 `./scripts/test_db_compat.sh` 确保三库迁移与一致性测试通过。

## 场景：创建记录时保留显式 `false`

### 1. 范围

- API 创建请求中的布尔字段既允许省略，也允许显式传入 `false`。
- 数据模型原本使用 `gorm:"default:true"`，但业务必须区分“未传”和“明确关闭”。

### 2. 签名

```go
type CreateRequest struct {
    Enabled *bool `json:"enabled,omitempty"`
}

type Model struct {
    Enabled bool `gorm:"not null"`
}
```

### 3. 规则

- 请求结构使用 `*bool` 区分省略与显式 `false`。
- Service 在请求省略时设置业务默认值。
- Model 不使用会覆盖 Go 零值的 `default:true` 标签，创建 SQL 必须显式写入最终布尔值。

### 4. 校验与错误对应表

| 输入 | 保存值 |
| --- | --- |
| 未传 `enabled` | 使用 Service 定义的默认值 |
| `enabled=true` | `true` |
| `enabled=false` | `false` |

### 5. Good / Base / Bad

- Good：请求传 `false`，数据库和响应都保持 `false`。
- Base：请求未传值，Service 使用清晰的默认值。
- Bad：普通 `bool` 配合 `gorm:"default:true"`，导致显式 `false` 被 GORM 改成 `true`。

### 6. 必须有的测试

- Handler 或 Service 测试必须覆盖省略、`true`、`false` 三种输入。
- 至少一条数据库测试确认创建后重新读取仍为 `false`。

### 7. 错误与正确示例

错误：

```go
Enabled bool `json:"enabled" gorm:"default:true"`
```

正确：

```go
enabled := true
if req.Enabled != nil {
    enabled = *req.Enabled
}
model.Enabled = enabled
```
