# PR 3 实施清单

## 开始前

- [ ] 以 PR 2 合入后的主线检查速率 i18n 键，避免把单位修复重新改成硬编码。
- [ ] 以 PR 1 合入后的主线检查外部作业、事件页签和已清理作业文案。
- [ ] 全量扫描 `zh.json`、`en.json`、TSX 和用户可见 Go 返回文案，形成新增词条清单。
- [ ] 区分主界面、解释层和技术展开区域，避免规则误伤技术数据。

## 文案删除与映射

- [ ] 删除 `dashboard.home.jobsTab.volume.partialHint` 和 `noDataHint` 的中英文键。
- [ ] 删除数据量图首尾 `*`、无数据 `·` 和对应 JSX 分支。
- [ ] 删除或压缩 `volume.hint`。
- [ ] 把 `writeContextNow` 改成简短的当前合计文案。
- [ ] 为四个大盘组件增加 `partial_errors` 受控映射。
- [ ] 为事件时间线、Checkpoint 和趋势图增加统一事件标签映射。
- [ ] 为配置字段增加中英文标签，隐藏纯内部字段。
- [ ] 统一“采集失败”“背压”“时间窗口”和行速率单位。
- [ ] 检查 PlatformTab 的源码化术语，能删的删除，必要信息使用轻量帮助提示。
- [ ] 重构单集群、批量集群与主机删除确认文案和按钮语义（`getClusterDeleteDialogMeta`、`ClusterMain.tsx`、`write_execution.go`、`delete_confirm_test.go`）。
- [ ] 全局替换 `zh.json`、`en.json`、`k8s-rbac-templates.ts` 和 `.trellis/spec/` 中的 `控制面` / `control plane`、`伴生` 与 `节点登记`。

## 门禁脚本

- [ ] 在 `check_copy_conventions.py` 增加 `partial_errors.join` 检查。
- [ ] 增加用户可见英文速率单位检查。
- [ ] 增加内部配置键检查。
- [ ] 增加原始事件标签检查，允许映射表和技术展开区域。
- [ ] 增加 `控制面`、`control plane`、`伴生`（TSX）与 `节点登记` 守卫规则。
- [ ] 增加未知 `partial_errors` key 的兜底测试。
- [ ] 更新 `check_copy_conventions_test.py`，覆盖正例、反例和合法豁免。

## 测试与检查

- [ ] `python3 scripts/check_copy_conventions.py`
- [ ] `python3 scripts/check_copy_conventions_test.py`
- [ ] `cd frontend && pnpm test -- ...`，覆盖大盘、事件、Checkpoint、趋势和翻译测试
- [ ] `cd frontend && pnpm exec tsc --noEmit`
- [ ] `cd frontend && pnpm lint`
- [ ] `python3 scripts/check_no_plain_comments.py`
- [ ] 检查中英文页面不出现 `partial_errors` key、事件原始枚举、内部配置键和删除的角标。
- [ ] 多宽度检查大盘、事件、Checkpoint 和配置页，确保标签不会被迫换行或遮挡。

## 合入前

- [ ] 只提交 PR 3 文件范围。
- [ ] 检查所有 i18n key 在中文和英文中成对存在。
- [ ] 检查 `git diff --check`。
- [ ] 使用中文提交信息。
