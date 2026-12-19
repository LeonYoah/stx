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

import {
  chmodSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {afterEach, describe, expect, it} from 'vitest';
import {
  assertMonacoLoaderPresent,
  MONACO_LOADER_RELATIVE_PATH,
  syncMonacoAssets,
} from '../scripts/sync-monaco-assets.mjs';
import {
  resolveVersionMetadata,
  writeVersionMetadata,
} from '../scripts/write-version-metadata.mjs';

const frontendRoot = path.resolve(__dirname, '..');

describe('release frontend assets', () => {
  const tempDirs: string[] = [];

  afterEach(() => {
    for (const directory of tempDirs.splice(0)) {
      rmSync(directory, {recursive: true, force: true});
    }
  });

  it('syncs Monaco assets with a readable executable directory', () => {
    const tempFrontend = mkdtempSync(path.join(os.tmpdir(), 'stx-monaco-'));
    tempDirs.push(tempFrontend);
    writeFileSync(
      path.join(tempFrontend, 'package.json'),
      JSON.stringify({name: 'temp-frontend', private: true}),
      'utf8',
    );
    mkdirSync(path.join(tempFrontend, 'node_modules'), {recursive: true});
    symlinkSync(
      path.join(frontendRoot, 'node_modules', 'monaco-editor'),
      path.join(tempFrontend, 'node_modules', 'monaco-editor'),
      'dir',
    );

    expect(() => assertMonacoLoaderPresent(tempFrontend)).toThrow(/loader\.js/);
    expect(syncMonacoAssets({frontendDir: tempFrontend}).synced).toBe(true);
    const target = path.join(tempFrontend, 'public', 'monaco', 'vs');
    expect(lstatSync(target).mode & 0o777).toBe(0o755);
    expect(existsSync(path.join(target, 'loader.js'))).toBe(true);
    expect(assertMonacoLoaderPresent(tempFrontend)).toBe(
      path.join(tempFrontend, MONACO_LOADER_RELATIVE_PATH),
    );
    chmodSync(target, 0o700);
    expect(syncMonacoAssets({frontendDir: tempFrontend}).synced).toBe(false);
    expect(lstatSync(target).mode & 0o777).toBe(0o755);
  });

  it('writes version metadata to the public directory', () => {
    const target = mkdtempSync(path.join(os.tmpdir(), 'stx-version-'));
    tempDirs.push(target);
    const metadata = resolveVersionMetadata({
      NODE_ENV: 'test',
      NEXT_PUBLIC_APP_VERSION: 'v1.7.1',
      GIT_COMMIT: 'abc1234',
      BUILD_TIME: '2026-12-17T00:00:00Z',
    });
    writeVersionMetadata(target, metadata);
    expect(
      JSON.parse(
        readFileSync(path.join(target, 'public', 'version.json'), 'utf8'),
      ),
    ).toEqual({
      version: 'v1.7.1',
      git_commit: 'abc1234',
      build_time: '2026-12-17T00:00:00Z',
    });
  });
});
