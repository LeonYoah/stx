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

: "${STX_DEFAULT_HTTP_PORT:=17800}"
: "${STX_DEFAULT_FRONTEND_PORT:=17880}"
: "${STX_DEFAULT_GRPC_PORT:=17890}"
: "${STX_PORT_PROBE_LIMIT:=20}"

stx_port_in_use() {
  local port="$1"
  if command -v ss >/dev/null 2>&1; then
    ss -lnt 2>/dev/null | awk '{print $4}' | grep -Eq "[:.]${port}$"
    return $?
  fi
  if command -v lsof >/dev/null 2>&1; then
    lsof -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1
    return $?
  fi
  (echo >/dev/tcp/127.0.0.1/"$port") >/dev/null 2>&1
}

stx_find_free_port() {
  local preferred="$1"
  local limit="${2:-$STX_PORT_PROBE_LIMIT}"
  local p
  for ((p = preferred; p <= preferred + limit; p++)); do
    if ! stx_port_in_use "$p"; then
      echo "$p"
      return 0
    fi
  done
  echo "[ERROR] no free port near $preferred (tried +$limit)" >&2
  return 1
}

stx_is_virtual_iface() {
  local ifname="${1:-}"
  ifname="${ifname%@*}"
  case "$ifname" in
    ""|lo|docker*|br-*|veth*|cni*|flannel*|cali*|kube*|virbr*|tun*|tap*|utun*|wg*|tailscale*)
      return 0
      ;;
  esac
  return 1
}

stx_is_usable_ipv4() {
  local ip="${1:-}"
  case "$ip" in
    ""|127.*|169.254.*|0.*)
      return 1
      ;;
  esac
  [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]
}

stx_list_host_ips() {
  local seen="" cand="" ifname="" default_iface="" ip_val="" route_line="" route_dev=""
  _stx_emit_ip() {
    local v="$1"
    stx_is_usable_ipv4 "$v" || return 0
    case " $seen " in
      *" $v "*) return 0 ;;
    esac
    seen="${seen:+$seen }$v"
    echo "$v"
  }

  if command -v ip >/dev/null 2>&1; then
    route_line="$(ip -4 route get 1.1.1.1 2>/dev/null || true)"
    if [[ -n "$route_line" ]]; then
      route_dev="$(awk '{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}' <<<"$route_line")"
      cand="$(awk '{for(i=1;i<=NF;i++) if($i=="src"){print $(i+1); exit}}' <<<"$route_line")"
      if [[ -n "$cand" ]] && ! stx_is_virtual_iface "$route_dev"; then
        _stx_emit_ip "$cand"
      fi
    fi

    default_iface="$(ip -4 route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}' || true)"
    if [[ -n "$default_iface" ]] && ! stx_is_virtual_iface "$default_iface"; then
      while read -r ip_val; do
        _stx_emit_ip "$ip_val"
      done < <(ip -4 -o addr show dev "$default_iface" scope global 2>/dev/null | awk '{sub(/\/.*/, "", $4); print $4}' || true)
    fi

    while read -r ifname ip_val; do
      stx_is_virtual_iface "$ifname" && continue
      _stx_emit_ip "$ip_val"
    done < <(ip -4 -o addr show scope global 2>/dev/null | awk '{sub(/\/.*/, "", $4); print $2, $4}' || true)
  fi

  if [[ -z "$seen" ]] && command -v hostname >/dev/null 2>&1; then
    for ip_val in $(hostname -I 2>/dev/null || true); do
      _stx_emit_ip "$ip_val"
    done
  fi
  unset -f _stx_emit_ip
}

stx_guess_host_ip() {
  local first=""
  first="$(stx_list_host_ips | head -n 1)"
  if [[ -n "$first" ]]; then
    echo "$first"
    return 0
  fi
  echo "127.0.0.1"
}

stx_yaml_set() {
  local file="$1"
  local key_path="$2"
  local value="$3"
  local tmp noeol=0 rc=0
  if [[ ! -f "$file" ]]; then
    echo "yaml file not found: $file" >&2
    return 1
  fi
  if [[ -s "$file" && -n "$(tail -c1 "$file")" ]]; then
    noeol=1
  fi
  tmp="$(mktemp "${TMPDIR:-/tmp}/stx-yaml.XXXXXX")"
  STX_YAML_KEY="$key_path" STX_YAML_VALUE="$value" awk -v noeol="$noeol" '
    BEGIN {
      depth_n = split(ENVIRON["STX_YAML_KEY"], keys, ".")
      value = ENVIRON["STX_YAML_VALUE"]
      depth = 1; indent = 0; done = 0; failed = 0
    }
    { lines[NR] = $0 }
    function spaces(n,   s) { s = ""; while (n-- > 0) s = s " "; return s }
    function is_digits(v) { return v != "" && v ~ /^[0-9]+$/ }
    function render(key,   q) {
      if (substr(value, 1, 1) == ":" || is_digits(value) || value == "true" || value == "false") {
        return spaces(indent) key ": " value
      }
      q = "\""
      if (substr(value, 1, 1) == "\"" || substr(value, 1, 1) == "\047") q = ""
      return spaces(indent) key ": " q value q
    }
    END {
      n = NR
      idx = 1
      for (depth = 1; depth <= depth_n && !failed && !done; depth++) {
        key = keys[depth]
        found = 0
        while (idx <= n) {
          line = lines[idx]
          if (line !~ /^[ \t\r\f\v]*$/ && line !~ /^[ \t\r\f\v]*#/) {
            match(line, /^ */); cur = RLENGTH
            if (cur < indent && depth > 1) break
            if (substr(line, 1, indent) == spaces(indent) && substr(line, indent + 1, length(key)) == key \
                && substr(line, indent + length(key) + 1) ~ /^[ \t\r\f\v]*:/) {
              found = 1
              if (depth == depth_n) {
                lines[idx] = render(key) (line ~ /\r$/ ? "\r" : "")
                done = 1
              } else {
                indent += 2
                idx++
              }
              break
            }
          }
          idx++
        }
        if (!found) failed = 1
      }
      if (!done) {
        printf "yaml key not found: %s\n", ENVIRON["STX_YAML_KEY"] > "/dev/stderr"
        exit 1
      }
      for (i = 1; i <= n; i++) {
        if (i == n && noeol) printf "%s", lines[i]
        else printf "%s\n", lines[i]
      }
    }
  ' "$file" >"$tmp" || rc=$?
  if [[ "$rc" -ne 0 ]]; then
    rm -f "$tmp"
    return "$rc"
  fi
  cat "$tmp" >"$file"
  rm -f "$tmp"
}

stx_configure_defaults() {
  local install_dir="$1"
  local http_port="$2"
  local grpc_port="$3"
  local frontend_port="$4"
  local config="$install_dir/config.yaml"
  local example="$install_dir/config.example.yaml"

  if [[ ! -f "$config" ]]; then
    if [[ -f "$example" ]]; then
      cp "$example" "$config"
    else
      echo "[ERROR] missing config.yaml and config.example.yaml under $install_dir" >&2
      return 1
    fi
  fi

  local host_ip="${STX_EXTERNAL_HOST:-}"
  [[ -z "$host_ip" ]] && host_ip="$(stx_guess_host_ip)"
  [[ -z "$host_ip" ]] && host_ip="127.0.0.1"

  stx_yaml_set "$config" "app.addr" ":${http_port}"
  stx_yaml_set "$config" "app.external_url" "http://${host_ip}:${http_port}"
  stx_yaml_set "$config" "grpc.port" "${grpc_port}"
  stx_set_console_url "$config" "http://${host_ip}:${frontend_port}"

  export FRONTEND_PORT="$frontend_port"
  export BACKEND_BASE_URL="http://127.0.0.1:${http_port}"
  export NEXT_PUBLIC_BACKEND_BASE_URL="$BACKEND_BASE_URL"
  export STX_HTTP_PORT="$http_port"
  export STX_GRPC_PORT="$grpc_port"
  export STX_FRONTEND_PORT="$frontend_port"
  export STX_EXTERNAL_URL="http://${host_ip}:${http_port}"
}

stx_install_systemd() {
  local install_dir="$1"
  STX_SYSTEMD_MODE=""
  if [[ "${STX_SKIP_SYSTEMD:-false}" == "true" ]]; then
    echo "[INFO] skip systemd (STX_SKIP_SYSTEMD=true)"
    return 0
  fi
  if ! command -v systemctl >/dev/null 2>&1; then
    echo "[WARN] systemctl not found; skip systemd"
    return 0
  fi

  local unit_path service_user_lines wanted_by use_user=0
  if [[ "$(id -u)" -eq 0 ]]; then
    if [[ ! -d /run/systemd/system ]]; then
      echo "[WARN] systemd is not running (no /run/systemd/system); skip systemd"
      return 0
    fi
    unit_path="/etc/systemd/system/stx.service"
    wanted_by="multi-user.target"
    local svc_user="${SERVICE_USER:-root}" svc_group
    svc_group="$(id -gn "$svc_user" 2>/dev/null || echo "$svc_user")"
    service_user_lines="User=${svc_user}
Group=${svc_group}"
  else
    use_user=1
    unit_path="${HOME}/.config/systemd/user/stx.service"
    wanted_by="default.target"
    service_user_lines=""
    mkdir -p "$(dirname "$unit_path")"
  fi

  local backend_base_url="${BACKEND_BASE_URL:-${NEXT_PUBLIC_BACKEND_BASE_URL:-http://127.0.0.1:17800}}"
  cat >"$unit_path" <<EOF
[Unit]
Description=STX Control Plane
Documentation=https://github.com/${STX_GITHUB_OWNER:-LeonYoah}/${STX_GITHUB_REPO:-stx}
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
${service_user_lines}
WorkingDirectory=${install_dir}
Environment=CONFIG_PATH=${install_dir}/config.yaml
EnvironmentFile=-${install_dir}/stx.env
Environment=FRONTEND_PORT=${STX_FRONTEND_PORT:-17880}
Environment=BACKEND_BASE_URL=${backend_base_url}
Environment=NEXT_PUBLIC_BACKEND_BASE_URL=${backend_base_url}
ExecStart=${install_dir}/bin/start.sh
ExecStop=${install_dir}/bin/stop.sh
TimeoutStartSec=120

[Install]
WantedBy=${wanted_by}
EOF

  if [[ "$use_user" -eq 1 ]]; then
    if ! systemctl --user daemon-reload; then
      echo "[WARN] systemctl --user unavailable (no user session?); unit written to $unit_path but not enabled"
      return 0
    fi
    [[ "${ENABLE_AUTOSTART:-true}" == "true" ]] && { systemctl --user enable stx.service >/dev/null 2>&1 || true; }
    STX_SYSTEMD_MODE="user"
    echo "[OK] systemd user unit: $unit_path"
    echo "     start: systemctl --user start stx"
    echo "     stop : systemctl --user stop stx"
  else
    if ! systemctl daemon-reload; then
      echo "[WARN] systemctl daemon-reload failed; unit written to $unit_path but not enabled"
      return 0
    fi
    if [[ "${ENABLE_AUTOSTART:-true}" == "true" ]]; then
      systemctl enable stx.service >/dev/null 2>&1 || true
    else
      systemctl disable stx.service >/dev/null 2>&1 || true
    fi
    STX_SYSTEMD_MODE="system"
    echo "[OK] systemd unit: $unit_path"
    echo "     start: systemctl start stx"
    echo "     stop : systemctl stop stx"
  fi
}

stx_probe_default_ports() {
  STX_HTTP_PORT="$(stx_find_free_port "$STX_DEFAULT_HTTP_PORT")"
  STX_FRONTEND_PORT="$(stx_find_free_port "$STX_DEFAULT_FRONTEND_PORT")"
  STX_GRPC_PORT="$(stx_find_free_port "$STX_DEFAULT_GRPC_PORT")"
  export STX_HTTP_PORT STX_FRONTEND_PORT STX_GRPC_PORT
  echo "[INFO] ports: http=$STX_HTTP_PORT frontend=$STX_FRONTEND_PORT grpc=$STX_GRPC_PORT"
}

stx_yaml_get() {
  local file="$1" key_path="$2"
  [[ -f "$file" ]] || return 0
  STX_YAML_KEY="$key_path" awk '
    BEGIN { n = split(ENVIRON["STX_YAML_KEY"], keys, "."); depth = 1; indent = 0 }
    function spaces(k,   s) { s = ""; while (k-- > 0) s = s " "; return s }
    /^[ \t]*$/ || /^[ \t]*#/ { next }
    {
      match($0, /^ */); cur = RLENGTH
      if (depth > 1 && cur < indent) exit
      key = keys[depth]
      if (substr($0, 1, indent) == spaces(indent) && substr($0, indent + 1, length(key) + 1) == key ":") {
        if (depth == n) {
          v = substr($0, indent + length(key) + 2)
          sub(/^[ \t]+/, "", v)
          if (ENVIRON["STX_YAML_RAW"] == "1") { sub(/[ \t\r]+$/, "", v); print v; exit }
          if (v ~ /^"/) {
            out = ""; i = 2
            while (i <= length(v)) {
              c = substr(v, i, 1)
              if (c == "\\" && i < length(v)) { out = out substr(v, i + 1, 1); i += 2; continue }
              if (c == "\"") break
              out = out c; i++
            }
            v = out
          }
          else if (v ~ /^\047/) { v = substr(v, 2); sub(/\047.*$/, "", v) }
          else { sub(/[ \t]+#.*$/, "", v); sub(/[ \t\r]+$/, "", v) }
          print v
          exit
        }
        depth++; indent += 2
      }
    }
  ' "$file"
}

stx_stop_existing_install() {
  local dir="$1"
  if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]] \
    && systemctl is-active --quiet stx.service 2>/dev/null; then
    stx_info "停止已在运行的 stx.service / stopping the running stx.service"
    systemctl stop stx.service >/dev/null 2>&1 || true
  fi
  if [[ -x "$dir/bin/stop.sh" ]] && compgen -G "$dir/run/*.pid" >/dev/null; then
    stx_info "停止已在运行的 STX 进程 / stopping running STX processes"
    (cd "$dir" && ./bin/stop.sh >/dev/null 2>&1) || true
  fi
}

stx_admin_db_kind() {
  local dir="$1" cfg="${2:-}" dbtype path
  [[ -n "$cfg" && -f "$cfg" ]] || cfg="$dir/config.example.yaml"
  dbtype="$(stx_yaml_get "$cfg" database.type)"
  case "${STX_DB_TYPE_OVERRIDE:-${dbtype:-sqlite}}" in
    sqlite)
      path="$(stx_yaml_get "$cfg" database.sqlite_path)"
      path="${path:-./data/stx.db}"
      [[ "$path" != /* ]] && path="$dir/${path#./}"
      if [[ -s "$path" ]]; then echo existing; else echo new; fi
      ;;
    *) echo external ;;
  esac
}

stx_existing_admin_db() {
  [[ "$(stx_admin_db_kind "$@")" == existing ]]
}

stx_yaml_get_raw() { STX_YAML_RAW=1 stx_yaml_get "$@"; }

stx_yaml_quote() {
  local value="$1"
  value="${value//\\/\\\\}"
  value="${value//\"/\\\"}"
  printf '"%s"' "$value"
}

stx_generate_session_secret() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 32 2>/dev/null && return 0
  fi
  head -c 32 /dev/urandom 2>/dev/null | od -An -tx1 | tr -d ' \n'
}

stx_randomize_session_secret() {
  local file="$1" current secret
  current="$(stx_yaml_get "$file" app.session_secret 2>/dev/null)"
  if [[ -n "$current" && "$current" != "123456" ]]; then
    return 0
  fi
  secret="$(stx_generate_session_secret)"
  if [[ ! "$secret" =~ ^[0-9a-f]{64}$ ]]; then
    return 1
  fi
  stx_yaml_set "$file" "app.session_secret" "$(stx_yaml_quote "$secret")"
}

stx_prepare_session_secret() {
  local file="$1" previous="${2:-}"
  if [[ -n "$previous" ]]; then
    stx_yaml_set "$file" "app.session_secret" "$(stx_yaml_quote "$previous")"
    return 0
  fi
  stx_randomize_session_secret "$file"
}

stx_admin_login_ok() {
  local port="$1" user="$2" pw="$3" body esc_u esc_p
  esc_u="${user//\\/\\\\}"; esc_u="${esc_u//\"/\\\"}"
  esc_p="${pw//\\/\\\\}"; esc_p="${esc_p//\"/\\\"}"
  body="$(printf '{"username":"%s","password":"%s"}' "$esc_u" "$esc_p" \
    | curl -s -m 10 -H "Content-Type: application/json" --data-binary @- \
      "http://127.0.0.1:${port}/api/v1/auth/login" 2>/dev/null || true)"
  grep -q "\"username\":\"${esc_u}\"" <<<"$body"
}

stx_port_valid_free() {
  local port="$1" taken="${2:-}" t
  [[ "$port" =~ ^[0-9]+$ ]] && (( port >= 1 && port <= 65535 )) || { echo "端口必须是 1-65535 的数字 / invalid port: $port"; return 1; }
  for t in $taken; do
    [[ "$t" == "$port" ]] && { echo "端口 $port 已分配给其他服务 / already used by another STX service"; return 1; }
  done
  if stx_port_in_use "$port"; then
    echo "端口 $port 已被占用 / port $port is in use"
    return 1
  fi
}

stx_load_install_defaults() {
  local dir="$1" cfg="${2:-}" v
  STX_PREV_HTTP_PORT="$STX_DEFAULT_HTTP_PORT"; STX_PREV_GRPC_PORT="$STX_DEFAULT_GRPC_PORT"
  STX_PREV_FRONTEND_PORT="$STX_DEFAULT_FRONTEND_PORT"
  STX_PREV_EXTERNAL_IP=""
  if [[ -n "$cfg" && -f "$cfg" ]]; then
    v="$(stx_yaml_get "$cfg" app.addr)"; v="${v##*:}"; [[ "$v" =~ ^[0-9]+$ ]] && STX_PREV_HTTP_PORT="$v"
    v="$(stx_yaml_get "$cfg" grpc.port)"; [[ "$v" =~ ^[0-9]+$ ]] && STX_PREV_GRPC_PORT="$v"
    v="$(stx_yaml_get "$cfg" app.external_url)"; v="${v#*://}"; v="${v%%/*}"; v="${v%:*}"
    [[ -n "$v" && "$v" != "your-server-ip" ]] && STX_PREV_EXTERNAL_IP="$v"
  fi
  if [[ -f "$dir/stx.env" ]]; then
    v="$(sed -n 's/^FRONTEND_PORT=//p' "$dir/stx.env" | head -n1)"; [[ "$v" =~ ^[0-9]+$ ]] && STX_PREV_FRONTEND_PORT="$v"
  fi
  STX_PREV_PORTS="$STX_PREV_HTTP_PORT $STX_PREV_GRPC_PORT $STX_PREV_FRONTEND_PORT"
}

stx_install_running() {
  local dir="$1" f pid
  if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]] \
    && systemctl is-active --quiet stx.service 2>/dev/null; then
    return 0
  fi
  for f in "$dir/run/backend.pid" "$dir/run/frontend.pid"; do
    [[ -f "$f" ]] || continue
    pid="$(cat "$f" 2>/dev/null || true)"
    [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null && return 0
  done
  return 1
}

stx_ask_port_forced() {
  local label="$1" cur="$2" taken="$3" p suggest="" ans msg
  for ((p = cur + 1; p <= cur + STX_PORT_PROBE_LIMIT; p++)); do
    if stx_port_valid_free "$p" "$taken" >/dev/null; then suggest="$p"; break; fi
  done
  while true; do
    ans="$(stx_prompt "${label}：${cur} 不可用，请输入新端口 [默认 ${suggest:-无}]:" "$suggest")"
    if [[ -n "$ans" ]] && msg="$(stx_port_valid_free "$ans" "$taken")"; then
      echo "$ans"
      return 0
    fi
    if ! stx_is_interactive; then
      stx_err "${label}：端口 ${cur} 被占用，且无法交互输入新端口 / port ${cur} is in use and no terminal input is available"
      return 1
    fi
    echo "    ${msg:-请输入端口}" >/dev/tty
  done
}

stx_ask_port_confirm() {
  local label="$1" cur="$2" taken="$3" own_ports="${5:-}" ans msg
  while true; do
    ans="$(stx_prompt "${label} [默认 ${cur}]:" "$cur")"
    if [[ "$ans" == "$cur" ]]; then
      echo "$cur"
      return 0
    fi
    if [[ " $own_ports " == *" $ans "* && " $taken " != *" $ans "* && "$ans" =~ ^[0-9]+$ ]]; then
      echo "$ans"
      return 0
    fi
    if msg="$(stx_port_valid_free "$ans" "$taken")"; then
      echo "$ans"
      return 0
    fi
    if ! stx_is_interactive; then
      echo "$cur"
      return 0
    fi
    echo "    $msg" >/dev/tty
  done
}

stx_tcp_reachable() {
  local host="$1" port="$2"
  if command -v timeout >/dev/null 2>&1; then
    timeout 3 bash -c "echo >/dev/tcp/${host}/${port}" >/dev/null 2>&1
  else
    (echo >"/dev/tcp/${host}/${port}") >/dev/null 2>&1
  fi
}

stx_parse_db_type() {
  local v
  v="$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')"
  case "$v" in
    1|sqlite|sqlite3) echo sqlite ;;
    2|mysql) echo mysql ;;
    3|postgres|postgresql|pg|pgsql) echo postgres ;;
    *) return 1 ;;
  esac
}

stx_db_create_hint() {
  local type="$1" name="$2" user="${3:-}"
  case "$type" in
    mysql) echo "CREATE DATABASE ${name} DEFAULT CHARACTER SET utf8mb4;" ;;
    postgres)
      if [[ -z "$user" || "$user" == postgres ]]; then
        echo "CREATE DATABASE ${name};"
      else
        echo "CREATE DATABASE ${name} OWNER ${user};（用 postgres 超级用户执行，如 sudo -u postgres psql -c 'CREATE DATABASE ${name} OWNER ${user};'）"
      fi ;;
    *) echo "" ;;
  esac
}

stx_set_database() {
  local file="$1" type="$2" host="$3" port="$4" user="$5" pw="$6" name="$7"
  stx_yaml_set "$file" "database.type" "$type"
  [[ "$type" == "sqlite" ]] && return 0
  stx_yaml_set "$file" "database.host" "$(stx_yaml_quote "$host")"
  stx_yaml_set "$file" "database.port" "$port"
  stx_yaml_set "$file" "database.username" "$(stx_yaml_quote "$user")"
  stx_yaml_set "$file" "database.password" "$(stx_yaml_quote "$pw")"
  stx_yaml_set "$file" "database.database" "$(stx_yaml_quote "$name")"
}

stx_set_console_url() {
  local file="$1" url="$2"
  if stx_yaml_set "$file" "app.console_url" "$url" 2>/dev/null; then
    return 0
  fi
  if grep -qE '^  # console_url:' "$file"; then
    sed -i.bak -E "s|^  # console_url:.*$|  console_url: \"${url}\"|" "$file" && rm -f "${file}.bak"
  fi
}

stx_ask_admin_password() {
  local user="$1" keep_label="$2" p1 p2 tries=0
  while (( tries < 3 )); do
    p1="$(stx_prompt_secret "管理员 ${user} 的初始密码 [${keep_label}]:")"
    if [[ -z "$p1" ]] || ! stx_is_interactive; then
      return 0
    fi
    if (( ${#p1} < 6 )); then
      echo "    密码至少 6 位 / at least 6 characters" >/dev/tty
    elif [[ "$p1" =~ [[:space:]] ]]; then
      echo "    密码不能包含空白字符 / no whitespace" >/dev/tty
    else
      p2="$(stx_prompt_secret "再次输入确认 / confirm:")"
      if ! stx_is_interactive; then
        stx_warn "终端已关闭，保持原密码 / terminal closed, keeping the current password"
        return 0
      fi
      if [[ "$p1" == "$p2" ]]; then
        printf '%s' "$p1"
        return 0
      fi
      echo "    两次输入不一致 / passwords do not match" >/dev/tty
    fi
    tries=$((tries + 1))
  done
  stx_warn "多次输入无效，保持原密码 / keeping the current password"
}

stx_set_admin_password() {
  local file="$1" pw="$2" esc
  if [[ "$pw" == *$'\n'* ]]; then
    stx_err "admin password must not contain newlines"
    return 1
  fi
  esc="${pw//\\/\\\\}"
  esc="${esc//\"/\\\"}"
  stx_yaml_set "$file" "auth.default_admin_password" "\"${esc}\""
}

stx_write_env_file() {
  local dir="$1"
  cat >"$dir/stx.env" <<EOF
FRONTEND_PORT=${STX_FRONTEND_PORT:-17880}
BACKEND_BASE_URL=http://127.0.0.1:${STX_HTTP_PORT:-17800}
NEXT_PUBLIC_BACKEND_BASE_URL=http://127.0.0.1:${STX_HTTP_PORT:-17800}
STX_HTTP_PORT=${STX_HTTP_PORT:-17800}
STX_GRPC_PORT=${STX_GRPC_PORT:-17890}
EOF
}

stx_http_code() {
  local url="$1" hostport
  if command -v curl >/dev/null 2>&1; then
    curl -s -o /dev/null -m 3 -w '%{http_code}' "$url" 2>/dev/null || true
    return 0
  fi
  hostport="${url#http://}"; hostport="${hostport%%/*}"
  if (echo >"/dev/tcp/${hostport%%:*}/${hostport##*:}") >/dev/null 2>&1; then echo 200; else echo 000; fi
}

stx_wait_ready() {
  local http="$1" fe="$2" dir="$3" limit="${STX_READY_TIMEOUT:-120}" waited=0 api="" web="" code
  stx_info "等待服务就绪（最多 ${limit}s）/ waiting for services"
  while (( waited < limit )); do
    if [[ -z "$api" ]]; then
      code="$(stx_http_code "http://127.0.0.1:${http}/api/v1/health")"
      [[ "$code" == 200 ]] && { api=ok; stx_info "✔ 后端 API 就绪 http://127.0.0.1:${http}/api/v1/health (${waited}s)"; }
    fi
    if [[ -z "$web" ]]; then
      code="$(stx_http_code "http://127.0.0.1:${fe}/")"
      [[ "$code" =~ ^[23] ]] && { web=ok; stx_info "✔ Web 控制台就绪 http://127.0.0.1:${fe}/ (${waited}s)"; }
    fi
    [[ -n "$api" && -n "$web" ]] && return 0
    sleep 3
    waited=$((waited + 3))
    (( waited % 15 == 0 )) && stx_info "… 已等待 ${waited}s"
  done
  [[ -z "$api" ]] && stx_err "后端 API 在 ${limit}s 内未就绪，查看日志：$dir/logs/backend.log"
  [[ -z "$web" ]] && stx_err "Web 控制台在 ${limit}s 内未就绪，查看日志：$dir/logs/frontend.log"
  if [[ -z "$api" && -f "$dir/logs/backend.log" ]]; then
    echo "  ---- backend.log (last 20 lines) ----" >&2
    tail -n 20 "$dir/logs/backend.log" >&2 || true
  fi
  return 1
}

stx_print_summary() {
  local dir="$1" user="$2" state="$3" defpw="$4" started="${5:-true}" ip pw_line svc_start svc_stop svc_restart svc_status obs_line=""
  ip="${STX_EXTERNAL_HOST:-$(stx_guess_host_ip)}"
  [[ -z "$ip" ]] && ip="127.0.0.1"
  if [[ "$(stx_yaml_get "$dir/config.yaml" observability.enabled 2>/dev/null)" != "false" ]]; then
    obs_line="  内置监控       : 已开启，数据在 $dir/data/tsdb（默认按容量保留：最多磁盘的 20%、不超过 30GiB，可在 config.yaml 的 observability.storage 调整）"
  else
    obs_line="  内置监控       : 未开启（config.yaml 中 observability.enabled: true 后重启即可开启）"
  fi
  case "$state" in
    changed) pw_line="（安装时已修改为你设置的密码，出于安全不在此显示）" ;;
    existing) pw_line="（沿用已有数据库中的密码，本次安装未修改）" ;;
    pending) pw_line="（已写入你设置的密码：外部数据库中还没有管理员时首次启动生效，否则沿用原密码）" ;;
    unknown)
      if [[ -n "$defpw" ]]; then
        pw_line="（外部数据库：沿用库中已有密码；全新的库使用默认密码 ${defpw}）"
      else
        pw_line="（外部数据库：沿用库中已有密码；全新的库使用原配置中的密码，出于安全不在此显示）"
      fi ;;
    kept) pw_line="（沿用原配置中的密码，出于安全不在此显示）" ;;
    *)
      if [[ -n "$defpw" ]]; then
        pw_line="${defpw}   ← 默认密码，请登录后尽快修改"
      else
        pw_line="（沿用原配置中的密码，出于安全不在此显示）"
      fi ;;
  esac
  svc_start="$dir/bin/start.sh"; svc_stop="$dir/bin/stop.sh"
  svc_restart="$dir/bin/stop.sh && $dir/bin/start.sh"; svc_status="$dir/bin/status.sh"
  case "${STX_SYSTEMD_MODE:-}" in
    system) svc_start="systemctl start stx"; svc_stop="systemctl stop stx"; svc_restart="systemctl restart stx"
      svc_status="systemctl status stx   或 / or  $dir/bin/status.sh" ;;
    user) svc_start="systemctl --user start stx"; svc_stop="systemctl --user stop stx"
      svc_restart="systemctl --user restart stx"; svc_status="systemctl --user status stx   或 / or  $dir/bin/status.sh" ;;
  esac
  cat <<EOF

${STX_C_GREEN}${STX_C_BOLD}==================== STX 安装完成 / installed ====================${STX_C_RESET}
  访问地址 / URL : ${STX_C_BOLD}http://${ip}:${STX_FRONTEND_PORT:-17880}${STX_C_RESET}$([[ "$started" == "true" ]] || echo "   （未启动，请先执行：$svc_start）")
  登录账号 / user: ${STX_C_BOLD}${user}${STX_C_RESET}
  登录密码 / pass: ${pw_line}
  后端 API       : http://${ip}:${STX_HTTP_PORT:-17800}    Agent gRPC 端口: ${STX_GRPC_PORT:-17890}（Agent 回连 ${ip}）
  数据库         : ${STX_SUMMARY_DB:-SQLite}
${obs_line:+${obs_line}
}  安装目录       : $dir
  配置文件       : $dir/config.yaml   （修改后重启生效）
  日志           : $dir/logs/backend.log  $dir/logs/frontend.log  $dir/logs/install.log
  启动 / start   : $svc_start
  停止 / stop    : $svc_stop
  重启 / restart : $svc_restart
  状态 / status  : $svc_status
  无法访问时请放行端口，例如：firewall-cmd --permanent --add-port=${STX_FRONTEND_PORT:-17880}/tcp --add-port=${STX_HTTP_PORT:-17800}/tcp --add-port=${STX_GRPC_PORT:-17890}/tcp && firewall-cmd --reload

${STX_C_BOLD}后续步骤 / next steps${STX_C_RESET}（浏览器打开上面的访问地址并登录）
  A. 还没有 SeaTunnel 集群：
     1) 安装包与插件 → 安装包管理：下载需要的 SeaTunnel 版本（离线环境可上传 apache-seatunnel-<版本>-bin.tar.gz）
     2) 安装包与插件 → 插件市场：下载需要的连接器
     3) 主机与集群 → 主机管理：添加给 SeaTunnel 集群安排的机器，并按页面提示安装 Agent
     4) 主机与集群 → 集群管理：创建集群（选择版本、主机与插件，一键安装部署）
  B. 已有 SeaTunnel 集群：跳过 1、2 步
     1) 主机与集群 → 主机管理：添加集群所在的机器并安装 Agent
     2) 在主机列表中点击「自动发现」，扫描该机器上运行中的 SeaTunnel 节点并导入为集群，之后在 集群管理 中统一管理
  注意：SeaTunnel 节点需要预先安装 JDK（STX 不负责安装 JDK），版本以所选 SeaTunnel 版本的要求为准（2.3.x 常用 JDK 8/11）。
EOF
}
