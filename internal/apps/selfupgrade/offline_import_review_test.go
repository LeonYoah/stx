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
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeReviewTarGz(t *testing.T, path, version string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gz)
	data := []byte(version + "\n")
	if err := tarWriter.WriteHeader(&tar.Header{Name: "bundle/VERSION", Mode: 0o644, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(data); err != nil {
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
}

func TestOfflineFilenameVersionPatterns(t *testing.T) {
	cases := map[string]string{
		"stx-upgrade-1.8.0-linux-amd64.tar.gz":         "1.8.0",
		"stx-upgrade-v1.8.0-beta.1-linux-arm64.tar.gz": "1.8.0-beta.1",
		"stx-upgrade-1.8.0-darwin-arm64.tar.gz":        "1.8.0",
		"stx-upgrade-1.8.0.zip":                        "1.8.0",
	}
	for name, want := range cases {
		if got := extractOfflineFilenameVersion(name); got != want {
			t.Fatalf("extractOfflineFilenameVersion(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestImportOfflineMetadataWinsOverLatestAndAcceptsNonSeekReader(t *testing.T) {
	service := NewService(t.TempDir())
	service.checked = true
	service.updateAvailable = true
	service.latestVersion = "1.8.1"
	archive := filepath.Join(t.TempDir(), "stx-upgrade-1.8.2-linux-amd64.tar.gz")
	writeReviewTarGz(t, archive, "1.8.3")
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ImportOfflineWithTarget(context.Background(), filepath.Base(archive), &reviewReader{data: content}, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := service.StageSnapshot().TargetVersion; got != "1.8.3" {
		t.Fatalf("target version = %q, want metadata version", got)
	}
}

func TestScanOfflineStageRejectsUnsafePathsAndReportsCandidates(t *testing.T) {
	service := NewService(t.TempDir())
	candidate := filepath.Join(service.stagingDir, "stx-upgrade-99.0.0-linux-amd64.tar.gz")
	writeReviewTarGz(t, candidate, "99.0.0")
	status := service.Status()
	if len(status.StagedCandidates) != 1 || status.StagedCandidates[0].InferredVersion != "99.0.0" || !status.StagedCandidates[0].ValidVersion {
		t.Fatalf("unexpected candidates: %+v", status.StagedCandidates)
	}
	if _, err := service.ScanOfflineStage(context.Background(), "../escape.tar.gz", "99.0.0"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("path traversal error = %v", err)
	}
}

func TestInferArchiveVersionSupportsLargeZip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bundle.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	entry, err := writer.Create("VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("1.8.4")); err != nil {
		t.Fatal(err)
	}
	padding, err := writer.Create("padding.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := padding.Write(make([]byte, 17<<20)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := inferArchiveVersionFile(path, ".zip"); err != nil || got != "1.8.4" {
		t.Fatalf("inferArchiveVersionFile() = %q, %v", got, err)
	}
}

type reviewReader struct {
	data []byte
	off  int
}

func (r *reviewReader) Read(p []byte) (int, error) {
	if r.off == len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}

func TestScanOfflineStageStagesRootAndVersionDirectoryCandidates(t *testing.T) {
	cases := []struct {
		name string
		rel  string
		ver  string
	}{
		{name: "root", rel: "stx-upgrade-99.1.0-linux-amd64.tar.gz", ver: "99.1.0"},
		{name: "version directory", rel: "v99.1.1/stx-upgrade-99.1.1-linux-amd64.tar.gz", ver: "99.1.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := NewService(t.TempDir())
			candidate := filepath.Join(service.stagingDir, filepath.FromSlash(tc.rel))
			if err := os.MkdirAll(filepath.Dir(candidate), 0o755); err != nil {
				t.Fatal(err)
			}
			writeReviewTarGz(t, candidate, tc.ver)
			stage, err := service.ScanOfflineStage(context.Background(), tc.rel, tc.ver)
			if err != nil {
				t.Fatalf("ScanOfflineStage() error = %v", err)
			}
			if stage.Status != StatusStaged || stage.TargetVersion != tc.ver {
				t.Fatalf("unexpected stage = %+v", stage)
			}
			if _, err := os.Stat(candidate); err != nil {
				t.Fatalf("candidate archive missing after scan: %v", err)
			}
		})
	}
}

func TestRolloutOutdatedAgentsSyncJarsOnlyApplyAndDryRun(t *testing.T) {
	fleet := newFakeFleet(
		FleetNode{HostID: 1, HostName: "online-engine", AgentID: "a1", Version: "2.3.13", Online: true},
		FleetNode{HostID: 2, HostName: "online-worker", AgentID: "a2", Version: "2.3.13", Online: true},
		FleetNode{HostID: 3, HostName: "offline", AgentID: "a3", Version: "2.3.13", Online: false},
	)
	service, _ := newRolloutService(t, fleet)
	if err := os.MkdirAll(filepath.Dir(service.agentLibDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(service.agentLibDir), "stx-java-proxy-v3.jar"), []byte("proxy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(service.agentLibDir), "stx-preview-sink.jar"), []byte("preview"), 0o644); err != nil {
		t.Fatal(err)
	}
	var reconcilerCalls int
	service.SetK8sProxyReconciler(func(context.Context) (int, int, int, error) {
		reconcilerCalls++
		return 0, 0, 0, nil
	})
	applyTask, err := service.RolloutOutdatedAgents(context.Background(), RolloutAgentsRequest{Mode: ExecModeApply, SyncJarsOnly: true})
	if err != nil {
		t.Fatalf("apply rollout error = %v", err)
	}
	waitTask(t, service, applyTask.ID, StatusSucceeded, 5*time.Second)
	finished, err := service.GetTask(applyTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, hostID := range []uint{1, 2} {
		if node := nodeByHost(finished.AgentNodes, hostID); node.ProxyStatus == ProxySkipped || node.ProxyStatus == "" {
			t.Fatalf("online node %d was not synced: %+v", hostID, node)
		}
	}
	offline := nodeByHost(finished.AgentNodes, 3)
	if offline.Status != NodeUpgradeOffline || offline.ProxyStatus != ProxySkipped || !strings.Contains(offline.ProxyMessage, "离线") {
		t.Fatalf("offline node was not skipped clearly: %+v", offline)
	}
	if reconcilerCalls != 1 {
		t.Fatalf("k8s reconciler calls = %d, want 1", reconcilerCalls)
	}
	fleet.mu.Lock()
	applyCommands := len(fleet.commands)
	fleet.mu.Unlock()
	if applyCommands != 2 {
		t.Fatalf("apply command count = %d, want 2", applyCommands)
	}

	dryFleet := newFakeFleet(
		FleetNode{HostID: 4, HostName: "dry-online", AgentID: "a4", Version: "2.3.13", Online: true},
		FleetNode{HostID: 5, HostName: "dry-offline", AgentID: "a5", Version: "2.3.13", Online: false},
	)
	dryService, _ := newRolloutService(t, dryFleet)
	if err := os.MkdirAll(filepath.Dir(dryService.agentLibDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(dryService.agentLibDir), "stx-java-proxy-v3.jar"), []byte("proxy"), 0o644); err != nil {
		t.Fatal(err)
	}
	dryTask, err := dryService.RolloutOutdatedAgents(context.Background(), RolloutAgentsRequest{Mode: ExecModeDryRun, SyncJarsOnly: true})
	if err != nil {
		t.Fatalf("dry-run rollout error = %v", err)
	}
	waitTask(t, dryService, dryTask.ID, StatusSucceeded, 5*time.Second)
	dryFleet.mu.Lock()
	defer dryFleet.mu.Unlock()
	if len(dryFleet.commands) != 0 || len(dryFleet.transfers) != 0 {
		t.Fatalf("dry-run changed nodes: commands=%v transfers=%v", dryFleet.commands, dryFleet.transfers)
	}
}
