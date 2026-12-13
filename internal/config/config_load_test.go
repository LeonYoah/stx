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
package config

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestLoadConfigMissingFileReturnsDefaultsAndError(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "missing.yaml")
	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("STX_DATABASE_TYPE", "")
	t.Setenv("STX_DATABASE_SQLITE_PATH", "")

	loaded, err := loadConfig()
	if err == nil {
		t.Fatalf("缺少服务端配置时应保留错误 / missing server config must preserve an error")
	}
	if loaded == nil {
		t.Fatalf("缺少服务端配置时仍应返回 CLI 默认配置 / missing server config must return CLI defaults")
	}
	if loaded.Database.Type != "sqlite" || loaded.Database.SQLitePath == "" {
		t.Fatalf("默认数据库配置不完整 / default database config is incomplete: %#v", loaded.Database)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("加载配置不应创建服务端配置文件 / loading must not create the server config file: %v", statErr)
	}
}

func TestLoadConfigPreservesExplicitObservabilityDisabled(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte("observability:\n  enabled: false\n")
	if err := os.WriteFile(configPath, content, 0o600); err != nil {
		t.Fatalf("写入测试配置失败 / writing test config failed: %v", err)
	}
	t.Setenv("CONFIG_PATH", configPath)

	loaded, err := loadConfig()
	if err != nil {
		t.Fatalf("加载测试配置失败 / loading test config failed: %v", err)
	}
	if loaded.Observability.Enabled {
		t.Fatalf("显式关闭可观测性时不应被默认值覆盖 / explicit observability disablement must be preserved")
	}
}

func TestLoadConfig_IgnoresLegacyObservabilitySections(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := `app:
  external_url: "http://127.0.0.1:17800"
observability:
  enabled: true
  prometheus:
    url: "http://127.0.0.1:9090"
    http_sd_path: "/api/v1/monitoring/prometheus/discovery"
  alertmanager:
    url: "http://127.0.0.1:9093"
    webhook_path: "/api/v1/monitoring/alertmanager/webhook"
  grafana:
    url: "http://127.0.0.1:3000"
  remote_ingest:
    path: "/api/v1/monitoring/alertmanager/webhook"
    token: "secret-token-value"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("CONFIG_PATH", path)

	stderr := captureStderr(t, func() {
		loaded, err := loadConfig()
		if err != nil {
			t.Fatalf("旧配置段不应阻止加载 / legacy sections must not block loading: %v", err)
		}
		if !loaded.Observability.Enabled || loaded.Observability.Storage.Dir == "" {
			t.Fatalf("内置监控配置应取默认值 / built-in monitoring should take defaults: %+v", loaded.Observability)
		}

		if loaded.Observability.Storage.Retention != "" || loaded.Observability.Storage.MaxSizeSet {
			t.Fatalf("默认不应回填 retention/max_size / defaults must not backfill retention/max_size: %+v", loaded.Observability.Storage)
		}
	})
	if strings.Contains(stderr, "WARN") {
		t.Fatalf("加载配置不应向 stderr 打 WARN / loading must not write WARN to stderr: %q", stderr)
	}
	detected := LegacyObservabilitySections()
	for _, section := range []string{"observability.prometheus", "observability.alertmanager", "observability.grafana", "observability.remote_ingest"} {
		found := false
		for _, got := range detected {
			if got == section {
				found = true
			}
			if strings.Contains(got, "secret-token-value") {
				t.Fatalf("检测结果不应泄露配置值 / detected sections must not leak config values: %v", detected)
			}
		}
		if !found {
			t.Fatalf("应检测到残留段 %s / should detect leftover section %s: %v", section, section, detected)
		}
	}
}

func TestDetectLegacyObservabilitySections_None(t *testing.T) {
	loader := viper.New()
	loader.SetConfigType("yaml")
	if err := loader.ReadConfig(strings.NewReader("observability:\n  enabled: true\n")); err != nil {
		t.Fatalf("read config: %v", err)
	}
	if got := detectLegacyObservabilitySections(loader); len(got) != 0 {
		t.Fatalf("无残留段不应有检测结果 / no detection expected without leftover sections: %v", got)
	}
}

func TestLoadConfigAppliesEnvironmentOverrides(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte("app:\n  external_url: \"http://file.example.com\"\n  console_url: \"http://console-file.example.com\"\n")
	if err := os.WriteFile(configPath, content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("CONFIG_PATH", configPath)
	t.Setenv("STX_SESSION_SECRET", "env-session-secret")
	t.Setenv("STX_DEFAULT_ADMIN_PASSWORD", "env-admin-password")
	t.Setenv("STX_EXTERNAL_URL", "https://stx.example.com")
	t.Setenv("STX_PUBLIC_URL", "https://public.example.com")
	t.Setenv("STX_CONSOLE_URL", "https://console.example.com")
	t.Setenv("STX_GRPC_EXTERNAL_ADDR", "10.0.1.5:30890")

	loaded, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if loaded.App.SessionSecret != "env-session-secret" {
		t.Fatalf("expected session_secret from STX_SESSION_SECRET, got %q", loaded.App.SessionSecret)
	}
	if loaded.Auth.DefaultAdminPassword != "env-admin-password" {
		t.Fatalf("expected default_admin_password from STX_DEFAULT_ADMIN_PASSWORD, got %q", loaded.Auth.DefaultAdminPassword)
	}
	if loaded.App.ExternalURL != "https://stx.example.com" {
		t.Fatalf("expected external_url from STX_EXTERNAL_URL, got %q", loaded.App.ExternalURL)
	}
	if loaded.App.PublicURL != "https://public.example.com" {
		t.Fatalf("expected public_url from STX_PUBLIC_URL, got %q", loaded.App.PublicURL)
	}
	if loaded.App.ConsoleURL != "https://console.example.com" {
		t.Fatalf("expected console_url from STX_CONSOLE_URL, got %q", loaded.App.ConsoleURL)
	}
	if loaded.GRPC.ExternalAddr != "10.0.1.5:30890" {
		t.Fatalf("expected grpc.external_addr from STX_GRPC_EXTERNAL_ADDR, got %q", loaded.GRPC.ExternalAddr)
	}
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stderr = w
	defer func() { os.Stderr = old }()

	fn()

	if err := w.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read captured stderr: %v", err)
	}
	return string(out)
}

func TestExampleConfigLegacyTimezoneUTC(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var path string
	for {
		candidate := filepath.Join(dir, "config.example.yaml")
		if _, statErr := os.Stat(candidate); statErr == nil {
			path = candidate
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("config.example.yaml not found")
		}
		dir = parent
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `legacy_timezone: "UTC"`) {
		t.Fatal("config.example.yaml must set database.legacy_timezone: UTC")
	}
	if strings.Contains(string(body), "STX_DATABASE_LEGACY_TIMEZONE") {
		t.Fatal("config.example.yaml must not mention STX_DATABASE_LEGACY_TIMEZONE")
	}
}
