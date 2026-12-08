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

package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlatformRuleCatalogKeysUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, def := range platformRuleCatalog {
		require.NotNil(t, def)
		require.False(t, seen[def.Key], "duplicate platform rule key %s", def.Key)
		seen[def.Key] = true
		require.NotNil(t, def.Expr)
		require.NotNil(t, def.Threshold)
		require.NotEmpty(t, def.Name)
		require.NotEmpty(t, def.NameEN)
	}
	for _, def := range clusterRuleCatalog {
		require.False(t, seen[def.Key], "platform rule key collides with cluster rule key %s", def.Key)
	}
}

func TestLookupClusterRuleDefinitionFallsBackToPlatform(t *testing.T) {
	def := lookupClusterRuleDefinition("stx_server_memory_high")
	require.NotNil(t, def)
	require.Equal(t, "stx_server_memory_high", def.Key)
	require.Nil(t, lookupClusterRuleDefinition("stx_no_such_rule"))
}

func TestMetricEvaluator_PlatformMemoryRuleFiresThroughDeliverySeam(t *testing.T) {
	ctx := context.Background()
	database, cleanup := setupMetricEvaluatorTestDB(t)
	t.Cleanup(cleanup)
	startMetricEvaluatorTestEmbedTS(t, ctx)

	repo := NewRepository(database)
	zeroFor := 0
	require.NoError(t, repo.UpsertClusterRuleConfig(ctx, &ClusterRuleConfig{
		RuleKey:    "stx_server_memory_high",
		Enabled:    ptrBool(true),
		ForSeconds: &zeroFor,
	}))

	service := NewService(nil, nil, repo)
	evaluator, err := NewMetricEvaluator(service, MetricEvaluatorOptions{
		Interval:    20 * time.Millisecond,
		ResendDelay: time.Hour,
	})
	require.NoError(t, err)
	evaluator.sources = []string{platformMetricRulesSource}

	for i := 4; i >= 0; i-- {
		ts := time.Now().Add(-time.Duration(i) * 10 * time.Second)
		appendEvalSample(t, ctx, "process_resident_memory_bytes", map[string]string{
			"job":      "stx_embedded",
			"instance": "127.0.0.1:17800",
		}, ts, float64(2<<30))
	}

	require.NoError(t, evaluator.Start(ctx))
	t.Cleanup(func() { evaluator.Stop() })

	record := waitForRemoteAlertRecord(t, ctx, repo, func(r *RemoteAlertRecord) bool {
		return r != nil && parseRemoteAlertLabels(r)["rule_key"] == "stx_server_memory_high" && r.Status == "firing"
	})
	require.NotNil(t, record)

	labels := parseRemoteAlertLabels(record)
	require.Equal(t, platformRuleAlertScopeValue, labels[platformRuleAlertLabelScope])
	require.Equal(t, "stx", labels["managed_by"])
	require.Equal(t, "stx_server_memory_high", labels["rule_key"])
	require.Empty(t, record.ClusterID)
	require.Empty(t, record.ClusterName)

	require.True(t, isPlatformScopedRemoteAlert(record))
	require.Equal(t, AlertSourceTypePlatformHealth, remoteAlertDeliverySourceType(record))

	items, err := service.buildRemoteAlertInstances(ctx, &AlertInstanceFilter{}, time.Now())
	require.NoError(t, err)
	var found *AlertInstance
	for _, item := range items {
		if item != nil && item.RuleKey == "stx_server_memory_high" {
			found = item
		}
	}
	require.NotNil(t, found)
	require.Equal(t, AlertSourceTypePlatformHealth, found.SourceType)
	require.Equal(t, "STX server 内存过高", found.AlertName)
	require.Equal(t, "STX server memory high", found.AlertNameEN)
}
