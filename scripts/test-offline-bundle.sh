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

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT

fail=0
ok() { echo "OK $*"; }
bad() { echo "FAIL $*"; fail=1; }
assert_file() { if [[ -e "$2" ]]; then ok "$1"; else bad "$1: missing $2"; fi; }
assert_no_file() { if [[ ! -e "$2" ]]; then ok "$1"; else bad "$1: unexpected $2"; fi; }
assert_grep() { if grep -qF -- "$2" "$3" 2>/dev/null; then ok "$1"; else bad "$1: [$2] not in $3"; sed 's/^/    | /' "$3" 2>/dev/null || true; fi; }
assert_no_grep() { if ! grep -qF -- "$2" "$3" 2>/dev/null; then ok "$1"; else bad "$1: [$2] unexpectedly in $3"; sed 's/^/    | /' "$3" 2>/dev/null || true; fi; }

NONODE="$T/nonode"
mkdir -p "$NONODE"
IFS=: read -r -a _path_dirs <<<"$PATH"
for d in "${_path_dirs[@]}"; do
  [[ -d "$d" ]] || continue
  for f in "$d"/*; do
    n="${f##*/}"
    [[ "$n" == node || "$n" == nodejs || -e "$NONODE/$n" || ! -x "$f" || -d "$f" ]] && continue
    ln -s "$f" "$NONODE/$n"
  done
done

make_fake_node() {
  local dir="$1" ver="$2"
  mkdir -p "$dir"
  # shellcheck disable=SC2016
  printf '#!/bin/sh\nif [ "$1" = "-v" ]; then echo %s; exit 0; fi\nexit 0\n' "$ver" >"$dir/node"
  chmod +x "$dir/node"
}

REL="$T/releases"
DEPS="$T/deps"
VER=v9.9.9
mkdir -p "$REL" "$DEPS" "$T/build/frontend" "$T/build/node-v22.0.0-linux-x64" "$T/build/node-v18.20.8-linux-x64-glibc217"
printf '#!/bin/sh\necho stx\n' >"$REL/stx-linux-amd64"
echo 'console.log("fe")' >"$T/build/frontend/server.js"
tar -C "$T/build/frontend" -czf "$REL/frontend-standalone-${VER}-linux-amd64.tar.gz" .
cp "$REL/stx-linux-amd64" "$REL/stx-linux-arm64"
cp "$REL/stx-linux-amd64" "$REL/stx-agent-linux-amd64"
cp "$REL/stx-linux-amd64" "$REL/stx-agent-linux-arm64"
cp "$REL/frontend-standalone-${VER}-linux-amd64.tar.gz" "$REL/frontend-standalone-${VER}-linux-arm64.tar.gz"
echo proxy-v2 >"$REL/stx-java-proxy-v2.jar"
echo proxy-v3 >"$REL/stx-java-proxy-v3.jar"
make_fake_node "$T/build/node-v22.0.0-linux-x64/bin" v22.0.0
make_fake_node "$T/build/node-v18.20.8-linux-x64-glibc217/bin" v18.20.8
tar -C "$T/build" -czf "$DEPS/node-22-official-linux-amd64.tar.gz" node-v22.0.0-linux-x64
tar -C "$T/build" -czf "$DEPS/node-22-official-linux-arm64.tar.gz" node-v22.0.0-linux-x64
tar -C "$T/build" -czf "$DEPS/node-18-glibc217-linux-amd64.tar.gz" node-v18.20.8-linux-x64-glibc217

run_build() {
  bash "$ROOT_DIR/install/build-offline-bundle.sh" --version "$VER" --from-dir "$REL" --deps-dir "$DEPS" \
    --without-observability --output-dir "$T/out" --cache-dir "$T/cache" --keep-dir "$@"
}

assert_jar_hashes() {
  local jar expected
  for jar in stx-java-proxy-v2.jar stx-java-proxy-v3.jar stx-preview-sink.jar; do
    expected="$(sha256sum <"$REL/$jar")"
    if [[ -s "$2/$jar" && "$(sha256sum <"$2/$jar")" == "$expected" ]]; then
      ok "$1 $jar matches release"
    else
      bad "$1 missing or incorrect $jar"
    fi
  done
}

if run_build --variant amd64 >"$T/no-preview.log" 2>&1; then
  bad "build must fail when stx-preview-sink.jar is missing"
fi
assert_grep "missing preview error names the asset" "stx-preview-sink.jar" "$T/no-preview.log"
echo preview >"$REL/stx-preview-sink.jar"

if run_build --variant all --alias >"$T/build.log" 2>&1; then
  ok "build-offline-bundle all variants exits 0"
else
  bad "build-offline-bundle failed"; sed 's/^/    | /' "$T/build.log"
fi
for plat in linux-amd64 linux-arm64 linux-amd64-centos7; do
  assert_file "bundle $plat tarball" "$T/out/stx-${VER}-${plat}-offline.tar.gz"
  assert_file "bundle $plat sha256" "$T/out/stx-${VER}-${plat}-offline.tar.gz.sha256"
  assert_file "bundle $plat latest alias" "$T/out/stx-offline-${plat}.tar.gz"
  assert_grep "alias $plat sha256 names the alias file" "stx-offline-${plat}.tar.gz" "$T/out/stx-offline-${plat}.tar.gz.sha256"
  if (cd "$T/out" && sha256sum -c "stx-${VER}-${plat}-offline.tar.gz.sha256" >/dev/null 2>&1); then
    ok "bundle $plat sha256 verifies"
  else
    bad "bundle $plat sha256 does not verify"
  fi
  d="$T/out/stx-${VER}-${plat}-offline"
  for f in install.sh install-core.sh download-lib.sh config.example.yaml MANIFEST.json README-OFFLINE.md SHA256SUMS \
    bin/start.sh bin/stop.sh bin/status.sh scripts/stx-java-proxy.sh \
    packages/stx-java-proxy-v2.jar packages/stx-java-proxy-v3.jar packages/stx-preview-sink.jar; do
    assert_file "bundle $plat has $f" "$d/$f"
  done
  mkdir -p "$T/$plat"
  tar -xzf "$d.tar.gz" -C "$T/$plat"
  assert_jar_hashes "bundle $plat" "$T/$plat/$(basename "$d")/packages"
done
C7="$T/out/stx-${VER}-linux-amd64-centos7-offline"
A64="$T/out/stx-${VER}-linux-amd64-offline"
assert_file "centos7 bundle uses node-18-glibc217" "$C7/packages/node-18-glibc217-linux-amd64.tar.gz"
assert_grep "centos7 MANIFEST min_glibc 2.17" '"min_glibc": "2.17"' "$C7/MANIFEST.json"
assert_grep "centos7 MANIFEST node_version" '"node_version": "v18.20.8"' "$C7/MANIFEST.json"
assert_file "amd64 bundle uses node-22-official" "$A64/packages/node-22-official-linux-amd64.tar.gz"
assert_grep "amd64 MANIFEST min_glibc 2.28" '"min_glibc": "2.28"' "$A64/MANIFEST.json"
assert_file "arm64 bundle uses node-22-official arm64" \
  "$T/out/stx-${VER}-linux-arm64-offline/packages/node-22-official-linux-arm64.tar.gz"

mv "$DEPS/node-18-glibc217-linux-amd64.tar.gz" "$T/node18.bak"
if run_build --variant centos7 >"$T/build-missing.log" 2>&1; then
  bad "build must fail when the node package is missing"
else
  ok "build fails when the node package is missing"
fi
assert_grep "missing node error names the asset" "node-18-glibc217-linux-amd64.tar.gz" "$T/build-missing.log"
mv "$T/node18.bak" "$DEPS/node-18-glibc217-linux-amd64.tar.gz"

echo "0000000000000000000000000000000000000000000000000000000000000000  node-22-official-linux-amd64.tar.gz" \
  >"$DEPS/node-22-official-linux-amd64.tar.gz.sha256"
if run_build --variant amd64 >"$T/build-badsha.log" 2>&1; then
  bad "build must fail on node sha256 mismatch"
else
  ok "build fails on node sha256 mismatch"
fi
rm -f "$DEPS/node-22-official-linux-amd64.tar.gz.sha256"

cp "$REL/stx-linux-amd64" "$T/stx.bak"
printf '#!/bin/sh\n# /lib64/ld-linux-x86-64.so.2\n' >"$REL/stx-linux-amd64"
if PATH="$NONODE" bash -c 'command -v readelf >/dev/null' 2>/dev/null; then
  ok "readelf present; dynamic check uses INTERP (skip grep heuristic test)"
else
  if run_build --variant centos7 >"$T/build-dyn.log" 2>&1; then
    bad "build must reject a dynamically linked stx binary"
  else
    ok "build rejects a dynamically linked stx binary"
  fi
fi
cp "$T/stx.bak" "$REL/stx-linux-amd64"

bash "$ROOT_DIR/install/build-offline-bundle.sh" --help >"$T/help.log" 2>&1 || true
assert_grep "--help documents centos7" "centos7" "$T/help.log"

inst="$T/inst-bundled"
if PATH="$NONODE" bash "$A64/install.sh" -y --install-dir "$inst" \
  --no-start --no-systemd --without-observability >"$T/install-bundled.log" 2>&1; then
  ok "install bundled-node offline exits 0"
else
  bad "install bundled-node offline failed"; sed 's/^/    | /' "$T/install-bundled.log"
fi
if [[ -x "$inst/runtime/node/bin/node" && ! -L "$inst/runtime/node/bin/node" ]] \
  && [[ "$("$inst/runtime/node/bin/node" -v)" == "v22.0.0" ]]; then
  ok "install uses bundled node runtime"
else
  bad "install did not stage bundled node runtime"
fi
assert_grep "install logs numbered steps" "[1/7]" "$T/install-bundled.log"
assert_grep "install prints summary" "STX 安装完成" "$T/install-bundled.log"
assert_grep "install prints default password" "admin123" "$T/install-bundled.log"
assert_grep "install prints next steps" "后续步骤" "$T/install-bundled.log"
assert_file "install writes stx.env" "$inst/stx.env"
assert_file "install stages stx-java-proxy.sh" "$inst/scripts/stx-java-proxy.sh"
assert_jar_hashes "installed" "$inst/lib"

cp -a "$A64" "$T/damaged"
try_install() {
  PATH="$NONODE" bash "$1/install.sh" -y --install-dir "$2" --no-start --no-systemd --without-observability
}
echo broken >"$T/damaged/packages/stx-preview-sink.jar"
if try_install "$T/damaged" "$inst" >"$T/bad-preview.log" 2>&1; then
  bad "reinstall accepted corrupted preview"
fi
assert_grep "damaged preview rejected" "sha256 mismatch" "$T/bad-preview.log"
mv "$T/damaged/packages/stx-preview-sink.jar" "$T/corrupt.jar"
if try_install "$T/damaged" "$inst" >"$T/missing-preview.log" 2>&1; then
  bad "installed preview masked missing preview in bundle"
fi
assert_grep "missing preview rejected" "missing or empty stx-preview-sink.jar" "$T/missing-preview.log"
assert_jar_hashes "failed reinstall preserves" "$inst/lib"

mkdir -p "$T/corrupt-copy"
cat >"$T/corrupt-copy/tar" <<'TAR'
#!/usr/bin/env bash
"$REAL_TAR" "$@" || exit 1
if [[ "$1" == -C && "$2" == "$CORRUPT_DEST" && "$3" == -xf ]]; then
  echo corrupt >"$CORRUPT_DEST/lib/stx-preview-sink.jar"
fi
TAR
chmod +x "$T/corrupt-copy/tar"
if REAL_TAR="$(command -v tar)" CORRUPT_DEST="$T/bad-copy" PATH="$T/corrupt-copy:$NONODE" \
  bash "$A64/install.sh" -y --install-dir "$T/bad-copy" --no-start --no-systemd --without-observability >"$T/bad-copy.log" 2>&1; then
  bad "installation accepted corrupted file on disk"
fi
assert_grep "installed preview hash checked" "sha256 mismatch for $T/bad-copy/lib/stx-preview-sink.jar" "$T/bad-copy.log"

mkdir -p "$T/release-bin" "$T/old-release"
cat >"$T/release-bin/curl" <<'CURL'
#!/usr/bin/env bash
while [[ $# -gt 0 ]]; do
  case "$1" in -o) out="$2"; shift 2 ;; http*) url="$1"; shift ;; *) shift ;; esac
done
cp "$TEST_RELEASE/${url##*/}" "$out"
CURL
chmod +x "$T/release-bin/curl"
cp "$REL"/stx*-linux-amd64 "$REL"/stx-java-proxy-*.jar "$T/old-release/"
cp "$REL/frontend-standalone-${VER}-linux-amd64.tar.gz" "$T/old-release/frontend-standalone-linux-amd64.tar.gz"
(cd "$T/old-release" && sha256sum stx-java-proxy-*.jar >SHA256SUMS)
build_release() {
  TEST_RELEASE="$T/old-release" PATH="$T/release-bin:$PATH" bash "$ROOT_DIR/install/build-offline-bundle.sh" \
    --variant amd64 --from-release "$1" --deps-dir "$DEPS" --output-dir "$T/from-release" --cache-dir "$T/cache" --keep-dir
}
if build_release v1.6.0 >"$T/legacy.log" 2>&1 && try_install "$T/from-release/stx-v1.6.0-linux-amd64-offline" "$T/legacy" >>"$T/legacy.log" 2>&1; then
  assert_file "legacy release installs proxy" "$T/legacy/lib/stx-java-proxy-v3.jar"
  assert_no_file "legacy release does not require preview" "$T/legacy/lib/stx-preview-sink.jar"
else
  bad "legacy release failed"; cat "$T/legacy.log"
fi
if build_release v1.7.0 >"$T/missing-sum.log" 2>&1; then bad "modern release without preview checksum accepted"; fi
assert_grep "modern release needs preview checksum" "invalid checksum for stx-preview-sink.jar" "$T/missing-sum.log"
(cd "$REL" && sha256sum stx-preview-sink.jar) >>"$T/old-release/SHA256SUMS"
if build_release v1.7.0 >"$T/missing-asset.log" 2>&1; then bad "missing listed preview accepted"; fi
assert_grep "modern release must download listed preview" "stx-preview-sink.jar" "$T/missing-asset.log"

if build_release v1.6.0 >"$T/legacy-listed.log" 2>&1; then bad "legacy tag ignored a listed preview"; fi
assert_grep "legacy tag respects listed preview" "stx-preview-sink.jar" "$T/legacy-listed.log"
cp "$T/corrupt.jar" "$T/old-release/stx-preview-sink.jar"
if build_release v1.7.0 >"$T/release-mismatch.log" 2>&1; then bad "corrupt release asset accepted"; fi
assert_grep "downloaded preview hash checked" "sha256 mismatch" "$T/release-mismatch.log"

mkdir -p "$T/sibling-parent/stx" "$T/sibling-parent/bundle"
cp -a "$A64"/. "$T/sibling-parent/bundle/"
if PATH="$NONODE" bash "$T/sibling-parent/bundle/install.sh" -y --install-dir "$T/inst-sibling" \
  --no-start --no-systemd --without-observability >"$T/install-sibling.log" 2>&1; then
  ok "install ignores sibling stx directory"
else
  bad "install misread sibling stx directory"; sed 's/^/    | /' "$T/install-sibling.log"
fi
assert_grep "sibling install prints bundle variant" "离线包 / bundle: variant=" "$T/install-sibling.log"
assert_no_grep "sibling install does not report missing payload" "package payload missing: bin/start.sh" "$T/install-sibling.log"

make_fake_node "$T/hostnode" v20.11.1
inst="$T/inst-prefer"
PATH="$T/hostnode:$NONODE" bash "$A64/install.sh" -y --install-dir "$inst" \
  --no-start --no-systemd --without-observability >"$T/install-prefer.log" 2>&1 || true
if [[ -x "$inst/runtime/node/bin/node" && "$("$inst/runtime/node/bin/node" -v)" == "v22.0.0" ]]; then
  ok "install prefers bundled node over host node"
else
  bad "install did not prefer bundled node"; sed 's/^/    | /' "$T/install-prefer.log"
fi

if PATH="$NONODE" bash "$A64/install.sh" -y --install-dir "$T/inst-nonode" --without-node \
  --no-start --no-systemd --without-observability >"$T/install-nonode.log" 2>&1; then
  bad "install --without-node on node-less host must fail"
else
  ok "install --without-node on node-less host fails"
fi
assert_grep "install --without-node error explains Node >= 18.18" "need >= 18.18" "$T/install-nonode.log"
assert_grep "failure names the failed step" "安装失败：第 3/7 步" "$T/install-nonode.log"

make_fake_node "$T/oldnode" v16.20.2
if PATH="$T/oldnode:$NONODE" bash "$A64/install.sh" -y --install-dir "$T/inst-old" --without-node \
  --no-start --no-systemd --without-observability >"$T/install-old.log" 2>&1; then
  bad "install with old host node must fail"
else
  ok "install with old host node fails"
fi
assert_grep "install error shows found version" "found: v16.20.2" "$T/install-old.log"

inst="$T/inst-host"
if PATH="$T/hostnode:$NONODE" bash "$A64/install.sh" -y --install-dir "$inst" --without-node \
  --no-start --no-systemd --without-observability >"$T/install-host.log" 2>&1; then
  ok "install --without-node with host node v20 exits 0"
else
  bad "install with host node v20 failed"; sed 's/^/    | /' "$T/install-host.log"
fi
if [[ -L "$inst/runtime/node/bin/node" && "$(readlink "$inst/runtime/node/bin/node")" == "$T/hostnode/node" ]]; then
  ok "install links host node with --without-node"
else
  bad "install did not link host node"
fi

mkdir -p "$T/oldglibc"
printf '#!/bin/sh\necho "ldd (GNU libc) 2.17"\n' >"$T/oldglibc/ldd"; chmod +x "$T/oldglibc/ldd"
if PATH="$T/oldglibc:$NONODE" bash "$A64/install.sh" -y --install-dir "$T/inst-glibc" \
  --no-start --no-systemd --without-observability >"$T/install-glibc.log" 2>&1; then
  bad "official-Node bundle must be refused on glibc 2.17"
else
  ok "official-Node bundle refused on glibc 2.17"
fi
assert_grep "glibc error points to the centos7 bundle" "centos7-offline" "$T/install-glibc.log"
if PATH="$T/oldglibc:$NONODE" bash "$C7/install.sh" -y --install-dir "$T/inst-c7" \
  --no-start --no-systemd --without-observability >"$T/install-c7.log" 2>&1; then
  ok "centos7 bundle installs on glibc 2.17"
else
  bad "centos7 bundle failed on glibc 2.17"; sed 's/^/    | /' "$T/install-c7.log"
fi

if PATH="$NONODE" bash "$ROOT_DIR/install/install-online.sh" -y --bundle-file "$T/out/stx-${VER}-linux-amd64-offline.tar.gz" \
  --install-dir "$T/online-inst" --no-start --no-systemd --without-observability --work-dir "$T" >"$T/online.log" 2>&1; then
  ok "install-online --bundle-file exits 0"
else
  bad "install-online --bundle-file failed"; sed 's/^/    | /' "$T/online.log"
fi
assert_file "install-online installed stx" "$T/online-inst/stx"
assert_grep "install-online logs download steps" "下载 [1/2]" "$T/online.log"

bash "$ROOT_DIR/install/download-bundle.sh" --variant centos7 --print-urls >"$T/urls.log" 2>&1 || true
assert_grep "print-urls v4 line" 'wget "https://v4.gh-proxy.org/https://github.com/LeonYoah/stx/releases/latest/download/stx-offline-linux-amd64-centos7.tar.gz"' "$T/urls.log"
assert_grep "print-urls direct line" 'wget "https://github.com/LeonYoah/stx/releases/latest/download/stx-offline-linux-amd64-centos7.tar.gz"' "$T/urls.log"
if [[ "$(grep -c '^wget ' "$T/urls.log")" -eq 6 ]]; then ok "print-urls prints 6 lines"; else bad "print-urls line count"; fi
bash "$ROOT_DIR/install/download-bundle.sh" --variant arm64 --version v1.3.0 --print-urls >"$T/urls2.log" 2>&1 || true
assert_grep "print-urls versioned name" "releases/download/v1.3.0/stx-v1.3.0-linux-arm64-offline.tar.gz" "$T/urls2.log"

mkdir -p "$T/pipe/bin" "$T/pipe/cwd"
printf 'echo EVIL-CWD-LIB; exit 9\n' >"$T/pipe/cwd/download-lib.sh"
cat >"$T/pipe/bin/curl" <<CURL
#!/usr/bin/env bash
out=""; url=""
while [[ \$# -gt 0 ]]; do
  case "\$1" in -o) out="\$2"; shift 2 ;; -w) shift 2 ;; http*) url="\$1"; shift ;; *) shift ;; esac
done
echo "\$url" >>"$T/pipe/calls"
case "\$url" in
  https://raw.githubusercontent.com/*/v7.7.7/install/download-lib.sh) cp "$ROOT_DIR/install/download-lib.sh" "\$out"; printf 200 ;;
  https://raw.githubusercontent.com/*/v6.6.6/install/download-lib.sh) echo old >"\$out"; printf 200 ;;
  *) printf 404 ;;
esac
CURL
chmod +x "$T/pipe/bin/curl"
sed 's/^STX_SCRIPT_RELEASE_TAG=""$/STX_SCRIPT_RELEASE_TAG="v7.7.7"/' "$ROOT_DIR/install/install-online.sh" >"$T/pipe/baked.sh"
(cd "$T/pipe/cwd" && PATH="$T/pipe/bin:$PATH" bash -s -- --version v6.6.6 --help <"$T/pipe/baked.sh" >"$T/pipe/out.log" 2>&1) || true
if grep -q EVIL-CWD-LIB "$T/pipe/out.log"; then bad "curl|bash must not source download-lib.sh from cwd"; else ok "curl|bash ignores download-lib.sh in cwd"; fi
assert_grep "curl|bash usage printed via fetched lib" "STX 一键安装" "$T/pipe/out.log"
if [[ "$(sed -n 1p "$T/pipe/calls")" == *"/v6.6.6/install/download-lib.sh" && "$(sed -n 2p "$T/pipe/calls")" == *"/v7.7.7/install/download-lib.sh" ]]; then
  ok "lib fetch order: --version tag, then baked release tag"
else
  bad "lib fetch order wrong"; sed 's/^/    | /' "$T/pipe/calls"
fi
assert_grep "fallback warns about the version mismatch" "using v7.7.7" "$T/pipe/out.log"
: >"$T/pipe/calls"
sed 's/^STX_SCRIPT_RELEASE_TAG=""$/STX_SCRIPT_RELEASE_TAG="v5.5.5"/' "$ROOT_DIR/install/install-online.sh" >"$T/pipe/baked2.sh"
if (cd "$T/pipe/cwd" && PATH="$T/pipe/bin:$PATH" bash -s -- --help <"$T/pipe/baked2.sh" >"$T/pipe/out2.log" 2>&1); then
  bad "baked script without a lib for its tag must fail"
else
  ok "baked script without a lib for its tag fails"
fi
if grep -q '/main/' "$T/pipe/calls"; then bad "baked script must not fetch from main"; else ok "baked script never fetches from main"; fi
: >"$T/pipe/calls"
(cd "$T/pipe/cwd" && PATH="$T/pipe/bin:$PATH" bash -s -- --help <"$ROOT_DIR/install/install-online.sh" >/dev/null 2>&1) || true
assert_grep "repo (unbaked) script falls back to main" '/main/install/download-lib.sh' "$T/pipe/calls"
for entry in install-online.sh download-bundle.sh; do
  assert_grep "release-tag placeholder present in $entry" 'STX_SCRIPT_RELEASE_TAG=""' "$ROOT_DIR/install/$entry"
done

mkdir -p "$T/fakeid"
# shellcheck disable=SC2016
printf '#!/bin/sh\nif [ "$1" = "-u" ]; then echo 1000; exit 0; fi\nexec %s "$@"\n' "$(command -v id)" >"$T/fakeid/id"
chmod +x "$T/fakeid/id"
if PATH="$T/fakeid:$NONODE" bash "$A64/install.sh" -y --db-type pg --db-password 'S3cr et!' --admin-password Adm-Pw-9 \
  --external-ip 'a b' >"$T/nonroot.log" 2>&1; then
  bad "non-root install without --install-dir must fail"
else
  ok "non-root install without --install-dir fails"
fi
assert_grep "non-root error asks for sudo" "请用 sudo 执行：sudo $A64/install.sh -y --db-type pg --db-password ****** --admin-password ****** --external-ip a\ b" "$T/nonroot.log"
assert_no_grep "non-root error never prints the db password" "S3cr" "$T/nonroot.log"
assert_no_grep "non-root error never prints the admin password" "Adm-Pw-9" "$T/nonroot.log"
assert_no_grep "non-root error happens before pre-flight checks" "安装前检查" "$T/nonroot.log"
if PATH="$T/fakeid:$NONODE" bash "$A64/install.sh" -y --install-dir "$T/inst-nosd" --no-start \
  --without-observability >"$T/nonroot2.log" 2>&1; then
  bad "non-root install without --no-systemd must fail"
else
  ok "non-root install with --install-dir but without --no-systemd fails"
fi
assert_grep "non-root hint names --no-systemd" "--no-systemd" "$T/nonroot2.log"
if PATH="$T/fakeid:$NONODE" bash "$A64/install.sh" -y --install-dir /proc/stx-not-writable --no-systemd --no-start \
  >"$T/nonroot3.log" 2>&1; then
  bad "non-root install into an unwritable dir must fail"
else
  ok "non-root install into an unwritable --install-dir fails"
fi
assert_grep "unwritable dir asks for sudo" "请用 sudo 执行" "$T/nonroot3.log"
if PATH="$T/fakeid:$NONODE" bash "$ROOT_DIR/install/install-online.sh" -y --bundle-file "$T/out/stx-${VER}-linux-amd64-offline.tar.gz" \
  --work-dir "$T" >"$T/nonroot-online.log" 2>&1; then
  bad "non-root install-online without --install-dir must fail"
else
  ok "non-root install-online fails before extracting"
fi
assert_grep "install-online asks for sudo" "请用 sudo 执行：sudo bash $ROOT_DIR/install/install-online.sh -y --bundle-file" "$T/nonroot-online.log"
assert_no_grep "install-online fails before any download step" "下载 [1/" "$T/nonroot-online.log"

pty_ok=false
if command -v script >/dev/null 2>&1; then
  printf 'k\n' >"$T/pty-probe.in"
  # shellcheck disable=SC2016
  timeout 20 script -qec 'sleep 1; read -r a </dev/tty; echo "pty-probe=$a"' /dev/null <"$T/pty-probe.in" >"$T/pty-probe.log" 2>&1 || true
  grep -q 'pty-probe=k' "$T/pty-probe.log" && pty_ok=true
fi
if [[ "$pty_ok" == true ]]; then
  inst="$T/inst-pg-menu"
  printf '9\n3\n\n\nstxuser\nPg-Secret-77\n\n\n' >"$T/pg-menu.in"
  (
    unset CI STX_ASSUME_YES STX_NONINTERACTIVE
    PATH="$NONODE" timeout 120 script -qec "bash '$A64/install.sh' --install-dir '$inst' --no-start --no-systemd \
      --without-observability --frontend-port 47880 --http-port 47800 --grpc-port 47890 --external-ip 127.0.0.1" \
      /dev/null <"$T/pg-menu.in" >"$T/pg-menu.log" 2>&1
  ) || true
  assert_grep "menu offers 3) PostgreSQL" "3) PostgreSQL" "$T/pg-menu.log"
  assert_grep "menu rejects an invalid choice with 1、2 或 3" "请输入 1、2 或 3" "$T/pg-menu.log"
  assert_grep "menu choice 3 asks the postgres port with default 5432" "postgres 端口 / port [默认 5432]" "$T/pg-menu.log"
  assert_grep "postgres create-database hint (no utf8mb4)" "CREATE DATABASE stx OWNER stxuser;" "$T/pg-menu.log"
  assert_no_grep "postgres hint has no MySQL charset" "utf8mb4" "$T/pg-menu.log"
  assert_file "interactive run wrote logs/install.log" "$inst/logs/install.log"
  assert_grep "install log records the chosen database" "db=postgres" "$inst/logs/install.log"
  assert_no_grep "install log never contains the db password" "Pg-Secret-77" "$inst/logs/install.log"
  assert_grep "config database.type postgres" 'type: "postgres"' "$inst/config.yaml"
  assert_grep "config database.port 5432" "port: 5432" "$inst/config.yaml"
  assert_grep "config database.username" 'username: "stxuser"' "$inst/config.yaml"
  assert_grep "config database.password" 'password: "Pg-Secret-77"' "$inst/config.yaml"
  assert_grep "config database.database" 'database: "stx"' "$inst/config.yaml"
else
  echo "SKIP interactive menu test (no util-linux script that can feed a pseudo-terminal)"
fi

for alias in postgresql PG; do
  inst="$T/inst-pg-$alias"
  if PATH="$NONODE" STX_DB_PASSWORD=env-pw-1 bash "$A64/install.sh" -y --install-dir "$inst" --no-start --no-systemd \
    --without-observability --db-type "$alias" --db-host 127.0.0.1 --db-port 1 >"$T/pg-$alias.log" 2>&1; then
    ok "--db-type $alias installs"
  else
    bad "--db-type $alias failed"; sed 's/^/    | /' "$T/pg-$alias.log"
  fi
  assert_grep "--db-type $alias => type postgres" 'type: "postgres"' "$inst/config.yaml"
  assert_grep "--db-type $alias => default user postgres" 'username: "postgres"' "$inst/config.yaml"
  assert_grep "--db-type $alias => STX_DB_PASSWORD written" 'password: "env-pw-1"' "$inst/config.yaml"
  assert_grep "--db-type $alias => CREATE DATABASE stx;" "CREATE DATABASE stx;" "$T/pg-$alias.log"
  assert_no_grep "--db-type $alias log has no db password" "env-pw-1" "$T/pg-$alias.log"
done
inst="$T/inst-mysql"
PATH="$NONODE" bash "$A64/install.sh" -y --install-dir "$inst" --no-start --no-systemd --without-observability \
  --db-type mysql --db-host 127.0.0.1 --db-port 1 >"$T/mysql.log" 2>&1 || true
assert_grep "mysql keeps the utf8mb4 hint" "CREATE DATABASE stx DEFAULT CHARACTER SET utf8mb4;" "$T/mysql.log"
if PATH="$NONODE" bash "$A64/install.sh" -y --install-dir "$T/inst-bad" --no-systemd --db-type oracle >"$T/bad-db.log" 2>&1; then
  bad "--db-type oracle must fail"
else
  ok "--db-type oracle fails"
fi
assert_grep "--db-type oracle error lists the types" "sqlite|mysql|postgres" "$T/bad-db.log"

for d in "$A64" "$C7"; do
  if compgen -G "$d/packages/observability-*" >/dev/null || [[ -e "$d/bin/lib/observability.sh" ]]; then
    bad "bundle $(basename "$d") still ships the external monitoring stack"
  else
    ok "bundle $(basename "$d") ships no external monitoring stack"
  fi
  assert_no_grep "bundle $(basename "$d") MANIFEST has no with_observability" "with_observability" "$d/MANIFEST.json"
done

inst="$T/inst-upgrade"
mkdir -p "$inst/observability/prometheus/data"
echo keep >"$inst/observability/prometheus/data/marker"
if PATH="$NONODE" bash "$A64/install.sh" -y --install-dir "$inst" --no-start --no-systemd \
  --with-observability --prometheus-port 19090 --alertmanager-port 19093 --grafana-port 13000 >"$T/install-legacy-flags.log" 2>&1; then
  bad "install accepted legacy monitoring flags"
else
  ok "install rejects legacy monitoring flags"
fi
if PATH="$NONODE" bash "$A64/install.sh" -y --install-dir "$inst" --no-start --no-systemd >"$T/install-upgrade.log" 2>&1; then
  ok "upgrade install succeeds without legacy flags"
else
  bad "upgrade install failed"; sed 's/^/    | /' "$T/install-upgrade.log"
fi
assert_grep "install notes the legacy monitoring dir" "旧版监控组件目录" "$T/install-upgrade.log"
assert_file "legacy monitoring data is kept" "$inst/observability/prometheus/data/marker"
assert_no_grep "stx.env drops legacy stack ports" "STX_PROMETHEUS_PORT" "$inst/stx.env"
assert_grep "summary shows built-in monitoring" "内置监控" "$T/install-upgrade.log"

for script in start.sh stop.sh; do
  if bash "$ROOT_DIR/install/bin/$script" --observability auto --help >"$T/$script.help" 2>&1; then
    ok "$script accepts legacy --observability"
  else
    bad "$script rejects legacy --observability"; sed 's/^/    | /' "$T/$script.help"
  fi
done

LEGACY="$T/legacy stop"
mkdir -p "$LEGACY/bin" "$LEGACY/run" "$LEGACY/observability/prometheus/data"
cp "$ROOT_DIR/install/bin/stop.sh" "$LEGACY/bin/stop.sh"
sleep 60 &
legacy_pid=$!
echo "$legacy_pid" >"$LEGACY/observability/prometheus/prometheus.pid"
bash "$LEGACY/bin/stop.sh" >"$T/legacy-stop.log" 2>&1 || true
if kill -0 "$legacy_pid" 2>/dev/null; then
  bad "stop.sh left the legacy monitoring process running"; kill "$legacy_pid" 2>/dev/null || true
else
  ok "stop.sh stops the legacy monitoring process"
fi
assert_no_file "stop.sh removes the legacy pid file" "$LEGACY/observability/prometheus/prometheus.pid"
assert_file "stop.sh keeps legacy monitoring data" "$LEGACY/observability/prometheus/data"

exit "$fail"
