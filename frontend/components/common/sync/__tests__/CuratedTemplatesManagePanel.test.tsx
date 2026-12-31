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

import React from 'react';
import {describe, it, expect, vi, beforeEach} from 'vitest';
import {render as renderUI, screen, fireEvent, waitFor, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import zh from '@/lib/i18n/locales/zh.json';
import en from '@/lib/i18n/locales/en.json';
import {CuratedTemplatesManagePanel} from '../CuratedTemplatesManagePanel';
import services from '@/lib/services';

if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

function render(ui: React.ReactElement, locale: 'zh' | 'en' = 'zh') {
  return renderUI(
    <NextIntlClientProvider locale={locale} messages={locale === 'zh' ? zh : en}>
      {ui}
    </NextIntlClientProvider>,
  );
}

vi.mock('next-themes', () => ({
  useTheme: () => ({resolvedTheme: 'dark'}),
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
  },
}));

const clipboardWriteText = vi.fn().mockResolvedValue(undefined);
Object.assign(navigator, {clipboard: {writeText: clipboardWriteText}});

vi.mock('@/lib/services', () => ({
  default: {
    sync: {
      listCuratedTemplates: vi.fn(),
      renderCuratedTemplate: vi.fn(),
      forkCuratedTemplate: vi.fn(),
      createCuratedTemplate: vi.fn(),
      updateCuratedTemplate: vi.fn(),
      deleteCuratedTemplate: vi.fn(),
    },
  },
}));

vi.mock('@/components/common/monaco', () => ({
  MonacoEditor: ({value, onChange, options}: any) => (
    <div data-testid='monaco-editor' data-readonly={String(!!options?.readOnly)}>
      <textarea
        data-testid='mock-monaco-textarea'
        value={value}
        readOnly={options?.readOnly}
        onChange={(e) => onChange?.(e.target.value)}
      />
    </div>
  ),
}));

const mockTemplates = [
  {
    id: 1,
    builtin_id: 'builtin-mysql-source',
    name: 'MySQL Source Template',
    description: '精选片段：MySQL Source Template',
    section: 'source' as const,
    mode: 'batch',
    pattern: 'source',
    content: 'source {\n  MySQL-CDC {\n    result_table_name = "mysql_tbl"\n  }\n}',
    enabled: true,
    origin: 'builtin' as const,
    has_override: true,
  },
  {
    id: 2,
    name: 'My Custom Kafka Sink',
    description: 'Custom Kafka sink for audit events',
    section: 'sink' as const,
    mode: 'streaming',
    pattern: 'sink',
    content: 'sink {\n  Kafka {\n    topic = "audit_events"\n  }\n}',
    enabled: true,
    origin: 'user' as const,
  },
];

describe('CuratedTemplatesManagePanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(services.sync.listCuratedTemplates).mockResolvedValue({
      items: mockTemplates,
      total: mockTemplates.length,
    });
    vi.mocked(services.sync.renderCuratedTemplate).mockResolvedValue({
      content: 'source {\n  MySQL-CDC {\n    result_table_name = "mysql_tbl"\n  }\n}',
    });
  });

  it('renders template list with disambiguated action buttons and tags', async () => {
    render(<CuratedTemplatesManagePanel />);

    await waitFor(() => {
      expect(screen.getByText('MySQL Source Template')).toBeInTheDocument();
      expect(screen.getByText('My Custom Kafka Sink')).toBeInTheDocument();
    });

    expect(screen.queryByRole('button', {name: /复制|预览|编辑|删除/})).toBeNull();
    expect(screen.queryByText(mockTemplates[0].description)).toBeNull();
    expect(screen.getByText(mockTemplates[1].description)).toBeInTheDocument();
    const menus = screen.getAllByRole('button', {name: '更多'});
    expect(menus).toHaveLength(2);
    fireEvent.keyDown(menus[0], {key: 'Enter'});
    const menu = within(await screen.findByRole('menu'));
    expect(menu.getAllByRole('menuitem')).toHaveLength(1);
    expect(menu.getByRole('menuitem', {name: '创建副本'})).toBeEnabled();
  });

  it('labels combo as job while preserving its section when filtering, inserting and saving', async () => {
    const script = {
      ...mockTemplates[0],
      builtin_id: 'example',
      name: 'Example',
      section: 'combo' as const,
      content: 'source {}\nsink {}',
    };
    vi.mocked(services.sync.listCuratedTemplates).mockResolvedValue({
      items: [...mockTemplates, script],
      total: 3,
    });
    const onInsert = vi.fn();
    render(<CuratedTemplatesManagePanel onInsert={onInsert} />);
    await screen.findByText(script.name);
    const filter = within(screen.getByRole('group', {name: '筛选模板类型'}));
    const job = filter.getByRole('button', {name: 'job'});
    const source = filter.getByRole('button', {name: 'source'});
    fireEvent.click(job);
    expect(job).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByText(mockTemplates[0].name)).toBeNull();
    fireEvent.click(source);
    expect(screen.getByText(mockTemplates[0].name)).toBeInTheDocument();
    expect(screen.getByText(script.name)).toBeInTheDocument();
    expect(screen.queryByText(mockTemplates[1].name)).toBeNull();
    fireEvent.click(source);
    fireEvent.click(screen.getByRole('button', {name: '插入'}));
    expect(onInsert).toHaveBeenCalledWith(script);
    fireEvent.click(screen.getByRole('button', {name: '展开脚本'}));
    expect(screen.getByText('HOCON · job')).toBeInTheDocument();
    expect(screen.queryByText(/combo/i)).toBeNull();
    fireEvent.click(screen.getByRole('button', {name: '预览'}));
    const preview = within(await screen.findByRole('dialog'));
    expect(preview.getByText('job')).toBeInTheDocument();
    fireEvent.click(preview.getByRole('button', {name: '创建副本'}));
    await waitFor(() =>
      expect(screen.getByLabelText('模板类型')).toHaveTextContent('job（完整作业 · 替换全文）'),
    );
    fireEvent.click(screen.getByRole('button', {name: '保存'}));
    await waitFor(() => expect(services.sync.createCuratedTemplate).toHaveBeenCalledWith(
      expect.objectContaining({section: 'combo', content: script.content}),
    ));
  });

  it.each(['zh', 'en'] as const)('keeps SeaTunnel terms in the %s filter and describes job', async (locale) => {
    render(<CuratedTemplatesManagePanel />, locale);
    await screen.findByText(mockTemplates[0].name);
    const filter = within(screen.getByRole('group', {name: /筛选模板类型|Filter template types/}));
    expect(filter.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'env', 'source', 'transform', 'sink', 'job',
    ]);
    fireEvent.focus(filter.getByRole('button', {name: 'job'}));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      locale === 'zh'
        ? '完整作业配置，插入将替换全部脚本'
        : 'Full job config — inserting replaces all editor content.',
    );
  });

  it('keeps editing and deletion available for owned templates only', async () => {
    render(<CuratedTemplatesManagePanel />);
    const menus = await screen.findAllByRole('button', {name: '更多'});
    fireEvent.keyDown(menus[1], {key: 'Enter'});
    const menu = within(await screen.findByRole('menu'));
    expect(menu.getByRole('menuitem', {name: '创建副本'})).toBeEnabled();
    expect(menu.getByRole('menuitem', {name: '删除'})).toBeEnabled();
    fireEvent.click(menu.getByRole('menuitem', {name: '编辑'}));
    expect(await screen.findByLabelText('模板名称')).toHaveValue(mockTemplates[1].name);
  });

  it('lists legacy copies under Mine and previews their own scripts', async () => {
    const legacy = {
      ...mockTemplates[0],
      origin: 'override' as const,
      name: 'Existing copy',
      content: 'legacy script',
      id: 17,
    };
    vi.mocked(services.sync.listCuratedTemplates).mockResolvedValue({
      items: [...mockTemplates, legacy],
      total: 3,
    });
    vi.mocked(services.sync.renderCuratedTemplate).mockResolvedValue({content: 'legacy rendered'});
    render(<CuratedTemplatesManagePanel clusterId='8' />);
    await screen.findByText(legacy.name);
    const filter = within(screen.getByRole('group', {name: '全部来源'}));
    expect(filter.getAllByRole('button')).toHaveLength(3);
    expect(screen.queryByText(/已有副本|系统副本/)).toBeNull();
    fireEvent.click(filter.getByRole('button', {name: '我的'}));
    expect(screen.getByText(legacy.name)).toBeInTheDocument();
    expect(screen.getByText(mockTemplates[1].name)).toBeInTheDocument();
    expect(screen.queryByText(mockTemplates[0].name)).toBeNull();
    fireEvent.click(screen.getAllByRole('button', {name: '展开脚本'})[1]);
    const copy = screen.getByRole('button', {name: '复制'});
    fireEvent.click(copy);
    await waitFor(() => expect(copy).toHaveAttribute('data-copy-state', 'copied'));
    expect(clipboardWriteText).toHaveBeenCalledWith(legacy.content);
    fireEvent.click(screen.getByRole('button', {name: '预览'}));
    expect(await screen.findByDisplayValue('legacy rendered')).toBeInTheDocument();
    expect(services.sync.renderCuratedTemplate).toHaveBeenCalledWith({id: 17, cluster_id: 8});
  });

  it.each([0, 1])('opens an unsaved editable copy from template %i', async (index) => {
    const source = mockTemplates[index];
    render(<CuratedTemplatesManagePanel />);
    const menus = await screen.findAllByRole('button', {name: '更多'});
    fireEvent.keyDown(menus[index], {key: 'Enter'});
    fireEvent.click(await screen.findByRole('menuitem', {name: '创建副本'}));
    const editor = within(await screen.findByRole('dialog', {name: '创建副本'}));
    expect(editor.getByLabelText('模板名称')).toHaveValue(`${source.name} · 副本`);
    expect(editor.getByTestId('mock-monaco-textarea')).toHaveValue(source.content);
    expect(editor.getByLabelText('描述')).toHaveValue(index ? source.description : '');
    fireEvent.click(editor.getByRole('button', {name: '取消'}));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(services.sync.forkCuratedTemplate).not.toHaveBeenCalled();
    expect(services.sync.createCuratedTemplate).not.toHaveBeenCalled();
    expect(services.sync.updateCuratedTemplate).not.toHaveBeenCalled();
  });

  it('saves a new personal template from preview and selects Mine', async () => {
    const source = mockTemplates[0];
    const existing = {...mockTemplates[1], name: `${source.name} · 副本`};
    vi.mocked(services.sync.listCuratedTemplates).mockResolvedValueOnce({
      items: [source, existing], total: 2,
    });
    render(<CuratedTemplatesManagePanel />);
    const filter = within(screen.getByRole('group', {name: '全部来源'}));
    fireEvent.click(filter.getByRole('button', {name: '系统'}));
    fireEvent.click(await screen.findByRole('button', {name: '展开脚本'}));
    fireEvent.click(screen.getByRole('button', {name: '预览'}));
    fireEvent.click(await screen.findByRole('button', {name: '创建副本'}));
    const editor = within(await screen.findByRole('dialog', {name: '创建副本'}));
    expect(editor.getByLabelText('模板名称')).toHaveValue(`${source.name} · 副本 2`);
    fireEvent.change(editor.getByTestId('mock-monaco-textarea'), {target: {value: 'new content'}});
    fireEvent.click(editor.getByRole('button', {name: '保存'}));
    await waitFor(() => expect(filter.getByRole('button', {name: '我的'})).toHaveAttribute('aria-pressed', 'true'));
    expect(services.sync.createCuratedTemplate).toHaveBeenCalledTimes(1);
    expect(services.sync.createCuratedTemplate).toHaveBeenCalledWith({
      name: `${source.name} · 副本 2`,
      mode: source.mode,
      pattern: source.pattern,
      section: source.section,
      content: 'new content',
    });
    expect(services.sync.forkCuratedTemplate).not.toHaveBeenCalled();
    expect(services.sync.updateCuratedTemplate).not.toHaveBeenCalled();
  });

  it('opens the read-only hint from the builtin origin badge via keyboard focus', async () => {
    render(<CuratedTemplatesManagePanel />);

    await waitFor(() => {
      expect(screen.getByText('MySQL Source Template')).toBeInTheDocument();
    });

    const badgeButton = screen
      .getAllByRole('button', {name: '系统'})
      .find((el) => el.getAttribute('data-slot') === 'tooltip-trigger');
    expect(badgeButton).toBeTruthy();
    expect(badgeButton?.getAttribute('type')).toBe('button');
    expect(screen.queryByText('系统模板只读，创建副本后可编辑')).toBeNull();
    fireEvent.focus(badgeButton!);
    await waitFor(() => {
      expect(
        screen.getAllByText('系统模板只读，创建副本后可编辑').length,
      ).toBeGreaterThan(0);
    });
    expect(
      screen
        .getAllByRole('button', {name: '我的'})
        .filter((el) => el.getAttribute('data-slot') === 'tooltip-trigger'),
    ).toHaveLength(0);
  });

  it('shows a single copy and preview action only while expanded', async () => {
    render(<CuratedTemplatesManagePanel />);
    const toggle = (await screen.findAllByRole('button', {name: '展开脚本'}))[0];
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('HOCON · source')).toBeInTheDocument();
    expect(screen.getByText(/result_table_name = "mysql_tbl"/)).toBeInTheDocument();
    expect(screen.getByRole('button', {name: '预览'})).toBeEnabled();
    const copy = screen.getByRole('button', {name: '复制'});
    fireEvent.click(copy);
    await waitFor(() => expect(copy).toHaveAttribute('data-copy-state', 'copied'));
    expect(clipboardWriteText).toHaveBeenCalledWith(mockTemplates[0].content);
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('button', {name: /复制|预览/})).toBeNull();
  });

  it('copies the rendered preview once and omits a redundant description', async () => {
    vi.mocked(services.sync.renderCuratedTemplate).mockResolvedValue({content: 'rendered'});
    render(<CuratedTemplatesManagePanel clusterId='10' />);
    fireEvent.click((await screen.findAllByRole('button', {name: '展开脚本'}))[0]);
    fireEvent.click(screen.getByRole('button', {name: '预览'}));
    const dialog = await screen.findByRole('dialog');
    const preview = within(dialog);
    expect(dialog).not.toHaveAttribute('aria-describedby');
    expect(preview.queryByText(mockTemplates[0].description)).toBeNull();
    expect(preview.getByTestId('monaco-editor')).toHaveAttribute('data-readonly', 'true');
    expect(await preview.findByDisplayValue('rendered')).toBeInTheDocument();
    expect(services.sync.renderCuratedTemplate).toHaveBeenCalledWith({
      builtin_id: mockTemplates[0].builtin_id,
      cluster_id: 10,
    });
    fireEvent.click(preview.getByRole('button', {name: /^复制/}));
    await waitFor(() => expect(clipboardWriteText).toHaveBeenCalledWith('rendered'));
    expect(preview.getByRole('button', {name: '创建副本'})).toBeEnabled();
    fireEvent.click(preview.getByRole('button', {name: '关闭'}));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('keeps distinct preview descriptions and leaves editing in the card menu', async () => {
    render(<CuratedTemplatesManagePanel />);
    fireEvent.click((await screen.findAllByRole('button', {name: '展开脚本'}))[1]);
    fireEvent.click(screen.getByRole('button', {name: '预览'}));
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveAccessibleDescription(mockTemplates[1].description);
    expect(within(dialog).queryByRole('button', {name: '编辑'})).toBeNull();
  });

  it('inserts a template when onInsert is provided', async () => {
    const onInsert = vi.fn();
    render(<CuratedTemplatesManagePanel onInsert={onInsert} />);

    await waitFor(() => {
      expect(screen.getByText('MySQL Source Template')).toBeInTheDocument();
    });

    const insertButtons = screen.getAllByRole('button', {name: /^插入$/});
    expect(insertButtons.length).toBe(2);
    fireEvent.click(insertButtons[0]);
    expect(onInsert).toHaveBeenCalledTimes(1);
    expect(onInsert.mock.calls[0][0].name).toBe('MySQL Source Template');
  });

  it('shows plugin defaults as a first-class library view', async () => {
    const onInsertPlugin = vi.fn();
    render(
      <CuratedTemplatesManagePanel
        pluginInsert={{
          executionMode: 'cluster',
          clusterId: '1',
          loading: false,
          pendingType: null,
          loadingText: null,
          sourceItems: [{value: 'mysql', label: 'MySQL'}],
          transformItems: [],
          sinkItems: [],
          onInsertPlugin,
        }}
      />,
    );

    await waitFor(() => {
      expect(screen.getByRole('button', {name: '插件默认'})).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', {name: '插件默认'}));
    await waitFor(() => {
      expect(screen.getByTestId('sync-plugin-defaults-hint')).toBeInTheDocument();
    });
    expect(screen.getByLabelText('Source')).toBeInTheDocument();
    expect(screen.getByLabelText('Transform')).toBeInTheDocument();
    expect(screen.getByLabelText('Sink')).toBeInTheDocument();
  });

  it('opens wide edit dialog with Monaco Editor when clicking "新建精选"', async () => {
    render(<CuratedTemplatesManagePanel />);

    const createButton = screen.getByRole('button', {name: /新建精选/});
    fireEvent.click(createButton);

    await waitFor(() => {
      expect(screen.getByLabelText('模板名称')).toBeInTheDocument();
      expect(screen.getByLabelText('模板类型')).toBeInTheDocument();
      expect(screen.getByLabelText('描述')).toBeInTheDocument();
      expect(screen.getByText('模板内容')).toBeInTheDocument();
      const monacoEditors = screen.getAllByTestId('monaco-editor');
      expect(monacoEditors.length).toBeGreaterThan(0);
      expect(monacoEditors[0]).toHaveAttribute('data-readonly', 'false');
    });
  });
});
