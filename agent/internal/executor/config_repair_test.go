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
	"testing"

	pb "github.com/LeonYoah/stx/agent"
	"github.com/stretchr/testify/require"
)

func TestConfigRepairRejectsUnverifiedUpdate(t *testing.T) {
	h := NewConfigHandlers()
	params := map[string]string{"config_type": "adoption_check", "install_dir": t.TempDir(), "file": "seatunnel", "role": "master", "port": "5801"}
	cmd := &pb.CommandRequest{Parameters: params}
	response, err := h.HandleUpdateConfig(context.Background(), cmd, nil)
	require.NoError(t, err)
	require.NotEqual(t, pb.CommandStatus_SUCCESS, response.Status)
	params["revision"] = "untrusted"
	response, err = h.HandlePullConfig(context.Background(), cmd, nil)
	require.NoError(t, err)
	require.NotEqual(t, pb.CommandStatus_SUCCESS, response.Status)
	params["file"] = "../../secret.yaml"
	response, err = h.HandleUpdateConfig(context.Background(), cmd, nil)
	require.NoError(t, err)
	require.NotEqual(t, pb.CommandStatus_SUCCESS, response.Status)
}
