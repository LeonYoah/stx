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

JS_TS_EXTENSIONS = {".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"}
JSX_EXTENSIONS = {".tsx", ".jsx"}
GO_JAVA_EXTENSIONS = {".go", ".java"}
CSS_EXTENSIONS = {".css"}
HASH_EXTENSIONS = {".py", ".sh", ".yml", ".yaml"}
HASH_BASENAMES = {"dockerfile", "makefile"}
SUPPORTED_EXTENSIONS = JS_TS_EXTENSIONS | GO_JAVA_EXTENSIONS | CSS_EXTENSIONS | HASH_EXTENSIONS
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
HASH_DIRECTIVE_RE = re.compile(
    r"^#\s*(?:shellcheck\b|type:\s*ignore\b|pragma:\s*no\s*cover\b|noqa\b|ruff:\s*noqa\b|pyright:\s*|pylint:\s*|fmt:\s*(?:off|on|skip)\b)",
    re.IGNORECASE,
)
YAML_BLOCK_SCALAR_RE = re.compile(r"(?:^|[:\-]\s*)[|>][0-9+-]*\s*(?:#.*)?$")
SHELL_HEREDOC_RE = re.compile(r"<<-?\s*(?:'([^']+)'|\"([^\"]+)\"|([A-Za-z_][A-Za-z0-9_]*))")
REGEX_PREFIX_KEYWORDS = {
    "return",
    "case",
    "throw",
    "typeof",
    "void",
    "delete",
    "in",
    "of",
    "new",
    "yield",
    "await",
    "else",
    "do",
    "export",
    "default",
}
REGEX_PREFIX_CHARS = set("(=[,;:!?&|+-*%^~<>/{")


@dataclass(frozen=True)
class CommentSpan:
    start_line: int
    end_line: int
    text: str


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
    if posix.suffix.lower() not in SUPPORTED_EXTENSIONS and posix.name.lower() not in HASH_BASENAMES:
        return False
    return not any(part in EXCLUDED_DIRS for part in posix.parts)


def css_comments(text: str) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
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
            elif ch == "\\":
                escaped = True
            elif ch == quote:
                quote = ""
            i += 1
            continue
        if ch in {'"', "'"}:
            quote = ch
            i += 1
            continue
        if ch == "/" and nxt == "*":
            start_line = line
            end = text.find("*/", i + 2)
            end = len(text) if end < 0 else end + 2
            block = text[i:end]
            line += block.count("\n")
            comments.append(CommentSpan(start_line, line, block))
            i = end
            continue
        if ch == "\n":
            line += 1
        i += 1
    return comments


def go_java_comments(text: str, allow_backtick_raw: bool) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
    i = 0
    line = 1
    quote = ""
    triple_double = False
    escaped = False
    while i < len(text):
        ch = text[i]
        nxt = text[i + 1] if i + 1 < len(text) else ""
        if triple_double:
            if text.startswith('"""', i) and not escaped:
                triple_double = False
                i += 3
                continue
            if ch == "\n":
                line += 1
            escaped = (ch == "\\") and not escaped
            i += 1
            continue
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
        if not allow_backtick_raw and text.startswith('"""', i):
            triple_double = True
            escaped = False
            i += 3
            continue
        if ch in {'"', "'"} or (allow_backtick_raw and ch == "`"):
            quote = ch
            escaped = False
            i += 1
            continue
        if ch == "/" and nxt == "/":
            start_line = line
            end = text.find("\n", i)
            end = len(text) if end < 0 else end
            comments.append(CommentSpan(start_line, start_line, text[i:end]))
            i = end
            continue
        if ch == "/" and nxt == "*":
            start_line = line
            end = text.find("*/", i + 2)
            end = len(text) if end < 0 else end + 2
            block = text[i:end]
            line += block.count("\n")
            comments.append(CommentSpan(start_line, line, block))
            i = end
            continue
        if ch == "\n":
            line += 1
        i += 1
    return comments


def _can_start_regex(last_token: str) -> bool:
    if not last_token:
        return True
    if last_token in REGEX_PREFIX_KEYWORDS:
        return True
    if last_token in {"=>", "++", "--"}:
        return last_token == "=>"
    return last_token[-1] in REGEX_PREFIX_CHARS


def _can_start_jsx(last_token: str) -> bool:
    if not last_token:
        return True
    if last_token in REGEX_PREFIX_KEYWORDS:
        return True
    if last_token == "=>":
        return True
    return last_token[-1] in set("(=[,;:!?&|>{")


def _try_scan_jsx_opening_tag(text: str, start: int) -> tuple[int, int, bool] | None:
    n = len(text)
    if start + 1 >= n or text[start] != "<":
        return None
    if text[start + 1] == ">":
        return start + 2, 0, False
    if not (text[start + 1].isalpha() or text[start + 1] == "_"):
        return None
    i = start + 1
    while i < n and (text[i].isalnum() or text[i] in {"_", "-", ".", ":"}):
        i += 1
    if i < n and text[i] in {",", ";", ")"}:
        return None
    if i < n and not (text[i].isspace() or text[i] in {">", "/"}):
        return None
    line_delta = 0
    brace_depth = 0
    quote = ""
    escaped = False
    while i < n:
        ch = text[i]
        nxt = text[i + 1] if i + 1 < n else ""
        if quote:
            if ch == "\n":
                line_delta += 1
            if escaped:
                escaped = False
            elif ch == "\\" and quote != "`":
                escaped = True
            elif ch == quote:
                quote = ""
            i += 1
            continue
        if brace_depth > 0:
            if ch in {'"', "'", "`"}:
                quote = ch
                escaped = False
            elif ch == "{":
                brace_depth += 1
            elif ch == "}":
                brace_depth -= 1
            elif ch == "\n":
                line_delta += 1
            i += 1
            continue
        if ch in {'"', "'"}:
            quote = ch
            escaped = False
            i += 1
            continue
        if ch == "{":
            brace_depth = 1
            i += 1
            continue
        if ch == "/" and nxt == ">":
            return i + 2, line_delta, True
        if ch == ">":
            return i + 1, line_delta, False
        if ch in {",", ";", "(", ")"}:
            return None
        if ch == "\n":
            line_delta += 1
        i += 1
    return None


def _try_scan_jsx_closing_tag(text: str, start: int) -> tuple[int, int] | None:
    n = len(text)
    if not text.startswith("</", start):
        return None
    i = start + 2
    line_delta = 0
    while i < n and text[i].isspace():
        if text[i] == "\n":
            line_delta += 1
        i += 1
    if i < n and text[i] == ">":
        return i + 1, line_delta
    if i >= n or not (text[i].isalpha() or text[i] == "_"):
        return None
    while i < n and (text[i].isalnum() or text[i] in {"_", "-", ".", ":"}):
        i += 1
    while i < n and text[i].isspace():
        if text[i] == "\n":
            line_delta += 1
        i += 1
    if i < n and text[i] == ">":
        return i + 1, line_delta
    return None


def js_ts_comments(text: str, allow_jsx: bool) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
    i = 0
    n = len(text)
    line = 1
    last_token = ""
    mode_stack: list[list[object]] = [["code", 0]]

    while i < n:
        mode = mode_stack[-1][0]
        ch = text[i]
        nxt = text[i + 1] if i + 1 < n else ""

        if mode == "template":
            if ch == "\\":
                if nxt == "\n":
                    line += 1
                i += 2 if i + 1 < n else 1
                continue
            if ch == "`":
                mode_stack.pop()
                last_token = "`"
                i += 1
                continue
            if ch == "$" and nxt == "{":
                mode_stack.append(["template_expr", 0])
                last_token = "{"
                i += 2
                continue
            if ch == "\n":
                line += 1
            i += 1
            continue

        if mode == "jsx_text":
            if ch == "{":
                mode_stack.append(["jsx_expr", 0])
                last_token = "{"
                i += 1
                continue
            if ch == "<":
                closing = _try_scan_jsx_closing_tag(text, i)
                if closing is not None:
                    i, delta = closing
                    line += delta
                    mode_stack.pop()
                    last_token = ">"
                    continue
                opening = _try_scan_jsx_opening_tag(text, i)
                if opening is not None:
                    tag_end, delta, self_closing = opening
                    comments.extend(_scan_jsx_tag_attr_comments(text[i:tag_end], line))
                    i = tag_end
                    line += delta
                    if not self_closing:
                        mode_stack.append(["jsx_text", 0])
                    else:
                        last_token = ">"
                    continue
            if ch == "\n":
                line += 1
            i += 1
            continue

        if ch in {" ", "\t", "\r", "\f", "\v"}:
            i += 1
            continue
        if ch == "\n":
            line += 1
            i += 1
            continue

        if ch == "/" and nxt == "/":
            start_line = line
            end = text.find("\n", i)
            end = n if end < 0 else end
            comments.append(CommentSpan(start_line, start_line, text[i:end]))
            i = end
            continue
        if ch == "/" and nxt == "*":
            start_line = line
            end = text.find("*/", i + 2)
            end = n if end < 0 else end + 2
            block = text[i:end]
            line += block.count("\n")
            comments.append(CommentSpan(start_line, line, block))
            i = end
            continue

        if ch in {'"', "'"}:
            quote = ch
            i += 1
            escaped = False
            while i < n:
                c = text[i]
                if c == "\n":
                    line += 1
                if escaped:
                    escaped = False
                elif c == "\\":
                    escaped = True
                elif c == quote:
                    i += 1
                    break
                i += 1
            last_token = quote
            continue

        if ch == "`":
            mode_stack.append(["template", 0])
            i += 1
            continue

        if ch == "/" and _can_start_regex(last_token):
            j = i + 1
            in_class = False
            escaped = False
            closed = False
            while j < n:
                c = text[j]
                if c == "\n":
                    break
                if escaped:
                    escaped = False
                elif c == "\\":
                    escaped = True
                elif c == "[":
                    in_class = True
                elif c == "]":
                    in_class = False
                elif c == "/" and not in_class:
                    j += 1
                    while j < n and text[j].isalpha():
                        j += 1
                    closed = True
                    break
                j += 1
            if closed:
                i = j
                last_token = "regex"
                continue

        if allow_jsx and ch == "<" and _can_start_jsx(last_token):
            opening = _try_scan_jsx_opening_tag(text, i)
            if opening is not None:
                tag_end, delta, self_closing = opening
                comments.extend(_scan_jsx_tag_attr_comments(text[i:tag_end], line))
                i = tag_end
                line += delta
                if not self_closing:
                    mode_stack.append(["jsx_text", 0])
                last_token = ">"
                continue

        if ch == "{":
            if mode in {"template_expr", "jsx_expr"}:
                mode_stack[-1][1] = int(mode_stack[-1][1]) + 1
            last_token = "{"
            i += 1
            continue

        if ch == "}":
            if mode in {"template_expr", "jsx_expr"}:
                depth = int(mode_stack[-1][1])
                if depth == 0:
                    mode_stack.pop()
                    last_token = "}"
                    i += 1
                    continue
                mode_stack[-1][1] = depth - 1
            last_token = "}"
            i += 1
            continue

        if ch.isalpha() or ch in {"_", "$"}:
            j = i + 1
            while j < n and (text[j].isalnum() or text[j] in {"_", "$"}):
                j += 1
            last_token = text[i:j]
            i = j
            continue

        if ch.isdigit():
            j = i + 1
            while j < n and (text[j].isalnum() or text[j] in {"_", "."}):
                j += 1
            last_token = "number"
            i = j
            continue

        if text.startswith("=>", i):
            last_token = "=>"
            i += 2
            continue
        if text.startswith("++", i) or text.startswith("--", i):
            last_token = text[i : i + 2]
            i += 2
            continue

        last_token = ch
        i += 1

    return comments


def _scan_jsx_tag_attr_comments(tag_text: str, base_line: int) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
    i = 0
    n = len(tag_text)
    line = base_line
    while i < n:
        ch = tag_text[i]
        if ch in {'"', "'"}:
            quote = ch
            i += 1
            escaped = False
            while i < n:
                c = tag_text[i]
                if c == "\n":
                    line += 1
                if escaped:
                    escaped = False
                elif c == "\\":
                    escaped = True
                elif c == quote:
                    i += 1
                    break
                i += 1
            continue
        if ch == "{":
            expr_start = i + 1
            expr_start_line = line
            depth = 1
            quote = ""
            escaped = False
            i += 1
            while i < n and depth > 0:
                c = tag_text[i]
                if quote:
                    if c == "\n":
                        line += 1
                    if escaped:
                        escaped = False
                    elif c == "\\" and quote != "`":
                        escaped = True
                    elif c == quote:
                        quote = ""
                    i += 1
                    continue
                if c in {'"', "'", "`"}:
                    quote = c
                    escaped = False
                elif c == "{":
                    depth += 1
                elif c == "}":
                    depth -= 1
                    if depth == 0:
                        inner = tag_text[expr_start:i]
                        for span in js_ts_comments(inner, allow_jsx=True):
                            comments.append(
                                CommentSpan(
                                    expr_start_line + span.start_line - 1,
                                    expr_start_line + span.end_line - 1,
                                    span.text,
                                )
                            )
                elif c == "\n":
                    line += 1
                i += 1
            continue
        if ch == "\n":
            line += 1
        i += 1
    return comments


def python_comments(text: str) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
    try:
        tokens = tokenize.generate_tokens(io.StringIO(text).readline)
        for tok in tokens:
            if tok.type == PY_COMMENT:
                comments.append(CommentSpan(tok.start[0], tok.end[0], tok.string))
    except (IndentationError, SyntaxError, tokenize.TokenError):
        return []
    return comments


def yaml_comments(text: str) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
    block_indent: int | None = None
    for lineno, raw in enumerate(text.splitlines(), 1):
        stripped = raw.strip()
        indent = len(raw) - len(raw.lstrip(" "))
        if block_indent is not None:
            if not stripped:
                continue
            if indent > block_indent:
                continue
            block_indent = None
        quote = ""
        escaped = False
        code_part = raw
        for idx, ch in enumerate(raw):
            if quote:
                if escaped:
                    escaped = False
                elif ch == "\\" and quote == '"':
                    escaped = True
                elif ch == quote:
                    quote = ""
                continue
            if ch in {'"', "'"}:
                quote = ch
                continue
            if ch == "#" and (idx == 0 or raw[idx - 1].isspace()):
                comments.append(CommentSpan(lineno, lineno, raw[idx:]))
                code_part = raw[:idx]
                break
        if YAML_BLOCK_SCALAR_RE.search(code_part.rstrip()):
            block_indent = indent
    return comments


def shell_comments(text: str) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
    heredoc_end = ""
    quote = ""
    escaped = False
    for lineno, raw in enumerate(text.splitlines(), 1):
        if heredoc_end:
            if raw.lstrip("\t") == heredoc_end:
                heredoc_end = ""
            continue
        code_part = raw
        for idx, ch in enumerate(raw):
            if quote:
                if escaped:
                    escaped = False
                elif ch == "\\" and quote == '"':
                    escaped = True
                elif ch == quote:
                    quote = ""
                continue
            if ch == "\\" and idx + 1 < len(raw):
                continue
            if ch in {'"', "'", "`"}:
                quote = ch
                continue
            if ch == "#" and (idx == 0 or raw[idx - 1].isspace()):
                comments.append(CommentSpan(lineno, lineno, raw[idx:]))
                code_part = raw[:idx]
                break
        if not quote:
            match = SHELL_HEREDOC_RE.search(code_part)
            if match:
                heredoc_end = match.group(1) or match.group(2) or match.group(3)
    return comments


def hash_comments(text: str) -> list[CommentSpan]:
    comments: list[CommentSpan] = []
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
                comments.append(CommentSpan(lineno, lineno, raw[idx:]))
                break
    return comments


def comment_spans_for(path: str, text: str) -> list[CommentSpan]:
    posix = PurePosixPath(path)
    suffix = posix.suffix.lower()
    if suffix in JS_TS_EXTENSIONS:
        return js_ts_comments(text, allow_jsx=suffix in JSX_EXTENSIONS)
    if suffix in GO_JAVA_EXTENSIONS:
        return go_java_comments(text, allow_backtick_raw=suffix == ".go")
    if suffix in CSS_EXTENSIONS:
        return css_comments(text)
    if suffix == ".py":
        return python_comments(text)
    if suffix in {".yml", ".yaml"}:
        return yaml_comments(text)
    if suffix == ".sh":
        return shell_comments(text)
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


def is_generated(path: str, spans: list[CommentSpan]) -> bool:
    lowered = path.lower()
    if lowered.endswith((".pb.go", "_grpc.pb.go", ".generated.ts", ".generated.tsx")):
        return True
    header_comments = "\n".join(span.text for span in spans if span.start_line <= 25)
    return GENERATED_RE.search(header_comments) is not None


def is_machine_directive(comment: str, start_line: int) -> bool:
    stripped = comment.strip()
    lowered = stripped.lower()
    if start_line == 1 and stripped.startswith("#!"):
        return True
    if SWAGGER_RE.match(stripped):
        return True
    if stripped.startswith(("//go:", "// +build", "//line ", "//extern ", "//export ")):
        return True
    if HASH_DIRECTIVE_RE.match(stripped):
        return True
    markers = (
        "eslint-disable",
        "eslint-enable",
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
    if not is_supported_source(rel):
        return []
    spans = comment_spans_for(rel, text)
    if is_generated(rel, spans):
        return []
    license_end = license_header_end(text)
    source_lines = text.splitlines()
    reported_lines: set[int] = set()
    violations: list[Violation] = []
    for span in sorted(spans, key=lambda s: (s.start_line, s.end_line)):
        if span.end_line <= license_end or is_machine_directive(span.text, span.start_line):
            continue
        for lineno in range(span.start_line, span.end_line + 1):
            if lineno <= license_end or lineno in reported_lines:
                continue
            reported_lines.add(lineno)
            snippet = source_lines[lineno - 1] if lineno - 1 < len(source_lines) else span.text
            violations.append(Violation(rel, lineno, snippet))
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


def run_git(*args: str, cwd: Path | None = None) -> str:
    proc = subprocess.run(
        ["git", "-c", "core.quotepath=false", *args],
        cwd=cwd,
        check=False,
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        detail = proc.stderr.strip() or proc.stdout.strip()
        raise RuntimeError(f"git {' '.join(args)} failed: {detail}")
    return proc.stdout


def is_zero_sha(value: str) -> bool:
    return bool(value) and not value.strip("0")


def diff_for_args(args: argparse.Namespace, repo_root: Path) -> str:
    if args.base_ref:
        if is_zero_sha(args.base_ref):
            return ""
        return run_git("diff", "-U0", "--diff-filter=AMR", f"{args.base_ref}...{args.head_ref}", cwd=repo_root)
    if args.working_tree:
        return run_git("diff", "-U0", "--diff-filter=AMR", "HEAD", cwd=repo_root)
    return run_git("diff", "-U0", "--diff-filter=AMR", "--cached", cwd=repo_root)


def untracked_files(repo_root: Path) -> list[str]:
    output = run_git("ls-files", "--others", "--exclude-standard", cwd=repo_root)
    return [normalize_rel_path(line) for line in output.splitlines() if line.strip()]


def read_target_text(repo_root: Path, rel: str, args: argparse.Namespace) -> str | None:
    if args.working_tree:
        full = repo_root / rel
        if not full.is_file():
            return None
        try:
            return full.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError):
            return None
    spec = f"{args.head_ref}:{rel}" if args.base_ref else f":{rel}"
    proc = subprocess.run(
        ["git", "-c", "core.quotepath=false", "show", spec],
        cwd=repo_root,
        check=False,
        capture_output=True,
    )
    if proc.returncode != 0:
        return None
    try:
        return proc.stdout.decode("utf-8")
    except UnicodeDecodeError:
        return None


def scan(repo_root: Path, args: argparse.Namespace) -> list[Violation]:
    additions: dict[str, set[int] | None] = {
        path: lines for path, lines in parse_diff(diff_for_args(args, repo_root)).items()
    }
    if args.working_tree:
        for path in untracked_files(repo_root):
            if is_supported_source(path):
                additions[path] = None
    violations: list[Violation] = []
    for path, lines in sorted(additions.items()):
        rel = normalize_rel_path(path)
        if not is_supported_source(rel):
            continue
        text = read_target_text(repo_root, rel, args)
        if text is None:
            continue
        for violation in scan_text(rel, text):
            if lines is None or violation.line in lines:
                violations.append(violation)
    return violations


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-ref", default="")
    parser.add_argument("--head-ref", default="HEAD")
    parser.add_argument("--working-tree", action="store_true")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv if argv is not None else sys.argv[1:])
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
