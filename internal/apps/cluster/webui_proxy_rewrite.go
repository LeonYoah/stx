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
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var mountSegment = regexp.MustCompile(`^[a-zA-Z0-9._~-]+$`)

func webUIProxyPrefix(header http.Header, clusterID uint64) string {
	route := "/api/v1/clusters/" + strconv.FormatUint(clusterID, 10) + "/webui"
	values := header.Values("X-Forwarded-Prefix")
	if len(values) != 1 || !strings.HasPrefix(values[0], "/") {
		return route
	}
	prefix := strings.TrimSuffix(values[0], "/")
	for _, segment := range strings.Split(strings.TrimPrefix(prefix, "/"), "/") {
		if segment == "." || segment == ".." || !mountSegment.MatchString(segment) {
			return route
		}
	}
	return prefix + route
}

var vueHistoryBaseRe = regexp.MustCompile(`history:([A-Za-z_$][\w$]*)\("/"\)`)

var vueHistoryBaseSingleRe = regexp.MustCompile(`history:([A-Za-z_$][\w$]*)\('/'\)`)

func seaTunnelWebUIModifyResponse(prefix string) func(*http.Response) error {
	return func(resp *http.Response) error {
		contentType := strings.ToLower(resp.Header.Get("Content-Type"))
		shouldRewrite := strings.Contains(contentType, "text/html") ||
			strings.Contains(contentType, "javascript")
		if !shouldRewrite {
			return nil
		}
		if strings.TrimSpace(resp.Header.Get("Content-Encoding")) != "" {
			return nil
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()

		content := rewriteSeaTunnelWebUIContent(string(body), contentType, prefix)

		resp.Header.Add("Vary", "X-Forwarded-Prefix")
		resp.Header.Del("ETag")
		resp.Header.Del("Last-Modified")
		resp.Body = io.NopCloser(strings.NewReader(content))
		resp.ContentLength = int64(len(content))
		resp.Header.Set("Content-Length", strconv.Itoa(len(content)))
		return nil
	}
}

func rewriteSeaTunnelWebUIContent(content, contentType, prefix string) string {
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	if prefix == "" || content == "" {
		return content
	}
	contentType = strings.ToLower(contentType)

	content = rewriteRootAbsoluteAttr(content, "href", prefix)
	content = rewriteRootAbsoluteAttr(content, "src", prefix)
	content = rewriteRootAbsoluteAttr(content, "action", prefix)
	content = strings.ReplaceAll(content, "url(/", "url("+prefix+"/")
	content = strings.ReplaceAll(content, "fetch('/api/", "fetch('"+prefix+"/api/")
	content = strings.ReplaceAll(content, "fetch(\"/api/", "fetch(\""+prefix+"/api/")
	content = strings.ReplaceAll(content, "baseURL:\"/api\"", "baseURL:\""+prefix+"/api\"")
	content = strings.ReplaceAll(content, "baseURL: '/api'", "baseURL: '"+prefix+"/api'")
	content = strings.ReplaceAll(content, "baseURL:'/api'", "baseURL:'"+prefix+"/api'")
	content = strings.ReplaceAll(content, "axios.defaults.baseURL=\"/api\"", "axios.defaults.baseURL=\""+prefix+"/api\"")
	content = strings.ReplaceAll(content, "baseURL:\"\"", "baseURL:\""+prefix+"\"")
	content = strings.ReplaceAll(content, "baseURL:''", "baseURL:'"+prefix+"'")

	content = rewriteQuotedRootStaticPaths(content, prefix)

	for _, arg := range []string{"e", "t", "n", "r"} {
		from := `=function(` + arg + `){return"/"+` + arg + `}`
		to := `=function(` + arg + `){return"` + prefix + `/"+` + arg + `}`
		content = strings.ReplaceAll(content, from, to)
	}

	content = vueHistoryBaseRe.ReplaceAllString(content, `history:$1("`+prefix+`/")`)
	content = vueHistoryBaseSingleRe.ReplaceAllString(content, `history:$1('`+prefix+`/')`)

	if strings.Contains(contentType, "text/html") {
		headInject := ""
		if !strings.Contains(content, "data-stx-webui-prefix-patch") {
			headInject += seaTunnelWebUIPrefixPatchScript(prefix)
		}
		if !strings.Contains(strings.ToLower(content), "<base ") {
			headInject += `<base href="` + prefix + `/">`
		}
		if headInject != "" {
			content = strings.Replace(content, "<head>", "<head>"+headInject, 1)
		}
	}

	return content
}

func rewriteQuotedRootStaticPaths(content, prefix string) string {
	if content == "" || prefix == "" {
		return content
	}
	roots := []string{"/assets/", "/favicon.ico"}
	for _, root := range roots {
		for _, q := range []string{`"`, `'`} {
			from := q + root
			already := q + prefix + root
			if !strings.Contains(content, from) {
				continue
			}
			var b strings.Builder
			b.Grow(len(content) + len(prefix)*4)
			remaining := content
			for {
				idx := strings.Index(remaining, from)
				if idx < 0 {
					b.WriteString(remaining)
					break
				}
				b.WriteString(remaining[:idx])
				if strings.HasPrefix(remaining[idx:], already) {
					b.WriteString(already)
					remaining = remaining[idx+len(already):]
					continue
				}
				b.WriteString(q + prefix + root)
				remaining = remaining[idx+len(from):]
			}
			content = b.String()
		}
	}
	return content
}

func rewriteRootAbsoluteAttr(content, attr, prefix string) string {
	needle := attr + "=\"/"
	already := attr + "=\"" + prefix + "/"
	if !strings.Contains(content, needle) {
		return content
	}
	var b strings.Builder
	b.Grow(len(content) + len(prefix)*4)
	remaining := content
	for {
		idx := strings.Index(remaining, needle)
		if idx < 0 {
			b.WriteString(remaining)
			break
		}
		b.WriteString(remaining[:idx])
		if strings.HasPrefix(remaining[idx:], already) {
			b.WriteString(already)
			remaining = remaining[idx+len(already):]
			continue
		}
		b.WriteString(attr + "=\"" + prefix + "/")
		remaining = remaining[idx+len(needle):]
	}
	return b.String()
}

func seaTunnelWebUIPrefixPatchScript(prefix string) string {
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	prefixJS := fmt.Sprintf("%q", prefix)
	return `<script data-stx-webui-prefix-patch="1">(function(){var p=` + prefixJS + `;if(!p)return;function fix(u){if(typeof u!=="string"||!u)return u;try{if(/^https?:\/\//i.test(u)||u.indexOf("//")===0){var a=document.createElement("a");a.href=u;if(a.origin===location.origin&&a.pathname!==p&&a.pathname.indexOf(p+"/")!==0){return p+a.pathname+a.search+a.hash;}return u;}}catch(e){return u;}if(u===p||u.indexOf(p+"/")===0)return u;if(u.charAt(0)==="/")return p+u;return u;}try{var of=window.fetch;if(typeof of==="function"){window.fetch=function(input,init){if(typeof input==="string"){input=fix(input);}else if(input&&typeof Request!=="undefined"&&input instanceof Request){try{input=new Request(fix(input.url),input);}catch(e){}}return of.call(this,input,init);};}var xo=XMLHttpRequest.prototype.open;XMLHttpRequest.prototype.open=function(method,url){if(typeof url==="string"){arguments[1]=fix(url);}return xo.apply(this,arguments);};}catch(e){}})();</script>`
}
