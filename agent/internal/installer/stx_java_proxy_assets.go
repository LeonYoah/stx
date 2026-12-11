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
	"context"
	"fmt"
	"io"
	"net/http"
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
	for _, candidate := range seatunnelmeta.PreviewSinkJarCandidates(seatunnelVersion) {
		dest := filepath.Join(libDir, candidate)
		if fileExists(dest) {
			continue
		}
		localCandidates := []string{
			filepath.Join(stxJavaProxyControlPlaneLibDir, candidate),
			filepath.Join("/opt/stx/default-lib", candidate),
			filepath.Join(installDir, "lib", candidate),
		}
		if copied := copyFirstExistingFile(localCandidates, dest); copied {
			logger.InfoF(ctx, "[stx-preview-sink] staged optional jar from local path to %s", dest)
			continue
		}
		if assetBase == "" {
			continue
		}
		if err := downloadSTXJavaProxyAsset(ctx, assetBase+"/"+candidate, dest); err != nil {
			logger.WarnF(ctx, "[stx-preview-sink] optional jar %s unavailable: %v", candidate, err)
			continue
		}
		logger.InfoF(ctx, "[stx-preview-sink] downloaded optional jar to %s", dest)
	}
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
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

func downloadSTXJavaProxyAsset(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
		return fmt.Errorf("GET %s -> %d: %s", url, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	tmp := dest + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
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
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
