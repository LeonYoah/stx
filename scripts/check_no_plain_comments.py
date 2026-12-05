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
import io
import re
import subprocess
import sys
import tokenize
from dataclasses import dataclass
from pathlib import Path, PurePosixPath
from token import COMMENT as PY_COMMENT

SLASH_EXTENSIONS = {
    ".go",
    ".ts",
    ".tsx",
    ".js",
    ".jsx",
    ".mjs",
    ".cjs",
    ".java",
    ".css",
}
HASH_EXTENSIONS = {".py", ".sh", ".yml", ".yaml"}
HASH_BASENAMES = {"dockerfile", "makefile"}
EXCLUDED_DIRS = {
    ".git",
    ".next",
    "node_modules",
    "dist",
    "dist-standalone",
    "build",
    "coverage",
    "deps",
    "deps_bak",
    "vendor",
}
GENERATED_RE = re.compile(r"code generated|do not edit|auto-generated", re.IGNORECASE)
HUNK_RE = re.compile(r"@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@")
SWAGGER_RE = re.compile(
    r"^//\s*@(tags|summary|description|id|accept|produce|param|success|failure|router|security|basepath)\b",
    re.IGNORECASE,
)


@dataclass(frozen=True)
class Violation:
    path: str
    line: int
    snippet: str

    def render(self) -> str:
        return f"{self.path}:{self.line}: PLAIN_COMMENT: {self.snippet.strip()}"


def normalize_rel_path(path: str) -> str:
    normalized = path.replace("\\", "/")
    while normalized.startswith("./"):
        normalized = normalized[2:]
    return normalized.lstrip("/")


def is_supported_source(path: str) -> bool:
    posix = PurePosixPath(normalize_rel_path(path))
    if posix.suffix.lower() not in SLASH_EXTENSIONS | HASH_EXTENSIONS and posix.name.lower() not in HASH_BASENAMES:
        return False
    return not any(part in EXCLUDED_DIRS for part in posix.parts)


def slash_comments(text: str) -> dict[int, str]:
    comments: dict[int, str] = {}
    i = 0
    line = 1
    quote = ""
    escaped = False
    while i < len(text):
        ch = text[i]
        nxt = text[i + 1] if i + 1 < len(text) else ""
        if quote:
            if ch == "\n":
                line += 1
            if escaped:
                escaped = False
            elif ch == "\\" and quote != "`":
                escaped = True
            elif ch == quote:
                quote = ""
            i += 1
            continue
        if ch in {'"', "'", "`"}:
            quote = ch
            i += 1
            continue
        if ch == "/" and nxt == "/":
            start_line = line
            end = text.find("\n", i)
            end = len(text) if end < 0 else end
            comments[start_line] = text[i:end]
            line += text.count("\n", i, end)
            i = end
            continue
        if ch == "/" and nxt == "*":
            start_line = line
            end = text.find("*/", i + 2)
            end = len(text) if end < 0 else end + 2
            block = text[i:end]
            block_lines = block.splitlines() or [block]
            for offset, block_line in enumerate(block_lines):
                comments[start_line + offset] = block_line
            line += text.count("\n", i, end)
            i = end
            continue
        if ch == "\n":
            line += 1
        i += 1
    return comments


def python_comments(text: str) -> dict[int, str]:
    comments: dict[int, str] = {}
    try:
        tokens = tokenize.generate_tokens(io.StringIO(text).readline)
        for tok in tokens:
            if tok.type == PY_COMMENT:
                comments[tok.start[0]] = tok.string
    except (IndentationError, SyntaxError, tokenize.TokenError):
        return {}
    return comments


def hash_comments(text: str) -> dict[int, str]:
    comments: dict[int, str] = {}
    for lineno, raw in enumerate(text.splitlines(), 1):
        quote = ""
        escaped = False
        for idx, ch in enumerate(raw):
            if quote:
                if escaped:
                    escaped = False
                elif ch == "\\":
                    escaped = True
                elif ch == quote:
                    quote = ""
                continue
            if ch in {'"', "'", "`"}:
                quote = ch
                continue
            if ch == "#" and (idx == 0 or raw[idx - 1].isspace()):
                comments[lineno] = raw[idx:]
                break
    return comments


def comment_lines_for(path: str, text: str) -> dict[int, str]:
    posix = PurePosixPath(path)
    suffix = posix.suffix.lower()
    if suffix in SLASH_EXTENSIONS:
        return slash_comments(text)
    if suffix == ".py":
        return python_comments(text)
    return hash_comments(text)


def license_header_end(text: str) -> int:
    lines = text.splitlines()
    head = "\n".join(lines[:48])
    if not any(marker in head for marker in ("Apache License", "MIT License", "Licensed to the Apache Software Foundation")):
        return 0
    last_commentish = 0
    for lineno, raw in enumerate(lines[:48], 1):
        stripped = raw.strip()
        if not stripped:
            if last_commentish:
                last_commentish = lineno
            continue
        commentish = (
            stripped.startswith("//")
            or stripped.startswith("/*")
            or stripped.startswith("*")
            or stripped.startswith("#")
        )
        if commentish:
            last_commentish = lineno
            continue
        break
    return last_commentish


def is_generated(path: str, text: str) -> bool:
    lowered = path.lower()
    if lowered.endswith((".pb.go", "_grpc.pb.go", ".generated.ts", ".generated.tsx")):
        return True
    return GENERATED_RE.search(text[:2048]) is not None


def is_machine_directive(comment: str, line: int) -> bool:
    stripped = comment.strip()
    lowered = stripped.lower()
    if line == 1 and stripped.startswith("#!"):
        return True
    if SWAGGER_RE.match(stripped):
        return True
    if stripped.startswith(("//go:", "// +build", "//line ", "//extern ", "//export ")):
        return True
    if stripped.startswith("#") and "shellcheck" in lowered:
        return True
    if stripped.startswith("#") and ("type:" in lowered or "pragma:" in lowered):
        return True
    markers = (
        "eslint-disable",
        "@ts-",
        "@typescript-eslint",
        "i18n-lint:ignore",
        "copy-lint:ignore",
        "log-lint:ignore",
        "brand-lint:ignore",
        "nolint",
    )
    return any(marker in lowered for marker in markers)


def scan_text(path: str, text: str) -> list[Violation]:
    rel = normalize_rel_path(path)
    if not is_supported_source(rel) or is_generated(rel, text):
        return []
    license_end = license_header_end(text)
    source_lines = text.splitlines()
    violations: list[Violation] = []
    for line, comment in sorted(comment_lines_for(rel, text).items()):
        if line <= license_end or is_machine_directive(comment, line):
            continue
        snippet = source_lines[line - 1] if line - 1 < len(source_lines) else comment
        violations.append(Violation(rel, line, snippet))
    return violations


def parse_diff(diff: str) -> dict[str, set[int]]:
    added: dict[str, set[int]] = {}
    path = ""
    new_line = 0
    for raw in diff.splitlines():
        if raw.startswith("+++"):
            token = raw[4:].strip()
            if token == "/dev/null":
                path = ""
            elif token.startswith("b/"):
                path = token[2:]
            else:
                path = token
            new_line = 0
            continue
        hunk = HUNK_RE.match(raw)
        if hunk and path:
            new_line = int(hunk.group(1))
            continue
        if not path or new_line == 0:
            continue
        if raw.startswith("+") and not raw.startswith("+++"):
            added.setdefault(path, set()).add(new_line)
            new_line += 1
        elif raw.startswith("-") and not raw.startswith("---"):
            continue
        else:
            new_line += 1
    return added


def run_git(*args: str) -> str:
    proc = subprocess.run(["git", *args], check=False, capture_output=True, text=True)
    if proc.returncode != 0:
        detail = proc.stderr.strip() or proc.stdout.strip()
        raise RuntimeError(f"git {' '.join(args)} failed: {detail}")
    return proc.stdout


def is_zero_sha(value: str) -> bool:
    return bool(value) and not value.strip("0")


def diff_for_args(args: argparse.Namespace) -> str:
    if args.base_ref:
        if is_zero_sha(args.base_ref):
            return ""
        return run_git("diff", "-U0", "--diff-filter=AMR", f"{args.base_ref}...{args.head_ref}")
    if args.working_tree:
        return run_git("diff", "-U0", "--diff-filter=AMR", "HEAD")
    return run_git("diff", "-U0", "--diff-filter=AMR", "--cached")


def untracked_files() -> list[str]:
    output = run_git("ls-files", "--others", "--exclude-standard")
    return [normalize_rel_path(line) for line in output.splitlines() if line.strip()]


def scan(repo_root: Path, args: argparse.Namespace) -> list[Violation]:
    additions = parse_diff(diff_for_args(args))
    if args.working_tree:
        for path in untracked_files():
            additions.setdefault(path, set()).update(range(1, 100000))
    violations: list[Violation] = []
    for path, lines in sorted(additions.items()):
        rel = normalize_rel_path(path)
        if not is_supported_source(rel):
            continue
        full = repo_root / rel
        if not full.is_file():
            continue
        try:
            text = full.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError):
            continue
        violations.extend(v for v in scan_text(rel, text) if v.line in lines)
    return violations


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-ref", default="")
    parser.add_argument("--head-ref", default="HEAD")
    parser.add_argument("--working-tree", action="store_true")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv or sys.argv[1:])
    violations = scan(Path.cwd(), args)
    if not violations:
        print("plain comment policy: OK, 0 violations")
        return 0
    print(f"plain comment policy: {len(violations)} violation(s):")
    for violation in violations:
        print("  " + violation.render())
    print("修复方式：删除普通注释，用命名、结构与代码表达逻辑；仅保留 License 头、生成文件标记、编译器/linter/type/Swagger 等机器解析指令。")
    return 1


if __name__ == "__main__":
    sys.exit(main())
