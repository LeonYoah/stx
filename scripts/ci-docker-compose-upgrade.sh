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
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

HTTP_PORT="${HTTP_PORT:-17800}"
GRPC_PORT="${GRPC_PORT:-17890}"
FRONTEND_PORT="${FRONTEND_PORT:-17880}"
SERVER_URL="http://127.0.0.1:${HTTP_PORT}"
API_BASE="${SERVER_URL}/api/v1"
FRONTEND_URL="http://127.0.0.1:${FRONTEND_PORT}"

RELEASES_DIR="${RELEASES_DIR:-$ROOT_DIR/dist/releases}"
COLLECT_DIR="${COLLECT_DIR:-$ROOT_DIR/dist/docker-compose-upgrade-artifacts}"
FROM_VERSION="${FROM_VERSION:-}"
TARGET_VERSION="${TARGET_VERSION:-}"
FROM_IMAGE_REGISTRY="${FROM_IMAGE_REGISTRY:-}"
TARGET_IMAGE_REGISTRY="${TARGET_IMAGE_REGISTRY:-local.stx.ci/stx}"
TARGET_IMAGE_TAG="${TARGET_IMAGE_TAG:-ci-amd64}"
KEEP_COMPOSE="${KEEP_COMPOSE:-false}"

LOG_PREFIX="ci-compose-upgrade"
WORK_DIR="$(mktemp -d)"
COMPOSE_DIR="$WORK_DIR/compose"
COMPOSE_PROJECT="stx-ci-compose-$$"
STX="$WORK_DIR/bin/stx"
CLI_NS="ci-compose"

ADMIN_USER="admin"
ADMIN_PASSWORD="${ADMIN_PASSWORD:-ci-compose-$(date +%s | tail -c 7)}"
SINK_PORT="${SINK_PORT:-18998}"
SINK_LOG="$WORK_DIR/webhook-sink.log"
CHANNEL_NAME="ci-compose-channel"
FOLDER_NAME="ci-compose-folder"

FROM_VER=""
FROM_MODE=""
FROM_BACKEND_IMAGE=""
FROM_FRONTEND_IMAGE=""
TARGET_VER=""
EXT_HOST_ID=""
EXT_AGENT_PID=""
EXPECTED_PROXY_V2_SHA=""
EXPECTED_PROXY_V3_SHA=""
EXPECTED_PREVIEW_SINK_SHA=""
EXPECTED_AGENT_SHA=""
PRE_AGENT_SHA=""
PRE_VM_PROXY_V2_SHA=""
PRE_VM_PROXY_V3_SHA=""
PRE_VM_PREVIEW_SINK_SHA=""
PRE_PKG_SHA=""
PRE_PLUGIN_SHA=""

usage() {
  cat <<'EOF'
Usage:
  scripts/ci-docker-compose-upgrade.sh [options]

Options:
  --from <tag>                 Baseline release tag (default: releases/latest, fallback local-base)
  --target <ver>               Target version (required unless TARGET_VERSION env set)
  --releases-dir <dir>         Directory containing split release assets (default: dist/releases)
  --from-registry <registry>   Baseline image registry (default: ghcr.io/<owner>)
  --image-registry <registry>  Target image registry (default: local.stx.ci/stx)
  --image-tag <tag>            Target image tag (default: ci-amd64)
  --collect-dir <dir>          Diagnostic artifact output directory
  -h, --help                   Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --from) FROM_VERSION="${2:-}"; shift 2 ;;
    --from=*) FROM_VERSION="${1#*=}"; shift ;;
    --target) TARGET_VERSION="${2:-}"; shift 2 ;;
    --target=*) TARGET_VERSION="${1#*=}"; shift ;;
    --releases-dir) RELEASES_DIR="${2:-}"; shift 2 ;;
    --releases-dir=*) RELEASES_DIR="${1#*=}"; shift ;;
    --from-registry) FROM_IMAGE_REGISTRY="${2:-}"; shift 2 ;;
    --from-registry=*) FROM_IMAGE_REGISTRY="${1#*=}"; shift ;;
    --image-registry) TARGET_IMAGE_REGISTRY="${2:-}"; shift 2 ;;
    --image-registry=*) TARGET_IMAGE_REGISTRY="${1#*=}"; shift ;;
    --image-tag) TARGET_IMAGE_TAG="${2:-}"; shift 2 ;;
    --image-tag=*) TARGET_IMAGE_TAG="${1#*=}"; shift ;;
    --collect-dir) COLLECT_DIR="${2:-}"; shift 2 ;;
    --collect-dir=*) COLLECT_DIR="${1#*=}"; shift ;;
    --keep-compose) KEEP_COMPOSE=true; shift ;;
    -h|--help)
      usage
      exit 0
      ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

# shellcheck source=scripts/lib/upgrade-verify-common.sh
source "$SCRIPT_DIR/lib/upgrade-verify-common.sh"

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

jq_check() {
  local json="$1"
  shift
  jq -e "$@" <<<"$json" >/dev/null 2>&1
}

docker_pull_with_retry() {
  local img="$1" attempt
  for attempt in 1 2 3; do
    if docker pull --platform linux/amd64 "$img" >/dev/null 2>&1; then
      return 0
    fi
    log "docker pull attempt $attempt failed: $img"
    sleep 3
  done
  return 1
}

extract_file_from_image() {
  local image="$1" src_path="$2" dst_path="$3" cid
  cid="$(docker create "$image")" || return 1
  if ! docker cp "${cid}:${src_path}" "$dst_path"; then
    docker rm -f "$cid" >/dev/null 2>&1 || true
    return 1
  fi
  docker rm -f "$cid" >/dev/null 2>&1 || true
  return 0
}

stop_ext_agent() {
  if [[ -n "${EXT_AGENT_PID:-}" ]]; then
    kill "$EXT_AGENT_PID" 2>/dev/null || true
    wait "$EXT_AGENT_PID" 2>/dev/null || true
    EXT_AGENT_PID=""
  fi
  pkill -f "$WORK_DIR/ext-agent/bin/stx-agent" 2>/dev/null || true
}

collect_and_cleanup() {
  local rc=$?
  mkdir -p "$COLLECT_DIR"
  docker ps -a >"$COLLECT_DIR/docker-ps.txt" 2>&1 || true
  docker logs stx-backend >"$COLLECT_DIR/stx-backend.log" 2>&1 || true
  docker logs stx-frontend >"$COLLECT_DIR/stx-frontend.log" 2>&1 || true
  if [[ -d "$WORK_DIR/ext-agent/logs" ]]; then
    cp -r "$WORK_DIR/ext-agent/logs" "$COLLECT_DIR/ext-agent-logs" 2>/dev/null || true
  fi
  [[ -f "$SINK_LOG" ]] && cp "$SINK_LOG" "$COLLECT_DIR/webhook-sink.log" 2>/dev/null || true

  stop_ext_agent || true
  stop_webhook_sink || true
  if [[ "$KEEP_COMPOSE" != true ]]; then
    if [[ -f "$COMPOSE_DIR/docker-compose.sqlite.yml" ]]; then
      (cd "$COMPOSE_DIR" && docker compose -p "$COMPOSE_PROJECT" -f docker-compose.sqlite.yml down -v --remove-orphans >/dev/null 2>&1) || true
    fi
    if [[ -f "$COMPOSE_DIR/compose.legacy.yml" ]]; then
      (cd "$COMPOSE_DIR" && docker compose -p "$COMPOSE_PROJECT" -f compose.legacy.yml down -v --remove-orphans >/dev/null 2>&1) || true
    fi
    docker rm -f stx-backend stx-frontend >/dev/null 2>&1 || true
    rm -rf "$WORK_DIR" 2>/dev/null || true
  else
    log "keeping Docker Compose services running for the browser check"
  fi
  exit "$rc"
}
trap collect_and_cleanup EXIT

resolve_target_version() {
  if [[ -n "$TARGET_VERSION" ]]; then
    TARGET_VER="${TARGET_VERSION#v}"
  else
    TARGET_VER="0.0.0-ci.${GITHUB_RUN_NUMBER:-$(date +%s)}"
  fi
  log "TARGET = $TARGET_VER"
}

prepare_cli_and_release_hashes() {
  mkdir -p "$WORK_DIR/bin"
  local f
  for f in stx-linux-amd64 stx-agent-linux-amd64 stx-agent-linux-arm64 stx-java-proxy-v2.jar stx-java-proxy-v3.jar stx-preview-sink.jar frontend-standalone-linux-amd64.tar.gz; do
    [[ -f "$RELEASES_DIR/$f" ]] || die "expected release artifact missing: $RELEASES_DIR/$f"
  done
  cp "$RELEASES_DIR/stx-linux-amd64" "$STX"
  chmod +x "$STX"

  EXPECTED_PROXY_V2_SHA="$(sha256_file "$RELEASES_DIR/stx-java-proxy-v2.jar")"
  EXPECTED_PROXY_V3_SHA="$(sha256_file "$RELEASES_DIR/stx-java-proxy-v3.jar")"
  EXPECTED_PREVIEW_SINK_SHA="$(sha256_file "$RELEASES_DIR/stx-preview-sink.jar")"
  EXPECTED_AGENT_SHA="$(sha256_file "$RELEASES_DIR/stx-agent-linux-amd64")"
  log "expected release sha256: proxy-v2=${EXPECTED_PROXY_V2_SHA:0:12} proxy-v3=${EXPECTED_PROXY_V3_SHA:0:12} preview-sink=${EXPECTED_PREVIEW_SINK_SHA:0:12} agent=${EXPECTED_AGENT_SHA:0:12}"
}

ensure_target_images() {
  local be="${TARGET_IMAGE_REGISTRY}/stx-backend:${TARGET_IMAGE_TAG}"
  local fe="${TARGET_IMAGE_REGISTRY}/stx-frontend:${TARGET_IMAGE_TAG}"
  if docker image inspect "$be" >/dev/null 2>&1 && docker image inspect "$fe" >/dev/null 2>&1; then
    log "reusing existing target images: $be, $fe"
    return 0
  fi

  local abs_releases abs_root_releases
  abs_releases="$(cd "$RELEASES_DIR" && pwd)"
  mkdir -p "$ROOT_DIR/dist/releases"
  abs_root_releases="$(cd "$ROOT_DIR/dist/releases" && pwd)"
  if [[ "$abs_releases" != "$abs_root_releases" ]]; then
    cp -f "$abs_releases"/* "$abs_root_releases/"
  fi

  local git_commit
  git_commit="$(git -C "$ROOT_DIR" rev-parse --short HEAD 2>/dev/null || echo ci)"
  log "building target backend and frontend images from dist/releases ..."
  docker buildx build \
    --platform linux/amd64 \
    --file "$ROOT_DIR/.github/docker/Dockerfile.backend" \
    --build-arg "APP_VERSION=v${TARGET_VER}" \
    --build-arg "GIT_COMMIT=${git_commit}" \
    --provenance=false \
    --sbom=false \
    --load \
    --tag "$be" \
    "$ROOT_DIR"
  docker buildx build \
    --platform linux/amd64 \
    --file "$ROOT_DIR/.github/docker/Dockerfile.frontend" \
    --build-arg "APP_VERSION=v${TARGET_VER}" \
    --build-arg "GIT_COMMIT=${git_commit}" \
    --provenance=false \
    --sbom=false \
    --load \
    --tag "$fe" \
    "$ROOT_DIR"
}

build_local_base_baseline() {
  require_cmds go docker
  local base_ver="0.0.0-base"
  local ctx="$WORK_DIR/local-base"
  mkdir -p "$ctx"

  log "building local fallback baseline ($base_ver) ..."
  local ldflags="-X github.com/LeonYoah/stx/internal/version.Version=${base_ver} -X github.com/LeonYoah/stx/internal/version.GitCommit=base -X github.com/LeonYoah/stx/internal/version.BuildTime=2026-01-01T00:00:00Z"
  (cd "$ROOT_DIR" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$ldflags" -o "$ctx/stx-base" .)
  (cd "$ROOT_DIR/agent" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$ldflags" -o "$ctx/stx-agent-base" ./cmd)

  printf 'stx-compose-smoke-sentinel-proxy-v2-%s\n' "$base_ver" >"$ctx/sentinel-v2.jar"
  printf 'stx-compose-smoke-sentinel-proxy-v3-%s\n' "$base_ver" >"$ctx/sentinel-v3.jar"
  printf 'stx-compose-smoke-sentinel-preview-sink-%s\n' "$base_ver" >"$ctx/sentinel-preview.jar"

  cat >"$ctx/Dockerfile" <<EOF
FROM ${TARGET_IMAGE_REGISTRY}/stx-backend:${TARGET_IMAGE_TAG}
COPY stx-base /opt/stx/stx
COPY stx-agent-base /opt/stx/lib/agent/stx-agent-linux-amd64
COPY stx-agent-base /opt/stx/default-lib/agent/stx-agent-linux-amd64
COPY sentinel-v2.jar /opt/stx/lib/stx-java-proxy-v2.jar
COPY sentinel-v2.jar /opt/stx/default-lib/stx-java-proxy-v2.jar
COPY sentinel-v3.jar /opt/stx/lib/stx-java-proxy-v3.jar
COPY sentinel-preview.jar /opt/stx/lib/stx-preview-sink.jar
COPY sentinel-v3.jar /opt/stx/default-lib/stx-java-proxy-v3.jar
COPY sentinel-preview.jar /opt/stx/default-lib/stx-preview-sink.jar
RUN chmod +x /opt/stx/stx /opt/stx/lib/agent/stx-agent-linux-amd64 /opt/stx/default-lib/agent/stx-agent-linux-amd64
EOF

  FROM_VER="$base_ver"
  FROM_MODE="local-base"
  FROM_BACKEND_IMAGE="local.stx.ci/stx/stx-backend:${base_ver}"
  FROM_FRONTEND_IMAGE="local.stx.ci/stx/stx-frontend:${base_ver}"

  if docker buildx inspect default >/dev/null 2>&1; then
    docker buildx build --builder default --load --pull=false --platform linux/amd64 -t "$FROM_BACKEND_IMAGE" "$ctx"
  else
    DOCKER_BUILDKIT=0 docker build --pull=false -t "$FROM_BACKEND_IMAGE" "$ctx"
  fi
  docker tag "${TARGET_IMAGE_REGISTRY}/stx-frontend:${TARGET_IMAGE_TAG}" "$FROM_FRONTEND_IMAGE"
  log "local fallback baseline ready: FROM=$FROM_VER"
}

resolve_from_baseline() {
  local from_tag=""
  if [[ -n "$FROM_VERSION" ]]; then
    from_tag="v${FROM_VERSION#v}"
  elif [[ -n "${GITHUB_REPOSITORY:-}" ]] && command -v gh >/dev/null 2>&1; then
    from_tag="$(gh release view --repo "$GITHUB_REPOSITORY" --json tagName -q .tagName 2>/dev/null || true)"
  fi

  local from_ver="${from_tag#v}"
  local reg="$FROM_IMAGE_REGISTRY"
  if [[ -z "$reg" && -n "${GITHUB_REPOSITORY_OWNER:-}" ]]; then
    reg="ghcr.io/$(printf '%s' "$GITHUB_REPOSITORY_OWNER" | tr '[:upper:]' '[:lower:]')"
  fi

  if [[ -n "$from_ver" && "$from_ver" != "$TARGET_VER" && -n "$reg" ]]; then
    local candidate_tag
    for candidate_tag in "$from_tag" "$from_ver"; do
      local be="${reg}/stx-backend:${candidate_tag}"
      local fe="${reg}/stx-frontend:${candidate_tag}"
      if docker_pull_with_retry "$be" && docker_pull_with_retry "$fe"; then
        local probe_agent="$WORK_DIR/probe-from-agent"
        if extract_file_from_image "$be" "/opt/stx/lib/agent/stx-agent-linux-amd64" "$probe_agent" \
            && [[ -s "$probe_agent" ]]; then
          rm -f "$probe_agent"
          FROM_VER="$from_ver"
          FROM_MODE="remote-registry"
          FROM_BACKEND_IMAGE="$be"
          FROM_FRONTEND_IMAGE="$fe"
          log "remote baseline resolved: FROM=$FROM_VER ($be)"
          return 0
        fi
        rm -f "$probe_agent"
      fi
    done
    notice "remote baseline images for $from_tag unavailable under $reg; using local fallback baseline"
  fi

  build_local_base_baseline
}

wait_for_ext_agent_online() {
  local host_id="$1" timeout="${2:-90}"
  local start now out
  start="$(date +%s)"
  while true; do
    out="$(api_call GET "/hosts/${host_id}" 2>/dev/null || true)"
    if jq_check "$out" '.data.is_online == true or .data.agent_status == "installed"'; then
      local su_out
      su_out="$(api_call GET "/self-upgrade/status" 2>/dev/null || true)"
      if jq_check "$su_out" --argjson id "$host_id" \
          '[.data.agents[]? | select(.host_id == $id and .online == true)] | length >= 1'; then
        return 0
      fi
    fi
    now="$(date +%s)"
    if ((now - start >= timeout)); then
      log "external agent for host $host_id not online within ${timeout}s"
      return 1
    fi
    sleep 3
  done
}

prepare_compose_workspace() {
  mkdir -p "$COMPOSE_DIR/data/stx" "$COMPOSE_DIR/data/stx-lib/packages" "$COMPOSE_DIR/data/stx-lib/plugins"

  sed -E \
    -e "s|^([[:space:]]*default_admin_password:[[:space:]]*).*|\1\"${ADMIN_PASSWORD}\"|" \
    -e "s|^([[:space:]]*external_url:[[:space:]]*).*|\1\"http://127.0.0.1:17800\"|" \
    "$ROOT_DIR/config.example.yaml" >"$COMPOSE_DIR/config.yaml"

  printf 'ci-user-seatunnel-package-%s\n' "$COMPOSE_PROJECT" >"$COMPOSE_DIR/data/stx-lib/packages/seatunnel-ci-sentinel.tar.gz"
  printf 'ci-user-connector-plugin-%s\n' "$COMPOSE_PROJECT" >"$COMPOSE_DIR/data/stx-lib/plugins/connector-ci-sentinel.jar"
  PRE_PKG_SHA="$(sha256_file "$COMPOSE_DIR/data/stx-lib/packages/seatunnel-ci-sentinel.tar.gz")"
  PRE_PLUGIN_SHA="$(sha256_file "$COMPOSE_DIR/data/stx-lib/plugins/connector-ci-sentinel.jar")"

  cat >"$COMPOSE_DIR/compose.legacy.yml" <<'YAML'
services:
  stx-backend:
    image: ${BACKEND_IMAGE}
    container_name: stx-backend
    restart: unless-stopped
    environment:
      TZ: Asia/Shanghai
      STX_DATABASE_TYPE: sqlite
      STX_DATABASE_SQLITE_PATH: ./data/stx.db
      STX_DEFAULT_ADMIN_PASSWORD: ${ADMIN_PASSWORD}
    volumes:
      - ./config.yaml:/opt/stx/config.yaml:ro
      - ./data/stx:/opt/stx/data
      - ./data/stx-lib:/opt/stx/lib
    ports:
      - "17800:17800"
      - "17890:17890"
    healthcheck:
      test: ["CMD-SHELL", "bash -c 'exec 3<>/dev/tcp/127.0.0.1/17800'"]
      interval: 3s
      timeout: 3s
      retries: 30
      start_period: 10s
    networks: [stx]

  stx-frontend:
    image: ${FRONTEND_IMAGE}
    container_name: stx-frontend
    restart: unless-stopped
    environment:
      TZ: Asia/Shanghai
      PORT: "17880"
      HOSTNAME: "0.0.0.0"
      BACKEND_BASE_URL: http://stx-backend:17800
    ports:
      - "17880:17880"
    depends_on:
      stx-backend:
        condition: service_healthy
    networks: [stx]

networks:
  stx:
    driver: bridge
YAML
}

start_external_agent() {
  jq -nc '{name:"ci-compose-vm",host_type:"bare_metal",ip_address:"127.0.0.1",description:"ci compose external vm agent"}' >"$WORK_DIR/ext-host.json"
  local out=""
  if cli_has host create && cli_call out host create --request-file "$WORK_DIR/ext-host.json" --confirm >/dev/null 2>&1; then
    EXT_HOST_ID="$(jq -r '.data.id // empty' <<<"$out")"
  else
    out="$(api_call POST "/hosts" -d @"$WORK_DIR/ext-host.json")"
    EXT_HOST_ID="$(jq -r '.data.id // empty' <<<"$out")"
  fi
  [[ -n "$EXT_HOST_ID" ]] || die "failed to create bare_metal host for external agent"

  local agent_dir="$WORK_DIR/ext-agent"
  mkdir -p "$agent_dir/bin" "$agent_dir/conf" "$agent_dir/lib" "$agent_dir/logs" "$agent_dir/packages" "$agent_dir/seatunnel"
  extract_file_from_image "$FROM_BACKEND_IMAGE" "/opt/stx/lib/agent/stx-agent-linux-amd64" "$agent_dir/bin/stx-agent" \
    || die "failed to extract FROM stx-agent binary from $FROM_BACKEND_IMAGE"
  chmod +x "$agent_dir/bin/stx-agent"

  printf 'stx-compose-vm-pre-proxy-v2-%s\n' "$FROM_VER" >"$agent_dir/lib/stx-java-proxy-v2.jar"
  printf 'stx-compose-vm-pre-proxy-v3-%s\n' "$FROM_VER" >"$agent_dir/lib/stx-java-proxy-v3.jar"
  printf 'stx-compose-vm-pre-preview-sink-%s\n' "$FROM_VER" >"$agent_dir/lib/stx-preview-sink.jar"
  PRE_VM_PROXY_V2_SHA="$(sha256_file "$agent_dir/lib/stx-java-proxy-v2.jar")"
  PRE_VM_PROXY_V3_SHA="$(sha256_file "$agent_dir/lib/stx-java-proxy-v3.jar")"
  PRE_VM_PREVIEW_SINK_SHA="$(sha256_file "$agent_dir/lib/stx-preview-sink.jar")"
  assert_true "pre-upgrade VM proxy-v2.jar differs from target" [ "$PRE_VM_PROXY_V2_SHA" != "$EXPECTED_PROXY_V2_SHA" ]
  assert_true "pre-upgrade VM proxy-v3.jar differs from target" [ "$PRE_VM_PROXY_V3_SHA" != "$EXPECTED_PROXY_V3_SHA" ]
  assert_true "pre-upgrade VM preview-sink.jar differs from target" [ "$PRE_VM_PREVIEW_SINK_SHA" != "$EXPECTED_PREVIEW_SINK_SHA" ]

  cat >"$agent_dir/conf/config.yaml" <<EOF
agent:
  id: "ci-compose-vm-agent"
  host_id: ${EXT_HOST_ID}
  ip: "127.0.0.1"
control_plane:
  addresses:
    - "127.0.0.1:${GRPC_PORT}"
  tls:
    enabled: false
  token: ""
heartbeat:
  interval: 5s
log:
  level: info
  file: "${agent_dir}/logs/agent.log"
  max_size: 20
  max_backups: 2
  max_age: 1
seatunnel:
  install_dir: "${agent_dir}/seatunnel"
  package_dir: "${agent_dir}/packages"
EOF

  (
    cd "$agent_dir" || exit 1
    export STX_JAVA_PROXY_HOME="$agent_dir"
    exec "$agent_dir/bin/stx-agent" --config "$agent_dir/conf/config.yaml"
  ) >"$agent_dir/logs/stdout.log" 2>&1 &
  EXT_AGENT_PID=$!
  assert_true "external VM stx-agent connects and reports online" wait_for_ext_agent_online "$EXT_HOST_ID" 90
}

verify_container_assets() {
  local label="$1"
  local got_v2 got_v3 got_preview got_agent
  got_v2="$(docker exec stx-backend sha256sum /opt/stx/lib/stx-java-proxy-v2.jar | awk '{print $1}')"
  got_v3="$(docker exec stx-backend sha256sum /opt/stx/lib/stx-java-proxy-v3.jar | awk '{print $1}')"
  got_preview="$(docker exec stx-backend sha256sum /opt/stx/lib/stx-preview-sink.jar | awk '{print $1}')"
  got_agent="$(docker exec stx-backend sha256sum /opt/stx/lib/agent/stx-agent-linux-amd64 | awk '{print $1}')"
  assert_true "${label}: container stx-java-proxy-v2.jar matches dist/releases" [ "$got_v2" = "$EXPECTED_PROXY_V2_SHA" ]
  assert_true "${label}: container stx-java-proxy-v3.jar matches dist/releases" [ "$got_v3" = "$EXPECTED_PROXY_V3_SHA" ]
  assert_true "${label}: container stx-preview-sink.jar matches dist/releases" [ "$got_preview" = "$EXPECTED_PREVIEW_SINK_SHA" ]
  assert_true "${label}: container stx-agent-linux-amd64 matches dist/releases" [ "$got_agent" = "$EXPECTED_AGENT_SHA" ]
  assert_true "${label}: container stx-agent-linux-amd64 refreshed from FROM" [ "$got_agent" != "$PRE_AGENT_SHA" ]

  local got_pkg got_plugin
  got_pkg="$(docker exec stx-backend sha256sum /opt/stx/lib/packages/seatunnel-ci-sentinel.tar.gz | awk '{print $1}')"
  got_plugin="$(docker exec stx-backend sha256sum /opt/stx/lib/plugins/connector-ci-sentinel.jar | awk '{print $1}')"
  assert_true "${label}: user package preserved inside container" [ "$got_pkg" = "$PRE_PKG_SHA" ]
  assert_true "${label}: user plugin preserved inside container" [ "$got_plugin" = "$PRE_PLUGIN_SHA" ]
}

run_compose_upgrade_flow() {
  prepare_compose_workspace

  log "Phase 1: starting FROM ($FROM_VER, $FROM_MODE) with legacy bare /opt/stx/lib bind mount ..."
  (
    cd "$COMPOSE_DIR"
    BACKEND_IMAGE="$FROM_BACKEND_IMAGE" \
    FRONTEND_IMAGE="$FROM_FRONTEND_IMAGE" \
    ADMIN_PASSWORD="$ADMIN_PASSWORD" \
    docker compose -p "$COMPOSE_PROJECT" -f compose.legacy.yml up -d
  )

  wait_for_version "$FROM_VER" 180
  wait_for_frontend "$FRONTEND_URL" 120

  PRE_AGENT_SHA="$(docker exec stx-backend sha256sum /opt/stx/lib/agent/stx-agent-linux-amd64 | awk '{print $1}')"
  assert_true "legacy host bind mount seeded stale FROM agent binary" \
    [ -f "$COMPOSE_DIR/data/stx-lib/agent/stx-agent-linux-amd64" ]
  assert_true "FROM agent binary differs from target" [ "$PRE_AGENT_SHA" != "$EXPECTED_AGENT_SHA" ]

  cli_login "$ADMIN_PASSWORD"
  start_webhook_sink "$SINK_PORT" "$SINK_LOG"
  seed_common_data "http://127.0.0.1:${SINK_PORT}/notify"
  start_external_agent
  printf 'stx-compose-bind-pre-preview-sink-%s\n' "$FROM_VER" | docker exec -i stx-backend sh -c 'cat > /opt/stx/lib/stx-preview-sink.jar'
  local pre_preview_sha
  pre_preview_sha="$(sha256_file "$COMPOSE_DIR/data/stx-lib/stx-preview-sink.jar")"
  assert_true "legacy host bind mount contains stale preview sink" [ "$pre_preview_sha" != "$EXPECTED_PREVIEW_SINK_SHA" ]

  log "Phase 2: upgrading to TARGET ($TARGET_VER) under legacy bare /opt/stx/lib mount ..."
  (
    cd "$COMPOSE_DIR"
    BACKEND_IMAGE="${TARGET_IMAGE_REGISTRY}/stx-backend:${TARGET_IMAGE_TAG}" \
    FRONTEND_IMAGE="${TARGET_IMAGE_REGISTRY}/stx-frontend:${TARGET_IMAGE_TAG}" \
    ADMIN_PASSWORD="$ADMIN_PASSWORD" \
    docker compose -p "$COMPOSE_PROJECT" -f compose.legacy.yml up -d
  )

  wait_for_version "$TARGET_VER" 180
  wait_for_frontend "$FRONTEND_URL" 120
  assert_common_post_upgrade "$TARGET_VER" "$FRONTEND_URL"
  verify_container_assets "legacy-mount-upgrade"

  assert_true "external VM agent reconnected after backend upgrade" wait_for_ext_agent_online "$EXT_HOST_ID" 90

  local su_status=""
  cli_call su_status self-upgrade status || die "self-upgrade status failed"
  assert_true "self-upgrade status reports deployment_type=docker" \
    jq_check "$su_status" '.data.deployment_type == "docker"'
  assert_true "self-upgrade status detects outdated external agent" \
    jq_check "$su_status" '.data.agents_outdated >= 1'

  log "Phase 2b: triggering external VM Agent + Proxy rollout to $TARGET_VER ..."
  local rollout_out=""
  assert_true "self-upgrade rollout-agents completes" \
    cli_call rollout_out self-upgrade rollout-agents --confirm --wait --timeout 4m
  printf '%s\n' "$rollout_out" >"$COLLECT_DIR/compose-rollout-agents.json"
  assert_true "agent rollout task succeeded" jq_check "$rollout_out" '.data.status == "succeeded"'
  assert_true "agent rollout StepAgent succeeded" \
    jq_check "$rollout_out" '[.data.steps[]? | select(.code=="agent")][0].status == "succeeded"'
  assert_true "agent rollout StepProxy succeeded" \
    jq_check "$rollout_out" '[.data.steps[]? | select(.code=="proxy")][0].status == "succeeded"'
  assert_true "external VM node proxy_status==updated" \
    jq_check "$rollout_out" --argjson id "$EXT_HOST_ID" \
      '[.data.agent_nodes[]? | select(.host_id == $id and .proxy_status == "updated")] | length == 1'

  local post_su=""
  cli_call post_su self-upgrade status || die "post-rollout self-upgrade status failed"
  assert_true "all external agents match target version after rollout" \
    jq_check "$post_su" '.data.agents_outdated == 0'
  assert_true "external host reports target agent version" \
    jq_check "$post_su" --argjson id "$EXT_HOST_ID" --arg ver "$TARGET_VER" \
      '[.data.agents[]? | select(.host_id == $id and .up_to_date == true and ((.version | ltrimstr("v")) == $ver))] | length == 1'

  local agent_dir="$WORK_DIR/ext-agent"
  assert_true "VM stx-java-proxy-v2.jar matches target" \
    [ "$(sha256_file "$agent_dir/lib/stx-java-proxy-v2.jar")" = "$EXPECTED_PROXY_V2_SHA" ]
  assert_true "VM stx-java-proxy-v3.jar matches target" \
    [ "$(sha256_file "$agent_dir/lib/stx-java-proxy-v3.jar")" = "$EXPECTED_PROXY_V3_SHA" ]
  assert_true "VM stx-java-proxy-v2.jar.bak preserves pre-upgrade jar" \
    [ "$(sha256_file "$agent_dir/lib/stx-java-proxy-v2.jar.bak")" = "$PRE_VM_PROXY_V2_SHA" ]
  assert_true "VM stx-java-proxy-v3.jar.bak preserves pre-upgrade jar" \
    [ "$(sha256_file "$agent_dir/lib/stx-java-proxy-v3.jar.bak")" = "$PRE_VM_PROXY_V3_SHA" ]
  assert_true "VM stx-preview-sink.jar matches target" \
    [ "$(sha256_file "$agent_dir/lib/stx-preview-sink.jar")" = "$EXPECTED_PREVIEW_SINK_SHA" ]
  assert_true "VM stx-preview-sink.jar.bak preserves pre-upgrade jar" \
    [ "$(sha256_file "$agent_dir/lib/stx-preview-sink.jar.bak")" = "$PRE_VM_PREVIEW_SINK_SHA" ]

  log "Phase 3: switching to current repo deploy/docker/docker-compose.sqlite.yml (subpath mounts) ..."
  cp "$ROOT_DIR/deploy/docker/compose.base.yml" "$COMPOSE_DIR/compose.base.yml"
  cp "$ROOT_DIR/deploy/docker/docker-compose.sqlite.yml" "$COMPOSE_DIR/docker-compose.sqlite.yml"
  (
    cd "$COMPOSE_DIR"
    docker compose -p "$COMPOSE_PROJECT" -f compose.legacy.yml down --remove-orphans >/dev/null 2>&1 || true
    STX_CONFIG_FILE="./config.yaml" \
    STX_IMAGE_REGISTRY="$TARGET_IMAGE_REGISTRY" \
    STX_IMAGE_TAG="$TARGET_IMAGE_TAG" \
    docker compose -p "$COMPOSE_PROJECT" -f docker-compose.sqlite.yml up -d
  )

  wait_for_version "$TARGET_VER" 180
  wait_for_frontend "$FRONTEND_URL" 120
  assert_common_post_upgrade "$TARGET_VER" "$FRONTEND_URL"
  verify_container_assets "subpath-mount-compose"
}

finish() {
  mkdir -p "$COLLECT_DIR"
  cat >"$COLLECT_DIR/summary.txt" <<EOF
from=$FROM_VER mode=$FROM_MODE target=$TARGET_VER
channel=$SEEDED_CHANNEL folder=$SEEDED_FOLDER ext_host_id=$EXT_HOST_ID
failed_asserts=${FAILED_ASSERTS[*]:-none}
EOF
  if ((${#FAILED_ASSERTS[@]} > 0)); then
    log "FAILED: ${FAILED_ASSERTS[*]}"
    exit 1
  fi
  log "all Docker Compose upgrade assertions passed: $FROM_VER ($FROM_MODE) -> $TARGET_VER"
}

main() {
  require_cmds docker curl jq python3
  docker compose version >/dev/null 2>&1 || die "docker compose v2 plugin is required"
  mkdir -p "$COLLECT_DIR"
  resolve_target_version
  prepare_cli_and_release_hashes
  ensure_target_images
  resolve_from_baseline
  run_compose_upgrade_flow
  finish
}

main "$@"
