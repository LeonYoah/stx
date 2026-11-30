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

type OperationMode string

const (
	ModeNormal     OperationMode = "normal"
	ModeWatch      OperationMode = "watch"
	ModeDownload   OperationMode = "download"
	ModeServerOnly OperationMode = "server_only"
	ModeProxy      OperationMode = "proxy"
)

type RiskLevel string

const (
	RiskR0 RiskLevel = "R0"
	RiskR1 RiskLevel = "R1"
	RiskR2 RiskLevel = "R2"
	RiskR3 RiskLevel = "R3"
)

type InputLocation string

const (
	InputPath   InputLocation = "path"
	InputQuery  InputLocation = "query"
	InputHeader InputLocation = "header"
	InputBody   InputLocation = "body"
	InputFile   InputLocation = "file"
)

type ImpactSpec struct {
	Level       RiskLevel `json:"level" yaml:"level"`
	Message     string    `json:"message" yaml:"message"`
	Performance string    `json:"performance,omitempty" yaml:"performance,omitempty"`
}

type InputSpec struct {
	Name        string        `json:"name" yaml:"name"`
	Flag        string        `json:"flag,omitempty" yaml:"flag,omitempty"`
	Aliases     []string      `json:"aliases,omitempty" yaml:"aliases,omitempty"`
	Type        string        `json:"type,omitempty" yaml:"type,omitempty"`
	Location    InputLocation `json:"location" yaml:"location"`
	Required    bool          `json:"required" yaml:"required"`
	Repeated    bool          `json:"repeated,omitempty" yaml:"repeated,omitempty"`
	Description string        `json:"description" yaml:"description"`
}

type OperationSpec struct {
	ID               string        `json:"operation_id" yaml:"operation_id"`
	CommandPath      []string      `json:"command_path" yaml:"command_path"`
	Summary          string        `json:"summary,omitempty" yaml:"summary,omitempty"`
	GeneratedCLI     bool          `json:"generated_cli" yaml:"generated_cli"`
	Method           string        `json:"method" yaml:"method"`
	Route            string        `json:"route" yaml:"route"`
	Mode             OperationMode `json:"mode" yaml:"mode"`
	AuthRequired     bool          `json:"auth_required" yaml:"auth_required"`
	Risk             RiskLevel     `json:"risk" yaml:"risk"`
	AdminOnly        bool          `json:"admin_only" yaml:"admin_only"`
	Revision         int           `json:"revision" yaml:"revision"`
	UsesAgent        bool          `json:"uses_agent" yaml:"uses_agent"`
	Async            bool          `json:"async" yaml:"async"`
	SupportsPick     bool          `json:"supports_pick" yaml:"supports_pick"`
	SupportsRevision bool          `json:"supports_revision" yaml:"supports_revision"`
	Impact           *ImpactSpec   `json:"impact,omitempty" yaml:"impact,omitempty"`
	Input            []InputSpec   `json:"input,omitempty" yaml:"input,omitempty"`
	Example          string        `json:"example" yaml:"example"`
	OutputExample    string        `json:"output_example" yaml:"output_example"`
}

type RouteException struct {
	Method string        `json:"method" yaml:"method"`
	Route  string        `json:"route" yaml:"route"`
	Mode   OperationMode `json:"mode" yaml:"mode"`
	Reason string        `json:"reason" yaml:"reason"`
}
