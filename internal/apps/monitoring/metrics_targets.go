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
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/pkg/embedts"
)

const scrapeJobName = "seatunnel_engine_http"

func (s *Service) ScrapeTargets(ctx context.Context) ([]embedts.ScrapeTarget, error) {
	targets, err := s.collectManagedMetricsTargets(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]embedts.ScrapeTarget, 0, len(targets))
	for _, item := range targets {
		if item == nil {
			continue
		}
		clusterName := strings.TrimSpace(item.ClusterName)
		if clusterName == "" {
			clusterName = "unknown"
		}
		env := strings.TrimSpace(item.Env)
		if env == "" {
			env = "unknown"
		}
		clusterID := strconv.FormatUint(uint64(item.ClusterID), 10)
		if item.ClusterID == 0 {
			clusterID = "static"
		}
		out = append(out, embedts.ScrapeTarget{
			URL:       item.ProbeURL,
			Route:     item.Route,
			Transport: item.Transport,
			Labels: map[string]string{
				"job":          scrapeJobName,
				"instance":     item.Target,
				"cluster":      clusterName,
				"cluster_name": clusterName,
				"cluster_id":   clusterID,
				"env":          env,
			},
		})
	}
	return out, nil
}
