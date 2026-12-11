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
	"fmt"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/version"
)

const (
	platformMetricRulesSource       = "stx-platform-rules"
	platformMetricRuleGroupName     = "stx-platform-self-monitoring"
	platformRuleAlertLabelScope     = "scope"
	platformRuleAlertScopeValue     = "platform"
	platformRuleThresholdUnitBytes  = "bytes"
	platformRuleThresholdUnitRatio  = "ratio"
	platformRuleThresholdUnitSecond = "seconds"
)

func platformThresholdExpr(selector string, cfg *resolvedRuleConfig) string {
	return fmt.Sprintf("%s > %s", selector, formatClusterRuleThreshold(cfg.thresholdValue()))
}

func platformExprServerMemory(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`process_resident_memory_bytes{job="stx_embedded"}`, cfg)
}

func platformExprHTTP5xxRatio(cfg *resolvedRuleConfig, _ string) string {
	ratio := fmt.Sprintf(`sum(rate(stx_server_http_requests_total{code="5xx"}[5m])) / sum(rate(stx_server_http_requests_total[5m]))`)
	return fmt.Sprintf(`(%s) > %s and (sum(rate(stx_server_http_requests_total[5m])) > 0.1)`,
		ratio, formatClusterRuleThreshold(cfg.thresholdValue()))
}

func platformExprDBSlowQueries(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`increase(stx_server_db_slow_queries_total{job="stx_embedded"}[5m])`, cfg)
}

func platformExprDBErrors(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`increase(stx_server_db_errors_total{job="stx_embedded"}[5m])`, cfg)
}

func platformExprDBWait(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`rate(go_sql_wait_duration_seconds_total{job="stx_embedded"}[5m])`, cfg)
}

func platformExprTSDBCompactionFailed(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`increase(prometheus_tsdb_compactions_failed_total{job="stx_embedded"}[1h])`, cfg)
}

func platformExprTSDBSizeRetention(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`increase(prometheus_tsdb_size_retentions_total{job="stx_embedded"}[1h])`, cfg)
}

func platformExprAgentMemory(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`max by (host_id, host_name) (stx_agent_process_resident_memory_bytes)`, cfg)
}

func platformExprAgentVersionMismatch(cfg *resolvedRuleConfig, _ string) string {
	return fmt.Sprintf(`max by (host_id, host_name, version) (stx_agent_build_info{version!=%q}) > %s`,
		version.Version, formatClusterRuleThreshold(cfg.thresholdValue()))
}

func platformExprAgentHeartbeatFailures(cfg *resolvedRuleConfig, _ string) string {
	return platformThresholdExpr(`increase(stx_agent_heartbeat_failures_total[15m])`, cfg)
}

var platformRuleCatalog = []*ClusterRuleDefinition{
	{
		Key:            AlertRuleKeyPlatformServerMemoryHigh,
		Name:           "STX server 内存过高",
		NameEN:         "STX server memory high",
		Description:    "STX server 进程 RSS 内存持续超过阈值",
		DescriptionEN:  "STX server process RSS memory stays above the threshold",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityWarning,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: platformRuleThresholdUnitBytes, Default: 1 << 30, Min: 1 << 20, Max: 1 << 40},
		DefaultFor:     5 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprServerMemory,
	},
	{
		Key:            AlertRuleKeyPlatformServerHTTP5xxRatioHigh,
		Name:           "STX server 5xx 比例过高",
		NameEN:         "STX server 5xx ratio high",
		Description:    "控制面 HTTP 请求 5xx 响应占比持续超过阈值（低流量时抑制）",
		DescriptionEN:  "Share of 5xx responses across control-plane HTTP requests stays above the threshold (suppressed at low traffic)",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityCritical,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: platformRuleThresholdUnitRatio, Default: 0.05, Min: 0.001, Max: 1},
		DefaultFor:     5 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprHTTP5xxRatio,
	},
	{
		Key:            "stx_server_db_slow_queries_high",
		Name:           "慢 SQL 突增",
		NameEN:         "Slow SQL surge",
		Description:    "5 分钟窗口内慢 SQL 数量超过阈值",
		DescriptionEN:  "Slow SQL count within a 5 minute window exceeds the threshold",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityWarning,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: clusterRuleThresholdUnitCount, Default: 10, Min: 0, Max: 100000},
		DefaultFor:     5 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprDBSlowQueries,
	},
	{
		Key:            "stx_server_db_errors_high",
		Name:           "DB 错误",
		NameEN:         "Database errors",
		Description:    "5 分钟窗口内出现 SQL 执行错误",
		DescriptionEN:  "SQL execution errors occurred within a 5 minute window",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityCritical,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: clusterRuleThresholdUnitCount, Default: 0, Min: 0, Max: 100000},
		DefaultFor:     2 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprDBErrors,
	},
	{
		Key:            "stx_server_db_wait_high",
		Name:           "DB 等锁耗时过高",
		NameEN:         "Database wait high",
		Description:    "连接池等待耗时速率持续超过阈值，可能存在写锁竞争",
		DescriptionEN:  "Connection pool wait duration rate stays above the threshold, indicating lock contention",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityWarning,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: platformRuleThresholdUnitRatio, Default: 0.5, Min: 0.01, Max: 100},
		DefaultFor:     5 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprDBWait,
	},
	{
		Key:            AlertRuleKeyPlatformTSDBCompactionFailed,
		Name:           "内嵌 tsdb compaction 失败",
		NameEN:         "Embedded tsdb compaction failed",
		Description:    "内嵌 tsdb 报告 compaction 失败；持续失败会让可观测历史数据面临丢失风险",
		DescriptionEN:  "The embedded tsdb reported compaction failures; persistent failure risks losing observability history",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityCritical,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: clusterRuleThresholdUnitCount, Default: 0, Min: 0, Max: 100000},
		DefaultFor:     0,
		ForEditable:    true,
		Expr:           platformExprTSDBCompactionFailed,
	},
	{
		Key:            "stx_tsdb_size_retention_triggered",
		Name:           "内嵌 tsdb 容量截断",
		NameEN:         "Embedded tsdb size retention triggered",
		Description:    "内嵌 tsdb 发生按容量截断，历史数据被提前清理",
		DescriptionEN:  "The embedded tsdb truncated data by size, dropping history earlier than configured retention",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityWarning,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: clusterRuleThresholdUnitCount, Default: 0, Min: 0, Max: 100000},
		DefaultFor:     0,
		ForEditable:    true,
		Expr:           platformExprTSDBSizeRetention,
	},
	{
		Key:            AlertRuleKeyPlatformAgentMemoryHigh,
		Name:           "Agent 内存过高",
		NameEN:         "Agent memory high",
		Description:    "受管主机上的 Agent 进程 RSS 持续超过阈值",
		DescriptionEN:  "Agent process RSS on a managed host stays above the threshold",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityWarning,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: platformRuleThresholdUnitBytes, Default: 512 << 20, Min: 1 << 20, Max: 1 << 40},
		DefaultFor:     10 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprAgentMemory,
	},
	{
		Key:            AlertRuleKeyPlatformAgentVersionMismatch,
		Name:           "Agent 版本不一致",
		NameEN:         "Agent version mismatch",
		Description:    "受管 Agent 上报的版本号持续与 STX server 版本不一致",
		DescriptionEN:  "A managed agent keeps reporting a version different from the STX server",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityWarning,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: platformRuleThresholdUnitRatio, Default: 0, Min: 0, Max: 1},
		DefaultFor:     30 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprAgentVersionMismatch,
	},
	{
		Key:            "stx_agent_heartbeat_failures_high",
		Name:           "Agent 心跳失败",
		NameEN:         "Agent heartbeat failures",
		Description:    "15 分钟窗口内 Agent 心跳失败次数超过阈值",
		DescriptionEN:  "Agent heartbeat failures within a 15 minute window exceed the threshold",
		Engine:         clusterRuleEngineTSDB,
		Severity:       AlertSeverityWarning,
		DefaultEnabled: true,
		Threshold:      &ThresholdSpec{Operator: ">", Unit: clusterRuleThresholdUnitCount, Default: 3, Min: 0, Max: 100000},
		DefaultFor:     5 * time.Minute,
		ForEditable:    true,
		Expr:           platformExprAgentHeartbeatFailures,
	},
}

func lookupPlatformRuleDefinition(ruleKey string) *ClusterRuleDefinition {
	key := strings.TrimSpace(ruleKey)
	for _, def := range platformRuleCatalog {
		if def != nil && def.Key == key {
			return def
		}
	}
	return nil
}

func isPlatformRuleKey(ruleKey string) bool {
	return lookupPlatformRuleDefinition(ruleKey) != nil
}
