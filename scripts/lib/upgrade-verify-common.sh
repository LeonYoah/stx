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
# shellcheck shell=bash

LOG_PREFIX="${LOG_PREFIX:-ci-upgrade}"
STX="${STX:-stx}"
CLI_NS="${CLI_NS:-ci}"
SERVER_URL="${SERVER_URL:-http://127.0.0.1:17800}"
API_BASE="${API_BASE:-${SERVER_URL%/}/api/v1}"
FRONTEND_URL="${FRONTEND_URL:-http://127.0.0.1:17880}"
ADMIN_USER="${ADMIN_USER:-admin}"
ADMIN_PASSWORD="${ADMIN_PASSWORD:-}"
SINK_PORT="${SINK_PORT:-18999}"
SINK_PID="${SINK_PID:-}"
CHANNEL_NAME="${CHANNEL_NAME:-ci-upgrade-channel}"
FOLDER_NAME="${FOLDER_NAME:-ci-upgrade-folder}"
SEEDED_CHANNEL="${SEEDED_CHANNEL:-false}"
SEEDED_FOLDER="${SEEDED_FOLDER:-false}"
WAIT_POLL_INTERVAL="${WAIT_POLL_INTERVAL:-3}"

if ! declare -p FAILED_ASSERTS >/dev/null 2>&1; then
  FAILED_ASSERTS=()
fi

log() {
  echo "[${LOG_PREFIX}] $*"
}

notice() {
  if [[ -n "${GITHUB_ACTIONS:-}" ]]; then
    echo "::notice::$*"
  else
    echo "[${LOG_PREFIX}][notice] $*"
  fi
}

die() {
  echo "[${LOG_PREFIX}][ERROR] $*" >&2
  exit 1
}

require_cmds() {
  local missing=()
  local cmd
  for cmd in "$@"; do
    command -v "$cmd" >/dev/null 2>&1 || missing+=("$cmd")
  done
  ((${#missing[@]} == 0)) || die "missing required commands: ${missing[*]}"
}

assert_true() {
  local name="$1"
  shift
  if "$@"; then
    log "  PASS $name"
  else
    log "  FAIL $name"
    FAILED_ASSERTS+=("$name")
  fi
}

version_equals() {
  local actual="${1:-}"
  local expected="${2:-}"
  [[ -n "$actual" && -n "$expected" && "${actual#v}" == "${expected#v}" ]]
}

cli_config_path() {
  echo "${XDG_CONFIG_HOME:-$HOME/.config}/stx/config.yaml"
}

run_in_service_netns() {
  if [[ -n "${OFFLINE_NETNS_NAME:-}" ]]; then
    local orig_uid="$(id -u)"
    local orig_gid="$(id -g)"
    local orig_home="${HOME:-}"
    local orig_path="${PATH:-}"
    local env_args=("PATH=$orig_path" "HOME=$orig_home")
    if [[ -n "${XDG_CONFIG_HOME:-}" ]]; then
      env_args+=("XDG_CONFIG_HOME=$XDG_CONFIG_HOME")
    fi
    sudo -n -E ip netns exec "$OFFLINE_NETNS_NAME" env "${env_args[@]}" \
      setpriv --reuid="$orig_uid" --regid="$orig_gid" --init-groups "$@"
  else
    "$@"
  fi
}

cli_has() {
  local out
  out="$(run_in_service_netns "$STX" "$@" --help 2>/dev/null)" || return 1
  grep -qF "stx $*" <<<"$out"
}

cli_call() {
  local outvar="$1"
  shift
  local work="${WORK_DIR:-/tmp}"
  local out_file="$work/cli-out.json"
  local err_file="$work/cli-err.ndjson"
  : >"$out_file"
  : >"$err_file"
  if run_in_service_netns "$STX" "$@" --namespace "$CLI_NS" >"$out_file" 2>"$err_file"; then
    printf -v "$outvar" '%s' "$(cat "$out_file")"
    return 0
  fi
  local conf_id
  conf_id="$(jq -Rr 'fromjson? | select(.event? == "confirmation_required") | .confirmation_id // empty' "$err_file" 2>/dev/null | head -1)"
  if [[ -n "$conf_id" ]]; then
    notice "server requested one-time confirmation ($conf_id); retrying with --confirmation-id"
    if run_in_service_netns "$STX" "$@" --namespace "$CLI_NS" --confirmation-id "$conf_id" >"$out_file" 2>>"$err_file"; then
      printf -v "$outvar" '%s' "$(cat "$out_file")"
      return 0
    fi
  fi
  cat "$err_file" >&2 || true
  return 1
}

cli_token() {
  local cfg
  cfg="$(cli_config_path)"
  [[ -f "$cfg" ]] || return 0
  python3 - "$cfg" "$CLI_NS" <<'PY'
import sys

path, ns = sys.argv[1], sys.argv[2]
lines = []
with open(path, encoding="utf-8") as fh:
    for raw in fh:
        stripped = raw.strip()
        if stripped and not stripped.startswith("#"):
            lines.append((len(raw) - len(raw.lstrip()), stripped))
i = next((k for k, (ind, t) in enumerate(lines) if ind == 0 and t.startswith("namespaces:")), None)
if i is None:
    sys.exit(0)
base = lines[i][0]
j = i + 1
while j < len(lines):
    ind, text = lines[j]
    if ind <= base:
        break
    if text.endswith(":") and text[:-1].strip().strip('"').strip("'") == ns:
        k = j + 1
        while k < len(lines) and lines[k][0] > ind:
            child = lines[k][1]
            if child.startswith("token:"):
                print(child.split(":", 1)[1].strip().strip('"').strip("'"))
                sys.exit(0)
            k += 1
        break
    j += 1
PY
}

api_call() {
  local method="$1"
  local path="$2"
  shift 2
  run_in_service_netns curl -fsS -X "$method" \
    -H "Authorization: Bearer $(cli_token)" \
    -H "X-STX-Client: cli" \
    -H 'Content-Type: application/json' \
    "$@" "${API_BASE}${path}"
}

api_status() {
  local method="$1"
  local path="$2"
  local payload="${3:-}"
  local args=(
    -sS -o /dev/null -w '%{http_code}' -X "$method"
    -H "Authorization: Bearer $(cli_token)"
    -H "X-STX-Client: cli"
  )
  if [[ -n "$payload" ]]; then
    args+=(-H 'Content-Type: application/json' -d "$payload")
  fi
  local code
  code="$(run_in_service_netns curl "${args[@]}" "${API_BASE}${path}" 2>/dev/null || true)"
  echo "${code:-000}"
}

wait_for_version() {
  local expected="$1"
  local timeout="${2:-240}"
  local start now version
  start="$(date +%s)"
  while true; do
    version="$(run_in_service_netns curl -fsS --connect-timeout 3 "${API_BASE}/version" 2>/dev/null | jq -r '.data.version // empty' 2>/dev/null || true)"
    if [[ -n "$expected" ]]; then
      if version_equals "$version" "$expected"; then
        log "server reports version $version"
        return 0
      fi
    elif [[ -n "$version" ]]; then
      log "server reports version $version"
      return 0
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || die "timed out waiting for version=${expected:-any} (last seen: ${version:-none})"
    sleep "$WAIT_POLL_INTERVAL"
  done
}

wait_for_frontend() {
  local url="${1:-$FRONTEND_URL}"
  local timeout="${2:-60}"
  local start now code
  start="$(date +%s)"
  while true; do
    code="$(run_in_service_netns curl -sS --connect-timeout 3 -o /dev/null -w '%{http_code}' -L "${url%/}/" 2>/dev/null || true)"
    code="${code:-000}"
    if [[ "$code" == "200" ]]; then
      log "frontend ready at ${url%/}/ (HTTP 200)"
      return 0
    fi
    now="$(date +%s)"
    if ((now - start >= timeout)); then
      log "frontend not ready at ${url%/}/ within ${timeout}s (last HTTP ${code})"
      return 1
    fi
    sleep "$WAIT_POLL_INTERVAL"
  done
}

cli_login() {
  local password="${1:-$ADMIN_PASSWORD}"
  local user="${2:-$ADMIN_USER}"
  printf '%s' "$password" | run_in_service_netns "$STX" login \
    --server "$SERVER_URL" \
    --username "$user" \
    --password-stdin \
    --namespace "$CLI_NS" >/dev/null \
    || die "CLI login failed"
  [[ -n "$(cli_token)" ]] || die "CLI login did not persist a token for namespace $CLI_NS"
  log "logged in as $user via CLI (namespace $CLI_NS)"
}

cli_credentials_check() {
  local out
  cli_call out whoami >/dev/null || return 1
  cli_call out self-upgrade status >/dev/null || return 1
}

cli_credentials_ok() {
  local out
  cli_call out whoami >/dev/null || die "CLI credentials invalid (whoami failed)"
  cli_call out self-upgrade status >/dev/null || die "CLI credentials invalid (self-upgrade status failed)"
}

start_webhook_sink() {
  local port="${1:-$SINK_PORT}"
  local log_path="${2:-${SINK_LOG:-${WORK_DIR:-/tmp}/webhook-sink.log}}"
  local work="${WORK_DIR:-/tmp}"
  cat >"$work/sink.py" <<'PY'
import json
import os
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

log_path = sys.argv[2]
pid_path = sys.argv[3]
with open(pid_path, 'w', encoding='ascii') as fh:
    fh.write(str(os.getpid()))

class Sink(BaseHTTPRequestHandler):
    def _record(self):
        length = int(self.headers.get('Content-Length') or 0)
        body = self.rfile.read(length).decode('utf-8', 'replace')
        with open(log_path, 'a', encoding='utf-8') as fh:
            fh.write(json.dumps({'method': self.command, 'path': self.path, 'body': body}) + '\n')
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"ok":true}')

    do_POST = _record
    do_PUT = _record
    do_GET = _record

    def log_message(self, *args):
        pass

HTTPServer(('127.0.0.1', int(sys.argv[1])), Sink).serve_forever()
PY
  : >"$log_path"
  run_in_service_netns python3 "$work/sink.py" "$port" "$log_path" "$work/sink.pid" &
  SINK_PID=$!
  for _ in $(seq 1 30); do
    if run_in_service_netns curl -fsS -o /dev/null "http://127.0.0.1:${port}/ping" 2>/dev/null; then
      return 0
    fi
    sleep 1
  done
  die "webhook sink did not come up on port $port"
}

stop_webhook_sink() {
  local sink_python_pid=""
  local sink_pid_file="${WORK_DIR:-}/sink.pid"
  if [[ -f "$sink_pid_file" ]]; then
    sink_python_pid="$(cat "$sink_pid_file" 2>/dev/null || true)"
  fi
  if [[ -n "$sink_python_pid" ]]; then
    if [[ -n "${OFFLINE_NETNS_NAME:-}" ]]; then
      sudo -n kill "$sink_python_pid" 2>/dev/null || true
    else
      kill "$sink_python_pid" 2>/dev/null || true
    fi
  fi
  if [[ -n "${SINK_PID:-}" ]]; then
    if [[ -n "${OFFLINE_NETNS_NAME:-}" ]]; then
      sudo -n kill "$SINK_PID" 2>/dev/null || true
    else
      kill "$SINK_PID" 2>/dev/null || true
    fi
    wait "$SINK_PID" 2>/dev/null || true
    SINK_PID=""
  fi
}

seed_common_data() {
  local endpoint="${1:-${CHANNEL_ENDPOINT:-http://127.0.0.1:${SINK_PORT}/notify}}"
  local work="${WORK_DIR:-/tmp}"
  local out
  SEEDED_CHANNEL=false
  SEEDED_FOLDER=false

  jq -nc --arg name "$CHANNEL_NAME" --arg url "$endpoint" \
    '{name:$name,type:"webhook",enabled:true,endpoint:$url,description:"ci upgrade probe"}' \
    >"$work/channel.json"
  local cli_present=false
  cli_has monitoring notification-channel create && cli_present=true
  if [[ "$cli_present" == "true" ]] \
      && cli_call out monitoring notification-channel create --request-file "$work/channel.json" --confirm \
      && jq -e '.data.id' <<<"$out" >/dev/null; then
    SEEDED_CHANNEL=true
    log "channel seeded via CLI"
  fi
  if [[ "$SEEDED_CHANNEL" != "true" ]] \
      && api_call POST "/monitoring/notification-channels" -d @"$work/channel.json" | jq -e '.data.id' >/dev/null; then
    if [[ "$cli_present" == "true" ]]; then
      notice "CLI channel create failed on FROM; seeded via API fallback"
    else
      notice "installed CLI has no 'monitoring notification-channel create'; seeded via API fallback"
    fi
    SEEDED_CHANNEL=true
  fi
  [[ "$SEEDED_CHANNEL" == "true" ]] || notice "FROM does not accept notification channel creation; data-retention channel assert skipped"

  cli_present=false
  cli_has sync task create && cli_present=true
  if [[ "$cli_present" == "true" ]] \
      && cli_call out sync task create --name "$FOLDER_NAME" --type folder --mode streaming --confirm \
      && jq -e '.data.id' <<<"$out" >/dev/null; then
    SEEDED_FOLDER=true
    log "workbench folder seeded via CLI"
  fi
  if [[ "$SEEDED_FOLDER" != "true" ]] \
      && api_call POST "/sync/tasks" -d "$(jq -nc --arg name "$FOLDER_NAME" \
        '{name:$name,node_type:"folder",content_format:"hocon",content:"",mode:"streaming"}')" \
      | jq -e '.data.id' >/dev/null; then
    if [[ "$cli_present" == "true" ]]; then
      notice "CLI sync folder create failed on FROM; seeded via API fallback"
    else
      notice "installed CLI has no 'sync task create'; seeded folder via API fallback"
    fi
    SEEDED_FOLDER=true
  fi
  [[ "$SEEDED_FOLDER" == "true" ]] || notice "FROM does not accept workbench folder creation; folder assert skipped"
}

assert_common_post_upgrade() {
  local expected_version="${1:-${TARGET:-}}"
  local frontend_url="${2:-$FRONTEND_URL}"
  local out

  local version
  version="$(run_in_service_netns curl -fsS "${API_BASE}/version" 2>/dev/null | jq -r '.data.version // empty' 2>/dev/null || true)"
  assert_true "version==$expected_version" version_equals "$version" "$expected_version"

  local code
  code="$(run_in_service_netns curl -sS -o /dev/null -w '%{http_code}' -L "${frontend_url%/}/" 2>/dev/null || true)"
  code="${code:-000}"
  assert_true "frontend 200" [ "$code" = "200" ]

  assert_true "cli credentials survived upgrade" cli_credentials_check

  if [[ "$SEEDED_CHANNEL" == "true" ]]; then
    local found
    found="$(cli_call out monitoring notification-channel list \
      && jq -r --arg n "$CHANNEL_NAME" '[.data.channels[]? // .data.items[]? | select(.name==$n)] | length' <<<"$out")" \
      || found=0
    assert_true "channel preserved" [ "$found" -ge 1 ]
  fi
  if [[ "$SEEDED_FOLDER" == "true" ]]; then
    local found
    found="$(cli_call out sync tree \
      && jq -r --arg n "$FOLDER_NAME" '[.. | objects | select(.name? == $n)] | length' <<<"$out")" \
      || found=0
    assert_true "workbench folder preserved" [ "$found" -ge 1 ]
  fi
}
