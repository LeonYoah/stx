# Secret 交互契约

> 适用于所有 Secret / Password / Token / Access Key 的前端表单、YAML/HOCON 文本编辑器与 CLI 共用 API 契约。后端安全边界见 `../backend/execution-security-guidelines.md` 与 `quality-guidelines.md`。

## 1. 范围 / 触发条件

触发条件：界面或 API 会读取、创建、更新敏感凭据，包括 K8s Session `checkpoint/imap.secret_key`、存储扩展敏感键、K8s Application `extra_secret_data`、全局 Secret 变量、通知渠道凭据、 Dolphin Token、Runtime Storage access/secret key。

## 2. 签名与字段

- 查询响应：敏感值只返回 `******` 或布尔态（如 `has_secret`），不得返回明文或 `enc:v1:` 密文。
- 结构化更新：空字符串 / 缺省表示“保留原值”；输入新明文表示“替换”。
- 文本更新：YAML/HOCON/ConfigMap 中的 `******` 是按路径还原占位符，不是新密码。
- 显式清空：只有业务允许空 Secret 的字段才提供明确“清除”操作；该操作必须独立于“留空保留”。不允许清空的字段不得把空输入解释为清空。
- `enc:v1:` 是服务端存储格式，不是用户可编辑格式；任何客户端输入携带该前缀时，服务端必须先试解密，无法解密返回 HTTP 400。

## 3. 交互契约

- 永不提供“查看明文”能力；编辑框默认空值，placeholder 说明“留空表示保持不变”。
- 用户未触碰 Secret 字段时，修改同表单其他字段不得覆盖、清空或重新加密语义化改变原 Secret。
- 用户输入新值后保存，新值才替换旧值；保存成功后编辑框重新置空。
- YAML/HOCON 编辑器必须在掩码语义附近说明：`******` 会在保存时按原路径还原，不能当作真实值传播。
- 掩码无法唯一还原（路径缺失、重复路径、历史值不存在）时，服务端拒绝写入并返回 400；前端展示后端错误，不静默移除该字段。
- `extra_secret_data` 当前按 key-value 文本录入；删除某个 key 是显式删除该 key，不是“清空保留”。

## 4. 校验与错误矩阵

| 情况 | 前端表现 | 服务端行为 |
| --- | --- | --- |
| 查询包含 Secret | 显示 `******` / 密态徽标 | 不返回明文或密文 |
| 结构化表单 Secret 留空 | placeholder 提示保留 | 保留旧值 |
| 结构化表单输入新 Secret | 正常保存 | 加密落库 |
| 文本中 `******` 可唯一还原 | 正常保存 | 按路径恢复原值后加密/明文运行 |
| 文本中 `******` 无法还原 | 展示后端 400 | 不写入数据库或 ConfigMap |
| 输入 `enc:v1:` 且可解密 | 不主动提供该入口 | 接受为既有密文兼容输入 |
| 输入 `enc:v1:` 且不可解密 | 展示后端 400 | 拒绝入库 |
| 业务不允许空 Secret 但用户尝试清空 | 显示必填/不可清空原因 | 校验失败或不生成该操作 |

## 5. Good / Base / Bad

- Good：用户只修改 endpoint，Secret 输入框留空，保存后原 Secret 仍可解密使用。
- Base：用户在 YAML 中保留 `******` 并修改其他配置，服务端按路径还原。
- Bad：详情接口返回 `enc:v1:`，前端把它填回编辑框；或用户留空保存后旧 Secret 被清空。

## 6. 必须有的测试

- 后端契约测试：伪造 `enc:v1:` 对 Session secret、storage extra 敏感键、Application `extra_secret_data` 返回错误。
- 后端回归测试：`******` 可还原、不可还原拒绝、明文历史值兼容。
- 前端组件测试：结构化表单保存时 Secret 字段默认空；S3 endpoint scheme 改变时派生出的 SSL 值正确提交。
- i18n 覆盖测试：新增交互说明中英文 key 同时存在。

## 7. 错误与正确示例

错误：

```tsx
<Input value={secretFromApi} />
```

正确：

```tsx
<Input type='password' value={draftSecret} placeholder={t('keepSecret')} />
```

错误：

```json
{"secret_key":"enc:v1:bad"}
```

正确：服务端在入库前调用解密校验；解不开直接返回 400，不把坏密文写入数据库。
