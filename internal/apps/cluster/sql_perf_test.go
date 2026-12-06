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
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestSQLQueryCount_ListClusters(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&Cluster{}, &ClusterNode{}); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}

	for i := 0; i < 15; i++ {
		c := &Cluster{
			Name:           fmt.Sprintf("cluster-%02d", i),
			DeploymentMode: DeploymentModeHybrid,
			Status:         ClusterStatusRunning,
			Config:         ClusterConfig{"jvm": map[string]any{"xmx": "2g"}},
		}
		if err := database.Create(c).Error; err != nil {
			t.Fatalf("create cluster failed: %v", err)
		}
		for n := 0; n < 2; n++ {
			node := &ClusterNode{
				ClusterID: c.ID,
				HostID:    uint(i*10 + n + 1),
				Role:      NodeRoleMasterWorker,
				Status:    NodeStatusRunning,
			}
			if err := database.Create(node).Error; err != nil {
				t.Fatalf("create node failed: %v", err)
			}
		}
	}

	var count atomic.Int64
	if err := database.Callback().Query().After("gorm:query").Register("cluster_sql_perf", func(_ *gorm.DB) {
		count.Add(1)
	}); err != nil {
		t.Fatalf("register callback failed: %v", err)
	}

	service := NewService(NewRepository(database), nil, nil)
	count.Store(0)
	items, total, _, err := service.ListWithInfoAndWarnings(context.Background(), &ClusterFilter{Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListWithInfoAndWarnings failed: %v", err)
	}
	if total != 15 || len(items) != 15 {
		t.Fatalf("expected 15 clusters, got total=%d len=%d", total, len(items))
	}
	if q := count.Load(); q > 5 {
		t.Fatalf("ListWithInfoAndWarnings executed %d SQL queries for 15 clusters/30 nodes, want <= 5", q)
	}
}
