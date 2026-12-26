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

package host

import (
	"net"
	"net/url"
	"strings"
	"time"
)

type HostType string

const (
	HostTypeBareMetal  HostType = "bare_metal"
	HostTypeDocker     HostType = "docker"
	HostTypeKubernetes HostType = "kubernetes"
)

var ValidHostTypes = []HostType{HostTypeBareMetal, HostTypeDocker, HostTypeKubernetes}

func (t HostType) IsValid() bool {
	for _, valid := range ValidHostTypes {
		if t == valid {
			return true
		}
	}
	return false
}

type HostStatus string

const (
	HostStatusPending   HostStatus = "pending"
	HostStatusConnected HostStatus = "connected"
	HostStatusOffline   HostStatus = "offline"
	HostStatusError     HostStatus = "error"
)

type AgentStatus string

const (
	AgentStatusNotInstalled AgentStatus = "not_installed"
	AgentStatusInstalled    AgentStatus = "installed"
	AgentStatusOffline      AgentStatus = "offline"
)

type Host struct {
	ID          uint       `json:"id" gorm:"primaryKey;autoIncrement"`
	Name        string     `json:"name" gorm:"size:100;uniqueIndex;not null"`
	HostType    HostType   `json:"host_type" gorm:"size:20;not null;default:bare_metal;index"`
	Environment string     `json:"environment" gorm:"size:32;not null;default:'dev';index"`
	Description string     `json:"description" gorm:"type:text"`
	Status      HostStatus `json:"status" gorm:"size:20;default:pending;index"`

	CPUUsage    float64    `json:"cpu_usage" gorm:"type:decimal(5,2)"`
	MemoryUsage float64    `json:"memory_usage" gorm:"type:decimal(5,2)"`
	DiskUsage   float64    `json:"disk_usage" gorm:"type:decimal(5,2)"`
	LastCheck   *time.Time `json:"last_check"`

	IPAddress     string      `json:"ip_address" gorm:"size:45;index"`
	SSHPort       int         `json:"ssh_port" gorm:"default:22"`
	AgentID       string      `json:"agent_id" gorm:"size:100;index"`
	AgentStatus   AgentStatus `json:"agent_status" gorm:"size:20;default:not_installed;index:idx_hosts_agent_status_hb,priority:1"`
	AgentVersion  string      `json:"agent_version" gorm:"size:20"`
	OSType        string      `json:"os_type" gorm:"size:20"`
	Arch          string      `json:"arch" gorm:"size:20"`
	CPUCores      int         `json:"cpu_cores"`
	TotalMemory   int64       `json:"total_memory"`
	TotalDisk     int64       `json:"total_disk"`
	LastHeartbeat *time.Time  `json:"last_heartbeat" gorm:"index:idx_hosts_agent_status_hb,priority:2"`
	Timezone      string      `json:"timezone" gorm:"size:64"`

	DockerAPIURL     string `json:"docker_api_url" gorm:"size:255"`
	DockerTLSEnabled bool   `json:"docker_tls_enabled" gorm:"default:false"`
	DockerCertPath   string `json:"docker_cert_path" gorm:"size:255"`
	DockerVersion    string `json:"docker_version" gorm:"size:20"`

	K8sAPIURL                string     `json:"k8s_api_url" gorm:"size:255"`
	K8sNamespace             string     `json:"k8s_namespace" gorm:"size:100;default:default"`
	K8sKubeconfig            string     `json:"-" gorm:"type:text"`
	K8sToken                 string     `json:"-" gorm:"type:text"`
	K8sVersion               string     `json:"k8s_version" gorm:"size:128"`
	K8sAuthMode              string     `json:"k8s_auth_mode" gorm:"size:20;default:kubeconfig"`
	K8sAccessMode            string     `json:"k8s_access_mode" gorm:"size:32;default:in_cluster"`
	K8sCACert                string     `json:"k8s_ca_cert" gorm:"type:text"`
	K8sInsecureSkipTLS       bool       `json:"k8s_insecure_skip_tls" gorm:"default:false"`
	K8sDefaultServiceAccount string     `json:"k8s_default_service_account" gorm:"size:128"`
	K8sPermissionMode        string     `json:"k8s_permission_mode" gorm:"size:20"`
	K8sCredentialExpiresAt   *time.Time `json:"k8s_credential_expires_at"`

	CreatedAt time.Time `json:"created_at" gorm:"autoCreateTime;index"`
	UpdatedAt time.Time `json:"updated_at" gorm:"autoUpdateTime"`
	CreatedBy uint      `json:"created_by"`
}

func (Host) TableName() string {
	return "hosts"
}

func (h *Host) IsK8sCredentialExpired(now time.Time) bool {
	if h == nil || h.HostType != HostTypeKubernetes || h.K8sCredentialExpiresAt == nil {
		return false
	}
	return !h.K8sCredentialExpiresAt.After(now)
}

func (h *Host) IsOnline(timeout time.Duration) bool {
	return h.IsOnlineWithSince(timeout, time.Time{})
}

func (h *Host) IsOnlineWithSince(timeout time.Duration, since time.Time) bool {
	if h == nil {
		return false
	}
	if h.HostType == HostTypeKubernetes {
		return h.Status == HostStatusConnected && !h.IsK8sCredentialExpired(time.Now())
	}
	if h.LastHeartbeat == nil {
		return false
	}
	if !since.IsZero() && !h.LastHeartbeat.After(since) {
		return false
	}
	return time.Since(*h.LastHeartbeat) <= timeout
}

func ValidateIPAddress(ip string) bool {
	if ip == "" {
		return false
	}
	return net.ParseIP(ip) != nil
}

type HostFilter struct {
	Name        string      `json:"name"`
	HostType    HostType    `json:"host_type"`
	Environment *string     `json:"environment"`
	IPAddress   string      `json:"ip_address"`
	Status      HostStatus  `json:"status"`
	AgentStatus AgentStatus `json:"agent_status"`
	IsOnline    *bool       `json:"is_online"`
	Page        int         `json:"page"`
	PageSize    int         `json:"page_size"`
}

type HostInfo struct {
	ID          uint       `json:"id"`
	Name        string     `json:"name"`
	HostType    HostType   `json:"host_type"`
	Environment string     `json:"environment"`
	Description string     `json:"description"`
	Status      HostStatus `json:"status"`

	CPUUsage    float64    `json:"cpu_usage"`
	MemoryUsage float64    `json:"memory_usage"`
	DiskUsage   float64    `json:"disk_usage"`
	IsOnline    bool       `json:"is_online"`
	LastCheck   *time.Time `json:"last_check"`

	IPAddress     string      `json:"ip_address,omitempty"`
	SSHPort       int         `json:"ssh_port,omitempty"`
	AgentID       string      `json:"agent_id,omitempty"`
	AgentStatus   AgentStatus `json:"agent_status,omitempty"`
	AgentVersion  string      `json:"agent_version,omitempty"`
	OSType        string      `json:"os_type,omitempty"`
	Arch          string      `json:"arch,omitempty"`
	CPUCores      int         `json:"cpu_cores,omitempty"`
	TotalMemory   int64       `json:"total_memory,omitempty"`
	TotalDisk     int64       `json:"total_disk,omitempty"`
	LastHeartbeat *time.Time  `json:"last_heartbeat,omitempty"`
	Timezone      string      `json:"timezone,omitempty"`

	DockerAPIURL     string `json:"docker_api_url,omitempty"`
	DockerTLSEnabled bool   `json:"docker_tls_enabled,omitempty"`
	DockerVersion    string `json:"docker_version,omitempty"`

	K8sAPIURL                string     `json:"k8s_api_url,omitempty"`
	K8sNamespace             string     `json:"k8s_namespace,omitempty"`
	K8sVersion               string     `json:"k8s_version,omitempty"`
	K8sAuthMode              string     `json:"k8s_auth_mode,omitempty"`
	K8sAccessMode            string     `json:"k8s_access_mode,omitempty"`
	K8sInsecureSkipTLS       bool       `json:"k8s_insecure_skip_tls,omitempty"`
	K8sDefaultServiceAccount string     `json:"k8s_default_service_account,omitempty"`
	K8sPermissionMode        string     `json:"k8s_permission_mode,omitempty"`
	K8sCredentialExpiresAt   *time.Time `json:"k8s_credential_expires_at,omitempty"`
	K8sCredentialWarning     string     `json:"k8s_credential_warning,omitempty"`
	HasK8sKubeconfig         bool       `json:"has_k8s_kubeconfig,omitempty"`
	HasK8sToken              bool       `json:"has_k8s_token,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (h *Host) ToHostInfo(heartbeatTimeout time.Duration, since time.Time) *HostInfo {
	info := &HostInfo{
		ID:          h.ID,
		Name:        h.Name,
		HostType:    h.HostType,
		Environment: h.Environment,
		Description: h.Description,
		Status:      h.Status,
		CPUUsage:    h.CPUUsage,
		MemoryUsage: h.MemoryUsage,
		DiskUsage:   h.DiskUsage,
		LastCheck:   h.LastCheck,
		CreatedAt:   h.CreatedAt,
		UpdatedAt:   h.UpdatedAt,
	}

	switch h.HostType {
	case HostTypeBareMetal:
		info.IsOnline = h.IsOnlineWithSince(heartbeatTimeout, since)
		info.IPAddress = h.IPAddress
		info.SSHPort = h.SSHPort
		info.AgentID = h.AgentID
		info.AgentStatus = h.AgentStatus
		info.AgentVersion = h.AgentVersion
		info.OSType = h.OSType
		info.Arch = h.Arch
		info.CPUCores = h.CPUCores
		info.TotalMemory = h.TotalMemory
		info.TotalDisk = h.TotalDisk
		info.LastHeartbeat = h.LastHeartbeat
		info.Timezone = h.Timezone
		if info.IsOnline {
			info.Status = agentStatusToHostStatus(h.AgentStatus)
		} else {
			info.Status = HostStatusOffline
		}
	case HostTypeDocker:
		info.IsOnline = h.Status == HostStatusConnected
		info.DockerAPIURL = h.DockerAPIURL
		info.DockerTLSEnabled = h.DockerTLSEnabled
		info.DockerVersion = h.DockerVersion
	case HostTypeKubernetes:
		expired := h.IsK8sCredentialExpired(time.Now())
		if expired && h.Status == HostStatusConnected {
			info.Status = HostStatusError
		}
		info.IsOnline = info.Status == HostStatusConnected && !expired
		info.K8sAPIURL = h.K8sAPIURL
		info.K8sNamespace = h.K8sNamespace
		info.K8sVersion = h.K8sVersion
		info.K8sAuthMode = h.K8sAuthMode
		if strings.TrimSpace(h.K8sAccessMode) == "external" {
			info.K8sAccessMode = "external"
		} else {
			info.K8sAccessMode = "in_cluster"
		}
		info.K8sInsecureSkipTLS = h.K8sInsecureSkipTLS
		info.K8sDefaultServiceAccount = h.K8sDefaultServiceAccount
		info.K8sPermissionMode = h.K8sPermissionMode
		info.K8sCredentialExpiresAt = h.K8sCredentialExpiresAt
		if h.K8sCredentialExpiresAt != nil {
			remaining := time.Until(*h.K8sCredentialExpiresAt)
			switch {
			case remaining <= 7*24*time.Hour:
				info.K8sCredentialWarning = "critical"
			case remaining <= 30*24*time.Hour:
				info.K8sCredentialWarning = "warning"
			}
		}
		info.HasK8sKubeconfig = strings.TrimSpace(h.K8sKubeconfig) != ""
		info.HasK8sToken = strings.TrimSpace(h.K8sToken) != ""
	default:
		info.IsOnline = h.IsOnlineWithSince(heartbeatTimeout, since)
		info.IPAddress = h.IPAddress
		info.SSHPort = h.SSHPort
		info.AgentID = h.AgentID
		info.AgentStatus = h.AgentStatus
		info.AgentVersion = h.AgentVersion
		if info.IsOnline {
			info.Status = agentStatusToHostStatus(h.AgentStatus)
		} else {
			info.Status = HostStatusOffline
		}
	}

	return info
}

func agentStatusToHostStatus(s AgentStatus) HostStatus {
	switch s {
	case AgentStatusNotInstalled:
		return HostStatusPending
	case AgentStatusInstalled:
		return HostStatusConnected
	case AgentStatusOffline:
		return HostStatusOffline
	default:
		return HostStatusPending
	}
}

type CreateHostRequest struct {
	Name        string   `json:"name" binding:"required,max=100"`
	HostType    HostType `json:"host_type"`
	Environment string   `json:"environment"`
	Description string   `json:"description"`

	IPAddress string `json:"ip_address"`
	SSHPort   int    `json:"ssh_port"`

	DockerAPIURL     string `json:"docker_api_url"`
	DockerTLSEnabled bool   `json:"docker_tls_enabled"`
	DockerCertPath   string `json:"docker_cert_path"`

	K8sAPIURL                string `json:"k8s_api_url"`
	K8sNamespace             string `json:"k8s_namespace"`
	K8sKubeconfig            string `json:"k8s_kubeconfig"`
	K8sContext               string `json:"k8s_context"`
	K8sToken                 string `json:"k8s_token"`
	K8sAuthMode              string `json:"k8s_auth_mode"`
	K8sAccessMode            string `json:"k8s_access_mode"`
	K8sCACert                string `json:"k8s_ca_cert"`
	K8sInsecureSkipTLS       bool   `json:"k8s_insecure_skip_tls"`
	K8sDefaultServiceAccount string `json:"k8s_default_service_account"`
}

type UpdateHostRequest struct {
	Name        *string `json:"name"`
	Environment *string `json:"environment"`
	Description *string `json:"description"`

	IPAddress *string `json:"ip_address"`
	SSHPort   *int    `json:"ssh_port"`

	DockerAPIURL     *string `json:"docker_api_url"`
	DockerTLSEnabled *bool   `json:"docker_tls_enabled"`
	DockerCertPath   *string `json:"docker_cert_path"`

	K8sAPIURL                *string `json:"k8s_api_url"`
	K8sNamespace             *string `json:"k8s_namespace"`
	K8sKubeconfig            *string `json:"k8s_kubeconfig"`
	K8sContext               *string `json:"k8s_context"`
	K8sToken                 *string `json:"k8s_token"`
	K8sAuthMode              *string `json:"k8s_auth_mode"`
	K8sAccessMode            *string `json:"k8s_access_mode"`
	K8sCACert                *string `json:"k8s_ca_cert"`
	K8sInsecureSkipTLS       *bool   `json:"k8s_insecure_skip_tls"`
	K8sDefaultServiceAccount *string `json:"k8s_default_service_account"`
}

func ValidateK8sAccessMode(mode string) bool {
	switch strings.TrimSpace(mode) {
	case "", "in_cluster", "external":
		return true
	default:
		return false
	}
}

func ValidateDockerAPIURL(apiURL string) bool {
	if apiURL == "" {
		return false
	}

	if strings.HasPrefix(apiURL, "unix://") {
		return len(apiURL) > 7
	}

	if strings.HasPrefix(apiURL, "tcp://") {
		u, err := url.Parse(apiURL)
		if err != nil {
			return false
		}
		return u.Host != ""
	}

	return false
}

func ValidateK8sAPIURL(apiURL string) bool {
	if apiURL == "" {
		return false
	}

	u, err := url.Parse(apiURL)
	if err != nil {
		return false
	}

	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}

	return u.Host != ""
}
