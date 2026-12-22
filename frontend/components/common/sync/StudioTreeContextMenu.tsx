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

import React, { useEffect, useRef, useLayoutEffect, useState } from 'react';
import { useTranslations } from 'next-intl';
import {FolderInput} from 'lucide-react';
import {
  AnimatedChevronsUpDownIcon as ChevronsUpDown,
  AnimatedCopyIcon as Copy,
  AnimatedFilePlus2Icon as FilePlus2,
  AnimatedFolderPlusIcon as FolderPlus,
  AnimatedPencilIcon as Pencil,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import { SyncTaskTreeNode, TreeContextMenuState } from './sync-studio-utils';

export interface StudioTreeContextMenuProps {
  menuState: TreeContextMenuState;
  onClose: () => void;
  onCreateFile: (folderNode: SyncTaskTreeNode | null) => void;
  onCreateFolder: (folderNode: SyncTaskTreeNode | null) => void;
  onRename: (node: SyncTaskTreeNode) => void;
  onMove: (node: SyncTaskTreeNode) => void;
  onCopyFile: (node: SyncTaskTreeNode) => void;
  onDelete: (node: SyncTaskTreeNode) => void;
  onExport?: (id?: number) => void;
  onRefresh: () => void;
  onToggleCollapseAll?: () => void;
  foldersExpanded?: boolean;
}

export function StudioTreeContextMenu({
  menuState,
  onClose,
  onCreateFile,
  onCreateFolder,
  onRename,
  onMove,
  onCopyFile,
  onDelete,
  onExport,
  onRefresh,
  onToggleCollapseAll,
  foldersExpanded = false,
}: StudioTreeContextMenuProps) {
  const t = useTranslations('workbenchStudio');
  const menuRef = useRef<HTMLDivElement>(null);
  const [adjustedPos, setAdjustedPos] = useState<{ x: number; y: number }>({
    x: menuState.x,
    y: menuState.y,
  });

  useLayoutEffect(() => {
    if (!menuRef.current) {
      return;
    }
    const rect = menuRef.current.getBoundingClientRect();
    const padding = 12;
    let nextX = menuState.x;
    let nextY = menuState.y;

    if (nextX + rect.width > window.innerWidth - padding) {
      nextX = Math.max(padding, window.innerWidth - rect.width - padding);
    }
    if (nextY + rect.height > window.innerHeight - padding) {
      nextY = Math.max(padding, window.innerHeight - rect.height - padding);
    }
    setAdjustedPos({ x: nextX, y: nextY });
  }, [menuState.x, menuState.y]);

  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        onClose();
      }
    };
    const handlePointerDown = (event: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
        onClose();
      }
    };

    window.addEventListener('keydown', handleKeyDown);
    window.addEventListener('mousedown', handlePointerDown);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('mousedown', handlePointerDown);
    };
  }, [onClose]);

  if (!menuState.open) {
    return null;
  }

  const isRoot = menuState.kind === 'root';
  const isFolder = menuState.kind === 'folder';
  const isFile = menuState.kind === 'file';
  const canEdit = menuState.node?.can_edit !== false;

  const canDelete =
    menuState.node != null &&
    (menuState.node.is_owner === true ||
      menuState.node.created_by === 0 ||
      (menuState.node.is_owner === undefined && canEdit));

  return (
    <div
      ref={menuRef}
      className='fixed z-50 min-w-[170px] select-none rounded-lg border border-border/80 bg-popover/95 p-1 text-xs text-popover-foreground shadow-xl backdrop-blur-md animate-in fade-in-0 zoom-in-95'
      style={{ left: adjustedPos.x, top: adjustedPos.y }}
      onContextMenu={(e) => e.preventDefault()}
    >
      {isRoot || isFolder ? (
        <>
          <button
            type='button'
            className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground'
            onClick={() => {
              onClose();
              onCreateFolder(menuState.node || null);
            }}
          >
            <FolderPlus className='mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground' />
            <span>{t('newFolder')}</span>
          </button>
          {isFolder ? (
            <button
              type='button'
              className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground'
              onClick={() => {
                onClose();
                if (menuState.node) {
                  onCreateFile(menuState.node);
                }
              }}
            >
              <FilePlus2 className='mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground' />
              <span>{t('newFile')}</span>
            </button>
          ) : null}
          <div className='my-1 h-px bg-border/40' />
        </>
      ) : null}

      {onExport && (
        <button
          type='button'
          className='flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs hover:bg-accent'
          onClick={() => {
            onClose();
            onExport(menuState.node?.id);
          }}
        >
          {t('bundleExport')}
        </button>
      )}
      {!isRoot && canEdit && menuState.node ? (
        <>
          <button
            type='button'
            className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground'
            onClick={() => {
              onClose();
              if (menuState.node) {
                onRename(menuState.node);
              }
            }}
          >
            <Pencil className='mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground' />
            <span>{t('rename')}</span>
            <span className='ml-auto font-mono text-[10px] text-muted-foreground/60'>
              F2
            </span>
          </button>
          <button
            type='button'
            className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground'
            onClick={() => {
              onClose();
              if (menuState.node) {
                onMove(menuState.node);
              }
            }}
          >
            <FolderInput className='mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground' />
            <span>{t('moveTo')}</span>
          </button>
        </>
      ) : null}

      {isFile && menuState.node ? (
        <button
          type='button'
          className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground'
          onClick={() => {
            onClose();
            if (menuState.node) {
              onCopyFile(menuState.node);
            }
          }}
        >
          <Copy className='mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground' />
          <span>{t('copyFile')}</span>
        </button>
      ) : null}

      {!isRoot && canDelete && menuState.node ? (
        <>
          <div className='my-1 h-px bg-border/40' />
          <button
            type='button'
            className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-destructive transition-colors hover:bg-destructive/10'
            onClick={() => {
              onClose();
              if (menuState.node) {
                onDelete(menuState.node);
              }
            }}
          >
            <Trash2 className='mr-2 size-3.5 text-destructive/80 transition-colors group-hover:text-destructive' />
            <span>{t('delete')}</span>
          </button>
        </>
      ) : null}

      <div className='my-1 h-px bg-border/40' />
      {isRoot && onToggleCollapseAll ? (
        <button
          type='button'
          className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground'
          onClick={() => {
            onClose();
            onToggleCollapseAll();
          }}
        >
          <ChevronsUpDown className='mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground' />
          <span>{foldersExpanded ? t('collapseAll') : t('expandAll')}</span>
        </button>
      ) : null}
      <button
        type='button'
        className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground'
        onClick={() => {
          onClose();
          onRefresh();
        }}
      >
        <RefreshCw className='mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground' />
        <span>{t('refresh')}</span>
      </button>
    </div>
  );
}
