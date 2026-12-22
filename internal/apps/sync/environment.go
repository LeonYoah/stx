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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
)

var ErrProductionPublishRequired = errors.New("PRODUCTION_PUBLISH_REQUIRED: publish the current task first and submit without a draft")

func normalizeEnvironment(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

func validEnvironment(v string) bool {
	return v == "" || utf8.RuneCountInString(v) <= 64 && safeTaskNamePattern.MatchString(v)
}

func clusterEnvironment(c *clusterapp.Cluster) string {
	if c != nil {
		for _, key := range []string{"env", "environment"} {
			if raw, ok := c.Config[key].(string); ok && strings.TrimSpace(raw) != "" {
				return normalizeEnvironment(raw)
			}
		}
	}
	return ""
}

func productionEnvironment(env string) bool {
	switch env {
	case "prod", "production", "prd", "生产", "生产环境":
		return true
	}
	return false
}

func (s *Service) targetEnvironment(ctx context.Context, id uint) (string, error) {
	if id == 0 {
		return "", nil
	}
	if s.appClusterProvider == nil {
		return clusterEnvironment(s.getClusterByID(ctx, id)), nil
	}
	c, err := s.appClusterProvider.Get(ctx, id)
	if err != nil || c == nil || c.ConfigScanError != "" {
		return "", clusterapp.ErrClusterNotFound
	}
	return clusterEnvironment(c), nil
}

func (r *Repository) effectiveVariables(ctx context.Context, env string) (map[string]*GlobalVariable, error) {
	var items []*GlobalVariable
	if err := r.db.WithContext(ctx).Where("env IN ?", []string{"", env}).Find(&items).Error; err != nil {
		return nil, err
	}
	result := map[string]*GlobalVariable{}
	for _, v := range items {
		if v.Env == env || v.Env == "" && result[v.Key] == nil {
			result[v.Key] = v
		}
	}
	return result, nil
}

func publishedContentMatches(task, published *Task) bool {
	if task.Status != TaskStatusPublished || published == nil || task.CurrentVersion != published.CurrentVersion {
		return false
	}
	clean := func(t *Task) JSONMap { return preserveTaskPermissionFields(nil, cloneJSONMap(t.Definition)) }
	return task.ClusterID == published.ClusterID && task.Name == published.Name && task.Description == published.Description && task.EngineVersion == published.EngineVersion && task.Mode == published.Mode && task.ContentFormat == published.ContentFormat && task.Content == published.Content && task.JobName == published.JobName && reflect.DeepEqual(clean(task), clean(published))
}

func (s *Service) requirePublishedProduction(ctx context.Context, current, target *Task, draft bool) error {
	env, err := s.targetEnvironment(ctx, target.ClusterID)
	if err != nil {
		return err
	}
	if !productionEnvironment(env) {
		return nil
	}
	if draft || !publishedContentMatches(current, target) {
		return ErrProductionPublishRequired
	}
	return nil
}

func maskValues(values []string) *strings.Replacer {
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	var args []string
	for _, v := range values {
		if v == "" {
			continue
		}
		args = append(args, v, maskedSecretValue)
		encoded, _ := json.Marshal(v)
		escaped := string(encoded[1 : len(encoded)-1])
		if escaped != v {
			args = append(args, escaped, maskedSecretValue)
		}
	}
	return strings.NewReplacer(args...)
}

func (t *Task) maskRuntime(value string) string {
	if t.runtimeMask == nil {
		return value
	}
	return t.runtimeMask.Replace(value)
}

type safeRuntimeError struct {
	message string
	cause   error
}

func (e safeRuntimeError) Error() string { return e.message }
func (e safeRuntimeError) Unwrap() error { return e.cause }

func (t *Task) maskRuntimeError(err error) error {
	if err == nil || t.runtimeMask == nil {
		return err
	}
	if message := t.maskRuntime(err.Error()); message != err.Error() {
		return safeRuntimeError{message, err}
	}
	return err
}

func (t *Task) maskRuntimeFields(value any) any {
	switch v := value.(type) {
	case string:
		return t.maskRuntime(v)
	case map[string]any:
		for k, item := range v {
			v[k] = t.maskRuntimeFields(item)
		}
	case []any:
		for i, item := range v {
			v[i] = t.maskRuntimeFields(item)
		}
	}
	return value
}

func maskConfigResponse[T any](task *Task, result *T) (*T, error) {
	if result == nil || task.runtimeMask == nil {
		return result, nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, ErrPreviewPayloadInvalid
	}
	var data any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&data) != nil {
		return nil, ErrPreviewPayloadInvalid
	}
	raw, err = json.Marshal(task.maskRuntimeFields(data))
	var masked T
	if err != nil || json.Unmarshal(raw, &masked) != nil {
		return nil, ErrPreviewPayloadInvalid
	}
	return &masked, nil
}

func (t *Task) maskConfigEvents(onEvent func(ConfigToolStreamEvent)) func(ConfigToolStreamEvent) {
	if onEvent == nil || t.runtimeMask == nil {
		return onEvent
	}
	return func(event ConfigToolStreamEvent) {
		if masked, err := maskConfigResponse(t, &event); err == nil {
			onEvent(*masked)
		}
	}
}
