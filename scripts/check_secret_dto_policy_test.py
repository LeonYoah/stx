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
import check_secret_dto_policy as policy  # noqa: E402


class SecretDTOPolicyTest(unittest.TestCase):
    def scan(self, source: str):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            target = root / "internal" / "apps" / "demo" / "model.go"
            target.parent.mkdir(parents=True)
            target.write_text(source, encoding="utf-8")
            return policy.scan_file(target, root)

    def test_detects_exported_sensitive_json_field(self):
        findings = self.scan('package demo\ntype Response struct {\n\tPassword string `json:"password"`\n}\n')
        self.assertEqual(len(findings), 1)
        self.assertEqual(findings[0].struct_name, "Response")
        self.assertEqual(findings[0].field_name, "Password")

    def test_ignores_dash_json_tag_and_unexported_field(self):
        findings = self.scan('package demo\n\ntype Response struct {\n\tPassword string `json:"-"`\n\ttoken string `json:"token"`\n}\n')
        self.assertEqual(findings, [])

    def test_ignores_request_like_structs(self):
        findings = self.scan('package demo\n\ntype SaveRequest struct {\n\tPassword string `json:"password"`\n}\n\ntype SaveInput struct {\n\tToken string `json:"token"`\n}\n')
        self.assertEqual(findings, [])

    def test_ignores_bool_and_metadata_suffixes(self):
        findings = self.scan('package demo\n\ntype Response struct {\n\tTokenSet bool `json:"token_set"`\n\tHasSecret bool `json:"has_secret"`\n\tSecretName string `json:"secret_name"`\n\tAccessKeyID string `json:"access_key_id"`\n\tCredentialExpiresAt int64 `json:"credential_expires_at"`\n}\n')
        self.assertEqual(findings, [])

    def test_detects_camel_case_sensitive_names(self):
        self.assertTrue(policy.is_sensitive_field_name("StorageSecretKey"))
        self.assertTrue(policy.is_sensitive_field_name("K8sKubeconfig"))
        self.assertTrue(policy.is_sensitive_field_name("ClientCredential"))
        self.assertTrue(policy.is_sensitive_field_name("SecretName"))

    def test_allowlist_requires_reason(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "allowlist.json"
            path.write_text('{"entries":[{"path":"a.go","struct":"Response","field":"Token","reason":"approved"}]}', encoding="utf-8")
            entries = policy.load_allowlist(path)
            self.assertEqual(entries[("a.go", "Response", "Token")], "approved")
            path.write_text('{"entries":[{"path":"a.go","struct":"Response","field":"Token","reason":" "}]}', encoding="utf-8")
            self.assertEqual(policy.load_allowlist(path), {})


if __name__ == "__main__":
    unittest.main()
