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

package monitoring

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

const (
	AuditEnvironmentContextKey = "monitoring_audit_environment"
	monitoringEnvFilterUnset   = "unset"
)

var (
	ErrClusterRuleClusterNotFound = errors.New("cluster not found")
	monitoringEnvOrder            = []string{"dev", "test", "prod"}
)

func normalizeClusterEnvironment(raw string) string {
	parsed, err := environment.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed
}

func parseRuleOverrideEnvironment(raw string) (string, error) {
	parsed, err := environment.Parse(raw)
	if err != nil || parsed == "" {
		return "", ErrClusterRuleInvalidEnvironment
	}
	return parsed, nil
}

func parseMonitoringEnvironmentFilter(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", nil
	}
	if trimmed == monitoringEnvFilterUnset {
		return monitoringEnvFilterUnset, nil
	}
	parsed, err := environment.Parse(raw)
	if err != nil || parsed == "" {
		return "", ErrInvalidMonitoringEnvironment
	}
	return parsed, nil
}

func monitoringEnvLabelZH(env string) string {
	switch normalizeClusterEnvironment(env) {
	case "prod":
		return "生产"
	case "test":
		return "测试"
	case "dev":
		return "开发"
	default:
		return ""
	}
}

func monitoringEnvPrefix(env string) string {
	label := monitoringEnvLabelZH(env)
	if label == "" {
		return ""
	}
	return "[" + label + "]"
}

func prependEnvPrefixToTitle(title, env string) string {
	prefix := monitoringEnvPrefix(env)
	if prefix == "" || strings.HasPrefix(title, prefix) {
		return title
	}
	return prefix + title
}

func insertEnvFieldAfterCluster(fields []localAlertMessageField, env string) []localAlertMessageField {
	label := monitoringEnvLabelZH(env)
	if label == "" || len(fields) == 0 {
		return fields
	}
	envField := localAlertMessageField{Label: "环境", Value: label}
	for i, field := range fields {
		if field.Label != "集群" {
			continue
		}
		if i+1 < len(fields) && fields[i+1].Label == "环境" {
			return fields
		}
		out := make([]localAlertMessageField, 0, len(fields)+1)
		out = append(out, fields[:i+1]...)
		out = append(out, envField)
		out = append(out, fields[i+1:]...)
		return out
	}
	return fields
}

func resolveClusterEnvironmentFromMap(envMap map[uint]string, rawClusterID string) string {
	if len(envMap) == 0 {
		return ""
	}
	clusterID, err := strconv.ParseUint(strings.TrimSpace(rawClusterID), 10, 32)
	if err != nil || clusterID == 0 {
		return ""
	}
	return envMap[uint(clusterID)]
}

func (s *Service) listClusterEnvironments(ctx context.Context) map[uint]string {
	envs := map[uint]string{}
	if s == nil || s.clusterService == nil {
		return envs
	}
	const pageSize = 1000
	for page := 1; ; page++ {
		clusters, total, err := s.clusterService.List(ctx, &clusterapp.ClusterFilter{Page: page, PageSize: pageSize})
		if err != nil {
			return envs
		}
		for _, item := range clusters {
			if item == nil {
				continue
			}
			envs[item.ID] = normalizeClusterEnvironment(item.Environment)
		}
		if len(clusters) < pageSize || int64(page*pageSize) >= total {
			break
		}
	}
	return envs
}

func (s *Service) resolveClusterEnvironment(ctx context.Context, clusterID uint) string {
	if s == nil || s.clusterService == nil || clusterID == 0 {
		return ""
	}
	item, err := s.clusterService.Get(ctx, clusterID)
	if err != nil || item == nil {
		return ""
	}
	return normalizeClusterEnvironment(item.Environment)
}

func (s *Service) resolveClusterEnvironmentStrict(ctx context.Context, clusterID uint) (string, error) {
	if s == nil || s.clusterService == nil {
		return "", nil
	}
	item, err := s.clusterService.Get(ctx, clusterID)
	if err != nil {
		if errors.Is(err, clusterapp.ErrClusterNotFound) {
			return "", ErrClusterRuleClusterNotFound
		}
		return "", err
	}
	if item == nil {
		return "", ErrClusterRuleClusterNotFound
	}
	return normalizeClusterEnvironment(item.Environment), nil
}

func (s *Service) resolveClusterEnvironmentByIDString(ctx context.Context, rawID string) string {
	clusterID, err := strconv.ParseUint(strings.TrimSpace(rawID), 10, 32)
	if err != nil || clusterID == 0 {
		return ""
	}
	return s.resolveClusterEnvironment(ctx, uint(clusterID))
}

func clusterIDsForEnvironmentFilter(envMap map[uint]string, filterEnv string) ([]string, []string) {
	if filterEnv == "" {
		return nil, nil
	}
	if filterEnv == monitoringEnvFilterUnset {
		assigned := make([]string, 0, len(envMap))
		for id, env := range envMap {
			if env != "" {
				assigned = append(assigned, strconv.FormatUint(uint64(id), 10))
			}
		}
		return nil, assigned
	}
	matched := make([]string, 0, len(envMap))
	for id, env := range envMap {
		if env == filterEnv {
			matched = append(matched, strconv.FormatUint(uint64(id), 10))
		}
	}
	return matched, nil
}

func matchesMonitoringEnvironmentFilter(itemEnv, filterEnv string) bool {
	if filterEnv == "" {
		return true
	}
	if filterEnv == monitoringEnvFilterUnset {
		return itemEnv == ""
	}
	return itemEnv == filterEnv
}

func isAdminUser(c *gin.Context) bool {
	user := auth.GetUserFromContext(c)
	return user != nil && user.IsAdmin
}

func requireProdAdmin(c *gin.Context, zhMsg, enMsg string) bool {
	if environment.CanManageProdEnv(isAdminUser(c)) {
		return true
	}
	c.JSON(http.StatusForbidden, Response{
		ErrorMsg: locale.Pick(c.Request.Context(), zhMsg, enMsg),
	})
	return false
}

func setAuditEnvironment(c *gin.Context, env string) {
	if c == nil {
		return
	}
	if normalized := normalizeClusterEnvironment(env); normalized != "" {
		c.Set(AuditEnvironmentContextKey, normalized)
	}
}
