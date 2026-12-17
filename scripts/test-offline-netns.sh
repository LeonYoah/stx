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

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUNNER="$ROOT_DIR/scripts/ci/run-offline-netns.sh"
TMP_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/stx-offline-netns-test.XXXXXX")"
SERVER_PID=""
REVERSE_CLIENT_PID=""
cleanup() {
  if [[ -n "$SERVER_PID" ]]; then kill "$SERVER_PID" 2>/dev/null || true; wait "$SERVER_PID" 2>/dev/null || true; fi
  if [[ -n "$REVERSE_CLIENT_PID" ]]; then kill "$REVERSE_CLIENT_PID" 2>/dev/null || true; wait "$REVERSE_CLIENT_PID" 2>/dev/null || true; fi
  rm -rf "$TMP_ROOT"
}
trap cleanup EXIT

if [[ "$(uname -s)" != Linux ]]; then
  printf '%s\n' '[offline-netns-test] 非 Linux 环境跳过内核命名空间测试。'
  exit 0
fi

read -r FORWARDED_PORT UNFORWARDED_PORT REVERSE_HOST_PORT REVERSE_NETNS_PORT < <(python3 - <<'PY'
import socket
ports = []
for _ in range(4):
    sock = socket.socket()
    sock.bind(("127.0.0.1", 0))
    ports.append(str(sock.getsockname()[1]))
    sock.close()
print(" ".join(ports))
PY
)

python3 - "$FORWARDED_PORT" "$UNFORWARDED_PORT" <<'PY' &
import select
import socket
import sys
ports = [int(value) for value in sys.argv[1:]]
listeners = []
for port in ports:
    listener = socket.socket()
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    listener.bind(("127.0.0.1", port))
    listener.listen(4)
    listeners.append(listener)
while True:
    ready, _, _ = select.select(listeners, [], [], 1)
    for listener in ready:
        client, _ = listener.accept()
        client.sendall(b"host-loopback")
        client.close()
PY
SERVER_PID=$!
sleep 0.2

CHECK_SCRIPT="$TMP_ROOT/netns-check.py"
cat >"$CHECK_SCRIPT" <<'PY'
import os
import socket
import sys

forwarded, unforwarded, reverse_netns = [int(value) for value in sys.argv[1:]]
if sys.stdin.readline().strip() != "STDIN_PASSED":
    raise SystemExit("stdin was not passed through")
if os.environ.get("OFFLINE_NETNS_TEST_ENV") != "retained":
    raise SystemExit("environment was not retained")
expected_uid = int(os.environ.get("OFFLINE_NETNS_TEST_UID", "-1"))
if os.environ.get("OFFLINE_NETNS_DROP_PRIVS") == "true":
    if os.getuid() != expected_uid:
        raise SystemExit(f"unexpected sudo uid: {os.getuid()}")
elif os.getuid() not in (0, expected_uid):
    raise SystemExit(f"unexpected user namespace uid: {os.getuid()}")
with socket.create_connection(("127.0.0.1", forwarded), timeout=2) as connection:
    if connection.recv(32) != b"host-loopback":
        raise SystemExit("forwarded host port did not respond")
try:
    socket.create_connection(("127.0.0.1", unforwarded), timeout=0.5)
except OSError:
    pass
else:
    raise SystemExit("unforwarded host port was reachable")
listener = socket.socket()
listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
listener.bind(("127.0.0.1", reverse_netns))
listener.listen(1)
connection, _ = listener.accept()
if connection.recv(32) != b"reverse-probe":
    raise SystemExit("reverse bridge did not reach netns")
connection.sendall(b"reverse-loopback")
connection.close()
listener.close()
print("PORT_BRIDGE_VERIFIED")
PY

REVERSE_CLIENT="$TMP_ROOT/reverse-client.py"
cat >"$REVERSE_CLIENT" <<'PY'
import socket
import sys
import time
port = int(sys.argv[1])
for _ in range(100):
    try:
        connection = socket.create_connection(("127.0.0.1", port), timeout=0.2)
        connection.sendall(b"reverse-probe")
        response = connection.recv(32)
        connection.close()
        if response == b"reverse-loopback":
            raise SystemExit(0)
    except OSError:
        pass
    time.sleep(0.05)
raise SystemExit("reverse host listener did not become reachable")
PY

OUTPUT="$TMP_ROOT/output.log"
python3 "$REVERSE_CLIENT" "$REVERSE_HOST_PORT" &
REVERSE_CLIENT_PID=$!
printf 'STDIN_PASSED\n' | env OFFLINE_NETNS_TEST_ENV=retained OFFLINE_NETNS_TEST_UID="$(id -u)" bash "$RUNNER" --require-netns --verify \
  --forward-host-port "$FORWARDED_PORT" --reverse-netns-port "$REVERSE_HOST_PORT:$REVERSE_NETNS_PORT" \
  -- python3 "$CHECK_SCRIPT" "$FORWARDED_PORT" "$UNFORWARDED_PORT" "$REVERSE_NETNS_PORT" >"$OUTPUT"
wait "$REVERSE_CLIENT_PID"
grep -qxF 'PORT_BRIDGE_VERIFIED' "$OUTPUT"
grep -qxF 'OFFLINE_NETNS_VERIFIED' "$OUTPUT"

FAKE_BIN="$TMP_ROOT/no-unshare"
mkdir -p "$FAKE_BIN"
cat >"$FAKE_BIN/unshare" <<'EOF'
#!/usr/bin/env bash
exit 127
EOF
cat >"$FAKE_BIN/sudo" <<'EOF'
#!/usr/bin/env bash
exit 127
EOF
chmod +x "$FAKE_BIN/unshare" "$FAKE_BIN/sudo"
if PATH="$FAKE_BIN:$PATH" CI=true "$RUNNER" -- true >"$TMP_ROOT/fail-closed.log" 2>&1; then
  cat "$TMP_ROOT/fail-closed.log"
  printf '%s\n' '[offline-netns-test] fail-closed 检查未失败。' >&2
  exit 1
fi
printf '%s\n' '[offline-netns-test] 通过。'
