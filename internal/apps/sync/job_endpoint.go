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
	"strings"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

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
	return resolveApplicationMasterEndpoint(ctx, s.resolveK8sManager(), template, ephemeral, job, "", "")
}

func (s *Service) resolveApplicationJobAccessMode(ctx context.Context, job *JobInstance) k8s.AccessMode {
	template, ephemeral := s.resolveApplicationClusters(ctx, job, nil)
	if template != nil {
		if tplCfg := template.K8sApplicationConfig(); tplCfg != nil && tplCfg.AccessMode == k8s.AccessModeExternal {
			return k8s.AccessModeExternal
		}
	}
	_, _, accessMode, _, _, _, _ := resolveApplicationEndpointInputs(template, ephemeral, job, "", "")
	return accessMode
}

func resolveApplicationEndpointInputs(
	template *clusterapp.Cluster,
	ephemeral *clusterapp.Cluster,
	job *JobInstance,
	podNameOverride string,
	podIPOverride string,
) (hostID uint, namespace string, accessMode k8s.AccessMode, externalBaseURL string, httpPort int, podName string, podIP string) {
	podName = strings.TrimSpace(podNameOverride)
	podIP = strings.TrimSpace(podIPOverride)
	httpPortSet := false
	if template != nil {
		if tplCfg := template.K8sApplicationConfig(); tplCfg != nil {
			hostID = tplCfg.HostID
			namespace = strings.TrimSpace(tplCfg.Namespace)
			accessMode = k8s.AccessMode(strings.ToLower(strings.TrimSpace(string(tplCfg.AccessMode))))
			externalBaseURL = strings.TrimSpace(tplCfg.ExternalBaseURL)
			if tplCfg.MasterHTTPPort != nil {
				httpPort = *tplCfg.MasterHTTPPort
				httpPortSet = true
			}
		} else if template.K8sHostID != nil {
			hostID = *template.K8sHostID
		}
	}
	if ephemeral != nil {
		if meta := ephemeral.K8sApplicationInstanceInfo(); meta != nil {
			if hostID == 0 && meta.HostID > 0 {
				hostID = meta.HostID
			}
			if namespace == "" {
				namespace = strings.TrimSpace(meta.Namespace)
			}
			if accessMode == "" && strings.TrimSpace(meta.AccessMode) != "" {
				accessMode = k8s.AccessMode(strings.ToLower(strings.TrimSpace(meta.AccessMode)))
			}
			if !httpPortSet && meta.MasterHTTPPort > 0 {
				httpPort = meta.MasterHTTPPort
				httpPortSet = true
			}
			if podName == "" {
				podName = strings.TrimSpace(meta.MasterPodName)
			}
			if podIP == "" {
				podIP = strings.TrimSpace(meta.MasterPodIP)
			}
		}
	}
	if job != nil {
		if specNS := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)); specNS != "" {
			namespace = specNS
		}
		if specMode := strings.ToLower(strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppAccessModeKey))); specMode != "" {
			accessMode = k8s.AccessMode(specMode)
		}
		if specPort, ok := intValue(job.SubmitSpec, submitSpecAppMasterHTTPPortKey); ok {
			httpPort = specPort
			httpPortSet = true
		}
		if podName == "" {
			podName = strings.TrimSpace(stringValue(job.ResultPreview, "master_pod_name"))
		}
		if podIP == "" {
			podIP = strings.TrimSpace(stringValue(job.ResultPreview, "master_pod_ip"))
		}
	}
	if !httpPortSet {
		httpPort = 8080
	}
	if namespace == "" {
		namespace = "default"
	}
	if accessMode == "" {
		accessMode = k8s.AccessModeInCluster
	}
	return hostID, namespace, accessMode, externalBaseURL, httpPort, podName, podIP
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
	if job == nil || isFinalNormalizedJobStatus(job.Status) {
		return nil
	}
	hostID, namespace, accessMode, externalBaseURL, httpPort, podName, podIP := resolveApplicationEndpointInputs(template, ephemeral, job, podNameOverride, podIPOverride)
	if httpPort <= 0 {
		return nil
	}
	if template != nil {
		if tplCfg := template.K8sApplicationConfig(); tplCfg != nil && tplCfg.AccessMode == k8s.AccessModeExternal {
			return nil
		}
	}
	if accessMode != k8s.AccessModeInCluster {
		return nil
	}

	appID := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey))
	needsLiveLookup := strings.TrimSpace(podIPOverride) == "" && podIP == ""
	if needsLiveLookup && k8sMgr != nil && hostID > 0 && appID != "" {
		st, err := k8s.NewApplicationManager(k8sMgr).GetApplicationStatus(ctx, hostID, namespace, appID)
		if err != nil || st == nil {
			return nil
		}
		if st.State == k8s.AppStateSucceeded || st.State == k8s.AppStateFailed || st.State == k8s.AppStateCanceled || st.State == k8s.AppStateUnknown {
			return nil
		}
		if podName == "" {
			podName = strings.TrimSpace(st.MasterPodName)
		}
		if podIP == "" {
			podIP = strings.TrimSpace(st.MasterPodIP)
		}
	}
	if strings.TrimSpace(podIP) == "" {
		return nil
	}

	transport := k8s.NewTransport(k8sMgr, hostID, namespace, k8s.AccessModeInCluster, externalBaseURL)
	baseURL, rt, err := transport.PodEndpoint(ctx, podName, podIP, httpPort)
	if err != nil || strings.TrimSpace(baseURL) == "" {
		return nil
	}
	return &EngineEndpoint{
		BaseURL:   baseURL,
		APIMode:   "v2",
		Transport: rt,
	}
}
