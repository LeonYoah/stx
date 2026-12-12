# STX 密钥泄露治理与全局凭据安全架构

## 1. 背景与现状

基于 `main`（`2506d94e`）对全仓库凭据生命周期的盘点，现有防护呈「业务 API 脱敏较全、配置链路与独立凭据落库存在缺口」状态：

1. **配置文件接口原文返回**：`GET /api/v1/configs/:id`、`GET /api/v1/configs/:id/versions`、`GET /api/v1/clusters/:id/configs` 直接返回 `seatunnel.yaml` / `hazelcast*.yaml` 原文，包含 `fs.s3a.secret.key`、`fs.oss.accessKeySecret`、`event-report-http` token 等凭据；`GET /api/v1/clusters/:id/k8s/configmap` 同样未脱敏。
2. **集群详情 `config` 原样返回**：`GET /api/v1/clusters/:id`（及列表/更新响应）中的 `Config["kubernetes"].checkpoint/imap.secret_key` 与 `Config["kubernetes_application"].extra_secret_data` 明文落库且读取未脱敏（`extra_secret_data` 已有回传 `******` 保留原值逻辑，但缺少读取打码）。
3. **`audit.RedactText` 存在真实缺陷**：
   - URL query 脱敏（如 `url = "jdbc:mysql://...?password=xxx"`）会吞掉右侧引号，破坏 HOCON 语法；
   - HOCON 三引号 `password = """xxx"""` 漏脱敏；
   - 常见凭据键名 `credentials`、`apikey`、`accesskey`、`secretkey`、`passphrase` 未覆盖。
4. **`session_secret` 安装默认弱值**：`config.example.yaml` 默认 `"123456"`；二进制安装脚本（`install/install.sh`）首次生成 `config.yaml` 时未随机化，导致依赖 `session_secret` 的 `secretbox` 加密、Session 签名与事件 HMAC 形同虚设（Helm 已随机生成）。
5. **独立凭据字段未接入已有 `secretbox`**：全局 Secret 变量（`sync_global_variables`）、通知渠道 `secret` / 邮箱密码（`monitoring_notification_channels`）、Dolphin 连接 `token`（`sync_scheduler_connections`）以及集群 `kubernetes.checkpoint/imap.secret_key`、`kubernetes_application.extra_secret_data` 仍明文落库，尚未向镜像仓库密码与 K8s `kubeconfig`/`token` 看齐。

---

## 2. 已拍板的全部设计决策（无需再确认）

| 决策项 | 最终结论 |
| --- | --- |
| 治理范围 | **收敛实用档**：① API 返回脱敏补齐（配置文件、K8s ConfigMap、集群详情）；② `audit.RedactText` Bug 修复与敏感词补全；③ `install/install.sh` 首次安装随机生成 `session_secret`；④ 独立凭据字段接入已有 `secretbox` 加密落库；⑤ 防回退检查（单测 + Spec + CI 静态扫描） |
| 配置文件查看与编辑策略 | **全员统一脱敏 + 回传 `******` 自动还原原值**（含管理员），与工作台任务正文 `restoreMaskedTaskContent` 和现有 spec「不提供二次明文查看」口径保持一致 |
| 防回退检查 | **单测契约 + 更新 `.trellis/spec/` + 新增 CI 静态扫描脚本**（`scripts/check_secret_dto_policy.py`），拦截未来响应 DTO 新增未脱敏/未隐藏的敏感字段 |
| gRPC 鉴权 / 默认 TLS | **维持默认关闭**（用户明确决定），不纳入本次改造 |

---

## 3. 目标需求

### R1. 配置文件与集群详情 API 返回脱敏及写回保留
1. **主机/集群配置接口**（`internal/apps/config/`）：
   - `GET /api/v1/clusters/:id/configs`、`GET /api/v1/configs/:id`、`GET /api/v1/configs/:id/versions` 以及所有返回 `ConfigInfo` 的写接口（`PUT /configs/:id`、`POST /configs/:id/rollback`、`promote`、`sync`、`push`、`init`、`sync-all`），响应中的 `content` 与 `pending_content` 必须经过脱敏（保留 YAML 结构与非敏感注释）。
   - `PUT /api/v1/configs/:id` 接收客户端提交的 YAML 时，若敏感键的值为 `******`，自动从当前已保存版本（有 `pending_content` 时优先对比 `pending_content`，否则对比 `content`）按 YAML 路径还原原值后再做校验、落库与推送；若无法还原（如原值不存在却传了 `******`），返回明确 400 错误，禁止把 `******` 写入真实配置文件。
   - 内部读取路径（`runtime_storage`、`PushConfigToNode`、事件通道注入等）继续读取真实内容，不受响应脱敏影响。
2. **K8s ConfigMap 接口**（`internal/apps/cluster/k8s.go`）：
   - `GET /api/v1/clusters/:id/k8s/configmap` 返回的各文件正文必须脱敏。
   - `PUT /api/v1/clusters/:id/k8s/configmap/:file` 写入前读取当前 ConfigMap 对应文件，将回传的 `******` 按 YAML 路径还原为原值后再写回 K8s。
3. **集群详情/列表响应**（`internal/apps/cluster/`）：
   - `Cluster.ToClusterInfo()` 输出副本时，对 `Config["kubernetes"].checkpoint.secret_key`、`Config["kubernetes"].imap.secret_key`、`Config["kubernetes_application"].extra_secret_data[*]` 非空值统一打码为 `******`（不修改内存/DB 原始实体）。
   - 更新 K8s Session 配置或应用模板时，空值或 `******` 沿用已保存原值（`extra_secret_data` 已有 `preserveAppExtraSecretData`，补齐 `checkpoint/imap.secret_key` 同样语义）。

### R2. `audit.RedactText` 缺陷修复与敏感键补全
1. 修复 URL query 脱敏在引号包裹的字符串内吞掉右侧引号的问题（确保 `url = "jdbc:mysql://h:3306/db?user=u&password=p"` 脱敏后为 `url = "jdbc:mysql://h:3306/db?user=u&password=******"`，保持合法 HOCON/JSON）。
2. 修复 HOCON 三引号 `"""..."""` 敏感值漏脱敏问题。
3. 补齐 `sensitiveKeySuffixes` 中缺失的常见无分隔符凭据键名：`credentials`、`apikey`、`accesskey`、`secretkey`、`passphrase`（保持 `IsVariablePlaceholder` 对 `{{var}}`/`${var}` 的豁免）。

### R3. 独立凭据字段统一接入 `secretbox` 加密落库
复用 `internal/utils/secretbox`（`enc:v1:` 前缀 + 无前缀历史明文平滑兼容，零停机升级，SQLite/MySQL/PostgreSQL 通用）：
1. **全局 Secret 变量**（`internal/apps/sync/`）：`ValueType == "secret"` 时写入加密、解析注入变量时解密；读取仍经 `MaskSecret()` 返回 `******`。
2. **通知渠道**（`internal/apps/monitoring/`）：`NotificationChannel.Secret` 与 `ConfigJSON` 中的 `Email.Password` 写入加密、投递时解密；API DTO 仍返回 `******`。
3. **Dolphin 调度连接**（`internal/apps/sync/scheduler.go`、`dolphin_push.go`）：`SchedulerConnection.Token` 写入加密、构造 `DolphinClient` 时解密；API 仍只返回 `token_set`。
4. **K8s 集群凭据字段**（`internal/apps/cluster/`）：`Config["kubernetes"].checkpoint/imap.secret_key` 与 `Config["kubernetes_application"].extra_secret_data[*]` 写入前加密，内部 accessor 读取时解密。

### R4. 二进制安装脚本 `session_secret` 随机化
1. `install/install.sh` 首次由 `config.example.yaml` 生成 `config.yaml` 时，若 `app.session_secret` 为空或为出厂占位值 `"123456"`，自动生成 32 字节随机十六进制/base64url 密钥写入 `config.yaml`（优先 `openssl rand -hex 32`，回退 `/dev/urandom`）。
2. 保留已有 `config.yaml` 升级时不覆写既有 `app.session_secret`，防止已加密历史凭据无法解密。
3. 不阻断本地开发直接拷贝 `config.example.yaml` 启动，仅在启动日志中对 `"123456"` 输出一次性 `WARN` 提示。

### R5. 防回退规则检查与 Spec 同步
1. 新增 `scripts/check_secret_dto_policy.py` 及对应单元测试 `scripts/check_secret_dto_policy_test.py`，接入 `.github/workflows/ci-main.yml`：
   - 扫描后端对外 HTTP Response / DTO struct 中含敏感命名（`password`/`secret`/`token`/`kubeconfig`/`private_key`/`access_key`/`secret_key`/`credential` 等）且有非 `-` JSON tag 的导出字段；
   - 自动排除显式布尔/元信息字段（`has_*`、`*_set`、`*_prefix`、`*_id`、`*_type`、`*_name`、`*_expires_at`、`*_mode`、`*_ref`、`*_directory`、`*_provider`、`*_count`、`*_path` 等）和显式登记的白名单（含脱敏覆盖说明）；
   - 未登记的新增敏感响应字段直接报 CI 失败。
2. 更新 `.trellis/spec/backend/engine-events-and-realtime.md`（移除「config 接口返回配置正文不做脱敏」已知限制）与 `.trellis/spec/backend/quality-guidelines.md`（补充配置文件脱敏/还原契约、`secretbox` 接入清单与 CI 检查门禁说明）。

---

## 4. 明确不做（Out of Scope）

- **gRPC 服务端鉴权与默认开启 TLS**：用户已拍板维持默认关闭。
- **大段正文加密落库（`configs.content`、sync 任务正文、作业 `submitted_content`）及密钥轮换体系**：对内网自部署运维平台投入产出比低，增加排查与迁移复杂度。
- **K8s Session 改用 K8s Secret + YAML 环境变量注入**：依赖引擎版本对 YAML 占位符的解析兼容性，改动风险高。
- **Agent 落盘配置强制改 `0600`**：宿主机 Agent 与 SeaTunnel 进程用户不一致时易导致进程无法读配置。
- **`stx-java-proxy` 强制绑定 `127.0.0.1`**：多节点与 K8s 场景依赖跨节点访问。
- **CLI 交互破坏性变更**：CLI 复用同一 HTTP 接口，脱敏与 `******` 还原自动生效，不改动现有命令参数契约。

---

## 5. 验收标准（Acceptance Criteria）

- [ ] `GET /api/v1/clusters/:id/configs`、`GET /api/v1/configs/:id`、`GET /api/v1/configs/:id/versions` 返回的 `seatunnel.yaml` / `hazelcast*.yaml` 中，`fs.s3a.secret.key`、`fs.oss.accessKeySecret`、`event-report-http.auth-token` 等敏感字段均为 `******`。
- [ ] `PUT /api/v1/configs/:id` 回传含 `******` 的 YAML 时，后端自动还原原密钥落库并推送，真实配置不被 `******` 覆盖；显式修改新密钥时正常生效；对不存在原值的字段传 `******` 时返回 400。
- [ ] `GET /api/v1/clusters/:id/k8s/configmap` 返回脱敏正文；`PUT /api/v1/clusters/:id/k8s/configmap/:file` 回传 `******` 自动还原原值。
- [ ] `GET /api/v1/clusters/:id`（及列表/更新返回）中 `kubernetes.checkpoint/imap.secret_key` 与 `kubernetes_application.extra_secret_data` 均为 `******`，且不修改 DB 原始值。
- [ ] `audit.RedactText` 单测覆盖：URL query 引号保留、HOCON 三引号脱敏、新增别名覆盖、`{{var}}`/`${var}` 豁免不变。
- [ ] 全局 Secret 变量、通知渠道 secret/邮箱密码、Dolphin token、K8s 集群 `secret_key`/`extra_secret_data` 新写入 DB 均带 `enc:v1:` 前缀；历史明文记录读取与业务执行（变量渲染、告警发送、Dolphin 调用、K8s 部署）完全向后兼容。
- [ ] `install/install.sh` 首次安装后生成的 `config.yaml` 中 `app.session_secret` 不为 `"123456"` 且长度 ≥ 32；保留配置升级时不覆盖已有 `session_secret`。
- [ ] `python3 scripts/check_secret_dto_policy.py` 与 `python3 -m unittest scripts/check_secret_dto_policy_test.py` 通过，且已接入 `.github/workflows/ci-main.yml`。
- [ ] `go test ./...`、`(cd agent && go test ./...)`、前端 typecheck/test 全部通过，`.trellis/spec/` 相关文档同步更新。
