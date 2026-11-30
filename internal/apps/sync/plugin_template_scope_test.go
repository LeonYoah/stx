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

package sync

import (
	"slices"
	"testing"
)

func TestFilterScopedPluginOptionsRemovesCrossConnectorAndSinkLeakageForFakeSource(t *testing.T) {
	options := []SyncPluginOptionDescriptor{
		{
			Key:             "row.num",
			Origins:         []string{"OPTION_RULE"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.fake.source.FakeSourceFactory"},
		},
		{
			Key:             "split.read-interval",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.fake.config.FakeSourceOptions"},
			Advanced:        true,
		},
		{
			Key:             "dag-parsing.mode",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.api.options.SourceConnectorCommonOptions"},
			Advanced:        true,
		},
		{
			Key:             "data_save_mode",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcSinkOptions"},
			Advanced:        true,
		},
		{
			Key:             "schema_save_mode",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcSinkOptions"},
			Advanced:        true,
		},
		{
			Key:             "multi_table_sink_replica",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.api.options.SinkConnectorCommonOptions"},
			Advanced:        true,
		},
		{
			Key:             "checkpoint.interval",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.api.options.EnvCommonOptions"},
			Advanced:        true,
		},
		{
			Key:             "json.fail_on_missing_field",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.format.json.JsonFormatOptions"},
			Advanced:        true,
		},
		{
			Key:             "slot-service.dynamic-slot",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.engine.common.config.server.ServerConfigOptions"},
			Advanced:        true,
		},
	}

	filtered := filterScopedPluginOptions("source", "FakeSource", options)
	keys := make([]string, 0, len(filtered))
	for _, item := range filtered {
		keys = append(keys, item.Key)
	}

	expected := []string{"row.num", "split.read-interval", "dag-parsing.mode"}
	if !slices.Equal(keys, expected) {
		t.Fatalf("unexpected scoped options for FakeSource: got=%v want=%v", keys, expected)
	}
}

func TestFilterScopedPluginOptionsSeparatesJdbcSourceAndSink(t *testing.T) {
	shared := []SyncPluginOptionDescriptor{
		{
			Key:             "url",
			Origins:         []string{"OPTION_RULE"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.source.JdbcSourceFactory"},
		},
		{
			Key:             "driver",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcCommonOptions"},
		},
		{
			Key:             "partition_column",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcSourceOptions"},
		},
		{
			Key:             "data_save_mode",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcSinkOptions"},
		},
	}

	sourceFiltered := filterScopedPluginOptions("source", "Jdbc", shared)
	sourceKeys := make([]string, 0, len(sourceFiltered))
	for _, item := range sourceFiltered {
		sourceKeys = append(sourceKeys, item.Key)
	}
	if slices.Contains(sourceKeys, "data_save_mode") {
		t.Fatalf("Jdbc source must not include data_save_mode: %v", sourceKeys)
	}
	if !slices.Contains(sourceKeys, "driver") || !slices.Contains(sourceKeys, "partition_column") {
		t.Fatalf("Jdbc source should retain JdbcCommonOptions and JdbcSourceOptions: %v", sourceKeys)
	}

	sinkInput := []SyncPluginOptionDescriptor{
		{
			Key:             "url",
			Origins:         []string{"OPTION_RULE"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.sink.JdbcSinkFactory"},
		},
		{
			Key:             "driver",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcCommonOptions"},
		},
		{
			Key:             "partition_column",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcSourceOptions"},
		},
		{
			Key:             "data_save_mode",
			Origins:         []string{"FIELD_SCAN"},
			DeclaredClasses: []string{"org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcSinkOptions"},
		},
	}

	sinkFiltered := filterScopedPluginOptions("sink", "Jdbc", sinkInput)
	sinkKeys := make([]string, 0, len(sinkFiltered))
	for _, item := range sinkFiltered {
		sinkKeys = append(sinkKeys, item.Key)
	}
	if slices.Contains(sinkKeys, "partition_column") {
		t.Fatalf("Jdbc sink must not include partition_column: %v", sinkKeys)
	}
	if !slices.Contains(sinkKeys, "driver") || !slices.Contains(sinkKeys, "data_save_mode") {
		t.Fatalf("Jdbc sink should retain JdbcCommonOptions and JdbcSinkOptions: %v", sinkKeys)
	}
}

func TestBuiltinEnvEnumOptionsCoversOfficialEnvCommonOptions(t *testing.T) {
	options := builtinEnvEnumOptions()
	byKey := make(map[string]SyncPluginOptionDescriptor, len(options))
	for _, item := range options {
		byKey[item.Key] = item
	}

	requiredKeys := []string{
		"job.mode",
		"job.name",
		"parallelism",
		"checkpoint.interval",
		"checkpoint.timeout",
		"min-pause",
		"checkpoint.retain-after-job-cancelled",
		"job.retry.times",
		"job.retry.interval.seconds",
		"read_limit.rows_per_second",
		"read_limit.bytes_per_second",
		"savemode.execute.location",
		"multi_table.failure_policy",
		"sink.flush.interval",
		"jars",
		"custom_parameters",
		"tag_filter",
		"metalake_enabled",
		"metalake_type",
		"metalake_url",
	}
	for _, key := range requiredKeys {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing official env option %q", key)
		}
	}
	if !slices.Equal(byKey["savemode.execute.location"].EnumValues, []string{"CLUSTER", "CLIENT"}) {
		t.Fatalf("unexpected savemode.execute.location enum values: %v", byKey["savemode.execute.location"].EnumValues)
	}
}
