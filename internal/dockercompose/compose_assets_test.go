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

package dockercompose

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type composeVolumeFile struct {
	Services map[string]struct {
		Volumes []string `yaml:"volumes"`
	} `yaml:"services"`
}

func TestComposeBackendDoesNotMaskBundledLibAssets(t *testing.T) {
	root := repoRoot(t)
	var cf composeVolumeFile
	if err := yaml.Unmarshal([]byte(readFile(t, filepath.Join(root, "deploy", "docker", "compose.base.yml"))), &cf); err != nil {
		t.Fatalf("parse compose.base.yml: %v", err)
	}
	backend, ok := cf.Services["stx-backend"]
	if !ok {
		t.Fatal("compose.base.yml missing stx-backend service")
	}

	targets := map[string]string{}
	for _, spec := range backend.Volumes {
		parts := strings.Split(spec, ":")
		if len(parts) < 2 {
			continue
		}
		targets[parts[1]] = parts[0]
	}

	if src, masked := targets["/opt/stx/lib"]; masked {
		t.Fatalf("compose.base.yml must not mount bare /opt/stx/lib (got %s:/opt/stx/lib)", src)
	}
	for target, wantSrc := range map[string]string{
		"/opt/stx/lib/packages":        "./data/stx-lib/packages",
		"/opt/stx/lib/plugins":         "./data/stx-lib/plugins",
		"/opt/stx/lib/offline-bundles": "./data/stx-lib/offline-bundles",
	} {
		if got := targets[target]; got != wantSrc {
			t.Errorf("compose.base.yml mount %s = %q, want %q", target, got, wantSrc)
		}
	}
}

func TestDockerEntrypointsRefreshBundledLibAssets(t *testing.T) {
	root := repoRoot(t)
	cases := []struct {
		name      string
		scriptRel string
		args      []string
		extraEnv  []string
	}{
		{
			name:      "backend-entrypoint",
			scriptRel: filepath.Join(".github", "docker", "backend-entrypoint.sh"),
			args:      []string{"true"},
		},
		{
			name:      "all-in-one-entrypoint",
			scriptRel: filepath.Join(".github", "docker", "all-in-one-entrypoint.sh"),
			extraEnv:  []string{"FRONTEND_ENABLE=false"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scriptPath := filepath.Join(root, tc.scriptRel)
			body := readFile(t, scriptPath)
			if strings.Contains(body, "cp -rn") {
				t.Fatalf("%s must not use cp -rn, which keeps stale agent/proxy binaries across upgrades", tc.scriptRel)
			}

			baseDir := t.TempDir()
			writeFixtureFile(t, filepath.Join(baseDir, "stx"), "#!/usr/bin/env bash\nexit 0\n", 0o755)
			writeFixtureFile(t, filepath.Join(baseDir, "lib", "agent", "stx-agent-linux-amd64"), "old-amd64-v1.3.6", 0o644)
			writeFixtureFile(t, filepath.Join(baseDir, "lib", "agent", "stx-agent-linux-arm64"), "old-arm64-v1.3.6", 0o644)
			writeFixtureFile(t, filepath.Join(baseDir, "lib", "stx-java-proxy-v2.jar"), "old-proxy-v2", 0o644)
			writeFixtureFile(t, filepath.Join(baseDir, "lib", "stx-java-proxy-v3.jar"), "old-proxy-v3", 0o644)
			writeFixtureFile(t, filepath.Join(baseDir, "lib", "packages", "apache-seatunnel-2.3.13-bin.tar.gz"), "user-package-bytes", 0o644)
			writeFixtureFile(t, filepath.Join(baseDir, "lib", "plugins", "connector-jdbc.jar"), "user-plugin-bytes", 0o644)

			writeFixtureFile(t, filepath.Join(baseDir, "default-lib", "agent", "stx-agent-linux-amd64"), "new-amd64-v1.6.0", 0o755)
			writeFixtureFile(t, filepath.Join(baseDir, "default-lib", "agent", "stx-agent-linux-arm64"), "new-arm64-v1.6.0", 0o755)
			writeFixtureFile(t, filepath.Join(baseDir, "default-lib", "stx-java-proxy-v2.jar"), "new-proxy-v2", 0o644)
			writeFixtureFile(t, filepath.Join(baseDir, "default-lib", "stx-java-proxy-v3.jar"), "new-proxy-v3", 0o644)

			cmdArgs := append([]string{scriptPath}, tc.args...)
			cmd := exec.Command("bash", cmdArgs...)
			cmd.Env = append(os.Environ(), "STX_BASE_DIR="+baseDir)
			cmd.Env = append(cmd.Env, tc.extraEnv...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("run %s: %v\noutput:\n%s", tc.scriptRel, err, string(out))
			}

			for rel, want := range map[string]string{
				filepath.Join("lib", "agent", "stx-agent-linux-amd64"):                 "new-amd64-v1.6.0",
				filepath.Join("lib", "agent", "stx-agent-linux-arm64"):                 "new-arm64-v1.6.0",
				filepath.Join("lib", "stx-java-proxy-v2.jar"):                          "new-proxy-v2",
				filepath.Join("lib", "stx-java-proxy-v3.jar"):                          "new-proxy-v3",
				filepath.Join("lib", "packages", "apache-seatunnel-2.3.13-bin.tar.gz"): "user-package-bytes",
				filepath.Join("lib", "plugins", "connector-jdbc.jar"):                  "user-plugin-bytes",
			} {
				got := readFile(t, filepath.Join(baseDir, rel))
				if got != want {
					t.Errorf("%s: %s = %q, want %q", tc.name, rel, got, want)
				}
			}

			for _, bin := range []string{"stx-agent-linux-amd64", "stx-agent-linux-arm64"} {
				fi, err := os.Stat(filepath.Join(baseDir, "lib", "agent", bin))
				if err != nil {
					t.Fatalf("stat %s: %v", bin, err)
				}
				if fi.Mode()&0o111 == 0 {
					t.Errorf("%s: %s lost executable mode (%v)", tc.name, bin, fi.Mode())
				}
			}
		})
	}
}

func writeFixtureFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}
