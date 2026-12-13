#!/usr/bin/env bash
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

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd "$SCRIPT_DIR/.." && pwd)
JAR_PATH="${1:-$REPO_ROOT/tools/stx-preview-sink/target/stx-preview-sink.jar}"
SRC_DIR="$REPO_ROOT/tools/stx-preview-sink/src/main/java"

if [[ ! -f "$JAR_PATH" ]]; then
  echo "::error::stx-preview-sink jar not found at $JAR_PATH" >&2
  exit 1
fi
if [[ ! -d "$SRC_DIR" ]]; then
  echo "::error::stx-preview-sink source dir not found at $SRC_DIR" >&2
  exit 1
fi

forbidden_patterns=(
  'org\.apache\.seatunnel\.shade\.'
  'org\.apache\.seatunnel\.connectors\.seatunnel\.common\.'
  'org\.apache\.seatunnel\.engine\.'
  'java\.net\.http\.'
  'javax\.xml\.bind\.'
  'javax\.activation\.'
  '\bsun\.'
  'com\.sun\.'
)

for pat in "${forbidden_patterns[@]}"; do
  if grep -rnE "$pat" "$SRC_DIR"; then
    echo "::error::forbidden import or API usage matching '$pat' in $SRC_DIR" >&2
    exit 1
  fi
done

python3 - "$JAR_PATH" <<'PY'
import os
import struct
import sys
import zipfile

jar_path = os.path.abspath(sys.argv[1])
required_manifest = {
    "Stx-Preview-Sink-Version",
    "Stx-Min-SeaTunnel-Version",
    "Stx-Max-Tested-SeaTunnel-Version",
    "Stx-Bytecode-Release",
}

with zipfile.ZipFile(jar_path, "r") as zf:
    names = zf.namelist()
    spi_path = "META-INF/services/org.apache.seatunnel.api.table.factory.Factory"
    if spi_path not in names:
        raise SystemExit(f"missing SPI descriptor {spi_path} in {jar_path}")
    spi_content = zf.read(spi_path).decode("utf-8").strip()
    if "io.github.leonyoah.stx.preview.StxPreviewSinkFactory" not in spi_content.splitlines():
        raise SystemExit(f"unexpected SPI content: {spi_content!r}")

    if "META-INF/MANIFEST.MF" not in names:
        raise SystemExit(f"missing META-INF/MANIFEST.MF in {jar_path}")
    manifest_text = zf.read("META-INF/MANIFEST.MF").decode("utf-8")
    attrs = {}
    last_key = None
    for line in manifest_text.splitlines():
        if not line.strip():
            if attrs:
                break
            continue
        if line.startswith(" ") and last_key is not None:
            attrs[last_key] += line[1:]
            continue
        if ":" in line:
            k, v = line.split(":", 1)
            last_key = k.strip()
            attrs[last_key] = v.strip()
    missing_or_empty = sorted(k for k in required_manifest if not attrs.get(k, "").strip())
    if missing_or_empty:
        raise SystemExit(f"missing or empty manifest attributes in {jar_path}: {missing_or_empty}")
    if attrs.get("Stx-Bytecode-Release") != "8":
        raise SystemExit(f"unexpected Stx-Bytecode-Release={attrs.get('Stx-Bytecode-Release')!r} in {jar_path}")

    class_entries = [n for n in names if n.endswith(".class")]
    if not class_entries:
        raise SystemExit(f"no .class entries found in {jar_path}")
    unexpected = [n for n in class_entries if not n.startswith("io/github/leonyoah/stx/preview/")]
    if unexpected:
        raise SystemExit(f"unexpected third-party/non-preview classes bundled in jar: {unexpected}")

    for cls_entry in class_entries:
        class_name = cls_entry[:-6].replace("/", ".")
        header = zf.read(cls_entry)[:8]
        if len(header) < 8:
            raise SystemExit(f"truncated class file {class_name}")
        magic, _minor, major = struct.unpack(">IHH", header)
        if magic != 0xCAFEBABE:
            raise SystemExit(f"invalid classfile magic for {class_name}: {hex(magic)}")
        if major > 52:
            raise SystemExit(f"{class_name} has class major version {major} (> 52 / Java 8)")

print(f"[check-preview-sink-jar] OK: {len(class_entries)} classes verified (<= Java 8 / 52), SPI & manifest intact: {jar_path}")
PY
