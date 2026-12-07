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

import json
import re
import sys
from pathlib import Path

FRONTEND = Path("frontend")
LOCALES_DIR = FRONTEND / "lib" / "i18n" / "locales"
CLIPBOARD_LIB = "components/arc/lib/use-copy-feedback.ts"
IGNORE_MARK = "copy-lint:ignore"
BRAND_IGNORE_MARK = "brand-lint:ignore"

RAW_CLIPBOARD_RE = re.compile(r"navigator\.clipboard|execCommand\(\s*['\"]copy['\"]")
JSX_LABEL_RE = re.compile(r"\b(?:copiedLabel|failedLabel)=\{")
FORBIDDEN_LOCALE_COPY_RE = re.compile(r"\*/proxy|\bin_cluster\b|\bapiserver_proxy\b")
FORBIDDEN_ZH_LOCALE_SLOT_RE = re.compile(r"槽位")
FORBIDDEN_ZH_LOCALE_COMPANION_RE = re.compile(r"伴生")
UNRELEASED_LOCALE_VERSION_RE = re.compile(r"(?<![\d.])3\.2\.0(?![\d.])")
FORBIDDEN_BRAND_NAME_RE = re.compile(r"\bseatunnel[-_ ]?x(?!x)\b", re.IGNORECASE | re.ASCII)

EXCLUDE_DIRS = {"node_modules", ".next", "prototype", "e2e"}

USE_TRANSLATIONS_RE = re.compile(r"(?:const|let)\s+(\w+)\s*=\s*useTranslations\(([^)]*)\)")
TRANSLATION_CALL_RE = re.compile(r"(\w+)\(\s*['\"`]([^'\"`]+)['\"`]\s*(?:,\s*(?:\{[^}]*\})?\s*)?\)")
HELP_HINT_COPY_LIMIT = 35


def load_locale_strings(path: Path):
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return {}
    return dict(iter_locale_strings(data))


def iter_jsx_opening_tags(source: str, name: str):
    start = 0
    needle = f"<{name}"
    while True:
        tag_start = source.find(needle, start)
        if tag_start < 0:
            return
        after_name = tag_start + len(needle)
        if after_name < len(source) and (source[after_name].isalnum() or source[after_name] in ("_", "$")):
            start = after_name
            continue
        i = after_name
        depth = 0
        quote = None
        while i < len(source):
            ch = source[i]
            if quote:
                if ch == "\\":
                    i += 2
                    continue
                if ch == quote:
                    quote = None
            elif ch in ("'", '"', "`"):
                quote = ch
            elif ch == "{":
                depth += 1
            elif ch == "}" and depth > 0:
                depth -= 1
            elif ch == ">" and depth == 0:
                yield tag_start, source[tag_start : i + 1]
                start = i + 1
                break
            i += 1
        else:
            return


def extract_jsx_expression(tag: str, prop: str):
    match = re.search(rf"\b{re.escape(prop)}\s*=\s*", tag)
    if not match:
        return None
    i = match.end()
    if i >= len(tag) or tag[i] != "{":
        return None
    start = i + 1
    depth = 1
    quote = None
    i += 1
    while i < len(tag):
        ch = tag[i]
        if quote:
            if ch == "\\":
                i += 2
                continue
            if ch == quote:
                quote = None
        elif ch in ("'", '"', "`"):
            quote = ch
        elif ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return tag[start:i]
        i += 1
    return None


def translation_namespaces(source: str):
    namespaces = {}
    for name, raw_arg in USE_TRANSLATIONS_RE.findall(source):
        arg = raw_arg.strip()
        if len(arg) >= 2 and arg[0] in ("'", '"', "`") and arg[-1] == arg[0]:
            namespaces[name] = arg[1:-1]
        elif not arg:
            namespaces[name] = ""
    return namespaces


HINT_COPY_TARGETS = (
    ("HelpHint", "content", "MULTILINE_HELP_HINT_COPY", "LONG_HELP_HINT_COPY"),
    (
        "DisabledReasonTooltip",
        "reason",
        "MULTILINE_DISABLED_REASON_COPY",
        "LONG_DISABLED_REASON_COPY",
    ),
)


def scan_help_hint_copy(path: Path, frontend_dir: Path = FRONTEND, zh_strings=None):
    if zh_strings is None:
        zh_strings = load_locale_strings(LOCALES_DIR / "zh.json")
    rel = (
        path.relative_to(frontend_dir).as_posix()
        if path.is_relative_to(frontend_dir)
        else path.name
    )
    violations = []
    try:
        source = path.read_text(encoding="utf-8")
    except (UnicodeDecodeError, OSError):
        return violations
    namespaces = translation_namespaces(source)
    for tag_name, prop_name, multiline_rule, long_rule in HINT_COPY_TARGETS:
        for tag_start, tag in iter_jsx_opening_tags(source, tag_name):
            line_end = source.find("\n", tag_start)
            if line_end < 0:
                line_end = len(source)
            line_start = source.rfind("\n", 0, tag_start) + 1
            if IGNORE_MARK in tag or IGNORE_MARK in source[line_start:line_end]:
                continue
            expression = extract_jsx_expression(tag, prop_name)
            if not expression:
                continue
            lineno = source.count("\n", 0, tag_start) + 1
            for var, key in TRANSLATION_CALL_RE.findall(expression):
                if var not in namespaces:
                    continue
                namespace = namespaces[var]
                full_key = f"{namespace}.{key}" if namespace else key
                value = zh_strings.get(full_key)
                if not value:
                    continue
                if "\n" in value:
                    violations.append((rel, lineno, multiline_rule, full_key))
                if len(value) > HELP_HINT_COPY_LIMIT:
                    violations.append((rel, lineno, long_rule, f"{full_key}: {len(value)} chars"))
    return violations


def iter_frontend_files(frontend_dir: Path = FRONTEND):
    for suffix in ("*.ts", "*.tsx"):
        for path in sorted(frontend_dir.rglob(suffix)):
            if any(part in EXCLUDE_DIRS for part in path.parts):
                continue
            yield path


def iter_locale_strings(node, prefix=""):
    if isinstance(node, str):
        yield prefix, node
    elif isinstance(node, dict):
        for k, v in node.items():
            key = f"{prefix}.{k}" if prefix else str(k)
            yield from iter_locale_strings(v, key)


def scan_locales(locales_dir: Path = LOCALES_DIR):
    violations = []
    for path in sorted(locales_dir.glob("*.json")):
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            continue
        rel = (
            path.relative_to(FRONTEND).as_posix()
            if path.is_relative_to(FRONTEND)
            else path.name
        )
        is_zh = path.name == "zh.json"
        for key, value in iter_locale_strings(data):
            if IGNORE_MARK in value:
                continue
            m = FORBIDDEN_LOCALE_COPY_RE.search(value)
            if m:
                violations.append((rel, 0, "FORBIDDEN_LOCALE_COPY", f"{key}: matched {m.group(0)!r}"))
            if is_zh and FORBIDDEN_ZH_LOCALE_SLOT_RE.search(value):
                violations.append((rel, 0, "FORBIDDEN_ZH_SLOT_TERM", f"{key}: matched '槽位' (use 'Slot')"))
            if is_zh and FORBIDDEN_ZH_LOCALE_COMPANION_RE.search(value):
                violations.append((rel, 0, "FORBIDDEN_ZH_COMPANION_TERM", f"{key}: matched '伴生' (use 'STX Java Proxy' or '附带连接器')"))
            if UNRELEASED_LOCALE_VERSION_RE.search(value):
                violations.append((rel, 0, "UNRELEASED_VERSION_COPY", f"{key}: matched '3.2.0'"))
            if BRAND_IGNORE_MARK not in value:
                bm = FORBIDDEN_BRAND_NAME_RE.search(value)
                if bm:
                    violations.append((rel, 0, "FORBIDDEN_BRAND_NAME", f"{key}: matched {bm.group(0)!r} (use 'STX')"))
    return violations


def scan_file(path: Path, frontend_dir: Path = FRONTEND):
    rel = (
        path.relative_to(frontend_dir).as_posix()
        if path.is_relative_to(frontend_dir)
        else path.name
    )
    is_clipboard_lib = rel == CLIPBOARD_LIB
    violations = []
    try:
        lines = path.read_text(encoding="utf-8").splitlines()
    except (UnicodeDecodeError, OSError):
        return violations
    for lineno, line in enumerate(lines, 1):
        if IGNORE_MARK in line:
            continue
        if not is_clipboard_lib and RAW_CLIPBOARD_RE.search(line):
            violations.append((rel, lineno, "RAW_CLIPBOARD", line.strip()))
        if JSX_LABEL_RE.search(line):
            violations.append((rel, lineno, "JSX_FEEDBACK_LABEL", line.strip()))
        if BRAND_IGNORE_MARK not in line and FORBIDDEN_BRAND_NAME_RE.search(line):
            violations.append((rel, lineno, "FORBIDDEN_BRAND_NAME", line.strip()))
    return violations


def main():
    all_violations = []
    zh_strings = load_locale_strings(LOCALES_DIR / "zh.json")
    for path in iter_frontend_files():
        all_violations.extend(scan_file(path))
        all_violations.extend(scan_help_hint_copy(path, zh_strings=zh_strings))
    all_violations.extend(scan_locales())
    if not all_violations:
        print("copy conventions: OK, 0 violations")
        return 0
    print(f"copy conventions: {len(all_violations)} violation(s):")
    for rel, lineno, rule, snippet in all_violations:
        print(f"  {rel}:{lineno} [{rule}] {snippet[:100]}")
    print("修复方式：复制统一走 writeClipboard / Arc CopyButton；反馈文案由组件内部 i18n 控制；HelpHint 只承接 ≤35 字单行行内短提示，长文案改用 HelpPopover；中文术语用 Slot（不用槽位）、用 STX Java Proxy 或附带连接器（不用伴生）；品牌名统一使用 STX；locale 文案禁止出现 3.2.0、*/proxy 或 in_cluster/apiserver_proxy。")
    return 1


if __name__ == "__main__":
    sys.exit(main())
