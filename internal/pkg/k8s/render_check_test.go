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

package k8s

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"gopkg.in/yaml.v3"
)

func TestRenderDynamicRuntimeSections(t *testing.T) {
	off := false
	slotNum := 8
	expire := 2880
	cfg := &SessionConfig{
		MasterHTTPPort: 8080,
		Image:          "apache/seatunnel:3.1.0",
		Runtime: &SessionRuntimeConfig{
			DynamicSlot:             &off,
			SlotNum:                 &slotNum,
			SlotAllocationStrategy:  "random",
			JobScheduleStrategy:     "reject",
			HistoryJobExpireMinutes: &expire,
		},
	}
	out := renderSeatunnelYAML(cfg)
	var parsed map[string]interface{}
	if err := yaml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("rendered yaml invalid: %v\n%s", err, out)
	}
	assert.Contains(t, out, "dynamic-slot: false")
	assert.Contains(t, out, "slot-num: 8")
	assert.Contains(t, out, "slot-allocate-strategy: RANDOM")
	assert.Contains(t, out, "job-schedule-strategy: REJECT")
	assert.Contains(t, out, "history-job-expire-minutes: 2880")
	assert.NotContains(t, out, "slot-allocation-strategy")
}

func TestRenderPerRoleHeap(t *testing.T) {
	cfg := &SessionConfig{
		MasterHTTPPort: 8080,
		DeploymentMode: "separated",
		JVM:            &SessionJVMConfig{MasterHeapMB: 1024, WorkerHeapMB: 3072},
	}
	files := sessionConfigFiles(cfg, "demo")
	assert.Contains(t, files["jvm_master_options"], "-Xms1024m -Xmx1024m")
	assert.Contains(t, files["jvm_worker_options"], "-Xms3072m -Xmx3072m")
	hybrid := &SessionConfig{MasterHTTPPort: 8080, DeploymentMode: "hybrid", JVM: &SessionJVMConfig{HybridHeapMB: 2048}}
	hf := sessionConfigFiles(hybrid, "demo")
	assert.Contains(t, hf["jvm_options"], "-Xms2048m -Xmx2048m")
}

// TestRenderHeapDerivesFromContainerMemory 验证未显式配置堆时默认按容器内存 75% 推导
// 且 Xms = Xmx，小容器不回落 2g 且动态收敛 MaxMetaspaceSize，用户显式 heap_mb 始终优先。
// TestRenderHeapDerivesFromContainerMemory verifies heap auto-derives as 75% of container memory
// with Xms = Xmx, small containers never fall back to 2g, MaxMetaspaceSize scales with off-heap,
// and explicit heap_mb always wins.
func TestRenderHeapDerivesFromContainerMemory(t *testing.T) {
	cases := []struct {
		memory        string
		wantHeap      string
		wantMetaspace string
	}{
		{"256Mi", "-Xms192m -Xmx192m", "-XX:MaxMetaspaceSize=32m"},
		{"512Mi", "-Xms384m -Xmx384m", "-XX:MaxMetaspaceSize=64m"},
		{"1Gi", "-Xms768m -Xmx768m", "-XX:MaxMetaspaceSize=128m"},
		{"2Gi", "-Xms1536m -Xmx1536m", "-XX:MaxMetaspaceSize=256m"},
		{"4Gi", "-Xms3072m -Xmx3072m", "-XX:MaxMetaspaceSize=512m"},
		{"8Gi", "-Xms6144m -Xmx6144m", "-XX:MaxMetaspaceSize=1024m"},
		{"16Gi", "-Xms12288m -Xmx12288m", "-XX:MaxMetaspaceSize=2048m"},
		{"32Gi", "-Xms24576m -Xmx24576m", "-XX:MaxMetaspaceSize=2048m"},
	}
	for _, tc := range cases {
		files := sessionConfigFiles(&SessionConfig{
			Resources: SessionResources{Master: ResourceRequirement{CPU: "1", Memory: tc.memory}},
		}, "derive-"+tc.memory)
		assert.Contains(t, files["jvm_master_options"], tc.wantHeap, "memory=%s", tc.memory)
		assert.Contains(t, files["jvm_master_options"], tc.wantMetaspace, "memory=%s", tc.memory)
	}

	// 显式 heap_mb 覆盖推导；显式 Xms 仍优先。
	// Explicit heap_mb overrides derivation; explicit Xms still takes precedence.
	cfg := &SessionConfig{
		Resources: SessionResources{
			Master: ResourceRequirement{CPU: "1", Memory: "2Gi"},
			Worker: ResourceRequirement{CPU: "1", Memory: "4Gi"},
		},
		JVM: &SessionJVMConfig{MasterHeapMB: 1500},
	}
	files := sessionConfigFiles(cfg, "derive-demo")
	assert.Contains(t, files["jvm_master_options"], "-Xms1500m -Xmx1500m")
	assert.Contains(t, files["jvm_master_options"], "-XX:MaxMetaspaceSize=256m")
	assert.Contains(t, files["jvm_worker_options"], "-Xms3072m -Xmx3072m")

	cfgWithXms := &SessionConfig{
		Resources: SessionResources{Master: ResourceRequirement{CPU: "1", Memory: "2Gi"}},
		JVM:       &SessionJVMConfig{MasterHeapMB: 1500, Xms: "768m"},
	}
	assert.Contains(t, sessionConfigFiles(cfgWithXms, "derive-xms")["jvm_master_options"], "-Xms768m -Xmx1500m")

	// hybrid 指针空安全 + 推导。
	// Hybrid nil-pointer safety plus derivation.
	hybridCfg := &SessionConfig{
		DeploymentMode: "hybrid",
		HybridReplicas: 1,
		Resources:      SessionResources{Hybrid: &ResourceRequirement{CPU: "1", Memory: "4Gi"}},
	}
	hf := sessionConfigFiles(hybridCfg, "derive-hybrid")
	assert.Contains(t, hf["jvm_options"], "-Xms3072m -Xmx3072m")
	assert.Contains(t, hf["jvm_options"], "-XX:MaxMetaspaceSize=512m")

	// 无资源声明或不可解析回落保守默认 2g；小容器有界推导不回落 2g。
	// Missing or unparseable memory falls back to 2g; valid small containers never fall back to 2g.
	empty := sessionConfigFiles(&SessionConfig{}, "derive-empty")
	assert.Contains(t, empty["jvm_master_options"], "-Xms2g -Xmx2g")
	assert.Contains(t, empty["jvm_master_options"], "-XX:MaxMetaspaceSize=2g")
	assert.Equal(t, 0, deriveHeapFromContainerMemory("not-a-quantity"))
	assert.Equal(t, 192, deriveHeapFromContainerMemory("256Mi"))
	assert.Equal(t, 384, deriveHeapFromContainerMemory("512Mi"))
}
