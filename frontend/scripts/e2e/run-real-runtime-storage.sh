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
FRONTEND_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
ROOT_DIR="$(cd "${FRONTEND_DIR}/.." && pwd)"

HDFS_HA_SCRIPT="${ROOT_DIR}/scripts/e2e/hdfs-ha/hdfs-ha.sh"
HDFS_HA_PROJECT="${E2E_HDFS_HA_PROJECT:-stx-e2e-runtime-storage-hdfs-ha}"
HDFS_HA_STATE_DIR="${E2E_HDFS_HA_STATE_DIR:-${ROOT_DIR}/tmp/e2e/${HDFS_HA_PROJECT}}"
HDFS_HA_LOG_EXPORT_DIR="${FRONTEND_DIR}/test-results/hdfs-ha-logs"

export E2E_HDFS_HA_PROJECT="${HDFS_HA_PROJECT}"
export E2E_HDFS_HA_STATE_DIR="${HDFS_HA_STATE_DIR}"
export E2E_REAL_PLAYWRIGHT_SPEC="${E2E_REAL_PLAYWRIGHT_SPEC:-e2e/runtime-storage-real.spec.ts}"

JAVA_PROXY_EPOCH="${STX_JAVA_PROXY_DEFAULT_VERSION:-v2}"
JAVA_PROXY_JAR="${ROOT_DIR}/lib/stx-java-proxy-${JAVA_PROXY_EPOCH}.jar"
if [[ -f "${JAVA_PROXY_JAR}" ]]; then
  if [[ "${E2E_FORCE_REBUILD_JAVA_PROXY:-}" == "1" ]] || \
     [[ -n "$(find "${ROOT_DIR}/tools/stx-java-proxy/src/main" "${ROOT_DIR}/tools/stx-java-proxy/pom.xml" -type f -newer "${JAVA_PROXY_JAR}" 2>/dev/null | head -n 1)" ]]; then
    echo "[runtime-storage-real] stx-java-proxy sources changed; removing stale jar for rebuild"
    rm -f "${JAVA_PROXY_JAR}"
  fi
fi

mysql_id=""
cleanup_hdfs_ha() {
  if [[ -n "${mysql_id}" ]]; then
    docker stop -t 10 "${mysql_id}" >/dev/null 2>&1 || true
  fi
  mkdir -p "${HDFS_HA_LOG_EXPORT_DIR}" || true
  bash "${HDFS_HA_SCRIPT}" logs "${HDFS_HA_LOG_EXPORT_DIR}" >/dev/null 2>&1 || true
  local diag_dir="${FRONTEND_DIR}/test-results/runtime-diagnostics"
  local latest_tmp
  latest_tmp="$(ls -td "${ROOT_DIR}"/tmp/e2e/installer-real.* 2>/dev/null | head -n 1 || true)"
  if [[ -n "${latest_tmp}" && -d "${latest_tmp}" ]]; then
    mkdir -p "${diag_dir}" || true
    cp -f "${latest_tmp}"/logs/*.log "${diag_dir}/" 2>/dev/null || true
    find "${latest_tmp}/install" -maxdepth 3 -type f \( -name 'seatunnel-engine-server.log' -o -name 'seatunnel.yaml' -o -name 'hazelcast.yaml' \) -exec cp -f {} "${diag_dir}/" \; 2>/dev/null || true
  fi
  bash "${HDFS_HA_SCRIPT}" stop >/dev/null 2>&1 || true
}
trap cleanup_hdfs_ha EXIT

echo "[runtime-storage-real] starting Hadoop HDFS HA stack (${HDFS_HA_PROJECT})..."
bash "${HDFS_HA_SCRIPT}" start

set -a
# shellcheck disable=SC1091
source "${HDFS_HA_STATE_DIR}/hdfs-ha.env"
set +a

echo "[runtime-storage-real] HDFS HA ready: hdfs://${E2E_HDFS_HA_NAMESERVICE} (${E2E_HDFS_HA_NAMENODES} -> ${E2E_HDFS_HA_RPC_1}, ${E2E_HDFS_HA_RPC_2})"
version="${E2E_INSTALLER_REAL_VERSION:-2.3.13}"
E2E_STORAGE_PLUGINS="$(mktemp -d "${HDFS_HA_STATE_DIR}/cdc.XXXXXX")"
export E2E_STORAGE_PLUGINS
preload_jar() {
  local artifact="$1" entry="$2" mirror dest
  dest="${E2E_STORAGE_PLUGINS}/${artifact##*/}"
  for mirror in https://repo.maven.apache.org/maven2 https://maven-central.storage-download.googleapis.com/maven2; do
    if curl -fsSL --retry 2 --max-time 120 "${mirror}/${artifact}" -o "${dest}" &&
       python3 - "${dest}" "${entry}" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as jar:
    data = jar.read(sys.argv[2])
    if data[:4] != bytes.fromhex('cafebabe') or int.from_bytes(data[6:8], 'big') > 52 or jar.testzip():
        raise SystemExit('Invalid or incompatible JDK 8 plugin: ' + sys.argv[1])
PY
    then
      return 0
    fi
  done
  echo "[runtime-storage-real] missing JDK 8 plugin: ${artifact}" >&2
  return 1
}
preload_jar "org/apache/seatunnel/connector-cdc-mysql/${version}/connector-cdc-mysql-${version}.jar" org/apache/seatunnel/connectors/seatunnel/cdc/mysql/source/MySqlIncrementalSource.class
preload_jar "org/apache/seatunnel/connector-jdbc/${version}/connector-jdbc-${version}.jar" org/apache/seatunnel/connectors/seatunnel/jdbc/source/JdbcSource.class
preload_jar com/mysql/mysql-connector-j/8.0.33/mysql-connector-j-8.0.33.jar com/mysql/cj/jdbc/Driver.class

MYSQL_ROOT_PASSWORD="$(openssl rand -hex 20)"
E2E_STORAGE_MYSQL_PASSWORD="$(openssl rand -hex 20)"
export MYSQL_ROOT_PASSWORD E2E_STORAGE_MYSQL_PASSWORD
mysql_id="$(docker run -d --rm -p 127.0.0.1::3306 -e MYSQL_ROOT_PASSWORD mysql:8.0.39 \
  --server-id=32001 --log-bin=binlog --binlog-format=ROW --binlog-row-image=FULL --innodb-buffer-pool-size=64M)"
E2E_STORAGE_MYSQL_PORT="$(docker port "${mysql_id}" 3306/tcp | awk -F: 'NR==1{print $NF}')"
[[ "${E2E_STORAGE_MYSQL_PORT}" =~ ^[1-9][0-9]*$ ]]
export E2E_STORAGE_MYSQL_PORT
mysql_root() {
  docker exec -i "${mysql_id}" sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --protocol=TCP -h127.0.0.1 -uroot -BN'
}
for _ in {1..90}; do
  if mysql_root <<< 'SELECT 1' >/dev/null 2>&1; then break; fi
  sleep 1
done
mysql_root <<SQL
CREATE DATABASE stx_ck;
CREATE TABLE stx_ck.orders (order_id BIGINT NOT NULL PRIMARY KEY, label VARCHAR(36) NOT NULL);
CREATE TABLE stx_ck.items (item_id INT NOT NULL PRIMARY KEY, order_ref BIGINT NULL);
CREATE USER 'stx_reader'@'%' IDENTIFIED WITH mysql_native_password BY '${E2E_STORAGE_MYSQL_PASSWORD}';
GRANT SELECT, SHOW VIEW, LOCK TABLES ON stx_ck.* TO 'stx_reader'@'%';
GRANT REPLICATION CLIENT, REPLICATION SLAVE, RELOAD, SHOW DATABASES ON *.* TO 'stx_reader'@'%';
SQL
[[ "$(mysql_root <<< "SELECT CONCAT(@@log_bin,':',@@binlog_format,':',@@binlog_row_image)")" == '1:ROW:FULL' ]]
unset MYSQL_ROOT_PASSWORD
echo "[runtime-storage-real] MySQL CDC and offline plugins ready"
bash "${SCRIPT_DIR}/run-real-installer.sh"
