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
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Transaction(ctx context.Context, fn func(tx *Repository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&Repository{db: tx})
	})
}

func (r *Repository) Create(ctx context.Context, cluster *Cluster) error {
	if cluster.Name == "" {
		return ErrClusterNameEmpty
	}

	var count int64
	if err := r.db.WithContext(ctx).Model(&Cluster{}).Where("name = ?", cluster.Name).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrClusterNameDuplicate
	}

	return r.db.WithContext(ctx).Create(cluster).Error
}

func (r *Repository) GetByID(ctx context.Context, id uint, preloadNodes bool) (*Cluster, error) {
	var cluster Cluster
	query := r.db.WithContext(ctx)
	if preloadNodes {
		query = query.Preload("Nodes")
	}
	if err := query.First(&cluster, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrClusterNotFound
		}
		return nil, err
	}
	return &cluster, nil
}

func (r *Repository) GetByName(ctx context.Context, name string) (*Cluster, error) {
	var cluster Cluster
	if err := r.db.WithContext(ctx).Where("name = ?", name).First(&cluster).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrClusterNotFound
		}
		return nil, err
	}
	return &cluster, nil
}

func (r *Repository) List(ctx context.Context, filter *ClusterFilter) ([]*Cluster, int64, error) {
	clusters, total, _, err := r.ListWithWarnings(ctx, filter)
	return clusters, total, err
}

func (r *Repository) ListWithWarnings(ctx context.Context, filter *ClusterFilter) ([]*Cluster, int64, []string, error) {
	query := r.db.WithContext(ctx).Model(&Cluster{})

	if filter != nil {
		scope, err := NormalizeClusterScope(filter.Scope)
		if err != nil {
			return nil, 0, nil, err
		}
		if filter.Name != "" {
			query = query.Where("LOWER(name) LIKE LOWER(?)", "%"+filter.Name+"%")
		}
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
		if filter.DeploymentMode != "" {
			query = query.Where("deployment_mode = ?", filter.DeploymentMode)
		}
		switch scope {
		case "", ClusterScopeManaged:
			query = query.Where("auto_registered = ?", false)
		case ClusterScopePersistent:
			query = query.Where(
				"auto_registered = ? AND COALESCE(infra_type, '') NOT IN (?, ?)",
				false,
				string(infra.TypeK8sAppTemplate),
				string(infra.TypeK8sAppInstance),
			)
		case ClusterScopeAppTemplates:
			query = query.Where(
				"auto_registered = ? AND infra_type = ?",
				false,
				string(infra.TypeK8sAppTemplate),
			)
		case ClusterScopeAppInstances:
			query = query.Where("auto_registered = ?", true)
		case ClusterScopeAll:
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, nil, err
	}
	if total == 0 {
		return []*Cluster{}, 0, []string{}, nil
	}

	if filter != nil && filter.PageSize > 0 {
		offset := 0
		if filter.Page > 0 {
			offset = (filter.Page - 1) * filter.PageSize
		}
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	var clusters []*Cluster
	if err := query.Omit("Config").Preload("Nodes").Order("created_at DESC").Find(&clusters).Error; err != nil {
		return nil, 0, nil, err
	}

	warnings := r.hydrateClusterConfigs(ctx, clusters)
	return clusters, total, warnings, nil
}

func (r *Repository) ListByParentClusterID(ctx context.Context, parentID uint, limit int) ([]*Cluster, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var clusters []*Cluster
	if err := r.db.WithContext(ctx).
		Omit("Config").
		Where("parent_cluster_id = ?", parentID).
		Order("created_at DESC").
		Limit(limit).
		Find(&clusters).Error; err != nil {
		return nil, err
	}
	_ = r.hydrateClusterConfigs(ctx, clusters)
	return clusters, nil
}

func (r *Repository) ListEphemeralInstances(ctx context.Context, limit int) ([]*Cluster, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	var clusters []*Cluster
	if err := r.db.WithContext(ctx).
		Omit("Config").
		Where("auto_registered = ?", true).
		Order("created_at ASC").
		Limit(limit).
		Find(&clusters).Error; err != nil {
		return nil, err
	}
	_ = r.hydrateClusterConfigs(ctx, clusters)
	return clusters, nil
}

func (r *Repository) hydrateClusterConfigs(ctx context.Context, clusters []*Cluster) []string {
	warnings := make([]string, 0)
	ids := make([]uint, 0, len(clusters))
	for _, cluster := range clusters {
		if cluster != nil {
			ids = append(ids, cluster.ID)
		}
	}
	if len(ids) == 0 {
		return warnings
	}

	configs := make(map[uint][]byte, len(ids))
	chunkErrors := make(map[uint]error)
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		chunk := ids[start:end]
		rows, queryErr := r.db.WithContext(ctx).Raw("SELECT id, config FROM clusters WHERE id IN ?", chunk).Rows()
		if queryErr != nil {
			for _, id := range chunk {
				chunkErrors[id] = queryErr
			}
			continue
		}
		for rows.Next() {
			var id uint
			var raw sql.NullString
			if scanErr := rows.Scan(&id, &raw); scanErr != nil {
				warnings = append(warnings, fmt.Sprintf("failed to scan one cluster config row: %v", scanErr))
				continue
			}
			if raw.Valid {
				configs[id] = []byte(raw.String)
			} else {
				configs[id] = nil
			}
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			warnings = append(warnings, fmt.Sprintf("failed to iterate cluster config rows: %v", rowsErr))
		}
		_ = rows.Close()
	}

	for _, cluster := range clusters {
		if cluster == nil {
			continue
		}
		if readErr := chunkErrors[cluster.ID]; readErr != nil {
			cluster.Config = nil
			cluster.ConfigScanError = readErr.Error()
			warnings = append(warnings, fmt.Sprintf("cluster %q (id=%d): failed to read config: %v", cluster.Name, cluster.ID, readErr))
			continue
		}
		bytes := configs[cluster.ID]
		if len(bytes) == 0 {
			cluster.Config = nil
			continue
		}
		var cfg ClusterConfig
		if jsonErr := json.Unmarshal(bytes, &cfg); jsonErr != nil {
			cluster.Config = nil
			cluster.ConfigScanError = jsonErr.Error()
			warnings = append(warnings, fmt.Sprintf("cluster %q (id=%d): invalid config JSON: %v", cluster.Name, cluster.ID, jsonErr))
			continue
		}
		cluster.Config = cfg
	}
	return warnings
}

func (r *Repository) Update(ctx context.Context, cluster *Cluster) error {
	var existing Cluster
	if err := r.db.WithContext(ctx).First(&existing, cluster.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrClusterNotFound
		}
		return err
	}

	if cluster.Name != "" && cluster.Name != existing.Name {
		var count int64
		if err := r.db.WithContext(ctx).Model(&Cluster{}).Where("name = ? AND id != ?", cluster.Name, cluster.ID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrClusterNameDuplicate
		}
	}

	return r.db.WithContext(ctx).Omit(clause.Associations).Save(cluster).Error
}

func (r *Repository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("cluster_id = ?", id).Delete(&ClusterNode{}).Error; err != nil {
			return err
		}

		result := tx.Delete(&Cluster{}, id)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrClusterNotFound
		}
		return nil
	})
}

func (r *Repository) UpdateStatus(ctx context.Context, id uint, status ClusterStatus) error {
	result := r.db.WithContext(ctx).Model(&Cluster{}).Where("id = ?", id).Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrClusterNotFound
	}
	return nil
}

func (r *Repository) UpdateStatusIfChanged(ctx context.Context, id uint, status ClusterStatus) error {
	return r.db.WithContext(ctx).Model(&Cluster{}).Where("id = ? AND status <> ?", id, status).Update("status", status).Error
}

func (r *Repository) GetByIDs(ctx context.Context, ids []uint) ([]*Cluster, error) {
	if len(ids) == 0 {
		return []*Cluster{}, nil
	}
	seen := make(map[uint]struct{}, len(ids))
	unique := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return []*Cluster{}, nil
	}
	out := make([]*Cluster, 0, len(unique))
	for start := 0; start < len(unique); start += 500 {
		end := start + 500
		if end > len(unique) {
			end = len(unique)
		}
		var batch []*Cluster
		if err := r.db.WithContext(ctx).Omit("Config").Where("id IN ?", unique[start:end]).Find(&batch).Error; err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	_ = r.hydrateClusterConfigs(ctx, out)
	return out, nil
}

func (r *Repository) ExistsByName(ctx context.Context, name string) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&Cluster{}).Where("name = ?", name).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *Repository) AddNode(ctx context.Context, node *ClusterNode) error {
	var cluster Cluster
	if err := r.db.WithContext(ctx).First(&cluster, node.ClusterID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrClusterNotFound
		}
		return err
	}

	var count int64
	if err := r.db.WithContext(ctx).Model(&ClusterNode{}).
		Where("cluster_id = ? AND host_id = ? AND role = ?", node.ClusterID, node.HostID, node.Role).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrNodeAlreadyExists
	}

	return r.db.WithContext(ctx).Create(node).Error
}

func (r *Repository) GetNodeByID(ctx context.Context, id uint) (*ClusterNode, error) {
	var node ClusterNode
	if err := r.db.WithContext(ctx).First(&node, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNodeNotFound
		}
		return nil, err
	}
	return &node, nil
}

func (r *Repository) GetNodeByHostID(ctx context.Context, hostID uint) (*ClusterNode, error) {
	var node ClusterNode
	if err := r.db.WithContext(ctx).Where("host_id = ?", hostID).First(&node).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &node, nil
}

func (r *Repository) GetNodesByClusterID(ctx context.Context, clusterID uint) ([]*ClusterNode, error) {
	var nodes []*ClusterNode
	if err := r.db.WithContext(ctx).Where("cluster_id = ?", clusterID).Find(&nodes).Error; err != nil {
		return nil, err
	}
	return nodes, nil
}

func (r *Repository) GetNodeByClusterAndHost(ctx context.Context, clusterID uint, hostID uint) (*ClusterNode, error) {
	var node ClusterNode
	if err := r.db.WithContext(ctx).Where("cluster_id = ? AND host_id = ?", clusterID, hostID).First(&node).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &node, nil
}

func (r *Repository) GetNodeByClusterAndHostAndRole(ctx context.Context, clusterID uint, hostID uint, role string) (*ClusterNode, error) {
	var node ClusterNode
	if err := r.db.WithContext(ctx).Where("cluster_id = ? AND host_id = ? AND role = ?", clusterID, hostID, role).First(&node).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &node, nil
}

func (r *Repository) GetNodesByHostID(ctx context.Context, hostID uint) ([]*ClusterNode, error) {
	var nodes []*ClusterNode
	if err := r.db.WithContext(ctx).Where("host_id = ?", hostID).Find(&nodes).Error; err != nil {
		return nil, err
	}
	return nodes, nil
}

func (r *Repository) RemoveNode(ctx context.Context, nodeID uint) error {
	result := r.db.WithContext(ctx).Delete(&ClusterNode{}, nodeID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNodeNotFound
	}
	return nil
}

func (r *Repository) RemoveNodeByClusterAndHost(ctx context.Context, clusterID, hostID uint) error {
	result := r.db.WithContext(ctx).Where("cluster_id = ? AND host_id = ?", clusterID, hostID).Delete(&ClusterNode{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNodeNotFound
	}
	return nil
}

func (r *Repository) UpdateNodeStatus(ctx context.Context, nodeID uint, status NodeStatus) error {
	result := r.db.WithContext(ctx).Model(&ClusterNode{}).Where("id = ?", nodeID).Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNodeNotFound
	}
	return nil
}

func (r *Repository) UpdateNodeProcess(ctx context.Context, nodeID uint, pid int, processStatus string) error {
	return r.UpdateNodeProcessStatus(ctx, nodeID, pid, processStatus)
}

func (r *Repository) UpdateNode(ctx context.Context, node *ClusterNode) error {
	result := r.db.WithContext(ctx).Save(node)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNodeNotFound
	}
	return nil
}

func (r *Repository) CountNodesByClusterID(ctx context.Context, clusterID uint) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&ClusterNode{}).Where("cluster_id = ?", clusterID).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *Repository) GetClustersWithHostID(ctx context.Context, hostID uint) ([]*Cluster, error) {
	var clusters []*Cluster
	if err := r.db.WithContext(ctx).
		Distinct("clusters.*").
		Joins("JOIN cluster_nodes ON cluster_nodes.cluster_id = clusters.id").
		Where("cluster_nodes.host_id = ?", hostID).
		Find(&clusters).Error; err != nil {
		return nil, err
	}
	return clusters, nil
}

func (r *Repository) GetNodeByHostAndInstallDir(ctx context.Context, hostID uint, installDir string) (uint, uint, bool, error) {
	var node ClusterNode
	if err := r.db.WithContext(ctx).Where("host_id = ? AND install_dir = ?", hostID, installDir).First(&node).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 0, false, nil
		}
		return 0, 0, false, err
	}
	return node.ClusterID, node.ID, true, nil
}

func (r *Repository) GetNodeByHostAndInstallDirAndRole(ctx context.Context, hostID uint, installDir, role string) (uint, uint, bool, error) {
	var node ClusterNode
	if err := r.db.WithContext(ctx).Where("host_id = ? AND install_dir = ? AND role = ?", hostID, installDir, role).First(&node).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 0, false, nil
		}
		return 0, 0, false, err
	}
	return node.ClusterID, node.ID, true, nil
}

func (r *Repository) UpdateNodeProcessStatus(ctx context.Context, nodeID uint, pid int, processStatus string) error {
	var nodeStatus NodeStatus
	switch processStatus {
	case "running":
		nodeStatus = NodeStatusRunning
	case "stopped":
		nodeStatus = NodeStatusStopped
	case "crashed":
		nodeStatus = NodeStatusError
	default:
		nodeStatus = NodeStatusStopped
	}

	now := time.Now()
	updates := map[string]interface{}{
		"process_pid":   pid,
		"status":        nodeStatus,
		"last_event_at": now,
	}

	result := r.db.WithContext(ctx).Model(&ClusterNode{}).Where("id = ?", nodeID).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNodeNotFound
	}
	return nil
}

func (r *Repository) GetNodesByClusterIDWithHost(ctx context.Context, clusterID uint) ([]*ClusterNode, error) {
	var nodes []*ClusterNode
	if err := r.db.WithContext(ctx).Where("cluster_id = ?", clusterID).Find(&nodes).Error; err != nil {
		return nil, err
	}
	return nodes, nil
}
