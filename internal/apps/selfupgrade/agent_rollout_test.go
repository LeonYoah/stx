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

package selfupgrade

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	stxversion "github.com/LeonYoah/stx/internal/version"
)

type fakeFleet struct {
	mu        sync.Mutex
	nodes     map[uint]*FleetNode
	behavior  map[uint]string
	transfers []string
	commands  []map[string]string
	proxyOut  map[uint]string
}

func newFakeFleet(nodes ...FleetNode) *fakeFleet {
	f := &fakeFleet{nodes: map[uint]*FleetNode{}, behavior: map[uint]string{}, proxyOut: map[uint]string{}}
	for i := range nodes {
		n := nodes[i]
		f.nodes[n.HostID] = &n
	}
	return f
}

func (f *fakeFleet) ListNodes(ctx context.Context) ([]FleetNode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []FleetNode{}
	for _, n := range f.nodes {
		out = append(out, *n)
	}
	return out, nil
}

func (f *fakeFleet) Node(ctx context.Context, hostID uint) (FleetNode, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.nodes[hostID]
	if !ok {
		return FleetNode{}, false
	}
	return *n, true
}

func (f *fakeFleet) byAgent(agentID string) *FleetNode {
	for _, n := range f.nodes {
		if n.AgentID == agentID {
			return n
		}
	}
	return nil
}

func (f *fakeFleet) TransferFile(ctx context.Context, agentID, key, localPath, checksum string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.byAgent(agentID)
	if n == nil || !n.Online {
		return "", errors.New("agent not connected")
	}
	if f.behavior[n.HostID] == "transfer_fail" {
		return "", errors.New("stream broken")
	}
	f.transfers = append(f.transfers, agentID+":"+filepath.Base(localPath))
	return "/var/lib/stx-agent/packages/" + filepath.Base(localPath), nil
}

func (f *fakeFleet) SendUpgradeCommand(ctx context.Context, agentID string, params map[string]string, timeout time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, params)
	n := f.byAgent(agentID)
	if n == nil || !n.Online {
		return "", errors.New("agent not connected")
	}
	switch params["sub_command"] {
	case subCommandAgentSelfUpdate:
		switch f.behavior[n.HostID] {
		case "reject":
			return "", errors.New("checksum mismatch")
		case "silent":
			n.Online = false
			return `{"to_version":"x"}`, nil
		case "rollback":
			n.ConnectedAt = time.Now().Add(10 * time.Millisecond)
			return `{"to_version":"x"}`, nil
		default:
			n.Version = params["target_version"]
			n.ConnectedAt = time.Now().Add(10 * time.Millisecond)
			return `{"to_version":"` + params["target_version"] + `"}`, nil
		}
	case subCommandAgentSelfRollback:
		n.Version = "1.0.0"
		n.ConnectedAt = time.Now().Add(10 * time.Millisecond)
		return `{"rolling_back":true}`, nil
	case subCommandAgentRollbackProxyJars:
		return `{"restored":["stx-java-proxy-v3.jar"],"restarts":[{"status":"restarted","old_pid":20,"new_pid":21,"port":18081}]}`, nil
	case subCommandAgentUpdateProxyJars:
		if out, ok := f.proxyOut[n.HostID]; ok {
			return out, nil
		}
		return `{"target_dir":"/usr/local/lib/stx-agent/lib","updated":["a"]}`, nil
	}
	return "", errors.New("unknown sub_command")
}

func newRolloutService(t *testing.T, fleet AgentFleet) (*Service, string) {
	t.Helper()
	s := newTestService(t)
	s.SetAgentFleet(fleet)
	s.SetRolloutOptions(RolloutOptions{Concurrency: 2, CommandTimeout: time.Second, ReconnectTimeout: 300 * time.Millisecond, PollInterval: 5 * time.Millisecond})
	s.agentLibDir = filepath.Join(t.TempDir(), "lib", "agent")
	dir, err := s.versionStagingDir("1.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "lib", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "lib", "agent", "stx-agent-linux-amd64"), []byte("agent-1.0.1"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "lib", "stx-java-proxy-v3.jar"), []byte("jar"), 0o644)
	return s, dir
}

func startTask(s *Service, id string) {
	s.mu.Lock()
	s.task = &TaskState{ID: id, Kind: "execute", Status: StatusUpgrading, TargetVersion: "1.0.1"}
	s.mu.Unlock()
}

func nodeByHost(nodes []AgentNodeUpgrade, id uint) AgentNodeUpgrade {
	for _, n := range nodes {
		if n.HostID == id {
			return n
		}
	}
	return AgentNodeUpgrade{}
}

func TestRolloutAgentsPerNodeStatus(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	fleet := newFakeFleet(
		FleetNode{HostID: 1, HostName: "ok", AgentID: "a1", Version: "1.0.0", OS: "linux", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 2, HostName: "reject", AgentID: "a2", Version: "1.0.0", OS: "linux", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 3, HostName: "trial-rollback", AgentID: "a3", Version: "1.0.0", OS: "linux", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 4, HostName: "offline", AgentID: "a4", Version: "1.0.0", OS: "linux", Arch: "amd64", Online: false},
		FleetNode{HostID: 5, HostName: "arm", AgentID: "a5", Version: "1.0.0", OS: "linux", Arch: "arm64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 6, HostName: "current", AgentID: "a6", Version: "v1.0.1", OS: "linux", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 7, HostName: "silent", AgentID: "a7", Version: "1.0.0", OS: "linux", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 8, HostName: "transfer-fail", AgentID: "a8", Version: "1.0.0", OS: "linux", Arch: "amd64", Online: true, ConnectedAt: old},
	)
	fleet.behavior[2] = "reject"
	fleet.behavior[3] = "rollback"
	fleet.behavior[7] = "silent"
	fleet.behavior[8] = "transfer_fail"
	s, _ := newRolloutService(t, fleet)
	startTask(s, "t1")
	_, opts := s.fleetAndOptions()

	summary, partial, err := s.rolloutAgents(context.Background(), "t1", "1.0.1", fleet, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !partial {
		t.Fatal("expected partial result")
	}
	nodes := s.taskAgentNodes("t1")
	want := map[uint]string{1: NodeUpgradeSucceeded, 2: NodeUpgradeFailed, 3: NodeUpgradeRolledBack, 4: NodeUpgradeOffline, 5: NodeUpgradeFailed, 6: NodeUpgradeSucceeded, 7: NodeUpgradeFailed, 8: NodeUpgradeFailed}
	for id, st := range want {
		got := nodeByHost(nodes, id)
		if got.Status != st {
			t.Errorf("host %d status = %s (%s), want %s", id, got.Status, got.Message, st)
		}
	}
	if n := nodeByHost(nodes, 1); n.CurrentVersion != "1.0.1" || n.FromVersion != "1.0.0" {
		t.Errorf("host 1 versions = %+v", n)
	}
	if !strings.Contains(nodeByHost(nodes, 5).Message, "linux/arm64") {
		t.Errorf("arm node message = %s", nodeByHost(nodes, 5).Message)
	}
	if !strings.Contains(summary, "2/8 agents on target version") {
		t.Errorf("summary = %s", summary)
	}
	for _, tr := range fleet.transfers {
		if strings.HasPrefix(tr, "a6:") || strings.HasPrefix(tr, "a4:") {
			t.Errorf("unexpected transfer %s", tr)
		}
	}
	s.mu.Lock()
	pending := s.loadPendingLocked()
	s.mu.Unlock()
	if len(pending) != 1 || pending[0].HostID != 4 || pending[0].TaskID != "t1" {
		t.Fatalf("pending = %+v", pending)
	}
	for _, c := range fleet.commands {
		if c["sub_command"] == subCommandAgentSelfUpdate && (len(c["checksum"]) != 64 || c["target_version"] != "1.0.1" || c["package_path"] == "") {
			t.Errorf("bad self-update params %+v", c)
		}
	}
}

func TestRolloutProxyJarsOnlyForUpgradedAgents(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	fleet := newFakeFleet(
		FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 2, AgentID: "a2", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 3, AgentID: "a3", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old},
	)
	fleet.behavior[2] = "reject"
	fleet.proxyOut[3] = `{"skipped":true,"reason":"no stx-java-proxy installation found on this node"}`
	s, _ := newRolloutService(t, fleet)
	startTask(s, "t1")
	_, opts := s.fleetAndOptions()
	if _, _, err := s.rolloutAgents(context.Background(), "t1", "1.0.1", fleet, opts); err != nil {
		t.Fatal(err)
	}
	summary, failed := s.rolloutProxyJars(context.Background(), "t1", "1.0.1", fleet, opts)
	if failed {
		t.Fatalf("unexpected proxy failure: %s", summary)
	}
	nodes := s.taskAgentNodes("t1")
	if got := nodeByHost(nodes, 1); got.ProxyStatus != ProxyUpdated {
		t.Errorf("host1 proxy = %s %s", got.ProxyStatus, got.ProxyMessage)
	}
	if got := nodeByHost(nodes, 2); got.ProxyStatus != ProxySkipped || !strings.Contains(got.ProxyMessage, "Agent 未升级") {
		t.Errorf("host2 proxy = %s %s", got.ProxyStatus, got.ProxyMessage)
	}
	if got := nodeByHost(nodes, 3); got.ProxyStatus != ProxySkipped || !strings.Contains(got.ProxyMessage, "未安装 stx-java-proxy") {
		t.Errorf("host3 proxy = %s %s", got.ProxyStatus, got.ProxyMessage)
	}
	for _, c := range fleet.commands {
		if c["sub_command"] == subCommandAgentUpdateProxyJars && !strings.HasSuffix(c["jar_paths"], "stx-java-proxy-v3.jar") {
			t.Errorf("jar_paths = %s", c["jar_paths"])
		}
	}
}

func TestRollbackUpgradedAgentsKeepsStepWithControlPlane(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	fleet := newFakeFleet(
		FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 2, AgentID: "a2", Version: "1.0.1", Arch: "amd64", Online: true, ConnectedAt: old},
		FleetNode{HostID: 3, AgentID: "a3", Version: "1.0.0", Arch: "amd64", Online: false},
	)
	s, _ := newRolloutService(t, fleet)
	startTask(s, "t1")
	_, opts := s.fleetAndOptions()
	if _, _, err := s.rolloutAgents(context.Background(), "t1", "1.0.1", fleet, opts); err != nil {
		t.Fatal(err)
	}
	s.rollbackUpgradedAgents(context.Background(), "t1", "1.0.1")
	nodes := s.taskAgentNodes("t1")
	if got := nodeByHost(nodes, 1); got.Status != NodeUpgradeRolledBack || got.CurrentVersion != "1.0.0" {
		t.Errorf("host1 = %+v", got)
	}
	if got := nodeByHost(nodes, 2); got.Status != NodeUpgradeSucceeded {
		t.Errorf("host2 = %+v", got)
	}
	rollbacks := 0
	for _, c := range fleet.commands {
		if c["sub_command"] == subCommandAgentSelfRollback {
			rollbacks++
		}
	}
	if rollbacks != 1 {
		t.Errorf("rollback commands = %d", rollbacks)
	}
	s.mu.Lock()
	pending := s.loadPendingLocked()
	s.mu.Unlock()
	if len(pending) != 0 {
		t.Errorf("pending should be cleared, got %+v", pending)
	}
}

func TestHandleAgentReadyCatchesUpOfflineNode(t *testing.T) {
	fleet := newFakeFleet(FleetNode{HostID: 4, HostName: "late", AgentID: "a4", Version: "1.0.0", Arch: "amd64", Online: false})
	s, _ := newRolloutService(t, fleet)
	startTask(s, "t1")
	_, opts := s.fleetAndOptions()
	if _, _, err := s.rolloutAgents(context.Background(), "t1", "1.0.1", fleet, opts); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.recordHistoryLocked(UpgradeHistoryRecord{ID: "t1", TargetVersion: "1.0.1", Status: StatusSucceeded, AgentNodes: s.task.AgentNodes})
	s.task = nil
	s.mu.Unlock()

	s.HandleAgentReady(context.Background(), 99)

	fleet.mu.Lock()
	fleet.nodes[4].Online = true
	fleet.nodes[4].ConnectedAt = time.Now().Add(-time.Minute)
	fleet.mu.Unlock()
	s.HandleAgentReady(context.Background(), 4)

	deadline := time.Now().Add(3 * time.Second)
	for {
		hist := s.ListHistory()
		got := nodeByHost(hist[0].AgentNodes, 4)
		if got.Status == NodeUpgradeSucceeded && got.ProxyStatus == ProxyUpdated {
			if got.CurrentVersion != "1.0.1" {
				t.Fatalf("current version = %s", got.CurrentVersion)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("catch-up did not finish: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	pending := s.loadPendingLocked()
	s.mu.Unlock()
	if len(pending) != 0 {
		t.Fatalf("pending not cleared: %+v", pending)
	}
}

func TestRolloutOutdatedAgentsFromBundledLibInKubernetes(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
	dir := t.TempDir()
	libDir := filepath.Join(dir, "lib")
	agentLibDir := filepath.Join(libDir, "agent")
	if err := os.MkdirAll(agentLibDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentLibDir, "stx-agent-linux-amd64"), []byte("new-agent-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "stx-java-proxy-v3.jar"), []byte("new-proxy-jar"), 0o644); err != nil {
		t.Fatal(err)
	}

	s := NewService(filepath.Join(dir, "data"))
	s.mockMode = false
	s.agentLibDir = agentLibDir
	s.SetRolloutOptions(RolloutOptions{
		Concurrency:      2,
		CommandTimeout:   2 * time.Second,
		ReconnectTimeout: 2 * time.Second,
		PollInterval:     10 * time.Millisecond,
	})

	fleet := newFakeFleet(
		FleetNode{HostID: 10, HostName: "vm-1", IPAddress: "10.0.1.10", AgentID: "agent-10", Version: "0.0.1", OS: "linux", Arch: "amd64", Online: true},
		FleetNode{HostID: 11, HostName: "vm-2", IPAddress: "10.0.1.11", AgentID: "agent-11", Version: "0.0.1", OS: "linux", Arch: "amd64", Online: false},
	)
	s.SetAgentFleet(fleet)

	task, err := s.RolloutOutdatedAgents(context.Background(), RolloutAgentsRequest{Mode: ExecModeApply})
	if err != nil {
		t.Fatalf("RolloutOutdatedAgents failed: %v", err)
	}
	if task.Kind != "agent_rollout" {
		t.Fatalf("expected kind=agent_rollout, got %s", task.Kind)
	}
	waitTask(t, s, task.ID, StatusSucceeded, 5*time.Second)

	finished, err := s.GetTask(task.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	node10 := nodeByHost(finished.AgentNodes, 10)
	if node10.Status != NodeUpgradeSucceeded || node10.ProxyStatus != ProxyUpdated {
		t.Fatalf("expected vm-1 agent+proxy updated from bundled lib, got %+v", node10)
	}
	node11 := nodeByHost(finished.AgentNodes, 11)
	if node11.Status != NodeUpgradeOffline {
		t.Fatalf("expected offline vm-2 queued for catch-up, got %+v", node11)
	}
	hist := s.ListHistory()
	if len(hist) == 0 || hist[0].Mode != "agent_rollout" || hist[0].DeploymentType != "kubernetes" {
		t.Fatalf("unexpected rollout history: %+v", hist)
	}
}

func TestDryRunListsAgentPlanWithoutChanges(t *testing.T) {
	fleet := newFakeFleet(
		FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0", Online: true},
		FleetNode{HostID: 2, AgentID: "a2", Version: "1.0.0", Online: false},
	)
	s := newTestService(t)
	s.SetAgentFleet(fleet)
	if _, err := s.Check(context.Background(), CheckRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportOffline("bundle.tar.gz", strings.NewReader("x"), ""); err != nil {
		t.Fatal(err)
	}
	task, err := s.Execute(context.Background(), ExecuteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _ := s.GetTask(task.ID)
		if got.Status == StatusSucceeded {
			var agentStep StepState
			for _, st := range got.Steps {
				if st.Code == StepAgent {
					agentStep = st
				}
			}
			if !strings.Contains(agentStep.Message, "1/2 个 Agent 将会升级") {
				t.Fatalf("agent step message = %s", agentStep.Message)
			}
			if len(got.AgentNodes) != 2 || got.AgentNodes[0].Status != NodeUpgradeSkipped {
				t.Fatalf("agent nodes = %+v", got.AgentNodes)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task did not finish: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(fleet.transfers) != 0 || len(fleet.commands) != 0 {
		t.Fatal("dry-run must not contact agents")
	}
}

func TestStatusReportsAgentVersions(t *testing.T) {
	fleet := newFakeFleet(
		FleetNode{HostID: 1, HostEnvironment: "prod", HostName: "w1", Version: "0.0.1", Online: true},
		FleetNode{HostID: 2, HostName: "w2", Version: "", Online: false},
	)
	s := newTestService(t)
	s.SetAgentFleet(fleet)
	st := s.Status()
	for _, a := range st.Agents {
		if a.HostID == 1 && a.HostEnvironment != "prod" {
			t.Fatal("agent host environment missing")
		}
	}
	if len(st.Agents) != 2 || st.AgentsOutdated != 2 {
		t.Fatalf("agents = %+v outdated=%d", st.Agents, st.AgentsOutdated)
	}
	fleet.nodes[1].Version = "v" + st.CurrentVersion
	fleet.nodes[2].Version = st.CurrentVersion
	st = s.Status()
	if st.AgentsOutdated != 0 {
		t.Fatalf("outdated = %d, agents = %+v", st.AgentsOutdated, st.Agents)
	}
}

func TestSummarizeAgentNodes(t *testing.T) {
	msg, partial := summarizeAgentNodes(nil)
	if partial || !strings.Contains(msg, "no agent nodes") {
		t.Fatalf("empty: %s %v", msg, partial)
	}
	msg, partial = summarizeAgentNodes([]AgentNodeUpgrade{{Status: NodeUpgradeSucceeded}, {Status: NodeUpgradeOffline}})
	if !partial || msg != "1/2 agents on target version, 1 offline" {
		t.Fatalf("got %q %v", msg, partial)
	}
}

func TestRolloutProxyJarsWithK8sProxyReconciler(t *testing.T) {
	old := time.Now().Add(-time.Hour)

	t.Run("nil reconciler keeps existing behavior", func(t *testing.T) {
		fleet := newFakeFleet(FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old})
		s, _ := newRolloutService(t, fleet)
		startTask(s, "t1")
		_, opts := s.fleetAndOptions()
		if _, _, err := s.rolloutAgents(context.Background(), "t1", "1.0.1", fleet, opts); err != nil {
			t.Fatal(err)
		}
		summary, partial := s.rolloutProxyJars(context.Background(), "t1", "1.0.1", fleet, opts)
		if partial {
			t.Fatalf("expected partial=false, got summary=%q", summary)
		}
		if strings.Contains(summary, "k8s companion proxies") {
			t.Fatalf("did not expect k8s summary when reconciler is nil, got %q", summary)
		}
	})

	t.Run("reconciler success appends summary and survives SetRolloutOptions", func(t *testing.T) {
		fleet := newFakeFleet(FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old})
		s, _ := newRolloutService(t, fleet)
		called := 0
		s.SetK8sProxyReconciler(func(ctx context.Context) (int, int, int, error) {
			called++
			return 2, 1, 0, nil
		})
		s.SetRolloutOptions(RolloutOptions{Concurrency: 2, CommandTimeout: time.Second, ReconnectTimeout: 300 * time.Millisecond, PollInterval: 5 * time.Millisecond})
		startTask(s, "t2")
		_, opts := s.fleetAndOptions()
		if _, _, err := s.rolloutAgents(context.Background(), "t2", "1.0.1", fleet, opts); err != nil {
			t.Fatal(err)
		}
		summary, partial := s.rolloutProxyJars(context.Background(), "t2", "1.0.1", fleet, opts)
		if called != 1 {
			t.Fatalf("expected reconciler called once, got %d", called)
		}
		if partial {
			t.Fatalf("expected partial=false, got summary=%q", summary)
		}
		if !strings.Contains(summary, "k8s companion proxies: 2 updated, 1 skipped, 0 failed") {
			t.Fatalf("unexpected summary: %q", summary)
		}
	})

	t.Run("reconciler partial failure sets proxyPartial true", func(t *testing.T) {
		fleet := newFakeFleet(FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old})
		s, _ := newRolloutService(t, fleet)
		s.SetK8sProxyReconciler(func(ctx context.Context) (int, int, int, error) {
			return 1, 0, 2, nil
		})
		startTask(s, "t3")
		_, opts := s.fleetAndOptions()
		if _, _, err := s.rolloutAgents(context.Background(), "t3", "1.0.1", fleet, opts); err != nil {
			t.Fatal(err)
		}
		summary, partial := s.rolloutProxyJars(context.Background(), "t3", "1.0.1", fleet, opts)
		if !partial {
			t.Fatalf("expected partial=true when k8s failed > 0, got summary=%q", summary)
		}
		if !strings.Contains(summary, "k8s companion proxies: 1 updated, 0 skipped, 2 failed") {
			t.Fatalf("unexpected summary: %q", summary)
		}
	})

	t.Run("reconciler error sets proxyPartial true", func(t *testing.T) {
		fleet := newFakeFleet(FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0", Arch: "amd64", Online: true, ConnectedAt: old})
		s, _ := newRolloutService(t, fleet)
		s.SetK8sProxyReconciler(func(ctx context.Context) (int, int, int, error) {
			return 0, 0, 0, errors.New("list clusters failed")
		})
		startTask(s, "t4")
		_, opts := s.fleetAndOptions()
		if _, _, err := s.rolloutAgents(context.Background(), "t4", "1.0.1", fleet, opts); err != nil {
			t.Fatal(err)
		}
		summary, partial := s.rolloutProxyJars(context.Background(), "t4", "1.0.1", fleet, opts)
		if !partial {
			t.Fatalf("expected partial=true on reconciler error, got summary=%q", summary)
		}
		if !strings.Contains(summary, "k8s companion proxies: 0 updated, 0 skipped, 0 failed (list clusters failed)") {
			t.Fatalf("unexpected summary: %q", summary)
		}
	})

	t.Run("RolloutOutdatedAgents runs injected k8s reconciler", func(t *testing.T) {
		t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
		dir := t.TempDir()
		libDir := filepath.Join(dir, "lib")
		agentLibDir := filepath.Join(libDir, "agent")
		if err := os.MkdirAll(agentLibDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentLibDir, "stx-agent-linux-amd64"), []byte("new-agent-bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "stx-java-proxy-v3.jar"), []byte("new-proxy-jar"), 0o644); err != nil {
			t.Fatal(err)
		}
		s := NewService(filepath.Join(dir, "data"))
		s.mockMode = false
		s.agentLibDir = agentLibDir
		s.SetRolloutOptions(RolloutOptions{
			Concurrency:      2,
			CommandTimeout:   2 * time.Second,
			ReconnectTimeout: 2 * time.Second,
			PollInterval:     10 * time.Millisecond,
		})
		s.SetAgentFleet(newFakeFleet(
			FleetNode{HostID: 10, HostName: "vm-1", IPAddress: "10.0.1.10", AgentID: "agent-10", Version: "0.0.1", OS: "linux", Arch: "amd64", Online: true},
		))
		s.SetK8sProxyReconciler(func(ctx context.Context) (int, int, int, error) {
			return 3, 1, 0, nil
		})
		task, err := s.RolloutOutdatedAgents(context.Background(), RolloutAgentsRequest{Mode: ExecModeApply})
		if err != nil {
			t.Fatalf("RolloutOutdatedAgents failed: %v", err)
		}
		waitTask(t, s, task.ID, StatusSucceeded, 5*time.Second)
		finished, err := s.GetTask(task.ID)
		if err != nil {
			t.Fatalf("GetTask: %v", err)
		}
		var proxyStep StepState
		for _, st := range finished.Steps {
			if st.Code == StepProxy {
				proxyStep = st
			}
		}
		if proxyStep.Status != StepSucceeded || !strings.Contains(proxyStep.Message, "k8s companion proxies: 3 updated, 1 skipped, 0 failed") {
			t.Fatalf("unexpected proxy step: %+v", proxyStep)
		}
	})

	t.Run("proxyJarsFor includes stx-preview-sink jar alongside proxy jars", func(t *testing.T) {
		dir := t.TempDir()
		libDir := filepath.Join(dir, "lib")
		agentLibDir := filepath.Join(libDir, "agent")
		if err := os.MkdirAll(agentLibDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"stx-java-proxy-v2.jar", "stx-java-proxy-v3.jar", "stx-preview-sink.jar"} {
			if err := os.WriteFile(filepath.Join(libDir, name), []byte(name), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := NewService(filepath.Join(dir, "data"))
		s.agentLibDir = agentLibDir
		jars := s.proxyJarsFor("1.6.1")
		joined := strings.Join(jars, ",")
		if !strings.Contains(joined, "stx-java-proxy-v2.jar") || !strings.Contains(joined, "stx-preview-sink.jar") {
			t.Fatalf("expected both proxy and preview sink jars, got %v", jars)
		}
	})
}

func TestFinishRestartBackfillsStagedPreviewSinkJars(t *testing.T) {
	oldVer := stxversion.Version
	t.Cleanup(func() { stxversion.Version = oldVer })
	stxversion.Version = "1.7.0"

	newServiceForFinish := func(t *testing.T, root string) *Service {
		t.Helper()
		s := NewService(filepath.Join(root, "data"))
		s.mockMode = false
		s.agentLibDir = filepath.Join(root, "runtime", "lib", "agent")
		if err := os.MkdirAll(s.agentLibDir, 0o755); err != nil {
			t.Fatal(err)
		}
		return s
	}

	seedActiveRestart := func(t *testing.T, s *Service, taskID, target string) {
		t.Helper()
		task := &TaskState{
			ID:            taskID,
			TargetVersion: target,
			Status:        StatusUpgrading,
			Steps: []StepState{
				{Code: StepRestart, Status: StepRunning},
				{Code: StepVerify, Status: StepPending},
			},
		}
		s.mu.Lock()
		s.task = task
		s.mu.Unlock()
		if err := writeJSONFile(s.activeTaskPath(), task); err != nil {
			t.Fatalf("write active task: %v", err)
		}
	}

	t.Run("legacy upgrade backfills missing jar and triggers non-restarting reconcile", func(t *testing.T) {
		root := t.TempDir()
		s := newServiceForFinish(t, root)
		stagedLib := filepath.Join(s.stagingDir, "v1.7.0", "lib")
		if err := os.MkdirAll(stagedLib, 0o755); err != nil {
			t.Fatal(err)
		}
		jarBytes := []byte("preview-sink-jar-1.7.0")
		if err := os.WriteFile(filepath.Join(stagedLib, "stx-preview-sink.jar"), jarBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		fleet := newFakeFleet(
			FleetNode{HostID: 1, HostName: "n1", AgentID: "a1", Version: "1.7.0", Online: true, InstallDirs: []string{"/opt/seatunnel"}},
			FleetNode{HostID: 2, HostName: "n2", AgentID: "a2", Version: "1.6.0", Online: false},
		)
		var k8sCalls int
		s.SetK8sProxyReconciler(func(_ context.Context) (int, int, int, error) {
			k8sCalls++
			return 1, 0, 0, nil
		})
		s.SetAgentFleet(fleet)

		seedActiveRestart(t, s, "task-backfill-1", "1.7.0")
		s.finishRestart("task-backfill-1", &restartPlan{
			TaskID:        "task-backfill-1",
			FromVersion:   "1.6.0",
			TargetVersion: "1.7.0",
		}, &restartResult{Status: restartOutcomeSucceeded})
		s.taskWg.Wait()

		gotBytes, err := os.ReadFile(filepath.Join(s.cpLibDir(), "stx-preview-sink.jar"))
		if err != nil {
			t.Fatalf("expected backfilled preview sink jar in cpLibDir: %v", err)
		}
		if !bytes.Equal(gotBytes, jarBytes) {
			t.Fatalf("unexpected backfilled jar bytes: %q", gotBytes)
		}
		if k8sCalls != 1 {
			t.Fatalf("k8s reconciler calls = %d, want 1", k8sCalls)
		}
		fleet.mu.Lock()
		defer fleet.mu.Unlock()
		if len(fleet.transfers) != 1 || fleet.transfers[0] != "a1:stx-preview-sink.jar" {
			t.Fatalf("unexpected transfers = %+v", fleet.transfers)
		}
		if len(fleet.commands) != 1 {
			t.Fatalf("commands = %d, want 1", len(fleet.commands))
		}
		cmd := fleet.commands[0]
		if cmd["sub_command"] != subCommandAgentUpdateProxyJars || cmd["restart_running"] != "false" {
			t.Fatalf("unexpected agent backfill command: %+v", cmd)
		}
	})

	t.Run("already synced jar skips duplicate backfill", func(t *testing.T) {
		root := t.TempDir()
		s := newServiceForFinish(t, root)
		stagedLib := filepath.Join(s.stagingDir, "v1.7.0", "lib")
		if err := os.MkdirAll(stagedLib, 0o755); err != nil {
			t.Fatal(err)
		}
		jarBytes := []byte("preview-sink-jar-1.7.0")
		if err := os.WriteFile(filepath.Join(stagedLib, "stx-preview-sink.jar"), jarBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.cpLibDir(), "stx-preview-sink.jar"), jarBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		fleet := newFakeFleet(FleetNode{HostID: 1, HostName: "n1", AgentID: "a1", Version: "1.7.0", Online: true})
		var k8sCalls int
		s.SetK8sProxyReconciler(func(_ context.Context) (int, int, int, error) {
			k8sCalls++
			return 0, 1, 0, nil
		})
		s.SetAgentFleet(fleet)

		seedActiveRestart(t, s, "task-noop-1", "1.7.0")
		s.finishRestart("task-noop-1", &restartPlan{
			TaskID:        "task-noop-1",
			FromVersion:   "1.7.0-rc1",
			TargetVersion: "1.7.0",
		}, &restartResult{Status: restartOutcomeSucceeded})
		s.taskWg.Wait()

		if k8sCalls != 0 {
			t.Fatalf("expected zero k8s reconciler calls when jar already synced, got %d", k8sCalls)
		}
		fleet.mu.Lock()
		defer fleet.mu.Unlock()
		if len(fleet.commands) != 0 || len(fleet.transfers) != 0 {
			t.Fatalf("expected zero agent commands/transfers when already synced, got cmd=%+v tx=%+v", fleet.commands, fleet.transfers)
		}
	})

	t.Run("package without preview sink jar returns empty", func(t *testing.T) {
		root := t.TempDir()
		s := newServiceForFinish(t, root)
		stagedLib := filepath.Join(s.stagingDir, "v1.7.0", "lib")
		if err := os.MkdirAll(stagedLib, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stagedLib, "stx-java-proxy-v3.jar"), []byte("proxy"), 0o644); err != nil {
			t.Fatal(err)
		}
		if synced := s.syncStagedPreviewSinkJars("1.7.0"); len(synced) != 0 {
			t.Fatalf("expected no synced jars when staged package omits preview sink, got %+v", synced)
		}
	})
}

func TestHandleAgentReadySyncsJarsForCurrentVersionAndRetries(t *testing.T) {
	fleet := newFakeFleet(FleetNode{HostID: 4, AgentID: "a4", Version: "1.0.0"})
	s, dir := newRolloutService(t, fleet)
	startTask(s, "t1")
	if err := os.WriteFile(filepath.Join(dir, "lib", "stx-preview-sink.jar"), []byte("preview"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, opts := s.fleetAndOptions()
	if _, _, err := s.rolloutAgents(ctx, "t1", "1.0.1", fleet, opts); err != nil {
		t.Fatal(err)
	}
	fleet.nodes[4].Online = true
	fleet.nodes[4].Version = "v1.0.1"
	fleet.nodes[4].AgentID = "reconnected"
	fleet.behavior[4] = "transfer_fail"
	s.HandleAgentReady(ctx, 4)
	s.taskWg.Wait()
	if len(s.loadPendingLocked()) != 1 || nodeByHost(s.taskAgentNodes("t1"), 4).ProxyStatus != ProxyFailed {
		t.Fatal("failed transfer lost pending update")
	}
	delete(fleet.behavior, 4)
	s.HandleAgentReady(ctx, 4)
	s.taskWg.Wait()
	s.HandleAgentReady(ctx, 4)
	s.taskWg.Wait()
	if len(s.loadPendingLocked()) != 0 || len(fleet.commands) != 1 || strings.Join(fleet.transfers, ",") != "reconnected:stx-java-proxy-v3.jar,reconnected:stx-preview-sink.jar" {
		t.Fatalf("pending=%+v commands=%v transfers=%v", s.loadPendingLocked(), fleet.commands, fleet.transfers)
	}
	if cmd := fleet.commands[0]; cmd["sub_command"] != subCommandAgentUpdateProxyJars || cmd["jar_update_id"] != "t1" || cmd["restart_running"] != "true" {
		t.Fatalf("unexpected command %v", cmd)
	}
	if got := nodeByHost(s.taskAgentNodes("t1"), 4); got.Status != NodeUpgradeSucceeded || got.ProxyStatus != ProxyUpdated || got.AgentID != "reconnected" {
		t.Fatalf("unexpected result %+v", got)
	}
	s.rollbackUpgradedAgents(ctx, "t1", "1.0.1")
	if len(fleet.commands) != 2 || fleet.commands[1]["sub_command"] != subCommandAgentRollbackProxyJars || fleet.commands[1]["jar_update_id"] != "t1" || nodeByHost(s.taskAgentNodes("t1"), 4).ProxyStatus != ProxyRolledBack {
		t.Fatalf("expected only this task's JARs to roll back, commands=%v nodes=%+v", fleet.commands, s.taskAgentNodes("t1"))
	}
}

func TestRestartBackfillPersistsOfflinePreviewOnlyAndPreservesFullRollout(t *testing.T) {
	fleet := newFakeFleet(FleetNode{HostID: 1, AgentID: "a1", Version: "1.0.0"}, FleetNode{HostID: 2, AgentID: "a2", Version: "1.0.0"})
	s, _ := newRolloutService(t, fleet)
	s.SetK8sProxyReconciler(func(context.Context) (int, int, int, error) { return 0, 0, 0, nil })
	if err := os.MkdirAll(s.cpLibDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	preview := filepath.Join(s.cpLibDir(), "stx-preview-sink.jar")
	for _, path := range []string{preview, filepath.Join(s.cpLibDir(), "stx-preview-sink-old.jar")} {
		if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.addPendingAgents("t1", "1.0.1", []uint{2})
	s.taskWg.Add(1)
	s.postRestartBackfillPreviewSink("t1", "1.0.1", []string{preview})
	s.taskWg.Wait()
	if pending := s.loadPendingLocked(); len(pending) != 2 || len(fleet.commands) != 0 {
		t.Fatalf("unexpected pending=%+v commands=%v", pending, fleet.commands)
	}
	fleet.nodes[1].Online = true
	fleet.behavior[1] = "transfer_fail"
	s.HandleAgentReady(context.Background(), 1)
	s.taskWg.Wait()
	if len(s.loadPendingLocked()) != 2 {
		t.Fatal("lost failed preview transfer")
	}
	delete(fleet.behavior, 1)
	fleet.proxyOut[1] = `{"skipped":true,"reason":"no stx-java-proxy installation found on this node"}`
	s.HandleAgentReady(context.Background(), 1)
	s.taskWg.Wait()
	if len(s.loadPendingLocked()) != 2 {
		t.Fatal("lost skipped preview update")
	}
	fleet.proxyOut[1] = `{"skipped":true,"reason":"all support jars already up to date"}`
	s.HandleAgentReady(context.Background(), 1)
	s.taskWg.Wait()
	if len(fleet.commands) != 2 || fleet.commands[0]["sub_command"] != subCommandAgentUpdateProxyJars || fleet.commands[0]["restart_running"] != "false" || strings.Join(fleet.transfers, ",") != "a1:stx-preview-sink.jar,a1:stx-preview-sink.jar" {
		t.Fatalf("commands=%v transfers=%v", fleet.commands, fleet.transfers)
	}
	if pending := s.loadPendingLocked(); len(pending) != 1 || pending[0].HostID != 2 || len(pending[0].PreviewJars) != 0 {
		t.Fatalf("full rollout lost %+v", pending)
	}
}

func TestStepProxyInstallsFilesAtomically(t *testing.T) {
	t.Chdir(t.TempDir())
	s := newTestService(t)
	s.mockMode = false
	s.stage.Assets = nil
	dir, err := s.versionStagingDir("1.0.1")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]os.FileMode{"lib/stx-java-proxy-v2.jar": 0o644, "lib/stx-java-proxy-v3.jar": 0o644, "lib/stx-preview-sink.jar": 0o644, "scripts/stx-java-proxy.sh": 0o755}
	for path := range files {
		for _, base := range []string{".", dir} {
			if err := os.MkdirAll(filepath.Join(base, filepath.Dir(path)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(path, path+".previous"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.applyStep("1.0.1", StepProxy, true); err != nil {
		t.Fatal(err)
	}
	for path, mode := range files {
		if err := installRuntimeFile(dir, path, mode); err == nil {
			t.Fatalf("expected failed copy of directory into %s", path)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s stat=%v err=%v", path, info, err)
		}
		for name, want := range map[string]string{path: "new", path + ".previous": "old"} {
			if got, err := os.ReadFile(name); err != nil || string(got) != want {
				t.Fatalf("%s content=%q err=%v", name, got, err)
			}
		}
		if left, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.new")); err != nil || len(left) > 0 {
			t.Fatalf("temporary files left %v err=%v", left, err)
		}
	}
}
