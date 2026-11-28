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
	"net"
	"net/http"
	"strings"
	"time"
)

type Transport struct {
	manager         *ClientManager
	hostID          uint
	namespace       string
	accessMode      AccessMode
	externalBaseURL string
}

func NewTransport(manager *ClientManager, hostID uint, namespace string, accessMode AccessMode, externalBaseURL string) *Transport {
	if accessMode == "" {
		accessMode = AccessModeInCluster
	}
	if namespace == "" {
		namespace = "default"
	}
	return &Transport{
		manager:         manager,
		hostID:          hostID,
		namespace:       namespace,
		accessMode:      accessMode,
		externalBaseURL: strings.TrimRight(strings.TrimSpace(externalBaseURL), "/"),
	}
}

func (t *Transport) AccessMode() AccessMode {
	return t.accessMode
}

func (t *Transport) ServiceBaseURL(_ context.Context, serviceName string, port int) (string, error) {
	switch t.accessMode {
	case AccessModeInCluster:
		return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", serviceName, t.namespace, port), nil
	case AccessModeExternal:
		if t.externalBaseURL == "" {
			return "", fmt.Errorf("k8s: external_base_url is required for external access mode")
		}
		return t.externalBaseURL, nil
	default:
		return "", fmt.Errorf("k8s: unsupported access mode %q", t.accessMode)
	}
}

func (t *Transport) PodBaseURL(_ context.Context, _ string, podIP string, port int) (string, error) {
	switch t.accessMode {
	case AccessModeInCluster:
		if podIP == "" {
			return "", fmt.Errorf("k8s: pod ip is required for in_cluster pod access")
		}
		return fmt.Sprintf("http://%s:%d", podIP, port), nil
	case AccessModeExternal:
		if t.externalBaseURL == "" {
			return "", fmt.Errorf("k8s: external_base_url is required for external access mode")
		}
		return t.externalBaseURL, nil
	default:
		return "", fmt.Errorf("k8s: unsupported access mode %q", t.accessMode)
	}
}

var sharedDirectTransport = newSharedDirectTransport()

func newSharedDirectTransport() *http.Transport {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	base.IdleConnTimeout = 90 * time.Second
	base.MaxIdleConnsPerHost = 16
	return base
}

func (t *Transport) PodEndpoint(ctx context.Context, podName, podIP string, port int) (string, http.RoundTripper, error) {
	switch t.accessMode {
	case AccessModeInCluster:
		if strings.TrimSpace(podIP) == "" {
			return "", nil, fmt.Errorf("k8s: pod ip is required for in_cluster pod access")
		}
		if port <= 0 || port > 65535 {
			return "", nil, fmt.Errorf("k8s: invalid pod port %d", port)
		}
		return fmt.Sprintf("http://%s:%d", strings.TrimSpace(podIP), port), sharedDirectTransport, nil
	case AccessModeExternal:
		if t.manager == nil {
			return "", nil, fmt.Errorf("k8s: client manager is required for external pod proxy")
		}
		return t.manager.PodProxyEndpoint(ctx, t.hostID, t.namespace, podName, port)
	default:
		return "", nil, fmt.Errorf("k8s: unsupported access mode %q", t.accessMode)
	}
}

func (t *Transport) RoundTripper(_ context.Context) (http.RoundTripper, error) {
	return sharedDirectTransport, nil
}

func (t *Transport) HTTPClient(ctx context.Context, timeout time.Duration) (*http.Client, error) {
	rt, err := t.RoundTripper(ctx)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{Transport: rt, Timeout: timeout}, nil
}
