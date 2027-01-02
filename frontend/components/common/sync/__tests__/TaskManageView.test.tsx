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

import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {SyncTask, SyncTaskTreeNode} from '@/lib/services/sync/types';
import {TaskManageView} from '../TaskManageView';

const listTasksMock = vi.fn();
const batchTasksMock = vi.fn();
const mockTranslate = (key: string, values?: Record<string, unknown>) =>
  values ? `${key}:${JSON.stringify(values)}` : key;

vi.mock('next-intl', () => ({
  useTranslations: () => mockTranslate,
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    warning: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/lib/services', () => ({
  default: {
    sync: {
      listTasks: (...args: unknown[]) => listTasksMock(...args),
      batchTasks: (...args: unknown[]) => batchTasksMock(...args),
    },
  },
}));

const CLUSTERS: ClusterInfo[] = [
  {
    id: 1,
    name: 'st-prod-hz',
    environment: 'prod',
  } as ClusterInfo,
  {
    id: 2,
    name: 'st-test-01',
    environment: 'test',
  } as ClusterInfo,
];

const TREE: SyncTaskTreeNode[] = [
  {
    id: 10,
    node_type: 'folder',
    name: 'ods_orders',
    description: '',
    cluster_id: 0,
    engine_version: '',
    mode: 'batch',
    status: 'draft',
    content_format: 'hocon',
    job_name: '',
    sort_order: 0,
    current_version: 0,
    children: [],
  },
];

const TASKS: SyncTask[] = [
  {
    id: 101,
    parent_id: 10,
    node_type: 'file',
    name: 'orders_daily.conf',
    folder_path: 'ods_orders',
    description: '',
    cluster_id: 1,
    cluster_name: 'st-prod-hz',
    cluster_environment: 'prod',
    engine_version: '2.3.13',
    mode: 'batch',
    status: 'published',
    unpublished_changes: false,
    content_format: 'hocon',
    content: '',
    job_name: '',
    definition: {},
    sort_order: 0,
    current_version: 1,
    schedule_enabled: false,
    schedule_cron_expr: '0 2 * * *',
    schedule_timezone: 'Asia/Shanghai',
    owner_name: 'panda',
    created_by: 1,
    created_at: '2027-01-02T01:00:00Z',
    updated_at: '2027-01-02T01:00:00Z',
  },
  {
    id: 102,
    parent_id: 10,
    node_type: 'file',
    name: 'ledger_hourly.conf',
    folder_path: 'ods_orders',
    description: '',
    cluster_id: 1,
    cluster_name: 'st-prod-hz',
    cluster_environment: 'prod',
    engine_version: '2.3.13',
    mode: 'batch',
    status: 'published',
    unpublished_changes: false,
    content_format: 'hocon',
    content: '',
    job_name: '',
    definition: {},
    sort_order: 0,
    current_version: 1,
    dolphin_bound: true,
    dolphin_workflow_name: 'wf_finance',
    owner_name: 'alice',
    created_by: 2,
    created_at: '2027-01-02T01:00:00Z',
    updated_at: '2027-01-02T01:00:00Z',
  },
];

describe('TaskManageView', () => {
  beforeEach(() => {
    if (!HTMLElement.prototype.hasPointerCapture) {
      HTMLElement.prototype.hasPointerCapture = () => false;
    }
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = () => {};
    }
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    });
    listTasksMock.mockReset();
    batchTasksMock.mockReset();
    listTasksMock.mockResolvedValue({
      total: TASKS.length,
      items: TASKS,
      publish_counts: {all: 2, draft: 0, dirty: 0, published: 2},
    });
  });

  it('loads tasks, opens preflight with prod confirmation, and executes batch schedule enable', async () => {
    const onMutated = vi.fn();
    const onOpenTask = vi.fn();
    const onExportTasks = vi.fn();

    batchTasksMock
      .mockResolvedValueOnce({
        action: 'enable_schedule',
        dry_run: true,
        total_count: 2,
        eligible_count: 1,
        succeeded_count: 0,
        skipped_count: 1,
        failed_count: 0,
        requires_prod_confirm: true,
        prod_cluster_names: ['st-prod-hz'],
        drop_k8s_override_ids: [],
        published_version_start_ids: [],
        skip_reasons: {dolphin_bound: 1},
        succeeded_ids: [],
        skipped: [{id: 102, name: 'ledger_hourly.conf', reason: 'dolphin_bound'}],
        failures: [],
      })
      .mockResolvedValueOnce({
        action: 'enable_schedule',
        dry_run: false,
        total_count: 2,
        eligible_count: 1,
        succeeded_count: 1,
        skipped_count: 1,
        failed_count: 0,
        requires_prod_confirm: true,
        prod_cluster_names: ['st-prod-hz'],
        drop_k8s_override_ids: [],
        published_version_start_ids: [],
        skip_reasons: {dolphin_bound: 1},
        succeeded_ids: [101],
        skipped: [{id: 102, name: 'ledger_hourly.conf', reason: 'dolphin_bound'}],
        failures: [],
      });

    render(
      <TaskManageView
        clusters={CLUSTERS}
        tree={TREE}
        refreshToken={0}
        onOpenTask={onOpenTask}
        onExportTasks={onExportTasks}
        onCreateTask={vi.fn()}
        onImportBundle={vi.fn()}
        onMutated={onMutated}
      />,
    );

    await screen.findByTestId('task-manage-row-101');
    expect(screen.getByText('orders_daily.conf')).toBeInTheDocument();
    expect(screen.getByText('wf_finance')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('checkbox', {name: 'orders_daily.conf'}));
    fireEvent.click(screen.getByRole('checkbox', {name: 'ledger_hourly.conf'}));

    fireEvent.click(screen.getByTestId('task-batch-enable-schedule'));

    await screen.findByTestId('task-batch-prod-confirm');
    const submitBtn = screen.getByTestId('task-batch-confirm-submit');
    expect(submitBtn).toBeDisabled();

    fireEvent.click(
      screen.getByRole('checkbox', {name: 'taskManageProdConfirmCheck'}),
    );
    expect(submitBtn).toBeEnabled();
    fireEvent.click(submitBtn);

    await waitFor(() => {
      expect(batchTasksMock).toHaveBeenCalledWith({
        action: 'enable_schedule',
        task_ids: [101, 102],
        dry_run: false,
        confirm_production: true,
      });
    });
    expect(onMutated).toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('task-manage-open-101'));
    expect(onOpenTask).toHaveBeenCalledWith(101);
  });

  it('shows published-version notice on batch start and keeps set-cluster unselected initially', async () => {
    listTasksMock.mockResolvedValueOnce({
      total: 1,
      items: [
        {
          ...TASKS[0],
          cluster_id: 2,
          cluster_name: 'st-test-01',
          cluster_environment: 'test',
          unpublished_changes: true,
          last_job_id: 909,
          last_job_status: 'failed',
          last_job_started_at: '2027-01-02T03:00:00Z',
        },
      ],
      publish_counts: {all: 1, draft: 0, dirty: 1, published: 0},
    });
    batchTasksMock
      .mockResolvedValueOnce({
        action: 'start',
        dry_run: true,
        total_count: 1,
        eligible_count: 1,
        succeeded_count: 0,
        skipped_count: 0,
        failed_count: 0,
        requires_prod_confirm: false,
        prod_cluster_names: [],
        drop_k8s_override_ids: [],
        published_version_start_ids: [101],
        skip_reasons: {},
        succeeded_ids: [],
        skipped: [],
        failures: [],
      })
      .mockResolvedValueOnce({
        action: 'start',
        dry_run: false,
        total_count: 1,
        eligible_count: 1,
        succeeded_count: 0,
        skipped_count: 0,
        failed_count: 1,
        requires_prod_confirm: false,
        prod_cluster_names: [],
        drop_k8s_override_ids: [],
        published_version_start_ids: [101],
        skip_reasons: {},
        succeeded_ids: [],
        skipped: [],
        failures: [{id: 101, name: 'orders_daily.conf', message: 'engine unavailable'}],
      });

    render(
      <TaskManageView
        clusters={CLUSTERS}
        tree={TREE}
        refreshToken={0}
        onOpenTask={vi.fn()}
        onExportTasks={vi.fn()}
        onCreateTask={vi.fn()}
        onImportBundle={vi.fn()}
        onMutated={vi.fn()}
      />,
    );

    await screen.findByTestId('task-manage-row-101');
    expect(screen.getByText('taskManageJobStatus_failed')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('checkbox', {name: 'orders_daily.conf'}));
    fireEvent.click(screen.getByTestId('task-batch-set-cluster'));
    expect(batchTasksMock).not.toHaveBeenCalled();
    expect(screen.getByTestId('task-batch-confirm-submit')).toBeDisabled();

    fireEvent.click(screen.getByRole('button', {name: 'cancel'}));
    fireEvent.click(screen.getByTestId('task-batch-start'));

    await screen.findByTestId('task-batch-start-published-notice');
    const confirmSubmit = screen.getByTestId('task-batch-confirm-submit');
    expect(confirmSubmit).toBeEnabled();
    fireEvent.click(confirmSubmit);

    await waitFor(() => {
      expect(batchTasksMock).toHaveBeenCalledWith({
        action: 'start',
        task_ids: [101],
        dry_run: false,
        confirm_production: true,
      });
    });
    expect(screen.getByRole('checkbox', {name: 'orders_daily.conf'})).toBeChecked();
  });

  it('changes page size, resets to page 1, and preserves cross-page selection', async () => {
    listTasksMock.mockResolvedValue({
      total: 120,
      items: TASKS,
      publish_counts: {all: 120, draft: 0, dirty: 0, published: 120},
    });

    render(
      <TaskManageView
        clusters={CLUSTERS}
        tree={TREE}
        refreshToken={0}
        onOpenTask={vi.fn()}
        onExportTasks={vi.fn()}
        onCreateTask={vi.fn()}
        onImportBundle={vi.fn()}
        onMutated={vi.fn()}
      />,
    );

    await screen.findByTestId('task-manage-row-101');
    fireEvent.click(screen.getByRole('checkbox', {name: 'orders_daily.conf'}));

    fireEvent.click(screen.getByTitle('nextPage'));
    await waitFor(() => {
      expect(listTasksMock).toHaveBeenLastCalledWith(
        expect.objectContaining({page: 2, page_size: 50}),
      );
    });

    fireEvent.click(screen.getByTestId('pagination-page-size'));
    fireEvent.click(await screen.findByRole('option', {name: '20'}));

    await waitFor(() => {
      expect(listTasksMock).toHaveBeenLastCalledWith(
        expect.objectContaining({page: 1, page_size: 20}),
      );
    });
    expect(
      screen.getByRole('checkbox', {name: 'orders_daily.conf'}),
    ).toBeChecked();
  });
});
