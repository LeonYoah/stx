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

package config

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type repairSpy struct{ calls int }

func (s *repairSpy) RepairNodeConfig(_ context.Context, clusterID, nodeID uint, kind string) (bool, error) {
	s.calls++
	return clusterID == 4 && nodeID == 9 && kind == "hazelcast", nil
}

func TestRepairRequiresAdminConfirmationAndSafeBody(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&executionapp.Execution{}, &executionapp.Confirmation{}))
	spy := &repairSpy{}
	h := NewHandler(nil)
	h.SetRepairer(spy)
	h.SetExecutionService(executionapp.NewService(executionapp.NewRepository(db), executionapp.NewProviderRegistry()))
	u := &auth.User{ID: 3, IsActive: true}
	router := gin.New()
	router.Use(func(c *gin.Context) { auth.SetUserToContext(c, u); c.Next() })
	router.POST("/clusters/:id/configs/repair", auth.AdminRequired(), h.RepairNodeConfig)
	send := func(body, confirmation string, confirmed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/clusters/4/configs/repair", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", "test-repair")
		r.Header.Set("X-STX-Client", "cli")
		if confirmed {
			r.Header.Set("X-STX-Confirm", "true")
		}
		r.Header.Set("X-STX-Confirmation-ID", confirmation)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	body := `{"node_id":9,"file":"hazelcast"}`
	require.Equal(t, 403, send(body, "", true).Code)
	u.IsAdmin = true
	require.Equal(t, 403, send(body, "", false).Code)
	for _, invalid := range []string{`{"node_id":9,"file":"../hazelcast.yaml"}`, `{"node_id":9,"file":"hazelcast","content":"overwrite"}`, `{"node_id":9,"file":"hazelcast","restart":true}`} {
		require.Equal(t, 400, send(invalid, "", true).Code)
	}
	w := send(body, "", true)
	require.Equal(t, 428, w.Code, w.Body.String())
	var result struct {
		Data executionapp.ConfirmationData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	confirmation := result.Data.ConfirmationID
	require.NotEmpty(t, confirmation)
	require.Zero(t, spy.calls)
	for range 2 {
		w = send(body, confirmation, true)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"rolling_restart_required":true`)
	}
	require.Equal(t, 1, spy.calls)
	require.Equal(t, 409, send(`{"node_id":10,"file":"hazelcast"}`, confirmation, true).Code)
	require.Equal(t, 1, spy.calls)
}
