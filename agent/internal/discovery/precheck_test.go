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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrecheckActiveAndRoleFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	require.NoError(t, os.Mkdir(cfg, 0700))
	write := func(name, text string) string {
		p := filepath.Join(cfg, name)
		require.NoError(t, os.WriteFile(p, []byte(text), 0600))
		return p
	}
	write("seatunnel.yaml", "seatunnel: {engine: {telemetry: {metric: {enabled: true}}}}")
	for role, name := range map[string]string{"hybrid": "hazelcast.yaml", "master": "hazelcast-master.yaml", "worker": "hazelcast-worker.yaml"} {
		write(name, "hazelcast: {network: {rest-api: {enabled: true, endpoint-groups: {CLUSTER_WRITE: {enabled: true}, DATA: {enabled: true}}}}}")
		p := &DiscoveredProcess{Role: role, InstallDir: dir, Version: "2.3.8"}
		r := NewConfigReader()
		r.CheckProcess(p, "")
		require.Equal(t, name, p.ConfigChecks[0].ConfigFile)
		require.Equal(t, "ok", p.ConfigChecks[0].Status)
		require.Equal(t, "ok", p.ConfigChecks[1].Status)
		active := write("custom.yaml", "hazelcast: {password: never-output, network: {rest-api: {enabled: false}}}")
		r.CheckProcess(p, ActiveHazelcastConfig("java -Dhazelcast.config=file:"+active+" -r "+role))
		c := p.ConfigChecks[0]
		require.Equal(t, "custom.yaml", c.ConfigFile)
		require.Len(t, c.MissingKeys, 2)
		require.Len(t, c.DisabledKeys, 1)
		require.Contains(t, c.SuggestedYAML, "CLUSTER_WRITE")
		raw, _ := json.Marshal(p)
		require.False(t, strings.Contains(string(raw), "never-output"))
		require.Equal(t, "missing", c.Status)
		r.CheckProcess(p, active+".absent")
		require.Equal(t, "unreadable", p.ConfigChecks[0].Status)
		write("custom.yaml", "bad: [")
		r.CheckProcess(p, active)
		require.Equal(t, "unreadable", p.ConfigChecks[0].Status)
	}
}

func TestPrecheckActiveFileAndProcessIdentity(t *testing.T) {
	scanner := NewProcessScanner()
	line := "java -Dhazelcast.config=file:///opt/st-other/config/active.yml " + SeaTunnelMainClass + " -r worker"
	require.True(t, scanner.MatchesNode(line, "/opt/st-other", "worker"))
	require.False(t, scanner.MatchesNode(line, "/opt/st", "worker"))
	require.False(t, scanner.MatchesNode(line, "/opt/st-other", "master"))
	require.Equal(t, "/opt/st-other/config/active.yml", ActiveHazelcastConfig(line))
	p := &DiscoveredProcess{Role: "worker", InstallDir: t.TempDir()}
	NewConfigReader().CheckProcess(p, "https://user:secret@example.test/test.yaml?token=secret")
	require.Equal(t, "unreadable", p.ConfigChecks[0].Status)
	require.NotContains(t, p.ConfigChecks[0].ConfigFile, "secret")
}

func TestPrecheckOutOfRangePortRemainsAdvisory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "config"), 0700))
	raw := []byte("seatunnel: {engine: {telemetry: {metric: {enabled: true}}, http: {enable-http: true, port: 99999, enable-dynamic-port: false}}}")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config", "seatunnel.yaml"), raw, 0600))
	r := NewConfigReader()
	require.Zero(t, r.ReadAPIPort(dir))
	p := &DiscoveredProcess{InstallDir: dir, Role: "hybrid", Version: "2.3.10"}
	r.CheckProcess(p, "")
	for _, c := range p.ConfigChecks {
		if c.ConfigFile == "seatunnel.yaml" {
			require.Equal(t, "warning", c.Status)
			require.Contains(t, c.WarningKeys, "seatunnel.engine.http.port")
			return
		}
	}
	t.Fatal("missing engine check")
}
