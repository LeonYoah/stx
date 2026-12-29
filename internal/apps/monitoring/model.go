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

package monitoring

import (
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
)

type Response struct {
	ErrorMsg string      `json:"error_msg"`
	Data     interface{} `json:"data"`
}

type EventStats struct {
	Started             int64 `json:"started"`
	Stopped             int64 `json:"stopped"`
	Crashed             int64 `json:"crashed"`
	Restarted           int64 `json:"restarted"`
	RestartFailed       int64 `json:"restart_failed"`
	RestartLimitReached int64 `json:"restart_limit_reached"`
	NodeOffline         int64 `json:"node_offline"`
	NodeRecovered       int64 `json:"node_recovered"`
}

func (e *EventStats) CriticalCount() int64 {
	if e == nil {
		return 0
	}
	return e.Crashed + e.RestartFailed + e.RestartLimitReached + e.NodeOffline
}

type OverviewStats struct {
	TotalClusters     int   `json:"total_clusters"`
	HealthyClusters   int   `json:"healthy_clusters"`
	DegradedClusters  int   `json:"degraded_clusters"`
	UnhealthyClusters int   `json:"unhealthy_clusters"`
	UnknownClusters   int   `json:"unknown_clusters"`
	TotalNodes        int   `json:"total_nodes"`
	OnlineNodes       int   `json:"online_nodes"`
	OfflineNodes      int   `json:"offline_nodes"`
	CrashedEvents24h  int64 `json:"crashed_events_24h"`
	RestartFailed24h  int64 `json:"restart_failed_events_24h"`
	ActiveAlerts1h    int64 `json:"active_alerts_1h"`
}

type ClusterMonitoringSummary struct {
	ClusterID              uint       `json:"cluster_id"`
	ClusterName            string     `json:"cluster_name"`
	Status                 string     `json:"status"`
	HealthStatus           string     `json:"health_status"`
	TotalNodes             int        `json:"total_nodes"`
	OnlineNodes            int        `json:"online_nodes"`
	OfflineNodes           int        `json:"offline_nodes"`
	CrashedEvents24h       int64      `json:"crashed_events_24h"`
	RestartFailedEvents24h int64      `json:"restart_failed_events_24h"`
	ActiveAlerts1h         int64      `json:"active_alerts_1h"`
	LastEventAt            *time.Time `json:"last_event_at"`
}

type OverviewData struct {
	GeneratedAt   time.Time                   `json:"generated_at"`
	Stats         *OverviewStats              `json:"stats"`
	EventStats24h *EventStats                 `json:"event_stats_24h"`
	Clusters      []*ClusterMonitoringSummary `json:"clusters"`
}

type ClusterBaseInfo struct {
	ClusterID    uint   `json:"cluster_id"`
	ClusterName  string `json:"cluster_name"`
	Status       string `json:"status"`
	HealthStatus string `json:"health_status"`
}

type ClusterDetailStats struct {
	TotalNodes             int   `json:"total_nodes"`
	OnlineNodes            int   `json:"online_nodes"`
	OfflineNodes           int   `json:"offline_nodes"`
	CrashedEvents24h       int64 `json:"crashed_events_24h"`
	RestartFailedEvents24h int64 `json:"restart_failed_events_24h"`
	ActiveAlerts1h         int64 `json:"active_alerts_1h"`
}

type NodeSnapshot struct {
	NodeID     uint   `json:"node_id"`
	HostID     uint   `json:"host_id"`
	HostName   string `json:"host_name"`
	HostIP     string `json:"host_ip"`
	Role       string `json:"role"`
	Status     string `json:"status"`
	IsOnline   bool   `json:"is_online"`
	ProcessPID int    `json:"process_pid"`
}

type ClusterOverviewData struct {
	GeneratedAt   time.Time                       `json:"generated_at"`
	Cluster       *ClusterBaseInfo                `json:"cluster"`
	Stats         *ClusterDetailStats             `json:"stats"`
	EventStats24h *EventStats                     `json:"event_stats_24h"`
	EventStats1h  *EventStats                     `json:"event_stats_1h"`
	MonitorConfig *monitor.MonitorConfig          `json:"monitor_config"`
	Nodes         []*NodeSnapshot                 `json:"nodes"`
	RecentEvents  []*monitor.ProcessEventWithHost `json:"recent_events"`
}

type AlertSeverity string

const (
	AlertSeverityWarning AlertSeverity = "warning"

	AlertSeverityCritical AlertSeverity = "critical"
)

type AlertStatus string

const (
	AlertStatusFiring AlertStatus = "firing"

	AlertStatusAcknowledged AlertStatus = "acknowledged"

	AlertStatusSilenced AlertStatus = "silenced"
)

type AlertSourceType string

const (
	AlertSourceTypePlatformHealth AlertSourceType = "platform_health"

	AlertSourceTypeMetric AlertSourceType = "metric"

	AlertSourceTypeJob AlertSourceType = "job"
)

type AlertLifecycleStatus string

const (
	AlertLifecycleStatusFiring AlertLifecycleStatus = "firing"

	AlertLifecycleStatusResolved AlertLifecycleStatus = "resolved"
)

type AlertDisplayStatus string

const (
	AlertDisplayStatusFiring AlertDisplayStatus = "firing"

	AlertDisplayStatusResolved AlertDisplayStatus = "resolved"

	AlertDisplayStatusClosed AlertDisplayStatus = "closed"
)

type AlertHandlingStatus string

const (
	AlertHandlingStatusPending AlertHandlingStatus = "pending"

	AlertHandlingStatusAcknowledged AlertHandlingStatus = "acknowledged"

	AlertHandlingStatusSilenced AlertHandlingStatus = "silenced"

	AlertHandlingStatusClosed AlertHandlingStatus = "closed"
)

const (
	AlertRuleKeyProcessCrashed = "process_crashed"

	AlertRuleKeyProcessRestartFailed = "process_restart_failed"

	AlertRuleKeyProcessRestartLimitReached = "process_restart_limit_reached"

	AlertRuleKeyClusterRestartRequested = "cluster_restart_requested"

	AlertRuleKeyNodeStopRequested = "node_stop_requested"

	AlertRuleKeyNodeOffline = "node_offline"

	AlertRuleKeyPlatformServerMemoryHigh = "stx_server_memory_high"

	AlertRuleKeyPlatformServerHTTP5xxRatioHigh = "stx_server_http_5xx_ratio_high"

	AlertRuleKeyPlatformTSDBCompactionFailed = "stx_tsdb_compaction_failed"

	AlertRuleKeyPlatformAgentMemoryHigh = "stx_agent_memory_high"

	AlertRuleKeyPlatformAgentVersionMismatch = "stx_agent_version_mismatch"
)

type AlertInstanceFilter struct {
	SourceType AlertSourceType `json:"source_type"`

	Scope           string               `json:"scope"`
	ClusterID       string               `json:"cluster_id"`
	Environment     string               `json:"environment,omitempty"`
	Severity        AlertSeverity        `json:"severity"`
	Status          AlertDisplayStatus   `json:"status"`
	LifecycleStatus AlertLifecycleStatus `json:"lifecycle_status"`
	HandlingStatus  AlertHandlingStatus  `json:"handling_status"`
	StartTime       *time.Time           `json:"start_time"`
	EndTime         *time.Time           `json:"end_time"`
	Page            int                  `json:"page"`
	PageSize        int                  `json:"page_size"`

	Unbounded bool `json:"-"`
}

type AlertInstanceStats struct {
	Firing   int64 `json:"firing"`
	Resolved int64 `json:"resolved"`
	Closed   int64 `json:"closed"`
}

type AlertInstance struct {
	AlertID    string          `json:"alert_id"`
	SourceType AlertSourceType `json:"source_type"`

	Scope           string                  `json:"scope"`
	ClusterID       string                  `json:"cluster_id"`
	ClusterName     string                  `json:"cluster_name"`
	Environment     string                  `json:"environment,omitempty"`
	Severity        AlertSeverity           `json:"severity"`
	AlertName       string                  `json:"alert_name"`
	AlertNameEN     string                  `json:"alert_name_en,omitempty"`
	RuleKey         string                  `json:"rule_key"`
	Summary         string                  `json:"summary"`
	Description     string                  `json:"description"`
	Status          AlertDisplayStatus      `json:"status"`
	LifecycleStatus AlertLifecycleStatus    `json:"lifecycle_status"`
	HandlingStatus  AlertHandlingStatus     `json:"handling_status"`
	CreatedAt       time.Time               `json:"created_at"`
	FiringAt        time.Time               `json:"firing_at"`
	ResolvedAt      *time.Time              `json:"resolved_at,omitempty"`
	LastSeenAt      time.Time               `json:"last_seen_at"`
	AcknowledgedBy  string                  `json:"acknowledged_by,omitempty"`
	AcknowledgedAt  *time.Time              `json:"acknowledged_at,omitempty"`
	SilencedBy      string                  `json:"silenced_by,omitempty"`
	SilencedUntil   *time.Time              `json:"silenced_until,omitempty"`
	ClosedBy        string                  `json:"closed_by,omitempty"`
	ClosedAt        *time.Time              `json:"closed_at,omitempty"`
	LatestNote      string                  `json:"latest_note,omitempty"`
	SourceRef       *AlertInstanceSourceRef `json:"source_ref,omitempty"`
}

type AlertInstanceSourceRef struct {
	EventID     uint   `json:"event_id,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	EventType   string `json:"event_type,omitempty"`
	ProcessName string `json:"process_name,omitempty"`
	Hostname    string `json:"hostname,omitempty"`
	Receiver    string `json:"receiver,omitempty"`
	Env         string `json:"env,omitempty"`

	OriginalAlertName string `json:"original_alert_name,omitempty"`

	TaskID          uint   `json:"task_id,omitempty"`
	TaskName        string `json:"task_name,omitempty"`
	JobID           uint   `json:"job_id,omitempty"`
	EngineJobID     string `json:"engine_job_id,omitempty"`
	TriggerSource   string `json:"trigger_source,omitempty"`
	OccurrenceCount int    `json:"occurrence_count,omitempty"`
	Link            string `json:"link,omitempty"`

	ResolveReason string `json:"resolve_reason,omitempty"`

	RemindersPaused bool `json:"reminders_paused,omitempty"`
}

type AlertInstanceListData struct {
	GeneratedAt time.Time           `json:"generated_at"`
	Page        int                 `json:"page"`
	PageSize    int                 `json:"page_size"`
	Total       int64               `json:"total"`
	Stats       *AlertInstanceStats `json:"stats"`
	Alerts      []*AlertInstance    `json:"alerts"`
}

type AcknowledgeAlertRequest struct {
	Note string `json:"note"`
}

type SilenceAlertRequest struct {
	DurationMinutes int    `json:"duration_minutes"`
	Note            string `json:"note"`
}

func (r *SilenceAlertRequest) Validate() error {
	if r == nil {
		return fmt.Errorf("empty request")
	}
	if r.DurationMinutes < 1 || r.DurationMinutes > 7*24*60 {
		return fmt.Errorf("duration_minutes must be between 1 and 10080")
	}
	return nil
}

type AlertInstanceActionResult struct {
	AlertID        string              `json:"alert_id"`
	Status         AlertDisplayStatus  `json:"status,omitempty"`
	HandlingStatus AlertHandlingStatus `json:"handling_status"`
	AcknowledgedBy string              `json:"acknowledged_by,omitempty"`
	AcknowledgedAt *time.Time          `json:"acknowledged_at,omitempty"`
	SilencedBy     string              `json:"silenced_by,omitempty"`
	SilencedUntil  *time.Time          `json:"silenced_until,omitempty"`
	ClosedBy       string              `json:"closed_by,omitempty"`
	ClosedAt       *time.Time          `json:"closed_at,omitempty"`
	LatestNote     string              `json:"latest_note,omitempty"`
}

type IntegrationTargetStatus struct {
	ClusterID   uint   `json:"cluster_id"`
	ClusterName string `json:"cluster_name"`
	Target      string `json:"target"`
	Scope       string `json:"scope,omitempty"`
	ScrapeStatus
}

type ScrapeStatus struct {
	Kind          string                  `json:"kind,omitempty"`
	URL           string                  `json:"url"`
	State         string                  `json:"state"`
	Healthy       bool                    `json:"healthy"`
	StatusCode    int                     `json:"status_code"`
	LastError     string                  `json:"last_error,omitempty"`
	LastScrapeAt  *time.Time              `json:"last_scrape_at,omitempty"`
	LastSuccessAt *time.Time              `json:"last_success_at,omitempty"`
	SwitchedFrom  *embedts.ScrapeFailure  `json:"switched_from,omitempty"`
	Failures      []embedts.ScrapeFailure `json:"failures,omitempty"`
}

type IntegrationComponentStatus struct {
	Name       string                     `json:"name"`
	URL        string                     `json:"url"`
	Healthy    bool                       `json:"healthy"`
	StatusCode int                        `json:"status_code"`
	Error      string                     `json:"error,omitempty"`
	Meta       map[string]string          `json:"meta,omitempty"`
	Targets    []*IntegrationTargetStatus `json:"targets,omitempty"`
}

type IntegrationStatusData struct {
	GeneratedAt time.Time                     `json:"generated_at"`
	Components  []*IntegrationComponentStatus `json:"components"`
}

type AlertPolicyCapabilityStatus string

const (
	AlertPolicyCapabilityStatusAvailable AlertPolicyCapabilityStatus = "available"

	AlertPolicyCapabilityStatusUnavailable AlertPolicyCapabilityStatus = "unavailable"

	AlertPolicyCapabilityStatusPlanned AlertPolicyCapabilityStatus = "planned"
)

const (
	AlertPolicyCapabilityKeyPlatformHealth = "platform_health"

	AlertPolicyCapabilityKeyMetricsTemplates = "metrics_templates"

	AlertPolicyCapabilityKeyWebhookNotification = "webhook_notification"

	AlertPolicyCapabilityKeyInAppNotification = "in_app_notification"
)

type AlertPolicyBuilderKind string

const (
	AlertPolicyBuilderKindPlatformHealth AlertPolicyBuilderKind = "platform_health"

	AlertPolicyBuilderKindMetricsTemplate AlertPolicyBuilderKind = "metrics_template"

	AlertPolicyBuilderKindSyncJob AlertPolicyBuilderKind = "sync_job"
)

type AlertPolicyExecutionStatus string

const (
	AlertPolicyExecutionStatusIdle AlertPolicyExecutionStatus = "idle"

	AlertPolicyExecutionStatusMatched AlertPolicyExecutionStatus = "matched"

	AlertPolicyExecutionStatusSent AlertPolicyExecutionStatus = "sent"

	AlertPolicyExecutionStatusFailed AlertPolicyExecutionStatus = "failed"

	AlertPolicyExecutionStatusPartial AlertPolicyExecutionStatus = "partial"
)

type AlertPolicyTemplateSummaryDTO struct {
	Key               string   `json:"key"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Category          string   `json:"category"`
	SourceKind        string   `json:"source_kind"`
	CapabilityKey     string   `json:"capability_key"`
	LegacyRuleKey     string   `json:"legacy_rule_key,omitempty"`
	MetricSource      string   `json:"metric_source,omitempty"`
	RequiredSignals   []string `json:"required_signals,omitempty"`
	SuggestedPromQL   string   `json:"suggested_promql,omitempty"`
	DefaultOperator   string   `json:"default_operator,omitempty"`
	DefaultThreshold  string   `json:"default_threshold,omitempty"`
	DefaultWindowMins int      `json:"default_window_minutes,omitempty"`
	Recommended       bool     `json:"recommended"`
}

type NotificationRecipientUserDTO struct {
	ID       uint64 `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Email    string `json:"email"`
	IsAdmin  bool   `json:"is_admin"`
}

type NotificationEmailSecurity string

const (
	NotificationEmailSecurityNone NotificationEmailSecurity = "none"

	NotificationEmailSecurityStartTLS NotificationEmailSecurity = "starttls"

	NotificationEmailSecuritySSL NotificationEmailSecurity = "ssl"
)

type NotificationChannelEmailConfig struct {
	Protocol   string                    `json:"protocol"`
	Security   NotificationEmailSecurity `json:"security"`
	Host       string                    `json:"host"`
	Port       int                       `json:"port"`
	Username   string                    `json:"username,omitempty"`
	Password   string                    `json:"password,omitempty"`
	From       string                    `json:"from"`
	FromName   string                    `json:"from_name,omitempty"`
	Recipients []string                  `json:"recipients"`
}

func (c *NotificationChannelEmailConfig) Validate() error {
	if c == nil {
		return fmt.Errorf("email config is required")
	}
	protocol := strings.ToLower(strings.TrimSpace(c.Protocol))
	if protocol == "" {
		protocol = "smtp"
	}
	if protocol != "smtp" {
		return fmt.Errorf("email protocol must be smtp")
	}
	switch NotificationEmailSecurity(strings.ToLower(strings.TrimSpace(string(c.Security)))) {
	case "", NotificationEmailSecurityNone, NotificationEmailSecurityStartTLS, NotificationEmailSecuritySSL:
	default:
		return fmt.Errorf("invalid email security mode")
	}
	if strings.TrimSpace(c.Host) == "" {
		return fmt.Errorf("email host is required")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("email port must be between 1 and 65535")
	}
	if strings.TrimSpace(c.Username) != "" && strings.TrimSpace(c.Password) == "" {
		return fmt.Errorf("email password is required when username is set")
	}
	if strings.TrimSpace(c.From) == "" {
		return fmt.Errorf("email from is required")
	}
	if _, err := mail.ParseAddress(strings.TrimSpace(c.From)); err != nil {
		return fmt.Errorf("invalid email from address")
	}
	for _, recipient := range c.Recipients {
		if strings.TrimSpace(recipient) == "" {
			return fmt.Errorf("email recipient must not be empty")
		}
		if _, err := mail.ParseAddress(strings.TrimSpace(recipient)); err != nil {
			return fmt.Errorf("invalid email recipient address")
		}
	}
	return nil
}

func (c *NotificationChannelEmailConfig) Normalize() *NotificationChannelEmailConfig {
	if c == nil {
		return nil
	}
	normalized := *c
	normalized.Protocol = strings.ToLower(strings.TrimSpace(normalized.Protocol))
	if normalized.Protocol == "" {
		normalized.Protocol = "smtp"
	}
	normalized.Security = NotificationEmailSecurity(strings.ToLower(strings.TrimSpace(string(normalized.Security))))
	if normalized.Security == "" {
		normalized.Security = NotificationEmailSecuritySSL
	}
	normalized.Host = strings.TrimSpace(normalized.Host)
	normalized.Username = strings.TrimSpace(normalized.Username)
	normalized.Password = strings.TrimSpace(normalized.Password)
	normalized.From = strings.TrimSpace(normalized.From)
	normalized.FromName = strings.TrimSpace(normalized.FromName)
	normalized.Recipients = normalizeEmailRecipients(normalized.Recipients)
	return &normalized
}

type NotificationChannelConfig struct {
	Email *NotificationChannelEmailConfig `json:"email,omitempty"`
}

func normalizeEmailRecipients(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

type AlertPolicyDTO struct {
	ID                     uint                       `json:"id"`
	Name                   string                     `json:"name"`
	Description            string                     `json:"description"`
	PolicyType             AlertPolicyBuilderKind     `json:"policy_type"`
	TemplateKey            string                     `json:"template_key,omitempty"`
	LegacyRuleKey          string                     `json:"legacy_rule_key,omitempty"`
	ClusterID              string                     `json:"cluster_id,omitempty"`
	Severity               AlertSeverity              `json:"severity"`
	Enabled                bool                       `json:"enabled"`
	CooldownMinutes        int                        `json:"cooldown_minutes"`
	SendRecovery           bool                       `json:"send_recovery"`
	Conditions             []*AlertPolicyConditionDTO `json:"conditions"`
	NotificationChannelIDs []uint                     `json:"notification_channel_ids"`
	ReceiverUserIDs        []uint64                   `json:"receiver_user_ids"`
	MatchCount             int                        `json:"match_count"`
	DeliveryCount          int                        `json:"delivery_count"`
	LastMatchedAt          *time.Time                 `json:"last_matched_at,omitempty"`
	LastDeliveredAt        *time.Time                 `json:"last_delivered_at,omitempty"`
	LastExecutionStatus    AlertPolicyExecutionStatus `json:"last_execution_status"`
	LastExecutionError     string                     `json:"last_execution_error,omitempty"`
	CreatedAt              time.Time                  `json:"created_at"`
	UpdatedAt              time.Time                  `json:"updated_at"`

	TaskID          uint   `json:"task_id,omitempty"`
	TaskName        string `json:"task_name,omitempty"`
	NotifyTaskOwner bool   `json:"notify_task_owner"`
}

type AlertPolicyListFilter struct {
	PolicyType AlertPolicyBuilderKind
	TaskID     uint
}

type AlertPolicyListData struct {
	GeneratedAt time.Time         `json:"generated_at"`
	Total       int               `json:"total"`
	Policies    []*AlertPolicyDTO `json:"policies"`
}

type UpsertAlertPolicyRequest struct {
	Name                   string                     `json:"name"`
	Description            string                     `json:"description"`
	PolicyType             AlertPolicyBuilderKind     `json:"policy_type"`
	TemplateKey            string                     `json:"template_key"`
	LegacyRuleKey          string                     `json:"legacy_rule_key"`
	ClusterID              string                     `json:"cluster_id"`
	Severity               AlertSeverity              `json:"severity"`
	Enabled                *bool                      `json:"enabled"`
	CooldownMinutes        *int                       `json:"cooldown_minutes"`
	SendRecovery           *bool                      `json:"send_recovery"`
	Conditions             []*AlertPolicyConditionDTO `json:"conditions"`
	NotificationChannelIDs []uint                     `json:"notification_channel_ids"`
	ReceiverUserIDs        []uint64                   `json:"receiver_user_ids"`

	TaskID uint `json:"task_id"`

	NotifyTaskOwner *bool `json:"notify_task_owner"`
}

func (r *UpsertAlertPolicyRequest) Validate() error {
	if r == nil {
		return fmt.Errorf("empty request")
	}
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("name is required")
	}

	if r.PolicyType != AlertPolicyBuilderKindSyncJob {
		return ErrAlertPolicyUseClusterRules
	}
	switch r.Severity {
	case AlertSeverityWarning, AlertSeverityCritical:
	default:
		return fmt.Errorf("invalid severity")
	}
	if r.CooldownMinutes != nil && (*r.CooldownMinutes < 0 || *r.CooldownMinutes > 7*24*60) {
		return fmt.Errorf("cooldown_minutes must be between 0 and 10080")
	}
	{

		if r.TaskID == 0 {
			return ErrAlertPolicySyncJobTaskRequired
		}
		ruleCount := 0
		paramsCount := 0
		hasCDCDelay := false
		for _, condition := range r.Conditions {
			if condition == nil {
				return ErrAlertPolicySyncJobInvalidRule
			}
			key := strings.TrimSpace(condition.MetricKey)
			switch {
			case key == syncJobCDCDelayParamsKey:

				paramsCount++
			case syncalert.IsTaskRule(key):
				ruleCount++
				hasCDCDelay = hasCDCDelay || key == syncalert.RuleCDCDelayHigh
			default:
				return ErrAlertPolicySyncJobInvalidRule
			}

			if key == syncalert.RuleCDCDelayHigh || key == syncJobCDCDelayParamsKey {
				if _, _, err := cdcDelayConditionParams(condition); err != nil {
					return err
				}
			}
		}

		if ruleCount == 0 || paramsCount > 1 || (hasCDCDelay && paramsCount > 0) {
			return ErrAlertPolicySyncJobInvalidRule
		}
		if len(r.NotificationChannelIDs) == 0 {
			return ErrAlertPolicySyncJobChannelRequired
		}
	}
	for _, condition := range r.Conditions {
		if condition == nil {
			return fmt.Errorf("conditions must not contain null")
		}
		if strings.TrimSpace(condition.Operator) == "" {
			return fmt.Errorf("condition operator is required")
		}
		switch strings.TrimSpace(condition.Operator) {
		case ">", ">=", "<", "<=", "==", "!=":
		default:
			return fmt.Errorf("invalid condition operator")
		}
		if condition.WindowMinutes < 0 || condition.WindowMinutes > 7*24*60 {
			return fmt.Errorf("condition window_minutes must be between 0 and 10080")
		}
	}
	for _, receiverUserID := range r.ReceiverUserIDs {
		if receiverUserID == 0 {
			return fmt.Errorf("receiver_user_ids must not contain zero")
		}
	}
	return nil
}

type NotifiableUserListData struct {
	GeneratedAt            time.Time                       `json:"generated_at"`
	Users                  []*NotificationRecipientUserDTO `json:"users"`
	DefaultReceiverUserIDs []uint64                        `json:"default_receiver_user_ids"`
}

type NotificationChannelDTO struct {
	ID          uint                       `json:"id"`
	Name        string                     `json:"name"`
	Type        NotificationChannelType    `json:"type"`
	Enabled     bool                       `json:"enabled"`
	Endpoint    string                     `json:"endpoint"`
	Secret      string                     `json:"secret"`
	Config      *NotificationChannelConfig `json:"config,omitempty"`
	Description string                     `json:"description"`
	CreatedAt   time.Time                  `json:"created_at"`
	UpdatedAt   time.Time                  `json:"updated_at"`
}

type NotificationChannelListData struct {
	GeneratedAt time.Time                 `json:"generated_at"`
	Total       int                       `json:"total"`
	Channels    []*NotificationChannelDTO `json:"channels"`
}

type NotificationChannelTestResult struct {
	ChannelID    uint       `json:"channel_id"`
	DeliveryID   uint       `json:"delivery_id"`
	Status       string     `json:"status"`
	Receiver     string     `json:"receiver,omitempty"`
	SentAt       *time.Time `json:"sent_at,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	StatusCode   int        `json:"status_code,omitempty"`
	ResponseBody string     `json:"response_body,omitempty"`
}

type NotificationChannelConnectionTestResult struct {
	Status    string     `json:"status"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	LastError string     `json:"last_error,omitempty"`
}

type NotificationChannelTestRequest struct {
	ReceiverUserID uint64 `json:"receiver_user_id"`
}

type NotificationChannelDraftTestRequest struct {
	Channel        *UpsertNotificationChannelRequest `json:"channel"`
	ReceiverUserID uint64                            `json:"receiver_user_id"`

	ChannelID uint `json:"channel_id,omitempty"`
}

type NotificationChannelConnectionTestRequest struct {
	UpsertNotificationChannelRequest
	ChannelID uint `json:"channel_id,omitempty"`
}

func (r *NotificationChannelDraftTestRequest) Validate() error {
	if r == nil || r.Channel == nil {
		return fmt.Errorf("channel is required")
	}
	return r.Channel.Validate()
}

type NotificationDeliveryEventType string

const (
	NotificationDeliveryEventTypeFiring NotificationDeliveryEventType = "firing"

	NotificationDeliveryEventTypeResolved NotificationDeliveryEventType = "resolved"

	NotificationDeliveryEventTypeTest NotificationDeliveryEventType = "test"

	NotificationDeliveryEventTypeReminder NotificationDeliveryEventType = "reminder"
)

type NotificationDeliveryStatus string

const (
	NotificationDeliveryStatusPending NotificationDeliveryStatus = "pending"

	NotificationDeliveryStatusSending NotificationDeliveryStatus = "sending"

	NotificationDeliveryStatusSent NotificationDeliveryStatus = "sent"

	NotificationDeliveryStatusFailed NotificationDeliveryStatus = "failed"

	NotificationDeliveryStatusRetrying NotificationDeliveryStatus = "retrying"

	NotificationDeliveryStatusCanceled NotificationDeliveryStatus = "canceled"

	NotificationDeliveryStatusExhausted NotificationDeliveryStatus = "exhausted"
)

type AlertPolicyConditionDTO struct {
	MetricKey     string `json:"metric_key"`
	Operator      string `json:"operator"`
	Threshold     string `json:"threshold"`
	WindowMinutes int    `json:"window_minutes"`
}

type NotificationDeliveryFilter struct {
	ChannelID         uint                          `json:"channel_id"`
	PolicyID          uint                          `json:"policy_id"`
	Status            NotificationDeliveryStatus    `json:"status"`
	EventType         NotificationDeliveryEventType `json:"event_type"`
	ClusterID         string                        `json:"cluster_id"`
	Environment       string                        `json:"environment,omitempty"`
	ClusterIDs        []string                      `json:"-"`
	ExcludeClusterIDs []string                      `json:"-"`
	StartTime         *time.Time                    `json:"start_time"`
	EndTime           *time.Time                    `json:"end_time"`
	Page              int                           `json:"page"`
	PageSize          int                           `json:"page_size"`
}

type NotificationDeliveryDTO struct {
	ID                 uint       `json:"id"`
	AlertID            string     `json:"alert_id"`
	SourceType         string     `json:"source_type"`
	SourceKey          string     `json:"source_key"`
	PolicyID           uint       `json:"policy_id"`
	ClusterID          string     `json:"cluster_id,omitempty"`
	ClusterName        string     `json:"cluster_name,omitempty"`
	Environment        string     `json:"environment,omitempty"`
	AlertName          string     `json:"alert_name,omitempty"`
	ChannelID          uint       `json:"channel_id"`
	ChannelName        string     `json:"channel_name,omitempty"`
	EventType          string     `json:"event_type"`
	Status             string     `json:"status"`
	AttemptCount       int        `json:"attempt_count"`
	LastError          string     `json:"last_error,omitempty"`
	ResponseStatusCode int        `json:"response_status_code,omitempty"`
	SentAt             *time.Time `json:"sent_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type NotificationDeliveryListData struct {
	GeneratedAt time.Time                  `json:"generated_at"`
	Page        int                        `json:"page"`
	PageSize    int                        `json:"page_size"`
	Total       int64                      `json:"total"`
	Deliveries  []*NotificationDeliveryDTO `json:"deliveries"`
}

type UpsertNotificationChannelRequest struct {
	Name     string                  `json:"name"`
	Type     NotificationChannelType `json:"type"`
	Enabled  *bool                   `json:"enabled"`
	Endpoint string                  `json:"endpoint"`
	Secret   string                  `json:"secret"`

	ClearSecret bool                       `json:"clear_secret,omitempty"`
	Config      *NotificationChannelConfig `json:"config,omitempty"`
	Description string                     `json:"description"`
}

func (r *UpsertNotificationChannelRequest) Validate() error {
	if r == nil {
		return fmt.Errorf("empty request")
	}
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("name is required")
	}
	switch r.Type {
	case NotificationChannelTypeWebhook, NotificationChannelTypeEmail, NotificationChannelTypeWeCom, NotificationChannelTypeDingTalk, NotificationChannelTypeFeishu:
	default:
		return fmt.Errorf("invalid channel type")
	}
	if r.Type == NotificationChannelTypeEmail {
		if r.Config == nil || r.Config.Email == nil {
			return fmt.Errorf("email config is required")
		}
		if err := r.Config.Email.Validate(); err != nil {
			return err
		}
		return nil
	}
	if strings.TrimSpace(r.Endpoint) == "" {
		return fmt.Errorf("endpoint is required")
	}
	return nil
}

type RemoteAlertFilter struct {
	ClusterID string     `json:"cluster_id"`
	Status    string     `json:"status"`
	StartTime *time.Time `json:"start_time"`
	EndTime   *time.Time `json:"end_time"`
	Page      int        `json:"page"`
	PageSize  int        `json:"page_size"`
}

type RemoteAlertItem struct {
	ID             uint       `json:"id"`
	Fingerprint    string     `json:"fingerprint"`
	Status         string     `json:"status"`
	Receiver       string     `json:"receiver"`
	AlertName      string     `json:"alert_name"`
	Severity       string     `json:"severity"`
	ClusterID      string     `json:"cluster_id"`
	ClusterName    string     `json:"cluster_name"`
	Env            string     `json:"env"`
	Summary        string     `json:"summary"`
	Description    string     `json:"description"`
	StartsAt       int64      `json:"starts_at"`
	EndsAt         int64      `json:"ends_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	LastReceivedAt time.Time  `json:"last_received_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type RemoteAlertListData struct {
	GeneratedAt time.Time          `json:"generated_at"`
	Page        int                `json:"page"`
	PageSize    int                `json:"page_size"`
	Total       int64              `json:"total"`
	Alerts      []*RemoteAlertItem `json:"alerts"`
}

type ClusterHealthItem struct {
	ClusterID      uint   `json:"cluster_id"`
	ClusterName    string `json:"cluster_name"`
	Status         string `json:"status"`
	HealthStatus   string `json:"health_status"`
	TotalNodes     int    `json:"total_nodes"`
	OnlineNodes    int    `json:"online_nodes"`
	OfflineNodes   int    `json:"offline_nodes"`
	ActiveAlerts   int64  `json:"active_alerts"`
	CriticalAlerts int64  `json:"critical_alerts"`
}

type ClusterHealthData struct {
	GeneratedAt time.Time            `json:"generated_at"`
	Total       int                  `json:"total"`
	Clusters    []*ClusterHealthItem `json:"clusters"`
}

type PlatformHealthData struct {
	GeneratedAt       time.Time `json:"generated_at"`
	HealthStatus      string    `json:"health_status"`
	TotalClusters     int       `json:"total_clusters"`
	HealthyClusters   int       `json:"healthy_clusters"`
	DegradedClusters  int       `json:"degraded_clusters"`
	UnhealthyClusters int       `json:"unhealthy_clusters"`
	UnknownClusters   int       `json:"unknown_clusters"`
	ActiveAlerts      int64     `json:"active_alerts"`
	CriticalAlerts    int64     `json:"critical_alerts"`
}
