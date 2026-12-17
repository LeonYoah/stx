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

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BRIDGE_SCRIPT="$SCRIPT_DIR/netns-port-bridge.py"
REQUIRE_NETNS=false
VERIFY_ONLY=false
FORWARD_INPUTS=()
REVERSE_INPUTS=()
COMMAND=()

print_usage() {
  printf '%s\n' \
    '用法: run-offline-netns.sh [--require-netns] [--verify] [--forward-host-port <port|listen:target>]... [--reverse-netns-port <port|host:netns>]... -- <command> [args...]' \
    '环境变量 OFFLINE_NETNS_FORWARD_PORTS 和 OFFLINE_NETNS_REVERSE_PORTS 支持逗号分隔端口。'
}

fail() {
  printf '[offline-netns][错误] %s\n' "$*" >&2
  exit 1
}

while (($# > 0)); do
  case "$1" in
    --require-netns) REQUIRE_NETNS=true; shift ;;
    --verify) VERIFY_ONLY=true; shift ;;
    --forward-host-port)
      [[ $# -ge 2 ]] || fail "--forward-host-port 缺少端口"
      FORWARD_INPUTS+=("$2")
      shift 2
      ;;
    --forward-host-port=*) FORWARD_INPUTS+=("${1#*=}"); shift ;;
    --reverse-netns-port)
      [[ $# -ge 2 ]] || fail "--reverse-netns-port 缺少端口"
      REVERSE_INPUTS+=("$2")
      shift 2
      ;;
    --reverse-netns-port=*) REVERSE_INPUTS+=("${1#*=}"); shift ;;
    -h|--help) print_usage; exit 0 ;;
    --) shift; COMMAND=("$@"); break ;;
    *) fail "未知参数: $1" ;;
  esac
done

if [[ -n "${OFFLINE_NETNS_FORWARD_PORTS:-}" ]]; then
  IFS=',' read -r -a values <<<"$OFFLINE_NETNS_FORWARD_PORTS"
  FORWARD_INPUTS+=("${values[@]}")
fi
if [[ -n "${OFFLINE_NETNS_REVERSE_PORTS:-}" ]]; then
  IFS=',' read -r -a values <<<"$OFFLINE_NETNS_REVERSE_PORTS"
  REVERSE_INPUTS+=("${values[@]}")
fi

LISTEN_PORTS=()
TARGET_PORTS=()
SEEN_PORTS=()
parse_forward_spec() {
  local spec="$1" listen target existing
  [[ -n "$spec" ]] || fail "转发端口不能为空"
  if [[ "$spec" == *:* ]]; then listen="${spec%%:*}"; target="${spec#*:}"; else listen="$spec"; target="$spec"; fi
  [[ "$listen" =~ ^[0-9]+$ && "$target" =~ ^[0-9]+$ ]] || fail "无效转发端口: $spec"
  ((listen >= 1 && listen <= 65535 && target >= 1 && target <= 65535)) || fail "端口超出范围: $spec"
  for existing in "${SEEN_PORTS[@]}"; do [[ "$existing" != "$listen" ]] || fail "重复的命名空间监听端口: $listen"; done
  SEEN_PORTS+=("$listen"); LISTEN_PORTS+=("$listen"); TARGET_PORTS+=("$target")
}
for value in "${FORWARD_INPUTS[@]}"; do parse_forward_spec "$value"; done

REVERSE_HOST_PORTS=()
REVERSE_NETNS_PORTS=()
SEEN_REVERSE_PORTS=()
parse_reverse_spec() {
  local spec="$1" host netns existing
  [[ -n "$spec" ]] || fail "反向端口不能为空"
  if [[ "$spec" == *:* ]]; then host="${spec%%:*}"; netns="${spec#*:}"; else host="$spec"; netns="$spec"; fi
  [[ "$host" =~ ^[0-9]+$ && "$netns" =~ ^[0-9]+$ ]] || fail "无效反向端口: $spec"
  ((host >= 1 && host <= 65535 && netns >= 1 && netns <= 65535)) || fail "反向端口超出范围: $spec"
  for existing in "${SEEN_REVERSE_PORTS[@]}"; do [[ "$existing" != "$host" ]] || fail "重复的反向主机监听端口: $host"; done
  SEEN_REVERSE_PORTS+=("$host"); REVERSE_HOST_PORTS+=("$host"); REVERSE_NETNS_PORTS+=("$netns")
}
for value in "${REVERSE_INPUTS[@]}"; do parse_reverse_spec "$value"; done

[[ -f "$BRIDGE_SCRIPT" ]] || fail "桥接程序不存在: $BRIDGE_SCRIPT"
if [[ "$(uname -s)" != Linux ]]; then
  if [[ "$REQUIRE_NETNS" == true || "${CI:-false}" == true ]]; then fail "当前平台不是 Linux，无法创建内核网络命名空间"; fi
  printf '[offline-netns][警告] 当前平台不是 Linux，改为不启用内核断网。\n' >&2
  if [[ "$VERIFY_ONLY" == true ]]; then printf '[offline-netns][警告] --verify 未执行内核网络验证。\n' >&2; fi
  ((${#COMMAND[@]} > 0)) && exec "${COMMAND[@]}"
  exit 0
fi

ORIG_UID="$(id -u)"
ORIG_GID="$(id -g)"
ORIG_PATH="$PATH"
UNSHARE_MODE=()
if unshare -rn -- bash -c 'ip link set lo up && command -v ip >/dev/null' >/dev/null 2>&1; then
  UNSHARE_MODE=(unshare -rn)
elif sudo -n unshare -n -- bash -c 'PATH="$PATH:/usr/sbin:/sbin"; ip link set lo up && command -v ip >/dev/null' >/dev/null 2>&1; then
  UNSHARE_MODE=(sudo -n unshare -n)
else
  if [[ "$REQUIRE_NETNS" == true || "${CI:-false}" == true ]]; then fail '无法创建网络命名空间，已拒绝在线回退。请启用 unshare 或配置免密 sudo。'; fi
  printf '[offline-netns][警告] 无法创建网络命名空间，改为不启用内核断网。\n' >&2
  if [[ "$VERIFY_ONLY" == true ]]; then printf '[offline-netns][警告] --verify 未执行内核网络验证。\n' >&2; fi
  ((${#COMMAND[@]} > 0)) && exec "${COMMAND[@]}"
  exit 0
fi
if [[ "${UNSHARE_MODE[0]}" == sudo && "$ORIG_UID" != 0 ]]; then
  export OFFLINE_NETNS_DROP_PRIVS=true
else
  export OFFLINE_NETNS_DROP_PRIVS=false
fi

TEMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/stx-offline-netns.XXXXXX")"
BRIDGE_PIDS=()
cleanup() {
  local pid
  for pid in "${BRIDGE_PIDS[@]:-}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${BRIDGE_PIDS[@]:-}"; do wait "$pid" 2>/dev/null || true; done
  rm -rf "$TEMP_DIR"
}
trap cleanup EXIT INT TERM

for index in "${!LISTEN_PORTS[@]}"; do
  socket_path="$TEMP_DIR/port-${LISTEN_PORTS[$index]}.sock"
  ready_path="$TEMP_DIR/host-${LISTEN_PORTS[$index]}.ready"
  python3 "$BRIDGE_SCRIPT" host-forward --socket "$socket_path" --port "${TARGET_PORTS[$index]}" --ready-file "$ready_path" &
  BRIDGE_PIDS+=("$!")
done
for index in "${!REVERSE_HOST_PORTS[@]}"; do
  socket_path="$TEMP_DIR/rev-${REVERSE_HOST_PORTS[$index]}.sock"
  ready_path="$TEMP_DIR/host-rev-${REVERSE_HOST_PORTS[$index]}.ready"
  python3 "$BRIDGE_SCRIPT" host-listen --socket "$socket_path" --port "${REVERSE_HOST_PORTS[$index]}" --ready-file "$ready_path" &
  BRIDGE_PIDS+=("$!")
done
for index in "${!LISTEN_PORTS[@]}"; do
  ready_path="$TEMP_DIR/host-${LISTEN_PORTS[$index]}.ready"
  for _ in {1..100}; do [[ -f "$ready_path" ]] && break; kill -0 "${BRIDGE_PIDS[$index]}" 2>/dev/null || fail "主机端口桥接启动失败: ${TARGET_PORTS[$index]}"; sleep 0.05; done
  [[ -f "$ready_path" ]] || fail "主机端口桥接未就绪: ${TARGET_PORTS[$index]}"
done
for index in "${!REVERSE_HOST_PORTS[@]}"; do
  ready_path="$TEMP_DIR/host-rev-${REVERSE_HOST_PORTS[$index]}.ready"
  bridge_index=$((${#LISTEN_PORTS[@]} + index))
  for _ in {1..100}; do [[ -f "$ready_path" ]] && break; kill -0 "${BRIDGE_PIDS[$bridge_index]}" 2>/dev/null || fail "反向主机端口桥接启动失败: ${REVERSE_HOST_PORTS[$index]}"; sleep 0.05; done
  [[ -f "$ready_path" ]] || fail "反向主机端口桥接未就绪: ${REVERSE_HOST_PORTS[$index]}"
done

FORWARD_LIST=""
for index in "${!LISTEN_PORTS[@]}"; do FORWARD_LIST+="${LISTEN_PORTS[$index]}:${TARGET_PORTS[$index]},"; done
REVERSE_LIST=""
for index in "${!REVERSE_HOST_PORTS[@]}"; do REVERSE_LIST+="${REVERSE_HOST_PORTS[$index]}:${REVERSE_NETNS_PORTS[$index]},"; done

CALLER_ENV_FILE="$TEMP_DIR/caller.env"
EXEC_HELPER="$TEMP_DIR/exec-with-env.py"
NETNS_ENV_FILE="$TEMP_DIR/netns.env"
env -0 >"$CALLER_ENV_FILE"
cat >"$EXEC_HELPER" <<'EXEC_SCRIPT'
import os
import sys

env_path = sys.argv[1]
cmd = sys.argv[2:]
with open(env_path, "rb") as fh:
    raw = fh.read()
env = {}
for entry in raw.split(b"\x00"):
    if not entry or b"=" not in entry:
        continue
    key, value = entry.split(b"=", 1)
    env[os.fsdecode(key)] = os.fsdecode(value)
os.execvpe(cmd[0], cmd, env)
EXEC_SCRIPT

{
  printf 'BRIDGE_SCRIPT=%q\n' "$BRIDGE_SCRIPT"
  printf 'SOCKET_DIR=%q\n' "$TEMP_DIR"
  printf 'CALLER_ENV_FILE=%q\n' "$CALLER_ENV_FILE"
  printf 'EXEC_HELPER=%q\n' "$EXEC_HELPER"
  printf 'FORWARD_LIST=%q\n' "$FORWARD_LIST"
  printf 'REVERSE_LIST=%q\n' "$REVERSE_LIST"
  printf 'VERIFY_MODE=%q\n' "$VERIFY_ONLY"
  printf 'ORIG_UID=%q\n' "$ORIG_UID"
  printf 'ORIG_GID=%q\n' "$ORIG_GID"
  printf 'DROP_PRIVS=%q\n' "$OFFLINE_NETNS_DROP_PRIVS"
  printf 'ORIG_PATH=%q\n' "$ORIG_PATH"
} >"$NETNS_ENV_FILE"

cat >"$TEMP_DIR/inner.sh" <<'INNER_SCRIPT'
set -euo pipefail
NETNS_ENV_FILE="${1:?}"
shift
source "$NETNS_ENV_FILE"
export PATH="$ORIG_PATH:/usr/sbin:/sbin"
NETNS_PIDS=()
stop_netns_bridges() {
  local pid
  for pid in "${NETNS_PIDS[@]:-}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${NETNS_PIDS[@]:-}"; do wait "$pid" 2>/dev/null || true; done
}
trap stop_netns_bridges EXIT INT TERM
ip link set lo up
[[ "$(ip -o link show lo | awk -F': ' '{print $2}' | awk '{print $1}')" == lo ]]
RUN_AS=()
if [[ "$DROP_PRIVS" == true ]]; then
  command -v setpriv >/dev/null 2>&1 || { printf '%s\n' '[offline-netns][错误] root 回退需要 setpriv。' >&2; exit 1; }
  RUN_AS=(setpriv --reuid="$ORIG_UID" --regid="$ORIG_GID" --init-groups)
fi
for spec in ${FORWARD_LIST//,/ }; do
  listen="${spec%%:*}"
  socket_path="$SOCKET_DIR/port-${listen}.sock"
  ready_path="$SOCKET_DIR/netns-${listen}.ready"
  "${RUN_AS[@]}" python3 "$BRIDGE_SCRIPT" netns-listen --socket "$socket_path" --port "$listen" --ready-file "$ready_path" &
  NETNS_PIDS+=("$!")
done
for spec in ${REVERSE_LIST//,/ }; do
  host="${spec%%:*}"
  netns="${spec#*:}"
  socket_path="$SOCKET_DIR/rev-${host}.sock"
  ready_path="$SOCKET_DIR/netns-rev-${host}.ready"
  "${RUN_AS[@]}" python3 "$BRIDGE_SCRIPT" netns-forward --socket "$socket_path" --port "$netns" --ready-file "$ready_path" &
  NETNS_PIDS+=("$!")
done
for spec in ${FORWARD_LIST//,/ }; do
  listen="${spec%%:*}"
  ready_path="$SOCKET_DIR/netns-${listen}.ready"
  for _ in {1..100}; do [[ -f "$ready_path" ]] && break; sleep 0.05; done
  [[ -f "$ready_path" ]] || { printf '[offline-netns][错误] 命名空间端口未就绪: %s\n' "$listen" >&2; exit 1; }
done
for spec in ${REVERSE_LIST//,/ }; do
  host="${spec%%:*}"
  ready_path="$SOCKET_DIR/netns-rev-${host}.ready"
  for _ in {1..100}; do [[ -f "$ready_path" ]] && break; sleep 0.05; done
  [[ -f "$ready_path" ]] || { printf '[offline-netns][错误] 反向命名空间端口未就绪: %s\n' "$host" >&2; exit 1; }
done
if [[ "$VERIFY_MODE" == true ]]; then
  "${RUN_AS[@]}" python3 - <<'VERIFY_SCRIPT'
import socket
listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
listener.bind(("127.0.0.1", 0))
listener.listen(1)
port = listener.getsockname()[1]
client = socket.create_connection(("127.0.0.1", port), timeout=1)
server, _ = listener.accept()
client.sendall(b"loopback")
if server.recv(8) != b"loopback":
    raise SystemExit("loopback data check failed")
client.close()
server.close()
listener.close()
try:
    socket.create_connection(("1.1.1.1", 80), timeout=1)
except OSError:
    pass
else:
    raise SystemExit("public network unexpectedly reachable")
try:
    socket.getaddrinfo("example.com", 80, type=socket.SOCK_STREAM)
except OSError:
    pass
print("OFFLINE_NETNS_VERIFIED")
VERIFY_SCRIPT
fi
if (($# > 0)); then
  rc=0
  "${RUN_AS[@]}" python3 "$EXEC_HELPER" "$CALLER_ENV_FILE" "$@" || rc=$?
  exit "$rc"
fi
INNER_SCRIPT

run_in_namespace() {
  if ((${#COMMAND[@]} > 0)); then
    "${UNSHARE_MODE[@]}" -- bash "$TEMP_DIR/inner.sh" "$NETNS_ENV_FILE" "${COMMAND[@]}"
  else
    "${UNSHARE_MODE[@]}" -- bash "$TEMP_DIR/inner.sh" "$NETNS_ENV_FILE"
  fi
}
run_in_namespace
