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

mode="${1:?usage: $0 <plain|systemd|mysql|postgres> [release-tag]}"
tag="${2:-v1.8.1}"
DOCKER="${DOCKER:-docker}"
image="${STX_SMOKE_IMAGE:-debian:bookworm}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
name="stx-install-smoke-${mode}-$$"
work="$(mktemp -d)"
db="stx-smoke-db-$$"
cleanup() {
  $DOCKER rm -f "$name" "$db" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

bash "$ROOT_DIR/install/build-offline-bundle.sh" --variant amd64 --from-release "$tag" --version "$tag" \
  --without-observability --output-dir "$work/out" --cache-dir "$work/cache"
bundle="stx-${tag}-linux-amd64-offline.tar.gz"
[[ -f "$work/out/$bundle" ]] || { echo "[smoke] bundle $bundle was not built" >&2; exit 1; }

cp "$work/cache/release-$tag/SHA256SUMS" "$work/out/SHA256SUMS"

inner="$(cat <<'INNER'
source /src/install/download-lib.sh || exit 1
set -uo pipefail
fail=0
check() { if eval "$2"; then echo "[smoke] OK   $1"; else echo "[smoke] FAIL $1"; fail=1; fi; }
api_port() { awk "/^app:/{a=1} a&&/^  addr:/{gsub(/[^0-9]/,\"\",\$2);print \$2;exit}" /opt/stx/config.yaml; }
verify_asset() {
  local route="$1" hash="$2" port="$3" code
  code="$(curl -fsS --max-time 15 -o /tmp/asset.jar -w '%{http_code}' "http://127.0.0.1:${port}/api/v1/agent/assets/$route")" || return 1
  [[ "$code" == 200 ]] && stx_verify_sha256 /tmp/asset.jar "$hash"
}
verify() {
  local port code expected jar epoch
  local -a jars=(stx-java-proxy-v2.jar stx-java-proxy-v3.jar)
  local filename_routes=true
  check "/opt/stx/scripts/stx-java-proxy.sh exists" "[[ -x /opt/stx/scripts/stx-java-proxy.sh ]]"
  expected="$(stx_release_checksum /bundle/SHA256SUMS stx-java-proxy.sh)" || exit 1
  check "stx-java-proxy.sh matches release SHA256SUMS" 'stx_verify_sha256 /opt/stx/scripts/stx-java-proxy.sh "$expected"'
  port="$(api_port)"
  for _ in $(seq 1 30); do
    code="$(curl -s -o /tmp/asset.sh -w "%{http_code}" "http://127.0.0.1:${port}/api/v1/agent/assets/stx-java-proxy.sh" || true)"
    [[ "$code" == 200 ]] && break; sleep 2
  done
  check "GET /api/v1/agent/assets/stx-java-proxy.sh -> $code" "[[ \"$code\" == 200 ]]"
  if stx_legacy_without_preview_sink "$TAG" /bundle/SHA256SUMS; then
    filename_routes=false
  else
    jars+=(stx-preview-sink.jar)
  fi
  for jar in "${jars[@]}"; do
    expected="$(stx_release_checksum /bundle/SHA256SUMS "$jar")" || exit 1
    check "lib/$jar matches release SHA256SUMS" '[[ -s "/opt/stx/lib/$jar" ]] && stx_verify_sha256 "/opt/stx/lib/$jar" "$expected"'
    if [[ "$filename_routes" == true ]]; then
      check "GET $jar returns 200 and matches release SHA256SUMS" 'verify_asset "$jar" "$expected" "$port"'
    fi
    if [[ "$jar" == stx-java-proxy-*.jar ]]; then
      epoch="${jar%.jar}"
      epoch="${epoch##*-}"
      check "GET stx-java-proxy.jar?version=$epoch returns 200 and matches release SHA256SUMS" 'verify_asset "stx-java-proxy.jar?version=$epoch" "$expected" "$port"'
    fi
  done
  check "/opt/stx/bin/status.sh reports backend running" "grep -q \"backend: running\" <<<\"\$(/opt/stx/bin/status.sh)\""
}
INNER
)"

install_cmd="bash /src/install/install-online.sh -y --bundle-file /bundle/$bundle --without-observability"

extra_pkgs=""
if [[ "$mode" == systemd ]]; then
  extra_pkgs="systemd systemd-sysv dbus"
fi
prep='export DEBIAN_FRONTEND=noninteractive
for i in 1 2 3 4 5; do apt-get update -qq >/dev/null 2>&1 && break; sleep 5; done
apt-get install -y -qq --no-install-recommends curl ca-certificates iproute2 procps '"$extra_pkgs"' >/dev/null 2>&1'

case "$mode" in
  plain)
    $DOCKER run --rm --name "$name" -e TAG="$tag" -v "$ROOT_DIR:/src:ro" -v "$work/out:/bundle:ro" "$image" bash -c "
      $prep
      $inner
      check 'python3 is NOT installed' '! command -v python3 >/dev/null'
      $install_cmd --no-systemd 2>&1 | grep -vE '^ *[0-9]+ |% Total|Dload'; rc=\${PIPESTATUS[0]}
      check \"install-online.sh exit 0 (rc=\$rc)\" '[[ \$rc -eq 0 ]]'
      verify
      exit \$fail"
    ;;
  systemd)
    install_cmd="$install_cmd --work-dir /var/tmp"
    $DOCKER run -d --name "$name" --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
      -e TAG="$tag" -v "$ROOT_DIR:/src:ro" -v "$work/out:/bundle:ro" "$image" \
      bash -c "$prep; touch /tmp/prep-done; exec /sbin/init" >/dev/null
    for _ in $(seq 1 100); do
      $DOCKER exec "$name" test -d /run/systemd/system 2>/dev/null && break; sleep 3
    done
    for _ in $(seq 1 50); do
      st="$($DOCKER exec "$name" systemctl is-active systemd-tmpfiles-setup 2>/dev/null || true)"
      [[ "$st" == active || "$st" == failed ]] && break
      sleep 1
    done
    $DOCKER exec -e TAG="$tag" -e TMPDIR=/var/tmp "$name" bash -c "
      $inner
      check 'python3 is NOT installed' '! command -v python3 >/dev/null'
      check 'systemd is PID1' '[[ -d /run/systemd/system ]]'
      $install_cmd 2>&1 | grep -vE '^ *[0-9]+ |% Total|Dload'; rc=\${PIPESTATUS[0]}
      check \"install #1 exit 0 (rc=\$rc)\" '[[ \$rc -eq 0 ]]'
      check 'stx.service enabled' '[[ \$(systemctl is-enabled stx) == enabled ]]'
      check 'stx.service active' '[[ \$(systemctl is-active stx) == active ]]'
      check 'processes run inside the unit cgroup' 'grep -q \"stx server\" <<<\"\$(systemctl status stx --no-pager)\"'
      verify
      /opt/stx/bin/stop.sh >/dev/null 2>&1
      check 'after stop.sh unit still active(exited)' '[[ \$(systemctl is-active stx) == active ]]'
      check 'after stop.sh backend stopped' 'grep -q \"backend: stopped\" <<<\"\$(/opt/stx/bin/status.sh)\"'
      $install_cmd 2>&1 | grep -E '\\[(OK|ERROR)\\] started|auto starting|ERROR'; rc=\${PIPESTATUS[0]}
      check \"install #2 (reinstall) exit 0 (rc=\$rc)\" '[[ \$rc -eq 0 ]]'
      verify
      systemctl restart stx; sleep 3
      check 'systemctl restart stx keeps it running' 'grep -q \"backend: running\" <<<\"\$(/opt/stx/bin/status.sh)\"'
      systemctl stop stx; sleep 2
      check 'systemctl stop stx stops backend' 'grep -q \"backend: stopped\" <<<\"\$(/opt/stx/bin/status.sh)\"'
      exit \$fail"
    ;;
  mysql)
    $DOCKER run -d --name "$db" -e MYSQL_ROOT_PASSWORD=rootpw -e MYSQL_DATABASE=stx \
      "${STX_SMOKE_MYSQL_IMAGE:-mysql:8.0}" >/dev/null
    for _ in $(seq 1 60); do
      $DOCKER exec "$db" mysqladmin -uroot -prootpw --silent ping >/dev/null 2>&1 \
        && $DOCKER exec "$db" mysql -uroot -prootpw -e "SELECT 1" stx >/dev/null 2>&1 && break
      sleep 3
    done
    db_ip="$($DOCKER inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$db")"
    echo "[smoke] MySQL at $db_ip:3306"
    $DOCKER run -d --name "$name" -v "$ROOT_DIR:/src:ro" -v "$work/out:/bundle:ro" "$image" \
      bash -c "$prep; touch /tmp/prep-done; sleep infinity" >/dev/null
    for _ in $(seq 1 100); do $DOCKER exec "$name" test -f /tmp/prep-done 2>/dev/null && break; sleep 3; done
    # shellcheck disable=SC2016
    mysql_inner='
      login_ok() { curl -s -m 10 -H "Content-Type: application/json" -d "{\"username\":\"admin\",\"password\":\"$1\"}" \
        "http://127.0.0.1:$(api_port)/api/v1/auth/login" | grep -q "\"username\":\"admin\""; }
      db_args="--db-type mysql --db-host '"$db_ip"' --db-port 3306 --db-user root --db-password rootpw --db-name stx"
      '"$install_cmd"' --no-systemd $db_args --admin-password Pw-One-111 >/tmp/i1.log 2>&1; rc=$?
      check "install #1 on empty MySQL exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
      check "install #1: config database.type mysql" "grep -q \"type: \\\"mysql\\\"\" /opt/stx/config.yaml"
      verify
      check "install #1: login with Pw-One-111" "login_ok Pw-One-111"
      check "install #1: summary says password changed" "grep -q 安装时已修改 /tmp/i1.log"
      /opt/stx/bin/stop.sh >/dev/null 2>&1
      touch /tmp/need-wipe
      while [[ -e /tmp/need-wipe ]]; do sleep 1; done
      '"$install_cmd"' --no-systemd --admin-password Pw-Two-222 >/tmp/i2.log 2>&1; rc=$?
      check "install #2 (preserved config, empty DB) exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
      check "install #2: kept external MySQL config" "grep -q \"type: \\\"mysql\\\"\" /opt/stx/config.yaml"
      check "install #2: login with Pw-Two-222 (new password applied)" "login_ok Pw-Two-222"
      check "install #2: summary says password changed" "grep -q 安装时已修改 /tmp/i2.log"
      '"$install_cmd"' --no-systemd --admin-password Pw-Three-333 >/tmp/i3.log 2>&1; rc=$?
      check "install #3 (admin exists) exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
      check "install #3: Pw-Two-222 still works" "login_ok Pw-Two-222"
      check "install #3: Pw-Three-333 rejected" "! login_ok Pw-Three-333"
      check "install #3: summary says existing password kept" "grep -q 沿用已有数据库中的密码 /tmp/i3.log"
      '"$install_cmd"' --no-systemd >/tmp/i4.log 2>&1; rc=$?
      check "install #4 exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
      verify
      check "install #4: summary says existing password kept" "grep -q 沿用已有数据库中的密码 /tmp/i4.log"
      check "install #3: unapplied Pw-Three-333 removed from config" "! grep -qF Pw-Three-333 /opt/stx/config.yaml"
      check "install #3: config restored to the applied password" "grep -qF Pw-Two-222 /opt/stx/config.yaml"
      check "install #4: summary/log does not contain Pw-Two-222" "! grep -qF Pw-Two-222 /tmp/i4.log"
      check "logs/install.log does not contain any password" "! grep -qE \"Pw-(One-111|Two-222|Three-333)|rootpw\" /opt/stx/logs/install.log"
      check "no /tmp/stx-install-*.log contains a password" "! grep -lE \"Pw-(One-111|Two-222|Three-333)\" /tmp/stx-install-*.log"
      '"$install_cmd"' --no-systemd --no-start >/tmp/i5.log 2>&1; rc=$?
      check "install #5 (--no-start) exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
      check "install #5: summary does not contain Pw-Two-222" "! grep -qF Pw-Two-222 /tmp/i5.log"
      check "install #5: summary says the password is not shown" "grep -q 出于安全不在此显示 /tmp/i5.log"
      exit $fail'
    $DOCKER exec -e TAG="$tag" "$name" bash -c "$inner $mysql_inner" &
    inner_pid=$!
    for _ in $(seq 1 200); do
      $DOCKER exec "$name" test -e /tmp/need-wipe 2>/dev/null && break
      kill -0 "$inner_pid" 2>/dev/null || break
      sleep 3
    done
    if $DOCKER exec "$name" test -e /tmp/need-wipe 2>/dev/null; then
      $DOCKER exec "$db" mysql -uroot -prootpw -e "DROP DATABASE stx; CREATE DATABASE stx DEFAULT CHARACTER SET utf8mb4;"
      echo "[smoke] MySQL database stx emptied"
      $DOCKER exec "$name" rm -f /tmp/need-wipe
    fi
    rc=0; wait "$inner_pid" || rc=$?
    [[ $rc -eq 0 ]] || { $DOCKER exec "$name" bash -c "tail -40 /tmp/i*.log" || true; exit "$rc"; }
    ;;
  postgres)
    $DOCKER run -d --name "$db" -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=rootpw -e POSTGRES_DB=stx \
      "${STX_SMOKE_POSTGRES_IMAGE:-postgres:16-alpine}" >/dev/null
    for _ in $(seq 1 60); do
      $DOCKER exec "$db" pg_isready -U postgres -d stx >/dev/null 2>&1 \
        && $DOCKER exec "$db" psql -U postgres -d stx -c "SELECT 1" >/dev/null 2>&1 && break
      sleep 3
    done
    db_ip="$($DOCKER inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$db")"
    echo "[smoke] PostgreSQL at $db_ip:5432"
    $DOCKER run -d --name "$name" -v "$ROOT_DIR:/src:ro" -v "$work/out:/bundle:ro" "$image" \
      bash -c "$prep; touch /tmp/prep-done; sleep infinity" >/dev/null
    for _ in $(seq 1 100); do $DOCKER exec "$name" test -f /tmp/prep-done 2>/dev/null && break; sleep 3; done
    # shellcheck disable=SC2016
    pg_inner='
      login_ok() { curl -s -m 10 -H "Content-Type: application/json" -d "{\"username\":\"admin\",\"password\":\"$1\"}" \
        "http://127.0.0.1:$(api_port)/api/v1/auth/login" | grep -q "\"username\":\"admin\""; }
      check "util-linux script (pseudo-terminal) available" "command -v script >/dev/null"
      printf "\n3\n%s\n\npostgres\nrootpw\n\nPg-One-111\nPg-One-111\n" "'"$db_ip"'" >/tmp/pg-menu.in
      script -qec "bash /src/install/install-online.sh --bundle-file /bundle/'"$bundle"' --without-observability --no-systemd \
        --frontend-port 17880 --http-port 17800 --grpc-port 17890 --external-ip 127.0.0.1" /dev/null </tmp/pg-menu.in >/tmp/i1.log 2>&1; rc=$?
      check "install #1 (interactive menu 3) exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
      check "install #1: menu offered 3) PostgreSQL" "grep -q \"3) PostgreSQL\" /tmp/i1.log"
      check "install #1: postgres create-database hint" "grep -q \"CREATE DATABASE stx;\" /tmp/i1.log"
      check "install #1: no MySQL utf8mb4 hint" "! grep -q utf8mb4 /tmp/i1.log"
      check "install #1: config database.type postgres" "grep -q \"type: \\\"postgres\\\"\" /opt/stx/config.yaml"
      check "install #1: config database.port 5432" "grep -q \"port: 5432\" /opt/stx/config.yaml"
      check "install #1: login with Pg-One-111" "login_ok Pg-One-111"
      check "install #1: summary says password changed" "grep -q 安装时已修改 /tmp/i1.log"
      verify
      '"$install_cmd"' --no-systemd --db-type pg --db-host '"$db_ip"' --db-user postgres --db-password rootpw \
        --admin-password Pg-Two-222 >/tmp/i2.log 2>&1; rc=$?
      check "install #2 (--db-type pg) exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
      check "install #2: config database.type postgres" "grep -q \"type: \\\"postgres\\\"\" /opt/stx/config.yaml"
      check "install #2: Pg-One-111 still works" "login_ok Pg-One-111"
      check "install #2: Pg-Two-222 rejected" "! login_ok Pg-Two-222"
      check "install #2: summary says existing password kept" "grep -q 沿用已有数据库中的密码 /tmp/i2.log"
      check "install #2: unapplied Pg-Two-222 removed from config" "! grep -qF Pg-Two-222 /opt/stx/config.yaml"
      verify
      check "install #2: log has no password" "! grep -qE \"Pg-(One-111|Two-222)|rootpw\" /tmp/i2.log"
      check "logs/install.log does not contain any password" "! grep -qE \"Pg-(One-111|Two-222)|rootpw\" /opt/stx/logs/install.log"
      check "no /tmp/stx-install-*.log contains a password" "! grep -lE \"Pg-(One-111|Two-222)|rootpw\" /tmp/stx-install-*.log"
      exit $fail'
    rc=0; $DOCKER exec -e TAG="$tag" "$name" bash -c "$inner $pg_inner" || rc=$?
    [[ $rc -eq 0 ]] || { $DOCKER exec "$name" bash -c "tail -60 /tmp/i*.log; tail -40 /opt/stx/logs/backend.log" || true; exit "$rc"; }
    ;;
  *)
    echo "unknown mode: $mode" >&2
    exit 2
    ;;
esac
echo "[smoke] mode=$mode tag=$tag passed"
