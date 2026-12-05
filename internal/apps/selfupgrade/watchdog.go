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
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	stxversion "github.com/LeonYoah/stx/internal/version"
	"go.uber.org/zap"
)

func RunRestartWatchdog(planPath string) error {
	planPath = absPath(planPath)
	var plan restartPlan
	if err := readJSONFile(planPath, &plan); err != nil {
		return fmt.Errorf("read restart plan: %w", err)
	}
	absolutizeRestartPlan(&plan)
	ctx := logger.WithFields(context.Background(),
		zap.String("task_id", plan.TaskID),
		zap.String("from_version", plan.FromVersion),
		zap.String("target_version", plan.TargetVersion),
		zap.String("strategy", plan.Strategy.Kind),
	)
	res := watchdogRun(ctx, &plan)
	res.At = time.Now().UTC()
	if res.Status == restartOutcomeSucceeded {
		logger.Info(ctx, "self-upgrade watchdog finished",
			zap.String("status", res.Status),
			zap.Int("new_pid", res.ControlPlane.NewPID),
		)
	} else {
		logger.Warn(ctx, "self-upgrade watchdog finished",
			zap.String("status", res.Status),
			zap.String("reason", res.Reason),
			zap.Int("new_pid", res.ControlPlane.NewPID),
		)
	}
	return writeJSONFile(plan.ResultPath, res)
}

func watchdogRun(ctx context.Context, plan *restartPlan) restartResult {
	cp := ProcessRestart{Component: "control_plane", Strategy: plan.Strategy.Kind, OldPID: plan.OldPID, Status: RestartRunning}
	standalone := plan.Strategy.Kind == RestartStrategyStandalone
	timeout := time.Duration(plan.TimeoutSeconds) * time.Second

	if !waitProcessExit(plan.OldPID, oldProcessExitTimeout) {
		if !standalone {
			cp.Status = RestartFailed
			cp.Message = locale.Pick(ctx, fmt.Sprintf("%s 未在 %s 内重启控制面", plan.Strategy.Kind, oldProcessExitTimeout), fmt.Sprintf("%s did not restart the control plane within %s", plan.Strategy.Kind, oldProcessExitTimeout))
			if fp := plan.Frontend; fp != nil && fp.Swapped {
				restoreSwappedFrontendDir(fp.AppDir)
			}
			if fs := plan.FrontendSwap; fs != nil && fs.Swapped {
				restoreSwappedFrontendDir(fs.AppDir)
			}
			return restartResult{Status: restartOutcomeFailed, Reason: cp.Message, ControlPlane: cp}
		}
		_ = syscall.Kill(plan.OldPID, syscall.SIGTERM)
		if !waitProcessExit(plan.OldPID, 10*time.Second) {
			_ = syscall.Kill(plan.OldPID, syscall.SIGKILL)
			waitProcessExit(plan.OldPID, 5*time.Second)
		}
	}

	newPID, err := startControlPlane(plan, false)
	if err == nil {
		newPID, err = waitControlPlaneReady(ctx, plan, newPID, plan.TargetVersion, timeout)
	}
	if err == nil {
		cp.Status, cp.NewPID = RestartSucceeded, newPID
		cp.Message = locale.Pick(ctx, fmt.Sprintf("控制面已以 %s 重启", plan.TargetVersion), fmt.Sprintf("control plane restarted on %s (pid %d → %d)", plan.TargetVersion, plan.OldPID, newPID))
		res := restartResult{Status: restartOutcomeSucceeded, ControlPlane: cp}
		if plan.Frontend != nil {
			fr := restartFrontend(ctx, plan)
			res.Frontend = &fr
		} else if fs := plan.FrontendSwap; fs != nil && fs.Swapped {
			res.Frontend = &ProcessRestart{Component: "frontend", Status: RestartSucceeded,
				Message: locale.Pick(ctx, "前端文件已替换（未检测到运行中的前端进程）", "frontend files replaced (no running frontend detected)")}
		}
		return res
	}

	reason := err.Error()
	logger.Warn(ctx, "self-upgrade watchdog rolling back control plane",
		zap.String("reason", reason),
	)
	if standalone && newPID > 0 && processAlive(newPID) {
		_ = syscall.Kill(newPID, syscall.SIGTERM)
		if !waitProcessExit(newPID, 10*time.Second) {
			_ = syscall.Kill(newPID, syscall.SIGKILL)
			waitProcessExit(newPID, 5*time.Second)
		}
	}
	if fp := plan.Frontend; fp != nil && fp.Swapped {
		restoreSwappedFrontendDir(fp.AppDir)
	}
	if fs := plan.FrontendSwap; fs != nil && fs.Swapped {
		restoreSwappedFrontendDir(fs.AppDir)
	}
	if rerr := restoreBinary(plan.Backup, plan.Executable); rerr != nil {
		logger.Error(ctx, "self-upgrade watchdog failed to restore backup binary", zap.Error(rerr))
		cp.Status = RestartFailed
		cp.Message = locale.Pick(ctx, fmt.Sprintf("新控制面失败（%s）且恢复备份失败: %v", reason, rerr), fmt.Sprintf("new control plane failed (%s) and restoring the backup failed: %v", reason, rerr))
		return restartResult{Status: restartOutcomeFailed, Reason: cp.Message, ControlPlane: cp}
	}
	_ = os.Remove(plan.ReadyPath)
	oldPID, err := startControlPlane(plan, true)
	if err == nil {
		oldPID, err = waitControlPlaneReady(ctx, plan, oldPID, plan.FromVersion, timeout)
	}
	if err != nil {
		logger.Error(ctx, "self-upgrade watchdog failed to restart rolled-back control plane", zap.Error(err))
		cp.Status = RestartFailed
		cp.Message = locale.Pick(ctx, fmt.Sprintf("新控制面失败（%s），已恢复 %s 但未能启动: %v", reason, plan.FromVersion, err), fmt.Sprintf("new control plane failed (%s); restored %s but it did not come back: %v", reason, plan.FromVersion, err))
		return restartResult{Status: restartOutcomeFailed, Reason: cp.Message, ControlPlane: cp}
	}
	cp.Status, cp.NewPID = RestartRolledBack, oldPID
	cp.Message = locale.Pick(ctx, fmt.Sprintf("新控制面启动失败，已恢复 %s 并重启", plan.FromVersion), fmt.Sprintf("new control plane failed (%s); restored %s and restarted it (pid %d)", reason, plan.FromVersion, oldPID))
	return restartResult{Status: restartOutcomeRolledBack, Reason: reason, ControlPlane: cp}
}

func startControlPlane(plan *restartPlan, rollback bool) (int, error) {
	if plan.Strategy.Kind != RestartStrategyStandalone {
		if rollback && len(plan.Strategy.Command) > 0 {
			return 0, runManagerCommandFn(plan.Strategy.Command, plan.Env, plan.Dir)
		}
		return 0, nil
	}
	argv := plan.Argv
	if len(argv) == 0 {
		argv = []string{plan.Executable, "server"}
	}
	cmd := exec.Command(plan.Executable)
	cmd.Args = append([]string(nil), argv...)
	cmd.Env = plan.Env
	cmd.Dir = plan.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var files []*os.File
	open := func(path string) *os.File {
		if path == "" {
			return nil
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil
		}
		files = append(files, f)
		return f
	}
	if f := open(plan.StdoutPath); f != nil {
		cmd.Stdout = f
	}
	if plan.StderrPath == plan.StdoutPath && cmd.Stdout != nil {
		cmd.Stderr = cmd.Stdout
	} else if f := open(plan.StderrPath); f != nil {
		cmd.Stderr = f
	}
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", plan.Executable, err)
	}
	pid := cmd.Process.Pid
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	watchedExits.store(pid, exited)
	if plan.BackendPIDFile != "" {
		_ = os.WriteFile(plan.BackendPIDFile, []byte(strconv.Itoa(pid)+"\n"), 0o644)
	}
	return pid, nil
}

func waitControlPlaneReady(ctx context.Context, plan *restartPlan, pid int, wantVersion string, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	exited := watchedExits.load(pid)
	for {
		if exited != nil {
			select {
			case <-exited:
				return pid, fmt.Errorf("control plane %s exited during startup", wantVersion)
			default:
			}
		}
		var m readyMarker
		if err := readJSONFile(plan.ReadyPath, &m); err == nil && m.PID > 0 && m.PID != plan.OldPID && processAlive(m.PID) &&
			(pid == 0 || m.PID == pid) && stxversion.Normalize(m.Version) == stxversion.Normalize(wantVersion) {
			if err := healthCheckFn(ctx, plan.HealthURL); err == nil {
				return m.PID, nil
			}
		}
		if time.Now().After(deadline) {
			return pid, fmt.Errorf("control plane %s was not ready within %s", wantVersion, timeout)
		}
		time.Sleep(watchdogPoll)
	}
}

func waitProcessExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(watchdogPoll)
	}
	return true
}

func restoreBinary(backup, exe string) error {
	if fi, err := os.Stat(backup); err != nil || fi.Size() == 0 {
		return fmt.Errorf("backup %s missing", backup)
	}
	_ = os.Remove(exe + ".failed")
	_ = os.Rename(exe, exe+".failed")
	tmp := exe + ".restore"
	if err := copyFile(backup, tmp); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o755)
	return os.Rename(tmp, exe)
}

func restartFrontend(ctx context.Context, plan *restartPlan) ProcessRestart {
	fp := plan.Frontend
	pr := ProcessRestart{Component: "frontend", Strategy: RestartStrategyStandalone, OldPID: fp.PID}
	if fp.ManagedBy != "" {
		pr.Strategy = fp.ManagedBy
		newPID := 0
		deadline := time.Now().Add(time.Duration(plan.TimeoutSeconds) * time.Second)
		for time.Now().Before(deadline) {
			if fp.PIDFile != "" {
				if raw, err := os.ReadFile(fp.PIDFile); err == nil {
					if p, err := strconv.Atoi(stringsTrim(raw)); err == nil && p != fp.PID && processAlive(p) {
						newPID = p
						break
					}
				}
			} else if p := scanManagedFrontendPID(fp); p != 0 {
				newPID = p
				break
			}
			time.Sleep(watchdogPoll)
		}
		if newPID == 0 {
			pr.Status, pr.Message = RestartFailed, "frontend did not come back after the "+fp.ManagedBy+locale.Pick(ctx, "前端未随服务重启恢复", " restart")
			return pr
		}
		pr.Status, pr.NewPID = RestartSucceeded, newPID
		pr.Message = "frontend restarted by " + fp.ManagedBy + " / 前端已随服务重启"
		return pr
	}

	swapped := false
	if fp.NewDir != "" && fp.AppDir != "" {
		swapped = swapFrontendDir(fp.AppDir, fp.NewDir)
	}
	stopFrontend(fp.PID)
	pid, err := startFrontend(fp)
	if err == nil {
		err = waitFrontendReady(ctx, fp, pid, time.Duration(plan.TimeoutSeconds)*time.Second)
	}
	if err == nil {
		pr.Status, pr.NewPID = RestartSucceeded, pid
		pr.Message = locale.Pick(ctx, fmt.Sprintf("前端已重启（pid %d → %d）", fp.PID, pid), fmt.Sprintf("frontend restarted (pid %d → %d)", fp.PID, pid))
		if swapped {
			pr.Message = locale.Pick(ctx, fmt.Sprintf("前端已替换并重启（pid %d → %d）", fp.PID, pid), fmt.Sprintf("frontend replaced and restarted (pid %d → %d)", fp.PID, pid))
		}
		return pr
	}
	firstErr := err
	stopFrontend(pid)
	if swapped {
		restoreSwappedFrontendDir(fp.AppDir)
	}
	pid, err = startFrontend(fp)
	if err == nil {
		err = waitFrontendReady(ctx, fp, pid, time.Duration(plan.TimeoutSeconds)*time.Second)
	}
	if err != nil {
		pr.Status = RestartFailed
		pr.Message = locale.Pick(ctx, fmt.Sprintf("前端启动失败（%v）且未能恢复（%v）", firstErr, err), fmt.Sprintf("frontend failed to start (%v) and the previous frontend did not come back (%v)", firstErr, err))
		return pr
	}
	pr.Status, pr.NewPID = RestartRolledBack, pid
	pr.Message = locale.Pick(ctx, fmt.Sprintf("新前端启动失败（%v），已恢复旧前端并重启（pid %d）", firstErr, pid), fmt.Sprintf("new frontend failed (%v); previous frontend restored and restarted (pid %d)", firstErr, pid))
	return pr
}

func scanManagedFrontendPID(fp *frontendPlan) int {
	for _, pid := range scanFrontendPIDs() {
		if pid == fp.PID {
			continue
		}
		if np := frontendPlanFromProc(pid, ""); np != nil && np.AppDir == fp.AppDir {
			return pid
		}
	}
	return 0
}

func stringsTrim(b []byte) string {
	s := string(b)
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == ' ' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func swapFrontendDir(appDir, newDir string) bool {
	_ = os.RemoveAll(appDir + ".bak")
	if err := os.Rename(appDir, appDir+".bak"); err != nil {
		return false
	}
	if err := os.Rename(newDir, appDir); err != nil {
		_ = os.Rename(appDir+".bak", appDir)
		return false
	}
	return true
}

func restoreSwappedFrontendDir(appDir string) {
	_ = os.RemoveAll(appDir + ".failed")
	_ = os.Rename(appDir, appDir+".failed")
	_ = os.Rename(appDir+".bak", appDir)
}

func stopFrontend(pid int) {
	if pid <= 0 || !processAlive(pid) {
		return
	}
	if argv, _, _, _, err := snapshotProcess(pid); err != nil || !isFrontendCommandLine(argv) {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if !waitProcessExit(pid, 15*time.Second) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		waitProcessExit(pid, 5*time.Second)
	}
}

func startFrontend(fp *frontendPlan) (int, error) {
	cmd := exec.Command(fp.Argv[0], fp.Argv[1:]...)
	cmd.Env = fp.Env
	cmd.Dir = fp.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if fp.LogPath != "" {
		if f, err := os.OpenFile(fp.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			defer f.Close()
			cmd.Stdout, cmd.Stderr = f, f
		}
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	watchedExits.store(pid, exited)
	if fp.PIDFile != "" {
		_ = os.MkdirAll(filepath.Dir(fp.PIDFile), 0o755)
		_ = os.WriteFile(fp.PIDFile, []byte(strconv.Itoa(pid)+"\n"), 0o644)
	}
	return pid, nil
}

func waitFrontendReady(ctx context.Context, fp *frontendPlan, pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	exited := watchedExits.load(pid)
	for {
		if exited != nil {
			select {
			case <-exited:
				return fmt.Errorf("frontend exited during startup")
			default:
			}
		}
		if err := frontendReadyFn(ctx, fp.Port); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("frontend not ready within %s", timeout)
		}
		time.Sleep(watchdogPoll)
	}
}
