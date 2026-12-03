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

start_ds() {
  if [[ -z "${STX_BIN}" || ! -x "${STX_BIN}" ]]; then
    echo "E2E_STX_CLI_BIN must point to a built stx binary (got: ${STX_BIN:-empty})" >&2
    exit 1
  fi
  stop_ds
  local alert_rpc_port="${E2E_DS_ALERT_RPC_PORT:-$(pick_free_port 50052)}"
  local start_command="sed -i 's/^alert\\.rpc\\.port=.*/alert.rpc.port=${alert_rpc_port}/' conf/common.properties && sed -i 's/^  port: 50052$/  port: ${alert_rpc_port}/' conf/application.yaml && exec /bin/bash ./bin/start.sh"
  docker run -d \
    --name "${NAME}" \
    --network host \
    --security-opt seccomp=unconfined \
    -e TZ=Asia/Shanghai \
    -e STX_DISABLE_JOB_GUARD=1 \
    -v "${STX_BIN}:/usr/local/bin/stx:ro" \
    "${IMAGE}" /bin/bash -c "${start_command}" >/dev/null
  echo "started ${NAME} image=${IMAGE} stx=${STX_BIN} alertRpcPort=${alert_rpc_port}"
  if ! docker exec "${NAME}" /usr/local/bin/stx version >/dev/null 2>&1; then
    echo "stx binary not runnable inside DS container:" >&2
    docker exec "${NAME}" ls -la /usr/local/bin/stx >&2 || true
    docker exec "${NAME}" /usr/local/bin/stx version >&2 || true
    exit 1
  fi
}

wait_ds() {
  local base="http://127.0.0.1:${DS_PORT}/dolphinscheduler"
  for _ in $(seq 1 90); do
    if curl -sf -o /dev/null -X POST "${base}/login" \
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
