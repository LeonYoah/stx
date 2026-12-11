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
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/processidentity"
	"github.com/glebarez/sqlite"
	"github.com/leanovate/gopter"
	"github.com/leanovate/gopter/gen"
	"github.com/leanovate/gopter/prop"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

type mockAgentCommand struct {
	agentID     string
	commandType string
	params      map[string]string
}

type mockOperationAgentSender struct {
	mu       sync.Mutex
	commands []mockAgentCommand
}

func (m *mockOperationAgentSender) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	copied := make(map[string]string, len(params))
	for key, value := range params {
		copied[key] = value
	}
	m.mu.Lock()
	m.commands = append(m.commands, mockAgentCommand{
		agentID:     agentID,
		commandType: commandType,
		params:      copied,
	})
	m.mu.Unlock()

	if commandType == "check_process" {
		return true, "SeaTunnel process found: PID=4321, role=hybrid", nil
	}

	return true, "ok", nil
}

func (m *mockOperationAgentSender) snapshot() []mockAgentCommand {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]mockAgentCommand, len(m.commands))
	copy(out, m.commands)
	return out
}

type scriptedAgentSender struct {
	send func(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error)
}

func (s *scriptedAgentSender) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	if s != nil && s.send != nil {
		return s.send(ctx, agentID, commandType, params)
	}
	return true, "ok", nil
}

type mockConfigAgentClient struct {
	pullContent string
	pullErr     error
	pushed      string
	pullCalls   int
	pushCalls   int
}

func (m *mockConfigAgentClient) PullConfig(ctx context.Context, hostID uint, installDir string, configType appconfig.ConfigType) (string, error) {
	m.pullCalls++
	if m.pullErr != nil {
		return "", m.pullErr
	}
	return m.pullContent, nil
}

func (m *mockConfigAgentClient) PushConfig(ctx context.Context, hostID uint, installDir string, configType appconfig.ConfigType, content string) error {
	m.pushCalls++
	m.pushed = content
	return nil
}

type MockHostProvider struct {
	hosts map[uint]*HostInfo
}

func NewMockHostProvider() *MockHostProvider {
	return &MockHostProvider{
		hosts: make(map[uint]*HostInfo),
	}
}

func (m *MockHostProvider) AddHost(host *HostInfo) {
	m.hosts[host.ID] = host
}

func (m *MockHostProvider) GetHostByID(ctx context.Context, id uint) (*HostInfo, error) {
	host, ok := m.hosts[id]
	if !ok {
		return nil, fmt.Errorf("host not found: %d", id)
	}
	return host, nil
}

func setupServiceTestDB(t *testing.T) (*gorm.DB, func()) {
	tempDir, err := os.MkdirTemp("", "cluster_service_test_*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}

	dbPath := filepath.Join(tempDir, "test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		os.RemoveAll(tempDir)
		t.Fatalf("Failed to open database: %v", err)
	}

	if err := db.AutoMigrate(&Cluster{}, &ClusterNode{}); err != nil {
		os.RemoveAll(tempDir)
		t.Fatalf("Failed to migrate: %v", err)
	}

	cleanup := func() {
		sqlDB, _ := db.DB()
		if sqlDB != nil {
			sqlDB.Close()
		}
		os.RemoveAll(tempDir)
	}

	return db, cleanup
}

func TestUpdateSeatunnelHTTPPort(t *testing.T) {
	content := "seatunnel:\n  engine:\n    backup-count: 1\n    http:\n      enable-http: true\n      port: 8080\n      enable-dynamic-port: true\n"
	updated, err := updateSeatunnelHTTPPort(content, 18081)
	if err != nil {
		t.Fatalf("updateSeatunnelHTTPPort returned error: %v", err)
	}
	if !strings.Contains(updated, "engine:\n        backup-count: 1\n        http:") {
		t.Fatalf("expected nested seatunnel.engine.http block, got: %s", updated)
	}
	if !strings.Contains(updated, "port: 18081") {
		t.Fatalf("expected updated port in content, got: %s", updated)
	}
	if !strings.Contains(updated, "enable-dynamic-port: false") {
		t.Fatalf("expected dynamic port disabled, got: %s", updated)
	}
}

func TestBuildNodeForCreateUsesClusterPortConfigDefaults(t *testing.T) {
	cluster := &Cluster{
		DeploymentMode: DeploymentModeHybrid,
		InstallDir:     "/opt/seatunnel",
		Config: ClusterConfig{
			"ports": map[string]interface{}{
				"master_hazelcast_port": 15801,
				"master_api_port":       18080,
				"worker_port":           15802,
			},
		},
	}

	node, err := buildNodeForCreate(1, 2, cluster, NodeRoleMasterWorker, "", 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("buildNodeForCreate returned error: %v", err)
	}
	if node.HazelcastPort != 15801 {
		t.Fatalf("expected hazelcast port 15801, got %d", node.HazelcastPort)
	}
	if node.APIPort != 18080 {
		t.Fatalf("expected api port 18080 from cluster config, got %d", node.APIPort)
	}
	if node.WorkerPort != 15802 {
		t.Fatalf("expected worker port 15802, got %d", node.WorkerPort)
	}
}

func TestBuildNodeForCreateExplicitPortsOverrideClusterPortConfig(t *testing.T) {
	cluster := &Cluster{
		DeploymentMode: DeploymentModeHybrid,
		InstallDir:     "/opt/seatunnel",
		Config: ClusterConfig{
			"ports": map[string]interface{}{
				"master_hazelcast_port": 15801,
				"master_api_port":       18080,
				"worker_port":           15802,
			},
		},
	}

	node, err := buildNodeForCreate(1, 2, cluster, NodeRoleMasterWorker, "", 25801, 28080, 25802, nil)
	if err != nil {
		t.Fatalf("buildNodeForCreate returned error: %v", err)
	}
	if node.HazelcastPort != 25801 {
		t.Fatalf("expected explicit hazelcast port 25801, got %d", node.HazelcastPort)
	}
	if node.APIPort != 28080 {
		t.Fatalf("expected explicit api port 28080, got %d", node.APIPort)
	}
	if node.WorkerPort != 25802 {
		t.Fatalf("expected explicit worker port 25802, got %d", node.WorkerPort)
	}
}

func TestUpdateNodeSyncsSeatunnelHTTPPortAndRestartsNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	now := time.Now()
	hostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", LastHeartbeat: &now})

	service := NewService(repo, hostProvider, &ServiceConfig{})
	configClient := &mockConfigAgentClient{
		pullContent: "seatunnel:\n  engine:\n    backup-count: 1\n    http:\n      enable-http: true\n      port: 8080\n      enable-dynamic-port: true\n",
	}
	service.SetConfigAgentClient(configClient)
	agentSender := &mockOperationAgentSender{}
	service.SetAgentCommandSender(agentSender)

	ctx := context.Background()
	cluster := &Cluster{Name: "demo", DeploymentMode: DeploymentModeHybrid, InstallDir: "/opt/seatunnel", Status: ClusterStatusRunning}
	if err := repo.Create(ctx, cluster); err != nil {
		t.Fatalf("create cluster failed: %v", err)
	}
	node := &ClusterNode{
		ClusterID:     cluster.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		WorkerPort:    5802,
		Status:        NodeStatusRunning,
	}
	if err := repo.AddNode(ctx, node); err != nil {
		t.Fatalf("create node failed: %v", err)
	}

	newPort := 18081
	updated, err := service.UpdateNode(ctx, cluster.ID, node.ID, &UpdateNodeRequest{APIPort: &newPort})
	if err != nil {
		t.Fatalf("UpdateNode returned error: %v", err)
	}
	if updated.APIPort != newPort {
		t.Fatalf("expected api port %d, got %d", newPort, updated.APIPort)
	}
	if configClient.pullCalls != 1 || configClient.pushCalls != 1 {
		t.Fatalf("expected pull/push once, got pull=%d push=%d", configClient.pullCalls, configClient.pushCalls)
	}
	if !strings.Contains(configClient.pushed, "port: 18081") {
		t.Fatalf("expected pushed config to contain new port, got: %s", configClient.pushed)
	}
	foundRestart := false
	for _, command := range agentSender.snapshot() {
		if command.commandType == string(OperationRestart) {
			foundRestart = true
			break
		}
	}
	if !foundRestart {
		t.Fatalf("expected restart command after api port sync")
	}
}

func TestUpdateNodeSkipsMissingRuntimeConfigForInactiveNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	now := time.Now()
	hostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", LastHeartbeat: &now})

	service := NewService(repo, hostProvider, &ServiceConfig{})
	configClient := &mockConfigAgentClient{pullErr: fmt.Errorf("config file not found: /opt/new/config/seatunnel.yaml")}
	service.SetConfigAgentClient(configClient)
	agentSender := &scriptedAgentSender{send: func(_ context.Context, _ string, commandType string, _ map[string]string) (bool, string, error) {
		if commandType == "check_process" {
			return false, "process not found", nil
		}
		return true, "ok", nil
	}}
	service.SetAgentCommandSender(agentSender)

	ctx := context.Background()
	cluster := &Cluster{Name: "demo", DeploymentMode: DeploymentModeHybrid, InstallDir: "/opt/seatunnel", Status: ClusterStatusCreated}
	if err := repo.Create(ctx, cluster); err != nil {
		t.Fatalf("create cluster failed: %v", err)
	}
	node := &ClusterNode{
		ClusterID:     cluster.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/new",
		HazelcastPort: 5801,
		APIPort:       8080,
		WorkerPort:    5802,
		Status:        NodeStatusStopped,
	}
	if err := repo.AddNode(ctx, node); err != nil {
		t.Fatalf("create node failed: %v", err)
	}

	newPort := 18081
	updated, err := service.UpdateNode(ctx, cluster.ID, node.ID, &UpdateNodeRequest{APIPort: &newPort})
	if err != nil {
		t.Fatalf("UpdateNode returned error: %v", err)
	}
	if updated.APIPort != newPort {
		t.Fatalf("expected api port %d, got %d", newPort, updated.APIPort)
	}
	if configClient.pullCalls != 1 || configClient.pushCalls != 0 {
		t.Fatalf("expected one pull without push, got pull=%d push=%d", configClient.pullCalls, configClient.pushCalls)
	}
}

func TestUpdateNodeReturnsRefreshedProcessState(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	now := time.Now()
	hostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", LastHeartbeat: &now})
	service := NewService(repo, hostProvider, &ServiceConfig{})
	service.SetAgentCommandSender(&mockOperationAgentSender{})

	ctx := context.Background()
	cluster := &Cluster{Name: "demo", DeploymentMode: DeploymentModeHybrid, InstallDir: "/opt/seatunnel", Status: ClusterStatusRunning}
	if err := repo.Create(ctx, cluster); err != nil {
		t.Fatalf("create cluster failed: %v", err)
	}
	node := &ClusterNode{
		ClusterID:     cluster.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		WorkerPort:    5802,
		Status:        NodeStatusError,
		ProcessPID:    0,
	}
	if err := repo.AddNode(ctx, node); err != nil {
		t.Fatalf("create node failed: %v", err)
	}

	updated, err := service.UpdateNode(ctx, cluster.ID, node.ID, &UpdateNodeRequest{})
	if err != nil {
		t.Fatalf("UpdateNode returned error: %v", err)
	}
	if updated.Status != NodeStatusRunning || updated.ProcessPID != 4321 {
		t.Fatalf("expected refreshed running process state, got status=%s pid=%d", updated.Status, updated.ProcessPID)
	}
}

type mockJavaCheckSender struct {
	mockOperationAgentSender
	failHomes map[string]bool
}

func (m *mockJavaCheckSender) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	if commandType == "check_java" {
		home := strings.TrimSpace(params["java_home"])
		if m.failHomes[home] {
			return false, fmt.Sprintf(`{"success":false,"message":"JDK path missing","details":{"java_home":"%s","java_home_source":"custom","java_bin":"%s/bin/java","error_reason":"not_found"}}`, home, home), nil
		}
		return true, fmt.Sprintf(`{"success":true,"message":"ok","details":{"java_home":"%s","java_home_source":"custom","java_bin":"%s/bin/java","installed_version":"17","version_string":"17.0.1"}}`, home, home), nil
	}
	return m.mockOperationAgentSender.SendCommand(ctx, agentID, commandType, params)
}

func TestUpdateNodeJavaHome(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	now := time.Now()
	hostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", LastHeartbeat: &now})
	service := NewService(repo, hostProvider, &ServiceConfig{})
	service.SetAgentCommandSender(&mockJavaCheckSender{failHomes: map[string]bool{"/opt/missing": true}})

	ctx := context.Background()
	cluster := &Cluster{Name: "demo", DeploymentMode: DeploymentModeHybrid, InstallDir: "/opt/seatunnel", Status: ClusterStatusRunning}
	if err := repo.Create(ctx, cluster); err != nil {
		t.Fatalf("create cluster failed: %v", err)
	}
	node := &ClusterNode{
		ClusterID:     cluster.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		WorkerPort:    5802,
		JavaHome:      "/opt/jdk8",
		Status:        NodeStatusRunning,
	}
	if err := repo.AddNode(ctx, node); err != nil {
		t.Fatalf("create node failed: %v", err)
	}

	newHome := "/opt/jdk17/"
	updated, err := service.UpdateNode(ctx, cluster.ID, node.ID, &UpdateNodeRequest{JavaHome: &newHome})
	if err != nil {
		t.Fatalf("UpdateNode returned error: %v", err)
	}
	if updated.JavaHome != "/opt/jdk17" {
		t.Fatalf("expected java_home /opt/jdk17, got %q", updated.JavaHome)
	}
	persisted, err := repo.GetNodeByID(ctx, node.ID)
	if err != nil || persisted.JavaHome != "/opt/jdk17" {
		t.Fatalf("persisted java_home = %q, err=%v", persisted.JavaHome, err)
	}

	cleared := ""
	updated, err = service.UpdateNode(ctx, cluster.ID, node.ID, &UpdateNodeRequest{JavaHome: &cleared})
	if err != nil {
		t.Fatalf("UpdateNode clear returned error: %v", err)
	}
	if updated.JavaHome != "" {
		t.Fatalf("expected cleared java_home, got %q", updated.JavaHome)
	}

	bad := "relative/jdk"
	if _, err := service.UpdateNode(ctx, cluster.ID, node.ID, &UpdateNodeRequest{JavaHome: &bad}); err == nil {
		t.Fatal("expected invalid java_home to be rejected")
	}
	persisted, _ = repo.GetNodeByID(ctx, node.ID)
	if persisted.JavaHome != "" {
		t.Fatalf("java_home should stay cleared after rejection, got %q", persisted.JavaHome)
	}

	missing := "/opt/missing"
	if _, err := service.UpdateNode(ctx, cluster.ID, node.ID, &UpdateNodeRequest{JavaHome: &missing}); err == nil {
		t.Fatal("expected Agent-unusable java_home to be rejected")
	}
	persisted, _ = repo.GetNodeByID(ctx, node.ID)
	if persisted.JavaHome != "" {
		t.Fatalf("java_home should stay cleared after verify failure, got %q", persisted.JavaHome)
	}
}

func genValidHostID() gopter.Gen {
	return gen.UIntRange(1, 10000).Map(func(v uint) uint {
		return v
	})
}

func genNodeRole() gopter.Gen {
	return gen.OneConstOf(NodeRoleMaster, NodeRoleWorker)
}

func TestProperty_NodeAssociationValidation(t *testing.T) {

	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100
	parameters.Rng.Seed(42)

	properties := gopter.NewProperties(parameters)

	properties.Property("node association is rejected when agent is not installed", prop.ForAll(
		func(clusterName string, hostID uint, role NodeRole) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			mockHostProvider := NewMockHostProvider()

			mockHostProvider.AddHost(&HostInfo{
				ID:          hostID,
				Name:        fmt.Sprintf("host-%d", hostID),
				HostType:    "bare_metal",
				IPAddress:   fmt.Sprintf("192.168.1.%d", hostID%255),
				AgentStatus: "not_installed",
			})

			svc := NewService(repo, mockHostProvider, nil)
			ctx := context.Background()

			cluster, err := svc.Create(ctx, &CreateClusterRequest{
				Name:           clusterName,
				DeploymentMode: DeploymentModeHybrid,
			})
			if err != nil {
				t.Logf("Failed to create cluster: %v", err)
				return false
			}

			_, err = svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
				HostID: hostID,
				Role:   role,
			})

			if err != ErrNodeAgentNotInstalled {
				t.Logf("Expected ErrNodeAgentNotInstalled, got: %v", err)
				return false
			}

			return true
		},
		genValidClusterName(),
		genValidHostID(),
		genNodeRole(),
	))

	properties.Property("node association succeeds when agent is installed", prop.ForAll(
		func(clusterName string, hostID uint, role NodeRole) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			mockHostProvider := NewMockHostProvider()

			now := time.Now()
			mockHostProvider.AddHost(&HostInfo{
				ID:            hostID,
				Name:          fmt.Sprintf("host-%d", hostID),
				HostType:      "bare_metal",
				IPAddress:     fmt.Sprintf("192.168.1.%d", hostID%255),
				AgentStatus:   "installed",
				LastHeartbeat: &now,
			})

			svc := NewService(repo, mockHostProvider, nil)
			ctx := context.Background()

			cluster, err := svc.Create(ctx, &CreateClusterRequest{
				Name:           clusterName,
				DeploymentMode: DeploymentModeHybrid,
			})
			if err != nil {
				t.Logf("Failed to create cluster: %v", err)
				return false
			}

			node, err := svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
				HostID: hostID,
				Role:   role,
			})
			if err != nil {
				t.Logf("Failed to add node: %v", err)
				return false
			}

			if node.ClusterID != cluster.ID {
				t.Logf("Node cluster ID mismatch: expected %d, got %d", cluster.ID, node.ClusterID)
				return false
			}

			if node.HostID != hostID {
				t.Logf("Node host ID mismatch: expected %d, got %d", hostID, node.HostID)
				return false
			}

			expectedRole := NodeRoleMasterWorker
			if node.Role != expectedRole {
				t.Logf("Node role mismatch: expected %s, got %s", expectedRole, node.Role)
				return false
			}

			return true
		},
		genValidClusterName(),
		genValidHostID(),
		genNodeRole(),
	))

	properties.Property("node association succeeds for docker hosts without agent check", prop.ForAll(
		func(clusterName string, hostID uint, role NodeRole) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			mockHostProvider := NewMockHostProvider()

			mockHostProvider.AddHost(&HostInfo{
				ID:          hostID,
				Name:        fmt.Sprintf("docker-host-%d", hostID),
				HostType:    "docker",
				AgentStatus: "",
			})

			svc := NewService(repo, mockHostProvider, nil)
			ctx := context.Background()

			cluster, err := svc.Create(ctx, &CreateClusterRequest{
				Name:           clusterName,
				DeploymentMode: DeploymentModeHybrid,
			})
			if err != nil {
				t.Logf("Failed to create cluster: %v", err)
				return false
			}

			node, err := svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
				HostID: hostID,
				Role:   role,
			})
			if err != nil {
				t.Logf("Failed to add Docker node: %v", err)
				return false
			}

			if node == nil {
				t.Logf("Node should not be nil")
				return false
			}

			return true
		},
		genValidClusterName(),
		genValidHostID(),
		genNodeRole(),
	))

	properties.TestingRun(t)
}

func TestProperty_ClusterHealthStatusPropagation(t *testing.T) {

	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100
	parameters.Rng.Seed(42)

	properties := gopter.NewProperties(parameters)

	properties.Property("cluster is unhealthy when any node is offline", prop.ForAll(
		func(clusterName string, onlineHostID uint, offlineHostID uint) bool {
			if onlineHostID == offlineHostID {
				offlineHostID = onlineHostID + 1
			}

			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			mockHostProvider := NewMockHostProvider()

			recentTime := time.Now()
			mockHostProvider.AddHost(&HostInfo{
				ID:            onlineHostID,
				Name:          fmt.Sprintf("online-host-%d", onlineHostID),
				HostType:      "bare_metal",
				IPAddress:     fmt.Sprintf("192.168.1.%d", onlineHostID%255),
				AgentStatus:   "installed",
				LastHeartbeat: &recentTime,
			})

			oldTime := time.Now().Add(-60 * time.Second)
			mockHostProvider.AddHost(&HostInfo{
				ID:            offlineHostID,
				Name:          fmt.Sprintf("offline-host-%d", offlineHostID),
				HostType:      "bare_metal",
				IPAddress:     fmt.Sprintf("192.168.2.%d", offlineHostID%255),
				AgentStatus:   "installed",
				LastHeartbeat: &oldTime,
			})

			svc := NewService(repo, mockHostProvider, &ServiceConfig{
				HeartbeatTimeout: 30 * time.Second,
			})
			ctx := context.Background()

			cluster, err := svc.Create(ctx, &CreateClusterRequest{
				Name:           clusterName,
				DeploymentMode: DeploymentModeHybrid,
			})
			if err != nil {
				t.Logf("Failed to create cluster: %v", err)
				return false
			}

			_, err = svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
				HostID: onlineHostID,
				Role:   NodeRoleMaster,
			})
			if err != nil {
				t.Logf("Failed to add online node: %v", err)
				return false
			}

			_, err = svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
				HostID: offlineHostID,
				Role:   NodeRoleWorker,
			})
			if err != nil {
				t.Logf("Failed to add offline node: %v", err)
				return false
			}

			status, err := svc.GetStatus(ctx, cluster.ID)
			if err != nil {
				t.Logf("Failed to get cluster status: %v", err)
				return false
			}

			if status.HealthStatus != HealthStatusUnhealthy {
				t.Logf("Cluster should be unhealthy when any node is offline, got: %s", status.HealthStatus)
				return false
			}

			if status.TotalNodes != 2 {
				t.Logf("Expected 2 total nodes, got: %d", status.TotalNodes)
				return false
			}

			if status.OnlineNodes != 1 {
				t.Logf("Expected 1 online node, got: %d", status.OnlineNodes)
				return false
			}

			if status.OfflineNodes != 1 {
				t.Logf("Expected 1 offline node, got: %d", status.OfflineNodes)
				return false
			}

			return true
		},
		genValidClusterName(),
		genValidHostID(),
		genValidHostID(),
	))

	properties.Property("cluster is healthy when all nodes are online", prop.ForAll(
		func(clusterName string, hostID1 uint, hostID2 uint) bool {
			if hostID1 == hostID2 {
				hostID2 = hostID1 + 1
			}

			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			mockHostProvider := NewMockHostProvider()

			recentTime := time.Now()
			mockHostProvider.AddHost(&HostInfo{
				ID:            hostID1,
				Name:          fmt.Sprintf("host-%d", hostID1),
				HostType:      "bare_metal",
				IPAddress:     fmt.Sprintf("192.168.1.%d", hostID1%255),
				AgentStatus:   "installed",
				LastHeartbeat: &recentTime,
			})

			mockHostProvider.AddHost(&HostInfo{
				ID:            hostID2,
				Name:          fmt.Sprintf("host-%d", hostID2),
				HostType:      "bare_metal",
				IPAddress:     fmt.Sprintf("192.168.2.%d", hostID2%255),
				AgentStatus:   "installed",
				LastHeartbeat: &recentTime,
			})

			svc := NewService(repo, mockHostProvider, &ServiceConfig{
				HeartbeatTimeout: 30 * time.Second,
			})
			ctx := context.Background()

			cluster, err := svc.Create(ctx, &CreateClusterRequest{
				Name:           clusterName,
				DeploymentMode: DeploymentModeHybrid,
			})
			if err != nil {
				t.Logf("Failed to create cluster: %v", err)
				return false
			}

			_, err = svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
				HostID: hostID1,
				Role:   NodeRoleMaster,
			})
			if err != nil {
				t.Logf("Failed to add node 1: %v", err)
				return false
			}

			_, err = svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
				HostID: hostID2,
				Role:   NodeRoleWorker,
			})
			if err != nil {
				t.Logf("Failed to add node 2: %v", err)
				return false
			}

			status, err := svc.GetStatus(ctx, cluster.ID)
			if err != nil {
				t.Logf("Failed to get cluster status: %v", err)
				return false
			}

			if status.HealthStatus != HealthStatusHealthy {
				t.Logf("Cluster should be healthy when all nodes are online, got: %s", status.HealthStatus)
				return false
			}

			if status.TotalNodes != 2 {
				t.Logf("Expected 2 total nodes, got: %d", status.TotalNodes)
				return false
			}

			if status.OnlineNodes != 2 {
				t.Logf("Expected 2 online nodes, got: %d", status.OnlineNodes)
				return false
			}

			if status.OfflineNodes != 0 {
				t.Logf("Expected 0 offline nodes, got: %d", status.OfflineNodes)
				return false
			}

			return true
		},
		genValidClusterName(),
		genValidHostID(),
		genValidHostID(),
	))

	properties.Property("cluster health is unknown when no nodes exist", prop.ForAll(
		func(clusterName string) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			mockHostProvider := NewMockHostProvider()

			svc := NewService(repo, mockHostProvider, nil)
			ctx := context.Background()

			cluster, err := svc.Create(ctx, &CreateClusterRequest{
				Name:           clusterName,
				DeploymentMode: DeploymentModeHybrid,
			})
			if err != nil {
				t.Logf("Failed to create cluster: %v", err)
				return false
			}

			status, err := svc.GetStatus(ctx, cluster.ID)
			if err != nil {
				t.Logf("Failed to get cluster status: %v", err)
				return false
			}

			if status.HealthStatus != HealthStatusUnknown {
				t.Logf("Cluster health should be unknown when no nodes, got: %s", status.HealthStatus)
				return false
			}

			if status.TotalNodes != 0 {
				t.Logf("Expected 0 total nodes, got: %d", status.TotalNodes)
				return false
			}

			return true
		},
		genValidClusterName(),
	))

	properties.TestingRun(t)
}

func TestClusterServiceBasicOperations(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "test-cluster",
		Description:    "Test cluster description",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "2.3.0",
	})
	if err != nil {
		t.Fatalf("Failed to create cluster: %v", err)
	}
	if cluster.Name != "test-cluster" {
		t.Errorf("Expected name 'test-cluster', got '%s'", cluster.Name)
	}
	if cluster.Status != ClusterStatusCreated {
		t.Errorf("Expected status 'created', got '%s'", cluster.Status)
	}

	retrieved, err := svc.Get(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("Failed to get cluster: %v", err)
	}
	if retrieved.Name != cluster.Name {
		t.Errorf("Retrieved cluster name mismatch")
	}

	newName := "updated-cluster"
	updated, err := svc.Update(ctx, cluster.ID, &UpdateClusterRequest{
		Name: &newName,
	})
	if err != nil {
		t.Fatalf("Failed to update cluster: %v", err)
	}
	if updated.Name != newName {
		t.Errorf("Expected updated name '%s', got '%s'", newName, updated.Name)
	}
	if updated.ClusterCode != "testcluster" {
		t.Errorf("Expected ClusterCode to remain immutable 'testcluster', got '%s'", updated.ClusterCode)
	}

	clusters, total, err := svc.List(ctx, nil)
	if err != nil {
		t.Fatalf("Failed to list clusters: %v", err)
	}
	if total != 1 {
		t.Errorf("Expected 1 cluster, got %d", total)
	}
	if len(clusters) != 1 {
		t.Errorf("Expected 1 cluster in list, got %d", len(clusters))
	}

	err = svc.Delete(ctx, cluster.ID, false)
	if err != nil {
		t.Fatalf("Failed to delete cluster: %v", err)
	}

	_, err = svc.Get(ctx, cluster.ID)
	if err != ErrClusterNotFound {
		t.Errorf("Expected ErrClusterNotFound after deletion, got: %v", err)
	}
}

func TestClusterCode_LifecycleAndRenameImmutability(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	customCluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "分析生产-01",
		ClusterCode:    "myzeta01",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "2.3.13",
	})
	if err != nil {
		t.Fatalf("failed to create cluster: %v", err)
	}
	if customCluster.ClusterCode != "myzeta01" {
		t.Fatalf("expected cluster_code 'myzeta01', got %q", customCluster.ClusterCode)
	}

	chineseCluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "实时计算平台",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "2.3.13",
	})
	if err != nil {
		t.Fatalf("failed to create cluster: %v", err)
	}
	expectedCode := fmt.Sprintf("stxcluster%d", chineseCluster.ID)
	if chineseCluster.ClusterCode != expectedCode {
		t.Fatalf("expected cluster_code %q, got %q", expectedCode, chineseCluster.ClusterCode)
	}

	newCustomName := "分析生产-重命名"
	updatedCustom, err := svc.Update(ctx, customCluster.ID, &UpdateClusterRequest{
		Name: &newCustomName,
	})
	if err != nil {
		t.Fatalf("failed to update custom cluster: %v", err)
	}
	if updatedCustom.Name != newCustomName {
		t.Fatalf("expected updated name %q, got %q", newCustomName, updatedCustom.Name)
	}
	if updatedCustom.ClusterCode != "myzeta01" {
		t.Fatalf("expected cluster_code to remain 'myzeta01', got %q", updatedCustom.ClusterCode)
	}

	newChineseName := "实时计算平台-改名"
	updatedChinese, err := svc.Update(ctx, chineseCluster.ID, &UpdateClusterRequest{
		Name: &newChineseName,
	})
	if err != nil {
		t.Fatalf("failed to update chinese cluster: %v", err)
	}
	if updatedChinese.Name != newChineseName {
		t.Fatalf("expected updated name %q, got %q", newChineseName, updatedChinese.Name)
	}
	if updatedChinese.ClusterCode != expectedCode {
		t.Fatalf("expected cluster_code to remain %q, got %q", expectedCode, updatedChinese.ClusterCode)
	}
}

func TestClusterServiceDeleteConstraint(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	runningUnbind, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "running-cluster-unbind",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("Failed to create cluster: %v", err)
	}
	if err := svc.UpdateStatus(ctx, runningUnbind.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("Failed to update status: %v", err)
	}
	if err := svc.Delete(ctx, runningUnbind.ID, false); err != nil {
		t.Errorf("Expected unbind (force=false) to succeed on running cluster, got: %v", err)
	}
	if _, err := svc.Get(ctx, runningUnbind.ID); err != ErrClusterNotFound {
		t.Errorf("Expected ErrClusterNotFound after unbind, got: %v", err)
	}

	runningForce, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "running-cluster-force",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("Failed to create second cluster: %v", err)
	}
	if err := svc.UpdateStatus(ctx, runningForce.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("Failed to update status: %v", err)
	}
	if err := svc.Delete(ctx, runningForce.ID, true); err != nil {
		t.Errorf("Expected force delete (force=true) to stop and remove running cluster, got: %v", err)
	}
	if _, err := svc.Get(ctx, runningForce.ID); err != ErrClusterNotFound {
		t.Errorf("Expected ErrClusterNotFound after force delete, got: %v", err)
	}
}

func TestClusterServiceStartUsesNodeInstallDirAndRefreshesProcess(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "host-1",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.1",
		AgentID:       "agent-1",
		AgentStatus:   "installed",
		LastHeartbeat: &now,
	})

	svc := NewService(repo, mockHostProvider, nil)
	agentSender := &mockOperationAgentSender{}
	svc.SetAgentCommandSender(agentSender)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "upgrade-cluster",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "2.3.11",
		InstallDir:     "/opt/seatunnel-2.3.11",
	})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	node, err := svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel-2.3.12",
		HazelcastPort: 5801,
		APIPort:       8080,
		WorkerPort:    5802,
		SkipPrecheck:  true,
	})
	if err != nil {
		t.Fatalf("AddNode returned error: %v", err)
	}

	result, err := svc.Start(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if result == nil || !result.Success {
		t.Fatalf("expected successful start result, got %+v", result)
	}

	foundStartCommand := false
	foundProcessCheck := false
	for _, command := range agentSender.snapshot() {
		switch command.commandType {
		case string(OperationStart):
			foundStartCommand = true
			if got := command.params["install_dir"]; got != "/opt/seatunnel-2.3.12" {
				t.Fatalf("expected cluster start to use node install dir, got %q", got)
			}
			wantName := processidentity.ManagedName("/opt/seatunnel-2.3.12", string(NodeRoleMasterWorker))
			if got := command.params["process_name"]; got != wantName {
				t.Fatalf("expected cluster start process name %q, got %q", wantName, got)
			}
		case "check_process":
			foundProcessCheck = true
			if got := command.params["install_dir"]; got != "/opt/seatunnel-2.3.12" {
				t.Fatalf("expected process check to use node install dir, got %q", got)
			}
		}
	}
	if !foundStartCommand {
		t.Fatalf("expected start command to be sent, got %+v", agentSender.snapshot())
	}
	if !foundProcessCheck {
		t.Fatalf("expected process check command to be sent, got %+v", agentSender.snapshot())
	}

	updatedNode, err := repo.GetNodeByID(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNodeByID returned error: %v", err)
	}
	if updatedNode.ProcessPID != 4321 {
		t.Fatalf("expected process PID to be refreshed to 4321, got %d", updatedNode.ProcessPID)
	}
	if updatedNode.Status != NodeStatusRunning {
		t.Fatalf("expected node status running after PID refresh, got %q", updatedNode.Status)
	}
}

func intPtr(v int) *int {
	return &v
}

func TestService_AddNode_hybridNormalizesRoleToMasterWorker(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "hybrid-host",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.1",
		AgentStatus:   "installed",
		LastHeartbeat: &now,
	})

	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "hybrid-normalize",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	node, err := svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
		HostID: 1,
		Role:   NodeRoleMaster,
	})
	if err != nil {
		t.Fatalf("AddNode returned error: %v", err)
	}

	if node.Role != NodeRoleMasterWorker {
		t.Fatalf("expected hybrid node role to normalize to %q, got %q", NodeRoleMasterWorker, node.Role)
	}
	if node.HazelcastPort != DefaultPorts.MasterHazelcast {
		t.Fatalf("expected hybrid hazelcast port %d, got %d", DefaultPorts.MasterHazelcast, node.HazelcastPort)
	}
	if node.WorkerPort != DefaultPorts.WorkerHazelcast {
		t.Fatalf("expected hybrid worker port %d, got %d", DefaultPorts.WorkerHazelcast, node.WorkerPort)
	}
}

func TestService_EnsureNodeForInstallationCreatesAndRefreshesNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            10,
		Name:          "installer-host",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.1",
		AgentStatus:   "installed",
		LastHeartbeat: &now,
	})
	service := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()
	clusterInfo, err := service.Create(ctx, &CreateClusterRequest{
		Name:           "installer-register",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "2.3.12",
		InstallDir:     "/tmp/seatunnel-default",
	})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	if err := service.EnsureNodeForInstallation(ctx, clusterInfo.ID, 10, "master/worker", "/tmp/seatunnel-2.3.12-retry", 15822, 18099, 15823, ""); err != nil {
		t.Fatalf("EnsureNodeForInstallation create returned error: %v", err)
	}
	node, err := repo.GetNodeByClusterAndHostAndRole(ctx, clusterInfo.ID, 10, "master/worker")
	if err != nil {
		t.Fatalf("GetNodeByClusterAndHostAndRole returned error: %v", err)
	}
	if node == nil {
		t.Fatal("expected node to be created")
	}
	if node.InstallDir != "/tmp/seatunnel-2.3.12-retry" || node.HazelcastPort != 15822 || node.APIPort != 18099 || node.WorkerPort != 15823 {
		t.Fatalf("unexpected created node: %+v", node)
	}

	if err := service.EnsureNodeForInstallation(ctx, clusterInfo.ID, 10, "master/worker", "/tmp/seatunnel-2.3.12-refreshed", 15832, 18109, 15833, ""); err != nil {
		t.Fatalf("EnsureNodeForInstallation refresh returned error: %v", err)
	}
	refreshed, err := repo.GetNodeByClusterAndHostAndRole(ctx, clusterInfo.ID, 10, "master/worker")
	if err != nil {
		t.Fatalf("GetNodeByClusterAndHostAndRole returned error: %v", err)
	}
	if refreshed.ID != node.ID {
		t.Fatalf("expected existing node to be refreshed, got old id %d and new id %d", node.ID, refreshed.ID)
	}
	if refreshed.InstallDir != "/tmp/seatunnel-2.3.12-refreshed" || refreshed.HazelcastPort != 15832 || refreshed.APIPort != 18109 || refreshed.WorkerPort != 15833 {
		t.Fatalf("unexpected refreshed node: %+v", refreshed)
	}
}

func TestService_EnsureNodeForInstallationStoresJavaHome(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{ID: 10, Name: "jdk-host", HostType: "bare_metal", IPAddress: "127.0.0.1", AgentStatus: "installed", LastHeartbeat: &now})
	mockHostProvider.AddHost(&HostInfo{ID: 11, Name: "jdk-host-2", HostType: "bare_metal", IPAddress: "127.0.0.2", AgentStatus: "installed", LastHeartbeat: &now})
	service := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()
	clusterInfo, err := service.Create(ctx, &CreateClusterRequest{Name: "jdk-cluster", DeploymentMode: DeploymentModeHybrid, Version: "2.3.12", InstallDir: "/opt/seatunnel"})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	if err := service.EnsureNodeForInstallation(ctx, clusterInfo.ID, 10, "master/worker", "/opt/seatunnel", 5801, 8080, 5802, " /opt/jdk8/ "); err != nil {
		t.Fatalf("EnsureNodeForInstallation returned error: %v", err)
	}
	if err := service.EnsureNodeForInstallation(ctx, clusterInfo.ID, 11, "master/worker", "/opt/seatunnel", 5801, 8080, 5802, "/opt/jdk11"); err != nil {
		t.Fatalf("EnsureNodeForInstallation second host returned error: %v", err)
	}
	first, _ := repo.GetNodeByClusterAndHostAndRole(ctx, clusterInfo.ID, 10, "master/worker")
	second, _ := repo.GetNodeByClusterAndHostAndRole(ctx, clusterInfo.ID, 11, "master/worker")
	if first == nil || first.JavaHome != "/opt/jdk8" {
		t.Fatalf("first node java_home = %+v, want /opt/jdk8", first)
	}
	if second == nil || second.JavaHome != "/opt/jdk11" {
		t.Fatalf("second node java_home = %+v, want /opt/jdk11 (per-node path)", second)
	}

	if err := service.EnsureNodeForInstallation(ctx, clusterInfo.ID, 10, "master/worker", "/opt/seatunnel", 5801, 8080, 5802, ""); err != nil {
		t.Fatalf("EnsureNodeForInstallation refresh returned error: %v", err)
	}
	refreshed, _ := repo.GetNodeByClusterAndHostAndRole(ctx, clusterInfo.ID, 10, "master/worker")
	if refreshed.JavaHome != "" {
		t.Fatalf("refreshed java_home = %q, want empty (auto detection)", refreshed.JavaHome)
	}
	if err := service.EnsureNodeForInstallation(ctx, clusterInfo.ID, 10, "master/worker", "/opt/seatunnel", 5801, 8080, 5802, "relative/jdk"); err == nil {
		t.Fatal("expected relative java_home to be rejected")
	}
}

func TestService_StartNodeByClusterAndHostAndRoleNormalizesHybridRole(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            10,
		Name:          "installer-host",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.1",
		AgentStatus:   "installed",
		AgentID:       "agent-installer",
		LastHeartbeat: &now,
	})
	service := NewService(repo, mockHostProvider, nil)
	agentSender := &scriptedAgentSender{
		send: func(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
			if commandType == string(OperationStart) && params["role"] != string(NodeRoleMasterWorker) {
				t.Fatalf("expected normalized start role %q, got %q", NodeRoleMasterWorker, params["role"])
			}
			return true, "started", nil
		},
	}
	service.SetAgentCommandSender(agentSender)
	ctx := context.Background()

	clusterInfo, err := service.Create(ctx, &CreateClusterRequest{
		Name:           "installer-hybrid-start",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "2.3.13",
		InstallDir:     "/tmp/seatunnel-2.3.13",
	})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if err := service.EnsureNodeForInstallation(ctx, clusterInfo.ID, 10, "master", "/tmp/seatunnel-2.3.13", 38181, 38080, 38182, ""); err != nil {
		t.Fatalf("EnsureNodeForInstallation returned error: %v", err)
	}

	success, message, err := service.StartNodeByClusterAndHostAndRole(ctx, clusterInfo.ID, 10, "master")
	if err != nil {
		t.Fatalf("StartNodeByClusterAndHostAndRole returned error: %v", err)
	}
	if !success || message != "started" {
		t.Fatalf("unexpected start result: success=%v message=%q", success, message)
	}
}

func TestService_GetStatus_refreshesStoppedProcessToStoppedCluster(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "t13",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.1",
		AgentStatus:   "installed",
		AgentID:       "agent-t13",
		LastHeartbeat: &now,
	})

	agentSender := &scriptedAgentSender{
		send: func(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
			if commandType == "check_process" {
				return false, "SeaTunnel process not found", nil
			}
			return true, "ok", nil
		},
	}

	svc := NewService(repo, mockHostProvider, nil)
	svc.SetAgentCommandSender(agentSender)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "t13-cluster",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	node, err := svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		WorkerPort:    5802,
		SkipPrecheck:  true,
	})
	if err != nil {
		t.Fatalf("AddNode returned error: %v", err)
	}

	if err := repo.UpdateNodeProcess(ctx, node.ID, 4321, "running"); err != nil {
		t.Fatalf("UpdateNodeProcess returned error: %v", err)
	}
	if err := repo.UpdateStatus(ctx, cluster.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("UpdateStatus returned error: %v", err)
	}

	status, err := svc.GetStatus(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("GetStatus returned error: %v", err)
	}

	if status.Status != ClusterStatusStopped {
		t.Fatalf("expected cluster status stopped after refresh, got %q", status.Status)
	}
	if len(status.Nodes) != 1 {
		t.Fatalf("expected 1 node status, got %d", len(status.Nodes))
	}
	if status.Nodes[0].Status != NodeStatusStopped {
		t.Fatalf("expected node status stopped after refresh, got %q", status.Nodes[0].Status)
	}

	updatedNode, err := repo.GetNodeByID(ctx, node.ID)
	if err != nil {
		t.Fatalf("GetNodeByID returned error: %v", err)
	}
	if updatedNode.ProcessPID != 0 {
		t.Fatalf("expected process PID reset to 0, got %d", updatedNode.ProcessPID)
	}
	if updatedNode.Status != NodeStatusStopped {
		t.Fatalf("expected persisted node status stopped, got %q", updatedNode.Status)
	}
}

func TestService_ListWithInfo_usesRefreshedRuntimeStatus(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "t13",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.1",
		AgentStatus:   "installed",
		AgentID:       "agent-t13",
		LastHeartbeat: &now,
	})

	agentSender := &scriptedAgentSender{
		send: func(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
			if commandType == "check_process" {
				return false, "SeaTunnel process not found", nil
			}
			return true, "ok", nil
		},
	}

	svc := NewService(repo, mockHostProvider, nil)
	svc.SetAgentCommandSender(agentSender)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "list-info-refresh",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	node, err := svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		WorkerPort:    5802,
		SkipPrecheck:  true,
	})
	if err != nil {
		t.Fatalf("AddNode returned error: %v", err)
	}

	if err := repo.UpdateNodeProcess(ctx, node.ID, 4321, "running"); err != nil {
		t.Fatalf("UpdateNodeProcess returned error: %v", err)
	}
	if err := repo.UpdateStatus(ctx, cluster.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("UpdateStatus returned error: %v", err)
	}

	clusters, total, err := svc.ListWithInfo(ctx, &ClusterFilter{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListWithInfo returned error: %v", err)
	}
	if total != 1 {
		t.Fatalf("expected total 1, got %d", total)
	}
	if len(clusters) != 1 {
		t.Fatalf("expected 1 cluster info, got %d", len(clusters))
	}
	if clusters[0].Status != ClusterStatusStopped {
		t.Fatalf("expected refreshed cluster status stopped, got %q", clusters[0].Status)
	}
}

func TestService_AddNodes_sameHostSeparatedCreatesMasterAndWorkerAtomically(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "separated-host",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.2",
		AgentStatus:   "installed",
		LastHeartbeat: &now,
	})

	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "separated-batch",
		DeploymentMode: DeploymentModeSeparated,
		Config: ClusterConfig{
			"jvm": map[string]interface{}{
				"master_heap_size": 2,
				"worker_heap_size": 4,
			},
		},
	})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	nodes, err := svc.AddNodes(ctx, cluster.ID, &AddNodesRequest{
		HostID:     1,
		InstallDir: "/opt/seatunnel",
		Entries: []AddNodeEntryRequest{
			{
				Role:          NodeRoleMaster,
				HazelcastPort: 5801,
				APIPort:       8080,
				Overrides: &NodeOverrides{
					JVM: &NodeJVMOverrides{MasterHeapSize: intPtr(6)},
				},
			},
			{
				Role:          NodeRoleWorker,
				HazelcastPort: 5802,
				Overrides: &NodeOverrides{
					JVM: &NodeJVMOverrides{WorkerHeapSize: intPtr(8)},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("AddNodes returned error: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("expected 2 created nodes, got %d", len(nodes))
	}

	storedNodes, err := repo.GetNodesByClusterID(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("GetNodesByClusterID returned error: %v", err)
	}
	if len(storedNodes) != 2 {
		t.Fatalf("expected 2 stored nodes, got %d", len(storedNodes))
	}

	roleMap := make(map[NodeRole]*ClusterNode, len(storedNodes))
	for _, node := range storedNodes {
		roleMap[node.Role] = node
	}
	if roleMap[NodeRoleMaster] == nil || roleMap[NodeRoleWorker] == nil {
		t.Fatalf("expected both master and worker nodes, got %+v", roleMap)
	}
	if roleMap[NodeRoleMaster].Overrides.JVM == nil || roleMap[NodeRoleMaster].Overrides.JVM.MasterHeapSize == nil || *roleMap[NodeRoleMaster].Overrides.JVM.MasterHeapSize != 6 {
		t.Fatalf("expected master JVM override 6GB, got %+v", roleMap[NodeRoleMaster].Overrides)
	}
	if roleMap[NodeRoleWorker].Overrides.JVM == nil || roleMap[NodeRoleWorker].Overrides.JVM.WorkerHeapSize == nil || *roleMap[NodeRoleWorker].Overrides.JVM.WorkerHeapSize != 8 {
		t.Fatalf("expected worker JVM override 8GB, got %+v", roleMap[NodeRoleWorker].Overrides)
	}
}

func TestClusterNode_ResolveJVM_usesNodeOverrideOverClusterDefault(t *testing.T) {
	clusterConfig := ClusterConfig{
		"jvm": map[string]interface{}{
			"hybrid_heap_size": 3,
			"master_heap_size": 2,
			"worker_heap_size": 4,
		},
	}
	node := &ClusterNode{
		Role: NodeRoleWorker,
		Overrides: NodeOverrides{
			JVM: &NodeJVMOverrides{
				WorkerHeapSize: intPtr(10),
			},
		},
	}

	resolved := node.ResolveJVM(clusterConfig)
	if resolved == nil {
		t.Fatalf("expected resolved JVM config")
	}
	if resolved.MasterHeapSize != 2 {
		t.Fatalf("expected master heap to inherit 2GB, got %d", resolved.MasterHeapSize)
	}
	if resolved.WorkerHeapSize != 10 {
		t.Fatalf("expected worker heap override 10GB, got %d", resolved.WorkerHeapSize)
	}
}

func TestService_Create_SeparatedModeValidation(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", AgentStatus: "installed", LastHeartbeat: &now})
	mockHostProvider.AddHost(&HostInfo{ID: 2, Name: "host-2", IPAddress: "127.0.0.2", AgentID: "agent-2", AgentStatus: "installed", LastHeartbeat: &now})

	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	_, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "separated-no-worker",
		DeploymentMode: DeploymentModeSeparated,
		Nodes: []CreateNodeFromDiscovery{
			{HostID: 1, Role: "master", InstallDir: "/opt/seatunnel", HazelcastPort: 5801, APIPort: 8080},
		},
	})
	if err != ErrSeparatedClusterRequiresMasterAndWorker {
		t.Fatalf("expected ErrSeparatedClusterRequiresMasterAndWorker, got %v", err)
	}

	_, err = svc.Create(ctx, &CreateClusterRequest{
		Name:           "separated-no-master",
		DeploymentMode: DeploymentModeSeparated,
		Nodes: []CreateNodeFromDiscovery{
			{HostID: 2, Role: "worker", InstallDir: "/opt/seatunnel", HazelcastPort: 5802},
		},
	})
	if err != ErrSeparatedClusterRequiresMasterAndWorker {
		t.Fatalf("expected ErrSeparatedClusterRequiresMasterAndWorker, got %v", err)
	}

	createdCluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "separated-valid",
		DeploymentMode: DeploymentModeSeparated,
		Nodes: []CreateNodeFromDiscovery{
			{HostID: 1, Role: "master", InstallDir: "/opt/seatunnel", HazelcastPort: 5801, APIPort: 8080},
			{HostID: 2, Role: "worker", InstallDir: "/opt/seatunnel", HazelcastPort: 5802},
		},
	})
	if err != nil {
		t.Fatalf("expected create cluster to succeed, got %v", err)
	}
	if createdCluster == nil || createdCluster.ID == 0 {
		t.Fatalf("expected created cluster to be valid")
	}
}

func TestService_CreateFromDiscovery_PopulatesInstallDirAndPortsAndSeedsPID(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", AgentStatus: "installed", LastHeartbeat: &now})
	mockHostProvider.AddHost(&HostInfo{ID: 2, Name: "host-2", IPAddress: "127.0.0.2", AgentID: "agent-2", AgentStatus: "installed", LastHeartbeat: &now})

	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	createdCluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "discovery-cluster",
		DeploymentMode: DeploymentModeSeparated,
		Nodes: []CreateNodeFromDiscovery{
			{
				HostID:        1,
				Role:          "master",
				InstallDir:    "/opt/seatunnel-discovered",
				HazelcastPort: 5801,
				APIPort:       8080,
				PID:           11223,
			},
			{
				HostID:        2,
				Role:          "worker",
				InstallDir:    "/opt/seatunnel-discovered",
				HazelcastPort: 5802,
				PID:           11224,
			},
		},
	})
	if err != nil {
		t.Fatalf("failed to create cluster: %v", err)
	}

	if createdCluster.InstallDir != "/opt/seatunnel-discovered" {
		t.Errorf("expected cluster install dir '/opt/seatunnel-discovered', got '%s'", createdCluster.InstallDir)
	}

	ports := createdCluster.Config.GetPortConfig()
	if ports == nil {
		t.Fatalf("expected cluster port config to be populated, got nil")
	}
	if ports.MasterHazelcastPort != 5801 {
		t.Errorf("expected MasterHazelcastPort 5801, got %d", ports.MasterHazelcastPort)
	}
	if ports.MasterAPIPort != 8080 {
		t.Errorf("expected MasterAPIPort 8080, got %d", ports.MasterAPIPort)
	}
	if ports.WorkerPort != 5802 {
		t.Errorf("expected WorkerPort 5802, got %d", ports.WorkerPort)
	}

	nodes, err := repo.GetNodesByClusterID(ctx, createdCluster.ID)
	if err != nil {
		t.Fatalf("failed to get nodes: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(nodes))
	}

	for _, n := range nodes {
		if n.Role == NodeRoleMaster {
			if n.ProcessPID != 11223 {
				t.Errorf("expected master node PID 11223, got %d", n.ProcessPID)
			}
			if n.Status != NodeStatusRunning {
				t.Errorf("expected master node status running, got %s", n.Status)
			}
		} else if n.Role == NodeRoleWorker {
			if n.ProcessPID != 11224 {
				t.Errorf("expected worker node PID 11224, got %d", n.ProcessPID)
			}
			if n.Status != NodeStatusRunning {
				t.Errorf("expected worker node status running, got %s", n.Status)
			}
		}
	}
}

func TestService_RefreshNodeProcessesForStatus_PendingNodeHealing(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", AgentStatus: "installed", LastHeartbeat: &now})

	svc := NewService(repo, mockHostProvider, nil)
	agentSender := &mockOperationAgentSender{}
	svc.SetAgentCommandSender(agentSender)

	ctx := context.Background()

	cluster := &Cluster{
		Name:           "pending-heal-cluster",
		DeploymentMode: DeploymentModeHybrid,
		InstallDir:     "/opt/seatunnel",
		Status:         ClusterStatusDeploying,
	}
	if err := repo.Create(ctx, cluster); err != nil {
		t.Fatalf("failed to create cluster: %v", err)
	}

	node := &ClusterNode{
		ClusterID:     cluster.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		Status:        NodeStatusPending,
		ProcessPID:    0,
	}
	if err := repo.AddNode(ctx, node); err != nil {
		t.Fatalf("failed to add node: %v", err)
	}

	statusInfo, err := svc.GetStatus(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("GetStatus failed: %v", err)
	}

	updatedNode, err := repo.GetNodeByID(ctx, node.ID)
	if err != nil {
		t.Fatalf("failed to get updated node: %v", err)
	}
	if updatedNode.ProcessPID != 4321 {
		t.Errorf("expected node PID to be updated to 4321, got %d", updatedNode.ProcessPID)
	}
	if updatedNode.Status != NodeStatusRunning {
		t.Errorf("expected node status to be running, got %s", updatedNode.Status)
	}
	if statusInfo.HealthStatus != HealthStatusHealthy {
		t.Errorf("expected cluster health healthy, got %s", statusInfo.HealthStatus)
	}
}

func TestService_CreateFromDiscovery_SynchronizesAndAutoStartsSTXJavaProxy(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", AgentStatus: "installed", LastHeartbeat: &now})

	agentSender := &mockOperationAgentSender{}
	svc := NewService(repo, mockHostProvider, nil)
	svc.SetAgentCommandSender(agentSender)

	ctx := context.Background()

	createdCluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "proxy-cluster",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "2.3.9",
		Config: ClusterConfig{
			"stx_java_proxy": map[string]interface{}{
				"port":       18090,
				"jvm_opts":   "-Xms256m -Xmx1024m",
				"auto_start": true,
			},
		},
		Nodes: []CreateNodeFromDiscovery{
			{
				HostID:        1,
				Role:          "hybrid",
				InstallDir:    "/opt/seatunnel",
				HazelcastPort: 5801,
				APIPort:       8080,
				PID:           12345,
			},
		},
	})
	if err != nil {
		t.Fatalf("failed to create cluster: %v", err)
	}

	proxyCfg := createdCluster.Config.GetSTXJavaProxyConfig()
	if proxyCfg == nil {
		t.Fatalf("expected stx_java_proxy config to be present")
	}
	if proxyCfg.Port != 18090 {
		t.Errorf("expected proxy port 18090, got %d", proxyCfg.Port)
	}
	if proxyCfg.JvmOpts != "-Xms256m -Xmx1024m" {
		t.Errorf("expected jvm_opts '-Xms256m -Xmx1024m', got '%s'", proxyCfg.JvmOpts)
	}

	portCfg := createdCluster.Config.GetPortConfig()
	if portCfg == nil || portCfg.JavaProxyPort != 18090 {
		t.Errorf("expected portCfg.JavaProxyPort to be 18090, got %+v", portCfg)
	}

	time.Sleep(100 * time.Millisecond)

	foundProxyStart := false
	for _, cmd := range agentSender.snapshot() {
		if cmd.commandType == "start" && cmd.params["service"] == "stx_java_proxy" {
			foundProxyStart = true
			if cmd.params["port"] != "18090" {
				t.Errorf("expected command port '18090', got '%s'", cmd.params["port"])
			}
			if cmd.params["jvm_opts"] != "-Xms256m -Xmx1024m" {
				t.Errorf("expected command jvm_opts '-Xms256m -Xmx1024m', got '%s'", cmd.params["jvm_opts"])
			}
			break
		}
	}
	if !foundProxyStart {
		t.Errorf("expected start stx_java_proxy command to be sent, recorded commands: %+v", agentSender.snapshot())
	}
}

func TestService_GetWithInfo_populatesOnlineNodesAndHealth(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "detail-host",
		HostType:      "bare_metal",
		IPAddress:     "127.0.0.3",
		AgentStatus:   "installed",
		AgentID:       "agent-detail",
		LastHeartbeat: &now,
	})
	svc := NewService(repo, mockHostProvider, nil)
	svc.SetAgentCommandSender(&scriptedAgentSender{
		send: func(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
			return true, "ok", nil
		},
	})
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{Name: "detail-info", DeploymentMode: DeploymentModeHybrid})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	node, err := svc.AddNode(ctx, cluster.ID, &AddNodeRequest{
		HostID: 1, Role: NodeRoleMasterWorker, InstallDir: "/opt/seatunnel",
		HazelcastPort: 5801, APIPort: 8080, WorkerPort: 5802, SkipPrecheck: true,
	})
	if err != nil {
		t.Fatalf("AddNode returned error: %v", err)
	}
	if err := repo.UpdateNodeProcess(ctx, node.ID, 4321, "running"); err != nil {
		t.Fatalf("UpdateNodeProcess returned error: %v", err)
	}
	if err := repo.UpdateStatus(ctx, cluster.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("UpdateStatus returned error: %v", err)
	}

	info, err := svc.GetWithInfo(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("GetWithInfo returned error: %v", err)
	}
	if info.NodeCount != 1 || info.OnlineNodes != 1 {
		t.Fatalf("expected node_count=1 online_nodes=1, got %d/%d", info.NodeCount, info.OnlineNodes)
	}
	if info.HealthStatus == "" {
		t.Fatal("health_status must be populated on the detail API")
	}
	list, _, err := svc.ListWithInfo(ctx, &ClusterFilter{Page: 1, PageSize: 10})
	if err != nil || len(list) != 1 {
		t.Fatalf("ListWithInfo: %v (%d)", err, len(list))
	}
	if list[0].OnlineNodes != info.OnlineNodes || list[0].HealthStatus != info.HealthStatus || list[0].Status != info.Status {
		t.Fatalf("detail %+v differs from list %+v", info, list[0])
	}

	old := now.Add(-time.Hour)
	mockHostProvider.AddHost(&HostInfo{ID: 1, Name: "detail-host", HostType: "bare_metal", IPAddress: "127.0.0.3", AgentStatus: "offline", AgentID: "agent-detail", LastHeartbeat: &old})
	info, err = svc.GetWithInfo(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("GetWithInfo returned error: %v", err)
	}
	if info.OnlineNodes != 0 || info.HealthStatus == string(HealthStatusHealthy) {
		t.Fatalf("offline host: got online=%d health=%s", info.OnlineNodes, info.HealthStatus)
	}

	if _, err := svc.GetWithInfo(ctx, 9999); err == nil {
		t.Fatal("expected error for missing cluster")
	}
}

func TestService_CreateFromDiscovery_InheritsDiscoveredClusterNameAsClusterCode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	mockHostProvider := NewMockHostProvider()
	now := time.Now()
	mockHostProvider.AddHost(&HostInfo{ID: 1, Name: "host-1", IPAddress: "127.0.0.1", AgentID: "agent-1", AgentStatus: "installed", LastHeartbeat: &now})

	svc := NewService(repo, mockHostProvider, nil)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "生产实时计算集群",
		DeploymentMode: DeploymentModeHybrid,
		Nodes: []CreateNodeFromDiscovery{
			{
				HostID:        1,
				Role:          "hybrid",
				InstallDir:    "/opt/seatunnel",
				HazelcastPort: 5801,
				APIPort:       8080,
				ClusterName:   "prod-zeta-engine",
			},
		},
	})
	if err != nil {
		t.Fatalf("failed to create cluster: %v", err)
	}

	if cluster.ClusterCode != "prodzetaengine" {
		t.Fatalf("expected cluster code 'prodzetaengine', got %q", cluster.ClusterCode)
	}
}

func TestClusterInfoWithStatusSyncsK8sNodeCount(t *testing.T) {
	overviewServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"projectVersion":"3.1.0"}`))
	}))
	defer overviewServer.Close()

	pods := []corev1.Pod{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-master-0",
				Namespace: "seatunnel",
				Labels:    map[string]string{"app": "seatunnel"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "e2esess-master"},
				},
			},
			Status: corev1.PodStatus{
				Phase:      corev1.PodRunning,
				PodIP:      "10.0.0.1",
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-worker-0",
				Namespace: "seatunnel",
				Labels:    map[string]string{"app": "seatunnel"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "e2esess-worker"},
				},
			},
			Status: corev1.PodStatus{
				Phase:      corev1.PodRunning,
				PodIP:      "10.0.0.2",
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			},
		},
	}
	client := fake.NewSimpleClientset(&pods[0], &pods[1])

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	svc.k8sManager = k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: overviewServer.URL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return client, nil
		},
	)

	ctx := context.Background()
	hostID := uint(15)
	c := &Cluster{
		Name:           "e2e-sess",
		ClusterCode:    "e2esess",
		DeploymentMode: DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              15,
				"namespace":            "seatunnel",
				"access_mode":          "external",
				"external_base_url":    overviewServer.URL,
				"cluster_service_name": "e2esess",
				"master_http_port":     8080,
				"master_replicas":      1,
				"worker_replicas":      1,
				"label_selector":       "app=seatunnel",
			},
		},
	}
	if err := repo.Create(ctx, c); err != nil {
		t.Fatalf("create k8s cluster: %v", err)
	}

	info, err := svc.GetWithInfo(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetWithInfo: %v", err)
	}
	if info.NodeCount != 2 || info.OnlineNodes != 2 || info.HealthStatus != string(HealthStatusHealthy) {
		t.Fatalf("expected node_count=2 online_nodes=2 healthy, got node_count=%d online_nodes=%d health=%s", info.NodeCount, info.OnlineNodes, info.HealthStatus)
	}

	list, _, err := svc.ListWithInfo(ctx, &ClusterFilter{Page: 1, PageSize: 10})
	if err != nil || len(list) != 1 {
		t.Fatalf("ListWithInfo: err=%v len=%d", err, len(list))
	}
	if list[0].NodeCount != 2 || list[0].OnlineNodes != 2 {
		t.Fatalf("expected list node_count=2 online_nodes=2, got %d/%d", list[0].NodeCount, list[0].OnlineNodes)
	}
}

func TestListExternalDiscoveryClusterIDsSkipsApplicationTemplatesAndInstances(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	ctx := context.Background()

	bareRunning := &Cluster{Name: "bare-running", DeploymentMode: DeploymentModeHybrid, Status: ClusterStatusRunning, InfraType: string(infra.TypeBareMetal)}
	k8sSession := &Cluster{Name: "k8s-session", DeploymentMode: DeploymentModeSeparated, Status: ClusterStatusRunning, InfraType: string(infra.TypeK8sSession)}
	appTemplate := &Cluster{Name: "app-template", DeploymentMode: DeploymentModeSeparated, Status: ClusterStatusRunning, InfraType: string(infra.TypeK8sAppTemplate)}
	appInstance := &Cluster{Name: "app-instance", DeploymentMode: DeploymentModeSeparated, Status: ClusterStatusRunning, InfraType: string(infra.TypeK8sAppInstance), AutoRegistered: true}
	k8sStopped := &Cluster{Name: "k8s-stopped", DeploymentMode: DeploymentModeSeparated, Status: ClusterStatusStopped, InfraType: string(infra.TypeK8sSession)}
	optedOut := &Cluster{
		Name:           "opted-out",
		DeploymentMode: DeploymentModeHybrid,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeBareMetal),
		Config:         ClusterConfig{"external_job_discovery_enabled": false},
	}

	for _, item := range []*Cluster{bareRunning, k8sSession, appTemplate, appInstance, k8sStopped, optedOut} {
		if err := repo.Create(ctx, item); err != nil {
			t.Fatalf("create %s: %v", item.Name, err)
		}
	}

	got, err := svc.ListExternalDiscoveryClusterIDs(ctx)
	if err != nil {
		t.Fatalf("ListExternalDiscoveryClusterIDs: %v", err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	want := []uint{bareRunning.ID, k8sSession.ID}
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected discovery cluster IDs %v, got %v", want, got)
	}
}

func TestResolveClusterHostOwnedPorts(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	ctx := context.Background()

	c := &Cluster{
		Name:           "owned-ports-cluster",
		DeploymentMode: DeploymentModeSeparated,
		Version:        "2.3.13",
		Status:         ClusterStatusRunning,
		InstallDir:     "/opt/seatunnel-2.3.13",
		Config: ClusterConfig{
			"ports": map[string]interface{}{
				"master_hazelcast_port": 5801,
				"master_api_port":       8080,
				"worker_port":           5802,
				"java_proxy_port":       18081,
			},
		},
	}
	if err := repo.Create(ctx, c); err != nil {
		t.Fatalf("create cluster: %v", err)
	}

	nodes := []*ClusterNode{
		{ClusterID: c.ID, HostID: 1, Role: NodeRoleMaster, InstallDir: "/opt/seatunnel-2.3.13", HazelcastPort: 5801, APIPort: 8080, Status: NodeStatusRunning, ProcessPID: 4242},
		{ClusterID: c.ID, HostID: 1, Role: NodeRoleWorker, InstallDir: "/opt/seatunnel-2.3.13", HazelcastPort: 5802, Status: NodeStatusRunning, ProcessPID: 4243},
		{ClusterID: c.ID, HostID: 2, Role: NodeRoleWorker, InstallDir: "/opt/seatunnel-2.3.13", HazelcastPort: 5802, Status: NodeStatusError, ProcessPID: 0},
	}
	for _, node := range nodes {
		if err := repo.AddNode(ctx, node); err != nil {
			t.Fatalf("add node: %v", err)
		}
	}

	host1Owned, err := svc.ResolveClusterHostOwnedPorts(ctx, c.ID, 1, "/opt/seatunnel-2.3.13/")
	if err != nil {
		t.Fatalf("ResolveClusterHostOwnedPorts host1: %v", err)
	}
	if len(host1Owned) != 4 {
		t.Fatalf("expected 4 owned ports on host 1, got %+v", host1Owned)
	}

	host1OtherDir, err := svc.ResolveClusterHostOwnedPorts(ctx, c.ID, 1, "/opt/seatunnel-other")
	if err != nil {
		t.Fatalf("ResolveClusterHostOwnedPorts host1 other dir: %v", err)
	}
	if len(host1OtherDir) != 0 {
		t.Fatalf("expected no owned ports for mismatched install_dir, got %+v", host1OtherDir)
	}

	host2Owned, err := svc.ResolveClusterHostOwnedPorts(ctx, c.ID, 2, "/opt/seatunnel-2.3.13")
	if err != nil {
		t.Fatalf("ResolveClusterHostOwnedPorts host2: %v", err)
	}
	if len(host2Owned) != 1 || host2Owned[0].Port != 18081 || host2Owned[0].Kind != "java_proxy" {
		t.Fatalf("expected only java_proxy candidate on inactive host 2, got %+v", host2Owned)
	}

	host3Owned, err := svc.ResolveClusterHostOwnedPorts(ctx, c.ID, 3, "/opt/seatunnel-2.3.13")
	if err != nil {
		t.Fatalf("ResolveClusterHostOwnedPorts host3: %v", err)
	}
	if len(host3Owned) != 0 {
		t.Fatalf("expected no owned ports on host not in cluster, got %+v", host3Owned)
	}
}
