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
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/stretchr/testify/require"
)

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
