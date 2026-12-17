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

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	pb "github.com/LeonYoah/stx/agent"
	"github.com/LeonYoah/stx/agent/internal/executor"
	"github.com/LeonYoah/stx/agent/internal/installer"
	"github.com/LeonYoah/stx/agent/internal/logger"
	"github.com/LeonYoah/stx/agent/internal/selfupdate"
	stxversion "github.com/LeonYoah/stx/internal/version"
)

const (
	subCommandAgentSelfUpdate        = "agent_self_update"
	subCommandAgentSelfRollback      = "agent_self_rollback"
	subCommandAgentUpdateProxyJars   = "agent_update_proxy_jars"
	subCommandAgentRollbackProxyJars = "agent_rollback_proxy_jars"
)

var (
	selfUpdateRestartDelay = 2 * time.Second

	selfUpdateApply          = selfupdate.Apply
	selfUpdateRestart        = selfupdate.Restart
	selfUpdateRollback       = selfupdate.RollbackAndRestart
	selfUpdateRestore        = selfupdate.RestoreFile
	selfUpdateHasBak         = selfupdate.HasBackup
	proxyLibDirs             = installer.STXJavaProxyLibDirs
	previewSinkDefaultLibDir = installer.DefaultSTXJavaProxyLibDir
	proxyRestartFn           = installer.RestartRunningSTXJavaProxies
	proxyRunningJarsFn       = installer.RunningSTXJavaProxyJars
	scheduleAfter            = func(d time.Duration, fn func()) { time.AfterFunc(d, fn) }
)

func (a *Agent) markRegistered() {
	if a.registeredCh == nil {
		return
	}
	a.registeredOnce.Do(func() { close(a.registeredCh) })
}

func (a *Agent) handleAgentSelfUpgradeCommand(ctx context.Context, subCommand string, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	switch subCommand {
	case subCommandAgentSelfUpdate:
		return a.handleAgentSelfUpdate(ctx, cmd, reporter)
	case subCommandAgentSelfRollback:
		return a.handleAgentSelfRollback(ctx, cmd)
	case subCommandAgentRollbackProxyJars:
		return a.handleAgentRollbackProxyJars(ctx, cmd)
	default:
		return a.handleAgentUpdateProxyJars(ctx, cmd)
	}
}

func (a *Agent) handleAgentSelfUpdate(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	if !a.selfUpdateMu.TryLock() {
		err := fmt.Errorf("another agent self-update is in progress")
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}
	target := selfupdate.NormalizeVersion(cmd.Parameters["target_version"])
	if target != "" && target == selfupdate.NormalizeVersion(stxversion.Version) {
		a.selfUpdateMu.Unlock()
		out, _ := json.Marshal(map[string]any{"already_current": true, "from_version": stxversion.Version, "to_version": target})
		return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
	}
	if reporter != nil {
		reporter.Report(30, "Verifying new agent binary")
	}
	res, err := selfUpdateApply(ctx, selfupdate.ApplyRequest{
		PackagePath:   cmd.Parameters["package_path"],
		Checksum:      cmd.Parameters["checksum"],
		TargetVersion: target,
	}, stxversion.Version)
	if err != nil {
		a.selfUpdateMu.Unlock()
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}
	logger.InfoF(ctx, "[SelfUpdate] Binary replaced %s -> %s (backup %s), restarting in %s", res.FromVersion, res.ToVersion, res.Backup, selfUpdateRestartDelay)
	scheduleAfter(selfUpdateRestartDelay, func() {
		defer a.selfUpdateMu.Unlock()
		if err := selfUpdateRestart(res); err != nil {
			logger.ErrorF(context.Background(), "[SelfUpdate] exec new binary failed: %v; restoring backup", err)
			if _, rerr := selfUpdateRestore(res.Backup); rerr != nil {
				logger.ErrorF(context.Background(), "[SelfUpdate] restore backup failed: %v", rerr)
			}
		}
	})
	out, _ := json.Marshal(res)
	return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
}

func (a *Agent) handleAgentSelfRollback(ctx context.Context, cmd *pb.CommandRequest) (*pb.CommandResponse, error) {
	if !selfUpdateHasBak() {
		err := selfupdate.ErrNoBackup
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}
	if !a.selfUpdateMu.TryLock() {
		err := fmt.Errorf("another agent self-update is in progress")
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}
	logger.InfoF(ctx, "[SelfUpdate] Rolling back to backup binary in %s", selfUpdateRestartDelay)
	scheduleAfter(selfUpdateRestartDelay, func() {
		defer a.selfUpdateMu.Unlock()
		if err := selfUpdateRollback(""); err != nil {
			logger.ErrorF(context.Background(), "[SelfUpdate] rollback failed: %v", err)
		}
	})
	out, _ := json.Marshal(map[string]any{"from_version": stxversion.Version, "rolling_back": true})
	return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
}

type proxyJarUpdateResult struct {
	TargetDir string                         `json:"target_dir,omitempty"`
	Updated   []string                       `json:"updated,omitempty"`
	BackedUp  []string                       `json:"backed_up,omitempty"`
	Restored  []string                       `json:"restored,omitempty"`
	Skipped   bool                           `json:"skipped,omitempty"`
	Reason    string                         `json:"reason,omitempty"`
	Restarts  []installer.ProxyRestartResult `json:"restarts,omitempty"`
}

func resolveProxyJarDir() string {
	for _, dir := range proxyLibDirs() {
		matches, _ := filepath.Glob(filepath.Join(dir, "stx-java-proxy-*.jar"))
		if len(matches) > 0 {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return ""
}

func resolveExistingPreviewSinkDir() string {
	for _, dir := range proxyLibDirs() {
		matches, _ := filepath.Glob(filepath.Join(dir, "stx-preview-sink*.jar"))
		if len(matches) > 0 {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return ""
}

func resolvePreviewSinkInstallDir() string {
	if existing := resolveExistingPreviewSinkDir(); existing != "" {
		return existing
	}
	dir := strings.TrimSpace(previewSinkDefaultLibDir())
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

func (a *Agent) proxyInstallDirs(cmd *pb.CommandRequest) []string {
	dirs := splitCSV(cmd.Parameters["install_dirs"])
	if a.config != nil && a.config.SeaTunnel.InstallDir != "" {
		dirs = append(dirs, a.config.SeaTunnel.InstallDir)
	}
	return dirs
}

func proxyJarDestinations(targetDir, base string, running []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if targetDir != "" {
		add(filepath.Join(targetDir, base))
	}
	for _, jar := range running {
		if filepath.Base(jar) == base {
			add(jar)
		}
	}
	return out
}

func (a *Agent) handleAgentUpdateProxyJars(ctx context.Context, cmd *pb.CommandRequest) (*pb.CommandResponse, error) {
	jars := splitCSV(cmd.Parameters["jar_paths"])
	if len(jars) == 0 {
		err := fmt.Errorf("jar_paths is required")
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}
	installDirs := a.proxyInstallDirs(cmd)
	running := proxyRunningJarsFn(ctx, installDirs)
	result := proxyJarUpdateResult{TargetDir: resolveProxyJarDir()}
	hasProxyInstallation := result.TargetDir != "" || len(running) > 0
	if !hasProxyInstallation {
		previewOnly := make([]string, 0, len(jars))
		for _, src := range jars {
			if isPreviewSinkJarName(filepath.Base(src)) {
				previewOnly = append(previewOnly, src)
			}
		}
		if len(previewOnly) == 0 {
			result.Skipped = true
			result.Reason = "no stx-java-proxy installation found on this node"
			out, _ := json.Marshal(result)
			return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
		}
		fallbackDir := resolvePreviewSinkInstallDir()
		if fallbackDir == "" {
			result.Skipped = true
			result.Reason = "no stx-java-proxy installation found on this node"
			out, _ := json.Marshal(result)
			return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
		}
		if mkErr := os.MkdirAll(fallbackDir, 0o755); mkErr != nil {
			err := fmt.Errorf("create preview sink dir %s: %w", fallbackDir, mkErr)
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		result.TargetDir = fallbackDir
		jars = previewOnly
	}

	type change struct {
		dst      string
		backedUp bool
	}
	var changes []change
	undo := func() error {
		var firstErr error
		for i := len(changes) - 1; i >= 0; i-- {
			if err := restoreProxyJar(changes[i].dst, changes[i].backedUp); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}
	updatedProxy := false
	for _, src := range jars {
		base := filepath.Base(src)
		if !isManagedSupportJarName(base) {
			_ = undo()
			err := fmt.Errorf("unexpected proxy jar name %q", base)
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		if _, err := os.Stat(src); err != nil {
			_ = undo()
			err = fmt.Errorf("proxy jar not found: %s", src)
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		srcHash, err := sha256File(src)
		if err != nil {
			_ = undo()
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		for _, dst := range proxyJarDestinations(result.TargetDir, base, running) {
			if dstHash, hashErr := sha256File(dst); hashErr == nil && dstHash == srcHash {
				continue
			}
			backedUp, err := selfupdate.ReplaceFileWithBackup(src, dst, 0o644)
			if err != nil {
				_ = undo()
				err = fmt.Errorf("update %s: %v", dst, err)
				return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
			}
			changes = append(changes, change{dst: dst, backedUp: backedUp})
			result.Updated = append(result.Updated, dst)
			if strings.HasPrefix(base, "stx-java-proxy-") {
				updatedProxy = true
			}
			if backedUp {
				result.BackedUp = append(result.BackedUp, dst+".bak")
			}
		}
	}
	if len(result.Updated) == 0 {
		result.Skipped = true
		result.Reason = "all support jars already up to date"
	}
	logger.InfoF(ctx, "[SelfUpdate] Updated %d support jar(s) in %s", len(result.Updated), result.TargetDir)
	if updatedProxy && hasProxyInstallation && cmd.Parameters["restart_running"] == "true" {
		result.Restarts = proxyRestartFn(ctx, installDirs, undo)
	}
	out, _ := json.Marshal(result)
	return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
}

func sha256File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func isPreviewSinkJarName(base string) bool {
	if !strings.HasSuffix(base, ".jar") {
		return false
	}
	return base == "stx-preview-sink.jar" || strings.HasPrefix(base, "stx-preview-sink-")
}

func isManagedSupportJarName(base string) bool {
	if !strings.HasSuffix(base, ".jar") {
		return false
	}
	if isPreviewSinkJarName(base) {
		return true
	}
	return strings.HasPrefix(base, "stx-java-proxy-")
}

func restoreProxyJar(dst string, backedUp bool) error {
	if !backedUp {
		if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return selfupdate.OverwriteFile(dst+".bak", dst, 0o644)
}

func (a *Agent) handleAgentRollbackProxyJars(ctx context.Context, cmd *pb.CommandRequest) (*pb.CommandResponse, error) {
	installDirs := a.proxyInstallDirs(cmd)
	running := proxyRunningJarsFn(ctx, installDirs)
	proxyDir := resolveProxyJarDir()
	hasProxyInstallation := proxyDir != "" || len(running) > 0
	targetDir := proxyDir
	if targetDir == "" {
		targetDir = resolveExistingPreviewSinkDir()
	}
	result := proxyJarUpdateResult{TargetDir: targetDir}
	var candidates []string
	if result.TargetDir != "" {
		for _, pattern := range []string{"stx-java-proxy-*.jar", "stx-preview-sink*.jar"} {
			matches, _ := filepath.Glob(filepath.Join(result.TargetDir, pattern))
			candidates = append(candidates, matches...)
		}
	}
	candidates = append(candidates, running...)
	seen := map[string]bool{}
	for _, jar := range candidates {
		if seen[jar] {
			continue
		}
		seen[jar] = true
		if fi, err := os.Stat(jar + ".bak"); err != nil || fi.Size() == 0 {
			continue
		}
		if err := restoreProxyJar(jar, true); err != nil {
			err = fmt.Errorf("restore %s: %v", jar, err)
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		result.Restored = append(result.Restored, jar)
	}
	if len(result.Restored) == 0 {
		result.Skipped = true
		result.Reason = "no proxy jar backup on this node"
	} else if hasProxyInstallation {
		result.Restarts = proxyRestartFn(ctx, installDirs, nil)
	}
	out, _ := json.Marshal(result)
	return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
}

func stxversionVersion() string { return stxversion.Version }
