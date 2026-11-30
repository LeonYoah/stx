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

import fs from 'node:fs';
import path from 'node:path';
import {describe, expect, it} from 'vitest';

describe('Arc Select popup width guardrail', () => {
  const cssPath = path.resolve(__dirname, '../select.module.css');
  const css = fs.readFileSync(cssPath, 'utf8');

  it('allows Select popup content to grow with option text instead of locking strictly to trigger width', () => {
    const contentBlock = css.match(/\.content\s*\{[^}]*\}/)?.[0] ?? '';
    expect(contentBlock).toContain('width: max-content');
    expect(contentBlock).toContain('min-width: var(--radix-select-trigger-width)');
    expect(contentBlock).not.toMatch(/(?<![a-z-])width:\s*var\(--radix-select-trigger-width\)/);
  });

  it('keeps Select items on a single line with ellipsis overflow protection', () => {
    const itemBlock = css.match(/\.item\s*\{[^}]*\}/)?.[0] ?? '';
    expect(itemBlock).toContain('white-space: nowrap');
    expect(css).toMatch(/\.item\s*>\s*span:first-child\s*\{[^}]*text-overflow:\s*ellipsis/);
  });
});
