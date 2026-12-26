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

package discovery

import (
	"testing"

	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
	"github.com/stretchr/testify/require"
)

func TestDiscoveryRetainsPartialChecksAndLegacy(t *testing.T) {
	nodes := BuildClustersFromProcesses([]*DiscoveredProcess{{Role: "master", InstallDir: "/opt/st"}, {Role: "worker", InstallDir: "/opt/st", ConfigChecks: []precheck.Check{{Status: "missing"}}}})[0].Nodes
	require.Nil(t, nodes[0].ConfigChecks)
	require.Equal(t, "missing", nodes[1].ConfigChecks[0].Status)
}
