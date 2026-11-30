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
	"errors"
	"net/http"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func int32Ptr(v int32) *int32 { return &v }

func setupAdoptTestService(t *testing.T, cs *fake.Clientset, hosts *MockHostProvider) *Service {
	t.Helper()
	db, cleanup := setupServiceTestDB(t)
	t.Cleanup(cleanup)
	repo := NewRepository(db)
	svc := NewService(repo, hosts, nil)
	svc.SetK8sDependencies(newLifecycleTestManager(cs), nil, func(context.Context, uint) (bool, error) {
		return true, nil
	})
	return svc
}

func TestCreateKubernetesAdopt_inheritsHostExternalModeAutoDetectsNodePortAndExtractsSemver(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-e2e-session"}},
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "e2esess-master", Namespace: "seatunnel-e2e-session"},
			Spec: appsv1.StatefulSetSpec{
				Replicas: int32Ptr(1),
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "master", Image: "apache/seatunnel:3.1.0-e2e-upgrade"}},
					},
				},
			},
		},
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "e2esess-worker", Namespace: "seatunnel-e2e-session"},
			Spec: appsv1.StatefulSetSpec{
				Replicas: int32Ptr(1),
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "worker", Image: "apache/seatunnel:3.1.0-e2e-upgrade"}},
					},
				},
			},
		},
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "e2esess-master", Namespace: "seatunnel-e2e-session"},
			Spec: corev1.ServiceSpec{
				Type:  corev1.ServiceTypeNodePort,
				Ports: []corev1.ServicePort{{Name: "http", Port: 8080, NodePort: 31398}},
			},
		},
	)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{
		ID:            15,
		Name:          "k8s-external",
		HostType:      "kubernetes",
		K8sNamespace:  "seatunnel-e2e-session",
		K8sAccessMode: string(k8s.AccessModeExternal),
	})
	svc := setupAdoptTestService(t, cs, hosts)

	res, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "e2esess-adopted",
		HostID:             15,
		ManagementSource:   string(k8s.ManagementSourceAdopted),
		Namespace:          "seatunnel-e2e-session",
		MasterWorkloadName: "e2esess-master",
		WorkerWorkloadName: "e2esess-worker",
		MasterServiceName:  "e2esess-master",
		Image:              "apache/seatunnel:3.1.0-e2e-upgrade",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotNil(t, res.Cluster)
	assert.Equal(t, "3.1.0", res.Cluster.Version)

	cfg := res.Cluster.K8sSessionConfig()
	require.NotNil(t, cfg)
	assert.Equal(t, k8s.AccessModeExternal, cfg.AccessMode)
	assert.Equal(t, 31398, cfg.MasterNodePort)
	assert.Equal(t, "3.1.0", cfg.Version)
	assert.Equal(t, 1, cfg.MasterReplicas)
	assert.Equal(t, 1, cfg.WorkerReplicas)
}

func TestCreateKubernetesAdopt_externalNonNodePortRequiresExternalBaseURL(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel"}},
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "st-master", Namespace: "seatunnel"},
			Spec: appsv1.StatefulSetSpec{
				Replicas: int32Ptr(1),
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "master", Image: "apache/seatunnel:3.1.0"}},
					},
				},
			},
		},
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "st-master", Namespace: "seatunnel"},
			Spec: corev1.ServiceSpec{
				Type:  corev1.ServiceTypeClusterIP,
				Ports: []corev1.ServicePort{{Name: "http", Port: 8080}},
			},
		},
	)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{
		ID:            15,
		Name:          "k8s-external",
		HostType:      "kubernetes",
		K8sAccessMode: string(k8s.AccessModeExternal),
	})
	svc := setupAdoptTestService(t, cs, hosts)

	_, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "adopt-no-url",
		HostID:             15,
		ManagementSource:   string(k8s.ManagementSourceAdopted),
		Namespace:          "seatunnel",
		MasterWorkloadName: "st-master",
		MasterServiceName:  "st-master",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrK8sAdoptExternalURLRequired))
	handler := NewHandler(svc, nil)
	assert.Equal(t, http.StatusBadRequest, handler.getStatusCodeForError(err))

	res, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "adopt-with-url",
		HostID:             15,
		ManagementSource:   string(k8s.ManagementSourceAdopted),
		Namespace:          "seatunnel",
		ExternalBaseURL:    "http://10.0.0.8:30080",
		MasterWorkloadName: "st-master",
		MasterServiceName:  "st-master",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
	})
	require.NoError(t, err)
	cfg := res.Cluster.K8sSessionConfig()
	require.NotNil(t, cfg)
	assert.Equal(t, k8s.AccessModeExternal, cfg.AccessMode)
	assert.Equal(t, "http://10.0.0.8:30080", cfg.ExternalBaseURL)
	assert.Equal(t, "3.1.0", res.Cluster.Version)
}

func TestCreateKubernetesAdopt_blocksDuplicateWorkloadRegistration(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-e2e-session"}},
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "e2esess-master", Namespace: "seatunnel-e2e-session"},
			Spec: appsv1.StatefulSetSpec{
				Replicas: int32Ptr(1),
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "master", Image: "apache/seatunnel:3.1.0"}},
					},
				},
			},
		},
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "e2esess-master", Namespace: "seatunnel-e2e-session"},
			Spec: corev1.ServiceSpec{
				Type:  corev1.ServiceTypeNodePort,
				Ports: []corev1.ServicePort{{Name: "http", Port: 8080, NodePort: 31398}},
			},
		},
	)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{
		ID:            15,
		Name:          "k8s-external",
		HostType:      "kubernetes",
		K8sAccessMode: string(k8s.AccessModeExternal),
	})
	svc := setupAdoptTestService(t, cs, hosts)

	_, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "e2esess-first",
		HostID:             15,
		ManagementSource:   string(k8s.ManagementSourceAdopted),
		Namespace:          "seatunnel-e2e-session",
		MasterWorkloadName: "e2esess-master",
		MasterServiceName:  "e2esess-master",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
	})
	require.NoError(t, err)

	_, dupErr := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "e2esess-duplicate",
		HostID:             15,
		ManagementSource:   string(k8s.ManagementSourceAdopted),
		Namespace:          "seatunnel-e2e-session",
		MasterWorkloadName: "e2esess-master",
		MasterServiceName:  "e2esess-master",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
	})
	require.Error(t, dupErr)
	assert.True(t, errors.Is(dupErr, ErrK8sClusterAlreadyAdopted))
	assert.Contains(t, dupErr.Error(), "e2esess-first")

	handler := NewHandler(svc, nil)
	assert.Equal(t, http.StatusConflict, handler.getStatusCodeForError(dupErr))

	clusters, total, listErr := svc.repo.List(ctx, &ClusterFilter{Scope: ClusterScopePersistent})
	require.NoError(t, listErr)
	assert.Equal(t, int64(1), total)
	assert.Len(t, clusters, 1)
}

func TestCreateKubernetesAdopt_hybridWorkloadBackfillsImageVersionAndBlocksDuplicate(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "e2e-adopt-mix"}},
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "legacy-st-hybrid",
				Namespace: "e2e-adopt-mix",
				Labels:    map[string]string{"app": "legacy-st"},
			},
			Spec: appsv1.StatefulSetSpec{
				Replicas: int32Ptr(2),
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "seatunnel", Image: "apache/seatunnel:3.1.0-e2e-adopt"}},
					},
				},
			},
		},
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "legacy-st-svc", Namespace: "e2e-adopt-mix"},
			Spec: corev1.ServiceSpec{
				Type:  corev1.ServiceTypeClusterIP,
				Ports: []corev1.ServicePort{{Name: "http", Port: 8080}},
			},
		},
	)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{
		ID:            16,
		Name:          "k8s-external-hybrid",
		HostType:      "kubernetes",
		K8sNamespace:  "e2e-adopt-mix",
		K8sAccessMode: string(k8s.AccessModeExternal),
	})
	svc := setupAdoptTestService(t, cs, hosts)

	_, missingErr := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:              "hybrid-missing-workload",
		HostID:            16,
		ManagementSource:  string(k8s.ManagementSourceAdopted),
		Namespace:         "e2e-adopt-mix",
		DeploymentMode:    "hybrid",
		ExternalBaseURL:   "http://127.0.0.1:18089",
		MasterServiceName: "legacy-st-svc",
		JavaProxyMode:     string(k8s.JavaProxyModeDisabled),
	})
	require.Error(t, missingErr)
	assert.Contains(t, missingErr.Error(), "hybrid_workload_name")

	res, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "legacy-hybrid-adopted",
		HostID:             16,
		ManagementSource:   string(k8s.ManagementSourceAdopted),
		Namespace:          "e2e-adopt-mix",
		DeploymentMode:     "hybrid",
		HybridWorkloadName: "legacy-st-hybrid",
		MasterServiceName:  "legacy-st-svc",
		LabelSelector:      "app=legacy-st",
		ExternalBaseURL:    "http://127.0.0.1:18089",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotNil(t, res.Cluster)
	assert.Equal(t, DeploymentModeHybrid, res.Cluster.DeploymentMode)
	assert.Equal(t, "3.1.0", res.Cluster.Version)

	cfg := res.Cluster.K8sSessionConfig()
	require.NotNil(t, cfg)
	assert.Equal(t, "hybrid", cfg.DeploymentMode)
	assert.Equal(t, "legacy-st-hybrid", cfg.HybridWorkloadName)
	assert.Equal(t, "apache/seatunnel:3.1.0-e2e-adopt", cfg.Image)
	assert.Equal(t, "3.1.0", cfg.Version)
	assert.Equal(t, 2, cfg.HybridReplicas)
	assert.Equal(t, 2, cfg.MasterReplicas)

	proxySpec := res.Cluster.K8sCompanionProxyConfig()
	require.NotNil(t, proxySpec)
	assert.False(t, proxySpec.Standalone)
	assert.Equal(t, "apache/seatunnel:3.1.0-e2e-adopt", proxySpec.Image)
	require.Len(t, proxySpec.CloneWorkloads, 1)
	assert.Equal(t, k8s.ProxyCloneTarget{Kind: "StatefulSet", Name: "legacy-st-hybrid"}, proxySpec.CloneWorkloads[0])

	_, dupErr := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "legacy-hybrid-duplicate",
		HostID:             16,
		ManagementSource:   string(k8s.ManagementSourceAdopted),
		Namespace:          "e2e-adopt-mix",
		DeploymentMode:     "hybrid",
		HybridWorkloadName: "legacy-st-hybrid",
		MasterServiceName:  "legacy-st-svc",
		ExternalBaseURL:    "http://127.0.0.1:18089",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
	})
	require.Error(t, dupErr)
	assert.True(t, errors.Is(dupErr, ErrK8sClusterAlreadyAdopted))
	handler := NewHandler(svc, nil)
	assert.Equal(t, http.StatusConflict, handler.getStatusCodeForError(dupErr))
}

func TestAdoptedK8sWorkloads(t *testing.T) {
	ctx := context.Background()
	svc := setupAdoptTestService(t, fake.NewSimpleClientset(), NewMockHostProvider())
	hostID := uint(15)
	otherHostID := uint(99)
	seed := func(name string, mode DeploymentMode, k8sHostID *uint, cfg *k8s.SessionConfig) *Cluster {
		t.Helper()
		cluster := &Cluster{
			Name:           name,
			DeploymentMode: mode,
			Status:         ClusterStatusRunning,
			InfraType:      string(infra.TypeK8sSession),
			K8sHostID:      k8sHostID,
			Config:         ClusterConfig{"kubernetes": cfg},
		}
		require.NoError(t, svc.repo.Create(ctx, cluster))
		return cluster
	}

	hybrid := seed("st-hybrid", DeploymentModeHybrid, &hostID, &k8s.SessionConfig{
		HostID: hostID, Namespace: "seatunnel", ManagementSource: k8s.ManagementSourceAdopted,
		DeploymentMode: "hybrid", HybridWorkloadName: "Legacy-St-Hybrid",
	})
	separated := seed("st-separated", DeploymentModeSeparated, &hostID, &k8s.SessionConfig{
		HostID: hostID, Namespace: "seatunnel", ManagementSource: k8s.ManagementSourceAdopted,
		MasterWorkloadName: "E2e-Master", WorkerWorkloadName: "e2e-worker",
	})
	seed("st-other-host", DeploymentModeSeparated, &otherHostID, &k8s.SessionConfig{
		HostID: otherHostID, Namespace: "seatunnel", ManagementSource: k8s.ManagementSourceAdopted,
		MasterWorkloadName: "other-host-master",
	})
	seed("st-other-ns", DeploymentModeSeparated, &hostID, &k8s.SessionConfig{
		HostID: hostID, Namespace: "logs", ManagementSource: k8s.ManagementSourceAdopted,
		MasterWorkloadName: "other-ns-master",
	})

	adopted, err := svc.AdoptedK8sWorkloads(ctx, hostID, "seatunnel")
	require.NoError(t, err)
	require.Len(t, adopted, 3)
	assert.Equal(t, hybrid.ID, adopted["legacy-st-hybrid"].ID)
	assert.Equal(t, separated.ID, adopted["e2e-master"].ID)
	assert.Equal(t, separated.ID, adopted["e2e-worker"].ID)

	otherNS, err := svc.AdoptedK8sWorkloads(ctx, hostID, "logs")
	require.NoError(t, err)
	require.Len(t, otherNS, 1)
	assert.Contains(t, otherNS, "other-ns-master")

	otherHost, err := svc.AdoptedK8sWorkloads(ctx, otherHostID, "seatunnel")
	require.NoError(t, err)
	require.Len(t, otherHost, 1)
	assert.Contains(t, otherHost, "other-host-master")

	empty, err := svc.AdoptedK8sWorkloads(ctx, 77, "seatunnel")
	require.NoError(t, err)
	assert.Empty(t, empty)
}
