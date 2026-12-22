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
package controlplaneurl

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	EngineEventsPath   = "/api/v1/sync/engine-events"
	PreviewCollectPath = "/api/v1/sync/preview/collect"
)

func parseHTTPURL(raw string) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || SanitizeForwardedHost(u.Host) == "" {
		return nil
	}
	return u
}

func NormalizeBaseURL(raw string) string {
	return normalizeBase(raw, false)
}

func NormalizeCallbackBase(raw string) string {
	return normalizeBase(raw, true)
}

func normalizeBase(raw string, stripCallback bool) string {
	u := parseHTTPURL(raw)
	if u == nil {
		return ""
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if stripCallback {
		if pos := strings.LastIndexByte(path, '/'); pos >= 0 && strings.HasSuffix(path[:pos], EngineEventsPath) {
			if _, err := strconv.ParseUint(path[pos+1:], 10, 64); err == nil {
				path = path[:pos]
			}
		}
		for _, suffix := range []string{EngineEventsPath, PreviewCollectPath} {
			if prefix, ok := strings.CutSuffix(path, suffix); ok {
				path = strings.TrimRight(prefix, "/")
				break
			}
		}
	}
	return u.Scheme + "://" + u.Host + path
}

func Hostname(raw string) string {
	if u := parseHTTPURL(raw); u != nil {
		return u.Hostname()
	}
	return ""
}

func IsLoopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]")), ".")
	if host == "" || host == "localhost" || strings.HasPrefix(host, "127.") {
		return true
	}
	ip := net.ParseIP(host)
	return ip.IsLoopback() || ip.IsUnspecified()
}

func IsLoopbackURL(raw string) bool {
	return IsLoopbackHost(Hostname(raw))
}

func IsClusterInternalURL(raw string) bool {
	host := strings.TrimSuffix(strings.ToLower(Hostname(raw)), ".")
	return host == "" || strings.HasSuffix(host, ".svc.cluster.local") || strings.HasSuffix(host, ".svc")
}

func IsLoopbackOrClusterInternalURL(raw string) bool {
	return IsLoopbackURL(raw) || IsClusterInternalURL(raw)
}

func BuildCallbackURL(base, apiPath string) string {
	base = NormalizeCallbackBase(base)
	if base == "" {
		return ""
	}
	return base + "/" + strings.TrimLeft(apiPath, "/")
}

func IsPlatformCallbackPath(rawURL, apiPath string) bool {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "/") && !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	path := strings.Trim(apiPath, "/")
	return err == nil && path != "" && strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/"+path)
}

type CallbackBaseInput struct {
	Override             string
	PersistedOverride    string
	ExternalURL          string
	EnvExternalURL       string
	PublicURL            string
	RequestBaseURL       string
	AllowRequestFallback bool
}

func ResolveCallbackBase(input CallbackBaseInput) string {
	for _, raw := range []string{input.Override, input.PersistedOverride} {
		if base := NormalizeCallbackBase(raw); base != "" {
			return base
		}
	}
	external := NormalizeCallbackBase(input.ExternalURL)
	if external == "" {
		external = NormalizeCallbackBase(input.EnvExternalURL)
	}
	if public := NormalizeCallbackBase(input.PublicURL); public != "" && !IsLoopbackOrClusterInternalURL(public) && IsLoopbackOrClusterInternalURL(external) {
		return public
	}
	if external != "" {
		return external
	}
	if input.AllowRequestFallback {
		return NormalizeCallbackBase(input.RequestBaseURL)
	}
	return ""
}
