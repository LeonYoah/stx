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
FORBIDDEN_ZH_LOCALE_CONTROL_PLANE_RE = re.compile(r"控制面")
FORBIDDEN_EN_LOCALE_CONTROL_PLANE_RE = re.compile(r"\bcontrol[- ]plane\b", re.IGNORECASE)
UNRELEASED_LOCALE_VERSION_RE = re.compile(r"(?<![\d.])3\.2\.0(?![\d.])")
FORBIDDEN_BRAND_NAME_RE = re.compile(r"\bseatunnel[-_ ]?x(?!x)\b", re.IGNORECASE | re.ASCII)
FORBIDDEN_PARTIAL_ERRORS_JOIN = re.compile(r"partial_errors\s*\)?\.join\s*\(")
FORBIDDEN_VISIBLE_ENGINE_KEY = re.compile(r"(?:>\s*(?:engine\.observability|preview_sink_jar|external_url)\s*<|\{\s*(?:engine\.observability|preview_sink_jar|external_url)\s*\})")
FORBIDDEN_RAW_ENGINE_EVENT_LABEL = re.compile(r"(?:\{\s*(?:event\.)?event_type\s*\}|>\s*\{\s*(?:event\.)?event_type\s*\}\s*<)")
FORBIDDEN_USER_TSDB_JARGON = {
    "首末桶": "改用图表本身表达边界",
    "自动分桶": "删除重复说明",
    "被时间窗裁掉": "删除重复说明",
    "10 秒对账": "改用当前合计",
    "抓取失败": "改用采集失败",
    "被反压": "改用背压",
    "节点登记": "改用 STX 列表移除说明",
}
FORBIDDEN_VISIBLE_RATE_UNIT = re.compile(r"(?:records|rec)/s|行/s")

EXCLUDE_DIRS = {"node_modules", ".next", "prototype", "e2e"}

USE_TRANSLATIONS_RE = re.compile(r"(?:const|let)\s+(\w+)\s*=\s*useTranslations\(([^)]*)\)")
TRANSLATION_CALL_RE = re.compile(r"(\w+)\(\s*['\"`]([^'\"`]+)['\"`]\s*(?:,\s*(?:\{[^}]*\})?\s*)?\)")
DYNAMIC_MAP_TRANSLATION_RE = re.compile(r"(\w+)\(\s*(\w+)\s*\[[^\]]+\]\s*\)")
LOCAL_VAR_DECL_RE = re.compile(r"\b(?:export\s+)?(?:const|let|var)\s+(\w+)(?:\s*:\s*[^=]+?)?\s*=\s*")
LOCAL_FUNC_DECL_RE = re.compile(r"\b(?:export\s+)?function\s+(\w+)\s*\([^)]*\)(?:\s*:\s*[^{]+?)?\s*\{")
IMPORT_SPEC_RE = re.compile(r"import\s+\{([^}]+)\}\s+from\s+['\"](\.[^'\"]+)['\"]")
OBJECT_STRING_VALUE_RE = re.compile(r":\s*['\"]([^'\"\\]+)['\"]")
IDENT_RE = re.compile(r"\b([A-Za-z_]\w*)\b")
JS_KEYWORDS = {
    "return", "if", "else", "switch", "case", "default", "null", "undefined",
    "true", "false", "const", "let", "var", "function", "new", "typeof", "void",
    "in", "of", "for", "while", "do", "break", "continue", "try", "catch", "finally",
    "throw", "async", "await", "useMemo", "useCallback", "Boolean", "String", "Number",
}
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


def read_balanced_block(source: str, start: int, open_ch: str, close_ch: str):
    if start >= len(source) or source[start] != open_ch:
        return None
    i = start + 1
    depth = 1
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
        elif ch == open_ch:
            depth += 1
        elif ch == close_ch:
            depth -= 1
            if depth == 0:
                return source[start : i + 1]
        i += 1
    return None


def read_statement_rhs(source: str, start: int):
    i = start
    paren = 0
    brace = 0
    bracket = 0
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
        elif ch == "(":
            paren += 1
        elif ch == ")" and paren > 0:
            paren -= 1
        elif ch == "{":
            brace += 1
        elif ch == "}" and brace > 0:
            brace -= 1
        elif ch == "[":
            bracket += 1
        elif ch == "]" and bracket > 0:
            bracket -= 1
        elif ch == ";" and paren == 0 and brace == 0 and bracket == 0:
            return source[start:i]
        i += 1
    return source[start:]


def extract_local_bindings(source: str):
    bindings = {}
    for match in LOCAL_VAR_DECL_RE.finditer(source):
        name = match.group(1)
        if name not in bindings:
            bindings[name] = read_statement_rhs(source, match.end())
    for match in LOCAL_FUNC_DECL_RE.finditer(source):
        name = match.group(1)
        block = read_balanced_block(source, match.end() - 1, "{", "}")
        if block and name not in bindings:
            bindings[name] = block
    return bindings


def resolve_relative_import(base_path: Path, rel_spec: str):
    target = (base_path.parent / rel_spec).resolve()
    candidates = [
        target,
        target.with_suffix(".ts"),
        target.with_suffix(".tsx"),
        target / "index.ts",
        target / "index.tsx",
    ]
    for candidate in candidates:
        if candidate.is_file():
            return candidate
    return None


def extract_imported_bindings(path: Path, source: str):
    imported = {}
    for names_raw, rel_spec in IMPORT_SPEC_RE.findall(source):
        target = resolve_relative_import(path, rel_spec)
        if not target:
            continue
        try:
            target_source = target.read_text(encoding="utf-8")
        except (UnicodeDecodeError, OSError):
            continue
        target_bindings = extract_local_bindings(target_source)
        for item in names_raw.split(","):
            cleaned = item.strip()
            if not cleaned or cleaned.startswith("type "):
                continue
            parts = cleaned.split(" as ")
            orig = parts[0].strip()
            alias = parts[1].strip() if len(parts) > 1 else orig
            if orig in target_bindings:
                imported[alias] = target_bindings[orig]
    return imported


COMPONENT_DECL_RE = re.compile(
    r"\b(?:export\s+)?(?:function\s+([A-Z]\w*)\s*\(|const\s+([A-Z]\w*)\s*=)"
)


def enclosing_component_name(source: str, pos: int):
    last_name = None
    for match in COMPONENT_DECL_RE.finditer(source, 0, pos):
        name = match.group(1) or match.group(2)
        if name:
            last_name = name
    return last_name


def collect_component_prop_expressions(paths):
    prop_map = {}
    comp_tag_re = re.compile(r"<([A-Z]\w*)\b")
    for path in paths:
        try:
            source = path.read_text(encoding="utf-8")
        except (UnicodeDecodeError, OSError):
            continue
        for name in sorted(set(comp_tag_re.findall(source))):
            for _, tag in iter_jsx_opening_tags(source, name):
                for prop_match in re.finditer(r"\b(\w+)\s*=\s*\{", tag):
                    prop_name = prop_match.group(1)
                    expr = extract_jsx_expression(tag, prop_name)
                    if expr:
                        prop_map.setdefault((name, prop_name), []).append((path, expr))
    return prop_map


def resolve_translation_keys(
    path: Path,
    source: str,
    expression: str,
    tag_start: int,
    component_props=None,
    file_cache=None,
    visited=None,
    depth: int = 0,
):
    if depth > 4:
        return []
    if visited is None:
        visited = set()
    if file_cache is None:
        file_cache = {}
    cache_key = str(path)
    if cache_key not in file_cache:
        file_cache[cache_key] = (
            translation_namespaces(source),
            extract_local_bindings(source),
            extract_imported_bindings(path, source),
        )
    namespaces, bindings, imported = file_cache[cache_key]
    keys = []

    for var, key in TRANSLATION_CALL_RE.findall(expression):
        if var in namespaces:
            namespace = namespaces[var]
            keys.append(f"{namespace}.{key}" if namespace else key)

    for var, map_name in DYNAMIC_MAP_TRANSLATION_RE.findall(expression):
        if var not in namespaces:
            continue
        map_rhs = bindings.get(map_name) or imported.get(map_name)
        if not map_rhs:
            continue
        namespace = namespaces[var]
        for key in OBJECT_STRING_VALUE_RE.findall(map_rhs):
            keys.append(f"{namespace}.{key}" if namespace else key)

    comp_name = enclosing_component_name(source, tag_start) if component_props else None
    for ident in IDENT_RE.findall(expression):
        if ident in JS_KEYWORDS or ident in namespaces:
            continue
        visit_token = (cache_key, ident)
        if visit_token in visited:
            continue
        if ident in bindings:
            visited.add(visit_token)
            keys.extend(
                resolve_translation_keys(
                    path,
                    source,
                    bindings[ident],
                    tag_start,
                    component_props=component_props,
                    file_cache=file_cache,
                    visited=visited,
                    depth=depth + 1,
                )
            )
        elif comp_name and (comp_name, ident) in component_props:
            visited.add(visit_token)
            for parent_path, parent_expr in component_props[(comp_name, ident)]:
                parent_token = (str(parent_path), comp_name, ident, parent_expr)
                if parent_token in visited:
                    continue
                visited.add(parent_token)
                try:
                    parent_source = parent_path.read_text(encoding="utf-8")
                except (UnicodeDecodeError, OSError):
                    continue
                keys.extend(
                    resolve_translation_keys(
                        parent_path,
                        parent_source,
                        parent_expr,
                        len(parent_source),
                        component_props=component_props,
                        file_cache=file_cache,
                        visited=visited,
                        depth=depth + 1,
                    )
                )

    return list(dict.fromkeys(keys))


def scan_help_hint_copy(
    path: Path,
    frontend_dir: Path = FRONTEND,
    zh_strings=None,
    en_strings=None,
    component_props=None,
    file_cache=None,
):
    if zh_strings is None:
        zh_strings = load_locale_strings(LOCALES_DIR / "zh.json")
    if en_strings is None:
        en_strings = load_locale_strings(LOCALES_DIR / "en.json")
    rel = (
        path.relative_to(frontend_dir).as_posix()
        if path.is_relative_to(frontend_dir)
        else path.name
    )
    violations = []
    seen = set()
    try:
        source = path.read_text(encoding="utf-8")
    except (UnicodeDecodeError, OSError):
        return violations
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
            resolved_keys = resolve_translation_keys(
                path,
                source,
                expression,
                tag_start,
                component_props=component_props,
                file_cache=file_cache,
            )
            for full_key in resolved_keys:
                zh_val = zh_strings.get(full_key)
                if zh_val:
                    if "\n" in zh_val:
                        item = (rel, lineno, multiline_rule, full_key)
                        if item not in seen:
                            seen.add(item)
                            violations.append(item)
                    if len(zh_val) > HELP_HINT_COPY_LIMIT:
                        item = (rel, lineno, long_rule, f"{full_key}: {len(zh_val)} chars")
                        if item not in seen:
                            seen.add(item)
                            violations.append(item)
                en_val = en_strings.get(full_key)
                if en_val and "\n" in en_val:
                    item = (rel, lineno, multiline_rule, f"{full_key} (en)")
                    if item not in seen:
                        seen.add(item)
                        violations.append(item)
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
            if is_zh and FORBIDDEN_ZH_LOCALE_CONTROL_PLANE_RE.search(value):
                violations.append((rel, 0, "FORBIDDEN_ZH_CONTROL_PLANE_TERM", f"{key}: matched '控制面' (use 'STX' or 'STX 服务端')"))
            if FORBIDDEN_EN_LOCALE_CONTROL_PLANE_RE.search(value):
                violations.append((rel, 0, "FORBIDDEN_EN_CONTROL_PLANE_TERM", f"{key}: matched 'control plane' (use 'STX' or 'STX server')"))
            if UNRELEASED_LOCALE_VERSION_RE.search(value):
                violations.append((rel, 0, "UNRELEASED_VERSION_COPY", f"{key}: matched '3.2.0'"))
            if BRAND_IGNORE_MARK not in value:
                bm = FORBIDDEN_BRAND_NAME_RE.search(value)
                if bm:
                    violations.append((rel, 0, "FORBIDDEN_BRAND_NAME", f"{key}: matched {bm.group(0)!r} (use 'STX')"))
            for term, suggestion in FORBIDDEN_USER_TSDB_JARGON.items():
                if term in value:
                    violations.append((rel, 0, "FORBIDDEN_USER_TSDB_JARGON", f"{key}: matched {term!r} (use {suggestion})"))
    return violations


def scan_file(path: Path, frontend_dir: Path = FRONTEND):
    rel = (
        path.relative_to(frontend_dir).as_posix()
        if path.is_relative_to(frontend_dir)
        else path.name
    )
    is_clipboard_lib = rel == CLIPBOARD_LIB
    is_test_file = "__tests__" in path.parts or path.name.endswith((".test.tsx", ".test.ts"))
    violations = []
    try:
        lines = path.read_text(encoding="utf-8").splitlines()
    except (UnicodeDecodeError, OSError):
        return violations
    is_test_file = "__tests__" in path.parts or path.name.endswith((".test.ts", ".test.tsx"))
    for lineno, line in enumerate(lines, 1):
        if IGNORE_MARK in line:
            continue
        if not is_clipboard_lib and RAW_CLIPBOARD_RE.search(line):
            violations.append((rel, lineno, "RAW_CLIPBOARD", line.strip()))
        if JSX_LABEL_RE.search(line):
            violations.append((rel, lineno, "JSX_FEEDBACK_LABEL", line.strip()))
        if BRAND_IGNORE_MARK not in line and FORBIDDEN_BRAND_NAME_RE.search(line):
            violations.append((rel, lineno, "FORBIDDEN_BRAND_NAME", line.strip()))
        if not is_test_file and FORBIDDEN_PARTIAL_ERRORS_JOIN.search(line):
            violations.append((rel, lineno, "FORBIDDEN_PARTIAL_ERRORS_JOIN", line.strip()))
        if not is_test_file and "event-copy.ts" not in rel and FORBIDDEN_RAW_ENGINE_EVENT_LABEL.search(line):
            violations.append((rel, lineno, "FORBIDDEN_RAW_ENGINE_EVENT_LABEL", line.strip()))
        if not is_test_file and not line.lstrip().startswith(("//", "*", "/*")):
            if FORBIDDEN_ZH_LOCALE_CONTROL_PLANE_RE.search(line):
                violations.append((rel, lineno, "FORBIDDEN_ZH_CONTROL_PLANE_TERM", f"{line.strip()} (use 'STX' or 'STX 服务端')"))
            if FORBIDDEN_ZH_LOCALE_COMPANION_RE.search(line):
                violations.append((rel, lineno, "FORBIDDEN_ZH_COMPANION_TERM", f"{line.strip()} (use 'STX Java Proxy' or '附带连接器')"))
            for term, suggestion in FORBIDDEN_USER_TSDB_JARGON.items():
                if term in line:
                    violations.append((rel, lineno, "FORBIDDEN_USER_TSDB_JARGON", f"{line.strip()} (use {suggestion})"))
        if not is_test_file and FORBIDDEN_VISIBLE_ENGINE_KEY.search(line) and "HIDDEN_CONFIG_KEYS" not in line:
            violations.append((rel, lineno, "FORBIDDEN_VISIBLE_ENGINE_KEY", line.strip()))
        if path.suffix == ".tsx" and not is_test_file and FORBIDDEN_VISIBLE_RATE_UNIT.search(line):
            violations.append((rel, lineno, "FORBIDDEN_VISIBLE_RATE_UNIT", line.strip()))
    return violations


def main():
    all_violations = []
    zh_strings = load_locale_strings(LOCALES_DIR / "zh.json")
    en_strings = load_locale_strings(LOCALES_DIR / "en.json")
    paths = list(iter_frontend_files())
    component_props = collect_component_prop_expressions(paths)
    file_cache = {}
    for path in paths:
        all_violations.extend(scan_file(path))
        all_violations.extend(
            scan_help_hint_copy(
                path,
                zh_strings=zh_strings,
                en_strings=en_strings,
                component_props=component_props,
                file_cache=file_cache,
            )
        )
    all_violations.extend(scan_locales())
    if not all_violations:
        print("copy conventions: OK, 0 violations")
        return 0
    print(f"copy conventions: {len(all_violations)} violation(s):")
    for rel, lineno, rule, snippet in all_violations:
        print(f"  {rel}:{lineno} [{rule}] {snippet[:100]}")
    print("修复方式：复制统一走 writeClipboard / Arc CopyButton；反馈文案由组件内部 i18n 控制；HelpHint 只承接 ≤35 字单行行内短提示，长文案改用 HelpPopover；中文术语用 Slot（不用槽位）、用 STX Java Proxy 或附带连接器（不用伴生）、用 STX 或 STX 服务端（不用控制面 / control plane），禁用节点登记等内部术语；品牌名统一使用 STX；locale 文案禁止出现 3.2.0、*/proxy 或 in_cluster/apiserver_proxy。")
    return 1


if __name__ == "__main__":
    sys.exit(main())
