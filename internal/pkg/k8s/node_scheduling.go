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

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type NodeLabelOption struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Pair      string `json:"pair"`
	NodeCount int    `json:"node_count"`
	System    bool   `json:"system,omitempty"`
}

type NodeTaintOption struct {
	Key       string `json:"key"`
	Value     string `json:"value,omitempty"`
	Effect    string `json:"effect"`
	NodeCount int    `json:"node_count"`
}

type NodeSchedulingSummary struct {
	Name          string            `json:"name"`
	Ready         bool              `json:"ready"`
	Unschedulable bool              `json:"unschedulable,omitempty"`
	Labels        map[string]string `json:"labels"`
	Taints        []Toleration      `json:"taints"`
}

type NodeSchedulingCatalog struct {
	Available bool                    `json:"available"`
	Reason    string                  `json:"reason,omitempty"`
	NodeCount int                     `json:"node_count"`
	Labels    []NodeLabelOption       `json:"labels"`
	Taints    []NodeTaintOption       `json:"taints"`
	Nodes     []NodeSchedulingSummary `json:"nodes"`
}

type SchedulingMatchReport struct {
	MatchedSchedulable    int
	MatchedBlockedByTaint int
	UntoleratedTaints     []Toleration
}

func NormalizeNodeSelector(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for rawKey, rawVal := range in {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		out[key] = strings.TrimSpace(rawVal)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneTolerationSlice(in []Toleration) []Toleration {
	if len(in) == 0 {
		return nil
	}
	out := make([]Toleration, len(in))
	copy(out, in)
	return out
}

func ValidateNodeSelectorMap(selector map[string]string, field string) error {
	for rawKey, rawVal := range selector {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			return fmt.Errorf("k8s: %s label key must not be empty", field)
		}
		if errs := validation.IsQualifiedName(key); len(errs) > 0 {
			return fmt.Errorf("k8s: %s invalid label key %q: %s", field, key, strings.Join(errs, "; "))
		}
		val := strings.TrimSpace(rawVal)
		if errs := validation.IsValidLabelValue(val); len(errs) > 0 {
			return fmt.Errorf("k8s: %s invalid label value %q for key %q: %s", field, val, key, strings.Join(errs, "; "))
		}
	}
	return nil
}

func ValidateTolerationSpec(tol Toleration, field string) error {
	if strings.TrimSpace(tol.Key) == "" {
		return fmt.Errorf("k8s: %s toleration key must not be empty", field)
	}
	op := strings.TrimSpace(tol.Operator)
	switch op {
	case "", string(corev1.TolerationOpEqual):
	case string(corev1.TolerationOpExists):
		if strings.TrimSpace(tol.Value) != "" {
			return fmt.Errorf("k8s: %s toleration value must be empty when operator is Exists", field)
		}
	default:
		return fmt.Errorf("k8s: %s invalid toleration operator %q", field, op)
	}
	effect := strings.TrimSpace(tol.Effect)
	if effect != "" {
		switch effect {
		case string(corev1.TaintEffectNoSchedule),
			string(corev1.TaintEffectPreferNoSchedule),
			string(corev1.TaintEffectNoExecute):
		default:
			return fmt.Errorf("k8s: %s invalid toleration effect %q", field, effect)
		}
	}
	return nil
}

func NormalizeTolerations(in []Toleration) []Toleration {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]Toleration, 0, len(in))
	for _, raw := range in {
		key := strings.TrimSpace(raw.Key)
		if key == "" {
			continue
		}
		val := strings.TrimSpace(raw.Value)
		op := strings.TrimSpace(raw.Operator)
		if strings.EqualFold(op, string(corev1.TolerationOpExists)) || (op == "" && val == "") {
			op = string(corev1.TolerationOpExists)
			val = ""
		} else {
			op = string(corev1.TolerationOpEqual)
		}
		effect := strings.TrimSpace(raw.Effect)
		sig := key + "\x00" + op + "\x00" + val + "\x00" + effect
		if _, dup := seen[sig]; dup {
			continue
		}
		seen[sig] = struct{}{}
		out = append(out, Toleration{
			Key:      key,
			Operator: op,
			Value:    val,
			Effect:   effect,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func ToCoreTolerations(in []Toleration) []corev1.Toleration {
	normalized := NormalizeTolerations(in)
	if len(normalized) == 0 {
		return nil
	}
	out := make([]corev1.Toleration, 0, len(normalized))
	for _, tol := range normalized {
		out = append(out, corev1.Toleration{
			Key:      tol.Key,
			Operator: corev1.TolerationOperator(tol.Operator),
			Value:    tol.Value,
			Effect:   corev1.TaintEffect(tol.Effect),
		})
	}
	return out
}

func isIgnoredNodeLabelKey(key string) bool {
	switch key {
	case "node.kubernetes.io/exclude-from-external-load-balancers":
		return true
	default:
		return false
	}
}

func isSystemNodeLabelKey(key string) bool {
	for _, prefix := range []string{
		"kubernetes.io/",
		"beta.kubernetes.io/",
		"k8s.io/",
		"node.kubernetes.io/",
		"topology.kubernetes.io/",
		"node-role.kubernetes.io/",
		"failure-domain.beta.kubernetes.io/",
	} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func isTransientConditionTaintKey(key string) bool {
	switch key {
	case "node.kubernetes.io/not-ready",
		"node.kubernetes.io/unreachable",
		"node.kubernetes.io/memory-pressure",
		"node.kubernetes.io/disk-pressure",
		"node.kubernetes.io/pid-pressure",
		"node.kubernetes.io/network-unavailable",
		"node.kubernetes.io/unschedulable",
		"node.cloudprovider.kubernetes.io/uninitialized":
		return true
	default:
		return false
	}
}

func (m *ClientManager) InspectNodeScheduling(ctx context.Context, hostID uint) (*NodeSchedulingCatalog, error) {
	clientset, err := m.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	list, err := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			return &NodeSchedulingCatalog{
				Available: false,
				Reason:    "forbidden",
				NodeCount: 0,
				Labels:    []NodeLabelOption{},
				Taints:    []NodeTaintOption{},
				Nodes:     []NodeSchedulingSummary{},
			}, nil
		}
		return nil, fmt.Errorf("k8s: list nodes failed: %w", err)
	}

	labelCounts := make(map[string]*NodeLabelOption)
	taintCounts := make(map[string]*NodeTaintOption)
	nodes := make([]NodeSchedulingSummary, 0, len(list.Items))

	for i := range list.Items {
		node := &list.Items[i]
		ready := false
		for _, cond := range node.Status.Conditions {
			if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
				ready = true
				break
			}
		}

		nodeLabels := make(map[string]string, len(node.Labels))
		for k, v := range node.Labels {
			nodeLabels[k] = v
			if isIgnoredNodeLabelKey(k) {
				continue
			}
			pair := k + "=" + v
			if opt, ok := labelCounts[pair]; ok {
				opt.NodeCount++
			} else {
				labelCounts[pair] = &NodeLabelOption{
					Key:       k,
					Value:     v,
					Pair:      pair,
					NodeCount: 1,
					System:    isSystemNodeLabelKey(k),
				}
			}
		}

		nodeTaints := make([]Toleration, 0, len(node.Spec.Taints))
		for _, taint := range node.Spec.Taints {
			op := string(corev1.TolerationOpEqual)
			if taint.Value == "" {
				op = string(corev1.TolerationOpExists)
			}
			nodeTaints = append(nodeTaints, Toleration{
				Key:      taint.Key,
				Operator: op,
				Value:    taint.Value,
				Effect:   string(taint.Effect),
			})
			if isTransientConditionTaintKey(taint.Key) {
				continue
			}
			tKey := taint.Key + "\x00" + taint.Value + "\x00" + string(taint.Effect)
			if opt, ok := taintCounts[tKey]; ok {
				opt.NodeCount++
			} else {
				taintCounts[tKey] = &NodeTaintOption{
					Key:       taint.Key,
					Value:     taint.Value,
					Effect:    string(taint.Effect),
					NodeCount: 1,
				}
			}
		}

		nodes = append(nodes, NodeSchedulingSummary{
			Name:          node.Name,
			Ready:         ready,
			Unschedulable: node.Spec.Unschedulable,
			Labels:        nodeLabels,
			Taints:        nodeTaints,
		})
	}

	sort.Slice(nodes, func(i, j int) bool {
		return nodes[i].Name < nodes[j].Name
	})

	labelOptions := make([]NodeLabelOption, 0, len(labelCounts))
	for _, opt := range labelCounts {
		labelOptions = append(labelOptions, *opt)
	}
	sort.Slice(labelOptions, func(i, j int) bool {
		if labelOptions[i].System != labelOptions[j].System {
			return !labelOptions[i].System
		}
		iHost := labelOptions[i].Key == "kubernetes.io/hostname"
		jHost := labelOptions[j].Key == "kubernetes.io/hostname"
		if iHost != jHost {
			return !iHost
		}
		if labelOptions[i].NodeCount != labelOptions[j].NodeCount {
			return labelOptions[i].NodeCount > labelOptions[j].NodeCount
		}
		return labelOptions[i].Pair < labelOptions[j].Pair
	})

	taintOptions := make([]NodeTaintOption, 0, len(taintCounts))
	for _, opt := range taintCounts {
		taintOptions = append(taintOptions, *opt)
	}
	sort.Slice(taintOptions, func(i, j int) bool {
		if taintOptions[i].NodeCount != taintOptions[j].NodeCount {
			return taintOptions[i].NodeCount > taintOptions[j].NodeCount
		}
		if taintOptions[i].Key != taintOptions[j].Key {
			return taintOptions[i].Key < taintOptions[j].Key
		}
		if taintOptions[i].Value != taintOptions[j].Value {
			return taintOptions[i].Value < taintOptions[j].Value
		}
		return taintOptions[i].Effect < taintOptions[j].Effect
	})

	return &NodeSchedulingCatalog{
		Available: true,
		NodeCount: len(nodes),
		Labels:    labelOptions,
		Taints:    taintOptions,
		Nodes:     nodes,
	}, nil
}

func tolerationMatchesTaint(tol Toleration, taint Toleration) bool {
	if tol.Effect != "" && tol.Effect != taint.Effect {
		return false
	}
	if tol.Key != "" && tol.Key != taint.Key {
		return false
	}
	if strings.EqualFold(tol.Operator, string(corev1.TolerationOpExists)) || (tol.Operator == "" && tol.Value == "") {
		return true
	}
	return tol.Value == taint.Value
}

func MatchNodesForScheduling(nodes []NodeSchedulingSummary, selector map[string]string, tolerations []Toleration) SchedulingMatchReport {
	normalizedTols := NormalizeTolerations(tolerations)
	report := SchedulingMatchReport{
		UntoleratedTaints: []Toleration{},
	}
	seenUntolerated := make(map[string]struct{})

	for _, node := range nodes {
		if !node.Ready || node.Unschedulable {
			continue
		}
		matched := true
		for k, v := range selector {
			if nodeVal, ok := node.Labels[k]; !ok || nodeVal != v {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}

		blocked := false
		for _, taint := range node.Taints {
			if taint.Effect != string(corev1.TaintEffectNoSchedule) && taint.Effect != string(corev1.TaintEffectNoExecute) {
				continue
			}
			if isTransientConditionTaintKey(taint.Key) {
				continue
			}
			tolerated := false
			for _, tol := range normalizedTols {
				if tolerationMatchesTaint(tol, taint) {
					tolerated = true
					break
				}
			}
			if !tolerated {
				blocked = true
				sig := taint.Key + "\x00" + taint.Value + "\x00" + taint.Effect
				if _, exists := seenUntolerated[sig]; !exists {
					seenUntolerated[sig] = struct{}{}
					report.UntoleratedTaints = append(report.UntoleratedTaints, taint)
				}
			}
		}
		if blocked {
			report.MatchedBlockedByTaint++
		} else {
			report.MatchedSchedulable++
		}
	}
	return report
}
