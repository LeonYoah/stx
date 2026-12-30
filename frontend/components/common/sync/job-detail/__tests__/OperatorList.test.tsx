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

import {fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {afterEach, describe, expect, it} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {buildMetricIndex, type DagVertex, type MetricIndex} from '../dag-model';
import {withSourceTables} from '../source-tables';
import {OperatorList} from '../OperatorList';
import {operatorAccent, operatorBadgeTone} from '../operator-style';
import motion from '@/components/icons/animated/motion.module.css';

const originalOffsetHeight = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'offsetHeight',
);
const originalOffsetWidth = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'offsetWidth',
);

function mockLayoutMetrics() {
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.hasAttribute('data-index') ? 31 : 400;
    },
  });
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', {
    configurable: true,
    get() {
      return 800;
    },
  });
}

afterEach(() => {
  if (originalOffsetHeight) {
    Object.defineProperty(
      HTMLElement.prototype,
      'offsetHeight',
      originalOffsetHeight,
    );
  }
  if (originalOffsetWidth) {
    Object.defineProperty(
      HTMLElement.prototype,
      'offsetWidth',
      originalOffsetWidth,
    );
  }
});

function vertices(count: number): DagVertex[] {
  return Array.from({length: count}, (_, index) => ({
    vertexId: index + 1,
    type: 'source',
    displayName: `Source[${index}]-Jdbc`,
    connector: 'Jdbc',
    rawName: `Source[${index}]-Jdbc`,
    metricPrefix: `Source[${index}]`,
    tablePaths: [`db.table_${index}`],
  }));
}

function renderList(
  count: number,
  mode: 'plan' | 'runtime' = 'plan',
  metricIndex?: MetricIndex,
) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <OperatorList
        vertices={vertices(count)}
        mode={mode}
        metricIndex={metricIndex}
        selectedVertexId={null}
        onSelectVertex={() => {}}
      />
    </NextIntlClientProvider>,
  );
}

describe('OperatorList', () => {
  it('uses the same operator palette for interactive rows, badges and both minimap themes', () => {
    mockLayoutMetrics();
    const roles = [
      ['SOURCE', 'blue', '600', motion.operatorArrow],
      ['Transform', 'purple', '600', motion.shuffleUp],
      [' sink ', 'cyan', '700', motion.operatorArrow],
    ];
    const list = vertices(4).map((vertex, i) => ({...vertex, type: roles[i]?.[0] ?? 'other'}));
    const {container} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <OperatorList vertices={list} mode='plan' selectedVertexId={null} onSelectVertex={() => {}} />
      </NextIntlClientProvider>,
    );
    const rows = container.querySelectorAll('tbody tr[data-icon-hover]');
    expect(rows).toHaveLength(4);
    roles.forEach(([type, color, shade, part], i) => {
      const svg = rows[i].querySelector('svg');
      expect(svg).toHaveClass(motion.svg, `text-${color}-${shade}`, `dark:text-${color}-400`);
      expect(svg?.querySelector(`.${part}`)).toBeTruthy();
      expect(operatorBadgeTone(type)).toContain(`bg-${color}-`);
      expect(operatorAccent(type, 'light')).toBe(`var(--color-${color}-${shade})`);
      expect(operatorAccent(type, 'dark')).toBe(`var(--color-${color}-400)`);
    });
    expect(rows[3].querySelector('svg')).toHaveClass('lucide-box', 'text-muted-foreground');
    expect(operatorBadgeTone('other')).toContain('text-muted-foreground');
    expect(operatorAccent('other')).toBe('var(--muted-foreground)');
  });

  it('virtualizes large operator lists', () => {
    mockLayoutMetrics();
    const {container} = renderList(500);
    expect(screen.getByText('Source[0]-Jdbc')).toBeInTheDocument();
    expect(screen.queryByText('Source[499]-Jdbc')).not.toBeInTheDocument();
    expect(container.querySelectorAll('tbody tr').length).toBeLessThan(80);
  });

  it('keeps small lists fully visible', () => {
    mockLayoutMetrics();
    const {container} = renderList(10);
    expect(screen.getByText('Source[9]-Jdbc')).toBeInTheDocument();
    expect(container.querySelectorAll('tbody tr').length).toBe(10);
  });

  it('spans runtime padding across the visible columns', () => {
    mockLayoutMetrics();
    const {container} = renderList(500, 'runtime');
    const paddingCell = container.querySelector('tbody tr[aria-hidden="true"] td');
    expect(paddingCell).toHaveAttribute('colspan', '10');
  });

  it('formats runtime operator QPS with localized rows-per-second unit', () => {
    mockLayoutMetrics();
    const list = vertices(1);
    const metricIndex = buildMetricIndex({SourceReceivedQPS: 120}, list);
    renderList(1, 'runtime', metricIndex);
    expect(screen.getByText('120 行/秒')).toBeInTheDocument();
    expect(screen.queryByText('120/s')).toBeNull();
  });
  it('sorts and renders the actual source count, not the number of logical outputs', () => {
    mockLayoutMetrics();
    const list = vertices(3);
    list[0].tablePaths = ['db.a', 'db.b'];
    list[1].tablePaths = ['default.default.default'];
    list[2].tablePaths = ['default.default.default'];
    list[1].sourceMetadata = {
      source: {plugin: 'Jdbc', configIndex: 1, actionName: list[1].displayName},
      observedAt: '', scope: 'selected', coverage: 'complete', origin: 'catalog', totalCount: 8, knownCount: 8,
      objects: Array.from({length: 8}, (_, i) => ({
        kind: 'table', name: `t${i}`, fullName: `db.t${i}`,
        schema: {coverage: 'unknown', primaryKey: null, columns: []},
      })),
    };
    const graph = withSourceTables({vertices: list, edges: [], envOptions: {}});
    const {container} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <OperatorList vertices={graph.vertices} mode='plan' selectedVertexId={null} onSelectVertex={() => {}} />
      </NextIntlClientProvider>,
    );
    fireEvent.click(screen.getByRole('button', {name: zh.workbenchStudio.jobDetail.col.tables}));
    expect([...container.querySelectorAll('tbody tr td:last-child')].map(cell => cell.textContent)).toEqual(['8', '2', '—']);
  });
});
