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
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"
)

const (
	DefaultConfigPath          = "/etc/stx-agent/config.yaml"
	DefaultHeartbeatInterval   = 10 * time.Second
	DefaultLogLevel            = "info"
	DefaultLogFormat           = "console"
	DefaultLogFile             = "/var/log/stx-agent/agent.log"
	DefaultLogMaxSize          = 100
	DefaultLogMaxBackups       = 3
	DefaultLogMaxAge           = 7
	DefaultSeaTunnelInstallDir = "/opt/seatunnel"
)

type Config struct {
	Agent AgentConfig `mapstructure:"agent"`

	ControlPlane ControlPlaneConfig `mapstructure:"control_plane"`

	Heartbeat HeartbeatConfig `mapstructure:"heartbeat"`

	Log LogConfig `mapstructure:"log"`

	SeaTunnel SeaTunnelConfig `mapstructure:"seatunnel"`
}

type AgentConfig struct {
	ID string `mapstructure:"id"`

	HostID uint64 `mapstructure:"host_id"`

	IP string `mapstructure:"ip"`
}

type ControlPlaneConfig struct {
	Addresses []string `mapstructure:"addresses"`

	TLS TLSConfig `mapstructure:"tls"`

	Token string `mapstructure:"token"`
}

type TLSConfig struct {
	Enabled bool `mapstructure:"enabled"`

	CertFile string `mapstructure:"cert_file"`

	KeyFile string `mapstructure:"key_file"`

	CAFile string `mapstructure:"ca_file"`
}

type HeartbeatConfig struct {
	Interval time.Duration `mapstructure:"interval"`
}

type LogConfig struct {
	Level      string `mapstructure:"level"`
	Format     string `mapstructure:"format"`
	File       string `mapstructure:"file"`
	MaxSize    int    `mapstructure:"max_size"`
	MaxBackups int    `mapstructure:"max_backups"`
	MaxAge     int    `mapstructure:"max_age"`
}

func (c LogConfig) EffectiveFormat() string {
	trimmed := strings.ToLower(strings.TrimSpace(c.Format))
	if trimmed == "" || trimmed == "text" {
		return DefaultLogFormat
	}
	return trimmed
}

type SeaTunnelConfig struct {
	InstallDir string `mapstructure:"install_dir"`

	PackageDir string `mapstructure:"package_dir"`
}

func (c SeaTunnelConfig) EffectivePackageDir() string {
	if strings.TrimSpace(c.PackageDir) != "" {
		return c.PackageDir
	}
	return DefaultPackageDir()
}

func DefaultPackageDir() string {
	exe, err := os.Executable()
	if err != nil {
		return filepath.Join(os.TempDir(), "seatunnel-packages")
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return packageDirForExecutable(exe)
}

func packageDirForExecutable(exe string) string {
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "bin" {
		dir = filepath.Dir(dir)
	}
	return filepath.Join(dir, "packages")
}

func Load(configPath string) (*Config, error) {
	v := viper.New()

	setDefaults(v)

	if configPath != "" {
		v.SetConfigFile(configPath)
	} else {
		envPath := os.Getenv("AGENT_CONFIG_PATH")
		if envPath != "" {
			v.SetConfigFile(envPath)
		} else {
			v.SetConfigFile(DefaultConfigPath)
		}
	}

	v.SetEnvPrefix("AGENT")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if !errors.As(err, &configFileNotFoundError) {
			if _, statErr := os.Stat(v.ConfigFileUsed()); statErr == nil {
				return nil, fmt.Errorf("failed to read config file: %w", err)
			}
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return &cfg, nil
}

func setDefaults(v *viper.Viper) {
	v.SetDefault("agent.id", "")

	v.SetDefault("control_plane.addresses", []string{})
	v.SetDefault("control_plane.tls.enabled", false)
	v.SetDefault("control_plane.token", "")

	v.SetDefault("heartbeat.interval", DefaultHeartbeatInterval)

	v.SetDefault("log.level", DefaultLogLevel)
	v.SetDefault("log.format", DefaultLogFormat)
	v.SetDefault("log.file", DefaultLogFile)
	v.SetDefault("log.max_size", DefaultLogMaxSize)
	v.SetDefault("log.max_backups", DefaultLogMaxBackups)
	v.SetDefault("log.max_age", DefaultLogMaxAge)

	v.SetDefault("seatunnel.install_dir", DefaultSeaTunnelInstallDir)
	v.SetDefault("seatunnel.package_dir", "")
}

func (c *Config) Validate() error {
	if len(c.ControlPlane.Addresses) == 0 {
		return errors.New("control_plane.addresses is required")
	}

	if c.ControlPlane.TLS.Enabled {
		if c.ControlPlane.TLS.CAFile == "" {
			return errors.New("control_plane.tls.ca_file is required when TLS is enabled")
		}
		certSet := c.ControlPlane.TLS.CertFile != ""
		keySet := c.ControlPlane.TLS.KeyFile != ""
		if certSet != keySet {
			return errors.New("control_plane.tls.cert_file and key_file must both be set for mTLS (or both empty for one-way TLS)")
		}
	}

	validLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}
	if !validLevels[strings.ToLower(c.Log.Level)] {
		return fmt.Errorf("invalid log level: %s (must be debug, info, warn, or error)", c.Log.Level)
	}
	if c.Log.Format != "" {
		validFormats := map[string]bool{"console": true, "text": true, "json": true}
		if !validFormats[strings.ToLower(strings.TrimSpace(c.Log.Format))] {
			return fmt.Errorf("invalid log format: %s (must be console or json)", c.Log.Format)
		}
	}

	if c.Heartbeat.Interval < time.Second {
		return errors.New("heartbeat.interval must be at least 1 second")
	}

	return nil
}

func (c *Config) String() string {
	return fmt.Sprintf(
		"Config{Agent.ID: %s, ControlPlane.Addresses: %v, Heartbeat.Interval: %v, Log.Level: %s}",
		c.Agent.ID,
		c.ControlPlane.Addresses,
		c.Heartbeat.Interval,
		c.Log.Level,
	)
}

func (c *Config) ToYAML() ([]byte, error) {
	yamlContent := fmt.Sprintf(`agent:
  id: "%s"

control_plane:
  addresses:
%s  tls:
    enabled: %t
    cert_file: "%s"
    key_file: "%s"
    ca_file: "%s"
  token: "%s"

heartbeat:
  interval: %s

log:
  level: "%s"
  format: "%s"
  file: "%s"
  max_size: %d
  max_backups: %d
  max_age: %d

seatunnel:
  # Note: config_dir and log_dir are automatically derived from install_dir
  # 注意：config_dir 和 log_dir 自动基于 install_dir 计算
  install_dir: "%s"
  # Agent-local SeaTunnel package dir: packages pulled from the Control Plane land here, and it is
  # searched as the offline fallback when transfer fails (no internet download). Env override:
  # AGENT_SEATUNNEL_PACKAGE_DIR. Default: <agent install dir>/packages
  # Agent 本地 SeaTunnel 安装包目录：从 Control Plane 拉取的安装包存放于此，传输失败时作为离线兜底查找目录
  # （不会从互联网下载）。可用环境变量 AGENT_SEATUNNEL_PACKAGE_DIR 覆盖，默认 <Agent 安装目录>/packages
%s`,
		c.Agent.ID,
		formatAddresses(c.ControlPlane.Addresses),
		c.ControlPlane.TLS.Enabled,
		c.ControlPlane.TLS.CertFile,
		c.ControlPlane.TLS.KeyFile,
		c.ControlPlane.TLS.CAFile,
		c.ControlPlane.Token,
		c.Heartbeat.Interval.String(),
		c.Log.Level,
		c.Log.EffectiveFormat(),
		c.Log.File,
		c.Log.MaxSize,
		c.Log.MaxBackups,
		c.Log.MaxAge,
		c.SeaTunnel.InstallDir,
		packageDirYAML(c.SeaTunnel.PackageDir),
	)
	return []byte(yamlContent), nil
}

func packageDirYAML(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return "  # package_dir: \"/path/to/stx-agent/packages\"\n"
	}
	return fmt.Sprintf("  package_dir: %q\n", dir)
}

func formatAddresses(addresses []string) string {
	if len(addresses) == 0 {
		return "    []\n"
	}
	result := ""
	for _, addr := range addresses {
		result += fmt.Sprintf("    - \"%s\"\n", addr)
	}
	return result
}

func LoadFromYAML(yamlData []byte) (*Config, error) {
	v := viper.New()
	v.SetConfigType("yaml")

	setDefaults(v)

	if err := v.ReadConfig(strings.NewReader(string(yamlData))); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return &cfg, nil
}

func (c *Config) Equal(other *Config) bool {
	if c == nil || other == nil {
		return c == other
	}

	if c.Agent.ID != other.Agent.ID {
		return false
	}

	if len(c.ControlPlane.Addresses) != len(other.ControlPlane.Addresses) {
		return false
	}
	for i, addr := range c.ControlPlane.Addresses {
		if addr != other.ControlPlane.Addresses[i] {
			return false
		}
	}
	if c.ControlPlane.TLS.Enabled != other.ControlPlane.TLS.Enabled ||
		c.ControlPlane.TLS.CertFile != other.ControlPlane.TLS.CertFile ||
		c.ControlPlane.TLS.KeyFile != other.ControlPlane.TLS.KeyFile ||
		c.ControlPlane.TLS.CAFile != other.ControlPlane.TLS.CAFile {
		return false
	}
	if c.ControlPlane.Token != other.ControlPlane.Token {
		return false
	}

	if c.Heartbeat.Interval != other.Heartbeat.Interval {
		return false
	}

	if c.Log.Level != other.Log.Level ||
		c.Log.EffectiveFormat() != other.Log.EffectiveFormat() ||
		c.Log.File != other.Log.File ||
		c.Log.MaxSize != other.Log.MaxSize ||
		c.Log.MaxBackups != other.Log.MaxBackups ||
		c.Log.MaxAge != other.Log.MaxAge {
		return false
	}

	if c.SeaTunnel.InstallDir != other.SeaTunnel.InstallDir {
		return false
	}

	return true
}

func LoadWithPriority(configPath string, cmdArgs map[string]interface{}) (*Config, error) {
	v := viper.New()

	setDefaults(v)

	if configPath != "" {
		v.SetConfigFile(configPath)
	} else {
		envPath := os.Getenv("AGENT_CONFIG_PATH")
		if envPath != "" {
			v.SetConfigFile(envPath)
		} else {
			v.SetConfigFile(DefaultConfigPath)
		}
	}

	v.SetEnvPrefix("AGENT")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if !errors.As(err, &configFileNotFoundError) {
			if _, statErr := os.Stat(v.ConfigFileUsed()); statErr == nil {
				return nil, fmt.Errorf("failed to read config file: %w", err)
			}
		}
	}

	for key, value := range cmdArgs {
		v.Set(key, value)
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return &cfg, nil
}
