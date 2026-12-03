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
FRONTEND_DIR="${ROOT_DIR}/frontend"

DRY_RUN=0
for arg in "$@"; do
  case "${arg}" in
    --dry-run)
      DRY_RUN=1
      ;;
    -h|--help)
      printf 'Usage: %s [--dry-run]\n' "$0"
      exit 0
      ;;
    *)
      printf 'Unknown argument: %s\n' "${arg}" >&2
      printf 'Usage: %s [--dry-run]\n' "$0" >&2
      exit 2
      ;;
  esac
done

KIND_CLUSTER_NAME="${E2E_K8S_CLUSTER_NAME:-stx-k8s-e2e}"
ENGINE_VERSION="${E2E_K8S_ENGINE_VERSION:-3.1.0}"
PRIMARY_IMAGE="${E2E_K8S_SEATUNNEL_IMAGE:-apache/seatunnel:${ENGINE_VERSION}}"
ROLLOUT_IMAGE="${E2E_K8S_ROLLOUT_IMAGE:-${PRIMARY_IMAGE}-rollout-ci}"
IMAGE_CACHE_TAR="${E2E_K8S_IMAGE_CACHE_TAR:-/tmp/seatunnel-${ENGINE_VERSION}-k8s-e2e.tar}"
SKIP_PULL="${E2E_K8S_SKIP_PULL:-0}"
KEEP_CLUSTER="${E2E_K8S_KEEP_CLUSTER:-0}"
NS_DEPLOYED="${E2E_K8S_NS_DEPLOYED:-st-deployed}"
NS_ADOPTED="${E2E_K8S_NS_ADOPTED:-st-adopted}"
NS_APPS="${E2E_K8S_NS_APPS:-st-apps}"
BACKEND_PORT_BASE="${E2E_K8S_BACKEND_PORT:-18200}"
GRPC_PORT_BASE="${E2E_K8S_GRPC_PORT:-19290}"
FRONTEND_PORT_BASE="${E2E_K8S_FRONTEND_PORT:-3320}"
DIAG_DIR="${E2E_K8S_DIAG_DIR:-${FRONTEND_DIR}/test-results/k8s-engine-real-diagnostics}"
SPEC_PATH="${E2E_K8S_SPEC:-e2e/k8s-engine-real.spec.ts}"
GO_BIN="${GO_BIN:-go}"
BACKEND_PID=""
FRONTEND_PID=""
TMP_DIR=""
HOST_KUBECONFIG=""
KIND_CREATED=0

if [[ "${DRY_RUN}" == "1" ]]; then
  cat <<EOF
[k8s-engine-real] dry-run configuration
  root_dir=${ROOT_DIR}
  frontend_dir=${FRONTEND_DIR}
  kind_cluster=${KIND_CLUSTER_NAME}
  engine_version=${ENGINE_VERSION}
  primary_image=${PRIMARY_IMAGE}
  rollout_image=${ROLLOUT_IMAGE}
  image_cache_tar=${IMAGE_CACHE_TAR}
  skip_pull=${SKIP_PULL}
  keep_cluster=${KEEP_CLUSTER}
  namespaces=${NS_DEPLOYED},${NS_ADOPTED},${NS_APPS}
  backend_port_base=${BACKEND_PORT_BASE}
  grpc_port_base=${GRPC_PORT_BASE}
  frontend_port_base=${FRONTEND_PORT_BASE}
  proxy_jars=${ROOT_DIR}/lib/stx-java-proxy-v2.jar,${ROOT_DIR}/lib/stx-java-proxy-v3.jar
  diag_dir=${DIAG_DIR}
  spec=${SPEC_PATH}
  playwright_cmd=env -u CI pnpm exec playwright test ${SPEC_PATH} --workers=1 --retries=0
EOF
  exit 0
fi

require_cmd() {
  local cmd="$1"
  if ! command -v "${cmd}" >/dev/null 2>&1; then
    printf '[k8s-engine-real] required command not found: %s\n' "${cmd}" >&2
    exit 1
  fi
}

pick_free_port() {
  local start_port="$1"
  python3 - "${start_port}" <<'PY'
import socket
import sys

start = int(sys.argv[1])
for port in range(start, start + 200):
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    try:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind(("127.0.0.1", port))
        print(port)
        sys.exit(0)
    except OSError:
        continue
    finally:
        sock.close()
raise SystemExit(f"no free port available starting at {start}")
PY
}

wait_http_ready() {
  local url="$1"
  local timeout_sec="$2"
  local label="$3"
  local elapsed=0
  while [[ "${elapsed}" -lt "${timeout_sec}" ]]; do
    if curl -fsS --max-time 3 "${url}" >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
    elapsed=$((elapsed + 2))
  done
  printf '[k8s-engine-real] timed out waiting for %s at %s\n' "${label}" "${url}" >&2
  return 1
}

export_namespace_diagnostics() {
  local ns="$1"
  local out_dir="${DIAG_DIR}/namespaces/${ns}"
  mkdir -p "${out_dir}"
  if ! KUBECONFIG="${HOST_KUBECONFIG}" kubectl get namespace "${ns}" >/dev/null 2>&1; then
    return 0
  fi
  KUBECONFIG="${HOST_KUBECONFIG}" kubectl get all,configmap,pvc,serviceaccount,role,rolebinding -n "${ns}" -o yaml >"${out_dir}/resources.yaml" 2>&1 || true
  KUBECONFIG="${HOST_KUBECONFIG}" kubectl get events -n "${ns}" --sort-by='.lastTimestamp' -o yaml >"${out_dir}/events.yaml" 2>&1 || true
  KUBECONFIG="${HOST_KUBECONFIG}" kubectl get secrets -n "${ns}" -o json 2>/dev/null | python3 -c '
import json
import sys

out_path = sys.argv[1]
raw = sys.stdin.read().strip()
if not raw:
    sys.exit(0)
payload = json.loads(raw)
for item in payload.get("items", []):
    if isinstance(item.get("data"), dict):
        item["data"] = {k: "[REDACTED]" for k in item["data"]}
    if isinstance(item.get("stringData"), dict):
        item["stringData"] = {k: "[REDACTED]" for k in item["stringData"]}
    annotations = item.get("metadata", {}).get("annotations")
    if isinstance(annotations, dict):
        for key in list(annotations.keys()):
            if "last-applied-configuration" in key:
                annotations[key] = "[REDACTED]"
with open(out_path, "w", encoding="utf-8") as fh:
    json.dump(payload, fh, indent=2)
' "${out_dir}/secrets-redacted.json" || true
}

collect_diagnostics() {
  mkdir -p "${DIAG_DIR}"
  if [[ -n "${TMP_DIR}" && -d "${TMP_DIR}/logs" ]]; then
    cp -a "${TMP_DIR}/logs/." "${DIAG_DIR}/" 2>/dev/null || true
  fi
  if [[ "${KIND_CREATED}" == "1" ]]; then
    kind export logs "${DIAG_DIR}/kind-logs" --name "${KIND_CLUSTER_NAME}" >/dev/null 2>&1 || true
  fi
  if [[ -n "${HOST_KUBECONFIG}" && -f "${HOST_KUBECONFIG}" ]]; then
    local ns
    for ns in "${NS_DEPLOYED}" "${NS_ADOPTED}" "${NS_APPS}"; do
      export_namespace_diagnostics "${ns}"
    done
  fi
}

cleanup() {
  local exit_code=$?
  set +e
  collect_diagnostics
  if [[ -n "${FRONTEND_PID}" ]]; then
    kill "${FRONTEND_PID}" >/dev/null 2>&1 || true
    wait "${FRONTEND_PID}" >/dev/null 2>&1 || true
  fi
  if [[ -n "${BACKEND_PID}" ]]; then
    kill "${BACKEND_PID}" >/dev/null 2>&1 || true
    wait "${BACKEND_PID}" >/dev/null 2>&1 || true
  fi
  if [[ "${KIND_CREATED}" == "1" && "${KEEP_CLUSTER}" != "1" ]]; then
    kind delete cluster --name "${KIND_CLUSTER_NAME}" >/dev/null 2>&1 || true
  fi
  if [[ -n "${TMP_DIR}" && -d "${TMP_DIR}" ]]; then
    rm -rf "${TMP_DIR}" || true
  fi
  exit "${exit_code}"
}

trap cleanup EXIT

ensure_java_proxy_jars() {
  local maven_settings="${TMP_DIR}/maven-settings.xml"
  cat >"${maven_settings}" <<'EOF'
<settings xmlns="http://maven.apache.org/SETTINGS/1.0.0">
  <mirrors>
    <mirror>
      <id>gcs-central-mirror</id>
      <name>Google Cloud Storage Maven Central mirror</name>
      <url>https://maven-central.storage-download.googleapis.com/maven2/</url>
      <mirrorOf>central</mirrorOf>
    </mirror>
  </mirrors>
</settings>
EOF
  mkdir -p "${ROOT_DIR}/lib"

  local epoch jar_path attempt mvn_ok built_jar
  for epoch in v2 v3; do
    jar_path="${ROOT_DIR}/lib/stx-java-proxy-${epoch}.jar"
    if [[ -f "${jar_path}" ]]; then
      continue
    fi
    printf '[k8s-engine-real] building stx-java-proxy-%s.jar ...\n' "${epoch}"
    mvn_ok=0
    for attempt in 1 2 3 4 5 6; do
      local -a mvn_cmd=(mvn -s "${maven_settings}" -q -U -DskipTests package -f "${ROOT_DIR}/tools/stx-java-proxy/pom.xml")
      if [[ "${epoch}" == "v3" ]]; then
        mvn_cmd+=(-P'epoch-v3,!epoch-v2')
      else
        mvn_cmd+=(-Pepoch-v2)
      fi
      if "${mvn_cmd[@]}"; then
        mvn_ok=1
        break
      fi
      sleep $((attempt * 10))
    done
    if [[ "${mvn_ok}" -ne 1 ]]; then
      printf '[k8s-engine-real] failed to build stx-java-proxy-%s.jar\n' "${epoch}" >&2
      exit 1
    fi
    built_jar="${ROOT_DIR}/tools/stx-java-proxy/target/stx-java-proxy-${epoch}.jar"
    if [[ ! -f "${built_jar}" ]]; then
      printf '[k8s-engine-real] expected jar missing: %s\n' "${built_jar}" >&2
      exit 1
    fi
    cp "${built_jar}" "${jar_path}"
  done
}

ensure_seatunnel_images() {
  if ! docker image inspect "${PRIMARY_IMAGE}" >/dev/null 2>&1; then
    if [[ -f "${IMAGE_CACHE_TAR}" ]]; then
      printf '[k8s-engine-real] loading cached image %s ...\n' "${IMAGE_CACHE_TAR}"
      docker load -i "${IMAGE_CACHE_TAR}"
    fi
  fi
  if ! docker image inspect "${PRIMARY_IMAGE}" >/dev/null 2>&1; then
    if [[ "${SKIP_PULL}" == "1" ]]; then
      printf '[k8s-engine-real] image %s missing and E2E_K8S_SKIP_PULL=1\n' "${PRIMARY_IMAGE}" >&2
      exit 1
    fi
    local pulled=0 attempt
    for attempt in 1 2 3; do
      if docker pull "${PRIMARY_IMAGE}"; then
        pulled=1
        break
      fi
      sleep $((attempt * 5))
    done
    if [[ "${pulled}" -ne 1 ]]; then
      printf '[k8s-engine-real] failed to pull %s\n' "${PRIMARY_IMAGE}" >&2
      exit 1
    fi
  fi
  docker tag "${PRIMARY_IMAGE}" "${ROLLOUT_IMAGE}"
}

for cmd in docker kind kubectl "${GO_BIN}" mvn pnpm python3 curl; do
  require_cmd "${cmd}"
done

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/stx-k8s-engine-real.XXXXXX")"
mkdir -p "${TMP_DIR}/logs" "${TMP_DIR}/storage/packages" "${TMP_DIR}/storage/plugins" "${TMP_DIR}/storage/temp" "${TMP_DIR}/tsdb"
rm -rf "${DIAG_DIR}"
mkdir -p "${DIAG_DIR}"

BACKEND_PORT="$(pick_free_port "${BACKEND_PORT_BASE}")"
GRPC_PORT="$(pick_free_port "${GRPC_PORT_BASE}")"
FRONTEND_PORT="$(pick_free_port "${FRONTEND_PORT_BASE}")"

ensure_java_proxy_jars

mkdir -p "${ROOT_DIR}/dist"
printf '[k8s-engine-real] building stx binary ...\n'
(
  cd "${ROOT_DIR}"
  CGO_ENABLED=0 "${GO_BIN}" build -o "${ROOT_DIR}/dist/stx" .
)

ensure_seatunnel_images

kind delete cluster --name "${KIND_CLUSTER_NAME}" >/dev/null 2>&1 || true
KIND_CONFIG_PATH="${TMP_DIR}/kind-config.yaml"
cat >"${KIND_CONFIG_PATH}" <<'EOF'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
EOF

printf '[k8s-engine-real] creating kind cluster %s ...\n' "${KIND_CLUSTER_NAME}"
kind create cluster --name "${KIND_CLUSTER_NAME}" --config "${KIND_CONFIG_PATH}" --wait 180s
KIND_CREATED=1

printf '[k8s-engine-real] loading images into kind ...\n'
kind load docker-image "${PRIMARY_IMAGE}" "${ROLLOUT_IMAGE}" --name "${KIND_CLUSTER_NAME}"

KIND_NODE_IP="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "${KIND_CLUSTER_NAME}-control-plane")"
if [[ -z "${KIND_NODE_IP}" ]]; then
  printf '[k8s-engine-real] failed to resolve kind control-plane IP\n' >&2
  exit 1
fi

RAW_KUBECONFIG="${TMP_DIR}/kubeconfig.raw"
HOST_KUBECONFIG="${TMP_DIR}/kubeconfig.host"
kind get kubeconfig --name "${KIND_CLUSTER_NAME}" >"${RAW_KUBECONFIG}"
python3 - "${RAW_KUBECONFIG}" "${HOST_KUBECONFIG}" "${KIND_NODE_IP}" <<'PY'
import re
import sys

src, dst, node_ip = sys.argv[1:4]
text = open(src, "r", encoding="utf-8").read()
rewritten, count = re.subn(
    r"(^\s*server:\s*)https://[^\s]+",
    rf"\1https://{node_ip}:6443",
    text,
    flags=re.MULTILINE,
)
if count == 0:
    raise SystemExit("failed to rewrite kubeconfig server endpoint")
with open(dst, "w", encoding="utf-8") as fh:
    fh.write(rewritten)
PY

KUBECONFIG="${HOST_KUBECONFIG}" kubectl wait --for=condition=Ready node --all --timeout=120s

BACKEND_CONFIG_PATH="${TMP_DIR}/config.k8s-e2e.yaml"
cat >"${BACKEND_CONFIG_PATH}" <<EOF
app:
  app_name: "STX"
  env: "testing"
  addr: "127.0.0.1:${BACKEND_PORT}"
  external_url: "http://127.0.0.1:${BACKEND_PORT}"
  session_cookie_name: "stx_k8s_e2e_session"
  session_secret: "stx-k8s-e2e-session-secret"
  session_domain: "127.0.0.1"
  session_age: 86400
  session_secure: false
  session_http_only: true
  api_prefix: "/api"

auth:
  default_admin_username: "admin"
  default_admin_password: "admin123"
  bcrypt_cost: 10

database:
  enabled: true
  type: "sqlite"
  sqlite_path: "${TMP_DIR}/stx.db"
  log_level: "warn"

grpc:
  enabled: true
  port: ${GRPC_PORT}
  tls_enabled: false
  max_recv_msg_size: 16
  max_send_msg_size: 16
  heartbeat_interval: 3
  heartbeat_timeout: 12

storage:
  base_dir: "${TMP_DIR}/storage"
  packages_dir: "${TMP_DIR}/storage/packages"
  plugins_dir: "${TMP_DIR}/storage/plugins"
  temp_dir: "${TMP_DIR}/storage/temp"
  max_package_size: 20480
  cleanup_interval_hours: 24

log:
  level: "info"
  format: "text"
  output: "file"
  file_path: "${TMP_DIR}/logs/stx.log"
  max_size: 20
  max_age: 7
  max_backups: 2
  compress: false

telemetry:
  enabled: false
  endpoint: ""

observability:
  enabled: true
  storage:
    dir: "${TMP_DIR}/tsdb"
    retention: "31d"
    max_size: 0
  scrape_interval: "5s"
  eval_interval: "5s"
  query_timeout: "8s"
  max_samples: 10000000
  sample_limit: 50000
  seatunnel_metrics:
    path: "/metrics"
    probe_timeout_seconds: 3
EOF

printf '[k8s-engine-real] starting stx server on 127.0.0.1:%s ...\n' "${BACKEND_PORT}"
(
  cd "${ROOT_DIR}"
  CONFIG_PATH="${BACKEND_CONFIG_PATH}" exec "${ROOT_DIR}/dist/stx" server
) >"${TMP_DIR}/logs/stx-server.log" 2>&1 &
BACKEND_PID=$!

wait_http_ready "http://127.0.0.1:${BACKEND_PORT}/api/v1/health" 120 "stx server"

printf '[k8s-engine-real] starting frontend dev server on 127.0.0.1:%s ...\n' "${FRONTEND_PORT}"
(
  cd "${FRONTEND_DIR}"
  BACKEND_BASE_URL="http://127.0.0.1:${BACKEND_PORT}" \
  NEXT_PUBLIC_BACKEND_BASE_URL="http://127.0.0.1:${BACKEND_PORT}" \
  NEXT_PUBLIC_FRONTEND_BASE_URL="http://127.0.0.1:${FRONTEND_PORT}" \
  exec pnpm exec next dev --hostname 127.0.0.1 --port "${FRONTEND_PORT}"
) >"${TMP_DIR}/logs/frontend.log" 2>&1 &
FRONTEND_PID=$!

wait_http_ready "http://127.0.0.1:${FRONTEND_PORT}/login" 180 "frontend dev server"

printf '[k8s-engine-real] executing Playwright spec %s ...\n' "${SPEC_PATH}"
(
  cd "${FRONTEND_DIR}"
  E2E_API_MODE=real \
  E2E_BACKEND_BASE_URL="http://127.0.0.1:${BACKEND_PORT}" \
  E2E_FRONTEND_HOST="127.0.0.1" \
  E2E_FRONTEND_PORT="${FRONTEND_PORT}" \
  E2E_FRONTEND_BASE_URL="http://127.0.0.1:${FRONTEND_PORT}" \
  E2E_K8S_KUBECONFIG_PATH="${HOST_KUBECONFIG}" \
  E2E_K8S_ENGINE_VERSION="${ENGINE_VERSION}" \
  E2E_K8S_SEATUNNEL_IMAGE="${PRIMARY_IMAGE}" \
  E2E_K8S_ROLLOUT_IMAGE="${ROLLOUT_IMAGE}" \
  E2E_K8S_NS_DEPLOYED="${NS_DEPLOYED}" \
  E2E_K8S_NS_ADOPTED="${NS_ADOPTED}" \
  E2E_K8S_NS_APPS="${NS_APPS}" \
  env -u CI pnpm exec playwright test "${SPEC_PATH}" --workers=1 --retries=0
)
