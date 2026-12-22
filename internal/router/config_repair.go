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

package router

import (
	"context"
	"encoding/hex"
	"strconv"
	"time"

	pb "github.com/LeonYoah/stx/internal/proto/agent"
	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
)

func (a *configAgentClientAdapter) RepairConfig(ctx context.Context, hostID uint, dir, role string, port int, version, file string) (bool, error) {
	h, err := a.hostService.Get(ctx, hostID)
	if err != nil || h == nil || h.AgentID == "" || a.manager == nil {
		return false, precheck.ErrUnsafe
	}
	params := map[string]string{"install_dir": dir, "config_type": "adoption_check", "role": role, "port": strconv.Itoa(port), "version": version, "file": file}
	plan, err := a.manager.SendCommand(ctx, h.AgentID, pb.CommandType_PULL_CONFIG, params, 30*time.Second)
	if err != nil || plan == nil || plan.Status != pb.CommandStatus_SUCCESS || len(plan.Output) != 64 {
		return false, precheck.ErrUnsafe
	}
	if _, err = hex.DecodeString(plan.Output); err != nil {
		return false, precheck.ErrUnsafe
	}
	params["revision"] = plan.Output
	result, err := a.manager.SendCommand(ctx, h.AgentID, pb.CommandType_UPDATE_CONFIG, params, 30*time.Second)
	if err != nil || result == nil || result.Status != pb.CommandStatus_SUCCESS || (result.Output != "updated" && result.Output != "unchanged") {
		return false, precheck.ErrUnsafe
	}
	return result.Output == "updated", nil
}
