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

package selfupgrade

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	stxversion "github.com/LeonYoah/stx/internal/version"
)

func TestCustomReleaseSourceResolvesLatestAndBuildsAssetURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v1.9.0","html_url":"http://example.invalid/v1.9.0"}`))
	}))
	defer server.Close()
	t.Setenv("STX_SELF_UPGRADE_RELEASE_BASE_URL", server.URL)

	s := newTestService(t)
	s.mockMode = false
	got, releaseURL, err := s.resolveLatest(context.Background(), "")
	if err != nil {
		t.Fatalf("resolveLatest returned error: %v", err)
	}
	if got != "1.9.0" {
		t.Fatalf("version=%q", got)
	}
	if releaseURL != "http://example.invalid/v1.9.0" {
		t.Fatalf("release URL=%q", releaseURL)
	}
	assetURL := releaseAssetURL("LeonYoah", "stx", "v1.9.0", "stx-upgrade-v1.9.0-linux-amd64.tar.gz")
	if want := server.URL + "/releases/download/v1.9.0/stx-upgrade-v1.9.0-linux-amd64.tar.gz"; assetURL != want {
		t.Fatalf("asset URL=%q want %q", assetURL, want)
	}
	if strings.Contains(assetURL, "github.com") {
		t.Fatalf("custom source unexpectedly used GitHub URL: %q", assetURL)
	}
}

func TestCustomReleaseSourceCheckUsesStableReleaseMetadata(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"tag_name":"v1.9.0","html_url":%q}`, server.URL+"/releases/tag/v1.9.0")
	}))
	defer server.Close()
	t.Setenv("STX_SELF_UPGRADE_RELEASE_BASE_URL", server.URL)
	s := newTestService(t)
	s.mockMode = false
	result, err := s.Check(context.Background(), CheckRequest{})
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if result.LatestVersion != "1.9.0" || !result.UpdateAvailable {
		t.Fatalf("unexpected check result: %+v", result)
	}
	if result.ReleaseURL != server.URL+"/releases/tag/v1.9.0" {
		t.Fatalf("release URL=%q", result.ReleaseURL)
	}
}

func TestCustomReleaseSourceCheckIgnoresPrereleaseWithoutForce(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"tag_name":"v1.9.0-rc.1","html_url":%q}`, server.URL+"/releases/tag/v1.9.0-rc.1")
	}))
	defer server.Close()
	t.Setenv("STX_SELF_UPGRADE_RELEASE_BASE_URL", server.URL)
	s := newTestService(t)
	s.mockMode = false
	result, err := s.Check(context.Background(), CheckRequest{})
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if result.LatestVersion != stxversion.Current().Version || result.UpdateAvailable {
		t.Fatalf("prerelease was not ignored: %+v", result)
	}
	if result.ReleaseURL != "" || !strings.Contains(result.Message, "pre-release") {
		t.Fatalf("prerelease protection missing: %+v", result)
	}
}

func TestCustomReleaseSourceDownloadsAndVerifiesChecksum(t *testing.T) {
	const asset = "stx-upgrade-v1.9.0-linux-amd64.tar.gz"
	const path = "/releases/download/v1.9.0/" + asset
	const body = "bundle"
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc(path+".sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%x  %s", sha256.Sum256([]byte(body)), asset)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	t.Setenv("STX_SELF_UPGRADE_RELEASE_BASE_URL", server.URL+"/")
	s := newTestService(t)
	s.mockMode = false
	if _, _, err := s.resolveLatest(context.Background(), ""); !errors.Is(err, ErrNetworkUnreachable) {
		t.Fatalf("missing custom release should fail without GitHub fallback: %v", err)
	}
	dest := filepath.Join(t.TempDir(), asset)
	if err := s.downloadWithFallback(context.Background(), "LeonYoah", "stx", "v1.9.0", asset, dest, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != body {
		t.Fatalf("downloaded bundle=%q err=%v", got, err)
	}
}
