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
package stupgrade

import (
	"context"
	"strings"
	"testing"

	appconfig "github.com/LeonYoah/stx/internal/apps/config"
)

func TestBuildConfigMergeInputs_deduplicatesByConfigType(t *testing.T) {
	hostID := uint(101)
	inputs, issues := buildConfigMergeInputs([]*appconfig.ConfigInfo{
		{
			ConfigType: appconfig.ConfigTypeSeatunnel,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeSeatunnel),
			Content:    "env: base",
			IsTemplate: true,
		},
		{
			ConfigType: appconfig.ConfigTypeSeatunnel,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeSeatunnel),
			Content:    "env: local",
			HostID:     &hostID,
		},
		{
			ConfigType: appconfig.ConfigTypeHazelcast,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeHazelcast),
			Content:    "cluster-name: stx",
			IsTemplate: true,
		},
	})

	if len(issues) != 0 {
		t.Fatalf("expected no issues, got %+v", issues)
	}
	if len(inputs) != 2 {
		t.Fatalf("expected 2 config merge inputs, got %d", len(inputs))
	}

	seatunnelInput := inputs[1]
	if seatunnelInput.ConfigType != string(appconfig.ConfigTypeSeatunnel) {
		t.Fatalf("expected seatunnel input, got %q", seatunnelInput.ConfigType)
	}
	if seatunnelInput.BaseContent != "env: base" {
		t.Fatalf("expected base content to come from template, got %q", seatunnelInput.BaseContent)
	}
	if seatunnelInput.LocalContent != "env: local" {
		t.Fatalf("expected local content to come from node override, got %q", seatunnelInput.LocalContent)
	}
	if seatunnelInput.TargetPath != "config/seatunnel.yaml" {
		t.Fatalf("expected normalized target path, got %q", seatunnelInput.TargetPath)
	}
}

func TestBuildConfigMergeInputs_multipleNodeVariantsReturnWarningIssue(t *testing.T) {
	hostIDA := uint(101)
	hostIDB := uint(102)
	inputs, issues := buildConfigMergeInputs([]*appconfig.ConfigInfo{
		{
			ConfigType: appconfig.ConfigTypeSeatunnel,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeSeatunnel),
			Content:    "env: node-a",
			HostID:     &hostIDA,
		},
		{
			ConfigType: appconfig.ConfigTypeSeatunnel,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeSeatunnel),
			Content:    "env: node-b",
			HostID:     &hostIDB,
		},
	})

	assertIssueCode(t, issues, "config_node_variants")
	if len(inputs) != 2 {
		t.Fatalf("expected 2 variant inputs, got %d", len(inputs))
	}
	if inputs[0].VariantKey != "default" || !inputs[0].IsDefault {
		t.Fatalf("expected first variant to be default, got %+v", inputs[0])
	}
	if inputs[1].VariantKey != "variant-2" || inputs[1].IsDefault {
		t.Fatalf("expected second variant key variant-2, got %+v", inputs[1])
	}
}

func TestBuildConfigMergeInputsForTargets_multipleNodeVariantsEmitVariantInputs(t *testing.T) {
	hostIDA := uint(101)
	hostIDB := uint(102)
	nodeTargets := []NodeTarget{
		{HostID: hostIDA, HostName: "host-a"},
		{HostID: hostIDB, HostName: "host-b"},
	}
	inputs, issues := buildConfigMergeInputsForTargets(context.Background(), []*appconfig.ConfigInfo{
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx2g",
			IsTemplate: true,
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx2g",
			HostID:     &hostIDA,
			HostName:   "host-a",
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx16g",
			HostID:     &hostIDB,
			HostName:   "host-b",
		},
	}, nodeTargets)

	if len(inputs) != 2 {
		t.Fatalf("expected 2 variant inputs, got %d", len(inputs))
	}
	defaultInput := inputs[0]
	if defaultInput.VariantKey != "default" || !defaultInput.IsDefault {
		t.Fatalf("expected template-matching group to become the default variant, got %+v", defaultInput)
	}
	if len(defaultInput.HostIDs) != 1 || defaultInput.HostIDs[0] != hostIDA {
		t.Fatalf("expected default variant to cover host %d, got %+v", hostIDA, defaultInput.HostIDs)
	}
	if len(defaultInput.HostNames) != 1 || defaultInput.HostNames[0] != "host-a" {
		t.Fatalf("expected default variant host names [host-a], got %+v", defaultInput.HostNames)
	}
	if defaultInput.LocalContent != "-Xmx2g" {
		t.Fatalf("expected default variant local content from template, got %q", defaultInput.LocalContent)
	}
	secondary := inputs[1]
	if secondary.VariantKey != "variant-2" || secondary.IsDefault {
		t.Fatalf("expected second variant key variant-2, got %+v", secondary)
	}
	if len(secondary.HostIDs) != 1 || secondary.HostIDs[0] != hostIDB {
		t.Fatalf("expected variant-2 to cover host %d, got %+v", hostIDB, secondary.HostIDs)
	}
	if secondary.LocalContent != "-Xmx16g" {
		t.Fatalf("expected variant-2 local content from node config, got %q", secondary.LocalContent)
	}

	if len(issues) != 1 {
		t.Fatalf("expected exactly one config_node_variants warning, got %+v", issues)
	}
	issue := issues[0]
	if issue.Code != "config_node_variants" {
		t.Fatalf("expected config_node_variants issue, got %q", issue.Code)
	}
	if issue.Blocking {
		t.Fatalf("expected config_node_variants to be a non-blocking warning")
	}
	if issue.Metadata["config_type"] != string(appconfig.ConfigTypeJVMOptions) {
		t.Fatalf("expected config_type metadata, got %+v", issue.Metadata)
	}
	if issue.Metadata["variant_count"] != "2" {
		t.Fatalf("expected variant_count=2, got %+v", issue.Metadata)
	}
	if issue.Metadata["host_ids"] != "101,102" {
		t.Fatalf("expected host_ids=101,102, got %+v", issue.Metadata)
	}
	if issue.Metadata["host_names"] != "host-a,host-b" {
		t.Fatalf("expected host_names=host-a,host-b, got %+v", issue.Metadata)
	}
	if issue.Metadata["variants"] != "default: host-a; variant-2: host-b" {
		t.Fatalf("expected variants summary, got %+v", issue.Metadata)
	}
}

func TestBuildConfigMergeInputsForTargets_crlfAndTrailingNewlinesDoNotSplitVariants(t *testing.T) {
	hostIDA := uint(101)
	hostIDB := uint(102)
	nodeTargets := []NodeTarget{
		{HostID: hostIDA, HostName: "host-a"},
		{HostID: hostIDB, HostName: "host-b"},
	}
	inputs, issues := buildConfigMergeInputsForTargets(context.Background(), []*appconfig.ConfigInfo{
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx4g",
			IsTemplate: true,
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xms1g\r\n-Xmx4g\r\n",
			HostID:     &hostIDA,
			HostName:   "host-a",
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xms1g\n-Xmx4g\n\n",
			HostID:     &hostIDB,
			HostName:   "host-b",
		},
	}, nodeTargets)

	assertNoIssueCode(t, issues, "config_node_variants")
	if len(inputs) != 1 {
		t.Fatalf("expected 1 cluster-wide input, got %d", len(inputs))
	}
	if inputs[0].VariantKey != "" || len(inputs[0].HostIDs) != 0 {
		t.Fatalf("expected cluster-wide input without variant metadata, got %+v", inputs[0])
	}
}

func TestBuildConfigMergeInputsForTargets_ignoresConfigsOfRemovedHosts(t *testing.T) {
	hostIDA := uint(101)
	hostIDB := uint(102)
	hostRemoved := uint(999)
	nodeTargets := []NodeTarget{
		{HostID: hostIDA, HostName: "host-a"},
		{HostID: hostIDB, HostName: "host-b"},
	}
	inputs, issues := buildConfigMergeInputsForTargets(context.Background(), []*appconfig.ConfigInfo{
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx4g",
			IsTemplate: true,
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx4g",
			HostID:     &hostIDA,
			HostName:   "host-a",
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx4g",
			HostID:     &hostIDB,
			HostName:   "host-b",
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx64g stale",
			HostID:     &hostRemoved,
			HostName:   "host-removed",
		},
	}, nodeTargets)

	assertNoIssueCode(t, issues, "config_node_variants")
	if len(inputs) != 1 {
		t.Fatalf("expected 1 cluster-wide input, got %d", len(inputs))
	}
	if len(inputs[0].HostIDs) != 0 {
		t.Fatalf("expected cluster-wide input without host scope, got %+v", inputs[0].HostIDs)
	}
}

func TestBuildConfigMergeInputsForTargets_missingNodeRowFallsBackToTemplateGroup(t *testing.T) {
	hostIDA := uint(101)
	hostIDB := uint(102)
	nodeTargets := []NodeTarget{
		{HostID: hostIDA, HostName: "host-a"},
		{HostID: hostIDB, HostName: "host-b"},
	}
	inputs, issues := buildConfigMergeInputsForTargets(context.Background(), []*appconfig.ConfigInfo{
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx2g",
			IsTemplate: true,
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx16g",
			HostID:     &hostIDA,
			HostName:   "host-a",
		},
	}, nodeTargets)

	assertIssueCode(t, issues, "config_node_variants")
	if len(inputs) != 2 {
		t.Fatalf("expected 2 variant inputs, got %d", len(inputs))
	}
	defaultInput := inputs[0]
	if defaultInput.VariantKey != "default" || !defaultInput.IsDefault {
		t.Fatalf("expected synthesized template group to become the default variant, got %+v", defaultInput)
	}
	if len(defaultInput.HostIDs) != 1 || defaultInput.HostIDs[0] != hostIDB {
		t.Fatalf("expected default variant to cover host %d without a node row, got %+v", hostIDB, defaultInput.HostIDs)
	}
	if len(defaultInput.HostNames) != 1 || defaultInput.HostNames[0] != "host-b" {
		t.Fatalf("expected default variant host names [host-b], got %+v", defaultInput.HostNames)
	}
	if defaultInput.LocalContent != "-Xmx2g" {
		t.Fatalf("expected default variant local content from template, got %q", defaultInput.LocalContent)
	}
	if inputs[1].VariantKey != "variant-2" || len(inputs[1].HostIDs) != 1 || inputs[1].HostIDs[0] != hostIDA {
		t.Fatalf("expected variant-2 to cover host %d, got %+v", hostIDA, inputs[1])
	}
}

func TestBuildConfigMergeInputsForTargets_uncoveredHostJoinsDefaultWithoutTemplate(t *testing.T) {
	hostIDA := uint(101)
	hostIDB := uint(102)
	hostIDC := uint(103)
	nodeTargets := []NodeTarget{
		{HostID: hostIDA, HostName: "host-a"},
		{HostID: hostIDB, HostName: "host-b"},
		{HostID: hostIDC, HostName: "host-c"},
	}
	inputs, issues := buildConfigMergeInputsForTargets(context.Background(), []*appconfig.ConfigInfo{
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx16g",
			HostID:     &hostIDA,
			HostName:   "host-a",
		},
		{
			ConfigType: appconfig.ConfigTypeJVMOptions,
			FilePath:   appconfig.GetConfigFilePath(appconfig.ConfigTypeJVMOptions),
			Content:    "-Xmx32g",
			HostID:     &hostIDB,
			HostName:   "host-b",
		},
	}, nodeTargets)

	assertIssueCode(t, issues, "config_node_variants")
	if len(inputs) != 2 {
		t.Fatalf("expected 2 variant inputs, got %d", len(inputs))
	}
	defaultInput := inputs[0]
	if defaultInput.VariantKey != "default" || !defaultInput.IsDefault {
		t.Fatalf("expected first variant to be default, got %+v", defaultInput)
	}
	if len(defaultInput.HostIDs) != 2 || defaultInput.HostIDs[0] != hostIDA || defaultInput.HostIDs[1] != hostIDC {
		t.Fatalf("expected default variant to cover hosts %d and %d in ascending order, got %+v", hostIDA, hostIDC, defaultInput.HostIDs)
	}
	if len(defaultInput.HostNames) != 2 || defaultInput.HostNames[0] != "host-a" || defaultInput.HostNames[1] != "host-c" {
		t.Fatalf("expected default variant host names aligned with host ids, got %+v", defaultInput.HostNames)
	}
	if len(inputs[1].HostIDs) != 1 || inputs[1].HostIDs[0] != hostIDB {
		t.Fatalf("expected variant-2 to cover host %d only, got %+v", hostIDB, inputs[1].HostIDs)
	}
	covered := make(map[uint]bool)
	for _, input := range inputs {
		for _, hostID := range input.HostIDs {
			covered[hostID] = true
		}
	}
	for _, hostID := range []uint{hostIDA, hostIDB, hostIDC} {
		if !covered[hostID] {
			t.Fatalf("expected host %d to be covered by a variant, inputs: %+v", hostID, inputs)
		}
	}
}

func TestBuildConfigMergeFile_variantConflictIDsAndStrategyPreserveVariants(t *testing.T) {
	defaultFile := buildConfigMergeFile(configMergeInput{
		ConfigType:   string(appconfig.ConfigTypeJVMOptions),
		TargetPath:   "config/jvm_options",
		VariantKey:   "default",
		HostIDs:      []uint{101},
		HostNames:    []string{"host-a"},
		IsDefault:    true,
		BaseContent:  "-Xmx2g",
		LocalContent: "-Xmx16g",
	}, "-Xmx4g")
	secondaryFile := buildConfigMergeFile(configMergeInput{
		ConfigType:   string(appconfig.ConfigTypeJVMOptions),
		TargetPath:   "config/jvm_options",
		VariantKey:   "variant-2",
		HostIDs:      []uint{102},
		HostNames:    []string{"host-b"},
		BaseContent:  "-Xmx2g",
		LocalContent: "-Xmx32g",
	}, "-Xmx4g")

	if defaultFile.ConflictCount != 1 || secondaryFile.ConflictCount != 1 {
		t.Fatalf("expected each variant to carry one conflict, got %d/%d", defaultFile.ConflictCount, secondaryFile.ConflictCount)
	}
	if defaultFile.Conflicts[0].ID != "jvm_options@default:1-1" {
		t.Fatalf("expected variant-aware conflict id, got %q", defaultFile.Conflicts[0].ID)
	}
	if secondaryFile.Conflicts[0].ID != "jvm_options@variant-2:1-1" {
		t.Fatalf("expected variant-aware conflict id, got %q", secondaryFile.Conflicts[0].ID)
	}

	plan := ConfigMergePlan{Files: []ConfigMergeFile{defaultFile, secondaryFile}}
	if err := ApplyMergeStrategy(&plan, MergeStrategyKeepLocal); err != nil {
		t.Fatalf("ApplyMergeStrategy returned error: %v", err)
	}
	if !strings.Contains(plan.Files[0].MergedContent, "-Xmx16g") {
		t.Fatalf("expected default variant merged to its local content, got %q", plan.Files[0].MergedContent)
	}
	if !strings.Contains(plan.Files[1].MergedContent, "-Xmx32g") {
		t.Fatalf("expected variant-2 merged to its local content, got %q", plan.Files[1].MergedContent)
	}
	if plan.Files[0].VariantKey != "default" || plan.Files[1].VariantKey != "variant-2" {
		t.Fatalf("expected variant keys preserved, got %+v", plan.Files)
	}
	if len(plan.Files[0].HostIDs) != 1 || plan.Files[0].HostIDs[0] != 101 {
		t.Fatalf("expected host ids preserved on default variant, got %+v", plan.Files[0].HostIDs)
	}
	if len(plan.Files[1].HostIDs) != 1 || plan.Files[1].HostIDs[0] != 102 {
		t.Fatalf("expected host ids preserved on variant-2, got %+v", plan.Files[1].HostIDs)
	}
}

func TestBuildConfigMergeFile_keepsIdenticalContentsWithoutConflict(t *testing.T) {
	file := buildConfigMergeFile(configMergeInput{
		ConfigType:   string(appconfig.ConfigTypeSeatunnel),
		TargetPath:   "config/seatunnel.yaml",
		BaseContent:  "parallelism: 1\njob.mode: batch",
		LocalContent: "parallelism: 1\njob.mode: batch",
	}, "parallelism: 1\njob.mode: batch")

	if file.ConflictCount != 0 {
		t.Fatalf("expected no conflicts, got %d", file.ConflictCount)
	}
	if !file.Resolved {
		t.Fatalf("expected file to stay resolved when old and new values are identical")
	}
	if file.MergedContent != "parallelism: 1\njob.mode: batch" {
		t.Fatalf("expected merged content to keep identical values, got %q", file.MergedContent)
	}
}

func TestBuildConfigMergeFile_marksTargetChangeAsPendingConflict(t *testing.T) {
	file := buildConfigMergeFile(configMergeInput{
		ConfigType:   string(appconfig.ConfigTypeSeatunnel),
		TargetPath:   "config/seatunnel.yaml",
		BaseContent:  "parallelism: 1\njob.mode: batch",
		LocalContent: "parallelism: 1\njob.mode: batch",
	}, "parallelism: 2\njob.mode: batch")

	if file.ConflictCount != 1 {
		t.Fatalf("expected 1 conflict when old and new values differ, got %d", file.ConflictCount)
	}
	if file.Resolved {
		t.Fatalf("expected unresolved file when target value changes")
	}
	if len(file.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict entry, got %d", len(file.Conflicts))
	}
	if file.Conflicts[0].Status != ConfigConflictPending {
		t.Fatalf("expected conflict status pending, got %q", file.Conflicts[0].Status)
	}
}

func TestBuildConfigMergeFile_marksDivergentLinesAsPendingConflict(t *testing.T) {
	file := buildConfigMergeFile(configMergeInput{
		ConfigType:   string(appconfig.ConfigTypeSeatunnel),
		TargetPath:   "config/seatunnel.yaml",
		BaseContent:  "parallelism: 1\njob.mode: batch",
		LocalContent: "parallelism: 4\njob.mode: batch",
	}, "parallelism: 2\njob.mode: batch")

	if file.ConflictCount != 1 {
		t.Fatalf("expected 1 conflict, got %d", file.ConflictCount)
	}
	if file.Resolved {
		t.Fatalf("expected unresolved file when local and target diverge")
	}
	if len(file.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict entry, got %d", len(file.Conflicts))
	}
	if file.Conflicts[0].Status != ConfigConflictPending {
		t.Fatalf("expected conflict status pending, got %q", file.Conflicts[0].Status)
	}
	if !strings.Contains(file.MergedContent, "<<<<<<< LOCAL") {
		t.Fatalf("expected merged content to include LOCAL marker, got %q", file.MergedContent)
	}
	if !strings.Contains(file.MergedContent, ">>>>>>> TARGET") {
		t.Fatalf("expected merged content to include TARGET marker, got %q", file.MergedContent)
	}
}

func TestSupplementConfigMergeInputs_addsSeatunnelEnvWhenPackageHasIt(t *testing.T) {
	inputs := []configMergeInput{{
		ConfigType:   string(appconfig.ConfigTypeSeatunnel),
		TargetPath:   "config/seatunnel.yaml",
		LocalContent: "seatunnel: local",
	}}
	targetContents := map[string]string{
		"config/seatunnel.yaml":   "seatunnel: target",
		"config/seatunnel-env.sh": "export JAVA_OPTS=1\n",
	}

	got := supplementConfigMergeInputs(inputs, "hybrid", nil, targetContents)
	foundEnv := false
	for _, input := range got {
		if input.ConfigType == string(appconfig.ConfigTypeSeatunnelEnv) {
			foundEnv = true
			if input.TargetPath != "config/seatunnel-env.sh" {
				t.Fatalf("unexpected env target path: %q", input.TargetPath)
			}
		}
	}
	if !foundEnv {
		t.Fatalf("expected seatunnel-env.sh to be backfilled from package contents")
	}
}

func TestSupplementConfigMergeInputs_skipsMissingModeConfigs(t *testing.T) {
	inputs := []configMergeInput{{
		ConfigType:   string(appconfig.ConfigTypeSeatunnel),
		TargetPath:   "config/seatunnel.yaml",
		LocalContent: "seatunnel: local",
	}}
	got := supplementConfigMergeInputs(inputs, "hybrid", nil, map[string]string{
		"config/seatunnel.yaml": "seatunnel: target",
	})
	if len(got) != 1 {
		t.Fatalf("expected no extra mode configs when package/source lack them, got %d", len(got))
	}
}

func newMergePlanWithConflict(t *testing.T) ConfigMergePlan {
	t.Helper()
	file := buildConfigMergeFile(configMergeInput{
		ConfigType:   string(appconfig.ConfigTypeSeatunnel),
		TargetPath:   "config/seatunnel.yaml",
		BaseContent:  "parallelism: 1\njob.mode: batch",
		LocalContent: "parallelism: 4\njob.mode: batch",
	}, "parallelism: 2\njob.mode: batch")
	if file.ConflictCount != 1 {
		t.Fatalf("fixture expected 1 conflict, got %d", file.ConflictCount)
	}
	return ConfigMergePlan{
		Ready:         false,
		HasConflicts:  true,
		ConflictCount: file.ConflictCount,
		Files:         []ConfigMergeFile{file},
	}
}

func TestApplyMergeStrategy_keepLocalResolvesMarkersAndPlan(t *testing.T) {
	plan := newMergePlanWithConflict(t)
	if err := ApplyMergeStrategy(&plan, MergeStrategyKeepLocal); err != nil {
		t.Fatalf("apply keep-local failed: %v", err)
	}
	if !plan.Ready || plan.HasConflicts || plan.ConflictCount != 0 {
		t.Fatalf("expected ready plan after resolution, got %+v", plan)
	}
	file := plan.Files[0]
	if !file.Resolved || file.ConflictCount != 0 {
		t.Fatalf("expected resolved file, got %+v", file)
	}
	if file.Conflicts[0].Status != ConfigConflictResolved || file.Conflicts[0].ResolvedValue != file.Conflicts[0].LocalValue {
		t.Fatalf("expected conflict resolved to local value, got %+v", file.Conflicts[0])
	}
	if !strings.Contains(file.MergedContent, "parallelism: 4") {
		t.Fatalf("expected merged content to keep local value, got %q", file.MergedContent)
	}
	if strings.Contains(file.MergedContent, "<<<<<<<") || strings.Contains(file.MergedContent, ">>>>>>>") {
		t.Fatalf("expected no marker residue, got %q", file.MergedContent)
	}
}

func TestApplyMergeStrategy_useTargetResolvesMarkersAndPlan(t *testing.T) {
	plan := newMergePlanWithConflict(t)
	if err := ApplyMergeStrategy(&plan, MergeStrategyUseTarget); err != nil {
		t.Fatalf("apply use-target failed: %v", err)
	}
	if !plan.Ready {
		t.Fatalf("expected ready plan after resolution, got %+v", plan)
	}
	file := plan.Files[0]
	if file.Conflicts[0].ResolvedValue != file.Conflicts[0].TargetValue {
		t.Fatalf("expected conflict resolved to target value, got %+v", file.Conflicts[0])
	}
	if !strings.Contains(file.MergedContent, "parallelism: 2") {
		t.Fatalf("expected merged content to take target value, got %q", file.MergedContent)
	}
}

func TestApplyMergeStrategy_rejectsInvalidStrategy(t *testing.T) {
	plan := newMergePlanWithConflict(t)
	if err := ApplyMergeStrategy(&plan, "whatever"); err == nil {
		t.Fatal("expected invalid strategy to fail")
	}
	if _, err := ParseMergeStrategy("whatever"); err == nil {
		t.Fatal("expected ParseMergeStrategy to reject invalid value")
	}
	if _, err := ParseMergeStrategy("keep-local"); err != nil {
		t.Fatalf("expected keep-local to parse, got %v", err)
	}
}

func TestSoftenOptionalPackageConfigIssues(t *testing.T) {
	issues := []BlockingIssue{
		blockingIssue(CheckCategoryPackage, "package_config_missing", "missing env", map[string]string{
			"target_path": "config/seatunnel-env.sh",
		}),
		blockingIssue(CheckCategoryPackage, "package_config_missing", "missing yaml", map[string]string{
			"target_path": "config/seatunnel.yaml",
		}),
	}
	got := softenOptionalPackageConfigIssues(issues)
	if len(got) != 2 {
		t.Fatalf("expected 2 issues, got %d", len(got))
	}
	if got[0].Blocking {
		t.Fatalf("expected seatunnel-env.sh missing to be non-blocking")
	}
	if !got[1].Blocking {
		t.Fatalf("expected seatunnel.yaml missing to stay blocking")
	}
}
