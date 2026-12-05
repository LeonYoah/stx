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

import tempfile
import unittest
from pathlib import Path

import scripts.check_skill_mirror_consistency as mirror_check


class MirrorConsistencyTest(unittest.TestCase):
    def write(self, root: Path, rel: str, content: str):
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)

    def test_identical_mirror_is_allowed(self):
        with tempfile.TemporaryDirectory() as tmp:
            agents = Path(tmp) / "agents"
            claude = Path(tmp) / "claude"
            self.write(agents, "demo/SKILL.md", "same")
            self.write(claude, "demo/SKILL.md", "same")
            self.assertEqual(mirror_check.mirror_errors(agents, claude), [])

    def test_unexpected_drift_is_detected(self):
        with tempfile.TemporaryDirectory() as tmp:
            agents = Path(tmp) / "agents"
            claude = Path(tmp) / "claude"
            self.write(agents, "demo/SKILL.md", "agents")
            self.write(claude, "demo/SKILL.md", "claude")
            self.assertEqual(len(mirror_check.mirror_errors(agents, claude)), 1)

    def test_missing_agents_source_is_detected(self):
        with tempfile.TemporaryDirectory() as tmp:
            agents = Path(tmp) / "agents"
            claude = Path(tmp) / "claude"
            agents.mkdir()
            self.write(claude, "demo/SKILL.md", "claude")
            self.assertEqual(len(mirror_check.mirror_errors(agents, claude)), 1)

    def test_documented_platform_difference_is_allowed(self):
        with tempfile.TemporaryDirectory() as tmp:
            agents = Path(tmp) / "agents"
            claude = Path(tmp) / "claude"
            rel = "trellis-update-spec/SKILL.md"
            self.write(agents, rel, "agents commands")
            self.write(claude, rel, "claude commands")
            self.assertEqual(mirror_check.mirror_errors(agents, claude), [])

    def test_missing_claude_file_in_shared_skill_is_detected(self):
        with tempfile.TemporaryDirectory() as tmp:
            agents = Path(tmp) / "agents"
            claude = Path(tmp) / "claude"
            self.write(agents, "demo/SKILL.md", "same")
            self.write(claude, "demo/SKILL.md", "same")
            self.write(agents, "demo/references/extra.md", "new")
            self.assertEqual(len(mirror_check.mirror_errors(agents, claude)), 1)

    def test_agents_only_skill_is_allowed(self):
        with tempfile.TemporaryDirectory() as tmp:
            agents = Path(tmp) / "agents"
            claude = Path(tmp) / "claude"
            self.write(agents, "agents-only/SKILL.md", "only here")
            claude.mkdir()
            self.assertEqual(mirror_check.mirror_errors(agents, claude), [])


if __name__ == "__main__":
    unittest.main()
