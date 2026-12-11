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
	"net/http"
	"strings"
	"testing"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/infra"
)

type stubClusterVersionProvider struct {
	versions map[uint]string
}

func (p stubClusterVersionProvider) GetClusterVersion(_ context.Context, clusterID uint) (string, error) {
	return p.versions[clusterID], nil
}

type scriptedStatAgentSender struct {
	hits map[string]string
}

func (a *scriptedStatAgentSender) SendCommand(_ context.Context, _ string, commandType string, params map[string]string) (bool, string, error) {
	if commandType != "stat_path" {
		return false, "", nil
	}
	path := params["path"]
	if resolved, ok := a.hits[path]; ok {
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
	service := newTestSyncService(t)
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})

	task := &Task{
		ID:            10,
		ClusterID:     5,
		ContentFormat: ContentFormatHOCON,
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\ntransform { Sql {} }\nsink { Console {} }",
		Definition: JSONMap{
			"preview_sink_jar": "/usr/local/lib/stx-agent/lib/stx-preview-sink.jar",
			"preview_http_sink": map[string]interface{}{
				"url": "http://127.0.0.1:17800/api/v1/sync/preview/collect",
			},
		},
	}

	client := &stubConfigToolClient{
		unifiedErr: &ConfigToolError{
			StatusCode: http.StatusNotFound,
			Path:       "/api/v1/config/preview/unified",
			Message:    "not found",
		},
		sourceResp: &ConfigToolPreviewResponse{
			OK:            true,
			Content:       "env {}\nsource { FakeSource {} }\nsink { Http {} }",
			ContentFormat: "hocon",
		},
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
}
