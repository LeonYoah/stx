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
	"log"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	syncAlertQueueSize = 1024

	syncAlertRefreshQueueLimit = syncAlertQueueSize / 2

	syncAlertSweepInterval = time.Minute

	syncAlertMessageDisplayLimit = syncalert.MaxMessageLength

	defaultSyncStatusUnavailableWindow = 300 * time.Second
)

type syncAlertRuleMeta struct {
	Name     string
	NameEN   string
	Severity AlertSeverity
}

var syncAlertRuleCatalog = map[string]syncAlertRuleMeta{
	syncalert.RuleSubmitFailed:         {Name: "作业提交失败", NameEN: "Job submit failed", Severity: AlertSeverityCritical},
	syncalert.RuleSubmitTimeout:        {Name: "作业提交超时", NameEN: "Job submit timed out", Severity: AlertSeverityCritical},
	syncalert.RuleJobFailed:            {Name: "作业运行失败", NameEN: "Job run failed", Severity: AlertSeverityCritical},
	syncalert.RuleStopTimeout:          {Name: "作业停止超时", NameEN: "Job stop timed out", Severity: AlertSeverityWarning},
	syncalert.RuleCDCDelayHigh:         {Name: "CDC 延迟过高", NameEN: "CDC delay high", Severity: AlertSeverityWarning},
	syncalert.RuleStatusUnavailable:    {Name: "作业状态获取失败", NameEN: "Job status unavailable", Severity: AlertSeverityWarning},
	syncalert.RuleEventChannelDegraded: {Name: "事件通道降级", NameEN: "Event channel degraded", Severity: AlertSeverityWarning},
}

func syncAlertRuleName(ruleKey string) string {
	if meta, ok := syncAlertRuleCatalog[ruleKey]; ok {
		return meta.Name
	}
	return ruleKey
}

func syncAlertRuleNameEN(ruleKey string) string {
	if meta, ok := syncAlertRuleCatalog[ruleKey]; ok && strings.TrimSpace(meta.NameEN) != "" {
		return meta.NameEN
	}
	return ruleKey
}

type SyncAlertHub struct {
	service *Service
	queue   chan syncalert.Signal
	dropped atomic.Int64

	lastDropLogMinute atomic.Int64

	droppedRefresh atomic.Int64
	now            func() time.Time

	beforeRemindDispatch func()
}

func (s *Service) NewSyncAlertHub() *SyncAlertHub {
	return &SyncAlertHub{service: s, queue: make(chan syncalert.Signal, syncAlertQueueSize)}
}

func (h *SyncAlertHub) clock() time.Time {
	if h.now != nil {
		return h.now().UTC()
	}
	return timeNowUTC()
}

func (h *SyncAlertHub) ReportSyncAlert(signal syncalert.Signal) {
	h.TryReportSyncAlert(signal)
}

func (h *SyncAlertHub) TryReportSyncAlert(signal syncalert.Signal) bool {
	if h == nil {
		return false
	}
	if signal.OccurredAt.IsZero() {
		signal.OccurredAt = h.clock()
	}
	if signal.Kind == syncalert.KindRefresh && !signal.StateChange && len(h.queue) >= syncAlertRefreshQueueLimit {
		h.droppedRefresh.Add(1)
		return false
	}
	select {
	case h.queue <- signal:
		return true
	default:
		dropped := h.dropped.Add(1)
		minute := h.clock().Unix() / 60
		if h.lastDropLogMinute.Swap(minute) != minute {
			log.Printf("[Monitoring] sync alert buffer full, signal dropped: rule=%s task=%d cluster=%d dropped_total=%d", signal.RuleKey, signal.TaskID, signal.ClusterID, dropped)
		}
		return false
	}
}

func (h *SyncAlertHub) Start(ctx context.Context) {
	if h == nil || h.service == nil || h.service.repo == nil {
		return
	}
	if err := h.service.reconcileStaleK8sAppSyncAlertEpisodes(ctx, nil); err != nil {
		log.Printf("[Monitoring] reconcile stale k8s application sync episodes failed: %v", err)
	}
	go func() {
		ticker := time.NewTicker(syncAlertSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case signal := <-h.queue:
				if err := h.handle(ctx, signal); err != nil {
					log.Printf("[Monitoring] handle sync alert failed: rule=%s task=%d cluster=%d err=%v", signal.RuleKey, signal.TaskID, signal.ClusterID, err)
				}
			case <-ticker.C:

				h.drainQueued(ctx)
				if err := h.sweep(ctx); err != nil {
					log.Printf("[Monitoring] sweep sync alert reminders failed: %v", err)
				}
			}
		}
	}()
}

func (h *SyncAlertHub) drainQueued(ctx context.Context) {
	for n := len(h.queue); n > 0; n-- {
		select {
		case signal := <-h.queue:
			if err := h.handle(ctx, signal); err != nil {
				log.Printf("[Monitoring] handle sync alert failed: rule=%s task=%d cluster=%d err=%v", signal.RuleKey, signal.TaskID, signal.ClusterID, err)
			}
		default:
			return
		}
	}
}

func (h *SyncAlertHub) handle(ctx context.Context, signal syncalert.Signal) error {
	if signal.OccurredAt.IsZero() {
		signal.OccurredAt = h.clock()
	}
	signal.OccurredAt = signal.OccurredAt.UTC()

	if strings.TrimSpace(signal.ClusterName) == "" && signal.ClusterID > 0 && h.service.clusterService != nil {
		if info, err := h.service.clusterService.Get(ctx, signal.ClusterID); err == nil && info != nil {
			signal.ClusterName = strings.TrimSpace(info.Name)
		}
	}
	if signal.RuleKey == syncalert.RuleStatusUnavailable && signal.ClusterID > 0 && (signal.Kind == syncalert.KindObserve || signal.Kind == syncalert.KindFire) {
		if h.service != nil && h.service.isK8sApplicationCluster(ctx, signal.ClusterID) {
			return h.service.reconcileStaleK8sAppSyncAlertEpisodes(ctx, nil)
		}
	}
	switch signal.Kind {
	case syncalert.KindFire:
		switch {
		case syncalert.IsTaskRule(signal.RuleKey):
			return h.fireTask(ctx, signal)
		case syncalert.IsClusterRule(signal.RuleKey):
			return h.fireCluster(ctx, signal)
		}
		return nil
	case syncalert.KindObserve:
		return h.observeCluster(ctx, signal)
	case syncalert.KindResolve:
		return h.resolve(ctx, signal)
	case syncalert.KindRefresh:
		return h.refreshTask(ctx, signal)
	default:
		return nil
	}
}

func (h *SyncAlertHub) fireTask(ctx context.Context, signal syncalert.Signal) error {
	if signal.TaskID == 0 {
		return nil
	}
	policy, err := h.service.repo.GetSyncJobAlertPolicyByTaskID(ctx, signal.TaskID)
	if err != nil {
		return err
	}
	if policy == nil || !policy.Enabled || !syncJobPolicyHasRule(policy, signal.RuleKey) {
		return nil
	}
	episode, created, err := h.upsertEpisode(ctx, SyncAlertEpisodeScopeTask, signal, syncAlertRuleCatalog[signal.RuleKey].Severity)
	if err != nil || !created {
		return err
	}
	return h.dispatchEpisode(ctx, episode, []*AlertPolicy{policy}, NotificationDeliveryEventTypeFiring, true, false)
}

func (h *SyncAlertHub) fireCluster(ctx context.Context, signal syncalert.Signal) error {
	if signal.ClusterID == 0 {
		return nil
	}
	rule, err := h.clusterRule(ctx, signal.ClusterID, signal.RuleKey)
	if err != nil {
		return err
	}
	if rule == nil || !rule.Enabled {
		return nil
	}
	episode, created, err := h.upsertEpisode(ctx, SyncAlertEpisodeScopeCluster, signal, normalizeAlertPolicySeverity(rule.Severity))
	if err != nil || !created {
		return err
	}
	return h.dispatchEpisode(ctx, episode, rule.deliveryPolicies(), NotificationDeliveryEventTypeFiring, true, false)
}

func (h *SyncAlertHub) observeCluster(ctx context.Context, signal syncalert.Signal) error {
	if signal.ClusterID == 0 || !syncalert.IsClusterRule(signal.RuleKey) {
		return nil
	}
	existing, err := h.service.repo.FindFiringSyncAlertEpisode(ctx, SyncAlertEpisodeScopeCluster, signal.ClusterID, 0, signal.RuleKey)
	if err != nil {
		return err
	}
	if existing != nil {
		return h.fireCluster(ctx, signal)
	}
	rule, err := h.clusterRule(ctx, signal.ClusterID, signal.RuleKey)
	if err != nil || rule == nil || !rule.Enabled {
		return err
	}
	window := time.Duration(rule.ForSeconds) * time.Second
	if window <= 0 {
		window = defaultSyncStatusUnavailableWindow
	}
	since := signal.Since
	if since.IsZero() {
		since = signal.OccurredAt
	}
	if signal.OccurredAt.Sub(since.UTC()) < window {
		return nil
	}
	return h.fireCluster(ctx, signal)
}

func (h *SyncAlertHub) resolve(ctx context.Context, signal syncalert.Signal) error {
	repo := h.service.repo
	switch signal.ResolveScope {
	case syncalert.ResolveTaskRunHealthy, syncalert.ResolveJobTerminal:
		if signal.TaskID == 0 {
			return nil
		}
		rules := []string{syncalert.RuleSubmitFailed, syncalert.RuleSubmitTimeout, syncalert.RuleJobFailed}
		if signal.ResolveScope == syncalert.ResolveJobTerminal {
			rules = []string{syncalert.RuleStopTimeout}
		}
		episodes, err := repo.ListFiringSyncAlertEpisodesByTask(ctx, signal.TaskID, rules)
		if err != nil || len(episodes) == 0 {
			return err
		}
		policy, err := repo.GetSyncJobAlertPolicyByTaskID(ctx, signal.TaskID)
		if err != nil {
			return err
		}
		var errs []error
		for _, episode := range episodes {
			if signal.ResolveScope == syncalert.ResolveJobTerminal && episode.LastJobID != signal.JobID {
				continue
			}
			errs = append(errs, h.resolveEpisode(ctx, episode, signal.OccurredAt, syncAlertResolveRecovered, singlePolicy(policy)))
		}
		return errors.Join(errs...)
	case syncalert.ResolveClusterRule:
		if signal.ClusterID == 0 {
			return nil
		}
		episode, err := repo.FindFiringSyncAlertEpisode(ctx, SyncAlertEpisodeScopeCluster, signal.ClusterID, 0, signal.RuleKey)
		if err != nil || episode == nil {
			return err
		}
		rule, err := h.clusterRule(ctx, signal.ClusterID, signal.RuleKey)
		if err != nil {
			return err
		}
		return h.resolveEpisode(ctx, episode, signal.OccurredAt, syncAlertResolveRecovered, rule.deliveryPolicies())
	case syncalert.ResolveCDCDelay:
		return h.resolveCDCDelay(ctx, signal)
	default:
		return nil
	}
}

func (h *SyncAlertHub) resolveEpisode(ctx context.Context, episode *SyncAlertEpisode, at time.Time, reason string, policies []*AlertPolicy) error {
	resolvedAt := at.UTC()
	episode.Status = SyncAlertEpisodeResolved
	episode.ResolvedAt = &resolvedAt
	episode.ResolveReason = reason
	markEpisodeCDCDelayClosed(episode, reason)
	if err := h.service.repo.SaveSyncAlertEpisode(ctx, episode); err != nil {
		return err
	}
	if reason != syncAlertResolveRecovered {
		return nil
	}
	recovering := make([]*AlertPolicy, 0, len(policies))
	for _, policy := range policies {
		if policy != nil && policy.Enabled && policy.SendRecovery {
			recovering = append(recovering, policy)
		}
	}
	return h.dispatchEpisode(ctx, episode, recovering, NotificationDeliveryEventTypeResolved, false, false)
}

func (h *SyncAlertHub) upsertEpisode(ctx context.Context, scope SyncAlertEpisodeScope, signal syncalert.Signal, severity AlertSeverity) (*SyncAlertEpisode, bool, error) {
	repo := h.service.repo
	taskID := signal.TaskID
	if scope == SyncAlertEpisodeScopeCluster {
		taskID = 0
	}
	existing, err := repo.FindFiringSyncAlertEpisode(ctx, scope, signal.ClusterID, taskID, signal.RuleKey)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		closed, err := h.episodeClosed(ctx, existing)
		if err != nil {
			return nil, false, err
		}
		if closed {

			if err := h.resolveEpisode(ctx, existing, signal.OccurredAt, syncAlertResolveClosed, nil); err != nil {
				return nil, false, err
			}
			existing = nil
		}
	}
	if existing != nil {
		existing.OccurrenceCount++
		applySignalToEpisode(existing, signal)
		return existing, false, repo.SaveSyncAlertEpisode(ctx, existing)
	}
	episode := &SyncAlertEpisode{
		Scope:           scope,
		ClusterID:       signal.ClusterID,
		TaskID:          taskID,
		RuleKey:         signal.RuleKey,
		Status:          SyncAlertEpisodeFiring,
		Severity:        severity,
		OccurrenceCount: 1,
		FirstFiredAt:    signal.OccurredAt,
	}
	applySignalToEpisode(episode, signal)
	if err := repo.CreateSyncAlertEpisode(ctx, episode); err != nil {
		return nil, false, err
	}
	return episode, true, nil
}

func applySignalToEpisode(episode *SyncAlertEpisode, signal syncalert.Signal) {
	episode.LastOccurredAt = signal.OccurredAt
	if name := normalizeSyncAlertText(signal.ClusterName, 255); name != "" {
		episode.ClusterName = name
	}
	if name := normalizeSyncAlertText(signal.TaskName, 255); name != "" {
		episode.TaskName = name
	}
	if signal.TaskCreatorID > 0 {
		episode.TaskCreatorID = signal.TaskCreatorID
	}
	if signal.JobID > 0 {
		episode.LastJobID = signal.JobID
		episode.LastEngineJobID = normalizeSyncAlertText(signal.EngineJobID, 64)
		episode.LastTriggerSource = normalizeSyncAlertText(signal.TriggerSource, 40)
	}
	if message := normalizeSyncAlertText(signal.Message, syncalert.MaxMessageLength); message != "" {
		episode.LastMessage = message
	}
	if signal.CDCDelay != nil {
		setEpisodeCDCDelayDetail(episode, signal.CDCDelay)
	}
}

func (h *SyncAlertHub) episodeClosed(ctx context.Context, episode *SyncAlertEpisode) (bool, error) {
	state, err := h.service.repo.GetAlertStateBySourceKey(ctx, buildSyncAlertSourceKey(episode.ID))
	if err != nil {
		return false, err
	}
	return resolveAlertHandlingStatus(state, timex.Now()) == AlertHandlingStatusClosed, nil
}

func (h *SyncAlertHub) sweep(ctx context.Context) error {
	ctx = withAlertSweepGuard(ctx)
	var errs []error
	errs = append(errs, h.service.reconcileStaleK8sAppSyncAlertEpisodes(ctx, nil))
	episodes, err := h.service.repo.ListFiringSyncAlertEpisodes(ctx, 500)
	if err != nil {
		errs = append(errs, err)
		return errors.Join(errs...)
	}
	for _, episode := range episodes {
		errs = append(errs, h.remindEpisode(ctx, episode.ID))
	}

	errs = append(errs, h.retryFailedRecoveries(ctx))
	return errors.Join(errs...)
}

func (h *SyncAlertHub) remindEpisode(ctx context.Context, episodeID uint) error {
	episode, reminding, version, err := h.remindCheck(ctx, episodeID)
	if err != nil || len(reminding) == 0 {
		return err
	}
	if hook := h.beforeRemindDispatch; hook != nil {
		hook()
	}
	if !h.remindStillValid(ctx, episodeID, version) {
		return nil
	}
	return h.dispatchEpisode(ctx, episode, reminding, NotificationDeliveryEventTypeFiring, false, true)
}

func (h *SyncAlertHub) remindCheck(ctx context.Context, episodeID uint) (*SyncAlertEpisode, []*AlertPolicy, uint64, error) {
	h.service.syncAlertEpisodeMu.Lock()
	defer h.service.syncAlertEpisodeMu.Unlock()
	version := h.service.syncAlertPolicyVersion
	episode, err := h.service.repo.GetSyncAlertEpisodeByID(ctx, episodeID)
	if err != nil || episode == nil || episode.Status != SyncAlertEpisodeFiring {
		return nil, nil, version, err
	}
	var policies []*AlertPolicy
	if episode.Scope == SyncAlertEpisodeScopeTask {
		policy, err := h.service.repo.GetSyncJobAlertPolicyByTaskID(ctx, episode.TaskID)
		if err != nil {
			return nil, nil, version, err
		}
		if policy == nil || !policy.Enabled || !syncJobPolicyHasRule(policy, episode.RuleKey) {
			return nil, nil, version, nil
		}

		if syncAlertRemindersPaused(episode) {
			return nil, nil, version, nil
		}
		policies = []*AlertPolicy{policy}
	} else {
		rule, ruleErr := h.clusterRule(ctx, episode.ClusterID, episode.RuleKey)
		if ruleErr != nil {
			return nil, nil, version, ruleErr
		}
		policies = rule.deliveryPolicies()
	}
	reminding := make([]*AlertPolicy, 0, len(policies))
	for _, policy := range policies {
		if policy.CooldownMinutes > 0 {
			reminding = append(reminding, policy)
		}
	}
	return episode, reminding, version, nil
}

func (h *SyncAlertHub) remindStillValid(ctx context.Context, episodeID uint, version uint64) bool {
	h.service.syncAlertEpisodeMu.Lock()
	defer h.service.syncAlertEpisodeMu.Unlock()
	if h.service.syncAlertPolicyVersion != version {
		return false
	}
	episode, err := h.service.repo.GetSyncAlertEpisodeByID(ctx, episodeID)
	return err == nil && episode != nil && episode.Status == SyncAlertEpisodeFiring
}

func (h *SyncAlertHub) dispatchEpisode(ctx context.Context, episode *SyncAlertEpisode, policies []*AlertPolicy, eventType NotificationDeliveryEventType, countMatch, reminder bool) error {
	if len(policies) == 0 {
		return nil
	}
	repo := h.service.repo
	channels, err := repo.ListNotificationChannels(ctx)
	if err != nil {
		return err
	}
	channelMap := make(map[uint]*NotificationChannel, len(channels))
	for _, channel := range channels {
		if channel != nil {
			channelMap[channel.ID] = channel
		}
	}
	sourceKey := buildSyncAlertSourceKey(episode.ID)
	clusterEnv := h.service.resolveClusterEnvironment(ctx, episode.ClusterID)
	matchedAt := h.clock()
	var errs []error
	for _, policy := range policies {
		if policy == nil {
			continue
		}
		var extra []string
		if episode.Scope == SyncAlertEpisodeScopeTask && policy.NotifyTaskOwner {
			extra = h.service.resolveUserEmails(ctx, episode.TaskCreatorID)
		}
		message := buildSyncAlertMessageForEnv(episode, policy, eventType, extra, h.clock(), reminder, clusterEnv)
		summary, dispatchErr := h.service.dispatchAlertPolicyChannels(ctx, message, policy, channelMap, eventType, sourceKey, eventType == NotificationDeliveryEventTypeResolved)
		if dispatchErr != nil {
			errs = append(errs, dispatchErr)
		}
		update := &AlertPolicyExecutionStateUpdate{
			DeliveryCountDelta:  summary.DeliveryCountDelta,
			LastDeliveredAt:     summary.LastDeliveredAt,
			LastExecutionStatus: summary.LastExecutionStatus,
			LastExecutionError:  strings.TrimSpace(summary.LastExecutionError),
		}
		if countMatch {
			update.MatchCountDelta = 1
			update.LastMatchedAt = &matchedAt
		}
		if err := repo.ApplyAlertPolicyExecutionState(ctx, policy.ID, update); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (h *SyncAlertHub) clusterRule(ctx context.Context, clusterID uint, ruleKey string) (*resolvedRuleConfig, error) {
	return h.service.ResolveClusterRule(ctx, ruleKey, clusterID)
}

func syncJobPolicyHasRule(policy *AlertPolicy, ruleKey string) bool {
	for _, rule := range syncJobPolicyRules(policy) {
		if rule == ruleKey {
			return true
		}
	}
	return false
}

func syncJobPolicyRules(policy *AlertPolicy) []string {
	if policy == nil {
		return nil
	}
	var rules []string
	for _, condition := range unmarshalAlertPolicyConditions(policy.ConditionsJSON) {
		if condition != nil && syncalert.IsTaskRule(strings.TrimSpace(condition.MetricKey)) {
			rules = append(rules, strings.TrimSpace(condition.MetricKey))
		}
	}
	return rules
}

func singlePolicy(policy *AlertPolicy) []*AlertPolicy {
	if policy == nil {
		return nil
	}
	return []*AlertPolicy{policy}
}

func (s *Service) resolveUserEmails(ctx context.Context, userID uint) []string {
	if s == nil || s.repo == nil || userID == 0 {
		return nil
	}
	users, err := s.repo.ListUsersByIDs(ctx, []uint64{uint64(userID)})
	if err != nil {
		return nil
	}
	var emails []string
	for _, user := range users {
		if user == nil || !user.IsActive {
			continue
		}
		email := strings.TrimSpace(user.Email)
		if _, parseErr := mail.ParseAddress(email); parseErr == nil {
			emails = append(emails, email)
		}
	}
	return emails
}

func syncAlertJobLink(taskID, jobID uint) string {
	if taskID == 0 {
		return ""
	}
	base := config.GetConsoleURL()
	if base == "" {
		return ""
	}
	query := url.Values{}
	query.Set("task", strconv.FormatUint(uint64(taskID), 10))
	if jobID > 0 {
		query.Set("job", strconv.FormatUint(uint64(jobID), 10))
	}
	return base + "/sync?" + query.Encode()
}

func syncAlertTriggerSourceLabel(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "manual":
		return "手动"
	case "schedule":
		return "定时"
	case "dolphin":
		return "Dolphin 调度"
	case "":
		return ""
	default:
		return source
	}
}

func syncAlertSubject(episode *SyncAlertEpisode) string {
	if episode.Scope == SyncAlertEpisodeScopeTask {
		return "任务 " + firstNonEmpty(episode.TaskName, fmt.Sprintf("#%d", episode.TaskID))
	}
	return "集群 " + firstNonEmpty(episode.ClusterName, fmt.Sprintf("#%d", episode.ClusterID))
}

func buildSyncAlertTitle(episode *SyncAlertEpisode, eventType NotificationDeliveryEventType, reminder bool, now time.Time) string {
	return buildSyncAlertTitleForEnv(episode, eventType, reminder, now, "")
}

func buildSyncAlertTitleForEnv(episode *SyncAlertEpisode, eventType NotificationDeliveryEventType, reminder bool, now time.Time, env string) string {
	severity := strings.ToUpper(string(normalizeAlertPolicySeverity(episode.Severity)))
	kind := "告警"
	if eventType == NotificationDeliveryEventTypeResolved {
		kind = "恢复"
	}
	title := fmt.Sprintf("[STX][%s][%s] %s · %s", kind, resolveAlertSeverityLabelZH(severity), syncAlertSubject(episode), syncAlertRuleName(episode.RuleKey))
	if episode.RuleKey == syncalert.RuleCDCDelayHigh {
		title += cdcDelayTitleSuffix(episode, eventType, reminder, now)
	}
	return prependEnvPrefixToTitle(title, env)
}

func buildSyncAlertFields(episode *SyncAlertEpisode, policy *AlertPolicy, eventType NotificationDeliveryEventType, link string, now time.Time) []localAlertMessageField {
	return buildSyncAlertFieldsForEnv(episode, policy, eventType, link, now, "")
}

func buildSyncAlertFieldsForEnv(episode *SyncAlertEpisode, policy *AlertPolicy, eventType NotificationDeliveryEventType, link string, now time.Time, env string) []localAlertMessageField {
	fields := []localAlertMessageField{
		{Label: "状态", Value: resolveLocalAlertDeliveryStateLabel(eventType)},
		{Label: "规则", Value: syncAlertRuleName(episode.RuleKey)},
		{Label: "集群", Value: fmt.Sprintf("%s (%d)", firstNonEmpty(episode.ClusterName, "unknown"), episode.ClusterID)},
	}
	fields = insertEnvFieldAfterCluster(fields, env)
	appendField := func(label, value string, multiline bool) {
		if value = strings.TrimSpace(value); value != "" {
			fields = append(fields, localAlertMessageField{Label: label, Value: value, Multiline: multiline})
		}
	}
	if episode.Scope == SyncAlertEpisodeScopeTask {
		appendField("任务", fmt.Sprintf("%s (#%d)", firstNonEmpty(episode.TaskName, "unknown"), episode.TaskID), false)
	}
	if episode.LastJobID > 0 {
		appendField("作业", fmt.Sprintf("#%d", episode.LastJobID), false)
	}
	appendField("引擎作业 ID", episode.LastEngineJobID, false)

	if episode.RuleKey != syncalert.RuleCDCDelayHigh {
		appendField("触发来源", syncAlertTriggerSourceLabel(episode.LastTriggerSource), false)
	}
	appendField("累计次数", strconv.Itoa(episode.OccurrenceCount), false)
	appendField("首次发生", formatAlertNotificationTime(episode.FirstFiredAt), false)
	appendField("最近发生", formatAlertNotificationTime(episode.LastOccurredAt), false)
	if eventType == NotificationDeliveryEventTypeResolved && episode.ResolvedAt != nil {
		appendField("恢复时间", formatAlertNotificationTime(*episode.ResolvedAt), false)
	}
	if episode.RuleKey == syncalert.RuleCDCDelayHigh {

		for _, field := range cdcDelayFields(episode, eventType, now) {
			appendField(field.Label, field.Value, field.Multiline)
		}
	} else {
		appendField("错误摘要", syncalert.TruncateMessage(episode.LastMessage, syncAlertMessageDisplayLimit), true)
	}
	if policy != nil {
		appendField("策略", fmt.Sprintf("%s (%d)", firstNonEmpty(policy.Name, "unknown"), policy.ID), false)
	}
	appendField("链接", link, false)
	return fields
}

func buildSyncAlertMessage(episode *SyncAlertEpisode, policy *AlertPolicy, eventType NotificationDeliveryEventType, extraRecipients []string, now time.Time, reminder bool) *alertMessage {
	return buildSyncAlertMessageForEnv(episode, policy, eventType, extraRecipients, now, reminder, "")
}

func buildSyncAlertMessageForEnv(episode *SyncAlertEpisode, policy *AlertPolicy, eventType NotificationDeliveryEventType, extraRecipients []string, now time.Time, reminder bool, env string) *alertMessage {
	snapshot := *episode
	normalizedEnv := normalizeClusterEnvironment(env)
	link := syncAlertJobLink(snapshot.TaskID, snapshot.LastJobID)
	title := buildSyncAlertTitleForEnv(&snapshot, eventType, reminder, now, normalizedEnv)
	fields := buildSyncAlertFieldsForEnv(&snapshot, policy, eventType, link, now, normalizedEnv)
	renderHTML := func(note string) string {
		severity := strings.ToUpper(string(normalizeAlertPolicySeverity(snapshot.Severity)))
		return renderAlertMessageHTML(title, severity, resolveLocalAlertMessageVisual(eventType), fields, note)
	}
	return &alertMessage{
		SourceType:      syncEpisodeCategory(snapshot.RuleKey),
		Kind:            alertStoreSyncEpisode,
		ClusterID:       strconv.FormatUint(uint64(snapshot.ClusterID), 10),
		ClusterName:     snapshot.ClusterName,
		AlertName:       strings.TrimSpace(firstNonEmpty(policy.Name, syncAlertRuleName(snapshot.RuleKey))),
		ExtraRecipients: extraRecipients,
		RenderEmailHTML: renderHTML,
		Build: func(channel *NotificationChannel, recipients []string) (interface{}, error) {
			if channel == nil {
				return nil, fmt.Errorf("notification channel not found")
			}
			text := renderAlertMessageText(title, fields)
			switch channel.Type {
			case NotificationChannelTypeWebhook:
				return map[string]interface{}{
					"title":   title,
					"message": text,
					"alert":   buildSyncAlertWebhookPayloadForEnv(&snapshot, policy, eventType, link, reminder, normalizedEnv),
					"sent_at": now.Format(time.RFC3339),
				}, nil
			case NotificationChannelTypeWeCom, NotificationChannelTypeDingTalk:
				return map[string]interface{}{"msgtype": "text", "text": map[string]string{"content": text}}, nil
			case NotificationChannelTypeFeishu:
				return map[string]interface{}{"msg_type": "text", "content": map[string]string{"text": text}}, nil
			case NotificationChannelTypeEmail:
				return &emailNotificationPayload{
					Subject: title,
					Text:    text,
					HTML:    renderHTML(""),
					To:      recipients,
				}, nil
			default:
				return nil, fmt.Errorf("unsupported channel type")
			}
		},
	}
}

func renderAlertMessageText(title string, fields []localAlertMessageField) string {
	parts := []string{title}
	for _, field := range fields {
		if strings.TrimSpace(field.Value) == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s：%s", field.Label, field.Value))
	}
	return strings.Join(parts, "\n")
}

func buildSyncAlertWebhookPayload(episode *SyncAlertEpisode, policy *AlertPolicy, eventType NotificationDeliveryEventType, link string, reminder bool) map[string]interface{} {
	return buildSyncAlertWebhookPayloadForEnv(episode, policy, eventType, link, reminder, "")
}

func buildSyncAlertWebhookPayloadForEnv(episode *SyncAlertEpisode, policy *AlertPolicy, eventType NotificationDeliveryEventType, link string, reminder bool, env string) map[string]interface{} {
	alert := map[string]interface{}{
		"source_type":      syncEpisodeCategory(episode.RuleKey),
		"source_key":       buildSyncAlertSourceKey(episode.ID),
		"status":           strings.ToLower(string(eventType)),
		"scope":            episode.Scope,
		"rule_key":         episode.RuleKey,
		"rule_name":        syncAlertRuleName(episode.RuleKey),
		"severity":         normalizeAlertPolicySeverity(episode.Severity),
		"cluster_id":       strconv.FormatUint(uint64(episode.ClusterID), 10),
		"cluster_name":     episode.ClusterName,
		"occurrence_count": episode.OccurrenceCount,
		"first_fired_at":   episode.FirstFiredAt.UTC().Format(time.RFC3339),
		"last_occurred_at": episode.LastOccurredAt.UTC().Format(time.RFC3339),
		"message":          syncalert.TruncateMessage(episode.LastMessage, syncAlertMessageDisplayLimit),
	}
	if normalizedEnv := normalizeClusterEnvironment(env); normalizedEnv != "" {
		alert["environment"] = normalizedEnv
	}
	if episode.Scope == SyncAlertEpisodeScopeTask {
		alert["task_id"] = episode.TaskID
		alert["task_name"] = episode.TaskName
	}
	if episode.LastJobID > 0 {
		alert["job_id"] = episode.LastJobID
		alert["engine_job_id"] = episode.LastEngineJobID
		if episode.RuleKey != syncalert.RuleCDCDelayHigh {
			alert["trigger_source"] = episode.LastTriggerSource
		}
	}
	if episode.ResolvedAt != nil {
		alert["resolved_at"] = episode.ResolvedAt.UTC().Format(time.RFC3339)
	}
	if link != "" {
		alert["link"] = link
	}
	if policy != nil {
		alert["policy_id"] = policy.ID
		alert["policy_name"] = policy.Name
		alert["policy_type"] = policy.PolicyType
	}
	if episode.ResolveReason != "" {
		alert["resolve_reason"] = episode.ResolveReason
	}
	if reminder {
		alert["reminder"] = true
	}
	if episode.RuleKey == syncalert.RuleCDCDelayHigh {
		appendCDCDelayWebhookFields(alert, episode)
	}
	return alert
}
