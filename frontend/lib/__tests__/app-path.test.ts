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

import {afterEach, describe, expect, it} from 'vitest';
import {
  getAppBasePath,
  loginDestination,
  withoutAppBasePath,
  normalizeAppBasePath,
  withAppBasePath,
} from '../app-path';

describe('app path helpers', () => {
  const originalBasePath = process.env.NEXT_PUBLIC_BASE_PATH;

  afterEach(() => {
    if (originalBasePath === undefined) {
      delete process.env.NEXT_PUBLIC_BASE_PATH;
    } else {
      process.env.NEXT_PUBLIC_BASE_PATH = originalBasePath;
    }
  });

  it('normalizes configured base paths', () => {
    expect(normalizeAppBasePath('stx/')).toBe('/stx');
    expect(normalizeAppBasePath('/stx///')).toBe('/stx');
    expect(normalizeAppBasePath('/')).toBe('');
    expect(normalizeAppBasePath('')).toBe('');
  });

  it.each(['', '/stx', '/platform/data/stx'])(
    'keeps repeated calls stable under %s',
    (base) => {
      process.env.NEXT_PUBLIC_BASE_PATH = base;
      for (const path of [
        '/',
        '/api/v1/version',
        '/stx2',
        '/login?logout=true#ok',
      ]) {
        expect(withAppBasePath(withAppBasePath(path))).toBe(base + path);
      }
      for (const suffix of ['', '?tab=jobs', '#run']) {
        expect(withAppBasePath(base + suffix)).toBe(base + suffix);
      }
    },
  );

  it('prefixes local paths once', () => {
    process.env.NEXT_PUBLIC_BASE_PATH = '/stx';
    expect(getAppBasePath()).toBe('/stx');
    expect(withAppBasePath('/api/v1/version')).toBe('/stx/api/v1/version');
    expect(loginDestination('/stx/dashboard?tab=jobs#run')).toBe(
      '/stx/dashboard?tab=jobs#run',
    );
    expect(withoutAppBasePath('/stx/login')).toBe('/login');
    expect(withoutAppBasePath('/stx2')).toBe('/stx2');
    expect(loginDestination('//outside.example')).toBe('/stx/dashboard');
    expect(loginDestination('/stx/../login')).toBe('/stx/login');
    expect(() => normalizeAppBasePath('/../stx')).toThrow();
    expect(() => normalizeAppBasePath('//host/path')).toThrow();
    expect(withAppBasePath('https://example.com/api')).toBe(
      'https://example.com/api',
    );
  });
});
