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

import {act, fireEvent, render, screen, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {DataSyncStudio} from '../DataSyncStudio';

const {getTree, getTask, createTask} = vi.hoisted(() => ({
  getTree: vi.fn(),
  getTask: vi.fn(),
  createTask: vi.fn(),
}));

vi.mock('next/navigation', () => ({
  useRouter: () => ({}),
  usePathname: () => '/workbench',
  useSearchParams: () => new URLSearchParams(),
}));
vi.mock('@/hooks/use-auth', () => ({useAuth: () => ({user: {id: 1}})}));
vi.mock('@/components/common/monaco', () => ({
  useMonaco: () => null,
  MonacoEditor: ({
    value,
    onChange,
  }: {
    value: string;
    onChange: (value: string) => void;
  }) => (
    <textarea
      value={value}
      onChange={(event) => onChange(event.target.value)}
    />
  ),
  MonacoDiffEditor: () => null,
}));
vi.mock('@/lib/services', () => ({
  default: {
    cluster: {getClusters: async () => ({clusters: []})},
    monitoring: {listNotifiableUsers: async () => ({users: []})},
    sync: {
      getTree,
      getTask,
      createTask,
      listVersions: async () => ({items: []}),
      listGlobalVariables: async () => ({items: []}),
      listJobs: async () => ({items: [], total: 0}),
    },
  },
}));

const t = zh.workbenchStudio;
const files = ['one.conf', 'two.conf'].map((name, i) => ({
  id: 11 + i,
  parent_id: 1,
  name,
  node_type: 'file',
  created_by: 1,
  content: `env { parallelism = ${i + 1} }`,
}));
const folder = {
  id: 1,
  name: 'A',
  node_type: 'folder',
  created_by: 1,
  children: files,
};

async function renderTree() {
  render(
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
      <DataSyncStudio />
    </NextIntlClientProvider>,
  );
  const tree = await screen.findByRole('tree');
  const viewport = tree.closest<HTMLElement>(
    '[data-slot="scroll-area-viewport"]',
  )!;
  const row = within(tree).getByText(folder.name);
  fireEvent.click(row);
  return {tree, viewport, row};
}

async function newFolder() {
  fireEvent.pointerDown(screen.getByRole('button', {name: t.explorerActions}), {
    button: 0,
  });
  fireEvent.click(await screen.findByRole('menuitem', {name: t.newFolder}));
  return screen.getByPlaceholderText(t.newFolder);
}

async function submitFolder(input: HTMLElement) {
  fireEvent.change(input, {target: {value: 'e2e-test-tree-created'}});
  await act(async () => {
    fireEvent.keyDown(input, {key: 'Enter'});
  });
  expect(createTask).toHaveBeenCalledTimes(1);
  expect(createTask.mock.calls[0][0]).toMatchObject({
    node_type: 'folder',
    name: 'e2e-test-tree-created',
  });
  return createTask.mock.calls[0][0].parent_id;
}

describe('工作台资源树选择', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    getTree.mockResolvedValue({items: [folder]});
    getTask.mockImplementation(async (id: number) =>
      files.find((file) => file.id === id),
    );
    createTask.mockResolvedValue({id: 20});
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
  });

  afterEach(() => vi.unstubAllGlobals());

  it('左键点空白后从资源菜单新建到根目录，不重新展开收起的目录', async () => {
    const {viewport, row} = await renderTree();
    fireEvent.click(row);
    fireEvent.click(viewport);
    const input = await newFolder();
    expect(await submitFolder(input)).toBeUndefined();
    expect(screen.getByRole('treeitem', {name: 'A'})).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.queryByRole('treeitem', {selected: true})).toBeNull();
  });

  it('点目录后直接新建仍在目录内，滚动和点击行内输入框不清除选择', async () => {
    const {viewport} = await renderTree();
    fireEvent.scroll(viewport);
    fireEvent.click(viewport, {button: 1});
    const input = await newFolder();
    fireEvent.click(input);
    expect(screen.getByRole('treeitem', {selected: true})).toHaveTextContent(
      'A',
    );
    expect(await submitFolder(input)).toBe(folder.id);
  });

  it.each([
    ['空白处', undefined],
    ['目录', folder.id],
  ] as const)('右键点%s，按右键位置新建', async (_, expectedParent) => {
    const {viewport, row} = await renderTree();
    if (expectedParent) {
      fireEvent.click(viewport);
    }
    fireEvent.contextMenu(expectedParent ? row : viewport);
    fireEvent.click(screen.getByRole('menuitem', {name: t.newFolder}));
    expect(await submitFolder(screen.getByPlaceholderText(t.newFolder))).toBe(
      expectedParent,
    );
  });

  it('点空白清除文件高亮，快速打开新建到根目录并保留草稿', async () => {
    const {tree, viewport} = await renderTree();
    await act(async () =>
      fireEvent.click(within(tree).getByText(files[0].name)),
    );
    const editor = screen.getByDisplayValue(files[0].content);
    fireEvent.change(editor, {target: {value: 'unsaved'}});
    fireEvent.click(viewport);
    expect(screen.queryByRole('treeitem', {selected: true})).toBeNull();
    fireEvent.keyDown(window, {ctrlKey: true, key: 'p'});
    fireEvent.click(await screen.findByRole('option', {name: t.newFolder}));
    expect(
      await submitFolder(screen.getByPlaceholderText(t.newFolder)),
    ).toBeUndefined();
    expect(screen.getByRole('tab', {selected: true})).toHaveTextContent(
      files[0].name,
    );
    expect(editor).toHaveValue('unsaved');
    expect(editor).toBeInTheDocument();
  });

  it('切标签后的迟到响应不能恢复已清空的父目录', async () => {
    const {tree, viewport} = await renderTree();
    for (const file of files) {
      await act(async () => fireEvent.click(within(tree).getByText(file.name)));
    }
    const pending = Promise.withResolvers<(typeof files)[number]>();
    getTask.mockReturnValueOnce(pending.promise);
    fireEvent.mouseDown(screen.getByRole('tab', {name: files[0].name}), {
      button: 0,
    });
    expect(getTask).toHaveBeenLastCalledWith(files[0].id);
    const editor = screen.getByDisplayValue(files[0].content);
    fireEvent.change(editor, {target: {value: 'edited while loading'}});
    fireEvent.click(viewport);
    await act(async () => pending.resolve(files[0]));
    expect(editor).toHaveValue('edited while loading');
    expect(await submitFolder(await newFolder())).toBeUndefined();
    expect(screen.getAllByRole('tab', {name: /\.conf/})).toHaveLength(2);
  });
});
