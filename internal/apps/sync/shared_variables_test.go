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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	hostapp "github.com/LeonYoah/stx/internal/apps/host"
	dbapp "github.com/LeonYoah/stx/internal/db"
)

func TestSharedVariableAtomicConversionAndSchemeA(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	devUser := executionapp.Actor{UserID: 3}
	otherDev := executionapp.Actor{UserID: 5}
	admin := executionapp.Actor{UserID: 6, IsAdmin: true}
	value := "never-expose"

	_, err := s.CreateGlobalVariableForActor(ctx, admin, &CreateGlobalVariableRequest{Key: "LIMIT", Value: value, ValueType: "secret"})
	require.ErrorIs(t, err, ErrGlobalVariableValueInvalid)

	devVar, err := s.CreateGlobalVariableForActor(ctx, devUser, &CreateGlobalVariableRequest{Key: "LIMIT", Env: "dev", Value: value, ValueType: "secret"})
	require.NoError(t, err)
	require.Equal(t, "dev", devVar.Env)
	require.Equal(t, maskedSecretValue, devVar.Value)

	_, err = s.CreateGlobalVariableForActor(ctx, otherDev, &CreateGlobalVariableRequest{Key: "LIMIT", Env: "test", Value: "no", ValueType: "string"})
	require.ErrorIs(t, err, ErrVariableMode)

	_, err = s.CreateGlobalVariableForActor(ctx, devUser, &CreateGlobalVariableRequest{Key: "LIMIT", Env: "prod", Value: value, ValueType: "secret"})
	require.ErrorIs(t, err, ErrGlobalVariablePermissionDenied)

	rows, err := s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	testVal := "test-secret"
	require.NoError(t, s.ReplaceSharedVariable(ctx, otherDev, ReplaceSharedVariableRequest{
		Key:       "LIMIT",
		ValueType: "secret",
		Revision:  rows[0].Revision,
		Values:    []SharedValue{{Env: "dev"}, {Env: "test", Value: &testVal}},
	}))

	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, otherDev, ReplaceSharedVariableRequest{
		Key:       "LIMIT",
		ValueType: "secret",
		Revision:  rows[0].Revision,
		Values:    []SharedValue{{Env: "dev"}, {Env: "test"}},
	}), ErrVariableChanged)

	rows, err = s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	prodReq := ReplaceSharedVariableRequest{
		Key:       "LIMIT",
		ValueType: "secret",
		Revision:  rows[0].Revision,
		Values:    []SharedValue{{Env: "development", Value: &value}, {Env: "test"}, {Env: "生产", Value: &value}},
	}
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, devUser, prodReq), ErrGlobalVariablePermissionDenied)

	require.NoError(t, s.ReplaceSharedVariable(ctx, admin, prodReq))

	rows, err = s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, admin, ReplaceSharedVariableRequest{
		Key:       "LIMIT",
		ValueType: "secret",
		Revision:  rows[0].Revision,
		Values:    []SharedValue{{Env: "prod"}, {Env: "dev", Value: &value}, {Env: "prd", Value: &value}},
	}), ErrVariableMode)

	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, devUser, ReplaceSharedVariableRequest{
		Key:       "LIMIT",
		ValueType: "secret",
		Revision:  rows[0].Revision,
		Convert:   true,
		Values:    []SharedValue{{Env: "dev"}},
	}), ErrGlobalVariablePermissionDenied)

	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, admin, ReplaceSharedVariableRequest{
		Key:       "LIMIT",
		ValueType: "secret",
		Revision:  rows[0].Revision,
		Convert:   true,
		Values:    []SharedValue{{Env: "", Value: &value}},
	}), ErrGlobalVariableValueInvalid)

	mask := maskedSecretValue
	empty := ""
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, admin, ReplaceSharedVariableRequest{
		Key:       "LIMIT",
		ValueType: "string",
		Revision:  rows[0].Revision,
		Convert:   false,
		Values:    []SharedValue{{Env: "dev", Value: &value}},
	}), ErrVariableMode)

	_, err = s.CreateGlobalVariableForActor(ctx, devUser, &CreateGlobalVariableRequest{Key: "MOVE_SECRET", Env: "dev", Value: "s3cr3t", ValueType: "secret"})
	require.NoError(t, err)
	moveRows, _, err := s.ListGlobalVariablesPaginated(ctx, 1, 20, "dev")
	require.NoError(t, err)
	var moveRev string
	for _, r := range moveRows {
		if r.Key == "MOVE_SECRET" {
			moveRev = r.Revision
		}
	}
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, devUser, ReplaceSharedVariableRequest{
		Key:       "MOVE_SECRET",
		ValueType: "string",
		Revision:  moveRev,
		Convert:   true,
		Values:    []SharedValue{{Env: "test", Value: &mask}},
	}), ErrGlobalVariableValueInvalid)
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, devUser, ReplaceSharedVariableRequest{
		Key:       "MOVE_SECRET",
		ValueType: "string",
		Revision:  moveRev,
		Convert:   true,
		Values:    []SharedValue{{Env: "test", Value: &empty}},
	}), ErrGlobalVariableValueInvalid)

	devRow, err := s.repo.GetGlobalVariableByKey(ctx, "LIMIT", "dev")
	require.NoError(t, err)
	_, err = s.UpdateGlobalVariableForActor(ctx, devUser, devRow.ID, &UpdateGlobalVariableRequest{Key: "LIMIT_RENAMED"})
	require.ErrorIs(t, err, ErrVariableMode)

	singleRow, err := s.CreateGlobalVariableForActor(ctx, devUser, &CreateGlobalVariableRequest{Key: "SINGLE_KEY", Env: "dev", Value: "v1"})
	require.NoError(t, err)
	renamed, err := s.UpdateGlobalVariableForActor(ctx, otherDev, singleRow.ID, &UpdateGlobalVariableRequest{Key: "SINGLE_KEY_V2", Value: "v2"})
	require.NoError(t, err)
	require.Equal(t, "SINGLE_KEY_V2", renamed.Key)

	s.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{
		1: {ID: 1, Environment: "prod"},
		2: {ID: 2, Environment: "dev"},
		3: {ID: 3, Environment: ""},
	}})
	prodResolved, err := s.resolveTaskContent(ctx, &Task{ClusterID: 1, Content: "{{LIMIT}}"}, nil)
	require.NoError(t, err)
	require.Equal(t, value, prodResolved)
	devResolved, err := s.resolveTaskContent(ctx, &Task{ClusterID: 2, Content: "{{LIMIT}}"}, nil)
	require.NoError(t, err)
	require.Equal(t, value, devResolved)

	_, err = s.resolveTaskContent(ctx, &Task{ClusterID: 3, Content: "{{LIMIT}}"}, nil)
	require.ErrorIs(t, err, ErrUndefinedTemplateVariable)
	require.ErrorContains(t, err, "LIMIT")
	require.ErrorContains(t, err, "dev")
	require.ErrorContains(t, err, "prod")
	require.Equal(t, http.StatusBadRequest, (&Handler{}).getStatusCodeForError(err))
}

func TestSharedVariableConcurrentCreates(t *testing.T) {
	s := newTestSyncService(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, valueType := range []string{"string", "secret"} {
		wg.Add(1)
		go func(vt string) {
			defer wg.Done()
			_, err := s.CreateGlobalVariable(context.Background(), &CreateGlobalVariableRequest{Key: "HOST", Env: "dev", Value: "host", ValueType: vt}, 1)
			errs <- err
		}(valueType)
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
		} else {
			require.True(t, errors.Is(err, ErrGlobalVariableKeyDuplicate) || errors.Is(err, ErrVariableMode) || errors.Is(err, ErrVariableChanged), "unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, ok)
}

type fakeSQLStateErr struct{ state string }

func (e fakeSQLStateErr) Error() string    { return "pq: serialization failure" }
func (e fakeSQLStateErr) SQLState() string { return e.state }

func TestVariableTransactionTransientRetryAndErrorMapping(t *testing.T) {
	require.True(t, isTransientVariableTxError(&mysql.MySQLError{Number: 1213, Message: "Deadlock found"}))
	require.True(t, isTransientVariableTxError(fakeSQLStateErr{state: "40001"}))
	require.True(t, isTransientVariableTxError(errors.New("SQLITE_BUSY: database is locked")))
	require.False(t, isTransientVariableTxError(ErrGlobalVariableKeyDuplicate))

	attempts := 0
	err := runWithTransientTxRetry(context.Background(), func() error {
		attempts++
		if attempts == 1 {
			return fakeSQLStateErr{state: "40001"}
		}
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, attempts)

	attempts = 0
	err = runWithTransientTxRetry(context.Background(), func() error {
		attempts++
		return &mysql.MySQLError{Number: 1213, Message: "Deadlock found"}
	})
	require.ErrorIs(t, err, ErrVariableChanged)
	require.Equal(t, maxVariableTxAttempts, attempts)
	require.Equal(t, http.StatusConflict, (&Handler{}).getStatusCodeForError(err))

	require.Equal(t, http.StatusNotFound, (&Handler{}).getStatusCodeForError(clusterapp.ErrClusterNotFound))
	require.Equal(t, http.StatusNotFound, (&Handler{}).getStatusCodeForError(gorm.ErrRecordNotFound))
}

func TestSharedVariableLegacyConflictsAndBundle(t *testing.T) {
	s := newTestSyncService(t)
	db := s.repo.db
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1}
	require.NoError(t, db.AutoMigrate(&clusterapp.Cluster{}))
	require.NoError(t, db.AutoMigrate(&hostapp.Host{}))
	host := &hostapp.Host{Name: "production-host", Environment: "prod"}
	require.NoError(t, db.Create(host).Error)
	target := &clusterapp.Cluster{K8sHostID: &host.ID, Name: "unassigned", Config: clusterapp.ClusterConfig{"env": "prod"}}
	require.NoError(t, db.Create(target).Error)
	require.NoError(t, db.Model(target).UpdateColumn("environment", "").Error)
	for k, envs := range map[string][]string{"MIXED": {"", "prod"}, "OLD": {"staging"}, "DUPE": {"production", "prd"}, "EXACT": {"prod"}, "BUSINESS": {"test"}} {
		for _, e := range envs {
			require.NoError(t, db.Create(&GlobalVariable{Key: k, Env: e, Value: "unchanged"}).Error)
		}
		_, err := s.resolveTaskContent(ctx, &Task{Content: dbapp.ScriptText("{{" + k + "}}"), ClusterID: target.ID}, nil)
		require.ErrorIs(t, err, ErrUndefinedTemplateVariable)
		require.ErrorContains(t, err, k)
	}
	rows, err := s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	for _, row := range rows {
		require.Equal(t, row.Key != "EXACT" && row.Key != "BUSINESS", row.NeedsResolution)
		if row.Key != "BUSINESS" {
			require.ErrorIs(t, s.DeleteGlobalVariableForActor(ctx, actor, row.ID), ErrGlobalVariablePermissionDenied)
		}
	}
	root := &Task{Name: "data", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, db.Create(root).Error)
	file := &Task{Name: "query", ParentID: &root.ID, NodeType: TaskNodeTypeFile, CreatedBy: 1, Content: `host="{{EXACT}}" old="{{OLD}}" business="{{BUSINESS}}"`, Definition: JSONMap{"custom_variables": JSONMap{"BUSINESS": "order", "status": "paid", "ITEM": "private-local"}, "custom_variable_types": JSONMap{"ITEM": "secret"}}}
	require.NoError(t, db.Create(file).Error)
	bundle, err := s.ExportBundle(ctx, actor, BundleSelection{IDs: []uint{file.ID}})
	require.NoError(t, err)
	require.NotNil(t, bundle.Entries[1].SourceIssues)
	require.Equal(t, maskedSecretValue, extractDefinitionVariables(bundle.Entries[1].Definition, "custom_variables")["ITEM"])
	require.Equal(t, []string{"EXACT"}, bundle.Entries[1].SourceIssues.UnsetEnvironment)
	require.Equal(t, []string{"OLD"}, bundle.Entries[1].SourceIssues.Ambiguous)
	require.Equal(t, []string{"BUSINESS"}, bundle.Entries[1].SourceIssues.LocalConflicts)
	req := BundleImport{Bundle: bundle, ClusterID: target.ID, Conflict: "rename"}
	plan, err := s.ImportBundle(ctx, actor, req, false)
	require.NoError(t, err)
	require.Equal(t, []string{"EXACT"}, plan.UnsetEnvironment)
	require.Equal(t, []string{"OLD"}, plan.Ambiguous)
	require.Equal(t, []string{"BUSINESS"}, plan.LocalConflicts)
	req.Confirm = true
	req.Preflight = plan.Preflight
	require.NoError(t, db.Model(target).Update("environment", "prod").Error)
	_, err = s.ImportBundle(ctx, actor, req, true)
	require.ErrorIs(t, err, errBundleChanged)
	plan, err = s.ImportBundle(ctx, actor, req, false)
	require.NoError(t, err)
	require.Empty(t, plan.UnsetEnvironment)
	require.Equal(t, []string{"OLD"}, plan.Missing)
	req.Preflight = plan.Preflight
	done, err := s.ImportBundle(ctx, actor, req, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, done.Created)
	var imported Task
	require.NoError(t, db.Where("name = ?", "query_1").First(&imported).Error)
	require.Equal(t, "order", extractDefinitionVariables(imported.Definition, "custom_variables")["BUSINESS"])
	require.Equal(t, "paid", extractDefinitionVariables(imported.Definition, "custom_variables")["status"])
}

func TestSharedVariableLegacyResolutionRequiresExplicitAdminChoice(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 7, IsAdmin: true}
	for _, env := range []string{"", "prd", "production", "staging"} {
		require.NoError(t, s.repo.db.Create(&GlobalVariable{Key: "LEGACY", Env: env, Value: "original-" + env}).Error)
	}
	require.NoError(t, s.repo.db.Create(&GlobalVariable{Key: "LEGACY_SOLO", Env: "", Value: "solo-val"}).Error)

	rows, err := s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 5)
	var legacyRev string
	for _, row := range rows {
		require.True(t, row.NeedsResolution)
		if row.Key == "LEGACY" {
			legacyRev = row.Revision
		}
	}
	value := "chosen"
	req := ReplaceSharedVariableRequest{Key: "LEGACY", Revision: legacyRev, ValueType: "string", Values: []SharedValue{{Env: "prod", Value: &value}}}
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, admin, req), ErrVariableMode)
	req.Convert = true
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, executionapp.Actor{UserID: 4}, req), ErrGlobalVariablePermissionDenied)
	req.Values = append(req.Values, SharedValue{Env: "staging", Value: &value})
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, admin, req), ErrGlobalVariableValueInvalid)
	req.Values = req.Values[:1]
	require.NoError(t, s.ReplaceSharedVariable(ctx, admin, req))
	resolved, _, err := s.ListGlobalVariablesPaginated(ctx, 1, 20, "prod")
	require.NoError(t, err)
	require.Len(t, resolved, 1)
	require.False(t, resolved[0].NeedsResolution)
	require.Zero(t, resolved[0].CreatedBy)
	require.Equal(t, "prod", resolved[0].Env)
	require.Equal(t, value, resolved[0].Value)
}

func TestProductionLocalConflictOnPublishedSnapshot(t *testing.T) {
	s, engine, file := newOutcomeTestService(t, nil)
	ctx := context.Background()
	require.NoError(t, s.repo.db.AutoMigrate(&hostapp.Host{}))
	host := &hostapp.Host{Name: "mixed-host", Environment: "prod"}
	require.NoError(t, s.repo.db.Create(host).Error)
	target := &clusterapp.Cluster{ID: 1, K8sHostID: &host.ID, Environment: "test"}
	s.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{1: target}})
	_, err := s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "REGION", Env: "test", Value: "qa"}, 1)
	require.NoError(t, err)
	task, err := s.repo.GetTaskByID(ctx, file.ID)
	require.NoError(t, err)
	task.ClusterID = 1
	task.Definition = JSONMap{"custom_variables": JSONMap{"REGION": "override"}}
	require.NoError(t, s.repo.UpdateTask(ctx, task))
	task, _, err = s.PublishTask(ctx, task.ID, "qa", 1)
	require.NoError(t, err)
	resolved, err := s.resolveTaskContent(ctx, &Task{ClusterID: 1, Content: "{{REGION}}"}, nil)
	require.NoError(t, err)
	require.Equal(t, "qa", resolved)
	require.NoError(t, s.repo.db.Model(host).Update("environment", "test").Error)
	target.Environment = "prod"
	_, _, err = s.PublishTask(ctx, task.ID, "prod", 1)
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	require.ErrorContains(t, err, "REGION")
	_, err = s.SubmitTaskWithOptions(ctx, task.ID, 1, &SubmitOptions{Variables: map[string]string{"REGION": "runtime-value"}})
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	require.ErrorIs(t, s.submitScheduledTask(ctx, task), ErrProductionLocalVariable)
	_, err = s.PushDolphin(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, task.ID, &DolphinPushRequest{})
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	source := &JobInstance{TaskID: task.ID, ClusterID: 1, PlatformJobID: "4201", Status: JobStatusFailed}
	require.NoError(t, s.repo.db.Create(source).Error)
	_, err = s.RecoverJob(ctx, source.ID, 1, nil)
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	_, err = s.PreviewTask(ctx, task.ID, 1, nil)
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	task.Definition["schedule"] = JSONMap{"enabled": true, "cron_expr": "0 * * * *"}
	_, err = s.UpdateTask(ctx, task.ID, &UpdateTaskRequest{ParentID: task.ParentID, Name: task.Name, ClusterID: 1, Content: string(task.Content), Definition: task.Definition})
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	require.Zero(t, engine.submitCalls)
	task.Definition = JSONMap{}
	task.Content += "\nregion=\"{{REGION}}\""
	require.NoError(t, s.repo.UpdateTask(ctx, task))
	_, _, err = s.PublishTask(ctx, task.ID, "clean", 1)
	require.NoError(t, err)
	run, err := s.SubmitTaskWithOptions(ctx, task.ID, 1, &SubmitOptions{Variables: map[string]string{"REGION": "runtime-value"}})
	require.NoError(t, err)
	require.Contains(t, string(engine.lastSubmitBody), "runtime-value")
	encoded, err := json.Marshal(run.SubmitSpec)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "runtime-value")
}

func TestPreviewTaskProductionGuards(t *testing.T) {
	s, engine, file := newOutcomeTestService(t, nil)
	ctx := context.Background()
	s.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{
		1: {ID: 1, Environment: "dev"},
		2: {ID: 2, Environment: "prod"},
	}})
	_, err := s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "TARGET_DB", Env: "prod", Value: "prod_db"}, 1)
	require.NoError(t, err)

	_, err = s.PreviewTask(ctx, file.ID, 1, &PreviewTaskRequest{
		Draft: &TaskDraftPayload{
			ClusterID: 2,
			Content:   fakeBatchHOCON,
			Definition: JSONMap{
				"preview_pipeline_text": "env { job.mode = BATCH } source {} sink { Jdbc {} }",
			},
		},
	})
	require.ErrorIs(t, err, ErrProductionPublishRequired)

	_, err = s.PreviewTask(ctx, file.ID, 1, &PreviewTaskRequest{
		Draft: &TaskDraftPayload{
			ClusterID: 2,
			Content:   fakeBatchHOCON,
			Definition: JSONMap{
				"preview_pipeline_json": map[string]any{"env": map[string]any{"job.mode": "BATCH"}},
			},
		},
	})
	require.ErrorIs(t, err, ErrProductionPublishRequired)

	_, err = s.PreviewTask(ctx, file.ID, 1, &PreviewTaskRequest{
		Draft: &TaskDraftPayload{
			ClusterID: 2,
			Content:   fakeBatchHOCON,
			Definition: JSONMap{
				"custom_variables": JSONMap{"TARGET_DB": "evil_local"},
			},
		},
	})
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	require.Zero(t, engine.submitCalls)
}

func TestPreviewSinkSaveModeAuthAndProductionGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := newTestSyncService(t)
	ctx := context.Background()
	s.SetConfigToolClient(&stubConfigToolClient{})
	s.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://proxy"})
	prodCluster := &clusterapp.Cluster{ID: 2, Environment: "prod"}
	devCluster := &clusterapp.Cluster{ID: 1, Environment: "dev"}
	s.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{
		1: devCluster,
		2: prodCluster,
	}})

	folder, err := s.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "root"}, 10)
	require.NoError(t, err)
	task, err := s.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "savemode-task",
		ClusterID:     1,
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       fakeBatchHOCON,
		Definition:    JSONMap{"access_level": string(TaskAccessLevelPublicReadOnly)},
	}, 10)
	require.NoError(t, err)

	owner := executionapp.Actor{UserID: 10}
	viewer := executionapp.Actor{UserID: 20}

	_, err = s.PreviewSinkSaveModeForActor(ctx, viewer, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 1})
	require.ErrorIs(t, err, ErrTaskReadOnly)
	_, err = s.StartTaskSinkSaveModeAnalysisForActor(ctx, viewer, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 1}, ExecutionRequest{})
	require.ErrorIs(t, err, ErrTaskReadOnly)

	h := NewHandler(s)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(auth.ContextKeyUser, &auth.User{ID: 20, Username: "viewer", IsActive: true})
		c.Next()
	})
	router.POST("/tasks/:id/preview/sink-savemode", h.PreviewSinkSaveMode)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/tasks/%d/preview/sink-savemode", task.ID), bytes.NewBufferString(`{"cluster_id":1}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusForbidden, w.Code)

	_, err = s.PreviewSinkSaveModeForActor(ctx, owner, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 2})
	require.ErrorIs(t, err, ErrProductionPublishRequired)
	_, err = s.StartTaskSinkSaveModeAnalysisForActor(ctx, owner, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 2}, ExecutionRequest{})
	require.ErrorIs(t, err, ErrProductionPublishRequired)

	task, _, err = s.PublishTask(ctx, task.ID, "dev v1", 10)
	require.NoError(t, err)
	_, err = s.PreviewSinkSaveModeForActor(ctx, owner, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 2})
	require.ErrorIs(t, err, ErrProductionPublishRequired)

	task.ClusterID = 2
	require.NoError(t, s.repo.UpdateTask(ctx, task))
	task, _, err = s.PublishTask(ctx, task.ID, "prod v2", 10)
	require.NoError(t, err)
	_, err = s.PreviewSinkSaveModeForActor(ctx, owner, task.ID, &PreviewSyncSinkSaveModeRequest{
		ClusterID: 2,
		Draft:     &TaskDraftPayload{ClusterID: 2, Content: fakeBatchHOCON},
	})
	require.ErrorIs(t, err, ErrProductionPublishRequired)

	_, err = s.PreviewSinkSaveModeForActor(ctx, owner, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 2})
	require.NoError(t, err)

	prodCluster.Environment = "test"
	task.Definition = JSONMap{"custom_variables": JSONMap{"SINK_TABLE": "local_tbl"}}
	require.NoError(t, s.repo.UpdateTask(ctx, task))
	task, _, err = s.PublishTask(ctx, task.ID, "test v3", 10)
	require.NoError(t, err)
	_, err = s.CreateGlobalVariable(ctx, &CreateGlobalVariableRequest{Key: "SINK_TABLE", Env: "prod", Value: "prod_tbl"}, 1)
	require.NoError(t, err)
	prodCluster.Environment = "prod"

	_, err = s.PreviewSinkSaveModeForActor(ctx, owner, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 2})
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	_, err = s.StartTaskSinkSaveModeAnalysisForActor(ctx, owner, task.ID, &PreviewSyncSinkSaveModeRequest{ClusterID: 2}, ExecutionRequest{})
	require.ErrorIs(t, err, ErrProductionLocalVariable)
}

func TestSharedVariableAndTaskLocalAuditLogging(t *testing.T) {
	handler, auditRepo, service, userID := newSubmitAuditFixture(t)
	ctx := context.Background()

	newRouter := func(isAdmin bool) *gin.Engine {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set(auth.ContextKeyUser, &auth.User{ID: userID, Username: "alice", IsAdmin: isAdmin, IsActive: true})
			c.Next()
		})
		r.POST("/global-variables", handler.CreateGlobalVariable)
		r.PUT("/global-variables/:id", handler.UpdateGlobalVariable)
		r.POST("/global-variables/replace", handler.ReplaceSharedVariable)
		r.DELETE("/global-variables/:id", handler.DeleteGlobalVariable)
		r.PUT("/tasks/:id", handler.UpdateTask)
		return r
	}

	adminRouter := newRouter(true)
	doReq := func(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	w := doReq(adminRouter, http.MethodPost, "/global-variables", `{"key":"AUDIT_KEY","env":"dev","value":"super-secret-dev-val","value_type":"secret"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var createdResp GlobalVariableResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &createdResp))

	w = doReq(adminRouter, http.MethodPut, fmt.Sprintf("/global-variables/%d", createdResp.Data.ID), `{"env":"prod","value":"super-secret-prod-val"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	rows, err := service.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	w = doReq(adminRouter, http.MethodPost, "/global-variables/replace", fmt.Sprintf(
		`{"key":"AUDIT_KEY","revision":%q,"value_type":"secret","convert":true,"values":[{"env":"dev","value":"super-secret-replaced"}]}`,
		rows[0].Revision,
	))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	rows, err = service.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	w = doReq(adminRouter, http.MethodDelete, fmt.Sprintf("/global-variables/%d", rows[0].ID), "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	logs, total, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{ResourceType: "sync_shared_variable", IncludeAll: true})
	require.NoError(t, err)
	require.EqualValues(t, 4, total)

	byOp := map[string]*audit.AuditLog{}
	for _, entry := range logs {
		raw := fmt.Sprint(entry.Details)
		require.NotContains(t, raw, "super-secret-dev-val")
		require.NotContains(t, raw, "super-secret-prod-val")
		require.NotContains(t, raw, "super-secret-replaced")
		op, _ := entry.Details["operation_id"].(string)
		byOp[op] = entry
	}
	require.Equal(t, "R1", byOp["sync.variable.create"].RiskLevel)
	require.Equal(t, "secret", byOp["sync.variable.create"].Details["value_type"])
	require.Equal(t, "AUDIT_KEY", byOp["sync.variable.create"].ResourceName)

	require.Equal(t, "R2", byOp["sync.variable.update"].RiskLevel)
	require.Equal(t, []any{"dev", "prod"}, byOp["sync.variable.update"].Details["environments"])

	require.Equal(t, "R2", byOp["sync.variable.replace"].RiskLevel)
	require.Equal(t, []any{"dev", "prod"}, byOp["sync.variable.replace"].Details["environments"])

	require.Equal(t, "R1", byOp["sync.variable.delete"].RiskLevel)
	require.Equal(t, "AUDIT_KEY", byOp["sync.variable.delete"].ResourceName)
	require.Equal(t, []any{"dev"}, byOp["sync.variable.delete"].Details["environments"])
	require.Equal(t, "secret", byOp["sync.variable.delete"].Details["value_type"])

	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "audit-folder"}, uint(userID))
	require.NoError(t, err)
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "audit-task",
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       fakeBatchHOCON,
	}, uint(userID))
	require.NoError(t, err)

	w = doReq(adminRouter, http.MethodPut, fmt.Sprintf("/tasks/%d", task.ID), fmt.Sprintf(
		`{"parent_id":%d,"name":"audit-task","mode":"batch","content_format":"hocon","content":%q,"definition":{"custom_variables":{"API_TOKEN":"top-secret-local","REGION":"cn-east"},"custom_variable_types":{"API_TOKEN":"secret"}}}`,
		folder.ID, fakeBatchHOCON,
	))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	w = doReq(adminRouter, http.MethodPut, fmt.Sprintf("/tasks/%d", task.ID), fmt.Sprintf(
		`{"parent_id":%d,"name":"audit-task","description":"doc edit","mode":"batch","content_format":"hocon","content":%q,"definition":{"custom_variables":{"API_TOKEN":"******","REGION":"cn-east"},"custom_variable_types":{"API_TOKEN":"secret"}}}`,
		folder.ID, fakeBatchHOCON,
	))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	taskLogs, taskTotal, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{ResourceType: "sync_task", Action: "update", IncludeAll: true})
	require.NoError(t, err)
	require.EqualValues(t, 2, taskTotal)

	var changedEntry, unchangedEntry *audit.AuditLog
	for _, entry := range taskLogs {
		raw := fmt.Sprint(entry.Details)
		require.NotContains(t, raw, "top-secret-local")
		require.NotContains(t, raw, "cn-east")
		if entry.Details["local_variables_changed"] == true {
			changedEntry = entry
		} else {
			unchangedEntry = entry
		}
	}
	require.NotNil(t, changedEntry)
	require.NotNil(t, unchangedEntry)
	require.Equal(t, []any{"API_TOKEN", "REGION"}, changedEntry.Details["local_variable_keys"])
}
