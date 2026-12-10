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

	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func attachMinimalRBACReactors(client *fake.Clientset, ns string, denyRequired bool) {
	client.PrependReactor("get", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "namespaces"}, ns, nil)
	})
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		createAction, ok := action.(k8stesting.CreateAction)
		if !ok {
			return false, nil, nil
		}
		review, ok := createAction.GetObject().(*authv1.SelfSubjectAccessReview)
		if !ok {
			return false, nil, nil
		}
		attr := review.Spec.ResourceAttributes
		allowed := true
		if attr != nil {
			switch attr.Resource {
			case "namespaces":
				allowed = false
			case "serviceaccounts":
				if attr.Verb == "create" || attr.Verb == "delete" {
					allowed = false
				}
			case "roles", "rolebindings", "endpoints":
				allowed = false
			case "statefulsets":
				if denyRequired && attr.Verb == "create" {
					allowed = false
				}
			}
		}
		out := review.DeepCopy()
		out.Status.Allowed = allowed
		return true, out, nil
	})
}

func TestK8sPrecheck_SingleNamespaceMinimalRBAC(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: k8s.DefaultSeaTunnelRunnerServiceAccount, Namespace: "seatunnel-prod"},
	})
	attachMinimalRBACReactors(client, "seatunnel-prod", false)

	mgr := newLifecycleTestManager(client)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{ID: 1, Name: "k8s-min", HostType: "kubernetes", K8sNamespace: "seatunnel-prod"})
	svc := NewService(nil, hosts, nil)
	svc.SetK8sDependencies(mgr, nil, nil)

	res, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID:         1,
		Namespace:      "seatunnel-prod",
		ClusterName:    "min-cluster",
		DeploymentMode: "hybrid",
		HybridMemory:   "1Gi",
	})
	require.NoError(t, err)
	assert.True(t, res.Passed)

	itemsByName := map[string]*K8sPrecheckItem{}
	for _, it := range res.Items {
		itemsByName[it.Name] = it
	}
	require.NotNil(t, itemsByName["api_connectivity"])
	assert.True(t, itemsByName["api_connectivity"].Passed)
	require.NotNil(t, itemsByName["rbac"])
	assert.True(t, itemsByName["rbac"].Passed)
	assert.Equal(t, "info", itemsByName["rbac"].Level)
	require.NotNil(t, itemsByName["metrics_api"])
	assert.True(t, itemsByName["metrics_api"].Passed)
	require.NotNil(t, itemsByName["node_metrics"])
	assert.True(t, itemsByName["node_metrics"].Passed)

	sa, createRBAC := svc.resolveK8sServiceAccountWithRBAC(context.Background(), 1, "seatunnel-prod", "", nil)
	assert.False(t, createRBAC)
	assert.Equal(t, "", sa)

	hosts.AddHost(&HostInfo{
		ID:                       2,
		Name:                     "k8s-custom-sa",
		HostType:                 "kubernetes",
		K8sNamespace:             "seatunnel-prod",
		K8sDefaultServiceAccount: "custom-runner",
	})
	sa2, createRBAC2 := svc.resolveK8sServiceAccountWithRBAC(context.Background(), 2, "seatunnel-prod", "", nil)
	assert.False(t, createRBAC2)
	assert.Equal(t, "custom-runner", sa2)

	resMissing, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID:         2,
		Namespace:      "seatunnel-prod",
		ClusterName:    "min-cluster",
		DeploymentMode: "hybrid",
		HybridMemory:   "1Gi",
	})
	require.NoError(t, err)
	assert.False(t, resMissing.Passed)

	clientDeny := fake.NewSimpleClientset()
	attachMinimalRBACReactors(clientDeny, "seatunnel-prod", true)
	mgrDeny := newLifecycleTestManager(clientDeny)
	svcDeny := NewService(nil, hosts, nil)
	svcDeny.SetK8sDependencies(mgrDeny, nil, nil)
	resDeny, err := svcDeny.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID:         1,
		Namespace:      "seatunnel-prod",
		ClusterName:    "min-cluster",
		DeploymentMode: "hybrid",
		HybridMemory:   "1Gi",
	})
	require.NoError(t, err)
	assert.False(t, resDeny.Passed)
}

func TestK8sPrecheck_ZeroSecretsAndZeroProxy_InClusterAndCredentialChecks(t *testing.T) {
	secretbox.SetSecret("test-precheck-secret")
	t.Cleanup(func() { secretbox.SetSecret("test-session-secret") })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Cluster{}, &ClusterNode{}, &installerapp.ContainerRegistry{}))
	encPass, err := secretbox.Encrypt("robot-secret")
	require.NoError(t, err)
	require.NoError(t, db.Create(&installerapp.ContainerRegistry{
		Host: "harbor.corp.com", Username: "robot", Password: encPass, ProbeStatus: "ok",
	}).Error)

	client := fake.NewSimpleClientset(&corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: k8s.DefaultSeaTunnelRunnerServiceAccount, Namespace: "seatunnel-prod"},
	})
	attachMinimalRBACReactors(client, "seatunnel-prod", false)
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
		attr := review.Spec.ResourceAttributes
		allowed := true
		if attr != nil {
			switch attr.Resource {
			case "namespaces", "roles", "rolebindings", "endpoints", "secrets":
				allowed = false
			case "serviceaccounts":
				if attr.Verb == "create" || attr.Verb == "delete" {
					allowed = false
				}
			case "pods":
				if attr.Subresource == "proxy" || attr.Verb == "delete" {
					allowed = false
				}
			case "services":
				if attr.Subresource == "proxy" {
					allowed = false
				}
			}
		}
		out := review.DeepCopy()
		out.Status.Allowed = allowed
		return true, out, nil
	})
	client.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "forbidden", nil)
	})
	client.PrependReactor("create", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "forbidden", nil)
	})

	mgr := newLifecycleTestManager(client)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{ID: 1, Name: "k8s-strict", HostType: "kubernetes", K8sNamespace: "seatunnel-prod"})
	svc := NewService(NewRepository(db), hosts, nil)
	svc.SetK8sDependencies(mgr, nil, nil)

	resProxyUnsupported, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", AccessMode: "apiserver_proxy",
		ClusterName: "c1", DeploymentMode: "hybrid", HybridMemory: "1Gi",
		Image: "apache/seatunnel:3.1.1", Version: "3.1.1",
	})
	require.NoError(t, err)
	assert.False(t, resProxyUnsupported.Passed)

	resInClusterPublic, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", AccessMode: "in_cluster",
		ClusterName: "c1", DeploymentMode: "hybrid", HybridMemory: "1Gi",
		Image: "apache/seatunnel:3.1.1", Version: "3.1.1",
	})
	require.NoError(t, err)
	assert.True(t, resInClusterPublic.Passed)

	resNeedSecretPerm, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", AccessMode: "in_cluster",
		ClusterName: "c1", DeploymentMode: "hybrid", HybridMemory: "1Gi",
		Image: "harbor.corp.com/team/seatunnel:3.1.1", Version: "3.1.1",
	})
	require.NoError(t, err)
	assert.False(t, resNeedSecretPerm.Passed)

	resManualSecret, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", AccessMode: "in_cluster",
		ClusterName: "c1", DeploymentMode: "hybrid", HybridMemory: "1Gi",
		Image: "harbor.corp.com/team/seatunnel:3.1.1", Version: "3.1.1",
		ImagePullSecrets: "precreated-harbor-secret",
	})
	require.NoError(t, err)
	assert.True(t, resManualSecret.Passed)

	resUnregistered, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", AccessMode: "in_cluster",
		ClusterName: "c1", DeploymentMode: "hybrid", HybridMemory: "1Gi",
		Image: "ghcr.io/custom/seatunnel:3.1.1", Version: "3.1.1",
	})
	require.NoError(t, err)
	assert.True(t, resUnregistered.Passed)

	cfgSkip := &k8s.SessionConfig{
		HostID: 1, Namespace: "seatunnel-prod", Image: "harbor.corp.com/team/seatunnel:3.1.1",
		ImagePullSecrets: []string{"precreated-harbor-secret"},
	}
	require.NoError(t, svc.ensureK8sRegistryCredential(context.Background(), cfgSkip, &Cluster{ClusterCode: "c1"}))
	assert.Equal(t, []string{"precreated-harbor-secret"}, cfgSkip.ImagePullSecrets)

	cfgForbidden := &k8s.SessionConfig{
		HostID: 1, Namespace: "seatunnel-prod", Image: "harbor.corp.com/team/seatunnel:3.1.1",
	}
	credErr := svc.ensureK8sRegistryCredential(context.Background(), cfgForbidden, &Cluster{ClusterCode: "c1"})
	require.ErrorIs(t, credErr, ErrRegistrySecretForbidden)

	resClusterGlobal, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", AccessMode: "in_cluster",
		ClusterName: "c1", DeploymentMode: "hybrid", HybridMemory: "1Gi",
		Image: "harbor.corp.com/team/seatunnel:3.1.1", Version: "3.1.1",
		ImagePullStrategy: k8s.ImagePullStrategyClusterGlobal,
	})
	require.NoError(t, err)
	assert.True(t, resClusterGlobal.Passed)

	cfgGlobal := &k8s.SessionConfig{
		HostID: 1, Namespace: "seatunnel-prod", Image: "harbor.corp.com/team/seatunnel:3.1.1",
		ImagePullStrategy: k8s.ImagePullStrategyClusterGlobal,
	}
	require.NoError(t, svc.ensureK8sRegistryCredential(context.Background(), cfgGlobal, &Cluster{ClusterCode: "c1"}))
	assert.Empty(t, cfgGlobal.ImagePullSecrets)

	_, err = client.CoreV1().ServiceAccounts("seatunnel-prod").Create(context.Background(), &corev1.ServiceAccount{
		ObjectMeta:       metav1.ObjectMeta{Name: "seatunnel-runner-bound", Namespace: "seatunnel-prod"},
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "ns-global-harbor"}},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	resSABound, err := svc.K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", AccessMode: "in_cluster",
		ClusterName: "c1", DeploymentMode: "hybrid", HybridMemory: "1Gi",
		Image: "harbor.corp.com/team/seatunnel:3.1.1", Version: "3.1.1",
		ServiceAccount: "seatunnel-runner-bound",
	})
	require.NoError(t, err)
	assert.True(t, resSABound.Passed)

	cfgSABound := &k8s.SessionConfig{
		HostID: 1, Namespace: "seatunnel-prod", Image: "harbor.corp.com/team/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-runner-bound",
	}
	require.NoError(t, svc.ensureK8sRegistryCredential(context.Background(), cfgSABound, &Cluster{ClusterCode: "c1"}))
	assert.Empty(t, cfgSABound.ImagePullSecrets)

	appCfg := &k8s.ApplicationTemplateConfig{
		HostID: 1, Namespace: "seatunnel-prod", Image: "harbor.corp.com/team/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-runner-bound",
	}
	companionSpec := appCfg.CompanionProxySpec()
	svc.enrichStandaloneProxyPullSecrets(context.Background(), companionSpec)
	assert.Equal(t, []string{"ns-global-harbor"}, companionSpec.ImagePullSecrets)
}

func TestK8sPrecheck_CheckpointPVCBoundAndRWX(t *testing.T) {
	newSvc := func(objects ...runtime.Object) *Service {
		client := fake.NewSimpleClientset(objects...)
		attachMinimalRBACReactors(client, "seatunnel-prod", false)
		mgr := newLifecycleTestManager(client)
		hosts := NewMockHostProvider()
		hosts.AddHost(&HostInfo{ID: 1, Name: "k8s-min", HostType: "kubernetes", K8sNamespace: "seatunnel-prod"})
		svc := NewService(nil, hosts, nil)
		svc.SetK8sDependencies(mgr, nil, nil)
		return svc
	}
	itemByName := func(res *K8sPrecheckResult, name string) *K8sPrecheckItem {
		for _, item := range res.Items {
			if item.Name == name {
				return item
			}
		}
		return nil
	}

	pending := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "checkpoint", Namespace: "seatunnel-prod"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	res, err := newSvc(pending).K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", ClusterName: "pvc-test", DeploymentMode: "hybrid", CheckpointPVC: "checkpoint", HybridMemory: "1Gi",
	})
	require.NoError(t, err)
	item := itemByName(res, "checkpoint_pvc")
	require.NotNil(t, item)
	assert.False(t, item.Passed)
	assert.Contains(t, item.Message, "Bound")

	rwo := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "checkpoint", Namespace: "seatunnel-prod"},
		Spec:       corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	res, err = newSvc(rwo).K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", ClusterName: "pvc-test", DeploymentMode: "hybrid", CheckpointPVC: "checkpoint", HybridReplicas: 2, HybridMemory: "1Gi",
	})
	require.NoError(t, err)
	item = itemByName(res, "checkpoint_pvc")
	require.NotNil(t, item)
	assert.False(t, item.Passed)
	assert.Contains(t, item.Message, "ReadWriteMany")

	rwx := rwo.DeepCopy()
	rwx.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
	res, err = newSvc(rwx).K8sPrecheck(context.Background(), &K8sPrecheckRequest{
		HostID: 1, Namespace: "seatunnel-prod", ClusterName: "pvc-test", DeploymentMode: "hybrid", CheckpointPVC: "checkpoint", HybridReplicas: 2, HybridMemory: "1Gi",
	})
	require.NoError(t, err)
	item = itemByName(res, "checkpoint_pvc")
	require.NotNil(t, item)
	assert.True(t, item.Passed)
}
