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

package discovery

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
	"gopkg.in/yaml.v3"
)

type VersionDetector struct{}

func NewVersionDetector() *VersionDetector {
	return &VersionDetector{}
}

func (d *VersionDetector) DetectVersion(installDir string) string {
	if version := d.detectFromConnectors(installDir); version != "" {
		return version
	}

	if version := d.detectFromLib(installDir); version != "" {
		return version
	}

	return "unknown"
}

func (d *VersionDetector) detectFromConnectors(installDir string) string {
	connectorsDir := filepath.Join(installDir, "connectors")
	entries, err := os.ReadDir(connectorsDir)
	if err != nil {
		return ""
	}

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "connector-fake-") && strings.HasSuffix(name, ".jar") {
			version := strings.TrimPrefix(name, "connector-fake-")
			version = strings.TrimSuffix(version, ".jar")
			return version
		}
	}

	return ""
}

func (d *VersionDetector) detectFromLib(installDir string) string {
	libDir := filepath.Join(installDir, "lib")
	entries, err := os.ReadDir(libDir)
	if err != nil {
		return ""
	}

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "seatunnel-engine-core-") && strings.HasSuffix(name, ".jar") {
			version := strings.TrimPrefix(name, "seatunnel-engine-core-")
			version = strings.TrimSuffix(version, ".jar")
			return version
		}
	}

	return ""
}

type ConfigReader struct{}

func NewConfigReader() *ConfigReader {
	return &ConfigReader{}
}

func (r *ConfigReader) ReadHazelcastPort(installDir, role string) int {
	return r.ReadHazelcastPortPrefer(installDir, role, "")
}

func (r *ConfigReader) ReadHazelcastPortPrefer(installDir, role, activeConfigPath string) int {
	if path := strings.TrimSpace(activeConfigPath); path != "" {
		if port := r.parseHazelcastPort(path); port > 0 {
			return port
		}
	}

	configDir := filepath.Join(installDir, "config")

	configFile := HazelcastPath(installDir, role, "")

	port := r.parseHazelcastPort(configFile)
	if port == 0 {
		port = r.parseHazelcastPort(filepath.Join(configDir, "hazelcast.yaml"))
	}

	if port == 0 {
		if role == "worker" {
			return 5802
		}
		return 5801
	}

	return port
}

func (r *ConfigReader) ReadHazelcastClusterName(installDir, role string) string {
	configDir := filepath.Join(installDir, "config")

	configFile := HazelcastPath(installDir, role, "")

	name := r.parseHazelcastClusterName(configFile)
	if name == "" && configFile != filepath.Join(configDir, "hazelcast.yaml") {
		name = r.parseHazelcastClusterName(filepath.Join(configDir, "hazelcast.yaml"))
	}

	return name
}

func (r *ConfigReader) parseHazelcastClusterName(filePath string) string {
	content, err := readYAMLFile(filePath)
	if err != nil {
		return ""
	}

	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return ""
	}
	if len(root.Content) == 0 {
		return ""
	}

	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return ""
	}

	for i := 0; i+1 < len(doc.Content); i += 2 {
		keyNode := doc.Content[i]
		valNode := doc.Content[i+1]
		if keyNode.Value == "hazelcast" && valNode.Kind == yaml.MappingNode {
			for j := 0; j+1 < len(valNode.Content); j += 2 {
				k := valNode.Content[j]
				v := valNode.Content[j+1]
				if k.Value == "cluster-name" {
					return strings.TrimSpace(v.Value)
				}
			}
		}
	}

	return ""
}

func (r *ConfigReader) parseHazelcastPort(filePath string) int {
	content, err := readYAMLFile(filePath)
	if err != nil {
		return 0
	}

	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil || len(root.Content) == 0 {
		return 0
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return 0
	}

	if hazelcast := findYAMLMappingChild(doc, "hazelcast"); hazelcast != nil {
		if port := hazelcastNetworkPort(hazelcast); port > 0 {
			return port
		}
	}
	return hazelcastNetworkPort(doc)
}

func hazelcastNetworkPort(root *yaml.Node) int {
	network := findYAMLMappingChild(root, "network")
	if network == nil {
		return 0
	}
	portNode := findYAMLMappingChild(network, "port")
	if portNode == nil {
		return 0
	}
	if portNode.Kind == yaml.ScalarNode {
		return positivePortValue(portNode.Value)
	}
	if portNode.Kind == yaml.MappingNode {
		if nested := findYAMLMappingChild(portNode, "port"); nested != nil {
			return positivePortValue(nested.Value)
		}
	}
	return 0
}

func findYAMLMappingChild(parent *yaml.Node, key string) *yaml.Node {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			return parent.Content[i+1]
		}
	}
	return nil
}

func positivePortValue(raw string) int {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port <= 0 || port > 65535 {
		return 0
	}
	return port
}

func (r *ConfigReader) ReadAPIPort(installDir string) int {
	data, err := readYAMLFile(filepath.Join(installDir, "config", precheck.EngineFile))
	if err != nil {
		return 0
	}
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return 0
	}
	n := doc.Content[0]
	for _, key := range strings.Split(precheck.HTTPPort, ".") {
		n = findYAMLMappingChild(n, key)
	}
	if n == nil {
		return 0
	}
	return positivePortValue(n.Value)
}

type ConfigParser struct {
	detector *VersionDetector
}

func NewConfigParser() *ConfigParser {
	return &ConfigParser{
		detector: NewVersionDetector(),
	}
}

type ClusterConfig struct {
	ClusterName   string            `json:"cluster_name"`
	HazelcastPort int               `json:"hazelcast_port"`
	Members       []string          `json:"members"`
	Version       string            `json:"version"`
	Extra         map[string]string `json:"extra"`
}

func (p *ConfigParser) ParseClusterConfig(installDir string, _ string) (*ClusterConfig, error) {
	return &ClusterConfig{
		ClusterName:   "seatunnel",
		HazelcastPort: 5801,
		Version:       p.detector.DetectVersion(installDir),
		Extra:         make(map[string]string),
	}, nil
}

func HazelcastPath(dir, role, active string) string {
	if active != "" {
		return precheck.ActiveFile(active)
	}
	return filepath.Join(dir, "config", precheck.HazelcastFile(role))
}

func readYAMLFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > precheck.MaxSize {
		return nil, precheck.ErrUnsafe
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, precheck.MaxSize+1))
	if err != nil || len(data) > precheck.MaxSize {
		return nil, precheck.ErrUnsafe
	}
	return data, nil
}

func readCheck(path, kind, version string) precheck.Check {
	var data []byte
	if filepath.IsAbs(path) {
		data, _ = readYAMLFile(path)
	}
	return precheck.Inspect(filepath.Base(path), kind, version, data)
}

func (r *ConfigReader) CheckProcess(p *DiscoveredProcess, active string) {
	path := HazelcastPath(p.InstallDir, p.Role, active)
	if active != "" && filepath.IsAbs(path) {
		p.ClusterName = r.parseHazelcastClusterName(path)
	}
	p.ConfigChecks = []precheck.Check{readCheck(path, precheck.Hazelcast, p.Version), readCheck(filepath.Join(p.InstallDir, "config", precheck.EngineFile), precheck.Engine, p.Version)}
}
