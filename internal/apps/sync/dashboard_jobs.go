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
	"fmt"
	"regexp"
	"strings"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const dashboardAnnotationLimit = 50

var vertexPluginPattern = regexp.MustCompile(`\[(Source|Sink|Transform)\[\d+\]-([^\]]+)\]`)

type JobBrief struct {
	ID         uint     `json:"job_id"`
	TaskID     uint     `json:"task_id"`
	ClusterID  uint     `json:"cluster_id"`
	Name       string   `json:"name"`
	Sources    []string `json:"sources,omitempty"`
	Sinks      []string `json:"sinks,omitempty"`
	Viewable   bool     `json:"viewable"`
	Tombstoned bool     `json:"-"`
}

type JobCalendar struct {
	Weeks   int     `json:"weeks"`
	EndDate string  `json:"end_date"`
	Runs    [][]int `json:"runs"`
	Failed  [][]int `json:"failed"`
}

type JobAnnotation struct {
	TsMs     int64  `json:"ts_ms"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	JobID    uint   `json:"job_id,omitempty"`
	TaskID   uint   `json:"task_id,omitempty"`
	Viewable bool   `json:"viewable"`
}

func restrictedJobName(ctx context.Context) string {
	return locale.Pick(ctx, "无权查看的作业", "Restricted job")
}

func cleanedUpJobName(ctx context.Context) string {
	return locale.Pick(ctx, "已清理作业", "Cleaned-up job")
}

func parseJobPlugins(job *JobInstance) (sources, sinks []string) {
	if job == nil || job.ResultPreview == nil {
		return nil, nil
	}
	var dag map[string]interface{}
	switch raw := job.ResultPreview["job_dag"].(type) {
	case map[string]interface{}:
		dag = raw
	case JSONMap:
		dag = map[string]interface{}(raw)
	}
	rawVertices := dag["vertexInfoMap"]
	vertices := make([]any, 0)
	switch typed := rawVertices.(type) {
	case []any:
		vertices = typed
	case map[string]any:
		for _, item := range typed {
			vertices = append(vertices, item)
		}
	case JSONMap:
		for _, item := range typed {
			vertices = append(vertices, item)
		}
	}
	seen := map[string]bool{}
	for _, raw := range vertices {
		var vertex map[string]interface{}
		switch typed := raw.(type) {
		case map[string]interface{}:
			vertex = typed
		case JSONMap:
			vertex = typed
		}
		name, _ := vertex["vertexName"].(string)
		match := vertexPluginPattern.FindStringSubmatch(name)
		if len(match) != 3 {
			continue
		}
		plugin := strings.TrimSuffix(strings.TrimSpace(match[2]), "-MultiTableSink")
		key := match[1] + "/" + plugin
		if plugin == "" || seen[key] {
			continue
		}
		seen[key] = true
		switch match[1] {
		case "Source":
			sources = append(sources, plugin)
		case "Sink":
			sinks = append(sinks, plugin)
		}
	}
	return sources, sinks
}

func (s *Service) DescribeJobsForDashboard(ctx context.Context, actor executionapp.Actor, ids []uint) (map[uint]JobBrief, error) {
	out := map[uint]JobBrief{}
	if len(ids) == 0 {
		return out, nil
	}
	jobs, _, err := s.ListJobs(ctx, &JobFilter{IncludeAll: true, IDs: ids, Size: len(ids)})
	if err != nil {
		return nil, err
	}
	if err := s.decorateJobsForList(ctx, jobs); err != nil {
		return nil, err
	}
	scope := &JobFilter{}
	if err := s.scopeJobFilterForActor(ctx, actor, scope); err != nil {
		return nil, err
	}
	viewable := jobViewableFunc(actor, scope)
	found := map[uint]struct{}{}
	for _, job := range jobs {
		if job == nil {
			continue
		}
		sources, sinks := parseJobPlugins(job)
		canView := viewable(job)
		name := restrictedJobName(ctx)
		if canView {
			name = jobDisplayName(job)
		}
		out[job.ID] = JobBrief{
			ID: job.ID, TaskID: job.TaskID, ClusterID: job.ClusterID, Name: name,
			Sources: sources, Sinks: sinks, Viewable: canView,
		}
		found[job.ID] = struct{}{}
	}
	missing := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			if _, ok := found[id]; !ok {
				missing = append(missing, id)
			}
		}
	}
	tombstones, err := s.repo.ListJobTombstonesByInstanceIDs(ctx, missing)
	if err != nil {
		return nil, err
	}
	for id, tombstone := range tombstones {
		name := strings.TrimSpace(tombstone.JobName)
		if name == "" || strings.HasPrefix(name, "#") {
			name = cleanedUpJobName(ctx)
		}
		out[id] = JobBrief{
			ID: id, ClusterID: tombstone.ClusterID, Name: name, Viewable: false, Tombstoned: true,
		}
	}
	return out, nil
}

func (s *Service) JobRunCalendar(ctx context.Context, clusterID uint, weeks int, now time.Time) (*JobCalendar, error) {
	if weeks <= 0 {
		weeks = 16
	}
	if weeks > 52 {
		weeks = 52
	}
	loc := timex.DisplayLocation()
	local := now.In(loc)
	endDay := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	firstMonday := endDay.AddDate(0, 0, -((int(endDay.Weekday())+6)%7)-(weeks-1)*7)
	out := &JobCalendar{Weeks: weeks, EndDate: endDay.Format("2006-01-02"), Runs: make([][]int, weeks), Failed: make([][]int, weeks)}
	for w := range out.Runs {
		out.Runs[w], out.Failed[w] = make([]int, 7), make([]int, 7)
	}
	rows, err := s.repo.ListJobTimesSince(ctx, firstMonday, clusterID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		at := row.CreatedAt
		if row.StartedAt != nil {
			at = *row.StartedAt
		}
		t := at.In(loc)
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		index := int(day.Sub(firstMonday).Hours()/24 + 0.5)
		if index < 0 || index >= weeks*7 {
			continue
		}
		out.Runs[index/7][index%7]++
		if jobStatusGroupOf(row.Status) == JobStatusGroupFailed {
			out.Failed[index/7][index%7]++
		}
	}
	return out, nil
}

func (s *Service) JobAnnotationsBetween(ctx context.Context, actor executionapp.Actor, clusterID uint, start, end time.Time) ([]JobAnnotation, error) {
	scope := &JobFilter{}
	if err := s.scopeJobFilterForActor(ctx, actor, scope); err != nil {
		return nil, err
	}
	viewable := jobViewableFunc(actor, scope)
	failedStatuses, _ := ResolveJobStatusGroups(JobStatusGroupFailed)
	failed, _, err := s.ListJobs(ctx, &JobFilter{
		includeExternalHistory: true, IncludeAll: true, ClusterID: clusterID, Statuses: failedStatuses, FinishedAfter: &start, FinishedBefore: &end,
		ExcludeRunTypes: []RunType{RunTypePreview}, Size: dashboardAnnotationLimit, Sort: jobListSortStartedAt,
	})
	if err != nil {
		return nil, err
	}
	recovered, err := s.repo.ListRecoverJobsStartedBetween(ctx, start, end, clusterID, dashboardAnnotationLimit)
	if err != nil {
		return nil, err
	}
	if err := s.decorateJobsForList(ctx, append(append([]*JobInstance{}, failed...), recovered...)); err != nil {
		return nil, err
	}
	out := make([]JobAnnotation, 0, len(failed)+len(recovered))
	for _, job := range failed {
		if job.FinishedAt == nil {
			continue
		}
		canView := viewable(job)
		title := restrictedJobName(ctx)
		if canView {
			title = jobDisplayName(job)
		}
		out = append(out, JobAnnotation{TsMs: job.FinishedAt.UnixMilli(), Kind: "job_failed", Title: title,
			JobID: job.ID, TaskID: job.TaskID, Viewable: canView})
	}
	for _, job := range recovered {
		canView := viewable(job)
		title := restrictedJobName(ctx)
		if canView {
			title = jobDisplayName(job)
		}
		out = append(out, JobAnnotation{TsMs: job.StartedAt.UnixMilli(), Kind: "job_recovered", Title: title,
			JobID: job.ID, TaskID: job.TaskID, Viewable: canView})
	}
	events, err := s.repo.ListSchemaChangeEventsBetween(ctx, start, end, clusterID, dashboardAnnotationLimit)
	if err != nil {
		return nil, err
	}
	eventJobIDs := make([]uint, 0, len(events))
	seenEventJobIDs := map[uint]struct{}{}
	for _, event := range events {
		if event.JobInstanceID == nil || *event.JobInstanceID == 0 {
			continue
		}
		if _, ok := seenEventJobIDs[*event.JobInstanceID]; ok {
			continue
		}
		seenEventJobIDs[*event.JobInstanceID] = struct{}{}
		eventJobIDs = append(eventJobIDs, *event.JobInstanceID)
	}
	eventBriefs := jobBriefsForAnnotations(ctx, s, actor, eventJobIDs)
	for _, event := range events {
		item := JobAnnotation{TsMs: event.EventTimeMs, Kind: "schema_change", Title: event.EventType}
		if event.JobInstanceID != nil && *event.JobInstanceID > 0 {
			item.JobID = *event.JobInstanceID
			if brief, ok := eventBriefs[*event.JobInstanceID]; ok {
				switch {
				case brief.Viewable:
					item.Viewable = true
					if briefName := strings.TrimSpace(brief.Name); briefName != "" {
						item.Title = fmt.Sprintf("%s · %s", event.EventType, briefName)
					}
				case brief.Tombstoned:
					if briefName := strings.TrimSpace(brief.Name); briefName != "" {
						item.Title = fmt.Sprintf("%s · %s", event.EventType, briefName)
					}
				}
			} else {
				item.Title = fmt.Sprintf("%s · %s", event.EventType, cleanedUpJobName(ctx))
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func jobBriefsForAnnotations(ctx context.Context, s *Service, actor executionapp.Actor, ids []uint) map[uint]JobBrief {
	if len(ids) == 0 {
		return map[uint]JobBrief{}
	}
	briefs, err := s.DescribeJobsForDashboard(ctx, actor, ids)
	if err != nil {
		return map[uint]JobBrief{}
	}
	return briefs
}

func (s *Service) ResolveTaskNamesForActor(ctx context.Context, actor executionapp.Actor, taskIDs []uint) map[uint]string {
	names := map[uint]string{}
	if s == nil || s.repo == nil || len(taskIDs) == 0 {
		return names
	}
	tasks, err := s.repo.GetTaskMetadataByIDs(ctx, taskIDs)
	if err != nil {
		return names
	}
	for _, id := range taskIDs {
		if _, done := names[id]; done || id == 0 {
			continue
		}
		task := tasks[id]
		if task == nil || !task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
			continue
		}
		names[id] = strings.TrimSpace(task.Name)
	}
	return names
}
