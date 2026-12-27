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
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const defaultReconcileLeaseTTL = 30 * time.Second

type SyncClusterReconcileLease struct {
	ClusterID  uint      `json:"cluster_id" gorm:"primaryKey;autoIncrement:false"`
	OwnerID    string    `json:"owner_id" gorm:"size:128;not null;index"`
	LeaseUntil time.Time `json:"lease_until" gorm:"not null;index"`
	UpdatedAt  time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (SyncClusterReconcileLease) TableName() string {
	return "sync_cluster_reconcile_leases"
}

func newReconcileOwnerID() string {
	host, err := os.Hostname()
	host = strings.TrimSpace(host)
	if err != nil || host == "" {
		host = "stx"
	}
	if len(host) > 48 {
		host = host[:48]
	}
	return host + "-" + uuid.NewString()
}

func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "constraint failed: primary key")
}

func (r *Repository) AcquireClusterReconcileLease(ctx context.Context, clusterID uint, ownerID string, ttl time.Duration, now time.Time) (bool, error) {
	if r == nil || r.db == nil || clusterID == 0 || strings.TrimSpace(ownerID) == "" {
		return true, nil
	}
	if ttl <= 0 {
		ttl = defaultReconcileLeaseTTL
	}
	nowUTC := now.UTC()
	untilUTC := nowUTC.Add(ttl)

	result := r.db.WithContext(ctx).Model(&SyncClusterReconcileLease{}).
		Where("cluster_id = ? AND (owner_id = ? OR lease_until < ?)", clusterID, ownerID, nowUTC).
		Updates(map[string]any{
			"owner_id":    ownerID,
			"lease_until": untilUTC,
			"updated_at":  nowUTC,
		})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		return true, nil
	}

	row := &SyncClusterReconcileLease{
		ClusterID:  clusterID,
		OwnerID:    ownerID,
		LeaseUntil: untilUTC,
		UpdatedAt:  nowUTC,
	}
	insertResult := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(row)
	if insertResult.Error != nil {
		if isDuplicateKeyError(insertResult.Error) {
			return false, nil
		}
		return false, insertResult.Error
	}
	return insertResult.RowsAffected > 0, nil
}

func (s *Service) reconcileOwner() string {
	if s == nil {
		return ""
	}
	s.reconcileOwnerOnce.Do(func() {
		if strings.TrimSpace(s.reconcileOwnerID) == "" {
			s.reconcileOwnerID = newReconcileOwnerID()
		}
	})
	return s.reconcileOwnerID
}

func (s *Service) reconcileLeaseClock() time.Time {
	if s != nil && s.reconcileLeaseNow != nil {
		return s.reconcileLeaseNow()
	}
	return time.Now()
}

func (s *Service) effectiveReconcileLeaseTTL() time.Duration {
	if s != nil && s.reconcileLeaseTTL > 0 {
		return s.reconcileLeaseTTL
	}
	return defaultReconcileLeaseTTL
}

func (s *Service) tryAcquireClusterReconcileLease(ctx context.Context, clusterID uint) bool {
	if s == nil || s.repo == nil || clusterID == 0 {
		return true
	}
	acquired, err := s.repo.AcquireClusterReconcileLease(ctx, clusterID, s.reconcileOwner(), s.effectiveReconcileLeaseTTL(), s.reconcileLeaseClock())
	if err != nil {
		logger.WarnF(ctx, "[Sync] acquire cluster reconcile lease failed: cluster=%d owner=%s err=%v", clusterID, s.reconcileOwner(), err)
		return false
	}
	return acquired
}
