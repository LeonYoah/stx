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
	"os"
	"strings"

	"k8s.io/client-go/rest"
)

type LocalRuntime struct {
	InPod            bool
	Namespace        string
	ServiceAccount   string
	APIURL           string
	TargetNamespaces []string
	AutoRegister     bool
}

const serviceAccountNamespacePath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

var inClusterConfigFn = rest.InClusterConfig

func DetectLocalRuntime() LocalRuntime {
	runtime := LocalRuntime{
		Namespace:      strings.TrimSpace(os.Getenv("STX_POD_NAMESPACE")),
		ServiceAccount: strings.TrimSpace(os.Getenv("STX_SERVICE_ACCOUNT")),
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		if cfg, err := inClusterConfigFn(); err == nil && cfg != nil {
			runtime.InPod = true
			runtime.APIURL = strings.TrimRight(strings.TrimSpace(cfg.Host), "/")
		}
	}
	if runtime.Namespace == "" {
		if data, err := os.ReadFile(serviceAccountNamespacePath); err == nil {
			runtime.Namespace = strings.TrimSpace(string(data))
		}
	}
	runtime.TargetNamespaces = parseTargetNamespaces(os.Getenv("STX_K8S_TARGET_NAMESPACES"), runtime.Namespace)
	switch strings.ToLower(strings.TrimSpace(os.Getenv("STX_K8S_LOCAL_AUTO_REGISTER"))) {
	case "true", "1":
		runtime.AutoRegister = true
	}
	return runtime
}

func parseTargetNamespaces(raw string, fallback string) []string {
	seen := map[string]struct{}{}
	namespaces := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		ns := strings.TrimSpace(part)
		if ns == "" {
			continue
		}
		if _, ok := seen[ns]; ok {
			continue
		}
		seen[ns] = struct{}{}
		namespaces = append(namespaces, ns)
	}
	if len(namespaces) == 0 && fallback != "" {
		namespaces = append(namespaces, fallback)
	}
	return namespaces
}
