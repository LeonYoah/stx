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

package infra

type Capabilities struct {
	IsKubernetes                 bool `json:"is_kubernetes"`
	IsYarn                       bool `json:"is_yarn"`
	IsApplication                bool `json:"is_application"`
	IsSession                    bool `json:"is_session"`
	HasPersistentNodes           bool `json:"has_persistent_nodes"`
	HasRuntimePods               bool `json:"has_runtime_pods"`
	SupportsRuntimeMetricsScrape bool `json:"supports_runtime_metrics_scrape"`
	SupportsAvailabilityAlerts   bool `json:"supports_availability_alerts"`
	SupportsExternalJobDiscovery bool `json:"supports_external_job_discovery"`
	SupportsClusterWebUI         bool `json:"supports_cluster_webui"`
	SupportsPreview              bool `json:"supports_preview"`
	SupportsScale                bool `json:"supports_scale"`
	SupportsRolloutRestart       bool `json:"supports_rollout_restart"`
	SupportsImageUpgrade         bool `json:"supports_image_upgrade"`
	SupportsEventChannel         bool `json:"supports_event_channel"`
	SupportsPodErrorCollection   bool `json:"supports_pod_error_collection"`
	SupportsConfigMapSnapshot    bool `json:"supports_configmap_snapshot"`
	SupportsAgentMonitorConfig   bool `json:"supports_agent_monitor_config"`
	SupportsCompanionProxy       bool `json:"supports_companion_proxy"`
	AllowsJobSubmission          bool `json:"allows_job_submission"`
	CountsAsRuntimeCluster       bool `json:"counts_as_runtime_cluster"`
}

func CapabilitiesOf(raw string) Capabilities {
	return CapabilitiesFor(Type(Effective(raw)))
}

func CapabilitiesFor(t Type) Capabilities {
	eff := Effective(string(t))
	switch {
	case IsK8sSession(eff):
		return Capabilities{
			IsKubernetes:                 true,
			IsSession:                    true,
			HasPersistentNodes:           true,
			HasRuntimePods:               true,
			SupportsRuntimeMetricsScrape: true,
			SupportsAvailabilityAlerts:   true,
			SupportsExternalJobDiscovery: true,
			SupportsClusterWebUI:         true,
			SupportsPreview:              true,
			SupportsScale:                true,
			SupportsRolloutRestart:       true,
			SupportsImageUpgrade:         true,
			SupportsEventChannel:         true,
			SupportsPodErrorCollection:   true,
			SupportsConfigMapSnapshot:    true,
			SupportsCompanionProxy:       true,
			AllowsJobSubmission:          true,
			CountsAsRuntimeCluster:       true,
		}
	case IsK8sAppTemplate(eff):
		return Capabilities{
			IsKubernetes:              true,
			IsApplication:             true,
			SupportsEventChannel:      true,
			SupportsConfigMapSnapshot: true,
			SupportsCompanionProxy:    true,
			AllowsJobSubmission:       true,
		}
	case IsK8sAppInstance(eff):
		return Capabilities{
			IsKubernetes:               true,
			IsApplication:              true,
			HasRuntimePods:             true,
			SupportsClusterWebUI:       true,
			SupportsPodErrorCollection: true,
			SupportsConfigMapSnapshot:  true,
			SupportsCompanionProxy:     true,
		}
	case eff == string(TypeYarnSession) || eff == "yarn":
		return Capabilities{
			IsYarn:                       true,
			IsSession:                    true,
			HasPersistentNodes:           true,
			SupportsRuntimeMetricsScrape: true,
			SupportsAvailabilityAlerts:   true,
			SupportsExternalJobDiscovery: true,
			SupportsClusterWebUI:         true,
			SupportsPreview:              true,
			SupportsScale:                true,
			SupportsEventChannel:         true,
			AllowsJobSubmission:          true,
			CountsAsRuntimeCluster:       true,
		}
	case eff == string(TypeYarnAppTemplate):
		return Capabilities{
			IsYarn:              true,
			IsApplication:       true,
			AllowsJobSubmission: true,
		}
	case eff == string(TypeYarnAppInstance):
		return Capabilities{
			IsYarn:        true,
			IsApplication: true,
		}
	default:
		return Capabilities{
			IsSession:                    true,
			HasPersistentNodes:           true,
			SupportsRuntimeMetricsScrape: true,
			SupportsAvailabilityAlerts:   true,
			SupportsExternalJobDiscovery: true,
			SupportsClusterWebUI:         true,
			SupportsPreview:              true,
			SupportsScale:                true,
			SupportsEventChannel:         true,
			SupportsAgentMonitorConfig:   true,
			AllowsJobSubmission:          true,
			CountsAsRuntimeCluster:       true,
		}
	}
}
