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
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

const agentEndpointSingletonID uint = 1

const defaultHelmChartOCI = "oci://ghcr.io/leonyoah/charts/stx"

var ErrAgentEndpointInvalid = errors.New("invalid agent endpoint configuration")

type AgentEndpointSetting struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	ExternalURL string    `gorm:"size:512;not null;default:''" json:"external_url"`
	GRPCAddr    string    `gorm:"size:255;not null;default:''" json:"grpc_addr"`
	UpdatedBy   uint      `gorm:"not null;default:0" json:"updated_by"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (AgentEndpointSetting) TableName() string {
	return "host_agent_endpoint_settings"
}

type AgentEndpointExposeCommands struct {
	NodePort     string `json:"node_port"`
	LoadBalancer string `json:"load_balancer"`
}

type AgentEndpointStatus struct {
	HTTPURL             string                       `json:"http_url"`
	HTTPSource          string                       `json:"http_source"`
	HTTPLoopback        bool                         `json:"http_loopback"`
	HTTPClusterInternal bool                         `json:"http_cluster_internal"`
	GRPCAddr            string                       `json:"grpc_addr"`
	GRPCSource          string                       `json:"grpc_source"`
	GRPCExposed         bool                         `json:"grpc_exposed"`
	InKubernetes        bool                         `json:"in_kubernetes"`
	HelmRelease         string                       `json:"helm_release,omitempty"`
	Namespace           string                       `json:"namespace,omitempty"`
	ServiceName         string                       `json:"service_name,omitempty"`
	ServiceType         string                       `json:"service_type,omitempty"`
	ServicePort         int32                        `json:"service_port,omitempty"`
	ServiceNodePort     int32                        `json:"service_node_port,omitempty"`
	ServiceLoadBalancer string                       `json:"service_load_balancer,omitempty"`
	ServiceProbeError   string                       `json:"service_probe_error,omitempty"`
	OverrideHTTPURL     string                       `json:"override_http_url"`
	OverrideGRPCAddr    string                       `json:"override_grpc_addr"`
	SuggestedHTTPURL    string                       `json:"suggested_http_url,omitempty"`
	NeedsSetup          bool                         `json:"needs_setup"`
	ExposeCommands      *AgentEndpointExposeCommands `json:"expose_commands,omitempty"`
	Warnings            []string                     `json:"warnings,omitempty"`
}

type UpdateAgentEndpointRequest struct {
	ExternalURL string `json:"external_url"`
	GRPCAddr    string `json:"grpc_addr"`
}

type resolvedHTTPOrigin struct {
	httpURL          string
	httpSource       string
	suggestedHTTPURL string
	overrideHTTPURL  string
	overrideGRPCAddr string
}

func (s *Service) detectRuntime() k8s.LocalRuntime {
	if s != nil && s.detectLocalRuntime != nil {
		return s.detectLocalRuntime()
	}
	return k8s.DetectLocalRuntime()
}

func (s *Service) probeGRPCService(ctx context.Context, rt k8s.LocalRuntime) k8s.LocalGRPCServiceStatus {
	if s != nil && s.probeLocalGRPCService != nil {
		return s.probeLocalGRPCService(ctx, rt)
	}
	return k8s.ProbeLocalGRPCService(ctx, rt)
}

func (s *Service) agentEndpointOverrides(ctx context.Context) (string, string) {
	var setting *AgentEndpointSetting
	if s != nil && s.repo != nil {
		setting, _ = s.repo.GetAgentEndpointSetting(ctx)
	}
	if setting == nil {
		return "", ""
	}
	return controlplaneurl.NormalizeBaseURL(setting.ExternalURL), strings.TrimSpace(setting.GRPCAddr)
}

func (s *Service) resolveHTTPOrigin(ctx context.Context, requestOrigin string) resolvedHTTPOrigin {
	overrideHTTP, overrideGRPC := s.agentEndpointOverrides(ctx)
	reqOrigin := controlplaneurl.NormalizeBaseURL(requestOrigin)
	envHTTP := ""
	publicHTTP := ""
	if s != nil {
		envHTTP = controlplaneurl.NormalizeBaseURL(s.controlPlaneAddr)
		publicHTTP = controlplaneurl.NormalizeBaseURL(s.publicURL)
	}

	result := resolvedHTTPOrigin{
		overrideHTTPURL:  overrideHTTP,
		overrideGRPCAddr: overrideGRPC,
	}

	suggestedSource := ""
	if reqOrigin != "" && !controlplaneurl.IsLoopbackOrClusterInternalURL(reqOrigin) {
		result.suggestedHTTPURL = reqOrigin
		suggestedSource = "request"
	} else if publicHTTP != "" && !controlplaneurl.IsLoopbackOrClusterInternalURL(publicHTTP) {
		result.suggestedHTTPURL = publicHTTP
		suggestedSource = "public_env"
	}

	switch {
	case overrideHTTP != "":
		result.httpURL = overrideHTTP
		result.httpSource = "override"
	case envHTTP != "" && !controlplaneurl.IsLoopbackOrClusterInternalURL(envHTTP):
		result.httpURL = envHTTP
		result.httpSource = "env"
	case result.suggestedHTTPURL != "":
		result.httpURL = result.suggestedHTTPURL
		result.httpSource = suggestedSource
	case envHTTP != "":
		result.httpURL = envHTTP
		result.httpSource = "env"
	default:
		result.httpURL = "http://localhost:17800"
		result.httpSource = "default"
	}

	return result
}

func (s *Service) ResolveAgentEndpoint(ctx context.Context, requestOrigin string) *AgentEndpointStatus {
	rt := s.detectRuntime()
	origin := s.resolveHTTPOrigin(ctx, requestOrigin)

	envGRPC := strings.TrimSpace(s.grpcExternalAddr)
	grpcPort := s.grpcPort
	if grpcPort <= 0 {
		grpcPort = 17890
	}

	status := &AgentEndpointStatus{
		HTTPURL:             origin.httpURL,
		HTTPSource:          origin.httpSource,
		HTTPLoopback:        IsLoopbackURL(origin.httpURL),
		HTTPClusterInternal: rt.InPod && controlplaneurl.IsLoopbackOrClusterInternalURL(origin.httpURL),
		InKubernetes:        rt.InPod,
		HelmRelease:         rt.HelmRelease,
		Namespace:           rt.Namespace,
		OverrideHTTPURL:     origin.overrideHTTPURL,
		OverrideGRPCAddr:    origin.overrideGRPCAddr,
		SuggestedHTTPURL:    origin.suggestedHTTPURL,
	}

	var svcStatus k8s.LocalGRPCServiceStatus
	if rt.InPod {
		svcStatus = s.probeGRPCService(ctx, rt)
		status.ServiceName = svcStatus.ServiceName
		status.ServiceType = svcStatus.ServiceType
		status.ServicePort = svcStatus.Port
		status.ServiceNodePort = svcStatus.NodePort
		status.ServiceLoadBalancer = svcStatus.LoadBalancerAddress
		status.ServiceProbeError = svcStatus.Error
		status.ExposeCommands = buildGRPCExposeCommands(rt)
	}

	switch {
	case origin.overrideGRPCAddr != "":
		status.GRPCAddr = origin.overrideGRPCAddr
		status.GRPCSource = "override"
		status.GRPCExposed = true
	case envGRPC != "":
		status.GRPCAddr = envGRPC
		status.GRPCSource = "env"
		status.GRPCExposed = true
	case rt.InPod && svcStatus.ServiceType == "LoadBalancer" && svcStatus.LoadBalancerAddress != "":
		port := int(svcStatus.Port)
		if port <= 0 {
			port = grpcPort
		}
		status.GRPCAddr = net.JoinHostPort(svcStatus.LoadBalancerAddress, strconv.Itoa(port))
		status.GRPCSource = "k8s_loadbalancer"
		status.GRPCExposed = true
	case rt.InPod && svcStatus.ServiceType == "NodePort" && svcStatus.NodePort > 0:
		host := controlplaneurl.Hostname(status.HTTPURL)
		if host == "" {
			host = "<k8s-node-ip>"
		}
		status.GRPCAddr = net.JoinHostPort(host, strconv.Itoa(int(svcStatus.NodePort)))
		status.GRPCSource = "k8s_nodeport"
		status.GRPCExposed = true
	default:
		host := controlplaneurl.Hostname(status.HTTPURL)
		if host == "" {
			host = "localhost"
		}
		status.GRPCAddr = net.JoinHostPort(host, strconv.Itoa(grpcPort))
		status.GRPCSource = "derived"
		status.GRPCExposed = !rt.InPod || svcStatus.Exposed
	}

	if rt.InPod {
		if status.HTTPClusterInternal {
			status.Warnings = append(status.Warnings, locale.Pick(
				ctx,
				"当前 Agent 下载地址指向集群内部或本机地址，外部虚拟机无法访问，请确认外部 HTTP 访问地址。",
				"The Agent download URL points to a cluster-internal or loopback address unreachable from external VMs; confirm an external HTTP address.",
			))
		}
		if !status.GRPCExposed {
			status.Warnings = append(status.Warnings, locale.Pick(
				ctx,
				"当前 STX gRPC 端口尚未对集群外暴露，外部虚拟机 Agent 无法建立心跳与指令连接。",
				"The STX gRPC port is not exposed outside Kubernetes yet, so external VM Agents cannot connect.",
			))
		} else if svcStatus.ServiceType == "LoadBalancer" && svcStatus.LoadBalancerAddress == "" && origin.overrideGRPCAddr == "" && envGRPC == "" {
			status.Warnings = append(status.Warnings, locale.Pick(
				ctx,
				"gRPC LoadBalancer Service 已创建但尚未分配外部地址，请稍后重新检测或手动填写 gRPC 地址。",
				"The gRPC LoadBalancer Service has no external IP/hostname yet; retry detection shortly or set a manual gRPC address.",
			))
			status.GRPCExposed = false
		}
		status.NeedsSetup = status.HTTPClusterInternal || !status.GRPCExposed
	} else if status.HTTPLoopback {
		status.NeedsSetup = true
		status.Warnings = append(status.Warnings, locale.Pick(
			ctx,
			"当前控制面地址为本机回环地址，远端主机无法访问；请使用宿主机局域网 IP 或域名访问并确认，或手动填写外部地址。",
			"The control-plane address is loopback and unreachable from remote hosts; open the UI via host IP/domain to confirm, or set an external URL manually.",
		))
	}

	if status.HTTPSource == "request" && strings.TrimSpace(s.controlPlaneAddr) == "" && origin.overrideGRPCAddr == "" && envGRPC == "" {
		if base, err := url.Parse(status.HTTPURL); err == nil && base.Path != "" {
			status.Warnings = append(status.Warnings, locale.Pick(ctx,
				"检测到 HTTP 网关路径前缀。gRPC 不使用此前缀，请确认 Agent 能直连 "+status.GRPCAddr+"，否则请单独配置 grpc_addr。",
				"An HTTP gateway prefix was detected. gRPC does not use this prefix. Verify that the Agent can reach "+status.GRPCAddr+" directly or set grpc_addr separately.",
			))
		}
	}
	return status
}

func (s *Service) ResolveAgentAssetBaseURL(ctx context.Context) string {
	if s == nil {
		return ""
	}
	origin := s.resolveHTTPOrigin(ctx, "")
	if strings.TrimSpace(origin.httpURL) == "" || origin.httpSource == "default" {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(origin.httpURL), "/") + "/api/v1/agent/assets"
}

func (s *Service) ResolveVMCallbackBaseURL(ctx context.Context) string {
	if s == nil {
		return ""
	}
	override, _ := s.agentEndpointOverrides(ctx)
	return controlplaneurl.ResolveCallbackBase(controlplaneurl.CallbackBaseInput{
		PersistedOverride: override,
		ExternalURL:       s.controlPlaneAddr,
		PublicURL:         s.publicURL,
	})
}

func (s *Service) UpdateAgentEndpoint(
	ctx context.Context,
	req *UpdateAgentEndpointRequest,
	userID uint,
	requestOrigin string,
) (*AgentEndpointStatus, error) {
	if req == nil {
		return nil, fmt.Errorf("%w: request is required", ErrAgentEndpointInvalid)
	}
	externalURL, err := validateOptionalHTTPURL(req.ExternalURL)
	if err != nil {
		return nil, err
	}
	grpcAddr, err := validateOptionalGRPCAddr(req.GRPCAddr)
	if err != nil {
		return nil, err
	}
	setting := &AgentEndpointSetting{
		ID:          agentEndpointSingletonID,
		ExternalURL: externalURL,
		GRPCAddr:    grpcAddr,
		UpdatedBy:   userID,
		UpdatedAt:   time.Now().UTC(),
	}
	if err := s.repo.SaveAgentEndpointSetting(ctx, setting); err != nil {
		return nil, err
	}
	return s.ResolveAgentEndpoint(ctx, requestOrigin), nil
}

func (s *Service) GetInstallCommandWithEndpoint(
	ctx context.Context,
	hostID uint,
	requestOrigin string,
) (string, *AgentEndpointStatus, error) {
	if _, err := s.repo.GetByID(ctx, hostID); err != nil {
		return "", nil, err
	}
	endpoint := s.ResolveAgentEndpoint(ctx, requestOrigin)
	httpURL := strings.TrimRight(strings.TrimSpace(endpoint.HTTPURL), "/")
	if httpURL == "" {
		httpURL = "http://localhost:17800"
	}
	cmd := fmt.Sprintf(
		"curl -sSL %s/api/v1/agent/install.sh | bash -s -- --install-dir=%s/ --host-id %d",
		httpURL,
		"$HOME/.stx/agent",
		hostID,
	)
	return cmd, endpoint, nil
}

func buildGRPCExposeCommands(rt k8s.LocalRuntime) *AgentEndpointExposeCommands {
	release := strings.TrimSpace(rt.HelmRelease)
	if release == "" {
		release = "stx"
	}
	ns := strings.TrimSpace(rt.Namespace)
	if ns == "" {
		ns = "stx"
	}
	return &AgentEndpointExposeCommands{
		NodePort: fmt.Sprintf(
			"helm upgrade %s %s -n %s --reuse-values --set grpc.service.type=NodePort",
			release,
			defaultHelmChartOCI,
			ns,
		),
		LoadBalancer: fmt.Sprintf(
			"helm upgrade %s %s -n %s --reuse-values --set grpc.service.type=LoadBalancer",
			release,
			defaultHelmChartOCI,
			ns,
		),
	}
}

func validateOptionalHTTPURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || controlplaneurl.NormalizeBaseURL(trimmed) == "" {
		return "", fmt.Errorf("%w: external_url must be a valid http:// or https:// URL", ErrAgentEndpointInvalid)
	}
	return trimmed, nil
}

func validateOptionalGRPCAddr(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.Contains(trimmed, "://") || strings.Contains(trimmed, "/") {
		return "", fmt.Errorf("%w: grpc_addr must be host:port without scheme or path", ErrAgentEndpointInvalid)
	}
	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil || strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("%w: grpc_addr must be in host:port format", ErrAgentEndpointInvalid)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return "", fmt.Errorf("%w: grpc_addr port must be between 1 and 65535", ErrAgentEndpointInvalid)
	}
	return trimmed, nil
}

func IsLoopbackURL(raw string) bool {
	return controlplaneurl.IsLoopbackURL(raw)
}

func SanitizeForwardedHost(raw string) string {
	return controlplaneurl.SanitizeForwardedHost(raw)
}

func ExtractRequestOriginFromHeaders(req *http.Request) string {
	return controlplaneurl.ExtractRequestOrigin(req)
}

func extractRequestOriginFromHTTP(req *http.Request) string {
	return controlplaneurl.ExtractBrowserBaseURL(req)
}
