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
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_logging_policy as policy  # noqa: E402


class CheckLoggingPolicyTest(unittest.TestCase):
    def test_blocks_raw_zap_constructor_outside_logger_package(self) -> None:
        code = 'package demo\nfunc init() { l, _ := zap.NewProduction(); _ = l }\n'
        violations = policy.scan_text("internal/router/router.go", code)
        self.assertEqual([v.rule for v in violations], ["RAW_ZAP_CTOR"])

    def test_allows_zap_inside_logger_package_and_tests(self) -> None:
        code = 'package logger\nfunc init() { l, _ := zap.NewProduction(); _ = l }\n'
        self.assertEqual(policy.scan_text("internal/logger/logger.go", code), [])
        self.assertEqual(policy.scan_text("internal/router/router_test.go", code), [])

    def test_blocks_multiline_logger_message(self) -> None:
        code = 'package demo\nfunc f() { logger.InfoF(ctx, "hello\\nworld: %s", x) }\n'
        violations = policy.scan_text("internal/apps/host/service.go", code)
        self.assertEqual([v.rule for v in violations], ["MULTILINE_LOG_MSG"])

    def test_ratchets_stdlib_log_calls(self) -> None:
        code = 'package demo\nfunc f() { log.Printf("hi") }\n'
        violations = policy.scan_text("internal/apps/host/service.go", code)
        self.assertEqual([v.rule for v in violations], ["STDLIB_LOG_CALL"])

        hard, ratchet = policy.evaluate_violations(violations, {"internal/apps/host/service.go": 1})
        self.assertEqual(hard, [])
        self.assertEqual(ratchet, [])

        hard2, ratchet2 = policy.evaluate_violations(violations, {})
        self.assertEqual(hard2, [])
        self.assertEqual(len(ratchet2), 1)

    def test_honors_ignore_comment(self) -> None:
        code = 'package demo\nfunc f() { log.Printf("hi") // log-lint:ignore }\n'
        self.assertEqual(policy.scan_text("internal/apps/host/service.go", code), [])


if __name__ == "__main__":
    unittest.main()
