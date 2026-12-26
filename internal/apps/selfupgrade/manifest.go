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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/LeonYoah/stx/internal/pkg/locale"
	stxversion "github.com/LeonYoah/stx/internal/version"
)

const (
	upgradeManifestName   = "UPGRADE_MANIFEST.json"
	stagedStateName       = ".staged-state.json"
	upgradeManifestSchema = 1
)

type UpgradeManifest struct {
	SchemaVersion      int                    `json:"schema_version"`
	BundleKind         string                 `json:"bundle_kind"`
	Version            string                 `json:"version"`
	OS                 string                 `json:"os"`
	Arch               string                 `json:"arch"`
	MinUpgraderVersion string                 `json:"min_upgrader_version"`
	CreatedAt          string                 `json:"created_at"`
	Assets             []UpgradeManifestAsset `json:"assets"`
}

type UpgradeManifestAsset struct {
	Role     string `json:"role"`
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Required bool   `json:"required"`
	Sha256   string `json:"sha256,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

type stagedState struct {
	SchemaVersion  int                `json:"schema_version"`
	TargetVersion  string             `json:"target_version"`
	Mode           string             `json:"mode"`
	StagedAt       time.Time          `json:"staged_at"`
	ManifestDigest string             `json:"manifest_digest"`
	Assets         []stagedStateAsset `json:"assets"`
}

type stagedStateAsset struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Sha256   string `json:"sha256"`
	Required bool   `json:"required"`
}

type verifiedStage struct {
	TargetVersion  string
	Assets         []AssetState
	ManifestDigest string
}

var renameStagedPath = os.Rename

func isRegularDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func verifyStagedUpgradeDir(dir, currentVersion string, mockMode bool) (verifiedStage, error) {
	if !isRegularDir(dir) {
		return verifiedStage{}, fmt.Errorf("%w: staged directory is missing", ErrBadOfflineImport)
	}
	if isOfflineInstallBundle(dir) {
		return verifiedStage{}, fmt.Errorf("%w: %s", ErrBadOfflineImport, locale.Pick(
			context.Background(),
			"这是全新离线安装包（stx-offline），请改用自升级包（stx-upgrade-v*.tar.gz）",
			"this is a full offline installation bundle (stx-offline), use a self-upgrade package (stx-upgrade-v*.tar.gz)",
		))
	}
	manifestPath := filepath.Join(dir, upgradeManifestName)
	if _, err := os.Stat(manifestPath); err == nil {
		return verifyManifestStage(dir, currentVersion, mockMode)
	} else if !os.IsNotExist(err) {
		return verifiedStage{}, fmt.Errorf("%w: cannot read %s: %v", ErrBadOfflineImport, upgradeManifestName, err)
	}
	return verifyLegacyStage(dir, currentVersion, mockMode)
}

func verifyManifestStage(dir, currentVersion string, mockMode bool) (verifiedStage, error) {
	content, err := os.ReadFile(filepath.Join(dir, upgradeManifestName))
	if err != nil {
		return verifiedStage{}, fmt.Errorf("%w: read %s: %v", ErrBadOfflineImport, upgradeManifestName, err)
	}
	var manifest UpgradeManifest
	if err := json.Unmarshal(content, &manifest); err != nil {
		return verifiedStage{}, fmt.Errorf("%w: invalid %s: %v", ErrBadOfflineImport, upgradeManifestName, err)
	}
	if manifest.SchemaVersion > upgradeManifestSchema || manifest.SchemaVersion < 1 {
		return verifiedStage{}, fmt.Errorf("%w: %s", ErrBadOfflineImport, locale.Pick(context.Background(),
			fmt.Sprintf("不支持的升级包 schema_version=%d，请先升级当前 STX 到中间版本", manifest.SchemaVersion),
			fmt.Sprintf("unsupported upgrade manifest schema_version=%d, upgrade the current STX first", manifest.SchemaVersion),
		))
	}
	if manifest.BundleKind != "self-upgrade" {
		return verifiedStage{}, fmt.Errorf("%w: bundle_kind must be self-upgrade", ErrBadOfflineImport)
	}
	if _, err := time.Parse(time.RFC3339, manifest.CreatedAt); err != nil {
		return verifiedStage{}, fmt.Errorf("%w: created_at must be UTC RFC3339", ErrBadOfflineImport)
	}
	if err := validateTargetVersion(manifest.Version); err != nil {
		return verifiedStage{}, fmt.Errorf("%w: manifest version is invalid: %v", ErrBadOfflineImport, err)
	}
	version := stxversion.Normalize(manifest.Version)
	if stxversion.Compare(currentVersion, version) >= 0 {
		return verifiedStage{}, ErrAlreadyLatest
	}
	if manifest.OS != runtimeGOOS() || manifest.Arch != runtimeGOARCH() {
		return verifiedStage{}, fmt.Errorf("%w: %s", ErrBadOfflineImport, locale.Pick(context.Background(),
			fmt.Sprintf("升级包平台 %s/%s 与当前运行平台 %s/%s 不匹配", manifest.OS, manifest.Arch, runtimeGOOS(), runtimeGOARCH()),
			fmt.Sprintf("upgrade package platform %s/%s does not match runtime %s/%s", manifest.OS, manifest.Arch, runtimeGOOS(), runtimeGOARCH()),
		))
	}
	if strings.TrimSpace(manifest.MinUpgraderVersion) != "" {
		if err := validateTargetVersion(manifest.MinUpgraderVersion); err != nil {
			return verifiedStage{}, fmt.Errorf("%w: invalid min_upgrader_version: %v", ErrBadOfflineImport, err)
		}
		if stxversion.Compare(currentVersion, manifest.MinUpgraderVersion) < 0 {
			return verifiedStage{}, fmt.Errorf("%w: %s", ErrBadOfflineImport, locale.Pick(context.Background(),
				fmt.Sprintf("此包要求升级器版本至少为 %s，请先升级到中间版本", manifest.MinUpgraderVersion),
				fmt.Sprintf("this package requires upgrader %s, upgrade STX to an intermediate version first", manifest.MinUpgraderVersion),
			))
		}
	}
	if len(manifest.Assets) == 0 {
		return verifiedStage{}, fmt.Errorf("%w: upgrade manifest has no assets", ErrBadOfflineImport)
	}
	assets := make([]AssetState, 0, len(manifest.Assets))
	seenRequired := map[string]bool{}
	for _, item := range manifest.Assets {
		if item.Path == "" || filepath.IsAbs(item.Path) || filepath.Clean(item.Path) != item.Path || item.Path == "." || strings.HasPrefix(item.Path, ".."+string(filepath.Separator)) || strings.ContainsRune(item.Path, '\\') {
			return verifiedStage{}, fmt.Errorf("%w: invalid manifest asset path %q", ErrBadOfflineImport, item.Path)
		}
		if err := validateManifestAssetDeclaration(item); err != nil {
			return verifiedStage{}, err
		}
		if item.Required {
			seenRequired[item.Role] = true
		}
		asset, err := verifyManifestAsset(dir, item, mockMode)
		if err != nil {
			return verifiedStage{}, err
		}
		assets = append(assets, asset)
	}
	for _, role := range []string{"control_plane", "agent", "proxy", "frontend", "bin_script"} {
		if !seenRequired[role] {
			return verifiedStage{}, fmt.Errorf("%w: required asset role %s is missing or optional", ErrBadOfflineImport, role)
		}
	}
	if !seenRequired["preview_sink"] {
		return verifiedStage{}, fmt.Errorf("%w: required asset role preview_sink is missing or optional", ErrBadOfflineImport)
	}
	digest := sha256.Sum256(content)
	return verifiedStage{TargetVersion: version, Assets: assets, ManifestDigest: hex.EncodeToString(digest[:])}, nil
}

func expectedManifestAssetKind(role string) (string, bool) {
	switch role {
	case "control_plane", "agent", "proxy", "preview_sink", "bin_script", "proxy_script":
		return "file", true
	case "frontend":
		return "dir", true
	default:
		return "", false
	}
}

func validateManifestAssetDeclaration(item UpgradeManifestAsset) error {
	if item.Kind != "file" && item.Kind != "dir" {
		return fmt.Errorf("%w: manifest role %s has invalid kind %q for %s", ErrBadOfflineImport, item.Role, item.Kind, item.Path)
	}
	expected, known := expectedManifestAssetKind(item.Role)
	if known && item.Kind != expected {
		return fmt.Errorf("%w: manifest role %s requires kind=%s, got %s for %s", ErrBadOfflineImport, item.Role, expected, item.Kind, item.Path)
	}
	return nil
}

func manifestAssetActualType(info os.FileInfo) string {
	if info.Mode()&os.ModeSymlink != 0 {
		return "symlink"
	}
	if info.IsDir() {
		return "directory"
	}
	if info.Mode().IsRegular() {
		return "file"
	}
	return "special file"
}

func verifyManifestAsset(dir string, item UpgradeManifestAsset, mockMode bool) (AssetState, error) {
	path := filepath.Join(dir, filepath.FromSlash(item.Path))
	info, err := os.Lstat(path)
	if err != nil {
		if item.Required {
			return AssetState{}, fmt.Errorf("%w: %s", ErrBadOfflineImport, locale.Pick(context.Background(),
				fmt.Sprintf("必需资产 %s 缺失", item.Path),
				fmt.Sprintf("required asset %s is missing", item.Path),
			))
		}
		return AssetState{AssetSpec: AssetSpec{ID: item.Role + ":" + item.Path, Name: item.Path, Required: false}, Status: AssetSkipped, Path: path}, nil
	}
	actualType := manifestAssetActualType(info)
	if item.Kind == "file" {
		if !info.Mode().IsRegular() {
			return AssetState{}, fmt.Errorf("%w: manifest role %s expected file, actual %s at %s", ErrBadOfflineImport, item.Role, actualType, item.Path)
		}
		if item.Size <= 0 || strings.TrimSpace(item.Sha256) == "" {
			return AssetState{}, fmt.Errorf("%w: file asset %s must declare sha256 and size", ErrBadOfflineImport, item.Path)
		}
		if info.Size() <= 0 {
			return AssetState{}, fmt.Errorf("%w: manifest role %s expected non-empty file, actual %s at %s", ErrBadOfflineImport, item.Role, actualType, item.Path)
		}
		if item.Size > 0 && info.Size() != item.Size {
			return AssetState{}, fmt.Errorf("%w: asset %s size mismatch", ErrBadOfflineImport, item.Path)
		}
		digest, err := fileSha256(path)
		if err != nil {
			return AssetState{}, fmt.Errorf("%w: hash %s: %v", ErrBadOfflineImport, item.Path, err)
		}
		if item.Sha256 == "" || !strings.EqualFold(digest, item.Sha256) {
			return AssetState{}, fmt.Errorf("%w: %s", ErrBadOfflineImport, locale.Pick(context.Background(),
				fmt.Sprintf("资产 %s 的 SHA-256 不匹配", item.Path),
				fmt.Sprintf("asset %s sha256 mismatch", item.Path),
			))
		}
		if !mockMode && runtimeGOOS() == "linux" && (item.Role == "control_plane" || item.Role == "agent") {
			if err := verifyELFArchitecture(path, runtimeGOARCH()); err != nil {
				return AssetState{}, fmt.Errorf("%w: %s: %v", ErrBadOfflineImport, item.Path, err)
			}
		}
		return AssetState{AssetSpec: AssetSpec{ID: item.Role + ":" + item.Path, Name: item.Path, Required: item.Required}, Status: AssetReady, Size: info.Size(), Path: path, Message: digest}, nil
	}
	if !info.IsDir() {
		return AssetState{}, fmt.Errorf("%w: manifest role %s expected directory, actual %s at %s", ErrBadOfflineImport, item.Role, actualType, item.Path)
	}
	if item.Role == "frontend" {
		entry := filepath.Join(path, "server.js")
		entryInfo, entryErr := os.Stat(entry)
		if entryErr != nil || !entryInfo.Mode().IsRegular() || entryInfo.Size() == 0 {
			return AssetState{}, fmt.Errorf("%w: frontend/server.js is missing or empty", ErrBadOfflineImport)
		}
	}
	return AssetState{AssetSpec: AssetSpec{ID: item.Role + ":" + item.Path, Name: item.Path, Required: item.Required}, Status: AssetReady, Size: info.Size(), Path: path}, nil
}

func verifyLegacyStage(dir, currentVersion string, mockMode bool) (verifiedStage, error) {
	info, err := readBuildInfo(filepath.Join(dir, "BUILD_INFO"))
	if err != nil {
		return verifiedStage{}, fmt.Errorf("%w: legacy package requires BUILD_INFO: %v", ErrBadOfflineImport, err)
	}
	if err := validateTargetVersion(info.version); err != nil {
		return verifiedStage{}, fmt.Errorf("%w: invalid BUILD_INFO version: %v", ErrBadOfflineImport, err)
	}
	version := stxversion.Normalize(info.version)
	if stxversion.Compare(currentVersion, version) >= 0 {
		return verifiedStage{}, ErrAlreadyLatest
	}
	if info.arch != runtimeGOARCH() {
		return verifiedStage{}, fmt.Errorf("%w: legacy package arch %s does not match runtime %s", ErrBadOfflineImport, info.arch, runtimeGOARCH())
	}
	assets := make([]AssetState, 0)
	addFile := func(role, path string, required bool, elf bool) error {
		full := filepath.Join(dir, filepath.FromSlash(path))
		fi, statErr := os.Lstat(full)
		if statErr != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 {
			if required {
				return fmt.Errorf("%w: required legacy asset %s is missing", ErrBadOfflineImport, path)
			}
			return nil
		}
		digest, hashErr := fileSha256(full)
		if hashErr != nil {
			return hashErr
		}
		if elf && !mockMode && runtimeGOOS() == "linux" {
			if elfErr := verifyELFArchitecture(full, runtimeGOARCH()); elfErr != nil {
				return fmt.Errorf("%w: %s: %v", ErrBadOfflineImport, path, elfErr)
			}
		}
		assets = append(assets, AssetState{AssetSpec: AssetSpec{ID: role + ":" + path, Name: path, Required: required}, Status: AssetReady, Size: fi.Size(), Path: full, Message: digest})
		return nil
	}
	if err := addFile("control_plane", "stx", true, true); err != nil {
		return verifiedStage{}, err
	}
	agentPath := filepath.ToSlash(filepath.Join("lib", "agent", "stx-agent-linux-"+runtimeGOARCH()))
	if err := addFile("agent", agentPath, true, true); err != nil {
		return verifiedStage{}, err
	}
	proxyFound := false
	for _, name := range []string{"stx-java-proxy-v2.jar", "stx-java-proxy-v3.jar"} {
		path := filepath.ToSlash(filepath.Join("lib", name))
		full := filepath.Join(dir, filepath.FromSlash(path))
		if _, statErr := os.Stat(full); statErr == nil {
			if err := addFile("proxy", path, true, false); err != nil {
				return verifiedStage{}, err
			}
			proxyFound = true
		}
	}
	if !proxyFound {
		return verifiedStage{}, fmt.Errorf("%w: required proxy asset is missing", ErrBadOfflineImport)
	}
	previewFound := false
	entries, _ := os.ReadDir(filepath.Join(dir, "lib"))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "stx-preview-sink") || !strings.HasSuffix(entry.Name(), ".jar") {
			continue
		}
		path := filepath.ToSlash(filepath.Join("lib", entry.Name()))
		if err := addFile("preview_sink", path, true, false); err != nil {
			return verifiedStage{}, err
		}
		previewFound = true
	}
	if !previewFound {
		return verifiedStage{}, fmt.Errorf("%w: required preview sink asset is missing", ErrBadOfflineImport)
	}
	frontendPath := filepath.Join(dir, "frontend")
	frontendInfo, frontendErr := os.Lstat(frontendPath)
	if frontendErr != nil || !frontendInfo.IsDir() || func() bool {
		fi, e := os.Lstat(filepath.Join(frontendPath, "server.js"))
		return e != nil || !fi.Mode().IsRegular() || fi.Size() == 0
	}() {
		return verifiedStage{}, fmt.Errorf("%w: required frontend/server.js is missing", ErrBadOfflineImport)
	}
	assets = append(assets, AssetState{AssetSpec: AssetSpec{ID: "frontend:frontend", Name: "frontend", Required: true}, Status: AssetReady, Path: frontendPath})
	for _, name := range []string{"start.sh", "stop.sh", "status.sh"} {
		path := filepath.ToSlash(filepath.Join("bin", name))
		if err := addFile("bin_script", path, true, false); err != nil {
			return verifiedStage{}, err
		}
	}
	proxyScript := filepath.Join(dir, "scripts", "stx-java-proxy.sh")
	if _, statErr := os.Stat(proxyScript); statErr == nil {
		if err := addFile("proxy_script", "scripts/stx-java-proxy.sh", true, false); err != nil {
			return verifiedStage{}, err
		}
	}
	return verifiedStage{TargetVersion: version, Assets: assets}, nil
}

func isOfflineInstallBundle(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "install.sh")); err == nil {
		return true
	}
	if fi, err := os.Stat(filepath.Join(dir, "packages")); err == nil && fi.IsDir() {
		return true
	}
	content, err := os.ReadFile(filepath.Join(dir, "MANIFEST.json"))
	if err != nil {
		return false
	}
	var payload map[string]any
	if json.Unmarshal(content, &payload) != nil {
		return false
	}
	_, variant := payload["variant"]
	_, glibc := payload["min_glibc"]
	_, node := payload["node_package"]
	kind, _ := payload["bundle_kind"].(string)
	return (variant || glibc || node) && kind != "self-upgrade"
}

func readBuildInfo(path string) (struct{ version, arch string }, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return struct{ version, arch string }{}, err
	}
	return readBuildInfoContent(content)
}

func readBuildInfoContent(content []byte) (struct{ version, arch string }, error) {
	var result struct{ version, arch string }
	for _, line := range strings.Split(string(content), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "=", 2)
		if len(parts) != 2 {
			continue
		}
		switch parts[0] {
		case "version":
			result.version = strings.TrimSpace(parts[1])
		case "arch":
			result.arch = strings.TrimSpace(parts[1])
		}
	}
	if result.version == "" || result.arch == "" {
		return result, fmt.Errorf("version or arch is missing")
	}
	return result, nil
}

func fileSha256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyELFArchitecture(path, arch string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	header := make([]byte, 20)
	if _, err := io.ReadFull(file, header); err != nil {
		return fmt.Errorf("invalid ELF header")
	}
	if string(header[:4]) != "\x7fELF" {
		return fmt.Errorf("file is not an ELF binary")
	}
	machine := uint16(header[18]) | uint16(header[19])<<8
	want := uint16(0)
	switch arch {
	case "amd64":
		want = 62
	case "arm64":
		want = 183
	default:
		return fmt.Errorf("unsupported architecture %s", arch)
	}
	if machine != want {
		return fmt.Errorf("ELF machine %d does not match %s", machine, arch)
	}
	return nil
}

func writeStagedState(dir string, stage verifiedStage, mode string, stagedAt time.Time) error {
	state := stagedState{SchemaVersion: 1, TargetVersion: stage.TargetVersion, Mode: mode, StagedAt: stagedAt, ManifestDigest: stage.ManifestDigest}
	for _, asset := range stage.Assets {
		if asset.Status != AssetReady || asset.Path == "" {
			continue
		}
		digest := asset.Message
		if digest == "" && asset.Size > 0 {
			if fi, err := os.Stat(asset.Path); err == nil && fi.Mode().IsRegular() {
				digest, _ = fileSha256(asset.Path)
			}
		}
		state.Assets = append(state.Assets, stagedStateAsset{Path: filepath.ToSlash(strings.TrimPrefix(asset.Path, dir+string(filepath.Separator))), Size: asset.Size, Sha256: digest, Required: asset.Required})
	}
	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".staged-state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, stagedStateName)); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func replaceStagedVersion(stagingRoot, target, archivePath, mode string, mockMode bool) (verifiedStage, error) {
	targetDir := filepath.Join(stagingRoot, "v"+stxversion.Normalize(target))
	tmpDir := filepath.Join(stagingRoot, ".tmp-stage-"+uuid.NewString())
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return verifiedStage{}, err
	}
	keepTemp := true
	defer func() {
		if keepTemp {
			_ = os.RemoveAll(tmpDir)
		}
	}()
	if err := unpackTarGz(archivePath, tmpDir); err != nil {
		return verifiedStage{}, fmt.Errorf("%w: unpack failed: %v", ErrBadOfflineImport, err)
	}
	verified, err := verifyStagedUpgradeDir(tmpDir, stxversion.Current().Version, mockMode)
	if err != nil {
		return verifiedStage{}, err
	}
	if verified.TargetVersion != stxversion.Normalize(target) {
		return verifiedStage{}, fmt.Errorf("%w: requested target version %s does not match package version %s", ErrBadOfflineImport, target, verified.TargetVersion)
	}

	stagedAt := time.Now().UTC()
	if err := writeStagedState(tmpDir, verified, mode, stagedAt); err != nil {
		return verifiedStage{}, err
	}
	backupDir := targetDir + ".backup-" + uuid.NewString()
	oldMoved := false
	if _, err := os.Lstat(targetDir); err == nil {
		if err := renameStagedPath(targetDir, backupDir); err != nil {
			return verifiedStage{}, err
		}
		oldMoved = true
	} else if !os.IsNotExist(err) {
		return verifiedStage{}, err
	}
	if err := renameStagedPath(tmpDir, targetDir); err != nil {
		if oldMoved {
			_ = renameStagedPath(backupDir, targetDir)
		}
		return verifiedStage{}, err
	}
	keepTemp = false
	if err := syncDirectory(stagingRoot); err != nil {
		_ = os.RemoveAll(targetDir)
		if oldMoved {
			_ = renameStagedPath(backupDir, targetDir)
		}
		return verifiedStage{}, err
	}
	if oldMoved {
		_ = os.RemoveAll(backupDir)
	}
	for i := range verified.Assets {
		verified.Assets[i].Path = filepath.Join(targetDir, strings.TrimPrefix(verified.Assets[i].Path, tmpDir+string(filepath.Separator)))
	}
	return verified, nil
}

func restoreStagedFromDisk(root, currentVersion string) (verifiedStage, time.Time, string, string, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return verifiedStage{}, time.Time{}, "", "", false
	}
	var best verifiedStage
	var bestTime time.Time
	bestTarget := ""
	bestMode := ModeOffline
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "v") {
			continue
		}
		target := strings.TrimPrefix(entry.Name(), "v")
		if validateTargetVersion(target) != nil || stxversion.Compare(currentVersion, target) >= 0 {
			continue
		}
		statePath := filepath.Join(root, entry.Name(), stagedStateName)
		var state stagedState
		if err := readJSONFile(statePath, &state); err != nil || state.SchemaVersion != 1 || state.TargetVersion == "" || state.Mode == "" || state.StagedAt.IsZero() || stxversion.Normalize(state.TargetVersion) != stxversion.Normalize(target) {
			continue
		}
		verified, err := verifyStagedUpgradeDir(filepath.Join(root, entry.Name()), currentVersion, false)
		if err != nil || verified.TargetVersion != stxversion.Normalize(target) {
			continue
		}
		if !strings.EqualFold(state.ManifestDigest, verified.ManifestDigest) || !stagedStateMatches(filepath.Join(root, entry.Name()), state, verified) {
			continue
		}
		if !bestTime.IsZero() && !state.StagedAt.After(bestTime) {
			continue
		}
		best, bestTime, bestTarget, bestMode = verified, state.StagedAt, target, state.Mode
		if bestMode == "" {
			bestMode = ModeOffline
		}
	}
	return best, bestTime, bestTarget, bestMode, bestTarget != ""
}

func stagedStateMatches(dir string, state stagedState, verified verifiedStage) bool {
	expected := make(map[string]stagedStateAsset, len(verified.Assets))
	for _, asset := range verified.Assets {
		if asset.Status != AssetReady || asset.Path == "" {
			continue
		}
		relative := filepath.ToSlash(strings.TrimPrefix(asset.Path, dir+string(filepath.Separator)))
		if relative == asset.Path || relative == "" || strings.HasPrefix(relative, "../") {
			return false
		}
		if _, exists := expected[relative]; exists {
			return false
		}
		expected[relative] = stagedStateAsset{Path: relative, Size: asset.Size, Sha256: asset.Message, Required: asset.Required}
	}
	if len(state.Assets) != len(expected) {
		return false
	}
	matched := make(map[string]struct{}, len(state.Assets))
	for _, actual := range state.Assets {
		if _, exists := matched[actual.Path]; exists {
			return false
		}
		matched[actual.Path] = struct{}{}
		want, ok := expected[actual.Path]
		if !ok || actual.Required != want.Required || !strings.EqualFold(actual.Sha256, want.Sha256) {
			return false
		}
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(actual.Path)))
		if err != nil {
			return false
		}
		if info.IsDir() {
			continue
		}
		if !info.Mode().IsRegular() || actual.Size != want.Size || info.Size() != actual.Size {
			return false
		}
	}
	return true
}

func archiveContainsUpgradeManifest(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return false
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return false
		}
		if err != nil {
			return false
		}
		if filepath.Base(filepath.Clean(hdr.Name)) == upgradeManifestName && isArchiveMetadataPath(hdr.Name) {
			return true
		}
	}
}
