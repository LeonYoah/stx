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

import (
	"context"
	"fmt"
	"log"
	"strings"

	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
)

func (s *Service) ListBuiltinConditionTemplates() []*InspectionConditionTemplate {
	result := make([]*InspectionConditionTemplate, 0, len(BuiltinConditionTemplates))
	for i := range BuiltinConditionTemplates {
		t := BuiltinConditionTemplates[i]
		if !isConditionTemplateSupported(t.Code) {
			continue
		}
		result = append(result, &t)
	}
	return result
}

func (s *Service) CreateAutoPolicy(ctx context.Context, userID uint, req *CreateInspectionAutoPolicyRequest) (*InspectionAutoPolicyInfo, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if req == nil {
		return nil, fmt.Errorf("%w: request is nil", ErrInvalidAutoPolicyRequest)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidAutoPolicyRequest)
	}
	if len(req.Conditions) == 0 {
		return nil, fmt.Errorf("%w: at least one condition is required", ErrInvalidAutoPolicyRequest)
	}
	if err := validateAutoPolicyConditions(req.Conditions); err != nil {
		return nil, err
	}

	cooldownMinutes := req.CooldownMinutes
	if cooldownMinutes <= 0 {
		cooldownMinutes = 30
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	taskOptions := DiagnosticTaskOptions{}
	if req.TaskOptions != nil {
		if err := validateDiagnosticResourceSelection(*req.TaskOptions); err != nil {
			return nil, err
		}
		taskOptions = req.TaskOptions.Normalize()
	} else {
		taskOptions = DefaultDiagnosticTaskOptions()
	}

	policy := &InspectionAutoPolicy{
		ClusterID:       req.ClusterID,
		Name:            name,
		Enabled:         enabled,
		Conditions:      req.Conditions,
		CooldownMinutes: cooldownMinutes,
		AutoCreateTask:  req.AutoCreateTask,
		AutoStartTask:   req.AutoStartTask,
		TaskOptions:     taskOptions,
	}
	if err := s.repo.CreateAutoPolicy(ctx, policy); err != nil {
		return nil, err
	}
	return policy.ToInfo(), nil
}

func (s *Service) UpdateAutoPolicy(ctx context.Context, id uint, req *UpdateInspectionAutoPolicyRequest) (*InspectionAutoPolicyInfo, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if req == nil {
		return nil, fmt.Errorf("%w: request is nil", ErrInvalidAutoPolicyRequest)
	}

	policy, err := s.repo.GetAutoPolicyByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: name cannot be empty", ErrInvalidAutoPolicyRequest)
		}
		policy.Name = name
	}
	if req.Enabled != nil {
		policy.Enabled = *req.Enabled
	}
	if req.Conditions != nil {
		if len(*req.Conditions) == 0 {
			return nil, fmt.Errorf("%w: at least one condition is required", ErrInvalidAutoPolicyRequest)
		}
		if err := validateAutoPolicyConditionsForUpdate(*req.Conditions); err != nil {
			return nil, err
		}
		policy.Conditions = *req.Conditions
	}
	if req.CooldownMinutes != nil {
		cooldown := *req.CooldownMinutes
		if cooldown <= 0 {
			cooldown = 30
		}
		policy.CooldownMinutes = cooldown
	}
	if req.AutoCreateTask != nil {
		policy.AutoCreateTask = *req.AutoCreateTask
	}
	if req.AutoStartTask != nil {
		policy.AutoStartTask = *req.AutoStartTask
	}
	if req.TaskOptions != nil {
		merged := mergeAutoPolicyTaskOptionsPatch(policy.TaskOptions, *req.TaskOptions)
		if err := validateDiagnosticResourceSelection(merged); err != nil {
			return nil, err
		}
		policy.TaskOptions = merged.Normalize()
	}

	if err := s.repo.UpdateAutoPolicy(ctx, policy); err != nil {
		return nil, err
	}
	return policy.ToInfo(), nil
}

func mergeAutoPolicyTaskOptionsPatch(base, patch DiagnosticTaskOptions) DiagnosticTaskOptions {
	if len(patch.SelectedResources) > 0 {
		return patch
	}
	merged := base
	if patch.IncludeThreadDump {
		merged.IncludeThreadDump = true
	}
	if patch.IncludeJVMDump {
		merged.IncludeJVMDump = true
	}
	if patch.JVMDumpMinFreeMB > 0 {
		merged.JVMDumpMinFreeMB = patch.JVMDumpMinFreeMB
	}
	if patch.ResourceParams.DurationSeconds != 0 {
		merged.ResourceParams.DurationSeconds = patch.ResourceParams.DurationSeconds
	}
	if patch.ResourceParams.Top != 0 {
		merged.ResourceParams.Top = patch.ResourceParams.Top
	}
	if patch.ResourceParams.WithThreadDump {
		merged.ResourceParams.WithThreadDump = true
	}
	if strings.TrimSpace(patch.ResourceParams.SortBy) != "" {
		merged.ResourceParams.SortBy = patch.ResourceParams.SortBy
	}
	if patch.ResourceParams.IntervalMS != 0 {
		merged.ResourceParams.IntervalMS = patch.ResourceParams.IntervalMS
	}
	if patch.ResourceParams.Count != 0 {
		merged.ResourceParams.Count = patch.ResourceParams.Count
	}
	if patch.ResourceParams.IncludeSystemProperties {
		merged.ResourceParams.IncludeSystemProperties = true
	}
	return merged
}

func (s *Service) DeleteAutoPolicy(ctx context.Context, id uint) error {
	if s == nil || s.repo == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	return s.repo.DeleteAutoPolicy(ctx, id)
}

func (s *Service) GetAutoPolicy(ctx context.Context, id uint) (*InspectionAutoPolicyInfo, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	policy, err := s.repo.GetAutoPolicyByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return policy.ToInfo(), nil
}

func (s *Service) ListAutoPolicies(ctx context.Context, clusterID *uint, page, pageSize int) (*InspectionAutoPolicyListData, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}

	policies, total, err := s.repo.ListAutoPolicies(ctx, clusterID, page, pageSize)
	if err != nil {
		return nil, err
	}
	stats, err := s.repo.ListAutoPolicyTriggerStats(ctx)
	if err != nil {
		return nil, err
	}

	page, pageSize = normalizePagination(page, pageSize)
	items := make([]*InspectionAutoPolicyInfo, 0, len(policies))
	for _, policy := range policies {
		info := policy.ToInfo()
		if info != nil {
			if entry := stats[policy.ID]; entry != nil {
				info.LastTriggeredAt = entry.LastTriggeredAt
				info.TriggerCount7d = entry.TriggerCount7d
			}
		}
		items = append(items, info)
	}
	return &InspectionAutoPolicyListData{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *Service) WarnOnInvalidAutoPolicies(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	policies, _, err := s.repo.ListAutoPolicies(ctx, nil, 1, 1000)
	if err != nil {
		log.Printf("failed to scan invalid auto policies: %v\n", err)
		return
	}
	invalid := make([]uint, 0)
	for _, policy := range policies {
		if policy != nil && policy.InvalidReason() != "" {
			invalid = append(invalid, policy.ID)
		}
	}
	if len(invalid) > 0 {
		log.Printf("found %d invalid auto policies (legacy conditions that never fire), affected IDs: %v\n", len(invalid), invalid)
	}
}

func validateAutoPolicyConditionsForUpdate(conditions InspectionConditionItems) error {
	return validateAutoPolicyConditions(conditions)
}

func validateAutoPolicyConditions(conditions InspectionConditionItems) error {
	catalogKeys := alertRuleCatalogKeySet()
	for index := range conditions {
		condition := &conditions[index]
		if !isConditionTemplateSupported(condition.TemplateCode) {
			return fmt.Errorf("%w: unsupported condition template %s", ErrInvalidAutoPolicyRequest, condition.TemplateCode)
		}
		if _, ok := findBuiltinConditionTemplate(condition.TemplateCode); !ok {
			return fmt.Errorf("%w: unknown condition template %s", ErrInvalidAutoPolicyRequest, condition.TemplateCode)
		}
		if condition.TemplateCode != ConditionCodeAlertFiring {
			continue
		}
		condition.RuleKeys = normalizeAlertRuleKeys(condition.RuleKeys)
		if len(condition.RuleKeys) == 0 {
			return fmt.Errorf("%w: ALERT_FIRING requires at least one rule key", ErrInvalidAutoPolicyRequest)
		}
		for _, ruleKey := range condition.RuleKeys {
			if _, ok := catalogKeys[ruleKey]; !ok {
				return fmt.Errorf("%w: unknown alert rule key %s", ErrInvalidAutoPolicyRequest, ruleKey)
			}
		}
		if condition.ThresholdOverride != nil && *condition.ThresholdOverride < 1 {
			return fmt.Errorf("%w: ALERT_FIRING threshold must be at least 1", ErrInvalidAutoPolicyRequest)
		}
		if condition.WindowMinutesOverride != nil && (*condition.WindowMinutesOverride < 0 || *condition.WindowMinutesOverride > 1440) {
			return fmt.Errorf("%w: ALERT_FIRING window must be between 0 and 1440 minutes", ErrInvalidAutoPolicyRequest)
		}
	}
	return nil
}

func alertRuleCatalogKeySet() map[string]struct{} {
	keys := make(map[string]struct{}, 16)
	for _, item := range monitoringapp.AlertRuleCatalog("") {
		if item == nil {
			continue
		}
		keys[item.RuleKey] = struct{}{}
	}
	return keys
}

func normalizeAlertRuleKeys(ruleKeys []string) []string {
	result := make([]string, 0, len(ruleKeys))
	seen := make(map[string]struct{}, len(ruleKeys))
	for _, key := range ruleKeys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, key)
	}
	return result
}
