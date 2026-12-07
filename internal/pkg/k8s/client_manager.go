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

package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

type AuthMode string

var ErrHostNotFound = errors.New("k8s: host not found")

const (
	AuthModeKubeconfig AuthMode = "kubeconfig"

	AuthModeToken AuthMode = "token"

	AuthModeInCluster AuthMode = "in_cluster"
)

type Credentials struct {
	AuthMode        AuthMode
	APIURL          string
	Namespace       string
	Kubeconfig      string
	Token           string
	CACert          string
	InsecureSkipTLS bool
}

func (c *Credentials) fingerprint() string {
	h := sha256.New()
	h.Write([]byte(c.AuthMode))
	if c.AuthMode == AuthModeInCluster {
		return hex.EncodeToString(h.Sum(nil))
	}
	h.Write([]byte{0})
	h.Write([]byte(c.APIURL))
	h.Write([]byte{0})
	h.Write([]byte(c.Kubeconfig))
	h.Write([]byte{0})
	h.Write([]byte(c.Token))
	h.Write([]byte{0})
	h.Write([]byte(c.CACert))
	if c.InsecureSkipTLS {
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

type CredentialsLoader func(ctx context.Context, hostID uint) (*Credentials, error)

const defaultPrecheckRBACCacheTTL = 30 * time.Second

type rbacCacheEntry struct {
	items     []RBACCheckItem
	expiresAt time.Time
}

type clientEntry struct {
	fingerprint   string
	restConfig    *rest.Config
	clientset     kubernetes.Interface
	rbacMu        sync.RWMutex
	rbacCache     map[string]rbacCacheEntry
	transportMu   sync.Mutex
	httpTransport http.RoundTripper
}

type ClientsetFactory func(cfg *rest.Config) (kubernetes.Interface, error)

type TransportFactory func(cfg *rest.Config) (http.RoundTripper, error)

type ClientManager struct {
	loader           CredentialsLoader
	factory          ClientsetFactory
	transportFactory TransportFactory
	mu               sync.RWMutex
	cache            map[uint]*clientEntry
	rbacCacheTTL     time.Duration
	nowFn            func() time.Time
}

func NewClientManager(loader CredentialsLoader) *ClientManager {
	return NewClientManagerWithFactory(loader, nil)
}

func NewClientManagerWithFactory(loader CredentialsLoader, factory ClientsetFactory) *ClientManager {
	if factory == nil {
		factory = func(cfg *rest.Config) (kubernetes.Interface, error) {
			return kubernetes.NewForConfig(cfg)
		}
	}
	return &ClientManager{
		loader:       loader,
		factory:      factory,
		cache:        map[uint]*clientEntry{},
		rbacCacheTTL: defaultPrecheckRBACCacheTTL,
		nowFn:        time.Now,
	}
}

func (m *ClientManager) SetTransportFactory(factory TransportFactory) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.transportFactory = factory
	m.cache = map[uint]*clientEntry{}
}

func (m *ClientManager) Invalidate(hostID uint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.cache, hostID)
}

func (m *ClientManager) WithCredentials(cred *Credentials) *ClientManager {
	factory := m.factory
	cloned := NewClientManagerWithFactory(
		func(context.Context, uint) (*Credentials, error) {
			return cred, nil
		},
		factory,
	)
	cloned.transportFactory = m.transportFactory
	return cloned
}

func ParseKubeconfigServerURL(kubeconfig string) (string, error) {
	sanitized := SanitizeKubeconfig(kubeconfig)
	if strings.TrimSpace(sanitized) == "" {
		return "", fmt.Errorf("k8s: kubeconfig content is required")
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig([]byte(sanitized))
	if err != nil {
		return "", fmt.Errorf("k8s: invalid kubeconfig: %w", err)
	}
	return strings.TrimRight(strings.TrimSpace(cfg.Host), "/"), nil
}

func BuildRESTConfig(cred *Credentials) (*rest.Config, error) {
	if cred == nil {
		return nil, fmt.Errorf("k8s: credentials are required")
	}
	mode := cred.AuthMode
	if mode == "" {
		mode = AuthModeKubeconfig
	}
	switch mode {
	case AuthModeKubeconfig:
		sanitized := SanitizeKubeconfig(cred.Kubeconfig)
		if strings.TrimSpace(sanitized) == "" {
			return nil, fmt.Errorf("k8s: kubeconfig content is required for kubeconfig auth mode")
		}
		cfgObj, err := clientcmd.Load([]byte(sanitized))
		if err != nil || cfgObj == nil {
			return nil, fmt.Errorf("k8s: invalid kubeconfig: %w", err)
		}
		contextName := strings.TrimSpace(cfgObj.CurrentContext)
		if contextName == "" && len(cfgObj.Contexts) == 1 {
			for name := range cfgObj.Contexts {
				contextName = name
			}
		}
		if contextName == "" {
			return nil, fmt.Errorf("k8s: invalid kubeconfig: current-context is required")
		}
		if err := validateKubeconfigNoLocalCredentialRefs(cfgObj, contextName); err != nil {
			return nil, err
		}
		cfg, err := clientcmd.RESTConfigFromKubeConfig([]byte(sanitized))
		if err != nil {
			return nil, fmt.Errorf("k8s: invalid kubeconfig: %w", err)
		}
		return cfg, nil
	case AuthModeToken:
		if strings.TrimSpace(cred.APIURL) == "" {
			return nil, fmt.Errorf("k8s: api url is required for token auth mode")
		}
		cleanedToken := sanitizeInlineToken(cred.Token)
		if cleanedToken == "" {
			return nil, fmt.Errorf("k8s: token is required for token auth mode")
		}
		cfg := &rest.Config{
			Host:        strings.TrimRight(strings.TrimSpace(cred.APIURL), "/"),
			BearerToken: cleanedToken,
			TLSClientConfig: rest.TLSClientConfig{
				Insecure: cred.InsecureSkipTLS,
			},
		}
		if !cred.InsecureSkipTLS && strings.TrimSpace(cred.CACert) != "" {
			cfg.TLSClientConfig.CAData = []byte(cred.CACert)
		}
		return cfg, nil
	case AuthModeInCluster:
		return inClusterConfigFn()
	default:
		return nil, fmt.Errorf("k8s: unsupported auth mode %q", mode)
	}
}

func (m *ClientManager) entry(ctx context.Context, hostID uint) (*clientEntry, error) {
	cred, err := m.loader(ctx, hostID)
	if err != nil {
		return nil, err
	}
	fp := cred.fingerprint()

	m.mu.RLock()
	cached, ok := m.cache[hostID]
	m.mu.RUnlock()
	if ok && cached.fingerprint == fp {
		return cached, nil
	}

	restConfig, err := BuildRESTConfig(cred)
	if err != nil {
		return nil, err
	}

	restConfig.Timeout = 15 * time.Second
	if restConfig.QPS <= 0 || restConfig.QPS < 50 {
		restConfig.QPS = 50
	}
	if restConfig.Burst <= 0 || restConfig.Burst < 100 {
		restConfig.Burst = 100
	}
	if restConfig.Dial == nil {
		restConfig.Dial = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	clientset, err := m.factory(restConfig)
	if err != nil {
		return nil, fmt.Errorf("k8s: build clientset failed: %w", err)
	}
	entry := &clientEntry{
		fingerprint: fp,
		restConfig:  restConfig,
		clientset:   clientset,
		rbacCache:   map[string]rbacCacheEntry{},
	}
	m.mu.Lock()
	m.cache[hostID] = entry
	m.mu.Unlock()
	return entry, nil
}

func StreamingRESTConfig(cfg *rest.Config) *rest.Config {
	if cfg == nil {
		return nil
	}
	streaming := rest.CopyConfig(cfg)
	streaming.Timeout = 0
	return streaming
}

func (m *ClientManager) StreamingRESTConfig(ctx context.Context, hostID uint) (*rest.Config, error) {
	entry, err := m.entry(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return StreamingRESTConfig(entry.restConfig), nil
}

func (m *ClientManager) StreamingClientset(ctx context.Context, hostID uint) (kubernetes.Interface, error) {
	cfg, err := m.StreamingRESTConfig(ctx, hostID)
	if err != nil {
		return nil, err
	}
	clientset, err := m.factory(cfg)
	if err != nil {
		return nil, fmt.Errorf("k8s: build streaming clientset failed: %w", err)
	}
	return clientset, nil
}

func (m *ClientManager) RESTConfig(ctx context.Context, hostID uint) (*rest.Config, error) {
	entry, err := m.entry(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return entry.restConfig, nil
}

func (m *ClientManager) APIHost(ctx context.Context, hostID uint) (string, error) {
	cfg, err := m.RESTConfig(ctx, hostID)
	if err != nil {
		return "", err
	}
	raw := strings.TrimSpace(cfg.Host)
	if raw == "" {
		return "", fmt.Errorf("k8s: host %d api server url is empty", hostID)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || strings.TrimSpace(parsed.Hostname()) == "" {
		return "", fmt.Errorf("k8s: invalid api server url %q", cfg.Host)
	}
	return parsed.Hostname(), nil
}

func (m *ClientManager) Clientset(ctx context.Context, hostID uint) (kubernetes.Interface, error) {
	entry, err := m.entry(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return entry.clientset, nil
}

const (
	RBACScopeRequired = "required"

	RBACScopeOptional = "optional"

	RBACScopeExtended = "extended"
)

type PermissionMode string

const (
	PermissionModeFull PermissionMode = "full"

	PermissionModeMinimal PermissionMode = "minimal"

	PermissionModeInsufficient PermissionMode = "insufficient"
)

type RBACCheckItem struct {
	Group    string `json:"group,omitempty"`
	Resource string `json:"resource"`
	Verb     string `json:"verb"`
	Allowed  bool   `json:"allowed"`
	Reason   string `json:"reason,omitempty"`
	Scope    string `json:"scope,omitempty"`
}

var RBACRequiredRules = []struct {
	Group       string
	Resource    string
	Subresource string
	Verb        string
}{
	{"", "pods", "", "get"},
	{"", "pods", "", "list"},
	{"", "pods", "log", "get"},
	{"apps", "statefulsets", "", "get"},
	{"apps", "statefulsets", "", "list"},
	{"apps", "statefulsets", "", "create"},
	{"apps", "statefulsets", "", "update"},
	{"apps", "statefulsets", "", "patch"},
	{"apps", "deployments", "", "get"},
	{"apps", "deployments", "", "list"},
	{"apps", "deployments", "", "create"},
	{"apps", "deployments", "", "update"},
	{"apps", "deployments", "", "patch"},
	{"apps", "replicasets", "", "list"},
	{"", "services", "", "get"},
	{"", "services", "", "list"},
	{"", "services", "", "create"},
	{"", "services", "", "update"},
	{"", "configmaps", "", "get"},
	{"", "configmaps", "", "list"},
	{"", "configmaps", "", "create"},
	{"", "configmaps", "", "update"},
	{"", "serviceaccounts", "", "get"},
	{"", "serviceaccounts", "", "list"},
}

var RBACOptionalRules = []struct {
	Group       string
	Resource    string
	Subresource string
	Verb        string
}{
	{"", "secrets", "", "get"},
	{"", "secrets", "", "list"},
	{"", "secrets", "", "create"},
	{"", "secrets", "", "update"},
	{"", "secrets", "", "delete"},
	{"apps", "statefulsets", "", "delete"},
	{"apps", "deployments", "", "delete"},
	{"", "services", "", "delete"},
	{"", "configmaps", "", "delete"},
	{"", "pods", "", "delete"},

	{"batch", "jobs", "", "get"},
	{"batch", "jobs", "", "list"},
	{"batch", "jobs", "", "create"},
	{"batch", "jobs", "", "patch"},
	{"batch", "jobs", "", "delete"},
	{"", "pods", "", "deletecollection"},
	{"", "events", "", "list"},
}

var RBACObservabilityOptionalRules = []struct {
	Group         string
	Resource      string
	Subresource   string
	Verb          string
	ClusterScoped bool
}{
	{"metrics.k8s.io", "pods", "", "list", false},
	{"", "nodes", "", "list", true},
	{"", "nodes", "proxy", "get", true},
}

var RBACExtendedRules = []struct {
	Group         string
	Resource      string
	Subresource   string
	Verb          string
	ClusterScoped bool
}{
	{"", "namespaces", "", "list", true},
	{"", "namespaces", "", "create", true},
	{"", "serviceaccounts", "", "create", false},
	{"", "serviceaccounts", "", "delete", false},
	{"rbac.authorization.k8s.io", "roles", "", "create", false},
	{"rbac.authorization.k8s.io", "rolebindings", "", "create", false},
	{"", "endpoints", "", "list", false},
}

func (m *ClientManager) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *ClientManager) rbacTTL() time.Duration {
	if m.rbacCacheTTL > 0 {
		return m.rbacCacheTTL
	}
	return defaultPrecheckRBACCacheTTL
}

func cloneRBACCheckItems(items []RBACCheckItem) []RBACCheckItem {
	out := make([]RBACCheckItem, len(items))
	copy(out, items)
	return out
}

func (m *ClientManager) PrecheckRBAC(ctx context.Context, hostID uint, namespace string) ([]RBACCheckItem, error) {
	entry, err := m.entry(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if namespace == "" {
		namespace = "default"
	}
	now := m.now()
	entry.rbacMu.RLock()
	if cached, ok := entry.rbacCache[namespace]; ok && now.Before(cached.expiresAt) {
		entry.rbacMu.RUnlock()
		return cloneRBACCheckItems(cached.items), nil
	}
	entry.rbacMu.RUnlock()

	clientset := entry.clientset

	type rbacRuleSpec struct {
		ns          string
		group       string
		resource    string
		subresource string
		verb        string
		scope       string
	}
	specs := make([]rbacRuleSpec, 0, len(RBACRequiredRules)+len(RBACOptionalRules)+len(RBACObservabilityOptionalRules)+len(RBACExtendedRules))
	for _, rule := range RBACRequiredRules {
		specs = append(specs, rbacRuleSpec{
			ns:          namespace,
			group:       rule.Group,
			resource:    rule.Resource,
			subresource: rule.Subresource,
			verb:        rule.Verb,
			scope:       RBACScopeRequired,
		})
	}
	for _, rule := range RBACOptionalRules {
		specs = append(specs, rbacRuleSpec{
			ns:          namespace,
			group:       rule.Group,
			resource:    rule.Resource,
			subresource: rule.Subresource,
			verb:        rule.Verb,
			scope:       RBACScopeOptional,
		})
	}
	for _, rule := range RBACObservabilityOptionalRules {
		targetNS := namespace
		if rule.ClusterScoped {
			targetNS = ""
		}
		specs = append(specs, rbacRuleSpec{
			ns:          targetNS,
			group:       rule.Group,
			resource:    rule.Resource,
			subresource: rule.Subresource,
			verb:        rule.Verb,
			scope:       RBACScopeOptional,
		})
	}
	for _, rule := range RBACExtendedRules {
		targetNS := namespace
		if rule.ClusterScoped {
			targetNS = ""
		}
		specs = append(specs, rbacRuleSpec{
			ns:          targetNS,
			group:       rule.Group,
			resource:    rule.Resource,
			subresource: rule.Subresource,
			verb:        rule.Verb,
			scope:       RBACScopeExtended,
		})
	}

	items := make([]RBACCheckItem, len(specs))
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	const maxWorkers = 12
	sem := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error

	for i, spec := range specs {
		wg.Add(1)
		go func(idx int, s rbacRuleSpec) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-runCtx.Done():
				return
			}
			review := &authv1.SelfSubjectAccessReview{
				Spec: authv1.SelfSubjectAccessReviewSpec{
					ResourceAttributes: &authv1.ResourceAttributes{
						Namespace:   s.ns,
						Group:       s.group,
						Resource:    s.resource,
						Subresource: s.subresource,
						Verb:        s.verb,
					},
				},
			}
			resp, reqErr := clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(runCtx, review, metav1.CreateOptions{})
			item := RBACCheckItem{Group: s.group, Resource: s.resource, Verb: s.verb, Scope: s.scope}
			if s.subresource != "" {
				item.Resource = s.resource + "/" + s.subresource
			}
			if reqErr != nil {
				if apierrors.IsForbidden(reqErr) {
					item.Allowed = false
					item.Reason = reqErr.Error()
					items[idx] = item
					return
				}
				errMu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("k8s: rbac precheck failed: %w", reqErr)
					cancel()
				}
				errMu.Unlock()
				return
			}
			item.Allowed = resp.Status.Allowed
			item.Reason = resp.Status.Reason
			items[idx] = item
		}(i, spec)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("k8s: rbac precheck cancelled: %w", ctx.Err())
	}
	entry.rbacMu.Lock()
	if entry.rbacCache == nil {
		entry.rbacCache = map[string]rbacCacheEntry{}
	}
	entry.rbacCache[namespace] = rbacCacheEntry{
		items:     cloneRBACCheckItems(items),
		expiresAt: m.now().Add(m.rbacTTL()),
	}
	entry.rbacMu.Unlock()
	return items, nil
}

func AllRequiredRBACAllowed(items []RBACCheckItem) bool {
	if len(items) == 0 {
		return false
	}
	hasRequired := false
	for _, item := range items {
		if item.Scope != "" && item.Scope != RBACScopeRequired {
			continue
		}
		hasRequired = true
		if !item.Allowed {
			return false
		}
	}
	return hasRequired
}

func rbacRuleAllowed(items []RBACCheckItem, resource, verb string) bool {
	for _, item := range items {
		if item.Group == "" && item.Resource == resource && item.Verb == verb {
			return item.Allowed
		}
	}
	for _, item := range items {
		if item.Resource == resource && item.Verb == verb {
			return item.Allowed
		}
	}
	return false
}

func rbacRuleAllowedForGroup(items []RBACCheckItem, group, resource, verb string) bool {
	for _, item := range items {
		if item.Group == group && item.Resource == resource && item.Verb == verb {
			return item.Allowed
		}
	}
	return false
}

func CanManageSecrets(items []RBACCheckItem) bool {
	return rbacRuleAllowed(items, "secrets", "get") &&
		rbacRuleAllowed(items, "secrets", "create") &&
		rbacRuleAllowed(items, "secrets", "update")
}

func CanDeletePods(items []RBACCheckItem) bool {
	return rbacRuleAllowed(items, "pods", "delete")
}

func CanDeleteWorkloads(items []RBACCheckItem) bool {
	return rbacRuleAllowed(items, "statefulsets", "delete") &&
		rbacRuleAllowed(items, "deployments", "delete") &&
		rbacRuleAllowed(items, "services", "delete") &&
		rbacRuleAllowed(items, "configmaps", "delete")
}

func MissingApplicationSubmitRules(items []RBACCheckItem) []string {
	required := []struct {
		label    string
		resource string
		verbs    []string
	}{
		{"batch/jobs", "jobs", []string{"get", "list", "create", "patch"}},
		{"pods", "pods", []string{"list"}},
		{"services", "services", []string{"create"}},
		{"secrets", "secrets", []string{"create"}},
	}
	missing := make([]string, 0)
	for _, entry := range required {
		var missingVerbs []string
		for _, verb := range entry.verbs {
			if !rbacRuleAllowed(items, entry.resource, verb) {
				missingVerbs = append(missingVerbs, verb)
			}
		}
		if len(missingVerbs) > 0 {
			missing = append(missing, fmt.Sprintf("%s (%s)", entry.label, strings.Join(missingVerbs, "/")))
		}
	}
	return missing
}

func CanSubmitApplications(items []RBACCheckItem) bool {
	return len(MissingApplicationSubmitRules(items)) == 0
}

func CanDeleteApplications(items []RBACCheckItem) bool {
	return rbacRuleAllowed(items, "jobs", "delete")
}

func CanDeleteServices(items []RBACCheckItem) bool {
	return rbacRuleAllowed(items, "services", "delete")
}

func CanManageRBAC(items []RBACCheckItem) bool {
	return rbacRuleAllowed(items, "serviceaccounts", "create") &&
		rbacRuleAllowed(items, "roles", "create") &&
		rbacRuleAllowed(items, "rolebindings", "create") &&
		rbacRuleAllowed(items, "endpoints", "list")
}

func CanListNamespaces(items []RBACCheckItem) bool {
	return rbacRuleAllowed(items, "namespaces", "list")
}

func EvaluatePermissionMode(items []RBACCheckItem) PermissionMode {
	if !AllRequiredRBACAllowed(items) {
		return PermissionModeInsufficient
	}
	if CanManageRBAC(items) && CanListNamespaces(items) {
		return PermissionModeFull
	}
	return PermissionModeMinimal
}

func (m *ClientManager) ServerVersion(ctx context.Context, hostID uint) (string, error) {
	clientset, err := m.Clientset(ctx, hostID)
	if err != nil {
		return "", err
	}
	if rc := clientset.Discovery().RESTClient(); rc != nil {
		body, err := rc.Get().AbsPath("/version").DoRaw(ctx)
		if err != nil {
			return "", fmt.Errorf("k8s: read server version failed: %w", err)
		}
		var info version.Info
		if err := json.Unmarshal(body, &info); err != nil {
			return "", fmt.Errorf("k8s: parse server version failed: %w", err)
		}
		return info.GitVersion, nil
	}
	info, err := clientset.Discovery().ServerVersion()
	if err != nil {
		return "", fmt.Errorf("k8s: read server version failed: %w", err)
	}
	return info.GitVersion, nil
}

func parseServiceAccountUsername(username string) (namespace, name string) {
	const prefix = "system:serviceaccount:"
	if !strings.HasPrefix(username, prefix) {
		return "", ""
	}
	rest := strings.TrimPrefix(username, prefix)
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", ""
	}
	return parts[0], parts[1]
}

func ParseBearerTokenServiceAccount(token string) (namespace, name string) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[1] == "" {
		return "", ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ""
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		return "", ""
	}
	return parseServiceAccountUsername(claims.Sub)
}

func (m *ClientManager) WhoAmIServiceAccountRef(ctx context.Context, hostID uint) (namespace, name string) {
	entry, err := m.entry(ctx, hostID)
	if err != nil || entry == nil {
		return "", ""
	}
	if entry.restConfig != nil {
		token := entry.restConfig.BearerToken
		if token == "" && entry.restConfig.BearerTokenFile != "" {
			if data, readErr := os.ReadFile(entry.restConfig.BearerTokenFile); readErr == nil {
				token = strings.TrimSpace(string(data))
			}
		}
		if ns, sa := ParseBearerTokenServiceAccount(token); sa != "" {
			return ns, sa
		}
	}
	if entry.clientset == nil {
		return "", ""
	}
	subCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := entry.clientset.AuthenticationV1().SelfSubjectReviews().Create(subCtx, &authenticationv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil || resp == nil {
		return "", ""
	}
	return parseServiceAccountUsername(resp.Status.UserInfo.Username)
}

func (m *ClientManager) WhoAmIServiceAccount(ctx context.Context, hostID uint) string {
	_, name := m.WhoAmIServiceAccountRef(ctx, hostID)
	return name
}

func ClassifyK8sError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	if apierrors.IsUnauthorized(err) {
		return "unauthorized"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "deadline exceeded"),
		strings.Contains(msg, "i/o timeout"),
		strings.Contains(msg, "client.timeout"):
		return "timeout"
	case strings.Contains(msg, "x509:"),
		strings.Contains(msg, "tls:"),
		strings.Contains(msg, "certificate"):
		return "tls_error"
	case strings.Contains(msg, "provide credentials"),
		strings.Contains(msg, "unauthorized"),
		strings.Contains(msg, "401"):
		return "unauthorized"
	case strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "no such host"),
		strings.Contains(msg, "dial tcp"),
		strings.Contains(msg, "network is unreachable"):
		return "unreachable"
	case strings.Contains(msg, "invalid kubeconfig"),
		strings.Contains(msg, "credentials are required"),
		strings.Contains(msg, "api url is required"),
		strings.Contains(msg, "token is required"):
		return "invalid_config"
	default:
		return "unknown"
	}
}

func (m *ClientManager) ListNamespaces(ctx context.Context, hostID uint) ([]string, error) {
	clientset, err := m.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	list, err := clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("k8s: list namespaces failed: %w", err)
	}
	names := make([]string, 0, len(list.Items))
	for _, ns := range list.Items {
		names = append(names, ns.Name)
	}
	return names, nil
}

func (m *ClientManager) ListNamespaceObjects(ctx context.Context, hostID uint, namespace, kind string) ([]string, error) {
	clientset, err := m.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0)
	switch kind {
	case "secrets":
		list, err := clientset.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			if item.Type == corev1.SecretTypeDockerConfigJson || item.Type == corev1.SecretTypeDockercfg {
				names = append(names, item.Name)
			}
		}
	case "all_secrets":
		list, err := clientset.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			if isFilteredNamespaceSecret(&list.Items[i]) {
				continue
			}
			names = append(names, list.Items[i].Name)
		}
	case "serviceaccounts":
		list, err := clientset.CoreV1().ServiceAccounts(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
	case "pvcs":
		list, err := clientset.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
	case "configmaps":
		list, err := clientset.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			if isFilteredNamespaceConfigMap(&list.Items[i]) {
				continue
			}
			names = append(names, list.Items[i].Name)
		}
	case "sa_pull_secrets":
		return ServiceAccountPullSecrets(ctx, clientset, namespace, "default")
	case "rbac_capabilities":
		return m.InspectNamespaceRBACCapabilities(ctx, hostID, namespace)
	default:
		return nil, fmt.Errorf("k8s: unsupported object kind %q", kind)
	}
	return names, nil
}

func isFilteredNamespaceSecret(sec *corev1.Secret) bool {
	if sec == nil {
		return true
	}
	if sec.Type == corev1.SecretTypeServiceAccountToken {
		return true
	}
	if len(sec.Labels) == 0 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(sec.Labels[LabelManagedByKey]), LabelManagedByValue) {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(sec.Labels["stx.seatunnel.apache.org/managed-by"]), LabelManagedByValue) {
		return true
	}
	for _, key := range []string{AppLabelApplicationID, AppLabelSTXJobInstanceID, AppLabelSTXTemplateID, LabelClusterCodeKey} {
		if _, exists := sec.Labels[key]; exists {
			return true
		}
	}
	return false
}

func isFilteredNamespaceConfigMap(cm *corev1.ConfigMap) bool {
	if cm == nil {
		return true
	}
	name := strings.TrimSpace(cm.Name)
	switch name {
	case "kube-root-ca.crt", "istio-ca-root-cert":
		return true
	}
	for _, prefix := range []string{"stx-java-proxy-jar-", "stx-app-cfg-", "stx-app-runtime-"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	if len(cm.Labels) == 0 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(cm.Labels[LabelManagedByKey]), LabelManagedByValue) {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(cm.Labels[LabelComponentKey]), "stx-java-proxy") {
		return true
	}
	for _, key := range []string{AppLabelApplicationID, LabelClusterCodeKey, AppLabelSTXTemplateID} {
		if _, exists := cm.Labels[key]; exists {
			return true
		}
	}
	return false
}

func (m *ClientManager) InspectNamespaceRBACCapabilities(ctx context.Context, hostID uint, namespace string) ([]string, error) {
	entry, err := m.entry(ctx, hostID)
	if err != nil {
		return nil, err
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	entry.rbacMu.RLock()
	if cached, ok := entry.rbacCache[ns]; ok && m.now().Before(cached.expiresAt) {
		entry.rbacMu.RUnlock()
		if CanManageSecrets(cached.items) {
			return []string{"manage_secrets"}, nil
		}
		return []string{}, nil
	}
	entry.rbacMu.RUnlock()

	clientset := entry.clientset
	verbs := []string{"get", "create", "update"}
	for _, verb := range verbs {
		review, reviewErr := clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authv1.SelfSubjectAccessReview{
			Spec: authv1.SelfSubjectAccessReviewSpec{
				ResourceAttributes: &authv1.ResourceAttributes{
					Namespace: ns,
					Resource:  "secrets",
					Verb:      verb,
				},
			},
		}, metav1.CreateOptions{})
		if reviewErr != nil {
			return nil, reviewErr
		}
		if !review.Status.Allowed {
			return []string{}, nil
		}
	}
	return []string{"manage_secrets"}, nil
}

func ServiceAccountPullSecrets(ctx context.Context, clientset kubernetes.Interface, namespace, serviceAccount string) ([]string, error) {
	if clientset == nil {
		return nil, nil
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	saName := strings.TrimSpace(serviceAccount)
	if saName == "" {
		saName = "default"
	}
	sa, err := clientset.CoreV1().ServiceAccounts(ns).Get(ctx, saName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(sa.ImagePullSecrets))
	out := make([]string, 0, len(sa.ImagePullSecrets))
	for _, ref := range sa.ImagePullSecrets {
		name := strings.TrimSpace(ref.Name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out, nil
}

func (m *ClientManager) InspectServiceAccountPullSecrets(ctx context.Context, hostID uint, namespace, serviceAccount string) ([]string, error) {
	clientset, err := m.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return ServiceAccountPullSecrets(ctx, clientset, namespace, serviceAccount)
}
