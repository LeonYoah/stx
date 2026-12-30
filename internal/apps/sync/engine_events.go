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
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

const (
	EngineEventIngestMaxBytes = 4 << 20

	engineEventPayloadMaxBytes   = 16 << 10
	engineEventRetention         = 7 * 24 * time.Hour
	engineEventRefreshDebounce   = time.Second
	engineEventRefreshConcurrent = 4
	engineEventExpectWindow      = 45 * time.Second
	cdcDelayFreshWindow          = 60 * time.Second
)

const (
	EngineEventTypeJobStatus      = "JOB_STATUS"
	EngineEventTypeMessageDelayed = "READER_MESSAGE_DELAYED"
	EngineEventTypeStainTrace     = "STAIN_TRACE"

	EventChannelStateDisabled       = "disabled"
	EventChannelStatePendingRestart = "pending_restart"
	EventChannelStateWaitingEvents  = "waiting_events"
	EventChannelStateHealthy        = "healthy"
	EventChannelStateDegraded       = "degraded"
)

type EngineEventReportSettings struct {
	URL               string
	Headers           map[string]string
	ReportNonTerminal bool
}

type EngineEventReportNodeResult struct {
	ConfigID uint   `json:"config_id"`
	HostID   *uint  `json:"host_id,omitempty"`
	Template bool   `json:"template"`
	Changed  bool   `json:"changed"`
	Pushed   bool   `json:"pushed"`
	Pending  bool   `json:"pending"`
	Error    string `json:"error,omitempty"`
}

type EventReportConfigApplier interface {
	ApplyEventReportConfig(ctx context.Context, clusterID uint, settings *EngineEventReportSettings, userID uint) ([]EngineEventReportNodeResult, error)
}

func (s *Service) SetEventReportConfigApplier(applier EventReportConfigApplier) {
	s.eventConfigApplier = applier
}

type UpdateEventChannelRequest struct {
	Enabled        *bool   `json:"enabled"`
	RotateToken    bool    `json:"rotate_token"`
	STXCallbackURL *string `json:"stx_callback_url,omitempty"`
}

type EventChannelStatus struct {
	ClusterID         uint                          `json:"cluster_id"`
	Enabled           bool                          `json:"enabled"`
	State             string                        `json:"state"`
	TokenSet          bool                          `json:"token_set"`
	URL               string                        `json:"url"`
	Version           string                        `json:"version"`
	Supported         bool                          `json:"supported"`
	UnsupportedReason string                        `json:"unsupported_reason,omitempty"`
	Message           string                        `json:"message,omitempty"`
	ReportNonTerminal bool                          `json:"report_non_terminal"`
	RestartRequired   bool                          `json:"restart_required"`
	ConfigAppliedAt   *time.Time                    `json:"config_applied_at,omitempty"`
	ConfigApplyError  string                        `json:"config_apply_error,omitempty"`
	LastEventAt       *time.Time                    `json:"last_event_at,omitempty"`
	LastBatchAt       *time.Time                    `json:"last_batch_at,omitempty"`
	ReceivedCount     int64                         `json:"received_count"`
	DuplicateCount    int64                         `json:"duplicate_count"`
	DroppedCount      int64                         `json:"dropped_count"`
	ParseErrorCount   int64                         `json:"parse_error_count"`
	AuthFailCount     int64                         `json:"auth_fail_count"`
	ExpectMissedAt    *time.Time                    `json:"expect_missed_at,omitempty"`
	ExpectSatisfiedAt *time.Time                    `json:"expect_satisfied_at,omitempty"`
	IsKubernetes      bool                          `json:"is_kubernetes"`
	STXCallbackURL    string                        `json:"stx_callback_url"`
	DefaultURL        string                        `json:"default_url"`
	Configs           []EngineEventReportNodeResult `json:"configs,omitempty"`
}

type EngineEventIngestResult struct {
	Accepted   int    `json:"accepted"`
	Duplicates int    `json:"duplicates"`
	Dropped    int    `json:"dropped"`
	Ignored    string `json:"ignored,omitempty"`
}

type JobCDCDelay struct {
	LatestMs int64     `json:"latest_ms"`
	MaxMs    int64     `json:"max_1m_ms"`
	At       time.Time `json:"at"`
	Fresh    bool      `json:"fresh"`
}

type engineEventState struct {
	mu                gosync.Mutex
	pending           map[uint]time.Time
	expectations      map[string]eventExpectation
	cdcDelays         map[uint]*cdcDelayState
	lastFullReconcile map[uint]time.Time
	now               func() time.Time
}

type eventExpectation struct {
	clusterID uint
	deadline  time.Time
}

type cdcDelayState struct {
	externalSeen map[int64]int64
	sampleMs     int64
	latestMs     int64
	maxMs        int64
	windowStart  time.Time
	at           time.Time
}

func (e *engineEventState) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

func buildEngineEventToken(clusterID uint, nonce string) string {
	secret := ""
	if config.Config != nil {
		secret = strings.TrimSpace(config.Config.App.SessionSecret)
	}
	if secret == "" || clusterID == 0 || strings.TrimSpace(nonce) == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("engine-events:" + strconv.FormatUint(uint64(clusterID), 10) + ":" + strings.TrimSpace(nonce)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func validateEngineEventAuthorization(clusterID uint, nonce, authorization string) bool {
	expected := buildEngineEventToken(clusterID, nonce)
	if expected == "" {
		return false
	}
	token := strings.TrimSpace(authorization)
	if len(token) < 7 || !strings.EqualFold(token[:7], "bearer ") {
		return false
	}
	return hmac.Equal([]byte(expected), []byte(strings.TrimSpace(token[7:])))
}

func newEventTokenNonce() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

var _ clusterapp.K8sEventChannelPreparer = (*Service)(nil)

func (s *Service) isKubernetesApplicationTemplate(ctx context.Context, clusterID uint) bool {
	if s == nil || clusterID == 0 {
		return false
	}
	if clusterObj := s.getClusterByID(ctx, clusterID); clusterObj != nil {
		return clusterObj.IsK8sAppTemplate()
	}
	if detector, ok := s.clusterK8sCallbackProvider.(interface {
		IsKubernetesApplicationTemplate(ctx context.Context, clusterID uint) bool
	}); ok && detector != nil {
		return detector.IsKubernetesApplicationTemplate(ctx, clusterID)
	}
	return false
}

func (s *Service) isKubernetesClusterForEvents(ctx context.Context, clusterID uint) bool {
	return s.clusterIsKubernetes(ctx, clusterID) || s.isKubernetesApplicationTemplate(ctx, clusterID)
}

func (s *Service) resolveK8sCallbackOverride(ctx context.Context, clusterID uint) string {
	if s == nil || clusterID == 0 {
		return ""
	}
	if s.clusterK8sCallbackProvider != nil && s.clusterK8sCallbackProvider.IsKubernetesCluster(ctx, clusterID) {
		if override, err := s.clusterK8sCallbackProvider.GetK8sSTXCallbackURL(ctx, clusterID); err == nil {
			if trimmed := strings.TrimSpace(override); trimmed != "" {
				return trimmed
			}
		}
	}
	if clusterObj := s.getClusterByID(ctx, clusterID); clusterObj != nil {
		if spec := clusterObj.K8sCompanionProxyConfig(); spec != nil {
			return strings.TrimSpace(spec.STXCallbackURL)
		}
	}
	return ""
}

func engineEventsURL(base string, clusterID uint) string {
	return controlplaneurl.BuildCallbackURL(base, controlplaneurl.EngineEventsPath+"/"+strconv.FormatUint(uint64(clusterID), 10))
}

func (s *Service) resolveEngineEventsURL(ctx context.Context, clusterID uint) string {
	return engineEventsURL(s.resolveClusterCallbackBaseURL(ctx, clusterID), clusterID)
}

func normalizeCallbackBase(base string) string {
	return controlplaneurl.NormalizeCallbackBase(base)
}

func isLoopbackCallbackHost(host string) bool {
	return controlplaneurl.IsLoopbackHost(host)
}

func eventChannelState(channel *EngineEventChannel) string {
	switch {
	case channel == nil || !channel.Enabled:
		return EventChannelStateDisabled
	case channel.LastEventAt == nil:
		if channel.RestartRequired {
			return EventChannelStatePendingRestart
		}
		return EventChannelStateWaitingEvents
	case channel.ExpectMissedAt != nil && (channel.ExpectSatisfiedAt == nil || channel.ExpectMissedAt.After(*channel.ExpectSatisfiedAt)):
		return EventChannelStateDegraded
	default:
		return EventChannelStateHealthy
	}
}

func (s *Service) clusterVersion(ctx context.Context, clusterID uint) string {
	if s == nil || clusterID == 0 {
		return ""
	}
	if s.clusterVersionProvider != nil {
		if version, err := s.clusterVersionProvider.GetClusterVersion(ctx, clusterID); err == nil && strings.TrimSpace(version) != "" {
			return strings.TrimSpace(version)
		}
	}
	if clusterObj := s.getClusterByID(ctx, clusterID); clusterObj != nil {
		return strings.TrimSpace(clusterObj.Version)
	}
	return ""
}

func (s *Service) clusterSupportsEventChannel(ctx context.Context, clusterID uint) bool {
	if clusterObj := s.getClusterByID(ctx, clusterID); clusterObj != nil {
		return clusterObj.Capabilities().SupportsEventChannel
	}
	return true
}

func (s *Service) toEventChannelStatus(ctx context.Context, clusterID uint, channel *EngineEventChannel) *EventChannelStatus {
	version := s.clusterVersion(ctx, clusterID)
	infraSupported := s.clusterSupportsEventChannel(ctx, clusterID)
	versionSupported := seatunnel.SupportsJobStateEvents(version)
	isAppTemplate := s.isKubernetesApplicationTemplate(ctx, clusterID)
	isK8s := s.isKubernetesClusterForEvents(ctx, clusterID)
	defaultURL := engineEventsURL(s.resolveCallbackBaseURL(ctx, isK8s, ""), clusterID)
	status := &EventChannelStatus{
		ClusterID:  clusterID,
		State:      EventChannelStateDisabled,
		URL:        s.resolveEngineEventsURL(ctx, clusterID),
		DefaultURL: defaultURL,
		Version:    version,
		Supported:  infraSupported && versionSupported,
	}
	if isK8s {
		status.IsKubernetes = true
		status.STXCallbackURL = s.resolveK8sCallbackOverride(ctx, clusterID)
	}
	if !infraSupported {
		status.UnsupportedReason = "unsupported_infra_type"
		status.Message = locale.Pick(ctx, "当前集群部署模式不支持常驻引擎事件通道", "Engine event channel is not supported for this cluster deployment mode")
		return status
	}
	if !versionSupported {
		status.UnsupportedReason = "version_unsupported"
		status.Message = locale.Pick(ctx, "引擎事件上报需要 SeaTunnel 2.3.12 或更高版本", "Engine event reporting requires SeaTunnel 2.3.12 or later")
	}
	if channel == nil {
		return status
	}
	effectiveChannel := *channel
	if isAppTemplate {
		effectiveChannel.RestartRequired = false
	}
	status.Enabled = effectiveChannel.Enabled
	status.State = eventChannelState(&effectiveChannel)
	status.TokenSet = effectiveChannel.Enabled && strings.TrimSpace(effectiveChannel.TokenNonce) != ""
	status.ReportNonTerminal = effectiveChannel.ReportNonTerminal
	status.RestartRequired = !isAppTemplate && status.State == EventChannelStatePendingRestart
	status.ConfigAppliedAt = effectiveChannel.ConfigAppliedAt
	status.ConfigApplyError = effectiveChannel.ConfigApplyError
	status.LastEventAt = effectiveChannel.LastEventAt
	status.LastBatchAt = effectiveChannel.LastBatchAt
	status.ReceivedCount = effectiveChannel.ReceivedCount
	status.DuplicateCount = effectiveChannel.DuplicateCount
	status.DroppedCount = effectiveChannel.DroppedCount
	status.ParseErrorCount = effectiveChannel.ParseErrorCount
	status.AuthFailCount = effectiveChannel.AuthFailCount
	status.ExpectMissedAt = effectiveChannel.ExpectMissedAt
	status.ExpectSatisfiedAt = effectiveChannel.ExpectSatisfiedAt
	return status
}

func (s *Service) GetEventChannel(ctx context.Context, clusterID uint) (*EventChannelStatus, error) {
	channel, err := s.repo.GetEngineEventChannel(ctx, clusterID)
	if err != nil && err != ErrEventChannelNotFound {
		return nil, err
	}
	return s.toEventChannelStatus(ctx, clusterID, channel), nil
}

func (s *Service) EnableEventChannelForInstall(ctx context.Context, clusterID uint, version string) error {
	version = strings.TrimSpace(version)
	if !seatunnel.SupportsNonTerminalJobStateEvents(version) {
		return nil
	}
	enabled := true
	_, err := s.updateEventChannel(ctx, executionapp.Actor{IsAdmin: true}, clusterID, &UpdateEventChannelRequest{Enabled: &enabled}, version)
	return err
}

func (s *Service) PrepareEventChannelForK8sDeploy(ctx context.Context, clusterID uint, version string, callbackURL string) (*clusterapp.K8sEventChannelSettings, error) {
	if !s.clusterSupportsEventChannel(ctx, clusterID) {
		return nil, ErrEventChannelUnsupportedInfra
	}
	effectiveVersion := strings.TrimSpace(version)
	if effectiveVersion == "" {
		effectiveVersion = s.clusterVersion(ctx, clusterID)
	}
	if !seatunnel.SupportsJobStateEvents(effectiveVersion) {
		return nil, ErrEventChannelVersionUnsupported
	}
	override := strings.TrimSpace(callbackURL)
	if override != "" && s.clusterK8sCallbackProvider != nil && s.clusterK8sCallbackProvider.IsKubernetesCluster(ctx, clusterID) {
		if err := s.clusterK8sCallbackProvider.SetK8sSTXCallbackURL(ctx, clusterID, override); err != nil {
			return nil, err
		}
	}
	var url string
	if override != "" {
		url = engineEventsURL(override, clusterID)
	} else {
		url = s.resolveEngineEventsURL(ctx, clusterID)
	}
	if url == "" {
		return nil, ErrEventChannelExternalURLMissing
	}
	if controlplaneurl.IsLoopbackURL(url) {
		return nil, ErrEventChannelCallbackLoopback
	}
	if config.Config == nil || strings.TrimSpace(config.Config.App.SessionSecret) == "" {
		return nil, ErrEventChannelSecretMissing
	}

	channel, err := s.repo.GetEngineEventChannel(ctx, clusterID)
	if err != nil && err != ErrEventChannelNotFound {
		return nil, err
	}
	if channel == nil {
		channel = &EngineEventChannel{ClusterID: clusterID}
	}
	previousState := eventChannelState(channel)
	now := s.events.clock()
	rotated := false
	if strings.TrimSpace(channel.TokenNonce) == "" || !channel.Enabled {
		nonce, nonceErr := newEventTokenNonce()
		if nonceErr != nil {
			return nil, nonceErr
		}
		channel.TokenNonce = nonce
		rotated = true
	}
	channel.Enabled = true
	channel.ReportNonTerminal = seatunnel.SupportsNonTerminalJobStateEvents(effectiveVersion)
	channel.RestartRequired = false
	channel.ConfigAppliedAt = &now
	channel.ConfigApplyError = ""
	if rotated {
		channel.LastEventAt = nil
		channel.ExpectMissedAt = nil
		channel.ExpectSatisfiedAt = nil
	}
	if err := s.repo.SaveEngineEventChannel(ctx, channel); err != nil {
		return nil, err
	}
	s.reportEventChannelState(clusterID, previousState, eventChannelState(channel))
	return &clusterapp.K8sEventChannelSettings{
		CallbackURL:       url,
		AuthToken:         buildEngineEventToken(clusterID, channel.TokenNonce),
		ReportNonTerminal: channel.ReportNonTerminal,
	}, nil
}

func (s *Service) EnableEventChannelForK8sDeploy(ctx context.Context, clusterID uint, version string, callbackURL string) error {
	enabled := true
	req := &UpdateEventChannelRequest{Enabled: &enabled}
	if strings.TrimSpace(callbackURL) != "" {
		url := strings.TrimSpace(callbackURL)
		req.STXCallbackURL = &url
	}
	_, err := s.updateEventChannel(ctx, executionapp.Actor{IsAdmin: true}, clusterID, req, version)
	return err
}

func (s *Service) UpdateEventChannelForActor(ctx context.Context, actor executionapp.Actor, clusterID uint, req *UpdateEventChannelRequest) (*EventChannelStatus, error) {
	return s.updateEventChannel(ctx, actor, clusterID, req, "")
}

func (s *Service) updateEventChannel(ctx context.Context, actor executionapp.Actor, clusterID uint, req *UpdateEventChannelRequest, versionOverride string) (*EventChannelStatus, error) {
	if !actor.IsAdmin {
		return nil, ErrEventChannelPermissionDenied
	}
	if !s.clusterSupportsEventChannel(ctx, clusterID) {
		return nil, ErrEventChannelUnsupportedInfra
	}
	if req == nil {
		req = &UpdateEventChannelRequest{}
	}
	isAppTemplate := s.isKubernetesApplicationTemplate(ctx, clusterID)
	if !isAppTemplate && s.eventConfigApplier == nil {
		return nil, ErrEventChannelApplierMissing
	}
	channel, err := s.repo.GetEngineEventChannel(ctx, clusterID)
	if err != nil && err != ErrEventChannelNotFound {
		return nil, err
	}
	if channel == nil {
		channel = &EngineEventChannel{ClusterID: clusterID}
	}
	previousState := eventChannelState(channel)
	enable := channel.Enabled
	if req.Enabled != nil {
		enable = *req.Enabled
	}
	userID := uint(actor.UserID)
	now := s.events.clock()

	isK8s := s.isKubernetesClusterForEvents(ctx, clusterID)
	callbackOverride := ""
	callbackOverrideSet := false
	if req.STXCallbackURL != nil {
		override := strings.TrimSpace(*req.STXCallbackURL)
		callbackOverride = override
		callbackOverrideSet = true
		switch {
		case isK8s:
			if s.clusterK8sCallbackProvider != nil {
				if err := s.clusterK8sCallbackProvider.SetK8sSTXCallbackURL(ctx, clusterID, override); err != nil {
					return nil, err
				}
			}
		case override != "":
			return nil, ErrEventChannelCallbackNotApplicable
		}
	}

	var settings *EngineEventReportSettings
	if enable {
		version := strings.TrimSpace(versionOverride)
		if version == "" {
			version = s.clusterVersion(ctx, clusterID)
		}
		if !seatunnel.SupportsJobStateEvents(version) {
			return nil, ErrEventChannelVersionUnsupported
		}
		url := s.resolveEngineEventsURL(ctx, clusterID)
		if isK8s && callbackOverrideSet && callbackOverride != "" && s.clusterK8sCallbackProvider == nil {
			url = engineEventsURL(callbackOverride, clusterID)
		}
		if url == "" {
			return nil, ErrEventChannelExternalURLMissing
		}
		if isK8s && controlplaneurl.IsLoopbackURL(url) {
			return nil, ErrEventChannelCallbackLoopback
		}
		if config.Config == nil || strings.TrimSpace(config.Config.App.SessionSecret) == "" {
			return nil, ErrEventChannelSecretMissing
		}
		rotated := false
		if req.RotateToken || strings.TrimSpace(channel.TokenNonce) == "" || !channel.Enabled {
			nonce, nonceErr := newEventTokenNonce()
			if nonceErr != nil {
				return nil, nonceErr
			}
			channel.TokenNonce = nonce
			rotated = true
		}
		channel.ReportNonTerminal = seatunnel.SupportsNonTerminalJobStateEvents(version)
		settings = &EngineEventReportSettings{
			URL:               url,
			Headers:           map[string]string{"Authorization": "Bearer " + buildEngineEventToken(clusterID, channel.TokenNonce)},
			ReportNonTerminal: channel.ReportNonTerminal,
		}
		if rotated || !channel.Enabled {
			channel.LastEventAt = nil
			channel.ExpectMissedAt = nil
			channel.ExpectSatisfiedAt = nil
		}
		channel.RestartRequired = !isAppTemplate && versionOverride == ""
	}

	var results []EngineEventReportNodeResult
	var applyErr error
	if isAppTemplate {
		results = []EngineEventReportNodeResult{{Template: true, Changed: true, Pushed: true}}
	} else {
		results, applyErr = s.eventConfigApplier.ApplyEventReportConfig(ctx, clusterID, settings, userID)
	}
	channel.Enabled = enable
	if applyErr != nil {
		channel.ConfigApplyError = applyErr.Error()
	} else {
		channel.ConfigApplyError = summarizeEventConfigErrors(results)
		channel.ConfigAppliedAt = &now
	}
	if !enable {
		channel.TokenNonce = ""
		channel.RestartRequired = false
	}
	if err := s.repo.SaveEngineEventChannel(ctx, channel); err != nil {
		return nil, err
	}
	s.reportEventChannelState(clusterID, previousState, eventChannelState(channel))
	if applyErr != nil {
		return nil, applyErr
	}
	status := s.toEventChannelStatus(ctx, clusterID, channel)
	status.Configs = results
	return status, nil
}

func summarizeEventConfigErrors(results []EngineEventReportNodeResult) string {
	var parts []string
	for _, item := range results {
		if item.Error == "" {
			continue
		}
		target := "template"
		if item.HostID != nil {
			target = "host " + strconv.FormatUint(uint64(*item.HostID), 10)
		}
		parts = append(parts, target+": "+item.Error)
	}
	return strings.Join(parts, "; ")
}

func (s *Service) IngestEngineEvents(ctx context.Context, clusterID uint, authorization string, body []byte) (*EngineEventIngestResult, error) {
	result := &EngineEventIngestResult{}
	channel, err := s.repo.GetEngineEventChannel(ctx, clusterID)
	if err != nil {
		if err == ErrEventChannelNotFound {
			result.Ignored = "channel_disabled"
			return result, nil
		}
		return nil, err
	}
	if !channel.Enabled {
		result.Ignored = "channel_disabled"
		return result, nil
	}
	if !validateEngineEventAuthorization(clusterID, channel.TokenNonce, authorization) {
		_ = s.repo.UpdateEngineEventChannelStats(ctx, clusterID, map[string]int64{"auth_fail_count": 1}, nil)
		return nil, ErrEventChannelUnauthorized
	}
	now := s.events.clock()

	var raw []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&raw); err != nil {
		logger.WarnF(ctx, "[Sync] engine event batch is not a JSON array: cluster=%d bytes=%d", clusterID, len(body))
		_ = s.repo.UpdateEngineEventChannelStats(ctx, clusterID, map[string]int64{"parse_error_count": 1}, map[string]any{"last_batch_at": now})
		result.Ignored = "invalid_payload"
		return result, nil
	}

	unlock := s.lockExternalEvents(clusterID)
	defer unlock()
	jobCache := map[string][]*JobInstance{}
	events := make([]*EngineEvent, 0, len(raw))
	seen := map[string]*EngineEvent{}
	statusJobs := map[string]*JobInstance{}
	type delaySample struct {
		jobID uint
		atMs  int64
		delay int64
	}
	var delaySamples []delaySample
	externalSamples := map[uint][]EngineEvent{}
	for _, item := range raw {
		event, job, keep := s.sanitizeEngineEvent(ctx, clusterID, item, jobCache, now)
		if !keep {
			result.Dropped++
			continue
		}
		if event.EventType == EngineEventTypeMessageDelayed && job != nil && job.Source == JobSourceExternal && !isFinalNormalizedJobStatus(job.Status) {
			sample := *event
			sample.Payload = JSONMap{"delay_ms": event.Payload["delay_ms"]}
			externalSamples[job.ID] = append(externalSamples[job.ID], sample)
		}
		if event.EventType == EngineEventTypeMessageDelayed && job != nil && job.Source != JobSourceExternal {
			delaySamples = append(delaySamples, delaySample{jobID: job.ID, atMs: int64Field(item, "createdTime"), delay: int64Field(event.Payload, "delay_ms")})
		}
		if kept, ok := seen[event.DedupeKey]; ok {
			if event.EventType == EngineEventTypeMessageDelayed && int64Field(event.Payload, "delay_ms") > int64Field(kept.Payload, "delay_ms") {
				kept.Payload["delay_ms"] = event.Payload["delay_ms"]
			}
			result.Duplicates++
			continue
		}
		seen[event.DedupeKey] = event
		events = append(events, event)
		if job != nil && job.Source != JobSourceExternal && event.EventType == EngineEventTypeJobStatus {
			statusJobs[event.EngineJobID] = job
		} else if event.EventType == EngineEventTypeJobStatus && event.EngineJobID != "" {
			if job != nil && job.ExternalNextID == nil {
				statusJobs[event.EngineJobID] = job
			}
			s.requestExternalDiscovery(clusterID)
		}
	}

	keys := make([]string, 0, len(events))
	for _, event := range events {
		keys = append(keys, event.DedupeKey)
	}
	existing, err := s.repo.ExistingEngineEventDedupeKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	fresh := make([]*EngineEvent, 0, len(events))
	var delayBumps []*EngineEvent
	for _, event := range events {
		if existing[event.DedupeKey] {
			if event.EventType == EngineEventTypeMessageDelayed {
				delayBumps = append(delayBumps, event)
			}
			result.Duplicates++
			continue
		}
		fresh = append(fresh, event)
	}
	if err := s.repo.InsertEngineEventsIgnoreDuplicates(ctx, fresh); err != nil {
		return nil, err
	}
	if _, err := s.repo.BumpEngineEventDelayIfGreater(ctx, delayBumps); err != nil {
		return nil, err
	}
	result.Accepted = len(fresh)
	boundaries := map[uint]bool{}
	for _, event := range events {
		jobs := jobCache[event.EngineJobID]
		if len(jobs) == 0 || jobs[0].Source != JobSourceExternal {
			continue
		}
		if event.JobInstanceID != nil {
			continue
		}
		for i := 0; i+1 < len(jobs); i++ {
			job := jobs[i]
			if runStart(job) != event.EventTimeMs/1000 || boundaries[job.ID] {
				continue
			}
			boundaries[job.ID] = true
			if err := s.repairEventBoundary(ctx, jobs[i+1], job); err != nil {
				return nil, err
			}
		}
	}

	for jobID, samples := range externalSamples {
		s.recordExternalDelayBatch(jobID, samples)
	}
	freshStatus := map[string]bool{}
	for _, event := range fresh {
		if event.EventType == EngineEventTypeMessageDelayed && event.JobInstanceID == nil && len(jobCache[event.EngineJobID]) > 0 {
			s.requestExternalDiscovery(clusterID)
		}
		if event.EventType == EngineEventTypeJobStatus {
			freshStatus[event.EngineJobID] = true
		}
	}
	satisfied := false
	for engineJobID, job := range statusJobs {
		if freshStatus[engineJobID] {
			s.enqueueEventRefresh(job.ID)
		}
		if job.Source != JobSourceExternal && s.satisfyEventExpectation(engineJobID) {
			satisfied = true
		}
	}
	newestByJob := map[uint]int64{}
	for _, sample := range delaySamples {
		if sample.atMs > newestByJob[sample.jobID] {
			newestByJob[sample.jobID] = sample.atMs
		}
	}
	for jobID, newest := range newestByJob {
		s.noteCDCDelayBatch(jobID, newest, now)
	}
	for _, sample := range delaySamples {
		s.recordCDCDelay(sample.jobID, sample.delay, sample.atMs)
	}

	fields := map[string]any{"last_batch_at": now}
	if len(raw) > 0 {
		fields["last_event_at"] = now
		fields["restart_required"] = false
	}
	if satisfied {
		fields["expect_satisfied_at"] = now
	}
	_ = s.updateEventChannelStatsWithAlert(ctx, clusterID, map[string]int64{
		"received_count":  int64(result.Accepted),
		"duplicate_count": int64(result.Duplicates),
		"dropped_count":   int64(result.Dropped),
	}, fields)
	return result, nil
}

func (s *Service) sanitizeEngineEvent(ctx context.Context, clusterID uint, item map[string]any, jobCache map[string][]*JobInstance, now time.Time) (*EngineEvent, *JobInstance, bool) {
	eventType := strings.ToUpper(strings.TrimSpace(stringField(item, "eventType")))
	if eventType == "" || eventType == EngineEventTypeStainTrace {
		return nil, nil, false
	}
	engineJobID := strings.TrimSpace(stringField(item, "jobId"))
	createdTime := int64Field(item, "createdTime")
	if createdTime <= 0 {
		createdTime = now.UnixMilli()
	}
	payload := JSONMap{}
	for key, value := range item {
		switch key {
		case "eventType", "jobId", "createdTime", "record":
			continue
		}
		payload[key] = value
	}
	jobStatus := strings.ToUpper(strings.TrimSpace(stringField(item, "jobStatus")))
	dedupeTime := createdTime
	if eventType == EngineEventTypeMessageDelayed {
		payload = JSONMap{"delay_ms": int64Field(item, "delayTime")}
		dedupeTime = createdTime - createdTime%60000
		createdTime = dedupeTime
	}
	if strings.HasPrefix(eventType, "SCHEMA_CHANGE_") {
		payload = JSONMap(stripPayloadKeys(map[string]any(payload), "changeAfter"))
	}
	payload = JSONMap(audit.RedactDetails(audit.AuditDetails(payload)))
	if encoded, err := json.Marshal(payload); err != nil || len(encoded) > engineEventPayloadMaxBytes {
		payload = scalarOnlyPayload(payload)
		payload["truncated"] = true
	}

	var job *JobInstance
	pendingDelay := false
	if engineJobID != "" {
		cached, ok := jobCache[engineJobID]
		if !ok {
			cached = s.clusterEventJobs(ctx, clusterID, engineJobID)
			jobCache[engineJobID] = cached
		}
		originalTime := int64Field(item, "createdTime")
		job = eventRun(cached, originalTime)
		if len(cached) == 0 || cached[0].Source == JobSourceExternal {
			createdTime = originalTime
			if originalTime <= 0 {
				dedupeTime = 0
			} else if eventType == EngineEventTypeMessageDelayed {
				if job == nil {
					dedupeTime = originalTime
					pendingDelay = true
				}
			}
		}
	}
	event := &EngineEvent{
		ClusterID:   clusterID,
		EngineJobID: engineJobID,
		EventType:   eventType,
		JobStatus:   jobStatus,
		EventTimeMs: createdTime,
		Payload:     payload,
		ReceivedAt:  now,
	}
	if job != nil {
		id := job.ID
		event.JobInstanceID = &id
	}
	if job != nil && job.Source == JobSourceExternal && eventType == EngineEventTypeMessageDelayed {
		event.DedupeKey = externalDelayDedupeKey(job, createdTime)
	} else {
		event.DedupeKey = engineEventDedupeKey(clusterID, engineJobID, eventType, jobStatus, dedupeTime, payload)
	}
	if pendingDelay {
		event.DedupeKey = pendingDelayPrefix + event.DedupeKey[len(pendingDelayPrefix):]
	}
	return event, job, true
}

func engineEventDedupeKey(clusterID uint, engineJobID, eventType, jobStatus string, createdTime int64, payload JSONMap) string {
	var canonical []byte
	if eventType == EngineEventTypeMessageDelayed {
		canonical = []byte(fmt.Sprintf("%d|%s|%s|%d", clusterID, engineJobID, eventType, createdTime))
	} else {
		encoded, _ := json.Marshal(payload)
		canonical = []byte(fmt.Sprintf("%d|%s|%s|%s|%d|%s", clusterID, engineJobID, eventType, jobStatus, createdTime, encoded))
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

func stripPayloadKeys(value map[string]any, keys ...string) map[string]any {
	drop := map[string]bool{}
	for _, key := range keys {
		drop[key] = true
	}
	var walk func(any) any
	walk = func(node any) any {
		switch typed := node.(type) {
		case map[string]any:
			out := make(map[string]any, len(typed))
			for key, item := range typed {
				if drop[key] {
					continue
				}
				out[key] = walk(item)
			}
			return out
		case []any:
			out := make([]any, len(typed))
			for index, item := range typed {
				out[index] = walk(item)
			}
			return out
		default:
			return node
		}
	}
	result, _ := walk(value).(map[string]any)
	return result
}

func scalarOnlyPayload(payload JSONMap) JSONMap {
	out := JSONMap{}
	for key, value := range payload {
		switch typed := value.(type) {
		case string:
			if len(typed) > 512 {
				typed = typed[:512]
			}
			out[key] = typed
		case bool, json.Number, float64, int64, int:
			out[key] = typed
		}
	}
	return out
}

func stringField(item map[string]any, key string) string {
	switch value := item[key].(type) {
	case string:
		return value
	case json.Number:
		return value.String()
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", value)
	}
}

func int64Field(item map[string]any, key string) int64 {
	value, ok := anyToInt64(item[key])
	if !ok {
		return 0
	}
	return value
}

func (s *Service) enqueueEventRefresh(jobID uint) {
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.pending == nil {
		state.pending = map[uint]time.Time{}
	}
	if _, exists := state.pending[jobID]; !exists {
		state.pending[jobID] = state.clock()
	}
}

func (s *Service) takeDueEventRefreshes() []uint {
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	now := state.clock()
	var due []uint
	for jobID, at := range state.pending {
		if now.Sub(at) >= engineEventRefreshDebounce {
			due = append(due, jobID)
			delete(state.pending, jobID)
		}
	}
	return due
}

func (s *Service) registerEventExpectation(ctx context.Context, job *JobInstance, clusterID uint) {
	if s == nil || s.repo == nil || job == nil || clusterID == 0 || strings.TrimSpace(job.EngineJobID) == "" {
		return
	}
	channel, err := s.repo.GetEngineEventChannel(ctx, clusterID)
	if err != nil || channel == nil || !channel.Enabled || !channel.ReportNonTerminal || channel.LastEventAt == nil {
		return
	}
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.expectations == nil {
		state.expectations = map[string]eventExpectation{}
	}
	state.expectations[strings.TrimSpace(job.EngineJobID)] = eventExpectation{clusterID: clusterID, deadline: state.clock().Add(engineEventExpectWindow)}
}

func (s *Service) satisfyEventExpectation(engineJobID string) bool {
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	if _, ok := state.expectations[engineJobID]; !ok {
		return false
	}
	delete(state.expectations, engineJobID)
	return true
}

func (s *Service) takeMissedEventExpectations() []uint {
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	now := state.clock()
	clusters := map[uint]bool{}
	for engineJobID, expectation := range state.expectations {
		if now.After(expectation.deadline) {
			clusters[expectation.clusterID] = true
			delete(state.expectations, engineJobID)
		}
	}
	out := make([]uint, 0, len(clusters))
	for clusterID := range clusters {
		out = append(out, clusterID)
	}
	return out
}

func (s *Service) recordCDCDelay(jobID uint, delayMs int64, sampleMs int64) {
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.cdcDelays == nil {
		state.cdcDelays = map[uint]*cdcDelayState{}
	}
	now := state.clock()
	if !s.addCDCDelaySample(jobID, delayMs, sampleMs, now) {
		return
	}
	current, ok := state.cdcDelays[jobID]
	if !ok || now.Sub(current.windowStart) > time.Minute {
		current = &cdcDelayState{windowStart: now}
		state.cdcDelays[jobID] = current
	}
	if delayMs > current.maxMs {
		current.maxMs = delayMs
	}
	current.sampleMs = sampleMs
	current.latestMs = delayMs
	current.at = now
}

func (s *Service) jobCDCDelay(jobID uint) *JobCDCDelay {
	if s == nil {
		return nil
	}
	state := &s.events
	state.mu.Lock()
	defer state.mu.Unlock()
	current, ok := state.cdcDelays[jobID]
	if !ok {
		return nil
	}
	return &JobCDCDelay{
		LatestMs: current.latestMs,
		MaxMs:    current.maxMs,
		At:       current.at,
		Fresh:    state.clock().Sub(current.at) <= cdcDelayFreshWindow,
	}
}

func (s *Service) decorateJobRuntime(job *JobInstance) {
	if job == nil {
		return
	}
	if strings.TrimSpace(job.Mode) == "" {
		if m := strings.TrimSpace(stringValue(job.SubmitSpec, "mode")); m != "" {
			job.Mode = m
		}
	}
	job.CDCDelay = s.jobCDCDelay(job.ID)
}

func (s *Service) StartEngineEventRuntime(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	go func() {
		refreshTicker := time.NewTicker(250 * time.Millisecond)
		expectTicker := time.NewTicker(5 * time.Second)
		purgeTicker := time.NewTicker(time.Hour)
		cdcDelayTicker := time.NewTicker(cdcDelayEvalInterval)
		defer cdcDelayTicker.Stop()
		defer refreshTicker.Stop()
		defer expectTicker.Stop()
		defer purgeTicker.Stop()
		limiter := make(chan struct{}, engineEventRefreshConcurrent)
		for {
			select {
			case <-ctx.Done():
				return
			case <-refreshTicker.C:
				for _, jobID := range s.takeDueEventRefreshes() {
					limiter <- struct{}{}
					go func(id uint) {
						defer func() { <-limiter }()
						refreshCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
						defer cancel()
						if _, err := s.RefreshJobByID(refreshCtx, id); err != nil {
							logger.WarnF(refreshCtx, "[Sync] event-triggered refresh failed: job=%d err=%v", id, err)
						}
					}(jobID)
				}
			case <-expectTicker.C:
				now := s.events.clock()
				for _, clusterID := range s.takeMissedEventExpectations() {
					logger.WarnF(ctx, "[Sync] expected engine status event not received in time: cluster=%d", clusterID)
					_ = s.updateEventChannelStatsWithAlert(ctx, clusterID, nil, map[string]any{"expect_missed_at": now})
				}
			case <-cdcDelayTicker.C:
				s.evaluateCDCDelayAlerts(withActiveJobSnapshot(ctx))
			case <-purgeTicker.C:
				if removed, err := s.repo.PurgeEngineEventsBefore(ctx, s.events.clock().Add(-engineEventRetention)); err != nil {
					logger.WarnF(ctx, "[Sync] purge engine events failed: %v", err)
				} else if removed > 0 {
					logger.InfoF(ctx, "[Sync] purged %d expired engine events", removed)
				}
				if removed, err := s.repo.PurgeJobTombstonesBefore(ctx, s.events.clock().Add(-jobTombstoneRetention)); err != nil {
					logger.WarnF(ctx, "[Sync] purge job tombstones failed: %v", err)
				} else if removed > 0 {
					logger.InfoF(ctx, "[Sync] purged %d expired job tombstones", removed)
				}
			}
		}
	}()
}

type JobEventListResult struct {
	Total  int64          `json:"total"`
	Events []*EngineEvent `json:"events"`
}

func (s *Service) ListJobEventsForActor(ctx context.Context, actor executionapp.Actor, jobID uint, eventTypes []string, page, size int) (*JobEventListResult, error) {
	if _, err := s.getJobInstanceForActor(ctx, actor, jobID); err != nil {
		return nil, err
	}
	if size > 200 {
		size = 200
	}
	normalized := make([]string, 0, len(eventTypes))
	for _, eventType := range eventTypes {
		if trimmed := strings.ToUpper(strings.TrimSpace(eventType)); trimmed != "" {
			normalized = append(normalized, trimmed)
		}
	}
	events, total, err := s.repo.ListEngineEventsByJob(ctx, jobID, normalized, page, size)
	if err != nil {
		return nil, err
	}
	if events == nil {
		events = []*EngineEvent{}
	}
	return &JobEventListResult{Total: total, Events: events}, nil
}
