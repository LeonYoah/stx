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
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeInstallerPackage(t *testing.T, path, version string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	writer := tar.NewWriter(gz)
	data := []byte("connector")
	name := "apache-seatunnel-" + version + "/connectors/connector-jdbc.jar"
	if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestListAvailableVersionsReportsStoragePathsAndCachesExtraction(t *testing.T) {
	packageDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(filepath.Dir(packageDir), "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	service := NewService(packageDir, nil)
	version := "99.0.0"
	packagePath := filepath.Join(packageDir, "apache-seatunnel-"+version+"-bin.tar.gz")
	writeInstallerPackage(t, packagePath, version)
	first, err := service.ListAvailableVersions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.StoragePaths == nil || first.StoragePaths.PackagesDir != packageDir || first.StoragePaths.PluginsDir == "" || first.StoragePaths.OfflineBundlesDir == "" {
		t.Fatalf("unexpected storage paths: %+v", first.StoragePaths)
	}
	connector := filepath.Join(filepath.Dir(packageDir), "plugins", version, "connectors", "connector-jdbc.jar")
	if _, err := os.Stat(connector); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListAvailableVersions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(service.extractedBinState) != 1 {
		t.Fatalf("cache entries = %d, want 1", len(service.extractedBinState))
	}
}

func TestImportOfflineBundleByNameRejectsTraversalAndSymlink(t *testing.T) {
	service := NewService(t.TempDir(), nil)
	dir := service.offlineBundlesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "../x.tar.gz", "a/b.tar.gz", "a\\b.tar.gz", "x.zip"} {
		if _, err := service.ImportOfflineBundleByName(context.Background(), name); !errors.Is(err, ErrOfflineBundleInvalid) {
			t.Fatalf("name %q error = %v", name, err)
		}
	}
	target := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.tar.gz")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := service.ImportOfflineBundleByName(context.Background(), "link.tar.gz"); !errors.Is(err, ErrOfflineBundleInvalid) {
		t.Fatalf("symlink error = %v", err)
	}
}
