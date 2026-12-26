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

package migrator

import (
	"testing"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	"github.com/LeonYoah/stx/internal/apps/host"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/testutil/dbtest"
	"github.com/stretchr/testify/require"
)

func TestWholeSTXEnvironmentMigration(t *testing.T) {
	database, _ := dbtest.Open(t, dbtest.WithPrefix("whole_stx_env"))
	require.NoError(t, MigrateWithDB(database, database.Dialector.Name()))

	mig := database.Migrator()
	require.True(t, mig.HasTable(&audit.AuditLog{}))
	require.True(t, mig.HasColumn(&audit.AuditLog{}, "environment"))
	require.True(t, mig.HasIndex(&audit.AuditLog{}, "Environment"))

	require.True(t, mig.HasTable(&diagnostics.InspectionAutoPolicy{}))
	require.True(t, mig.HasColumn(&diagnostics.InspectionAutoPolicy{}, "environment"))
	require.True(t, mig.HasIndex(&diagnostics.InspectionAutoPolicy{}, "Environment"))

	require.True(t, mig.HasTable(&monitoringapp.ClusterRuleEnvironmentOverride{}))
	require.True(t, mig.HasIndex(&monitoringapp.ClusterRuleEnvironmentOverride{}, "ux_monitoring_rule_env_override"))

	emptyCluster := cluster.Cluster{Name: "legacy-empty-cluster", DeploymentMode: cluster.DeploymentModeHybrid}
	prodCluster := cluster.Cluster{Name: "legacy-prod-cluster", Environment: "prod", DeploymentMode: cluster.DeploymentModeHybrid}
	hintCluster := cluster.Cluster{Name: "legacy-hint-cluster", DeploymentMode: cluster.DeploymentModeHybrid, Config: cluster.ClusterConfig{"env": "test"}}
	require.NoError(t, database.Create(&emptyCluster).Error)
	require.NoError(t, database.Create(&prodCluster).Error)
	require.NoError(t, database.Create(&hintCluster).Error)
	require.NoError(t, database.Model(&emptyCluster).UpdateColumn("environment", "").Error)
	require.NoError(t, database.Model(&hintCluster).UpdateColumn("environment", "").Error)

	emptyHost := host.Host{Name: "legacy-empty-host"}
	testHost := host.Host{Name: "legacy-test-host", Environment: "test"}
	require.NoError(t, database.Create(&emptyHost).Error)
	require.NoError(t, database.Create(&testHost).Error)
	require.NoError(t, database.Model(&emptyHost).UpdateColumn("environment", "").Error)

	emptyConn := syncapp.SchedulerConnection{Name: "legacy-empty-conn", BaseURL: "http://ds.local"}
	prodConn := syncapp.SchedulerConnection{Name: "legacy-prod-conn", BaseURL: "http://ds-prod.local", Environment: "prod"}
	require.NoError(t, database.Create(&emptyConn).Error)
	require.NoError(t, database.Create(&prodConn).Error)
	require.NoError(t, database.Model(&emptyConn).UpdateColumn("environment", "").Error)

	require.NoError(t, database.Where("name IN ?", []string{"cluster_environment_v1", "resource_environment_default_dev_v1"}).Delete(&SchemaFlag{}).Error)
	require.NoError(t, MigrateWithDB(database, database.Dialector.Name()))

	var gotEmptyCluster, gotProdCluster, gotHintCluster cluster.Cluster
	require.NoError(t, database.First(&gotEmptyCluster, emptyCluster.ID).Error)
	require.Equal(t, "dev", gotEmptyCluster.Environment)
	require.NoError(t, database.First(&gotProdCluster, prodCluster.ID).Error)
	require.Equal(t, "prod", gotProdCluster.Environment)
	require.NoError(t, database.First(&gotHintCluster, hintCluster.ID).Error)
	require.Equal(t, "test", gotHintCluster.Environment)

	var gotEmptyHost, gotTestHost, gotRecheckHost host.Host
	require.NoError(t, database.First(&gotEmptyHost, emptyHost.ID).Error)
	require.Equal(t, "dev", gotEmptyHost.Environment)
	require.NoError(t, database.First(&gotTestHost, testHost.ID).Error)
	require.Equal(t, "test", gotTestHost.Environment)

	var gotEmptyConn, gotProdConn syncapp.SchedulerConnection
	require.NoError(t, database.First(&gotEmptyConn, emptyConn.ID).Error)
	require.Equal(t, "dev", gotEmptyConn.Environment)
	require.NoError(t, database.First(&gotProdConn, prodConn.ID).Error)
	require.Equal(t, "prod", gotProdConn.Environment)

	require.NoError(t, database.Model(&emptyHost).UpdateColumn("environment", "").Error)
	require.NoError(t, MigrateWithDB(database, database.Dialector.Name()))
	require.NoError(t, database.First(&gotRecheckHost, emptyHost.ID).Error)
	require.Empty(t, gotRecheckHost.Environment)
}
