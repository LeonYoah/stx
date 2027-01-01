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

CMD="${1:-}"
NAME="${E2E_DS_CONTAINER_NAME:-stx-ds-e2e-scheduler}"
IMAGE="${E2E_DS_IMAGE:-apache/dolphinscheduler-standalone-server:3.2.2}"
STX_BIN="${E2E_STX_CLI_BIN:-}"
DS_PORT="${E2E_DS_PORT:-12345}"
DISABLE_JOB_GUARD="${E2E_STX_DISABLE_JOB_GUARD:-0}"
ENSURE_PSTREE="${E2E_DS_ENSURE_PSTREE:-0}"
TENANT_USER="${E2E_DS_TENANT_USER:-}"
NETWORK_MODE="${E2E_DS_NETWORK_MODE:-}"

if [[ -z "${NETWORK_MODE}" ]]; then
  if [[ "$(uname -s)" == "Darwin" ]]; then
    NETWORK_MODE="bridge"
  else
    NETWORK_MODE="host"
  fi
fi

usage() {
  echo "usage: $0 start|stop|wait|status" >&2
  exit 2
}

pick_free_port() {
  python3 - "$1" <<'PY'
import socket
import sys

for port in range(int(sys.argv[1]), int(sys.argv[1]) + 200):
    sock = socket.socket()
    try:
        sock.bind(("0.0.0.0", port))
    except OSError:
        sock.close()
        continue
    print(port)
    sock.close()
    break
else:
    raise SystemExit("no free port found")
PY
}

stop_ds() {
  docker rm -f "${NAME}" >/dev/null 2>&1 || true
}

ensure_pstree() {
  if [[ "${ENSURE_PSTREE}" != "1" ]]; then
    return 0
  fi
  if docker exec "${NAME}" bash -lc 'command -v pstree >/dev/null 2>&1'; then
    return 0
  fi
  local attempt
  for attempt in 1 2 3; do
    if docker exec -u root "${NAME}" bash -lc 'apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends psmisc >/dev/null && command -v pstree >/dev/null 2>&1'; then
      return 0
    fi
    if [[ "${attempt}" -lt 3 ]]; then
      sleep $((attempt * 3))
    fi
  done
  echo "failed to install psmisc/pstree inside ${NAME}" >&2
  return 1
}

ensure_tenant_user() {
  if [[ -z "${TENANT_USER}" ]]; then
    return 0
  fi
  docker exec -i -u root "${NAME}" bash -s "${TENANT_USER}" <<'EOF'
set -euo pipefail
tenant="$1"
if ! id -u "${tenant}" >/dev/null 2>&1; then
  useradd -m -s /bin/bash "${tenant}"
fi
mkdir -p /etc/sudoers.d
printf '%s ALL=(ALL) NOPASSWD: ALL\n' "${tenant}" > "/etc/sudoers.d/${tenant}"
chmod 0440 "/etc/sudoers.d/${tenant}"
EOF
}

start_ds() {
  if [[ -z "${STX_BIN}" || ! -x "${STX_BIN}" ]]; then
    echo "E2E_STX_CLI_BIN must point to a built stx binary (got: ${STX_BIN:-empty})" >&2
    exit 1
  fi
  stop_ds
  local alert_rpc_port="${E2E_DS_ALERT_RPC_PORT:-$(pick_free_port 50052)}"
  local start_command="sed -i 's/^alert\\.rpc\\.port=.*/alert.rpc.port=${alert_rpc_port}/' conf/common.properties && sed -i 's/^  port: 50052$/  port: ${alert_rpc_port}/' conf/application.yaml && sed -i 's/^  alert-listen-port: 50052$/  alert-listen-port: ${alert_rpc_port}/' conf/application.yaml && exec /bin/bash ./bin/start.sh"
  local docker_args=(
    run -d
    --name "${NAME}"
    --security-opt seccomp=unconfined
    -e TZ=Asia/Shanghai
    -e "STX_DISABLE_JOB_GUARD=${DISABLE_JOB_GUARD}"
    -v "${STX_BIN}:/usr/local/bin/stx:ro"
  )
  if [[ "${NETWORK_MODE}" == "host" ]]; then
    if [[ "${DS_PORT}" != "12345" ]]; then
      start_command="sed -i 's/^  port: 12345$/  port: ${DS_PORT}/' conf/application.yaml && ${start_command}"
    fi
    docker_args+=(--network host)
  else
    docker_args+=(-p "127.0.0.1:${DS_PORT}:12345" --add-host=host.docker.internal:host-gateway)
  fi
  docker "${docker_args[@]}" "${IMAGE}" /bin/bash -c "${start_command}" >/dev/null
  echo "started ${NAME} image=${IMAGE} stx=${STX_BIN} network=${NETWORK_MODE} port=${DS_PORT} alertRpcPort=${alert_rpc_port} disableJobGuard=${DISABLE_JOB_GUARD}"
  if ! docker exec "${NAME}" /usr/local/bin/stx version >/dev/null 2>&1; then
    echo "stx binary not runnable inside DS container:" >&2
    docker exec "${NAME}" ls -la /usr/local/bin/stx >&2 || true
    docker exec "${NAME}" /usr/local/bin/stx version >&2 || true
    exit 1
  fi
  ensure_pstree
  ensure_tenant_user
}

wait_ds() {
  local base="http://127.0.0.1:${DS_PORT}/dolphinscheduler"
  for _ in $(seq 1 90); do
    if curl --noproxy '*' -sf -o /dev/null -X POST "${base}/login" \
      -H 'Content-Type: application/x-www-form-urlencoded' \
      -d 'userName=admin&userPassword=dolphinscheduler123'; then
      echo "DS ready at ${base}"
      return 0
    fi
    if docker logs "${NAME}" 2>&1 | grep -q 'AlertRpcServer bind .* fail'; then
      echo "DS alert RPC port was already in use" >&2
      return 2
    fi
    sleep 2
  done
  echo "DS did not become ready within 180s" >&2
  docker logs "${NAME}" 2>&1 | tail -80 >&2 || true
  return 1
}

case "${CMD}" in
  start)
    for attempt in 1 2 3; do
      start_ds
      set +e
      wait_ds
      wait_status=$?
      set -e
      if [[ "${wait_status}" -eq 0 ]]; then
        exit 0
      fi
      if [[ "${wait_status}" -ne 2 || "${attempt}" -eq 3 ]]; then
        exit "${wait_status}"
      fi
      echo "retrying DS startup with another alert RPC port" >&2
    done
    ;;
  stop) stop_ds ;;
  wait) wait_ds ;;
  status) docker ps -a --filter "name=${NAME}" --format '{{.Status}}' ;;
  *) usage ;;
esac
