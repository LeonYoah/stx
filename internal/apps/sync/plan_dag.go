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
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

const (
	PlanDAGReasonNoSubmittedContent    = "no_submitted_content"
	PlanDAGReasonLocalMode             = "local_mode"
	PlanDAGReasonConfigToolUnavailable = "config_tool_unavailable"
	PlanDAGReasonInspectFailed         = "inspect_failed"

	planDAGMessageMaxRunes = 500
	planDAGProbeTimeout    = 2 * time.Second
	planDAGInspectTimeout  = 30 * time.Second
)

type JobPlanDAGResult struct {
	JobID     uint     `json:"job_id"`
	Available bool     `json:"available"`
	Reason    string   `json:"reason"`
	Message   string   `json:"message,omitempty"`
	WebUIJob  JSONMap  `json:"webui_job,omitempty"`
	Warnings  []string `json:"warnings"`
}

func (s *Service) GetJobPlanDAGForActor(ctx context.Context, actor executionapp.Actor, id uint) (*JobPlanDAGResult, error) {
	job, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.getJobPlanDAG(ctx, job)
}

func (s *Service) getJobPlanDAG(ctx context.Context, job *JobInstance) (*JobPlanDAGResult, error) {
	result := &JobPlanDAGResult{JobID: job.ID, Warnings: []string{}}
	if submitSpecExecutionMode(job.SubmitSpec) == "local" {
		result.Reason = PlanDAGReasonLocalMode
		return result, nil
	}
	content := strings.TrimSpace(stringValue(job.SubmitSpec, "submitted_content"))
	if content == "" {
		result.Reason = PlanDAGReasonNoSubmittedContent
		return result, nil
	}
	if s.configToolClient == nil || s.configToolResolver == nil {
		result.Reason = PlanDAGReasonConfigToolUnavailable
		return result, nil
	}

	var definition JSONMap
	if job.TaskID > 0 && s.repo != nil {
		if task, err := s.repo.GetTaskByID(ctx, job.TaskID); err == nil && task != nil {
			definition = task.Definition
		}
	}
	clusterID := clusterIDForJob(ctx, s, job, map[uint]uint{})
	endpoint := s.resolveJobPlanEndpoint(ctx, clusterID, definition)
	if endpoint == nil || ctx.Err() != nil {
		result.Reason = PlanDAGReasonConfigToolUnavailable
		return result, nil
	}

	inspectCtx, cancel := context.WithTimeout(ctx, planDAGInspectTimeout)
	defer cancel()
	resp, err := s.configToolClient.InspectWebUIDAG(inspectCtx, endpoint, &ConfigToolContentRequest{
		Content:       content,
		ContentFormat: normalizeSubmitFormat(stringValue(job.SubmitSpec, "submitted_format", "format")),
	})
	if err != nil || resp == nil || inspectCtx.Err() != nil {
		result.Reason = PlanDAGReasonInspectFailed
		if err != nil {
			result.Message = truncatePlanDAGMessage(audit.RedactText(strings.TrimSpace(err.Error())))
		}
		return result, nil
	}
	webuiJob, err := structToJSONMap(resp)
	if err != nil {
		return nil, err
	}
	result.Available = true
	result.WebUIJob = webuiJob
	result.Warnings = append(result.Warnings, resp.Warnings...)
	return result, nil
}

var jobPlanProbeSlots = make(chan struct{}, 32)

func (s *Service) resolveJobPlanEndpoint(ctx context.Context, clusterID uint, definition JSONMap) *ConfigToolEndpoint {
	if ctx.Err() != nil {
		return nil
	}
	select {
	case jobPlanProbeSlots <- struct{}{}:
	default:
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, planDAGProbeTimeout)
	defer cancel()
	ready := make(chan *ConfigToolEndpoint, 1)
	resolver := s.configToolResolver
	go func() {
		defer func() {
			<-jobPlanProbeSlots
			if recover() != nil {
				ready <- nil
			}
		}()
		endpoint, err := resolver.ResolveConfigToolEndpoint(probe, clusterID, definition)
		if err != nil || endpoint == nil || endpoint.proxyUnhealthy || strings.TrimSpace(endpoint.BaseURL) == "" {
			endpoint = nil
		}
		ready <- endpoint
	}()
	select {
	case <-probe.Done():
		return nil
	case endpoint := <-ready:
		if probe.Err() != nil {
			return nil
		}
		return endpoint
	}
}

func truncatePlanDAGMessage(message string) string {
	runes := []rune(message)
	if len(runes) <= planDAGMessageMaxRunes {
		return message
	}
	return string(runes[:planDAGMessageMaxRunes]) + "…"
}
