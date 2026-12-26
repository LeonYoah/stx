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

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/stretchr/testify/require"
)

func TestTriggerScheduledTasksProdReadsPublishedSnapshotSchedule(t *testing.T) {
	ctx := context.Background()
	service, engine, file := newOutcomeTestService(t, nil)
	service.SetApplicationClusterProvider(&multiClusterProvider{
		clusters: map[uint]*clusterapp.Cluster{
			1: {ID: 1, Name: "prod-cluster", Environment: "prod"},
		},
	})

	task, err := service.repo.GetTaskByID(ctx, file.ID)
	require.NoError(t, err)
	task.ClusterID = 1
	task.Definition = JSONMap{
		"schedule": JSONMap{
			"enabled":   false,
			"cron_expr": "30 14 * * *",
			"timezone":  "UTC",
		},
	}
	require.NoError(t, service.repo.UpdateTask(ctx, task))
	task, _, err = service.PublishTask(ctx, task.ID, "v1-disabled", 1)
	require.NoError(t, err)

	task.Definition = JSONMap{
		"schedule": JSONMap{
			"enabled":   true,
			"cron_expr": "* * * * *",
			"timezone":  "UTC",
		},
	}
	require.NoError(t, service.repo.UpdateTask(ctx, task))

	now := time.Date(2026, 6, 1, 14, 30, 0, 0, time.UTC)
	require.NoError(t, service.triggerScheduledTasks(ctx, now))
	require.Zero(t, engine.submitCalls, "unpublished draft schedule enable on prod must not trigger")

	task.Definition = JSONMap{
		"schedule": JSONMap{
			"enabled":   true,
			"cron_expr": "30 14 * * *",
			"timezone":  "UTC",
		},
	}
	require.NoError(t, service.repo.UpdateTask(ctx, task))
	task, _, err = service.PublishTask(ctx, task.ID, "v2-1430", 1)
	require.NoError(t, err)

	task.Definition = JSONMap{
		"schedule": JSONMap{
			"enabled":   true,
			"cron_expr": "45 14 * * *",
			"timezone":  "UTC",
		},
	}
	require.NoError(t, service.repo.UpdateTask(ctx, task))
	require.NoError(t, service.triggerScheduledTasks(ctx, time.Date(2026, 6, 1, 14, 45, 0, 0, time.UTC)))
	require.Zero(t, engine.submitCalls, "draft cron expression on prod must not trigger")

	task.Definition = JSONMap{
		"schedule": JSONMap{
			"enabled":   true,
			"cron_expr": "30 14 * * *",
			"timezone":  "UTC",
		},
	}
	require.NoError(t, service.repo.UpdateTask(ctx, task))
	require.NoError(t, service.triggerScheduledTasks(ctx, time.Date(2026, 6, 1, 14, 30, 0, 0, time.UTC)))
	require.Equal(t, 1, engine.submitCalls, "published prod schedule must trigger at published cron window")
}
