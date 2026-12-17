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

import {readdirSync, readFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {describe, expect, it} from 'vitest';

function listTypeScriptFiles(root: string): string[] {
  return readdirSync(root, {withFileTypes: true}).flatMap((entry) => {
    const path = join(root, entry.name);
    return entry.isDirectory() ? listTypeScriptFiles(path) : path.endsWith('.ts') ? [path] : [];
  });
}

describe('multipart upload timeout policy', () => {
  it('checks every multipart request and requires the known upload methods', () => {
    const root = resolve(__dirname, '..', '..');
    const files = listTypeScriptFiles(root).filter((file) => !file.includes('__tests__'));
    const markers = files.flatMap((file) => {
      const source = readFileSync(file, 'utf8');
      return [...source.matchAll(/multipart\/form-data/g)].map((match) => ({file, source, index: match.index ?? 0}));
    });
    expect(markers.length).toBeGreaterThanOrEqual(4);
    for (const marker of markers) {
      expect(marker.source.slice(marker.index, marker.index + 1000), marker.file).toMatch(/timeout:\s*0/);
    }
    const sources = files.map((file) => readFileSync(file, 'utf8')).join('\n');
    for (const method of ['uploadPackage', 'uploadSourcePackage', 'importOfflineBundle', 'uploadDependency', 'importOffline']) {
      expect(sources).toContain(method);
    }
  });
});
