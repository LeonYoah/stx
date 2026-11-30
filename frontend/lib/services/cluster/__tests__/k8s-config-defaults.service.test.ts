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

import {afterEach, describe, expect, it, vi} from 'vitest';
import apiClient from '../../core/api-client';
import {
  ClusterService,
  normalizeK8sConfigDefaultsPayload,
} from '../cluster.service';

describe('ClusterService.getK8sConfigDefaults', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('unwraps nested {files} backend payload without exposing a fake files entry', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      data: {
        error_msg: '',
        data: {
          files: {
            'seatunnel.yaml': 'seatunnel:\n  engine: {}\n',
            jvm_master_options: '-Xms2g\n-Xmx2g\n',
            'log4j2_client.properties': 'rootLogger.level = info\n',
          },
        },
      },
    });

    const result = await ClusterService.getK8sConfigDefaults(18);
    expect(apiClient.get).toHaveBeenCalledWith(
      '/clusters/18/k8s/config-defaults',
    );
    expect(result).toEqual({
      'seatunnel.yaml': 'seatunnel:\n  engine: {}\n',
      jvm_master_options: '-Xms2g\n-Xmx2g\n',
      'log4j2_client.properties': 'rootLogger.level = info\n',
    });
    expect(result).not.toHaveProperty('files');
  });

  it('supports flat string-map payloads and drops non-string entries safely', () => {
    expect(
      normalizeK8sConfigDefaultsPayload({
        'seatunnel.yaml': 'seatunnel: {}\n',
        invalidNum: 42,
        invalidObj: {nested: true},
      }),
    ).toEqual({'seatunnel.yaml': 'seatunnel: {}\n'});

    expect(
      normalizeK8sConfigDefaultsPayload({
        files: {
          'seatunnel.yaml': 'seatunnel: {}\n',
          invalidNull: null,
        },
      }),
    ).toEqual({'seatunnel.yaml': 'seatunnel: {}\n'});

    expect(normalizeK8sConfigDefaultsPayload({files: null})).toEqual({});
    expect(normalizeK8sConfigDefaultsPayload(null)).toEqual({});
  });

  it('throws when backend returns error_msg', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      data: {
        error_msg: 'proxy unavailable',
        data: null,
      },
    });

    await expect(ClusterService.getK8sConfigDefaults(18)).rejects.toThrow(
      'proxy unavailable',
    );
  });
});
