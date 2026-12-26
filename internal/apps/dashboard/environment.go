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

package dashboard

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

const environmentUnset = "unset"

var ErrInvalidEnvironment = errors.New("dashboard: invalid environment")

type dashboardClusterLister interface {
	List(ctx context.Context, filter *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error)
}

func parseEnvironmentQuery(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", nil
	}
	if trimmed == environmentUnset {
		return environmentUnset, nil
	}
	parsed, err := environment.Parse(raw)
	if err != nil {
		return "", ErrInvalidEnvironment
	}
	return parsed, nil
}

func invalidEnvironmentMessage(ctx context.Context) string {
	return locale.Pick(
		ctx,
		"无效的 environment 参数：仅支持 dev、test、prod、unset 或留空",
		"Invalid environment parameter: use dev, test, prod, unset, or empty",
	)
}

func normalizeStoredEnvironment(raw string) string {
	parsed, err := environment.Parse(raw)
	if err == nil {
		return parsed
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

func matchesEnvironment(entityEnv, filterEnv string) bool {
	if filterEnv == "" {
		return true
	}
	norm := normalizeStoredEnvironment(entityEnv)
	if filterEnv == environmentUnset {
		return norm == ""
	}
	return norm == filterEnv
}

func environmentPriority(env string) int {
	switch normalizeStoredEnvironment(env) {
	case "prod":
		return 0
	case "test":
		return 1
	case "dev":
		return 2
	default:
		return 3
	}
}

func appendLabelSelector(base, extra string) string {
	if base == "" {
		return extra
	}
	if extra == "" {
		return base
	}
	return base + "," + extra
}

func clusterSelectorForIDs(ids []uint) string {
	if len(ids) == 0 {
		return ""
	}
	unique := make([]uint, 0, len(ids))
	seen := make(map[uint]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return ""
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i] < unique[j] })
	if len(unique) == 1 {
		return fmt.Sprintf(`cluster_id=%s`, strconv.Quote(strconv.FormatUint(uint64(unique[0]), 10)))
	}
	parts := make([]string, len(unique))
	for i, id := range unique {
		parts[i] = strconv.FormatUint(uint64(id), 10)
	}
	return fmt.Sprintf(`cluster_id=~%s`, strconv.Quote(strings.Join(parts, "|")))
}

func loadClusterEnvMap(ctx context.Context, source dashboardClusterLister) (map[uint]string, bool, error) {
	var (
		items []*cluster.Cluster
		err   error
	)
	if source != nil {
		items, _, err = source.List(ctx, &cluster.ClusterFilter{Scope: cluster.ClusterScopeAll, Page: 1, PageSize: 1000})
		if err != nil {
			return nil, false, err
		}
	} else {
		database := db.GetDB(ctx)
		if database == nil {
			return map[uint]string{}, false, nil
		}
		items, _, err = cluster.NewRepository(database).List(ctx, &cluster.ClusterFilter{Scope: cluster.ClusterScopeAll, Page: 1, PageSize: 1000})
		if err != nil {
			return nil, false, err
		}
	}
	envs := make(map[uint]string, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		envs[item.ID] = normalizeStoredEnvironment(item.Environment)
	}
	return envs, true, nil
}

func matchingClusterIDs(clusterEnvByID map[uint]string, envFilter string) []uint {
	ids := make([]uint, 0, len(clusterEnvByID))
	for id, env := range clusterEnvByID {
		if matchesEnvironment(env, envFilter) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		pi, pj := environmentPriority(clusterEnvByID[ids[i]]), environmentPriority(clusterEnvByID[ids[j]])
		if pi != pj {
			return pi < pj
		}
		return ids[i] < ids[j]
	})
	return ids
}
