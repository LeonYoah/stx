#!/usr/bin/env python3
# Licensed to the Apache Software Foundation (ASF) under one or more
# contributor license agreements.  See the NOTICE file distributed with
# this work for additional information regarding copyright ownership.
# The ASF licenses this file to You under the Apache License, Version 2.0
# (the "License"); you may not use this file except in compliance with
# the License.  You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

from __future__ import annotations

import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import check_copy_conventions as copy_lint


class TestCopyConventions(unittest.TestCase):
    def test_scan_locales_blocks_zh_slot_and_unreleased_320(self):
        with tempfile.TemporaryDirectory() as tmp:
            locales_dir = Path(tmp)
            (locales_dir / "zh.json").write_text(
                json.dumps(
                    {
                        "badSlot": "单 Worker 槽位数",
                        "badCompanion": "清理伴生 STX Java Proxy",
                        "badControlPlane": "仅从控制面解绑",
                        "badNodeRecord": "移除集群与节点登记",
                        "badVersion": "需要 3.2.0 版本",
                        "goodSlot": "单 Worker Slot 数",
                        "goodProxy": "STX Java Proxy",
                        "goodConnector": "附带连接器",
                        "goodServer": "STX 服务端",
                        "goodVersion": "需要 3.1.0 后续版本",
                        "ignoredSlot": "旧槽位 copy-lint:ignore",
                        "ignoredCompanion": "旧伴生文案 copy-lint:ignore",
                        "ignoredControlPlane": "旧控制面文案 copy-lint:ignore",
                        "ignoredVersion": "旧 3.2.0 copy-lint:ignore",
                    },
                    ensure_ascii=False,
                ),
                encoding="utf-8",
            )
            (locales_dir / "en.json").write_text(
                json.dumps(
                    {
                        "badImage": "apache/seatunnel:3.2.0",
                        "badControlPlane": "Unbinds from the control plane",
                        "badControlPlaneHyphen": "control-plane record",
                        "goodServer": "STX server",
                        "goodVersion": "versions after 3.1.0",
                    }
                ),
                encoding="utf-8",
            )

            violations = copy_lint.scan_locales(locales_dir)
            rules = {(rel, rule, msg) for rel, _, rule, msg in violations}
            self.assertIn(("zh.json", "FORBIDDEN_ZH_SLOT_TERM", "badSlot: matched '槽位' (use 'Slot')"), rules)
            self.assertIn(
                ("zh.json", "FORBIDDEN_ZH_COMPANION_TERM", "badCompanion: matched '伴生' (use 'STX Java Proxy' or '附带连接器')"),
                rules,
            )
            self.assertIn(
                ("zh.json", "FORBIDDEN_ZH_CONTROL_PLANE_TERM", "badControlPlane: matched '控制面' (use 'STX' or 'STX 服务端')"),
                rules,
            )
            self.assertIn(
                ("zh.json", "FORBIDDEN_USER_TSDB_JARGON", "badNodeRecord: matched '节点登记' (use 改用 STX 列表移除说明)"),
                rules,
            )
            self.assertIn(("zh.json", "UNRELEASED_VERSION_COPY", "badVersion: matched '3.2.0'"), rules)
            self.assertIn(("en.json", "UNRELEASED_VERSION_COPY", "badImage: matched '3.2.0'"), rules)
            self.assertIn(
                ("en.json", "FORBIDDEN_EN_CONTROL_PLANE_TERM", "badControlPlane: matched 'control plane' (use 'STX' or 'STX server')"),
                rules,
            )
            self.assertIn(
                ("en.json", "FORBIDDEN_EN_CONTROL_PLANE_TERM", "badControlPlaneHyphen: matched 'control plane' (use 'STX' or 'STX server')"),
                rules,
            )
            self.assertEqual(len(violations), 8)

    def test_scan_locales_blocks_user_facing_engine_jargon(self):
        with tempfile.TemporaryDirectory() as tmp:
            locales_dir = Path(tmp)
            (locales_dir / "zh.json").write_text(
                json.dumps(
                    {
                        "bucketHint": "首末桶被时间窗裁掉",
                        "autoBucketHint": "按时间自动分桶",
                        "reconcileHint": "当前合计（10 秒对账）",
                        "scrapeHint": "抓取失败",
                        "storageBucket": "存储桶",
                        "s3Path": "s3a://桶名",
                    },
                    ensure_ascii=False,
                ),
                encoding="utf-8",
            )
            (locales_dir / "en.json").write_text("{}", encoding="utf-8")
            violations = copy_lint.scan_locales(locales_dir)
            self.assertEqual(
                [rule for _, _, rule, _ in violations],
                ["FORBIDDEN_USER_TSDB_JARGON"] * 5,
            )

    def test_scan_locales_blocks_legacy_brand_name_and_allows_placeholder_path(self):
        with tempfile.TemporaryDirectory() as tmp:
            locales_dir = Path(tmp)
            (locales_dir / "zh.json").write_text(
                json.dumps(
                    {
                        "badBrand": "欢迎使用 SeaTunnelX 平台",  # brand-lint:ignore
                        "badBrandCompact": "新版SeatunnelX控制台",  # brand-lint:ignore
                        "goodPlaceholder": "删除目录（如 /opt/seatunnel-xxx）",
                        "ignoredBrand": "历史 SeaTunnelX brand-lint:ignore",  # brand-lint:ignore
                    },
                    ensure_ascii=False,
                ),
                encoding="utf-8",
            )
            (locales_dir / "en.json").write_text(
                json.dumps(
                    {
                        "badBrand": "Seatunnel X Workbench",  # brand-lint:ignore
                        "goodBrand": "STX Workbench",
                        "goodPlaceholder": "Remove /opt/seatunnel-xxx directory",
                    }
                ),
                encoding="utf-8",
            )

            violations = copy_lint.scan_locales(locales_dir)
            rules = {(rel, rule, msg) for rel, _, rule, msg in violations}
            self.assertIn(("zh.json", "FORBIDDEN_BRAND_NAME", "badBrand: matched 'SeaTunnelX' (use 'STX')"), rules)  # brand-lint:ignore
            self.assertIn(("zh.json", "FORBIDDEN_BRAND_NAME", "badBrandCompact: matched 'SeatunnelX' (use 'STX')"), rules)  # brand-lint:ignore
            self.assertIn(("en.json", "FORBIDDEN_BRAND_NAME", "badBrand: matched 'Seatunnel X' (use 'STX')"), rules)  # brand-lint:ignore
            self.assertEqual(len(violations), 3)

    def test_scan_file_blocks_raw_clipboard_jsx_labels_and_legacy_brand(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bad = root / "Sample.tsx"
            bad.write_text(
                "\n".join(
                    [
                        "const x = () => navigator.clipboard.writeText('hi');",
                        "const y = <CopyButton copiedLabel={'ok'} />;",
                        "const z = navigator.clipboard.writeText('ok'); // copy-lint:ignore",
                        "const title = 'SeaTunnelX Console';",  # brand-lint:ignore
                        "const placeholder = '/opt/seatunnel-xxx';",
                        "const ignored = 'SeatunnelX'; // brand-lint:ignore",  # brand-lint:ignore
                    ]
                ),
                encoding="utf-8",
            )

            rate = root / "Rate.tsx"
            rate.write_text(
                "const unit = 'records/s';\nconst other = 'rec/s';\nconst mixed = '行/s';\n",
                encoding="utf-8",
            )
            violations = copy_lint.scan_file(bad, root)
            violations.extend(copy_lint.scan_file(rate, root))
            self.assertEqual(
                [(rel, line, rule) for rel, line, rule, _ in violations],
                [
                    ("Sample.tsx", 1, "RAW_CLIPBOARD"),
                    ("Sample.tsx", 2, "JSX_FEEDBACK_LABEL"),
                    ("Sample.tsx", 4, "FORBIDDEN_BRAND_NAME"),
                    ("Rate.tsx", 1, "FORBIDDEN_VISIBLE_RATE_UNIT"),
                    ("Rate.tsx", 2, "FORBIDDEN_VISIBLE_RATE_UNIT"),
                    ("Rate.tsx", 3, "FORBIDDEN_VISIBLE_RATE_UNIT"),
                ],
            )

    def test_scan_file_blocks_internal_copy_and_raw_event_labels(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sample = root / "Sample.tsx"
            sample.write_text(
                "\n".join(
                    [
                        "const partial = data.partial_errors.join(', ');",
                        "const label = <span>{event.event_type}</span>;",
                        "const key = <span>engine.observability</span>;",
                        "const jargon = '首末桶 自动分桶 被时间窗裁掉 10 秒对账 抓取失败 被反压';",
                        "const storage = 's3a://桶名';",
                        "const cp = '由控制面下发';",
                        "const companion = '清理伴生组件';",
                        "const nodeRecord = '移除节点登记';",
                        "const translated = <span>{formatPartialErrorKeys(keys)}</span>;",
                    ]
                ),
                encoding="utf-8",
            )
            rules = copy_lint.scan_file(sample, root)
            rule_names = [rule for _, _, rule, _ in rules]
            self.assertEqual(rule_names.count("FORBIDDEN_PARTIAL_ERRORS_JOIN"), 1)
            self.assertEqual(rule_names.count("FORBIDDEN_RAW_ENGINE_EVENT_LABEL"), 1)
            self.assertEqual(rule_names.count("FORBIDDEN_VISIBLE_ENGINE_KEY"), 1)
            self.assertEqual(rule_names.count("FORBIDDEN_USER_TSDB_JARGON"), 7)
            self.assertEqual(rule_names.count("FORBIDDEN_ZH_CONTROL_PLANE_TERM"), 1)
            self.assertEqual(rule_names.count("FORBIDDEN_ZH_COMPANION_TERM"), 1)

    def test_scan_help_hint_copy_blocks_long_or_multiline_locale_content(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sample = root / "Sample.tsx"
            sample.write_text(
                "\n".join(
                    [
                        "const t = useTranslations('studio');",
                        "const longOnly = <HelpHint label={t('label')} content={t('longHint')} />;",
                        "const multi = <HelpHint content={t('multiHint')} />;",
                        "const conditional = <HelpHint content={ok ? t('shortHint') : t('longHint')} />;",
                        "const trailingComma = <HelpHint content={t(\n  'longHint',\n)} />;",
                        "const short = <HelpHint content={t('shortHint')} />;",
                        "const ignored = <HelpHint content={t('longHint')} />; // copy-lint:ignore",
                        "const disabledLong = <DisabledReasonTooltip reason={t('longHint')}><button /></DisabledReasonTooltip>;",
                        "const disabledMulti = <DisabledReasonTooltip reason={t('multiHint')}><button /></DisabledReasonTooltip>;",
                        "const disabledShort = <DisabledReasonTooltip reason={t('shortHint')}><button /></DisabledReasonTooltip>;",
                    ]
                ),
                encoding="utf-8",
            )
            zh_strings = {
                "studio.longHint": "很" * 36,
                "studio.multiHint": "第一行\n第二行",
                "studio.shortHint": "短提示",
            }

            violations = copy_lint.scan_help_hint_copy(sample, root, zh_strings, en_strings={})
            self.assertEqual(
                [(rel, line, rule) for rel, line, rule, _ in violations],
                [
                    ("Sample.tsx", 2, "LONG_HELP_HINT_COPY"),
                    ("Sample.tsx", 3, "MULTILINE_HELP_HINT_COPY"),
                    ("Sample.tsx", 4, "LONG_HELP_HINT_COPY"),
                    ("Sample.tsx", 5, "LONG_HELP_HINT_COPY"),
                    ("Sample.tsx", 10, "LONG_DISABLED_REASON_COPY"),
                    ("Sample.tsx", 11, "MULTILINE_DISABLED_REASON_COPY"),
                ],
            )

    def test_scan_help_hint_copy_resolves_variables_helpers_maps_props_and_en_multiline(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "shared.ts").write_text(
                "export const MAP = { bad: 'longHint', ok: 'shortHint' };\n",
                encoding="utf-8",
            )
            child = root / "Child.tsx"
            child.write_text(
                "\n".join(
                    [
                        "export function Child({blockedReason}: {blockedReason: string | null}) {",
                        "  const effective = blockedReason || null;",
                        "  return <DisabledReasonTooltip reason={effective}><button /></DisabledReasonTooltip>;",
                        "}",
                    ]
                ),
                encoding="utf-8",
            )
            parent = root / "Parent.tsx"
            parent.write_text(
                "\n".join(
                    [
                        "import {MAP} from './shared';",
                        "export function Parent({kind}: {kind: 'bad' | 'ok'}) {",
                        "  const t = useTranslations('studio');",
                        "  const fromVar = t('longHint');",
                        "  const fromFn = useCallback(() => t('enMulti'), [t]);",
                        "  const fromMap = t(MAP[kind]);",
                        "  return (",
                        "    <>",
                        "      <DisabledReasonTooltip reason={fromVar}><button /></DisabledReasonTooltip>",
                        "      <DisabledReasonTooltip reason={fromFn()}><button /></DisabledReasonTooltip>",
                        "      <Child blockedReason={fromMap} />",
                        "    </>",
                        "  );",
                        "}",
                    ]
                ),
                encoding="utf-8",
            )
            zh_strings = {
                "studio.longHint": "很" * 36,
                "studio.shortHint": "短提示",
                "studio.enMulti": "单行中文",
            }
            en_strings = {
                "studio.longHint": "Single line",
                "studio.shortHint": "Short",
                "studio.enMulti": "Line one\nLine two",
            }
            paths = [parent, child]
            prop_map = copy_lint.collect_component_prop_expressions(paths)
            cache = {}
            violations = []
            for p in paths:
                violations.extend(
                    copy_lint.scan_help_hint_copy(
                        p,
                        root,
                        zh_strings=zh_strings,
                        en_strings=en_strings,
                        component_props=prop_map,
                        file_cache=cache,
                    )
                )
            self.assertEqual(
                [(rel, line, rule) for rel, line, rule, _ in violations],
                [
                    ("Parent.tsx", 9, "LONG_DISABLED_REASON_COPY"),
                    ("Parent.tsx", 10, "MULTILINE_DISABLED_REASON_COPY"),
                    ("Child.tsx", 3, "LONG_DISABLED_REASON_COPY"),
                ],
            )

    def test_repo_has_zero_copy_convention_violations(self):
        self.assertEqual(copy_lint.main(), 0)


if __name__ == "__main__":
    unittest.main()
