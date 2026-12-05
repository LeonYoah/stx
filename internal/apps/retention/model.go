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
package retention

import (
	"errors"
	"time"
)

type Mode string

const (
	ModeInherit Mode = "inherit"
	ModeCustom  Mode = "custom"
	ModeNever   Mode = "never"
)

const (
	DomainDefault                = "default"
	DomainAuditLogs              = "audit_logs"
	DomainCommandLogs            = "command_logs"
	DomainAlertHistory           = "alert_history"
	DomainNotificationDeliveries = "notification_deliveries"
	DomainErrorDiagnostics       = "error_diagnostics"
	DomainProcessEvents          = "process_events"
)

const (
	DefaultRetentionDays = 90
	MaxRetentionDays     = 3650
)

var Domains = []string{
	DomainAuditLogs,
	DomainCommandLogs,
	DomainAlertHistory,
	DomainNotificationDeliveries,
	DomainErrorDiagnostics,
	DomainProcessEvents,
}

var (
	ErrInvalidRequest        = errors.New("invalid data retention request")
	ErrRepositoryUnavailable = errors.New("data retention repository unavailable")
)

type Setting struct {
	Domain      string     `json:"domain" gorm:"primaryKey;size:64"`
	Mode        Mode       `json:"mode" gorm:"size:16;not null;default:inherit"`
	Days        int        `json:"days" gorm:"not null;default:0"`
	LastRunAt   *time.Time `json:"last_run_at,omitempty"`
	LastDeleted int64      `json:"last_deleted" gorm:"not null;default:0"`
	UpdatedAt   time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (Setting) TableName() string {
	return "data_retention_settings"
}

type DomainInfo struct {
	Key           string     `json:"key"`
	Mode          Mode       `json:"mode"`
	Days          int        `json:"days"`
	EffectiveDays int        `json:"effective_days"`
	LastRunAt     *time.Time `json:"last_run_at,omitempty"`
	LastDeleted   int64      `json:"last_deleted"`
}

type SettingsInfo struct {
	DefaultDays int           `json:"default_days"`
	Domains     []*DomainInfo `json:"domains"`
}

type DomainUpdate struct {
	Key  string `json:"key"`
	Mode Mode   `json:"mode"`
	Days int    `json:"days"`
}

type UpdateRequest struct {
	DefaultDays *int           `json:"default_days,omitempty"`
	Domains     []DomainUpdate `json:"domains,omitempty"`
}

type SettingsResponse struct {
	ErrorMsg string        `json:"error_msg"`
	Data     *SettingsInfo `json:"data"`
}
