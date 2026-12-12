# 技术设计：STX 密钥泄露治理与全局凭据安全架构

## 1. 总体分层与边界

保持 STX 现有分层，不引入新的外部依赖，不改变数据库表结构（零 DDL 迁移）：

```
HTTP / CLI 边界（Handler / DTO 转换层）
  ├─ 读路径：统一脱敏（audit.RedactText / YAML 脱敏 / MaskSecret / "******"）
  └─ 写路径：统一保留原值（YAML AST 还原 "******" / 空值或 "******" 沿用旧值）
        │
Service 业务层（始终使用真实明文执行校验、推送、渲染、调用）
        │
Persistence 落库层
  └─ 独立凭据字段统一经 secretbox.Encrypt / Decrypt（enc:v1: 前缀，无前缀按历史明文兼容）
```

---

## 2. 模块级详细设计

### 2.1 `audit.RedactText` 增强（`internal/apps/audit/redact.go`）

1. **URL query 脱敏引号修复**：
   - 现状：`urlQueryPattern = regexp.MustCompile("([?&])([A-Za-z_][A-Za-z0-9_.-]*)(=)([^&#\\s'\"<>]+)")` 本身已排除 `"` 和 `'`，问题出在随后执行的 `assignmentPattern` 或外层引号匹配——实测 `url = "jdbc:mysql://h:3306/db?user=root&password=k8"` 被外层 `url` 递归 `redactAssignments` 时，`parts[5]` 含结尾引号，子匹配把 `k8"` 吞进了 `[^\s,;}\]]+`。
   - 修复：在 `assignmentPattern` 的非引号值分支排除 `"` 和 `'`（即 `[^\s,;}\]"']+`），并对 `"""..."""` 增加专门分支优先匹配，确保：
     - `url = "jdbc:mysql://h:3306/db?user=root&password=k8"` → `url = "jdbc:mysql://h:3306/db?user=root&password=******"`
     - `password = """k10"""` → `password = ******`
2. **敏感键后缀补充**：
   - `sensitiveKeySuffixes` 新增：`credentials`、`apikey`、`accesskey`、`secretkey`、`passphrase`。
   - 注意不加过短词（如 `ak`、`sk`、`auth`、`pass`）到全局后缀表，避免把 `task`、`bypass`、`oauth_provider` 等正常字段误伤。

### 2.2 配置文件 YAML 脱敏与写回还原（`internal/apps/config/` & `internal/apps/cluster/`）

1. **共享 YAML 脱敏/还原工具**（建议放 `internal/apps/audit/yaml_redact.go` 或复用 `internal/apps/config` + `cluster` 共同依赖的 `internal/apps/audit`）：
   - **脱敏读（`RedactYAML` / `RedactText`）**：
     - 对 YAML 文件（`seatunnel.yaml`、`hazelcast.yaml`、`hazelcast-master.yaml`、`hazelcast-worker.yaml`、`hazelcast-client.yaml`），使用 `gopkg.in/yaml.v3` 解析为 `*yaml.Node`（保留注释与顺序），遍历 MappingNode：
       - 若 key 命中 `audit.IsSensitiveKey(key)` 且 value 为非空标量且非 `IsVariablePlaceholder`：将标量值替换为 `******`。
       - 若 value 为含 URL userinfo/query 的字符串：调用 `audit.RedactText`。
     - 若文件非合法 YAML（如 `jvm_options`、`log4j2.properties` 等文本配置），降级走 `audit.RedactText`。
   - **写回还原（`RestoreMaskedYAML(saved, incoming string) (string, error)`）**：
     - 若 `incoming` 不含 `******`，直接原样返回（零开销、完全保留用户格式）。
     - 若含 `******`，解析 `saved` 与 `incoming` 为 `yaml.Node` 树，按完整 YAML 路径（如 `seatunnel.engine.checkpoint.storage.plugin-config.fs.s3a.secret.key`、`seatunnel.engine.telemetry.event-report-http.auth-token`）递归比对：
       - 当 `incoming` 中某敏感键标量值为 `******` 时：若 `saved` 同一路径存在非空标量，则用 `saved` 的原值替换 `incoming` 节点值；若 `saved` 不存在该路径或为空，返回明确错误 `ErrMaskedSecretCannotBeRestored`（400）。
       - 非 YAML 文件（如 properties）：复用 key=value 按键名还原（仅当 `saved` 中同键存在非空值时还原，否则报 400）。
2. **`internal/apps/config/` 接入点**：
   - **出参脱敏**：在 `handler.go` 响应层增加 `sanitizeConfigInfoForResponse` / `sanitizeConfigVersionForResponse`（对 `Content` 与 `PendingContent` 脱敏），不改动 `Service` 内部方法返回的真实内容，保证 `runtime_storage`、`PushConfigToNode`、`SyncFromTemplate`、`Promote` 等内部读写完全无感。
   - **入参还原**：在 `Service.Update` 入口（`validateConfigContent` 与等值判断之前），基线取 `pending_content`（非空时）否则取 `content`，调用 `RestoreMaskedYAML(baseline, req.Content)` 还原后再继续现有校验、落库和推送。
   - **Normalize 接口**：`POST /api/v1/configs/normalize` 仅做格式化/规范化，输入若含敏感值，返回前也经 `RedactYAML` / `RedactText` 脱敏。
3. **K8s ConfigMap 接入点（`internal/apps/cluster/k8s.go`）**：
   - `GetK8sConfigMap` handler：对 `data[fileName]` 逐文件做脱敏后再返回。
   - `WriteK8sConfigMapFile`：当 `content` 包含 `******` 时，先读取当前 ConfigMap 中 `fileName` 的原文作为基线，调用 `RestoreMaskedYAML(saved, content)` 还原后再写回 K8s ConfigMap（Session 模式与 App Template 均复用此逻辑）。

### 2.3 集群详情 `Config` 加密落库与返回脱敏（`internal/apps/cluster/`）

1. **落库加密**：
   - `kubernetes.checkpoint.secret_key`、`kubernetes.imap.secret_key`：写入 `cluster.Config["kubernetes"]` 前经 `secretbox.Encrypt` 加密；`Cluster.K8sSessionConfig()` 解析返回时经 `secretbox.Decrypt` 解密（无 `enc:v1:` 前缀的历史明文原样返回）。
   - `kubernetes_application.extra_secret_data[*]`：写入 `cluster.Config["kubernetes_application"]` 前逐 value 经 `secretbox.Encrypt` 加密；`Cluster.K8sApplicationConfig()` 解析返回时逐 value 经 `secretbox.Decrypt` 解密。
2. **写回保留**：
   - `preserveAppExtraSecretData` 已有逻辑继续保留（基于已解密的 `prevCfg.ExtraSecretData` 对比 `""` / `"******"`，再统一加密落库）。
   - K8s Session 更新（`UpdateKubernetesCluster` / `sessionConfigFromRequest`）补齐 `checkpoint.secret_key` 与 `imap.secret_key` 的留空或 `******` 保留原值。
3. **返回脱敏**：
   - 在 `Cluster.ToClusterInfo()` 中深拷贝 `Config` 涉及子树（`kubernetes`、`kubernetes_application`），将非空的 `checkpoint.secret_key`、`imap.secret_key`、`extra_secret_data[*]` 统一置为 `"******"`；不修改原 `Cluster.Config`。

### 2.4 其余独立凭据字段接入 `secretbox`

均遵循「写入前 `secretbox.Encrypt`、业务消费时 `secretbox.Decrypt`、API 返回不变（仍为 `******` 或 `token_set`）、无前缀历史明文平滑兼容」：

| 模块 | 实体与字段 | 写入点 | 消费点（解密） |
| --- | --- | --- | --- |
| `sync` 全局变量 | `GlobalVariable.Value`（仅 `ValueType == "secret"`） | `CreateGlobalVariable`、`UpdateGlobalVariable` | 变量解析渲染处（`resolveVariables` / `loadGlobalVariables`） |
| `monitoring` 通知渠道 | `NotificationChannel.Secret`、`ConfigJSON.Email.Password` | `CreateNotificationChannel`、`UpdateNotificationChannel`（`applyNotificationChannelConfig`） | 告警发送投递与连通性测试（`notification_delivery_service.go`、`notification_im.go`、`email` sender） |
| `sync` Dolphin 连接 | `SchedulerConnection.Token` | `CreateSchedulerConnection`、`UpdateSchedulerConnection` | `newDolphinClientFromConnection`（`dolphin_client.go`） |

> 注意：`GlobalVariable` 从 `plain` 切为 `secret` 时加密现有值；从 `secret` 切为 `plain` 时如已加密需先解密或要求提供新值（保持现有行为）。

### 2.5 `install/install.sh` 随机生成 `session_secret`

1. 在 `install/install-core.sh` 增加 `stx_generate_session_secret()`：
   - 优先 `openssl rand -hex 32`；不可用时回退 `head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'`。
2. 在 `install/install.sh` 首次生成 `config.yaml` 分支（`EXISTING_CONFIG` 为空或 `--no-preserve-config`）：
   - 读取 `app.session_secret`，若为空或等于 `"123456"`，调用 `stx_yaml_set "$INSTALL_DIR/config.yaml" "app.session_secret" "$(stx_generate_session_secret)"`。
   - 保留已有 `config.yaml` 升级时严禁覆盖 `app.session_secret`。
3. 后端启动（`internal/config/config.go` 或 `cmd/server`）：当非测试环境且 `Config.App.SessionSecret == "123456"` 时输出一条明确的 `WARN` 日志提示生产环境应替换。

### 2.6 CI 静态扫描脚本 `scripts/check_secret_dto_policy.py`

1. **扫描目标**：`internal/apps/**/*.go`（排除 `*_test.go`）中的 Go struct 定义，识别带 `json:"..."`（非 `-`）且字段名命中敏感词模式（`password`/`passwd`/`secret`/`token`/`kubeconfig`/`private_key`/`access_key`/`secret_key`/`credential`）的字段。
2. **精确过滤（降误报）**：
   - 自动豁免请求结构体（`*Request`、`*Req`、`*Input`、`*Params`、`*Spec`）和纯配置反序列化结构（仅 `mapstructure:` 无 `json:`）。
   - 自动豁免布尔类型字段（`bool` / `*bool`）与非凭据元信息后缀（`Has*`、`*Set`、`*Prefix`、`*ID`、`*IDs`、`*Type`、`*Name`、`*ExpiresAt`、`*Mode`、`*Ref`、`*Directory`、`*Provider`、`*Count`、`*Path`、`*Secrets` 列表名如 `ImagePullSecrets`、`*At`）。
3. **显式基线/白名单**（`scripts/secret_dto_allowlist.json`，带每条记录的 `reason` 注释字段）：
   - 只登记确需存在的合法例外（例如：登录/签发 token 的一次性响应 `CLITokenCreateResponse.Token`、`NotificationChannelDTO.Secret` 已由 `maskNotificationSecret` 固定返回 `******`）。
   - 未来任何 PR 在响应 DTO 中新增未登记的敏感字段，CI 直接阻断并给出修复指引（改 `json:"-"` / 返回 `has_*` / 脱敏后登记白名单）。
4. **CI 集成**：在 `.github/workflows/ci-main.yml` 现有 Python policy checks 步骤中追加 `python3 scripts/check_secret_dto_policy.py` 与 `python3 -m unittest scripts/check_secret_dto_policy_test.py`。

---

## 3. 兼容性与回滚说明

- **数据库兼容性**：`secretbox.Decrypt` 对无 `enc:v1:` 前缀的值原样返回，升级后老数据无需迁移脚本即可直接工作；涉及的 4 张表字段类型均为 `text` 或 `varchar(500+)`，需确认密文长度（原明文 100 字节加密+base64 后约 180 字节，远小于 `size:500` / `text`），同时覆盖 SQLite / MySQL / PostgreSQL。
- **前端与 CLI 兼容性**：前端配置编辑器与 K8s ConfigMap 编辑器仍收发字符串，仅凭据行显示为 `******`，用户修改其他配置项后直接保存即可自动还原原密钥，无需破坏性改 UI。
- **回滚**：代码回滚前若已有新写入的 `enc:v1:` 记录，需注意旧版本不会解密 `sync`/`monitoring` 的密文，因此发布说明应标明一次性升级不可盲目降级数据。
