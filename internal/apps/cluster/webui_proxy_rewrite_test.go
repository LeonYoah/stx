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

package cluster

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/gin-gonic/gin"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestRewriteSeaTunnelWebUIContent_rewritesV3RootAPIs(t *testing.T) {
	t.Parallel()

	prefix := "/api/v1/clusters/11/webui"
	html := `<head></head><body><img src="/assets/logo.png"/><script>const eu={timeout:6e3,baseURL:""};tn.get("/overview");fetch("/api/v1/x")</script></body>`
	got := rewriteSeaTunnelWebUIContent(html, "text/html; charset=utf-8", prefix)

	if !strings.Contains(got, `<base href="`+prefix+`/">`) {
		t.Fatalf("expected base href rewrite, got: %s", got)
	}
	if strings.Count(got, prefix+prefix) > 0 {
		t.Fatalf("base/asset paths must not be double-prefixed: %s", got)
	}
	if !strings.Contains(got, `data-stx-webui-prefix-patch="1"`) {
		t.Fatalf("expected fetch/XHR prefix patch script, got: %s", got)
	}
	if !strings.Contains(got, `baseURL:"`+prefix+`"`) {
		t.Fatalf("expected empty axios baseURL rewritten to proxy prefix, got: %s", got)
	}
	if strings.Contains(got, `baseURL:""`) {
		t.Fatalf("empty axios baseURL should not remain: %s", got)
	}
	if !strings.Contains(got, `src="`+prefix+`/assets/logo.png"`) {
		t.Fatalf("expected asset src rewrite, got: %s", got)
	}
}

func TestRewriteSeaTunnelWebUIContent_rewritesLegacyAPIBase(t *testing.T) {
	t.Parallel()

	prefix := "/api/v1/clusters/11/webui"
	js := `axios.defaults.baseURL="/api";fetch("/api/jobs");href="/assets/a.js"`
	got := rewriteSeaTunnelWebUIContent(js, "application/javascript", prefix)
	if !strings.Contains(got, `axios.defaults.baseURL="`+prefix+`/api"`) {
		t.Fatalf("expected legacy /api baseURL rewrite, got: %s", got)
	}
	if !strings.Contains(got, `fetch('`+prefix+`/api/jobs')`) && !strings.Contains(got, `fetch("`+prefix+`/api/jobs")`) {
		t.Fatalf("expected fetch /api rewrite, got: %s", got)
	}
	if !strings.Contains(got, `href="`+prefix+`/assets/a.js"`) {
		t.Fatalf("expected asset href rewrite, got: %s", got)
	}
}

func TestRewriteSeaTunnelWebUIContent_rewritesVitePreloadAndVueHistory(t *testing.T) {
	t.Parallel()

	prefix := "/api/v1/clusters/11/webui"
	js := `aE=function(e){return"/"+e},Mu={};const Jh=oE({history:Aw("/"),routes:lE});const eu={timeout:6e3,baseURL:""};`
	got := rewriteSeaTunnelWebUIContent(js, "application/javascript", prefix)

	if !strings.Contains(got, `aE=function(e){return"`+prefix+`/"+e}`) {
		t.Fatalf("expected Vite assetsURL helper rewrite, got: %s", got)
	}
	if strings.Contains(got, `aE=function(e){return"/"+e}`) {
		t.Fatalf("root Vite assetsURL helper should not remain: %s", got)
	}
	if !strings.Contains(got, `history:Aw("`+prefix+`/")`) {
		t.Fatalf("expected Vue history base rewrite, got: %s", got)
	}
	if strings.Contains(got, `history:Aw("/")`) {
		t.Fatalf("root Vue history base should not remain: %s", got)
	}
	if !strings.Contains(got, `baseURL:"`+prefix+`"`) {
		t.Fatalf("expected empty axios baseURL rewrite, got: %s", got)
	}
}

func TestRewriteSeaTunnelWebUIContent_rewritesViteImportedAssetLiteral(t *testing.T) {
	t.Parallel()

	prefix := "/api/v1/clusters/11/webui"
	js := `const Go="/assets/logo-DnrCYlPZ.png";z("img",{src:Go,class:"h-12"});const other='/assets/chunk.js';`
	got := rewriteSeaTunnelWebUIContent(js, "application/javascript", prefix)

	wantLogo := `"` + prefix + `/assets/logo-DnrCYlPZ.png"`
	if !strings.Contains(got, wantLogo) {
		t.Fatalf("expected imported logo path under proxy prefix, want substring %s, got: %s", wantLogo, got)
	}
	if strings.Contains(got, `"/assets/logo-DnrCYlPZ.png"`) {
		t.Fatalf("root-absolute logo literal must not remain: %s", got)
	}
	wantChunk := `'` + prefix + `/assets/chunk.js'`
	if !strings.Contains(got, wantChunk) {
		t.Fatalf("expected single-quoted asset literal rewrite, got: %s", got)
	}
	if strings.Count(got, prefix+prefix) > 0 {
		t.Fatalf("asset paths must not be double-prefixed: %s", got)
	}
}

func TestRewriteSeaTunnelWebUIContent_doesNotBroadenNonAssetRoots(t *testing.T) {
	t.Parallel()

	prefix := "/api/v1/clusters/11/webui"
	js := strings.Join([]string{
		`const logo="/assets/logo-DnrCYlPZ.png";`,
		`const login="/api/v1/auth/login";`,
		`const clusters="/api/v1/clusters/11/nodes";`,
		`const page="/clusters/11?tab=runtime";`,
		`const cdn="https://cdn.example/assets/logo.png";`,
	}, "")
	got := rewriteSeaTunnelWebUIContent(js, "application/javascript", prefix)

	if !strings.Contains(got, `"`+prefix+`/assets/logo-DnrCYlPZ.png"`) {
		t.Fatalf("expected /assets logo rewrite, got: %s", got)
	}
	for _, keep := range []string{
		`"/api/v1/auth/login"`,
		`"/api/v1/clusters/11/nodes"`,
		`"/clusters/11?tab=runtime"`,
		`"https://cdn.example/assets/logo.png"`,
	} {
		if !strings.Contains(got, keep) {
			t.Fatalf("non-asset root must stay unchanged (%s), got: %s", keep, got)
		}
	}
	if strings.Contains(got, `"`+prefix+`/api/v1/auth/login"`) {
		t.Fatalf("must not prefix STX API paths with webui prefix, got: %s", got)
	}
	if strings.Contains(got, `"`+prefix+`/clusters/11`) {
		t.Fatalf("must not prefix STX page routes with webui prefix, got: %s", got)
	}
}

func TestProxyK8sWebUI_RewritesAssetsAndPrefix(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<head></head><body><script type="module" src="/assets/index-CHQzneZq.js"></script></body>`))
		case "/assets/index-CHQzneZq.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`const Go="/assets/logo.png";const eu={timeout:6000,baseURL:""};`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	svc := NewService(repo, nil, nil)
	svc.k8sManager = k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: upstream.URL, Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return fake.NewSimpleClientset(), nil
		},
	)

	clusterObj := &Cluster{
		Name:           "k8s-webui",
		ClusterCode:    "k8swebui",
		DeploymentMode: DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":           1,
				"namespace":         "seatunnel",
				"access_mode":       "external",
				"external_base_url": upstream.URL,
				"master_http_port":  8080,
			},
		},
	}
	if err := repo.Create(context.Background(), clusterObj); err != nil {
		t.Fatalf("create cluster: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewHandler(svc, nil)
	router.Any("/api/v1/clusters/:id/webui", handler.ProxyWebUI)
	router.Any("/api/v1/clusters/:id/webui/*proxyPath", handler.ProxyWebUI)

	prefix := "/api/v1/clusters/" + strconv.FormatUint(uint64(clusterObj.ID), 10) + "/webui"
	proxyServer := httptest.NewServer(router)
	defer proxyServer.Close()

	htmlReq, err := http.NewRequest(http.MethodGet, proxyServer.URL+prefix+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	htmlReq.Header.Set("Accept-Encoding", "gzip")
	htmlReq.Header.Set("X-Forwarded-Prefix", "/platform/data/stx/")
	mounted := "/platform/data/stx" + prefix
	htmlResp, err := http.DefaultClient.Do(htmlReq)
	if err != nil {
		t.Fatalf("request k8s webui index: %v", err)
	}
	defer htmlResp.Body.Close()
	htmlBytes, err := io.ReadAll(htmlResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	htmlBody := string(htmlBytes)
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for k8s webui index, got %d: %s", htmlResp.StatusCode, htmlBody)
	}
	if !strings.Contains(htmlBody, `src="`+mounted+`/assets/index-CHQzneZq.js"`) {
		t.Fatalf("expected asset script src rewritten to prefix, got: %s", htmlBody)
	}
	if !strings.Contains(htmlBody, `<base href="`+mounted+`/">`) || !strings.Contains(htmlBody, `var p="`+mounted+`"`) {
		t.Fatalf("expected base href and prefix patch injected, got: %s", htmlBody)
	}

	jsResp, err := http.Get(proxyServer.URL + prefix + "/assets/index-CHQzneZq.js")
	if err != nil {
		t.Fatalf("request k8s webui js asset: %v", err)
	}
	defer jsResp.Body.Close()
	jsBytes, err := io.ReadAll(jsResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	jsBody := string(jsBytes)
	if jsResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for k8s webui js asset, got %d: %s", jsResp.StatusCode, jsBody)
	}
	if !strings.Contains(jsBody, `"`+prefix+`/assets/logo.png"`) || !strings.Contains(jsBody, `baseURL:"`+prefix+`"`) {
		t.Fatalf("expected js asset literal and baseURL rewritten, got: %s", jsBody)
	}
}

func TestWebUIProxyPrefix(t *testing.T) {
	const route = "/api/v1/clusters/7/webui"
	for _, values := range [][]string{nil, {"/"}, {"//host"}, {"/a//b"}, {"/../stx"}, {"/a/./b"}, {"/a%2fb"}, {`/a"><script>`}, {"/one", "/two"}, {"/a,b"}, {"relative"}, {`/a\b`}} {
		if got := webUIProxyPrefix(http.Header{"X-Forwarded-Prefix": values}, 7); got != route {
			t.Errorf("%q: got %q", values, got)
		}
	}
	for _, prefix := range []string{"/stx", "/platform/data/stx", "/apps/console-1.2"} {
		if got := webUIProxyPrefix(http.Header{"X-Forwarded-Prefix": {prefix}}, 7); got != prefix+route {
			t.Errorf("%q: got %q", prefix, got)
		}
	}
}
