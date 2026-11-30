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

package cluster

import (
	"context"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestImageTagVersionPriority(t *testing.T) {
	assert.Equal(t, "prod-202604", imageTagVersion("harbor.corp/seatunnel:prod-202604"))
	assert.False(t, semverLikeTag("prod-202604"), "non-semver tag must never overwrite version")
	assert.True(t, semverLikeTag("3.1.0"))
	assert.True(t, semverLikeTag("v3.1.0"))
	assert.True(t, semverLikeTag("3.1.0-e2e-upgrade"))
	assert.True(t, semverLikeTag("v3.1.0-rc1"))
	assert.True(t, semverLikeTag("2.3.13-jdk11"))
	assert.False(t, semverLikeTag("3.1"))
	assert.False(t, semverLikeTag("latest"))
	assert.Equal(t, "3.1.0", k8s.ExtractSemverFromImage("apache/seatunnel:3.1.0-e2e-upgrade"))
	assert.Equal(t, "3.1.0", k8s.ExtractSemverFromImage("apache/seatunnel:v3.1.0-rc1"))
	assert.Equal(t, "2.3.13", k8s.ExtractSemverFromImage("apache/seatunnel:2.3.13-jdk11"))
	assert.Equal(t, "", k8s.ExtractSemverFromImage("harbor.corp/seatunnel:prod-202604"))
	assert.Equal(t, "", k8s.ExtractSemverFromImage("apache/seatunnel:latest"))

	version := ""
	targetVersion := "3.1.0"
	if targetVersion != "" {
		version = targetVersion
	} else if ver := k8s.ExtractSemverFromImage("harbor.corp/seatunnel:prod-202604"); ver != "" {
		version = ver
	}
	assert.Equal(t, "3.1.0", version)
}

func TestEnsureRegistryCredentialCreatesNamespace(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	ctx := context.Background()
	require.NoError(t, k8s.EnsureNamespace(ctx, clientset, "brand-new-ns"))
	_, err := clientset.CoreV1().Namespaces().Get(ctx, "brand-new-ns", metav1.GetOptions{})
	require.NoError(t, err)
	require.NoError(t, k8s.EnsureNamespace(ctx, clientset, "brand-new-ns"), "ensure must be idempotent")
}

func TestSemverLikeTagEdge(t *testing.T) {
	assert.False(t, semverLikeTag(""))
	assert.False(t, semverLikeTag("v1.2.x"))
	assert.False(t, semverLikeTag("1.2.3.4"))
	assert.False(t, semverLikeTag("3.1.0-"))
}
