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
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newBundleTestRouter(handler *Handler, userID uint64, isAdmin bool) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(auth.ContextKeyUser, &auth.User{ID: userID, Username: "tester", IsAdmin: isAdmin})
		audit.BindOperator(c)
		c.Next()
	})
	router.POST("/bundles/export", handler.ExportBundle)
	router.POST("/bundles/preflight", handler.PreflightBundle)
	router.POST("/bundles/import", handler.ImportBundle)
	return router
}

func TestEnvironmentResolutionAndProductionSubmit(t *testing.T) {
	ctx := context.Background()
	s, engine, file := newOutcomeTestService(t, nil)
	s.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{1: {ID: 1, Environment: "prod"}, 2: {ID: 2, Environment: "test"}, 3: {ID: 3}}})
	for env, value := range map[string]string{"prod": "production-value", "dev": "different"} {
		v, err := s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "HOST", Value: value, Env: env, ValueType: "secret"}, 1)
		require.NoError(t, err)
		require.Equal(t, "******", v.Value)
	}
	for id, want := range map[uint]string{1: "production-value", 2: "", 3: "", 0: ""} {
		v, err := s.resolveTaskContent(ctx, &Task{ClusterID: id, Content: "{{HOST}}"}, nil)
		if want == "" {
			require.ErrorIs(t, err, ErrUndefinedTemplateVariable)
			require.ErrorContains(t, err, "HOST")
			continue
		}
		require.NoError(t, err)
		require.Equal(t, want, v)
	}
	vars, n, err := s.ListGlobalVariablesPaginated(ctx, 1, 20, "prod")
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.False(t, vars[0].NeedsResolution)
	_, err = s.UpdateGlobalVariableForActor(ctx, executionapp.Actor{UserID: 1}, vars[0].ID, &UpdateGlobalVariableRequest{Key: "HOST", ValueType: "string", Value: "******"})
	require.Error(t, err)
	task, err := s.repo.GetTaskByID(ctx, file.ID)
	require.NoError(t, err)
	task.ClusterID = 1
	require.NoError(t, s.repo.UpdateTask(ctx, task))
	task, _, err = s.PublishTask(ctx, task.ID, "release", 1)
	require.NoError(t, err)
	_, err = s.SubmitTask(ctx, task.ID, 1, &TaskDraftPayload{ClusterID: 1, Content: fakeBatchHOCON})
	require.ErrorIs(t, err, ErrProductionPublishRequired)
	task.Content += `
changed="{{HOST}}"`
	require.NoError(t, s.repo.UpdateTask(ctx, task))
	_, err = s.SubmitTask(ctx, task.ID, 1, nil)
	require.ErrorIs(t, err, ErrProductionPublishRequired)
	require.ErrorIs(t, s.submitScheduledTask(ctx, task), ErrProductionPublishRequired)
	source := &JobInstance{TaskID: task.ID, ClusterID: 1, PlatformJobID: "888", Status: JobStatusFailed, SubmitSpec: JSONMap{"submitted_content": "old draft"}}
	require.NoError(t, s.repo.db.Create(source).Error)
	_, err = s.RecoverJob(ctx, source.ID, 1, nil)
	require.ErrorIs(t, err, ErrProductionPublishRequired)
	require.Zero(t, engine.submitCalls)
	_, _, err = s.PublishTask(ctx, task.ID, "release", 1)
	require.NoError(t, err)
	run, err := s.SubmitTask(ctx, task.ID, 1, nil)
	require.NoError(t, err)
	require.Contains(t, string(engine.lastSubmitBody), "production-value")
	require.NotContains(t, run.SubmitSpec["submitted_content"], "production-value")
	require.Equal(t, 1, engine.submitCalls)
}

func TestTaskBundlePermissionsRedactionAndConflicts(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	target := &clusterapp.Cluster{Name: "destination", Version: "2.3.13", Environment: "test"}
	require.NoError(t, db.Create(target).Error)
	actor := executionapp.Actor{UserID: 1}
	other := executionapp.Actor{UserID: 2}
	root := &Task{Name: "root", NodeType: TaskNodeTypeFolder, CreatedBy: 1, Definition: JSONMap{"access_level": "private"}}
	require.NoError(t, db.Create(root).Error)
	empty := &Task{ParentID: &root.ID, Name: "empty", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(empty).Error)
	_, err := s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_PASS", ValueType: "secret", Value: "sensitive-example", Env: "prod"}, 1)
	require.NoError(t, err)
	vars, err := s.repo.ListGlobalVariables(ctx)
	require.NoError(t, err)
	file := &Task{ParentID: &root.ID, Name: "load", NodeType: TaskNodeTypeFile, ClusterID: 42, CreatedBy: 1, Content: `password="{{DB_PASS}}" host="{{HOST}}"`, Definition: JSONMap{"access_level": "private", "preview_http_sink": JSONMap{"url": "https://old/foo/gateway/api/v1/sync/preview/collect/?key=hidden", "array_mode": true}, "foo": []any{"sensitive-example", vars[0].Value}, "history": "hidden", "schedule": JSONMap{"enabled": true}}}
	require.NoError(t, db.Create(file).Error)
	_, _, err = s.PublishTask(ctx, file.ID, "release", 1)
	require.NoError(t, err)
	running := &JobInstance{TaskID: file.ID, Status: JobStatusRunning, ClusterID: 42, SubmitSpec: JSONMap{"submitted_content": "hidden"}}
	require.NoError(t, db.Create(running).Error)
	_, err = s.ExportBundle(ctx, other, BundleSelection{IDs: []uint{file.ID}})
	require.ErrorIs(t, err, ErrTaskPermissionDenied)
	b, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{root.ID, file.ID, root.ID}})
	require.NoError(t, err)
	require.Len(t, b.Entries, 3)
	require.Len(t, b.Variables, 2)
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	for _, bad := range []string{"hidden", "sensitive-example", vars[0].Value, "cluster_id", "parent_id", "access_level", "old/foo", "schedule"} {
		require.NotContains(t, string(raw), bad)
	}
	req := BundleImport{Bundle: b, ClusterID: target.ID, Conflict: "overwrite"}
	_, err = s.ImportBundle(ctx, other, req, false)
	require.ErrorIs(t, err, ErrTaskPermissionDenied)
	plan, err := s.ImportBundle(ctx, actor, req, false)
	require.NoError(t, err)
	require.Equal(t, []string{"HOST"}, plan.Missing)
	require.Equal(t, []string{"DB_PASS"}, plan.MissingSecrets)
	var count int64
	require.NoError(t, db.Model(&TaskVersion{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	req.Preflight = plan.Preflight
	_, err = s.ImportBundle(ctx, actor, req, true)
	require.ErrorIs(t, err, errBundleChanged)
	req.Confirm = true
	require.NoError(t, db.Model(file).Update("description", "changed").Error)
	_, err = s.ImportBundle(ctx, actor, req, true)
	require.ErrorIs(t, err, errBundleChanged)
	for _, mode := range []string{"skip", "rename", "overwrite"} {
		req.Conflict = mode
		plan, err = s.ImportBundle(ctx, actor, req, false)
		require.NoError(t, err)
		req.Preflight = plan.Preflight
		done, err := s.ImportBundle(ctx, actor, req, true)
		require.NoError(t, err)
		require.Zero(t, plan.FirstTaskID)
		switch mode {
		case "skip":
			require.Zero(t, done.FirstTaskID)
		case "rename":
			created, err := s.repo.GetTaskByID(ctx, done.FirstTaskID)
			require.NoError(t, err)
			require.Equal(t, file.Name+"_1", created.Name)
		case "overwrite":
			require.Equal(t, file.ID, done.FirstTaskID)
		}
		require.Equal(t, 1, map[string]int{"skip": done.Skipped, "rename": done.Created, "overwrite": done.Overwritten}[mode])
	}
	updated, err := s.repo.GetTaskByID(ctx, file.ID)
	require.NoError(t, err)
	require.Equal(t, target.ID, updated.ClusterID)
	require.Equal(t, TaskStatusDraft, updated.Status)
	require.Nil(t, updated.Definition["schedule"])
	require.Equal(t, TaskAccessLevelPrivate, updated.AccessLevel())
	_, err = s.taskFromCurrentPublishedVersion(ctx, updated)
	require.ErrorIs(t, err, ErrTaskNotPublished)
	versions, err := s.ListTaskVersions(ctx, file.ID)
	require.NoError(t, err)
	require.Len(t, versions, 2)
	require.True(t, versions[0].Draft)
	require.False(t, versions[1].Draft)
	job, err := s.repo.GetJobInstanceByID(ctx, running.ID)
	require.NoError(t, err)
	require.Equal(t, JobStatusRunning, job.Status)
	require.EqualValues(t, 42, job.ClusterID)
	b.Entries[0].Path = "../root"
	require.ErrorIs(t, b.validate(), errInvalidBundle)
	b.Entries[0].Path = "root"
	b.Entries[0].Description = strings.Repeat("a", 10<<20)
	require.NoError(t, b.validate())
	b.Entries[0].Description = strings.Repeat("a", bundleMaxBytes)
	require.ErrorIs(t, b.validate(), errBundleLimit)
	b.Entries = make([]BundleEntry, 1001)
	require.ErrorIs(t, b.validate(), errBundleLimit)
}

func TestTaskBundleLegacyRootFileRoundTripBeforeTreeLoad(t *testing.T) {
	ctx := context.Background()
	source := newTestSyncService(t)
	legacy := &Task{Name: "legacy_job", NodeType: TaskNodeTypeFile, Mode: TaskModeBatch, ContentFormat: ContentFormatHOCON, Content: "env { parallelism = 2 }", CreatedBy: 3}
	require.NoError(t, source.repo.CreateTask(ctx, legacy))
	require.Nil(t, legacy.ParentID)
	actor := executionapp.Actor{UserID: 3}
	bundle, err := source.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{legacy.ID}})
	require.NoError(t, err)
	original, err := source.repo.ListAllTasks(ctx)
	require.NoError(t, err)
	require.Len(t, original, 1)
	require.Nil(t, original[0].ParentID)

	dest := newAuditAttributionFixture(t)
	require.NoError(t, dest.db.AutoMigrate(&clusterapp.Cluster{}))
	target := &clusterapp.Cluster{Name: "QA", Version: "2.3.13"}
	require.NoError(t, dest.db.WithContext(ctx).Create(target).Error)
	router := dest.newCLIRouter("")
	router.POST("/bundles/preflight", dest.handler.PreflightBundle)
	router.POST("/bundles/import", dest.handler.ImportBundle)
	post := func(action string, req BundleImport) BundleSummary {
		t.Helper()
		body, err := json.Marshal(req)
		require.NoError(t, err)
		res := doJSONRequest(router, http.MethodPost, "/bundles/"+action, string(body), action, "")
		require.Equalf(t, http.StatusOK, res.Code, "%s", res.Body.String())
		var response struct {
			Data BundleSummary `json:"data"`
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &response))
		return response.Data
	}
	req := BundleImport{Bundle: bundle, ClusterID: target.ID, Conflict: "skip"}
	plan := post("preflight", req)
	require.Len(t, bundle.Entries, 2)
	require.Equal(t, TaskNodeTypeFolder, bundle.Entries[0].NodeType)
	require.Equal(t, "workspace", bundle.Entries[0].Path)
	require.Equal(t, TaskNodeTypeFile, bundle.Entries[1].NodeType)
	require.Equal(t, "workspace/legacy_job", bundle.Entries[1].Path)
	require.Equal(t, legacy.Content.String(), bundle.Entries[1].Content)
	require.Equal(t, []string{"workspace"}, plan.Directories)
	require.Equal(t, []string{"workspace/legacy_job"}, plan.NewTasks)
	require.Empty(t, plan.Conflicts)
	req.Confirm, req.Preflight = true, plan.Preflight
	done := post("import", req)
	require.Equal(t, 1, done.DirectoryCount)
	require.Equal(t, 1, done.Created)
	require.Zero(t, done.Skipped)
	tasks, err := dest.service.repo.ListAllTasks(ctx)
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	require.Nil(t, tasks[0].ParentID)
	require.Equal(t, TaskNodeTypeFolder, tasks[0].NodeType)
	require.Equal(t, "workspace", tasks[0].Name)
	require.Equal(t, &tasks[0].ID, tasks[1].ParentID)
	require.Equal(t, TaskNodeTypeFile, tasks[1].NodeType)
	require.Equal(t, legacy.Name, tasks[1].Name)
	require.Equal(t, legacy.Content, tasks[1].Content)
	require.Equal(t, target.ID, tasks[1].ClusterID)
	require.Equal(t, TaskStatusDraft, tasks[1].Status)

	_, err = source.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{0}})
	require.ErrorIs(t, err, errInvalidBundle)
	bundle.Entries = bundle.Entries[1:]
	bundle.Entries[0].Path = legacy.Name
	_, err = dest.service.ImportBundle(ctx, actor, BundleImport{Bundle: bundle, ClusterID: target.ID, Conflict: "skip"}, false)
	require.ErrorIs(t, err, ErrRootFileNotAllowed)
}

func TestTaskBundleLegacyRootFileUsesExistingFolder(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	folder := &Task{Name: "warehouse", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	file := &Task{Name: "legacy_job", NodeType: TaskNodeTypeFile, Content: "env {}", CreatedBy: 1}
	require.NoError(t, s.repo.CreateTask(ctx, folder))
	require.NoError(t, s.repo.CreateTask(ctx, file))
	for _, sel := range []BundleSelection{{All: true}, {IDs: []uint{folder.ID}}} {
		bundle, err := s.ExportBundle(ctx, executionapp.Actor{UserID: 1}, sel)
		require.NoError(t, err)
		require.Len(t, bundle.Entries, 2)
		require.Equal(t, "warehouse/legacy_job", bundle.Entries[1].Path)
	}
}

func TestTaskBundleVisibleTreeAndNewDestination(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	target := &clusterapp.Cluster{Name: "QA", Version: "2.3.13"}
	require.NoError(t, db.Create(target).Error)
	owner := executionapp.Actor{UserID: 3}
	viewer := executionapp.Actor{UserID: 4}
	folder := &Task{Name: "warehouse", Description: "owner-only", NodeType: TaskNodeTypeFolder, CreatedBy: 3, Definition: JSONMap{"access_level": "private"}}
	require.NoError(t, db.Create(folder).Error)
	empty := &Task{Name: "empty", ParentID: &folder.ID, NodeType: TaskNodeTypeFolder, CreatedBy: 3, Definition: JSONMap{"access_level": "private"}}
	require.NoError(t, db.Create(empty).Error)
	file := &Task{Name: "orders", ParentID: &folder.ID, CreatedBy: 3, NodeType: TaskNodeTypeFile, ContentFormat: ContentFormatJSON, Mode: TaskModeStreaming, Content: `{"source":"{{URL}}"}`, Definition: JSONMap{"access_level": string(TaskAccessLevelPublicReadOnly), "preview_http_sink": JSONMap{"url": "https://custom.example/keep"}}}
	require.NoError(t, db.Create(file).Error)
	visible, err := s.ExportBundle(ctx, viewer, BundleSelection{All: true})
	require.NoError(t, err)
	require.Len(t, visible.Entries, 2)
	require.Empty(t, visible.Entries[0].Description)
	b, err := s.ExportBundle(ctx, owner, BundleSelection{All: true})
	require.NoError(t, err)
	require.Len(t, b.Entries, 3)
	dst := &Task{Name: "target", CreatedBy: 4, NodeType: TaskNodeTypeFolder}
	require.NoError(t, db.Create(dst).Error)
	req := BundleImport{Bundle: b, ClusterID: target.ID, ParentID: dst.ID, Conflict: "skip"}
	plan, err := s.ImportBundle(ctx, viewer, req, false)
	require.NoError(t, err)
	require.Equal(t, 2, plan.DirectoryCount)
	require.Equal(t, []string{"warehouse/orders"}, plan.NewTasks)
	var count int64
	require.NoError(t, db.Model(&Task{}).Count(&count).Error)
	require.EqualValues(t, 4, count)
	req.Confirm = true
	req.Preflight = plan.Preflight
	result, err := s.ImportBundle(ctx, viewer, req, true)
	require.NoError(t, err)
	require.Equal(t, 1, result.Created)
	var parent, child Task
	require.NoError(t, db.Where("parent_id = ?", dst.ID).First(&parent).Error)
	require.NoError(t, db.Where("parent_id = ? AND name = ?", parent.ID, "orders").First(&child).Error)
	require.Equal(t, target.ID, child.ClusterID)
	require.Equal(t, TaskStatusDraft, child.Status)
	require.Equal(t, TaskAccessLevelPrivate, child.AccessLevel())
	require.EqualValues(t, 4, child.CreatedBy)
	require.Equal(t, file.Content, child.Content)
	require.Contains(t, child.Definition["preview_http_sink"], "url")
	b.Entries[2].References = nil
	require.ErrorIs(t, b.validate(), errInvalidBundle)
}

func TestEnvironmentSecretMaskOnPreviewMetadata(t *testing.T) {
	task := &Task{runtimeMask: maskValues([]string{"content", `demo"private`})}
	resp := &ConfigToolPreviewResponse{Content: `key="content"`, Warnings: []string{`demo"private`}, Config: map[string]any{"nested": []any{"content"}}}
	masked, err := maskConfigResponse(task, resp)
	require.NoError(t, err)
	require.Equal(t, `key="******"`, masked.Content)
	require.Equal(t, `key="content"`, resp.Content)
	require.Equal(t, []string{"******"}, masked.Warnings)
	require.Equal(t, []any{"******"}, masked.Config["nested"])
	var event ConfigToolStreamEvent
	task.maskConfigEvents(func(e ConfigToolStreamEvent) { event = e })(ConfigToolStreamEvent{Message: "example content"})
	require.Equal(t, "example ******", event.Message)
	require.Equal(t, "PRODUCTION_PUBLISH_REQUIRED", syncErrorCode(ErrProductionPublishRequired))
	require.Equal(t, 409, (&Handler{}).getStatusCodeForError(ErrProductionPublishRequired))
}

func TestTaskBundleStripsInfraFieldsAndRedactsK8sApplicationEnv(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	folder := &Task{Name: "infra", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(folder).Error)
	file := &Task{
		ParentID:      &folder.ID,
		Name:          "k8s_job",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `source { Jdbc { password = "inline-secret" username = "root" } }`,
		Definition: JSONMap{
			"engine_base_url":        "http://engine.internal:8080",
			"rest_api_base_url":      "http://rest.internal:8080",
			"engine_legacy_base_url": "http://legacy.internal:8080",
			"proxy_base_url":         "http://proxy.internal:8080",
			"java_proxy_base_url":    "http://java-proxy.internal:18080",
			"config_tool_base_url":   "http://config-tool.internal:9000",
			"local_node_id":          float64(77),
			"preview_sink_jar":       "/opt/seatunnel/lib/stx-preview-sink.jar",
			"k8s_application": JSONMap{
				"worker_count": float64(2),
				"env": []any{
					map[string]any{"name": "TZ", "value": "UTC"},
					map[string]any{"name": "DB_PASSWORD", "value": "plain-db-pass"},
					map[string]any{"name": "APP_SECRET_V1", "value": "plain-app-secret"},
					map[string]any{"name": "API_TOKEN", "value": "plain-api-token"},
					map[string]any{"name": "SIGNING_KEY", "value": "plain-signing-key"},
					map[string]any{"name": "AWS_CREDENTIAL", "value": "plain-aws-cred"},
					map[string]any{"name": "SHARED_TOKEN", "value": "{{SHARED_TOKEN_VAR}}"},
					map[string]any{"name": "REF_PASS", "secret_ref": "db-sec", "key": "password"},
				},
			},
		},
	}
	require.NoError(t, db.Create(file).Error)

	bundle, err := s.ExportBundle(ctx, executionapp.Actor{UserID: 1}, BundleSelection{IDs: []uint{file.ID}})
	require.NoError(t, err)
	require.True(t, bundle.ValuesOmitted)
	raw, err := json.Marshal(bundle)
	require.NoError(t, err)
	rawStr := string(raw)
	for _, stripped := range []string{
		"engine_base_url", "rest_api_base_url", "engine_legacy_base_url",
		"proxy_base_url", "java_proxy_base_url", "config_tool_base_url",
		"local_node_id", "preview_sink_jar",
		"inline-secret", "plain-db-pass", "plain-app-secret",
		"plain-api-token", "plain-signing-key", "plain-aws-cred",
	} {
		require.NotContains(t, rawStr, stripped)
	}
	var exportedFile BundleEntry
	for _, entry := range bundle.Entries {
		if entry.NodeType == TaskNodeTypeFile {
			exportedFile = entry
		}
	}
	require.Contains(t, exportedFile.Content, `password = "******"`)
	k8sApp, ok := exportedFile.Definition["k8s_application"].(map[string]any)
	require.True(t, ok)
	envList, ok := k8sApp["env"].([]any)
	require.True(t, ok)
	byName := map[string]map[string]any{}
	for _, item := range envList {
		m := item.(map[string]any)
		byName[m["name"].(string)] = m
	}
	require.Equal(t, "UTC", byName["TZ"]["value"])
	require.Equal(t, "******", byName["DB_PASSWORD"]["value"])
	require.Equal(t, "******", byName["APP_SECRET_V1"]["value"])
	require.Equal(t, "******", byName["API_TOKEN"]["value"])
	require.Equal(t, "******", byName["SIGNING_KEY"]["value"])
	require.Equal(t, "******", byName["AWS_CREDENTIAL"]["value"])
	require.Equal(t, "{{SHARED_TOKEN_VAR}}", byName["SHARED_TOKEN"]["value"])
	require.Equal(t, "db-sec", byName["REF_PASS"]["secret_ref"])
}

func TestTaskBundleScopedSecretScrubbingRobustnessAndNoOracle(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db

	require.NoError(t, db.Create(&GlobalVariable{
		Key: "BROKEN_SECRET", Env: "dev", Value: "enc:v1:corrupted-not-valid-base64!!!", ValueType: GlobalVariableTypeSecret, CreatedBy: 1,
	}).Error)
	_, err := s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "SHORT_ROOT", Env: "dev", ValueType: "secret", Value: "root"}, 1)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "SHORT_TEST", Env: "dev", ValueType: "secret", Value: "test"}, 2)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "USER1_SECRET", Env: "dev", ValueType: "secret", Value: "user1-super-secret-value"}, 1)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "UNREFERENCED_SECRET", Env: "dev", ValueType: "secret", Value: "unrelated-secret-value"}, 1)
	require.NoError(t, err)

	rootFolder := &Task{Name: "root", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(rootFolder).Error)
	u1Task := &Task{
		ParentID:      &rootFolder.ID,
		Name:          "test_json",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatJSON,
		CreatedBy:     1,
		Description:   "uses root and test and unrelated-secret-value",
		Content:       `{"username":"root","env":"test","ref":"{{SHORT_ROOT}}","broken":"{{BROKEN_SECRET}}","note":"unrelated-secret-value"}`,
	}
	require.NoError(t, db.Create(u1Task).Error)

	b1, err := s.ExportBundle(ctx, executionapp.Actor{UserID: 1}, BundleSelection{IDs: []uint{u1Task.ID}})
	require.NoError(t, err)
	require.Len(t, b1.Entries, 2)
	require.Equal(t, "root/test_json", b1.Entries[1].Path)
	require.True(t, json.Valid([]byte(b1.Entries[1].Content)))
	require.Contains(t, b1.Entries[1].Content, `"username":"root"`)
	require.Contains(t, b1.Entries[1].Content, `"env":"test"`)
	require.Contains(t, b1.Entries[1].Content, `"note":"unrelated-secret-value"`)

	u2Folder := &Task{Name: "u2", NodeType: TaskNodeTypeFolder, CreatedBy: 2}
	require.NoError(t, db.Create(u2Folder).Error)
	u2Probe := &Task{
		ParentID:      &u2Folder.ID,
		Name:          "probe",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     2,
		Description:   "guess=user1-super-secret-value",
		Content:       `ref = "{{USER1_SECRET}}"`,
	}
	require.NoError(t, db.Create(u2Probe).Error)
	b2, err := s.ExportBundle(ctx, executionapp.Actor{UserID: 2}, BundleSelection{IDs: []uint{u2Probe.ID}})
	require.NoError(t, err)
	require.Equal(t, "guess=user1-super-secret-value", b2.Entries[1].Description)
}

func TestTaskBundleRootFileACLCollisionCaseVariantsDefaultsAndMustache(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	target := &clusterapp.Cluster{Name: "dev-cluster", Version: "2.3.13", Environment: "dev"}
	require.NoError(t, db.Create(target).Error)

	u1Private := &Task{Name: "u1_private", NodeType: TaskNodeTypeFolder, CreatedBy: 1, Definition: JSONMap{"access_level": "private"}}
	require.NoError(t, db.Create(u1Private).Error)
	u1Child := &Task{ParentID: &u1Private.ID, Name: "legacy_job", NodeType: TaskNodeTypeFile, Mode: TaskModeBatch, ContentFormat: ContentFormatHOCON, CreatedBy: 1, Content: "env {}", Definition: JSONMap{"access_level": "private"}}
	require.NoError(t, db.Create(u1Child).Error)
	u1RootCollide := &Task{Name: "legacy_job", NodeType: TaskNodeTypeFile, CreatedBy: 1, Content: "env {}", Definition: JSONMap{"access_level": "private"}}
	require.NoError(t, db.Create(u1RootCollide).Error)
	u1RootCase := &Task{Name: "Legacy_Job", NodeType: TaskNodeTypeFile, CreatedBy: 1, Content: "env {}", Definition: JSONMap{"access_level": "private"}}
	require.NoError(t, db.Create(u1RootCase).Error)

	u2RootFile := &Task{
		Name:      "u2_legacy",
		NodeType:  TaskNodeTypeFile,
		CreatedBy: 2,
		Content:   `query = "SELECT '{{#items}}{{ foo bar }}{{/items}}' WHERE host = '{{DB_HOST}}' AND fmt = '{{ user | upper }}'"`,
	}
	require.NoError(t, db.Create(u2RootFile).Error)
	require.NoError(t, db.Model(u2RootFile).Updates(map[string]any{"mode": "", "content_format": ""}).Error)

	b2, err := s.ExportBundle(ctx, executionapp.Actor{UserID: 2}, BundleSelection{All: true})
	require.NoError(t, err)
	require.Len(t, b2.Entries, 2)
	require.Equal(t, "workspace", b2.Entries[0].Path)
	require.Equal(t, "workspace/u2_legacy", b2.Entries[1].Path)
	require.Equal(t, TaskModeBatch, b2.Entries[1].Mode)
	require.Equal(t, ContentFormatHOCON, b2.Entries[1].ContentFormat)
	require.Equal(t, []string{"DB_HOST"}, b2.Entries[1].References)
	require.Len(t, b2.Variables, 1)
	require.Equal(t, "DB_HOST", b2.Variables[0].Key)
	require.NotContains(t, b2.Entries[0].Path, "u1_private")

	plan, err := s.ImportBundle(ctx, executionapp.Actor{UserID: 2}, BundleImport{Bundle: b2, ClusterID: target.ID, Conflict: "skip"}, false)
	require.NoError(t, err)
	require.Equal(t, "dev", plan.TargetEnvironment)
	require.False(t, plan.ProdOverwriteWarning)

	b1, err := s.ExportBundle(ctx, executionapp.Actor{UserID: 1}, BundleSelection{All: true})
	require.NoError(t, err)
	paths := make([]string, 0, len(b1.Entries))
	for _, entry := range b1.Entries {
		paths = append(paths, entry.Path)
	}
	require.Contains(t, paths, "u1_private/legacy_job")
	require.Contains(t, paths, "workspace/legacy_job")
	require.Contains(t, paths, "workspace/Legacy_Job_1")
}

func TestTaskBundleFileVsFolderCollisionOversized413AndExportAudit(t *testing.T) {
	fixture := newAuditAttributionFixture(t)
	db := fixture.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	target := &clusterapp.Cluster{Name: "staging-free-test", Version: "2.3.13", Environment: "test"}
	require.NoError(t, db.Create(target).Error)

	apps := &Task{Name: "apps", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(apps).Error)
	clashFolder := &Task{ParentID: &apps.ID, Name: "clash_folder", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(clashFolder).Error)
	clashFile := &Task{ParentID: &apps.ID, Name: "clash_file", NodeType: TaskNodeTypeFile, Mode: TaskModeBatch, ContentFormat: ContentFormatHOCON, CreatedBy: 1, Content: "env {}"}
	require.NoError(t, db.Create(clashFile).Error)

	router := fixture.newCLIRouter("")
	router.POST("/bundles/export", fixture.handler.ExportBundle)
	router.POST("/bundles/preflight", fixture.handler.PreflightBundle)
	router.POST("/bundles/import", fixture.handler.ImportBundle)

	res := doJSONRequest(router, http.MethodPost, "/bundles/export", `{"all":true}`, "export", "")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var exportLogs []audit.AuditLog
	require.NoError(t, db.Where("action = ? AND resource_type = ?", "export", "sync_task_bundle").Find(&exportLogs).Error)
	require.Len(t, exportLogs, 1)
	require.Equal(t, "sync.bundle.export", exportLogs[0].Details["operation_id"])
	require.EqualValues(t, 1, exportLogs[0].Details["task_count"])
	require.EqualValues(t, 2, exportLogs[0].Details["folder_count"])

	oversized := `{"bundle":{"schema_version":1,"entries":[{"description":"` + strings.Repeat("a", bundleMaxBytes+bundleRequestHeadroomBytes+8192) + `"}]}}`
	reqOversized := httptest.NewRequest(http.MethodPost, "/bundles/preflight", strings.NewReader(oversized))
	reqOversized.Header.Set("Content-Type", "application/json")
	recOversized := httptest.NewRecorder()
	router.ServeHTTP(recOversized, reqOversized)
	require.Equal(t, http.StatusRequestEntityTooLarge, recOversized.Code)
	require.Contains(t, recOversized.Body.String(), "32 MiB")

	fileVsFolderBundle := &TaskBundle{
		SchemaVersion: 1,
		ExportedAt:    apps.CreatedAt,
		SourceVersion: "test",
		ValuesOmitted: true,
		Variables:     []BundleVariable{},
		Entries: []BundleEntry{
			{Path: "apps", Name: "apps", NodeType: TaskNodeTypeFolder},
			{Path: "apps/clash_folder", Name: "clash_folder", NodeType: TaskNodeTypeFile, Mode: TaskModeBatch, ContentFormat: ContentFormatHOCON, Content: "env {}"},
		},
	}
	postBundle := func(conflict string, bundle *TaskBundle) *httptest.ResponseRecorder {
		body, err := json.Marshal(BundleImport{Bundle: bundle, ClusterID: target.ID, Conflict: conflict})
		require.NoError(t, err)
		return doJSONRequest(router, http.MethodPost, "/bundles/preflight", string(body), "preflight", "")
	}
	require.Equal(t, http.StatusConflict, postBundle("overwrite", fileVsFolderBundle).Code)
	skipRec := postBundle("skip", fileVsFolderBundle)
	require.Equal(t, http.StatusOK, skipRec.Code, skipRec.Body.String())
	var skipResp struct{ Data BundleSummary }
	require.NoError(t, json.Unmarshal(skipRec.Body.Bytes(), &skipResp))
	require.Equal(t, 1, skipResp.Data.Skipped)
	require.Equal(t, []string{"apps/clash_folder"}, skipResp.Data.Conflicts)
	renameRec := postBundle("rename", fileVsFolderBundle)
	require.Equal(t, http.StatusOK, renameRec.Code, renameRec.Body.String())
	var renameResp struct{ Data BundleSummary }
	require.NoError(t, json.Unmarshal(renameRec.Body.Bytes(), &renameResp))
	require.Equal(t, 1, renameResp.Data.Created)
	require.Equal(t, []string{"apps/clash_folder_1"}, renameResp.Data.NewTasks)

	folderVsFileBundle := &TaskBundle{
		SchemaVersion: 1,
		ExportedAt:    apps.CreatedAt,
		SourceVersion: "test",
		ValuesOmitted: true,
		Variables:     []BundleVariable{},
		Entries: []BundleEntry{
			{Path: "apps", Name: "apps", NodeType: TaskNodeTypeFolder},
			{Path: "apps/clash_file", Name: "clash_file", NodeType: TaskNodeTypeFolder},
			{Path: "apps/clash_file/sub_job", Name: "sub_job", NodeType: TaskNodeTypeFile, Mode: TaskModeBatch, ContentFormat: ContentFormatHOCON, Content: "env {}"},
		},
	}
	require.Equal(t, http.StatusConflict, postBundle("overwrite", folderVsFileBundle).Code)
	skipFolderRec := postBundle("skip", folderVsFileBundle)
	require.Equal(t, http.StatusOK, skipFolderRec.Code, skipFolderRec.Body.String())
	var skipFolderResp struct{ Data BundleSummary }
	require.NoError(t, json.Unmarshal(skipFolderRec.Body.Bytes(), &skipFolderResp))
	require.Equal(t, 1, skipFolderResp.Data.Skipped)

	renameFolderRec := postBundle("rename", folderVsFileBundle)
	require.Equal(t, http.StatusOK, renameFolderRec.Code, renameFolderRec.Body.String())
	var renameFolderResp struct{ Data BundleSummary }
	require.NoError(t, json.Unmarshal(renameFolderRec.Body.Bytes(), &renameFolderResp))
	require.Equal(t, []string{"apps/clash_file_1"}, renameFolderResp.Data.Directories)
	require.Equal(t, []string{"apps/clash_file_1/sub_job"}, renameFolderResp.Data.NewTasks)

	execBody, err := json.Marshal(BundleImport{
		Bundle: folderVsFileBundle, ClusterID: target.ID, Conflict: "rename", Preflight: renameFolderResp.Data.Preflight, Confirm: true,
	})
	require.NoError(t, err)
	execRec := doJSONRequest(router, http.MethodPost, "/bundles/import", string(execBody), "import", "")
	require.Equal(t, http.StatusOK, execRec.Code, execRec.Body.String())
	var createdFolder Task
	require.NoError(t, db.Where("parent_id = ? AND name = ?", apps.ID, "clash_file_1").First(&createdFolder).Error)
	var createdChild Task
	require.NoError(t, db.Where("parent_id = ? AND name = ?", createdFolder.ID, "sub_job").First(&createdChild).Error)
	require.Equal(t, TaskStatusDraft, createdChild.Status)
	cfg, err := parseTaskSchedule(createdChild.Definition)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
}

func TestTaskBundleProdOverwriteWarningAndScheduleDraftSafety(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	prodCluster := &clusterapp.Cluster{Name: "prod-c", Version: "2.3.13", Environment: "prod"}
	testCluster := &clusterapp.Cluster{Name: "test-c", Version: "2.3.13", Environment: "test"}
	require.NoError(t, db.Create(prodCluster).Error)
	require.NoError(t, db.Create(testCluster).Error)

	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	folder := &Task{Name: "etl", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(folder).Error)
	existing := &Task{
		ParentID:      &folder.ID,
		Name:          "orders",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     prodCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
		Definition:    JSONMap{"schedule": JSONMap{"enabled": true, "cron_expr": "*/5 * * * *"}},
	}
	require.NoError(t, db.Create(existing).Error)
	_, _, err := s.PublishTask(ctx, existing.ID, "v1", 1)
	require.NoError(t, err)

	bundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{existing.ID}})
	require.NoError(t, err)

	prodOverwritePlan, err := s.ImportBundle(ctx, actor, BundleImport{Bundle: bundle, ClusterID: prodCluster.ID, Conflict: "overwrite"}, false)
	require.NoError(t, err)
	require.Equal(t, "prod", prodOverwritePlan.TargetEnvironment)
	require.True(t, prodOverwritePlan.ProdOverwriteWarning)
	require.Equal(t, 1, prodOverwritePlan.Overwritten)

	prodRenamePlan, err := s.ImportBundle(ctx, actor, BundleImport{Bundle: bundle, ClusterID: prodCluster.ID, Conflict: "rename"}, false)
	require.NoError(t, err)
	require.Equal(t, "prod", prodRenamePlan.TargetEnvironment)
	require.False(t, prodRenamePlan.ProdOverwriteWarning)

	testOverwritePlan, err := s.ImportBundle(ctx, actor, BundleImport{Bundle: bundle, ClusterID: testCluster.ID, Conflict: "overwrite"}, false)
	require.NoError(t, err)
	require.Equal(t, "test", testOverwritePlan.TargetEnvironment)
	require.True(t, testOverwritePlan.ProdOverwriteWarning)
	require.Equal(t, []uint{prodCluster.ID}, testOverwritePlan.OverwriteClusterIDs)
	require.Empty(t, prodRenamePlan.OverwriteClusterIDs)

	_, err = s.ImportBundle(ctx, actor, BundleImport{
		Bundle: bundle, ClusterID: prodCluster.ID, Conflict: "overwrite", Preflight: prodOverwritePlan.Preflight, Confirm: true,
	}, true)
	require.NoError(t, err)
	reloaded, err := s.repo.GetTaskByID(ctx, existing.ID)
	require.NoError(t, err)
	require.Equal(t, TaskStatusDraft, reloaded.Status)
	cfg, err := parseTaskSchedule(reloaded.Definition)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
}

func TestTaskBundleImportNormalizesModeAndDropsK8sOverrides(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	standardCluster := &clusterapp.Cluster{Name: "std-cluster", Version: "2.3.13", Environment: "test"}
	k8sTplCluster := &clusterapp.Cluster{Name: "k8s-tpl", Version: "2.3.13", Environment: "test", InfraType: string(infra.TypeK8sAppTemplate)}
	require.NoError(t, db.Create(standardCluster).Error)
	require.NoError(t, db.Create(k8sTplCluster).Error)

	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	folder := &Task{Name: "jobs", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(folder).Error)
	file := &Task{
		ParentID:      &folder.ID,
		Name:          "k8s_local",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 1 }",
		Definition: JSONMap{
			"execution_mode": "local",
			"k8s_application": JSONMap{
				"worker_count": float64(2),
			},
		},
	}
	require.NoError(t, db.Create(file).Error)

	bundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{file.ID}})
	require.NoError(t, err)

	stdTargetFolder := &Task{Name: "dst_std", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(stdTargetFolder).Error)
	stdReq := BundleImport{Bundle: bundle, ClusterID: standardCluster.ID, ParentID: stdTargetFolder.ID, Conflict: "skip"}
	stdPlan, err := s.ImportBundle(ctx, actor, stdReq, false)
	require.NoError(t, err)
	require.Equal(t, []string{"jobs/k8s_local"}, stdPlan.NormalizedExecutionModes)
	require.Equal(t, []string{"jobs/k8s_local"}, stdPlan.DroppedK8sOverrides)

	stdReq.Preflight = stdPlan.Preflight
	stdReq.Confirm = true
	stdDone, err := s.ImportBundle(ctx, actor, stdReq, true)
	require.NoError(t, err)
	require.Equal(t, []string{"jobs/k8s_local"}, stdDone.NormalizedExecutionModes)
	require.Equal(t, []string{"jobs/k8s_local"}, stdDone.DroppedK8sOverrides)

	var stdParent, stdChild Task
	require.NoError(t, db.Where("parent_id = ?", stdTargetFolder.ID).First(&stdParent).Error)
	require.NoError(t, db.Where("parent_id = ? AND name = ?", stdParent.ID, "k8s_local").First(&stdChild).Error)
	require.Equal(t, "cluster", stdChild.Definition["execution_mode"])
	_, hasK8s := stdChild.Definition["k8s_application"]
	require.False(t, hasK8s)

	tplTargetFolder := &Task{Name: "dst_tpl", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(tplTargetFolder).Error)
	tplReq := BundleImport{Bundle: bundle, ClusterID: k8sTplCluster.ID, ParentID: tplTargetFolder.ID, Conflict: "skip"}
	tplPlan, err := s.ImportBundle(ctx, actor, tplReq, false)
	require.NoError(t, err)
	require.Equal(t, []string{"jobs/k8s_local"}, tplPlan.NormalizedExecutionModes)
	require.Empty(t, tplPlan.DroppedK8sOverrides)

	tplReq.Preflight = tplPlan.Preflight
	tplReq.Confirm = true
	_, err = s.ImportBundle(ctx, actor, tplReq, true)
	require.NoError(t, err)

	var tplParent, tplChild Task
	require.NoError(t, db.Where("parent_id = ?", tplTargetFolder.ID).First(&tplParent).Error)
	require.NoError(t, db.Where("parent_id = ? AND name = ?", tplParent.ID, "k8s_local").First(&tplChild).Error)
	require.Equal(t, "cluster", tplChild.Definition["execution_mode"])
	k8sOverride, ok := tplChild.Definition["k8s_application"].(map[string]any)
	require.True(t, ok)
	require.EqualValues(t, 2, k8sOverride["worker_count"])
}

func TestTaskBundleOverwritePreservesScheduleDisabled(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	target := &clusterapp.Cluster{Name: "sched-cluster", Version: "2.3.13", Environment: "test"}
	require.NoError(t, db.Create(target).Error)

	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	folder := &Task{Name: "sched", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(folder).Error)
	existing := &Task{
		ParentID:      &folder.ID,
		Name:          "nightly",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     target.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
		Definition: JSONMap{
			"schedule": JSONMap{
				"enabled":   true,
				"cron_expr": "*/5 * * * *",
				"timezone":  "Asia/Shanghai",
			},
		},
	}
	require.NoError(t, db.Create(existing).Error)
	_, _, err := s.PublishTask(ctx, existing.ID, "v1", 1)
	require.NoError(t, err)

	bundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{existing.ID}})
	require.NoError(t, err)
	bundle.Entries[1].Content = "env { parallelism = 4 }"

	req := BundleImport{Bundle: bundle, ClusterID: target.ID, Conflict: "overwrite"}
	plan, err := s.ImportBundle(ctx, actor, req, false)
	require.NoError(t, err)
	req.Preflight = plan.Preflight
	req.Confirm = true
	_, err = s.ImportBundle(ctx, actor, req, true)
	require.NoError(t, err)

	reloaded, err := s.repo.GetTaskByID(ctx, existing.ID)
	require.NoError(t, err)
	require.Equal(t, TaskStatusDraft, reloaded.Status)
	cfg, err := parseTaskSchedule(reloaded.Definition)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.Equal(t, "*/5 * * * *", cfg.CronExpr)
	require.Equal(t, "Asia/Shanghai", cfg.Timezone)
}

func TestTaskBundleReconcilesLocalSecrets(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	target := &clusterapp.Cluster{Name: "sec-cluster", Version: "2.3.13", Environment: "test"}
	require.NoError(t, db.Create(target).Error)

	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	folder := &Task{Name: "secrets", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(folder).Error)
	source := &Task{
		ParentID:      &folder.ID,
		Name:          "job",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     target.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `env { parallelism = 1 }`,
		Definition: JSONMap{
			"custom_variables": JSONMap{
				"API_TOKEN":   "source-token",
				"DB_PASSWORD": "source-pass",
				"PLAIN":       "hello",
			},
			"custom_variable_types": JSONMap{
				"API_TOKEN": "secret",
				"PLAIN":     "string",
			},
		},
	}
	require.NoError(t, db.Create(source).Error)

	bundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{source.ID}})
	require.NoError(t, err)
	require.Equal(t, maskedSecretValue, extractDefinitionVariables(bundle.Entries[1].Definition, "custom_variables")["API_TOKEN"])
	require.Equal(t, maskedSecretValue, extractDefinitionVariables(bundle.Entries[1].Definition, "custom_variables")["DB_PASSWORD"])

	createFolder := &Task{Name: "dst_create", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(createFolder).Error)
	createReq := BundleImport{Bundle: bundle, ClusterID: target.ID, ParentID: createFolder.ID, Conflict: "skip"}
	createPlan, err := s.ImportBundle(ctx, actor, createReq, false)
	require.NoError(t, err)
	require.Equal(t, []string{"API_TOKEN", "DB_PASSWORD"}, createPlan.MissingLocalSecrets)
	createReq.Preflight = createPlan.Preflight
	createReq.Confirm = true
	_, err = s.ImportBundle(ctx, actor, createReq, true)
	require.NoError(t, err)
	var createParent, created Task
	require.NoError(t, db.Where("parent_id = ?", createFolder.ID).First(&createParent).Error)
	require.NoError(t, db.Where("parent_id = ? AND name = ?", createParent.ID, "job").First(&created).Error)
	createdVars := created.Definition["custom_variables"].(map[string]any)
	require.Equal(t, "", createdVars["API_TOKEN"])
	require.Equal(t, "", createdVars["DB_PASSWORD"])
	require.Equal(t, "hello", createdVars["PLAIN"])

	require.NoError(t, db.Model(source).Update("definition", JSONMap{
		"custom_variables": JSONMap{
			"API_TOKEN":   "target-real-token",
			"DB_PASSWORD": "target-real-pass",
			"PLAIN":       "old",
		},
		"custom_variable_types": JSONMap{
			"API_TOKEN": "secret",
			"PLAIN":     "string",
		},
	}).Error)
	owReq := BundleImport{Bundle: bundle, ClusterID: target.ID, Conflict: "overwrite"}
	owPlan, err := s.ImportBundle(ctx, actor, owReq, false)
	require.NoError(t, err)
	require.Empty(t, owPlan.MissingLocalSecrets)
	owReq.Preflight = owPlan.Preflight
	owReq.Confirm = true
	_, err = s.ImportBundle(ctx, actor, owReq, true)
	require.NoError(t, err)
	reloaded, err := s.repo.GetTaskByID(ctx, source.ID)
	require.NoError(t, err)
	reloadedVars := reloaded.Definition["custom_variables"].(map[string]any)
	require.Equal(t, "target-real-token", reloadedVars["API_TOKEN"])
	require.Equal(t, "target-real-pass", reloadedVars["DB_PASSWORD"])
	require.Equal(t, "hello", reloadedVars["PLAIN"])

	require.NoError(t, db.Model(source).Update("definition", JSONMap{
		"custom_variables": JSONMap{
			"API_TOKEN": "",
			"PLAIN":     "old",
		},
		"custom_variable_types": JSONMap{
			"API_TOKEN": "secret",
			"PLAIN":     "string",
		},
	}).Error)
	owMissingReq := BundleImport{Bundle: bundle, ClusterID: target.ID, Conflict: "overwrite"}
	owMissingPlan, err := s.ImportBundle(ctx, actor, owMissingReq, false)
	require.NoError(t, err)
	require.Equal(t, []string{"API_TOKEN", "DB_PASSWORD"}, owMissingPlan.MissingLocalSecrets)
	owMissingReq.Preflight = owMissingPlan.Preflight
	owMissingReq.Confirm = true
	_, err = s.ImportBundle(ctx, actor, owMissingReq, true)
	require.NoError(t, err)
	reloadedMissing, err := s.repo.GetTaskByID(ctx, source.ID)
	require.NoError(t, err)
	reloadedMissingVars := reloadedMissing.Definition["custom_variables"].(map[string]any)
	require.Equal(t, "", reloadedMissingVars["API_TOKEN"])
	require.Equal(t, "", reloadedMissingVars["DB_PASSWORD"])
	require.Equal(t, "hello", reloadedMissingVars["PLAIN"])
}

func TestTaskBundleExport1BVariableValuesAndZeroSecretInvariants(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}, &audit.AuditLog{}))
	auditRepo := audit.NewRepository(db)
	handler := NewHandler(s)
	handler.auditRepo = auditRepo

	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	_, err := s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_HOST", Value: "dev.db.local", Env: "dev", ValueType: "string", Description: "db host"}, 1)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_HOST", Value: "test.db.local", Env: "test", ValueType: "string"}, 1)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_HOST", Value: "prod.db.local", Env: "prod", ValueType: "string"}, 1)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_PASS", Value: "TopSecretPass99!", Env: "prod", ValueType: "secret"}, 1)
	require.NoError(t, err)
	require.NoError(t, db.Create(&GlobalVariable{Key: "AMBIG", Env: "", Value: "legacy-a", ValueType: GlobalVariableTypeString, CreatedBy: 1}).Error)
	require.NoError(t, db.Create(&GlobalVariable{Key: "AMBIG", Env: "dev", Value: "dev-a", ValueType: GlobalVariableTypeString, CreatedBy: 1}).Error)

	folder := &Task{Name: "orders", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(folder).Error)
	hardcodedTask := &Task{
		ParentID:      &folder.ID,
		Name:          "legacy_jdbc",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `host = "{{DB_HOST}}", pass = "{{DB_PASS}}", ambig = "{{AMBIG}}", password = "hardcoded-pwd"`,
	}
	require.NoError(t, db.Create(hardcodedTask).Error)
	k8sTask := &Task{
		ParentID:      &folder.ID,
		Name:          "k8s_job",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `host = "{{DB_HOST}}"`,
		Definition: JSONMap{
			"k8s_application": JSONMap{
				"env": []any{
					JSONMap{"name": "API_SECRET", "value": "raw-k8s-secret"},
					JSONMap{"name": "APP_MODE", "value": "batch"},
				},
			},
		},
	}
	require.NoError(t, db.Create(k8sTask).Error)
	localSecretOnlyTask := &Task{
		ParentID:      &folder.ID,
		Name:          "local_only",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `token = "{{LOCAL_TOKEN}}"`,
		Definition: JSONMap{
			"custom_variables":      JSONMap{"LOCAL_TOKEN": "private-local-secret"},
			"custom_variable_types": JSONMap{"LOCAL_TOKEN": "secret"},
		},
	}
	require.NoError(t, db.Create(localSecretOnlyTask).Error)

	defaultBundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{folder.ID}})
	require.NoError(t, err)
	require.True(t, defaultBundle.ValuesOmitted)
	require.Equal(t, []string{"orders/k8s_job", "orders/legacy_jdbc"}, defaultBundle.RedactedContentTasks)
	for _, v := range defaultBundle.Variables {
		require.Empty(t, v.Values)
	}

	withValuesBundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{folder.ID}, IncludeVariableValues: true})
	require.NoError(t, err)
	require.False(t, withValuesBundle.ValuesOmitted)
	require.Equal(t, []string{"orders/k8s_job", "orders/legacy_jdbc"}, withValuesBundle.RedactedContentTasks)
	varMap := map[string]BundleVariable{}
	for _, v := range withValuesBundle.Variables {
		varMap[v.Key] = v
	}
	require.Equal(t, map[string]string{
		"dev":  "dev.db.local",
		"test": "test.db.local",
		"prod": "prod.db.local",
	}, varMap["DB_HOST"].Values)
	require.Empty(t, varMap["DB_PASS"].Values)
	require.Empty(t, varMap["AMBIG"].Values)

	raw, err := json.Marshal(withValuesBundle)
	require.NoError(t, err)
	for _, forbidden := range []string{"TopSecretPass99!", "private-local-secret", "hardcoded-pwd", "raw-k8s-secret", "enc:v1:"} {
		require.NotContains(t, string(raw), forbidden)
	}

	router := newBundleTestRouter(handler, 1, true)
	w := doJSONRequest(router, http.MethodPost, "/bundles/export", `{"all":true,"include_variable_values":true}`, "export", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	logs, total, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{ResourceType: "sync_task_bundle", Action: "export", IncludeAll: true})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, true, logs[0].Details["include_variable_values"])
	require.EqualValues(t, 2, logs[0].Details["redacted_content_task_count"])
	auditRaw, _ := json.Marshal(logs[0].Details)
	require.NotContains(t, string(auditRaw), "prod.db.local")
	require.NotContains(t, string(auditRaw), "TopSecretPass99!")

	badOmitted := *withValuesBundle
	badOmitted.ValuesOmitted = true
	require.ErrorIs(t, badOmitted.validate(), errInvalidBundle)

	badSecret := *withValuesBundle
	badSecret.Variables = append([]BundleVariable(nil), withValuesBundle.Variables...)
	for i := range badSecret.Variables {
		if badSecret.Variables[i].Key == "DB_PASS" {
			badSecret.Variables[i].Values = map[string]string{"prod": "leak"}
		}
	}
	require.ErrorIs(t, badSecret.validate(), errInvalidBundle)

	badEnv := *withValuesBundle
	badEnv.Variables = append([]BundleVariable(nil), withValuesBundle.Variables...)
	for i := range badEnv.Variables {
		if badEnv.Variables[i].Key == "DB_HOST" {
			badEnv.Variables[i].Values = map[string]string{"staging": "bad"}
		}
	}
	require.ErrorIs(t, badEnv.validate(), errInvalidBundle)

	badCipher := *withValuesBundle
	badCipher.Variables = append([]BundleVariable(nil), withValuesBundle.Variables...)
	for i := range badCipher.Variables {
		if badCipher.Variables[i].Key == "DB_HOST" {
			badCipher.Variables[i].Values = map[string]string{"dev": "enc:v1:abc123"}
		}
	}
	require.ErrorIs(t, badCipher.validate(), errInvalidBundle)
}

func TestTaskBundleImportUnboundClusterAndProdOverwritePreservation(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	db := s.repo.db
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}

	srcFolder := &Task{Name: "etl", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(srcFolder).Error)
	srcTask := &Task{
		ParentID:      &srcFolder.ID,
		Name:          "orders",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `host = "{{DB_HOST}}", pass = "{{DB_PASS}}"`,
		Definition: JSONMap{
			"k8s_application": JSONMap{"namespace": "data-prod", "image": "seatunnel:2.3.13"},
		},
	}
	require.NoError(t, db.Create(srcTask).Error)
	_, err := s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_HOST", Value: "dev.host", Env: "dev", ValueType: "string"}, 1)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_HOST", Value: "prod.host", Env: "prod", ValueType: "string"}, 1)
	require.NoError(t, err)

	bundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{srcFolder.ID}, IncludeVariableValues: true})
	require.NoError(t, err)

	dest := newTestSyncService(t)
	require.NoError(t, dest.repo.db.AutoMigrate(&clusterapp.Cluster{}))
	_, err = dest.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "DB_HOST", Value: "existing-dev", Env: "dev", ValueType: "string"}, 1)
	require.NoError(t, err)

	req := BundleImport{Bundle: bundle, ClusterID: 0, Conflict: "skip"}
	plan, err := dest.ImportBundle(ctx, actor, req, false)
	require.NoError(t, err)
	require.Equal(t, "", plan.Environment)
	require.Equal(t, "", plan.TargetEnvironment)
	require.Empty(t, plan.UnsetEnvironment)
	require.Empty(t, plan.DroppedK8sOverrides)
	require.False(t, plan.ProdOverwriteWarning)
	require.Len(t, plan.SharedVariableReadiness, 2)
	require.Equal(t, SharedVariableReadiness{
		Key:           "DB_HOST",
		Type:          "string",
		AvailableEnvs: []string{"dev"},
		BundledEnvs:   []string{"dev", "prod"},
		MissingEnvs:   []string{"test", "prod"},
	}, plan.SharedVariableReadiness[0])
	require.Equal(t, SharedVariableReadiness{
		Key:           "DB_PASS",
		Type:          "string",
		AvailableEnvs: []string{},
		BundledEnvs:   []string{},
		MissingEnvs:   []string{"dev", "test", "prod"},
	}, plan.SharedVariableReadiness[1])

	req.Preflight = plan.Preflight
	req.Confirm = true
	done, err := dest.ImportBundle(ctx, actor, req, true)
	require.NoError(t, err)
	require.Equal(t, 1, done.Created)

	var imported Task
	require.NoError(t, dest.repo.db.Where("node_type = ? AND name = ?", TaskNodeTypeFile, "orders").First(&imported).Error)
	require.EqualValues(t, 0, imported.ClusterID)
	require.Equal(t, "", imported.EngineVersion)
	require.NotEmpty(t, imported.Definition["k8s_application"])

	prodCluster := &clusterapp.Cluster{Name: "prod-k8s", Version: "2.3.13", Environment: "prod"}
	require.NoError(t, dest.repo.db.Create(prodCluster).Error)
	require.NoError(t, dest.repo.db.Model(&imported).Updates(map[string]any{
		"cluster_id":     prodCluster.ID,
		"engine_version": "2.3.13",
	}).Error)

	owReq := BundleImport{Bundle: bundle, ClusterID: 0, Conflict: "overwrite"}
	owPlan, err := dest.ImportBundle(ctx, actor, owReq, false)
	require.NoError(t, err)
	require.True(t, owPlan.ProdOverwriteWarning)
	require.Equal(t, 1, owPlan.Overwritten)
	owReq.Preflight = owPlan.Preflight
	owReq.Confirm = true
	_, err = dest.ImportBundle(ctx, actor, owReq, true)
	require.NoError(t, err)

	reloaded, err := dest.repo.GetTaskByID(ctx, imported.ID)
	require.NoError(t, err)
	require.Equal(t, prodCluster.ID, reloaded.ClusterID)
	require.Equal(t, "2.3.13", reloaded.EngineVersion)
	require.NotEmpty(t, reloaded.Definition["k8s_application"])
}

func TestTaskBundleImport1BNonSecretVariables(t *testing.T) {
	ctx := context.Background()
	src := newTestSyncService(t)
	require.NoError(t, src.repo.db.AutoMigrate(&clusterapp.Cluster{}))
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	member := executionapp.Actor{UserID: 2, IsAdmin: false}

	for _, item := range []CreateGlobalVariableRequest{
		{Key: "V_NEW", Value: "dev-new", Env: "dev", ValueType: "string"},
		{Key: "V_NEW", Value: "test-new", Env: "test", ValueType: "string"},
		{Key: "V_NEW", Value: "prod-new", Env: "prod", ValueType: "string"},
		{Key: "V_EXIST", Value: "bundle-exist", Env: "test", ValueType: "string"},
		{Key: "V_CONFLICT", Value: "bundle-str", Env: "test", ValueType: "string"},
		{Key: "V_AMBIG", Value: "bundle-ambig", Env: "test", ValueType: "string"},
	} {
		_, err := src.CreateGlobalVariable(ctx, &item, 1)
		require.NoError(t, err)
	}
	folder := &Task{Name: "vars", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, src.repo.db.Create(folder).Error)
	task := &Task{
		ParentID:      &folder.ID,
		Name:          "job",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `a="{{V_NEW}}" b="{{V_EXIST}}" c="{{V_CONFLICT}}" d="{{V_AMBIG}}"`,
	}
	require.NoError(t, src.repo.db.Create(task).Error)
	bundle, err := src.ExportBundle(ctx, admin, BundleSelection{IDs: []uint{folder.ID}, IncludeVariableValues: true})
	require.NoError(t, err)

	dest := newTestSyncService(t)
	require.NoError(t, dest.repo.db.AutoMigrate(&clusterapp.Cluster{}))
	testCluster := &clusterapp.Cluster{Name: "qa", Version: "2.3.13", Environment: "test"}
	require.NoError(t, dest.repo.db.Create(testCluster).Error)
	_, err = dest.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "V_EXIST", Value: "keep-existing", Env: "test", ValueType: "string"}, 1)
	require.NoError(t, err)
	_, err = dest.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "V_CONFLICT", Value: "secret-val", Env: "test", ValueType: "secret"}, 1)
	require.NoError(t, err)
	require.NoError(t, dest.repo.db.Create(&GlobalVariable{Key: "V_AMBIG", Env: "", Value: "legacy", ValueType: GlobalVariableTypeString, CreatedBy: 1}).Error)
	require.NoError(t, dest.repo.db.Create(&GlobalVariable{Key: "V_AMBIG", Env: "dev", Value: "dev", ValueType: GlobalVariableTypeString, CreatedBy: 1}).Error)

	req := BundleImport{Bundle: bundle, ClusterID: testCluster.ID, Conflict: "skip", ImportVariableValues: true}
	plan, err := dest.ImportBundle(ctx, admin, req, false)
	require.NoError(t, err)
	require.Equal(t, []BundleVariableAction{{Key: "V_NEW", Env: "test"}}, plan.PlannedVariables)
	require.NotContains(t, plan.Missing, "V_NEW")
	require.Equal(t, []BundleVariableAction{
		{Key: "V_AMBIG", Env: "test", Reason: "ambiguous"},
		{Key: "V_CONFLICT", Env: "test", Reason: "type_conflict"},
		{Key: "V_EXIST", Env: "test", Reason: "already_exists"},
	}, plan.SkippedVariables)

	req.Preflight = plan.Preflight
	req.Confirm = true
	done, err := dest.ImportBundle(ctx, admin, req, true)
	require.NoError(t, err)
	require.Equal(t, []BundleVariableAction{{Key: "V_NEW", Env: "test"}}, done.CreatedVariables)
	createdVar, err := dest.repo.GetGlobalVariableByKey(ctx, "V_NEW", "test")
	require.NoError(t, err)
	require.Equal(t, "test-new", createdVar.Value)
	keptVar, err := dest.repo.GetGlobalVariableByKey(ctx, "V_EXIST", "test")
	require.NoError(t, err)
	require.Equal(t, "keep-existing", keptVar.Value)

	destMember := newTestSyncService(t)
	require.NoError(t, destMember.repo.db.AutoMigrate(&clusterapp.Cluster{}))
	unboundReq := BundleImport{Bundle: bundle, ClusterID: 0, Conflict: "skip", ImportVariableValues: true}
	memberPlan, err := destMember.ImportBundle(ctx, member, unboundReq, false)
	require.NoError(t, err)
	require.False(t, memberPlan.CanFillProdSecrets)
	require.Contains(t, memberPlan.PlannedVariables, BundleVariableAction{Key: "V_NEW", Env: "dev"})
	require.Contains(t, memberPlan.PlannedVariables, BundleVariableAction{Key: "V_NEW", Env: "test"})
	require.Contains(t, memberPlan.SkippedVariables, BundleVariableAction{Key: "V_NEW", Env: "prod", Reason: "prod_admin_only"})
	unboundReq.Preflight = memberPlan.Preflight
	unboundReq.Confirm = true
	memberDone, err := destMember.ImportBundle(ctx, member, unboundReq, true)
	require.NoError(t, err)
	require.Equal(t, 1, memberDone.Created)
	_, err = destMember.repo.GetGlobalVariableByKey(ctx, "V_NEW", "dev")
	require.NoError(t, err)
	_, err = destMember.repo.GetGlobalVariableByKey(ctx, "V_NEW", "prod")
	require.Error(t, err)

	_, err = src.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "V_DSN", Value: "jdbc:mysql://u:secret123@host/db", Env: "test", ValueType: "string"}, 1)
	require.NoError(t, err)
	dsnTask := &Task{
		ParentID:      &folder.ID,
		Name:          "dsn_job",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `dsn="{{V_DSN}}"`,
	}
	require.NoError(t, src.repo.db.Create(dsnTask).Error)
	dsnBundle, err := src.ExportBundle(ctx, admin, BundleSelection{IDs: []uint{dsnTask.ID}, IncludeVariableValues: true})
	require.NoError(t, err)
	require.Len(t, dsnBundle.Variables, 1)
	require.Empty(t, dsnBundle.Variables[0].Values)

	dsnBundle.Variables[0].Values = map[string]string{"test": "jdbc:mysql://u:******@host/db"}
	redactedReq := BundleImport{Bundle: dsnBundle, ClusterID: testCluster.ID, Conflict: "rename", ImportVariableValues: true}
	redactedPlan, err := dest.ImportBundle(ctx, admin, redactedReq, false)
	require.NoError(t, err)
	require.Empty(t, redactedPlan.PlannedVariables)
	require.Equal(t, []BundleVariableAction{{Key: "V_DSN", Env: "test", Reason: "redacted"}}, redactedPlan.SkippedVariables)
	require.Contains(t, redactedPlan.Missing, "V_DSN")
	redactedReq.Preflight = redactedPlan.Preflight
	redactedReq.Confirm = true
	_, err = dest.ImportBundle(ctx, admin, redactedReq, true)
	require.NoError(t, err)
	_, err = dest.repo.GetGlobalVariableByKey(ctx, "V_DSN", "test")
	require.Error(t, err)
}

func TestTaskBundleImport2AInPlaceSecretsAndQ3Scan(t *testing.T) {
	ctx := context.Background()
	src := newTestSyncService(t)
	require.NoError(t, src.repo.db.AutoMigrate(&clusterapp.Cluster{}))
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	member := executionapp.Actor{UserID: 2, IsAdmin: false}

	_, err := src.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "SHARED_SEC", Value: "orig-shared", Env: "dev", ValueType: "secret"}, 1)
	require.NoError(t, err)
	_, err = src.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "SHARED_SEC_OPT", Value: "orig-opt", Env: "dev", ValueType: "secret"}, 1)
	require.NoError(t, err)

	folder := &Task{Name: "pay", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, src.repo.db.Create(folder).Error)
	task := &Task{
		ParentID:      &folder.ID,
		Name:          "settle",
		NodeType:      TaskNodeTypeFile,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       `shared="{{SHARED_SEC}}" opt="{{SHARED_SEC_OPT}}" local="{{LOCAL_TOKEN}}" password="hardcoded-leak"`,
		Definition: JSONMap{
			"custom_variables":      JSONMap{"LOCAL_TOKEN": "orig-local", "LOCAL_OPT_SECRET": "orig-local-2"},
			"custom_variable_types": JSONMap{"LOCAL_TOKEN": "secret", "LOCAL_OPT_SECRET": "secret"},
		},
	}
	require.NoError(t, src.repo.db.Create(task).Error)
	bundle, err := src.ExportBundle(ctx, admin, BundleSelection{IDs: []uint{folder.ID}})
	require.NoError(t, err)
	require.Equal(t, []string{"pay/settle"}, bundle.RedactedContentTasks)

	dest := newTestSyncService(t)
	require.NoError(t, dest.repo.db.AutoMigrate(&clusterapp.Cluster{}, &audit.AuditLog{}))
	auditRepo := audit.NewRepository(dest.repo.db)
	handler := NewHandler(dest)
	handler.auditRepo = auditRepo
	prodCluster := &clusterapp.Cluster{Name: "prod-a", Version: "2.3.13", Environment: "prod"}
	require.NoError(t, dest.repo.db.Create(prodCluster).Error)
	dest.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{prodCluster.ID: prodCluster}})

	memberPlan, err := dest.ImportBundle(ctx, member, BundleImport{Bundle: bundle, ClusterID: prodCluster.ID, Conflict: "skip"}, false)
	require.NoError(t, err)
	require.False(t, memberPlan.CanFillProdSecrets)
	require.Equal(t, []string{"pay/settle"}, memberPlan.RedactedContentTasks)
	require.Equal(t, []BundleLocalSecretItem{
		{TaskPath: "pay/settle", Key: "LOCAL_OPT_SECRET"},
		{TaskPath: "pay/settle", Key: "LOCAL_TOKEN"},
	}, memberPlan.MissingLocalSecretItems)

	_, err = dest.ImportBundle(ctx, member, BundleImport{
		Bundle:       bundle,
		ClusterID:    prodCluster.ID,
		Conflict:     "skip",
		Preflight:    memberPlan.Preflight,
		Confirm:      true,
		SecretValues: map[string]string{"SHARED_SEC": "forbidden-prod-secret"},
	}, true)
	require.ErrorIs(t, err, ErrTaskPermissionDenied)

	unboundPlan, err := dest.ImportBundle(ctx, admin, BundleImport{Bundle: bundle, ClusterID: 0, Conflict: "skip"}, false)
	require.NoError(t, err)
	_, err = dest.ImportBundle(ctx, admin, BundleImport{
		Bundle:       bundle,
		ClusterID:    0,
		Conflict:     "skip",
		Preflight:    unboundPlan.Preflight,
		Confirm:      true,
		SecretValues: map[string]string{"SHARED_SEC": "unbound-rejected"},
	}, true)
	require.ErrorIs(t, err, errInvalidBundle)

	adminReq := BundleImport{Bundle: bundle, ClusterID: prodCluster.ID, Conflict: "skip"}
	adminPlan, err := dest.ImportBundle(ctx, admin, adminReq, false)
	require.NoError(t, err)
	require.True(t, adminPlan.CanFillProdSecrets)

	_, err = dest.ImportBundle(ctx, admin, BundleImport{
		Bundle:            bundle,
		ClusterID:         prodCluster.ID,
		Conflict:          "skip",
		Preflight:         adminPlan.Preflight,
		Confirm:           true,
		SecretValues:      map[string]string{"SHARED_SEC": "ShouldRollback!1"},
		LocalSecretValues: map[string]map[string]string{"pay/settle": {"LOCAL_TOKEN": maskedSecretValue}},
	}, true)
	require.ErrorIs(t, err, errInvalidBundle)
	_, err = dest.repo.GetGlobalVariableByKey(ctx, "SHARED_SEC", "prod")
	require.Error(t, err)

	router := newBundleTestRouter(handler, 1, true)
	execPayload, err := json.Marshal(BundleImport{
		Bundle:            bundle,
		ClusterID:         prodCluster.ID,
		Conflict:          "skip",
		Preflight:         adminPlan.Preflight,
		Confirm:           true,
		SecretValues:      map[string]string{"SHARED_SEC": "ProdSharedSecret!88"},
		LocalSecretValues: map[string]map[string]string{"pay/settle": {"LOCAL_TOKEN": "ProdLocalSecret!99"}},
	})
	require.NoError(t, err)
	w := doJSONRequest(router, http.MethodPost, "/bundles/import", string(execPayload), "import", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "ProdSharedSecret!88")
	require.NotContains(t, w.Body.String(), "ProdLocalSecret!99")

	var resp struct {
		Data BundleSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, []string{"SHARED_SEC"}, resp.Data.FilledSharedSecrets)
	require.Equal(t, []string{"SHARED_SEC_OPT"}, resp.Data.MissingSecrets)
	require.Equal(t, []BundleLocalSecretItem{{TaskPath: "pay/settle", Key: "LOCAL_TOKEN"}}, resp.Data.FilledLocalSecrets)
	require.Equal(t, []BundleLocalSecretItem{{TaskPath: "pay/settle", Key: "LOCAL_OPT_SECRET"}}, resp.Data.MissingLocalSecretItems)
	require.Equal(t, []string{"LOCAL_OPT_SECRET"}, resp.Data.MissingLocalSecrets)

	storedShared, err := dest.repo.GetGlobalVariableByKey(ctx, "SHARED_SEC", "prod")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(storedShared.Value, "enc:v1:"))
	require.NotContains(t, storedShared.Value, "ProdSharedSecret!88")

	var imported Task
	require.NoError(t, dest.repo.db.Where("node_type = ? AND name = ?", TaskNodeTypeFile, "settle").First(&imported).Error)
	require.Equal(t, "ProdLocalSecret!99", extractDefinitionVariables(imported.Definition, "custom_variables")["LOCAL_TOKEN"])
	require.Equal(t, "", extractDefinitionVariables(imported.Definition, "custom_variables")["LOCAL_OPT_SECRET"])
	sanitized := sanitizeTaskForResponse(&imported)
	require.Equal(t, maskedSecretValue, extractDefinitionVariables(sanitized.Definition, "custom_variables")["LOCAL_TOKEN"])

	resolved, err := dest.resolveTaskContent(ctx, &Task{
		ClusterID:  prodCluster.ID,
		Content:    `s={{SHARED_SEC}} l={{LOCAL_TOKEN}}`,
		Definition: imported.Definition,
	}, nil)
	require.NoError(t, err)
	require.Equal(t, "s=ProdSharedSecret!88 l=ProdLocalSecret!99", resolved)

	logs, total, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{ResourceType: "sync_task_bundle", Action: "import", IncludeAll: true})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.EqualValues(t, 1, logs[0].Details["filled_shared_secret_count"])
	require.EqualValues(t, 1, logs[0].Details["filled_local_secret_count"])
	auditRaw, _ := json.Marshal(logs[0].Details)
	require.NotContains(t, string(auditRaw), "ProdSharedSecret!88")
	require.NotContains(t, string(auditRaw), "ProdLocalSecret!99")

	owPlan, err := dest.ImportBundle(ctx, admin, BundleImport{Bundle: bundle, ClusterID: prodCluster.ID, Conflict: "overwrite"}, false)
	require.NoError(t, err)
	require.NotContains(t, owPlan.MissingSecrets, "SHARED_SEC")
	_, err = dest.ImportBundle(ctx, admin, BundleImport{
		Bundle:       bundle,
		ClusterID:    prodCluster.ID,
		Conflict:     "overwrite",
		Preflight:    owPlan.Preflight,
		Confirm:      true,
		SecretValues: map[string]string{"SHARED_SEC": "try-overwrite-existing"},
	}, true)
	require.ErrorIs(t, err, errInvalidBundle)
	_, err = dest.ImportBundle(ctx, admin, BundleImport{
		Bundle:            bundle,
		ClusterID:         prodCluster.ID,
		Conflict:          "overwrite",
		Preflight:         owPlan.Preflight,
		Confirm:           true,
		LocalSecretValues: map[string]map[string]string{"pay/settle": {"LOCAL_TOKEN": "try-overwrite-preserved"}},
	}, true)
	require.ErrorIs(t, err, errInvalidBundle)
}

func TestTaskBundleExportsAndImportsBuiltinScheduleDisabledByDefault(t *testing.T) {
	ctx := context.Background()
	src := newTestSyncService(t)
	dest := newTestSyncService(t)
	require.NoError(t, src.repo.db.AutoMigrate(&clusterapp.Cluster{}))
	require.NoError(t, dest.repo.db.AutoMigrate(&clusterapp.Cluster{}))

	testCluster := &clusterapp.Cluster{Name: "test-c", Version: "2.3.13", Environment: "test"}
	prodCluster := &clusterapp.Cluster{Name: "prod-c", Version: "2.3.13", Environment: "prod"}
	require.NoError(t, src.repo.db.Create(testCluster).Error)
	require.NoError(t, dest.repo.db.Create(prodCluster).Error)

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	srcFolder := &Task{Name: "ods", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, src.repo.db.Create(srcFolder).Error)
	srcNew := &Task{
		ParentID:      &srcFolder.ID,
		Name:          "orders_daily",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     testCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
		Definition: JSONMap{
			"schedule": JSONMap{
				"enabled":   true,
				"cron_expr": "0 2 * * *",
				"timezone":  "Asia/Shanghai",
			},
		},
	}
	srcOverwrite := &Task{
		ParentID:      &srcFolder.ID,
		Name:          "refunds_daily",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     testCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 4 }",
		Definition: JSONMap{
			"schedule": JSONMap{
				"enabled":   true,
				"cron_expr": "*/5 * * * *",
				"timezone":  "UTC",
			},
		},
	}
	require.NoError(t, src.repo.db.Create(srcNew).Error)
	require.NoError(t, src.repo.db.Create(srcOverwrite).Error)

	bundle, err := src.ExportBundle(ctx, admin, BundleSelection{IDs: []uint{srcFolder.ID}})
	require.NoError(t, err)

	rawJSON, err := json.Marshal(bundle)
	require.NoError(t, err)
	require.NotContains(t, string(rawJSON), `"enabled":true`)

	var exportedByName = map[string]BundleEntry{}
	for _, entry := range bundle.Entries {
		exportedByName[entry.Name] = entry
	}
	require.NotNil(t, exportedByName["orders_daily"].Schedule)
	require.Equal(t, "0 2 * * *", exportedByName["orders_daily"].Schedule.CronExpr)
	require.Equal(t, "Asia/Shanghai", exportedByName["orders_daily"].Schedule.Timezone)
	require.NotNil(t, exportedByName["refunds_daily"].Schedule)
	require.Equal(t, "*/5 * * * *", exportedByName["refunds_daily"].Schedule.CronExpr)

	destFolder := &Task{Name: "ods", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, dest.repo.db.Create(destFolder).Error)
	destExisting := &Task{
		ParentID:      &destFolder.ID,
		Name:          "refunds_daily",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     prodCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 1 }",
		Definition: JSONMap{
			"schedule": JSONMap{
				"enabled":   true,
				"cron_expr": "0 3 * * *",
				"timezone":  "Asia/Shanghai",
			},
		},
	}
	require.NoError(t, dest.repo.db.Create(destExisting).Error)

	plan, err := dest.ImportBundle(ctx, admin, BundleImport{
		Bundle:    bundle,
		ClusterID: prodCluster.ID,
		Conflict:  "overwrite",
	}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"ods/orders_daily"}, plan.ImportedScheduleTasks)
	require.Equal(t, []string{"ods/refunds_daily"}, plan.PreservedScheduleTasks)

	res, err := dest.ImportBundle(ctx, admin, BundleImport{
		Bundle:    bundle,
		ClusterID: prodCluster.ID,
		Conflict:  "overwrite",
		Preflight: plan.Preflight,
		Confirm:   true,
	}, true)
	require.NoError(t, err)
	require.Equal(t, []string{"ods/orders_daily"}, res.ImportedScheduleTasks)
	require.Equal(t, []string{"ods/refunds_daily"}, res.PreservedScheduleTasks)

	allDest, err := dest.repo.ListAllTaskMetadata(ctx)
	require.NoError(t, err)
	byName := map[string]*Task{}
	for _, item := range allDest {
		byName[item.Name] = item
	}

	ordersCfg, err := parseTaskSchedule(byName["orders_daily"].Definition)
	require.NoError(t, err)
	require.False(t, ordersCfg.Enabled)
	require.Equal(t, "0 2 * * *", ordersCfg.CronExpr)
	require.Equal(t, "Asia/Shanghai", ordersCfg.Timezone)

	refundsCfg, err := parseTaskSchedule(byName["refunds_daily"].Definition)
	require.NoError(t, err)
	require.False(t, refundsCfg.Enabled)
	require.Equal(t, "0 3 * * *", refundsCfg.CronExpr)
	require.Equal(t, "Asia/Shanghai", refundsCfg.Timezone)

	invalidBundle := *bundle
	invalidBundle.Entries = append([]BundleEntry(nil), bundle.Entries...)
	for i := range invalidBundle.Entries {
		if invalidBundle.Entries[i].Name == "orders_daily" {
			invalidBundle.Entries[i].Schedule = &BundleSchedule{CronExpr: "bad cron"}
		}
	}
	_, err = dest.ImportBundle(ctx, admin, BundleImport{Bundle: &invalidBundle, Conflict: "rename"}, false)
	require.ErrorIs(t, err, errInvalidBundle)
}
