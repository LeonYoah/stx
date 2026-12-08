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
	"fmt"
	"testing"
)

func TestDownsampleK8sResourceSamples(t *testing.T) {
	samples := make([]map[string]any, 0, 200)
	for i := 0; i < 200; i++ {
		samples = append(samples, map[string]any{
			"ts":        fmt.Sprintf("2026-12-08T08:%02d:%02dZ", i/60, i%60),
			"cpu_cores": float64(i),
		})
	}
	reduced := downsampleK8sResourceSamples(samples, maxK8sResourceSummaryPoints)
	if len(reduced) != maxK8sResourceSummaryPoints {
		t.Fatalf("len(reduced) = %d, want %d", len(reduced), maxK8sResourceSummaryPoints)
	}
	if reduced[0]["ts"] != samples[0]["ts"] {
		t.Fatalf("first sample lost: got %v want %v", reduced[0]["ts"], samples[0]["ts"])
	}
	if reduced[len(reduced)-1]["ts"] != samples[len(samples)-1]["ts"] {
		t.Fatalf("last sample lost: got %v want %v", reduced[len(reduced)-1]["ts"], samples[len(samples)-1]["ts"])
	}
}
