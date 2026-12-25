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
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func makeManifestBundle(t *testing.T, version string, mutate func(*UpgradeManifest)) string {
	t.Helper()
	root := t.TempDir()
	for _, rel := range []string{"lib/agent", "lib", "frontend", "bin", "scripts", "future"} {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "future", "extra.txt"), []byte("future"), 0o644); err != nil {
		t.Fatal(err)
	}
	control, err := os.ReadFile("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stx"), control, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "lib", "agent", "stx-agent-linux-"+runtime.GOARCH), control, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"lib/stx-java-proxy-v2.jar", "lib/stx-preview-sink.jar", "frontend/server.js", "bin/start.sh", "bin/stop.sh", "bin/status.sh", "scripts/stx-java-proxy.sh"} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	manifest := UpgradeManifest{SchemaVersion: 1, BundleKind: "self-upgrade", Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Assets: []UpgradeManifestAsset{}}
	for _, item := range []struct {
		role, path string
		kind       string
		required   bool
	}{
		{"control_plane", "stx", "file", true},
		{"agent", "lib/agent/stx-agent-linux-" + runtime.GOARCH, "file", true},
		{"proxy", "lib/stx-java-proxy-v2.jar", "file", true},
		{"preview_sink", "lib/stx-preview-sink.jar", "file", true},
		{"frontend", "frontend", "dir", true},
		{"bin_script", "bin/start.sh", "file", true},
		{"bin_script", "bin/stop.sh", "file", true},
		{"bin_script", "bin/status.sh", "file", true},
		{"proxy_script", "scripts/stx-java-proxy.sh", "file", true},
	} {
		asset := UpgradeManifestAsset{Role: item.role, Path: item.path, Kind: item.kind, Required: item.required}
		if item.kind == "file" {
			content, readErr := os.ReadFile(filepath.Join(root, item.path))
			if readErr != nil {
				t.Fatal(readErr)
			}
			digest := sha256.Sum256(content)
			asset.Sha256 = hex.EncodeToString(digest[:])
			asset.Size = int64(len(content))
		}
		manifest.Assets = append(manifest.Assets, asset)
	}
	if mutate != nil {
		mutate(&manifest)
	}
	content, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, upgradeManifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(t.TempDir(), "stx-upgrade-"+version+"-linux-"+runtime.GOARCH+".tar.gz")
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || path == root {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, _ = os.Readlink(path)
		}
		hdr, headerErr := tar.FileInfoHeader(info, link)
		if headerErr != nil {
			return headerErr
		}
		hdr.Name = rel
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			input, openErr := os.Open(path)
			if openErr != nil {
				return openErr
			}
			_, copyErr := io.Copy(tw, input)
			input.Close()
			return copyErr
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return archivePath
}

func TestManifestImportRestoresAfterRestart(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	archive := makeManifestBundle(t, "9.9.9", func(manifest *UpgradeManifest) { manifest.CreatedAt = "2026-12-22T00:00:00Z" })
	service := NewService(dataDir)
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ImportOfflineWithTarget(context.Background(), filepath.Base(archive), file, "", "9.9.9"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	if got := service.StageSnapshot(); got.Status != StatusStaged || got.TargetVersion != "9.9.9" {
		t.Fatalf("stage=%+v", got)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "self-upgrade", "v9.9.9", stagedStateName)); err != nil {
		t.Fatal(err)
	}
	restarted := NewService(dataDir)
	stage := restarted.StageSnapshot()
	if stage.Status != StatusStaged || stage.TargetVersion != "9.9.9" {
		t.Fatalf("restored stage=%+v", stage)
	}
	if !restarted.Status().UpdateAvailable {
		t.Fatal("restored package must report update_available")
	}
}

func TestManifestRejectsSchemaAndOfflineInstallBundle(t *testing.T) {
	service := NewService(t.TempDir())
	high := makeManifestBundle(t, "9.9.8", func(manifest *UpgradeManifest) { manifest.SchemaVersion = 2 })
	file, err := os.Open(high)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.ImportOfflineWithTarget(context.Background(), filepath.Base(high), file, "", "9.9.8")
	file.Close()
	if !errors.Is(err, ErrBadOfflineImport) {
		t.Fatalf("schema err=%v", err)
	}
	if !strings.Contains(err.Error(), "schema_version") {
		t.Fatalf("schema message=%v", err)
	}
}

func TestManifestImportRejectsOfflineInstallBundle(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "stx-offline.tar.gz")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	for _, entry := range []struct {
		name string
		body []byte
	}{{"install.sh", []byte("#!/bin/sh")}, {"packages/node.tar.gz", []byte("node")}, {"MANIFEST.json", []byte(`{"variant":"amd64","min_glibc":"2.28","node_package":"node.tar.gz"}`)}} {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0o644, Size: int64(len(entry.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	service := NewService(t.TempDir())
	opened, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.ImportOfflineWithTarget(context.Background(), filepath.Base(archive), opened, "", "9.9.7")
	opened.Close()
	if !errors.Is(err, ErrBadOfflineImport) || !strings.Contains(err.Error(), "stx-offline") {
		t.Fatalf("offline bundle error=%v", err)
	}
}
