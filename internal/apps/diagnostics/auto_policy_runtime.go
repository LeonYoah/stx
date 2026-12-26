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
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const autoPolicyEvaluationInterval = time.Minute

const inspectionCleanupSweepInterval = 10 * time.Minute

func (s *Service) StartAutoPolicyRuntime(ctx context.Context) {
	if s == nil || s.policyChecker == nil || s.clusterService == nil {
		return
	}

	s.autoPolicyRuntime.Do(func() {
		go func() {
			ticker := time.NewTicker(autoPolicyEvaluationInterval)
			defer ticker.Stop()

			for {
				s.runAutoPolicyEvaluationRound(ctx, timex.Now())

				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	})
}

func (s *Service) runAutoPolicyEvaluationRound(ctx context.Context, now time.Time) {
	if s == nil || s.policyChecker == nil || s.clusterService == nil {
		return
	}

	if s.repo != nil {
		enabledPolicies, err := s.repo.ListAllEnabledPolicies(ctx)
		if err != nil {
			logger.WarnF(ctx, "[DiagnosticsAutoPolicy] list enabled policies failed: %v", err)
		} else if len(enabledPolicies) > 0 {
			hasGlobal := false
			targetedEnvs := make(map[string]struct{})
			targetedClusters := make(map[uint]struct{}, len(enabledPolicies))
			for _, p := range enabledPolicies {
				if p == nil {
					continue
				}
				if p.ClusterID == 0 {
					env := normalizeClusterEnvironment(p.Environment)
					if env == "" {
						hasGlobal = true
						break
					}
					targetedEnvs[env] = struct{}{}
					continue
				}
				targetedClusters[p.ClusterID] = struct{}{}
			}
			clusters, _, err := s.clusterService.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
			if err != nil {
				logger.WarnF(ctx, "[DiagnosticsAutoPolicy] list clusters failed: %v", err)
			} else {
				for _, item := range clusters {
					if item == nil || item.ID == 0 {
						continue
					}
					if !hasGlobal {
						_, clusterTargeted := targetedClusters[item.ID]
						_, envTargeted := targetedEnvs[normalizeClusterEnvironment(item.Environment)]
						if !clusterTargeted && !envTargeted {
							continue
						}
					}
					if err := s.policyChecker.CheckScheduledPolicies(ctx, item.ID, now); err != nil {
						logger.WarnF(ctx, "[DiagnosticsAutoPolicy] scheduled evaluation failed: cluster_id=%d err=%v", item.ID, err)
					}
					if err := s.policyChecker.CheckAlertFiringPolicies(ctx, item.ID, now); err != nil {
						logger.WarnF(ctx, "[DiagnosticsAutoPolicy] alert-firing evaluation failed: cluster_id=%d err=%v", item.ID, err)
					}
				}
			}
		}
	}

	if s.inspectionCleanupLastSweep.IsZero() || now.Sub(s.inspectionCleanupLastSweep) >= inspectionCleanupSweepInterval {
		s.inspectionCleanupLastSweep = now
		s.sweepExpiredInspectionReports(ctx, now)
	}
}
