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

package router

import (
	"context"
	"fmt"
	"time"

	"github.com/LeonYoah/stx/internal/apps/agent"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/selfupgrade"
	pb "github.com/LeonYoah/stx/internal/proto/agent"
)

type selfUpgradeFleetAdapter struct {
	manager     *agent.Manager
	hostService *host.Service
	installDirs func(ctx context.Context, hostID uint) []string
}

func (a *selfUpgradeFleetAdapter) liveConn(hostID uint, agentID string) (agent.AgentConnectionSnapshot, bool) {
	var best agent.AgentConnectionSnapshot
	found := false
	for _, conn := range a.manager.ListAgents() {
		snap := conn.Snapshot()
		if snap.Status != agent.AgentStatusConnected {
			continue
		}
		if snap.HostID == hostID || (agentID != "" && snap.AgentID == agentID) {
			if !found || snap.ConnectedAt.After(best.ConnectedAt) {
				best, found = snap, true
			}
		}
	}
	return best, found
}

func (a *selfUpgradeFleetAdapter) toNode(h *host.Host) selfupgrade.FleetNode {
	n := selfupgrade.FleetNode{
		HostID:          h.ID,
		HostName:        h.Name,
		HostEnvironment: h.Environment,
		IPAddress:       h.IPAddress,
		AgentID:         h.AgentID,
		Version:         h.AgentVersion,
		OS:              h.OSType,
		Arch:            h.Arch,
	}
	if snap, ok := a.liveConn(h.ID, h.AgentID); ok {
		n.Online = true
		n.AgentID = snap.AgentID
		n.Version = snap.Version
		n.ConnectedAt = snap.ConnectedAt
	}
	return n
}

func (a *selfUpgradeFleetAdapter) ListNodes(ctx context.Context) ([]selfupgrade.FleetNode, error) {
	hosts, _, err := a.hostService.List(ctx, &host.HostFilter{})
	if err != nil {
		return nil, err
	}
	out := make([]selfupgrade.FleetNode, 0, len(hosts))
	for _, h := range hosts {
		if h == nil || h.AgentStatus == host.AgentStatusNotInstalled || (h.AgentID == "" && h.AgentVersion == "") {
			continue
		}
		out = append(out, a.toNode(h))
	}
	return out, nil
}

func (a *selfUpgradeFleetAdapter) Node(ctx context.Context, hostID uint) (selfupgrade.FleetNode, bool) {
	h, err := a.hostService.Get(ctx, hostID)
	if err != nil || h == nil {
		return selfupgrade.FleetNode{}, false
	}
	n := a.toNode(h)
	if a.installDirs != nil {
		n.InstallDirs = a.installDirs(ctx, hostID)
	}
	return n, true
}

func clusterInstallDirsLookup(svc *cluster.Service) func(ctx context.Context, hostID uint) []string {
	if svc == nil {
		return nil
	}
	return func(ctx context.Context, hostID uint) []string {
		nodes, err := svc.GetNodesByHostID(ctx, hostID)
		if err != nil {
			return nil
		}
		seen := map[string]bool{}
		var out []string
		for _, n := range nodes {
			if n == nil || n.InstallDir == "" || seen[n.InstallDir] {
				continue
			}
			seen[n.InstallDir] = true
			out = append(out, n.InstallDir)
		}
		return out
	}
}

func (a *selfUpgradeFleetAdapter) TransferFile(ctx context.Context, agentID, key, localPath, checksum string) (string, error) {
	res, err := a.manager.TransferPackage(ctx, agentID, key, localPath, checksum, agent.PackagePullOptions{
		StallTimeout: time.Minute,
		MaxDuration:  10 * time.Minute,
	})
	if err != nil {
		return "", err
	}
	return res.LocalPath, nil
}

func (a *selfUpgradeFleetAdapter) SendUpgradeCommand(ctx context.Context, agentID string, params map[string]string, timeout time.Duration) (string, error) {
	resp, err := a.manager.SendCommand(ctx, agentID, pb.CommandType_UPGRADE, params, timeout)
	if err != nil {
		return "", err
	}
	if resp.GetStatus() != pb.CommandStatus_SUCCESS {
		msg := resp.GetError()
		if msg == "" {
			msg = resp.GetOutput()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return resp.GetOutput(), nil
}
