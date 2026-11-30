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
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

type STXJavaProxyStatus struct {
	ClusterID   uint                   `json:"cluster_id"`
	ClusterName string                 `json:"cluster_name,omitempty"`
	NodeID      uint                   `json:"node_id,omitempty"`
	HostID      uint                   `json:"host_id,omitempty"`
	HostName    string                 `json:"host_name,omitempty"`
	HostIP      string                 `json:"host_ip,omitempty"`
	Role        string                 `json:"role,omitempty"`
	InstallDir  string                 `json:"install_dir,omitempty"`
	Version     string                 `json:"version,omitempty"`
	Service     string                 `json:"service,omitempty"`
	Managed     bool                   `json:"managed"`
	Running     bool                   `json:"running"`
	Healthy     bool                   `json:"healthy"`
	Endpoint    string                 `json:"endpoint,omitempty"`
	Port        int                    `json:"port,omitempty"`
	PID         int                    `json:"pid,omitempty"`
	LogPath     string                 `json:"log_path,omitempty"`
	Message     string                 `json:"message,omitempty"`
	JvmOpts     string                 `json:"jvm_opts,omitempty"`
	JvmMemory   map[string]interface{} `json:"jvm_memory,omitempty"`
}

type UpdateSTXJavaProxyConfigRequest struct {
	JvmOpts *string `json:"jvm_opts"`
	Port    *int    `json:"port,omitempty"`
	Restart *bool   `json:"restart,omitempty"`
}

type STXJavaProxyLogPreviewResult struct {
	ClusterID uint   `json:"cluster_id"`
	LogPath   string `json:"log_path,omitempty"`
	Lines     int    `json:"lines,omitempty"`
	Logs      string `json:"logs,omitempty"`
}

func (s *Service) GetSTXJavaProxyStatus(ctx context.Context, clusterID uint) (*STXJavaProxyStatus, error) {
	return s.executeSTXJavaProxyCommand(ctx, clusterID, "status")
}

func (s *Service) StartSTXJavaProxy(ctx context.Context, clusterID uint) (*STXJavaProxyStatus, error) {
	return s.executeSTXJavaProxyCommand(ctx, clusterID, "start")
}

func (s *Service) StopSTXJavaProxy(ctx context.Context, clusterID uint) (*STXJavaProxyStatus, error) {
	return s.executeSTXJavaProxyCommand(ctx, clusterID, "stop")
}

func (s *Service) RestartSTXJavaProxy(ctx context.Context, clusterID uint) (*STXJavaProxyStatus, error) {
	return s.executeSTXJavaProxyCommand(ctx, clusterID, "restart")
}

func (s *Service) GetSTXJavaProxyServiceLog(
	ctx context.Context,
	clusterID uint,
	lines int,
) (*STXJavaProxyLogPreviewResult, error) {
	if lines <= 0 {
		lines = 200
	}
	clusterInfo, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	if clusterInfo.IsKubernetes() {
		targetSpec, targetCode, targetErr := s.ResolveK8sCompanionProxyTarget(ctx, clusterInfo)
		if targetErr != nil {
			return nil, targetErr
		}
		mode := targetSpec.JavaProxy.Mode
		if mode == k8s.JavaProxyModeDisabled || mode == k8s.JavaProxyModeExternal {
			return nil, fmt.Errorf("cluster: proxy logs are unavailable in %s mode", mode)
		}
		proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
		podName, logs, err := proxyMgr.GetProxyLogsWithSpec(ctx, targetSpec, targetCode, int64(lines))
		result := &STXJavaProxyLogPreviewResult{ClusterID: clusterID, LogPath: podName, Lines: lines, Logs: logs}
		if err != nil {
			return result, err
		}
		return result, nil
	}
	node, hostInfo, err := s.pickSTXJavaProxyNode(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	status, err := s.GetSTXJavaProxyStatus(ctx, clusterID)
	if err != nil && status == nil {
		return nil, err
	}
	logPath := strings.TrimSpace(status.LogPath)
	if logPath == "" {
		installDir := strings.TrimSpace(node.InstallDir)
		if installDir == "" {
			installDir = strings.TrimSpace(clusterInfo.InstallDir)
		}
		if installDir == "" {
			installDir = seatunnel.DefaultInstallDir("")
		}
		logPath = fmt.Sprintf("%s/.stx/stx-java-proxy/service.log", installDir)
	}
	success, message, sendErr := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "get_logs", map[string]string{
		"log_file": logPath,
		"lines":    fmt.Sprintf("%d", lines),
		"mode":     "tail",
	})
	result := &STXJavaProxyLogPreviewResult{
		ClusterID: clusterID,
		LogPath:   logPath,
		Lines:     lines,
		Logs:      message,
	}
	if sendErr != nil {
		return result, fmt.Errorf("failed to preview stx-java-proxy service log: %w", sendErr)
	}
	if !success {
		return result, fmt.Errorf("%s", firstNonEmpty(message, "failed to preview stx-java-proxy service log"))
	}
	return result, nil
}

func (s *Service) executeSTXJavaProxyCommand(ctx context.Context, clusterID uint, commandType string) (*STXJavaProxyStatus, error) {
	clusterInfo, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	if clusterInfo.IsKubernetes() {
		return s.executeK8sSTXJavaProxyCommand(ctx, clusterInfo, commandType)
	}
	if s.agentSender == nil {
		return nil, fmt.Errorf("agent sender is not configured")
	}
	if s.hostProvider == nil {
		return nil, fmt.Errorf("host provider is not configured")
	}

	node, hostInfo, err := s.pickSTXJavaProxyNode(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	params := map[string]string{
		"service":     "stx_java_proxy",
		"cluster_id":  fmt.Sprintf("%d", clusterID),
		"node_id":     fmt.Sprintf("%d", node.ID),
		"install_dir": node.InstallDir,
		"version":     clusterInfo.Version,
	}
	if javaHome := strings.TrimSpace(node.JavaHome); javaHome != "" {
		params["java_home"] = javaHome
	}
	if (commandType == "start" || commandType == "restart") && strings.TrimSpace(s.assetBaseURL) != "" {
		params["asset_base_url"] = strings.TrimRight(strings.TrimSpace(s.assetBaseURL), "/")
	}
	if proxyCfg := clusterInfo.Config.GetSTXJavaProxyConfig(); proxyCfg != nil {
		if proxyCfg.Port > 0 {
			params["port"] = fmt.Sprintf("%d", proxyCfg.Port)
		}
		if strings.TrimSpace(proxyCfg.JvmOpts) != "" {
			params["jvm_opts"] = strings.TrimSpace(proxyCfg.JvmOpts)
		}
	} else if ports := clusterInfo.Config.GetPortConfig(); ports != nil && ports.JavaProxyPort > 0 {
		params["port"] = fmt.Sprintf("%d", ports.JavaProxyPort)
	}

	success, message, sendErr := s.agentSender.SendCommand(ctx, hostInfo.AgentID, commandType, params)
	status := decodeSTXJavaProxyStatus(clusterInfo, node, hostInfo, firstNonEmpty(message, errorString(sendErr)))
	if sendErr != nil {
		return status, sendErr
	}
	if !success {
		return status, fmt.Errorf("%s", firstNonEmpty(status.Message, parseCommandMessage(message), "stx-java-proxy command failed"))
	}
	return status, nil
}

func (s *Service) UpdateSTXJavaProxyConfig(
	ctx context.Context,
	clusterID uint,
	req *UpdateSTXJavaProxyConfigRequest,
) (*STXJavaProxyStatus, error) {
	if req == nil {
		return nil, fmt.Errorf("request cannot be empty")
	}
	clusterInfo, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	if clusterInfo.Config == nil {
		clusterInfo.Config = make(ClusterConfig)
	}

	proxyCfg := clusterInfo.Config.GetSTXJavaProxyConfig()
	if proxyCfg == nil {
		proxyCfg = &STXJavaProxyConfig{}
	}
	if req.JvmOpts != nil {
		proxyCfg.JvmOpts = strings.TrimSpace(*req.JvmOpts)
	}
	if req.Port != nil && *req.Port > 0 {
		proxyCfg.Port = *req.Port
	}
	clusterInfo.Config["stx_java_proxy"] = map[string]interface{}{
		"jvm_opts": proxyCfg.JvmOpts,
		"port":     proxyCfg.Port,
	}
	if proxyCfg.Port > 0 {
		ports := clusterInfo.Config.GetPortConfig()
		if ports == nil {
			ports = &ClusterPortConfig{}
		}
		ports.JavaProxyPort = proxyCfg.Port
		clusterInfo.Config["ports"] = ports
	}

	if infra.IsK8sSession(clusterInfo.InfraType) {
		if k8sRaw, ok := clusterInfo.Config["kubernetes"].(map[string]interface{}); ok {
			proxyRaw, _ := k8sRaw["java_proxy"].(map[string]interface{})
			if proxyRaw == nil {
				proxyRaw = map[string]interface{}{}
			}
			proxyRaw["jvm_opts"] = proxyCfg.JvmOpts
			if proxyCfg.Port > 0 {
				proxyRaw["port"] = proxyCfg.Port
			}
			k8sRaw["java_proxy"] = proxyRaw
			clusterInfo.Config["kubernetes"] = k8sRaw
		}
	} else if clusterInfo.IsK8sAppTemplate() {
		if appRaw, ok := clusterInfo.Config["kubernetes_application"].(map[string]interface{}); ok {
			proxyRaw, _ := appRaw["java_proxy"].(map[string]interface{})
			if proxyRaw == nil {
				proxyRaw = map[string]interface{}{}
			}
			proxyRaw["jvm_opts"] = proxyCfg.JvmOpts
			if proxyCfg.Port > 0 {
				proxyRaw["port"] = proxyCfg.Port
			}
			appRaw["java_proxy"] = proxyRaw
			clusterInfo.Config["kubernetes_application"] = appRaw
			delete(clusterInfo.Config, "kubernetes")
		}
	}

	if err := s.repo.Update(ctx, clusterInfo); err != nil {
		return nil, fmt.Errorf("failed to save cluster proxy configuration: %w", err)
	}

	shouldRestart := true
	if req.Restart != nil {
		shouldRestart = *req.Restart
	}

	if shouldRestart {
		return s.RestartSTXJavaProxy(ctx, clusterID)
	}
	return s.GetSTXJavaProxyStatus(ctx, clusterID)
}

func stxJavaProxyAutoStartEnabled(config ClusterConfig) bool {
	rawProxy, ok := config["stx_java_proxy"].(map[string]interface{})
	if !ok {
		return true
	}
	autoStart, exists := rawProxy["auto_start"].(bool)
	return !exists || autoStart
}

func (s *Service) EnsureSTXJavaProxyOnHost(ctx context.Context, hostID uint) {
	if s == nil || s.repo == nil || s.agentSender == nil || s.hostProvider == nil || hostID == 0 {
		return
	}
	clusters, err := s.repo.GetClustersWithHostID(ctx, hostID)
	if err != nil {
		logger.WarnF(ctx, "[Cluster] list clusters of host %d for stx-java-proxy failed: %v", hostID, err)
		return
	}
	for _, clusterInfo := range clusters {
		if clusterInfo == nil || !stxJavaProxyAutoStartEnabled(clusterInfo.Config) {
			continue
		}
		_, hostInfo, err := s.pickSTXJavaProxyNode(ctx, clusterInfo.ID)
		if err != nil || hostInfo == nil || hostInfo.ID != hostID {
			continue
		}
		if _, err := s.StartSTXJavaProxy(ctx, clusterInfo.ID); err != nil {
			logger.WarnF(ctx, "[Cluster] ensure stx-java-proxy for cluster %d on agent ready failed: %v", clusterInfo.ID, err)
			continue
		}
		logger.InfoF(ctx, "[Cluster] ensured stx-java-proxy for cluster %d after agent ready", clusterInfo.ID)
	}
}

func (s *Service) pickSTXJavaProxyNode(ctx context.Context, clusterID uint) (*NodeInfo, *HostInfo, error) {
	nodes, err := s.GetNodes(ctx, clusterID)
	if err != nil {
		return nil, nil, err
	}
	for _, node := range nodes {
		if node == nil || !node.IsOnline {
			continue
		}
		if node.Role != NodeRoleMaster && node.Role != NodeRoleMasterWorker {
			continue
		}
		hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
		if err != nil {
			continue
		}
		if hostInfo == nil || !hostInfo.IsOnline(s.heartbeatTimeout) || strings.TrimSpace(hostInfo.AgentID) == "" {
			continue
		}
		return node, hostInfo, nil
	}
	return nil, nil, fmt.Errorf("no online master node with agent available for stx-java-proxy management")
}

func decodeSTXJavaProxyStatus(clusterInfo *Cluster, node *NodeInfo, hostInfo *HostInfo, message string) *STXJavaProxyStatus {
	status := &STXJavaProxyStatus{
		ClusterID:   clusterInfo.ID,
		ClusterName: clusterInfo.Name,
		Version:     clusterInfo.Version,
		Service:     "stx_java_proxy",
		Message:     parseCommandMessage(message),
	}
	if node != nil {
		status.NodeID = node.ID
		status.HostID = node.HostID
		status.HostName = node.HostName
		status.HostIP = node.HostIP
		status.Role = string(node.Role)
		status.InstallDir = node.InstallDir
	}
	if hostInfo != nil {
		status.HostName = firstNonEmpty(status.HostName, hostInfo.Name)
		status.HostIP = firstNonEmpty(status.HostIP, hostInfo.IPAddress)
	}

	var payload STXJavaProxyStatus
	if err := json.Unmarshal([]byte(strings.TrimSpace(message)), &payload); err == nil {
		if payload.Service != "" {
			status.Service = payload.Service
		}
		status.Managed = payload.Managed
		status.Running = payload.Running
		status.Healthy = payload.Healthy
		status.Endpoint = payload.Endpoint
		status.Port = payload.Port
		status.PID = payload.PID
		status.LogPath = payload.LogPath
		status.Message = firstNonEmpty(payload.Message, status.Message)
		status.JvmOpts = payload.JvmOpts
		status.JvmMemory = payload.JvmMemory
	}
	if status.JvmOpts == "" && clusterInfo != nil {
		if proxyCfg := clusterInfo.Config.GetSTXJavaProxyConfig(); proxyCfg != nil {
			status.JvmOpts = proxyCfg.JvmOpts
		}
	}
	status.Endpoint = advertiseSTXJavaProxyEndpoint(status.Endpoint, status.HostIP, status.Port)
	return status
}

func advertiseSTXJavaProxyEndpoint(endpoint, hostIP string, port int) string {
	raw := strings.TrimSpace(endpoint)
	advertiseIP := strings.TrimSpace(hostIP)
	if raw == "" || advertiseIP == "" {
		return raw
	}
	if isLoopbackHost(advertiseIP) {
		return raw
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		host, portPart, splitErr := net.SplitHostPort(raw)
		if splitErr != nil {
			host = raw
			portPart = ""
		}
		if !isLoopbackHost(host) {
			return raw
		}
		if portPart == "" && port > 0 {
			portPart = strconv.Itoa(port)
		}
		if portPart == "" {
			return "http://" + advertiseIP
		}
		return "http://" + net.JoinHostPort(advertiseIP, portPart)
	}

	host := parsed.Hostname()
	if !isLoopbackHost(host) {
		return raw
	}
	portPart := parsed.Port()
	if portPart == "" && port > 0 {
		portPart = strconv.Itoa(port)
	}
	if portPart == "" {
		parsed.Host = advertiseIP
	} else {
		parsed.Host = net.JoinHostPort(advertiseIP, portPart)
	}
	return parsed.String()
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.ToLower(host))
	h = strings.Trim(h, "[]")
	if h == "" {
		return false
	}
	if h == "localhost" || h == "127.0.0.1" || h == "::1" || h == "0:0:0:0:0:0:0:1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
