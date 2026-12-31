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
	"errors"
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
	"github.com/LeonYoah/stx/internal/seatunnel"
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

func resolveProxyJarDir(installDirs ...string) string {
	return firstJarDir(proxyLibDirs(installDirs...), func(name string) bool {
		return name == "stx-java-proxy.jar" || strings.HasPrefix(name, "stx-java-proxy-") && strings.HasSuffix(name, ".jar")
	})
}

func firstJarDir(dirs []string, matches func(string) bool) string {
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !matches(entry.Name()) {
				continue
			}
			if info, err := os.Stat(filepath.Join(dir, entry.Name())); err == nil && info.Mode().IsRegular() {
				if abs, err := filepath.Abs(dir); err == nil {
					return abs
				}
			}
		}
	}
	return ""
}

func resolvePreviewSinkInstallDir(dirs []string) string {
	if existing := firstJarDir(dirs, seatunnel.IsPreviewSinkJarName); existing != "" {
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

func proxyJarDestinations(targetDir, base string, dirs, running []string) ([]string, error) {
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
	for _, dir := range dirs {
		dst := filepath.Join(dir, base)
		info, err := os.Stat(dst)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			add(dst)
		}
	}
	for _, jar := range running {
		if filepath.Base(jar) == base {
			add(jar)
		}
	}
	return out, nil
}

type proxyJarChange struct {
	dst          string
	backedUp     bool
	backupSHA    string
	installedSHA string
}

type proxyJarUpdate struct {
	id      string
	changes []proxyJarChange
}

func (u *proxyJarUpdate) restore(result *proxyJarUpdateResult) error {
	var errs []error
	for i := len(u.changes) - 1; i >= 0; i-- {
		change := u.changes[i]
		if err := change.restore(); err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", change.dst, err))
			continue
		}
		result.Restored = append(result.Restored, change.dst)
		u.changes = append(u.changes[:i], u.changes[i+1:]...)
	}
	return errors.Join(errs...)
}

func (c proxyJarChange) restore() error {
	sum, err := sha256File(c.dst)
	if err != nil {
		return err
	}
	if sum != c.installedSHA {
		return errors.New("support jar changed since update")
	}
	if !c.backedUp {
		return os.Remove(c.dst)
	}
	backup := c.dst + ".bak"
	sum, err = sha256File(backup)
	if err != nil {
		return err
	}
	if sum != c.backupSHA {
		return errors.New("backup changed since update")
	}
	return selfupdate.OverwriteFile(backup, c.dst, 0o644)
}

func (a *Agent) handleAgentUpdateProxyJars(ctx context.Context, cmd *pb.CommandRequest) (*pb.CommandResponse, error) {
	a.proxyJarMu.Lock()
	defer a.proxyJarMu.Unlock()
	jars := splitCSV(cmd.Parameters["jar_paths"])
	if len(jars) == 0 {
		err := fmt.Errorf("jar_paths is required")
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}
	installDirs := a.proxyInstallDirs(cmd)
	running := proxyRunningJarsFn(ctx, installDirs)
	dirs := proxyLibDirs(installDirs...)
	result := proxyJarUpdateResult{TargetDir: resolveProxyJarDir(installDirs...)}
	if result.TargetDir == "" && len(running) > 0 {
		result.TargetDir = filepath.Dir(running[0])
	}
	update := proxyJarUpdate{id: cmd.Parameters["jar_update_id"]}
	if update.id == "" || update.id != a.proxyJarUpdate.id {
		a.proxyJarUpdate = proxyJarUpdate{}
	}
	hasProxyInstallation := result.TargetDir != "" || len(running) > 0
	if !hasProxyInstallation {
		previewOnly := make([]string, 0, len(jars))
		for _, src := range jars {
			if seatunnel.IsPreviewSinkJarName(filepath.Base(src)) {
				previewOnly = append(previewOnly, src)
			}
		}
		if len(previewOnly) == 0 {
			result.Skipped = true
			result.Reason = "no stx-java-proxy installation found on this node"
			out, _ := json.Marshal(result)
			return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
		}
		fallbackDir := resolvePreviewSinkInstallDir(dirs)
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

	undo := func() error { return update.restore(&result) }
	defer func() {
		if len(update.changes) > 0 {
			a.proxyJarUpdate = update
		}
	}()
	fail := func(err error) (*pb.CommandResponse, error) {
		err = errors.Join(err, undo())
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}
	seen := make(map[string]bool)
	updatedProxy := false
	for _, src := range jars {
		base := filepath.Base(src)
		if !isManagedSupportJarName(base) || seen[base] {
			return fail(fmt.Errorf("unexpected or duplicate support jar name %q", base))
		}
		seen[base] = true
		srcHash, err := sha256File(src)
		if err != nil {
			return fail(err)
		}
		destinations, err := proxyJarDestinations(result.TargetDir, base, dirs, running)
		if err != nil {
			return fail(err)
		}
		for _, dst := range destinations {
			dstHash, hashErr := sha256File(dst)
			if hashErr == nil && dstHash == srcHash {
				continue
			}
			if hashErr != nil && !os.IsNotExist(hashErr) {
				return fail(hashErr)
			}
			backedUp, err := selfupdate.ReplaceFileWithBackup(src, dst, 0o644)
			if err != nil {
				return fail(fmt.Errorf("update %s: %w", dst, err))
			}
			change := proxyJarChange{dst: dst, backedUp: backedUp, backupSHA: dstHash, installedSHA: srcHash}
			if backedUp {
				result.BackedUp = append(result.BackedUp, dst+".bak")
			}
			update.changes = append(update.changes, change)
			result.Updated = append(result.Updated, dst)
			if strings.HasPrefix(base, "stx-java-proxy-") {
				updatedProxy = true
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

func isManagedSupportJarName(base string) bool {
	if !strings.HasSuffix(base, ".jar") {
		return false
	}
	if seatunnel.IsPreviewSinkJarName(base) {
		return true
	}
	return strings.HasPrefix(base, "stx-java-proxy-")
}

func (a *Agent) handleAgentRollbackProxyJars(ctx context.Context, cmd *pb.CommandRequest) (*pb.CommandResponse, error) {
	a.proxyJarMu.Lock()
	defer a.proxyJarMu.Unlock()
	result := proxyJarUpdateResult{}
	if a.proxyJarUpdate.id != cmd.Parameters["jar_update_id"] || len(a.proxyJarUpdate.changes) == 0 {
		result.Skipped = true
		result.Reason = "no matching support jar update to restore"
	} else {
		result.TargetDir = filepath.Dir(a.proxyJarUpdate.changes[0].dst)
		if err := a.proxyJarUpdate.restore(&result); err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		for _, dst := range result.Restored {
			if !seatunnel.IsPreviewSinkJarName(filepath.Base(dst)) {
				result.Restarts = proxyRestartFn(ctx, a.proxyInstallDirs(cmd), nil)
				break
			}
		}
	}
	out, _ := json.Marshal(result)
	return executor.CreateSuccessResponse(cmd.CommandId, string(out)), nil
}

func stxversionVersion() string { return stxversion.Version }
