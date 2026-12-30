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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type ConfigToolClient interface {
	InspectDAG(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolContentRequest) (*ConfigToolDAGResponse, error)
	InspectWebUIDAG(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolContentRequest) (*ConfigToolWebUIDAGResponse, error)
	ValidateConfig(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolValidateRequest) (*ConfigToolValidateResponse, error)
	ValidateConfigStream(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolValidateRequest, onEvent func(ConfigToolStreamEvent)) (*ConfigToolValidateResponse, error)
	InspectWebUIDAGStream(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolContentRequest, onEvent func(ConfigToolStreamEvent)) (*ConfigToolWebUIDAGResponse, error)
	PreviewSinkSaveModeStream(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolSinkSaveModePreviewRequest, onEvent func(ConfigToolStreamEvent)) (*ConfigToolSinkSaveModePreviewResponse, error)
	DeriveUnifiedPreview(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error)
	DeriveSourcePreview(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error)
	DeriveTransformPreview(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error)
	ListPlugins(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginListRequest) (*ConfigToolPluginListResponse, error)
	GetPluginOptions(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginOptionsRequest) (*ConfigToolPluginOptionsResponse, error)
	RenderPluginTemplate(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginTemplateRequest) (*ConfigToolPluginTemplateResponse, error)
	ListPluginEnumValues(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginEnumValuesRequest) (*ConfigToolPluginEnumValuesResponse, error)
	PreviewSinkSaveMode(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolSinkSaveModePreviewRequest) (*ConfigToolSinkSaveModePreviewResponse, error)
}

type ConfigToolEndpoint struct {
	proxyUnhealthy bool
	BaseURL        string
	Transport      http.RoundTripper
}

type ConfigToolResolver interface {
	ResolveConfigToolEndpoint(ctx context.Context, clusterID uint, taskDefinition JSONMap) (*ConfigToolEndpoint, error)
}

type ConfigToolContentRequest struct {
	Content             string   `json:"content,omitempty"`
	ContentFormat       string   `json:"contentFormat,omitempty"`
	FilePath            string   `json:"filePath,omitempty"`
	Variables           []string `json:"variables,omitempty"`
	AnalysisParallelism int      `json:"analysisParallelism,omitempty"`
}

type ConfigToolPreviewRequest struct {
	ConfigToolContentRequest
	SourceNodeID          string                 `json:"sourceNodeId,omitempty"`
	SourceIndex           *int                   `json:"sourceIndex,omitempty"`
	TransformNodeID       string                 `json:"transformNodeId,omitempty"`
	TransformIndex        *int                   `json:"transformIndex,omitempty"`
	PlatformJobID         string                 `json:"platformJobId,omitempty"`
	EngineJobID           string                 `json:"engineJobId,omitempty"`
	PreviewRowLimit       *int                   `json:"previewRowLimit,omitempty"`
	OutputFormat          string                 `json:"outputFormat,omitempty"`
	MetadataOutputDataset string                 `json:"metadataOutputDataset,omitempty"`
	MetadataFields        map[string]interface{} `json:"metadataFields,omitempty"`
	EnvOverrides          map[string]interface{} `json:"envOverrides,omitempty"`
	HttpSink              map[string]interface{} `json:"httpSink,omitempty"`
	PreviewSink           map[string]interface{} `json:"previewSink,omitempty"`
}

type ConfigToolValidateRequest struct {
	ConfigToolContentRequest
	TestConnection bool `json:"testConnection"`
}

type ConfigToolPluginListRequest struct {
	PluginType string   `json:"pluginType"`
	PluginJars []string `json:"pluginJars,omitempty"`
}

type ConfigToolPluginFactoryInfo struct {
	FactoryIdentifier string `json:"factoryIdentifier"`
	ClassName         string `json:"className,omitempty"`
	Origin            string `json:"origin,omitempty"`
}

type ConfigToolPluginListResponse struct {
	OK         bool                          `json:"ok"`
	PluginType string                        `json:"pluginType"`
	Plugins    []ConfigToolPluginFactoryInfo `json:"plugins"`
	Warnings   []string                      `json:"warnings"`
}

type ConfigToolPluginOptionsRequest struct {
	PluginType        string   `json:"pluginType"`
	FactoryIdentifier string   `json:"factoryIdentifier"`
	PluginJars        []string `json:"pluginJars,omitempty"`
	IncludeSupplement bool     `json:"includeSupplement"`
}

type ConfigToolPluginOptionDescriptor struct {
	Key                 string      `json:"key"`
	Type                string      `json:"type,omitempty"`
	ElementType         string      `json:"elementType,omitempty"`
	DefaultValue        interface{} `json:"defaultValue,omitempty"`
	Description         string      `json:"description,omitempty"`
	FallbackKeys        []string    `json:"fallbackKeys,omitempty"`
	EnumValues          []string    `json:"enumValues,omitempty"`
	EnumDisplayValues   []string    `json:"enumDisplayValues,omitempty"`
	RequiredMode        string      `json:"requiredMode,omitempty"`
	ConditionExpression string      `json:"conditionExpression,omitempty"`
	ConstraintGroup     string      `json:"constraintGroup,omitempty"`
	Origins             []string    `json:"origins,omitempty"`
	DeclaredClasses     []string    `json:"declaredClasses,omitempty"`
	Advanced            bool        `json:"advanced"`
}

type ConfigToolPluginOptionsResponse struct {
	OK                bool                               `json:"ok"`
	PluginType        string                             `json:"pluginType"`
	FactoryIdentifier string                             `json:"factoryIdentifier"`
	Options           []ConfigToolPluginOptionDescriptor `json:"options"`
	ValueConstraints  []map[string]interface{}           `json:"valueConstraints,omitempty"`
	ConditionRules    []map[string]interface{}           `json:"conditionRules,omitempty"`
	Warnings          []string                           `json:"warnings"`
}

type ConfigToolPluginTemplateRequest struct {
	PluginType        string   `json:"pluginType"`
	FactoryIdentifier string   `json:"factoryIdentifier"`
	PluginJars        []string `json:"pluginJars,omitempty"`
	IncludeSupplement bool     `json:"includeSupplement"`
	IncludeComments   bool     `json:"includeComments"`
	IncludeAdvanced   bool     `json:"includeAdvanced"`
}

type ConfigToolPluginTemplateResponse struct {
	OK                bool     `json:"ok"`
	PluginType        string   `json:"pluginType"`
	FactoryIdentifier string   `json:"factoryIdentifier"`
	ContentFormat     string   `json:"contentFormat"`
	Template          string   `json:"template"`
	Warnings          []string `json:"warnings"`
}

type ConfigToolPluginEnumValuesRequest struct {
	PluginType        string   `json:"pluginType"`
	FactoryIdentifier string   `json:"factoryIdentifier"`
	OptionKey         string   `json:"optionKey"`
	PluginJars        []string `json:"pluginJars,omitempty"`
	IncludeSupplement bool     `json:"includeSupplement"`
}

type ConfigToolPluginEnumValuesResponse struct {
	OK                bool     `json:"ok"`
	PluginType        string   `json:"pluginType"`
	FactoryIdentifier string   `json:"factoryIdentifier"`
	OptionKey         string   `json:"optionKey"`
	EnumValues        []string `json:"enumValues"`
	Warnings          []string `json:"warnings"`
}

type ConfigToolSinkSaveModePreviewRequest struct {
	ConfigToolContentRequest
	SinkIndex          *int     `json:"sinkIndex,omitempty"`
	SinkNodeID         string   `json:"sinkNodeId,omitempty"`
	PluginJars         []string `json:"pluginJars,omitempty"`
	IncludeInfoPreview bool     `json:"includeInfoPreview"`
}

type ConfigToolSinkSaveModePreviewAction struct {
	Phase      string `json:"phase,omitempty"`
	ActionType string `json:"actionType,omitempty"`
	ResultType string `json:"resultType,omitempty"`
	Content    string `json:"content,omitempty"`
	Native     bool   `json:"native"`
}

type ConfigToolSinkSaveModePreviewTable struct {
	TablePath      string                                `json:"tablePath,omitempty"`
	Supported      bool                                  `json:"supported"`
	Completeness   string                                `json:"completeness,omitempty"`
	SchemaSaveMode string                                `json:"schemaSaveMode,omitempty"`
	DataSaveMode   string                                `json:"dataSaveMode,omitempty"`
	Actions        []ConfigToolSinkSaveModePreviewAction `json:"actions,omitempty"`
	Warnings       []string                              `json:"warnings,omitempty"`
}

type ConfigToolSinkSaveModePreviewResponse struct {
	OK             bool                                  `json:"ok"`
	Connector      string                                `json:"connector,omitempty"`
	SinkIndex      int                                   `json:"sinkIndex,omitempty"`
	Supported      bool                                  `json:"supported"`
	Completeness   string                                `json:"completeness,omitempty"`
	SchemaSaveMode string                                `json:"schemaSaveMode,omitempty"`
	DataSaveMode   string                                `json:"dataSaveMode,omitempty"`
	TablePath      string                                `json:"tablePath,omitempty"`
	Actions        []ConfigToolSinkSaveModePreviewAction `json:"actions,omitempty"`
	Tables         []ConfigToolSinkSaveModePreviewTable  `json:"tables,omitempty"`
	Warnings       []string                              `json:"warnings,omitempty"`
}

type ConfigToolGraph struct {
	Nodes []map[string]interface{} `json:"nodes"`
	Edges []map[string]interface{} `json:"edges"`
}

type ConfigToolDAGResponse struct {
	OK             bool            `json:"ok"`
	Message        string          `json:"message,omitempty"`
	SimpleGraph    bool            `json:"simpleGraph"`
	SourceCount    int             `json:"sourceCount"`
	TransformCount int             `json:"transformCount"`
	SinkCount      int             `json:"sinkCount"`
	Warnings       []string        `json:"warnings"`
	Graph          ConfigToolGraph `json:"graph"`
}

type ConfigToolPreviewResponse struct {
	OK              bool                   `json:"ok"`
	Message         string                 `json:"message,omitempty"`
	Mode            string                 `json:"mode,omitempty"`
	SelectedNodeID  string                 `json:"selectedNodeId,omitempty"`
	SelectedIndex   int                    `json:"selectedIndex,omitempty"`
	Warnings        []string               `json:"warnings"`
	Content         string                 `json:"content,omitempty"`
	ContentFormat   string                 `json:"contentFormat,omitempty"`
	Config          map[string]interface{} `json:"config,omitempty"`
	Graph           ConfigToolGraph        `json:"graph"`
	SimpleGraph     bool                   `json:"simpleGraph"`
	PreviewSinkMode string                 `json:"preview_sink_mode,omitempty"`
}

type ConfigToolWebUIDAGVertexInfo struct {
	SourceMetadata   *SourceMetadata                               `json:"sourceMetadata,omitempty"`
	VertexID         int                                           `json:"vertexId"`
	Type             string                                        `json:"type"`
	ConnectorType    string                                        `json:"connectorType"`
	TablePaths       []string                                      `json:"tablePaths"`
	TableColumns     map[string][]string                           `json:"tableColumns"`
	TableSchemas     map[string]map[string]interface{}             `json:"tableSchemas"`
	SaveModePreviews map[string]ConfigToolSinkSaveModePreviewTable `json:"saveModePreviews,omitempty"`
	SaveModeWarnings []string                                      `json:"saveModeWarnings,omitempty"`
}

type ConfigToolWebUIDAGEdge struct {
	InputVertexID  int `json:"inputVertexId"`
	TargetVertexID int `json:"targetVertexId"`
}

type ConfigToolWebUIJobDAG struct {
	JobID         string                                  `json:"jobId"`
	PipelineEdges map[string][]ConfigToolWebUIDAGEdge     `json:"pipelineEdges"`
	VertexInfoMap map[string]ConfigToolWebUIDAGVertexInfo `json:"vertexInfoMap"`
	EnvOptions    map[string]interface{}                  `json:"envOptions"`
}

type ConfigToolWebUIDAGResponse struct {
	JobID          string                 `json:"jobId"`
	JobName        string                 `json:"jobName"`
	JobStatus      string                 `json:"jobStatus"`
	ErrorMsg       string                 `json:"errorMsg"`
	CreateTime     string                 `json:"createTime"`
	FinishTime     string                 `json:"finishTime"`
	JobDag         ConfigToolWebUIJobDAG  `json:"jobDag"`
	Metrics        map[string]interface{} `json:"metrics"`
	PluginJarsUrls []string               `json:"pluginJarsUrls"`
	SimpleGraph    bool                   `json:"simpleGraph"`
	Warnings       []string               `json:"warnings"`
}

type ConfigToolValidationCheck struct {
	NodeID        string `json:"nodeId"`
	Kind          string `json:"kind"`
	ConnectorType string `json:"connectorType"`
	Target        string `json:"target"`
	ProbeMethod   string `json:"probeMethod,omitempty"`
	Status        string `json:"status"`
	Severity      string `json:"severity,omitempty"`
	Message       string `json:"message"`
	TableTotal    int    `json:"tableTotal,omitempty"`
	TableChecked  int    `json:"tableChecked,omitempty"`
	TableVerified int    `json:"tableVerified,omitempty"`
	DurationMs    int64  `json:"durationMs,omitempty"`
}

type ConfigToolStreamEvent struct {
	Type    string                      `json:"type"`
	Nodes   []ConfigToolValidationCheck `json:"nodes,omitempty"`
	Node    *ConfigToolValidationCheck  `json:"node,omitempty"`
	Result  json.RawMessage             `json:"result,omitempty"`
	Message string                      `json:"message,omitempty"`
}

type ConfigToolValidateResponse struct {
	OK       bool                        `json:"ok"`
	Valid    bool                        `json:"valid"`
	Summary  string                      `json:"summary"`
	Errors   []string                    `json:"errors"`
	Warnings []string                    `json:"warnings"`
	Checks   []ConfigToolValidationCheck `json:"checks"`
}

type ConfigToolError struct {
	StatusCode int
	Path       string
	Message    string
	RawBody    string
	ErrorType  string
}

func (e *ConfigToolError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("sync: config tool request failed: status=%d body=%s", e.StatusCode, e.RawBody)
}

type DefaultConfigToolClient struct {
	httpClient *http.Client
}

func NewDefaultConfigToolClient() *DefaultConfigToolClient {
	return &DefaultConfigToolClient{
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *DefaultConfigToolClient) clientForEndpoint(endpoint *ConfigToolEndpoint) *http.Client {
	if endpoint != nil && endpoint.Transport != nil {
		return &http.Client{Timeout: 30 * time.Second, Transport: endpoint.Transport}
	}
	return c.httpClient
}

func (c *DefaultConfigToolClient) InspectDAG(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolContentRequest) (*ConfigToolDAGResponse, error) {
	var result ConfigToolDAGResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/config/dag", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) InspectWebUIDAG(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolContentRequest) (*ConfigToolWebUIDAGResponse, error) {
	var result ConfigToolWebUIDAGResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/config/webui-dag", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) ValidateConfig(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolValidateRequest) (*ConfigToolValidateResponse, error) {
	var result ConfigToolValidateResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/config/validate", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) DeriveUnifiedPreview(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error) {
	var result ConfigToolPreviewResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/config/preview/unified", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) DeriveSourcePreview(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error) {
	var result ConfigToolPreviewResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/config/preview/source", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) DeriveTransformPreview(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPreviewRequest) (*ConfigToolPreviewResponse, error) {
	var result ConfigToolPreviewResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/config/preview/transform", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) ListPlugins(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginListRequest) (*ConfigToolPluginListResponse, error) {
	var result ConfigToolPluginListResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/plugin/list", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) GetPluginOptions(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginOptionsRequest) (*ConfigToolPluginOptionsResponse, error) {
	var result ConfigToolPluginOptionsResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/plugin/options", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) RenderPluginTemplate(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginTemplateRequest) (*ConfigToolPluginTemplateResponse, error) {
	var result ConfigToolPluginTemplateResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/plugin/template", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) PreviewSinkSaveMode(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolSinkSaveModePreviewRequest) (*ConfigToolSinkSaveModePreviewResponse, error) {
	var result ConfigToolSinkSaveModePreviewResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/config/preview/sink-savemode", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) ListPluginEnumValues(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolPluginEnumValuesRequest) (*ConfigToolPluginEnumValuesResponse, error) {
	var result ConfigToolPluginEnumValuesResponse
	if err := c.postJSON(ctx, endpoint, "/api/v1/plugin/enum-values", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) postJSON(ctx context.Context, endpoint *ConfigToolEndpoint, path string, payload interface{}, out interface{}) error {
	if endpoint == nil || strings.TrimSpace(endpoint.BaseURL) == "" {
		return fmt.Errorf("sync: config tool endpoint is required")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	targetURL := strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.clientForEndpoint(endpoint).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseConfigToolError(resp.StatusCode, path, respBody)
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return err
	}
	return nil
}

func (c *DefaultConfigToolClient) ValidateConfigStream(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolValidateRequest, onEvent func(ConfigToolStreamEvent)) (*ConfigToolValidateResponse, error) {
	var result ConfigToolValidateResponse
	if err := c.postNDJSONStream(ctx, endpoint, "/api/v1/config/validate/stream", req, onEvent, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) InspectWebUIDAGStream(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolContentRequest, onEvent func(ConfigToolStreamEvent)) (*ConfigToolWebUIDAGResponse, error) {
	var result ConfigToolWebUIDAGResponse
	if err := c.postNDJSONStream(ctx, endpoint, "/api/v1/config/webui-dag/stream", req, onEvent, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) PreviewSinkSaveModeStream(ctx context.Context, endpoint *ConfigToolEndpoint, req *ConfigToolSinkSaveModePreviewRequest, onEvent func(ConfigToolStreamEvent)) (*ConfigToolSinkSaveModePreviewResponse, error) {
	var result ConfigToolSinkSaveModePreviewResponse
	if err := c.postNDJSONStream(ctx, endpoint, "/api/v1/config/preview/sink-savemode/stream", req, onEvent, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *DefaultConfigToolClient) postNDJSONStream(ctx context.Context, endpoint *ConfigToolEndpoint, path string, payload any, onEvent func(ConfigToolStreamEvent), out any) error {
	if endpoint == nil || strings.TrimSpace(endpoint.BaseURL) == "" {
		return fmt.Errorf("sync: config tool endpoint is required")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	targetURL := strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/") + path
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	streamClient := *c.clientForEndpoint(endpoint)
	streamClient.Timeout = 0
	resp, err := streamClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return parseConfigToolError(resp.StatusCode, path, respBody)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "ndjson") {
		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		return json.Unmarshal(respBody, out)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var event ConfigToolStreamEvent
		if err := json.Unmarshal(line, &event); err != nil {
			return err
		}
		switch event.Type {
		case "result":
			if len(event.Result) == 0 || string(event.Result) == "null" {
				return fmt.Errorf("sync: config tool stream returned an empty result")
			}
			return json.Unmarshal(event.Result, out)
		case "heartbeat":
		case "error":
			return &ConfigToolError{StatusCode: http.StatusInternalServerError, Path: path, Message: humanizeConfigToolMessageWithStatus(http.StatusInternalServerError, path, event.Message), RawBody: string(line), ErrorType: inferConfigToolErrorType(event.Message)}
		default:
			if onEvent != nil {
				onEvent(event)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return fmt.Errorf("sync: config tool stream ended before returning a result")
}

func parseConfigToolError(statusCode int, path string, body []byte) error {
	trimmed := strings.TrimSpace(string(body))
	payload := struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}{}
	if err := json.Unmarshal(body, &payload); err == nil && strings.TrimSpace(payload.Message) != "" {
		message := strings.TrimSpace(payload.Message)
		return &ConfigToolError{
			StatusCode: statusCode,
			Path:       path,
			Message:    humanizeConfigToolMessageWithStatus(statusCode, path, message),
			RawBody:    trimmed,
			ErrorType:  inferConfigToolErrorType(message),
		}
	}
	return &ConfigToolError{
		StatusCode: statusCode,
		Path:       path,
		Message:    fmt.Sprintf("sync: config tool request failed: status=%d body=%s", statusCode, trimmed),
		RawBody:    trimmed,
		ErrorType:  "config_tool_request_failed",
	}
}

func inferConfigToolErrorType(message string) string {
	normalized := strings.ToLower(strings.TrimSpace(message))
	switch {
	case strings.Contains(normalized, "config parse failed"):
		return "config_parse_error"
	case strings.Contains(normalized, "expecting close brace"),
		strings.Contains(normalized, "json does not allow unescaped newline"),
		strings.Contains(normalized, "configexception"):
		return "config_parse_error"
	default:
		return "config_tool_request_failed"
	}
}

func humanizeResolutionDetail(detail string) string {
	lower := strings.ToLower(detail)
	switch {
	case strings.Contains(lower, "can not find catalog table with factoryid"):
		return fmt.Sprintf("目标数据库中未找到匹配的物理表元数据（物理表不存在或已被删除，请检查 table-names / table-pattern 配置或在数据库中建表） | %s", detail)
	case strings.Contains(lower, "table") && (strings.Contains(lower, "doesn't exist") || strings.Contains(lower, "does not exist")):
		return fmt.Sprintf("指定数据表在数据库中不存在（请核对表名拼写或在数据库中建表） | %s", detail)
	case strings.Contains(lower, "access denied for user") || strings.Contains(lower, "password authentication failed"):
		return fmt.Sprintf("数据库账号或密码认证失败（请检查连接配置中的用户名密码） | %s", detail)
	case strings.Contains(lower, "communications link failure") || strings.Contains(lower, "connection refused") || strings.Contains(lower, "connection timed out"):
		return fmt.Sprintf("无法连接到目标数据库（请检查网络连通性、端口及数据库服务状态） | %s", detail)
	default:
		return detail
	}
}

func humanizeConfigToolMessage(path string, message string) string {
	return humanizeConfigToolMessageWithStatus(0, path, message)
}

func humanizeConfigToolMessageWithStatus(statusCode int, path string, message string) string {
	trimmed := strings.TrimSpace(message)
	if inferConfigToolErrorType(trimmed) == "config_parse_error" {
		detail := strings.TrimSpace(strings.TrimPrefix(trimmed, "Config parse failed:"))
		detail = strings.TrimSpace(strings.TrimPrefix(detail, "Config dag inspection failed:"))
		if detail == "" {
			return "sync: 配置解析失败，请检查括号、引号、逗号和换行"
		}
		if strings.Contains(detail, "expecting a close parentheses ')' here, not: '{'") {
			return fmt.Sprintf("sync: 配置解析失败，检测到未加双引号的 {{变量}} 或未闭合括号（若引用了变量请确认变量已定义，或使用双引号包裹 \"{{变量}}\"）：%s", detail)
		}
		return fmt.Sprintf("sync: 配置解析失败，请检查括号、引号、逗号和换行：%s", detail)
	}
	switch path {
	case "/api/v1/config/webui-dag":
		return fmt.Sprintf("sync: DAG 解析失败：%s", humanizeResolutionDetail(trimmed))
	case "/api/v1/config/validate":
		return fmt.Sprintf("sync: 配置校验失败：%s", humanizeResolutionDetail(trimmed))
	default:
		if statusCode > 0 {
			return fmt.Sprintf("sync: config tool request failed: status=%d message=%s", statusCode, humanizeResolutionDetail(trimmed))
		}
		return fmt.Sprintf("sync: config tool request failed: %s", humanizeResolutionDetail(trimmed))
	}
}

type DefaultConfigToolResolver struct {
	clusterService *clusterapp.Service
	k8sManager     *k8s.ClientManager
}

func NewDefaultConfigToolResolver(clusterService *clusterapp.Service) *DefaultConfigToolResolver {
	return &DefaultConfigToolResolver{clusterService: clusterService}
}

func (r *DefaultConfigToolResolver) ResolveConfigToolEndpoint(ctx context.Context, clusterID uint, taskDefinition JSONMap) (*ConfigToolEndpoint, error) {
	if endpoint := strings.TrimSpace(stringValue(taskDefinition, "proxy_base_url", "java_proxy_base_url", "config_tool_base_url")); endpoint != "" {
		return &ConfigToolEndpoint{BaseURL: endpoint}, nil
	}
	if r == nil || r.clusterService == nil {
		return nil, fmt.Errorf("sync: config tool resolver is not configured")
	}

	if clusterObj, err := r.clusterService.Get(ctx, clusterID); err == nil && clusterObj != nil && clusterObj.IsKubernetes() {
		return r.resolveK8sConfigToolEndpoint(ctx, clusterObj)
	}
	status, err := r.clusterService.GetSTXJavaProxyStatus(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	if status == nil || strings.TrimSpace(status.Endpoint) == "" {
		return nil, fmt.Errorf("sync: stx-java-proxy endpoint is empty for cluster %d", clusterID)
	}
	return &ConfigToolEndpoint{BaseURL: strings.TrimSpace(status.Endpoint), proxyUnhealthy: !status.Healthy}, nil
}

func (r *DefaultConfigToolResolver) SetK8sManager(mgr *k8s.ClientManager) {
	r.k8sManager = mgr
}

func (r *DefaultConfigToolResolver) resolveK8sConfigToolEndpoint(ctx context.Context, clusterObj *clusterapp.Cluster) (*ConfigToolEndpoint, error) {
	spec := clusterObj.K8sCompanionProxyConfig()
	if spec == nil {
		return nil, fmt.Errorf("sync: cluster %d has invalid kubernetes companion proxy config", clusterObj.ID)
	}
	mode := spec.JavaProxy.Mode
	if mode == "" {
		mode = k8s.JavaProxyModeManaged
	}
	switch mode {
	case k8s.JavaProxyModeDisabled:
		return nil, fmt.Errorf("sync: stx-java-proxy is disabled for kubernetes cluster %d", clusterObj.ID)
	case k8s.JavaProxyModeExternal:
		ext := strings.TrimRight(strings.TrimSpace(spec.JavaProxy.ExternalURL), "/")
		if ext == "" {
			return nil, fmt.Errorf("sync: java proxy external_url is empty for cluster %d", clusterObj.ID)
		}
		return &ConfigToolEndpoint{BaseURL: ext}, nil
	}
	targetSpec, targetCode, err := r.clusterService.ResolveK8sCompanionProxyTarget(ctx, clusterObj)
	if err != nil {
		return nil, err
	}
	switch targetSpec.JavaProxy.Mode {
	case k8s.JavaProxyModeDisabled:
		return nil, fmt.Errorf("sync: stx-java-proxy is disabled for kubernetes cluster %d", clusterObj.ID)
	case k8s.JavaProxyModeExternal:
		ext := strings.TrimRight(strings.TrimSpace(targetSpec.JavaProxy.ExternalURL), "/")
		if ext == "" {
			return nil, fmt.Errorf("sync: java proxy external_url is empty for cluster %d", clusterObj.ID)
		}
		return &ConfigToolEndpoint{BaseURL: ext}, nil
	}
	if r.k8sManager == nil {
		base, transport, epErr := r.clusterService.ResolveK8sCompanionProxyEndpoint(ctx, clusterObj)
		if epErr != nil {
			return nil, epErr
		}
		rt, rtErr := transport.RoundTripper(ctx)
		if rtErr != nil {
			return nil, rtErr
		}
		return &ConfigToolEndpoint{BaseURL: base, Transport: rt}, nil
	}
	base, err := k8s.ResolveCompanionProxyBaseURL(ctx, r.k8sManager, targetSpec, targetCode)
	if err != nil {
		return nil, err
	}
	transport := k8s.NewTransport(r.k8sManager, targetSpec.HostID, targetSpec.Namespace, targetSpec.AccessMode, targetSpec.ExternalBaseURL)
	rt, err := transport.RoundTripper(ctx)
	if err != nil {
		return nil, err
	}
	return &ConfigToolEndpoint{BaseURL: base, Transport: rt}, nil
}
