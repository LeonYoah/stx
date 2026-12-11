/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package agent

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
)

type InstallScriptGenerator struct {
	controlPlaneAddr string

	grpcAddr string

	heartbeatInterval int

	tlsEnabled bool

	hostID uint64

	template *template.Template
}

type InstallScriptConfig struct {
	ControlPlaneAddr string

	GRPCAddr string

	HeartbeatInterval int

	TLSEnabled bool

	HostID uint64
}

type InstallScriptData struct {
	ControlPlaneAddr string

	GRPCAddr string

	InstallDir string

	ConfigDir string

	AgentBinary string

	ServiceName string

	SupportDir string

	STXJavaProxyVersion string

	STXJavaProxyEpochs string

	STXJavaProxyJarFileName string

	STXJavaProxyScriptFileName string

	HeartbeatInterval string

	TLSEnabled bool

	AgentCAFile string

	HostID uint64
}

type SupportedPlatform struct {
	OS string

	Arch string

	BinaryName string
}

const DefaultAgentHomePath = "$HOME/.stx/agent"

const DefaultInstallDir = "$HOME/.stx/agent"

const DefaultConfigDir = DefaultInstallDir + "/etc"

const DefaultAgentBinary = "stx-agent"

const DefaultServiceName = "stx-agent"

const DefaultSupportDir = DefaultInstallDir

const DefaultAgentCAFile = DefaultConfigDir + "/certs/ca.crt"

func FormatInstallCommand(controlPlaneAddr string) string {
	addr := strings.TrimRight(strings.TrimSpace(controlPlaneAddr), "/")
	if addr == "" {
		addr = "http://localhost:17800"
	}
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	return fmt.Sprintf(
		"curl -sSL %s/api/v1/agent/install.sh | bash -s -- --install-dir=%s/",
		addr,
		DefaultAgentHomePath,
	)
}

var SupportedPlatforms = []SupportedPlatform{
	{OS: "linux", Arch: "amd64", BinaryName: "stx-agent-linux-amd64"},
	{OS: "linux", Arch: "arm64", BinaryName: "stx-agent-linux-arm64"},
	{OS: "darwin", Arch: "amd64", BinaryName: "stx-agent-darwin-amd64"},
	{OS: "darwin", Arch: "arm64", BinaryName: "stx-agent-darwin-arm64"},
}

func NewInstallScriptGenerator(cfg *InstallScriptConfig) (*InstallScriptGenerator, error) {
	if cfg == nil {
		cfg = &InstallScriptConfig{}
	}

	controlPlaneAddr := cfg.ControlPlaneAddr
	if controlPlaneAddr == "" {
		controlPlaneAddr = "localhost:8080"
	}

	grpcAddr := cfg.GRPCAddr
	if grpcAddr == "" {
		grpcAddr = "localhost:50051"
	}

	heartbeatInterval := cfg.HeartbeatInterval
	if heartbeatInterval <= 0 {
		heartbeatInterval = 10
	}

	tmpl, err := template.New("install_script").Parse(installScriptTemplateContent)
	if err != nil {
		return nil, fmt.Errorf("failed to parse install script template: %w", err)
	}

	return &InstallScriptGenerator{
		controlPlaneAddr:  controlPlaneAddr,
		grpcAddr:          grpcAddr,
		heartbeatInterval: heartbeatInterval,
		tlsEnabled:        cfg.TLSEnabled,
		hostID:            cfg.HostID,
		template:          tmpl,
	}, nil
}

func (g *InstallScriptGenerator) Generate() (string, error) {
	data := &InstallScriptData{
		ControlPlaneAddr:           g.formatControlPlaneURL(),
		GRPCAddr:                   g.grpcAddr,
		InstallDir:                 DefaultInstallDir,
		ConfigDir:                  DefaultConfigDir,
		AgentBinary:                DefaultAgentBinary,
		ServiceName:                DefaultServiceName,
		SupportDir:                 DefaultSupportDir,
		STXJavaProxyVersion:        seatunnelmeta.DefaultSTXJavaProxyVersion,
		STXJavaProxyEpochs:         strings.Join(seatunnelmeta.STXJavaProxyEpochs(), " "),
		STXJavaProxyJarFileName:    seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion),
		STXJavaProxyScriptFileName: seatunnelmeta.STXJavaProxyScriptFileName,
		HeartbeatInterval:          fmt.Sprintf("%ds", g.heartbeatInterval),
		TLSEnabled:                 g.tlsEnabled,
		AgentCAFile:                DefaultAgentCAFile,
		HostID:                     g.hostID,
	}

	return g.GenerateWithData(data)
}

func (g *InstallScriptGenerator) GenerateWithData(data *InstallScriptData) (string, error) {
	if data == nil {
		return "", fmt.Errorf("install script data cannot be nil")
	}

	if data.ControlPlaneAddr == "" {
		data.ControlPlaneAddr = g.formatControlPlaneURL()
	}
	if data.GRPCAddr == "" {
		data.GRPCAddr = g.grpcAddr
	}
	if data.InstallDir == "" {
		data.InstallDir = DefaultInstallDir
	}
	if data.ConfigDir == "" {
		data.ConfigDir = DefaultConfigDir
	}
	if data.AgentBinary == "" {
		data.AgentBinary = DefaultAgentBinary
	}
	if data.ServiceName == "" {
		data.ServiceName = DefaultServiceName
	}
	if data.SupportDir == "" {
		data.SupportDir = DefaultSupportDir
	}
	if data.STXJavaProxyVersion == "" {
		data.STXJavaProxyVersion = seatunnelmeta.DefaultSTXJavaProxyVersion
	}
	if data.STXJavaProxyEpochs == "" {
		data.STXJavaProxyEpochs = strings.Join(seatunnelmeta.STXJavaProxyEpochs(), " ")
	}
	if data.STXJavaProxyJarFileName == "" {
		data.STXJavaProxyJarFileName = seatunnelmeta.STXJavaProxyJarFileName(data.STXJavaProxyVersion)
	}
	if data.STXJavaProxyScriptFileName == "" {
		data.STXJavaProxyScriptFileName = seatunnelmeta.STXJavaProxyScriptFileName
	}
	if data.AgentCAFile == "" {
		data.AgentCAFile = DefaultAgentCAFile
	}

	var buf bytes.Buffer
	if err := g.template.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute install script template: %w", err)
	}

	return buf.String(), nil
}

func (g *InstallScriptGenerator) formatControlPlaneURL() string {
	addr := g.controlPlaneAddr
	if addr == "" {
		addr = "localhost:8080"
	}

	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}

	return addr
}

func GetSupportedPlatforms() []SupportedPlatform {
	return SupportedPlatforms
}

func IsPlatformSupported(os, arch string) bool {
	os = strings.ToLower(os)
	arch = strings.ToLower(arch)

	for _, p := range SupportedPlatforms {
		if p.OS == os && p.Arch == arch {
			return true
		}
	}
	return false
}

func GetBinaryName(os, arch string) (string, bool) {
	os = strings.ToLower(os)
	arch = strings.ToLower(arch)

	for _, p := range SupportedPlatforms {
		if p.OS == os && p.Arch == arch {
			return p.BinaryName, true
		}
	}
	return "", false
}

func NormalizeArch(arch string) string {
	arch = strings.ToLower(arch)
	switch arch {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return arch
	}
}

func NormalizeOS(os string) string {
	return strings.ToLower(os)
}

// i18n-lint:ignore
const installScriptTemplateContent = `#!/bin/bash

set -e

CONTROL_PLANE_ADDR="{{.ControlPlaneAddr}}"
GRPC_ADDR="{{.GRPCAddr}}"
DEFAULT_INSTALL_DIR="{{.InstallDir}}"
AGENT_BINARY="{{.AgentBinary}}"
SERVICE_NAME="{{.ServiceName}}"
CAPABILITY_PROXY_VERSION="{{.STXJavaProxyVersion}}"
CAPABILITY_PROXY_EPOCHS="{{.STXJavaProxyEpochs}}"
GRPC_TLS_ENABLED="{{if .TLSEnabled}}true{{else}}false{{end}}"
LAUNCHD_LABEL="org.apache.stx.${SERVICE_NAME}"
HOST_ID="{{if gt .HostID 0}}{{.HostID}}{{end}}"
AGENT_IP=""

INSTALL_DIR=""
IS_ROOT=0
USE_SYSTEMD_USER=0
OS_TYPE=""
SERVICE_MODE=""

BIN_DIR=""
CONFIG_DIR=""
LOG_DIR=""
SUPPORT_DIR=""
SUPPORT_LIB_DIR=""
SUPPORT_SCRIPT_DIR=""
CAPABILITY_PROXY_JAR=""
CAPABILITY_PROXY_SCRIPT=""
AGENT_CA_FILE=""
AGENT_CA_DIR=""
START_WRAPPER=""
SYSTEMD_UNIT_PATH=""
LAUNCHD_PLIST_PATH=""
MANUAL_PID_FILE=""

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

log_info() { echo -e "${GREEN}[INFO]${NC} $1"; }
log_warn() { echo -e "${YELLOW}[WARN]${NC} $1"; }
log_error() { echo -e "${RED}[ERROR]${NC} $1"; }
log_step() { echo -e "${BLUE}[STEP]${NC} $1"; }

print_usage() {
    cat << EOF
Usage: bash install.sh [OPTIONS]
用法: bash install.sh [选项]

Options / 选项:
  --install-dir=DIR   Agent home directory (default: ${DEFAULT_INSTALL_DIR})
                      Agent 主目录（默认: ${DEFAULT_INSTALL_DIR}）
                      Layout / 目录结构:
                        DIR/bin/${AGENT_BINARY}
                        DIR/etc/config.yaml
                        DIR/logs/agent.log
                        DIR/lib/  DIR/scripts/
  --host-id=ID        Pre-bound host ID on Control Plane
                      Control Plane 预绑定的主机 ID
  --ip=IP             Reported host IP address override
                      覆盖上报的主机 IP 地址
  -h, --help          Show this help / 显示帮助

Examples / 示例:
  curl -sSL <cp>/api/v1/agent/install.sh | bash -s -- --install-dir=~/.stx/agent/
  bash install.sh --install-dir=/data/stx-agent --host-id 1
EOF
}

expand_path() {
    local raw="$1"
    local tilde_slash='~/'
    local home_var='$HOME'
    local home_brace='${HOME}'
    raw="${raw%\"}"
    raw="${raw#\"}"
    raw="${raw%\'}"
    raw="${raw#\'}"

    if [ "${raw}" = "~" ]; then
        raw="${HOME}"
    elif [ "${raw#"${tilde_slash}"}" != "${raw}" ]; then
        raw="${HOME}/${raw#"${tilde_slash}"}"
    elif [ "${raw#"${home_var}"}" != "${raw}" ]; then
        raw="${HOME}${raw#"${home_var}"}"
    elif [ "${raw#"${home_brace}"}" != "${raw}" ]; then
        raw="${HOME}${raw#"${home_brace}"}"
    fi

    while [ "${#raw}" -gt 1 ] && [ "${raw%/}" != "${raw}" ]; do
        raw="${raw%/}"
    done
    printf '%s' "${raw}"
}

parse_args() {
    while [ $# -gt 0 ]; do
        case "$1" in
            --install-dir=*)
                INSTALL_DIR="${1#*=}"
                ;;
            --install-dir)
                shift
                if [ $# -eq 0 ]; then
                    log_error "--install-dir requires a value"
                    log_error "--install-dir 需要参数值"
                    exit 1
                fi
                INSTALL_DIR="$1"
                ;;
            --host-id=*)
                HOST_ID="${1#*=}"
                ;;
            --host-id)
                shift
                if [ $# -eq 0 ]; then
                    log_error "--host-id requires a value"
                    log_error "--host-id 需要参数值"
                    exit 1
                fi
                HOST_ID="$1"
                ;;
            --ip=*)
                AGENT_IP="${1#*=}"
                ;;
            --ip)
                shift
                if [ $# -eq 0 ]; then
                    log_error "--ip requires a value"
                    log_error "--ip 需要参数值"
                    exit 1
                fi
                AGENT_IP="$1"
                ;;
            --control-plane=*)
                CONTROL_PLANE_ADDR="${1#*=}"
                ;;
            --control-plane)
                shift
                if [ $# -eq 0 ]; then
                    log_error "--control-plane requires a value"
                    exit 1
                fi
                CONTROL_PLANE_ADDR="$1"
                ;;
            --grpc-addr=*)
                GRPC_ADDR="${1#*=}"
                ;;
            --grpc-addr)
                shift
                if [ $# -eq 0 ]; then
                    log_error "--grpc-addr requires a value"
                    exit 1
                fi
                GRPC_ADDR="$1"
                ;;
            -h|--help)
                print_usage
                exit 0
                ;;
            *)
                log_error "Unknown option: $1"
                log_error "未知选项: $1"
                print_usage
                exit 1
                ;;
        esac
        shift
    done
}

resolve_paths() {
    if [ -z "${INSTALL_DIR}" ]; then
        INSTALL_DIR="${DEFAULT_INSTALL_DIR}"
    fi
    INSTALL_DIR="$(expand_path "${INSTALL_DIR}")"
    if [ -z "${INSTALL_DIR}" ]; then
        log_error "Install directory is empty"
        log_error "安装目录为空"
        exit 1
    fi

    BIN_DIR="${INSTALL_DIR}/bin"
    CONFIG_DIR="${INSTALL_DIR}/etc"
    LOG_DIR="${INSTALL_DIR}/logs"
    SUPPORT_DIR="${INSTALL_DIR}"
    SUPPORT_LIB_DIR="${SUPPORT_DIR}/lib"
    SUPPORT_SCRIPT_DIR="${SUPPORT_DIR}/scripts"
    CAPABILITY_PROXY_JAR="${SUPPORT_LIB_DIR}/{{.STXJavaProxyJarFileName}}"
    CAPABILITY_PROXY_SCRIPT="${SUPPORT_SCRIPT_DIR}/{{.STXJavaProxyScriptFileName}}"
    AGENT_CA_FILE="${CONFIG_DIR}/certs/ca.crt"
    AGENT_CA_DIR="$(dirname "${AGENT_CA_FILE}")"
    START_WRAPPER="${BIN_DIR}/${AGENT_BINARY}-start.sh"
    MANUAL_PID_FILE="${LOG_DIR}/${SERVICE_NAME}.pid"

    if [ "$(id -u)" -eq 0 ]; then
        IS_ROOT=1
        USE_SYSTEMD_USER=0
        SYSTEMD_UNIT_PATH="/etc/systemd/system/${SERVICE_NAME}.service"
    else
        IS_ROOT=0
        USE_SYSTEMD_USER=1
        SYSTEMD_UNIT_PATH="${HOME}/.config/systemd/user/${SERVICE_NAME}.service"
    fi
    LAUNCHD_PLIST_PATH="${HOME}/Library/LaunchAgents/${LAUNCHD_LABEL}.plist"

    log_info "Agent home: ${INSTALL_DIR}"
    log_info "Agent 主目录: ${INSTALL_DIR}"
    if [ "${IS_ROOT}" -eq 1 ]; then
        log_info "Running as root (system service mode)"
        log_info "当前为 root（系统服务模式）"
    else
        log_info "Running as non-root (user service mode)"
        log_info "当前为非 root（用户服务模式）"
    fi
}

systemctl_do() {
    if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
        systemctl --user "$@"
    else
        systemctl "$@"
    fi
}

prepare_systemd_user_env() {
    if [ "${USE_SYSTEMD_USER}" -ne 1 ]; then
        return 0
    fi

    local runtime_dir="/run/user/$(id -u)"
    if [ "${XDG_RUNTIME_DIR:-}" != "${runtime_dir}" ] && [ -d "${runtime_dir}" ]; then
        export XDG_RUNTIME_DIR="${runtime_dir}"
    fi
    if [ -n "${XDG_RUNTIME_DIR:-}" ] && [ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ] && [ -S "${XDG_RUNTIME_DIR}/bus" ]; then
        export DBUS_SESSION_BUS_ADDRESS="unix:path=${XDG_RUNTIME_DIR}/bus"
    fi
}

systemd_available() {
    if ! command -v systemctl >/dev/null 2>&1; then
        return 1
    fi
    if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
        prepare_systemd_user_env
    elif [ ! -d /run/systemd/system ]; then
        return 1
    fi
    systemctl_do show-environment >/dev/null 2>&1
}

warn_systemd_user_fallback() {
    log_warn "systemd user session is unavailable; falling back to background process mode"
    log_warn "用户级 systemd 会话不可用；将降级为后台进程模式运行"
    log_warn "For auto-start, log in directly over SSH as $(id -un), or ask an administrator to run before installation:"
    log_warn "如需开机自启与退出后常驻，请直接 SSH 登录该用户，或让管理员在安装前执行："
    log_warn "  sudo loginctl enable-linger $(id -un)"
    log_warn "  sudo systemctl start user@$(id -u)"
}

use_manual_service_mode() {
    SERVICE_MODE="manual"
}

stop_manual_agent() {
    if [ ! -f "${MANUAL_PID_FILE}" ]; then
        return 0
    fi

    local pid
    pid=$(tr -d '[:space:]' < "${MANUAL_PID_FILE}" 2>/dev/null || true)
    if [ -n "${pid}" ] && kill -0 "${pid}" 2>/dev/null; then
        local cmdline=""
        if command -v ps >/dev/null 2>&1; then
            cmdline=$(ps -ww -p "${pid}" -o command= 2>/dev/null || true)
        fi
        if printf '%s' "${cmdline}" | grep -F "${BIN_DIR}/${AGENT_BINARY}" >/dev/null 2>&1; then
            kill "${pid}" 2>/dev/null || true
            sleep 1
            if kill -0 "${pid}" 2>/dev/null; then
                kill -9 "${pid}" 2>/dev/null || true
            fi
        fi
    fi
    rm -f "${MANUAL_PID_FILE}" 2>/dev/null || true
}

stop_existing_service() {
    case "${OS_TYPE}" in
        linux)
            if command -v systemctl >/dev/null 2>&1; then
                prepare_systemd_user_env
                systemctl_do stop "${SERVICE_NAME}" 2>/dev/null || true
                systemctl_do disable "${SERVICE_NAME}" 2>/dev/null || true
            fi
            stop_manual_agent
            ;;
        darwin)
            if [ -f "${LAUNCHD_PLIST_PATH}" ] && command -v launchctl >/dev/null 2>&1; then
                launchctl bootout "gui/$(id -u)" "${LAUNCHD_PLIST_PATH}" 2>/dev/null || true
                launchctl unload "${LAUNCHD_PLIST_PATH}" 2>/dev/null || true
            fi
            ;;
    esac
}

cleanup() {
    local exit_code=$?
    if [ $exit_code -ne 0 ]; then
        log_error "Installation failed with exit code: ${exit_code}"
        log_error "安装失败，退出码: ${exit_code}"
        log_info "Cleaning up..."
        log_info "正在清理..."

        stop_existing_service

        rm -f "${BIN_DIR}/${AGENT_BINARY}" 2>/dev/null || true
        rm -f "${START_WRAPPER}" 2>/dev/null || true
        rm -rf "${CONFIG_DIR}" 2>/dev/null || true
        rm -rf "${LOG_DIR}" 2>/dev/null || true
        rm -rf "${SUPPORT_LIB_DIR}" 2>/dev/null || true
        rm -rf "${SUPPORT_SCRIPT_DIR}" 2>/dev/null || true
        rm -f "${SYSTEMD_UNIT_PATH}" 2>/dev/null || true
        rm -f "${LAUNCHD_PLIST_PATH}" 2>/dev/null || true
        rm -f "${MANUAL_PID_FILE}" 2>/dev/null || true
        rm -f "/tmp/${AGENT_BINARY}" 2>/dev/null || true
        rm -f "/tmp/${SERVICE_NAME}-ca.crt" 2>/dev/null || true
        rm -f "/tmp/${SERVICE_NAME}-{{.STXJavaProxyJarFileName}}" 2>/dev/null || true
        rm -f "/tmp/${SERVICE_NAME}-{{.STXJavaProxyScriptFileName}}" 2>/dev/null || true

        if command -v systemctl >/dev/null 2>&1; then
            systemctl_do daemon-reload 2>/dev/null || true
        fi

        log_info "Cleanup completed"
        log_info "清理完成"
    fi
    exit $exit_code
}

trap cleanup EXIT

detect_os() {
    local os_type
    os_type=$(uname -s | tr '[:upper:]' '[:lower:]')
    case "${os_type}" in
        linux) echo "linux" ;;
        darwin) echo "darwin" ;;
        *)
            log_error "Unsupported operating system: ${os_type}"
            log_error "不支持的操作系统: ${os_type}"
            log_info "Supported: linux, darwin / 支持: linux, darwin"
            exit 1
            ;;
    esac
}

detect_arch() {
    local arch
    arch=$(uname -m)
    case "${arch}" in
        x86_64|amd64) echo "amd64" ;;
        aarch64|arm64) echo "arm64" ;;
        *)
            log_error "Unsupported architecture: ${arch}"
            log_error "不支持的架构: ${arch}"
            log_info "Supported: amd64 (x86_64), arm64 (aarch64)"
            log_info "支持: amd64 (x86_64), arm64 (aarch64)"
            exit 1
            ;;
    esac
}

check_dependencies() {
    log_step "Checking dependencies..."
    log_step "正在检查依赖..."

    if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
        log_error "Neither curl nor wget is available"
        log_error "curl 和 wget 都不可用"
        exit 1
    fi

    OS_TYPE="$(detect_os)"
    case "${OS_TYPE}" in
        linux)
            if ! command -v systemctl >/dev/null 2>&1; then
                log_warn "systemctl not found; will install files and print manual start command"
                log_warn "未找到 systemctl；将仅安装文件并打印手动启动命令"
            fi
            ;;
        darwin)
            if ! command -v launchctl >/dev/null 2>&1; then
                log_warn "launchctl not found; will install files and print manual start command"
                log_warn "未找到 launchctl；将仅安装文件并打印手动启动命令"
            fi
            ;;
    esac

    log_info "Dependencies check passed"
    log_info "依赖检查通过"
}

download_agent() {
    local os_type=$1
    local arch=$2
    local download_url="${CONTROL_PLANE_ADDR}/api/v1/agent/download?os=${os_type}&arch=${arch}"
    local temp_file="/tmp/${AGENT_BINARY}"

    log_step "Downloading Agent binary..."
    log_step "正在下载 Agent 二进制文件..."
    log_info "URL: ${download_url}"

    if command -v curl >/dev/null 2>&1; then
        if ! curl -fsSL -o "${temp_file}" "${download_url}"; then
            log_error "Failed to download Agent binary using curl"
            log_error "使用 curl 下载 Agent 二进制文件失败"
            exit 1
        fi
    else
        if ! wget -q -O "${temp_file}" "${download_url}"; then
            log_error "Failed to download Agent binary using wget"
            log_error "使用 wget 下载 Agent 二进制文件失败"
            exit 1
        fi
    fi

    if [ ! -s "${temp_file}" ]; then
        log_error "Downloaded file is missing or empty: ${temp_file}"
        log_error "下载的文件不存在或为空: ${temp_file}"
        exit 1
    fi

    local file_size
    file_size=$(stat -c%s "${temp_file}" 2>/dev/null || stat -f%z "${temp_file}" 2>/dev/null || echo "unknown")
    log_info "Downloaded ${file_size} bytes / 已下载 ${file_size} 字节"
}

download_support_assets() {
    local script_url="${CONTROL_PLANE_ADDR}/api/v1/agent/assets/stx-java-proxy.sh"
    local temp_script="/tmp/${SERVICE_NAME}-{{.STXJavaProxyScriptFileName}}"
    local epoch=""
    local jar_name=""
    local jar_url=""
    local temp_jar=""
    local temp_hdr=""
    local required_ok=0

    log_step "Downloading Agent support assets..."
    log_step "正在下载 Agent 辅助资产..."

    for epoch in ${CAPABILITY_PROXY_EPOCHS}; do
        jar_name="stx-java-proxy-${epoch}.jar"
        jar_url="${CONTROL_PLANE_ADDR}/api/v1/agent/assets/stx-java-proxy.jar?version=${epoch}"
        temp_jar="/tmp/${SERVICE_NAME}-${jar_name}"
        temp_hdr="/tmp/${SERVICE_NAME}-${jar_name}.hdr"
        rm -f "${temp_jar}" "${temp_hdr}"

        if command -v curl >/dev/null 2>&1; then
            if ! curl -fsSL -D "${temp_hdr}" -o "${temp_jar}" "${jar_url}"; then
                if [ "${epoch}" = "${CAPABILITY_PROXY_VERSION}" ]; then
                    log_error "Failed to download required stx-java-proxy jar (${epoch}) using curl"
                    log_error "使用 curl 下载必需的 stx-java-proxy jar（${epoch}）失败"
                    exit 1
                fi
                log_warn "Failed to download optional stx-java-proxy jar (${epoch}); skipping"
                log_warn "可选 stx-java-proxy jar（${epoch}）下载失败，已跳过"
                continue
            fi
        else
            if ! wget -q -O "${temp_jar}" "${jar_url}"; then
                if [ "${epoch}" = "${CAPABILITY_PROXY_VERSION}" ]; then
                    log_error "Failed to download required stx-java-proxy jar (${epoch}) using wget"
                    log_error "使用 wget 下载必需的 stx-java-proxy jar（${epoch}）失败"
                    exit 1
                fi
                log_warn "Failed to download optional stx-java-proxy jar (${epoch}); skipping"
                log_warn "可选 stx-java-proxy jar（${epoch}）下载失败，已跳过"
                continue
            fi
        fi

        if [ ! -s "${temp_jar}" ]; then
            if [ "${epoch}" = "${CAPABILITY_PROXY_VERSION}" ]; then
                log_error "Downloaded required stx-java-proxy jar (${epoch}) is missing or empty"
                log_error "下载的必需 stx-java-proxy jar（${epoch}）不存在或为空"
                exit 1
            fi
            log_warn "Downloaded optional stx-java-proxy jar (${epoch}) is empty; skipping"
            log_warn "下载的可选 stx-java-proxy jar（${epoch}）为空，已跳过"
            rm -f "${temp_jar}" "${temp_hdr}"
            continue
        fi

        if [ -f "${temp_hdr}" ] && ! grep -qiE "filename=.*stx-java-proxy-${epoch}\\.jar" "${temp_hdr}"; then
            if [ "${epoch}" = "${CAPABILITY_PROXY_VERSION}" ]; then
                log_warn "Content-Disposition did not match ${jar_name}; keeping download as default epoch"
                log_warn "Content-Disposition 未匹配 ${jar_name}，仍按默认代际保留下载结果"
            else
                log_warn "Control plane has no ${jar_name} yet (got fallback asset); skipping optional epoch ${epoch}"
                log_warn "控制面尚无 ${jar_name}（返回了回退资产），跳过可选代际 ${epoch}"
                rm -f "${temp_jar}" "${temp_hdr}"
                continue
            fi
        fi

        if [ "${epoch}" = "${CAPABILITY_PROXY_VERSION}" ]; then
            required_ok=1
        fi
        rm -f "${temp_hdr}"
        log_info "Downloaded capability proxy jar: ${jar_name}"
        log_info "已下载 capability proxy jar：${jar_name}"
    done

    if [ "${required_ok}" -ne 1 ]; then
        log_error "Required capability proxy jar (${CAPABILITY_PROXY_VERSION}) was not downloaded"
        log_error "必需的 capability proxy jar（${CAPABILITY_PROXY_VERSION}）未下载成功"
        exit 1
    fi

    if command -v curl >/dev/null 2>&1; then
        if ! curl -fsSL -o "${temp_script}" "${script_url}"; then
            log_error "Failed to download stx-java-proxy script using curl"
            log_error "使用 curl 下载 stx-java-proxy 脚本失败"
            exit 1
        fi
    else
        if ! wget -q -O "${temp_script}" "${script_url}"; then
            log_error "Failed to download stx-java-proxy script using wget"
            log_error "使用 wget 下载 stx-java-proxy 脚本失败"
            exit 1
        fi
    fi

    if [ ! -s "${temp_script}" ]; then
        log_error "Downloaded support script is missing or empty"
        log_error "下载的辅助脚本不存在或为空"
        exit 1
    fi

    local preview_sink_url="${CONTROL_PLANE_ADDR}/api/v1/agent/assets/stx-preview-sink.jar"
    local temp_preview_jar="/tmp/${SERVICE_NAME}-stx-preview-sink.jar"
    rm -f "${temp_preview_jar}"
    if command -v curl >/dev/null 2>&1; then
        if ! curl -fsSL -o "${temp_preview_jar}" "${preview_sink_url}"; then
            rm -f "${temp_preview_jar}"
            log_warn "Failed to download optional stx-preview-sink.jar; preview will use HTTP fallback until staged"
            log_warn "可选 stx-preview-sink.jar 下载失败，预览将暂时回退到 HTTP 模式"
        fi
    else
        if ! wget -q -O "${temp_preview_jar}" "${preview_sink_url}"; then
            rm -f "${temp_preview_jar}"
            log_warn "Failed to download optional stx-preview-sink.jar; preview will use HTTP fallback until staged"
            log_warn "可选 stx-preview-sink.jar 下载失败，预览将暂时回退到 HTTP 模式"
        fi
    fi

    log_info "Capability proxy assets downloaded"
    log_info "Capability proxy 资产下载完成"
}

download_ca() {
    if [ "${GRPC_TLS_ENABLED}" != "true" ]; then
        log_info "Control Plane gRPC TLS is disabled; skipping CA download"
        log_info "Control Plane gRPC TLS 未启用，跳过 CA 下载"
        return 0
    fi

    local ca_url="${CONTROL_PLANE_ADDR}/api/v1/agent/ca.crt"
    local temp_ca="/tmp/${SERVICE_NAME}-ca.crt"

    log_step "Downloading Control Plane CA certificate..."
    log_step "正在下载 Control Plane CA 证书..."
    log_info "URL: ${ca_url}"

    if command -v curl >/dev/null 2>&1; then
        if ! curl -fsSL -o "${temp_ca}" "${ca_url}"; then
            log_error "Failed to download CA certificate using curl"
            log_error "使用 curl 下载 CA 证书失败"
            exit 1
        fi
    else
        if ! wget -q -O "${temp_ca}" "${ca_url}"; then
            log_error "Failed to download CA certificate using wget"
            log_error "使用 wget 下载 CA 证书失败"
            exit 1
        fi
    fi

    if [ ! -s "${temp_ca}" ]; then
        log_error "Downloaded CA certificate is missing or empty"
        log_error "下载的 CA 证书不存在或为空"
        exit 1
    fi

    mkdir -p "${AGENT_CA_DIR}"
    mv "${temp_ca}" "${AGENT_CA_FILE}"
    chmod 0644 "${AGENT_CA_FILE}"

    log_info "CA certificate installed to ${AGENT_CA_FILE}"
    log_info "CA 证书已安装到 ${AGENT_CA_FILE}"
}

install_agent() {
    local temp_file="/tmp/${AGENT_BINARY}"

    log_step "Installing Agent binary..."
    log_step "正在安装 Agent 二进制文件..."

    mkdir -p "${BIN_DIR}" "${CONFIG_DIR}" "${LOG_DIR}" "${INSTALL_DIR}/packages"
    mv "${temp_file}" "${BIN_DIR}/${AGENT_BINARY}"
    chmod +x "${BIN_DIR}/${AGENT_BINARY}"

    log_info "Agent binary installed to ${BIN_DIR}/${AGENT_BINARY}"
    log_info "Agent 二进制文件已安装到 ${BIN_DIR}/${AGENT_BINARY}"

    log_step "Creating configuration..."
    log_step "正在创建配置..."

    if [ -n "${AGENT_ID:-}" ]; then
        :
    elif command -v sha256sum >/dev/null 2>&1; then
        AGENT_ID="agent-$( (cat /etc/machine-id 2>/dev/null; hostname 2>/dev/null; uname -n 2>/dev/null) | tr -d ' \n\r' | sha256sum | head -c 16)"
    else
        AGENT_ID="agent-$( (cat /etc/machine-id 2>/dev/null; hostname 2>/dev/null; date +%s 2>/dev/null) | tr -d ' \n\r' | md5sum 2>/dev/null | head -c 16 || echo "id$$")"
    fi
    log_info "Generated fixed agent ID: ${AGENT_ID}"
    log_info "已生成固定 Agent ID：${AGENT_ID}"

    local ca_file_value=""
    if [ "${GRPC_TLS_ENABLED}" = "true" ]; then
        ca_file_value="${AGENT_CA_FILE}"
    fi

    cat > "${CONFIG_DIR}/config.yaml" << EOF

agent:
  id: "${AGENT_ID}"
  host_id: ${HOST_ID:-0}
  ip: "${AGENT_IP:-}"

control_plane:
  addresses:
    - "${GRPC_ADDR}"
  tls:
    enabled: {{if .TLSEnabled}}true{{else}}false{{end}}
    cert_file: ""
    key_file: ""
    ca_file: "${ca_file_value}"
  token: ""

heartbeat:
  interval: {{.HeartbeatInterval}}

log:
  level: info
  format: console
  file: ${LOG_DIR}/agent.log
  max_size: 100
  max_backups: 5
  max_age: 7

seatunnel:
  install_dir: /opt/seatunnel
EOF

    log_info "Configuration file created at ${CONFIG_DIR}/config.yaml"
    log_info "配置文件已创建于 ${CONFIG_DIR}/config.yaml"
}

install_support_assets() {
    local temp_script="/tmp/${SERVICE_NAME}-{{.STXJavaProxyScriptFileName}}"
    local epoch=""
    local jar_name=""
    local temp_jar=""
    local dest_jar=""
    local installed_any=0

    log_step "Installing Agent support assets..."
    log_step "正在安装 Agent 辅助资产..."

    mkdir -p "${SUPPORT_LIB_DIR}" "${SUPPORT_SCRIPT_DIR}"

    for epoch in ${CAPABILITY_PROXY_EPOCHS}; do
        jar_name="stx-java-proxy-${epoch}.jar"
        temp_jar="/tmp/${SERVICE_NAME}-${jar_name}"
        dest_jar="${SUPPORT_LIB_DIR}/${jar_name}"
        if [ ! -s "${temp_jar}" ]; then
            if [ "${epoch}" = "${CAPABILITY_PROXY_VERSION}" ]; then
                log_error "Required capability proxy jar is missing before install: ${temp_jar}"
                log_error "安装前缺少必需的 capability proxy jar：${temp_jar}"
                exit 1
            fi
            continue
        fi
        mv "${temp_jar}" "${dest_jar}"
        chmod 0644 "${dest_jar}"
        installed_any=1
        log_info "Capability proxy jar installed to ${dest_jar}"
        log_info "Capability proxy jar 已安装到 ${dest_jar}"
    done

    if [ "${installed_any}" -ne 1 ]; then
        log_error "No capability proxy jar was installed"
        log_error "未安装任何 capability proxy jar"
        exit 1
    fi

    mv "${temp_script}" "${CAPABILITY_PROXY_SCRIPT}"
    chmod +x "${CAPABILITY_PROXY_SCRIPT}"

    local temp_preview_jar="/tmp/${SERVICE_NAME}-stx-preview-sink.jar"
    if [ -s "${temp_preview_jar}" ]; then
        mv "${temp_preview_jar}" "${SUPPORT_LIB_DIR}/stx-preview-sink.jar"
        chmod 0644 "${SUPPORT_LIB_DIR}/stx-preview-sink.jar"
        log_info "Preview sink jar installed to ${SUPPORT_LIB_DIR}/stx-preview-sink.jar"
        log_info "Preview sink jar 已安装到 ${SUPPORT_LIB_DIR}/stx-preview-sink.jar"
    fi

    log_info "Capability proxy script installed to ${CAPABILITY_PROXY_SCRIPT}"
    log_info "Capability proxy 脚本已安装到 ${CAPABILITY_PROXY_SCRIPT}"
}

create_start_wrapper() {
    cat > "${START_WRAPPER}" << EOF
#!/bin/bash
if [ -f /etc/profile ]; then
    # shellcheck disable=SC1091
    source /etc/profile
fi
if [ -f "\${HOME}/.bashrc" ]; then
    # shellcheck disable=SC1091
    source "\${HOME}/.bashrc"
fi
if [ -f "\${HOME}/.bash_profile" ]; then
    # shellcheck disable=SC1091
    source "\${HOME}/.bash_profile"
fi
if [ -z "\$JAVA_HOME" ]; then
    for root in /usr/lib/jvm /usr/java /opt/java /opt/jdk /usr/local/java /usr/local/jdk /Library/Java/JavaVirtualMachines; do
        if [ -x "\$root/bin/java" ]; then
            export JAVA_HOME="\$root"
            break
        fi
        [ -r "\$root" ] || continue
        while IFS= read -r java_dir; do
            [ -n "\$java_dir" ] || continue
            if [ -x "\$java_dir/bin/java" ]; then
                export JAVA_HOME="\$java_dir"
                break 2
            fi
            if [ -x "\$java_dir/Contents/Home/bin/java" ]; then
                export JAVA_HOME="\$java_dir/Contents/Home"
                break 2
            fi
        done < <(find "\$root" -mindepth 1 -maxdepth 1 \( -type d -o -type l \) 2>/dev/null | sort)
    done
    if [ -n "\$JAVA_HOME" ]; then
        export PATH="\$JAVA_HOME/bin:\$PATH"
    fi
fi
if [ -n "\$JAVA_HOME" ] && [ -d "\$JAVA_HOME/bin" ]; then
    export PATH="\$JAVA_HOME/bin:\$PATH"
fi
export STX_JAVA_PROXY_HOME="${SUPPORT_DIR}"
export STX_JAVA_PROXY_SCRIPT="${CAPABILITY_PROXY_SCRIPT}"
export STX_JAVA_PROXY_ASSET_BASE="${CONTROL_PLANE_ADDR}/api/v1/agent/assets"
exec "${BIN_DIR}/${AGENT_BINARY}" "\$@"
EOF
    chmod +x "${START_WRAPPER}"
    log_info "Startup wrapper created at ${START_WRAPPER}"
    log_info "启动包装脚本已创建于 ${START_WRAPPER}"
}

create_systemd_service() {
    log_step "Creating systemd service..."
    log_step "正在创建 systemd 服务..."

    if ! command -v systemctl >/dev/null 2>&1; then
        log_warn "systemctl not available; falling back to background process mode"
        log_warn "systemctl 不可用；将降级为后台进程模式运行"
        use_manual_service_mode
        return 0
    fi

    if ! systemd_available; then
        if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
            warn_systemd_user_fallback
        else
            log_warn "systemd system manager is unavailable; falling back to background process mode"
            log_warn "系统级 systemd 不可用；将降级为后台进程模式运行"
        fi
        use_manual_service_mode
        return 0
    fi

    mkdir -p "$(dirname "${SYSTEMD_UNIT_PATH}")"

    local wanted_by="multi-user.target"
    local user_lines=""
    if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
        wanted_by="default.target"
    else
        user_lines="User=root
Group=root"
    fi

    cat > "${SYSTEMD_UNIT_PATH}" << EOF
[Unit]
Description=STX Agent Service
Documentation=https://seatunnel.apache.org/
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
${user_lines}
ExecStart=/bin/bash ${START_WRAPPER} --config ${CONFIG_DIR}/config.yaml
Restart=always
RestartSec=5
StandardOutput=journal
StandardError=journal
SyslogIdentifier=${SERVICE_NAME}
KillMode=process
NoNewPrivileges=false
ProtectSystem=false
ProtectHome=false
LimitNOFILE=65536
LimitNPROC=65536
LimitCORE=infinity
Environment="PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

[Install]
WantedBy=${wanted_by}
EOF

    if ! systemctl_do daemon-reload; then
        log_warn "systemd daemon-reload failed; falling back to background process mode"
        log_warn "systemd daemon-reload 失败；将降级为后台进程模式运行"
        use_manual_service_mode
        return 0
    fi
    if ! systemctl_do enable "${SERVICE_NAME}"; then
        log_warn "systemd enable failed; falling back to background process mode"
        log_warn "systemd enable 失败；将降级为后台进程模式运行"
        use_manual_service_mode
        return 0
    fi

    if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
        SERVICE_MODE="user"
        log_info "User systemd service created: ${SYSTEMD_UNIT_PATH}"
        log_info "用户级 systemd 服务已创建: ${SYSTEMD_UNIT_PATH}"
        log_info "Tip: enable lingering for background run after logout: sudo loginctl enable-linger $(id -un)"
        log_info "提示: 若需注销后仍运行，可执行: sudo loginctl enable-linger $(id -un)"
    else
        SERVICE_MODE="system"
        log_info "System systemd service created: ${SYSTEMD_UNIT_PATH}"
        log_info "系统级 systemd 服务已创建: ${SYSTEMD_UNIT_PATH}"
    fi
}

create_launchd_service() {
    log_step "Creating launchd service..."
    log_step "正在创建 launchd 服务..."

    if ! command -v launchctl >/dev/null 2>&1; then
        log_warn "launchctl not available; falling back to background process mode"
        log_warn "launchctl 不可用；将降级为后台进程模式运行"
        use_manual_service_mode
        return 0
    fi

    mkdir -p "$(dirname "${LAUNCHD_PLIST_PATH}")"

    cat > "${LAUNCHD_PLIST_PATH}" << EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>${LAUNCHD_LABEL}</string>
    <key>ProgramArguments</key>
    <array>
        <string>/bin/bash</string>
        <string>${START_WRAPPER}</string>
        <string>--config</string>
        <string>${CONFIG_DIR}/config.yaml</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>StandardOutPath</key>
    <string>${LOG_DIR}/launchd.out.log</string>
    <key>StandardErrorPath</key>
    <string>${LOG_DIR}/launchd.err.log</string>
    <key>EnvironmentVariables</key>
    <dict>
        <key>PATH</key>
        <string>/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin</string>
        <key>STX_JAVA_PROXY_HOME</key>
        <string>${SUPPORT_DIR}</string>
        <key>STX_JAVA_PROXY_SCRIPT</key>
        <string>${CAPABILITY_PROXY_SCRIPT}</string>
    </dict>
</dict>
</plist>
EOF

    launchctl bootout "gui/$(id -u)" "${LAUNCHD_PLIST_PATH}" 2>/dev/null || true
    if ! launchctl bootstrap "gui/$(id -u)" "${LAUNCHD_PLIST_PATH}" 2>/dev/null; then
        launchctl unload "${LAUNCHD_PLIST_PATH}" 2>/dev/null || true
        launchctl load -w "${LAUNCHD_PLIST_PATH}"
    fi

    SERVICE_MODE="launchd"
    log_info "launchd service created: ${LAUNCHD_PLIST_PATH}"
    log_info "launchd 服务已创建: ${LAUNCHD_PLIST_PATH}"
}

create_service() {
    SERVICE_MODE="manual"
    create_start_wrapper
    case "${OS_TYPE}" in
        linux) create_systemd_service ;;
        darwin) create_launchd_service ;;
        *)
            log_warn "No service manager integration for OS: ${OS_TYPE}"
            log_warn "当前操作系统无服务管理集成: ${OS_TYPE}"
            ;;
    esac
}

start_manual_agent() {
    mkdir -p "${LOG_DIR}"
    stop_manual_agent

    nohup /bin/bash "${START_WRAPPER}" --config "${CONFIG_DIR}/config.yaml" >> "${LOG_DIR}/agent.log" 2>&1 < /dev/null &
    local pid=$!
    echo "${pid}" > "${MANUAL_PID_FILE}"
    sleep 3

    if kill -0 "${pid}" 2>/dev/null; then
        log_warn "Agent is running in background process mode without service auto-restart (pid ${pid})"
        log_warn "Agent 已降级为后台进程运行，无服务自动重启能力（pid ${pid}）"
    else
        rm -f "${MANUAL_PID_FILE}" 2>/dev/null || true
        log_error "Failed to start Agent in background process mode"
        log_error "后台进程模式启动 Agent 失败"
        log_info "Check logs: tail -n 100 ${LOG_DIR}/agent.log"
        log_info "查看日志: tail -n 100 ${LOG_DIR}/agent.log"
        exit 1
    fi
}

start_agent() {
    log_step "Starting Agent service..."
    log_step "正在启动 Agent 服务..."

    if [ "${SERVICE_MODE}" = "manual" ]; then
        start_manual_agent
    else
    case "${OS_TYPE}" in
        linux)
            if ! command -v systemctl >/dev/null 2>&1; then
                log_warn "systemctl not available, please start Agent manually:"
                log_warn "systemctl 不可用，请手动启动 Agent:"
                log_info "  /bin/bash ${START_WRAPPER} --config ${CONFIG_DIR}/config.yaml"
                return 0
            fi
            if ! systemctl_do start "${SERVICE_NAME}"; then
                if ! systemd_available; then
                    log_warn "systemd start failed because the manager is unavailable; falling back to background process mode"
                    log_warn "systemd 管理器不可用导致启动失败；将降级为后台进程模式运行"
                    use_manual_service_mode
                    start_manual_agent
                else
                    log_error "Failed to start Agent service"
                    log_error "启动 Agent 服务失败"
                    if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
                        log_info "Check logs: journalctl --user -u ${SERVICE_NAME} -n 50"
                        log_info "查看日志: journalctl --user -u ${SERVICE_NAME} -n 50"
                    else
                        log_info "Check logs: journalctl -u ${SERVICE_NAME} -n 50"
                        log_info "查看日志: journalctl -u ${SERVICE_NAME} -n 50"
                    fi
                    exit 1
                fi
            else
                sleep 3
                if systemctl_do is-active --quiet "${SERVICE_NAME}"; then
                    log_info "Agent service started successfully"
                    log_info "Agent 服务启动成功"
                else
                    log_error "Failed to start Agent service"
                    log_error "启动 Agent 服务失败"
                    if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
                        log_info "Check logs: journalctl --user -u ${SERVICE_NAME} -n 50"
                        log_info "查看日志: journalctl --user -u ${SERVICE_NAME} -n 50"
                    else
                        log_info "Check logs: journalctl -u ${SERVICE_NAME} -n 50"
                        log_info "查看日志: journalctl -u ${SERVICE_NAME} -n 50"
                    fi
                    exit 1
                fi
            fi
            ;;
        darwin)
            if ! command -v launchctl >/dev/null 2>&1; then
                log_warn "launchctl not available, please start Agent manually:"
                log_warn "launchctl 不可用，请手动启动 Agent:"
                log_info "  /bin/bash ${START_WRAPPER} --config ${CONFIG_DIR}/config.yaml"
                return 0
            fi
            launchctl kickstart -k "gui/$(id -u)/${LAUNCHD_LABEL}" 2>/dev/null || true
            sleep 2
            if launchctl print "gui/$(id -u)/${LAUNCHD_LABEL}" >/dev/null 2>&1 || \
               launchctl list 2>/dev/null | grep -q "${LAUNCHD_LABEL}"; then
                log_info "Agent service started successfully"
                log_info "Agent 服务启动成功"
            else
                log_warn "Could not confirm launchd job; check logs under ${LOG_DIR}"
                log_warn "未能确认 launchd 任务状态，请查看 ${LOG_DIR} 下日志"
            fi
            ;;
        *)
            log_info "  /bin/bash ${START_WRAPPER} --config ${CONFIG_DIR}/config.yaml"
            ;;
    esac
    fi

    log_info "Waiting for Agent to register with Control Plane..."
    log_info "正在等待 Agent 向 Control Plane 注册..."
    sleep 2
}

print_summary() {
    echo ""
    echo -e "${GREEN}============================================${NC}"
    echo -e "${GREEN}  Installation Completed Successfully!${NC}"
    echo -e "${GREEN}  安装成功完成！${NC}"
    echo -e "${GREEN}============================================${NC}"
    echo ""
    echo -e "Agent home / Agent 主目录: ${INSTALL_DIR}"
    echo ""
    echo -e "${BLUE}Installation Details / 安装详情:${NC}"
    echo -e "  Binary:  ${BIN_DIR}/${AGENT_BINARY}"
    echo -e "  Config:  ${CONFIG_DIR}/config.yaml"
    echo -e "  Logs:    ${LOG_DIR}/agent.log"
    echo -e "  Proxy:   ${CAPABILITY_PROXY_JAR}"
    echo -e "  Script:  ${CAPABILITY_PROXY_SCRIPT}"
    if [ "${GRPC_TLS_ENABLED}" = "true" ]; then
        echo -e "  CA:      ${AGENT_CA_FILE}"
        echo -e "  TLS:     enabled (one-way)"
    else
        echo -e "  TLS:     disabled"
    fi
    echo ""
    echo -e "${BLUE}Useful Commands / 常用命令:${NC}"
    case "${OS_TYPE}" in
        linux)
            if [ "${SERVICE_MODE}" = "user" ]; then
                echo -e "  systemctl --user status ${SERVICE_NAME}"
                echo -e "  journalctl --user -u ${SERVICE_NAME} -f"
                echo -e "  systemctl --user restart ${SERVICE_NAME}"
                echo -e "  systemctl --user stop ${SERVICE_NAME}"
            elif [ "${SERVICE_MODE}" = "system" ]; then
                echo -e "  systemctl status ${SERVICE_NAME}"
                echo -e "  journalctl -u ${SERVICE_NAME} -f"
                echo -e "  systemctl restart ${SERVICE_NAME}"
                echo -e "  systemctl stop ${SERVICE_NAME}"
            else
                echo -e "  nohup /bin/bash ${START_WRAPPER} --config ${CONFIG_DIR}/config.yaml >> ${LOG_DIR}/agent.log 2>&1 &"
                echo -e "  kill \$(cat ${MANUAL_PID_FILE})"
            fi
            ;;
        darwin)
            if [ "${SERVICE_MODE}" = "manual" ]; then
                echo -e "  nohup /bin/bash ${START_WRAPPER} --config ${CONFIG_DIR}/config.yaml >> ${LOG_DIR}/agent.log 2>&1 &"
                echo -e "  kill \$(cat ${MANUAL_PID_FILE})"
            else
                echo -e "  launchctl print gui/\$(id -u)/${LAUNCHD_LABEL}"
                echo -e "  launchctl kickstart -k gui/\$(id -u)/${LAUNCHD_LABEL}"
                echo -e "  launchctl bootout gui/\$(id -u) ${LAUNCHD_PLIST_PATH}"
            fi
            ;;
    esac
    echo -e "  tail -f ${LOG_DIR}/agent.log"
    echo ""
    echo -e "  Uninstall / 卸载:"
    echo -e "    curl -sSL ${CONTROL_PLANE_ADDR}/api/v1/agent/uninstall.sh | bash -s -- --install-dir=${INSTALL_DIR} --remove-logs"
    echo ""
}

main() {
    echo ""
    echo -e "${BLUE}============================================${NC}"
    echo -e "${BLUE}  STX Agent Installation Script${NC}"
    echo -e "${BLUE}  STX Agent 安装脚本${NC}"
    echo -e "${BLUE}============================================${NC}"
    echo ""

    parse_args "$@"
    resolve_paths
    check_dependencies

    log_step "Detecting platform..."
    log_step "正在检测平台..."
    local arch
    OS_TYPE="$(detect_os)"
    arch="$(detect_arch)"
    log_info "Detected OS: ${OS_TYPE}, Architecture: ${arch}"
    log_info "检测到操作系统: ${OS_TYPE}, 架构: ${arch}"

    download_agent "${OS_TYPE}" "${arch}"
    download_support_assets
    download_ca
    install_agent
    install_support_assets
    create_service
    start_agent
    print_summary

    trap - EXIT
}

main "$@"
`
