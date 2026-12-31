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
INSTALL_DIR="${INSTALL_DIR:-/opt/stx}"
HTTP_PORT="${HTTP_PORT:-17800}"
FRONTEND_PORT="${FRONTEND_PORT:-17880}"
SERVER_URL="http://127.0.0.1:${HTTP_PORT}"
API_BASE="${SERVER_URL}/api/v1"
FRONTEND_URL="http://127.0.0.1:${FRONTEND_PORT}"
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist/upgrade-ci}"
RELEASES_DIR="${RELEASES_DIR:-}"
UPGRADE_BUNDLE="${UPGRADE_BUNDLE:-}"
FROM_BUNDLE="${FROM_BUNDLE:-}"
COLLECT_DIR="${COLLECT_DIR:-$ROOT_DIR/dist/upgrade-ci-artifacts}"
WORK_DIR="$(mktemp -d)"
SINK_PORT="${SINK_PORT:-18999}"
SINK_LOG="$WORK_DIR/webhook-sink.log"

LOG_PREFIX="ci-upgrade"
STX="$INSTALL_DIR/stx"
CLI_NS="ci"

ADMIN_PASSWORD="${ADMIN_PASSWORD:-ci-upgrade-$(date +%s | tail -c 7)}"
FROM_VERSION="${FROM_VERSION:-}"
TARGET_VERSION="${TARGET_VERSION:-}"
LEGACY_STACK=false
SEEDED_CHANNEL=false
OFFLINE_EXEC="${OFFLINE_EXEC:-false}"
ONLINE_STAGE="${ONLINE_STAGE:-false}"
STOP_AFTER_INSTALL="${STOP_AFTER_INSTALL:-false}"
if [[ "${CI:-false}" == true && "$ONLINE_STAGE" != true ]]; then
  OFFLINE_EXEC=true
fi
OFFLINE_NETNS_NAME=""
OFFLINE_NETNS_READY=false
OFFLINE_DROPIN_DIRS=()
OFFLINE_WRAPPER_DIR=""
RELEASE_SOURCE_DROPIN=""
SEEDED_FOLDER=false
SEEDED_LEGACY_ALERT=false
SEEDED_LEGACY_ROUTE=false
SEEDED_CATCHALL_ROUTE=false
SEEDED_LEGACY_POLICY=false
ALERT_NAME="ci_legacy_alert"
CHANNEL_NAME="ci-upgrade-channel"
FOLDER_NAME="ci-upgrade-folder"
ROUTE_NAME="ci-upgrade-route"
ROUTE_ALL_NAME="ci-upgrade-route-all"
POLICY_NAME="ci-upgrade-policy"

usage() {
  cat <<'EOF'
Usage:
  scripts/ci-upgrade-from-latest.sh [--from <tag>] [--target <ver>] [--releases-dir <dir>] [--bundle <file>] [--offline-exec]

Environment:
  FROM_VERSION       Baseline release tag (default: releases/latest)
  TARGET_VERSION     Target version (default: derived from FROM)
  RELEASES_DIR       Prebuilt dist/releases dir (skips package-release.sh when bundle exists)
  UPGRADE_BUNDLE     Prebuilt stx-upgrade-*.tar.gz path (skips package-release.sh)
  GITHUB_REPOSITORY  Repository slug for gh release lookup
  GH_TOKEN           GitHub token for gh CLI
  ADMIN_PASSWORD     Initial admin password
  INSTALL_DIR        Target install directory (default: /opt/stx)
  DIST_DIR           Upgrade bundle output directory (default: dist/upgrade-ci)
  COLLECT_DIR        Diagnostic artifacts directory (default: dist/upgrade-ci-artifacts)
  OFFLINE_EXEC       Enable persistent systemd network namespace execution
  ONLINE_STAGE       Use self-upgrade stage download instead of local import
  STOP_AFTER_INSTALL Leave the baseline running for an external browser check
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
    --bundle) UPGRADE_BUNDLE="${2:-}"; shift 2 ;;
    --bundle=*) UPGRADE_BUNDLE="${1#*=}"; shift ;;
    --offline-exec) OFFLINE_EXEC=true; shift ;;
    --no-offline-exec) OFFLINE_EXEC=false; shift ;;
    -h|--help)
      usage
      exit 0
      ;;
    *) echo "unknown argument: $1" >&2; exit 1 ;;
  esac
done

# shellcheck source=scripts/lib/upgrade-verify-common.sh
source "$SCRIPT_DIR/lib/upgrade-verify-common.sh"

setup_offline_systemd_netns() {
  [[ "$OFFLINE_EXEC" == true ]] || return 0
  require_cmds ip systemctl sudo systemd-run
  OFFLINE_NETNS_NAME="stx-ci-upgrade-${UID:-0}-$$"
  sudo -n ip netns add "$OFFLINE_NETNS_NAME" || die "cannot create persistent network namespace $OFFLINE_NETNS_NAME"
  OFFLINE_NETNS_READY=true
  sudo -n ip netns exec "$OFFLINE_NETNS_NAME" ip link set lo up \
    || die "cannot enable loopback in $OFFLINE_NETNS_NAME"
  local real_systemd_run
  real_systemd_run="$(command -v systemd-run)"
  OFFLINE_WRAPPER_DIR="/run/stx-offline-netns-bin-${OFFLINE_NETNS_NAME}"
  sudo -n mkdir -p "$OFFLINE_WRAPPER_DIR"
  sudo -n chmod 0755 "$OFFLINE_WRAPPER_DIR"
  {
    printf '#!/usr/bin/env bash\n'
    printf 'exec %q -p %q "%s@"\n' "$real_systemd_run" "NetworkNamespacePath=/run/netns/${OFFLINE_NETNS_NAME}" '$'
  } | sudo -n tee "${OFFLINE_WRAPPER_DIR}/systemd-run" >/dev/null
  sudo -n chmod 0755 "${OFFLINE_WRAPPER_DIR}/systemd-run"
  local found_stx=false
  local service dropin_dir
  for service in stx stx-frontend; do
    if sudo -n systemctl cat "${service}.service" >/dev/null 2>&1; then
      dropin_dir="/etc/systemd/system/${service}.service.d"
      sudo -n mkdir -p "$dropin_dir"
      if [[ "$service" == stx ]]; then
        found_stx=true
        printf '%s\n' '[Service]' \
          "NetworkNamespacePath=/run/netns/${OFFLINE_NETNS_NAME}" \
          "Environment=PATH=${OFFLINE_WRAPPER_DIR}:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
          | sudo -n tee "${dropin_dir}/offline-netns.conf" >/dev/null
      else
        printf '%s\n' '[Service]' "NetworkNamespacePath=/run/netns/${OFFLINE_NETNS_NAME}" \
          | sudo -n tee "${dropin_dir}/offline-netns.conf" >/dev/null
      fi
      OFFLINE_DROPIN_DIRS+=("$dropin_dir")
    fi
  done
  [[ "$found_stx" == true ]] || die "stx.service is not installed"
  sudo -n systemctl daemon-reload
  for service in stx stx-frontend; do
    if sudo -n systemctl cat "${service}.service" >/dev/null 2>&1; then
      sudo -n systemctl restart "$service"
    fi
  done
  if sudo -n ip netns exec "$OFFLINE_NETNS_NAME" python3 -c 'import socket; socket.create_connection(("1.1.1.1", 80), 1)' >/dev/null 2>&1; then
    die "offline network namespace unexpectedly reached public network"
  fi
  local expected_ns watchdog_ns
  expected_ns="$(sudo -n ip netns exec "$OFFLINE_NETNS_NAME" readlink /proc/self/ns/net)"
  watchdog_ns="$(sudo -n "${OFFLINE_WRAPPER_DIR}/systemd-run" --wait --pipe --collect --unit "stx-self-upgrade-probe-$$" readlink /proc/self/ns/net)"
  [[ "$watchdog_ns" == "$expected_ns" ]] || die "systemd-run watchdog wrapper did not enter $OFFLINE_NETNS_NAME"
  export OFFLINE_NETNS_NAME
  log "offline systemd network namespace: $OFFLINE_NETNS_NAME"
}

configure_release_source() {
  [[ "$ONLINE_STAGE" == true ]] || return 0
  [[ -n "${STX_SELF_UPGRADE_RELEASE_BASE_URL:-}" ]] || die "online stage requires a release source"
  require_cmds systemctl
  if [[ -n "${ONLINE_UPGRADER:-}" ]]; then
    sudo -n systemctl stop stx
    sudo -n install -m 0755 "$ONLINE_UPGRADER" "$STX"
  fi
  local dropin_dir
  dropin_dir="/etc/systemd/system/stx.service.d"
  RELEASE_SOURCE_DROPIN="${dropin_dir}/ci-release-source.conf"
  sudo -n mkdir -p "$dropin_dir"
  printf '%s\n' '[Service]' "Environment=STX_SELF_UPGRADE_RELEASE_BASE_URL=${STX_SELF_UPGRADE_RELEASE_BASE_URL}" \
    | sudo -n tee "$RELEASE_SOURCE_DROPIN" >/dev/null
  sudo -n systemctl daemon-reload
  sudo -n systemctl restart stx
}

cleanup_release_source() {
  [[ -n "$RELEASE_SOURCE_DROPIN" ]] || return 0
  sudo -n rm -f "$RELEASE_SOURCE_DROPIN" || true
  sudo -n systemctl daemon-reload || true
  RELEASE_SOURCE_DROPIN=""
}

cleanup_offline_systemd_netns() {
  [[ "$OFFLINE_NETNS_READY" == true ]] || return 0
  local dropin_dir
  for dropin_dir in "${OFFLINE_DROPIN_DIRS[@]:-}"; do
    sudo -n rm -f "${dropin_dir}/offline-netns.conf" || true
  done
  sudo -n systemctl daemon-reload || true
  if [[ -n "$OFFLINE_WRAPPER_DIR" ]]; then
    sudo -n rm -rf "$OFFLINE_WRAPPER_DIR" || true
    OFFLINE_WRAPPER_DIR=""
  fi
  sudo -n ip netns del "$OFFLINE_NETNS_NAME" || true
  OFFLINE_NETNS_READY=false
  OFFLINE_NETNS_NAME=""
  unset OFFLINE_NETNS_NAME
}


collect() {
  mkdir -p "$COLLECT_DIR"
  if sudo -n true 2>/dev/null; then
    sudo -n journalctl -u stx --no-pager >"$COLLECT_DIR/journalctl-stx.log" 2>&1 || true
    sudo -n ss -ltnp >"$COLLECT_DIR/ss-ltnp.txt" 2>&1 || true
    sudo -n ps aux >"$COLLECT_DIR/ps-aux.txt" 2>&1 || true
    if [[ -d "$INSTALL_DIR/logs" ]]; then
      sudo -n tar -czf "$COLLECT_DIR/stx-logs.tar.gz" -C "$INSTALL_DIR" logs 2>/dev/null || true
    fi
    if [[ -d "$INSTALL_DIR/bin" ]]; then
      sudo -n ls -laR "$INSTALL_DIR/bin" >"$COLLECT_DIR/bin-listing.txt" 2>&1 || true
    fi
    if [[ -d "$INSTALL_DIR/data/self-upgrade" ]]; then
      sudo -n tar -czf "$COLLECT_DIR/self-upgrade-history.tar.gz" -C "$INSTALL_DIR/data" self-upgrade 2>/dev/null || true
    fi
    local cfg
    cfg="$(cli_config_path)"
    if [[ -f "$cfg" ]]; then
      sed -E 's/(token:).*/\1 <redacted>/' "$cfg" \
        >"$COLLECT_DIR/cli-config-redacted.yaml" 2>/dev/null || true
    fi
  fi
  [[ -f "$SINK_LOG" ]] && cp "$SINK_LOG" "$COLLECT_DIR/webhook-sink.log" 2>/dev/null || true
  log "artifacts collected under $COLLECT_DIR"
}

on_exit() {
  local rc=$?
  stop_webhook_sink || true
  cleanup_release_source || true
  cleanup_offline_systemd_netns || true
  collect || true
  exit "$rc"
}
trap on_exit EXIT

resolve_from_version() {
  if [[ -z "$FROM_VERSION" ]]; then
    require_cmds gh
    FROM_VERSION="$(gh release view --repo "${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required to resolve releases/latest}" --json tagName -q .tagName)"
  fi
  FROM_TAG="v${FROM_VERSION#v}"
  FROM_VER="${FROM_TAG#v}"
  log "FROM = $FROM_TAG"
}

resolve_target_version() {
  if [[ -n "$TARGET_VERSION" ]]; then
    TARGET="${TARGET_VERSION#v}"
  else
    local base="${FROM_VER%%-*}"
    local run="${GITHUB_RUN_NUMBER:-$(date +%s)}"
    IFS='.' read -r major minor patch <<<"$base"
    [[ -n "${major:-}" && -n "${minor:-}" && -n "${patch:-}" ]] || die "cannot derive target version from FROM=$FROM_TAG; pass --target"
    TARGET="${major}.${minor}.$((patch + 1))-ci.${run}"
  fi
  log "TARGET = $TARGET"
}

same_version_release() {
  [[ "$FROM_TAG" == "v$TARGET" ]]
}

build_upgrade_package() {
  if [[ -n "$UPGRADE_BUNDLE" ]]; then
    [[ -f "$UPGRADE_BUNDLE" ]] || die "specified upgrade bundle not found: $UPGRADE_BUNDLE"
    UPGRADE_PKG="$UPGRADE_BUNDLE"
    log "reusing prebuilt upgrade bundle: $UPGRADE_PKG"
    return 0
  fi
  if [[ -n "$RELEASES_DIR" ]]; then
    local candidate
    for candidate in \
      "$RELEASES_DIR/stx-upgrade-${TARGET}-linux-amd64.tar.gz" \
      "$RELEASES_DIR/stx-upgrade-v${TARGET}-linux-amd64.tar.gz" \
      "$RELEASES_DIR/stx-upgrade-linux-amd64.tar.gz"; do
      if [[ -f "$candidate" ]]; then
        UPGRADE_PKG="$candidate"
        log "reusing prebuilt upgrade bundle from releases dir: $UPGRADE_PKG"
        return 0
      fi
    done
    die "prebuilt upgrade bundle not found under $RELEASES_DIR for target $TARGET"
  fi

  log "building upgrade bundle for $TARGET ..."
  (cd "$ROOT_DIR" && bash install/package-release.sh \
    --arch amd64 \
    --layout split \
    --version "$TARGET" \
    --build-frontend \
    --output-dir "$DIST_DIR")
  UPGRADE_PKG="$DIST_DIR/stx-upgrade-${TARGET}-linux-amd64.tar.gz"
  [[ -f "$UPGRADE_PKG" ]] || die "upgrade bundle not produced: $UPGRADE_PKG"
  log "upgrade bundle: $UPGRADE_PKG"
}

fetch_with_retry() {
  local url="$1" out="$2" attempt
  for attempt in 1 2 3; do
    if curl -fsSL --retry 2 --connect-timeout 15 "$url" -o "$out"; then
      return 0
    fi
    log "download attempt $attempt failed: $url"
    sleep 5
  done
  return 1
}

prepare_from_assets() {
  local repo="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
  fetch_with_retry "https://github.com/${repo}/releases/download/${FROM_TAG}/install-online.sh" "$WORK_DIR/install-online.sh" \
    || die "cannot download install-online.sh for $FROM_TAG"
  local install_sh="$WORK_DIR/install-${FROM_TAG}.sh"
  fetch_with_retry "https://raw.githubusercontent.com/${repo}/${FROM_TAG}/install/install.sh" "$install_sh" \
    || notice "could not download source installer for $FROM_TAG"
  if [[ -z "$FROM_BUNDLE" ]]; then
    FROM_BUNDLE="$WORK_DIR/stx-${FROM_TAG}-linux-amd64-offline.tar.gz"
    fetch_with_retry "https://github.com/${repo}/releases/download/${FROM_TAG}/stx-${FROM_TAG}-linux-amd64-offline.tar.gz" "$FROM_BUNDLE" \
      || {
        FROM_BUNDLE="$WORK_DIR/stx-offline-linux-amd64.tar.gz"
        fetch_with_retry "https://github.com/${repo}/releases/download/${FROM_TAG}/stx-offline-linux-amd64.tar.gz" "$FROM_BUNDLE" \
          || die "cannot download offline baseline bundle for $FROM_TAG"
      }
  fi
}

install_from() {
  local repo="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
  if [[ ! -f "$WORK_DIR/install-online.sh" ]]; then
    fetch_with_retry "https://github.com/${repo}/releases/download/${FROM_TAG}/install-online.sh" "$WORK_DIR/install-online.sh" \
      || die "cannot download install-online.sh for $FROM_TAG"
  fi

  local install_sh="$WORK_DIR/install-${FROM_TAG}.sh"
  local extra_args=()
  if [[ -f "$install_sh" ]] && grep -q -- '--with-observability' "$install_sh"; then
    extra_args+=(--with-observability)
    log "FROM installer supports --with-observability; enabling legacy stack"
  else
    notice "FROM ($FROM_TAG) installer has no --with-observability flag; legacy stack leg will be skipped"
  fi

  log "installing $FROM_TAG ..."
  local bundle_args=()
  if [[ "$OFFLINE_EXEC" == true || "$ONLINE_STAGE" == true ]]; then
    [[ -f "$FROM_BUNDLE" ]] || die "offline baseline bundle not found: $FROM_BUNDLE"
    bundle_args+=(--bundle-file "$FROM_BUNDLE")
  fi
  sudo bash "$WORK_DIR/install-online.sh" \
    --version "$FROM_TAG" \
    --yes \
    --admin-password "$ADMIN_PASSWORD" \
    ${bundle_args[@]+"${bundle_args[@]}"} \
    ${extra_args[@]+"${extra_args[@]}"}
}

seed_data() {
  start_webhook_sink "$SINK_PORT" "$SINK_LOG"
  seed_common_data "http://127.0.0.1:${SINK_PORT}/notify"

  local out
  local cli_present=false

  if [[ "$(api_status POST "/monitoring/alertmanager/webhook")" != "404" ]]; then
    local payload
    payload="$(jq -nc --arg name "$ALERT_NAME" --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '{
      version:"4",status:"firing",receiver:"stx-webhook",groupKey:"ci:{}",
      commonLabels:{alertname:$name,severity:"warning",cluster_id:"legacy",cluster_name:"legacy",env:"ci"},
      alerts:[{
        status:"firing",
        labels:{alertname:$name,severity:"warning",cluster_id:"legacy",cluster_name:"legacy",env:"ci"},
        annotations:{summary:"ci legacy alert",description:"seeded by ci-upgrade-from-latest"},
        startsAt:$ts,endsAt:"0001-01-01T00:00:00Z",
        generatorURL:"http://prometheus.legacy/graph?g0.expr=ci",
        fingerprint:"ci-fingerprint-1"
      }]}')"
    if [[ "$(api_status POST "/monitoring/alertmanager/webhook" "$payload")" == "200" ]]; then
      SEEDED_LEGACY_ALERT=true
      log "legacy alert seeded via alertmanager webhook"
    else
      notice "alertmanager webhook probe succeeded but ingest failed; legacy alert assert skipped"
    fi
  else
    notice "FROM has no alertmanager webhook; legacy alert assert skipped"
  fi

  if [[ "$SEEDED_CHANNEL" == "true" ]]; then
    local channel_id=""
    if cli_has monitoring notification-channel list; then
      channel_id="$(cli_call out monitoring notification-channel list \
        && jq -r --arg n "$CHANNEL_NAME" '.data.channels[]? // .data.items[]? // empty | select(.name==$n) | .id' <<<"$out" | head -1)" \
        || channel_id=""
    fi
    if [[ -z "$channel_id" ]]; then
      channel_id="$(api_call GET "/monitoring/notification-channels" | jq -r --arg n "$CHANNEL_NAME" '.data.channels[]? // .data.items[]? // empty | select(.name==$n) | .id' | head -1)"
    fi

    cli_present=false
    cli_has monitoring notification-route create && cli_present=true
    if [[ -n "$channel_id" ]]; then
      jq -nc --arg name "$ROUTE_NAME" --argjson ch "$channel_id" \
        '{name:$name,enabled:true,source_type:"remote_alertmanager",channel_id:$ch,send_resolved:true}' \
        >"$WORK_DIR/route-legacy.json"
      jq -nc --arg name "$ROUTE_ALL_NAME" --argjson ch "$channel_id" \
        '{name:$name,enabled:true,source_type:"",channel_id:$ch,send_resolved:true}' \
        >"$WORK_DIR/route-catchall.json"
    fi
    if [[ -n "$channel_id" && "$cli_present" == "true" ]] \
        && cli_call out monitoring notification-route create --request-file "$WORK_DIR/route-legacy.json" --confirm \
        && jq -e '.data.id' <<<"$out" >/dev/null; then
      SEEDED_LEGACY_ROUTE=true
      log "legacy route seeded via CLI"
    fi
    if [[ "$SEEDED_LEGACY_ROUTE" != "true" && -n "$channel_id" ]] \
        && api_call POST "/monitoring/notification-routes" -d @"$WORK_DIR/route-legacy.json" | jq -e '.data.id' >/dev/null; then
      if [[ "$cli_present" == "true" ]]; then
        notice "CLI route create failed on FROM; seeded legacy route via API fallback"
      else
        notice "installed CLI has no 'monitoring notification-route create'; seeded legacy route via API fallback"
      fi
      SEEDED_LEGACY_ROUTE=true
    fi
    [[ "$SEEDED_LEGACY_ROUTE" == "true" ]] || notice "FROM rejected legacy source_type route; invalid_reason route assert skipped"

    if [[ -n "$channel_id" && "$cli_present" == "true" ]] \
        && cli_call out monitoring notification-route create --request-file "$WORK_DIR/route-catchall.json" --confirm \
        && jq -e '.data.id' <<<"$out" >/dev/null; then
      SEEDED_CATCHALL_ROUTE=true
      log "catch-all route seeded via CLI"
    fi
    if [[ "$SEEDED_CATCHALL_ROUTE" != "true" && -n "$channel_id" ]] \
        && api_call POST "/monitoring/notification-routes" -d @"$WORK_DIR/route-catchall.json" | jq -e '.data.id' >/dev/null; then
      SEEDED_CATCHALL_ROUTE=true
    fi
    [[ "$SEEDED_CATCHALL_ROUTE" == "true" ]] || notice "FROM rejected catch-all route; resolved-notification assert may be vacuous"
  fi

  jq -nc --arg name "$POLICY_NAME" '{
    cluster_id:0,name:$name,enabled:true,cooldown_minutes:30,
    conditions:[{template_code:"PROM_CPU_HIGH",enabled:true}]}' \
    >"$WORK_DIR/policy.json"
  cli_present=false
  cli_has diagnostics auto-policy create && cli_present=true
  if [[ "$cli_present" == "true" ]] \
      && cli_call out diagnostics auto-policy create --request-file "$WORK_DIR/policy.json" --confirm \
      && jq -e '.data.id' <<<"$out" >/dev/null; then
    SEEDED_LEGACY_POLICY=true
    log "legacy auto policy seeded via CLI"
  fi
  if [[ "$SEEDED_LEGACY_POLICY" != "true" ]] && api_call POST "/diagnostics/auto-policies" -d @"$WORK_DIR/policy.json" | jq -e '.data.id' >/dev/null; then
    if [[ "$cli_present" == "true" ]]; then
      notice "CLI auto-policy create failed on FROM; seeded via API fallback"
    else
      notice "installed CLI has no 'diagnostics auto-policy create'; seeded via API fallback"
    fi
    SEEDED_LEGACY_POLICY=true
  fi
  [[ "$SEEDED_LEGACY_POLICY" == "true" ]] || notice "FROM rejected PROM_CPU_HIGH condition; invalid_reason policy assert skipped"

  local pid
  for pid in prometheus/prometheus alertmanager/alertmanager grafana/grafana; do
    if sudo -n test -f "$INSTALL_DIR/observability/$pid.pid" 2>/dev/null; then
      local pidnum
      pidnum="$(sudo -n cat "$INSTALL_DIR/observability/$pid.pid" 2>/dev/null || true)"
      if [[ -n "$pidnum" ]] && sudo -n kill -0 "$pidnum" 2>/dev/null; then
        LEGACY_STACK=true
      fi
    fi
  done
  if [[ "$LEGACY_STACK" != "true" ]]; then
    notice "no running legacy observability stack detected; stack assertions will be skipped"
  fi

  cat >"$WORK_DIR/seeded.env" <<EOF
SEEDED_CHANNEL=$SEEDED_CHANNEL
SEEDED_FOLDER=$SEEDED_FOLDER
SEEDED_LEGACY_ALERT=$SEEDED_LEGACY_ALERT
SEEDED_LEGACY_ROUTE=$SEEDED_LEGACY_ROUTE
SEEDED_CATCHALL_ROUTE=$SEEDED_CATCHALL_ROUTE
SEEDED_LEGACY_POLICY=$SEEDED_LEGACY_POLICY
LEGACY_STACK=$LEGACY_STACK
EOF
  log "seed state: channel=$SEEDED_CHANNEL folder=$SEEDED_FOLDER alert=$SEEDED_LEGACY_ALERT route=$SEEDED_LEGACY_ROUTE catchall=$SEEDED_CATCHALL_ROUTE policy=$SEEDED_LEGACY_POLICY stack=$LEGACY_STACK"
}

probe_script_replace() {
  if sudo -n test -f "$INSTALL_DIR/bin/status.sh"; then
    sudo -n bash -c "printf '# ci-upgrade-probe\n' >> '$INSTALL_DIR/bin/status.sh'" \
      || notice "could not touch status.sh; backup-exists assert may be vacuous"
  else
    notice "no bin/status.sh in FROM layout; backup-exists assert may be vacuous"
  fi
}

snapshot_upgrade_state() {
  local status_payload fs_state
  status_payload="$(api_call GET "/self-upgrade/status" | jq -ce '.data | {overall_status,stage,staged_candidates}')"
  fs_state="$(sudo -n find "$INSTALL_DIR/data/self-upgrade" -type f -printf '%P:%s\n' 2>/dev/null | sort || true)"
  printf '%s\n---FILES---\n%s\n' "$status_payload" "$fs_state"
}

assert_wrong_offline_package_rejected() {
  [[ "$ONLINE_STAGE" == true && -f "$FROM_BUNDLE" ]] || return 0
  log "assertions: stx-offline package is rejected without state changes"
  local before after no_confirm_code confirmed_output confirmed_code
  before="$(snapshot_upgrade_state)"
  if run_in_service_netns "$STX" self-upgrade import "$FROM_BUNDLE" --namespace "$CLI_NS" >/dev/null 2>&1; then
    no_confirm_code=0
  else
    no_confirm_code=$?
  fi
  after="$(snapshot_upgrade_state)"
  assert_true "import without --confirm exits non-zero" [ "$no_confirm_code" -ne 0 ]
  assert_true "import without --confirm does not change staging state or files" [ "$before" = "$after" ]

  before="$after"
  if confirmed_output="$(run_in_service_netns "$STX" self-upgrade import "$FROM_BUNDLE" --confirm --namespace "$CLI_NS" 2>&1)"; then
    confirmed_code=0
  else
    confirmed_code=$?
  fi
  after="$(snapshot_upgrade_state)"
  assert_true "stx-offline package import with --confirm exits non-zero" [ "$confirmed_code" -ne 0 ]
  assert_true "stx-offline package is explicitly rejected" grep -Eiq '(bad_offline_import|stx-offline)' <<<"$confirmed_output"
  assert_true "confirmed rejected package does not change staging state or files" [ "$before" = "$after" ]
}

assert_staged_after_restart() {
  [[ "$OFFLINE_EXEC" == true || "$ONLINE_STAGE" == true ]] || return 0
  log "assertions: staged package survives a real STX Server restart"
  sudo -n systemctl restart stx
  wait_for_version "$FROM_VER" 240
  if [[ "$FROM_VER" == 1.8.0 && "$ONLINE_STAGE" != true ]]; then
    log "v1.8.0 requires scanning the saved archive after restart"
    local out
    cli_call out self-upgrade stage scan --file "v${TARGET}/$(basename "$UPGRADE_PKG")" --target-version "$TARGET" --confirm \
      || die "cannot restore the uploaded v1.8.0 archive"
  fi
  local status_payload
  status_payload="$(api_call GET "/self-upgrade/status")"
  assert_true "staged status restored after restart with target version" \
    jq -e --arg target "$TARGET" '(.data.overall_status == "staged") and (.data.stage.status == "staged") and (.data.stage.target_version == $target)' <<<"$status_payload"
}

stage_online_bundle() {
  local out task_id
  log "staging target bundle through the configured local release source ..."
  if cli_has self-upgrade stage; then
    cli_call out self-upgrade stage --target-version "$TARGET" || die "online stage failed via CLI"
    task_id="$(jq -r '.data.id // empty' <<<"$out")"
  else
    notice "installed CLI has no 'self-upgrade stage'; staging via API fallback"
    out="$(api_call POST "/self-upgrade/stage/download" -d "$(jq -nc --arg v "$TARGET" '{target_version:$v}')")"
    task_id="$(jq -r '.data.id // empty' <<<"$out")"
  fi
  [[ -n "$task_id" ]] || die "online stage did not return a task id"
  local start status
  start="$(date +%s)"
  while true; do
    status="$(api_call GET "/self-upgrade/tasks/${task_id}" | jq -er '.data.status')"
    case "$status" in
      staged) return 0 ;;
      staging) ;;
      *) die "online stage task $task_id ended with status=$status" ;;
    esac
    (($(date +%s) - start < 360)) || die "online stage task timed out"
    sleep 5
  done
}

run_self_upgrade() {
  local out

  PRE_FRONTEND_BUILD_ID="$(sudo -n cat "$INSTALL_DIR/frontend/.next/BUILD_ID" 2>/dev/null || true)"

  log "checking target version via self-upgrade check ..."
  if [[ "$ONLINE_STAGE" == true ]]; then
    local stable_target="${TARGET%%-*}"
    if cli_has self-upgrade check; then
      cli_call out self-upgrade check || die "local release check failed"
    else
      notice "installed CLI has no 'self-upgrade check'; checking stable release via API fallback"
      out="$(api_call POST "/self-upgrade/check" -d '{}')"
    fi
    jq -e --arg source "${STX_SELF_UPGRADE_RELEASE_BASE_URL%/}" --arg stable "$stable_target" \
      '(.data.latest_version == $stable) and ((.data.latest_version | contains("-")) | not) and (.data.update_available == true) and (.data.release_url | startswith($source))' \
      <<<"$out" >/dev/null || die "unexpected stable release from local source"
    if cli_has self-upgrade check; then
      cli_call out self-upgrade check --force-latest "$TARGET" \
        || die "pre-release self-upgrade check failed via CLI"
    else
      out="$(api_call POST "/self-upgrade/check" -d "$(jq -nc --arg v "$TARGET" '{force_latest:$v}')")"
    fi
    jq -e --arg source "${STX_SELF_UPGRADE_RELEASE_BASE_URL%/}" --arg target "$TARGET" \
      '(.data.latest_version == $target) and (.data.update_available == true) and (.data.release_url | startswith($source))' \
      <<<"$out" >/dev/null || die "unexpected pre-release target from local source"
  elif cli_has self-upgrade check; then
    cli_call out self-upgrade check --force-latest "$TARGET" >/dev/null \
      || die "self-upgrade check failed via CLI"
  else
    notice "installed CLI has no 'self-upgrade check'; checking via API fallback"
    api_call POST "/self-upgrade/check" -d "$(jq -nc --arg v "$TARGET" '{force_latest:$v}')" >/dev/null
  fi

  if [[ "$ONLINE_STAGE" == true ]]; then
    stage_online_bundle
    assert_wrong_offline_package_rejected
  else
    log "importing upgrade bundle ..."
    if cli_has self-upgrade import; then
      cli_call out self-upgrade import "$UPGRADE_PKG" --confirm >/dev/null \
        || die "self-upgrade import failed via CLI"
      log "bundle imported via CLI"
    else
      notice "installed CLI has no 'self-upgrade import'; importing bundle via API fallback"
      run_in_service_netns curl -fsS \
        -H "Authorization: Bearer $(cli_token)" \
        -H "X-STX-Client: cli" \
        -F "file=@${UPGRADE_PKG}" \
        "${API_BASE}/self-upgrade/stage/import" | jq -e '.data' >/dev/null \
        || die "upgrade bundle import failed via API fallback"
    fi
  fi
  assert_staged_after_restart

  local dry_run_supported=false dry_run_task_id dry_run_status version_payload execute_help
  execute_help="$(run_in_service_netns "$STX" self-upgrade execute --help 2>/dev/null || true)"
  if cli_has self-upgrade execute \
      && cli_has self-upgrade task get \
      && grep -qF -- "--dry-run" <<<"$execute_help"; then
    dry_run_supported=true
  fi
  if [[ "$dry_run_supported" == true ]]; then
    cli_call out self-upgrade execute --dry-run || die "self-upgrade dry-run failed via CLI"
    dry_run_task_id="$(jq -r '.data.id // empty' <<<"$out")"
    [[ -n "$dry_run_task_id" ]] || die "dry-run execute did not return a task id"
    cli_call out self-upgrade task get "$dry_run_task_id" --wait --timeout 6m \
      || die "dry-run task $dry_run_task_id did not succeed (see stderr above)"
    assert_true "dry-run task succeeded" jq -e '.data.status == "succeeded"' <<<"$out"
    assert_true "dry-run task reports dry_run" jq -e '.data.dry_run == true' <<<"$out"
    version_payload="$(api_call GET "/version")"
    assert_true "dry-run leaves service at FROM_VER" \
      version_equals "$(jq -r '.data.version // empty' <<<"$version_payload")" "$FROM_VER"
    dry_run_status="$(api_call GET "/self-upgrade/status")"
    assert_true "dry-run preserves staged target" \
      jq -e --arg target "$TARGET" '(.data.overall_status == "staged") and (.data.stage.status == "staged") and (.data.stage.target_version == $target)' \
      <<<"$dry_run_status"
  else
    notice "installed CLI does not advertise self-upgrade execute --dry-run; dry-run assertion skipped"
  fi

  local task_id
  if cli_has self-upgrade execute; then
    cli_call out self-upgrade execute || die "self-upgrade execute failed via CLI"
    task_id="$(jq -r '.data.id // empty' <<<"$out")"
  else
    notice "installed CLI has no 'self-upgrade execute'; executing via API fallback"
    local exec_resp
    exec_resp="$(api_call POST "/self-upgrade/execute" -d '{"mode":"apply"}')"
    task_id="$(jq -r '.data.id // empty' <<<"$exec_resp")"
  fi
  [[ -n "$task_id" ]] || die "execute did not return a task id"
  log "upgrade task: $task_id"

  if cli_has self-upgrade task get; then
    cli_call out self-upgrade task get "$task_id" --wait --timeout 6m >/dev/null \
      || die "upgrade task $task_id did not succeed (see stderr above)"
    log "upgrade task succeeded (waited via CLI)"
  else
    notice "installed CLI has no 'self-upgrade task get'; polling task via API fallback"
    local start now status
    start="$(date +%s)"
    while true; do
      status="$(api_call GET "/self-upgrade/tasks/${task_id}" 2>/dev/null \
        | jq -r '.data.status // empty' 2>/dev/null || true)"
      case "$status" in
        succeeded) log "upgrade task succeeded"; break ;;
        failed|cancelled)
          api_call GET "/self-upgrade/tasks/${task_id}" || true
          die "upgrade task $task_id ended with status=$status"
          ;;
      esac
      now="$(date +%s)"
      ((now - start < 360)) || die "upgrade task timed out (last status: ${status:-unreachable})"
      sleep 5
    done
  fi

  wait_for_version "$TARGET" 360

  log "verifying CLI credentials survived the upgrade ..."
  cli_credentials_ok
  log "CLI credentials valid after upgrade"

  local status_out history_out
  cli_call status_out self-upgrade status || die "self-upgrade status failed via CLI"
  assert_true "self-upgrade status reports TARGET" \
    jq -e --arg target "$TARGET" '.data.current_version == $target' <<<"$status_out"
  cli_call history_out self-upgrade history || die "self-upgrade history failed via CLI"
  assert_true "self-upgrade history contains the formal successful task" \
    jq -e --arg task_id "$task_id" --arg target "$TARGET" \
    'any(.data[]?; (.id == $task_id) and (.status == "succeeded") and (.target_version == $target))' \
    <<<"$history_out"
}

systemd_active() {
  for _ in 1 2 3 4 5; do
    sudo -n systemctl is-active --quiet stx && return 0
    sleep 2
  done
  return 1
}

upgrade_jar_checksums() {
  python3 - "$UPGRADE_PKG" <<'PYTHON'
import hashlib
import sys
import tarfile

names = ("stx-java-proxy-v2.jar", "stx-java-proxy-v3.jar", "stx-preview-sink.jar")
paths = {"lib/" + name for name in names}
found = {}
with tarfile.open(sys.argv[1], "r|gz") as archive:
    for item in archive:
        path = item.name[2:] if item.name.startswith("./") else item.name
        if path not in paths:
            continue
        if not item.isfile() or item.size == 0 or path in found:
            sys.exit("invalid or duplicate upgrade JAR: " + path)
        digest = hashlib.sha256()
        with archive.extractfile(item) as stream:
            for chunk in iter(lambda: stream.read(1024 * 1024), b""):
                digest.update(chunk)
        found[path] = digest.hexdigest()
for name in names:
    if "lib/" + name not in found:
        sys.exit("missing upgrade JAR: " + name)
    print(found["lib/" + name], name)
PYTHON
}

assert_upgrade_jars() {
  local expected name actual
  while read -r expected name; do
    actual="$(sudo -n sha256sum "$INSTALL_DIR/lib/$name" | awk '{print $1}')" || actual=""
    assert_true "installed $name matches upgrade bundle SHA-256" [ "$actual" = "$expected" ]
    if [[ -z "$UPGRADE_BUNDLE" && -n "$RELEASES_DIR" && -f "$RELEASES_DIR/$name" ]]; then
      assert_true "bundled $name matches dist/releases SHA-256" \
        [ "$(sha256sum "$RELEASES_DIR/$name" | awk '{print $1}')" = "$expected" ]
    fi
  done <<<"$UPGRADE_JAR_CHECKSUMS"
}

assert_generic() {
  log "assertions: generic"

  assert_true "systemd active" systemd_active
  wait_for_frontend "$FRONTEND_URL" 60 || true
  assert_common_post_upgrade "$TARGET" "$FRONTEND_URL"
  assert_upgrade_jars

  local post_build
  post_build="$(sudo -n cat "$INSTALL_DIR/frontend/.next/BUILD_ID" 2>/dev/null || true)"
  if sudo -n test -d "$INSTALL_DIR/frontend.bak" || sudo -n test -d "$INSTALL_DIR/frontend.failed"; then
    assert_true "frontend files swapped" bash -c "[ -n '$post_build' ] && [ '$post_build' != '$PRE_FRONTEND_BUILD_ID' ]"
  else
    notice "no frontend.bak/frontend.failed: FROM upgrader predates the frontend file swap; swap assert skipped"
  fi

  assert_true "bin/start.sh identical" sudo -n cmp -s "$INSTALL_DIR/bin/start.sh" "$ROOT_DIR/install/bin/start.sh"
  assert_true "bin/stop.sh identical" sudo -n cmp -s "$INSTALL_DIR/bin/stop.sh" "$ROOT_DIR/install/bin/stop.sh"
  assert_true "bin/status.sh identical" sudo -n cmp -s "$INSTALL_DIR/bin/status.sh" "$ROOT_DIR/install/bin/status.sh"
  assert_true "observability.sh moved" bash -c "! sudo -n test -f '$INSTALL_DIR/bin/lib/observability.sh'"
  assert_true "backup exists" bash -c "sudo -n find '$INSTALL_DIR/bin' -name '*.bak-*' -print -quit | grep -q ."

  assert_true "no panic in backend.log" bash -c "! sudo -n grep -qE 'panic|fatal error' '$INSTALL_DIR/logs/backend.log' 2>/dev/null"
}

assert_offline_status_payload() {
  jq -e '(.data.staging_dir | type == "string" and length > 0) and (.data.staged_candidates | type == "array")' >/dev/null <<<"$1"
}

assert_offline_capabilities() {
  [[ "$OFFLINE_EXEC" == true ]] || return 0
  log "assertions: offline capabilities"
  local status_payload=""
  status_payload="$(api_call GET "/self-upgrade/status" 2>/dev/null || true)"
  assert_true "offline self-upgrade status exposes staging_dir and staged_candidates" \
    assert_offline_status_payload "$status_payload"
  assert_true "cli exposes self-upgrade stage scan" cli_has self-upgrade stage scan
  local code
  code="$(run_in_service_netns curl -sS -o /dev/null -w '%{http_code}' -L "${FRONTEND_URL%/}/system-upgrade" 2>/dev/null || true)"
  assert_true "offline system-upgrade page HTTP 200" [ "$code" = "200" ]
}

assert_legacy_stack() {
  [[ "$LEGACY_STACK" == "true" ]] || { notice "legacy stack assertions skipped"; return 0; }
  log "assertions: legacy observability stack"

  local start now alive
  start="$(date +%s)"
  while true; do
    alive=0
    for name in prometheus alertmanager grafana grafana-server; do
      if pgrep -x "$name" >/dev/null 2>&1; then
        alive=$((alive + 1))
      fi
    done
    ((alive == 0)) && break
    now="$(date +%s)"
    if ((now - start >= 210)); then
      FAILED_ASSERTS+=("legacy processes exited")
      log "  FAIL legacy processes exited ($alive still running)"
      break
    fi
    sleep 5
  done
  if ((alive == 0)); then log "  PASS legacy processes exited"; fi

  for port in 9090 9093 3000; do
    assert_true "port $port closed" bash -c "! sudo -n ss -ltn 2>/dev/null | grep -q ':$port '"
  done
  assert_true "observability dir kept" sudo -n test -d "$INSTALL_DIR/observability"
  assert_true "legacy config sections WARN in log" bash -c "sudo -n grep -q '已废弃的旧外部监控配置段\|deprecated external monitoring sections' '$INSTALL_DIR/logs/backend.log' 2>/dev/null"
}

assert_legacy_alert() {
  [[ "$SEEDED_LEGACY_ALERT" == "true" ]] || { notice "legacy alert assertions skipped"; return 0; }
  log "assertions: legacy alerts"
  local out

  local resolved_count
  resolved_count="$(cli_call out monitoring alert-instance list --status resolved \
    && jq -r --arg n "$ALERT_NAME" '[.data.alerts[]? | select(.alert_name==$n and .status=="resolved")] | length' <<<"$out" 2>/dev/null)" \
    || resolved_count=-1
  assert_true "legacy alert resolved" [ "$resolved_count" -ge 1 ]

  local count
  count="$(cli_call out monitoring alert-instance list --status firing \
    && jq -r --arg n "$ALERT_NAME" '[.data.alerts[]? | select(.alert_name==$n)] | length' <<<"$out" 2>/dev/null)" \
    || count=-1
  assert_true "legacy alert not firing" [ "$count" = "0" ]

  if [[ "$SEEDED_CATCHALL_ROUTE" == "true" ]]; then
    assert_true "no resolved notification" bash -c "! grep -qi 'resolved' '$SINK_LOG' 2>/dev/null || ! grep -qi '$ALERT_NAME' '$SINK_LOG'"
  else
    notice "catch-all route not seeded; resolved-notification assert skipped"
  fi
}

assert_invalid_configs() {
  log "assertions: invalid config surfacing"
  local out

  if [[ "$SEEDED_LEGACY_ROUTE" == "true" ]]; then
    if cli_call out monitoring notification-route list >/dev/null 2>&1; then
      local reason detail
      reason="$(cli_call out monitoring notification-route list \
        && jq -r --arg n "$ROUTE_NAME" '[.data.routes[]? | select(.name==$n)][0].invalid_reason // empty' <<<"$out" 2>/dev/null)" \
        || reason=""
      detail="$(cli_call out monitoring notification-route list \
        && jq -r --arg n "$ROUTE_NAME" '[.data.routes[]? | select(.name==$n)][0].invalid_detail // empty' <<<"$out" 2>/dev/null)" \
        || detail=""
      assert_true "route invalid_reason=legacy_source_type" [ "$reason" = "legacy_source_type" ]
      assert_true "route invalid_detail=remote_alertmanager" [ "$detail" = "remote_alertmanager" ]
      assert_true "route WARN in log" bash -c "sudo -n grep -qi '通知路由.*失效\|notification route.*invalid\|invalid.*notification route' '$INSTALL_DIR/logs/backend.log' 2>/dev/null"
    else
      notice "target has no 'monitoring notification-route' API; route invalid_reason assertions skipped"
    fi
  else
    notice "route invalid_reason assertions skipped"
  fi

  if [[ "$SEEDED_LEGACY_POLICY" == "true" ]]; then
    local reason detail
    reason="$(cli_call out diagnostics auto-policy list \
      && jq -r --arg n "$POLICY_NAME" '[.data.items[]? | select(.name==$n)][0].invalid_reason // empty' <<<"$out" 2>/dev/null)" \
      || reason=""
    detail="$(cli_call out diagnostics auto-policy list \
      && jq -r --arg n "$POLICY_NAME" '[.data.items[]? | select(.name==$n)][0].invalid_detail // empty' <<<"$out" 2>/dev/null)" \
      || detail=""
    assert_true "policy invalid_reason=legacy_condition_code" [ "$reason" = "legacy_condition_code" ]
    assert_true "policy invalid_detail=PROM_CPU_HIGH" [ "$detail" = "PROM_CPU_HIGH" ]
    assert_true "policy WARN in log" bash -c "sudo -n grep -qi '巡检.*失效\|auto.*polic.*invalid\|invalid.*auto.*polic' '$INSTALL_DIR/logs/backend.log' 2>/dev/null"
  else
    notice "policy invalid_reason assertions skipped"
  fi
}

assert_second_restart() {
  log "assertions: second restart"
  sudo -n systemctl restart stx
  wait_for_version "$TARGET" 240
  cli_credentials_ok
  assert_generic
  if [[ "$LEGACY_STACK" == "true" ]]; then
    for name in prometheus alertmanager grafana grafana-server; do
      assert_true "no $name after restart" bash -c "! pgrep -x '$name' >/dev/null 2>&1"
    done
  fi
}

finish() {
  cat >"$COLLECT_DIR/summary.txt" <<EOF
from=$FROM_TAG target=$TARGET
channel=$SEEDED_CHANNEL folder=$SEEDED_FOLDER alert=$SEEDED_LEGACY_ALERT route=$SEEDED_LEGACY_ROUTE policy=$SEEDED_LEGACY_POLICY stack=$LEGACY_STACK
failed_asserts=${FAILED_ASSERTS[*]:-none}
EOF
  if ((${#FAILED_ASSERTS[@]} > 0)); then
    log "FAILED: ${FAILED_ASSERTS[*]}"
    exit 1
  fi
  log "all assertions passed: $FROM_TAG -> $TARGET"
}

open_install_dir_for_cli() {
  sudo -n chmod o+x "$INSTALL_DIR" || die "cannot open execute bit on $INSTALL_DIR"
  sudo -n chmod a+x "$INSTALL_DIR/stx" || die "cannot chmod +x $INSTALL_DIR/stx"
}

main() {
  require_cmds curl jq python3 sudo
  mkdir -p "$COLLECT_DIR"
  resolve_from_version
  resolve_target_version
  if same_version_release; then
    notice "FROM ($FROM_TAG) == TARGET (v$TARGET): same-version re-release, upgrade leg skipped"
    exit 0
  fi
  build_upgrade_package
  UPGRADE_JAR_CHECKSUMS="$(upgrade_jar_checksums)" || die "invalid runtime JARs in $UPGRADE_PKG"
  if [[ "$OFFLINE_EXEC" == true || "$ONLINE_STAGE" == true ]]; then
    prepare_from_assets
  fi
  install_from
  if [[ "$STOP_AFTER_INSTALL" == true ]]; then
    wait_for_version "$FROM_VER"
    wait_for_frontend "$FRONTEND_URL" 120
    echo "bundle=$(realpath "$UPGRADE_PKG")" >> "${GITHUB_OUTPUT:?}"
    return 0
  fi
  configure_release_source
  setup_offline_systemd_netns
  wait_for_version "$FROM_VER"
  open_install_dir_for_cli
  cli_login
  seed_data
  probe_script_replace
  run_self_upgrade
  assert_generic
  assert_offline_capabilities
  assert_legacy_stack
  assert_legacy_alert
  assert_invalid_configs
  assert_second_restart
  finish
}

main "$@"
