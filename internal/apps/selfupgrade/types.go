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

package selfupgrade

import (
	"fmt"
	"time"
)

const (
	StatusIdle      = "idle"
	StatusChecking  = "checking"
	StatusAvailable = "available"
	StatusUpToDate  = "up_to_date"
	StatusStaging   = "staging"
	StatusStaged    = "staged"
	StatusUpgrading = "upgrading"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"

	AssetPending = "pending"
	AssetLoading = "loading"
	AssetReady   = "ready"
	AssetFailed  = "failed"
	AssetSkipped = "skipped"

	StepPending   = "pending"
	StepRunning   = "running"
	StepSucceeded = "succeeded"
	StepFailed    = "failed"
	StepCancelled = "cancelled"
	StepSkipped   = "skipped"

	StepPartial = "partial"

	StepControlPlane = "control_plane"
	StepAgent        = "agent"
	StepProxy        = "proxy"
	StepVerify       = "verify"

	StepRestart = "restart"

	ExecModeApply  = "apply"
	ExecModeDryRun = "dry_run"

	RestartPending     = "pending"
	RestartRunning     = "restarting"
	RestartSucceeded   = "restarted"
	RestartRolledBack  = "rolled_back"
	RestartFailed      = "failed"
	RestartSkipped     = "skipped"
	RestartNotRunning  = "not_running"
	RestartWouldDoThis = "planned"

	ModeOnline  = "online"
	ModeOffline = "offline"
)

type AssetSpec struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
	Glob        bool   `json:"glob"`
}

type AssetState struct {
	AssetSpec
	Status   string `json:"status"`
	Size     int64  `json:"size,omitempty"`
	Path     string `json:"path,omitempty"`
	Message  string `json:"message,omitempty"`
	Progress int    `json:"progress,omitempty"`
}

type StepState struct {
	Code      string     `json:"code"`
	Label     string     `json:"label"`
	Status    string     `json:"status"`
	Message   string     `json:"message,omitempty"`
	Error     string     `json:"error,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

type CheckResult struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseURL      string `json:"release_url,omitempty"`
	CheckedAt       string `json:"checked_at"`
	Message         string `json:"message,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`

	StagedVersion string `json:"staged_version,omitempty"`

	StagePreserved bool `json:"stage_preserved,omitempty"`
}

type StageState struct {
	Mode          string       `json:"mode,omitempty"`
	Status        string       `json:"status"`
	Progress      int          `json:"progress"`
	TargetVersion string       `json:"target_version,omitempty"`
	Assets        []AssetState `json:"assets"`
	Message       string       `json:"message,omitempty"`
	ErrorCode     string       `json:"error_code,omitempty"`
	Cancellable   bool         `json:"cancellable"`
}

type TaskState struct {
	ID            string      `json:"id"`
	Kind          string      `json:"kind"`
	Status        string      `json:"status"`
	TargetVersion string      `json:"target_version,omitempty"`
	CurrentStep   string      `json:"current_step,omitempty"`
	FailureStep   string      `json:"failure_step,omitempty"`
	FailureReason string      `json:"failure_reason,omitempty"`
	ErrorCode     string      `json:"error_code,omitempty"`
	Steps         []StepState `json:"steps,omitempty"`

	AgentNodes []AgentNodeUpgrade `json:"agent_nodes,omitempty"`

	ExecutionMode string `json:"execution_mode,omitempty"`
	StageMode     string `json:"stage_mode,omitempty"`
	DryRun        bool   `json:"dry_run"`

	Restarts    []ProcessRestart `json:"restarts,omitempty"`
	Cancellable bool             `json:"cancellable"`
	StartedAt   *time.Time       `json:"started_at,omitempty"`
	CompletedAt *time.Time       `json:"completed_at,omitempty"`
}

type UpgradeHistoryRecord struct {
	ID             string      `json:"id"`
	StartedAt      time.Time   `json:"started_at"`
	CompletedAt    time.Time   `json:"completed_at"`
	DurationMs     int64       `json:"duration_ms"`
	FromVersion    string      `json:"from_version"`
	TargetVersion  string      `json:"target_version"`
	Mode           string      `json:"mode"`
	DeploymentType string      `json:"deployment_type"`
	Status         string      `json:"status"`
	FailureStep    string      `json:"failure_step,omitempty"`
	FailureReason  string      `json:"failure_reason,omitempty"`
	ErrorCode      string      `json:"error_code,omitempty"`
	Steps          []StepState `json:"steps,omitempty"`

	AgentNodes []AgentNodeUpgrade `json:"agent_nodes,omitempty"`

	ExecutionMode string           `json:"execution_mode,omitempty"`
	DryRun        bool             `json:"dry_run"`
	Restarts      []ProcessRestart `json:"restarts,omitempty"`
}

type StagedBundleCandidate struct {
	FileName        string    `json:"file_name"`
	RelativePath    string    `json:"relative_path"`
	Size            int64     `json:"size"`
	ModTime         time.Time `json:"mod_time"`
	InferredVersion string    `json:"inferred_version,omitempty"`
	ValidVersion    bool      `json:"valid_version"`
}

type StatusResponse struct {
	CurrentVersion  string       `json:"current_version"`
	GitCommit       string       `json:"git_commit,omitempty"`
	BuildTime       string       `json:"build_time,omitempty"`
	LatestVersion   string       `json:"latest_version,omitempty"`
	UpdateAvailable bool         `json:"update_available"`
	Checked         bool         `json:"checked"`
	OverallStatus   string       `json:"overall_status"`
	Stage           StageState   `json:"stage"`
	ActiveTask      *TaskState   `json:"active_task,omitempty"`
	LastCheck       *CheckResult `json:"last_check,omitempty"`
	MockMode        bool         `json:"mock_mode"`

	DeploymentType string `json:"deployment_type"`

	DockerComposeUpgradeCmd string `json:"docker_compose_upgrade_cmd,omitempty"`

	Architecture string `json:"architecture"`

	Agents []AgentVersionInfo `json:"agents,omitempty"`

	AgentsOutdated int `json:"agents_outdated"`

	RestartPlan      *RestartPlanInfo        `json:"restart_plan,omitempty"`
	StagingDir       string                  `json:"staging_dir,omitempty"`
	StagedCandidates []StagedBundleCandidate `json:"staged_candidates,omitempty"`
}

type CheckRequest struct {
	SimulateFailure string `json:"simulate_failure,omitempty"`
	ForceLatest     string `json:"force_latest,omitempty"`
}

type StageDownloadRequest struct {
	TargetVersion   string `json:"target_version,omitempty"`
	SimulateFailure string `json:"simulate_failure,omitempty"`
}

type ExecuteRequest struct {
	SimulateFailure string `json:"simulate_failure,omitempty"`

	Mode string `json:"mode,omitempty"`

	Apply bool `json:"apply,omitempty"`
}

type RolloutAgentsRequest struct {
	Mode         string `json:"mode,omitempty"`
	DryRun       bool   `json:"dry_run,omitempty"`
	SyncJarsOnly bool   `json:"sync_jars_only"`
}

func (r ExecuteRequest) ResolveMode() (string, error) {
	switch r.Mode {
	case ExecModeApply:
		return ExecModeApply, nil
	case ExecModeDryRun:
		if r.Apply {
			return "", fmt.Errorf("mode=dry_run conflicts with apply=true / mode=dry_run 与 apply=true 冲突")
		}
		return ExecModeDryRun, nil
	case "":
		if r.Apply {
			return ExecModeApply, nil
		}
		return ExecModeDryRun, nil
	default:
		return "", fmt.Errorf("invalid mode %q: must be %q or %q", r.Mode, ExecModeApply, ExecModeDryRun)
	}
}

type ProcessRestart struct {
	Component string `json:"component"`

	Strategy string     `json:"strategy,omitempty"`
	Status   string     `json:"status"`
	Message  string     `json:"message,omitempty"`
	OldPID   int        `json:"old_pid,omitempty"`
	NewPID   int        `json:"new_pid,omitempty"`
	At       *time.Time `json:"at,omitempty"`
}

type RestartPlanInfo struct {
	ControlPlaneStrategy string `json:"control_plane_strategy"`
	ControlPlaneDetail   string `json:"control_plane_detail,omitempty"`

	FrontendDetected bool   `json:"frontend_detected"`
	FrontendStrategy string `json:"frontend_strategy,omitempty"`

	RestartsAgents  bool `json:"restarts_agents"`
	RestartsProxies bool `json:"restarts_proxies"`

	SeaTunnelAffected bool `json:"seatunnel_affected"`
}
