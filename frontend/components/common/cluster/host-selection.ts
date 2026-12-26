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

import services from '@/lib/services';
import type {HostInfo, ListHostsRequest} from '@/lib/services/host/types';

export async function loadSelectableHosts(
  filters: Omit<ListHostsRequest, 'current' | 'size'> = {},
) {
  const hosts = new Map<number, HostInfo>();
  for (let current = 1; ; current++) {
    const result = await services.host.getHostsSafe({
      ...filters,
      current,
      size: 100,
    });
    if (!result.success || !result.data) {
      return result;
    }
    const previousSize = hosts.size;
    for (const host of result.data.hosts) {
      hosts.set(host.id, host);
    }
    if (
      hosts.size >= result.data.total ||
      hosts.size === previousSize ||
      !result.data.total
    ) {
      return {...result, data: {...result.data, hosts: [...hosts.values()]}};
    }
  }
}
