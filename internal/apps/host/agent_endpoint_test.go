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
	"net/http"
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
	svc := NewService(NewRepository(database), nil, &ServiceConfig{
		ControlPlaneAddr: controlPlaneAddr,
		GRPCPort:         grpcPort,
		GRPCExternalAddr: grpcExternalAddr,
	})
	svc.detectLocalRuntime = func() k8s.LocalRuntime {
		return k8s.LocalRuntime{InPod: false}
	}
	return svc
}

func TestResolveAgentEndpointKubernetesAutoDetectAndOverride(t *testing.T) {
	k8sRuntime := func() k8s.LocalRuntime {
		return k8s.LocalRuntime{
			InPod:           true,
			Namespace:       "stx-prod",
			HelmRelease:     "my-stx",
			GRPCServiceName: "my-stx-backend",
		}
	}

	svc := newAgentEndpointTestService(t, "http://my-stx-backend.stx-prod.svc.cluster.local:17800", 17890, "")
	svc.detectLocalRuntime = k8sRuntime
	ctx := context.Background()

	t.Run("default ClusterIP flags setup needed and emits exact helm upgrade commands", func(t *testing.T) {
		svc.probeLocalGRPCService = func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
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
		svc.probeLocalGRPCService = func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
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
		svc.probeLocalGRPCService = func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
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

	t.Run("K8s public_env suggests external URL when request is loopback and asset base skips gRPC probe", func(t *testing.T) {
		database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		if err := database.AutoMigrate(&Host{}, &AgentEndpointSetting{}); err != nil {
			t.Fatalf("automigrate: %v", err)
		}
		pubSvc := NewService(NewRepository(database), nil, &ServiceConfig{
			ControlPlaneAddr: "http://my-stx-backend.stx-prod.svc.cluster.local:17800",
			PublicURL:        "https://stx-ingress.corp.com",
			GRPCPort:         17890,
		})
		pubSvc.detectLocalRuntime = k8sRuntime
		probeCalls := 0
		pubSvc.probeLocalGRPCService = func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
			probeCalls++
			return k8s.LocalGRPCServiceStatus{
				ServiceName: "my-stx-grpc",
				Namespace:   "stx-prod",
				ServiceType: "ClusterIP",
				Port:        17890,
				Exposed:     false,
			}
		}
		if assetURL := pubSvc.ResolveAgentAssetBaseURL(ctx); assetURL != "https://stx-ingress.corp.com/api/v1/agent/assets" {
			t.Fatalf("expected public_env asset base url, got %q", assetURL)
		}
		if probeCalls != 0 {
			t.Fatalf("ResolveAgentAssetBaseURL must not trigger K8s gRPC probe, got %d call(s)", probeCalls)
		}
		st := pubSvc.ResolveAgentEndpoint(ctx, "http://127.0.0.1:17880")
		if st.HTTPURL != "https://stx-ingress.corp.com" || st.HTTPSource != "public_env" || st.SuggestedHTTPURL != "https://stx-ingress.corp.com" {
			t.Fatalf("expected public_env resolution, got %+v", st)
		}
		if st.HTTPClusterInternal || !st.NeedsSetup {
			t.Fatalf("expected HTTPClusterInternal=false and NeedsSetup=true (grpc ClusterIP), got %+v", st)
		}
	})
}

func TestResolveAgentEndpointNonKubernetesAndCallbacks(t *testing.T) {
	ctx := context.Background()

	t.Run("loopback env falls back to non-loopback request origin", func(t *testing.T) {
		svc := newAgentEndpointTestService(t, "http://127.0.0.1:17800", 17890, "")
		st := svc.ResolveAgentEndpoint(ctx, "http://10.0.0.8:17880")
		if st.HTTPURL != "http://10.0.0.8:17880" || st.HTTPSource != "request" || st.HTTPLoopback || st.NeedsSetup {
			t.Fatalf("expected request origin resolution without needs_setup, got %+v", st)
		}
		if st.SuggestedHTTPURL != "http://10.0.0.8:17880" || st.GRPCAddr != "10.0.0.8:17890" {
			t.Fatalf("expected derived grpc and suggested url, got %+v", st)
		}
	})

	t.Run("empty env with loopback request falls back to default and sets needs_setup", func(t *testing.T) {
		svc := newAgentEndpointTestService(t, "", 17890, "")
		st := svc.ResolveAgentEndpoint(ctx, "http://localhost:17880")
		if st.HTTPURL != "http://localhost:17800" || st.HTTPSource != "default" || !st.HTTPLoopback || !st.NeedsSetup {
			t.Fatalf("expected default loopback with needs_setup, got %+v", st)
		}
		if len(st.Warnings) == 0 {
			t.Fatalf("expected loopback warning, got none")
		}
		if got := svc.ResolveAgentAssetBaseURL(ctx); got != "" {
			t.Fatalf("default loopback should yield empty asset base url, got %q", got)
		}
		if got := svc.ResolveVMCallbackBaseURL(ctx); got != "" {
			t.Fatalf("empty env with no override should yield empty callback base, got %q", got)
		}
	})

	t.Run("DB override updates ResolveAgentAssetBaseURL and ResolveVMCallbackBaseURL", func(t *testing.T) {
		svc := newAgentEndpointTestService(t, "http://127.0.0.1:17800", 17890, "")
		if got := svc.ResolveVMCallbackBaseURL(ctx); got != "http://127.0.0.1:17800" {
			t.Fatalf("expected loopback env fallback when no override, got %q", got)
		}
		if _, err := svc.UpdateAgentEndpoint(ctx, &UpdateAgentEndpointRequest{ExternalURL: "http://10.0.0.8:17880"}, 1, ""); err != nil {
			t.Fatalf("update override: %v", err)
		}
		if got := svc.ResolveAgentAssetBaseURL(ctx); got != "http://10.0.0.8:17880/api/v1/agent/assets" {
			t.Fatalf("expected dynamic asset base url, got %q", got)
		}
		if got := svc.ResolveVMCallbackBaseURL(ctx); got != "http://10.0.0.8:17880" {
			t.Fatalf("expected dynamic VM callback url, got %q", got)
		}
	})
}

func TestExtractRequestOriginFromHTTP(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fwdHost  string
		fwdProto string
		origin   string
		want     string
	}{
		{name: "valid ipv4 with port", fwdHost: "10.0.0.8:17880", want: "http://10.0.0.8:17880"},
		{name: "valid ipv6 loopback with port", fwdHost: "[::1]:17880", want: "http://[::1]:17880"},
		{name: "valid domain with https", fwdHost: "stx.corp.example.com", fwdProto: "https", want: "https://stx.corp.example.com"},
		{name: "reject command substitution", fwdHost: "evil.com/$(id)", want: ""},
		{name: "reject semicolon injection", fwdHost: "evil.com;rm -rf /", want: ""},
		{name: "reject userinfo smuggling", fwdHost: "user@evil.com", want: ""},
		{name: "valid origin header wins", origin: "https://stx.corp.example.com", fwdHost: "10.0.0.8:17880", want: "https://stx.corp.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest("GET", "/api/v1/hosts/agent-endpoint", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.fwdHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.fwdHost)
			}
			if tc.fwdProto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.fwdProto)
			}
			if got := extractRequestOriginFromHTTP(req); got != tc.want {
				t.Fatalf("extractRequestOriginFromHTTP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAgentInstallCommandBehindGateway(t *testing.T) {
	ctx := context.Background()
	svc := newAgentEndpointTestService(t, "", 17890, "")
	h := &Host{Name: "agent", IPAddress: "10.0.0.2"}
	if err := svc.repo.Create(ctx, h); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://internal/api/v1/hosts", nil)
	req.Header.Set("X-Forwarded-Host", "gateway.example:8443")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Prefix", "/stx")
	base := extractRequestOriginFromHTTP(req)
	cmd, status, err := svc.GetInstallCommandWithEndpoint(ctx, h.ID, base)
	if err != nil || !strings.Contains(cmd, "https://gateway.example:8443/stx/api/v1/agent/install.sh") {
		t.Fatalf("cmd=%q err=%v", cmd, err)
	}
	if status.GRPCAddr != "gateway.example:17890" || len(status.Warnings) != 1 || !strings.Contains(status.Warnings[0], "grpc_addr") {
		t.Fatalf("status=%+v", status)
	}
	svc.grpcExternalAddr = "grpc.example:8444"
	if status := svc.ResolveAgentEndpoint(ctx, base); status.GRPCAddr != svc.grpcExternalAddr || len(status.Warnings) != 0 {
		t.Fatalf("status=%+v", status)
	}
	svc.grpcExternalAddr = ""
	svc.controlPlaneAddr = "https://configured.example/platform"
	if status := svc.ResolveAgentEndpoint(ctx, base); status.GRPCAddr != "configured.example:17890" || len(status.Warnings) != 0 {
		t.Fatalf("status=%+v", status)
	}
	svc.controlPlaneAddr = "http://stx.default.svc:17800"
	svc.publicURL = "https://vm.example/stx/"
	if got := svc.ResolveVMCallbackBaseURL(ctx); got != "https://vm.example/stx" {
		t.Fatalf("VM callback=%q", got)
	}
}
