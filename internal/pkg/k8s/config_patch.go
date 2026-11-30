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

package k8s

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const eventReportHTTPYAMLKey = "event-report-http"

type ApplicationEventReportConfig struct {
	CallbackURL       string            `json:"callback_url"`
	AuthToken         string            `json:"auth_token,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	ReportNonTerminal bool              `json:"report_non_terminal,omitempty"`
}

func DefaultApplicationSeatunnelYAML() string {
	return `seatunnel:
  engine:
    backup-count: 1
    queue-type: blockingqueue
    print-execution-info-interval: 60
    print-job-metrics-info-interval: 60
    classloader-cache-mode: true
    slot-service:
      dynamic-slot: true
    telemetry:
      metric:
        enabled: true
`
}

func DefaultApplicationHazelcastMasterYAML(masterPort int) string {
	port := masterPort
	if port <= 0 {
		port = 5801
	}
	return fmt.Sprintf(`hazelcast:
  cluster-name: seatunnel
  network:
    rest-api:
      enabled: false
      endpoint-groups:
        CLUSTER_WRITE:
          enabled: true
        DATA:
          enabled: true
    port:
      auto-increment: false
      port: %d
  properties:
    hazelcast.logging.type: log4j2
`, port)
}

func buildEventReportHeaders(authToken string, extra map[string]string) map[string]string {
	headers := make(map[string]string, len(extra)+1)
	for k, v := range extra {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			headers[trimmed] = v
		}
	}
	if tok := strings.TrimSpace(authToken); tok != "" {
		if !strings.HasPrefix(strings.ToLower(tok), "bearer ") {
			tok = "Bearer " + tok
		}
		headers["Authorization"] = tok
	}
	if len(headers) == 0 {
		return nil
	}
	return headers
}

func PatchSeatunnelYAMLEventReport(rawYAML, callbackURL, authToken string, reportNonTerminal bool) (string, error) {
	url := strings.TrimSpace(callbackURL)
	if url == "" {
		return "", fmt.Errorf("event report callback url is required")
	}
	headers := buildEventReportHeaders(authToken, nil)
	return PatchEventReportHTTPYAML(rawYAML, url, headers, reportNonTerminal, false)
}

func patchSeatunnelYAMLEventReportConfig(rawYAML string, cfg *ApplicationEventReportConfig) (string, error) {
	if cfg == nil {
		return rawYAML, nil
	}
	url := strings.TrimSpace(cfg.CallbackURL)
	if url == "" {
		return "", fmt.Errorf("event report callback url is required")
	}
	headers := buildEventReportHeaders(cfg.AuthToken, cfg.Headers)
	return PatchEventReportHTTPYAML(rawYAML, url, headers, cfg.ReportNonTerminal, false)
}

func PatchEventReportHTTPYAML(rawYAML, url string, headers map[string]string, reportNonTerminal bool, remove bool) (string, error) {
	root, document, err := parseYAMLMappingRoot(rawYAML, "seatunnel")
	if err != nil {
		return "", err
	}

	if remove {
		seatunnelNode := findYAMLNodeMapChild(document, "seatunnel")
		engineNode := findYAMLNodeMapChild(seatunnelNode, "engine")
		if engineNode == nil || !removeYAMLNodeMapChild(engineNode, eventReportHTTPYAMLKey) {
			return rawYAML, nil
		}
		return encodeYAMLNodeDocument(root)
	}

	seatunnelNode, err := ensureYAMLNodeMapChild(document, "seatunnel", "seatunnel")
	if err != nil {
		return "", err
	}
	engineNode, err := ensureYAMLNodeMapChild(seatunnelNode, "engine", "seatunnel")
	if err != nil {
		return "", err
	}
	block := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	appendYAMLNodeScalar(block, "url", url, "!!str")
	if len(headers) > 0 {
		headersNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		names := make([]string, 0, len(headers))
		for name := range headers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			appendYAMLNodeScalar(headersNode, name, headers[name], "!!str")
		}
		block.Content = append(block.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "headers"}, headersNode)
	}
	if reportNonTerminal {
		appendYAMLNodeScalar(block, "report-non-terminal-job-state", "true", "!!bool")
	}
	setYAMLNodeMapChild(engineNode, eventReportHTTPYAMLKey, block)
	return encodeYAMLNodeDocument(root)
}

func PatchHazelcastMasterRestV1(rawYAML string, enabled bool) (string, error) {
	base := rawYAML
	if strings.TrimSpace(base) == "" {
		base = DefaultApplicationHazelcastMasterYAML(5801)
	}
	root, document, err := parseYAMLMappingRoot(base, "hazelcast")
	if err != nil {
		return "", err
	}
	hazelcastNode, err := ensureYAMLNodeMapChild(document, "hazelcast", "hazelcast")
	if err != nil {
		return "", err
	}
	networkNode, err := ensureYAMLNodeMapChild(hazelcastNode, "network", "hazelcast")
	if err != nil {
		return "", err
	}
	restAPINode, err := ensureYAMLNodeMapChild(networkNode, "rest-api", "hazelcast")
	if err != nil {
		return "", err
	}
	setYAMLNodeMapChild(restAPINode, "enabled", &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!bool",
		Value: strconv.FormatBool(enabled),
	})
	if enabled {
		groupsNode, err := ensureYAMLNodeMapChild(restAPINode, "endpoint-groups", "hazelcast")
		if err != nil {
			return "", err
		}
		for _, groupName := range []string{"CLUSTER_WRITE", "DATA"} {
			groupNode, err := ensureYAMLNodeMapChild(groupsNode, groupName, "hazelcast")
			if err != nil {
				return "", err
			}
			if findYAMLNodeMapChild(groupNode, "enabled") == nil {
				setYAMLNodeMapChild(groupNode, "enabled", &yaml.Node{
					Kind:  yaml.ScalarNode,
					Tag:   "!!bool",
					Value: "true",
				})
			}
		}
	}
	return encodeYAMLNodeDocument(root)
}

func parseYAMLMappingRoot(content, label string) (*yaml.Node, *yaml.Node, error) {
	var root yaml.Node
	if strings.TrimSpace(content) != "" {
		if err := yaml.Unmarshal([]byte(content), &root); err != nil {
			return nil, nil, fmt.Errorf("invalid %s yaml: %w", label, err)
		}
	}
	if len(root.Content) == 0 {
		root = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	document := root.Content[0]
	if document.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("invalid %s yaml: top level must be a mapping", label)
	}
	return &root, document, nil
}

func findYAMLNodeMapChild(parent *yaml.Node, key string) *yaml.Node {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(parent.Content)-1; i += 2 {
		if parent.Content[i].Value == key {
			return parent.Content[i+1]
		}
	}
	return nil
}

func ensureYAMLNodeMapChild(parent *yaml.Node, key, label string) (*yaml.Node, error) {
	if child := findYAMLNodeMapChild(parent, key); child != nil {
		if child.Kind != yaml.MappingNode {
			if child.Kind == yaml.ScalarNode && (child.Tag == "!!null" || strings.TrimSpace(child.Value) == "") {
				child.Kind = yaml.MappingNode
				child.Tag = "!!map"
				child.Value = ""
				return child, nil
			}
			return nil, fmt.Errorf("invalid %s yaml: %s must be a mapping", label, key)
		}
		return child, nil
	}
	child := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, child)
	return child, nil
}

func appendYAMLNodeScalar(parent *yaml.Node, key, value, tag string) {
	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value},
	)
}

func setYAMLNodeMapChild(parent *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i < len(parent.Content)-1; i += 2 {
		if parent.Content[i].Value == key {
			value.HeadComment = parent.Content[i+1].HeadComment
			parent.Content[i+1] = value
			return
		}
	}
	parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

func removeYAMLNodeMapChild(parent *yaml.Node, key string) bool {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i < len(parent.Content)-1; i += 2 {
		if parent.Content[i].Value == key {
			parent.Content = append(parent.Content[:i], parent.Content[i+2:]...)
			return true
		}
	}
	return false
}

func encodeYAMLNodeDocument(root *yaml.Node) (string, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(root); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	return buffer.String(), nil
}
