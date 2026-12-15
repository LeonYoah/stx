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

import {NextRequest, NextResponse} from 'next/server';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import {middleware} from '../middleware';

describe('middleware /api proxy headers', () => {
  const originalBackend = process.env.BACKEND_BASE_URL;

  beforeEach(() => {
    process.env.BACKEND_BASE_URL = 'http://stx-backend:17800';
  });

  afterEach(() => {
    vi.restoreAllMocks();
    if (originalBackend === undefined) {
      delete process.env.BACKEND_BASE_URL;
    } else {
      process.env.BACKEND_BASE_URL = originalBackend;
    }
  });

  it('forwards x-forwarded-host and x-forwarded-proto when missing', async () => {
    const rewriteSpy = vi.spyOn(NextResponse, 'rewrite');
    const req = new NextRequest('http://10.0.0.8:17880/api/v1/hosts/1/install-command', {
      headers: {
        host: '10.0.0.8:17880',
      },
    });

    await middleware(req);

    expect(rewriteSpy).toHaveBeenCalledTimes(1);
    const [dest, init] = rewriteSpy.mock.calls[0] as [URL, {request?: {headers?: Headers}}];
    expect(dest.toString()).toBe('http://stx-backend:17800/api/v1/hosts/1/install-command');
    expect(init?.request?.headers?.get('x-forwarded-host')).toBe('10.0.0.8:17880');
    expect(init?.request?.headers?.get('x-forwarded-proto')).toBe('http');
  });

  it('preserves existing x-forwarded-host and x-forwarded-proto from upstream proxy', async () => {
    const rewriteSpy = vi.spyOn(NextResponse, 'rewrite');
    const req = new NextRequest('http://10.0.0.8:17880/api/v1/hosts/agent-endpoint', {
      headers: {
        host: '10.0.0.8:17880',
        'x-forwarded-host': 'stx.corp.example.com',
        'x-forwarded-proto': 'https',
      },
    });

    await middleware(req);

    const [, init] = rewriteSpy.mock.calls[0] as [URL, {request?: {headers?: Headers}}];
    expect(init?.request?.headers?.get('x-forwarded-host')).toBe('stx.corp.example.com');
    expect(init?.request?.headers?.get('x-forwarded-proto')).toBe('https');
  });

  it('proxies POST /api/.../receive directly to backend without calling external hCaptcha verify', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch');
    const rewriteSpy = vi.spyOn(NextResponse, 'rewrite');
    const req = new NextRequest('http://10.0.0.8:17880/api/v1/projects/1/receive', {
      method: 'POST',
      headers: {
        host: '10.0.0.8:17880',
        'content-type': 'application/json',
      },
      body: JSON.stringify({}),
    });

    await middleware(req);

    expect(fetchSpy).not.toHaveBeenCalled();
    expect(rewriteSpy).toHaveBeenCalledTimes(1);
    const [dest] = rewriteSpy.mock.calls[0] as [URL];
    expect(dest.toString()).toBe('http://stx-backend:17800/api/v1/projects/1/receive');
  });

  it('passes through non-api requests without rewriting', async () => {
    const nextSpy = vi.spyOn(NextResponse, 'next');
    const rewriteSpy = vi.spyOn(NextResponse, 'rewrite');
    const req = new NextRequest('http://10.0.0.8:17880/monaco/vs/loader.js');

    await middleware(req);

    expect(nextSpy).toHaveBeenCalledTimes(1);
    expect(rewriteSpy).not.toHaveBeenCalled();
  });
});
