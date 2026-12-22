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
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

func TestWorkloadChecksOnlyMountedConfig(t *testing.T) {
	w := &WorkloadSummary{Name: "demo-worker", Kind: "StatefulSet", Image: "apache/seatunnel:2.3.13"}
	spec := &corev1.PodSpec{Containers: []corev1.Container{{Image: w.Image, VolumeMounts: []corev1.VolumeMount{{Name: "hz", MountPath: "/opt/config/custom.yaml", SubPath: "worker.yaml"}, {Name: "engine", MountPath: "/opt/config"}}, Args: []string{"-Dhazelcast.config=/opt/config/custom.yaml"}}}}
	for _, name := range []string{"other", "hz", "engine"} {
		source := &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}
		if name == "hz" {
			source.Items = []corev1.KeyToPath{{Key: "data-key", Path: "worker.yaml"}}
		}
		spec.Volumes = append(spec.Volumes, corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{ConfigMap: source}})
	}
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "engine", Namespace: "test"}, Data: map[string]string{"seatunnel.yaml": "seatunnel: {other: secret-value}"}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "hz", Namespace: "test"}, Data: map[string]string{"data-key": "hazelcast: {network: {rest-api: {enabled: false}}}"}})
	check := func() {
		for _, action := range client.Actions() {
			require.Equal(t, "get", action.GetVerb())
			require.NotEqual(t, "other", action.(ktest.GetAction).GetName())
		}
	}
	results := workloadChecks(context.Background(), client, "test", w, "worker", spec)
	require.Equal(t, "hz", results[0].ConfigMap)
	require.Equal(t, "data-key", results[0].ConfigKey)
	require.Equal(t, "missing", results[0].Status)
	require.Equal(t, "engine", results[1].ConfigMap)
	raw, _ := json.Marshal(results)
	require.NotContains(t, string(raw), "secret-value")
	check()
	bad := spec.DeepCopy()
	bad.Containers[0].Args = []string{"-Dhazelcast.config=https://example.test/hz.yaml?token=secret-value"}
	unreadable := workloadChecks(context.Background(), client, "test", w, "worker", bad)[0]
	require.Equal(t, "unreadable", unreadable.Status)
	raw, _ = json.Marshal(unreadable)
	require.NotContains(t, string(raw), "secret-value")
	client.PrependReactor("get", "configmaps", func(ktest.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("forbidden: secret-value")
	})
	for _, result := range workloadChecks(context.Background(), client, "test", w, "worker", spec) {
		require.Equal(t, "unreadable", result.Status)
		require.Contains(t, result.Command, "kubectl auth can-i")
		require.NotContains(t, result.Command, "secret-value")
	}
	check()
	for _, result := range workloadChecks(context.Background(), client, "test", w, "worker", &corev1.PodSpec{}) {
		require.Equal(t, "unreadable", result.Status)
		require.Contains(t, result.Command, "volumeMounts")
	}
}
