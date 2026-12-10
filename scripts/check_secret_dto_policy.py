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

import json
import re
import sys
from dataclasses import dataclass
from pathlib import Path

SENSITIVE_TERMS = (
    "password",
    "passwd",
    "secret",
    "token",
    "kubeconfig",
    "private_key",
    "access_key",
    "secret_key",
    "credential",
)
REQUEST_SUFFIXES = ("Request", "Req", "Input", "Params", "Spec")
METADATA_SUFFIXES = (
    "Set",
    "Prefix",
    "ID",
    "IDs",
    "Type",
    "Name",
    "ExpiresAt",
    "Mode",
    "Ref",
    "Directory",
    "Provider",
    "Count",
    "Path",
    "At",
)
SECRET_LIST_NAMES = {"ImagePullSecrets"}


@dataclass(frozen=True)
class Finding:
    path: str
    line: int
    struct_name: str
    field_name: str
    json_name: str

    @property
    def key(self) -> tuple[str, str, str]:
        return (self.path, self.struct_name, self.field_name)


def normalize_field_name(name: str) -> str:
    value = re.sub(r"([a-z0-9])([A-Z])", r"\1_\2", name)
    value = re.sub(r"[^A-Za-z0-9]+", "_", value)
    return value.lower().strip("_")


def is_sensitive_field_name(name: str) -> bool:
    normalized = normalize_field_name(name)
    return any(term in normalized for term in SENSITIVE_TERMS)


def is_request_like(struct_name: str) -> bool:
    return any(struct_name.endswith(suffix) for suffix in REQUEST_SUFFIXES)


def is_metadata_field(field_name: str, field_type: str) -> bool:
    if field_name.startswith("Has"):
        return True
    if field_name in SECRET_LIST_NAMES:
        return True
    if any(field_name.endswith(suffix) for suffix in METADATA_SUFFIXES):
        return True
    normalized_type = field_type.strip().lstrip("*")
    return normalized_type == "bool"


def struct_blocks(text: str):
    pattern = re.compile(r"\btype\s+([A-Za-z_]\w*)\s+struct\s*\{")
    for match in pattern.finditer(text):
        depth = 1
        index = match.end()
        quote = ""
        escaped = False
        while index < len(text) and depth:
            ch = text[index]
            if quote:
                if escaped:
                    escaped = False
                elif ch == "\\" and quote != "`":
                    escaped = True
                elif ch == quote:
                    quote = ""
            elif ch in {'"', "'", "`"}:
                quote = ch
            elif ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
            index += 1
        yield match.group(1), match.end(), index - 1, text.count("\n", 0, match.end()) + 1


def json_tag_name(tag: str) -> str | None:
    match = re.search(r'json:"([^"]*)"', tag)
    if not match:
        return None
    return match.group(1).split(",", 1)[0]


def scan_file(path: Path, root: Path) -> list[Finding]:
    text = path.read_text(encoding="utf-8")
    rel = path.relative_to(root).as_posix()
    findings: list[Finding] = []
    for struct_name, start, end, struct_line in struct_blocks(text):
        if is_request_like(struct_name):
            continue
        body = text[start:end]
        for offset, line in enumerate(body.splitlines(), start=struct_line):
            stripped = line.strip()
            if not stripped or stripped.startswith("//"):
                continue
            tag_match = re.search(r"`([^`]*)`", stripped)
            if not tag_match:
                continue
            json_name = json_tag_name(tag_match.group(1))
            if json_name is None or json_name == "-":
                continue
            before = stripped[: tag_match.start()].strip()
            parts = before.split()
            if len(parts) < 2:
                continue
            names = []
            for namePart in parts[:-1]:
                names.extend(name.strip() for name in namePart.split(",") if name.strip())
            field_type = parts[-1]
            for field_name in names:
                if not field_name[:1].isupper():
                    continue
                if not is_sensitive_field_name(field_name):
                    continue
                if is_metadata_field(field_name, field_type):
                    continue
                findings.append(Finding(rel, offset, struct_name, field_name, json_name))
    return findings


def scan_tree(root: Path) -> list[Finding]:
    findings: list[Finding] = []
    for path in sorted((root / "internal" / "apps").rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        findings.extend(scan_file(path, root))
    return findings


def load_allowlist(path: Path) -> dict[tuple[str, str, str], str]:
    data = json.loads(path.read_text(encoding="utf-8"))
    entries = data.get("entries", data if isinstance(data, list) else [])
    result = {}
    for entry in entries:
        key = (entry.get("path", ""), entry.get("struct", ""), entry.get("field", ""))
        reason = entry.get("reason", "").strip()
        if all(key) and reason:
            result[key] = reason
    return result


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    findings = scan_tree(root)
    allowlist = load_allowlist(root / "scripts" / "secret_dto_allowlist.json")
    violations = [finding for finding in findings if finding.key not in allowlist]
    stale = sorted(set(allowlist) - {finding.key for finding in findings})
    for finding in violations:
        print(
            f"{finding.path}:{finding.line}: SECRET_DTO: {finding.struct_name}.{finding.field_name} "
            f"is exposed as json:{finding.json_name}; use json:\"-\", return metadata such as has_*/token_set, "
            "mask it deterministically, or register a reviewed exception in scripts/secret_dto_allowlist.json"
        )
    for path, struct_name, field_name in stale:
        print(f"{path}: STALE_SECRET_DTO_ALLOWLIST: {struct_name}.{field_name}")
    if violations or stale:
        return 1
    print(f"secret DTO policy OK ({len(findings)} reviewed sensitive fields, {len(allowlist)} allowlisted)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
