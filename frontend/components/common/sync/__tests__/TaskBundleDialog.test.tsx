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

import {expect, it, vi} from 'vitest';
import {act, render, screen, fireEvent, waitFor} from '@testing-library/react';
import {TaskBundleDialog} from '../TaskBundleDialog';
import type {TaskBundleSummary} from '@/lib/services/sync/types';

const sync = vi.hoisted(() => ({
  preflightBundle: vi.fn(),
  importBundle: vi.fn(),
}));
vi.mock('@/lib/services', () => ({default: {sync}}));
vi.mock('next-intl', () => {
  const t = (key: string) => key;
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
    target: {files: [{size: 2, text: async () => '{}'}]},
  });
  await screen.findByText('bundle_missing_secrets');
  for (const key of [
    'bundle_ambiguous',
    'bundle_local_conflicts',
    'bundle_unset_environment',
  ])
    {expect(screen.getByText(key)).toBeTruthy();}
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
