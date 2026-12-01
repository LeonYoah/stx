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

KUBECONFORM_VERSION="0.6.7"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
CHART_DIR="${REPO_ROOT}/deploy/helm/stx"
RENDER_ONLY=0

for arg in "$@"; do
  case "$arg" in
    --render-only)
      RENDER_ONLY=1
      ;;
    *)
      echo "[ERROR] Unknown argument: ${arg} (expected: --render-only)" >&2
      exit 2
      ;;
  esac
done

if ! command -v helm >/dev/null 2>&1; then
  echo "[ERROR] helm binary is required" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

mkdir -p "${TMP_DIR}/helm" "${TMP_DIR}/engine" "${TMP_DIR}/bin"

render_helm_variant() {
  local variant="$1"
  shift
  local out_file="${TMP_DIR}/helm/${variant}.yaml"
  helm template stx "$CHART_DIR" -n stx "$@" > "$out_file"
  if [[ ! -s "$out_file" ]]; then
    echo "[ERROR] Helm template output is empty for variant: ${variant}" >&2
    exit 1
  fi
  if ! grep -qE '^kind:[[:space:]]+' "$out_file"; then
    echo "[ERROR] Helm template output contains no Kubernetes resource kind for variant: ${variant}" >&2
    exit 1
  fi
}

verify_sha256() {
  local file_path="$1"
  local expected="$2"
  local actual=""
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file_path" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file_path" | awk '{print $1}')"
  else
    echo "[ERROR] Neither sha256sum nor shasum is available for checksum verification" >&2
    exit 1
  fi
  if [[ "$actual" != "$expected" ]]; then
    echo "[ERROR] SHA256 mismatch for ${file_path}: expected ${expected}, got ${actual}" >&2
    exit 1
  fi
}

install_kubeconform() {
  local os_raw arch_raw asset expected_sha
  os_raw="$(uname -s)"
  arch_raw="$(uname -m)"

  case "${os_raw}:${arch_raw}" in
    Linux:x86_64|Linux:amd64)
      asset="kubeconform-linux-amd64.tar.gz"
      expected_sha="95f14e87aa28c09d5941f11bd024c1d02fdc0303ccaa23f61cef67bc92619d73"
      ;;
    Linux:aarch64|Linux:arm64)
      asset="kubeconform-linux-arm64.tar.gz"
      expected_sha="dc82f79bb03c5479b1ae5fd4af221e4b5a3111f62bf01a2795d9c5c20fa96644"
      ;;
    Darwin:x86_64)
      asset="kubeconform-darwin-amd64.tar.gz"
      expected_sha="3b5324ac4fd38ac60a49823b4051ff42ff7eb70144f1e9741fed1d14bc4fdb4e"
      ;;
    Darwin:arm64)
      asset="kubeconform-darwin-arm64.tar.gz"
      expected_sha="cbb47d938a8d18eb5f79cb33663b2cecdee0c8ac0bf562ebcfca903df5f0802f"
      ;;
    *)
      echo "[ERROR] Unsupported platform for kubeconform v${KUBECONFORM_VERSION}: ${os_raw}/${arch_raw}" >&2
      exit 1
      ;;
  esac

  local url="https://github.com/yannh/kubeconform/releases/download/v${KUBECONFORM_VERSION}/${asset}"
  local archive="${TMP_DIR}/${asset}"
  curl -fsSL --retry 3 --retry-delay 2 -o "$archive" "$url"
  verify_sha256 "$archive" "$expected_sha"
  tar -xzf "$archive" -C "${TMP_DIR}/bin" kubeconform
  chmod +x "${TMP_DIR}/bin/kubeconform"
}

cd "$REPO_ROOT"

render_helm_variant "default-split-sqlite"
render_helm_variant "all-in-one-sqlite" --set allInOne.enabled=true
render_helm_variant "split-builtin-mysql" --set mysql.enabled=true
render_helm_variant "all-in-one-builtin-postgresql" --set allInOne.enabled=true --set postgresql.enabled=true
render_helm_variant "external-postgres-ingress" \
  --set database.type=postgres \
  --set database.host=db.example.com \
  --set ingress.enabled=true \
  --set ingress.host=stx.example.com
render_helm_variant "grpc-nodeport-rbac-all" \
  --set grpc.service.type=NodePort \
  --set grpc.service.nodePort=30890 \
  --set rbac.allowDelete=true \
  --set rbac.allowSecrets=true \
  --set rbac.allowApplication=true

if command -v go >/dev/null 2>&1; then
  STX_K8S_SCHEMA_DUMP_DIR="${TMP_DIR}/engine" \
    go test ./internal/pkg/k8s -run '^TestDumpRenderedK8sManifests$' -count=1
elif [[ "$RENDER_ONLY" -eq 0 ]]; then
  echo "[ERROR] go binary is required for full K8s schema check" >&2
  exit 1
fi

shopt -s nullglob
helm_files=("${TMP_DIR}/helm"/*.yaml)
engine_files=("${TMP_DIR}/engine"/*.yaml)
shopt -u nullglob

if [[ "${#engine_files[@]}" -gt 0 ]]; then
  for f in "${engine_files[@]}"; do
    if [[ ! -s "$f" ]]; then
      echo "[ERROR] Engine manifest dump is empty: ${f}" >&2
      exit 1
    fi
    if ! grep -qE '^kind:[[:space:]]+' "$f"; then
      echo "[ERROR] Engine manifest dump contains no Kubernetes resource kind: ${f}" >&2
      exit 1
    fi
  done
fi

if [[ "$RENDER_ONLY" -eq 1 ]]; then
  echo "[OK] Rendered ${#helm_files[@]} Helm manifest bundle(s) and ${#engine_files[@]} engine manifest bundle(s) (--render-only)."
  exit 0
fi

all_manifests=()
if [[ "${#helm_files[@]}" -gt 0 ]]; then
  all_manifests+=("${helm_files[@]}")
fi
if [[ "${#engine_files[@]}" -gt 0 ]]; then
  all_manifests+=("${engine_files[@]}")
fi
if [[ "${#all_manifests[@]}" -eq 0 ]]; then
  echo "[ERROR] No rendered Kubernetes manifest bundles found to validate" >&2
  exit 1
fi

install_kubeconform

for k8s_version in 1.22.0 1.32.0; do
  echo "[INFO] Running kubeconform v${KUBECONFORM_VERSION} for Kubernetes ${k8s_version} on ${#all_manifests[@]} bundle(s)..."
  "${TMP_DIR}/bin/kubeconform" \
    -strict \
    -ignore-missing-schemas \
    -summary \
    -kubernetes-version "$k8s_version" \
    "${all_manifests[@]}"
done

echo "[OK] All ${#all_manifests[@]} Kubernetes manifest bundle(s) passed kubeconform validation for 1.22.0 and 1.32.0."
