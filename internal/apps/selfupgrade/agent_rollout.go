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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
	stxversion "github.com/LeonYoah/stx/internal/version"
	"go.uber.org/zap"
)

const (
	NodeUpgradePending    = "pending"
	NodeUpgradeRunning    = "upgrading"
	NodeUpgradeSucceeded  = "succeeded"
	NodeUpgradeFailed     = "failed"
	NodeUpgradeRolledBack = "rolled_back"
	NodeUpgradeOffline    = "offline"
	NodeUpgradeSkipped    = "skipped"

	ProxyUpdated    = "updated"
	ProxySkipped    = "skipped"
	ProxyFailed     = "failed"
	ProxyRolledBack = "rolled_back"

	ProxyRestartRestarted  = "restarted"
	ProxyRestartNotRunning = "not_running"
	ProxyRestartRolledBack = "rolled_back"
	ProxyRestartFailed     = "failed"
	ProxyRestartSkipped    = "skipped"

	subCommandAgentSelfUpdate        = "agent_self_update"
	subCommandAgentSelfRollback      = "agent_self_rollback"
	subCommandAgentUpdateProxyJars   = "agent_update_proxy_jars"
	subCommandAgentRollbackProxyJars = "agent_rollback_proxy_jars"

	agentPendingFile = "agent-pending.json"
)

type FleetNode struct {
	HostEnvironment string
	HostID          uint
	HostName        string
	IPAddress       string
	AgentID         string
	Version         string
	OS              string
	Arch            string
	Online          bool
	ConnectedAt     time.Time
	InstallDirs     []string
}

type AgentFleet interface {
	ListNodes(ctx context.Context) ([]FleetNode, error)
	Node(ctx context.Context, hostID uint) (FleetNode, bool)
	TransferFile(ctx context.Context, agentID, key, localPath, checksum string) (string, error)
	SendUpgradeCommand(ctx context.Context, agentID string, params map[string]string, timeout time.Duration) (string, error)
}

type AgentNodeUpgrade struct {
	HostID              uint       `json:"host_id"`
	HostName            string     `json:"host_name"`
	IPAddress           string     `json:"ip_address,omitempty"`
	AgentID             string     `json:"agent_id,omitempty"`
	FromVersion         string     `json:"from_version,omitempty"`
	TargetVersion       string     `json:"target_version"`
	CurrentVersion      string     `json:"current_version,omitempty"`
	Status              string     `json:"status"`
	Message             string     `json:"message,omitempty"`
	ProxyStatus         string     `json:"proxy_status,omitempty"`
	ProxyMessage        string     `json:"proxy_message,omitempty"`
	ProxyRestart        string     `json:"proxy_restart,omitempty"`
	ProxyRestartMessage string     `json:"proxy_restart_message,omitempty"`
	UpdatedAt           *time.Time `json:"updated_at,omitempty"`
}

type AgentVersionInfo struct {
	HostEnvironment string `json:"host_environment"`
	HostID          uint   `json:"host_id"`
	HostName        string `json:"host_name"`
	IPAddress       string `json:"ip_address,omitempty"`
	Version         string `json:"version"`
	Online          bool   `json:"online"`
	UpToDate        bool   `json:"up_to_date"`
}

type RolloutOptions struct {
	Concurrency        int
	CommandTimeout     time.Duration
	ReconnectTimeout   time.Duration
	PollInterval       time.Duration
	k8sProxyReconciler func(ctx context.Context) (updated, skipped, failed int, err error)
}

func defaultRolloutOptions() RolloutOptions {
	return RolloutOptions{
		Concurrency:      4,
		CommandTimeout:   2 * time.Minute,
		ReconnectTimeout: 150 * time.Second,
		PollInterval:     2 * time.Second,
	}
}

type agentPendingEntry struct {
	HostID        uint     `json:"host_id"`
	TargetVersion string   `json:"target_version"`
	TaskID        string   `json:"task_id"`
	PreviewJars   []string `json:"preview_jars,omitempty"`
}

func (s *Service) SetAgentFleet(f AgentFleet) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fleet = f
}

func (s *Service) SetK8sProxyReconciler(fn func(ctx context.Context) (updated, skipped, failed int, err error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rollout.k8sProxyReconciler = fn
}

func (s *Service) k8sProxyReconciler() func(ctx context.Context) (updated, skipped, failed int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rollout.k8sProxyReconciler
}

func (s *Service) SetRolloutOptions(o RolloutOptions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o.k8sProxyReconciler = s.rollout.k8sProxyReconciler
	s.rollout = o
}

func (s *Service) fleetAndOptions() (AgentFleet, RolloutOptions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.rollout
	d := defaultRolloutOptions()
	if o.Concurrency <= 0 {
		o.Concurrency = d.Concurrency
	}
	if o.CommandTimeout <= 0 {
		o.CommandTimeout = d.CommandTimeout
	}
	if o.ReconnectTimeout <= 0 {
		o.ReconnectTimeout = d.ReconnectTimeout
	}
	if o.PollInterval <= 0 {
		o.PollInterval = d.PollInterval
	}
	return s.fleet, o
}

func (s *Service) agentVersions(ctx context.Context, cpVersion string) ([]AgentVersionInfo, int) {
	fleet, _ := s.fleetAndOptions()
	if fleet == nil {
		return nil, 0
	}
	nodes, err := fleet.ListNodes(ctx)
	if err != nil {
		return nil, 0
	}
	out := make([]AgentVersionInfo, 0, len(nodes))
	outdated := 0
	for _, n := range nodes {
		up := sameVersion(n.Version, cpVersion)
		if !up {
			outdated++
		}
		out = append(out, AgentVersionInfo{HostEnvironment: n.HostEnvironment, HostID: n.HostID, HostName: n.HostName, IPAddress: n.IPAddress, Version: n.Version, Online: n.Online, UpToDate: up})
	}
	return out, outdated
}

func sameVersion(a, b string) bool {
	a, b = stxversion.Normalize(a), stxversion.Normalize(b)
	return a != "" && a == b
}

func (s *Service) agentBinaryFor(target, goos, goarch string) (string, error) {
	if goos == "" {
		goos = "linux"
	}
	if goarch == "" {
		goarch = runtimeGOARCH()
	}
	name := fmt.Sprintf("stx-agent-%s-%s", strings.ToLower(goos), strings.ToLower(goarch))
	candidates := []string{}
	if dir, err := s.versionStagingDir(target); err == nil {
		candidates = append(candidates, filepath.Join(dir, "lib", "agent", name), filepath.Join(dir, name))
	}
	candidates = append(candidates, filepath.Join(s.cpAgentLibDir(), name))
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			return c, nil
		}
	}
	return "", fmt.Errorf("upgrade package has no agent binary for %s/%s (%s)", goos, goarch, name)
}

func (s *Service) cpAgentLibDir() string {
	if s.agentLibDir != "" {
		return s.agentLibDir
	}
	return filepath.Join(".", "lib", "agent")
}

func (s *Service) cpLibDir() string {
	return filepath.Dir(s.cpAgentLibDir())
}

func (s *Service) proxyJarsFor(target string) []string {
	globPattern := func(dir string) []string {
		var out []string
		for _, pattern := range []string{"stx-java-proxy-*.jar", "stx-preview-sink*.jar"} {
			matches, _ := filepath.Glob(filepath.Join(dir, pattern))
			out = append(out, matches...)
		}
		return out
	}
	if dir, err := s.versionStagingDir(target); err == nil {
		if jars := globPattern(filepath.Join(dir, "lib")); len(jars) > 0 {
			return jars
		}
		if jars := globPattern(dir); len(jars) > 0 {
			return jars
		}
	}
	return globPattern(s.cpLibDir())
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Service) updateAgentNode(taskID string, hostID uint, fn func(n *AgentNodeUpgrade)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if s.task != nil && s.task.ID == taskID {
		for i := range s.task.AgentNodes {
			if s.task.AgentNodes[i].HostID == hostID {
				fn(&s.task.AgentNodes[i])
				s.task.AgentNodes[i].UpdatedAt = &now
			}
		}
	}
	list := s.loadHistoryLocked()
	changed := false
	for i := range list {
		if list[i].ID != taskID {
			continue
		}
		for j := range list[i].AgentNodes {
			if list[i].AgentNodes[j].HostID == hostID {
				fn(&list[i].AgentNodes[j])
				list[i].AgentNodes[j].UpdatedAt = &now
				changed = true
			}
		}
	}
	if changed {
		s.saveHistoryLocked(list)
	}
}

func (s *Service) taskAgentNodes(taskID string) []AgentNodeUpgrade {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return nil
	}
	return append([]AgentNodeUpgrade(nil), s.task.AgentNodes...)
}

func (s *Service) rolloutAgents(ctx context.Context, taskID, target string, fleet AgentFleet, opts RolloutOptions) (string, bool, error) {
	startedAt := time.Now()
	nodes, err := fleet.ListNodes(ctx)
	if err != nil {
		logger.Error(ctx, "self-upgrade list agent nodes failed",
			zap.String("task_id", taskID),
			zap.String("target_version", target),
			zap.Error(err),
		)
		return "", false, fmt.Errorf("%w: list agent nodes: %v", ErrStepFailAgent, err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].HostID < nodes[j].HostID })
	states := make([]AgentNodeUpgrade, 0, len(nodes))
	var todo []FleetNode
	var offline []uint
	now := time.Now().UTC()
	for _, n := range nodes {
		st := AgentNodeUpgrade{HostID: n.HostID, HostName: n.HostName, IPAddress: n.IPAddress, AgentID: n.AgentID,
			FromVersion: n.Version, CurrentVersion: n.Version, TargetVersion: target, UpdatedAt: &now}
		switch {
		case !n.Online:
			st.Status = NodeUpgradeOffline
			st.Message = locale.Pick(ctx, "Agent 离线，重连后自动补升级", "agent offline; it will be upgraded automatically when it reconnects")
			offline = append(offline, n.HostID)
		case sameVersion(n.Version, target):
			st.Status = NodeUpgradeSucceeded
			st.Message = locale.Pick(ctx, "已是目标版本", "already on target version")
		default:
			st.Status = NodeUpgradePending
			todo = append(todo, n)
		}
		states = append(states, st)
	}
	s.mu.Lock()
	if s.task != nil && s.task.ID == taskID {
		s.task.AgentNodes = states
	}
	s.mu.Unlock()
	s.addPendingAgents(taskID, target, offline)

	logger.Info(ctx, "self-upgrade agent rollout started",
		zap.String("task_id", taskID),
		zap.String("target_version", target),
		zap.Int("total_nodes", len(nodes)),
		zap.Int("upgrade_count", len(todo)),
		zap.Int("offline_count", len(offline)),
	)

	sem := make(chan struct{}, opts.Concurrency)
	var wg sync.WaitGroup
	for _, n := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func(n FleetNode) {
			defer wg.Done()
			defer func() { <-sem }()
			s.upgradeAgentNode(ctx, taskID, target, n, fleet, opts)
		}(n)
	}
	wg.Wait()
	summary, partial := summarizeAgentNodes(s.taskAgentNodes(taskID))
	if partial {
		logger.Warn(ctx, "self-upgrade agent rollout partially completed",
			zap.String("task_id", taskID),
			zap.String("target_version", target),
			zap.String("summary", summary),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
	} else {
		logger.Info(ctx, "self-upgrade agent rollout completed",
			zap.String("task_id", taskID),
			zap.String("target_version", target),
			zap.String("summary", summary),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
	}
	return summary, partial, nil
}

func summarizeAgentNodes(nodes []AgentNodeUpgrade) (string, bool) {
	counts := map[string]int{}
	for _, n := range nodes {
		counts[n.Status]++
	}
	total := len(nodes)
	if total == 0 {
		return "no agent nodes registered", false
	}
	partial := counts[NodeUpgradeSucceeded] != total
	msg := fmt.Sprintf("%d/%d agents on target version", counts[NodeUpgradeSucceeded], total)
	for _, k := range []string{NodeUpgradeFailed, NodeUpgradeRolledBack, NodeUpgradeOffline} {
		if counts[k] > 0 {
			msg += fmt.Sprintf(", %d %s", counts[k], k)
		}
	}
	return msg, partial
}

func (s *Service) upgradeAgentNode(ctx context.Context, taskID, target string, n FleetNode, fleet AgentFleet, opts RolloutOptions) string {
	startedAt := time.Now()
	nodeCtx := logger.WithFields(ctx,
		zap.String("task_id", taskID),
		zap.Uint("host_id", n.HostID),
		zap.String("agent_id", n.AgentID),
		zap.String("from_version", n.Version),
		zap.String("target_version", target),
	)
	set := func(status, msg string) {
		s.updateAgentNode(taskID, n.HostID, func(st *AgentNodeUpgrade) {
			st.Status, st.Message = status, msg
		})
	}
	set(NodeUpgradeRunning, locale.Pick(ctx, "正在传输 Agent 二进制", "transferring agent binary"))
	bin, err := s.agentBinaryFor(target, n.OS, n.Arch)
	if err != nil {
		logger.Error(nodeCtx, "self-upgrade agent binary resolve failed",
			zap.String("os", n.OS),
			zap.String("arch", n.Arch),
			zap.Error(err),
		)
		set(NodeUpgradeFailed, err.Error())
		return NodeUpgradeFailed
	}
	sum, err := sha256File(bin)
	if err != nil {
		logger.Error(nodeCtx, "self-upgrade agent binary hash failed", zap.Error(err))
		set(NodeUpgradeFailed, "hash agent binary: "+err.Error())
		return NodeUpgradeFailed
	}
	remote, err := fleet.TransferFile(ctx, n.AgentID, fmt.Sprintf("stx-agent-%s-%s", stxversion.Normalize(target), sum[:12]), bin, sum)
	if err != nil {
		logger.Error(nodeCtx, "self-upgrade agent binary transfer failed",
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
			zap.Error(err),
		)
		set(NodeUpgradeFailed, "transfer failed, node unchanged: "+err.Error()+" / 传输失败，节点未变更")
		return NodeUpgradeFailed
	}
	set(NodeUpgradeRunning, locale.Pick(ctx, "正在替换并重启 Agent", "replacing and restarting agent"))
	sentAt := time.Now()
	out, err := fleet.SendUpgradeCommand(ctx, n.AgentID, map[string]string{
		"sub_command":    subCommandAgentSelfUpdate,
		"package_path":   remote,
		"checksum":       sum,
		"target_version": stxversion.Normalize(target),
	}, opts.CommandTimeout)
	if err != nil {
		logger.Error(nodeCtx, "self-upgrade agent command failed",
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
			zap.Error(err),
		)
		set(NodeUpgradeFailed, "agent rejected the new binary, node unchanged: "+err.Error()+" / Agent 拒绝新二进制，节点未变更")
		return NodeUpgradeFailed
	}
	if strings.Contains(out, `"already_current":true`) {
		s.updateAgentNode(taskID, n.HostID, func(st *AgentNodeUpgrade) {
			st.Status, st.Message, st.CurrentVersion = NodeUpgradeSucceeded, locale.Pick(ctx, "已是目标版本", "already on target version"), target
		})
		logger.Info(nodeCtx, "self-upgrade agent already on target version",
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
		return NodeUpgradeSucceeded
	}
	status, cur, msg := waitAgentReconnect(ctx, fleet, n.HostID, target, sentAt, opts)
	s.updateAgentNode(taskID, n.HostID, func(st *AgentNodeUpgrade) {
		st.Status, st.Message = status, msg
		if cur != "" {
			st.CurrentVersion = cur
		}
	})
	if status == NodeUpgradeSucceeded {
		logger.Info(nodeCtx, "self-upgrade agent node succeeded",
			zap.String("current_version", cur),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
	} else {
		logger.Warn(nodeCtx, "self-upgrade agent node did not reach target version",
			zap.String("status", status),
			zap.String("current_version", cur),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
	}
	return status
}

func waitAgentReconnect(ctx context.Context, fleet AgentFleet, hostID uint, target string, sentAt time.Time, opts RolloutOptions) (string, string, string) {
	deadline := time.Now().Add(opts.ReconnectTimeout)
	ticker := time.NewTicker(opts.PollInterval)
	defer ticker.Stop()
	for {
		if n, ok := fleet.Node(ctx, hostID); ok && n.Online && n.ConnectedAt.After(sentAt) {
			if sameVersion(n.Version, target) {
				return NodeUpgradeSucceeded, n.Version, locale.Pick(ctx, "Agent 已以新版本重连", "agent restarted on the new version")
			}
			if time.Since(n.ConnectedAt) > 3*opts.PollInterval {
				return NodeUpgradeRolledBack, n.Version, locale.Pick(ctx, fmt.Sprintf("新 Agent 试运行失败，已自动恢复 %s", n.Version), fmt.Sprintf("new agent failed its trial run and restored version %s", n.Version))
			}
		}
		if time.Now().After(deadline) {
			cur := ""
			if n, ok := fleet.Node(ctx, hostID); ok {
				cur = n.Version
			}
			return NodeUpgradeFailed, cur, locale.Pick(ctx, fmt.Sprintf("Agent 未在 %s 内以新版本重连，新二进制无法注册时节点会自动恢复备份", opts.ReconnectTimeout), fmt.Sprintf("agent did not reconnect on %s within %s; the node restores its backup automatically if the new binary cannot register", target, opts.ReconnectTimeout))
		}
		select {
		case <-ctx.Done():
			return NodeUpgradeFailed, "", locale.Pick(ctx, "等待 Agent 时被取消", "cancelled while waiting for agent")
		case <-ticker.C:
		}
	}
}

func (s *Service) rollbackUpgradedAgents(ctx context.Context, taskID, target string) {
	fleet, opts := s.fleetAndOptions()
	if fleet == nil {
		return
	}
	logger.Warn(ctx, "self-upgrade rolling back upgraded agents",
		zap.String("task_id", taskID),
		zap.String("target_version", target),
	)
	var wg sync.WaitGroup
	for _, st := range s.taskAgentNodes(taskID) {
		rollbackBinary := st.FromVersion != "" && !sameVersion(st.FromVersion, target)
		if st.Status != NodeUpgradeSucceeded || (!rollbackBinary && st.ProxyStatus != ProxyUpdated) {
			continue
		}
		wg.Add(1)
		go func(st AgentNodeUpgrade) {
			defer wg.Done()
			if fn, ok := waitNodeOnline(ctx, fleet, st.HostID, opts); ok {
				st.AgentID = fn.AgentID
			}
			if st.ProxyStatus == ProxyUpdated {
				s.rollbackProxyJarsOnNode(ctx, taskID, st, fleet, opts)
			}
			if !rollbackBinary {
				return
			}
			sentAt := time.Now()
			if _, err := fleet.SendUpgradeCommand(ctx, st.AgentID, map[string]string{"sub_command": subCommandAgentSelfRollback}, opts.CommandTimeout); err != nil {
				logger.Error(ctx, "self-upgrade agent rollback command failed",
					zap.String("task_id", taskID),
					zap.Uint("host_id", st.HostID),
					zap.String("agent_id", st.AgentID),
					zap.Error(err),
				)
				s.updateAgentNode(taskID, st.HostID, func(n *AgentNodeUpgrade) {
					n.Message = "control plane rolled back but agent rollback failed: " + err.Error() + " / 控制面已回滚，Agent 回滚失败"
					n.Status = NodeUpgradeFailed
				})
				return
			}
			status, cur, _ := waitAgentReconnect(ctx, fleet, st.HostID, st.FromVersion, sentAt, opts)
			if status == NodeUpgradeSucceeded {
				logger.Info(ctx, "self-upgrade agent rolled back",
					zap.String("task_id", taskID),
					zap.Uint("host_id", st.HostID),
					zap.String("agent_id", st.AgentID),
					zap.String("restored_version", cur),
				)
			} else {
				logger.Error(ctx, "self-upgrade agent rollback did not restore previous version",
					zap.String("task_id", taskID),
					zap.Uint("host_id", st.HostID),
					zap.String("agent_id", st.AgentID),
					zap.String("expected_version", st.FromVersion),
					zap.String("current_version", cur),
				)
			}
			s.updateAgentNode(taskID, st.HostID, func(n *AgentNodeUpgrade) {
				if cur != "" {
					n.CurrentVersion = cur
				}
				if status == NodeUpgradeSucceeded {
					n.Status = NodeUpgradeRolledBack
					n.Message = locale.Pick(ctx, "已随控制面回滚", "rolled back together with the control plane")
				} else {
					n.Status = NodeUpgradeFailed
					n.Message = "control plane rolled back but agent did not come back on " + st.FromVersion + " / 控制面已回滚，Agent 未恢复到旧版本"
				}
			})
		}(st)
	}
	wg.Wait()
	s.removePendingAgentsForTask(taskID)
}

func waitNodeOnline(ctx context.Context, fleet AgentFleet, hostID uint, opts RolloutOptions) (FleetNode, bool) {
	deadline := time.Now().Add(opts.ReconnectTimeout)
	for {
		if n, ok := fleet.Node(ctx, hostID); ok && n.Online {
			return n, true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return FleetNode{}, false
		}
		time.Sleep(opts.PollInterval)
	}
}

func (s *Service) rollbackProxyJarsOnNode(ctx context.Context, taskID string, st AgentNodeUpgrade, fleet AgentFleet, opts RolloutOptions) {
	params := map[string]string{"sub_command": subCommandAgentRollbackProxyJars, "jar_update_id": taskID}
	if fn, ok := fleet.Node(ctx, st.HostID); ok && len(fn.InstallDirs) > 0 {
		params["install_dirs"] = strings.Join(fn.InstallDirs, ",")
	}
	out, err := fleet.SendUpgradeCommand(ctx, st.AgentID, params, opts.CommandTimeout)
	s.updateAgentNode(taskID, st.HostID, func(n *AgentNodeUpgrade) {
		if err != nil {
			n.ProxyStatus = ProxyFailed
			n.ProxyMessage = "proxy jar rollback failed: " + err.Error() + " / proxy jar 回滚失败"
			return
		}
		var result struct {
			Skipped bool `json:"skipped"`
		}
		if json.Unmarshal([]byte(out), &result) == nil && result.Skipped {
			n.ProxyStatus = ProxySkipped
			n.ProxyMessage = locale.Pick(ctx, "未找到本次更新记录，已跳过 JAR 回滚", "no matching update record, skipped JAR rollback")
			return
		}
		n.ProxyStatus = ProxyRolledBack
		n.ProxyMessage = locale.Pick(ctx, "proxy jar 已从备份恢复", "proxy jars restored from backup")
		n.ProxyRestart, n.ProxyRestartMessage = summarizeProxyRollbackRestarts(ctx, parseProxyRestarts(out))
	})
}

func summarizeProxyRollbackRestarts(ctx context.Context, list []proxyRestartEntry) (string, string) {
	for i := range list {
		if list[i].Status == ProxyRestartRestarted {
			list[i].Message = fmt.Sprintf("restarted on the restored jars (pid %d → %d)", list[i].OldPID, list[i].NewPID)
		}
	}
	return summarizeProxyRestarts(ctx, list)
}

type proxyRestartEntry struct {
	StateDir string `json:"state_dir"`
	Status   string `json:"status"`
	OldPID   int    `json:"old_pid"`
	NewPID   int    `json:"new_pid"`
	Port     int    `json:"port"`
	Message  string `json:"message"`
}

func parseProxyRestarts(out string) []proxyRestartEntry {
	var res struct {
		Restarts []proxyRestartEntry `json:"restarts"`
	}
	_ = json.Unmarshal([]byte(out), &res)
	return res.Restarts
}

func summarizeProxyRestarts(ctx context.Context, list []proxyRestartEntry) (string, string) {
	if len(list) == 0 {
		return ProxyRestartNotRunning, locale.Pick(ctx, "当前节点无运行中的 stx-java-proxy", "no running stx-java-proxy on this node")
	}
	rank := map[string]int{ProxyRestartFailed: 4, ProxyRestartRolledBack: 3, ProxyRestartRestarted: 2, ProxyRestartSkipped: 1, ProxyRestartNotRunning: 0}
	worst := ""
	parts := make([]string, 0, len(list))
	for _, r := range list {
		if worst == "" || rank[r.Status] > rank[worst] {
			worst = r.Status
		}
		part := r.Status
		if r.Port > 0 {
			part = fmt.Sprintf("port %d: %s", r.Port, r.Status)
		}
		switch {
		case r.Message != "":
			part += ": " + r.Message
		case r.OldPID > 0 || r.NewPID > 0:
			part += fmt.Sprintf(" (pid %d → %d)", r.OldPID, r.NewPID)
		}
		parts = append(parts, part)
	}
	return worst, strings.Join(parts, "; ")
}

func (s *Service) rolloutProxyJars(ctx context.Context, taskID, target string, fleet AgentFleet, opts RolloutOptions, _ ...bool) (string, bool) {
	startedAt := time.Now()
	jars := s.proxyJarsFor(target)
	nodes := s.taskAgentNodes(taskID)
	msg := ""
	partial := false
	if len(jars) == 0 {
		for _, n := range nodes {
			s.updateAgentNode(taskID, n.HostID, func(st *AgentNodeUpgrade) {
				st.ProxyStatus, st.ProxyMessage = ProxySkipped, locale.Pick(ctx, "未找到可用的 proxy jar", "no proxy jar found")
			})
		}
		msg = "no proxy jar found"
	} else {
		updated, failed, skipped, restarted, restartIssues := 0, 0, 0, 0, 0
		for _, n := range nodes {
			if n.Status != NodeUpgradeSucceeded {
				skipped++
				s.updateAgentNode(taskID, n.HostID, func(st *AgentNodeUpgrade) {
					message := locale.Pick(ctx, "Agent 未升级", "agent not upgraded")
					if n.Status == NodeUpgradeOffline {
						message = locale.Pick(ctx, "Agent 离线，重连后再同步运行期 JAR", "agent offline; sync runtime JARs after reconnecting")
					}
					st.ProxyStatus, st.ProxyMessage = ProxySkipped, message
				})
				continue
			}
			r := s.pushProxyJars(ctx, n, taskID, target, jars, fleet, opts)
			switch r.status {
			case ProxyUpdated:
				updated++
			case ProxyFailed:
				failed++
			default:
				skipped++
			}
			switch r.restart {
			case ProxyRestartRestarted:
				restarted++
			case ProxyRestartFailed, ProxyRestartRolledBack:
				restartIssues++
			}
			s.updateAgentNode(taskID, n.HostID, func(st *AgentNodeUpgrade) { r.apply(st) })
		}
		msg = fmt.Sprintf("proxy jars: %d node(s) updated, %d skipped, %d failed; running proxies: %d node(s) restarted, %d with restart issues",
			updated, skipped, failed, restarted, restartIssues)
		partial = failed > 0 || restartIssues > 0
	}
	if reconciler := s.k8sProxyReconciler(); reconciler != nil {
		kUpdated, kSkipped, kFailed, kErr := reconciler(ctx)
		if kErr != nil {
			partial = true
			msg += fmt.Sprintf("; k8s companion proxies: %d updated, %d skipped, %d failed (%v)", kUpdated, kSkipped, kFailed, kErr)
		} else {
			if kFailed > 0 {
				partial = true
			}
			msg += fmt.Sprintf("; k8s companion proxies: %d updated, %d skipped, %d failed", kUpdated, kSkipped, kFailed)
		}
	}
	if partial {
		logger.Warn(ctx, "self-upgrade proxy jars rollout partially completed",
			zap.String("task_id", taskID),
			zap.String("target_version", target),
			zap.String("summary", msg),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
	} else {
		logger.Info(ctx, "self-upgrade proxy jars rollout completed",
			zap.String("task_id", taskID),
			zap.String("target_version", target),
			zap.String("summary", msg),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
	}
	return msg, partial
}

type proxyPushResult struct {
	status, msg, restart, restartMsg string
}

func (r proxyPushResult) apply(st *AgentNodeUpgrade) {
	st.ProxyStatus, st.ProxyMessage = r.status, r.msg
	st.ProxyRestart, st.ProxyRestartMessage = r.restart, r.restartMsg
}

func (s *Service) pushProxyJars(ctx context.Context, n AgentNodeUpgrade, taskID, target string, jars []string, fleet AgentFleet, opts RolloutOptions) proxyPushResult {
	fail := func(msg string) proxyPushResult {
		return proxyPushResult{status: ProxyFailed, msg: msg, restart: ProxyRestartSkipped, restartMsg: locale.Pick(ctx, "jar 未更新", "jars not updated")}
	}
	remotes := make([]string, 0, len(jars))
	for _, jar := range jars {
		sum, err := sha256File(jar)
		if err != nil {
			return fail(err.Error())
		}
		remote, err := fleet.TransferFile(ctx, n.AgentID, fmt.Sprintf("%s-%s-%s", strings.TrimSuffix(filepath.Base(jar), ".jar"), stxversion.Normalize(target), sum[:12]), jar, sum)
		if err != nil {
			return fail("transfer failed: " + err.Error())
		}
		remotes = append(remotes, remote)
	}
	params := map[string]string{
		"sub_command":     subCommandAgentUpdateProxyJars,
		"jar_paths":       strings.Join(remotes, ","),
		"restart_running": "true",
		"jar_update_id":   taskID,
	}
	if fn, ok := fleet.Node(ctx, n.HostID); ok && len(fn.InstallDirs) > 0 {
		params["install_dirs"] = strings.Join(fn.InstallDirs, ",")
	}
	out, err := fleet.SendUpgradeCommand(ctx, n.AgentID, params, opts.CommandTimeout)
	if err != nil {
		return fail(err.Error())
	}
	var res struct {
		TargetDir string   `json:"target_dir"`
		Updated   []string `json:"updated"`
		Skipped   bool     `json:"skipped"`
		Reason    string   `json:"reason"`
	}
	_ = json.Unmarshal([]byte(out), &res)
	restart, restartMsg := summarizeProxyRestarts(ctx, parseProxyRestarts(out))
	if res.Skipped {
		reason := res.Reason
		if reason == "no stx-java-proxy installation found on this node" {
			reason = locale.Pick(ctx, "当前节点未安装 stx-java-proxy", res.Reason)
		}
		return proxyPushResult{status: ProxySkipped, msg: reason, restart: restart, restartMsg: restartMsg}
	}
	msg := locale.Pick(ctx, fmt.Sprintf("已更新 %d 个 jar（备份为 .bak）", len(res.Updated)), fmt.Sprintf("%d jar(s) updated in %s (backups kept as .bak)", len(res.Updated), res.TargetDir))
	return proxyPushResult{status: ProxyUpdated, msg: msg, restart: restart, restartMsg: restartMsg}
}

func (s *Service) pendingPath() string { return filepath.Join(s.stagingDir, agentPendingFile) }

func (s *Service) loadPendingLocked() []agentPendingEntry {
	data, err := os.ReadFile(s.pendingPath())
	if err != nil {
		return nil
	}
	var list []agentPendingEntry
	_ = json.Unmarshal(data, &list)
	return list
}

func (s *Service) savePendingLocked(list []agentPendingEntry) {
	if len(list) == 0 {
		if err := os.Remove(s.pendingPath()); err != nil && !os.IsNotExist(err) {
			logger.Error(context.Background(), "remove completed agent updates failed", zap.Error(err))
		}
		return
	}
	if err := os.MkdirAll(s.stagingDir, 0o755); err != nil {
		logger.Error(context.Background(), "create agent pending directory failed", zap.Error(err))
		return
	}
	if err := writeJSONFile(s.pendingPath(), list); err != nil {
		logger.Error(context.Background(), "save pending agent updates failed", zap.Error(err))
	}
}

func (s *Service) addPendingAgents(taskID, target string, hostIDs []uint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.loadPendingLocked()
	kept := list[:0]
	for _, e := range list {
		if e.TaskID == taskID {
			kept = append(kept, e)
		}
	}
	for _, id := range hostIDs {
		kept = append(kept, agentPendingEntry{HostID: id, TargetVersion: target, TaskID: taskID})
	}
	s.savePendingLocked(kept)
}

func (s *Service) removePendingAgent(entry agentPendingEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.loadPendingLocked()
	kept := list[:0]
	for _, e := range list {
		if e.HostID != entry.HostID || e.TaskID != entry.TaskID || e.TargetVersion != entry.TargetVersion || !slices.Equal(e.PreviewJars, entry.PreviewJars) {
			kept = append(kept, e)
		}
	}
	s.savePendingLocked(kept)
}

func (s *Service) removePendingAgentsForTask(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.loadPendingLocked()
	kept := list[:0]
	for _, e := range list {
		if e.TaskID != taskID {
			kept = append(kept, e)
		}
	}
	s.savePendingLocked(kept)
}

func (s *Service) HandleAgentReady(ctx context.Context, hostID uint) {
	s.catchUpAgent(context.WithoutCancel(ctx), hostID, true)
}

func (s *Service) catchUpAgent(runCtx context.Context, hostID uint, async bool) {
	fleet, opts := s.fleetAndOptions()
	if fleet == nil {
		return
	}
	s.mu.Lock()
	var entry *agentPendingEntry
	for _, e := range s.loadPendingLocked() {
		if e.HostID == hostID {
			e := e
			entry = &e
			break
		}
	}
	if entry == nil || s.catchingUp[hostID] {
		s.mu.Unlock()
		return
	}
	if s.catchingUp == nil {
		s.catchingUp = map[uint]bool{}
	}
	s.catchingUp[hostID] = true
	s.taskWg.Add(1)
	s.mu.Unlock()

	run := func() {
		defer s.taskWg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.catchingUp, hostID)
			s.mu.Unlock()
		}()
		n, ok := fleet.Node(runCtx, hostID)
		if !ok || !n.Online || strings.TrimSpace(n.AgentID) == "" {
			return
		}
		if len(entry.PreviewJars) > 0 {
			jars := make([]string, 0, len(entry.PreviewJars))
			for _, name := range entry.PreviewJars {
				if !seatunnel.IsPreviewSinkJarName(name) {
					logger.Error(runCtx, "invalid pending preview sink name", zap.Uint("host_id", hostID), zap.String("name", name))
					return
				}
				jars = append(jars, filepath.Join(s.cpLibDir(), name))
			}
			if err := s.pushPreviewSinkJars(runCtx, n, entry.TargetVersion, jars, fleet, opts); err != nil {
				logger.Warn(runCtx, "preview sink backfill on reconnect failed", zap.Uint("host_id", hostID), zap.Error(err))
				return
			}
			s.removePendingAgent(*entry)
			return
		}
		s.updateAgentNode(entry.TaskID, hostID, func(st *AgentNodeUpgrade) {
			st.AgentID, st.CurrentVersion = n.AgentID, n.Version
			if sameVersion(n.Version, entry.TargetVersion) {
				if st.Status == NodeUpgradeOffline {
					st.FromVersion = n.Version
				}
				st.Status, st.Message = NodeUpgradeSucceeded, locale.Pick(runCtx, "重连时已是目标版本", "already on target version after reconnect")
			} else {
				st.FromVersion = n.Version
			}
		})
		if !sameVersion(n.Version, entry.TargetVersion) {
			logger.Info(runCtx, "self-upgrade catching up reconnected agent",
				zap.String("task_id", entry.TaskID), zap.Uint("host_id", hostID),
				zap.String("agent_id", n.AgentID), zap.String("from_version", n.Version),
				zap.String("target_version", entry.TargetVersion))
			if s.upgradeAgentNode(runCtx, entry.TaskID, entry.TargetVersion, n, fleet, opts) != NodeUpgradeSucceeded {
				return
			}
			n, ok = fleet.Node(runCtx, hostID)
			if !ok || !n.Online || n.AgentID == "" {
				return
			}
		}
		jars := s.proxyJarsFor(entry.TargetVersion)
		if len(jars) == 0 {
			return
		}
		st := AgentNodeUpgrade{HostID: hostID, AgentID: n.AgentID}
		r := s.pushProxyJars(runCtx, st, entry.TaskID, entry.TargetVersion, jars, fleet, opts)
		if r.status != ProxyFailed && r.restart != ProxyRestartFailed && r.restart != ProxyRestartRolledBack {
			s.removePendingAgent(*entry)
		}
		s.updateAgentNode(entry.TaskID, hostID, func(st *AgentNodeUpgrade) {
			st.AgentID = n.AgentID
			r.apply(st)
		})
	}
	if async {
		go run()
	} else {
		run()
	}
}

func (s *Service) RolloutOutdatedAgents(ctx context.Context, req RolloutAgentsRequest) (*TaskState, error) {
	fleet, _ := s.fleetAndOptions()
	if fleet == nil {
		return nil, fmt.Errorf("%w: agent fleet is not available", ErrInvalidRequest)
	}
	target := stxversion.Current().Version
	dryRun := req.DryRun || strings.EqualFold(strings.TrimSpace(req.Mode), ExecModeDryRun)
	execMode := ExecModeApply
	if dryRun {
		execMode = ExecModeDryRun
	}
	_, outdated := s.agentVersions(ctx, target)
	if outdated == 0 && !dryRun && !req.SyncJarsOnly {
		return nil, ErrAlreadyLatest
	}

	s.mu.Lock()
	if s.task != nil && s.task.Status == StatusUpgrading {
		s.mu.Unlock()
		return nil, ErrConcurrentUpgrade
	}
	now := time.Now().UTC()
	taskID := "agent-rollout-" + now.Format("20060102150405.000")
	steps := []StepState{
		{Code: StepAgent, Label: "Agent", Status: StepPending},
		{Code: StepProxy, Label: "Proxy (stx-java-proxy-*.jar)", Status: StepPending},
		{Code: StepVerify, Label: locale.Pick(ctx, "版本校验", "Verify"), Status: StepPending},
	}
	task := &TaskState{
		ID:            taskID,
		Kind:          "agent_rollout",
		ExecutionMode: execMode,
		DryRun:        dryRun,
		Status:        StatusUpgrading,
		TargetVersion: target,
		CurrentStep:   StepAgent,
		Steps:         steps,
		Cancellable:   true,
		StartedAt:     &now,
	}
	s.task = task
	runCtx, cancel := context.WithCancel(locale.WithLocale(context.Background(), locale.FromContext(ctx)))
	s.cancelF = cancel
	cp := *task
	cp.Steps = append([]StepState(nil), task.Steps...)
	s.mu.Unlock()

	logger.Info(ctx, "self-upgrade standalone agent rollout queued",
		zap.String("task_id", taskID),
		zap.String("target_version", target),
		zap.Int("outdated_count", outdated),
		zap.Bool("dry_run", dryRun),
		zap.Bool("sync_jars_only", req.SyncJarsOnly),
	)

	s.taskWg.Add(1)
	go func() {
		defer s.taskWg.Done()
		s.runAgentRollout(runCtx, taskID, target, !dryRun, req.SyncJarsOnly)
	}()
	return &cp, nil
}

func (s *Service) prepareCompanionSyncNodes(ctx context.Context, taskID, target string, fleet AgentFleet) error {
	if fleet == nil {
		return fmt.Errorf("%w: agent fleet is not available", ErrInvalidRequest)
	}
	nodes, err := fleet.ListNodes(ctx)
	if err != nil {
		return fmt.Errorf("%w: list agent nodes: %v", ErrStepFailAgent, err)
	}
	now := time.Now().UTC()
	states := make([]AgentNodeUpgrade, 0, len(nodes))
	for _, node := range nodes {
		state := AgentNodeUpgrade{HostID: node.HostID, HostName: node.HostName, IPAddress: node.IPAddress, AgentID: node.AgentID, FromVersion: node.Version, CurrentVersion: node.Version, TargetVersion: target, UpdatedAt: &now}
		if node.Online {
			state.Status = NodeUpgradeSucceeded
			state.Message = locale.Pick(ctx, "仅同步运行期 JAR", "only syncing runtime JARs")
		} else {
			state.Status = NodeUpgradeOffline
			state.Message = locale.Pick(ctx, "Agent 离线，重连后可再次同步", "agent offline; sync again after it reconnects")
		}
		states = append(states, state)
	}
	s.mu.Lock()
	if s.task != nil && s.task.ID == taskID {
		s.task.AgentNodes = states
	}
	s.mu.Unlock()
	return nil
}

func (s *Service) runAgentRollout(ctx context.Context, taskID, target string, apply, syncJarsOnly bool) {
	fleet, opts := s.fleetAndOptions()
	partial := false

	s.markStepRunning(taskID, StepAgent)
	if !apply {
		if syncJarsOnly {
			s.markStepDone(taskID, StepAgent, StepSkipped, locale.Pick(ctx, "仅同步运行期 JAR", "only syncing runtime JARs"))
		} else {
			msg := s.planAgentsDryRun(ctx, taskID, target)
			s.markStepDone(taskID, StepAgent, StepSucceeded, msg)
		}
		s.markStepRunning(taskID, StepProxy)
		s.markStepDone(taskID, StepProxy, StepSucceeded, locale.Pick(ctx, "演练模式：不会实际同步运行期 JAR", "dry-run: no runtime JARs changed"))
		s.markStepRunning(taskID, StepVerify)
		s.markStepDone(taskID, StepVerify, StepSucceeded, locale.Pick(ctx, "演练模式：未实际变更节点", "dry-run: no nodes changed"))
		s.finishAgentRollout(ctx, taskID, target, false)
		return
	}
	if syncJarsOnly {
		if err := s.prepareCompanionSyncNodes(ctx, taskID, target, fleet); err != nil {
			s.failExecute(taskID, StepAgent, err, CodeStepFailAgent, err.Error())
			return
		}
		s.markStepDone(taskID, StepAgent, StepSkipped, locale.Pick(ctx, "仅同步运行期 JAR", "only syncing runtime JARs"))
	}

	if ctx.Err() != nil {
		s.failExecute(taskID, StepAgent, ErrCancelled, CodeCancelled, "agent rollout cancelled")
		return
	}
	if !syncJarsOnly {
		agentMsg, agentPartial, err := s.rolloutAgents(ctx, taskID, target, fleet, opts)
		if err != nil {
			s.failExecute(taskID, StepAgent, err, CodeStepFailAgent, err.Error())
			return
		}
		if agentPartial {
			partial = true
			s.markStepDone(taskID, StepAgent, StepPartial, agentMsg)
		} else {
			s.markStepDone(taskID, StepAgent, StepSucceeded, agentMsg)
		}
	}

	if ctx.Err() != nil {
		s.failExecute(taskID, StepProxy, ErrCancelled, CodeCancelled, "agent rollout cancelled")
		return
	}
	s.markStepRunning(taskID, StepProxy)
	proxyMsg, proxyPartial := s.rolloutProxyJars(ctx, taskID, target, fleet, opts, syncJarsOnly)
	if proxyPartial {
		partial = true
		s.markStepDone(taskID, StepProxy, StepPartial, proxyMsg)
	} else {
		s.markStepDone(taskID, StepProxy, StepSucceeded, proxyMsg)
	}

	s.markStepRunning(taskID, StepVerify)
	if syncJarsOnly {
		s.markStepDone(taskID, StepVerify, StepSucceeded, locale.Pick(ctx, "运行期 JAR 同步完成", "runtime JAR sync completed"))
		s.finishAgentRollout(ctx, taskID, target, partial)
		return
	}
	_, remainingOutdated := s.agentVersions(ctx, target)
	if remainingOutdated > 0 {
		partial = true
		s.markStepDone(taskID, StepVerify, StepPartial, locale.Pick(ctx,
			fmt.Sprintf("仍有 %d 个节点未到 %s（离线节点将在重连后自动补升）", remainingOutdated, target),
			fmt.Sprintf("%d node(s) still not on %s (offline nodes will catch up on reconnect)", remainingOutdated, target),
		))
	} else {
		s.markStepDone(taskID, StepVerify, StepSucceeded, locale.Pick(ctx,
			fmt.Sprintf("所有节点已同步至 %s", target),
			fmt.Sprintf("all nodes synced to %s", target),
		))
	}
	s.finishAgentRollout(ctx, taskID, target, partial)
}

func (s *Service) markStepRunning(taskID, code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	now := time.Now().UTC()
	s.task.CurrentStep = code
	for i := range s.task.Steps {
		if s.task.Steps[i].Code == code {
			s.task.Steps[i].Status = StepRunning
			s.task.Steps[i].StartedAt = &now
		}
	}
}

func (s *Service) markStepDone(taskID, code, status, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	now := time.Now().UTC()
	for i := range s.task.Steps {
		if s.task.Steps[i].Code == code {
			s.task.Steps[i].Status = status
			s.task.Steps[i].Message = msg
			s.task.Steps[i].EndedAt = &now
		}
	}
}

func (s *Service) finishAgentRollout(ctx context.Context, taskID, target string, partial bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.task == nil || s.task.ID != taskID {
		return
	}
	now := time.Now().UTC()
	s.task.Status = StatusSucceeded
	s.task.Cancellable = false
	s.task.CompletedAt = &now
	s.cancelF = nil

	durationMs := int64(0)
	started := now
	if s.task.StartedAt != nil {
		started = *s.task.StartedAt
		durationMs = now.Sub(started).Milliseconds()
	}
	status := StatusSucceeded
	failureReason := ""
	if partial {
		failureReason = locale.Pick(ctx, "部分节点未完成同步（离线节点将在重连后自动补升）", "some nodes did not reach the target version yet; offline nodes will catch up on reconnect")
	}
	rec := UpgradeHistoryRecord{
		ID:             s.task.ID,
		StartedAt:      started,
		CompletedAt:    now,
		DurationMs:     durationMs,
		FromVersion:    stxversion.Current().Version,
		TargetVersion:  target,
		Mode:           "agent_rollout",
		DeploymentType: currentDeploymentType(),
		Status:         status,
		FailureReason:  failureReason,
		ExecutionMode:  s.task.ExecutionMode,
		DryRun:         s.task.DryRun,
		Steps:          append([]StepState(nil), s.task.Steps...),
		AgentNodes:     append([]AgentNodeUpgrade(nil), s.task.AgentNodes...),
	}
	s.recordHistoryLocked(rec)
	if partial {
		logger.Warn(ctx, "self-upgrade standalone agent rollout finished partially",
			zap.String("task_id", taskID),
			zap.String("target_version", target),
			zap.Bool("dry_run", s.task.DryRun),
			zap.Int64("elapsed_ms", durationMs),
		)
	} else {
		logger.Info(ctx, "self-upgrade standalone agent rollout finished",
			zap.String("task_id", taskID),
			zap.String("target_version", target),
			zap.Bool("dry_run", s.task.DryRun),
			zap.Int64("elapsed_ms", durationMs),
		)
	}
}

func (s *Service) planAgentsDryRun(ctx context.Context, taskID, target string) string {
	fleet, _ := s.fleetAndOptions()
	if fleet == nil {
		return locale.Pick(ctx, "演练模式：未实际应用", "dry-run: nothing applied")
	}
	nodes, err := fleet.ListNodes(ctx)
	if err != nil {
		return locale.Pick(ctx, "演练模式：未实际应用", "dry-run: nothing applied")
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].HostID < nodes[j].HostID })
	now := time.Now().UTC()
	states := make([]AgentNodeUpgrade, 0, len(nodes))
	would := 0
	for _, n := range nodes {
		st := AgentNodeUpgrade{HostID: n.HostID, HostName: n.HostName, IPAddress: n.IPAddress, AgentID: n.AgentID,
			FromVersion: n.Version, CurrentVersion: n.Version, TargetVersion: target, Status: NodeUpgradeSkipped, UpdatedAt: &now}
		switch {
		case sameVersion(n.Version, target):
			st.Message = locale.Pick(ctx, "演练：已是目标版本", "dry-run: already on target version")
		case !n.Online:
			st.Message = locale.Pick(ctx, "演练：离线，重连后才会升级", "dry-run: offline, would be upgraded on reconnect")
		default:
			would++
			st.Message = locale.Pick(ctx, "演练：将会升级", "dry-run: would be upgraded")
		}
		states = append(states, st)
	}
	s.mu.Lock()
	if s.task != nil && s.task.ID == taskID {
		s.task.AgentNodes = states
	}
	s.mu.Unlock()
	return locale.Pick(ctx, fmt.Sprintf("演练模式：未实际应用，%d/%d 个 Agent 将会升级", would, len(nodes)), fmt.Sprintf("dry-run: nothing applied; %d/%d agent(s) would be upgraded", would, len(nodes)))
}

func (s *Service) syncStagedPreviewSinkJars(target string) []string {
	if s == nil || s.mockMode || strings.TrimSpace(target) == "" {
		return nil
	}
	dir, err := s.versionStagingDir(target)
	if err != nil {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "lib", "stx-preview-sink*.jar"))
	if len(matches) == 0 {
		matches, _ = filepath.Glob(filepath.Join(dir, "stx-preview-sink*.jar"))
	}
	if len(matches) == 0 {
		return nil
	}
	sort.Strings(matches)
	dstDir := s.cpLibDir()
	if mkErr := os.MkdirAll(dstDir, 0o755); mkErr != nil {
		logger.Warn(context.Background(), "self-upgrade create lib dir for preview sink failed", zap.String("lib_dir", dstDir), zap.Error(mkErr))
		return nil
	}
	var synced []string
	for _, src := range matches {
		srcSum, sumErr := sha256File(src)
		if sumErr != nil {
			logger.Warn(context.Background(), "self-upgrade hash staged preview sink jar failed", zap.String("src", src), zap.Error(sumErr))
			continue
		}
		dst := filepath.Join(dstDir, filepath.Base(src))
		if dstSum, dstErr := sha256File(dst); dstErr == nil && dstSum == srcSum {
			continue
		}
		if err := installRuntimeFile(src, dst, 0o644); err != nil {
			logger.Warn(context.Background(), "self-upgrade install preview sink jar failed", zap.String("dst", dst), zap.Error(err))
			continue
		}
		synced = append(synced, dst)
	}
	return synced
}

func (s *Service) pushPreviewSinkJars(ctx context.Context, n FleetNode, target string, jars []string, fleet AgentFleet, opts RolloutOptions) error {
	remotes := make([]string, 0, len(jars))
	for _, jar := range jars {
		sum, err := sha256File(jar)
		if err != nil {
			return err
		}
		key := fmt.Sprintf("%s-%s-%s", strings.TrimSuffix(filepath.Base(jar), ".jar"), stxversion.Normalize(target), sum[:12])
		remote, err := fleet.TransferFile(ctx, n.AgentID, key, jar, sum)
		if err != nil {
			return err
		}
		remotes = append(remotes, remote)
	}
	params := map[string]string{
		"sub_command":     subCommandAgentUpdateProxyJars,
		"jar_paths":       strings.Join(remotes, ","),
		"restart_running": "false",
	}
	if len(n.InstallDirs) > 0 {
		params["install_dirs"] = strings.Join(n.InstallDirs, ",")
	}
	out, err := fleet.SendUpgradeCommand(ctx, n.AgentID, params, opts.CommandTimeout)
	if err != nil {
		return err
	}
	var result struct {
		Skipped bool   `json:"skipped"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		return fmt.Errorf("invalid preview sink update result: %w", err)
	}
	if result.Skipped && result.Reason != "all support jars already up to date" {
		return fmt.Errorf("preview sink update skipped: %s", result.Reason)
	}
	return nil
}

func (s *Service) postRestartBackfillPreviewSink(taskID, target string, syncedJars []string) {
	defer s.taskWg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for i := 0; i < 6; i++ {
		reconciler := s.k8sProxyReconciler()
		fleet, _ := s.fleetAndOptions()
		if reconciler != nil && fleet != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if reconciler := s.k8sProxyReconciler(); reconciler != nil {
		kUpdated, kSkipped, kFailed, kErr := reconciler(ctx)
		if kErr != nil || kFailed > 0 {
			logger.Warn(ctx, "self-upgrade post-restart k8s preview sink reconcile completed with issues",
				zap.Int("updated", kUpdated),
				zap.Int("skipped", kSkipped),
				zap.Int("failed", kFailed),
				zap.Error(kErr),
			)
		} else {
			logger.Info(ctx, "self-upgrade post-restart k8s preview sink reconcile completed",
				zap.Int("updated", kUpdated),
				zap.Int("skipped", kSkipped),
				zap.Int("failed", kFailed),
			)
		}
	}

	fleet, _ := s.fleetAndOptions()
	if fleet == nil || len(syncedJars) == 0 {
		return
	}
	nodes, err := fleet.ListNodes(ctx)
	if err != nil {
		logger.Warn(ctx, "self-upgrade post-restart preview sink agent backfill failed to list nodes", zap.Error(err))
		return
	}
	names := make([]string, 0, len(syncedJars))
	for _, jar := range syncedJars {
		names = append(names, filepath.Base(jar))
	}
	s.mu.Lock()
	pending := s.loadPendingLocked()
	queued := make(map[uint]bool, len(pending))
	for _, e := range pending {
		queued[e.HostID] = true
	}
	for _, n := range nodes {
		if !queued[n.HostID] {
			pending = append(pending, agentPendingEntry{TaskID: taskID, TargetVersion: target, HostID: n.HostID, PreviewJars: names})
		}
	}
	s.savePendingLocked(pending)
	s.mu.Unlock()
	for _, n := range nodes {
		if queued[n.HostID] || ctx.Err() != nil {
			continue
		}
		s.catchUpAgent(ctx, n.HostID, false)
	}
}
