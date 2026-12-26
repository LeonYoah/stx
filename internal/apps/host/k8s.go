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
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

func K8sCredentialsLoaderFromRepository(repo *Repository) k8s.CredentialsLoader {
	return func(ctx context.Context, hostID uint) (*k8s.Credentials, error) {
		h, err := repo.GetByID(ctx, hostID)
		if err != nil {
			if errors.Is(err, ErrHostNotFound) {
				return nil, fmt.Errorf("%w: %w", k8s.ErrHostNotFound, err)
			}
			return nil, err
		}
		if h == nil {
			return nil, fmt.Errorf("%w: %w", k8s.ErrHostNotFound, ErrHostNotFound)
		}
		kubeconfig, err := secretbox.Decrypt(h.K8sKubeconfig)
		if err != nil {
			return nil, err
		}
		token, err := secretbox.Decrypt(h.K8sToken)
		if err != nil {
			return nil, err
		}
		authMode := k8s.AuthMode(h.K8sAuthMode)
		if authMode == "" {
			authMode = k8s.AuthModeKubeconfig
		}
		return &k8s.Credentials{
			APIURL:          h.K8sAPIURL,
			AuthMode:        authMode,
			Kubeconfig:      kubeconfig,
			Token:           token,
			CACert:          h.K8sCACert,
			InsecureSkipTLS: h.K8sInsecureSkipTLS,
		}, nil
	}
}

type K8sTestConnectionResult struct {
	Connected           bool                `json:"connected"`
	ServerVersion       string              `json:"server_version,omitempty"`
	Message             string              `json:"message,omitempty"`
	ErrorCode           string              `json:"error_code,omitempty"`
	PermissionMode      k8s.PermissionMode  `json:"permission_mode,omitempty"`
	CanManageRBAC       bool                `json:"can_manage_rbac"`
	CanListNamespaces   bool                `json:"can_list_namespaces"`
	ControlPlaneSA      string              `json:"control_plane_sa,omitempty"`
	ServiceAccounts     []string            `json:"service_accounts,omitempty"`
	CredentialExpiresAt *time.Time          `json:"credential_expires_at,omitempty"`
	RBAC                []k8s.RBACCheckItem `json:"rbac"`
	ElapsedMs           int64               `json:"elapsed_ms"`
}

type K8sDraftTestRequest struct {
	HostID             uint   `json:"host_id,omitempty"`
	K8sAuthMode        string `json:"k8s_auth_mode"`
	K8sNamespace       string `json:"k8s_namespace"`
	K8sKubeconfig      string `json:"k8s_kubeconfig"`
	K8sContext         string `json:"k8s_context"`
	K8sAPIURL          string `json:"k8s_api_url"`
	K8sToken           string `json:"k8s_token"`
	K8sCACert          string `json:"k8s_ca_cert"`
	K8sInsecureSkipTLS bool   `json:"k8s_insecure_skip_tls"`
}

type InspectK8sKubeconfigRequest struct {
	Kubeconfig string `json:"kubeconfig"`
	Context    string `json:"context,omitempty"`
}

func runK8sProbe(ctx context.Context, mgr *k8s.ClientManager, hostID uint, targetNS string, credForMeta *k8s.Credentials) *K8sTestConnectionResult {
	start := time.Now()
	result := &K8sTestConnectionResult{
		RBAC:                []k8s.RBACCheckItem{},
		CredentialExpiresAt: k8s.ExtractCredentialsExpiry(credForMeta),
	}
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	version, err := mgr.ServerVersion(probeCtx, hostID)
	if err != nil {
		result.Message = err.Error()
		result.ErrorCode = k8s.ClassifyK8sError(err)
		result.ElapsedMs = time.Since(start).Milliseconds()
		return result
	}
	result.Connected = true
	result.ServerVersion = version

	items, err := mgr.PrecheckRBAC(probeCtx, hostID, targetNS)
	if err != nil {
		result.Connected = false
		result.Message = err.Error()
		result.ErrorCode = k8s.ClassifyK8sError(err)
		result.ElapsedMs = time.Since(start).Milliseconds()
		return result
	}
	result.RBAC = items
	result.PermissionMode = k8s.EvaluatePermissionMode(items)
	result.CanManageRBAC = k8s.CanManageRBAC(items)
	result.CanListNamespaces = k8s.CanListNamespaces(items)
	result.ControlPlaneSA = mgr.WhoAmIServiceAccount(probeCtx, hostID)

	if sas, saErr := mgr.ListNamespaceObjects(probeCtx, hostID, targetNS, "serviceaccounts"); saErr == nil && len(sas) > 0 {
		result.ServiceAccounts = sas
	}
	result.ElapsedMs = time.Since(start).Milliseconds()
	return result
}

func (h *Handler) buildK8sManager() (*k8s.ClientManager, error) {
	if h.k8sManager != nil {
		return h.k8sManager, nil
	}
	return nil, errK8sManagerNotConfigured
}

func (h *Handler) SetK8sClientManager(m *k8s.ClientManager) {
	h.k8sManager = m
}

type AdoptedRef struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

type AdoptedK8sWorkloadLookup func(ctx context.Context, hostID uint, namespace string) (map[string]AdoptedRef, error)

func (h *Handler) SetAdoptedK8sWorkloadLookup(fn AdoptedK8sWorkloadLookup) {
	h.adoptedLookup = fn
}

// @Summary 测试 K8s 主机连通性与 RBAC / Test kubernetes host connectivity and RBAC
// @Tags hosts
// @Produce json
// @Param id path int true "主机 ID / Host ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/{id}/test-connection [post]
func (h *Handler) TestK8sConnection(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid host id"})
		return
	}
	mgr, err := h.buildK8sManager()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	var credMeta *k8s.Credentials
	if h.service != nil && h.service.repo != nil {
		credMeta, _ = K8sCredentialsLoaderFromRepository(h.service.repo)(c.Request.Context(), uint(id))
	}
	targetNS := h.service.defaultK8sNamespace(c.Request.Context(), uint(id))
	result := runK8sProbe(c.Request.Context(), mgr, uint(id), targetNS, credMeta)

	if result.Connected {
		h.service.updateK8sVersionAfterProbe(c.Request.Context(), uint(id), result.ServerVersion, string(result.PermissionMode), result.CredentialExpiresAt)
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": result})
}

// @Summary 预检未保存 K8s 凭据连通性与 RBAC / Probe draft kubernetes credentials
// @Tags hosts
// @Accept json
// @Produce json
// @Param request body K8sDraftTestRequest true "预检请求 / Draft probe request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/k8s/test-connection [post]
func (h *Handler) TestK8sDraftConnection(c *gin.Context) {
	var req K8sDraftTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	mgr, err := h.buildK8sManager()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	authMode := strings.TrimSpace(req.K8sAuthMode)
	if authMode == "" {
		authMode = "kubeconfig"
	}
	targetNS := strings.TrimSpace(req.K8sNamespace)
	if targetNS == "" && req.HostID > 0 && h.service != nil {
		targetNS = h.service.defaultK8sNamespace(c.Request.Context(), req.HostID)
	}
	if targetNS == "" {
		targetNS = "default"
	}

	var storedCred *k8s.Credentials
	if req.HostID > 0 && h.service != nil && h.service.repo != nil {
		storedCred, _ = K8sCredentialsLoaderFromRepository(h.service.repo)(c.Request.Context(), req.HostID)
	}

	failInvalid := func(msg string) {
		c.JSON(http.StatusOK, gin.H{
			"error_msg": "",
			"data": &K8sTestConnectionResult{
				Connected: false,
				Message:   msg,
				ErrorCode: "invalid_config",
				RBAC:      []k8s.RBACCheckItem{},
			},
		})
	}

	var cred *k8s.Credentials
	switch authMode {
	case "kubeconfig":
		rawKC := strings.TrimSpace(req.K8sKubeconfig)
		if rawKC == "" && storedCred != nil {
			rawKC = storedCred.Kubeconfig
		}
		if rawKC == "" {
			failInvalid(ErrK8sCredentialsRequired.Error())
			return
		}
		apiOverride := strings.TrimSpace(req.K8sAPIURL)
		if apiOverride != "" && !ValidateK8sAPIURL(apiOverride) {
			failInvalid(ErrK8sAPIURLInvalid.Error())
			return
		}
		normalized, serverURL, normErr := k8s.NormalizeKubeconfig(rawKC, req.K8sContext, apiOverride)
		if normErr != nil {
			failInvalid(normErr.Error())
			return
		}
		cred = &k8s.Credentials{
			AuthMode:   k8s.AuthModeKubeconfig,
			APIURL:     serverURL,
			Namespace:  targetNS,
			Kubeconfig: normalized,
		}
	case "token":
		apiURL := strings.TrimSpace(req.K8sAPIURL)
		if apiURL == "" && storedCred != nil {
			apiURL = storedCred.APIURL
		}
		if !ValidateK8sAPIURL(apiURL) {
			failInvalid(ErrK8sAPIURLInvalid.Error())
			return
		}
		tok := strings.TrimSpace(req.K8sToken)
		if tok == "" && storedCred != nil && strings.TrimSpace(req.K8sToken) == "" {
			tok = storedCred.Token
		}
		if tok == "" {
			failInvalid(ErrK8sCredentialsRequired.Error())
			return
		}
		caCert := strings.TrimSpace(req.K8sCACert)
		if !req.K8sInsecureSkipTLS && caCert == "" && storedCred != nil {
			caCert = storedCred.CACert
		}
		cred = &k8s.Credentials{
			AuthMode:        k8s.AuthModeToken,
			APIURL:          strings.TrimRight(apiURL, "/"),
			Namespace:       targetNS,
			Token:           tok,
			CACert:          caCert,
			InsecureSkipTLS: req.K8sInsecureSkipTLS,
		}
	default:
		failInvalid(ErrK8sAuthModeInvalid.Error())
		return
	}

	result := runK8sProbe(c.Request.Context(), mgr.WithCredentials(cred), 0, targetNS, cred)
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": result})
}

// @Summary 解析 kubeconfig 上下文与警告 / Inspect kubeconfig contexts and warnings
// @Tags hosts
// @Accept json
// @Produce json
// @Param request body InspectK8sKubeconfigRequest true "解析请求 / Inspect request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/k8s/inspect-kubeconfig [post]
func (h *Handler) InspectK8sKubeconfig(c *gin.Context) {
	var req InspectK8sKubeconfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	res := k8s.InspectKubeconfig(req.Kubeconfig, req.Context)
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": res})
}

// @Summary 列出可见 namespace / List visible kubernetes namespaces
// @Tags hosts
// @Produce json
// @Param id path int true "主机 ID / Host ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/{id}/k8s/namespaces [get]
func (h *Handler) ListK8sNamespaces(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid host id"})
		return
	}
	mgr, err := h.buildK8sManager()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}
	namespaces, err := mgr.ListNamespaces(c.Request.Context(), uint(id))
	if err != nil {
		if apierrors.IsForbidden(err) {
			if k8sHost, getErr := h.service.repo.GetByID(c.Request.Context(), uint(id)); getErr == nil && k8sHost != nil &&
				strings.TrimSpace(k8sHost.K8sAuthMode) == string(k8s.AuthModeInCluster) {
				targetNamespaces := detectLocalRuntime().TargetNamespaces
				if targetNamespaces == nil {
					targetNamespaces = []string{}
				}
				c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": targetNamespaces})
				return
			}
			fallbackNS := h.service.defaultK8sNamespace(c.Request.Context(), uint(id))
			c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": []string{fallbackNS}})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error_msg": err.Error(), "data": []string{}})
		return
	}
	if namespaces == nil {
		namespaces = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": namespaces})
}

// @Summary 扫描可纳管 SeaTunnel 集群 / Discover adoptable SeaTunnel clusters
// @Tags hosts
// @Produce json
// @Param id path int true "主机 ID / Host ID"
// @Param namespace query string false "Namespace"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/{id}/k8s/discover [get]
func (h *Handler) DiscoverK8sSeaTunnelClusters(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid host id"})
		return
	}
	namespace := c.Query("namespace")
	if namespace == "" {
		namespace = h.service.defaultK8sNamespace(c.Request.Context(), uint(id))
	}
	mgr, err := h.buildK8sManager()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}
	discoverer := k8s.NewDiscoverer(mgr)
	clusters, err := discoverer.Discover(c.Request.Context(), uint(id), namespace)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error_msg": err.Error(), "data": []*k8s.DiscoveredCluster{}})
		return
	}
	if clusters == nil {
		clusters = []*k8s.DiscoveredCluster{}
	}
	if h.adoptedLookup != nil {
		if adopted, lookupErr := h.adoptedLookup(c.Request.Context(), uint(id), namespace); lookupErr == nil {
			for _, item := range clusters {
				for _, workloadName := range discoveredWorkloadNames(item) {
					if ref, ok := adopted[strings.ToLower(workloadName)]; ok {
						item.AlreadyAdopted = true
						item.AdoptedClusterID = ref.ID
						item.AdoptedClusterName = ref.Name
						break
					}
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": clusters})
}

func discoveredWorkloadNames(item *k8s.DiscoveredCluster) []string {
	names := make([]string, 0, 4)
	if item == nil {
		return names
	}
	if item.Master != nil {
		names = append(names, item.Master.Name)
	}
	if item.Worker != nil {
		names = append(names, item.Worker.Name)
	}
	if item.Hybrid != nil {
		names = append(names, item.Hybrid.Name)
	}
	if name := strings.TrimSpace(item.HybridWorkloadName); name != "" {
		names = append(names, name)
	}
	return names
}

// @Summary 列出 namespace 内已有对象 / List existing namespace objects by kind
// @Tags hosts
// @Produce json
// @Param id path int true "主机 ID / Host ID"
// @Param namespace path string true "Namespace"
// @Param kind query string true "secrets|all_secrets|serviceaccounts|pvcs|configmaps|sa_pull_secrets"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/{id}/k8s/namespaces/{namespace}/objects [get]
func (h *Handler) ListK8sNamespaceObjects(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid host id"})
		return
	}
	namespace := strings.TrimSpace(c.Param("namespace"))
	kind := strings.TrimSpace(c.DefaultQuery("kind", ""))
	if namespace == "" || kind == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "namespace and kind are required"})
		return
	}
	mgr, err := h.buildK8sManager()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}
	var names []string
	if kind == "sa_pull_secrets" {
		names, err = mgr.InspectServiceAccountPullSecrets(c.Request.Context(), uint(id), namespace, c.Query("sa"))
	} else {
		names, err = mgr.ListNamespaceObjects(c.Request.Context(), uint(id), namespace, kind)
	}
	if err != nil {
		if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
			c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": []string{}})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error_msg": err.Error(), "data": []string{}})
		return
	}
	if names == nil {
		names = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": names})
}

// @Summary 查询 K8s 节点标签与污点 / Inspect Kubernetes node labels and taints
// @Tags hosts
// @Produce json
// @Param id path int true "主机 ID / Host ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/{id}/k8s/node-scheduling [get]
func (h *Handler) GetK8sNodeScheduling(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid host id"})
		return
	}
	mgr, err := h.buildK8sManager()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}
	catalog, err := mgr.InspectNodeScheduling(c.Request.Context(), uint(id))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error_msg": err.Error(),
			"data": &k8s.NodeSchedulingCatalog{
				Available: false,
				Reason:    "error",
				Labels:    []k8s.NodeLabelOption{},
				Taints:    []k8s.NodeTaintOption{},
				Nodes:     []k8s.NodeSchedulingSummary{},
			},
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": catalog})
}

// @Summary 本集群运行时信息与登记状态 / Local in-cluster runtime and registration state
// @Tags hosts
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/hosts/k8s/local [get]
func (h *Handler) GetLocalCluster(c *gin.Context) {
	info, err := h.service.LocalClusterInfo(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": info})
}

// @Summary 登记本集群为 K8s 主机 / Register the local in-cluster host
// @Tags hosts
// @Produce json
// @Success 200 {object} CreateHostResponse
// @Router /api/v1/hosts/k8s/local [post]
func (h *Handler) RegisterLocalCluster(c *gin.Context) {
	var req struct {
		Environment string `json:"environment"`
	}
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, CreateHostResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	if !h.checkCreateEnvironmentAdmin(c, req.Environment) {
		return
	}
	host, err := h.service.ensureLocalCluster(c.Request.Context(), true, req.Environment)
	if err != nil {
		if errors.Is(err, ErrLocalClusterUnavailable) {
			c.JSON(http.StatusBadRequest, CreateHostResponse{ErrorMsg: err.Error()})
			return
		}
		c.JSON(h.getStatusCodeForError(err), CreateHostResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"create", "host", audit.UintID(host.ID), host.Name, hostWriteAuditDetails("host.k8s-local-register", host.Environment))
	logger.InfoF(c.Request.Context(), "[Host] 登记本集群主机成功: %s (type: %s)", host.Name, host.HostType)
	c.JSON(http.StatusOK, CreateHostResponse{Data: host.ToHostInfo(h.service.GetHeartbeatTimeout(), h.service.GetProcessStartedAt())})
}

var runK8sHostPeriodicProbe = runK8sProbe

func (s *Service) ProbeK8sHosts(ctx context.Context, mgr *k8s.ClientManager) error {
	if s == nil || s.repo == nil || mgr == nil {
		return nil
	}
	hosts, err := s.repo.ListKubernetesHosts(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, item := range hosts {
		if item == nil || item.ID == 0 {
			continue
		}
		namespace := strings.TrimSpace(item.K8sNamespace)
		if namespace == "" {
			namespace = "default"
		}
		credMeta, _ := K8sCredentialsLoaderFromRepository(s.repo)(ctx, item.ID)
		result := runK8sHostPeriodicProbe(ctx, mgr, item.ID, namespace, credMeta)
		if result == nil {
			continue
		}
		if result.Connected {
			s.updateK8sVersionAfterProbe(ctx, item.ID, result.ServerVersion, string(result.PermissionMode), result.CredentialExpiresAt)
			continue
		}
		status := HostStatusOffline
		if item.IsK8sCredentialExpired(time.Now()) || (result.CredentialExpiresAt != nil && !result.CredentialExpiresAt.After(time.Now())) {
			status = HostStatusError
		}
		updates := map[string]interface{}{
			"status":     status,
			"last_check": time.Now().UTC(),
		}
		if result.CredentialExpiresAt != nil {
			updates["k8s_credential_expires_at"] = result.CredentialExpiresAt.UTC()
		}
		if updateErr := s.repo.UpdateFields(ctx, item.ID, updates); updateErr != nil {
			errs = append(errs, updateErr)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) StartK8sProbeLoop(ctx context.Context, mgr *k8s.ClientManager, interval time.Duration) {
	if s == nil || mgr == nil {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	s.k8sProbeMu.Lock()
	if s.k8sProbeRunning {
		s.k8sProbeMu.Unlock()
		return
	}
	s.k8sProbeRunning = true
	s.k8sProbeMu.Unlock()
	go func() {
		defer func() {
			s.k8sProbeMu.Lock()
			s.k8sProbeRunning = false
			s.k8sProbeMu.Unlock()
		}()
		probeCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		_ = s.ProbeK8sHosts(probeCtx, mgr)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-probeCtx.Done():
				return
			case <-ticker.C:
				if err := s.ProbeK8sHosts(probeCtx, mgr); err != nil {
					logger.WarnF(probeCtx, "[Host] periodic kubernetes probe failed: %v", err)
				}
			}
		}
	}()
}
