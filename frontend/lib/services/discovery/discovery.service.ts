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


import apiClient from '../core/api-client';

export interface ConfigCheck {
  status: 'ok' | 'warning' | 'missing' | 'unreadable';
  config_file: string;
  missing_keys: string[];
  disabled_keys?: string[];
  warning_keys?: string[];
  suggested_yaml: string;
  impact: string[];
  config_map?: string;
  config_key?: string;
  command?: string;
}

export interface DiscoveredProcess {
  config_checks?: ConfigCheck[];
  java_home?: string;
  pid: number;
  role: string;
  install_dir: string;
  version: string;
  hazelcast_port: number;
  api_port: number;
  cluster_name?: string;
}

export interface ProcessDiscoveryResult {
  success: boolean;
  message: string;
  processes: DiscoveredProcess[];
}

export interface DiscoveredNode {
  config_checks?: ConfigCheck[];
  pid: number;
  role: string;
  hazelcast_port: number;
  api_port: number;
  start_time: string;
  java_home?: string;
}

export interface DiscoveredCluster {
  name: string;
  install_dir: string;
  version: string;
  deployment_mode: string;
  nodes: DiscoveredNode[];
  config: Record<string, unknown>;
  discovered_at: string;
  is_new: boolean;
  existing_id: number;
}

export interface DiscoveryResult {
  success: boolean;
  message: string;
  clusters: DiscoveredCluster[];
  new_count: number;
  exist_count: number;
}

export interface ConfirmDiscoveryRequest {
  environment?: string;
  cluster_ids?: string[];
  install_dirs?: string[];
  java_homes?: Record<string, string>;
}

export interface ConfirmDiscoveryResponse {
  success: boolean;
  message: string;
  cluster_ids: number[];
  count: number;
}

export async function discoverProcesses(hostId: number): Promise<ProcessDiscoveryResult> {
  const response = await apiClient.post<ProcessDiscoveryResult>(`/hosts/${hostId}/discover-processes`);
  return response.data;
}

export async function triggerDiscovery(hostId: number): Promise<DiscoveryResult> {
  const response = await apiClient.post<DiscoveryResult>(`/hosts/${hostId}/discover`);
  return response.data;
}

export async function confirmDiscovery(
  hostId: number,
  request: ConfirmDiscoveryRequest
): Promise<ConfirmDiscoveryResponse> {
  const response = await apiClient.post<ConfirmDiscoveryResponse>(
    `/hosts/${hostId}/discover/confirm`,
    request
  );
  return response.data;
}
