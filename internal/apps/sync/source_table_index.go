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
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
)

type sourceTableUpdate struct {
	job         *JobInstance
	rows        []JobTable
	complete    map[string]bool
	completedAt time.Time
}

func (u *sourceTableUpdate) matches(tx *gorm.DB, current *JobInstance) bool {
	job := u.job
	if current.ID != job.ID || current.Source != JobSourceSTX || current.TaskID != job.TaskID || current.TaskVersion != job.TaskVersion ||
		current.ClusterID != job.ClusterID || current.CreatedBy != job.CreatedBy || current.EngineJobID != job.EngineJobID ||
		current.ExecutionID != job.ExecutionID || current.AttachGeneration != job.AttachGeneration || current.StartedAt == nil ||
		job.StartedAt == nil || !current.StartedAt.Equal(*job.StartedAt) {
		return false
	}
	if u.completedAt.IsZero() {
		if current.Status != JobStatusRunning || current.FinishedAt != nil || time.Since(*current.StartedAt) > sourcePlanWindow {
			return false
		}
	} else if current.FinishedAt != nil && u.completedAt.After(*current.FinishedAt) {
		return false
	}
	return NewRepository(tx).uniqueMetadataRun(tx.Statement.Context, current, job.ClusterID)
}

var sourceTablePathPattern = regexp.MustCompile(`^[\p{L}\p{N}_$-]+(?:\.[\p{L}\p{N}_$-]+)*$`)

func (u *sourceTableUpdate) add(m *SourceMetadata, origin JobTableDiscoverySource) bool {
	id := m.Source
	vertex := fmt.Sprintf("Source[%d]", id.ConfigIndex)
	if id.ConfigIndex < 0 || !tableSourcePlugin(id.Plugin) || id.ActionName != vertex+"-"+id.Plugin ||
		m.KnownCount == 0 || m.KnownCount != len(m.Objects) || (m.Coverage != "complete" && m.Coverage != "partial") {
		return false
	}
	if origin == JobTableDiscoveryPlan {
		if m.Origin != "catalog" || m.Scope != "selected" || m.PipelineID != 0 || m.EngineJobID != "" || m.CheckpointID != "" {
			return false
		}
	} else {
		completed, err := time.Parse(time.RFC3339Nano, m.CompletedAt)
		if err != nil || m.Origin != "checkpoint" || m.PipelineID <= 0 || m.EngineJobID != u.job.EngineJobID || m.CheckpointID == "" || u.job.StartedAt == nil || completed.Before(*u.job.StartedAt) {
			return false
		}
		if completed.After(u.completedAt) {
			u.completedAt = completed
		}
	}
	meta := jobTableVertexMeta{side: JobTableSideSource, pipelineID: m.PipelineID, vertexKey: vertex, connector: id.Plugin}
	complete := m.Coverage == "complete" && m.TotalCount != nil && *m.TotalCount == m.KnownCount
	for _, obj := range m.Objects {
		if obj.Kind != "table" || len(obj.FullName) > 4096 || !sourceTablePathPattern.MatchString(obj.FullName) || strings.EqualFold(obj.FullName, "default") {
			complete = false
			continue
		}
		path, ok := parseNormalizedJobTablePath(obj.FullName)
		if !ok || path.tableName != obj.Name && obj.FullName != obj.Name {
			complete = false
			continue
		}
		u.rows = append(u.rows, newJobTable(u.job.ID, u.job.TaskID, u.job.ClusterID, meta, path, origin))
	}
	if complete && origin == JobTableDiscoveryCheckpoint && (m.Scope == "assigned" || m.Scope == "snapshotTracked") {
		if u.complete == nil {
			u.complete = make(map[string]bool)
		}
		u.complete[vertex] = true
	}
	return complete
}

func sameSourceCompletion(a, b string) bool {
	first, err := time.Parse(time.RFC3339Nano, a)
	last, otherErr := time.Parse(time.RFC3339Nano, b)
	return err == nil && otherErr == nil && first.Equal(last)
}

func checkpointTableUpdate(job *JobInstance, result *JobSourceMetadata) (*sourceTableUpdate, bool) {
	u := &sourceTableUpdate{job: job}
	if result == nil || result.JobID != fmt.Sprint(job.ID) || result.ExecutionID != job.ExecutionID || result.EngineJobID != job.EngineJobID || result.Reason != "" {
		return u, false
	}
	complete := len(result.Pipelines) != 0
	for _, p := range result.Pipelines {
		if p.Reason != "" || len(p.Sources) == 0 {
			complete = false
		}
		for _, m := range p.Sources {
			if m.PipelineID != p.PipelineID || m.CheckpointID != p.CheckpointID || !sameSourceCompletion(m.CompletedAt, p.CompletedAt) {
				complete = false
				continue
			}
			if !u.add(&m, JobTableDiscoveryCheckpoint) {
				complete = false
			}
			for i := range m.RelatedScopes {
				u.add(&m.RelatedScopes[i], JobTableDiscoveryCheckpoint)
			}
		}
	}
	return u, complete && len(u.rows) > 0
}

func planTableUpdate(job *JobInstance, plan *ConfigToolWebUIDAGResponse) *sourceTableUpdate {
	u := &sourceTableUpdate{job: job}
	if plan == nil || plan.ErrorMsg != "" {
		return u
	}
	for _, v := range plan.JobDag.VertexInfoMap {
		m := v.SourceMetadata
		if strings.EqualFold(v.Type, "source") && m != nil && v.ConnectorType == m.Source.ActionName {
			u.add(m, JobTableDiscoveryPlan)
		}
	}
	return u
}

func mergeSourceTables(existing, desired []JobTable, update *sourceTableUpdate) []JobTable {
	var runtime, planned []JobTable
	collect := func(row JobTable) {
		switch row.DiscoverySource {
		case JobTableDiscoveryCheckpoint:
			runtime = append(runtime, row)
		case JobTableDiscoveryPlan:
			if update == nil || !update.complete[row.VertexKey] {
				planned = append(planned, row)
			}
		default:
			if update != nil {
				desired = append(desired, row)
			}
		}
	}
	for _, row := range existing {
		collect(row)
	}
	if update != nil {
		if !update.completedAt.IsZero() || len(runtime)+len(planned) == 0 {
			for _, row := range update.rows {
				collect(row)
			}
		}
		sortJobTables(desired)
	}
	if len(runtime)+len(planned) == 0 {
		return desired
	}
	sortJobTables(runtime)
	sortJobTables(planned)
	seen := make(map[jobTableSideVertexPathKey]int)
	key := func(row *JobTable) jobTableSideVertexPathKey {
		return jobTableSideVertexPathKey{side: row.Side, vertexKey: strings.ToLower(row.VertexKey), fullPath: effectiveJobTableFullPath(row)}
	}
	desired = append([]JobTable(nil), desired...)
	for i := range desired {
		seen[key(&desired[i])] = i
	}
	for _, rows := range [][]JobTable{runtime, planned} {
		for _, row := range rows {
			k := key(&row)
			if i, exists := seen[k]; exists {
				if row.DiscoverySource == JobTableDiscoveryCheckpoint && desired[i].DiscoverySource != JobTableDiscoveryCheckpoint {
					desired[i] = row
				}
				continue
			}
			seen[k] = len(desired)
			desired = append(desired, row)
		}
	}
	return desired
}
