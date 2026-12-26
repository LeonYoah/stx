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
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"go.uber.org/zap"
)

const DefaultHeartbeatTimeout = 30 * time.Second

type Service struct {
	repo             *Repository
	clusterRepo      *cluster.Repository
	heartbeatTimeout time.Duration
	controlPlaneAddr string
	publicURL        string
	grpcPort         int
	grpcExternalAddr string
	processStartedAt time.Time

	k8sProbeMu            sync.Mutex
	k8sProbeRunning       bool
	onHostDeleted         func(ctx context.Context, hostID uint)
	detectLocalRuntime    func() k8s.LocalRuntime
	probeLocalGRPCService func(context.Context, k8s.LocalRuntime) k8s.LocalGRPCServiceStatus
}

func (s *Service) SetOnHostDeleted(fn func(ctx context.Context, hostID uint)) {
	s.onHostDeleted = fn
}

func (s *Service) SetGRPCConfig(port int, externalAddr string) {
	if port > 0 {
		s.grpcPort = port
	}
	s.grpcExternalAddr = strings.TrimSpace(externalAddr)
}

type ServiceConfig struct {
	HeartbeatTimeout time.Duration
	ControlPlaneAddr string
	PublicURL        string
	GRPCPort         int
	GRPCExternalAddr string
}

func NewService(repo *Repository, clusterRepo *cluster.Repository, cfg *ServiceConfig) *Service {
	timeout := DefaultHeartbeatTimeout
	controlPlaneAddr := ""
	publicURL := ""
	grpcPort := 17890
	grpcExternalAddr := ""

	if cfg != nil {
		if cfg.HeartbeatTimeout > 0 {
			timeout = cfg.HeartbeatTimeout
		}
		controlPlaneAddr = strings.TrimSpace(cfg.ControlPlaneAddr)
		publicURL = strings.TrimSpace(cfg.PublicURL)
		if cfg.GRPCPort > 0 {
			grpcPort = cfg.GRPCPort
		}
		if strings.TrimSpace(cfg.GRPCExternalAddr) != "" {
			grpcExternalAddr = strings.TrimSpace(cfg.GRPCExternalAddr)
		}
	}

	return &Service{
		repo:                  repo,
		clusterRepo:           clusterRepo,
		heartbeatTimeout:      timeout,
		controlPlaneAddr:      controlPlaneAddr,
		publicURL:             publicURL,
		grpcPort:              grpcPort,
		grpcExternalAddr:      grpcExternalAddr,
		processStartedAt:      time.Now(),
		detectLocalRuntime:    k8s.DetectLocalRuntime,
		probeLocalGRPCService: k8s.ProbeLocalGRPCService,
	}
}

func (s *Service) GetProcessStartedAt() time.Time {
	return s.processStartedAt
}

func (s *Service) Create(ctx context.Context, req *CreateHostRequest) (*Host, error) {

	if req.Name == "" {
		return nil, ErrHostNameEmpty
	}

	hostType := req.HostType
	if hostType == "" {
		hostType = HostTypeBareMetal
	}

	if !hostType.IsValid() {
		return nil, ErrHostTypeInvalid
	}

	env, err := environment.ParseResource(req.Environment)
	if err != nil {
		return nil, err
	}
	host := &Host{
		Environment: env,
		Name:        req.Name,
		HostType:    hostType,
		Description: req.Description,
		Status:      HostStatusPending,
	}

	switch hostType {
	case HostTypeBareMetal:
		if err := s.validateBareMetalHost(req, host); err != nil {
			return nil, err
		}
	case HostTypeDocker:
		if err := s.validateDockerHost(req, host); err != nil {
			return nil, err
		}
	case HostTypeKubernetes:
		if err := s.validateK8sHost(req, host); err != nil {
			return nil, err
		}
	}

	if err := s.repo.Create(ctx, host); err != nil {
		return nil, err
	}

	return host, nil
}

func (s *Service) validateBareMetalHost(req *CreateHostRequest, host *Host) error {

	if !ValidateIPAddress(req.IPAddress) {
		return ErrHostIPInvalid
	}

	sshPort := req.SSHPort
	if sshPort == 0 {
		sshPort = 22
	}

	host.IPAddress = req.IPAddress
	host.SSHPort = sshPort
	host.AgentStatus = AgentStatusNotInstalled
	return nil
}

func (s *Service) validateDockerHost(req *CreateHostRequest, host *Host) error {

	if !ValidateDockerAPIURL(req.DockerAPIURL) {
		return ErrDockerAPIURLInvalid
	}

	host.DockerAPIURL = req.DockerAPIURL
	host.DockerTLSEnabled = req.DockerTLSEnabled
	host.DockerCertPath = req.DockerCertPath

	return nil
}

func (s *Service) validateK8sHost(req *CreateHostRequest, host *Host) error {

	authMode := strings.TrimSpace(req.K8sAuthMode)
	if authMode == "" {
		authMode = "kubeconfig"
	}
	accessMode := strings.TrimSpace(req.K8sAccessMode)
	if accessMode == "" {
		accessMode = inferK8sAccessMode(authMode)
	}
	if !ValidateK8sAccessMode(accessMode) {
		return fmt.Errorf("%w: %q", ErrK8sAccessModeInvalid, accessMode)
	}

	host.K8sAuthMode = authMode
	host.K8sAccessMode = accessMode
	host.K8sNamespace = strings.TrimSpace(req.K8sNamespace)
	if host.K8sNamespace == "" {
		host.K8sNamespace = "default"
	}
	host.K8sDefaultServiceAccount = strings.TrimSpace(req.K8sDefaultServiceAccount)

	switch authMode {
	case "in_cluster":
		runtime := detectLocalRuntime()
		if !runtime.InPod {
			return fmt.Errorf("%w: %q", ErrK8sAuthModeInvalid, authMode)
		}
		host.K8sAPIURL = runtime.APIURL
		host.K8sKubeconfig = ""
		host.K8sToken = ""
		host.K8sCACert = ""
		host.K8sInsecureSkipTLS = false
		host.K8sCredentialExpiresAt = nil
	case "kubeconfig":
		if strings.TrimSpace(req.K8sKubeconfig) == "" {
			return ErrK8sCredentialsRequired
		}
		apiOverride := strings.TrimSpace(req.K8sAPIURL)
		if apiOverride != "" && !ValidateK8sAPIURL(apiOverride) {
			return ErrK8sAPIURLInvalid
		}
		normalized, serverURL, err := k8s.NormalizeKubeconfig(req.K8sKubeconfig, req.K8sContext, apiOverride)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrK8sKubeconfigInvalid, err)
		}
		if serverURL != "" {
			host.K8sAPIURL = serverURL
		}

		kubeconfigEnc, err := secretbox.Encrypt(normalized)
		if err != nil {
			return err
		}
		host.K8sKubeconfig = kubeconfigEnc
		host.K8sToken = ""
		host.K8sCACert = ""
		host.K8sInsecureSkipTLS = false
		host.K8sCredentialExpiresAt = k8s.ExtractCredentialsExpiry(&k8s.Credentials{
			AuthMode:   k8s.AuthModeKubeconfig,
			Kubeconfig: normalized,
		})
	case "token":
		apiURL := strings.TrimSpace(req.K8sAPIURL)
		if !ValidateK8sAPIURL(apiURL) {
			return ErrK8sAPIURLInvalid
		}
		token := strings.TrimSpace(req.K8sToken)
		if token == "" {
			return ErrK8sCredentialsRequired
		}
		tokenEnc, err := secretbox.Encrypt(token)
		if err != nil {
			return err
		}
		host.K8sAPIURL = strings.TrimRight(apiURL, "/")
		host.K8sKubeconfig = ""
		host.K8sToken = tokenEnc
		host.K8sInsecureSkipTLS = req.K8sInsecureSkipTLS
		if !req.K8sInsecureSkipTLS {
			host.K8sCACert = strings.TrimSpace(req.K8sCACert)
		} else {
			host.K8sCACert = ""
		}
		host.K8sCredentialExpiresAt = k8s.ExtractCredentialsExpiry(&k8s.Credentials{
			AuthMode: k8s.AuthModeToken,
			Token:    token,
		})
	default:
		return fmt.Errorf("%w: %q", ErrK8sAuthModeInvalid, authMode)
	}

	return nil
}

func (s *Service) Get(ctx context.Context, id uint) (*Host, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *Service) GetByIP(ctx context.Context, ip string) (*Host, error) {
	return s.repo.GetByIP(ctx, ip)
}

func (s *Service) GetByAgentID(ctx context.Context, agentID string) (*Host, error) {
	return s.repo.GetByAgentID(ctx, agentID)
}

func (s *Service) List(ctx context.Context, filter *HostFilter) ([]*Host, int64, error) {
	return s.repo.List(ctx, filter, s.heartbeatTimeout, s.processStartedAt)
}

func (s *Service) ListWithInfo(ctx context.Context, filter *HostFilter) ([]*HostInfo, int64, error) {
	hosts, total, err := s.repo.List(ctx, filter, s.heartbeatTimeout, s.processStartedAt)
	if err != nil {
		return nil, 0, err
	}

	infos := make([]*HostInfo, len(hosts))
	for i, h := range hosts {
		infos[i] = h.ToHostInfo(s.heartbeatTimeout, s.processStartedAt)
	}

	return infos, total, nil
}

func (s *Service) Update(ctx context.Context, id uint, req *UpdateHostRequest) (*Host, error) {

	host, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if req.Name != nil {
		if *req.Name == "" {
			return nil, ErrHostNameEmpty
		}
		host.Name = *req.Name
	}

	if req.Environment != nil {
		host.Environment, err = environment.ParseRequired(*req.Environment)
		if err != nil {
			return nil, err
		}
	} else if strings.TrimSpace(host.Environment) == "" {
		host.Environment = environment.Default
	}
	if req.Description != nil {
		host.Description = *req.Description
	}

	switch host.HostType {
	case HostTypeBareMetal, "":
		if err := s.updateBareMetalFields(req, host); err != nil {
			return nil, err
		}
	case HostTypeDocker:
		if err := s.updateDockerFields(req, host); err != nil {
			return nil, err
		}
	case HostTypeKubernetes:
		if err := s.updateK8sFields(req, host); err != nil {
			return nil, err
		}
	}

	if err := s.repo.Update(ctx, host); err != nil {
		return nil, err
	}

	return host, nil
}

func (s *Service) updateBareMetalFields(req *UpdateHostRequest, host *Host) error {
	if req.IPAddress != nil {
		if !ValidateIPAddress(*req.IPAddress) {
			return ErrHostIPInvalid
		}
		host.IPAddress = *req.IPAddress
	}

	if req.SSHPort != nil {
		host.SSHPort = *req.SSHPort
	}
	return nil
}

func (s *Service) updateDockerFields(req *UpdateHostRequest, host *Host) error {
	if req.DockerAPIURL != nil {
		if !ValidateDockerAPIURL(*req.DockerAPIURL) {
			return ErrDockerAPIURLInvalid
		}
		host.DockerAPIURL = *req.DockerAPIURL
	}

	if req.DockerTLSEnabled != nil {
		host.DockerTLSEnabled = *req.DockerTLSEnabled
	}

	if req.DockerCertPath != nil {
		host.DockerCertPath = *req.DockerCertPath
	}
	return nil
}

func (s *Service) updateK8sFields(req *UpdateHostRequest, host *Host) error {
	authModeChanged := req.K8sAuthMode != nil && strings.TrimSpace(*req.K8sAuthMode) != strings.TrimSpace(host.K8sAuthMode)
	authMode := strings.TrimSpace(host.K8sAuthMode)
	if req.K8sAuthMode != nil {
		authMode = strings.TrimSpace(*req.K8sAuthMode)
	}
	if authMode == "" {
		authMode = "kubeconfig"
	}
	if authMode != "kubeconfig" && authMode != "token" && authMode != string(k8s.AuthModeInCluster) {
		return fmt.Errorf("%w: %q", ErrK8sAuthModeInvalid, authMode)
	}
	host.K8sAuthMode = authMode

	if req.K8sAccessMode != nil {
		accessMode := strings.TrimSpace(*req.K8sAccessMode)
		if accessMode == "" {
			accessMode = inferK8sAccessMode(authMode)
		}
		if !ValidateK8sAccessMode(accessMode) {
			return fmt.Errorf("%w: %q", ErrK8sAccessModeInvalid, accessMode)
		}
		host.K8sAccessMode = accessMode
	} else if authModeChanged && strings.TrimSpace(host.K8sAccessMode) == "" {
		host.K8sAccessMode = inferK8sAccessMode(authMode)
	}

	credentialOrNSChanged := authModeChanged
	if req.K8sNamespace != nil {
		ns := strings.TrimSpace(*req.K8sNamespace)
		if ns == "" {
			ns = "default"
		}
		if ns != host.K8sNamespace {
			credentialOrNSChanged = true
		}
		host.K8sNamespace = ns
	}
	if req.K8sDefaultServiceAccount != nil {
		host.K8sDefaultServiceAccount = strings.TrimSpace(*req.K8sDefaultServiceAccount)
	}

	var ctxOverride string
	if req.K8sContext != nil {
		ctxOverride = strings.TrimSpace(*req.K8sContext)
	}
	var urlOverride string
	if req.K8sAPIURL != nil {
		urlOverride = strings.TrimSpace(*req.K8sAPIURL)
	}

	switch authMode {
	case "in_cluster":
		runtime := detectLocalRuntime()
		if !runtime.InPod {
			return fmt.Errorf("%w: %q", ErrK8sAuthModeInvalid, authMode)
		}
		if strings.TrimSpace(runtime.APIURL) != "" && runtime.APIURL != host.K8sAPIURL {
			credentialOrNSChanged = true
		}
		host.K8sAPIURL = runtime.APIURL
		host.K8sKubeconfig = ""
		host.K8sToken = ""
		host.K8sCACert = ""
		host.K8sInsecureSkipTLS = false
		host.K8sCredentialExpiresAt = nil
	case "kubeconfig":
		if urlOverride != "" && !ValidateK8sAPIURL(urlOverride) {
			return ErrK8sAPIURLInvalid
		}
		if req.K8sKubeconfig != nil && strings.TrimSpace(*req.K8sKubeconfig) != "" {
			normalized, serverURL, err := k8s.NormalizeKubeconfig(*req.K8sKubeconfig, ctxOverride, urlOverride)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrK8sKubeconfigInvalid, err)
			}
			enc, err := secretbox.Encrypt(normalized)
			if err != nil {
				return err
			}
			host.K8sKubeconfig = enc
			credentialOrNSChanged = true
			if serverURL != "" {
				host.K8sAPIURL = serverURL
			}
			host.K8sCredentialExpiresAt = k8s.ExtractCredentialsExpiry(&k8s.Credentials{
				AuthMode:   k8s.AuthModeKubeconfig,
				Kubeconfig: normalized,
			})
		} else {
			if strings.TrimSpace(host.K8sKubeconfig) == "" {
				return ErrK8sCredentialsRequired
			}

			plainKC, decErr := secretbox.Decrypt(host.K8sKubeconfig)
			if decErr != nil {
				return decErr
			}
			if ctxOverride != "" || (urlOverride != "" && strings.TrimRight(urlOverride, "/") != host.K8sAPIURL) {
				normalized, serverURL, err := k8s.NormalizeKubeconfig(plainKC, ctxOverride, urlOverride)
				if err != nil {
					return fmt.Errorf("%w: %v", ErrK8sKubeconfigInvalid, err)
				}
				enc, err := secretbox.Encrypt(normalized)
				if err != nil {
					return err
				}
				host.K8sKubeconfig = enc
				if serverURL != "" {
					host.K8sAPIURL = serverURL
				}
				plainKC = normalized
				credentialOrNSChanged = true
			}
			if authModeChanged || credentialOrNSChanged || host.K8sCredentialExpiresAt == nil {
				host.K8sCredentialExpiresAt = k8s.ExtractCredentialsExpiry(&k8s.Credentials{
					AuthMode:   k8s.AuthModeKubeconfig,
					Kubeconfig: plainKC,
				})
			}
		}
		host.K8sToken = ""
		host.K8sCACert = ""
		host.K8sInsecureSkipTLS = false
	case "token":
		if req.K8sAPIURL != nil {
			apiURL := strings.TrimSpace(*req.K8sAPIURL)
			if !ValidateK8sAPIURL(apiURL) {
				return ErrK8sAPIURLInvalid
			}
			trimmedURL := strings.TrimRight(apiURL, "/")
			if trimmedURL != host.K8sAPIURL {
				credentialOrNSChanged = true
			}
			host.K8sAPIURL = trimmedURL
		}
		if req.K8sToken != nil && strings.TrimSpace(*req.K8sToken) != "" {
			cleanToken := strings.TrimSpace(*req.K8sToken)
			enc, err := secretbox.Encrypt(cleanToken)
			if err != nil {
				return err
			}
			host.K8sToken = enc
			credentialOrNSChanged = true
			host.K8sCredentialExpiresAt = k8s.ExtractCredentialsExpiry(&k8s.Credentials{
				AuthMode: k8s.AuthModeToken,
				Token:    cleanToken,
			})
		}

		if req.K8sInsecureSkipTLS != nil {
			if *req.K8sInsecureSkipTLS != host.K8sInsecureSkipTLS {
				credentialOrNSChanged = true
			}
			host.K8sInsecureSkipTLS = *req.K8sInsecureSkipTLS
		}
		if host.K8sInsecureSkipTLS {
			if host.K8sCACert != "" {
				credentialOrNSChanged = true
			}
			host.K8sCACert = ""
		} else if req.K8sCACert != nil && strings.TrimSpace(*req.K8sCACert) != "" {
			host.K8sCACert = strings.TrimSpace(*req.K8sCACert)
			credentialOrNSChanged = true
		}
		if strings.TrimSpace(host.K8sAPIURL) == "" || !ValidateK8sAPIURL(host.K8sAPIURL) {
			return ErrK8sAPIURLInvalid
		}
		if strings.TrimSpace(host.K8sToken) == "" {
			return ErrK8sCredentialsRequired
		}
		host.K8sKubeconfig = ""
		if authModeChanged && (req.K8sToken == nil || strings.TrimSpace(*req.K8sToken) == "") {
			if plainTok, decErr := secretbox.Decrypt(host.K8sToken); decErr == nil {
				host.K8sCredentialExpiresAt = k8s.ExtractCredentialsExpiry(&k8s.Credentials{
					AuthMode: k8s.AuthModeToken,
					Token:    plainTok,
				})
			}
		}
	}
	if credentialOrNSChanged {

		host.K8sPermissionMode = ""
	}
	return nil
}

func (s *Service) Delete(ctx context.Context, id uint) error {

	host, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}

	if s.clusterRepo != nil {
		nodes, err := s.clusterRepo.GetNodesByHostID(ctx, id)
		if err != nil {
			return err
		}
		for _, node := range nodes {
			if cluster.NodeHasActiveProcess(node) {
				return ErrHostHasRunningNode
			}
		}
		clusters, err := s.clusterRepo.GetClustersWithHostID(ctx, id)
		if err != nil {
			return err
		}
		if len(clusters) > 0 {
			return ErrHostHasCluster
		}
	}

	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	if host.HostType == HostTypeKubernetes && strings.TrimSpace(host.K8sAuthMode) == string(k8s.AuthModeInCluster) {
		if err := writeLocalClusterDismissedMarker(); err != nil {
			logger.WarnF(ctx, "[Host] write local-cluster dismissed marker failed: %v", err)
		}
	}
	if s.onHostDeleted != nil {
		s.onHostDeleted(ctx, id)
	}
	return nil
}

func (s *Service) GetAssociatedClusters(ctx context.Context, hostID uint) ([]*cluster.Cluster, error) {
	if s.clusterRepo == nil {
		return nil, nil
	}
	return s.clusterRepo.GetClustersWithHostID(ctx, hostID)
}

func (s *Service) UpdateAgentStatus(ctx context.Context, hostID uint, ipAddress string, agentID string, version string, systemInfo *SystemInfo, hostname string, localIPs []string) (*Host, error) {
	var host *Host
	var err error
	created := false
	matchBy := ""

	if hostID > 0 {
		host, err = s.repo.GetByID(ctx, hostID)
		if err != nil && !errors.Is(err, ErrHostNotFound) {
			return nil, err
		}
		if host != nil {
			matchBy = "host_id"
		}
	}

	if host == nil && ipAddress != "" {
		host, err = s.repo.GetByIP(ctx, ipAddress)
		if err != nil && !errors.Is(err, ErrHostNotFound) {
			return nil, err
		}
		if host != nil {
			matchBy = "ip"
		}
	}

	if host == nil && hostname != "" {
		namedHost, err := s.repo.GetByName(ctx, hostname)
		if err == nil && namedHost != nil && (namedHost.AgentStatus == AgentStatusNotInstalled || namedHost.AgentStatus == "") {
			host = namedHost
			matchBy = "hostname"
		}
	}

	if host == nil {
		host, err = s.autoCreateHostForAgent(ctx, ipAddress, agentID, hostname)
		if err != nil {
			return nil, err
		}
		created = true
		matchBy = "auto_created"
	}

	if !created && shouldCorrectHostIP(host.IPAddress, ipAddress, localIPs) {
		oldIP := host.IPAddress
		host.IPAddress = ipAddress
		if err := s.repo.Update(ctx, host); err != nil {
			return nil, err
		}
		logger.Info(ctx, "updated host IP from agent registration",
			zap.Uint("host_id", host.ID),
			zap.String("host_name", host.Name),
			zap.String("agent_id", agentID),
			zap.String("old_ip", oldIP),
			zap.String("new_ip", ipAddress),
			zap.Strings("local_ips", localIPs),
		)
	}

	if err := s.repo.UpdateAgentStatus(ctx, host.ID, AgentStatusInstalled, agentID, version); err != nil {
		return nil, err
	}

	if systemInfo != nil {
		if err := s.repo.UpdateSystemInfo(ctx, host.ID, systemInfo.OSType, systemInfo.Arch, systemInfo.CPUCores, systemInfo.TotalMemory, systemInfo.TotalDisk); err != nil {
			return nil, err
		}
	}

	updated, err := s.repo.GetByID(ctx, host.ID)
	if err != nil {
		return nil, err
	}

	logger.Info(ctx, "host bound to agent",
		zap.Uint("host_id", updated.ID),
		zap.String("host_name", updated.Name),
		zap.String("agent_id", agentID),
		zap.String("match_by", matchBy),
		zap.Bool("auto_created", created),
		zap.String("ip", updated.IPAddress),
		zap.String("version", version),
	)
	return updated, nil
}

func shouldCorrectHostIP(storedIP, reportedIP string, localIPs []string) bool {
	reported := strings.TrimSpace(reportedIP)
	if reported == "" || isLoopbackOrLocalhost(reported) {
		return false
	}

	stored := strings.TrimSpace(storedIP)
	if stored == "" || isLoopbackOrLocalhost(stored) {
		return true
	}
	if stored == reported {
		return false
	}

	if len(localIPs) == 0 {

		return false
	}
	return !ipInList(stored, localIPs)
}

func isLoopbackOrLocalhost(ip string) bool {
	switch strings.TrimSpace(ip) {
	case "127.0.0.1", "::1", "localhost":
		return true
	default:
		return false
	}
}

func ipInList(target string, ips []string) bool {
	target = strings.TrimSpace(target)
	for _, ip := range ips {
		if strings.TrimSpace(ip) == target {
			return true
		}
	}
	return false
}

func (s *Service) autoCreateHostForAgent(ctx context.Context, ipAddress string, agentID string, hostname string) (*Host, error) {
	name := strings.TrimSpace(hostname)
	if name == "" {
		name = "agent-" + agentID
	}
	if len(name) > 100 {
		name = name[:97] + "..."
	}

	createReq := &CreateHostRequest{
		Name:        name,
		HostType:    HostTypeBareMetal,
		IPAddress:   ipAddress,
		Description: "Auto-created from agent registration",
	}
	h, err := s.Create(ctx, createReq)
	if err != nil && errors.Is(err, ErrHostNameDuplicate) {

		createReq.Name = name + "-" + agentID
		if len(createReq.Name) > 100 {
			createReq.Name = createReq.Name[:97] + "..."
		}
		h, err = s.Create(ctx, createReq)
	}
	if err != nil {
		return nil, err
	}
	return h, nil
}

func (s *Service) UpdateAgentStatusByID(ctx context.Context, hostID uint, status AgentStatus, agentID string, version string) error {
	return s.repo.UpdateAgentStatus(ctx, hostID, status, agentID, version)
}

func (s *Service) UpdateHeartbeat(ctx context.Context, agentID string, cpuUsage, memoryUsage, diskUsage float64) error {
	return s.UpdateHeartbeatWithTimezone(ctx, agentID, cpuUsage, memoryUsage, diskUsage, "")
}

func (s *Service) GetByIDs(ctx context.Context, ids []uint) (map[uint]*Host, error) {
	hosts, err := s.repo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uint]*Host, len(hosts))
	for _, h := range hosts {
		if h != nil {
			out[h.ID] = h
		}
	}
	return out, nil
}

func (s *Service) UpdateHeartbeatWithTimezone(ctx context.Context, agentID string, cpuUsage, memoryUsage, diskUsage float64, timezone string) error {
	return s.repo.UpdateHeartbeatByAgentID(ctx, agentID, cpuUsage, memoryUsage, diskUsage, timezone)
}

func (s *Service) UpdateHeartbeatByID(ctx context.Context, hostID uint, cpuUsage, memoryUsage, diskUsage float64) error {
	return s.repo.UpdateHeartbeat(ctx, hostID, cpuUsage, memoryUsage, diskUsage, "")
}

func (s *Service) MarkOfflineHosts(ctx context.Context) (int64, error) {
	return s.repo.MarkOfflineHosts(ctx, s.heartbeatTimeout)
}

func (s *Service) CheckAndMarkOffline(ctx context.Context, hostID uint) (bool, error) {
	host, err := s.repo.GetByID(ctx, hostID)
	if err != nil {
		return false, err
	}

	if host.AgentStatus != AgentStatusInstalled {
		return false, nil
	}

	if !host.IsOnline(s.heartbeatTimeout) {
		if err := s.repo.UpdateAgentStatus(ctx, hostID, AgentStatusOffline, host.AgentID, host.AgentVersion); err != nil {
			return false, err
		}
		return true, nil
	}

	return false, nil
}

func (s *Service) IsHostOnline(ctx context.Context, hostID uint) (bool, error) {
	host, err := s.repo.GetByID(ctx, hostID)
	if err != nil {
		return false, err
	}
	return host.IsOnline(s.heartbeatTimeout), nil
}

func (s *Service) GetInstallCommand(ctx context.Context, hostID uint) (string, error) {
	cmd, _, err := s.GetInstallCommandWithEndpoint(ctx, hostID, "")
	return cmd, err
}

type SystemInfo struct {
	OSType      string
	Arch        string
	CPUCores    int
	TotalMemory int64
	TotalDisk   int64
}

func (s *Service) GetHeartbeatTimeout() time.Duration {
	return s.heartbeatTimeout
}

func (s *Service) toClusterHostInfo(host *Host) *cluster.HostInfo {
	startedAt := s.processStartedAt
	return &cluster.HostInfo{
		ID:                       host.ID,
		Name:                     host.Name,
		HostType:                 string(host.HostType),
		Environment:              host.Environment,
		IPAddress:                host.IPAddress,
		AgentID:                  host.AgentID,
		AgentStatus:              string(host.AgentStatus),
		LastHeartbeat:            host.LastHeartbeat,
		ProcessStartedAt:         &startedAt,
		DiskUsage:                host.DiskUsage,
		Timezone:                 host.Timezone,
		K8sNamespace:             host.K8sNamespace,
		K8sDefaultServiceAccount: host.K8sDefaultServiceAccount,
		K8sAccessMode:            host.K8sAccessMode,
	}
}

func (s *Service) GetHostByID(ctx context.Context, id uint) (*cluster.HostInfo, error) {
	host, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.toClusterHostInfo(host), nil
}

func (s *Service) GetHostsByIDs(ctx context.Context, ids []uint) (map[uint]*cluster.HostInfo, error) {
	hosts, err := s.repo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uint]*cluster.HostInfo, len(hosts))
	for _, h := range hosts {
		if h != nil {
			out[h.ID] = s.toClusterHostInfo(h)
		}
	}
	return out, nil
}

func (s *Service) UpdateHostStatus(ctx context.Context, hostID uint, status HostStatus) error {
	return s.repo.UpdateFields(ctx, hostID, map[string]interface{}{
		"status": status,
	})
}

func (s *Service) UpdateDockerVersion(ctx context.Context, hostID uint, version string) error {
	host, err := s.repo.GetByID(ctx, hostID)
	if err != nil {
		return err
	}

	if host.HostType != HostTypeDocker {
		return ErrHostTypeInvalid
	}

	return s.repo.UpdateFields(ctx, hostID, map[string]interface{}{
		"docker_version": version,
		"status":         HostStatusConnected,
	})
}

func (s *Service) UpdateK8sVersion(ctx context.Context, hostID uint, version string) error {
	host, err := s.repo.GetByID(ctx, hostID)
	if err != nil {
		return err
	}

	if host.HostType != HostTypeKubernetes {
		return ErrHostTypeInvalid
	}

	return s.repo.UpdateFields(ctx, hostID, map[string]interface{}{
		"k8s_version": version,
		"status":      HostStatusConnected,
	})
}

func (s *Service) UpdateResourceUsage(ctx context.Context, hostID uint, cpuUsage, memoryUsage, diskUsage float64) error {
	now := time.Now().UTC()
	return s.repo.UpdateFields(ctx, hostID, map[string]interface{}{
		"cpu_usage":    cpuUsage,
		"memory_usage": memoryUsage,
		"disk_usage":   diskUsage,
		"last_check":   now,
	})
}

func (s *Service) defaultK8sNamespace(ctx context.Context, hostID uint) string {
	h, err := s.repo.GetByID(ctx, hostID)
	if err != nil || h == nil {
		return "default"
	}
	if h.K8sNamespace == "" {
		return "default"
	}
	return h.K8sNamespace
}

func (s *Service) updateK8sVersionAfterProbe(ctx context.Context, hostID uint, version, permissionMode string, credExpiresAt *time.Time) {
	updates := map[string]interface{}{
		"k8s_version": version,
		"status":      HostStatusConnected,
		"last_check":  time.Now().UTC(),
	}
	if permissionMode != "" {
		updates["k8s_permission_mode"] = permissionMode
	}
	if credExpiresAt != nil {
		updates["k8s_credential_expires_at"] = credExpiresAt.UTC()
	}
	if err := s.repo.UpdateFields(ctx, hostID, updates); err != nil {
		logger.WarnF(ctx, "[Host] update k8s probe metadata for host %d failed: %v", hostID, err)
	}
}
