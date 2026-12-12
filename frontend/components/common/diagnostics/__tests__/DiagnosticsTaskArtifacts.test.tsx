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

import {render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {DiagnosticsTaskArtifacts} from '../DiagnosticsTaskArtifacts';

if (typeof globalThis.IntersectionObserver === 'undefined') {
  globalThis.IntersectionObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof IntersectionObserver;
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

const listTaskArtifacts = vi.hoisted(() => vi.fn());
const readTaskArtifactText = vi.hoisted(() => vi.fn());
const getTaskFileUrl = vi.hoisted(() =>
  vi.fn((taskId: number, path: string) => `/tasks/${taskId}/files/${path}`),
);

vi.mock('@/lib/services', () => ({
  default: {
    diagnostics: {
      listTaskArtifacts,
      readTaskArtifactText,
      getTaskFileUrl,
    },
  },
}));

describe('DiagnosticsTaskArtifacts', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    listTaskArtifacts.mockResolvedValue({
      items: [
        {path: 'jvm-live/thread-cpu-host-1-worker.json', size: 100},
        {path: 'jvm-live/gc-stat-host-1-worker.json', size: 100},
        {path: 'jvm-live/vm-info-host-1-worker.json', size: 100},
        {path: 'manifest.json', size: 50},
      ],
    });
    readTaskArtifactText.mockImplementation((_taskId: number, path: string) => {
      if (path.includes('thread-cpu')) {
        return Promise.resolve(
          JSON.stringify({
            status: 'created',
            host_name: 'worker-a',
            sort_by: 'cpu_time',
            rows: [
              {
                tid: 42,
                nid: '0x2a',
                name: 'hot-worker-thread',
                cpu_percent: 91.5,
                total_cpu_seconds: 1.8,
                state: 'R',
                stack: 'java.lang.Thread.run',
              },
            ],
          }),
        );
      }
      if (path.includes('gc-stat')) {
        return Promise.resolve(
          JSON.stringify({
            status: 'created',
            host_name: 'worker-a',
            samples: [
              {
                index: 1,
                s0: 0,
                s1: 0,
                e: 20,
                o: 80,
                m: 90,
                ygc: 3,
                ygct: 0.2,
                fgc: 1,
                fgct: 0.4,
                lgcc: 'Allocation Failure',
                gcc: 'Allocation Failure',
              },
            ],
            summary: {
              o: 80,
              ygc_delta: 2,
              fgc_delta: 1,
              last_gcc: 'Allocation Failure',
            },
          }),
        );
      }
      return Promise.resolve(
        JSON.stringify({
          status: 'created',
          host_name: 'worker-a',
          flags: '-Xms1g -Xmx1g -XX:+UseG1GC',
          uptime: '12.345 seconds',
          command_line: 'java -jar seatunnel.jar',
          summary: {java_version: '17.0.21'},
        }),
      );
    });
  });

  it('renders structured JVM results and artifact files from a diagnostic task', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiagnosticsTaskArtifacts taskId={91} />
      </NextIntlClientProvider>,
    );

    expect(await screen.findByText('hot-worker-thread')).toBeTruthy();
    expect(screen.getByText('0x2a')).toBeTruthy();
    expect(screen.getByText(/累计 CPU 时间/)).toBeTruthy();
    expect(screen.getByText(/java\.lang\.Thread\.run/)).toBeTruthy();
    const trend = screen.getByTestId('gc-utilization-trend');
    expect(trend).toBeTruthy();
    expect(screen.getByRole('button', {name: '老年代 (O)'})).toBeTruthy();
    expect(screen.getByRole('button', {name: 'Eden (E)'})).toBeTruthy();
    expect(screen.getByRole('button', {name: 'Metaspace (M)'})).toBeTruthy();
    expect(screen.getAllByText('Allocation Failure').length).toBeGreaterThan(0);
    expect(screen.getByText('17.0.21')).toBeTruthy();
    expect(screen.getByText('-Xms1g -Xmx1g · G1GC')).toBeTruthy();
    expect(screen.getByText('manifest.json')).toBeTruthy();
    expect(getTaskFileUrl).toHaveBeenCalledWith(91, 'manifest.json');
  });

  it('handles nullable JDK 17/21 GC metrics, non-json exclusion, and vm_info system_properties', async () => {
    listTaskArtifacts.mockResolvedValueOnce({
      items: [
        {path: 'jvm-live/gc-stat-jdk17.json', size: 120},
        {path: 'jvm-live/gc-stat-raw.log', size: 80},
        {path: 'jvm-live/vm-info-jdk17.json', size: 140},
      ],
    });
    readTaskArtifactText.mockImplementation((_taskId: number, path: string) => {
      if (path.includes('gc-stat-jdk17')) {
        return Promise.resolve(
          JSON.stringify({
            status: 'created',
            host_name: 'worker-b',
            samples: [
              {
                index: 0,
                s0: null,
                s1: 12.5,
                e: 45,
                o: 60,
                m: 85,
                ygc: 4,
                ygct: 0.1,
                cgc: 2,
                cgct: 0.05,
                fgc: 0,
                fgct: 0,
                gct: 0.15,
                lgcc: 'G1 Evacuation Pause',
                gcc: 'No GC',
              },
            ],
          }),
        );
      }
      return Promise.resolve(
        JSON.stringify({
          status: 'created',
          host_name: 'worker-b',
          summary: {java_version: '21.0.3'},
          system_properties_note: 'Redacted 2 properties',
          system_properties: 'java.version=21.0.3\nos.name=Linux',
        }),
      );
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiagnosticsTaskArtifacts taskId={92} />
      </NextIntlClientProvider>,
    );

    expect(await screen.findByText('CGC')).toBeTruthy();
    expect(screen.getByText('CGCT')).toBeTruthy();
    expect(screen.getByText('GCT')).toBeTruthy();
    expect(screen.getByText('Redacted 2 properties')).toBeTruthy();
    expect(screen.getAllByText('系统属性').length).toBeGreaterThan(0);
    expect(readTaskArtifactText).not.toHaveBeenCalledWith(
      92,
      'jvm-live/gc-stat-raw.log',
      expect.anything(),
    );
  });
});
