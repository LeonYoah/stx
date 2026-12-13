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
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

const k8sProxyReconcilePerClusterTimeout = 30 * time.Second

func (s *Service) ReconcileManagedK8sJavaProxies(ctx context.Context) (updated int, skipped int, failed int, err error) {
	if s == nil || s.repo == nil || s.k8sManager == nil || s.k8sJarLoader == nil {
		return 0, 0, 0, nil
	}
	clusters, _, listErr := s.repo.List(ctx, &ClusterFilter{Scope: ClusterScopeManaged})
	if listErr != nil {
		return 0, 0, 0, fmt.Errorf("cluster: list clusters for k8s java proxy reconcile failed: %w", listErr)
	}
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
	for _, c := range clusters {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return updated, skipped, failed, ctxErr
		}
		if c == nil || c.AutoRegistered {
			continue
		}
		if !infra.IsK8sSession(c.InfraType) && !c.IsK8sAppTemplate() {
			continue
		}
		spec := c.K8sCompanionProxyConfig()
		if spec == nil {
			continue
		}
		mode := spec.JavaProxy.Mode
		if mode != "" && mode != k8s.JavaProxyModeManaged {
			continue
		}
		reconcileSpec := spec.Clone()
		clusterCtx, cancel := context.WithTimeout(ctx, k8sProxyReconcilePerClusterTimeout)
		s.enrichStandaloneProxyPullSecrets(clusterCtx, reconcileSpec)
		epoch := seatunnel.ProxyEpochForVersion(c.Version)
		changed, reconcileErr := proxyMgr.ReconcileProxyJarWithSpec(clusterCtx, reconcileSpec, c.EffectiveClusterCode(), c.ID, epoch)
		cancel()
		if reconcileErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return updated, skipped, failed, ctxErr
			}
			failed++
			logger.WarnF(ctx, "[k8s-proxy-reconcile] reconcile cluster id=%d code=%s namespace=%s epoch=%s failed: %v",
				c.ID, c.EffectiveClusterCode(), reconcileSpec.Namespace, epoch, reconcileErr)
			continue
		}
		if changed {
			updated++
		} else {
			skipped++
		}
	}
	return updated, skipped, failed, nil
}

func (s *Service) ReconcileManagedK8sPreviewSinks(ctx context.Context) (updated int, skipped int, failed int, err error) {
	if s == nil || s.repo == nil || s.k8sManager == nil || s.k8sPreviewSinkJarLoader == nil {
		return 0, 0, 0, nil
	}
	clusters, _, listErr := s.repo.List(ctx, &ClusterFilter{Scope: ClusterScopeManaged})
	if listErr != nil {
		return 0, 0, 0, fmt.Errorf("cluster: list clusters for k8s preview sink reconcile failed: %w", listErr)
	}
	sessionMgr := k8s.NewSessionManager(s.k8sManager)
	for _, c := range clusters {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return updated, skipped, failed, ctxErr
		}
		if c == nil || c.AutoRegistered || !infra.IsK8sSession(c.InfraType) {
			continue
		}
		cfg := c.K8sSessionConfig()
		if cfg == nil || cfg.ManagementSource != k8s.ManagementSourceSTXDeployed {
			continue
		}
		jarBytes, loadErr := s.k8sPreviewSinkJarLoader(c.Version)
		if loadErr != nil {
			failed++
			logger.WarnF(ctx, "[k8s-preview-sink-reconcile] load jar failed cluster id=%d code=%s version=%s: %v",
				c.ID, c.EffectiveClusterCode(), c.Version, loadErr)
			continue
		}
		clusterCtx, cancel := context.WithTimeout(ctx, k8sProxyReconcilePerClusterTimeout)
		changed, reconcileErr := sessionMgr.ReconcileSessionPreviewSinkConfigMap(clusterCtx, cfg, c.EffectiveClusterCode(), c.ID, jarBytes)
		cancel()
		if reconcileErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return updated, skipped, failed, ctxErr
			}
			failed++
			logger.WarnF(ctx, "[k8s-preview-sink-reconcile] reconcile cluster id=%d code=%s namespace=%s failed: %v",
				c.ID, c.EffectiveClusterCode(), cfg.Namespace, reconcileErr)
			continue
		}
		if changed {
			updated++
		} else {
			skipped++
		}
	}
	return updated, skipped, failed, nil
}
