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
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeInstallTarball(t *testing.T, path string, jarContent string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create tarball: %v", err)
	}
	gzipWriter := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gzipWriter)
	entries := []struct {
		name    string
		content string
		mode    int64
	}{
		{name: "apache-seatunnel-2.3.13/bin/", mode: 0o755},
		{name: "apache-seatunnel-2.3.13/bin/seatunnel-cluster.sh", content: "#!/bin/sh\n", mode: 0o755},
		{name: "apache-seatunnel-2.3.13/config/", mode: 0o755},
		{name: "apache-seatunnel-2.3.13/config/seatunnel.yaml", content: "seatunnel:\n  engine: {}\n", mode: 0o644},
		{name: "apache-seatunnel-2.3.13/lib/", mode: 0o755},
		{name: "apache-seatunnel-2.3.13/lib/seatunnel-core.jar", content: jarContent, mode: 0o644},
	}
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Mode: entry.mode}
		if entry.content == "" {
			header.Typeflag = tar.TypeDir
		} else {
			header.Typeflag = tar.TypeReg
			header.Size = int64(len(entry.content))
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if entry.content != "" {
			if _, err := tarWriter.Write([]byte(entry.content)); err != nil {
				t.Fatalf("write tar content: %v", err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close tarball: %v", err)
	}
}

func TestExecuteStepExtractSkipsAlreadyExtractedSamePackage(t *testing.T) {
	root := t.TempDir()
	packagePath := filepath.Join(root, "apache-seatunnel-2.3.13-bin.tar.gz")
	installDir := filepath.Join(root, "seatunnel")
	writeInstallTarball(t, packagePath, "same-package-bytes")
	checksum, err := CalculateChecksum(packagePath)
	if err != nil {
		t.Fatalf("calculate checksum: %v", err)
	}
	manager := NewInstallerManager()
	params := &InstallParams{
		Version:          "2.3.13",
		PackagePath:      packagePath,
		InstallDir:       installDir,
		ExpectedChecksum: checksum,
	}
	reporter := &NoOpProgressReporter{}
	if err := manager.executeStepExtract(context.Background(), params, reporter); err != nil {
		t.Fatalf("first extract: %v", err)
	}
	jarPath := filepath.Join(installDir, "lib", "seatunnel-core.jar")
	oldTime := time.Unix(1700000000, 0)
	if err := os.Chtimes(jarPath, oldTime, oldTime); err != nil {
		t.Fatalf("set jar mtime: %v", err)
	}
	if err := manager.executeStepExtract(context.Background(), params, reporter); err != nil {
		t.Fatalf("second extract: %v", err)
	}
	info, err := os.Stat(jarPath)
	if err != nil {
		t.Fatalf("stat jar: %v", err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatalf("same package was extracted again: mtime=%s want=%s", info.ModTime(), oldTime)
	}
}

func TestExecuteStepExtractReextractsDifferentPackage(t *testing.T) {
	root := t.TempDir()
	firstPackage := filepath.Join(root, "first.tar.gz")
	secondPackage := filepath.Join(root, "second.tar.gz")
	installDir := filepath.Join(root, "seatunnel")
	writeInstallTarball(t, firstPackage, "first-package")
	writeInstallTarball(t, secondPackage, "second-package")
	firstChecksum, err := CalculateChecksum(firstPackage)
	if err != nil {
		t.Fatalf("calculate first checksum: %v", err)
	}
	secondChecksum, err := CalculateChecksum(secondPackage)
	if err != nil {
		t.Fatalf("calculate second checksum: %v", err)
	}
	manager := NewInstallerManager()
	reporter := &NoOpProgressReporter{}
	if err := manager.executeStepExtract(context.Background(), &InstallParams{
		Version:          "2.3.13",
		PackagePath:      firstPackage,
		InstallDir:       installDir,
		ExpectedChecksum: firstChecksum,
	}, reporter); err != nil {
		t.Fatalf("first extract: %v", err)
	}
	if err := manager.executeStepExtract(context.Background(), &InstallParams{
		Version:          "2.3.13",
		PackagePath:      secondPackage,
		InstallDir:       installDir,
		ExpectedChecksum: secondChecksum,
	}, reporter); err != nil {
		t.Fatalf("second extract: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(installDir, "lib", "seatunnel-core.jar"))
	if err != nil {
		t.Fatalf("read jar: %v", err)
	}
	if string(content) != "second-package" {
		t.Fatalf("different package did not replace extracted content: %q", content)
	}
}

func TestExecuteStepExtractReextractsWhenLayoutIncomplete(t *testing.T) {
	root := t.TempDir()
	packagePath := filepath.Join(root, "apache-seatunnel-2.3.13-bin.tar.gz")
	installDir := filepath.Join(root, "seatunnel")
	writeInstallTarball(t, packagePath, "complete-package")
	checksum, err := CalculateChecksum(packagePath)
	if err != nil {
		t.Fatalf("calculate checksum: %v", err)
	}
	manager := NewInstallerManager()
	params := &InstallParams{
		Version:          "2.3.13",
		PackagePath:      packagePath,
		InstallDir:       installDir,
		ExpectedChecksum: checksum,
	}
	reporter := &NoOpProgressReporter{}
	if err := manager.executeStepExtract(context.Background(), params, reporter); err != nil {
		t.Fatalf("first extract: %v", err)
	}
	seatunnelConfig := filepath.Join(installDir, "config", "seatunnel.yaml")
	if err := os.Remove(seatunnelConfig); err != nil {
		t.Fatalf("remove seatunnel.yaml: %v", err)
	}
	if err := manager.executeStepExtract(context.Background(), params, reporter); err != nil {
		t.Fatalf("second extract after missing config: %v", err)
	}
	if _, err := os.Stat(seatunnelConfig); err != nil {
		t.Fatalf("expected missing seatunnel.yaml to be restored: %v", err)
	}
}

func TestExecuteStepExtractSkipsSamePackageWithoutExpectedChecksum(t *testing.T) {
	root := t.TempDir()
	packagePath := filepath.Join(root, "apache-seatunnel-2.3.13-bin.tar.gz")
	installDir := filepath.Join(root, "seatunnel")
	writeInstallTarball(t, packagePath, "stream-hashed-bytes")
	manager := NewInstallerManager()
	params := &InstallParams{
		Version:     "2.3.13",
		PackagePath: packagePath,
		InstallDir:  installDir,
	}
	reporter := &NoOpProgressReporter{}
	if err := manager.executeStepExtract(context.Background(), params, reporter); err != nil {
		t.Fatalf("first extract: %v", err)
	}
	jarPath := filepath.Join(installDir, "lib", "seatunnel-core.jar")
	oldTime := time.Unix(1700000000, 0)
	if err := os.Chtimes(jarPath, oldTime, oldTime); err != nil {
		t.Fatalf("set jar mtime: %v", err)
	}
	if err := manager.executeStepExtract(context.Background(), params, reporter); err != nil {
		t.Fatalf("second extract: %v", err)
	}
	info, err := os.Stat(jarPath)
	if err != nil {
		t.Fatalf("stat jar: %v", err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatalf("same package without expected checksum was extracted again: mtime=%s want=%s", info.ModTime(), oldTime)
	}
}
