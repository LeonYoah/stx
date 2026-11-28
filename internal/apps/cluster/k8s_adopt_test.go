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
