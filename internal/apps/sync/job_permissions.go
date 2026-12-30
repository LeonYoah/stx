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

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

type JobPermissions struct {
	CanView      bool
	CanStop      bool
	CanRecover   bool
	CanDelete    bool
	CanForceStop bool
}

func EvaluateJobPermissions(job *JobInstance, task *Task, actor executionapp.Actor) JobPermissions {
	if job == nil {
		return JobPermissions{}
	}
	if job.Source == JobSourceExternal {
		canManage := actor.IsAdmin && !job.ExternalRunPending
		canStop := canManage && job.ExternalNextID == nil && !isFinalNormalizedJobStatus(job.Status)
		return JobPermissions{CanView: true, CanStop: canStop, CanDelete: canManage, CanForceStop: canStop}
	}
	userID := uint(actor.UserID)
	if job.TaskDeletedAt != nil || job.TaskID == 0 {
		task = nil
	}
	isSubmitter := job.CreatedBy != 0 && job.CreatedBy == userID
	perms := JobPermissions{
		CanView: actor.IsAdmin || isSubmitter || (task != nil && task.CanUserView(userID, false)),
		CanStop: actor.IsAdmin || isSubmitter || (task != nil && task.CreatedBy != 0 && task.CreatedBy == userID),
	}
	perms.CanRecover = task != nil && job.RunType != RunTypePreview && job.PlatformJobID != "" &&
		task.CanUserRun(userID, actor.IsAdmin)
	perms.CanDelete = actor.IsAdmin || isSubmitter || (task != nil && task.CanUserRun(userID, actor.IsAdmin))
	perms.CanForceStop = perms.CanDelete
	return perms
}

func applyJobPermissions(job *JobInstance, perms JobPermissions) {
	job.CanStop = perms.CanStop
	job.CanRecover = perms.CanRecover
	job.CanDelete = perms.CanDelete
	job.CanForceStop = perms.CanForceStop
}

func (s *Service) loadJobPermissions(ctx context.Context, actor executionapp.Actor, job *JobInstance) JobPermissions {
	var task *Task
	if job != nil && job.Source != JobSourceExternal && job.TaskID > 0 && job.TaskDeletedAt == nil {
		if loaded, err := s.repo.GetTaskByID(ctx, job.TaskID); err == nil {
			task = loaded
		}
	}
	return EvaluateJobPermissions(job, task, actor)
}

func (s *Service) decorateJobPermissions(ctx context.Context, actor executionapp.Actor, jobs []*JobInstance) {
	ids := make([]uint, 0, len(jobs))
	seen := map[uint]struct{}{}
	for _, job := range jobs {
		if job == nil || job.Source == JobSourceExternal || job.TaskID == 0 || job.TaskDeletedAt != nil {
			continue
		}
		if _, ok := seen[job.TaskID]; ok {
			continue
		}
		seen[job.TaskID] = struct{}{}
		ids = append(ids, job.TaskID)
	}
	tasks, err := s.repo.GetTaskMetadataByIDs(ctx, ids)
	resolved := map[uint]bool{}
	if err == nil {
		for _, id := range ids {
			resolved[id] = true
		}
	} else {
		tasks = map[uint]*Task{}
	}
	for _, job := range jobs {
		if job == nil {
			continue
		}
		var task *Task
		if job.Source != JobSourceExternal && job.TaskID > 0 && job.TaskDeletedAt == nil {
			if !resolved[job.TaskID] {
				if loaded, loadErr := s.repo.GetTaskByID(ctx, job.TaskID); loadErr == nil {
					tasks[job.TaskID] = loaded
				}
				resolved[job.TaskID] = true
			}
			task = tasks[job.TaskID]
		}
		applyJobPermissions(job, EvaluateJobPermissions(job, task, actor))
	}
}
