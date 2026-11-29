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

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

func stubLocalRuntime(t *testing.T, runtime k8s.LocalRuntime) {
	t.Helper()
	original := detectLocalRuntime
	detectLocalRuntime = func() k8s.LocalRuntime { return runtime }
	t.Cleanup(func() { detectLocalRuntime = original })
}

func stubLocalClusterProbe(t *testing.T, result *K8sTestConnectionResult) {
	t.Helper()
	original := probeLocalCluster
	probeLocalCluster = func(ctx context.Context, svc *Service, host *Host) *K8sTestConnectionResult {
		return result
	}
	t.Cleanup(func() { probeLocalCluster = original })
}

func inPodRuntime() k8s.LocalRuntime {
	return k8s.LocalRuntime{
		InPod:            true,
		Namespace:        "stx-system",
		ServiceAccount:   "stx",
		APIURL:           "https://kubernetes.default.svc",
		TargetNamespaces: []string{"seatunnel"},
	}
}

func TestValidateK8sHostInClusterModeInsidePod(t *testing.T) {
	secretbox.SetSecret("test-secret-k8s-in-cluster")
	t.Cleanup(func() { secretbox.SetSecret("") })
	stubLocalRuntime(t, inPodRuntime())

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	created, err := svc.Create(ctx, &CreateHostRequest{
		Name:        "local-cluster",
		HostType:    HostTypeKubernetes,
		K8sAuthMode: "in_cluster",
	})
	if err != nil {
		t.Fatalf("in_cluster create inside pod must succeed: %v", err)
	}
	if created.K8sAccessMode != "in_cluster" || created.K8sAPIURL != "https://kubernetes.default.svc" {
		t.Fatalf("unexpected in_cluster fields: access=%q api=%q", created.K8sAccessMode, created.K8sAPIURL)
	}
	if created.K8sKubeconfig != "" || created.K8sToken != "" || created.K8sCACert != "" || created.K8sCredentialExpiresAt != nil {
		t.Fatalf("in_cluster host must not store credentials: %+v", created)
	}

	kcHost, err := svc.Create(ctx, &CreateHostRequest{
		Name:          "switch-source",
		HostType:      HostTypeKubernetes,
		K8sAuthMode:   "kubeconfig",
		K8sKubeconfig: sampleTestKubeconfig("https://10.0.0.30:6443"),
	})
	if err != nil {
		t.Fatalf("create kubeconfig host: %v", err)
	}
	if kcHost.K8sAccessMode != "external" {
		t.Fatalf("kubeconfig default access mode must be external, got %q", kcHost.K8sAccessMode)
	}
	inCluster := "in_cluster"
	switched, err := svc.Update(ctx, kcHost.ID, &UpdateHostRequest{K8sAuthMode: &inCluster})
	if err != nil {
		t.Fatalf("switching to in_cluster inside pod must succeed: %v", err)
	}
	if switched.K8sAuthMode != "in_cluster" || switched.K8sAPIURL != "https://kubernetes.default.svc" {
		t.Fatalf("unexpected switched fields: mode=%q api=%q", switched.K8sAuthMode, switched.K8sAPIURL)
	}
	if switched.K8sKubeconfig != "" || switched.K8sToken != "" || switched.K8sCredentialExpiresAt != nil {
		t.Fatalf("switching to in_cluster must clear credentials: %+v", switched)
	}
}

func TestEnsureLocalCluster(t *testing.T) {
	secretbox.SetSecret("test-secret-local-cluster")
	t.Cleanup(func() { secretbox.SetSecret("") })
	stubLocalRuntime(t, inPodRuntime())
	stubLocalClusterProbe(t, &K8sTestConnectionResult{
		Connected:      true,
		ServerVersion:  "v1.29.0",
		PermissionMode: k8s.PermissionModeMinimal,
	})
	t.Setenv("STX_DATA_DIR", t.TempDir())

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	info, err := svc.LocalClusterInfo(ctx)
	if err != nil {
		t.Fatalf("LocalClusterInfo: %v", err)
	}
	if !info.Available || info.Namespace != "stx-system" || info.ServiceAccount != "stx" || info.APIURL != "https://kubernetes.default.svc" {
		t.Fatalf("unexpected LocalClusterInfo: %+v", info)
	}
	if len(info.TargetNamespaces) != 1 || info.TargetNamespaces[0] != "seatunnel" || info.HostID != 0 || info.Dismissed {
		t.Fatalf("unexpected LocalClusterInfo state: %+v", info)
	}

	host, err := svc.EnsureLocalCluster(ctx, true)
	if err != nil {
		t.Fatalf("EnsureLocalCluster: %v", err)
	}
	if host.Name != LocalClusterHostName || host.K8sAuthMode != string(k8s.AuthModeInCluster) ||
		host.K8sAccessMode != "in_cluster" || host.K8sNamespace != "seatunnel" || host.K8sAPIURL != "https://kubernetes.default.svc" {
		t.Fatalf("unexpected local cluster host: %+v", host)
	}
	if host.Status != HostStatusConnected || host.K8sVersion != "v1.29.0" || host.K8sPermissionMode != string(k8s.PermissionModeMinimal) {
		t.Fatalf("probe result must be written back: status=%q version=%q permission=%q", host.Status, host.K8sVersion, host.K8sPermissionMode)
	}

	again, err := svc.EnsureLocalCluster(ctx, false)
	if err != nil {
		t.Fatalf("EnsureLocalCluster second call: %v", err)
	}
	if again == nil || again.ID != host.ID {
		t.Fatalf("second EnsureLocalCluster must return the existing host: %+v", again)
	}

	if err := svc.Delete(ctx, host.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if !localClusterDismissed() {
		t.Fatalf("deleting an in_cluster host must write the dismissed marker")
	}

	skipped, err := svc.EnsureLocalCluster(ctx, false)
	if err != nil {
		t.Fatalf("EnsureLocalCluster dismissed: %v", err)
	}
	if skipped != nil {
		t.Fatalf("dismissed marker must skip non-explicit registration, got %+v", skipped)
	}

	recreated, err := svc.EnsureLocalCluster(ctx, true)
	if err != nil {
		t.Fatalf("EnsureLocalCluster explicit after dismiss: %v", err)
	}
	if recreated == nil || recreated.ID == host.ID {
		t.Fatalf("explicit registration must recreate the host: %+v", recreated)
	}
	if localClusterDismissed() {
		t.Fatalf("explicit registration must clear the dismissed marker")
	}
}

func TestEnsureLocalClusterNameDeduplication(t *testing.T) {
	secretbox.SetSecret("test-secret-local-cluster-dedup")
	t.Cleanup(func() { secretbox.SetSecret("") })
	stubLocalRuntime(t, inPodRuntime())
	stubLocalClusterProbe(t, &K8sTestConnectionResult{Connected: false, Message: "probe skipped"})
	t.Setenv("STX_DATA_DIR", t.TempDir())

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, cluster.NewRepository(db), nil)
	ctx := context.Background()

	if err := repo.Create(ctx, &Host{Name: LocalClusterHostName, HostType: HostTypeBareMetal, IPAddress: "192.0.2.10"}); err != nil {
		t.Fatalf("create name collision host: %v", err)
	}

	host, err := svc.EnsureLocalCluster(ctx, true)
	if err != nil {
		t.Fatalf("EnsureLocalCluster: %v", err)
	}
	if host.Name != LocalClusterHostName+"-2" {
		t.Fatalf("expected %q, got %q", LocalClusterHostName+"-2", host.Name)
	}
	if host.Status != HostStatusPending {
		t.Fatalf("failed probe must keep pending status, got %q", host.Status)
	}
}

func TestEnsureLocalClusterOutsidePod(t *testing.T) {
	secretbox.SetSecret("test-secret-local-cluster-outside")
	t.Cleanup(func() { secretbox.SetSecret("") })
	stubLocalRuntime(t, k8s.LocalRuntime{InPod: false})
	t.Setenv("STX_DATA_DIR", t.TempDir())

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()

	info, err := svc.LocalClusterInfo(ctx)
	if err != nil {
		t.Fatalf("LocalClusterInfo: %v", err)
	}
	if info.Available || info.APIURL != "" {
		t.Fatalf("outside pod LocalClusterInfo must be unavailable: %+v", info)
	}

	if _, err := svc.EnsureLocalCluster(ctx, true); !errors.Is(err, ErrLocalClusterUnavailable) {
		t.Fatalf("EnsureLocalCluster outside pod must fail with ErrLocalClusterUnavailable, got: %v", err)
	}
}

func TestLocalClusterDismissedMarkerPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STX_DATA_DIR", dir)
	if localClusterDismissed() {
		t.Fatalf("no marker expected in a fresh data dir")
	}
	if err := writeLocalClusterDismissedMarker(); err != nil {
		t.Fatalf("writeLocalClusterDismissedMarker: %v", err)
	}
	if !localClusterDismissed() {
		t.Fatalf("marker must be detected after write")
	}
	if _, err := os.Stat(filepath.Join(dir, "k8s-local-cluster.dismissed")); err != nil {
		t.Fatalf("marker file missing: %v", err)
	}
	if err := clearLocalClusterDismissedMarker(); err != nil {
		t.Fatalf("clearLocalClusterDismissedMarker: %v", err)
	}
	if localClusterDismissed() {
		t.Fatalf("marker must be cleared")
	}
}
