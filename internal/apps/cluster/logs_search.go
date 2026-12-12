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
	"sort"
	"strings"
	"sync"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

const maxClusterLogSearchTotalBytes = 16 * 1024 * 1024

type ClusterNodeLogSearchResult struct {
	NodeID   uint   `json:"node_id"`
	HostID   uint   `json:"host_id"`
	HostName string `json:"host_name"`
	HostIP   string `json:"host_ip"`
	Role     string `json:"role"`
	Logs     string `json:"logs,omitempty"`
	Error    string `json:"error,omitempty"`
}

type ClusterNodeLogSearchData struct {
	Results []ClusterNodeLogSearchResult `json:"results"`
}

func (s *Service) SearchClusterNodeLogs(ctx context.Context, clusterID uint, req *GetNodeLogsRequest) (*ClusterNodeLogSearchData, error) {
	if err := validateNodeLogRequest(req); err != nil {
		return nil, err
	}
	clusterObj, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	if clusterObj.IsKubernetes() {
		return nil, fmt.Errorf("%w: %s", ErrInvalidNodeLogRequest, locale.Pick(ctx, "Kubernetes 集群请使用 K8s Pod 日志接口", "Kubernetes clusters must use K8s pod logs"))
	}
	nodes, err := s.GetClusterNodesWithAgentInfo(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	results := make([]ClusterNodeLogSearchResult, len(nodes))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5)
	for index, node := range nodes {
		if node == nil {
			continue
		}
		select {
		case <-ctx.Done():
			break
		case sem <- struct{}{}:
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(index int, node *NodeInfo) {
			defer wg.Done()
			defer func() { <-sem }()
			result := ClusterNodeLogSearchResult{
				NodeID: node.ID, HostID: node.HostID, HostName: node.HostName, HostIP: node.HostIP, Role: string(node.Role),
			}
			logs, getErr := s.GetNodeLogs(ctx, clusterID, node.ID, req)
			if getErr != nil {
				result.Error = audit.RedactText(getErr.Error())
			} else {
				result.Logs = logs
			}
			results[index] = result
		}(index, node)
	}
	wg.Wait()
	if ctx.Err() != nil && len(nodes) > 0 {
		return nil, ctx.Err()
	}
	filtered := make([]ClusterNodeLogSearchResult, 0, len(results))
	for _, result := range results {
		if result.NodeID == 0 && result.HostID == 0 {
			continue
		}
		filtered = append(filtered, result)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].HostName == filtered[j].HostName {
			return filtered[i].NodeID < filtered[j].NodeID
		}
		return strings.Compare(filtered[i].HostName, filtered[j].HostName) < 0
	})
	totalBytes := 0
	for i := range filtered {
		remaining := maxClusterLogSearchTotalBytes - totalBytes
		if remaining <= 0 {
			filtered[i].Logs = ""
			if filtered[i].Error == "" {
				filtered[i].Error = "truncated: total cluster log search response exceeded 16 MiB"
			}
			continue
		}
		if len(filtered[i].Logs) > remaining {
			filtered[i].Logs = filtered[i].Logs[:remaining] + "\n... [truncated: response exceeded 16 MiB]"
			totalBytes = maxClusterLogSearchTotalBytes
		} else {
			totalBytes += len(filtered[i].Logs)
		}
	}
	return &ClusterNodeLogSearchData{Results: filtered}, nil
}
