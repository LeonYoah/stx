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
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/pkg/timex"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"github.com/prometheus/common/model"
	"github.com/spf13/viper"
)

var (
	Config          *configModel
	serverConfigErr error

	detectedLegacyObservabilitySections []string
)

func init() {
	Config, serverConfigErr = loadConfig()
	if Config != nil {
		if err := timex.SetDisplayTimezone(Config.App.DisplayTimezone); err != nil {
			fmt.Fprintf(os.Stderr, "[Config] %v, fallback to %s\n", err, timex.DefaultDisplayTimezone)
			_ = timex.SetDisplayTimezone(timex.DefaultDisplayTimezone)
			Config.App.DisplayTimezone = timex.DefaultDisplayTimezone
		}

		secretbox.SetSecret(Config.App.SessionSecret)
		if Config.App.SessionSecret == "123456" && os.Getenv("GO_TEST") != "1" && !isTestEnvironment() {
			fmt.Fprintln(os.Stderr, "[Config] WARN: app.session_secret is using the insecure default value; set a random secret in config.yaml")
		}
	}
}

func ServerConfigError() error {
	return serverConfigErr
}

func loadConfig() (*configModel, error) {

	configPath := os.Getenv("CONFIG_PATH")
	if configPath == "" {
		configPath = "config.yaml"
	}

	loader := viper.New()
	loader.SetConfigFile(configPath)
	loader.AutomaticEnv()

	if err := loader.ReadInConfig(); err != nil {
		fallback := &configModel{}
		setDefaults(fallback, false, false, false, false)
		applyEnvironmentOverrides(fallback)
		return fallback, fmt.Errorf("read server config %q: %w", configPath, err)
	}

	detectedLegacyObservabilitySections = detectLegacyObservabilitySections(loader)

	var c configModel
	if err := loader.Unmarshal(&c); err != nil {
		fallback := &configModel{}
		setDefaults(fallback, false, false, false, false)
		applyEnvironmentOverrides(fallback)
		return fallback, fmt.Errorf("parse server config %q: %w", configPath, err)
	}

	setDefaults(&c,
		loader.IsSet("observability.enabled"),
		loader.IsSet("observability.storage.max_size"),
		loader.IsSet("sync.submit_rate_limit_per_cluster"),
		loader.IsSet("sync.submit_burst_per_cluster"),
	)
	applyEnvironmentOverrides(&c)

	if os.Getenv("GO_TEST") != "1" && !isTestEnvironment() {
		if err := validateConfig(&c); err != nil {
			return &c, fmt.Errorf("validate server config %q: %w", configPath, err)
		}
	}

	return &c, nil
}

var legacyObservabilitySections = []string{
	"observability.prometheus",
	"observability.alertmanager",
	"observability.grafana",
	"observability.remote_ingest",
}

func LegacyObservabilitySections() []string {
	return append([]string(nil), detectedLegacyObservabilitySections...)
}

func detectLegacyObservabilitySections(loader *viper.Viper) []string {
	if loader == nil {
		return nil
	}
	leftovers := make([]string, 0, len(legacyObservabilitySections))
	for _, key := range legacyObservabilitySections {
		if loader.IsSet(key) {
			leftovers = append(leftovers, key)
		}
	}
	return leftovers
}

func applyEnvironmentOverrides(c *configModel) {
	if c == nil {
		return
	}

	if tz := timex.EnvDisplayTimezone(); tz != "" {
		c.App.DisplayTimezone = tz
	}

	if dbType := os.Getenv("STX_DATABASE_TYPE"); dbType != "" {
		c.Database.Type = dbType
	}
	if dbHost := os.Getenv("STX_DATABASE_HOST"); dbHost != "" {
		c.Database.Host = dbHost
	}
	if dbPortStr := os.Getenv("STX_DATABASE_PORT"); dbPortStr != "" {
		if p, err := strconv.Atoi(dbPortStr); err == nil {
			c.Database.Port = p
		}
	}
	if dbUser := os.Getenv("STX_DATABASE_USERNAME"); dbUser != "" {
		c.Database.Username = dbUser
	}
	if dbPass := os.Getenv("STX_DATABASE_PASSWORD"); dbPass != "" {
		c.Database.Password = dbPass
	}
	if dbName := os.Getenv("STX_DATABASE_DATABASE"); dbName != "" {
		c.Database.Database = dbName
	}
	if sqlitePath := os.Getenv("STX_DATABASE_SQLITE_PATH"); sqlitePath != "" {
		c.Database.SQLitePath = sqlitePath
	}
	if sessionSecret := os.Getenv("STX_SESSION_SECRET"); sessionSecret != "" {
		c.App.SessionSecret = sessionSecret
	}
	if adminPassword := os.Getenv("STX_DEFAULT_ADMIN_PASSWORD"); adminPassword != "" {
		c.Auth.DefaultAdminPassword = adminPassword
	}
	if externalURL := os.Getenv("STX_EXTERNAL_URL"); externalURL != "" {
		c.App.ExternalURL = externalURL
	}
	if publicURL := os.Getenv("STX_PUBLIC_URL"); publicURL != "" {
		c.App.PublicURL = publicURL
	}
	if consoleURL := os.Getenv("STX_CONSOLE_URL"); consoleURL != "" {
		c.App.ConsoleURL = consoleURL
	}
	if grpcExternalAddr := os.Getenv("STX_GRPC_EXTERNAL_ADDR"); grpcExternalAddr != "" {
		c.GRPC.ExternalAddr = strings.TrimSpace(grpcExternalAddr)
	}
}

func isTestEnvironment() bool {

	for _, arg := range os.Args {
		if len(arg) > 5 && arg[:5] == "-test" {
			return true
		}
	}
	return false
}

func setDefaults(c *configModel, observabilityEnabledSet bool, storageMaxSizeSet bool, submitRateLimitSet bool, submitBurstSet bool) {
	if strings.TrimSpace(c.App.DisplayTimezone) == "" {
		c.App.DisplayTimezone = timex.DefaultDisplayTimezone
	}
	if strings.TrimSpace(c.App.Pprof.Addr) == "" {
		c.App.Pprof.Addr = "127.0.0.1:6060"
	}

	if c.Database.Type == "" {
		c.Database.Type = "sqlite"
	}
	if c.Database.SQLitePath == "" {
		c.Database.SQLitePath = "./data/stx.db"
	}

	if c.Sync.PreviewDataTTLMinutes <= 0 && c.Sync.PreviewDataTTLHours <= 0 {
		c.Sync.PreviewDataTTLMinutes = 24 * 60
	}
	if c.Sync.JobReconcilerIntervalSeconds == 0 {
		c.Sync.JobReconcilerIntervalSeconds = 10
	}
	if c.Sync.SubmitTimeoutSeconds <= 0 {
		c.Sync.SubmitTimeoutSeconds = 300
	}
	if c.Sync.StopTimeoutSeconds <= 0 {
		c.Sync.StopTimeoutSeconds = 300
	}
	if c.Sync.ExternalJobDiscoveryIntervalSeconds <= 0 {
		c.Sync.ExternalJobDiscoveryIntervalSeconds = 60
	}
	if c.Sync.ExternalJobDiscoveryMaxNewPerRound <= 0 {
		c.Sync.ExternalJobDiscoveryMaxNewPerRound = 200
	}
	if c.Sync.JobReconcilerClusterConcurrency <= 0 {
		c.Sync.JobReconcilerClusterConcurrency = 4
	}
	if c.Sync.JobReconcilerMaxBackoffSeconds <= 0 {
		c.Sync.JobReconcilerMaxBackoffSeconds = 120
	}
	if c.Sync.EngineRequestTimeoutSeconds <= 0 {
		c.Sync.EngineRequestTimeoutSeconds = 15
	}
	if !submitRateLimitSet && c.Sync.SubmitRateLimitPerCluster == 0 {
		c.Sync.SubmitRateLimitPerCluster = 30
	}
	if !submitBurstSet && c.Sync.SubmitBurstPerCluster == 0 {
		c.Sync.SubmitBurstPerCluster = 60
	}

	if c.Auth.DefaultAdminUsername == "" {
		c.Auth.DefaultAdminUsername = "admin"
	}
	if c.Auth.DefaultAdminPassword == "" {
		c.Auth.DefaultAdminPassword = "admin123"
	}
	if c.Auth.BcryptCost == 0 {
		c.Auth.BcryptCost = 10
	}

	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.Format == "" {
		c.Log.Format = "console"
	}
	if c.Log.Output == "" {
		c.Log.Output = "stdout"
	}

	if c.GRPC.Port == 0 {
		c.GRPC.Port = 17890
	}
	if c.GRPC.MaxRecvMsgSize == 0 {
		c.GRPC.MaxRecvMsgSize = 16
	}
	if c.GRPC.MaxSendMsgSize == 0 {
		c.GRPC.MaxSendMsgSize = 16
	}
	if c.GRPC.HeartbeatInterval == 0 {
		c.GRPC.HeartbeatInterval = 10
	}
	if c.GRPC.HeartbeatTimeout == 0 {
		c.GRPC.HeartbeatTimeout = 30
	}

	if c.Storage.BaseDir == "" {
		c.Storage.BaseDir = "./data/storage"
	}
	if c.Storage.PackagesDir == "" {
		c.Storage.PackagesDir = "./lib/packages"
	}
	if c.Storage.PluginsDir == "" {
		c.Storage.PluginsDir = "./lib/plugins"
	}
	if c.Storage.TempDir == "" {
		c.Storage.TempDir = "./data/storage/temp"
	}
	if c.Storage.MaxPackageSize == 0 {
		c.Storage.MaxPackageSize = 2048
	}
	if c.Storage.CleanupIntervalHours == 0 {
		c.Storage.CleanupIntervalHours = 24
	}

	if !observabilityEnabledSet {
		c.Observability.Enabled = true
	}

	if c.Observability.SeatunnelMetric.Path == "" {

		c.Observability.SeatunnelMetric.Path = "/hazelcast/rest/instance/metrics"
	}
	if c.Observability.SeatunnelMetric.ProbeTimeoutSeconds <= 0 {
		c.Observability.SeatunnelMetric.ProbeTimeoutSeconds = 2
	}

	if strings.TrimSpace(c.Observability.Storage.Dir) == "" {
		c.Observability.Storage.Dir = "./data/tsdb"
	}

	c.Observability.Storage.MaxSizeSet = storageMaxSizeSet

	if strings.TrimSpace(c.Observability.ScrapeInterval) == "" {
		c.Observability.ScrapeInterval = "15s"
	}
	if strings.TrimSpace(c.Observability.EvalInterval) == "" {
		c.Observability.EvalInterval = "15s"
	}

	if strings.TrimSpace(c.Observability.QueryTimeout) == "" {
		c.Observability.QueryTimeout = "8s"
	}

	if c.Observability.MaxSamples == 0 {
		c.Observability.MaxSamples = 10000000
	}

	if c.Observability.SampleLimit == 0 {
		c.Observability.SampleLimit = 50000
	}
}

func validateConfig(c *configModel) error {
	if c == nil {
		return nil
	}
	if err := validatePprofConfig(c.App.Pprof); err != nil {
		return err
	}
	if err := validateOptionalHTTPURL("app.external_url", c.App.ExternalURL); err != nil {
		return err
	}
	if err := validateOptionalHTTPURL("app.public_url", c.App.PublicURL); err != nil {
		return err
	}
	if !c.Observability.Enabled {
		return nil
	}

	if strings.TrimSpace(c.Observability.Storage.Dir) == "" {
		return fmt.Errorf("observability.storage.dir is required when observability.enabled=true")
	}
	if err := validateObservabilityRetention(c.Observability.Storage.Retention); err != nil {
		return err
	}
	if c.Observability.Storage.MaxSize < 0 {
		return fmt.Errorf("observability.storage.max_size must be >= 0 (0 means unlimited)")
	}
	if err := validateObservabilityDuration("observability.scrape_interval", c.Observability.ScrapeInterval); err != nil {
		return err
	}
	if err := validateObservabilityDuration("observability.eval_interval", c.Observability.EvalInterval); err != nil {
		return err
	}
	if err := validateObservabilityDuration("observability.query_timeout", c.Observability.QueryTimeout); err != nil {
		return err
	}
	if c.Observability.MaxSamples <= 0 {
		return fmt.Errorf("observability.max_samples must be > 0")
	}
	if c.Observability.SampleLimit < 0 {
		return fmt.Errorf("observability.sample_limit must be >= 0")
	}
	return nil
}

func validatePprofConfig(p PprofConfig) error {
	if !p.Enabled {
		return nil
	}
	addr := strings.TrimSpace(p.Addr)
	if addr == "" {
		return fmt.Errorf("app.pprof.addr is required when app.pprof.enabled=true")
	}
	if _, port, err := net.SplitHostPort(addr); err != nil {
		return fmt.Errorf("app.pprof.addr must be host:port: %w", err)
	} else if strings.TrimSpace(port) == "" {
		return fmt.Errorf("app.pprof.addr must include a port")
	}
	return nil
}

func validateOptionalHTTPURL(name, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%s parse failed: %w", name, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%s must start with http:// or https://", name)
	}
	if strings.TrimSpace(u.Host) == "" {
		return fmt.Errorf("%s must include host", name)
	}
	return nil
}

func validateRequiredPath(name, raw string) error {
	path := strings.TrimSpace(raw)
	if path == "" {
		return fmt.Errorf("%s is required when observability.enabled=true", name)
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("%s must start with '/'", name)
	}
	return nil
}

func validateObservabilityDuration(name, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("%s is required when observability.enabled=true", name)
	}
	d, err := model.ParseDuration(trimmed)
	if err != nil {
		return fmt.Errorf("%s must be a valid duration such as 15s or 31d: %w", name, err)
	}
	if d <= 0 {
		return fmt.Errorf("%s must be greater than 0", name)
	}
	return nil
}

func validateObservabilityRetention(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	d, err := model.ParseDuration(trimmed)
	if err != nil {
		return fmt.Errorf("observability.storage.retention must be a valid duration such as 30d or 90d: %w", err)
	}
	if d < 0 {
		return fmt.Errorf("observability.storage.retention must be >= 0 (empty or 0 disables time-based retention)")
	}
	return nil
}

func GetDisplayTimezone() string {
	return Config.App.DisplayTimezone
}

func GetDatabaseLegacyTimezone() string {
	return Config.Database.LegacyTimezone
}

func GetDatabaseType() string {
	return Config.Database.Type
}

func GetSQLitePath() string {
	return Config.Database.SQLitePath
}

func GetAuthConfig() authConfig {
	return Config.Auth
}

func GetStorageConfig() StorageConfig {
	return Config.Storage
}

func GetPackagesDir() string {
	if Config.Storage.PackagesDir != "" {
		return Config.Storage.PackagesDir
	}
	return "./lib/packages"
}

func GetPluginsDir() string {
	if Config.Storage.PluginsDir != "" {
		return Config.Storage.PluginsDir
	}
	return "./lib/plugins"
}

func GetTempDir() string {
	if Config.Storage.TempDir != "" {
		return Config.Storage.TempDir
	}
	return "./data/storage/temp"
}

func GetMaxPackageSize() int64 {
	if Config.Storage.MaxPackageSize > 0 {
		return Config.Storage.MaxPackageSize * 1024 * 1024
	}
	return 2048 * 1024 * 1024
}

func GetGRPCConfig() GRPCConfig {
	return Config.GRPC
}

func GetExternalURL() string {
	if Config == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(Config.App.ExternalURL), "/")
}

func GetPublicURL() string {
	if Config == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(Config.App.PublicURL), "/")
}

func GetConsoleURL() string {
	if Config == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(Config.App.ConsoleURL), "/")
}

func IsGRPCEnabled() bool {
	return Config.GRPC.Enabled
}

func GetGRPCPort() int {
	if Config.GRPC.Port > 0 {
		return Config.GRPC.Port
	}
	return 17890
}

func GetGRPCExternalAddr() string {
	if Config == nil {
		return ""
	}
	return strings.TrimSpace(Config.GRPC.ExternalAddr)
}
