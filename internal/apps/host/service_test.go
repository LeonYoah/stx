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
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/testutil/dbtest"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"github.com/leanovate/gopter"
	"github.com/leanovate/gopter/gen"
	"github.com/leanovate/gopter/prop"
	"gorm.io/gorm"
)

func setupServiceTestDB(t *testing.T) (*gorm.DB, func()) {
	t.Helper()
	db, cleanup := dbtest.Open(t, dbtest.WithPrefix("host_svc"))
	if err := db.AutoMigrate(&Host{}, &cluster.Cluster{}, &cluster.ClusterNode{}); err != nil {
		cleanup()
		t.Fatalf("Failed to migrate: %v", err)
	}
	return db, cleanup
}

// genServiceValidHostName generates valid host names for service tests
// genServiceValidHostName 为服务测试生成有效的主机名
func genServiceValidHostName() gopter.Gen {
	return gen.RegexMatch("[a-zA-Z][a-zA-Z0-9_-]{0,99}").SuchThat(func(s string) bool {
		return len(s) > 0 && len(s) <= 100
	})
}

// genServiceValidIPv4 generates valid IPv4 addresses for service tests
// genServiceValidIPv4 为服务测试生成有效的 IPv4 地址
func genServiceValidIPv4() gopter.Gen {
	return gopter.CombineGens(
		gen.IntRange(1, 255),
		gen.IntRange(0, 255),
		gen.IntRange(0, 255),
		gen.IntRange(1, 254),
	).Map(func(vals []interface{}) string {
		return fmt.Sprintf("%d.%d.%d.%d",
			vals[0].(int), vals[1].(int), vals[2].(int), vals[3].(int))
	})
}

// genAgentID generates valid agent IDs
// genAgentID 生成有效的 Agent ID
func genAgentID() gopter.Gen {
	return gen.RegexMatch("[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}")
}

// genAgentVersion generates valid agent versions
// genAgentVersion 生成有效的 Agent 版本
func genAgentVersion() gopter.Gen {
	return gopter.CombineGens(
		gen.IntRange(1, 10),
		gen.IntRange(0, 99),
		gen.IntRange(0, 99),
	).Map(func(vals []interface{}) string {
		return fmt.Sprintf("%d.%d.%d", vals[0].(int), vals[1].(int), vals[2].(int))
	})
}

// genResourceUsage generates valid resource usage percentages (0-100)
// genResourceUsage 生成有效的资源使用率百分比 (0-100)
func genResourceUsage() gopter.Gen {
	return gen.Float64Range(0.0, 100.0)
}

// **Feature: stx-agent, Property 3: Agent Registration IP Matching**
// **Validates: Requirements 3.2**
// For any Agent registration request, if the Agent's reported IP address matches
// a registered host's IP address, the system SHALL update that host's Agent status
// to "installed" and associate the Agent ID.

func TestProperty_AgentRegistrationIPMatching(t *testing.T) {
	// **Feature: stx-agent, Property 3: Agent Registration IP Matching**
	// **Validates: Requirements 3.2**

	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = dbtest.PropertyTestRuns(100, 10)
	parameters.Rng.Seed(42)

	properties := gopter.NewProperties(parameters)

	properties.Property("agent registration updates host status when IP matches", prop.ForAll(
		func(hostName string, ipAddress string, agentID string, version string) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			clusterRepo := cluster.NewRepository(db)
			svc := NewService(repo, clusterRepo, nil)
			ctx := context.Background()

			// Create a host first
			// 首先创建一个主机
			host, err := svc.Create(ctx, &CreateHostRequest{
				Name:      hostName,
				IPAddress: ipAddress,
			})
			if err != nil {
				t.Logf("Failed to create host: %v", err)
				return false
			}

			// Verify initial status is not_installed
			// 验证初始状态为 not_installed
			if host.AgentStatus != AgentStatusNotInstalled {
				t.Logf("Initial status should be not_installed, got: %s", host.AgentStatus)
				return false
			}

			// Register agent with matching IP
			// 使用匹配的 IP 注册 Agent
			updatedHost, err := svc.UpdateAgentStatus(ctx, host.ID, ipAddress, agentID, version, nil, "", nil)
			if err != nil {
				t.Logf("Failed to update agent status: %v", err)
				return false
			}

			// Verify status is now installed
			// 验证状态现在为 installed
			if updatedHost.AgentStatus != AgentStatusInstalled {
				t.Logf("Status should be installed after registration, got: %s", updatedHost.AgentStatus)
				return false
			}

			// Verify agent ID is associated
			// 验证 Agent ID 已关联
			if updatedHost.AgentID != agentID {
				t.Logf("Agent ID should be %s, got: %s", agentID, updatedHost.AgentID)
				return false
			}

			// Verify version is stored
			// 验证版本已存储
			if updatedHost.AgentVersion != version {
				t.Logf("Agent version should be %s, got: %s", version, updatedHost.AgentVersion)
				return false
			}

			return true
		},
		genServiceValidHostName(),
		genServiceValidIPv4(),
		genAgentID(),
		genAgentVersion(),
	))

	properties.Property("agent registration auto-creates host when IP does not match any host", prop.ForAll(
		func(hostName string, hostIP string, agentIP string, agentID string, version string) bool {
			// Skip if IPs are the same
			// 如果 IP 相同则跳过
			if hostIP == agentIP {
				return true
			}

			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			clusterRepo := cluster.NewRepository(db)
			svc := NewService(repo, clusterRepo, nil)
			ctx := context.Background()

			// Create a host with one IP
			// 创建一个具有特定 IP 的主机
			_, err := svc.Create(ctx, &CreateHostRequest{
				Name:      hostName,
				IPAddress: hostIP,
			})
			if err != nil {
				t.Logf("Failed to create host: %v", err)
				return false
			}

			// Register agent with different IP; service should auto-create host
			// 使用不同的 IP 注册 Agent；服务应自动创建主机
			updatedHost, err := svc.UpdateAgentStatus(ctx, 0, agentIP, agentID, version, nil, "", nil)
			if err != nil {
				t.Logf("Failed to auto-create host during agent registration: %v", err)
				return false
			}

			if updatedHost.IPAddress != agentIP {
				t.Logf("Auto-created host IP mismatch: expected %s, got %s", agentIP, updatedHost.IPAddress)
				return false
			}
			if updatedHost.AgentStatus != AgentStatusInstalled {
				t.Logf("Auto-created host status should be installed, got: %s", updatedHost.AgentStatus)
				return false
			}
			if updatedHost.AgentID != agentID {
				t.Logf("Auto-created host agent ID should be %s, got: %s", agentID, updatedHost.AgentID)
				return false
			}
			if updatedHost.AgentVersion != version {
				t.Logf("Auto-created host version should be %s, got: %s", version, updatedHost.AgentVersion)
				return false
			}

			hostByIP, err := svc.GetByIP(ctx, agentIP)
			if err != nil {
				t.Logf("Failed to get auto-created host by IP: %v", err)
				return false
			}
			if hostByIP.ID != updatedHost.ID {
				t.Logf("Auto-created host ID mismatch: expected %d, got %d", updatedHost.ID, hostByIP.ID)
				return false
			}

			return true
		},
		genServiceValidHostName(),
		genServiceValidIPv4(),
		genServiceValidIPv4(),
		genAgentID(),
		genAgentVersion(),
	))

	properties.TestingRun(t)
}

// **Feature: stx-agent, Property 4: Heartbeat Data Persistence**
// **Validates: Requirements 3.3**
// For any heartbeat message received from an Agent, the system SHALL update
// the corresponding host's last_heartbeat timestamp and resource usage metrics
// (CPU, memory, disk) to match the heartbeat data.

func TestProperty_HeartbeatDataPersistence(t *testing.T) {
	// **Feature: stx-agent, Property 4: Heartbeat Data Persistence**
	// **Validates: Requirements 3.3**

	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = dbtest.PropertyTestRuns(100, 10)
	parameters.Rng.Seed(42)

	properties := gopter.NewProperties(parameters)

	properties.Property("heartbeat updates host resource usage and timestamp", prop.ForAll(
		func(hostName string, ipAddress string, agentID string, cpuUsage float64, memoryUsage float64, diskUsage float64) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			clusterRepo := cluster.NewRepository(db)
			svc := NewService(repo, clusterRepo, nil)
			ctx := context.Background()

			// Create and register a host
			// 创建并注册一个主机
			host, err := svc.Create(ctx, &CreateHostRequest{
				Name:      hostName,
				IPAddress: ipAddress,
			})
			if err != nil {
				t.Logf("Failed to create host: %v", err)
				return false
			}

			// Register agent
			// 注册 Agent
			_, err = svc.UpdateAgentStatus(ctx, host.ID, ipAddress, agentID, "1.0.0", nil, "", nil)
			if err != nil {
				t.Logf("Failed to register agent: %v", err)
				return false
			}

			// Record time before heartbeat
			// 记录心跳前的时间
			beforeHeartbeat := time.Now().Add(-time.Second)

			// Send heartbeat
			// 发送心跳
			err = svc.UpdateHeartbeat(ctx, agentID, cpuUsage, memoryUsage, diskUsage)
			if err != nil {
				t.Logf("Failed to update heartbeat: %v", err)
				return false
			}

			// Verify heartbeat data was persisted
			// 验证心跳数据已持久化
			updatedHost, err := svc.Get(ctx, host.ID)
			if err != nil {
				t.Logf("Failed to get updated host: %v", err)
				return false
			}

			// Check CPU usage matches (with small tolerance for float comparison)
			// 检查 CPU 使用率匹配（浮点比较允许小误差）
			if !floatEquals(updatedHost.CPUUsage, cpuUsage, 0.01) {
				t.Logf("CPU usage mismatch: expected %f, got %f", cpuUsage, updatedHost.CPUUsage)
				return false
			}

			// Check memory usage matches
			// 检查内存使用率匹配
			if !floatEquals(updatedHost.MemoryUsage, memoryUsage, 0.01) {
				t.Logf("Memory usage mismatch: expected %f, got %f", memoryUsage, updatedHost.MemoryUsage)
				return false
			}

			// Check disk usage matches
			// 检查磁盘使用率匹配
			if !floatEquals(updatedHost.DiskUsage, diskUsage, 0.01) {
				t.Logf("Disk usage mismatch: expected %f, got %f", diskUsage, updatedHost.DiskUsage)
				return false
			}

			// Check last heartbeat was updated
			// 检查最后心跳时间已更新
			if updatedHost.LastHeartbeat == nil {
				t.Logf("Last heartbeat should not be nil")
				return false
			}

			if updatedHost.LastHeartbeat.Before(beforeHeartbeat) {
				t.Logf("Last heartbeat should be after the heartbeat was sent")
				return false
			}

			return true
		},
		genServiceValidHostName(),
		genServiceValidIPv4(),
		genAgentID(),
		genResourceUsage(),
		genResourceUsage(),
		genResourceUsage(),
	))

	properties.TestingRun(t)
}

// floatEquals compares two floats with a tolerance
// floatEquals 使用容差比较两个浮点数
func floatEquals(a, b, tolerance float64) bool {
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff <= tolerance
}

// **Feature: stx-agent, Property 5: Host Offline Detection**
// **Validates: Requirements 3.4**
// For any host that has not received a heartbeat for more than 30 seconds,
// the system SHALL mark the host's status as "offline".

// 执行太久了 暂时屏蔽
// func TestProperty_HostOfflineDetection(t *testing.T) {
// 	// **Feature: stx-agent, Property 5: Host Offline Detection**
// 	// **Validates: Requirements 3.4**

// 	parameters := gopter.DefaultTestParameters()
// 	parameters.MinSuccessfulTests = 100
// 	parameters.Rng.Seed(42)

// 	properties := gopter.NewProperties(parameters)

// 	properties.Property("host is marked offline when heartbeat timeout exceeded", prop.ForAll(
// 		func(hostName string, ipAddress string, agentID string) bool {
// 			db, cleanup := setupServiceTestDB(t)
// 			defer cleanup()

// 			repo := NewRepository(db)
// 			clusterRepo := cluster.NewRepository(db)
// 			// Use a very short timeout for testing (1 second)
// 			// 使用非常短的超时时间进行测试（1秒）
// 			svc := NewService(repo, clusterRepo, &ServiceConfig{
// 				HeartbeatTimeout: 1 * time.Second,
// 			})
// 			ctx := context.Background()

// 			// Create and register a host
// 			// 创建并注册一个主机
// 			host, err := svc.Create(ctx, &CreateHostRequest{
// 				Name:      hostName,
// 				IPAddress: ipAddress,
// 			})
// 			if err != nil {
// 				t.Logf("Failed to create host: %v", err)
// 				return false
// 			}

// 			// Register agent
// 			// 注册 Agent
// 			_, err = svc.UpdateAgentStatus(ctx, ipAddress, agentID, "1.0.0", nil)
// 			if err != nil {
// 				t.Logf("Failed to register agent: %v", err)
// 				return false
// 			}

// 			// Send initial heartbeat
// 			// 发送初始心跳
// 			err = svc.UpdateHeartbeat(ctx, agentID, 50.0, 50.0, 50.0)
// 			if err != nil {
// 				t.Logf("Failed to send heartbeat: %v", err)
// 				return false
// 			}

// 			// Verify host is online
// 			// 验证主机在线
// 			isOnline, err := svc.IsHostOnline(ctx, host.ID)
// 			if err != nil {
// 				t.Logf("Failed to check online status: %v", err)
// 				return false
// 			}
// 			if !isOnline {
// 				t.Logf("Host should be online after heartbeat")
// 				return false
// 			}

// 			// Wait for timeout to expire
// 			// 等待超时过期
// 			time.Sleep(2 * time.Second)

// 			// Check and mark offline
// 			// 检查并标记离线
// 			markedOffline, err := svc.CheckAndMarkOffline(ctx, host.ID)
// 			if err != nil {
// 				t.Logf("Failed to check and mark offline: %v", err)
// 				return false
// 			}

// 			if !markedOffline {
// 				t.Logf("Host should have been marked offline")
// 				return false
// 			}

// 			// Verify host status is now offline
// 			// 验证主机状态现在为离线
// 			updatedHost, err := svc.Get(ctx, host.ID)
// 			if err != nil {
// 				t.Logf("Failed to get updated host: %v", err)
// 				return false
// 			}

// 			if updatedHost.AgentStatus != AgentStatusOffline {
// 				t.Logf("Host status should be offline, got: %s", updatedHost.AgentStatus)
// 				return false
// 			}

// 			return true
// 		},
// 		genServiceValidHostName(),
// 		genServiceValidIPv4(),
// 		genAgentID(),
// 	))

// 	properties.Property("host remains online when heartbeat is within timeout", prop.ForAll(
// 		func(hostName string, ipAddress string, agentID string) bool {
// 			db, cleanup := setupServiceTestDB(t)
// 			defer cleanup()

// 			repo := NewRepository(db)
// 			clusterRepo := cluster.NewRepository(db)
// 			// Use a longer timeout (10 seconds)
// 			// 使用较长的超时时间（10秒）
// 			svc := NewService(repo, clusterRepo, &ServiceConfig{
// 				HeartbeatTimeout: 10 * time.Second,
// 			})
// 			ctx := context.Background()

// 			// Create and register a host
// 			// 创建并注册一个主机
// 			host, err := svc.Create(ctx, &CreateHostRequest{
// 				Name:      hostName,
// 				IPAddress: ipAddress,
// 			})
// 			if err != nil {
// 				t.Logf("Failed to create host: %v", err)
// 				return false
// 			}

// 			// Register agent
// 			// 注册 Agent
// 			_, err = svc.UpdateAgentStatus(ctx, ipAddress, agentID, "1.0.0", nil)
// 			if err != nil {
// 				t.Logf("Failed to register agent: %v", err)
// 				return false
// 			}

// 			// Send heartbeat
// 			// 发送心跳
// 			err = svc.UpdateHeartbeat(ctx, agentID, 50.0, 50.0, 50.0)
// 			if err != nil {
// 				t.Logf("Failed to send heartbeat: %v", err)
// 				return false
// 			}

// 			// Check immediately (should still be online)
// 			// 立即检查（应该仍然在线）
// 			markedOffline, err := svc.CheckAndMarkOffline(ctx, host.ID)
// 			if err != nil {
// 				t.Logf("Failed to check and mark offline: %v", err)
// 				return false
// 			}

// 			// Should NOT be marked offline
// 			// 不应该被标记为离线
// 			if markedOffline {
// 				t.Logf("Host should not be marked offline when heartbeat is recent")
// 				return false
// 			}

// 			// Verify host is still online
// 			// 验证主机仍然在线
// 			updatedHost, err := svc.Get(ctx, host.ID)
// 			if err != nil {
// 				t.Logf("Failed to get updated host: %v", err)
// 				return false
// 			}

// 			if updatedHost.AgentStatus != AgentStatusInstalled {
// 				t.Logf("Host status should still be installed, got: %s", updatedHost.AgentStatus)
// 				return false
// 			}

// 			return true
// 		},
// 		genServiceValidHostName(),
// 		genServiceValidIPv4(),
// 		genAgentID(),
// 	))

// 	properties.TestingRun(t)
// }

// **Feature: stx-agent, Property 6: Host Deletion Constraint**
// **Validates: Requirements 3.6**
// For any host deletion request, if the host is associated with any cluster,
// the system SHALL reject the deletion and return the list of associated clusters.

func TestProperty_HostDeletionConstraint(t *testing.T) {
	// **Feature: stx-agent, Property 6: Host Deletion Constraint**
	// **Validates: Requirements 3.6**

	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = dbtest.PropertyTestRuns(100, 10)
	parameters.Rng.Seed(42)

	properties := gopter.NewProperties(parameters)

	properties.Property("host deletion is rejected when associated with cluster", prop.ForAll(
		func(hostName string, ipAddress string, clusterName string) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			clusterRepo := cluster.NewRepository(db)
			svc := NewService(repo, clusterRepo, nil)
			ctx := context.Background()

			// Create a host
			// 创建一个主机
			host, err := svc.Create(ctx, &CreateHostRequest{
				Name:      hostName,
				IPAddress: ipAddress,
			})
			if err != nil {
				t.Logf("Failed to create host: %v", err)
				return false
			}

			// Create a cluster
			// 创建一个集群
			clusterObj := &cluster.Cluster{
				Name:           clusterName,
				DeploymentMode: cluster.DeploymentModeHybrid,
			}
			err = clusterRepo.Create(ctx, clusterObj)
			if err != nil {
				t.Logf("Failed to create cluster: %v", err)
				return false
			}

			// Add host as a node to the cluster
			// 将主机作为节点添加到集群
			node := &cluster.ClusterNode{
				ClusterID: clusterObj.ID,
				HostID:    host.ID,
				Role:      cluster.NodeRoleMaster,
			}
			err = clusterRepo.AddNode(ctx, node)
			if err != nil {
				t.Logf("Failed to add node: %v", err)
				return false
			}

			// Try to delete the host
			// 尝试删除主机
			err = svc.Delete(ctx, host.ID)

			// Should fail with ErrHostHasCluster
			// 应该返回 ErrHostHasCluster 错误
			if err != ErrHostHasCluster {
				t.Logf("Expected ErrHostHasCluster, got: %v", err)
				return false
			}

			// Verify host still exists
			// 验证主机仍然存在
			_, err = svc.Get(ctx, host.ID)
			if err != nil {
				t.Logf("Host should still exist after failed deletion")
				return false
			}

			return true
		},
		genServiceValidHostName(),
		genServiceValidIPv4(),
		gen.RegexMatch("[a-zA-Z][a-zA-Z0-9_-]{0,99}").SuchThat(func(s string) bool {
			return len(s) > 0 && len(s) <= 100
		}),
	))

	properties.Property("host deletion succeeds when not associated with any cluster", prop.ForAll(
		func(hostName string, ipAddress string) bool {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()

			repo := NewRepository(db)
			clusterRepo := cluster.NewRepository(db)
			svc := NewService(repo, clusterRepo, nil)
			ctx := context.Background()

			// Create a host
			// 创建一个主机
			host, err := svc.Create(ctx, &CreateHostRequest{
				Name:      hostName,
				IPAddress: ipAddress,
			})
			if err != nil {
				t.Logf("Failed to create host: %v", err)
				return false
			}

			// Delete the host (should succeed)
			// 删除主机（应该成功）
			err = svc.Delete(ctx, host.ID)
			if err != nil {
				t.Logf("Failed to delete host: %v", err)
				return false
			}

			// Verify host no longer exists
			// 验证主机不再存在
			_, err = svc.Get(ctx, host.ID)
			if err != ErrHostNotFound {
				t.Logf("Host should not exist after deletion")
				return false
			}

			return true
		},
		genServiceValidHostName(),
		genServiceValidIPv4(),
	))

	properties.TestingRun(t)
}

// TestGetAssociatedClusters tests the GetAssociatedClusters method
// TestGetAssociatedClusters 测试 GetAssociatedClusters 方法
func TestGetAssociatedClusters(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	clusterRepo := cluster.NewRepository(db)
	svc := NewService(repo, clusterRepo, nil)
	ctx := context.Background()

	// Create a host
	// 创建一个主机
	host, err := svc.Create(ctx, &CreateHostRequest{
		Name:      "test-host",
		IPAddress: "192.168.1.1",
	})
	if err != nil {
		t.Fatalf("Failed to create host: %v", err)
	}

	// Initially no clusters
	// 初始时没有集群
	clusters, err := svc.GetAssociatedClusters(ctx, host.ID)
	if err != nil {
		t.Fatalf("Failed to get associated clusters: %v", err)
	}
	if len(clusters) != 0 {
		t.Errorf("Expected 0 clusters, got %d", len(clusters))
	}

	// Create and associate a cluster
	// 创建并关联一个集群
	clusterObj := &cluster.Cluster{
		Name:           "test-cluster",
		DeploymentMode: cluster.DeploymentModeHybrid,
	}
	err = clusterRepo.Create(ctx, clusterObj)
	if err != nil {
		t.Fatalf("Failed to create cluster: %v", err)
	}

	node := &cluster.ClusterNode{
		ClusterID: clusterObj.ID,
		HostID:    host.ID,
		Role:      cluster.NodeRoleMaster,
	}
	err = clusterRepo.AddNode(ctx, node)
	if err != nil {
		t.Fatalf("Failed to add node: %v", err)
	}

	// Now should have one cluster
	// 现在应该有一个集群
	clusters, err = svc.GetAssociatedClusters(ctx, host.ID)
	if err != nil {
		t.Fatalf("Failed to get associated clusters: %v", err)
	}
	if len(clusters) != 1 {
		t.Errorf("Expected 1 cluster, got %d", len(clusters))
	}
	if clusters[0].Name != "test-cluster" {
		t.Errorf("Expected cluster name 'test-cluster', got '%s'", clusters[0].Name)
	}
}

// TestGetInstallCommand tests the GetInstallCommand method
// TestGetInstallCommand 测试 GetInstallCommand 方法
func TestGetInstallCommand(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	clusterRepo := cluster.NewRepository(db)
	svc := NewService(repo, clusterRepo, &ServiceConfig{
		ControlPlaneAddr: "control-plane.example.com:8000",
	})
	ctx := context.Background()

	// Create a host
	// 创建一个主机
	host, err := svc.Create(ctx, &CreateHostRequest{
		Name:      "test-host",
		IPAddress: "192.168.1.1",
	})
	if err != nil {
		t.Fatalf("Failed to create host: %v", err)
	}

	// Get install command
	// 获取安装命令
	cmd, err := svc.GetInstallCommand(ctx, host.ID)
	if err != nil {
		t.Fatalf("Failed to get install command: %v", err)
	}

	// Verify command contains the control plane address
	// 验证命令包含 Control Plane 地址
	expectedAddr := "control-plane.example.com:8000"
	if !containsString(cmd, expectedAddr) {
		t.Errorf("Install command should contain '%s', got: %s", expectedAddr, cmd)
	}

	// Verify command is a curl command with bash -s, default install-dir, and CLI host-id
	// 验证命令是 curl，并通过 bash -s 传入默认 install-dir 和 CLI host-id
	if !containsString(cmd, "curl") {
		t.Errorf("Install command should contain 'curl', got: %s", cmd)
	}
	if !containsString(cmd, "bash -s --") {
		t.Errorf("Install command should pipe to 'bash -s --', got: %s", cmd)
	}
	if !containsString(cmd, "--install-dir=$HOME/.stx/agent/") {
		t.Errorf("Install command should include default --install-dir=$HOME/.stx/agent/, got: %s", cmd)
	}
	expectedHostIDFlag := fmt.Sprintf("--host-id %d", host.ID)
	if !containsString(cmd, expectedHostIDFlag) {
		t.Errorf("Install command should include '%s', got: %s", expectedHostIDFlag, cmd)
	}
	if containsString(cmd, "?host_id=") {
		t.Errorf("Install command URL should not contain '?host_id=', got: %s", cmd)
	}
}

// containsString checks if a string contains a substring
// containsString 检查字符串是否包含子字符串
func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsSubstring(s, substr))
}

func containsSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// TestIsOnlineWithSince verifies Host.IsOnlineWithSince: when since is set, online requires
// last_heartbeat after since and within timeout.
func TestIsOnlineWithSince(t *testing.T) {
	timeout := 30 * time.Second
	now := time.Now()
	recent := now.Add(-5 * time.Second)        // within timeout
	old := now.Add(-60 * time.Second)          // outside timeout
	processStart := now.Add(-10 * time.Second) // e.g. platform started 10s ago

	// LastHeartbeat before processStart -> offline even if within timeout window from "now"
	hBefore := &Host{LastHeartbeat: ptrTime(processStart.Add(-1 * time.Second))}
	if hBefore.IsOnlineWithSince(timeout, processStart) {
		t.Error("expected offline when LastHeartbeat is before processStart")
	}

	// LastHeartbeat after processStart and within timeout -> online
	hAfter := &Host{LastHeartbeat: &recent}
	if !hAfter.IsOnlineWithSince(timeout, processStart) {
		t.Error("expected online when LastHeartbeat is after processStart and within timeout")
	}

	// LastHeartbeat after processStart but outside timeout -> offline
	hOld := &Host{LastHeartbeat: &old}
	if hOld.IsOnlineWithSince(timeout, processStart) {
		t.Error("expected offline when LastHeartbeat is outside timeout")
	}

	// Zero since: backward compat, only timeout matters
	if !hAfter.IsOnlineWithSince(timeout, time.Time{}) {
		t.Error("expected online with zero since when within timeout")
	}
	if hOld.IsOnlineWithSince(timeout, time.Time{}) {
		t.Error("expected offline with zero since when outside timeout")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// TestUpdateAgentStatusWithHostIDBinding tests host binding with hostID and IP auto-correction.
// TestUpdateAgentStatusWithHostIDBinding 测试通过 hostID 显式绑定及 IP 自动校正功能。
func TestUpdateAgentStatusWithHostIDBinding(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	ctx := context.Background()

	// 1. Create a host with 127.0.0.1
	// 1. 创建 IP 为 127.0.0.1 的主机
	createdHost, err := svc.Create(ctx, &CreateHostRequest{
		Name:      "你瞅啥！",
		IPAddress: "127.0.0.1",
		HostType:  HostTypeBareMetal,
	})
	if err != nil {
		t.Fatalf("Failed to create host: %v", err)
	}

	// 2. Register Agent with hostID and real detected outbound IP 10.0.0.211
	// 2. 使用 hostID 和真实探测出口 IP 10.0.0.211 注册 Agent
	updatedHost, err := svc.UpdateAgentStatus(ctx, createdHost.ID, "10.0.0.211", "agent-12345", "1.0.0", nil, "panda001", []string{"10.0.0.211"})
	if err != nil {
		t.Fatalf("UpdateAgentStatus failed: %v", err)
	}

	if updatedHost.ID != createdHost.ID {
		t.Errorf("Expected host ID %d, got %d", createdHost.ID, updatedHost.ID)
	}
	if updatedHost.AgentStatus != AgentStatusInstalled {
		t.Errorf("Expected status %s, got %s", AgentStatusInstalled, updatedHost.AgentStatus)
	}
	if updatedHost.IPAddress != "10.0.0.211" {
		t.Errorf("Expected IP to be auto-corrected to 10.0.0.211, got %s", updatedHost.IPAddress)
	}
}

// TestUpdateAgentStatusKeepsUserIPWhenPresentOnAgent tests that a correct user-entered IP is kept
// even when the Agent primary/outbound IP differs (multi-NIC).
// TestUpdateAgentStatusKeepsUserIPWhenPresentOnAgent 测试用户填写的正确 IP 即使与出口 IP 不同也会保留（多网卡）。
func TestUpdateAgentStatusKeepsUserIPWhenPresentOnAgent(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	ctx := context.Background()

	createdHost, err := svc.Create(ctx, &CreateHostRequest{
		Name:      "mac-multi-nic",
		IPAddress: "192.168.0.102",
		HostType:  HostTypeBareMetal,
	})
	if err != nil {
		t.Fatalf("Failed to create host: %v", err)
	}

	// Agent outbound is Docker bridge, but LAN IP is still on the machine.
	// Agent 出口是 Docker 网桥，但局域网 IP 仍在本机地址集合中。
	updatedHost, err := svc.UpdateAgentStatus(
		ctx,
		createdHost.ID,
		"172.18.196.113",
		"agent-keep-user-ip",
		"1.0.0",
		nil,
		"macdeMacBook-Pro.local",
		[]string{"172.18.196.113", "192.168.0.102"},
	)
	if err != nil {
		t.Fatalf("UpdateAgentStatus failed: %v", err)
	}
	if updatedHost.ID != createdHost.ID {
		t.Fatalf("Expected host ID %d, got %d", createdHost.ID, updatedHost.ID)
	}
	if updatedHost.IPAddress != "192.168.0.102" {
		t.Fatalf("Expected user IP 192.168.0.102 to be kept, got %s", updatedHost.IPAddress)
	}
}

// TestUpdateAgentStatusCorrectsWrongUserIPWhenAbsentOnAgent tests correcting a wrong user IP
// when it is not present in the Agent local address set.
// TestUpdateAgentStatusCorrectsWrongUserIPWhenAbsentOnAgent 测试用户 IP 不在本机地址集合时校正为出口 IP。
func TestUpdateAgentStatusCorrectsWrongUserIPWhenAbsentOnAgent(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	ctx := context.Background()

	createdHost, err := svc.Create(ctx, &CreateHostRequest{
		Name:      "mac-wrong-ip",
		IPAddress: "10.0.0.1",
		HostType:  HostTypeBareMetal,
	})
	if err != nil {
		t.Fatalf("Failed to create host: %v", err)
	}

	updatedHost, err := svc.UpdateAgentStatus(
		ctx,
		createdHost.ID,
		"192.168.0.102",
		"agent-fix-user-ip",
		"1.0.0",
		nil,
		"macdeMacBook-Pro.local",
		[]string{"192.168.0.102", "172.18.196.113"},
	)
	if err != nil {
		t.Fatalf("UpdateAgentStatus failed: %v", err)
	}
	if updatedHost.IPAddress != "192.168.0.102" {
		t.Fatalf("Expected corrected IP 192.168.0.102, got %s", updatedHost.IPAddress)
	}
}

// TestUpdateAgentStatusWithHostnameFallback tests host binding via hostname when uninstalled.
// TestUpdateAgentStatusWithHostnameFallback 测试未安装状态下通过主机名匹配的兜底机制。
func TestUpdateAgentStatusWithHostnameFallback(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	ctx := context.Background()

	// 1. Create a host with mismatched IP but matching name
	// 1. 创建 IP 不匹配但名称匹配的主机
	createdHost, err := svc.Create(ctx, &CreateHostRequest{
		Name:      "panda001",
		IPAddress: "127.0.0.1",
		HostType:  HostTypeBareMetal,
	})
	if err != nil {
		t.Fatalf("Failed to create host: %v", err)
	}

	// 2. Register Agent with hostID=0 and reported hostname panda001
	// 2. 使用 hostID=0 和上报的主机名 panda001 注册 Agent
	updatedHost, err := svc.UpdateAgentStatus(ctx, 0, "10.0.0.211", "agent-67890", "1.0.0", nil, "panda001", []string{"10.0.0.211"})
	if err != nil {
		t.Fatalf("UpdateAgentStatus failed: %v", err)
	}

	if updatedHost.ID != createdHost.ID {
		t.Errorf("Expected host ID %d, got %d", createdHost.ID, updatedHost.ID)
	}
	if updatedHost.AgentStatus != AgentStatusInstalled {
		t.Errorf("Expected status %s, got %s", AgentStatusInstalled, updatedHost.AgentStatus)
	}
	if updatedHost.IPAddress != "10.0.0.211" {
		t.Errorf("Expected loopback host IP corrected to 10.0.0.211, got %s", updatedHost.IPAddress)
	}
}

// TestDeleteRunsOnHostDeletedHook 删除成功后才调用清理钩子；主机仍关联集群被拒绝时不调用。
// TestDeleteRunsOnHostDeletedHook calls the cleanup hook only after a successful delete, not when the host is still
// associated with a cluster.
func TestDeleteRunsOnHostDeletedHook(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	clusterRepo := cluster.NewRepository(db)
	svc := NewService(NewRepository(db), clusterRepo, nil)
	ctx := context.Background()
	var deletedHosts []uint
	svc.SetOnHostDeleted(func(_ context.Context, hostID uint) { deletedHosts = append(deletedHosts, hostID) })

	busy, err := svc.Create(ctx, &CreateHostRequest{Name: "busy", IPAddress: "10.0.0.1"})
	if err != nil {
		t.Fatalf("create busy host: %v", err)
	}
	clusterObj := &cluster.Cluster{Name: "c1", DeploymentMode: cluster.DeploymentModeHybrid}
	if err := clusterRepo.Create(ctx, clusterObj); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if err := clusterRepo.AddNode(ctx, &cluster.ClusterNode{ClusterID: clusterObj.ID, HostID: busy.ID, Role: cluster.NodeRoleMaster}); err != nil {
		t.Fatalf("add node: %v", err)
	}
	if err := svc.Delete(ctx, busy.ID); err != ErrHostHasCluster {
		t.Fatalf("expected ErrHostHasCluster, got %v", err)
	}
	if len(deletedHosts) != 0 {
		t.Fatalf("hook must not run when deletion is rejected: %v", deletedHosts)
	}

	idle, err := svc.Create(ctx, &CreateHostRequest{Name: "idle", IPAddress: "10.0.0.2"})
	if err != nil {
		t.Fatalf("create idle host: %v", err)
	}
	if err := svc.Delete(ctx, idle.ID); err != nil {
		t.Fatalf("delete idle host: %v", err)
	}
	if len(deletedHosts) != 1 || deletedHosts[0] != idle.ID {
		t.Fatalf("hook must run once with the deleted host id, got %v", deletedHosts)
	}
}

func TestUpdateHeartbeatPersistsTimezone(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()
	host, err := svc.Create(ctx, &CreateHostRequest{Name: "tz-host", IPAddress: "10.0.0.9"})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}
	if _, err := svc.UpdateAgentStatus(ctx, host.ID, "10.0.0.9", "agent-tz", "1.0.0", nil, "", nil); err != nil {
		t.Fatalf("register agent: %v", err)
	}
	if err := svc.UpdateHeartbeatWithTimezone(ctx, "agent-tz", 1, 2, 3, "Asia/Shanghai"); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	got, err := svc.Get(ctx, host.ID)
	if err != nil {
		t.Fatalf("get host: %v", err)
	}
	if got.Timezone != "Asia/Shanghai" {
		t.Fatalf("timezone = %q, want Asia/Shanghai", got.Timezone)
	}
	info, err := svc.GetHostByID(ctx, host.ID)
	if err != nil {
		t.Fatalf("GetHostByID: %v", err)
	}
	if info.Timezone != "Asia/Shanghai" {
		t.Fatalf("HostInfo.Timezone = %q", info.Timezone)
	}
}

// TestDeleteRejectsHostWithRunningNode 主机上仍有运行中节点时拒绝删除并提示先停止。
// TestDeleteRejectsHostWithRunningNode rejects host deletion when a cluster node is still running.
func TestDeleteRejectsHostWithRunningNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	clusterRepo := cluster.NewRepository(db)
	svc := NewService(NewRepository(db), clusterRepo, nil)
	ctx := context.Background()

	host, err := svc.Create(ctx, &CreateHostRequest{Name: "running-host", IPAddress: "10.0.0.9"})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}
	clusterObj := &cluster.Cluster{Name: "running-c", DeploymentMode: cluster.DeploymentModeHybrid, Status: cluster.ClusterStatusRunning}
	if err := clusterRepo.Create(ctx, clusterObj); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if err := clusterRepo.AddNode(ctx, &cluster.ClusterNode{
		ClusterID: clusterObj.ID, HostID: host.ID, Role: cluster.NodeRoleMasterWorker,
		InstallDir: "/opt/st", HazelcastPort: 5801, Status: cluster.NodeStatusRunning, ProcessPID: 99,
	}); err != nil {
		t.Fatalf("add running node: %v", err)
	}
	if err := svc.Delete(ctx, host.ID); err != ErrHostHasRunningNode {
		t.Fatalf("expected ErrHostHasRunningNode, got %v", err)
	}
}

// TestUpdateK8sHostPreservesCACertWhenEmpty 验证 K8s 主机更新时传入空 CA 证书不会清空原值，
// 仅在显式提供非空证书时覆盖。
// TestUpdateK8sHostPreservesCACertWhenEmpty verifies updating a K8s host with an empty CA cert
// preserves the existing value and only overwrites when non-empty.
func TestUpdateK8sHostPreservesCACertWhenEmpty(t *testing.T) {
	secretbox.SetSecret("test-secret-k8s-ca-preserve")
	t.Cleanup(func() { secretbox.SetSecret("") })

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	origCA := "-----BEGIN CERTIFICATE-----\nORIG\n-----END CERTIFICATE-----"
	created, err := svc.Create(ctx, &CreateHostRequest{
		Name:        "k8s-ca-preserve",
		HostType:    HostTypeKubernetes,
		K8sAPIURL:   "https://10.0.0.10:6443",
		K8sAuthMode: "token",
		K8sToken:    "secret-token",
		K8sCACert:   origCA,
	})
	if err != nil {
		t.Fatalf("create k8s host: %v", err)
	}

	empty := "   "
	updated, err := svc.Update(ctx, created.ID, &UpdateHostRequest{K8sCACert: &empty})
	if err != nil {
		t.Fatalf("update with empty ca cert: %v", err)
	}
	if updated.K8sCACert != origCA {
		t.Fatalf("empty ca cert must preserve original, got %q", updated.K8sCACert)
	}

	newCA := "-----BEGIN CERTIFICATE-----\nNEW\n-----END CERTIFICATE-----"
	updated, err = svc.Update(ctx, created.ID, &UpdateHostRequest{K8sCACert: &newCA})
	if err != nil {
		t.Fatalf("update with new ca cert: %v", err)
	}
	if updated.K8sCACert != newCA {
		t.Fatalf("expected new ca cert %q, got %q", newCA, updated.K8sCACert)
	}
}

func sampleTestKubeconfig(server string) string {
	return `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: ` + server + `
    insecure-skip-tls-verify: true
  name: test
contexts:
- context:
    cluster: test
    user: test
  name: test
current-context: test
users:
- name: test
  user:
    token: test-token
`
}

// TestValidateK8sHostAuthModes 覆盖 kubeconfig/token 两种互斥认证模式的正反例：
// kubeconfig 自动解析 API URL、拒收损坏 YAML，token 要求 URL+token，in_cluster 与未知模式均报错。
// TestValidateK8sHostAuthModes covers positive and negative cases of the two exclusive auth modes:
// kubeconfig auto-extracts the API URL and rejects broken YAML, token requires URL+token,
// and in_cluster as well as unknown modes are rejected.
func TestValidateK8sHostAuthModes(t *testing.T) {
	secretbox.SetSecret("test-secret-k8s-auth-modes")
	t.Cleanup(func() { secretbox.SetSecret("") })

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	seq := 0
	create := func(req *CreateHostRequest) (*Host, error) {
		seq++
		req.Name = fmt.Sprintf("k8s-auth-%d", seq)
		return svc.Create(ctx, req)
	}

	// in_cluster 已下线：必须拒绝并归类为 ErrK8sAuthModeInvalid（HTTP 400）。
	// in_cluster is removed: must fail with ErrK8sAuthModeInvalid (HTTP 400).
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "in_cluster"}); !errors.Is(err, ErrK8sAuthModeInvalid) {
		t.Fatalf("in_cluster must be rejected with ErrK8sAuthModeInvalid, got: %v", err)
	}

	// kubeconfig：无需单独填 API URL，自动从 kubeconfig 解析 server 地址。
	// kubeconfig: no separate API URL required; server URL is extracted from kubeconfig.
	createdKC, err := create(&CreateHostRequest{
		HostType:      HostTypeKubernetes,
		K8sAuthMode:   "kubeconfig",
		K8sKubeconfig: sampleTestKubeconfig("https://10.0.0.12:6443/"),
	})
	if err != nil {
		t.Fatalf("kubeconfig mode without explicit api url should pass: %v", err)
	}
	if createdKC.K8sAPIURL != "https://10.0.0.12:6443" {
		t.Fatalf("expected auto-extracted k8s_api_url %q, got %q", "https://10.0.0.12:6443", createdKC.K8sAPIURL)
	}
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "kubeconfig", K8sKubeconfig: "not: [valid"}); !errors.Is(err, ErrK8sKubeconfigInvalid) {
		t.Fatalf("broken kubeconfig must fail with ErrK8sKubeconfigInvalid, got: %v", err)
	}
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "kubeconfig", K8sAPIURL: "https://10.0.0.13:6443", K8sToken: "bare-token"}); !errors.Is(err, ErrK8sCredentialsRequired) {
		t.Fatalf("kubeconfig mode with only token must fail with ErrK8sCredentialsRequired, got: %v", err)
	}
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "kubeconfig"}); !errors.Is(err, ErrK8sCredentialsRequired) {
		t.Fatalf("kubeconfig mode without kubeconfig must fail with ErrK8sCredentialsRequired, got: %v", err)
	}

	// token：URL+token 缺一不可。
	// token: both the URL and the token are mandatory.
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "token", K8sAPIURL: "https://10.0.0.15:6443", K8sToken: "tok"}); err != nil {
		t.Fatalf("token mode with url+token should pass: %v", err)
	}
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "token", K8sAPIURL: "https://10.0.0.16:6443"}); !errors.Is(err, ErrK8sCredentialsRequired) {
		t.Fatalf("token mode without token must fail with ErrK8sCredentialsRequired, got: %v", err)
	}
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "token", K8sToken: "tok"}); !errors.Is(err, ErrK8sAPIURLInvalid) {
		t.Fatalf("token mode without url must fail with ErrK8sAPIURLInvalid, got: %v", err)
	}

	// 未知模式必须明确报错。
	// Unknown modes must raise ErrK8sAuthModeInvalid.
	if _, err := create(&CreateHostRequest{HostType: HostTypeKubernetes, K8sAuthMode: "bogus", K8sAPIURL: "https://10.0.0.17:6443", K8sToken: "tok"}); !errors.Is(err, ErrK8sAuthModeInvalid) {
		t.Fatalf("unknown auth mode must fail with ErrK8sAuthModeInvalid, got: %v", err)
	}
}

// TestUpdateK8sHostAuthModeSwitchValidation 验证切换 auth_mode 时若新模式所需凭据缺失则拒绝保存，
// 更新 kubeconfig 时同步刷新解析出的 API URL，且拒绝切到已下线的 in_cluster。
// TestUpdateK8sHostAuthModeSwitchValidation verifies mode switching requires the new mode's
// credentials, updating kubeconfig refreshes the extracted API URL, and in_cluster is rejected.
func TestUpdateK8sHostAuthModeSwitchValidation(t *testing.T) {
	secretbox.SetSecret("test-secret-k8s-auth-switch")
	t.Cleanup(func() { secretbox.SetSecret("") })

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	created, err := svc.Create(ctx, &CreateHostRequest{
		Name:          "k8s-auth-switch",
		HostType:      HostTypeKubernetes,
		K8sAuthMode:   "kubeconfig",
		K8sKubeconfig: sampleTestKubeconfig("https://10.0.0.20:6443"),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// 更新新的 kubeconfig 时自动刷新提取出的 K8sAPIURL。
	// Updating kubeconfig automatically refreshes the extracted K8sAPIURL.
	updatedKC := sampleTestKubeconfig("https://10.0.0.21:6443")
	refreshed, err := svc.Update(ctx, created.ID, &UpdateHostRequest{K8sKubeconfig: &updatedKC})
	if err != nil {
		t.Fatalf("update kubeconfig: %v", err)
	}
	if refreshed.K8sAPIURL != "https://10.0.0.21:6443" {
		t.Fatalf("expected refreshed api url https://10.0.0.21:6443, got %q", refreshed.K8sAPIURL)
	}

	// 切到 token 模式但不给 token：库中无 token，必须报错。
	// Switching to token mode without providing a token must fail since none is stored.
	tokenMode := "token"
	if _, err := svc.Update(ctx, created.ID, &UpdateHostRequest{K8sAuthMode: &tokenMode}); !errors.Is(err, ErrK8sCredentialsRequired) {
		t.Fatalf("switching to token mode without a token must fail, got: %v", err)
	}

	// 同时传入 token 则可以切换。
	// Providing the token alongside the switch succeeds.
	tok := "new-token"
	if _, err := svc.Update(ctx, created.ID, &UpdateHostRequest{K8sAuthMode: &tokenMode, K8sToken: &tok}); err != nil {
		t.Fatalf("switching to token mode with token should pass: %v", err)
	}

	// 切到已下线的 in_cluster 必须拒绝。
	// Switching to removed in_cluster must be rejected.
	inCluster := "in_cluster"
	if _, err := svc.Update(ctx, created.ID, &UpdateHostRequest{K8sAuthMode: &inCluster}); !errors.Is(err, ErrK8sAuthModeInvalid) {
		t.Fatalf("switching to in_cluster must fail with ErrK8sAuthModeInvalid, got: %v", err)
	}
}

func TestUpdateK8sHostAuthModeSwitchClearsStaleCredentials(t *testing.T) {
	secretbox.SetSecret("test-secret-k8s-stale-creds")
	t.Cleanup(func() { secretbox.SetSecret("") })

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	origCA := "-----BEGIN CERTIFICATE-----\nCA-1\n-----END CERTIFICATE-----"
	host, err := svc.Create(ctx, &CreateHostRequest{
		Name:               "k8s-stale-creds",
		HostType:           HostTypeKubernetes,
		K8sAPIURL:          "https://10.0.0.40:6443",
		K8sAuthMode:        "token",
		K8sToken:           "tok-1",
		K8sCACert:          origCA,
		K8sInsecureSkipTLS: false,
	})
	if err != nil {
		t.Fatalf("create token host: %v", err)
	}

	kcMode := "kubeconfig"
	kc := sampleTestKubeconfig("https://10.0.0.41:6443")
	switchedToKC, err := svc.Update(ctx, host.ID, &UpdateHostRequest{
		K8sAuthMode:   &kcMode,
		K8sKubeconfig: &kc,
	})
	if err != nil {
		t.Fatalf("switch token -> kubeconfig: %v", err)
	}
	if switchedToKC.K8sToken != "" || switchedToKC.K8sCACert != "" || switchedToKC.K8sInsecureSkipTLS {
		t.Fatalf("token -> kubeconfig must clear stale token/ca/skip_tls: token=%q ca=%q skip=%v",
			switchedToKC.K8sToken, switchedToKC.K8sCACert, switchedToKC.K8sInsecureSkipTLS)
	}

	tokenMode := "token"
	if _, err := svc.Update(ctx, host.ID, &UpdateHostRequest{K8sAuthMode: &tokenMode}); !errors.Is(err, ErrK8sCredentialsRequired) {
		t.Fatalf("expected ErrK8sCredentialsRequired after old token was cleared, got %v", err)
	}

	newTok := "tok-2"
	newCA := "-----BEGIN CERTIFICATE-----\nCA-2\n-----END CERTIFICATE-----"
	switchedToTok, err := svc.Update(ctx, host.ID, &UpdateHostRequest{
		K8sAuthMode: &tokenMode,
		K8sToken:    &newTok,
		K8sCACert:   &newCA,
	})
	if err != nil {
		t.Fatalf("switch kubeconfig -> token: %v", err)
	}
	if switchedToTok.K8sKubeconfig != "" {
		t.Fatalf("kubeconfig -> token must clear stale kubeconfig, got %q", switchedToTok.K8sKubeconfig)
	}
	if switchedToTok.K8sCACert != newCA || switchedToTok.K8sInsecureSkipTLS {
		t.Fatalf("unexpected token tls state: ca=%q skip=%v", switchedToTok.K8sCACert, switchedToTok.K8sInsecureSkipTLS)
	}

	skipTrue := true
	extraCA := "-----BEGIN CERTIFICATE-----\nEXTRA\n-----END CERTIFICATE-----"
	insecure, err := svc.Update(ctx, host.ID, &UpdateHostRequest{
		K8sInsecureSkipTLS: &skipTrue,
		K8sCACert:          &extraCA,
	})
	if err != nil {
		t.Fatalf("toggle skip_tls false -> true: %v", err)
	}
	if !insecure.K8sInsecureSkipTLS || insecure.K8sCACert != "" {
		t.Fatalf("skip_tls=true must clear CA cert: skip=%v ca=%q", insecure.K8sInsecureSkipTLS, insecure.K8sCACert)
	}

	skipFalse := false
	restored, err := svc.Update(ctx, host.ID, &UpdateHostRequest{
		K8sInsecureSkipTLS: &skipFalse,
		K8sCACert:          &origCA,
	})
	if err != nil {
		t.Fatalf("toggle skip_tls true -> false: %v", err)
	}
	if restored.K8sInsecureSkipTLS || restored.K8sCACert != origCA {
		t.Fatalf("skip_tls=false must store new CA cert: skip=%v ca=%q", restored.K8sInsecureSkipTLS, restored.K8sCACert)
	}

	if _, err := svc.Update(ctx, host.ID, &UpdateHostRequest{K8sInsecureSkipTLS: &skipTrue}); err != nil {
		t.Fatalf("enable skip_tls before switch: %v", err)
	}
	switchedAgain, err := svc.Update(ctx, host.ID, &UpdateHostRequest{
		K8sAuthMode:   &kcMode,
		K8sKubeconfig: &kc,
	})
	if err != nil {
		t.Fatalf("switch token(insecure) -> kubeconfig: %v", err)
	}
	if switchedAgain.K8sInsecureSkipTLS || switchedAgain.K8sToken != "" || switchedAgain.K8sCACert != "" {
		t.Fatalf("token(insecure) -> kubeconfig must reset skip_tls and clear token/ca: %+v", switchedAgain)
	}
}

// TestK8sHostAccessModeContextOverrideAndExpiry 验证：
// 1) k8s_access_mode 默认为 in_cluster、支持 external 并拒绝 apiserver_proxy 及非法枚举；
// 2) kubeconfig 模式支持按 k8s_context 切换上下文与 k8s_api_url 地址覆写并写入规范化 YAML；
// 3) Token/Kubeconfig 到期时间自动提取到 k8s_credential_expires_at 并在 HostInfo 中返回。
// TestK8sHostAccessModeContextOverrideAndExpiry verifies access mode defaults/validation,
// kubeconfig context selection + API server URL override, and credential expiry extraction in HostInfo.
func TestK8sHostAccessModeContextOverrideAndExpiry(t *testing.T) {
	secretbox.SetSecret("test-secret-k8s-access-mode")
	t.Cleanup(func() { secretbox.SetSecret("") })

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	for _, badMode := range []string{"tunnel", "apiserver_proxy"} {
		if _, err := svc.Create(ctx, &CreateHostRequest{
			Name:          "k8s-bad-" + badMode,
			HostType:      HostTypeKubernetes,
			K8sAuthMode:   "token",
			K8sAccessMode: badMode,
			K8sAPIURL:     "https://10.0.0.10:6443",
			K8sToken:      "tok",
		}); !errors.Is(err, ErrK8sAccessModeInvalid) {
			t.Fatalf("mode %q: expected ErrK8sAccessModeInvalid, got %v", badMode, err)
		}
	}

	multiKC := `apiVersion: v1
kind: Config
clusters:
- name: c-dev
  cluster:
    server: https://127.0.0.1:6443
    insecure-skip-tls-verify: true
- name: c-prod
  cluster:
    server: https://10.0.0.30:6443
    insecure-skip-tls-verify: true
contexts:
- name: dev
  context:
    cluster: c-dev
    user: u-dev
- name: prod
  context:
    cluster: c-prod
    user: u-prod
current-context: dev
users:
- name: u-dev
  user:
    token: dev-tok
- name: u-prod
  user:
    token: eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJzeXN0ZW06c2VydmljZWFjY291bnQ6c2VhdHVubmVsOnN0eC1tYW5hZ2VyIiwiZXhwIjoxODkzNDU2MDAwfQ.sig
`
	created, err := svc.Create(ctx, &CreateHostRequest{
		Name:          "k8s-ctx-override",
		HostType:      HostTypeKubernetes,
		K8sAuthMode:   "kubeconfig",
		K8sAccessMode: "external",
		K8sContext:    "prod",
		K8sAPIURL:     "https://192.168.10.20:6443/",
		K8sKubeconfig: multiKC,
	})
	if err != nil {
		t.Fatalf("create k8s host with context + server override: %v", err)
	}
	if created.K8sAccessMode != "external" || created.K8sAPIURL != "https://192.168.10.20:6443" {
		t.Fatalf("unexpected access/api fields: access=%q url=%q", created.K8sAccessMode, created.K8sAPIURL)
	}
	if created.K8sCredentialExpiresAt == nil || created.K8sCredentialExpiresAt.Unix() != 1893456000 {
		t.Fatalf("expected credential expiry unix 1893456000, got %v", created.K8sCredentialExpiresAt)
	}
	created.K8sPermissionMode = "minimal"
	info := created.ToHostInfo(DefaultHeartbeatTimeout, svc.GetProcessStartedAt())
	if info.K8sAccessMode != "external" || info.K8sPermissionMode != "minimal" || info.K8sCredentialExpiresAt == nil {
		t.Fatalf("HostInfo missing K8s metadata: %+v", info)
	}

	inClusterMode := "in_cluster"
	updated, err := svc.Update(ctx, created.ID, &UpdateHostRequest{K8sAccessMode: &inClusterMode})
	if err != nil {
		t.Fatalf("update access mode: %v", err)
	}
	if updated.K8sAccessMode != "in_cluster" {
		t.Fatalf("updated K8sAccessMode=%q, want in_cluster", updated.K8sAccessMode)
	}
}

func TestUpdateK8sVersionAfterProbe_PersistsLongVersionAndLogsFailure(t *testing.T) {
	secretbox.SetSecret("test-secret-k8s-version")
	t.Cleanup(func() { secretbox.SetSecret("") })
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	svc := NewService(repo, cluster.NewRepository(db), nil)
	ctx := context.Background()

	created, err := svc.Create(ctx, &CreateHostRequest{
		Name:         "k8s-long-version-host",
		HostType:     HostTypeKubernetes,
		K8sAuthMode:  "token",
		K8sAPIURL:    "https://10.0.0.99:6443",
		K8sNamespace: "default",
		K8sToken:     "tok",
	})
	if err != nil {
		t.Fatalf("create k8s host: %v", err)
	}

	longVersion := "v1.31.4-eks-a1b2c3d-build.20261226"
	expiry := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	svc.updateK8sVersionAfterProbe(ctx, created.ID, longVersion, "minimal", &expiry)

	stored, err := svc.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get persisted host: %v", err)
	}
	if stored.K8sVersion != longVersion || stored.Status != HostStatusConnected || stored.K8sPermissionMode != "minimal" {
		t.Fatalf("unexpected persisted host metadata: version=%q status=%q mode=%q", stored.K8sVersion, stored.Status, stored.K8sPermissionMode)
	}

	logPath := filepath.Join(t.TempDir(), "host-warn.log")
	if err := logger.InitWithOptions(logger.Options{
		Level:    "warn",
		Format:   "json",
		Output:   "file",
		FilePath: logPath,
	}); err != nil {
		t.Fatalf("init test logger: %v", err)
	}
	t.Cleanup(func() {
		_ = logger.InitWithOptions(logger.Options{Level: "info", Format: "console", Output: "stdout"})
	})

	svc.updateK8sVersionAfterProbe(ctx, 999999, longVersion, "minimal", nil)
	_ = logger.Sync()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(raw), "update k8s probe metadata for host 999999 failed") {
		t.Fatalf("expected warning log for failed probe update, got: %s", string(raw))
	}
}
