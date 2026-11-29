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

import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import check_brand_name as brand_lint


class TestBrandNameCheck(unittest.TestCase):
    def test_regex_detects_legacy_brand_variants_and_allows_placeholders(self):
        forbidden = [
            "SeaTunnelX",
            "SeatunnelX",
            "seatunnelx",
            "SEATUNNELX",
            "SeaTunnel X",
            "Seatunnel-X",
            "seatunnel_x",
            "../../../data/seatunnelx.db",
            "新版SeaTunnelX控制台",
            "/opt/seatunnelx",
            "seatunnelx-agent",
        ]
        for sample in forbidden:
            with self.subTest(forbidden=sample):
                self.assertIsNotNone(brand_lint.BRAND_NAME_RE.search(sample))

        allowed = [
            "/opt/seatunnel-xxx",
            "/opt/seatunnel-xx",
            "STX",
            "apache/seatunnel:3.1.0",
            "seatunnel-engine",
            "seatunnel",
        ]
        for sample in allowed:
            with self.subTest(allowed=sample):
                self.assertIsNone(brand_lint.BRAND_NAME_RE.search(sample))

    def test_scan_text_respects_inline_ignore_and_allowlist(self):
        text = "\n".join(
            [
                "Welcome to STX",
                "Legacy SeaTunnelX title",
                "Legacy Seatunnel X docs",
                "Placeholder /opt/seatunnel-xxx path",
                "Explicitly allowed SeaTunnelX // brand-lint:ignore",
            ]
        )
        violations = brand_lint.scan_text("docs/example.md", text)
        self.assertEqual(
            [(rel, line, rule) for rel, line, rule, _ in violations],
            [
                ("docs/example.md", 2, "FORBIDDEN_BRAND_NAME"),
                ("docs/example.md", 3, "FORBIDDEN_BRAND_NAME"),
            ],
        )

        self.assertEqual(brand_lint.scan_text("NOTICE", "Derived from Seatunnel X"), [])
        self.assertEqual(brand_lint.scan_text(".trellis/tasks/09-13-rename-stx/prd.md", "SeaTunnelX"), [])
        self.assertEqual(brand_lint.scan_text(".trellis/tasks/09-20-cli-workbench-sync/prd.md", "SeaTunnelX"), [])
        self.assertEqual(brand_lint.scan_text(".trellis/workspace/openai-agent/journal-1.md", "SeaTunnelX"), [])
        self.assertEqual(brand_lint.scan_text("scripts/check_brand_name.py", "SeaTunnelX"), [])
        self.assertEqual(brand_lint.scan_text("scripts/check_brand_name_test.py", "SeaTunnelX"), [])

    def test_scan_file_skips_binary_and_detects_bad_filename(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bin_file = root / "logo.bin"
            bin_file.write_bytes(b"\x00SeaTunnelX\x00")
            self.assertEqual(brand_lint.scan_file(bin_file, root), [])

            bad_name = root / "seatunnelx-guide.md"
            bad_name.write_text("clean content\n", encoding="utf-8")
            violations = brand_lint.scan_file(bad_name, root)
            self.assertEqual(
                [(rel, line, rule) for rel, line, rule, _ in violations],
                [("seatunnelx-guide.md", 0, "FORBIDDEN_BRAND_FILENAME")],
            )

    def test_repo_has_zero_brand_name_violations(self):
        self.assertEqual(brand_lint.main(["--root", str(Path(__file__).resolve().parent.parent)]), 0)


if __name__ == "__main__":
    unittest.main()
