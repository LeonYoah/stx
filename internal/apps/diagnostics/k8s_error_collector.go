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

package diagnostics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	defaultK8sErrorCollectInterval     = 15 * time.Second
	defaultK8sErrorInitialLookback     = 10 * time.Minute
	defaultK8sAppTerminalLookback      = 30 * time.Minute
	defaultK8sAppFailureCaptureTimeout = 10 * time.Second
	defaultK8sClusterCollectTimeout    = 10 * time.Second
	defaultK8sErrorPodLogTailLines     = int64(1000)
	defaultK8sErrorMaxEntriesPerPod    = 100
	k8sErrorPollOverlapWindow          = 2 * time.Second
	k8sErrorBlockMergeWindow           = 2 * time.Second
	k8sErrorSeenRetentionWindow        = 15 * time.Minute
	k8sErrorSeenMaxEntriesPerPod       = 1000
	k8sErrorAgentPrefix                = "k8s-pod:"
	k8sErrorDefaultInstallDir          = "k8s"
	k8sErrorDefaultSourceKind          = "k8s_pod"
	k8sAppErrorDefaultSourceKind       = "k8s_app_pod"
)

var (
	k8sLogHeaderPattern          = regexp.MustCompile(`^(?:\[([^\]]*)\]\s+)?(\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2}(?:[\.,]\d{3})?)\s+(TRACE|DEBUG|INFO|WARN|ERROR|FATAL)\b(.*)$`)
	k8sHeaderOnlyMessagePattern  = regexp.MustCompile(`^(?:\[[^\]]*\]\s*){1,4}-?\s*$`)
	k8sStandaloneJVMErrorPattern = regexp.MustCompile(`^(?:Exception in thread "[^"]+"\s+)?(?:[A-Za-z0-9_$.]+\.)?(?:OutOfMemoryError|StackOverflowError|[A-Za-z0-9_$.]+(?:Exception|Error))(?::\s*.*)?$`)
	k8sNumericIDPattern          = regexp.MustCompile(`^\d{6,}$`)
	k8sMessageJobIDPattern       = regexp.MustCompile(`(?i)\bjob(?:\s+id|\s*[:=]|\s+)(\d{6,})\b`)
)

type K8sErrorLogCollector struct {
	service             *Service
	clusters            clusterReader
	k8sAccessor         cluster.K8sRuntimeAccessor
	interval            time.Duration
	initialLookback     time.Duration
	appTerminalLookback time.Duration
	captureTimeout      time.Duration
	tailLines           int64
	maxEntriesPerPod    int
	nowFn               func() time.Time

	mu       sync.Mutex
	cursors  map[string]*k8sPodLogCursor
	podLocks map[string]*sync.Mutex
	running  bool
	cancel   context.CancelFunc
	done     chan struct{}
}

type k8sPodLogCursor struct {
	LastPollAt     time.Time
	DBWatermark    time.Time
	HasDBWatermark bool
	Seen           map[string]time.Time
}

type k8sAppErrorContext struct {
	TemplateClusterID  uint
	EphemeralClusterID uint
	JobID              uint
	ApplicationID      string
}

func (a *k8sAppErrorContext) targetClusterID(fallback uint) uint {
	if a != nil && a.TemplateClusterID > 0 {
		return a.TemplateClusterID
	}
	return fallback
}

type k8sParsedErrorEntry struct {
	OccurredAt  time.Time
	Summary     string
	Evidence    string
	JobID       string
	ExecutionID string
	LoggerName  string
	ThreadName  string
}

type k8sLogHeader struct {
	Timestamp   time.Time
	Level       string
	Message     string
	ExecutionID string
	LoggerName  string
	ThreadName  string
}

type k8sErrorEntryBuilder struct {
	OccurredAt  time.Time
	Summary     string
	Lines       []string
	ExecutionID string
	LoggerName  string
	ThreadName  string
}

func NewK8sErrorLogCollector(service *Service, k8sManager *k8s.ClientManager) *K8sErrorLogCollector {
	var clusters clusterReader
	var accessor cluster.K8sRuntimeAccessor
	if service != nil {
		clusters = service.clusterService
		accessor = service.k8sRuntimeAccessor()
	}
	if accessor == nil && k8sManager != nil {
		accessor = newK8sManagerRuntimeAccessor(k8sManager, clusters)
	}
	return newK8sErrorLogCollectorWithAccessor(service, clusters, accessor)
}

func newK8sErrorLogCollectorWithAccessor(service *Service, clusters clusterReader, accessor cluster.K8sRuntimeAccessor) *K8sErrorLogCollector {
	return &K8sErrorLogCollector{
		service:             service,
		clusters:            clusters,
		k8sAccessor:         accessor,
		interval:            defaultK8sErrorCollectInterval,
		initialLookback:     defaultK8sErrorInitialLookback,
		appTerminalLookback: defaultK8sAppTerminalLookback,
		captureTimeout:      defaultK8sAppFailureCaptureTimeout,
		tailLines:           defaultK8sErrorPodLogTailLines,
		maxEntriesPerPod:    defaultK8sErrorMaxEntriesPerPod,
		nowFn:               timex.Now,
		cursors:             make(map[string]*k8sPodLogCursor),
		podLocks:            make(map[string]*sync.Mutex),
	}
}

func (c *K8sErrorLogCollector) Start(ctx context.Context) {
	if c == nil || c.service == nil || c.clusters == nil || c.k8sAccessor == nil {
		return
	}
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	c.running = true
	c.cancel = cancel
	c.done = done
	interval := c.interval
	if interval <= 0 {
		interval = defaultK8sErrorCollectInterval
	}
	c.mu.Unlock()

	go func() {
		defer close(done)
		if err := c.CollectOnce(runCtx); err != nil && !errors.Is(err, context.Canceled) {
			logger.WarnF(runCtx, "[DiagnosticsK8sCollector] initial collection failed: %v", err)
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if err := c.CollectOnce(runCtx); err != nil && !errors.Is(err, context.Canceled) {
					logger.WarnF(runCtx, "[DiagnosticsK8sCollector] periodic collection failed: %v", err)
				}
			}
		}
	}()
}

func (c *K8sErrorLogCollector) Stop() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if !c.running {
		c.mu.Unlock()
		return
	}
	cancel := c.cancel
	done := c.done
	c.running = false
	c.cancel = nil
	c.done = nil
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (c *K8sErrorLogCollector) CollectOnce(ctx context.Context) error {
	if c == nil || c.service == nil || c.clusters == nil || c.k8sAccessor == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	managedClusters, _, err := c.clusters.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
	if err != nil {
		return fmt.Errorf("k8s error collector: list clusters failed: %w", err)
	}

	pruneAllowed := true
	appClusters, _, appErr := c.clusters.List(ctx, &cluster.ClusterFilter{
		Scope:    "app_instances",
		Page:     1,
		PageSize: 1000,
	})
	if appErr != nil {
		pruneAllowed = false
		logger.WarnF(ctx, "[DiagnosticsK8sCollector] list app instance clusters failed: %v", appErr)
	}

	candidates := make([]*cluster.Cluster, 0, len(managedClusters)+len(appClusters))
	seenClusters := make(map[uint]struct{}, len(managedClusters)+len(appClusters))
	for _, list := range [][]*cluster.Cluster{managedClusters, appClusters} {
		for _, item := range list {
			if item == nil || item.ID == 0 {
				continue
			}
			if _, exists := seenClusters[item.ID]; exists {
				continue
			}
			seenClusters[item.ID] = struct{}{}
			candidates = append(candidates, item)
		}
	}

	pollNow := c.now().UTC()
	activeKeys := make(map[string]struct{})

	for _, item := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		caps := item.Capabilities()
		if !caps.SupportsPodErrorCollection {
			continue
		}
		if caps.IsSession && item.Status == cluster.ClusterStatusStopped {
			continue
		}
		if caps.IsApplication && !c.shouldCollectK8sAppInstance(item, pollNow) {
			continue
		}

		hostID, namespace, ok := c.k8sAccessor.ResolveK8sHostAndNamespace(item)
		if !ok {
			continue
		}

		clusterCtx, cancelCluster := context.WithTimeout(ctx, defaultK8sClusterCollectTimeout)
		pods, podErr := c.k8sAccessor.ListK8sRuntimePods(clusterCtx, item)
		if podErr != nil {
			cancelCluster()
			pruneAllowed = false
			logger.WarnF(ctx, "[DiagnosticsK8sCollector] list runtime pods failed: cluster_id=%d infra=%s err=%v", item.ID, item.InfraType, podErr)
			continue
		}

		var appCtx *k8sAppErrorContext
		if item.IsK8sAppInstance() {
			appCtx = resolveK8sAppErrorContext(item, 0, 0, "")
		}
		loc := resolveK8sErrorLogLocation(ctx, appCtx.targetClusterID(item.ID))

		for _, pod := range pods {
			if err := clusterCtx.Err(); err != nil {
				cancelCluster()
				if errors.Is(err, context.DeadlineExceeded) {
					break
				}
				return err
			}
			if pod == nil || strings.TrimSpace(pod.Name) == "" {
				continue
			}
			podName := strings.TrimSpace(pod.Name)
			podKey := k8sPodCursorKey(item.ID, namespace, podName)
			activeKeys[podKey] = struct{}{}
			if strings.EqualFold(strings.TrimSpace(pod.Phase), "Pending") && pod.Restarts == 0 && !k8sPodHasInitContainerIssue(pod) {
				continue
			}
			c.collectPodErrors(clusterCtx, item, hostID, namespace, pod, podKey, loc, appCtx, false)
		}
		cancelCluster()
	}

	if pruneAllowed {
		c.pruneStaleCursors(activeKeys)
	}
	return nil
}

func (c *K8sErrorLogCollector) CaptureAppJobFailure(ctx context.Context, templateClusterID uint, ephemeralClusterID uint, jobID uint, applicationID string) {
	if c == nil || c.service == nil || c.k8sAccessor == nil {
		return
	}
	applicationID = strings.TrimSpace(applicationID)
	if ephemeralClusterID == 0 && (templateClusterID == 0 || applicationID == "") {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := c.captureTimeout
	if timeout <= 0 {
		timeout = defaultK8sAppFailureCaptureTimeout
	}
	captureCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	item := c.resolveAppInstanceClusterForCapture(captureCtx, templateClusterID, ephemeralClusterID, jobID, applicationID)
	if item == nil {
		logger.WarnF(captureCtx, "[DiagnosticsK8sCollector] app failure capture skipped: cluster not found template_id=%d ephemeral_id=%d job_id=%d app_id=%s", templateClusterID, ephemeralClusterID, jobID, applicationID)
		return
	}

	hostID, namespace, ok := c.k8sAccessor.ResolveK8sHostAndNamespace(item)
	if !ok {
		logger.WarnF(captureCtx, "[DiagnosticsK8sCollector] app failure capture skipped: missing k8s host/namespace template_id=%d ephemeral_id=%d", templateClusterID, ephemeralClusterID)
		return
	}

	pods, err := c.k8sAccessor.ListK8sRuntimePods(captureCtx, item)
	if err != nil {
		logger.WarnF(captureCtx, "[DiagnosticsK8sCollector] app failure capture list pods failed: template_id=%d ephemeral_id=%d app_id=%s err=%v", templateClusterID, ephemeralClusterID, applicationID, err)
		return
	}

	appCtx := resolveK8sAppErrorContext(item, templateClusterID, jobID, applicationID)
	loc := resolveK8sErrorLogLocation(captureCtx, appCtx.targetClusterID(item.ID))

	for _, pod := range pods {
		if captureCtx.Err() != nil {
			return
		}
		if pod == nil || strings.TrimSpace(pod.Name) == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(pod.Phase), "Pending") && pod.Restarts == 0 {
			continue
		}
		podName := strings.TrimSpace(pod.Name)
		podKey := k8sPodCursorKey(item.ID, namespace, podName)
		c.collectPodErrors(captureCtx, item, hostID, namespace, pod, podKey, loc, appCtx, true)
	}
}

func (c *K8sErrorLogCollector) resolveAppInstanceClusterForCapture(
	ctx context.Context,
	templateClusterID uint,
	ephemeralClusterID uint,
	jobID uint,
	applicationID string,
) *cluster.Cluster {
	if c.clusters != nil && ephemeralClusterID > 0 {
		if item, err := c.clusters.Get(ctx, ephemeralClusterID); err == nil && item != nil {
			return item
		}
	}
	if c.clusters == nil || templateClusterID == 0 || applicationID == "" {
		return nil
	}
	tpl, err := c.clusters.Get(ctx, templateClusterID)
	if err != nil || tpl == nil {
		return nil
	}
	hostID, namespace, ok := c.k8sAccessor.ResolveK8sHostAndNamespace(tpl)
	if !ok {
		return nil
	}
	parentID := templateClusterID
	var srcJobID *uint
	if jobID > 0 {
		j := jobID
		srcJobID = &j
	}
	hid := hostID
	return &cluster.Cluster{
		ID:                  ephemeralClusterID,
		Name:                applicationID,
		InfraType:           string(infra.TypeK8sAppInstance),
		Status:              cluster.ClusterStatusError,
		AutoRegistered:      true,
		K8sHostID:           &hid,
		ParentClusterID:     &parentID,
		SourceJobInstanceID: srcJobID,
		Config: cluster.ClusterConfig{
			"kubernetes_application_instance": map[string]interface{}{
				"application_id":       applicationID,
				"namespace":            namespace,
				"host_id":              hostID,
				"template_id":          templateClusterID,
				"sync_job_instance_id": jobID,
			},
		},
	}
}

func (c *K8sErrorLogCollector) shouldCollectK8sAppInstance(item *cluster.Cluster, now time.Time) bool {
	if item == nil {
		return false
	}
	switch item.Status {
	case cluster.ClusterStatusRunning, cluster.ClusterStatusDeploying, cluster.ClusterStatusCreated:
		return true
	}
	window := c.appTerminalLookback
	if window <= 0 {
		window = defaultK8sAppTerminalLookback
	}
	cutoff := now.Add(-window)
	if meta := item.K8sApplicationInstanceInfo(); meta != nil && strings.TrimSpace(meta.FinishedAt) != "" {
		if finishedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(meta.FinishedAt)); err == nil {
			return !finishedAt.UTC().Before(cutoff)
		}
	}
	if !item.UpdatedAt.IsZero() {
		return !item.UpdatedAt.UTC().Before(cutoff)
	}
	return true
}

func resolveK8sAppErrorContext(item *cluster.Cluster, overrideTemplateID uint, overrideJobID uint, overrideAppID string) *k8sAppErrorContext {
	ctx := &k8sAppErrorContext{
		TemplateClusterID: overrideTemplateID,
		JobID:             overrideJobID,
		ApplicationID:     strings.TrimSpace(overrideAppID),
	}
	if item != nil {
		ctx.EphemeralClusterID = item.ID
		if ctx.TemplateClusterID == 0 {
			ctx.TemplateClusterID = resolveK8sAppParentClusterID(item)
		}
		if ctx.TemplateClusterID == 0 {
			ctx.TemplateClusterID = item.ID
		}
		if meta := item.K8sApplicationInstanceInfo(); meta != nil {
			if ctx.ApplicationID == "" {
				ctx.ApplicationID = strings.TrimSpace(meta.ApplicationID)
			}
			if ctx.JobID == 0 && meta.SyncJobInstanceID > 0 {
				ctx.JobID = meta.SyncJobInstanceID
			}
		}
		if ctx.JobID == 0 && item.SourceJobInstanceID != nil && *item.SourceJobInstanceID > 0 {
			ctx.JobID = *item.SourceJobInstanceID
		}
	}
	return ctx
}

func (c *K8sErrorLogCollector) lockForPod(podKey string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.podLocks == nil {
		c.podLocks = make(map[string]*sync.Mutex)
	}
	lock, exists := c.podLocks[podKey]
	if !exists {
		lock = &sync.Mutex{}
		c.podLocks[podKey] = lock
	}
	return lock
}

func (c *K8sErrorLogCollector) hasMemoryCursor(podKey string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cursor := c.cursors[podKey]
	return cursor != nil && !cursor.LastPollAt.IsZero()
}

type k8sPodLogOptionsReader interface {
	ReadK8sPodLogsWithOptions(ctx context.Context, c *cluster.Cluster, podName string, tailLines int64, since *time.Time, options k8s.PodLogOptions) (string, error)
}

func k8sPodHasInitContainerIssue(pod *k8s.PodInfo) bool {
	if pod == nil {
		return false
	}
	for _, status := range pod.InitContainerStatuses {
		if strings.TrimSpace(status.WaitingReason) != "" {
			return true
		}
		if status.Terminated != nil && status.Terminated.ExitCode != 0 {
			return true
		}
		if status.LastTerminated != nil && status.LastTerminated.ExitCode != 0 {
			return true
		}
	}
	return false
}

func k8sPodShouldReadPreviousLogs(pod *k8s.PodInfo) bool {
	if pod == nil {
		return false
	}
	if pod.Restarts > 0 || pod.LastTerminated != nil || pod.Terminated != nil {
		return true
	}
	for _, status := range pod.ContainerStatuses {
		if status.RestartCount > 0 || status.LastTerminated != nil || status.Terminated != nil {
			return true
		}
	}
	return false
}

func readK8sPodLogsWithOptions(accessor cluster.K8sRuntimeAccessor, ctx context.Context, item *cluster.Cluster, pod *k8s.PodInfo, podName string, tailLines int64, since *time.Time) (string, error) {
	optionsReader, ok := accessor.(k8sPodLogOptionsReader)
	if !ok {
		return accessor.ReadK8sPodLogs(ctx, item, podName, tailLines, since)
	}
	options := k8s.PodLogOptions{}
	if pod != nil {
		options.Container = strings.TrimSpace(pod.MainContainerName)
	}
	raw, err := optionsReader.ReadK8sPodLogsWithOptions(ctx, item, podName, tailLines, since, options)
	if !k8sPodShouldReadPreviousLogs(pod) {
		return raw, err
	}
	previousOptions := options
	previousOptions.Previous = true
	previousRaw, previousErr := optionsReader.ReadK8sPodLogsWithOptions(ctx, item, podName, tailLines, since, previousOptions)
	if previousErr == nil && strings.TrimSpace(previousRaw) != "" {
		if strings.TrimSpace(raw) == "" {
			return previousRaw, nil
		}
		return previousRaw + "\n" + raw, nil
	}
	if err != nil && previousErr == nil {
		return previousRaw, nil
	}
	return raw, err
}

func (c *K8sErrorLogCollector) collectPodErrors(
	ctx context.Context,
	item *cluster.Cluster,
	hostID uint,
	namespace string,
	pod *k8s.PodInfo,
	podKey string,
	loc *time.Location,
	appCtx *k8sAppErrorContext,
	immediateCapture bool,
) {
	podLock := c.lockForPod(podKey)
	podLock.Lock()
	defer podLock.Unlock()

	pollNow := c.now().UTC()
	podName := strings.TrimSpace(pod.Name)
	role := normalizeK8sPodRole(pod.Role)
	agentID := k8sPodErrorAgentID(podName)
	installDir := k8sPodErrorInstallDir(namespace)
	targetClusterID := item.ID
	sourceFile := k8sPodErrorSourceFile(namespace, podName)
	if item.IsK8sAppInstance() && appCtx != nil {
		targetClusterID = appCtx.targetClusterID(item.ID)
		sourceFile = k8sAppPodErrorSourceFile(namespace, appCtx.ApplicationID, appCtx.EphemeralClusterID, appCtx.JobID, podName)
	}

	hasMemCursor := c.hasMemoryCursor(podKey)
	sinceTime, dbWatermark, hasDBWatermark := c.resolvePodSinceTime(ctx, podKey, agentID, installDir, role, sourceFile, pollNow)

	var rawLogs string
	var err error
	if immediateCapture && !hasMemCursor && !hasDBWatermark {
		rawLogs, err = readK8sPodLogsWithOptions(c.k8sAccessor, ctx, item, pod, podName, c.tailLines, nil)
	} else {
		rawLogs, err = readK8sPodLogsWithOptions(c.k8sAccessor, ctx, item, pod, podName, c.tailLines, &sinceTime)
		if err == nil && strings.TrimSpace(rawLogs) == "" && (immediateCapture || (item.IsK8sAppInstance() && !hasMemCursor && !hasDBWatermark)) {
			rawLogs, err = readK8sPodLogsWithOptions(c.k8sAccessor, ctx, item, pod, podName, c.tailLines, nil)
		}
	}
	if err != nil {
		logger.WarnF(ctx, "[DiagnosticsK8sCollector] read pod logs failed: cluster_id=%d target_cluster_id=%d pod=%s err=%v", item.ID, targetClusterID, podName, err)
		return
	}

	parsed := parseK8sSeatunnelErrorLogs(rawLogs, loc, pollNow)
	if len(parsed) > c.maxEntriesPerPod && c.maxEntriesPerPod > 0 {
		parsed = parsed[len(parsed)-c.maxEntriesPerPod:]
	}

	occurrenceIndex := make(map[string]int, len(parsed))
	ingestedKeys := make(map[string]time.Time, len(parsed))

	for _, entry := range parsed {
		if entry == nil {
			continue
		}
		if hasDBWatermark && !entry.OccurredAt.After(dbWatermark) {
			continue
		}
		baseHash := k8sErrorEntryHash(entry)
		occurrenceIndex[baseHash]++
		dedupeKey := fmt.Sprintf("%s#%d", baseHash, occurrenceIndex[baseHash])
		if c.isSeen(podKey, dedupeKey) {
			continue
		}

		jobIDValue := entry.JobID
		if jobIDValue == "" && appCtx != nil && appCtx.JobID > 0 {
			jobIDValue = strconv.FormatUint(uint64(appCtx.JobID), 10)
		}
		sourceKind := k8sErrorDefaultSourceKind
		if item.IsK8sAppInstance() {
			sourceKind = k8sAppErrorDefaultSourceKind
		}
		if jobIDValue != "" {
			sourceKind = "job"
		}
		ingestErr := c.service.IngestSeatunnelError(ctx, &IngestSeatunnelErrorRequest{
			ClusterID:  targetClusterID,
			HostID:     hostID,
			PodName:    podName,
			Role:       role,
			InstallDir: installDir,
			SourceFile: sourceFile,
			SourceKind: sourceKind,
			JobID:      jobIDValue,
			OccurredAt: entry.OccurredAt,
			Message:    entry.Summary,
			Evidence:   entry.Evidence,
		})
		if ingestErr != nil {
			logger.WarnF(ctx, "[DiagnosticsK8sCollector] ingest error failed: cluster_id=%d target_cluster_id=%d pod=%s err=%v", item.ID, targetClusterID, podName, ingestErr)
			continue
		}
		ingestedKeys[dedupeKey] = entry.OccurredAt
	}

	c.commitPodCursor(podKey, pollNow, dbWatermark, hasDBWatermark, ingestedKeys)
}

func (c *K8sErrorLogCollector) resolvePodSinceTime(
	ctx context.Context,
	podKey string,
	agentID string,
	installDir string,
	role string,
	sourceFile string,
	pollNow time.Time,
) (time.Time, time.Time, bool) {
	c.mu.Lock()
	cursor := c.cursors[podKey]
	if cursor != nil && !cursor.LastPollAt.IsZero() {
		since := cursor.LastPollAt.Add(-k8sErrorPollOverlapWindow).UTC()
		wm := cursor.DBWatermark
		hasWM := cursor.HasDBWatermark
		c.mu.Unlock()
		return since, wm, hasWM
	}
	c.mu.Unlock()

	if c.service != nil && c.service.repo != nil {
		persisted, err := c.service.repo.GetLogCursor(ctx, agentID, installDir, role, sourceFile)
		if err == nil && persisted != nil && persisted.LastOccurredAt != nil && !persisted.LastOccurredAt.IsZero() {
			wm := persisted.LastOccurredAt.UTC()
			since := wm
			if minLookback := pollNow.Add(-c.initialLookback); since.Before(minLookback) {
				since = minLookback
			}
			return since, wm, true
		}
	}

	return pollNow.Add(-c.initialLookback).UTC(), time.Time{}, false
}

func (c *K8sErrorLogCollector) isSeen(podKey, dedupeKey string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cursor := c.cursors[podKey]
	if cursor == nil || cursor.Seen == nil {
		return false
	}
	_, ok := cursor.Seen[dedupeKey]
	return ok
}

func (c *K8sErrorLogCollector) commitPodCursor(
	podKey string,
	pollNow time.Time,
	dbWatermark time.Time,
	hasDBWatermark bool,
	ingestedKeys map[string]time.Time,
) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cursor := c.cursors[podKey]
	if cursor == nil {
		cursor = &k8sPodLogCursor{
			DBWatermark:    dbWatermark,
			HasDBWatermark: hasDBWatermark,
			Seen:           make(map[string]time.Time),
		}
		c.cursors[podKey] = cursor
	}
	cursor.LastPollAt = pollNow
	for key, seenAt := range ingestedKeys {
		cursor.Seen[key] = seenAt
	}

	cutoff := pollNow.Add(-k8sErrorSeenRetentionWindow)
	for key, seenAt := range cursor.Seen {
		if seenAt.Before(cutoff) {
			delete(cursor.Seen, key)
		}
	}
	if len(cursor.Seen) > k8sErrorSeenMaxEntriesPerPod {
		for key := range cursor.Seen {
			if _, keep := ingestedKeys[key]; !keep {
				delete(cursor.Seen, key)
			}
			if len(cursor.Seen) <= k8sErrorSeenMaxEntriesPerPod {
				break
			}
		}
	}
}

func (c *K8sErrorLogCollector) pruneStaleCursors(activeKeys map[string]struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.cursors {
		if _, ok := activeKeys[key]; !ok {
			delete(c.cursors, key)
			delete(c.podLocks, key)
		}
	}
}

func (c *K8sErrorLogCollector) now() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return timex.Now()
}

func k8sPodCursorKey(clusterID uint, namespace, podName string) string {
	return fmt.Sprintf("%d/%s/%s", clusterID, strings.TrimSpace(namespace), strings.TrimSpace(podName))
}

func k8sPodErrorAgentID(podName string) string {
	trimmed := strings.TrimSpace(podName)
	maxPodLen := 80 - len(k8sErrorAgentPrefix)
	return k8sErrorAgentPrefix + truncateString(trimmed, maxPodLen)
}

func k8sPodErrorInstallDir(namespace string) string {
	trimmed := strings.TrimSpace(namespace)
	if trimmed == "" {
		return k8sErrorDefaultInstallDir
	}
	return truncateString("k8s/"+trimmed, 128)
}

func k8sPodErrorSourceFile(namespace, podName string) string {
	ns := strings.TrimSpace(namespace)
	pod := strings.TrimSpace(podName)
	if ns == "" {
		return truncateString("k8s-pod/"+pod, 255)
	}
	return truncateString(fmt.Sprintf("k8s-pod/%s/%s", ns, pod), 255)
}

func k8sAppPodErrorSourceFile(namespace, appID string, ephemeralClusterID uint, jobID uint, podName string) string {
	parts := []string{"k8s-app"}
	if ns := strings.TrimSpace(namespace); ns != "" {
		parts = append(parts, ns)
	}
	if app := strings.TrimSpace(appID); app != "" {
		parts = append(parts, "app="+app)
	}
	if ephemeralClusterID > 0 {
		parts = append(parts, fmt.Sprintf("cluster=%d", ephemeralClusterID))
	}
	if jobID > 0 {
		parts = append(parts, fmt.Sprintf("job=%d", jobID))
	}
	if pod := strings.TrimSpace(podName); pod != "" {
		parts = append(parts, pod)
	}
	return truncateString(strings.Join(parts, "/"), 255)
}

func k8sErrorEntryHash(entry *k8sParsedErrorEntry) string {
	h := sha256.New()
	h.Write([]byte(strconv.FormatInt(entry.OccurredAt.UTC().UnixMilli(), 10)))
	h.Write([]byte{0})
	h.Write([]byte(entry.Summary))
	h.Write([]byte{0})
	h.Write([]byte(entry.Evidence))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func resolveK8sErrorLogLocation(ctx context.Context, clusterID uint) *time.Location {
	if envTZ := strings.TrimSpace(os.Getenv("STX_SEATUNNEL_TIMEZONE")); envTZ != "" {
		return timex.SeatunnelLocationForCluster(ctx, clusterID)
	}
	return time.UTC
}

func parseK8sSeatunnelErrorLogs(raw string, loc *time.Location, fallbackNow time.Time) []*k8sParsedErrorEntry {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if loc == nil {
		loc = time.UTC
	}
	if fallbackNow.IsZero() {
		fallbackNow = time.Now().UTC()
	}

	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	entries := make([]*k8sParsedErrorEntry, 0)
	var current *k8sErrorEntryBuilder

	flush := func() {
		if current == nil {
			return
		}
		if built := current.build(fallbackNow); built != nil {
			entries = append(entries, built)
		}
		current = nil
	}

	for _, line := range lines {
		trimmedRight := strings.TrimRight(line, "\r\n")
		if header := parseK8sLogHeader(trimmedRight, loc, fallbackNow); header != nil {
			if current != nil && shouldMergeK8sErrorHeader(current, header) {
				current.appendHeaderLine(trimmedRight, header)
				continue
			}
			flush()
			if header.Level == "ERROR" || header.Level == "FATAL" {
				current = &k8sErrorEntryBuilder{
					OccurredAt:  header.Timestamp,
					Summary:     header.Message,
					Lines:       []string{trimmedRight},
					ExecutionID: header.ExecutionID,
					LoggerName:  header.LoggerName,
					ThreadName:  header.ThreadName,
				}
			}
			continue
		}

		if current != nil {
			current.Lines = append(current.Lines, trimmedRight)
			continue
		}

		if isStandaloneJVMErrorLine(trimmedRight) {
			current = &k8sErrorEntryBuilder{
				OccurredAt: fallbackNow.UTC(),
				Summary:    strings.TrimSpace(trimmedRight),
				Lines:      []string{trimmedRight},
			}
		}
	}
	flush()
	return entries
}

func parseK8sLogHeader(line string, loc *time.Location, fallbackNow time.Time) *k8sLogHeader {
	matches := k8sLogHeaderPattern.FindStringSubmatch(strings.TrimSpace(line))
	if len(matches) != 5 {
		return nil
	}
	ts := parseK8sLogTimestamp(matches[2], loc, fallbackNow)
	message, loggerName, threadName := extractK8sLogMessage(strings.TrimSpace(matches[4]))
	if message == "" {
		message = strings.TrimSpace(line)
	}
	return &k8sLogHeader{
		Timestamp:   ts,
		Level:       strings.TrimSpace(matches[3]),
		Message:     message,
		ExecutionID: strings.TrimSpace(matches[1]),
		LoggerName:  loggerName,
		ThreadName:  threadName,
	}
}

func extractK8sLogMessage(value string) (message, loggerName, threadName string) {
	rest := strings.TrimSpace(value)
	segments := make([]string, 0, 2)
	for len(segments) < 2 && strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end <= 0 {
			break
		}
		segments = append(segments, strings.TrimSpace(rest[1:end]))
		rest = strings.TrimSpace(rest[end+1:])
	}
	rest = strings.TrimSpace(strings.TrimPrefix(rest, "-"))
	rest = strings.TrimSpace(rest)
	if rest == "" {
		rest = strings.TrimSpace(value)
	}
	if len(segments) > 0 {
		loggerName = segments[0]
	}
	if len(segments) > 1 {
		threadName = segments[1]
	}
	return rest, loggerName, threadName
}

func parseK8sLogTimestamp(value string, loc *time.Location, fallbackNow time.Time) time.Time {
	layouts := []string{
		"2006-01-02 15:04:05,000",
		"2006-01-02 15:04:05.000",
		"2006-01-02T15:04:05,000",
		"2006-01-02T15:04:05.000",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	}
	trimmed := strings.TrimSpace(value)
	for _, layout := range layouts {
		if parsed, err := time.ParseInLocation(layout, trimmed, loc); err == nil {
			return parsed.UTC()
		}
	}
	return fallbackNow.UTC()
}

func shouldMergeK8sErrorHeader(current *k8sErrorEntryBuilder, next *k8sLogHeader) bool {
	if current == nil || next == nil {
		return false
	}
	if next.Level != "ERROR" && next.Level != "FATAL" {
		return false
	}
	if !isK8sSeatunnelContinuationHeader(next.Message) {
		return false
	}
	if current.ExecutionID != strings.TrimSpace(next.ExecutionID) {
		return false
	}
	if current.LoggerName != strings.TrimSpace(next.LoggerName) {
		return false
	}
	if current.ThreadName != strings.TrimSpace(next.ThreadName) {
		return false
	}
	if current.OccurredAt.IsZero() || next.Timestamp.IsZero() {
		return true
	}
	delta := next.Timestamp.Sub(current.OccurredAt)
	if delta < 0 {
		delta = -delta
	}
	return delta <= k8sErrorBlockMergeWindow
}

func isK8sSeatunnelContinuationHeader(message string) bool {
	normalized := strings.ToLower(strings.TrimSpace(normalizeK8sCollectorMessageLine(message)))
	if normalized == "" {
		return true
	}
	return normalized == "fatal error" ||
		normalized == "fatal error," ||
		normalized == "please submit bug report in https://github.com/apache/seatunnel/issues" ||
		strings.HasPrefix(normalized, "reason:") ||
		strings.HasPrefix(normalized, "exception stacktrace:") ||
		strings.HasPrefix(normalized, "caused by:")
}

func isStandaloneJVMErrorLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "at ") || strings.HasPrefix(trimmed, "...") {
		return false
	}
	if strings.HasPrefix(trimmed, "Exception in thread ") {
		return true
	}
	if strings.Contains(trimmed, "OutOfMemoryError") || strings.Contains(trimmed, "StackOverflowError") {
		return k8sStandaloneJVMErrorPattern.MatchString(trimmed)
	}
	return false
}

func normalizeK8sCollectorMessageLine(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	if k8sHeaderOnlyMessagePattern.MatchString(trimmed) {
		return ""
	}
	if header := parseK8sLogHeader(trimmed, time.UTC, time.Time{}); header != nil {
		trimmed = strings.TrimSpace(header.Message)
		if k8sHeaderOnlyMessagePattern.MatchString(trimmed) {
			return ""
		}
	}
	return strings.TrimSpace(trimmed)
}

func summarizeK8sCollectorLine(value string) string {
	line := strings.TrimSpace(normalizeK8sCollectorMessageLine(value))
	if line == "" {
		return ""
	}
	for _, prefix := range []string{"Caused by:", "Exception StackTrace:", "Reason:"} {
		if strings.HasPrefix(line, prefix) {
			line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			break
		}
	}
	return strings.TrimSpace(line)
}

func k8sCollectorSummaryPriority(value string) int {
	normalized := strings.ToLower(strings.TrimSpace(normalizeK8sCollectorMessageLine(value)))
	switch {
	case normalized == "":
		return 0
	case strings.HasPrefix(normalized, "caused by:"):
		return 5
	case strings.HasPrefix(normalized, "exception stacktrace:"):
		return 4
	case strings.HasPrefix(normalized, "reason:"):
		return 3
	case normalized == "fatal error" || normalized == "fatal error,":
		return 1
	case normalized == "please submit bug report in https://github.com/apache/seatunnel/issues":
		return 1
	default:
		return 2
	}
}

func chooseK8sCollectorSummary(current string, candidates ...string) string {
	best := strings.TrimSpace(summarizeK8sCollectorLine(current))
	bestPriority := k8sCollectorSummaryPriority(current)
	for _, candidate := range candidates {
		priority := k8sCollectorSummaryPriority(candidate)
		if priority < bestPriority {
			continue
		}
		line := strings.TrimSpace(summarizeK8sCollectorLine(candidate))
		if line == "" {
			continue
		}
		if priority > bestPriority || best == "" {
			best = line
			bestPriority = priority
		}
	}
	if best != "" {
		return best
	}
	for _, candidate := range candidates {
		if trimmed := strings.TrimSpace(summarizeK8sCollectorLine(candidate)); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (b *k8sErrorEntryBuilder) appendHeaderLine(rawLine string, header *k8sLogHeader) {
	if b == nil {
		return
	}
	b.Lines = append(b.Lines, rawLine)
	if header == nil {
		return
	}
	if better := chooseK8sCollectorSummary(b.Summary, header.Message); better != "" {
		b.Summary = better
	}
}

func (b *k8sErrorEntryBuilder) build(fallbackNow time.Time) *k8sParsedErrorEntry {
	if b == nil || len(b.Lines) == 0 {
		return nil
	}
	evidence := strings.TrimSpace(strings.Join(b.Lines, "\n"))
	if evidence == "" {
		return nil
	}
	evidence = truncateString(evidence, maxErrorEvidenceLength)

	summary := chooseK8sCollectorSummary(b.Summary, b.Lines...)
	if summary == "" {
		summary = evidence
	}
	summary = truncateString(summary, 512)

	occurredAt := b.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = fallbackNow
	}

	jobID := extractK8sLogJobID(b.ExecutionID, summary, evidence)
	return &k8sParsedErrorEntry{
		OccurredAt:  occurredAt.UTC(),
		Summary:     summary,
		Evidence:    evidence,
		JobID:       jobID,
		ExecutionID: b.ExecutionID,
		LoggerName:  b.LoggerName,
		ThreadName:  b.ThreadName,
	}
}

func extractK8sLogJobID(executionID, summary, evidence string) string {
	trimmedExec := strings.TrimSpace(executionID)
	if k8sNumericIDPattern.MatchString(trimmedExec) {
		return trimmedExec
	}
	for _, text := range []string{summary, evidence} {
		if matches := k8sMessageJobIDPattern.FindStringSubmatch(text); len(matches) == 2 {
			return strings.TrimSpace(matches[1])
		}
	}
	return ""
}
