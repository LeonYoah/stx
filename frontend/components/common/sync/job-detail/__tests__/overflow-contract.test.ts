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

describe('job detail narrow-width overflow contract', () => {
  it('keeps the detail actions and tab header wrapping instead of forcing horizontal overflow', () => {
    expect(jobDetail).toContain("ml-auto flex flex-wrap items-center gap-1.5");
    expect(jobDetail).toContain('studio-detail-tabs flex min-w-0 flex-wrap items-center');
    expect(jobDetail).toContain("min-w-0 max-w-full overflow-x-auto");
    expect(jobDetail).toContain("ml-auto flex max-w-full flex-wrap items-center gap-1.5");
    expect(jobDetail).not.toContain("ml-auto flex shrink-0 items-center gap-1.5");
  });

  it('keeps metrics range controls scrollable and hero cards shrinkable', () => {
    expect(metricsTrend).toContain("<div className='max-w-full overflow-x-auto'>");
    expect(metricsTrend).toContain('grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5');
    expect(metricsTrend).toContain("key={item.k} className='min-w-0 rounded-lg");
    expect(metricsTrend).not.toContain('grid grid-cols-2 gap-3 md:grid-cols-5');
  });
});
