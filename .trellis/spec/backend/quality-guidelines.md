# 质量规范

> 适用于根 Go 模块、Agent 和 Java Proxy 的代码质量标准。

---

## 概述

根模块和 Agent 使用 **Go**，根模块采用 handler、service、repository 分层，代码按功能组织在 `internal/apps/<name>/` 下。Java Proxy 使用 **Java / Maven**，服务代码按功能放在 `service/` 的二级包中。Go 测试使用标准 `testing` 包，Java 测试使用 JUnit；格式化和静态检查分别使用项目现有的 Go 工具与 Maven Spotless 配置。

---

## 注释、文件头与语言输出

### 禁止代码注释（全局硬规范）

- **写代码不写注释**：新增或修改后端代码时禁止编写普通注释（含函数说明注释、行内解释注释、双语注释等）；实际逻辑必须通过清晰的命名、拆分与代码本身表达，而非依赖注释。
- **编辑文件时移除已有普通注释**：修改源文件时，顺手清理该文件中已有的普通注释，避免过时注释与代码逻辑偏离。
- **仅豁免机器解析必需项**：
  - 文件顶部的 Apache 2.0 License 头（或 vendored 文件的 MIT 头）；
  - 编译器 / 工具链指令（`//go:build`、`//go:embed`、`//go:generate`、`// i18n-lint:ignore`、`// nolint` 等）；
  - Swagger 接口注解（`// @Summary`、`// @Router`、`// @Param`、`// @Success`、`// @Tags`、`// @Produce` 等）；
  - 代码生成器产物（如 `*.pb.go`）。

### 新建文件须带 License 头

- **每个新建的后端源文件必须在文件顶部添加 Apache 2.0 License 头。** 紧接在 `package` 声明之前，`*/` 与 `package` 之间不要多空行。完整内容如下：

```
/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
```

### 用户可见语言输出

- **后端不应默认返回“中文 / English”拼接文案。** 面向 UI、HTML 报告、SSE 事件、任务日志等用户可见内容，应根据前端显式传入的 `lang`（如 `zh` / `en`）输出单语言结果。
- **语言切换由前端驱动。** 语言偏好来源于个人中心 / 用户资料，前端在请求 diagnostics 等需要本地化输出的接口时负责透传 `lang`，后端负责按该语言返回结果。
- **内部标识与用户文案分离。** 状态码、step code、template code 等内部字段保持稳定常量；展示名称、说明、推荐动作等用户文案再做本地化转换。
- **“支持中英文”不等于“同屏双语拼接”。** 例如 diagnostics / 巡检中心 / 诊断报告这类模块，要求是支持 `zh` / `en` 自由切换，并按当前语言返回单语言结果；不要回退到 `中文 / English` 并排或斜杠拼接输出。
- **请求语言统一从 `internal/pkg/locale` 读取。** 全局 `localeMiddleware` 已按 `?lang=` → `?language=` → `?locale=` → `Accept-Language` 归一化为 `zh` / `en`（缺省 `zh`）并注入 `context.Context`；handler 及下游一律用 `locale.FromContext(ctx)` 或 `locale.Pick(ctx, zh, en)`，禁止在 `internal/apps/` 手写 `c.Query("lang"|"language"|"locale")` 或 `c.GetHeader("Accept-Language")`（规则 B 硬阻断）。
- **新增用户可见文案与错误必须单语化。** 禁止新增 `中文 / English` 拼接字面量（规则 A 硬阻断，含日志调用；确需保留的历史兼容串加 `// i18n-lint:ignore` 并注明原因）。进 UI 的错误走 `error_code` + 单语 `error_msg` 契约；整句输出按 `locale.FromContext` 选一种语言；内部运行日志与 `agent/` 日志统一纯英文。
- **存量双语由基线棘轮收紧。** `scripts/i18n_baseline.json` 记录每文件违规数，CI 与 `make check_i18n` 只减不增；改写存量后运行 `python3 scripts/check_i18n_policy.py --update-baseline scripts/i18n_baseline.json` 收紧基线。
- **版本敏感安装配置由后端统一裁决。** 对一键安装 / 创建集群这类会下发 `seatunnel.yaml` / `hazelcast*.yaml` 的流程，Control Plane 应返回显式 capability（如 `version_capabilities`），Agent 在最终写配置时也必须二次 gate，避免把旧版本不支持的 key（如 `history-job-expire-minutes`、`scheduled-deletion-enable`、`job-schedule-strategy`）误写进去。

### 敏感凭证与密码/Secret 字段安全契约

- **禁止在列表与详情接口回显明文敏感信息**：对于密码（password）、凭据（token / secret）、全局变量中的 Secret 类型等，查询或列表接口一律进行脱敏（如输出掩码 `******` 或置空并附加布尔标志 `is_set: true`），严禁以明文形式返回给前端。
- **更新接口遵循“默认保留原值”（Preserve-by-Default）**：在更新此类资源的接口中，若前端提交空字符串或未变更标识，后端必须保留已有密文，禁止将其误覆盖为空字符串；仅当客户端显式传入非空的新密文时才执行更新与加密持久化。
- **落库安全与日志隔离**：敏感凭据在数据库中优先使用加密存储，禁止明文落库；审计日志和运行日志中严禁打印任何密文或凭证内容。
- **配置正文响应边界统一脱敏**：`internal/apps/config` 的配置列表、详情、版本、规范化结果以及各类写回响应，K8s ConfigMap 读取响应，都必须经 `audit.RedactYAML` 输出；service 内部读取、`PushConfigToNode`、运行时存储下发与模板同步仍使用明文。
- **掩码回写必须按原配置还原**：`PUT /api/v1/configs/:id` 以非空 `pending_content` 优先、否则 `content` 为基线；K8s ConfigMap 写入以当前 ConfigMap 文件为基线。客户端提交 `******` 时调用 `audit.RestoreMaskedYAML` 按 YAML AST 路径（非 YAML 用 key=value 兜底）还原；无法还原必须返回 400，严禁把掩码写入数据库或 Kubernetes。
- **`secretbox` 独立凭据覆盖范围**：K8s Session `kubernetes.checkpoint/imap.secret_key`、K8s Application `kubernetes_application.extra_secret_data`、全局 Secret 变量、通知渠道 IM secret 与邮箱密码、Dolphin Scheduler token 都必须用 `secretbox` 加密落库；读取侧依赖 `enc:v1:` 前缀解密，未加前缀的历史明文原样兼容，SQLite/MySQL/PostgreSQL 不新增 DDL。客户端输入只要带 `enc:v1:` 前缀，入库前必须先试解密；无法解密必须返回 400，避免坏密文污染配置并阻断后续掩码还原。
- **敏感 DTO 静态门禁**：新增或修改 `internal/apps/**/*.go` 响应结构时，敏感字段默认不得直接以 JSON 明文暴露；优先使用 `json:"-"`、`has_*` / `token_set` 元数据或固定脱敏。确属一次性签发 token、固定掩码 DTO 或共享配置 schema 的例外，必须在 `scripts/secret_dto_allowlist.json` 逐条登记原因；CI 通过 `scripts/check_secret_dto_policy.py` 阻断未登记违规。

### 部署会话 Cookie 约定

- **私有化部署默认应将 `app.session_domain` 留空。** 这样浏览器会按当前访问 host 绑定 `stx_session_id`，最适合 IP、内网域名和自定义域名混用场景。
- **不要在示例配置里把 `app.session_domain` 固定写成 `localhost`。** 若实际通过 `10.x.x.x`、`192.168.x.x` 或企业域名访问，但 Cookie domain 仍是 `localhost`，常见现象是：
  - `POST /api/v1/auth/login` 返回 200
  - 浏览器未正确回传会话 Cookie
  - 后续 `GET /api/v1/auth/user-info` 及其他受保护接口全部返回 `401`
- **只有在访问入口固定为某个域名时才显式设置 `app.session_domain`**，例如 `stx.company.com`。
- **`app.session_secure` 仅在浏览器始终通过 HTTPS 访问时设为 `true`。** 若仍通过 HTTP 调试或内网明文访问，设为 `true` 会导致浏览器不发送 Cookie。

#### Good / Base / Bad

- **Good**
  - `app.session_domain: ""`
  - 部署后通过 `http://10.0.0.5:17800` 或 `https://stx.company.com` 访问
  - 登录成功后 `/api/v1/auth/user-info` 返回 200
- **Base**
  - `app.session_domain: "stx.company.com"`
  - 确认所有用户都只通过该域名访问
- **Bad**
  - `app.session_domain: "localhost"`
  - 实际通过 IP / 企业域名访问
  - 现象：登录成功但后续接口持续 `401`

---

## 禁止模式

- **全局可变状态**：不得用全局变量持有 service 或 DB，应通过构造函数注入（如 `NewHandler(service, auditRepo)`）。仅允许的全局实例为 `internal/db` 的 DB 与 `internal/logger` 的 logger。
- **省略 context**：不得新增省略首参 `context.Context` 的 repository 或 service 方法，否则会破坏链路与取消传播。
- **在 API 中直接暴露 gorm.ErrRecordNotFound**：不得向 handler 返回 `gorm.ErrRecordNotFound`，应在 repository 中映射为领域错误（如 `ErrClusterNotFound`），再在 handler 中映射为 HTTP 状态码。
- **记录敏感信息**：不得在日志中输出密码、令牌、API 密钥或任何用于认证的配置，也不得记录可能包含凭据的请求/响应体。
- **忽略错误**：不得对影响正确性的错误使用 `_ = ...`，必须显式处理或传递错误（仅对明确尽力而为的清理允许使用 `_ = ...`）。
- **跨挂载目录裸调 `os.Rename`**：不得直接把独立可配置目录（如 `storage.temp_dir`）里的临时文件通过裸 `os.Rename` 移到另一持久化目录（如 `storage.packages_dir` / `storage.plugins_dir`）；Docker 多卷挂载或分盘部署下必报 `EXDEV (invalid cross-device link)`。落盘临时文件应直接建在目标同目录（隐藏 `.tmp` 名称），或统一走带 `syscall.EXDEV` 同目录拷贝原子替换兜底的 helper（参考 `internal/apps/installer/service.go` 的 `moveFileAtomic`）。
- **单测篡改包级可变钩子**：不得用包级可变函数或 map（如 `var renameFile = os.Rename`）作为测试注入点并在单测中原地覆写；同包存在 `t.Parallel()` 或并发 goroutine 时，在 `go test -race` 下必然触发数据竞争。应通过实例字段或显式 helper 参数注入测试替身（例如 `moveFileAtomicWith(src, dst, renameFn)`）。
- **外部归档未防穿越/无限流解压及非原子覆写落盘**：解压外部上传或导入的压缩包前，必须校验归档内路径（拒绝绝对路径与 `..` 越界，配合目标目录前缀归一校验），且限制单条目与总解压字节上限（如 `io.LimitReader`）防压缩炸弹；向持久化目录写入或归档文件时，禁止直接截断覆写目标路径，必须先写同目录隐藏临时文件再原子替换。
- **同步本地状态查询隐式触发远端网络请求**：检查本地缓存/磁盘状态的只读查询方法，不得在未命中缓存时顺手触发同步 HTTP 或远端仓库抓取，避免断网/慢网环境下阻塞主流程与列表轮询；本地查询只查本地快照、内置基线与磁盘文件。

---

## 必须遵循的模式

- **Context 传递**：从 HTTP handler 经 service 到 repository 一路传递 `ctx`；每次 DB 调用使用 `r.db.WithContext(ctx)`（或事务）。
- **领域失败用哨兵错误**：将包级哨兵错误集中定义在 `err.go`、`errors.go` 或所属领域文件中；handler 使用状态码辅助函数或等价判断返回一致的 HTTP 状态码。
- **响应结构**：统一使用 `ErrorMsg` 表示错误、`Data` 表示成功载荷，并显式设置 HTTP 状态码（400、404、409、500）。
- **新功能代码**：新功能放在 `internal/apps/<name>/` 下，按需包含 handler、service、repository、model、err；在 `internal/router/router.go` 中注册路由与依赖。
- **迁移**：新增持久化实体时，将对应 model 加入 `internal/db/migrator/migrator.go` 的 `AutoMigrate` 列表。

---

## 测试要求

- **单元测试**：使用同包下的 `*_test.go`。多场景优先用表驱动测试。在可行时 mock 外部依赖（如 DB）；部分测试使用真实 SQLite（如 `cluster/repository_test.go`、`audit/repository_test.go`）。
- **覆盖重点**：以 repository 和 service 逻辑为主；handler 常通过间接方式覆盖。关键路径（如重名、未找到）应有测试。
- **命名**：测试函数名为 `TestXxx`；子测试用 `t.Run("描述", ...)`。示例：`TestRepository_Create_clusterNameDuplicate_returnsErrClusterNameDuplicate`。
- **DB 测试**：使用真实 DB 时，避免依赖共享全局状态；尽量每个测试使用独立 DB 或事务（参见现有 `repository_test.go` 写法）。
- **并发与竞态校验**：涉及文件落盘、后台 goroutine 或共享内存状态的包，修改后应运行 `go test -race` 确认无数据竞争；测试替身优先采用实例级依赖注入，避免修改包级全局变量。
- **Java Proxy**：测试目录必须采用与主代码相同的功能包结构；提交前运行 Maven Spotless 和相关 JUnit 测试。若完整测试依赖本机未安装的 SeaTunnel 连接器，须记录缺失夹具，并单独运行不依赖这些夹具的测试。

---

## 代码评审检查项

- 新接口使用统一的请求/响应与错误模式（`ErrorMsg`、`Data`、`getStatusCodeForError`）。
- 所有新 DB 访问均使用 `WithContext(ctx)`。
- 新领域错误已加入集中定义位置，并在 handler 的状态码映射中处理。
- 日志中无敏感信息与 PII。
- 新表/新 model 已加入 migrator 的 `AutoMigrate` 列表。
- 在可行处为新 repository 与 service 行为补充测试。
- 不为 service 或 repository 使用全局变量；依赖在 `router.go` 或 `cmd` 中组装。
