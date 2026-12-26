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

package diagnostics

import (
	"context"
	"fmt"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

type clusterDisplayMeta struct {
	Name        string
	Environment string
}

func normalizeClusterEnvironment(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if parsed, err := environment.Parse(trimmed); err == nil {
		return parsed
	}
	return strings.ToLower(trimmed)
}

func parseDiagnosticsEnvironmentFilter(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", true
	}
	if trimmed == "unset" {
		return "unset", true
	}
	parsed, err := environment.Parse(trimmed)
	if err != nil || parsed == "" {
		return "", false
	}
	return parsed, true
}

func matchesEnvironmentFilter(rawEnv, filter string) bool {
	if filter == "" {
		return true
	}
	normalized := normalizeClusterEnvironment(rawEnv)
	if filter == "unset" {
		return normalized == ""
	}
	return normalized == filter
}

func invalidEnvironmentFilterMessage(c *gin.Context) string {
	return locale.Pick(c.Request.Context(),
		"无效的环境筛选参数，仅支持 dev、test、prod 或 unset",
		"Invalid environment filter, use dev, test, prod or unset")
}

func invalidAutoPolicyEnvironmentError(ctx context.Context) error {
	return fmt.Errorf("%w: %s", ErrInvalidAutoPolicyRequest, locale.Pick(ctx,
		"无效的环境参数，仅支持 dev、test、prod 或留空",
		"Invalid environment: use dev, test, prod or leave empty"))
}

func autoPolicyScopeConflictError(ctx context.Context) error {
	return fmt.Errorf("%w: %s", ErrInvalidAutoPolicyRequest, locale.Pick(ctx,
		"不能同时指定集群和环境作用域",
		"Cannot specify both cluster_id and environment"))
}

func parseAutoPolicyEnvironment(ctx context.Context, raw string) (string, error) {
	parsed, err := environment.Parse(raw)
	if err != nil {
		return "", invalidAutoPolicyEnvironmentError(ctx)
	}
	return parsed, nil
}

func isAdminUser(c *gin.Context) bool {
	user := auth.GetUserFromContext(c)
	return user != nil && user.IsAdmin
}

func uintSliceContains(values []uint, target uint) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (s *Service) resolveClusterMetaMap(ctx context.Context, clusterIDs []uint) map[uint]clusterDisplayMeta {
	out := make(map[uint]clusterDisplayMeta)
	if s == nil || s.clusterService == nil || len(clusterIDs) == 0 {
		return out
	}
	if batch, ok := s.clusterService.(batchClusterReader); ok {
		clusters, err := batch.GetByIDs(ctx, clusterIDs)
		if err == nil {
			for id, c := range clusters {
				if c != nil {
					out[id] = clusterDisplayMeta{
						Name:        c.Name,
						Environment: normalizeClusterEnvironment(c.Environment),
					}
				}
			}
			return out
		}
	}
	seen := make(map[uint]struct{}, len(clusterIDs))
	for _, id := range clusterIDs {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if c, err := s.clusterService.Get(ctx, id); err == nil && c != nil {
			out[id] = clusterDisplayMeta{
				Name:        c.Name,
				Environment: normalizeClusterEnvironment(c.Environment),
			}
		}
	}
	return out
}

func (s *Service) resolveClusterEnvironmentsMap(ctx context.Context, clusterIDs []uint) map[uint]string {
	meta := s.resolveClusterMetaMap(ctx, clusterIDs)
	out := make(map[uint]string, len(meta))
	for id, item := range meta {
		if item.Environment != "" {
			out[id] = item.Environment
		}
	}
	return out
}

func (s *Service) resolveClusterEnvironment(ctx context.Context, clusterID uint) string {
	if s == nil || s.clusterService == nil || clusterID == 0 {
		return ""
	}
	info, err := s.clusterService.Get(ctx, clusterID)
	if err != nil || info == nil {
		return ""
	}
	return normalizeClusterEnvironment(info.Environment)
}

func (s *Service) resolveClusterIDsForEnvironment(ctx context.Context, envFilter string) ([]uint, error) {
	if envFilter == "" {
		return nil, nil
	}
	matched := make([]uint, 0)
	if s == nil || s.clusterService == nil {
		return matched, nil
	}
	page := 1
	const pageSize = 1000
	var fetched int64
	for {
		clusters, total, err := s.clusterService.List(ctx, &cluster.ClusterFilter{Page: page, PageSize: pageSize})
		if err != nil {
			return nil, err
		}
		for _, item := range clusters {
			if item == nil || item.ID == 0 {
				continue
			}
			if matchesEnvironmentFilter(item.Environment, envFilter) {
				matched = append(matched, item.ID)
			}
		}
		fetched += int64(len(clusters))
		if len(clusters) == 0 || fetched >= total {
			break
		}
		page++
	}
	return matched, nil
}

func (s *Service) resolveAutoPolicyAuditEnvironment(ctx context.Context, clusterID uint, policyEnv string) string {
	if clusterID == 0 {
		return normalizeClusterEnvironment(policyEnv)
	}
	return s.resolveClusterEnvironment(ctx, clusterID)
}

func (s *Service) autoPolicyScopeTouchesProd(ctx context.Context, clusterID uint, policyEnv string) bool {
	if clusterID == 0 {
		normalized := normalizeClusterEnvironment(policyEnv)
		return normalized == "" || normalized == "prod"
	}
	if s == nil || s.clusterService == nil {
		return true
	}
	info, err := s.clusterService.Get(ctx, clusterID)
	if err != nil || info == nil {
		return true
	}
	return normalizeClusterEnvironment(info.Environment) == "prod"
}

func clusterIDsOfGroups(groups []*SeatunnelErrorGroup) []uint {
	seen := make(map[uint]struct{}, len(groups))
	ids := make([]uint, 0, len(groups))
	for _, g := range groups {
		if g != nil && g.LastClusterID > 0 {
			if _, ok := seen[g.LastClusterID]; !ok {
				seen[g.LastClusterID] = struct{}{}
				ids = append(ids, g.LastClusterID)
			}
		}
	}
	return ids
}

func clusterIDsOfEvents(events []*SeatunnelErrorEvent) []uint {
	seen := make(map[uint]struct{}, len(events))
	ids := make([]uint, 0, len(events))
	for _, e := range events {
		if e != nil && e.ClusterID > 0 {
			if _, ok := seen[e.ClusterID]; !ok {
				seen[e.ClusterID] = struct{}{}
				ids = append(ids, e.ClusterID)
			}
		}
	}
	return ids
}

func clusterIDsOfTasks(tasks []*DiagnosticTaskSummary) []uint {
	seen := make(map[uint]struct{}, len(tasks))
	ids := make([]uint, 0, len(tasks))
	for _, task := range tasks {
		if task != nil && task.ClusterID > 0 {
			if _, ok := seen[task.ClusterID]; !ok {
				seen[task.ClusterID] = struct{}{}
				ids = append(ids, task.ClusterID)
			}
		}
	}
	return ids
}

func clusterIDsOfPolicies(policies []*InspectionAutoPolicy) []uint {
	seen := make(map[uint]struct{}, len(policies))
	ids := make([]uint, 0, len(policies))
	for _, policy := range policies {
		if policy != nil && policy.ClusterID > 0 {
			if _, ok := seen[policy.ClusterID]; !ok {
				seen[policy.ClusterID] = struct{}{}
				ids = append(ids, policy.ClusterID)
			}
		}
	}
	return ids
}
