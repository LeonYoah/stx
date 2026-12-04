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
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const managedInstallMarkerFileName = ".stx-managed"

func RemoveManagedInstallDir(installDir string) (string, error) {
	clean, err := validateManagedInstallDir(installDir)
	if err != nil {
		return "", err
	}

	if err := os.RemoveAll(clean); err != nil {
		return "", fmt.Errorf("failed to remove installation directory: %w", err)
	}
	return clean, nil
}

func WriteManagedInstallMarker(installDir string) error {
	return writeManagedInstallMarkerWithChecksum(installDir, "")
}

func writeManagedInstallMarkerWithChecksum(installDir, checksum string) error {
	clean, err := normalizeInstallDirPath(installDir)
	if err != nil {
		return err
	}
	content := "managed_by=stx-agent\n"
	if checksum != "" {
		content += "package_sha256=" + strings.ToLower(strings.TrimSpace(checksum)) + "\n"
	}
	return os.WriteFile(filepath.Join(clean, managedInstallMarkerFileName), []byte(content), 0644)
}

func readManagedInstallMarkerChecksum(installDir string) string {
	content, err := os.ReadFile(filepath.Join(installDir, managedInstallMarkerFileName))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(content), "\n") {
		if value, ok := strings.CutPrefix(line, "package_sha256="); ok {
			return strings.ToLower(strings.TrimSpace(value))
		}
	}
	return ""
}

func hasExtractedInstallLayout(installDir string) bool {
	requiredFiles := []string{
		filepath.Join(installDir, "bin", "seatunnel-cluster.sh"),
		filepath.Join(installDir, "config", "seatunnel.yaml"),
	}
	for _, path := range requiredFiles {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return false
		}
	}
	libInfo, err := os.Stat(filepath.Join(installDir, "lib"))
	return err == nil && libInfo.IsDir()
}

func validateManagedInstallDir(installDir string) (string, error) {
	clean, err := normalizeInstallDirPath(installDir)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(clean)
	if err != nil {
		if os.IsNotExist(err) {
			return clean, nil
		}
		return "", fmt.Errorf("failed to access install_dir %s: %w", clean, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("install_dir must be a directory: %s", clean)
	}
	if hasManagedInstallMarker(clean) {
		return clean, nil
	}
	return "", fmt.Errorf("install_dir is not a managed SeaTunnel installation; for safety, please remove it manually: %s", clean)
}

func normalizeInstallDirPath(installDir string) (string, error) {
	trimmed := strings.TrimSpace(installDir)
	if trimmed == "" {
		return "", fmt.Errorf("install_dir is required")
	}

	clean := filepath.Clean(trimmed)
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("install_dir must be an absolute path: %s", clean)
	}
	if filepath.Dir(clean) == clean {
		return "", fmt.Errorf("install_dir is not allowed: %s", clean)
	}
	return clean, nil
}

func hasManagedInstallMarker(installDir string) bool {
	info, err := os.Stat(filepath.Join(installDir, managedInstallMarkerFileName))
	return err == nil && !info.IsDir()
}
