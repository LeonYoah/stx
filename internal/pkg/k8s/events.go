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
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type WarningEvent struct {
	UID          string    `json:"uid,omitempty"`
	Name         string    `json:"name,omitempty"`
	Reason       string    `json:"reason"`
	Message      string    `json:"message"`
	InvolvedKind string    `json:"involved_kind"`
	InvolvedName string    `json:"involved_name"`
	Count        int32     `json:"count"`
	FirstSeenAt  time.Time `json:"first_seen_at,omitempty"`
	LastSeenAt   time.Time `json:"last_seen_at,omitempty"`
}

func (m *ClientManager) ListNamespaceWarningEvents(ctx context.Context, hostID uint, namespace string) ([]WarningEvent, bool, error) {
	if m == nil {
		return nil, false, fmt.Errorf("k8s: client manager is unavailable")
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	clientset, err := m.Clientset(ctx, hostID)
	if err != nil {
		return nil, false, err
	}
	items := make([]corev1.Event, 0, 200)
	continueToken := ""
	for {
		evList, err := clientset.CoreV1().Events(ns).List(ctx, metav1.ListOptions{
			FieldSelector: "type=Warning",
			Limit:         200,
			Continue:      continueToken,
		})
		if err != nil {
			if apierrors.IsForbidden(err) {
				return []WarningEvent{}, true, nil
			}
			return nil, false, fmt.Errorf("k8s: list namespace warning events failed: %w", err)
		}
		if evList == nil {
			break
		}
		items = append(items, evList.Items...)
		continueToken = evList.Continue
		if continueToken == "" {
			break
		}
	}
	if len(items) == 0 {
		return []WarningEvent{}, false, nil
	}
	result := make([]WarningEvent, 0, len(items))
	for i := range items {
		ev := &items[i]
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
		firstSeen := resolveCoreEventFirstSeen(ev)
		lastSeen := resolveCoreEventLastSeen(ev)
		if firstSeen.IsZero() {
			firstSeen = lastSeen
		}
		if lastSeen.IsZero() {
			lastSeen = firstSeen
		}
		result = append(result, WarningEvent{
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
	sortWarningEventsDesc(result)
	if len(result) > 200 {
		result = result[:200]
	}
	return result, false, nil
}

func sortWarningEventsDesc(events []WarningEvent) {
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].LastSeenAt.Equal(events[j].LastSeenAt) {
			return events[i].LastSeenAt.After(events[j].LastSeenAt)
		}
		if events[i].InvolvedName != events[j].InvolvedName {
			return events[i].InvolvedName < events[j].InvolvedName
		}
		return events[i].Reason < events[j].Reason
	})
}

func resolveCoreEventFirstSeen(ev *corev1.Event) time.Time {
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

func resolveCoreEventLastSeen(ev *corev1.Event) time.Time {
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
