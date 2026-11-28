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

package sync

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	gosync "sync"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

const (
	defaultAppMasterPort           = 5801
	appEndpointProbeDialTimeout    = 500 * time.Millisecond
	appEndpointProbeRequestTimeout = 1500 * time.Millisecond
	appEndpointProbeCacheTTL       = 30 * time.Second
	appEndpointProbeCacheMaxSize   = 512
)

type appEndpointProbeResult struct {
	reachable  bool
	statusCode int
}

type appEndpointProbeFunc func(ctx context.Context, rt http.RoundTripper, targetURL string) appEndpointProbeResult

type appEndpointCacheEntry struct {
	apiMode   string
	expiresAt time.Time
}

type appEndpointProber struct {
	mu    gosync.Mutex
	cache map[string]appEndpointCacheEntry
	probe appEndpointProbeFunc
	now   func() time.Time
}

func (p *appEndpointProber) clock() time.Time {
	if p != nil && p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *appEndpointProber) lookup(key string) (string, bool) {
	if p == nil || key == "" {
		return "", false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.cache[key]
	if !ok {
		return "", false
	}
	if !p.clock().Before(entry.expiresAt) {
		delete(p.cache, key)
		return "", false
	}
	return entry.apiMode, true
}

func (p *appEndpointProber) store(key, apiMode string) {
	if p == nil || key == "" || apiMode == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cache == nil {
		p.cache = map[string]appEndpointCacheEntry{}
	}
	now := p.clock()
	if len(p.cache) >= appEndpointProbeCacheMaxSize {
		for k, entry := range p.cache {
			if !now.Before(entry.expiresAt) {
				delete(p.cache, k)
			}
		}
		if len(p.cache) >= appEndpointProbeCacheMaxSize {
			p.cache = map[string]appEndpointCacheEntry{}
		}
	}
	p.cache[key] = appEndpointCacheEntry{
		apiMode:   apiMode,
		expiresAt: now.Add(appEndpointProbeCacheTTL),
	}
}

func (p *appEndpointProber) invalidate(key string) {
	if p == nil || key == "" {
		return
	}
	p.mu.Lock()
	delete(p.cache, key)
	p.mu.Unlock()
}

func (p *appEndpointProber) doProbe(ctx context.Context, rt http.RoundTripper, targetURL string) appEndpointProbeResult {
	if p != nil && p.probe != nil {
		return p.probe(ctx, rt, targetURL)
	}
	return defaultAppEndpointProbe(ctx, rt, targetURL)
}

func defaultAppEndpointProbe(ctx context.Context, rt http.RoundTripper, targetURL string) appEndpointProbeResult {
	probeCtx, cancel := context.WithTimeout(ctx, appEndpointProbeRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return appEndpointProbeResult{}
	}
	transport := rt
	if transport == nil {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.DialContext = (&net.Dialer{
			Timeout:   appEndpointProbeDialTimeout,
			KeepAlive: 15 * time.Second,
		}).DialContext
		transport = base
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   appEndpointProbeRequestTimeout,
	}
	resp, err := client.Do(req)
	if err != nil {
		return appEndpointProbeResult{}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return appEndpointProbeResult{reachable: true, statusCode: resp.StatusCode}
}

func mergeEndpointProtocolHints(resolved, snapshot *EngineEndpoint) *EngineEndpoint {
	if resolved == nil {
		return snapshot
	}
	merged := *resolved
	if snapshot != nil {
		if strings.TrimSpace(merged.APIMode) == "" && strings.TrimSpace(snapshot.APIMode) != "" {
			merged.APIMode = strings.TrimSpace(snapshot.APIMode)
		}
		if strings.TrimSpace(merged.ContextPath) == "" && strings.TrimSpace(snapshot.ContextPath) != "" {
			merged.ContextPath = strings.TrimSpace(snapshot.ContextPath)
		}
		if strings.EqualFold(strings.TrimSpace(merged.APIMode), "v1") && strings.TrimSpace(merged.LegacyURL) == "" {
			merged.LegacyURL = strings.TrimSpace(merged.BaseURL)
		}
	}
	return &merged
}

type jobEndpointResolveCache struct {
	tasks        map[uint]*Task
	clusters     map[uint]*EngineEndpoint
	clusterLists map[uint][]*EngineEndpoint
	taskCluster  map[uint]uint
}

func newJobEndpointResolveCache() *jobEndpointResolveCache {
	return &jobEndpointResolveCache{
		tasks:        map[uint]*Task{},
		clusters:     map[uint]*EngineEndpoint{},
		clusterLists: map[uint][]*EngineEndpoint{},
		taskCluster:  map[uint]uint{},
	}
}

func (s *Service) taskDefinitionForJob(ctx context.Context, job *JobInstance, cache *jobEndpointResolveCache) JSONMap {
	if s == nil || s.repo == nil || job == nil || job.TaskID == 0 {
		return nil
	}
	if cache != nil {
		if task, ok := cache.tasks[job.TaskID]; ok {
			if task == nil {
				return nil
			}
			return task.Definition
		}
	}
	task, err := s.repo.GetTaskByID(ctx, job.TaskID)
	if err != nil {
		task = nil
	}
	if cache != nil {
		cache.tasks[job.TaskID] = task
		if task != nil && task.ClusterID > 0 {
			cache.taskCluster[job.TaskID] = task.ClusterID
		}
	}
	if task == nil {
		return nil
	}
	return task.Definition
}

func (s *Service) resolveJobRuntimeEndpoints(ctx context.Context, job *JobInstance) []*EngineEndpoint {
	return s.resolveJobRuntimeEndpointsCached(ctx, job, nil)
}

func (s *Service) resolveJobRuntimeEndpointsCached(ctx context.Context, job *JobInstance, cache *jobEndpointResolveCache) []*EngineEndpoint {
	if job == nil {
		return nil
	}
	if isApplicationJob(job) {
		ep := s.resolveApplicationJobEndpoint(ctx, job, cache)
		if ep == nil {
			return nil
		}
		return []*EngineEndpoint{ep}
	}
	snapshot := endpointFromSubmitSpec(job.SubmitSpec)
	if s != nil && s.runtimeResolver != nil {
		var taskCluster map[uint]uint
		if cache != nil {
			taskCluster = cache.taskCluster
		}
		clusterID := clusterIDForJob(ctx, s, job, taskCluster)
		if clusterID > 0 {
			if clusterObj := s.getClusterByID(ctx, clusterID); clusterObj != nil && !clusterObj.Capabilities().IsSession {
				return nil
			}
			taskDef := s.taskDefinitionForJob(ctx, job, cache)
			if endpointFromTaskDefinition(taskDef) != nil {
				if merged := s.listOrResolveClusterEndpoints(ctx, clusterID, taskDef, snapshot); len(merged) > 0 {
					return merged
				}
			} else if cache != nil {
				if list, ok := cache.clusterLists[clusterID]; ok {
					if merged := mergeEndpointListHints(list, snapshot); len(merged) > 0 {
						return merged
					}
				} else if resolved, ok := cache.clusters[clusterID]; ok {
					if resolved != nil {
						return []*EngineEndpoint{mergeEndpointProtocolHints(resolved, snapshot)}
					}
				} else {
					list := s.fetchClusterEndpointsRaw(ctx, clusterID, nil)
					cache.clusterLists[clusterID] = list
					if len(list) > 0 {
						cache.clusters[clusterID] = list[0]
					} else {
						cache.clusters[clusterID] = nil
					}
					if merged := mergeEndpointListHints(list, snapshot); len(merged) > 0 {
						return merged
					}
				}
			} else if merged := s.listOrResolveClusterEndpoints(ctx, clusterID, nil, snapshot); len(merged) > 0 {
				return merged
			}
		}
	}
	if snapshot != nil {
		return []*EngineEndpoint{snapshot}
	}
	return nil
}

func (s *Service) fetchClusterEndpointsRaw(ctx context.Context, clusterID uint, taskDef JSONMap) []*EngineEndpoint {
	if s == nil || s.runtimeResolver == nil || clusterID == 0 {
		return nil
	}
	if lister, ok := s.runtimeResolver.(ClusterEngineEndpointLister); ok && lister != nil {
		if endpoints, err := lister.ListEngineEndpoints(ctx, clusterID, taskDef); err == nil && len(endpoints) > 0 {
			return endpoints
		}
	}
	if endpoint, err := s.runtimeResolver.ResolveEngineEndpoint(ctx, clusterID, taskDef); err == nil && endpoint != nil {
		return []*EngineEndpoint{endpoint}
	}
	return nil
}

func (s *Service) listOrResolveClusterEndpoints(ctx context.Context, clusterID uint, taskDef JSONMap, snapshot *EngineEndpoint) []*EngineEndpoint {
	return mergeEndpointListHints(s.fetchClusterEndpointsRaw(ctx, clusterID, taskDef), snapshot)
}

func mergeEndpointListHints(endpoints []*EngineEndpoint, snapshot *EngineEndpoint) []*EngineEndpoint {
	if len(endpoints) == 0 {
		return nil
	}
	merged := make([]*EngineEndpoint, 0, len(endpoints))
	for _, ep := range endpoints {
		if m := mergeEndpointProtocolHints(ep, snapshot); m != nil {
			merged = append(merged, m)
		}
	}
	return merged
}

func (s *Service) resolveJobRuntimeEndpoint(ctx context.Context, job *JobInstance) *EngineEndpoint {
	return s.resolveJobRuntimeEndpointCached(ctx, job, nil)
}

func (s *Service) resolveJobRuntimeEndpointCached(ctx context.Context, job *JobInstance, cache *jobEndpointResolveCache) *EngineEndpoint {
	endpoints := s.resolveJobRuntimeEndpointsCached(ctx, job, cache)
	if len(endpoints) == 0 {
		return nil
	}
	return endpoints[0]
}

func (s *Service) resolveJobEngineEndpoint(ctx context.Context, job *JobInstance) *EngineEndpoint {
	return s.resolveJobRuntimeEndpoint(ctx, job)
}

func (s *Service) resolveJobEngineEndpointCached(ctx context.Context, job *JobInstance, cache *jobEndpointResolveCache) *EngineEndpoint {
	return s.resolveJobRuntimeEndpointCached(ctx, job, cache)
}

func (s *Service) resolveApplicationClusters(ctx context.Context, job *JobInstance, cache *jobEndpointResolveCache) (*clusterapp.Cluster, *clusterapp.Cluster) {
	if s == nil || job == nil {
		return nil, nil
	}
	var taskCluster map[uint]uint
	if cache != nil {
		taskCluster = cache.taskCluster
	}
	clusterID := clusterIDForJob(ctx, s, job, taskCluster)
	var template *clusterapp.Cluster
	if clusterID > 0 {
		template = s.getClusterByID(ctx, clusterID)
	}
	var ephemeral *clusterapp.Cluster
	if ephID := uintValue(job.SubmitSpec, submitSpecEphemeralClusterID); ephID > 0 {
		ephemeral = s.getClusterByID(ctx, ephID)
	}
	return template, ephemeral
}

func (s *Service) resolveApplicationJobEndpoint(ctx context.Context, job *JobInstance, cache *jobEndpointResolveCache) *EngineEndpoint {
	if s == nil || job == nil {
		return nil
	}
	template, ephemeral := s.resolveApplicationClusters(ctx, job, cache)
	return resolveApplicationMasterEndpointWithProber(ctx, s.resolveK8sManager(), &s.appEndpointProbe, template, ephemeral, job, "", "")
}

func (s *Service) resolveApplicationJobAccessMode(ctx context.Context, job *JobInstance) k8s.AccessMode {
	template, ephemeral := s.resolveApplicationClusters(ctx, job, nil)
	if template != nil {
		if tplCfg := template.K8sApplicationConfig(); tplCfg != nil && tplCfg.AccessMode == k8s.AccessModeExternal {
			return k8s.AccessModeExternal
		}
	}
	inputs := collectApplicationEndpointInputs(template, ephemeral, job, "", "")
	return inputs.accessMode
}

func (s *Service) hasApplicationRestNodePortService(ctx context.Context, job *JobInstance) bool {
	template, ephemeral := s.resolveApplicationClusters(ctx, job, nil)
	inputs := collectApplicationEndpointInputs(template, ephemeral, job, "", "")
	return inputs.exposeMasterNodePort || strings.TrimSpace(inputs.restNodePortService) != ""
}

type applicationEndpointInputs struct {
	hostID                uint
	namespace             string
	accessMode            k8s.AccessMode
	externalBaseURL       string
	version               string
	image                 string
	httpPort              int
	httpPortSet           bool
	masterPort            int
	enableHazelcastRestV1 bool
	exposeMasterNodePort  bool
	restNodePortService   string
	restNodePortAPIMode   string
	podName               string
	podIP                 string
}

func collectApplicationEndpointInputs(
	template *clusterapp.Cluster,
	ephemeral *clusterapp.Cluster,
	job *JobInstance,
	podNameOverride string,
	podIPOverride string,
) applicationEndpointInputs {
	inputs := applicationEndpointInputs{
		podName: strings.TrimSpace(podNameOverride),
		podIP:   strings.TrimSpace(podIPOverride),
	}
	if template != nil {
		inputs.version = strings.TrimSpace(template.Version)
		if tplCfg := template.K8sApplicationConfig(); tplCfg != nil {
			inputs.hostID = tplCfg.HostID
			inputs.namespace = strings.TrimSpace(tplCfg.Namespace)
			inputs.accessMode = k8s.AccessMode(strings.ToLower(strings.TrimSpace(string(tplCfg.AccessMode))))
			inputs.externalBaseURL = strings.TrimSpace(tplCfg.ExternalBaseURL)
			inputs.image = strings.TrimSpace(tplCfg.Image)
			if inputs.version == "" {
				inputs.version = strings.TrimSpace(tplCfg.Version)
			}
			if tplCfg.MasterHTTPPort != nil {
				inputs.httpPort = *tplCfg.MasterHTTPPort
				inputs.httpPortSet = true
			}
			if tplCfg.MasterPort > 0 {
				inputs.masterPort = tplCfg.MasterPort
			}
			inputs.enableHazelcastRestV1 = tplCfg.EffectiveEnableHazelcastRestV1(inputs.version)
			inputs.exposeMasterNodePort = tplCfg.ExposeMasterNodePort
		} else if template.K8sHostID != nil {
			inputs.hostID = *template.K8sHostID
		}
	}
	if ephemeral != nil {
		if inputs.version == "" {
			inputs.version = strings.TrimSpace(ephemeral.Version)
		}
		if meta := ephemeral.K8sApplicationInstanceInfo(); meta != nil {
			if inputs.hostID == 0 && meta.HostID > 0 {
				inputs.hostID = meta.HostID
			}
			if inputs.namespace == "" {
				inputs.namespace = strings.TrimSpace(meta.Namespace)
			}
			if inputs.accessMode == "" && strings.TrimSpace(meta.AccessMode) != "" {
				inputs.accessMode = k8s.AccessMode(strings.ToLower(strings.TrimSpace(meta.AccessMode)))
			}
			if !inputs.httpPortSet && meta.MasterHTTPPort > 0 {
				inputs.httpPort = meta.MasterHTTPPort
				inputs.httpPortSet = true
			}
			if inputs.podName == "" {
				inputs.podName = strings.TrimSpace(meta.MasterPodName)
			}
			if inputs.podIP == "" {
				inputs.podIP = strings.TrimSpace(meta.MasterPodIP)
			}
		}
	}
	if job != nil {
		if specNS := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)); specNS != "" {
			inputs.namespace = specNS
		}
		if specMode := strings.ToLower(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppAccessModeKey))); specMode != "" {
			inputs.accessMode = k8s.AccessMode(specMode)
		}
		if specVersion := strings.TrimSpace(stringValue(job.SubmitSpec, "engine_version")); specVersion != "" {
			inputs.version = specVersion
		}
		if specPort, ok := intValue(job.SubmitSpec, submitSpecAppMasterHTTPPortKey); ok {
			inputs.httpPort = specPort
			inputs.httpPortSet = true
		}
		if specMasterPort, ok := intValue(job.SubmitSpec, submitSpecAppMasterPortKey); ok && specMasterPort > 0 {
			inputs.masterPort = specMasterPort
		}
		if specRestV1, ok := mapBoolValue(job.SubmitSpec, submitSpecAppEnableRestV1Key); ok {
			inputs.enableHazelcastRestV1 = specRestV1
		}
		if specExpose, ok := mapBoolValue(job.SubmitSpec, submitSpecAppExposeMasterNodePortKey); ok {
			inputs.exposeMasterNodePort = specExpose
		}
		if specSvc := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppRestNodePortServiceKey)); specSvc != "" {
			inputs.restNodePortService = specSvc
			inputs.exposeMasterNodePort = true
		}
		if specAPIMode := strings.ToLower(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppRestNodePortAPIModeKey))); specAPIMode != "" {
			inputs.restNodePortAPIMode = specAPIMode
		}
		if inputs.podName == "" {
			inputs.podName = strings.TrimSpace(stringValue(job.ResultPreview, "master_pod_name"))
		}
		if inputs.podIP == "" {
			inputs.podIP = strings.TrimSpace(stringValue(job.ResultPreview, "master_pod_ip"))
		}
	}
	if !inputs.httpPortSet {
		inputs.httpPort = k8s.DefaultAppMasterHTTPPort(inputs.version, inputs.image)
	}
	if inputs.masterPort <= 0 {
		inputs.masterPort = defaultAppMasterPort
	}
	if inputs.namespace == "" {
		inputs.namespace = "default"
	}
	if inputs.accessMode == "" {
		inputs.accessMode = k8s.AccessModeInCluster
	}
	return inputs
}

func mapBoolValue(m map[string]interface{}, key string) (bool, bool) {
	if m == nil {
		return false, false
	}
	raw, exists := m[key]
	if !exists || raw == nil {
		return false, false
	}
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		lower := strings.ToLower(strings.TrimSpace(v))
		if lower == "true" || lower == "1" {
			return true, true
		}
		if lower == "false" || lower == "0" {
			return false, true
		}
	}
	return false, false
}

func isEngineEndpointV1(endpoint *EngineEndpoint) bool {
	return endpoint != nil && strings.EqualFold(strings.TrimSpace(endpoint.APIMode), "v1")
}

func resolveApplicationMasterEndpoint(
	ctx context.Context,
	k8sMgr *k8s.ClientManager,
	template *clusterapp.Cluster,
	ephemeral *clusterapp.Cluster,
	job *JobInstance,
	podNameOverride string,
	podIPOverride string,
) *EngineEndpoint {
	return resolveApplicationMasterEndpointWithProber(ctx, k8sMgr, nil, template, ephemeral, job, podNameOverride, podIPOverride)
}

func resolveApplicationMasterEndpointWithProber(
	ctx context.Context,
	k8sMgr *k8s.ClientManager,
	prober *appEndpointProber,
	template *clusterapp.Cluster,
	ephemeral *clusterapp.Cluster,
	job *JobInstance,
	podNameOverride string,
	podIPOverride string,
) *EngineEndpoint {
	if job == nil || isFinalNormalizedJobStatus(job.Status) {
		return nil
	}
	inputs := collectApplicationEndpointInputs(template, ephemeral, job, podNameOverride, podIPOverride)
	appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
	isExternal := inputs.accessMode == k8s.AccessModeExternal
	if template != nil {
		if tplCfg := template.K8sApplicationConfig(); tplCfg != nil && tplCfg.AccessMode == k8s.AccessModeExternal {
			isExternal = true
		}
	}
	if isExternal {
		return resolveExternalApplicationNodePortEndpoint(ctx, k8sMgr, appID, inputs)
	}
	if inputs.accessMode != k8s.AccessModeInCluster {
		return nil
	}

	needsLiveLookup := strings.TrimSpace(podIPOverride) == "" && inputs.podIP == ""
	if needsLiveLookup && k8sMgr != nil && inputs.hostID > 0 && appID != "" {
		st, err := k8s.NewApplicationManager(k8sMgr).GetApplicationStatus(ctx, inputs.hostID, inputs.namespace, appID)
		if err != nil || st == nil {
			return nil
		}
		if st.State == k8s.AppStateSucceeded || st.State == k8s.AppStateFailed || st.State == k8s.AppStateCanceled || st.State == k8s.AppStateUnknown {
			return nil
		}
		if inputs.podName == "" {
			inputs.podName = strings.TrimSpace(st.MasterPodName)
		}
		if inputs.podIP == "" {
			inputs.podIP = strings.TrimSpace(st.MasterPodIP)
		}
	}
	if strings.TrimSpace(inputs.podIP) == "" {
		return nil
	}

	transport := k8s.NewTransport(k8sMgr, inputs.hostID, inputs.namespace, k8s.AccessModeInCluster, inputs.externalBaseURL)
	buildV2 := func() *EngineEndpoint {
		if inputs.httpPort <= 0 {
			return nil
		}
		baseURL, rt, err := transport.PodEndpoint(ctx, inputs.podName, inputs.podIP, inputs.httpPort)
		if err != nil || strings.TrimSpace(baseURL) == "" {
			return nil
		}
		return &EngineEndpoint{
			BaseURL:   baseURL,
			APIMode:   "v2",
			Transport: rt,
		}
	}
	buildV1 := func() *EngineEndpoint {
		if inputs.masterPort <= 0 {
			return nil
		}
		baseURL, rt, err := transport.PodEndpoint(ctx, inputs.podName, inputs.podIP, inputs.masterPort)
		if err != nil || strings.TrimSpace(baseURL) == "" {
			return nil
		}
		return &EngineEndpoint{
			BaseURL:   baseURL,
			LegacyURL: baseURL,
			APIMode:   "v1",
			Transport: rt,
		}
	}

	v2EP := buildV2()
	v1EP := buildV1()

	if v2EP == nil {
		if v1EP == nil {
			return nil
		}
		if inputs.enableHazelcastRestV1 {
			return v1EP
		}
		cacheKey := appEndpointProbeKey(appID, inputs)
		if cachedMode, ok := prober.lookup(cacheKey); ok {
			if cachedMode == "v1" {
				return v1EP
			}
			return nil
		}
		v1URL := strings.TrimRight(v1EP.LegacyURL, "/") + "/hazelcast/rest/maps/overview"
		res := prober.doProbe(ctx, v1EP.Transport, v1URL)
		if res.reachable && res.statusCode == http.StatusOK {
			prober.store(cacheKey, "v1")
			return v1EP
		}
		return nil
	}

	cacheKey := appEndpointProbeKey(appID, inputs)
	if cachedMode, ok := prober.lookup(cacheKey); ok {
		if cachedMode == "v1" && v1EP != nil {
			return v1EP
		}
		return v2EP
	}

	v2ProbeURL := strings.TrimRight(v2EP.BaseURL, "/") + "/overview"
	v2Probe := prober.doProbe(ctx, v2EP.Transport, v2ProbeURL)
	if v2Probe.reachable {
		prober.store(cacheKey, "v2")
		return v2EP
	}

	if v1EP != nil {
		v1ProbeURL := strings.TrimRight(v1EP.LegacyURL, "/") + "/hazelcast/rest/maps/overview"
		v1Probe := prober.doProbe(ctx, v1EP.Transport, v1ProbeURL)
		if v1Probe.reachable && v1Probe.statusCode == http.StatusOK {
			prober.store(cacheKey, "v1")
			return v1EP
		}
	}
	return v2EP
}

func appEndpointProbeKey(appID string, inputs applicationEndpointInputs) string {
	return fmt.Sprintf("%s|%s|%d|%d|%s|%t", appID, inputs.podIP, inputs.httpPort, inputs.masterPort, inputs.version, inputs.enableHazelcastRestV1)
}

func resolveExternalApplicationNodePortEndpoint(
	ctx context.Context,
	k8sMgr *k8s.ClientManager,
	appID string,
	inputs applicationEndpointInputs,
) *EngineEndpoint {
	serviceName := strings.TrimSpace(inputs.restNodePortService)
	if serviceName == "" && inputs.exposeMasterNodePort && appID != "" {
		serviceName = k8s.ApplicationRestNodePortServiceName(appID)
	}
	if serviceName == "" || k8sMgr == nil || inputs.hostID == 0 {
		return nil
	}
	baseURL, targetPort, portName, err := k8s.NewApplicationManager(k8sMgr).ResolveRestNodePortEndpoint(
		ctx,
		inputs.hostID,
		inputs.namespace,
		serviceName,
		inputs.externalBaseURL,
	)
	if err != nil || strings.TrimSpace(baseURL) == "" {
		return nil
	}
	transport := k8s.NewTransport(k8sMgr, inputs.hostID, inputs.namespace, k8s.AccessModeExternal, inputs.externalBaseURL)
	rt, _ := transport.RoundTripper(ctx)
	if resolveRestNodePortAPIMode(inputs, targetPort, portName) == "v2" {
		return &EngineEndpoint{
			BaseURL:   baseURL,
			APIMode:   "v2",
			Transport: rt,
		}
	}
	return &EngineEndpoint{
		BaseURL:   baseURL,
		LegacyURL: baseURL,
		APIMode:   "v1",
		Transport: rt,
	}
}

func resolveRestNodePortAPIMode(inputs applicationEndpointInputs, targetPort int, portName string) string {
	switch strings.ToLower(strings.TrimSpace(inputs.restNodePortAPIMode)) {
	case "v2":
		return "v2"
	case "v1":
		return "v1"
	}
	switch strings.ToLower(strings.TrimSpace(portName)) {
	case k8s.AppHTTPPortName:
		return "v2"
	case k8s.AppHazelcastPortName:
		return "v1"
	}
	if inputs.httpPort > 0 && targetPort == inputs.httpPort {
		return "v2"
	}
	if targetPort > 0 && targetPort == inputs.masterPort {
		return "v1"
	}
	if k8s.SupportsAppMasterHTTPV2(inputs.version) && inputs.httpPort > 0 {
		return "v2"
	}
	return "v1"
}
