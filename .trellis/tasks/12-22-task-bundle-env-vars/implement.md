# 实施和验收

先改变量迁移和运行判定，再实现包服务与路由、命令和界面。定向测试旧库升级、变量隔离、权限、脱敏、预检及并发、冲突处理、生产发布保护和 CLI。执行前端类型与规范检查，在隔离端口和数据库上用 Ego Lite 核查多宽度。Linux CI 负责全量、多库和端到端测试。

## 使用示例

先登录目标服务。导出时在源服务运行第一条或第二条命令，导入时在目标服务选择集群和目录。`--cluster` 是目标集群 ID，`--parent` 省略时使用根目录。导出的文件只含变量声明。文件已存在时命令退出，避免误覆盖。

```sh
stx sync bundle export --ids 4,8 -o selected.json
stx sync bundle export --all -o tasks.json
stx sync bundle preflight -f tasks.json --cluster 2 --parent 9 --conflict rename --json
stx sync bundle import -f tasks.json --cluster 2 --parent 9 --conflict rename --dry-run --json
stx sync bundle import -f tasks.json --cluster 2 --parent 9 --conflict rename --confirm --json
stx sync variable list --env prod
stx sync variable create --key ROW_LIMIT --value 42 --env prod --confirm
stx sync variable update 3 --env test --confirm
```

冲突默认 `skip`。`rename` 自动追加数字，`overwrite` 需要编辑权限和明确确认。文件路径最多 64 层，目录计入 1000 项，变量声明上限为 1000。禁止将原始密钥放入任务脚本。导出会隐藏可识别的敏感字面量，导入后应检查占位符、外部采集地址与变量，再手动发布。

## HTTP 接口

`POST /api/v1/sync/bundles/export` 接受 `{"ids":[4,8]}` 或 `{"all":true}`，响应 `data` 为 JSON 文件内容。`POST /api/v1/sync/bundles/preflight` 传入 `bundle`、`cluster_id`、`parent_id`、`conflict`。提交 `POST /api/v1/sync/bundles/import` 时追加 `confirm=true` 与上一次返回的 `data.preflight`。目录、策略、集群、文件或冲突状态变化时须重新预检。变量接口 `/api/v1/sync/global-variables` 查询不传 `env` 时显示全部，`?env=` 仅显示全局值。更新时省略 `env` 保留原环境，传空串改为全局。
