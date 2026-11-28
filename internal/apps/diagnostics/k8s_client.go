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

package diagnostics

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type k8sWarningEvent struct {
	UID          string
	Name         string
	Reason       string
	Message      string
	InvolvedKind string
	InvolvedName string
	Count        int32
	FirstSeenAt  time.Time
	LastSeenAt   time.Time
}

type k8sDiagnosticsClient interface {
	SessionPods(ctx context.Context, cfg *k8s.SessionConfig, clusterCode string) ([]*k8s.PodInfo, error)
	ReadConfigMap(ctx context.Context, cfg *k8s.SessionConfig) (map[string]string, error)
	PodLogs(ctx context.Context, cfg *k8s.SessionConfig, podName string, tailLines int64, sinceTime *time.Time) (string, error)
	ListNamespaceWarningEvents(ctx context.Context, cfg *k8s.SessionConfig) ([]k8sWarningEvent, bool, error)
}

type k8sClientManagerAdapter struct {
	manager *k8s.ClientManager
}

func newK8sDiagnosticsClient(manager *k8s.ClientManager) k8sDiagnosticsClient {
	if manager == nil {
		return nil
	}
	return &k8sClientManagerAdapter{manager: manager}
}

func (a *k8sClientManagerAdapter) SessionPods(ctx context.Context, cfg *k8s.SessionConfig, clusterCode string) ([]*k8s.PodInfo, error) {
	if a == nil || a.manager == nil || cfg == nil {
		return nil, fmt.Errorf("k8s: client manager is unavailable")
	}
	return k8s.NewSessionManager(a.manager).SessionPods(ctx, cfg, clusterCode)
}

func (a *k8sClientManagerAdapter) ReadConfigMap(ctx context.Context, cfg *k8s.SessionConfig) (map[string]string, error) {
	if a == nil || a.manager == nil || cfg == nil {
		return nil, fmt.Errorf("k8s: client manager is unavailable")
	}
	return k8s.NewSessionManager(a.manager).ReadConfigMap(ctx, cfg)
}

func (a *k8sClientManagerAdapter) PodLogs(ctx context.Context, cfg *k8s.SessionConfig, podName string, tailLines int64, sinceTime *time.Time) (string, error) {
	if a == nil || a.manager == nil || cfg == nil {
		return "", fmt.Errorf("k8s: client manager is unavailable")
	}
	return k8s.NewSessionManager(a.manager).PodLogs(ctx, cfg, podName, tailLines, sinceTime)
}

func (a *k8sClientManagerAdapter) ListNamespaceWarningEvents(ctx context.Context, cfg *k8s.SessionConfig) ([]k8sWarningEvent, bool, error) {
	if a == nil || a.manager == nil || cfg == nil {
		return nil, false, fmt.Errorf("k8s: client manager is unavailable")
	}
	clientset, err := a.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, false, err
	}
	evList, err := clientset.CoreV1().Events(cfg.Namespace).List(ctx, metav1.ListOptions{
		FieldSelector: "type=Warning",
		Limit:         200,
	})
	if err != nil {
		if apierrors.IsForbidden(err) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("k8s: list namespace warning events failed: %w", err)
	}
	if evList == nil || len(evList.Items) == 0 {
		return []k8sWarningEvent{}, false, nil
	}

	result := make([]k8sWarningEvent, 0, len(evList.Items))
	for i := range evList.Items {
		ev := &evList.Items[i]
		if !strings.EqualFold(strings.TrimSpace(ev.Type), corev1.EventTypeWarning) {
			continue
		}
		count := ev.Count
		if ev.Series != nil && ev.Series.Count > count {
			count = ev.Series.Count
		}
		if count <= 0 {
			count = 1
		}
		firstSeen := resolveK8sEventFirstSeen(ev)
		lastSeen := resolveK8sEventLastSeen(ev)
		if firstSeen.IsZero() {
			firstSeen = lastSeen
		}
		if lastSeen.IsZero() {
			lastSeen = firstSeen
		}
		result = append(result, k8sWarningEvent{
			UID:          string(ev.UID),
			Name:         ev.Name,
			Reason:       strings.TrimSpace(ev.Reason),
			Message:      strings.TrimSpace(ev.Message),
			InvolvedKind: strings.TrimSpace(ev.InvolvedObject.Kind),
			InvolvedName: strings.TrimSpace(ev.InvolvedObject.Name),
			Count:        count,
			FirstSeenAt:  firstSeen,
			LastSeenAt:   lastSeen,
		})
	}
	sort.SliceStable(result, func(i, j int) bool {
		if !result[i].LastSeenAt.Equal(result[j].LastSeenAt) {
			return result[i].LastSeenAt.After(result[j].LastSeenAt)
		}
		if result[i].InvolvedName != result[j].InvolvedName {
			return result[i].InvolvedName < result[j].InvolvedName
		}
		return result[i].Reason < result[j].Reason
	})
	return result, false, nil
}

func resolveK8sEventFirstSeen(ev *corev1.Event) time.Time {
	if ev == nil {
		return time.Time{}
	}
	if !ev.FirstTimestamp.IsZero() {
		return ev.FirstTimestamp.Time.UTC()
	}
	if !ev.EventTime.IsZero() {
		return ev.EventTime.Time.UTC()
	}
	if !ev.CreationTimestamp.IsZero() {
		return ev.CreationTimestamp.Time.UTC()
	}
	return time.Time{}
}

func resolveK8sEventLastSeen(ev *corev1.Event) time.Time {
	if ev == nil {
		return time.Time{}
	}
	if ev.Series != nil && !ev.Series.LastObservedTime.IsZero() {
		return ev.Series.LastObservedTime.Time.UTC()
	}
	if !ev.LastTimestamp.IsZero() {
		return ev.LastTimestamp.Time.UTC()
	}
	if !ev.EventTime.IsZero() {
		return ev.EventTime.Time.UTC()
	}
	if !ev.CreationTimestamp.IsZero() {
		return ev.CreationTimestamp.Time.UTC()
	}
	return time.Time{}
}

func resolveK8sClusterHostID(clusterInfo *cluster.Cluster, cfg *k8s.SessionConfig) uint {
	if cfg != nil && cfg.HostID > 0 {
		return cfg.HostID
	}
	if clusterInfo != nil && clusterInfo.K8sHostID != nil {
		return *clusterInfo.K8sHostID
	}
	return 0
}
