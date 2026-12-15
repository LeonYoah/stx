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
import {render, screen, fireEvent, waitFor} from '@testing-library/react';
import {CuratedTemplatesManagePanel} from '../CuratedTemplatesManagePanel';
import services from '@/lib/services';

if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string) => {
    const messages: Record<string, string> = {
      curatedManage: '模板管理',
      templateLibraryCurated: '精选',
      templateLibraryPlugins: '插件默认',
      curatedSectionFilter: '筛选分区',
      curatedOriginOverrideShort: '副本',
      searchCurated: '搜索精选…',
      clearSearch: '清除搜索',
      all: '全部',
      rawDefaultParamHint: '按集群已装插件生成全部参数清单',
      rawDefaultNeedsCluster: '请先切换到集群模式并选择集群',
      sourceTemplate: 'Source',
      transformTemplate: 'Transform',
      sinkTemplate: 'Sink',
      selectSourcePlugin: '选择 Source 插件',
      selectTransformPlugin: '选择 Transform 插件',
      selectSinkPlugin: '选择 Sink 插件',
      noMatchingPlugins: '暂无匹配插件',
      curatedReadonlyEditHint: '系统模板只读，创建副本后可编辑',
      curatedInsert: '插入',
      curatedCreate: '新建精选',
      curatedEdit: '编辑',
      curatedCopy: '复制',
      curatedCreateCopy: '创建副本',
      curatedCreateCopyHint: '基于此模板创建可编辑的副本',
      curatedCopyScript: '复制脚本',
      curatedScriptCopied: 'HOCON 脚本已复制到剪贴板',
      curatedCopyScriptFailed: '复制脚本失败',
      curatedPreview: '预览',
      curatedPreviewTitle: '模板脚本预览',
      curatedPreviewScriptHeading: 'HOCON 脚本内容',
      curatedToggleInlinePreview: '展开脚本',
      curatedHideInlinePreview: '收起脚本',
      curatedEditContent: '模板内容',
      curatedBuiltinReadonly: '系统只读',
      curatedOriginBuiltin: '系统',
      curatedOriginUser: '我的',
      curatedOriginOverride: '系统副本',
      curatedHasOverride: '已有副本',
      curatedSectionAll: '全部分区',
      curatedOriginAll: '全部来源',
      curatedSaveName: '模板名称',
      curatedSaveDescription: '描述',
      curatedSaveSection: '分区',
      confirm: '确定',
      cancel: '取消',
      close: '关闭',
      delete: '删除',
    };
    return messages[key] || key;
  },
}));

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
    description: 'System template for MySQL source CDC',
    section: 'source' as const,
    mode: 'batch',
    pattern: 'source',
    content: 'source {\n  MySQL-CDC {\n    result_table_name = "mysql_tbl"\n  }\n}',
    enabled: true,
    origin: 'builtin' as const,
    has_override: false,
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

    const createCopyButtons = screen.getAllByRole('button', {name: /创建副本/});
    expect(createCopyButtons.length).toBe(2);

    const copyScriptButtons = screen.getAllByRole('button', {name: /复制脚本/});
    expect(copyScriptButtons.length).toBe(2);

    const editButtons = screen.getAllByRole('button', {name: /^编辑$/});
    expect(editButtons).toHaveLength(1);
    expect(editButtons[0].hasAttribute('disabled')).toBe(false);
    const deleteButtons = screen.getAllByRole('button', {name: /^删除$/});
    expect(deleteButtons).toHaveLength(1);
    expect(deleteButtons[0].hasAttribute('disabled')).toBe(false);
    expect(screen.queryByText(/查看全部精选/)).toBeNull();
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

  it('copies HOCON script to clipboard when clicking "复制脚本"', async () => {
    render(<CuratedTemplatesManagePanel />);

    await waitFor(() => {
      expect(screen.getByText('MySQL Source Template')).toBeInTheDocument();
    });

    const copyScriptButtons = screen.getAllByRole('button', {name: /复制脚本/});
    fireEvent.click(copyScriptButtons[0]);

    await waitFor(() => {
      expect(clipboardWriteText).toHaveBeenCalledWith(mockTemplates[0].content);
    });
  });

  it('expands inline script preview when clicking "展开脚本"', async () => {
    render(<CuratedTemplatesManagePanel />);

    await waitFor(() => {
      expect(screen.getByText('MySQL Source Template')).toBeInTheDocument();
    });

    const toggleButtons = screen.getAllByRole('button', {name: /展开脚本/});
    fireEvent.click(toggleButtons[0]);

    await waitFor(() => {
      expect(screen.getByText('HOCON (source)')).toBeInTheDocument();
      expect(screen.getByText(/result_table_name = "mysql_tbl"/)).toBeInTheDocument();
    });
  });

  it('opens wide preview dialog with Monaco Editor when clicking "预览"', async () => {
    render(<CuratedTemplatesManagePanel clusterId="10" />);

    await waitFor(() => {
      expect(screen.getByText('MySQL Source Template')).toBeInTheDocument();
    });

    const previewButtons = screen.getAllByRole('button', {name: /预览/});
    fireEvent.click(previewButtons[0]);

    await waitFor(() => {
      expect(screen.getByText('HOCON 脚本内容')).toBeInTheDocument();
      const monacoEditors = screen.getAllByTestId('monaco-editor');
      expect(monacoEditors.length).toBeGreaterThan(0);
      expect(monacoEditors[0]).toHaveAttribute('data-readonly', 'true');
    });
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
      expect(screen.getByLabelText('分区')).toBeInTheDocument();
      expect(screen.getByLabelText('描述')).toBeInTheDocument();
      expect(screen.getByText('模板内容')).toBeInTheDocument();
      const monacoEditors = screen.getAllByTestId('monaco-editor');
      expect(monacoEditors.length).toBeGreaterThan(0);
      expect(monacoEditors[0]).toHaveAttribute('data-readonly', 'false');
    });
  });
});
