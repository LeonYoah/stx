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
	"testing"
	"time"

	authapp "github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/stretchr/testify/require"
)

func TestListTasksWithMetadataFiltersAndCounts(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	require.NoError(t, s.repo.db.AutoMigrate(&authapp.User{}, &clusterapp.Cluster{}, &TaskSchedulerBinding{}, &JobTable{}))
	require.NoError(t, s.repo.db.Save(&authapp.User{ID: 1, Username: "admin", Nickname: "系统管理员", IsActive: true}).Error)

	prodCluster := &clusterapp.Cluster{Name: "st-prod-hz", Version: "2.3.13", Environment: "prod"}
	testCluster := &clusterapp.Cluster{Name: "st-test-01", Version: "2.3.13", Environment: "test"}
	require.NoError(t, s.repo.db.Create(prodCluster).Error)
	require.NoError(t, s.repo.db.Create(testCluster).Error)

	root := &Task{Name: "ods", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, s.repo.db.Create(root).Error)
	sub := &Task{ParentID: &root.ID, Name: "orders", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, s.repo.db.Create(sub).Error)

	draftTask := &Task{
		ParentID:      &sub.ID,
		Name:          "orders_daily",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     testCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
		Definition:    JSONMap{"schedule": JSONMap{"enabled": false, "cron_expr": "0 2 * * *", "timezone": "Asia/Shanghai"}},
	}
	pubTask := &Task{
		ParentID:      &root.ID,
		Name:          "refunds_daily",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     prodCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
		Definition:    JSONMap{"schedule": JSONMap{"enabled": true, "cron_expr": "0 3 * * *", "timezone": "Asia/Shanghai"}},
	}
	dolphinTask := &Task{
		ParentID:      &root.ID,
		Name:          "ledger_hourly",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     prodCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
	}
	require.NoError(t, s.repo.db.Create(draftTask).Error)
	require.NoError(t, s.repo.db.Create(pubTask).Error)
	require.NoError(t, s.repo.db.Create(dolphinTask).Error)

	_, _, err := s.PublishTask(ctx, pubTask.ID, "v1", 1)
	require.NoError(t, err)
	dolphinTask, _, err = s.PublishTask(ctx, dolphinTask.ID, "v1", 1)
	require.NoError(t, err)
	dolphinTask.Content = "env { parallelism = 4 }"
	require.NoError(t, s.repo.UpdateTask(ctx, dolphinTask))

	require.NoError(t, s.repo.db.Create(&TaskSchedulerBinding{
		TaskID:       dolphinTask.ID,
		ConnectionID: 1,
		ProjectCode:  10,
		WorkflowCode: 20,
		TaskCode:     30,
		WorkflowName: "wf_finance",
	}).Error)

	now := time.Now()
	job := &JobInstance{
		TaskID:        pubTask.ID,
		ClusterID:     prodCluster.ID,
		PlatformJobID: "pj-1",
		RunType:       RunTypeSchedule,
		Status:        JobStatusSuccess,
		StartedAt:     &now,
	}
	require.NoError(t, s.repo.db.Create(job).Error)
	require.NoError(t, s.repo.db.Create(&JobTable{
		JobInstanceID: job.ID,
		TaskID:        pubTask.ID,
		ClusterID:     prodCluster.ID,
		Side:          JobTableSideSource,
		TablePath:     "shop.refund_orders",
		Name:          "refund_orders",
	}).Error)

	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	items, total, counts, err := s.ListTasksWithMetadataForActor(ctx, actor, &TaskFilter{
		NodeType:   TaskNodeTypeFile,
		Lite:       true,
		WithCounts: true,
	})
	require.NoError(t, err)
	require.Equal(t, int64(3), total)
	require.Equal(t, int64(3), counts["all"])
	require.Equal(t, int64(1), counts["draft"])
	require.Equal(t, int64(1), counts["dirty"])
	require.Equal(t, int64(1), counts["published"])

	byID := map[uint]*Task{}
	for _, item := range items {
		require.Empty(t, item.Content)
		require.Nil(t, item.Definition)
		byID[item.ID] = item
	}
	require.Equal(t, "ods/orders", byID[draftTask.ID].FolderPath)
	require.Equal(t, "系统管理员", byID[draftTask.ID].OwnerName)
	require.Equal(t, "st-test-01", byID[draftTask.ID].ClusterName)
	require.Equal(t, "test", byID[draftTask.ID].ClusterEnvironment)
	require.Equal(t, "0 2 * * *", byID[draftTask.ID].ScheduleCronExpr)
	require.False(t, byID[draftTask.ID].ScheduleEnabled)

	require.True(t, byID[dolphinTask.ID].UnpublishedChanges)
	require.True(t, byID[dolphinTask.ID].DolphinBound)
	require.Equal(t, "wf_finance", byID[dolphinTask.ID].DolphinWorkflowName)

	require.Equal(t, job.ID, byID[pubTask.ID].LastJobID)
	require.Equal(t, JobStatusSuccess, byID[pubTask.ID].LastJobStatus)

	tableFiltered, tableTotal, _, err := s.ListTasksWithMetadataForActor(ctx, actor, &TaskFilter{
		NodeType: TaskNodeTypeFile,
		Keyword:  "refund_orders",
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), tableTotal)
	require.Equal(t, pubTask.ID, tableFiltered[0].ID)

	schedFiltered, schedTotal, _, err := s.ListTasksWithMetadataForActor(ctx, actor, &TaskFilter{
		NodeType:      TaskNodeTypeFile,
		ScheduleState: "dolphin",
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), schedTotal)
	require.Equal(t, dolphinTask.ID, schedFiltered[0].ID)
}

func TestBatchTasksLifecycleAndGuards(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	require.NoError(t, s.repo.db.AutoMigrate(&clusterapp.Cluster{}, &TaskSchedulerBinding{}))

	prodCluster := &clusterapp.Cluster{Name: "st-prod-hz", Version: "2.3.13", Environment: "prod"}
	testCluster := &clusterapp.Cluster{Name: "st-test-01", Version: "2.3.13", Environment: "test"}
	require.NoError(t, s.repo.db.Create(prodCluster).Error)
	require.NoError(t, s.repo.db.Create(testCluster).Error)

	srcFolder := &Task{Name: "ods", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	dstFolder := &Task{Name: "dwd", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, s.repo.db.Create(srcFolder).Error)
	require.NoError(t, s.repo.db.Create(dstFolder).Error)

	t1 := &Task{
		ParentID:      &srcFolder.ID,
		Name:          "orders_daily",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     0,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
		Definition: JSONMap{
			"k8s_application": JSONMap{"image": "custom:latest"},
			"schedule":        JSONMap{"enabled": false, "cron_expr": "0 2 * * *", "timezone": "Asia/Shanghai"},
		},
	}
	t2 := &Task{
		ParentID:      &srcFolder.ID,
		Name:          "dolphin_job",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     prodCluster.ID,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { parallelism = 2 }",
		Definition:    JSONMap{"schedule": JSONMap{"enabled": false, "cron_expr": "0 3 * * *", "timezone": "Asia/Shanghai"}},
	}
	t3 := &Task{
		ParentID:      &srcFolder.ID,
		Name:          "running_stream",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     testCluster.ID,
		Mode:          TaskModeStreaming,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { job.mode = \"STREAMING\" }",
	}
	require.NoError(t, s.repo.db.Create(t1).Error)
	require.NoError(t, s.repo.db.Create(t2).Error)
	require.NoError(t, s.repo.db.Create(t3).Error)
	require.NoError(t, s.repo.db.Create(&TaskSchedulerBinding{
		TaskID: t2.ID, ConnectionID: 1, ProjectCode: 1, WorkflowCode: 2, TaskCode: 3, WorkflowName: "wf_1",
	}).Error)
	require.NoError(t, s.repo.db.Create(&JobInstance{
		TaskID: t3.ID, ClusterID: testCluster.ID, PlatformJobID: "pj-run", RunType: RunTypeRun, Status: JobStatusRunning,
	}).Error)

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}

	setClusterDry, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:    TaskBatchActionSetCluster,
		TaskIDs:   []uint{t1.ID, t2.ID},
		ClusterID: prodCluster.ID,
		DryRun:    true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, setClusterDry.EligibleCount)
	require.Equal(t, 1, setClusterDry.SkipReasons["same_cluster"])
	require.True(t, setClusterDry.RequiresProdConfirm)
	require.Equal(t, []uint{t1.ID}, setClusterDry.DropK8sOverrideIDs)

	_, err = s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:    TaskBatchActionSetCluster,
		TaskIDs:   []uint{t1.ID},
		ClusterID: prodCluster.ID,
	})
	require.ErrorIs(t, err, ErrProductionConfirmRequired)

	setClusterRes, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:            TaskBatchActionSetCluster,
		TaskIDs:           []uint{t1.ID},
		ClusterID:         prodCluster.ID,
		ConfirmProduction: true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, setClusterRes.SucceededCount)
	reloaded1, err := s.repo.GetTaskByID(ctx, t1.ID)
	require.NoError(t, err)
	require.Equal(t, prodCluster.ID, reloaded1.ClusterID)
	require.False(t, hasNonEmptyK8sOverrides(reloaded1.Definition))

	pubRes, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:            TaskBatchActionPublish,
		TaskIDs:           []uint{t1.ID, t2.ID, t3.ID},
		ConfirmProduction: true,
	})
	require.NoError(t, err)
	require.Equal(t, 3, pubRes.SucceededCount)

	pubAgainDry, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:  TaskBatchActionPublish,
		TaskIDs: []uint{t1.ID},
		DryRun:  true,
	})
	require.NoError(t, err)
	require.Equal(t, 0, pubAgainDry.EligibleCount)
	require.Equal(t, 1, pubAgainDry.SkipReasons["already_published"])

	enableDry, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:  TaskBatchActionEnableSchedule,
		TaskIDs: []uint{t1.ID, t2.ID, t3.ID},
		DryRun:  true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, enableDry.EligibleCount)
	require.Equal(t, 1, enableDry.SkipReasons["dolphin_bound"])
	require.Equal(t, 1, enableDry.SkipReasons["no_cron"])
	require.True(t, enableDry.RequiresProdConfirm)

	enableRes, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:            TaskBatchActionEnableSchedule,
		TaskIDs:           []uint{t1.ID, t2.ID, t3.ID},
		ConfirmProduction: true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, enableRes.SucceededCount)
	reloaded1, err = s.repo.GetTaskByID(ctx, t1.ID)
	require.NoError(t, err)
	pubSnap, err := s.taskFromCurrentPublishedVersion(ctx, reloaded1)
	require.NoError(t, err)
	pubCfg, err := parseTaskSchedule(pubSnap.Definition)
	require.NoError(t, err)
	require.True(t, pubCfg.Enabled)
	require.True(t, publishedContentMatches(reloaded1, pubSnap))

	disableRes, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:            TaskBatchActionDisableSchedule,
		TaskIDs:           []uint{t1.ID},
		ConfirmProduction: true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, disableRes.SucceededCount)
	reloaded1, err = s.repo.GetTaskByID(ctx, t1.ID)
	require.NoError(t, err)
	pubSnap, err = s.taskFromCurrentPublishedVersion(ctx, reloaded1)
	require.NoError(t, err)
	pubCfg, err = parseTaskSchedule(pubSnap.Definition)
	require.NoError(t, err)
	require.False(t, pubCfg.Enabled)

	moveRes, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:   TaskBatchActionMove,
		TaskIDs:  []uint{t1.ID},
		ParentID: dstFolder.ID,
	})
	require.NoError(t, err)
	require.Equal(t, 1, moveRes.SucceededCount)
	reloaded1, err = s.repo.GetTaskByID(ctx, t1.ID)
	require.NoError(t, err)
	require.NotNil(t, reloaded1.ParentID)
	require.Equal(t, dstFolder.ID, *reloaded1.ParentID)

	delDry, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:  TaskBatchActionDelete,
		TaskIDs: []uint{t1.ID, t2.ID, t3.ID},
		DryRun:  true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, delDry.EligibleCount)
	require.Equal(t, 1, delDry.SkipReasons["dolphin_bound"])
	require.Equal(t, 1, delDry.SkipReasons["running_job"])

	delRes, err := s.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:            TaskBatchActionDelete,
		TaskIDs:           []uint{t1.ID, t2.ID, t3.ID},
		ConfirmProduction: true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, delRes.SucceededCount)
	_, err = s.repo.GetTaskByID(ctx, t1.ID)
	require.ErrorIs(t, err, ErrTaskNotFound)
}

func TestBatchTaskStartGuardsAndExecution(t *testing.T) {
	ctx := context.Background()
	service, engine, file := newOutcomeTestService(t, nil)
	service.SetApplicationClusterProvider(&multiClusterProvider{
		clusters: map[uint]*clusterapp.Cluster{
			1: {ID: 1, Name: "st-prod-hz", Version: "2.3.13", Environment: "prod"},
			2: {ID: 2, Name: "st-test-01", Version: "2.3.13", Environment: "test"},
		},
	})

	parentID := file.ParentID
	prodClean, err := service.repo.GetTaskByID(ctx, file.ID)
	require.NoError(t, err)
	prodClean.ClusterID = 1
	prodClean.Content = "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }"
	require.NoError(t, service.repo.UpdateTask(ctx, prodClean))
	prodClean, _, err = service.PublishTask(ctx, prodClean.ID, "v1", 1)
	require.NoError(t, err)

	testDirty := &Task{
		ParentID:      parentID,
		Name:          "test_dirty",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     2,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
	}
	require.NoError(t, service.repo.db.Create(testDirty).Error)
	testDirty, _, err = service.PublishTask(ctx, testDirty.ID, "v1", 1)
	require.NoError(t, err)
	testDirty.Content = "env { job.mode = \"BATCH\"; parallelism = 2 }\nsource { FakeSource {} }\nsink { Console {} }"
	require.NoError(t, service.repo.UpdateTask(ctx, testDirty))

	prodDirty := &Task{
		ParentID:      parentID,
		Name:          "prod_dirty",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     1,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
	}
	require.NoError(t, service.repo.db.Create(prodDirty).Error)
	prodDirty, _, err = service.PublishTask(ctx, prodDirty.ID, "v1", 1)
	require.NoError(t, err)
	prodDirty.Content = "env { job.mode = \"BATCH\"; parallelism = 4 }\nsource { FakeSource {} }\nsink { Console {} }"
	require.NoError(t, service.repo.UpdateTask(ctx, prodDirty))

	draftTask := &Task{
		ParentID:      parentID,
		Name:          "draft_only",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     2,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { job.mode = \"BATCH\" }",
	}
	runningTask := &Task{
		ParentID:      parentID,
		Name:          "already_running",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     2,
		Mode:          TaskModeStreaming,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { job.mode = \"STREAMING\" }",
	}
	pendingOutcomeTask := &Task{
		ParentID:      parentID,
		Name:          "pending_outcome",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     2,
		Mode:          TaskModeStreaming,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { job.mode = \"STREAMING\" }",
	}
	require.NoError(t, service.repo.db.Create(draftTask).Error)
	require.NoError(t, service.repo.db.Create(runningTask).Error)
	require.NoError(t, service.repo.db.Create(pendingOutcomeTask).Error)
	runningTask, _, err = service.PublishTask(ctx, runningTask.ID, "v1", 1)
	require.NoError(t, err)
	pendingOutcomeTask, _, err = service.PublishTask(ctx, pendingOutcomeTask.ID, "v1", 1)
	require.NoError(t, err)
	require.NoError(t, service.repo.db.Create(&JobInstance{
		TaskID: runningTask.ID, ClusterID: 2, PlatformJobID: "pj-active", RunType: RunTypeRun, Status: JobStatusRunning,
	}).Error)
	pendingJob := &JobInstance{
		TaskID: pendingOutcomeTask.ID, ClusterID: 2, PlatformJobID: "pj-pending", RunType: RunTypeRun, Status: JobStatusPending,
	}
	markSubmitOutcome(pendingJob, submitOutcomeUnknown, time.Now())
	require.NoError(t, service.repo.db.Create(pendingJob).Error)

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}

	tooMany := make([]uint, 51)
	for i := range tooMany {
		tooMany[i] = uint(i + 1)
	}
	_, err = service.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:  TaskBatchActionStart,
		TaskIDs: tooMany,
		DryRun:  true,
	})
	require.ErrorIs(t, err, ErrTaskBatchStartLimitExceeded)

	brokenClusterTask := &Task{
		ParentID:      parentID,
		Name:          "broken_cluster_task",
		NodeType:      TaskNodeTypeFile,
		ClusterID:     999,
		Mode:          TaskModeBatch,
		ContentFormat: ContentFormatHOCON,
		CreatedBy:     1,
		Content:       "env { job.mode = \"BATCH\" }\nsource { FakeSource {} }\nsink { Console {} }",
	}
	require.NoError(t, service.repo.db.Create(brokenClusterTask).Error)
	brokenClusterTask, _, err = service.PublishTask(ctx, brokenClusterTask.ID, "v1", 1)
	require.NoError(t, err)

	allIDs := []uint{prodClean.ID, testDirty.ID, prodDirty.ID, draftTask.ID, runningTask.ID, pendingOutcomeTask.ID, brokenClusterTask.ID}
	dryRes, err := service.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:  TaskBatchActionStart,
		TaskIDs: allIDs,
		DryRun:  true,
	})
	require.NoError(t, err)
	require.Equal(t, 3, dryRes.EligibleCount)
	require.Equal(t, 1, dryRes.SkipReasons["not_published"])
	require.Equal(t, 1, dryRes.SkipReasons["running_job"])
	require.Equal(t, 1, dryRes.SkipReasons["submit_outcome_pending"])
	require.Equal(t, 1, dryRes.SkipReasons["unpublished_changes"])
	require.Equal(t, []uint{testDirty.ID}, dryRes.PublishedVersionStartIDs)
	require.True(t, dryRes.RequiresProdConfirm)

	_, err = service.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:  TaskBatchActionStart,
		TaskIDs: allIDs,
	})
	require.ErrorIs(t, err, ErrProductionConfirmRequired)

	execRes, err := service.BatchTasksForActor(ctx, admin, &TaskBatchRequest{
		Action:            TaskBatchActionStart,
		TaskIDs:           allIDs,
		ConfirmProduction: true,
	})
	require.NoError(t, err)
	require.Equal(t, 2, execRes.SucceededCount)
	require.Equal(t, 1, execRes.FailedCount)
	require.Equal(t, brokenClusterTask.ID, execRes.Failures[0].ID)
	require.Equal(t, 2, engine.submitCalls)
}

func TestListTasksAndJobsPaginationSupportsPageSize100(t *testing.T) {
	ctx := context.Background()
	s := newTestSyncService(t)
	require.NoError(t, s.repo.db.AutoMigrate(&authapp.User{}, &clusterapp.Cluster{}, &TaskSchedulerBinding{}, &JobTable{}))

	folder := &Task{Name: "batch_folder", NodeType: TaskNodeTypeFolder, CreatedBy: 1}
	require.NoError(t, s.repo.db.Create(folder).Error)

	const totalSeed = 105
	tasks := make([]*Task, 0, totalSeed)
	for i := 0; i < totalSeed; i++ {
		tasks = append(tasks, &Task{
			ParentID:      &folder.ID,
			Name:          time.Now().Add(time.Duration(i)*time.Second).Format("job_150405") + "_" + string(rune('a'+(i%26))) + "_" + string(rune('0'+(i/26))),
			NodeType:      TaskNodeTypeFile,
			Mode:          TaskModeBatch,
			ContentFormat: ContentFormatHOCON,
			CreatedBy:     1,
			Content:       "env { parallelism = 1 }",
		})
	}
	require.NoError(t, s.repo.db.CreateInBatches(tasks, 50).Error)

	jobs := make([]*JobInstance, 0, totalSeed)
	for i := 0; i < totalSeed; i++ {
		jobs = append(jobs, &JobInstance{
			TaskID:        tasks[0].ID,
			ClusterID:     1,
			PlatformJobID: "pj-" + string(rune('a'+(i%26))) + "-" + string(rune('0'+(i/26))),
			RunType:       RunTypeRun,
			Status:        JobStatusSuccess,
		})
	}
	require.NoError(t, s.repo.db.CreateInBatches(jobs, 50).Error)

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	items, total, _, err := s.ListTasksWithMetadataForActor(ctx, admin, &TaskFilter{
		NodeType:   TaskNodeTypeFile,
		Lite:       true,
		WithCounts: true,
		Page:       1,
		Size:       100,
	})
	require.NoError(t, err)
	require.Equal(t, int64(totalSeed), total)
	require.Len(t, items, 100)

	jobItems, jobTotal, err := s.ListJobsForActor(ctx, admin, &JobFilter{
		Page: 1,
		Size: 100,
	})
	require.NoError(t, err)
	require.Equal(t, int64(totalSeed), jobTotal)
	require.Len(t, jobItems, 100)
}
