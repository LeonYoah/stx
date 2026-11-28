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

import "testing"

func TestCapabilitiesMatrix(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want Capabilities
	}{
		{
			name: "empty defaults to bare_metal",
			raw:  "",
			want: Capabilities{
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
			},
		},
		{
			name: "bare_metal",
			raw:  string(TypeBareMetal),
			want: Capabilities{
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
			},
		},
		{
			name: "legacy kubernetes maps to k8s session",
			raw:  "kubernetes",
			want: Capabilities{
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
			},
		},
		{
			name: "kubernetes_session",
			raw:  string(TypeK8sSession),
			want: Capabilities{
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
			},
		},
		{
			name: "kubernetes_application_template",
			raw:  string(TypeK8sAppTemplate),
			want: Capabilities{
				IsKubernetes:              true,
				IsApplication:             true,
				SupportsEventChannel:      true,
				SupportsConfigMapSnapshot: true,
				SupportsCompanionProxy:    true,
				AllowsJobSubmission:       true,
			},
		},
		{
			name: "kubernetes_application_instance",
			raw:  string(TypeK8sAppInstance),
			want: Capabilities{
				IsKubernetes:               true,
				IsApplication:              true,
				HasRuntimePods:             true,
				SupportsClusterWebUI:       true,
				SupportsPodErrorCollection: true,
				SupportsConfigMapSnapshot:  true,
				SupportsCompanionProxy:     true,
			},
		},
		{
			name: "yarn_session",
			raw:  string(TypeYarnSession),
			want: Capabilities{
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
			},
		},
		{
			name: "yarn_application_template",
			raw:  string(TypeYarnAppTemplate),
			want: Capabilities{
				IsYarn:              true,
				IsApplication:       true,
				AllowsJobSubmission: true,
			},
		},
		{
			name: "yarn_application_instance",
			raw:  string(TypeYarnAppInstance),
			want: Capabilities{
				IsYarn:        true,
				IsApplication: true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CapabilitiesOf(tc.raw)
			if got != tc.want {
				t.Fatalf("CapabilitiesOf(%q) mismatch:\ngot:  %+v\nwant: %+v", tc.raw, got, tc.want)
			}
			gotFor := CapabilitiesFor(Type(tc.raw))
			if gotFor != tc.want {
				t.Fatalf("CapabilitiesFor(%q) mismatch:\ngot:  %+v\nwant: %+v", tc.raw, gotFor, tc.want)
			}
		})
	}
}

func TestIsK8sAppHelpers(t *testing.T) {
	if !IsK8sAppTemplate(string(TypeK8sAppTemplate)) || IsK8sAppTemplate(string(TypeK8sSession)) || IsK8sAppTemplate(string(TypeK8sAppInstance)) {
		t.Fatalf("unexpected IsK8sAppTemplate result")
	}
	if !IsK8sAppInstance(string(TypeK8sAppInstance)) || IsK8sAppInstance(string(TypeK8sSession)) || IsK8sAppInstance(string(TypeK8sAppTemplate)) {
		t.Fatalf("unexpected IsK8sAppInstance result")
	}
}
