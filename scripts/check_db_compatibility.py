#!/usr/bin/env python3
# -*- coding: utf-8 -*-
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
"""
Database Compatibility Linter for STX.
数据库方言与兼容性静态合规检查工具。

Checks Go source files for:
1. Database-specific GORM type tags (e.g. longtext, mediumtext, tinyint, datetime).
2. Raw SQL anti-patterns (e.g. raw LIKE without LOWER(), MySQL backtick identifier quotes, MySQL-specific date functions).
"""

import os
import re
import sys
from typing import Dict, List, Set, Tuple

# 根目录定位 / Locate root directory
ROOT_DIR = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
INTERNAL_DIR = os.path.join(ROOT_DIR, "internal")

# 规则定义 / Rule definitions
# (Rule Name, Pattern, Error Message CN, Error Message EN)
RULES: List[Tuple[str, re.Pattern, str, str]] = [
    (
        "FORBIDDEN_GORM_LONGTEXT",
        re.compile(r'gorm:"[^"]*\btype:longtext\b[^"]*"', re.IGNORECASE),
        "禁止在 GORM 标签中使用 'type:longtext'（PostgreSQL 不支持），请使用通用的 'type:text'",
        "Forbidden GORM tag 'type:longtext' (not supported by PostgreSQL), use 'type:text' instead",
    ),
    (
        "FORBIDDEN_GORM_MEDIUMTEXT",
        re.compile(r'gorm:"[^"]*\btype:mediumtext\b[^"]*"', re.IGNORECASE),
        "禁止在 GORM 标签中使用 'type:mediumtext'（PostgreSQL 不支持），请使用通用的 'type:text'",
        "Forbidden GORM tag 'type:mediumtext' (not supported by PostgreSQL), use 'type:text' instead",
    ),
    (
        "FORBIDDEN_GORM_TINYINT",
        re.compile(r'gorm:"[^"]*\btype:tinyint\b[^"]*"', re.IGNORECASE),
        "禁止在 GORM 标签中使用 'type:tinyint'，请使用通用 Go 类型 bool 或 int",
        "Forbidden GORM tag 'type:tinyint', use standard Go bool or int types instead",
    ),
    (
        "FORBIDDEN_GORM_DATETIME",
        re.compile(r'gorm:"[^"]*\btype:datetime\b[^"]*"', re.IGNORECASE),
        "禁止在 GORM 标签中使用 'type:datetime'，请使用 time.Time",
        "Forbidden GORM tag 'type:datetime', use time.Time instead",
    ),
    (
        "CASE_SENSITIVE_LIKE_WITHOUT_LOWER",
        re.compile(r'\.Where\(\s*"(?![^"]*LOWER\s*\()[^"]*\bLIKE\s+\?[^"]*"', re.IGNORECASE),
        "禁止使用未包裹 LOWER() 的裸 LIKE 查询（PostgreSQL 默认大小写敏感），请统一写为 LOWER(col) LIKE LOWER(?)",
        "Forbidden bare LIKE query without LOWER() (PostgreSQL is case-sensitive by default), use LOWER(col) LIKE LOWER(?)",
    ),
    (
        "MYSQL_BACKTICK_IN_SQL",
        re.compile(r'\.(Where|Order|Select|Pluck|Group|Having)\(\s*"[^"]*`[^"]*"'),
        "禁止在 SQL 查询字符串中使用 MySQL 专有反引号 `（PostgreSQL 会报语法错误），请移除反引号或使用标准双引号",
        "Forbidden MySQL backtick ` in SQL query strings (causes syntax error in PostgreSQL), remove backticks or use standard identifiers",
    ),
    (
        "FORBIDDEN_GORM_BOOL_DEFAULT_TRUE",
        re.compile(r'\bbool\b.*gorm:"[^"]*\bdefault:true\b[^"]*"'),
        "禁止在 bool 字段上使用 gorm default:true（GORM Create 会将显式 false 静默覆写为 true），请改用 not null 并在业务构造时显式赋值",
        "Forbidden gorm default:true on bool field (GORM Create silently overwrites explicit false to true); use not null and set defaults in code",
    ),
    (
        "FORBIDDEN_DEPRECATED_DB_CALL",
        re.compile(r'\bdb\.DB\([^)]+\)'),
        "禁止调用已废弃的 db.DB(ctx)，请统一使用 db.GetDB(ctx)",
        "Forbidden deprecated db.DB(ctx) call; use db.GetDB(ctx) instead",
    ),
    (
        "FORBIDDEN_RUNTIME_HAS_TABLE",
        re.compile(r'\.Migrator\(\)\.HasTable\('),
        "禁止在运行时业务查询中调用 Migrator().HasTable()，Schema 检查仅允许在 internal/db/migrator/ 中执行",
        "Forbidden runtime Migrator().HasTable() outside internal/db/migrator/",
    ),
]

MULTILINE_ORDER_DESC_FIRST_RE = re.compile(
    r'\.Order\([^)]*\bdesc\b[^)]*\)\s*\.\s*First\(',
    re.IGNORECASE | re.DOTALL,
)

# 忽略的文件或路径 / Files or directories to exclude
EXCLUDED_PATHS = [
    "/vendor/",
    "/proto/",
    "/test/",
    "_test.go",  # 测试文件中的某些 mock 可放宽，但 internal/apps 测试也建议遵守
]


def is_excluded(filepath: str) -> bool:
    for ex in EXCLUDED_PATHS:
        if ex in filepath:
            return True
    return False


def scan_file(filepath: str) -> List[str]:
    violations = []
    rel_path = os.path.relpath(filepath, ROOT_DIR)

    try:
        with open(filepath, "r", encoding="utf-8") as f:
            lines = f.readlines()
    except Exception as e:
        return [f"Failed to read file {rel_path}: {e}"]

    non_comment_lines = []
    for line_idx, line in enumerate(lines, start=1):
        stripped = line.strip()
        if stripped.startswith("//") or stripped.startswith("/*") or stripped.startswith("*"):
            non_comment_lines.append("\n")
            continue
        non_comment_lines.append(line)

        for rule_name, pattern, msg_cn, msg_en in RULES:
            if rule_name == "FORBIDDEN_DEPRECATED_DB_CALL" and rel_path.endswith("internal/db/mysql.go"):
                continue
            if rule_name == "FORBIDDEN_RUNTIME_HAS_TABLE" and rel_path.startswith("internal/db/migrator/"):
                continue
            match = pattern.search(line)
            if match:
                violations.append(
                    f"[{rule_name}] {rel_path}:{line_idx}\n"
                    f"  Content: {line.strip()}\n"
                    f"  CN: {msg_cn}\n"
                    f"  EN: {msg_en}"
                )

    joined = "".join(non_comment_lines)
    for match in MULTILINE_ORDER_DESC_FIRST_RE.finditer(joined):
        line_idx = joined[:match.start()].count("\n") + 1
        snippet = " ".join(match.group(0).split())
        violations.append(
            f"[FORBIDDEN_ORDER_DESC_FIRST] {rel_path}:{line_idx}\n"
            f"  Content: {snippet}\n"
            f"  CN: 禁止对 DESC 排序再调用 First()（GORM 会额外拼接主键 ASC），请改用 Take()\n"
            f"  EN: Forbidden Order(... DESC).First() (GORM appends primary key ASC); use Take() instead",
        )

    return violations


def check_composite_indexes(target_dir: str) -> List[str]:
    """
    检查复合索引总字符长度，防止超出 MySQL InnoDB 3072 字节（utf8mb4 下约 768 字符）上限。
    Checks composite index key lengths to prevent exceeding MySQL InnoDB 3072-byte limit (768 chars in utf8mb4).
    """
    from collections import defaultdict

    indexes = defaultdict(lambda: {"cols": [], "total_size": 0, "file": ""})
    gorm_tag_re = re.compile(r'gorm:"([^"]+)"')
    size_re = re.compile(r'size:(\d+)')
    index_re = re.compile(r'(?:uniqueIndex|index):([a-zA-Z0-9_]+)')

    for root, _, files in os.walk(target_dir):
        for file in files:
            if not file.endswith(".go") or file.endswith("_test.go"):
                continue
            filepath = os.path.join(root, file)
            if is_excluded(filepath):
                continue

            with open(filepath, "r", encoding="utf-8") as f:
                for line_idx, line in enumerate(f, start=1):
                    stripped = line.strip()
                    if stripped.startswith("//") or stripped.startswith("/*") or stripped.startswith("*"):
                        continue
                    m_tag = gorm_tag_re.search(line)
                    if not m_tag:
                        continue
                    tag = m_tag.group(1)
                    m_sz = size_re.search(tag)
                    sz = int(m_sz.group(1)) if m_sz else 0
                    col = stripped.split()[0]
                    for m_idx in index_re.finditer(tag):
                        idx_name = m_idx.group(1)
                        indexes[idx_name]["cols"].append((col, sz, line_idx))
                        indexes[idx_name]["total_size"] += sz
                        indexes[idx_name]["file"] = filepath

    violations = []
    # 750 字符 * 4 字节/字符 = 3000 字节，安全预警阈值（MySQL InnoDB 上限 3072 字节）
    # 750 chars * 4 bytes/char = 3000 bytes, safe threshold (MySQL InnoDB limit 3072 bytes)
    for idx_name, data in indexes.items():
        if len(data["cols"]) > 1 and data["total_size"] > 700:
            rel_file = os.path.relpath(data["file"], ROOT_DIR)
            col_details = ", ".join(f"{c}(size:{s})" for c, s, _ in data["cols"])
            violations.append(
                f"[COMPOSITE_INDEX_TOO_LONG] {rel_file}\n"
                f"  Index: {idx_name}\n"
                f"  Total VARCHAR size: {data['total_size']} chars (~{data['total_size']*4} bytes in utf8mb4)\n"
                f"  Columns: {col_details}\n"
                f"  CN: 复合索引总键长超出安全限制（MySQL 3072 字节上限），请缩减字段 size 或移除不必要的索引列\n"
                f"  EN: Composite index key length exceeds MySQL 3072-byte limit; shrink column sizes or remove unneeded columns"
            )

    return violations


STRUCT_DECL_RE = re.compile(r'\btype\s+([A-Za-z_][A-Za-z0-9_]*)\s+struct\s*\{')
TABLE_NAME_RE = re.compile(
    r'func\s*\(\s*(?:[A-Za-z_][A-Za-z0-9_]*\s+)?\*?([A-Za-z_][A-Za-z0-9_]*)\s*\)\s*TableName\(\)\s*string\s*\{\s*return\s+"([^"]+)"'
)
GORM_TAG_RE = re.compile(r'gorm:"([^"]+)"')
GORM_JSON_TYPE_RE = re.compile(r'\btype:json\b', re.IGNORECASE)
GORM_COLUMN_RE = re.compile(r'\bcolumn:([A-Za-z0-9_]+)')
STRUCT_FIELD_RE = re.compile(r'^([A-Za-z_][A-Za-z0-9_]*)\s+')
STRING_LITERAL_RE = re.compile(r'"([^"]*)"|`([^`]*)`')
DISTINCT_CALL_RE = re.compile(r'\.\s*Distinct\(([^)]*)\)')
SELECT_DISTINCT_SQL_RE = re.compile(r'\bSELECT\s+DISTINCT\s+([^;]+?)\s+\bFROM\b', re.IGNORECASE | re.DOTALL)
CHAIN_TERMINATOR_RE = re.compile(
    r'\.\s*(?:Find|First|Take|Last|Scan|Pluck|Count|Delete|Update|Updates|Create|Save)\s*\('
)
SELECT_BEFORE_DISTINCT_RE = re.compile(r'\.\s*Select\(([^)]*)\)([^;{}]*?)\.\s*Distinct\(\s*\)', re.DOTALL)
DISTINCT_BEFORE_SELECT_RE = re.compile(r'\.\s*Distinct\(\s*\)([^;{}]*?)\.\s*Select\(([^)]*)\)', re.DOTALL)


def strip_comment_lines(lines: List[str]) -> str:
    kept = []
    for line in lines:
        stripped = line.strip()
        if stripped.startswith("//") or stripped.startswith("/*") or stripped.startswith("*"):
            kept.append("\n")
        else:
            kept.append(line)
    return "".join(kept)


def camel_to_snake(name: str) -> str:
    step = re.sub(r'([A-Z]+)([A-Z][a-z])', r'\1_\2', name)
    return re.sub(r'([a-z0-9])([A-Z])', r'\1_\2', step).lower()


def default_table_name(struct_name: str) -> str:
    snake = camel_to_snake(struct_name)
    if snake.endswith("s"):
        return snake
    if snake.endswith("y") and len(snake) > 1 and snake[-2] not in "aeiou":
        return snake[:-1] + "ies"
    return snake + "s"


def extract_struct_bodies(text: str) -> List[Tuple[str, str]]:
    bodies = []
    for match in STRUCT_DECL_RE.finditer(text):
        struct_name = match.group(1)
        idx = match.end()
        depth = 1
        while idx < len(text) and depth > 0:
            ch = text[idx]
            if ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
            idx += 1
        if depth == 0:
            bodies.append((struct_name, text[match.end():idx - 1]))
    return bodies


def collect_json_tables(target_dir: str) -> Dict[str, Set[str]]:
    json_tables: Dict[str, Set[str]] = {}
    for root, _, files in os.walk(target_dir):
        for file in files:
            if not file.endswith(".go") or file.endswith("_test.go"):
                continue
            filepath = os.path.join(root, file)
            if is_excluded(filepath):
                continue
            with open(filepath, "r", encoding="utf-8") as f:
                joined = strip_comment_lines(f.readlines())
            table_names = dict(TABLE_NAME_RE.findall(joined))
            for struct_name, body in extract_struct_bodies(joined):
                json_cols: Set[str] = set()
                for raw_line in body.splitlines():
                    line = raw_line.strip()
                    m_tag = GORM_TAG_RE.search(line)
                    if not m_tag:
                        continue
                    tag = m_tag.group(1)
                    if not GORM_JSON_TYPE_RE.search(tag):
                        continue
                    m_col = GORM_COLUMN_RE.search(tag)
                    if m_col:
                        json_cols.add(m_col.group(1).lower())
                    else:
                        m_field = STRUCT_FIELD_RE.match(line)
                        if m_field:
                            json_cols.add(camel_to_snake(m_field.group(1)))
                if json_cols:
                    table = table_names.get(struct_name, default_table_name(struct_name)).lower()
                    json_tables.setdefault(table, set()).update(json_cols)
    return json_tables


def split_select_expressions(raw: str) -> List[str]:
    items = []
    for m_lit in STRING_LITERAL_RE.finditer(raw):
        literal = m_lit.group(1) if m_lit.group(1) is not None else m_lit.group(2)
        for part in literal.split(","):
            token = part.strip()
            if token:
                items.append(token)
    if not items:
        for part in raw.split(","):
            token = part.strip()
            if token:
                items.append(token)
    return items


def find_json_distinct_issue(expr: str, json_tables: Dict[str, Set[str]]) -> Tuple[str, str] | None:
    cleaned = re.split(r'\s+(?:as\s+)?', expr.strip(), maxsplit=1, flags=re.IGNORECASE)[0]
    cleaned = cleaned.strip('`"').lower()
    if cleaned == "*":
        return (
            "FORBIDDEN_DISTINCT_ON_JSON_TABLE",
            "禁止对 '*' 执行 DISTINCT（可能包含原生 json 列导致 PostgreSQL 报 SQLSTATE 42883），请改用 EXISTS 子查询或显式标量列",
        )
    if "." not in cleaned:
        return None
    table, col = cleaned.split(".", 1)
    if table not in json_tables:
        return None
    if col == "*":
        return (
            "FORBIDDEN_DISTINCT_ON_JSON_TABLE",
            f"禁止对含原生 json 列的表 '{table}' 执行 DISTINCT {table}.*（PostgreSQL 无 json 相等操作符，报 SQLSTATE 42883），请改用 WHERE EXISTS (...) 或显式标量列",
        )
    if col in json_tables[table]:
        return (
            "FORBIDDEN_DISTINCT_ON_JSON_COLUMN",
            f"禁止对原生 json 列 '{table}.{col}' 执行 DISTINCT（PostgreSQL 无 json 相等操作符，报 SQLSTATE 42883），请改用主键去重或 WHERE EXISTS (...)",
        )
    return None


def format_distinct_json_violation(rule_name: str, rel_path: str, line_idx: int, snippet: str, msg_cn: str) -> str:
    return (
        f"[{rule_name}] {rel_path}:{line_idx}\n"
        f"  Content: {snippet}\n"
        f"  CN: {msg_cn}\n"
        f"  EN: Forbidden DISTINCT over native json table/column (PostgreSQL raises SQLSTATE 42883); use WHERE EXISTS (...) or scalar columns instead"
    )


def check_distinct_on_json_columns(target_dir: str) -> List[str]:
    json_tables = collect_json_tables(target_dir)
    if not json_tables:
        return []
    violations = []
    for root, _, files in os.walk(target_dir):
        for file in files:
            if not file.endswith(".go") or file.endswith("_test.go"):
                continue
            filepath = os.path.join(root, file)
            if is_excluded(filepath):
                continue
            rel_path = os.path.relpath(filepath, ROOT_DIR)
            with open(filepath, "r", encoding="utf-8") as f:
                joined = strip_comment_lines(f.readlines())
            reported = set()

            for match in DISTINCT_CALL_RE.finditer(joined):
                args = match.group(1)
                if not args.strip():
                    continue
                line_idx = joined[:match.start()].count("\n") + 1
                snippet = " ".join(match.group(0).split())
                for expr in split_select_expressions(args):
                    issue = find_json_distinct_issue(expr, json_tables)
                    if issue and (line_idx, expr) not in reported:
                        reported.add((line_idx, expr))
                        violations.append(format_distinct_json_violation(issue[0], rel_path, line_idx, snippet, issue[1]))

            for match in SELECT_BEFORE_DISTINCT_RE.finditer(joined):
                if CHAIN_TERMINATOR_RE.search(match.group(2)):
                    continue
                line_idx = joined[:match.start()].count("\n") + 1
                snippet = " ".join(match.group(0).split())
                for expr in split_select_expressions(match.group(1)):
                    issue = find_json_distinct_issue(expr, json_tables)
                    if issue and (line_idx, expr) not in reported:
                        reported.add((line_idx, expr))
                        violations.append(format_distinct_json_violation(issue[0], rel_path, line_idx, snippet, issue[1]))

            for match in DISTINCT_BEFORE_SELECT_RE.finditer(joined):
                if CHAIN_TERMINATOR_RE.search(match.group(1)):
                    continue
                line_idx = joined[:match.start()].count("\n") + 1
                snippet = " ".join(match.group(0).split())
                for expr in split_select_expressions(match.group(2)):
                    issue = find_json_distinct_issue(expr, json_tables)
                    if issue and (line_idx, expr) not in reported:
                        reported.add((line_idx, expr))
                        violations.append(format_distinct_json_violation(issue[0], rel_path, line_idx, snippet, issue[1]))

            for match in SELECT_DISTINCT_SQL_RE.finditer(joined):
                select_list = match.group(1).replace('"', "").replace("`", "")
                line_idx = joined[:match.start()].count("\n") + 1
                snippet = " ".join(match.group(0).split())
                for expr in select_list.split(","):
                    issue = find_json_distinct_issue(expr, json_tables)
                    if issue and (line_idx, expr.strip()) not in reported:
                        reported.add((line_idx, expr.strip()))
                        violations.append(format_distinct_json_violation(issue[0], rel_path, line_idx, snippet, issue[1]))

    return violations


def main():
    target_dir = sys.argv[1] if len(sys.argv) > 1 else INTERNAL_DIR
    if not os.path.exists(target_dir):
        print(f"Error: Directory {target_dir} does not exist.")
        sys.exit(1)

    print(f"=== Scanning Go files in {os.path.relpath(target_dir, ROOT_DIR)} for DB compatibility ===")
    total_files = 0
    all_violations = []

    for root, _, files in os.walk(target_dir):
        for file in files:
            if not file.endswith(".go"):
                continue
            filepath = os.path.join(root, file)
            if is_excluded(filepath):
                continue

            total_files += 1
            violations = scan_file(filepath)
            if violations:
                all_violations.extend(violations)

    # 检查复合索引长度 / Check composite index lengths
    index_violations = check_composite_indexes(target_dir)
    if index_violations:
        all_violations.extend(index_violations)

    distinct_json_violations = check_distinct_on_json_columns(target_dir)
    if distinct_json_violations:
        all_violations.extend(distinct_json_violations)

    print(f"Scanned {total_files} Go source files.")

    if all_violations:
        print(f"\n❌ Found {len(all_violations)} database compatibility violations:\n")
        for v in all_violations:
            print(v)
            print("-" * 60)
        print("\nPlease fix the above issues to ensure compatibility across SQLite, MySQL, and PostgreSQL.")
        sys.exit(1)
    else:
        print("✅ All scanned files conform to multi-database compatibility rules!")
        sys.exit(0)


if __name__ == "__main__":
    main()
