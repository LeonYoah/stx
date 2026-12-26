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

	"github.com/LeonYoah/stx/internal/apps/audit"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type BundleImport struct {
	Bundle    *TaskBundle `json:"bundle"`
	ClusterID uint        `json:"cluster_id"`
	ParentID  uint        `json:"parent_id,omitempty"`
	Conflict  string      `json:"conflict"`
	Preflight string      `json:"preflight,omitempty"`
	Confirm   bool        `json:"confirm,omitempty"`
}

type BundleVariableIssues struct {
	UnsetEnvironment []string `json:"unset_environment,omitempty"`
	LocalConflicts   []string `json:"local_conflicts,omitempty"`
	Ambiguous        []string `json:"ambiguous,omitempty"`
	Missing          []string `json:"missing"`
	MissingSecrets   []string `json:"missing_secrets"`
}

type BundleSummary struct {
	BundleVariableIssues
	Environment              string   `json:"environment"`
	TargetEnvironment        string   `json:"target_environment"`
	ProdOverwriteWarning     bool     `json:"prod_overwrite_warning"`
	Directories              []string `json:"directories"`
	NewTasks                 []string `json:"new_tasks"`
	Conflicts                []string `json:"conflicts"`
	NormalizedExecutionModes []string `json:"normalized_execution_modes,omitempty"`
	DroppedK8sOverrides      []string `json:"dropped_k8s_overrides,omitempty"`
	MissingLocalSecrets      []string `json:"missing_local_secrets,omitempty"`
	DirectoryCount           int      `json:"directory_count"`
	Created                  int      `json:"created"`
	Overwritten              int      `json:"overwritten"`
	Skipped                  int      `json:"skipped"`
	Preflight                string   `json:"preflight,omitempty"`
}

func preserveTaskScheduleFields(original, updated JSONMap) JSONMap {
	if updated == nil {
		updated = JSONMap{}
	}
	cfg, err := parseTaskSchedule(original)
	if err == nil && cfg != nil && strings.TrimSpace(cfg.CronExpr) != "" {
		updated["schedule"] = JSONMap{
			"enabled":   false,
			"cron_expr": cfg.CronExpr,
			"timezone":  cfg.Timezone,
		}
	}
	return updated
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

func (s *Service) ImportBundle(ctx context.Context, actor executionapp.Actor, req BundleImport, execute bool) (*BundleSummary, error) {
	if actor.UserID == 0 && !actor.IsAdmin {
		return nil, ErrTaskPermissionDenied
	}
	if req.ClusterID == 0 || req.Conflict != "skip" && req.Conflict != "rename" && req.Conflict != "overwrite" {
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
	var c clusterapp.Cluster
	if err := query().First(&c, req.ClusterID).Error; err != nil || c.AutoRegistered || c.IsK8sAppInstance() || c.ConfigScanError != "" {
		return nil, errInvalidBundle
	}
	var existing []*Task
	if err := query().Omit("content").Order("id").Find(&existing).Error; err != nil {
		return nil, err
	}
	available, err := NewRepository(database).variableGroups(ctx)
	if err != nil {
		return nil, err
	}
	types := map[string]string{}
	for _, v := range req.Bundle.Variables {
		types[v.Key] = v.Type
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
	targetEnv := clusterEnvironment(&c)
	summary := &BundleSummary{
		Environment:          targetEnv,
		TargetEnvironment:    targetEnv,
		Directories:          []string{},
		NewTasks:             []string{},
		Conflicts:            []string{},
		BundleVariableIssues: BundleVariableIssues{Missing: []string{}, MissingSecrets: []string{}},
	}
	var writes []bundleWrite
	seen := map[string]bool{}
	missingLocalSecrets := map[string]bool{}
	mac := hmac.New(sha256.New, []byte(config.Config.App.SessionSecret))
	encoder := json.NewEncoder(mac)
	token := req.Preflight
	req.Preflight = ""
	req.Confirm = false
	if err := encoder.Encode([]any{"task-bundle-v1", uid, req, c.UpdatedAt, targetEnv, root}); err != nil {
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
			task.ClusterID = c.ID
			task.EngineVersion = c.Version
			task.Content = db.ScriptText(e.Content)
			task.Mode = e.Mode
			task.ContentFormat = e.ContentFormat
			task.JobName = e.JobName
			if rawMode, ok := task.Definition["execution_mode"].(string); ok && strings.EqualFold(strings.TrimSpace(rawMode), "local") {
				task.Definition["execution_mode"] = "cluster"
				summary.NormalizedExecutionModes = append(summary.NormalizedExecutionModes, actualPath)
			}
			if !c.IsK8sAppTemplate() {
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
			if old != nil {
				task.Definition = preserveTaskScheduleFields(origDef, task.Definition)
			}
			for _, secretKey := range reconcileImportedLocalSecrets(origDef, task.Definition) {
				missingLocalSecrets[secretKey] = true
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
				summary.checkReference(ref, summary.Environment, types[ref], available[ref])
			}
		}
		occupied[key] = task
		writes = append(writes, bundleWrite{task, parent})
	}
	if len(missingLocalSecrets) > 0 {
		summary.MissingLocalSecrets = make([]string, 0, len(missingLocalSecrets))
		for secretKey := range missingLocalSecrets {
			summary.MissingLocalSecrets = append(summary.MissingLocalSecrets, secretKey)
		}
		sort.Strings(summary.MissingLocalSecrets)
	}
	summary.ProdOverwriteWarning = productionEnvironment(targetEnv) && summary.Overwritten > 0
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
	for _, w := range writes {
		t := w.task
		if w.parent != nil {
			t.ParentID = &w.parent.ID
		}
		if t.ID == 0 {
			if err := tx.CreateTask(ctx, t); err != nil {
				return nil, err
			}
			continue
		}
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
	return summary, nil
}
