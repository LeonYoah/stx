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

package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/auth"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type repairAgent struct {
	mockConfigAgentClient
	calls int
}

func (a *repairAgent) RepairConfig(_ context.Context, host uint, dir, role string, port int, version, file string) (bool, error) {
	a.calls++
	return host == 4 && dir == "/opt/st" && role == "worker" && port == 5912 && file == "hazelcast" && version == "2.3.13", nil
}

func TestRepairOnlyRegisteredStandaloneNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	a := &repairAgent{}
	s := &Service{repo: NewRepository(db), configAgentClient: a}
	ctx := context.Background()
	c := &Cluster{Name: "physical", Version: "2.3.13", Nodes: []ClusterNode{{HostID: 4, InstallDir: "/opt/st", Role: NodeRoleWorker, HazelcastPort: 5912}}}
	require.NoError(t, db.Create(c).Error)
	node := c.Nodes[0].ID
	other := &Cluster{Name: "external", InfraType: "kubernetes", Nodes: []ClusterNode{{HostID: 4, InstallDir: "/opt/st", Role: NodeRoleWorker, HazelcastPort: 5912}}}
	require.NoError(t, db.Create(other).Error)
	_, err := s.RepairNodeConfig(ctx, c.ID, node, "../seatunnel.yaml")
	require.Error(t, err)
	_, err = s.RepairNodeConfig(ctx, c.ID, other.Nodes[0].ID, "hazelcast")
	require.Error(t, err)
	_, err = s.RepairNodeConfig(ctx, other.ID, other.Nodes[0].ID, "hazelcast")
	require.Error(t, err)
	require.Zero(t, a.calls)
	changed, err := s.RepairNodeConfig(ctx, c.ID, node, "hazelcast")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, 1, a.calls)
	require.Zero(t, a.pushCalls)
}

func TestRepairRechecksStoredVersionBeforeDispatch(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	a := &repairAgent{}
	s := &Service{repo: NewRepository(db), configAgentClient: a}
	c := &Cluster{Name: "version-change", Version: "2.3.13", Nodes: []ClusterNode{{HostID: 4, InstallDir: "/opt/st", Role: NodeRoleWorker, HazelcastPort: 5912}}}
	require.NoError(t, db.Create(c).Error)
	for _, version := range []string{"not-a-version", "unknown", "", "  ", "V3.x.9"} {
		require.NoError(t, db.Model(c).Update("version", version).Error)
		for _, kind := range []string{"seatunnel", "hazelcast"} {
			changed, err := s.RepairNodeConfig(context.Background(), c.ID, c.Nodes[0].ID, kind)
			require.Error(t, err, version)
			require.False(t, changed)
		}
	}
	require.Zero(t, a.calls)
	require.NoError(t, db.Model(c).Update("version", "V2.3.13+build.1").Error)
	_, err := s.RepairNodeConfig(context.Background(), c.ID, c.Nodes[0].ID, "seatunnel")
	require.NoError(t, err)
	require.Equal(t, 1, a.calls)
}

func TestRepairConfirmationDoesNotAuthorizeInvalidatedVersion(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	require.NoError(t, db.AutoMigrate(&executionapp.Execution{}, &executionapp.Confirmation{}))
	c := &Cluster{Name: "confirmed", Version: "3.0.0", Nodes: []ClusterNode{{HostID: 4, InstallDir: "/opt/st", Role: NodeRoleWorker, HazelcastPort: 5912}}}
	require.NoError(t, db.Create(c).Error)
	a := &repairAgent{}
	h := appconfig.NewHandler(nil)
	h.SetRepairer(&Service{repo: NewRepository(db), configAgentClient: a})
	h.SetExecutionService(executionapp.NewService(executionapp.NewRepository(db), executionapp.NewProviderRegistry()))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 3, IsActive: true, IsAdmin: true})
		c.Next()
	})
	router.POST("/clusters/:id/configs/repair", auth.AdminRequired(), h.RepairNodeConfig)
	for _, kind := range []string{"seatunnel", "hazelcast"} {
		require.NoError(t, db.Model(c).Update("version", "3.0.0").Error)
		send := func(confirmation string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("POST", fmt.Sprintf("/clusters/%d/configs/repair", c.ID), strings.NewReader(fmt.Sprintf(`{"node_id":%d,"file":%q}`, c.Nodes[0].ID, kind)))
			r.Header.Set("Idempotency-Key", "confirm-"+kind)
			r.Header.Set("X-STX-Confirm", "true")
			r.Header.Set("X-STX-Client", "cli")
			r.Header.Set("X-STX-Confirmation-ID", confirmation)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			return w
		}
		w := send("")
		require.Equal(t, 428, w.Code, w.Body.String())
		var result struct {
			Data executionapp.ConfirmationData `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.NotEmpty(t, result.Data.ConfirmationID)
		require.NoError(t, db.Model(c).Update("version", "not-a-version").Error)
		w = send(result.Data.ConfirmationID)
		require.Equal(t, 409, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "SeaTunnel")
		require.NotContains(t, w.Body.String(), "not-a-version")
		require.NotContains(t, w.Body.String(), "rolling_restart_required")
		require.Zero(t, a.calls)
	}
}
