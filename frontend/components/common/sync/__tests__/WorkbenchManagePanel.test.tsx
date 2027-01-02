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

import {useState} from 'react';
import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {SyncTask, SyncTaskTreeNode} from '@/lib/services/sync/types';
import {
  WorkbenchManagePanel,
  type WorkbenchManageTab,
} from '../WorkbenchManagePanel';

const listTasksMock = vi.fn();
const listJobsMock = vi.fn();
const getJobSparklinesMock = vi.fn();
const mockTranslate = (key: string, values?: Record<string, unknown>) =>
  values ? `${key}:${JSON.stringify(values)}` : key;

vi.mock('next-intl', () => ({
  useTranslations: () => mockTranslate,
  useFormatter: () => ({
    dateTime: (d: Date) => d.toISOString(),
  }),
}));

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: vi.fn(), replace: vi.fn(), prefetch: vi.fn()}),
  useSearchParams: () => new URLSearchParams(),
}));

vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({
    user: {id: 1, username: 'admin', nickname: 'Admin', is_admin: true},
  }),
}));

vi.mock('@/lib/toast', () => ({
  toast: {success: vi.fn(), warning: vi.fn(), error: vi.fn()},
}));

vi.mock('@/lib/services', () => ({
  default: {
    sync: {
      listTasks: (...args: unknown[]) => listTasksMock(...args),
      listJobs: (...args: unknown[]) => listJobsMock(...args),
      getJobSparklines: (...args: unknown[]) => getJobSparklinesMock(...args),
    },
    monitoring: {
      listNotifiableUsers: vi.fn().mockResolvedValue({users: []}),
    },
  },
}));

vi.mock('@/components/common/sync/job-table/JobDetailHost', () => ({
  JobDetailHost: () => null,
}));

const CLUSTERS: ClusterInfo[] = [
  {id: 1, name: 'st-prod-hz', environment: 'prod'} as ClusterInfo,
  {id: 2, name: 'st-test-01', environment: 'test'} as ClusterInfo,
];

const TREE: SyncTaskTreeNode[] = [];

const TASKS: SyncTask[] = [
  {
    id: 101,
    node_type: 'file',
    name: 'orders_daily.conf',
    folder_path: 'ods',
    description: '',
    cluster_id: 1,
    cluster_name: 'st-prod-hz',
    cluster_environment: 'prod',
    engine_version: '2.3.13',
    mode: 'batch',
    status: 'published',
    content_format: 'hocon',
    content: '',
    job_name: '',
    definition: {},
    sort_order: 0,
    current_version: 1,
    last_job_id: 901,
    last_job_status: 'success',
    last_job_started_at: '2027-01-02T03:00:00Z',
    created_by: 1,
    created_at: '2027-01-02T01:00:00Z',
    updated_at: '2027-01-02T01:00:00Z',
  },
];

function Harness() {
  const [tab, setTab] = useState<WorkbenchManageTab>('tasks');
  return (
    <WorkbenchManagePanel
      activeTab={tab}
      onTabChange={setTab}
      clusters={CLUSTERS}
      tree={TREE}
      refreshToken={0}
      onOpenTask={vi.fn()}
      onExportTasks={vi.fn()}
      onCreateTask={vi.fn()}
      onImportBundle={vi.fn()}
      onMutated={vi.fn()}
    />
  );
}

describe('WorkbenchManagePanel', () => {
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
    listJobsMock.mockReset();
    getJobSparklinesMock.mockReset();
    listTasksMock.mockResolvedValue({
      total: 1,
      items: TASKS,
      publish_counts: {all: 1, draft: 0, dirty: 0, published: 1},
    });
    listJobsMock.mockResolvedValue({
      total: 1,
      items: [
        {
          id: 901,
          task_id: 101,
          task_name: 'orders_daily.conf',
          cluster_id: 1,
          mode: 'batch',
          run_type: 'schedule',
          source: 'stx',
          status: 'success',
          platform_job_id: 'pj-901',
          engine_job_id: 'ej-901',
          submit_spec: {mode: 'batch', cluster_id: 1},
          created_by: 1,
          created_at: '2027-01-02T03:00:00Z',
          updated_at: '2027-01-02T03:01:00Z',
        },
      ],
      status_counts: {finished: 1},
    });
    getJobSparklinesMock.mockResolvedValue({series: {}});
  });

  it('keeps time range out of tasks tab, drills down from recent run to filtered runs tab, and stops runs view on switch back', async () => {
    render(<Harness />);

    await screen.findByTestId('task-manage-row-101');
    expect(screen.queryByTestId('workbench-run-range-24h')).toBeNull();
    expect(listJobsMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('task-manage-last-run-101'));

    await screen.findByTestId('workbench-run-list');
    expect(screen.getByTestId('workbench-run-range-24h')).toBeInTheDocument();
    expect(screen.getByTestId('workbench-run-task-filter-chip')).toHaveTextContent(
      'orders_daily.conf',
    );
    await waitFor(() => {
      expect(listJobsMock).toHaveBeenCalledWith(
        expect.objectContaining({task_id: 101}),
      );
    });

    fireEvent.click(screen.getByTestId('workbench-run-clear-task-filter'));
    await waitFor(() => {
      expect(listJobsMock).toHaveBeenLastCalledWith(
        expect.not.objectContaining({task_id: 101}),
      );
    });

    fireEvent.click(screen.getByTestId('workbench-manage-tab-tasks'));
    await screen.findByTestId('workbench-manage-view');
    expect(screen.queryByTestId('workbench-run-list')).toBeNull();
  });

  it('switches page size on runs tab, resets page to 1, and passes size to backend', async () => {
    const onPageSizeChange = vi.fn();
    listJobsMock.mockResolvedValue({
      total: 120,
      items: [
        {
          id: 901,
          task_id: 101,
          task_name: 'orders_daily.conf',
          cluster_id: 1,
          mode: 'batch',
          run_type: 'schedule',
          source: 'stx',
          status: 'success',
          platform_job_id: 'pj-901',
          engine_job_id: 'ej-901',
          submit_spec: {mode: 'batch', cluster_id: 1},
          created_by: 1,
          created_at: '2027-01-02T03:00:00Z',
          updated_at: '2027-01-02T03:01:00Z',
        },
      ],
      status_counts: {finished: 120},
    });

    function RunsHarness() {
      const [tab, setTab] = useState<WorkbenchManageTab>('runs');
      const [pageSize, setPageSize] = useState(50);
      return (
        <WorkbenchManagePanel
          activeTab={tab}
          onTabChange={setTab}
          pageSize={pageSize}
          onPageSizeChange={(next) => {
            onPageSizeChange(next);
            setPageSize(next);
          }}
          clusters={CLUSTERS}
          tree={TREE}
          refreshToken={0}
          onOpenTask={vi.fn()}
          onExportTasks={vi.fn()}
          onCreateTask={vi.fn()}
          onImportBundle={vi.fn()}
          onMutated={vi.fn()}
        />
      );
    }

    render(<RunsHarness />);

    await screen.findByTestId('workbench-run-row-901');
    fireEvent.click(screen.getByTitle('nextPage'));
    await waitFor(() => {
      expect(listJobsMock).toHaveBeenLastCalledWith(
        expect.objectContaining({current: 2, size: 50}),
      );
    });

    fireEvent.click(screen.getByTestId('pagination-page-size'));
    fireEvent.click(await screen.findByRole('option', {name: '20'}));

    await waitFor(() => {
      expect(onPageSizeChange).toHaveBeenCalledWith(20);
      expect(listJobsMock).toHaveBeenLastCalledWith(
        expect.objectContaining({current: 1, size: 20}),
      );
    });
  });
});
