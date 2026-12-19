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

import {describe, expect, it} from 'vitest';

import {formatPartialErrorKeys} from '../dashboard-copy';
import {dashboardAnnotationLabelKey} from '@/components/common/sync/event-copy';

describe('formatPartialErrorKeys', () => {
  it('maps cluster, host, volume, and job keys into user-facing categories and deduplicates', () => {
    expect(
      formatPartialErrorKeys([
        'heap_used_bytes',
        'heap_max_bytes',
        'nodes',
        'up_now',
        'fds',
        'event_restart',
        'bucket_1',
        'buckets_write_rows',
        'totals',
        'unknown_a',
        'unknown_b',
      ]),
    ).toEqual(['heap', 'nodes', 'fds', 'events', 'volume', 'partial']);
  });
});

describe('dashboardAnnotationLabelKey', () => {
  it('preserves schema change subtypes even when title carries job suffix', () => {
    expect(
      dashboardAnnotationLabelKey('schema_change', 'SCHEMA_CHANGE_ADD_COLUMN · orders-cdc'),
    ).toBe('schemaAdd');
    expect(
      dashboardAnnotationLabelKey('schema_change', 'SCHEMA_CHANGE_DROP_COLUMN · #42'),
    ).toBe('schemaDrop');
    expect(
      dashboardAnnotationLabelKey('schema_change', 'SCHEMA_CHANGE_UPDATE_COLUMN'),
    ).toBe('schemaUpdate');
    expect(dashboardAnnotationLabelKey('schema_change', 'schema_change')).toBe('schema');
  });
});
