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

package precheck

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"

	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
	"gopkg.in/yaml.v3"
)

const (
	Hazelcast           = "hazelcast"
	Engine              = "seatunnel"
	EngineFile          = "seatunnel.yaml"
	MaxSize             = 2 << 20
	RESTEnabled         = "hazelcast.network.rest-api.enabled"
	ClusterWriteEnabled = "hazelcast.network.rest-api.endpoint-groups.CLUSTER_WRITE.enabled"
	DataEnabled         = "hazelcast.network.rest-api.endpoint-groups.DATA.enabled"
	MetricEnabled       = "seatunnel.engine.telemetry.metric.enabled"
	HTTPEnabled         = "seatunnel.engine.http.enable-http"
	HTTPPort            = "seatunnel.engine.http.port"
	DynamicPort         = "seatunnel.engine.http.enable-dynamic-port"
)

var ErrInvalidVersion = errors.New("cannot determine SeaTunnel version")
var ErrUnsafe = errors.New("configuration cannot be safely updated")

type Check struct {
	Status        string   `json:"status"`
	ConfigFile    string   `json:"config_file"`
	MissingKeys   []string `json:"missing_keys"`
	DisabledKeys  []string `json:"disabled_keys,omitempty"`
	WarningKeys   []string `json:"warning_keys,omitempty"`
	SuggestedYAML string   `json:"suggested_yaml"`
	Impact        []string `json:"impact"`
	ConfigMap     string   `json:"config_map,omitempty"`
	ConfigKey     string   `json:"config_key,omitempty"`
	Command       string   `json:"command,omitempty"`
}

func HazelcastFile(role string) string {
	switch role {
	case "master", "worker":
		return "hazelcast-" + role + ".yaml"
	default:
		return "hazelcast.yaml"
	}
}

var filePattern = regexp.MustCompile(`^(?:[a-zA-Z]:)?[a-zA-Z0-9_./\\-]+\.ya?ml$`)

func ActiveFile(value string) string {
	name := strings.TrimPrefix(strings.Trim(value, "\"'"), "file:")
	if !filePattern.MatchString(name) || strings.Contains(strings.ReplaceAll(name, "\\", "/"), "../") || strings.HasPrefix(name, "//") && !strings.HasPrefix(name, "///") {
		return "unknown"
	}
	if strings.HasPrefix(name, "///") {
		name = "/" + strings.TrimLeft(name, "/")
	}
	return name
}

type rule struct {
	key, impact string
	expected    any
	advisory    bool
}

func rules(kind, version string) []rule {
	if kind == Hazelcast {
		return []rule{
			{RESTEnabled, "rest", true, false},
			{ClusterWriteEnabled, "cluster_write", true, false},
			{DataEnabled, "data", true, false},
		}
	}
	result := []rule{{MetricEnabled, "metrics", true, false}}
	if seatunnelmeta.IsParseableVersion(version) && seatunnelmeta.CapabilitiesForVersion(version).SupportsHTTPService {
		result = append(result,
			rule{HTTPEnabled, "http", true, false},
			rule{HTTPPort, "fixed_port", 8080, true},
			rule{DynamicPort, "dynamic_port", false, true},
		)
	}
	return result
}

func valid(n *yaml.Node) bool {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return false
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.ShortTag() != "!!str" || seen[k.Value] {
				return false
			}
			seen[k.Value] = true
		}
	}
	for _, child := range n.Content {
		if !valid(child) {
			return false
		}
	}
	return true
}

func parse(data []byte) (*yaml.Node, error) {
	if len(data) == 0 || len(data) > MaxSize {
		return nil, ErrUnsafe
	}
	var doc yaml.Node
	d := yaml.NewDecoder(bytes.NewReader(data))
	if d.Decode(&doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || !valid(&doc) || d.Decode(new(yaml.Node)) != io.EOF {
		return nil, ErrUnsafe
	}
	return doc.Content[0], nil
}

func field(n *yaml.Node, path string, create bool) (*yaml.Node, error) {
	for _, part := range strings.Split(path, ".") {
		if n.Kind != yaml.MappingNode || n.ShortTag() != "!!map" {
			return nil, ErrUnsafe
		}
		var child *yaml.Node
		for i := 0; i < len(n.Content); i += 2 {
			if n.Content[i].Value == part {
				child = n.Content[i+1]
				break
			}
		}
		if child == nil {
			if !create {
				return nil, nil
			}
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: part}, child)
		}
		n = child
	}
	return n, nil
}

func (r rule) matches(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if r.key == HTTPPort {
		var port int
		return n.ShortTag() == "!!int" && n.Decode(&port) == nil && port > 0 && port <= 65535
	}
	var value bool
	return n.ShortTag() == "!!bool" && n.Decode(&value) == nil && value == r.expected
}

func Inspect(name, kind, version string, data []byte) Check {
	c := Check{ConfigFile: name, Status: "unreadable", MissingKeys: []string{}, Impact: []string{"unreadable"}}
	root, err := parse(data)
	if err != nil {
		return c
	}
	patch := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	issues := []string{}
	for _, r := range rules(kind, version) {
		n, err := field(root, r.key, false)
		if err != nil {
			return Check{ConfigFile: name, Status: "unreadable", MissingKeys: []string{}, Impact: []string{"unreadable"}}
		}
		if r.matches(n) {
			continue
		}
		issues = append(issues, r.impact)
		if r.advisory {
			c.WarningKeys = append(c.WarningKeys, r.key)
		} else if n != nil && n.ShortTag() == "!!bool" {
			c.DisabledKeys = append(c.DisabledKeys, r.key)
		} else {
			c.MissingKeys = append(c.MissingKeys, r.key)
		}
		value, _ := field(patch, r.key, true)
		_ = value.Encode(r.expected)
	}
	if kind == Engine && !seatunnelmeta.IsParseableVersion(version) {
		issues = append(issues, "unknown_version")
	}
	c.Status = "ok"
	c.Impact = issues
	if len(issues) > 0 {
		c.Status = "warning"
	}
	if len(c.MissingKeys)+len(c.DisabledKeys) > 0 {
		c.Status = "missing"
	}
	if len(patch.Content) > 0 {
		raw, _ := marshal(patch)
		c.SuggestedYAML = string(raw)
	}
	return c
}

func marshal(n *yaml.Node) ([]byte, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, ErrUnsafe
	}
	return b.Bytes(), enc.Close()
}

func Repair(kind, version string, data []byte) ([]byte, error) {
	if !seatunnelmeta.IsParseableVersion(version) {
		return nil, ErrInvalidVersion
	}
	if kind != Hazelcast && kind != Engine {
		return nil, ErrUnsafe
	}
	root, err := parse(data)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, r := range rules(kind, version) {
		if r.advisory {
			continue
		}
		n, err := field(root, r.key, false)
		if err != nil {
			return nil, err
		}
		if r.matches(n) {
			continue
		}
		var current bool
		if n != nil && (n.ShortTag() != "!!bool" || n.Decode(&current) != nil || current) {
			return nil, ErrUnsafe
		}
		if n == nil {
			n, err = field(root, r.key, true)
			if err != nil {
				return nil, err
			}
		}
		n.Kind = yaml.ScalarNode
		n.Tag = "!!bool"
		n.Value = "true"
		n.Content = nil
		changed = true
	}
	if !changed {
		return data, nil
	}
	output, err := marshal(root)
	if err != nil {
		return nil, err
	}
	c := Inspect("", kind, version, output)
	if c.Status != "ok" && c.Status != "warning" {
		return nil, ErrUnsafe
	}
	return output, nil
}
