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

import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import en from '@/lib/i18n/locales/en.json';
import {toast} from '@/lib/toast';
import {DataSyncStudio} from '../DataSyncStudio';

const {
  getClusters,
  getTree,
  getTask,
  listCuratedTemplates,
  renderCuratedTemplate,
} = vi.hoisted(() => ({
  getClusters: vi.fn(),
  getTree: vi.fn(),
  getTask: vi.fn(),
  listCuratedTemplates: vi.fn(),
  renderCuratedTemplate: vi.fn(),
}));

vi.mock('next/navigation', () => ({
  useRouter: () => ({}),
  usePathname: () => '/workbench',
  useSearchParams: () => new URLSearchParams('task=11'),
}));

vi.mock('@/hooks/use-auth', () => ({useAuth: () => ({user: {id: 1}})}));

vi.mock('@/components/common/monaco', () => ({
  useMonaco: () => null,
  MonacoEditor: ({
    value,
    onChange,
  }: {
    value?: string;
    onChange?: (next?: string) => void;
  }) => (
    <textarea
      data-testid='studio-editor'
      value={value ?? ''}
      onChange={(event) => onChange?.(event.target.value)}
    />
  ),
  MonacoDiffEditor: () => null,
}));

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {getClusters},
    monitoring: {listNotifiableUsers: async () => ({users: []})},
    sync: {
      getTree,
      getTask,
      listVersions: async () => ({items: []}),
      listGlobalVariables: async () => ({items: []}),
      getJobSparklines: async () => null,
      listJobs: async () => ({items: [], total: 0}),
      listPluginFactories: async () => ({plugins: []}),
      listPluginEnumCatalog: async () => ({plugins: [], env_options: []}),
      listCuratedTemplates,
      renderCuratedTemplate,
    },
  },
}));

const taskA = {
  id: 11,
  node_type: 'file' as const,
  name: 'TaskAlpha',
  content: 'env { parallelism = 1 }',
  cluster_id: 1,
  created_by: 1,
  can_edit: true,
  is_owner: true,
};

const taskB = {
  id: 12,
  node_type: 'file' as const,
  name: 'TaskBeta',
  content: 'env { parallelism = 9 }',
  cluster_id: 1,
  created_by: 1,
  can_edit: true,
  is_owner: true,
};

const clusters = [
  {id: 1, name: 'Cluster-2313', version: '2.3.13', environment: 'test'},
  {id: 2, name: 'Cluster-238', version: '2.3.8', environment: 'test'},
];

const comboTemplate = {
  builtin_id: 'combo-fake-to-console-batch',
  name: 'Fake to Console',
  description: 'Full job example',
  section: 'combo' as const,
  mode: 'BATCH' as const,
  pattern: 'single',
  connectors: ['FakeSource', 'Console'],
  content: 'env { job.mode = "BATCH" }\nsource { FakeSource {} }\nsink { Console {} }',
  enabled: true,
  origin: 'builtin' as const,
};

const sourceTemplate = {
  builtin_id: 'source-fake',
  name: 'Fake Source',
  description: 'Source fragment',
  section: 'source' as const,
  mode: 'ANY' as const,
  pattern: 'single',
  connectors: ['FakeSource'],
  content: 'FakeSource { plugin_output = "src" }',
  enabled: true,
  origin: 'builtin' as const,
};

const sinkTemplate = {
  builtin_id: 'sink-console',
  name: 'Console Sink',
  description: 'Sink fragment',
  section: 'sink' as const,
  mode: 'ANY' as const,
  pattern: 'single',
  connectors: ['Console'],
  content: 'Console { plugin_input = ["src"] }',
  enabled: true,
  origin: 'builtin' as const,
};

function createDeferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return {promise, resolve, reject};
}

async function renderTemplatesSidebar() {
  const rendered = render(
    <NextIntlClientProvider locale='en' messages={en} timeZone='UTC'>
      <DataSyncStudio />
    </NextIntlClientProvider>,
  );
  const editor = await screen.findByTestId('studio-editor');
  await waitFor(() => expect(editor).toHaveValue(taskA.content));
  fireEvent.click(
    screen.getByRole('button', {name: en.workbenchStudio.curatedManage}),
  );
  await screen.findByText('Fake to Console');
  return {editor: editor as HTMLTextAreaElement, unmount: rendered.unmount};
}

async function openTemplatesSidebar() {
  const {editor} = await renderTemplatesSidebar();
  return editor;
}

describe('DataSyncStudio async curated template insert guard', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    renderCuratedTemplate.mockReset();
    window.localStorage.clear();
    getClusters.mockResolvedValue({clusters});
    getTree.mockResolvedValue({items: [taskA, taskB]});
    getTask.mockImplementation(async (id: number) =>
      id === taskB.id ? taskB : taskA,
    );
    listCuratedTemplates.mockResolvedValue({
      items: [comboTemplate, sourceTemplate, sinkTemplate],
      total: 3,
    });
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('does not overwrite another task when switching tasks while job render is pending', async () => {
    const deferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValue(deferred.promise);
    const successSpy = vi.spyOn(toast, 'success');
    const dismissSpy = vi.spyOn(toast, 'dismiss');

    const editor = await openTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[0]);

    const dialog = await screen.findByRole('alertdialog');
    fireEvent.click(
      within(dialog).getByRole('button', {
        name: en.workbenchStudio.curatedReplaceConfirmAction,
      }),
    );
    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());

    const tree = screen.getByTestId('studio-tree-area');
    fireEvent.click(
      await within(tree).findByRole('treeitem', {name: /TaskBeta/}),
    );
    await waitFor(() => expect(editor).toHaveValue(taskB.content));

    deferred.resolve({content: comboTemplate.content});
    await waitFor(() => expect(dismissSpy).toHaveBeenCalled());

    expect(editor).toHaveValue(taskB.content);
    expect(successSpy).not.toHaveBeenCalled();

    fireEvent.click(within(tree).getByRole('treeitem', {name: /TaskAlpha/}));
    await waitFor(() => expect(editor).toHaveValue(taskA.content));
  });

  it('does not overwrite when editor content changes while job render is pending', async () => {
    const deferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValue(deferred.promise);
    const successSpy = vi.spyOn(toast, 'success');
    const dismissSpy = vi.spyOn(toast, 'dismiss');

    const editor = await openTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[0]);

    const dialog = await screen.findByRole('alertdialog');
    fireEvent.click(
      within(dialog).getByRole('button', {
        name: en.workbenchStudio.curatedReplaceConfirmAction,
      }),
    );
    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));

    const editedContent = 'env { parallelism = 42 }';
    fireEvent.change(editor, {target: {value: editedContent}});
    expect(editor).toHaveValue(editedContent);

    deferred.resolve({content: comboTemplate.content});
    await waitFor(() => expect(dismissSpy).toHaveBeenCalled());

    expect(editor).toHaveValue(editedContent);
    expect(successSpy).not.toHaveBeenCalled();
  });

  it('does not overwrite another task during pending fragment insert and inserts normally when task is unchanged', async () => {
    const firstDeferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValueOnce(firstDeferred.promise);
    const successSpy = vi.spyOn(toast, 'success');
    const dismissSpy = vi.spyOn(toast, 'dismiss');

    const editor = await openTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[2]);
    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));

    const tree = screen.getByTestId('studio-tree-area');
    fireEvent.click(
      await within(tree).findByRole('treeitem', {name: /TaskBeta/}),
    );
    await waitFor(() => expect(editor).toHaveValue(taskB.content));

    firstDeferred.resolve({content: sinkTemplate.content});
    await waitFor(() => expect(dismissSpy).toHaveBeenCalled());
    expect(editor).toHaveValue(taskB.content);
    expect(successSpy).not.toHaveBeenCalled();

    renderCuratedTemplate.mockResolvedValueOnce({content: comboTemplate.content});
    fireEvent.click(insertButtons[0]);
    const dialog = await screen.findByRole('alertdialog');
    fireEvent.click(
      within(dialog).getByRole('button', {
        name: en.workbenchStudio.curatedReplaceConfirmAction,
      }),
    );
    await waitFor(() => expect(editor).toHaveValue(comboTemplate.content));
    expect(successSpy).toHaveBeenCalledWith(en.workbenchStudio.curatedInserted);
  });

  it('inserts two rapidly clicked fragments in order without dropping the second', async () => {
    const sourceDeferred = createDeferred<{content: string}>();
    const sinkDeferred = createDeferred<{content: string}>();
    renderCuratedTemplate
      .mockReturnValueOnce(sourceDeferred.promise)
      .mockReturnValueOnce(sinkDeferred.promise);
    const successSpy = vi.spyOn(toast, 'success');

    const editor = await openTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[1]);
    fireEvent.click(insertButtons[2]);

    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));
    expect(renderCuratedTemplate).toHaveBeenNthCalledWith(1, {
      builtin_id: sourceTemplate.builtin_id,
      cluster_id: 1,
    });

    sourceDeferred.resolve({content: sourceTemplate.content});
    await waitFor(() => expect(editor.value).toContain('FakeSource'));
    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(2));
    expect(renderCuratedTemplate).toHaveBeenNthCalledWith(2, {
      builtin_id: sinkTemplate.builtin_id,
      cluster_id: 1,
    });

    sinkDeferred.resolve({content: sinkTemplate.content});
    await waitFor(() => expect(editor.value).toContain('Console'));
    expect(editor.value).toContain('FakeSource');
    expect(editor.value).toContain('Console');
    expect(successSpy).toHaveBeenCalledTimes(2);
    expect(successSpy).toHaveBeenCalledWith(en.workbenchStudio.curatedInserted);
  });

  it('drops stale rendered content when switching execution cluster on the same task', async () => {
    const deferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValue(deferred.promise);
    const successSpy = vi.spyOn(toast, 'success');
    const dismissSpy = vi.spyOn(toast, 'dismiss');

    const editor = await openTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[2]);
    await waitFor(() =>
      expect(renderCuratedTemplate).toHaveBeenCalledWith({
        builtin_id: sinkTemplate.builtin_id,
        cluster_id: 1,
      }),
    );

    const clusterSelect = screen.getByTestId('studio-execution-cluster');
    fireEvent.click(clusterSelect);
    fireEvent.click(
      await screen.findByRole('option', {name: /Cluster-238/}),
    );

    deferred.resolve({content: sinkTemplate.content});
    await waitFor(() => expect(dismissSpy).toHaveBeenCalled());

    expect(editor).toHaveValue(taskA.content);
    expect(successSpy).not.toHaveBeenCalled();
  });

  it('cancels in-flight and queued inserts on unmount without toasts or follow-up requests', async () => {
    const firstDeferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValueOnce(firstDeferred.promise);
    const loadingSpy = vi.spyOn(toast, 'loading').mockReturnValue('loading-1');
    const successSpy = vi.spyOn(toast, 'success');
    const errorSpy = vi.spyOn(toast, 'error');
    const dismissSpy = vi.spyOn(toast, 'dismiss');

    const {unmount} = await renderTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[1]);
    fireEvent.click(insertButtons[2]);

    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));
    expect(loadingSpy).toHaveBeenCalledTimes(1);

    unmount();
    expect(dismissSpy).toHaveBeenCalledWith('loading-1');

    firstDeferred.resolve({content: sourceTemplate.content});
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(renderCuratedTemplate).toHaveBeenCalledTimes(1);
    expect(loadingSpy).toHaveBeenCalledTimes(1);
    expect(successSpy).not.toHaveBeenCalled();
    expect(errorSpy).not.toHaveBeenCalled();
  });

  it('suppresses error toast and skips queued inserts when first request fails after unmount', async () => {
    const firstDeferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValueOnce(firstDeferred.promise);
    const loadingSpy = vi.spyOn(toast, 'loading').mockReturnValue('loading-2');
    const successSpy = vi.spyOn(toast, 'success');
    const errorSpy = vi.spyOn(toast, 'error');
    const dismissSpy = vi.spyOn(toast, 'dismiss');

    const {unmount} = await renderTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[1]);
    fireEvent.click(insertButtons[2]);

    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));
    unmount();
    expect(dismissSpy).toHaveBeenCalledWith('loading-2');

    firstDeferred.reject(new Error('network down'));
    await new Promise((resolve) => setTimeout(resolve, 20));

    expect(renderCuratedTemplate).toHaveBeenCalledTimes(1);
    expect(loadingSpy).toHaveBeenCalledTimes(1);
    expect(successSpy).not.toHaveBeenCalled();
    expect(errorSpy).not.toHaveBeenCalled();
  });

  it('preserves manual edits in saved draft when edit happens before insert commit', async () => {
    const deferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValueOnce(deferred.promise);
    const successSpy = vi.spyOn(toast, 'success');

    const editor = await openTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[1]);
    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));

    const manualContent = 'env { parallelism = 982 }';
    deferred.resolve({content: sourceTemplate.content});
    fireEvent.change(editor, {target: {value: manualContent}});
    await new Promise((resolve) => setTimeout(resolve, 30));

    expect(editor).toHaveValue(manualContent);
    expect(successSpy).not.toHaveBeenCalled();

    const tree = screen.getByTestId('studio-tree-area');
    fireEvent.click(
      await within(tree).findByRole('treeitem', {name: /TaskBeta/}),
    );
    await waitFor(() => expect(editor).toHaveValue(taskB.content));
    fireEvent.click(
      await within(tree).findByRole('treeitem', {name: /TaskAlpha/}),
    );
    await waitFor(() => expect(editor).toHaveValue(manualContent));
  });

  it('preserves switched execution cluster in saved draft when switch happens before insert commit', async () => {
    const deferred = createDeferred<{content: string}>();
    renderCuratedTemplate.mockReturnValueOnce(deferred.promise);
    const successSpy = vi.spyOn(toast, 'success');

    const editor = await openTemplatesSidebar();
    const insertButtons = screen.getAllByRole('button', {
      name: en.workbenchStudio.curatedInsert,
    });
    fireEvent.click(insertButtons[2]);
    await waitFor(() => expect(renderCuratedTemplate).toHaveBeenCalledTimes(1));

    const clusterSelect = screen.getByTestId('studio-execution-cluster');
    fireEvent.click(clusterSelect);
    const option238 = await screen.findByRole('option', {name: /Cluster-238/});

    deferred.resolve({content: sinkTemplate.content});
    fireEvent.click(option238);
    await new Promise((resolve) => setTimeout(resolve, 30));

    expect(editor).toHaveValue(taskA.content);
    expect(clusterSelect).toHaveTextContent(/Cluster-238/);
    expect(successSpy).not.toHaveBeenCalled();

    const tree = screen.getByTestId('studio-tree-area');
    fireEvent.click(
      await within(tree).findByRole('treeitem', {name: /TaskBeta/}),
    );
    await waitFor(() => expect(editor).toHaveValue(taskB.content));
    fireEvent.click(
      await within(tree).findByRole('treeitem', {name: /TaskAlpha/}),
    );
    await waitFor(() => expect(clusterSelect).toHaveTextContent(/Cluster-238/));
    expect(editor).toHaveValue(taskA.content);
  });
});
