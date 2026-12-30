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

PREPARE_PACKAGE_ONLY="${1:-}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
FRONTEND_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
ROOT_DIR="$(cd "${FRONTEND_DIR}/.." && pwd)"
BASE_TMP_DIR="${ROOT_DIR}/tmp/e2e"
TMP_DIR=""
MINIO_NAME="${E2E_INSTALLER_REAL_MINIO_NAME:-stx-installer-real-minio}"
KEEP_ARTIFACTS="${E2E_INSTALLER_REAL_KEEP_ARTIFACTS:-0}"
SKIP_LOCAL_CLEANUP="${E2E_INSTALLER_REAL_SKIP_LOCAL_CLEANUP:-}"
BACKEND_TEMPLATE="${ROOT_DIR}/config.e2e.installer-real.yaml"
AGENT_TEMPLATE="${ROOT_DIR}/config.e2e.agent-real.yaml"
MINIO_IMAGE="${E2E_INSTALLER_REAL_MINIO_IMAGE:-pgsty/minio:RELEASE.2026-08-04T00-00-00Z}"
MINIO_MC_IMAGE="${E2E_INSTALLER_REAL_MINIO_MC_IMAGE:-pgsty/silo:RELEASE.2026-09-16T00-00-00Z}"
PLAYWRIGHT_PROJECT="${PLAYWRIGHT_PROJECT:-}"
PLAYWRIGHT_GREP="${PLAYWRIGHT_GREP:-}"
declare -a PLAYWRIGHT_SPECS=()
if [[ -n "${E2E_REAL_PLAYWRIGHT_SPEC:-}" ]]; then
  read -r -a _e2e_real_specs <<< "${E2E_REAL_PLAYWRIGHT_SPEC}"
  PLAYWRIGHT_SPECS+=("${_e2e_real_specs[@]}")
else
  PLAYWRIGHT_SPECS+=(
    "e2e/install-wizard-real.spec.ts"
    "e2e/stx-cli-installer-real.spec.ts"
  )
fi
JAVA_PROXY_VERSION="${E2E_INSTALLER_REAL_VERSION:-2.3.13}"
JAVA_PROXY_EPOCH="${STX_JAVA_PROXY_DEFAULT_VERSION:-v2}"
PACKAGE_PRELOAD_MIRROR="${E2E_INSTALLER_REAL_PRELOAD_MIRROR:-}"
PACKAGE_DOWNLOAD_TIMEOUT_SECONDS="${E2E_INSTALLER_REAL_DOWNLOAD_TIMEOUT_SECONDS:-1800}"
PACKAGE_CACHE_DIR="${E2E_INSTALLER_REAL_PACKAGE_CACHE_DIR:-}"
SEATUNNEL_CI_RELEASE_TAG="${E2E_SEATUNNEL_CI_RELEASE_TAG:-ci-seatunnel-packages}"
SEATUNNEL_CI_RELEASE_REPO="${E2E_SEATUNNEL_CI_RELEASE_REPO:-LeonYoah/stx}"

if [[ -z "${SKIP_LOCAL_CLEANUP}" ]]; then
  if [[ "${CI:-}" == "true" || "${GITHUB_ACTIONS:-}" == "true" ]]; then
    SKIP_LOCAL_CLEANUP="1"
  else
    SKIP_LOCAL_CLEANUP="0"
  fi
fi

pick_port() {
  local start_port="$1"
  python3 - "$start_port" <<'PY'
import socket
import sys

start = int(sys.argv[1])
for port in range(start, start + 200):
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

resolve_preload_mirror() {
  local mirror="${PACKAGE_PRELOAD_MIRROR:-}"
  if [[ -n "${mirror}" ]]; then
    echo "${mirror}"
    return 0
  fi
  echo "aliyun"
}

mirror_url() {
  local mirror="$1"
  case "$mirror" in
    apache|maven|central|official)
      echo "https://archive.apache.org/dist/seatunnel"
      ;;
    huaweicloud)
      echo "https://mirrors.huaweicloud.com/apache/seatunnel"
      ;;
    aliyun)
      echo "https://mirrors.aliyun.com/apache/seatunnel"
      ;;
    *)
      echo "unsupported SeaTunnel preload mirror: ${mirror}" >&2
      return 1
      ;;
  esac
}

download_package_if_missing() {
  local version="$1"
  local preferred_mirror="$2"
  local packages_dir="$3"

  if [[ -z "${version}" ]]; then
    return 0
  fi

  mkdir -p "${packages_dir}"
  local file_name="apache-seatunnel-${version}-bin.tar.gz"
  local final_path="${packages_dir}/${file_name}"
  if [[ -f "${final_path}" ]]; then
    return 0
  fi

  local mirrors=()
  if [[ -n "${preferred_mirror}" ]]; then
    mirrors+=("${preferred_mirror}")
  fi
  for candidate in aliyun huaweicloud apache; do
    local seen=0
    for existing in "${mirrors[@]:-}"; do
      if [[ "${existing}" == "${candidate}" ]]; then
        seen=1
        break
      fi
    done
    if [[ "${seen}" -eq 0 ]]; then
      mirrors+=("${candidate}")
    fi
  done

  local timeout_seconds="${PACKAGE_DOWNLOAD_TIMEOUT_SECONDS}"
  if [[ "${timeout_seconds}" -gt 480 ]]; then
    timeout_seconds=480
  fi
  local temp_path="${final_path}.tmp"
  local mirror base_url url

  download_url_to_package() {
    local url="$1"
    local label="$2"
    echo "[e2e-real] preloading package ${file_name} from ${label} ..."
    rm -f "${temp_path}"
    if command -v curl >/dev/null 2>&1; then
      if curl -fL \
        --retry 2 \
        --retry-all-errors \
        --retry-delay 2 \
        --connect-timeout 20 \
        --max-time "${timeout_seconds}" \
        --speed-time 60 \
        --speed-limit 50000 \
        -o "${temp_path}" \
        "${url}" && tar -tzf "${temp_path}" >/dev/null; then
        mv "${temp_path}" "${final_path}"
        ls -lh "${final_path}"
        return 0
      fi
    elif command -v wget >/dev/null 2>&1; then
      if command -v timeout >/dev/null 2>&1; then
        timeout "${timeout_seconds}" wget -q --tries=2 --timeout=20 --read-timeout=30 -O "${temp_path}" "${url}" || return 1
      else
        wget -q --tries=2 --timeout=20 --read-timeout=30 -O "${temp_path}" "${url}" || return 1
      fi
      if tar -tzf "${temp_path}" >/dev/null; then
        mv "${temp_path}" "${final_path}"
        ls -lh "${final_path}"
        return 0
      fi
    else
      echo "curl or wget is required to preload SeaTunnel packages" >&2
      return 1
    fi
    echo "[e2e-real] download from ${label} failed" >&2
    rm -f "${temp_path}"
    return 1
  }

  if [[ -n "${SEATUNNEL_CI_RELEASE_TAG}" && -n "${SEATUNNEL_CI_RELEASE_REPO}" ]]; then
    if download_url_to_package \
      "https://github.com/${SEATUNNEL_CI_RELEASE_REPO}/releases/download/${SEATUNNEL_CI_RELEASE_TAG}/${file_name}" \
      "github-release:${SEATUNNEL_CI_RELEASE_TAG}"; then
      return 0
    fi
  fi

  for mirror in "${mirrors[@]}"; do
    base_url="$(mirror_url "${mirror}")"
    url="${base_url}/${version}/${file_name}"
    if download_url_to_package "${url}" "${mirror}"; then
      return 0
    fi
  done
  echo "[e2e-real] failed to download ${file_name} from all mirrors" >&2
  return 1
}

cleanup() {
  if [[ "${E2E_SCHEDULER_REAL:-}" == "1" ]]; then
    bash "${ROOT_DIR}/scripts/e2e/ds-standalone.sh" stop >/dev/null 2>&1 || true
  fi
  docker rm -f "${MINIO_NAME}" >/dev/null 2>&1 || true
  if [[ -n "${TMP_DIR}" && "${KEEP_ARTIFACTS}" != "1" && "${SKIP_LOCAL_CLEANUP}" != "1" ]]; then
    rm -rf "${TMP_DIR}" || true
  fi
}

trap cleanup EXIT

pkill -f 'node ./scripts/e2e/real-agent-supervisor.mjs' >/dev/null 2>&1 || true

mkdir -p "${BASE_TMP_DIR}"
TMP_DIR="$(mktemp -d "${BASE_TMP_DIR}/installer-real.XXXXXX")"
mkdir -p "${TMP_DIR}/logs" "${TMP_DIR}/storage" "${TMP_DIR}/install" "${TMP_DIR}/minio"
mkdir -p "${TMP_DIR}/storage/packages" "${TMP_DIR}/storage/temp"
if [[ -n "${PACKAGE_CACHE_DIR}" ]]; then
  mkdir -p "${PACKAGE_CACHE_DIR}"
fi
docker rm -f "${MINIO_NAME}" >/dev/null 2>&1 || true

JAVA_PROXY_SCRIPT_PATH="${ROOT_DIR}/scripts/stx-java-proxy.sh"
JAVA_PROXY_LIB_PATH="${ROOT_DIR}/lib/stx-java-proxy-${JAVA_PROXY_EPOCH}.jar"
if [[ ! -f "${JAVA_PROXY_LIB_PATH}" ]]; then
  MAVEN_SETTINGS="${TMP_DIR}/e2e-maven-settings.xml"
  cat >"${MAVEN_SETTINGS}" <<'EOF'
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
  mvn_ok=false
  for attempt in 1 2 3 4 5 6 7 8; do
    mvn_cmd=(mvn -s "${MAVEN_SETTINGS}" -q -U -DskipTests package -f "${ROOT_DIR}/tools/stx-java-proxy/pom.xml")
    if [[ "${JAVA_PROXY_EPOCH}" == "v3" ]]; then
      mvn_cmd+=(-P'epoch-v3,!epoch-v2')
    else
      mvn_cmd+=(-Pepoch-v2)
    fi
    if "${mvn_cmd[@]}"; then
      mvn_ok=true
      break
    fi
    if [[ "${attempt}" -lt 8 ]]; then
      echo "[e2e-real] mvn package failed (attempt ${attempt}/8), retrying in $((attempt * 10))s..."
      sleep $((attempt * 10))
    fi
  done
  if [[ "${mvn_ok}" != "true" ]]; then
    echo "[e2e-real] mvn package failed after 8 attempts" >&2
    exit 1
  fi
  BUILT_JAVA_PROXY_JAR="$(find "${ROOT_DIR}/tools/stx-java-proxy/target" -maxdepth 1 -type f -name "stx-java-proxy-${JAVA_PROXY_EPOCH}.jar" | sort | head -n 1 || true)"
  if [[ -z "${BUILT_JAVA_PROXY_JAR}" ]]; then
    echo "failed to build stx-java-proxy jar for epoch ${JAVA_PROXY_EPOCH}" >&2
    exit 1
  fi
  mkdir -p "${ROOT_DIR}/lib"
  cp "${BUILT_JAVA_PROXY_JAR}" "${JAVA_PROXY_LIB_PATH}"
fi
if [[ ! -f "${JAVA_PROXY_SCRIPT_PATH}" ]]; then
  echo "stx-java-proxy script is missing: ${JAVA_PROXY_SCRIPT_PATH}" >&2
  exit 1
fi
chmod +x "${JAVA_PROXY_SCRIPT_PATH}"

BACKEND_HTTP_PORT="$(pick_port "${E2E_INSTALLER_REAL_BACKEND_PORT:-18000}")"
BACKEND_GRPC_PORT="$(pick_port "${E2E_INSTALLER_REAL_GRPC_PORT:-19090}")"
FRONTEND_PORT="$(pick_port "${E2E_FRONTEND_PORT:-3300}")"
SUPERVISOR_PORT="$(pick_port "${E2E_AGENT_SUPERVISOR_PORT:-18181}")"
CLUSTER_PORT_PRIMARY="$(pick_port "${E2E_INSTALLER_REAL_CLUSTER_PORT_PRIMARY:-38181}")"
CLUSTER_PORT_SECONDARY="$(pick_port "$((CLUSTER_PORT_PRIMARY + 1))")"
HTTP_PORT_PRIMARY="$(pick_port "${E2E_INSTALLER_REAL_HTTP_PORT_PRIMARY:-38080}")"
HTTP_PORT_SECONDARY="$(pick_port "$((HTTP_PORT_PRIMARY + 1))")"
CLI_CLUSTER_PORT="$(pick_port "${E2E_INSTALLER_REAL_CLI_CLUSTER_PORT:-39181}")"
CLI_WORKER_PORT="$(pick_port "${E2E_INSTALLER_REAL_CLI_WORKER_PORT:-39481}")"
CLI_HTTP_PORT="$(pick_port "${E2E_INSTALLER_REAL_CLI_HTTP_PORT:-39780}")"
CLI_JAVA_PROXY_PORT="$(pick_port "${E2E_INSTALLER_REAL_CLI_JAVA_PROXY_PORT:-40080}")"

echo "[e2e-real] selected ports: backend=${BACKEND_HTTP_PORT}, grpc=${BACKEND_GRPC_PORT}, frontend=${FRONTEND_PORT}, supervisor=${SUPERVISOR_PORT}, cluster=${CLUSTER_PORT_PRIMARY}/${CLUSTER_PORT_SECONDARY}, http=${HTTP_PORT_PRIMARY}/${HTTP_PORT_SECONDARY}, cli=${CLI_CLUSTER_PORT}/${CLI_WORKER_PORT}/${CLI_HTTP_PORT}/${CLI_JAVA_PROXY_PORT}"

BACKEND_CONFIG_PATH="${TMP_DIR}/config.e2e.installer-real.yaml"
AGENT_CONFIG_PATH="${TMP_DIR}/config.e2e.agent-real.yaml"
TMP_DIR_ESCAPED="$(printf '%s\n' "${TMP_DIR}" | sed 's/[\/&]/\\&/g')"

declare -a PRELOAD_VERSIONS=()
PRELOAD_VERSIONS+=("${E2E_INSTALLER_REAL_VERSION:-2.3.13}")
if [[ -n "${E2E_UPGRADE_REAL_SOURCE_VERSION:-}" ]]; then
  PRELOAD_VERSIONS+=("${E2E_UPGRADE_REAL_SOURCE_VERSION}")
fi
if [[ -n "${E2E_UPGRADE_REAL_TARGET_VERSION:-}" ]]; then
  PRELOAD_VERSIONS+=("${E2E_UPGRADE_REAL_TARGET_VERSION}")
fi

declare -A PRELOAD_VERSION_SEEN=()
for version in "${PRELOAD_VERSIONS[@]}"; do
  if [[ -n "${version}" && -z "${PRELOAD_VERSION_SEEN[${version}]:-}" ]]; then
    PRELOAD_VERSION_SEEN["${version}"]=1
    resolved_mirror="$(resolve_preload_mirror)"
    download_package_if_missing "${version}" "${resolved_mirror}" "${PACKAGE_CACHE_DIR:-${TMP_DIR}/storage/packages}"
  fi
done

if [[ -n "${PACKAGE_CACHE_DIR}" ]]; then
  find "${PACKAGE_CACHE_DIR}" -maxdepth 1 -type f -name 'apache-seatunnel-*-bin.tar.gz' -print0 | while IFS= read -r -d '' package_file; do
    cp -f "${package_file}" "${TMP_DIR}/storage/packages/"
  done
fi

if [[ "${PREPARE_PACKAGE_ONLY}" == "--prepare-package-only" ]]; then
  echo "[e2e-real] package preload only mode completed"
  exit 0
fi

mkdir -p "${ROOT_DIR}/dist"
build_ok=false
for attempt in 1 2 3; do
  if (cd "${ROOT_DIR}" && CGO_ENABLED=0 go build -o dist/stx .); then
    build_ok=true
    break
  fi
  if [[ "${attempt}" -lt 3 ]]; then
    echo "[e2e-real] go build failed (attempt ${attempt}/3), retrying in 5s..."
    sleep 5
  fi
done
if [[ "${build_ok}" != "true" ]]; then
  echo "[e2e-real] go build failed after 3 attempts"
  exit 1
fi

for attempt in 1 2 3; do
  if (cd "${ROOT_DIR}/agent" && go mod download); then
    break
  fi
  if [[ "${attempt}" -lt 3 ]]; then
    echo "[e2e-real] agent go mod download failed (attempt ${attempt}/3), retrying in 5s..."
    sleep 5
  fi
done

sed \
  -e "s/:18000/:${BACKEND_HTTP_PORT}/g" \
  -e "s|http://127.0.0.1:18000|http://127.0.0.1:${BACKEND_HTTP_PORT}|g" \
  -e "s/port: 19090/port: ${BACKEND_GRPC_PORT}/g" \
  -e "s|\.\./tmp/e2e/installer-real/stx\\.db|${TMP_DIR_ESCAPED}/stx.db|g" \
  -e "s|\.\./tmp/e2e/installer-real/storage|${TMP_DIR_ESCAPED}/storage|g" \
  -e "s|\.\./tmp/e2e/installer-real/logs/stx\\.log|${TMP_DIR_ESCAPED}/logs/stx.log|g" \
  "${BACKEND_TEMPLATE}" > "${BACKEND_CONFIG_PATH}"

sed \
  -e "s/127.0.0.1:19090/127.0.0.1:${BACKEND_GRPC_PORT}/g" \
  -e "s|tmp/e2e/installer-real/logs/stx-agent\\.log|${TMP_DIR_ESCAPED}/logs/stx-agent.log|g" \
  -e "s|tmp/e2e/installer-real/install/default|${TMP_DIR_ESCAPED}/install/default|g" \
  "${AGENT_TEMPLATE}" > "${AGENT_CONFIG_PATH}"

if [[ "${E2E_SCHEDULER_REAL:-}" == "1" ]]; then
  MINIO_API_PORT="0"
  MINIO_CONSOLE_PORT="0"
  echo "[e2e-real] skip MinIO for scheduler-real (LOCAL_FILE checkpoint)"
else
MINIO_CONTAINER_ID="$(
docker run -d \
  --name "${MINIO_NAME}" \
  -p 127.0.0.1::9000 \
  -p 127.0.0.1::9001 \
  -e MINIO_ROOT_USER=minioadmin \
  -e MINIO_ROOT_PASSWORD=minioadmin \
  -v "${TMP_DIR}/minio:/data" \
  "${MINIO_IMAGE}" \
  server /data --console-address :9001
)"

MINIO_API_PORT="$(
  docker port "${MINIO_CONTAINER_ID}" 9000/tcp | awk -F: 'NR==1{print $NF}'
)"
MINIO_CONSOLE_PORT="$(
  docker port "${MINIO_CONTAINER_ID}" 9001/tcp | awk -F: 'NR==1{print $NF}'
)"

for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:${MINIO_API_PORT}/minio/health/live" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
fi

export E2E_INSTALLER_REAL=1
export E2E_API_MODE=real
export STX_JAVA_PROXY_HOME="${ROOT_DIR}"
export STX_JAVA_PROXY_SCRIPT="${JAVA_PROXY_SCRIPT_PATH}"
export STX_JAVA_PROXY_JAR="${JAVA_PROXY_LIB_PATH}"
export E2E_BACKEND_BASE_URL="${E2E_BACKEND_BASE_URL:-http://127.0.0.1:${BACKEND_HTTP_PORT}}"
export E2E_FRONTEND_HOST="${E2E_FRONTEND_HOST:-127.0.0.1}"
export E2E_FRONTEND_PORT="${E2E_FRONTEND_PORT:-${FRONTEND_PORT}}"
export E2E_FRONTEND_BASE_URL="${E2E_FRONTEND_BASE_URL:-http://${E2E_FRONTEND_HOST}:${E2E_FRONTEND_PORT}}"
export E2E_AGENT_SUPERVISOR_PORT="${E2E_AGENT_SUPERVISOR_PORT:-${SUPERVISOR_PORT}}"
export E2E_INSTALLER_REAL_CONFIG_PATH="${E2E_INSTALLER_REAL_CONFIG_PATH:-${BACKEND_CONFIG_PATH}}"
export E2E_AGENT_REAL_CONFIG_PATH="${E2E_AGENT_REAL_CONFIG_PATH:-${AGENT_CONFIG_PATH}}"
export E2E_INSTALLER_REAL_VERSION="${E2E_INSTALLER_REAL_VERSION:-2.3.13}"
export E2E_INSTALLER_REAL_INSTALL_DIR="${E2E_INSTALLER_REAL_INSTALL_DIR:-${TMP_DIR}/install/seatunnel-${E2E_INSTALLER_REAL_VERSION}}"
export E2E_INSTALLER_REAL_CLUSTER_PORT_PRIMARY="${E2E_INSTALLER_REAL_CLUSTER_PORT_PRIMARY:-${CLUSTER_PORT_PRIMARY}}"
export E2E_INSTALLER_REAL_CLUSTER_PORT_SECONDARY="${E2E_INSTALLER_REAL_CLUSTER_PORT_SECONDARY:-${CLUSTER_PORT_SECONDARY}}"
export E2E_INSTALLER_REAL_HTTP_PORT_PRIMARY="${E2E_INSTALLER_REAL_HTTP_PORT_PRIMARY:-${HTTP_PORT_PRIMARY}}"
export E2E_INSTALLER_REAL_HTTP_PORT_SECONDARY="${E2E_INSTALLER_REAL_HTTP_PORT_SECONDARY:-${HTTP_PORT_SECONDARY}}"
export E2E_INSTALLER_REAL_CLI_CLUSTER_PORT="${CLI_CLUSTER_PORT}"
export E2E_INSTALLER_REAL_CLI_WORKER_PORT="${CLI_WORKER_PORT}"
export E2E_INSTALLER_REAL_CLI_HTTP_PORT="${CLI_HTTP_PORT}"
export E2E_INSTALLER_REAL_CLI_JAVA_PROXY_PORT="${CLI_JAVA_PROXY_PORT}"
export E2E_STX_CLI_BIN="${ROOT_DIR}/dist/stx"
export E2E_INSTALLER_REAL_MINIO_ENDPOINT="${E2E_INSTALLER_REAL_MINIO_ENDPOINT:-http://127.0.0.1:${MINIO_API_PORT}}"
export E2E_INSTALLER_REAL_MINIO_ACCESS_KEY="${E2E_INSTALLER_REAL_MINIO_ACCESS_KEY:-minioadmin}"
export E2E_INSTALLER_REAL_MINIO_SECRET_KEY="${E2E_INSTALLER_REAL_MINIO_SECRET_KEY:-minioadmin}"
export E2E_INSTALLER_REAL_CHECKPOINT_BUCKET="${E2E_INSTALLER_REAL_CHECKPOINT_BUCKET:-s3a://seatunnel-checkpoint}"
export E2E_INSTALLER_REAL_IMAP_BUCKET="${E2E_INSTALLER_REAL_IMAP_BUCKET:-s3a://seatunnel-imap}"
export E2E_INSTALLER_REAL_TMP_DIR="${TMP_DIR}"

if [[ "${E2E_SCHEDULER_REAL:-}" != "1" ]]; then
CHECKPOINT_BUCKET_NAME="${E2E_INSTALLER_REAL_CHECKPOINT_BUCKET#s3a://}"
IMAP_BUCKET_NAME="${E2E_INSTALLER_REAL_IMAP_BUCKET#s3a://}"

docker run --rm --network host --entrypoint /bin/sh "${MINIO_MC_IMAGE}" -c "\
  mc alias set e2e ${E2E_INSTALLER_REAL_MINIO_ENDPOINT} ${E2E_INSTALLER_REAL_MINIO_ACCESS_KEY} ${E2E_INSTALLER_REAL_MINIO_SECRET_KEY} && \
  mc mb -p e2e/${CHECKPOINT_BUCKET_NAME} && \
  mc mb -p e2e/${IMAP_BUCKET_NAME}" >/dev/null
fi


if [[ "${E2E_SCHEDULER_REAL:-}" == "1" ]]; then
  export E2E_STX_CLI_BIN="${E2E_STX_CLI_BIN:-${ROOT_DIR}/dist/stx}"
  bash "${ROOT_DIR}/scripts/e2e/ds-standalone.sh" start
  export E2E_DS_BASE_URL="${E2E_DS_BASE_URL:-http://127.0.0.1:${E2E_DS_PORT:-12345}/dolphinscheduler}"
  echo "[e2e-real] DolphinScheduler ready at ${E2E_DS_BASE_URL}"
fi

cd "${FRONTEND_DIR}"
offline_runner_args=(--require-netns)
if [[ "${E2E_OFFLINE_NETNS:-0}" == "1" ]]; then
  forwarded_ports=()
  if [[ -n "${E2E_STORAGE_MYSQL_PORT:-}" ]]; then
    forwarded_ports+=("${E2E_STORAGE_MYSQL_PORT}")
  fi
  if [[ "${MINIO_API_PORT}" != "0" && -n "${MINIO_API_PORT}" ]]; then
    forwarded_ports+=("${MINIO_API_PORT}")
  fi
  if [[ "${E2E_SCHEDULER_REAL:-}" == "1" && -n "${E2E_DS_PORT:-}" ]]; then
    forwarded_ports+=("${E2E_DS_PORT}")
    if [[ -n "${BACKEND_HTTP_PORT:-}" ]]; then
      offline_runner_args+=(--reverse-netns-port "${BACKEND_HTTP_PORT}")
    fi
  fi
  for hdfs_port in \
    "${HDFS_NN_ALPHA_RPC_PORT:-}" \
    "${HDFS_NN_BETA_RPC_PORT:-}" \
    "${HDFS_NN_ALPHA_HTTP_PORT:-}" \
    "${HDFS_NN_BETA_HTTP_PORT:-}" \
    "${HDFS_DN_XFER_PORT:-}" \
    "${HDFS_DN_IPC_PORT:-}" \
    "${HDFS_DN_HTTP_PORT:-}"; do
    [[ -n "${hdfs_port}" ]] && forwarded_ports+=("${hdfs_port}")
  done
  for hdfs_rpc in "${E2E_HDFS_HA_RPC_1:-}" "${E2E_HDFS_HA_RPC_2:-}"; do
    if [[ "${hdfs_rpc}" =~ :([0-9]+)$ ]]; then
      forwarded_ports+=("${BASH_REMATCH[1]}")
    fi
  done
  if ((${#forwarded_ports[@]} > 0)); then
    unique_forwarded_ports=()
    for forwarded_port in "${forwarded_ports[@]}"; do
      [[ -n "${forwarded_port}" ]] || continue
      duplicate=0
      for existing_port in "${unique_forwarded_ports[@]:-}"; do
        [[ "${existing_port}" == "${forwarded_port}" ]] && duplicate=1
      done
      if ((duplicate == 0)); then
        unique_forwarded_ports+=("${forwarded_port}")
        offline_runner_args+=(--forward-host-port "${forwarded_port}")
      fi
    done
    forwarded_ports=("${unique_forwarded_ports[@]}")
  fi
  echo "[e2e-real] offline tier: kernel netns"
  echo "[e2e-real] forwarded host ports: ${forwarded_ports[*]:-none}"
fi
run_playwright() {
  if [[ "${E2E_OFFLINE_NETNS:-0}" == "1" ]]; then
    bash "${ROOT_DIR}/scripts/ci/run-offline-netns.sh" "${offline_runner_args[@]}" -- pnpm exec playwright test "$@"
  else
    pnpm exec playwright test "$@"
  fi
}
playwright_extra_args=()
if [[ -n "${PLAYWRIGHT_PROJECT}" ]]; then
  playwright_extra_args+=(--project "${PLAYWRIGHT_PROJECT}")
fi
if [[ -n "${PLAYWRIGHT_GREP}" ]]; then
  playwright_extra_args+=(--grep "${PLAYWRIGHT_GREP}")
fi

if [[ "${E2E_REAL_PLAYWRIGHT_SEQUENTIAL:-}" == "1" && "${#PLAYWRIGHT_SPECS[@]}" -gt 1 ]]; then
  status=0
  for spec in "${PLAYWRIGHT_SPECS[@]}"; do
    echo "[e2e-real] sequential isolated playwright run: ${spec}"
    pkill -f 'org.apache.seatunnel' >/dev/null 2>&1 || true
    pkill -f 'seatunnel-starter' >/dev/null 2>&1 || true
    pkill -f 'stx-java-proxy' >/dev/null 2>&1 || true
    sleep 2
    if ! run_playwright "${spec}" "${playwright_extra_args[@]}"; then
      status=$?
      echo "[e2e-real] sequential run failed for ${spec} (exit ${status})"
    fi
  done
  exit "${status}"
fi

playwright_args=("${PLAYWRIGHT_SPECS[@]}")
playwright_args+=("${playwright_extra_args[@]}")
run_playwright "${playwright_args[@]}"
