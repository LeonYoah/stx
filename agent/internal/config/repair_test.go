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

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRepairConfigBackupAndConflict(t *testing.T) {
	for _, scenario := range []string{"ok", "backup_failure", "conflict", "symlink", "outside", "inactive", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			cfg := filepath.Join(root, "config")
			require.NoError(t, os.Mkdir(cfg, 0700))
			path := filepath.Join(cfg, "seatunnel.yaml")
			old := []byte("seatunnel:\n  engine:\n    http: {port: 19191, enable-http: false}\n    custom: original\n")
			require.NoError(t, os.WriteFile(path, old, 0640))
			target := RepairTarget{Dir: root, Path: path, Kind: "seatunnel", Version: "2.3.13", PID: 212}
			m := NewManager()
			rev, err := m.RepairConfig(target, "")
			require.NoError(t, err)
			require.NoDirExists(t, filepath.Join(root, "config_backups"))
			switch scenario {
			case "backup_failure":
				require.NoError(t, os.WriteFile(filepath.Join(root, "config_backups"), []byte("x"), 0600))
			case "conflict":
				old = append(old, []byte("other: new\n")...)
				require.NoError(t, os.WriteFile(path, old, 0600))
			case "symlink":
				target.Path = filepath.Join(cfg, "link.yaml")
				target.Kind = "hazelcast"
				require.NoError(t, os.Symlink(path, target.Path))
			case "outside":
				target.Path = filepath.Join(root, "seatunnel.yaml")
			case "inactive":
				target.PID++
			case "invalid":
				target.Kind = "unknown"
			}
			result, err := m.RepairConfig(target, rev)
			data, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			if scenario != "ok" {
				require.Error(t, err)
				require.Equal(t, old, data)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "updated", result)
			require.Contains(t, string(data), "19191")
			require.Contains(t, string(data), "custom: original")
			require.Contains(t, string(data), "enable-http: true")
			require.NotContains(t, string(data), "enable-dynamic-port")
			require.Contains(t, string(data), "metric:")
			info, _ := os.Stat(path)
			require.Equal(t, os.FileMode(0640), info.Mode().Perm())
			rev, err = m.RepairConfig(target, "")
			require.NoError(t, err)
			result, err = m.RepairConfig(target, rev)
			require.NoError(t, err)
			require.Equal(t, "unchanged", result)
			files, err := filepath.Glob(filepath.Join(root, "config_backups", "*.bak"))
			require.NoError(t, err)
			require.Len(t, files, 1)
			backup, err := os.ReadFile(files[0])
			require.NoError(t, err)
			require.Equal(t, old, backup)
		})
	}
}

func TestRepairVersionAndRevisionAreIndependent(t *testing.T) {
	for _, kind := range []string{"seatunnel", "hazelcast"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(root, "config"), 0700))
			target := RepairTarget{Dir: root, Path: filepath.Join(root, "config", kind+".yaml"), Kind: kind, PID: 12, Version: "v2.3.13-SNAPSHOT"}
			original := []byte(kind + ": {}\n")
			require.NoError(t, os.WriteFile(target.Path, original, 0600))
			m := NewManager()
			revision, err := m.RepairConfig(target, "")
			require.NoError(t, err)
			reject := func(candidate RepairTarget, expected string) {
				t.Helper()
				_, err := m.RepairConfig(candidate, expected)
				require.Error(t, err)
				require.NoDirExists(t, filepath.Join(root, "config_backups"))
				data, err := os.ReadFile(candidate.Path)
				require.NoError(t, err)
				require.Equal(t, original, data)
			}
			for _, version := range []string{"not-a-version", "", "unknown", "2.invalid.9"} {
				invalid := target
				invalid.Version = version
				reject(invalid, "")
				reject(invalid, revision)
			}
			changed := target
			changed.Version = "3.0.0"
			reject(changed, revision)
			reject(target, "stale")
			result, err := m.RepairConfig(target, revision)
			require.NoError(t, err)
			require.Equal(t, "updated", result)
			backups, err := os.ReadDir(filepath.Join(root, "config_backups"))
			require.NoError(t, err)
			require.Len(t, backups, 1)
		})
	}
}
