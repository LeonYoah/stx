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
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LeonYoah/stx/agent/internal/logger"
	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
)

const (
	stxJavaProxyAssetBaseEnvVar        = "STX_JAVA_PROXY_ASSET_BASE"
	stxJavaProxyControlPlaneLibDir     = "/opt/stx/lib"
	stxJavaProxyControlPlaneScriptsDir = "/opt/stx/scripts"
)

var stxJavaProxyAssetHTTPClient = &http.Client{Timeout: 60 * time.Second}

func DefaultSTXJavaProxyLibDir() string {
	return filepath.Join(resolveSTXJavaProxyHome(""), "lib")
}

func EnsureSTXJavaProxySupportAssets(ctx context.Context, installDir, seatunnelVersion, assetBaseURL string) error {
	home := resolveSTXJavaProxyHome(installDir)
	scriptName := seatunnelmeta.STXJavaProxyScriptFileName
	jarName := seatunnelmeta.STXJavaProxyJarFileName(seatunnelVersion)
	scriptDest := filepath.Join(home, "scripts", scriptName)
	jarDest := filepath.Join(home, "lib", jarName)

	if err := os.MkdirAll(filepath.Dir(scriptDest), 0o755); err != nil {
		return fmt.Errorf("create stx-java-proxy scripts dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(jarDest), 0o755); err != nil {
		return fmt.Errorf("create stx-java-proxy lib dir: %w", err)
	}

	base := strings.TrimRight(strings.TrimSpace(assetBaseURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv(stxJavaProxyAssetBaseEnvVar)), "/")
	}

	if !fileExists(scriptDest) {
		if copied := copyFirstExistingFile([]string{
			filepath.Join(stxJavaProxyControlPlaneScriptsDir, scriptName),
			filepath.Join(installDir, "scripts", scriptName),
			filepath.Join(installDir, "bin", scriptName),
		}, scriptDest); copied {
			_ = os.Chmod(scriptDest, 0o755)
			logger.InfoF(ctx, "[stx-java-proxy] staged launcher script from local path to %s", scriptDest)
		} else if base != "" {
			if err := downloadSTXJavaProxyAsset(ctx, base+"/"+scriptName, scriptDest); err != nil {
				logger.WarnF(ctx, "[stx-java-proxy] download optional launcher script failed (direct Java launch unaffected): %v", err)
			} else {
				_ = os.Chmod(scriptDest, 0o755)
				logger.InfoF(ctx, "[stx-java-proxy] downloaded launcher script to %s", scriptDest)
			}
		}
	}

	if !fileExists(jarDest) {
		localJarCandidates := []string{
			filepath.Join(stxJavaProxyControlPlaneLibDir, jarName),
			filepath.Join("/opt/stx/default-lib", jarName),
			filepath.Join(installDir, "lib", jarName),
		}
		if copied := copyFirstExistingFile(localJarCandidates, jarDest); copied {
			logger.InfoF(ctx, "[stx-java-proxy] staged jar from local path to %s", jarDest)
		} else if base != "" {
			epoch := seatunnelmeta.ProxyEpochForVersion(seatunnelVersion)
			urls := []string{
				base + "/" + jarName,
				base + "/stx-java-proxy.jar?version=" + epoch,
			}
			var lastErr error
			for _, u := range urls {
				if err := downloadSTXJavaProxyAsset(ctx, u, jarDest); err != nil {
					lastErr = err
					continue
				}
				lastErr = nil
				break
			}
			if lastErr != nil {
				return fmt.Errorf("download stx-java-proxy jar: %w", lastErr)
			}
			logger.InfoF(ctx, "[stx-java-proxy] downloaded jar to %s", jarDest)
		}
	}

	if !fileExists(jarDest) {
		return fmt.Errorf("stx-java-proxy jar %s is unavailable under %s", jarName, filepath.Dir(jarDest))
	}

	ensureOptionalPreviewSinkAssets(ctx, installDir, filepath.Dir(jarDest), seatunnelVersion, base)
	return nil
}

func ensureOptionalPreviewSinkAssets(ctx context.Context, installDir, libDir, seatunnelVersion, assetBase string) {
	candidates := seatunnelmeta.PreviewSinkJarCandidates(seatunnelVersion)
	for _, candidate := range candidates {
		if isValidZipFile(filepath.Join(libDir, candidate)) {
			return
		}
	}
	for _, candidate := range candidates {
		dest := filepath.Join(libDir, candidate)
		localCandidates := []string{
			filepath.Join(stxJavaProxyControlPlaneLibDir, candidate),
			filepath.Join("/opt/stx/default-lib", candidate),
			filepath.Join(installDir, "lib", candidate),
		}
		if copied := copyFirstValidZipFile(localCandidates, dest); copied {
			logger.InfoF(ctx, "[stx-preview-sink] staged optional jar from local path to %s", dest)
			return
		}
	}
	if assetBase == "" {
		return
	}
	dest := filepath.Join(libDir, seatunnelmeta.PreviewSinkDefaultJarName)
	downloadURL := assetBase + "/" + seatunnelmeta.PreviewSinkDefaultJarName
	if trimmedVer := strings.TrimSpace(seatunnelVersion); trimmedVer != "" {
		downloadURL += "?version=" + url.QueryEscape(trimmedVer)
	}
	if err := downloadSTXJavaProxyAsset(ctx, downloadURL, dest); err != nil {
		logger.WarnF(ctx, "[stx-preview-sink] optional jar unavailable: %v", err)
		return
	}
	if !isValidZipFile(dest) {
		_ = os.Remove(dest)
		logger.WarnF(ctx, "[stx-preview-sink] downloaded optional jar is not a valid zip archive, removed %s", dest)
		return
	}
	logger.InfoF(ctx, "[stx-preview-sink] downloaded optional jar to %s", dest)
}

func isValidZipFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	_ = reader.Close()
	return true
}

func copyFirstValidZipFile(candidates []string, dest string) bool {
	for _, src := range candidates {
		if !isValidZipFile(src) {
			continue
		}
		if err := copyFileContents(src, dest); err != nil {
			continue
		}
		return true
	}
	return false
}

func copyFirstExistingFile(candidates []string, dest string) bool {
	for _, src := range candidates {
		if !fileExists(src) {
			continue
		}
		if err := copyFileContents(src, dest); err != nil {
			continue
		}
		return true
	}
	return false
}

func copyFileContents(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dest), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func downloadSTXJavaProxyAsset(ctx context.Context, assetURL, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return err
	}
	resp, err := stxJavaProxyAssetHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET %s -> %d: %s", assetURL, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	out, err := os.CreateTemp(filepath.Dir(dest), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	_, copyErr := io.Copy(out, resp.Body)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
