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
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

const (
	K8sConfigSourceConfigMap    = "k8s_configmap"
	K8sConfigSourceSTXManaged   = "stx_managed"
	K8sConfigSourceExternalRef  = "external_ref"
	K8sConfigSourceImageDefault = "image_default"
)

type K8sRuntimeAccessor interface {
	ResolveK8sHostAndNamespace(c *Cluster) (hostID uint, namespace string, ok bool)
	ListK8sRuntimePods(ctx context.Context, c *Cluster) ([]*k8s.PodInfo, error)
	ReadK8sPodLogs(ctx context.Context, c *Cluster, podName string, tailLines int64, since *time.Time) (string, error)
	ReadK8sEffectiveConfigFiles(ctx context.Context, c *Cluster) (source string, files map[string]string, err error)
	ListK8sWarningEvents(ctx context.Context, c *Cluster, pods []*k8s.PodInfo) ([]k8s.WarningEvent, error)
}

var _ K8sRuntimeAccessor = (*Service)(nil)

func ResolveK8sHostAndNamespace(c *Cluster) (hostID uint, namespace string, ok bool) {
	if c == nil || !c.IsKubernetes() {
		return 0, "", false
	}
	if spec := c.K8sCompanionProxyConfig(); spec != nil {
		hostID = spec.HostID
		namespace = strings.TrimSpace(spec.Namespace)
	}
	if c.IsK8sAppInstance() {
		if meta := c.K8sApplicationInstanceInfo(); meta != nil {
			if hostID == 0 && meta.HostID > 0 {
				hostID = meta.HostID
			}
			if namespace == "" {
				namespace = strings.TrimSpace(meta.Namespace)
			}
		}
	}
	if hostID == 0 && c.K8sHostID != nil {
		hostID = *c.K8sHostID
	}
	if hostID == 0 {
		return 0, "", false
	}
	if namespace == "" {
		namespace = "default"
	}
	return hostID, namespace, true
}

func (s *Service) ResolveK8sHostAndNamespace(c *Cluster) (uint, string, bool) {
	return ResolveK8sHostAndNamespace(c)
}

func (s *Service) ListK8sRuntimePods(ctx context.Context, c *Cluster) ([]*k8s.PodInfo, error) {
	if c == nil || !c.IsKubernetes() {
		return []*k8s.PodInfo{}, nil
	}
	if !c.Capabilities().HasRuntimePods {
		return []*k8s.PodInfo{}, nil
	}
	if s.k8sManager == nil {
		return nil, errors.New("cluster: k8s dependencies not configured")
	}
	if c.IsK8sAppInstance() {
		meta := c.K8sApplicationInstanceInfo()
		if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
			return []*k8s.PodInfo{}, nil
		}
		return k8s.NewApplicationManager(s.k8sManager).GetApplicationPods(ctx, meta.HostID, meta.Namespace, meta.ApplicationID)
	}
	cfg, err := s.requireK8sSession(c)
	if err != nil {
		return nil, err
	}
	return k8s.NewSessionManager(s.k8sManager).SessionPods(ctx, cfg, c.EffectiveClusterCode())
}

func (s *Service) ensureK8sSessionPodAllowed(ctx context.Context, ops *k8s.SessionManager, cfg *k8s.SessionConfig, c *Cluster, podName string) error {
	allowed := false
	if pods, podErr := ops.SessionPods(ctx, cfg, c.EffectiveClusterCode()); podErr == nil {
		for _, pod := range pods {
			if pod.Name == podName {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		proxyDeployment, _, _ := k8s.ProxyResourceNames(c.EffectiveClusterCode())
		if cfg.JavaProxy.DeploymentName != "" {
			proxyDeployment = cfg.JavaProxy.DeploymentName
		}
		if strings.HasPrefix(podName, proxyDeployment+"-") {
			allowed = true
		}
	}
	if !allowed {
		return fmt.Errorf("cluster: pod %q does not belong to this cluster", podName)
	}
	return nil
}

func (s *Service) ReadK8sPodLogs(ctx context.Context, c *Cluster, podName string, tailLines int64, since *time.Time) (string, error) {
	return s.ReadK8sPodLogsWithMode(ctx, c, podName, tailLines, "tail", since)
}

func (s *Service) ReadK8sPodLogsWithMode(ctx context.Context, c *Cluster, podName string, lines int64, mode string, since *time.Time) (string, error) {
	return s.readK8sPodLogsBase(ctx, c, podName, lines, mode, since, false)
}

var k8sLogTimestampLinePattern = regexp.MustCompile(`^(?:\[?\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2})`)

func (s *Service) ReadK8sPodLogsAdvanced(ctx context.Context, c *Cluster, podName string, lines int64, mode string, since *time.Time, previous bool, filter string, contextLines int, isRegex bool) (string, error) {
	fetchLines := lines
	trimmedFilter := strings.TrimSpace(filter)
	scanCapped := false
	if trimmedFilter != "" {
		if lines <= 0 {
			fetchLines = 2000
		} else {
			fetchLines = lines * 10
			if fetchLines < 1000 {
				fetchLines = 1000
			}
			if fetchLines > 2000 {
				fetchLines = 2000
				scanCapped = true
			}
		}
	}
	raw, err := s.readK8sPodLogsBase(ctx, c, podName, fetchLines, mode, since, previous)
	if err != nil {
		return "", err
	}
	filtered, err := filterClusterLogLinesWithContext(raw, filter, contextLines, isRegex)
	if err != nil {
		return "", err
	}
	resultLines := strings.Split(strings.TrimSuffix(filtered, "\n"), "\n")
	if filtered == "" {
		resultLines = []string{}
	}
	limit := int(lines)
	if limit <= 0 {
		limit = 500
	}
	if len(resultLines) > limit {
		if strings.EqualFold(strings.TrimSpace(mode), "head") {
			resultLines = resultLines[:limit]
		} else {
			resultLines = resultLines[len(resultLines)-limit:]
		}
	}
	if scanCapped && len(resultLines) > 0 {
		resultLines = append([]string{"... [scan truncated: searched latest 2000 lines]"}, resultLines...)
	}
	return strings.Join(resultLines, "\n"), nil
}

type k8sLogEntrySpan struct {
	startLine int
	endLine   int
	hasTS     bool
}

func filterClusterLogLinesWithContext(raw, filter string, contextLines int, isRegex bool) (string, error) {
	trimmedFilter := strings.TrimSpace(filter)
	if trimmedFilter == "" {
		return raw, nil
	}
	var compiled *regexp.Regexp
	if isRegex {
		if len(filter) > 512 {
			return "", fmt.Errorf("%w: filter regex exceeds 512 characters", ErrInvalidNodeLogRequest)
		}
		var err error
		compiled, err = regexp.Compile(filter)
		if err != nil {
			return "", fmt.Errorf("%w: invalid filter regex: %v", ErrInvalidNodeLogRequest, err)
		}
	}
	matches := func(line string) bool {
		if compiled != nil {
			return compiled.MatchString(line)
		}
		return strings.Contains(line, filter)
	}
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	entries := make([]k8sLogEntrySpan, 0, len(lines)/2+1)
	for index, line := range lines {
		hasTS := k8sLogTimestampLinePattern.MatchString(line)
		if hasTS || len(entries) == 0 || !entries[len(entries)-1].hasTS {
			entries = append(entries, k8sLogEntrySpan{startLine: index, endLine: index, hasTS: hasTS})
			continue
		}
		entries[len(entries)-1].endLine = index
	}
	if contextLines < 0 {
		contextLines = 0
	}
	if contextLines > 50 {
		contextLines = 50
	}
	included := make([]bool, len(lines))
	for _, entry := range entries {
		matched := false
		for idx := entry.startLine; idx <= entry.endLine; idx++ {
			if matches(lines[idx]) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		start := entry.startLine - contextLines
		if start < 0 {
			start = 0
		}
		end := entry.endLine + contextLines
		if end >= len(lines) {
			end = len(lines) - 1
		}
		for current := start; current <= end; current++ {
			included[current] = true
		}
	}
	filtered := make([]string, 0, len(lines))
	prevIncluded := -1
	for index, line := range lines {
		if !included[index] {
			continue
		}
		if prevIncluded >= 0 && index > prevIncluded+1 && contextLines > 0 {
			filtered = append(filtered, "--")
		}
		filtered = append(filtered, line)
		prevIncluded = index
	}
	return strings.Join(filtered, "\n"), nil
}

func (s *Service) readK8sPodLogsBase(ctx context.Context, c *Cluster, podName string, lines int64, mode string, since *time.Time, previous bool) (string, error) {
	if c == nil || !c.IsKubernetes() {
		return "", errors.New("cluster: not a kubernetes cluster")
	}
	if s.k8sManager == nil {
		return "", errors.New("cluster: k8s dependencies not configured")
	}
	if !c.Capabilities().HasRuntimePods {
		return "", errors.New("cluster: kubernetes application template has no runtime pods")
	}
	isHead := strings.EqualFold(strings.TrimSpace(mode), "head")
	if c.IsK8sAppInstance() {
		meta := c.K8sApplicationInstanceInfo()
		if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
			return "", errors.New("cluster: invalid kubernetes application instance metadata")
		}
		appMgr := k8s.NewApplicationManager(s.k8sManager)
		if isHead {
			return appMgr.GetApplicationPodHeadLogsWithOptions(ctx, meta.HostID, meta.Namespace, meta.ApplicationID, podName, lines, &k8s.PodLogReadOptions{SinceTime: since, Previous: previous})
		}
		return appMgr.GetApplicationPodLogsWithOptions(ctx, meta.HostID, meta.Namespace, meta.ApplicationID, podName, lines, &k8s.PodLogReadOptions{SinceTime: since, Previous: previous})
	}
	cfg, err := s.requireK8sSession(c)
	if err != nil {
		return "", err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	if err := s.ensureK8sSessionPodAllowed(ctx, ops, cfg, c, podName); err != nil {
		return "", err
	}
	if isHead {
		return ops.PodHeadLogsWithOptions(ctx, cfg, podName, lines, &k8s.PodLogReadOptions{SinceTime: since, Previous: previous})
	}
	return ops.PodLogsWithOptions(ctx, cfg, podName, lines, &k8s.PodLogReadOptions{SinceTime: since, Previous: previous})
}

func sanitizeClusterLogFilenamePart(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "._-")
}

func k8sPodLogsDownloadFilename(clusterID uint, podName string) string {
	safePod := sanitizeClusterLogFilenamePart(podName)
	if safePod == "" {
		safePod = "pod"
	}
	return fmt.Sprintf("stx-cluster-%d-%s.log", clusterID, safePod)
}

func (s *Service) OpenK8sPodLogsStream(ctx context.Context, c *Cluster, podName string, maxBytes int64) (io.ReadCloser, string, string, error) {
	if c == nil || !c.IsKubernetes() {
		return nil, "", "", errors.New("cluster: not a kubernetes cluster")
	}
	if s.k8sManager == nil {
		return nil, "", "", errors.New("cluster: k8s dependencies not configured")
	}
	if !c.Capabilities().HasRuntimePods {
		return nil, "", "", errors.New("cluster: kubernetes application template has no runtime pods")
	}
	trimmedPod := strings.TrimSpace(podName)
	if trimmedPod == "" {
		return nil, "", "", errors.New("cluster: pod name is required")
	}
	filename := k8sPodLogsDownloadFilename(c.ID, trimmedPod)
	if c.IsK8sAppInstance() {
		meta := c.K8sApplicationInstanceInfo()
		if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
			return nil, "", "", errors.New("cluster: invalid kubernetes application instance metadata")
		}
		stream, err := k8s.NewApplicationManager(s.k8sManager).StreamApplicationPodLogs(ctx, meta.HostID, meta.Namespace, meta.ApplicationID, trimmedPod, maxBytes)
		if err != nil {
			return nil, "", "", err
		}
		return stream, filename, "k8s-application-pod", nil
	}
	cfg, err := s.requireK8sSession(c)
	if err != nil {
		return nil, "", "", err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	if err := s.ensureK8sSessionPodAllowed(ctx, ops, cfg, c, trimmedPod); err != nil {
		return nil, "", "", err
	}
	stream, err := ops.StreamPodLogs(ctx, cfg, trimmedPod, maxBytes)
	if err != nil {
		return nil, "", "", err
	}
	return stream, filename, "k8s-session-pod", nil
}

func (s *Service) ReadK8sEffectiveConfigFiles(ctx context.Context, c *Cluster) (string, map[string]string, error) {
	if c == nil || !c.IsKubernetes() {
		return "", nil, errors.New("cluster: not a kubernetes cluster")
	}
	if s.k8sManager == nil {
		return "", nil, errors.New("cluster: k8s dependencies not configured")
	}
	switch {
	case infra.IsK8sSession(c.InfraType):
		cfg, err := s.requireK8sSession(c)
		if err != nil {
			return "", nil, err
		}
		files, err := k8s.NewSessionManager(s.k8sManager).ReadConfigMap(ctx, cfg)
		if err != nil {
			return K8sConfigSourceConfigMap, nil, err
		}
		return K8sConfigSourceConfigMap, files, nil

	case c.IsK8sAppTemplate():
		cfg := c.K8sApplicationConfig()
		if cfg == nil {
			return "", nil, errors.New("cluster: invalid kubernetes application template config")
		}
		switch cfg.ConfigSource.Mode {
		case "", k8s.ConfigSourceImageDefault:
			return K8sConfigSourceImageDefault, map[string]string{}, nil
		case k8s.ConfigSourceSTXManaged:
			cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
			if cmName == "" {
				return K8sConfigSourceSTXManaged, map[string]string{}, nil
			}
			files, err := k8s.NewApplicationManager(s.k8sManager).ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cmName)
			if err != nil {
				if apierrors.IsNotFound(err) {
					return K8sConfigSourceSTXManaged, map[string]string{}, nil
				}
				return K8sConfigSourceSTXManaged, nil, err
			}
			return K8sConfigSourceSTXManaged, files, nil
		case k8s.ConfigSourceExternalRef:
			cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
			if cmName == "" {
				return K8sConfigSourceExternalRef, map[string]string{}, nil
			}
			files, err := k8s.NewApplicationManager(s.k8sManager).ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cmName)
			if err != nil {
				return K8sConfigSourceExternalRef, nil, err
			}
			return K8sConfigSourceExternalRef, files, nil
		default:
			return K8sConfigSourceImageDefault, map[string]string{}, nil
		}

	case c.IsK8sAppInstance():
		var parentFiles map[string]string
		parentSource := K8sConfigSourceImageDefault
		var parentErr error
		var parentID uint
		var parentCluster *Cluster
		if c.ParentClusterID != nil && *c.ParentClusterID > 0 {
			parentID = *c.ParentClusterID
		} else if meta := c.K8sApplicationInstanceInfo(); meta != nil && meta.TemplateID > 0 {
			parentID = meta.TemplateID
		}
		if parentID > 0 && s.repo != nil {
			if parent, err := s.repo.GetByID(ctx, parentID, false); err == nil && parent != nil && parent.IsK8sAppTemplate() {
				parentCluster = parent
				var src string
				src, parentFiles, parentErr = s.ReadK8sEffectiveConfigFiles(ctx, parent)
				if src != "" {
					parentSource = src
				}
			}
		}
		if hostID, ns, ok := ResolveK8sHostAndNamespace(c); ok {
			candidates := make([]string, 0, 2)
			if meta := c.K8sApplicationInstanceInfo(); meta != nil && strings.TrimSpace(meta.ApplicationID) != "" {
				candidates = append(candidates, k8s.CompanionRuntimeConfigMapName(meta.ApplicationID))
			}
			if parentCluster != nil {
				tplRuntimeCM := k8s.TemplateRuntimeConfigMapName(parentCluster.EffectiveClusterCode())
				if len(candidates) == 0 || candidates[0] != tplRuntimeCM {
					candidates = append(candidates, tplRuntimeCM)
				}
			} else if parentID > 0 {
				tplRuntimeCM := k8s.TemplateRuntimeConfigMapName(fmt.Sprintf("tpl-%d", parentID))
				if len(candidates) == 0 || candidates[0] != tplRuntimeCM {
					candidates = append(candidates, tplRuntimeCM)
				}
			}
			appMgr := k8s.NewApplicationManager(s.k8sManager)
			for _, runtimeCMName := range candidates {
				runtimeFiles, runtimeErr := appMgr.ReadConfigMapByName(ctx, hostID, ns, runtimeCMName)
				if runtimeErr == nil {
					merged := make(map[string]string, len(parentFiles)+len(runtimeFiles))
					if parentErr == nil {
						for k, v := range parentFiles {
							merged[k] = v
						}
					}
					for k, v := range runtimeFiles {
						merged[k] = v
					}
					if parentErr == nil && parentSource != "" && parentSource != K8sConfigSourceImageDefault {
						return parentSource, merged, nil
					}
					return K8sConfigSourceConfigMap, merged, nil
				}
				if !apierrors.IsNotFound(runtimeErr) {
					return K8sConfigSourceConfigMap, nil, runtimeErr
				}
			}
		}
		if parentErr != nil {
			return parentSource, nil, parentErr
		}
		if parentFiles == nil {
			parentFiles = map[string]string{}
		}
		return parentSource, parentFiles, nil

	default:
		return "", map[string]string{}, nil
	}
}

func (s *Service) ListK8sWarningEvents(ctx context.Context, c *Cluster, pods []*k8s.PodInfo) ([]k8s.WarningEvent, error) {
	if c == nil || !c.IsKubernetes() || s.k8sManager == nil {
		return []k8s.WarningEvent{}, nil
	}
	if c.IsK8sAppTemplate() {
		return []k8s.WarningEvent{}, nil
	}
	if c.IsK8sAppInstance() {
		meta := c.K8sApplicationInstanceInfo()
		if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
			return []k8s.WarningEvent{}, nil
		}
		appEvents, err := k8s.NewApplicationManager(s.k8sManager).GetApplicationEvents(ctx, meta.HostID, meta.Namespace, meta.ApplicationID)
		if err != nil {
			return nil, err
		}
		out := make([]k8s.WarningEvent, 0)
		for _, ev := range appEvents {
			if !strings.EqualFold(strings.TrimSpace(ev.Type), "Warning") {
				continue
			}
			firstSeen, _ := time.Parse(time.RFC3339, strings.TrimSpace(ev.FirstTimestamp))
			lastSeen, _ := time.Parse(time.RFC3339, strings.TrimSpace(ev.LastTimestamp))
			if firstSeen.IsZero() {
				firstSeen = lastSeen
			}
			if lastSeen.IsZero() {
				lastSeen = firstSeen
			}
			count := ev.Count
			if count <= 0 {
				count = 1
			}
			out = append(out, k8s.WarningEvent{
				Reason:       strings.TrimSpace(ev.Reason),
				Message:      strings.TrimSpace(ev.Message),
				InvolvedKind: strings.TrimSpace(ev.InvolvedKind),
				InvolvedName: strings.TrimSpace(ev.InvolvedName),
				Count:        count,
				FirstSeenAt:  firstSeen.UTC(),
				LastSeenAt:   lastSeen.UTC(),
			})
		}
		sort.SliceStable(out, func(i, j int) bool {
			if !out[i].LastSeenAt.Equal(out[j].LastSeenAt) {
				return out[i].LastSeenAt.After(out[j].LastSeenAt)
			}
			if out[i].InvolvedName != out[j].InvolvedName {
				return out[i].InvolvedName < out[j].InvolvedName
			}
			return out[i].Reason < out[j].Reason
		})
		return out, nil
	}

	cfg := c.K8sSessionConfig()
	if cfg == nil {
		return []k8s.WarningEvent{}, nil
	}
	events, forbidden, err := s.k8sManager.ListNamespaceWarningEvents(ctx, cfg.HostID, cfg.Namespace)
	if forbidden {
		return []k8s.WarningEvent{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return []k8s.WarningEvent{}, nil
	}
	if len(pods) == 0 {
		if listed, listErr := s.ListK8sRuntimePods(ctx, c); listErr == nil {
			pods = listed
		}
	}
	matcher := newK8sSessionEventMatcher(c, cfg, pods)
	filtered := make([]k8s.WarningEvent, 0, len(events))
	for _, ev := range events {
		if matcher.matches(ev.InvolvedName) {
			filtered = append(filtered, ev)
		}
	}
	return filtered, nil
}

type k8sSessionEventMatcher struct {
	exactNames map[string]struct{}
	prefixes   []string
}

func newK8sSessionEventMatcher(c *Cluster, cfg *k8s.SessionConfig, pods []*k8s.PodInfo) *k8sSessionEventMatcher {
	m := &k8sSessionEventMatcher{
		exactNames: make(map[string]struct{}),
		prefixes:   make([]string, 0, 6),
	}
	addExact := func(name string) {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			m.exactNames[trimmed] = struct{}{}
		}
	}
	addPrefix := func(name string) {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			m.prefixes = append(m.prefixes, trimmed+"-")
		}
	}
	for _, pod := range pods {
		if pod != nil {
			addExact(pod.Name)
			addExact(pod.WorkloadName)
			addPrefix(pod.WorkloadName)
		}
	}
	if cfg != nil {
		addExact(cfg.MasterWorkloadName)
		addPrefix(cfg.MasterWorkloadName)
		addExact(cfg.WorkerWorkloadName)
		addPrefix(cfg.WorkerWorkloadName)
		addExact(cfg.HybridWorkloadName)
		addPrefix(cfg.HybridWorkloadName)
		addExact(cfg.MasterServiceName)
		addExact(cfg.ClusterServiceName)
		addExact(cfg.ConfigMapName)
		addExact(cfg.JavaProxy.DeploymentName)
		addPrefix(cfg.JavaProxy.DeploymentName)
		addExact(cfg.JavaProxy.ServiceName)
	}
	if c != nil {
		if code := strings.TrimSpace(c.ClusterCode); code != "" {
			addExact(code)
			addPrefix(code)
		}
	}
	return m
}

func (m *k8sSessionEventMatcher) matches(involvedName string) bool {
	if m == nil || (len(m.exactNames) == 0 && len(m.prefixes) == 0) {
		return true
	}
	name := strings.TrimSpace(involvedName)
	if name == "" {
		return false
	}
	if _, ok := m.exactNames[name]; ok {
		return true
	}
	for _, prefix := range m.prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
