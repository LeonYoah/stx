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
import {
  buildAlertTimeWindow,
  buildAlertsHref,
  buildClusterDashboardHref,
  buildClusterDetailHref,
  buildHostDashboardHref,
  buildHostDetailHref,
  buildJobTimeWindow,
  buildJobsDashboardHref,
  normalizeFocusMetric,
  normalizeNodeParam,
  parsePositiveIntId,
  clearConfigFocus,
  readConfigFocus,
} from '../observability-links';

describe('observability-links', () => {
  it('builds cluster dashboard deep-links with node, range/window, and focus', () => {
    expect(
      buildClusterDashboardHref({
        clusterId: 12,
        node: '10.0.0.1:5801',
        range: '6h',
        focus: 'mem',
      }),
    ).toBe(
      '/dashboard?tab=cluster&cluster=12&node=10.0.0.1%3A5801&range=6h&focus=mem',
    );

    expect(
      buildClusterDashboardHref({
        clusterId: 12,
        node: 'all',
        range: '6h',
        start: 1700000000000,
        end: 1700003600000,
      }),
    ).toBe(
      '/dashboard?tab=cluster&cluster=12&start=1700000000000&end=1700003600000',
    );
  });

  it('builds host, jobs, alerts, and reverse detail links cleanly', () => {
    expect(
      buildHostDashboardHref({host: 9, range: '1h', focus: 'disk'}),
    ).toBe('/dashboard?tab=hosts&host=9&range=1h&focus=disk');
    expect(buildJobsDashboardHref({clusterId: 5})).toBe(
      '/dashboard?tab=jobs&cluster=5',
    );
    expect(buildAlertsHref({clusterId: '8', status: 'firing'})).toBe(
      '/monitoring?tab=alerts&cluster_id=8&status=firing',
    );
    expect(buildAlertsHref({clusterId: 'platform', status: 'firing'})).toBe(
      '/monitoring?tab=alerts&status=firing',
    );
    expect(buildClusterDetailHref(8, 'nodes')).toBe('/clusters/8?tab=nodes');
    expect(buildHostDetailHref(3)).toBe('/hosts/3');
  });

  it('preserves diagnostic context only on the config tab and rejects arbitrary files', () => {
    const focus = {file: 'hazelcast.yaml', nodeId: 13, role: 'master/worker'};
    const href = buildClusterDetailHref(8, 'configs', focus);
    const params = new URLSearchParams(href.split('?')[1]);
    expect(readConfigFocus(params)).toMatchObject(focus);
    expect(buildClusterDetailHref(8, 'nodes', focus)).toBe('/clusters/8?tab=nodes');
    params.set('configFile', '../../secret.yaml');
    expect(readConfigFocus(params)).toBeUndefined();
    clearConfigFocus(params);
    expect(params.toString()).toBe('tab=configs');
  });

  it('computes alert and job time windows safely', () => {
    const firedAt = '2026-12-10T10:00:00Z';
    const firedMs = Date.parse(firedAt);
    const nowMs = firedMs + 10 * 60 * 1000;
    expect(buildAlertTimeWindow(firedAt, nowMs)).toEqual({
      start: firedMs - 30 * 60 * 1000,
      end: nowMs,
    });

    const jobWin = buildJobTimeWindow(
      '2026-12-10T10:00:00Z',
      '2026-12-10T10:05:00Z',
    );
    expect(jobWin).toEqual({
      start: firedMs - 60 * 1000,
      end: firedMs + 6 * 60 * 1000,
    });
  });

  it('normalizes node, focus, and numeric id parameters', () => {
    expect(normalizeNodeParam('all')).toBe('');
    expect(normalizeNodeParam('  pod-1  ')).toBe('pod-1');
    expect(normalizeFocusMetric('MEM')).toBe('mem');
    expect(normalizeFocusMetric('invalid')).toBe('');
    expect(parsePositiveIntId('42')).toBe(42);
    expect(parsePositiveIntId('0')).toBeUndefined();
    expect(parsePositiveIntId('platform')).toBeUndefined();
  });
});
