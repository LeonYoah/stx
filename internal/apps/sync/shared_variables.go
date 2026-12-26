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
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

var ErrVariableMode = errors.New("shared variable conflict: explicitly replace the key to change environments, change value type, or resolve legacy data")
var ErrVariableChanged = errors.New("shared variable changed: refresh the key before saving")
var ErrProductionLocalVariable = errors.New("PRODUCTION_LOCAL_VARIABLE_CONFLICT")

const maxVariableTxAttempts = 3

var variableTxBackoffs = []time.Duration{15 * time.Millisecond, 45 * time.Millisecond}

type variableGroup struct {
	rows          []*GlobalVariable
	values        map[string]*GlobalVariable
	byEnvironment bool
	ambiguous     bool
	revision      string
}

type sharedVariableMutationSummary struct {
	Key          string
	ValueType    string
	AffectedEnvs []string
	ResultEnvs   []string
	Revision     string
	Created      bool
}

func groupVariables(items []*GlobalVariable) map[string]*variableGroup {
	groups := map[string]*variableGroup{}
	for _, item := range items {
		g := groups[item.Key]
		if g == nil {
			g = &variableGroup{values: map[string]*GlobalVariable{}}
			groups[item.Key] = g
		}
		g.rows = append(g.rows, item)
	}
	for _, g := range groups {
		sort.Slice(g.rows, func(i, j int) bool { return g.rows[i].ID < g.rows[j].ID })
		var stamp strings.Builder
		for _, item := range g.rows {
			env, err := environment.Parse(item.Env)
			if err != nil || env == "" || g.values[env] != nil || item.ValueType != g.rows[0].ValueType {
				g.ambiguous = true
			}
			if env != "" {
				g.byEnvironment = true
			}
			if err == nil && g.values[env] == nil {
				g.values[env] = item
			}
			fmt.Fprintf(&stamp, "%d-%d.", item.ID, item.UpdatedAt.UnixNano())
		}
		g.revision = stamp.String()
	}
	return groups
}

func (g *variableGroup) resolve(env string) *GlobalVariable {
	if g == nil || g.ambiguous || env == "" {
		return nil
	}
	return g.values[env]
}

func canManageSharedVariableEnv(actor executionapp.Actor, env string) bool {
	if actor.UserID == 0 && !actor.IsAdmin {
		return false
	}
	normalized, err := environment.Parse(env)
	if err != nil || normalized == "" || normalized == "prod" {
		return environment.CanManageProdEnv(actor.IsAdmin)
	}
	return true
}

func isTransientVariableTxError(err error) bool {
	if err == nil {
		return false
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && (mysqlErr.Number == 1213 || mysqlErr.Number == 1205) {
		return true
	}
	var sqlStateErr interface{ SQLState() string }
	if errors.As(err, &sqlStateErr) {
		switch strings.ToUpper(strings.TrimSpace(sqlStateErr.SQLState())) {
		case "40001", "40P01":
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	for _, token := range []string{
		"error 1213",
		"deadlock found",
		"sqlstate 40001",
		"could not serialize access",
		"sqlstate 40p01",
		"deadlock detected",
		"sqlite_busy",
		"database is locked",
		"database table is locked",
	} {
		if strings.Contains(msg, token) {
			return true
		}
	}
	return false
}

func runWithTransientTxRetry(ctx context.Context, run func() error) error {
	var lastErr error
	for attempt := 0; attempt < maxVariableTxAttempts; attempt++ {
		err := run()
		if err == nil {
			return nil
		}
		if !isTransientVariableTxError(err) {
			return err
		}
		lastErr = err
		if attempt == maxVariableTxAttempts-1 {
			break
		}
		delay := variableTxBackoffs[min(attempt, len(variableTxBackoffs)-1)]
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return fmt.Errorf("%w: %v", ErrVariableChanged, lastErr)
}

func (r *Repository) variableGroups(ctx context.Context, keys ...string) (map[string]*variableGroup, error) {
	var items []*GlobalVariable
	q := r.db.WithContext(ctx)
	if len(keys) > 0 {
		q = q.Where(map[string]any{"key": keys})
	}
	if err := q.Find(&items).Error; err != nil {
		return nil, err
	}
	return groupVariables(items), nil
}

func (s *Service) ListGlobalVariablesPaginated(ctx context.Context, page, size int, env ...string) ([]*GlobalVariable, int64, error) {
	items, err := s.repo.ListGlobalVariables(ctx)
	if err != nil {
		return nil, 0, err
	}
	groups := groupVariables(items)
	var filter string
	filterNeedsResolution := false
	if len(env) > 0 {
		switch strings.ToLower(strings.TrimSpace(env[0])) {
		case "needs_resolution":
			filterNeedsResolution = true
		case "common":
			filter = ""
		default:
			filter, err = environment.Parse(env[0])
			if err != nil {
				return nil, 0, ErrGlobalVariableValueInvalid
			}
		}
	}
	masked := make([]*GlobalVariable, 0, len(items))
	for _, item := range items {
		g := groups[item.Key]
		e, parseErr := environment.Parse(item.Env)
		if filterNeedsResolution {
			if !g.ambiguous {
				continue
			}
		} else if len(env) > 0 && (parseErr != nil || e != filter) {
			continue
		}
		v := item.MaskSecret()
		v.Revision = g.revision
		v.NeedsResolution = g.ambiguous
		if !g.ambiguous {
			v.Env = e
		}
		masked = append(masked, v)
	}
	total := len(masked)
	if size > 0 {
		start := 0
		if page > 1 {
			if page-1 > total/size {
				return []*GlobalVariable{}, int64(total), nil
			}
			start = (page - 1) * size
		}
		masked = masked[start : start+min(size, total-start)]
	}
	if err := s.decorateGlobalVariableCreatorNames(ctx, masked); err != nil {
		return nil, 0, err
	}
	return masked, int64(total), nil
}

func (s *Service) variableTransaction(ctx context.Context, actor executionapp.Actor, fn func(*Service) error) error {
	if actor.UserID == 0 && !actor.IsAdmin {
		return ErrGlobalVariablePermissionDenied
	}
	return runWithTransientTxRetry(ctx, func() error {
		return s.repo.db.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard}).Transaction(func(tx *gorm.DB) error {
			return fn(&Service{repo: NewRepository(tx)})
		}, &sql.TxOptions{Isolation: sql.LevelSerializable})
	})
}

func (s *Service) lookupGroupForWrite(ctx context.Context, key string) (*variableGroup, error) {
	groups, err := s.repo.variableGroups(ctx, key)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		if g.rows[0].Key != key {
			return nil, ErrGlobalVariableKeyDuplicate
		}
		return g, nil
	}
	return &variableGroup{values: map[string]*GlobalVariable{}}, nil
}

func (s *Service) CreateGlobalVariableForActor(ctx context.Context, actor executionapp.Actor, req *CreateGlobalVariableRequest) (result *GlobalVariable, err error) {
	if !validVariableType(req.ValueType) {
		return nil, ErrGlobalVariableValueInvalid
	}
	key, err := normalizeGlobalVariableKey(req.Key)
	if err != nil {
		return nil, err
	}
	if isReservedBuiltinVariableKey(key) {
		return nil, fmt.Errorf("%w: {{%s}}", ErrReservedBuiltinVariableKey, key)
	}
	env, err := environment.Parse(req.Env)
	if err != nil || env == "" {
		return nil, fmt.Errorf("%w: %s", ErrGlobalVariableValueInvalid, locale.Pick(ctx,
			"共享变量必须指定所属环境（dev、test、prod）",
			"shared variable environment is required (dev, test, or prod)"))
	}
	if !canManageSharedVariableEnv(actor, env) {
		return nil, ErrGlobalVariablePermissionDenied
	}
	err = s.variableTransaction(ctx, actor, func(tx *Service) error {
		g, err := tx.lookupGroupForWrite(ctx, key)
		if err != nil {
			return err
		}
		if len(g.rows) > 0 {
			if g.ambiguous {
				if !environment.CanManageProdEnv(actor.IsAdmin) {
					return ErrGlobalVariablePermissionDenied
				}
				return ErrVariableMode
			}
			if g.rows[0].ValueType != normalizeGlobalVariableType(req.ValueType) {
				return ErrVariableMode
			}
			if g.values[env] != nil {
				return ErrGlobalVariableKeyDuplicate
			}
		}
		next := *req
		next.Key = key
		next.Env = env
		result, err = tx.createGlobalVariable(ctx, &next, uint(actor.UserID))
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func validVariableType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "", "string", "secret", "password":
		return true
	}
	return false
}

func (s *Service) UpdateGlobalVariableForActor(ctx context.Context, actor executionapp.Actor, id uint, req *UpdateGlobalVariableRequest) (*GlobalVariable, error) {
	result, _, err := s.updateGlobalVariableForActorWithAudit(ctx, actor, id, req)
	return result, err
}

func (s *Service) updateGlobalVariableForActorWithAudit(ctx context.Context, actor executionapp.Actor, id uint, req *UpdateGlobalVariableRequest) (result *GlobalVariable, affectedEnvs []string, err error) {
	if !validVariableType(req.ValueType) {
		return nil, nil, ErrGlobalVariableValueInvalid
	}
	err = s.variableTransaction(ctx, actor, func(tx *Service) error {
		item, err := tx.repo.GetGlobalVariableByID(ctx, id)
		if err != nil {
			return err
		}
		if !canManageSharedVariableEnv(actor, item.Env) {
			return ErrGlobalVariablePermissionDenied
		}
		g, err := tx.lookupGroupForWrite(ctx, item.Key)
		if err != nil {
			return err
		}
		if g.ambiguous {
			if !environment.CanManageProdEnv(actor.IsAdmin) {
				return ErrGlobalVariablePermissionDenied
			}
			return ErrVariableMode
		}
		key := item.Key
		if req.Key != "" {
			key, err = normalizeGlobalVariableKey(req.Key)
			if err != nil {
				return err
			}
		}
		if key != item.Key {
			if len(g.rows) > 1 {
				return fmt.Errorf("%w: %s", ErrVariableMode, locale.Pick(ctx,
					"多环境共享变量不支持通过单行重命名拆分，请统一替换管理",
					"cannot split a multi-environment shared variable via single-row rename"))
			}
			dest, err := tx.lookupGroupForWrite(ctx, key)
			if err != nil {
				return err
			}
			if len(dest.rows) > 0 {
				return ErrGlobalVariableKeyDuplicate
			}
		}
		oldEnv, _ := environment.Parse(item.Env)
		env := oldEnv
		if req.Env != nil {
			env, err = environment.Parse(*req.Env)
			if err != nil || env == "" {
				return fmt.Errorf("%w: %s", ErrGlobalVariableValueInvalid, locale.Pick(ctx,
					"共享变量必须指定所属环境（dev、test、prod）",
					"shared variable environment is required (dev, test, or prod)"))
			}
		}
		if env == "" {
			return ErrGlobalVariableValueInvalid
		}
		if !canManageSharedVariableEnv(actor, env) {
			return ErrGlobalVariablePermissionDenied
		}
		if len(g.rows) > 1 && req.ValueType != "" && normalizeGlobalVariableType(req.ValueType) != item.ValueType {
			return ErrVariableMode
		}
		if other := g.values[env]; other != nil && other.ID != id && key == item.Key {
			return ErrGlobalVariableKeyDuplicate
		}
		next := *req
		next.Env = &env
		result, err = tx.updateGlobalVariable(ctx, id, &next)
		if err != nil {
			return err
		}
		affectedEnvs = []string{oldEnv, env}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return result, affectedEnvs, nil
}

func (s *Service) DeleteGlobalVariableForActor(ctx context.Context, actor executionapp.Actor, id uint) error {
	_, err := s.deleteGlobalVariableForActor(ctx, actor, id)
	return err
}

func (s *Service) deleteGlobalVariableForActor(ctx context.Context, actor executionapp.Actor, id uint) (deleted *GlobalVariable, err error) {
	err = s.variableTransaction(ctx, actor, func(tx *Service) error {
		item, err := tx.repo.GetGlobalVariableByID(ctx, id)
		if err != nil {
			return err
		}
		if !canManageSharedVariableEnv(actor, item.Env) {
			return ErrGlobalVariablePermissionDenied
		}
		group, err := tx.lookupGroupForWrite(ctx, item.Key)
		if err != nil {
			return err
		}
		if group.ambiguous {
			if !environment.CanManageProdEnv(actor.IsAdmin) {
				return ErrGlobalVariablePermissionDenied
			}
			if len(group.rows) > 1 {
				return ErrVariableMode
			}
		}
		if err := tx.repo.DeleteGlobalVariable(ctx, id); err != nil {
			return err
		}
		deleted = item.MaskSecret()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

type SharedValue struct {
	Env   string  `json:"env"`
	Value *string `json:"value"`
}
type ReplaceSharedVariableRequest struct {
	Key         string        `json:"key" binding:"required"`
	Revision    string        `json:"revision"`
	ValueType   string        `json:"value_type"`
	Description string        `json:"description"`
	Convert     bool          `json:"convert"`
	Values      []SharedValue `json:"values" binding:"required,min=1,max=3"`
}

func (s *Service) ReplaceSharedVariable(ctx context.Context, actor executionapp.Actor, req ReplaceSharedVariableRequest) error {
	_, err := s.replaceSharedVariable(ctx, actor, req)
	return err
}

func (s *Service) replaceSharedVariable(ctx context.Context, actor executionapp.Actor, req ReplaceSharedVariableRequest) (*sharedVariableMutationSummary, error) {
	key, err := normalizeGlobalVariableKey(req.Key)
	if err != nil {
		return nil, err
	}
	if isReservedBuiltinVariableKey(key) {
		return nil, ErrReservedBuiltinVariableKey
	}
	if len(req.Values) < 1 || len(req.Values) > 3 || req.ValueType != GlobalVariableTypeSecret && req.ValueType != GlobalVariableTypeString {
		return nil, ErrGlobalVariableValueInvalid
	}
	type parsedField struct {
		env   string
		value *string
	}
	parsedFields := make([]parsedField, 0, len(req.Values))
	seenEnvs := make(map[string]bool, len(req.Values))
	for _, field := range req.Values {
		env, parseErr := environment.Parse(field.Env)
		if parseErr != nil || env == "" {
			return nil, fmt.Errorf("%w: %s", ErrGlobalVariableValueInvalid, locale.Pick(ctx,
				"共享变量必须指定所属环境（dev、test、prod）",
				"shared variable environment is required (dev, test, or prod)"))
		}
		if seenEnvs[env] {
			return nil, ErrVariableMode
		}
		seenEnvs[env] = true
		if !canManageSharedVariableEnv(actor, env) {
			return nil, ErrGlobalVariablePermissionDenied
		}
		parsedFields = append(parsedFields, parsedField{env: env, value: field.Value})
	}

	var summary *sharedVariableMutationSummary
	err = s.variableTransaction(ctx, actor, func(tx *Service) error {
		g, err := tx.lookupGroupForWrite(ctx, key)
		if err != nil {
			return err
		}
		if g.ambiguous && !environment.CanManageProdEnv(actor.IsAdmin) {
			return ErrGlobalVariablePermissionDenied
		}
		for _, old := range g.rows {
			if !canManageSharedVariableEnv(actor, old.Env) {
				return ErrGlobalVariablePermissionDenied
			}
		}
		if req.Revision != g.revision {
			return ErrVariableChanged
		}
		hasExistingSecret := false
		for _, row := range g.rows {
			if row.ValueType == GlobalVariableTypeSecret {
				hasExistingSecret = true
				break
			}
		}
		if hasExistingSecret && req.ValueType == GlobalVariableTypeString && !req.Convert {
			return ErrVariableMode
		}

		defaultOwner := uint(actor.UserID)
		if len(g.rows) > 0 && g.ambiguous {
			defaultOwner = g.rows[0].CreatedBy
		}
		var writes []*GlobalVariable
		for _, field := range parsedFields {
			old := g.values[field.env]
			item := &GlobalVariable{
				Key:         key,
				Env:         field.env,
				CreatedBy:   defaultOwner,
				ValueType:   req.ValueType,
				Description: strings.TrimSpace(req.Description),
			}
			if old != nil && !g.ambiguous {
				item.ID = old.ID
				item.CreatedAt = old.CreatedAt
				item.CreatedBy = old.CreatedBy
			}
			if hasExistingSecret && req.ValueType == GlobalVariableTypeString {
				if field.value == nil || strings.TrimSpace(*field.value) == "" || strings.TrimSpace(*field.value) == maskedSecretValue {
					return ErrGlobalVariableValueInvalid
				}
			}
			if field.value == nil || (req.ValueType == GlobalVariableTypeSecret && (strings.TrimSpace(*field.value) == "" || strings.TrimSpace(*field.value) == maskedSecretValue)) {
				if old == nil || old.ValueType != req.ValueType || g.ambiguous {
					return ErrGlobalVariableValueInvalid
				}
				item.Value = old.Value
			} else if req.ValueType == GlobalVariableTypeSecret {
				if err := validateGlobalSecretVariableInput(ctx, *field.value); err != nil {
					return err
				}
				item.Value, err = secretbox.Encrypt(*field.value)
				if err != nil {
					return err
				}
			} else {
				item.Value = *field.value
			}
			writes = append(writes, item)
		}
		for _, old := range g.rows {
			oldEnv, parseErr := environment.Parse(old.Env)
			if (parseErr != nil || !seenEnvs[oldEnv]) && !req.Convert {
				return ErrVariableMode
			}
		}
		if g.ambiguous && !req.Convert {
			return ErrVariableMode
		}

		affectedSet := make(map[string]struct{}, len(g.rows)+len(parsedFields))
		for _, old := range g.rows {
			oldEnv, parseErr := environment.Parse(old.Env)
			if parseErr == nil {
				affectedSet[oldEnv] = struct{}{}
			} else {
				affectedSet[old.Env] = struct{}{}
			}
			if parseErr != nil || !seenEnvs[oldEnv] || g.ambiguous {
				if err := tx.repo.DeleteGlobalVariable(ctx, old.ID); err != nil {
					return err
				}
			}
		}
		resultEnvs := make([]string, 0, len(writes))
		for _, item := range writes {
			affectedSet[item.Env] = struct{}{}
			resultEnvs = append(resultEnvs, item.Env)
			if item.ID == 0 {
				err = tx.repo.CreateGlobalVariable(ctx, item)
			} else {
				err = tx.repo.UpdateGlobalVariable(ctx, item)
			}
			if err != nil {
				return err
			}
		}
		sort.Strings(resultEnvs)
		affectedEnvs := make([]string, 0, len(affectedSet))
		for env := range affectedSet {
			affectedEnvs = append(affectedEnvs, env)
		}
		sort.Strings(affectedEnvs)

		updatedGroup, err := tx.lookupGroupForWrite(ctx, key)
		if err != nil {
			return err
		}
		summary = &sharedVariableMutationSummary{
			Key:          key,
			ValueType:    req.ValueType,
			AffectedEnvs: affectedEnvs,
			ResultEnvs:   resultEnvs,
			Revision:     updatedGroup.revision,
			Created:      len(g.rows) == 0,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return summary, nil
}

func localConflicts(definition JSONMap, groups map[string]*variableGroup) []string {
	var keys []string
	for key := range extractDefinitionVariables(definition, "custom_variables") {
		if g := groups[key]; g != nil && g.byEnvironment {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func (s *Service) checkProductionLocals(ctx context.Context, repo *Repository, task *Task) error {
	locals := extractDefinitionVariables(task.Definition, "custom_variables")
	if len(locals) == 0 {
		return nil
	}
	var env string
	var err error
	if _, ok := s.appClusterProvider.(*clusterapp.Service); ok && task.ClusterID != 0 {
		var target clusterapp.Cluster
		err = repo.db.WithContext(ctx).Select("environment").First(&target, task.ClusterID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return clusterapp.ErrClusterNotFound
		}
		env = target.Environment
	} else {
		env, err = s.targetEnvironment(ctx, task.ClusterID)
	}
	if err != nil {
		return err
	}
	if !productionEnvironment(env) {
		return nil
	}
	keys := make([]string, 0, len(locals))
	for key := range locals {
		keys = append(keys, key)
	}
	groups, err := repo.variableGroups(ctx, keys...)
	if err != nil {
		return err
	}
	if keys := localConflicts(task.Definition, groups); len(keys) > 0 {
		return fmt.Errorf("%w: %s. %s", ErrProductionLocalVariable, strings.Join(keys, ", "), locale.Pick(ctx, "请移除或重命名任务局部变量。如需单次覆盖，请移除后改用运行参数。", "Remove or rename the task local variables. For a one-time override, remove them and use runtime parameters."))
	}
	return nil
}

func (s *Service) checkScheduleLocals(ctx context.Context, task *Task) error {
	cfg, err := parseTaskSchedule(task.Definition)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		return nil
	}
	return s.checkProductionLocals(ctx, s.repo, task)
}
