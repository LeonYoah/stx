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
import {render} from '@testing-library/react';
import {describe, expect, it} from 'vitest';
import {
  LineChart,
  type LineChartDatum,
  type LineChartSeries,
} from '@/components/arc/line-chart/line-chart';
import {
  allocateMemorySeriesColors,
  buildMemoryBytesChart,
  formatByteTick,
  formatCoresTick,
  formatPercentTick,
  formatUsedOfLimit,
} from '@/components/common/observability/memory-chart';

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

const FRONTEND_ROOT = path.resolve(__dirname, '../../..');

describe('overlay z-index hierarchy and LineChart unit deduplication', () => {
  it('enforces z-[70] on ConfirmDialog and legacy dialog bases above Arc Drawer (z-51)', () => {
    const confirmDialogSrc = readFileSync(
      path.join(FRONTEND_ROOT, 'components/common/layout/ConfirmDialog.tsx'),
      'utf8',
    );
    expect(confirmDialogSrc).toContain("overlayClassName='z-[70]!'");
    expect(confirmDialogSrc).toContain('z-[70]!');

    const alertDialogSrc = readFileSync(
      path.join(FRONTEND_ROOT, 'components/ui/alert-dialog.tsx'),
      'utf8',
    );
    expect(alertDialogSrc).toContain('z-[70]');
    expect(alertDialogSrc).not.toContain('z-50');

    const dialogSrc = readFileSync(
      path.join(FRONTEND_ROOT, 'components/ui/dialog.tsx'),
      'utf8',
    );
    expect(dialogSrc).toContain('z-50');
    expect(dialogSrc).not.toContain('z-[70]');

    const selectSrc = readFileSync(
      path.join(FRONTEND_ROOT, 'components/ui/select.tsx'),
      'utf8',
    );
    expect(selectSrc).toContain('z-[60]');
  });

  it('never duplicates % or MB units in LineChart tooltips even when formatValue includes the unit', () => {
    const series: LineChartSeries[] = [
      {key: 'heap', label: 'JVM Heap'},
      {key: 'warn', label: '80% 参考线', dashed: true},
    ];
    const data: LineChartDatum[] = [
      {
        key: 't1',
        label: '16:36',
        axisLabel: '16:36',
        values: {heap: 47.3, warn: 80},
      },
    ];

    const withRedundantUnit = render(
      <LineChart
        label='Heap A'
        unit='%'
        data={data}
        series={series}
        formatValue={(v) => `${v.toFixed(1)}%`}
      />,
    );
    const textA = withRedundantUnit.container.textContent ?? '';
    expect(textA).toContain('47.3%');
    expect(textA).toContain('80.0%');
    expect(textA).not.toContain('% %');
    expect(textA).not.toContain('%%');

    const withoutRedundantUnit = render(
      <LineChart
        label='Heap B'
        unit='%'
        data={data}
        series={series}
        formatValue={(v) => v.toFixed(1)}
      />,
    );
    const textB = withoutRedundantUnit.container.textContent ?? '';
    expect(textB).toContain('47.3%');
    expect(textB).toContain('80.0%');
    expect(textB).not.toContain('47.3 %');

    const mbRender = render(
      <LineChart
        label='Pod Memory'
        unit='MB'
        data={data}
        series={series}
        formatValue={(v) => `${v.toFixed(1)} MB`}
      />,
    );
    const textC = mbRender.container.textContent ?? '';
    expect(textC).toContain('47.3 MB');
    expect(textC).not.toContain('MB MB');
  });

  it('formats memory ticks and builds actual-bytes chart series for K8s targets', () => {
    expect(formatPercentTick(90.6)).toBe('91%');
    expect(formatByteTick(0)).toBe('0');
    expect(formatByteTick(1024 * 1024 * 1024)).toBe('1.0 GB');
    expect(formatCoresTick(0)).toBe('0');
    expect(formatCoresTick(0.5)).toBe('0.5');
    expect(
      formatUsedOfLimit(930 * 1024 * 1024, 1024 * 1024 * 1024),
    ).toBe('930 MB / 1.0 GB');
    expect(formatUsedOfLimit(512 * 1024 * 1024, undefined)).toBe('512 MB');

    const chart = buildMemoryBytesChart({
      containerUsed: [
        {
          key: 'container_mem_bytes',
          label: 'pod-0',
          points: [[1700000000000, 930 * 1024 * 1024]],
        },
      ],
      containerLimit: [
        {
          key: 'container_mem_limit_bytes',
          label: 'pod-0',
          points: [[1700000000000, 1024 * 1024 * 1024]],
        },
      ],
      heapUsed: [
        {
          key: 'heap_used_bytes',
          label: 'pod-0',
          points: [[1700000000000, 512 * 1024 * 1024]],
        },
      ],
      heapMax: [
        {
          key: 'heap_max_bytes',
          label: 'pod-0',
          points: [[1700000000000, 768 * 1024 * 1024]],
        },
      ],
      labels: {
        containerUsed: '容器内存',
        containerLimit: '容器限额',
        heapUsed: 'JVM 堆已用',
        heapMax: 'JVM 堆上限',
      },
      formatLabel: (ts) => String(ts),
      formatAxis: (ts) => String(ts),
      singleTarget: true,
    });

    expect(chart.data).toHaveLength(1);
    expect(chart.series.map((s) => s.label)).toEqual([
      '容器内存',
      '容器限额',
      'JVM 堆已用',
      'JVM 堆上限',
    ]);
    expect(chart.series.find((s) => s.key === 'container_limit')?.dashed).toBe(true);
    expect(chart.series.find((s) => s.key === 'heap_max')?.dashed).toBe(true);
  });

  it('assigns distinct colors to every solid memory series across multi-node containers and JVM heaps', () => {
    const allocated = allocateMemorySeriesColors([
      'container:pod-0#1',
      'container:pod-1#1',
      'heap:pod-0#1',
      'heap:pod-1#1',
    ]);
    expect(new Set(allocated.values()).size).toBe(4);

    const makeSeries = (key: string, label: string, val: number) => ({
      key,
      label,
      points: [[1700000000000, val]] as [number, number][],
    });
    const twoNode = buildMemoryBytesChart({
      containerUsed: [
        makeSeries('container_mem_bytes', 'pod-0', 500),
        makeSeries('container_mem_bytes', 'pod-1', 600),
      ],
      containerLimit: [],
      heapUsed: [
        makeSeries('heap_used_bytes', 'pod-0', 250),
        makeSeries('heap_used_bytes', 'pod-1', 300),
      ],
      heapMax: [],
      labels: {
        containerUsed: '容器内存',
        containerLimit: '容器限额',
        heapUsed: 'JVM 堆已用',
        heapMax: 'JVM 堆上限',
      },
      formatLabel: (ts) => String(ts),
      formatAxis: (ts) => String(ts),
    });
    const solidColorsTwo = twoNode.series
      .filter((s) => !s.dashed)
      .map((s) => s.color);
    expect(solidColorsTwo).toHaveLength(4);
    expect(new Set(solidColorsTwo).size).toBe(4);

    const threeNode = buildMemoryBytesChart({
      containerUsed: [
        makeSeries('container_mem_bytes', 'pod-0', 500),
        makeSeries('container_mem_bytes', 'pod-1', 600),
        makeSeries('container_mem_bytes', 'pod-2', 700),
      ],
      containerLimit: [],
      heapUsed: [
        makeSeries('heap_used_bytes', 'pod-0', 250),
        makeSeries('heap_used_bytes', 'pod-1', 300),
        makeSeries('heap_used_bytes', 'pod-2', 350),
      ],
      heapMax: [],
      labels: {
        containerUsed: '容器内存',
        containerLimit: '容器限额',
        heapUsed: 'JVM 堆已用',
        heapMax: 'JVM 堆上限',
      },
      formatLabel: (ts) => String(ts),
      formatAxis: (ts) => String(ts),
    });
    const solidColorsThree = threeNode.series
      .filter((s) => !s.dashed)
      .map((s) => s.color);
    expect(solidColorsThree).toHaveLength(6);
    expect(new Set(solidColorsThree).size).toBe(6);
  });
});
