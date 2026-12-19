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

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

const (
	clusterExecutionModule = "cluster"

	clusterDeleteOperationID     = "cluster.delete"
	clusterNodeRemoveOperationID = "cluster.node.remove"

	clusterDeleteImpact      = "仅从 STX 列表移除该集群并停止 STX Java Proxy，不会停止节点上运行中的 SeaTunnel 进程，也不会删除安装目录。"
	clusterForceDeleteImpact = "将停止运行中的 SeaTunnel 进程和 STX Java Proxy，通知 Agent 删除节点上的 SeaTunnel 安装目录，并从 STX 列表移除该集群。"
	clusterNodeRemoveImpact  = "移除节点会删除节点定义；如果节点仍在运行，应先停止节点。"
)

func (h *Handler) clusterDeleteImpactMessage(ctx context.Context, clusterID uint, forceDelete bool) string {
	if h != nil && h.service != nil {
		if cluster, err := h.service.Get(ctx, clusterID); err == nil && cluster != nil && cluster.IsKubernetes() {
			if cluster.IsK8sAppInstance() {
				if forceDelete {
					return locale.Pick(ctx,
						"将从 STX 移除该临时 Application 实例记录，并取消仍在运行的 Kubernetes Job；不影响父模板、STX Java Proxy 与历史作业记录。",
						"Removes this ephemeral Application instance from STX and cancels its Kubernetes Job if still running; parent template, STX Java Proxy, and job history remain intact.")
				}
				return locale.Pick(ctx,
					"将从 STX 移除该临时 Application 实例记录；不影响父模板、STX Java Proxy 与历史作业记录。",
					"Removes this ephemeral Application instance from STX; parent template, STX Java Proxy, and job history remain intact.")
			}
			if cluster.IsK8sAppTemplate() {
				return locale.Pick(ctx,
					"将从 STX 删除该 Kubernetes Application 模板记录、其 STX 托管 ConfigMap 与 STX Java Proxy，不会删除历史作业记录。",
					"Removes this Kubernetes Application template, its STX-managed ConfigMap, and STX Java Proxy from STX without deleting job history.")
			}
			cfg := cluster.K8sSessionConfig()
			if cfg != nil && cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {
				if forceDelete {
					return locale.Pick(ctx,
						"将从 STX 移除该由 STX 部署的 Kubernetes 集群并清理 STX Java Proxy，同时在目标命名空间删除 STX 管理的 StatefulSet、Service 与 ConfigMap（不删除外部 PVC）。",
						"Removes this STX-deployed Kubernetes cluster and STX Java Proxy from STX, and deletes STX-managed StatefulSets, Services, and ConfigMaps in the target namespace (external PVCs are preserved).")
				}
				return locale.Pick(ctx,
					"仅从 STX 移除该由 STX 部署的 Kubernetes 集群并清理 STX Java Proxy，不停止或删除命名空间内的 SeaTunnel 部署；如需同时删除，请启用 force_delete。",
					"Only removes this STX-deployed Kubernetes cluster and STX Java Proxy from STX without deleting SeaTunnel deployments in the namespace; pass force_delete to also delete them.")
			}
			if forceDelete {
				targets := strings.Join(k8s.AdoptedCleanupTargets(cfg), ", ")
				if targets != "" {
					return locale.Pick(ctx,
						fmt.Sprintf("将从 STX 移除该已纳管的 Kubernetes 集群并清理 STX Java Proxy，同时删除已登记的 Kubernetes 资源（%s），不会删除外部 ConfigMap 与 PVC。", targets),
						fmt.Sprintf("Removes this adopted Kubernetes cluster and STX Java Proxy from STX, and deletes the registered Kubernetes resources (%s) while preserving external ConfigMaps and PVCs.", targets))
				}
				return locale.Pick(ctx,
					"将从 STX 移除该已纳管的 Kubernetes 集群并清理 STX Java Proxy，同时删除已登记的 Master/Worker 部署与 Master Service（不删除外部 ConfigMap 与 PVC）。",
					"Removes this adopted Kubernetes cluster and STX Java Proxy from STX, and deletes the registered Master/Worker deployments and Master Service (external ConfigMaps and PVCs are preserved).")
			}
			return locale.Pick(ctx,
				"仅从 STX 移除该已纳管的 Kubernetes 集群并清理 STX Java Proxy，不会删除或修改原有的 SeaTunnel Kubernetes 部署与服务。",
				"Only removes this adopted Kubernetes cluster and STX Java Proxy from STX without deleting or modifying existing SeaTunnel Kubernetes deployments or Services.")
		}
	}
	if forceDelete {
		return locale.Pick(ctx,
			clusterForceDeleteImpact,
			"Stops running SeaTunnel processes and STX Java Proxy, asks Agents to delete SeaTunnel install directories on nodes, and removes this cluster from STX.")
	}
	return locale.Pick(ctx,
		clusterDeleteImpact,
		"Only removes this cluster from STX and stops STX Java Proxy without stopping running SeaTunnel processes or deleting host install directories.")
}

func (h *Handler) SetExecutionService(svc *executionapp.Service) {
	if h == nil {
		return
	}
	h.executionService = svc
}

func (h *Handler) beginDeleteWrite(c *gin.Context, operationID, moduleRef, impact string, requestHash string) (*executionapp.Execution, bool, error) {
	if h == nil || h.executionService == nil {
		return nil, false, fmt.Errorf("cluster execution service is not configured")
	}
	metadata := executionapp.MetadataFromGin(c)
	user := auth.GetUserFromContext(c)
	actor := executionapp.Actor{UserID: auth.GetUserIDFromContext(c)}
	if user != nil {
		actor.IsAdmin = user.IsAdmin
	}
	return h.executionService.BeginSynchronous(c.Request.Context(), actor, executionapp.SynchronousInput{
		OperationID:    operationID,
		Module:         clusterExecutionModule,
		ModuleRef:      moduleRef,
		RequestID:      metadata.RequestID,
		IdempotencyKey: metadata.IdempotencyKey,
		RequestHash:    requestHash,
		RiskLevel:      executionapp.RiskLevelR2,
		Impact:         impact,
		Confirmed:      metadata.Confirmed,
		ConfirmationID: metadata.ConfirmationID,
		ClientType:     metadata.ClientType,
	})
}

func (h *Handler) finishDeleteWrite(c *gin.Context, item *executionapp.Execution, resultRef string, runErr error) {
	if h == nil || h.executionService == nil || item == nil {
		return
	}
	finishContext := context.WithoutCancel(c.Request.Context())
	if err := h.executionService.FinishSynchronous(finishContext, item, resultRef, runErr); err != nil {
		logger.WarnF(finishContext, "[Cluster] 更新同步删除执行记录失败: execution_id=%s err=%v", item.ExecutionID, err)
	}
}

func (h *Handler) writeExistingDelete(c *gin.Context, item *executionapp.Execution, respondOK func()) {
	if item == nil || item.Status != executionapp.StatusSucceeded {
		status := executionapp.Status("")
		if item != nil {
			status = item.Status
		}
		executionapp.WriteError(c, fmt.Errorf("%w: previous status %s", executionapp.ErrConcurrentUpdate, status))
		return
	}
	respondOK()
}

func clusterDeleteRequestHash(clusterID uint64, forceDelete bool) (string, error) {
	return executionapp.HashRequest(struct {
		ID          uint64 `json:"id"`
		ForceDelete bool   `json:"force_delete"`
	}{ID: clusterID, ForceDelete: forceDelete})
}

func clusterNodeRemoveRequestHash(clusterID, nodeID uint64) (string, error) {
	return executionapp.HashRequest(struct {
		ID     uint64 `json:"id"`
		NodeID uint64 `json:"node_id"`
	}{ID: clusterID, NodeID: nodeID})
}

func moduleRefUint(id uint64) string {
	return strconv.FormatUint(id, 10)
}

func moduleRefClusterNode(clusterID, nodeID uint64) string {
	return strings.TrimSpace(moduleRefUint(clusterID) + "/" + moduleRefUint(nodeID))
}
