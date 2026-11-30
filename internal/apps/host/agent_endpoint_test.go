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

package host

import (
	"context"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newAgentEndpointTestService(t *testing.T, controlPlaneAddr string, grpcPort int, grpcExternalAddr string) *Service {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&Host{}, &AgentEndpointSetting{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return NewService(NewRepository(database), nil, &ServiceConfig{
		ControlPlaneAddr: controlPlaneAddr,
		GRPCPort:         grpcPort,
		GRPCExternalAddr: grpcExternalAddr,
	})
}

func TestResolveAgentEndpointKubernetesAutoDetectAndOverride(t *testing.T) {
	origDetect := detectLocalRuntimeForEndpointFn
	origProbe := probeLocalGRPCServiceForHostFn
	defer func() {
		detectLocalRuntimeForEndpointFn = origDetect
		probeLocalGRPCServiceForHostFn = origProbe
	}()

	detectLocalRuntimeForEndpointFn = func() k8s.LocalRuntime {
		return k8s.LocalRuntime{
			InPod:           true,
			Namespace:       "stx-prod",
			HelmRelease:     "my-stx",
			GRPCServiceName: "my-stx-backend",
		}
	}

	svc := newAgentEndpointTestService(t, "http://my-stx-backend.stx-prod.svc.cluster.local:17800", 17890, "")
	ctx := context.Background()

	t.Run("default ClusterIP flags setup needed and emits exact helm upgrade commands", func(t *testing.T) {
		probeLocalGRPCServiceForHostFn = func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
			return k8s.LocalGRPCServiceStatus{
				ServiceName: "my-stx-backend",
				Namespace:   "stx-prod",
				ServiceType: "ClusterIP",
				Port:        17890,
				Exposed:     false,
			}
		}
		st := svc.ResolveAgentEndpoint(ctx, "http://10.0.1.5:30880")
		if !st.InKubernetes || !st.NeedsSetup || st.GRPCExposed {
			t.Fatalf("expected NeedsSetup=true and GRPCExposed=false, got %+v", st)
		}
		if st.HTTPURL != "http://10.0.1.5:30880" || st.HTTPSource != "request" || st.SuggestedHTTPURL != "http://10.0.1.5:30880" {
			t.Fatalf("expected request origin fallback, got %+v", st)
		}
		if st.ExposeCommands == nil || !strings.Contains(st.ExposeCommands.NodePort, "helm upgrade my-stx") || !strings.Contains(st.ExposeCommands.NodePort, "-n stx-prod") {
			t.Fatalf("unexpected expose commands: %+v", st.ExposeCommands)
		}
	})

	t.Run("NodePort auto-detects external host and nodePort", func(t *testing.T) {
		probeLocalGRPCServiceForHostFn = func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
			return k8s.LocalGRPCServiceStatus{
				ServiceName: "my-stx-grpc",
				Namespace:   "stx-prod",
				ServiceType: "NodePort",
				Port:        17890,
				NodePort:    31428,
				Exposed:     true,
			}
		}
		st := svc.ResolveAgentEndpoint(ctx, "http://10.0.1.5:30880")
		if st.NeedsSetup || !st.GRPCExposed {
			t.Fatalf("expected ready NodePort status, got %+v", st)
		}
		if st.GRPCAddr != "10.0.1.5:31428" || st.GRPCSource != "k8s_nodeport" {
			t.Fatalf("expected 10.0.1.5:31428 from k8s_nodeport, got %+v", st)
		}
	})

	t.Run("LoadBalancer auto-detects LB IP", func(t *testing.T) {
		probeLocalGRPCServiceForHostFn = func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
			return k8s.LocalGRPCServiceStatus{
				ServiceName:         "my-stx-grpc",
				Namespace:           "stx-prod",
				ServiceType:         "LoadBalancer",
				Port:                17890,
				LoadBalancerAddress: "10.0.2.88",
				Exposed:             true,
			}
		}
		st := svc.ResolveAgentEndpoint(ctx, "https://stx.corp.com")
		if st.NeedsSetup || !st.GRPCExposed || st.GRPCAddr != "10.0.2.88:17890" || st.GRPCSource != "k8s_loadbalancer" {
			t.Fatalf("unexpected LoadBalancer status: %+v", st)
		}
	})

	t.Run("DB override takes priority and validates input", func(t *testing.T) {
		if _, err := svc.UpdateAgentEndpoint(ctx, &UpdateAgentEndpointRequest{ExternalURL: "ftp://bad"}, 1, ""); err == nil {
			t.Fatal("expected invalid external_url error")
		}
		if _, err := svc.UpdateAgentEndpoint(ctx, &UpdateAgentEndpointRequest{GRPCAddr: "http://bad:17890"}, 1, ""); err == nil {
			t.Fatal("expected invalid grpc_addr error")
		}
		updated, err := svc.UpdateAgentEndpoint(ctx, &UpdateAgentEndpointRequest{
			ExternalURL: "https://stx.corp.com",
			GRPCAddr:    "grpc.stx.corp.com:30890",
		}, 1, "")
		if err != nil {
			t.Fatalf("update failed: %v", err)
		}
		if updated.HTTPURL != "https://stx.corp.com" || updated.HTTPSource != "override" || updated.GRPCAddr != "grpc.stx.corp.com:30890" || updated.GRPCSource != "override" || updated.NeedsSetup {
			t.Fatalf("unexpected overridden status: %+v", updated)
		}
	})
}
