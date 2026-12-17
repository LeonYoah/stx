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

import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {describe, expect, it} from 'vitest';

const serviceFiles = [
  'installer/installer.service.ts',
  'plugin/plugin.service.ts',
  'self-upgrade/self-upgrade.service.ts',
];

describe('multipart upload timeout policy', () => {
  it('keeps every multipart request unbounded or chunked', () => {
    for (const relativePath of serviceFiles) {
      const source = readFileSync(resolve(__dirname, '..', relativePath), 'utf8');
      const requestBlocks = source.match(/apiClient\.post[\s\S]*?multipart\/form-data[\s\S]*?\n\s*\},\n\s*\);/g) ?? [];
      for (const block of requestBlocks) {
        expect(block, relativePath).toMatch(/timeout:\s*0/);
      }
    }
  });
});
