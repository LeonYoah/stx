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
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var hostPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*\.?$`)
var segmentPattern = regexp.MustCompile(`^[a-zA-Z0-9._~-]+$`)

func SanitizeForwardedHost(raw string) string {
	host := strings.Trim(raw, " \t")
	if host == "" || strings.ContainsAny(host, "\r\n%") {
		return ""
	}
	u, err := url.Parse("http://" + host)
	if err != nil || u.Host != host || strings.HasSuffix(host, ":") {
		return ""
	}
	if !strings.HasPrefix(host, "[") && !hostPattern.MatchString(u.Hostname()) {
		return ""
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return ""
		}
	}
	return host
}

func SanitizeForwardedPrefix(raw string) string {
	prefix := strings.TrimSuffix(raw, "/")
	if !strings.HasPrefix(prefix, "/") {
		return ""
	}
	for segment := range strings.SplitSeq(prefix[1:], "/") {
		if segment == "." || segment == ".." || !segmentPattern.MatchString(segment) {
			return ""
		}
	}
	return prefix
}

func ExtractRequestOrigin(req *http.Request) string {
	if req == nil {
		return ""
	}
	raw := req.Host
	if forwarded := req.Header.Get("X-Forwarded-Host"); forwarded != "" {
		raw, _, _ = strings.Cut(forwarded, ",")
	} else if original := req.Header.Get("X-Original-Host"); original != "" {
		raw = original
	}
	host := SanitizeForwardedHost(raw)
	if host == "" {
		return ""
	}
	proto, _, _ := strings.Cut(req.Header.Get("X-Forwarded-Proto"), ",")
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto != "http" && proto != "https" {
		proto = "http"
		if req.TLS != nil {
			proto = "https"
		}
	}
	return proto + "://" + host
}

func withRequestPrefix(req *http.Request, origin string) string {
	if origin == "" || len(req.Header.Values("X-Forwarded-Prefix")) > 1 {
		return ""
	}
	raw := strings.Trim(req.Header.Get("X-Forwarded-Prefix"), " \t")
	if raw == "" || raw == "/" {
		return origin
	}
	prefix := SanitizeForwardedPrefix(raw)
	if prefix == "" {
		return ""
	}
	return origin + prefix
}

func ExtractRequestBaseURL(req *http.Request) string {
	return withRequestPrefix(req, ExtractRequestOrigin(req))
}

func ExtractBrowserBaseURL(req *http.Request) string {
	if req != nil {
		origin := strings.TrimSpace(req.Header.Get("Origin"))
		if u := parseHTTPURL(origin); u != nil && origin == u.Scheme+"://"+u.Host {
			return withRequestPrefix(req, origin)
		}
	}
	return ExtractRequestBaseURL(req)
}
