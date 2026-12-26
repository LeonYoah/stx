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

package monitoring

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ClusterRuleConfig struct {
	ID                  uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	RuleKey             string    `json:"rule_key" gorm:"size:120;not null;uniqueIndex"`
	Enabled             *bool     `json:"enabled"`
	Threshold           *float64  `json:"threshold"`
	ForSeconds          *int      `json:"for_seconds"`
	Severity            *string   `json:"severity" gorm:"size:20"`
	NotifyMode          string    `json:"notify_mode" gorm:"size:20"`
	ChannelIDsJSON      string    `json:"channel_ids_json" gorm:"type:text"`
	ReceiverUserIDsJSON string    `json:"receiver_user_ids_json" gorm:"type:text"`
	CreatedAt           time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt           time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (ClusterRuleConfig) TableName() string {
	return "monitoring_cluster_rule_configs"
}

type ClusterRuleEnvironmentOverride struct {
	ID                  uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	RuleKey             string    `json:"rule_key" gorm:"size:120;not null;uniqueIndex:ux_monitoring_rule_env_override"`
	Environment         string    `json:"environment" gorm:"size:16;not null;uniqueIndex:ux_monitoring_rule_env_override"`
	Enabled             *bool     `json:"enabled"`
	Threshold           *float64  `json:"threshold"`
	ForSeconds          *int      `json:"for_seconds"`
	Severity            *string   `json:"severity" gorm:"size:20"`
	NotifyMode          string    `json:"notify_mode" gorm:"size:20"`
	ChannelIDsJSON      string    `json:"channel_ids_json" gorm:"type:text"`
	ReceiverUserIDsJSON string    `json:"receiver_user_ids_json" gorm:"type:text"`
	CreatedAt           time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt           time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (ClusterRuleEnvironmentOverride) TableName() string {
	return "monitoring_cluster_rule_env_overrides"
}

type ClusterRuleOverride struct {
	ID                  uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	RuleKey             string    `json:"rule_key" gorm:"size:120;not null;uniqueIndex:ux_monitoring_cluster_rule_override"`
	ClusterID           uint      `json:"cluster_id" gorm:"not null;uniqueIndex:ux_monitoring_cluster_rule_override"`
	Enabled             *bool     `json:"enabled"`
	Threshold           *float64  `json:"threshold"`
	ForSeconds          *int      `json:"for_seconds"`
	Severity            *string   `json:"severity" gorm:"size:20"`
	NotifyMode          string    `json:"notify_mode" gorm:"size:20"`
	ChannelIDsJSON      string    `json:"channel_ids_json" gorm:"type:text"`
	ReceiverUserIDsJSON string    `json:"receiver_user_ids_json" gorm:"type:text"`
	CreatedAt           time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt           time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (ClusterRuleOverride) TableName() string {
	return "monitoring_cluster_rule_overrides"
}

type AlertNotificationDefaults struct {
	ID                  uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelIDsJSON      string    `json:"channel_ids_json" gorm:"type:text"`
	ReceiverUserIDsJSON string    `json:"receiver_user_ids_json" gorm:"type:text"`
	CooldownMinutes     int       `json:"cooldown_minutes"`
	SendRecovery        bool      `json:"send_recovery"`
	UpdatedAt           time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (AlertNotificationDefaults) TableName() string {
	return "monitoring_alert_notification_defaults"
}

type clusterRuleFields struct {
	Enabled             *bool
	Threshold           *float64
	ForSeconds          *int
	Severity            *string
	NotifyMode          string
	ChannelIDsJSON      string
	ReceiverUserIDsJSON string
}

func (c *ClusterRuleConfig) fields() *clusterRuleFields {
	if c == nil {
		return nil
	}
	return &clusterRuleFields{
		Enabled:             c.Enabled,
		Threshold:           c.Threshold,
		ForSeconds:          c.ForSeconds,
		Severity:            c.Severity,
		NotifyMode:          strings.TrimSpace(c.NotifyMode),
		ChannelIDsJSON:      c.ChannelIDsJSON,
		ReceiverUserIDsJSON: c.ReceiverUserIDsJSON,
	}
}

func (o *ClusterRuleEnvironmentOverride) fields() *clusterRuleFields {
	if o == nil {
		return nil
	}
	return &clusterRuleFields{
		Enabled:             o.Enabled,
		Threshold:           o.Threshold,
		ForSeconds:          o.ForSeconds,
		Severity:            o.Severity,
		NotifyMode:          strings.TrimSpace(o.NotifyMode),
		ChannelIDsJSON:      o.ChannelIDsJSON,
		ReceiverUserIDsJSON: o.ReceiverUserIDsJSON,
	}
}

func (o *ClusterRuleOverride) fields() *clusterRuleFields {
	if o == nil {
		return nil
	}
	return &clusterRuleFields{
		Enabled:             o.Enabled,
		Threshold:           o.Threshold,
		ForSeconds:          o.ForSeconds,
		Severity:            o.Severity,
		NotifyMode:          strings.TrimSpace(o.NotifyMode),
		ChannelIDsJSON:      o.ChannelIDsJSON,
		ReceiverUserIDsJSON: o.ReceiverUserIDsJSON,
	}
}

type resolvedRuleConfig struct {
	RuleKey         string
	ClusterID       uint
	Definition      *ClusterRuleDefinition
	Enabled         bool
	Threshold       *float64
	ForSeconds      int
	Severity        AlertSeverity
	NotifyMode      string
	ChannelIDs      []uint
	ReceiverUserIDs []uint64
	CooldownMinutes int
	SendRecovery    bool
}

var clusterRuleCacheTTL = 3 * time.Second

type clusterRuleCacheEntry struct {
	cfg       *resolvedRuleConfig
	expiresAt time.Time
}

type clusterRuleLayers struct {
	globals      map[string]*clusterRuleFields
	envOverrides map[string]map[string]*clusterRuleFields
	overrides    map[string]map[uint]*clusterRuleFields
	clusterEnvs  map[uint]string
	defaults     *AlertNotificationDefaults
}

func (l *clusterRuleLayers) global(key string) *clusterRuleFields {
	if l == nil {
		return nil
	}
	return l.globals[key]
}

func (l *clusterRuleLayers) envOverride(key, env string) *clusterRuleFields {
	if l == nil {
		return nil
	}
	normalized := normalizeClusterEnvironment(env)
	if normalized == "" {
		return nil
	}
	if byEnv, ok := l.envOverrides[key]; ok {
		return byEnv[normalized]
	}
	return nil
}

func (l *clusterRuleLayers) overrideEnvs(key string) []string {
	if l == nil {
		return nil
	}
	byEnv, ok := l.envOverrides[key]
	if !ok || len(byEnv) == 0 {
		return nil
	}
	envs := make([]string, 0, len(byEnv))
	for _, env := range monitoringEnvOrder {
		if byEnv[env] != nil {
			envs = append(envs, env)
		}
	}
	return envs
}

func (l *clusterRuleLayers) clusterEnv(clusterID uint) string {
	if l == nil || clusterID == 0 {
		return ""
	}
	return l.clusterEnvs[clusterID]
}

func (l *clusterRuleLayers) override(key string, clusterID uint) *clusterRuleFields {
	if l == nil || clusterID == 0 {
		return nil
	}
	if byCluster, ok := l.overrides[key]; ok {
		return byCluster[clusterID]
	}
	return nil
}

func (l *clusterRuleLayers) overrideClusterIDs(key string) []uint {
	if l == nil {
		return nil
	}
	byCluster, ok := l.overrides[key]
	if !ok || len(byCluster) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(byCluster))
	for clusterID := range byCluster {
		ids = append(ids, clusterID)
	}
	sortUintSlice(ids)
	return ids
}

func (l *clusterRuleLayers) effectiveExceptionClusterIDs(key string) []uint {
	if l == nil {
		return nil
	}
	seen := map[uint]struct{}{}
	for _, clusterID := range l.overrideClusterIDs(key) {
		seen[clusterID] = struct{}{}
	}
	if byEnv, ok := l.envOverrides[key]; ok && len(byEnv) > 0 {
		for clusterID, env := range l.clusterEnvs {
			if env != "" && byEnv[env] != nil {
				seen[clusterID] = struct{}{}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(seen))
	for clusterID := range seen {
		ids = append(ids, clusterID)
	}
	sortUintSlice(ids)
	return ids
}

func sortUintSlice(values []uint) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func (r *Repository) GetClusterRuleConfig(ctx context.Context, ruleKey string) (*ClusterRuleConfig, error) {
	var row ClusterRuleConfig
	err := r.db.WithContext(ctx).Where("rule_key = ?", strings.TrimSpace(ruleKey)).Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Repository) ListClusterRuleConfigs(ctx context.Context) ([]*ClusterRuleConfig, error) {
	var rows []*ClusterRuleConfig
	if err := r.db.WithContext(ctx).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Repository) UpsertClusterRuleConfig(ctx context.Context, row *ClusterRuleConfig) error {
	if row == nil {
		return fmt.Errorf("cluster rule config is required")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "rule_key"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "threshold", "for_seconds", "severity",
			"notify_mode", "channel_ids_json", "receiver_user_ids_json", "updated_at",
		}),
	}).Create(row).Error
}

func (r *Repository) DeleteClusterRuleConfig(ctx context.Context, ruleKey string) error {
	return r.db.WithContext(ctx).Where("rule_key = ?", strings.TrimSpace(ruleKey)).Delete(&ClusterRuleConfig{}).Error
}

func (r *Repository) GetClusterRuleEnvironmentOverride(ctx context.Context, ruleKey, environment string) (*ClusterRuleEnvironmentOverride, error) {
	var row ClusterRuleEnvironmentOverride
	err := r.db.WithContext(ctx).
		Where("rule_key = ? AND environment = ?", strings.TrimSpace(ruleKey), normalizeClusterEnvironment(environment)).
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Repository) ListClusterRuleEnvironmentOverrides(ctx context.Context, ruleKey string) ([]*ClusterRuleEnvironmentOverride, error) {
	var rows []*ClusterRuleEnvironmentOverride
	if err := r.db.WithContext(ctx).
		Where("rule_key = ?", strings.TrimSpace(ruleKey)).
		Order("environment ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Repository) ListAllClusterRuleEnvironmentOverrides(ctx context.Context) ([]*ClusterRuleEnvironmentOverride, error) {
	var rows []*ClusterRuleEnvironmentOverride
	if err := r.db.WithContext(ctx).Order("rule_key ASC, environment ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Repository) UpsertClusterRuleEnvironmentOverride(ctx context.Context, row *ClusterRuleEnvironmentOverride) error {
	if row == nil {
		return fmt.Errorf("cluster rule environment override is required")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "rule_key"}, {Name: "environment"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "threshold", "for_seconds", "severity",
			"notify_mode", "channel_ids_json", "receiver_user_ids_json", "updated_at",
		}),
	}).Create(row).Error
}

func (r *Repository) DeleteClusterRuleEnvironmentOverride(ctx context.Context, ruleKey, environment string) error {
	return r.db.WithContext(ctx).
		Where("rule_key = ? AND environment = ?", strings.TrimSpace(ruleKey), normalizeClusterEnvironment(environment)).
		Delete(&ClusterRuleEnvironmentOverride{}).Error
}

func (r *Repository) GetClusterRuleOverride(ctx context.Context, ruleKey string, clusterID uint) (*ClusterRuleOverride, error) {
	var row ClusterRuleOverride
	err := r.db.WithContext(ctx).
		Where("rule_key = ? AND cluster_id = ?", strings.TrimSpace(ruleKey), clusterID).
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Repository) ListClusterRuleOverrides(ctx context.Context, ruleKey string) ([]*ClusterRuleOverride, error) {
	var rows []*ClusterRuleOverride
	if err := r.db.WithContext(ctx).
		Where("rule_key = ?", strings.TrimSpace(ruleKey)).
		Order("cluster_id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Repository) ListAllClusterRuleOverrides(ctx context.Context) ([]*ClusterRuleOverride, error) {
	var rows []*ClusterRuleOverride
	if err := r.db.WithContext(ctx).Order("rule_key ASC, cluster_id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *Repository) UpsertClusterRuleOverride(ctx context.Context, row *ClusterRuleOverride) error {
	if row == nil {
		return fmt.Errorf("cluster rule override is required")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "rule_key"}, {Name: "cluster_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "threshold", "for_seconds", "severity",
			"notify_mode", "channel_ids_json", "receiver_user_ids_json", "updated_at",
		}),
	}).Create(row).Error
}

func (r *Repository) DeleteClusterRuleOverride(ctx context.Context, ruleKey string, clusterID uint) error {
	return r.db.WithContext(ctx).
		Where("rule_key = ? AND cluster_id = ?", strings.TrimSpace(ruleKey), clusterID).
		Delete(&ClusterRuleOverride{}).Error
}

func (r *Repository) GetAlertNotificationDefaults(ctx context.Context) (*AlertNotificationDefaults, error) {
	var row AlertNotificationDefaults
	err := r.db.WithContext(ctx).Order("id ASC").Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *Repository) SaveAlertNotificationDefaults(ctx context.Context, row *AlertNotificationDefaults) error {
	if row == nil {
		return fmt.Errorf("alert notification defaults are required")
	}
	if row.ID == 0 {
		existing, err := r.GetAlertNotificationDefaults(ctx)
		if err != nil {
			return err
		}
		if existing != nil {
			row.ID = existing.ID
		}
	}
	return r.db.WithContext(ctx).Save(row).Error
}

func (s *Service) loadClusterRuleLayers(ctx context.Context) (*clusterRuleLayers, error) {
	layers := &clusterRuleLayers{
		globals:      map[string]*clusterRuleFields{},
		envOverrides: map[string]map[string]*clusterRuleFields{},
		overrides:    map[string]map[uint]*clusterRuleFields{},
		clusterEnvs:  s.listClusterEnvironments(ctx),
	}
	configs, err := s.repo.ListClusterRuleConfigs(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range configs {
		if row == nil {
			continue
		}
		layers.globals[strings.TrimSpace(row.RuleKey)] = row.fields()
	}
	envOverrides, err := s.repo.ListAllClusterRuleEnvironmentOverrides(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range envOverrides {
		if row == nil {
			continue
		}
		env := normalizeClusterEnvironment(row.Environment)
		if env == "" {
			continue
		}
		key := strings.TrimSpace(row.RuleKey)
		if _, ok := layers.envOverrides[key]; !ok {
			layers.envOverrides[key] = map[string]*clusterRuleFields{}
		}
		layers.envOverrides[key][env] = row.fields()
	}
	overrides, err := s.repo.ListAllClusterRuleOverrides(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range overrides {
		if row == nil {
			continue
		}
		key := strings.TrimSpace(row.RuleKey)
		if _, ok := layers.overrides[key]; !ok {
			layers.overrides[key] = map[uint]*clusterRuleFields{}
		}
		layers.overrides[key][row.ClusterID] = row.fields()
	}
	defaults, err := s.repo.GetAlertNotificationDefaults(ctx)
	if err != nil {
		return nil, err
	}
	layers.defaults = defaults
	return layers, nil
}

func resolveClusterRuleFromLayers(def *ClusterRuleDefinition, layers *clusterRuleLayers, clusterID uint) *resolvedRuleConfig {
	return resolveClusterRuleFromLayersForEnv(def, layers, clusterID, "")
}

func resolveClusterRuleFromLayersForEnv(def *ClusterRuleDefinition, layers *clusterRuleLayers, clusterID uint, env string) *resolvedRuleConfig {
	if def == nil {
		return nil
	}
	resolvedEnv := normalizeClusterEnvironment(env)
	if resolvedEnv == "" && clusterID > 0 {
		resolvedEnv = layers.clusterEnv(clusterID)
	}
	cfg := &resolvedRuleConfig{
		RuleKey:    def.Key,
		ClusterID:  clusterID,
		Definition: def,
		Enabled:    def.DefaultEnabled,
		ForSeconds: int(def.DefaultFor / time.Second),
		Severity:   def.Severity,
	}
	if def.Threshold != nil && def.Threshold.Unit != clusterRuleThresholdUnitWorkers {
		threshold := def.Threshold.Default
		cfg.Threshold = &threshold
	}
	apply := func(fields *clusterRuleFields) {
		if fields == nil {
			return
		}
		if fields.Enabled != nil {
			cfg.Enabled = *fields.Enabled
		}
		if fields.Threshold != nil {
			threshold := *fields.Threshold
			cfg.Threshold = &threshold
		}
		if fields.ForSeconds != nil {
			cfg.ForSeconds = *fields.ForSeconds
		}
		if fields.Severity != nil && strings.TrimSpace(*fields.Severity) != "" {
			cfg.Severity = normalizeAlertPolicySeverity(AlertSeverity(strings.TrimSpace(*fields.Severity)))
		}
	}
	apply(layers.global(def.Key))
	apply(layers.envOverride(def.Key, resolvedEnv))
	apply(layers.override(def.Key, clusterID))

	notifySource := layers.global(def.Key)
	if envOverride := layers.envOverride(def.Key, resolvedEnv); envOverride != nil && envOverride.NotifyMode != "" {
		notifySource = envOverride
	}
	if override := layers.override(def.Key, clusterID); override != nil && override.NotifyMode != "" {
		notifySource = override
	}
	cfg.NotifyMode = strings.TrimSpace(notifySourceMode(notifySource))
	switch cfg.NotifyMode {
	case clusterRuleNotifyModeCustom:
		cfg.ChannelIDs = unmarshalAlertPolicyChannelIDs(notifySource.ChannelIDsJSON)
		cfg.ReceiverUserIDs = unmarshalAlertPolicyReceiverUserIDs(notifySource.ReceiverUserIDsJSON)
	case clusterRuleNotifyModeNone:
	default:
		cfg.NotifyMode = clusterRuleNotifyModeDefault
	}
	resolveRuleNotification(cfg, layers.defaults)
	return cfg
}

func notifySourceMode(fields *clusterRuleFields) string {
	if fields == nil {
		return ""
	}
	return fields.NotifyMode
}

func resolveRuleNotification(cfg *resolvedRuleConfig, defaults *AlertNotificationDefaults) {
	if cfg == nil {
		return
	}
	switch cfg.NotifyMode {
	case clusterRuleNotifyModeCustom:

	case clusterRuleNotifyModeNone:
		cfg.ChannelIDs = nil
		cfg.ReceiverUserIDs = nil
	default:
		if defaults != nil {
			cfg.ChannelIDs = unmarshalAlertPolicyChannelIDs(defaults.ChannelIDsJSON)
			cfg.ReceiverUserIDs = unmarshalAlertPolicyReceiverUserIDs(defaults.ReceiverUserIDsJSON)
		} else {
			cfg.ChannelIDs = nil
			cfg.ReceiverUserIDs = nil
		}
	}
	if defaults != nil {
		cfg.CooldownMinutes = defaults.CooldownMinutes
		cfg.SendRecovery = defaults.SendRecovery
	} else {
		cfg.CooldownMinutes = 0
		cfg.SendRecovery = true
	}
}

func resolveRuleSeverity(cfg *resolvedRuleConfig) AlertSeverity {
	if cfg == nil {
		return AlertSeverityWarning
	}
	return normalizeAlertPolicySeverity(cfg.Severity)
}

func (c *resolvedRuleConfig) deliversExternally() bool {
	if c == nil || !c.Enabled {
		return false
	}
	return resolveRuleSeverity(c) == AlertSeverityCritical && len(c.ChannelIDs) > 0
}

func (c *resolvedRuleConfig) deliveryPolicy() *AlertPolicy {
	if c == nil {
		return nil
	}
	channelIDsJSON, _ := marshalAlertPolicyChannelIDs(c.ChannelIDs)
	receiverUserIDsJSON, _ := marshalAlertPolicyReceiverUserIDs(c.ReceiverUserIDs)
	name := c.RuleKey
	if c.Definition != nil && strings.TrimSpace(c.Definition.Name) != "" {
		name = strings.TrimSpace(c.Definition.Name)
	}
	return &AlertPolicy{
		Name:                       name,
		PolicyType:                 AlertPolicyBuilderKindPlatformHealth,
		TemplateKey:                c.RuleKey,
		LegacyRuleKey:              c.RuleKey,
		ClusterID:                  clusterRuleScopeClusterID(c.ClusterID),
		Severity:                   resolveRuleSeverity(c),
		Enabled:                    c.Enabled,
		CooldownMinutes:            c.CooldownMinutes,
		SendRecovery:               c.SendRecovery,
		NotificationChannelIDsJSON: channelIDsJSON,
		ReceiverUserIDsJSON:        receiverUserIDsJSON,
	}
}

func (c *resolvedRuleConfig) deliveryPolicies() []*AlertPolicy {
	if !c.deliversExternally() {
		return nil
	}
	return []*AlertPolicy{c.deliveryPolicy()}
}

func clusterRuleScopeClusterID(clusterID uint) string {
	if clusterID == 0 {
		return "all"
	}
	return strconv.FormatUint(uint64(clusterID), 10)
}

func (s *Service) ResolveClusterRule(ctx context.Context, ruleKey string, clusterID uint) (*resolvedRuleConfig, error) {
	def := lookupClusterRuleDefinition(ruleKey)
	if def == nil || s == nil || s.repo == nil {
		return nil, nil
	}
	cacheKey := def.Key + "|" + strconv.FormatUint(uint64(clusterID), 10)
	if cached := s.readClusterRuleCache(cacheKey); cached != nil {
		return cached, nil
	}
	layers := s.readClusterRuleLayersCache()
	if layers == nil {
		loaded, err := s.loadClusterRuleLayers(ctx)
		if err != nil {
			return nil, err
		}
		layers = loaded
		s.storeClusterRuleLayersCache(layers)
	}
	cfg := resolveClusterRuleFromLayers(def, layers, clusterID)
	s.storeClusterRuleCache(cacheKey, cfg)
	return cfg, nil
}

func (s *Service) readClusterRuleLayersCache() *clusterRuleLayers {
	if clusterRuleCacheTTL <= 0 {
		return nil
	}
	s.clusterRuleCacheMu.Lock()
	defer s.clusterRuleCacheMu.Unlock()
	if s.clusterRuleLayersCache == nil {
		return nil
	}
	if !timeNowUTC().Before(s.clusterRuleLayersExpiresAt) {
		s.clusterRuleLayersCache = nil
		return nil
	}
	return s.clusterRuleLayersCache
}

func (s *Service) storeClusterRuleLayersCache(layers *clusterRuleLayers) {
	if clusterRuleCacheTTL <= 0 || layers == nil {
		return
	}
	s.clusterRuleCacheMu.Lock()
	defer s.clusterRuleCacheMu.Unlock()
	s.clusterRuleLayersCache = layers
	s.clusterRuleLayersExpiresAt = timeNowUTC().Add(clusterRuleCacheTTL)
}

func (s *Service) readClusterRuleCache(cacheKey string) *resolvedRuleConfig {
	if clusterRuleCacheTTL <= 0 {
		return nil
	}
	s.clusterRuleCacheMu.Lock()
	defer s.clusterRuleCacheMu.Unlock()
	entry, ok := s.clusterRuleCache[cacheKey]
	if !ok || entry == nil {
		return nil
	}
	if !timeNowUTC().Before(entry.expiresAt) {
		delete(s.clusterRuleCache, cacheKey)
		return nil
	}
	return entry.cfg
}

func (s *Service) storeClusterRuleCache(cacheKey string, cfg *resolvedRuleConfig) {
	if clusterRuleCacheTTL <= 0 || cfg == nil {
		return
	}
	s.clusterRuleCacheMu.Lock()
	defer s.clusterRuleCacheMu.Unlock()
	if s.clusterRuleCache == nil {
		s.clusterRuleCache = map[string]*clusterRuleCacheEntry{}
	}
	s.clusterRuleCache[cacheKey] = &clusterRuleCacheEntry{
		cfg:       cfg,
		expiresAt: timeNowUTC().Add(clusterRuleCacheTTL),
	}
}

func (s *Service) invalidateClusterRuleResolution() {
	if s == nil {
		return
	}
	s.clusterRuleCacheMu.Lock()
	s.clusterRuleCache = map[string]*clusterRuleCacheEntry{}
	s.clusterRuleLayersCache = nil
	s.clusterRuleLayersExpiresAt = time.Time{}
	s.clusterRuleCacheMu.Unlock()
	if evaluator := s.metricEvaluator.Load(); evaluator != nil {
		evaluator.RequestReload()
	}
}

func (s *Service) ensureClusterRuleCache() {
	s.clusterRuleCacheMu.Lock()
	defer s.clusterRuleCacheMu.Unlock()
	if s.clusterRuleCache == nil {
		s.clusterRuleCache = map[string]*clusterRuleCacheEntry{}
	}
}

func (s *Service) SaveClusterRuleConfig(ctx context.Context, ruleKey string, fields *clusterRuleFields) (*ClusterRuleConfig, error) {
	if err := s.validateClusterRuleSave(ctx, ruleKey, 0, fields); err != nil {
		return nil, err
	}
	row := &ClusterRuleConfig{RuleKey: strings.TrimSpace(ruleKey)}
	applyClusterRuleFieldsToConfig(row, fields)
	if err := s.repo.UpsertClusterRuleConfig(ctx, row); err != nil {
		return nil, err
	}
	s.invalidateClusterRuleResolution()
	return s.repo.GetClusterRuleConfig(ctx, row.RuleKey)
}

func (s *Service) DeleteClusterRuleConfig(ctx context.Context, ruleKey string) error {
	if lookupClusterRuleDefinition(ruleKey) == nil {
		return ErrClusterRuleNotFound
	}
	if err := s.repo.DeleteClusterRuleConfig(ctx, ruleKey); err != nil {
		return err
	}
	s.invalidateClusterRuleResolution()
	return nil
}

func (s *Service) SaveClusterRuleEnvironmentOverride(ctx context.Context, ruleKey, rawEnv string, fields *clusterRuleFields) (*ClusterRuleEnvironmentOverride, error) {
	env, err := parseRuleOverrideEnvironment(rawEnv)
	if err != nil {
		return nil, err
	}
	if isPlatformRuleKey(ruleKey) {
		return nil, fmt.Errorf("%w: platform rules do not support environment-level overrides", ErrClusterRuleUnsupportedField)
	}
	if err := s.validateClusterRuleSaveForEnv(ctx, ruleKey, env, 0, fields); err != nil {
		return nil, err
	}
	row := &ClusterRuleEnvironmentOverride{RuleKey: strings.TrimSpace(ruleKey), Environment: env}
	applyClusterRuleFieldsToEnvOverride(row, fields)
	if err := s.repo.UpsertClusterRuleEnvironmentOverride(ctx, row); err != nil {
		return nil, err
	}
	s.invalidateClusterRuleResolution()
	return s.repo.GetClusterRuleEnvironmentOverride(ctx, row.RuleKey, row.Environment)
}

func (s *Service) DeleteClusterRuleEnvironmentOverride(ctx context.Context, ruleKey, rawEnv string) error {
	env, err := parseRuleOverrideEnvironment(rawEnv)
	if err != nil {
		return err
	}
	if lookupClusterRuleDefinition(ruleKey) == nil {
		return ErrClusterRuleNotFound
	}
	if err := s.repo.DeleteClusterRuleEnvironmentOverride(ctx, ruleKey, env); err != nil {
		return err
	}
	s.invalidateClusterRuleResolution()
	return nil
}

func (s *Service) SaveClusterRuleOverride(ctx context.Context, ruleKey string, clusterID uint, fields *clusterRuleFields) (*ClusterRuleOverride, error) {
	if clusterID == 0 {
		return nil, fmt.Errorf("cluster id is required")
	}
	if isPlatformRuleKey(ruleKey) {
		return nil, fmt.Errorf("%w: platform rules do not support cluster-level overrides", ErrClusterRuleUnsupportedField)
	}
	if _, err := s.resolveClusterEnvironmentStrict(ctx, clusterID); err != nil {
		return nil, err
	}
	if err := s.validateClusterRuleSave(ctx, ruleKey, clusterID, fields); err != nil {
		return nil, err
	}
	row := &ClusterRuleOverride{RuleKey: strings.TrimSpace(ruleKey), ClusterID: clusterID}
	applyClusterRuleFieldsToOverride(row, fields)
	if err := s.repo.UpsertClusterRuleOverride(ctx, row); err != nil {
		return nil, err
	}
	s.invalidateClusterRuleResolution()
	return s.repo.GetClusterRuleOverride(ctx, row.RuleKey, row.ClusterID)
}

func (s *Service) DeleteClusterRuleOverride(ctx context.Context, ruleKey string, clusterID uint) error {
	if lookupClusterRuleDefinition(ruleKey) == nil {
		return ErrClusterRuleNotFound
	}
	if err := s.repo.DeleteClusterRuleOverride(ctx, ruleKey, clusterID); err != nil {
		return err
	}
	s.invalidateClusterRuleResolution()
	return nil
}

func (s *Service) SaveAlertNotificationDefaults(ctx context.Context, channelIDs []uint, receiverUserIDs []uint64, cooldownMinutes int, sendRecovery bool) (*AlertNotificationDefaults, error) {
	if s == nil || s.repo == nil {
		return nil, fmt.Errorf("monitoring repository is not configured")
	}
	if _, err := validateAlertChannelSelection(ctx, s.repo, channelIDs, len(receiverUserIDs) > 0,
		ErrAlertPolicyNotificationChannelNotFound, ErrAlertPolicySyncJobChannelDisabled, ErrAlertPolicySyncJobEmailRecipientMissing); err != nil {
		return nil, err
	}
	if err := s.validateAlertPolicyReceiverUsers(ctx, receiverUserIDs); err != nil {
		return nil, err
	}
	channelIDsJSON, err := marshalAlertPolicyChannelIDs(channelIDs)
	if err != nil {
		return nil, err
	}
	receiverUserIDsJSON, err := marshalAlertPolicyReceiverUserIDs(receiverUserIDs)
	if err != nil {
		return nil, err
	}
	row := &AlertNotificationDefaults{
		ChannelIDsJSON:      channelIDsJSON,
		ReceiverUserIDsJSON: receiverUserIDsJSON,
		CooldownMinutes:     cooldownMinutes,
		SendRecovery:        sendRecovery,
	}
	if err := s.repo.SaveAlertNotificationDefaults(ctx, row); err != nil {
		return nil, err
	}
	s.invalidateClusterRuleResolution()
	return s.repo.GetAlertNotificationDefaults(ctx)
}

func applyClusterRuleFieldsToConfig(row *ClusterRuleConfig, fields *clusterRuleFields) {
	if row == nil || fields == nil {
		return
	}
	row.Enabled = fields.Enabled
	row.Threshold = fields.Threshold
	row.ForSeconds = fields.ForSeconds
	row.Severity = fields.Severity
	row.NotifyMode = strings.TrimSpace(fields.NotifyMode)
	row.ChannelIDsJSON = fields.ChannelIDsJSON
	row.ReceiverUserIDsJSON = fields.ReceiverUserIDsJSON
}

func applyClusterRuleFieldsToEnvOverride(row *ClusterRuleEnvironmentOverride, fields *clusterRuleFields) {
	if row == nil || fields == nil {
		return
	}
	row.Enabled = fields.Enabled
	row.Threshold = fields.Threshold
	row.ForSeconds = fields.ForSeconds
	row.Severity = fields.Severity
	row.NotifyMode = strings.TrimSpace(fields.NotifyMode)
	row.ChannelIDsJSON = fields.ChannelIDsJSON
	row.ReceiverUserIDsJSON = fields.ReceiverUserIDsJSON
}

func applyClusterRuleFieldsToOverride(row *ClusterRuleOverride, fields *clusterRuleFields) {
	if row == nil || fields == nil {
		return
	}
	row.Enabled = fields.Enabled
	row.Threshold = fields.Threshold
	row.ForSeconds = fields.ForSeconds
	row.Severity = fields.Severity
	row.NotifyMode = strings.TrimSpace(fields.NotifyMode)
	row.ChannelIDsJSON = fields.ChannelIDsJSON
	row.ReceiverUserIDsJSON = fields.ReceiverUserIDsJSON
}

func (s *Service) validateClusterRuleSave(ctx context.Context, ruleKey string, clusterID uint, candidate *clusterRuleFields) error {
	return s.validateClusterRuleSaveForEnv(ctx, ruleKey, "", clusterID, candidate)
}

func (s *Service) validateClusterRuleSaveForEnv(ctx context.Context, ruleKey, env string, clusterID uint, candidate *clusterRuleFields) error {
	def := lookupClusterRuleDefinition(ruleKey)
	if def == nil {
		return ErrClusterRuleNotFound
	}
	if candidate == nil {
		candidate = &clusterRuleFields{}
	}
	if candidate.Severity != nil {
		switch AlertSeverity(strings.TrimSpace(*candidate.Severity)) {
		case AlertSeverityWarning, AlertSeverityCritical:
		default:
			return ErrClusterRuleInvalidSeverity
		}
	}
	switch strings.TrimSpace(candidate.NotifyMode) {
	case "", clusterRuleNotifyModeDefault, clusterRuleNotifyModeCustom, clusterRuleNotifyModeNone:
	default:
		return ErrClusterRuleInvalidNotifyMode
	}
	if candidate.Threshold != nil {
		if def.Threshold == nil {
			return ErrClusterRuleUnsupportedField
		}
		if *candidate.Threshold < def.Threshold.Min || *candidate.Threshold > def.Threshold.Max {
			return ErrClusterRuleInvalidThreshold
		}
	}
	if candidate.ForSeconds != nil {
		if !def.ForEditable {
			return ErrClusterRuleUnsupportedField
		}
		if *candidate.ForSeconds <= 0 {
			return ErrClusterRuleInvalidFor
		}
	}

	candidateChannelIDs := unmarshalAlertPolicyChannelIDs(candidate.ChannelIDsJSON)
	candidateReceiverIDs := unmarshalAlertPolicyReceiverUserIDs(candidate.ReceiverUserIDsJSON)
	if strings.TrimSpace(candidate.NotifyMode) == clusterRuleNotifyModeCustom {

		if _, err := validateAlertChannelSelection(ctx, s.repo, candidateChannelIDs, len(candidateReceiverIDs) > 0,
			ErrAlertPolicyNotificationChannelNotFound, ErrClusterRuleChannelDisabled, ErrClusterRuleEmailRecipientMissing); err != nil {
			return err
		}
		if err := s.validateAlertPolicyReceiverUsers(ctx, candidateReceiverIDs); err != nil {
			return err
		}
	}

	layers, err := s.loadClusterRuleLayers(ctx)
	if err != nil {
		return err
	}
	normalizedEnv := normalizeClusterEnvironment(env)
	switch {
	case clusterID != 0:
		if _, ok := layers.overrides[def.Key]; !ok {
			layers.overrides[def.Key] = map[uint]*clusterRuleFields{}
		}
		layers.overrides[def.Key][clusterID] = candidate
	case normalizedEnv != "":
		if _, ok := layers.envOverrides[def.Key]; !ok {
			layers.envOverrides[def.Key] = map[string]*clusterRuleFields{}
		}
		layers.envOverrides[def.Key][normalizedEnv] = candidate
	default:
		layers.globals[def.Key] = candidate
	}
	effective := resolveClusterRuleFromLayersForEnv(def, layers, clusterID, normalizedEnv)
	if effective.Enabled && resolveRuleSeverity(effective) == AlertSeverityCritical {
		if err := s.validateClusterRuleEffectiveNotification(ctx, effective.ChannelIDs, effective.ReceiverUserIDs); err != nil {
			return err
		}
	}
	if clusterID != 0 {
		return nil
	}
	if normalizedEnv == "" {
		for _, overrideEnv := range layers.overrideEnvs(def.Key) {
			envEffective := resolveClusterRuleFromLayersForEnv(def, layers, 0, overrideEnv)
			if !envEffective.Enabled || resolveRuleSeverity(envEffective) != AlertSeverityCritical {
				continue
			}
			if err := s.validateClusterRuleEffectiveNotification(ctx, envEffective.ChannelIDs, envEffective.ReceiverUserIDs); err != nil {
				return fmt.Errorf("environment=%s: %w", overrideEnv, err)
			}
		}
	}

	for _, overrideClusterID := range layers.overrideClusterIDs(def.Key) {
		if normalizedEnv != "" && layers.clusterEnv(overrideClusterID) != normalizedEnv {
			continue
		}
		overrideEffective := resolveClusterRuleFromLayers(def, layers, overrideClusterID)
		if !overrideEffective.Enabled || resolveRuleSeverity(overrideEffective) != AlertSeverityCritical {
			continue
		}
		if err := s.validateClusterRuleEffectiveNotification(ctx, overrideEffective.ChannelIDs, overrideEffective.ReceiverUserIDs); err != nil {
			return fmt.Errorf("cluster_id=%d: %w", overrideClusterID, err)
		}
	}
	return nil
}

func (s *Service) validateClusterRuleEffectiveNotification(ctx context.Context, channelIDs []uint, receiverUserIDs []uint64) error {
	hasExternal := false
	for _, channelID := range normalizeAlertPolicyChannelIDs(channelIDs) {
		channel, err := s.repo.GetNotificationChannelByID(ctx, channelID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return err
		}
		if channel == nil || !channel.Enabled {
			continue
		}
		hasExternal = true
		if channel.Type != NotificationChannelTypeEmail || len(receiverUserIDs) > 0 {
			continue
		}
		channelConfig := unmarshalNotificationChannelConfig(channel.Type, channel.ConfigJSON)
		if channelConfig == nil || channelConfig.Email == nil || len(channelConfig.Email.Recipients) == 0 {
			return ErrClusterRuleEmailRecipientMissing
		}
	}
	if !hasExternal {
		return ErrClusterRuleCriticalChannelRequired
	}
	return nil
}
