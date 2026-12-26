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

import {beforeEach, describe, expect, it, vi} from 'vitest';
import {act, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {TaskBundleDialog} from '../TaskBundleDialog';
import type {
  SyncTaskTreeNode,
  TaskBundleSummary,
} from '@/lib/services/sync/types';

const sync = vi.hoisted(() => ({
  preflightBundle: vi.fn(),
  importBundle: vi.fn(),
  exportBundle: vi.fn(),
}));
vi.mock('@/lib/services', () => ({default: {sync}}));
vi.mock('next-intl', () => {
  const t = (key: string, values?: Record<string, unknown>) =>
    values && 'count' in values ? `${key}:${String(values.count)}` : key;
  return {useTranslations: () => t};
});
vi.mock('@/components/arc/select/select', () => ({
  Select: ({
    label,
    onValueChange,
    value,
    options,
  }: {
    label: string;
    onValueChange: (v: string) => void;
    value: string;
    options: {value: string; label: string}[];
  }) => (
    <select
      aria-label={label}
      value={value}
      onChange={(e) => onValueChange(e.target.value)}
    >
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  ),
}));

const sampleTree: SyncTaskTreeNode[] = [
  {
    id: 100,
    parent_id: undefined,
    node_type: 'folder',
    name: 'etl',
    description: '',
    cluster_id: 1,
    engine_version: '2.3.8',
    mode: 'batch',
    status: 'draft',
    content_format: 'hocon',
    content: '',
    job_name: 'etl',
    definition: {},
    sort_order: 0,
    current_version: 1,
    children: [
      {
        id: 101,
        parent_id: 100,
        node_type: 'file',
        name: 'orders_daily_very_long_pipeline_name.conf',
        description: '',
        cluster_id: 1,
        engine_version: '2.3.8',
        mode: 'batch',
        status: 'draft',
        content_format: 'hocon',
        content: '',
        job_name: 'orders',
        definition: {},
        sort_order: 0,
        current_version: 1,
      },
      {
        id: 102,
        parent_id: 100,
        node_type: 'file',
        name: 'users.conf',
        description: '',
        cluster_id: 1,
        engine_version: '2.3.8',
        mode: 'batch',
        status: 'draft',
        content_format: 'hocon',
        content: '',
        job_name: 'users',
        definition: {},
        sort_order: 1,
        current_version: 1,
      },
    ],
  },
  {
    id: 200,
    parent_id: undefined,
    node_type: 'folder',
    name: 'ods',
    description: '',
    cluster_id: 1,
    engine_version: '2.3.8',
    mode: 'batch',
    status: 'draft',
    content_format: 'hocon',
    content: '',
    job_name: 'ods',
    definition: {},
    sort_order: 1,
    current_version: 1,
    children: [
      {
        id: 201,
        parent_id: 200,
        node_type: 'file',
        name: 'events.conf',
        description: '',
        cluster_id: 1,
        engine_version: '2.3.8',
        mode: 'batch',
        status: 'draft',
        content_format: 'hocon',
        content: '',
        job_name: 'events',
        definition: {},
        sort_order: 0,
        current_version: 1,
      },
    ],
  },
];

describe('TaskBundleDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('invalidates a previous preflight immediately when the destination changes', async () => {
    const summary: TaskBundleSummary = {
      directory_count: 1,
      created: 1,
      overwritten: 0,
      skipped: 0,
      directories: ['d'],
      new_tasks: ['d/load'],
      conflicts: [],
      missing: ['HOST'],
      local_conflicts: ['LOCAL'],
      ambiguous: ['OLD'],
      unset_environment: ['HOST'],
      missing_secrets: ['PASSWORD'],
      preflight: 'first',
    };
    let complete!: (v: TaskBundleSummary) => void;
    sync.preflightBundle.mockResolvedValueOnce(summary).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          complete = resolve;
        }),
    );
    sync.importBundle.mockResolvedValue({...summary, preflight: undefined});
    const onImported = vi.fn();
    const clusters = [
      {id: 1, name: 'QA', config: {}},
      {id: 2, name: 'West', environment: 'prod'},
    ];
    render(
      <TaskBundleDialog
        clusters={clusters}
        clusterId='1'
        mode='import'
        tree={[]}
        onImported={onImported}
        onClose={vi.fn()}
      />,
    );
    const button = screen.getByRole('button', {
      name: 'bundleConfirm',
    }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {files: [{size: 2, name: 'tasks.json', text: async () => '{}'}]},
    });
    await screen.findByText('bundle_missing_secrets');
    for (const key of [
      'bundle_ambiguous',
      'bundle_local_conflicts',
      'bundle_unset_environment',
    ]) {
      expect(screen.getByText(key)).toBeTruthy();
    }
    expect(document.querySelector('legend')).toBeNull();
    expect(button.disabled).toBe(false);
    fireEvent.change(screen.getByLabelText('bundleCluster'), {
      target: {value: '2'},
    });
    expect(button.disabled).toBe(true);
    expect(sync.importBundle).not.toHaveBeenCalled();
    await act(async () => complete({...summary, preflight: 'second'}));
    fireEvent.click(button);
    await waitFor(() => expect(onImported).toHaveBeenCalledOnce());
    expect(sync.importBundle).toHaveBeenCalledWith(
      {bundle: {}, cluster_id: 2, parent_id: 0, conflict: 'skip'},
      'second',
    );
  });

  it('supports collapsible export tree selection, cascade, indeterminate state, search and sticky clear', async () => {
    sync.exportBundle.mockResolvedValue({version: 1, entries: []});
    const onClose = vi.fn();
    const createObjectURL = vi.fn(() => 'blob:tasks');
    const revokeObjectURL = vi.fn();
    vi.stubGlobal('URL', {createObjectURL, revokeObjectURL});

    render(
      <TaskBundleDialog
        clusters={[]}
        clusterId=''
        mode='export'
        tree={sampleTree}
        onImported={vi.fn()}
        onClose={onClose}
      />,
    );

    const exportBtn = screen.getByRole('button', {
      name: 'bundleExport',
    }) as HTMLButtonElement;
    expect(exportBtn.disabled).toBe(true);
    expect(screen.getByTestId('bundle-selected-count')).toHaveTextContent(
      'bundleSelectedCount:0',
    );

    const etlCheckbox = screen.getByRole('checkbox', {name: 'etl'});
    fireEvent.click(etlCheckbox);
    expect(screen.getByTestId('bundle-selected-count')).toHaveTextContent(
      'bundleSelectedCount:2',
    );
    expect(
      screen.getByRole('checkbox', {name: 'bundleSelectAll'}),
    ).toHaveAttribute('data-state', 'indeterminate');

    const ordersCheckbox = screen.getByRole('checkbox', {
      name: 'orders_daily_very_long_pipeline_name.conf',
    });
    fireEvent.click(ordersCheckbox);
    expect(etlCheckbox).toHaveAttribute('data-state', 'indeterminate');
    expect(screen.getByTestId('bundle-selected-count')).toHaveTextContent(
      'bundleSelectedCount:1',
    );

    const titleNode = screen.getByTitle(
      'etl/orders_daily_very_long_pipeline_name.conf',
    );
    expect(titleNode).toBeTruthy();

    const collapseBtn = screen.getByRole('button', {
      name: 'etl',
      expanded: true,
    });
    fireEvent.click(collapseBtn);
    expect(
      screen.queryByRole('checkbox', {name: 'users.conf'}),
    ).not.toBeInTheDocument();

    const searchInput = screen.getByPlaceholderText('bundleSearchPlaceholder');
    fireEvent.change(searchInput, {target: {value: 'events'}});
    expect(screen.getByRole('checkbox', {name: 'events.conf'})).toBeTruthy();
    expect(screen.queryByRole('checkbox', {name: 'users.conf'})).toBeNull();

    fireEvent.change(searchInput, {target: {value: 'does-not-exist'}});
    expect(screen.getByText('bundleNoMatchingItems')).toBeTruthy();

    fireEvent.change(searchInput, {target: {value: ''}});
    fireEvent.click(screen.getByRole('button', {name: 'bundleClearSelection'}));
    expect(screen.getByTestId('bundle-selected-count')).toHaveTextContent(
      'bundleSelectedCount:0',
    );

    fireEvent.click(screen.getByRole('checkbox', {name: 'etl'}));
    fireEvent.click(exportBtn);
    await waitFor(() => expect(sync.exportBundle).toHaveBeenCalledWith([100]));
    expect(onClose).toHaveBeenCalledOnce();
    vi.unstubAllGlobals();
  });

  it('splits >8 MiB vs invalid JSON errors, surfaces real ApiError.message, hides controls on preflight failure and allows retry', async () => {
    const clusters = [{id: 1, name: 'QA', environment: 'test'}];
    render(
      <TaskBundleDialog
        clusters={clusters}
        clusterId='1'
        mode='import'
        tree={[]}
        onImported={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const fileInput = screen.getByLabelText('bundleFile') as HTMLInputElement;

    fireEvent.change(fileInput, {
      target: {
        files: [{size: 9 * 1024 * 1024, name: 'huge.json', text: async () => '{}'}],
      },
    });
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'bundleFileTooLarge',
    );
    expect(fileInput.value).toBe('');

    fireEvent.change(fileInput, {
      target: {
        files: [{size: 12, name: 'broken.json', text: async () => '{bad json'}],
      },
    });
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'bundleInvalidJson',
    );
    expect(fileInput.value).toBe('');

    sync.preflightBundle.mockRejectedValueOnce(
      new Error('bundle exceeds 1000 items limit'),
    );
    fireEvent.change(fileInput, {
      target: {
        files: [{size: 2, name: 'tasks.json', text: async () => '{}'}],
      },
    });
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'bundle exceeds 1000 items limit',
    );
    expect(screen.queryByLabelText('bundleCluster')).toBeNull();

    sync.preflightBundle.mockResolvedValueOnce({
      directory_count: 0,
      created: 1,
      overwritten: 0,
      skipped: 0,
      directories: [],
      new_tasks: ['load'],
      conflicts: [],
      missing: [],
      missing_secrets: [],
      preflight: 'ok-token',
    });
    fireEvent.change(fileInput, {
      target: {
        files: [{size: 2, name: 'tasks.json', text: async () => '{}'}],
      },
    });
    await waitFor(() => {
      expect(screen.getByLabelText('bundleCluster')).toBeTruthy();
      expect(
        (screen.getByRole('button', {name: 'bundleConfirm'}) as HTMLButtonElement)
          .disabled,
      ).toBe(false);
    });
  });

  it('renders prominent amber prod overwrite warning and danger confirm button on prod overwrite', async () => {
    sync.preflightBundle.mockResolvedValueOnce({
      directory_count: 0,
      created: 0,
      overwritten: 2,
      skipped: 0,
      directories: [],
      new_tasks: [],
      conflicts: ['etl/orders', 'etl/users'],
      missing: [],
      missing_secrets: [],
      target_environment: 'prod',
      prod_overwrite_warning: true,
      preflight: 'prod-hmac',
    });

    render(
      <TaskBundleDialog
        clusters={[{id: 2, name: 'ProdCluster', environment: 'prod'}]}
        clusterId='2'
        mode='import'
        tree={[]}
        onImported={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {files: [{size: 2, name: 'tasks.json', text: async () => '{}'}]},
    });

    const warning = await screen.findByTestId('bundle-prod-overwrite-warning');
    expect(warning).toHaveTextContent('bundleProdOverwriteWarning:2');
    const confirmBtn = screen.getByRole('button', {
      name: 'bundleConfirmOverwrite',
    });
    expect(confirmBtn.className).toMatch(/danger/);
  });

  it('renders scheme 1 amber notices when returned by preflight and hides them when omitted', async () => {
    const baseSummary: TaskBundleSummary = {
      directory_count: 0,
      created: 2,
      overwritten: 0,
      skipped: 0,
      directories: [],
      new_tasks: ['etl/a', 'etl/b'],
      conflicts: [],
      missing: [],
      missing_secrets: [],
      preflight: 'scheme1-token',
    };

    sync.preflightBundle.mockResolvedValueOnce({
      ...baseSummary,
      normalized_execution_modes: ['etl/a', 'etl/b'],
      dropped_k8s_overrides: ['etl/a'],
      missing_local_secrets: ['LOCAL_API_TOKEN', 'LOCAL_DB_PASS'],
    });

    const {unmount} = render(
      <TaskBundleDialog
        clusters={[{id: 1, name: 'QA', environment: 'test'}]}
        clusterId='1'
        mode='import'
        tree={[]}
        onImported={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {files: [{size: 2, name: 'tasks.json', text: async () => '{}'}]},
    });

    const normalized = await screen.findByText(
      'bundle_normalized_execution_modes:2',
    );
    const dropped = screen.getByText('bundle_dropped_k8s_overrides:1');
    const localSecrets = screen.getByText('bundle_missing_local_secrets');
    for (const el of [normalized, dropped, localSecrets]) {
      expect(el.className).toContain('text-amber-600');
      expect(el.className).toContain('dark:text-amber-400');
    }

    unmount();

    sync.preflightBundle.mockResolvedValueOnce(baseSummary);
    render(
      <TaskBundleDialog
        clusters={[{id: 1, name: 'QA', environment: 'test'}]}
        clusterId='1'
        mode='import'
        tree={[]}
        onImported={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {files: [{size: 2, name: 'tasks.json', text: async () => '{}'}]},
    });

    await screen.findByText('bundleCounts');
    expect(
      screen.queryByText(/bundle_normalized_execution_modes/),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByText(/bundle_dropped_k8s_overrides/),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByText('bundle_missing_local_secrets'),
    ).not.toBeInTheDocument();
  });
});
