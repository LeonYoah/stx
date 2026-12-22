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
	"net/http/httptest"
	"testing"
)

func TestNormalizeAndBuildCallbackURL(t *testing.T) {
	for _, tc := range []struct{ raw, base, callback string }{
		{"", "", ""},
		{"ftp://example.org/a", "", ""},
		{"https://user@example.org", "", ""},
		{"http://host:bad", "", ""},
		{" host:17800/stx/// ", "http://host:17800/stx", "http://host:17800/stx"},
		{"https://[2001:db8::1]:8443/", "https://[2001:db8::1]:8443", "https://[2001:db8::1]:8443"},
		{"https://host/p" + EngineEventsPath + "/10/?x=1#old", "https://host/p" + EngineEventsPath + "/10", "https://host/p"},
		{"https://host" + EngineEventsPath, "https://host" + EngineEventsPath, "https://host"},
		{"host/p/stx" + PreviewCollectPath + "/", "http://host/p/stx" + PreviewCollectPath, "http://host/p/stx"},
		{"host" + EngineEventsPath + "/other", "http://host" + EngineEventsPath + "/other", "http://host" + EngineEventsPath + "/other"},
		{"https://api/v1/sync/preview/collect", "https://api/v1/sync/preview/collect", "https://api/v1/sync/preview/collect"},
	} {
		if got := NormalizeBaseURL(tc.raw); got != tc.base {
			t.Errorf("NormalizeBaseURL(%q)=%q, want %q", tc.raw, got, tc.base)
		}
		if got := NormalizeCallbackBase(tc.raw); got != tc.callback {
			t.Errorf("NormalizeCallbackBase(%q)=%q, want %q", tc.raw, got, tc.callback)
		}
		want := ""
		if tc.callback != "" {
			want = tc.callback + PreviewCollectPath
		}
		if got := BuildCallbackURL(tc.raw, PreviewCollectPath); got != want {
			t.Errorf("BuildCallbackURL(%q)=%q, want %q", tc.raw, got, want)
		}
	}
	if got := BuildCallbackURL("host/stx/", "api/v1/sync/engine-events/3"); got != "http://host/stx/api/v1/sync/engine-events/3" {
		t.Fatal(got)
	}
}

func TestPlatformCallbackPath(t *testing.T) {
	for raw, want := range map[string]bool{
		PreviewCollectPath:                  true,
		"https://host" + PreviewCollectPath: true,
		"host:8443/platform/stx" + PreviewCollectPath + "/?old=1#fragment": true,
		"https://host" + PreviewCollectPath + "/custom":                    false,
		"https://host/collect?p=" + PreviewCollectPath:                     false,
		"https://host" + EngineEventsPath:                                  false,
		"%zz":                                                              false,
	} {
		if got := IsPlatformCallbackPath(raw, PreviewCollectPath); got != want {
			t.Errorf("IsPlatformCallbackPath(%q)=%v", raw, got)
		}
	}
}

func TestHostClassification(t *testing.T) {
	for _, tc := range []struct {
		raw, host         string
		loopback, cluster bool
	}{
		{"", "", true, true},
		{"https://LOCALHOST.:443/stx", "LOCALHOST.", true, false},
		{"127.1.2.3:17800", "127.1.2.3", true, false},
		{"http://0.0.0.0", "0.0.0.0", true, false},
		{"http://[::1]:8080", "::1", true, false},
		{"[::]", "::", true, false},
		{"http://[::ffff:127.0.0.1]", "::ffff:127.0.0.1", true, false},
		{"https://localhost.example", "localhost.example", false, false},
		{"https://api.ns.SVC.:8443", "api.ns.SVC.", false, true},
		{"api.ns.svc.cluster.local/path", "api.ns.svc.cluster.local", false, true},
		{"api.ns.svc.example", "api.ns.svc.example", false, false},
	} {
		if got := Hostname(tc.raw); got != tc.host {
			t.Errorf("Hostname(%q)=%q, want %q", tc.raw, got, tc.host)
		}
		if IsLoopbackHost(tc.host) != tc.loopback || IsLoopbackURL(tc.raw) != tc.loopback || IsClusterInternalURL(tc.raw) != tc.cluster || IsLoopbackOrClusterInternalURL(tc.raw) != (tc.loopback || tc.cluster) {
			t.Errorf("bad classification for %q", tc.raw)
		}
	}
}

func TestSanitizeProxyHeaders(t *testing.T) {
	for _, raw := range []string{"", "host/path", "evil@host", "host:0", "host:65536", "host:", "host:abc", "host?query", "host#fragment", "a,b", "host;id", "host$(id)", "host\r\nX: foo", "h\\ost", "[bad]", "bad%20name", "foo bar", "[::1]:80:90"} {
		if got := SanitizeForwardedHost(raw); got != "" {
			t.Errorf("unsafe host %q became %q", raw, got)
		}
	}
	for _, raw := range []string{"[2001:db8::1]:8443", "stx.local", "10.0.1.5:17800"} {
		if got := SanitizeForwardedHost(" " + raw + " "); got != raw {
			t.Errorf("host %q became %q", raw, got)
		}
	}
	for _, raw := range []string{"/", "", "stx", "//host", "/a//b", "/a/..", "/./stx", "/a/%2e%2e", "/a%2fb", "/stx, /bad", "/stx\\foo", "/b?x", "/b#x", "/a;bad", "/$(id)", "/foo\r\n"} {
		if got := SanitizeForwardedPrefix(raw); got != "" {
			t.Errorf("unsafe prefix %q became %q", raw, got)
		}
	}
	if got := SanitizeForwardedPrefix("/a.b/~team/app_1/stx/"); got != "/a.b/~team/app_1/stx" {
		t.Error(got)
	}
}

func TestRequestBaseURL(t *testing.T) {
	if ExtractRequestBaseURL(nil) != "" || ExtractBrowserBaseURL(nil) != "" {
		t.Fatal("nil request has an origin")
	}
	req := httptest.NewRequest("GET", "https://internal:8443/api", nil)
	if got := ExtractRequestBaseURL(req); got != "https://internal:8443" {
		t.Fatal(got)
	}
	req.Header.Set("X-Original-Host", "public.example")
	req.Header.Set("X-Forwarded-Proto", "invalid")
	req.Header.Set("X-Forwarded-Prefix", "/")
	if got := ExtractRequestBaseURL(req); got != "https://public.example" {
		t.Fatal(got)
	}
	req.Header.Set("X-Forwarded-Host", "gateway:8080, internal")
	req.Header.Set("X-Forwarded-Proto", "http, https")
	req.Header.Set("X-Forwarded-Prefix", "/platform/stx/")
	req.Header.Set("Origin", "https://browser.example")
	if got := ExtractRequestOrigin(req); got != "http://gateway:8080" {
		t.Error(got)
	}
	if got := ExtractRequestBaseURL(req); got != "http://gateway:8080/platform/stx" {
		t.Error(got)
	}
	if got := ExtractBrowserBaseURL(req); got != "https://browser.example/platform/stx" {
		t.Error(got)
	}
	req.Header.Set("Origin", "https://unsafe@host")
	if got := ExtractBrowserBaseURL(req); got != "http://gateway:8080/platform/stx" {
		t.Error(got)
	}
	req.Header.Set("X-Forwarded-Host", "bad;host")
	if got := ExtractRequestBaseURL(req); got != "" {
		t.Error(got)
	}
	req.Header.Del("X-Forwarded-Host")
	req.Header.Add("X-Forwarded-Prefix", "/extra")
	if got := ExtractRequestBaseURL(req); got != "" {
		t.Error(got)
	}
	req.Header.Set("X-Forwarded-Prefix", "/../bad")
	if got := ExtractRequestBaseURL(req); got != "" {
		t.Error(got)
	}
}

func TestResolveCallbackBase(t *testing.T) {
	in := CallbackBaseInput{Override: "cluster/stx/", PersistedOverride: "saved", ExternalURL: "app", EnvExternalURL: "env", PublicURL: "https://public/", RequestBaseURL: "request/edge", AllowRequestFallback: true}
	check := func(want string) {
		t.Helper()
		if got := ResolveCallbackBase(in); got != want {
			t.Fatalf("ResolveCallbackBase(%+v)=%q, want %q", in, got, want)
		}
	}
	check("http://cluster/stx")
	in.Override = ""
	check("http://saved")
	in.PersistedOverride = ""
	check("http://app")
	in.ExternalURL = ""
	check("http://env")
	in.EnvExternalURL = "stx.ns.svc"
	check("https://public")
	in.EnvExternalURL = "localhost:17800"
	check("https://public")
	in.PublicURL = "127.0.0.1"
	check("http://localhost:17800")
	in.EnvExternalURL = ""
	in.PublicURL = ""
	check("http://request/edge")
	in.AllowRequestFallback = false
	check("")
}
