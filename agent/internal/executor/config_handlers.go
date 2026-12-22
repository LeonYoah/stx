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

package executor

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"

	pb "github.com/LeonYoah/stx/agent"
	"github.com/LeonYoah/stx/agent/internal/config"
	"github.com/LeonYoah/stx/agent/internal/discovery"
	"github.com/LeonYoah/stx/agent/internal/process"
	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
)

type ConfigHandlers struct {
	configManager *config.Manager
}

func NewConfigHandlers() *ConfigHandlers {
	return &ConfigHandlers{
		configManager: config.NewManager(),
	}
}

func (h *ConfigHandlers) RegisterHandlers(executor *CommandExecutor) {
	executor.RegisterHandler(pb.CommandType_PULL_CONFIG, h.HandlePullConfig)
	executor.RegisterHandler(pb.CommandType_UPDATE_CONFIG, h.HandleUpdateConfig)
	executor.RegisterHandler(pb.CommandType_ROLLBACK_CONFIG, h.HandleRollbackConfig)
}

func (h *ConfigHandlers) HandlePullConfig(ctx context.Context, cmd *pb.CommandRequest, reporter ProgressReporter) (*pb.CommandResponse, error) {
	if cmd.Parameters["config_type"] == "adoption_check" {
		return h.repair(ctx, cmd, false), nil
	}
	installDir := cmd.Parameters["install_dir"]
	configType := cmd.Parameters["config_type"]

	if installDir == "" {
		return CreateErrorResponse(cmd.CommandId, "install_dir parameter is required"), nil
	}
	if configType == "" {
		return CreateErrorResponse(cmd.CommandId, "config_type parameter is required"), nil
	}

	if reporter != nil {
		reporter.Report(10, "Starting to pull config file...")
	}

	result, err := h.configManager.PullConfig(installDir, configType)
	if err != nil {
		return CreateErrorResponse(cmd.CommandId, err.Error()), nil
	}

	if !result.Success {
		return CreateErrorResponse(cmd.CommandId, result.Message), nil
	}

	if reporter != nil {
		reporter.Report(100, "Config file pulled successfully")
	}

	return CreateSuccessResponse(cmd.CommandId, result.ToJSON()), nil
}

func (h *ConfigHandlers) HandleUpdateConfig(ctx context.Context, cmd *pb.CommandRequest, reporter ProgressReporter) (*pb.CommandResponse, error) {
	if cmd.Parameters["config_type"] == "adoption_check" {
		return h.repair(ctx, cmd, true), nil
	}
	installDir := cmd.Parameters["install_dir"]
	configType := cmd.Parameters["config_type"]
	content := cmd.Parameters["content"]
	backupStr := cmd.Parameters["backup"]

	if installDir == "" {
		return CreateErrorResponse(cmd.CommandId, "install_dir parameter is required"), nil
	}
	if configType == "" {
		return CreateErrorResponse(cmd.CommandId, "config_type parameter is required"), nil
	}
	if content == "" {
		return CreateErrorResponse(cmd.CommandId, "content parameter is required"), nil
	}

	backup := backupStr == "true"

	if reporter != nil {
		reporter.Report(10, "Starting to update config file...")
	}

	result, err := h.configManager.UpdateConfig(installDir, configType, content, backup)
	if err != nil {
		return CreateErrorResponse(cmd.CommandId, err.Error()), nil
	}

	if !result.Success {
		return CreateErrorResponse(cmd.CommandId, result.Message), nil
	}

	if reporter != nil {
		reporter.Report(100, "Config file updated successfully")
	}

	return CreateSuccessResponse(cmd.CommandId, result.ToJSON()), nil
}

func (h *ConfigHandlers) HandleRollbackConfig(ctx context.Context, cmd *pb.CommandRequest, reporter ProgressReporter) (*pb.CommandResponse, error) {
	installDir := cmd.Parameters["install_dir"]
	configType := cmd.Parameters["config_type"]
	backupPath := cmd.Parameters["backup_path"]

	if installDir == "" {
		return CreateErrorResponse(cmd.CommandId, "install_dir parameter is required"), nil
	}
	if configType == "" {
		return CreateErrorResponse(cmd.CommandId, "config_type parameter is required"), nil
	}
	if backupPath == "" {
		return CreateErrorResponse(cmd.CommandId, "backup_path parameter is required"), nil
	}

	if reporter != nil {
		reporter.Report(10, "Starting to rollback config file...")
	}

	pullResult, err := h.configManager.PullConfig(installDir, configType)
	if err != nil {
		return CreateErrorResponse(cmd.CommandId, err.Error()), nil
	}

	result, err := h.configManager.UpdateConfig(installDir, configType, pullResult.Content, false)
	if err != nil {
		return CreateErrorResponse(cmd.CommandId, err.Error()), nil
	}

	if !result.Success {
		return CreateErrorResponse(cmd.CommandId, result.Message), nil
	}

	if reporter != nil {
		reporter.Report(100, "Config file rolled back successfully")
	}

	responseData := map[string]interface{}{
		"success": true,
		"message": "Config file rolled back successfully",
	}
	responseJSON, _ := json.Marshal(responseData)
	return CreateSuccessResponse(cmd.CommandId, string(responseJSON)), nil
}

func (h *ConfigHandlers) repair(ctx context.Context, cmd *pb.CommandRequest, apply bool) *pb.CommandResponse {
	p := cmd.Parameters
	dir, role, kind := p["install_dir"], p["role"], p["file"]
	reject := func() *pb.CommandResponse {
		return CreateErrorResponse(cmd.CommandId, "cannot verify active configuration or safely back up and update it")
	}
	if apply != (p["revision"] != "") || ctx.Err() != nil || !filepath.IsAbs(dir) || (role != "hybrid" && role != "master" && role != "worker") || (kind != precheck.Hazelcast && kind != precheck.Engine) {
		return reject()
	}
	pid, line, err := process.FindSeaTunnelProcess(ctx, dir, role)
	if err != nil || pid <= 0 || !discovery.NewProcessScanner().MatchesNode(line, dir, role) {
		return reject()
	}
	active := discovery.ActiveHazelcastConfig(line)
	path := discovery.HazelcastPath(dir, role, active)
	port, err := strconv.Atoi(p["port"])
	if err != nil || port <= 0 || discovery.NewConfigReader().ReadHazelcastPortPrefer(dir, role, active) != port {
		return reject()
	}
	if kind == precheck.Engine {
		path = filepath.Join(dir, "config", precheck.EngineFile)
	}
	version := discovery.NewVersionDetector().DetectVersion(dir)
	if !verifiedRepairVersions(p["version"], version) || ctx.Err() != nil {
		return reject()
	}
	output, err := h.configManager.RepairConfig(config.RepairTarget{Dir: dir, Path: path, Kind: kind, PID: pid, Version: version}, p["revision"])
	if err != nil {
		return reject()
	}
	return CreateSuccessResponse(cmd.CommandId, output)
}

func verifiedRepairVersions(registered, detected string) bool {
	return seatunnelmeta.IsParseableVersion(registered) && seatunnelmeta.IsParseableVersion(detected) && seatunnelmeta.CompareVersions(registered, detected) == 0
}
