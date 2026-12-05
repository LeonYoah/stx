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
package retention

import (
	"context"
	"errors"
	"fmt"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	sweepInterval          = time.Hour
	sweepInitialDelay      = 5 * time.Minute
	sweepDomainLimit       = 5000
	confirmationKeepWindow = 24 * time.Hour
)

type Service struct {
	db                    *gorm.DB
	now                   func() time.Time
	unresolvedLocalAlerts func(context.Context, []monitor.ProcessEvent) (map[uint]struct{}, error)
}

func (s *Service) SetLocalAlertGuard(guard func(context.Context, []monitor.ProcessEvent) (map[uint]struct{}, error)) {
	s.unresolvedLocalAlerts = guard
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db, now: timex.Now}
}

func (s *Service) loadSettings(ctx context.Context) (map[string]*Setting, error) {
	if s == nil || s.db == nil {
		return nil, ErrRepositoryUnavailable
	}
	var rows []*Setting
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	byDomain := make(map[string]*Setting, len(rows))
	for _, row := range rows {
		byDomain[row.Domain] = row
	}
	return byDomain, nil
}

func (s *Service) GetSettings(ctx context.Context) (*SettingsInfo, error) {
	byDomain, err := s.loadSettings(ctx)
	if err != nil {
		return nil, err
	}
	return buildInfo(byDomain), nil
}

func buildInfo(byDomain map[string]*Setting) *SettingsInfo {
	info := &SettingsInfo{
		DefaultDays: DefaultRetentionDays,
		Domains:     make([]*DomainInfo, 0, len(Domains)),
	}
	if row := byDomain[DomainDefault]; row != nil {
		info.DefaultDays = row.Days
	}
	for _, key := range Domains {
		item := &DomainInfo{Key: key, Mode: ModeInherit}
		if row := byDomain[key]; row != nil {
			item.Mode = row.Mode
			item.Days = row.Days
			item.LastRunAt = row.LastRunAt
			item.LastDeleted = row.LastDeleted
		}
		item.EffectiveDays = effectiveDays(item.Mode, item.Days, info.DefaultDays)
		info.Domains = append(info.Domains, item)
	}
	return info
}

func effectiveDays(mode Mode, days, defaultDays int) int {
	switch mode {
	case ModeCustom:
		return days
	case ModeNever:
		return 0
	default:
		return defaultDays
	}
}

func isKnownDomain(key string) bool {
	for _, domain := range Domains {
		if domain == key {
			return true
		}
	}
	return false
}

func validateUpdate(req *UpdateRequest) error {
	if req == nil || (req.DefaultDays == nil && len(req.Domains) == 0) {
		return fmt.Errorf("%w: default_days or domains is required", ErrInvalidRequest)
	}
	if req.DefaultDays != nil && (*req.DefaultDays < 0 || *req.DefaultDays > MaxRetentionDays) {
		return fmt.Errorf("%w: default_days must be between 0 and %d", ErrInvalidRequest, MaxRetentionDays)
	}
	seen := map[string]struct{}{}
	for _, item := range req.Domains {
		if !isKnownDomain(item.Key) {
			return fmt.Errorf("%w: unknown domain %q", ErrInvalidRequest, item.Key)
		}
		if _, dup := seen[item.Key]; dup {
			return fmt.Errorf("%w: duplicate domain %q", ErrInvalidRequest, item.Key)
		}
		seen[item.Key] = struct{}{}
		switch item.Mode {
		case ModeInherit, ModeNever:
		case ModeCustom:
			if item.Days < 1 || item.Days > MaxRetentionDays {
				return fmt.Errorf("%w: days of %s must be between 1 and %d", ErrInvalidRequest, item.Key, MaxRetentionDays)
			}
		default:
			return fmt.Errorf("%w: mode of %s must be inherit, custom or never", ErrInvalidRequest, item.Key)
		}
	}
	return nil
}

func (s *Service) SaveSettings(ctx context.Context, req *UpdateRequest) (*SettingsInfo, *SettingsInfo, error) {
	if err := validateUpdate(req); err != nil {
		return nil, nil, err
	}
	before, err := s.GetSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if req.DefaultDays != nil {
			if err := upsertSetting(tx, &Setting{Domain: DomainDefault, Mode: ModeCustom, Days: *req.DefaultDays}); err != nil {
				return err
			}
		}
		for _, item := range req.Domains {
			days := item.Days
			if item.Mode != ModeCustom {
				days = 0
			}
			if err := upsertSetting(tx, &Setting{Domain: item.Key, Mode: item.Mode, Days: days}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	after, err := s.GetSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	return before, after, nil
}

func upsertSetting(tx *gorm.DB, row *Setting) error {
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "domain"}},
		DoUpdates: clause.AssignmentColumns([]string{"mode", "days", "updated_at"}),
	}).Create(row).Error
}

func (s *Service) Sweep(ctx context.Context) {
	if s == nil || s.db == nil {
		return
	}
	now := s.now()
	if deleted, err := purgeExpiredConfirmations(ctx, s.db, now.Add(-confirmationKeepWindow)); err != nil {
		logger.WarnF(ctx, "[DataRetention] 清理过期确认记录失败: %v", err)
	} else if deleted > 0 {
		logger.InfoF(ctx, "[DataRetention] 已清理过期确认记录: deleted=%d", deleted)
	}
	info, err := s.GetSettings(ctx)
	if err != nil {
		logger.WarnF(ctx, "[DataRetention] 读取保留设置失败: %v", err)
		return
	}
	for _, item := range info.Domains {
		if item.EffectiveDays <= 0 {
			continue
		}
		purge := purgers[item.Key]
		if item.Key == DomainProcessEvents {
			purge = s.purgeProcessEvents
		}
		if purge == nil {
			continue
		}
		cutoff := now.Add(-time.Duration(item.EffectiveDays) * 24 * time.Hour)
		deleted, purgeErr := purge(ctx, s.db, cutoff, sweepDomainLimit)
		if purgeErr != nil {
			logger.WarnF(ctx, "[DataRetention] 清理失败: domain=%s deleted=%d err=%v", item.Key, deleted, purgeErr)
		}
		if deleted > 0 {
			logger.InfoF(ctx, "[DataRetention] 清理完成: domain=%s deleted=%d", item.Key, deleted)
		}
		if err := s.recordRun(ctx, item.Key, now, deleted); err != nil {
			logger.WarnF(ctx, "[DataRetention] 记录清理结果失败: domain=%s err=%v", item.Key, err)
		}
	}
}

func (s *Service) recordRun(ctx context.Context, domain string, at time.Time, deleted int64) error {
	result := s.db.WithContext(ctx).Model(&Setting{}).Where("domain = ?", domain).
		Updates(map[string]any{"last_run_at": at, "last_deleted": deleted})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	row := &Setting{Domain: domain, Mode: ModeInherit, LastRunAt: &at, LastDeleted: deleted}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil && !errors.Is(err, gorm.ErrDuplicatedKey) {
		return err
	}
	return nil
}

func (s *Service) StartRuntime(ctx context.Context) {
	if s == nil || s.db == nil {
		return
	}
	go func() {
		timer := time.NewTimer(sweepInitialDelay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.Sweep(ctx)
		ticker := time.NewTicker(sweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.Sweep(ctx)
			}
		}
	}()
}

func (s *Service) DefaultDays(ctx context.Context) (int, error) {
	byDomain, err := s.loadSettings(ctx)
	if err != nil {
		return 0, err
	}
	if row := byDomain[DomainDefault]; row != nil {
		return row.Days, nil
	}
	return DefaultRetentionDays, nil
}
