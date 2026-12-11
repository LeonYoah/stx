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
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

var (
	stxJavaProxyVersionPattern = regexp.MustCompile(`^[0-9A-Za-z._-]+$`)
	previewSinkEpochPattern    = regexp.MustCompile(`^v[0-9]+$`)
)

type EndpointResolver func(ctx context.Context, requestOrigin string) (httpURL string, grpcAddr string)

type Handler struct {
	controlPlaneAddr       string
	agentBinaryDir         string
	stxJavaProxyJarPath    string
	stxJavaProxyScriptPath string
	grpcPort               string
	grpcExternalAddr       string
	heartbeatInterval      int
	tlsEnabled             bool
	caFile                 string
	endpointResolver       EndpointResolver
}

type HandlerConfig struct {
	ControlPlaneAddr       string
	AgentBinaryDir         string
	STXJavaProxyJarPath    string
	STXJavaProxyScriptPath string
	GRPCPort               string
	GRPCExternalAddr       string
	HeartbeatInterval      int
	TLSEnabled             bool
	CAFile                 string
	EndpointResolver       EndpointResolver
}

func NewHandler(cfg *HandlerConfig) *Handler {
	if cfg == nil {
		cfg = &HandlerConfig{}
	}

	if cfg.ControlPlaneAddr == "" {
		cfg.ControlPlaneAddr = config.Config.App.Addr
	}
	if cfg.AgentBinaryDir == "" {
		cfg.AgentBinaryDir = "./lib/agent"
	}
	if cfg.STXJavaProxyJarPath == "" {
		cfg.STXJavaProxyJarPath = filepath.Join("./lib", seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion))
	}
	if cfg.STXJavaProxyScriptPath == "" {
		cfg.STXJavaProxyScriptPath = filepath.Join("./scripts", seatunnelmeta.STXJavaProxyScriptFileName)
	}
	if cfg.GRPCPort == "" {
		cfg.GRPCPort = "50051"
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 10
	}

	return &Handler{
		controlPlaneAddr:       cfg.ControlPlaneAddr,
		agentBinaryDir:         cfg.AgentBinaryDir,
		stxJavaProxyJarPath:    cfg.STXJavaProxyJarPath,
		stxJavaProxyScriptPath: cfg.STXJavaProxyScriptPath,
		grpcPort:               cfg.GRPCPort,
		grpcExternalAddr:       strings.TrimSpace(cfg.GRPCExternalAddr),
		heartbeatInterval:      cfg.HeartbeatInterval,
		tlsEnabled:             cfg.TLSEnabled,
		caFile:                 cfg.CAFile,
		endpointResolver:       cfg.EndpointResolver,
	}
}

type ErrorResponse struct {
	ErrorMsg string `json:"error_msg"`
}

// @Tags agent
// @Produce text/x-shellscript
// @Success 200 {string} string "Install script"
// @Router /api/v1/agent/install.sh [get]
func (h *Handler) GetInstallScript(c *gin.Context) {
	var hostID uint64
	if hostIDStr := strings.TrimSpace(c.Query("host_id")); hostIDStr != "" {
		if parsed, err := strconv.ParseUint(hostIDStr, 10, 64); err == nil {
			hostID = parsed
		}
	}

	controlPlaneURL, grpcAddr := h.resolveScriptEndpoints(c)
	generator, err := NewInstallScriptGenerator(&InstallScriptConfig{
		ControlPlaneAddr:  controlPlaneURL,
		GRPCAddr:          grpcAddr,
		HeartbeatInterval: h.heartbeatInterval,
		TLSEnabled:        h.tlsEnabled,
		HostID:            hostID,
	})
	if err != nil {
		logger.Error(c.Request.Context(), "failed to create agent install script generator",
			zap.Uint64("host_id", hostID),
			zap.String("client_ip", c.ClientIP()),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, ErrorResponse{ErrorMsg: "Failed to generate install script"})
		return
	}

	script, err := generator.Generate()
	if err != nil {
		logger.Error(c.Request.Context(), "failed to generate agent install script",
			zap.Uint64("host_id", hostID),
			zap.String("client_ip", c.ClientIP()),
			zap.Error(err),
		)
		c.JSON(http.StatusInternalServerError, ErrorResponse{ErrorMsg: "Failed to generate install script"})
		return
	}

	logger.Info(c.Request.Context(), "agent install script generated",
		zap.Uint64("host_id", hostID),
		zap.String("client_ip", c.ClientIP()),
		zap.String("control_plane_url", controlPlaneURL),
		zap.String("grpc_addr", grpcAddr),
		zap.Bool("tls_enabled", h.tlsEnabled),
	)

	c.Header("Content-Type", "text/x-shellscript; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=install.sh")

	c.String(http.StatusOK, script)
}

var supportedArchitectures = map[string]map[string]string{
	"linux": {
		"amd64": "stx-agent-linux-amd64",
		"arm64": "stx-agent-linux-arm64",
	},
	"darwin": {
		"amd64": "stx-agent-darwin-amd64",
		"arm64": "stx-agent-darwin-arm64",
	},
}

// @Tags agent
// @Param os query string true "Operating system (linux, darwin)"
// @Param arch query string true "CPU architecture (amd64, arm64)"
// @Produce application/octet-stream
// @Success 200 {file} binary "Agent binary file"
// @Failure 400 {object} ErrorResponse "Invalid parameters"
// @Failure 404 {object} ErrorResponse "Binary not found"
// @Router /api/v1/agent/download [get]
func (h *Handler) DownloadAgent(c *gin.Context) {
	osType := strings.ToLower(c.Query("os"))
	arch := strings.ToLower(c.Query("arch"))

	if osType == "" || arch == "" {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), "缺少必需参数: os 和 arch", "Missing required parameters: os and arch"),
		})
		return
	}

	archMap, osSupported := supportedArchitectures[osType]
	if !osSupported {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), fmt.Sprintf("不支持的操作系统: %s. 支持: linux, darwin", osType), fmt.Sprintf("Unsupported operating system: %s. Supported: linux, darwin", osType)),
		})
		return
	}

	binaryName, archSupported := archMap[arch]
	if !archSupported {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), fmt.Sprintf("不支持的架构: %s. 支持: amd64, arm64", arch), fmt.Sprintf("Unsupported architecture: %s. Supported: amd64, arm64", arch)),
		})
		return
	}

	binaryPath := filepath.Join(h.agentBinaryDir, binaryName)

	if _, err := os.Stat(binaryPath); os.IsNotExist(err) && h.agentBinaryDir == "./lib/agent" {
		candidates := []string{
			filepath.Join("/opt/stx/lib/agent", binaryName),
			filepath.Join("/opt/stx/default-lib/agent", binaryName),
			filepath.Join("./default-lib/agent", binaryName),
			filepath.Join("../lib/agent", binaryName),
			filepath.Join("../../lib/agent", binaryName),
			filepath.Join("../../../lib/agent", binaryName),
		}
		for _, candidate := range candidates {
			if _, statErr := os.Stat(candidate); statErr == nil {
				binaryPath = candidate
				break
			}
		}
	}

	if _, err := os.Stat(binaryPath); os.IsNotExist(err) {
		logger.Warn(c.Request.Context(), "agent binary not found",
			zap.String("os", osType),
			zap.String("arch", arch),
			zap.String("path", binaryPath),
			zap.String("client_ip", c.ClientIP()),
		)
		c.JSON(http.StatusNotFound, ErrorResponse{
			ErrorMsg: fmt.Sprintf("Agent binary not found for %s-%s. Please contact administrator", osType, arch),
		})
		return
	}

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", binaryName))

	c.File(binaryPath)

	logger.Info(c.Request.Context(), "agent binary downloaded",
		zap.String("os", osType),
		zap.String("arch", arch),
		zap.String("path", binaryPath),
		zap.String("client_ip", c.ClientIP()),
	)
}

// @Tags agent
// @Produce application/x-pem-file
// @Success 200 {file} binary "CA certificate"
// @Failure 404 {object} ErrorResponse "TLS disabled or CA not found"
// @Router /api/v1/agent/ca.crt [get]
func (h *Handler) DownloadCA(c *gin.Context) {
	if !h.tlsEnabled {
		c.JSON(http.StatusNotFound, ErrorResponse{
			ErrorMsg: "gRPC TLS is not enabled on Control Plane / Control Plane 未启用 gRPC TLS",
		})
		return
	}
	if h.caFile == "" {
		c.JSON(http.StatusNotFound, ErrorResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), "未配置 CA 证书路径", "CA certificate path is not configured"),
		})
		return
	}
	if _, err := os.Stat(h.caFile); os.IsNotExist(err) {
		logger.Warn(c.Request.Context(), "gRPC CA certificate not found",
			zap.String("path", h.caFile),
			zap.String("client_ip", c.ClientIP()),
		)
		c.JSON(http.StatusNotFound, ErrorResponse{
			ErrorMsg: "CA certificate not found. Please contact administrator",
		})
		return
	}

	c.Header("Content-Type", "application/x-pem-file")
	c.Header("Content-Disposition", "attachment; filename=ca.crt")
	c.File(h.caFile)
	logger.Info(c.Request.Context(), "gRPC CA certificate downloaded",
		zap.String("path", h.caFile),
		zap.String("client_ip", c.ClientIP()),
	)
}

func (h *Handler) DownloadSTXJavaProxyJar(c *gin.Context) {
	h.serveSTXJavaProxyJar(c, c.Query("version"), false)
}

func (h *Handler) DownloadSTXJavaProxyEpochJar(c *gin.Context) {
	h.DownloadSTXJavaProxyEpochJarFor(c, c.Param("epoch"))
}

func (h *Handler) DownloadSTXJavaProxyEpochJarFor(c *gin.Context, epoch string) {
	epoch = strings.TrimSpace(epoch)
	switch epoch {
	case seatunnelmeta.STXJavaProxyEpochV2, seatunnelmeta.STXJavaProxyEpochV3:
		h.serveSTXJavaProxyJar(c, epoch, true)
	default:
		c.JSON(http.StatusBadRequest, ErrorResponse{
			ErrorMsg: "invalid stx-java-proxy jar epoch: only v2 and v3 are supported / 无效的 stx-java-proxy jar 代际：仅支持 v2 与 v3",
		})
	}
}

func (h *Handler) serveSTXJavaProxyJar(c *gin.Context, version string, strictEpoch bool) {
	assetPath, downloadName, err := h.resolveSTXJavaProxyJarAsset(version)
	if err != nil {
		c.JSON(http.StatusBadRequest, ErrorResponse{ErrorMsg: err.Error()})
		return
	}
	if strictEpoch {
		expected := seatunnelmeta.STXJavaProxyJarFileName(version)
		if downloadName != expected {
			h.serveStaticAssetDownload(
				c,
				filepath.Join(filepath.Dir(assetPath), expected),
				expected,
				"application/java-archive",
				"Capability proxy jar",
				"Capability proxy jar",
			)
			return
		}
	}
	h.serveStaticAssetDownload(
		c,
		assetPath,
		downloadName,
		"application/java-archive",
		"Capability proxy jar",
		"Capability proxy jar",
	)
}

func (h *Handler) DownloadSTXJavaProxyScript(c *gin.Context) {
	scriptPath := h.stxJavaProxyScriptPath
	if _, err := os.Stat(scriptPath); os.IsNotExist(err) && scriptPath == filepath.Join("./scripts", seatunnelmeta.STXJavaProxyScriptFileName) {
		candidates := []string{
			filepath.Join("/opt/stx/scripts", seatunnelmeta.STXJavaProxyScriptFileName),
			filepath.Join("./scripts", seatunnelmeta.STXJavaProxyScriptFileName),
			filepath.Join("../scripts", seatunnelmeta.STXJavaProxyScriptFileName),
			filepath.Join("../../scripts", seatunnelmeta.STXJavaProxyScriptFileName),
			filepath.Join("../../../scripts", seatunnelmeta.STXJavaProxyScriptFileName),
		}
		for _, candidate := range candidates {
			if _, statErr := os.Stat(candidate); statErr == nil {
				scriptPath = candidate
				break
			}
		}
	}
	h.serveStaticAssetDownload(
		c,
		scriptPath,
		seatunnelmeta.STXJavaProxyScriptFileName,
		"text/x-shellscript; charset=utf-8",
		"Capability proxy script",
		"Capability proxy script",
	)
}

func (h *Handler) resolveSTXJavaProxyJarAsset(version string) (string, string, error) {
	requestedVersion := strings.TrimSpace(version)
	defaultJarName := seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion)
	defaultExpectedPath := filepath.Join("./lib", defaultJarName)

	if requestedVersion == "" || requestedVersion == seatunnelmeta.DefaultSTXJavaProxyVersion {
		jarPath := h.stxJavaProxyJarPath
		if _, err := os.Stat(jarPath); os.IsNotExist(err) && jarPath == defaultExpectedPath {
			candidates := []string{
				filepath.Join("/opt/stx/lib", defaultJarName),
				filepath.Join("/opt/stx/default-lib", defaultJarName),
				filepath.Join("./default-lib", defaultJarName),
				filepath.Join("../lib", defaultJarName),
				filepath.Join("../../lib", defaultJarName),
				filepath.Join("../../../lib", defaultJarName),
			}
			for _, candidate := range candidates {
				if _, statErr := os.Stat(candidate); statErr == nil {
					jarPath = candidate
					break
				}
			}
		}
		return jarPath, filepath.Base(jarPath), nil
	}

	if !stxJavaProxyVersionPattern.MatchString(requestedVersion) {
		return "", "", fmt.Errorf("invalid version parameter: only letters, numbers, dot, underscore, and hyphen are allowed")
	}

	requestedJarName := seatunnelmeta.STXJavaProxyJarFileName(requestedVersion)
	baseDir := filepath.Dir(h.stxJavaProxyJarPath)
	versionedPath := filepath.Join(
		baseDir,
		requestedJarName,
	)
	relativePath, err := filepath.Rel(baseDir, versionedPath)
	if err != nil || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("invalid version parameter")
	}
	if _, err := os.Stat(versionedPath); err == nil {
		return versionedPath, filepath.Base(versionedPath), nil
	}

	if baseDir == "./lib" || baseDir == "/opt/stx/lib" {
		candidates := []string{
			filepath.Join("/opt/stx/lib", requestedJarName),
			filepath.Join("/opt/stx/default-lib", requestedJarName),
			filepath.Join("./default-lib", requestedJarName),
			filepath.Join("../lib", requestedJarName),
			filepath.Join("../../lib", requestedJarName),
			filepath.Join("../../../lib", requestedJarName),
		}
		for _, candidate := range candidates {
			if _, statErr := os.Stat(candidate); statErr == nil {
				return candidate, filepath.Base(candidate), nil
			}
		}
	}

	return h.stxJavaProxyJarPath, filepath.Base(h.stxJavaProxyJarPath), nil
}

func (h *Handler) DownloadPreviewSinkJar(c *gin.Context) {
	version := strings.TrimSpace(c.Query("version"))
	if version != "" && !stxJavaProxyVersionPattern.MatchString(version) {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), "无效的 preview sink 版本参数", "invalid version parameter: only letters, numbers, dot, underscore, and hyphen are allowed"),
		})
		return
	}
	candidates := seatunnelmeta.PreviewSinkJarCandidates(version)
	var fallbackPath string
	var fallbackName string
	for _, name := range candidates {
		assetPath, found := h.resolvePreviewSinkJarAsset(name)
		if found {
			h.serveStaticAssetDownload(
				c,
				assetPath,
				name,
				"application/java-archive",
				"Preview sink jar",
				"Preview sink jar",
			)
			return
		}
		if fallbackName == "" {
			fallbackPath = assetPath
			fallbackName = name
		}
	}
	if fallbackName == "" {
		fallbackName = seatunnelmeta.PreviewSinkDefaultJarName
		fallbackPath, _ = h.resolvePreviewSinkJarAsset(fallbackName)
	}
	h.serveStaticAssetDownload(
		c,
		fallbackPath,
		fallbackName,
		"application/java-archive",
		"Preview sink jar",
		"Preview sink jar",
	)
}

func (h *Handler) DownloadPreviewSinkEpochJar(c *gin.Context) {
	h.DownloadPreviewSinkEpochJarFor(c, c.Param("epoch"))
}

func (h *Handler) DownloadPreviewSinkEpochJarFor(c *gin.Context, epoch string) {
	trimmed := strings.TrimSpace(epoch)
	if !previewSinkEpochPattern.MatchString(trimmed) {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), "无效的 preview sink jar 代际参数", "invalid preview sink jar epoch"),
		})
		return
	}
	fileName := fmt.Sprintf(seatunnelmeta.PreviewSinkEpochJarPattern, trimmed)
	assetPath, _ := h.resolvePreviewSinkJarAsset(fileName)
	h.serveStaticAssetDownload(
		c,
		assetPath,
		fileName,
		"application/java-archive",
		"Preview sink jar",
		"Preview sink jar",
	)
}

func (h *Handler) resolvePreviewSinkJarAsset(fileName string) (string, bool) {
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	baseDir := filepath.Dir(strings.TrimSpace(h.stxJavaProxyJarPath))
	if baseDir == "" || baseDir == "." {
		baseDir = "./lib"
	}
	primary := filepath.Join(baseDir, cleanName)
	if info, err := os.Stat(primary); err == nil && !info.IsDir() {
		return primary, true
	}
	if baseDir == "./lib" || baseDir == "/opt/stx/lib" {
		fallbacks := []string{
			filepath.Join("/opt/stx/lib", cleanName),
			filepath.Join("/opt/stx/default-lib", cleanName),
			filepath.Join("./lib", cleanName),
			filepath.Join("./default-lib", cleanName),
			filepath.Join("../lib", cleanName),
			filepath.Join("../../lib", cleanName),
			filepath.Join("../../../lib", cleanName),
		}
		if exePath, err := os.Executable(); err == nil {
			fallbacks = append([]string{filepath.Join(filepath.Dir(exePath), "lib", cleanName)}, fallbacks...)
		}
		for _, candidate := range fallbacks {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, true
			}
		}
	}
	return primary, false
}

func (h *Handler) serveStaticAssetDownload(
	c *gin.Context,
	assetPath string,
	downloadName string,
	contentType string,
	logLabel string,
	errorLabel string,
) {
	if _, err := os.Stat(assetPath); os.IsNotExist(err) {
		logger.Warn(c.Request.Context(), "agent support asset not found",
			zap.String("asset", logLabel),
			zap.String("path", assetPath),
			zap.String("client_ip", c.ClientIP()),
		)
		c.JSON(http.StatusNotFound, ErrorResponse{
			ErrorMsg: fmt.Sprintf("%s not found. Please contact administrator", errorLabel),
		})
		return
	}

	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", downloadName))
	c.File(assetPath)

	logger.Info(c.Request.Context(), "agent support asset downloaded",
		zap.String("asset", logLabel),
		zap.String("path", assetPath),
		zap.String("client_ip", c.ClientIP()),
	)
}

func (h *Handler) resolveScriptEndpoints(c *gin.Context) (string, string) {
	controlPlaneURL := h.getControlPlaneURL()
	grpcAddr := h.getGRPCAddr()
	if h.endpointResolver != nil && c != nil {
		resolvedHTTP, resolvedGRPC := h.endpointResolver(c.Request.Context(), extractRequestOrigin(c.Request))
		if strings.TrimSpace(resolvedHTTP) != "" {
			controlPlaneURL = strings.TrimRight(strings.TrimSpace(resolvedHTTP), "/")
		}
		if strings.TrimSpace(resolvedGRPC) != "" {
			grpcAddr = strings.TrimSpace(resolvedGRPC)
		}
	}
	return controlPlaneURL, grpcAddr
}

func extractRequestOrigin(req *http.Request) string {
	if req == nil {
		return ""
	}
	host := strings.TrimSpace(req.Header.Get("X-Forwarded-Host"))
	if idx := strings.Index(host, ","); idx >= 0 {
		host = strings.TrimSpace(host[:idx])
	}
	if host == "" {
		host = strings.TrimSpace(req.Header.Get("X-Original-Host"))
	}
	if host == "" {
		host = strings.TrimSpace(req.Host)
	}
	if host == "" {
		return ""
	}
	proto := strings.TrimSpace(req.Header.Get("X-Forwarded-Proto"))
	if idx := strings.Index(proto, ","); idx >= 0 {
		proto = strings.TrimSpace(proto[:idx])
	}
	if proto != "http" && proto != "https" {
		if req.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	return proto + "://" + host
}

func (h *Handler) getControlPlaneURL() string {
	addr := strings.TrimRight(strings.TrimSpace(h.controlPlaneAddr), "/")
	if addr == "" {
		addr = "localhost:8080"
	}
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	return addr
}

func (h *Handler) getGRPCAddr() string {
	if h.grpcExternalAddr != "" {
		return h.grpcExternalAddr
	}
	raw := strings.TrimSpace(h.controlPlaneAddr)
	if raw == "" {
		return fmt.Sprintf(":%s", h.grpcPort)
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "http://" + raw
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" {
		return net.JoinHostPort(parsed.Hostname(), h.grpcPort)
	}
	addr := strings.TrimPrefix(strings.TrimPrefix(h.controlPlaneAddr, "http://"), "https://")
	if idx := strings.Index(addr, "/"); idx != -1 {
		addr = addr[:idx]
	}
	if idx := strings.Index(addr, ":"); idx != -1 {
		addr = addr[:idx]
	}
	return fmt.Sprintf("%s:%s", addr, h.grpcPort)
}

const uninstallScriptTemplate = `#!/bin/bash

set -e

DEFAULT_INSTALL_DIR="$HOME/.stx/agent"
INSTALL_DIR=""
AGENT_BINARY="stx-agent"
SERVICE_NAME="stx-agent"
LAUNCHD_LABEL="org.apache.stx.${SERVICE_NAME}"

BIN_DIR=""
CONFIG_DIR=""
LOG_DIR=""
SUPPORT_LIB_DIR=""
SUPPORT_SCRIPT_DIR=""
START_WRAPPER=""
SYSTEMD_UNIT_PATH=""
LAUNCHD_PLIST_PATH=""
MANUAL_PID_FILE=""
USE_SYSTEMD_USER=0

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

log_info() { echo -e "${GREEN}[INFO]${NC} $1"; }
log_warn() { echo -e "${YELLOW}[WARN]${NC} $1"; }
log_error() { echo -e "${RED}[ERROR]${NC} $1"; }

expand_path() {
    local raw="$1"
    local tilde_slash='~/'
    local home_var='$HOME'
    local home_brace='${HOME}'
    raw="${raw%\"}"; raw="${raw#\"}"
    raw="${raw%\'}"; raw="${raw#\'}"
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

print_usage() {
    cat << EOF
Usage: bash uninstall.sh [OPTIONS]
用法: bash uninstall.sh [选项]

Options / 选项:
  --install-dir=DIR   Agent home directory (default: ${DEFAULT_INSTALL_DIR})
                      Agent 主目录（默认: ${DEFAULT_INSTALL_DIR}）
  --remove-logs       Also remove log files / 同时移除日志文件
  -h, --help          Show this help / 显示帮助
EOF
}

resolve_paths() {
    if [ -z "${INSTALL_DIR}" ]; then
        INSTALL_DIR="${DEFAULT_INSTALL_DIR}"
    fi
    INSTALL_DIR="$(expand_path "${INSTALL_DIR}")"
    BIN_DIR="${INSTALL_DIR}/bin"
    CONFIG_DIR="${INSTALL_DIR}/etc"
    LOG_DIR="${INSTALL_DIR}/logs"
    SUPPORT_LIB_DIR="${INSTALL_DIR}/lib"
    SUPPORT_SCRIPT_DIR="${INSTALL_DIR}/scripts"
    START_WRAPPER="${BIN_DIR}/${AGENT_BINARY}-start.sh"
    MANUAL_PID_FILE="${LOG_DIR}/${SERVICE_NAME}.pid"
    LAUNCHD_PLIST_PATH="${HOME}/Library/LaunchAgents/${LAUNCHD_LABEL}.plist"
    if [ "$(id -u)" -eq 0 ]; then
        USE_SYSTEMD_USER=0
        SYSTEMD_UNIT_PATH="/etc/systemd/system/${SERVICE_NAME}.service"
    else
        USE_SYSTEMD_USER=1
        SYSTEMD_UNIT_PATH="${HOME}/.config/systemd/user/${SERVICE_NAME}.service"
    fi
}

systemctl_do() {
    if [ "${USE_SYSTEMD_USER}" -eq 1 ]; then
        systemctl --user "$@"
    else
        systemctl "$@"
    fi
}

stop_java_proxy() {
    log_info "Stopping stx-java-proxy..."
    log_info "正在停止 stx-java-proxy..."

    local state_dir="${LOG_DIR}/stx-java-proxy"
    local pid_file="${state_dir}/service.pid"
    local port_file="${state_dir}/service.port"
    local pid=""
    local port="18080"

    if [ -f "${pid_file}" ]; then
        pid=$(tr -d '[:space:]' < "${pid_file}" 2>/dev/null || true)
    fi
    if [ -f "${port_file}" ]; then
        port=$(tr -d '[:space:]' < "${port_file}" 2>/dev/null || true)
    fi

    if [ -n "${pid}" ]; then
        kill "${pid}" 2>/dev/null || true
        sleep 1
        if kill -0 "${pid}" 2>/dev/null; then
            kill -9 "${pid}" 2>/dev/null || true
        fi
        log_info "stx-java-proxy pid ${pid} stopped / 已停止 stx-java-proxy 进程 ${pid}"
    fi

    if command -v lsof >/dev/null 2>&1 && [ -n "${port}" ]; then
        local listener
        for listener in $(lsof -ti TCP:"${port}" -sTCP:LISTEN 2>/dev/null || true); do
            local cmdline=""
            if [ -r "/proc/${listener}/cmdline" ]; then
                cmdline=$(tr '\0' ' ' < "/proc/${listener}/cmdline" 2>/dev/null || true)
            elif command -v ps >/dev/null 2>&1; then
                cmdline=$(ps -ww -p "${listener}" -o command= 2>/dev/null || true)
            fi
            if printf '%s' "${cmdline}" | grep -q -e 'StxJavaProxyApplication' -e 'stx-java-proxy'; then
                kill "${listener}" 2>/dev/null || true
                log_info "Stopped leftover stx-java-proxy listener pid=${listener} port=${port}"
                log_info "已停止残留 stx-java-proxy 监听 pid=${listener} port=${port}"
            fi
        done
    fi
    rm -f "${pid_file}" 2>/dev/null || true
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
            log_info "Background Agent process stopped / 后台 Agent 进程已停止"
        fi
    fi
    rm -f "${MANUAL_PID_FILE}" 2>/dev/null || true
}

stop_agent() {
    log_info "Stopping Agent service..."
    log_info "正在停止 Agent 服务..."

    local os_type
    os_type=$(uname -s | tr '[:upper:]' '[:lower:]')
    case "${os_type}" in
        linux)
            if command -v systemctl >/dev/null 2>&1; then
                if systemctl_do is-active --quiet "${SERVICE_NAME}" 2>/dev/null; then
                    systemctl_do stop "${SERVICE_NAME}"
                    log_info "Agent service stopped / Agent 服务已停止"
                else
                    log_info "Agent service is not running / Agent 服务未运行"
                fi
            fi
            stop_manual_agent
            ;;
        darwin)
            if [ -f "${LAUNCHD_PLIST_PATH}" ] && command -v launchctl >/dev/null 2>&1; then
                launchctl bootout "gui/$(id -u)" "${LAUNCHD_PLIST_PATH}" 2>/dev/null || true
                launchctl unload "${LAUNCHD_PLIST_PATH}" 2>/dev/null || true
                log_info "launchd job stopped / launchd 任务已停止"
            else
                log_info "launchd plist not found / 未找到 launchd plist"
            fi
            ;;
    esac
}

remove_service() {
    log_info "Removing service definition..."
    log_info "正在移除服务定义..."

    local os_type
    os_type=$(uname -s | tr '[:upper:]' '[:lower:]')
    case "${os_type}" in
        linux)
            if [ -f "${SYSTEMD_UNIT_PATH}" ]; then
                systemctl_do disable "${SERVICE_NAME}" 2>/dev/null || true
                rm -f "${SYSTEMD_UNIT_PATH}"
                systemctl_do daemon-reload 2>/dev/null || true
                log_info "Systemd unit removed: ${SYSTEMD_UNIT_PATH}"
                log_info "Systemd unit 已移除: ${SYSTEMD_UNIT_PATH}"
            else
                log_info "Systemd unit not found / 未找到 systemd unit"
            fi
            if [ -f "/etc/systemd/system/${SERVICE_NAME}.service" ] && [ "${SYSTEMD_UNIT_PATH}" != "/etc/systemd/system/${SERVICE_NAME}.service" ]; then
                rm -f "/etc/systemd/system/${SERVICE_NAME}.service"
                systemctl daemon-reload 2>/dev/null || true
            fi
            ;;
        darwin)
            if [ -f "${LAUNCHD_PLIST_PATH}" ]; then
                rm -f "${LAUNCHD_PLIST_PATH}"
                log_info "launchd plist removed: ${LAUNCHD_PLIST_PATH}"
                log_info "launchd plist 已移除: ${LAUNCHD_PLIST_PATH}"
            else
                log_info "launchd plist not found / 未找到 launchd plist"
            fi
            ;;
    esac
}

remove_files() {
    local remove_logs_flag=$1

    log_info "Removing Agent files under ${INSTALL_DIR}..."
    log_info "正在移除 ${INSTALL_DIR} 下的 Agent 文件..."

    rm -f "${BIN_DIR}/${AGENT_BINARY}" 2>/dev/null || true
    rm -f "${START_WRAPPER}" 2>/dev/null || true
    rm -rf "${CONFIG_DIR}" 2>/dev/null || true
    rm -rf "${SUPPORT_LIB_DIR}" 2>/dev/null || true
    rm -rf "${SUPPORT_SCRIPT_DIR}" 2>/dev/null || true

    if [ "${remove_logs_flag}" = "yes" ]; then
        rm -rf "${LOG_DIR}" 2>/dev/null || true
        log_info "Log directory removed / 日志目录已移除"
    else
        log_info "Keeping log files at ${LOG_DIR} / 保留日志于 ${LOG_DIR}"
    fi

    rmdir "${BIN_DIR}" 2>/dev/null || true
    rmdir "${INSTALL_DIR}" 2>/dev/null || true

    rm -f "/usr/local/bin/${AGENT_BINARY}" 2>/dev/null || true
    rm -f "/usr/local/bin/${AGENT_BINARY}-start.sh" 2>/dev/null || true
    if [ "${remove_logs_flag}" = "yes" ]; then
        rm -rf "/var/log/${SERVICE_NAME}" 2>/dev/null || true
        rm -rf "/etc/stx-agent" 2>/dev/null || true
        rm -rf "/usr/local/lib/stx-agent" 2>/dev/null || true
    fi
}

main() {
    local remove_logs_flag="no"

    while [ $# -gt 0 ]; do
        case "$1" in
            --install-dir=*)
                INSTALL_DIR="${1#*=}"
                ;;
            --install-dir)
                shift
                if [ $# -eq 0 ]; then
                    log_error "--install-dir requires a value / --install-dir 需要参数值"
                    exit 1
                fi
                INSTALL_DIR="$1"
                ;;
            --remove-logs)
                remove_logs_flag="yes"
                ;;
            --host-id=*)
                ;;
            --host-id)
                shift
                ;;
            --auth-token=*|--control-plane-addr=*|--grpc-port=*)
                ;;
            --auth-token|--control-plane-addr|--grpc-port)
                shift
                ;;
            --force|--dry-run)
                ;;
            -h|--help)
                print_usage
                exit 0
                ;;
            *)
                log_error "Unknown option: $1 / 未知选项: $1"
                print_usage
                exit 1
                ;;
        esac
        shift
    done

    resolve_paths

    log_info "=========================================="
    log_info "STX Agent Uninstall Script"
    log_info "STX Agent 卸载脚本"
    log_info "Agent home: ${INSTALL_DIR}"
    log_info "=========================================="

    stop_java_proxy
    stop_agent
    remove_service
    remove_files "${remove_logs_flag}"

    log_info "=========================================="
    log_info "Uninstallation completed successfully!"
    log_info "卸载成功完成！"
    log_info "=========================================="
}

main "$@"
`

// @Tags agent
// @Produce text/x-shellscript
// @Success 200 {string} string "Uninstall script"
// @Router /api/v1/agent/uninstall.sh [get]
func (h *Handler) GetUninstallScript(c *gin.Context) {
	c.Header("Content-Type", "text/x-shellscript; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=uninstall.sh")

	c.String(http.StatusOK, uninstallScriptTemplate)
}
