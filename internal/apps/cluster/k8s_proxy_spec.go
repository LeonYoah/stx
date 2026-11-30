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
	"errors"
	"strings"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

func (c *Cluster) K8sCompanionProxyConfig() *k8s.CompanionProxySpec {
	if c == nil || !c.IsKubernetes() {
		return nil
	}
	switch {
	case infra.IsK8sSession(c.InfraType):
		cfg := c.K8sSessionConfig()
		if cfg == nil {
			return nil
		}
		return cfg.CompanionProxySpec()

	case c.IsK8sAppTemplate():
		appCfg := c.K8sApplicationConfig()
		legacyCfg := parseLegacyK8sSessionConfig(c.Config)
		if appCfg == nil {
			if legacyCfg == nil {
				return nil
			}
			spec := legacyCfg.CompanionProxySpec()
			spec.CloneWorkloads = nil
			spec.Standalone = true
			return spec
		}
		spec := appCfg.CompanionProxySpec()
		if legacyCfg != nil {
			if strings.TrimSpace(spec.STXCallbackURL) == "" && strings.TrimSpace(legacyCfg.STXCallbackURL) != "" {
				spec.STXCallbackURL = strings.TrimSpace(legacyCfg.STXCallbackURL)
			}
			if strings.TrimSpace(spec.ExternalBaseURL) == "" && strings.TrimSpace(legacyCfg.ExternalBaseURL) != "" {
				spec.ExternalBaseURL = strings.TrimSpace(legacyCfg.ExternalBaseURL)
			}
			if len(spec.ImagePullSecrets) == 0 && len(legacyCfg.ImagePullSecrets) > 0 {
				spec.ImagePullSecrets = append([]string(nil), legacyCfg.ImagePullSecrets...)
			}
			if strings.TrimSpace(spec.JavaProxy.ExternalURL) == "" && strings.TrimSpace(legacyCfg.JavaProxy.ExternalURL) != "" {
				spec.JavaProxy.ExternalURL = strings.TrimSpace(legacyCfg.JavaProxy.ExternalURL)
			}
			if spec.JavaProxy.NodePort == 0 && legacyCfg.JavaProxy.NodePort > 0 {
				spec.JavaProxy.NodePort = legacyCfg.JavaProxy.NodePort
			}
			if spec.JavaProxy.DeploymentName == "" && legacyCfg.JavaProxy.DeploymentName != "" {
				spec.JavaProxy.DeploymentName = legacyCfg.JavaProxy.DeploymentName
			}
			if spec.JavaProxy.ServiceName == "" && legacyCfg.JavaProxy.ServiceName != "" {
				spec.JavaProxy.ServiceName = legacyCfg.JavaProxy.ServiceName
			}
		}
		if spec.HostID == 0 && c.K8sHostID != nil {
			spec.HostID = *c.K8sHostID
		}
		spec.ApplyDefaults()
		return spec

	case c.IsK8sAppInstance():
		meta := c.K8sApplicationInstanceInfo()
		legacyCfg := parseLegacyK8sSessionConfig(c.Config)
		var reuseClusterID uint
		if c.ParentClusterID != nil && *c.ParentClusterID > 0 {
			reuseClusterID = *c.ParentClusterID
		} else if meta != nil && meta.TemplateID > 0 {
			reuseClusterID = meta.TemplateID
		} else if legacyCfg != nil && legacyCfg.JavaProxy.ReuseClusterID > 0 {
			reuseClusterID = legacyCfg.JavaProxy.ReuseClusterID
		}
		var hostID uint
		var ns string
		var accessMode k8s.AccessMode
		if meta != nil {
			hostID = meta.HostID
			ns = strings.TrimSpace(meta.Namespace)
			accessMode = k8s.AccessMode(strings.TrimSpace(meta.AccessMode))
		}
		if hostID == 0 && c.K8sHostID != nil {
			hostID = *c.K8sHostID
		}
		if legacyCfg != nil {
			if hostID == 0 {
				hostID = legacyCfg.HostID
			}
			if ns == "" {
				ns = strings.TrimSpace(legacyCfg.Namespace)
			}
			if accessMode == "" {
				accessMode = legacyCfg.AccessMode
			}
		}
		if hostID == 0 && reuseClusterID == 0 {
			return nil
		}
		spec := &k8s.CompanionProxySpec{
			HostID:     hostID,
			Namespace:  ns,
			AccessMode: accessMode,
			JavaProxy: k8s.JavaProxyConfig{
				Mode:           k8s.JavaProxyModeReuseCluster,
				ReuseClusterID: reuseClusterID,
			},
			Standalone: true,
		}
		spec.ApplyDefaults()
		return spec

	default:
		return nil
	}
}

func parseLegacyK8sSessionConfig(cfg ClusterConfig) *k8s.SessionConfig {
	if cfg == nil {
		return nil
	}
	raw, ok := cfg["kubernetes"]
	if !ok || raw == nil {
		return nil
	}
	parsed, err := k8s.ParseSessionConfig(raw)
	if err != nil {
		return nil
	}
	return parsed
}

func (s *Service) ResolveK8sCompanionProxyTarget(ctx context.Context, cluster *Cluster) (*k8s.CompanionProxySpec, string, error) {
	if cluster == nil {
		return nil, "", errors.New("cluster: cluster is nil")
	}
	spec := cluster.K8sCompanionProxyConfig()
	if spec == nil {
		return nil, "", errors.New("cluster: k8s companion proxy config missing")
	}
	targetSpec := spec.Clone()
	targetCode := cluster.EffectiveClusterCode()
	if spec.JavaProxy.Mode == k8s.JavaProxyModeReuseCluster && spec.JavaProxy.ReuseClusterID > 0 && spec.JavaProxy.ReuseClusterID != cluster.ID && s.repo != nil {
		if reuse, err := s.repo.GetByID(ctx, spec.JavaProxy.ReuseClusterID, false); err == nil && reuse != nil {
			if reuseSpec := reuse.K8sCompanionProxyConfig(); reuseSpec != nil {
				targetSpec = reuseSpec.Clone()
				targetCode = reuse.EffectiveClusterCode()
			}
		}
	}
	targetSpec.ApplyDefaults()
	return targetSpec, targetCode, nil
}

func (s *Service) ResolveK8sCompanionProxyEndpoint(ctx context.Context, cluster *Cluster) (string, *k8s.Transport, error) {
	if s.k8sManager == nil {
		return "", nil, errors.New("cluster: k8s dependencies missing")
	}
	targetSpec, targetCode, err := s.ResolveK8sCompanionProxyTarget(ctx, cluster)
	if err != nil {
		return "", nil, err
	}
	baseURL, err := k8s.ResolveCompanionProxyBaseURL(ctx, s.k8sManager, targetSpec, targetCode)
	if err != nil {
		return "", nil, err
	}
	transport := k8s.NewTransport(s.k8sManager, targetSpec.HostID, targetSpec.Namespace, targetSpec.AccessMode, targetSpec.ExternalBaseURL)
	return baseURL, transport, nil
}
