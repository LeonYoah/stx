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

import {BaseService} from '../core/base.service';

export interface HomeAttentionItem {
  kind: 'job_failed' | 'cdc_delay' | 'backpressure' | 'alert';
  severity: 'critical' | 'warning';
  title: string;
  detail?: string;
  value?: number;
  job_id?: number;
  task_id?: number;
  cluster_id?: string;
  cluster_environment?: string;
  alert_id?: string;
  at: string;
  viewable: boolean;
}

export interface HomeJobSummary {
  running: number;
  running_streaming: number;
  running_batch: number;
  failed_24h: number;
  failed_prev_24h: number;
  write_qps: number;
  read_qps: number;
  max_cdc_delay_seconds?: number;
  max_cdc_job_id?: number;
  max_cdc_task_id?: number;
  max_cdc_job_name?: string;
  cdc_threshold_seconds: number;
  trend_source: 'prometheus' | 'none';
  trend_reason?: string;
  write_trend: [number, number][];
  cdc_trend: [number, number][];
  attention: HomeAttentionItem[];
}

export interface HomeSummary {
  generated_at: string;
  cluster_id?: number;
  environment?: string;
  jobs: HomeJobSummary | null;
  clusters: {
    total: number;
    healthy: number;
    degraded: number;
    unhealthy: number;
    nodes_online: number;
    nodes_total: number;
  };
  alerts: {active: number; critical: number};
  attention: HomeAttentionItem[];
  partial_errors?: string[];
}

export interface HomeClusterCard {
  id: number;
  name: string;
  environment?: string;
  version: string;
  infra_type?: string;
  health_status: 'healthy' | 'degraded' | 'unhealthy' | 'unknown' | string;
  nodes_online: number;
  nodes_total: number;
  running_jobs: number;
  active_alerts: number;
  critical_alerts: number;
  max_heap_percent?: number;
  endpoints_down?: number;
}

export interface ScrapeFailure {
  kind: 'http' | 'hazelcast';
  url: string;
  code: string;
  status_code?: number;
}

export interface NodeScrapeStatus {
  kind: 'http' | 'hazelcast';
  url: string;
  state: 'up' | 'down';
  last_scrape_at: string;
  last_success_at?: string;
  switched_from?: ScrapeFailure;
  failures?: ScrapeFailure[];
}

export interface HomeClusterNode {
  latest_scrape?: NodeScrapeStatus;
  cluster_id: number;
  cluster_name: string;
  node_id: number;
  instance: string;
  role: string;
  status: string;
  agent_online: boolean;
  master?: boolean;
  scrape_up?: boolean;
  node_active?: boolean;
  heap_percent?: number;
  heap_used_bytes?: number;
  heap_max_bytes?: number;
  container_mem_bytes?: number;
  container_mem_limit_bytes?: number;
  cpu_cores?: number;
  threads?: number;
  fd_percent?: number;
  uptime_seconds?: number;
}

export interface HomeClusterSignals {
  clusters_safe: number;
  clusters_total: number;
  deadlocked_threads?: number;
  fd_percent_max?: number;
  pool_reject_rate?: number;
  hz_queue_util_max?: number;
  endpoints_down: number;
}

export interface HomeDashboardSeries {
  key:
    | 'availability'
    | 'heap'
    | 'heap_used_bytes'
    | 'heap_max_bytes'
    | 'container_mem'
    | 'container_mem_bytes'
    | 'container_mem_limit_bytes'
    | 'cpu'
    | 'gc'
    | 'job_state'
    | string;
  label: string;
  cluster_id?: number;
  points: [number, number][];
}

export interface HomeClusterDashboard {
  source: 'prometheus' | 'none';
  reason?: string;
  environment?: string;
  range: string;
  start_ms: number;
  end_ms: number;
  step_seconds: number;
  cell_seconds: number;
  clusters: HomeClusterCard[];
  nodes: HomeClusterNode[];
  signals: HomeClusterSignals | null;
  series: HomeDashboardSeries[];
  partial_errors?: string[];
}

export interface HomeJobRank {
  job_id: number;
  task_id?: number;
  cluster_id?: number;
  cluster_environment?: string;
  name: string;
  value: number;
  viewable: boolean;
  max_seconds?: number;
  failures?: number;
  kind?: 'busy' | 'backpressure';
  vertex?: string;
}

export interface HomeJobDashboard {
  source: 'prometheus' | 'none';
  reason?: string;
  environment?: string;
  range: string;
  start_ms: number;
  end_ms: number;
  step_seconds: number;
  window_seconds: number;
  throughput: {
    key: 'read' | 'write' | 'read_bytes' | 'write_bytes';
    points: [number, number][];
  }[];
  annotations: {
    ts_ms: number;
    kind: 'job_failed' | 'job_recovered' | 'schema_change';
    title: string;
    job_id?: number;
    task_id?: number;
    viewable: boolean;
  }[];
  top_write: HomeJobRank[];
  top_cdc: HomeJobRank[];
  flow: {source: string; sink: string; value: number}[];
  checkpoints: HomeJobRank[];
  hotspots: HomeJobRank[];
  calendar: {
    weeks: number;
    end_date: string;
    runs: number[][];
    failed: number[][];
  } | null;
  partial_errors?: string[];
}

export interface HomeVolumeCounts {
  read_rows: number;
  write_rows: number;
  read_bytes: number;
  write_bytes: number;
}

export interface HomeVolumeTotals {
  window: HomeVolumeCounts;
  today: HomeVolumeCounts;
  month: HomeVolumeCounts;
  today_start_ms: number;
  month_start_ms: number;
}

export interface HomeVolumeBucket {
  start_ms: number;
  end_ms: number;
  label: string;
  partial: boolean;
  no_data?: boolean;
}

export interface HomeVolumeSeries {
  metric: 'read_rows' | 'write_rows' | 'read_bytes' | 'write_bytes' | string;
  group_id: string;
  totals: number[];
}

export interface HomeVolume {
  oldest_sample_ms: number;
  source: 'prometheus' | 'none';
  reason?: string;
  environment?: string;
  range: string;
  start_ms: number;
  end_ms: number;
  granularity?: 'quarter_hour' | 'hour' | 'day' | 'week' | 'month';
  split: 'none' | 'cluster' | 'task';
  totals: HomeVolumeTotals | null;
  buckets: HomeVolumeBucket[];
  series: HomeVolumeSeries[];
  groups?: Record<string, string>;
  partial_errors?: string[];
}

export interface HomeDetailSeries {
  instance: string;
  label: string;
  points: [number, number][];
}

export interface HomeDetailPanel {
  key: string;
  unit: 'bytes' | 'percent' | 'count' | 'per_second' | 'ms' | string;
  reference?: number;
  series: HomeDetailSeries[];
}

export interface HomeDetailEvent {
  ts_ms: number;
  kind: 'node_restart' | 'members_change' | string;
  label: string;
}

export interface HomeClusterDetail {
  source: 'prometheus' | 'none';
  reason?: string;
  environment?: string;
  range: string;
  start_ms: number;
  end_ms: number;
  step_seconds: number;
  group: 'jvm' | 'gc' | 'sched' | 'store' | 'proc' | string;
  panels: HomeDetailPanel[];
  events: HomeDetailEvent[];
  partial_errors?: string[];
}

export interface HomeHostEntry {
  id: number;
  name: string;
  environment?: string;
  ip: string;
  host_type: string;
  status?: string;
  is_online?: boolean;
  k8s_api_url?: string;
  agent_status: string;
  cpu_cores: number;
  total_memory_bytes: number;
  last_heartbeat_ms?: number;
  boot_time_ms?: number;
  metrics_supported: boolean;
  panels: HomeDetailPanel[];
}

export interface HomeHostDashboard {
  source: string;
  reason?: string;
  environment?: string;
  range: string;
  step_seconds: number;
  start_ms: number;
  end_ms: number;
  cluster_id?: number;
  hosts: HomeHostEntry[];
  partial_errors?: string[];
}

export class HomeService extends BaseService {
  protected static readonly basePath = '/dashboard/home';

  static async getClusters(params?: {
    cluster_id?: number;
    environment?: string;
    range?: string;
    start?: number;
    end?: number;
  }): Promise<HomeClusterDashboard> {
    const data = await this.get<HomeClusterDashboard>('/clusters', params);
    return {
      ...data,
      clusters: data?.clusters ?? [],
      nodes: data?.nodes ?? [],
      series: (data?.series ?? []).map((item) => ({
        ...item,
        points: item.points ?? [],
      })),
      signals: data?.signals ?? null,
    };
  }

  static async getJobs(params?: {
    cluster_id?: number;
    environment?: string;
    range?: string;
    start?: number;
    end?: number;
  }): Promise<HomeJobDashboard> {
    const data = await this.get<HomeJobDashboard>('/jobs', params);
    return {
      ...data,
      throughput: (data?.throughput ?? []).map((item) => ({
        ...item,
        points: item.points ?? [],
      })),
      annotations: data?.annotations ?? [],
      top_write: data?.top_write ?? [],
      top_cdc: data?.top_cdc ?? [],
      flow: data?.flow ?? [],
      checkpoints: data?.checkpoints ?? [],
      hotspots: data?.hotspots ?? [],
      calendar: data?.calendar ?? null,
    };
  }

  static async getVolume(params?: {
    cluster_id?: number;
    environment?: string;
    range?: string;
    start?: number;
    end?: number;
    granularity?: 'auto' | 'quarter_hour' | 'hour' | 'day' | 'week' | 'month';
    split?: 'none' | 'cluster' | 'task';
  }): Promise<HomeVolume> {
    const data = await this.get<HomeVolume>('/volume', params);
    return {
      ...data,
      buckets: data?.buckets ?? [],
      series: (data?.series ?? []).map((item) => ({
        ...item,
        totals: item.totals ?? [],
      })),
      groups: data?.groups ?? {},
      totals: data?.totals ?? null,
      partial_errors: data?.partial_errors ?? [],
    };
  }

  static async getClustersDetail(params: {
    cluster_id?: number;
    environment?: string;
    range?: string;
    start?: number;
    end?: number;
    group: 'jvm' | 'gc' | 'sched' | 'store' | 'proc';
  }): Promise<HomeClusterDetail> {
    const data = await this.get<HomeClusterDetail>('/clusters/detail', params);
    return {
      ...data,
      panels: (data?.panels ?? []).map((item) => ({
        ...item,
        series: (item.series ?? []).map((entry) => ({
          ...entry,
          points: entry.points ?? [],
        })),
      })),
      events: data?.events ?? [],
      partial_errors: data?.partial_errors ?? [],
    };
  }

  static async getHosts(params?: {
    cluster_id?: number;
    environment?: string;
    range?: string;
    start?: number;
    end?: number;
  }): Promise<HomeHostDashboard> {
    const data = await this.get<HomeHostDashboard>('/hosts', params);
    return {
      ...data,
      hosts: (data?.hosts ?? []).map((item) => ({
        ...item,
        panels: (item.panels ?? []).map((panel) => ({
          ...panel,
          series: (panel.series ?? []).map((entry) => ({
            ...entry,
            points: entry.points ?? [],
          })),
        })),
      })),
      partial_errors: data?.partial_errors ?? [],
    };
  }

  static async getSummary(params?: {
    cluster_id?: number;
    environment?: string;
  }): Promise<HomeSummary> {
    const data = await this.get<HomeSummary>('/summary', params);
    return {
      ...data,
      attention: data?.attention ?? [],
      jobs: data?.jobs
        ? {
            ...data.jobs,
            write_trend: data.jobs.write_trend ?? [],
            cdc_trend: data.jobs.cdc_trend ?? [],
            attention: data.jobs.attention ?? [],
          }
        : null,
    };
  }
}
