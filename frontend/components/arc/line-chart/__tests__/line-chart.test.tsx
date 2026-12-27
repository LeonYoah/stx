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

import {fireEvent, render, screen, waitFor, within} from '@testing-library/react';
import {describe, expect, it, vi} from 'vitest';

const motionAnimateSpy = vi.hoisted(() => vi.fn());
vi.mock('motion/react', async () => {
  const actual = await vi.importActual<typeof import('motion/react')>('motion/react');
  return {
    ...actual,
    animate: (...args: Parameters<typeof actual.animate>) => {
      motionAnimateSpy(...args);
      return actual.animate(...args);
    },
  };
});

import {
  LineChart,
  MAX_SR_TABLE_ROWS,
  segmentsFor,
  type LineChartDatum,
  type LineChartSeries,
} from '../line-chart';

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

const makeSeries = (count: number): LineChartSeries[] =>
  Array.from({length: count}, (_, idx) => ({
    key: `s${idx + 1}`,
    label: idx === 0 ? "mapped - 'non-volatile memory'" : `Series ${idx + 1}`,
  }));

const makeData = (series: LineChartSeries[]): LineChartDatum[] => [
  {
    key: 't1',
    label: '10:00',
    axisLabel: '10:00',
    values: Object.fromEntries(series.map((s, idx) => [s.key, (idx + 1) * 10])),
  },
  {
    key: 't2',
    label: '10:05',
    axisLabel: '10:05',
    values: Object.fromEntries(series.map((s, idx) => [s.key, (idx + 1) * 15])),
  },
];

describe('LineChart multi-series legend', () => {
  it('legendPosition="bottom" renders the legend below the plot slider and exposes title for long labels', () => {
    const series = makeSeries(3);
    render(
      <LineChart
        label='Buffer Pool'
        data={makeData(series)}
        series={series}
        legendPosition='bottom'
      />,
    );

    const slider = screen.getByRole('slider');
    const legendGroup = screen.getByRole('group', {name: 'Buffer Pool series'});
    const pos = slider.compareDocumentPosition(legendGroup);
    expect(pos & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    const longToggle = within(legendGroup).getByRole('button', {
      name: "mapped - 'non-volatile memory'",
    });
    expect(longToggle).toHaveAttribute('title', "mapped - 'non-volatile memory'");
  });

  it('collapses overflowing legend toggles into a +N popover and forwards selection changes', () => {
    const series = makeSeries(8);
    const onHiddenSeriesChange = vi.fn();
    render(
      <LineChart
        label='Non-heap'
        data={makeData(series)}
        series={series}
        maxLegendItems={4}
        moreLabel={(count) => `+${count} 更多`}
        onHiddenSeriesChange={onHiddenSeriesChange}
      />,
    );

    const legendGroup = screen.getByRole('group', {name: 'Non-heap series'});
    expect(
      within(legendGroup).getByRole('button', {name: 'Series 4'}),
    ).toBeInTheDocument();
    expect(
      within(legendGroup).queryByRole('button', {name: 'Series 5'}),
    ).not.toBeInTheDocument();

    const moreBtn = screen.getByTestId('line-chart-legend-more');
    expect(moreBtn).toHaveTextContent('+4 更多');

    fireEvent.click(moreBtn);
    const item7 = screen.getByRole('button', {name: 'Series 7'});
    fireEvent.click(item7);
    expect(onHiddenSeriesChange).toHaveBeenCalledWith(['s7']);
  });

  it('keeps the legend as a restore control when the only remaining series is hidden', () => {
    const series = makeSeries(1);
    const onHiddenSeriesChange = vi.fn();
    render(
      <LineChart
        label='Classes'
        data={makeData(series)}
        series={series}
        defaultHiddenSeries={['s1']}
        emptySelectionLabel='请至少选择一条曲线'
        onHiddenSeriesChange={onHiddenSeriesChange}
      />,
    );

    const legendGroup = screen.getByRole('group', {name: 'Classes series'});
    const toggle = within(legendGroup).getByRole('button', {
      name: "mapped - 'non-volatile memory'",
    });
    expect(toggle).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByText('请至少选择一条曲线')).toBeInTheDocument();

    fireEvent.click(toggle);
    expect(onHiddenSeriesChange).toHaveBeenCalledWith([]);
  });

  it('shows emptySelectionLabel when all series are hidden and restores on reset', async () => {
    const series = makeSeries(3);
    render(
      <LineChart
        label='Heap'
        data={makeData(series)}
        series={series}
        clearLabel='清空'
        resetLabel='全选'
        emptySelectionLabel='请至少选择一条曲线'
      />,
    );

    fireEvent.click(screen.getByRole('button', {name: '清空'}));
    expect(screen.getByText('请至少选择一条曲线')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', {name: '全选'}));
    expect(screen.getByRole('button', {name: 'Series 2'})).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    await waitFor(() =>
      expect(screen.queryByText('请至少选择一条曲线')).not.toBeInTheDocument(),
    );
  });
});

describe('LineChart gaps, tooltips, and single-point markers', () => {
  it('splits segments on undefined/null gaps and keeps isolated points as single-point segments', () => {
    expect(segmentsFor([42], true)).toEqual([[[0.5, 42]]]);
    expect(segmentsFor([undefined, undefined, 42, undefined], true)).toEqual([
      [[2 / 3, 42]],
    ]);
    const split = segmentsFor([10, 20, undefined, null, 30, 40], false);
    expect(split).toHaveLength(2);
    expect(split[0]).toEqual([[0, 10], [0.2, 20]]);
    expect(split[1]).toEqual([[0.8, 30], [1, 40]]);
  });

  it('renders a point marker without a full-width horizontal path for a single valid point', () => {
    const originalClientWidth = Object.getOwnPropertyDescriptor(
      HTMLElement.prototype,
      'clientWidth',
    );
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: () => 400,
    });
    try {
      const {container} = render(
        <LineChart
          label='Single Point'
          series={[{key: 'v', label: 'Value'}]}
          data={[
            {key: '0', label: '10:00', axisLabel: '10:00', values: {v: undefined}},
            {key: '1', label: '10:05', axisLabel: '10:05', values: {v: 64}},
            {key: '2', label: '10:10', axisLabel: '10:10', values: {v: undefined}},
          ]}
        />,
      );
      const markers = container.querySelectorAll('circle[data-point-marker="true"]');
      expect(markers).toHaveLength(1);
      const linePath = container.querySelector('path[data-series="v"]:not([class*="area"])');
      expect(linePath?.getAttribute('d')).toBe('');
    } finally {
      if (originalClientWidth) {
        Object.defineProperty(HTMLElement.prototype, 'clientWidth', originalClientWidth);
      } else {
        delete (HTMLElement.prototype as {clientWidth?: number}).clientWidth;
      }
    }
  });

  it('displays "-" in tooltip and marks hover dot missing for undefined staggered series values', () => {
    const series: LineChartSeries[] = [
      {key: 'a', label: 'Node A'},
      {key: 'b', label: 'Node B'},
    ];
    const data: LineChartDatum[] = [
      {key: '0', label: '10:00', axisLabel: '10:00', values: {a: 50, b: undefined}},
      {key: '1', label: '10:05', axisLabel: '10:05', values: {a: undefined, b: 80}},
    ];
    const {container} = render(
      <LineChart label='Staggered' series={series} data={data} unit='%' />,
    );
    const slider = screen.getByRole('slider');
    fireEvent.keyDown(slider, {key: 'Home'});
    expect(slider.getAttribute('aria-valuetext')).toContain('Node A 50%');
    expect(slider.getAttribute('aria-valuetext')).toContain('Node B -');
    const dotA = container.querySelector('circle[data-hover-dot="true"][data-series="a"]');
    const dotB = container.querySelector('circle[data-hover-dot="true"][data-series="b"]');
    expect(dotA?.getAttribute('data-missing')).toBeNull();
    expect(dotB?.getAttribute('data-missing')).toBe('true');

    fireEvent.keyDown(slider, {key: 'End'});
    expect(slider.getAttribute('aria-valuetext')).toContain('Node A -');
    expect(slider.getAttribute('aria-valuetext')).toContain('Node B 80%');
    expect(dotA?.getAttribute('data-missing')).toBe('true');
    expect(dotB?.getAttribute('data-missing')).toBeNull();
  });

  it('downsamples srOnly accessible table rows to MAX_SR_TABLE_ROWS while preserving first and last points', () => {
    const series = makeSeries(2);
    const denseData: LineChartDatum[] = Array.from({length: 240}, (_, idx) => ({
      key: `k-${idx}`,
      label: `T${idx}`,
      axisLabel: idx === 0 || idx === 239 ? `T${idx}` : undefined,
      values: {s1: idx, s2: idx * 2},
    }));

    const {container} = render(
      <LineChart label='Dense' series={series} data={denseData} />,
    );
    const rows = container.querySelectorAll('table tbody tr');
    expect(rows.length).toBeLessThanOrEqual(MAX_SR_TABLE_ROWS);
    expect(rows[0]?.querySelector('th')?.textContent).toBe('T0');
    expect(rows[rows.length - 1]?.querySelector('th')?.textContent).toBe('T239');
  });

  it('skips JS frame-by-frame morph interpolation when visible series > 4 or points > 120', () => {
    const originalClientWidth = Object.getOwnPropertyDescriptor(
      HTMLElement.prototype,
      'clientWidth',
    );
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: () => 400,
    });
    try {
      const fiveSeries = makeSeries(5);
      const dataA: LineChartDatum[] = Array.from({length: 10}, (_, i) => ({
        key: `a-${i}`,
        label: `A${i}`,
        values: Object.fromEntries(fiveSeries.map((s, idx) => [s.key, i + idx])),
      }));
      const dataB: LineChartDatum[] = Array.from({length: 10}, (_, i) => ({
        key: `b-${i}`,
        label: `B${i}`,
        values: Object.fromEntries(fiveSeries.map((s, idx) => [s.key, i * 2 + idx])),
      }));

      const {rerender} = render(
        <LineChart label='Many Series' series={fiveSeries} data={dataA} />,
      );
      motionAnimateSpy.mockClear();
      rerender(<LineChart label='Many Series' series={fiveSeries} data={dataB} />);
      const morphCallsMany = motionAnimateSpy.mock.calls.filter(
        (call) => call[0] === 0 && call[1] === 1,
      );
      expect(morphCallsMany).toHaveLength(0);

      const twoSeries = makeSeries(2);
      const denseA: LineChartDatum[] = Array.from({length: 240}, (_, i) => ({
        key: `da-${i}`,
        label: `DA${i}`,
        values: {s1: i, s2: i + 1},
      }));
      const denseB: LineChartDatum[] = Array.from({length: 240}, (_, i) => ({
        key: `db-${i}`,
        label: `DB${i}`,
        values: {s1: i * 2, s2: i + 5},
      }));

      const viewDense = render(
        <LineChart label='Dense Series' series={twoSeries} data={denseA} />,
      );
      motionAnimateSpy.mockClear();
      viewDense.rerender(
        <LineChart label='Dense Series' series={twoSeries} data={denseB} />,
      );
      const morphCallsDense = motionAnimateSpy.mock.calls.filter(
        (call) => call[0] === 0 && call[1] === 1,
      );
      expect(morphCallsDense).toHaveLength(0);
    } finally {
      if (originalClientWidth) {
        Object.defineProperty(HTMLElement.prototype, 'clientWidth', originalClientWidth);
      } else {
        delete (HTMLElement.prototype as {clientWidth?: number}).clientWidth;
      }
    }
  });
});
