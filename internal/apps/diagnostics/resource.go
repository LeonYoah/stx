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

package diagnostics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

type DiagnosticResourceCode string

const (
	DiagnosticResourceErrorContext  DiagnosticResourceCode = "error_context"
	DiagnosticResourceProcessEvents DiagnosticResourceCode = "process_events"
	DiagnosticResourceAlertSnapshot DiagnosticResourceCode = "alert_snapshot"
	DiagnosticResourceConfig        DiagnosticResourceCode = "config_snapshot"
	DiagnosticResourceLogSample     DiagnosticResourceCode = "log_sample"
	DiagnosticResourceThreadCPU     DiagnosticResourceCode = "thread_cpu"
	DiagnosticResourceGCStat        DiagnosticResourceCode = "gc_stat"
	DiagnosticResourceVMInfo        DiagnosticResourceCode = "vm_info"
	DiagnosticResourceThreadDump    DiagnosticResourceCode = "thread_dump"
	DiagnosticResourceJVMDump       DiagnosticResourceCode = "jvm_dump"
)

type DiagnosticResourceDefinition struct {
	Code              DiagnosticResourceCode `json:"code"`
	Title             string                 `json:"title"`
	Description       string                 `json:"description"`
	StepCode          DiagnosticStepCode     `json:"step_code"`
	Risk              string                 `json:"risk"`
	Impact            string                 `json:"impact"`
	TimeoutSeconds    int                    `json:"timeout_seconds"`
	ExecutionLocation string                 `json:"execution_location"`
	ResultType        string                 `json:"result_type"`
	BundleAllowed     bool                   `json:"bundle_allowed"`
	AdminOnly         bool                   `json:"admin_only"`
	DefaultSelected   bool                   `json:"default_selected"`
}

type DiagnosticArtifact struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
}

type RunDiagnosticResourceRequest struct {
	ClusterID               uint                    `json:"cluster_id"`
	NodeScope               DiagnosticTaskNodeScope `json:"node_scope,omitempty"`
	SelectedNodeIDs         []uint                  `json:"selected_node_ids"`
	LookbackMinutes         int                     `json:"lookback_minutes,omitempty"`
	Summary                 string                  `json:"summary,omitempty"`
	JVMDumpMinFreeMB        int                     `json:"jvm_dump_min_free_mb,omitempty"`
	DurationSeconds         float64                 `json:"duration_seconds,omitempty"`
	Top                     int                     `json:"top,omitempty"`
	WithThreadDump          bool                    `json:"with_thread_dump,omitempty"`
	SortBy                  string                  `json:"sort_by,omitempty"`
	IntervalMS              int                     `json:"interval_ms,omitempty"`
	Count                   int                     `json:"count,omitempty"`
	IncludeSystemProperties bool                    `json:"include_system_properties,omitempty"`
	PodNames                []string                `json:"pod_names,omitempty"`
}

var diagnosticResourceDefinitions = []DiagnosticResourceDefinition{
	{Code: DiagnosticResourceErrorContext, Title: bilingualText("错误上下文", "Error Context"), Description: bilingualText("读取任务来源、错误组和巡检上下文。", "Read task source, error group, and inspection context."), StepCode: DiagnosticStepCodeCollectErrorContext, Risk: "R0", Impact: bilingualText("只读取 STX 已保存的数据。", "Reads data already stored by STX."), TimeoutSeconds: 30, ExecutionLocation: "control_plane", ResultType: "json", BundleAllowed: true, DefaultSelected: true},
	{Code: DiagnosticResourceProcessEvents, Title: bilingualText("进程事件", "Process Events"), Description: bilingualText("读取近期进程退出和自动拉起记录。", "Read recent process exits and automatic restart records."), StepCode: DiagnosticStepCodeCollectProcessEvents, Risk: "R0", Impact: bilingualText("只读取 STX 已保存的数据。", "Reads data already stored by STX."), TimeoutSeconds: 30, ExecutionLocation: "control_plane", ResultType: "json", BundleAllowed: true, DefaultSelected: true},
	{Code: DiagnosticResourceAlertSnapshot, Title: bilingualText("告警快照", "Alert Snapshot"), Description: bilingualText("读取相关告警和监控快照。", "Read related alerts and monitoring snapshots."), StepCode: DiagnosticStepCodeCollectAlertSnapshot, Risk: "R0", Impact: bilingualText("会读取监控接口，不修改集群。", "Reads monitoring endpoints without changing the cluster."), TimeoutSeconds: 60, ExecutionLocation: "control_plane", ResultType: "json", BundleAllowed: true, DefaultSelected: true},
	{Code: DiagnosticResourceConfig, Title: bilingualText("配置快照", "Configuration Snapshot"), Description: bilingualText("通过 Agent 只读读取节点 SeaTunnel 配置文件与目录清单。", "Read SeaTunnel configuration files and directory inventories via Agent (read-only)."), StepCode: DiagnosticStepCodeCollectConfigSnapshot, Risk: "R0", Impact: bilingualText("会通过 Agent 读取配置文件和目录清单。", "Uses the Agent to read configuration files and directory inventories."), TimeoutSeconds: 120, ExecutionLocation: "agent", ResultType: "files", BundleAllowed: true, DefaultSelected: true},
	{Code: DiagnosticResourceLogSample, Title: bilingualText("日志样本", "Log Sample"), Description: bilingualText("通过 Agent 只读读取指定时间窗口内的节点日志片段。", "Read node log excerpts within the requested time window via Agent (read-only)."), StepCode: DiagnosticStepCodeCollectLogSample, Risk: "R0", Impact: bilingualText("读取较大日志时会增加磁盘读取和网络传输。", "Reading large logs adds disk reads and network transfer."), TimeoutSeconds: 120, ExecutionLocation: "agent", ResultType: "files", BundleAllowed: true, DefaultSelected: true},
	{Code: DiagnosticResourceThreadCPU, Title: bilingualText("线程 CPU 热点", "Thread CPU Hotspots"), Description: bilingualText("读取 /proc/<pid>/task/*/stat 采样线程 CPU 热点；开启联动时会执行 jcmd <pid> Thread.print -l（回退 jstack -l）。", "Read /proc/<pid>/task/*/stat for thread CPU hotspots; runs jcmd <pid> Thread.print -l (fallback jstack -l) when correlated."), StepCode: DiagnosticStepCodeCollectThreadCPU, Risk: "R0", Impact: bilingualText("只读 /proc；开启线程栈关联时会执行 jcmd 或 jstack。", "Reads /proc only; enabling stack correlation runs jcmd or jstack."), TimeoutSeconds: 150, ExecutionLocation: "agent_or_k8s", ResultType: "json", BundleAllowed: true, DefaultSelected: false},
	{Code: DiagnosticResourceGCStat, Title: bilingualText("GC 连续采样", "GC Continuous Sampling"), Description: bilingualText("执行 jstat -gccause <pid> <interval> <count> 连续采样各代利用率、GC 次数与触发原因。", "Run jstat -gccause <pid> <interval> <count> to sample generation utilization, GC counts, and causes."), StepCode: DiagnosticStepCodeCollectGCStat, Risk: "R0", Impact: bilingualText("执行 jstat 只读采样，不修改目标 JVM。", "Runs read-only jstat sampling without modifying the target JVM."), TimeoutSeconds: 90, ExecutionLocation: "agent_or_k8s", ResultType: "json", BundleAllowed: true, DefaultSelected: false},
	{Code: DiagnosticResourceVMInfo, Title: bilingualText("JVM 运行参数", "JVM Runtime Information"), Description: bilingualText("执行 jcmd <pid> VM.version、VM.flags、VM.uptime、VM.command_line（可选 VM.system_properties）核对运行参数。", "Run jcmd <pid> VM.version, VM.flags, VM.uptime, VM.command_line (optional VM.system_properties)."), StepCode: DiagnosticStepCodeCollectVMInfo, Risk: "R0", Impact: bilingualText("执行 jcmd 只读查询，不修改目标 JVM。", "Runs read-only jcmd queries without modifying the target JVM."), TimeoutSeconds: 60, ExecutionLocation: "agent_or_k8s", ResultType: "json", BundleAllowed: true, DefaultSelected: false},
	{Code: DiagnosticResourceThreadDump, Title: bilingualText("线程快照", "Thread Dump"), Description: bilingualText("执行 jcmd <pid> Thread.print -l（回退 jstack -l <pid>）采集线程快照。", "Run jcmd <pid> Thread.print -l (fallback jstack -l <pid>) to capture thread dumps."), StepCode: DiagnosticStepCodeCollectThreadDump, Risk: "R1", Impact: bilingualText("可能短暂暂停目标 JVM 并增加主机负载。", "May briefly pause the target JVM and increase host load."), TimeoutSeconds: 120, ExecutionLocation: "agent", ResultType: "files", BundleAllowed: true, DefaultSelected: false},
	{Code: DiagnosticResourceJVMDump, Title: "JVM Dump", Description: bilingualText("执行 jcmd <pid> GC.heap_dump（回退 jmap -dump:live）生成堆转储。", "Run jcmd <pid> GC.heap_dump (fallback jmap -dump:live) to capture a heap dump."), StepCode: DiagnosticStepCodeCollectJVMDump, Risk: "R3", Impact: bilingualText("可能触发 Full GC、暂停目标 JVM，并产生较大的磁盘和网络开销。", "May trigger Full GC, pause the target JVM, and cause significant disk and network load."), TimeoutSeconds: 600, ExecutionLocation: "agent", ResultType: "files", BundleAllowed: true, AdminOnly: true},
}

func DefaultDiagnosticTaskOptions() DiagnosticTaskOptions {
	selected := make([]DiagnosticResourceCode, 0, len(diagnosticResourceDefinitions))
	for _, resource := range diagnosticResourceDefinitions {
		if resource.BundleAllowed && resource.DefaultSelected {
			selected = append(selected, resource.Code)
		}
	}
	return DiagnosticTaskOptions{
		IncludeThreadDump: false,
		IncludeJVMDump:    false,
		JVMDumpMinFreeMB:  2048,
		SelectedResources: selected,
	}.Normalize()
}

func ListDiagnosticResources() []DiagnosticResourceDefinition {
	items := make([]DiagnosticResourceDefinition, len(diagnosticResourceDefinitions))
	copy(items, diagnosticResourceDefinitions)
	return items
}

func GetDiagnosticResource(code DiagnosticResourceCode) (*DiagnosticResourceDefinition, error) {
	code = DiagnosticResourceCode(strings.TrimSpace(string(code)))
	for _, item := range diagnosticResourceDefinitions {
		if item.Code == code {
			copyItem := item
			return &copyItem, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrDiagnosticResourceNotFound, code)
}

func (s *Service) CreateDiagnosticResourceTask(ctx context.Context, code DiagnosticResourceCode, req *RunDiagnosticResourceRequest, createdBy uint, createdByName string, executionRequest DiagnosticExecutionRequest) (*DiagnosticTask, error) {
	resource, err := GetDiagnosticResource(code)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, fmt.Errorf("%w: request is required", ErrInvalidDiagnosticTaskRequest)
	}
	params := DiagnosticResourceParams{
		DurationSeconds: req.DurationSeconds,
		Top:             req.Top,
		WithThreadDump:  req.WithThreadDump,
		SortBy:          req.SortBy,
		IntervalMS:      req.IntervalMS,
		Count:           req.Count,
	}
	if err := validateDiagnosticResourceParams(resource.Code, params); err != nil {
		return nil, err
	}
	params.IncludeSystemProperties = req.IncludeSystemProperties
	options := DiagnosticTaskOptions{
		SelectedResources: []DiagnosticResourceCode{resource.Code},
		ResourceOnly:      true,
		JVMDumpMinFreeMB:  req.JVMDumpMinFreeMB,
		ResourceParams:    params,
	}.Normalize()
	taskRequest := &CreateDiagnosticTaskRequest{
		ClusterID:        req.ClusterID,
		TriggerSource:    DiagnosticTaskSourceManual,
		NodeScope:        req.NodeScope,
		SelectedNodeIDs:  req.SelectedNodeIDs,
		SelectedPodNames: normalizeDiagnosticPodNames(req.PodNames),
		Options:          options,
		LookbackMinutes:  req.LookbackMinutes,
		Summary:          req.Summary,
		AutoStart:        true,
	}
	executionRequest.OperationID = "diagnostics.resource.run"
	return s.CreateDiagnosticTaskWithExecution(ctx, taskRequest, createdBy, createdByName, executionRequest)
}

func (s *Service) ListDiagnosticTaskArtifacts(ctx context.Context, actor executionapp.Actor, taskID uint) ([]DiagnosticArtifact, error) {
	task, err := s.GetDiagnosticTaskForActor(ctx, actor, taskID)
	if err != nil {
		return nil, err
	}
	root := strings.TrimSpace(task.BundleDir)
	if root == "" {
		return []DiagnosticArtifact{}, nil
	}
	items := make([]DiagnosticArtifact, 0)
	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		relativePath, relErr := filepath.Rel(root, path)
		if relErr != nil || relativePath == "." || strings.HasPrefix(relativePath, "..") {
			return relErr
		}
		checksum := ""
		if info.Size() <= 64*1024*1024 {
			var checksumErr error
			checksum, checksumErr = fileSHA256(path)
			if checksumErr != nil {
				return checksumErr
			}
		}
		items = append(items, DiagnosticArtifact{
			Path:      filepath.ToSlash(relativePath),
			Name:      info.Name(),
			Size:      info.Size(),
			SHA256:    checksum,
			MediaType: diagnosticArtifactMediaType(path),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	return items, nil
}

func normalizeDiagnosticResourceCodes(values []DiagnosticResourceCode) []DiagnosticResourceCode {
	if len(values) == 0 {
		return nil
	}
	result := make([]DiagnosticResourceCode, 0, len(values))
	seen := make(map[DiagnosticResourceCode]struct{}, len(values))
	for _, value := range values {
		code := DiagnosticResourceCode(strings.TrimSpace(string(value)))
		if code == "" {
			continue
		}
		if _, exists := seen[code]; exists {
			continue
		}
		seen[code] = struct{}{}
		result = append(result, code)
	}
	return result
}

func containsDiagnosticResource(values []DiagnosticResourceCode, target DiagnosticResourceCode) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func diagnosticResourceForStep(code DiagnosticStepCode) (DiagnosticResourceCode, bool) {
	for _, item := range diagnosticResourceDefinitions {
		if item.StepCode == code {
			return item.Code, true
		}
	}
	return "", false
}

func validateDiagnosticResourceParams(code DiagnosticResourceCode, params DiagnosticResourceParams) error {
	normalized := params.Normalize()
	if params.SortBy != "" && params.SortBy != "cpu_percent" && params.SortBy != "cpu_time" {
		return fmt.Errorf("%w: sort_by must be cpu_percent or cpu_time", ErrInvalidDiagnosticTaskRequest)
	}
	switch code {
	case DiagnosticResourceThreadCPU:
		if params.DurationSeconds < 0 || (params.DurationSeconds != 0 && params.DurationSeconds < 0.1) || params.DurationSeconds > 10 {
			return fmt.Errorf("%w: duration_seconds must be between 0.1 and 10", ErrInvalidDiagnosticTaskRequest)
		}
		if params.Top < 0 || params.Top > 100 {
			return fmt.Errorf("%w: top must be between 1 and 100 when provided", ErrInvalidDiagnosticTaskRequest)
		}
	case DiagnosticResourceGCStat:
		if params.IntervalMS < 0 || (params.IntervalMS != 0 && params.IntervalMS < 500) {
			return fmt.Errorf("%w: interval_ms must be at least 500", ErrInvalidDiagnosticTaskRequest)
		}
		if params.Count < 0 || params.Count > 30 {
			return fmt.Errorf("%w: count must be between 1 and 30 when provided", ErrInvalidDiagnosticTaskRequest)
		}
		if int64(normalized.IntervalMS)*int64(normalized.Count) > 60000 {
			return fmt.Errorf("%w: interval_ms * count must not exceed 60000", ErrInvalidDiagnosticTaskRequest)
		}
	}
	return nil
}

func validateDiagnosticResourceSelection(options DiagnosticTaskOptions) error {
	if options.ResourceParams.SortBy != "" && options.ResourceParams.SortBy != "cpu_percent" && options.ResourceParams.SortBy != "cpu_time" {
		return fmt.Errorf("%w: sort_by must be cpu_percent or cpu_time", ErrInvalidDiagnosticTaskRequest)
	}
	selectedResources := normalizeDiagnosticResourceCodes(options.SelectedResources)
	for _, code := range selectedResources {
		if _, err := GetDiagnosticResource(code); err != nil {
			return fmt.Errorf("%w: selected resource %q is unknown", ErrInvalidDiagnosticTaskRequest, code)
		}
		if err := validateDiagnosticResourceParams(code, options.ResourceParams); err != nil {
			return err
		}
	}
	if options.ResourceOnly && len(selectedResources) != 1 {
		return fmt.Errorf("%w: resource-only task requires exactly one selected resource", ErrInvalidDiagnosticTaskRequest)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func diagnosticArtifactMediaType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return "application/json"
	case ".html":
		return "text/html"
	case ".log", ".txt", ".yaml", ".yml", ".conf":
		return "text/plain"
	case ".hprof":
		return "application/octet-stream"
	default:
		return "application/octet-stream"
	}
}
