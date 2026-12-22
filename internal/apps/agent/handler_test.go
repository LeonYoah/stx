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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
	"github.com/gin-gonic/gin"
)

func setupTestRouter(handler *Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/v1/agent/install.sh", handler.GetInstallScript)
	r.GET("/api/v1/agent/ca.crt", handler.DownloadCA)
	r.GET("/api/v1/agent/download", handler.DownloadAgent)
	r.GET("/api/v1/agent/assets/stx-java-proxy.jar", handler.DownloadSTXJavaProxyJar)
	r.GET("/api/v1/agent/assets/stx-java-proxy-v2.jar", func(c *gin.Context) {
		handler.DownloadSTXJavaProxyEpochJarFor(c, "v2")
	})
	r.GET("/api/v1/agent/assets/stx-java-proxy-v3.jar", func(c *gin.Context) {
		handler.DownloadSTXJavaProxyEpochJarFor(c, "v3")
	})
	r.GET("/api/v1/agent/assets/stx-java-proxy.sh", handler.DownloadSTXJavaProxyScript)
	r.GET("/api/v1/agent/assets/stx-preview-sink.jar", handler.DownloadPreviewSinkJar)
	r.GET("/api/v1/agent/assets/stx-preview-sink-v2.jar", func(c *gin.Context) {
		handler.DownloadPreviewSinkEpochJarFor(c, "v2")
	})
	r.GET("/api/v1/agent/assets/stx-preview-sink-v3.jar", func(c *gin.Context) {
		handler.DownloadPreviewSinkEpochJarFor(c, "v3")
	})
	r.GET("/api/v1/agent/assets/stx-preview-sink-epoch/:epoch", handler.DownloadPreviewSinkEpochJar)
	return r
}

// TestNewHandler tests the Handler creation with various configurations.
// TestNewHandler 测试使用各种配置创建 Handler。
func TestNewHandler(t *testing.T) {
	// Test with nil config (should use defaults)
	// 使用 nil 配置测试（应使用默认值）
	h := NewHandler(nil)
	if h == nil {
		t.Fatal("Expected non-nil handler")
	}
	if h.agentBinaryDir != "./lib/agent" {
		t.Errorf("Expected default binary dir './lib/agent', got '%s'", h.agentBinaryDir)
	}
	expectedDefaultJarPath := filepath.Join("./lib", seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion))
	if h.stxJavaProxyJarPath != expectedDefaultJarPath {
		t.Errorf("Expected default stx-java-proxy jar path %q, got %q", expectedDefaultJarPath, h.stxJavaProxyJarPath)
	}
	expectedDefaultScriptPath := filepath.Join("./scripts", seatunnelmeta.STXJavaProxyScriptFileName)
	if h.stxJavaProxyScriptPath != expectedDefaultScriptPath {
		t.Errorf("Expected default stx-java-proxy script path %q, got %q", expectedDefaultScriptPath, h.stxJavaProxyScriptPath)
	}
	if h.grpcPort != "50051" {
		t.Errorf("Expected default gRPC port '50051', got '%s'", h.grpcPort)
	}

	// Test with custom config
	// 使用自定义配置测试
	customConfig := &HandlerConfig{
		ControlPlaneAddr:       "http://custom-host:8080",
		AgentBinaryDir:         "/custom/path",
		STXJavaProxyJarPath:    "/custom/lib/stx-java-proxy-v2.jar",
		STXJavaProxyScriptPath: "/custom/scripts/stx-java-proxy.sh",
		GRPCPort:               "50052",
	}
	h2 := NewHandler(customConfig)
	if h2.controlPlaneAddr != "http://custom-host:8080" {
		t.Errorf("Expected custom control plane addr, got '%s'", h2.controlPlaneAddr)
	}
	if h2.agentBinaryDir != "/custom/path" {
		t.Errorf("Expected custom binary dir '/custom/path', got '%s'", h2.agentBinaryDir)
	}
	if h2.stxJavaProxyJarPath != "/custom/lib/stx-java-proxy-v2.jar" {
		t.Errorf("Expected custom stx-java-proxy jar path, got '%s'", h2.stxJavaProxyJarPath)
	}
	if h2.stxJavaProxyScriptPath != "/custom/scripts/stx-java-proxy.sh" {
		t.Errorf("Expected custom stx-java-proxy script path, got '%s'", h2.stxJavaProxyScriptPath)
	}
	if h2.grpcPort != "50052" {
		t.Errorf("Expected custom gRPC port '50052', got '%s'", h2.grpcPort)
	}
}

// TestDownloadCA_TLSDisabled returns 404 when Control Plane TLS is off.
// TestDownloadCA_TLSDisabled 在 Control Plane 未开 TLS 时返回 404。
func TestDownloadCA_TLSDisabled(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		TLSEnabled: false,
		CAFile:     "/tmp/does-not-matter.crt",
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/ca.crt", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestDownloadCA_Success serves the CA PEM when TLS is enabled and the file exists.
// TestDownloadCA_Success 在 TLS 开启且 CA 文件存在时返回 PEM。
func TestDownloadCA_Success(t *testing.T) {
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.crt")
	caPEM := []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")
	if err := os.WriteFile(caPath, caPEM, 0o644); err != nil {
		t.Fatal(err)
	}

	handler := NewHandler(&HandlerConfig{
		TLSEnabled: true,
		CAFile:     caPath,
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/ca.crt", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/x-pem-file") {
		t.Errorf("unexpected content type: %s", ct)
	}
	if !strings.Contains(w.Body.String(), "BEGIN CERTIFICATE") {
		t.Errorf("expected PEM body, got %q", w.Body.String())
	}
}

// TestGetInstallScript_TLSEnabled embeds CA download into the install script.
// TestGetInstallScript_TLSEnabled 验证安装脚本在 TLS 开启时包含 CA 下载。
func TestGetInstallScript_TLSEnabled(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		ControlPlaneAddr: "http://test-server:8080",
		GRPCPort:         "50051",
		TLSEnabled:       true,
		CAFile:           "/etc/stx/certs/ca.crt",
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/install.sh", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{`GRPC_TLS_ENABLED="true"`, "/api/v1/agent/ca.crt", "enabled: true"} {
		if !strings.Contains(body, want) {
			t.Errorf("install script missing %q", want)
		}
	}
}

// TestGetInstallScript tests the install script endpoint.
// TestGetInstallScript 测试安装脚本端点。
// Requirements: 2.1 - Returns shell script with auto-detection logic.
func TestGetInstallScript(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		ControlPlaneAddr: "http://test-server:8080",
		GRPCPort:         "50051",
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/install.sh", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Verify status code
	// 验证状态码
	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	// Verify content type
	// 验证内容类型
	contentType := w.Header().Get("Content-Type")
	if !strings.Contains(contentType, "text/x-shellscript") {
		t.Errorf("Expected content type 'text/x-shellscript', got '%s'", contentType)
	}

	// Verify content disposition
	// 验证内容处置
	contentDisposition := w.Header().Get("Content-Disposition")
	if !strings.Contains(contentDisposition, "install.sh") {
		t.Errorf("Expected content disposition with 'install.sh', got '%s'", contentDisposition)
	}

	// Verify script content contains key elements
	// 验证脚本内容包含关键元素
	body := w.Body.String()

	// Check for shebang
	// 检查 shebang
	if !strings.HasPrefix(body, "#!/bin/bash") {
		t.Error("Expected script to start with '#!/bin/bash'")
	}

	// Check for Control Plane address
	// 检查 Control Plane 地址
	if !strings.Contains(body, "http://test-server:8080") {
		t.Error("Expected script to contain Control Plane address")
	}

	// Check for gRPC address
	// 检查 gRPC 地址
	if !strings.Contains(body, "test-server:50051") {
		t.Error("Expected script to contain gRPC address")
	}

	// Check for OS detection function
	// 检查操作系统检测函数
	if !strings.Contains(body, "detect_os") {
		t.Error("Expected script to contain OS detection function")
	}

	// Check for architecture detection function
	// 检查架构检测函数
	if !strings.Contains(body, "detect_arch") {
		t.Error("Expected script to contain architecture detection function")
	}

	// Check for systemd service creation
	// 检查 systemd 服务创建
	if !strings.Contains(body, "systemd") {
		t.Error("Expected script to contain systemd service creation")
	}

	// Check for cleanup function (Requirements 2.6)
	// 检查清理函数（需求 2.6）
	if !strings.Contains(body, "cleanup") {
		t.Error("Expected script to contain cleanup function")
	}

	if !strings.Contains(body, "CAPABILITY_PROXY_VERSION=\""+seatunnelmeta.DefaultSTXJavaProxyVersion+"\"") {
		t.Error("Expected script to contain stx-java-proxy version variable")
	}

	if !strings.Contains(body, "CAPABILITY_PROXY_EPOCHS=\""+strings.Join(seatunnelmeta.STXJavaProxyEpochs(), " ")+"\"") {
		t.Error("Expected script to contain stx-java-proxy epochs variable")
	}

	if !strings.Contains(body, "/api/v1/agent/assets/stx-java-proxy.jar?version=${epoch}") {
		t.Error("Expected script to contain stx-java-proxy jar download URL")
	}

	if !strings.Contains(body, "/api/v1/agent/assets/stx-java-proxy.sh") {
		t.Error("Expected script to contain stx-java-proxy script download URL")
	}
}

// TestDownloadAgentMissingParams tests download with missing parameters.
// TestDownloadAgentMissingParams 测试缺少参数的下载。
func TestDownloadAgentMissingParams(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		AgentBinaryDir: "./test-binaries",
	})
	router := setupTestRouter(handler)

	testCases := []struct {
		name     string
		url      string
		expected string
	}{
		{
			name:     "Missing both parameters",
			url:      "/api/v1/agent/download",
			expected: "缺少必需参数",
		},
		{
			name:     "Missing arch parameter",
			url:      "/api/v1/agent/download?os=linux",
			expected: "缺少必需参数",
		},
		{
			name:     "Missing os parameter",
			url:      "/api/v1/agent/download?arch=amd64",
			expected: "缺少必需参数",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest("GET", tc.url, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != http.StatusBadRequest {
				t.Errorf("Expected status 400, got %d", w.Code)
			}

			var resp ErrorResponse
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("Failed to parse response: %v", err)
			}

			if !strings.Contains(resp.ErrorMsg, tc.expected) {
				t.Errorf("Expected error message to contain '%s', got '%s'", tc.expected, resp.ErrorMsg)
			}
		})
	}
}

// TestDownloadAgentUnsupportedOS tests download with unsupported OS.
// TestDownloadAgentUnsupportedOS 测试不支持的操作系统的下载。
func TestDownloadAgentUnsupportedOS(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		AgentBinaryDir: "./test-binaries",
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/download?os=windows&arch=amd64", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected status 400, got %d", w.Code)
	}

	var resp ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if !strings.Contains(resp.ErrorMsg, "不支持的操作系统") {
		t.Errorf("Expected error about unsupported OS, got '%s'", resp.ErrorMsg)
	}
}

// TestDownloadAgentUnsupportedArch tests download with unsupported architecture.
// TestDownloadAgentUnsupportedArch 测试不支持的架构的下载。
func TestDownloadAgentUnsupportedArch(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		AgentBinaryDir: "./test-binaries",
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/download?os=linux&arch=386", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected status 400, got %d", w.Code)
	}

	var resp ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if !strings.Contains(resp.ErrorMsg, "不支持的架构") {
		t.Errorf("Expected error about unsupported architecture, got '%s'", resp.ErrorMsg)
	}
}

// TestDownloadAgentBinaryNotFound tests download when binary file doesn't exist.
// TestDownloadAgentBinaryNotFound 测试二进制文件不存在时的下载。
func TestDownloadAgentBinaryNotFound(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		AgentBinaryDir: "./non-existent-dir",
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/download?os=linux&arch=amd64", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("Expected status 404, got %d", w.Code)
	}

	var resp ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if !strings.Contains(resp.ErrorMsg, "not found") {
		t.Errorf("Expected error about binary not found, got '%s'", resp.ErrorMsg)
	}
}

// TestDownloadAgentSuccess tests successful binary download.
// TestDownloadAgentSuccess 测试成功的二进制下载。
// Requirements: 2.2 - Downloads Agent binary for specified OS and architecture.
func TestDownloadAgentSuccess(t *testing.T) {
	// Create temporary directory with test binary
	// 创建带有测试二进制文件的临时目录
	tempDir, err := os.MkdirTemp("", "agent-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Create test binary file
	// 创建测试二进制文件
	testBinaryContent := []byte("test binary content")
	testBinaryPath := filepath.Join(tempDir, "stx-agent-linux-amd64")
	if err := os.WriteFile(testBinaryPath, testBinaryContent, 0755); err != nil {
		t.Fatalf("Failed to create test binary: %v", err)
	}

	handler := NewHandler(&HandlerConfig{
		AgentBinaryDir: tempDir,
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/download?os=linux&arch=amd64", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	// Verify content type
	// 验证内容类型
	contentType := w.Header().Get("Content-Type")
	if !strings.Contains(contentType, "application/octet-stream") {
		t.Errorf("Expected content type 'application/octet-stream', got '%s'", contentType)
	}

	// Verify content disposition
	// 验证内容处置
	contentDisposition := w.Header().Get("Content-Disposition")
	if !strings.Contains(contentDisposition, "stx-agent-linux-amd64") {
		t.Errorf("Expected content disposition with 'stx-agent-linux-amd64', got '%s'", contentDisposition)
	}

	// Verify content
	// 验证内容
	if w.Body.String() != string(testBinaryContent) {
		t.Error("Downloaded content doesn't match expected binary content")
	}
}

func TestDownloadSTXJavaProxyJarSuccess(t *testing.T) {
	tempDir := t.TempDir()
	jarPath := filepath.Join(tempDir, seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion))
	expectedContent := []byte("proxy-jar")
	if err := os.WriteFile(jarPath, expectedContent, 0o644); err != nil {
		t.Fatalf("Failed to create proxy jar: %v", err)
	}

	handler := NewHandler(&HandlerConfig{
		STXJavaProxyJarPath: jarPath,
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-java-proxy.jar", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion)) {
		t.Fatalf("Expected jar attachment header, got %q", w.Header().Get("Content-Disposition"))
	}
	if w.Body.String() != string(expectedContent) {
		t.Fatalf("Unexpected jar content: %q", w.Body.String())
	}
}

func TestDownloadSTXJavaProxyJarFallsBackToDefaultVersion(t *testing.T) {
	tempDir := t.TempDir()
	defaultJarPath := filepath.Join(tempDir, seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion))
	expectedContent := []byte("fallback-jar")
	if err := os.WriteFile(defaultJarPath, expectedContent, 0o644); err != nil {
		t.Fatalf("Failed to create default proxy jar: %v", err)
	}

	handler := NewHandler(&HandlerConfig{
		STXJavaProxyJarPath: defaultJarPath,
	})
	router := setupTestRouter(handler)

	// 请求 3.x 代际但本地无 v3 jar 时，回退到默认 v2。
	// When the v3 jar is absent, fall back to the default v2 asset.
	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-java-proxy.jar?version=3.0.0", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion)) {
		t.Fatalf("Expected fallback jar attachment header, got %q", w.Header().Get("Content-Disposition"))
	}
	if w.Body.String() != string(expectedContent) {
		t.Fatalf("Unexpected fallback jar content: %q", w.Body.String())
	}
}

func TestDownloadSTXJavaProxyJarServesV3Epoch(t *testing.T) {
	tempDir := t.TempDir()
	defaultJarPath := filepath.Join(tempDir, seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion))
	v3JarPath := filepath.Join(tempDir, seatunnelmeta.STXJavaProxyJarFileName("3.0.0"))
	if err := os.WriteFile(defaultJarPath, []byte("v2-jar"), 0o644); err != nil {
		t.Fatalf("Failed to create default proxy jar: %v", err)
	}
	if err := os.WriteFile(v3JarPath, []byte("v3-jar"), 0o644); err != nil {
		t.Fatalf("Failed to create v3 proxy jar: %v", err)
	}

	handler := NewHandler(&HandlerConfig{
		STXJavaProxyJarPath: defaultJarPath,
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-java-proxy.jar?version=v3", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "stx-java-proxy-v3.jar") {
		t.Fatalf("Expected v3 jar attachment header, got %q", w.Header().Get("Content-Disposition"))
	}
	if w.Body.String() != "v3-jar" {
		t.Fatalf("Unexpected v3 jar content: %q", w.Body.String())
	}
}

// TestDownloadSTXJavaProxyEpochJarByFilename 覆盖 DEF-R2-1：文件名路径 /assets/stx-java-proxy-v{2,3}.jar 可下载。
// TestDownloadSTXJavaProxyEpochJarByFilename covers DEF-R2-1: filename paths /assets/stx-java-proxy-v{2,3}.jar are downloadable.
func TestDownloadSTXJavaProxyEpochJarByFilename(t *testing.T) {
	tempDir := t.TempDir()
	v2Path := filepath.Join(tempDir, "stx-java-proxy-v2.jar")
	v3Path := filepath.Join(tempDir, "stx-java-proxy-v3.jar")
	if err := os.WriteFile(v2Path, []byte("epoch-v2"), 0o644); err != nil {
		t.Fatalf("write v2 jar: %v", err)
	}
	if err := os.WriteFile(v3Path, []byte("epoch-v3"), 0o644); err != nil {
		t.Fatalf("write v3 jar: %v", err)
	}

	handler := NewHandler(&HandlerConfig{STXJavaProxyJarPath: v2Path})
	router := setupTestRouter(handler)

	for _, tc := range []struct {
		path string
		body string
		name string
	}{
		{"/api/v1/agent/assets/stx-java-proxy-v2.jar", "epoch-v2", "stx-java-proxy-v2.jar"},
		{"/api/v1/agent/assets/stx-java-proxy-v3.jar", "epoch-v3", "stx-java-proxy-v3.jar"},
	} {
		req, _ := http.NewRequest("GET", tc.path, nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d body=%s", tc.path, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Header().Get("Content-Disposition"), tc.name) {
			t.Fatalf("%s: expected disposition %s, got %q", tc.path, tc.name, w.Header().Get("Content-Disposition"))
		}
		if w.Body.String() != tc.body {
			t.Fatalf("%s: unexpected body %q", tc.path, w.Body.String())
		}
	}
}

// TestDownloadSTXJavaProxyEpochJarMissingIs404 文件名路径在代际 jar 缺失时必须 404，不能回退成默认 jar。
// TestDownloadSTXJavaProxyEpochJarMissingIs404 requires filename routes to 404 when the epoch jar is absent (no default fallback).
func TestDownloadSTXJavaProxyEpochJarMissingIs404(t *testing.T) {
	tempDir := t.TempDir()
	v2Path := filepath.Join(tempDir, "stx-java-proxy-v2.jar")
	if err := os.WriteFile(v2Path, []byte("only-v2"), 0o644); err != nil {
		t.Fatalf("write v2 jar: %v", err)
	}
	handler := NewHandler(&HandlerConfig{STXJavaProxyJarPath: v2Path})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-java-proxy-v3.jar", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing v3 filename asset, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestDownloadSTXJavaProxyJarRejectsInvalidVersion(t *testing.T) {
	tempDir := t.TempDir()
	defaultJarPath := filepath.Join(tempDir, seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion))
	if err := os.WriteFile(defaultJarPath, []byte("default-jar"), 0o644); err != nil {
		t.Fatalf("Failed to create default proxy jar: %v", err)
	}

	handler := NewHandler(&HandlerConfig{
		STXJavaProxyJarPath: defaultJarPath,
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-java-proxy.jar?version=../../../tmp/evil", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d", w.Code)
	}

	var resp ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}
	if !strings.Contains(resp.ErrorMsg, "invalid version parameter") {
		t.Fatalf("Unexpected error message: %q", resp.ErrorMsg)
	}
}

func TestDownloadSTXJavaProxyScriptNotFound(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		STXJavaProxyScriptPath: filepath.Join(t.TempDir(), "missing-stx-java-proxy.sh"),
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-java-proxy.sh", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("Expected status 404, got %d", w.Code)
	}

	var resp ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}
	if !strings.Contains(resp.ErrorMsg, "Capability proxy script not found") {
		t.Fatalf("Unexpected error message: %q", resp.ErrorMsg)
	}
}

// TestDownloadSTXJavaProxyScriptDefaultSuccess tests that default handler resolves the repo's proxy script.
// TestDownloadSTXJavaProxyScriptDefaultSuccess 测试默认 handler 能够正常解析仓库内置的 proxy 脚本。
func TestDownloadSTXJavaProxyScriptDefaultSuccess(t *testing.T) {
	handler := NewHandler(nil)
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-java-proxy.sh", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d, body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "stx-java-proxy") {
		t.Fatalf("Expected script content to mention stx-java-proxy")
	}
}

// TestDownloadAgentAllArchitectures tests download for all supported architectures.
// TestDownloadAgentAllArchitectures 测试所有支持架构的下载。
func TestDownloadAgentAllArchitectures(t *testing.T) {
	// Create temporary directory with test binaries
	// 创建带有测试二进制文件的临时目录
	tempDir, err := os.MkdirTemp("", "agent-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Create test binaries for all supported combinations
	// 为所有支持的组合创建测试二进制文件
	testCases := []struct {
		os       string
		arch     string
		filename string
	}{
		{"linux", "amd64", "stx-agent-linux-amd64"},
		{"linux", "arm64", "stx-agent-linux-arm64"},
		{"darwin", "amd64", "stx-agent-darwin-amd64"},
		{"darwin", "arm64", "stx-agent-darwin-arm64"},
	}

	for _, tc := range testCases {
		binaryPath := filepath.Join(tempDir, tc.filename)
		content := []byte("binary-" + tc.os + "-" + tc.arch)
		if err := os.WriteFile(binaryPath, content, 0755); err != nil {
			t.Fatalf("Failed to create test binary %s: %v", tc.filename, err)
		}
	}

	handler := NewHandler(&HandlerConfig{
		AgentBinaryDir: tempDir,
	})
	router := setupTestRouter(handler)

	for _, tc := range testCases {
		t.Run(tc.os+"-"+tc.arch, func(t *testing.T) {
			url := "/api/v1/agent/download?os=" + tc.os + "&arch=" + tc.arch
			req, _ := http.NewRequest("GET", url, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Errorf("Expected status 200 for %s-%s, got %d", tc.os, tc.arch, w.Code)
			}

			expectedContent := "binary-" + tc.os + "-" + tc.arch
			if w.Body.String() != expectedContent {
				t.Errorf("Expected content '%s', got '%s'", expectedContent, w.Body.String())
			}
		})
	}
}

// TestGetControlPlaneURL tests the URL generation helper.
// TestGetControlPlaneURL 测试 URL 生成辅助函数。
func TestGetControlPlaneURL(t *testing.T) {
	testCases := []struct {
		name     string
		addr     string
		expected string
	}{
		{
			name:     "With http prefix",
			addr:     "http://localhost:8080",
			expected: "http://localhost:8080",
		},
		{
			name:     "With https prefix",
			addr:     "https://secure-host:8443",
			expected: "https://secure-host:8443",
		},
		{
			name:     "Without prefix",
			addr:     "localhost:8080",
			expected: "http://localhost:8080",
		},
		{
			name:     "Empty address",
			addr:     "",
			expected: "http://localhost:8080",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			handler := &Handler{controlPlaneAddr: tc.addr}
			result := handler.getControlPlaneURL()
			if result != tc.expected {
				t.Errorf("Expected '%s', got '%s'", tc.expected, result)
			}
		})
	}
}

// TestGetGRPCAddr tests the gRPC address generation helper.
// TestGetGRPCAddr 测试 gRPC 地址生成辅助函数。
func TestGetGRPCAddr(t *testing.T) {
	testCases := []struct {
		name     string
		addr     string
		grpcPort string
		expected string
	}{
		{
			name:     "With http prefix and port",
			addr:     "http://localhost:8080",
			grpcPort: "50051",
			expected: "localhost:50051",
		},
		{
			name:     "With https prefix and port",
			addr:     "https://secure-host:8443",
			grpcPort: "50052",
			expected: "secure-host:50052",
		},
		{
			name:     "Without prefix",
			addr:     "myhost:8080",
			grpcPort: "50051",
			expected: "myhost:50051",
		},
		{
			name:     "Without port",
			addr:     "http://myhost",
			grpcPort: "50051",
			expected: "myhost:50051",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			handler := &Handler{
				controlPlaneAddr: tc.addr,
				grpcPort:         tc.grpcPort,
			}
			result := handler.getGRPCAddr()
			if result != tc.expected {
				t.Errorf("Expected '%s', got '%s'", tc.expected, result)
			}
		})
	}
}

// TestDownloadAgentCaseInsensitive tests that OS and arch parameters are case-insensitive.
// TestDownloadAgentCaseInsensitive 测试 OS 和 arch 参数不区分大小写。
func TestDownloadAgentCaseInsensitive(t *testing.T) {
	// Create temporary directory with test binary
	// 创建带有测试二进制文件的临时目录
	tempDir, err := os.MkdirTemp("", "agent-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Create test binary
	// 创建测试二进制文件
	testBinaryPath := filepath.Join(tempDir, "stx-agent-linux-amd64")
	if err := os.WriteFile(testBinaryPath, []byte("test"), 0755); err != nil {
		t.Fatalf("Failed to create test binary: %v", err)
	}

	handler := NewHandler(&HandlerConfig{
		AgentBinaryDir: tempDir,
	})
	router := setupTestRouter(handler)

	testCases := []struct {
		os   string
		arch string
	}{
		{"LINUX", "AMD64"},
		{"Linux", "Amd64"},
		{"linux", "amd64"},
		{"LINUX", "amd64"},
		{"linux", "AMD64"},
	}

	for _, tc := range testCases {
		t.Run(tc.os+"-"+tc.arch, func(t *testing.T) {
			url := "/api/v1/agent/download?os=" + tc.os + "&arch=" + tc.arch
			req, _ := http.NewRequest("GET", url, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Errorf("Expected status 200 for %s-%s, got %d", tc.os, tc.arch, w.Code)
			}
		})
	}
}

func TestGetGRPCAddrUsesExplicitExternalAddr(t *testing.T) {
	handler := NewHandler(&HandlerConfig{
		ControlPlaneAddr: "https://stx.example.com",
		GRPCPort:         "17890",
		GRPCExternalAddr: "10.0.0.10:30890",
	})
	if got := handler.getGRPCAddr(); got != "10.0.0.10:30890" {
		t.Fatalf("getGRPCAddr() = %q, want 10.0.0.10:30890", got)
	}
}

func TestGetInstallScriptUsesEndpointResolverAndForwardedOrigin(t *testing.T) {
	var seenOrigin string
	handler := NewHandler(&HandlerConfig{
		ControlPlaneAddr: "http://127.0.0.1:17800",
		GRPCPort:         "17890",
		EndpointResolver: func(_ context.Context, requestOrigin string) (string, string) {
			seenOrigin = requestOrigin
			return "https://stx.example.com/stx", "10.0.0.8:30890"
		},
	})
	router := setupTestRouter(handler)

	req, _ := http.NewRequest("GET", "/api/v1/agent/install.sh?host_id=7", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "stx.example.com")
	req.Header.Set("X-Forwarded-Prefix", "/stx")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if seenOrigin != "https://stx.example.com/stx" {
		t.Fatalf("seenOrigin = %q, want https://stx.example.com/stx", seenOrigin)
	}
	body := w.Body.String()
	if !strings.Contains(body, `CONTROL_PLANE_ADDR="https://stx.example.com/stx"`) {
		t.Fatalf("install.sh missing resolved CONTROL_PLANE_ADDR: %s", body)
	}
	if !strings.Contains(body, `GRPC_ADDR="10.0.0.8:30890"`) {
		t.Fatalf("install.sh missing resolved GRPC_ADDR")
	}
	if !strings.Contains(body, "--control-plane") || !strings.Contains(body, "--grpc-addr") {
		t.Fatalf("install.sh missing --control-plane / --grpc-addr CLI override flags")
	}
}

func TestExtractRequestOriginRejectsUnsafeForwardedHosts(t *testing.T) {
	for _, tc := range []struct {
		name string
		host string
		want string
	}{
		{name: "valid ipv4 with port", host: "10.0.0.8:17880", want: "http://10.0.0.8:17880"},
		{name: "valid ipv6 with port", host: "[::1]:17880", want: "http://[::1]:17880"},
		{name: "command substitution", host: "evil.com/$(id)", want: ""},
		{name: "semicolon injection", host: "evil.com;id", want: ""},
		{name: "userinfo smuggling", host: "user@evil.com", want: ""},
		{name: "path injection", host: "evil.com/path", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest("GET", "/api/v1/agent/install.sh", nil)
			req.Header.Set("X-Forwarded-Host", tc.host)
			if got := extractRequestOrigin(req); got != tc.want {
				t.Fatalf("extractRequestOrigin(%q) = %q, want %q", tc.host, got, tc.want)
			}
		})
	}
}

func TestDownloadPreviewSinkJar(t *testing.T) {
	tempDir := t.TempDir()
	proxyPath := filepath.Join(tempDir, "stx-java-proxy-v2.jar")
	if err := os.WriteFile(proxyPath, []byte("proxy-v2"), 0o644); err != nil {
		t.Fatalf("write proxy jar: %v", err)
	}
	handler := NewHandler(&HandlerConfig{STXJavaProxyJarPath: proxyPath})
	router := setupTestRouter(handler)

	req404, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-preview-sink.jar", nil)
	w404 := httptest.NewRecorder()
	router.ServeHTTP(w404, req404)
	if w404.Code != http.StatusNotFound {
		t.Fatalf("missing preview sink jar status = %d, want 404", w404.Code)
	}

	sinkPath := filepath.Join(tempDir, seatunnelmeta.PreviewSinkDefaultJarName)
	if err := os.WriteFile(sinkPath, []byte("preview-sink-default"), 0o644); err != nil {
		t.Fatalf("write preview sink jar: %v", err)
	}

	req200, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-preview-sink.jar?version=3.1.0", nil)
	w200 := httptest.NewRecorder()
	router.ServeHTTP(w200, req200)
	if w200.Code != http.StatusOK || w200.Body.String() != "preview-sink-default" {
		t.Fatalf("default preview sink jar = %d %q", w200.Code, w200.Body.String())
	}

	v3Path := filepath.Join(tempDir, "stx-preview-sink-v3.jar")
	if err := os.WriteFile(v3Path, []byte("preview-sink-v3"), 0o644); err != nil {
		t.Fatalf("write v3 preview sink jar: %v", err)
	}
	reqEpoch, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-preview-sink.jar?version=3.1.0", nil)
	wEpoch := httptest.NewRecorder()
	router.ServeHTTP(wEpoch, reqEpoch)
	if wEpoch.Code != http.StatusOK || wEpoch.Body.String() != "preview-sink-v3" {
		t.Fatalf("version-matched preview sink jar = %d %q", wEpoch.Code, wEpoch.Body.String())
	}
}

func TestDownloadPreviewSinkEpochJar(t *testing.T) {
	tempDir := t.TempDir()
	proxyPath := filepath.Join(tempDir, "stx-java-proxy-v2.jar")
	if err := os.WriteFile(proxyPath, []byte("proxy-v2"), 0o644); err != nil {
		t.Fatalf("write proxy jar: %v", err)
	}
	v2SinkPath := filepath.Join(tempDir, "stx-preview-sink-v2.jar")
	if err := os.WriteFile(v2SinkPath, []byte("preview-sink-v2"), 0o644); err != nil {
		t.Fatalf("write v2 preview sink jar: %v", err)
	}
	handler := NewHandler(&HandlerConfig{STXJavaProxyJarPath: proxyPath})
	router := setupTestRouter(handler)

	req200, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-preview-sink-v2.jar", nil)
	w200 := httptest.NewRecorder()
	router.ServeHTTP(w200, req200)
	if w200.Code != http.StatusOK || w200.Body.String() != "preview-sink-v2" {
		t.Fatalf("v2 route = %d %q", w200.Code, w200.Body.String())
	}

	req404, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-preview-sink-v3.jar", nil)
	w404 := httptest.NewRecorder()
	router.ServeHTTP(w404, req404)
	if w404.Code != http.StatusNotFound {
		t.Fatalf("missing v3 route status = %d, want 404", w404.Code)
	}

	req400, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-preview-sink-epoch/bad-epoch", nil)
	w400 := httptest.NewRecorder()
	router.ServeHTTP(w400, req400)
	if w400.Code != http.StatusBadRequest {
		t.Fatalf("invalid epoch status = %d, want 400", w400.Code)
	}
}

func TestDownloadPreviewSinkJarDefaultHandlerResolvesFallbackDir(t *testing.T) {
	root := t.TempDir()
	workDir := filepath.Join(root, "sub", "cwd")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fallbackLib := filepath.Join(root, "lib")
	if err := os.MkdirAll(fallbackLib, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fallbackLib, seatunnelmeta.PreviewSinkDefaultJarName), []byte("fallback-preview-jar"), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	handler := NewHandler(nil)
	router := setupTestRouter(handler)
	req, _ := http.NewRequest("GET", "/api/v1/agent/assets/stx-preview-sink.jar", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "fallback-preview-jar" {
		t.Fatalf("expected fallback resolution under default handler, got %d %q", w.Code, w.Body.String())
	}
}
