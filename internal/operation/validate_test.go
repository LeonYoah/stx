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

package operation

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRegistryIsValid(t *testing.T) {
	require.NoError(t, Validate(Registry(), RouteExceptions()))
}

func TestValidateRejectsDuplicateOperationID(t *testing.T) {
	specs := Registry()
	duplicate := specs[0]
	duplicate.CommandPath = []string{"health", "duplicate"}
	duplicate.Route = "/api/v1/health/duplicate"

	err := Validate(append(specs, duplicate), nil)
	require.ErrorContains(t, err, "duplicate operation_id")
}

func TestValidateRejectsCommandConflict(t *testing.T) {
	specs := Registry()
	conflict := specs[0]
	conflict.ID = "health.duplicate"
	conflict.Route = "/api/v1/health/duplicate"

	err := Validate(append(specs, conflict), nil)
	require.ErrorContains(t, err, "command path")
}

func TestValidateRejectsInvalidRevision(t *testing.T) {
	specs := Registry()
	specs[0].Revision = 0

	err := Validate(specs, nil)
	require.ErrorContains(t, err, "invalid revision")
}

func TestValidateRejectsGeneratedCLIWithoutSummary(t *testing.T) {
	specs := Registry()
	for index := range specs {
		if specs[index].GeneratedCLI {
			specs[index].Summary = ""
			err := Validate(specs, RouteExceptions())
			require.ErrorContains(t, err, "generated CLI command has no summary")
			return
		}
	}
	t.Fatal("登记表缺少生成式 CLI 操作 / registry has no generated CLI operation")
}

func TestValidateRejectsGeneratedDeleteCLI(t *testing.T) {
	specs := Registry()
	for index := range specs {
		if specs[index].GeneratedCLI {
			specs[index].Method = http.MethodDelete
			err := Validate(specs, RouteExceptions())
			require.Error(t, err)
			require.Contains(t, err.Error(), "DELETE operations cannot be exposed through CLI")
			return
		}
	}
	t.Fatal("测试登记中缺少可生成 CLI 的操作 / generated CLI operation missing from test registry")
}

func TestValidateRejectsRepeatedNonQueryInput(t *testing.T) {
	specs := Registry()
	specs[0].Input = []InputSpec{{
		Name:        "id",
		Location:    InputPath,
		Required:    true,
		Repeated:    true,
		Description: "Resource ID",
	}}

	err := Validate(specs, RouteExceptions())
	require.ErrorContains(t, err, "can only be repeated at query location")
}

func TestRegistryContainsGeneratedCLIReadBatches(t *testing.T) {
	require.Len(t, Registry(), 359)

	expected := map[string]struct{}{
		"auth.user-info.get": {}, "auth.profile.update": {}, "admin.user.list": {}, "admin.user.get": {}, "admin.token.list": {}, "admin.retention.get": {}, "admin.retention.set": {},
		"dashboard.overview.get": {}, "dashboard.stats.get": {},
		"dashboard.cluster.list": {}, "dashboard.host.list": {}, "dashboard.activity.list": {}, "dashboard.home.summary": {}, "dashboard.home.clusters": {}, "dashboard.home.jobs": {}, "dashboard.home.volume": {}, "dashboard.home.cluster-detail": {}, "dashboard.home.hosts": {},
		"host.list": {}, "host.get": {}, "host.agent.install-command.get": {}, "host.agent-endpoint.get": {}, "host.agent-endpoint.update": {}, "cluster.list": {}, "cluster.get": {},
		"host.discovery.process.list": {},
		"cluster.node.list":           {}, "cluster.status.get": {}, "config.cluster.list": {},
		"cluster.java-proxy.config": {}, "cluster.webui.endpoints": {},
		"cluster.health.list": {}, "cluster.runtime-storage.get": {},
		"cluster.runtime-storage.validate": {}, "cluster.runtime-storage.list": {},
		"cluster.runtime-storage.preview": {}, "cluster.runtime-storage.checkpoint.inspect": {},
		"cluster.runtime-storage.imap.inspect": {}, "installer.runtime-storage.validate": {},
		"cluster.node.logs": {}, "cluster.logs.search": {}, "host.java-runtimes.list": {}, "cluster.node.java-runtime": {},
		"cluster.start": {}, "cluster.stop": {}, "cluster.restart": {},
		"cluster.node.start": {}, "cluster.node.stop": {}, "cluster.node.restart": {},
		"cluster.java-proxy.status": {}, "cluster.java-proxy.logs": {},
		"cluster.java-proxy.start": {}, "cluster.java-proxy.stop": {}, "cluster.java-proxy.restart": {},
		"config.get": {}, "config.version.list": {},
		"host.install.status.get": {}, "cluster.plugin.list": {}, "cluster.plugin.progress.get": {},
		"package.list": {}, "package.get": {}, "package.version.refresh": {}, "package.download.list": {}, "package.download.get": {},
		"package.offline-bundle.list": {}, "package.registry.list": {}, "package.registry.tags": {},
		"plugin.list": {}, "plugin.get": {}, "plugin.local.list": {}, "plugin.download.list": {},
		"plugin.download.status.get": {}, "plugin.dependency.list": {}, "plugin.official-dependency.list": {},
		"stupgrade.plan.get": {}, "stupgrade.task.list": {}, "stupgrade.task.get": {},
		"stupgrade.task.steps": {}, "stupgrade.task.logs": {},
		"monitoring.overview.get": {}, "monitoring.cluster.overview.get": {}, "monitoring.cluster.k8s-resources.get": {},
		"monitoring.alert-policy.list": {}, "monitoring.alert-policy.execution.list": {},
		"monitoring.alert-instance.list": {}, "monitoring.remote-alert.list": {},
		"monitoring.cluster-rule.list": {}, "monitoring.cluster-rule.get": {},
		"monitoring.integration.status": {}, "monitoring.alert-rule.catalog": {},
		"monitoring.notifiable-user.list": {}, "monitoring.notification-defaults.get": {},
		"monitoring.platform-health.get": {}, "monitoring.platform.get": {},
		"monitoring.notification-channel.list":  {},
		"monitoring.notification-delivery.list": {},
		"monitor.config.get":                    {}, "monitor.event.list": {}, "monitor.event.stats": {},
		"diagnostics.bootstrap.get": {}, "diagnostics.inspection.list": {}, "diagnostics.inspection.get": {},
		"diagnostics.inspection-cleanup.get": {}, "diagnostics.inspection-cleanup.update": {},
		"diagnostics.resource.list": {}, "diagnostics.resource.get": {},
		"diagnostics.task.list": {}, "diagnostics.task.get": {}, "diagnostics.task.steps": {}, "diagnostics.task.logs": {},
		"diagnostics.task.artifacts":   {},
		"diagnostics.error.group.list": {}, "diagnostics.error.event.list": {}, "diagnostics.error.group.get": {},
		"diagnostics.auto-policy.template.list": {}, "diagnostics.auto-policy.list": {}, "diagnostics.auto-policy.get": {},
		"diagnostics.troubleshooting-memory.list": {}, "diagnostics.troubleshooting-memory.get": {},
		"sync.tree": {}, "sync.task.list": {}, "sync.task.get": {},
		"sync.task.version.list":   {},
		"sync.task.dolphin.status": {}, "sync.task.dolphin.script": {},
		"sync.job.list": {}, "sync.job.sparklines": {}, "sync.job.get": {}, "sync.job.logs": {},
		"sync.job.checkpoint": {}, "sync.job.preview": {}, "sync.job.realtime": {}, "sync.job.plan-dag": {}, "sync.job.source-metadata": {}, "sync.job.timeseries": {}, "sync.job.events": {}, "sync.job.k8s-events": {},
		"sync.event-channel.get": {}, "sync.task.alert.get": {}, "sync.job-cleanup.get": {}, "sync.job-cleanup.set": {}, "sync.job-cleanup.run": {}, "sync.analysis.get": {}, "sync.analysis.cancel": {}, "sync.task.connection-test.start": {}, "sync.task.dag-analysis.start": {}, "sync.task.sink-savemode-analysis.start": {},
		"sync.variable.list":             {},
		"sync.scheduler.connection.list": {}, "sync.scheduler.connection.projects": {}, "sync.scheduler.connection.tenants": {},
		"sync.scheduler.connection.workflows": {}, "sync.scheduler.connection.workflow.get": {},
		"audit.command.list": {}, "audit.command.get": {}, "audit.log.list": {}, "audit.log.get": {},
		"host.test-connection": {}, "host.k8s-namespaces": {}, "host.k8s-namespace-objects": {}, "host.k8s-node-scheduling": {}, "host.k8s-discover": {},
		"host.k8s-local": {}, "host.k8s-local-register": {},
		"cluster.k8s-scale": {}, "cluster.k8s-rollout-restart": {}, "cluster.k8s-upgrade-image": {},
		"cluster.k8s-java-proxy-retry": {}, "cluster.k8s-pods": {}, "cluster.k8s-configmap": {},
		"cluster.k8s-workload-spec":   {},
		"cluster.k8s-config-defaults": {}, "cluster.k8s-applications": {},
	}
	actual := make(map[string]struct{})
	for _, spec := range Registry() {
		if spec.GeneratedCLI {
			actual[spec.ID] = struct{}{}
		}
	}
	require.Equal(t, expected, actual)
}

func TestRegistryContainsDebugPprofDownload(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}
	spec, exists := byID["debug.pprof.get"]
	require.True(t, exists)
	require.False(t, spec.GeneratedCLI)
	require.True(t, spec.AdminOnly)
	require.Equal(t, "GET", spec.Method)
	require.Equal(t, "/api/v1/debug/pprof/:name", spec.Route)
	require.Equal(t, ModeDownload, spec.Mode)
	require.Equal(t, []string{"debug", "pprof"}, spec.CommandPath)
}

func TestRegistryContainsConfigWriteOperations(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}
	for _, operationID := range []string{"config.cluster.repair", "config.normalize", "config.update", "config.rollback", "config.promote", "config.sync", "config.push", "config.cluster.init", "config.cluster.sync-all"} {
		spec, exists := byID[operationID]
		require.True(t, exists, operationID)
		require.False(t, spec.GeneratedCLI, operationID)
		require.NotEmpty(t, spec.CommandPath, operationID)
	}
	require.True(t, byID["config.cluster.repair"].AdminOnly)
	require.Equal(t, RiskR2, byID["config.cluster.repair"].Risk)
	require.Equal(t, RiskR0, byID["config.normalize"].Risk)
	require.Equal(t, RiskR2, byID["config.promote"].Risk)
	require.Equal(t, RiskR2, byID["config.push"].Risk)
	require.Equal(t, RiskR2, byID["config.cluster.sync-all"].Risk)
}

func TestRegistryContainsMonitorConfigWriteOperation(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}
	spec, exists := byID["monitor.config.update"]
	require.True(t, exists)
	require.False(t, spec.GeneratedCLI)
	require.Equal(t, "PUT", spec.Method)
	require.Equal(t, RiskR1, spec.Risk)
	require.NotNil(t, spec.Impact)
}

func TestMonitoringReadOperationsExposeSupportedFilters(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	expectedQueries := map[string][]string{
		"monitoring.alert-policy.list":           {"policy_type", "task_id"},
		"monitoring.alert-policy.execution.list": {"status", "event_type", "start_time", "end_time", "page", "page_size"},
		"monitoring.alert-instance.list":         {"source_type", "scope", "cluster_id", "environment", "severity", "status", "lifecycle_status", "handling_status", "start_time", "end_time", "page", "page_size"},
		"monitoring.remote-alert.list":           {"cluster_id", "status", "start_time", "end_time", "page", "page_size"},
		"monitoring.notification-delivery.list":  {"policy_id", "channel_id", "status", "event_type", "cluster_id", "environment", "start_time", "end_time", "page", "page_size"},
	}

	for operationID, names := range expectedQueries {
		spec, exists := byID[operationID]
		require.True(t, exists, operationID)
		queryNames := make([]string, 0, len(spec.Input))
		hasPathInput := false
		for _, input := range spec.Input {
			if input.Location == InputQuery {
				queryNames = append(queryNames, input.Name)
			}
			if input.Location == InputPath {
				hasPathInput = true
			}
		}
		require.Equal(t, names, queryNames, operationID)
		if !hasPathInput {
			require.NotContains(t, spec.Example, " list 1", operationID)
		}
	}
}

func TestDiagnosticsInspectionListExposesAutoPolicyFilter(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}
	spec, exists := byID["diagnostics.inspection.list"]
	require.True(t, exists)
	queryNames := make([]string, 0, len(spec.Input))
	for _, input := range spec.Input {
		if input.Location == InputQuery {
			queryNames = append(queryNames, input.Name)
		}
	}
	require.Contains(t, queryNames, "auto_policy_id")
	require.Contains(t, queryNames, "trigger_source")
}

func TestRegistryContainsClusterWriteOperations(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	for _, operationID := range []string{
		"cluster.create", "cluster.update", "cluster.delete", "cluster.node.add", "cluster.node.add-batch",
		"cluster.node.update", "cluster.node.remove", "cluster.node.precheck", "cluster.start", "cluster.stop",
		"cluster.restart", "cluster.node.start", "cluster.node.stop", "cluster.node.restart",
		"cluster.java-proxy.start", "cluster.java-proxy.stop", "cluster.java-proxy.restart",
	} {
		spec, exists := byID[operationID]
		require.True(t, exists, operationID)
		require.NotEqual(t, RiskR0, spec.Risk, operationID)
		require.NotNil(t, spec.Impact, operationID)
	}

	require.False(t, byID["cluster.create"].GeneratedCLI)
	require.False(t, byID["cluster.node.precheck"].GeneratedCLI)
	require.False(t, byID["cluster.delete"].GeneratedCLI)
	require.Empty(t, byID["cluster.delete"].CommandPath)
	require.False(t, byID["cluster.node.remove"].GeneratedCLI)
	require.Empty(t, byID["cluster.node.remove"].CommandPath)
	require.True(t, byID["host.delete"].ID == "host.delete")
	require.Equal(t, RiskR2, byID["host.delete"].Risk)
	require.False(t, byID["host.delete"].GeneratedCLI)
	require.Empty(t, byID["host.delete"].CommandPath)
	require.True(t, byID["cluster.restart"].GeneratedCLI)
	require.False(t, byID["cluster.log-mode.update"].GeneratedCLI)
}

func TestRegistryNeverGeneratesDeleteOperations(t *testing.T) {
	for _, spec := range Registry() {
		if spec.Method == "DELETE" {
			require.False(t, spec.GeneratedCLI, spec.ID)
			require.Empty(t, spec.CommandPath, spec.ID)
		}
	}
}

func TestRegistryContainsHostInstallOperations(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	precheck := byID["host.precheck"]
	require.Equal(t, RiskR0, precheck.Risk)
	require.True(t, precheck.UsesAgent)
	require.False(t, precheck.GeneratedCLI)

	for _, operationID := range []string{"host.install.start", "host.install.retry", "host.install.cancel"} {
		spec, exists := byID[operationID]
		require.True(t, exists, operationID)
		require.Equal(t, RiskR1, spec.Risk, operationID)
		require.True(t, spec.UsesAgent, operationID)
		require.NotNil(t, spec.Impact, operationID)
		require.False(t, spec.GeneratedCLI, operationID)
	}
}

func TestRegistryContainsHostWriteOperations(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	for _, operationID := range []string{"host.create", "host.update"} {
		spec, exists := byID[operationID]
		require.True(t, exists, operationID)
		require.Equal(t, RiskR1, spec.Risk, operationID)
		require.False(t, spec.GeneratedCLI, operationID)
		require.NotNil(t, spec.Impact, operationID)
	}
}

func TestRegistryPluginDownloadStatusSupportsRepeatedProfiles(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	spec := byID["plugin.download.status.get"]
	require.Equal(t, "/api/v1/plugins/:name/download/status", spec.Route)
	require.Equal(t, []InputSpec{
		{Name: "name", Location: InputPath, Required: true, Description: "Plugin name"},
		{Name: "version", Location: InputQuery, Required: true, Description: "SeaTunnel version"},
		{Name: "profile_keys", Location: InputQuery, Repeated: true, Description: "Dependency profile key; may be specified more than once"},
	}, spec.Input)
}

func TestRegistryContainsDiscoveryOperationAndLegacyExceptions(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}
	discovery := byID["host.discovery.process.list"]
	require.Equal(t, "POST", discovery.Method)
	require.Equal(t, RiskR0, discovery.Risk)
	require.True(t, discovery.UsesAgent)
	require.NotNil(t, discovery.Impact)

	exceptions := make(map[string]RouteException)
	for _, exception := range RouteExceptions() {
		exceptions[exception.Method+" "+exception.Route] = exception
	}
	require.Len(t, RouteExceptions(), 37)
	require.Contains(t, exceptions, "GET /api/v1/version")
	require.Contains(t, exceptions, "POST /api/v1/sync/engine-events/:cluster_id")
	require.Contains(t, exceptions, "POST /api/v1/auth/login")
	require.Contains(t, exceptions, "POST /api/v1/auth/logout")
	require.Contains(t, exceptions, "GET /api/v1/oauth/login")
	require.Contains(t, exceptions, "GET /api/v1/oauth/providers")
	require.Contains(t, exceptions, "POST /api/v1/clusters/:id/runtime-storage/imap/cleanup")
	for _, route := range []string{
		"DELETE /api/v1/clusters/:id/plugins/:name",
		"DELETE /api/v1/diagnostics/auto-policies/:id",
		"DELETE /api/v1/monitoring/alert-policies/:id",
		"DELETE /api/v1/monitoring/cluster-rules/:key",
		"PUT /api/v1/monitoring/cluster-rules/:key/environments/:env",
		"DELETE /api/v1/monitoring/cluster-rules/:key/environments/:env",
		"DELETE /api/v1/monitoring/cluster-rules/:key/clusters/:clusterId",
		"DELETE /api/v1/monitoring/notification-channels/:id",
		"DELETE /api/v1/plugins/:name/dependencies/:depId",
		"DELETE /api/v1/plugins/:name/dependencies/disables/:disableId",
		"DELETE /api/v1/plugins/:name/local",
	} {
		require.Contains(t, exceptions, route)
	}
	require.Contains(t, exceptions, "POST /api/v1/hosts/:id/discover")
	require.NotContains(t, exceptions, "POST /api/v1/hosts/:id/discover/confirm")
	require.Equal(t, "/api/v1/hosts/:id/discover/confirm", byID["host.register-clusters"].Route)
	for _, route := range []string{
		"GET /api/v1/agent/install.sh",
		"GET /api/v1/agent/uninstall.sh",
		"GET /api/v1/agent/ca.crt",
		"GET /api/v1/agent/download",
		"GET /api/v1/agent/assets/stx-java-proxy.jar",
		"GET /api/v1/agent/assets/stx-java-proxy-v2.jar",
		"GET /api/v1/agent/assets/stx-java-proxy-v3.jar",
		"GET /api/v1/agent/assets/stx-java-proxy.sh",
		"GET /api/v1/agent/assets/stx-preview-sink.jar",
		"GET /api/v1/agent/assets/stx-preview-sink-v2.jar",
		"GET /api/v1/agent/assets/stx-preview-sink-v3.jar",
	} {
		require.Contains(t, exceptions, route)
	}
}

func TestRegistryJavaProxyConfigUsesPUTWithRequestBody(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	spec := byID["cluster.java-proxy.config"]
	require.Equal(t, http.MethodPut, spec.Method)
	require.True(t, spec.GeneratedCLI)
	require.Contains(t, spec.Input, InputSpec{Name: "request", Location: InputBody, Required: true, Description: "Complete Java Proxy configuration update request"})
}

func TestRegistryAdminUserOperations(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	list := byID["admin.user.list"]
	require.True(t, list.AdminOnly)
	require.Equal(t, []InputSpec{
		{Name: "current", Location: InputQuery, Required: true, Description: "Page number starting from 1"},
		{Name: "size", Location: InputQuery, Required: true, Description: "Page size from 1 to 100"},
		{Name: "username", Location: InputQuery, Required: false, Description: "Username prefix filter"},
		{Name: "is_active", Location: InputQuery, Required: false, Description: "Active state filter"},
		{Name: "is_admin", Location: InputQuery, Required: false, Description: "Administrator state filter"},
	}, list.Input)

	get := byID["admin.user.get"]
	require.True(t, get.AdminOnly)
	require.Equal(t, "/api/v1/admin/users/:id", get.Route)

	for _, operationID := range []string{"admin.user.create", "admin.user.update", "admin.user.delete"} {
		spec := byID[operationID]
		require.True(t, spec.AdminOnly)
		require.False(t, spec.GeneratedCLI)
		require.NotNil(t, spec.Impact)
	}
	require.Equal(t, RiskR1, byID["admin.user.create"].Risk)
	require.Equal(t, RiskR1, byID["admin.user.update"].Risk)
	require.Equal(t, RiskR2, byID["admin.user.delete"].Risk)

	listTokens := byID["admin.token.list"]
	require.True(t, listTokens.AdminOnly)
	require.True(t, listTokens.GeneratedCLI)
	require.Equal(t, "/api/v1/admin/cli-tokens", listTokens.Route)
	require.False(t, byID["admin.token.create"].GeneratedCLI)
	require.False(t, byID["admin.token.revoke"].GeneratedCLI)
	require.Equal(t, RiskR1, byID["admin.token.create"].Risk)
	require.Equal(t, RiskR1, byID["admin.token.revoke"].Risk)
}

func TestRegistryErrorGroupListExposesOccurrenceFilters(t *testing.T) {
	byID := make(map[string]OperationSpec)
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	spec := byID["diagnostics.error.group.list"]
	require.Contains(t, spec.Input, InputSpec{Name: "min_occurrences", Location: InputQuery, Description: "Minimum occurrence count (inclusive)"})
	require.Contains(t, spec.Input, InputSpec{Name: "max_occurrences", Location: InputQuery, Description: "Maximum occurrence count (inclusive)"})
	for _, input := range byID["diagnostics.error.event.list"].Input {
		require.NotContains(t, []string{"min_occurrences", "max_occurrences"}, input.Name)
	}
}

func TestValidateRejectsInvalidHelpExample(t *testing.T) {
	specs := Registry()
	specs[0].Example = "stx cluster list"

	err := Validate(specs, nil)
	require.ErrorContains(t, err, "example must start")
}

func TestValidateRejectsInvalidOutputExample(t *testing.T) {
	specs := Registry()
	specs[0].OutputExample = `{"data": {}}`

	err := Validate(specs, nil)
	require.ErrorContains(t, err, "missing the required result envelope")
}

func TestValidateRejectsNormalRouteException(t *testing.T) {
	exceptions := []RouteException{{
		Method: "GET",
		Route:  "/api/v1/example",
		Mode:   ModeNormal,
		Reason: "example",
	}}

	err := Validate(nil, exceptions)
	require.ErrorContains(t, err, "invalid exception mode")
}

func TestK8sOperationsRegistered(t *testing.T) {
	expect := map[string]struct {
		method string
		route  string
		risk   RiskLevel
	}{
		"host.test-connection":             {"POST", "/api/v1/hosts/:id/test-connection", RiskR0},
		"host.k8s-test-draft":              {"POST", "/api/v1/hosts/k8s/test-connection", RiskR0},
		"host.k8s-inspect-kubeconfig":      {"POST", "/api/v1/hosts/k8s/inspect-kubeconfig", RiskR0},
		"host.k8s-namespaces":              {"GET", "/api/v1/hosts/:id/k8s/namespaces", RiskR0},
		"host.k8s-namespace-objects":       {"GET", "/api/v1/hosts/:id/k8s/namespaces/:namespace/objects", RiskR0},
		"host.k8s-node-scheduling":         {"GET", "/api/v1/hosts/:id/k8s/node-scheduling", RiskR0},
		"host.k8s-discover":                {"GET", "/api/v1/hosts/:id/k8s/discover", RiskR0},
		"cluster.kubernetes-create":        {"POST", "/api/v1/clusters/kubernetes", RiskR1},
		"cluster.k8s-scale":                {"POST", "/api/v1/clusters/:id/k8s/scale", RiskR1},
		"cluster.k8s-rollout-restart":      {"POST", "/api/v1/clusters/:id/k8s/rollout-restart", RiskR1},
		"cluster.k8s-upgrade-image":        {"POST", "/api/v1/clusters/:id/k8s/upgrade-image", RiskR1},
		"cluster.k8s-workload-spec":        {"GET", "/api/v1/clusters/:id/k8s/workload-spec", RiskR0},
		"cluster.k8s-workload-spec-update": {"PUT", "/api/v1/clusters/:id/k8s/workload-spec", RiskR1},
		"cluster.k8s-pods":                 {"GET", "/api/v1/clusters/:id/k8s/pods", RiskR0},
		"cluster.k8s-pod-logs":             {"GET", "/api/v1/clusters/:id/k8s/pods/:pod/logs", RiskR0},
		"cluster.k8s-pod-logs-download":    {"GET", "/api/v1/clusters/:id/k8s/pods/:pod/logs/download", RiskR0},
		"cluster.k8s-java-proxy-retry":     {"POST", "/api/v1/clusters/:id/k8s/java-proxy/retry", RiskR1},
		"cluster.k8s-configmap":            {"GET", "/api/v1/clusters/:id/k8s/configmap", RiskR0},
		"cluster.k8s-configmap-update":     {"PUT", "/api/v1/clusters/:id/k8s/configmap/:file", RiskR1},
		"cluster.k8s-app-config-reset":     {"POST", "/api/v1/clusters/:id/k8s/configmap/reset", RiskR1},
		"cluster.k8s-app-template-create":  {"POST", "/api/v1/clusters/kubernetes/application-templates", RiskR1},
		"cluster.k8s-app-template-update":  {"PUT", "/api/v1/clusters/:id/k8s/application-template", RiskR1},
		"cluster.k8s-app-precheck":         {"POST", "/api/v1/clusters/k8s/application-precheck", RiskR0},
		"cluster.k8s-config-defaults":      {"GET", "/api/v1/clusters/:id/k8s/config-defaults", RiskR0},
		"cluster.k8s-applications":         {"GET", "/api/v1/clusters/:id/k8s/applications", RiskR0},
		"cluster.k8s-ephemeral-cleanup":    {"POST", "/api/v1/clusters/k8s/ephemeral/cleanup", RiskR1},
		"sync.job.k8s-events":              {"GET", "/api/v1/sync/jobs/:id/k8s-events", RiskR0},
	}
	byID := map[string]OperationSpec{}
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}
	for id, want := range expect {
		spec, ok := byID[id]
		if !ok {
			t.Fatalf("operation %q not registered", id)
		}
		if spec.Method != want.method {
			t.Fatalf("%s: method=%s want %s", id, spec.Method, want.method)
		}
		if spec.Route != want.route {
			t.Fatalf("%s: route=%s want %s", id, spec.Route, want.route)
		}
		if spec.Risk != want.risk {
			t.Fatalf("%s: risk=%v want %v", id, spec.Risk, want.risk)
		}
	}
}

func TestK8sAndSyncLogsCLIFlagsContract(t *testing.T) {
	byID := map[string]OperationSpec{}
	for _, spec := range Registry() {
		byID[spec.ID] = spec
	}

	findInput := func(spec OperationSpec, name string) (InputSpec, bool) {
		for _, in := range spec.Input {
			if in.Name == name {
				return in, true
			}
		}
		return InputSpec{}, false
	}

	discover := byID["host.k8s-discover"]
	nsInput, ok := findInput(discover, "namespace")
	require.True(t, ok)
	require.Equal(t, InputQuery, nsInput.Location)
	require.Equal(t, "k8s-namespace", nsInput.Flag)
	require.Contains(t, discover.Example, "--k8s-namespace")

	nsObjects := byID["host.k8s-namespace-objects"]
	kindInput, ok := findInput(nsObjects, "kind")
	require.True(t, ok)
	require.Contains(t, kindInput.Description, "all_secrets")
	saInput, ok := findInput(nsObjects, "sa")
	require.True(t, ok)
	require.Equal(t, InputQuery, saInput.Location)

	scale := byID["cluster.k8s-scale"]
	compInput, ok := findInput(scale, "component")
	require.True(t, ok)
	require.Equal(t, InputBody, compInput.Location)
	require.True(t, compInput.Required)
	repInput, ok := findInput(scale, "replicas")
	require.True(t, ok)
	require.Equal(t, InputBody, repInput.Location)
	require.Equal(t, "int", repInput.Type)
	require.True(t, repInput.Required)

	restart := byID["cluster.k8s-rollout-restart"]
	restartComp, ok := findInput(restart, "component")
	require.True(t, ok)
	require.Equal(t, InputBody, restartComp.Location)

	upgrade := byID["cluster.k8s-upgrade-image"]
	imgInput, ok := findInput(upgrade, "image")
	require.True(t, ok)
	require.Equal(t, InputBody, imgInput.Location)
	tvInput, ok := findInput(upgrade, "target_version")
	require.True(t, ok)
	require.Equal(t, InputBody, tvInput.Location)
	require.Equal(t, "target-version", tvInput.Flag)

	podLogs := byID["cluster.k8s-pod-logs"]
	tailInput, ok := findInput(podLogs, "tail_lines")
	require.True(t, ok)
	require.Equal(t, "tail-lines", tailInput.Flag)
	require.Contains(t, tailInput.Aliases, "tail_lines")

	jobLogs := byID["sync.job.logs"]
	_, hasLines := findInput(jobLogs, "lines")
	_, hasAll := findInput(jobLogs, "all")
	require.False(t, hasLines)
	require.False(t, hasAll)
	_, hasOffset := findInput(jobLogs, "offset")
	limitInput, hasLimit := findInput(jobLogs, "limit_bytes")
	require.True(t, hasOffset)
	require.True(t, hasLimit)
	require.Equal(t, "limit-bytes", limitInput.Flag)
	require.Contains(t, limitInput.Aliases, "limit_bytes")
	require.Contains(t, jobLogs.Example, "--offset")
	require.Contains(t, jobLogs.Example, "--limit-bytes")
	require.NotContains(t, jobLogs.Example, "--lines")
	require.NotContains(t, jobLogs.Example, "--all")

	logsDownload, hasLogsDownload := byID["sync.job.logs.download"]
	require.True(t, hasLogsDownload)
	require.False(t, logsDownload.GeneratedCLI)
	require.Equal(t, "GET", logsDownload.Method)
	require.Equal(t, "/api/v1/sync/jobs/:id/logs/download", logsDownload.Route)
	require.Equal(t, ModeDownload, logsDownload.Mode)
	require.Equal(t, []string{"sync", "job", "logs-download"}, logsDownload.CommandPath)
	_, hasRole := findInput(logsDownload, "role")
	_, hasPod := findInput(logsDownload, "pod")
	require.True(t, hasRole)
	require.True(t, hasPod)

	podLogsDownload, hasPodLogsDownload := byID["cluster.k8s-pod-logs-download"]
	require.True(t, hasPodLogsDownload)
	require.False(t, podLogsDownload.GeneratedCLI)
	require.Equal(t, ModeDownload, podLogsDownload.Mode)
	require.Equal(t, []string{"cluster", "k8s-pod-logs-download"}, podLogsDownload.CommandPath)

	nodeLogsDownload, hasNodeLogsDownload := byID["cluster.node.logs-download"]
	require.True(t, hasNodeLogsDownload)
	require.False(t, nodeLogsDownload.GeneratedCLI)
	require.Equal(t, ModeDownload, nodeLogsDownload.Mode)
	require.Equal(t, []string{"cluster", "node", "logs-download"}, nodeLogsDownload.CommandPath)
}

func TestValidateRejectsReservedCLIFlagCollision(t *testing.T) {
	specs := Registry()
	for i := range specs {
		if specs[i].ID == "host.k8s-discover" {
			for j := range specs[i].Input {
				if specs[i].Input[j].Name == "namespace" {
					specs[i].Input[j].Flag = ""
				}
			}
			break
		}
	}
	err := Validate(specs, RouteExceptions())
	require.ErrorContains(t, err, "collides with reserved CLI flag")
}

func TestRegistryClusterListExposesAllScopes(t *testing.T) {
	for _, spec := range Registry() {
		if spec.ID != "cluster.list" {
			continue
		}
		for _, input := range spec.Input {
			if input.Name == "scope" {
				require.Equal(t, InputQuery, input.Location)
				for _, scope := range []string{"managed", "persistent", "session", "app_templates", "app_instances", "all"} {
					require.Contains(t, input.Description, scope)
				}
				return
			}
		}
		t.Fatal("cluster.list missing scope query input")
	}
	t.Fatal("cluster.list operation missing from registry")
}

func TestDiagnosticsResourceRunSortByContract(t *testing.T) {
	var spec OperationSpec
	for _, item := range Registry() {
		if item.ID == "diagnostics.resource.run" {
			spec = item
			break
		}
	}
	require.NotEmpty(t, spec.ID)
	var sortBy *InputSpec
	for i := range spec.Input {
		if spec.Input[i].Name == "sort_by" {
			sortBy = &spec.Input[i]
			break
		}
	}
	require.NotNil(t, sortBy)
	require.Equal(t, InputBody, sortBy.Location)
	require.False(t, sortBy.Required)
	require.Contains(t, sortBy.Description, "cpu_time")
	require.Contains(t, spec.Example, "--sort-by cpu_time")
}
