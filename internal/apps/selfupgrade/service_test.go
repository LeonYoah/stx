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
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	stxversion "github.com/LeonYoah/stx/internal/version"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	s := NewService(filepath.Join(dir, "data"))
	s.mockMode = true
	s.allowSim = true
	return s
}

func TestCheckAlreadyLatest(t *testing.T) {
	s := newTestService(t)
	result, err := s.Check(context.Background(), CheckRequest{SimulateFailure: CodeAlreadyLatest})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if result.UpdateAvailable {
		t.Fatalf("expected no update")
	}
	if result.ErrorCode != CodeAlreadyLatest {
		t.Fatalf("code=%s", result.ErrorCode)
	}
}

func TestCheckFail(t *testing.T) {
	s := newTestService(t)
	_, err := s.Check(context.Background(), CheckRequest{SimulateFailure: CodeCheckFail})
	if !errors.Is(err, ErrCheckFail) {
		t.Fatalf("want check_fail, got %v", err)
	}
}

func TestDownloadPartial(t *testing.T) {
	s := newTestService(t)
	if _, err := s.Check(context.Background(), CheckRequest{}); err != nil {
		t.Fatal(err)
	}
	task, err := s.StartDownload(context.Background(), StageDownloadRequest{SimulateFailure: CodeDownloadPartial})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, s, task.ID, StatusFailed, 5*time.Second)
	got, _ := s.GetTask(task.ID)
	if got.ErrorCode != CodeDownloadPartial {
		t.Fatalf("code=%s", got.ErrorCode)
	}
}

func TestBadOfflineImport(t *testing.T) {
	s := newTestService(t)
	if _, err := s.Check(context.Background(), CheckRequest{}); err != nil {
		t.Fatal(err)
	}
	_, err := s.ImportOffline("bad.bin", bytes.NewReader([]byte("x")), CodeBadOfflineImport)
	if !errors.Is(err, ErrBadOfflineImport) {
		t.Fatalf("got %v", err)
	}
}

func TestExecuteStepFailAndHappy(t *testing.T) {
	s := newTestService(t)
	if _, err := s.Check(context.Background(), CheckRequest{}); err != nil {
		t.Fatal(err)
	}
	task, err := s.StartDownload(context.Background(), StageDownloadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, s, task.ID, StatusStaged, 5*time.Second)

	failTask, err := s.Execute(context.Background(), ExecuteRequest{SimulateFailure: CodeStepFailAgent})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, s, failTask.ID, StatusFailed, 5*time.Second)
	got, _ := s.GetTask(failTask.ID)
	if got.FailureStep != StepAgent {
		t.Fatalf("failure_step=%s", got.FailureStep)
	}

	failHistory := s.ListHistory()
	if len(failHistory) == 0 {
		t.Fatalf("expected non-empty history after failure")
	}
	if failHistory[0].FailureStep != StepAgent || (failHistory[0].Status != "rolled_back" && failHistory[0].Status != StatusFailed) {
		t.Fatalf("unexpected fail history: %+v", failHistory[0])
	}

	s2 := newTestService(t)
	if _, err := s2.Check(context.Background(), CheckRequest{}); err != nil {
		t.Fatal(err)
	}
	st, err := s2.StartDownload(context.Background(), StageDownloadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, s2, st.ID, StatusStaged, 5*time.Second)
	ok, err := s2.Execute(context.Background(), ExecuteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, s2, ok.ID, StatusSucceeded, 5*time.Second)

	successHistory := s2.ListHistory()
	if len(successHistory) == 0 {
		t.Fatalf("expected non-empty history after success")
	}
	if successHistory[0].Status != StatusSucceeded {
		t.Fatalf("expected status succeeded, got %s", successHistory[0].Status)
	}
}

func TestConcurrentAndDiskFull(t *testing.T) {
	s := newTestService(t)
	if _, err := s.Check(context.Background(), CheckRequest{}); err != nil {
		t.Fatal(err)
	}
	_, err := s.StartDownload(context.Background(), StageDownloadRequest{SimulateFailure: CodeDiskFull})
	if !errors.Is(err, ErrDiskFull) {
		t.Fatalf("got %v", err)
	}
	_, err = s.StartDownload(context.Background(), StageDownloadRequest{SimulateFailure: CodeConcurrentUpgrade})
	if !errors.Is(err, ErrConcurrentUpgrade) {
		t.Fatalf("got %v", err)
	}
}

func TestExecuteRequiresStage(t *testing.T) {
	s := newTestService(t)
	_, err := s.Execute(context.Background(), ExecuteRequest{})
	if !errors.Is(err, ErrNotStaged) {
		t.Fatalf("got %v", err)
	}
}

func TestStatusDeploymentType(t *testing.T) {
	s := newTestService(t)
	status := s.Status()
	if status.DeploymentType != "host" && status.DeploymentType != "docker" && status.DeploymentType != "kubernetes" {
		t.Fatalf("expected host, docker or kubernetes, got %s", status.DeploymentType)
	}
	if status.Architecture == "" {
		t.Fatalf("expected non-empty architecture")
	}
}

func TestKubernetesModeDetection(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
	t.Setenv("STX_RUNTIME_MODE", "docker")
	t.Setenv("STX_HELM_RELEASE", "my-stx")
	t.Setenv("STX_POD_NAMESPACE", "stx-prod")
	dir := t.TempDir()
	s := NewService(filepath.Join(dir, "data"))
	s.mockMode = false
	s.checked = true
	s.updateAvailable = true
	s.latestVersion = "1.7.0"

	status := s.Status()
	if status.DeploymentType != "kubernetes" {
		t.Fatalf("expected deployment_type=kubernetes, got %s", status.DeploymentType)
	}
	wantCmd := "helm upgrade my-stx oci://ghcr.io/leonyoah/charts/stx --version 1.7.0 -n stx-prod --reuse-values"
	if status.DockerComposeUpgradeCmd != wantCmd {
		t.Fatalf("expected %q, got %q", wantCmd, status.DockerComposeUpgradeCmd)
	}

	if _, err := s.StartDownload(context.Background(), StageDownloadRequest{}); err == nil || !strings.Contains(err.Error(), "helm upgrade my-stx") {
		t.Fatalf("expected kubernetes helm guidance on StartDownload, got %v", err)
	}
	if _, err := s.Execute(context.Background(), ExecuteRequest{Mode: ExecModeApply}); err == nil || !strings.Contains(err.Error(), "helm upgrade my-stx") {
		t.Fatalf("expected kubernetes helm guidance on Execute, got %v", err)
	}
}

func TestDockerModeHandling(t *testing.T) {
	t.Setenv("STX_RUNTIME_MODE", "docker")
	dir := t.TempDir()
	s := NewService(filepath.Join(dir, "data"))
	s.mockMode = false

	status := s.Status()
	if status.DeploymentType != "docker" {
		t.Fatalf("expected deployment_type=docker, got %s", status.DeploymentType)
	}
	if !strings.Contains(status.DockerComposeUpgradeCmd, "docker compose pull") {
		t.Fatalf("expected docker compose upgrade cmd, got %s", status.DockerComposeUpgradeCmd)
	}

	s.checked = true
	s.updateAvailable = true
	s.latestVersion = "1.2.0"

	_, err := s.StartDownload(context.Background(), StageDownloadRequest{})
	if err == nil || !strings.Contains(err.Error(), "docker compose pull") {
		t.Fatalf("expected docker compose guidance error, got %v", err)
	}
}

func waitTask(t *testing.T, s *Service, id, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		task, err := s.GetTask(id)
		if err == nil && task.Status == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	task, _ := s.GetTask(id)
	status := ""
	if task != nil {
		status = task.Status
	}
	t.Fatalf("timeout waiting for %s, last=%s", want, status)
}

func TestUnpackTarGzPreservesSymlinks(t *testing.T) {
	dir := t.TempDir()
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "pkg", "real.js"), []byte("real"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("pkg", "real.js"), filepath.Join(src, "link.js")); err != nil {
		t.Fatal(err)
	}
	tarPath := filepath.Join(t.TempDir(), "b.tar.gz")
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	gzw := gzip.NewWriter(f)
	tw := tar.NewWriter(gzw)
	filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || p == src {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, _ = os.Readlink(p)
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = rel
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			io.Copy(tw, in)
			in.Close()
		}
		return nil
	})
	tw.Close()
	gzw.Close()
	f.Close()

	if err := unpackTarGz(tarPath, dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.Readlink(filepath.Join(dir, "link.js"))
	if err != nil {
		t.Fatalf("symlink dropped: %v", err)
	}
	if got != filepath.Join("pkg", "real.js") {
		t.Fatalf("link target = %q", got)
	}
	body, err := os.ReadFile(filepath.Join(dir, "link.js"))
	if err != nil || string(body) != "real" {
		t.Fatalf("resolve via link: body=%q err=%v", body, err)
	}
}

func TestUnpackTarGzRejectsEscapingSymlink(t *testing.T) {
	dir := t.TempDir()
	tarPath := filepath.Join(t.TempDir(), "b.tar.gz")
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	gzw := gzip.NewWriter(f)
	tw := tar.NewWriter(gzw)
	if err := tw.WriteHeader(&tar.Header{Name: "evil", Typeflag: tar.TypeSymlink, Linkname: "../../etc/passwd"}); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gzw.Close()
	f.Close()
	if err := unpackTarGz(tarPath, dir); err == nil {
		t.Fatal("expected escaping symlink to be rejected")
	}
	if _, err := os.Lstat(filepath.Join(dir, "evil")); !os.IsNotExist(err) {
		t.Fatal("escaping symlink should not exist")
	}
}

func TestUnpackTarGzRejectsFileThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	tarPath := filepath.Join(t.TempDir(), "b.tar.gz")
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	gzw := gzip.NewWriter(f)
	tw := tar.NewWriter(gzw)
	if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: ".."}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "link/evil.txt", Typeflag: tar.TypeReg, Size: 4, Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("evil")); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gzw.Close()
	f.Close()
	if err := unpackTarGz(tarPath, dir); err == nil {
		t.Fatal("expected write through escaping symlink to be rejected")
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(dir), "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("file must not be written outside destDir")
	}
}

func TestUnpackTarGzRejectsRootSymlink(t *testing.T) {
	dir := t.TempDir()
	tarPath := filepath.Join(t.TempDir(), "b.tar.gz")
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	gzw := gzip.NewWriter(f)
	tw := tar.NewWriter(gzw)
	if err := tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeSymlink, Linkname: "sub"}); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gzw.Close()
	f.Close()
	if err := unpackTarGz(tarPath, dir); err == nil {
		t.Fatal("expected root symlink entry to be rejected")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatal("staging dir must remain a directory")
	}
}

func TestCheckFailDoesNotReportUpToDate(t *testing.T) {
	s := newTestService(t)
	_, err := s.Check(context.Background(), CheckRequest{SimulateFailure: CodeCheckFail})
	if !errors.Is(err, ErrCheckFail) {
		t.Fatalf("want ErrCheckFail, got %v", err)
	}
	st := s.Status()
	if st.Checked {
		t.Fatalf("expected checked=false after check failure, got true")
	}
	if st.OverallStatus == StatusUpToDate {
		t.Fatalf("expected overall_status != up_to_date after check failure, got %s", st.OverallStatus)
	}
	if st.OverallStatus != StatusFailed {
		t.Fatalf("expected overall_status=failed after check failure, got %s", st.OverallStatus)
	}
}

func TestCheckNewerVersionClearsCompletedExecuteTask(t *testing.T) {
	s := newTestService(t)
	origVer := stxversion.Version
	t.Cleanup(func() { stxversion.Version = origVer })
	stxversion.Version = "1.0.0"
	if _, err := s.Check(context.Background(), CheckRequest{ForceLatest: "9.9.1"}); err != nil {
		t.Fatal(err)
	}
	stTask, err := s.StartDownload(context.Background(), StageDownloadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, s, stTask.ID, StatusStaged, 5*time.Second)

	execTask, err := s.Execute(context.Background(), ExecuteRequest{Mode: ExecModeApply})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, s, execTask.ID, StatusSucceeded, 5*time.Second)

	stxversion.Version = "9.9.1"
	if _, err := s.Check(context.Background(), CheckRequest{ForceLatest: "9.9.2"}); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if st.OverallStatus != StatusAvailable {
		t.Fatalf("expected overall_status=available for newer release, got %s", st.OverallStatus)
	}
	if st.ActiveTask != nil {
		t.Fatalf("expected completed task for older target to be cleared, got %+v", st.ActiveTask)
	}
}

func TestFailStageMarksLoadingAssetsFailedAndAllowsReset(t *testing.T) {
	s := newTestService(t)
	s.mu.Lock()
	s.latestVersion = "9.9.1"
	s.task = &TaskState{ID: "stage-1", Kind: "stage", Status: StatusStaging, TargetVersion: "9.9.1"}
	assets := initialAssets()
	assets[0].Status = AssetLoading
	s.stage = StageState{
		Mode:          ModeOnline,
		Status:        StatusStaging,
		TargetVersion: "9.9.1",
		Assets:        assets,
		Cancellable:   true,
	}
	s.mu.Unlock()

	s.failStage("stage-1", ErrDownloadPartial, CodeDownloadPartial, "HTTP 404")

	st := s.Status()
	if st.Stage.Status != StatusFailed {
		t.Fatalf("stage.status = %s, want failed", st.Stage.Status)
	}
	if st.Stage.Assets[0].Status != AssetFailed {
		t.Fatalf("asset[0].status = %s, want failed", st.Stage.Assets[0].Status)
	}
	if err := s.CancelStage(); err != nil {
		t.Fatalf("expected CancelStage to reset failed stage, got %v", err)
	}
	after := s.Status()
	if after.Stage.Status != StatusIdle {
		t.Fatalf("after reset stage.status = %s, want idle", after.Stage.Status)
	}
	if after.ActiveTask != nil {
		t.Fatalf("after reset active_task = %+v, want nil", after.ActiveTask)
	}
}

func TestHistoryRecordPreservesOfflineStageModeAfterRestart(t *testing.T) {
	s := newTestService(t)
	s.mu.Lock()
	s.stage = StageState{Status: StatusIdle, Mode: ""}
	s.task = &TaskState{
		ID:            "exec-offline-restart",
		Kind:          "execute",
		Status:        StatusSucceeded,
		TargetVersion: "9.9.1",
		ExecutionMode: ExecModeApply,
		StageMode:     ModeOffline,
	}
	rec := s.historyRecordLocked("9.9.0", StatusSucceeded, "", "", "")
	s.mu.Unlock()
	if rec.Mode != ModeOffline {
		t.Fatalf("rec.Mode = %s, want offline", rec.Mode)
	}
}

func TestCheckDoesNotInterruptRestartAgentRollback(t *testing.T) {
	s := newTestService(t)
	origVer := stxversion.Version
	t.Cleanup(func() { stxversion.Version = origVer })
	stxversion.Version = "1.6.1"

	s.mu.Lock()
	s.agentRollbackRunning = true
	s.task = &TaskState{
		ID:            "restart-rollback-1",
		Kind:          "execute",
		Status:        StatusFailed,
		TargetVersion: "1.6.2",
		AgentNodes: []AgentNodeUpgrade{
			{HostID: 1, AgentID: "a1", Status: NodeUpgradeSucceeded},
		},
	}
	s.mu.Unlock()

	if _, err := s.Check(context.Background(), CheckRequest{ForceLatest: "1.6.2"}); err != nil {
		t.Fatal(err)
	}
	nodes := s.taskAgentNodes("restart-rollback-1")
	if len(nodes) != 1 || nodes[0].AgentID != "a1" {
		t.Fatalf("expected agent rollback nodes to stay intact during rollback, got %+v", nodes)
	}

	s.mu.Lock()
	s.agentRollbackRunning = false
	s.mu.Unlock()

	if _, err := s.Check(context.Background(), CheckRequest{ForceLatest: "1.6.2"}); err != nil {
		t.Fatal(err)
	}
	if s.Status().ActiveTask != nil {
		t.Fatalf("expected failed task to be cleared once rollback completes, got %+v", s.Status().ActiveTask)
	}
}
