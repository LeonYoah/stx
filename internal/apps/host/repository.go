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

package host

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/environment"
	"gorm.io/gorm"
)

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, host *Host) error {

	if host.Name == "" {
		return ErrHostNameEmpty
	}

	if host.HostType == HostTypeBareMetal || host.HostType == "" {
		if !ValidateIPAddress(host.IPAddress) {
			return ErrHostIPInvalid
		}
	}

	var count int64
	if err := r.db.WithContext(ctx).Model(&Host{}).Where("name = ?", host.Name).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrHostNameDuplicate
	}

	if (host.HostType == HostTypeBareMetal || host.HostType == "") && host.IPAddress != "" {
		count = 0
		if err := r.db.WithContext(ctx).Model(&Host{}).Where("ip_address = ?", host.IPAddress).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrHostIPDuplicate
		}
	}

	return r.db.WithContext(ctx).Create(host).Error
}

func (r *Repository) GetByID(ctx context.Context, id uint) (*Host, error) {
	var host Host
	if err := r.db.WithContext(ctx).First(&host, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrHostNotFound
		}
		return nil, err
	}
	return &host, nil
}

func (r *Repository) GetByIP(ctx context.Context, ip string) (*Host, error) {
	var host Host
	if err := r.db.WithContext(ctx).Where("ip_address = ?", ip).First(&host).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrHostNotFound
		}
		return nil, err
	}
	return &host, nil
}

func (r *Repository) GetLocalClusterHost(ctx context.Context) (*Host, error) {
	var host Host
	if err := r.db.WithContext(ctx).
		Where("host_type = ?", HostTypeKubernetes).
		Where("k8s_auth_mode = ?", "in_cluster").
		Order("id asc").
		First(&host).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrHostNotFound
		}
		return nil, err
	}
	return &host, nil
}

func (r *Repository) GetByName(ctx context.Context, name string) (*Host, error) {
	var host Host
	if err := r.db.WithContext(ctx).Where("name = ?", name).First(&host).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrHostNotFound
		}
		return nil, err
	}
	return &host, nil
}

func (r *Repository) GetByAgentID(ctx context.Context, agentID string) (*Host, error) {
	var host Host
	if err := r.db.WithContext(ctx).Where("agent_id = ?", agentID).First(&host).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrHostNotFound
		}
		return nil, err
	}
	return &host, nil
}

func (r *Repository) ListKubernetesHosts(ctx context.Context) ([]*Host, error) {
	hosts := make([]*Host, 0)
	if err := r.db.WithContext(ctx).Where("host_type = ?", HostTypeKubernetes).Order("id asc").Find(&hosts).Error; err != nil {
		return nil, err
	}
	return hosts, nil
}

func (r *Repository) GetByIDs(ctx context.Context, ids []uint) ([]*Host, error) {
	if len(ids) == 0 {
		return []*Host{}, nil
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
		return []*Host{}, nil
	}
	hosts := make([]*Host, 0, len(unique))
	for start := 0; start < len(unique); start += 500 {
		end := start + 500
		if end > len(unique) {
			end = len(unique)
		}
		var batch []*Host
		if err := r.db.WithContext(ctx).Where("id IN ?", unique[start:end]).Find(&batch).Error; err != nil {
			return nil, err
		}
		hosts = append(hosts, batch...)
	}
	return hosts, nil
}

func (r *Repository) List(ctx context.Context, filter *HostFilter, heartbeatTimeout time.Duration, since time.Time) ([]*Host, int64, error) {
	query := r.db.WithContext(ctx).Model(&Host{})

	if filter != nil {
		if filter.Name != "" {
			query = query.Where("LOWER(name) LIKE LOWER(?)", "%"+filter.Name+"%")
		}
		if filter.Environment != nil {
			env, err := environment.Parse(*filter.Environment)
			if err != nil {
				return nil, 0, err
			}
			query = query.Where("environment = ?", env)
		}
		if filter.HostType != "" {
			query = query.Where("host_type = ?", filter.HostType)
		}
		if filter.IPAddress != "" {
			query = query.Where("LOWER(ip_address) LIKE LOWER(?)", "%"+filter.IPAddress+"%")
		}
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
		if filter.AgentStatus != "" {
			query = query.Where("agent_status = ?", filter.AgentStatus)
		}
		if filter.IsOnline != nil {
			now := time.Now().UTC()
			cutoff := now.Add(-heartbeatTimeout)
			if !since.IsZero() && since.UTC().After(cutoff) {
				if *filter.IsOnline {
					query = query.Where(
						"(host_type = ? AND status = ? AND (k8s_credential_expires_at IS NULL OR k8s_credential_expires_at > ?)) OR (host_type <> ? AND last_heartbeat IS NOT NULL AND last_heartbeat > ? AND last_heartbeat >= ?)",
						HostTypeKubernetes, HostStatusConnected, now, HostTypeKubernetes, since.UTC(), cutoff,
					)
				} else {
					query = query.Where(
						"NOT ((host_type = ? AND status = ? AND (k8s_credential_expires_at IS NULL OR k8s_credential_expires_at > ?)) OR (host_type <> ? AND last_heartbeat IS NOT NULL AND last_heartbeat > ? AND last_heartbeat >= ?))",
						HostTypeKubernetes, HostStatusConnected, now, HostTypeKubernetes, since.UTC(), cutoff,
					)
				}
			} else {
				if *filter.IsOnline {
					query = query.Where(
						"(host_type = ? AND status = ? AND (k8s_credential_expires_at IS NULL OR k8s_credential_expires_at > ?)) OR (host_type <> ? AND last_heartbeat IS NOT NULL AND last_heartbeat >= ?)",
						HostTypeKubernetes, HostStatusConnected, now, HostTypeKubernetes, cutoff,
					)
				} else {
					query = query.Where(
						"NOT ((host_type = ? AND status = ? AND (k8s_credential_expires_at IS NULL OR k8s_credential_expires_at > ?)) OR (host_type <> ? AND last_heartbeat IS NOT NULL AND last_heartbeat >= ?))",
						HostTypeKubernetes, HostStatusConnected, now, HostTypeKubernetes, cutoff,
					)
				}
			}
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*Host{}, 0, nil
	}

	if filter != nil && filter.PageSize > 0 {
		offset := 0
		if filter.Page > 0 {
			offset = (filter.Page - 1) * filter.PageSize
		}
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	var hosts []*Host
	if err := query.Order("created_at DESC").Find(&hosts).Error; err != nil {
		return nil, 0, err
	}

	return hosts, total, nil
}

func (r *Repository) Update(ctx context.Context, host *Host) error {

	var existing Host
	if err := r.db.WithContext(ctx).First(&existing, host.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrHostNotFound
		}
		return err
	}

	if host.IPAddress != "" && !ValidateIPAddress(host.IPAddress) {
		return ErrHostIPInvalid
	}

	if host.Name != "" && host.Name != existing.Name {
		var count int64
		if err := r.db.WithContext(ctx).Model(&Host{}).Where("name = ? AND id != ?", host.Name, host.ID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrHostNameDuplicate
		}
	}

	if host.IPAddress != "" && host.IPAddress != existing.IPAddress {
		var count int64
		if err := r.db.WithContext(ctx).Model(&Host{}).Where("ip_address = ? AND id != ?", host.IPAddress, host.ID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrHostIPDuplicate
		}
	}

	return r.db.WithContext(ctx).
		Omit("last_heartbeat", "cpu_usage", "memory_usage", "disk_usage", "agent_status", "agent_id", "agent_version", "timezone").
		Save(host).Error
}

func (r *Repository) UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	if len(updates) == 0 {
		return nil
	}
	result := r.db.WithContext(ctx).Model(&Host{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrHostNotFound
	}
	return nil
}

func (r *Repository) Delete(ctx context.Context, id uint) error {
	result := r.db.WithContext(ctx).Delete(&Host{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrHostNotFound
	}
	return nil
}

func (r *Repository) UpdateAgentStatus(ctx context.Context, id uint, status AgentStatus, agentID string, version string) error {
	updates := map[string]interface{}{
		"agent_status":  status,
		"agent_id":      agentID,
		"agent_version": version,
	}

	switch status {
	case AgentStatusInstalled:
		updates["status"] = HostStatusConnected

		updates["last_heartbeat"] = time.Now()
	case AgentStatusOffline:
		updates["status"] = HostStatusOffline
	}

	result := r.db.WithContext(ctx).Model(&Host{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrHostNotFound
	}
	return nil
}

func (r *Repository) UpdateHeartbeat(ctx context.Context, id uint, cpuUsage, memoryUsage, diskUsage float64, timezone string) error {
	now := time.Now().UTC()
	updates := map[string]interface{}{
		"last_heartbeat": now,
		"cpu_usage":      cpuUsage,
		"memory_usage":   memoryUsage,
		"disk_usage":     diskUsage,
	}
	if tz := strings.TrimSpace(timezone); tz != "" {
		updates["timezone"] = tz
	}
	result := r.db.WithContext(ctx).Model(&Host{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrHostNotFound
	}
	return nil
}

func (r *Repository) UpdateHeartbeatByAgentID(ctx context.Context, agentID string, cpuUsage, memoryUsage, diskUsage float64, timezone string) error {
	now := time.Now().UTC()
	updates := map[string]interface{}{
		"last_heartbeat": now,
		"cpu_usage":      cpuUsage,
		"memory_usage":   memoryUsage,
		"disk_usage":     diskUsage,
		"agent_status":   gorm.Expr("CASE WHEN agent_status = ? THEN ? ELSE agent_status END", AgentStatusOffline, AgentStatusInstalled),
		"status":         gorm.Expr("CASE WHEN status = ? THEN ? ELSE status END", HostStatusOffline, HostStatusConnected),
	}
	if tz := strings.TrimSpace(timezone); tz != "" {
		updates["timezone"] = tz
	}
	result := r.db.WithContext(ctx).Model(&Host{}).Where("agent_id = ?", agentID).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrHostNotFound
	}
	return nil
}

func (r *Repository) UpdateSystemInfo(ctx context.Context, id uint, osType, arch string, cpuCores int, totalMemory, totalDisk int64) error {
	result := r.db.WithContext(ctx).Model(&Host{}).Where("id = ?", id).Updates(map[string]interface{}{
		"os_type":      osType,
		"arch":         arch,
		"cpu_cores":    cpuCores,
		"total_memory": totalMemory,
		"total_disk":   totalDisk,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrHostNotFound
	}
	return nil
}

func (r *Repository) MarkOfflineHosts(ctx context.Context, timeout time.Duration) (int64, error) {
	cutoff := time.Now().UTC().Add(-timeout)
	result := r.db.WithContext(ctx).Model(&Host{}).
		Where("agent_status = ? AND last_heartbeat < ?", AgentStatusInstalled, cutoff).
		Updates(map[string]interface{}{
			"agent_status": AgentStatusOffline,
			"status":       HostStatusOffline,
		})
	return result.RowsAffected, result.Error
}

func (r *Repository) ExistsByName(ctx context.Context, name string) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&Host{}).Where("name = ?", name).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *Repository) GetAgentEndpointSetting(ctx context.Context) (*AgentEndpointSetting, error) {
	if r == nil || r.db == nil {
		return &AgentEndpointSetting{ID: agentEndpointSingletonID}, nil
	}
	var setting AgentEndpointSetting
	err := r.db.WithContext(ctx).Where("id = ?", agentEndpointSingletonID).First(&setting).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &AgentEndpointSetting{ID: agentEndpointSingletonID}, nil
		}
		return &AgentEndpointSetting{ID: agentEndpointSingletonID}, err
	}
	return &setting, nil
}

func (r *Repository) SaveAgentEndpointSetting(ctx context.Context, setting *AgentEndpointSetting) error {
	if setting == nil {
		return nil
	}
	setting.ID = agentEndpointSingletonID
	return r.db.WithContext(ctx).Save(setting).Error
}
