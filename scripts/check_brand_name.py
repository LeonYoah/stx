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
import re
import subprocess
import sys
from pathlib import Path

BRAND_NAME_RE = re.compile(r"\bseatunnel[-_ ]?x(?!x)\b", re.IGNORECASE | re.ASCII)
IGNORE_MARK = "brand-lint:ignore"

EXEMPT_EXACT_PATHS = {
    "NOTICE",
    "scripts/check_brand_name.py",
    "scripts/check_brand_name_test.py",
}

EXEMPT_PREFIXES = (
    ".trellis/tasks/09-13-rename-stx/",
    ".trellis/tasks/09-20-cli-workbench-sync/",
    ".trellis/workspace/",
)


def normalize_rel_path(rel_path: str) -> str:
    normalized = rel_path.replace("\\", "/")
    while normalized.startswith("./"):
        normalized = normalized[2:]
    return normalized.lstrip("/")


def is_exempt_path(rel_path: str) -> bool:
    normalized = normalize_rel_path(rel_path)
    if normalized in EXEMPT_EXACT_PATHS:
        return True
    return any(normalized.startswith(prefix) for prefix in EXEMPT_PREFIXES)


def scan_text(rel_path: str, text: str) -> list[tuple[str, int, str, str]]:
    normalized = normalize_rel_path(rel_path)
    if is_exempt_path(normalized):
        return []
    violations: list[tuple[str, int, str, str]] = []
    if BRAND_NAME_RE.search(normalized):
        violations.append((normalized, 0, "FORBIDDEN_BRAND_FILENAME", normalized))
    for lineno, line in enumerate(text.splitlines(), 1):
        if IGNORE_MARK in line:
            continue
        m = BRAND_NAME_RE.search(line)
        if m:
            violations.append((normalized, lineno, "FORBIDDEN_BRAND_NAME", line.strip()))
    return violations


def scan_file(path: Path, repo_root: Path = Path(".")) -> list[tuple[str, int, str, str]]:
    rel = (
        path.resolve().relative_to(repo_root.resolve()).as_posix()
        if path.resolve().is_relative_to(repo_root.resolve())
        else path.name
    )
    if is_exempt_path(rel) or not path.is_file():
        return []
    try:
        raw = path.read_bytes()
    except OSError:
        return []
    if b"\x00" in raw:
        return []
    try:
        text = raw.decode("utf-8")
    except UnicodeDecodeError:
        return []
    return scan_text(rel, text)


def iter_tracked_files(repo_root: Path = Path(".")) -> list[str]:
    proc = subprocess.run(
        ["git", "ls-files", "-z"],
        cwd=str(repo_root),
        check=False,
        capture_output=True,
    )
    if proc.returncode != 0:
        stderr = proc.stderr.decode("utf-8", errors="replace").strip()
        raise RuntimeError(f"git ls-files failed: {stderr}")
    raw_items = proc.stdout.split(b"\x00")
    return [item.decode("utf-8", errors="surrogateescape") for item in raw_items if item]


def scan_repo(repo_root: Path = Path(".")) -> list[tuple[str, int, str, str]]:
    violations: list[tuple[str, int, str, str]] = []
    for rel in sorted(iter_tracked_files(repo_root)):
        if is_exempt_path(rel):
            continue
        violations.extend(scan_file(repo_root / rel, repo_root))
    return violations


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Check repository tracked files for forbidden legacy brand names.")
    parser.add_argument("--root", default=".", help="Repository root directory (default: current directory)")
    args = parser.parse_args(argv)
    repo_root = Path(args.root)
    violations = scan_repo(repo_root)
    if not violations:
        print("brand name check: OK, 0 violations")
        return 0
    print(f"brand name check: {len(violations)} violation(s):")
    for rel, lineno, rule, snippet in violations:
        print(f"  {rel}:{lineno} [{rule}] {snippet[:120]}")
    print("修复方式：统一使用 STX / stx，历史外部来源引用请按最小范围使用 brand-lint:ignore。")
    return 1


if __name__ == "__main__":
    sys.exit(main())
