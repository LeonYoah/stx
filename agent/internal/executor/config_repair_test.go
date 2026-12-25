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

func TestConfigRepairVerifiesBothVersionSources(t *testing.T) {
	for _, v := range []string{"not-a-version", "", "unknown", "2.x.0"} {
		require.False(t, verifiedRepairVersions(v, "3.0.0"))
		require.False(t, verifiedRepairVersions("3.0.0", v))
	}
	require.False(t, verifiedRepairVersions("2.3.8", "2.3.13"))
	require.True(t, verifiedRepairVersions(" V3.0.0 ", "v3.0.0"))
	require.True(t, verifiedRepairVersions("V2.3.13-SNAPSHOT", "2.3.13-SNAPSHOT"))
}
