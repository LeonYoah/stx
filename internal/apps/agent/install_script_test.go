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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
)

func TestFormatInstallCommand(t *testing.T) {
	cmd := FormatInstallCommand("192.168.1.10:8000")
	if !strings.Contains(cmd, "http://192.168.1.10:8000/api/v1/agent/install.sh") {
		t.Fatalf("unexpected control plane URL in command: %s", cmd)
	}
	if !strings.Contains(cmd, "bash -s -- --install-dir=$HOME/.stx/agent/") {
		t.Fatalf("expected bash -s with default install-dir, got: %s", cmd)
	}
}

func TestNewInstallScriptGenerator(t *testing.T) {
	tests := []struct {
		name    string
		cfg     *InstallScriptConfig
		wantErr bool
	}{
		{
			name:    "nil config uses defaults",
			cfg:     nil,
			wantErr: false,
		},
		{
			name: "custom config",
			cfg: &InstallScriptConfig{
				ControlPlaneAddr: "http://example.com:8080",
				GRPCAddr:         "example.com:50051",
			},
			wantErr: false,
		},
		{
			name:    "empty config uses defaults",
			cfg:     &InstallScriptConfig{},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen, err := NewInstallScriptGenerator(tt.cfg)
			if (err != nil) != tt.wantErr {
				t.Errorf("NewInstallScriptGenerator() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && gen == nil {
				t.Error("NewInstallScriptGenerator() returned nil generator")
			}
		})
	}
}

func TestInstallScriptGenerate(t *testing.T) {
	gen, err := NewInstallScriptGenerator(&InstallScriptConfig{
		ControlPlaneAddr: "http://test-server:8080",
		GRPCAddr:         "test-server:50051",
	})
	if err != nil {
		t.Fatalf("Failed to create generator: %v", err)
	}

	script, err := gen.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	expectedContents := []string{
		"#!/bin/bash",
		"CONTROL_PLANE_ADDR=\"http://test-server:8080\"",
		"GRPC_ADDR=\"test-server:50051\"",
		"DEFAULT_INSTALL_DIR=\"$HOME/.stx/agent\"",
		"--install-dir",
		"detect_os()",
		"detect_arch()",
		"download_agent",
		"download_support_assets",
		"install_support_assets",
		"install_agent",
		"create_systemd_service",
		"create_launchd_service",
		"prepare_systemd_user_env",
		"warn_systemd_user_fallback",
		"start_manual_agent",
		"SERVICE_MODE=\"manual\"",
		"sudo loginctl enable-linger",
		"start_agent",
		"systemctl --user",
		"launchctl",
		"$HOME/.stx/agent",
		"CAPABILITY_PROXY_VERSION=\"" + seatunnelmeta.DefaultSTXJavaProxyVersion + "\"",
		"CAPABILITY_PROXY_EPOCHS=\"" + strings.Join(seatunnelmeta.STXJavaProxyEpochs(), " ") + "\"",
		"/api/v1/agent/assets/stx-java-proxy.jar?version=${epoch}",
		"/api/v1/agent/assets/stx-java-proxy.sh",
		"STX_JAVA_PROXY_HOME",
		"STX_JAVA_PROXY_SCRIPT",
		"STX_JAVA_PROXY_ASSET_BASE",
		"stx-agent",
		seatunnelmeta.STXJavaProxyJarFileName(seatunnelmeta.DefaultSTXJavaProxyVersion),
		"stx-java-proxy-${epoch}.jar",
	}

	for _, expected := range expectedContents {
		if !strings.Contains(script, expected) {
			t.Errorf("Generated script missing expected content: %s", expected)
		}
	}
}

func TestInstallScriptGenerateBashSyntax(t *testing.T) {
	gen, err := NewInstallScriptGenerator(nil)
	if err != nil {
		t.Fatalf("NewInstallScriptGenerator: %v", err)
	}
	script, err := gen.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	scriptPath := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	output, err := exec.Command("bash", "-n", scriptPath).CombinedOutput()
	if err != nil {
		t.Fatalf("bash -n failed: %v\n%s", err, output)
	}
}

func TestUninstallScriptTemplateBashSyntax(t *testing.T) {
	if !strings.Contains(uninstallScriptTemplate, "stop_manual_agent") ||
		!strings.Contains(uninstallScriptTemplate, "MANUAL_PID_FILE") {
		t.Fatal("uninstall script missing background process cleanup")
	}

	scriptPath := filepath.Join(t.TempDir(), "uninstall.sh")
	if err := os.WriteFile(scriptPath, []byte(uninstallScriptTemplate), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	output, err := exec.Command("bash", "-n", scriptPath).CombinedOutput()
	if err != nil {
		t.Fatalf("bash -n failed: %v\n%s", err, output)
	}
}

func TestInstallScriptGenerateWithData(t *testing.T) {
	gen, err := NewInstallScriptGenerator(nil)
	if err != nil {
		t.Fatalf("Failed to create generator: %v", err)
	}

	data := &InstallScriptData{
		ControlPlaneAddr: "http://custom-server:9090",
		GRPCAddr:         "custom-server:60000",
		InstallDir:       "/opt/custom/stx-agent",
		ConfigDir:        "/opt/custom/config",
		AgentBinary:      "custom-agent",
		ServiceName:      "custom-service",
		SupportDir:       "/opt/custom/support",
	}

	script, err := gen.GenerateWithData(data)
	if err != nil {
		t.Fatalf("GenerateWithData() error = %v", err)
	}

	expectedContents := []string{
		"http://custom-server:9090",
		"custom-server:60000",
		"DEFAULT_INSTALL_DIR=\"/opt/custom/stx-agent\"",
		"custom-agent",
		"custom-service",
	}

	for _, expected := range expectedContents {
		if !strings.Contains(script, expected) {
			t.Errorf("Generated script missing expected content: %s", expected)
		}
	}
}

func TestInstallScriptGenerateWithNilData(t *testing.T) {
	gen, err := NewInstallScriptGenerator(nil)
	if err != nil {
		t.Fatalf("Failed to create generator: %v", err)
	}

	_, err = gen.GenerateWithData(nil)
	if err == nil {
		t.Error("GenerateWithData(nil) should return error")
	}
}

func TestIsPlatformSupported(t *testing.T) {
	tests := []struct {
		os   string
		arch string
		want bool
	}{
		{"linux", "amd64", true},
		{"linux", "arm64", true},
		{"darwin", "amd64", true},
		{"darwin", "arm64", true},
		{"LINUX", "AMD64", true}, // Case insensitive
		{"Linux", "Arm64", true}, // Case insensitive
		{"windows", "amd64", false},
		{"linux", "386", false},
		{"freebsd", "amd64", false},
	}

	for _, tt := range tests {
		t.Run(tt.os+"-"+tt.arch, func(t *testing.T) {
			if got := IsPlatformSupported(tt.os, tt.arch); got != tt.want {
				t.Errorf("IsPlatformSupported(%q, %q) = %v, want %v", tt.os, tt.arch, got, tt.want)
			}
		})
	}
}

func TestGetBinaryName(t *testing.T) {
	tests := []struct {
		os       string
		arch     string
		wantName string
		wantOK   bool
	}{
		{"linux", "amd64", "stx-agent-linux-amd64", true},
		{"linux", "arm64", "stx-agent-linux-arm64", true},
		{"darwin", "amd64", "stx-agent-darwin-amd64", true},
		{"darwin", "arm64", "stx-agent-darwin-arm64", true},
		{"LINUX", "AMD64", "stx-agent-linux-amd64", true}, // Case insensitive
		{"windows", "amd64", "", false},
		{"linux", "386", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.os+"-"+tt.arch, func(t *testing.T) {
			gotName, gotOK := GetBinaryName(tt.os, tt.arch)
			if gotName != tt.wantName || gotOK != tt.wantOK {
				t.Errorf("GetBinaryName(%q, %q) = (%q, %v), want (%q, %v)",
					tt.os, tt.arch, gotName, gotOK, tt.wantName, tt.wantOK)
			}
		})
	}
}

func TestNormalizeArch(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"x86_64", "amd64"},
		{"amd64", "amd64"},
		{"AMD64", "amd64"},
		{"X86_64", "amd64"},
		{"aarch64", "arm64"},
		{"arm64", "arm64"},
		{"ARM64", "arm64"},
		{"AARCH64", "arm64"},
		{"386", "386"}, // Unknown, returned as-is (lowercase)
		{"unknown", "unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := NormalizeArch(tt.input); got != tt.want {
				t.Errorf("NormalizeArch(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestInstallScriptGenerate_WithHostID(t *testing.T) {
	generator, err := NewInstallScriptGenerator(&InstallScriptConfig{
		ControlPlaneAddr:  "localhost:8080",
		GRPCAddr:          "localhost:50051",
		HeartbeatInterval: 10,
		HostID:            42,
	})
	if err != nil {
		t.Fatalf("Failed to create generator: %v", err)
	}

	script, err := generator.Generate()
	if err != nil {
		t.Fatalf("Failed to generate script: %v", err)
	}

	if !strings.Contains(script, `HOST_ID="42"`) {
		t.Errorf("Generated script should contain HOST_ID=\"42\"")
	}
	if !strings.Contains(script, "host_id: ${HOST_ID:-0}") {
		t.Errorf("Generated script should contain config mapping 'host_id: ${HOST_ID:-0}'")
	}
	if !strings.Contains(script, "--host-id") {
		t.Errorf("Generated script should support --host-id flag")
	}
}

func TestNormalizeOS(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"Linux", "linux"},
		{"LINUX", "linux"},
		{"linux", "linux"},
		{"Darwin", "darwin"},
		{"DARWIN", "darwin"},
		{"darwin", "darwin"},
		{"Windows", "windows"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := NormalizeOS(tt.input); got != tt.want {
				t.Errorf("NormalizeOS(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestGetSupportedPlatforms(t *testing.T) {
	platforms := GetSupportedPlatforms()

	if len(platforms) != 4 {
		t.Errorf("Expected 4 supported platforms, got %d", len(platforms))
	}

	expectedPlatforms := map[string]bool{
		"linux-amd64":  false,
		"linux-arm64":  false,
		"darwin-amd64": false,
		"darwin-arm64": false,
	}

	for _, p := range platforms {
		key := p.OS + "-" + p.Arch
		if _, ok := expectedPlatforms[key]; ok {
			expectedPlatforms[key] = true
		}
	}

	for key, found := range expectedPlatforms {
		if !found {
			t.Errorf("Expected platform %s not found", key)
		}
	}
}

func TestInstallScriptGenerate_TLSEnabled(t *testing.T) {
	gen, err := NewInstallScriptGenerator(&InstallScriptConfig{
		ControlPlaneAddr: "http://cp.example.com:8000",
		GRPCAddr:         "cp.example.com:9000",
		TLSEnabled:       true,
	})
	if err != nil {
		t.Fatalf("NewInstallScriptGenerator: %v", err)
	}

	script, err := gen.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	wantSnippets := []string{
		`GRPC_TLS_ENABLED="true"`,
		"/api/v1/agent/ca.crt",
		"download_ca",
		`AGENT_CA_FILE="${CONFIG_DIR}/certs/ca.crt"`,
		"enabled: true",
		`ca_file: "${ca_file_value}"`,
	}
	for _, want := range wantSnippets {
		if !strings.Contains(script, want) {
			t.Errorf("TLS-enabled script missing %q", want)
		}
	}
}

func TestInstallScriptGenerate_TLSDisabled(t *testing.T) {
	gen, err := NewInstallScriptGenerator(&InstallScriptConfig{
		ControlPlaneAddr: "http://cp.example.com:8000",
		GRPCAddr:         "cp.example.com:9000",
		TLSEnabled:       false,
	})
	if err != nil {
		t.Fatalf("NewInstallScriptGenerator: %v", err)
	}

	script, err := gen.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	if !strings.Contains(script, `GRPC_TLS_ENABLED="false"`) {
		t.Error("expected GRPC_TLS_ENABLED=false")
	}
	if !strings.Contains(script, "enabled: false") {
		t.Error("expected tls.enabled: false in generated config")
	}
	if !strings.Contains(script, "download_ca") {
		t.Error("expected download_ca helper to remain in script")
	}
}

func TestInstallScriptContainsRequirements(t *testing.T) {
	gen, err := NewInstallScriptGenerator(nil)
	if err != nil {
		t.Fatalf("Failed to create generator: %v", err)
	}

	script, err := gen.Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	if !strings.Contains(script, "detect_os") || !strings.Contains(script, "detect_arch") {
		t.Error("Script missing OS/architecture detection (Requirement 2.1)")
	}

	if !strings.Contains(script, "download_agent") || !strings.Contains(script, "/api/v1/agent/download") {
		t.Error("Script missing download functionality (Requirement 2.2)")
	}
	if !strings.Contains(script, "download_support_assets") ||
		!strings.Contains(script, "CAPABILITY_PROXY_VERSION=\""+seatunnelmeta.DefaultSTXJavaProxyVersion+"\"") ||
		!strings.Contains(script, "CAPABILITY_PROXY_EPOCHS=\""+strings.Join(seatunnelmeta.STXJavaProxyEpochs(), " ")+"\"") ||
		!strings.Contains(script, "/api/v1/agent/assets/stx-java-proxy.jar?version=${epoch}") {
		t.Error("Script missing stx-java-proxy asset download functionality")
	}

	if !strings.Contains(script, "$HOME/.stx/agent") || !strings.Contains(script, "--install-dir") {
		t.Error("Script missing default Agent home / --install-dir (Requirement 2.3)")
	}
	if !strings.Contains(script, "config.yaml") {
		t.Error("Script missing config file creation (Requirement 2.3)")
	}
	if !strings.Contains(script, "SUPPORT_LIB_DIR") && !strings.Contains(script, "/lib") {
		t.Error("Script missing support asset installation path")
	}

	if !strings.Contains(script, "create_systemd_service") || !strings.Contains(script, "systemctl") {
		t.Error("Script missing systemd service creation (Requirement 2.4)")
	}
	if !strings.Contains(script, "create_launchd_service") || !strings.Contains(script, "launchctl") {
		t.Error("Script missing launchd service creation for macOS")
	}

	if !strings.Contains(script, "start_agent") {
		t.Error("Script missing Agent start functionality (Requirement 2.5)")
	}

	if !strings.Contains(script, "cleanup") || !strings.Contains(script, "trap") {
		t.Error("Script missing error handling/cleanup (Requirement 2.6)")
	}
}
