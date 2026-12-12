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

package cluster

import "errors"

var (
	ErrClusterNotFound                         = errors.New("cluster: cluster not found")
	ErrClusterNameDuplicate                    = errors.New("cluster: cluster name already exists")
	ErrClusterNameEmpty                        = errors.New("cluster: cluster name cannot be empty")
	ErrClusterHasRunningTask                   = errors.New("cluster: cluster has running tasks and cannot be deleted")
	ErrNodeStillRunning                        = errors.New("cluster: node is still running; stop it before remove or delete")
	ErrNodeNotFound                            = errors.New("cluster: node not found")
	ErrNodeAlreadyExists                       = errors.New("cluster: host already has a node with this role in the cluster")
	ErrNodeAgentNotInstalled                   = errors.New("cluster: host agent is not installed")
	ErrInvalidDeploymentMode                   = errors.New("cluster: invalid deployment mode")
	ErrInvalidClusterScope                     = errors.New("cluster: invalid scope; expected managed, persistent, session, app_templates, app_instances, or all")
	ErrInvalidNodeRole                         = errors.New("cluster: invalid node role")
	ErrInvalidHazelcastPort                    = errors.New("cluster: hazelcast port is required and must be valid")
	ErrInvalidAPIPort                          = errors.New("cluster: api port must be valid when provided")
	ErrInvalidWorkerPort                       = errors.New("cluster: worker port must be valid when provided")
	ErrNodeBatchEntriesRequired                = errors.New("cluster: at least one node entry is required")
	ErrInvalidNodeJVMOverride                  = errors.New("cluster: jvm override must be greater than 0 when provided")
	ErrPrecheckFailed                          = errors.New("cluster: node precheck failed")
	ErrRegistrySecretForbidden                 = errors.New("cluster: missing namespace secrets permission for registry pull secret")
	ErrK8sClusterAlreadyAdopted                = errors.New("cluster: kubernetes workload is already registered")
	ErrK8sAdoptExternalURLRequired             = errors.New("cluster: external_base_url is required when adopted master service is not NodePort")
	ErrSeparatedClusterRequiresMasterAndWorker = errors.New("cluster: separated deployment mode requires at least one master and one worker node")
	ErrNotK8sAppTemplate                       = errors.New("cluster: target cluster is not a kubernetes application template")
	ErrK8sConfigMapReadOnly                    = errors.New("cluster: external_ref configmap is read-only; switch to stx_managed or edit in Kubernetes directly")
	ErrInvalidK8sConfigMapFileName             = errors.New("cluster: invalid configmap file name")
	ErrInvalidK8sConfigMapContent              = errors.New("cluster: invalid configmap file content")
	ErrInvalidNodeLogRequest                   = errors.New("cluster: invalid node log request")

	ErrClusterScaleInProgress         = errors.New("cluster: another scaling operation is running on this cluster")
	ErrScaleRollingRestartUnavailable = errors.New("cluster: rolling restart is not available for this plan")
	ErrScaleOperationNotFound         = errors.New("cluster: scaling operation not found")
	ErrScaleOperationCorrupted        = errors.New("cluster: scaling operation plan snapshot is invalid")
	ErrScaleOperationNotRetryable     = errors.New("cluster: only failed scaling operations can be retried")
	ErrScaleInvalidRequest            = errors.New("cluster: invalid scaling request")
	ErrScalePlanBlocked               = errors.New("cluster: scaling plan has blocking items")
	ErrScalePlanChanged               = errors.New("cluster: scaling plan changed since precheck, please precheck again")
	ErrScaleRestartAckRequired        = errors.New("cluster: restarting existing nodes with loopback member addresses must be acknowledged")
	ErrScaleJobsRiskAckRequired       = errors.New("cluster: running jobs risk must be acknowledged before removing the node")
	ErrScaleNotConfigured             = errors.New("cluster: scaling orchestrator is not fully configured")
)

const (
	ErrorCodeClusterScaleInProgress         = "cluster_scale_in_progress"
	ErrorCodeScaleRollingRestartUnavailable = "scale_rolling_restart_unavailable"
	ErrorCodeScaleOperationNotFound         = "scale_operation_not_found"
	ErrorCodeScaleNotRetryable              = "scale_operation_not_retryable"
	ErrorCodeScaleInvalidRequest            = "scale_invalid_request"
	ErrorCodeScalePlanBlocked               = "scale_plan_blocked"
	ErrorCodeScalePlanChanged               = "scale_plan_changed"
	ErrorCodeScaleRestartAckRequired        = "scale_restart_ack_required"
	ErrorCodeScaleJobsAckRequired           = "scale_jobs_risk_ack_required"
)

const (
	ErrCodeClusterNotFound       = 3001
	ErrCodeClusterNameDuplicate  = 3002
	ErrCodeClusterHasRunningTask = 3003
	ErrCodeNodeAgentNotInstalled = 3004
	ErrCodeNodeNotFound          = 3005
	ErrCodeNodeAlreadyExists     = 3006
)
