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
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LeonYoah/stx/internal/apps/audit"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"github.com/LeonYoah/stx/internal/version"
)

const (
	bundleMaxBytes             = 32 << 20
	bundleRequestHeadroomBytes = 1 << 20
	bundleMaxItems             = 1000
	minBundleSecretScrubLen    = 8
)

var (
	errInvalidBundle      = errors.New("invalid task bundle, path or target")
	errBundleLimit        = errors.New("task bundle exceeds 32 MiB, 1000 entries or 1000 variables")
	errBundleChanged      = errors.New("preflight expired or target changed; run preflight again")
	errBundleConflict     = errors.New("task bundle entry conflicts with an existing node of a different type")
	encryptedTokenPattern = regexp.MustCompile(`enc:v1:[A-Za-z0-9+/=_-]+`)
	envNameCamelPattern   = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

type TaskBundle struct {
	SchemaVersion        int              `json:"schema_version"`
	ExportedAt           time.Time        `json:"exported_at"`
	SourceVersion        string           `json:"source_version"`
	ValuesOmitted        bool             `json:"variable_values_omitted"`
	Entries              []BundleEntry    `json:"entries"`
	Variables            []BundleVariable `json:"variables"`
	RedactedContentTasks []string         `json:"redacted_content_tasks,omitempty"`
}

type BundleSchedule struct {
	CronExpr string `json:"cron_expr"`
	Timezone string `json:"timezone,omitempty"`
}

type BundleEntry struct {
	Path          string                `json:"path"`
	Name          string                `json:"name"`
	Description   string                `json:"description,omitempty"`
	NodeType      TaskNodeType          `json:"node_type"`
	Mode          TaskMode              `json:"mode,omitempty"`
	ContentFormat ContentFormat         `json:"content_format,omitempty"`
	Content       string                `json:"content,omitempty"`
	JobName       string                `json:"job_name,omitempty"`
	Definition    JSONMap               `json:"definition,omitempty"`
	Schedule      *BundleSchedule       `json:"schedule,omitempty"`
	References    []string              `json:"references,omitempty"`
	SourceIssues  *BundleVariableIssues `json:"source_issues,omitempty"`
}

type BundleVariable struct {
	Key         string            `json:"key"`
	Type        string            `json:"type"`
	Description string            `json:"description"`
	Values      map[string]string `json:"values,omitempty"`
}

type BundleSelection struct {
	IDs                   []uint `json:"ids"`
	All                   bool   `json:"all"`
	IncludeVariableValues bool   `json:"include_variable_values,omitempty"`
}

func staticReferences(e BundleEntry) []string {
	raw, _ := json.Marshal(e.Definition)
	return filterValidBundleVariableRefs(e.Content+"\n"+e.JobName+"\n"+string(raw), extractDefinitionVariables(e.Definition, "custom_variables"))
}

func filterValidBundleVariableRefs(text string, locals map[string]string) []string {
	_, refs := replaceTemplateVariablesWithTrack(text, locals, &taskVariableRuntime{ReferenceTime: time.Now()})
	if len(refs) == 0 {
		return nil
	}
	valid := make([]string, 0, len(refs))
	for _, ref := range refs {
		key, err := normalizeGlobalVariableKey(ref)
		if err != nil || key != ref || utf8.RuneCountInString(key) > 120 {
			continue
		}
		valid = append(valid, key)
	}
	if len(valid) == 0 {
		return nil
	}
	return valid
}

func taskRawReferences(t *Task) []string {
	if t == nil {
		return nil
	}
	raw, _ := json.Marshal(t.Definition)
	return filterValidBundleVariableRefs(t.Content.String()+"\n"+t.JobName+"\n"+string(raw), extractDefinitionVariables(t.Definition, "custom_variables"))
}

func scrubEncryptedCiphertext(text string) string {
	if !strings.Contains(text, secretbox.EncryptedPrefix) {
		return text
	}
	return encryptedTokenPattern.ReplaceAllString(text, maskedSecretValue)
}

func scrubPlaintextPreservingPlaceholders(text string, scrub *strings.Replacer) string {
	text = scrubEncryptedCiphertext(text)
	if scrub == nil || text == "" {
		return text
	}
	matches := platformVariablePattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return scrub.Replace(text)
	}
	var out strings.Builder
	out.Grow(len(text))
	last := 0
	for _, loc := range matches {
		if loc[0] > last {
			out.WriteString(scrub.Replace(text[last:loc[0]]))
		}
		out.WriteString(text[loc[0]:loc[1]])
		last = loc[1]
	}
	if last < len(text) {
		out.WriteString(scrub.Replace(text[last:]))
	}
	return out.String()
}

func scrubJSONValueLeaves(value any, scrub *strings.Replacer) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = scrubJSONValueLeaves(item, scrub)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = scrubJSONValueLeaves(item, scrub)
		}
		return out
	case string:
		return scrubPlaintextPreservingPlaceholders(v, scrub)
	default:
		return value
	}
}

func sanitizeBundleTaskContent(format ContentFormat, raw string, scrub *strings.Replacer) string {
	redacted := audit.RedactText(raw)
	if format == ContentFormatJSON && strings.TrimSpace(redacted) != "" && json.Valid([]byte(redacted)) {
		var decoded any
		if err := json.Unmarshal([]byte(redacted), &decoded); err == nil {
			cleaned := scrubJSONValueLeaves(decoded, scrub)
			if encoded, err := json.Marshal(cleaned); err == nil {
				return string(encoded)
			}
		}
	}
	return scrubPlaintextPreservingPlaceholders(redacted, scrub)
}

func isSensitiveK8sEnvName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	if audit.IsSensitiveKey(trimmed) {
		return true
	}
	normalized := envNameCamelPattern.ReplaceAllString(trimmed, `${1}_${2}`)
	upper := strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(normalized))
	for _, substr := range []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "CREDENTIAL", "PASSPHRASE"} {
		if strings.Contains(upper, substr) {
			return true
		}
	}
	for _, part := range strings.Split(upper, "_") {
		switch part {
		case "KEY", "PASS", "PWD", "APIKEY", "ACCESSKEY", "SECRETKEY", "AUTHORIZATION", "COOKIE":
			return true
		}
	}
	return false
}

type portableCleaner struct {
	scrub    *strings.Replacer
	redacted bool
}

func portableValue(value any, inSink bool, scrub *strings.Replacer) any {
	cleaner := &portableCleaner{scrub: scrub}
	return cleaner.clean(value, inSink, false)
}

func (c *portableCleaner) cleanK8sEnvList(items []any) []any {
	result := make([]any, 0, len(items))
	for _, item := range items {
		var entry map[string]any
		switch typed := item.(type) {
		case map[string]any:
			entry = typed
		case JSONMap:
			entry = map[string]any(typed)
		default:
			if cleaned := c.clean(item, false, false); cleaned != nil {
				result = append(result, cleaned)
			}
			continue
		}
		envName, _ := entry["name"].(string)
		sensitive := isSensitiveK8sEnvName(envName)
		out := make(map[string]any, len(entry))
		for k, x := range entry {
			lk := strings.ToLower(k)
			if strings.Contains(k, secretbox.EncryptedPrefix) {
				continue
			}
			if sensitive && lk == "value" {
				if str, ok := x.(string); ok {
					if str == "" || audit.IsVariablePlaceholder(str) {
						out[k] = str
					} else {
						out[k] = maskedSecretValue
						c.redacted = true
					}
					continue
				}
				if x != nil {
					out[k] = maskedSecretValue
					c.redacted = true
					continue
				}
			}
			if cleaned := c.clean(x, false, false); cleaned != nil {
				out[k] = cleaned
			}
		}
		result = append(result, out)
	}
	return result
}

func (c *portableCleaner) clean(value any, inSink, inK8sApp bool) any {
	switch v := value.(type) {
	case JSONMap:
		return c.clean(map[string]any(v), inSink, inK8sApp)
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			key := strings.ToLower(k)
			switch strings.ReplaceAll(key, "_", "") {
			case "id", "parentid", "taskid", "userid", "clusterid", "createdby",
				"updatedby", "ownerid", "owner", "accesslevel", "collaborators", "collaboratorids",
				"ispublic", "status", "history", "versions", "currentversion", "schedule",
				"scheduleenabled", "scheduler", "submitspec", "submittedcontent", "snapshot", "executiontarget",
				"targetnodeid", "targethostid", "targetagentid", "filepath", "configfilepath", "installdir",
				"engineversion", "createdat", "updatedat", "hostid", "nodeid", "agentid",
				"connectionid", "creatorid", "projectid", "operatorid", "versionid", "jobid",
				"platformjobid", "enginejobid", "runtime", "runs", "jobs", "previewcontent",
				"resolvedcontent", "lasteditorid", "lastmodifiedby", "publishedby", "creator", "lastjob",
				"runtimerequest", "enabledschedule", "collaboratorusers", "useridlist", "taskversion", "runnerid",
				"publisherid", "lastjobid", "executedby", "executorid", "operatedby", "modifiedby",
				"schedulers", "schedulerbinding", "schedulerbindingid", "scheduleid", "scheduled", "permissions",
				"roles",
				"enginebaseurl", "restapibaseurl", "enginelegacybaseurl", "proxybaseurl",
				"javaproxybaseurl", "configtoolbaseurl", "localnodeid", "previewsinkjar":
				continue
			}
			if strings.HasSuffix(key, "snapshot") || strings.Contains(k, secretbox.EncryptedPrefix) {
				continue
			}
			sink := inSink || key == "preview_http_sink" || key == "http_sink"
			if sink && (key == "headers" || key == "header") {
				continue
			}
			if inK8sApp && key == "env" {
				switch envItems := x.(type) {
				case []any:
					out[k] = c.cleanK8sEnvList(envItems)
					continue
				case []map[string]any:
					anySlice := make([]any, len(envItems))
					for i, item := range envItems {
						anySlice[i] = item
					}
					out[k] = c.cleanK8sEnvList(anySlice)
					continue
				}
			}
			if audit.IsSensitiveKey(k) {
				if str, ok := x.(string); !ok || !audit.IsVariablePlaceholder(str) {
					out[k] = maskedSecretValue
					c.redacted = true
					continue
				}
			}
			if key == "custom_variables" || key == "custom_variable_types" {
				types := extractDefinitionVariables(v, "custom_variable_types")
				fields := map[string]any{}
				for name, text := range extractDefinitionVariables(JSONMap{k: x}, k) {
					if strings.Contains(name, secretbox.EncryptedPrefix) {
						continue
					}
					if key == "custom_variable_types" {
						fields[name] = normalizeGlobalVariableType(text)
					} else if (normalizeGlobalVariableType(types[name]) == GlobalVariableTypeSecret || audit.IsSensitiveKey(name)) && !audit.IsVariablePlaceholder(text) {
						fields[name] = maskedSecretValue
						c.redacted = true
					} else {
						fields[name] = c.clean(text, sink, false)
					}
				}
				out[k] = fields
				continue
			}
			childK8sApp := inK8sApp || key == "k8s_application"
			if cleaned := c.clean(x, sink, childK8sApp); cleaned != nil {
				out[k] = cleaned
			}
		}
		return out
	case []any:
		result := make([]any, 0, len(v))
		for _, x := range v {
			if clean := c.clean(x, inSink, false); clean != nil {
				result = append(result, clean)
			}
		}
		return result
	case string:
		if inSink {
			if controlplaneurl.IsPlatformCallbackPath(v, controlplaneurl.PreviewCollectPath) {
				return nil
			}
			if strings.Contains(v, "://") || strings.HasPrefix(v, "/") || strings.ContainsAny(v, "?#") {
				u, err := url.Parse(v)
				if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
					return nil
				}
			}
		}
		return scrubPlaintextPreservingPlaceholders(audit.RedactText(v), c.scrub)
	default:
		return value
	}
}

var bundleAllowedEnvs = []string{"dev", "test", "prod"}

func isAllowedBundleEnv(env string) bool {
	return env == "dev" || env == "test" || env == "prod"
}

func hasRedactedK8sEnv(definition JSONMap) bool {
	if len(definition) == 0 {
		return false
	}
	var k8sApp map[string]any
	switch raw := definition["k8s_application"].(type) {
	case map[string]any:
		k8sApp = raw
	case JSONMap:
		k8sApp = map[string]any(raw)
	default:
		return false
	}
	if len(k8sApp) == 0 {
		return false
	}
	checkItem := func(entry map[string]any) bool {
		if entry == nil {
			return false
		}
		val, ok := entry["value"].(string)
		return ok && strings.Contains(val, maskedSecretValue)
	}
	switch items := k8sApp["env"].(type) {
	case []any:
		for _, item := range items {
			switch typed := item.(type) {
			case map[string]any:
				if checkItem(typed) {
					return true
				}
			case JSONMap:
				if checkItem(map[string]any(typed)) {
					return true
				}
			}
		}
	case []map[string]any:
		for _, item := range items {
			if checkItem(item) {
				return true
			}
		}
	}
	return false
}

func taskHasRedactedContent(content string, definition JSONMap) bool {
	return strings.Contains(content, maskedSecretValue) || hasRedactedK8sEnv(definition)
}

func bundleVariableMetadata(items []*GlobalVariable) map[string]BundleVariable {
	vars := map[string]BundleVariable{}
	for _, v := range items {
		if _, ok := vars[v.Key]; !ok || v.ValueType == GlobalVariableTypeSecret {
			vars[v.Key] = BundleVariable{Key: v.Key, Type: v.ValueType, Description: v.Description}
		}
	}
	return vars
}

func taskSecretScrubber(items []*GlobalVariable, actor executionapp.Actor, refs []string) *strings.Replacer {
	if len(refs) == 0 || len(items) == 0 {
		return nil
	}
	refSet := make(map[string]bool, len(refs))
	for _, ref := range refs {
		refSet[ref] = true
	}
	var values []string
	for _, v := range items {
		if v == nil || v.ValueType != GlobalVariableTypeSecret || !refSet[v.Key] {
			continue
		}
		if !actor.IsAdmin && (actor.UserID == 0 || v.CreatedBy != uint(actor.UserID)) {
			continue
		}
		plain, err := secretbox.Decrypt(v.Value)
		if err != nil {
			continue
		}
		if len(plain) >= minBundleSecretScrubLen && strings.TrimSpace(plain) != "" {
			values = append(values, plain)
		}
	}
	if len(values) == 0 {
		return nil
	}
	return maskValues(values)
}

func uniqueBundleChildName(baseName string, used map[string]bool) string {
	if !used[strings.ToLower(baseName)] {
		used[strings.ToLower(baseName)] = true
		return baseName
	}
	for n := 1; ; n++ {
		suffix := fmt.Sprintf("_%d", n)
		base := []rune(baseName)
		if len(base)+len(suffix) > 120 {
			base = base[:120-len(suffix)]
		}
		candidate := string(base) + suffix
		if !used[strings.ToLower(candidate)] {
			used[strings.ToLower(candidate)] = true
			return candidate
		}
	}
}

func attachVisibleRootFiles(byID map[uint]*Task, actor executionapp.Actor) {
	uid := uint(actor.UserID)
	visibleRootFiles := make([]*Task, 0)
	visibleRootFolders := make([]*Task, 0)
	usedRootNames := map[string]bool{}
	usedChildrenByFolder := map[uint]map[string]bool{}

	for _, t := range byID {
		if t == nil {
			continue
		}
		if t.ParentID == nil {
			if t.NodeType == TaskNodeTypeFolder {
				visibleRootFolders = append(visibleRootFolders, t)
				usedRootNames[strings.ToLower(t.Name)] = true
			} else if t.NodeType == TaskNodeTypeFile {
				visibleRootFiles = append(visibleRootFiles, t)
			}
			continue
		}
		childNames := usedChildrenByFolder[*t.ParentID]
		if childNames == nil {
			childNames = map[string]bool{}
			usedChildrenByFolder[*t.ParentID] = childNames
		}
		childNames[strings.ToLower(t.Name)] = true
	}
	if len(visibleRootFiles) == 0 {
		return
	}
	sort.Slice(visibleRootFiles, func(i, j int) bool { return visibleRootFiles[i].ID < visibleRootFiles[j].ID })
	sort.Slice(visibleRootFolders, func(i, j int) bool { return visibleRootFolders[i].ID < visibleRootFolders[j].ID })

	var targetFolder *Task
	for _, folder := range visibleRootFolders {
		if folder.CanUserEdit(uid, actor.IsAdmin) {
			targetFolder = folder
			break
		}
	}
	if targetFolder == nil && len(visibleRootFolders) > 0 {
		targetFolder = visibleRootFolders[0]
	}

	var fallbackFolder *Task
	ensureFallbackFolder := func() *Task {
		if fallbackFolder != nil {
			return fallbackFolder
		}
		name := uniqueBundleChildName("workspace", usedRootNames)
		fallbackFolder = &Task{
			ID:            0,
			NodeType:      TaskNodeTypeFolder,
			Name:          name,
			ContentFormat: ContentFormatHOCON,
			Status:        TaskStatusDraft,
		}
		byID[fallbackFolder.ID] = fallbackFolder
		usedChildrenByFolder[fallbackFolder.ID] = map[string]bool{}
		return fallbackFolder
	}

	for _, file := range visibleRootFiles {
		dest := targetFolder
		if dest == nil {
			dest = ensureFallbackFolder()
		} else {
			childNames := usedChildrenByFolder[dest.ID]
			if childNames == nil {
				childNames = map[string]bool{}
				usedChildrenByFolder[dest.ID] = childNames
			}
			if childNames[strings.ToLower(file.Name)] {
				dest = ensureFallbackFolder()
			}
		}
		destChildren := usedChildrenByFolder[dest.ID]
		if destChildren == nil {
			destChildren = map[string]bool{}
			usedChildrenByFolder[dest.ID] = destChildren
		}
		file.Name = uniqueBundleChildName(file.Name, destChildren)
		parentID := dest.ID
		file.ParentID = &parentID
	}
}

func disambiguateCaseVariantSiblings(byID map[uint]*Task) {
	byParent := map[uint][]*Task{}
	var roots []*Task
	for _, t := range byID {
		if t == nil {
			continue
		}
		if t.ParentID == nil {
			roots = append(roots, t)
		} else {
			byParent[*t.ParentID] = append(byParent[*t.ParentID], t)
		}
	}
	dedupe := func(group []*Task) {
		if len(group) <= 1 {
			return
		}
		sort.Slice(group, func(i, j int) bool { return group[i].ID < group[j].ID })
		used := map[string]bool{}
		for _, item := range group {
			item.Name = uniqueBundleChildName(item.Name, used)
		}
	}
	dedupe(roots)
	for _, group := range byParent {
		dedupe(group)
	}
}

func (s *Service) ExportBundle(ctx context.Context, actor executionapp.Actor, sel BundleSelection) (*TaskBundle, error) {
	if actor.UserID == 0 && !actor.IsAdmin {
		return nil, ErrTaskPermissionDenied
	}
	if sel.All == (len(sel.IDs) > 0) || len(sel.IDs) > bundleMaxItems || slices.Contains(sel.IDs, 0) {
		return nil, errInvalidBundle
	}
	tasks, err := s.repo.ListAllTaskMetadata(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[uint]*Task{}
	folders := map[uint]*Task{}
	for _, t := range tasks {
		if t == nil {
			continue
		}
		s.applyTaskDefaults(t)
		if t.NodeType == TaskNodeTypeFolder {
			folders[t.ID] = t
		}
		if t.CanUserView(uint(actor.UserID), actor.IsAdmin) {
			byID[t.ID] = t
		}
	}
	attachVisibleRootFiles(byID, actor)
	for _, t := range byID {
		for parent := t.ParentID; parent != nil && byID[*parent] == nil; {
			folder := folders[*parent]
			if folder == nil {
				return nil, errInvalidBundle
			}
			byID[*parent] = &Task{ID: folder.ID, ParentID: folder.ParentID, NodeType: TaskNodeTypeFolder, Name: folder.Name}
			parent = folder.ParentID
		}
	}
	disambiguateCaseVariantSiblings(byID)
	children := map[uint][]uint{}
	for _, t := range byID {
		if t.ParentID != nil {
			children[*t.ParentID] = append(children[*t.ParentID], t.ID)
		}
	}
	selected := map[uint]bool{}
	queue := sel.IDs
	if sel.All {
		for id := range byID {
			queue = append(queue, id)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if selected[id] {
			continue
		}
		if byID[id] == nil {
			return nil, ErrTaskPermissionDenied
		}
		selected[id] = true
		queue = append(queue, children[id]...)
	}
	if len(selected) > bundleMaxItems {
		return nil, errBundleLimit
	}
	ids := make([]uint, 0, len(selected))
	for id := range selected {
		if byID[id].NodeType == TaskNodeTypeFile {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		var files []*Task
		if err := s.repo.db.WithContext(ctx).Where("id IN ?", ids).Find(&files).Error; err != nil {
			return nil, err
		}
		if len(files) != len(ids) {
			return nil, errInvalidBundle
		}
		for _, f := range files {
			s.applyTaskDefaults(f)
			if !f.CanUserView(uint(actor.UserID), actor.IsAdmin) {
				return nil, ErrTaskPermissionDenied
			}
			if prev := byID[f.ID]; prev != nil {
				if f.ParentID == nil {
					f.ParentID = prev.ParentID
				}
				if prev.Name != "" {
					f.Name = prev.Name
				}
			}
			byID[f.ID] = f
		}
	}
	items, err := s.repo.ListGlobalVariables(ctx)
	if err != nil {
		return nil, err
	}
	vars := bundleVariableMetadata(items)
	groups := groupVariables(items)
	clusterIDs := map[uint]bool{}
	for _, id := range ids {
		if cid := byID[id].ClusterID; cid != 0 {
			clusterIDs[cid] = true
		}
	}
	environments := map[uint]string{}
	if len(clusterIDs) > 0 {
		var targets []clusterapp.Cluster
		var selectedIDs []uint
		for id := range clusterIDs {
			selectedIDs = append(selectedIDs, id)
		}
		if err := s.repo.db.WithContext(ctx).Select("id", "environment").Where("id IN ?", selectedIDs).Find(&targets).Error; err != nil {
			return nil, err
		}
		for _, target := range targets {
			environments[target.ID] = clusterEnvironment(&target)
		}
	}
	b := &TaskBundle{
		SchemaVersion: 1,
		SourceVersion: version.Version,
		ExportedAt:    time.Now().UTC(),
		ValuesOmitted: !sel.IncludeVariableValues,
		Entries:       []BundleEntry{},
		Variables:     []BundleVariable{},
	}
	var redactedContentTasks []string
	paths := map[uint]string{}
	var add func(uint, int) error
	add = func(id uint, depth int) error {
		if depth > 64 {
			return errInvalidBundle
		}
		if _, ok := paths[id]; ok {
			return nil
		}
		t := byID[id]
		if t == nil {
			return ErrTaskPermissionDenied
		}
		p := t.Name
		if t.ParentID != nil {
			if err := add(*t.ParentID, depth+1); err != nil {
				return err
			}
			p = paths[*t.ParentID] + "/" + p
		}
		paths[id] = p
		var scrub *strings.Replacer
		if t.NodeType == TaskNodeTypeFile {
			scrub = taskSecretScrubber(items, actor, taskRawReferences(t))
		}
		e := BundleEntry{
			Path:        p,
			Name:        t.Name,
			NodeType:    t.NodeType,
			Description: scrubPlaintextPreservingPlaceholders(audit.RedactText(t.Description), scrub),
		}
		if t.NodeType == TaskNodeTypeFile {
			cleaner := &portableCleaner{scrub: scrub}
			e.Mode = t.Mode
			e.ContentFormat = t.ContentFormat
			e.JobName = scrubPlaintextPreservingPlaceholders(audit.RedactText(t.JobName), scrub)
			e.Content = sanitizeBundleTaskContent(t.ContentFormat, t.Content.String(), scrub)
			e.Definition = cleaner.clean(map[string]any(t.Definition), false, false).(map[string]any)
			if cfg, err := parseTaskSchedule(t.Definition); err == nil && cfg != nil && strings.TrimSpace(cfg.CronExpr) != "" {
				e.Schedule = &BundleSchedule{
					CronExpr: cfg.CronExpr,
					Timezone: cfg.Timezone,
				}
			}
			if taskHasRedactedContent(e.Content, e.Definition) {
				redactedContentTasks = append(redactedContentTasks, e.Path)
			}
			e.References = staticReferences(e)
			issues := BundleVariableIssues{LocalConflicts: localConflicts(e.Definition, groups)}
			for _, ref := range e.References {
				issues.checkReference(ref, environments[t.ClusterID], vars[ref].Type, groups[ref])
			}
			if len(issues.Missing)+len(issues.MissingSecrets)+len(issues.LocalConflicts) > 0 {
				e.SourceIssues = &issues
			}
		}
		b.Entries = append(b.Entries, e)
		if len(b.Entries) > bundleMaxItems {
			return errBundleLimit
		}
		return nil
	}
	for id := range selected {
		if err := add(id, 1); err != nil {
			return nil, err
		}
	}
	sort.Slice(b.Entries, func(i, j int) bool { return b.Entries[i].Path < b.Entries[j].Path })
	if len(redactedContentTasks) > 0 {
		sort.Strings(redactedContentTasks)
		b.RedactedContentTasks = redactedContentTasks
	}
	seen := map[string]bool{}
	for _, e := range b.Entries {
		for _, k := range e.References {
			if !seen[k] {
				v, ok := vars[k]
				if !ok {
					v = BundleVariable{Key: k, Type: GlobalVariableTypeString}
				}
				v.Description = scrubEncryptedCiphertext(audit.RedactText(v.Description))
				if sel.IncludeVariableValues && v.Type == GlobalVariableTypeString {
					if g := groups[k]; g != nil && !g.ambiguous && len(g.rows) > 0 && g.rows[0].ValueType == GlobalVariableTypeString {
						exportedValues := make(map[string]string)
						for _, env := range bundleAllowedEnvs {
							row := g.values[env]
							if row == nil || row.ValueType != GlobalVariableTypeString {
								continue
							}
							cleaned := scrubEncryptedCiphertext(audit.RedactText(row.Value))
							if cleaned == "" || strings.Contains(cleaned, maskedSecretValue) {
								continue
							}
							exportedValues[env] = cleaned
						}
						if len(exportedValues) > 0 {
							v.Values = exportedValues
						}
					}
				}
				b.Variables = append(b.Variables, v)
				seen[k] = true
			}
		}
	}
	if err := b.validate(); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *TaskBundle) validate() error {
	if b == nil || b.SchemaVersion != 1 || b.ExportedAt.IsZero() || b.SourceVersion == "" || len(b.Entries) == 0 || b.Variables == nil {
		return errInvalidBundle
	}
	if len(b.Entries) > bundleMaxItems || len(b.Variables) > bundleMaxItems || len(b.RedactedContentTasks) > bundleMaxItems {
		return errBundleLimit
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return errInvalidBundle
	}
	if len(raw) > bundleMaxBytes {
		return errBundleLimit
	}
	if strings.Contains(string(raw), secretbox.EncryptedPrefix) {
		return errInvalidBundle
	}
	keys := map[string]bool{}
	for _, v := range b.Variables {
		if _, err := normalizeGlobalVariableKey(v.Key); err != nil || utf8.RuneCountInString(v.Key) > 120 || strings.TrimSpace(v.Key) != v.Key || keys[v.Key] || v.Type != GlobalVariableTypeString && v.Type != GlobalVariableTypeSecret {
			return errInvalidBundle
		}
		if b.ValuesOmitted && len(v.Values) > 0 {
			return errInvalidBundle
		}
		if v.Type == GlobalVariableTypeSecret && len(v.Values) > 0 {
			return errInvalidBundle
		}
		for env := range v.Values {
			if !isAllowedBundleEnv(env) {
				return errInvalidBundle
			}
		}
		keys[v.Key] = true
	}
	paths := map[string]TaskNodeType{}
	folded := map[string]bool{}
	used := map[string]bool{}
	for _, e := range b.Entries {
		if path.Base(e.Path) != e.Name || path.Clean(e.Path) != e.Path || strings.HasPrefix(e.Path, "/") || strings.Count(e.Path, "/") >= 64 || folded[strings.ToLower(e.Path)] {
			return errInvalidBundle
		}
		for _, seg := range strings.Split(e.Path, "/") {
			if _, err := normalizeTaskName(seg); err != nil || strings.TrimSpace(seg) != seg || seg == "." || seg == ".." || utf8.RuneCountInString(seg) > 120 {
				return errInvalidBundle
			}
		}
		folded[strings.ToLower(e.Path)] = true
		paths[e.Path] = e.NodeType
		switch e.NodeType {
		case TaskNodeTypeFolder:
			if e.Content != "" || len(e.Definition) > 0 || e.Schedule != nil || e.Mode != "" || e.ContentFormat != "" || e.JobName != "" || len(e.References) > 0 {
				return errInvalidBundle
			}
		case TaskNodeTypeFile:
			if e.Mode != TaskModeBatch && e.Mode != TaskModeStreaming || e.ContentFormat != ContentFormatJSON && e.ContentFormat != ContentFormatHOCON || e.ContentFormat == ContentFormatJSON && e.Content != "" && !json.Valid([]byte(e.Content)) || utf8.RuneCountInString(e.JobName) > 255 {
				return errInvalidBundle
			}
			if e.Schedule != nil {
				cronExpr := strings.TrimSpace(e.Schedule.CronExpr)
				if cronExpr == "" {
					return errInvalidBundle
				}
				if err := validateTaskScheduleConfig(&taskScheduleConfig{
					Enabled:  false,
					CronExpr: cronExpr,
					Timezone: strings.TrimSpace(e.Schedule.Timezone),
				}); err != nil {
					return errInvalidBundle
				}
			}
			refs := staticReferences(e)
			if len(e.References) != len(refs) {
				return errInvalidBundle
			}
			sort.Strings(e.References)
			for i, k := range refs {
				if !keys[k] || k != e.References[i] {
					return errInvalidBundle
				}
				used[k] = true
			}
			if validateTaskDefinition(e.Definition) != nil {
				return errInvalidBundle
			}
		default:
			return errInvalidBundle
		}
	}
	if len(used) != len(keys) {
		return errInvalidBundle
	}
	for _, e := range b.Entries {
		if parent := path.Dir(e.Path); parent != "." && paths[parent] != TaskNodeTypeFolder {
			return errInvalidBundle
		}
	}
	return nil
}
