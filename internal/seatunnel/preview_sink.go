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
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	PreviewSinkDefaultJarName            = "stx-preview-sink.jar"
	PreviewSinkEpochJarPattern           = "stx-preview-sink-%s.jar"
	PreviewSinkMinSeaTunnelVersion       = "2.3.9"
	PreviewSinkMaxTestedSeaTunnelVersion = "3.1.0"
	PreviewSinkMinJavaMajor              = 8
)

type PreviewSinkManifest struct {
	Version                   string
	MinSeaTunnelVersion       string
	MaxTestedSeaTunnelVersion string
	BytecodeRelease           int
}

type PreviewSinkCompatResult struct {
	Supported        bool
	UntestedWarning  bool
	Reason           string
	MinVersion       string
	MaxTestedVersion string
	ClusterVersion   string
}

func ReadPreviewSinkManifest(jarPath string) (*PreviewSinkManifest, error) {
	trimmed := strings.TrimSpace(jarPath)
	if trimmed == "" {
		return nil, fmt.Errorf("seatunnel: preview sink jar path is empty")
	}
	reader, err := zip.OpenReader(trimmed)
	if err != nil {
		return nil, fmt.Errorf("seatunnel: open preview sink jar %q: %w", trimmed, err)
	}
	defer reader.Close()

	for _, file := range reader.File {
		if !strings.EqualFold(strings.TrimSpace(file.Name), "META-INF/MANIFEST.MF") {
			continue
		}
		rc, openErr := file.Open()
		if openErr != nil {
			return nil, fmt.Errorf("seatunnel: open manifest in %q: %w", trimmed, openErr)
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, 256*1024))
		_ = rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("seatunnel: read manifest in %q: %w", trimmed, readErr)
		}
		return parsePreviewSinkManifestContent(string(raw)), nil
	}
	return nil, fmt.Errorf("seatunnel: META-INF/MANIFEST.MF not found in %q", trimmed)
}

func parsePreviewSinkManifestContent(raw string) *PreviewSinkManifest {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	unfolded := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(line, " ") && len(unfolded) > 0 {
			unfolded[len(unfolded)-1] += strings.TrimPrefix(line, " ")
			continue
		}
		unfolded = append(unfolded, line)
	}
	attrs := make(map[string]string, len(unfolded))
	for _, line := range unfolded {
		if strings.TrimSpace(line) == "" {
			if len(attrs) > 0 {
				break
			}
			continue
		}
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		if key != "" {
			attrs[key] = val
		}
	}
	manifest := &PreviewSinkManifest{
		Version:                   attrs["stx-preview-sink-version"],
		MinSeaTunnelVersion:       attrs["stx-min-seatunnel-version"],
		MaxTestedSeaTunnelVersion: attrs["stx-max-tested-seatunnel-version"],
	}
	if rawRelease := strings.TrimSpace(attrs["stx-bytecode-release"]); rawRelease != "" {
		if parsed, err := strconv.Atoi(rawRelease); err == nil {
			manifest.BytecodeRelease = parsed
		}
	}
	return manifest
}

func PreviewSinkJarCandidates(seaTunnelVersion string) []string {
	trimmed := strings.TrimSpace(seaTunnelVersion)
	if trimmed == "" {
		return []string{PreviewSinkDefaultJarName}
	}
	normalized := trimmed
	if strings.HasPrefix(normalized, "V") {
		normalized = "v" + normalized[1:]
	}
	if _, ok := parseSemverTuple(normalized); !ok &&
		!strings.EqualFold(normalized, STXJavaProxyEpochV2) &&
		!strings.EqualFold(normalized, STXJavaProxyEpochV3) {
		return []string{PreviewSinkDefaultJarName}
	}
	epoch := strings.TrimSpace(ProxyEpochForVersion(strings.ToLower(normalized)))
	if epoch == "" {
		return []string{PreviewSinkDefaultJarName}
	}
	epochJar := fmt.Sprintf(PreviewSinkEpochJarPattern, epoch)
	if epochJar == PreviewSinkDefaultJarName {
		return []string{PreviewSinkDefaultJarName}
	}
	return []string{epochJar, PreviewSinkDefaultJarName}
}

func EvaluatePreviewSinkCompatibility(clusterVersion string, manifest *PreviewSinkManifest) PreviewSinkCompatResult {
	minVersion := PreviewSinkMinSeaTunnelVersion
	maxTestedVersion := PreviewSinkMaxTestedSeaTunnelVersion
	if manifest != nil {
		if v := strings.TrimSpace(manifest.MinSeaTunnelVersion); v != "" {
			minVersion = v
		}
		if v := strings.TrimSpace(manifest.MaxTestedSeaTunnelVersion); v != "" {
			maxTestedVersion = v
		}
	}
	trimmedCluster := strings.TrimSpace(clusterVersion)
	result := PreviewSinkCompatResult{
		Supported:        true,
		MinVersion:       minVersion,
		MaxTestedVersion: maxTestedVersion,
		ClusterVersion:   trimmedCluster,
	}
	clusterSemver, ok := parseSemverTuple(trimmedCluster)
	if !ok {
		return result
	}
	if minSemver, minOK := parseSemverTuple(minVersion); minOK && compareSemverTuples(clusterSemver, minSemver) < 0 {
		result.Supported = false
		result.Reason = "below_min_version"
		return result
	}
	if maxSemver, maxOK := parseSemverTuple(maxTestedVersion); maxOK && compareSemverTuples(clusterSemver, maxSemver) > 0 {
		result.UntestedWarning = true
		result.Reason = "above_max_tested_version"
		return result
	}
	return result
}

func IsParseableVersion(raw string) bool {
	_, ok := parseSemverTuple(raw)
	return ok
}

func parseSemverTuple(raw string) ([3]int, bool) {
	var out [3]int
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out, false
	}
	trimmed = strings.TrimPrefix(trimmed, "v")
	trimmed = strings.TrimPrefix(trimmed, "V")
	if dash := strings.IndexAny(trimmed, "-+"); dash >= 0 {
		trimmed = trimmed[:dash]
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return out, false
	}
	for i := 0; i < 3 && i < len(parts); i++ {
		num, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || num < 0 {
			return [3]int{}, false
		}
		out[i] = num
	}
	return out, true
}

func compareSemverTuples(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}
