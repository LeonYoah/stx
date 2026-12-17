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
	"context"
	"errors"
	"testing"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func TestK8sApplicationBackendSubmitReconcileRecoverCancelEvents(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&clusterapp.Cluster{}, &clusterapp.ClusterNode{}, &Task{}, &TaskVersion{}, &JobInstance{}, &JobTable{}, &TaskSchedulerBinding{}, &GlobalVariable{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
		j.UID = types.UID("uid-" + j.Name)
		return false, j, nil
	})
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	clusterRepo := clusterapp.NewRepository(db)
	clusterSvc := clusterapp.NewService(clusterRepo, nil, &clusterapp.ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	clusterSvc.SetK8sDependencies(k8sMgr, func(string) ([]byte, error) { return []byte("jar"), nil }, func(context.Context, uint) (bool, error) { return true, nil })

	tplRes, err := clusterSvc.CreateK8sApplicationTemplate(ctx, &clusterapp.K8sAppTemplateRequest{
		Name:           "app-tpl-1",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.0.0",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create app template: %v", err)
	}
	tpl := tplRes.Cluster

	syncRepo := NewRepository(db)
	syncSvc := NewService(syncRepo)
	syncSvc.SetApplicationClusterProvider(clusterSvc)
	syncSvc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	folder, err := syncSvc.CreateTask(ctx, &CreateTaskRequest{
		NodeType: string(TaskNodeTypeFolder),
		Name:     "k8s-app-folder",
	}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := syncSvc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "orders-app-job",
		ClusterID:     tpl.ID,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
		Definition: JSONMap{
			"k8s_application": map[string]interface{}{
				"worker_count": 2,
				"worker_slots": 4,
			},
		},
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, _, err := syncSvc.PublishTask(ctx, task.ID, "v1", 1); err != nil {
		t.Fatalf("publish task: %v", err)
	}

	job, err := syncSvc.SubmitTask(ctx, task.ID, 1, nil)
	if err != nil {
		t.Fatalf("SubmitTask on K8s Application template failed: %v", err)
	}
	if job.ClusterID != tpl.ID {
		t.Fatalf("Boundary #3 violated: job.ClusterID=%d want template ID %d", job.ClusterID, tpl.ID)
	}
	appID := stringValue(job.SubmitSpec, submitSpecAppIDKey)
	ephID := uintValue(job.SubmitSpec, submitSpecEphemeralClusterID)
	if appID == "" || ephID == 0 {
		t.Fatalf("expected application_id and ephemeral_cluster_id in submit_spec, got %+v", job.SubmitSpec)
	}

	if _, err := syncSvc.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "bad-ephemeral-task",
		ClusterID:     ephID,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env {}",
	}, 1); !errors.Is(err, ErrEphemeralClusterTargetForbidden) {
		t.Fatalf("expected ErrEphemeralClusterTargetForbidden, got %v", err)
	}

	createdJob, err := cs.BatchV1().Jobs("app-ns").Get(ctx, appID, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("expected K8s Job %q to exist: %v", appID, err)
	}
	createdJob.Status.Active = 1
	_, _ = cs.BatchV1().Jobs("app-ns").UpdateStatus(ctx, createdJob, metav1.UpdateOptions{})
	_, _ = cs.CoreV1().Pods("app-ns").Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      appID + "-master",
			Namespace: "app-ns",
			Labels:    map[string]string{k8s.AppLabelApplicationID: appID, k8s.AppLabelRole: k8s.AppRoleMaster},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.0.1.20",
			Conditions: []corev1.PodCondition{
				{Type: corev1.PodReady, Status: corev1.ConditionTrue},
			},
		},
	}, metav1.CreateOptions{})
	_, _ = cs.CoreV1().Events("app-ns").Create(ctx, &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: "ev-pull", Namespace: "app-ns"},
		InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: appID + "-master"},
		Type:           "Normal",
		Reason:         "Pulled",
		Message:        "Successfully pulled image",
		Count:          1,
	}, metav1.CreateOptions{})

	refreshed, err := syncSvc.RefreshJobByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("RefreshJobByID failed: %v", err)
	}
	if refreshed.Status != JobStatusRunning {
		t.Fatalf("expected job status running after reconcile, got %s", refreshed.Status)
	}
	ephRow, err := clusterSvc.Get(ctx, ephID)
	if err != nil || ephRow.Status != clusterapp.ClusterStatusRunning || ephRow.InfraType != string(infra.TypeK8sAppInstance) {
		t.Fatalf("expected ephemeral cluster row running, err=%v row=%+v", err, ephRow)
	}

	evRes, err := syncSvc.GetJobK8sEventsForActor(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, job.ID)
	if err != nil || len(evRes.Events) != 1 || evRes.Events[0].Reason != "Pulled" {
		t.Fatalf("unexpected K8s events: err=%v res=%+v", err, evRes)
	}

	canceled, err := syncSvc.CancelJob(ctx, job.ID, false)
	if err != nil {
		t.Fatalf("CancelJob failed: %v", err)
	}
	if canceled.Status != JobStatusCanceled {
		t.Fatalf("expected canceled status, got %s", canceled.Status)
	}
	ephAfter, _ := clusterSvc.Get(ctx, ephID)
	if ephAfter.Status != clusterapp.ClusterStatusStopped {
		t.Fatalf("expected ephemeral cluster stopped after cancel, got %s", ephAfter.Status)
	}

	recovered, err := syncSvc.RecoverJob(ctx, job.ID, 1, nil)
	if err != nil {
		t.Fatalf("RecoverJob failed: %v", err)
	}
	if recovered.PlatformJobID == job.PlatformJobID {
		t.Fatalf("Application recover must generate a fresh job-id, got same %q", recovered.PlatformJobID)
	}
	if gotRestore := stringValue(recovered.SubmitSpec, submitSpecRestoreJobIDKey); gotRestore != job.EngineJobID {
		t.Fatalf("expected restore_job_id=%q, got %q", job.EngineJobID, gotRestore)
	}
}

func TestK8sApplicationBackendReconcileBatchSkipsNPlusOneInSameNamespace(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	getJobCalls := 0
	cs.PrependReactor("get", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		getJobCalls++
		return false, nil, nil
	})
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) { return cs, nil },
	)

	backend := NewK8sApplicationBackend(k8sMgr, nil)
	tpl := &clusterapp.Cluster{
		ID:        1,
		InfraType: string(infra.TypeK8sAppTemplate),
		Config: clusterapp.ClusterConfig{
			"kubernetes_application": map[string]interface{}{
				"host_id":         1,
				"namespace":       "app-ns",
				"image":           "apache/seatunnel:3.1.0",
				"service_account": "seatunnel-application",
			},
		},
	}

	results, err := backend.ReconcileBatch(ctx, tpl, []*JobInstance{
		{
			ID: 10,
			SubmitSpec: JSONMap{
				submitSpecAppIDKey:        "expired-same-ns-1",
				submitSpecAppNamespaceKey: "app-ns",
			},
		},
		{
			ID: 11,
			SubmitSpec: JSONMap{
				submitSpecAppIDKey:        "expired-same-ns-2",
				submitSpecAppNamespaceKey: "",
			},
		},
	})
	if err != nil {
		t.Fatalf("ReconcileBatch failed: %v", err)
	}
	if len(results) != 2 || !results[0].ObserveMissing || !results[1].ObserveMissing {
		t.Fatalf("expected both expired same-ns jobs marked ObserveMissing, got %+v", results)
	}
	if getJobCalls != 0 {
		t.Fatalf("expected 0 N+1 GetApplicationStatus job gets in same namespace, got %d", getJobCalls)
	}

	_, err = backend.ReconcileBatch(ctx, tpl, []*JobInstance{
		{
			ID: 12,
			SubmitSpec: JSONMap{
				submitSpecAppIDKey:        "cross-ns-job",
				submitSpecAppNamespaceKey: "other-ns",
			},
		},
	})
	if err != nil {
		t.Fatalf("ReconcileBatch cross-ns failed: %v", err)
	}
	if getJobCalls != 1 {
		t.Fatalf("expected 1 GetApplicationStatus fallback for different namespace, got %d", getJobCalls)
	}
}
