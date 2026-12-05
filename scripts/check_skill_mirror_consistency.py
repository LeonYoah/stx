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

import argparse
import sys
from pathlib import Path

INTENTIONAL_PLATFORM_DIFFS = {"trellis-update-spec/SKILL.md"}


def skill_files(root: Path) -> dict[str, bytes]:
    if not root.is_dir():
        return {}
    return {
        path.relative_to(root).as_posix(): path.read_bytes()
        for path in sorted(root.rglob("*"))
        if path.is_file()
    }


def mirror_errors(agents_root: Path, claude_root: Path) -> list[str]:
    agents = skill_files(agents_root)
    claude = skill_files(claude_root)
    shared_skills = {rel.split("/", 1)[0] for rel in claude if "/" in rel}
    errors: list[str] = []
    for rel, content in sorted(claude.items()):
        if rel not in agents:
            errors.append(f"{rel}: present in {claude_root} but missing from {agents_root}")
        elif agents[rel] != content and rel not in INTENTIONAL_PLATFORM_DIFFS:
            errors.append(f"{rel}: mirrored skill content differs")
    for rel in sorted(agents):
        if "/" in rel and rel.split("/", 1)[0] in shared_skills and rel not in claude:
            errors.append(f"{rel}: present in {agents_root} shared skill but missing from {claude_root}")
    return errors


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--agents-root", default=".agents/skills")
    parser.add_argument("--claude-root", default=".claude/skills")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv or sys.argv[1:])
    errors = mirror_errors(Path(args.agents_root), Path(args.claude_root))
    if not errors:
        print("skill mirror consistency: OK")
        return 0
    print(f"skill mirror consistency: {len(errors)} violation(s):")
    for error in errors:
        print("  " + error)
    return 1


if __name__ == "__main__":
    sys.exit(main())
