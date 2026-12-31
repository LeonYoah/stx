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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckPathReadyAllowsCreatablePath(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "checkpoint")

	result := CheckPathReady(target)
	if !result.Success {
		t.Fatalf("expected path to be creatable, got %+v", result)
	}
	if got := result.Details["parent"]; got != root {
		t.Fatalf("unexpected parent directory: %s", got)
	}
}

func TestCheckPathReadyAllowsMissingIntermediateDirectory(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "opt", "seatunnel-3.0.0")

	result := CheckPathReady(target)
	if !result.Success {
		t.Fatalf("expected nested path to be creatable, got %+v", result)
	}
	if got := result.Details["parent"]; got != root {
		t.Fatalf("ancestor = %s, want %s", got, root)
	}
}

func TestCheckPathReadyRejectsUnwritableAncestor(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	probe, err := os.Create(filepath.Join(root, ".probe"))
	if err == nil {
		probe.Close()
		_ = os.Remove(filepath.Join(root, ".probe"))
		t.Skip("process can still write this directory, so permission bits are not enforced")
	}

	result := CheckPathReady(filepath.Join(root, "seatunnel-3.0.0"))
	if result.Success {
		t.Fatalf("expected unwritable parent to fail, got %+v", result)
	}
	if !strings.Contains(result.Message, "cannot be created") {
		t.Fatalf("message = %q", result.Message)
	}
}

func TestCheckPathReadyAllowsCreatablePathWithTrailingSlash(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "checkpoint") + string(os.PathSeparator)

	result := CheckPathReady(target)
	if !result.Success {
		t.Fatalf("expected path with trailing slash to be creatable, got %+v", result)
	}
	if got := result.Details["parent"]; got != root {
		t.Fatalf("unexpected parent directory: %s", got)
	}
}

func TestCleanupDirectoryContentsKeepsDirectory(t *testing.T) {
	root := t.TempDir()
	nestedDir := filepath.Join(root, "imap", "nested")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("failed to create nested dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "state.bin"), []byte("abc"), 0o644); err != nil {
		t.Fatalf("failed to create state file: %v", err)
	}

	result := CleanupDirectoryContents(filepath.Join(root, "imap"))
	if !result.Success {
		t.Fatalf("expected cleanup to succeed, got %+v", result)
	}
	entries, err := os.ReadDir(filepath.Join(root, "imap"))
	if err != nil {
		t.Fatalf("failed to read cleaned dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected cleaned directory to be empty, got %d entries", len(entries))
	}
	if _, err := os.Stat(filepath.Join(root, "imap")); err != nil {
		t.Fatalf("expected parent directory to remain, got error %v", err)
	}
}

func TestStatPathExpandsHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	libDir := filepath.Join(home, ".stx", "agent", "lib")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(libDir, "stx-preview-sink.jar")
	if err := os.WriteFile(target, []byte("jar-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := StatPath("~/.stx/agent/lib/stx-preview-sink.jar")
	if err != nil {
		t.Fatalf("StatPath: %v", err)
	}
	if !got.Exists || got.IsDir || got.Path != target || got.SizeBytes != int64(len("jar-bytes")) {
		t.Fatalf("unexpected StatPath result: %+v", got)
	}
}

func TestStatPathUsesAgentProxyHomeForPreviewJarsOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("STX_JAVA_PROXY_HOME", home)
	t.Setenv("UNRELATED_HOME", home)
	lib := filepath.Join(home, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	const name = "stx-preview-sink-v3.jar"
	path := filepath.Join(lib, name)
	if err := os.WriteFile(path, []byte("preview"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "other.jar"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirs := STXJavaProxyLibDirs("/opt/seatunnel"); dirs[0] != lib || dirs[1] != "/usr/local/lib/stx-agent/lib" || dirs[4] != "/opt/seatunnel/lib" {
		t.Fatalf("dirs = %v", dirs)
	}
	const candidate = "$STX_JAVA_PROXY_HOME/lib/" + name
	if got, err := StatPath(candidate); err != nil || !got.Exists || got.Path != path {
		t.Fatalf("proxy home path = %+v, %v", got, err)
	}
	for _, input := range []string{"$UNRELATED_HOME/lib/" + name, "$STX_JAVA_PROXY_HOME/lib/other.jar", "$STX_JAVA_PROXY_HOME/lib/../lib/" + name} {
		if got, err := StatPath(input); err != nil || got.Exists || got.Path != input {
			t.Fatalf("unexpected expansion %q: %+v, %v", input, got, err)
		}
	}
	t.Setenv("STX_JAVA_PROXY_HOME", "")
	if got, err := StatPath(candidate); err != nil || got.Exists {
		t.Fatalf("unset proxy home resolved: %+v, %v", got, err)
	}
}
