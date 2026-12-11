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
	"testing"
	"time"
)

type stxJavaProxyAgentSender struct {
	lastAgentID        string
	lastCommand        string
	lastParams         map[string]string
	response           string
	responses          []string
	responsesByCommand map[string]string
	success            bool
	successes          []bool
	err                error
}

func (m *stxJavaProxyAgentSender) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	m.lastAgentID = agentID
	m.lastCommand = commandType
	m.lastParams = map[string]string{}
	for k, v := range params {
		m.lastParams[k] = v
	}
	if len(m.responsesByCommand) > 0 {
		response, ok := m.responsesByCommand[commandType]
		if !ok {
			response = ""
		}
		success := m.success
		if len(m.successes) > 0 {
			success = m.successes[0]
			m.successes = m.successes[1:]
		}
		return success, response, m.err
	}
	if len(m.responses) > 0 {
		response := m.responses[0]
		m.responses = m.responses[1:]
		success := m.success
		if len(m.successes) > 0 {
			success = m.successes[0]
			m.successes = m.successes[1:]
		}
		return success, response, m.err
	}
	return m.success, m.response, m.err
}

func TestGetSTXJavaProxyStatusUsesOnlineMasterNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	service := NewService(repo, hostProvider, nil)
	lastHeartbeat := time.Now()
	hostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "master-1",
		IPAddress:     "10.0.0.1",
		AgentID:       "agent-master-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
	})

	agentSender := &stxJavaProxyAgentSender{
		success:  true,
		response: `{"service":"stx_java_proxy","managed":true,"running":true,"healthy":true,"endpoint":"http://127.0.0.1:18080","port":18080,"pid":4567,"log_path":"/opt/seatunnel/.stx/stx-java-proxy/service.log","message":"ok"}`,
	}
	service.SetAgentCommandSender(agentSender)

	clusterInfo, err := service.Create(context.Background(), &CreateClusterRequest{
		Name:           "cluster-a",
		Version:        "2.3.13",
		InstallDir:     "/opt/seatunnel",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     1,
		Role:       NodeRoleMasterWorker,
		InstallDir: "/opt/seatunnel",
	}); err != nil {
		t.Fatalf("add node: %v", err)
	}

	status, err := service.GetSTXJavaProxyStatus(context.Background(), clusterInfo.ID)
	if err != nil {
		t.Fatalf("GetSTXJavaProxyStatus returned error: %v", err)
	}
	if !status.Healthy || !status.Running {
		t.Fatalf("expected running healthy status, got %#v", status)
	}
	if status.Endpoint != "http://10.0.0.1:18080" {
		t.Fatalf("expected loopback endpoint rewritten to host IP, got %q", status.Endpoint)
	}
	if agentSender.lastCommand != "status" {
		t.Fatalf("expected status command, got %s", agentSender.lastCommand)
	}
	if agentSender.lastParams["service"] != "stx_java_proxy" {
		t.Fatalf("expected service param stx_java_proxy, got %#v", agentSender.lastParams)
	}
}

func TestStartSTXJavaProxyPropagatesAgentFailure(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	service := NewService(repo, hostProvider, nil)
	lastHeartbeat := time.Now()
	hostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "master-1",
		IPAddress:     "10.0.0.1",
		AgentID:       "agent-master-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
	})
	service.SetAgentCommandSender(&stxJavaProxyAgentSender{
		success:  false,
		response: `{"service":"stx_java_proxy","managed":true,"running":false,"healthy":false,"message":"start failed"}`,
	})

	clusterInfo, err := service.Create(context.Background(), &CreateClusterRequest{
		Name:           "cluster-a",
		Version:        "2.3.13",
		InstallDir:     "/opt/seatunnel",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     1,
		Role:       NodeRoleMasterWorker,
		InstallDir: "/opt/seatunnel",
	}); err != nil {
		t.Fatalf("add node: %v", err)
	}

	status, err := service.StartSTXJavaProxy(context.Background(), clusterInfo.ID)
	if err == nil {
		t.Fatal("expected error from failed start command")
	}
	if status == nil || status.Message != "start failed" {
		t.Fatalf("expected decoded failure status, got %#v", status)
	}
}

func TestGetSTXJavaProxyServiceLogUsesReportedLogPath(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	service := NewService(repo, hostProvider, nil)
	lastHeartbeat := time.Now()
	hostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "master-1",
		IPAddress:     "10.0.0.1",
		AgentID:       "agent-master-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
	})

	agentSender := &stxJavaProxyAgentSender{
		success: true,
		responsesByCommand: map[string]string{
			"status":   `{"service":"stx_java_proxy","managed":true,"running":true,"healthy":true,"endpoint":"http://127.0.0.1:18080","port":18080,"pid":4567,"log_path":"/opt/seatunnel/.stx/stx-java-proxy/service.log","message":"ok"}`,
			"get_logs": "line-1\nline-2",
		},
	}
	service.SetAgentCommandSender(agentSender)

	clusterInfo, err := service.Create(context.Background(), &CreateClusterRequest{
		Name:           "cluster-a",
		Version:        "2.3.13",
		InstallDir:     "/opt/seatunnel",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     1,
		Role:       NodeRoleMasterWorker,
		InstallDir: "/opt/seatunnel",
	}); err != nil {
		t.Fatalf("add node: %v", err)
	}

	result, err := service.GetSTXJavaProxyServiceLog(context.Background(), clusterInfo.ID, 120)
	if err != nil {
		t.Fatalf("GetSTXJavaProxyServiceLog returned error: %v", err)
	}
	if result.LogPath != "/opt/seatunnel/.stx/stx-java-proxy/service.log" {
		t.Fatalf("unexpected log path: %#v", result)
	}
	if result.Logs != "line-1\nline-2" {
		t.Fatalf("unexpected log payload: %#v", result)
	}
	if agentSender.lastCommand != "get_logs" {
		t.Fatalf("expected get_logs command, got %s", agentSender.lastCommand)
	}
	if agentSender.lastParams["log_file"] != result.LogPath {
		t.Fatalf("expected get_logs to target reported log path, got %#v", agentSender.lastParams)
	}
}

// TestDeleteStopsSTXJavaProxy 验证删除集群时会额外下发带 service=stx_java_proxy 的 stop。
// TestDeleteStopsSTXJavaProxy verifies cluster delete also sends stop with service=stx_java_proxy.
func TestDeleteStopsSTXJavaProxy(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	service := NewService(repo, hostProvider, nil)
	lastHeartbeat := time.Now()
	hostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "master-1",
		IPAddress:     "10.0.0.1",
		AgentID:       "agent-master-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
	})
	hostProvider.AddHost(&HostInfo{
		ID:            2,
		Name:          "worker-1",
		IPAddress:     "10.0.0.2",
		AgentID:       "agent-worker-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
	})

	agentSender := &mockOperationAgentSender{}
	service.SetAgentCommandSender(agentSender)

	clusterInfo, err := service.Create(context.Background(), &CreateClusterRequest{
		Name:           "cluster-delete-proxy",
		Version:        "2.3.13",
		InstallDir:     "/opt/seatunnel",
		DeploymentMode: DeploymentModeSeparated,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     1,
		Role:       NodeRoleMaster,
		InstallDir: "/opt/seatunnel",
	}); err != nil {
		t.Fatalf("add master node: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     2,
		Role:       NodeRoleWorker,
		InstallDir: "/opt/seatunnel",
	}); err != nil {
		t.Fatalf("add worker node: %v", err)
	}
	if err := service.Delete(context.Background(), clusterInfo.ID, false); err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}

	var seatunnelStops, proxyStops, removeDirCalls int
	for _, cmd := range agentSender.commands {
		if cmd.commandType == "remove_install_dir" {
			removeDirCalls++
			continue
		}
		if cmd.commandType != string(OperationStop) {
			continue
		}
		if cmd.params["service"] == "stx_java_proxy" {
			proxyStops++
			if cmd.agentID != "agent-master-1" {
				t.Fatalf("expected stx-java-proxy stop on master agent, got agent_id=%s params=%#v", cmd.agentID, cmd.params)
			}
			if cmd.params["install_dir"] != "/opt/seatunnel" {
				t.Fatalf("expected install_dir=/opt/seatunnel on proxy stop, got %#v", cmd.params)
			}
			continue
		}
		seatunnelStops++
	}
	if seatunnelStops != 0 {
		t.Fatalf("expected 0 SeaTunnel stop commands on unbind (force=false), got %d (commands=%#v)", seatunnelStops, agentSender.commands)
	}
	if removeDirCalls != 0 {
		t.Fatalf("expected 0 remove_install_dir commands on unbind (force=false), got %d", removeDirCalls)
	}
	if proxyStops != 1 {
		t.Fatalf("expected 1 stx-java-proxy stop command, got %d (commands=%#v)", proxyStops, agentSender.commands)
	}

	agentSender.commands = nil
	forceCluster, err := service.Create(context.Background(), &CreateClusterRequest{
		Name:           "force-delete-proxy-test",
		DeploymentMode: DeploymentModeSeparated,
		Version:        "2.3.12",
		InstallDir:     "/opt/seatunnel-force",
	})
	if err != nil {
		t.Fatalf("Create force cluster failed: %v", err)
	}
	for _, entry := range []struct {
		hostID uint
		role   NodeRole
	}{
		{hostID: 1, role: NodeRoleMaster},
		{hostID: 2, role: NodeRoleWorker},
	} {
		if _, err := service.AddNode(context.Background(), forceCluster.ID, &AddNodeRequest{
			HostID:        entry.hostID,
			Role:          entry.role,
			InstallDir:    "/opt/seatunnel-force",
			HazelcastPort: 5801,
			APIPort:       8080,
		}); err != nil {
			t.Fatalf("AddNode failed: %v", err)
		}
	}
	if err := service.UpdateStatus(context.Background(), forceCluster.ID, ClusterStatusRunning); err != nil {
		t.Fatalf("UpdateStatus failed: %v", err)
	}
	if err := service.Delete(context.Background(), forceCluster.ID, true); err != nil {
		t.Fatalf("Force delete running cluster failed: %v", err)
	}
	var forceEngineStops, forceProxyStops, forceRemoveDirs int
	firstRemoveIdx := -1
	lastStopIdx := -1
	for idx, cmd := range agentSender.commands {
		switch cmd.commandType {
		case string(OperationStop):
			lastStopIdx = idx
			if cmd.params["service"] == "stx_java_proxy" {
				forceProxyStops++
			} else {
				forceEngineStops++
			}
		case "remove_install_dir":
			if firstRemoveIdx == -1 {
				firstRemoveIdx = idx
			}
			forceRemoveDirs++
		}
	}
	if forceEngineStops != 2 || forceProxyStops != 1 || forceRemoveDirs != 2 {
		t.Fatalf("expected 2 engine stops, 1 proxy stop, 2 remove_install_dir on force delete; got engine=%d proxy=%d remove=%d", forceEngineStops, forceProxyStops, forceRemoveDirs)
	}
	if lastStopIdx >= firstRemoveIdx {
		t.Fatalf("expected all stop commands before remove_install_dir, got lastStop=%d firstRemove=%d", lastStopIdx, firstRemoveIdx)
	}
}

// recordingProxySender 记录每次发给 Agent 的命令，用于断言哪些集群被拉起。
// recordingProxySender records every command sent to an Agent to assert which clusters were started.
type recordingProxySender struct {
	calls []string
}

func (r *recordingProxySender) SendCommand(_ context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	r.calls = append(r.calls, agentID+":"+commandType+":"+params["cluster_id"])
	return true, `{"service":"stx_java_proxy","managed":true,"running":true,"healthy":true,"endpoint":"http://127.0.0.1:18080"}`, nil
}

// 主机重启后 Agent 重新就绪：只为 java-proxy 选点在本机、且未关闭自动启动的集群补一次启动。
// After a host reboot the Agent is ready again: start the proxy only for clusters whose proxy node is on this host
// and whose auto-start is not disabled.
func TestEnsureSTXJavaProxyOnHostStartsOnlyLocalAutoStartClusters(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	service := NewService(repo, hostProvider, nil)
	now := time.Now()
	for _, host := range []*HostInfo{
		{ID: 1, Name: "t1", IPAddress: "10.0.0.1", AgentID: "agent-1", AgentStatus: "installed", LastHeartbeat: &now},
		{ID: 2, Name: "t2", IPAddress: "10.0.0.2", AgentID: "agent-2", AgentStatus: "installed", LastHeartbeat: &now},
	} {
		hostProvider.AddHost(host)
	}
	sender := &recordingProxySender{}
	service.SetAgentCommandSender(sender)

	create := func(name string, hostID uint, config ClusterConfig) *Cluster {
		clusterInfo, err := service.Create(context.Background(), &CreateClusterRequest{
			Name: name, Version: "3.0.0", InstallDir: "/opt/seatunnel", DeploymentMode: DeploymentModeHybrid, Config: config,
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
			HostID: hostID, Role: NodeRoleMasterWorker, InstallDir: "/opt/seatunnel",
		}); err != nil {
			t.Fatalf("add node to %s: %v", name, err)
		}
		return clusterInfo
	}
	local := create("local", 1, nil)
	create("remote", 2, nil)
	create("opted-out", 1, ClusterConfig{"stx_java_proxy": map[string]interface{}{"auto_start": false}})
	sender.calls = nil

	service.EnsureSTXJavaProxyOnHost(context.Background(), 1)

	if len(sender.calls) != 1 || sender.calls[0] != "agent-1:start:"+uintString(local.ID) {
		t.Fatalf("expected one start for the local cluster, got %v", sender.calls)
	}
}

func uintString(value uint) string {
	return fmt.Sprintf("%d", value)
}

func TestAdvertiseSTXJavaProxyEndpoint(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		endpoint string
		hostIP   string
		port     int
		want     string
	}{
		{
			name:     "rewrites loopback http url",
			endpoint: "http://127.0.0.1:18080",
			hostIP:   "10.74.108.2",
			port:     18080,
			want:     "http://10.74.108.2:18080",
		},
		{
			name:     "rewrites localhost",
			endpoint: "http://localhost:18080",
			hostIP:   "10.0.0.1",
			port:     18080,
			want:     "http://10.0.0.1:18080",
		},
		{
			name:     "keeps non-loopback endpoint",
			endpoint: "http://10.1.2.3:18080",
			hostIP:   "10.74.108.2",
			port:     18080,
			want:     "http://10.1.2.3:18080",
		},
		{
			name:     "fills missing port from status",
			endpoint: "http://127.0.0.1",
			hostIP:   "10.0.0.9",
			port:     18081,
			want:     "http://10.0.0.9:18081",
		},
		{
			name:     "empty host ip leaves endpoint unchanged",
			endpoint: "http://127.0.0.1:18080",
			hostIP:   "",
			port:     18080,
			want:     "http://127.0.0.1:18080",
		},
		{
			name:     "loopback advertise ip leaves endpoint unchanged",
			endpoint: "http://127.0.0.1:18080",
			hostIP:   "127.0.0.1",
			port:     18080,
			want:     "http://127.0.0.1:18080",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := advertiseSTXJavaProxyEndpoint(tc.endpoint, tc.hostIP, tc.port)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStartSTXJavaProxyForwardsNodeJavaHome 校验启动/重启 stx-java-proxy 时会透传承载节点的 java_home。
// TestStartSTXJavaProxyForwardsNodeJavaHome verifies that start/restart commands forward the hosting node's java_home.
func TestStartSTXJavaProxyForwardsNodeJavaHome(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	service := NewService(repo, hostProvider, nil)
	lastHeartbeat := time.Now()
	hostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "master-1",
		IPAddress:     "10.0.0.1",
		AgentID:       "agent-master-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
	})
	sender := &stxJavaProxyAgentSender{
		success:  true,
		response: `{"service":"stx_java_proxy","managed":true,"running":true,"healthy":true,"port":18080}`,
	}
	service.SetAgentCommandSender(sender)

	clusterInfo, err := service.Create(context.Background(), &CreateClusterRequest{
		Name:           "cluster-jdk",
		Version:        "3.1.0",
		InstallDir:     "/tmp/seatunnel-3.1.0",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     1,
		Role:       NodeRoleMasterWorker,
		InstallDir: "/tmp/seatunnel-3.1.0",
		JavaHome:   "/Library/Java/JavaVirtualMachines/jdk-21.jdk/Contents/Home",
	}); err != nil {
		t.Fatalf("add node: %v", err)
	}

	if _, err := service.StartSTXJavaProxy(context.Background(), clusterInfo.ID); err != nil {
		t.Fatalf("StartSTXJavaProxy: %v", err)
	}
	if got := sender.lastParams["java_home"]; got != "/Library/Java/JavaVirtualMachines/jdk-21.jdk/Contents/Home" {
		t.Fatalf("expected java_home param to match node JDK, got %q (params=%#v)", got, sender.lastParams)
	}
}
