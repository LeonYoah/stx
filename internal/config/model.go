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

type configModel struct {
	App            AppConfig            `mapstructure:"app"`
	Sync           SyncConfig           `mapstructure:"sync"`
	Auth           authConfig           `mapstructure:"auth"`
	OAuth2         OAuth2Config         `mapstructure:"oauth2"`
	OAuthProviders OAuthProvidersConfig `mapstructure:"oauth_providers"`
	Database       DatabaseConfig       `mapstructure:"database"`
	Storage        StorageConfig        `mapstructure:"storage"`
	GRPC           GRPCConfig           `mapstructure:"grpc"`
	Log            logConfig            `mapstructure:"log"`
	Telemetry      TelemetryConfig      `mapstructure:"telemetry"`
	Observability  ObservabilityConfig  `mapstructure:"observability"`
}

type OAuth2Config struct {
	ClientID              string `mapstructure:"client_id"`
	ClientSecret          string `mapstructure:"client_secret"`
	RedirectURI           string `mapstructure:"redirect_uri"`
	AuthorizationEndpoint string `mapstructure:"authorization_endpoint"`
	TokenEndpoint         string `mapstructure:"token_endpoint"`
	UserEndpoint          string `mapstructure:"user_endpoint"`
}

type OAuthProviderConfig struct {
	Enabled      bool   `mapstructure:"enabled"`
	ClientID     string `mapstructure:"client_id"`
	ClientSecret string `mapstructure:"client_secret"`
	RedirectURI  string `mapstructure:"redirect_uri"`
}

type OAuthProvidersConfig struct {
	GitHub OAuthProviderConfig `mapstructure:"github"`
	Google OAuthProviderConfig `mapstructure:"google"`
}

type AppConfig struct {
	AppName           string `mapstructure:"app_name"`
	Env               string `mapstructure:"env"`
	Addr              string `mapstructure:"addr"`
	APIPrefix         string `mapstructure:"api_prefix"`
	SessionCookieName string `mapstructure:"session_cookie_name"`
	SessionSecret     string `mapstructure:"session_secret"`
	SessionDomain     string `mapstructure:"session_domain"`
	SessionAge        int    `mapstructure:"session_age"`
	SessionHttpOnly   bool   `mapstructure:"session_http_only"`
	SessionSecure     bool   `mapstructure:"session_secure"`

	ExternalURL string `mapstructure:"external_url"`
	PublicURL   string `mapstructure:"public_url"`
	ConsoleURL  string `mapstructure:"console_url"`

	DisplayTimezone string `mapstructure:"display_timezone"`

	Pprof PprofConfig `mapstructure:"pprof"`
}

type PprofConfig struct {
	Enabled bool   `mapstructure:"enabled"`
	Addr    string `mapstructure:"addr"`
}

type SyncConfig struct {
	PreviewDataTTLMinutes                 int   `mapstructure:"preview_data_ttl_minutes"`
	PreviewDataTTLHours                   int   `mapstructure:"preview_data_ttl_hours"`
	JobReconcilerIntervalSeconds          int   `mapstructure:"job_reconciler_interval_seconds"`
	JobReconcilerEventModeIntervalSeconds int   `mapstructure:"job_reconciler_event_mode_interval_seconds"`
	SubmitTimeoutSeconds                  int   `mapstructure:"submit_timeout_seconds"`
	ExternalJobDiscoveryEnabled           *bool `mapstructure:"external_job_discovery_enabled"`
	ExternalJobDiscoveryIntervalSeconds   int   `mapstructure:"external_job_discovery_interval_seconds"`
	ExternalJobDiscoveryMaxNewPerRound    int   `mapstructure:"external_job_discovery_max_new_per_round"`
	StopTimeoutSeconds                    int   `mapstructure:"stop_timeout_seconds"`
	JobReconcilerClusterConcurrency       int   `mapstructure:"job_reconciler_cluster_concurrency"`
	JobReconcilerMaxBackoffSeconds        int   `mapstructure:"job_reconciler_max_backoff_seconds"`
	EngineRequestTimeoutSeconds           int   `mapstructure:"engine_request_timeout_seconds"`
	SubmitRateLimitPerCluster             int   `mapstructure:"submit_rate_limit_per_cluster"`
	SubmitBurstPerCluster                 int   `mapstructure:"submit_burst_per_cluster"`
}

type authConfig struct {
	DefaultAdminUsername string `mapstructure:"default_admin_username"`
	DefaultAdminPassword string `mapstructure:"default_admin_password"`
	BcryptCost           int    `mapstructure:"bcrypt_cost"`
}

type DatabaseConfig struct {
	Enabled         bool   `mapstructure:"enabled"`
	Type            string `mapstructure:"type"`
	SQLitePath      string `mapstructure:"sqlite_path"`
	Host            string `mapstructure:"host"`
	Port            int    `mapstructure:"port"`
	Username        string `mapstructure:"username"`
	Password        string `mapstructure:"password"`
	Database        string `mapstructure:"database"`
	SSLMode         string `mapstructure:"ssl_mode"`
	MaxIdleConn     int    `mapstructure:"max_idle_conn"`
	MaxOpenConn     int    `mapstructure:"max_open_conn"`
	ConnMaxLifetime int    `mapstructure:"conn_max_lifetime"`
	ConnMaxIdleTime int    `mapstructure:"conn_max_idle_time"`
	SlowThresholdMs int    `mapstructure:"slow_threshold_ms"`
	LegacyTimezone  string `mapstructure:"legacy_timezone"`
	LogLevel        string `mapstructure:"log_level"`
}

type GRPCConfig struct {
	Enabled           bool   `mapstructure:"enabled"`
	Port              int    `mapstructure:"port"`
	ExternalAddr      string `mapstructure:"external_addr"`
	TLSEnabled        bool   `mapstructure:"tls_enabled"`
	CertFile          string `mapstructure:"cert_file"`
	KeyFile           string `mapstructure:"key_file"`
	CAFile            string `mapstructure:"ca_file"`
	MaxRecvMsgSize    int    `mapstructure:"max_recv_msg_size"`
	MaxSendMsgSize    int    `mapstructure:"max_send_msg_size"`
	HeartbeatInterval int    `mapstructure:"heartbeat_interval"`
	HeartbeatTimeout  int    `mapstructure:"heartbeat_timeout"`
}

type StorageConfig struct {
	BaseDir string `mapstructure:"base_dir"`

	PackagesDir string `mapstructure:"packages_dir"`

	PluginsDir string `mapstructure:"plugins_dir"`

	TempDir string `mapstructure:"temp_dir"`

	MaxPackageSize int64 `mapstructure:"max_package_size"`

	CleanupIntervalHours int `mapstructure:"cleanup_interval_hours"`
}

type logConfig struct {
	Level      string `mapstructure:"level"`
	Format     string `mapstructure:"format"`
	Output     string `mapstructure:"output"`
	FilePath   string `mapstructure:"file_path"`
	MaxSize    int    `mapstructure:"max_size"`
	MaxAge     int    `mapstructure:"max_age"`
	MaxBackups int    `mapstructure:"max_backups"`
	Compress   bool   `mapstructure:"compress"`
}

type TelemetryConfig struct {
	Enabled bool `mapstructure:"enabled"`

	Endpoint string `mapstructure:"endpoint"`
}

type ObservabilityConfig struct {
	Enabled bool `mapstructure:"enabled"`

	Storage ObservabilityStorageConfig `mapstructure:"storage"`

	ScrapeInterval string `mapstructure:"scrape_interval"`

	EvalInterval string `mapstructure:"eval_interval"`

	QueryTimeout string `mapstructure:"query_timeout"`

	MaxSamples int64 `mapstructure:"max_samples"`

	SampleLimit int64 `mapstructure:"sample_limit"`

	SeatunnelMetric ObservabilitySeatunnelMetricConfig `mapstructure:"seatunnel_metrics"`
}

type ObservabilityStorageConfig struct {
	Dir string `mapstructure:"dir"`

	Retention string `mapstructure:"retention"`

	MaxSize int64 `mapstructure:"max_size"`

	MaxSizeSet bool `mapstructure:"-"`
}

type ObservabilitySeatunnelMetricConfig struct {
	Path string `mapstructure:"path"`

	ProbeTimeoutSeconds int `mapstructure:"probe_timeout_seconds"`
}
