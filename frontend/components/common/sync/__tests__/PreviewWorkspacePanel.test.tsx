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
import {beforeAll, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {
  SyncJobInstance,
  SyncPreviewDataset,
  SyncPreviewSnapshot,
} from '@/lib/services/sync';
import {PreviewWorkspacePanel} from '../CheckpointPanels';

vi.mock('@/components/common/monaco', () => ({
  MonacoEditor: () => null,
}));

vi.mock('@tanstack/react-virtual', () => ({
  useVirtualizer: ({
    count,
    estimateSize,
  }: {
    count: number;
    estimateSize: () => number;
  }) => ({
    getVirtualItems: () =>
      Array.from({length: count}, (_, index) => ({
        index,
        key: index,
        start: index * estimateSize(),
        end: (index + 1) * estimateSize(),
        size: estimateSize(),
      })),
    getTotalSize: () => count * estimateSize(),
  }),
}));

beforeAll(() => {
  window.matchMedia = vi.fn().mockReturnValue({
    matches: true,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }) as never;
  if (typeof globalThis.ResizeObserver === 'undefined') {
    globalThis.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver;
  }
});

function previewJob(): SyncJobInstance {
  return {
    id: 41,
    task_id: 11,
    task_version: 1,
    run_type: 'preview',
    platform_job_id: 'p-41',
    engine_job_id: 'p-41',
    status: 'finished',
    submit_spec: {cluster_id: 1},
    result_preview: {},
    error_message: '',
    created_by: 1,
    created_at: '2026-02-01T00:00:00Z',
  } as unknown as SyncJobInstance;
}

function previewSnapshot(overrides: Partial<SyncPreviewSnapshot> = {}) {
  return {
    session_id: 1,
    job_instance_id: 41,
    platform_job_id: 'p-41',
    engine_job_id: 'p-41',
    status: 'finished',
    row_limit: 10000,
    total_rows: 2,
    table_count: 1,
    truncated: false,
    tables: [],
    ...overrides,
  } as SyncPreviewSnapshot;
}

function renderPreview(
  overrides: Partial<Parameters<typeof PreviewWorkspacePanel>[0]> = {},
) {
  const datasets: SyncPreviewDataset[] = [
    {
      name: 'db.t1',
      columns: ['id', 'name'],
      rows: [
        {id: 2, name: 'beta'},
        {id: 1, name: 'alpha'},
      ],
      page_size: 20,
      total: 2,
    },
  ];
  const props = {
    job: previewJob(),
    previewSnapshot: null,
    datasets,
    selectedDatasetName: 'db.t1',
    loading: false,
    monacoTheme: 'vs-dark',
    onSelectDataset: vi.fn(),
    ...overrides,
  };
  render(
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
      <PreviewWorkspacePanel {...props} />
    </NextIntlClientProvider>,
  );
  return props;
}

function firstCellTexts() {
  return within(screen.getByRole('table'))
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('cell')[0]?.textContent);
}

describe('PreviewWorkspacePanel', () => {
  it('keeps table chrome when there is no preview job', () => {
    renderPreview({job: null, datasets: []});
    expect(screen.getByText(zh.workbenchStudio.noPreviewJobs)).toBeTruthy();
  });

  it('shows the row count in the footer and sorts preview columns', () => {
    renderPreview();
    expect(firstCellTexts()).toEqual(['2', '1']);

    const rowCount = screen.getByText(
      zh.workbenchStudio.previewRowCount.replace('{count}', '2'),
    );
    expect(rowCount.closest('.studio-data-table__footer')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', {name: 'id'}));
    expect(firstCellTexts()).toEqual(['1', '2']);
  });

  it('keeps the table header while preview data is loading', () => {
    renderPreview({
      loading: true,
      datasets: [
        {name: 'db.t1', columns: ['id', 'name'], rows: [], page_size: 20, total: 0},
      ],
    });
    expect(
      screen.getByLabelText(zh.workbenchStudio.dataTable).getAttribute('aria-busy'),
    ).toBe('true');
    expect(document.querySelectorAll('.animate-pulse').length).toBeGreaterThan(0);
    expect(screen.getByRole('button', {name: 'id'})).toBeTruthy();
    expect(screen.queryByText(zh.workbenchStudio.preparingPreview)).toBeNull();
  });

  it('distinguishes NULL from empty strings', () => {
    renderPreview({
      datasets: [
        {
          name: 'db.t1',
          columns: ['id', 'name'],
          rows: [{id: null, name: ''}],
          page_size: 20,
          total: 1,
        },
      ],
    });
    expect(screen.getByText('NULL')).toBeTruthy();
    expect(
      screen.getByText(zh.workbenchStudio.previewEmptyString),
    ).toBeTruthy();
  });

  it('shows the row-limit hint when the preview snapshot is truncated', () => {
    renderPreview({
      previewSnapshot: previewSnapshot({truncated: true, row_limit: 20}),
    });
    expect(
      screen.getByText(
        zh.workbenchStudio.previewRowLimitReached.replace('{limit}', '20'),
      ),
    ).toBeTruthy();
  });

  it('renders DDL badge, switches between data and schema timeline, and toggles warnings', () => {
    renderPreview({
      previewSnapshot: previewSnapshot({
        warnings: ['Fallback HTTP preview active'],
      }),
      datasets: [
        {
          name: 'db.t1',
          columns: ['id', 'name', 'email'],
          rows: [{id: 1, name: 'alice', email: 'a@example.com'}],
          page_size: 20,
          total: 1,
          schema_change_count: 1,
          schema_changes: [
            {
              id: 7,
              event_index: 2,
              after_row_index: 1,
              schema_version: 2,
              event_type: 'ALTER_TABLE_ADD_COLUMNS',
              is_restore: true,
              statement: 'ALTER TABLE db.t1 ADD COLUMN email VARCHAR(64)',
              before_columns: ['id', 'name'],
              after_columns: ['id', 'name', 'email'],
              occurred_at: '2026-12-11T03:00:00Z',
            },
          ],
        },
      ],
    });

    expect(
      screen.getByText(zh.workbenchStudio.previewDdlBadgeCount.replace('{count}', '1')),
    ).toBeTruthy();
    expect(
      screen.getByText(zh.workbenchStudio.previewSchemaChangeCount.replace('{count}', '1')),
    ).toBeTruthy();

    fireEvent.click(screen.getByTestId('preview-view-ddl'));
    expect(screen.getByText('新增列')).toBeTruthy();
    expect(screen.getByText(zh.workbenchStudio.previewDdlRestoreBadge)).toBeTruthy();
    expect(
      screen.getByText(zh.workbenchStudio.previewDdlSchemaVersion.replace('{version}', '2')),
    ).toBeTruthy();
    expect(
      screen.getByText(zh.workbenchStudio.previewDdlAfterRow.replace('{row}', '1')),
    ).toBeTruthy();
    expect(screen.getByText('email')).toBeTruthy();
    expect(
      screen.getByText('ALTER TABLE db.t1 ADD COLUMN email VARCHAR(64)'),
    ).toBeTruthy();

    fireEvent.click(
      screen.getByRole('button', {
        name: zh.workbenchStudio.previewWarningsButton.replace('{count}', '1'),
      }),
    );
    expect(screen.getByText('Fallback HTTP preview active')).toBeTruthy();
  });

  it('auto-selects schema changes tab when rows are empty but DDL events exist', () => {
    renderPreview({
      datasets: [
        {
          name: 'db.only_ddl',
          columns: [],
          rows: [],
          page_size: 1,
          total: 0,
          schema_change_count: 1,
          schema_changes: [
            {
              id: 9,
              event_index: 1,
              after_row_index: 0,
              schema_version: 2,
              event_type: 'ALTER_TABLE_DROP_COLUMNS',
              statement: 'ALTER TABLE db.only_ddl DROP COLUMN legacy_flag',
              before_columns: ['id', 'legacy_flag'],
              after_columns: ['id'],
              occurred_at: '2026-12-11T03:01:00Z',
            },
          ],
        },
      ],
      selectedDatasetName: 'db.only_ddl',
    });

    const dataCount = within(screen.getByTestId('preview-view-data')).getByText('0');
    const ddlCount = within(screen.getByTestId('preview-view-ddl')).getByText('1');
    for (const count of [dataCount, ddlCount]) {
      expect(count).toHaveClass('font-sans', 'text-xs', 'tabular-nums');
      expect(count).not.toHaveClass('font-mono');
    }
    expect(screen.getByText('删除列')).toBeTruthy();
    expect(screen.getByText('legacy_flag')).toBeTruthy();
    expect(screen.getByText(zh.workbenchStudio.previewDdlBeforeFirstRow)).toBeTruthy();

    fireEvent.click(screen.getByTestId('preview-view-data'));
    expect(screen.getByText(zh.workbenchStudio.previewDdlEmptyDataFallback)).toBeTruthy();
  });

  it('shows loading state instead of false empty DDL and keeps row counts consistent while switching tables', () => {
    renderPreview({
      loading: true,
      selectedDatasetName: 'db.t2',
      datasets: [
        {
          name: 'db.t2',
          columns: [],
          rows: [],
          page_size: 20,
          total: 5,
          schema_change_count: 2,
          schema_changes: [],
        },
      ],
    });

    expect(screen.getByText(zh.workbenchStudio.preparingPreview)).toBeTruthy();
    expect(screen.queryByText(zh.workbenchStudio.previewDdlEmptyDataFallback)).toBeNull();
    expect(
      screen.getByText(zh.workbenchStudio.previewRowCount.replace('{count}', '5')),
    ).toBeTruthy();

    fireEvent.click(screen.getByTestId('preview-view-ddl'));
    expect(screen.queryByText(zh.workbenchStudio.previewNoSchemaChanges)).toBeNull();
    expect(screen.getByText(zh.workbenchStudio.preparingPreview)).toBeTruthy();
  });

  it('shows previewDdlEmptyDataFallback in PreviewDataTable when columns exist but rows are empty', () => {
    renderPreview({
      selectedDatasetName: 'db.t_cols',
      datasets: [
        {
          name: 'db.t_cols',
          columns: ['id', 'name'],
          rows: [],
          page_size: 20,
          total: 0,
          schema_change_count: 1,
          schema_changes: [
            {
              id: 12,
              event_index: 1,
              after_row_index: 0,
              schema_version: 2,
              event_type: 'ADD_COLUMN',
              statement: 'ALTER TABLE db.t_cols ADD COLUMN name VARCHAR(64)',
              before_columns: ['id'],
              after_columns: ['id', 'name'],
            },
          ],
        },
      ],
    });

    fireEvent.click(screen.getByTestId('preview-view-data'));
    expect(screen.getByText(zh.workbenchStudio.previewDdlEmptyDataFallback)).toBeTruthy();
    expect(screen.queryByText(zh.workbenchStudio.noPreviewDataFallback)).toBeNull();
  });

  it('resets viewOverride and warningsExpanded when switching to another preview job', () => {
    const job1 = previewJob();
    const job2 = {...previewJob(), id: 42};
    const datasets: SyncPreviewDataset[] = [
      {
        name: 'db.t1',
        columns: ['id'],
        rows: [{id: 1}],
        page_size: 20,
        total: 1,
        schema_change_count: 1,
        schema_changes: [
          {
            id: 15,
            event_index: 1,
            after_row_index: 1,
            schema_version: 2,
            event_type: 'ADD_COLUMN',
            statement: 'ALTER TABLE db.t1 ADD COLUMN tag VARCHAR(16)',
            before_columns: ['id'],
            after_columns: ['id', 'tag'],
          },
        ],
      },
    ];
    const snapshot = previewSnapshot({warnings: ['Fallback warning']});
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
        <PreviewWorkspacePanel
          job={job1}
          previewSnapshot={snapshot}
          datasets={datasets}
          selectedDatasetName='db.t1'
          loading={false}
          monacoTheme='vs-dark'
          onSelectDataset={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('preview-view-ddl'));
    expect(screen.getByText('新增列')).toBeTruthy();
    fireEvent.click(
      screen.getByRole('button', {
        name: zh.workbenchStudio.previewWarningsButton.replace('{count}', '1'),
      }),
    );
    expect(screen.getByText('Fallback warning')).toBeTruthy();

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
        <PreviewWorkspacePanel
          job={job2}
          previewSnapshot={snapshot}
          datasets={datasets}
          selectedDatasetName='db.t1'
          loading={false}
          monacoTheme='vs-dark'
          onSelectDataset={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    expect(screen.queryByText('ADD_COLUMN')).toBeNull();
    expect(screen.queryByText('Fallback warning')).toBeNull();
    expect(screen.getByRole('table')).toBeTruthy();
  });

  it('shows schema mismatch banner, dataset icon, and footer count only when mismatches exist', () => {
    renderPreview({
      datasets: [
        {
          name: 'db.t1',
          columns: ['id', 'name', '__extra_col_2'],
          rows: [{id: 1, name: 'alpha', __extra_col_2: 'extra'}],
          page_size: 20,
          total: 1,
          schema_mismatch_count: 2,
        },
      ],
    });
    expect(
      screen.getByText(
        zh.workbenchStudio.previewSchemaMismatchBanner.replace('{count}', '2'),
      ),
    ).toBeTruthy();
    expect(
      screen.getByLabelText(
        zh.workbenchStudio.previewSchemaMismatchBadge.replace('{count}', '2'),
      ),
    ).toBeTruthy();
    expect(
      screen.getByText(
        zh.workbenchStudio.previewSchemaMismatchCount.replace('{count}', '2'),
      ),
    ).toBeTruthy();
  });

  it('hides schema mismatch indicators when count is zero', () => {
    renderPreview({
      datasets: [
        {
          name: 'db.t1',
          columns: ['id', 'name'],
          rows: [{id: 1, name: 'alpha'}],
          page_size: 20,
          total: 1,
          schema_mismatch_count: 0,
        },
      ],
    });
    expect(
      screen.queryByText(
        zh.workbenchStudio.previewSchemaMismatchBanner.replace('{count}', '0'),
      ),
    ).toBeNull();
    expect(
      screen.queryByLabelText(
        zh.workbenchStudio.previewSchemaMismatchBadge.replace('{count}', '0'),
      ),
    ).toBeNull();
  });
});
