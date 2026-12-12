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

import "time"

type AlertRule struct {
	ID            uint          `json:"id" gorm:"primaryKey;autoIncrement"`
	ClusterID     uint          `json:"cluster_id" gorm:"not null;index;uniqueIndex:ux_monitoring_cluster_rule"`
	RuleKey       string        `json:"rule_key" gorm:"size:80;not null;uniqueIndex:ux_monitoring_cluster_rule"`
	RuleName      string        `json:"rule_name" gorm:"size:120;not null"`
	Description   string        `json:"description" gorm:"type:text"`
	Severity      AlertSeverity `json:"severity" gorm:"size:20;default:warning"`
	Enabled       bool          `json:"enabled" gorm:"not null"`
	Threshold     int           `json:"threshold" gorm:"default:1"`
	WindowSeconds int           `json:"window_seconds" gorm:"default:300"`
	CreatedAt     time.Time     `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt     time.Time     `json:"updated_at" gorm:"autoUpdateTime"`
}

func (AlertRule) TableName() string {
	return "monitoring_alert_rules"
}

type AlertPolicy struct {
	ID                         uint                       `json:"id" gorm:"primaryKey;autoIncrement"`
	Name                       string                     `json:"name" gorm:"size:160;not null;index"`
	Description                string                     `json:"description" gorm:"type:text"`
	PolicyType                 AlertPolicyBuilderKind     `json:"policy_type" gorm:"size:40;not null;index:idx_monitoring_policies_type_task,priority:1"`
	TemplateKey                string                     `json:"template_key" gorm:"size:120;index"`
	LegacyRuleKey              string                     `json:"legacy_rule_key" gorm:"size:120;index"`
	ClusterID                  string                     `json:"cluster_id" gorm:"size:64;index"`
	Severity                   AlertSeverity              `json:"severity" gorm:"size:20;default:warning"`
	Enabled                    bool                       `json:"enabled" gorm:"not null"`
	CooldownMinutes            int                        `json:"cooldown_minutes" gorm:"default:0"`
	SendRecovery               bool                       `json:"send_recovery" gorm:"not null"`
	PromQL                     string                     `json:"promql" gorm:"type:text"`
	ConditionsJSON             string                     `json:"conditions_json" gorm:"type:text"`
	NotificationChannelIDsJSON string                     `json:"notification_channel_ids_json" gorm:"type:text"`
	ReceiverUserIDsJSON        string                     `json:"receiver_user_ids_json" gorm:"type:text"`
	MatchCount                 int                        `json:"match_count" gorm:"default:0"`
	DeliveryCount              int                        `json:"delivery_count" gorm:"default:0"`
	LastMatchedAt              *time.Time                 `json:"last_matched_at"`
	LastDeliveredAt            *time.Time                 `json:"last_delivered_at"`
	LastExecutionStatus        AlertPolicyExecutionStatus `json:"last_execution_status" gorm:"size:20;default:idle"`
	LastExecutionError         string                     `json:"last_execution_error" gorm:"type:text"`
	TaskID                     uint                       `json:"task_id" gorm:"not null;default:0;index;index:idx_monitoring_policies_type_task,priority:2"`
	NotifyTaskOwner            bool                       `json:"notify_task_owner" gorm:"not null;default:false"`
	CreatedAt                  time.Time                  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt                  time.Time                  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (AlertPolicy) TableName() string {
	return "monitoring_alert_policies"
}

type AlertEventState struct {
	ID             uint        `json:"id" gorm:"primaryKey;autoIncrement"`
	EventID        uint        `json:"event_id" gorm:"not null;uniqueIndex"`
	ClusterID      uint        `json:"cluster_id" gorm:"not null;index"`
	Status         AlertStatus `json:"status" gorm:"size:20;not null;index"`
	AcknowledgedBy string      `json:"acknowledged_by" gorm:"size:100"`
	AcknowledgedAt *time.Time  `json:"acknowledged_at"`
	SilencedBy     string      `json:"silenced_by" gorm:"size:100"`
	SilencedUntil  *time.Time  `json:"silenced_until" gorm:"index"`
	Note           string      `json:"note" gorm:"type:text"`
	CreatedAt      time.Time   `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt      time.Time   `json:"updated_at" gorm:"autoUpdateTime"`
}

func (AlertEventState) TableName() string {
	return "monitoring_alert_event_states"
}

type AlertState struct {
	ID             uint                `json:"id" gorm:"primaryKey;autoIncrement"`
	SourceType     AlertSourceType     `json:"source_type" gorm:"size:40;not null;index"`
	SourceKey      string              `json:"source_key" gorm:"size:255;not null;uniqueIndex"`
	ClusterID      string              `json:"cluster_id" gorm:"size:64;index"`
	HandlingStatus AlertHandlingStatus `json:"handling_status" gorm:"size:20;not null;index"`
	AcknowledgedBy string              `json:"acknowledged_by" gorm:"size:100"`
	AcknowledgedAt *time.Time          `json:"acknowledged_at"`
	SilencedBy     string              `json:"silenced_by" gorm:"size:100"`
	SilencedUntil  *time.Time          `json:"silenced_until" gorm:"index"`
	ClosedBy       string              `json:"closed_by" gorm:"size:100"`
	ClosedAt       *time.Time          `json:"closed_at" gorm:"index"`
	Note           string              `json:"note" gorm:"type:text"`
	CreatedAt      time.Time           `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt      time.Time           `json:"updated_at" gorm:"autoUpdateTime"`
}

func (AlertState) TableName() string {
	return "monitoring_alert_states"
}

type NotificationChannelType string

const (
	NotificationChannelTypeWebhook  NotificationChannelType = "webhook"
	NotificationChannelTypeEmail    NotificationChannelType = "email"
	NotificationChannelTypeWeCom    NotificationChannelType = "wecom"
	NotificationChannelTypeDingTalk NotificationChannelType = "dingtalk"
	NotificationChannelTypeFeishu   NotificationChannelType = "feishu"
)

type NotificationChannel struct {
	ID          uint                    `json:"id" gorm:"primaryKey;autoIncrement"`
	Name        string                  `json:"name" gorm:"size:120;not null;index"`
	Type        NotificationChannelType `json:"type" gorm:"size:30;not null;index"`
	Enabled     bool                    `json:"enabled"`
	Endpoint    string                  `json:"endpoint" gorm:"size:500"`
	Secret      string                  `json:"-" gorm:"size:500"`
	ConfigJSON  string                  `json:"config_json" gorm:"type:text"`
	Description string                  `json:"description" gorm:"type:text"`
	DisabledAt  *time.Time              `json:"disabled_at,omitempty"`
	CreatedAt   time.Time               `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt   time.Time               `json:"updated_at" gorm:"autoUpdateTime"`
}

func (NotificationChannel) TableName() string {
	return "monitoring_notification_channels"
}

type NotificationRoute struct {
	ID                 uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	Name               string    `json:"name" gorm:"size:120;not null;index"`
	Enabled            bool      `json:"enabled"`
	SourceType         string    `json:"source_type" gorm:"size:40;index"`
	ClusterID          string    `json:"cluster_id" gorm:"size:64;index"`
	Severity           string    `json:"severity" gorm:"size:20;index"`
	RuleKey            string    `json:"rule_key" gorm:"size:80;index"`
	ChannelID          uint      `json:"channel_id" gorm:"not null;index"`
	SendResolved       bool      `json:"send_resolved"`
	MuteIfAcknowledged bool      `json:"mute_if_acknowledged"`
	MuteIfSilenced     bool      `json:"mute_if_silenced"`
	CreatedAt          time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt          time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (NotificationRoute) TableName() string {
	return "monitoring_notification_routes"
}

type NotificationDelivery struct {
	ID                  uint       `json:"id" gorm:"primaryKey;autoIncrement"`
	AlertID             string     `json:"alert_id" gorm:"size:255;index"`
	SourceType          string     `json:"source_type" gorm:"size:40;index"`
	SourceKey           string     `json:"source_key" gorm:"size:255;uniqueIndex:ux_monitoring_delivery_source_channel_event,priority:1"`
	PolicyID            uint       `json:"policy_id" gorm:"index"`
	ClusterID           string     `json:"cluster_id" gorm:"size:64;index"`
	ClusterName         string     `json:"cluster_name" gorm:"size:255"`
	AlertName           string     `json:"alert_name" gorm:"size:255"`
	ChannelID           uint       `json:"channel_id" gorm:"not null;index;uniqueIndex:ux_monitoring_delivery_source_channel_event,priority:2"`
	ChannelName         string     `json:"channel_name" gorm:"size:120"`
	EventType           string     `json:"event_type" gorm:"size:20;not null;uniqueIndex:ux_monitoring_delivery_source_channel_event,priority:3;index:idx_monitoring_delivery_status_type,priority:2"`
	Status              string     `json:"status" gorm:"size:20;not null;index:idx_monitoring_delivery_status_type,priority:1"`
	AttemptCount        int        `json:"attempt_count" gorm:"default:0"`
	LastError           string     `json:"last_error" gorm:"type:text"`
	RequestPayload      string     `json:"request_payload" gorm:"type:text"`
	ResponseStatusCode  int        `json:"response_status_code"`
	ResponseBodyExcerpt string     `json:"response_body_excerpt" gorm:"type:text"`
	SentAt              *time.Time `json:"sent_at"`
	CreatedAt           time.Time  `json:"created_at" gorm:"autoCreateTime;index"`
	UpdatedAt           time.Time  `json:"updated_at" gorm:"autoUpdateTime;index"`
}

func (NotificationDelivery) TableName() string {
	return "monitoring_notification_deliveries"
}

type RemoteAlertRecord struct {
	ID uint `json:"id" gorm:"primaryKey;autoIncrement"`

	Fingerprint string `json:"fingerprint" gorm:"size:255;not null;uniqueIndex:ux_monitoring_remote_alert,priority:1"`
	StartsAt    int64  `json:"starts_at" gorm:"not null;index;uniqueIndex:ux_monitoring_remote_alert,priority:2;index:idx_monitoring_remote_cluster_status_starts,priority:3"`

	Status      string `json:"status" gorm:"size:32;index;index:idx_monitoring_remote_cluster_status_starts,priority:2"`
	Receiver    string `json:"receiver" gorm:"size:200"`
	AlertName   string `json:"alert_name" gorm:"size:255;index"`
	Severity    string `json:"severity" gorm:"size:64"`
	ClusterID   string `json:"cluster_id" gorm:"size:64;index:idx_monitoring_remote_cluster_status_starts,priority:1"`
	ClusterName string `json:"cluster_name" gorm:"size:255"`
	Env         string `json:"env" gorm:"size:64"`

	GeneratorURL string `json:"generator_url" gorm:"size:1024"`
	Summary      string `json:"summary" gorm:"type:text"`
	Description  string `json:"description" gorm:"type:text"`

	LabelsJSON      string `json:"labels_json" gorm:"type:text"`
	AnnotationsJSON string `json:"annotations_json" gorm:"type:text"`

	EndsAt         int64      `json:"ends_at" gorm:"index"`
	ResolvedAt     *time.Time `json:"resolved_at" gorm:"index"`
	LastReceivedAt time.Time  `json:"last_received_at" gorm:"index"`
	CreatedAt      time.Time  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt      time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (RemoteAlertRecord) TableName() string {
	return "monitoring_remote_alerts"
}
