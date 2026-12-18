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

export type PartialErrorKey =
  | 'calendar'
  | 'annotations'
  | 'read'
  | 'write'
  | 'read_bytes'
  | 'write_bytes'
  | 'written'
  | 'cdc'
  | 'ckpt_duration'
  | 'ckpt_failed'
  | 'busy'
  | 'backpressure'
  | 'jobs'
  | 'clusters'
  | 'alerts'
  | 'nodes'
  | 'health'
  | 'heap'
  | 'memory'
  | 'cpu'
  | 'gc'
  | 'job_state'
  | 'threads'
  | 'fds'
  | 'network'
  | 'disk'
  | 'pods'
  | 'engine_ops'
  | 'events'
  | 'volume'
  | 'partial';

const PARTIAL_ERROR_KEYS: Record<string, PartialErrorKey> = {
  calendar: 'calendar',
  annotations: 'annotations',
  read: 'read',
  write: 'write',
  read_bytes: 'read_bytes',
  write_bytes: 'write_bytes',
  written: 'written',
  cdc: 'cdc',
  ckpt_duration: 'ckpt_duration',
  ckpt_failed: 'ckpt_failed',
  busy: 'busy',
  backpressure: 'backpressure',
  jobs: 'jobs',
  clusters: 'clusters',
  cluster_info: 'clusters',
  cluster_safe: 'clusters',
  hz_util: 'clusters',
  alerts: 'alerts',
  nodes: 'nodes',
  up_range: 'nodes',
  state_range: 'nodes',
  up_now: 'nodes',
  state_now: 'nodes',
  uptime_now: 'nodes',
  members: 'nodes',
  health: 'health',
  heap: 'heap',
  heap_used_bytes: 'heap',
  heap_max_bytes: 'heap',
  heap_now: 'heap',
  heap_used_now: 'heap',
  heap_max_now: 'heap',
  heap_all: 'heap',
  heap_pools: 'heap',
  nonheap: 'heap',
  buffer: 'heap',
  offheap: 'heap',
  memory: 'memory',
  container_mem: 'memory',
  container_mem_bytes: 'memory',
  container_mem_limit_bytes: 'memory',
  container_mem_used_now: 'memory',
  container_mem_limit_now: 'memory',
  app_peak_mem: 'memory',
  cpu: 'cpu',
  cpu_now: 'cpu',
  load: 'cpu',
  gc: 'gc',
  gc_rate: 'gc',
  gc_pause: 'gc',
  job_state: 'job_state',
  threads: 'threads',
  threads_now: 'threads',
  thread_states: 'threads',
  deadlocked: 'threads',
  pool: 'threads',
  reject: 'threads',
  fds: 'fds',
  fd_now: 'fds',
  net: 'network',
  tcp: 'network',
  disk_io: 'disk',
  disk_util: 'disk',
  fs_used: 'disk',
  fs_inodes: 'disk',
  active_pods: 'pods',
  node_pressure: 'pods',
  op_latency: 'engine_ops',
  hz_queue: 'engine_ops',
  partitions: 'engine_ops',
  store_owned: 'engine_ops',
  store_backup: 'engine_ops',
  store_heap: 'engine_ops',
  classes: 'engine_ops',
  class_load_rate: 'engine_ops',
  event_restart: 'events',
  event_members: 'events',
  totals: 'volume',
};

function resolvePartialErrorKey(raw: string): PartialErrorKey {
  const key = raw.trim();
  if (key in PARTIAL_ERROR_KEYS) {
    return PARTIAL_ERROR_KEYS[key];
  }
  if (key.startsWith('bucket_') || key.startsWith('buckets_')) {
    return 'volume';
  }
  return 'partial';
}

export function formatPartialErrorKeys(keys: string[]): PartialErrorKey[] {
  const seen = new Set<PartialErrorKey>();
  const out: PartialErrorKey[] = [];
  for (const raw of keys) {
    const mapped = resolvePartialErrorKey(raw);
    if (!seen.has(mapped)) {
      seen.add(mapped);
      out.push(mapped);
    }
  }
  return out;
}
