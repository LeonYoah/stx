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
import path from 'node:path';
import {describe, expect, it} from 'vitest';

const jobDetail = readFileSync(
  path.resolve(__dirname, '../JobDetailDialog.tsx'),
  'utf8',
);
const metricsTrend = readFileSync(
  path.resolve(__dirname, '../MetricsTrendView.tsx'),
  'utf8',
);

function extractClassTokenSets(source: string): Set<string>[] {
  const results: Set<string>[] = [];
  const pattern = /className\s*=\s*(?:['"]([^'"]+)['"]|\{cn\(([^)]+)\)\})/g;
  for (const match of source.matchAll(pattern)) {
    const raw = match[1] ?? match[2] ?? '';
    const tokens = raw
      .replace(/['",`]/g, ' ')
      .split(/\s+/)
      .filter(Boolean);
    if (tokens.length > 0) {
      results.push(new Set(tokens));
    }
  }
  return results;
}

function hasElementWithClasses(sets: Set<string>[], required: string[]): boolean {
  return sets.some((tokens) => required.every((cls) => tokens.has(cls)));
}

describe('job detail narrow-width overflow contract', () => {
  it('keeps the detail actions and tab header wrapping instead of forcing horizontal overflow', () => {
    const classes = extractClassTokenSets(jobDetail);
    expect(hasElementWithClasses(classes, ['ml-auto', 'flex', 'flex-wrap', 'items-center'])).toBe(true);
    expect(hasElementWithClasses(classes, ['studio-detail-tabs', 'flex', 'min-w-0', 'flex-wrap'])).toBe(true);
    expect(hasElementWithClasses(classes, ['min-w-0', 'max-w-full', 'overflow-x-auto'])).toBe(true);
    expect(hasElementWithClasses(classes, ['ml-auto', 'flex', 'max-w-full', 'flex-wrap'])).toBe(true);
    expect(
      classes.some(
        (tokens) =>
          tokens.has('ml-auto') &&
          tokens.has('shrink-0') &&
          !tokens.has('flex-wrap'),
      ),
    ).toBe(false);
  });

  it('keeps metrics range controls scrollable and hero cards shrinkable', () => {
    const classes = extractClassTokenSets(metricsTrend);
    expect(hasElementWithClasses(classes, ['max-w-full', 'overflow-x-auto'])).toBe(true);
    expect(hasElementWithClasses(classes, ['grid', 'grid-cols-2', 'sm:grid-cols-3', 'lg:grid-cols-5'])).toBe(true);
    expect(hasElementWithClasses(classes, ['min-w-0', 'rounded-lg'])).toBe(true);
    expect(hasElementWithClasses(classes, ['grid', 'grid-cols-2', 'md:grid-cols-5'])).toBe(false);
  });
});
