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

package monitoring

import (
	"strings"
	"testing"
)

func TestCPUUsageExprNormalizesByLimit(t *testing.T) {
	threshold := 80.0
	cfg := &resolvedRuleConfig{Threshold: &threshold}
	expr := tsdbExprCPUUsage(cfg, "")
	if !strings.Contains(expr, "stx_k8s_container_cpu_limit_cores") {
		t.Errorf("expr missing limit normalization: %s", expr)
	}
	if !strings.Contains(expr, " or ") {
		t.Errorf("expr missing fallback for host clusters without limit series: %s", expr)
	}
	if !strings.Contains(expr, "> 0.8") {
		t.Errorf("expr threshold conversion wrong: %s", expr)
	}
}

func TestK8sResourceRuleExprs(t *testing.T) {
	threshold := 85.0
	cfg := &resolvedRuleConfig{Threshold: &threshold}
	mem := tsdbExprK8sContainerMemoryHigh(cfg, "")
	if !strings.Contains(mem, "stx_k8s_container_memory_working_set_bytes") || !strings.Contains(mem, "stx_k8s_container_memory_limit_bytes") {
		t.Errorf("memory expr malformed: %s", mem)
	}
	pvc := tsdbExprK8sPVCUsageHigh(cfg, "")
	if !strings.Contains(pvc, "stx_k8s_pvc_used_bytes") || !strings.Contains(pvc, "stx_k8s_pvc_capacity_bytes") {
		t.Errorf("pvc expr malformed: %s", pvc)
	}
	pressure := tsdbExprK8sNodePressure(cfg, "")
	if !strings.Contains(pressure, "stx_k8s_node_condition") || !strings.HasSuffix(pressure, "== 1") {
		t.Errorf("pressure expr malformed: %s", pressure)
	}
	for name, expr := range map[string]string{"memory": mem, "pvc": pvc, "pressure": pressure} {
		if !strings.Contains(expr, `job="seatunnel_k8s_container"`) {
			t.Errorf("%s expr missing job matcher: %s", name, expr)
		}
	}
}

func TestK8sResourceRulesInCatalog(t *testing.T) {
	keys := map[string]bool{}
	for _, rule := range clusterRuleCatalog {
		keys[rule.Key] = true
	}
	for _, want := range []string{"k8s_container_memory_high", "k8s_pvc_usage_high", "k8s_node_pressure"} {
		if !keys[want] {
			t.Errorf("catalog missing rule %s", want)
		}
	}
}
