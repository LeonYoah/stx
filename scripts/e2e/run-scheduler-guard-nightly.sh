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
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"

DS_VERSION="${E2E_DS_VERSION:-3.2.2}"
SCENARIOS="${E2E_SCENARIOS:-all}"
SEATUNNEL_VERSION="${E2E_SEATUNNEL_VERSION:-3.0.0}"
SEATUNNEL_DIR_SRC="${E2E_SEATUNNEL_DIR:-}"
PACKAGE_CACHE_DIR="${E2E_SEATUNNEL_PACKAGE_CACHE_DIR:-${E2E_INSTALLER_REAL_PACKAGE_CACHE_DIR:-${ROOT_DIR}/tmp/e2e-package-cache}}"
SEATUNNEL_CI_RELEASE_TAG="${E2E_SEATUNNEL_CI_RELEASE_TAG:-ci-seatunnel-packages}"
SEATUNNEL_CI_RELEASE_REPO="${E2E_SEATUNNEL_CI_RELEASE_REPO:-LeonYoah/stx}"
KEEP_ARTIFACTS="${E2E_KEEP_ARTIFACTS:-0}"
ARTIFACTS_DIR="${E2E_ARTIFACTS_DIR:-}"
DS_SKIP_PULL="${E2E_DS_SKIP_PULL:-0}"
TENANT_USER="${E2E_DS_TENANT_USER:-stxds}"

case "${DS_VERSION}" in
  3.1.9|3.2.2) ;;
  *)
    echo "unsupported E2E_DS_VERSION=${DS_VERSION} (expected 3.1.9 or 3.2.2)" >&2
    exit 2
    ;;
esac

case "${SCENARIOS}" in
  all|stop|lifecycle|edge|fault) ;;
  *)
    echo "unsupported E2E_SCENARIOS=${SCENARIOS} (expected all, stop, lifecycle, edge, or fault)" >&2
    exit 2
    ;;
esac

RUN_ID="$(date +%s)-$$"
if [[ -n "${E2E_WORK_DIR:-}" ]]; then
  WORK_DIR="${E2E_WORK_DIR}"
  mkdir -p "${WORK_DIR}"
else
  WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/stx-ds-guard-e2e.XXXXXX")"
fi
WORK_DIR="$(cd "${WORK_DIR}" && pwd -P)"

DS_IMAGE="${E2E_DS_IMAGE:-apache/dolphinscheduler-standalone-server:${DS_VERSION}}"
DS_CONTAINER_NAME="${E2E_DS_CONTAINER_NAME:-stx-ds-guard-${DS_VERSION//./}-${RUN_ID}}"

HOST_OS="$(uname -s)"
if [[ "${HOST_OS}" == "Darwin" ]]; then
  NETWORK_MODE="${E2E_DS_NETWORK_MODE:-bridge}"
else
  NETWORK_MODE="${E2E_DS_NETWORK_MODE:-host}"
fi

pick_free_port() {
  local start_port="$1"
  python3 - "${start_port}" <<'PY'
import socket
import sys

start = int(sys.argv[1])
for port in range(start, start + 500):
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        try:
            sock.bind(("0.0.0.0", port))
        except OSError:
            continue
        print(port)
        sys.exit(0)
raise SystemExit("no free port found")
PY
}

resolve_docker_arch() {
  local raw
  raw="$(docker info --format '{{.Architecture}}' 2>/dev/null || uname -m)"
  case "${raw}" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *)
      echo "unsupported docker architecture: ${raw}" >&2
      return 1
      ;;
  esac
}

resolve_java_home() {
  if [[ -n "${E2E_JAVA_HOME:-}" && -x "${E2E_JAVA_HOME}/bin/java" ]]; then
    echo "${E2E_JAVA_HOME}"
    return 0
  fi
  if [[ -n "${JAVA_HOME:-}" && -x "${JAVA_HOME}/bin/java" ]]; then
    echo "${JAVA_HOME}"
    return 0
  fi
  local java_bin
  java_bin="$(command -v java || true)"
  if [[ -z "${java_bin}" ]]; then
    echo "java is required to run standalone SeaTunnel" >&2
    return 1
  fi
  python3 - "${java_bin}" <<'PY'
import os
import sys

real = os.path.realpath(sys.argv[1])
print(os.path.dirname(os.path.dirname(real)))
PY
}

download_seatunnel_tarball() {
  local version="$1"
  local cache_dir="$2"
  local file_name="apache-seatunnel-${version}-bin.tar.gz"
  local final_path="${cache_dir}/${file_name}"
  mkdir -p "${cache_dir}"
  if [[ -f "${final_path}" ]]; then
    echo "${final_path}"
    return 0
  fi
  local temp_path="${final_path}.tmp.$$"
  local urls=(
    "https://github.com/${SEATUNNEL_CI_RELEASE_REPO}/releases/download/${SEATUNNEL_CI_RELEASE_TAG}/${file_name}"
    "https://mirrors.aliyun.com/apache/seatunnel/${version}/${file_name}"
    "https://mirrors.huaweicloud.com/apache/seatunnel/${version}/${file_name}"
    "https://archive.apache.org/dist/seatunnel/${version}/${file_name}"
  )
  local url
  for url in "${urls[@]}"; do
    echo "[nightly-guard] downloading ${url}" >&2
    rm -f "${temp_path}"
    if curl -fL \
      --retry 2 \
      --retry-all-errors \
      --retry-delay 2 \
      --connect-timeout 20 \
      --max-time 480 \
      -o "${temp_path}" \
      "${url}" && tar -tzf "${temp_path}" >/dev/null; then
      mv "${temp_path}" "${final_path}"
      echo "${final_path}"
      return 0
    fi
    rm -f "${temp_path}"
  done
  echo "failed to download ${file_name} from release and mirrors" >&2
  return 1
}

kill_pid_file() {
  local pid_file="$1"
  if [[ ! -f "${pid_file}" ]]; then
    return 0
  fi
  local pid
  pid="$(cat "${pid_file}" 2>/dev/null || true)"
  if [[ -z "${pid}" ]]; then
    return 0
  fi
  kill -TERM "${pid}" >/dev/null 2>&1 || true
  local i
  for i in $(seq 1 20); do
    if ! kill -0 "${pid}" >/dev/null 2>&1; then
      break
    fi
    sleep 0.25
  done
  kill -KILL "${pid}" >/dev/null 2>&1 || true
}

cleanup() {
  local exit_code=$?
  set +e
  if [[ -n "${ENGINE_HTTP_PORT:-}" ]]; then
    python3 - "${ENGINE_HTTP_PORT}" <<'PY' >/dev/null 2>&1 || true
import json
import sys
import urllib.request

base = f"http://127.0.0.1:{sys.argv[1]}"
try:
    with urllib.request.urlopen(base + "/running-jobs", timeout=3) as resp:
        jobs = json.loads(resp.read().decode("utf-8"))
    if isinstance(jobs, list):
        for item in jobs:
            jid = item.get("jobId")
            if jid:
                req = urllib.request.Request(
                    base + "/stop-job",
                    data=json.dumps({"jobId": str(jid), "isStopWithSavePoint": False}).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                try:
                    urllib.request.urlopen(req, timeout=5).read()
                except Exception:
                    pass
except Exception:
    pass
PY
  fi
  E2E_DS_CONTAINER_NAME="${DS_CONTAINER_NAME}" bash "${SCRIPT_DIR}/ds-standalone.sh" stop >/dev/null 2>&1 || true
  kill_pid_file "${WORK_DIR}/run/stx-agent.pid"
  kill_pid_file "${WORK_DIR}/run/stx-server.pid"
  kill_pid_file "${WORK_DIR}/run/seatunnel.pid"
  if [[ -n "${WORK_DIR}" ]]; then
    pkill -f "${WORK_DIR}/seatunnel/dist" >/dev/null 2>&1 || true
  fi
  if [[ -n "${ARTIFACTS_DIR}" && -d "${WORK_DIR}" ]]; then
    mkdir -p "${ARTIFACTS_DIR}"
    cp -R "${WORK_DIR}/evidence" "${ARTIFACTS_DIR}/" >/dev/null 2>&1 || true
    cp -R "${WORK_DIR}/logs" "${ARTIFACTS_DIR}/" >/dev/null 2>&1 || true
  fi
  if [[ "${KEEP_ARTIFACTS}" != "1" && -n "${WORK_DIR}" ]]; then
    rm -rf "${WORK_DIR}" >/dev/null 2>&1 || true
  fi
  exit "${exit_code}"
}

trap cleanup EXIT

mkdir -p \
  "${WORK_DIR}/bin" \
  "${WORK_DIR}/config" \
  "${WORK_DIR}/data" \
  "${WORK_DIR}/agent" \
  "${WORK_DIR}/logs" \
  "${WORK_DIR}/run" \
  "${WORK_DIR}/storage/packages" \
  "${WORK_DIR}/storage/plugins" \
  "${WORK_DIR}/storage/temp" \
  "${WORK_DIR}/seatunnel/checkpoint" \
  "${WORK_DIR}/evidence" \
  "${WORK_DIR}/home" \
  "${WORK_DIR}/xdg/config" \
  "${WORK_DIR}/xdg/cache" \
  "${WORK_DIR}/xdg/data" \
  "${WORK_DIR}/xdg/state"

DOCKER_ARCH="$(resolve_docker_arch)"
RESOLVED_JAVA_HOME="$(resolve_java_home)"
echo "[nightly-guard] ds=${DS_VERSION} scenarios=${SCENARIOS} seatunnel=${SEATUNNEL_VERSION} host=${HOST_OS} docker_arch=${DOCKER_ARCH} network=${NETWORK_MODE} work_dir=${WORK_DIR}"

STX_SERVER_BIN="${E2E_STX_SERVER_BIN:-${WORK_DIR}/bin/stx}"
STX_AGENT_BIN="${E2E_STX_AGENT_BIN:-${WORK_DIR}/bin/stx-agent}"
LINUX_STX_BIN="${E2E_STX_CLI_BIN:-${WORK_DIR}/bin/stx-linux-${DOCKER_ARCH}}"

if [[ ! -x "${STX_SERVER_BIN}" ]]; then
  echo "[nightly-guard] building host stx binary"
  (cd "${ROOT_DIR}" && go build -o "${STX_SERVER_BIN}" .)
fi
if [[ ! -x "${STX_AGENT_BIN}" ]]; then
  echo "[nightly-guard] building host stx-agent binary"
  (cd "${ROOT_DIR}/agent" && go build -o "${STX_AGENT_BIN}" ./cmd)
fi
if [[ ! -x "${LINUX_STX_BIN}" ]]; then
  echo "[nightly-guard] building linux/${DOCKER_ARCH} static stx CLI binary"
  (cd "${ROOT_DIR}" && CGO_ENABLED=0 GOOS=linux GOARCH="${DOCKER_ARCH}" go build -o "${LINUX_STX_BIN}" .)
fi

SEATUNNEL_HOME="${WORK_DIR}/seatunnel/dist"
if [[ -n "${SEATUNNEL_DIR_SRC}" ]]; then
  if [[ ! -d "${SEATUNNEL_DIR_SRC}" ]]; then
    echo "E2E_SEATUNNEL_DIR does not exist: ${SEATUNNEL_DIR_SRC}" >&2
    exit 1
  fi
  cp -R "${SEATUNNEL_DIR_SRC}" "${SEATUNNEL_HOME}"
else
  tarball="$(download_seatunnel_tarball "${SEATUNNEL_VERSION}" "${PACKAGE_CACHE_DIR}")"
  mkdir -p "${WORK_DIR}/seatunnel/extract"
  tar -xzf "${tarball}" -C "${WORK_DIR}/seatunnel/extract"
  extracted="$(find "${WORK_DIR}/seatunnel/extract" -mindepth 1 -maxdepth 1 -type d | head -n 1)"
  if [[ -z "${extracted}" ]]; then
    echo "failed to locate extracted SeaTunnel directory from ${tarball}" >&2
    exit 1
  fi
  mv "${extracted}" "${SEATUNNEL_HOME}"
fi

STX_HTTP_PORT="$(pick_free_port "${E2E_STX_HTTP_PORT:-27740}")"
STX_GRPC_PORT="$(pick_free_port "$((STX_HTTP_PORT + 200))")"
PROXY_PORT="$(pick_free_port "$((STX_GRPC_PORT + 200))")"
ENGINE_HTTP_PORT="$(pick_free_port "$((PROXY_PORT + 200))")"
ENGINE_HZ_PORT="$(pick_free_port "$((ENGINE_HTTP_PORT + 200))")"
DS_PORT="$(pick_free_port "${E2E_DS_PORT:-22345}")"
DS_ALERT_PORT="$(pick_free_port "$((DS_PORT + 500))")"

echo "[nightly-guard] ports: stx=${STX_HTTP_PORT} grpc=${STX_GRPC_PORT} proxy=${PROXY_PORT} engine_http=${ENGINE_HTTP_PORT} engine_hz=${ENGINE_HZ_PORT} ds=${DS_PORT} ds_alert=${DS_ALERT_PORT}"

cat >"${SEATUNNEL_HOME}/config/hazelcast.yaml" <<EOF
hazelcast:
  cluster-name: stx-ds-guard-${RUN_ID}
  network:
    rest-api:
      enabled: false
      endpoint-groups:
        CLUSTER_WRITE:
          enabled: true
        DATA:
          enabled: true
    join:
      tcp-ip:
        enabled: true
        member-list:
          - 127.0.0.1:${ENGINE_HZ_PORT}
    port:
      auto-increment: false
      port: ${ENGINE_HZ_PORT}
  properties:
    hazelcast.invocation.max.retry.count: 20
    hazelcast.tcp.join.port.try.count: 30
    hazelcast.logging.type: log4j2
EOF

cat >"${SEATUNNEL_HOME}/config/seatunnel.yaml" <<EOF
seatunnel:
  engine:
    classloader-cache-mode: true
    history-job-expire-minutes: 1440
    backup-count: 1
    queue-type: blockingqueue
    print-execution-info-interval: 60
    print-job-metrics-info-interval: 60
    slot-service:
      dynamic-slot: true
    checkpoint:
      interval: 10000
      timeout: 60000
      storage:
        type: hdfs
        max-retained: 3
        plugin-config:
          namespace: ${WORK_DIR}/seatunnel/checkpoint
          storage.type: hdfs
          fs.defaultFS: file:///
    telemetry:
      metric:
        enabled: false
      logs:
        scheduled-deletion-enable: true
    http:
      enable-http: true
      port: ${ENGINE_HTTP_PORT}
      enable-dynamic-port: false
EOF

echo "[nightly-guard] starting standalone SeaTunnel"
env JAVA_HOME="${RESOLVED_JAVA_HOME}" PATH="${RESOLVED_JAVA_HOME}/bin:${PATH}" \
  nohup "${SEATUNNEL_HOME}/bin/seatunnel-cluster.sh" \
  >"${WORK_DIR}/logs/seatunnel.out" 2>&1 </dev/null &
echo "$!" >"${WORK_DIR}/run/seatunnel.pid"

for i in $(seq 1 90); do
  if curl --noproxy '*' -fsS "http://127.0.0.1:${ENGINE_HTTP_PORT}/overview" >/dev/null 2>&1; then
    echo "[nightly-guard] SeaTunnel ready on 127.0.0.1:${ENGINE_HTTP_PORT}"
    break
  fi
  if [[ "${i}" -eq 90 ]]; then
    echo "[nightly-guard] SeaTunnel failed to become ready" >&2
    tail -n 80 "${WORK_DIR}/logs/seatunnel.out" >&2 || true
    exit 1
  fi
  sleep 1
done

cat >"${WORK_DIR}/config/config.yaml" <<EOF
app:
  app_name: "STX"
  env: "testing"
  addr: "127.0.0.1:${STX_HTTP_PORT}"
  external_url: "http://127.0.0.1:${STX_HTTP_PORT}"
  console_url: "http://127.0.0.1:${STX_HTTP_PORT}"
  display_timezone: "Asia/Shanghai"
  session_cookie_name: "stx_guard_nightly_session"
  session_secret: "stx-guard-nightly-secret-${RUN_ID}"
  session_age: 86400
  session_secure: false
  session_http_only: true
  api_prefix: "/api"
auth:
  default_admin_username: "admin"
  default_admin_password: "nightly-e2e-admin-password"
  bcrypt_cost: 10
sync:
  preview_data_ttl_minutes: 60
  job_reconciler_interval_seconds: 3
  submit_timeout_seconds: 300
  stop_timeout_seconds: 300
  external_job_discovery_enabled: true
  external_job_discovery_interval_seconds: 60
  external_job_discovery_max_new_per_round: 200
  job_reconciler_cluster_concurrency: 4
  job_reconciler_max_backoff_seconds: 120
  engine_request_timeout_seconds: 15
  submit_rate_limit_per_cluster: 30
  submit_burst_per_cluster: 60
database:
  enabled: true
  type: "sqlite"
  sqlite_path: "${WORK_DIR}/data/stx.db"
  legacy_timezone: "UTC"
  log_level: "warn"
grpc:
  enabled: true
  port: ${STX_GRPC_PORT}
  tls_enabled: false
  max_recv_msg_size: 16
  max_send_msg_size: 16
  heartbeat_interval: 3
  heartbeat_timeout: 15
storage:
  base_dir: "${WORK_DIR}/storage"
  packages_dir: "${WORK_DIR}/storage/packages"
  plugins_dir: "${WORK_DIR}/storage/plugins"
  temp_dir: "${WORK_DIR}/storage/temp"
  max_package_size: 20480
  cleanup_interval_hours: 24
log:
  level: "info"
  format: "text"
  output: "file"
  file_path: "${WORK_DIR}/logs/stx.log"
  max_size: 20
  max_age: 7
  max_backups: 2
  compress: false
telemetry:
  enabled: false
  endpoint: ""
observability:
  enabled: false
EOF

ln -sf "${WORK_DIR}/config/config.yaml" "${WORK_DIR}/config.yaml"

echo "[nightly-guard] starting STX server"
(
  cd "${WORK_DIR}"
  env \
    HOME="${WORK_DIR}/home" \
    XDG_CONFIG_HOME="${WORK_DIR}/xdg/config" \
    XDG_CACHE_HOME="${WORK_DIR}/xdg/cache" \
    XDG_DATA_HOME="${WORK_DIR}/xdg/data" \
    XDG_STATE_HOME="${WORK_DIR}/xdg/state" \
    nohup "${STX_SERVER_BIN}" server \
    >"${WORK_DIR}/logs/stx-server.out" 2>&1 </dev/null &
  echo "$!" >"${WORK_DIR}/run/stx-server.pid"
)

for i in $(seq 1 60); do
  if curl --noproxy '*' -fsS "http://127.0.0.1:${STX_HTTP_PORT}/api/v1/health" >/dev/null 2>&1; then
    echo "[nightly-guard] STX server ready on 127.0.0.1:${STX_HTTP_PORT}"
    break
  fi
  if [[ "${i}" -eq 60 ]]; then
    echo "[nightly-guard] STX server failed to become ready" >&2
    tail -n 80 "${WORK_DIR}/logs/stx-server.out" >&2 || true
    exit 1
  fi
  sleep 1
done

cat >"${WORK_DIR}/agent/config.yaml" <<EOF
agent:
  id: "e2e-ds-guard-${RUN_ID}"
  host_id: 1
  ip: "127.0.0.1"
control_plane:
  addresses:
    - "127.0.0.1:${STX_GRPC_PORT}"
  tls:
    enabled: false
    cert_file: ""
    key_file: ""
    ca_file: ""
  token: ""
heartbeat:
  interval: 2s
log:
  level: info
  format: console
  file: "${WORK_DIR}/logs/stx-agent.log"
  max_size: 10
  max_backups: 2
  max_age: 1
seatunnel:
  install_dir: "${SEATUNNEL_HOME}"
  package_dir: "${WORK_DIR}/storage/packages"
EOF

if [[ "${DS_SKIP_PULL}" != "1" ]] && ! docker image inspect "${DS_IMAGE}" >/dev/null 2>&1; then
  echo "[nightly-guard] pulling ${DS_IMAGE}"
  docker pull "${DS_IMAGE}"
fi

echo "[nightly-guard] starting DolphinScheduler ${DS_VERSION}"
E2E_DS_CONTAINER_NAME="${DS_CONTAINER_NAME}" \
E2E_DS_IMAGE="${DS_IMAGE}" \
E2E_STX_CLI_BIN="${LINUX_STX_BIN}" \
E2E_DS_PORT="${DS_PORT}" \
E2E_DS_ALERT_RPC_PORT="${DS_ALERT_PORT}" \
E2E_STX_DISABLE_JOB_GUARD=0 \
E2E_DS_ENSURE_PSTREE=1 \
E2E_DS_TENANT_USER="${TENANT_USER}" \
E2E_DS_NETWORK_MODE="${NETWORK_MODE}" \
  bash "${SCRIPT_DIR}/ds-standalone.sh" start

if [[ "${NETWORK_MODE}" == "host" ]]; then
  PROXY_LISTEN_HOST="127.0.0.1"
  WORKER_STX_SERVER="http://127.0.0.1:${PROXY_PORT}"
else
  PROXY_LISTEN_HOST="0.0.0.0"
  WORKER_STX_SERVER="http://host.docker.internal:${PROXY_PORT}"
fi

python3 "${SCRIPT_DIR}/scheduler_guard_nightly.py" \
  --work-dir "${WORK_DIR}" \
  --stx-bin "${STX_SERVER_BIN}" \
  --agent-bin "${STX_AGENT_BIN}" \
  --agent-config "${WORK_DIR}/agent/config.yaml" \
  --stx-config "${WORK_DIR}/config/config.yaml" \
  --stx-http-port "${STX_HTTP_PORT}" \
  --proxy-listen-host "${PROXY_LISTEN_HOST}" \
  --proxy-port "${PROXY_PORT}" \
  --worker-stx-server "${WORKER_STX_SERVER}" \
  --engine-http-port "${ENGINE_HTTP_PORT}" \
  --engine-hz-port "${ENGINE_HZ_PORT}" \
  --seatunnel-home "${SEATUNNEL_HOME}" \
  --seatunnel-version "${SEATUNNEL_VERSION}" \
  --ds-version "${DS_VERSION}" \
  --ds-base-url "http://127.0.0.1:${DS_PORT}/dolphinscheduler" \
  --ds-container "${DS_CONTAINER_NAME}" \
  --tenant-user "${TENANT_USER}" \
  --scenarios "${SCENARIOS}"
