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

package cluster

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type DeploymentMode string

const (
	DeploymentModeHybrid    DeploymentMode = "hybrid"
	DeploymentModeSeparated DeploymentMode = "separated"
)

type ClusterStatus string

const (
	ClusterStatusCreated   ClusterStatus = "created"
	ClusterStatusDeploying ClusterStatus = "deploying"
	ClusterStatusRunning   ClusterStatus = "running"
	ClusterStatusStopped   ClusterStatus = "stopped"
	ClusterStatusError     ClusterStatus = "error"
)

type NodeRole string

const (
	NodeRoleMaster       NodeRole = "master"
	NodeRoleWorker       NodeRole = "worker"
	NodeRoleMasterWorker NodeRole = "master/worker"
)

type NodeStatus string

const (
	NodeStatusPending    NodeStatus = "pending"
	NodeStatusInstalling NodeStatus = "installing"
	NodeStatusRunning    NodeStatus = "running"
	NodeStatusStopped    NodeStatus = "stopped"
	NodeStatusError      NodeStatus = "error"
	NodeStatusOffline    NodeStatus = "offline"
)

type ClusterConfig map[string]interface{}

func (c ClusterConfig) Value() (driver.Value, error) {
	if c == nil {
		return nil, nil
	}
	return json.Marshal(c)
}

func (c *ClusterConfig) Scan(value interface{}) error {
	bytes, err := db.JSONScanBytes(value)
	if err != nil {
		return fmt.Errorf("cluster: failed to scan ClusterConfig: %w", err)
	}
	if len(bytes) == 0 {
		*c = nil
		return nil
	}
	return json.Unmarshal(bytes, c)
}

type JVMConfig struct {
	HybridHeapSize int `json:"hybrid_heap_size,omitempty"`
	MasterHeapSize int `json:"master_heap_size,omitempty"`
	WorkerHeapSize int `json:"worker_heap_size,omitempty"`
}

type NodeJVMOverrides struct {
	HybridHeapSize *int `json:"hybrid_heap_size,omitempty"`
	MasterHeapSize *int `json:"master_heap_size,omitempty"`
	WorkerHeapSize *int `json:"worker_heap_size,omitempty"`
}

func (o NodeJVMOverrides) HasValues() bool {
	return o.HybridHeapSize != nil || o.MasterHeapSize != nil || o.WorkerHeapSize != nil
}

type NodeOverrides struct {
	JVM *NodeJVMOverrides `json:"jvm,omitempty"`
}

func (o NodeOverrides) Normalize() NodeOverrides {
	if o.JVM != nil && !o.JVM.HasValues() {
		o.JVM = nil
	}
	return o
}

func (o NodeOverrides) HasValues() bool {
	return o.Normalize().JVM != nil
}

func (o NodeOverrides) Value() (driver.Value, error) {
	normalized := o.Normalize()
	if !normalized.HasValues() {
		return nil, nil
	}
	return json.Marshal(normalized)
}

func (o *NodeOverrides) Scan(value interface{}) error {
	bytes, err := db.JSONScanBytes(value)
	if err != nil {
		return fmt.Errorf("cluster: failed to scan NodeOverrides: %w", err)
	}
	if len(bytes) == 0 {
		*o = NodeOverrides{}
		return nil
	}
	return json.Unmarshal(bytes, o)
}

type Cluster struct {
	Environment         string         `json:"environment" gorm:"size:32;not null;default:'dev';index"`
	ID                  uint           `json:"id" gorm:"primaryKey;autoIncrement"`
	Name                string         `json:"name" gorm:"size:100;uniqueIndex;not null"`
	ClusterCode         string         `json:"cluster_code" gorm:"column:cluster_code;size:64;index"`
	Description         string         `json:"description" gorm:"type:text"`
	DeploymentMode      DeploymentMode `json:"deployment_mode" gorm:"size:20;not null"`
	Version             string         `json:"version" gorm:"size:20"`
	Status              ClusterStatus  `json:"status" gorm:"size:20;default:created;index"`
	InstallDir          string         `json:"install_dir" gorm:"size:255"`
	Config              ClusterConfig  `json:"config" gorm:"type:json"`
	ConfigScanError     string         `json:"-" gorm:"-"`
	InfraType           string         `json:"infra_type" gorm:"size:64;default:bare_metal;index"`
	K8sHostID           *uint          `json:"k8s_host_id" gorm:"index"`
	AutoRegistered      bool           `json:"auto_registered" gorm:"default:false;index"`
	ParentClusterID     *uint          `json:"parent_cluster_id" gorm:"index"`
	SourceJobInstanceID *uint          `json:"source_job_instance_id"`
	CreatedAt           time.Time      `json:"created_at" gorm:"autoCreateTime;index"`
	UpdatedAt           time.Time      `json:"updated_at" gorm:"autoUpdateTime"`
	CreatedBy           uint           `json:"created_by"`
	Nodes               []ClusterNode  `json:"nodes" gorm:"foreignKey:ClusterID"`
}

func (c *Cluster) EffectiveClusterCode() string {
	if c != nil && strings.TrimSpace(c.ClusterCode) != "" {
		return strings.TrimSpace(c.ClusterCode)
	}
	return "seatunnel"
}

func (Cluster) TableName() string {
	return "clusters"
}

type ClusterNode struct {
	ID            uint          `json:"id" gorm:"primaryKey;autoIncrement"`
	ClusterID     uint          `json:"cluster_id" gorm:"not null;index:idx_cluster_nodes_cluster_host_role,priority:1"`
	HostID        uint          `json:"host_id" gorm:"not null;index:idx_cluster_nodes_cluster_host_role,priority:2;index:idx_cluster_nodes_host_dir_role,priority:1"`
	Role          NodeRole      `json:"role" gorm:"size:20;not null;index:idx_cluster_nodes_cluster_host_role,priority:3;index:idx_cluster_nodes_host_dir_role,priority:3"`
	InstallDir    string        `json:"install_dir" gorm:"size:255;index:idx_cluster_nodes_host_dir_role,priority:2"`
	HazelcastPort int           `json:"hazelcast_port"`
	APIPort       int           `json:"api_port"`
	WorkerPort    int           `json:"worker_port"`
	Overrides     NodeOverrides `json:"overrides" gorm:"type:json"`
	Status        NodeStatus    `json:"status" gorm:"size:20;default:pending"`
	ProcessPID    int           `json:"process_pid" gorm:"column:process_pid"`
	JavaHome      string        `json:"java_home" gorm:"size:512"`
	LastEventAt   *time.Time    `json:"last_event_at"`
	CreatedAt     time.Time     `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt     time.Time     `json:"updated_at" gorm:"autoUpdateTime"`
}

func (ClusterNode) TableName() string {
	return "cluster_nodes"
}

const (
	ClusterScopeManaged      = "managed"
	ClusterScopePersistent   = "persistent"
	ClusterScopeSession      = "session"
	ClusterScopeAppTemplates = "app_templates"
	ClusterScopeAppInstances = "app_instances"
	ClusterScopeAll          = "all"
)

func NormalizeClusterScope(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case ClusterScopeManaged:
		return ClusterScopeManaged, nil
	case ClusterScopePersistent, ClusterScopeSession:
		return ClusterScopePersistent, nil
	case ClusterScopeAppTemplates:
		return ClusterScopeAppTemplates, nil
	case ClusterScopeAppInstances:
		return ClusterScopeAppInstances, nil
	case ClusterScopeAll:
		return ClusterScopeAll, nil
	default:
		return "", ErrInvalidClusterScope
	}
}

type ClusterFilter struct {
	Name           string         `json:"name"`
	Status         ClusterStatus  `json:"status"`
	DeploymentMode DeploymentMode `json:"deployment_mode"`
	Scope          string         `json:"scope"`
	Page           int            `json:"page"`
	PageSize       int            `json:"page_size"`
}

type ProductionHost struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

type ClusterInfo struct {
	ProductionHosts     []ProductionHost `json:"production_hosts,omitempty"`
	Environment         string           `json:"environment"`
	ID                  uint             `json:"id"`
	Name                string           `json:"name"`
	ClusterCode         string           `json:"cluster_code"`
	Description         string           `json:"description"`
	DeploymentMode      DeploymentMode   `json:"deployment_mode"`
	Version             string           `json:"version"`
	Status              ClusterStatus    `json:"status"`
	InstallDir          string           `json:"install_dir"`
	Config              ClusterConfig    `json:"config"`
	ConfigError         string           `json:"config_error,omitempty"`
	InfraType           string           `json:"infra_type"`
	K8sHostID           *uint            `json:"k8s_host_id,omitempty"`
	AutoRegistered      bool             `json:"auto_registered,omitempty"`
	ParentClusterID     *uint            `json:"parent_cluster_id,omitempty"`
	SourceJobInstanceID *uint            `json:"source_job_instance_id,omitempty"`
	NodeCount           int              `json:"node_count"`
	OnlineNodes         int              `json:"online_nodes"`
	HealthStatus        string           `json:"health_status"`
	CreatedAt           time.Time        `json:"created_at"`
	UpdatedAt           time.Time        `json:"updated_at"`
}

func (c *ClusterInfo) Capabilities() infra.Capabilities {
	if c == nil {
		return infra.Capabilities{}
	}
	return infra.CapabilitiesFor(infra.Type(c.InfraType))
}

func (c *Cluster) ToClusterInfo() *ClusterInfo {
	cfg := c.Config
	if c.IsK8sAppTemplate() {
		cfg = normalizeK8sAppTemplateConfigMap(c)
	}
	return &ClusterInfo{
		Environment:         c.Environment,
		ID:                  c.ID,
		Name:                c.Name,
		ClusterCode:         c.EffectiveClusterCode(),
		Description:         c.Description,
		DeploymentMode:      c.DeploymentMode,
		Version:             c.Version,
		Status:              c.Status,
		InstallDir:          c.InstallDir,
		Config:              maskK8sClusterConfigSecrets(cfg),
		ConfigError:         c.ConfigScanError,
		InfraType:           effectiveInfraType(c.InfraType),
		K8sHostID:           c.K8sHostID,
		AutoRegistered:      c.AutoRegistered,
		ParentClusterID:     c.ParentClusterID,
		SourceJobInstanceID: c.SourceJobInstanceID,
		NodeCount:           len(c.Nodes),
		CreatedAt:           c.CreatedAt,
		UpdatedAt:           c.UpdatedAt,
	}
}

func normalizeK8sAppTemplateConfigMap(c *Cluster) ClusterConfig {
	if c == nil || c.Config == nil {
		return nil
	}
	rawApp, ok := c.Config["kubernetes_application"].(map[string]interface{})
	if !ok {
		return c.Config
	}
	appCfg := c.K8sApplicationConfig()
	if appCfg == nil {
		return c.Config
	}
	cfgCopy := make(ClusterConfig, len(c.Config))
	for k, v := range c.Config {
		cfgCopy[k] = v
	}
	appCopy := make(map[string]interface{}, len(rawApp)+1)
	for k, v := range rawApp {
		appCopy[k] = v
	}
	appCopy["expose_master_node_port"] = k8s.EffectiveExposeMasterNodePort(appCfg)
	cfgCopy["kubernetes_application"] = appCopy
	return cfgCopy
}

func effectiveInfraType(v string) string {
	return infra.Effective(v)
}

func (c *Cluster) Capabilities() infra.Capabilities {
	if c == nil {
		return infra.Capabilities{}
	}
	return infra.CapabilitiesFor(infra.Type(c.InfraType))
}

func (c *Cluster) IsKubernetes() bool {
	return c != nil && infra.IsK8s(c.InfraType)
}

func (c *Cluster) IsApplication() bool {
	return c != nil && infra.IsApplication(c.InfraType)
}

func (c *Cluster) IsK8sAppTemplate() bool {
	return c != nil && infra.IsK8sAppTemplate(c.InfraType)
}

func (c *Cluster) IsK8sAppInstance() bool {
	return c != nil && infra.IsK8sAppInstance(c.InfraType)
}

func (c *Cluster) K8sApplicationConfig() *k8s.ApplicationTemplateConfig {
	if c == nil || !c.IsK8sAppTemplate() {
		return nil
	}
	raw, ok := c.Config["kubernetes_application"]
	if !ok {
		return nil
	}
	cfg, err := k8s.ParseApplicationTemplateConfig(raw)
	if err != nil {
		return nil
	}
	if err := decryptApplicationConfigSecrets(cfg); err != nil {
		return nil
	}
	return cfg
}

func (c *Cluster) K8sSessionConfig() *k8s.SessionConfig {
	if c == nil || !infra.IsK8sSession(c.InfraType) {
		return nil
	}
	raw, ok := c.Config["kubernetes"]
	if !ok {
		return nil
	}
	cfg, err := k8s.ParseSessionConfig(raw)
	if err != nil {
		return nil
	}
	if err := decryptSessionConfigSecrets(cfg); err != nil {
		return nil
	}
	return cfg
}

type CreateClusterRequest struct {
	Environment    string                    `json:"environment"`
	Name           string                    `json:"name" binding:"required,max=100"`
	ClusterCode    string                    `json:"cluster_code,omitempty"`
	Description    string                    `json:"description"`
	DeploymentMode DeploymentMode            `json:"deployment_mode" binding:"required"`
	Version        string                    `json:"version" binding:"required"`
	InstallDir     string                    `json:"install_dir"`
	Config         ClusterConfig             `json:"config"`
	Nodes          []CreateNodeFromDiscovery `json:"nodes,omitempty"`
}

type CreateNodeFromDiscovery struct {
	HostID        uint   `json:"host_id"`
	InstallDir    string `json:"install_dir"`
	Role          string `json:"role"`
	PID           int    `json:"pid,omitempty"`
	HazelcastPort int    `json:"hazelcast_port,omitempty"`
	APIPort       int    `json:"api_port,omitempty"`
	ClusterName   string `json:"cluster_name,omitempty"`
	JavaHome      string `json:"java_home,omitempty"`
}

type UpdateClusterRequest struct {
	Environment *string        `json:"environment"`
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	Version     *string        `json:"version"`
	InstallDir  *string        `json:"install_dir"`
	Config      *ClusterConfig `json:"config"`
}

type AddNodeRequest struct {
	HostID        uint           `json:"host_id" binding:"required"`
	Role          NodeRole       `json:"role" binding:"required"`
	InstallDir    string         `json:"install_dir"`
	HazelcastPort int            `json:"hazelcast_port"`
	APIPort       int            `json:"api_port"`
	WorkerPort    int            `json:"worker_port"`
	Overrides     *NodeOverrides `json:"overrides,omitempty"`
	JavaHome      string         `json:"java_home"`
	SkipPrecheck  bool           `json:"skip_precheck"`
}

type AddNodeEntryRequest struct {
	Role          NodeRole       `json:"role" binding:"required"`
	InstallDir    string         `json:"install_dir"`
	HazelcastPort int            `json:"hazelcast_port"`
	APIPort       int            `json:"api_port"`
	WorkerPort    int            `json:"worker_port"`
	Overrides     *NodeOverrides `json:"overrides,omitempty"`
}

type AddNodesRequest struct {
	HostID       uint                  `json:"host_id" binding:"required"`
	InstallDir   string                `json:"install_dir"`
	Entries      []AddNodeEntryRequest `json:"entries" binding:"required"`
	SkipPrecheck bool                  `json:"skip_precheck"`
	JavaHome     string                `json:"java_home"`
}

type UpdateNodeRequest struct {
	InstallDir    *string        `json:"install_dir"`
	HazelcastPort *int           `json:"hazelcast_port"`
	APIPort       *int           `json:"api_port"`
	WorkerPort    *int           `json:"worker_port"`
	Overrides     *NodeOverrides `json:"overrides,omitempty"`
	JavaHome      *string        `json:"java_home,omitempty"`
}

type NodeInfo struct {
	ID              uint          `json:"id"`
	ClusterID       uint          `json:"cluster_id"`
	HostID          uint          `json:"host_id"`
	HostName        string        `json:"host_name"`
	HostEnvironment string        `json:"host_environment"`
	HostIP          string        `json:"host_ip"`
	Role            NodeRole      `json:"role"`
	InstallDir      string        `json:"install_dir"`
	HazelcastPort   int           `json:"hazelcast_port"`
	APIPort         int           `json:"api_port"`
	WorkerPort      int           `json:"worker_port"`
	Overrides       NodeOverrides `json:"overrides"`
	Status          NodeStatus    `json:"status"`
	IsOnline        bool          `json:"is_online"`
	ProcessPID      int           `json:"process_pid"`
	JavaHome        string        `json:"java_home"`
	MasterState     string        `json:"master_state,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

const (
	NodeMasterStateActive  = "active"
	NodeMasterStateStandby = "standby"
)

var DefaultPorts = struct {
	MasterHazelcast int
	MasterAPI       int
	WorkerHazelcast int
}{
	MasterHazelcast: 5801,
	MasterAPI:       8080,
	WorkerHazelcast: 5802,
}

func GetDefaultPorts(role NodeRole, deploymentMode DeploymentMode) (hazelcastPort, apiPort, workerPort int) {
	switch role {
	case NodeRoleMaster:
		hazelcastPort = DefaultPorts.MasterHazelcast
		apiPort = DefaultPorts.MasterAPI
		if deploymentMode == DeploymentModeHybrid {
			workerPort = DefaultPorts.WorkerHazelcast
		}
	case NodeRoleWorker:
		hazelcastPort = DefaultPorts.WorkerHazelcast
	case NodeRoleMasterWorker:
		hazelcastPort = DefaultPorts.MasterHazelcast
		apiPort = DefaultPorts.MasterAPI
		workerPort = DefaultPorts.WorkerHazelcast
	}
	return
}

type PrecheckRequest struct {
	HostID        uint     `json:"host_id" binding:"required"`
	Role          NodeRole `json:"role" binding:"required"`
	InstallDir    string   `json:"install_dir"`
	HazelcastPort int      `json:"hazelcast_port" binding:"required"`
	APIPort       int      `json:"api_port"`
	WorkerPort    int      `json:"worker_port"`
}

type PrecheckResult struct {
	Success bool                 `json:"success"`
	Message string               `json:"message"`
	Checks  []*PrecheckCheckItem `json:"checks"`
}

type PrecheckCheckItem struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

const (
	PrecheckStatusPassed  = "passed"
	PrecheckStatusFailed  = "failed"
	PrecheckStatusSkipped = "skipped"
)
