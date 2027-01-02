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
  const t = (key: string, values?: Record<string, unknown>) => {
    if (!values) {
      return key;
    }
    if ('count' in values) {
      return `${key}:${String(values.count)}`;
    }
    if ('tasks' in values && 'vars' in values) {
      return `${key}:${String(values.tasks)}:${String(values.vars)}`;
    }
    return key;
  };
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

  const skipped = {
    created: 0,
    overwritten: 0,
    skipped: 1,
    directory_count: 0,
    directories: [],
    new_tasks: [],
    conflicts: ['etl/orders'],
    missing: [],
    missing_secrets: [],
    preflight: 'skip',
  };

  it('blocks empty writes, resets overwrite on folder change and opens the first written task', async () => {
    const view = vi.fn();
    const created = {
      ...skipped,
      created: 1,
      skipped: 0,
      conflicts: [],
      new_tasks: ['orders'],
    };
    sync.preflightBundle
      .mockResolvedValueOnce(skipped)
      .mockResolvedValueOnce(skipped)
      .mockResolvedValueOnce({
        ...skipped,
        skipped: 0,
        overwritten: 1,
        overwrite_cluster_ids: [1],
      })
      .mockResolvedValueOnce(created);
    sync.importBundle.mockResolvedValueOnce({...created, first_task_id: 104});
    render(
      <TaskBundleDialog
        mode='import'
        tree={sampleTree}
        initialId={100}
        clusters={[
          {id: 1, name: 'Test', environment: 'test'},
          {id: 2, name: 'Prod', environment: 'prod'},
        ]}
        onClose={vi.fn()}
        onImported={vi.fn()}
        onViewTask={view}
      />,
    );
    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {files: [{size: 2, name: 'tasks.json', text: async () => '{}'}]},
    });
    expect(await screen.findByTestId('bundle-summary-line')).toHaveTextContent(
      'bundleSummarySkip:1 · bundleSummaryNothing',
    );
    expect(screen.getByLabelText('bundleFolder')).toHaveValue('100');
    expect(screen.getByText('bundleNoWritesHint')).toBeTruthy();
    expect(
      screen.getByRole('button', {name: 'bundleSummaryNothing'}),
    ).toBeDisabled();
    expect(screen.getAllByTestId('bundle-conflict-bar')).toHaveLength(1);
    expect(screen.getByTestId('bundle-details-toggle')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    fireEvent.change(screen.getByLabelText('bundleCluster'), {
      target: {value: '2'},
    });
    fireEvent.click(
      await screen.findByRole('button', {name: 'bundle_overwrite'}),
    );
    expect(
      await screen.findByTestId('bundle-prod-overwrite-warning'),
    ).toHaveTextContent('Test → Prod');
    fireEvent.change(screen.getByLabelText('bundleFolder'), {
      target: {value: '200'},
    });
    fireEvent.click(
      await screen.findByRole('button', {name: 'bundleConfirmCount:1'}),
    );
    expect(sync.preflightBundle).toHaveBeenLastCalledWith(
      expect.objectContaining({parent_id: 200, conflict: 'skip'}),
    );
    fireEvent.click(
      await screen.findByRole('button', {name: 'bundleViewTasks'}),
    );
    expect(view).toHaveBeenCalledWith(104);
    expect(screen.getByTestId('bundle-summary-line')).toHaveTextContent('ods/');
    expect(screen.queryByTestId('bundle-conflict-bar')).toBeNull();
  });

  it('allows variable-only plans and reports a zero-write result without a view action', async () => {
    sync.preflightBundle.mockResolvedValueOnce({
      ...skipped,
      planned_variables: [{key: 'HOST', env: 'test'}],
    });
    sync.importBundle.mockResolvedValueOnce(skipped);
    render(
      <TaskBundleDialog
        mode='import'
        tree={[]}
        clusters={[]}
        onClose={vi.fn()}
        onImported={vi.fn()}
      />,
    );
    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {files: [{size: 2, name: 'tasks.json', text: async () => '{}'}]},
    });
    await screen.findByTestId('bundle-summary-line');
    fireEvent.click(screen.getByRole('button', {name: 'bundleConfirm'}));
    expect(await screen.findByText('bundleNoneImported')).toBeTruthy();
    expect(screen.queryByText('bundleViewTasks')).toBeNull();
  });

  it('shows destination by default, renders file chip, and invalidates preflight when destination changes', async () => {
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

    expect(screen.getByTestId('bundle-file-dropzone')).toBeTruthy();
    expect(
      (screen.getByRole('button', {name: 'bundleConfirm'}) as HTMLButtonElement)
        .disabled,
    ).toBe(true);

    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {
        files: [{size: 2048, name: 'tasks.json', text: async () => '{}'}],
      },
    });

    await screen.findByTestId('bundle-summary-line');
    expect(screen.getByTestId('bundle-file-chip')).toHaveTextContent(
      'tasks.json',
    );
    expect(screen.getByTestId('bundle-file-chip')).toHaveTextContent('2.0 KB');
    expect(screen.getByLabelText('bundleCluster')).toHaveValue('0');
    expect(screen.getByLabelText('bundleFolder')).toHaveValue('0');
    expect(screen.queryByTestId('bundle-conflict-bar')).toBeNull();
    expect(screen.queryByText('bundle_missing_secrets')).toBeNull();
    expect(sync.preflightBundle).toHaveBeenCalledWith({
      bundle: {},
      cluster_id: 0,
      parent_id: 0,
      conflict: 'skip',
    });
    for (const key of [
      'bundle_ambiguous',
      'bundle_local_conflicts',
      'bundle_unset_environment',
    ]) {
      expect(screen.getByText(key)).toBeTruthy();
    }

    const clusterSelect = screen.getByLabelText(
      'bundleCluster',
    ) as HTMLSelectElement;
    expect(clusterSelect.value).toBe('0');

    const ctaBtn = screen.getByRole('button', {
      name: 'bundleConfirmCount:1',
    }) as HTMLButtonElement;
    expect(ctaBtn.disabled).toBe(false);

    fireEvent.change(clusterSelect, {target: {value: '2'}});
    expect(
      (screen.getByRole('button', {name: 'bundleConfirm'}) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
    expect(sync.importBundle).not.toHaveBeenCalled();

    await act(async () => complete({...summary, preflight: 'second'}));
    fireEvent.click(screen.getByRole('button', {name: 'bundleConfirmCount:1'}));
    await waitFor(() => expect(onImported).toHaveBeenCalledOnce());
    expect(sync.importBundle).toHaveBeenCalledWith(
      {bundle: {}, cluster_id: 2, parent_id: 0, conflict: 'skip'},
      'second',
    );
  });

  it('supports slim export tree selection, count CTA, 1B option and stays open on Q3 redacted content tasks', async () => {
    sync.exportBundle.mockResolvedValue({
      schema_version: 1,
      variable_values_omitted: false,
      entries: [],
      redacted_content_tasks: ['etl/legacy_jdbc'],
    });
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

    const initialExportBtn = screen.getByRole('button', {
      name: 'bundleExport',
    }) as HTMLButtonElement;
    expect(initialExportBtn.disabled).toBe(true);

    const etlCheckbox = screen.getByRole('checkbox', {name: 'etl'});
    fireEvent.click(etlCheckbox);
    expect(screen.getByTestId('bundle-selected-count')).toHaveTextContent(
      'bundleSelectedCount:2',
    );
    expect(
      screen.getByRole('button', {name: 'bundleExportCount:2'}),
    ).toBeTruthy();

    const includeCheckbox = screen.getByRole('checkbox', {
      name: 'bundleIncludeVariableValuesSlim',
    });
    expect(includeCheckbox).toHaveAttribute('data-state', 'unchecked');
    fireEvent.click(includeCheckbox);

    fireEvent.click(screen.getByRole('button', {name: 'bundleExportCount:2'}));
    await waitFor(() =>
      expect(sync.exportBundle).toHaveBeenCalledWith([100], {
        includeVariableValues: true,
      }),
    );
    expect(onClose).not.toHaveBeenCalled();
    expect(
      await screen.findByTestId('bundle-export-redacted-summary'),
    ).toHaveTextContent('etl/legacy_jdbc');

    fireEvent.click(screen.getByRole('button', {name: 'bundleClose'}));
    expect(onClose).toHaveBeenCalledOnce();
    vi.unstubAllGlobals();
  });

  it('splits >32 MiB vs invalid JSON errors, surfaces real ApiError.message, hides controls on preflight failure and allows retry', async () => {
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
        files: [
          {size: 33 * 1024 * 1024, name: 'huge.json', text: async () => '{}'},
        ],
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
    expect(screen.queryByTestId('bundle-options-toggle')).toBeNull();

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
      expect(screen.getByLabelText('bundleFolder')).toBeTruthy();
      expect(
        (
          screen.getByRole('button', {
            name: 'bundleConfirmCount:1',
          }) as HTMLButtonElement
        ).disabled,
      ).toBe(false);
    });
  });

  it('auto-enables 1B when bundle carries plain variables, shows on-demand conflict bar, collapsible Q3 & dot readiness, and submits local secrets', async () => {
    const bundlePayload = {
      schema_version: 1,
      variable_values_omitted: false,
      variables: [
        {
          key: 'DB_HOST',
          type: 'string',
          values: {dev: 'dev.db', test: 'test.db', prod: 'prod.db'},
        },
        {key: 'DB_PASS', type: 'secret'},
      ],
      entries: [],
    };
    sync.preflightBundle
      .mockResolvedValueOnce({
        directory_count: 0,
        created: 0,
        overwritten: 0,
        skipped: 2,
        directories: [],
        new_tasks: [],
        conflicts: ['etl/orders', 'etl/legacy'],
        missing: [],
        missing_secrets: [],
        can_fill_prod_secrets: false,
        planned_variables: [{key: 'DB_HOST', env: 'test'}],
        skipped_variables: [
          {key: 'DB_HOST', env: 'prod', reason: 'prod_admin_only'},
        ],
        redacted_content_tasks: ['etl/legacy'],
        shared_variable_readiness: [
          {
            key: 'DB_HOST',
            type: 'string',
            available_envs: ['dev'],
            bundled_envs: ['dev', 'test', 'prod'],
            missing_envs: ['prod'],
          },
        ],
        missing_local_secret_items: [
          {task_path: 'etl/orders', key: 'LOCAL_API_KEY'},
        ],
        preflight: 'tok-conflict-skip',
      })
      .mockResolvedValueOnce({
        directory_count: 0,
        created: 2,
        overwritten: 0,
        skipped: 0,
        directories: [],
        new_tasks: ['etl/orders_1', 'etl/legacy_1'],
        conflicts: ['etl/orders', 'etl/legacy'],
        missing: [],
        missing_secrets: [],
        can_fill_prod_secrets: false,
        planned_variables: [{key: 'DB_HOST', env: 'test'}],
        missing_local_secret_items: [
          {task_path: 'etl/orders_1', key: 'LOCAL_API_KEY'},
        ],
        preflight: 'tok-conflict-rename',
      });

    sync.importBundle.mockResolvedValueOnce({
      directory_count: 0,
      created: 2,
      overwritten: 0,
      skipped: 0,
      directories: [],
      new_tasks: ['etl/orders_1', 'etl/legacy_1'],
      conflicts: [],
      missing: [],
      missing_secrets: [],
      created_variables: [{key: 'DB_HOST', env: 'test'}],
      filled_local_secrets: [{task_path: 'etl/orders_1', key: 'LOCAL_API_KEY'}],
    });

    const onImported = vi.fn();
    render(
      <TaskBundleDialog
        clusters={[]}
        clusterId=''
        mode='import'
        tree={[]}
        onImported={onImported}
        onClose={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {
        files: [
          {
            size: 120,
            name: 'v2.json',
            text: async () => JSON.stringify(bundlePayload),
          },
        ],
      },
    });

    await screen.findByTestId('bundle-conflict-bar');
    expect(sync.preflightBundle).toHaveBeenCalledWith({
      bundle: bundlePayload,
      cluster_id: 0,
      parent_id: 0,
      conflict: 'skip',
      import_variable_values: true,
    });

    expect(screen.getByTestId('bundle-redacted-content-warning')).toBeTruthy();
    expect(screen.queryByText('etl/legacy')).toBeNull();
    fireEvent.click(screen.getByTestId('bundle-redacted-toggle'));
    expect(screen.getByText('etl/legacy')).toBeTruthy();

    expect(screen.queryByTestId('bundle-shared-readiness')).toBeNull();
    fireEvent.click(screen.getByTestId('bundle-details-toggle'));
    expect(screen.getByTestId('bundle-shared-readiness')).toHaveTextContent(
      'DB_HOST',
    );
    expect(screen.getByTestId('bundle-skipped-variables')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', {name: 'bundle_rename'}));
    await waitFor(() =>
      expect(sync.preflightBundle).toHaveBeenLastCalledWith({
        bundle: bundlePayload,
        cluster_id: 0,
        parent_id: 0,
        conflict: 'rename',
        import_variable_values: true,
      }),
    );
    expect(screen.getByTestId('bundle-details-toggle')).toHaveTextContent(
      'bundleDetailsSummary:2:1',
    );

    const localInput = screen.getByLabelText(
      /LOCAL_API_KEY/,
    ) as HTMLInputElement;
    expect(localInput.type).toBe('password');
    expect(localInput.autocomplete).toBe('new-password');
    fireEvent.change(localInput, {target: {value: 'local-secret-val'}});
    fireEvent.click(screen.getByRole('button', {name: 'bundleShowSecret'}));
    expect(localInput.type).toBe('text');

    fireEvent.click(screen.getByRole('button', {name: 'bundleConfirmCount:2'}));
    await waitFor(() => expect(onImported).toHaveBeenCalledOnce());
    expect(sync.importBundle).toHaveBeenCalledWith(
      {
        bundle: bundlePayload,
        cluster_id: 0,
        parent_id: 0,
        conflict: 'rename',
        import_variable_values: true,
      },
      'tok-conflict-rename',
      {
        local_secret_values: {
          'etl/orders_1': {LOCAL_API_KEY: 'local-secret-val'},
        },
      },
    );
    expect(
      await screen.findByTestId('bundle-filled-local-secrets'),
    ).toBeTruthy();
  });

  it('shows compact single-line prod lock for non-admin without disabled inputs, and prominent danger alert on prod overwrite', async () => {
    sync.preflightBundle
      .mockResolvedValueOnce({
        directory_count: 0,
        created: 0,
        overwritten: 2,
        skipped: 0,
        directories: [],
        new_tasks: [],
        conflicts: ['etl/orders', 'etl/users'],
        missing: [],
        missing_secrets: [],
        prod_overwrite_warning: true,
        preflight: 'prod-unbound-hmac',
      })
      .mockResolvedValueOnce({
        directory_count: 0,
        created: 2,
        overwritten: 0,
        skipped: 0,
        directories: [],
        new_tasks: ['etl/orders', 'etl/users'],
        conflicts: [],
        missing: [],
        missing_secrets: ['DB_PASS', 'OPT_PASS'],
        missing_local_secret_items: [
          {task_path: 'etl/orders', key: 'LOCAL_TOKEN'},
        ],
        target_environment: 'prod',
        can_fill_prod_secrets: false,
        preflight: 'prod-member-hmac',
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

    const unboundWarning = await screen.findByTestId(
      'bundle-prod-overwrite-warning',
    );
    expect(unboundWarning).toHaveTextContent(
      'bundleProductionRisk · bundleOverwriteRisk:2',
    );
    const overwriteBtn = screen.getByRole('button', {
      name: 'bundleConfirmOverwriteCount:2',
    });
    expect(overwriteBtn.className).toMatch(/danger/);

    fireEvent.change(screen.getByLabelText('bundleCluster'), {
      target: {value: '2'},
    });

    const lockLine = await screen.findByTestId('bundle-prod-secret-locked');
    expect(lockLine).toHaveTextContent('bundleProdSecretAdminOnlyCompact:2');
    expect(screen.queryByLabelText('DB_PASS')).toBeNull();
    expect(screen.queryByLabelText('OPT_PASS')).toBeNull();
    expect(
      (screen.getByLabelText(/LOCAL_TOKEN/) as HTMLInputElement).disabled,
    ).toBe(false);
  });

  it('shows built-in schedule notices and opens batch manage view after import', async () => {
    sync.preflightBundle.mockResolvedValueOnce({
      directory_count: 1,
      created: 1,
      overwritten: 1,
      skipped: 0,
      directories: ['etl'],
      new_tasks: ['etl/orders'],
      conflicts: ['etl/refunds'],
      missing: [],
      missing_secrets: [],
      imported_schedule_tasks: ['etl/orders'],
      preserved_schedule_tasks: ['etl/refunds'],
      preflight: 'sched-hmac',
    });
    sync.importBundle.mockResolvedValueOnce({
      first_task_id: 101,
      directory_count: 1,
      created: 1,
      overwritten: 1,
      skipped: 0,
      directories: ['etl'],
      new_tasks: ['etl/orders'],
      conflicts: [],
      missing: [],
      missing_secrets: [],
      imported_schedule_tasks: ['etl/orders'],
      preserved_schedule_tasks: ['etl/refunds'],
    });
    const onManageTasks = vi.fn();

    render(
      <TaskBundleDialog
        clusters={[{id: 1, name: 'TestCluster', environment: 'test'}]}
        clusterId='1'
        mode='import'
        tree={sampleTree}
        onImported={vi.fn()}
        onManageTasks={onManageTasks}
        onClose={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText('bundleFile'), {
      target: {files: [{size: 2, name: 'sched.json', text: async () => '{}'}]},
    });

    expect(
      await screen.findByTestId('bundle-imported-schedules'),
    ).toHaveTextContent('bundleImportedSchedulesHint:1');
    expect(
      screen.getByTestId('bundle-preserved-schedules'),
    ).toHaveTextContent('bundlePreservedSchedulesHint:1');

    fireEvent.click(
      screen.getByRole('button', {name: 'bundleConfirmOverwriteCount:1'}),
    );
    const manageBtn = await screen.findByTestId('bundle-go-manage');
    fireEvent.click(manageBtn);
    expect(onManageTasks).toHaveBeenCalledTimes(1);
  });
});
