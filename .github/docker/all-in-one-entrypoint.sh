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

BASE_DIR="/opt/stx"
LOG_DIR="$BASE_DIR/logs"
RUN_DIR="$BASE_DIR/run"

BACKEND_BIN="$BASE_DIR/stx"
FRONTEND_SERVER="$BASE_DIR/frontend/server.js"
CONFIG_PATH="${CONFIG_PATH:-$BASE_DIR/config.yaml}"

FRONTEND_ENABLE="${FRONTEND_ENABLE:-true}"
FRONTEND_PORT="${FRONTEND_PORT:-17880}"
BACKEND_BASE_URL="${BACKEND_BASE_URL:-${NEXT_PUBLIC_BACKEND_BASE_URL:-http://127.0.0.1:17800}}"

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
mkdir -p "$LOG_DIR" "$RUN_DIR"

terminate() {
  echo "[entrypoint] stopping..."
  if [[ -n "${frontend_pid:-}" ]]; then
    kill "$frontend_pid" 2>/dev/null || true
  fi
  if [[ -n "${backend_pid:-}" ]]; then
    kill "$backend_pid" 2>/dev/null || true
  fi
  wait || true
}

trap terminate SIGINT SIGTERM

if [[ ! -x "$BACKEND_BIN" ]]; then
  echo "[entrypoint] backend binary not found: $BACKEND_BIN"
  exit 1
fi

# 种子资产补齐：若 /opt/stx/lib 缺少内置代理或 Agent 资产（例如被宿主机空卷挂载覆盖），自动从种子目录补齐
# Seed assets auto-completion: if /opt/stx/lib is missing builtin proxy or Agent assets (e.g. masked by host bind mount), seed from defaults
if [[ -d "$BASE_DIR/default-lib" ]]; then
  if ! cp -rn "$BASE_DIR/default-lib"/* "$BASE_DIR/lib/" 2>/dev/null; then
    echo "[entrypoint] failed to seed required assets into writable directory: $BASE_DIR/lib; check bind mount permissions and disk space" >&2
    exit 1
  fi
fi

# 启动服务端（统一使用 server 命令）
# Start server using standard 'server' subcommand
CONFIG_PATH="$CONFIG_PATH" "$BACKEND_BIN" server >>"$LOG_DIR/backend.log" 2>&1 &
backend_pid=$!
echo "$backend_pid" >"$RUN_DIR/backend.pid"
echo "[entrypoint] backend started (pid=$backend_pid)"

if [[ "$FRONTEND_ENABLE" == "true" || "$FRONTEND_ENABLE" == "1" ]]; then
  if [[ ! -f "$FRONTEND_SERVER" ]]; then
    echo "[entrypoint] frontend server not found: $FRONTEND_SERVER"
    terminate
    exit 1
  fi

  PORT="$FRONTEND_PORT" \
  BACKEND_BASE_URL="$BACKEND_BASE_URL" \
  NEXT_PUBLIC_BACKEND_BASE_URL="$BACKEND_BASE_URL" \
  node "$FRONTEND_SERVER" >>"$LOG_DIR/frontend.log" 2>&1 &
  frontend_pid=$!
  echo "$frontend_pid" >"$RUN_DIR/frontend.pid"
  echo "[entrypoint] frontend started (pid=$frontend_pid, port=$FRONTEND_PORT)"
else
  echo "[entrypoint] frontend disabled by FRONTEND_ENABLE=$FRONTEND_ENABLE"
fi

set +e
if [[ -n "${frontend_pid:-}" ]]; then
  wait -n "$backend_pid" "$frontend_pid"
  exit_code=$?
else
  wait "$backend_pid"
  exit_code=$?
fi
set -e

echo "[entrypoint] one process exited (code=$exit_code), shutting down"
terminate
exit "$exit_code"
