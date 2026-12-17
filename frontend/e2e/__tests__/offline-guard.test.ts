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

import {readFileSync, readdirSync} from 'node:fs';
import {join} from 'node:path';
import {describe, expect, it} from 'vitest';
import {classifyOfflineUrl, formatBlockedRequests} from '../fixtures/offline-guard';

const e2eDirectory = join(process.cwd(), 'e2e');

describe('offline URL classification', () => {
  it('allows local protocols and loopback hosts', () => {
    for (const url of [
      'data:text/plain,ok',
      'blob:http://example.com/id',
      'about:blank',
      'http://127.0.0.1:17800/api/v1/health',
      'http://localhost:3000/login',
      'ws://[::1]:3000/socket',
    ]) {
      expect(classifyOfflineUrl(url, 'http://127.0.0.1:3000')).toBe('allow');
    }
  });

  it('blocks external network unless the tagged exact host is allowed', () => {
    expect(
      classifyOfflineUrl('https://cdn.example.com/app.js', 'http://localhost:3000'),
    ).toBe('block');
    expect(
      classifyOfflineUrl(
        'https://cdn.example.com/app.js',
        'http://localhost:3000',
        ['@allow-external-network'],
        ['cdn.example.com'],
      ),
    ).toBe('allow');
    expect(
      classifyOfflineUrl(
        'https://sub.cdn.example.com/app.js',
        'http://localhost:3000',
        ['@allow-external-network'],
        ['cdn.example.com'],
      ),
    ).toBe('block');
  });
});

describe('offline blocked request diagnostics', () => {
  it('formats the resource type and full URL used in a failed assertion', () => {
    const message = formatBlockedRequests([
      {resourceType: 'script', url: 'https://cdn.example.com/app.js'},
      {resourceType: 'websocket', url: 'wss://socket.example.com/live'},
    ]);
    expect(message).toContain('script https://cdn.example.com/app.js');
    expect(message).toContain('websocket wss://socket.example.com/live');
    expect(message.split('\n')).toHaveLength(2);
  });
});

describe('offline guard imports', () => {
  it('uses the shared fixture for every E2E spec and auth setup', () => {
    const files = [
      ...readdirSync(e2eDirectory).filter((file) => file.endsWith('.spec.ts')),
      'auth.setup.ts',
    ];
    for (const file of files) {
      const source = readFileSync(join(e2eDirectory, file), 'utf8');
      expect(source).toContain("from './fixtures/offline-guard'");
      expect(source).not.toContain("from '@playwright/test'");
    }
  });
});
