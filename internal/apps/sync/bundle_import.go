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
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/pkg/schedulex"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type BundleImport struct {
	Bundle               *TaskBundle                  `json:"bundle"`
	ClusterID            uint                         `json:"cluster_id"`
	ParentID             uint                         `json:"parent_id,omitempty"`
	Conflict             string                       `json:"conflict"`
	Preflight            string                       `json:"preflight,omitempty"`
	Confirm              bool                         `json:"confirm,omitempty"`
	ImportVariableValues bool                         `json:"import_variable_values,omitempty"`
	SecretValues         map[string]string            `json:"secret_values,omitempty"`
	LocalSecretValues    map[string]map[string]string `json:"local_secret_values,omitempty"`
}

type BundleVariableIssues struct {
	UnsetEnvironment []string `json:"unset_environment,omitempty"`
	LocalConflicts   []string `json:"local_conflicts,omitempty"`
	Ambiguous        []string `json:"ambiguous,omitempty"`
	Missing          []string `json:"missing"`
	MissingSecrets   []string `json:"missing_secrets"`
}

type SharedVariableReadiness struct {
	Key           string   `json:"key"`
	Type          string   `json:"type"`
	AvailableEnvs []string `json:"available_envs"`
	BundledEnvs   []string `json:"bundled_envs"`
	MissingEnvs   []string `json:"missing_envs"`
}

type BundleVariableAction struct {
	Key    string `json:"key"`
	Env    string `json:"env"`
	Reason string `json:"reason,omitempty"`
}

type BundleLocalSecretItem struct {
	TaskPath string `json:"task_path"`
	Key      string `json:"key"`
}

type BundleSummary struct {
	BundleVariableIssues
	OverwriteClusterIDs      []uint                    `json:"overwrite_cluster_ids,omitempty"`
	FirstTaskID              uint                      `json:"first_task_id,omitempty"`
	Environment              string                    `json:"environment"`
	TargetEnvironment        string                    `json:"target_environment"`
	ProdOverwriteWarning     bool                      `json:"prod_overwrite_warning"`
	CanFillProdSecrets       bool                      `json:"can_fill_prod_secrets"`
	Directories              []string                  `json:"directories"`
	NewTasks                 []string                  `json:"new_tasks"`
	Conflicts                []string                  `json:"conflicts"`
	NormalizedExecutionModes []string                  `json:"normalized_execution_modes,omitempty"`
	DroppedK8sOverrides      []string                  `json:"dropped_k8s_overrides,omitempty"`
	MissingLocalSecrets      []string                  `json:"missing_local_secrets,omitempty"`
	MissingLocalSecretItems  []BundleLocalSecretItem   `json:"missing_local_secret_items,omitempty"`
	RedactedContentTasks     []string                  `json:"redacted_content_tasks,omitempty"`
	ImportedScheduleTasks    []string                  `json:"imported_schedule_tasks,omitempty"`
	PreservedScheduleTasks   []string                  `json:"preserved_schedule_tasks,omitempty"`
	SharedVariableReadiness  []SharedVariableReadiness `json:"shared_variable_readiness,omitempty"`
	PlannedVariables         []BundleVariableAction    `json:"planned_variables,omitempty"`
	CreatedVariables         []BundleVariableAction    `json:"created_variables,omitempty"`
	SkippedVariables         []BundleVariableAction    `json:"skipped_variables,omitempty"`
	FilledSharedSecrets      []string                  `json:"filled_shared_secrets,omitempty"`
	FilledLocalSecrets       []BundleLocalSecretItem   `json:"filled_local_secrets,omitempty"`
	DirectoryCount           int                       `json:"directory_count"`
	Created                  int                       `json:"created"`
	Overwritten              int                       `json:"overwritten"`
	Skipped                  int                       `json:"skipped"`
	Preflight                string                    `json:"preflight,omitempty"`
}

func applyImportedTaskSchedule(original, updated JSONMap, bundled *BundleSchedule) (JSONMap, string) {
	if updated == nil {
		updated = JSONMap{}
	}
	if original != nil {
		cfg, err := parseTaskSchedule(original)
		if err == nil && cfg != nil && strings.TrimSpace(cfg.CronExpr) != "" {
			updated["schedule"] = JSONMap{
				"enabled":   false,
				"cron_expr": cfg.CronExpr,
				"timezone":  cfg.Timezone,
			}
			return updated, "preserved"
		}
	}
	if bundled != nil && strings.TrimSpace(bundled.CronExpr) != "" {
		updated["schedule"] = JSONMap{
			"enabled":   false,
			"cron_expr": strings.TrimSpace(bundled.CronExpr),
			"timezone":  schedulex.NormalizeTimezone(bundled.Timezone),
		}
		return updated, "imported"
	}
	return updated, ""
}

func reconcileImportedLocalSecrets(original, updated JSONMap) []string {
	if len(updated) == 0 {
		return nil
	}
	var customVars map[string]any
	switch raw := updated["custom_variables"].(type) {
	case map[string]any:
		customVars = raw
	case JSONMap:
		customVars = map[string]any(raw)
	}
	if len(customVars) == 0 {
		return nil
	}
	varTypes := extractDefinitionVariables(updated, "custom_variable_types")
	var origVars map[string]string
	if original != nil {
		origVars = extractDefinitionVariables(original, "custom_variables")
	}
	var missing []string
	for key, rawVal := range customVars {
		strVal, ok := rawVal.(string)
		if !ok || strVal != maskedSecretValue {
			continue
		}
		if normalizeGlobalVariableType(varTypes[key]) != GlobalVariableTypeSecret && !audit.IsSensitiveKey(key) {
			continue
		}
		if origVal := origVars[key]; origVal != "" && origVal != maskedSecretValue && origVal != "<nil>" {
			customVars[key] = origVal
			continue
		}
		customVars[key] = ""
		missing = append(missing, key)
	}
	if len(missing) > 0 {
		sort.Strings(missing)
	}
	return missing
}

func (issues *BundleVariableIssues) checkReference(ref, env, declaredType string, group *variableGroup) {
	value := group.resolve(env)
	if value != nil && value.ValueType == GlobalVariableTypeSecret {
		if _, err := secretbox.Decrypt(value.Value); err == nil {
			return
		}
	}
	secret := declaredType == GlobalVariableTypeSecret
	if group != nil {
		if group.ambiguous {
			issues.Ambiguous = append(issues.Ambiguous, ref)
		} else if group.byEnvironment && env == "" {
			issues.UnsetEnvironment = append(issues.UnsetEnvironment, ref)
		}
		for _, row := range group.rows {
			secret = secret || row.ValueType == GlobalVariableTypeSecret
		}
	}
	if secret {
		issues.MissingSecrets = append(issues.MissingSecrets, ref)
	} else if value == nil {
		issues.Missing = append(issues.Missing, ref)
	}
}

type bundleWrite struct{ task, parent *Task }

type plannedVariableWrite struct {
	Key         string
	Env         string
	Value       string
	Description string
}

type varEnvKey struct {
	key string
	env string
}

func sortLocalSecretItems(items []BundleLocalSecretItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].TaskPath != items[j].TaskPath {
			return items[i].TaskPath < items[j].TaskPath
		}
		return items[i].Key < items[j].Key
	})
}

func setTaskCustomVariableValue(definition JSONMap, key, value string) bool {
	if definition == nil {
		return false
	}
	switch raw := definition["custom_variables"].(type) {
	case map[string]any:
		raw[key] = value
		return true
	case JSONMap:
		raw[key] = value
		return true
	default:
		return false
	}
}

func (s *Service) ImportBundle(ctx context.Context, actor executionapp.Actor, req BundleImport, execute bool) (*BundleSummary, error) {
	if actor.UserID == 0 && !actor.IsAdmin {
		return nil, ErrTaskPermissionDenied
	}
	if req.Conflict != "skip" && req.Conflict != "rename" && req.Conflict != "overwrite" {
		return nil, errInvalidBundle
	}
	if err := req.Bundle.validate(); err != nil {
		return nil, err
	}
	if !execute {
		return s.repo.planBundle(ctx, actor, req, false)
	}
	if !req.Confirm || req.Preflight == "" {
		return nil, errBundleChanged
	}
	var summary *BundleSummary
	err := s.repo.Transaction(ctx, func(tx *Repository) error {
		result, err := tx.planBundle(ctx, actor, req, true)
		summary = result
		return err
	})
	if err != nil {
		return nil, err
	}
	return summary, nil
}

func (r *Repository) planBundle(ctx context.Context, actor executionapp.Actor, req BundleImport, execute bool) (*BundleSummary, error) {
	database := r.db.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard})
	query := func() *gorm.DB {
		if execute {
			return database.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		return database
	}
	secretValues := req.SecretValues
	localSecretValues := req.LocalSecretValues
	req.SecretValues = nil
	req.LocalSecretValues = nil

	nonEmptySharedSecrets := make(map[string]string)
	for key, val := range secretValues {
		if val != "" {
			nonEmptySharedSecrets[key] = val
		}
	}
	if len(nonEmptySharedSecrets) > 0 && req.ClusterID == 0 {
		return nil, errInvalidBundle
	}

	var targetCluster *clusterapp.Cluster
	var clusterUpdatedAt time.Time
	targetEnv := ""
	if req.ClusterID > 0 {
		var c clusterapp.Cluster
		if err := query().First(&c, req.ClusterID).Error; err != nil || c.AutoRegistered || c.IsK8sAppInstance() || c.ConfigScanError != "" {
			return nil, errInvalidBundle
		}
		targetCluster = &c
		clusterUpdatedAt = c.UpdatedAt
		targetEnv = clusterEnvironment(&c)
	}
	if len(nonEmptySharedSecrets) > 0 {
		if targetEnv == "" {
			return nil, errInvalidBundle
		}
		if !canManageSharedVariableEnv(actor, targetEnv) {
			return nil, ErrTaskPermissionDenied
		}
	}

	var existing []*Task
	if err := query().Omit("content").Order("id").Find(&existing).Error; err != nil {
		return nil, err
	}
	var globalVarItems []*GlobalVariable
	if err := query().Find(&globalVarItems).Error; err != nil {
		return nil, err
	}
	available := groupVariables(globalVarItems)
	types := map[string]string{}
	bundleVarByKey := map[string]BundleVariable{}
	for _, v := range req.Bundle.Variables {
		types[v.Key] = v.Type
		bundleVarByKey[v.Key] = v
	}
	uid := uint(actor.UserID)
	byID := map[uint]*Task{}
	for _, t := range existing {
		byID[t.ID] = t
	}
	root := byID[req.ParentID]
	if req.ParentID != 0 && (root == nil || root.NodeType != TaskNodeTypeFolder || !root.CanUserEdit(uid, actor.IsAdmin)) {
		return nil, ErrTaskPermissionDenied
	}
	type sibling struct {
		parent *Task
		name   string
	}
	occupied := map[sibling]*Task{}
	for _, t := range existing {
		var parent *Task
		if t.ParentID != nil {
			parent = byID[*t.ParentID]
		}
		occupied[sibling{parent, strings.ToLower(t.Name)}] = t
	}
	reserved := map[string]bool{}
	for _, e := range req.Bundle.Entries {
		reserved[strings.ToLower(e.Path)] = true
	}
	folders := map[string]*Task{".": root}
	folderPaths := map[string]string{".": "."}
	skippedFolders := map[string]bool{}
	entries := append([]BundleEntry(nil), req.Bundle.Entries...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	conflicts := map[string]bool{}
	summary := &BundleSummary{
		Environment:          targetEnv,
		TargetEnvironment:    targetEnv,
		CanFillProdSecrets:   canManageSharedVariableEnv(actor, "prod"),
		Directories:          []string{},
		NewTasks:             []string{},
		Conflicts:            []string{},
		BundleVariableIssues: BundleVariableIssues{Missing: []string{}, MissingSecrets: []string{}},
	}

	var plannedVarWrites []plannedVariableWrite
	plannedVarSet := map[varEnvKey]bool{}
	if req.ImportVariableValues {
		var importEnvs []string
		if req.ClusterID > 0 {
			if targetEnv != "" {
				importEnvs = []string{targetEnv}
			}
		} else {
			importEnvs = bundleAllowedEnvs
		}
		sortedBundleVars := append([]BundleVariable(nil), req.Bundle.Variables...)
		sort.Slice(sortedBundleVars, func(i, j int) bool { return sortedBundleVars[i].Key < sortedBundleVars[j].Key })
		for _, v := range sortedBundleVars {
			if v.Type != GlobalVariableTypeString || len(v.Values) == 0 || isReservedBuiltinVariableKey(v.Key) {
				continue
			}
			for _, env := range importEnvs {
				val, ok := v.Values[env]
				if !ok || val == "" {
					continue
				}
				if strings.Contains(val, maskedSecretValue) {
					summary.SkippedVariables = append(summary.SkippedVariables, BundleVariableAction{Key: v.Key, Env: env, Reason: "redacted"})
					continue
				}
				g := available[v.Key]
				if g != nil && g.ambiguous {
					summary.SkippedVariables = append(summary.SkippedVariables, BundleVariableAction{Key: v.Key, Env: env, Reason: "ambiguous"})
					continue
				}
				if g != nil && len(g.rows) > 0 && g.rows[0].ValueType != GlobalVariableTypeString {
					summary.SkippedVariables = append(summary.SkippedVariables, BundleVariableAction{Key: v.Key, Env: env, Reason: "type_conflict"})
					continue
				}
				if g != nil && g.values[env] != nil {
					summary.SkippedVariables = append(summary.SkippedVariables, BundleVariableAction{Key: v.Key, Env: env, Reason: "already_exists"})
					continue
				}
				if !canManageSharedVariableEnv(actor, env) {
					summary.SkippedVariables = append(summary.SkippedVariables, BundleVariableAction{Key: v.Key, Env: env, Reason: "prod_admin_only"})
					continue
				}
				plannedVarWrites = append(plannedVarWrites, plannedVariableWrite{
					Key:         v.Key,
					Env:         env,
					Value:       val,
					Description: v.Description,
				})
				plannedVarSet[varEnvKey{key: v.Key, env: env}] = true
				summary.PlannedVariables = append(summary.PlannedVariables, BundleVariableAction{Key: v.Key, Env: env})
			}
		}
	}

	var writes []bundleWrite
	seen := map[string]bool{}
	missingLocalSecrets := map[string]bool{}
	missingLocalTaskMap := map[string]map[string]*Task{}
	var missingLocalSecretItems []BundleLocalSecretItem
	var redactedContentTasks []string
	var importedScheduleTasks []string
	var preservedScheduleTasks []string
	seenOverwriteClusters := map[uint]bool{}
	overwrittenProdTask := false

	mac := hmac.New(sha256.New, []byte(config.Config.App.SessionSecret))
	encoder := json.NewEncoder(mac)
	token := req.Preflight
	req.Preflight = ""
	req.Confirm = false
	if err := encoder.Encode([]any{"task-bundle-v2", uid, req, clusterUpdatedAt, targetEnv, root}); err != nil {
		return nil, errInvalidBundle
	}
	renameEntry := func(parent *Task, parentLogicalPath, origName string) (string, sibling) {
		for n := 1; ; n++ {
			suffix := fmt.Sprintf("_%d", n)
			base := []rune(origName)
			if len(base)+len(suffix) > 120 {
				base = base[:120-len(suffix)]
			}
			name := string(base) + suffix
			candidateKey := sibling{parent, strings.ToLower(name)}
			if occupied[candidateKey] == nil && !reserved[strings.ToLower(path.Join(parentLogicalPath, name))] {
				return name, candidateKey
			}
		}
	}
	for _, e := range entries {
		parentKey := path.Dir(e.Path)
		if skippedFolders[parentKey] {
			if e.NodeType == TaskNodeTypeFolder {
				skippedFolders[e.Path] = true
			} else {
				summary.Conflicts = append(summary.Conflicts, e.Path)
				summary.Skipped++
			}
			continue
		}
		parent := folders[parentKey]
		if parent == nil && e.NodeType == TaskNodeTypeFile {
			return nil, ErrRootFileNotAllowed
		}
		actualParentPath := folderPaths[parentKey]
		key := sibling{parent, strings.ToLower(e.Name)}
		old := occupied[key]
		if old != nil {
			if old.ID == 0 {
				return nil, errBundleConflict
			}
			if !old.CanUserView(uid, actor.IsAdmin) {
				return nil, ErrTaskPermissionDenied
			}
			if old.NodeType != e.NodeType {
				if err := encoder.Encode(old); err != nil {
					return nil, errInvalidBundle
				}
				summary.Conflicts = append(summary.Conflicts, e.Path)
				switch req.Conflict {
				case "skip":
					if e.NodeType == TaskNodeTypeFolder {
						skippedFolders[e.Path] = true
					} else {
						summary.Skipped++
					}
					continue
				case "rename":
					e.Name, key = renameEntry(parent, parentKey, e.Name)
					old = nil
				default:
					return nil, errBundleConflict
				}
			} else {
				if req.Conflict == "overwrite" && e.NodeType == TaskNodeTypeFile {
					if err := query().First(old, old.ID).Error; err != nil {
						return nil, err
					}
				}
				if err := encoder.Encode(old); err != nil {
					return nil, errInvalidBundle
				}
				if e.NodeType == TaskNodeTypeFolder {
					if !old.CanUserEdit(uid, actor.IsAdmin) {
						return nil, ErrTaskPermissionDenied
					}
					folders[e.Path] = old
					folderPaths[e.Path] = path.Join(actualParentPath, old.Name)
					continue
				}
				summary.Conflicts = append(summary.Conflicts, e.Path)
				switch req.Conflict {
				case "skip":
					summary.Skipped++
					continue
				case "overwrite":
					if !old.CanUserEdit(uid, actor.IsAdmin) || old.Status == TaskStatusArchived {
						return nil, ErrTaskPermissionDenied
					}
					summary.Overwritten++
				case "rename":
					e.Name, key = renameEntry(parent, parentKey, e.Name)
					old = nil
				}
			}
		}
		definition := portableValue(map[string]any(e.Definition), false, nil).(map[string]any)
		task := &Task{Name: e.Name, Description: e.Description, NodeType: e.NodeType, Definition: definition, CreatedBy: uid, Status: TaskStatusDraft}
		task.Definition["access_level"] = string(TaskAccessLevelPrivate)
		var origDef JSONMap
		if old != nil {
			origDef = old.Definition
			task.ID = old.ID
			task.CreatedBy = old.CreatedBy
			task.CreatedAt = old.CreatedAt
			task.CurrentVersion = old.CurrentVersion
			task.SortOrder = old.SortOrder
			task.Definition = preserveTaskPermissionFields(origDef, task.Definition)
		}
		actualPath := path.Join(actualParentPath, e.Name)
		if e.NodeType == TaskNodeTypeFolder {
			folders[e.Path] = task
			folderPaths[e.Path] = actualPath
			summary.Directories = append(summary.Directories, actualPath)
			summary.DirectoryCount++
		} else {
			if old != nil && !seenOverwriteClusters[old.ClusterID] {
				summary.OverwriteClusterIDs = append(summary.OverwriteClusterIDs, old.ClusterID)
				oldEnv := ""
				if old.ClusterID > 0 {
					var oldCluster clusterapp.Cluster
					if err := query().Select("id", "environment").First(&oldCluster, old.ClusterID).Error; err == nil {
						oldEnv = clusterEnvironment(&oldCluster)
					}
				}
				seenOverwriteClusters[old.ClusterID] = true
				overwrittenProdTask = overwrittenProdTask || productionEnvironment(oldEnv)
			}
			if targetCluster != nil {
				task.ClusterID = targetCluster.ID
				task.EngineVersion = targetCluster.Version
			} else if old != nil {
				task.ClusterID = old.ClusterID
				task.EngineVersion = old.EngineVersion
			} else {
				task.ClusterID = 0
				task.EngineVersion = ""
			}
			task.Content = db.ScriptText(e.Content)
			task.Mode = e.Mode
			task.ContentFormat = e.ContentFormat
			task.JobName = e.JobName
			if rawMode, ok := task.Definition["execution_mode"].(string); ok && strings.EqualFold(strings.TrimSpace(rawMode), "local") {
				task.Definition["execution_mode"] = "cluster"
				summary.NormalizedExecutionModes = append(summary.NormalizedExecutionModes, actualPath)
			}
			if targetCluster != nil && !targetCluster.IsK8sAppTemplate() {
				switch k8sApp := task.Definition["k8s_application"].(type) {
				case map[string]any:
					if len(k8sApp) > 0 {
						delete(task.Definition, "k8s_application")
						summary.DroppedK8sOverrides = append(summary.DroppedK8sOverrides, actualPath)
					}
				case JSONMap:
					if len(k8sApp) > 0 {
						delete(task.Definition, "k8s_application")
						summary.DroppedK8sOverrides = append(summary.DroppedK8sOverrides, actualPath)
					}
				}
			}
			if taskHasRedactedContent(task.Content.String(), task.Definition) {
				redactedContentTasks = append(redactedContentTasks, actualPath)
			}
			var scheduleAction string
			task.Definition, scheduleAction = applyImportedTaskSchedule(origDef, task.Definition, e.Schedule)
			switch scheduleAction {
			case "imported":
				importedScheduleTasks = append(importedScheduleTasks, actualPath)
			case "preserved":
				preservedScheduleTasks = append(preservedScheduleTasks, actualPath)
			}
			for _, secretKey := range reconcileImportedLocalSecrets(origDef, task.Definition) {
				missingLocalSecrets[secretKey] = true
				missingLocalSecretItems = append(missingLocalSecretItems, BundleLocalSecretItem{
					TaskPath: actualPath,
					Key:      secretKey,
				})
				if missingLocalTaskMap[actualPath] == nil {
					missingLocalTaskMap[actualPath] = map[string]*Task{}
				}
				missingLocalTaskMap[actualPath][secretKey] = task
			}
			if old == nil {
				summary.NewTasks = append(summary.NewTasks, actualPath)
				summary.Created++
			}
			for _, key := range localConflicts(task.Definition, available) {
				if !conflicts[key] {
					summary.LocalConflicts = append(summary.LocalConflicts, key)
					conflicts[key] = true
				}
			}
			for _, ref := range e.References {
				if seen[ref] {
					continue
				}
				seen[ref] = true
				if targetCluster != nil {
					if types[ref] == GlobalVariableTypeString && plannedVarSet[varEnvKey{key: ref, env: targetEnv}] {
						continue
					}
					summary.checkReference(ref, summary.Environment, types[ref], available[ref])
				} else if g := available[ref]; g != nil && g.ambiguous {
					summary.Ambiguous = append(summary.Ambiguous, ref)
				}
			}
		}
		occupied[key] = task
		writes = append(writes, bundleWrite{task, parent})
	}
	if len(redactedContentTasks) > 0 {
		sort.Strings(redactedContentTasks)
		summary.RedactedContentTasks = redactedContentTasks
	}
	if len(importedScheduleTasks) > 0 {
		sort.Strings(importedScheduleTasks)
		summary.ImportedScheduleTasks = importedScheduleTasks
	}
	if len(preservedScheduleTasks) > 0 {
		sort.Strings(preservedScheduleTasks)
		summary.PreservedScheduleTasks = preservedScheduleTasks
	}
	if len(missingLocalSecrets) > 0 {
		summary.MissingLocalSecrets = make([]string, 0, len(missingLocalSecrets))
		for secretKey := range missingLocalSecrets {
			summary.MissingLocalSecrets = append(summary.MissingLocalSecrets, secretKey)
		}
		sort.Strings(summary.MissingLocalSecrets)
	}
	if len(missingLocalSecretItems) > 0 {
		sortLocalSecretItems(missingLocalSecretItems)
		summary.MissingLocalSecretItems = missingLocalSecretItems
	}
	if targetCluster == nil && len(seen) > 0 {
		refKeys := make([]string, 0, len(seen))
		for ref := range seen {
			refKeys = append(refKeys, ref)
		}
		sort.Strings(refKeys)
		readiness := make([]SharedVariableReadiness, 0, len(refKeys))
		for _, ref := range refKeys {
			g := available[ref]
			varType := types[ref]
			if varType == "" {
				varType = GlobalVariableTypeString
			}
			if g != nil {
				for _, row := range g.rows {
					if row.ValueType == GlobalVariableTypeSecret {
						varType = GlobalVariableTypeSecret
						break
					}
				}
			}
			availableEnvs := []string{}
			bundledEnvs := []string{}
			missingEnvs := []string{}
			bv := bundleVarByKey[ref]
			for _, env := range bundleAllowedEnvs {
				hasAvailable := false
				if g != nil && !g.ambiguous {
					if row := g.values[env]; row != nil {
						if row.ValueType == GlobalVariableTypeSecret {
							if _, err := secretbox.Decrypt(row.Value); err == nil {
								hasAvailable = true
							}
						} else {
							hasAvailable = true
						}
					}
				}
				if hasAvailable {
					availableEnvs = append(availableEnvs, env)
				}
				if bv.Type == GlobalVariableTypeString && bv.Values[env] != "" && !strings.Contains(bv.Values[env], maskedSecretValue) {
					bundledEnvs = append(bundledEnvs, env)
				}
				if !hasAvailable && !plannedVarSet[varEnvKey{key: ref, env: env}] {
					missingEnvs = append(missingEnvs, env)
				}
			}
			readiness = append(readiness, SharedVariableReadiness{
				Key:           ref,
				Type:          varType,
				AvailableEnvs: availableEnvs,
				BundledEnvs:   bundledEnvs,
				MissingEnvs:   missingEnvs,
			})
		}
		summary.SharedVariableReadiness = readiness
	}
	summary.ProdOverwriteWarning = (productionEnvironment(targetEnv) && summary.Overwritten > 0) || overwrittenProdTask
	if err := encoder.Encode(summary); err != nil {
		return nil, errInvalidBundle
	}
	digest := hex.EncodeToString(mac.Sum(nil))
	if !execute {
		summary.Preflight = digest
		return summary, nil
	}
	if !hmac.Equal([]byte(digest), []byte(token)) {
		return nil, errBundleChanged
	}
	tx := NewRepository(database)

	if len(nonEmptySharedSecrets) > 0 {
		missingSecretSet := make(map[string]bool, len(summary.MissingSecrets))
		for _, k := range summary.MissingSecrets {
			missingSecretSet[k] = true
		}
		secretKeys := make([]string, 0, len(nonEmptySharedSecrets))
		for k := range nonEmptySharedSecrets {
			secretKeys = append(secretKeys, k)
		}
		sort.Strings(secretKeys)
		filledSharedSet := make(map[string]bool, len(secretKeys))
		filledShared := make([]string, 0, len(secretKeys))
		for _, key := range secretKeys {
			if !missingSecretSet[key] || isReservedBuiltinVariableKey(key) {
				return nil, errInvalidBundle
			}
			g := available[key]
			var existingRow *GlobalVariable
			if g != nil {
				if g.ambiguous {
					return nil, errInvalidBundle
				}
				if len(g.rows) > 0 && g.rows[0].ValueType != GlobalVariableTypeSecret {
					return nil, errInvalidBundle
				}
				if row := g.values[targetEnv]; row != nil {
					if row.ValueType != GlobalVariableTypeSecret {
						return nil, errInvalidBundle
					}
					if _, err := secretbox.Decrypt(row.Value); err == nil {
						return nil, errInvalidBundle
					}
					existingRow = row
				}
			}
			plaintext := nonEmptySharedSecrets[key]
			if strings.TrimSpace(plaintext) == "" || plaintext == maskedSecretValue {
				return nil, errInvalidBundle
			}
			if err := validateGlobalSecretVariableInput(ctx, plaintext); err != nil {
				return nil, errInvalidBundle
			}
			encrypted, err := secretbox.Encrypt(plaintext)
			if err != nil {
				return nil, err
			}
			if existingRow != nil {
				existingRow.Value = encrypted
				if err := tx.UpdateGlobalVariable(ctx, existingRow); err != nil {
					return nil, err
				}
			} else {
				item := &GlobalVariable{
					Env:         targetEnv,
					Key:         key,
					Value:       encrypted,
					ValueType:   GlobalVariableTypeSecret,
					Description: strings.TrimSpace(bundleVarByKey[key].Description),
					CreatedBy:   uid,
				}
				if err := tx.CreateGlobalVariable(ctx, item); err != nil {
					return nil, err
				}
			}
			filledSharedSet[key] = true
			filledShared = append(filledShared, key)
		}
		remainingSecrets := make([]string, 0, len(summary.MissingSecrets))
		for _, k := range summary.MissingSecrets {
			if !filledSharedSet[k] {
				remainingSecrets = append(remainingSecrets, k)
			}
		}
		summary.MissingSecrets = remainingSecrets
		summary.FilledSharedSecrets = filledShared
	}

	if len(localSecretValues) > 0 {
		type localFill struct {
			taskPath string
			key      string
			value    string
		}
		var fills []localFill
		for taskPath, kv := range localSecretValues {
			for key, val := range kv {
				if val == "" {
					continue
				}
				fills = append(fills, localFill{taskPath: taskPath, key: key, value: val})
			}
		}
		sort.Slice(fills, func(i, j int) bool {
			if fills[i].taskPath != fills[j].taskPath {
				return fills[i].taskPath < fills[j].taskPath
			}
			return fills[i].key < fills[j].key
		})
		if len(fills) > 0 {
			filledLocal := make([]BundleLocalSecretItem, 0, len(fills))
			filledLocalSet := make(map[BundleLocalSecretItem]bool, len(fills))
			for _, fill := range fills {
				if fill.value == maskedSecretValue {
					return nil, errInvalidBundle
				}
				if strings.HasPrefix(fill.value, secretbox.EncryptedPrefix) {
					if _, err := secretbox.Decrypt(fill.value); err != nil {
						return nil, errInvalidBundle
					}
				}
				task := missingLocalTaskMap[fill.taskPath][fill.key]
				if task == nil || !setTaskCustomVariableValue(task.Definition, fill.key, fill.value) {
					return nil, errInvalidBundle
				}
				item := BundleLocalSecretItem{TaskPath: fill.taskPath, Key: fill.key}
				filledLocal = append(filledLocal, item)
				filledLocalSet[item] = true
			}
			remainingItems := make([]BundleLocalSecretItem, 0, len(summary.MissingLocalSecretItems))
			remainingKeySet := map[string]bool{}
			for _, item := range summary.MissingLocalSecretItems {
				if !filledLocalSet[item] {
					remainingItems = append(remainingItems, item)
					remainingKeySet[item.Key] = true
				}
			}
			summary.MissingLocalSecretItems = remainingItems
			if len(remainingKeySet) == 0 {
				summary.MissingLocalSecrets = nil
			} else {
				remainingKeys := make([]string, 0, len(remainingKeySet))
				for k := range remainingKeySet {
					remainingKeys = append(remainingKeys, k)
				}
				sort.Strings(remainingKeys)
				summary.MissingLocalSecrets = remainingKeys
			}
			summary.FilledLocalSecrets = filledLocal
		}
	}

	if len(plannedVarWrites) > 0 {
		createdVars := make([]BundleVariableAction, 0, len(plannedVarWrites))
		createdSet := make(map[varEnvKey]bool, len(plannedVarWrites))
		for _, planned := range plannedVarWrites {
			item := &GlobalVariable{
				Env:         planned.Env,
				Key:         planned.Key,
				Value:       planned.Value,
				ValueType:   GlobalVariableTypeString,
				Description: strings.TrimSpace(planned.Description),
				CreatedBy:   uid,
			}
			if err := tx.CreateGlobalVariable(ctx, item); err != nil {
				return nil, err
			}
			createdVars = append(createdVars, BundleVariableAction{Key: planned.Key, Env: planned.Env})
			createdSet[varEnvKey{key: planned.Key, env: planned.Env}] = true
		}
		summary.CreatedVariables = createdVars
		for i := range summary.SharedVariableReadiness {
			item := &summary.SharedVariableReadiness[i]
			availSet := make(map[string]bool, len(item.AvailableEnvs))
			for _, env := range item.AvailableEnvs {
				availSet[env] = true
			}
			changed := false
			for _, env := range bundleAllowedEnvs {
				if createdSet[varEnvKey{key: item.Key, env: env}] && !availSet[env] {
					availSet[env] = true
					changed = true
				}
			}
			if changed {
				nextAvail := make([]string, 0, len(bundleAllowedEnvs))
				for _, env := range bundleAllowedEnvs {
					if availSet[env] {
						nextAvail = append(nextAvail, env)
					}
				}
				item.AvailableEnvs = nextAvail
			}
		}
	}

	for _, w := range writes {
		t := w.task
		if w.parent != nil {
			t.ParentID = &w.parent.ID
		}
		if t.ID == 0 {
			if err := tx.CreateTask(ctx, t); err != nil {
				return nil, err
			}
		} else {
			version := taskSnapshot(t, "Task bundle import", uid)
			version.Draft = true
			if err := tx.CreateTaskVersion(ctx, version); err != nil {
				return nil, err
			}
			t.CurrentVersion = version.Version
			if err := tx.UpdateTask(ctx, t); err != nil {
				return nil, err
			}
		}
		if t.NodeType == TaskNodeTypeFile && summary.FirstTaskID == 0 {
			summary.FirstTaskID = t.ID
		}
	}
	return summary, nil
}
