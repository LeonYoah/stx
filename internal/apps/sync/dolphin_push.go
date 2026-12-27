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
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/schedulex"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

func (s *Service) ListSchedulerConnections(ctx context.Context, env ...string) ([]*SchedulerConnection, error) {
	var items []*SchedulerConnection
	var err error
	if len(env) > 0 {
		normalized, parseErr := environment.Parse(env[0])
		if parseErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrSchedulerConnectionInvalid, parseErr)
		}
		items, err = s.repo.ListSchedulerConnections(ctx, normalized)
	} else {
		items, err = s.repo.ListSchedulerConnections(ctx)
	}
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		item.MaskToken()
	}
	return items, nil
}

func (s *Service) CreateSchedulerConnection(ctx context.Context, req *SchedulerConnectionRequest, createdBy uint) (*SchedulerConnection, error) {
	return s.CreateSchedulerConnectionForActor(ctx, executionapp.Actor{UserID: uint64(createdBy)}, req)
}

func (s *Service) CreateSchedulerConnectionForActor(ctx context.Context, actor executionapp.Actor, req *SchedulerConnectionRequest) (*SchedulerConnection, error) {
	item, err := normalizeSchedulerConnection(nil, req)
	if err != nil {
		return nil, err
	}
	if productionEnvironment(item.Environment) && !environment.CanManageProdEnv(actor.IsAdmin) {
		return nil, fmt.Errorf("%w: %s", ErrTaskPermissionDenied, locale.Pick(ctx,
			"仅管理员可将调度器连接环境设为 prod",
			"only administrators can set scheduler connection environment to prod",
		))
	}
	if strings.TrimSpace(item.Token) == "" {
		return nil, fmt.Errorf("%w: token is required", ErrSchedulerConnectionInvalid)
	}
	item.Token, err = secretbox.Encrypt(strings.TrimSpace(item.Token))
	if err != nil {
		return nil, err
	}
	item.CreatedBy = uint(actor.UserID)
	if err := s.repo.CreateSchedulerConnection(ctx, item); err != nil {
		return nil, err
	}
	item.MaskToken()
	return item, nil
}

func (s *Service) UpdateSchedulerConnection(ctx context.Context, id uint, req *SchedulerConnectionRequest) (*SchedulerConnection, error) {
	item, _, err := s.UpdateSchedulerConnectionForActor(ctx, executionapp.Actor{}, id, req)
	return item, err
}

func (s *Service) UpdateSchedulerConnectionForActor(ctx context.Context, actor executionapp.Actor, id uint, req *SchedulerConnectionRequest) (*SchedulerConnection, string, error) {
	existing, err := s.repo.GetSchedulerConnectionByID(ctx, id)
	if err != nil {
		return nil, "", err
	}
	curEnv := strings.TrimSpace(existing.Environment)
	if parsed, parseErr := environment.Parse(curEnv); parseErr == nil {
		curEnv = parsed
	}
	if productionEnvironment(curEnv) && !environment.CanManageProdEnv(actor.IsAdmin) {
		return nil, "", fmt.Errorf("%w: %s", ErrTaskPermissionDenied, locale.Pick(ctx,
			"仅管理员可修改生产环境调度器连接",
			"only administrators can modify a production scheduler connection",
		))
	}
	if req != nil && req.Environment != nil && !environment.CanManageInfraEnv(actor.IsAdmin) {
		if nextEnv, parseErr := environment.Parse(*req.Environment); parseErr == nil && nextEnv != curEnv {
			return nil, "", fmt.Errorf("%w: %s", ErrTaskPermissionDenied, locale.Pick(ctx,
				"仅管理员可修改或清空调度器连接环境",
				"only administrators can change or clear scheduler connection environment",
			))
		}
	}
	item, err := normalizeSchedulerConnection(existing, req)
	if err != nil {
		return nil, "", err
	}
	item.Token, err = secretbox.Encrypt(strings.TrimSpace(item.Token))
	if err != nil {
		return nil, "", err
	}
	if err := s.repo.UpdateSchedulerConnection(ctx, item); err != nil {
		return nil, "", err
	}
	item.MaskToken()
	return item, curEnv, nil
}

func (s *Service) DeleteSchedulerConnectionForActor(ctx context.Context, actor executionapp.Actor, id uint) (*SchedulerConnection, error) {
	existing, err := s.repo.GetSchedulerConnectionByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if productionEnvironment(existing.Environment) && !environment.CanManageProdEnv(actor.IsAdmin) {
		return nil, fmt.Errorf("%w: %s", ErrTaskPermissionDenied, locale.Pick(ctx,
			"仅管理员可删除生产环境调度器连接",
			"only administrators can delete a production scheduler connection",
		))
	}
	if err := s.repo.DeleteSchedulerConnection(ctx, id); err != nil {
		return nil, err
	}
	existing.MaskToken()
	return existing, nil
}

func (s *Service) TestSchedulerConnectionForActor(ctx context.Context, actor executionapp.Actor, req *TestSchedulerConnectionRequest) (*TestSchedulerConnectionResult, error) {
	if req == nil {
		return nil, ErrSchedulerConnectionInvalid
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	token := strings.TrimSpace(req.Token)
	style := strings.TrimSpace(req.APIStyle)
	version := strings.TrimSpace(req.DolphinVersion)
	if version == "" {
		version = strings.TrimSpace(req.Version)
	}

	if req.ConnectionID > 0 {
		existing, err := s.repo.GetSchedulerConnectionByID(ctx, req.ConnectionID)
		if err != nil {
			return nil, err
		}
		if productionEnvironment(existing.Environment) && !environment.CanManageProdEnv(actor.IsAdmin) {
			return nil, fmt.Errorf("%w: %s", ErrTaskPermissionDenied, locale.Pick(ctx,
				"仅管理员可测试或复用生产环境调度器连接凭证",
				"only administrators can test or reuse credentials of a production scheduler connection",
			))
		}
		if baseURL == "" {
			baseURL = strings.TrimRight(strings.TrimSpace(existing.BaseURL), "/")
		}
		if token == "" && strings.TrimSpace(existing.Token) != "" {
			decrypted, err := secretbox.Decrypt(existing.Token)
			if err != nil {
				return nil, err
			}
			token = strings.TrimSpace(decrypted)
		}
		if style == "" {
			style = strings.TrimSpace(existing.APIStyle)
		}
		if version == "" {
			version = strings.TrimSpace(existing.DolphinVersion)
		}
	}

	parsedURL, err := url.Parse(baseURL)
	if baseURL == "" || err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || strings.TrimSpace(parsedURL.Host) == "" {
		return nil, fmt.Errorf("%w: %s", ErrSchedulerConnectionInvalid, locale.Pick(ctx,
			"Open API 地址必须是有效的 http:// 或 https:// URL",
			"base_url must be a valid http:// or https:// URL",
		))
	}
	if token == "" {
		return nil, fmt.Errorf("%w: token is required", ErrSchedulerConnectionInvalid)
	}
	if style == "" {
		style = SchedulerAPIStyleAuto
	}
	switch style {
	case SchedulerAPIStyleAuto, SchedulerAPIStyleProcess, SchedulerAPIStyleWorkflow:
	default:
		return nil, fmt.Errorf("%w: unsupported api_style", ErrSchedulerConnectionInvalid)
	}
	if version != "" {
		family, err := dolphinAPIFamilyFromVersion(version)
		if err != nil {
			return nil, err
		}
		if style == SchedulerAPIStyleAuto && family != "" {
			style = family
		}
	}

	httpClient := s.dolphinHTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	client := newDolphinClient(&SchedulerConnection{
		BaseURL:        baseURL,
		Token:          token,
		APIStyle:       style,
		DolphinVersion: version,
	}, httpClient)

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	projects, err := client.ListProjects(probeCtx)
	if err != nil {
		return &TestSchedulerConnectionResult{
			OK:        false,
			LatencyMS: time.Since(start).Milliseconds(),
			APIStyle:  client.style,
			Message:   err.Error(),
		}, nil
	}
	if len(projects) > 0 && client.style == SchedulerAPIStyleAuto {
		_ = client.ensureStyle(probeCtx, projects[0].Code)
	}
	tenants, err := client.ListTenants(probeCtx)
	if err != nil {
		return &TestSchedulerConnectionResult{
			OK:           false,
			LatencyMS:    time.Since(start).Milliseconds(),
			ProjectCount: len(projects),
			APIStyle:     client.style,
			Message:      err.Error(),
		}, nil
	}
	return &TestSchedulerConnectionResult{
		OK:           true,
		LatencyMS:    time.Since(start).Milliseconds(),
		ProjectCount: len(projects),
		TenantCount:  len(tenants),
		APIStyle:     client.style,
		Message: locale.Pick(ctx,
			fmt.Sprintf("连接成功，检测到 %d 个项目、%d 个租户", len(projects), len(tenants)),
			fmt.Sprintf("Connected: %d projects, %d tenants detected", len(projects), len(tenants)),
		),
	}, nil
}

func (s *Service) ListDolphinProjects(ctx context.Context, connectionID uint) ([]DolphinProject, error) {
	client, _, err := s.dolphinClient(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	items, err := client.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []DolphinProject{}
	}
	return items, nil
}

func (s *Service) ListDolphinTenants(ctx context.Context, connectionID uint) ([]DolphinTenant, error) {
	client, _, err := s.dolphinClient(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	items, err := client.ListTenants(ctx)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []DolphinTenant{}
	}
	return items, nil
}

func (s *Service) ListDolphinWorkflows(ctx context.Context, connectionID uint, projectCode int64) ([]DolphinWorkflowSummary, error) {
	client, _, err := s.dolphinClient(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	items, err := client.ListWorkflows(ctx, projectCode)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []DolphinWorkflowSummary{}
	}
	return items, nil
}

func (s *Service) GetDolphinWorkflow(ctx context.Context, connectionID uint, projectCode, workflowCode int64) (*DolphinWorkflowDetail, error) {
	client, _, err := s.dolphinClient(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	graph, err := client.GetDefinition(ctx, projectCode, workflowCode)
	if err != nil {
		return nil, err
	}
	detail := &DolphinWorkflowDetail{
		Code:         graph.Code,
		Name:         graph.Name,
		Version:      graph.Version,
		ReleaseState: graph.ReleaseState,
		Tasks:        make([]DolphinWorkflowTask, 0, len(graph.Tasks)),
		Relations:    make([]DolphinWorkflowRelation, 0, len(graph.Relations)),
		Schedules:    []DolphinScheduleInfo{},
	}
	if schedules, scheduleErr := client.ListSchedules(ctx, projectCode, workflowCode); scheduleErr != nil {
		detail.ScheduleError = scheduleErr.Error()
	} else {
		detail.Schedules = schedules
	}
	for _, task := range graph.Tasks {
		peek := peekTask(task)
		detail.Tasks = append(detail.Tasks, DolphinWorkflowTask{
			Code:      peek.Code,
			Name:      peek.Name,
			TaskType:  peek.TaskType,
			RawScript: dolphinTaskRawScript(task),
		})
	}
	for _, rel := range graph.Relations {
		peek := peekRelation(rel)
		detail.Relations = append(detail.Relations, DolphinWorkflowRelation{
			PreTaskCode:  peek.PreTaskCode,
			PostTaskCode: peek.PostTaskCode,
		})
	}
	return detail, nil
}

func (s *Service) GetDolphinScript(ctx context.Context, actor executionapp.Actor, taskID uint, variables map[string]string, workerGroup, environment string) (*DolphinScriptResult, error) {
	task, err := s.GetTaskForActor(ctx, actor, taskID)
	if err != nil {
		return nil, err
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	return BuildDolphinShellScript(task, variables, workerGroup, environment), nil
}

func (s *Service) GetDolphinTaskStatus(ctx context.Context, actor executionapp.Actor, taskID uint) (*DolphinTaskStatus, error) {
	task, err := s.GetTaskForActor(ctx, actor, taskID)
	if err != nil {
		return nil, err
	}
	binding, err := s.repo.GetSchedulerBindingByTaskID(ctx, task.ID)
	if err != nil {
		return nil, err
	}
	status := &DolphinTaskStatus{
		Binding:          binding,
		BuiltinLocked:    binding != nil,
		RecentJobs:       []*JobInstance{},
		Script:           BuildDolphinShellScript(task, nil, "", ""),
		PublishedVersion: task.CurrentVersion,
	}
	if binding != nil {
		status.PushedVersion = binding.TaskVersion
	}
	if cfg, err := parseTaskSchedule(task.Definition); err == nil && cfg != nil && strings.TrimSpace(cfg.CronExpr) != "" {
		status.BuiltinSchedule = &DolphinBuiltinSchedule{CronExpr: strings.TrimSpace(cfg.CronExpr), Timezone: cfg.Timezone, Enabled: cfg.Enabled}
	}
	if published, err := s.taskFromCurrentPublishedVersion(ctx, task); err == nil {
		status.Script = BuildDolphinShellScript(published, nil, "", "")
	}
	if binding != nil {
		if conn, err := s.repo.GetSchedulerConnectionByID(ctx, binding.ConnectionID); err == nil {
			conn.MaskToken()
			status.Connection = conn
		}
		jobs, err := s.repo.ListRecentJobsByExternalRefPrefix(ctx, task.ID, dolphinExternalRefPrefix, 8)
		if err != nil {
			return nil, err
		}
		status.RecentJobs = jobs
	}
	return status, nil
}

func (s *Service) PushDolphin(ctx context.Context, actor executionapp.Actor, taskID uint, req *DolphinPushRequest) (*DolphinPushResult, error) {
	if req == nil {
		return nil, ErrDolphinPushInvalid
	}
	task, err := s.GetTaskForActor(ctx, actor, taskID)
	if err != nil {
		return nil, err
	}
	if !task.CanUserEdit(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}

	binding, err := s.repo.GetSchedulerBindingByTaskID(ctx, task.ID)
	if err != nil {
		return nil, err
	}
	if err := requirePublishedVersionForPush(task, binding); err != nil {
		return nil, err
	}
	published, err := s.taskFromCurrentPublishedVersion(ctx, task)
	if err != nil {
		return nil, err
	}
	if err := s.requirePublishedProduction(ctx, task, published, false); err != nil {
		return nil, err
	}
	if task.ClusterID != published.ClusterID {
		if currentEnv, envErr := s.targetEnvironment(ctx, task.ClusterID); envErr == nil && productionEnvironment(currentEnv) {
			return nil, ErrProductionPublishRequired
		}
	}
	if err := s.checkProductionLocals(ctx, s.repo, published); err != nil {
		return nil, err
	}
	taskEnv, err := s.targetEnvironment(ctx, published.ClusterID)
	if err != nil {
		return nil, err
	}
	task = published
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if binding != nil {
		mode = "update"
	}
	if mode == "" {
		if binding != nil {
			mode = "update"
		} else {
			return nil, fmt.Errorf("%w: mode must be new or reuse", ErrDolphinPushInvalid)
		}
	}
	if binding == nil && mode != "new" && mode != "reuse" {
		return nil, fmt.Errorf("%w: mode must be new or reuse", ErrDolphinPushInvalid)
	}

	script := BuildDolphinShellScript(task, req.Variables, req.WorkerGroup, req.Environment)
	result := &DolphinPushResult{DryRun: req.DryRun, Mode: mode, Script: script, Cycle: false, Schedules: []DolphinScheduleInfo{}, SchedulesRestored: []int64{}}

	connectionID := req.ConnectionID
	if binding != nil {
		if connectionID != 0 && connectionID != binding.ConnectionID {
			return nil, fmt.Errorf("%w: %s", ErrDolphinPushInvalid, locale.Pick(ctx,
				"已绑定任务只能更新当前绑定的调度器连接，切换连接请先解除绑定",
				"bound task can only update its bound scheduler connection; unbind before switching connections",
			))
		}
		connectionID = binding.ConnectionID
		if req.ProjectCode != 0 && req.ProjectCode != binding.ProjectCode {
			return nil, fmt.Errorf("%w: %s", ErrDolphinPushInvalid, locale.Pick(ctx,
				"已绑定任务只能更新当前绑定的项目，切换项目请先解除绑定",
				"bound task can only update its bound project; unbind before switching projects",
			))
		}
	}
	client, conn, err := s.dolphinClient(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	connEnv := normalizeEnvironment(conn.Environment)
	result.TaskEnvironment = taskEnv
	result.ConnectionEnvironment = connEnv
	if taskEnv != "" && connEnv != "" && taskEnv != connEnv {
		result.EnvironmentMismatch = true
		result.Warning = joinWarning(result.Warning, locale.Pick(ctx,
			fmt.Sprintf("任务所属集群环境（%s）与调度器连接环境（%s）不一致，请确认推送目标是否正确", taskEnv, connEnv),
			fmt.Sprintf("task cluster environment (%s) does not match scheduler connection environment (%s); verify the push target", taskEnv, connEnv),
		))
	}
	projectCode := req.ProjectCode
	if binding != nil {
		projectCode = binding.ProjectCode
	}
	if projectCode == 0 {
		projectCode = conn.DefaultProjectCode
	}
	if projectCode == 0 && mode != "update" {
		return nil, fmt.Errorf("%w: project_code is required", ErrDolphinPushInvalid)
	}

	if req.UseBuiltinSchedule && mode != "new" {
		result.Warning = joinWarning(result.Warning, locale.Pick(ctx, "use_builtin_schedule 仅对新建工作流生效；已有工作流沿用其自身定时，STX 内置定时将关闭", "use_builtin_schedule only applies to new workflows; an existing workflow keeps its own schedule and the STX built-in schedule is turned off"))
	}
	if strings.TrimSpace(req.ScheduleCron) != "" && mode != "new" {
		result.Warning = joinWarning(result.Warning, locale.Pick(ctx, "schedule_cron 仅对新建工作流生效；已有工作流沿用其自身定时，未修改其定时配置", "schedule_cron only applies to new workflows; existing workflow schedules are kept unchanged"))
	}
	switch mode {
	case "new":
		return s.pushNewWorkflow(ctx, actor, client, conn, task, binding, req, script, result, projectCode)
	case "reuse":
		return s.pushReuseWorkflow(ctx, actor, client, conn, task, binding, req, script, result, projectCode)
	case "update":
		if binding == nil {
			return nil, ErrSchedulerBindingNotFound
		}
		return s.pushUpdateNode(ctx, actor, client, conn, task, binding, req, script, result)
	default:
		return nil, fmt.Errorf("%w: unsupported mode %s", ErrDolphinPushInvalid, mode)
	}
}

func (s *Service) UnbindDolphin(ctx context.Context, actor executionapp.Actor, taskID uint) error {
	task, err := s.GetTaskForActor(ctx, actor, taskID)
	if err != nil {
		return err
	}
	if !task.CanUserEdit(uint(actor.UserID), actor.IsAdmin) {
		return ErrTaskReadOnly
	}
	return s.repo.DeleteSchedulerBindingByTaskID(ctx, task.ID)
}

func (s *Service) pushNewWorkflow(ctx context.Context, actor executionapp.Actor, client *DolphinClient, conn *SchedulerConnection, task *Task, binding *TaskSchedulerBinding, req *DolphinPushRequest, script *DolphinScriptResult, result *DolphinPushResult, projectCode int64) (*DolphinPushResult, error) {
	name := strings.TrimSpace(req.WorkflowName)
	if name == "" {
		name = strings.TrimSpace(task.Name)
	}
	if name == "" {
		return nil, fmt.Errorf("%w: workflow_name is required", ErrDolphinPushInvalid)
	}
	scheduleCron, scheduleTZ, scheduleOnline, err := resolveNewWorkflowSchedule(ctx, task, req)
	if err != nil {
		return nil, err
	}
	if scheduleCron != "" {
		result.Warning = joinWarning(result.Warning, domDowWarning(ctx, scheduleCron))
	}
	if req.DryRun {
		if _, err := resolveNewWorkflowTenant(ctx, client, req.TenantCode); err != nil {
			return nil, err
		}
		if scheduleCron != "" {
			quartz := dolphinCrontab(scheduleCron)
			if scheduleOnline {
				result.Message = locale.Pick(ctx,
					fmt.Sprintf("预演通过：将新建单节点 SHELL 工作流，并创建且上线定时（%s · %s）", quartz, scheduleTZ),
					fmt.Sprintf("Dry run passed: will create a one-node SHELL workflow and create and online schedule (%s, %s)", quartz, scheduleTZ),
				)
			} else {
				result.Message = locale.Pick(ctx,
					fmt.Sprintf("预演通过：将新建单节点 SHELL 工作流，并创建暂停态定时（%s · %s）", quartz, scheduleTZ),
					fmt.Sprintf("Dry run passed: will create a one-node SHELL workflow and create paused schedule (%s, %s)", quartz, scheduleTZ),
				)
			}
		} else {
			result.Message = locale.Pick(ctx,
				"预演通过：将新建单节点 SHELL 工作流",
				"Dry run passed: will create a one-node SHELL workflow",
			)
		}
		return result, nil
	}
	tenantCode, err := resolveNewWorkflowTenant(ctx, client, req.TenantCode)
	if err != nil {
		return nil, err
	}
	codes, err := client.GenTaskCodes(ctx, projectCode, 1)
	if err != nil {
		return nil, err
	}
	if len(codes) == 0 || codes[0] == 0 {
		return nil, fmt.Errorf("%w: gen-task-codes returned empty", ErrDolphinPushInvalid)
	}
	envCode, err := client.ResolveEnvironmentCode(ctx, script.Environment)
	if err != nil {
		return nil, err
	}
	shell := buildShellTask(codes[0], task.Name, script.Script, script.WorkerGroup, envCode)
	graph := &dolphinGraph{
		Name:          name,
		Description:   strings.TrimSpace(task.Description),
		ExecutionType: "PARALLEL",
		TenantCode:    tenantCode,
		GlobalParams:  "[]",
		Locations:     fmt.Sprintf(`[{"taskCode":%d,"x":240,"y":160}]`, shell.Code),
		Tasks:         []json.RawMessage{marshalRaw(shell)},
		Relations:     []json.RawMessage{marshalRaw(startRelation(shell))},
	}
	created, err := client.CreateDefinition(ctx, projectCode, graph)
	if err != nil {
		return nil, err
	}
	if created != nil && created.Code > 0 {
		graph.Code = created.Code
		if created.Version > 0 {
			graph.Version = created.Version
		}
	}
	if err := client.Release(ctx, projectCode, graph.Code, dolphinReleaseOnline); err != nil {
		result.Warning = joinWarning(result.Warning, err.Error())
	}
	if scheduleCron != "" {
		if err := client.CreateSchedule(ctx, projectCode, graph.Code, dolphinCrontab(scheduleCron), scheduleTZ, envCode); err != nil {
			result.Warning = joinWarning(result.Warning, err.Error())
		} else if scheduleOnline {
			if err := client.OnlineSchedules(ctx, projectCode, graph.Code); err != nil {
				result.Warning = joinWarning(result.Warning, err.Error())
			}
		}
	}
	saved, err := s.saveBindingAfterPush(ctx, task.ID, conn, projectCode, graph.Code, shell.Code, name, uint(actor.UserID), client.style, task.CurrentVersion)
	if err != nil {
		return nil, err
	}
	if err := s.disableTaskBuiltinSchedule(ctx, task.ID); err != nil {
		return nil, err
	}
	result.Binding = saved
	result.WorkflowCode = graph.Code
	result.TaskCode = shell.Code
	result.Version = graph.Version
	result.ReleaseState = dolphinReleaseOnline
	return result, nil
}

func resolveNewWorkflowSchedule(ctx context.Context, task *Task, req *DolphinPushRequest) (string, string, bool, error) {
	online := true
	if req.ScheduleOnline != nil {
		online = *req.ScheduleOnline
	}
	if rawCron := strings.TrimSpace(req.ScheduleCron); rawCron != "" {
		if err := schedulex.Validate(rawCron); err != nil {
			return "", "", false, fmt.Errorf("%w: %s", ErrDolphinPushInvalid, locale.Pick(ctx,
				"定时 Cron 表达式无效："+err.Error(),
				"invalid schedule cron expression: "+err.Error(),
			))
		}
		tz := schedulex.NormalizeTimezone(req.ScheduleTimezone)
		if _, err := schedulex.LoadLocation(tz); err != nil {
			return "", "", false, fmt.Errorf("%w: %s", ErrDolphinPushInvalid, locale.Pick(ctx,
				"定时时区无效："+tz,
				"invalid schedule timezone: "+tz,
			))
		}
		return rawCron, tz, online, nil
	}
	if req.UseBuiltinSchedule {
		cronExpr, tz := builtinScheduleForDolphin(task)
		if strings.TrimSpace(cronExpr) != "" {
			if err := schedulex.Validate(cronExpr); err != nil {
				return "", "", false, fmt.Errorf("%w: %s", ErrDolphinPushInvalid, locale.Pick(ctx,
					"内置定时 Cron 表达式无效："+err.Error(),
					"invalid built-in schedule cron expression: "+err.Error(),
				))
			}
			normalizedTZ := schedulex.NormalizeTimezone(tz)
			if _, err := schedulex.LoadLocation(normalizedTZ); err != nil {
				return "", "", false, fmt.Errorf("%w: %s", ErrDolphinPushInvalid, locale.Pick(ctx,
					"内置定时时区无效："+normalizedTZ,
					"invalid built-in schedule timezone: "+normalizedTZ,
				))
			}
			return strings.TrimSpace(cronExpr), normalizedTZ, online, nil
		}
	}
	return "", "", false, nil
}

func (s *Service) pushReuseWorkflow(ctx context.Context, actor executionapp.Actor, client *DolphinClient, conn *SchedulerConnection, task *Task, _ *TaskSchedulerBinding, req *DolphinPushRequest, script *DolphinScriptResult, result *DolphinPushResult, projectCode int64) (*DolphinPushResult, error) {
	if req.WorkflowCode == 0 {
		return nil, fmt.Errorf("%w: workflow_code is required", ErrDolphinPushInvalid)
	}
	graph, err := client.GetDefinition(ctx, projectCode, req.WorkflowCode)
	if err != nil {
		return nil, err
	}
	if req.ExpectedVersion > 0 && graph.Version != req.ExpectedVersion {
		return nil, ErrDolphinVersionConflict
	}
	upstreams := uniqueInt64(req.Upstreams)
	downstreams := uniqueInt64(req.Downstreams)
	if containsInt64(upstreams, 0) || containsInt64(downstreams, 0) {
		return nil, fmt.Errorf("%w: invalid upstream/downstream code", ErrDolphinPushInvalid)
	}
	placeholder := int64(-1)
	extra := make([][2]int64, 0, len(upstreams)+len(downstreams))
	if len(upstreams) == 0 {
		extra = append(extra, [2]int64{0, placeholder})
	}
	for _, code := range upstreams {
		if !graphHasTask(graph, code) {
			return nil, fmt.Errorf("%w: upstream %d is missing", ErrDolphinPushInvalid, code)
		}
		extra = append(extra, [2]int64{code, placeholder})
	}
	for _, code := range downstreams {
		if !graphHasTask(graph, code) {
			return nil, fmt.Errorf("%w: downstream %d is missing", ErrDolphinPushInvalid, code)
		}
		extra = append(extra, [2]int64{placeholder, code})
	}
	if dolphinHasCycle(graph.Relations, extra) {
		result.Cycle = true
		return nil, ErrDolphinCycle
	}
	wasOnline := strings.EqualFold(graph.ReleaseState, dolphinReleaseOnline)
	result.WouldOffline = wasOnline
	result.Version = graph.Version
	result.WorkflowCode = graph.Code
	result.ReleaseState = graph.ReleaseState
	schedules, err := readSchedulesForPush(ctx, client, projectCode, graph.Code, wasOnline, req.DryRun, result)
	if err != nil {
		return nil, err
	}
	if req.DryRun {
		result.Message = locale.Pick(ctx,
			"预演通过：将向已有工作流追加 SHELL 节点及所选连线",
			"Dry run passed: will add a SHELL node and selected edges to the workflow",
		)
		return result, nil
	}

	offlineWarning := ""
	if wasOnline {
		reloaded, warning, err := offlineAndReloadGraph(ctx, client, projectCode, graph, req.ExpectedVersion)
		if err != nil {
			return nil, err
		}
		graph = reloaded
		offlineWarning = warning
	}
	baseline := snapshotDolphinGraph(graph)

	codes, err := client.GenTaskCodes(ctx, projectCode, 1)
	if err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	if len(codes) == 0 || codes[0] == 0 {
		return nil, wrapOfflineWarning(offlineWarning, fmt.Errorf("%w: gen-task-codes returned empty", ErrDolphinPushInvalid))
	}
	envCode, err := client.ResolveEnvironmentCode(ctx, script.Environment)
	if err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	shell := buildShellTask(codes[0], task.Name, script.Script, script.WorkerGroup, envCode)
	graph.Tasks = append(graph.Tasks, marshalRaw(shell))
	graph.Locations = mergeDolphinLocation(graph.Locations, shell.Code)
	if len(upstreams) == 0 {
		graph.Relations = append(graph.Relations, marshalRaw(startRelation(shell)))
	}
	for _, code := range upstreams {
		graph.Relations = append(graph.Relations, marshalRaw(edgeRelation(code, taskVersionByCode(graph.Tasks, code), shell)))
	}
	for _, code := range downstreams {
		graph.Relations = stripStartRelation(graph.Relations, code)
		downstream, _, ok := peekTaskByCode(graph, code)
		if !ok {
			return nil, wrapOfflineWarning(offlineWarning, fmt.Errorf("%w: downstream %d is missing", ErrDolphinPushInvalid, code))
		}
		graph.Relations = append(graph.Relations, marshalRaw(edgeRelation(shell.Code, shell.Version, dolphinTaskDef{Code: downstream.Code, Version: downstream.Version})))
	}
	if err := assertGraphSafeToWrite(graph, baseline); err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	if err := client.UpdateDefinition(ctx, projectCode, graph); err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	if wasOnline {
		if err := client.Release(ctx, projectCode, graph.Code, dolphinReleaseOnline); err != nil {
			return nil, fmt.Errorf("DolphinScheduler workflow is OFFLINE after a failed re-online: %w", err)
		}
		restored, err := restoreOnlineSchedules(ctx, client, projectCode, graph.Code, onlineScheduleIDs(schedules))
		result.SchedulesRestored = restored
		if err != nil {
			result.Warning = joinWarning(result.Warning, err.Error())
		}
		graph.ReleaseState = dolphinReleaseOnline
	}
	saved, err := s.saveBindingAfterPush(ctx, task.ID, conn, projectCode, graph.Code, shell.Code, graph.Name, uint(actor.UserID), client.style, task.CurrentVersion)
	if err != nil {
		return nil, err
	}
	if err := s.disableTaskBuiltinSchedule(ctx, task.ID); err != nil {
		return nil, err
	}
	result.Binding = saved
	result.TaskCode = shell.Code
	result.Version = graph.Version
	result.ReleaseState = graph.ReleaseState
	return result, nil
}

func (s *Service) pushUpdateNode(ctx context.Context, actor executionapp.Actor, client *DolphinClient, conn *SchedulerConnection, task *Task, binding *TaskSchedulerBinding, req *DolphinPushRequest, script *DolphinScriptResult, result *DolphinPushResult) (*DolphinPushResult, error) {
	graph, err := client.GetDefinition(ctx, binding.ProjectCode, binding.WorkflowCode)
	if err != nil {
		return nil, err
	}
	if req.ExpectedVersion > 0 && graph.Version != req.ExpectedVersion {
		return nil, ErrDolphinVersionConflict
	}
	currentPeek, index, ok := peekTaskByCode(graph, binding.TaskCode)
	if !ok {
		return nil, ErrDolphinNodeMissing
	}
	if currentPeek.TaskType != "" && !shellTaskType(currentPeek.TaskType) {
		return nil, boundNodeNotShellError(binding.TaskCode, currentPeek.TaskType)
	}
	wasOnline := strings.EqualFold(graph.ReleaseState, dolphinReleaseOnline)
	result.WouldOffline = wasOnline
	result.Version = graph.Version
	result.WorkflowCode = graph.Code
	result.TaskCode = binding.TaskCode
	result.ReleaseState = graph.ReleaseState
	schedules, err := readSchedulesForPush(ctx, client, binding.ProjectCode, graph.Code, wasOnline, req.DryRun, result)
	if err != nil {
		return nil, err
	}
	if req.DryRun {
		result.Message = locale.Pick(ctx,
			"预演通过：将覆盖已绑定 SHELL 节点并保留现有连线",
			"Dry run passed: will overwrite the bound SHELL node and keep existing edges",
		)
		return result, nil
	}

	offlineWarning := ""
	if wasOnline {
		reloaded, warning, err := offlineAndReloadGraph(ctx, client, binding.ProjectCode, graph, req.ExpectedVersion)
		if err != nil {
			return nil, err
		}
		graph = reloaded
		offlineWarning = warning
		currentPeek, index, ok = peekTaskByCode(graph, binding.TaskCode)
		if !ok {
			return nil, wrapOfflineWarning(offlineWarning, ErrDolphinNodeMissing)
		}
		if currentPeek.TaskType != "" && !shellTaskType(currentPeek.TaskType) {
			return nil, wrapOfflineWarning(offlineWarning, boundNodeNotShellError(binding.TaskCode, currentPeek.TaskType))
		}
	}
	baseline := snapshotDolphinGraph(graph)

	envCode, err := client.ResolveEnvironmentCode(ctx, script.Environment)
	if err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	patched, version, err := patchShellTaskRaw(graph.Tasks[index], defaultString(strings.TrimSpace(task.Name), currentPeek.Name), script.Script, defaultString(script.WorkerGroup, ""), envCode)
	if err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	graph.Tasks[index] = patched
	graph.Relations = bumpRelationTaskVersion(graph.Relations, binding.TaskCode, version)
	if err := assertGraphSafeToWrite(graph, baseline); err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	if err := client.UpdateDefinition(ctx, binding.ProjectCode, graph); err != nil {
		return nil, wrapOfflineWarning(offlineWarning, err)
	}
	if wasOnline {
		if err := client.Release(ctx, binding.ProjectCode, graph.Code, dolphinReleaseOnline); err != nil {
			return nil, fmt.Errorf("DolphinScheduler workflow is OFFLINE after a failed re-online: %w", err)
		}
		restored, err := restoreOnlineSchedules(ctx, client, binding.ProjectCode, graph.Code, onlineScheduleIDs(schedules))
		result.SchedulesRestored = restored
		if err != nil {
			result.Warning = joinWarning(result.Warning, err.Error())
		}
		graph.ReleaseState = dolphinReleaseOnline
		result.ReleaseState = dolphinReleaseOnline
	}
	saved, err := s.saveBindingAfterPush(ctx, task.ID, conn, binding.ProjectCode, graph.Code, binding.TaskCode, graph.Name, uint(actor.UserID), client.style, task.CurrentVersion)
	if err != nil {
		return nil, err
	}
	if err := s.disableTaskBuiltinSchedule(ctx, task.ID); err != nil {
		return nil, err
	}
	result.Binding = saved
	result.Version = graph.Version
	return result, nil
}

func readSchedulesForPush(ctx context.Context, client *DolphinClient, projectCode, workflowCode int64, wasOnline, dryRun bool, result *DolphinPushResult) ([]DolphinScheduleInfo, error) {
	schedules, err := client.ListSchedules(ctx, projectCode, workflowCode)
	if err != nil {
		if wasOnline && !dryRun {
			return nil, fmt.Errorf("failed to read the workflow schedules, nothing was changed: %w", err)
		}
		result.Warning = joinWarning(result.Warning, "failed to read the workflow schedules: "+err.Error())
		return []DolphinScheduleInfo{}, nil
	}
	result.Schedules = schedules
	return schedules, nil
}

func onlineScheduleIDs(schedules []DolphinScheduleInfo) []int64 {
	ids := make([]int64, 0, len(schedules))
	for _, item := range schedules {
		if strings.EqualFold(item.ReleaseState, dolphinReleaseOnline) {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func restoreOnlineSchedules(ctx context.Context, client *DolphinClient, projectCode, workflowCode int64, wasOnline []int64) ([]int64, error) {
	restored := make([]int64, 0, len(wasOnline))
	if len(wasOnline) == 0 {
		return restored, nil
	}
	want := make(map[int64]struct{}, len(wasOnline))
	for _, id := range wasOnline {
		want[id] = struct{}{}
	}
	current, err := client.ListSchedules(ctx, projectCode, workflowCode)
	if err != nil {
		return restored, fmt.Errorf("the workflow is back online but its schedules could not be restored; bring them online in DolphinScheduler: %w", err)
	}
	for _, item := range current {
		if _, ok := want[item.ID]; !ok {
			continue
		}
		if !strings.EqualFold(item.ReleaseState, dolphinReleaseOnline) {
			if err := client.OnlineSchedule(ctx, projectCode, item.ID); err != nil {
				return restored, fmt.Errorf("the workflow is back online but schedule %d could not be brought online; do it in DolphinScheduler: %w", item.ID, err)
			}
		}
		restored = append(restored, item.ID)
	}
	return restored, nil
}

func requirePublishedVersionForPush(task *Task, binding *TaskSchedulerBinding) error {
	if task == nil || task.CurrentVersion <= 0 {
		return ErrTaskNotPublished
	}
	if binding == nil {
		return nil
	}
	if binding.TaskVersion > 0 && task.CurrentVersion <= binding.TaskVersion {
		return ErrDolphinPushNoNewVersion
	}
	return nil
}

func (s *Service) saveBindingAfterPush(ctx context.Context, taskID uint, conn *SchedulerConnection, projectCode, workflowCode, taskCode int64, workflowName string, pushedBy uint, apiStyle string, taskVersion int) (*TaskSchedulerBinding, error) {
	now := time.Now()
	item := &TaskSchedulerBinding{
		TaskID:       taskID,
		Kind:         SchedulerKindDolphin,
		ConnectionID: conn.ID,
		ProjectCode:  projectCode,
		WorkflowCode: workflowCode,
		TaskCode:     taskCode,
		WorkflowName: workflowName,
		ConsoleURL:   dolphinConsoleURL(conn.BaseURL, projectCode, workflowCode, apiStyle, conn.DolphinVersion),
		PushedAt:     &now,
		PushedBy:     pushedBy,
		TaskVersion:  taskVersion,
	}
	if err := s.repo.SaveSchedulerBinding(ctx, item); err != nil {
		return nil, err
	}
	return item, nil
}

func resolveNewWorkflowTenant(ctx context.Context, client *DolphinClient, requested string) (string, error) {
	if trimmed := strings.TrimSpace(requested); trimmed != "" {
		return trimmed, nil
	}
	tenants, err := client.ListTenants(ctx)
	if err != nil {
		return "default", nil
	}
	if len(tenants) == 0 {
		return "", fmt.Errorf("%w: %s", ErrDolphinPushInvalid, locale.Pick(ctx,
			"目标 DolphinScheduler 尚未创建任何租户，请先在 DolphinScheduler 安全中心创建租户后再推送",
			"no tenant exists in target DolphinScheduler; create a tenant in DolphinScheduler Security Center before pushing",
		))
	}
	for _, item := range tenants {
		if strings.EqualFold(item.TenantCode, "default") {
			return item.TenantCode, nil
		}
	}
	return tenants[0].TenantCode, nil
}

func (s *Service) dolphinClient(ctx context.Context, connectionID uint) (*DolphinClient, *SchedulerConnection, error) {
	if connectionID == 0 {
		return nil, nil, fmt.Errorf("%w: connection_id is required", ErrSchedulerConnectionInvalid)
	}
	conn, err := s.repo.GetSchedulerConnectionByID(ctx, connectionID)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(conn.Token) == "" || strings.TrimSpace(conn.BaseURL) == "" {
		return nil, nil, ErrSchedulerConnectionInvalid
	}
	clientConn := *conn
	clientConn.Token, err = secretbox.Decrypt(conn.Token)
	if err != nil {
		return nil, nil, err
	}
	client := newDolphinClient(&clientConn, s.dolphinHTTPClient)
	if s.dolphinHTTPClient != nil {
		client.httpClient = s.dolphinHTTPClient
	}
	return client, conn, nil
}

func normalizeSchedulerConnection(existing *SchedulerConnection, req *SchedulerConnectionRequest) (*SchedulerConnection, error) {
	if req == nil {
		return nil, ErrSchedulerConnectionInvalid
	}
	item := &SchedulerConnection{Kind: SchedulerKindDolphin, APIStyle: SchedulerAPIStyleAuto}
	if existing != nil {
		clone := *existing
		item = &clone
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		item.Name = name
	}
	if item.Name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrSchedulerConnectionInvalid)
	}
	if kind := strings.TrimSpace(req.Kind); kind != "" {
		item.Kind = kind
	}
	if item.Kind == "" {
		item.Kind = SchedulerKindDolphin
	}
	if existing == nil {
		rawEnv := ""
		if req.Environment != nil {
			rawEnv = *req.Environment
		}
		env, err := environment.ParseResource(rawEnv)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSchedulerConnectionInvalid, err)
		}
		item.Environment = env
	} else if req.Environment != nil {
		env, err := environment.ParseRequired(*req.Environment)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSchedulerConnectionInvalid, err)
		}
		item.Environment = env
	} else {
		if parsed, err := environment.ParseResource(existing.Environment); err == nil {
			item.Environment = parsed
		} else {
			item.Environment = environment.Default
		}
	}
	if baseURL := strings.TrimSpace(req.BaseURL); baseURL != "" {
		item.BaseURL = strings.TrimRight(baseURL, "/")
	}
	if item.BaseURL == "" {
		return nil, fmt.Errorf("%w: base_url is required", ErrSchedulerConnectionInvalid)
	}
	if token := strings.TrimSpace(req.Token); token != "" {
		item.Token = token
	}
	if req.DefaultProjectCode != 0 || existing == nil {
		item.DefaultProjectCode = req.DefaultProjectCode
	}
	style := strings.TrimSpace(req.APIStyle)
	if style == "" {
		style = item.APIStyle
	}
	if style == "" {
		style = SchedulerAPIStyleAuto
	}
	switch style {
	case SchedulerAPIStyleAuto, SchedulerAPIStyleProcess, SchedulerAPIStyleWorkflow:
		item.APIStyle = style
	default:
		return nil, fmt.Errorf("%w: unsupported api_style", ErrSchedulerConnectionInvalid)
	}
	if req.DolphinVersion != "" || existing == nil {
		item.DolphinVersion = strings.TrimSpace(req.DolphinVersion)
	}
	if item.DolphinVersion != "" {
		family, err := dolphinAPIFamilyFromVersion(item.DolphinVersion)
		if err != nil {
			return nil, err
		}
		if item.APIStyle == SchedulerAPIStyleAuto {
			item.APIStyle = family
		}
	}
	return item, nil
}

func builtinScheduleForDolphin(task *Task) (cronExpr, timezone string) {
	cfg, err := parseTaskSchedule(task.Definition)
	if err != nil || cfg == nil || strings.TrimSpace(cfg.CronExpr) == "" {
		return "", schedulex.NormalizeTimezone("")
	}
	timezone = cfg.Timezone
	if timezone == "" {
		timezone = schedulex.NormalizeTimezone("")
	}
	return cfg.CronExpr, timezone
}

func dolphinCrontab(cronExpr string) string {
	fields := strings.Fields(strings.TrimSpace(cronExpr))
	switch len(fields) {
	case 5:
		fields[4] = quartzWeekday(fields[4])
		if fields[2] != "*" {
			fields[4] = "?"
		} else {
			fields[2] = "?"
		}
		return "0 " + strings.Join(fields, " ")
	default:
		return strings.TrimSpace(cronExpr)
	}
}

func domDowWarning(ctx context.Context, cronExpr string) string {
	fields := strings.Fields(strings.TrimSpace(cronExpr))
	if len(fields) == 5 && fields[2] != "*" && fields[4] != "*" {
		return locale.Pick(ctx, "cron 同时限制日期与星期：DolphinScheduler 无法表达“或”语义，已按日期保留，星期规则被丢弃", "both day-of-month and day-of-week restricted; Quartz cannot express OR semantics, the day-of-week rule was dropped")
	}
	return ""
}

func quartzWeekday(expr string) string {
	parts := strings.Split(expr, ",")
	for i, part := range parts {
		suffix := ""
		if slash := strings.IndexByte(part, '/'); slash >= 0 {
			suffix = part[slash:]
			part = part[:slash]
		}
		if sub := strings.IndexByte(part, '-'); sub >= 0 {
			parts[i] = mapQuartzDow(part[:sub]) + "-" + mapQuartzDow(part[sub+1:]) + suffix
			continue
		}
		parts[i] = mapQuartzDow(part) + suffix
	}
	return strings.Join(parts, ",")
}

func mapQuartzDow(token string) string {
	n, err := strconv.Atoi(strings.TrimSpace(token))
	if err != nil {
		return token
	}
	switch {
	case n == 0:
		return "1"
	case n >= 1 && n <= 6:
		return strconv.Itoa(n + 1)
	case n == 7:
		return "1"
	default:
		return token
	}
}

func uniqueInt64(values []int64) []int64 {
	if len(values) == 0 {
		return []int64{}
	}
	seen := map[int64]struct{}{}
	result := make([]int64, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func containsInt64(values []int64, target int64) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func joinWarning(current, next string) string {
	current = strings.TrimSpace(current)
	next = strings.TrimSpace(next)
	if current == "" {
		return next
	}
	if next == "" {
		return current
	}
	return current + "; " + next
}

func wrapOfflineWarning(warning string, err error) error {
	if err == nil {
		return nil
	}
	if strings.TrimSpace(warning) == "" {
		return err
	}
	return fmt.Errorf("%s: %w", warning, err)
}

func offlineAndReloadGraph(ctx context.Context, client *DolphinClient, projectCode int64, graph *dolphinGraph, expectedVersion int) (*dolphinGraph, string, error) {
	saved := snapshotDolphinGraph(graph)
	if err := client.Release(ctx, projectCode, graph.Code, dolphinReleaseOffline); err != nil {
		return nil, "", err
	}
	offlineWarning := "DolphinScheduler workflow is OFFLINE; a later write failure needs a manual re-online"
	refreshed, err := client.GetDefinition(ctx, projectCode, graph.Code)
	if err != nil {
		return nil, offlineWarning, fmt.Errorf("%s: %w", offlineWarning, err)
	}
	if expectedVersion > 0 && refreshed.Version != expectedVersion && refreshed.Version != saved.Version {
		return nil, offlineWarning, ErrDolphinVersionConflict
	}
	restoreGraphForWriteBack(refreshed, saved)
	if err := assertGraphSafeToWrite(refreshed, saved); err != nil {
		return nil, offlineWarning, wrapOfflineWarning(offlineWarning, err)
	}
	return refreshed, offlineWarning, nil
}
