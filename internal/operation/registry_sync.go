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

package operation

import (
	"fmt"
	"strings"
)

func syncOperationSpecs() []OperationSpec {
	var specs []OperationSpec

	taskIDInput := []InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Sync task ID"}}
	analysisIDInput := []InputSpec{{Name: "analysisId", Location: InputPath, Required: true, Description: "Background analysis ID"}}
	jobIDInput := []InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"}}
	variableIDInput := []InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Global variable ID"}}
	versionIDInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Sync task ID"},
		{Name: "versionId", Location: InputPath, Required: true, Description: "Task version ID"},
	}

	taskPaginationInputs := []InputSpec{
		{Name: "page", Location: InputQuery, Required: false, Description: "Page number starting from 1"},
		{Name: "page_size", Location: InputQuery, Required: false, Description: "Number of items per page"},
		{Name: "keyword", Location: InputQuery, Required: false, Description: "Search keyword for task name, folder, owner, cron, or indexed table name"},
		{Name: "folder_id", Location: InputQuery, Required: false, Description: "Filter by ancestor folder ID"},
		{Name: "environment", Location: InputQuery, Required: false, Description: "Filter by cluster environment (prod/test/dev/unset)"},
		{Name: "cluster_id", Location: InputQuery, Required: false, Description: "Filter by cluster ID (0 for unbound)"},
		{Name: "type", Location: InputQuery, Required: false, Description: "Filter by task type (folder/file)"},
		{Name: "mode", Location: InputQuery, Required: false, Description: "Filter by task mode (batch/streaming)"},
		{Name: "status", Location: InputQuery, Required: false, Description: "Filter by task status"},
		{Name: "publish_status", Location: InputQuery, Required: false, Description: "Filter by publish bucket (draft/dirty/published)"},
		{Name: "schedule_state", Location: InputQuery, Required: false, Description: "Filter by schedule state (builtin_on/builtin_off/dolphin/none)"},
		{Name: "ids", Location: InputQuery, Required: false, Description: "Comma-separated task IDs"},
		{Name: "lite", Location: InputQuery, Required: false, Description: "Set to 1 to omit full task content and definition payload"},
		{Name: "with_counts", Location: InputQuery, Required: false, Description: "Set to 1 to include publish_counts over the full matching set"},
	}

	jobPaginationInputs := []InputSpec{
		{Name: "page", Location: InputQuery, Required: false, Description: "Page number starting from 1"},
		{Name: "page_size", Location: InputQuery, Required: false, Description: "Number of items per page"},
		{Name: "task_id", Location: InputQuery, Required: false, Description: "Filter by sync task ID"},
		{Name: "status", Location: InputQuery, Required: false, Description: "Filter by raw job status, comma-separated (running,failed,canceled,success,...)"},
		{Name: "status_group", Location: InputQuery, Required: false, Description: "Filter by status group, comma-separated: running|failed|pending|stopping|canceled|finished"},
		{Name: "mode", Location: InputQuery, Required: false, Description: "Filter by job mode: streaming|batch"},
		{Name: "source", Location: InputQuery, Required: false, Description: "Filter by job source: stx (submitted by STX) | external (discovered on the cluster)"},
		{Name: "environment", Location: InputQuery, Required: false, Description: "Filter by cluster environment: prod|test|dev|unset"},
		{Name: "cluster_id", Location: InputQuery, Required: false, Description: "Filter by cluster ID"},
		{Name: "keyword", Location: InputQuery, Required: false, Description: "Job, task, or sink/source table name (fuzzy), engine job ID or platform job ID (exact)"},
		{Name: "sink_table", Flag: "sink-table", Aliases: []string{"sink_table"}, Location: InputQuery, Required: false, Description: "Filter by sink table name or path (fuzzy)"},
		{Name: "source_table", Flag: "source-table", Aliases: []string{"source_table"}, Location: InputQuery, Required: false, Description: "Filter by source table name or path (fuzzy)"},
		{Name: "exclude_run_type", Location: InputQuery, Required: false, Description: "Comma-separated run types to exclude, e.g. preview"},
		{Name: "sort", Location: InputQuery, Required: false, Description: "Sort: attention|started_at|created_at|finished_at|duration|read_total|write_total|read_rate|write_rate (rate aliases write_rate; default created_at desc)"},
		{Name: "order", Location: InputQuery, Required: false, Description: "Sort order: asc|desc (default desc)"},
		{Name: "with_counts", Location: InputQuery, Required: false, Description: "Set to 1 to include per-status-group counts"},
		{Name: "with_live", Location: InputQuery, Required: false, Description: "Set to 1 to include task names and live read/write rates, totals, and logical table count"},
		{Name: "range", Location: InputQuery, Required: false, Description: "Active-in window preset: 15m|1h|6h|24h|7d; matches jobs that ran during the window (running jobs always match)"},
		{Name: "start", Location: InputQuery, Required: false, Description: "Custom active window start: RFC3339 or unix seconds/milliseconds; with end overrides range"},
		{Name: "end", Location: InputQuery, Required: false, Description: "Custom active window end: RFC3339 or unix seconds/milliseconds"},
	}

	jobSparklineInputs := []InputSpec{
		{Name: "ids", Location: InputQuery, Required: true, Description: "Comma-separated job instance IDs (max 100); IDs you cannot view are ignored"},
		{Name: "range", Location: InputQuery, Required: false, Description: "Time range: 15m|1h|6h|24h|7d|30d|90d|1y (default 1h)"},
		{Name: "metric", Location: InputQuery, Required: false, Description: "write (default) or read"},
	}

	jobWaitInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "timeout", Location: InputQuery, Required: false, Description: "Server long-poll wait timeout in seconds (default 25, max 30)"},
		{Name: "since_status", Location: InputQuery, Required: false, Description: "Last observed job status"},
		{Name: "since_updated_at", Location: InputQuery, Required: false, Description: "Last observed job updated_at timestamp"},
	}

	jobLogsInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "tail_lines", Flag: "tail-lines", Aliases: []string{"tail_lines"}, Location: InputQuery, Required: false, Description: "Tail line count for Kubernetes pods (default 2000, max 10000)"},
		{Name: "role", Location: InputQuery, Required: false, Description: "Pod role filter for Kubernetes jobs: master or worker"},
		{Name: "pod", Location: InputQuery, Required: false, Description: "Specific pod name for Kubernetes jobs"},
		{Name: "level", Location: InputQuery, Required: false, Description: "Filter logs by level (DEBUG/INFO/WARN/ERROR)"},
		{Name: "keyword", Location: InputQuery, Required: false, Description: "Filter logs by keyword"},
		{Name: "offset", Location: InputQuery, Required: false, Description: "Offset token for incremental reading"},
		{Name: "limit_bytes", Flag: "limit-bytes", Aliases: []string{"limit_bytes"}, Location: InputQuery, Required: false, Description: "Maximum bytes to return"},
	}

	jobLogsDownloadInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "role", Location: InputQuery, Required: false, Description: "Optional pod role filter: master or worker"},
		{Name: "pod", Location: InputQuery, Required: false, Description: "Optional specific pod name"},
	}

	realtimeInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "window_ms", Location: InputQuery, Required: false, Description: "Realtime window in milliseconds (default 180000, max 600000)"},
	}
	timeseriesInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "range", Location: InputQuery, Required: false, Description: "Time range: 15m|1h|6h|24h|7d|30d|90d|1y (default 1h); ignored when start is set"},
		{Name: "start", Location: InputQuery, Required: false, Description: "Custom window start: RFC3339 or unix seconds/milliseconds; overrides range"},
		{Name: "end", Location: InputQuery, Required: false, Description: "Custom window end (default now): RFC3339 or unix seconds/milliseconds; span at most 366 days"},
		{Name: "step", Location: InputQuery, Required: false, Description: "Step in seconds (0 = auto from range or window)"},
		{Name: "metrics", Location: InputQuery, Required: false, Description: "Comma-separated metric keys: throughput,rows,cdc_delay,checkpoint,busy,backpressure,table"},
	}

	jobEventInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "types", Location: InputQuery, Required: false, Description: "Comma-separated event types, e.g. JOB_STATUS,SCHEMA_CHANGE_ADD_COLUMN"},
		{Name: "page", Location: InputQuery, Required: false, Description: "Page number starting from 1"},
		{Name: "page_size", Location: InputQuery, Required: false, Description: "Number of items per page (max 200)"},
	}
	eventChannelInputs := []InputSpec{{Name: "cluster_id", Location: InputPath, Required: true, Description: "Cluster ID"}}

	metadataInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "pipeline_id", Flag: "pipeline-id", Aliases: []string{"pipeline_id"}, Location: InputQuery, Description: "Runtime pipeline ID"},
		{Name: "checkpoint_id", Flag: "checkpoint-id", Aliases: []string{"checkpoint_id"}, Location: InputQuery, Description: "Completed checkpoint ID (requires pipeline-id)"},
		{Name: "source_index", Flag: "source-index", Aliases: []string{"source_index"}, Location: InputQuery, Description: "Zero-based submitted source index"},
	}
	checkpointInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "pipeline_id", Location: InputQuery, Required: false, Description: "Filter by pipeline ID"},
		{Name: "limit", Location: InputQuery, Required: false, Description: "Maximum number of checkpoint records"},
		{Name: "status", Location: InputQuery, Required: false, Description: "Filter by checkpoint status"},
	}

	previewSnapshotInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Job instance ID"},
		{Name: "table_path", Location: InputQuery, Required: false, Description: "Table path for preview table"},
	}

	variablePaginationInputs := []InputSpec{
		{Name: "env", Location: InputQuery, Description: "Filter shared values by dev, test, prod or common"},
		{Name: "page", Location: InputQuery, Required: false, Description: "Page number starting from 1"},
		{Name: "page_size", Location: InputQuery, Required: false, Description: "Number of items per page"},
		{Name: "keyword", Location: InputQuery, Required: false, Description: "Search keyword for variable key or remark"},
	}

	specs = append(specs,
		syncOp("sync.bundle.export", []string{"sync", "bundle", "export"}, "Export task bundle", "POST", "/api/v1/sync/bundles/export", RiskR0, "", nil, "stx sync bundle export --ids 42 -o tasks.json", false, false),
		syncOp("sync.bundle.preflight", []string{"sync", "bundle", "preflight"}, "Preview task bundle import", "POST", "/api/v1/sync/bundles/preflight", RiskR0, "", nil, "stx sync bundle preflight -f tasks.json --cluster 2", false, false),
		syncOp("sync.bundle.import", []string{"sync", "bundle", "import"}, "Import task bundle as drafts", "POST", "/api/v1/sync/bundles/import", RiskR1, "导入任务草稿，覆盖会追加版本。", syncWriteInputs(false, nil), "stx sync bundle import -f tasks.json --cluster 2 --conflict rename --confirm", false, false),
		syncOp("sync.tree", []string{"sync", "tree"}, "Get sync workspace task tree", "GET", "/api/v1/sync/tree", RiskR0, "", nil, "stx sync tree", true, false),
		syncOp("sync.task.list", []string{"sync", "task", "list"}, "List sync tasks", "GET", "/api/v1/sync/tasks", RiskR0, "", taskPaginationInputs, "stx sync task list --cluster_id 1", true, false),
		syncOp("sync.task.batch", []string{"sync", "task", "batch"}, "Run batch management actions on sync tasks", "POST", "/api/v1/sync/tasks/batch", RiskR2, "批量变更同步任务的目标集群、发布状态、启动运行、内置定时开关、目录归属或删除任务。", syncWriteInputs(true, nil), "stx sync task batch --action publish --ids 1,2 --confirm", false, false),
		syncOp("sync.task.get", []string{"sync", "task", "get"}, "Get one sync task", "GET", "/api/v1/sync/tasks/:id", RiskR0, "", taskIDInput, "stx sync task get 1", true, false),
		syncOp("sync.task.create", []string{"sync", "task", "create"}, "Create a sync task or folder", "POST", "/api/v1/sync/tasks", RiskR1, "创建同步任务或目录节点。", syncWriteInputs(false, nil), "stx sync task create --name my-task --confirm", false, false),
		syncOp("sync.task.update", []string{"sync", "task", "update"}, "Update a sync task", "PUT", "/api/v1/sync/tasks/:id", RiskR1, "更新同步任务的基础信息或配置内容。", syncWriteInputs(false, taskIDInput), "stx sync task update 1 --confirm", false, false),
		syncOp("sync.task.permissions.get", []string{"sync", "task", "permissions", "get"}, "Get sync task sharing permissions", "GET", "/api/v1/sync/tasks/:id/permissions", RiskR0, "", taskIDInput, "stx sync task permissions get 1", false, false),
		syncOp("sync.task.permissions.update", []string{"sync", "task", "permissions", "update"}, "Update sync task sharing permissions", "PUT", "/api/v1/sync/tasks/:id/permissions", RiskR1, "修改任务共享级别（private/public_readonly/public_editable）和协作者列表，不会修改任务正文，也不会发布新版本。", syncWriteInputs(true, taskIDInput), "stx sync task permissions update 1 --access-level public_editable --confirm", false, false),
		syncOp("sync.task.alert.get", []string{"sync", "task", "alert", "get"}, "Get the job alert configuration of a sync task", "GET", "/api/v1/sync/tasks/:id/alert", RiskR0, "", taskIDInput, "stx sync task alert get 1", true, false),
		syncOp("sync.task.alert.set", []string{"sync", "task", "alert", "set"}, "Create or update the job alert configuration of a sync task", "PUT", "/api/v1/sync/tasks/:id/alert", RiskR1, "修改该任务的作业告警配置，保存后立即生效（不需要重新发布）。", syncWriteInputs(true, taskIDInput), "stx sync task alert set 1 --rules sync_job_failed --channel 2 --confirm", false, false),
		syncOp("sync.task.alert.delete", nil, "Delete the job alert configuration of a sync task", "DELETE", "/api/v1/sync/tasks/:id/alert", RiskR1, "删除该任务的作业告警配置，之后不再产生新告警，正在告警中的阶段会被关闭。", syncWriteInputs(false, taskIDInput), "", false, false),
		syncOp("sync.task.delete", nil, "Delete a sync task", "DELETE", "/api/v1/sync/tasks/:id", RiskR2, "删除同步任务及其历史版本，删除后不可恢复。", syncWriteInputs(false, taskIDInput), "", false, false),
		syncOp("sync.task.publish", []string{"sync", "task", "publish"}, "Publish a sync task version", "POST", "/api/v1/sync/tasks/:id/publish", RiskR1, "将当前任务配置冻结发布为一个新的历史版本。", syncWriteInputs(false, taskIDInput), "stx sync task publish 1 --confirm", false, false),
	)

	specs = append(specs,
		syncOp("sync.task.version.list", []string{"sync", "task", "version", "list"}, "List historical versions of a sync task", "GET", "/api/v1/sync/tasks/:id/versions", RiskR0, "", taskIDInput, "stx sync task version list 1", true, false),
		syncOp("sync.task.version.rollback", []string{"sync", "task", "version", "rollback"}, "Rollback a sync task to a historical version", "POST", "/api/v1/sync/tasks/:id/versions/:versionId/rollback", RiskR1, "将任务当前草稿内容回滚至指定历史版本。", syncWriteInputs(false, versionIDInputs), "stx sync task version rollback 1 2 --confirm", false, false),
		syncOp("sync.task.version.delete", nil, "Delete a historical version of a sync task", "DELETE", "/api/v1/sync/tasks/:id/versions/:versionId", RiskR2, "删除指定的任务历史版本，不可撤回。", syncWriteInputs(false, versionIDInputs), "", false, false),
	)

	specs = append(specs,
		syncOp("sync.task.validate", []string{"sync", "task", "validate"}, "Validate a sync task configuration", "POST", "/api/v1/sync/tasks/:id/validate", RiskR0, "", taskIDInput, "stx sync task validate 1", false, false),
		syncOp("sync.task.test-connections", []string{"sync", "task", "test-connections"}, "Test data source connections in a sync task", "POST", "/api/v1/sync/tasks/:id/test-connections", RiskR0, "", taskIDInput, "stx sync task test-connections 1", false, false),
		syncOp("sync.task.connection-test.start", []string{"sync", "task", "connection-test", "start"}, "Start a background connection test for a sync task", "POST", "/api/v1/sync/tasks/:id/connection-tests", RiskR0, "", taskIDInput, "stx sync task connection-test start 1", true, true),
		syncOp("sync.analysis.get", []string{"sync", "analysis", "get"}, "Get background analysis progress and result (connection test, DAG, SaveMode preview)", "GET", "/api/v1/sync/analyses/:analysisId", RiskR0, "", analysisIDInput, "stx sync analysis get 3f2a9c", true, false),
		syncOp("sync.analysis.cancel", []string{"sync", "analysis", "cancel"}, "Cancel a running background analysis", "POST", "/api/v1/sync/analyses/:analysisId/cancel", RiskR0, "", analysisIDInput, "stx sync analysis cancel 3f2a9c", true, false),
		syncOp("sync.task.dag-analysis.start", []string{"sync", "task", "dag-analysis", "start"}, "Start a background DAG analysis for a sync task", "POST", "/api/v1/sync/tasks/:id/dag-analyses", RiskR0, "", taskIDInput, "stx sync task dag-analysis start 1", true, true),
		syncOp("sync.task.sink-savemode-analysis.start", []string{"sync", "task", "sink-savemode-analysis", "start"}, "Start a background sink SaveMode preview for a sync task", "POST", "/api/v1/sync/tasks/:id/sink-savemode-analyses", RiskR0, "", append(append([]InputSpec{}, taskIDInput...), InputSpec{Name: "cluster_id", Type: "int", Location: InputBody, Required: true, Description: "Cluster ID used to resolve the config tool"}, InputSpec{Name: "sink_index", Type: "int", Location: InputBody, Required: false, Description: "Sink index to preview"}), "stx sync task sink-savemode-analysis start 1 --cluster-id 1", true, true),
		syncOp("sync.task.dag", []string{"sync", "task", "dag"}, "Get DAG graph for a sync task", "POST", "/api/v1/sync/tasks/:id/dag", RiskR0, "", taskIDInput, "stx sync task dag 1", false, false),
		syncOp("sync.task.preview", []string{"sync", "task", "preview"}, "Start a preview sampling session for a sync task", "POST", "/api/v1/sync/tasks/:id/preview", RiskR1, "启动一次轻量数据抽样预览会话，消耗短暂的引擎计算资源。", syncWriteInputs(false, taskIDInput), "stx sync task preview 1 --confirm", false, true),
		syncOp("sync.task.preview-savemode", []string{"sync", "task", "preview-savemode"}, "Preview sink SaveMode SQL and actions for a sync task", "POST", "/api/v1/sync/tasks/:id/preview/sink-savemode", RiskR0, "", taskIDInput, "stx sync task preview-savemode 1", false, false),
		syncOp("sync.task.submit", []string{"sync", "task", "submit"}, "Submit a sync task to execute on the cluster", "POST", "/api/v1/sync/tasks/:id/submit", RiskR2, "提交分布式 SeaTunnel 作业运行，占用集群 Worker 槽位与资源。", syncWriteInputs(false, taskIDInput), "stx sync task submit 1 --confirm", false, true),
		syncOp("sync.task.dolphin.status", []string{"sync", "task", "dolphin", "status"}, "Get DolphinScheduler binding status for a sync task", "GET", "/api/v1/sync/tasks/:id/dolphin", RiskR0, "", taskIDInput, "stx sync task dolphin status 1", true, false),
		syncOp("sync.task.dolphin.script", []string{"sync", "task", "dolphin", "script"}, "Generate a DolphinScheduler SHELL node script for a sync task", "GET", "/api/v1/sync/tasks/:id/dolphin/script", RiskR0, "", append(append([]InputSpec{}, taskIDInput...), InputSpec{Name: "worker_group", Location: InputQuery, Required: false, Description: "Dolphin worker group"}, InputSpec{Name: "environment", Location: InputQuery, Required: false, Description: "Dolphin worker environment name"}), "stx sync task dolphin script 1", true, false),
		syncOp("sync.task.dolphin.push", []string{"sync", "task", "dolphin", "push"}, "Push a sync task into DolphinScheduler", "POST", "/api/v1/sync/tasks/:id/dolphin/push", RiskR2, "向 DolphinScheduler 创建或更新 SHELL 节点，已上线工作流会先下线再写入。", syncWriteInputs(true, taskIDInput), "stx sync task dolphin push 1 --confirm", false, false),
		syncOp("sync.task.dolphin.unbind", nil, "Unbind a sync task from DolphinScheduler", "POST", "/api/v1/sync/tasks/:id/dolphin/unbind", RiskR1, "仅删除 STX 侧绑定，不会修改 Dolphin 节点，也不会吊销管理员签发的登录令牌。", syncWriteInputs(false, taskIDInput), "", false, false),
	)

	specs = append(specs,
		syncOp("sync.job.list", []string{"sync", "job", "list"}, "List SeaTunnel job instances", "GET", "/api/v1/sync/jobs", RiskR0, "", jobPaginationInputs, "stx sync job list --status_group failed --cluster_id 1 --with_live 1", true, false),
		syncOp("sync.job.sparklines", []string{"sync", "job", "sparklines"}, "Get recent read/write rate sparklines for many SeaTunnel jobs in one call", "GET", "/api/v1/sync/jobs/sparklines", RiskR0, "", jobSparklineInputs, "stx sync job sparklines --ids 1,2,3 --range 1h", true, false),
		syncOp("sync.job.get", []string{"sync", "job", "get"}, "Get one SeaTunnel job instance", "GET", "/api/v1/sync/jobs/:id", RiskR0, "", jobIDInput, "stx sync job get 1", true, false),
		syncWaitOp("sync.job.wait", nil, "Long-poll wait for a SeaTunnel job status change or terminal state", "/api/v1/sync/jobs/:id/wait", jobWaitInputs, "stx sync job get 1"),
		syncOp("sync.job.logs", []string{"sync", "job", "logs"}, "Get SeaTunnel job execution logs", "GET", "/api/v1/sync/jobs/:id/logs", RiskR0, "", jobLogsInputs, "stx sync job logs 1 --offset 0 --limit-bytes 65536", true, false),
		syncDownloadOp("sync.job.logs.download", []string{"sync", "job", "logs-download"}, "Download full SeaTunnel job or pod logs", "/api/v1/sync/jobs/:id/logs/download", jobLogsDownloadInputs, "stx sync job logs-download 1 --role master --file ./stx-job-1-master.log"),
		syncOp("sync.job.events", []string{"sync", "job", "events"}, "List engine events (status, schema change, CDC delay) of a SeaTunnel job", "GET", "/api/v1/sync/jobs/:id/events", RiskR0, "", jobEventInputs, "stx sync job events 1 --types JOB_STATUS", true, false),
		syncOp("sync.job.k8s-events", []string{"sync", "job", "k8s-events"}, "List Kubernetes Job/Pod scheduling events for an Application job", "GET", "/api/v1/sync/jobs/:id/k8s-events", RiskR0, "", jobIDInput, "stx sync job k8s-events 1", true, false),
		syncOp("sync.job.realtime", []string{"sync", "job", "realtime"}, "Get realtime busyness, backpressure and bottleneck hints for a running SeaTunnel 3.x job", "GET", "/api/v1/sync/jobs/:id/realtime", RiskR0, "", realtimeInputs, "stx sync job realtime 1 --window_ms 180000", true, false),
		syncOp("sync.job.source-metadata", []string{"sync", "job", "source-metadata"}, "Read source metadata recorded in completed checkpoints", "GET", "/api/v1/sync/jobs/:id/source-metadata", RiskR0, "", metadataInputs, "stx sync job source-metadata 1 --pipeline-id 1 --source-index 0", true, false),
		syncOp("sync.job.plan-dag", []string{"sync", "job", "plan-dag"}, "Get table schemas and save-mode plans derived from a job's submitted config", "GET", "/api/v1/sync/jobs/:id/plan-dag", RiskR0, "", jobIDInput, "stx sync job plan-dag 1", true, false),
		syncOp("sync.job.timeseries", []string{"sync", "job", "timeseries"}, "Query metric timeseries for a SeaTunnel job (throughput, rows, CDC delay, checkpoint, busy, backpressure, per-table)", "GET", "/api/v1/sync/jobs/:id/timeseries", RiskR0, "", timeseriesInputs, "stx sync job timeseries 1 --start 2026-11-14T12:00:00Z --end 2026-11-14T13:00:00Z", true, false),
		syncOp("sync.job.checkpoint", []string{"sync", "job", "checkpoint"}, "Get checkpoint snapshot and metrics for a SeaTunnel job", "GET", "/api/v1/sync/jobs/:id/checkpoint", RiskR0, "", checkpointInputs, "stx sync job checkpoint 1", true, false),
		syncOp("sync.job.preview", []string{"sync", "job", "preview"}, "Get preview data snapshot for a SeaTunnel job", "GET", "/api/v1/sync/jobs/:id/preview", RiskR0, "", previewSnapshotInputs, "stx sync job preview 1", true, false),
		syncOp("sync.job.cancel", []string{"sync", "job", "cancel"}, "Cancel a running SeaTunnel job", "POST", "/api/v1/sync/jobs/:id/cancel", RiskR2, "终止集群中正在运行的作业，可指定 --savepoint 保存当前状态。", syncWriteInputs(false, jobIDInput), "stx sync job cancel 1 --confirm", false, false),
		syncOp("sync.job.force-stop", []string{"sync", "job", "force-stop"}, "Force a job into canceled", "POST", "/api/v1/sync/jobs/:id/force-stop", RiskR2, "尽力向引擎发送停止后，不等确认直接把作业标记为已取消；引擎上的作业可能仍在运行，需要到集群确认。", syncWriteInputs(false, jobIDInput), "stx sync job force-stop 1 --confirm", false, false),
		syncOp("sync.job.cancel-by-ref", []string{"sync", "job", "cancel-by-ref"}, "Cancel a SeaTunnel job by external scheduler reference", "POST", "/api/v1/sync/jobs/cancel-by-ref", RiskR2, "按外部调度引用停止作业；接管序号不匹配时忽略。", syncWriteInputs(true, nil), "stx sync job cancel-by-ref --confirm", false, false),
		syncOp("sync.job.delete", nil, "Delete finished job instances", "POST", "/api/v1/sync/jobs/batch-delete", RiskR1, "删除已结束作业实例的数据库记录（含引擎事件与预览数据），不可恢复；运行中的作业会被跳过，不删除 Agent 本地日志。", syncWriteInputs(true, nil), "", false, false),
		syncOp("sync.job-cleanup.get", []string{"sync", "job-cleanup", "get"}, "Get job instance cleanup settings", "GET", "/api/v1/sync/job-cleanup-settings", RiskR0, "", nil, "stx sync job-cleanup get", true, false),
		syncOp("sync.job-cleanup.set", []string{"sync", "job-cleanup", "set"}, "Update job instance cleanup settings", "PUT", "/api/v1/sync/job-cleanup-settings", RiskR1, "修改作业实例清理设置会改变后续自动清理作业历史的保留策略；开启后已结束的作业实例会按保留规则被永久删除。", syncWriteInputs(true, nil), "stx sync job-cleanup set --request-file job-cleanup.json --confirm", true, false),
		syncOp("sync.job-cleanup.run", []string{"sync", "job-cleanup", "run"}, "Run or dry-run job instance cleanup now", "POST", "/api/v1/sync/job-cleanup/run", RiskR1, "立即按当前清理规则永久删除已结束作业实例的数据库记录；dry_run=true 时只统计不删除。", syncWriteInputs(true, nil), "stx sync job-cleanup run --request-file dry-run.json --confirm", true, false),
		syncOp("sync.job.recover", []string{"sync", "job", "recover"}, "Recover a stopped or failed job from checkpoint or savepoint", "POST", "/api/v1/sync/jobs/:id/recover", RiskR2, "从最后 Checkpoint 或 Savepoint 恢复作业，重新提交至集群运行。", append(syncWriteInputs(false, jobIDInput), InputSpec{Name: "restore_mode", Type: "string", Location: InputBody, Required: false, Description: "Optional restore mode: auto (default), checkpoint, or savepoint"}), "stx sync job recover 1 --confirm", false, true),
	)

	specs = append(specs,
		syncOp("sync.event-channel.get", []string{"sync", "event-channel", "get"}, "Get the SeaTunnel event report channel status of a cluster", "GET", "/api/v1/sync/event-channels/:cluster_id", RiskR0, "", eventChannelInputs, "stx sync event-channel get 1", true, false),
		syncOp("sync.event-channel.update", []string{"sync", "event-channel", "update"}, "Enable, disable or rotate the SeaTunnel event report channel of a cluster", "PUT", "/api/v1/sync/event-channels/:cluster_id", RiskR2, "会修改该集群全部节点的 seatunnel.yaml（event-report-http），需滚动重启集群后生效。", syncWriteInputs(true, eventChannelInputs), "stx sync event-channel update 1 --enabled=true --confirm", false, false),
	)

	specs = append(specs,
		syncOp("sync.variable.list", []string{"sync", "variable", "list"}, "List shared variables", "GET", "/api/v1/sync/global-variables", RiskR0, "", variablePaginationInputs, "stx sync variable list", true, false),
		syncOp("sync.variable.replace", []string{"sync", "variable", "replace"}, "Replace shared variable values atomically", "POST", "/api/v1/sync/global-variables/replace", RiskR1, "保存共享变量，转换配置方式会替换原值。", syncWriteInputs(false, nil), "stx sync variable replace --request-file values.json --confirm", false, false),
		syncOp("sync.variable.create", []string{"sync", "variable", "create"}, "Create a shared variable", "POST", "/api/v1/sync/global-variables", RiskR1, "创建共享变量，供所有同步任务引用。", syncWriteInputs(false, nil), "stx sync variable create --confirm", false, false),
		syncOp("sync.variable.update", []string{"sync", "variable", "update"}, "Update a shared variable", "PUT", "/api/v1/sync/global-variables/:id", RiskR1, "更新共享变量值，会影响后续引用该变量的任务运行。", syncWriteInputs(false, variableIDInput), "stx sync variable update 1 --confirm", false, false),
		syncOp("sync.variable.delete", nil, "Delete a shared variable", "DELETE", "/api/v1/sync/global-variables/:id", RiskR1, "删除共享变量，引用该变量的任务可能解析失败。", syncWriteInputs(false, variableIDInput), "", false, false),
	)

	connectionIDInput := []InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Scheduler connection ID"}}
	connectionProjectInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Scheduler connection ID"},
		{Name: "projectCode", Location: InputPath, Required: true, Description: "DolphinScheduler project code"},
	}
	connectionWorkflowInputs := []InputSpec{
		{Name: "id", Location: InputPath, Required: true, Description: "Scheduler connection ID"},
		{Name: "projectCode", Location: InputPath, Required: true, Description: "DolphinScheduler project code"},
		{Name: "workflowCode", Location: InputPath, Required: true, Description: "DolphinScheduler workflow code"},
	}

	specs = append(specs,
		syncOp("sync.scheduler.connection.list", []string{"sync", "scheduler", "connection", "list"}, "List scheduler connections", "GET", "/api/v1/sync/scheduler-connections", RiskR0, "", nil, "stx sync scheduler connection list", true, false),
		syncOp("sync.scheduler.connection.create", []string{"sync", "scheduler", "connection", "create"}, "Create a scheduler connection", "POST", "/api/v1/sync/scheduler-connections", RiskR1, "保存 DolphinScheduler API 地址和令牌，供后续推送使用。", syncWriteInputs(true, nil), "stx sync scheduler connection create --confirm", false, false),
		syncOp("sync.scheduler.connection.test", []string{"sync", "scheduler", "connection", "test"}, "Test connectivity to a DolphinScheduler endpoint without saving", "POST", "/api/v1/sync/scheduler-connections/test", RiskR0, "", []InputSpec{{Name: "request", Location: InputBody, Required: true, Description: "Scheduler connection test payload"}}, "stx sync scheduler connection test --base-url http://127.0.0.1:12345/dolphinscheduler --token <token>", false, false),
		syncOp("sync.scheduler.connection.update", []string{"sync", "scheduler", "connection", "update"}, "Update a scheduler connection", "PUT", "/api/v1/sync/scheduler-connections/:id", RiskR1, "更新调度器连接；空令牌表示保留原值。", syncWriteInputs(true, connectionIDInput), "stx sync scheduler connection update 1 --confirm", false, false),
		syncOp("sync.scheduler.connection.delete", nil, "Delete a scheduler connection", "DELETE", "/api/v1/sync/scheduler-connections/:id", RiskR1, "删除调度器连接，依赖该连接的任务推送可能失败。", syncWriteInputs(false, connectionIDInput), "", false, false),
		syncOp("sync.scheduler.connection.projects", []string{"sync", "scheduler", "connection", "projects"}, "List DolphinScheduler projects on a connection", "GET", "/api/v1/sync/scheduler-connections/:id/projects", RiskR0, "", connectionIDInput, "stx sync scheduler connection projects 1", true, false),
		syncOp("sync.scheduler.connection.tenants", []string{"sync", "scheduler", "connection", "tenants"}, "List DolphinScheduler tenants on a connection", "GET", "/api/v1/sync/scheduler-connections/:id/tenants", RiskR0, "", connectionIDInput, "stx sync scheduler connection tenants 1", true, false),
		syncOp("sync.scheduler.connection.workflows", []string{"sync", "scheduler", "connection", "workflows"}, "List DolphinScheduler workflows in a project", "GET", "/api/v1/sync/scheduler-connections/:id/projects/:projectCode/workflows", RiskR0, "", connectionProjectInputs, "stx sync scheduler connection workflows 1 100", true, false),
		syncOp("sync.scheduler.connection.workflow.get", []string{"sync", "scheduler", "connection", "workflow"}, "Get a DolphinScheduler workflow definition", "GET", "/api/v1/sync/scheduler-connections/:id/projects/:projectCode/workflows/:workflowCode", RiskR0, "", connectionWorkflowInputs, "stx sync scheduler connection workflow 1 100 200", true, false),
	)

	specs = append(specs,
		syncOp("sync.plugin.list", []string{"sync", "plugin", "list"}, "List supported sync plugin factories", "POST", "/api/v1/sync/plugins/list", RiskR0, "", nil, "stx sync plugin list", false, false),
		syncOp("sync.plugin.options", []string{"sync", "plugin", "options"}, "Get plugin option configuration schema", "POST", "/api/v1/sync/plugins/options", RiskR0, "", nil, "stx sync plugin options", false, false),
		syncOp("sync.plugin.template", []string{"sync", "plugin", "template"}, "Render plugin configuration template", "POST", "/api/v1/sync/plugins/template", RiskR0, "", nil, "stx sync plugin template", false, false),
		syncOp("sync.plugin.enum-values", []string{"sync", "plugin", "enum-values"}, "Get dynamic enum values for plugin options", "POST", "/api/v1/sync/plugins/enum-values", RiskR0, "", nil, "stx sync plugin enum-values", false, false),
		syncOp("sync.plugin.enum-catalog", []string{"sync", "plugin", "enum-catalog"}, "Get dynamic enum catalog for plugin options", "POST", "/api/v1/sync/plugins/enum-catalog", RiskR0, "", nil, "stx sync plugin enum-catalog", false, false),
	)

	specs = append(specs,
		syncOp("sync.curated.list", []string{"sync", "curated", "list"}, "List curated sync templates", "POST", "/api/v1/sync/curated-templates/list", RiskR0, "", nil, "stx sync curated list", false, false),
		syncOp("sync.curated.create", []string{"sync", "curated", "create"}, "Create a curated sync template", "POST", "/api/v1/sync/curated-templates", RiskR1, "创建精选模板，供工作台复用。", syncWriteInputs(false, nil), "stx sync curated create --confirm", false, false),
		syncOp("sync.curated.update", nil, "Update a curated sync template", "PUT", "/api/v1/sync/curated-templates/:id", RiskR1, "更新精选模板内容。", syncWriteInputs(false, []InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Curated template id"}}), "stx sync curated update <id> --confirm", false, false),
		syncOp("sync.curated.delete", nil, "Delete a curated sync template", "DELETE", "/api/v1/sync/curated-templates/:id", RiskR1, "删除用户精选模板。", syncWriteInputs(false, []InputSpec{{Name: "id", Location: InputPath, Required: true, Description: "Curated template id"}}), "stx sync curated delete <id> --confirm", false, false),
		syncOp("sync.curated.fork", []string{"sync", "curated", "fork"}, "Copy a curated template", "POST", "/api/v1/sync/curated-templates/fork", RiskR1, "创建独立的个人精选模板。", syncWriteInputs(false, nil), "stx sync curated fork --builtin-id source-fake --confirm", false, false),
		syncOp("sync.curated.parse-combo", []string{"sync", "curated", "parse-combo"}, "Parse env/source/transform/sink sections", "POST", "/api/v1/sync/curated-templates/parse-combo", RiskR0, "", nil, "stx sync curated parse-combo", false, false),
		syncOp("sync.curated.render", []string{"sync", "curated", "render"}, "Render curated template content for insert", "POST", "/api/v1/sync/curated-templates/render", RiskR0, "", nil, "stx sync curated render", false, false),
	)

	return specs
}

func syncWriteInputs(requireBody bool, pathInputs []InputSpec) []InputSpec {
	inputs := append([]InputSpec{}, pathInputs...)
	if requireBody {
		inputs = append(inputs, InputSpec{Name: "request", Location: InputBody, Required: true, Description: "Request payload"})
	}
	inputs = append(inputs,
		InputSpec{Name: "Idempotency-Key", Location: InputHeader, Required: true, Description: "Stable retry key for write operations"},
		InputSpec{Name: "X-STX-Confirm", Location: InputHeader, Required: true, Description: "Explicit confirmation of the operation impact"},
	)
	return inputs
}

func syncOp(id string, commandPath []string, summary, method, route string, risk RiskLevel, impactMsg string, inputs []InputSpec, example string, generated bool, isAsync bool) OperationSpec {
	var impactSpec *ImpactSpec
	if strings.TrimSpace(impactMsg) != "" {
		impactSpec = &ImpactSpec{Level: risk, Message: impactMsg}
	}
	return OperationSpec{
		ID:           id,
		CommandPath:  commandPath,
		Summary:      summary,
		GeneratedCLI: generated,
		Method:       method,
		Route:        route,
		Mode:         ModeNormal,
		AuthRequired: true,
		Risk:         risk,
		Revision:     1,
		Async:        isAsync,
		SupportsPick: true,
		Impact:       impactSpec,
		Input:        inputs,
		Example:      example,
		OutputExample: fmt.Sprintf(`{
  "api_version": "v1",
  "operation_id": %q,
  "request_id": "req_example",
  "data": {},
  "result_meta": {"complete": true}
}`, id),
	}
}

func syncWaitOp(id string, commandPath []string, summary, route string, inputs []InputSpec, example string) OperationSpec {
	return OperationSpec{
		ID:           id,
		CommandPath:  commandPath,
		Summary:      summary,
		GeneratedCLI: false,
		Method:       "GET",
		Route:        route,
		Mode:         ModeWatch,
		AuthRequired: true,
		Risk:         RiskR0,
		Revision:     1,
		Async:        true,
		SupportsPick: true,
		Input:        inputs,
		Example:      example,
		OutputExample: fmt.Sprintf(`{
  "api_version": "v1",
  "operation_id": %q,
  "request_id": "req_example",
  "data": {"id": 1, "status": "success"},
  "result_meta": {"complete": true}
}`, id),
	}
}

func syncDownloadOp(id string, commandPath []string, summary, route string, inputs []InputSpec, example string) OperationSpec {
	return OperationSpec{
		ID:           id,
		CommandPath:  commandPath,
		Summary:      summary,
		GeneratedCLI: false,
		Method:       "GET",
		Route:        route,
		Mode:         ModeDownload,
		AuthRequired: true,
		Risk:         RiskR0,
		Revision:     1,
		Input:        inputs,
		Example:      example,
		OutputExample: fmt.Sprintf(`{
  "api_version": "v1",
  "operation_id": %q,
  "request_id": "req_example",
  "data": {"job_id": 1, "file": "/tmp/stx-job-1-master.log", "size": 1024, "sha256": "..."},
  "result_meta": {"complete": true}
}`, id),
	}
}
