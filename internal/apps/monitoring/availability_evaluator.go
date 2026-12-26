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
	"encoding/json"
	"errors"
	"log"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

const (
	clusterRuleKeyAgentOffline       = "agent_offline"
	clusterRuleKeyMasterUnavailable  = "master_unavailable"
	clusterRuleKeyWorkerInsufficient = "worker_insufficient"
)

const (
	availabilityReasonProcessStopped      = "process_stopped"
	availabilityReasonProcessMissing      = "process_missing"
	availabilityReasonNodeError           = "node_error"
	availabilityReasonHostVisibilityLost  = "host_visibility_lost"
	availabilityReasonMetricsEndpointDown = "metrics_endpoint_down"
	availabilityReasonNodeStateDown       = "node_state_down"
	availabilityReasonEngineNotReady      = "engine_not_ready"
	availabilityReasonPodNotReady         = "pod_not_ready"
	availabilityReasonPodFailed           = "pod_failed"
	availabilityReasonPodWaiting          = "pod_waiting"
)

const (
	availabilityReasonHostOffline             = "host_offline"
	availabilityReasonK8sAPIServerUnreachable = "k8s_apiserver_unreachable"
	availabilityReasonNoHealthyMaster         = "no_healthy_master"
	availabilityReasonWorkerBelowBaseline     = "worker_below_baseline"
	availabilityEvaluationMode                = "availability"
	availabilityDetailKeyFiringEventID        = "firing_event_id"
	availabilityDetailKeyLegacyOfflineEventID = "offline_event_id"
	availabilityK8sClusterEvaluationTimeout   = 10 * time.Second
	availabilityK8sConcurrentEvaluations      = 4
	embeddedTSDBAlertFingerprint              = "stx_embedded_tsdb_unavailable"
	embeddedTSDBAlertRuleKey                  = "stx_embedded_tsdb_unavailable"
	embeddedTSDBAlertName                     = "STX Embedded TSDB Unavailable"
	embeddedTSDBAlertClusterID                = "platform"
	embeddedTSDBAlertClusterName              = "STX Platform"
)

var availabilityRuleEventTypes = map[string][2]monitor.ProcessEventType{
	AlertRuleKeyNodeOffline:          {monitor.EventTypeNodeOffline, monitor.EventTypeNodeRecovered},
	clusterRuleKeyAgentOffline:       {monitor.EventTypeAgentOffline, monitor.EventTypeAgentRecovered},
	clusterRuleKeyMasterUnavailable:  {monitor.EventTypeMasterUnavailable, monitor.EventTypeMasterRecovered},
	clusterRuleKeyWorkerInsufficient: {monitor.EventTypeWorkerInsufficient, monitor.EventTypeWorkerRecovered},
}

var availabilityRecoveredFiringTypes = map[monitor.ProcessEventType]monitor.ProcessEventType{
	monitor.EventTypeNodeRecovered:   monitor.EventTypeNodeOffline,
	monitor.EventTypeAgentRecovered:  monitor.EventTypeAgentOffline,
	monitor.EventTypeMasterRecovered: monitor.EventTypeMasterUnavailable,
	monitor.EventTypeWorkerRecovered: monitor.EventTypeWorkerInsufficient,
}

var availabilityFiringRecoveredTypes = map[monitor.ProcessEventType]monitor.ProcessEventType{
	monitor.EventTypeNodeOffline:        monitor.EventTypeNodeRecovered,
	monitor.EventTypeAgentOffline:       monitor.EventTypeAgentRecovered,
	monitor.EventTypeMasterUnavailable:  monitor.EventTypeMasterRecovered,
	monitor.EventTypeWorkerInsufficient: monitor.EventTypeWorkerRecovered,
}

type availabilityPendingKey struct {
	RuleKey     string
	ClusterID   uint
	NodeID      uint
	HostID      uint
	ProcessName string
}

type availabilityLatestEventIndex struct {
	items []monitor.ProcessEvent
}

func availabilityEventTypePairs() []monitor.ProcessEventType {
	seen := map[monitor.ProcessEventType]struct{}{}
	out := make([]monitor.ProcessEventType, 0, len(availabilityRuleEventTypes)*2)
	for _, pair := range availabilityRuleEventTypes {
		for _, eventType := range pair {
			if _, ok := seen[eventType]; ok {
				continue
			}
			seen[eventType] = struct{}{}
			out = append(out, eventType)
		}
	}
	return out
}

func (s *Service) loadAvailabilityLatestEvents(ctx context.Context, clusterID uint) (*availabilityLatestEventIndex, error) {
	if s == nil || s.monitorService == nil {
		return &availabilityLatestEventIndex{}, nil
	}
	items, err := s.monitorService.ListLatestEventsByTypes(ctx, clusterID, availabilityEventTypePairs())
	if err != nil {
		return nil, err
	}
	return &availabilityLatestEventIndex{items: items}, nil
}

func (idx *availabilityLatestEventIndex) latest(subject availabilityPendingKey, types [2]monitor.ProcessEventType) *monitor.ProcessEvent {
	if idx == nil {
		return nil
	}
	processName := strings.TrimSpace(subject.ProcessName)
	var latest *monitor.ProcessEvent
	for i := range idx.items {
		event := &idx.items[i]
		if event.ClusterID != subject.ClusterID || event.NodeID != subject.NodeID || event.HostID != subject.HostID {
			continue
		}
		if event.EventType != types[0] && event.EventType != types[1] {
			continue
		}
		if processName != "" && strings.TrimSpace(event.ProcessName) != processName {
			continue
		}
		if latest == nil || event.CreatedAt.After(latest.CreatedAt) || (event.CreatedAt.Equal(latest.CreatedAt) && event.ID > latest.ID) {
			latest = event
		}
	}
	return latest
}

type availabilityEvaluator struct {
	mu      sync.Mutex
	pending map[availabilityPendingKey]time.Time
}

func newAvailabilityEvaluator() *availabilityEvaluator {
	return &availabilityEvaluator{pending: map[availabilityPendingKey]time.Time{}}
}

func (e *availabilityEvaluator) mark(key availabilityPendingKey, forSeconds int, now time.Time) (time.Time, bool) {
	if e == nil {
		return now.UTC(), true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	start, ok := e.pending[key]
	if !ok || start.IsZero() {
		start = now.UTC()
		e.pending[key] = start
	}
	if forSeconds <= 0 {
		return start, true
	}
	return start, !now.UTC().Before(start.Add(time.Duration(forSeconds) * time.Second))
}

func (e *availabilityEvaluator) clear(key availabilityPendingKey) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.pending, key)
}

func (e *availabilityEvaluator) prune(evaluatedClusters map[uint]struct{}, seen map[availabilityPendingKey]struct{}) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for key := range e.pending {
		if _, ok := evaluatedClusters[key.ClusterID]; !ok {
			continue
		}
		if _, ok := seen[key]; !ok {
			delete(e.pending, key)
		}
	}
}

func (s *Service) ensureAvailabilityEvaluator() *availabilityEvaluator {
	if s.availabilityEvaluator == nil {
		s.availabilityEvaluator = newAvailabilityEvaluator()
	}
	return s.availabilityEvaluator
}

type availabilityMetricSignals struct {
	endpointDown     map[string]struct{}
	endpointUp       map[string]struct{}
	nodeStateDown    map[string]struct{}
	nodeStatePresent map[string]struct{}
	jvmMetricsSeen   map[string]struct{}
}

func availabilitySignalKey(clusterID uint, instance string) string {
	return strconv.FormatUint(uint64(clusterID), 10) + "|" + strings.TrimSpace(instance)
}

func (s *Service) collectAvailabilityMetricSignals(ctx context.Context, now time.Time) *availabilityMetricSignals {
	signals := &availabilityMetricSignals{
		endpointDown:     map[string]struct{}{},
		endpointUp:       map[string]struct{}{},
		nodeStateDown:    map[string]struct{}{},
		nodeStatePresent: map[string]struct{}{},
		jvmMetricsSeen:   map[string]struct{}{},
	}
	if promquery.UnavailableReason() != "" {
		return signals
	}
	signalKey := func(sample *promquery.Sample) (string, bool) {
		clusterID, err := strconv.ParseUint(strings.TrimSpace(sample.Metric["cluster_id"]), 10, 32)
		if err != nil || clusterID == 0 {
			return "", false
		}
		instance := strings.TrimSpace(sample.Metric["instance"])
		if instance == "" {
			return "", false
		}
		return availabilitySignalKey(uint(clusterID), instance), true
	}
	collect := func(expr string, dst map[string]struct{}) {
		samples, err := promquery.Instant(ctx, expr, now)
		if err != nil {
			log.Printf("[Monitoring] availability instant query failed (%s): %v", expr, err)
			return
		}
		for i := range samples {
			sample := samples[i]
			if sample.Value != 0 {
				continue
			}
			if key, ok := signalKey(&sample); ok {
				dst[key] = struct{}{}
			}
		}
	}
	collect(`up{job="seatunnel_engine_http"}`, signals.endpointDown)
	collect(`node_state{job="seatunnel_engine_http"}`, signals.nodeStateDown)
	collectPresence := func(expr string, dst map[string]struct{}) {
		samples, err := promquery.Instant(ctx, expr, now)
		if err != nil {
			log.Printf("[Monitoring] availability instant query failed (%s): %v", expr, err)
			return
		}
		for i := range samples {
			if key, ok := signalKey(&samples[i]); ok {
				dst[key] = struct{}{}
			}
		}
	}
	collectPresence(`up{job="seatunnel_engine_http"} == 1`, signals.endpointUp)
	collectPresence(`node_state{job="seatunnel_engine_http"}`, signals.nodeStatePresent)
	collectPresence(`jvm_threads_current{job="seatunnel_engine_http"}`, signals.jvmMetricsSeen)
	return signals
}

func appendMetricAvailabilityReasons(reasons []string, signals *availabilityMetricSignals, clusterID uint, instance string) []string {
	if signals == nil || strings.TrimSpace(instance) == "" {
		return reasons
	}
	key := availabilitySignalKey(clusterID, instance)
	if _, down := signals.endpointDown[key]; down {
		reasons = append(reasons, availabilityReasonMetricsEndpointDown)
	}
	if _, down := signals.nodeStateDown[key]; down {
		reasons = append(reasons, availabilityReasonNodeStateDown)
	}
	if _, up := signals.endpointUp[key]; up {
		if _, hasJVM := signals.jvmMetricsSeen[key]; hasJVM {
			if _, hasState := signals.nodeStatePresent[key]; !hasState {
				reasons = append(reasons, availabilityReasonEngineNotReady)
			}
		}
	}
	return reasons
}

func hasAnyAvailabilitySignal(signals *availabilityMetricSignals, clusterID uint, instance string) bool {
	if signals == nil || strings.TrimSpace(instance) == "" {
		return false
	}
	key := availabilitySignalKey(clusterID, instance)
	if _, ok := signals.endpointDown[key]; ok {
		return true
	}
	if _, ok := signals.endpointUp[key]; ok {
		return true
	}
	if _, ok := signals.nodeStateDown[key]; ok {
		return true
	}
	if _, ok := signals.nodeStatePresent[key]; ok {
		return true
	}
	_, ok := signals.jvmMetricsSeen[key]
	return ok
}

func availabilityNodeOfflineReasons(node *cluster.NodeInfo, signals *availabilityMetricSignals) []string {
	if node == nil {
		return nil
	}
	reasons := make([]string, 0, 4)
	if node.IsOnline {
		switch {
		case node.Status == cluster.NodeStatusOffline:
			reasons = append(reasons, availabilityReasonHostVisibilityLost)
		case node.Status == cluster.NodeStatusError:
			reasons = append(reasons, availabilityReasonNodeError)
		case node.Status == cluster.NodeStatusStopped:
			reasons = append(reasons, availabilityReasonProcessStopped)
		case node.ProcessPID <= 0:
			reasons = append(reasons, availabilityReasonProcessMissing)
		}
	}
	return appendMetricAvailabilityReasons(reasons, signals, node.ClusterID, availabilityNodeInstance(node))
}

func availabilityNodeInstance(node *cluster.NodeInfo) string {
	if node == nil {
		return ""
	}
	host := strings.TrimSpace(node.HostIP)
	port := node.HazelcastPort
	if port <= 0 && node.Role == cluster.NodeRoleWorker {
		port = node.WorkerPort
	}
	if host == "" || port <= 0 || port > 65535 {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func availabilityNodeHealthy(node *cluster.NodeInfo, reasons []string) bool {
	return node != nil && node.IsOnline && len(reasons) == 0
}

func availabilityMasterRole(node *cluster.NodeInfo) bool {
	if node == nil {
		return false
	}
	return node.Role == cluster.NodeRoleMaster || node.Role == cluster.NodeRoleMasterWorker
}

func availabilityWorkerRole(node *cluster.NodeInfo, separated bool) bool {
	if node == nil {
		return false
	}
	if separated {
		return node.Role == cluster.NodeRoleWorker
	}
	return node.Role == cluster.NodeRoleWorker || node.Role == cluster.NodeRoleMasterWorker
}

func normalizeK8sPodRole(pod *k8s.PodInfo, cfg *k8s.SessionConfig) string {
	if pod == nil {
		return ""
	}
	role := strings.ToLower(strings.TrimSpace(pod.Role))
	switch role {
	case "hybrid", "master/worker", "master_and_worker":
		return "hybrid"
	case "master":
		return "master"
	case "worker":
		return "worker"
	}
	if cfg != nil && cfg.IsHybrid() {
		return "hybrid"
	}
	name := strings.ToLower(strings.TrimSpace(pod.WorkloadName))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(pod.Name))
	}
	switch {
	case strings.Contains(name, "-hybrid"):
		return "hybrid"
	case strings.Contains(name, "-master"):
		return "master"
	default:
		return "worker"
	}
}

func k8sPodMonitorRole(podRole string) string {
	switch podRole {
	case "hybrid":
		return string(cluster.NodeRoleMasterWorker)
	case "master":
		return string(cluster.NodeRoleMaster)
	default:
		return string(cluster.NodeRoleWorker)
	}
}

func k8sPodNodeStatus(pod *k8s.PodInfo) string {
	if pod == nil {
		return string(cluster.NodeStatusOffline)
	}
	if pod.Ready {
		return string(cluster.NodeStatusRunning)
	}
	if strings.TrimSpace(pod.WaitingReason) != "" ||
		strings.EqualFold(strings.TrimSpace(pod.Phase), "Failed") ||
		strings.EqualFold(strings.TrimSpace(pod.Phase), "Unknown") {
		return string(cluster.NodeStatusError)
	}
	if strings.EqualFold(strings.TrimSpace(pod.Phase), "Pending") {
		return string(cluster.NodeStatusPending)
	}
	return string(cluster.NodeStatusStopped)
}

func dedupeStrings(items []string) []string {
	if len(items) <= 1 {
		return items
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func availabilityK8sPodOfflineReasons(item *cluster.Cluster, cfg *k8s.SessionConfig, pod *k8s.PodInfo, podRole string, signals *availabilityMetricSignals) []string {
	if item == nil || pod == nil {
		return nil
	}
	reasons := make([]string, 0, 4)
	if strings.TrimSpace(pod.WaitingReason) != "" {
		reasons = append(reasons, availabilityReasonPodWaiting)
	}
	phase := strings.TrimSpace(pod.Phase)
	if strings.EqualFold(phase, "Failed") || strings.EqualFold(phase, "Unknown") {
		reasons = append(reasons, availabilityReasonPodFailed)
	}
	if !pod.Ready {
		reasons = append(reasons, availabilityReasonPodNotReady)
	}
	podName := strings.TrimSpace(pod.Name)
	if hasAnyAvailabilitySignal(signals, item.ID, podName) {
		reasons = appendMetricAvailabilityReasons(reasons, signals, item.ID, podName)
	} else if cfg != nil && cfg.AccessMode == k8s.AccessModeExternal && (podRole == "master" || podRole == "hybrid") {
		reasons = appendMetricAvailabilityReasons(reasons, signals, item.ID, item.EffectiveClusterCode())
	}
	return dedupeStrings(reasons)
}

func (s *Service) EvaluateAvailabilityAlerts(ctx context.Context) error {
	if s == nil {
		return nil
	}
	now := timeNowUTC()
	var evalErrs []error
	if err := s.evaluateEmbeddedTSDBHealth(ctx, now); err != nil {
		evalErrs = append(evalErrs, err)
	}
	if s.clusterService == nil || s.monitorService == nil {
		return errors.Join(evalErrs...)
	}
	clusters, _, err := s.clusterService.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
	if err != nil {
		return errors.Join(append(evalErrs, err)...)
	}

	signals := s.collectAvailabilityMetricSignals(ctx, now)
	seen := map[availabilityPendingKey]struct{}{}
	evaluated := map[uint]struct{}{}
	if err := s.reconcileStaleK8sAppSyncAlertEpisodes(ctx, clusters); err != nil {
		evalErrs = append(evalErrs, err)
	}
	type k8sEvaluationResult struct {
		seen      map[availabilityPendingKey]struct{}
		evaluated map[uint]struct{}
		err       error
	}
	k8sResults := make(chan k8sEvaluationResult, len(clusters))
	var k8sWG sync.WaitGroup
	k8sSlots := make(chan struct{}, availabilityK8sConcurrentEvaluations)
	for _, item := range clusters {
		if item == nil {
			continue
		}
		caps := item.Capabilities()
		if !caps.SupportsAvailabilityAlerts {
			continue
		}
		if caps.IsKubernetes {
			k8sWG.Add(1)
			go func(target *cluster.Cluster) {
				defer k8sWG.Done()
				k8sSlots <- struct{}{}
				defer func() { <-k8sSlots }()
				clusterCtx, cancel := context.WithTimeout(ctx, availabilityK8sClusterEvaluationTimeout)
				defer cancel()
				localSeen := map[availabilityPendingKey]struct{}{}
				localEvaluated := map[uint]struct{}{}
				evalErr := s.evaluateK8sClusterAvailability(clusterCtx, target, signals, localEvaluated, localSeen, now)
				k8sResults <- k8sEvaluationResult{seen: localSeen, evaluated: localEvaluated, err: evalErr}
			}(item)
			continue
		}
		cfg, err := s.monitorService.GetOrCreateConfig(ctx, item.ID)
		if err != nil {
			evalErrs = append(evalErrs, err)
			continue
		}
		if cfg == nil || !cfg.AutoMonitor {
			continue
		}
		nodes, err := s.clusterService.GetNodes(ctx, item.ID)
		if err != nil {
			evalErrs = append(evalErrs, err)
			continue
		}
		evaluated[item.ID] = struct{}{}
		if err := s.evaluateClusterAvailability(ctx, item, nodes, signals, seen, now); err != nil {
			evalErrs = append(evalErrs, err)
		}
	}
	k8sWG.Wait()
	close(k8sResults)
	for result := range k8sResults {
		for key := range result.seen {
			seen[key] = struct{}{}
		}
		for clusterID := range result.evaluated {
			evaluated[clusterID] = struct{}{}
		}
		if result.err != nil {
			evalErrs = append(evalErrs, result.err)
		}
	}
	if evaluator := s.availabilityEvaluator; evaluator != nil {
		evaluator.prune(evaluated, seen)
	}
	return errors.Join(evalErrs...)
}

func (s *Service) evaluateEmbeddedTSDBHealth(ctx context.Context, now time.Time) error {
	if s == nil || s.repo == nil || !config.Config.Observability.Enabled {
		return nil
	}
	unresolved, err := s.repo.ListUnresolvedRemoteAlerts(ctx, []string{embeddedTSDBAlertClusterID})
	if err != nil {
		return err
	}
	var active *RemoteAlertRecord
	for _, row := range unresolved {
		if row != nil && row.Fingerprint == embeddedTSDBAlertFingerprint {
			active = row
			break
		}
	}

	storageDir := strings.TrimSpace(config.Config.Observability.Storage.Dir)
	if !embedts.Ready() {
		reason := strings.TrimSpace(embedts.LastError())
		if reason == "" {
			reason = "embedded monitoring storage is not running (open failed or lock conflict)"
		}
		summary := "STX embedded TSDB unavailable: " + reason
		nowUTC := now.UTC()
		if active != nil {
			fullRecord, err := s.repo.GetRemoteAlertByFingerprintAndStartsAt(ctx, active.Fingerprint, active.StartsAt)
			if err != nil {
				return err
			}
			if fullRecord != nil {
				refreshed := *fullRecord
				refreshed.Summary = summary
				refreshed.Description = reason
				refreshed.LastReceivedAt = nowUTC
				return s.ingestRemoteAlertRecord(ctx, &refreshed)
			}
		}
		labelsJSON, _ := json.Marshal(map[string]string{
			"alertname":    embeddedTSDBAlertRuleKey,
			"category":     string(AlertSourceTypePlatformHealth),
			"severity":     string(AlertSeverityCritical),
			"cluster_id":   embeddedTSDBAlertClusterID,
			"cluster_name": embeddedTSDBAlertClusterName,
			"storage_dir":  storageDir,
		})
		annotationsJSON, _ := json.Marshal(map[string]string{
			"summary":     summary,
			"description": reason,
		})
		record := &RemoteAlertRecord{
			Fingerprint:     embeddedTSDBAlertFingerprint,
			StartsAt:        nowUTC.Unix(),
			Status:          string(NotificationDeliveryEventTypeFiring),
			Receiver:        managedAlertmanagerDefaultReceiver,
			AlertName:       embeddedTSDBAlertName,
			Severity:        string(AlertSeverityCritical),
			ClusterID:       embeddedTSDBAlertClusterID,
			ClusterName:     embeddedTSDBAlertClusterName,
			Env:             "platform",
			Summary:         summary,
			Description:     reason,
			LabelsJSON:      string(labelsJSON),
			AnnotationsJSON: string(annotationsJSON),
			LastReceivedAt:  nowUTC,
		}
		return s.ingestRemoteAlertRecord(ctx, record)
	}

	if active == nil {
		return nil
	}
	fullRecord, err := s.repo.GetRemoteAlertByFingerprintAndStartsAt(ctx, active.Fingerprint, active.StartsAt)
	if err != nil {
		return err
	}
	if fullRecord == nil {
		return nil
	}
	nowUTC := now.UTC()
	resolved := *fullRecord
	resolved.Status = string(NotificationDeliveryEventTypeResolved)
	resolved.EndsAt = nowUTC.Unix()
	resolved.ResolvedAt = &nowUTC
	resolved.LastReceivedAt = nowUTC
	return s.ingestRemoteAlertRecord(ctx, &resolved)
}

func (s *Service) isK8sApplicationCluster(ctx context.Context, clusterID uint) bool {
	if s == nil || s.clusterService == nil || clusterID == 0 {
		return false
	}
	c, err := s.clusterService.Get(ctx, clusterID)
	if err != nil || c == nil {
		return false
	}
	caps := c.Capabilities()
	return caps.IsKubernetes && caps.IsApplication
}

func (s *Service) reconcileStaleK8sAppSyncAlertEpisodes(ctx context.Context, clusters []*cluster.Cluster) error {
	if s == nil || s.repo == nil || s.clusterService == nil {
		return nil
	}
	s.syncAlertEpisodeMu.Lock()
	defer s.syncAlertEpisodeMu.Unlock()

	episodes, err := s.repo.ListFiringSyncAlertEpisodes(ctx, 500)
	if err != nil {
		return err
	}
	targets := make([]*SyncAlertEpisode, 0)
	for _, ep := range episodes {
		if ep == nil || ep.Scope != SyncAlertEpisodeScopeCluster || ep.RuleKey != "sync_status_unavailable" || ep.ClusterID == 0 {
			continue
		}
		targets = append(targets, ep)
	}
	if len(targets) == 0 {
		return nil
	}

	clusterByID := make(map[uint]*cluster.Cluster, len(clusters))
	for _, c := range clusters {
		if c != nil && c.ID > 0 {
			clusterByID[c.ID] = c
		}
	}
	now := timeNowUTC()
	var errs []error
	for _, ep := range targets {
		c, ok := clusterByID[ep.ClusterID]
		if !ok {
			loaded, getErr := s.clusterService.Get(ctx, ep.ClusterID)
			if getErr != nil {
				continue
			}
			c = loaded
			clusterByID[ep.ClusterID] = c
		}
		if c == nil {
			continue
		}
		caps := c.Capabilities()
		if !caps.IsKubernetes || !caps.IsApplication {
			continue
		}
		ep.Status = SyncAlertEpisodeResolved
		ep.ResolvedAt = &now
		ep.ResolveReason = syncAlertResolveClosed
		if saveErr := s.repo.SaveSyncAlertEpisode(ctx, ep); saveErr != nil {
			errs = append(errs, saveErr)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) observeK8sAPIServerAvailability(
	ctx context.Context,
	item *cluster.Cluster,
	hostID uint,
	unhealthy bool,
	observeErr error,
	latestEvents *availabilityLatestEventIndex,
	rule *resolvedRuleConfig,
	now time.Time,
) error {
	if item == nil || hostID == 0 {
		return nil
	}
	subject := availabilityPendingKey{RuleKey: clusterRuleKeyAgentOffline, ClusterID: item.ID, HostID: hostID}
	event := &monitor.ProcessEvent{
		ClusterID: item.ID,
		HostID:    hostID,
		EventType: monitor.EventTypeAgentOffline,
	}
	details := map[string]string{
		"reason":          availabilityReasonK8sAPIServerUnreachable,
		"host_id":         strconv.FormatUint(uint64(hostID), 10),
		"evaluation_mode": availabilityEvaluationMode,
	}
	if observeErr != nil {
		details["error"] = observeErr.Error()
	}
	return s.observeAvailabilitySubject(ctx, subject, unhealthy, latestEvents, rule, event, details, now)
}

func (s *Service) reconcileMissingK8sPodOfflineEvents(
	ctx context.Context,
	item *cluster.Cluster,
	hostID uint,
	latestEvents *availabilityLatestEventIndex,
	seen map[availabilityPendingKey]struct{},
	now time.Time,
) error {
	if item == nil || latestEvents == nil {
		return nil
	}
	types := availabilityRuleEventTypes[AlertRuleKeyNodeOffline]
	var errs []error
	for i := range latestEvents.items {
		event := &latestEvents.items[i]
		if event.ClusterID != item.ID || event.NodeID != 0 || event.HostID != hostID || event.EventType != monitor.EventTypeNodeOffline {
			continue
		}
		podName := strings.TrimSpace(event.ProcessName)
		if podName == "" {
			continue
		}
		subject := availabilityPendingKey{RuleKey: AlertRuleKeyNodeOffline, ClusterID: item.ID, NodeID: 0, HostID: hostID, ProcessName: podName}
		if _, exists := seen[subject]; exists {
			continue
		}
		latest := latestEvents.latest(subject, types)
		if latest == nil || latest.EventType != monitor.EventTypeNodeOffline {
			continue
		}
		if err := s.recordAvailabilityRecovered(ctx, subject, monitor.EventTypeNodeRecovered, latest, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) evaluateK8sClusterAvailability(
	ctx context.Context,
	item *cluster.Cluster,
	signals *availabilityMetricSignals,
	evaluated map[uint]struct{},
	seen map[availabilityPendingKey]struct{},
	now time.Time,
) error {
	if item == nil {
		return nil
	}
	caps := item.Capabilities()
	if !caps.SupportsAvailabilityAlerts || !caps.IsKubernetes {
		return nil
	}
	if item.Status == cluster.ClusterStatusCreated ||
		item.Status == cluster.ClusterStatusStopped ||
		item.Status == cluster.ClusterStatusDeploying {
		evaluated[item.ID] = struct{}{}
		return nil
	}
	if s.k8sManager == nil {
		return nil
	}
	cfg := item.K8sSessionConfig()
	if cfg == nil {
		return nil
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	hostID := cfg.HostID
	if item.K8sHostID != nil && *item.K8sHostID > 0 {
		hostID = *item.K8sHostID
	}

	latestEvents, err := s.loadAvailabilityLatestEvents(ctx, item.ID)
	if err != nil {
		return err
	}

	var evalErrs []error
	rules := map[string]*resolvedRuleConfig{}
	for _, key := range []string{AlertRuleKeyNodeOffline, clusterRuleKeyAgentOffline, clusterRuleKeyMasterUnavailable, clusterRuleKeyWorkerInsufficient} {
		rule, ruleErr := s.ResolveClusterRule(ctx, key, item.ID)
		if ruleErr != nil {
			evalErrs = append(evalErrs, ruleErr)
			continue
		}
		rules[key] = rule
	}

	pods, err := ops.SessionPods(ctx, cfg, item.EffectiveClusterCode())
	observeCtx, cancelObserve := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	apiErr := s.observeK8sAPIServerAvailability(observeCtx, item, hostID, err != nil, err, latestEvents, rules[clusterRuleKeyAgentOffline], now)
	cancelObserve()
	if apiErr != nil {
		evalErrs = append(evalErrs, apiErr)
	}
	if err != nil {
		evalErrs = append(evalErrs, err)
		return errors.Join(evalErrs...)
	}
	if proxyPods, proxyErr := ops.SessionProxyPods(ctx, cfg, item.EffectiveClusterCode()); proxyErr == nil && len(proxyPods) > 0 {
		seenPodNames := make(map[string]struct{}, len(pods)+len(proxyPods))
		for _, pod := range pods {
			if pod != nil {
				seenPodNames[pod.Name] = struct{}{}
			}
		}
		for _, pod := range proxyPods {
			if pod == nil {
				continue
			}
			if _, exists := seenPodNames[pod.Name]; exists {
				continue
			}
			pods = append(pods, pod)
			seenPodNames[pod.Name] = struct{}{}
		}
	}
	evaluated[item.ID] = struct{}{}

	actualMasters, healthyMasters := 0, 0
	actualWorkers, healthyWorkers := 0, 0
	unhealthyMasterNames := make([]string, 0, 4)

	for _, pod := range pods {
		if pod == nil || strings.TrimSpace(pod.Name) == "" {
			continue
		}
		podName := strings.TrimSpace(pod.Name)
		proxyPod := strings.EqualFold(strings.TrimSpace(pod.Role), "stx-java-proxy") || strings.HasPrefix(podName, "stx-java-proxy-")
		podRole := normalizeK8sPodRole(pod, cfg)
		monitorRole := k8sPodMonitorRole(podRole)
		if proxyPod {
			monitorRole = "stx-java-proxy"
		}
		reasons := availabilityK8sPodOfflineReasons(item, cfg, pod, podRole, signals)
		unhealthy := len(reasons) > 0

		subject := availabilityPendingKey{
			RuleKey:     AlertRuleKeyNodeOffline,
			ClusterID:   item.ID,
			NodeID:      0,
			HostID:      hostID,
			ProcessName: podName,
		}
		seen[subject] = struct{}{}
		event := &monitor.ProcessEvent{
			ClusterID:   item.ID,
			NodeID:      0,
			HostID:      hostID,
			EventType:   monitor.EventTypeNodeOffline,
			ProcessName: podName,
			Role:        monitorRole,
		}
		details := map[string]string{
			"reason":          strings.Join(reasons, ","),
			"reasons":         strings.Join(reasons, ","),
			"role":            podRole,
			"metrics_port":    strconv.Itoa(cfg.EffectiveMetricsPortForRole(podRole)),
			"metrics_path":    cfg.MetricsPath,
			"pod_name":        podName,
			"pod_ip":          strings.TrimSpace(pod.PodIP),
			"pod_phase":       strings.TrimSpace(pod.Phase),
			"pod_ready":       strconv.FormatBool(pod.Ready),
			"waiting_reason":  strings.TrimSpace(pod.WaitingReason),
			"restarts":        strconv.Itoa(int(pod.Restarts)),
			"workload_name":   strings.TrimSpace(pod.WorkloadName),
			"host_name":       podName,
			"host_ip":         strings.TrimSpace(pod.PodIP),
			"node_status":     k8sPodNodeStatus(pod),
			"is_online":       strconv.FormatBool(pod.Ready),
			"evaluation_mode": availabilityEvaluationMode,
		}
		if obsErr := s.observeAvailabilitySubject(ctx, subject, unhealthy, latestEvents, rules[AlertRuleKeyNodeOffline], event, details, now); obsErr != nil {
			evalErrs = append(evalErrs, obsErr)
		}

		if !proxyPod && (podRole == "master" || podRole == "hybrid") {
			actualMasters++
			if !unhealthy {
				healthyMasters++
			} else {
				unhealthyMasterNames = append(unhealthyMasterNames, podName)
			}
		}
		if !proxyPod && (podRole == "worker" || podRole == "hybrid") {
			actualWorkers++
			if !unhealthy {
				healthyWorkers++
			}
		}
	}

	if staleErr := s.reconcileMissingK8sPodOfflineEvents(ctx, item, hostID, latestEvents, seen, now); staleErr != nil {
		evalErrs = append(evalErrs, staleErr)
	}

	expectedMasters, expectedWorkers := resolveK8sExpectedReplicas(ctx, ops, cfg)
	deployedMasters := expectedMasters
	if actualMasters > deployedMasters {
		deployedMasters = actualMasters
	}
	deployedWorkers := expectedWorkers
	if actualWorkers > deployedWorkers {
		deployedWorkers = actualWorkers
	}

	if deployedMasters > 0 {
		subject := availabilityPendingKey{RuleKey: clusterRuleKeyMasterUnavailable, ClusterID: item.ID}
		seen[subject] = struct{}{}
		sort.Strings(unhealthyMasterNames)
		event := &monitor.ProcessEvent{ClusterID: item.ID, EventType: monitor.EventTypeMasterUnavailable}
		details := map[string]string{
			"reason":           availabilityReasonNoHealthyMaster,
			"deployed_masters": strconv.Itoa(deployedMasters),
			"healthy_masters":  strconv.Itoa(healthyMasters),
			"unhealthy_nodes":  strings.Join(unhealthyMasterNames, ","),
			"evaluation_mode":  availabilityEvaluationMode,
		}
		if obsErr := s.observeAvailabilitySubject(ctx, subject, healthyMasters == 0, latestEvents, rules[clusterRuleKeyMasterUnavailable], event, details, now); obsErr != nil {
			evalErrs = append(evalErrs, obsErr)
		}
	}

	if deployedWorkers > 0 {
		threshold := float64(deployedWorkers)
		if rule := rules[clusterRuleKeyWorkerInsufficient]; rule != nil && rule.Threshold != nil {
			threshold = *rule.Threshold
		}
		subject := availabilityPendingKey{RuleKey: clusterRuleKeyWorkerInsufficient, ClusterID: item.ID}
		seen[subject] = struct{}{}
		event := &monitor.ProcessEvent{ClusterID: item.ID, EventType: monitor.EventTypeWorkerInsufficient}
		details := map[string]string{
			"reason":           availabilityReasonWorkerBelowBaseline,
			"deployed_workers": strconv.Itoa(deployedWorkers),
			"healthy_workers":  strconv.Itoa(healthyWorkers),
			"threshold":        strconv.FormatFloat(threshold, 'f', -1, 64),
			"evaluation_mode":  availabilityEvaluationMode,
		}
		if obsErr := s.observeAvailabilitySubject(ctx, subject, float64(healthyWorkers) < threshold, latestEvents, rules[clusterRuleKeyWorkerInsufficient], event, details, now); obsErr != nil {
			evalErrs = append(evalErrs, obsErr)
		}
	}

	return errors.Join(evalErrs...)
}

func resolveK8sExpectedReplicas(ctx context.Context, ops *k8s.SessionManager, cfg *k8s.SessionConfig) (int, int) {
	if cfg == nil {
		return 0, 0
	}
	if cfg.IsHybrid() {
		want := cfg.HybridReplicas
		if ops != nil && strings.TrimSpace(cfg.HybridWorkloadName) != "" {
			if n, err := ops.GetReplicas(ctx, cfg, "hybrid"); err == nil {
				want = n
			}
		}
		return want, want
	}
	wantMasters := cfg.MasterReplicas
	if ops != nil && strings.TrimSpace(cfg.MasterWorkloadName) != "" {
		if n, err := ops.GetReplicas(ctx, cfg, "master"); err == nil {
			wantMasters = n
		}
	}
	wantWorkers := cfg.WorkerReplicas
	if ops != nil && strings.TrimSpace(cfg.WorkerWorkloadName) != "" {
		if n, err := ops.GetReplicas(ctx, cfg, "worker"); err == nil {
			wantWorkers = n
		}
	}
	return wantMasters, wantWorkers
}

func (s *Service) evaluateClusterAvailability(
	ctx context.Context,
	item *cluster.Cluster,
	nodes []*cluster.NodeInfo,
	signals *availabilityMetricSignals,
	seen map[availabilityPendingKey]struct{},
	now time.Time,
) error {
	if item == nil || !item.Capabilities().SupportsAvailabilityAlerts {
		return nil
	}
	evalNodes := make([]*cluster.NodeInfo, 0, len(nodes))
	for _, node := range nodes {
		if node == nil || shouldSkipNodeOfflineEvaluation(node) {
			continue
		}
		evalNodes = append(evalNodes, node)
	}

	latestEvents, err := s.loadAvailabilityLatestEvents(ctx, item.ID)
	if err != nil {
		return err
	}

	var evalErrs []error
	rules := map[string]*resolvedRuleConfig{}
	for _, key := range []string{AlertRuleKeyNodeOffline, clusterRuleKeyAgentOffline, clusterRuleKeyMasterUnavailable, clusterRuleKeyWorkerInsufficient} {
		rule, err := s.ResolveClusterRule(ctx, key, item.ID)
		if err != nil {
			evalErrs = append(evalErrs, err)
			continue
		}
		rules[key] = rule
	}

	reasonsByNode := make(map[uint][]string, len(evalNodes))
	for _, node := range evalNodes {
		endpoint := item.StandaloneMetricsEndpoint(node)
		reasons := availabilityNodeOfflineReasons(node, signals)
		reasonsByNode[node.ID] = reasons
		subject := availabilityPendingKey{RuleKey: AlertRuleKeyNodeOffline, ClusterID: item.ID, NodeID: node.ID, HostID: node.HostID}
		seen[subject] = struct{}{}
		event := &monitor.ProcessEvent{
			ClusterID:   item.ID,
			NodeID:      node.ID,
			HostID:      node.HostID,
			EventType:   monitor.EventTypeNodeOffline,
			PID:         node.ProcessPID,
			ProcessName: monitoringProcessNameForRole(string(node.Role)),
			InstallDir:  node.InstallDir,
			Role:        string(node.Role),
		}
		details := map[string]string{
			"reason":          strings.Join(reasons, ","),
			"reasons":         strings.Join(reasons, ","),
			"host_name":       strings.TrimSpace(node.HostName),
			"host_ip":         strings.TrimSpace(node.HostIP),
			"node_status":     string(node.Status),
			"is_online":       strconv.FormatBool(node.IsOnline),
			"role":            string(node.Role),
			"metrics_port":    strconv.Itoa(endpoint.Port),
			"metrics_path":    endpoint.DiagnosticPath(),
			"process_pid":     strconv.Itoa(node.ProcessPID),
			"evaluation_mode": availabilityEvaluationMode,
		}
		if err := s.observeAvailabilitySubject(ctx, subject, len(reasons) > 0, latestEvents, rules[AlertRuleKeyNodeOffline], event, details, now); err != nil {
			evalErrs = append(evalErrs, err)
		}
	}

	if item.Capabilities().SupportsAgentMonitorConfig {
		s.evaluateAgentOfflineSubjects(ctx, item, evalNodes, latestEvents, rules[clusterRuleKeyAgentOffline], seen, now, &evalErrs)
	}
	s.evaluateMasterUnavailableSubject(ctx, item, evalNodes, reasonsByNode, latestEvents, rules[clusterRuleKeyMasterUnavailable], seen, now, &evalErrs)
	s.evaluateWorkerInsufficientSubject(ctx, item, evalNodes, reasonsByNode, latestEvents, rules[clusterRuleKeyWorkerInsufficient], seen, now, &evalErrs)
	return errors.Join(evalErrs...)
}

func (s *Service) evaluateAgentOfflineSubjects(
	ctx context.Context,
	item *cluster.Cluster,
	evalNodes []*cluster.NodeInfo,
	latestEvents *availabilityLatestEventIndex,
	rule *resolvedRuleConfig,
	seen map[availabilityPendingKey]struct{},
	now time.Time,
	evalErrs *[]error,
) {
	byHost := make(map[uint][]*cluster.NodeInfo)
	for _, node := range evalNodes {
		if node.HostID == 0 {
			continue
		}
		byHost[node.HostID] = append(byHost[node.HostID], node)
	}
	for hostID, hostNodes := range byHost {
		subject := availabilityPendingKey{RuleKey: clusterRuleKeyAgentOffline, ClusterID: item.ID, HostID: hostID}
		seen[subject] = struct{}{}
		rep := hostNodes[0]
		offline := false
		names := make([]string, 0, len(hostNodes))
		for _, node := range hostNodes {
			if !node.IsOnline {
				offline = true
			}
			if name := strings.TrimSpace(node.HostName); name != "" {
				names = append(names, name)
			}
		}
		event := &monitor.ProcessEvent{
			ClusterID: item.ID,
			HostID:    hostID,
			EventType: monitor.EventTypeAgentOffline,
		}
		details := map[string]string{
			"reason":          availabilityReasonHostOffline,
			"host_name":       strings.TrimSpace(rep.HostName),
			"host_ip":         strings.TrimSpace(rep.HostIP),
			"nodes":           strings.Join(names, ","),
			"evaluation_mode": availabilityEvaluationMode,
		}
		if err := s.observeAvailabilitySubject(ctx, subject, offline, latestEvents, rule, event, details, now); err != nil {
			*evalErrs = append(*evalErrs, err)
		}
	}
}

func (s *Service) evaluateMasterUnavailableSubject(
	ctx context.Context,
	item *cluster.Cluster,
	evalNodes []*cluster.NodeInfo,
	reasonsByNode map[uint][]string,
	latestEvents *availabilityLatestEventIndex,
	rule *resolvedRuleConfig,
	seen map[availabilityPendingKey]struct{},
	now time.Time,
	evalErrs *[]error,
) {
	deployed, healthy := 0, 0
	unhealthyNames := make([]string, 0, 4)
	for _, node := range evalNodes {
		if !availabilityMasterRole(node) {
			continue
		}
		deployed++
		if availabilityNodeHealthy(node, reasonsByNode[node.ID]) {
			healthy++
			continue
		}
		if name := strings.TrimSpace(node.HostName); name != "" {
			unhealthyNames = append(unhealthyNames, name)
		}
	}
	if deployed == 0 {
		return
	}
	subject := availabilityPendingKey{RuleKey: clusterRuleKeyMasterUnavailable, ClusterID: item.ID}
	seen[subject] = struct{}{}
	sort.Strings(unhealthyNames)
	event := &monitor.ProcessEvent{ClusterID: item.ID, EventType: monitor.EventTypeMasterUnavailable}
	details := map[string]string{
		"reason":           availabilityReasonNoHealthyMaster,
		"deployed_masters": strconv.Itoa(deployed),
		"healthy_masters":  strconv.Itoa(healthy),
		"unhealthy_nodes":  strings.Join(unhealthyNames, ","),
		"evaluation_mode":  availabilityEvaluationMode,
	}
	if err := s.observeAvailabilitySubject(ctx, subject, healthy == 0, latestEvents, rule, event, details, now); err != nil {
		*evalErrs = append(*evalErrs, err)
	}
}

func (s *Service) evaluateWorkerInsufficientSubject(
	ctx context.Context,
	item *cluster.Cluster,
	evalNodes []*cluster.NodeInfo,
	reasonsByNode map[uint][]string,
	latestEvents *availabilityLatestEventIndex,
	rule *resolvedRuleConfig,
	seen map[availabilityPendingKey]struct{},
	now time.Time,
	evalErrs *[]error,
) {
	separated := item.DeploymentMode == cluster.DeploymentModeSeparated
	deployed, healthy := 0, 0
	for _, node := range evalNodes {
		if !availabilityWorkerRole(node, separated) {
			continue
		}
		deployed++
		if availabilityNodeHealthy(node, reasonsByNode[node.ID]) {
			healthy++
		}
	}
	if deployed == 0 {
		return
	}
	threshold := float64(deployed)
	if rule != nil && rule.Threshold != nil {
		threshold = *rule.Threshold
	}
	subject := availabilityPendingKey{RuleKey: clusterRuleKeyWorkerInsufficient, ClusterID: item.ID}
	seen[subject] = struct{}{}
	event := &monitor.ProcessEvent{ClusterID: item.ID, EventType: monitor.EventTypeWorkerInsufficient}
	details := map[string]string{
		"reason":           availabilityReasonWorkerBelowBaseline,
		"deployed_workers": strconv.Itoa(deployed),
		"healthy_workers":  strconv.Itoa(healthy),
		"threshold":        strconv.FormatFloat(threshold, 'f', -1, 64),
		"evaluation_mode":  availabilityEvaluationMode,
	}
	if err := s.observeAvailabilitySubject(ctx, subject, float64(healthy) < threshold, latestEvents, rule, event, details, now); err != nil {
		*evalErrs = append(*evalErrs, err)
	}
}

func (s *Service) observeAvailabilitySubject(
	ctx context.Context,
	subject availabilityPendingKey,
	unhealthy bool,
	latestEvents *availabilityLatestEventIndex,
	rule *resolvedRuleConfig,
	firingEvent *monitor.ProcessEvent,
	details map[string]string,
	now time.Time,
) error {
	evaluator := s.ensureAvailabilityEvaluator()
	if rule == nil || !rule.Enabled {
		evaluator.clear(subject)
		return nil
	}
	types, ok := availabilityRuleEventTypes[subject.RuleKey]
	if !ok || firingEvent == nil || s.monitorService == nil {
		return nil
	}

	latest := latestEvents.latest(subject, types)
	active := latest != nil && latest.EventType == types[0]

	if !unhealthy {
		evaluator.clear(subject)
		if !active {
			return nil
		}
		return s.recordAvailabilityRecovered(ctx, subject, types[1], latest, now)
	}
	if active {
		return s.DispatchAlertPolicyEvent(ctx, latest)
	}

	since, matured := evaluator.mark(subject, rule.ForSeconds, now)
	if !matured {
		return nil
	}
	if subject.RuleKey == clusterRuleKeyAgentOffline && s.shouldSuppressAvailabilityDuringStartup(now) {
		return nil
	}
	if details == nil {
		details = map[string]string{}
	}
	details["observed_since"] = since.UTC().Format(time.RFC3339)
	details["grace_seconds"] = strconv.Itoa(rule.ForSeconds)
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	firingEvent.Details = string(raw)
	return s.monitorService.RecordEvent(ctx, firingEvent)
}

func (s *Service) recordAvailabilityRecovered(
	ctx context.Context,
	subject availabilityPendingKey,
	recoveredType monitor.ProcessEventType,
	firingEvent *monitor.ProcessEvent,
	now time.Time,
) error {
	detailMap := map[string]string{
		"recovered_at":    now.UTC().Format(time.RFC3339),
		"evaluation_mode": availabilityEvaluationMode,
	}
	if strings.TrimSpace(subject.ProcessName) != "" {
		detailMap["pod_name"] = strings.TrimSpace(subject.ProcessName)
	}
	if firingEvent != nil && firingEvent.ID > 0 {
		detailMap[availabilityDetailKeyFiringEventID] = strconv.FormatUint(uint64(firingEvent.ID), 10)
		if recoveredType == monitor.EventTypeNodeRecovered {
			detailMap[availabilityDetailKeyLegacyOfflineEventID] = strconv.FormatUint(uint64(firingEvent.ID), 10)
		}
	}
	raw, err := json.Marshal(detailMap)
	if err != nil {
		return err
	}
	event := &monitor.ProcessEvent{
		ClusterID:   subject.ClusterID,
		NodeID:      subject.NodeID,
		HostID:      subject.HostID,
		EventType:   recoveredType,
		ProcessName: strings.TrimSpace(subject.ProcessName),
		Details:     string(raw),
	}
	if firingEvent != nil {
		event.PID = firingEvent.PID
		if strings.TrimSpace(firingEvent.ProcessName) != "" {
			event.ProcessName = firingEvent.ProcessName
		}
		event.InstallDir = firingEvent.InstallDir
		event.Role = firingEvent.Role
	}
	return s.monitorService.RecordEvent(ctx, event)
}

func (s *Service) shouldSuppressAvailabilityDuringStartup(now time.Time) bool {
	if s == nil || s.nodeHealthEvaluatorStartedAt.IsZero() || s.nodeHealthStartupSuppression <= 0 {
		return false
	}
	return now.Before(s.nodeHealthEvaluatorStartedAt.UTC().Add(s.nodeHealthStartupSuppression))
}
