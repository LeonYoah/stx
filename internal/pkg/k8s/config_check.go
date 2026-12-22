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
	"path"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type mountedConfig struct{ name, key string }

func mountSources(spec *corev1.PodSpec, container *corev1.Container, target string) []mountedConfig {
	var result, exact []mountedConfig
	for _, m := range container.VolumeMounts {
		if m.SubPathExpr != "" {
			continue
		}
		mounted := path.Clean(m.MountPath)
		var rel string
		if path.IsAbs(target) {
			if mounted != target && !strings.HasPrefix(target, mounted+"/") {
				continue
			}
			rel = strings.TrimPrefix(strings.TrimPrefix(target, mounted), "/")
		} else if path.Base(mounted) != target {
			if m.SubPath != "" && path.Ext(mounted) != "" {
				continue
			}
			rel = target
		}
		keyPath := path.Join(m.SubPath, rel)
		if keyPath == "." || keyPath == "" {
			continue
		}
		destination := &result
		if rel == "" {
			destination = &exact
		}
		for _, v := range spec.Volumes {
			if v.Name != m.Name {
				continue
			}
			collect := func(name string, items []corev1.KeyToPath) {
				if len(items) == 0 {
					*destination = append(*destination, mountedConfig{name, keyPath})
					return
				}
				for _, item := range items {
					if path.Clean(item.Path) == keyPath {
						*destination = append(*destination, mountedConfig{name, item.Key})
					}
				}
			}
			if v.ConfigMap != nil {
				collect(v.ConfigMap.Name, v.ConfigMap.Items)
			}
			if v.Projected != nil {
				for _, source := range v.Projected.Sources {
					if source.ConfigMap != nil {
						collect(source.ConfigMap.Name, source.ConfigMap.Items)
					}
				}
			}
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return result
}

func workloadChecks(ctx context.Context, client kubernetes.Interface, ns string, w *WorkloadSummary, role string, spec *corev1.PodSpec) []precheck.Check {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var container corev1.Container
	for _, c := range spec.Containers {
		if c.Image == w.Image {
			container = c
			break
		}
	}
	hz := precheck.HazelcastFile(role)
	args := append([]string{}, container.Command...)
	args = append(args, container.Args...)
	for _, env := range container.Env {
		if strings.Contains(env.Name, "JAVA") || strings.Contains(env.Name, "JVM") {
			args = append(args, env.Value)
		}
	}
	for _, arg := range args {
		for _, token := range strings.Fields(arg) {
			if value, ok := strings.CutPrefix(strings.Trim(token, "\"'"), "-Dhazelcast.config="); ok {
				hz = precheck.ActiveFile(value)
			}
		}
	}
	version := ExtractSemverFromImage(w.Image)
	cache := map[string]*corev1.ConfigMap{}
	check := func(target, kind string) precheck.Check {
		var selected mountedConfig
		var content []byte
		var sources []mountedConfig
		if target != "unknown" {
			sources = mountSources(spec, &container, target)
		}
		for _, s := range sources {
			cm, seen := cache[s.name]
			if !seen {
				var err error
				cm, err = client.CoreV1().ConfigMaps(ns).Get(ctx, s.name, metav1.GetOptions{})
				if err != nil {
					cm = nil
				}
				cache[s.name] = cm
			}
			if cm == nil {
				selected = s
				content = nil
				break
			}
			raw, ok := cm.Data[s.key]
			if !ok {
				if binary, exists := cm.BinaryData[s.key]; exists {
					raw, ok = string(binary), true
				}
			}
			if !ok {
				continue
			}
			if selected.name != "" {
				selected = mountedConfig{}
				content = nil
				break
			}
			selected = s
			content = []byte(raw)
		}
		if len(sources) == 1 {
			selected = sources[0]
		}
		result := precheck.Inspect(path.Base(target), kind, version, content)
		result.ConfigMap = selected.name
		result.ConfigKey = selected.key
		if result.Status == "unreadable" {
			quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
			if selected.name != "" {
				result.Command = fmt.Sprintf("kubectl auth can-i get configmap/%s -n %s && kubectl get configmap %s -n %s -o go-template='{{range $k, $v := .data}}{{println $k}}{{end}}'", quote(selected.name), quote(ns), quote(selected.name), quote(ns))
			} else {
				result.Command = fmt.Sprintf("kubectl get %s %s -n %s -o jsonpath='{.spec.template.spec.containers[*].volumeMounts}'", strings.ToLower(w.Kind), quote(w.Name), quote(ns))
			}
		}
		return result
	}
	return []precheck.Check{check(hz, precheck.Hazelcast), check(precheck.EngineFile, precheck.Engine)}
}
