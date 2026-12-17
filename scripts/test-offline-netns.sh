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

if [[ "$(uname -s)" != Linux ]]; then
  printf '%s\n' '[offline-netns-test] 非 Linux 环境跳过内核命名空间测试。'
  exit 0
fi

python3 - <<'PY' >"${TMPDIR:-/tmp}/stx-offline-netns-ports"
import socket
ports = []
for _ in range(2):
    sock = socket.socket()
    sock.bind(("127.0.0.1", 0))
    ports.append(str(sock.getsockname()[1]))
    sock.close()
print(" ".join(ports))
PY
read -r FORWARDED_PORT UNFORWARDED_PORT <"${TMPDIR:-/tmp}/stx-offline-netns-ports"
SERVER_PID=""
cleanup() {
  if [[ -n "$SERVER_PID" ]]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -f "${TMPDIR:-/tmp}/stx-offline-netns-ports"
}
trap cleanup EXIT

python3 - "$FORWARDED_PORT" "$UNFORWARDED_PORT" <<'PY' &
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
    ready, _, _ = __import__("select").select(listeners, [], [], 1)
    for listener in ready:
        client, _ = listener.accept()
        client.sendall(b"host-loopback")
        client.close()
PY
SERVER_PID=$!
sleep 0.2
bash "$RUNNER" --require-netns --verify -- true
bash "$RUNNER" --require-netns --forward-host-port "$FORWARDED_PORT" -- python3 - "$FORWARDED_PORT" "$UNFORWARDED_PORT" <<'PY'
import socket
import sys

forwarded, unforwarded = [int(value) for value in sys.argv[1:]]
with socket.create_connection(("127.0.0.1", forwarded), timeout=2) as connection:
    if connection.recv(32) != b"host-loopback":
        raise SystemExit("forwarded host port did not respond")
try:
    socket.create_connection(("127.0.0.1", unforwarded), timeout=0.5)
except OSError:
    pass
else:
    raise SystemExit("unforwarded host port was reachable")
PY
FAKE_BIN="$(mktemp -d "${TMPDIR:-/tmp}/stx-no-unshare.XXXXXX")"
trap 'rm -rf "$FAKE_BIN"; cleanup' EXIT
cat >"$FAKE_BIN/unshare" <<'EOF'
#!/usr/bin/env bash
exit 127
EOF
chmod +x "$FAKE_BIN/unshare"
if PATH="$FAKE_BIN:$PATH" CI=true "$RUNNER" -- true >/tmp/stx-offline-netns-fail-closed.log 2>&1; then
  cat /tmp/stx-offline-netns-fail-closed.log
  printf '%s\n' '[offline-netns-test] fail-closed 检查未失败。' >&2
  exit 1
fi
printf '%s\n' '[offline-netns-test] 通过。'
