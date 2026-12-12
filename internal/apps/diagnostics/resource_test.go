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

package diagnostics

import (
	"strings"
	"testing"
)

func TestDiagnosticResourceRegistryExcludesInternalSteps(t *testing.T) {
	resources := ListDiagnosticResources()
	if len(resources) != 10 {
		t.Fatalf("公开诊断资源数量错误 / unexpected public diagnostics resource count: %d", len(resources))
	}
	for _, resource := range resources {
		if resource.StepCode == DiagnosticStepCodeAssembleManifest || resource.StepCode == DiagnosticStepCodeRenderHTMLSummary || resource.StepCode == DiagnosticStepCodeComplete {
			t.Fatalf("内部流程步骤不应公开为诊断资源 / internal workflow step must not be public: %+v", resource)
		}
	}
}

func TestDefaultDiagnosticTaskOptionsExcludesHigherImpactResources(t *testing.T) {
	options := DefaultDiagnosticTaskOptions()
	if len(options.SelectedResources) != 5 {
		t.Fatalf("默认资源数量错误 / unexpected default resource count: %d", len(options.SelectedResources))
	}
	if options.IncludeThreadDump || containsDiagnosticResource(options.SelectedResources, DiagnosticResourceThreadDump) {
		t.Fatal("线程快照不应默认执行 / thread dump must not be selected by default")
	}
	if options.IncludeJVMDump || containsDiagnosticResource(options.SelectedResources, DiagnosticResourceJVMDump) {
		t.Fatal("JVM Dump 不应默认执行 / JVM dump must not be selected by default")
	}
	for _, resource := range ListDiagnosticResources() {
		if resource.DefaultSelected != containsDiagnosticResource(options.SelectedResources, resource.Code) {
			t.Fatalf("资源默认标记与任务选项不一致 / resource default does not match task options: %s", resource.Code)
		}
	}
}

func TestResourceOnlySelectionSkipsUnselectedAndBundleSteps(t *testing.T) {
	options := DiagnosticTaskOptions{
		SelectedResources: []DiagnosticResourceCode{DiagnosticResourceThreadDump},
		ResourceOnly:      true,
	}.Normalize()
	if !options.IncludeThreadDump {
		t.Fatal("选择线程快照后应自动启用对应步骤 / selecting thread dump must enable its step")
	}
	if _, skipped := shouldSkipDiagnosticPlanStep(DiagnosticStepCodeCollectThreadDump, options); skipped {
		t.Fatal("已选择的线程快照不应跳过 / selected thread dump must not be skipped")
	}
	for _, code := range []DiagnosticStepCode{DiagnosticStepCodeCollectLogSample, DiagnosticStepCodeAssembleManifest, DiagnosticStepCodeRenderHTMLSummary} {
		if _, skipped := shouldSkipDiagnosticPlanStep(code, options); !skipped {
			t.Fatalf("单项资源任务应跳过步骤 / resource-only task should skip step: %s", code)
		}
	}
	if _, skipped := shouldSkipDiagnosticPlanStep(DiagnosticStepCodeComplete, options); skipped {
		t.Fatal("完成步骤仍需执行 / completion step must still run")
	}
}

func TestValidateDiagnosticResourceSelectionRejectsUnknownCode(t *testing.T) {
	err := validateDiagnosticResourceSelection(DiagnosticTaskOptions{SelectedResources: []DiagnosticResourceCode{"unknown"}})
	if err == nil {
		t.Fatal("未知诊断资源应被拒绝 / unknown diagnostics resource must be rejected")
	}
}

func TestValidateDiagnosticResourceSelectionRejectsInvalidBundleParams(t *testing.T) {
	err := validateDiagnosticResourceSelection(DiagnosticTaskOptions{
		SelectedResources: []DiagnosticResourceCode{DiagnosticResourceLogSample, DiagnosticResourceGCStat},
		ResourceParams:    DiagnosticResourceParams{IntervalMS: 3000, Count: 21},
	})
	if err == nil {
		t.Fatal("巡检包 gc_stat 参数超限应被拒绝 / bundle gc_stat params beyond limit must be rejected")
	}
	err = validateDiagnosticResourceSelection(DiagnosticTaskOptions{
		SelectedResources: []DiagnosticResourceCode{DiagnosticResourceThreadCPU},
		ResourceParams:    DiagnosticResourceParams{DurationSeconds: 2, Top: 20},
	})
	if err != nil {
		t.Fatalf("合法巡检包 thread_cpu 参数不应失败 / valid bundle thread_cpu params must pass: %v", err)
	}
}

func TestValidateDiagnosticResourceParamsEnforcesLiveJVMLimits(t *testing.T) {
	if err := validateDiagnosticResourceParams(DiagnosticResourceThreadCPU, DiagnosticResourceParams{DurationSeconds: 11, Top: 20}); err == nil {
		t.Fatal("thread_cpu 采样窗口超限应被拒绝 / thread_cpu duration beyond limit must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceThreadCPU, DiagnosticResourceParams{DurationSeconds: 2, Top: 101}); err == nil {
		t.Fatal("thread_cpu Top 超限应被拒绝 / thread_cpu top beyond limit must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceGCStat, DiagnosticResourceParams{IntervalMS: 499, Count: 5}); err == nil {
		t.Fatal("gc_stat 采样间隔过低应被拒绝 / gc_stat interval below limit must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceGCStat, DiagnosticResourceParams{IntervalMS: 1000, Count: 31}); err == nil {
		t.Fatal("gc_stat 次数超限应被拒绝 / gc_stat count beyond limit must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceGCStat, DiagnosticResourceParams{IntervalMS: 3000, Count: 21}); err == nil {
		t.Fatal("gc_stat 总时长超限应被拒绝 / gc_stat total duration beyond limit must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceThreadCPU, DiagnosticResourceParams{DurationSeconds: -1, Top: 20}); err == nil {
		t.Fatal("thread_cpu 负数窗口应被拒绝 / negative thread_cpu duration must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceThreadCPU, DiagnosticResourceParams{DurationSeconds: 2, Top: 20, SortBy: "name"}); err == nil {
		t.Fatal("thread_cpu 非法排序口径应被拒绝 / invalid thread_cpu sort order must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceGCStat, DiagnosticResourceParams{IntervalMS: 1000, Count: 5, SortBy: "name"}); err == nil {
		t.Fatal("非 thread_cpu 资源携带非法排序口径也应被拒绝 / invalid sort order must be rejected for other resources")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceGCStat, DiagnosticResourceParams{IntervalMS: -1, Count: 5}); err == nil {
		t.Fatal("gc_stat 负数间隔应被拒绝 / negative gc_stat interval must be rejected")
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceThreadCPU, DiagnosticResourceParams{DurationSeconds: 2, Top: 20}); err != nil {
		t.Fatalf("合法 thread_cpu 参数不应失败 / valid thread_cpu params must pass: %v", err)
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceThreadCPU, DiagnosticResourceParams{DurationSeconds: 2, Top: 20, SortBy: "cpu_time"}); err != nil {
		t.Fatalf("cpu_time 排序参数不应失败 / cpu_time sort params must pass: %v", err)
	}
	if got := (DiagnosticResourceParams{}).Normalize().SortBy; got != "cpu_percent" {
		t.Fatalf("默认排序口径错误 / default sort order is incorrect: %q", got)
	}
	if err := validateDiagnosticResourceParams(DiagnosticResourceGCStat, DiagnosticResourceParams{IntervalMS: 1000, Count: 5}); err != nil {
		t.Fatalf("合法 gc_stat 参数不应失败 / valid gc_stat params must pass: %v", err)
	}
}

func TestDiagnosticExecutionRiskThreadCPUWithDumpIsR1(t *testing.T) {
	req := &CreateDiagnosticTaskRequest{Options: DiagnosticTaskOptions{SelectedResources: []DiagnosticResourceCode{DiagnosticResourceThreadCPU}, ResourceParams: DiagnosticResourceParams{WithThreadDump: true}}}
	if got := diagnosticTaskRiskLevel(req); string(got) != "R1" {
		t.Fatalf("thread_cpu 关联线程栈风险错误 / correlated thread_cpu risk is incorrect: %s", got)
	}
	req = &CreateDiagnosticTaskRequest{Options: DiagnosticTaskOptions{SelectedResources: []DiagnosticResourceCode{DiagnosticResourceThreadCPU}}}
	if got := diagnosticTaskRiskLevel(req); string(got) != "R0" {
		t.Fatalf("普通 thread_cpu 风险错误 / plain thread_cpu risk is incorrect: %s", got)
	}
}

func TestIsRequiredDiagnosticStepFailsSingleSelectedResource(t *testing.T) {
	singleTask := &DiagnosticTask{
		Options: DiagnosticTaskOptions{
			SelectedResources: []DiagnosticResourceCode{DiagnosticResourceGCStat},
			ResourceOnly:      true,
		},
	}
	gcStep := DiagnosticPlanStep{Code: DiagnosticStepCodeCollectGCStat, Required: false}
	if !isRequiredDiagnosticStep(singleTask, gcStep) {
		t.Fatal("single selected gc_stat step must be required")
	}
	bundleTask := &DiagnosticTask{
		Options: DiagnosticTaskOptions{
			SelectedResources: []DiagnosticResourceCode{DiagnosticResourceLogSample},
			ResourceOnly:      false,
		},
	}
	logStep := DiagnosticPlanStep{Code: DiagnosticStepCodeCollectLogSample, Required: false}
	if isRequiredDiagnosticStep(bundleTask, logStep) {
		t.Fatal("optional log_sample step in a bundle task must remain optional")
	}
	multiTask := &DiagnosticTask{
		Options: DiagnosticTaskOptions{
			SelectedResources: []DiagnosticResourceCode{DiagnosticResourceGCStat, DiagnosticResourceVMInfo},
		},
	}
	if isRequiredDiagnosticStep(multiTask, gcStep) {
		t.Fatal("optional step in multi-resource bundle must remain optional")
	}
}

func TestDiagnosticResourceBilingualTextHasSingleSeparator(t *testing.T) {
	for _, resource := range ListDiagnosticResources() {
		for field, value := range map[string]string{
			"title":       resource.Title,
			"description": resource.Description,
			"impact":      resource.Impact,
		} {
			if count := strings.Count(value, " / "); count > 1 {
				t.Fatalf("resource %s %s contains %d bilingual separators: %q", resource.Code, field, count, value)
			}
		}
	}
}

func TestShouldSkipDiagnosticPlanStepSkipsLiveJVMWhenUnselected(t *testing.T) {
	options := (DiagnosticTaskOptions{}).Normalize()
	for _, code := range []DiagnosticStepCode{DiagnosticStepCodeCollectThreadCPU, DiagnosticStepCodeCollectGCStat, DiagnosticStepCodeCollectVMInfo} {
		if _, skipped := shouldSkipDiagnosticPlanStep(code, options); !skipped {
			t.Fatalf("empty SelectedResources must skip live JVM step %s", code)
		}
	}
}

func TestValidateDiagnosticResourceSelectionRejectsInvalidSortByWhenEmptySelection(t *testing.T) {
	err := validateDiagnosticResourceSelection(DiagnosticTaskOptions{
		ResourceParams: DiagnosticResourceParams{SortBy: "invalid"},
	})
	if err == nil {
		t.Fatal("expected invalid sort_by to be rejected even with empty SelectedResources")
	}
}
