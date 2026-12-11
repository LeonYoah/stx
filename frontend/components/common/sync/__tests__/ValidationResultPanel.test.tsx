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

import {fireEvent, render, screen, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';
import zhMessages from '@/lib/i18n/locales/zh.json';
import {
  ValidationResultPanel,
  type ValidationResultPanelProps,
} from '../StudioDialogs';
import {findCheckEditorLine} from '../validation-result-utils';
import type {SyncValidateResult, SyncValidationCheck} from '@/lib/services/sync';

function renderPanel(
  result: SyncValidateResult | null,
  extra?: Partial<ValidationResultPanelProps>,
) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zhMessages}>
      <ValidationResultPanel result={result} {...extra} />
    </NextIntlClientProvider>,
  );
}

function makeJdbcChecks(count: number): SyncValidationCheck[] {
  return Array.from({length: count}, (_, i) => ({
    node_id: `source-${i}`,
    kind: 'source',
    connector_type: `Source[${i}]-Jdbc`,
    target: 'jdbc:mysql://127.0.0.1:3307/stx_e2e?useSSL=false',
    probe_method: 'dry-run-spi',
    status: 'success',
    message: 'Connection and metadata probed successfully via official DryRun SPI.',
    duration_ms: 18,
  }));
}

describe('ValidationResultPanel', () => {
  it('renders undefined-variable results whose warnings are null', () => {
    const result = {
      valid: false,
      errors: [
        'sync: undefined template variable: {{sink_parallelism}} (未在任务自定义变量或全局变量中配置)',
      ],
      warnings: null,
      summary: 'Connection test failed: undefined template variable.',
      detected_vars: ['sink_parallelism'],
    } as unknown as SyncValidateResult;

    renderPanel(result);

    expect(screen.getByText(/sink_parallelism/)).toBeInTheDocument();
  });

  it('tolerates null errors, warnings and checks together and renders empty state for null result', () => {
    const result = {
      valid: true,
      errors: null,
      warnings: null,
      checks: null,
      summary: '',
    } as unknown as SyncValidateResult;

    expect(() => renderPanel(result)).not.toThrow();

    renderPanel(null);
    expect(screen.getByText('暂无校验结果')).toBeInTheDocument();
  });

  it('groups shared targets by default when many nodes share one endpoint, localizes status, and formats sub-second duration in ms', () => {
    const result: SyncValidateResult = {
      valid: true,
      errors: [],
      warnings: [],
      summary: 'Config validation and connection test passed.',
      checks: makeJdbcChecks(8),
    };

    renderPanel(result);

    expect(
      screen.queryByText('Config validation and connection test passed.'),
    ).toBeNull();
    expect(screen.queryByText(/^Success$/i)).toBeNull();
    expect(screen.getByTestId('validation-grouped-list')).toBeInTheDocument();
    expect(screen.getAllByText('8/8 已连通').length).toBeGreaterThan(0);
    expect(screen.getAllByText('18 ms').length).toBeGreaterThan(0);
    expect(screen.queryByText('0.0 秒')).toBeNull();

    fireEvent.click(screen.getByRole('button', {name: '按节点'}));
    expect(screen.getByTestId('validation-flat-list')).toBeInTheDocument();
    expect(screen.getByTestId('validation-check-row-0')).toBeInTheDocument();
  });

  it('sorts failed checks to the top, expands them by default, and supports status filter, search, and clear filter', () => {
    const checks: SyncValidationCheck[] = [
      {
        node_id: 'source-0',
        kind: 'source',
        connector_type: 'Source[0]-Jdbc',
        target: 'jdbc:mysql://127.0.0.1:3307/db_a',
        probe_method: 'dry-run-spi',
        status: 'success',
        message: 'Connected cleanly',
        duration_ms: 1500,
      },
      {
        node_id: 'sink-0',
        kind: 'sink',
        connector_type: 'Sink[0]-Kafka',
        target: 'kafka-broker:9092/orders',
        probe_method: 'dry-run-spi',
        status: 'failed',
        message: 'Authentication failed for user admin',
        duration_ms: 42,
      },
    ];

    renderPanel({
      valid: false,
      errors: [],
      warnings: [],
      summary: 'Connection test failed.',
      checks,
    });

    const rows = screen.getAllByTestId(/^validation-check-row-/);
    expect(rows[0]).toHaveAttribute('data-testid', 'validation-check-row-1');
    expect(
      screen.getByText('Authentication failed for user admin'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Connected cleanly')).toBeNull();
    expect(screen.getByText('42 ms')).toBeInTheDocument();
    expect(screen.getByText('1.5 秒')).toBeInTheDocument();

    fireEvent.click(within(rows[1]).getByRole('button'));
    expect(screen.getByText('Connected cleanly')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', {name: /失败 1/}));
    expect(screen.getAllByTestId(/^validation-check-row-/)).toHaveLength(1);

    const search = screen.getByRole('searchbox');
    fireEvent.change(search, {target: {value: 'non-existent-node'}});
    expect(screen.getByText('未找到匹配的连接检查')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', {name: '清空筛选'}));
    expect(screen.getAllByTestId(/^validation-check-row-/)).toHaveLength(2);
  });

  it('triggers retest and locates matching HOCON lines in the editor', () => {
    const hocon = [
      'env {',
      '  job.mode = "BATCH"',
      '}',
      'source {',
      '  Jdbc {',
      '    url = "jdbc:mysql://127.0.0.1:3307/a"',
      '  }',
      '  Jdbc {',
      '    url = "jdbc:mysql://127.0.0.1:3307/b"',
      '  }',
      '}',
      'sink {',
      '  Console {',
      '  }',
      '}',
    ].join('\n');

    const checks: SyncValidationCheck[] = [
      {
        node_id: 'source-1',
        kind: 'source',
        connector_type: 'Source[1]-Jdbc',
        target: 'jdbc:mysql://127.0.0.1:3307/b',
        status: 'success',
        message: 'ok',
      },
      {
        node_id: 'sink-0',
        kind: 'sink',
        connector_type: 'Sink[0]-Console',
        status: 'success',
        message: 'ok',
      },
    ];

    expect(findCheckEditorLine(hocon, checks[0])).toBe(8);
    expect(findCheckEditorLine(hocon, checks[1])).toBe(13);

    const onRetest = vi.fn();
    const onLocateCheck = vi.fn();

    renderPanel(
      {
        valid: true,
        errors: [],
        warnings: [],
        summary: '',
        checks,
      },
      {
        onRetest,
        resolveEditorLine: (check) => findCheckEditorLine(hocon, check),
        onLocateCheck,
      },
    );

    fireEvent.click(screen.getByTestId('validation-retest-btn'));
    expect(onRetest).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('validation-locate-0'));
    expect(onLocateCheck).toHaveBeenCalledWith(checks[0], 8);
  });

  it('deduplicates check-covered errors and summarizes skipped checks without misleading 0/N connected', () => {
    renderPanel({
      valid: false,
      errors: ['Sink[0]-Jdbc 连接失败: Communications link failure'],
      warnings: [],
      summary: 'Config validation or connection test did not pass.',
      checks: [
        {
          node_id: 'source-0',
          kind: 'source',
          connector_type: 'Source[0]-FakeSource',
          target: '',
          status: 'skipped',
          severity: 'info',
          message: '无需连接测试',
        },
        {
          node_id: 'sink-0',
          kind: 'sink',
          connector_type: 'Sink[0]-Jdbc',
          target: 'jdbc:mysql://127.0.0.1:3307/stx_e2e',
          status: 'failed',
          message: 'Communications link failure',
        },
      ],
    });

    expect(screen.getByText('2 项检查')).toBeInTheDocument();
    expect(screen.getByText('1 无需测试')).toBeInTheDocument();
    expect(screen.queryByText('0/2 已连通')).toBeNull();
    expect(
      screen.queryByText('Sink[0]-Jdbc 连接失败: Communications link failure'),
    ).toBeNull();
    expect(screen.getByText('Communications link failure')).toBeInTheDocument();
    expect(screen.getByRole('button', {name: /无需测试 1/})).toBeInTheDocument();
  });
});
