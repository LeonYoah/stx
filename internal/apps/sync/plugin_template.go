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

package sync

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

type SyncPluginType string

const (
	SyncPluginTypeSource    SyncPluginType = "source"
	SyncPluginTypeTransform SyncPluginType = "transform"
	SyncPluginTypeSink      SyncPluginType = "sink"
	SyncPluginTypeCatalog   SyncPluginType = "catalog"
)

type SyncPluginFactoryInfo struct {
	FactoryIdentifier string `json:"factory_identifier"`
	ClassName         string `json:"class_name,omitempty"`
	Origin            string `json:"origin,omitempty"`
}

type SyncPluginOptionDescriptor struct {
	Key                 string      `json:"key"`
	Type                string      `json:"type,omitempty"`
	ElementType         string      `json:"element_type,omitempty"`
	DefaultValue        interface{} `json:"default_value,omitempty"`
	Description         string      `json:"description,omitempty"`
	FallbackKeys        []string    `json:"fallback_keys,omitempty"`
	EnumValues          []string    `json:"enum_values,omitempty"`
	EnumDisplayValues   []string    `json:"enum_display_values,omitempty"`
	RequiredMode        string      `json:"required_mode,omitempty"`
	ConditionExpression string      `json:"condition_expression,omitempty"`
	ConstraintGroup     string      `json:"constraint_group,omitempty"`
	Origins             []string    `json:"origins,omitempty"`
	DeclaredClasses     []string    `json:"declared_classes,omitempty"`
	Advanced            bool        `json:"advanced"`
}

type SyncPluginFactoryListResult struct {
	PluginType string                  `json:"plugin_type"`
	Plugins    []SyncPluginFactoryInfo `json:"plugins"`
	Warnings   []string                `json:"warnings,omitempty"`
}

type SyncPluginOptionSchemaResult struct {
	PluginType        string                       `json:"plugin_type"`
	FactoryIdentifier string                       `json:"factory_identifier"`
	Options           []SyncPluginOptionDescriptor `json:"options"`
	ValueConstraints  []map[string]interface{}     `json:"value_constraints,omitempty"`
	ConditionRules    []map[string]interface{}     `json:"condition_rules,omitempty"`
	Warnings          []string                     `json:"warnings,omitempty"`
}

type SyncPluginTemplateResult struct {
	PluginType        string   `json:"plugin_type"`
	FactoryIdentifier string   `json:"factory_identifier"`
	ContentFormat     string   `json:"content_format"`
	Template          string   `json:"template"`
	Warnings          []string `json:"warnings,omitempty"`
}

type SyncPluginEnumValuesResult struct {
	PluginType        string   `json:"plugin_type"`
	FactoryIdentifier string   `json:"factory_identifier"`
	OptionKey         string   `json:"option_key"`
	EnumValues        []string `json:"enum_values"`
	Warnings          []string `json:"warnings,omitempty"`
}

type SyncPluginEnumCatalogPlugin struct {
	PluginType        string                       `json:"plugin_type"`
	FactoryIdentifier string                       `json:"factory_identifier"`
	Options           []SyncPluginOptionDescriptor `json:"options"`
}

type SyncPluginEnumCatalogResult struct {
	EnvOptions []SyncPluginOptionDescriptor  `json:"env_options"`
	Plugins    []SyncPluginEnumCatalogPlugin `json:"plugins"`
	Warnings   []string                      `json:"warnings,omitempty"`
}

type SyncSinkSaveModePreviewAction struct {
	Phase      string `json:"phase,omitempty"`
	ActionType string `json:"action_type,omitempty"`
	ResultType string `json:"result_type,omitempty"`
	Content    string `json:"content,omitempty"`
	Native     bool   `json:"native"`
}

type SyncSinkSaveModePreviewTable struct {
	TablePath      string                          `json:"table_path,omitempty"`
	Supported      bool                            `json:"supported"`
	Completeness   string                          `json:"completeness,omitempty"`
	SchemaSaveMode string                          `json:"schema_save_mode,omitempty"`
	DataSaveMode   string                          `json:"data_save_mode,omitempty"`
	Actions        []SyncSinkSaveModePreviewAction `json:"actions,omitempty"`
	Warnings       []string                        `json:"warnings,omitempty"`
}

type SyncSinkSaveModePreviewResult struct {
	Connector      string                          `json:"connector,omitempty"`
	SinkIndex      int                             `json:"sink_index,omitempty"`
	Supported      bool                            `json:"supported"`
	Completeness   string                          `json:"completeness,omitempty"`
	SchemaSaveMode string                          `json:"schema_save_mode,omitempty"`
	DataSaveMode   string                          `json:"data_save_mode,omitempty"`
	TablePath      string                          `json:"table_path,omitempty"`
	Actions        []SyncSinkSaveModePreviewAction `json:"actions,omitempty"`
	Tables         []SyncSinkSaveModePreviewTable  `json:"tables,omitempty"`
	Warnings       []string                        `json:"warnings,omitempty"`
}

type PreviewSyncSinkSaveModeRequest struct {
	ClusterID          uint              `json:"cluster_id" binding:"required"`
	SinkIndex          *int              `json:"sink_index,omitempty"`
	SinkNodeID         string            `json:"sink_node_id,omitempty"`
	IncludeInfoPreview *bool             `json:"include_info_preview,omitempty"`
	Draft              *TaskDraftPayload `json:"draft,omitempty"`
}

type ListSyncPluginFactoriesRequest struct {
	ClusterID  uint   `json:"cluster_id" binding:"required"`
	PluginType string `json:"plugin_type" binding:"required"`
}

type GetSyncPluginOptionsRequest struct {
	ClusterID         uint   `json:"cluster_id" binding:"required"`
	PluginType        string `json:"plugin_type" binding:"required"`
	FactoryIdentifier string `json:"factory_identifier" binding:"required"`
	IncludeSupplement *bool  `json:"include_supplement,omitempty"`
}

type RenderSyncPluginTemplateRequest struct {
	ClusterID         uint   `json:"cluster_id" binding:"required"`
	PluginType        string `json:"plugin_type" binding:"required"`
	FactoryIdentifier string `json:"factory_identifier" binding:"required"`
	IncludeSupplement *bool  `json:"include_supplement,omitempty"`
	IncludeComments   *bool  `json:"include_comments,omitempty"`
	IncludeAdvanced   *bool  `json:"include_advanced,omitempty"`
}

type ListSyncPluginEnumValuesRequest struct {
	ClusterID         uint   `json:"cluster_id" binding:"required"`
	PluginType        string `json:"plugin_type" binding:"required"`
	FactoryIdentifier string `json:"factory_identifier" binding:"required"`
	OptionKey         string `json:"option_key" binding:"required"`
	IncludeSupplement *bool  `json:"include_supplement,omitempty"`
}

type ListSyncPluginEnumCatalogRequest struct {
	ClusterID         uint  `json:"cluster_id" binding:"required"`
	IncludeSupplement *bool `json:"include_supplement,omitempty"`
}

func (s *Service) ListPluginFactories(
	ctx context.Context,
	req *ListSyncPluginFactoriesRequest,
) (*SyncPluginFactoryListResult, error) {
	if req == nil {
		return nil, fmt.Errorf("sync: plugin list request is required")
	}
	endpoint, err := s.resolvePluginProxyEndpoint(ctx, req.ClusterID)
	if err != nil {
		return nil, err
	}
	result, err := s.configToolClient.ListPlugins(ctx, endpoint, &ConfigToolPluginListRequest{PluginType: normalizeSyncPluginType(req.PluginType)})
	if err != nil {
		return nil, err
	}
	items := make([]SyncPluginFactoryInfo, 0, len(result.Plugins))
	for _, item := range result.Plugins {
		items = append(items, SyncPluginFactoryInfo{FactoryIdentifier: item.FactoryIdentifier, ClassName: item.ClassName, Origin: item.Origin})
	}
	return &SyncPluginFactoryListResult{PluginType: result.PluginType, Plugins: items, Warnings: result.Warnings}, nil
}

func (s *Service) GetPluginOptions(
	ctx context.Context,
	req *GetSyncPluginOptionsRequest,
) (*SyncPluginOptionSchemaResult, error) {
	if req == nil {
		return nil, fmt.Errorf("sync: plugin options request is required")
	}
	endpoint, err := s.resolvePluginProxyEndpoint(ctx, req.ClusterID)
	if err != nil {
		return nil, err
	}
	normalizedPluginType := normalizeSyncPluginType(req.PluginType)
	factoryIdentifier := strings.TrimSpace(req.FactoryIdentifier)
	result, err := s.configToolClient.GetPluginOptions(ctx, endpoint, &ConfigToolPluginOptionsRequest{PluginType: normalizedPluginType, FactoryIdentifier: factoryIdentifier, IncludeSupplement: boolValue(req.IncludeSupplement, true)})
	if err != nil {
		return nil, err
	}
	scopedOptions := filterScopedPluginOptions(
		normalizedPluginType,
		factoryIdentifier,
		mapSyncPluginOptions(result.Options),
	)
	return &SyncPluginOptionSchemaResult{PluginType: result.PluginType, FactoryIdentifier: result.FactoryIdentifier, Options: scopedOptions, ValueConstraints: result.ValueConstraints, ConditionRules: result.ConditionRules, Warnings: result.Warnings}, nil
}

func (s *Service) RenderPluginTemplate(
	ctx context.Context,
	req *RenderSyncPluginTemplateRequest,
) (*SyncPluginTemplateResult, error) {
	if req == nil {
		return nil, fmt.Errorf("sync: plugin template request is required")
	}
	endpoint, err := s.resolvePluginProxyEndpoint(ctx, req.ClusterID)
	if err != nil {
		return nil, err
	}
	result, err := s.configToolClient.RenderPluginTemplate(ctx, endpoint, &ConfigToolPluginTemplateRequest{PluginType: normalizeSyncPluginType(req.PluginType), FactoryIdentifier: strings.TrimSpace(req.FactoryIdentifier), IncludeSupplement: boolValue(req.IncludeSupplement, true), IncludeComments: boolValue(req.IncludeComments, true), IncludeAdvanced: boolValue(req.IncludeAdvanced, false)})
	if err != nil {
		return nil, err
	}
	result.Template = rewritePluginIOKeysForLegacy(result.Template, s.usesLegacyPluginIOKeys(ctx, req.ClusterID))
	return &SyncPluginTemplateResult{PluginType: result.PluginType, FactoryIdentifier: result.FactoryIdentifier, ContentFormat: result.ContentFormat, Template: result.Template, Warnings: result.Warnings}, nil
}

func (s *Service) ListPluginEnumValues(
	ctx context.Context,
	req *ListSyncPluginEnumValuesRequest,
) (*SyncPluginEnumValuesResult, error) {
	if req == nil {
		return nil, fmt.Errorf("sync: plugin enum values request is required")
	}
	endpoint, err := s.resolvePluginProxyEndpoint(ctx, req.ClusterID)
	if err != nil {
		return nil, err
	}
	result, err := s.configToolClient.ListPluginEnumValues(ctx, endpoint, &ConfigToolPluginEnumValuesRequest{PluginType: normalizeSyncPluginType(req.PluginType), FactoryIdentifier: strings.TrimSpace(req.FactoryIdentifier), OptionKey: strings.TrimSpace(req.OptionKey), IncludeSupplement: boolValue(req.IncludeSupplement, true)})
	if err != nil {
		return nil, err
	}
	return &SyncPluginEnumValuesResult{PluginType: result.PluginType, FactoryIdentifier: result.FactoryIdentifier, OptionKey: result.OptionKey, EnumValues: result.EnumValues, Warnings: result.Warnings}, nil
}

func (s *Service) ListPluginEnumCatalog(
	ctx context.Context,
	req *ListSyncPluginEnumCatalogRequest,
) (*SyncPluginEnumCatalogResult, error) {
	if req == nil {
		return nil, fmt.Errorf("sync: plugin enum catalog request is required")
	}
	endpoint, err := s.resolvePluginProxyEndpoint(ctx, req.ClusterID)
	if err != nil {
		return nil, err
	}

	pluginTypes := []string{
		string(SyncPluginTypeSource),
		string(SyncPluginTypeTransform),
		string(SyncPluginTypeSink),
	}
	includeSupplement := boolValue(req.IncludeSupplement, true)
	result := &SyncPluginEnumCatalogResult{
		EnvOptions: builtinEnvEnumOptions(),
		Plugins:    make([]SyncPluginEnumCatalogPlugin, 0),
		Warnings:   make([]string, 0),
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		sem     = make(chan struct{}, 6)
		plugins = make([]SyncPluginEnumCatalogPlugin, 0)
	)

	for _, pluginType := range pluginTypes {
		listResult, listErr := s.configToolClient.ListPlugins(
			ctx,
			endpoint,
			&ConfigToolPluginListRequest{PluginType: pluginType},
		)
		if listErr != nil {
			result.Warnings = append(
				result.Warnings,
				fmt.Sprintf("%s plugin enum preload skipped: %v", pluginType, listErr),
			)
			continue
		}
		result.Warnings = append(result.Warnings, listResult.Warnings...)
		for _, item := range listResult.Plugins {
			factoryIdentifier := strings.TrimSpace(item.FactoryIdentifier)
			if factoryIdentifier == "" {
				continue
			}
			wg.Add(1)
			go func(pluginType string, factoryIdentifier string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				optionsResult, optionsErr := s.configToolClient.GetPluginOptions(
					ctx,
					endpoint,
					&ConfigToolPluginOptionsRequest{
						PluginType:        pluginType,
						FactoryIdentifier: factoryIdentifier,
						IncludeSupplement: includeSupplement,
					},
				)
				if optionsErr != nil {
					mu.Lock()
					result.Warnings = append(
						result.Warnings,
						fmt.Sprintf(
							"%s/%s enum preload skipped: %v",
							pluginType,
							factoryIdentifier,
							optionsErr,
						),
					)
					mu.Unlock()
					return
				}
				filtered := make([]SyncPluginOptionDescriptor, 0)
				for _, option := range filterScopedPluginOptions(
					pluginType,
					factoryIdentifier,
					mapSyncPluginOptions(optionsResult.Options),
				) {
					if len(option.EnumValues) == 0 {
						continue
					}
					filtered = append(filtered, option)
				}
				if len(filtered) == 0 {
					return
				}
				sort.Slice(filtered, func(i, j int) bool {
					return filtered[i].Key < filtered[j].Key
				})
				mu.Lock()
				plugins = append(plugins, SyncPluginEnumCatalogPlugin{
					PluginType:        pluginType,
					FactoryIdentifier: factoryIdentifier,
					Options:           filtered,
				})
				result.Warnings = append(result.Warnings, optionsResult.Warnings...)
				mu.Unlock()
			}(pluginType, factoryIdentifier)
		}
	}

	wg.Wait()
	sort.Slice(plugins, func(i, j int) bool {
		if plugins[i].PluginType != plugins[j].PluginType {
			return plugins[i].PluginType < plugins[j].PluginType
		}
		return plugins[i].FactoryIdentifier < plugins[j].FactoryIdentifier
	})
	result.Plugins = plugins
	return result, nil
}

func (s *Service) resolvePluginProxyEndpoint(ctx context.Context, clusterID uint) (*ConfigToolEndpoint, error) {
	if s == nil || s.configToolResolver == nil {
		return nil, fmt.Errorf("sync: config tool resolver is not configured")
	}
	return s.configToolResolver.ResolveConfigToolEndpoint(ctx, clusterID, nil)
}

func normalizeSyncPluginType(pluginType string) string {
	switch strings.ToLower(strings.TrimSpace(pluginType)) {
	case string(SyncPluginTypeSource):
		return string(SyncPluginTypeSource)
	case string(SyncPluginTypeSink):
		return string(SyncPluginTypeSink)
	case string(SyncPluginTypeTransform):
		return string(SyncPluginTypeTransform)
	case string(SyncPluginTypeCatalog):
		return string(SyncPluginTypeCatalog)
	default:
		return strings.ToLower(strings.TrimSpace(pluginType))
	}
}

func mapSyncPluginOptions(items []ConfigToolPluginOptionDescriptor) []SyncPluginOptionDescriptor {
	result := make([]SyncPluginOptionDescriptor, 0, len(items))
	for _, item := range items {
		result = append(result, SyncPluginOptionDescriptor{Key: item.Key, Type: item.Type, ElementType: item.ElementType, DefaultValue: item.DefaultValue, Description: item.Description, FallbackKeys: item.FallbackKeys, EnumValues: item.EnumValues, EnumDisplayValues: item.EnumDisplayValues, RequiredMode: item.RequiredMode, ConditionExpression: item.ConditionExpression, ConstraintGroup: item.ConstraintGroup, Origins: item.Origins, DeclaredClasses: item.DeclaredClasses, Advanced: item.Advanced})
	}
	return result
}

func boolValue(value *bool, defaultValue bool) bool {
	if value == nil {
		return defaultValue
	}
	return *value
}

func builtinEnvEnumOptions() []SyncPluginOptionDescriptor {
	return []SyncPluginOptionDescriptor{
		{
			Key:          "job.mode",
			Type:         "enum",
			DefaultValue: "BATCH",
			Description:  "SeaTunnel 作业运行模式（BATCH 批处理 / STREAMING 流处理）",
			EnumValues:   []string{"BATCH", "STREAMING"},
			RequiredMode: "REQUIRED",
		},
		{
			Key:          "job.name",
			Type:         "string",
			DefaultValue: "SeaTunnel_Job",
			Description:  "作业名称",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "parallelism",
			Type:         "int",
			DefaultValue: 1,
			Description:  "全局默认并行度，连接器未单独指定时生效",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "checkpoint.interval",
			Type:         "long",
			Description:  "Checkpoint 触发间隔（毫秒），流处理建议配置",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "checkpoint.timeout",
			Type:         "long",
			Description:  "单次 Checkpoint 超时时间（毫秒）",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "min-pause",
			Type:         "int",
			DefaultValue: -1,
			Description:  "相邻两次 Checkpoint 之间的最小停顿间隔（毫秒）",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "checkpoint.retain-after-job-cancelled",
			Type:         "boolean",
			Description:  "作业取消后是否保留已完成的 Checkpoint 数据（覆盖集群默认配置）",
			EnumValues:   []string{"true", "false"},
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "job.retry.times",
			Type:         "int",
			DefaultValue: 3,
			Description:  "作业失败后的自动重试次数",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "job.retry.interval.seconds",
			Type:         "int",
			DefaultValue: 3,
			Description:  "作业失败重试间隔（秒）",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "read_limit.rows_per_second",
			Type:         "int",
			Description:  "每个并行度每秒从 Source 读取的最大行数",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "read_limit.bytes_per_second",
			Type:         "int",
			Description:  "每个并行度每秒从 Source 读取的最大字节数",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "savemode.execute.location",
			Type:         "enum",
			DefaultValue: "CLUSTER",
			Description:  "SaveMode 建表/清表动作的执行位置",
			EnumValues:   []string{"CLUSTER", "CLIENT"},
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "multi_table.failure_policy",
			Type:         "enum",
			DefaultValue: "FAIL_FAST",
			Description:  "多表同步任务单表失败时的容错策略",
			EnumValues:   []string{"FAIL_FAST", "CONTINUE_OTHER_TABLES"},
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "sink.flush.interval",
			Type:         "long",
			DefaultValue: 0,
			Description:  "引擎向管道注入 FlushSignal 驱动 Sink 刷写的间隔（毫秒），0 表示关闭",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "jars",
			Type:         "string",
			Description:  "作业额外加载的第三方依赖 JAR 路径",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "custom_parameters",
			Type:         "map",
			Description:  "透传给运行引擎的自定义参数映射",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "tag_filter",
			Type:         "map",
			Description:  "按 Worker 节点标签筛选作业调度目标节点",
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "metalake_enabled",
			Type:         "boolean",
			DefaultValue: false,
			Description:  "是否启用元数据湖（MetaLake）",
			EnumValues:   []string{"true", "false"},
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "metalake_type",
			Type:         "enum",
			DefaultValue: "GRAVITINO",
			Description:  "元数据湖类型",
			EnumValues:   []string{"GRAVITINO"},
			RequiredMode: "OPTIONAL",
		},
		{
			Key:          "metalake_url",
			Type:         "string",
			Description:  "元数据湖服务 HTTP 地址",
			RequiredMode: "OPTIONAL",
		},
	}
}

var envOnlyOptionKeys = map[string]struct{}{
	"job.mode":                              {},
	"job.name":                              {},
	"job.retry.times":                       {},
	"job.retry.interval.seconds":            {},
	"checkpoint.interval":                   {},
	"checkpoint.timeout":                    {},
	"min-pause":                             {},
	"checkpoint.retain-after-job-cancelled": {},
	"read_limit.rows_per_second":            {},
	"read_limit.bytes_per_second":           {},
	"savemode.execute.location":             {},
	"multi_table.failure_policy":            {},
	"sink.flush.interval":                   {},
	"jars":                                  {},
	"custom_parameters":                     {},
	"tag_filter":                            {},
	"metalake_enabled":                      {},
	"metalake_type":                         {},
	"metalake_url":                          {},
}

var sinkOnlyOptionKeys = map[string]struct{}{
	"data_save_mode":           {},
	"schema_save_mode":         {},
	"custom_sql":               {},
	"multi_table_sink_replica": {},
	"table_options":            {},
	"plugin_input":             {},
	"source_table_name":        {},
}

var sourceOnlyOptionKeys = map[string]struct{}{
	"dag-parsing.mode":  {},
	"plugin_output":     {},
	"result_table_name": {},
}

func filterScopedPluginOptions(
	pluginType string,
	factoryIdentifier string,
	options []SyncPluginOptionDescriptor,
) []SyncPluginOptionDescriptor {
	if len(options) == 0 {
		return options
	}
	normalizedType := normalizeSyncPluginType(pluginType)
	factoryPrefixes := collectFactoryPackagePrefixes(options)
	filtered := make([]SyncPluginOptionDescriptor, 0, len(options))
	for _, option := range options {
		if hasOptionOrigin(option.Origins, "OPTION_RULE") {
			filtered = append(filtered, option)
			continue
		}
		if isSupplementalOptionDisallowedByKey(normalizedType, option.Key) {
			continue
		}
		if len(option.DeclaredClasses) > 0 &&
			!hasAllowedDeclaredClassForScope(normalizedType, factoryIdentifier, factoryPrefixes, option.DeclaredClasses) {
			continue
		}
		filtered = append(filtered, option)
	}
	return filtered
}

func hasOptionOrigin(origins []string, target string) bool {
	for _, origin := range origins {
		if strings.EqualFold(strings.TrimSpace(origin), target) {
			return true
		}
	}
	return false
}

func collectFactoryPackagePrefixes(options []SyncPluginOptionDescriptor) []string {
	seen := make(map[string]struct{})
	prefixes := make([]string, 0)
	for _, option := range options {
		if !hasOptionOrigin(option.Origins, "OPTION_RULE") {
			continue
		}
		for _, className := range option.DeclaredClasses {
			for _, prefix := range resolveFactoryPackagePrefixes(className) {
				if _, ok := seen[prefix]; !ok {
					seen[prefix] = struct{}{}
					prefixes = append(prefixes, prefix)
				}
			}
		}
	}
	return prefixes
}

func resolveFactoryPackagePrefixes(factoryClassName string) []string {
	trimmed := strings.TrimSpace(factoryClassName)
	if trimmed == "" {
		return nil
	}
	segments := strings.Split(trimmed, ".")
	if len(segments) < 5 || segments[0] != "org" || segments[1] != "apache" || segments[2] != "seatunnel" {
		return nil
	}
	if segments[3] == "connectors" {
		if segments[4] == "seatunnel" && len(segments) >= 6 {
			return []string{"org.apache.seatunnel.connectors.seatunnel." + segments[5] + "."}
		}
		if segments[4] == "cdc" && len(segments) >= 6 {
			return []string{
				"org.apache.seatunnel.connectors.cdc." + segments[5] + ".",
				"org.apache.seatunnel.connectors.cdc.base.",
			}
		}
		return []string{"org.apache.seatunnel.connectors." + segments[4] + "."}
	}
	if segments[3] == "transform" && len(segments) >= 5 {
		return []string{
			"org.apache.seatunnel.transform." + segments[4] + ".",
			"org.apache.seatunnel.transform.common.",
		}
	}
	return nil
}

func isSupplementalOptionDisallowedByKey(pluginType string, key string) bool {
	normalizedKey := strings.ToLower(strings.TrimSpace(key))
	if normalizedKey == "" {
		return false
	}
	if _, isEnvOnly := envOnlyOptionKeys[normalizedKey]; isEnvOnly {
		return true
	}
	switch pluginType {
	case string(SyncPluginTypeSource):
		_, disallowed := sinkOnlyOptionKeys[normalizedKey]
		return disallowed
	case string(SyncPluginTypeSink):
		_, disallowed := sourceOnlyOptionKeys[normalizedKey]
		return disallowed
	case string(SyncPluginTypeTransform):
		if normalizedKey == "plugin_input" || normalizedKey == "source_table_name" || normalizedKey == "plugin_output" || normalizedKey == "result_table_name" {
			return false
		}
		if _, isSinkOnly := sinkOnlyOptionKeys[normalizedKey]; isSinkOnly {
			return true
		}
		_, isSourceOnly := sourceOnlyOptionKeys[normalizedKey]
		return isSourceOnly
	default:
		return false
	}
}

func hasAllowedDeclaredClassForScope(
	pluginType string,
	factoryIdentifier string,
	factoryPrefixes []string,
	declaredClasses []string,
) bool {
	for _, rawClass := range declaredClasses {
		if isDeclaredClassAllowedForScope(pluginType, factoryIdentifier, factoryPrefixes, rawClass) {
			return true
		}
	}
	return false
}

func isDeclaredClassAllowedForScope(
	pluginType string,
	factoryIdentifier string,
	factoryPrefixes []string,
	rawClass string,
) bool {
	className := strings.TrimSpace(rawClass)
	if className == "" {
		return false
	}
	if strings.HasPrefix(className, "org.apache.seatunnel.shade.") ||
		strings.HasPrefix(className, "org.apache.seatunnel.engine.") ||
		className == "org.apache.seatunnel.api.options.EnvCommonOptions" {
		return false
	}
	if !matchesPluginRoleClassName(pluginType, className) {
		return false
	}
	if isSharedCommonOptionsClass(pluginType, className) {
		return true
	}
	if len(factoryPrefixes) > 0 {
		for _, prefix := range factoryPrefixes {
			if strings.HasPrefix(className, prefix) {
				return true
			}
		}
		return false
	}
	normalizedFactory := normalizeFactoryScopeToken(factoryIdentifier)
	if normalizedFactory != "" && strings.HasPrefix(className, "org.apache.seatunnel.connectors.") {
		return strings.Contains(normalizeFactoryScopeToken(className), normalizedFactory)
	}
	return true
}

func isSharedCommonOptionsClass(pluginType string, className string) bool {
	if className == "org.apache.seatunnel.api.options.ConnectorCommonOptions" {
		return true
	}
	if pluginType == string(SyncPluginTypeSource) &&
		className == "org.apache.seatunnel.api.options.SourceConnectorCommonOptions" {
		return true
	}
	return pluginType == string(SyncPluginTypeSink) &&
		className == "org.apache.seatunnel.api.options.SinkConnectorCommonOptions"
}

func matchesPluginRoleClassName(pluginType string, className string) bool {
	lower := strings.ToLower(className)
	simpleName := lower
	if idx := strings.LastIndex(lower, "."); idx >= 0 {
		simpleName = lower[idx+1:]
	}
	switch pluginType {
	case string(SyncPluginTypeSource):
		return !strings.Contains(simpleName, "sink") &&
			!strings.Contains(lower, ".sink.") &&
			!strings.Contains(simpleName, "savemode") &&
			!strings.Contains(simpleName, "transform") &&
			!strings.Contains(lower, ".transform.") &&
			!strings.Contains(lower, ".catalog.")
	case string(SyncPluginTypeSink):
		return !strings.Contains(simpleName, "source") &&
			!strings.Contains(lower, ".source.") &&
			!strings.Contains(simpleName, "transform") &&
			!strings.Contains(lower, ".transform.") &&
			!strings.Contains(lower, ".catalog.")
	case string(SyncPluginTypeTransform):
		return !strings.Contains(simpleName, "source") &&
			!strings.Contains(lower, ".source.") &&
			!strings.Contains(simpleName, "sink") &&
			!strings.Contains(lower, ".sink.") &&
			!strings.Contains(simpleName, "savemode") &&
			!strings.Contains(lower, ".catalog.")
	case string(SyncPluginTypeCatalog):
		return !strings.Contains(simpleName, "source") &&
			!strings.Contains(lower, ".source.") &&
			!strings.Contains(simpleName, "sink") &&
			!strings.Contains(lower, ".sink.")
	default:
		return true
	}
}

func normalizeFactoryScopeToken(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	lower = strings.TrimSuffix(lower, "source")
	lower = strings.TrimSuffix(lower, "sink")
	var builder strings.Builder
	for _, ch := range lower {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			builder.WriteRune(ch)
		}
	}
	return builder.String()
}

type preparedSinkSaveModePreview struct {
	task     *Task
	endpoint *ConfigToolEndpoint
	proxyReq *ConfigToolSinkSaveModePreviewRequest
}

func (s *Service) PreviewSinkSaveModeForActor(
	ctx context.Context,
	actor executionapp.Actor,
	taskID uint,
	req *PreviewSyncSinkSaveModeRequest,
) (*SyncSinkSaveModePreviewResult, error) {
	task, err := s.repo.GetTaskByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if !task.CanUserRun(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	return s.previewSinkSaveMode(ctx, taskID, req, nil)
}

func (s *Service) PreviewSinkSaveMode(
	ctx context.Context,
	taskID uint,
	req *PreviewSyncSinkSaveModeRequest,
) (*SyncSinkSaveModePreviewResult, error) {
	return s.previewSinkSaveMode(ctx, taskID, req, nil)
}

func (s *Service) prepareSinkSaveModePreview(
	ctx context.Context,
	taskID uint,
	req *PreviewSyncSinkSaveModeRequest,
) (*preparedSinkSaveModePreview, error) {
	if req == nil {
		return nil, fmt.Errorf("sync: sink save mode preview request is required")
	}
	saved, err := s.repo.GetTaskByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	s.applyTaskDefaults(saved)
	task, err := s.getTaskForExecution(ctx, taskID, req.Draft)
	if err != nil {
		return nil, err
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if req.ClusterID != 0 {
		task.ClusterID = req.ClusterID
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, err
	}
	env, err := s.targetEnvironment(ctx, task.ClusterID)
	if err != nil {
		return nil, err
	}
	if productionEnvironment(env) {
		if req.Draft != nil || saved.Status != TaskStatusPublished || saved.CurrentVersion == 0 {
			return nil, ErrProductionPublishRequired
		}
		published, pubErr := s.taskFromCurrentPublishedVersion(ctx, saved)
		if pubErr != nil || !publishedContentMatches(task, published) {
			return nil, ErrProductionPublishRequired
		}
		if err := s.checkProductionLocals(ctx, s.repo, published); err != nil {
			return nil, err
		}
		task = published
	}
	if s.configToolResolver == nil || s.configToolClient == nil {
		return nil, fmt.Errorf("sync: config tool resolver is not configured")
	}
	endpoint, err := s.configToolResolver.ResolveConfigToolEndpoint(ctx, task.ClusterID, task.Definition)
	if err != nil {
		return nil, err
	}
	contentReq, err := s.buildConfigToolContentRequest(ctx, task, buildTaskVariableRuntime(task, ""))
	if err != nil {
		return nil, err
	}
	proxyReq := &ConfigToolSinkSaveModePreviewRequest{
		ConfigToolContentRequest: *contentReq,
		SinkIndex:                req.SinkIndex,
		SinkNodeID:               strings.TrimSpace(req.SinkNodeID),
		IncludeInfoPreview:       boolValue(req.IncludeInfoPreview, true),
	}
	return &preparedSinkSaveModePreview{
		task:     task,
		endpoint: endpoint,
		proxyReq: proxyReq,
	}, nil
}

func (s *Service) previewSinkSaveMode(
	ctx context.Context,
	taskID uint,
	req *PreviewSyncSinkSaveModeRequest,
	onEvent func(ConfigToolStreamEvent),
) (*SyncSinkSaveModePreviewResult, error) {
	prepared, err := s.prepareSinkSaveModePreview(ctx, taskID, req)
	if err != nil {
		return nil, err
	}
	var result *ConfigToolSinkSaveModePreviewResponse
	if onEvent != nil {
		result, err = s.configToolClient.PreviewSinkSaveModeStream(ctx, prepared.endpoint, prepared.proxyReq, prepared.task.maskConfigEvents(onEvent))
	} else {
		result, err = s.configToolClient.PreviewSinkSaveMode(ctx, prepared.endpoint, prepared.proxyReq)
	}
	if err != nil {
		return nil, prepared.task.maskRuntimeError(err)
	}
	result, err = maskConfigResponse(prepared.task, result)
	if err != nil {
		return nil, err
	}
	return mapSyncSinkSaveModePreviewResult(result), nil
}

func mapSyncSinkSaveModePreviewResult(result *ConfigToolSinkSaveModePreviewResponse) *SyncSinkSaveModePreviewResult {
	if result == nil {
		return nil
	}
	items := make([]SyncSinkSaveModePreviewTable, 0, len(result.Tables))
	for _, item := range result.Tables {
		items = append(items, SyncSinkSaveModePreviewTable{
			TablePath:      item.TablePath,
			Supported:      item.Supported,
			Completeness:   item.Completeness,
			SchemaSaveMode: item.SchemaSaveMode,
			DataSaveMode:   item.DataSaveMode,
			Actions:        mapSyncSinkSaveModePreviewActions(item.Actions),
			Warnings:       append([]string{}, item.Warnings...),
		})
	}
	return &SyncSinkSaveModePreviewResult{
		Connector:      result.Connector,
		SinkIndex:      result.SinkIndex,
		Supported:      result.Supported,
		Completeness:   result.Completeness,
		SchemaSaveMode: result.SchemaSaveMode,
		DataSaveMode:   result.DataSaveMode,
		TablePath:      result.TablePath,
		Actions:        mapSyncSinkSaveModePreviewActions(result.Actions),
		Tables:         items,
		Warnings:       result.Warnings,
	}
}

func mapSyncSinkSaveModePreviewActions(items []ConfigToolSinkSaveModePreviewAction) []SyncSinkSaveModePreviewAction {
	result := make([]SyncSinkSaveModePreviewAction, 0, len(items))
	for _, item := range items {
		result = append(result, SyncSinkSaveModePreviewAction{
			Phase:      item.Phase,
			ActionType: item.ActionType,
			ResultType: item.ResultType,
			Content:    item.Content,
			Native:     item.Native,
		})
	}
	return result
}
