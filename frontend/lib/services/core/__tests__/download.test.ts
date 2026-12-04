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

import {AxiosError, type AxiosAdapter} from 'axios';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import apiClient from '../api-client';
import {downloadBlobFromEndpoint} from '../download';

function mockAdapterResponse(
  status: number,
  data: unknown,
  headers: Record<string, string> = {},
): AxiosAdapter {
  return async (config) => {
    const response = {
      data,
      status,
      statusText: String(status),
      headers,
      config,
    };
    if (!config.validateStatus || config.validateStatus(status)) {
      return response;
    }
    throw new AxiosError(
      `Request failed with status code ${status}`,
      status >= 500
        ? AxiosError.ERR_BAD_RESPONSE
        : AxiosError.ERR_BAD_REQUEST,
      config,
      undefined,
      response as never,
    );
  };
}

describe('downloadBlobFromEndpoint', () => {
  const originalAdapter = apiClient.defaults.adapter;

  beforeEach(() => {
    window.localStorage.setItem('locale', 'zh');
  });

  afterEach(() => {
    apiClient.defaults.adapter = originalAdapter;
    window.localStorage.removeItem('locale');
    vi.restoreAllMocks();
  });

  it('unpacks backend error_msg/error/message for 403/409/500/502/503 via real apiClient', async () => {
    const cases = [
      {status: 403, payload: {error_msg: 'forbidden cluster logs'}, expected: 'forbidden cluster logs'},
      {status: 409, payload: {error: 'source package not ready'}, expected: 'source package not ready'},
      {status: 500, payload: {message: 'storage failed'}, expected: 'storage failed'},
      {status: 502, payload: {error_msg: 'agent gateway unreachable'}, expected: 'agent gateway unreachable'},
      {status: 503, payload: {error_msg: 'service temporarily unavailable'}, expected: 'service temporarily unavailable'},
    ];

    for (const item of cases) {
      apiClient.defaults.adapter = mockAdapterResponse(
        item.status,
        new Blob([JSON.stringify(item.payload)], {type: 'application/json'}),
        {'x-request-id': `req-${item.status}`},
      );
      await expect(
        downloadBlobFromEndpoint('/packages/2.3.13/source/download', 'fallback.tar.gz'),
      ).rejects.toMatchObject({
        message: item.expected,
        status: item.status,
        requestId: `req-${item.status}`,
      });
    }
  });

  it('unpacks >= 400 blob responses even when apiClient.get resolves directly in mocks', async () => {
    vi.spyOn(apiClient, 'get')
      .mockResolvedValueOnce({
        status: 403,
        headers: {'x-request-id': 'mock-403'},
        data: new Blob([JSON.stringify({error: 'permission denied'})], {
          type: 'application/json',
        }),
      } as never)
      .mockResolvedValueOnce({
        status: 502,
        headers: {'x-request-id': 'mock-502'},
        data: new Blob(['<html><body>Bad Gateway</body></html>'], {
          type: 'text/html',
        }),
      } as never);

    await expect(
      downloadBlobFromEndpoint('/clusters/1/nodes/2/logs/download', 'node.log'),
    ).rejects.toMatchObject({
      message: 'permission denied',
      status: 403,
      requestId: 'mock-403',
    });

    await expect(
      downloadBlobFromEndpoint('/clusters/1/nodes/2/logs/download', 'node.log'),
    ).rejects.toMatchObject({
      message: '服务器内部错误，请稍后重试（请求 ID: mock-502）',
      status: 502,
      requestId: 'mock-502',
    });
  });

  it('uses content-disposition filename or fallback when download succeeds', async () => {
    const createObjectURL = vi.fn().mockReturnValue('blob:mock-download');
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

    apiClient.defaults.adapter = mockAdapterResponse(
      200,
      new Blob(['tarball-bytes']),
      {
        'content-disposition':
          "attachment; filename*=UTF-8''apache-seatunnel-2.3.13-src.tar.gz",
      },
    );

    const filename = await downloadBlobFromEndpoint(
      '/packages/2.3.13/source/download',
      'fallback.tar.gz',
    );
    expect(filename).toBe('apache-seatunnel-2.3.13-src.tar.gz');
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    expect(clickSpy).toHaveBeenCalledTimes(1);
  });
});
