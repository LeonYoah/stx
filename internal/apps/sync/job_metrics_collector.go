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
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/config"
)

const (
	jobObsCollectorInterval       = 60 * time.Second
	jobObsCollectorWindowMs int64 = 180000
)

func (s *Service) StartJobObservabilityCollector(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(jobObsCollectorInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.collectJobObservabilityMetrics(withActiveJobSnapshot(ctx))
			}
		}
	}()
}

func (s *Service) collectJobObservabilityMetrics(ctx context.Context) {
	if config.Config == nil || !config.Config.Observability.Enabled {
		return
	}
	if s.repo == nil || s.engineClient == nil {
		return
	}
	jobs, err := s.listActiveJobInstances(ctx, 500)
	if err != nil || len(jobs) == 0 {
		return
	}
	exporter := getJobPrometheusExporter()
	for _, job := range jobs {
		if job == nil || job.ExternalNextID != nil || job.ExternalRunPending || !isRealtimeObservableStatus(job.Status) {
			continue
		}
		s.collectOneJobCheckpoint(ctx, job, exporter)
		if jobHasEngineObservability(job) {
			s.collectOneJobRealtime(ctx, job, exporter)
		}
	}
}

func (s *Service) collectOneJobCheckpoint(ctx context.Context, job *JobInstance, exporter *jobPrometheusExporter) {
	if job == nil || exporter == nil || s.engineClient == nil {
		return
	}
	if strings.TrimSpace(job.EngineJobID) == "" {
		return
	}
	endpoint := s.resolveJobRuntimeEndpoint(ctx, job)
	if endpoint == nil || isEngineEndpointV1(endpoint) {
		return
	}
	overview, err := s.engineClient.GetJobCheckpointOverview(ctx, endpoint, job.EngineJobID)
	if err != nil || overview == nil {
		return
	}
	var latestDur float64 = -1
	var failedTotal float64
	var latestTs int64
	for _, pipe := range overview.Pipelines {
		if pipe == nil {
			continue
		}
		if pipe.Counts != nil {
			failedTotal += float64(pipe.Counts["FAILED"] + pipe.Counts["failed"] + pipe.Counts["Failed"])
		}
		if cp := pipe.LatestCompleted; cp != nil {
			if cp.CompletedTimestamp >= latestTs {
				latestTs = cp.CompletedTimestamp
				latestDur = float64(cp.DurationMillis) / 1000.0
			}
		}
		if cp := pipe.LatestFailed; cp != nil {
			if pipe.Counts == nil {
				failedTotal++
			}
		}
	}
	exporter.observeCheckpoint(job, latestDur, failedTotal)
}

func (s *Service) collectOneJobRealtime(ctx context.Context, job *JobInstance, exporter *jobPrometheusExporter) {
	if job == nil || exporter == nil {
		return
	}
	result, err := s.getJobRealtime(ctx, job, jobObsCollectorWindowMs)
	if err != nil || result == nil || !result.Available {
		return
	}
	exporter.observeRealtime(job, result.Vertices, result.Edges)
}
