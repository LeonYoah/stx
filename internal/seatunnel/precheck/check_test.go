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

package precheck

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVersionAndPortRules(t *testing.T) {
	data := []byte("seatunnel: {engine: {telemetry: {metric: {enabled: true}}, http: {enable-http: true, port: 19090, enable-dynamic-port: false}}}")
	require.Equal(t, "ok", Inspect(EngineFile, Engine, "2.3.9", data).Status)
	for _, version := range []string{"2.3.8", "2.3.9", "3.0.0", " v2.3.13-SNAPSHOT ", "V3.0.0+build.7", "2.3"} {
		raw, err := Repair(Engine, version, []byte("seatunnel: {}"))
		require.NoError(t, err)
		c := Inspect(EngineFile, Engine, version, raw)
		if version == "2.3.8" || version == "2.3" {
			require.NotContains(t, string(raw), "enable-http")
			require.Empty(t, c.WarningKeys)
		} else {
			require.Contains(t, string(raw), "enable-http: true")
			require.Len(t, c.WarningKeys, 2)
			require.Equal(t, "warning", c.Status)
		}
	}
	for _, bad := range []string{"", "x: [", "x: 1\nx: 2", "---\nx: 1\n---\nx: 2", "seatunnel: broken", "seatunnel: {engine: {http: {enable-http: !!bool invalid}}}", "a: &alias {}\nb: *alias", "seatunnel: {engine: {http: {enable-http: secret}}}"} {
		_, err := Repair(Engine, "2.3.10", []byte(bad))
		require.Error(t, err)
	}
	c := Inspect(EngineFile, Engine, "3.0.0", []byte("seatunnel: {engine: {telemetry: {metric: {enabled: true}}, http: {enable-http: true, port: 65536, enable-dynamic-port: true}}}"))
	require.Equal(t, "warning", c.Status)
	require.Len(t, c.WarningKeys, 2)
}

func TestRepairRejectsUnparseableVersionWithoutBlockingInspection(t *testing.T) {
	for _, version := range []string{"", "  ", "unknown", "not-a-version", "3.bad.0", "v3", "2.3.9.bad"} {
		t.Run(version, func(t *testing.T) {
			for _, kind := range []string{Engine, Hazelcast} {
				raw, err := Repair(kind, version, []byte(kind+": {}"))
				require.Error(t, err)
				require.Nil(t, raw)
			}
			c := Inspect(EngineFile, Engine, version, []byte("seatunnel: {engine: {telemetry: {metric: {enabled: true}}}}"))
			require.Equal(t, "warning", c.Status)
			require.Contains(t, c.Impact, "unknown_version")
			require.Empty(t, c.MissingKeys)
		})
	}
}
