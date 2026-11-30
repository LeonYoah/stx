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
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"k8s.io/client-go/rest"
)

const maxPodProxyResponseBytes int64 = 16 * 1024 * 1024

func PodProxyBaseURL(apiServerURL, namespace, podName string, port int) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(apiServerURL), "/")
	if base == "" {
		return "", fmt.Errorf("k8s: api server url is empty")
	}
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	pod := strings.TrimSpace(podName)
	if pod == "" {
		return "", fmt.Errorf("k8s: pod name is required for pod proxy")
	}
	if port <= 0 || port > 65535 {
		return "", fmt.Errorf("k8s: invalid pod port %d for pod proxy", port)
	}
	return fmt.Sprintf("%s/api/v1/namespaces/%s/pods/http:%s:%d/proxy",
		base,
		url.PathEscape(ns),
		url.PathEscape(pod),
		port,
	), nil
}

func (m *ClientManager) APIServerTransport(ctx context.Context, hostID uint) (http.RoundTripper, error) {
	if m == nil {
		return nil, fmt.Errorf("k8s: client manager is unavailable")
	}
	entry, err := m.entry(ctx, hostID)
	if err != nil {
		return nil, err
	}
	entry.transportMu.Lock()
	defer entry.transportMu.Unlock()
	if entry.httpTransport != nil {
		return entry.httpTransport, nil
	}
	cfg := rest.CopyConfig(entry.restConfig)
	cfg.Timeout = 0
	var rt http.RoundTripper
	if m.transportFactory != nil {
		rt, err = m.transportFactory(cfg)
	} else {
		rt, err = rest.TransportFor(cfg)
	}
	if err != nil {
		return nil, fmt.Errorf("k8s: build apiserver transport failed: %w", err)
	}
	entry.httpTransport = rt
	return rt, nil
}

func (m *ClientManager) PodProxyEndpoint(ctx context.Context, hostID uint, namespace, podName string, port int) (string, http.RoundTripper, error) {
	if m == nil {
		return "", nil, fmt.Errorf("k8s: client manager is unavailable")
	}
	restCfg, err := m.RESTConfig(ctx, hostID)
	if err != nil {
		return "", nil, err
	}
	baseURL, err := PodProxyBaseURL(restCfg.Host, namespace, podName, port)
	if err != nil {
		return "", nil, err
	}
	rt, err := m.APIServerTransport(ctx, hostID)
	if err != nil {
		return "", nil, err
	}
	return baseURL, rt, nil
}

func (m *ClientManager) NewPodProxyHTTPClient(ctx context.Context, hostID uint, namespace, podName string, port int, timeout time.Duration) (string, *http.Client, error) {
	baseURL, rt, err := m.PodProxyEndpoint(ctx, hostID, namespace, podName, port)
	if err != nil {
		return "", nil, err
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return baseURL, &http.Client{Transport: rt, Timeout: timeout}, nil
}

func (m *ClientManager) ProxyPodHTTP(ctx context.Context, hostID uint, namespace, podName string, port int, reqPath, method string, body io.Reader) (int, []byte, error) {
	baseURL, client, err := m.NewPodProxyHTTPClient(ctx, hostID, namespace, podName, port, 15*time.Second)
	if err != nil {
		return 0, nil, err
	}
	if strings.TrimSpace(method) == "" {
		method = http.MethodGet
	}
	normalizedPath := strings.TrimSpace(reqPath)
	if normalizedPath == "" {
		normalizedPath = "/"
	} else if !strings.HasPrefix(normalizedPath, "/") {
		normalizedPath = "/" + normalizedPath
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+normalizedPath, body)
	if err != nil {
		return 0, nil, fmt.Errorf("k8s: build pod proxy request failed: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("k8s: pod proxy request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPodProxyResponseBytes))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("k8s: read pod proxy response failed: %w", err)
	}
	return resp.StatusCode, data, nil
}
