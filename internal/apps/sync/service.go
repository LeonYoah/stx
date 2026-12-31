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
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	gosync "sync"
	"sync/atomic"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/schedulex"
	"github.com/LeonYoah/stx/internal/pkg/selfmetrics"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"github.com/LeonYoah/stx/internal/seatunnel"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"go.uber.org/zap"
)

var safeTaskNamePattern = regexp.MustCompile(`^[\p{L}\p{N}._-]+$`)

type Service struct {
	sourceMetadata                      sourceMetadataStore
	sourceIndexSubmitted                chan uint
	repo                                *Repository
	defaultRetentionDays                func(context.Context) (int, error)
	engineClient                        EngineClient
	runtimeResolver                     ClusterRuntimeResolver
	configToolClient                    ConfigToolClient
	configToolResolver                  ConfigToolResolver
	jobIDGenerator                      *JobIDGenerator
	analysesOnce                        gosync.Once
	analyses                            *analysisRegistry
	agentSender                         AgentCommandSender
	executionTargetResolver             ExecutionTargetResolver
	clusterLogProvider                  ClusterLogProvider
	clusterVersionProvider              ClusterVersionProvider
	clusterK8sCallbackProvider          ClusterK8sCallbackProvider
	controlPlaneCallbackBaseURLProvider func(ctx context.Context, isK8s bool) string

	installedPluginProvider InstalledPluginProvider

	clusterDiscoveryProvider ClusterDiscoveryProvider
	external                 externalDiscoveryState
	executionService         *executionapp.Service
	dolphinHTTPClient        *http.Client

	realtime realtimeState

	eventConfigApplier EventReportConfigApplier

	events engineEventState

	reconcile clusterReconcileScheduler

	errorBackfill failedErrorBackfill

	alertReporter syncalert.Reporter
	alertStore    syncalert.TaskPolicyStore

	cdcAlerts cdcDelayAlertState

	appClusterProvider  ApplicationClusterProvider
	appBackends         []ApplicationBackend
	k8sClientManager    *k8s.ClientManager
	taskSubmitLocks     gosync.Map
	previewCollectLocks gosync.Map
	appEndpointProbe    appEndpointProber
	appFastReconcile    appFastReconcileTracker
	activeJobs          activeJobSnapshotState
	jobStatusCache      jobStatusCache
	jobBroadcasterMu    gosync.RWMutex
	jobBroadcaster      JobStatusBroadcaster
	reconcileOwnerOnce  gosync.Once
	reconcileOwnerID    string
	reconcileLeaseNow   func() time.Time
	reconcileLeaseTTL   time.Duration
	submitLimiter       clusterSubmitRateLimiter
	appJobFailureHookMu gosync.RWMutex
	appJobFailureHook   AppJobFailureHook
	resultPreviewMu     gosync.Mutex

	selfMetrics atomic.Pointer[selfmetrics.Metrics]
}

func (s *Service) SetSelfMetrics(m *selfmetrics.Metrics) {
	if s == nil {
		return
	}
	s.selfMetrics.Store(m)
}

func (s *Service) selfMetricsOrNil() *selfmetrics.Metrics {
	if s == nil {
		return nil
	}
	return s.selfMetrics.Load()
}

func (s *Service) observeReconcilerRound(d time.Duration) {
	if m := s.selfMetricsOrNil(); m != nil {
		m.RecordReconcilerRound(d)
	}
}

func (s *Service) observeReconcilerError() {
	if m := s.selfMetricsOrNil(); m != nil {
		m.RecordReconcilerError()
	}
}

func (s *Service) observeReconcilerBackoffDelta(delta int) {
	if m := s.selfMetricsOrNil(); m != nil {
		m.AddReconcilerBackoffClusters(delta)
	}
}

type AppJobFailureHook func(ctx context.Context, templateClusterID uint, ephemeralClusterID uint, jobID uint, applicationID string)

func (s *Service) SetAppJobFailureHook(hook AppJobFailureHook) {
	if s == nil {
		return
	}
	s.appJobFailureHookMu.Lock()
	s.appJobFailureHook = hook
	s.appJobFailureHookMu.Unlock()
}

func (s *Service) notifyAppJobFailure(ctx context.Context, instance *JobInstance) {
	if s == nil || instance == nil {
		return
	}
	s.appJobFailureHookMu.RLock()
	hook := s.appJobFailureHook
	s.appJobFailureHookMu.RUnlock()
	if hook == nil {
		return
	}
	templateClusterID := clusterIDForJob(ctx, s, instance, nil)
	ephemeralClusterID := uintValue(instance.SubmitSpec, submitSpecEphemeralClusterID)
	jobID := instance.ID
	appID := strings.TrimSpace(stringValue(instance.SubmitSpec, submitSpecAppIDKey))
	detached := context.WithoutCancel(ctx)
	go func() {
		hookCtx, cancel := context.WithTimeout(detached, 10*time.Second)
		defer cancel()
		hook(hookCtx, templateClusterID, ephemeralClusterID, jobID, appID)
	}()
}

type ClusterVersionProvider interface {
	GetClusterVersion(ctx context.Context, clusterID uint) (string, error)
}

type ClusterK8sCallbackProvider interface {
	IsKubernetesCluster(ctx context.Context, clusterID uint) bool
	GetK8sSTXCallbackURL(ctx context.Context, clusterID uint) (string, error)
	SetK8sSTXCallbackURL(ctx context.Context, clusterID uint, callbackURL string) error
}

type InstalledPluginProvider interface {
	ListInstalledPluginNames(ctx context.Context, clusterID uint) ([]string, error)
}

const (
	defaultPreviewRowLimit       = 100
	maxPreviewRowLimit           = 10000
	defaultPreviewTimeoutMinutes = 10
	defaultPreviewTTLMinutes     = 24 * 60
)

func NewService(repo *Repository) *Service {
	svc := &Service{
		repo:                 repo,
		jobIDGenerator:       NewJobIDGenerator(),
		sourceIndexSubmitted: make(chan uint, 128),
		jobBroadcaster:       NewInMemoryJobBroadcaster(),
		reconcileOwnerID:     newReconcileOwnerID(),
	}
	if repo != nil {
		repo.SetOnJobMutated(svc.notifyJobStateChanged)
	}
	return svc
}

func (s *Service) notifyJobStateChanged(jobID uint) {
	if s == nil || jobID == 0 {
		return
	}
	s.jobStatusCache.invalidate(jobID)
	if broadcaster := s.jobStatusBroadcaster(); broadcaster != nil {
		broadcaster.Publish(jobID)
	}
}

func (s *Service) SetDolphinHTTPClient(client *http.Client) {
	s.dolphinHTTPClient = client
}

func (s *Service) SetEngineClient(client EngineClient) { s.engineClient = client }

func (s *Service) SetExecutionService(service *executionapp.Service) { s.executionService = service }

func (s *Service) SetRuntimeResolver(resolver ClusterRuntimeResolver) { s.runtimeResolver = resolver }

func (s *Service) SetConfigToolClient(client ConfigToolClient) { s.configToolClient = client }

func (s *Service) SetConfigToolResolver(resolver ConfigToolResolver) { s.configToolResolver = resolver }

func (s *Service) SetInstalledPluginProvider(provider InstalledPluginProvider) {
	s.installedPluginProvider = provider
}

func (s *Service) SetControlPlaneCallbackBaseURLProvider(fn func(ctx context.Context, isK8s bool) string) {
	s.controlPlaneCallbackBaseURLProvider = fn
}

func (s *Service) resolveCallbackBaseURL(ctx context.Context, isK8s bool, override string) string {
	input := controlplaneurl.CallbackBaseInput{
		Override:       override,
		ExternalURL:    config.GetExternalURL(),
		EnvExternalURL: os.Getenv("STX_EXTERNAL_URL"),
	}
	if !isK8s {
		input.PublicURL = config.GetPublicURL()
	}
	if override == "" && s != nil && s.controlPlaneCallbackBaseURLProvider != nil {
		input.PersistedOverride = s.controlPlaneCallbackBaseURLProvider(ctx, isK8s)
	}
	return controlplaneurl.ResolveCallbackBase(input)
}

func (s *Service) classifySubmitError(ctx context.Context, clusterID uint, err error) error {
	classified := classifyEngineSubmitError(err)
	var missing *ConnectorMissingError
	if !errors.As(classified, &missing) {
		return classified
	}
	explicitAbsent := hasExplicitPluginAbsentSignal(err.Error())
	if !explicitAbsent && (isBuiltinConnectorIdentifier(missing.Identifier) || s.clusterIsKubernetes(ctx, clusterID)) {
		return &ConnectorInitFailedError{
			PluginType: missing.PluginType,
			Identifier: missing.Identifier,
			Cause:      missing.Cause,
		}
	}
	if s.installedPluginProvider == nil {
		return classified
	}
	installed, listErr := s.installedPluginProvider.ListInstalledPluginNames(ctx, clusterID)
	if listErr != nil {
		return classified
	}
	if (len(installed) == 0 && !explicitAbsent) || connectorIdentifierInstalled(missing.Identifier, installed) {
		return &ConnectorInitFailedError{
			PluginType: missing.PluginType,
			Identifier: missing.Identifier,
			Cause:      missing.Cause,
		}
	}
	return classified
}

func (s *Service) SetJobIDGenerator(generator *JobIDGenerator) { s.jobIDGenerator = generator }

func (s *Service) StartPreviewRuntime(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.cleanupExpiredPreviewSessions(ctx, s.previewDataTTL())
				_ = s.stopTimedOutPreviewSessions(ctx)
			}
		}
	}()
}

func (s *Service) previewDataTTL() time.Duration {
	minutes := defaultPreviewTTLMinutes
	if config.Config != nil {
		if config.Config.Sync.PreviewDataTTLMinutes > 0 {
			minutes = config.Config.Sync.PreviewDataTTLMinutes
		} else if config.Config.Sync.PreviewDataTTLHours > 0 {
			minutes = config.Config.Sync.PreviewDataTTLHours * 60
		}
	}
	return time.Duration(minutes) * time.Minute
}

func (s *Service) ListGlobalVariables(ctx context.Context) ([]*GlobalVariable, error) {
	items, _, err := s.ListGlobalVariablesPaginated(ctx, 0, 0)
	return items, err
}

func validateGlobalSecretVariableInput(ctx context.Context, value string) error {
	if !strings.HasPrefix(value, secretbox.EncryptedPrefix) {
		return nil
	}
	if _, err := secretbox.Decrypt(value); err != nil {
		return fmt.Errorf("%w: %s", ErrGlobalVariableValueInvalid, locale.Pick(ctx,
			"密钥变量不能使用无法解密的密文格式",
			"secret variables cannot use ciphertext that cannot be decrypted"))
	}
	return nil
}

func (s *Service) createGlobalVariable(ctx context.Context, req *CreateGlobalVariableRequest, createdBy uint) (*GlobalVariable, error) {
	key, err := normalizeGlobalVariableKey(req.Key)
	if err != nil {
		return nil, err
	}
	if isReservedBuiltinVariableKey(key) {
		return nil, fmt.Errorf("%w: {{%s}}", ErrReservedBuiltinVariableKey, key)
	}
	env := normalizeEnvironment(req.Env)
	if !validEnvironment(env) || env == "" {
		return nil, ErrGlobalVariableValueInvalid
	}
	if _, err := s.repo.GetGlobalVariableByKey(ctx, key, env); err == nil {
		return nil, ErrGlobalVariableKeyDuplicate
	} else if err != nil && !errors.Is(err, ErrGlobalVariableNotFound) {
		return nil, err
	}
	valueType := normalizeGlobalVariableType(req.ValueType)
	value := req.Value
	if valueType == GlobalVariableTypeSecret {
		if strings.TrimSpace(value) == "" || value == maskedSecretValue {
			return nil, ErrGlobalVariableValueInvalid
		}
		if err := validateGlobalSecretVariableInput(ctx, value); err != nil {
			return nil, err
		}
		value, err = secretbox.Encrypt(value)
		if err != nil {
			return nil, err
		}
	}
	item := &GlobalVariable{
		Env:         env,
		Key:         key,
		Value:       value,
		ValueType:   valueType,
		Description: strings.TrimSpace(req.Description),
		CreatedBy:   createdBy,
	}
	if err := s.repo.CreateGlobalVariable(ctx, item); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrGlobalVariableKeyDuplicate
		}
		return nil, err
	}
	masked := item.MaskSecret()
	if err := s.decorateGlobalVariableCreatorNames(ctx, []*GlobalVariable{masked}); err != nil {
		return nil, err
	}
	return masked, nil
}

func (s *Service) CreateGlobalVariable(ctx context.Context, req *CreateGlobalVariableRequest, createdBy uint) (*GlobalVariable, error) {
	return s.CreateGlobalVariableForActor(ctx, executionapp.Actor{UserID: uint64(createdBy), IsAdmin: true}, req)
}

func (s *Service) updateGlobalVariable(ctx context.Context, id uint, req *UpdateGlobalVariableRequest) (*GlobalVariable, error) {
	item, err := s.repo.GetGlobalVariableByID(ctx, id)
	if err != nil {
		return nil, err
	}
	key := item.Key
	if req.Key != "" {
		key, err = normalizeGlobalVariableKey(req.Key)
		if err != nil {
			return nil, err
		}
	}
	if isReservedBuiltinVariableKey(key) {
		return nil, ErrReservedBuiltinVariableKey
	}
	if req.Env != nil {
		item.Env = normalizeEnvironment(*req.Env)
		if !validEnvironment(item.Env) || item.Env == "" {
			return nil, ErrGlobalVariableValueInvalid
		}
	}
	if other, err := s.repo.GetGlobalVariableByKey(ctx, key, item.Env); err == nil && other.ID != id {
		return nil, ErrGlobalVariableKeyDuplicate
	} else if err != nil && !errors.Is(err, ErrGlobalVariableNotFound) {
		return nil, err
	}

	wasSecret := item.ValueType == GlobalVariableTypeSecret
	if wasSecret && req.ValueType != "" && normalizeGlobalVariableType(req.ValueType) != GlobalVariableTypeSecret && (req.keepValue || strings.TrimSpace(req.Value) == "" || strings.TrimSpace(req.Value) == "******") {
		return nil, ErrGlobalVariableValueInvalid
	}
	if req.ValueType != "" {
		item.ValueType = normalizeGlobalVariableType(req.ValueType)
	}
	previousPlain, err := secretbox.Decrypt(item.Value)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(req.Value)
	if item.ValueType == GlobalVariableTypeSecret {
		if !wasSecret || (trimmed != "" && trimmed != maskedSecretValue) {
			plain := previousPlain
			if trimmed != "" && trimmed != "******" {
				if err := validateGlobalSecretVariableInput(ctx, req.Value); err != nil {
					return nil, err
				}
				plain = req.Value
			}
			item.Value, err = secretbox.Encrypt(plain)
			if err != nil {
				return nil, err
			}
		}
	} else if req.keepValue || trimmed == "******" {
		item.Value = previousPlain
	} else {
		item.Value = req.Value
	}

	item.Key = key
	if !req.keepDescription {
		item.Description = strings.TrimSpace(req.Description)
	}
	if err := s.repo.UpdateGlobalVariable(ctx, item); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrGlobalVariableKeyDuplicate
		}
		return nil, err
	}
	masked := item.MaskSecret()
	if err := s.decorateGlobalVariableCreatorNames(ctx, []*GlobalVariable{masked}); err != nil {
		return nil, err
	}
	return masked, nil
}

func canManageGlobalVariable(actor executionapp.Actor, item *GlobalVariable) bool {
	if item == nil {
		return false
	}
	return canManageSharedVariableEnv(actor, item.Env)
}

func (s *Service) decorateGlobalVariableCreatorNames(ctx context.Context, items []*GlobalVariable) error {
	ids := make([]uint, 0, len(items))
	seen := make(map[uint]struct{}, len(items))
	for _, item := range items {
		if item == nil || item.CreatedBy == 0 {
			continue
		}
		if _, ok := seen[item.CreatedBy]; ok {
			continue
		}
		seen[item.CreatedBy] = struct{}{}
		ids = append(ids, item.CreatedBy)
	}
	names, err := s.repo.ListGlobalVariableCreatorNames(ctx, ids)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item != nil {
			item.CreatedByName = names[item.CreatedBy]
		}
	}
	return nil
}

func (s *Service) CreateTask(ctx context.Context, req *CreateTaskRequest, createdBy uint) (*Task, error) {
	nodeType, err := normalizeNodeType(req.NodeType)
	if err != nil {
		return nil, err
	}
	mode, err := normalizeTaskMode(req.Mode)
	if err != nil {
		return nil, err
	}
	format, err := normalizeContentFormat(req.ContentFormat)
	if err != nil {
		return nil, err
	}
	parentID, err := s.validateParent(ctx, req.ParentID)
	if err != nil {
		return nil, err
	}
	if nodeType == TaskNodeTypeFile && (parentID == nil || *parentID == 0) {
		return nil, ErrRootFileNotAllowed
	}
	name, err := normalizeTaskName(req.Name)
	if err != nil {
		return nil, err
	}
	if err := s.ensureSiblingTaskNameAvailable(ctx, parentID, name, nil); err != nil {
		return nil, err
	}
	definition, err := restoreMaskedJSONMap(nil, cloneJSONMap(req.Definition))
	if err != nil {
		return nil, err
	}
	if err := validateTaskDefinition(definition); err != nil {
		return nil, err
	}

	if err := s.validateTargetClusterAllowed(ctx, req.ClusterID); err != nil {
		return nil, err
	}
	content := strings.TrimSpace(req.Content)
	content, err = restoreMaskedTaskContent(format, "", content)
	if err != nil {
		return nil, err
	}
	jobName := strings.TrimSpace(req.JobName)
	if nodeType == TaskNodeTypeFolder {
		content = ""
		jobName = ""
	}

	task := &Task{
		ParentID:       parentID,
		NodeType:       nodeType,
		Name:           name,
		Description:    strings.TrimSpace(req.Description),
		ClusterID:      req.ClusterID,
		EngineVersion:  strings.TrimSpace(req.EngineVersion),
		Mode:           mode,
		Status:         TaskStatusDraft,
		ContentFormat:  format,
		Content:        db.ScriptText(content),
		JobName:        jobName,
		Definition:     definition,
		SortOrder:      req.SortOrder,
		CurrentVersion: 0,
		CreatedBy:      createdBy,
	}
	if err := s.checkScheduleLocals(ctx, task); err != nil {
		return nil, err
	}
	if err := s.repo.CreateTask(ctx, task); err != nil {
		return nil, err
	}
	return task, nil
}

func (s *Service) ListTasks(ctx context.Context, filter *TaskFilter) ([]*Task, int64, error) {
	return s.ListTasksForActor(ctx, executionapp.Actor{IsAdmin: true}, filter)
}

func (s *Service) ListTasksForActor(ctx context.Context, actor executionapp.Actor, filter *TaskFilter) ([]*Task, int64, error) {
	tasks, total, err := s.repo.ListTasks(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	for _, task := range tasks {
		s.applyTaskDefaults(task)
		task.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	}
	if err := s.decorateTaskScheduleMetadata(ctx, tasks); err != nil {
		return nil, 0, err
	}
	return tasks, total, nil
}

func (s *Service) GetTask(ctx context.Context, id uint) (*Task, error) {
	return s.GetTaskForActor(ctx, executionapp.Actor{IsAdmin: true}, id)
}

func (s *Service) GetTaskForActor(ctx context.Context, actor executionapp.Actor, id uint) (*Task, error) {
	if err := s.enforceSchedulerScope(ctx, id, 0); err != nil {
		return nil, err
	}
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.applyTaskDefaults(task)
	task.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	if !task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskPermissionDenied
	}
	s.markUnpublished(ctx, task)
	if err := s.decorateTaskScheduleMetadata(ctx, []*Task{task}); err != nil {
		return nil, err
	}
	return task, nil
}

func (s *Service) markUnpublished(ctx context.Context, task *Task) {
	if task.CurrentVersion > 0 {
		snapshot, err := s.taskFromCurrentPublishedVersion(ctx, task)
		task.UnpublishedChanges = err != nil || !publishedContentMatches(task, snapshot)
	}
}

func (s *Service) GetTaskPermissionsForActor(ctx context.Context, actor executionapp.Actor, id uint) (*TaskPermissions, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskPermissionDenied
	}
	return taskPermissionsForActor(task, actor), nil
}

func (s *Service) UpdateTaskPermissionsForActor(ctx context.Context, actor executionapp.Actor, id uint, req *UpdateTaskPermissionsRequest) (*TaskPermissions, *TaskPermissions, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if task.Status == TaskStatusArchived {
		return nil, nil, ErrTaskArchived
	}
	if !canManageTaskPermissions(task, actor) {
		return nil, nil, ErrTaskPermissionDenied
	}
	if req == nil {
		return nil, nil, ErrTaskPermissionDenied
	}

	before := taskPermissionsForActor(task, actor)
	definition := cloneJSONMap(task.Definition)
	if req.AccessLevel != nil {
		level, err := normalizeTaskAccessLevel(*req.AccessLevel)
		if err != nil {
			return nil, nil, err
		}

		if req.IsPublic != nil && *req.IsPublic != (level != TaskAccessLevelPrivate) {
			return nil, nil, ErrInvalidTaskAccessLevel
		}
		definition["access_level"] = string(level)
		definition["is_public"] = level != TaskAccessLevelPrivate
	} else if req.IsPublic != nil {
		level := TaskAccessLevelPublicReadOnly
		if !*req.IsPublic {
			level = TaskAccessLevelPrivate
		} else if task.AccessLevel() == TaskAccessLevelPublicEditable {

			level = TaskAccessLevelPublicEditable
		}
		definition["access_level"] = string(level)
		definition["is_public"] = level != TaskAccessLevelPrivate
	}
	if req.CollaboratorIDs != nil {
		ids := make([]uint, 0, len(req.CollaboratorIDs))
		seen := make(map[uint]struct{}, len(req.CollaboratorIDs))
		for _, id := range req.CollaboratorIDs {
			if id == 0 {
				return nil, nil, ErrInvalidTaskCollaborator
			}
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}

		definition["collaborators"] = ids
		definition["collaborator_ids"] = ids
	}
	task.Definition = definition
	if err := validateTaskDefinition(task.Definition); err != nil {
		return nil, nil, err
	}
	if err := s.repo.UpdateTask(ctx, task); err != nil {
		return nil, nil, err
	}
	task.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	return before, taskPermissionsForActor(task, actor), nil
}

func canManageTaskPermissions(task *Task, actor executionapp.Actor) bool {
	if actor.IsAdmin || task == nil {
		return actor.IsAdmin
	}
	return task.CreatedBy == 0 || task.CreatedBy == uint(actor.UserID)
}

func preserveTaskPermissionFields(original, updated JSONMap) JSONMap {
	if updated == nil {
		updated = JSONMap{}
	}
	for _, key := range []string{"is_public", "access_level", "collaborators", "collaborator_ids"} {
		if value, exists := original[key]; exists {
			updated[key] = value
		} else {
			delete(updated, key)
		}
	}
	return updated
}

func taskPermissionsForActor(task *Task, actor executionapp.Actor) *TaskPermissions {
	ids := append([]uint(nil), task.CollaboratorIDs()...)
	if ids == nil {
		ids = []uint{}
	}
	return &TaskPermissions{
		TaskID:          task.ID,
		AccessLevel:     task.AccessLevel(),
		IsPublic:        task.IsPublic(),
		CollaboratorIDs: ids,
		CanEdit:         task.CanUserEdit(uint(actor.UserID), actor.IsAdmin),
		CanManage:       canManageTaskPermissions(task, actor),
		IsOwner:         actor.IsAdmin || (task.CreatedBy != 0 && task.CreatedBy == uint(actor.UserID)),
		IsCollaborator:  task.HasCollaborator(uint(actor.UserID)),
	}
}

func (s *Service) GetTaskTree(ctx context.Context) ([]*TaskTreeNode, error) {
	return s.GetTaskTreeForActor(ctx, executionapp.Actor{IsAdmin: true})
}

func (s *Service) GetTaskTreeForActor(ctx context.Context, actor executionapp.Actor) ([]*TaskTreeNode, error) {
	return s.GetTaskTreeForActorMode(ctx, actor, false)
}

func (s *Service) GetTaskTreeForActorMode(ctx context.Context, actor executionapp.Actor, metadataOnly bool) ([]*TaskTreeNode, error) {
	var tasks []*Task
	var err error
	if metadataOnly {
		tasks, err = s.repo.ListAllTaskMetadata(ctx)
	} else {
		tasks, err = s.repo.ListAllTasks(ctx)
	}
	if err != nil {
		return nil, err
	}
	tasks, err = s.ensureRootFilesNestedLoaded(ctx, tasks)
	if err != nil {
		return nil, err
	}
	for _, task := range tasks {
		s.applyTaskDefaults(task)
		task.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	}
	if err := s.decorateTaskScheduleMetadata(ctx, tasks); err != nil {
		return nil, err
	}

	visibleTasks := tasks
	if !actor.IsAdmin {
		visibleMap := make(map[uint]bool)
		for _, task := range tasks {
			if task.NodeType == TaskNodeTypeFile {
				if task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
					visibleMap[task.ID] = true
				}
			} else if task.CreatedBy != 0 && task.CreatedBy == uint(actor.UserID) {
				visibleMap[task.ID] = true
			}
		}
		parentMap := make(map[uint]uint)
		for _, task := range tasks {
			if task.ParentID != nil {
				parentMap[task.ID] = *task.ParentID
			}
		}
		for id := range visibleMap {
			curr := id
			for {
				pID, exists := parentMap[curr]
				if !exists || pID == 0 {
					break
				}
				visibleMap[pID] = true
				curr = pID
			}
		}
		visibleTasks = make([]*Task, 0, len(tasks))
		for _, task := range tasks {
			if task.NodeType == TaskNodeTypeFolder {
				if visibleMap[task.ID] || task.IsPublic() {
					visibleTasks = append(visibleTasks, task)
				}
			} else if visibleMap[task.ID] {
				visibleTasks = append(visibleTasks, task)
			}
		}
	}

	return buildTaskTree(visibleTasks), nil
}

func (s *Service) UpdateTask(ctx context.Context, id uint, req *UpdateTaskRequest) (*Task, error) {
	return s.UpdateTaskForActor(ctx, executionapp.Actor{IsAdmin: true}, id, req)
}

func (s *Service) UpdateTaskForActor(ctx context.Context, actor executionapp.Actor, id uint, req *UpdateTaskRequest) (*Task, error) {
	task, _, err := s.updateTaskForActorWithAudit(ctx, actor, id, req)
	return task, err
}

func (s *Service) updateTaskForActorWithAudit(ctx context.Context, actor executionapp.Actor, id uint, req *UpdateTaskRequest) (*Task, []string, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if task.Status == TaskStatusArchived {
		return nil, nil, ErrTaskArchived
	}
	if !task.CanUserEdit(uint(actor.UserID), actor.IsAdmin) {
		return nil, nil, ErrTaskReadOnly
	}
	beforeLocals := extractDefinitionVariables(task.Definition, "custom_variables")
	beforeLocalTypes := extractDefinitionVariables(task.Definition, "custom_variable_types")
	mode, err := normalizeTaskMode(req.Mode)
	if err != nil {
		return nil, nil, err
	}
	nodeType, err := normalizeNodeType(defaultString(req.NodeType, string(task.NodeType)))
	if err != nil {
		return nil, nil, err
	}
	format, err := normalizeContentFormat(defaultString(req.ContentFormat, string(task.ContentFormat)))
	if err != nil {
		return nil, nil, err
	}
	parentID, err := s.validateParentForTask(ctx, id, nodeType, req.ParentID)
	if err != nil {
		return nil, nil, err
	}
	if nodeType == TaskNodeTypeFile && (parentID == nil || *parentID == 0) {
		return nil, nil, ErrRootFileNotAllowed
	}
	name, err := normalizeTaskName(req.Name)
	if err != nil {
		return nil, nil, err
	}
	if err := s.ensureSiblingTaskNameAvailable(ctx, parentID, name, &task.ID); err != nil {
		return nil, nil, err
	}
	content := strings.TrimSpace(req.Content)
	content, err = restoreMaskedTaskContent(format, task.Content.String(), content)
	if err != nil {
		return nil, nil, err
	}
	definition, err := restoreMaskedJSONMap(task.Definition, cloneJSONMap(req.Definition))
	if err != nil {
		return nil, nil, err
	}

	definition = preserveTaskPermissionFields(task.Definition, definition)
	if err := s.rejectEnabledScheduleWhenBound(ctx, task.ID, definition); err != nil {
		return nil, nil, err
	}
	jobName := strings.TrimSpace(req.JobName)
	if nodeType == TaskNodeTypeFolder {
		content = ""
		jobName = ""
	}

	task.ParentID = parentID
	task.NodeType = nodeType
	task.Name = name
	task.Description = strings.TrimSpace(req.Description)
	task.ClusterID = req.ClusterID
	task.EngineVersion = strings.TrimSpace(req.EngineVersion)
	task.Mode = mode
	task.ContentFormat = format
	task.Content = db.ScriptText(content)
	task.JobName = jobName
	task.SortOrder = req.SortOrder
	task.Definition = definition
	if err := s.checkScheduleLocals(ctx, task); err != nil {
		return nil, nil, err
	}
	if err := validateTaskDefinition(task.Definition); err != nil {
		return nil, nil, err
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, nil, err
	}
	if err := s.repo.UpdateTask(ctx, task); err != nil {
		return nil, nil, err
	}
	afterLocals := extractDefinitionVariables(task.Definition, "custom_variables")
	afterLocalTypes := extractDefinitionVariables(task.Definition, "custom_variable_types")
	changedLocalKeys := diffLocalVariableKeys(beforeLocals, afterLocals, beforeLocalTypes, afterLocalTypes)
	task.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	s.markUnpublished(ctx, task)
	return task, changedLocalKeys, nil
}

func diffLocalVariableKeys(beforeValues, afterValues, beforeTypes, afterTypes map[string]string) []string {
	keys := make(map[string]struct{})
	for k := range beforeValues {
		keys[k] = struct{}{}
	}
	for k := range afterValues {
		keys[k] = struct{}{}
	}
	for k := range beforeTypes {
		keys[k] = struct{}{}
	}
	for k := range afterTypes {
		keys[k] = struct{}{}
	}
	changed := make([]string, 0)
	for k := range keys {
		bv, bOk := beforeValues[k]
		av, aOk := afterValues[k]
		bt, btOk := beforeTypes[k]
		at, atOk := afterTypes[k]
		if bOk != aOk || bv != av || btOk != atOk || bt != at {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return changed
}

func (s *Service) DeleteTask(ctx context.Context, id uint) error {
	return s.DeleteTaskForActor(ctx, executionapp.Actor{IsAdmin: true}, id)
}

func (s *Service) DeleteTaskForActor(ctx context.Context, actor executionapp.Actor, id uint) error {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return err
	}
	if !actor.IsAdmin && (task.CreatedBy != 0 && task.CreatedBy != uint(actor.UserID)) {
		return ErrTaskPermissionDenied
	}
	s.applyTaskDefaults(task)

	tasks, err := s.repo.ListAllTaskMetadata(ctx)
	if err != nil {
		return err
	}
	targetIDs := collectTaskSubtreeIDs(tasks, id)
	if len(targetIDs) == 0 {
		targetIDs = []uint{id}
	}

	return s.repo.Transaction(ctx, func(tx *Repository) error {
		if err := tx.DeletePreviewSchemaEventsByTaskIDs(ctx, targetIDs); err != nil {
			return err
		}
		if err := tx.DeletePreviewRowsByTaskIDs(ctx, targetIDs); err != nil {
			return err
		}
		if err := tx.DeletePreviewTablesByTaskIDs(ctx, targetIDs); err != nil {
			return err
		}
		if err := tx.DeletePreviewSessionsByTaskIDs(ctx, targetIDs); err != nil {
			return err
		}
		if err := tx.DeleteTaskVersionsByTaskIDs(ctx, targetIDs); err != nil {
			return err
		}
		if err := tx.MarkJobInstancesTaskDeleted(ctx, targetIDs, time.Now()); err != nil {
			return err
		}
		return tx.DeleteTasksByIDs(ctx, targetIDs)
	})
}

func (s *Service) getTaskForExecution(ctx context.Context, id uint, draft *TaskDraftPayload) (*Task, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.applyTaskDefaults(task)
	if draft == nil {
		return task, nil
	}

	draftName := draft.Name
	if strings.TrimSpace(draftName) == "" {
		draftName = task.Name
	}
	name, err := normalizeTaskName(draftName)
	if err != nil {
		return nil, err
	}
	draftMode := draft.Mode
	if strings.TrimSpace(draftMode) == "" {
		draftMode = string(task.Mode)
	}
	mode, err := normalizeTaskMode(draftMode)
	if err != nil {
		return nil, err
	}
	draftFormat := draft.ContentFormat
	if strings.TrimSpace(draftFormat) == "" {
		draftFormat = string(task.ContentFormat)
	}
	format, err := normalizeContentFormat(draftFormat)
	if err != nil {
		return nil, err
	}
	var draftDef map[string]any
	if draft.Definition != nil {
		draftDef = cloneJSONMap(draft.Definition)
	} else {
		draftDef = cloneJSONMap(task.Definition)
	}
	definition, err := restoreMaskedJSONMap(task.Definition, draftDef)
	if err != nil {
		return nil, err
	}
	if err := validateTaskDefinition(definition); err != nil {
		return nil, err
	}
	if draft != nil && draft.ClusterID > 0 {
		if err := s.validateTargetClusterAllowed(ctx, draft.ClusterID); err != nil {
			return nil, err
		}
	}
	content, err := restoreMaskedTaskContent(format, task.Content.String(), draft.Content)
	if err != nil {
		return nil, err
	}
	task.Name = name
	if strings.TrimSpace(draft.Description) != "" {
		task.Description = strings.TrimSpace(draft.Description)
	}
	if draft.ClusterID != 0 {
		task.ClusterID = draft.ClusterID
	}
	if strings.TrimSpace(draft.EngineVersion) != "" {
		task.EngineVersion = strings.TrimSpace(draft.EngineVersion)
	}
	task.Mode = mode
	task.ContentFormat = format
	task.Content = db.ScriptText(content)
	task.JobName = strings.TrimSpace(draft.JobName)
	task.Definition = definition
	return task, nil
}

func taskSnapshot(task *Task, comment string, createdBy uint) *TaskVersion {
	return &TaskVersion{
		TaskID:                task.ID,
		Version:               task.CurrentVersion + 1,
		NameSnapshot:          task.Name,
		DescriptionSnapshot:   task.Description,
		ClusterIDSnapshot:     task.ClusterID,
		EngineVersionSnapshot: task.EngineVersion,
		ModeSnapshot:          task.Mode,
		ContentFormatSnapshot: task.ContentFormat,
		ContentSnapshot:       task.Content,
		JobNameSnapshot:       task.JobName,
		DefinitionSnapshot:    cloneJSONMap(task.Definition),
		Comment:               strings.TrimSpace(comment),
		CreatedBy:             createdBy,
	}
}

func (s *Service) PublishTask(ctx context.Context, id uint, comment string, createdBy uint) (*Task, *TaskVersion, error) {
	return s.PublishTaskForActor(ctx, executionapp.Actor{UserID: uint64(createdBy), IsAdmin: true}, id, comment, createdBy)
}

func (s *Service) PublishTaskForActor(ctx context.Context, actor executionapp.Actor, id uint, comment string, createdBy uint) (*Task, *TaskVersion, error) {
	var publishedTask *Task
	var version *TaskVersion
	err := s.repo.Transaction(ctx, func(tx *Repository) error {
		task, err := tx.GetTaskByID(ctx, id)
		if err != nil {
			return err
		}
		s.applyTaskDefaults(task)
		if task.Status == TaskStatusArchived {
			return ErrTaskArchived
		}
		if task.NodeType != TaskNodeTypeFile {
			return ErrTaskNotFile
		}
		if !task.CanUserEdit(uint(actor.UserID), actor.IsAdmin) {
			return ErrTaskReadOnly
		}
		if err := s.checkProductionLocals(ctx, tx, task); err != nil {
			return err
		}
		version = taskSnapshot(task, comment, createdBy)
		if err := tx.CreateTaskVersion(ctx, version); err != nil {
			return err
		}
		task.CurrentVersion = version.Version
		task.Status = TaskStatusPublished
		if err := tx.UpdateTask(ctx, task); err != nil {
			return err
		}
		publishedTask = task
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	publishedTask.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	return publishedTask, version, nil
}

func (s *Service) ListTaskVersions(ctx context.Context, id uint) ([]*TaskVersion, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.applyTaskDefaults(task)
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	return s.repo.ListTaskVersionsByTaskID(ctx, id)
}

func (s *Service) ListTaskVersionsPaginated(ctx context.Context, id uint, page, size int) ([]*TaskVersion, int64, error) {
	return s.ListTaskVersionsPaginatedForActor(ctx, executionapp.Actor{IsAdmin: true}, id, page, size)
}

func (s *Service) ListTaskVersionsPaginatedForActor(ctx context.Context, actor executionapp.Actor, id uint, page, size int) ([]*TaskVersion, int64, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	s.applyTaskDefaults(task)
	if task.NodeType != TaskNodeTypeFile {
		return nil, 0, ErrTaskNotFile
	}
	if !task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
		return nil, 0, ErrTaskPermissionDenied
	}
	return s.repo.ListTaskVersionsByTaskIDPaginated(ctx, id, page, size)
}

func (s *Service) RollbackTaskVersion(ctx context.Context, id uint, versionID uint) (*Task, error) {
	return s.RollbackTaskVersionForActor(ctx, executionapp.Actor{IsAdmin: true}, id, versionID)
}

func (s *Service) RollbackTaskVersionForActor(ctx context.Context, actor executionapp.Actor, id uint, versionID uint) (*Task, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.applyTaskDefaults(task)
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if !task.CanUserEdit(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	version, err := s.repo.GetTaskVersionByID(ctx, id, versionID)
	if err != nil {
		return nil, err
	}
	task.Name = version.NameSnapshot
	task.Description = version.DescriptionSnapshot
	task.ClusterID = version.ClusterIDSnapshot
	task.EngineVersion = version.EngineVersionSnapshot
	task.Mode = version.ModeSnapshot
	task.ContentFormat = version.ContentFormatSnapshot
	task.Content = version.ContentSnapshot
	task.JobName = version.JobNameSnapshot
	task.Definition = cloneJSONMap(version.DefinitionSnapshot)
	task.Status = TaskStatusDraft
	if err := s.repo.UpdateTask(ctx, task); err != nil {
		return nil, err
	}
	task.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	return task, nil
}

func (s *Service) DeleteTaskVersion(ctx context.Context, id uint, versionID uint) error {
	return s.DeleteTaskVersionForActor(ctx, executionapp.Actor{IsAdmin: true}, id, versionID)
}

func (s *Service) DeleteTaskVersionForActor(ctx context.Context, actor executionapp.Actor, id uint, versionID uint) error {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return err
	}
	s.applyTaskDefaults(task)
	if task.NodeType != TaskNodeTypeFile {
		return ErrTaskNotFile
	}
	if !task.CanUserEdit(uint(actor.UserID), actor.IsAdmin) {
		return ErrTaskReadOnly
	}
	return s.repo.DeleteTaskVersion(ctx, id, versionID)
}

func (s *Service) ValidateTaskForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload) (*ValidateResult, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskPermissionDenied
	}
	return s.ValidateTask(ctx, id, draft)
}

func (s *Service) TestTaskConnectionsForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload) (*ValidateResult, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserRun(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	return s.TestTaskConnections(ctx, id, draft)
}

func (s *Service) BuildTaskDAGForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload) (*DAGResult, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserView(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskPermissionDenied
	}
	return s.BuildTaskDAG(ctx, id, draft)
}

func (s *Service) ValidateTask(ctx context.Context, id uint, draft *TaskDraftPayload) (*ValidateResult, error) {
	task, err := s.getTaskForExecution(ctx, id, draft)
	if err != nil {
		return nil, err
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, err
	}
	errorsList := []string{}
	warnings := []string{}
	if strings.TrimSpace(task.Content.String()) == "" {
		errorsList = append(errorsList, ErrTaskDefinitionEmpty.Error())
	}
	taskRuntime := buildTaskVariableRuntime(task, "")
	if _, resolveErr := s.resolveTaskContent(ctx, task, taskRuntime); resolveErr != nil {
		errorsList = append(errorsList, resolveErr.Error())
	}
	if task.ClusterID == 0 && taskExecutionMode(task) != "local" {
		warnings = append(warnings, "cluster_id is empty, runtime submission will fail until a target cluster is selected")
	}
	if taskExecutionMode(task) == "local" && s.clusterIsKubernetes(ctx, task.ClusterID) {
		errorsList = append(errorsList, "local execution mode is not supported for kubernetes clusters")
	}
	if s.configToolClient != nil && s.configToolResolver != nil && len(errorsList) == 0 {
		endpoint, endpointErr := s.configToolResolver.ResolveConfigToolEndpoint(ctx, task.ClusterID, task.Definition)
		if endpointErr == nil {
			req, buildErr := s.buildConfigToolContentRequest(ctx, task, taskRuntime)
			if buildErr != nil {
				errorsList = append(errorsList, buildErr.Error())
			} else {
				validateResp, validateErr := s.configToolClient.ValidateConfig(ctx, endpoint, &ConfigToolValidateRequest{
					ConfigToolContentRequest: *req,
					TestConnection:           false,
				})
				if validateErr != nil {
					return nil, task.maskRuntimeError(validateErr)
				}
				validateResp, validateErr = maskConfigResponse(task, validateResp)
				if validateErr != nil {
					return nil, validateErr
				}
				errorsList = append(errorsList, validateResp.Errors...)
				warnings = append(warnings, validateResp.Warnings...)
				return &ValidateResult{
					Valid:        validateResp.Valid && len(errorsList) == 0,
					Errors:       dedupeStrings(errorsList),
					Warnings:     dedupeStrings(warnings),
					Summary:      defaultString(validateResp.Summary, "Studio validation finished."),
					Resolved:     map[string]string{"mode": string(task.Mode), "content_format": string(task.ContentFormat)},
					DetectedVars: detectTemplateVariables(task.Content.String()),
					Checks:       toValidateChecks(validateResp.Checks),
				}, nil
			}
		}
	}
	return &ValidateResult{
		Valid:        len(errorsList) == 0,
		Errors:       errorsList,
		Warnings:     warnings,
		Summary:      "Studio validation finished.",
		Resolved:     map[string]string{"mode": string(task.Mode), "content_format": string(task.ContentFormat)},
		DetectedVars: detectTemplateVariables(task.Content.String()),
	}, nil
}

func (s *Service) TestTaskConnections(ctx context.Context, id uint, draft *TaskDraftPayload) (*ValidateResult, error) {
	prepared, err := s.prepareTaskConnectionTest(ctx, id, draft)
	if err != nil {
		return nil, err
	}
	if prepared.earlyResult != nil {
		return prepared.earlyResult, nil
	}
	validateResp, err := s.configToolClient.ValidateConfig(ctx, prepared.endpoint, prepared.request)
	if err != nil {
		return nil, prepared.task.maskRuntimeError(err)
	}
	validateResp, err = maskConfigResponse(prepared.task, validateResp)
	if err != nil {
		return nil, err
	}
	return prepared.result(validateResp), nil
}

type preparedConnectionTest struct {
	task        *Task
	endpoint    *ConfigToolEndpoint
	request     *ConfigToolValidateRequest
	earlyResult *ValidateResult
}

func (p *preparedConnectionTest) result(validateResp *ConfigToolValidateResponse) *ValidateResult {
	return &ValidateResult{
		Valid:        validateResp.Valid,
		Errors:       append([]string{}, validateResp.Errors...),
		Warnings:     append([]string{}, validateResp.Warnings...),
		Summary:      defaultString(validateResp.Summary, "Connection test finished."),
		Resolved:     map[string]string{"mode": string(p.task.Mode), "content_format": string(p.task.ContentFormat)},
		DetectedVars: detectTemplateVariables(p.task.Content.String()),
		Checks:       toValidateChecks(validateResp.Checks),
	}
}

func (s *Service) prepareTaskConnectionTest(ctx context.Context, id uint, draft *TaskDraftPayload) (*preparedConnectionTest, error) {
	task, err := s.getTaskForExecution(ctx, id, draft)
	if err != nil {
		return nil, err
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, err
	}
	prepared := &preparedConnectionTest{task: task}
	req, err := s.buildConfigToolContentRequest(ctx, task, buildTaskVariableRuntime(task, ""))
	if err != nil {
		if errors.Is(err, ErrUndefinedTemplateVariable) {
			prepared.earlyResult = &ValidateResult{
				Valid:        false,
				Errors:       []string{err.Error()},
				Summary:      "Connection test failed: undefined template variable.",
				Resolved:     map[string]string{"mode": string(task.Mode), "content_format": string(task.ContentFormat)},
				DetectedVars: detectTemplateVariables(task.Content.String()),
			}
			return prepared, nil
		}
		return nil, err
	}
	if s.configToolClient == nil || s.configToolResolver == nil {
		prepared.earlyResult = &ValidateResult{
			Valid:    false,
			Errors:   []string{"sync: config tool resolver is not configured"},
			Summary:  "Connection test failed.",
			Resolved: map[string]string{"mode": string(task.Mode), "content_format": string(task.ContentFormat)},
		}
		return prepared, nil
	}
	endpoint, err := s.configToolResolver.ResolveConfigToolEndpoint(ctx, task.ClusterID, task.Definition)
	if err != nil {
		return nil, err
	}
	prepared.endpoint = endpoint
	prepared.request = &ConfigToolValidateRequest{
		ConfigToolContentRequest: *req,
		TestConnection:           true,
	}
	return prepared, nil
}

func (s *Service) BuildTaskDAG(ctx context.Context, id uint, draft *TaskDraftPayload) (*DAGResult, error) {
	return s.buildTaskDAG(ctx, id, draft, nil)
}

func (s *Service) buildTaskDAG(ctx context.Context, id uint, draft *TaskDraftPayload, onEvent func(ConfigToolStreamEvent)) (*DAGResult, error) {
	task, err := s.getTaskForExecution(ctx, id, draft)
	if err != nil {
		return nil, err
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, err
	}
	if s.configToolClient != nil && s.configToolResolver != nil {
		endpoint, err := s.configToolResolver.ResolveConfigToolEndpoint(ctx, task.ClusterID, task.Definition)
		if err != nil {
			return nil, err
		}
		req, buildErr := s.buildConfigToolContentRequest(ctx, task, buildTaskVariableRuntime(task, ""))
		if buildErr != nil {
			return nil, buildErr
		}
		var webuiResp *ConfigToolWebUIDAGResponse
		var dagErr error
		if onEvent != nil {
			webuiResp, dagErr = s.configToolClient.InspectWebUIDAGStream(ctx, endpoint, req, task.maskConfigEvents(onEvent))
		} else {
			webuiResp, dagErr = s.configToolClient.InspectWebUIDAG(ctx, endpoint, req)
		}
		if dagErr != nil {
			return nil, task.maskRuntimeError(dagErr)
		}
		webuiResp, dagErr = maskConfigResponse(task, webuiResp)
		if dagErr != nil {
			return nil, dagErr
		}
		if webuiResp != nil {
			rawWebUIJob, marshalErr := structToJSONMap(webuiResp)
			if marshalErr != nil {
				return nil, marshalErr
			}
			return &DAGResult{
				Nodes:       extractWebUIDAGNodes(webuiResp.JobDag.VertexInfoMap, onEvent == nil),
				Edges:       extractWebUIDAGEdges(webuiResp.JobDag.PipelineEdges),
				WebUIJob:    rawWebUIJob,
				SimpleGraph: webuiResp.SimpleGraph,
				Warnings:    append([]string{}, webuiResp.Warnings...),
			}, nil
		}
	}
	if dag, ok := task.Definition["dag"].(map[string]interface{}); ok {
		return &DAGResult{Nodes: toJSONMapSlice(dag["nodes"]), Edges: toJSONMapSlice(dag["edges"])}, nil
	}
	return &DAGResult{Nodes: []JSONMap{{"id": fmt.Sprintf("task-%d", task.ID), "name": task.Name, "type": "pipeline"}}, Edges: []JSONMap{}}, nil
}

func toValidateChecks(items []ConfigToolValidationCheck) []ValidateCheck {
	if len(items) == 0 {
		return nil
	}
	result := make([]ValidateCheck, 0, len(items))
	for _, item := range items {
		result = append(result, ValidateCheck{
			NodeID:        item.NodeID,
			Kind:          item.Kind,
			ConnectorType: item.ConnectorType,
			Target:        item.Target,
			ProbeMethod:   item.ProbeMethod,
			Status:        item.Status,
			Severity:      item.Severity,
			Message:       item.Message,
			TableTotal:    item.TableTotal,
			TableChecked:  item.TableChecked,
			TableVerified: item.TableVerified,
			DurationMs:    item.DurationMs,
		})
	}
	return result
}

func dedupeStrings(values []string) []string {
	if len(values) == 0 {
		return values
	}
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func (s *Service) PreviewTask(ctx context.Context, id uint, createdBy uint, opts *PreviewTaskRequest) (*JobInstance, error) {
	var draft *TaskDraftPayload
	if opts != nil {
		draft = opts.Draft
	}
	task, err := s.getTaskForExecution(ctx, id, draft)
	if err != nil {
		return nil, err
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, err
	}
	if env, err := s.targetEnvironment(ctx, task.ClusterID); err != nil {
		return nil, err
	} else if productionEnvironment(env) {
		if hasRawPreviewPipelineOverride(task.Definition) {
			return nil, fmt.Errorf("%w: %s", ErrProductionPublishRequired, locale.Pick(ctx,
				"生产环境集群禁止使用 preview_pipeline_text / preview_pipeline_json 直接覆盖预览任务配置",
				"raw preview_pipeline_text / preview_pipeline_json overrides are not allowed on production clusters"))
		}
		if err := s.checkProductionLocals(ctx, s.repo, task); err != nil {
			return nil, err
		}
	}
	if clusterObj := s.getClusterByID(ctx, task.ClusterID); clusterObj != nil && !clusterObj.Capabilities().SupportsPreview {
		return nil, ErrPreviewUnsupportedForCluster
	}
	unlock := s.lockTaskSubmit(task.ID)
	defer unlock()
	if err := s.guardSubmitOutcomePending(ctx, task.ID); err != nil {
		return nil, err
	}
	if err := s.guardTaskActiveJob(ctx, task.ID); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	previewPlatformJobID := s.nextJobID()
	instance := &JobInstance{
		TaskID:        task.ID,
		TaskVersion:   task.CurrentVersion,
		ClusterID:     task.ClusterID,
		RunType:       RunTypePreview,
		Status:        JobStatusSuccess,
		SubmitSpec:    JSONMap{"mode": task.Mode, "preview": true, "cluster_id": task.ClusterID},
		ResultPreview: JSONMap{"rows": []map[string]interface{}{}},
		StartedAt:     &now,
		CreatedBy:     createdBy,
	}
	previewPayload, previewFormat, previewResult, err := s.derivePreviewPayload(ctx, task, previewPlatformJobID, opts)
	if err != nil {
		return nil, err
	}
	instance.SubmitSpec["preview_format"] = previewFormat
	if taskExecutionMode(task) == "local" {
		if len(previewPayload) == 0 {
			return nil, ErrLocalExecutionUnavailable
		}
		instance, err := s.submitLocalTaskInstance(ctx, task, createdBy, RunTypePreview, previewPlatformJobID, previewPayload, previewFormat, s.previewJobName(task), nil)
		if err != nil {
			return nil, err
		}
		if previewResult != nil {
			instance.ResultPreview = mergePreviewDeriveMetadata(instance.ResultPreview, previewResult)
			_ = s.repo.UpdateJobInstance(ctx, instance)
		}
		if err := s.ensurePreviewSession(ctx, task, instance, opts); err != nil {
			return nil, err
		}
		return instance, nil
	}
	if len(previewPayload) == 0 {
		instance.ResultPreview["note"] = locale.Pick(ctx,
			"预览配置工具不可用，已创建预览记录，未向引擎提交任务。",
			"The preview configuration tool is unavailable. A preview record was created without submitting a job to the engine.",
		)
		instance.FinishedAt = &now
	} else {
		instance.PlatformJobID = previewPlatformJobID
		instance.Status = JobStatusRunning
		instance.ResultPreview["note"] = "preview config derived and submitted to engine"
		instance.ResultPreview["payload_bytes"] = len(previewPayload)
		instance.ResultPreview["detected_vars"] = detectTemplateVariables(task.Content.String())
		if previewResult != nil {
			if strings.TrimSpace(previewResult.Content) != "" {
				instance.ResultPreview["preview_content"] = previewResult.Content
			}
			if previewResult.ContentFormat != "" {
				instance.ResultPreview["content_format"] = previewResult.ContentFormat
			}
			if len(previewResult.Warnings) > 0 {
				instance.ResultPreview["warnings"] = previewResult.Warnings
			}
			if len(previewResult.Graph.Nodes) > 0 {
				instance.ResultPreview["graph"] = map[string]interface{}{"nodes": previewResult.Graph.Nodes, "edges": previewResult.Graph.Edges}
			}
			if strings.TrimSpace(previewResult.PreviewSinkMode) != "" {
				instance.ResultPreview["preview_sink_mode"] = strings.TrimSpace(previewResult.PreviewSinkMode)
			}
		}
		if s.engineClient != nil && s.runtimeResolver != nil {
			endpoint, err := s.runtimeResolver.ResolveEngineEndpoint(ctx, task.ClusterID, task.Definition)
			if err != nil {
				return nil, err
			}
			defer s.trackInflightSubmit(instance.PlatformJobID)()
			resp, err := s.engineClient.Submit(ctx, &EngineSubmitRequest{Endpoint: endpoint, Format: previewFormat, JobID: instance.PlatformJobID, JobName: s.previewJobName(task), Body: previewPayload})
			if err != nil {
				return nil, task.maskRuntimeError(s.classifySubmitError(ctx, task.ClusterID, err))
			}
			instance.EngineJobID = strings.TrimSpace(resp.JobID)
			instance.SubmitSpec["engine_api_mode"] = defaultString(resp.APIMode, "v2")
			instance.SubmitSpec["engine_base_url"] = defaultString(resp.EndpointBaseURL, endpoint.BaseURL)
			if resp.EngineURL != "" {
				instance.SubmitSpec["engine_url"] = resp.EngineURL
			}
			if resp.EngineMethod != "" {
				instance.SubmitSpec["engine_method"] = resp.EngineMethod
			}
			if strings.EqualFold(defaultString(resp.APIMode, "v2"), "v1") {
				instance.SubmitSpec["engine_legacy_base_url"] = defaultString(resp.EndpointBaseURL, endpoint.LegacyURL)
			} else if endpoint.ContextPath != "" {
				instance.SubmitSpec["engine_context_path"] = endpoint.ContextPath
			}
		} else {
			instance.Status = JobStatusSuccess
			instance.FinishedAt = &now
		}
	}
	if err := s.repo.CreateJobInstance(ctx, instance); err != nil {
		return nil, err
	}
	if err := s.ensurePreviewSession(ctx, task, instance, opts); err != nil {
		return nil, err
	}
	return instance, nil
}

func (s *Service) ensurePreviewSession(ctx context.Context, task *Task, instance *JobInstance, opts *PreviewTaskRequest) error {
	if task == nil || instance == nil || instance.ID == 0 {
		return nil
	}
	rowLimit := normalizePreviewRowLimit(intValueOrZero(task.Definition, "preview_row_limit"))
	if opts != nil && opts.RowLimit > 0 {
		rowLimit = normalizePreviewRowLimit(opts.RowLimit)
	}
	timeoutMinutes := normalizePreviewTimeoutMinutes(intValueOrZero(task.Definition, "preview_timeout_minutes"))
	if opts != nil && opts.TimeoutMinutes > 0 {
		timeoutMinutes = normalizePreviewTimeoutMinutes(opts.TimeoutMinutes)
	}
	now := time.Now()
	session := &PreviewSession{
		JobInstanceID:  instance.ID,
		TaskID:         task.ID,
		PlatformJobID:  strings.TrimSpace(instance.PlatformJobID),
		EngineJobID:    strings.TrimSpace(instance.EngineJobID),
		RowLimit:       rowLimit,
		TimeoutMinutes: timeoutMinutes,
		Status:         "collecting",
		StartedAt:      &now,
	}
	if isFinalNormalizedJobStatus(instance.Status) {
		session.Status = string(instance.Status)
		session.FinishedAt = instance.FinishedAt
	}
	return s.repo.CreatePreviewSession(ctx, session)
}

func (s *Service) GetPreviewSnapshot(ctx context.Context, jobID uint, tablePath string) (*PreviewSnapshot, error) {
	instance, err := s.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	session, err := s.repo.GetPreviewSessionByJobInstanceID(ctx, jobID)
	if err != nil {
		if errors.Is(err, ErrPreviewSessionNotFound) {
			return &PreviewSnapshot{
				JobInstanceID:   jobID,
				PlatformJobID:   strings.TrimSpace(instance.PlatformJobID),
				EngineJobID:     strings.TrimSpace(instance.EngineJobID),
				Status:          string(instance.Status),
				EmptyReason:     "preview_not_ready",
				RowLimit:        normalizePreviewRowLimit(intValueOrZero(instance.SubmitSpec, "row_limit")),
				TimeoutMinutes:  normalizePreviewTimeoutMinutes(intValueOrZero(instance.SubmitSpec, "timeout_minutes")),
				PreviewSinkMode: strings.TrimSpace(stringValue(instance.ResultPreview, "preview_sink_mode")),
				Tables:          []*PreviewTableData{},
				Warnings:        stringSliceValue(instance.ResultPreview, "warnings"),
			}, nil
		}
		return nil, err
	}
	tables, err := s.repo.ListPreviewTablesBySessionID(ctx, session.ID)
	if err != nil {
		return nil, err
	}

	schemaOrder := extractPreviewSchemaOrderFromJob(instance, "")
	if len(schemaOrder) == 0 && instance != nil && instance.TaskID > 0 {
		if task, taskErr := s.repo.GetTaskByID(ctx, instance.TaskID); taskErr == nil && task != nil {
			schemaOrder = extractPreviewSchemaOrderFromJob(instance, string(task.Content))
		}
	}
	tableData := make([]*PreviewTableData, 0, len(tables))
	var selected *PreviewTable
	for _, table := range tables {
		if len(schemaOrder) > 0 {
			aligned := alignPreviewColumnsOrder(table.Columns, schemaOrder, nil)
			if !equalStringSlices(table.Columns, aligned) {
				table.Columns = append(JSONStringSlice{}, aligned...)
				_ = s.repo.UpdatePreviewTable(ctx, table)
			}
		}
		cols := append([]string{}, table.Columns...)
		tableData = append(tableData, &PreviewTableData{
			ID:                  table.ID,
			TablePath:           table.TablePath,
			Columns:             cols,
			RowCount:            table.RowCount,
			SchemaChangeCount:   table.SchemaChangeCount,
			SchemaMismatchCount: table.SchemaMismatchCount,
		})
		if selected == nil {
			selected = table
		}
		if strings.TrimSpace(tablePath) != "" && strings.EqualFold(strings.TrimSpace(tablePath), strings.TrimSpace(table.TablePath)) {
			selected = table
		}
	}
	var selectedData *PreviewTableData
	if selected != nil {
		rows, err := s.repo.ListPreviewRowsByTableID(ctx, selected.ID, 0, 10000)
		if err != nil {
			return nil, err
		}
		schemaEvents, err := s.repo.ListPreviewSchemaEventsByTableID(ctx, selected.ID)
		if err != nil {
			return nil, err
		}
		selectedRows := make([]map[string]interface{}, 0, len(rows))
		for _, row := range rows {
			selectedRows = append(selectedRows, cloneJSONMap(row.RowData))
		}
		selectedSchemaChanges := make([]*PreviewSchemaChange, 0, len(schemaEvents))
		for _, event := range schemaEvents {
			if event == nil {
				continue
			}
			beforeCols := make([]string, len(event.BeforeColumns))
			copy(beforeCols, event.BeforeColumns)
			afterCols := make([]string, len(event.AfterColumns))
			copy(afterCols, event.AfterColumns)
			change := &PreviewSchemaChange{
				ID:            event.ID,
				EventIndex:    event.EventIndex,
				AfterRowIndex: event.AfterRowIndex,
				SchemaVersion: event.SchemaVersion,
				EventType:     event.EventType,
				IsRestore:     event.IsRestore,
				Statement:     event.Statement,
				BeforeColumns: beforeCols,
				AfterColumns:  afterCols,
				OccurredAt:    event.OccurredAt.UTC().Format(time.RFC3339),
			}
			if len(event.Detail) > 0 {
				change.Detail = cloneAnyMap(event.Detail)
			}
			selectedSchemaChanges = append(selectedSchemaChanges, change)
		}
		selectedCols := append([]string{}, selected.Columns...)
		if len(schemaOrder) > 0 {
			selectedCols = alignPreviewColumnsOrder(selectedCols, schemaOrder, nil)
		}
		schemaChangeCount := selected.SchemaChangeCount
		if len(selectedSchemaChanges) > schemaChangeCount {
			schemaChangeCount = len(selectedSchemaChanges)
		}
		selectedData = &PreviewTableData{
			ID:                  selected.ID,
			TablePath:           selected.TablePath,
			Columns:             append([]string{}, selectedCols...),
			RowCount:            selected.RowCount,
			Rows:                selectedRows,
			SchemaChangeCount:   schemaChangeCount,
			SchemaMismatchCount: selected.SchemaMismatchCount,
			SchemaChanges:       selectedSchemaChanges,
		}
	}
	snapshot := &PreviewSnapshot{
		SessionID:           session.ID,
		JobInstanceID:       jobID,
		PlatformJobID:       session.PlatformJobID,
		EngineJobID:         session.EngineJobID,
		Status:              session.Status,
		RowLimit:            session.RowLimit,
		TimeoutMinutes:      session.TimeoutMinutes,
		TotalRows:           session.TotalRows,
		TableCount:          session.TableCount,
		TotalSchemaChanges:  session.TotalSchemaChanges,
		SchemaMismatchCount: session.SchemaMismatchCount,
		PreviewSinkMode:     strings.TrimSpace(stringValue(instance.ResultPreview, "preview_sink_mode")),
		Truncated:           session.Truncated,
		Tables:              tableData,
		SelectedTable:       selectedData,
	}
	if len(tableData) == 0 {
		snapshot.EmptyReason = "no_preview_rows"
	}
	if instance != nil && instance.ResultPreview != nil {
		if script := strings.TrimSpace(stringValue(instance.ResultPreview, "preview_content")); script != "" {
			snapshot.InjectedScript = script
		}
		if format := strings.TrimSpace(stringValue(instance.ResultPreview, "content_format")); format != "" {
			snapshot.ContentFormat = format
		}
		snapshot.Warnings = stringSliceValue(instance.ResultPreview, "warnings")
		if snapshot.TotalSchemaChanges == 0 {
			snapshot.TotalSchemaChanges = intValueOrZero(instance.ResultPreview, "preview_total_schema_changes")
		}
		if snapshot.SchemaMismatchCount == 0 {
			snapshot.SchemaMismatchCount = intValueOrZero(instance.ResultPreview, "preview_schema_mismatch_count")
		}
		if len(schemaOrder) > 0 {
			previewChanged := false
			if dsVal, ok := instance.ResultPreview["datasets"]; ok {
				datasets := toDatasetSlice(dsVal)
				for _, ds := range datasets {
					if cols := stringSliceValue(ds, "columns"); len(cols) > 0 {
						alignedDsCols := alignPreviewColumnsOrder(cols, schemaOrder, nil)
						if !equalStringSlices(cols, alignedDsCols) {
							ds["columns"] = alignedDsCols
							previewChanged = true
						}
					}
				}
				if previewChanged {
					instance.ResultPreview["datasets"] = datasets
				}
			}
			if cols := stringSliceValue(instance.ResultPreview, "columns"); len(cols) > 0 {
				alignedResCols := alignPreviewColumnsOrder(cols, schemaOrder, nil)
				if !equalStringSlices(cols, alignedResCols) {
					instance.ResultPreview["columns"] = alignedResCols
					previewChanged = true
				}
			}
			if previewChanged {
				_ = s.repo.UpdateJobInstance(ctx, instance)
			}
		}
	}
	return snapshot, nil
}

func (s *Service) GetJobCheckpointSnapshot(
	ctx context.Context,
	jobID uint,
	pipelineID *int,
	limit int,
	status string,
) (*CheckpointSnapshot, error) {
	instance, err := s.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	snapshot := &CheckpointSnapshot{
		JobInstanceID: jobID,
		PlatformJobID: strings.TrimSpace(instance.PlatformJobID),
		EngineJobID:   strings.TrimSpace(instance.EngineJobID),
		Status:        string(instance.Status),
		Available:     false,
		History:       []*EngineCheckpointRecord{},
	}
	if instance.Source == JobSourceExternal {
		unavailable := func() {
			snapshot.Available = false
			snapshot.History = []*EngineCheckpointRecord{}
			snapshot.Overview = nil
			snapshot.EmptyReason = "checkpoint_run_unavailable"
			snapshot.Message = locale.Pick(ctx, "引擎按作业 ID 汇总检查点，无法确认哪些记录属于本次运行。", "The engine aggregates checkpoints by job ID. The records for this run cannot be verified.")
		}
		if instance.ExternalNextID != nil || instance.ExternalRunPending || externalHasPrevious(instance) || !trustedRunStart(ctx, instance) || instance.Status == JobStatusEndedUnknown {
			unavailable()
			return snapshot, nil
		}
		defer func() {
			if (snapshot.Overview != nil || len(snapshot.History) > 0) && (!checkpointInRun(instance, snapshot.Overview, snapshot.History) || s.verifyExternalObservation(ctx, instance, true) != nil) {
				unavailable()
			}
		}()
	}
	if submitSpecExecutionMode(instance.SubmitSpec) == "local" {
		snapshot.EmptyReason = "checkpoint_not_supported_local"
		snapshot.Message = locale.Pick(
			ctx,
			"本地执行模式不支持 Checkpoint 概览。",
			"Checkpoint overview is unavailable for local execution mode.",
		)
		return snapshot, nil
	}
	if isApplicationJob(instance) {
		if isFinalNormalizedJobStatus(instance.Status) {
			snapshot.EmptyReason = "checkpoint_job_finished"
			snapshot.Message = locale.Pick(
				ctx,
				"K8s Application 作业已结束，临时 Master Pod 已退出，实时 Checkpoint 概览不可用。",
				"K8s Application job has finished and its ephemeral Master Pod is no longer running; live checkpoint overview is unavailable.",
			)
			return snapshot, nil
		}
		if s.resolveApplicationJobAccessMode(ctx, instance) == k8s.AccessModeExternal && !s.hasApplicationRestNodePortService(ctx, instance) {
			snapshot.EmptyReason = "checkpoint_endpoint_unreachable"
			snapshot.Message = locale.Pick(
				ctx,
				"当前 K8s 接入模式为外部访问，控制面无法直连作业临时 Master Pod，实时 Checkpoint 概览不可用。",
				"Live checkpoint overview is unavailable in external access mode because the control plane cannot directly reach ephemeral job Master Pods.",
			)
			return snapshot, nil
		}
	}
	if s.engineClient == nil || strings.TrimSpace(instance.EngineJobID) == "" {
		snapshot.EmptyReason = "checkpoint_not_ready"
		snapshot.Message = locale.Pick(
			ctx,
			"Checkpoint 概览尚未就绪。",
			"Checkpoint overview is not ready yet.",
		)
		return snapshot, nil
	}
	endpoint := s.resolveJobEngineEndpoint(ctx, instance)
	if endpoint == nil {
		if isApplicationJob(instance) {
			snapshot.EmptyReason = "checkpoint_endpoint_unreachable"
			snapshot.Message = locale.Pick(
				ctx,
				"当前无法连接到 K8s Application 作业 Master HTTP 端点，实时 Checkpoint 概览不可用。",
				"K8s Application Master HTTP endpoint is currently unavailable; live checkpoint overview cannot be queried.",
			)
			return snapshot, nil
		}
		snapshot.EmptyReason = "checkpoint_not_ready"
		snapshot.Message = locale.Pick(
			ctx,
			"Checkpoint 端点暂不可用。",
			"Checkpoint endpoint is unavailable.",
		)
		return snapshot, nil
	}
	if isEngineEndpointV1(endpoint) {
		snapshot.EmptyReason = "checkpoint_v1_unsupported"
		snapshot.Message = locale.Pick(
			ctx,
			"当前作业运行在 REST V1（5801）兼容模式，不含 Checkpoint 概览与历史接口，需 SeaTunnel 3.1.0 后续版本开启 REST V2 端口。",
			"This job is using REST V1 (5801) compatibility mode, which does not expose checkpoint overview or history endpoints; SeaTunnel versions after 3.1.0 support enabling the REST V2 port.",
		)
		return snapshot, nil
	}
	overview, overviewErr := s.jobCheckpointOverview(ctx, endpoint, instance)
	if overviewErr != nil {
		if isCheckpointFeatureUnsupported(overviewErr) {
			snapshot.EmptyReason = "checkpoint_unsupported"
			snapshot.Message = locale.Pick(
				ctx,
				"仅 SeaTunnel 2.3.13 及以上版本支持 Checkpoint 概览，请升级集群版本。",
				"Checkpoint overview is only supported on SeaTunnel >= 2.3.13. Please upgrade the cluster version.",
			)
			return snapshot, nil
		}
		if isCheckpointEndpointUnavailable(overviewErr) || isApplicationJob(instance) {
			snapshot.EmptyReason = "checkpoint_endpoint_unreachable"
			snapshot.Message = locale.Pick(
				ctx,
				"引擎 Checkpoint HTTP 端点当前不可达（端口未开启或无访问权限），实时 Checkpoint 概览不可用。",
				"Engine checkpoint HTTP endpoint is currently unreachable (port disabled or access denied); live checkpoint overview is unavailable.",
			)
			return snapshot, nil
		}
		return nil, overviewErr
	}
	history, historyErr := s.engineClient.GetJobCheckpointHistory(ctx, endpoint, instance.EngineJobID, pipelineID, limit, status)
	if historyErr != nil {
		if isCheckpointFeatureUnsupported(historyErr) {
			snapshot.EmptyReason = "checkpoint_unsupported"
			snapshot.Message = locale.Pick(
				ctx,
				"仅 SeaTunnel 2.3.13 及以上版本支持 Checkpoint 历史，请升级集群版本。",
				"Checkpoint history is only supported on SeaTunnel >= 2.3.13. Please upgrade the cluster version.",
			)
			snapshot.Overview = overview
			return snapshot, nil
		}
		if isCheckpointEndpointUnavailable(historyErr) || isApplicationJob(instance) {
			snapshot.EmptyReason = "checkpoint_endpoint_unreachable"
			snapshot.Message = locale.Pick(
				ctx,
				"引擎 Checkpoint 历史端点当前不可达（端口未开启或无访问权限），Checkpoint 历史暂不可用。",
				"Engine checkpoint history endpoint is currently unreachable (port disabled or access denied); checkpoint history is unavailable.",
			)
			return snapshot, nil
		}
		return nil, historyErr
	}
	if history == nil {
		history = []*EngineCheckpointRecord{}
	}
	snapshot.Overview = overview
	snapshot.History = history
	if overview == nil || len(overview.Pipelines) == 0 {
		snapshot.EmptyReason = "checkpoint_not_ready"
		snapshot.Message = locale.Pick(
			ctx,
			"当前作业尚未上报任何 Checkpoint 记录。",
			"No checkpoint records have been reported for this job yet.",
		)
	} else {
		snapshot.Available = true
	}
	return snapshot, nil
}

func isCheckpointFeatureUnsupported(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *engineHTTPStatusError
	if errors.As(err, &httpErr) && httpErr.statusCode == http.StatusNotFound {
		return true
	}
	message := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(message, "status=404") ||
		strings.Contains(message, "no context found") ||
		strings.Contains(message, "not supported by legacy engine api")
}

func isCheckpointEndpointUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if isEngineTransportError(err) {
		return true
	}
	var httpErr *engineHTTPStatusError
	if errors.As(err, &httpErr) {
		switch httpErr.statusCode {
		case http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout:
			return true
		}
	}
	lower := strings.ToLower(strings.TrimSpace(err.Error()))
	for _, token := range []string{
		"engine base url is required",
		"engine client is not configured",
		"status=401",
		"status=403",
		"status=502",
		"status=503",
		"status=504",
		"pods/proxy",
		"services/proxy",
		"is forbidden",
		"connection refused",
		"connection reset",
		"i/o timeout",
		"no such host",
		"network is unreachable",
		"context deadline exceeded",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func (s *Service) cleanupExpiredPreviewSessions(ctx context.Context, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = s.previewDataTTL()
	}
	expired, err := s.repo.ListExpiredPreviewSessions(ctx, time.Now().Add(-ttl))
	if err != nil {
		return err
	}
	if len(expired) == 0 {
		return nil
	}
	sessionIDs := make([]uint, 0, len(expired))
	for _, item := range expired {
		if item != nil {
			sessionIDs = append(sessionIDs, item.ID)
		}
	}
	return s.repo.Transaction(ctx, func(tx *Repository) error {
		if err := tx.DeletePreviewSchemaEventsBySessionIDs(ctx, sessionIDs); err != nil {
			return err
		}
		if err := tx.DeletePreviewRowsBySessionIDs(ctx, sessionIDs); err != nil {
			return err
		}
		if err := tx.DeletePreviewTablesBySessionIDs(ctx, sessionIDs); err != nil {
			return err
		}
		return tx.DeletePreviewSessionsByIDs(ctx, sessionIDs)
	})
}

func (s *Service) stopTimedOutPreviewSessions(ctx context.Context) error {
	sessions, err := s.repo.ListTimedOutPreviewSessions(ctx, time.Now())
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if session == nil {
			continue
		}
		instance, getErr := s.repo.GetJobInstanceByID(ctx, session.JobInstanceID)
		if getErr != nil {
			continue
		}
		if instance.Status == JobStatusPending || instance.Status == JobStatusRunning {
			_, _ = s.CancelJob(ctx, instance.ID, false)
		}
		session.Status = "timeout"
		now := time.Now()
		session.FinishedAt = &now
		session.LastError = "preview timed out before reaching completion"
		_ = s.repo.UpdatePreviewSession(ctx, session)
	}
	return nil
}

func (s *Service) SubmitTask(ctx context.Context, id uint, createdBy uint, draft *TaskDraftPayload) (*JobInstance, error) {
	return s.SubmitTaskWithOptions(ctx, id, createdBy, &SubmitOptions{Draft: draft})
}

func (s *Service) SubmitTaskWithOptions(ctx context.Context, id uint, createdBy uint, opts *SubmitOptions) (*JobInstance, error) {
	if err := s.enforceSchedulerScope(ctx, id, 0); err != nil {
		return nil, err
	}
	if attached, err := s.attachExternalRef(ctx, id, opts); err != nil {
		return nil, err
	} else if attached != nil {
		return attached, nil
	}
	return s.submitNewTask(ctx, id, createdBy, opts)
}

func (s *Service) submitNewTask(ctx context.Context, id uint, createdBy uint, opts *SubmitOptions) (*JobInstance, error) {
	if opts == nil {
		opts = &SubmitOptions{}
	}
	task, err := s.getTaskForExecution(ctx, id, opts.Draft)
	if err != nil {
		return nil, err
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, err
	}
	binding, err := s.repo.GetSchedulerBindingByTaskID(ctx, task.ID)
	if err != nil {
		return nil, err
	}
	unlock := s.lockTaskSubmit(task.ID)
	defer unlock()
	if err := s.guardSubmitOutcomePending(ctx, task.ID); err != nil {
		return nil, err
	}
	if err := s.guardTaskActiveJob(ctx, task.ID); err != nil {
		return nil, err
	}
	jobID := s.nextJobID()
	runType := RunTypeRun
	dolphinTriggered := false
	if _, _, ok := parseDolphinExternalRef(opts.externalRef()); ok {
		runType = RunTypeSchedule
		dolphinTriggered = true
	}

	if task.Status != TaskStatusPublished || task.CurrentVersion == 0 || opts.Draft != nil {
		if err := s.requirePublishedProduction(ctx, task, task, true); err != nil {
			return nil, err
		}
	}
	if dolphinTriggered || opts.Draft == nil {
		published, err := s.taskFromCurrentPublishedVersion(ctx, task)
		if err != nil {
			return nil, err
		}
		if err := s.requirePublishedProduction(ctx, task, published, opts.Draft != nil); err != nil {
			return nil, err
		}
		if err := s.validateTargetClusterAllowed(ctx, published.ClusterID); err != nil {
			return nil, err
		}
		task = published
	}
	runtime := buildTaskVariableRuntimeWithOptions(task, jobID, opts, binding)
	if taskExecutionMode(task) == "local" {

		if s.clusterIsKubernetes(ctx, task.ClusterID) {
			return nil, fmt.Errorf("sync: local execution mode is not supported for kubernetes clusters")
		}
		body, format, jobName, buildErr := s.buildSubmitPayload(ctx, task, runtime)
		if buildErr != nil {
			return nil, buildErr
		}
		return s.submitLocalTaskInstance(ctx, task, createdBy, runType, jobID, body, format, jobName, opts)
	}
	return s.submitTaskInstance(ctx, task, createdBy, runType, jobID, false, nil, opts, runtime)
}

func (s *Service) RecoverJob(ctx context.Context, sourceJobID uint, createdBy uint, draft *TaskDraftPayload) (*JobInstance, error) {
	return s.RecoverJobWithOptions(ctx, sourceJobID, createdBy, &RecoverJobOptions{Draft: draft})
}

func (s *Service) RecoverJobWithOptions(ctx context.Context, sourceJobID uint, createdBy uint, opts *RecoverJobOptions) (*JobInstance, error) {
	if opts == nil {
		opts = &RecoverJobOptions{}
	}
	requestedMode, err := parseRestoreMode(opts.RestoreMode)
	if err != nil {
		return nil, err
	}
	draft := opts.Draft

	source, err := s.repo.GetJobInstanceByID(ctx, sourceJobID)
	if err != nil {
		return nil, err
	}
	if source.TaskID == 0 || strings.TrimSpace(source.PlatformJobID) == "" {
		return nil, ErrRecoverSourceRequired
	}
	task, err := s.repo.GetTaskByID(ctx, source.TaskID)
	if err != nil {
		return nil, err
	}
	s.applyTaskDefaults(task)
	if draft != nil {
		task, err = s.getTaskForExecution(ctx, source.TaskID, draft)
		if err != nil {
			return nil, err
		}
	}
	if task.NodeType != TaskNodeTypeFile {
		return nil, ErrTaskNotFile
	}
	if err := s.validateTargetClusterAllowed(ctx, task.ClusterID); err != nil {
		return nil, err
	}
	env, err := s.targetEnvironment(ctx, task.ClusterID)
	if err != nil {
		return nil, err
	}
	production := productionEnvironment(env)
	if production {
		published, err := s.taskFromCurrentPublishedVersion(ctx, task)
		if err != nil || draft != nil || !publishedContentMatches(task, published) {
			return nil, ErrProductionPublishRequired
		}
		task = published
		if err := s.checkProductionLocals(ctx, s.repo, task); err != nil {
			return nil, err
		}
	}
	if draft != nil && task.CurrentVersion == 0 {
		return nil, ErrTaskNotPublished
	}
	if taskExecutionMode(task) == "local" {
		return nil, ErrLocalSavepointUnsupported
	}
	unlock := s.lockTaskSubmit(task.ID)
	defer unlock()
	if err := s.guardSubmitOutcomePending(ctx, task.ID); err != nil {
		return nil, err
	}
	if err := s.guardTaskActiveJob(ctx, task.ID); err != nil {
		return nil, err
	}

	backend, template := s.applicationBackendForCluster(ctx, task.ClusterID)
	plan, err := s.resolveRestorePlan(ctx, source, task, requestedMode, backend != nil && template != nil)
	if err != nil {
		return nil, err
	}
	recoverOpts := &SubmitOptions{
		RestoreJobID:        plan.ApplicationRestoreJobID,
		RestoreMode:         plan.EngineRestoreMode,
		RestoreSourceJobID:  plan.RestoreSourceJobID,
		RestoreSourceStatus: source.Status,
	}
	if draft == nil && !production && source.ClusterID == task.ClusterID && source.SubmitSpec["uses_variables"] != true {
		submittedContent := strings.TrimSpace(stringValue(source.SubmitSpec, "submitted_content"))
		if submittedContent != "" {
			return s.submitTaskInstanceWithPayload(
				ctx,
				task,
				createdBy,
				RunTypeRecover,
				plan.PlatformJobID,
				plan.StartWithSavepoint,
				&source.ID,
				[]byte(submittedContent),
				normalizeSubmitFormat(stringValue(source.SubmitSpec, "submitted_format", "format")),
				strings.TrimSpace(stringValue(source.SubmitSpec, "job_name")),
				recoverOpts,
			)
		}
	}
	return s.submitTaskInstance(ctx, task, createdBy, RunTypeRecover, plan.PlatformJobID, plan.StartWithSavepoint, &source.ID, recoverOpts, nil)
}

func (s *Service) submitTaskInstance(ctx context.Context, task *Task, createdBy uint, runType RunType, platformJobID string, startWithSavepoint bool, recoveredFrom *uint, opts *SubmitOptions, runtime *taskVariableRuntime) (*JobInstance, error) {
	if runtime == nil {
		runtime = buildTaskVariableRuntimeWithOptions(task, platformJobID, opts, nil)
	}
	submitBody, submitFormat, jobName, err := s.buildSubmitPayload(ctx, task, runtime)
	if err != nil {
		return nil, err
	}
	return s.submitTaskInstanceWithPayload(
		ctx,
		task,
		createdBy,
		runType,
		platformJobID,
		startWithSavepoint,
		recoveredFrom,
		submitBody,
		submitFormat,
		jobName,
		opts,
	)
}

func (s *Service) submitTaskInstanceWithPayload(ctx context.Context, task *Task, createdBy uint, runType RunType, platformJobID string, startWithSavepoint bool, recoveredFrom *uint, submitBody []byte, submitFormat string, jobName string, opts *SubmitOptions) (*JobInstance, error) {
	ctx = logger.WithFields(ctx,
		zap.Uint("task_id", task.ID),
		zap.Uint("cluster_id", task.ClusterID),
		zap.String("run_type", string(runType)),
		zap.String("platform_job_id", platformJobID),
		zap.String("job_name", jobName),
		zap.String("trigger_source", triggerSourceForSubmit(runType, opts)),
	)

	if backend, template := s.applicationBackendForCluster(ctx, task.ClusterID); backend != nil && template != nil {
		return s.submitApplicationTaskInstance(
			ctx,
			backend,
			template,
			task,
			createdBy,
			runType,
			platformJobID,
			startWithSavepoint,
			recoveredFrom,
			submitBody,
			submitFormat,
			jobName,
			opts,
		)
	}

	ctx = context.WithoutCancel(ctx)

	submitBody, observability := s.applyObservabilityInjection(ctx, task, submitBody, submitFormat)
	now := time.Now()
	instance := &JobInstance{
		TaskID:                  task.ID,
		TaskVersion:             task.CurrentVersion,
		Mode:                    string(task.Mode),
		RunType:                 runType,
		PlatformJobID:           platformJobID,
		RecoveredFromInstanceID: recoveredFrom,
		Status:                  JobStatusRunning,
		SubmitSpec: JSONMap{
			"mode":                 task.Mode,
			"engine_version":       task.EngineVersion,
			"cluster_id":           task.ClusterID,
			"format":               submitFormat,
			"submitted_content":    task.maskRuntime(string(submitBody)),
			"uses_variables":       task.runtimeVariables,
			"submitted_format":     submitFormat,
			"job_name":             jobName,
			"trigger_source":       triggerSourceForSubmit(runType, opts),
			"platform_job_id":      platformJobID,
			"start_with_savepoint": startWithSavepoint,
			"observability":        observability.toMap(),
			"checkpoint_enabled":   jobCheckpointEnabled(task.Mode, submitBody),

			submitStopTimeoutSecsKey: int(effectiveStopTimeout(task) / time.Second),
		},
		StartedAt: &now,
		CreatedBy: createdBy,
	}
	applySubmitOptionsToInstance(instance, opts)
	if s.engineClient != nil && s.runtimeResolver != nil {
		endpoint, err := s.runtimeResolver.ResolveEngineEndpoint(ctx, task.ClusterID, task.Definition)
		if err != nil {
			logger.Warn(ctx, "sync job submit endpoint resolution failed", zap.Error(err))
			s.recordFailedDolphinSubmit(ctx, instance, err)
			s.reportSubmitFailed(ctx, task, instance, err)
			return nil, err
		}
		if s.executionTargetResolver != nil {
			if target, targetErr := s.executionTargetResolver.ResolveExecutionTarget(ctx, task.ClusterID, task.Definition); targetErr == nil && target != nil {
				instance.SubmitSpec["target_node_id"] = target.NodeID
				instance.SubmitSpec["target_host_id"] = target.HostID
				instance.SubmitSpec["target_agent_id"] = target.AgentID
				instance.SubmitSpec["install_dir"] = target.InstallDir
			}
		}
		defer s.trackInflightSubmit(platformJobID)()
		logger.Info(ctx, "sync job submit started",
			zap.String("format", submitFormat),
			zap.Bool("start_with_savepoint", startWithSavepoint),
			zap.String("restore_mode", opts.restoreMode()),
			zap.String("restore_source_job_id", opts.restoreSourceJobID()),
		)
		submitStartedAt := time.Now()
		resp, err := s.engineClient.Submit(ctx, &EngineSubmitRequest{
			Endpoint:           endpoint,
			Format:             submitFormat,
			JobID:              platformJobID,
			JobName:            jobName,
			StartWithSavepoint: startWithSavepoint,
			RestoreMode:        opts.restoreMode(),
			RestoreSourceJobID: opts.restoreSourceJobID(),
			Body:               submitBody,
		})
		err = s.classifySubmitError(ctx, task.ClusterID, err)
		err = classifyRestoreSubmitError(ctx, runType, opts.restoreMode(), opts.restoreSourceStatus(), err)
		if err != nil {

			var unknownErr *EngineCallUnknownError
			if errors.As(err, &unknownErr) && strings.TrimSpace(platformJobID) != "" {
				masked := *unknownErr
				masked.Cause = task.maskRuntimeError(unknownErr.Cause)
				return s.recordUnknownSubmitOutcome(ctx, task, instance, endpoint, &masked)
			}
			err = task.maskRuntimeError(err)
			logger.Error(ctx, "sync job submit failed", zap.Int64("elapsed_ms", time.Since(submitStartedAt).Milliseconds()), zap.Error(err))
			s.recordFailedDolphinSubmit(ctx, instance, err)
			s.reportSubmitFailed(ctx, task, instance, err)
			return nil, err
		}
		logger.Info(ctx, "sync job submit accepted",
			zap.String("engine_job_id", strings.TrimSpace(resp.JobID)),
			zap.String("engine_api_mode", defaultString(resp.APIMode, "v2")),
			zap.Int64("elapsed_ms", time.Since(submitStartedAt).Milliseconds()),
		)
		instance.EngineJobID = strings.TrimSpace(resp.JobID)
		instance.SubmitSpec["engine_api_mode"] = defaultString(resp.APIMode, "v2")
		instance.SubmitSpec["engine_base_url"] = defaultString(resp.EndpointBaseURL, endpoint.BaseURL)
		if resp.EngineURL != "" {
			instance.SubmitSpec["engine_url"] = resp.EngineURL
		}
		if resp.EngineMethod != "" {
			instance.SubmitSpec["engine_method"] = resp.EngineMethod
		}
		if strings.EqualFold(defaultString(resp.APIMode, "v2"), "v1") {
			instance.SubmitSpec["engine_legacy_base_url"] = defaultString(resp.EndpointBaseURL, endpoint.LegacyURL)
		} else if endpoint.ContextPath != "" {
			instance.SubmitSpec["engine_context_path"] = endpoint.ContextPath
		}
	} else {
		instance.EngineJobID = platformJobID
	}
	if err := s.repo.CreateJobInstance(ctx, instance); err != nil {
		logger.Error(ctx, "sync job submit persistence failed", zap.String("engine_job_id", instance.EngineJobID), zap.Error(err))
		return nil, err
	}

	select {
	case s.sourceIndexSubmitted <- instance.ID:
	default:
	}
	s.registerEventExpectation(ctx, instance, task.ClusterID)
	s.reportSubmitSucceeded(ctx, task, instance)
	return instance, nil
}

func (s *Service) ListJobs(ctx context.Context, filter *JobFilter) ([]*JobInstance, int64, error) {
	jobs, total, err := s.repo.ListJobInstances(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	for _, job := range jobs {
		s.decorateJobRuntime(job)
	}
	return jobs, total, nil
}

func (s *Service) GetJob(ctx context.Context, id uint) (*JobInstance, error) {
	return s.repo.GetJobInstanceByID(ctx, id)
}

func (s *Service) RefreshJobByID(ctx context.Context, id uint) (*JobInstance, error) {
	instance, err := s.repo.GetJobInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.refreshJobInstance(ctx, instance)
}

func (s *Service) CancelJob(ctx context.Context, id uint, stopWithSavepoint bool) (*JobInstance, error) {

	ctx = context.WithoutCancel(ctx)
	instance, err := s.repo.GetJobInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.cancelJobInstance(ctx, instance, stopWithSavepoint)
}

func (s *Service) cancelJobInstance(ctx context.Context, instance *JobInstance, stopWithSavepoint bool) (*JobInstance, error) {
	id := instance.ID
	if isFinalNormalizedJobStatus(instance.Status) {
		return nil, ErrJobAlreadyFinished
	}
	if err := s.verifyExternalRun(ctx, instance); err != nil {
		return nil, err
	}
	if stopWithSavepoint && submitSpecExecutionMode(instance.SubmitSpec) == "local" {
		return nil, ErrLocalSavepointUnsupported
	}
	isDoingSavepoint := instance.Status == JobStatusDoingSavepoint || strings.EqualFold(strings.TrimSpace(stringValue(instance.ResultPreview, "job_status")), "DOING_SAVEPOINT")
	stopping := instance.Status == JobStatusCancelRequested || instance.Status == JobStatusCancelling || instance.Status == JobStatusDoingSavepoint
	override := stopping && instance.Source == JobSourceExternal && !stopWithSavepoint && isDoingSavepoint
	if stopping && !override {
		if !stopWithSavepoint && isDoingSavepoint {
			now := time.Now().UTC()
			if submitSpecExecutionMode(instance.SubmitSpec) == "local" {
				_ = s.stopLocalJob(ctx, instance)
			} else if isApplicationJob(instance) {
				if backend, template := s.applicationBackendForJob(ctx, instance); backend != nil && template != nil {
					_, _ = backend.Cancel(ctx, template, instance, false)
				}
				if ephID := uintValue(instance.SubmitSpec, submitSpecEphemeralClusterID); ephID > 0 && s.appClusterProvider != nil {
					_ = s.appClusterProvider.UpdateEphemeralAppClusterStatus(ctx, ephID, clusterapp.ClusterStatusStopped, "", "", &now)
				}
			} else if s.engineClient != nil && strings.TrimSpace(instance.EngineJobID) != "" {
				if endpoint := s.resolveJobEngineEndpoint(ctx, instance); endpoint != nil {
					_ = s.engineClient.StopJob(ctx, endpoint, instance.EngineJobID, false)
				}
			}
			instance.Status = JobStatusCanceled
			instance.ErrorMessage = ""
			instance.FinishedAt = &now
			if instance.ResultPreview == nil {
				instance.ResultPreview = JSONMap{}
			}
			instance.ResultPreview["job_status"] = "CANCELED"
			if isApplicationJob(instance) {
				s.archiveApplicationTerminalSnapshots(ctx, instance, "")
				s.untrackFastReconcileAppJob(instance.ID)
			}
			_ = s.repo.UpdateJobStatus(ctx, instance.ID, []JobStatus{JobStatusCancelRequested, JobStatusCancelling, JobStatusDoingSavepoint}, applyJobDerivedUpdates(instance, map[string]any{
				"status":         instance.Status,
				"finished_at":    instance.FinishedAt,
				"result_preview": instance.ResultPreview,
				"error_message":  "",
			}))
			_ = s.syncExecutionFromJob(ctx, instance)
			return instance, nil
		}
		return instance, nil
	}
	previousStatus := instance.Status
	s.applyCancelDeadline(ctx, instance, time.Now().UTC())
	allowed := []JobStatus{JobStatusPending, JobStatusRunning, JobStatusFailing}
	if override {
		allowed = []JobStatus{previousStatus}
	}
	if err := s.repo.updateObservedJob(ctx, instance, allowed, applyJobDerivedUpdates(instance, map[string]any{
		"status":         JobStatusCancelRequested,
		"error_message":  "",
		"result_preview": instance.ResultPreview,
	})); err != nil {
		if instance.Source != JobSourceExternal && errors.Is(err, ErrJobStatusChanged) {
			return s.repo.GetJobInstanceByID(ctx, id)
		}
		return nil, err
	}
	instance.Status = JobStatusCancelRequested
	instance.ErrorMessage = ""

	cancelFailed := func(cause error) error {
		if restoreErr := s.restoreJobAfterCancelFailure(ctx, instance, previousStatus); restoreErr != nil && instance.Source == JobSourceExternal {
			return errors.Join(cause, restoreErr)
		}
		return cause
	}
	targetStatus := JobStatusCancelling
	var stopUnknownErr error
	if submitSpecExecutionMode(instance.SubmitSpec) == "local" {
		if err := s.stopLocalJob(ctx, instance); err != nil {
			return nil, cancelFailed(err)
		}
		targetStatus = JobStatusCanceled
	} else if isApplicationJob(instance) {
		backend, template := s.applicationBackendForJob(ctx, instance)
		if backend == nil || template == nil {
			return nil, cancelFailed(ErrExecutionTargetUnavailable)
		}
		cancelOut, cancelErr := backend.Cancel(ctx, template, instance, stopWithSavepoint)
		if cancelErr != nil {
			return nil, cancelFailed(cancelErr)
		}
		if cancelOut != nil && cancelOut.Completed {
			targetStatus = JobStatusCanceled
			s.archiveApplicationTerminalSnapshots(ctx, instance, "")
			s.untrackFastReconcileAppJob(instance.ID)
			if ephID := uintValue(instance.SubmitSpec, submitSpecEphemeralClusterID); ephID > 0 && s.appClusterProvider != nil {
				doneAt := time.Now().UTC()
				_ = s.appClusterProvider.UpdateEphemeralAppClusterStatus(ctx, ephID, clusterapp.ClusterStatusStopped, "", "", &doneAt)
			}
		} else if stopWithSavepoint {
			targetStatus = JobStatusDoingSavepoint
		}
	} else {
		if s.engineClient == nil || strings.TrimSpace(instance.EngineJobID) == "" {
			return nil, cancelFailed(ErrExecutionTargetUnavailable)
		}
		endpoint := s.resolveJobEngineEndpoint(ctx, instance)
		if endpoint == nil {
			return nil, cancelFailed(ErrExecutionTargetUnavailable)
		}
		if err := s.engineClient.StopJob(ctx, endpoint, instance.EngineJobID, stopWithSavepoint); err != nil {
			if !errors.Is(err, ErrEngineCallOutcomeUnknown) {
				return nil, cancelFailed(err)
			}
			stopUnknownErr = err
			logger.WarnF(ctx, "[Sync] engine stop outcome unknown, keeping job cancelling: job=%d engine_job_id=%s err=%v",
				instance.ID, instance.EngineJobID, err)
		}
		if stopWithSavepoint {
			targetStatus = JobStatusDoingSavepoint
		}
	}

	now := time.Now().UTC()
	err := s.saveStopResult(ctx, instance, []JobStatus{JobStatusCancelRequested}, func(instance *JobInstance) map[string]any {
		instance.Status = targetStatus
		instance.ErrorMessage = ""
		if !isFinalNormalizedJobStatus(targetStatus) {
			instance.FinishedAt = nil
			instance.ResultPreview = mergeJobRuntimeInfo(instance.ResultPreview, &EngineJobInfo{
				JobID:     instance.EngineJobID,
				JobName:   strings.TrimSpace(stringValue(instance.SubmitSpec, "job_name")),
				JobStatus: cancelRequestedRuntimeStatus(stopWithSavepoint),
			})
		} else {
			instance.FinishedAt = &now
			instance.ResultPreview = mergeJobRuntimeInfo(instance.ResultPreview, &EngineJobInfo{
				JobID:        instance.EngineJobID,
				JobName:      strings.TrimSpace(stringValue(instance.SubmitSpec, "job_name")),
				JobStatus:    "CANCELED",
				FinishedTime: now.Format(time.RFC3339),
			})
		}
		if stopUnknownErr != nil {
			instance.ResultPreview[cancelOutcomeKey] = cancelOutcomeUnknown
			instance.ResultPreview[cancelErrorKey] = audit.RedactText(stopUnknownErr.Error())
		}
		return map[string]any{
			"status":         instance.Status,
			"finished_at":    instance.FinishedAt,
			"result_preview": instance.ResultPreview,
			"error_message":  "",
		}
	})
	if err != nil {
		if instance.Source != JobSourceExternal && errors.Is(err, ErrJobStatusChanged) {
			return s.repo.GetJobInstanceByID(ctx, id)
		}
		return nil, err
	}
	if err := s.syncExecutionFromJob(ctx, instance); err != nil {
		return nil, err
	}
	return instance, nil
}

func (s *Service) restoreJobAfterCancelFailure(ctx context.Context, instance *JobInstance, previousStatus JobStatus) error {
	if instance == nil {
		return nil
	}
	err := s.saveStopResult(ctx, instance, []JobStatus{JobStatusCancelRequested}, func(job *JobInstance) map[string]any {
		return map[string]any{
			"status":        previousStatus,
			"error_message": "cancel request failed",
			"finished_at":   nil,
		}
	})
	if err != nil {
		return err
	}
	instance.Status = previousStatus
	instance.ErrorMessage = "cancel request failed"
	instance.FinishedAt = nil
	return s.syncExecutionFromJob(ctx, instance)
}

func cancelRequestedRuntimeStatus(stopWithSavepoint bool) string {
	if stopWithSavepoint {
		return "DOING_SAVEPOINT"
	}
	return "CANCEL_REQUESTED"
}

func (s *Service) validateParent(ctx context.Context, parentID *uint) (*uint, error) {
	if parentID == nil || *parentID == 0 {
		return nil, nil
	}
	parent, err := s.repo.GetTaskByID(ctx, *parentID)
	if err != nil {
		return nil, err
	}
	s.applyTaskDefaults(parent)
	if parent.NodeType != TaskNodeTypeFolder {
		return nil, ErrParentTaskNotFolder
	}
	return parentID, nil
}

func (s *Service) validateParentForTask(ctx context.Context, taskID uint, nodeType TaskNodeType, parentID *uint) (*uint, error) {
	validatedParentID, err := s.validateParent(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if validatedParentID == nil || *validatedParentID == 0 {
		return nil, nil
	}
	if *validatedParentID == taskID {
		return nil, ErrTaskParentCycle
	}
	if nodeType != TaskNodeTypeFolder {
		return validatedParentID, nil
	}
	cursor := validatedParentID
	for cursor != nil && *cursor != 0 {
		if *cursor == taskID {
			return nil, ErrTaskParentCycle
		}
		parent, err := s.repo.GetTaskByID(ctx, *cursor)
		if err != nil {
			return nil, err
		}
		cursor = parent.ParentID
	}
	return validatedParentID, nil
}

func (s *Service) applyTaskDefaults(task *Task) {
	if task == nil {
		return
	}
	if task.NodeType == "" {
		task.NodeType = TaskNodeTypeFile
	}
	if task.ContentFormat == "" {
		task.ContentFormat = ContentFormatHOCON
	}
	if task.Mode == "" {
		task.Mode = TaskModeBatch
	}
	if task.Definition == nil {
		task.Definition = JSONMap{}
	}
}

func (s *Service) nextJobID() string {
	if s.jobIDGenerator == nil {
		s.jobIDGenerator = NewJobIDGenerator()
	}
	return s.jobIDGenerator.NextJobID()
}

func (s *Service) previewJobName(task *Task) string {
	base := strings.TrimSpace(task.JobName)
	if base == "" {
		base = strings.TrimSpace(task.Name)
	}
	if base == "" {
		base = "sync-preview"
	}
	return base + "-preview"
}

func normalizeTaskMode(raw string) (TaskMode, error) {
	switch strings.TrimSpace(raw) {
	case "", string(TaskModeBatch):
		return TaskModeBatch, nil
	case string(TaskModeStreaming):
		return TaskModeStreaming, nil
	default:
		return "", ErrInvalidTaskMode
	}
}

func normalizeTaskName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", ErrTaskNameRequired
	}
	if !safeTaskNamePattern.MatchString(name) {
		return "", ErrTaskNameInvalid
	}
	return name, nil
}

func normalizeNodeType(raw string) (TaskNodeType, error) {
	switch strings.TrimSpace(raw) {
	case "", string(TaskNodeTypeFile):
		return TaskNodeTypeFile, nil
	case string(TaskNodeTypeFolder):
		return TaskNodeTypeFolder, nil
	default:
		return "", ErrInvalidNodeType
	}
}

func normalizeContentFormat(raw string) (ContentFormat, error) {
	switch normalizeSubmitFormat(raw) {
	case "hocon":
		return ContentFormatHOCON, nil
	case "json":
		return ContentFormatJSON, nil
	default:
		return "", ErrInvalidContentFormat
	}
}

func cloneJSONMap(src JSONMap) JSONMap {
	if src == nil {
		return JSONMap{}
	}
	cloned := make(JSONMap, len(src))
	for k, v := range src {
		cloned[k] = v
	}
	return cloned
}

func (s *Service) decorateTaskScheduleMetadata(ctx context.Context, tasks []*Task) error {
	if len(tasks) == 0 {
		return nil
	}
	taskIDs := make([]uint, 0, len(tasks))
	for _, task := range tasks {
		if task == nil {
			continue
		}
		taskIDs = append(taskIDs, task.ID)
		cfg, err := parseTaskSchedule(task.Definition)
		if err != nil || cfg == nil {
			continue
		}
		task.ScheduleEnabled = cfg.Enabled
		task.ScheduleCronExpr = cfg.CronExpr
		task.ScheduleTimezone = cfg.Timezone
		if cfg.Enabled && strings.TrimSpace(cfg.CronExpr) != "" {
			nextRun, nextErr := schedulex.NextRun(cfg.CronExpr, time.Now(), cfg.Timezone)
			if nextErr == nil {
				task.ScheduleNextTriggeredAt = nextRun
			}
		}
	}
	latestScheduled, err := s.repo.GetLatestScheduledJobInstancesByTaskIDs(ctx, taskIDs)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if task == nil {
			continue
		}
		job := latestScheduled[task.ID]
		if job == nil {
			continue
		}
		if job.StartedAt != nil {
			task.ScheduleLastTriggeredAt = job.StartedAt
			continue
		}
		createdAt := job.CreatedAt
		task.ScheduleLastTriggeredAt = &createdAt
	}
	return nil
}

func buildTaskTree(tasks []*Task) []*TaskTreeNode {
	nodes := make(map[uint]*TaskTreeNode, len(tasks))
	roots := make([]*TaskTreeNode, 0)
	for _, task := range tasks {
		nodes[task.ID] = &TaskTreeNode{
			ID:                      task.ID,
			ParentID:                task.ParentID,
			NodeType:                task.NodeType,
			Name:                    task.Name,
			Description:             task.Description,
			ClusterID:               task.ClusterID,
			EngineVersion:           task.EngineVersion,
			Mode:                    task.Mode,
			Status:                  task.Status,
			ContentFormat:           task.ContentFormat,
			Content:                 task.Content.String(),
			JobName:                 task.JobName,
			Definition:              cloneJSONMap(task.Definition),
			SortOrder:               task.SortOrder,
			CurrentVersion:          task.CurrentVersion,
			ScheduleEnabled:         task.ScheduleEnabled,
			ScheduleCronExpr:        task.ScheduleCronExpr,
			ScheduleTimezone:        task.ScheduleTimezone,
			ScheduleLastTriggeredAt: task.ScheduleLastTriggeredAt,
			ScheduleNextTriggeredAt: task.ScheduleNextTriggeredAt,
			CreatedBy:               task.CreatedBy,
			CanEdit:                 task.CanEdit,
			CanRun:                  task.CanRun,
			IsOwner:                 task.IsOwner,
			IsCollaborator:          task.IsCollaborator,
			IsPublicTask:            task.IsPublicTask,
			AccessLevel:             task.AccessLevel(),
			Children:                []*TaskTreeNode{},
		}
	}
	for _, task := range tasks {
		node := nodes[task.ID]
		if task.ParentID != nil {
			if parent, ok := nodes[*task.ParentID]; ok {
				parent.Children = append(parent.Children, node)
				continue
			}
		}
		roots = append(roots, node)
	}
	sortTreeNodes(roots)
	return roots
}

func collectTaskSubtreeIDs(tasks []*Task, rootID uint) []uint {
	if len(tasks) == 0 {
		return nil
	}
	childrenByParent := make(map[uint][]uint)
	for _, task := range tasks {
		if task.ParentID != nil {
			childrenByParent[*task.ParentID] = append(childrenByParent[*task.ParentID], task.ID)
		}
	}
	result := make([]uint, 0)
	stack := []uint{rootID}
	seen := make(map[uint]struct{})
	for len(stack) > 0 {
		last := len(stack) - 1
		current := stack[last]
		stack = stack[:last]
		if _, ok := seen[current]; ok {
			continue
		}
		seen[current] = struct{}{}
		result = append(result, current)
		stack = append(stack, childrenByParent[current]...)
	}
	return result
}

func sortTreeNodes(nodes []*TaskTreeNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].SortOrder != nodes[j].SortOrder {
			return nodes[i].SortOrder < nodes[j].SortOrder
		}
		if nodes[i].NodeType != nodes[j].NodeType {
			return nodes[i].NodeType < nodes[j].NodeType
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})
	for _, node := range nodes {
		if len(node.Children) > 0 {
			sortTreeNodes(node.Children)
		}
	}
}

func toJSONMapSlice(value interface{}) []JSONMap {
	items, ok := value.([]interface{})
	if !ok {
		return []JSONMap{}
	}
	result := make([]JSONMap, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]interface{}); ok {
			result = append(result, JSONMap(m))
		}
	}
	return result
}

func toJSONMapSliceFromMaps(items []map[string]interface{}) []JSONMap {
	result := make([]JSONMap, 0, len(items))
	for _, item := range items {
		result = append(result, JSONMap(item))
	}
	return result
}

func structToJSONMap(value interface{}) (JSONMap, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var result JSONMap
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func extractWebUIDAGNodes(vertexInfoMap map[string]ConfigToolWebUIDAGVertexInfo, includeDetails bool) []JSONMap {
	type keyedVertex struct {
		key   string
		value ConfigToolWebUIDAGVertexInfo
	}
	keyed := make([]keyedVertex, 0, len(vertexInfoMap))
	for key, value := range vertexInfoMap {
		keyed = append(keyed, keyedVertex{key: key, value: value})
	}
	sort.SliceStable(keyed, func(i, j int) bool {
		if keyed[i].value.VertexID != keyed[j].value.VertexID {
			return keyed[i].value.VertexID < keyed[j].value.VertexID
		}
		return keyed[i].key < keyed[j].key
	})
	nodes := make([]JSONMap, 0, len(keyed))
	for _, item := range keyed {
		node := JSONMap{
			"id":            item.value.VertexID,
			"vertexId":      item.value.VertexID,
			"name":          item.value.ConnectorType,
			"type":          item.value.Type,
			"connectorType": item.value.ConnectorType,
			"tablePaths":    append([]string{}, item.value.TablePaths...),
		}
		if includeDetails {
			if item.value.SourceMetadata != nil {
				node["sourceMetadata"] = item.value.SourceMetadata
			}
			node["tableColumns"] = item.value.TableColumns
			node["tableSchemas"] = item.value.TableSchemas
			node["saveModePreviews"] = item.value.SaveModePreviews
			node["saveModeWarnings"] = append([]string{}, item.value.SaveModeWarnings...)
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func extractWebUIDAGEdges(pipelineEdges map[string][]ConfigToolWebUIDAGEdge) []JSONMap {
	keys := make([]string, 0, len(pipelineEdges))
	for key := range pipelineEdges {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	edges := make([]JSONMap, 0)
	for _, pipelineID := range keys {
		for _, edge := range pipelineEdges[pipelineID] {
			edges = append(edges, JSONMap{
				"pipelineId":     pipelineID,
				"inputVertexId":  edge.InputVertexID,
				"targetVertexId": edge.TargetVertexID,
				"source":         edge.InputVertexID,
				"target":         edge.TargetVertexID,
			})
		}
	}
	return edges
}

func (s *Service) usesLegacyPluginIOKeys(ctx context.Context, clusterID uint) bool {
	if s == nil || s.clusterVersionProvider == nil || clusterID == 0 {
		return false
	}
	version, err := s.clusterVersionProvider.GetClusterVersion(ctx, clusterID)
	if err != nil {
		return false
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return false
	}
	return seatunnel.CompareVersions(version, "2.3.9") < 0
}

func rewritePluginIOKeysForLegacy(content string, legacy bool) string {
	if !legacy || strings.TrimSpace(content) == "" {
		return content
	}
	replacer := strings.NewReplacer(
		"plugin_input", "source_table_name",
		"plugin_output", "result_table_name",
	)
	return replacer.Replace(content)
}

func (s *Service) buildSubmitPayload(ctx context.Context, task *Task, runtime *taskVariableRuntime) ([]byte, string, string, error) {
	if task == nil {
		return nil, "", "", fmt.Errorf("sync: task is required")
	}
	format := normalizeSubmitFormat(string(task.ContentFormat))
	jobName := strings.TrimSpace(task.JobName)
	if jobName == "" {
		jobName = strings.TrimSpace(task.Name)
	}
	resolvedContent, err := s.resolveTaskContent(ctx, task, runtime)
	if err != nil {
		return nil, "", "", err
	}
	if raw := strings.TrimSpace(resolvedContent); raw != "" {
		return []byte(raw), format, jobName, nil
	}
	if payload := mapValue(task.Definition, "pipeline_json", "config_json"); payload != nil {
		body, err := jsonMarshal(payload)
		if err != nil {
			return nil, "", "", err
		}
		resolved, err := s.resolveTemplate(ctx, task, string(body), runtime)
		return []byte(resolved), "json", jobName, err
	}
	return nil, "", "", ErrTaskDefinitionEmpty
}

func hasRawPreviewPipelineOverride(definition JSONMap) bool {
	if definition == nil {
		return false
	}
	if strings.TrimSpace(stringValue(definition, "preview_pipeline_text", "preview_config_text")) != "" {
		return true
	}
	return mapValue(definition, "preview_pipeline_json", "preview_config_json") != nil
}

func buildPreviewPayload(definition JSONMap) ([]byte, string) {
	if definition == nil {
		return nil, ""
	}
	if raw := strings.TrimSpace(stringValue(definition, "preview_pipeline_text", "preview_config_text")); raw != "" {
		return []byte(raw), normalizeSubmitFormat(stringValue(definition, "preview_format", "format"))
	}
	if payload := mapValue(definition, "preview_pipeline_json", "preview_config_json"); payload != nil {
		body, err := jsonMarshal(payload)
		if err == nil {
			return body, "json"
		}
	}
	return nil, ""
}

func (s *Service) buildConfigToolContentRequest(ctx context.Context, task *Task, runtime *taskVariableRuntime) (*ConfigToolContentRequest, error) {
	if task == nil {
		return nil, ErrTaskDefinitionEmpty
	}
	resolvedContent, err := s.resolveTaskContent(ctx, task, runtime)
	if err != nil {
		return nil, err
	}
	req := &ConfigToolContentRequest{
		ContentFormat: normalizeSubmitFormat(string(task.ContentFormat)),
		Variables:     stringSliceValue(task.Definition, "variables"),
	}
	if parallelism, ok := intValue(task.Definition, "analysis_parallelism"); ok {
		req.AnalysisParallelism = parallelism
	}
	if raw := strings.TrimSpace(resolvedContent); raw != "" {
		req.Content = raw
		return req, nil
	}
	if path := strings.TrimSpace(stringValue(task.Definition, "file_path", "config_file_path")); path != "" {
		req.FilePath = path
		return req, nil
	}
	return nil, ErrTaskDefinitionEmpty
}

func (s *Service) derivePreviewPayload(ctx context.Context, task *Task, platformJobID string, opts *PreviewTaskRequest) ([]byte, string, *ConfigToolPreviewResponse, error) {
	if payload, format := buildPreviewPayload(task.Definition); len(payload) > 0 {
		resolved, err := s.resolveTemplate(ctx, task, string(payload), buildTaskVariableRuntime(task, platformJobID))
		return []byte(resolved), format, nil, err
	}
	if s.configToolClient == nil || s.configToolResolver == nil {
		return nil, "", nil, nil
	}
	endpoint, err := s.configToolResolver.ResolveConfigToolEndpoint(ctx, task.ClusterID, task.Definition)
	if err != nil {
		return nil, "", nil, nil
	}
	req, sinkSpec, err := s.buildConfigToolPreviewRequestWithSink(ctx, task, platformJobID, opts)
	if err != nil {
		return nil, "", nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(stringValue(task.Definition, "preview_mode")))
	if opts != nil && strings.TrimSpace(opts.Mode) != "" {
		mode = strings.ToLower(strings.TrimSpace(opts.Mode))
	}
	var resp *ConfigToolPreviewResponse
	switch mode {
	case "", "unified":
		resp, err = s.configToolClient.DeriveUnifiedPreview(ctx, endpoint, req)
		if err != nil && isConfigToolNotFoundError(err) {
			fallbackReq := *req
			fallbackReq.PreviewSink = nil
			sinkSpec.Mode = previewSinkModeFallback
			switch {
			case strings.TrimSpace(fallbackReq.TransformNodeID) != "" || fallbackReq.TransformIndex != nil:
				sinkSpec.Warnings = mergePreviewWarnings(sinkSpec.Warnings, []string{
					locale.Pick(
						ctx,
						"当前节点 stx-java-proxy 暂不支持 unified 预览接口，已自动回退到 HTTP 预览模式",
						"Cluster stx-java-proxy does not support the unified preview endpoint yet; falling back to HTTP preview mode",
					),
				})
				resp, err = s.configToolClient.DeriveTransformPreview(ctx, endpoint, &fallbackReq)
			case previewContentHasTransforms(fallbackReq.Content, fallbackReq.ContentFormat):
				return nil, "", nil, fmt.Errorf(
					"sync: %s",
					locale.Pick(
						ctx,
						"当前节点 stx-java-proxy 版本过旧，不支持 unified 预览；任务包含 Transform 节点，请先升级 stx-java-proxy 后再试",
						"Cluster stx-java-proxy is too old to support unified preview for tasks with transforms; please upgrade stx-java-proxy and retry",
					),
				)
			default:
				sinkSpec.Warnings = mergePreviewWarnings(sinkSpec.Warnings, []string{
					locale.Pick(
						ctx,
						"当前节点 stx-java-proxy 暂不支持 unified 预览接口，已自动回退到 HTTP 预览模式",
						"Cluster stx-java-proxy does not support the unified preview endpoint yet; falling back to HTTP preview mode",
					),
				})
				resp, err = s.configToolClient.DeriveSourcePreview(ctx, endpoint, &fallbackReq)
			}
		}
	case "source":
		resp, err = s.configToolClient.DeriveSourcePreview(ctx, endpoint, req)
	case "transform":
		resp, err = s.configToolClient.DeriveTransformPreview(ctx, endpoint, req)
	default:
		return nil, "", nil, ErrInvalidPreviewMode
	}
	if err != nil {
		return nil, "", nil, task.maskRuntimeError(err)
	}
	if resp == nil || !resp.OK || strings.TrimSpace(resp.Content) == "" {
		return nil, "", nil, fmt.Errorf("sync: preview derive returned empty content")
	}
	resp.Warnings = mergePreviewWarnings(sinkSpec.Warnings, resp.Warnings)
	if strings.TrimSpace(resp.PreviewSinkMode) == "" {
		if previewContentUsesDedicatedSink(resp.Content, resp.ContentFormat) {
			resp.PreviewSinkMode = previewSinkModeDedicated
		} else {
			resp.PreviewSinkMode = previewSinkModeFallback
		}
	}
	resp.Content = rewritePluginIOKeysForLegacy(resp.Content, s.usesLegacyPluginIOKeys(ctx, task.ClusterID))
	body := []byte(resp.Content)
	masked, err := maskConfigResponse(task, resp)
	if err != nil {
		return nil, "", nil, err
	}
	return body, normalizeSubmitFormat(resp.ContentFormat), masked, nil
}

func (s *Service) lockPreviewSession(sessionID uint) func() {
	if s == nil || sessionID == 0 {
		return func() {}
	}
	val, _ := s.previewCollectLocks.LoadOrStore(sessionID, &gosync.Mutex{})
	mu := val.(*gosync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func previewContentHasTransforms(content, format string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(format), string(ContentFormatJSON)) || strings.HasPrefix(trimmed, "{") {
		var root map[string]interface{}
		if err := json.Unmarshal([]byte(trimmed), &root); err == nil {
			switch val := root["transform"].(type) {
			case []interface{}:
				return len(val) > 0
			case map[string]interface{}:
				return len(val) > 0
			default:
				return false
			}
		}
	}
	section := extractTopLevelSection(trimmed, "transform")
	if section == "" {
		return false
	}
	openIdx := strings.IndexByte(section, '{')
	closeIdx := strings.LastIndexByte(section, '}')
	if openIdx < 0 || closeIdx <= openIdx {
		return false
	}
	inner := section[openIdx+1 : closeIdx]
	for _, line := range strings.Split(inner, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
			continue
		}
		return true
	}
	return false
}

func previewContentUsesDedicatedSink(content, format string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(format), string(ContentFormatJSON)) || strings.HasPrefix(trimmed, "{") {
		var root map[string]interface{}
		if err := json.Unmarshal([]byte(trimmed), &root); err == nil {
			if sinks, ok := root["sink"].([]interface{}); ok {
				for _, item := range sinks {
					m, ok := item.(map[string]interface{})
					if !ok {
						continue
					}
					if strings.EqualFold(strings.TrimSpace(stringValue(JSONMap(m), "plugin_name")), "StxPreview") {
						return true
					}
				}
			}
		}
	}
	return strings.Contains(trimmed, "StxPreview {") || strings.Contains(trimmed, "StxPreview{")
}

func isConfigToolNotFoundError(err error) bool {
	var ctErr *ConfigToolError
	return errors.As(err, &ctErr) && ctErr.StatusCode == http.StatusNotFound
}

func (s *Service) resolveClusterCallbackBaseURL(ctx context.Context, clusterID uint) string {
	isK8s := s.isKubernetesClusterForEvents(ctx, clusterID)
	var override string
	if isK8s {
		override = s.resolveK8sCallbackOverride(ctx, clusterID)
	}
	return s.resolveCallbackBaseURL(ctx, isK8s, override)
}

func (s *Service) resolvePreviewCollectURL(ctx context.Context, clusterID uint, rawURL string, opts *PreviewTaskRequest) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL != "" && !controlplaneurl.IsLoopbackURL(rawURL) && !controlplaneurl.IsPlatformCallbackPath(rawURL, controlplaneurl.PreviewCollectPath) {
		return rawURL
	}
	base := s.resolveClusterCallbackBaseURL(ctx, clusterID)
	if base != "" && !controlplaneurl.IsLoopbackURL(base) {
		return controlplaneurl.BuildCallbackURL(base, controlplaneurl.PreviewCollectPath)
	}
	if rawURL != "" || opts == nil {
		return rawURL
	}
	base = controlplaneurl.ResolveCallbackBase(controlplaneurl.CallbackBaseInput{
		RequestBaseURL:       opts.requestBaseURL,
		AllowRequestFallback: true,
	})
	return controlplaneurl.BuildCallbackURL(base, controlplaneurl.PreviewCollectPath)
}

func (s *Service) buildConfigToolPreviewRequest(ctx context.Context, task *Task, platformJobID string, opts *PreviewTaskRequest) (*ConfigToolPreviewRequest, error) {
	req, _, err := s.buildConfigToolPreviewRequestWithSink(ctx, task, platformJobID, opts)
	return req, err
}

func (s *Service) buildConfigToolPreviewRequestWithSink(ctx context.Context, task *Task, platformJobID string, opts *PreviewTaskRequest) (*ConfigToolPreviewRequest, resolvedPreviewSinkSpec, error) {
	contentReq, err := s.buildConfigToolContentRequest(ctx, task, buildTaskVariableRuntime(task, platformJobID))
	if err != nil {
		return nil, resolvedPreviewSinkSpec{}, err
	}
	httpSink := cloneAnyMap(mapValue(task.Definition, "preview_http_sink", "http_sink"))
	collectURL := s.resolvePreviewCollectURL(ctx, task.ClusterID, stringValue(httpSink, "url"), opts)
	if collectURL == "" {
		return nil, resolvedPreviewSinkSpec{}, ErrPreviewHTTPSinkEmpty
	}
	httpSink["url"] = collectURL
	if _, ok := httpSink["array_mode"]; !ok {
		httpSink["array_mode"] = false
	}
	rowLimit := normalizePreviewRowLimit(intValueOrZero(task.Definition, "preview_row_limit"))
	if opts != nil && opts.RowLimit > 0 {
		rowLimit = normalizePreviewRowLimit(opts.RowLimit)
	}
	httpSink = injectPreviewCollectIdentifiers(httpSink, strings.TrimSpace(platformJobID), rowLimit)
	httpSink = injectPreviewCollectAuth(httpSink, strings.TrimSpace(platformJobID))
	sinkSpec := s.resolvePreviewSinkSpec(ctx, task, httpSink, rowLimit)
	req := &ConfigToolPreviewRequest{
		ConfigToolContentRequest: *contentReq,
		PlatformJobID:            strings.TrimSpace(platformJobID),
		EngineJobID:              strings.TrimSpace(platformJobID),
		PreviewRowLimit:          &rowLimit,
		OutputFormat:             normalizePreviewOutputFormat(stringValue(task.Definition, "preview_output_format")),
		HttpSink:                 httpSink,
		EnvOverrides:             mapValue(task.Definition, "preview_env_overrides", "env_overrides"),
		MetadataFields:           mapValue(task.Definition, "preview_metadata_fields", "metadata_fields"),
		MetadataOutputDataset:    strings.TrimSpace(stringValue(task.Definition, "preview_metadata_output_dataset")),
		SourceNodeID:             strings.TrimSpace(stringValue(task.Definition, "preview_source_node_id", "source_node_id")),
		TransformNodeID:          strings.TrimSpace(stringValue(task.Definition, "preview_transform_node_id", "transform_node_id")),
	}
	if sinkSpec.Mode == previewSinkModeDedicated && len(sinkSpec.SinkConfig) > 0 {
		req.PreviewSink = sinkSpec.SinkConfig
	}
	if opts != nil {
		if strings.TrimSpace(opts.SourceNodeID) != "" {
			req.SourceNodeID = strings.TrimSpace(opts.SourceNodeID)
		}
		if opts.SourceIndex != nil {
			req.SourceIndex = opts.SourceIndex
		}
		if strings.TrimSpace(opts.TransformNodeID) != "" {
			req.TransformNodeID = strings.TrimSpace(opts.TransformNodeID)
		}
		if opts.TransformIndex != nil {
			req.TransformIndex = opts.TransformIndex
		}
	}
	if index, ok := intValue(task.Definition, "preview_source_index", "source_index"); ok {
		req.SourceIndex = &index
	}
	if index, ok := intValue(task.Definition, "preview_transform_index", "transform_index"); ok {
		req.TransformIndex = &index
	}
	return req, sinkSpec, nil
}

func buildPreviewCollectToken(platformJobID string) string {
	secret := strings.TrimSpace(config.Config.App.SessionSecret)
	if secret == "" || strings.TrimSpace(platformJobID) == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("preview-collect:"))
	_, _ = mac.Write([]byte(strings.TrimSpace(platformJobID)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func injectPreviewCollectAuth(httpSink map[string]interface{}, platformJobID string) map[string]interface{} {
	if len(httpSink) == 0 {
		return httpSink
	}
	token := buildPreviewCollectToken(platformJobID)
	if token == "" {
		return httpSink
	}
	cloned := cloneAnyMap(httpSink)
	headers := map[string]interface{}{}
	if existing := cloneAnyMap(mapValue(cloned, "headers")); len(existing) > 0 {
		headers = existing
	}
	headers["X-Preview-Token"] = token
	cloned["headers"] = headers
	return cloned
}

func injectPreviewCollectIdentifiers(httpSink map[string]interface{}, platformJobID string, rowLimit int) map[string]interface{} {
	if len(httpSink) == 0 {
		return httpSink
	}
	cloned := cloneAnyMap(httpSink)
	if platformJobID == "" {
		return cloned
	}
	urlValue, ok := cloned["url"].(string)
	if !ok || strings.TrimSpace(urlValue) == "" {
		return cloned
	}
	urlValue = strings.TrimSpace(urlValue)
	parsed, err := url.Parse(urlValue)
	if err != nil {
		return cloned
	}
	query := parsed.Query()
	query.Set("platform_job_id", platformJobID)
	query.Set("engine_job_id", platformJobID)
	query.Set("row_limit", strconv.Itoa(normalizePreviewRowLimit(rowLimit)))
	parsed.RawQuery = query.Encode()
	cloned["url"] = parsed.String()
	return cloned
}

func normalizePreviewCollectRequest(req *PreviewCollectRequest, rawBody []byte) {
	if req == nil {
		return
	}
	if len(req.Events) > 0 {
		normalizePreviewEventsRequest(req)
		return
	}
	if strings.TrimSpace(req.PlatformJobID) == "" && strings.TrimSpace(req.EngineJobID) == "" && len(rawBody) == 0 {
		return
	}
	if len(req.Rows) == 0 && len(req.Columns) == 0 && strings.TrimSpace(req.Dataset) == "" {
		body := strings.TrimSpace(string(rawBody))
		if body != "" && body != "null" {
			var payload interface{}
			if err := json.Unmarshal(rawBody, &payload); err == nil {
				switch typed := payload.(type) {
				case map[string]interface{}:
					if req.PlatformJobID == "" {
						if p, ok := typed["platform_job_id"].(string); ok {
							req.PlatformJobID = strings.TrimSpace(p)
						}
					}
					if req.EngineJobID == "" {
						if e, ok := typed["engine_job_id"].(string); ok {
							req.EngineJobID = strings.TrimSpace(e)
						}
					}
					if req.Dataset == "" {
						if d, ok := typed["dataset"].(string); ok {
							req.Dataset = strings.TrimSpace(d)
						}
					}
					if rawRows, hasRows := typed["rows"].([]interface{}); hasRows {
						rows := make([]map[string]interface{}, 0, len(rawRows))
						for _, item := range rawRows {
							if mapped, ok := item.(map[string]interface{}); ok {
								rows = append(rows, mapped)
							}
						}
						req.Rows = rows
					} else {
						req.Rows = []map[string]interface{}{typed}
					}
				case []interface{}:
					rows := make([]map[string]interface{}, 0, len(typed))
					for _, item := range typed {
						if mapped, ok := item.(map[string]interface{}); ok {
							rows = append(rows, mapped)
						}
					}
					req.Rows = rows
				}
			}
		}
	}
	rawOrderedKeys := extractOrderedKeysFromJSON(rawBody)
	normalizePreviewRowsAndDataset(req, rawOrderedKeys)
}

func normalizePreviewEventsRequest(req *PreviewCollectRequest) {
	if req == nil {
		return
	}
	for i := range req.Events {
		req.Events[i].Type = strings.TrimSpace(req.Events[i].Type)
		req.Events[i].TableID = strings.TrimSpace(req.Events[i].TableID)
		req.Events[i].RowKind = strings.TrimSpace(req.Events[i].RowKind)
		req.Events[i].EventType = strings.TrimSpace(req.Events[i].EventType)
	}
}

func normalizePreviewRowsAndDataset(req *PreviewCollectRequest, rawOrderedKeys ...[]string) {
	if req == nil || len(req.Rows) == 0 {
		return
	}
	var rawKeys []string
	if len(rawOrderedKeys) > 0 {
		rawKeys = rawOrderedKeys[0]
	}
	columnsSeen := map[string]struct{}{}
	columns := make([]string, 0)
	for rowIndex := range req.Rows {
		row := req.Rows[rowIndex]
		if row == nil {
			continue
		}
		if rowKind, ok := row["__st_debug_rowkind"].(string); ok && strings.TrimSpace(rowKind) != "" {
			row["RowKind"] = strings.TrimSpace(rowKind)
		}
		dbName, _ := row["__st_debug_db"].(string)
		tableName, _ := row["__st_debug_table"].(string)
		if strings.TrimSpace(req.Dataset) == "" {
			switch {
			case strings.TrimSpace(dbName) != "" && strings.TrimSpace(tableName) != "":
				req.Dataset = strings.TrimSpace(dbName) + "." + strings.TrimSpace(tableName)
			case strings.TrimSpace(tableName) != "":
				req.Dataset = strings.TrimSpace(tableName)
			}
		}
		if req.Catalog == nil && (strings.TrimSpace(dbName) != "" || strings.TrimSpace(tableName) != "") {
			req.Catalog = map[string]interface{}{}
			if strings.TrimSpace(dbName) != "" {
				req.Catalog["database"] = strings.TrimSpace(dbName)
			}
			if strings.TrimSpace(tableName) != "" {
				req.Catalog["table"] = strings.TrimSpace(tableName)
			}
		}
		delete(row, "__st_debug_db")
		delete(row, "__st_debug_table")
		delete(row, "__st_debug_rowkind")
		for key := range row {
			trimmed := strings.TrimSpace(key)
			if trimmed == "" {
				continue
			}
			if _, exists := columnsSeen[trimmed]; exists {
				continue
			}
			columnsSeen[trimmed] = struct{}{}
			columns = append(columns, trimmed)
		}
	}
	targetCols := columns
	if len(req.Columns) > 0 {
		reqColStrs := interfaceSliceToStrings(req.Columns)
		reqColSet := make(map[string]struct{}, len(reqColStrs))
		for _, c := range reqColStrs {
			reqColSet[strings.ToLower(strings.TrimSpace(c))] = struct{}{}
		}
		targetCols = reqColStrs
		for _, c := range columns {
			if _, exists := reqColSet[strings.ToLower(c)]; !exists {
				targetCols = append(targetCols, c)
			}
		}
	}
	aligned := alignPreviewColumnsOrder(targetCols, nil, rawKeys)
	req.Columns = make([]interface{}, 0, len(aligned))
	for _, col := range aligned {
		req.Columns = append(req.Columns, col)
	}
}

func endpointFromSubmitSpec(spec JSONMap) *EngineEndpoint {
	if spec == nil {
		return nil
	}
	baseURL := strings.TrimSpace(stringValue(spec, "engine_base_url"))
	legacyURL := strings.TrimSpace(stringValue(spec, "engine_legacy_base_url"))
	apiMode := strings.TrimSpace(stringValue(spec, "engine_api_mode"))
	if baseURL == "" && legacyURL == "" {
		return nil
	}
	endpoint := &EngineEndpoint{
		BaseURL:     baseURL,
		ContextPath: strings.TrimSpace(stringValue(spec, "engine_context_path")),
		LegacyURL:   legacyURL,
		APIMode:     apiMode,
	}
	if endpoint.BaseURL == "" && strings.EqualFold(endpoint.APIMode, "v1") {
		endpoint.BaseURL = endpoint.LegacyURL
	}
	if endpoint.LegacyURL == "" && strings.EqualFold(endpoint.APIMode, "v1") {
		endpoint.LegacyURL = endpoint.BaseURL
	}
	return endpoint
}

func mergeJobRuntimeInfo(existing JSONMap, info *EngineJobInfo) JSONMap {
	if existing == nil {
		existing = JSONMap{}
	}
	if info == nil {
		return existing
	}
	if strings.TrimSpace(info.JobStatus) != "" {
		existing["job_status"] = strings.TrimSpace(info.JobStatus)
	} else if strings.EqualFold(strings.TrimSpace(stringValue(existing, "job_status")), "DOING_SAVEPOINT") {
		existing["job_status"] = "CANCELED"
	}
	if info.JobDag != nil {
		existing["job_dag"] = info.JobDag
	}
	if info.Metrics != nil {
		existing["metrics"] = info.Metrics
	}
	if info.CreateTime != "" {
		existing["create_time"] = info.CreateTime
	}
	if info.FinishedTime != "" {
		existing["finished_time"] = info.FinishedTime
	}
	if strings.TrimSpace(info.JobName) != "" {
		existing["job_name"] = strings.TrimSpace(info.JobName)
	}
	return existing
}

func parseEngineJobTime(ctx context.Context, value string, clusterID uint) *time.Time {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	layouts := []string{
		time.DateTime,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006/01/02 15:04:05",
	}
	loc := timex.SeatunnelLocationForCluster(ctx, clusterID)
	for _, layout := range layouts {

		if parsed, err := time.ParseInLocation(layout, trimmed, loc); err == nil {
			resolved := parsed.UTC()
			return &resolved
		}
	}
	return nil
}

func (s *Service) refreshJobInstance(ctx context.Context, instance *JobInstance) (*JobInstance, error) {
	if instance == nil {
		return nil, nil
	}
	if submitSpecExecutionMode(instance.SubmitSpec) == "local" {
		refreshed, err := s.refreshLocalJob(ctx, instance)
		if err != nil {
			return nil, err
		}
		if err := s.syncPreviewSessionTerminalState(ctx, refreshed); err != nil {
			return nil, err
		}
		return refreshed, nil
	}
	if isApplicationJob(instance) {
		refreshed, err := s.refreshApplicationJob(ctx, instance)
		if err != nil {
			return nil, err
		}
		if err := s.syncPreviewSessionTerminalState(ctx, refreshed); err != nil {
			return nil, err
		}
		return refreshed, nil
	}
	if s.engineClient == nil || strings.TrimSpace(instance.EngineJobID) == "" {
		return instance, nil
	}
	if instance.ExternalNextID != nil || instance.ExternalRunPending || instance.Status == JobStatusEndedUnknown {
		return instance, nil
	}
	if isFinalNormalizedJobStatus(instance.Status) {
		jobStatus := strings.ToUpper(strings.TrimSpace(stringValue(instance.ResultPreview, "job_status")))

		if (jobStatus == "" || isFinalEngineJobStatus(jobStatus)) && hasFinalMetricsLog(instance.ResultPreview) &&
			!awaitingEngineErrorMessage(instance, time.Now()) {
			return instance, nil
		}
	}
	endpoint := s.resolveJobEngineEndpoint(ctx, instance)
	if endpoint == nil {
		return instance, nil
	}

	if s.clusterReconcileBackingOff(ctx, instance) {
		return instance, nil
	}
	info, err := s.engineClient.GetJobInfo(ctx, endpoint, instance.EngineJobID)
	if err != nil {
		s.recordJobSyncFailure(ctx, instance)
		return instance, nil
	}
	return s.applyEngineJobInfoUpdate(ctx, instance, info)
}

func (s *Service) syncPreviewSessionTerminalState(ctx context.Context, instance *JobInstance) error {
	if s == nil || s.repo == nil || instance == nil || instance.RunType != RunTypePreview || !isFinalNormalizedJobStatus(instance.Status) {
		return nil
	}
	session, err := s.repo.GetPreviewSessionByJobInstanceID(ctx, instance.ID)
	if err != nil {
		if errors.Is(err, ErrPreviewSessionNotFound) {
			return nil
		}
		return err
	}
	if session == nil {
		return nil
	}
	updates := map[string]any{}
	if strings.TrimSpace(session.Status) == "" || strings.EqualFold(strings.TrimSpace(session.Status), "collecting") {
		updates["status"] = string(instance.Status)
	}
	if session.FinishedAt == nil && instance.FinishedAt != nil {
		updates["finished_at"] = *instance.FinishedAt
	}
	if len(updates) == 0 {
		return nil
	}
	return s.repo.UpdatePreviewSessionColumns(ctx, session.ID, updates)
}

func isFinalNormalizedJobStatus(status JobStatus) bool {
	return status == JobStatusSuccess || status == JobStatusFailed || status == JobStatusCanceled || status == JobStatusSavepointDone || status == JobStatusEndedUnknown
}

func isFinalEngineJobStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "FINISHED", "SUCCESS", "FAILED", "CANCELED", "CANCELLED", "SAVEPOINT_DONE":
		return true
	default:
		return false
	}
}

func stringValue(m map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value, ok := m[key]; ok {
			if str, ok := value.(string); ok {
				return str
			}
		}
	}
	return ""
}

func mapValue(m map[string]interface{}, keys ...string) map[string]interface{} {
	for _, key := range keys {
		if value, ok := m[key]; ok {
			if obj, ok := value.(map[string]interface{}); ok {
				return obj
			}
		}
	}
	return nil
}

func jsonMarshal(v interface{}) ([]byte, error) { return json.Marshal(v) }

func stringSliceValue(m map[string]interface{}, key string) []string {
	value, ok := m[key]
	if !ok {
		return nil
	}
	items, ok := value.([]interface{})
	if !ok {
		return nil
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		if str, ok := item.(string); ok && strings.TrimSpace(str) != "" {
			result = append(result, strings.TrimSpace(str))
		}
	}
	return result
}

func intValue(m map[string]interface{}, keys ...string) (int, bool) {
	for _, key := range keys {
		value, ok := m[key]
		if !ok {
			continue
		}

		switch v := value.(type) {
		case int:
			return v, true
		case int32:
			return int(v), true
		case int64:
			return int(v), true
		case uint:
			return int(v), true
		case uint32:
			return int(v), true
		case uint64:
			return int(v), true
		case float64:
			return int(v), true
		}
	}
	return 0, false
}

func normalizePreviewOutputFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "hocon":
		return "hocon"
	case "json":
		return "json"
	case "":
		return "hocon"
	default:
		return "hocon"
	}
}

func (s *Service) resolveTaskContent(ctx context.Context, task *Task, runtime *taskVariableRuntime) (string, error) {
	if task == nil {
		return "", ErrTaskDefinitionEmpty
	}
	return s.resolveTemplate(ctx, task, task.Content.String(), runtime)
}
func (s *Service) resolveTemplate(ctx context.Context, task *Task, content string, runtime *taskVariableRuntime) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", nil
	}
	refs := detectTemplateVariables(content)
	task.runtimeVariables = false
	task.runtimeMask = nil
	if len(refs) == 0 {
		return content, nil
	}
	variables, err := s.resolveTaskVariables(ctx, task, runtime, refs...)
	if err != nil {
		return "", err
	}
	replaced, undefinedVars := replaceTemplateVariablesWithTrack(content, variables, runtime)
	if len(undefinedVars) > 0 {
		return "", fmt.Errorf("%w: {{%s}} (%s)", ErrUndefinedTemplateVariable, strings.Join(undefinedVars, "}}, {{"), locale.Pick(ctx, "未在任务局部变量或共享变量中配置", "not defined in task local or shared variables"))
	}
	return replaced, nil
}

func buildTaskVariableRuntime(task *Task, platformJobID string) *taskVariableRuntime {
	return buildTaskVariableRuntimeWithOptions(task, platformJobID, nil, nil)
}

func buildTaskVariableRuntimeWithOptions(task *Task, platformJobID string, opts *SubmitOptions, binding *TaskSchedulerBinding) *taskVariableRuntime {
	runtime := &taskVariableRuntime{ReferenceTime: time.Now()}
	if task != nil {
		runtime.PlatformJobID = strings.TrimSpace(platformJobID)
		runtime.TaskDefinitionName = strings.TrimSpace(task.Name)
		runtime.TaskDefinitionCode = strconv.FormatUint(uint64(task.ID), 10)
		runtime.WorkflowInstanceID = strings.TrimSpace(platformJobID)
		runtime.WorkflowDefinitionName = strings.TrimSpace(task.Name)
		runtime.WorkflowDefinitionCode = strconv.FormatUint(uint64(task.ID), 10)
		runtime.ProjectName = "STX"
		runtime.ProjectCode = "stx"
		runtime.TaskExecutePath = strings.TrimSpace(stringValue(task.Definition, "file_path", "config_file_path"))
	}
	if opts != nil {
		runtime.ReferenceTime = opts.scheduleTimeOrNow()
		runtime.VariableOverrides = opts.Variables
		if instanceID, _, ok := parseDolphinExternalRef(opts.externalRef()); ok {
			runtime.WorkflowInstanceID = instanceID
		}
	}
	if binding != nil {
		runtime.ProjectCode = strconv.FormatInt(binding.ProjectCode, 10)
		runtime.WorkflowDefinitionCode = strconv.FormatInt(binding.WorkflowCode, 10)
		runtime.TaskDefinitionCode = strconv.FormatInt(binding.TaskCode, 10)
		if strings.TrimSpace(binding.WorkflowName) != "" {
			runtime.WorkflowDefinitionName = strings.TrimSpace(binding.WorkflowName)
		}
	}
	return runtime
}

func (s *Service) resolveTaskVariables(ctx context.Context, task *Task, runtime *taskVariableRuntime, refs ...string) (map[string]string, error) {
	result := map[string]string{}
	env, err := s.targetEnvironment(ctx, task.ClusterID)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.variableGroups(ctx, refs...)
	if err != nil {
		return nil, err
	}
	var private []string
	if len(refs) == 0 {
		for key := range items {
			refs = append(refs, key)
		}
	}
	locals := extractDefinitionVariables(task.Definition, "custom_variables")
	for _, ref := range refs {
		if runtime != nil {
			if _, ok := runtime.VariableOverrides[ref]; ok {
				continue
			}
		}
		if _, ok := locals[ref]; ok {
			continue
		}
		group := items[ref]
		item := group.resolve(env)
		if group != nil && item == nil {
			reason := locale.Pick(ctx, "共享变量缺少目标环境的值", "shared variable has no value for the target environment")
			if group.ambiguous {
				reason = locale.Pick(ctx, "请先在共享变量中处理旧配置冲突", "resolve the legacy conflict in Shared Variables first")
			}
			if env == "" {
				reason = locale.Pick(ctx, "当前集群尚未设置所属环境（dev、test、prod），请先设置集群环境", "cluster environment is unset; set the cluster environment (dev, test, or prod) first")
			}
			return nil, fmt.Errorf("%w: {{%s}} %s", ErrUndefinedTemplateVariable, ref, strings.TrimSpace(reason+" "+env))
		}
		if item == nil || strings.TrimSpace(item.Key) == "" {
			continue
		}
		task.runtimeVariables = true
		value := item.Value
		if item.ValueType == GlobalVariableTypeSecret {
			decrypted, err := secretbox.Decrypt(value)
			if err != nil {
				continue
			}
			value = decrypted
			if value != "" {
				private = append(private, value)
			}
		}
		result[strings.TrimSpace(item.Key)] = value
	}
	for key, value := range locals {
		result[key] = value
	}
	if runtime != nil {
		for key, value := range runtime.VariableOverrides {
			name := strings.TrimSpace(key)
			if name == "" {
				continue
			}
			result[name] = value
			task.runtimeVariables = true
			private = append(private, value)
		}
	}
	if len(private) > 0 {
		task.runtimeMask = maskValues(private)
	}
	if err := validateVariableKeyConflicts(result); err != nil {
		return nil, err
	}
	return result, nil
}

func extractDefinitionVariables(definition JSONMap, keys ...string) map[string]string {
	result := map[string]string{}
	for _, key := range keys {
		value := definition[key]
		mapped, ok := value.(map[string]interface{})
		if v, isJSON := value.(JSONMap); isJSON {
			mapped, ok = v, true
		}
		if !ok {
			continue
		}
		for rawKey, rawValue := range mapped {
			name := strings.TrimSpace(rawKey)
			if name == "" {
				continue
			}
			result[name] = strings.TrimSpace(fmt.Sprint(rawValue))
		}
	}
	return result
}

func rootFileGroup(tasks []*Task) ([]*Task, *Task) {
	rootFiles := make([]*Task, 0)
	var targetFolder *Task
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if task.ParentID == nil && task.NodeType == TaskNodeTypeFolder && targetFolder == nil {
			targetFolder = task
		}
		if task.ParentID == nil && task.NodeType == TaskNodeTypeFile {
			rootFiles = append(rootFiles, task)
		}
	}
	if len(rootFiles) > 0 && targetFolder == nil {
		targetFolder = &Task{
			NodeType:      TaskNodeTypeFolder,
			Name:          "workspace",
			ContentFormat: ContentFormatHOCON,
			Status:        TaskStatusDraft,
		}
	}
	return rootFiles, targetFolder
}

func (s *Service) ensureRootFilesNestedLoaded(ctx context.Context, tasks []*Task) ([]*Task, error) {
	rootFiles, folder := rootFileGroup(tasks)
	if len(rootFiles) == 0 {
		return tasks, nil
	}
	createFolder := folder.ID == 0
	err := s.repo.Transaction(ctx, func(tx *Repository) error {
		if createFolder {
			if err := tx.CreateTask(ctx, folder); err != nil {
				return err
			}
		}
		fileIDs := make([]uint, 0, len(rootFiles))
		for _, file := range rootFiles {
			fileIDs = append(fileIDs, file.ID)
		}
		if err := tx.UpdateTasksParentID(ctx, fileIDs, folder.ID); err != nil {
			return err
		}
		for _, file := range rootFiles {
			parentID := folder.ID
			file.ParentID = &parentID
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if createFolder {
		tasks = append([]*Task{folder}, tasks...)
	}
	return tasks, nil
}

func normalizeGlobalVariableKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", ErrGlobalVariableKeyRequired
	}
	if !safeTaskNamePattern.MatchString(key) {
		return "", ErrGlobalVariableKeyInvalid
	}
	return key, nil
}

func normalizeGlobalVariableType(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == GlobalVariableTypeSecret || t == "password" {
		return GlobalVariableTypeSecret
	}
	return GlobalVariableTypeString
}

func defaultString(current string, fallback string) string {
	if strings.TrimSpace(current) != "" {
		return current
	}
	return fallback
}

func (s *Service) ensureSiblingTaskNameAvailable(ctx context.Context, parentID *uint, name string, excludeID *uint) error {
	exists, err := s.repo.ExistsSiblingTaskName(ctx, parentID, name, excludeID)
	if err != nil {
		return err
	}
	if exists {
		return ErrTaskNameDuplicate
	}
	return nil
}

func (s *Service) clusterIsKubernetes(ctx context.Context, clusterID uint) bool {
	if s == nil || clusterID == 0 {
		return false
	}
	if checker, ok := s.clusterVersionProvider.(interface {
		IsKubernetesCluster(ctx context.Context, clusterID uint) bool
	}); ok && checker != nil && checker.IsKubernetesCluster(ctx, clusterID) {
		return true
	}
	if s.clusterK8sCallbackProvider != nil && s.clusterK8sCallbackProvider.IsKubernetesCluster(ctx, clusterID) {
		return true
	}
	if clusterObj := s.getClusterByID(ctx, clusterID); clusterObj != nil {
		return clusterObj.IsKubernetes()
	}
	return false
}

const (
	k8sResourceSummaryKey       = "k8s_resource_summary"
	maxK8sResourceSummaryPoints = 120
)

type K8sAppPodUsage struct {
	Key         string
	Role        string
	CPUCores    float64
	MemoryBytes float64
}

func (s *Service) RecordK8sAppResourcePeak(
	ctx context.Context,
	templateClusterID uint,
	namespace string,
	applicationID string,
	activePods int,
	totalCPUCores float64,
	totalMemoryBytes float64,
	maxPodMemoryRatio float64,
	oomKilled bool,
	pods []K8sAppPodUsage,
	sampledAt time.Time,
) {
	appID := strings.TrimSpace(applicationID)
	if s == nil || s.repo == nil || appID == "" || templateClusterID == 0 {
		return
	}
	job := s.findVerifiedK8sAppJob(ctx, templateClusterID, strings.TrimSpace(namespace), appID)
	if job == nil {
		return
	}
	s.resultPreviewMu.Lock()
	defer s.resultPreviewMu.Unlock()
	latest, err := s.repo.GetJobInstanceByID(ctx, job.ID)
	if err != nil || latest == nil {
		return
	}
	job = latest
	if job.ResultPreview == nil {
		job.ResultPreview = JSONMap{}
	}
	summary := map[string]any{}
	if existing, ok := job.ResultPreview[k8sResourceSummaryKey].(map[string]any); ok {
		for k, v := range existing {
			summary[k] = v
		}
	}
	changed := false
	prevMaxPods := k8sSummaryInt(summary, "max_pods")
	if activePods > prevMaxPods {
		summary["max_pods"] = activePods
		changed = true
	}
	prevPeakCPU := k8sSummaryFloat64(summary, "peak_cpu_cores")
	if totalCPUCores > prevPeakCPU {
		summary["peak_cpu_cores"] = totalCPUCores
		changed = true
	}
	prevPeakMem := k8sSummaryFloat64(summary, "peak_memory_bytes")
	if totalMemoryBytes > prevPeakMem {
		summary["peak_memory_bytes"] = totalMemoryBytes
		changed = true
	}
	prevPeakRatio := k8sSummaryFloat64(summary, "peak_pod_memory_ratio")
	if maxPodMemoryRatio > prevPeakRatio {
		summary["peak_pod_memory_ratio"] = maxPodMemoryRatio
		changed = true
	}
	prevOOM, _ := summary["oom_killed"].(bool)
	if oomKilled && !prevOOM {
		summary["oom_killed"] = true
		changed = true
	}
	if sampledAt.IsZero() {
		sampledAt = time.Now().UTC()
	}
	tsStr := sampledAt.UTC().Format(time.RFC3339)
	samples := extractK8sResourceSamples(summary["samples"])
	lastTS := ""
	if len(samples) > 0 {
		lastTS, _ = samples[len(samples)-1]["ts"].(string)
	}
	hasUsageMetrics := totalCPUCores > 0 || totalMemoryBytes > 0
	sampleAdded := false
	if config.Config.Observability.Enabled && hasUsageMetrics && tsStr != lastTS {
		point := map[string]any{
			"ts":                   tsStr,
			"active_pods":          activePods,
			"cpu_cores":            math.Round(totalCPUCores*1000) / 1000,
			"memory_bytes":         math.Round(totalMemoryBytes),
			"max_pod_memory_ratio": math.Round(maxPodMemoryRatio*100) / 100,
		}
		if podPoints := k8sResourcePodPoints(pods); len(podPoints) > 0 {
			point["pods"] = podPoints
		}
		samples = append(samples, point)
		if len(samples) > maxK8sResourceSummaryPoints {
			samples = downsampleK8sResourceSamples(samples, maxK8sResourceSummaryPoints/2)
		}
		rawSamples := make([]any, len(samples))
		for i, item := range samples {
			rawSamples[i] = item
		}
		summary["samples"] = rawSamples
		sampleAdded = true
	}
	if !changed && !sampleAdded && summary["last_sampled_at"] != nil {
		return
	}
	summary["last_sampled_at"] = tsStr
	job.ResultPreview[k8sResourceSummaryKey] = summary
	_ = s.repo.UpdateJobSyncMetadata(ctx, job.ID, applyJobDerivedUpdates(job, map[string]any{
		"result_preview": job.ResultPreview,
	}))
}

func k8sResourcePodPoints(pods []K8sAppPodUsage) []any {
	out := make([]any, 0, len(pods))
	for _, pod := range pods {
		key := strings.TrimSpace(pod.Key)
		if key == "" {
			continue
		}
		item := map[string]any{
			"key":          key,
			"cpu_cores":    math.Round(pod.CPUCores*1000) / 1000,
			"memory_bytes": math.Round(pod.MemoryBytes),
		}
		if role := strings.TrimSpace(pod.Role); role != "" {
			item["role"] = role
		}
		out = append(out, item)
	}
	return out
}

func extractK8sResourceSamples(raw any) []map[string]any {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func downsampleK8sResourceSamples(samples []map[string]any, maxPoints int) []map[string]any {
	if maxPoints < 2 || len(samples) <= maxPoints {
		return samples
	}
	out := make([]map[string]any, 0, maxPoints)
	step := float64(len(samples)-1) / float64(maxPoints-1)
	for i := 0; i < maxPoints-1; i++ {
		idx := int(math.Round(float64(i) * step))
		if idx >= len(samples) {
			idx = len(samples) - 1
		}
		out = append(out, samples[idx])
	}
	out = append(out, samples[len(samples)-1])
	return out
}

func (s *Service) findVerifiedK8sAppJob(ctx context.Context, templateClusterID uint, namespace, applicationID string) *JobInstance {
	matches := func(job *JobInstance) bool {
		if job == nil || job.SubmitSpec == nil {
			return false
		}
		if stringValue(job.SubmitSpec, submitSpecAppBackendKey) != "kubernetes_application" {
			return false
		}
		if strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppIDKey)) != applicationID {
			return false
		}
		specClusterID := uint(k8sSummaryInt(job.SubmitSpec, "cluster_id"))
		if specClusterID != templateClusterID && job.ClusterID != templateClusterID {
			return false
		}
		if namespace != "" {
			if specNS := strings.TrimSpace(stringValue(job.SubmitSpec, submitSpecAppNamespaceKey)); specNS != "" && specNS != namespace {
				return false
			}
		}
		return true
	}
	if candidates, err := s.repo.FindJobInstancesBySubmitSpecSubstring(ctx, applicationID, 20); err == nil {
		for _, job := range candidates {
			if matches(job) {
				return job
			}
		}
	}
	return nil
}

func k8sSummaryInt(m map[string]any, key string) int {
	val, ok := m[key]
	if !ok || val == nil {
		return 0
	}
	switch v := val.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

func k8sSummaryFloat64(m map[string]any, key string) float64 {
	val, ok := m[key]
	if !ok || val == nil {
		return 0
	}
	switch v := val.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return 0
	}
}
