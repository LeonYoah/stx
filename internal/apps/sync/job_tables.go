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
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LeonYoah/stx/internal/pkg/timex"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type JobTableSide string

const (
	JobTableSideSource JobTableSide = "source"
	JobTableSideSink   JobTableSide = "sink"
)

type JobTableDiscoverySource string

const (
	JobTableDiscoveryDAG        JobTableDiscoverySource = "dag"
	JobTableDiscoveryMetrics    JobTableDiscoverySource = "metrics"
	JobTableDiscoveryBoth       JobTableDiscoverySource = "both"
	JobTableDiscoveryPlan       JobTableDiscoverySource = "plan"
	JobTableDiscoveryCheckpoint JobTableDiscoverySource = "checkpoint"
)

const (
	jobTablePathMaxRunes      = 512
	jobTableNameMaxRunes      = 255
	jobTableSegmentMaxRunes   = 128
	jobTableVertexKeyMaxRunes = 64
	jobTableConnectorMaxRunes = 128
	maxJobTablesPerJob        = 2000
)

type JobTable struct {
	ID              uint                    `json:"id" gorm:"primaryKey;autoIncrement"`
	JobInstanceID   uint                    `json:"job_instance_id" gorm:"not null;index:idx_sync_job_tables_job_side,priority:1;index:idx_sync_job_tables_side_table_job,priority:3;index:idx_sync_job_tables_side_path_job,priority:3;index:idx_sync_job_tables_cluster_side_path,priority:4;index:idx_sync_job_tables_task_side_job,priority:3"`
	TaskID          uint                    `json:"task_id" gorm:"not null;default:0;index:idx_sync_job_tables_task_side_job,priority:1"`
	ClusterID       uint                    `json:"cluster_id" gorm:"not null;default:0;index:idx_sync_job_tables_cluster_side_path,priority:1"`
	Side            JobTableSide            `json:"side" gorm:"size:16;not null;index:idx_sync_job_tables_job_side,priority:2;index:idx_sync_job_tables_side_table_job,priority:1;index:idx_sync_job_tables_side_path_job,priority:1;index:idx_sync_job_tables_cluster_side_path,priority:2;index:idx_sync_job_tables_task_side_job,priority:2"`
	PipelineID      int                     `json:"pipeline_id" gorm:"not null;default:0;index:idx_sync_job_tables_job_side,priority:3"`
	VertexKey       string                  `json:"vertex_key" gorm:"size:64;not null;default:''"`
	Connector       string                  `json:"connector" gorm:"size:128;not null;default:''"`
	TablePath       string                  `json:"table_path" gorm:"size:512;not null;default:'';index:idx_sync_job_tables_side_path_job,priority:2;index:idx_sync_job_tables_cluster_side_path,priority:3"`
	LongTablePath   *string                 `json:"long_table_path,omitempty" gorm:"type:text"`
	DatabaseName    string                  `json:"database_name" gorm:"size:128;not null;default:''"`
	SchemaName      string                  `json:"schema_name" gorm:"size:128;not null;default:''"`
	Name            string                  `json:"table_name" gorm:"column:table_name;size:255;not null;default:'';index:idx_sync_job_tables_side_table_job,priority:2"`
	DiscoverySource JobTableDiscoverySource `json:"discovery_source" gorm:"size:16;not null;default:'dag'"`
	CreatedAt       time.Time               `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       time.Time               `json:"updated_at" gorm:"autoUpdateTime"`
}

func (JobTable) TableName() string {
	return "sync_job_tables"
}

func (t *JobTable) BeforeCreate(tx *gorm.DB) error {
	now := timex.Now()
	if tx != nil && tx.Config != nil && tx.Config.NowFunc != nil {
		now = tx.Config.NowFunc().UTC()
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	} else {
		t.CreatedAt = t.CreatedAt.UTC()
	}
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = t.CreatedAt
	} else {
		t.UpdatedAt = t.UpdatedAt.UTC()
	}
	return nil
}

var (
	jobTablePipelineWrapperRe = regexp.MustCompile(`(?i)^pipeline-(\d+)\s*\[(.*)\]\s*$`)
	jobTableVertexNameRe      = regexp.MustCompile(`(?i)^((?:Source|Sink|Transform)\[\d+\])(?:-(.+))?$`)
	jobTableMetricPrefixRe    = regexp.MustCompile(`(?i)^((?:Source|Sink|Transform)\[\d+\])\.(.*)$`)
)

type parsedJobTablePath struct {
	fullPath     string
	databaseName string
	schemaName   string
	tableName    string
}

type jobTableVertexMeta struct {
	side       JobTableSide
	pipelineID int
	vertexKey  string
	connector  string
}

type jobTableEntryKey struct {
	side       JobTableSide
	pipelineID int
	vertexKey  string
	fullPath   string
}

type jobTableSideVertexKey struct {
	side      JobTableSide
	vertexKey string
}

type jobTableSidePathKey struct {
	side     JobTableSide
	fullPath string
}

type jobTableSideVertexPathKey struct {
	side      JobTableSide
	vertexKey string
	fullPath  string
}

func newJobTable(jobInstanceID, taskID, clusterID uint, meta jobTableVertexMeta, parsed parsedJobTablePath, source JobTableDiscoverySource) JobTable {
	var tablePath string
	var longTablePath *string
	if utf8.RuneCountInString(parsed.fullPath) > jobTablePathMaxRunes {
		fullCopy := parsed.fullPath
		longTablePath = &fullCopy
	} else {
		tablePath = parsed.fullPath
	}
	return JobTable{
		JobInstanceID:   jobInstanceID,
		TaskID:          taskID,
		ClusterID:       clusterID,
		Side:            meta.side,
		PipelineID:      meta.pipelineID,
		VertexKey:       truncateJobTableRunes(meta.vertexKey, jobTableVertexKeyMaxRunes),
		Connector:       truncateJobTableRunes(meta.connector, jobTableConnectorMaxRunes),
		TablePath:       tablePath,
		LongTablePath:   longTablePath,
		DatabaseName:    truncateJobTableRunes(parsed.databaseName, jobTableSegmentMaxRunes),
		SchemaName:      truncateJobTableRunes(parsed.schemaName, jobTableSegmentMaxRunes),
		Name:            truncateJobTableRunes(parsed.tableName, jobTableNameMaxRunes),
		DiscoverySource: source,
	}
}

func ExtractJobTables(job *JobInstance) []JobTable {
	if job == nil {
		return nil
	}
	clusterID := job.ClusterID
	if clusterID == 0 {
		clusterID = uintValue(job.SubmitSpec, "cluster_id")
	}
	var jobDag map[string]interface{}
	if job.ResultPreview != nil {
		jobDag = asJobStringAnyMap(job.ResultPreview["job_dag"])
	}
	return ExtractJobTablesFromParts(job.ID, job.TaskID, clusterID, jobDag, jobMetrics(job))
}

func ExtractJobTablesFromParts(jobInstanceID, taskID, clusterID uint, jobDag, metrics map[string]interface{}) []JobTable {
	if len(jobDag) == 0 && len(metrics) == 0 {
		return nil
	}

	vertexToPipeline := extractVertexPipelineMap(jobDag)
	vertices := extractDAGVertices(jobDag)

	entries := make(map[jobTableEntryKey]*JobTable)
	metaBySideVertex := make(map[jobTableSideVertexKey]jobTableVertexMeta)
	vertexCountBySideVertex := make(map[jobTableSideVertexKey]int)
	sideVertices := make(map[JobTableSide][]jobTableVertexMeta)
	dagKeysBySidePath := make(map[jobTableSidePathKey][]jobTableEntryKey)
	dagKeysBySideVertexPath := make(map[jobTableSideVertexPathKey][]jobTableEntryKey)

	addEntry := func(meta jobTableVertexMeta, parsed parsedJobTablePath, source JobTableDiscoverySource) {
		if meta.side == JobTableSideSource {
			switch strings.ToLower(meta.connector) {
			case "kafka", "rocketmq", "pulsar", "rabbitmq":
				return
			}
			if unsafeSourceValue.MatchString(parsed.fullPath) || strings.ContainsAny(parsed.fullPath, `*|{}()[]^$\`) || strings.EqualFold(parsed.fullPath, "default") {
				return
			}
		}
		key := jobTableEntryKey{
			side:       meta.side,
			pipelineID: meta.pipelineID,
			vertexKey:  strings.ToLower(meta.vertexKey),
			fullPath:   parsed.fullPath,
		}
		if existing, ok := entries[key]; ok {
			if existing.DiscoverySource != source && existing.DiscoverySource != JobTableDiscoveryBoth {
				existing.DiscoverySource = JobTableDiscoveryBoth
			}
			if existing.Connector == "" && meta.connector != "" {
				existing.Connector = meta.connector
			}
			if existing.VertexKey == "" && meta.vertexKey != "" {
				existing.VertexKey = meta.vertexKey
			}
			return
		}
		row := newJobTable(jobInstanceID, taskID, clusterID, meta, parsed, source)
		entries[key] = &row
		if source == JobTableDiscoveryDAG {
			spKey := jobTableSidePathKey{side: meta.side, fullPath: parsed.fullPath}
			dagKeysBySidePath[spKey] = append(dagKeysBySidePath[spKey], key)
			if meta.vertexKey != "" {
				svpKey := jobTableSideVertexPathKey{
					side:      meta.side,
					vertexKey: strings.ToLower(meta.vertexKey),
					fullPath:  parsed.fullPath,
				}
				dagKeysBySideVertexPath[svpKey] = append(dagKeysBySideVertexPath[svpKey], key)
			}
		}
	}

	for _, vertex := range vertices {
		rawType := strings.ToLower(strings.TrimSpace(asJobTableString(vertex["type"])))
		var side JobTableSide
		switch rawType {
		case string(JobTableSideSource):
			side = JobTableSideSource
		case string(JobTableSideSink):
			side = JobTableSideSink
		default:
			continue
		}

		vertexID := formatJobTableID(vertex["vertexId"])
		rawName := strings.TrimSpace(asJobTableString(vertex["vertexName"]))
		if rawName == "" {
			rawName = strings.TrimSpace(asJobTableString(vertex["connectorType"]))
		}
		if rawName == "" {
			rawName = strings.TrimSpace(asJobTableString(vertex["name"]))
		}

		pipelineID := vertexToPipeline[vertexID]
		parsedPipelineID, vertexKey, connector := parseJobTableVertexInfo(rawName)
		if pipelineID == 0 {
			pipelineID = parsedPipelineID
		}
		if connector == "" {
			connector = normalizeJobTableConnector(asJobTableString(vertex["connectorType"]))
		}

		meta := jobTableVertexMeta{
			side:       side,
			pipelineID: pipelineID,
			vertexKey:  truncateJobTableRunes(vertexKey, jobTableVertexKeyMaxRunes),
			connector:  truncateJobTableRunes(connector, jobTableConnectorMaxRunes),
		}
		sideVertices[side] = append(sideVertices[side], meta)
		if meta.vertexKey != "" {
			svKey := jobTableSideVertexKey{side: side, vertexKey: strings.ToLower(meta.vertexKey)}
			vertexCountBySideVertex[svKey]++
			if _, exists := metaBySideVertex[svKey]; !exists {
				metaBySideVertex[svKey] = meta
			}
		}

		for _, rawPath := range extractVertexTablePaths(vertex["tablePaths"]) {
			parsed, ok := parseNormalizedJobTablePath(rawPath)
			if !ok {
				continue
			}
			addEntry(meta, parsed, JobTableDiscoveryDAG)
		}
	}

	extractSideMetrics := func(side JobTableSide, mapKeys ...string) {
		for _, rawKey := range collectJobTableMetricKeys(metrics, mapKeys...) {
			vertexKey, pathPart := splitMetricKeyVertexPrefix(rawKey)
			parsed, ok := parseNormalizedJobTablePath(pathPart)
			if !ok {
				continue
			}

			if vertexKey == "" {
				spKey := jobTableSidePathKey{side: side, fullPath: parsed.fullPath}
				if matchedKeys := dagKeysBySidePath[spKey]; len(matchedKeys) > 0 {
					for _, k := range matchedKeys {
						if existing, ok := entries[k]; ok && existing.DiscoverySource == JobTableDiscoveryDAG {
							existing.DiscoverySource = JobTableDiscoveryBoth
						}
					}
					continue
				}
				meta := jobTableVertexMeta{side: side}
				if len(sideVertices[side]) == 1 {
					meta = sideVertices[side][0]
				}
				addEntry(meta, parsed, JobTableDiscoveryMetrics)
				continue
			}

			lowerVK := strings.ToLower(vertexKey)
			svpKey := jobTableSideVertexPathKey{side: side, vertexKey: lowerVK, fullPath: parsed.fullPath}
			if matchedKeys := dagKeysBySideVertexPath[svpKey]; len(matchedKeys) > 0 {
				for _, k := range matchedKeys {
					if existing, ok := entries[k]; ok && existing.DiscoverySource == JobTableDiscoveryDAG {
						existing.DiscoverySource = JobTableDiscoveryBoth
					}
				}
				continue
			}

			meta := jobTableVertexMeta{
				side:      side,
				vertexKey: truncateJobTableRunes(vertexKey, jobTableVertexKeyMaxRunes),
			}
			svKey := jobTableSideVertexKey{side: side, vertexKey: lowerVK}
			if vertexCountBySideVertex[svKey] == 1 {
				if found, ok := metaBySideVertex[svKey]; ok {
					meta = found
				}
			}
			addEntry(meta, parsed, JobTableDiscoveryMetrics)
		}
	}

	extractSideMetrics(
		JobTableSideSink,
		"TableSinkWriteCount",
		"TableSinkCommittedCount",
		"TableSinkWriteBytes",
		"TableSinkCommittedBytes",
		"TableSinkWriteQPS",
		"TableSinkCommittedQPS",
	)
	extractSideMetrics(
		JobTableSideSource,
		"TableSourceReceivedCount",
		"TableSourceReceivedBytes",
		"TableSourceReceivedQPS",
	)

	if len(entries) == 0 {
		return nil
	}

	out := make([]JobTable, 0, len(entries))
	for _, entry := range entries {
		out = append(out, *entry)
	}
	sortJobTables(out)
	if len(out) > maxJobTablesPerJob {
		out = out[:maxJobTablesPerJob]
	}
	return out
}

func sortJobTables(out []JobTable) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].Side != out[j].Side {
			return out[i].Side < out[j].Side
		}
		if out[i].PipelineID != out[j].PipelineID {
			return out[i].PipelineID < out[j].PipelineID
		}
		if out[i].VertexKey != out[j].VertexKey {
			return out[i].VertexKey < out[j].VertexKey
		}
		return effectiveJobTableFullPath(&out[i]) < effectiveJobTableFullPath(&out[j])
	})
}

func effectiveJobTableFullPath(row *JobTable) string {
	if row == nil {
		return ""
	}
	if row.TablePath != "" {
		return row.TablePath
	}
	if row.LongTablePath != nil {
		return *row.LongTablePath
	}
	return ""
}

func extractVertexPipelineMap(jobDag map[string]interface{}) map[string]int {
	out := make(map[string]int)
	edgesMap := asJobStringAnyMap(jobDag["pipelineEdges"])
	for rawPID, rawEdges := range edgesMap {
		pid, err := strconv.Atoi(strings.TrimSpace(rawPID))
		if err != nil || pid <= 0 {
			continue
		}
		for _, edge := range asJobMapSlice(rawEdges) {
			for _, key := range []string{"inputVertexId", "targetVertexId"} {
				if vid := formatJobTableID(edge[key]); vid != "" {
					if _, exists := out[vid]; !exists {
						out[vid] = pid
					}
				}
			}
		}
	}
	return out
}

func extractDAGVertices(jobDag map[string]interface{}) []map[string]interface{} {
	if len(jobDag) == 0 {
		return nil
	}
	raw := jobDag["vertexInfoMap"]
	if raw == nil {
		return nil
	}
	if list := asJobMapSlice(raw); len(list) > 0 {
		return list
	}
	if obj := asJobStringAnyMap(raw); len(obj) > 0 {
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]map[string]interface{}, 0, len(keys))
		for _, k := range keys {
			if m := asJobStringAnyMap(obj[k]); len(m) > 0 {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func parseJobTableVertexInfo(rawName string) (pipelineID int, vertexKey, connector string) {
	trimmed := strings.TrimSpace(rawName)
	if trimmed == "" {
		return 0, "", ""
	}
	inner := trimmed
	if m := jobTablePipelineWrapperRe.FindStringSubmatch(trimmed); len(m) == 3 {
		if pid, err := strconv.Atoi(m[1]); err == nil && pid > 0 {
			pipelineID = pid
		}
		inner = strings.TrimSpace(m[2])
	}
	if m := jobTableVertexNameRe.FindStringSubmatch(inner); len(m) == 3 {
		return pipelineID, strings.TrimSpace(m[1]), normalizeJobTableConnector(m[2])
	}
	return pipelineID, "", normalizeJobTableConnector(inner)
}

func normalizeJobTableConnector(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimSuffix(trimmed, "-MultiTableSink")
	return strings.TrimSpace(trimmed)
}

func splitMetricKeyVertexPrefix(rawKey string) (vertexKey, rest string) {
	trimmed := strings.TrimSpace(rawKey)
	if m := jobTableMetricPrefixRe.FindStringSubmatch(trimmed); len(m) == 3 {
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
	}
	return "", trimmed
}

func parseNormalizedJobTablePath(raw string) (parsedJobTablePath, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return parsedJobTablePath{}, false
	}
	if len(trimmed) > len("Optional[]") &&
		strings.EqualFold(trimmed[:len("Optional[")], "Optional[") &&
		strings.HasSuffix(trimmed, "]") {
		trimmed = strings.TrimSpace(trimmed[len("Optional[") : len(trimmed)-1])
	}
	if trimmed == "" {
		return parsedJobTablePath{}, false
	}

	rawParts := strings.Split(trimmed, ".")
	parts := make([]string, 0, len(rawParts))
	for _, part := range rawParts {
		cleaned := cleanJobTableIdentifierSegment(part)
		if cleaned != "" {
			parts = append(parts, cleaned)
		}
	}
	if len(parts) == 0 {
		return parsedJobTablePath{}, false
	}

	fullPath := strings.Join(parts, ".")
	if fullPath == "" || strings.EqualFold(fullPath, "default.default.default") {
		return parsedJobTablePath{}, false
	}

	var dbName, schemaName, tableName string
	switch len(parts) {
	case 1:
		tableName = parts[0]
	case 2:
		dbName = parts[0]
		tableName = parts[1]
	case 3:
		dbName = parts[0]
		schemaName = parts[1]
		tableName = parts[2]
	default:
		dbName = parts[0]
		schemaName = strings.Join(parts[1:len(parts)-1], ".")
		tableName = parts[len(parts)-1]
	}

	return parsedJobTablePath{
		fullPath:     fullPath,
		databaseName: dbName,
		schemaName:   schemaName,
		tableName:    tableName,
	}, true
}

func cleanJobTableIdentifierSegment(raw string) string {
	s := strings.TrimSpace(raw)
	for len(s) >= 2 {
		if (s[0] == '`' && s[len(s)-1] == '`') || (s[0] == '"' && s[len(s)-1] == '"') {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		break
	}
	return s
}

func extractVertexTablePaths(raw interface{}) []string {
	switch typed := raw.(type) {
	case []string:
		return typed
	case JSONStringSlice:
		return []string(typed)
	case []interface{}:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := asJobTableString(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func collectJobTableMetricKeys(metrics map[string]interface{}, mapKeys ...string) []string {
	if len(metrics) == 0 {
		return nil
	}
	keys := make(map[string]struct{})
	for _, mapKey := range mapKeys {
		raw, ok := metrics[mapKey]
		if !ok || raw == nil {
			continue
		}
		switch typed := raw.(type) {
		case map[string]interface{}:
			for k := range typed {
				if strings.TrimSpace(k) != "" {
					keys[k] = struct{}{}
				}
			}
		case JSONMap:
			for k := range typed {
				if strings.TrimSpace(k) != "" {
					keys[k] = struct{}{}
				}
			}
		case map[string]float64:
			for k := range typed {
				if strings.TrimSpace(k) != "" {
					keys[k] = struct{}{}
				}
			}
		case map[string]int:
			for k := range typed {
				if strings.TrimSpace(k) != "" {
					keys[k] = struct{}{}
				}
			}
		case map[string]int64:
			for k := range typed {
				if strings.TrimSpace(k) != "" {
					keys[k] = struct{}{}
				}
			}
		case map[string]string:
			for k := range typed {
				if strings.TrimSpace(k) != "" {
					keys[k] = struct{}{}
				}
			}
		}
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func asJobStringAnyMap(raw interface{}) map[string]interface{} {
	switch typed := raw.(type) {
	case map[string]interface{}:
		return typed
	case JSONMap:
		return map[string]interface{}(typed)
	default:
		return nil
	}
}

func asJobMapSlice(raw interface{}) []map[string]interface{} {
	switch typed := raw.(type) {
	case []map[string]interface{}:
		return typed
	case []JSONMap:
		out := make([]map[string]interface{}, 0, len(typed))
		for _, item := range typed {
			if item != nil {
				out = append(out, map[string]interface{}(item))
			}
		}
		return out
	case []interface{}:
		out := make([]map[string]interface{}, 0, len(typed))
		for _, item := range typed {
			if m := asJobStringAnyMap(item); m != nil {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func asJobTableString(raw interface{}) string {
	switch typed := raw.(type) {
	case nil:
		return ""
	case string:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}

func formatJobTableID(raw interface{}) string {
	switch typed := raw.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return strings.TrimSpace(typed.String())
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint:
		return strconv.FormatUint(uint64(typed), 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}

func truncateJobTableRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func jobTableRowSignature(row *JobTable) string {
	longPath := ""
	if row.LongTablePath != nil {
		longPath = *row.LongTablePath
	}
	return fmt.Sprintf(
		"%d|%d|%s|%d|%s|%s|%s|%s|%s|%s|%s|%s",
		row.TaskID,
		row.ClusterID,
		row.Side,
		row.PipelineID,
		row.VertexKey,
		row.Connector,
		row.TablePath,
		longPath,
		row.DatabaseName,
		row.SchemaName,
		row.Name,
		row.DiscoverySource,
	)
}

func SyncJobTablesWithDB(database *gorm.DB, jobInstanceID uint, desired []JobTable) error {
	if database == nil || jobInstanceID == 0 {
		return nil
	}
	var existing []JobTable
	if err := database.Where("job_instance_id = ? AND discovery_source NOT IN ?", jobInstanceID, []JobTableDiscoverySource{JobTableDiscoveryCheckpoint, JobTableDiscoveryPlan}).Find(&existing).Error; err != nil {
		return err
	}
	insert, remove := jobTableDiff(jobInstanceID, existing, desired, nil)
	if len(insert) == 0 && len(remove) == 0 {
		return nil
	}
	return writeJobTables(database, jobInstanceID, desired, nil)
}

func writeJobTables(database *gorm.DB, id uint, desired []JobTable, update *sourceTableUpdate) error {
	return database.Transaction(func(tx *gorm.DB) error {
		var current JobInstance
		lock := clause.Locking{Strength: "UPDATE"}
		result := tx.Clauses(lock).Select("id", "source", "task_id", "task_version", "cluster_id", "created_by", "engine_job_id", "execution_id", "attach_generation", "started_at", "finished_at", "status").Where("id = ?", id).Limit(1).Find(&current)
		if result.Error != nil {
			return result.Error
		}
		if update != nil && !update.matches(tx, &current) {
			return ErrJobStatusChanged
		}
		if result.RowsAffected == 0 {
			return nil
		}
		var existing []JobTable
		if err := tx.Clauses(lock).Where("job_instance_id = ?", id).Find(&existing).Error; err != nil {
			return err
		}
		toInsert, toDeleteIDs := jobTableDiff(id, existing, desired, update)
		for start := 0; start < len(toDeleteIDs); start += 500 {
			end := start + 500
			if end > len(toDeleteIDs) {
				end = len(toDeleteIDs)
			}
			if err := tx.Where("id IN ?", toDeleteIDs[start:end]).Delete(&JobTable{}).Error; err != nil {
				return err
			}
		}
		if len(toInsert) > 0 {
			if err := tx.CreateInBatches(&toInsert, 200).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func jobTableDiff(jobInstanceID uint, existing, desired []JobTable, update *sourceTableUpdate) ([]JobTable, []uint) {
	desired = mergeSourceTables(existing, desired, update)
	normalized := make([]JobTable, 0, len(desired))
	seenSig := make(map[string]struct{}, len(desired))
	for _, item := range desired {
		item.ID = 0
		item.JobInstanceID = jobInstanceID
		sig := jobTableRowSignature(&item)
		if _, dup := seenSig[sig]; dup {
			continue
		}
		seenSig[sig] = struct{}{}
		normalized = append(normalized, item)
		if len(normalized) >= maxJobTablesPerJob {
			break
		}
	}

	existingBySig := make(map[string][]uint, len(existing))
	for i := range existing {
		sig := jobTableRowSignature(&existing[i])
		existingBySig[sig] = append(existingBySig[sig], existing[i].ID)
	}

	var toInsert []JobTable
	for _, item := range normalized {
		sig := jobTableRowSignature(&item)
		if ids := existingBySig[sig]; len(ids) > 0 {
			existingBySig[sig] = ids[1:]
			continue
		}
		toInsert = append(toInsert, item)
	}

	var toDeleteIDs []uint
	for _, ids := range existingBySig {
		toDeleteIDs = append(toDeleteIDs, ids...)
	}

	return toInsert, toDeleteIDs
}
