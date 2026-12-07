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

BASE_DIR="${STX_BASE_DIR:-/opt/stx}"

require_writable_dir() {
  local dir="$1"
  local probe="$dir/.stx-write-test"
  if ! mkdir -p "$dir" 2>/dev/null; then
    echo "[entrypoint] required directory cannot be created: $dir; check bind mount path and permissions" >&2
    exit 1
  fi
  if ! touch "$probe" 2>/dev/null; then
    echo "[entrypoint] required directory is not writable: $dir; check bind mount ownership and permissions" >&2
    exit 1
  fi
  rm -f "$probe"
}

require_writable_dir "$BASE_DIR/data"
require_writable_dir "$BASE_DIR/lib"

if [[ -d "$BASE_DIR/default-lib" ]]; then
  if ! cp -rf "$BASE_DIR/default-lib"/. "$BASE_DIR/lib/"; then
    echo "[entrypoint] failed to sync bundled assets into writable directory: $BASE_DIR/lib; check bind mount permissions and disk space" >&2
    exit 1
  fi
  if [[ -d "$BASE_DIR/lib/agent" ]]; then
    chmod +x "$BASE_DIR/lib/agent"/* 2>/dev/null || true
  fi
fi

if [[ "$#" -eq 0 ]]; then
  exec "$BASE_DIR/stx" server
elif [[ "$1" == "server" || "$1" == "version" || "$1" == "help" || "$1" == -* ]]; then
  exec "$BASE_DIR/stx" "$@"
else
  exec "$@"
fi
