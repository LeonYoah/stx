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
	"testing"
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
