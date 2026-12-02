/**
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import {BaseService} from '../core/base.service';
import {createWebExecutionHeaders} from '../core/execution-headers';

export type RetentionMode = 'inherit' | 'custom' | 'never';

export type RetentionDomainKey =
  | 'audit_logs'
  | 'command_logs'
  | 'alert_history'
  | 'notification_deliveries'
  | 'error_diagnostics'
  | 'process_events';

export interface RetentionDomainInfo {
  key: RetentionDomainKey;
  mode: RetentionMode;
  days: number;
  effective_days: number;
  last_run_at?: string | null;
  last_deleted: number;
}

export interface RetentionSettings {
  default_days: number;
  domains: RetentionDomainInfo[];
}

export interface RetentionDomainUpdate {
  key: RetentionDomainKey;
  mode: RetentionMode;
  days: number;
}

export interface UpdateRetentionSettingsRequest {
  default_days?: number;
  domains?: RetentionDomainUpdate[];
}

export type RetentionResult<T> =
  | {success: true; data: T}
  | {success: false; error: string};

export class AdminRetentionService extends BaseService {
  protected static readonly basePath = '/admin/retention-settings';

  static async getSettings(): Promise<RetentionSettings> {
    return this.get<RetentionSettings>('');
  }

  static async updateSettings(
    payload: UpdateRetentionSettingsRequest,
  ): Promise<RetentionSettings> {
    const executionHeaders = createWebExecutionHeaders('admin-retention', {
      confirmed: true,
    });
    return this.putWithConfig<RetentionSettings>('', payload, {
      headers: executionHeaders.headers,
    });
  }

  static async getSettingsSafe(): Promise<RetentionResult<RetentionSettings>> {
    try {
      return {success: true, data: await this.getSettings()};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '',
      };
    }
  }

  static async updateSettingsSafe(
    payload: UpdateRetentionSettingsRequest,
  ): Promise<RetentionResult<RetentionSettings>> {
    try {
      return {success: true, data: await this.updateSettings(payload)};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '',
      };
    }
  }
}
