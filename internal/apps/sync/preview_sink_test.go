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
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	gosync "sync"
	"testing"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

type stubClusterVersionProvider struct {
	versions map[uint]string
}

func (p stubClusterVersionProvider) GetClusterVersion(_ context.Context, clusterID uint) (string, error) {
	return p.versions[clusterID], nil
}

type scriptedStatAgentSender struct {
	hits        map[string]string
	hitsByAgent map[string]map[string]string
}

func (a *scriptedStatAgentSender) SendCommand(_ context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	if commandType != "stat_path" {
		return false, "", nil
	}
	path := params["path"]
	lookup := a.hits
	if agentHits, ok := a.hitsByAgent[agentID]; ok {
		lookup = agentHits
	}
	if resolved, ok := lookup[path]; ok {
		payload, _ := json.Marshal(map[string]interface{}{
			"success": true,
			"message": "exists",
			"details": map[string]string{
				"exists":     "true",
				"is_dir":     "false",
				"path":       resolved,
				"size_bytes": "12345",
			},
		})
		return true, string(payload), nil
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"success": true,
		"message": "missing",
		"details": map[string]string{
			"exists": "false",
			"path":   path,
		},
	})
	return true, string(payload), nil
}

func TestResolvePreviewSinkSpecExplicitOverrideAndK8s(t *testing.T) {
	ctx := context.Background()
	service := newTestSyncService(t)
	service.SetApplicationClusterProvider(staticK8sClusterProvider{
		cluster: &clusterapp.Cluster{
			ID:        21,
			InfraType: string(infra.TypeK8sSession),
			Version:   "3.1.0",
		},
	})
	httpSink := map[string]interface{}{
		"url":     "http://control-plane.example/api/v1/sync/preview/collect",
		"headers": map[string]interface{}{"X-Preview-Token": "tok-k8s"},
	}

	k8sDefault := service.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 21, Definition: JSONMap{}}, httpSink, 100)
	if k8sDefault.Mode != previewSinkModeFallback || k8sDefault.SinkConfig != nil || len(k8sDefault.Warnings) == 0 {
		t.Fatalf("expected K8s default http_fallback with warning, got %+v", k8sDefault)
	}

	k8sOverride := service.resolvePreviewSinkSpec(ctx, &Task{
		ClusterID:  21,
		Definition: JSONMap{"preview_sink_jar": "/opt/seatunnel/lib/stx-preview-sink.jar"},
	}, httpSink, 150)
	if k8sOverride.Mode != previewSinkModeDedicated || k8sOverride.SinkConfig == nil {
		t.Fatalf("expected explicit jar override to enable stx_preview, got %+v", k8sOverride)
	}
	if k8sOverride.SinkConfig["jarPath"] != "/opt/seatunnel/lib/stx-preview-sink.jar" {
		t.Fatalf("unexpected jarPath: %v", k8sOverride.SinkConfig["jarPath"])
	}
	if headers, ok := k8sOverride.SinkConfig["headers"].(map[string]interface{}); !ok || headers["X-Preview-Token"] != "tok-k8s" {
		t.Fatalf("expected headers preserved, got %+v", k8sOverride.SinkConfig["headers"])
	}
}

func TestResolvePreviewSinkSpecVersionMatrixAndAgentStat(t *testing.T) {
	ctx := context.Background()
	httpSink := map[string]interface{}{"url": "http://127.0.0.1:17800/api/v1/sync/preview/collect"}

	t.Run("version below 2.3.9 falls back to http", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetClusterVersionProvider(stubClusterVersionProvider{versions: map[uint]string{1: "2.3.8"}})
		res := service.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 1, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeFallback || res.SinkConfig != nil || len(res.Warnings) == 0 {
			t.Fatalf("expected http_fallback for 2.3.8, got %+v", res)
		}
	})

	t.Run("agent stat resolves tilde jar path", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetClusterVersionProvider(stubClusterVersionProvider{versions: map[uint]string{2: "2.3.13"}})
		service.SetExecutionTargetResolver(&stubExecutionTargetResolver{
			targets: []*ExecutionTarget{{AgentID: "agent-1", InstallDir: "/opt/seatunnel-2.3.13"}},
		})
		service.SetAgentCommandSender(&scriptedStatAgentSender{
			hits: map[string]string{
				"~/.stx/agent/lib/stx-preview-sink.jar": "/home/stx/.stx/agent/lib/stx-preview-sink.jar",
			},
		})
		res := service.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 2, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeDedicated || res.SinkConfig == nil {
			t.Fatalf("expected stx_preview, got %+v", res)
		}
		if res.SinkConfig["jarPath"] != "/home/stx/.stx/agent/lib/stx-preview-sink.jar" {
			t.Fatalf("unexpected resolved jarPath: %v", res.SinkConfig["jarPath"])
		}
		if len(res.Warnings) != 0 {
			t.Fatalf("expected zero warnings on supported version 2.3.13, got %v", res.Warnings)
		}
	})

	t.Run("missing agent jar falls back cleanly", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetClusterVersionProvider(stubClusterVersionProvider{versions: map[uint]string{2: "3.1.0"}})
		service.SetExecutionTargetResolver(&stubExecutionTargetResolver{
			targets: []*ExecutionTarget{{AgentID: "agent-1"}},
		})
		service.SetAgentCommandSender(&scriptedStatAgentSender{hits: map[string]string{}})
		res := service.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 2, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeFallback || len(res.Warnings) == 0 {
			t.Fatalf("expected fallback with warning when jar missing, got %+v", res)
		}
	})

	t.Run("multi-node cluster resolves only when all nodes share exact jar path", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetClusterVersionProvider(stubClusterVersionProvider{versions: map[uint]string{2: "3.1.0"}})
		service.SetExecutionTargetResolver(&stubExecutionTargetResolver{
			targets: []*ExecutionTarget{
				{AgentID: "master-agent", InstallDir: "/opt/seatunnel"},
				{AgentID: "worker-agent", InstallDir: "/opt/seatunnel"},
			},
		})
		sharedPath := "/usr/local/lib/stx-agent/lib/stx-preview-sink.jar"
		service.SetAgentCommandSender(&scriptedStatAgentSender{
			hitsByAgent: map[string]map[string]string{
				"master-agent": {sharedPath: sharedPath},
				"worker-agent": {sharedPath: sharedPath},
			},
		})
		res := service.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 2, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeDedicated || res.SinkConfig == nil || res.SinkConfig["jarPath"] != sharedPath {
			t.Fatalf("expected stx_preview with shared path, got %+v", res)
		}
	})

	t.Run("multi-node cluster falls back when worker node lacks jar", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetClusterVersionProvider(stubClusterVersionProvider{versions: map[uint]string{2: "3.1.0"}})
		service.SetExecutionTargetResolver(&stubExecutionTargetResolver{
			targets: []*ExecutionTarget{
				{AgentID: "master-agent", InstallDir: "/opt/seatunnel"},
				{AgentID: "worker-agent", InstallDir: "/opt/seatunnel"},
			},
		})
		sharedPath := "/usr/local/lib/stx-agent/lib/stx-preview-sink.jar"
		service.SetAgentCommandSender(&scriptedStatAgentSender{
			hitsByAgent: map[string]map[string]string{
				"master-agent": {sharedPath: sharedPath},
				"worker-agent": {},
			},
		})
		res := service.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 2, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeFallback || len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "部分节点") {
			t.Fatalf("expected fallback with partial-missing warning, got %+v", res)
		}
	})

	t.Run("version above max tested emits warning while staying stx_preview", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetClusterVersionProvider(stubClusterVersionProvider{versions: map[uint]string{3: "3.2.0"}})
		res := service.resolvePreviewSinkSpec(ctx, &Task{
			ClusterID:  3,
			Definition: JSONMap{"preview_sink_jar": "/usr/local/lib/stx-agent/lib/stx-preview-sink.jar"},
		}, httpSink, 100)
		if res.Mode != previewSinkModeDedicated || len(res.Warnings) == 0 {
			t.Fatalf("expected stx_preview + untested warning for 3.2.0, got %+v", res)
		}
		if !strings.Contains(strings.Join(res.Warnings, " "), "3.2.0") {
			t.Fatalf("expected warning mentioning 3.2.0, got %v", res.Warnings)
		}
	})
}

func TestDerivePreviewPayloadUnifiedAnd404Fallback(t *testing.T) {
	ctx := context.Background()

	t.Run("zero transforms falls back to DeriveSourcePreview on 404", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
		task := &Task{
			ID:            10,
			ClusterID:     5,
			ContentFormat: ContentFormatHOCON,
			Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
			Definition: JSONMap{
				"preview_sink_jar": "/usr/local/lib/stx-agent/lib/stx-preview-sink.jar",
				"preview_http_sink": map[string]interface{}{
					"url": "http://127.0.0.1:17800/api/v1/sync/preview/collect",
				},
			},
		}
		client := &stubConfigToolClient{
			unifiedErr: &ConfigToolError{StatusCode: http.StatusNotFound, Path: "/api/v1/config/preview/unified", Message: "not found"},
			sourceResp: &ConfigToolPreviewResponse{OK: true, Content: "env {}\nsource { FakeSource {} }\nsink { Http {} }", ContentFormat: "hocon"},
		}
		service.SetConfigToolClient(client)

		payload, format, resp, err := service.derivePreviewPayload(ctx, task, "job-fallback-1", nil)
		if err != nil {
			t.Fatalf("derivePreviewPayload 404 fallback error: %v", err)
		}
		if len(payload) == 0 || format != "hocon" || resp == nil {
			t.Fatalf("unexpected fallback output: payload=%d format=%q resp=%+v", len(payload), format, resp)
		}
		if resp.PreviewSinkMode != previewSinkModeFallback {
			t.Fatalf("expected fallback preview_sink_mode, got %q", resp.PreviewSinkMode)
		}
		if client.lastUnifiedReq == nil || client.lastUnifiedReq.PreviewSink == nil {
			t.Fatalf("expected initial unified request to include previewSink")
		}
		if client.lastSourceReq == nil || client.lastSourceReq.PreviewSink != nil {
			t.Fatalf("expected 404 fallback to clear previewSink on DeriveSourcePreview")
		}
		if len(resp.Warnings) == 0 {
			t.Fatalf("expected fallback warning")
		}
	})

	t.Run("explicit transform selection falls back to DeriveTransformPreview on 404", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
		task := &Task{
			ID:            11,
			ClusterID:     5,
			ContentFormat: ContentFormatHOCON,
			Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\ntransform { Sql {} }\nsink { Console {} }",
			Definition: JSONMap{
				"preview_sink_jar":  "/usr/local/lib/stx-agent/lib/stx-preview-sink.jar",
				"preview_http_sink": map[string]interface{}{"url": "http://127.0.0.1:17800/api/v1/sync/preview/collect"},
			},
		}
		client := &stubConfigToolClient{
			unifiedErr:    &ConfigToolError{StatusCode: http.StatusNotFound, Path: "/api/v1/config/preview/unified", Message: "not found"},
			transformResp: &ConfigToolPreviewResponse{OK: true, Content: "env {}\nsource { FakeSource {} }\ntransform { Sql {} }\nsink { Http {} }", ContentFormat: "hocon"},
		}
		service.SetConfigToolClient(client)

		_, _, resp, err := service.derivePreviewPayload(ctx, task, "job-fallback-tr", &PreviewTaskRequest{TransformNodeID: "transform-0"})
		if err != nil {
			t.Fatalf("derivePreviewPayload transform 404 fallback error: %v", err)
		}
		if client.lastTransformReq == nil || client.lastTransformReq.PreviewSink != nil || client.lastSourceReq != nil {
			t.Fatalf("expected DeriveTransformPreview fallback without previewSink")
		}
		if resp.PreviewSinkMode != previewSinkModeFallback {
			t.Fatalf("expected http_fallback, got %q", resp.PreviewSinkMode)
		}
	})

	t.Run("task with transforms errors instead of dropping transforms on 404", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
		task := &Task{
			ID:            12,
			ClusterID:     5,
			ContentFormat: ContentFormatHOCON,
			Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\ntransform { Sql {} }\nsink { Console {} }",
			Definition: JSONMap{
				"preview_http_sink": map[string]interface{}{"url": "http://127.0.0.1:17800/api/v1/sync/preview/collect"},
			},
		}
		client := &stubConfigToolClient{
			unifiedErr: &ConfigToolError{StatusCode: http.StatusNotFound, Path: "/api/v1/config/preview/unified", Message: "not found"},
			sourceResp: &ConfigToolPreviewResponse{OK: true, Content: "env {}\nsource { FakeSource {} }\nsink { Http {} }", ContentFormat: "hocon"},
		}
		service.SetConfigToolClient(client)

		_, _, _, err := service.derivePreviewPayload(ctx, task, "job-fallback-err", nil)
		if err == nil || !strings.Contains(err.Error(), "stx-java-proxy") {
			t.Fatalf("expected stx-java-proxy upgrade error when transforms would be dropped, got %v", err)
		}
		if client.lastSourceReq != nil {
			t.Fatalf("DeriveSourcePreview must not be called when transforms exist")
		}
	})

	t.Run("old proxy 200 on explicit source mode reports http_fallback", func(t *testing.T) {
		service := newTestSyncService(t)
		service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
		task := &Task{
			ID:            13,
			ClusterID:     5,
			ContentFormat: ContentFormatHOCON,
			Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
			Definition: JSONMap{
				"preview_mode":      "source",
				"preview_sink_jar":  "/usr/local/lib/stx-agent/lib/stx-preview-sink.jar",
				"preview_http_sink": map[string]interface{}{"url": "http://127.0.0.1:17800/api/v1/sync/preview/collect"},
			},
		}
		client := &stubConfigToolClient{
			sourceResp: &ConfigToolPreviewResponse{OK: true, Content: "env {}\nsource { FakeSource {} }\nsink { Http {} }", ContentFormat: "hocon"},
		}
		service.SetConfigToolClient(client)

		_, _, resp, err := service.derivePreviewPayload(ctx, task, "job-old-source-mode", nil)
		if err != nil {
			t.Fatalf("derivePreviewPayload source mode error: %v", err)
		}
		if resp.PreviewSinkMode != previewSinkModeFallback {
			t.Fatalf("expected http_fallback when proxy emits Http sink, got %q", resp.PreviewSinkMode)
		}
	})
}

func TestCollectPreviewEventsConcurrentCallbacks(t *testing.T) {
	ctx := context.Background()
	service := newTestSyncService(t)
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{
		NodeType: string(TaskNodeTypeFolder),
		Name:     "concurrent-ddl-folder",
	}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "concurrent-ddl.conf",
		ClusterID:     1,
		Mode:          string(TaskModeStreaming),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { job.mode = \"STREAMING\" }\nsource { MySQL-CDC {} }\nsink { Console {} }",
		Definition:    JSONMap{"preview_row_limit": 50},
	}, 1)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	now := time.Now().UTC()
	instance := &JobInstance{
		TaskID:        task.ID,
		TaskVersion:   1,
		ClusterID:     1,
		RunType:       RunTypePreview,
		PlatformJobID: "stx-concurrent-preview-1",
		EngineJobID:   "engine-concurrent-1",
		Status:        JobStatusRunning,
		ResultPreview: JSONMap{"preview_sink_mode": previewSinkModeDedicated},
		StartedAt:     &now,
		CreatedBy:     1,
	}
	if err := service.repo.CreateJobInstance(ctx, instance); err != nil {
		t.Fatalf("create job instance: %v", err)
	}
	if err := service.ensurePreviewSession(ctx, task, instance, &PreviewTaskRequest{RowLimit: 50}); err != nil {
		t.Fatalf("ensurePreviewSession: %v", err)
	}

	const workers = 6
	var wg gosync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := &PreviewCollectRequest{
				PlatformJobID: "stx-concurrent-preview-1",
				Events: []PreviewCollectEvent{
					{
						Type:          "row",
						TableID:       "db.orders",
						RowKind:       "+I",
						SchemaVersion: 1,
						Columns:       []string{"id", "worker"},
						Data:          map[string]interface{}{"id": idx, "worker": fmt.Sprintf("w-%d", idx)},
					},
					{
						Type:          "schema_change",
						TableID:       "db.orders",
						SchemaVersion: 2,
						EventType:     "ADD_COLUMN",
						BeforeColumns: []string{"id", "worker"},
						AfterColumns:  []string{"id", "worker", "extra"},
					},
				},
			}
			normalizePreviewCollectRequest(req, nil)
			if collectErr := service.CollectPreview(ctx, req); collectErr != nil {
				errs <- collectErr
			}
		}()
	}
	wg.Wait()
	close(errs)
	for collectErr := range errs {
		t.Fatalf("concurrent CollectPreview failed: %v", collectErr)
	}

	snap, err := service.GetPreviewSnapshot(ctx, instance.ID, "db.orders")
	if err != nil {
		t.Fatalf("GetPreviewSnapshot: %v", err)
	}
	if len(snap.Tables) != 1 {
		t.Fatalf("expected 1 PreviewTable, got %d (%+v)", len(snap.Tables), snap.Tables)
	}
	if snap.TotalRows != workers || snap.TotalSchemaChanges != workers {
		t.Fatalf("expected %d rows and %d schema changes, got rows=%d ddl=%d", workers, workers, snap.TotalRows, snap.TotalSchemaChanges)
	}
	for i, change := range snap.SelectedTable.SchemaChanges {
		if change.EventIndex != i {
			t.Fatalf("expected contiguous EventIndex %d, got %d", i, change.EventIndex)
		}
	}
}

func TestResolvePreviewSinkSpecK8sAutoMount(t *testing.T) {
	ctx := context.Background()
	httpSink := map[string]interface{}{
		"url":     "http://control-plane.example/api/v1/sync/preview/collect",
		"headers": map[string]interface{}{"X-Preview-Token": "tok-k8s"},
	}

	newSyncServiceWithK8s := func(version, mgmtSource string, client kubernetes.Interface) *Service {
		svc := newTestSyncService(t)
		svc.SetApplicationClusterProvider(staticK8sClusterProvider{
			cluster: &clusterapp.Cluster{
				ID:          21,
				ClusterCode: "sess-k8s",
				InfraType:   string(infra.TypeK8sSession),
				Version:     version,
				Config: clusterapp.ClusterConfig{
					"kubernetes": map[string]interface{}{
						"host_id":           1,
						"namespace":         "stx-ns",
						"deployment_mode":   "hybrid",
						"management_source": mgmtSource,
					},
				},
			},
		})
		mgr := k8s.NewClientManagerWithFactory(
			func(_ context.Context, _ uint) (*k8s.Credentials, error) {
				return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://k8s.local", Token: "t"}, nil
			},
			func(_ *rest.Config) (kubernetes.Interface, error) {
				return client, nil
			},
		)
		svc.SetK8sClientManager(mgr)
		return svc
	}

	t.Run("ready mounted k8s session enables stx_preview automatically", func(t *testing.T) {
		cmName := k8s.PreviewSinkConfigMapName("sess-k8s")
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sess-k8s-master-hybrid-0",
				Namespace: "stx-ns",
				Labels: map[string]string{
					k8s.LabelClusterCodeKey:  "sess-k8s",
					k8s.LabelEngineMemberKey: "true",
					k8s.LabelComponentKey:    "hybrid",
				},
			},
			Spec: corev1.PodSpec{
				Volumes: []corev1.Volume{{
					Name: k8s.PreviewSinkJarVolumeName,
					VolumeSource: corev1.VolumeSource{
						ConfigMap: &corev1.ConfigMapVolumeSource{
							LocalObjectReference: corev1.LocalObjectReference{Name: cmName},
						},
					},
				}},
				Containers: []corev1.Container{{
					Name: "sess-k8s-master-hybrid",
					VolumeMounts: []corev1.VolumeMount{{
						Name:      k8s.PreviewSinkJarVolumeName,
						MountPath: k8s.PreviewSinkJarMountDir,
						ReadOnly:  true,
					}},
				}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		}
		client := fake.NewSimpleClientset(
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: "stx-ns"},
				BinaryData: map[string][]byte{k8s.PreviewSinkJarFileKey: []byte("jar")},
			},
			pod,
		)
		svc := newSyncServiceWithK8s("3.1.0", "stx_deployed", client)
		res := svc.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 21, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeDedicated || res.SinkConfig == nil {
			t.Fatalf("expected stx_preview for mounted K8s cluster, got %+v", res)
		}
		if res.SinkConfig["jarPath"] != k8s.PreviewSinkJarMountPath {
			t.Fatalf("got jarPath=%v, want %q", res.SinkConfig["jarPath"], k8s.PreviewSinkJarMountPath)
		}
	})

	t.Run("rolling out mount falls back with rollout warning", func(t *testing.T) {
		cmName := k8s.PreviewSinkConfigMapName("sess-k8s")
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sess-k8s-master-hybrid-0",
				Namespace: "stx-ns",
				Labels: map[string]string{
					k8s.LabelClusterCodeKey:  "sess-k8s",
					k8s.LabelEngineMemberKey: "true",
					k8s.LabelComponentKey:    "hybrid",
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "sess-k8s-master-hybrid"}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		}
		client := fake.NewSimpleClientset(
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: "stx-ns"},
				BinaryData: map[string][]byte{k8s.PreviewSinkJarFileKey: []byte("jar")},
			},
			pod,
		)
		svc := newSyncServiceWithK8s("3.1.0", "stx_deployed", client)
		res := svc.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 21, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeFallback || len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "同步挂载") {
			t.Fatalf("expected rollout fallback warning, got %+v", res)
		}
	})

	t.Run("unmounted legacy stx_deployed cluster returns maintenance hint", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		svc := newSyncServiceWithK8s("3.1.0", "stx_deployed", client)
		res := svc.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 21, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeFallback || len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "维护窗口") {
			t.Fatalf("expected maintenance window hint for unmounted stx_deployed cluster, got %+v", res)
		}
	})

	t.Run("adopted cluster without mount falls back cleanly", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		svc := newSyncServiceWithK8s("3.1.0", "adopted", client)
		res := svc.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 21, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeFallback || len(res.Warnings) == 0 {
			t.Fatalf("expected fallback for adopted cluster without mount, got %+v", res)
		}
	})

	t.Run("unsupported version 2.3.8 falls back even when mounted", func(t *testing.T) {
		cmName := k8s.PreviewSinkConfigMapName("sess-k8s")
		client := fake.NewSimpleClientset(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: "stx-ns"},
			BinaryData: map[string][]byte{k8s.PreviewSinkJarFileKey: []byte("jar")},
		})
		svc := newSyncServiceWithK8s("2.3.8", "stx_deployed", client)
		res := svc.resolvePreviewSinkSpec(ctx, &Task{ClusterID: 21, Definition: JSONMap{}}, httpSink, 100)
		if res.Mode != previewSinkModeFallback || len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "2.3.8") {
			t.Fatalf("expected 2.3.8 incompatibility warning, got %+v", res)
		}
	})
}

func TestPreviewSinkUsesSharedAgentPathsInProxyOrder(t *testing.T) {
	t.Setenv("STX_JAVA_PROXY_HOME", "/control-plane-only")
	const jar = "stx-preview-sink.jar"
	const env = "$STX_JAVA_PROXY_HOME/lib/" + jar
	const custom = "/vm/stx/lib/" + jar
	const system = "/usr/local/lib/stx-agent/lib/" + jar
	const local = "~/.stx/agent/lib/" + jar
	s := newTestSyncService(t)
	s.SetExecutionTargetResolver(&stubExecutionTargetResolver{targets: []*ExecutionTarget{{AgentID: "one", InstallDir: "/engine"}, {AgentID: "two", InstallDir: "/engine"}}})
	master := map[string]string{env: custom, system: system, local: "/user/lib/" + jar}
	worker := map[string]string{custom: custom, system: system, "/user/lib/" + jar: "/user/lib/" + jar}
	s.SetAgentCommandSender(&scriptedStatAgentSender{hitsByAgent: map[string]map[string]string{"one": master, "two": worker}})
	check := func(want string) {
		t.Helper()
		got, partial := s.resolvePreviewSinkJarPathForTarget(context.Background(), nil, 1, "3.1.0", false)
		if got != want || partial {
			t.Fatalf("got path %q partial=%t, want %q", got, partial, want)
		}
	}
	const stale = "/user/lib/stx-preview-sink-v3.jar"
	master["~/.stx/agent/lib/stx-preview-sink-v3.jar"] = stale
	worker[stale] = stale
	check(custom)
	worker[custom] = "/other/" + jar
	check(system)
	delete(master, env)
	check(system)
	delete(master, system)
	check(stale)
	delete(master, "~/.stx/agent/lib/stx-preview-sink-v3.jar")
	check("/user/lib/" + jar)
	if dirs := localPreviewSinkLibDirs(); dirs[0] != "/control-plane-only/lib" || dirs[1] != "/usr/local/lib/stx-agent/lib" {
		t.Fatalf("unexpected local dirs %v", dirs)
	}
}
