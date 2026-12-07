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
	"sort"
	"strings"
	"sync"

	"github.com/LeonYoah/stx/internal/apps/audit"
)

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
		wg.Add(1)
		sem <- struct{}{}
		go func(index int, node *NodeInfo) {
			defer wg.Done()
			defer func() { <-sem }()
			result := ClusterNodeLogSearchResult{
				NodeID: node.ID, HostID: node.HostID, HostName: node.HostName, HostIP: node.HostIP, Role: string(node.Role),
			}
			logs, err := s.GetNodeLogs(ctx, clusterID, node.ID, req)
			if err != nil {
				result.Error = audit.RedactText(err.Error())
			} else {
				result.Logs = logs
			}
			results[index] = result
		}(index, node)
	}
	wg.Wait()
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
	return &ClusterNodeLogSearchData{Results: filtered}, nil
}
