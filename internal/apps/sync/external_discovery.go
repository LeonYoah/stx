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
	"strings"
	stdsync "sync"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
)

const (
	defaultExternalDiscoveryInterval   = 60 * time.Second
	defaultExternalDiscoveryMaxPerPass = 200
)

type ClusterDiscoveryProvider interface {
	ListExternalDiscoveryClusterIDs(ctx context.Context) ([]uint, error)
}

func (s *Service) SetClusterDiscoveryProvider(provider ClusterDiscoveryProvider) {
	s.clusterDiscoveryProvider = provider
}

type externalDiscoveryState struct {
	mu        stdsync.Mutex
	lastRun   map[uint]time.Time
	wake      map[uint]bool
	firstSeen map[uint]map[string]time.Time
	inflight  map[string]int
}

func externalDiscoveryGloballyEnabled() bool {
	if config.Config == nil || config.Config.Sync.ExternalJobDiscoveryEnabled == nil {
		return true
	}
	return *config.Config.Sync.ExternalJobDiscoveryEnabled
}

func externalDiscoveryInterval() time.Duration {
	if config.Config == nil || config.Config.Sync.ExternalJobDiscoveryIntervalSeconds <= 0 {
		return defaultExternalDiscoveryInterval
	}
	return time.Duration(config.Config.Sync.ExternalJobDiscoveryIntervalSeconds) * time.Second
}

func externalDiscoveryMaxPerPass() int {
	if config.Config == nil || config.Config.Sync.ExternalJobDiscoveryMaxNewPerRound <= 0 {
		return defaultExternalDiscoveryMaxPerPass
	}
	return config.Config.Sync.ExternalJobDiscoveryMaxNewPerRound
}

func (s *Service) externalDiscoveryClusters(ctx context.Context) map[uint]bool {
	out := map[uint]bool{}
	if s == nil || s.clusterDiscoveryProvider == nil || !externalDiscoveryGloballyEnabled() {
		return out
	}
	ids, err := s.clusterDiscoveryProvider.ListExternalDiscoveryClusterIDs(ctx)
	if err != nil {
		logger.WarnF(ctx, "[Sync] list external discovery clusters failed: %v", err)
		return out
	}
	for _, id := range ids {
		if id > 0 {
			out[id] = true
		}
	}
	return out
}

func (s *Service) externalDiscoveryDue(clusterID uint, now time.Time) bool {
	state := &s.external
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.wake[clusterID] || len(state.firstSeen[clusterID]) > 0 {
		return true
	}
	last, ok := state.lastRun[clusterID]
	return !ok || now.Sub(last) >= externalDiscoveryInterval()
}

func (s *Service) markExternalDiscoveryRun(clusterID uint, now time.Time) {
	state := &s.external
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.lastRun == nil {
		state.lastRun = map[uint]time.Time{}
	}
	state.lastRun[clusterID] = now
	delete(state.wake, clusterID)
}

func (s *Service) requestExternalDiscovery(clusterID uint) {
	if s == nil || clusterID == 0 || s.clusterDiscoveryProvider == nil || !externalDiscoveryGloballyEnabled() {
		return
	}
	state := &s.external
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.wake == nil {
		state.wake = map[uint]bool{}
	}
	state.wake[clusterID] = true
}

func (s *Service) trackInflightSubmit(jobID string) func() {
	jobID = strings.TrimSpace(jobID)
	if s == nil || jobID == "" {
		return func() {}
	}
	state := &s.external
	state.mu.Lock()
	if state.inflight == nil {
		state.inflight = map[string]int{}
	}
	state.inflight[jobID]++
	state.mu.Unlock()
	return func() {
		state.mu.Lock()
		defer state.mu.Unlock()
		if state.inflight[jobID] <= 1 {
			delete(state.inflight, jobID)
			return
		}
		state.inflight[jobID]--
	}
}

func (s *Service) discoverExternalJobs(ctx context.Context, clusterID uint, endpoint *EngineEndpoint, running, finished []*EngineJobListItem) error {
	if clusterID == 0 || s.repo == nil {
		return nil
	}
	type candidate struct {
		item    *EngineJobListItem
		running bool
	}
	var (
		candidates []candidate
		ids        []string
	)
	seen := map[string]struct{}{}
	collect := func(items []*EngineJobListItem, isRunning bool) {
		for _, item := range items {
			if item == nil {
				continue
			}
			id := strings.TrimSpace(item.JobID)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			candidates = append(candidates, candidate{item: item, running: isRunning})
			ids = append(ids, id)
		}
	}
	collect(running, true)
	collect(finished, false)
	if len(ids) == 0 {
		s.resetExternalFirstSeen(clusterID, nil)
		return nil
	}
	existing, err := s.repo.ExistingEngineJobIDs(ctx, clusterID, ids)
	if err != nil {
		return err
	}
	now := time.Now()
	timeout := globalSubmitTimeout()
	state := &s.external
	state.mu.Lock()
	previous := state.firstSeen[clusterID]
	nextSeen := map[string]time.Time{}
	var eligible []candidate
	for _, c := range candidates {
		id := strings.TrimSpace(c.item.JobID)
		if _, ok := existing[id]; ok {
			continue
		}
		if state.inflight[id] > 0 {
			continue
		}
		first, sawBefore := previous[id]
		if !sawBefore {
			first = now
		}
		nextSeen[id] = first
		old := false
		if created := parseEngineJobTime(ctx, c.item.CreateTime, clusterID); created != nil && now.Sub(*created) >= timeout {
			old = true
		}
		if sawBefore || old {
			eligible = append(eligible, c)
		}
	}
	if state.firstSeen == nil {
		state.firstSeen = map[uint]map[string]time.Time{}
	}
	state.firstSeen[clusterID] = nextSeen
	state.mu.Unlock()

	limit := externalDiscoveryMaxPerPass()
	imported := 0
	for _, c := range eligible {
		if imported >= limit {
			break
		}
		if _, err := s.importExternalJob(ctx, clusterID, endpoint, c.item); err != nil {
			logger.WarnF(ctx, "[Sync] import external job failed: cluster=%d engine_job_id=%s err=%v", clusterID, c.item.JobID, err)
			continue
		}
		imported++
		state.mu.Lock()
		delete(state.firstSeen[clusterID], strings.TrimSpace(c.item.JobID))
		state.mu.Unlock()
	}
	if imported > 0 {
		logger.InfoF(ctx, "[Sync] imported external jobs: cluster=%d count=%d", clusterID, imported)
	}
	return nil
}

func (s *Service) resetExternalFirstSeen(clusterID uint, seen map[string]time.Time) {
	state := &s.external
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.firstSeen == nil {
		state.firstSeen = map[uint]map[string]time.Time{}
	}
	state.firstSeen[clusterID] = seen
}

func (s *Service) importExternalJob(ctx context.Context, clusterID uint, endpoint *EngineEndpoint, item *EngineJobListItem) (*JobInstance, error) {
	engineJobID := strings.TrimSpace(item.JobID)
	mode := externalJobMode(item.JobDag)
	spec := JSONMap{
		"source":         string(JobSourceExternal),
		"trigger_source": string(JobSourceExternal),
		"cluster_id":     clusterID,
		"job_name":       strings.TrimSpace(item.JobName),
		"mode":           mode,
	}
	if endpoint != nil {
		spec["engine_api_mode"] = defaultString(endpoint.APIMode, "v2")
		if endpoint.BaseURL != "" {
			spec["engine_base_url"] = endpoint.BaseURL
		}
		if endpoint.LegacyURL != "" {
			spec["engine_legacy_base_url"] = endpoint.LegacyURL
		}
		if endpoint.ContextPath != "" {
			spec["engine_context_path"] = endpoint.ContextPath
		}
	}
	startedAt := parseEngineJobTime(ctx, item.CreateTime, clusterID)
	if startedAt == nil {
		now := time.Now().UTC()
		startedAt = &now
	}
	instance := &JobInstance{
		Source:      JobSourceExternal,
		RunType:     RunTypeExternal,
		EngineJobID: engineJobID,
		ClusterID:   clusterID,
		JobMode:     mode,
		Status:      JobStatusPending,
		SubmitSpec:  spec,
		StartedAt:   startedAt,
	}
	if err := s.repo.CreateJobInstance(ctx, instance); err != nil {
		return nil, err
	}
	if err := s.repo.BackfillEngineEventJobInstanceID(ctx, clusterID, engineJobID, instance.ID); err != nil {
		logger.WarnF(ctx, "[Sync] backfill external job events failed: cluster=%d job=%d err=%v", clusterID, instance.ID, err)
	}
	return s.applyEngineJobInfoUpdate(ctx, instance, engineListItemToInfo(item))
}

func externalJobMode(jobDag map[string]interface{}) string {
	if len(jobDag) == 0 {
		return ""
	}
	var env map[string]interface{}
	switch raw := jobDag["envOptions"].(type) {
	case map[string]interface{}:
		env = raw
	case JSONMap:
		env = map[string]interface{}(raw)
	}
	if raw, ok := env["job.mode"]; ok {
		if mode := normalizeJobMode(fmt.Sprint(raw)); mode != "" {
			return mode
		}
	}
	return string(TaskModeBatch)
}
