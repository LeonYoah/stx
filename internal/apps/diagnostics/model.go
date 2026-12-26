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

package diagnostics

import "time"

type Response struct {
	ErrorMsg string      `json:"error_msg"`
	Data     interface{} `json:"data"`
}

type WorkspaceTabKey string

const (
	WorkspaceTabErrors      WorkspaceTabKey = "errors"
	WorkspaceTabInspections WorkspaceTabKey = "inspections"
	WorkspaceTabMemories    WorkspaceTabKey = "memories"
	WorkspaceTabTasks       WorkspaceTabKey = "tasks"
)

type WorkspaceBootstrapRequest struct {
	ClusterID   *uint
	Environment string
	Source      string
	AlertID     string
}

type WorkspaceBootstrapData struct {
	GeneratedAt    time.Time            `json:"generated_at"`
	DefaultTab     WorkspaceTabKey      `json:"default_tab"`
	Tabs           []*WorkspaceTab      `json:"tabs"`
	ClusterOptions []*ClusterOption     `json:"cluster_options"`
	EntryContext   *WorkspaceContext    `json:"entry_context,omitempty"`
	Boundaries     []*WorkspaceBoundary `json:"boundaries"`
}

type WorkspaceTab struct {
	Key         WorkspaceTabKey `json:"key"`
	Label       string          `json:"label"`
	Description string          `json:"description"`
}

type ClusterOption struct {
	ClusterID          uint                     `json:"cluster_id"`
	ClusterName        string                   `json:"cluster_name"`
	Environment        string                   `json:"environment,omitempty"`
	InfraType          string                   `json:"infra_type"`
	SupportedResources []DiagnosticResourceCode `json:"supported_resources"`
}

type WorkspaceContext struct {
	ClusterID   *uint  `json:"cluster_id,omitempty"`
	ClusterName string `json:"cluster_name,omitempty"`
	Source      string `json:"source,omitempty"`
	AlertID     string `json:"alert_id,omitempty"`
}

type WorkspaceBoundary struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
}
