# 实施计划：STX 密钥泄露治理与全局凭据安全架构

> 按以下顺序分步实施，每个阶段完成后运行对应单测确保回归安全。严格遵循仓库规范（不写普通代码注释、双语用户错误走 `locale.Pick`、变更前读 `.trellis/spec/`）。

## 阶段一：`audit.RedactText` 修复与 YAML 脱敏/还原基础能力

- [ ] 修改 `internal/apps/audit/redact.go`：
  - 修复 `assignmentPattern` 避免吞掉 URL query 后的右引号；
  - 支持 HOCON 三引号 `"""..."""` 脱敏；
  - `sensitiveKeySuffixes` 补充 `credentials`、`apikey`、`accesskey`、`secretkey`、`passphrase`。
- [ ] 新增 `internal/apps/audit/yaml_redact.go`：
  - 实现 `RedactYAML(content string) string` 与 `RestoreMaskedYAML(saved, incoming string) (string, error)`（支持 YAML AST 路径级还原与非 YAML 文本降级）；
  - 定义 `ErrMaskedSecretCannotBeRestored`。
- [ ] 补充 `internal/apps/audit/redact_test.go` 与 `yaml_redact_test.go`。
- [ ] 验证：`go test ./internal/apps/audit/...`

## 阶段二：配置文件与 K8s ConfigMap 接口脱敏及写回保留

- [ ] 修改 `internal/apps/config/handler.go`：
  - 为所有返回 `ConfigInfo` / `ConfigVersionInfo` / normalize 结果的接口统一加上响应脱敏（`Content`、`PendingContent`）。
- [ ] 修改 `internal/apps/config/service.go`：
  - `Update` 在校验与变更对比前调用 `audit.RestoreMaskedYAML(baseline, req.Content)`，还原失败返回 400（走 `locale.Pick`）；
  - 确认内部读取接口（`GetByClusterAndHost`、`runtime_storage`、`PushConfigToNode`）保持读取原文。
- [ ] 修改 `internal/apps/cluster/k8s.go`：
  - `GetK8sConfigMap` 返回前逐文件脱敏；
  - `WriteK8sConfigMapFile` 写入前对含 `******` 的内容基于当前 ConfigMap 原文调用 `audit.RestoreMaskedYAML` 还原。
- [ ] 补充单测：`internal/apps/config/service_test.go`、`internal/apps/cluster/k8s_configmap_secret_test.go`。
- [ ] 验证：`go test ./internal/apps/config/... ./internal/apps/cluster/...`

## 阶段三：集群详情与独立凭据字段接入 `secretbox`

- [ ] `internal/apps/cluster/`：
  - `k8s.go` / `k8s_application.go`：`checkpoint/imap.secret_key` 与 `extra_secret_data[*]` 写入前 `secretbox.Encrypt`，更新时留空或 `******` 保留原值；
  - `model.go`：`K8sSessionConfig()` / `K8sApplicationConfig()` 读取时 `secretbox.Decrypt`；`ToClusterInfo()` 深拷贝并打码返回 `******`。
- [ ] `internal/apps/sync/`：
  - `GlobalVariable`（`service.go`）：`secret` 类型写入加密、变量解析读取解密；
  - `SchedulerConnection`（`dolphin_push.go`、`dolphin_client.go`）：`Token` 写入加密、构造客户端时解密。
- [ ] `internal/apps/monitoring/`：
  - `notification_channel_config.go`、`service.go`、`notification_delivery_service.go`、`notification_im.go`：`NotificationChannel.Secret` 与 `Email.Password` 写入加密、投递与测试连通性时解密。
- [ ] 补充覆盖「新写入带 `enc:v1:` + 历史明文向后兼容 + API 返回脱敏」的单测。
- [ ] 验证：`go test ./internal/apps/cluster/... ./internal/apps/sync/... ./internal/apps/monitoring/...`

## 阶段四：安装脚本随机化 `session_secret` 与启动提示

- [ ] 修改 `install/install-core.sh` 与 `install/install.sh`：
  - 新增 `stx_generate_session_secret`；首次生成 `config.yaml` 且 `app.session_secret` 为 `"123456"` 或空时自动写入随机密钥；保留已有 `config.yaml` 时不覆盖。
- [ ] 修改启动日志（`internal/config/config.go` 或 server 启动入口）：非测试环境检测到 `"123456"` 时打印一次性 `WARN`。
- [ ] 验证：运行现有 install 脚本测试并补充随机化用例（确认不覆盖已有 `session_secret`）。

## 阶段五：CI 静态扫描脚本与 Spec 更新

- [ ] 新增 `scripts/check_secret_dto_policy.py`、`scripts/secret_dto_allowlist.json`、`scripts/check_secret_dto_policy_test.py`。
- [ ] 在 `.github/workflows/ci-main.yml` 接入该检查与测试，并确保当前仓库 0 违规通过（存量漏网问题已在阶段二/三修复，不迁就豁免）。
- [ ] 更新 `.trellis/spec/backend/engine-events-and-realtime.md`（移除 config 不脱敏已知限制）与 `.trellis/spec/backend/quality-guidelines.md`（补充配置文件脱敏/还原契约、`secretbox` 覆盖表与 CI 检查说明）。

## 最终全量验证

- [ ] `go test ./...`
- [ ] `(cd agent && go test ./...)`
- [ ] `python3 scripts/check_secret_dto_policy.py && python3 -m unittest scripts/check_secret_dto_policy_test.py`
- [ ] `python3 scripts/check_no_plain_comments.py`、`python3 scripts/check_i18n_policy.py`、`python3 scripts/check_logging_policy.py`
- [ ] 核对 `internal/cmd/` CLI 是否受影响（无新增/破坏路由，CLI 复用脱敏与 `******` 还原契约）
