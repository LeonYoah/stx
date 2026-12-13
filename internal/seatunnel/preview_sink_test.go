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

package seatunnel

import (
	"archive/zip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReadPreviewSinkManifest(t *testing.T) {
	dir := t.TempDir()
	jarPath := filepath.Join(dir, PreviewSinkDefaultJarName)
	file, err := os.Create(jarPath)
	if err != nil {
		t.Fatalf("create jar: %v", err)
	}
	zw := zip.NewWriter(file)
	w, err := zw.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatalf("create manifest entry: %v", err)
	}
	_, err = w.Write([]byte(
		"Manifest-Version: 1.0\r\n" +
			"Stx-Preview-Sink-Version: 1.0.\r\n 0\r\n" +
			"stx-min-seatunnel-version: 2.3.9\r\n" +
			"Stx-Max-Tested-SeaTunnel-Version: 3.1.0\r\n" +
			"Stx-Bytecode-Release: 8\r\n\r\n" +
			"Name: io/github/leonyoah/stx/preview/Ignored.class\r\n" +
			"Stx-Min-SeaTunnel-Version: 9.9.9\r\n"))
	if err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}

	got, err := ReadPreviewSinkManifest(jarPath)
	if err != nil {
		t.Fatalf("ReadPreviewSinkManifest: %v", err)
	}
	if got.Version != "1.0.0" {
		t.Fatalf("Version = %q, want 1.0.0", got.Version)
	}
	if got.MinSeaTunnelVersion != "2.3.9" {
		t.Fatalf("MinSeaTunnelVersion = %q, want 2.3.9", got.MinSeaTunnelVersion)
	}
	if got.MaxTestedSeaTunnelVersion != "3.1.0" {
		t.Fatalf("MaxTestedSeaTunnelVersion = %q, want 3.1.0", got.MaxTestedSeaTunnelVersion)
	}
	if got.BytecodeRelease != 8 {
		t.Fatalf("BytecodeRelease = %d, want 8", got.BytecodeRelease)
	}
}

func TestPreviewSinkJarCandidates(t *testing.T) {
	if got := PreviewSinkJarCandidates("2.3.13"); !reflect.DeepEqual(got, []string{"stx-preview-sink-v2.jar", "stx-preview-sink.jar"}) {
		t.Fatalf("2.3.13 candidates = %v", got)
	}
	if got := PreviewSinkJarCandidates("3.1.0"); !reflect.DeepEqual(got, []string{"stx-preview-sink-v3.jar", "stx-preview-sink.jar"}) {
		t.Fatalf("3.1.0 candidates = %v", got)
	}
	if got := PreviewSinkJarCandidates("V3.1.0"); !reflect.DeepEqual(got, []string{"stx-preview-sink-v3.jar", "stx-preview-sink.jar"}) {
		t.Fatalf("V3.1.0 candidates = %v", got)
	}
	if got := PreviewSinkJarCandidates("dev"); !reflect.DeepEqual(got, []string{"stx-preview-sink.jar"}) {
		t.Fatalf("dev candidates = %v", got)
	}
	if got := PreviewSinkJarCandidates(""); !reflect.DeepEqual(got, []string{"stx-preview-sink.jar"}) {
		t.Fatalf("empty candidates = %v", got)
	}
	if _, ok := parseSemverTuple("2.3.9.bad"); ok {
		t.Fatalf("expected 4-segment version to fail parsing")
	}
}

func TestEvaluatePreviewSinkCompatibility(t *testing.T) {
	manifest := &PreviewSinkManifest{
		Version:                   "1.0.0",
		MinSeaTunnelVersion:       "2.3.9",
		MaxTestedSeaTunnelVersion: "3.1.0",
		BytecodeRelease:           8,
	}

	below := EvaluatePreviewSinkCompatibility("2.3.8", manifest)
	if below.Supported || below.Reason != "below_min_version" {
		t.Fatalf("2.3.8 got %+v", below)
	}

	for _, ver := range []string{"2.3.9", "2.3.13", "3.0.0", "v3.1.0"} {
		res := EvaluatePreviewSinkCompatibility(ver, manifest)
		if !res.Supported || res.UntestedWarning || res.Reason != "" {
			t.Fatalf("%s got %+v", ver, res)
		}
	}

	above := EvaluatePreviewSinkCompatibility("3.2.0", manifest)
	if !above.Supported || !above.UntestedWarning || above.Reason != "above_max_tested_version" {
		t.Fatalf("3.2.0 got %+v", above)
	}

	unknown := EvaluatePreviewSinkCompatibility("dev", manifest)
	if !unknown.Supported || unknown.UntestedWarning {
		t.Fatalf("unknown version got %+v", unknown)
	}
}
