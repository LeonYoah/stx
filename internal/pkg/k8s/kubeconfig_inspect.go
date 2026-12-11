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
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

var (
	kubeconfigWrappedFieldRe        = regexp.MustCompile(`^(\s*)(token|certificate-authority-data|client-certificate-data|client-key-data):(.*)$`)
	kubeconfigWrappedContinuationRe = regexp.MustCompile(`^[A-Za-z0-9+/=._-]+['"]?$`)
)

func isYAMLBlockScalarIndicator(val string) bool {
	if val == "" {
		return false
	}
	return val[0] == '|' || val[0] == '>'
}

func isWrappedContinuationLine(trimmed string) bool {
	if trimmed == "" || trimmed == "-" || trimmed == "---" || trimmed == "..." {
		return false
	}
	return kubeconfigWrappedContinuationRe.MatchString(trimmed)
}

func SanitizeKubeconfig(raw string) string {
	if raw == "" {
		return raw
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		m := kubeconfigWrappedFieldRe.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		indent, key, rest := m[1], m[2], strings.TrimSpace(m[3])
		if isYAMLBlockScalarIndicator(rest) {
			out = append(out, line)
			continue
		}
		quotedClosed := len(rest) >= 2 && ((rest[0] == '"' && rest[len(rest)-1] == '"') || (rest[0] == '\'' && rest[len(rest)-1] == '\''))
		if quotedClosed {
			out = append(out, line)
			continue
		}
		joined := rest
		for i+1 < len(lines) {
			nextTrimmed := strings.TrimSpace(lines[i+1])
			if !isWrappedContinuationLine(nextTrimmed) {
				break
			}
			joined += nextTrimmed
			i++
			if len(joined) >= 2 && ((joined[0] == '"' && joined[len(joined)-1] == '"') || (joined[0] == '\'' && joined[len(joined)-1] == '\'')) {
				break
			}
		}
		if joined == rest {
			out = append(out, line)
		} else {
			out = append(out, indent+key+": "+joined)
		}
	}
	return strings.Join(out, "\n")
}

func sanitizeInlineToken(token string) string {
	cleaned := strings.NewReplacer("\r", "", "\n", "").Replace(token)
	return strings.TrimSpace(cleaned)
}

type KubeconfigContextSummary struct {
	Name                string     `json:"name"`
	Cluster             string     `json:"cluster"`
	User                string     `json:"user"`
	Namespace           string     `json:"namespace,omitempty"`
	Server              string     `json:"server"`
	HasExternalFiles    bool       `json:"has_external_files"`
	HasExecPlugin       bool       `json:"has_exec_plugin"`
	HasLoopbackServer   bool       `json:"has_loopback_server"`
	CredentialExpiresAt *time.Time `json:"credential_expires_at,omitempty"`
	CredentialKind      string     `json:"credential_kind"`
}

type KubeconfigInspectResult struct {
	Valid           bool                       `json:"valid"`
	Error           string                     `json:"error,omitempty"`
	CurrentContext  string                     `json:"current_context,omitempty"`
	SelectedContext string                     `json:"selected_context,omitempty"`
	Contexts        []KubeconfigContextSummary `json:"contexts"`
	Warnings        []string                   `json:"warnings,omitempty"`
}

func ParseBearerTokenExpiry(token string) (*time.Time, string) {
	trimmed := sanitizeInlineToken(token)
	if trimmed == "" {
		return nil, "unknown"
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) != 3 || parts[1] == "" {
		return nil, "token"
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, "token"
	}
	var claims struct {
		Sub string  `json:"sub"`
		Exp float64 `json:"exp"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, "token"
	}
	kind := "token"
	if claims.Sub != "" || claims.Exp > 0 {
		kind = "service_account_jwt"
	}
	if claims.Exp > 0 {
		ts := time.Unix(int64(claims.Exp), 0).UTC()
		return &ts, kind
	}
	return nil, kind
}

func ParseX509CertExpiry(pemBytes []byte) *time.Time {
	if len(pemBytes) == 0 {
		return nil
	}
	rest := pemBytes
	for len(rest) > 0 {
		block, next := pem.Decode(rest)
		if block == nil {
			break
		}
		rest = next
		if cert, err := x509.ParseCertificate(block.Bytes); err == nil && !cert.NotAfter.IsZero() {
			ts := cert.NotAfter.UTC()
			return &ts
		}
	}
	return nil
}

func ExtractCredentialsExpiry(cred *Credentials) *time.Time {
	if cred == nil {
		return nil
	}
	mode := cred.AuthMode
	if mode == "" {
		mode = AuthModeKubeconfig
	}
	switch mode {
	case AuthModeToken:
		exp, _ := ParseBearerTokenExpiry(cred.Token)
		return exp
	case AuthModeKubeconfig:
		cfg, err := clientcmd.Load([]byte(SanitizeKubeconfig(cred.Kubeconfig)))
		if err != nil || cfg == nil || len(cfg.Contexts) == 0 {
			return nil
		}
		ctxName := strings.TrimSpace(cfg.CurrentContext)
		if ctxName == "" && len(cfg.Contexts) == 1 {
			for name := range cfg.Contexts {
				ctxName = name
			}
		}
		ctxObj := cfg.Contexts[ctxName]
		if ctxObj == nil {
			return nil
		}
		authInfo := cfg.AuthInfos[ctxObj.AuthInfo]
		if authInfo == nil {
			return nil
		}
		var earliest *time.Time
		if authInfo.Token != "" {
			if exp, _ := ParseBearerTokenExpiry(authInfo.Token); exp != nil {
				earliest = exp
			}
		}
		if len(authInfo.ClientCertificateData) > 0 {
			if exp := ParseX509CertExpiry(authInfo.ClientCertificateData); exp != nil {
				if earliest == nil || exp.Before(*earliest) {
					earliest = exp
				}
			}
		}
		return earliest
	default:
		return nil
	}
}

func isLoopbackServerURL(server string) bool {
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}

func appendUniqueWarning(warnings []string, code string) []string {
	for _, item := range warnings {
		if item == code {
			return warnings
		}
	}
	return append(warnings, code)
}

func InspectKubeconfig(raw string, preferredContext string) *KubeconfigInspectResult {
	res := &KubeconfigInspectResult{
		Contexts: []KubeconfigContextSummary{},
	}
	sanitized := SanitizeKubeconfig(raw)
	if strings.TrimSpace(sanitized) == "" {
		res.Error = "k8s: kubeconfig content is required"
		return res
	}
	cfg, err := clientcmd.Load([]byte(sanitized))
	if err != nil || cfg == nil {
		if err != nil {
			res.Error = err.Error()
		} else {
			res.Error = "k8s: invalid kubeconfig"
		}
		return res
	}
	res.Valid = true
	res.CurrentContext = strings.TrimSpace(cfg.CurrentContext)

	names := make([]string, 0, len(cfg.Contexts))
	for name := range cfg.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)

	preferred := strings.TrimSpace(preferredContext)
	selected := ""
	switch {
	case preferred != "" && cfg.Contexts[preferred] != nil:
		selected = preferred
	case res.CurrentContext != "" && cfg.Contexts[res.CurrentContext] != nil:
		selected = res.CurrentContext
	case len(names) == 1:
		selected = names[0]
		if res.CurrentContext == "" {
			res.Warnings = appendUniqueWarning(res.Warnings, "missing_current_context")
		}
	case len(names) > 1:
		res.Warnings = appendUniqueWarning(res.Warnings, "missing_current_context")
	default:
		res.Warnings = appendUniqueWarning(res.Warnings, "no_contexts")
	}
	res.SelectedContext = selected

	var selectedSummary *KubeconfigContextSummary
	for _, name := range names {
		ctxObj := cfg.Contexts[name]
		if ctxObj == nil {
			continue
		}
		clusterObj := cfg.Clusters[ctxObj.Cluster]
		authObj := cfg.AuthInfos[ctxObj.AuthInfo]

		summary := KubeconfigContextSummary{
			Name:           name,
			Cluster:        ctxObj.Cluster,
			User:           ctxObj.AuthInfo,
			Namespace:      strings.TrimSpace(ctxObj.Namespace),
			CredentialKind: "unknown",
		}
		if clusterObj != nil {
			summary.Server = strings.TrimRight(strings.TrimSpace(clusterObj.Server), "/")
			summary.HasLoopbackServer = isLoopbackServerURL(summary.Server)
			if strings.TrimSpace(clusterObj.CertificateAuthority) != "" && len(clusterObj.CertificateAuthorityData) == 0 {
				summary.HasExternalFiles = true
			}
		}
		if authObj != nil {
			if (strings.TrimSpace(authObj.ClientCertificate) != "" && len(authObj.ClientCertificateData) == 0) ||
				(strings.TrimSpace(authObj.ClientKey) != "" && len(authObj.ClientKeyData) == 0) ||
				strings.TrimSpace(authObj.TokenFile) != "" {
				summary.HasExternalFiles = true
			}
			if authObj.Exec != nil || authObj.AuthProvider != nil {
				summary.HasExecPlugin = true
			}
			var earliest *time.Time
			if authObj.Token != "" {
				exp, kind := ParseBearerTokenExpiry(authObj.Token)
				summary.CredentialKind = kind
				earliest = exp
			}
			if len(authObj.ClientCertificateData) > 0 {
				exp := ParseX509CertExpiry(authObj.ClientCertificateData)
				if summary.CredentialKind == "unknown" {
					summary.CredentialKind = "client_cert"
				}
				if exp != nil && (earliest == nil || exp.Before(*earliest)) {
					earliest = exp
				}
			}
			summary.CredentialExpiresAt = earliest
		}
		res.Contexts = append(res.Contexts, summary)
		if name == selected {
			copied := summary
			selectedSummary = &copied
		}
	}

	if selectedSummary != nil {
		if selectedSummary.HasExternalFiles {
			res.Warnings = appendUniqueWarning(res.Warnings, "external_file_refs")
		}
		if selectedSummary.HasExecPlugin {
			res.Warnings = appendUniqueWarning(res.Warnings, "exec_plugin")
		}
		if selectedSummary.HasLoopbackServer {
			res.Warnings = appendUniqueWarning(res.Warnings, "loopback_server")
		}
	}
	return res
}

func validateKubeconfigClusterNoLocalFiles(name string, cluster *clientcmdapi.Cluster) error {
	if cluster != nil && strings.TrimSpace(cluster.CertificateAuthority) != "" {
		return fmt.Errorf("k8s: kubeconfig cluster %q uses local file field certificate-authority; inline certificate-authority-data is required", name)
	}
	return nil
}

func validateKubeconfigAuthNoLocalFiles(name string, auth *clientcmdapi.AuthInfo) error {
	if auth == nil {
		return nil
	}
	if auth.Exec != nil {
		return fmt.Errorf("k8s: kubeconfig user %q uses exec credential plugin, which is not allowed", name)
	}
	if auth.AuthProvider != nil {
		return fmt.Errorf("k8s: kubeconfig user %q uses auth-provider credentials, which are not allowed", name)
	}
	localFields := make([]string, 0, 3)
	if strings.TrimSpace(auth.TokenFile) != "" {
		localFields = append(localFields, "tokenFile")
	}
	if strings.TrimSpace(auth.ClientCertificate) != "" {
		localFields = append(localFields, "client-certificate")
	}
	if strings.TrimSpace(auth.ClientKey) != "" {
		localFields = append(localFields, "client-key")
	}
	if len(localFields) > 0 {
		return fmt.Errorf("k8s: kubeconfig user %q uses local file credential fields %s; inline credential data is required", name, strings.Join(localFields, ", "))
	}
	return nil
}

func validateKubeconfigNoLocalCredentialRefs(cfg *clientcmdapi.Config, contextName string) error {
	if cfg == nil {
		return fmt.Errorf("k8s: kubeconfig content is required")
	}
	ctxObj := cfg.Contexts[contextName]
	if ctxObj == nil {
		return fmt.Errorf("k8s: invalid kubeconfig: context %q not found", contextName)
	}
	if err := validateKubeconfigClusterNoLocalFiles(ctxObj.Cluster, cfg.Clusters[ctxObj.Cluster]); err != nil {
		return err
	}
	return validateKubeconfigAuthNoLocalFiles(ctxObj.AuthInfo, cfg.AuthInfos[ctxObj.AuthInfo])
}

func NormalizeKubeconfig(raw, contextName, serverOverride string) (string, string, error) {
	sanitized := SanitizeKubeconfig(raw)
	if strings.TrimSpace(sanitized) == "" {
		return "", "", fmt.Errorf("k8s: kubeconfig content is required")
	}
	cfg, err := clientcmd.Load([]byte(sanitized))
	if err != nil || cfg == nil {
		return "", "", fmt.Errorf("k8s: invalid kubeconfig: %w", err)
	}
	targetCtx := strings.TrimSpace(contextName)
	if targetCtx == "" {
		targetCtx = strings.TrimSpace(cfg.CurrentContext)
	}
	if targetCtx == "" {
		if len(cfg.Contexts) == 1 {
			for name := range cfg.Contexts {
				targetCtx = name
			}
		} else {
			return "", "", fmt.Errorf("k8s: invalid kubeconfig: current-context is required")
		}
	}
	if err := validateKubeconfigNoLocalCredentialRefs(cfg, targetCtx); err != nil {
		return "", "", err
	}
	ctxObj := cfg.Contexts[targetCtx]
	if ctxObj == nil {
		return "", "", fmt.Errorf("k8s: invalid kubeconfig: context %q not found", targetCtx)
	}
	cfg.CurrentContext = targetCtx

	override := strings.TrimSpace(serverOverride)
	if override != "" {
		u, parseErr := url.Parse(override)
		if parseErr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return "", "", fmt.Errorf("k8s: api url is required and must be http/https with host")
		}
		clusterObj := cfg.Clusters[ctxObj.Cluster]
		if clusterObj == nil {
			return "", "", fmt.Errorf("k8s: invalid kubeconfig: cluster %q not found", ctxObj.Cluster)
		}
		clusterObj.Server = strings.TrimRight(override, "/")
	}

	out, err := clientcmd.Write(*cfg)
	if err != nil {
		return "", "", fmt.Errorf("k8s: invalid kubeconfig: %w", err)
	}
	restCfg, err := clientcmd.RESTConfigFromKubeConfig(out)
	if err != nil {
		return "", "", fmt.Errorf("k8s: invalid kubeconfig: %w", err)
	}
	return string(out), strings.TrimRight(strings.TrimSpace(restCfg.Host), "/"), nil
}
