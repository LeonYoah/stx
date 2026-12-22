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
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	stxversion "github.com/LeonYoah/stx/internal/version"
)

type manifestValidationFixture struct {
	root     string
	manifest UpgradeManifest
}

func newManifestValidationFixture(t *testing.T, version string) *manifestValidationFixture {
	t.Helper()
	root := t.TempDir()
	for _, rel := range []string{"lib/agent", "lib", "frontend", "bin", "scripts", "future"} {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	control, err := os.ReadFile("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel string, content []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, rel), content, mode); err != nil {
			t.Fatal(err)
		}
	}
	write("stx", control, 0o755)
	write(filepath.Join("lib", "agent", "stx-agent-linux-"+runtimeGOARCH()), control, 0o755)
	for _, rel := range []string{"lib/stx-java-proxy-v2.jar", "lib/stx-preview-sink-v2.jar", "frontend/server.js", "bin/start.sh", "bin/stop.sh", "bin/status.sh", "scripts/stx-java-proxy.sh", "future/extra.txt"} {
		write(rel, []byte(rel), 0o755)
	}
	fixture := &manifestValidationFixture{
		root: root,
		manifest: UpgradeManifest{
			SchemaVersion:      1,
			BundleKind:         "self-upgrade",
			Version:            version,
			OS:                 runtimeGOOS(),
			Arch:               runtimeGOARCH(),
			MinUpgraderVersion: "",
			CreatedAt:          "2026-12-22T00:00:00Z",
		},
	}
	for _, item := range []struct {
		role, path, kind string
		required         bool
	}{
		{"control_plane", "stx", "file", true},
		{"agent", "lib/agent/stx-agent-linux-" + runtimeGOARCH(), "file", true},
		{"proxy", "lib/stx-java-proxy-v2.jar", "file", true},
		{"preview_sink", "lib/stx-preview-sink-v2.jar", "file", true},
		{"frontend", "frontend", "dir", true},
		{"bin_script", "bin/start.sh", "file", true},
		{"bin_script", "bin/stop.sh", "file", true},
		{"bin_script", "bin/status.sh", "file", true},
		{"proxy_script", "scripts/stx-java-proxy.sh", "file", true},
	} {
		asset := UpgradeManifestAsset{Role: item.role, Path: item.path, Kind: item.kind, Required: item.required}
		if item.kind == "file" {
			fixture.refreshAssetMetadata(t, &asset)
		}
		fixture.manifest.Assets = append(fixture.manifest.Assets, asset)
	}
	fixture.writeManifest(t)
	return fixture
}

func (f *manifestValidationFixture) refreshAssetMetadata(t *testing.T, asset *UpgradeManifestAsset) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(asset.Path)))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content)
	asset.Sha256 = hex.EncodeToString(digest[:])
	asset.Size = int64(len(content))
}

func (f *manifestValidationFixture) refreshPathMetadata(t *testing.T, rel string) {
	t.Helper()
	for i := range f.manifest.Assets {
		if f.manifest.Assets[i].Path == rel {
			f.refreshAssetMetadata(t, &f.manifest.Assets[i])
			return
		}
	}
	t.Fatalf("manifest asset %s not found", rel)
}

func (f *manifestValidationFixture) setAssetKind(t *testing.T, rel, kind string) {
	t.Helper()
	for i := range f.manifest.Assets {
		if f.manifest.Assets[i].Path == rel {
			f.manifest.Assets[i].Kind = kind
			return
		}
	}
	t.Fatalf("manifest asset %s not found", rel)
}

func (f *manifestValidationFixture) readELFSample(t *testing.T, rel string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(f.root, rel))
	if err != nil {
		t.Fatal(err)
	}
	if len(content) < 20 {
		t.Fatalf("ELF sample %s has length %d", rel, len(content))
	}
	return append([]byte(nil), content...)
}

func writeELFSampleVariant(t *testing.T, fixture *manifestValidationFixture, rel string, mutate func([]byte)) {
	t.Helper()
	content := fixture.readELFSample(t, rel)
	mutate(content)
	if err := os.WriteFile(filepath.Join(fixture.root, rel), content, 0o755); err != nil {
		t.Fatal(err)
	}
}

func elfMachineForTestArch(t *testing.T, arch string) uint16 {
	t.Helper()
	switch arch {
	case "amd64":
		return 62
	case "arm64":
		return 183
	default:
		t.Fatalf("unsupported architecture %s", arch)
		return 0
	}
}

func completeELFHeaderForTest(t *testing.T, arch string) []byte {
	t.Helper()
	content := make([]byte, 32)
	copy(content[:4], []byte{0x7f, 'E', 'L', 'F'})
	content[4] = 2
	content[5] = 1
	machine := elfMachineForTestArch(t, arch)
	content[18] = byte(machine)
	content[19] = byte(machine >> 8)
	return content
}

func (f *manifestValidationFixture) addOptionalFile(t *testing.T, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(f.root, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, rel), []byte("optional asset"), 0o644); err != nil {
		t.Fatal(err)
	}
	asset := UpgradeManifestAsset{Role: "optional", Path: filepath.ToSlash(rel), Kind: "file", Required: false}
	f.refreshAssetMetadata(t, &asset)
	f.manifest.Assets = append(f.manifest.Assets, asset)
	f.writeManifest(t)
}

func (f *manifestValidationFixture) writeManifest(t *testing.T) {
	t.Helper()
	content, err := json.Marshal(f.manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, upgradeManifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *manifestValidationFixture) writeUnknownManifestField(t *testing.T) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(f.root, upgradeManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(content, &payload); err != nil {
		t.Fatal(err)
	}
	payload["future_field"] = "ignored"
	content, err = json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, upgradeManifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *manifestValidationFixture) archive(t *testing.T, name string) string {
	t.Helper()
	archivePath := filepath.Join(t.TempDir(), name)
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gz)
	walkErr := filepath.Walk(f.root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path == f.root {
			return nil
		}
		rel, err := filepath.Rel(f.root, path)
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if err := tarWriter.WriteHeader(header); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			input, err := os.Open(path)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(tarWriter, input)
			closeErr := input.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	if err := tarWriter.Close(); err != nil {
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

func importManifestFixture(t *testing.T, service *Service, fixture *manifestValidationFixture) *StageState {
	t.Helper()
	archive := fixture.archive(t, "stx-upgrade-v"+fixture.manifest.Version+"-linux-"+runtimeGOARCH()+".tar.gz")
	content, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	stage, err := service.ImportOfflineWithTarget(context.Background(), filepath.Base(archive), bytes.NewReader(content), "", fixture.manifest.Version)
	if err != nil {
		t.Fatal(err)
	}
	return stage
}

func expectManifestError(t *testing.T, fixture *manifestValidationFixture) error {
	t.Helper()
	return expectManifestErrorWithMockMode(t, fixture, true)
}

func expectManifestErrorWithMockMode(t *testing.T, fixture *manifestValidationFixture, mockMode bool) error {
	t.Helper()
	_, err := verifyStagedUpgradeDir(fixture.root, stxversion.Current().Version, mockMode)
	if err == nil {
		t.Fatal("verifyStagedUpgradeDir unexpectedly succeeded")
	}
	return err
}

func TestManifestRejectsHighMinUpgraderVersion(t *testing.T) {
	fixture := newManifestValidationFixture(t, "9.9.10")
	fixture.manifest.MinUpgraderVersion = "99.99.99"
	fixture.writeManifest(t)
	if err := expectManifestError(t, fixture); !strings.Contains(err.Error(), "upgrader") && !strings.Contains(err.Error(), "升级器") {
		t.Fatalf("error = %v", err)
	}
}

func TestManifestRejectsPlatformMismatch(t *testing.T) {
	t.Run("operating system", func(t *testing.T) {
		fixture := newManifestValidationFixture(t, "9.9.11")
		fixture.manifest.OS = "windows"
		fixture.writeManifest(t)
		if err := expectManifestError(t, fixture); !strings.Contains(err.Error(), "platform") && !strings.Contains(err.Error(), "平台") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("architecture", func(t *testing.T) {
		fixture := newManifestValidationFixture(t, "9.9.12")
		if runtimeGOARCH() == "amd64" {
			fixture.manifest.Arch = "arm64"
		} else {
			fixture.manifest.Arch = "amd64"
		}
		fixture.writeManifest(t)
		if err := expectManifestError(t, fixture); !strings.Contains(err.Error(), "platform") && !strings.Contains(err.Error(), "平台") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestManifestAcceptsUnknownFieldsAndFiles(t *testing.T) {
	fixture := newManifestValidationFixture(t, "9.9.12")
	fixture.writeUnknownManifestField(t)
	verified, err := verifyStagedUpgradeDir(fixture.root, stxversion.Current().Version, true)
	if err != nil {
		t.Fatal(err)
	}
	if verified.TargetVersion != "9.9.12" {
		t.Fatalf("target = %q", verified.TargetVersion)
	}
}

func TestManifestRejectsFileHashAndSizeMismatch(t *testing.T) {
	t.Run("hash", func(t *testing.T) {
		fixture := newManifestValidationFixture(t, "9.9.13")
		fixture.manifest.Assets[0].Sha256 = strings.Repeat("0", 64)
		fixture.writeManifest(t)
		if err := expectManifestError(t, fixture); !strings.Contains(err.Error(), "sha256") && !strings.Contains(err.Error(), "SHA-256") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("size", func(t *testing.T) {
		fixture := newManifestValidationFixture(t, "9.9.14")
		fixture.manifest.Assets[0].Size++
		fixture.writeManifest(t)
		if err := expectManifestError(t, fixture); !strings.Contains(err.Error(), "size") && !strings.Contains(err.Error(), "大小") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestManifestRejectsRequiredFilesAndFrontendEntry(t *testing.T) {
	cases := []struct {
		name string
		edit func(*testing.T, *manifestValidationFixture)
	}{
		{name: "missing required file", edit: func(t *testing.T, fixture *manifestValidationFixture) {
			if err := os.Remove(filepath.Join(fixture.root, "bin/start.sh")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "empty required file", edit: func(t *testing.T, fixture *manifestValidationFixture) {
			if err := os.WriteFile(filepath.Join(fixture.root, "bin/start.sh"), nil, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "missing frontend entry", edit: func(t *testing.T, fixture *manifestValidationFixture) {
			if err := os.Remove(filepath.Join(fixture.root, "frontend/server.js")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "empty frontend entry", edit: func(t *testing.T, fixture *manifestValidationFixture) {
			if err := os.WriteFile(filepath.Join(fixture.root, "frontend/server.js"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newManifestValidationFixture(t, "9.9.15")
			tc.edit(t, fixture)
			if err := expectManifestError(t, fixture); err == nil {
				t.Fatal("expected required asset failure")
			}
		})
	}
}

func TestManifestRejectsKnownRoleKindDeclarations(t *testing.T) {
	cases := []struct {
		name         string
		role         string
		path         string
		declaredKind string
		actualDir    bool
	}{
		{name: "control_plane", role: "control_plane", path: "stx", declaredKind: "dir", actualDir: true},
		{name: "agent", role: "agent", path: filepath.Join("lib", "agent", "stx-agent-linux-"+runtimeGOARCH()), declaredKind: "dir", actualDir: true},
		{name: "frontend", role: "frontend", path: "frontend", declaredKind: "file", actualDir: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newManifestValidationFixture(t, "9.9.30")
			assetPath := filepath.Join(fixture.root, tc.path)
			if err := os.RemoveAll(assetPath); err != nil {
				t.Fatal(err)
			}
			if tc.actualDir {
				if err := os.Mkdir(assetPath, 0o755); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(assetPath, []byte("frontend file"), 0o644); err != nil {
				t.Fatal(err)
			}
			fixture.setAssetKind(t, filepath.ToSlash(tc.path), tc.declaredKind)
			if !tc.actualDir {
				fixture.refreshPathMetadata(t, filepath.ToSlash(tc.path))
			}
			fixture.writeManifest(t)
			err := expectManifestErrorWithMockMode(t, fixture, false)
			if !strings.Contains(err.Error(), "role "+tc.role) || !strings.Contains(err.Error(), "requires kind=") || !strings.Contains(err.Error(), "got "+tc.declaredKind) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestManifestRejectsKnownRoleWithOppositeDiskType(t *testing.T) {
	cases := []struct {
		name      string
		role      string
		path      string
		actualDir bool
	}{
		{name: "control_plane", role: "control_plane", path: "stx", actualDir: true},
		{name: "agent", role: "agent", path: filepath.Join("lib", "agent", "stx-agent-linux-"+runtimeGOARCH()), actualDir: true},
		{name: "proxy", role: "proxy", path: "lib/stx-java-proxy-v2.jar", actualDir: true},
		{name: "preview_sink", role: "preview_sink", path: "lib/stx-preview-sink-v2.jar", actualDir: true},
		{name: "bin_script", role: "bin_script", path: "bin/start.sh", actualDir: true},
		{name: "proxy_script", role: "proxy_script", path: "scripts/stx-java-proxy.sh", actualDir: true},
		{name: "frontend", role: "frontend", path: "frontend", actualDir: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newManifestValidationFixture(t, "9.9.31")
			assetPath := filepath.Join(fixture.root, tc.path)
			if err := os.RemoveAll(assetPath); err != nil {
				t.Fatal(err)
			}
			if tc.actualDir {
				if err := os.Mkdir(assetPath, 0o755); err != nil {
					t.Fatal(err)
				}
				for i := range fixture.manifest.Assets {
					if fixture.manifest.Assets[i].Path == filepath.ToSlash(tc.path) {
						info, err := os.Stat(assetPath)
						if err != nil {
							t.Fatal(err)
						}
						fixture.manifest.Assets[i].Size = info.Size()
						fixture.manifest.Assets[i].Sha256 = strings.Repeat("0", 64)
					}
				}
			} else if err := os.WriteFile(assetPath, []byte("frontend file"), 0o644); err != nil {
				t.Fatal(err)
			}
			fixture.writeManifest(t)
			err := expectManifestErrorWithMockMode(t, fixture, false)
			if !strings.Contains(err.Error(), "role "+tc.role) || !strings.Contains(err.Error(), "expected ") || !strings.Contains(err.Error(), "actual ") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestManifestAcceptsUnknownRoleAndAdditionalFile(t *testing.T) {
	fixture := newManifestValidationFixture(t, "9.9.32")
	fixture.addOptionalFile(t, "future/optional.txt")
	verified, err := verifyStagedUpgradeDir(fixture.root, stxversion.Current().Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if verified.TargetVersion != "9.9.32" {
		t.Fatalf("target = %q", verified.TargetVersion)
	}
}

func TestManifestUnknownRoleDoesNotSatisfyRequiredRole(t *testing.T) {
	fixture := newManifestValidationFixture(t, "9.9.33")
	fixture.manifest.Assets[0].Role = "future_control_plane"
	fixture.writeManifest(t)
	err := expectManifestErrorWithMockMode(t, fixture, false)
	if !strings.Contains(err.Error(), "required asset role control_plane") {
		t.Fatalf("error = %v", err)
	}
}

func TestManifestRoleKindMismatchDoesNotEnterStage(t *testing.T) {
	dataDir := t.TempDir()
	service := NewService(dataDir)
	service.mockMode = false
	service.allowSim = false
	valid := newManifestValidationFixture(t, "9.9.34")
	importManifestFixture(t, service, valid)
	before := service.StageSnapshot()
	invalid := newManifestValidationFixture(t, "9.9.35")
	if err := os.RemoveAll(filepath.Join(invalid.root, "stx")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(invalid.root, "stx"), 0o755); err != nil {
		t.Fatal(err)
	}
	invalid.setAssetKind(t, "stx", "dir")
	invalid.writeManifest(t)
	archive := invalid.archive(t, "stx-upgrade-v9.9.35-linux-"+runtimeGOARCH()+".tar.gz")
	content, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ImportOfflineWithTarget(context.Background(), filepath.Base(archive), bytes.NewReader(content), "", invalid.manifest.Version); err == nil {
		t.Fatal("role kind mismatch unexpectedly entered staged")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "self-upgrade", "v9.9.35")); !os.IsNotExist(err) {
		t.Fatalf("invalid target directory exists, err=%v", err)
	}
	after := service.StageSnapshot()
	if after.Status != before.Status || after.TargetVersion != before.TargetVersion || len(after.Assets) != len(before.Assets) {
		t.Fatalf("stage changed after role kind mismatch: before=%+v after=%+v", before, after)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "self-upgrade", "v9.9.34", "stx")); err != nil {
		t.Fatal(err)
	}
}

func TestManifestRejectsELFMagicAndMachineOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ELF validation is Linux-only")
	}
	t.Setenv("STX_SELF_UPGRADE_GOOS", runtime.GOOS)
	t.Setenv("STX_SELF_UPGRADE_GOARCH", runtime.GOARCH)
	assets := []struct {
		name string
		path string
	}{
		{name: "control_plane", path: "stx"},
		{name: "agent", path: filepath.Join("lib", "agent", "stx-agent-linux-"+runtime.GOARCH)},
	}
	for _, asset := range assets {
		t.Run(asset.name+"/magic", func(t *testing.T) {
			fixture := newManifestValidationFixture(t, "9.9.16")
			writeELFSampleVariant(t, fixture, asset.path, func(content []byte) {
				copy(content[:4], []byte("NOPE"))
			})
			fixture.refreshPathMetadata(t, filepath.ToSlash(asset.path))
			fixture.writeManifest(t)
			if err := expectManifestErrorWithMockMode(t, fixture, false); !strings.HasSuffix(err.Error(), "file is not an ELF binary") {
				t.Fatalf("error = %v", err)
			}
		})
		t.Run(asset.name+"/machine", func(t *testing.T) {
			fixture := newManifestValidationFixture(t, "9.9.17")
			wrong := uint16(62)
			if runtime.GOARCH == "amd64" {
				wrong = 183
			}
			writeELFSampleVariant(t, fixture, asset.path, func(content []byte) {
				content[18] = byte(wrong)
				content[19] = byte(wrong >> 8)
			})
			fixture.refreshPathMetadata(t, filepath.ToSlash(asset.path))
			fixture.writeManifest(t)
			want := fmt.Sprintf("ELF machine %d does not match %s", wrong, runtime.GOARCH)
			if err := expectManifestErrorWithMockMode(t, fixture, false); !strings.HasSuffix(err.Error(), want) {
				t.Fatalf("error = %v, want suffix %q", err, want)
			}
		})
	}
}

func TestManifestAcceptsSameArchitectureELFOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ELF validation is Linux-only")
	}
	t.Setenv("STX_SELF_UPGRADE_GOOS", runtime.GOOS)
	t.Setenv("STX_SELF_UPGRADE_GOARCH", runtime.GOARCH)
	fixture := newManifestValidationFixture(t, "9.9.18")
	verified, err := verifyStagedUpgradeDir(fixture.root, stxversion.Current().Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if verified.TargetVersion != "9.9.18" {
		t.Fatalf("target = %q", verified.TargetVersion)
	}
}

func TestLegacyAcceptsSameArchitectureELFOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ELF validation is Linux-only")
	}
	t.Setenv("STX_SELF_UPGRADE_GOOS", runtime.GOOS)
	t.Setenv("STX_SELF_UPGRADE_GOARCH", runtime.GOARCH)
	fixture := newManifestValidationFixture(t, "9.9.18")
	if err := os.Remove(filepath.Join(fixture.root, upgradeManifestName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.root, "BUILD_INFO"), []byte("version=9.9.18\narch="+runtime.GOARCH+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	verified, err := verifyStagedUpgradeDir(fixture.root, stxversion.Current().Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if verified.TargetVersion != "9.9.18" {
		t.Fatalf("target = %q", verified.TargetVersion)
	}
}

func TestLegacyRejectsELFMagicAndMachineOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ELF validation is Linux-only")
	}
	t.Setenv("STX_SELF_UPGRADE_GOOS", runtime.GOOS)
	t.Setenv("STX_SELF_UPGRADE_GOARCH", runtime.GOARCH)
	assets := []struct {
		name string
		path string
	}{
		{name: "control_plane", path: "stx"},
		{name: "agent", path: filepath.Join("lib", "agent", "stx-agent-linux-"+runtime.GOARCH)},
	}
	for _, asset := range assets {
		t.Run(asset.name+"/magic", func(t *testing.T) {
			fixture := newManifestValidationFixture(t, "9.9.19")
			if err := os.Remove(filepath.Join(fixture.root, upgradeManifestName)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(fixture.root, "BUILD_INFO"), []byte("version=9.9.19\narch="+runtime.GOARCH+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			writeELFSampleVariant(t, fixture, asset.path, func(content []byte) {
				copy(content[:4], []byte("NOPE"))
			})
			if err := expectManifestErrorWithMockMode(t, fixture, false); !strings.HasSuffix(err.Error(), "file is not an ELF binary") {
				t.Fatalf("error = %v", err)
			}
		})
		t.Run(asset.name+"/machine", func(t *testing.T) {
			fixture := newManifestValidationFixture(t, "9.9.20")
			if err := os.Remove(filepath.Join(fixture.root, upgradeManifestName)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(fixture.root, "BUILD_INFO"), []byte("version=9.9.20\narch="+runtime.GOARCH+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			wrong := uint16(62)
			if runtime.GOARCH == "amd64" {
				wrong = 183
			}
			writeELFSampleVariant(t, fixture, asset.path, func(content []byte) {
				content[18] = byte(wrong)
				content[19] = byte(wrong >> 8)
			})
			want := fmt.Sprintf("ELF machine %d does not match %s", wrong, runtime.GOARCH)
			if err := expectManifestErrorWithMockMode(t, fixture, false); !strings.HasSuffix(err.Error(), want) {
				t.Fatalf("error = %v, want suffix %q", err, want)
			}
		})
	}
}

func TestVerifyELFArchitectureHeaderCases(t *testing.T) {
	t.Run("short header", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "short")
		if err := os.WriteFile(path, []byte{0x7f, 'E', 'L', 'F'}, 0o755); err != nil {
			t.Fatal(err)
		}
		err := verifyELFArchitecture(path, "amd64")
		if err == nil || err.Error() != "invalid ELF header" {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("full header wrong magic", func(t *testing.T) {
		content := completeELFHeaderForTest(t, "amd64")
		if len(content) < 20 || !bytes.Equal(content[:4], []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("sample length=%d magic=%v", len(content), content[:4])
		}
		copy(content[:4], []byte("NOPE"))
		path := filepath.Join(t.TempDir(), "wrong-magic")
		if err := os.WriteFile(path, content, 0o755); err != nil {
			t.Fatal(err)
		}
		err := verifyELFArchitecture(path, "amd64")
		if err == nil || err.Error() != "file is not an ELF binary" {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("wrong machine", func(t *testing.T) {
		arch := "amd64"
		wantMachine := uint16(183)
		content := completeELFHeaderForTest(t, arch)
		content[18] = byte(wantMachine)
		content[19] = byte(wantMachine >> 8)
		path := filepath.Join(t.TempDir(), "wrong-machine")
		if err := os.WriteFile(path, content, 0o755); err != nil {
			t.Fatal(err)
		}
		err := verifyELFArchitecture(path, arch)
		want := fmt.Sprintf("ELF machine %d does not match %s", wantMachine, arch)
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %q", err, want)
		}
	})
	t.Run("same architecture", func(t *testing.T) {
		arch := "arm64"
		content := completeELFHeaderForTest(t, arch)
		if len(content) < 20 || !bytes.Equal(content[:4], []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("sample length=%d magic=%v", len(content), content[:4])
		}
		machine := uint16(content[18]) | uint16(content[19])<<8
		if machine != elfMachineForTestArch(t, arch) {
			t.Fatalf("machine = %d", machine)
		}
		path := filepath.Join(t.TempDir(), "same-machine")
		if err := os.WriteFile(path, content, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := verifyELFArchitecture(path, arch); err != nil {
			t.Fatal(err)
		}
	})
}

func TestLegacyRenamedPackageReadsBuildInfoAndRejectsManifestFallback(t *testing.T) {
	t.Run("build info", func(t *testing.T) {
		fixture := newManifestValidationFixture(t, "9.9.18")
		if err := os.Remove(filepath.Join(fixture.root, upgradeManifestName)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixture.root, "BUILD_INFO"), []byte("version=9.9.18\narch="+runtimeGOARCH()+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		verified, err := verifyStagedUpgradeDir(fixture.root, stxversion.Current().Version, true)
		if err != nil || verified.TargetVersion != "9.9.18" {
			t.Fatalf("verified=%+v err=%v", verified, err)
		}

		archive := fixture.archive(t, "renamed-package.tar.gz")
		content, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		service := NewService(t.TempDir())
		stage, err := service.ImportOffline("renamed-package.tar.gz", bytes.NewReader(content), "")
		if err != nil || stage.TargetVersion != "9.9.18" {
			t.Fatalf("stage=%+v err=%v", stage, err)
		}
	})
	t.Run("wrong legacy architecture", func(t *testing.T) {
		fixture := newManifestValidationFixture(t, "9.9.19")
		if err := os.Remove(filepath.Join(fixture.root, upgradeManifestName)); err != nil {
			t.Fatal(err)
		}
		wrongArch := "amd64"
		if runtimeGOARCH() == "amd64" {
			wrongArch = "arm64"
		}
		if err := os.WriteFile(filepath.Join(fixture.root, "BUILD_INFO"), []byte("version=9.9.19\narch="+wrongArch+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := expectManifestError(t, fixture); !strings.Contains(err.Error(), "arch") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("invalid manifest does not fall back", func(t *testing.T) {
		fixture := newManifestValidationFixture(t, "9.9.20")
		if err := os.WriteFile(filepath.Join(fixture.root, upgradeManifestName), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixture.root, "BUILD_INFO"), []byte("version=9.9.20\narch="+runtimeGOARCH()+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := expectManifestError(t, fixture); !strings.Contains(err.Error(), "invalid "+upgradeManifestName) {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestManifestReimportReplacesOldFilesAndResetsAssets(t *testing.T) {
	dataDir := t.TempDir()
	service := NewService(dataDir)
	first := newManifestValidationFixture(t, "9.9.21")
	first.addOptionalFile(t, "future/old.txt")
	importManifestFixture(t, service, first)
	oldDir := filepath.Join(dataDir, "self-upgrade", "v9.9.21")
	if _, err := os.Stat(filepath.Join(oldDir, "future/old.txt")); err != nil {
		t.Fatal(err)
	}
	second := newManifestValidationFixture(t, "9.9.21")
	importManifestFixture(t, service, second)
	if _, err := os.Stat(filepath.Join(oldDir, "future/old.txt")); !os.IsNotExist(err) {
		t.Fatalf("old file err = %v", err)
	}
	for _, asset := range service.StageSnapshot().Assets {
		if asset.Path == filepath.Join(oldDir, "future/old.txt") || strings.HasSuffix(asset.Name, "future/old.txt") {
			t.Fatalf("stale asset retained: %+v", asset)
		}
	}
}

func TestFailedImportKeepsVerifiedStageAndCleansTemporaryDirectory(t *testing.T) {
	dataDir := t.TempDir()
	service := NewService(dataDir)
	first := newManifestValidationFixture(t, "9.9.22")
	first.addOptionalFile(t, "future/old.txt")
	importManifestFixture(t, service, first)
	before := service.StageSnapshot()
	second := newManifestValidationFixture(t, "9.9.22")
	second.manifest.Assets[0].Sha256 = strings.Repeat("0", 64)
	second.writeManifest(t)
	archive := second.archive(t, "stx-upgrade-v9.9.22-linux-"+runtimeGOARCH()+".tar.gz")
	content, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ImportOfflineWithTarget(context.Background(), filepath.Base(archive), bytes.NewReader(content), "", second.manifest.Version); err == nil {
		t.Fatal("expected failed import")
	}
	after := service.StageSnapshot()
	if after.Status != before.Status || after.TargetVersion != before.TargetVersion || len(after.Assets) != len(before.Assets) {
		t.Fatalf("stage changed after failed import: before=%+v after=%+v", before, after)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "self-upgrade", "v9.9.22", "future/old.txt")); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(dataDir, "self-upgrade", ".tmp-stage-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary stage directories remain: %v", matches)
	}
}

func TestResumeRejectsCorruptStagedStateAndAssets(t *testing.T) {
	t.Run("state asset digest", func(t *testing.T) {
		dataDir := t.TempDir()
		service := NewService(dataDir)
		fixture := newManifestValidationFixture(t, "9.9.23")
		importManifestFixture(t, service, fixture)
		statePath := filepath.Join(dataDir, "self-upgrade", "v9.9.23", stagedStateName)
		var state stagedState
		content, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(content, &state); err != nil {
			t.Fatal(err)
		}
		state.Assets[0].Sha256 = strings.Repeat("0", 64)
		content, err = json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, content, 0o644); err != nil {
			t.Fatal(err)
		}
		resumed := NewService(dataDir)
		if resumed.StageSnapshot().Status == StatusStaged {
			t.Fatal("corrupt staged state was restored")
		}
	})
	t.Run("asset content", func(t *testing.T) {
		dataDir := t.TempDir()
		service := NewService(dataDir)
		fixture := newManifestValidationFixture(t, "9.9.24")
		importManifestFixture(t, service, fixture)
		if err := os.WriteFile(filepath.Join(dataDir, "self-upgrade", "v9.9.24", "stx"), []byte("damaged"), 0o755); err != nil {
			t.Fatal(err)
		}
		resumed := NewService(dataDir)
		if resumed.StageSnapshot().Status == StatusStaged {
			t.Fatal("corrupt staged asset was restored")
		}
	})
	t.Run("duplicate file state asset", func(t *testing.T) {
		dataDir := t.TempDir()
		service := NewService(dataDir)
		fixture := newManifestValidationFixture(t, "9.9.25")
		importManifestFixture(t, service, fixture)
		statePath := filepath.Join(dataDir, "self-upgrade", "v9.9.25", stagedStateName)
		var state stagedState
		content, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(content, &state); err != nil {
			t.Fatal(err)
		}
		state.Assets[0] = state.Assets[1]
		content, err = json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, content, 0o644); err != nil {
			t.Fatal(err)
		}
		resumed := NewService(dataDir)
		if resumed.StageSnapshot().Status == StatusStaged {
			t.Fatal("staged state with a duplicate file path was restored")
		}
	})
	t.Run("duplicate directory state asset", func(t *testing.T) {
		dataDir := t.TempDir()
		service := NewService(dataDir)
		fixture := newManifestValidationFixture(t, "9.9.26")
		importManifestFixture(t, service, fixture)
		statePath := filepath.Join(dataDir, "self-upgrade", "v9.9.26", stagedStateName)
		var state stagedState
		content, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(content, &state); err != nil {
			t.Fatal(err)
		}
		directoryIndex := -1
		otherIndex := -1
		for i, asset := range state.Assets {
			if asset.Path == "frontend" {
				directoryIndex = i
				continue
			}
			if otherIndex == -1 {
				otherIndex = i
			}
		}
		if directoryIndex == -1 || otherIndex == -1 {
			t.Fatalf("state assets do not contain a directory and another asset: %+v", state.Assets)
		}
		state.Assets[otherIndex] = state.Assets[directoryIndex]
		content, err = json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, content, 0o644); err != nil {
			t.Fatal(err)
		}
		resumed := NewService(dataDir)
		if resumed.StageSnapshot().Status == StatusStaged {
			t.Fatal("staged state with a duplicate directory path was restored")
		}
	})
	t.Run("falls back to complete older stage", func(t *testing.T) {
		dataDir := t.TempDir()
		service := NewService(dataDir)
		oldFixture := newManifestValidationFixture(t, "9.9.27")
		importManifestFixture(t, service, oldFixture)
		newFixture := newManifestValidationFixture(t, "9.9.28")
		importManifestFixture(t, service, newFixture)
		statePath := filepath.Join(dataDir, "self-upgrade", "v9.9.28", stagedStateName)
		var state stagedState
		content, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(content, &state); err != nil {
			t.Fatal(err)
		}
		state.Assets[0] = state.Assets[1]
		content, err = json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, content, 0o644); err != nil {
			t.Fatal(err)
		}
		resumed := NewService(dataDir)
		stage := resumed.StageSnapshot()
		if stage.Status != StatusStaged || stage.TargetVersion != "9.9.27" {
			t.Fatalf("stage after corrupt newer state = %+v", stage)
		}
	})
}

type rewriteRoundTripper struct {
	base *url.URL
}

func (r rewriteRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	copyReq := req.Clone(req.Context())
	copyReq.URL.Scheme = r.base.Scheme
	copyReq.URL.Host = r.base.Host
	return http.DefaultTransport.RoundTrip(copyReq)
}

func TestOnlineDownloadUsesManifestValidationAndRejectsDigestFailures(t *testing.T) {
	fixture := newManifestValidationFixture(t, "9.9.25")
	archive := fixture.archive(t, "stx-upgrade-v9.9.25-linux-"+runtimeGOARCH()+".tar.gz")
	payload, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	serve := func(shaBody string, shaStatus int, body []byte) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".sha256") {
				w.WriteHeader(shaStatus)
				if shaStatus == http.StatusOK {
					_, _ = io.WriteString(w, shaBody)
				}
				return
			}
			_, _ = w.Write(body)
		}))
	}
	newService := func(serverURL string) *Service {
		service := NewService(t.TempDir())
		base, err := url.Parse(serverURL)
		if err != nil {
			t.Fatal(err)
		}
		transport := rewriteRoundTripper{base: base}
		service.dlClient = &http.Client{Transport: transport}
		service.httpClient = &http.Client{Transport: transport}
		return service
	}
	t.Run("wrong outer digest", func(t *testing.T) {
		server := serve(strings.Repeat("0", 64)+"  bundle.tar.gz\n", http.StatusOK, payload)
		defer server.Close()
		service := newService(server.URL)
		dest := filepath.Join(service.stagingDir, "download", "bundle.tar.gz")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := service.downloadWithFallback(context.Background(), "owner", "repo", "v9.9.25", filepath.Base(dest), dest, nil); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("missing outer digest with valid manifest", func(t *testing.T) {
		server := serve("", http.StatusNotFound, payload)
		defer server.Close()
		service := newService(server.URL)
		dest := filepath.Join(service.stagingDir, "download", "bundle.tar.gz")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := service.downloadWithFallback(context.Background(), "owner", "repo", "v9.9.25", filepath.Base(dest), dest, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := replaceStagedVersion(service.stagingDir, "9.9.25", dest, ModeOnline, false); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("bare control plane is rejected", func(t *testing.T) {
		bare := filepath.Join(t.TempDir(), "bare.tar.gz")
		file, err := os.Create(bare)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(file)
		tarWriter := tar.NewWriter(gz)
		content := []byte("bare stx")
		if err := tarWriter.WriteHeader(&tar.Header{Name: "stx", Mode: 0o755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write(content); err != nil {
			t.Fatal(err)
		}
		if err := tarWriter.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		barePayload, err := os.ReadFile(bare)
		if err != nil {
			t.Fatal(err)
		}
		server := serve("", http.StatusNotFound, barePayload)
		defer server.Close()
		service := newService(server.URL)
		dest := filepath.Join(service.stagingDir, "download", "bundle.tar.gz")
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := service.downloadWithFallback(context.Background(), "owner", "repo", "v9.9.25", filepath.Base(dest), dest, nil); err == nil {
			t.Fatal("bare control plane download unexpectedly succeeded")
		}
		if stage := service.StageSnapshot(); stage.Status == StatusStaged {
			t.Fatalf("bare control plane changed stage: %+v", stage)
		}
	})
}

func TestUnpackTarGzHonorsByteAndFileLimits(t *testing.T) {
	makeArchive := func(t *testing.T, headers []tar.Header) string {
		t.Helper()
		archivePath := filepath.Join(t.TempDir(), "limits.tar.gz")
		file, err := os.Create(archivePath)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(file)
		tarWriter := tar.NewWriter(gz)
		for _, header := range headers {
			if err := tarWriter.WriteHeader(&header); err != nil {
				t.Fatal(err)
			}
			if header.Typeflag == 0 || header.Typeflag == tar.TypeReg {
				if _, err := tarWriter.Write(make([]byte, header.Size)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := tarWriter.Close(); err != nil {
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
	t.Run("bytes", func(t *testing.T) {
		archive := makeArchive(t, []tar.Header{{Name: "large", Mode: 0o644, Size: 11}})
		err := unpackTarGzWithLimits(archive, t.TempDir(), 10, 10)
		if err == nil || !strings.Contains(err.Error(), "uncompressed limit") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("files", func(t *testing.T) {
		archive := makeArchive(t, []tar.Header{{Name: "one", Typeflag: tar.TypeDir, Mode: 0o755}, {Name: "two", Typeflag: tar.TypeDir, Mode: 0o755}, {Name: "three", Typeflag: tar.TypeDir, Mode: 0o755}})
		err := unpackTarGzWithLimits(archive, t.TempDir(), 100, 2)
		if err == nil || !strings.Contains(err.Error(), "more than 2 entries") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestReplaceStagedVersionRestoresPreviousDirectoryOnRenameFailure(t *testing.T) {
	dataDir := t.TempDir()
	service := NewService(dataDir)
	first := newManifestValidationFixture(t, "9.9.26")
	first.addOptionalFile(t, "future/old.txt")
	importManifestFixture(t, service, first)
	second := newManifestValidationFixture(t, "9.9.26")
	secondArchive := second.archive(t, "stx-upgrade-v9.9.26-linux-"+runtimeGOARCH()+".tar.gz")
	oldRename := renameStagedPath
	t.Cleanup(func() { renameStagedPath = oldRename })
	calls := 0
	renameStagedPath = func(oldPath, newPath string) error {
		calls++
		if calls == 2 {
			return errors.New("controlled staged rename failure")
		}
		return os.Rename(oldPath, newPath)
	}
	content, err := os.ReadFile(secondArchive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ImportOfflineWithTarget(context.Background(), filepath.Base(secondArchive), bytes.NewReader(content), "", second.manifest.Version); err == nil {
		t.Fatal("expected directory replacement failure")
	}
	oldDir := filepath.Join(dataDir, "self-upgrade", "v9.9.26")
	if _, err := os.Stat(filepath.Join(oldDir, "future/old.txt")); err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{".tmp-stage-*", "v9.9.26.backup-*"} {
		matches, err := filepath.Glob(filepath.Join(dataDir, "self-upgrade", pattern))
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) != 0 {
			t.Fatalf("residue for %s: %v", pattern, matches)
		}
	}
	if stage := service.StageSnapshot(); stage.Status != StatusStaged || stage.TargetVersion != "9.9.26" {
		t.Fatalf("stage after failed replacement = %+v", stage)
	}
}

func TestControlPlaneSecondRenameFailureRestoresBinary(t *testing.T) {
	dataDir := t.TempDir()
	service := NewService(dataDir)
	service.mockMode = false
	stxversionVersion := stxversion.Version
	t.Cleanup(func() { stxversion.Version = stxversionVersion })
	stxversion.Version = "1.0.0"
	target := "1.0.1"
	targetDir := filepath.Join(service.stagingDir, "v"+target)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "stx"), []byte("new binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	execPath := filepath.Join(t.TempDir(), "stx")
	if err := os.WriteFile(execPath, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldExecutable := restartExecutable
	t.Cleanup(func() { restartExecutable = oldExecutable })
	restartExecutable = func() string { return execPath }
	oldRename := renameControlPlanePath
	t.Cleanup(func() { renameControlPlanePath = oldRename })
	calls := 0
	renameControlPlanePath = func(oldPath, newPath string) error {
		calls++
		if calls == 2 {
			return errors.New("controlled control-plane rename failure")
		}
		return os.Rename(oldPath, newPath)
	}
	service.stage = StageState{Status: StatusStaged, TargetVersion: target}
	if err := service.applyStep(target, StepControlPlane, true); err == nil {
		t.Fatal("expected control-plane rename failure")
	}
	if calls != 3 {
		t.Fatalf("rename calls = %d, want failure and restoration", calls)
	}
	content, err := os.ReadFile(execPath)
	if err != nil || string(content) != "old binary" {
		t.Fatalf("executable = %q err=%v", content, err)
	}
	for _, suffix := range []string{".new", ".bak"} {
		if _, err := os.Stat(execPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("residue %s err=%v", suffix, err)
		}
	}
}
