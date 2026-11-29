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

import {beforeEach, describe, expect, it, vi} from 'vitest';
import {SyncService} from '../sync.service';
import apiClient from '../../core/api-client';

vi.mock('../../core/api-client', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
}));

describe('SyncService logs download', () => {
  const mockedGet = vi.mocked(apiClient.get);

  beforeEach(() => {
    mockedGet.mockReset();
  });

  it('builds job logs download url with optional role and pod query params', () => {
    expect(SyncService.getJobLogsDownloadUrl(42)).toBe(
      '/api/v1/sync/jobs/42/logs/download',
    );
    expect(
      SyncService.getJobLogsDownloadUrl(42, {
        role: 'worker',
        pod: 'stx-app-worker-0',
      }),
    ).toBe(
      '/api/v1/sync/jobs/42/logs/download?role=worker&pod=stx-app-worker-0',
    );
  });

  it('downloads job logs using response disposition filename', async () => {
    const createObjectURL = vi.fn().mockReturnValue('blob:mock-log');
    const revokeObjectURL = vi.fn();
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: createObjectURL,
    });
    Object.defineProperty(URL, 'revokeObjectURL', {
      configurable: true,
      writable: true,
      value: revokeObjectURL,
    });
    const clickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => {});

    mockedGet.mockResolvedValueOnce({
      status: 200,
      headers: {
        'content-disposition': 'attachment; filename="stx-job-42-worker.log"',
      },
      data: new Blob(['log line 1\n'], {type: 'text/plain'}),
    } as never);

    const filename = await SyncService.downloadJobLogs(42, {
      role: 'worker',
      pod: 'stx-app-worker-0',
    });

    expect(filename).toBe('stx-job-42-worker.log');
    expect(mockedGet).toHaveBeenCalledWith(
      '/sync/jobs/42/logs/download',
      expect.objectContaining({
        params: {role: 'worker', pod: 'stx-app-worker-0'},
        responseType: 'blob',
        timeout: 0,
      }),
    );
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    expect(clickSpy).toHaveBeenCalledTimes(1);
    clickSpy.mockRestore();
  });

  it('surfaces backend json error message when blob download returns 404', async () => {
    const blob = new Blob([JSON.stringify({error_msg: 'Pod logs unavailable'})], {
      type: 'application/json',
    });
    Object.defineProperty(blob, 'text', {
      value: () => Promise.resolve(JSON.stringify({error_msg: 'Pod logs unavailable'})),
    });
    mockedGet.mockResolvedValueOnce({
      status: 404,
      headers: {},
      data: blob,
    } as never);

    await expect(SyncService.downloadJobLogs(99)).rejects.toThrow(
      'Pod logs unavailable',
    );
  });
});
