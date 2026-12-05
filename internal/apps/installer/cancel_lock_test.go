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
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeInstallAgentManager struct {
	mu           sync.Mutex
	connected    bool
	agentID      string
	cmdStatus    string
	cmdProgress  int
	cmdMessage   string
	cmdErr       error
	dispatchedCh chan string
}

func (f *fakeInstallAgentManager) GetAgentByHostID(hostID uint) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agentID, f.connected
}

func (f *fakeInstallAgentManager) SendInstallCommand(ctx context.Context, agentID string, params map[string]string) (string, error) {
	cmdID := "cmd-test-001"
	if f.dispatchedCh != nil {
		select {
		case f.dispatchedCh <- cmdID:
		default:
		}
	}
	return cmdID, nil
}

func (f *fakeInstallAgentManager) GetCommandStatus(commandID string) (string, int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cmdErr != nil {
		return "", 0, "", f.cmdErr
	}
	return f.cmdStatus, f.cmdProgress, f.cmdMessage, nil
}

func (f *fakeInstallAgentManager) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	return true, "", nil
}

func (f *fakeInstallAgentManager) TransferPackageFile(ctx context.Context, agentID string, version string, localPath string, checksum string, cachedRemotePath string, onProgress func(sent, total int64)) (string, bool, error) {
	return "/tmp/seatunnel.tar.gz", true, nil
}

func TestCancelInstallation_ReleasesHostLockForRetry(t *testing.T) {
	pkgDir := t.TempDir()
	pkgFile := filepath.Join(pkgDir, packageFileName("2.3.12"))
	require.NoError(t, os.WriteFile(pkgFile, []byte("fake-tar"), 0644))

	mgr := &fakeInstallAgentManager{
		connected:    true,
		agentID:      "ag-03",
		cmdStatus:    "running",
		cmdProgress:  30,
		cmdMessage:   "[extract] Extracting files...",
		dispatchedCh: make(chan string, 2),
	}
	svc := NewService(pkgDir, mgr)

	req := &InstallationRequest{
		HostID:         "3",
		Version:        "2.3.12",
		InstallDir:     "/opt/seatunnel-2.3.12",
		InstallMode:    InstallModeOffline,
		PackagePath:    pkgFile,
		DeploymentMode: DeploymentModeHybrid,
		NodeRole:       NodeRoleMasterWorker,
	}

	first, err := svc.StartInstallation(context.Background(), req)
	require.NoError(t, err)
	require.NotNil(t, first)

	select {
	case <-mgr.dispatchedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SendInstallCommand")
	}

	_, conflictErr := svc.StartInstallation(context.Background(), req)
	require.ErrorIs(t, conflictErr, ErrInstallationInProgress)

	cancelled, err := svc.CancelInstallation(context.Background(), 3)
	require.NoError(t, err)
	assert.Equal(t, StepStatusFailed, cancelled.Status)

	second, err := svc.StartInstallation(context.Background(), req)
	require.NoError(t, err)
	assert.NotEqual(t, first.ID, second.ID)

	_, err = svc.CancelInstallation(context.Background(), 3)
	require.NoError(t, err)
}

func TestStartInstallation_RecoversOrphanedRunningStatus(t *testing.T) {
	pkgDir := t.TempDir()
	pkgFile := filepath.Join(pkgDir, packageFileName("2.3.12"))
	require.NoError(t, os.WriteFile(pkgFile, []byte("fake-tar"), 0644))

	mgr := &fakeInstallAgentManager{
		connected:  true,
		agentID:    "ag-03",
		cmdStatus:  "failed",
		cmdMessage: "boom",
	}
	svc := NewService(pkgDir, mgr)
	svc.installations["3"] = &InstallationStatus{
		ID:          "orphan-1",
		HostID:      "3",
		Status:      StepStatusRunning,
		CurrentStep: InstallStepExtract,
		StartTime:   time.Now().Add(-10 * time.Minute),
	}

	status, err := svc.StartInstallation(context.Background(), &InstallationRequest{
		HostID:         "3",
		Version:        "2.3.12",
		InstallDir:     "/opt/seatunnel-2.3.12",
		InstallMode:    InstallModeOffline,
		PackagePath:    pkgFile,
		DeploymentMode: DeploymentModeHybrid,
		NodeRole:       NodeRoleMasterWorker,
	})
	require.NoError(t, err)
	assert.NotEqual(t, "orphan-1", status.ID)
	_, _ = svc.CancelInstallation(context.Background(), 3)
}

func TestPollInstallationStatus_AgentDisconnectTimeoutAbortsLock(t *testing.T) {
	mgr := &fakeInstallAgentManager{
		connected:   false,
		agentID:     "",
		cmdStatus:   "running",
		cmdProgress: 20,
		cmdMessage:  "[extract] working",
	}
	svc := NewService(t.TempDir(), mgr)
	svc.heartbeatTimeout = 600 * time.Millisecond

	status := &InstallationStatus{
		ID:          "inst-disc",
		HostID:      "3",
		Status:      StepStatusRunning,
		CurrentStep: InstallStepDownload,
		Steps:       createInitialSteps(),
		StartTime:   time.Now(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.pollInstallationStatus(ctx, 3, "cmd-disc", status, "ag-03", &InstallationRequest{HostID: "3"})
	}()

	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("pollInstallationStatus did not abort after agent disconnect timeout")
	}

	assert.Equal(t, StepStatusFailed, status.Status)
	assert.NotEmpty(t, status.Error)
	_ = errors.New("ok")
}
