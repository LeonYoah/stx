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
WORK_DIR="$(mktemp -d)"
MOCK_PID=""

cleanup() {
  local rc=$?
  if declare -F stop_webhook_sink >/dev/null 2>&1; then
    stop_webhook_sink || true
  fi
  if [[ -n "$MOCK_PID" ]]; then
    kill "$MOCK_PID" 2>/dev/null || true
    wait "$MOCK_PID" 2>/dev/null || true
  fi
  rm -rf "$WORK_DIR"
  exit "$rc"
}
trap cleanup EXIT

cat >"$WORK_DIR/mock_server.py" <<'PY'
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

port_file = sys.argv[1]
state = {"channels": [], "folders": [], "flaky_frontend_hits": 0}

class Handler(BaseHTTPRequestHandler):
    def _send(self, code, payload, extra_headers=None):
        body = json.dumps(payload).encode("utf-8") if isinstance(payload, (dict, list)) else str(payload).encode("utf-8")
        self.send_response(code)
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, v)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _check_auth(self):
        return (
            self.headers.get("Authorization") == "Bearer test-ci-token-xyz"
            and self.headers.get("X-STX-Client") == "cli"
        )

    def do_GET(self):
        if self.path == "/":
            self.send_response(302)
            self.send_header("Location", "/login")
            self.end_headers()
            return
        if self.path == "/login":
            self._send(200, {"page": "login"})
            return
        if self.path in ("/flaky-frontend", "/flaky-frontend/"):
            state["flaky_frontend_hits"] += 1
            if state["flaky_frontend_hits"] <= 2:
                self._send(503, {"error_msg": "starting"})
            else:
                self._send(200, {"page": "ready"})
            return
        if self.path == "/api/v1/version":
            self._send(200, {"error_msg": "", "data": {"version": "1.9.0-ci.42"}})
            return
        if self.path == "/api/v1/missing-endpoint":
            self._send(404, {"error_msg": "not found"})
            return
        if self.path == "/api/v1/server-error":
            self._send(500, {"error_msg": "boom"})
            return
        if self.path == "/api/v1/monitoring/notification-channels":
            if not self._check_auth():
                self._send(401, {"error_msg": "unauthorized"})
                return
            self._send(200, {"error_msg": "", "data": {"channels": state["channels"]}})
            return
        self._send(404, {"error_msg": "unknown"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length).decode("utf-8") if length > 0 else "{}"
        data = json.loads(raw or "{}")
        if self.path == "/api/v1/monitoring/notification-channels":
            if not self._check_auth():
                self._send(401, {"error_msg": "unauthorized"})
                return
            item = {"id": len(state["channels"]) + 101, "name": data.get("name", "")}
            state["channels"].append(item)
            self._send(200, {"error_msg": "", "data": item})
            return
        if self.path == "/api/v1/sync/tasks":
            if not self._check_auth():
                self._send(401, {"error_msg": "unauthorized"})
                return
            item = {"id": len(state["folders"]) + 201, "name": data.get("name", "")}
            state["folders"].append(item)
            self._send(200, {"error_msg": "", "data": item})
            return
        self._send(404, {"error_msg": "unknown"})

    def log_message(self, *args):
        pass

srv = HTTPServer(("127.0.0.1", 0), Handler)
with open(port_file, "w", encoding="utf-8") as fh:
    fh.write(str(srv.server_address[1]))
srv.serve_forever()
PY

PORT_FILE="$WORK_DIR/server.port"
python3 "$WORK_DIR/mock_server.py" "$PORT_FILE" &
MOCK_PID=$!
for _ in $(seq 1 50); do
  [[ -s "$PORT_FILE" ]] && break
  sleep 0.1
done
[[ -s "$PORT_FILE" ]] || { echo "mock server failed to start" >&2; exit 1; }
SERVER_PORT="$(cat "$PORT_FILE")"

SINK_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()')"
CLOSED_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()')"

export XDG_CONFIG_HOME="$WORK_DIR/xdg"
mkdir -p "$XDG_CONFIG_HOME"

STUB_STX="$WORK_DIR/fake-stx"
cat >"$STUB_STX" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail

args=("$@")
joined=" $* "

if [[ "$joined" == *" --help "* ]]; then
  case "$*" in
    "whoami --help")
      echo "Usage: stx whoami [flags]"
      exit 0
      ;;
    "self-upgrade status --help")
      echo "Usage: stx self-upgrade status [flags]"
      exit 0
      ;;
    "monitoring notification-channel create --help")
      echo "Usage: stx monitoring [command]"
      exit 0
      ;;
    "monitoring notification-channel list --help")
      echo "Usage: stx monitoring notification-channel list [flags]"
      exit 0
      ;;
    "sync task create --help")
      echo "Usage: stx sync task create [flags]"
      exit 0
      ;;
    "sync tree --help")
      echo "Usage: stx sync tree [flags]"
      exit 0
      ;;
    *)
      echo "Usage: stx [command]"
      exit 0
      ;;
  esac
fi

if [[ "${args[0]:-}" == "login" ]]; then
  pw="$(cat)"
  [[ "$pw" == "super-secret-pw" ]] || { echo "invalid password" >&2; exit 1; }
  cfg_dir="${XDG_CONFIG_HOME}/stx"
  mkdir -p "$cfg_dir"
  cat >"$cfg_dir/config.yaml" <<'YAML'
current_namespace: ci
namespaces:
    default:
        server: http://127.0.0.1:17800
        token: "wrong-default-token"
    ci:
        server: http://127.0.0.1:17800
        token: "test-ci-token-xyz"
YAML
  echo '{"data":{"username":"admin"}}'
  exit 0
fi

if [[ "${args[0]:-}" == "whoami" ]]; then
  echo '{"data":{"username":"admin"}}'
  exit 0
fi

if [[ "${args[0]:-}" == "self-upgrade" && "${args[1]:-}" == "status" ]]; then
  echo '{"data":{"deployment_type":"kubernetes","current_version":"1.9.0-ci.42"}}'
  exit 0
fi

if [[ "${args[0]:-}" == "monitoring" && "${args[1]:-}" == "notification-channel" && "${args[2]:-}" == "list" ]]; then
  echo '{"data":{"channels":[{"id":101,"name":"ci-upgrade-channel"}]}}'
  exit 0
fi

if [[ "${args[0]:-}" == "sync" && "${args[1]:-}" == "task" && "${args[2]:-}" == "create" ]]; then
  if [[ "$joined" != *" --confirmation-id conf-xyz-789 "* ]]; then
    echo "warning: operation requires confirmation" >&2
    echo '{"event":"confirmation_required","confirmation_id":"conf-xyz-789"}' >&2
    exit 1
  fi
  echo '{"data":{"id":202,"name":"ci-upgrade-folder"}}'
  exit 0
fi

if [[ "${args[0]:-}" == "sync" && "${args[1]:-}" == "tree" ]]; then
  echo '{"data":{"items":[{"id":202,"name":"ci-upgrade-folder","children":[]}]}}'
  exit 0
fi

echo "unexpected stub invocation: $*" >&2
exit 1
EOF
chmod +x "$STUB_STX"

LOG_PREFIX="test-common"
STX="$STUB_STX"
CLI_NS="ci"
SERVER_URL="http://127.0.0.1:${SERVER_PORT}"
API_BASE="${SERVER_URL}/api/v1"
FRONTEND_URL="${SERVER_URL}"
ADMIN_PASSWORD="super-secret-pw"
SINK_LOG="$WORK_DIR/sink.log"
WAIT_POLL_INTERVAL=1

# shellcheck source=scripts/lib/upgrade-verify-common.sh
source "$SCRIPT_DIR/lib/upgrade-verify-common.sh"

assert_eq() {
  local label="$1" actual="$2" expected="$3"
  if [[ "$actual" != "$expected" ]]; then
    echo "[FAIL] $label: got '$actual', want '$expected'" >&2
    exit 1
  fi
  echo "[PASS] $label"
}

cli_login
assert_eq "cli_token parses ci namespace with 4-space YAML" "$(cli_token)" "test-ci-token-xyz"

cli_has whoami || { echo "[FAIL] cli_has whoami should succeed" >&2; exit 1; }
echo "[PASS] cli_has positive match"

if cli_has monitoring notification-channel create; then
  echo "[FAIL] cli_has should reject cobra parent-help fallback" >&2
  exit 1
fi
echo "[PASS] cli_has rejects cobra fallback"

out=""
cli_call out sync task create --name "$FOLDER_NAME" --type folder --mode streaming --confirm
assert_eq "cli_call retries on confirmation_required" "$(jq -r '.data.id' <<<"$out")" "202"

assert_eq "api_status 200" "$(api_status GET "/version")" "200"
assert_eq "api_status 404 without 404000 suffix" "$(api_status GET "/missing-endpoint")" "404"
assert_eq "api_status 500" "$(api_status GET "/server-error")" "500"

saved_api_base="$API_BASE"
API_BASE="http://127.0.0.1:${CLOSED_PORT}/api/v1"
assert_eq "api_status unreachable returns 000" "$(api_status GET "/version")" "000"
API_BASE="$saved_api_base"

wait_for_version "1.9.0-ci.42" 10
wait_for_version "v1.9.0-ci.42" 10
echo "[PASS] wait_for_version accepts normalized and v-prefixed versions"

wait_for_frontend "http://127.0.0.1:${SERVER_PORT}/flaky-frontend" 10
echo "[PASS] wait_for_frontend retries until HTTP 200"

if wait_for_frontend "http://127.0.0.1:${CLOSED_PORT}" 1; then
  echo "[FAIL] wait_for_frontend should return non-zero when port is closed" >&2
  exit 1
fi
echo "[PASS] wait_for_frontend returns non-zero on timeout"

start_webhook_sink "$SINK_PORT" "$SINK_LOG"
curl -fsS -X POST -d '{"probe":true}' "http://127.0.0.1:${SINK_PORT}/notify" >/dev/null
grep -q '"path": "/notify"' "$SINK_LOG" || { echo "[FAIL] webhook sink did not record request" >&2; exit 1; }
echo "[PASS] start_webhook_sink records POST payload"
stop_webhook_sink

seed_common_data "http://127.0.0.1:${SINK_PORT}/notify"
assert_eq "seed_common_data channel seeded via API fallback" "$SEEDED_CHANNEL" "true"
assert_eq "seed_common_data folder seeded via CLI with confirmation retry" "$SEEDED_FOLDER" "true"

resp="$(api_call GET "/monitoring/notification-channels")"
assert_eq "api_call carries auth headers and sees seeded channel" \
  "$(jq -r --arg n "$CHANNEL_NAME" '[.data.channels[] | select(.name==$n)] | length' <<<"$resp")" "1"

FAILED_ASSERTS=()
assert_common_post_upgrade "1.9.0-ci.42" "$FRONTEND_URL"
assert_eq "assert_common_post_upgrade passes with zero failures" "${#FAILED_ASSERTS[@]}" "0"

FAILED_ASSERTS=()
assert_common_post_upgrade "9.9.9" "$FRONTEND_URL"
assert_eq "assert_common_post_upgrade records version mismatch failure" "${FAILED_ASSERTS[0]:-}" "version==9.9.9"

echo "[OK] all upgrade-verify-common offline tests passed"
