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

package installer

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
)

func makeTestJarBytes(t *testing.T, marker string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	if _, err := w.Write([]byte("Manifest-Version: 1.0\r\nX-Marker: " + marker + "\r\n")); err != nil {
		t.Fatalf("write zip entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestEnsureSTXJavaProxySupportAssetsDownloadsFromAssetBase(t *testing.T) {
	home := t.TempDir()
	t.Setenv(stxJavaProxyHomeEnvVar, home)
	previewBytes := makeTestJarBytes(t, "preview-sink")
	var requested []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.RequestURI())
		switch r.URL.Path {
		case "/" + seatunnelmeta.STXJavaProxyScriptFileName:
			_, _ = w.Write([]byte("#!/bin/sh\necho proxy\n"))
		case "/stx-java-proxy-v2.jar":
			_, _ = w.Write([]byte("jar-v2-bytes"))
		case "/" + seatunnelmeta.PreviewSinkDefaultJarName:
			_, _ = w.Write(previewBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	if err := EnsureSTXJavaProxySupportAssets(context.Background(), t.TempDir(), "2.3.13", server.URL); err != nil {
		t.Fatalf("EnsureSTXJavaProxySupportAssets: %v", err)
	}

	script := filepath.Join(home, "scripts", seatunnelmeta.STXJavaProxyScriptFileName)
	jar := filepath.Join(home, "lib", seatunnelmeta.STXJavaProxyJarFileName("2.3.13"))
	previewJar := filepath.Join(home, "lib", seatunnelmeta.PreviewSinkDefaultJarName)
	if got, err := os.ReadFile(script); err != nil || string(got) == "" {
		t.Fatalf("script not staged at %s: %v %q", script, err, got)
	}
	if got, err := os.ReadFile(jar); err != nil || string(got) != "jar-v2-bytes" {
		t.Fatalf("jar not staged at %s: %v %q", jar, err, got)
	}
	if got, err := os.ReadFile(previewJar); err != nil || !bytes.Equal(got, previewBytes) {
		t.Fatalf("preview sink jar not staged at %s: %v", previewJar, err)
	}
	expectedPreviewURI := "/" + seatunnelmeta.PreviewSinkDefaultJarName + "?version=2.3.13"
	foundPreviewReq := false
	for _, reqURI := range requested {
		if reqURI == "/stx-preview-sink-v2.jar" {
			t.Fatalf("unexpected 404-prone epoch request %s in %v", reqURI, requested)
		}
		if reqURI == expectedPreviewURI {
			foundPreviewReq = true
		}
	}
	if !foundPreviewReq {
		t.Fatalf("expected single versioned preview jar request %s, got %v", expectedPreviewURI, requested)
	}
}

func TestEnsureSTXJavaProxySupportAssetsPreviewSinkOptionalOn404(t *testing.T) {
	home := t.TempDir()
	t.Setenv(stxJavaProxyHomeEnvVar, home)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + seatunnelmeta.STXJavaProxyScriptFileName:
			_, _ = w.Write([]byte("#!/bin/sh\necho proxy\n"))
		case "/stx-java-proxy-v2.jar":
			_, _ = w.Write([]byte("jar-v2-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	if err := EnsureSTXJavaProxySupportAssets(context.Background(), t.TempDir(), "2.3.13", server.URL); err != nil {
		t.Fatalf("EnsureSTXJavaProxySupportAssets failed when preview sink missing: %v", err)
	}

	previewJar := filepath.Join(home, "lib", seatunnelmeta.PreviewSinkDefaultJarName)
	if _, err := os.Stat(previewJar); !os.IsNotExist(err) {
		t.Fatalf("expected absent preview sink jar on 404, stat err=%v", err)
	}
}

func TestEnsureSTXJavaProxySupportAssetsNoopWhenPresentAndReplacesCorruptPreviewJar(t *testing.T) {
	home := t.TempDir()
	t.Setenv(stxJavaProxyHomeEnvVar, home)
	script := filepath.Join(home, "scripts", seatunnelmeta.STXJavaProxyScriptFileName)
	jar := filepath.Join(home, "lib", "stx-java-proxy-v3.jar")
	previewDefaultJar := filepath.Join(home, "lib", seatunnelmeta.PreviewSinkDefaultJarName)
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(jar), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("existing-script"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jar, []byte("existing-jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	existingPreview := makeTestJarBytes(t, "existing-default")
	if err := os.WriteFile(previewDefaultJar, existingPreview, 0o644); err != nil {
		t.Fatal(err)
	}

	noopServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected download request %s", r.URL.RequestURI())
	}))
	t.Cleanup(noopServer.Close)

	if err := EnsureSTXJavaProxySupportAssets(context.Background(), t.TempDir(), "3.0.0", noopServer.URL); err != nil {
		t.Fatalf("EnsureSTXJavaProxySupportAssets: %v", err)
	}
	if got, _ := os.ReadFile(previewDefaultJar); !bytes.Equal(got, existingPreview) {
		t.Fatalf("preview sink jar overwritten")
	}

	if err := os.WriteFile(previewDefaultJar, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	repairedBytes := makeTestJarBytes(t, "repaired")
	repairServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/"+seatunnelmeta.PreviewSinkDefaultJarName {
			_, _ = w.Write(repairedBytes)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(repairServer.Close)

	if err := EnsureSTXJavaProxySupportAssets(context.Background(), t.TempDir(), "3.0.0", repairServer.URL); err != nil {
		t.Fatalf("EnsureSTXJavaProxySupportAssets repair: %v", err)
	}
	if got, _ := os.ReadFile(previewDefaultJar); !bytes.Equal(got, repairedBytes) {
		t.Fatalf("corrupted preview sink jar was not repaired")
	}
}
