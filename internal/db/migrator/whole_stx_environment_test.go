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
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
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
	require.NoError(t, MigrateWithDB(database, database.Dialector.Name()))
}
