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
import {describe, it, expect, vi} from 'vitest';
import {render, screen, fireEvent} from '@testing-library/react';
import {StudioTreeContextMenu} from '../StudioTreeContextMenu';
import type {SyncTaskTreeNode} from '../sync-studio-utils';

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string) => key,
}));

const mockNode: SyncTaskTreeNode = {
  id: 10,
  parent_id: 1,
  node_type: 'file',
  name: 'test_task.conf',
  description: '',
  cluster_id: 1,
  engine_version: '2.3.8',
  mode: 'batch',
  status: 'draft',
  content_format: 'hocon',
  content: '',
  job_name: 'test',
  definition: {},
  sort_order: 0,
  current_version: 1,
  can_edit: true,
  can_run: true,
};

describe('StudioTreeContextMenu', () => {
  it('does not render when open is false', () => {
    const {container} = render(
      <StudioTreeContextMenu
        menuState={{
          open: false,
          x: 100,
          y: 100,
          kind: 'file',
          node: mockNode,
        }}
        onClose={vi.fn()}
        onCreateFile={vi.fn()}
        onCreateFolder={vi.fn()}
        onRename={vi.fn()}
        onMove={vi.fn()}
        onCopyFile={vi.fn()}
        onDelete={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('renders all actions and handles clicks for a file node', () => {
    const onRename = vi.fn();
    const onCopyFile = vi.fn();
    const onDelete = vi.fn();
    const onExport = vi.fn();
    const onRefresh = vi.fn();
    const onClose = vi.fn();

    render(
      <StudioTreeContextMenu
        menuState={{
          open: true,
          x: 100,
          y: 100,
          kind: 'file',
          node: mockNode,
        }}
        onClose={onClose}
        onCreateFile={vi.fn()}
        onCreateFolder={vi.fn()}
        onRename={onRename}
        onMove={vi.fn()}
        onCopyFile={onCopyFile}
        onDelete={onDelete}
        onExport={onExport}
        onRefresh={onRefresh}
      />,
    );

    const menu = screen.getByRole('menu');
    expect(menu.className).toContain('z-[60]');
    expect(menu.parentElement).toBe(document.body);
    expect(menu.style.transformOrigin).toBe('top left');

    expect(screen.getByText('rename')).toBeInTheDocument();
    expect(screen.getByText('copyFile')).toBeInTheDocument();
    expect(screen.getByText('delete')).toBeInTheDocument();
    expect(screen.getByText('refresh')).toBeInTheDocument();

    const exportBtn = screen.getByRole('menuitem', {name: 'bundleExport'});
    expect(exportBtn.querySelector('svg')).not.toBeNull();
    fireEvent.click(exportBtn);
    expect(onExport).toHaveBeenCalledWith(10);

    fireEvent.click(screen.getByText('rename'));
    expect(onClose).toHaveBeenCalled();
    expect(onRename).toHaveBeenCalledWith(mockNode);

    fireEvent.click(screen.getByText('copyFile'));
    expect(onCopyFile).toHaveBeenCalledWith(mockNode);

    fireEvent.click(screen.getByText('delete'));
    expect(onDelete).toHaveBeenCalledWith(mockNode);

    fireEvent.click(screen.getByText('refresh'));
    expect(onRefresh).toHaveBeenCalled();
  });

  it('renders new folder, new file, and exportFolderJson for folder node', () => {
    const folderNode: SyncTaskTreeNode = {
      ...mockNode,
      id: 2,
      node_type: 'folder',
      name: 'subfolder',
    };
    const onCreateFile = vi.fn();
    const onCreateFolder = vi.fn();
    const onImport = vi.fn();
    const onExport = vi.fn();

    render(
      <StudioTreeContextMenu
        menuState={{
          open: true,
          x: 100,
          y: 100,
          kind: 'folder',
          node: folderNode,
        }}
        onClose={vi.fn()}
        onCreateFile={onCreateFile}
        onCreateFolder={onCreateFolder}
        onRename={vi.fn()}
        onMove={vi.fn()}
        onCopyFile={vi.fn()}
        onDelete={vi.fn()}
        onImport={onImport}
        onExport={onExport}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByText('newFolder')).toBeInTheDocument();
    expect(screen.getByText('newFile')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('menuitem', {name: 'bundleImport'}));
    expect(onImport).toHaveBeenCalledWith(2);
    const exportFolderBtn = screen.getByRole('menuitem', {
      name: 'exportFolderJson',
    });
    expect(exportFolderBtn.querySelector('svg')).not.toBeNull();
    fireEvent.click(exportFolderBtn);
    expect(onExport).toHaveBeenCalledWith(2);

    fireEvent.click(screen.getByText('newFile'));
    expect(onCreateFile).toHaveBeenCalledWith(folderNode);

    fireEvent.click(screen.getByText('newFolder'));
    expect(onCreateFolder).toHaveBeenCalledWith(folderNode);
  });

  it('supports keyboard arrow navigation and restores focus on Escape', () => {
    const trigger = document.createElement('button');
    document.body.appendChild(trigger);
    trigger.focus();

    const onClose = vi.fn();
    render(
      <StudioTreeContextMenu
        menuState={{
          open: true,
          x: 100,
          y: 100,
          kind: 'root',
          node: null,
        }}
        onClose={onClose}
        onCreateFile={vi.fn()}
        onCreateFolder={vi.fn()}
        onRename={vi.fn()}
        onMove={vi.fn()}
        onCopyFile={vi.fn()}
        onDelete={vi.fn()}
        onExport={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );

    const menu = screen.getByRole('menu');
    const items = screen.getAllByRole('menuitem');
    fireEvent.keyDown(menu, {key: 'ArrowDown'});
    expect(document.activeElement).toBe(items[0]);
    fireEvent.keyDown(menu, {key: 'ArrowDown'});
    expect(document.activeElement).toBe(items[1]);
    fireEvent.keyDown(menu, {key: 'End'});
    expect(document.activeElement).toBe(items[items.length - 1]);
    fireEvent.keyDown(menu, {key: 'Home'});
    expect(document.activeElement).toBe(items[0]);

    fireEvent.keyDown(window, {key: 'Escape'});
    expect(onClose).toHaveBeenCalledOnce();
    expect(document.activeElement).toBe(trigger);
    trigger.remove();
  });

  it('hides delete for team-editable members but keeps it for the owner', () => {
    const baseMenuProps = {
      onClose: vi.fn(),
      onCreateFile: vi.fn(),
      onCreateFolder: vi.fn(),
      onRename: vi.fn(),
      onMove: vi.fn(),
      onCopyFile: vi.fn(),
      onDelete: vi.fn(),
      onRefresh: vi.fn(),
    };

    const teamEditableNode: SyncTaskTreeNode = {
      ...mockNode,
      is_owner: false,
      created_by: 1,
      can_edit: true,
    };
    const {unmount} = render(
      <StudioTreeContextMenu
        menuState={{
          open: true,
          x: 100,
          y: 100,
          kind: 'file',
          node: teamEditableNode,
        }}
        {...baseMenuProps}
      />,
    );
    expect(screen.getByText('rename')).toBeInTheDocument();
    expect(screen.queryByText('delete')).not.toBeInTheDocument();
    unmount();

    const ownerNode: SyncTaskTreeNode = {
      ...mockNode,
      is_owner: true,
      created_by: 1,
      can_edit: false,
    };
    render(
      <StudioTreeContextMenu
        menuState={{
          open: true,
          x: 100,
          y: 100,
          kind: 'file',
          node: ownerNode,
        }}
        {...baseMenuProps}
      />,
    );
    expect(screen.getByText('delete')).toBeInTheDocument();
  });

  it('offers collapse all on the root menu when folders are expanded', () => {
    const onToggleCollapseAll = vi.fn();
    render(
      <StudioTreeContextMenu
        menuState={{
          open: true,
          x: 100,
          y: 100,
          kind: 'root',
          node: null,
        }}
        onClose={vi.fn()}
        onCreateFile={vi.fn()}
        onCreateFolder={vi.fn()}
        onRename={vi.fn()}
        onMove={vi.fn()}
        onCopyFile={vi.fn()}
        onDelete={vi.fn()}
        onRefresh={vi.fn()}
        onToggleCollapseAll={onToggleCollapseAll}
        foldersExpanded
      />,
    );

    fireEvent.click(screen.getByText('collapseAll'));
    expect(onToggleCollapseAll).toHaveBeenCalled();
  });
});
