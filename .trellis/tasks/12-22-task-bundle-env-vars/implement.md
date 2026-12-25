# 实施和验收

先改变量迁移和运行判定，再实现包服务与路由、命令和界面。定向测试旧库升级、变量隔离、权限、脱敏、预检及并发、冲突处理、生产发布保护和 CLI。执行前端类型与规范检查，使用隔离端口和模拟数据在 Ego Lite 核查组件的多宽度表现。Linux CI 负责全量、多库和端到端测试。

## 使用示例

先登录目标服务。导出时在源服务运行第一条或第二条命令，导入时在目标服务选择集群和目录。`--cluster` 是目标集群 ID，`--parent` 省略时使用根目录。共享变量只导出声明。每个任务可附 `source_issues`，列出源集群未设环境、缺项和冲突的键名。目标端重新判断，不使用源端判断结果。任务局部变量保留业务值，密钥值会被遮蔽。文件已存在时命令退出，避免误覆盖。

```sh
stx sync bundle export --ids 4,8 -o selected.json
stx sync bundle export --all -o tasks.json
stx sync bundle preflight -f tasks.json --cluster 2 --parent 9 --conflict rename --json
stx sync bundle import -f tasks.json --cluster 2 --parent 9 --conflict rename --dry-run --json
stx sync bundle import -f tasks.json --cluster 2 --parent 9 --conflict rename --confirm --json
stx cluster update 2 --environment prod --confirm
stx cluster update 2 --environment= --confirm
stx host create --name node-1 --ip-address 192.0.2.4 --environment dev --confirm
stx host list --environment prod
stx host list --environment=
stx host update 10 --environment= --confirm
stx host register-clusters 10 --install-dir /opt/seatunnel --environment test --confirm
stx sync variable list --env prod
stx sync variable list --env common
stx sync variable replace --request-file values.json --confirm
stx sync variable create --key ROW_LIMIT --value 42 --env prod --confirm
stx sync variable update 3 --env test --confirm
```

冲突默认 `skip`。`rename` 自动追加数字，`overwrite` 需要编辑权限和明确确认。文件路径最多 64 层，目录计入 1000 项，变量声明上限为 1000。禁止将原始密钥放入任务脚本。导出会隐藏可识别的敏感字面量，导入后应检查占位符、外部采集地址与变量，再手动发布。

## 主机环境

主机表新增 `environment` 列，旧记录保持未设置。物理机、Docker、Kubernetes 共用开发、测试、生产和未设置四种取值。`GET /api/v1/hosts?environment=` 只查未设置，省略参数返回所有环境。`PUT /api/v1/hosts/10` 传 `{"environment":""}` 可清空，省略该字段保留原值。

仅在新建集群且所选主机的非空环境完全一致时自动预填。混选或包含未设置主机时撤销自动值，保留手动选择。混部提示允许继续，主机修改与扩容不改变集群环境。任务变量解析、任务包检查和发布保护只使用集群环境。删除主机、重启节点和升级 Agent 前核对提示中的生产主机名称和编号。

## HTTP 接口

`POST /api/v1/sync/bundles/export` 接受 `{"ids":[4,8]}` 或 `{"all":true}`，响应 `data` 为 JSON 文件内容。`POST /api/v1/sync/bundles/preflight` 传入 `bundle`、`cluster_id`、`parent_id`、`conflict`。提交 `POST /api/v1/sync/bundles/import` 时追加 `confirm=true` 与上一次返回的 `data.preflight`。目录、策略、集群、文件或冲突状态变化时须重新预检。变量接口 `/api/v1/sync/global-variables` 查询不传 `env` 时显示全部，`?env=common` 仅显示通用值。更新时省略 `env` 保留原环境。`POST /api/v1/sync/global-variables/replace` 与 CLI 的 `values.json` 同用 `{"key":"LIMIT","value_type":"string","values":[{"env":"dev","value":"1"},{"env":"prod","value":"2"}]}`。已有键需要附加列表返回的 `revision`。转为通用值时传 `"values":[{"env":"","value":"1"}]` 并显式传 `"convert":true`。同环境密钥省略 `value` 保留原值。处理旧冲突时需先核实各值，重新提供要保留的配置并显式确认替换。
