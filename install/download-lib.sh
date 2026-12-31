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

# shellcheck shell=bash

: "${STX_GITHUB_OWNER:=LeonYoah}"
: "${STX_GITHUB_REPO:=stx}"
: "${STX_DOWNLOAD_CONNECT_TIMEOUT:=3}"
: "${STX_DOWNLOAD_MAX_TIME:=5}"

STX_GH_PROXY_DEFAULT_NODES=(
  "https://gh-proxy.org"
  "https://v4.gh-proxy.org"
  "https://v6.gh-proxy.org"
  "https://cdn.gh-proxy.org"
  "https://axisnow.gh-proxy.org"
)

stx_detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *)
      echo "unsupported arch: $(uname -m)" >&2
      return 1
      ;;
  esac
}

stx_detect_glibc_version() {
  if command -v ldd >/dev/null 2>&1; then
    ldd --version 2>&1 | head -n1 | sed -n 's/.* \([0-9][0-9]*\.[0-9][0-9]*\).*/\1/p'
    return 0
  fi
  echo ""
}

stx_recommend_node_variant() {
  local arch="${1:-}" ver
  if [[ "$arch" == "arm64" ]]; then
    echo "official"
    return 0
  fi
  ver="$(stx_detect_glibc_version)"
  if [[ -z "$ver" ]]; then
    echo "official"
    return 0
  fi
  local major minor
  major="${ver%%.*}"
  minor="${ver#*.}"
  minor="${minor%%.*}"
  if [[ "$major" -lt 2 ]] || { [[ "$major" -eq 2 ]] && [[ "${minor:-0}" -lt 27 ]]; }; then
    echo "glibc217"
  else
    echo "official"
  fi
}

stx_detect_download_region() {
  if [[ -n "${STX_DOWNLOAD_REGION:-}" ]]; then
    echo "$STX_DOWNLOAD_REGION"
    return 0
  fi

  if ! curl -fsI --connect-timeout "$STX_DOWNLOAD_CONNECT_TIMEOUT" --max-time "$STX_DOWNLOAD_MAX_TIME" \
    "https://github.com/" >/dev/null 2>&1; then
    echo "cn"
    return 0
  fi

  local tz=""
  if command -v timedatectl >/dev/null 2>&1; then
    tz="$(timedatectl show -p Timezone --value 2>/dev/null || true)"
  fi
  if [[ -z "$tz" && -L /etc/localtime ]]; then
    tz="$(readlink /etc/localtime 2>/dev/null | sed 's|.*/zoneinfo/||')"
  fi
  case "${tz:-}" in
    Asia/Shanghai|Asia/Chongqing|Asia/Harbin|Asia/Urumqi|Asia/Hong_Kong|Asia/Taipei|PRC)
      echo "cn"
      return 0
      ;;
  esac
  case "${LANG:-}${LC_ALL:-}" in
    *zh_CN*|*zh_Hans*)
      echo "cn"
      return 0
      ;;
  esac
  echo "global"
}

stx_build_github_release_url() {
  local tag="$1"
  local asset="$2"
  local prefix="${3:-}"
  local raw
  if [[ "$tag" == "latest" ]]; then
    raw="https://github.com/${STX_GITHUB_OWNER}/${STX_GITHUB_REPO}/releases/latest/download/${asset}"
  else
    raw="https://github.com/${STX_GITHUB_OWNER}/${STX_GITHUB_REPO}/releases/download/${tag}/${asset}"
  fi
  if [[ -n "$prefix" ]]; then
    prefix="${prefix%/}"
    echo "${prefix}/${raw}"
  else
    echo "$raw"
  fi
}

stx_gh_proxy_nodes() {
  if [[ -n "${STX_GH_PROXY_NODES:-}" ]]; then
    local IFS=','
    # shellcheck disable=SC2206
    local nodes=($STX_GH_PROXY_NODES)
    printf '%s\n' "${nodes[@]}"
    return 0
  fi
  printf '%s\n' "${STX_GH_PROXY_DEFAULT_NODES[@]}"
}

stx_now_ms() {
  local ms
  ms="$(date +%s%3N 2>/dev/null || true)"
  if [[ "$ms" =~ ^[0-9]{13,}$ ]]; then
    echo "$ms"
  else
    echo "$(( $(date +%s) * 1000 ))"
  fi
}

stx_json_tag_name() {
  tr -d '\r\n' | grep -o '"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"' | head -n1 \
    | sed 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)"/\1/'
}

stx_node_version_ok() {
  local v="${1#v}" major minor
  major="${v%%.*}"
  if [[ "$v" == *.* ]]; then
    minor="${v#*.}"
    minor="${minor%%.*}"
  else
    minor=0
  fi
  [[ "$major" =~ ^[0-9]+$ ]] || return 1
  [[ "$minor" =~ ^[0-9]+$ ]] || minor=0
  if (( major > 18 )) || { (( major == 18 )) && (( minor >= 18 )); }; then
    return 0
  fi
  return 1
}

stx_probe_system_node() {
  STX_SYSTEM_NODE="$(command -v node 2>/dev/null || true)"
  STX_SYSTEM_NODE_VER=""
  [[ -n "$STX_SYSTEM_NODE" ]] && STX_SYSTEM_NODE_VER="$("$STX_SYSTEM_NODE" -v 2>/dev/null || true)"
  [[ -n "$STX_SYSTEM_NODE" ]] && stx_node_version_ok "$STX_SYSTEM_NODE_VER"
}

stx_system_node_error() {
  local context="$1" line
  shift
  echo "[ERROR] ${context}, and no usable system Node (need >= 18.18, found: ${STX_SYSTEM_NODE_VER:-none})" >&2
  for line in "$@"; do
    echo "        $line" >&2
  done
}

stx_node_package_missing_error() {
  local variant="$1" arch="$2" tag="$3" hint="$4"
  echo "[ERROR] node package node-{22,18}-${variant}-linux-${arch}.tar.gz not found on deps tag=${tag}" >&2
  if [[ "$variant" != "official" ]]; then
    echo "        variant '${variant}' may not exist for ${arch} (glibc217 is amd64-only); retry with --node-variant official" >&2
  fi
  echo "        or check --deps-tag/--arch; ${hint}" >&2
}

stx_require_cmds() {
  local missing=() c
  for c in "$@"; do
    command -v "$c" >/dev/null 2>&1 || missing+=("$c")
  done
  if [[ ${#missing[@]} -gt 0 ]]; then
    echo "[ERROR] missing required command(s): ${missing[*]}" >&2
    echo "        please install them first, e.g. apt-get install -y ${missing[*]}  /  yum install -y ${missing[*]}" >&2
    return 1
  fi
}

stx_select_mirror_prefix() {
  local region="$1"
  STX_SELECTED_MIRROR_PREFIX=""

  if [[ -n "${STX_DOWNLOAD_MIRROR_PREFIX:-}" ]]; then
    STX_SELECTED_MIRROR_PREFIX="${STX_DOWNLOAD_MIRROR_PREFIX%/}"
    echo "[INFO] using STX_DOWNLOAD_MIRROR_PREFIX=$STX_SELECTED_MIRROR_PREFIX" >&2
    return 0
  fi

  if [[ "$region" != "cn" ]]; then
    STX_SELECTED_MIRROR_PREFIX=""
    return 0
  fi

  local best="" best_ms=999999 node probe_url start end elapsed code
  local probe_tag="${STX_SPEEDTEST_TAG:-latest}"
  local probe_asset="${STX_SPEEDTEST_ASSET:-SHA256SUMS}"

  while IFS= read -r node; do
    [[ -z "$node" ]] && continue
    node="${node%/}"
    probe_url="$(stx_build_github_release_url "$probe_tag" "$probe_asset" "$node")"
    start="$(stx_now_ms)"
    code="$(curl -o /dev/null -s -w '%{http_code}' --connect-timeout "$STX_DOWNLOAD_CONNECT_TIMEOUT" \
      --max-time "$STX_DOWNLOAD_MAX_TIME" -I "$probe_url" 2>/dev/null || echo "000")"
    end="$(stx_now_ms)"
    elapsed=$((end - start))
    if [[ "$code" =~ ^[23] ]]; then
      echo "[INFO] mirror ok: $node (${elapsed}ms, http=$code)" >&2
      if [[ "$elapsed" -lt "$best_ms" ]]; then
        best_ms="$elapsed"
        best="$node"
      fi
    else
      echo "[WARN] mirror fail: $node (http=$code)" >&2
    fi
  done < <(stx_gh_proxy_nodes)

  if [[ -n "$best" ]]; then
    STX_SELECTED_MIRROR_PREFIX="$best"
    echo "[INFO] selected mirror: $STX_SELECTED_MIRROR_PREFIX (${best_ms}ms)" >&2
  else
    echo "[WARN] all gh-proxy nodes failed; falling back to direct GitHub" >&2
    STX_SELECTED_MIRROR_PREFIX=""
  fi
}

stx_download_file() {
  local url="$1"
  local dest="$2"
  mkdir -p "$(dirname "$dest")"
  echo "[INFO] downloading: $url" >&2
  curl -fL --retry 3 --retry-delay 1 --connect-timeout 10 --max-time 600 -o "$dest" "$url"
}

stx_sha256_of() {
  local result
  if command -v sha256sum >/dev/null 2>&1; then
    result="$(sha256sum <"$1")" || return 1
  else
    result="$(shasum -a 256 <"$1")" || return 1
  fi
  echo "${result%% *}"
}

stx_release_checksum() {
  awk -v name="$2" '
    $2 == name || $2 == "*" name {
      count++
      if (NF == 2 && length($1) == 64 && $1 ~ /^[[:xdigit:]]+$/) hash = tolower($1)
    }
    END { if (count != 1 || length(hash) != 64) exit 1; print hash }
  ' "$1" || { echo "[ERROR] missing or invalid checksum for $2 in $1" >&2; return 1; }
}

stx_legacy_without_preview_sink() {
  local version="$1" sums="$2"
  [[ "$version" =~ ^v?(0\.[0-9]+|1\.[0-6])\.[0-9]+(-[[:alnum:].-]+)?$ && -s "$sums" ]] &&
    awk '/stx-preview-sink[.]jar/ { found=1 } END { exit found }' "$sums" &&
    stx_release_checksum "$sums" stx-java-proxy-v2.jar >/dev/null &&
    stx_release_checksum "$sums" stx-java-proxy-v3.jar >/dev/null
}

stx_required_jar_names() {
  if stx_legacy_without_preview_sink "$1" "$2"; then
    echo "[INFO] $1 predates stx-preview-sink.jar" >&2
    echo 'stx-java-proxy-v2.jar stx-java-proxy-v3.jar'
  else
    echo 'stx-java-proxy-v2.jar stx-java-proxy-v3.jar stx-preview-sink.jar'
  fi
}

stx_verify_sha256() {
  local file="$1"
  local expect="$2"
  local actual want
  if [[ ! -f "$file" ]]; then
    echo "[ERROR] missing file for checksum: $file" >&2
    return 1
  fi
  if [[ -f "$expect" ]]; then
    want="$(awk 'NF{print $1; exit}' "$expect")"
  else
    want="$(echo "$expect" | awk 'NF{print $1; exit}')"
  fi
  actual="$(stx_sha256_of "$file")" || return 1
  if [[ "$actual" != "$want" ]]; then
    echo "[ERROR] sha256 mismatch for $file" >&2
    echo "        expected: $want" >&2
    echo "        actual  : $actual" >&2
    return 1
  fi
  echo "[OK] sha256 verified: $(basename "$file")" >&2
}

stx_download_release_asset() {
  local tag="$1"
  local asset="$2"
  local dest="$3"
  local prefix="${STX_SELECTED_MIRROR_PREFIX:-${STX_DOWNLOAD_MIRROR_PREFIX:-}}"
  local url
  url="$(stx_build_github_release_url "$tag" "$asset" "$prefix")"
  if ! stx_download_file "$url" "$dest"; then
    if [[ -n "$prefix" ]]; then
      echo "[WARN] mirrored download failed, retry direct GitHub" >&2
      url="$(stx_build_github_release_url "$tag" "$asset" "")"
      stx_download_file "$url" "$dest"
    else
      return 1
    fi
  fi
}

stx_fetch_repo_file() {
  local ref="$1"
  local path="$2"
  local dest="$3"
  local prefix="${STX_SELECTED_MIRROR_PREFIX:-${STX_DOWNLOAD_MIRROR_PREFIX:-}}"
  local raw="https://raw.githubusercontent.com/${STX_GITHUB_OWNER}/${STX_GITHUB_REPO}/${ref}/${path}"
  mkdir -p "$(dirname "$dest")"
  if [[ -n "$prefix" ]] && curl -fsSL --retry 2 --retry-delay 1 --connect-timeout 10 --max-time 120 \
    -o "$dest" "${prefix%/}/${raw}" 2>/dev/null; then
    return 0
  fi
  curl -fsSL --retry 2 --retry-delay 1 --connect-timeout 10 --max-time 120 -o "$dest" "$raw" 2>/dev/null || {
    rm -f "$dest"
    return 1
  }
}

stx_jar_checksum() {
  local jar_path="$1" sums="$2" hash
  [[ -f "$jar_path" && -s "$jar_path" ]] || { echo "[ERROR] missing or empty $jar_path" >&2; return 1; }
  if [[ -f "$sums" ]]; then
    hash="$(stx_release_checksum "$sums" "${jar_path##*/}")" || return 1
    stx_verify_sha256 "$jar_path" "$hash" || return 1
    echo "$hash"
  else
    stx_sha256_of "$jar_path"
  fi
}

stx_stage_java_proxy_jars_into_lib() {
  local packages_dir="$1" source_dir="$2" dest_lib="$3" jar candidate src expected
  local -a stage_jars
  [[ -n "$dest_lib" ]] || { echo "[ERROR] dest lib dir is required" >&2; return 1; }
  mkdir -p "$dest_lib" || return 1
  read -r -a stage_jars <<<"$(stx_required_jar_names "${4:-}" "$source_dir/SHA256SUMS")"
  for jar in "${stage_jars[@]}" stx-preview-sink-v2.jar stx-preview-sink-v3.jar; do
    src=""
    for candidate in "${packages_dir:+$packages_dir/$jar}" "${source_dir:+$source_dir/$jar}" "${source_dir:+$source_dir/lib/$jar}"; do
      [[ -f "$candidate" ]] || continue
      src="$candidate"
      break
    done
    if [[ -z "$src" && "$jar" == stx-preview-sink-v*.jar ]]; then continue; fi
    [[ -n "$src" ]] || { echo "[ERROR] missing or empty $jar" >&2; return 1; }
    expected="$(stx_jar_checksum "$src" "$source_dir/SHA256SUMS")" || return 1
    cp "$src" "$dest_lib/$jar" || return 1
    stx_verify_sha256 "$dest_lib/$jar" "$expected" || return 1
  done
}

stx_stage_java_proxy_script() {
  local tag="$1"
  local dest="$2"
  local root_dir="${3:-}"
  local from_release=false
  mkdir -p "$(dirname "$dest")"
  if stx_download_release_asset "$tag" "stx-java-proxy.sh" "$dest" 2>/dev/null; then
    from_release=true
    if stx_download_release_asset "$tag" "stx-java-proxy.sh.sha256" "${dest}.sha256" 2>/dev/null; then
      stx_verify_sha256 "$dest" "${dest}.sha256" || { from_release=false; rm -f "$dest"; }
    fi
    rm -f "${dest}.sha256"
  fi
  if [[ "$from_release" == "true" ]]; then
    echo "[INFO] stx-java-proxy.sh: from release $tag" >&2
  elif stx_fetch_repo_file "$tag" "scripts/stx-java-proxy.sh" "$dest"; then
    echo "[WARN] stx-java-proxy.sh not on release $tag; fetched scripts/stx-java-proxy.sh@$tag" >&2
  elif [[ -n "$root_dir" && -f "$root_dir/scripts/stx-java-proxy.sh" ]]; then
    cp "$root_dir/scripts/stx-java-proxy.sh" "$dest"
    echo "[WARN] stx-java-proxy.sh not on release $tag nor at raw @$tag; using bundled copy from $root_dir" >&2
  else
    echo "[WARN] stx-java-proxy.sh unavailable (release asset and repo fallback failed); agents cannot fetch it" >&2
    return 1
  fi
  chmod +x "$dest"
}

stx_assert_online_allowed() {
  if [[ "${STX_OFFLINE:-false}" == "true" || "${STX_OFFLINE:-0}" == "1" ]]; then
    echo "[ERROR] offline mode forbids network download" >&2
    return 1
  fi
}

: "${STX_STEP_TOTAL:=0}"
: "${STX_STEP_INDEX:=0}"
STX_STEP_NAME="${STX_STEP_NAME:-}"
STX_STEP_PREFIX="${STX_STEP_PREFIX:-}"

stx_init_colors() {
  if [[ -z "${NO_COLOR:-}" && -t 2 ]]; then
    STX_C_BOLD=$'\033[1m'; STX_C_GREEN=$'\033[32m'; STX_C_RED=$'\033[31m'
    STX_C_YELLOW=$'\033[33m'; STX_C_CYAN=$'\033[36m'; STX_C_RESET=$'\033[0m'
  else
    STX_C_BOLD=""; STX_C_GREEN=""; STX_C_RED=""; STX_C_YELLOW=""; STX_C_CYAN=""; STX_C_RESET=""
  fi
  export STX_C_BOLD STX_C_GREEN STX_C_RED STX_C_YELLOW STX_C_CYAN STX_C_RESET
}
[[ -n "${STX_C_RESET+x}" ]] || stx_init_colors

stx_setup_log() {
  if [[ "${STX_LOG_TEED:-}" == "1" && -n "${STX_INSTALL_LOG:-}" ]]; then
    return 0
  fi
  STX_INSTALL_LOG="${STX_INSTALL_LOG:-$1}"
  mkdir -p "$(dirname "$STX_INSTALL_LOG")" 2>/dev/null || true
  if ! : >>"$STX_INSTALL_LOG" 2>/dev/null; then
    STX_INSTALL_LOG="${TMPDIR:-/tmp}/$(basename "$STX_INSTALL_LOG")"
    : >>"$STX_INSTALL_LOG" 2>/dev/null || { STX_INSTALL_LOG=""; return 0; }
  fi
  export STX_INSTALL_LOG
  export STX_LOG_TEED=1
  if [[ -z "${STX_PROGRESS_TTY:-}" && -t 2 ]]; then
    export STX_PROGRESS_TTY=1
  fi
  exec > >(tee -a "$STX_INSTALL_LOG") 2>&1
}

stx_step() {
  STX_STEP_INDEX=$((STX_STEP_INDEX + 1))
  STX_STEP_NAME="$1"
  echo
  echo "${STX_C_BOLD}${STX_C_CYAN}${STX_STEP_PREFIX}[${STX_STEP_INDEX}/${STX_STEP_TOTAL}] ${STX_STEP_NAME}...${STX_C_RESET}"
}

stx_step_ok() {
  echo "${STX_C_GREEN}  ✔ ${STX_STEP_PREFIX}[${STX_STEP_INDEX}/${STX_STEP_TOTAL}] ${STX_STEP_NAME}${1:+：$1}${STX_C_RESET}"
}

stx_info() { echo "  $*"; }
stx_warn() { echo "${STX_C_YELLOW}  [WARN] $*${STX_C_RESET}" >&2; }
stx_err() { echo "${STX_C_RED}  [ERROR] $*${STX_C_RESET}" >&2; }

stx_report_failure() {
  local rc="$1" what="${2:-安装}"
  [[ "$rc" -eq 0 ]] && return 0
  echo >&2
  if [[ "$STX_STEP_INDEX" -gt 0 ]]; then
    echo "${STX_C_RED}${STX_C_BOLD}✘ ${what}失败：第 ${STX_STEP_INDEX}/${STX_STEP_TOTAL} 步「${STX_STEP_NAME}」出错（退出码 ${rc}）${STX_C_RESET}" >&2
  else
    echo "${STX_C_RED}${STX_C_BOLD}✘ ${what}失败（退出码 ${rc}）${STX_C_RESET}" >&2
  fi
  if [[ -n "${STX_INSTALL_LOG:-}" ]]; then
    echo "  完整日志 / full log: ${STX_INSTALL_LOG}" >&2
  fi
}

stx_path_writable() {
  local p="$1"
  [[ "$p" == /* ]] || p="$(pwd)/$p"
  while [[ ! -e "$p" && "$p" != / ]]; do p="$(dirname "$p")"; done
  [[ -d "$p" && -w "$p" && -x "$p" ]]
}

stx_nonroot_install_ok() {
  [[ "$1" == true && "$3" == true && -z "$4" ]] && stx_path_writable "$2"
}

stx_sudo_rerun_cmd() {
  local out="$1" a mask=0
  shift
  for a in "$@"; do
    if [[ "$mask" == 1 ]]; then out="$out ******"; mask=0; continue; fi
    case "$a" in
      --admin-password|--db-password) out="$out $a"; mask=1 ;;
      --admin-password=*|--db-password=*) out="$out ${a%%=*}=******" ;;
      *) out="$out $(printf '%q' "$a")" ;;
    esac
  done
  printf '%s\n' "$out"
}

stx_require_root() {
  local prefix="$1" explicit="$2" dir="$3" nosd="$4" svc="$5" cmd
  shift 5
  [[ "$(id -u)" -eq 0 ]] && return 0
  stx_nonroot_install_ok "$explicit" "$dir" "$nosd" "$svc" && return 0
  cmd="$(stx_sudo_rerun_cmd "$prefix" "$@")"
  {
    echo "${STX_C_RED}  [ERROR] 安装需要 root 权限 / installation requires root${STX_C_RESET}"
    echo "  请用 sudo 执行：${cmd}"
    [[ "$cmd" == *"******"* ]] && echo "  （命令中的密码已隐藏，请把 ****** 换成实际密码 / passwords are hidden: replace ******）"
    echo "  不用 root 安装：同时指定当前用户可写的 --install-dir <目录> 与 --no-systemd（不注册系统服务）"
    echo "  non-root: pass a writable --install-dir <dir> together with --no-systemd (no system service)"
  } >&2
  exit 1
}

stx_tty_eof_flag() { echo "${TMPDIR:-/tmp}/.stx-tty-eof-$$"; }

stx_is_interactive() {
  [[ "${STX_ASSUME_YES:-false}" == "true" || "${STX_ASSUME_YES:-0}" == "1" ]] && return 1
  [[ "${STX_NONINTERACTIVE:-}" == "1" || "${STX_NONINTERACTIVE:-}" == "true" ]] && return 1
  [[ -n "${CI:-}" && "${CI:-}" != "false" && "${CI:-}" != "0" ]] && return 1
  [[ -e "$(stx_tty_eof_flag)" ]] && return 1
  { : </dev/tty >/dev/tty; } 2>/dev/null
}

stx_mark_tty_eof() {
  : >"$(stx_tty_eof_flag)" 2>/dev/null || true
  { echo; echo "  [WARN] 终端输入已结束，其余问题使用默认值 / terminal input closed, using defaults for the rest"; } >/dev/tty 2>/dev/null || true
}

stx_prompt() {
  local label="$1" def="${2:-}" timeout="${3:-0}" ans=""
  if ! stx_is_interactive; then
    echo "$def"
    return 0
  fi
  printf '%s' "${STX_C_BOLD}  ? ${label}${STX_C_RESET} " >/dev/tty
  local rc=0
  if [[ "$timeout" -gt 0 ]]; then
    IFS= read -r -t "$timeout" ans </dev/tty || rc=$?
  else
    IFS= read -r ans </dev/tty || rc=$?
  fi
  if [[ "$rc" -gt 128 ]]; then
    echo >/dev/tty; ans=""
  elif [[ "$rc" -ne 0 ]]; then
    [[ -z "$ans" ]] && stx_mark_tty_eof
  fi
  ans="${ans#"${ans%%[![:space:]]*}"}"
  ans="${ans%"${ans##*[![:space:]]}"}"
  [[ -z "$ans" ]] && ans="$def"
  echo "$ans"
}

stx_prompt_secret() {
  local label="$1" ans=""
  if ! stx_is_interactive; then
    return 0
  fi
  printf '%s' "${STX_C_BOLD}  ? ${label}${STX_C_RESET} " >/dev/tty
  if ! IFS= read -r -s ans </dev/tty && [[ -z "$ans" ]]; then
    stx_mark_tty_eof
    return 0
  fi
  echo >/dev/tty
  printf '%s' "$ans"
}

STX_MIRROR_LINES=(
  "gh-proxy|https://gh-proxy.org|Cloudflare (v4) 主站加速"
  "v4|https://v4.gh-proxy.org|Cloudflare (v4) 优选，推荐，仅 IPv4"
  "v6|https://v6.gh-proxy.org|Cloudflare (v4/v6) 优选，支持 IPv6"
  "cdn|https://cdn.gh-proxy.org|Fastly (v4) CDN"
  "axisnow|https://axisnow.gh-proxy.org|AxisNow (v4) 三网优选，仅 IPv4"
  "github||GitHub 直连"
)

stx_mirror_field() {
  local entry="${STX_MIRROR_LINES[$1]}"
  echo "$entry" | cut -d'|' -f"$2"
}

stx_mirror_resolve() {
  local want="${1:-}" i id prefix
  want="${want%/}"
  case "$want" in
    ""|auto) echo ""; return 0 ;;
    direct|none|https://github.com) want="github" ;;
  esac
  if [[ "$want" =~ ^[0-9]+$ ]]; then
    if (( want >= 1 && want <= ${#STX_MIRROR_LINES[@]} )); then
      echo $((want - 1)); return 0
    fi
    echo "[ERROR] invalid mirror number: $want (1-${#STX_MIRROR_LINES[@]})" >&2
    return 1
  fi
  for i in "${!STX_MIRROR_LINES[@]}"; do
    id="$(stx_mirror_field "$i" 1)"
    prefix="$(stx_mirror_field "$i" 2)"
    if [[ "$want" == "$id" || ( -n "$prefix" && "$want" == "$prefix" ) ]]; then
      echo "$i"; return 0
    fi
  done
  if [[ "$want" =~ ^https?:// ]]; then
    echo "custom:$want"; return 0
  fi
  echo "[ERROR] unknown mirror: $want (use 1-${#STX_MIRROR_LINES[@]}, gh-proxy|v4|v6|cdn|axisnow|github, or a URL prefix)" >&2
  return 1
}

stx_mirror_probe_one() {
  local url="$1" out code ttfb speed size
  out="$(curl -sS -L -o /dev/null -r 0-524287 --connect-timeout "${STX_MIRROR_CONNECT_TIMEOUT:-3}" \
    -m "${STX_MIRROR_PROBE_TIMEOUT:-6}" -w '%{http_code} %{time_starttransfer} %{speed_download} %{size_download}' \
    "$url" 2>/dev/null || true)"
  read -r code ttfb speed size <<<"${out:-000 0 0 0}"
  if [[ "$code" =~ ^(200|206)$ && "${size%.*}" -gt 0 ]]; then
    awk -v t="$ttfb" -v s="$speed" 'BEGIN { printf "1 %d %d\n", t * 1000, s / 1024 }'
  else
    echo "0 0 0"
  fi
}

stx_choose_mirror() {
  local raw_url="$1" pref="${2:-${STX_MIRROR:-}}" forced="" i n ok ms kbs best="" best_kbs=-1 url label id prefix choice
  STX_MIRROR_ORDER=()
  n="${#STX_MIRROR_LINES[@]}"

  if [[ -z "$pref" && -n "${STX_DOWNLOAD_MIRROR_PREFIX:-}" ]]; then
    pref="${STX_DOWNLOAD_MIRROR_PREFIX}"
  fi
  forced="$(stx_mirror_resolve "$pref")" || return 1
  if [[ "$forced" == custom:* ]]; then
    stx_info "使用自定义下载前缀 / custom mirror: ${forced#custom:}"
    STX_MIRROR_ORDER=("${forced#custom:}")
    for i in $(seq 0 $((n - 1))); do STX_MIRROR_ORDER+=("$(stx_mirror_field "$i" 2)"); done
    STX_SELECTED_MIRROR_PREFIX="${STX_MIRROR_ORDER[0]}"
    export STX_SELECTED_MIRROR_PREFIX
    return 0
  fi

  local -a oks=() kbss=()
  stx_info "测速各下载线路（每条最多 ${STX_MIRROR_PROBE_TIMEOUT:-6}s）/ probing download lines:"
  for i in $(seq 0 $((n - 1))); do
    prefix="$(stx_mirror_field "$i" 2)"
    label="$(stx_mirror_field "$i" 3)"
    url="$raw_url"
    [[ -n "$prefix" ]] && url="${prefix}/${raw_url}"
    read -r ok ms kbs <<<"$(stx_mirror_probe_one "$url")"
    oks[i]="$ok"; kbss[i]="$kbs"
    if [[ "$ok" == "1" ]]; then
      printf '    %d) %-30s %-34s %6s ms  %8s KB/s\n' $((i + 1)) "${prefix:-https://github.com}" "$label" "$ms" "$kbs"
      if (( kbs > best_kbs )); then best_kbs="$kbs"; best="$i"; fi
    else
      printf '    %d) %-30s %-34s %s\n' $((i + 1)) "${prefix:-https://github.com}" "$label" "不可用 / unreachable"
    fi
  done

  if [[ -n "$forced" ]]; then
    choice="$forced"
    stx_info "按 --mirror/STX_MIRROR 使用线路 $((choice + 1))：$(stx_mirror_field "$choice" 3)"
  else
    [[ -z "$best" ]] && best=1
    choice="$best"
    if stx_is_interactive; then
      local ans
      while true; do
        ans="$(stx_prompt "选择下载线路编号 [回车=最快的 $((best + 1))]:" "$((best + 1))" 30)"
        if [[ "$ans" =~ ^[0-9]+$ ]] && (( ans >= 1 && ans <= n )); then choice=$((ans - 1)); break; fi
        stx_is_interactive || break
        echo "    请输入 1-${n} 之间的编号" >/dev/tty
      done
    fi
    stx_info "使用线路 $((choice + 1))：$(stx_mirror_field "$choice" 3) ${STX_C_BOLD}$(stx_mirror_field "$choice" 2)${STX_C_RESET}"
  fi

  STX_MIRROR_ORDER=("$(stx_mirror_field "$choice" 2)")
  local -a rest=()
  for i in $(seq 0 $((n - 1))); do
    [[ "$i" == "$choice" ]] && continue
    [[ "${oks[i]}" == "1" ]] && rest+=("${kbss[i]} $i")
  done
  if [[ ${#rest[@]} -gt 0 ]]; then
    while read -r _ i; do STX_MIRROR_ORDER+=("$(stx_mirror_field "$i" 2)"); done < <(printf '%s\n' "${rest[@]}" | sort -rn)
  fi
  for i in $(seq 0 $((n - 1))); do
    [[ "$i" == "$choice" || "${oks[i]}" == "1" ]] && continue
    STX_MIRROR_ORDER+=("$(stx_mirror_field "$i" 2)")
  done
  STX_SELECTED_MIRROR_PREFIX="${STX_MIRROR_ORDER[0]}"
  export STX_SELECTED_MIRROR_PREFIX
}

stx_progress_capable() {
  [[ "${STX_PROGRESS:-auto}" == "off" || "${TERM:-dumb}" == "dumb" ]] && return 1
  if [[ -n "${STX_LOG_TEED:-}" ]]; then
    [[ "${STX_PROGRESS_TTY:-}" == "1" ]]
  else
    [[ -t 2 ]]
  fi
}

stx_download_progress() {
  local url="$1" dest="$2"
  mkdir -p "$(dirname "$dest")"
  local -a args=(-fL --retry 2 --retry-delay 2 --connect-timeout 10 --speed-limit 1024 --speed-time 60 -o "$dest")
  if stx_progress_capable && { : >/dev/tty; } 2>/dev/null; then
    curl "${args[@]}" --progress-bar "$url" 2>/dev/tty
  else
    curl -fsSL "${args[@]}" "$url"
  fi
}

stx_download_with_fallback() {
  local raw_url="$1" dest="$2" quiet="${3:-}" prefix url tried=0
  if [[ ${#STX_MIRROR_ORDER[@]} -eq 0 ]]; then
    STX_MIRROR_ORDER=("")
  fi
  for prefix in "${STX_MIRROR_ORDER[@]}"; do
    url="$raw_url"
    [[ -n "$prefix" ]] && url="${prefix%/}/${raw_url}"
    tried=$((tried + 1))
    [[ "$tried" -gt 1 ]] && stx_warn "上一条线路失败，切换到 / falling back to: ${prefix:-https://github.com}"
    rm -f "$dest"
    if [[ -n "$quiet" ]]; then
      if curl -fsSL --retry 2 --retry-delay 1 --connect-timeout 10 -m 120 -o "$dest" "$url" 2>/dev/null; then
        return 0
      fi
    else
      stx_info "下载 / downloading: $url"
      if stx_download_progress "$url" "$dest"; then
        STX_SELECTED_MIRROR_PREFIX="$prefix"
        return 0
      fi
    fi
  done
  rm -f "$dest"
  stx_err "所有线路均下载失败 / all download lines failed: $raw_url"
  return 1
}

stx_glibc_lt_228() {
  local ver major minor
  ver="${1:-$(stx_detect_glibc_version)}"
  [[ -z "$ver" ]] && return 1
  major="${ver%%.*}"; minor="${ver#*.}"; minor="${minor%%.*}"
  (( major < 2 || (major == 2 && minor < 28) ))
}

stx_detect_bundle_variant() {
  local arch="${1:-}"
  [[ -z "$arch" ]] && { arch="$(stx_detect_arch)" || return 1; }
  if [[ "$arch" == "amd64" ]] && stx_glibc_lt_228 ""; then
    echo "centos7"
  else
    echo "$arch"
  fi
}

stx_bundle_variant_arch() {
  case "$1" in
    amd64|centos7) echo "amd64" ;;
    arm64) echo "arm64" ;;
    *) echo "[ERROR] unknown bundle variant: $1 (amd64|arm64|centos7)" >&2; return 1 ;;
  esac
}

stx_bundle_platform() {
  case "$1" in
    amd64) echo "linux-amd64" ;;
    arm64) echo "linux-arm64" ;;
    centos7) echo "linux-amd64-centos7" ;;
    *) echo "[ERROR] unknown bundle variant: $1 (amd64|arm64|centos7)" >&2; return 1 ;;
  esac
}

stx_bundle_asset_name() {
  local ver="$1" variant="$2" plat
  plat="$(stx_bundle_platform "$variant")" || return 1
  echo "stx-${ver}-${plat}-offline.tar.gz"
}

stx_bundle_alias_name() {
  local plat
  plat="$(stx_bundle_platform "$1")" || return 1
  echo "stx-offline-${plat}.tar.gz"
}

stx_bundle_release_url() {
  local tag="$1" variant="$2" asset="${3:-}"
  if [[ -z "$asset" ]]; then
    if [[ "$tag" == "latest" ]]; then
      asset="$(stx_bundle_alias_name "$variant")" || return 1
    else
      asset="$(stx_bundle_asset_name "$tag" "$variant")" || return 1
    fi
  fi
  stx_build_github_release_url "$tag" "$asset" ""
}

stx_print_wget_lines() {
  local raw_url="$1" i prefix label
  for i in "${!STX_MIRROR_LINES[@]}"; do
    prefix="$(stx_mirror_field "$i" 2)"
    label="$(stx_mirror_field "$i" 3)"
    echo "# $((i + 1))) ${label}"
    if [[ -n "$prefix" ]]; then
      echo "wget \"${prefix}/${raw_url}\""
    else
      echo "wget \"${raw_url}\""
    fi
  done
}

stx_free_mb() {
  local p="$1"
  while [[ ! -d "$p" && "$p" != "/" ]]; do p="$(dirname "$p")"; done
  df -Pm "$p" 2>/dev/null | awk 'NR==2 {print $4}'
}

stx_fetch_bundle() {
  local tag="$1" variant="$2" dest_dir="$3" asset="${4:-}" url name free
  url="$(stx_bundle_release_url "$tag" "$variant" "$asset")" || return 1
  name="${url##*/}"
  mkdir -p "$dest_dir"

  stx_step "选择下载线路 / choosing a download line"
  stx_info "离线包 / bundle: $name"
  stx_choose_mirror "$url" || return 1
  stx_step_ok "${STX_SELECTED_MIRROR_PREFIX:-https://github.com}"

  stx_step "下载离线包 / downloading the bundle"
  free="$(stx_free_mb "$dest_dir")"
  if [[ -n "$free" && "$free" -lt 1500 ]]; then
    stx_warn "$dest_dir 可用空间只有 ${free} MB，离线包约 500 MB，解压安装需要约 1.5 GB"
  fi
  if ! stx_download_with_fallback "${url}.sha256" "$dest_dir/${name}.sha256" quiet; then
    stx_err "无法下载 ${name}.sha256：该版本可能没有离线包（v1.2.0 及更早版本没有），请用 --version 指定更新的版本"
    return 1
  fi
  stx_download_with_fallback "$url" "$dest_dir/$name" || return 1
  stx_step_ok "$dest_dir/$name ($(( $(wc -c <"$dest_dir/$name") / 1024 / 1024 )) MB)"

  stx_step "校验 sha256 / verifying sha256"
  stx_verify_sha256 "$dest_dir/$name" "$dest_dir/${name}.sha256" || return 1
  stx_step_ok
  STX_BUNDLE_FILE="$dest_dir/$name"
  export STX_BUNDLE_FILE
}

