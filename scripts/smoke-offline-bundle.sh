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

bundle="${1:?usage: $0 <bundle.tar.gz> [image]}"
bundle="$(cd "$(dirname "$bundle")" && pwd)/$(basename "$bundle")"
image="${2:-}"
if [[ -z "$image" ]]; then
  case "$bundle" in
    *centos7*) image="centos:7" ;;
    *) image="ubuntu:22.04" ;;
  esac
fi
DOCKER="${DOCKER:-docker}"
name="stx-bundle-smoke-$$"
cleanup() { $DOCKER rm -f "$name" >/dev/null 2>&1 || true; }
trap cleanup EXIT

echo "[smoke] bundle=$(basename "$bundle") image=$image"

inner="$(cat <<'INNER'
set -uo pipefail
fail=0
check() { if eval "$2"; then echo "[smoke] OK   $1"; else echo "[smoke] FAIL $1"; fail=1; fi; }
code() { /opt/stx/runtime/node/bin/node -e "fetch(process.argv[1],{redirect:\"manual\",signal:AbortSignal.timeout(5000)}).then((response)=>{process.stdout.write(String(response.status))}).catch(()=>process.exit(1))" "$1" 2>/dev/null || true; }
request() { /opt/stx/runtime/node/bin/node -e "fetch(process.argv[1],{method:process.argv[2],signal:AbortSignal.timeout(10000),headers:{\"Content-Type\":\"application/json\"},body:process.argv[3]}).then(async (response)=>{process.stdout.write(await response.text())}).catch(()=>process.exit(1))" "$1" "$2" "$3" 2>/dev/null || true; }
verify_jars() {
  /opt/stx/runtime/node/bin/node --input-type=module <<'NODE'
import { readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'

const sha256 = data => createHash('sha256').update(data).digest('hex')
for (const jar of ['stx-java-proxy-v2.jar', 'stx-java-proxy-v3.jar', 'stx-preview-sink.jar']) {
  const source = readFileSync(`packages/${jar}`)
  if (!source.length) throw new Error(`Empty packages/${jar}`)
  const expected = sha256(source)
  if (sha256(readFileSync(`/opt/stx/lib/${jar}`)) !== expected) throw new Error(`Installed ${jar} differs from bundle`)
  const response = await fetch(`http://127.0.0.1:18000/api/v1/agent/assets/${jar}`, {
    redirect: 'manual', signal: AbortSignal.timeout(15000)
  })
  if (response.status !== 200) throw new Error(`${jar} returned HTTP ${response.status}`)
  if (sha256(Buffer.from(await response.arrayBuffer())) !== expected) throw new Error(`Downloaded ${jar} differs from bundle`)
  console.log(`[smoke] ${jar} installed and served SHA-256 ${expected}`)
}
NODE
}
mkdir -p /work && cd /work
tar -xzf /bundle/b.tar.gz
cd stx-*-offline
echo "[smoke] glibc: $(ldd --version 2>&1 | head -n1)"
./install.sh -y --no-systemd --admin-password "S3cret-pw!" --frontend-port 18080 --http-port 18000 --grpc-port 18090 \
  --external-ip 10.1.2.3 \
  >/tmp/install1.log 2>&1; rc=$?
cat /tmp/install1.log
check "install.sh exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
check "numbered steps [1/7]..[7/7] logged" "grep -q \"\\[1/7\\]\" /tmp/install1.log && grep -q \"\\[7/7\\]\" /tmp/install1.log"
check "bundled node runs: $(/opt/stx/runtime/node/bin/node --version 2>&1)" "/opt/stx/runtime/node/bin/node --version"
check "summary shows URL with web port" "grep -q \"http://.*:18080\" /tmp/install1.log"
check "summary shows account admin" "grep -q \"登录账号 / user: .*admin\" /tmp/install1.log"
check "summary does not echo the custom password" "! grep -q \"S3cret-pw!\" /tmp/install1.log"
check "summary says password was changed" "grep -q \"已修改为你设置的密码\" /tmp/install1.log"
check "next steps mention 安装包管理 / 插件市场 / 主机管理 / 集群管理" "grep -q 安装包管理 /tmp/install1.log && grep -q 插件市场 /tmp/install1.log && grep -q 主机管理 /tmp/install1.log && grep -q 集群管理 /tmp/install1.log"
check "next steps mention JDK" "grep -q JDK /tmp/install1.log"
check "config app.addr :18000" "grep -q \"addr: \\\":18000\\\"\" /opt/stx/config.yaml || grep -q \"addr: :18000\" /opt/stx/config.yaml"
check "config grpc.port 18090" "grep -q \"port: 18090\" /opt/stx/config.yaml"
check "stx.env FRONTEND_PORT=18080" "grep -q FRONTEND_PORT=18080 /opt/stx/stx.env"
check "install.log copied" "[[ -s /opt/stx/logs/install.log ]]"
check "pre-flight result list printed" "grep -q \"安装前检查\" /tmp/install1.log && grep -q \"磁盘 / disk\" /tmp/install1.log"
check "external_url uses --external-ip" "grep -q \"external_url: \\\"http://10.1.2.3:18000\\\"\" /opt/stx/config.yaml"
check "console_url set" "grep -q \"console_url: \\\"http://10.1.2.3:18080\\\"\" /opt/stx/config.yaml"
check "summary URL uses external ip" "grep -q \"http://10.1.2.3:18080\" /tmp/install1.log"
check "stx.env has no legacy monitoring ports" "! grep -q STX_PROMETHEUS_PORT /opt/stx/stx.env"
check "summary shows built-in monitoring" "grep -q \"内置监控\" /tmp/install1.log"
check "GET /api/v1/health -> 200" "[[ \$(code http://127.0.0.1:18000/api/v1/health) == 200 ]]"
check "first install: JAR files and asset downloads match packages" verify_jars
c="$(code http://127.0.0.1:18080/)"
check "GET web / -> $c" "[[ $c =~ ^[23] ]]"
login="$(request http://127.0.0.1:18000/api/v1/auth/login POST "{\"username\":\"admin\",\"password\":\"S3cret-pw!\"}")"
echo "[smoke] login response: ${login:0:200}"
check "login with the new password succeeds" "grep -q \"\\\"username\\\":\\\"admin\\\"\" <<<\"\$login\""
bad="$(request http://127.0.0.1:18000/api/v1/auth/login POST "{\"username\":\"admin\",\"password\":\"admin123\"}")"
check "login with admin123 is rejected" "! grep -q \"\\\"username\\\":\\\"admin\\\"\" <<<\"\$bad\""
sleep 5
check "built-in monitoring storage created" "[[ -d /opt/stx/data/tsdb ]]"
./install.sh -y --no-systemd --install-dir /opt/stx-conflict --http-port 18000 --without-observability >/tmp/conflict.log 2>&1; rc=$?
check "non-interactive port conflict fails (rc=$rc)" "[[ $rc -ne 0 ]]"
check "conflict message names the port" "grep -q \"端口冲突\" /tmp/conflict.log && grep -q \"18000\" /tmp/conflict.log"
./install.sh -y --no-systemd --no-start --install-dir /opt/stx-mysql --without-observability --db-type mysql \
  --db-host 10.9.9.9 --db-port 3307 --db-user stx --db-password "p\"w\\x" --db-name stxdb >/tmp/mysql.log 2>&1; rc=$?
check "mysql config install exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
check "database.type mysql" "grep -q \"type: \\\"mysql\\\"\" /opt/stx-mysql/config.yaml || grep -q \"type: mysql\" /opt/stx-mysql/config.yaml"
check "database host/port/user/db written" "grep -q \"host: \\\"10.9.9.9\\\"\" /opt/stx-mysql/config.yaml && grep -q \"port: 3307\" /opt/stx-mysql/config.yaml && grep -q \"database: \\\"stxdb\\\"\" /opt/stx-mysql/config.yaml"
check "database password escaped" "grep -qF \"password: \\\"p\\\\\\\"w\\\\\\\\x\\\"\" /opt/stx-mysql/config.yaml"
grep -n "^database:" -A12 /opt/stx-mysql/config.yaml | grep -E "type|host|port|username|password|database:" | head -8
./install.sh -y --no-systemd >/tmp/install2.log 2>&1; rc=$?
tail -n 40 /tmp/install2.log
check "reinstall exit 0 (rc=$rc)" "[[ $rc -eq 0 ]]"
check "reinstall: JAR files and asset downloads match packages" verify_jars
check "reinstall keeps web port 18080" "grep -q \"http://.*:18080\" /tmp/install2.log"
check "reinstall keeps api port 18000" "grep -q \"api=18000\" /tmp/install2.log"
check "reinstall: admin password unchanged notice" "grep -q 沿用已有数据库中的密码 /tmp/install2.log"
check "reinstall: summary/log never contains the custom password" "! grep -qF \"S3cret-pw!\" /tmp/install2.log && ! grep -qF \"S3cret-pw!\" /opt/stx/logs/install.log"
check "first install log never contains the custom password" "! grep -qF \"S3cret-pw!\" /tmp/install1.log"
/opt/stx/bin/stop.sh >/dev/null 2>&1 || true
exit $fail
INNER
)"

$DOCKER run --rm --name "$name" --network=none -v "$bundle:/bundle/b.tar.gz:ro" "$image" bash -c "$inner"
