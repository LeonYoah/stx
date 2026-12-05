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
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

const (
	cdcDelayEvalInterval = 30 * time.Second

	cdcDelayStaleSample = 2 * time.Minute

	cdcDelayOffsetWindow = 10 * time.Minute

	cdcDelayOffsetAdoptAfter = 5 * time.Minute

	cdcDelayRefreshResendInterval = 5 * time.Minute

	cdcDelaySkewWarnInterval = 10 * time.Minute

	cdcDelayProgressWindow = 60 * time.Second

	cdcDelayLowRoundsToRecover = 2

	cdcDelayCatchUpPercent = 90

	cdcDelayCatchUpCap = 30 * time.Minute

	cdcDelayUnknownRefreshInterval = 5 * time.Minute

	cdcDelayUnknownReminderCutoff = 24 * time.Hour

	cdcDelayEvalLogInterval = 5 * time.Minute

	cdcDelayConfigCacheTTL = 60 * time.Second

	cdcDelayMaxSamplesPerRound = 256
)

type cdcDelayPhase int

const (
	cdcPhaseNone cdcDelayPhase = iota

	cdcPhaseFiring

	cdcPhaseMaybe

	cdcPhaseRearm
)

type cdcDelaySample struct {
	ms int64
	at time.Time
}

type cdcDelayRoundPoint struct {
	at     time.Time
	median int64
	max    int64
}

type cdcDelayJobState struct {
	phase            cdcDelayPhase
	thresholdSeconds int
	durationMinutes  int
	aboveSince       time.Time
	history          []cdcDelayRoundPoint
	catchUpSince     time.Time
	lowStreak        int

	nonHighRounds int

	lastHighAt       time.Time
	lowByReadCount   bool
	unknownSince     time.Time
	unknownRefreshAt time.Time
	pausedSent       bool
	lastDelayMs      int64
	lastSampleAt     time.Time
	readCount        float64
	readCountKnown   bool
	progressAt       time.Time

	lastContentKey string

	lastSentAt     time.Time
	lastSentState  string
	lastSentPaused bool

	lastEvalLogKey string
	lastEvalLogAt  time.Time
}

type cdcDelayRoundInput struct {
	samples         []cdcDelaySample
	channelDegraded bool
	readCount       *float64

	staleOnly bool
}

type cdcDelayAction struct {
	kind    syncalert.SignalKind
	reason  string
	detail  syncalert.CDCDelayDetail
	message string

	key         string
	stateChange bool
}

type cdcDelayOffsetState struct {
	points []cdcDelayOffsetPoint

	staleSince  time.Time
	staleLastAt time.Time
}

type cdcDelayOffsetPoint struct {
	at       time.Time
	offsetMs int64
}

func (o *cdcDelayOffsetState) baseline(now time.Time) (int64, bool) {
	cut := 0
	for cut < len(o.points) && now.Sub(o.points[cut].at) > cdcDelayOffsetWindow {
		cut++
	}
	o.points = o.points[cut:]
	if len(o.points) == 0 {
		return 0, false
	}
	largest := o.points[0].offsetMs
	for _, p := range o.points[1:] {
		if p.offsetMs > largest {
			largest = p.offsetMs
		}
	}
	return largest, true
}

func (o *cdcDelayOffsetState) add(now time.Time, offsetMs int64) {
	if n := len(o.points); n > 0 && now.Sub(o.points[n-1].at) < cdcDelayEvalInterval {
		if offsetMs > o.points[n-1].offsetMs {
			o.points[n-1].offsetMs = offsetMs
		}
		return
	}
	o.points = append(o.points, cdcDelayOffsetPoint{at: now, offsetMs: offsetMs})
}

type cdcDelayConfigEntry struct {
	cfg *syncalert.TaskConfig
	at  time.Time
}

type cdcDelayAlertState struct {
	mu      gosync.Mutex
	samples map[uint][]cdcDelaySample
	jobs    map[uint]*cdcDelayJobState
	configs map[uint]cdcDelayConfigEntry

	configGen map[uint]uint64

	offsets map[uint]*cdcDelayOffsetState

	skewWarnAt map[uint]time.Time

	staleDropped map[uint]int

	evalLogCount int

	evalLogHook func(jobID uint, key string)
}

var cdcDelaySkewWarn = func(jobID uint, skew time.Duration) {
	logger.WarnF(context.Background(), "[Sync] CDC delay samples of job %d carry engine times %s away from STX receive time "+
		"(clock skew between SeaTunnel and STX, or a replayed backlog); B4 keeps judging by receive time / "+
		"READER_MESSAGE_DELAYED 的引擎时间与 STX 收到时间相差 %s（时钟不同步或积压重投），B4 按收到时间继续判断",
		jobID, skew.Round(time.Second), skew.Round(time.Second))
}

func (s *Service) noteCDCDelayBatch(jobID uint, newestSampleMs int64, now time.Time) {
	if s == nil || jobID == 0 || newestSampleMs <= 0 {
		return
	}
	state := &s.cdcAlerts
	state.mu.Lock()
	defer state.mu.Unlock()
	o := state.offsetState(jobID)
	if _, ok := o.baseline(now); !ok {
		o.add(now, now.Sub(time.UnixMilli(newestSampleMs)).Milliseconds())
	}
}

func (state *cdcDelayAlertState) offsetState(jobID uint) *cdcDelayOffsetState {
	if state.offsets == nil {
		state.offsets = map[uint]*cdcDelayOffsetState{}
	}
	o := state.offsets[jobID]
	if o == nil {
		o = &cdcDelayOffsetState{}
		state.offsets[jobID] = o
	}
	return o
}

func (state *cdcDelayAlertState) acceptCDCDelayOffset(jobID uint, offsetMs int64, now time.Time) bool {
	o := state.offsetState(jobID)
	base, ok := o.baseline(now)
	if !ok {
		o.add(now, offsetMs)
		return true
	}
	if base < 0 {
		base = 0
	}
	if offsetMs <= base+cdcDelayStaleSample.Milliseconds() {
		o.add(now, offsetMs)
		return true
	}
	if o.staleSince.IsZero() || now.Sub(o.staleLastAt) > time.Minute {
		o.staleSince = now
	}
	o.staleLastAt = now
	if now.Sub(o.staleSince) >= cdcDelayOffsetAdoptAfter {
		o.add(now, offsetMs)
		return true
	}
	return false
}

func (s *Service) addCDCDelaySample(jobID uint, delayMs, sampleMs int64, now time.Time) bool {
	if s == nil || jobID == 0 {
		return false
	}
	state := &s.cdcAlerts
	state.mu.Lock()
	defer state.mu.Unlock()
	if sampleMs > 0 {
		offset := now.Sub(time.UnixMilli(sampleMs))
		if !state.acceptCDCDelayOffset(jobID, offset.Milliseconds(), now) {
			if state.staleDropped == nil {
				state.staleDropped = map[uint]int{}
			}
			state.staleDropped[jobID]++
			return false
		}
		if offset > cdcDelayStaleSample || offset < -cdcDelayStaleSample {
			if state.skewWarnAt == nil {
				state.skewWarnAt = map[uint]time.Time{}
			}
			if last, ok := state.skewWarnAt[jobID]; !ok || now.Sub(last) >= cdcDelaySkewWarnInterval {
				state.skewWarnAt[jobID] = now
				cdcDelaySkewWarn(jobID, offset)
			}
		}
	}
	if state.samples == nil {
		state.samples = map[uint][]cdcDelaySample{}
	}
	if len(state.samples[jobID]) >= cdcDelayMaxSamplesPerRound {
		return true
	}
	state.samples[jobID] = append(state.samples[jobID], cdcDelaySample{ms: delayMs, at: now})
	return true
}

func (s *Service) invalidateCDCDelayConfig(taskID uint) {
	state := &s.cdcAlerts
	state.mu.Lock()
	defer state.mu.Unlock()
	delete(state.configs, taskID)
	if state.configGen == nil {
		state.configGen = map[uint]uint64{}
	}
	state.configGen[taskID]++
}

func (s *Service) forgetCDCDelayJob(jobID uint) {
	state := &s.cdcAlerts
	state.mu.Lock()
	defer state.mu.Unlock()
	delete(state.jobs, jobID)
	delete(state.samples, jobID)
	delete(state.staleDropped, jobID)
	delete(state.offsets, jobID)
	delete(state.skewWarnAt, jobID)
}

func (s *Service) cdcDelayTaskConfig(ctx context.Context, taskID uint, now time.Time) (*syncalert.TaskConfig, error) {
	state := &s.cdcAlerts
	state.mu.Lock()
	if entry, ok := state.configs[taskID]; ok && now.Sub(entry.at) < cdcDelayConfigCacheTTL {
		state.mu.Unlock()
		return entry.cfg, nil
	}
	gen := state.configGen[taskID]
	state.mu.Unlock()
	cfg, err := s.alertStore.GetTaskAlertConfig(ctx, taskID)
	if err != nil {
		return nil, err
	}
	state.mu.Lock()
	if state.configs == nil {
		state.configs = map[uint]cdcDelayConfigEntry{}
	}

	if state.configGen[taskID] == gen {
		state.configs[taskID] = cdcDelayConfigEntry{cfg: cfg, at: now}
	}
	state.mu.Unlock()
	return cfg, nil
}

type cdcDelayChannel struct {
	unavailable bool
	degraded    bool
}

func (s *Service) evaluateCDCDelayAlerts(ctx context.Context) {
	if s == nil || s.repo == nil || s.alertReporter == nil || s.alertStore == nil {
		return
	}
	now := s.events.clock()
	jobs, err := s.listActiveJobInstances(ctx, 1000)
	if err != nil {
		logger.WarnF(ctx, "[Sync] list running jobs for CDC delay alerts failed: %v", err)
		return
	}
	running := map[uint]bool{}
	clusterCache := map[uint]uint{}
	channels := map[uint]cdcDelayChannel{}
	for _, job := range jobs {
		if job == nil || job.Status != JobStatusRunning || job.RunType == RunTypePreview || job.TaskID == 0 || jobIsBatch(job) {
			continue
		}
		running[job.ID] = true
		cfg, err := s.cdcDelayTaskConfig(ctx, job.TaskID, now)
		if err != nil {

			logger.WarnF(ctx, "[Sync] load task alert config for CDC delay failed: task=%d err=%v", job.TaskID, err)
			continue
		}
		clusterID := clusterIDForJob(ctx, s, job, clusterCache)
		channel, ok := channels[clusterID]
		if !ok {
			channel = s.cdcDelayChannelVerdict(ctx, clusterID)
			channels[clusterID] = channel
		}
		for _, action := range s.stepCDCDelayJob(job, cfg, channel, now) {
			accepted := s.emitCDCDelayAction(ctx, job, action)
			s.markCDCDelaySent(job.ID, action, accepted, now)
		}
	}

	state := &s.cdcAlerts
	state.mu.Lock()
	for jobID := range state.jobs {
		if !running[jobID] {
			delete(state.jobs, jobID)
		}
	}
	for jobID := range state.samples {
		if !running[jobID] {
			delete(state.samples, jobID)
		}
	}
	for jobID := range state.staleDropped {
		if !running[jobID] {
			delete(state.staleDropped, jobID)
		}
	}
	for jobID := range state.offsets {
		if !running[jobID] {
			delete(state.offsets, jobID)
			delete(state.skewWarnAt, jobID)
		}
	}
	state.mu.Unlock()
}

func (s *Service) cdcDelayChannelVerdict(ctx context.Context, clusterID uint) cdcDelayChannel {
	if clusterID == 0 {
		return cdcDelayChannel{unavailable: true}
	}
	channel, err := s.repo.GetEngineEventChannel(ctx, clusterID)
	if err != nil && err != ErrEventChannelNotFound {

		return cdcDelayChannel{degraded: true}
	}
	if err == ErrEventChannelNotFound {
		channel = nil
	}
	switch eventChannelState(channel) {
	case EventChannelStateDisabled, EventChannelStatePendingRestart:
		return cdcDelayChannel{unavailable: true}
	case EventChannelStateDegraded:
		return cdcDelayChannel{degraded: true}
	}
	if version := s.clusterVersion(ctx, clusterID); version != "" && !seatunnel.SupportsCDCDelayEvents(version) {
		return cdcDelayChannel{unavailable: true}
	}
	return cdcDelayChannel{}
}

func (s *Service) stepCDCDelayJob(job *JobInstance, cfg *syncalert.TaskConfig, channel cdcDelayChannel, now time.Time) []cdcDelayAction {
	state := &s.cdcAlerts
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.jobs == nil {
		state.jobs = map[uint]*cdcDelayJobState{}
	}
	samples := state.samples[job.ID]
	delete(state.samples, job.ID)
	staleDropped := state.staleDropped[job.ID]
	delete(state.staleDropped, job.ID)
	current, exists := state.jobs[job.ID]

	enabled := cfg != nil && cfg.Configured && cfg.Enabled && cfg.HasRule(syncalert.RuleCDCDelayHigh)
	if !enabled {

		delete(state.jobs, job.ID)
		if exists && current.phase != cdcPhaseNone {
			return []cdcDelayAction{{kind: syncalert.KindResolve, reason: syncalert.ResolveReasonRuleRemoved}}
		}
		return nil
	}
	if channel.unavailable {

		if !exists || current.phase != cdcPhaseNone {
			state.jobs[job.ID] = &cdcDelayJobState{phase: cdcPhaseNone, thresholdSeconds: cfg.CDCDelayThresholdSeconds, durationMinutes: cfg.CDCDelayDurationMinutes}
			return []cdcDelayAction{{kind: syncalert.KindResolve, reason: syncalert.ResolveReasonChannelOff}}
		}
		return nil
	}
	if !exists {
		current = &cdcDelayJobState{phase: cdcPhaseMaybe}
		state.jobs[job.ID] = current
	}
	input := cdcDelayRoundInput{samples: samples, channelDegraded: channel.degraded, staleOnly: len(samples) == 0 && staleDropped > 0}
	if metrics, ok := job.ResultPreview["metrics"].(map[string]interface{}); ok {
		input.readCount = metricNumber(metrics, "SourceReceivedCount")
	}
	threshold := cfg.CDCDelayThresholdSeconds
	if threshold <= 0 {
		threshold = syncalert.DefaultCDCDelayThresholdSeconds
	}
	duration := cfg.CDCDelayDurationMinutes
	if duration <= 0 {
		duration = syncalert.DefaultCDCDelayDurationMinutes
	}
	actions := current.step(now, threshold, duration, input)
	s.logCDCDelayEval(job, current, input, actions, now)
	out := make([]cdcDelayAction, 0, len(actions))
	for _, action := range actions {
		action.message = cdcDelayMessage(action, job)
		action.key = cdcDelayContentKey(action)
		if action.kind == syncalert.KindRefresh {

			if action.key == current.lastContentKey && now.Sub(current.lastSentAt) < cdcDelayRefreshResendInterval {
				continue
			}
			action.stateChange = cdcDelayRefreshIsStateChange(action.detail, current)
		}
		out = append(out, action)
	}
	return out
}

func cdcDelayRefreshIsStateChange(detail syncalert.CDCDelayDetail, current *cdcDelayJobState) bool {
	if detail.State == syncalert.CDCDelayStateUnknown && current.lastSentState != syncalert.CDCDelayStateUnknown {
		return true
	}
	return detail.RemindersPaused && !current.lastSentPaused
}

func (s *Service) markCDCDelaySent(jobID uint, action cdcDelayAction, accepted bool, now time.Time) {
	state := &s.cdcAlerts
	state.mu.Lock()
	defer state.mu.Unlock()
	current := state.jobs[jobID]
	if current == nil {
		return
	}
	switch action.kind {
	case syncalert.KindResolve:
		current.lastContentKey = ""
		current.lastSentAt = time.Time{}
		current.lastSentState = ""
		current.lastSentPaused = false
	case syncalert.KindFire, syncalert.KindRefresh:
		if !accepted {

			if action.detail.State == syncalert.CDCDelayStateUnknown {
				current.unknownRefreshAt = time.Time{}
				if action.detail.RemindersPaused {
					current.pausedSent = false
				}
			}
			return
		}
		current.lastContentKey = action.key
		current.lastSentAt = now
		current.lastSentState = action.detail.State
		current.lastSentPaused = action.detail.RemindersPaused
	}
}

func cdcDelayContentKey(action cdcDelayAction) string {
	d := action.detail
	return fmt.Sprintf("%s|%s|%d|%d|%t|%t|%s", d.State, d.RecoveryBasis, d.ThresholdSeconds, d.DurationMinutes, d.RemindersPaused, d.DelayInferred, action.message)
}

func (s *Service) emitCDCDelayAction(ctx context.Context, job *JobInstance, action cdcDelayAction) bool {
	signal, ok := s.alertSignalForJob(ctx, action.kind, syncalert.RuleCDCDelayHigh, job, nil, action.message)
	if !ok {
		return true
	}
	signal.StateChange = action.stateChange
	if action.kind == syncalert.KindResolve {
		signal.ResolveScope = syncalert.ResolveCDCDelay
		signal.ResolveReason = action.reason
	}
	if action.detail.State != "" {
		detail := action.detail
		signal.CDCDelay = &detail
	}
	return s.reportAlert(signal)
}

func (s *Service) logCDCDelayEval(job *JobInstance, st *cdcDelayJobState, in cdcDelayRoundInput, actions []cdcDelayAction, now time.Time) {
	if s == nil || job == nil || st == nil {
		return
	}
	result := "none"
	bridged := false
	switch {
	case len(in.samples) > 0:
		result = "high_or_low"
	case in.channelDegraded || in.staleOnly:
		result = "unknown"
	default:
		result = "low_or_unknown"
	}
	if len(actions) > 0 {
		d := actions[0].detail
		if d.State != "" {
			result = d.State
		} else if actions[0].kind == syncalert.KindResolve {
			result = "resolve:" + actions[0].reason
		} else {
			result = string(actions[0].kind)
		}
	}

	if !st.lastHighAt.IsZero() && now.Sub(st.lastHighAt) < time.Second && st.nonHighRounds == 0 && len(in.samples) > 0 {
		bridged = st.phase == cdcPhaseFiring || st.phase == cdcPhaseMaybe || st.phase == cdcPhaseRearm
	}
	rearm := st.phase == cdcPhaseRearm
	key := fmt.Sprintf("%s|phase=%d|samples=%d|bridged=%t|rearm=%t|th=%d|dur=%d",
		result, st.phase, len(in.samples), bridged, rearm, st.thresholdSeconds, st.durationMinutes)
	if key == st.lastEvalLogKey && !st.lastEvalLogAt.IsZero() && now.Sub(st.lastEvalLogAt) < cdcDelayEvalLogInterval {
		return
	}
	st.lastEvalLogKey = key
	st.lastEvalLogAt = now
	state := &s.cdcAlerts
	state.evalLogCount++
	if hook := state.evalLogHook; hook != nil {
		hook(job.ID, key)
	}
	logger.DebugF(context.Background(),
		"[Sync] CDC delay eval job=%d task=%d result=%s samples=%d bridged=%v rearm=%v threshold=%ds duration=%dm delay_ms=%d phase=%d actions=%d",
		job.ID, job.TaskID, result, len(in.samples), bridged, rearm, st.thresholdSeconds, st.durationMinutes, st.lastDelayMs, st.phase, len(actions))
}

func (s *Service) reportCDCDelayJobEnded(ctx context.Context, instance *JobInstance) {
	if instance == nil || jobIsBatch(instance) {
		return
	}
	s.forgetCDCDelayJob(instance.ID)
	if signal, ok := s.alertSignalForJob(ctx, syncalert.KindResolve, syncalert.RuleCDCDelayHigh, instance, nil, ""); ok {
		signal.ResolveScope = syncalert.ResolveCDCDelay
		signal.ResolveReason = syncalert.ResolveReasonJobEnded
		s.reportAlert(signal)
	}
}

func (st *cdcDelayJobState) step(now time.Time, thresholdSeconds, durationMinutes int, in cdcDelayRoundInput) []cdcDelayAction {

	if st.thresholdSeconds != 0 && (st.thresholdSeconds != thresholdSeconds || st.durationMinutes != durationMinutes) {
		st.resetTiming()
		st.lowStreak = 0
		st.lowByReadCount = false
		st.unknownSince = time.Time{}
		st.unknownRefreshAt = time.Time{}
		st.pausedSent = false
		if st.phase == cdcPhaseFiring || st.phase == cdcPhaseMaybe {
			st.phase = cdcPhaseRearm
		}
	}
	st.thresholdSeconds = thresholdSeconds
	st.durationMinutes = durationMinutes

	if in.readCount != nil {
		if st.readCountKnown && *in.readCount > st.readCount {
			st.progressAt = now
		}
		st.readCount = *in.readCount
		st.readCountKnown = true
	}

	thresholdMs := int64(thresholdSeconds) * 1000
	duration := time.Duration(durationMinutes) * time.Minute
	switch {
	case len(in.samples) > 0:
		values := make([]int64, 0, len(in.samples))
		var maxMs int64
		for _, sample := range in.samples {
			values = append(values, sample.ms)
			if sample.ms > maxMs {
				maxMs = sample.ms
			}
		}
		last := in.samples[len(in.samples)-1]

		st.lastDelayMs = maxMs
		st.lastSampleAt = last.at
		median := medianInt64(values)

		if maxMs >= thresholdMs {
			firstAbove := now
			for _, sample := range in.samples {
				if sample.ms >= thresholdMs {
					firstAbove = sample.at
					break
				}
			}
			return st.onHigh(now, duration, thresholdMs, firstAbove, cdcDelayRoundPoint{at: now, median: median, max: maxMs})
		}
		return st.onLow(syncalert.CDCDelayRecoveryBySamples)
	case in.staleOnly:
		return st.onUnknown(now, syncalert.CDCDelayUnknownStaleSamples)
	case in.channelDegraded:
		return st.onUnknown(now, syncalert.CDCDelayUnknownChannelDegraded)
	case !st.progressAt.IsZero() && now.Sub(st.progressAt) <= cdcDelayProgressWindow:
		return st.onLow(syncalert.CDCDelayRecoveryByReadCount)
	default:
		return st.onUnknown(now, syncalert.CDCDelayUnknownNoProgress)
	}
}

func (st *cdcDelayJobState) resetTiming() {
	st.aboveSince = time.Time{}
	st.history = nil
	st.catchUpSince = time.Time{}
}

func (st *cdcDelayJobState) onHigh(now time.Time, duration time.Duration, thresholdMs int64, firstAbove time.Time, point cdcDelayRoundPoint) []cdcDelayAction {

	if st.phase != cdcPhaseFiring && st.nonHighRounds >= cdcDelayLowRoundsToRecover {
		bridged := !st.lastHighAt.IsZero() && point.max >= thresholdMs+now.Sub(st.lastHighAt).Milliseconds()
		if !bridged {
			st.resetTiming()
		}
	}
	st.lastHighAt = now
	st.nonHighRounds = 0
	st.lowStreak = 0
	st.lowByReadCount = false
	st.unknownSince = time.Time{}
	st.unknownRefreshAt = time.Time{}
	st.pausedSent = false
	if st.aboveSince.IsZero() {
		st.aboveSince = firstAbove
	}
	st.history = append(st.history, point)

	cut := 0
	for cut < len(st.history)-1 && now.Sub(st.history[cut].at) > duration {
		cut++
	}
	st.history = st.history[cut:]

	refresh := []cdcDelayAction{{kind: syncalert.KindRefresh, detail: st.highDetail()}}
	if st.phase == cdcPhaseFiring {
		return refresh
	}
	if now.Sub(st.aboveSince) < duration {
		if st.phase == cdcPhaseMaybe || st.phase == cdcPhaseRearm {

			return refresh
		}
		return nil
	}
	if st.catchingUp() {
		if st.catchUpSince.IsZero() {
			st.catchUpSince = now
		}
		if now.Sub(st.catchUpSince) < cdcDelayCatchUpCap {
			if st.phase == cdcPhaseMaybe || st.phase == cdcPhaseRearm {
				return refresh
			}
			return nil
		}
	}
	st.phase = cdcPhaseFiring
	st.catchUpSince = time.Time{}
	return []cdcDelayAction{{kind: syncalert.KindFire, detail: st.highDetail()}}
}

func (st *cdcDelayJobState) catchingUp() bool {
	if len(st.history) < 2 {
		return false
	}
	baseline := st.history[0]
	latest := st.history[len(st.history)-1]
	return baseline.median > 0 && latest.median*100 <= baseline.median*cdcDelayCatchUpPercent &&
		latest.max*100 <= baseline.max*cdcDelayCatchUpPercent
}

func (st *cdcDelayJobState) onLow(basis string) []cdcDelayAction {
	st.unknownSince = time.Time{}
	st.unknownRefreshAt = time.Time{}
	st.pausedSent = false
	st.nonHighRounds++
	st.lowStreak++
	byReadCount := basis == syncalert.CDCDelayRecoveryByReadCount
	if byReadCount {
		st.lowByReadCount = true
	}
	if st.lowStreak < cdcDelayLowRoundsToRecover {
		if st.phase == cdcPhaseNone {
			return nil
		}

		detail := st.baseDetail(syncalert.CDCDelayStateRecovering)
		if byReadCount {
			detail.RecoveryBasis = syncalert.CDCDelayRecoveryByReadCount
			markCDCDelayInferred(&detail)
		}
		return []cdcDelayAction{{kind: syncalert.KindRefresh, detail: detail}}
	}
	st.resetTiming()
	recoveryBasis := syncalert.CDCDelayRecoveryBySamples
	if st.lowByReadCount {
		recoveryBasis = syncalert.CDCDelayRecoveryByReadCount
	}
	phase := st.phase
	st.phase = cdcPhaseNone
	switch phase {
	case cdcPhaseFiring, cdcPhaseMaybe:
		detail := st.baseDetail(syncalert.CDCDelayStateRecovered)
		detail.RecoveryBasis = recoveryBasis
		if recoveryBasis == syncalert.CDCDelayRecoveryByReadCount {

			markCDCDelayInferred(&detail)
		}
		return []cdcDelayAction{{kind: syncalert.KindResolve, reason: syncalert.ResolveReasonRecovered, detail: detail}}
	case cdcPhaseRearm:
		return []cdcDelayAction{{kind: syncalert.KindResolve, reason: syncalert.ResolveReasonRuleChanged}}
	default:
		return nil
	}
}

func (st *cdcDelayJobState) onUnknown(now time.Time, reason string) []cdcDelayAction {
	st.nonHighRounds++
	st.lowStreak = 0
	st.lowByReadCount = false
	if st.unknownSince.IsZero() {
		st.unknownSince = now
	}
	if st.phase == cdcPhaseNone {
		return nil
	}
	paused := now.Sub(st.unknownSince) >= cdcDelayUnknownReminderCutoff
	due := st.unknownRefreshAt.IsZero() || now.Sub(st.unknownRefreshAt) >= cdcDelayUnknownRefreshInterval || (paused && !st.pausedSent)
	if !due {
		return nil
	}
	st.unknownRefreshAt = now
	if paused {
		st.pausedSent = true
	}
	detail := st.baseDetail(syncalert.CDCDelayStateUnknown)
	detail.UnknownReason = reason
	detail.UnknownSince = st.unknownSince
	detail.RemindersPaused = paused

	detail.LastDelayMs = st.lastDelayMs
	detail.CurrentDelayMs = 0
	return []cdcDelayAction{{kind: syncalert.KindRefresh, detail: detail}}
}

func markCDCDelayInferred(detail *syncalert.CDCDelayDetail) {
	if detail.LastDelayMs <= 0 && detail.CurrentDelayMs > 0 {
		detail.LastDelayMs = detail.CurrentDelayMs
	}
	detail.CurrentDelayMs = 0
	detail.DelayInferred = true
}

func (st *cdcDelayJobState) baseDetail(state string) syncalert.CDCDelayDetail {
	return syncalert.CDCDelayDetail{
		State:            state,
		CurrentDelayMs:   st.lastDelayMs,
		ThresholdSeconds: st.thresholdSeconds,
		DurationMinutes:  st.durationMinutes,
		AboveSince:       st.aboveSince,
		LastSampleAt:     st.lastSampleAt,
	}
}

func (st *cdcDelayJobState) highDetail() syncalert.CDCDelayDetail {
	detail := st.baseDetail(syncalert.CDCDelayStateHigh)
	for _, point := range st.history {
		if point.max > detail.WindowMaxDelayMs {
			detail.WindowMaxDelayMs = point.max
		}
	}
	return detail
}

func medianInt64(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

func cdcDelayMessage(action cdcDelayAction, job *JobInstance) string {
	detail := action.detail
	switch {
	case action.kind == syncalert.KindResolve && action.reason == syncalert.ResolveReasonRuleChanged:
		return "告警参数已修改，按新参数重新计时后读取延迟未超标，自动关闭（不是恢复通知）"
	case action.kind == syncalert.KindResolve && action.reason == syncalert.ResolveReasonRuleRemoved:
		return "任务告警配置已去掉 CDC 延迟规则或已停用，自动关闭"
	case action.kind == syncalert.KindResolve && action.reason == syncalert.ResolveReasonChannelOff:
		return "集群事件通道已关闭、待重启或不支持，无法继续判断 CDC 延迟，自动关闭"
	case detail.State == syncalert.CDCDelayStateRecovered:
		if detail.RecoveryBasis == syncalert.CDCDelayRecoveryByReadCount {
			return "根据读取条数推断已恢复：最近没有延迟事件，读取条数在增长，读取延迟应已低于 1 秒"
		}
		return fmt.Sprintf("读取延迟已连续两轮低于阈值 %s（最近一次 %s）", syncalert.FormatDelayZH(int64(detail.ThresholdSeconds)*1000), syncalert.FormatDelayZH(detail.CurrentDelayMs))
	case detail.State == syncalert.CDCDelayStateRecovering:
		if detail.DelayInferred {
			return fmt.Sprintf("最近没有延迟事件，读取条数在增长，读取延迟应已低于 1 秒（根据读取条数推断），阈值 %s；再确认一轮后自动关闭",
				syncalert.FormatDelayZH(int64(detail.ThresholdSeconds)*1000))
		}
		return fmt.Sprintf("读取延迟已回落到 %s，低于阈值 %s；再确认一轮后自动关闭", syncalert.FormatDelayZH(detail.CurrentDelayMs),
			syncalert.FormatDelayZH(int64(detail.ThresholdSeconds)*1000))
	case detail.State == syncalert.CDCDelayStateUnknown:
		var b strings.Builder
		switch detail.UnknownReason {
		case syncalert.CDCDelayUnknownChannelDegraded:
			b.WriteString("事件通道降级，最近没有收到延迟数据，无法确认读取延迟是否恢复")
		case syncalert.CDCDelayUnknownStaleSamples:
			b.WriteString("最近收到的延迟数据引擎时间比 STX 收到时间早 2 分钟以上（引擎时钟回拨或积压重投），暂不计入，无法确认读取延迟是否恢复")
		default:
			b.WriteString("最近 1 分钟没有收到延迟数据，读取条数也没有增长，无法确认读取延迟是否恢复")
		}
		b.WriteString(fmt.Sprintf("（自 %s 起）", formatCDCDelayTime(detail.UnknownSince)))
		if !detail.LastSampleAt.IsZero() {
			lastMs := detail.LastDelayMs
			if lastMs <= 0 {
				lastMs = detail.CurrentDelayMs
			}
			b.WriteString(fmt.Sprintf("；最后一次读取延迟 %s（%s）", syncalert.FormatDelayZH(lastMs), formatCDCDelayTime(detail.LastSampleAt)))
		}
		if detail.UnknownReason == syncalert.CDCDelayUnknownStaleSamples {
			b.WriteString("。请检查 SeaTunnel 节点与 STX 的时钟是否同步。")
		} else {
			b.WriteString("。可能原因：源库暂时没有写入；作业读取卡住；事件通道中断。")
		}
		if link := cdcDelayJobLink(job); link != "" {
			b.WriteString("作业：" + link)
		}
		if detail.RemindersPaused {
			b.WriteString("。无法确认已超过 24 小时，已停止提醒，告警保留，请人工确认后关闭。")
		}
		return b.String()
	case detail.State == syncalert.CDCDelayStateHigh:
		elapsed := 0
		if !detail.AboveSince.IsZero() {
			elapsed = int(detail.LastSampleAt.Sub(detail.AboveSince) / time.Minute)
			if elapsed < 0 {
				elapsed = 0
			}
		}
		return fmt.Sprintf("CDC 读取延迟 %s（近 %d 分钟最大 %s），阈值 %s，已持续 %d 分钟",
			syncalert.FormatDelayZH(detail.CurrentDelayMs), detail.DurationMinutes, syncalert.FormatDelayZH(detail.WindowMaxDelayMs),
			syncalert.FormatDelayZH(int64(detail.ThresholdSeconds)*1000), elapsed)
	default:
		return ""
	}
}

func formatCDCDelayTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s (%s)", value.In(timex.DisplayLocation()).Format("2006-01-02 15:04:05 -07:00"), timex.DisplayTimezone())
}

func cdcDelayJobLink(job *JobInstance) string {
	if job == nil || job.TaskID == 0 {
		return ""
	}
	base := config.GetConsoleURL()
	if base == "" {
		return ""
	}
	query := url.Values{}
	query.Set("task", strconv.FormatUint(uint64(job.TaskID), 10))
	query.Set("job", strconv.FormatUint(uint64(job.ID), 10))
	return base + "/sync?" + query.Encode()
}
