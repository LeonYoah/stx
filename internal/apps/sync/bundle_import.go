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
	Environment          string   `json:"environment"`
	TargetEnvironment    string   `json:"target_environment"`
	ProdOverwriteWarning bool     `json:"prod_overwrite_warning"`
	Directories          []string `json:"directories"`
	NewTasks             []string `json:"new_tasks"`
	Conflicts            []string `json:"conflicts"`
	DirectoryCount       int      `json:"directory_count"`
	Created              int      `json:"created"`
	Overwritten          int      `json:"overwritten"`
	Skipped              int      `json:"skipped"`
	Preflight            string   `json:"preflight,omitempty"`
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
		if old != nil {
			task.ID = old.ID
			task.CreatedBy = old.CreatedBy
			task.CreatedAt = old.CreatedAt
			task.CurrentVersion = old.CurrentVersion
			task.SortOrder = old.SortOrder
			task.Definition = preserveTaskPermissionFields(old.Definition, task.Definition)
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
