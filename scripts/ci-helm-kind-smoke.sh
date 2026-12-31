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
CHART_DIR="$ROOT_DIR/deploy/helm/stx"

DRY_RUN=false
KEEP_CLUSTER=false
SKIP_LEG_B=false
CLUSTER_CREATED=false
EXT_AGENT_PID=""
VM_PROXY_PID=""
VM_PROXY_STATE_DIR=""
TERM_LOG_PID=""

KIND_CLUSTER_NAME="${KIND_CLUSTER_NAME:-stx-helm-ci}"
HTTP_NODE_PORT="${HTTP_NODE_PORT:-30880}"
GRPC_NODE_PORT="${GRPC_NODE_PORT:-30890}"
LEG_A_NS="${LEG_A_NS:-stx}"
PROXY_SMOKE_NS="${PROXY_SMOKE_NS:-stx-proxy-smoke}"
LEG_B_NS="${LEG_B_NS:-stx-aio-pg}"
VM_PROXY_PORT="${VM_PROXY_PORT:-18180}"
FAKE_PROXY_IMAGE="${FAKE_PROXY_IMAGE:-local.stx.ci/stx/fake-seatunnel-proxy:ci}"
K8S_PROXY_APP_CODE="ci-k8s-proxy-smoke"
K8S_PROXY_SHA_ANNOTATION="stx.seatunnel.apache.org/jar-sha256"

TARGET_VERSION="${TARGET_VERSION:-0.0.0-ci.${GITHUB_RUN_NUMBER:-0}}"
FROM_OCI="${FROM_OCI:-}"
FROM_VERSION="${FROM_VERSION:-}"
FROM_IMAGE_REGISTRY="${FROM_IMAGE_REGISTRY:-}"
TARGET_IMAGE_REGISTRY="${TARGET_IMAGE_REGISTRY:-local.stx.ci/stx}"
TARGET_IMAGE_TAG="${TARGET_IMAGE_TAG:-ci-amd64}"
RELEASES_DIR="${RELEASES_DIR:-$ROOT_DIR/dist/releases}"
COLLECT_DIR="${COLLECT_DIR:-$ROOT_DIR/dist/helm-kind-artifacts}"

WORK_DIR="$(mktemp -d)"
export XDG_CONFIG_HOME="$WORK_DIR/xdg-config"
mkdir -p "$XDG_CONFIG_HOME"

usage() {
  cat <<'EOF'
Usage:
  scripts/ci-helm-kind-smoke.sh [options]

Options:
  --dry-run                    Validate options, render kind config, lint & template Leg A/B charts
  --target-version <ver>       Target release version (default: 0.0.0-ci.<run>)
  --from-oci <oci-ref>         Baseline GHCR OCI chart ref (default: oci://ghcr.io/<owner>/charts/stx)
  --from-version <ver>         Explicit baseline chart/image version
  --from-image-registry <reg>  Baseline image registry override
  --image-registry <reg>       Target image registry (default: local.stx.ci/stx)
  --image-tag <tag>            Target image tag (default: ci-amd64)
  --releases-dir <dir>         Release artifacts dir for SHA256 verification (default: dist/releases)
  --collect-dir <dir>          Diagnostic artifacts output dir (default: dist/helm-kind-artifacts)
  --cluster-name <name>        kind cluster name (default: stx-helm-ci)
  --http-node-port <port>      Frontend/API NodePort (default: 30880)
  --grpc-node-port <port>      gRPC NodePort for external VM Agent (default: 30890)
  --keep-cluster               Keep kind cluster on exit
  --skip-leg-b                 Skip Leg B (allInOne + PostgreSQL)
  -h, --help                   Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run) DRY_RUN=true; shift ;;
    --keep-cluster) KEEP_CLUSTER=true; shift ;;
    --skip-leg-b) SKIP_LEG_B=true; shift ;;
    --target-version) TARGET_VERSION="${2:-}"; shift 2 ;;
    --target-version=*) TARGET_VERSION="${1#*=}"; shift ;;
    --from-oci) FROM_OCI="${2:-}"; shift 2 ;;
    --from-oci=*) FROM_OCI="${1#*=}"; shift ;;
    --from-version) FROM_VERSION="${2:-}"; shift 2 ;;
    --from-version=*) FROM_VERSION="${1#*=}"; shift ;;
    --from-image-registry) FROM_IMAGE_REGISTRY="${2:-}"; shift 2 ;;
    --from-image-registry=*) FROM_IMAGE_REGISTRY="${1#*=}"; shift ;;
    --image-registry) TARGET_IMAGE_REGISTRY="${2:-}"; shift 2 ;;
    --image-registry=*) TARGET_IMAGE_REGISTRY="${1#*=}"; shift ;;
    --image-tag) TARGET_IMAGE_TAG="${2:-}"; shift 2 ;;
    --image-tag=*) TARGET_IMAGE_TAG="${1#*=}"; shift ;;
    --releases-dir) RELEASES_DIR="${2:-}"; shift 2 ;;
    --releases-dir=*) RELEASES_DIR="${1#*=}"; shift ;;
    --collect-dir) COLLECT_DIR="${2:-}"; shift 2 ;;
    --collect-dir=*) COLLECT_DIR="${1#*=}"; shift ;;
    --cluster-name) KIND_CLUSTER_NAME="${2:-}"; shift 2 ;;
    --cluster-name=*) KIND_CLUSTER_NAME="${1#*=}"; shift ;;
    --http-node-port) HTTP_NODE_PORT="${2:-}"; shift 2 ;;
    --http-node-port=*) HTTP_NODE_PORT="${1#*=}"; shift ;;
    --grpc-node-port) GRPC_NODE_PORT="${2:-}"; shift 2 ;;
    --grpc-node-port=*) GRPC_NODE_PORT="${1#*=}"; shift ;;
    -h|--help)
      usage
      exit 0
      ;;
    *) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

TARGET_VER="${TARGET_VERSION#v}"
if [[ -z "$FROM_OCI" && -n "${GITHUB_REPOSITORY_OWNER:-}" ]]; then
  owner_lower="$(printf '%s' "$GITHUB_REPOSITORY_OWNER" | tr '[:upper:]' '[:lower:]')"
  FROM_OCI="oci://ghcr.io/${owner_lower}/charts/stx"
fi

LOG_PREFIX="helm-kind-smoke"
CLI_NS="ci-helm"
SERVER_URL="http://127.0.0.1:${HTTP_NODE_PORT}"
API_BASE="${SERVER_URL}/api/v1"
FRONTEND_URL="${SERVER_URL}"
STX="$WORK_DIR/bin/stx"
SINK_PORT="${SINK_PORT:-18999}"
SINK_LOG="$WORK_DIR/webhook-sink.log"

# shellcheck source=scripts/lib/upgrade-verify-common.sh
source "$SCRIPT_DIR/lib/upgrade-verify-common.sh"

FROM_MODE=""
FROM_VER=""
FROM_CHART=""
FROM_IMAGE_TAG=""
FROM_BACKEND_IMAGE=""
FROM_FRONTEND_IMAGE=""
TARGET_CHART_TGZ=""
EXPECTED_PROXY_V2_SHA=""
EXPECTED_PROXY_V3_SHA=""
EXPECTED_PREVIEW_SINK_SHA=""
EXPECTED_AGENT_SHA=""
PRE_SESSION_SECRET_SHA=""
PRE_ADMIN_PASSWORD_SHA=""
PRE_AGENT_SHA=""
LOCAL_HOST_ID=""
TOKEN_HOST_ID=""
EXT_HOST_ID=""
FAKE_JAVA_HOST_BIN=""
PRE_VM_PROXY_V2_SHA=""
PRE_VM_PROXY_V3_SHA=""
PRE_VM_PREVIEW_SINK_SHA=""
PRE_VM_PROXY_PID=""
PRE_K8S_PROXY_JAR_SHA=""
PRE_K8S_PROXY_TEMPLATE_SHA=""
PRE_K8S_PROXY_POD_UID=""

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

sha256_stdin() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  else
    shasum -a 256 | awk '{print $1}'
  fi
}

jq_check() {
  local data="$1"
  shift
  jq -e "$@" <<<"$data" >/dev/null
}

stop_ext_agent() {
  if [[ -n "${EXT_AGENT_PID:-}" ]]; then
    kill "$EXT_AGENT_PID" 2>/dev/null || true
    wait "$EXT_AGENT_PID" 2>/dev/null || true
    EXT_AGENT_PID=""
  fi
}

stop_vm_proxy() {
  local pid=""
  if [[ -n "${VM_PROXY_STATE_DIR:-}" && -f "${VM_PROXY_STATE_DIR}/service.pid" ]]; then
    pid="$(tr -d ' \r\n' <"${VM_PROXY_STATE_DIR}/service.pid" 2>/dev/null || true)"
    if [[ "$pid" =~ ^[0-9]+$ && "$pid" -gt 0 ]]; then
      kill "$pid" 2>/dev/null || true
    fi
  fi
  if [[ -n "${VM_PROXY_PID:-}" && "${VM_PROXY_PID}" != "$pid" ]]; then
    kill "$VM_PROXY_PID" 2>/dev/null || true
  fi
  VM_PROXY_PID=""
}

stop_term_log_stream() {
  if [[ -n "${TERM_LOG_PID:-}" ]]; then
    kill "$TERM_LOG_PID" 2>/dev/null || true
    wait "$TERM_LOG_PID" 2>/dev/null || true
    TERM_LOG_PID=""
  fi
}

snapshot_namespace_diagnostics() {
  local ns="$1"
  local out_dir="$2"
  mkdir -p "$out_dir"
  kubectl -n "$ns" get all,pvc,cm,role,rolebinding,events -o yaml >"$out_dir/resources.yaml" 2>&1 || true
  kubectl -n "$ns" get secrets -o json 2>/dev/null \
    | jq 'del(.items[].data, .items[].stringData)' >"$out_dir/secrets-redacted.json" 2>&1 || true
  local pod
  for pod in $(kubectl -n "$ns" get pods -o jsonpath='{.items[*].metadata.name}' 2>/dev/null || true); do
    kubectl -n "$ns" logs "$pod" --all-containers=true --tail=500 >"$out_dir/pod-${pod}.log" 2>&1 || true
    kubectl -n "$ns" logs "$pod" --all-containers=true --previous --tail=500 >"$out_dir/pod-${pod}-previous.log" 2>&1 || true
  done
}

collect_k8s_diagnostics() {
  mkdir -p "$COLLECT_DIR"
  if [[ "$CLUSTER_CREATED" == "true" ]]; then
    kind export logs "$COLLECT_DIR/kind-logs" --name "$KIND_CLUSTER_NAME" >/dev/null 2>&1 || true
    kubectl get all,pvc,cm,role,rolebinding,events -A -o yaml >"$COLLECT_DIR/k8s-resources.yaml" 2>&1 || true
    kubectl get secrets -A -o json 2>/dev/null \
      | jq 'del(.items[].data, .items[].stringData)' >"$COLLECT_DIR/k8s-secrets-redacted.json" 2>&1 || true
    local ns
    for ns in "$LEG_A_NS" "$PROXY_SMOKE_NS" "$LEG_B_NS"; do
      if kubectl get namespace "$ns" >/dev/null 2>&1; then
        snapshot_namespace_diagnostics "$ns" "$COLLECT_DIR/ns-${ns}"
      fi
    done
  fi
  if [[ -d "$WORK_DIR/ext-agent/logs" ]]; then
    mkdir -p "$COLLECT_DIR/ext-agent-logs"
    cp -r "$WORK_DIR/ext-agent/logs/." "$COLLECT_DIR/ext-agent-logs/" 2>/dev/null || true
  fi
  if [[ -f "$WORK_DIR/leg-b-term.log" ]]; then
    cp "$WORK_DIR/leg-b-term.log" "$COLLECT_DIR/leg-b-term.log" 2>/dev/null || true
  fi
  local cfg
  cfg="$(cli_config_path)"
  if [[ -f "$cfg" ]]; then
    sed -E 's/(token:).*/\1 <redacted>/' "$cfg" >"$COLLECT_DIR/cli-config-redacted.yaml" 2>/dev/null || true
  fi
  log "diagnostics collected under $COLLECT_DIR"
}

on_exit() {
  local rc=$?
  stop_term_log_stream || true
  stop_vm_proxy || true
  stop_ext_agent || true
  stop_webhook_sink || true
  if [[ "$DRY_RUN" != "true" ]]; then
    collect_k8s_diagnostics || true
    if [[ "$CLUSTER_CREATED" == "true" && "$KEEP_CLUSTER" != "true" ]]; then
      kind delete cluster --name "$KIND_CLUSTER_NAME" >/dev/null 2>&1 || true
    fi
  fi
  rm -rf "$WORK_DIR"
  exit "$rc"
}
trap on_exit EXIT

write_kind_config() {
  local out="$1"
  cat >"$out" <<EOF
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
    extraPortMappings:
      - containerPort: ${HTTP_NODE_PORT}
        hostPort: ${HTTP_NODE_PORT}
        listenAddress: "127.0.0.1"
      - containerPort: ${GRPC_NODE_PORT}
        hostPort: ${GRPC_NODE_PORT}
        listenAddress: "127.0.0.1"
EOF
}

run_dry_run() {
  require_cmds helm grep
  [[ -d "$CHART_DIR" ]] || die "chart directory not found: $CHART_DIR"
  [[ "$HTTP_NODE_PORT" =~ ^[0-9]+$ ]] || die "invalid --http-node-port: $HTTP_NODE_PORT"
  [[ "$GRPC_NODE_PORT" =~ ^[0-9]+$ ]] || die "invalid --grpc-node-port: $GRPC_NODE_PORT"
  [[ "$VM_PROXY_PORT" =~ ^[0-9]+$ ]] || die "invalid VM_PROXY_PORT: $VM_PROXY_PORT"

  local kind_cfg="$WORK_DIR/kind-config.yaml"
  write_kind_config "$kind_cfg"
  grep -q "containerPort: ${HTTP_NODE_PORT}" "$kind_cfg" || die "kind config missing HTTP NodePort"
  grep -q "containerPort: ${GRPC_NODE_PORT}" "$kind_cfg" || die "kind config missing gRPC NodePort"

  log "dry-run: linting chart $CHART_DIR ..."
  helm lint "$CHART_DIR"

  log "dry-run: rendering Leg A (split + sqlite + NodePort HTTP/gRPC) ..."
  local leg_a_yaml="$WORK_DIR/dry-run-leg-a.yaml"
  helm template stx "$CHART_DIR" -n "$LEG_A_NS" \
    --set "image.registry=${TARGET_IMAGE_REGISTRY}" \
    --set "image.tag=${TARGET_IMAGE_TAG}" \
    --set "image.pullPolicy=IfNotPresent" \
    --set "database.type=sqlite" \
    --set "mysql.enabled=false" \
    --set "postgresql.enabled=false" \
    --set "persistence.enabled=true" \
    --set "persistence.size=2Gi" \
    --set "service.type=NodePort" \
    --set "service.nodePort=${HTTP_NODE_PORT}" \
    --set "grpc.service.type=NodePort" \
    --set "grpc.service.nodePort=${GRPC_NODE_PORT}" \
    --set "grpc.externalAddr=127.0.0.1:${GRPC_NODE_PORT}" \
    --set "localCluster.autoRegister=true" \
    --set "rbac.create=true" \
    --set "rbac.targetNamespaces={${LEG_A_NS},${PROXY_SMOKE_NS}}" \
    --set "rbac.allowDelete=true" \
    >"$leg_a_yaml"

  grep -q "name: stx-backend" "$leg_a_yaml" || die "Leg A render missing stx-backend"
  grep -q "name: stx-frontend" "$leg_a_yaml" || die "Leg A render missing stx-frontend"
  grep -q "name: stx-grpc" "$leg_a_yaml" || die "Leg A render missing stx-grpc Service"
  grep -q "nodePort: ${HTTP_NODE_PORT}" "$leg_a_yaml" || die "Leg A render missing HTTP nodePort ${HTTP_NODE_PORT}"
  grep -q "nodePort: ${GRPC_NODE_PORT}" "$leg_a_yaml" || die "Leg A render missing gRPC nodePort ${GRPC_NODE_PORT}"
  grep -q "STX_GRPC_EXTERNAL_ADDR" "$leg_a_yaml" || die "Leg A render missing STX_GRPC_EXTERNAL_ADDR"
  grep -q "namespace: ${LEG_A_NS}" "$leg_a_yaml" || die "Leg A render missing RBAC for namespace ${LEG_A_NS}"
  grep -q "namespace: ${PROXY_SMOKE_NS}" "$leg_a_yaml" || die "Leg A render missing RBAC for namespace ${PROXY_SMOKE_NS}"
  grep -q "subPath: lib/packages" "$leg_a_yaml" || die "Leg A render missing subPath lib/packages"
  grep -q "subPath: lib/plugins" "$leg_a_yaml" || die "Leg A render missing subPath lib/plugins"
  grep -q "subPath: logs" "$leg_a_yaml" || die "Leg A render missing subPath logs"
  if grep -qE "name: stx-(mysql|postgresql)$" "$leg_a_yaml"; then
    die "Leg A SQLite render unexpectedly includes built-in database workload"
  fi

  log "dry-run: rendering Leg B (allInOne + built-in PostgreSQL) ..."
  local leg_b_yaml="$WORK_DIR/dry-run-leg-b.yaml"
  helm template stx "$CHART_DIR" -n "$LEG_B_NS" \
    --set "image.registry=${TARGET_IMAGE_REGISTRY}" \
    --set "image.tag=${TARGET_IMAGE_TAG}" \
    --set "image.pullPolicy=IfNotPresent" \
    --set "allInOne.enabled=true" \
    --set "postgresql.enabled=true" \
    --set "postgresql.image.pullPolicy=IfNotPresent" \
    --set "persistence.size=2Gi" \
    --set "postgresql.persistence.size=2Gi" \
    --set "service.type=NodePort" \
    --set "service.nodePort=${HTTP_NODE_PORT}" \
    >"$leg_b_yaml"

  grep -q "name: stx-postgresql" "$leg_b_yaml" || die "Leg B render missing stx-postgresql"
  grep -q "name: wait-for-postgresql" "$leg_b_yaml" || die "Leg B render missing wait-for-postgresql initContainer"
  grep -q 'value: "postgres"' "$leg_b_yaml" || die "Leg B render missing STX_DATABASE_TYPE=postgres"

  if command -v go >/dev/null 2>&1; then
    local dry_fake_dir="$WORK_DIR/dry-run-fake-java"
    write_fake_java_source "$dry_fake_dir"
    (cd "$dry_fake_dir" && CGO_ENABLED=0 go build -o "$dry_fake_dir/fake-java" .) \
      || die "dry-run failed to compile embedded fake-java stub"
  fi

  log "dry-run validation passed (target=${TARGET_VER}, registry=${TARGET_IMAGE_REGISTRY}, tag=${TARGET_IMAGE_TAG})"
}

docker_pull_with_retry() {
  local image="$1"
  local attempt
  for attempt in 1 2 3; do
    if docker pull --platform linux/amd64 "$image"; then
      return 0
    fi
    log "docker pull attempt $attempt failed: $image"
    sleep $((attempt * 5))
  done
  return 1
}

kind_load_images_containerd() {
  local platform="${KIND_IMAGE_PLATFORM:-linux/amd64}"
  local nodes=()
  local node
  while IFS= read -r node; do
    [[ -n "$node" ]] && nodes+=("$node")
  done < <(kind get nodes --name "$KIND_CLUSTER_NAME")
  ((${#nodes[@]} > 0)) || die "no kind nodes found for cluster $KIND_CLUSTER_NAME"

  local img archive
  for img in "$@"; do
    archive="$WORK_DIR/kind-image.tar"
    rm -f "$archive"
    if ! docker save --platform "$platform" -o "$archive" "$img" 2>/dev/null; then
      docker save -o "$archive" "$img"
    fi
    if ! kind load image-archive "$archive" --name "$KIND_CLUSTER_NAME"; then
      log "kind load image-archive failed for $img; importing via ctr --platform $platform"
      for node in "${nodes[@]}"; do
        docker exec --privileged -i "$node" \
          ctr --namespace=k8s.io images import --platform "$platform" --digests --snapshotter=overlayfs - <"$archive"
      done
    fi
    rm -f "$archive"
  done
}

kind_load_images() {
  if docker info --format '{{.DriverStatus}}' 2>/dev/null | grep -q 'io.containerd.snapshotter'; then
    kind_load_images_containerd "$@"
    return 0
  fi
  if ! kind load docker-image --name "$KIND_CLUSTER_NAME" "$@"; then
    log "kind load docker-image failed; retrying with single-platform image archive import"
    kind_load_images_containerd "$@"
  fi
}

extract_file_from_image() {
  local image="$1"
  local src_path="$2"
  local dst_path="$3"
  local cid
  cid="$(docker create "$image")" || return 1
  if ! docker cp "${cid}:${src_path}" "$dst_path"; then
    docker rm -f "$cid" >/dev/null 2>&1 || true
    return 1
  fi
  docker rm -f "$cid" >/dev/null 2>&1 || true
  return 0
}

prepare_cli_and_release_hashes() {
  mkdir -p "$WORK_DIR/bin"
  if [[ -f "$RELEASES_DIR/stx-linux-amd64" ]]; then
    cp "$RELEASES_DIR/stx-linux-amd64" "$STX"
  else
    extract_file_from_image "${TARGET_IMAGE_REGISTRY}/stx-backend:${TARGET_IMAGE_TAG}" "/opt/stx/stx" "$STX" \
      || die "cannot locate stx binary in $RELEASES_DIR or target backend image"
  fi
  chmod +x "$STX"

  local f
  for f in stx-java-proxy-v2.jar stx-java-proxy-v3.jar stx-preview-sink.jar stx-agent-linux-amd64; do
    [[ -f "$RELEASES_DIR/$f" ]] || die "expected release artifact missing: $RELEASES_DIR/$f"
  done
  EXPECTED_PROXY_V2_SHA="$(sha256_file "$RELEASES_DIR/stx-java-proxy-v2.jar")"
  EXPECTED_PROXY_V3_SHA="$(sha256_file "$RELEASES_DIR/stx-java-proxy-v3.jar")"
  EXPECTED_PREVIEW_SINK_SHA="$(sha256_file "$RELEASES_DIR/stx-preview-sink.jar")"
  EXPECTED_AGENT_SHA="$(sha256_file "$RELEASES_DIR/stx-agent-linux-amd64")"
  log "expected release sha256: proxy-v2=${EXPECTED_PROXY_V2_SHA:0:12} proxy-v3=${EXPECTED_PROXY_V3_SHA:0:12} preview-sink=${EXPECTED_PREVIEW_SINK_SHA:0:12} agent=${EXPECTED_AGENT_SHA:0:12}"
}

build_local_base_baseline() {
  require_cmds go docker helm
  local base_ver="0.0.0-base"
  local ctx="$WORK_DIR/local-base"
  mkdir -p "$ctx" "$WORK_DIR/from-chart"

  log "building local fallback baseline ($base_ver) ..."
  local ldflags="-X github.com/LeonYoah/stx/internal/version.Version=${base_ver} -X github.com/LeonYoah/stx/internal/version.GitCommit=base -X github.com/LeonYoah/stx/internal/version.BuildTime=2026-01-01T00:00:00Z"
  (cd "$ROOT_DIR" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$ldflags" -o "$ctx/stx-base" .)
  (cd "$ROOT_DIR/agent" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$ldflags" -o "$ctx/stx-agent-base" ./cmd)

  printf 'stx-helm-smoke-sentinel-proxy-v2-%s\n' "$base_ver" >"$ctx/sentinel-v2.jar"
  printf 'stx-helm-smoke-sentinel-proxy-v3-%s\n' "$base_ver" >"$ctx/sentinel-v3.jar"
  printf 'stx-helm-smoke-sentinel-preview-sink-%s\n' "$base_ver" >"$ctx/sentinel-preview.jar"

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

  FROM_IMAGE_REGISTRY="local.stx.ci/stx"
  FROM_IMAGE_TAG="$base_ver"
  FROM_BACKEND_IMAGE="${FROM_IMAGE_REGISTRY}/stx-backend:${FROM_IMAGE_TAG}"
  FROM_FRONTEND_IMAGE="${FROM_IMAGE_REGISTRY}/stx-frontend:${FROM_IMAGE_TAG}"

  if docker buildx inspect default >/dev/null 2>&1; then
    docker buildx build --builder default --load --pull=false --platform linux/amd64 -t "$FROM_BACKEND_IMAGE" "$ctx"
  else
    DOCKER_BUILDKIT=0 docker build --pull=false -t "$FROM_BACKEND_IMAGE" "$ctx"
  fi
  docker tag "${TARGET_IMAGE_REGISTRY}/stx-frontend:${TARGET_IMAGE_TAG}" "$FROM_FRONTEND_IMAGE"

  helm package "$CHART_DIR" --version "$base_ver" --app-version "$base_ver" -d "$WORK_DIR/from-chart" >/dev/null
  FROM_CHART="$WORK_DIR/from-chart/stx-${base_ver}.tgz"
  FROM_VER="$base_ver"
  FROM_MODE="local-base"
  log "local fallback baseline ready: FROM=$FROM_VER"
}

resolve_from_baseline() {
  mkdir -p "$WORK_DIR/from-chart"
  if [[ -n "$FROM_OCI" ]]; then
    local pulled=false
    if [[ -n "$FROM_VERSION" ]]; then
      if helm pull "$FROM_OCI" --version "${FROM_VERSION#v}" --destination "$WORK_DIR/from-chart" >/dev/null 2>&1; then
        pulled=true
      fi
    else
      if helm pull "$FROM_OCI" --destination "$WORK_DIR/from-chart" >/dev/null 2>&1; then
        pulled=true
      elif helm pull "$FROM_OCI" --devel --destination "$WORK_DIR/from-chart" >/dev/null 2>&1; then
        pulled=true
      fi
    fi

    if [[ "$pulled" == "true" ]]; then
      local tgz
      tgz="$(find "$WORK_DIR/from-chart" -maxdepth 1 -type f -name 'stx-*.tgz' | head -1)"
      if [[ -n "$tgz" ]]; then
        local chart_meta app_ver chart_ver remote_ver
        chart_meta="$(helm show chart "$tgz" 2>/dev/null || true)"
        app_ver="$(awk -F': *' '$1=="appVersion"{gsub(/["'\'']/, "", $2); print $2}' <<<"$chart_meta" | head -1)"
        chart_ver="$(awk -F': *' '$1=="version"{gsub(/["'\'']/, "", $2); print $2}' <<<"$chart_meta" | head -1)"
        remote_ver="${app_ver:-$chart_ver}"
        remote_ver="${remote_ver#v}"

        local derived_reg="$FROM_IMAGE_REGISTRY"
        if [[ -z "$derived_reg" ]]; then
          derived_reg="${FROM_OCI#oci://}"
          derived_reg="${derived_reg%/charts/stx}"
        fi

        if [[ -n "$remote_ver" && "$remote_ver" != "$TARGET_VER" ]] \
            && helm show values "$tgz" 2>/dev/null | grep -q '^grpc:' \
            && docker_pull_with_retry "${derived_reg}/stx-backend:${remote_ver}" \
            && docker_pull_with_retry "${derived_reg}/stx-frontend:${remote_ver}"; then
          local probe_agent="$WORK_DIR/probe-from-agent"
          if extract_file_from_image "${derived_reg}/stx-backend:${remote_ver}" "/opt/stx/lib/agent/stx-agent-linux-amd64" "$probe_agent" \
              && [[ -s "$probe_agent" ]]; then
            rm -f "$probe_agent"
            FROM_MODE="remote-oci"
            FROM_VER="$remote_ver"
            FROM_CHART="$tgz"
            FROM_IMAGE_REGISTRY="$derived_reg"
            FROM_IMAGE_TAG="$remote_ver"
            FROM_BACKEND_IMAGE="${FROM_IMAGE_REGISTRY}/stx-backend:${FROM_IMAGE_TAG}"
            FROM_FRONTEND_IMAGE="${FROM_IMAGE_REGISTRY}/stx-frontend:${FROM_IMAGE_TAG}"
            log "remote OCI baseline resolved: FROM=$FROM_VER ($FROM_CHART)"
            return 0
          fi
          rm -f "$probe_agent"
        else
          notice "remote OCI chart ($remote_ver) equals target ($TARGET_VER) or images/values unavailable; using local fallback baseline"
        fi
      fi
    else
      notice "could not pull baseline chart from $FROM_OCI; using local fallback baseline"
    fi
  fi

  build_local_base_baseline
}

create_kind_cluster() {
  local kind_cfg="$WORK_DIR/kind-config.yaml"
  write_kind_config "$kind_cfg"
  if kind get clusters 2>/dev/null | grep -qxF "$KIND_CLUSTER_NAME"; then
    kind delete cluster --name "$KIND_CLUSTER_NAME"
  fi
  log "creating kind cluster $KIND_CLUSTER_NAME ..."
  kind create cluster --name "$KIND_CLUSTER_NAME" --config "$kind_cfg" --wait 120s
  CLUSTER_CREATED=true
  kubectl cluster-info
  kubectl wait --for=condition=Ready node --all --timeout=120s
}

run_real_rbac_contract_if_present() {
  if ! command -v go >/dev/null 2>&1; then
    notice "go binary not found; skipping Step 0 TestMinimalRBACLiveAPIServer"
    return 0
  fi
  if grep -rq 'func TestMinimalRBACLiveAPIServer' "$ROOT_DIR/internal/pkg/k8s" 2>/dev/null; then
    local kubeconfig="$WORK_DIR/kind-kubeconfig.yaml"
    kind get kubeconfig --name "$KIND_CLUSTER_NAME" >"$kubeconfig"
    log "Step 0: running TestMinimalRBACLiveAPIServer against live kind APIServer ..."
    (
      cd "$ROOT_DIR"
      STX_REAL_KUBECONFIG="$kubeconfig" \
      STX_REQUIRE_REAL_K8S_RBAC=1 \
      go test ./internal/pkg/k8s -run '^TestMinimalRBACLiveAPIServer$' -count=1 -v
    ) || die "Step 0 TestMinimalRBACLiveAPIServer failed"
    log "Step 0: TestMinimalRBACLiveAPIServer passed"
  else
    notice "Step 0: TestMinimalRBACLiveAPIServer not present in internal/pkg/k8s; skipping"
  fi
}

delete_host_by_id() {
  local host_id="$1"
  local idem_key
  idem_key="ci-del-host-${host_id}-$(date +%s)"
  local resp_file="$WORK_DIR/del-host-resp.json"
  local code
  code="$(curl -sS -o "$resp_file" -w '%{http_code}' -X DELETE \
    -H "Authorization: Bearer $(cli_token)" \
    -H "X-STX-Client: cli" \
    -H "Idempotency-Key: ${idem_key}" \
    -H "X-STX-Confirm: true" \
    "${API_BASE}/hosts/${host_id}" 2>/dev/null || true)"
  if [[ "$code" == "200" ]]; then
    return 0
  fi
  if [[ "$code" == "428" ]]; then
    local conf_id
    conf_id="$(jq -r '.data.confirmation_id // empty' "$resp_file" 2>/dev/null || true)"
    [[ -n "$conf_id" ]] || { cat "$resp_file" >&2 || true; return 1; }
    code="$(curl -sS -o "$resp_file" -w '%{http_code}' -X DELETE \
      -H "Authorization: Bearer $(cli_token)" \
      -H "X-STX-Client: cli" \
      -H "Idempotency-Key: ${idem_key}" \
      -H "X-STX-Confirm: true" \
      -H "X-STX-Confirmation-ID: ${conf_id}" \
      "${API_BASE}/hosts/${host_id}" 2>/dev/null || true)"
    [[ "$code" == "200" ]] && return 0
  fi
  log "delete host $host_id failed (http=$code): $(cat "$resp_file" 2>/dev/null || true)"
  return 1
}

wait_for_local_host_connected() {
  local timeout="${1:-60}"
  local start now resp id status
  start="$(date +%s)"
  while true; do
    resp="$(api_call GET "/hosts?host_type=kubernetes&size=100" 2>/dev/null || true)"
    id="$(jq -r '[.data.hosts[]? | select(.host_type=="kubernetes" and .k8s_auth_mode=="in_cluster")][0].id // empty' <<<"$resp" 2>/dev/null || true)"
    status="$(jq -r '[.data.hosts[]? | select(.host_type=="kubernetes" and .k8s_auth_mode=="in_cluster")][0].status // empty' <<<"$resp" 2>/dev/null || true)"
    if [[ -n "$id" && "$status" == "connected" ]]; then
      LOCAL_HOST_ID="$id"
      return 0
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || return 1
    sleep 2
  done
}

wait_for_ext_agent_online() {
  local host_id="$1"
  local timeout="${2:-90}"
  local start now resp online agent_status
  start="$(date +%s)"
  while true; do
    resp="$(api_call GET "/hosts/${host_id}" 2>/dev/null || true)"
    online="$(jq -r '.data.is_online // false' <<<"$resp" 2>/dev/null || true)"
    agent_status="$(jq -r '.data.agent_status // empty' <<<"$resp" 2>/dev/null || true)"
    if [[ "$online" == "true" && "$agent_status" == "installed" ]]; then
      return 0
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || return 1
    sleep 2
  done
}

wait_for_fleet_agent_online() {
  local host_id="$1"
  local timeout="${2:-90}"
  local start now out online
  start="$(date +%s)"
  while true; do
    out=""
    if cli_call out self-upgrade status >/dev/null 2>&1; then
      online="$(jq -r --argjson id "$host_id" '[.data.agents[]? | select(.host_id==$id)][0].online // false' <<<"$out" 2>/dev/null || true)"
      if [[ "$online" == "true" ]]; then
        return 0
      fi
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || return 1
    sleep 2
  done
}

wait_for_ext_agent_version() {
  local host_id="$1"
  local expected="$2"
  local timeout="${3:-60}"
  local start now resp ver online
  start="$(date +%s)"
  while true; do
    resp="$(api_call GET "/hosts/${host_id}" 2>/dev/null || true)"
    ver="$(jq -r '.data.agent_version // empty' <<<"$resp" 2>/dev/null || true)"
    online="$(jq -r '.data.is_online // false' <<<"$resp" 2>/dev/null || true)"
    if [[ "$online" == "true" ]] && version_equals "$ver" "$expected"; then
      return 0
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || return 1
    sleep 2
  done
}

write_fake_java_source() {
  local dir="$1"
  mkdir -p "$dir"
  cat >"$dir/go.mod" <<'EOF'
module fakejava

go 1.21
EOF
  cat >"$dir/main.go" <<'EOF'
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

func main() {
	host := ""
	port := "18080"
	jarPath := ""
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case strings.HasPrefix(arg, "-Dstx.java.proxy.port="):
			if v := strings.TrimSpace(strings.TrimPrefix(arg, "-Dstx.java.proxy.port=")); v != "" {
				port = v
			}
		case strings.HasPrefix(arg, "-Dstx.java.proxy.host="):
			host = strings.TrimSpace(strings.TrimPrefix(arg, "-Dstx.java.proxy.host="))
		case (arg == "-cp" || arg == "-classpath") && i+1 < len(args):
			i++
			for _, elem := range strings.Split(args[i], string(os.PathListSeparator)) {
				base := filepath.Base(elem)
				if strings.HasPrefix(base, "stx-java-proxy") && strings.HasSuffix(base, ".jar") {
					jarPath = elem
					break
				}
			}
		}
	}
	jarSHA := ""
	if jarPath != "" {
		raw, err := os.ReadFile(jarPath)
		if err != nil || len(raw) == 0 {
			fmt.Fprintf(os.Stderr, "fake-java: failed to read proxy jar %q: %v (len=%d)\n", jarPath, err, len(raw))
			os.Exit(1)
		}
		sum := sha256.Sum256(raw)
		jarSHA = hex.EncodeToString(sum[:])
	}
	payload, _ := json.Marshal(map[string]any{
		"status":     "ok",
		"pid":        os.Getpid(),
		"jar_path":   jarPath,
		"jar_sha256": jarSHA,
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		fmt.Fprintf(os.Stderr, "fake-java: listen failed: %v\n", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: mux}
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		_ = srv.Close()
		os.Exit(0)
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "fake-java: serve failed: %v\n", err)
		os.Exit(1)
	}
}
EOF
}

build_fake_proxy_artifacts() {
  require_cmds go docker
  local ctx="$WORK_DIR/fake-proxy"
  mkdir -p "$WORK_DIR/bin"
  write_fake_java_source "$ctx"

  log "building fake-java binary and local proxy stub image ($FAKE_PROXY_IMAGE) ..."
  (cd "$ctx" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$ctx/fake-java" .)
  if [[ "$(go env GOOS)/$(go env GOARCH)" == "linux/amd64" ]]; then
    cp "$ctx/fake-java" "$WORK_DIR/bin/fake-java"
  else
    (cd "$ctx" && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$WORK_DIR/bin/fake-java" .)
  fi
  chmod +x "$ctx/fake-java" "$WORK_DIR/bin/fake-java"
  FAKE_JAVA_HOST_BIN="$WORK_DIR/bin/fake-java"

  cat >"$ctx/Dockerfile" <<EOF
FROM ${TARGET_IMAGE_REGISTRY}/stx-backend:${TARGET_IMAGE_TAG}
COPY fake-java /usr/local/bin/java
RUN chmod +x /usr/local/bin/java
ENTRYPOINT []
CMD ["java"]
EOF

  if docker buildx inspect default >/dev/null 2>&1; then
    docker buildx build --builder default --load --pull=false --platform linux/amd64 -t "$FAKE_PROXY_IMAGE" "$ctx"
  else
    DOCKER_BUILDKIT=0 docker build --pull=false -t "$FAKE_PROXY_IMAGE" "$ctx"
  fi
}

wait_for_vm_proxy_health() {
  local port="$1"
  local timeout="${2:-30}"
  local start now
  start="$(date +%s)"
  while true; do
    if curl -fsS --connect-timeout 2 "http://127.0.0.1:${port}/healthz" >/dev/null 2>&1; then
      return 0
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || return 1
    sleep 1
  done
}

vm_proxy_pid_rotated() {
  local new_pid="$1"
  local old_pid="$2"
  [[ "$new_pid" =~ ^[0-9]+$ && "$new_pid" -gt 0 && "$new_pid" != "$old_pid" ]] && kill -0 "$new_pid" 2>/dev/null
}

wait_for_k8s_proxy_ready() {
  local ns="$1"
  local deploy="$2"
  local timeout="${3:-90}"
  local start now dep_json
  start="$(date +%s)"
  while true; do
    dep_json="$(kubectl -n "$ns" get deploy "$deploy" -o json 2>/dev/null || true)"
    if [[ -n "$dep_json" ]] && jq -e '
      (.metadata.generation // 0) > 0
      and (.status.observedGeneration // 0) == .metadata.generation
      and (.status.updatedReplicas // 0) == 1
      and (.status.readyReplicas // 0) == 1
      and (.status.availableReplicas // 0) == 1
    ' <<<"$dep_json" >/dev/null 2>&1; then
      return 0
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || return 1
    sleep 2
  done
}

wait_for_k8s_proxy_reconciled() {
  local ns="$1"
  local cm="$2"
  local deploy="$3"
  local expected_sha="$4"
  local timeout="${5:-90}"
  local start now cm_sha tpl_sha
  start="$(date +%s)"
  while true; do
    cm_sha="$(kubectl -n "$ns" get cm "$cm" -o json 2>/dev/null \
      | jq -r --arg key "$K8S_PROXY_SHA_ANNOTATION" '.metadata.annotations[$key] // empty' 2>/dev/null || true)"
    tpl_sha="$(kubectl -n "$ns" get deploy "$deploy" -o json 2>/dev/null \
      | jq -r --arg key "$K8S_PROXY_SHA_ANNOTATION" '.spec.template.metadata.annotations[$key] // empty' 2>/dev/null || true)"
    if [[ "$cm_sha" == "$expected_sha" && "$tpl_sha" == "$expected_sha" ]]; then
      return 0
    fi
    now="$(date +%s)"
    if ((now - start >= timeout)); then
      log "k8s proxy reconcile timeout: cm_sha=${cm_sha:-empty} tpl_sha=${tpl_sha:-empty} want=${expected_sha}"
      return 1
    fi
    sleep 2
  done
}

get_k8s_proxy_ready_pod() {
  local ns="$1"
  local code="$2"
  local required_sha="${3:-}"
  local selector="stx.seatunnel.apache.org/cluster-code=${code},app.kubernetes.io/component=stx-java-proxy"
  kubectl -n "$ns" get pods -l "$selector" -o json 2>/dev/null | jq -r \
    --arg key "$K8S_PROXY_SHA_ANNOTATION" \
    --arg sha "$required_sha" '
    [
      .items[]
      | select(
          .metadata.deletionTimestamp == null
          and .status.phase == "Running"
          and ($sha == "" or ((.metadata.annotations[$key] // "") == $sha))
          and ([.status.conditions[]? | select(.type == "Ready" and .status == "True")] | length > 0)
        )
    ][0]
    | if . == null then empty else "\(.metadata.name)\t\(.metadata.uid)" end
  ' 2>/dev/null || true
}

wait_for_k8s_proxy_ready_pod() {
  local ns="$1"
  local code="$2"
  local required_sha="${3:-}"
  local timeout="${4:-90}"
  local start now info
  start="$(date +%s)"
  while true; do
    info="$(get_k8s_proxy_ready_pod "$ns" "$code" "$required_sha")"
    if [[ -n "$info" ]]; then
      printf '%s\n' "$info"
      return 0
    fi
    now="$(date +%s)"
    ((now - start < timeout)) || return 1
    sleep 2
  done
}

run_leg_a() {
  log "=== Leg A: split + SQLite PVC + local cluster + external VM agent + proxy auto-upgrade + helm upgrade ($FROM_VER -> $TARGET_VER) ==="

  build_fake_proxy_artifacts

  kind_load_images \
    "$FROM_BACKEND_IMAGE" \
    "$FROM_FRONTEND_IMAGE" \
    "${TARGET_IMAGE_REGISTRY}/stx-backend:${TARGET_IMAGE_TAG}" \
    "${TARGET_IMAGE_REGISTRY}/stx-frontend:${TARGET_IMAGE_TAG}" \
    "$FAKE_PROXY_IMAGE"

  kubectl create namespace "$LEG_A_NS"
  kubectl create namespace "$PROXY_SMOKE_NS"
  kubectl -n "$PROXY_SMOKE_NS" create serviceaccount seatunnel-application

  helm install stx "$FROM_CHART" -n "$LEG_A_NS" \
    --set "image.registry=${FROM_IMAGE_REGISTRY}" \
    --set "image.tag=${FROM_IMAGE_TAG}" \
    --set "image.pullPolicy=IfNotPresent" \
    --set "database.type=sqlite" \
    --set "mysql.enabled=false" \
    --set "postgresql.enabled=false" \
    --set "persistence.enabled=true" \
    --set "persistence.size=2Gi" \
    --set "service.type=NodePort" \
    --set "service.nodePort=${HTTP_NODE_PORT}" \
    --set "grpc.service.type=NodePort" \
    --set "grpc.service.nodePort=${GRPC_NODE_PORT}" \
    --set "grpc.externalAddr=127.0.0.1:${GRPC_NODE_PORT}" \
    --set "localCluster.autoRegister=true" \
    --set "rbac.create=true" \
    --set "rbac.targetNamespaces={${LEG_A_NS},${PROXY_SMOKE_NS}}" \
    --set "rbac.allowDelete=true" \
    --wait --timeout 5m

  kubectl -n "$LEG_A_NS" rollout status deploy/stx-backend --timeout=180s
  kubectl -n "$LEG_A_NS" rollout status deploy/stx-frontend --timeout=180s
  wait_for_version "$FROM_VER" 180

  ADMIN_PASSWORD="$(kubectl -n "$LEG_A_NS" get secret stx-auth -o jsonpath='{.data.admin-password}' | base64 -d)"
  [[ -n "$ADMIN_PASSWORD" ]] || die "stx-auth admin-password secret key is empty"
  PRE_SESSION_SECRET_SHA="$(kubectl -n "$LEG_A_NS" get secret stx-auth -o jsonpath='{.data.session-secret}' | base64 -d | sha256_stdin)"
  PRE_ADMIN_PASSWORD_SHA="$(printf '%s' "$ADMIN_PASSWORD" | sha256_stdin)"
  PRE_AGENT_SHA="$(kubectl -n "$LEG_A_NS" exec deploy/stx-backend -- sha256sum /opt/stx/lib/agent/stx-agent-linux-amd64 | awk '{print $1}')"
  if [[ "$FROM_MODE" == "local-base" ]]; then
    local pre_preview_sha
    pre_preview_sha="$(kubectl -n "$LEG_A_NS" exec deploy/stx-backend -- sha256sum /opt/stx/lib/stx-preview-sink.jar | awk '{print $1}')"
    assert_true "local-base container preview sink sentinel installed" [ "$pre_preview_sha" = "$(sha256_file "$WORK_DIR/local-base/sentinel-preview.jar")" ]
    assert_true "local-base preview sink differs from target" [ "$pre_preview_sha" != "$EXPECTED_PREVIEW_SINK_SHA" ]
  fi

  cli_login "$ADMIN_PASSWORD"

  log "Leg A.1: asserting local in-cluster host auto-register, dismiss guard, and explicit re-register ..."
  assert_true "local host auto-registered and connected" wait_for_local_host_connected 60
  [[ -n "$LOCAL_HOST_ID" ]] || die "local host was not created"

  local local_info
  local_info="$(api_call GET "/hosts/k8s/local")"
  assert_true "k8s/local reports available=true and dismissed=false" \
    jq_check "$local_info" --argjson id "$LOCAL_HOST_ID" '.data.available == true and .data.dismissed == false and .data.host_id == $id'

  assert_true "delete local host succeeds" delete_host_by_id "$LOCAL_HOST_ID"
  assert_true "k8s-local-cluster.dismissed marker written on PVC" \
    kubectl -n "$LEG_A_NS" exec deploy/stx-backend -- test -f /opt/stx/data/k8s-local-cluster.dismissed

  kubectl -n "$LEG_A_NS" rollout restart deploy/stx-backend
  kubectl -n "$LEG_A_NS" rollout status deploy/stx-backend --timeout=240s
  wait_for_version "$FROM_VER" 180

  local post_restart_hosts in_cluster_count
  post_restart_hosts="$(api_call GET "/hosts?host_type=kubernetes&size=100")"
  in_cluster_count="$(jq -r '[.data.hosts[]? | select(.k8s_auth_mode=="in_cluster")] | length' <<<"$post_restart_hosts")"
  assert_true "local host not recreated after restart while dismissed" [ "$in_cluster_count" = "0" ]
  local_info="$(api_call GET "/hosts/k8s/local")"
  assert_true "k8s/local reports dismissed=true after restart" \
    jq_check "$local_info" '.data.dismissed == true and ((.data.host_id // 0) == 0)'

  local out=""
  if cli_has host k8s local register && cli_call out host k8s local register --confirm >/dev/null 2>&1; then
    log "re-registered local host via CLI"
  else
    out="$(api_call POST "/hosts/k8s/local")"
    log "re-registered local host via API fallback"
  fi
  assert_true "re-registered local host connected" wait_for_local_host_connected 45
  local_info="$(api_call GET "/hosts/k8s/local")"
  assert_true "k8s/local reports dismissed=false after register" \
    jq_check "$local_info" '.data.dismissed == false and ((.data.host_id // 0) > 0)'

  log "Leg A.2: creating encrypted k8s_token host and seeding common data ..."
  local sa_token
  sa_token="$(kubectl -n "$LEG_A_NS" create token stx --duration=2h)"
  [[ -n "$sa_token" ]] || die "failed to mint serviceaccount token for stx"

  jq -nc \
    --arg name "ci-k8s-token-host" \
    --arg ns "$LEG_A_NS" \
    --arg tok "$sa_token" \
    '{
      name: $name,
      host_type: "kubernetes",
      description: "encrypted token probe across helm upgrade",
      k8s_auth_mode: "token",
      k8s_access_mode: "in_cluster",
      k8s_api_url: "https://kubernetes.default.svc",
      k8s_namespace: $ns,
      k8s_token: $tok,
      k8s_insecure_skip_tls: true
    }' >"$WORK_DIR/token-host.json"

  out=""
  if cli_has host create && cli_call out host create --request-file "$WORK_DIR/token-host.json" --confirm >/dev/null 2>&1; then
    TOKEN_HOST_ID="$(jq -r '.data.id // empty' <<<"$out")"
  else
    out="$(api_call POST "/hosts" -d @"$WORK_DIR/token-host.json")"
    TOKEN_HOST_ID="$(jq -r '.data.id // empty' <<<"$out")"
  fi
  [[ -n "$TOKEN_HOST_ID" ]] || die "failed to create encrypted k8s token host"
  rm -f "$WORK_DIR/token-host.json"

  local pre_probe
  pre_probe="$(api_call POST "/hosts/${TOKEN_HOST_ID}/test-connection")"
  assert_true "encrypted k8s token host connects before upgrade" jq_check "$pre_probe" '.data.connected == true'

  seed_common_data "http://127.0.0.1:${SINK_PORT}/notify"
  assert_true "common notification channel seeded" [ "$SEEDED_CHANNEL" = "true" ]
  assert_true "common workbench folder seeded" [ "$SEEDED_FOLDER" = "true" ]

  log "Leg A.2b: registering K8s Application template in ${PROXY_SMOKE_NS} to stage pre-upgrade companion stx-java-proxy ..."
  assert_true "RBAC Role created in ${PROXY_SMOKE_NS}" kubectl -n "$PROXY_SMOKE_NS" get role stx-manager
  assert_true "RBAC RoleBinding created in ${PROXY_SMOKE_NS}" kubectl -n "$PROXY_SMOKE_NS" get rolebinding stx-manager

  jq -nc \
    --arg name "$K8S_PROXY_APP_CODE" \
    --arg code "$K8S_PROXY_APP_CODE" \
    --argjson host_id "$LOCAL_HOST_ID" \
    --arg ns "$PROXY_SMOKE_NS" \
    --arg img "$FAKE_PROXY_IMAGE" \
    '{
      name: $name,
      cluster_code: $code,
      description: "k8s companion proxy upgrade probe",
      version: "3.1.0",
      host_id: $host_id,
      namespace: $ns,
      access_mode: "in_cluster",
      image: $img,
      image_pull_policy: "IfNotPresent",
      service_account: "seatunnel-application",
      java_proxy_mode: "managed",
      java_proxy_jvm_opts: "-Xms32m -Xmx128m"
    }' >"$WORK_DIR/k8s-app-tpl.json"

  out=""
  if cli_has cluster k8s-app-template-create && cli_call out cluster k8s-app-template-create --request-file "$WORK_DIR/k8s-app-tpl.json" --confirm >/dev/null 2>&1; then
    log "created K8s application template via CLI"
  else
    out="$(api_call POST "/clusters/kubernetes/application-templates" -H "X-STX-Confirm: true" -d @"$WORK_DIR/k8s-app-tpl.json")"
    log "created K8s application template via API fallback"
  fi
  rm -f "$WORK_DIR/k8s-app-tpl.json"

  local tpl_code
  tpl_code="$(jq -r '.data.cluster.cluster_code // empty' <<<"$out" 2>/dev/null || true)"
  [[ -n "$tpl_code" ]] || die "failed to create K8s application template for proxy smoke: $out"
  K8S_PROXY_APP_CODE="$tpl_code"

  local k8s_proxy_deploy="stx-java-proxy-${K8S_PROXY_APP_CODE}"
  local k8s_proxy_cm="stx-java-proxy-jar-${K8S_PROXY_APP_CODE}"
  assert_true "pre-upgrade K8s companion proxy Deployment ready" \
    wait_for_k8s_proxy_ready "$PROXY_SMOKE_NS" "$k8s_proxy_deploy" 90

  PRE_K8S_PROXY_JAR_SHA="$(kubectl -n "$PROXY_SMOKE_NS" get cm "$k8s_proxy_cm" -o json 2>/dev/null \
    | jq -r --arg key "$K8S_PROXY_SHA_ANNOTATION" '.metadata.annotations[$key] // empty' 2>/dev/null || true)"
  PRE_K8S_PROXY_TEMPLATE_SHA="$(kubectl -n "$PROXY_SMOKE_NS" get deploy "$k8s_proxy_deploy" -o json 2>/dev/null \
    | jq -r --arg key "$K8S_PROXY_SHA_ANNOTATION" '.spec.template.metadata.annotations[$key] // empty' 2>/dev/null || true)"

  local pre_k8s_pod_info pre_k8s_pod_name pre_k8s_pod_jar_sha
  pre_k8s_pod_info="$(wait_for_k8s_proxy_ready_pod "$PROXY_SMOKE_NS" "$K8S_PROXY_APP_CODE" "" 60)" \
    || die "pre-upgrade K8s companion proxy ready pod not found"
  IFS=$'\t' read -r pre_k8s_pod_name PRE_K8S_PROXY_POD_UID <<<"$pre_k8s_pod_info"
  assert_true "pre-upgrade K8s companion proxy jar ConfigMap annotation present" [ -n "$PRE_K8S_PROXY_JAR_SHA" ]
  assert_true "pre-upgrade K8s companion proxy pod UID recorded" [ -n "$PRE_K8S_PROXY_POD_UID" ]
  if [[ "$FROM_MODE" == "local-base" ]]; then
    assert_true "pre-upgrade K8s companion proxy jar differs from target (local-base)" \
      [ "$PRE_K8S_PROXY_JAR_SHA" != "$EXPECTED_PROXY_V3_SHA" ]
  fi
  pre_k8s_pod_jar_sha="$(kubectl -n "$PROXY_SMOKE_NS" exec "$pre_k8s_pod_name" -- sha256sum /opt/stx-proxy/stx-java-proxy.jar 2>/dev/null | awk '{print $1}')" || pre_k8s_pod_jar_sha=""
  assert_true "pre-upgrade K8s companion proxy mounted jar matches ConfigMap sha256" \
    [ "$pre_k8s_pod_jar_sha" = "$PRE_K8S_PROXY_JAR_SHA" ]
  log "pre-upgrade K8s companion proxy ready: pod=${pre_k8s_pod_name} uid=${PRE_K8S_PROXY_POD_UID} jar_sha=${PRE_K8S_PROXY_JAR_SHA:0:12}"

  log "Leg A.3: validating agent-endpoint and attaching external VM stx-agent + stx-java-proxy via NodePort ${GRPC_NODE_PORT} ..."
  local ep_resp=""
  if cli_has host agent-endpoint get && cli_call ep_resp host agent-endpoint get >/dev/null 2>&1; then
    log "queried agent-endpoint via CLI"
  else
    ep_resp="$(api_call GET "/hosts/agent-endpoint")"
  fi
  assert_true "agent-endpoint in_kubernetes=true" jq_check "$ep_resp" '.data.in_kubernetes == true'
  assert_true "agent-endpoint grpc_exposed=true" jq_check "$ep_resp" '.data.grpc_exposed == true'
  assert_true "agent-endpoint service_node_port==${GRPC_NODE_PORT}" \
    jq_check "$ep_resp" --argjson p "$GRPC_NODE_PORT" '.data.service_node_port == $p'

  jq -nc '{name:"ci-ext-vm",host_type:"bare_metal",ip_address:"127.0.0.1",description:"runner external vm agent"}' >"$WORK_DIR/ext-host.json"
  out=""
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

  printf 'stx-helm-smoke-vm-pre-proxy-v2-%s\n' "$FROM_VER" >"$agent_dir/lib/stx-java-proxy-v2.jar"
  printf 'stx-helm-smoke-vm-pre-proxy-v3-%s\n' "$FROM_VER" >"$agent_dir/lib/stx-java-proxy-v3.jar"
  printf 'stx-helm-smoke-vm-pre-preview-sink-%s\n' "$FROM_VER" >"$agent_dir/lib/stx-preview-sink.jar"
  PRE_VM_PROXY_V2_SHA="$(sha256_file "$agent_dir/lib/stx-java-proxy-v2.jar")"
  PRE_VM_PROXY_V3_SHA="$(sha256_file "$agent_dir/lib/stx-java-proxy-v3.jar")"
  PRE_VM_PREVIEW_SINK_SHA="$(sha256_file "$agent_dir/lib/stx-preview-sink.jar")"
  assert_true "pre-upgrade VM proxy-v2.jar differs from target" [ "$PRE_VM_PROXY_V2_SHA" != "$EXPECTED_PROXY_V2_SHA" ]
  assert_true "pre-upgrade VM proxy-v3.jar differs from target" [ "$PRE_VM_PROXY_V3_SHA" != "$EXPECTED_PROXY_V3_SHA" ]
  assert_true "pre-upgrade VM preview-sink.jar differs from target" [ "$PRE_VM_PREVIEW_SINK_SHA" != "$EXPECTED_PREVIEW_SINK_SHA" ]

  local vm_proxy_inst_id
  vm_proxy_inst_id="$(printf '%s' "${agent_dir}/seatunnel" | sha256_stdin | cut -c1-12)"
  VM_PROXY_STATE_DIR="${agent_dir}/logs/stx-java-proxy/instances/${vm_proxy_inst_id}"
  mkdir -p "$VM_PROXY_STATE_DIR"

  VM_PROXY_PID="$(
    cd "$agent_dir" || exit 1
    sh -c 'log="$1"; shift; "$@" >>"$log" 2>&1 </dev/null & echo $!' sh \
      "${VM_PROXY_STATE_DIR}/service.log" \
      "$FAKE_JAVA_HOST_BIN" \
      "-Dstx.java.proxy.host=127.0.0.1" \
      "-Dstx.java.proxy.port=${VM_PROXY_PORT}" \
      "-DSEATUNNEL_HOME=${agent_dir}/seatunnel" \
      "-Dstx.java.proxy.seatunnel.home=${agent_dir}/seatunnel" \
      -cp "${agent_dir}/lib/stx-java-proxy-v3.jar" \
      io.github.leonyoah.stx.proxy.StxJavaProxyApplication
  )"
  [[ "$VM_PROXY_PID" =~ ^[0-9]+$ && "$VM_PROXY_PID" -gt 0 ]] || die "failed to start VM stx-java-proxy stub"
  PRE_VM_PROXY_PID="$VM_PROXY_PID"
  printf '%s\n' "$PRE_VM_PROXY_PID" >"${VM_PROXY_STATE_DIR}/service.pid"
  printf '%s\n' "$VM_PROXY_PORT" >"${VM_PROXY_STATE_DIR}/service.port"

  assert_true "pre-upgrade VM stx-java-proxy stub healthy on port ${VM_PROXY_PORT}" \
    wait_for_vm_proxy_health "$VM_PROXY_PORT" 30
  local pre_vm_proxy_health
  pre_vm_proxy_health="$(curl -fsS "http://127.0.0.1:${VM_PROXY_PORT}/healthz" 2>/dev/null || echo '{}')"
  assert_true "pre-upgrade VM stx-java-proxy loaded pre-upgrade v3 jar" \
    jq_check "$pre_vm_proxy_health" --arg sha "$PRE_VM_PROXY_V3_SHA" --argjson pid "$PRE_VM_PROXY_PID" \
      '.status == "ok" and .jar_sha256 == $sha and .pid == $pid'

  cat >"$agent_dir/conf/config.yaml" <<EOF
agent:
  id: "ci-ext-vm-agent"
  host_id: ${EXT_HOST_ID}
  ip: "127.0.0.1"
control_plane:
  addresses:
    - "127.0.0.1:${GRPC_NODE_PORT}"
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

  log "Leg A.4: running helm upgrade to target chart/images ($TARGET_VER) ..."
  mkdir -p "$WORK_DIR/target-chart"
  helm package "$CHART_DIR" --version "$TARGET_VER" --app-version "$TARGET_VER" -d "$WORK_DIR/target-chart" >/dev/null
  TARGET_CHART_TGZ="$WORK_DIR/target-chart/stx-${TARGET_VER}.tgz"
  [[ -f "$TARGET_CHART_TGZ" ]] || die "packaged target chart missing: $TARGET_CHART_TGZ"

  helm upgrade stx "$TARGET_CHART_TGZ" -n "$LEG_A_NS" \
    --reset-then-reuse-values \
    --set "image.registry=${TARGET_IMAGE_REGISTRY}" \
    --set "image.tag=${TARGET_IMAGE_TAG}" \
    --set "image.pullPolicy=IfNotPresent" \
    --set "rbac.targetNamespaces={${LEG_A_NS},${PROXY_SMOKE_NS}}" \
    --wait --timeout 5m

  kubectl -n "$LEG_A_NS" rollout status deploy/stx-backend --timeout=240s
  kubectl -n "$LEG_A_NS" rollout status deploy/stx-frontend --timeout=180s
  wait_for_version "$TARGET_VER" 240

  local post_session_sha post_admin_sha
  post_session_sha="$(kubectl -n "$LEG_A_NS" get secret stx-auth -o jsonpath='{.data.session-secret}' | base64 -d | sha256_stdin)"
  post_admin_sha="$(kubectl -n "$LEG_A_NS" get secret stx-auth -o jsonpath='{.data.admin-password}' | base64 -d | sha256_stdin)"
  assert_true "stx-auth session-secret preserved across helm upgrade" [ "$post_session_sha" = "$PRE_SESSION_SECRET_SHA" ]
  assert_true "stx-auth admin-password preserved across helm upgrade" [ "$post_admin_sha" = "$PRE_ADMIN_PASSWORD_SHA" ]

  local post_probe
  post_probe="$(api_call POST "/hosts/${TOKEN_HOST_ID}/test-connection")"
  assert_true "encrypted k8s token host decrypts and connects after upgrade" jq_check "$post_probe" '.data.connected == true'

  assert_common_post_upgrade "$TARGET_VER" "$FRONTEND_URL"

  local got_v2 got_v3 got_preview got_agent
  got_v2="$(kubectl -n "$LEG_A_NS" exec deploy/stx-backend -- sha256sum /opt/stx/lib/stx-java-proxy-v2.jar | awk '{print $1}')"
  got_v3="$(kubectl -n "$LEG_A_NS" exec deploy/stx-backend -- sha256sum /opt/stx/lib/stx-java-proxy-v3.jar | awk '{print $1}')"
  got_preview="$(kubectl -n "$LEG_A_NS" exec deploy/stx-backend -- sha256sum /opt/stx/lib/stx-preview-sink.jar | awk '{print $1}')"
  got_agent="$(kubectl -n "$LEG_A_NS" exec deploy/stx-backend -- sha256sum /opt/stx/lib/agent/stx-agent-linux-amd64 | awk '{print $1}')"
  assert_true "container stx-java-proxy-v2.jar sha256 matches dist/releases" [ "$got_v2" = "$EXPECTED_PROXY_V2_SHA" ]
  assert_true "container stx-java-proxy-v3.jar sha256 matches dist/releases" [ "$got_v3" = "$EXPECTED_PROXY_V3_SHA" ]
  assert_true "container stx-preview-sink.jar sha256 matches dist/releases" [ "$got_preview" = "$EXPECTED_PREVIEW_SINK_SHA" ]
  assert_true "container stx-agent-linux-amd64 sha256 matches dist/releases" [ "$got_agent" = "$EXPECTED_AGENT_SHA" ]
  assert_true "container stx-agent-linux-amd64 refreshed across upgrade" [ "$got_agent" != "$PRE_AGENT_SHA" ]

  log "Leg A.4b: verifying K8s companion stx-java-proxy auto-reconciled across helm upgrade ..."
  assert_true "RBAC Role preserved in ${PROXY_SMOKE_NS} after helm upgrade" \
    kubectl -n "$PROXY_SMOKE_NS" get role stx-manager
  assert_true "RBAC RoleBinding preserved in ${PROXY_SMOKE_NS} after helm upgrade" \
    kubectl -n "$PROXY_SMOKE_NS" get rolebinding stx-manager

  assert_true "K8s companion proxy ConfigMap and PodTemplate jar-sha256 auto-reconciled to target" \
    wait_for_k8s_proxy_reconciled "$PROXY_SMOKE_NS" "$k8s_proxy_cm" "$k8s_proxy_deploy" "$EXPECTED_PROXY_V3_SHA" 90
  assert_true "K8s companion proxy Deployment rollout completed" \
    kubectl -n "$PROXY_SMOKE_NS" rollout status "deploy/${k8s_proxy_deploy}" --timeout=90s

  local post_k8s_cm_sha post_k8s_tpl_sha post_k8s_pod_info post_k8s_pod_name post_k8s_pod_uid post_k8s_pod_jar_sha
  post_k8s_cm_sha="$(kubectl -n "$PROXY_SMOKE_NS" get cm "$k8s_proxy_cm" -o json 2>/dev/null \
    | jq -r --arg key "$K8S_PROXY_SHA_ANNOTATION" '.metadata.annotations[$key] // empty' 2>/dev/null || true)"
  post_k8s_tpl_sha="$(kubectl -n "$PROXY_SMOKE_NS" get deploy "$k8s_proxy_deploy" -o json 2>/dev/null \
    | jq -r --arg key "$K8S_PROXY_SHA_ANNOTATION" '.spec.template.metadata.annotations[$key] // empty' 2>/dev/null || true)"
  assert_true "K8s companion proxy ConfigMap jar-sha256 equals target v3 jar" \
    [ "$post_k8s_cm_sha" = "$EXPECTED_PROXY_V3_SHA" ]
  assert_true "K8s companion proxy Deployment PodTemplate jar-sha256 equals target v3 jar" \
    [ "$post_k8s_tpl_sha" = "$EXPECTED_PROXY_V3_SHA" ]

  post_k8s_pod_info="$(wait_for_k8s_proxy_ready_pod "$PROXY_SMOKE_NS" "$K8S_PROXY_APP_CODE" "$EXPECTED_PROXY_V3_SHA" 90)" || post_k8s_pod_info=""
  assert_true "K8s companion proxy ready pod with target jar-sha256 found" [ -n "$post_k8s_pod_info" ]
  if [[ -n "$post_k8s_pod_info" ]]; then
    IFS=$'\t' read -r post_k8s_pod_name post_k8s_pod_uid <<<"$post_k8s_pod_info"
    if [[ "$PRE_K8S_PROXY_JAR_SHA" != "$EXPECTED_PROXY_V3_SHA" || "$PRE_K8S_PROXY_TEMPLATE_SHA" != "$EXPECTED_PROXY_V3_SHA" ]]; then
      assert_true "K8s companion proxy Pod recreated across helm upgrade" \
        [ "$post_k8s_pod_uid" != "$PRE_K8S_PROXY_POD_UID" ]
    fi
    post_k8s_pod_jar_sha="$(kubectl -n "$PROXY_SMOKE_NS" exec "$post_k8s_pod_name" -- sha256sum /opt/stx-proxy/stx-java-proxy.jar 2>/dev/null | awk '{print $1}')" || post_k8s_pod_jar_sha=""
    assert_true "K8s companion proxy Pod /opt/stx-proxy/stx-java-proxy.jar sha256 matches target v3 jar" \
      [ "$post_k8s_pod_jar_sha" = "$EXPECTED_PROXY_V3_SHA" ]
    log "post-upgrade K8s companion proxy verified: pod=${post_k8s_pod_name} uid=${post_k8s_pod_uid} jar_sha=${post_k8s_pod_jar_sha:0:12}"
  fi

  assert_true "external VM agent reconnected after backend upgrade" wait_for_fleet_agent_online "$EXT_HOST_ID" 90

  local su_status=""
  cli_call su_status self-upgrade status || die "self-upgrade status failed"
  assert_true "self-upgrade status reports deployment_type=kubernetes" \
    jq_check "$su_status" '.data.deployment_type == "kubernetes"'
  assert_true "self-upgrade status detects outdated external agent" \
    jq_check "$su_status" '.data.agents_outdated >= 1'

  log "Leg A.5: triggering external VM Agent rolling upgrade to $TARGET_VER ..."
  local rollout_out=""
  assert_true "self-upgrade rollout-agents completes" \
    cli_call rollout_out self-upgrade rollout-agents --confirm --wait --timeout 4m
  printf '%s\n' "$rollout_out" >"$COLLECT_DIR/leg-a-rollout-agents.json"
  assert_true "agent rollout task succeeded" jq_check "$rollout_out" '.data.status == "succeeded"'
  assert_true "agent rollout StepProxy succeeded" \
    jq_check "$rollout_out" '[.data.steps[]? | select(.code=="proxy")][0].status == "succeeded"'
  assert_true "external VM node proxy_status==updated" \
    jq_check "$rollout_out" --argjson id "$EXT_HOST_ID" \
      '[.data.agent_nodes[]? | select(.host_id==$id)][0].proxy_status == "updated"'
  assert_true "external VM node proxy_restart==restarted" \
    jq_check "$rollout_out" --argjson id "$EXT_HOST_ID" \
      '[.data.agent_nodes[]? | select(.host_id==$id)][0].proxy_restart == "restarted"'
  assert_true "external VM agent reports target version $TARGET_VER" \
    wait_for_ext_agent_version "$EXT_HOST_ID" "$TARGET_VER" 60

  su_status=""
  cli_call su_status self-upgrade status || true
  assert_true "self-upgrade status reports agents_outdated==0 after rollout" \
    jq_check "$su_status" '.data.agents_outdated == 0'

  local upgraded_agent_sha
  upgraded_agent_sha="$(sha256_file "$agent_dir/bin/stx-agent")"
  assert_true "host stx-agent binary sha256 matches dist/releases after rollout" [ "$upgraded_agent_sha" = "$EXPECTED_AGENT_SHA" ]

  local bak_vm_v2_sha bak_vm_v3_sha bak_vm_preview_sha post_vm_v2_sha post_vm_v3_sha post_vm_preview_sha
  assert_true "host stx-java-proxy-v2.jar.bak created" [ -f "$agent_dir/lib/stx-java-proxy-v2.jar.bak" ]
  assert_true "host stx-java-proxy-v3.jar.bak created" [ -f "$agent_dir/lib/stx-java-proxy-v3.jar.bak" ]
  assert_true "host stx-preview-sink.jar.bak created" [ -f "$agent_dir/lib/stx-preview-sink.jar.bak" ]
  bak_vm_v2_sha="$(sha256_file "$agent_dir/lib/stx-java-proxy-v2.jar.bak" 2>/dev/null || true)"
  bak_vm_v3_sha="$(sha256_file "$agent_dir/lib/stx-java-proxy-v3.jar.bak" 2>/dev/null || true)"
  bak_vm_preview_sha="$(sha256_file "$agent_dir/lib/stx-preview-sink.jar.bak" 2>/dev/null || true)"
  assert_true "host stx-java-proxy-v2.jar.bak preserves pre-upgrade content" [ "$bak_vm_v2_sha" = "$PRE_VM_PROXY_V2_SHA" ]
  assert_true "host stx-java-proxy-v3.jar.bak preserves pre-upgrade content" [ "$bak_vm_v3_sha" = "$PRE_VM_PROXY_V3_SHA" ]
  assert_true "host stx-preview-sink.jar.bak preserves pre-upgrade content" [ "$bak_vm_preview_sha" = "$PRE_VM_PREVIEW_SINK_SHA" ]

  post_vm_v2_sha="$(sha256_file "$agent_dir/lib/stx-java-proxy-v2.jar" 2>/dev/null || true)"
  post_vm_v3_sha="$(sha256_file "$agent_dir/lib/stx-java-proxy-v3.jar" 2>/dev/null || true)"
  post_vm_preview_sha="$(sha256_file "$agent_dir/lib/stx-preview-sink.jar" 2>/dev/null || true)"
  assert_true "host stx-java-proxy-v2.jar sha256 matches dist/releases after rollout" [ "$post_vm_v2_sha" = "$EXPECTED_PROXY_V2_SHA" ]
  assert_true "host stx-java-proxy-v3.jar sha256 matches dist/releases after rollout" [ "$post_vm_v3_sha" = "$EXPECTED_PROXY_V3_SHA" ]
  assert_true "host stx-preview-sink.jar sha256 matches dist/releases after rollout" [ "$post_vm_preview_sha" = "$EXPECTED_PREVIEW_SINK_SHA" ]

  local post_vm_proxy_pid new_pid_json post_vm_proxy_health
  post_vm_proxy_pid="$(tr -d ' \r\n' <"${VM_PROXY_STATE_DIR}/service.pid" 2>/dev/null || true)"
  assert_true "host VM stx-java-proxy restarted with a new PID" \
    vm_proxy_pid_rotated "$post_vm_proxy_pid" "$PRE_VM_PROXY_PID"
  assert_true "host VM stx-java-proxy healthy on port ${VM_PROXY_PORT} after hot restart" \
    wait_for_vm_proxy_health "$VM_PROXY_PORT" 30
  new_pid_json="0"
  [[ "$post_vm_proxy_pid" =~ ^[0-9]+$ ]] && new_pid_json="$post_vm_proxy_pid"
  post_vm_proxy_health="$(curl -fsS "http://127.0.0.1:${VM_PROXY_PORT}/healthz" 2>/dev/null || echo '{}')"
  assert_true "host VM stx-java-proxy serves new v3 jar and new PID after hot restart" \
    jq_check "$post_vm_proxy_health" \
      --arg sha "$EXPECTED_PROXY_V3_SHA" \
      --argjson old_pid "$PRE_VM_PROXY_PID" \
      --argjson new_pid "$new_pid_json" \
      '.status == "ok" and .jar_sha256 == $sha and .pid == $new_pid and .pid != $old_pid'

  snapshot_namespace_diagnostics "$LEG_A_NS" "$COLLECT_DIR/leg-a-post-upgrade"
  snapshot_namespace_diagnostics "$PROXY_SMOKE_NS" "$COLLECT_DIR/leg-a-proxy-smoke"
  stop_vm_proxy
  stop_ext_agent
}

run_leg_b() {
  log "=== Leg B: allInOne + built-in PostgreSQL + SIGTERM graceful exit ==="

  helm uninstall stx -n "$LEG_A_NS" --wait || true
  kubectl delete namespace "$PROXY_SMOKE_NS" --wait=true --timeout=120s || true
  kubectl delete namespace "$LEG_A_NS" --wait=true --timeout=120s || true

  local pg_image="postgres:16-alpine"
  docker_pull_with_retry "$pg_image" || die "failed to pull $pg_image"
  kind_load_images \
    "$pg_image" \
    "${TARGET_IMAGE_REGISTRY}/stx-all-in-one:${TARGET_IMAGE_TAG}"

  kubectl create namespace "$LEG_B_NS"

  helm install stx "$TARGET_CHART_TGZ" -n "$LEG_B_NS" \
    --set "image.registry=${TARGET_IMAGE_REGISTRY}" \
    --set "image.tag=${TARGET_IMAGE_TAG}" \
    --set "image.pullPolicy=IfNotPresent" \
    --set "allInOne.enabled=true" \
    --set "postgresql.enabled=true" \
    --set "postgresql.image.pullPolicy=IfNotPresent" \
    --set "persistence.size=2Gi" \
    --set "postgresql.persistence.size=2Gi" \
    --set "service.type=NodePort" \
    --set "service.nodePort=${HTTP_NODE_PORT}" \
    --wait --timeout 5m

  assert_true "Leg B postgresql StatefulSet ready" \
    kubectl -n "$LEG_B_NS" rollout status sts/stx-postgresql --timeout=180s
  assert_true "Leg B all-in-one Deployment ready" \
    kubectl -n "$LEG_B_NS" rollout status deploy/stx --timeout=180s

  local aio_pod
  aio_pod="$(kubectl -n "$LEG_B_NS" get pods -l app.kubernetes.io/name=stx,app.kubernetes.io/instance=stx -o jsonpath='{.items[0].metadata.name}')"
  [[ -n "$aio_pod" ]] || die "Leg B all-in-one pod not found"

  assert_true "Leg B wait-for-postgresql initContainer exited 0" \
    bash -c "kubectl -n '$LEG_B_NS' get pod '$aio_pod' -o json | jq -e '.status.initContainerStatuses[]? | select(.name==\"wait-for-postgresql\" and .state.terminated.exitCode==0)' >/dev/null"

  wait_for_version "$TARGET_VER" 180
  wait_for_frontend "$FRONTEND_URL" 60 || true

  local health_code fe_code
  health_code="$(curl -sS -o /dev/null -w '%{http_code}' "${API_BASE}/health" 2>/dev/null || true)"
  health_code="${health_code:-000}"
  assert_true "Leg B health 200" [ "$health_code" = "200" ]

  fe_code="$(curl -sS -o /dev/null -w '%{http_code}' -L "${FRONTEND_URL}/" 2>/dev/null || true)"
  fe_code="${fe_code:-000}"
  assert_true "Leg B frontend 200" [ "$fe_code" = "200" ]

  local leg_b_pw
  leg_b_pw="$(kubectl -n "$LEG_B_NS" get secret stx-auth -o jsonpath='{.data.admin-password}' | base64 -d)"
  CLI_NS="ci-aio-pg"
  cli_login "$leg_b_pw"
  local out=""
  assert_true "Leg B CLI whoami succeeds" cli_call out whoami

  log "Leg B: testing SIGTERM graceful termination on pod $aio_pod ..."
  kubectl -n "$LEG_B_NS" logs -f "$aio_pod" >"$WORK_DIR/leg-b-term.log" 2>&1 &
  TERM_LOG_PID=$!
  sleep 2

  kubectl -n "$LEG_B_NS" delete pod "$aio_pod" --wait=true --timeout=120s
  wait "$TERM_LOG_PID" 2>/dev/null || true
  TERM_LOG_PID=""

  assert_true "Leg B pod logged graceful shutdown on SIGTERM" \
    grep -q '\[entrypoint\] stopping' "$WORK_DIR/leg-b-term.log"
  assert_true "Leg B termination stdout has no panic or fatal error" \
    bash -c "! grep -qE 'panic:|fatal error:' '$WORK_DIR/leg-b-term.log'"

  assert_true "Leg B replacement pod ready after SIGTERM" \
    kubectl -n "$LEG_B_NS" rollout status deploy/stx --timeout=180s
  wait_for_version "$TARGET_VER" 120

  health_code="$(curl -sS -o /dev/null -w '%{http_code}' "${API_BASE}/health" 2>/dev/null || true)"
  health_code="${health_code:-000}"
  assert_true "Leg B health 200 after restart" [ "$health_code" = "200" ]
  assert_true "Leg B backend.log has no panic or fatal error" \
    bash -c "! kubectl -n '$LEG_B_NS' exec deploy/stx -- grep -qE 'panic:|fatal error:' /opt/stx/logs/backend.log 2>/dev/null"
}

finish() {
  mkdir -p "$COLLECT_DIR"
  cat >"$COLLECT_DIR/summary.txt" <<EOF
from_mode=${FROM_MODE}
from=${FROM_VER}
target=${TARGET_VER}
failed_asserts=${FAILED_ASSERTS[*]:-none}
EOF
  if ((${#FAILED_ASSERTS[@]} > 0)); then
    log "FAILED: ${FAILED_ASSERTS[*]}"
    exit 1
  fi
  log "all Helm kind smoke assertions passed (${FROM_MODE}: ${FROM_VER} -> ${TARGET_VER})"
}

main() {
  if [[ "$DRY_RUN" == "true" ]]; then
    run_dry_run
    exit 0
  fi

  require_cmds curl jq python3 go docker kind kubectl helm base64
  mkdir -p "$COLLECT_DIR"

  prepare_cli_and_release_hashes
  resolve_from_baseline
  create_kind_cluster
  run_real_rbac_contract_if_present
  run_leg_a
  if [[ "$SKIP_LEG_B" != "true" ]]; then
    run_leg_b
  fi
  finish
}

main "$@"
