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

package k8s

import "strings"

type ProxyCloneTarget struct {
	Kind string
	Name string
}

type CompanionProxySpec struct {
	HostID            uint            `json:"host_id"`
	Namespace         string          `json:"namespace"`
	AccessMode        AccessMode      `json:"access_mode"`
	ExternalBaseURL   string          `json:"external_base_url,omitempty"`
	STXCallbackURL    string          `json:"stx_callback_url,omitempty"`
	Version           string          `json:"version,omitempty"`
	Image             string          `json:"image,omitempty"`
	ImagePullPolicy   string          `json:"image_pull_policy,omitempty"`
	ImagePullStrategy string          `json:"image_pull_strategy,omitempty"`
	ImagePullSecrets  []string          `json:"image_pull_secrets,omitempty"`
	ServiceAccount    string            `json:"service_account,omitempty"`
	NodeSelector      map[string]string `json:"node_selector,omitempty"`
	Tolerations       []Toleration      `json:"tolerations,omitempty"`
	JavaProxy         JavaProxyConfig   `json:"java_proxy"`

	CloneWorkloads []ProxyCloneTarget `json:"-"`
	Standalone     bool               `json:"-"`
}

func (s *CompanionProxySpec) ApplyDefaults() {
	if s == nil {
		return
	}
	if strings.TrimSpace(s.Namespace) == "" {
		s.Namespace = "default"
	}
	if s.AccessMode == "" {
		s.AccessMode = AccessModeInCluster
	}
	if strings.TrimSpace(s.ImagePullPolicy) == "" {
		s.ImagePullPolicy = "IfNotPresent"
	}
	s.ImagePullStrategy = NormalizeImagePullStrategy(s.ImagePullStrategy)
	if s.JavaProxy.Mode == "" {
		s.JavaProxy.Mode = JavaProxyModeManaged
	}
	if s.JavaProxy.Port <= 0 {
		s.JavaProxy.Port = 18080
	}
	if strings.TrimSpace(s.JavaProxy.JVMOpts) == "" {
		s.JavaProxy.JVMOpts = "-Xms64m -Xmx512m"
	}
}

func (s *CompanionProxySpec) Clone() *CompanionProxySpec {
	if s == nil {
		return nil
	}
	cp := *s
	if len(s.ImagePullSecrets) > 0 {
		cp.ImagePullSecrets = append([]string(nil), s.ImagePullSecrets...)
	}
	cp.NodeSelector = cloneStringMap(s.NodeSelector)
	cp.Tolerations = cloneTolerationSlice(s.Tolerations)
	if len(s.CloneWorkloads) > 0 {
		cp.CloneWorkloads = append([]ProxyCloneTarget(nil), s.CloneWorkloads...)
	}
	return &cp
}

func (c *SessionConfig) CompanionProxySpec() *CompanionProxySpec {
	if c == nil {
		return nil
	}
	var targets []ProxyCloneTarget
	if c.IsHybrid() {
		if strings.TrimSpace(c.HybridWorkloadName) != "" {
			kind := strings.TrimSpace(c.MasterWorkloadKind)
			if kind == "" {
				kind = "StatefulSet"
			}
			targets = []ProxyCloneTarget{{Kind: kind, Name: c.HybridWorkloadName}}
		}
	} else {
		if strings.TrimSpace(c.MasterWorkloadName) != "" {
			targets = append(targets, ProxyCloneTarget{Kind: c.MasterWorkloadKind, Name: c.MasterWorkloadName})
		}
		if strings.TrimSpace(c.WorkerWorkloadName) != "" {
			targets = append(targets, ProxyCloneTarget{Kind: c.WorkerWorkloadKind, Name: c.WorkerWorkloadName})
		}
	}
	proxyRole := "master"
	if c.IsHybrid() {
		proxyRole = "hybrid"
	}
	spec := &CompanionProxySpec{
		HostID:            c.HostID,
		Namespace:         c.Namespace,
		AccessMode:        c.AccessMode,
		ExternalBaseURL:   c.ExternalBaseURL,
		STXCallbackURL:    c.STXCallbackURL,
		Version:           c.Version,
		Image:             c.Image,
		ImagePullPolicy:   c.ImagePullPolicy,
		ImagePullStrategy: c.ImagePullStrategy,
		ImagePullSecrets:  append([]string(nil), c.ImagePullSecrets...),
		ServiceAccount:    c.ServiceAccount,
		NodeSelector:      c.EffectiveNodeSelectorForRole(proxyRole),
		Tolerations:       c.EffectiveTolerationSpecsForRole(proxyRole),
		JavaProxy:         c.JavaProxy,
		CloneWorkloads:    targets,
		Standalone:        len(targets) == 0,
	}
	spec.ApplyDefaults()
	return spec
}

func (c *ApplicationTemplateConfig) CompanionProxySpec() *CompanionProxySpec {
	if c == nil {
		return nil
	}
	spec := &CompanionProxySpec{
		HostID:            c.HostID,
		Namespace:         c.Namespace,
		AccessMode:        c.AccessMode,
		ExternalBaseURL:   c.ExternalBaseURL,
		STXCallbackURL:    c.STXCallbackURL,
		Version:           c.Version,
		Image:             c.Image,
		ImagePullPolicy:   c.ImagePullPolicy,
		ImagePullStrategy: c.ImagePullStrategy,
		ImagePullSecrets:  append([]string(nil), c.ImagePullSecrets...),
		ServiceAccount:    c.ServiceAccount,
		NodeSelector:      cloneStringMap(NormalizeNodeSelector(c.MasterNodeSelector)),
		Tolerations:       NormalizeTolerations(c.MasterTolerations),
		JavaProxy:         c.JavaProxy,
		Standalone:        true,
	}
	spec.ApplyDefaults()
	return spec
}
