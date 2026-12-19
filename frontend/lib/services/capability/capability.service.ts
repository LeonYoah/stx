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

import {withAppBasePath} from '@/lib/app-path';
import apiClient from '../core/api-client';
import type {ApiResponse} from '../core/types';
import {BaseService} from '../core/base.service';

export interface StxVersionInfo {
  version: string;
  git_commit: string;
  build_time: string;
  min_cli_version: string;
}

export class CapabilityService extends BaseService {
  protected static readonly basePath = '';

  static async getFrontendVersion(): Promise<string | undefined> {
    const response = await fetch(
      `${withAppBasePath('/version.json')}?t=${Date.now()}`,
      {
        cache: 'no-store',
        signal: AbortSignal.timeout(5000),
      },
    );
    if (!response.ok) {
      return;
    }
    const version = (await response.json())?.version;
    return typeof version === 'string' ? version : undefined;
  }

  static async getVersion(): Promise<StxVersionInfo> {
    const response = await apiClient.get<ApiResponse<StxVersionInfo>>(
      '/version',
      {
        params: {t: Date.now()},
        timeout: 5000,
      },
    );
    return response.data.data;
  }
}
