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

import {AxiosError, AxiosHeaders, type AxiosAdapter} from 'axios';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import apiClient from '../api-client';

interface MockErrorShape extends Error {
  status?: number;
  data?: unknown;
  errorCode?: string;
  requestId?: string;
}

function setLocale(locale: 'zh' | 'en') {
  window.localStorage.setItem('locale', locale);
}

function mockAdapterResponse(
  status: number,
  data: unknown,
  headers: Record<string, string> | AxiosHeaders = {},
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

async function captureRejectedError(
  promise: Promise<unknown>,
): Promise<MockErrorShape> {
  try {
    await promise;
  } catch (err) {
    return err as MockErrorShape;
  }
  throw new Error('Expected promise to reject');
}

describe('apiClient response error interceptor', () => {
  const originalAdapter = apiClient.defaults.adapter;
  const originalLocation = window.location;

  beforeEach(() => {
    setLocale('zh');
  });

  afterEach(() => {
    apiClient.defaults.adapter = originalAdapter;
    window.localStorage.removeItem('locale');
    Object.defineProperty(window, 'location', {
      configurable: true,
      writable: true,
      value: originalLocation,
    });
    vi.restoreAllMocks();
  });

  it('extracts backend error message in priority error_msg -> error -> message', async () => {
    apiClient.defaults.adapter = mockAdapterResponse(400, {
      error_msg: 'primary error_msg',
      error: 'secondary error',
      message: 'tertiary message',
      error_code: 'connector_missing',
      data: {connector: 'mysql'},
    });
    const first = await captureRejectedError(apiClient.get('/test'));
    expect(first.name).toBe('ApiError');
    expect(first.message).toBe('primary error_msg');
    expect(first.status).toBe(400);
    expect(first.errorCode).toBe('connector_missing');
    expect(first.data).toEqual({connector: 'mysql'});

    apiClient.defaults.adapter = mockAdapterResponse(400, {
      error_msg: '   ',
      error: 'legacy error field',
      message: 'tertiary message',
    });
    const second = await captureRejectedError(apiClient.get('/test'));
    expect(second.name).toBe('ApiError');
    expect(second.message).toBe('legacy error field');

    apiClient.defaults.adapter = mockAdapterResponse(404, {
      message: 'gateway message',
    });
    const third = await captureRejectedError(apiClient.get('/test'));
    expect(third.name).toBe('ApiError');
    expect(third.message).toBe('gateway message');
  });

  it('unpacks Blob JSON error payloads and preserves errorCode, data, and requestId', async () => {
    const payload = {
      error_msg: 'archive missing on disk',
      error_code: 'package_missing',
      data: {version: '2.3.13'},
    };
    const blob = new Blob([JSON.stringify(payload)], {
      type: 'application/json',
    });
    apiClient.defaults.adapter = mockAdapterResponse(
      409,
      blob,
      new AxiosHeaders({'X-Request-ID': 'req-blob-409'}),
    );

    const err = await captureRejectedError(
      apiClient.get('/packages/2.3.13/source/download', {
        responseType: 'blob',
      }),
    );

    expect(err.name).toBe('ApiError');
    expect(err.message).toBe('archive missing on disk');
    expect(err.status).toBe(409);
    expect(err.errorCode).toBe('package_missing');
    expect(err.data).toEqual({version: '2.3.13'});
    expect(err.requestId).toBe('req-blob-409');
  });

  it('unpacks Blob fallback error/message fields and plain non-HTML text', async () => {
    apiClient.defaults.adapter = mockAdapterResponse(
      400,
      new Blob([JSON.stringify({error: 'legacy blob error'})], {
        type: 'application/json',
      }),
    );
    const legacyErr = await captureRejectedError(
      apiClient.get('/download', {responseType: 'blob'}),
    );
    expect(legacyErr.message).toBe('legacy blob error');

    apiClient.defaults.adapter = mockAdapterResponse(
      502,
      new Blob(['  upstream\n  connection refused  '], {type: 'text/plain'}),
      {'x-request-id': 'req-plain-502'},
    );
    const plainErr = await captureRejectedError(
      apiClient.get('/download', {responseType: 'blob'}),
    );
    expect(plainErr.message).toBe('upstream connection refused');
    expect(plainErr.requestId).toBe('req-plain-502');
  });

  it('falls back to localized 5xx message with Request ID for HTML or empty Blob', async () => {
    setLocale('zh');
    apiClient.defaults.adapter = mockAdapterResponse(
      502,
      new Blob(['<!DOCTYPE html><html><body><h1>502 Bad Gateway</h1></body></html>'], {
        type: 'text/html',
      }),
      {'X-Request-ID': 'req-zh-502'},
    );
    const zhHtmlErr = await captureRejectedError(
      apiClient.get('/download', {responseType: 'blob'}),
    );
    expect(zhHtmlErr.message).toBe(
      '服务器内部错误，请稍后重试（请求 ID: req-zh-502）',
    );
    expect(zhHtmlErr.requestId).toBe('req-zh-502');
    expect(zhHtmlErr.status).toBe(502);

    setLocale('en');
    apiClient.defaults.adapter = mockAdapterResponse(
      500,
      new Blob([], {type: 'application/octet-stream'}),
      new AxiosHeaders({'x-request-id': 'req-en-500'}),
    );
    const enEmptyErr = await captureRejectedError(
      apiClient.get('/download', {responseType: 'blob'}),
    );
    expect(enEmptyErr.message).toBe(
      'Internal server error. Please try again later. (Request ID: req-en-500)',
    );
    expect(enEmptyErr.requestId).toBe('req-en-500');
    expect(enEmptyErr.status).toBe(500);
  });

  it('attaches requestId to 5xx backend error without altering backend message', async () => {
    setLocale('en');
    apiClient.defaults.adapter = mockAdapterResponse(
      500,
      {error_msg: 'database write failed'},
      {'X-Request-ID': 'req-500-msg'},
    );

    const err = await captureRejectedError(apiClient.post('/clusters'));
    expect(err.message).toBe('database write failed');
    expect(err.requestId).toBe('req-500-msg');
    expect(err.status).toBe(500);
  });

  it('redirects on 401 for non-login endpoints including blob requests, and rejects on /auth/login', async () => {
    const locationMock = {
      pathname: '/packages',
      href: 'http://localhost/packages',
    };
    Object.defineProperty(window, 'location', {
      configurable: true,
      writable: true,
      value: locationMock,
    });

    apiClient.defaults.adapter = mockAdapterResponse(
      401,
      new Blob([JSON.stringify({error_msg: 'unauthorized'})]),
    );
    let settled = false;
    void apiClient.get('/packages/2.3.13/source/download', {responseType: 'blob'}).then(
      () => {
        settled = true;
      },
      () => {
        settled = true;
      },
    );
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(locationMock.href).toBe('/login?redirect=%2Fpackages');
    expect(settled).toBe(false);

    apiClient.defaults.adapter = mockAdapterResponse(401, {
      error_msg: 'invalid username or password',
    });
    const loginErr = await captureRejectedError(
      apiClient.post('/auth/login', {}),
    );
    expect(loginErr.message).toBe('invalid username or password');
    expect(loginErr.status).toBe(401);
  });

  it('maps timeout and 403/413 fallbacks cleanly', async () => {
    setLocale('en');
    apiClient.defaults.adapter = async (config) => {
      throw new AxiosError('timeout of 60000ms exceeded', 'ECONNABORTED', config);
    };
    const timeoutErr = await captureRejectedError(apiClient.get('/slow'));
    expect(timeoutErr.message).toBe(
      'Request timed out. Check your network connection.',
    );

    apiClient.defaults.adapter = mockAdapterResponse(403, {}, {'x-request-id': 'req-403'});
    const forbiddenErr = await captureRejectedError(apiClient.get('/admin'));
    expect(forbiddenErr.message).toBe('Insufficient permissions.');
    expect(forbiddenErr.requestId).toBe('req-403');
    expect(forbiddenErr.status).toBe(403);

    apiClient.defaults.adapter = mockAdapterResponse(413, {});
    const largeErr = await captureRejectedError(apiClient.post('/upload'));
    expect(largeErr.status).toBe(413);
    expect(largeErr.message).toContain('upload is too large');

    apiClient.defaults.adapter = mockAdapterResponse(
      503,
      new Blob(['x'.repeat(350)], {type: 'text/plain'}),
    );
    const truncatedErr = await captureRejectedError(apiClient.get('/long-text'));
    expect(truncatedErr.message).toBe(`${'x'.repeat(300)}...`);

    apiClient.defaults.adapter = mockAdapterResponse(
      428,
      new Blob([JSON.stringify({error_code: 'confirm_needed', data: {confirmation_id: 'c1'}})], {
        type: 'application/json',
      }),
      {'x-request-id': 'req-428'},
    );
    const metaErr = await captureRejectedError(apiClient.post('/confirm'));
    expect(metaErr.status).toBe(428);
    expect(metaErr.errorCode).toBe('confirm_needed');
    expect(metaErr.data).toEqual({confirmation_id: 'c1'});
    expect(metaErr.requestId).toBe('req-428');
  });
});
