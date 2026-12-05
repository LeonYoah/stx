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
import json
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

IGNORE_MARK = "log-lint:ignore"

RAW_ZAP_RE = re.compile(r"\bzap\.New(?:Production|Development)(?:Config)?\s*\(")
STDLIB_LOG_RE = re.compile(r"\blog\.(?:Print|Printf|Println|Fatal|Fatalf|Fatalln|Panic|Panicf|Panicln)\s*\(")
MULTILINE_LOG_RE = re.compile(
    r"\blogger\.(?:Debug|Info|Warn|Error)F?\s*\([^;\n]*\"(?:[^\"\\]|\\.)*\\n(?:[^\"\\]|\\.)*\""
)

LOGGER_EXEMPT_PREFIXES = (
    "internal/logger/",
    "agent/internal/logger/",
    "internal/pkg/logx/",
)

SCANNED_PREFIXES = (
    "internal/",
    "agent/",
)


@dataclass(frozen=True)
class Violation:
    path: str
    line: int
    rule: str
    snippet: str


def normalize_rel_path(rel_path: str) -> str:
    normalized = rel_path.replace("\\", "/")
    while normalized.startswith("./"):
        normalized = normalized[2:]
    return normalized.lstrip("/")


def is_scanned_go_file(rel_path: str) -> bool:
    norm = normalize_rel_path(rel_path)
    if not norm.endswith(".go") or norm.endswith("_test.go") or norm.endswith(".pb.go"):
        return False
    return any(norm.startswith(prefix) for prefix in SCANNED_PREFIXES)


def strip_line_comment(line: str) -> str:
    in_double = False
    in_raw = False
    escaped = False
    for idx, ch in enumerate(line):
        if in_double:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == '"':
                in_double = False
            continue
        if in_raw:
            if ch == "`":
                in_raw = False
            continue
        if ch == '"':
            in_double = True
        elif ch == "`":
            in_raw = True
        elif ch == "/" and idx + 1 < len(line) and line[idx + 1] == "/":
            return line[:idx]
    return line


def scan_text(rel_path: str, text: str) -> list[Violation]:
    norm = normalize_rel_path(rel_path)
    if not is_scanned_go_file(norm):
        return []

    is_logger_pkg = any(norm.startswith(prefix) for prefix in LOGGER_EXEMPT_PREFIXES)
    violations: list[Violation] = []

    for lineno, raw_line in enumerate(text.splitlines(), 1):
        if IGNORE_MARK in raw_line:
            continue
        code_line = strip_line_comment(raw_line)
        if not code_line.strip():
            continue

        if not is_logger_pkg and RAW_ZAP_RE.search(code_line):
            violations.append(Violation(norm, lineno, "RAW_ZAP_CTOR", raw_line.strip()))

        if MULTILINE_LOG_RE.search(code_line):
            violations.append(Violation(norm, lineno, "MULTILINE_LOG_MSG", raw_line.strip()))

        if not is_logger_pkg and STDLIB_LOG_RE.search(code_line):
            violations.append(Violation(norm, lineno, "STDLIB_LOG_CALL", raw_line.strip()))

    return violations


def iter_go_files(repo_root: Path) -> list[str]:
    proc = subprocess.run(
        ["git", "ls-files", "-z", "--", "internal", "agent"],
        cwd=str(repo_root),
        check=False,
        capture_output=True,
    )
    if proc.returncode == 0:
        paths = [
            item.decode("utf-8", errors="surrogateescape")
            for item in proc.stdout.split(b"\x00")
            if item
        ]
        return [p for p in sorted(paths) if is_scanned_go_file(p)]

    found: list[str] = []
    for prefix in ("internal", "agent"):
        base = repo_root / prefix
        if not base.exists():
            continue
        for p in base.rglob("*.go"):
            rel = p.relative_to(repo_root).as_posix()
            if is_scanned_go_file(rel):
                found.append(rel)
    return sorted(found)


def scan_repo(repo_root: Path) -> list[Violation]:
    all_violations: list[Violation] = []
    for rel in iter_go_files(repo_root):
        full = repo_root / rel
        if not full.is_file():
            continue
        try:
            text = full.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError):
            continue
        all_violations.extend(scan_text(rel, text))
    return all_violations


def build_stdlib_counts(violations: list[Violation]) -> dict[str, int]:
    counts: dict[str, int] = {}
    for v in violations:
        if v.rule == "STDLIB_LOG_CALL":
            counts[v.path] = counts.get(v.path, 0) + 1
    return dict(sorted(counts.items()))


def load_baseline(path: Path) -> dict[str, int]:
    if not path.exists():
        return {}
    payload = json.loads(path.read_text(encoding="utf-8"))
    files = payload.get("stdlib_log_files", {})
    return {str(k): int(v) for k, v in files.items()}


def write_baseline(path: Path, counts: dict[str, int]) -> None:
    payload = {
        "version": 1,
        "stdlib_log_files": dict(sorted((k, v) for k, v in counts.items() if v > 0)),
    }
    path.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def evaluate_violations(
    violations: list[Violation], baseline: dict[str, int] | None
) -> tuple[list[Violation], list[str]]:
    hard_failures: list[Violation] = []
    ratchet_errors: list[str] = []

    for v in violations:
        if v.rule in ("RAW_ZAP_CTOR", "MULTILINE_LOG_MSG"):
            hard_failures.append(v)
        elif v.rule == "STDLIB_LOG_CALL" and baseline is None:
            hard_failures.append(v)

    if baseline is not None:
        current_counts = build_stdlib_counts(violations)
        for path, count in current_counts.items():
            allowed = baseline.get(path, 0)
            if count > allowed:
                ratchet_errors.append(
                    f"{path}: STDLIB_LOG_CALL count increased ({count} > baseline {allowed}); use internal/logger instead"
                )

    return hard_failures, ratchet_errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Check Go logging conventions across server and agent.")
    parser.add_argument("--root", default=".", help="Repository root directory")
    parser.add_argument("--baseline", default="", help="Path to baseline JSON for legacy stdlib log ratchet")
    parser.add_argument("--update-baseline", default="", help="Write current stdlib log counts to baseline JSON")
    args = parser.parse_args(argv)

    repo_root = Path(args.root)
    violations = scan_repo(repo_root)

    if args.update_baseline:
        hard_only, _ = evaluate_violations(violations, {})
        hard_non_stdlib = [v for v in hard_only if v.rule != "STDLIB_LOG_CALL"]
        if hard_non_stdlib:
            for v in hard_non_stdlib:
                print(f"{v.path}:{v.line}: [{v.rule}] {v.snippet}", file=sys.stderr)
            return 1
        write_baseline(Path(args.update_baseline), build_stdlib_counts(violations))
        return 0

    baseline = load_baseline(Path(args.baseline)) if args.baseline else None
    hard_failures, ratchet_errors = evaluate_violations(violations, baseline)

    if not hard_failures and not ratchet_errors:
        return 0

    for v in hard_failures:
        print(f"{v.path}:{v.line}: [{v.rule}] {v.snippet}", file=sys.stderr)
    for msg in ratchet_errors:
        print(f"[STDLIB_LOG_RATCHET] {msg}", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
