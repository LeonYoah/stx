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

import type {ClusterInfo} from '@/lib/services/cluster';
export function clusterEnvironment(
  cluster?: Pick<ClusterInfo, 'config'> | null,
) {
  const {env, environment} = cluster?.config ?? {};
  for (const entry of [env, environment]) {
    if (typeof entry === 'string' && entry.trim()) {
      return entry.trim().toLowerCase();
    }
  }
  return '';
}
export function isProduction(cluster?: Pick<ClusterInfo, 'config'> | null) {
  return ['prod', 'production', 'prd', '生产', '生产环境'].includes(
    clusterEnvironment(cluster),
  );
}
