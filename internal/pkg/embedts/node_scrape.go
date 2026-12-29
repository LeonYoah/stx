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

package embedts

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type MetricsEndpoint struct {
	Kind string
	Port int
	Path string
}

var (
	scrapeSecretKey    = regexp.MustCompile(`(?i)^((access[_-]?)?token|hooks?|password|secret|api[_-]?key|user(name)?|account)$`)
	scrapeTokenSegment = regexp.MustCompile(`^[a-zA-Z0-9_-]{20,}$`)
)

func inspectScrapePath(raw string) (string, bool) {
	path, _, _ := strings.Cut(raw, "#")
	path, _, hasQuery := strings.Cut(path, "?")
	decoded := path
	for depth := 0; strings.Contains(decoded, "%"); depth++ {
		if depth >= 2 {
			return "/***", true
		}
		next, err := url.PathUnescape(decoded)
		if err != nil {
			return "/***", true
		}
		decoded = next
	}
	if strings.ContainsAny(decoded, "?#@\\") {
		return "/***", true
	}
	parts := strings.Split(decoded, "/")
	masked, hideNext := false, false
	for i, part := range parts {
		if part == "" {
			continue
		}
		key, _, assignment := strings.Cut(part, "=")
		sensitive := scrapeSecretKey.MatchString(key)
		if hideNext || (sensitive && assignment) || (scrapeTokenSegment.MatchString(part) && strings.ContainsAny(part, "0123456789")) {
			if decoded != path {
				return "/***", true
			}
			parts[i] = "***"
			masked = true
		}
		hideNext = sensitive && !assignment
	}
	if masked {
		return strings.Join(parts, "/"), true
	}
	return path, hasQuery
}

func (e MetricsEndpoint) RequiresSinglePort() bool {
	_, restricted := inspectScrapePath(e.Path)
	return restricted
}

func (e MetricsEndpoint) DiagnosticPath() string {
	path, _ := inspectScrapePath(e.Path)
	return path
}

func (e MetricsEndpoint) URL(host string) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(e.Port)) + e.Path
}

type NodeRoute struct {
	ClusterID    uint
	NodeID       uint
	Instance     string
	Host         string
	Version      string
	VerifyEngine bool
	Primary      MetricsEndpoint
	Alternate    MetricsEndpoint
}

func (r NodeRoute) Key() string {
	return fmt.Sprintf("node:%d|%s", r.ClusterID, r.Instance)
}

func (r NodeRoute) Target() ScrapeTarget {
	return ScrapeTarget{URL: r.Primary.URL(r.Host), Route: r}
}

func (t ScrapeTarget) key() string {
	if t.Route.Instance != "" {
		return t.Route.Key()
	}
	return t.URL
}

func (t ScrapeTarget) State() (TargetState, bool) {
	instanceMu.RLock()
	defer instanceMu.RUnlock()
	if current == nil || current.scraper == nil {
		return TargetState{}, false
	}
	return current.scraper.stateFor(t)
}

func (s *scraper) stateFor(t ScrapeTarget) (TargetState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := t.key()
	state := s.states[key]
	if state == nil || state.LastScrapeAt.IsZero() || s.targets[key].Route != t.Route {
		return TargetState{}, false
	}
	return state.clone(), true
}

func (state TargetState) clone() TargetState {
	state.Labels = cloneLabels(state.Labels)
	state.Failures = append([]ScrapeFailure(nil), state.Failures...)
	if state.SwitchedFrom != nil {
		previous := *state.SwitchedFrom
		state.SwitchedFrom = &previous
	}
	return state
}

type ScrapeFailure struct {
	Kind       string `json:"kind"`
	URL        string `json:"url"`
	Code       string `json:"code"`
	StatusCode int    `json:"status_code,omitempty"`
}

func ScrapeDisplayURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	path, _ := inspectScrapePath(u.EscapedPath())
	return u.Scheme + "://" + u.Host + path
}

func (r scrapeResult) failure() ScrapeFailure {
	return ScrapeFailure{Kind: r.kind, URL: ScrapeDisplayURL(r.url), Code: r.code, StatusCode: r.statusCode}
}

func (r scrapeResult) canRetry() bool {
	return r.code == "connection" || r.code == "timeout" || (r.code == "http" && (r.statusCode == 404 || r.statusCode == 410))
}

func (r scrapeResult) message() string {
	switch r.code {
	case "http":
		return fmt.Sprintf("http status %d", r.statusCode)
	case "timeout":
		return "request timed out"
	case "connection":
		return "connection failed"
	case "invalid_url":
		return "invalid metrics address"
	case "invalid_metrics":
		return "invalid or empty metrics"
	case "sample_limit":
		return errSampleLimitMsg
	case "cancelled":
		return "request cancelled"
	default:
		return "metrics write failed"
	}
}
