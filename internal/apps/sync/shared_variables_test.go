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
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	hostapp "github.com/LeonYoah/stx/internal/apps/host"
	dbapp "github.com/LeonYoah/stx/internal/db"
)

func TestSharedVariableAtomicConversion(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	owner := executionapp.Actor{UserID: 3}
	other := executionapp.Actor{UserID: 5}
	admin := executionapp.Actor{UserID: 6, IsAdmin: true}
	value := "never-expose"
	common, err := s.CreateGlobalVariableForActor(ctx, owner, &CreateGlobalVariableRequest{Key: "LIMIT", Value: value, ValueType: "secret"})
	require.NoError(t, err)
	_, err = s.CreateGlobalVariableForActor(ctx, owner, &CreateGlobalVariableRequest{Key: "LIMIT", Env: "test", Value: "no"})
	require.ErrorIs(t, err, ErrVariableMode)
	rows, err := s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	plain := ReplaceSharedVariableRequest{Key: "LIMIT", ValueType: "string", Revision: rows[0].Revision, Values: []SharedValue{{Value: &value}}}
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, owner, plain), ErrVariableMode)
	mask := maskedSecretValue
	plain.Convert = true
	plain.Values[0].Value = &mask
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, owner, plain), ErrGlobalVariableValueInvalid)
	request := ReplaceSharedVariableRequest{Key: "LIMIT", ValueType: "secret", Revision: rows[0].Revision, Values: []SharedValue{{Env: "development", Value: &value}, {Env: "生产", Value: &value}}}
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, other, request), ErrGlobalVariablePermissionDenied)
	require.ErrorIs(t, s.DeleteGlobalVariableForActor(ctx, other, common.ID), ErrGlobalVariablePermissionDenied)
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, owner, request), ErrVariableMode)
	request.Convert = true
	require.NoError(t, s.ReplaceSharedVariable(ctx, admin, request))
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, owner, request), ErrVariableChanged)
	rows, err = s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, r := range rows {
		require.EqualValues(t, 3, r.CreatedBy)
		require.Equal(t, maskedSecretValue, r.Value)
	}
	_, err = s.CreateGlobalVariableForActor(ctx, other, &CreateGlobalVariableRequest{Key: "LIMIT", Env: "test", Value: "no", ValueType: "secret"})
	require.ErrorIs(t, err, ErrGlobalVariablePermissionDenied)
	_, err = s.CreateGlobalVariableForActor(ctx, owner, &CreateGlobalVariableRequest{Key: "LIMIT", Value: "no", ValueType: "secret"})
	require.ErrorIs(t, err, ErrVariableMode)
	before, err := s.repo.GetGlobalVariableByKey(ctx, "LIMIT", "prod")
	require.NoError(t, err)
	request.Revision = rows[0].Revision
	request.Convert = false
	request.Values = []SharedValue{{Env: "prod"}, {Env: "dev", Value: &value}, {Env: "prd", Value: &value}}
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, owner, request), ErrVariableMode)
	request.Values = request.Values[:2]
	require.NoError(t, s.ReplaceSharedVariable(ctx, owner, request))
	after, err := s.repo.GetGlobalVariableByKey(ctx, "LIMIT", "prod")
	require.NoError(t, err)
	require.Equal(t, before.Value, after.Value)
	rows, err = s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	request.Revision = rows[0].Revision
	request.Values = []SharedValue{{Value: &value}}
	request.Convert = true
	require.NoError(t, s.ReplaceSharedVariable(ctx, owner, request))
	v, err := s.resolveTaskContent(ctx, &Task{Content: "{{LIMIT}}"}, nil)
	require.NoError(t, err)
	require.Equal(t, value, v)
}

func TestSharedVariableConcurrentModes(t *testing.T) {
	s := newTestSyncService(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, env := range []string{"", "prod"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.CreateGlobalVariable(context.Background(), &CreateGlobalVariableRequest{Key: "HOST", Env: env, Value: "host"}, 1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, ErrVariableMode)
		}
	}
	require.Equal(t, 1, ok)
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
		require.ErrorIs(t, s.DeleteGlobalVariableForActor(ctx, actor, row.ID), ErrGlobalVariablePermissionDenied)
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
	rows, err := s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 4)
	value := "chosen"
	req := ReplaceSharedVariableRequest{Key: "LEGACY", Revision: rows[0].Revision, ValueType: "string", Values: []SharedValue{{Env: "prod", Value: &value}}}
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, admin, req), ErrVariableMode)
	req.Convert = true
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, executionapp.Actor{UserID: 4}, req), ErrGlobalVariablePermissionDenied)
	req.Values = append(req.Values, SharedValue{Env: "staging", Value: &value})
	require.ErrorIs(t, s.ReplaceSharedVariable(ctx, admin, req), ErrGlobalVariableValueInvalid)
	unchanged, err := s.ListGlobalVariables(ctx)
	require.NoError(t, err)
	require.Equal(t, rows, unchanged)
	req.Values = req.Values[:1]
	require.NoError(t, s.ReplaceSharedVariable(ctx, admin, req))
	resolved, err := s.ListGlobalVariables(ctx)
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
	task.Definition["schedule"] = JSONMap{"enabled": true, "cron_expr": "0 * * * *"}
	_, err = s.UpdateTask(ctx, task.ID, &UpdateTaskRequest{ParentID: task.ParentID, Name: task.Name, ClusterID: 1, Content: string(task.Content), Definition: task.Definition})
	require.ErrorIs(t, err, ErrProductionLocalVariable)
	require.Zero(t, engine.submitCalls)
	task.Definition = JSONMap{}
	task.Content += `
region="{{REGION}}"`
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
