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

import React, {
  useEffect,
  useRef,
  useLayoutEffect,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from 'react';
import {createPortal} from 'react-dom';
import {useTranslations} from 'next-intl';
import {Download, FolderInput, Upload} from 'lucide-react';
import {
  AnimatedChevronsUpDownIcon as ChevronsUpDown,
  AnimatedCopyIcon as Copy,
  AnimatedFilePlus2Icon as FilePlus2,
  AnimatedFolderPlusIcon as FolderPlus,
  AnimatedPencilIcon as Pencil,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import {SyncTaskTreeNode, TreeContextMenuState} from './sync-studio-utils';

export interface StudioTreeContextMenuProps {
  menuState: TreeContextMenuState;
  onClose: () => void;
  onCreateFile: (folderNode: SyncTaskTreeNode | null) => void;
  onCreateFolder: (folderNode: SyncTaskTreeNode | null) => void;
  onRename: (node: SyncTaskTreeNode) => void;
  onMove: (node: SyncTaskTreeNode) => void;
  onCopyFile: (node: SyncTaskTreeNode) => void;
  onDelete: (node: SyncTaskTreeNode) => void;
  onImport?: (folderId: number) => void;
  onExport?: (id?: number) => void;
  onRefresh: () => void;
  onToggleCollapseAll?: () => void;
  foldersExpanded?: boolean;
}

const MENU_ITEM_CLASS =
  'group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-popover-foreground transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:bg-accent focus-visible:text-accent-foreground focus-visible:outline-none';

const MENU_ICON_CLASS =
  'mr-2 size-3.5 text-muted-foreground transition-colors group-hover:text-foreground group-focus-visible:text-foreground';

export function StudioTreeContextMenu({
  menuState,
  onClose,
  onCreateFile,
  onCreateFolder,
  onRename,
  onMove,
  onCopyFile,
  onDelete,
  onImport,
  onExport,
  onRefresh,
  onToggleCollapseAll,
  foldersExpanded = false,
}: StudioTreeContextMenuProps) {
  const t = useTranslations('workbenchStudio');
  const menuRef = useRef<HTMLDivElement>(null);
  const previousFocusRef = useRef<HTMLElement | null>(null);
  const [adjustedPos, setAdjustedPos] = useState<{
    x: number;
    y: number;
    origin: string;
  }>({
    x: menuState.x,
    y: menuState.y,
    origin: 'top left',
  });

  useLayoutEffect(() => {
    if (!menuState.open || !menuRef.current) {
      return;
    }
    const rect = menuRef.current.getBoundingClientRect();
    const padding = 16;
    let nextX = menuState.x;
    let nextY = menuState.y;
    let flipX = false;
    let flipY = false;

    if (nextX + rect.width > window.innerWidth - padding) {
      nextX = Math.max(padding, window.innerWidth - rect.width - padding);
      flipX = true;
    } else if (nextX < padding) {
      nextX = padding;
    }

    if (nextY + rect.height > window.innerHeight - padding) {
      nextY = Math.max(padding, window.innerHeight - rect.height - padding);
      flipY = true;
    } else if (nextY < padding) {
      nextY = padding;
    }

    setAdjustedPos({
      x: nextX,
      y: nextY,
      origin: `${flipY ? 'bottom' : 'top'} ${flipX ? 'right' : 'left'}`,
    });
  }, [menuState.open, menuState.x, menuState.y]);

  useEffect(() => {
    if (!menuState.open) {
      return;
    }
    previousFocusRef.current =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    menuRef.current?.focus();

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        onClose();
        previousFocusRef.current?.focus();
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
  }, [menuState.open, onClose]);

  const handleMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!menuRef.current) {
      return;
    }
    const items = Array.from(
      menuRef.current.querySelectorAll<HTMLButtonElement>(
        '[role="menuitem"]:not([disabled])',
      ),
    );
    if (items.length === 0) {
      return;
    }
    const currentIndex = items.findIndex(
      (item) => item === document.activeElement,
    );
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      const next = currentIndex < 0 ? 0 : (currentIndex + 1) % items.length;
      items[next]?.focus();
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      const prev =
        currentIndex < 0
          ? items.length - 1
          : (currentIndex - 1 + items.length) % items.length;
      items[prev]?.focus();
    } else if (event.key === 'Home') {
      event.preventDefault();
      items[0]?.focus();
    } else if (event.key === 'End') {
      event.preventDefault();
      items[items.length - 1]?.focus();
    }
  };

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

  const hasEditActions = Boolean(
    (!isRoot && canEdit && menuState.node) || (isFile && menuState.node),
  );
  const hasCreateSection = isRoot || isFolder;

  const menu = (
    <div
      ref={menuRef}
      role='menu'
      tabIndex={-1}
      className='fixed z-[60] min-w-[176px] select-none rounded-lg border border-border/80 bg-popover/95 p-1 text-xs text-popover-foreground shadow-xl backdrop-blur-md animate-in fade-in-0 zoom-in-95 focus:outline-none'
      style={{
        left: adjustedPos.x,
        top: adjustedPos.y,
        transformOrigin: adjustedPos.origin,
      }}
      onKeyDown={handleMenuKeyDown}
      onContextMenu={(e) => e.preventDefault()}
    >
      {hasCreateSection ? (
        <>
          <button
            type='button'
            role='menuitem'
            className={MENU_ITEM_CLASS}
            onClick={() => {
              onClose();
              onCreateFolder(menuState.node || null);
            }}
          >
            <FolderPlus className={MENU_ICON_CLASS} />
            <span>{t('newFolder')}</span>
          </button>
          {isFolder ? (
            <button
              type='button'
              role='menuitem'
              className={MENU_ITEM_CLASS}
              onClick={() => {
                onClose();
                if (menuState.node) {
                  onCreateFile(menuState.node);
                }
              }}
            >
              <FilePlus2 className={MENU_ICON_CLASS} />
              <span>{t('newFile')}</span>
            </button>
          ) : null}
          {hasEditActions ? (
            <div role='separator' className='my-1 h-px bg-border/40' />
          ) : null}
        </>
      ) : null}

      {!isRoot && canEdit && menuState.node ? (
        <>
          <button
            type='button'
            role='menuitem'
            className={MENU_ITEM_CLASS}
            onClick={() => {
              onClose();
              if (menuState.node) {
                onRename(menuState.node);
              }
            }}
          >
            <Pencil className={MENU_ICON_CLASS} />
            <span>{t('rename')}</span>
            <span className='ml-auto font-mono text-[10px] text-muted-foreground/60'>
              F2
            </span>
          </button>
          <button
            type='button'
            role='menuitem'
            className={MENU_ITEM_CLASS}
            onClick={() => {
              onClose();
              if (menuState.node) {
                onMove(menuState.node);
              }
            }}
          >
            <FolderInput className={MENU_ICON_CLASS} />
            <span>{t('moveTo')}</span>
          </button>
        </>
      ) : null}

      {isFile && menuState.node ? (
        <button
          type='button'
          role='menuitem'
          className={MENU_ITEM_CLASS}
          onClick={() => {
            onClose();
            if (menuState.node) {
              onCopyFile(menuState.node);
            }
          }}
        >
          <Copy className={MENU_ICON_CLASS} />
          <span>{t('copyFile')}</span>
        </button>
      ) : null}

      {isFolder && canEdit && menuState.node && onImport ? (
        <button
          type='button'
          role='menuitem'
          className={MENU_ITEM_CLASS}
          onClick={() => {
            if (menuState.node) {
              onClose();
              onImport(menuState.node.id);
            }
          }}
        >
          <Upload className={MENU_ICON_CLASS} />
          <span>{t('bundleImport')}</span>
        </button>
      ) : null}

      {onExport ? (
        <>
          {hasCreateSection || hasEditActions ? (
            <div role='separator' className='my-1 h-px bg-border/40' />
          ) : null}
          <button
            type='button'
            role='menuitem'
            className={MENU_ITEM_CLASS}
            onClick={() => {
              onClose();
              onExport(menuState.node?.id);
            }}
          >
            <Download className={MENU_ICON_CLASS} />
            <span>{isFolder ? t('exportFolderJson') : t('bundleExport')}</span>
          </button>
        </>
      ) : null}

      {!isRoot && canDelete && menuState.node ? (
        <>
          <div role='separator' className='my-1 h-px bg-border/40' />
          <button
            type='button'
            role='menuitem'
            className='group flex w-full items-center rounded-sm px-2.5 py-1.5 text-xs text-destructive transition-colors hover:bg-destructive/10 focus-visible:bg-destructive/10 focus-visible:outline-none'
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

      <div role='separator' className='my-1 h-px bg-border/40' />
      {isRoot && onToggleCollapseAll ? (
        <button
          type='button'
          role='menuitem'
          className={MENU_ITEM_CLASS}
          onClick={() => {
            onClose();
            onToggleCollapseAll();
          }}
        >
          <ChevronsUpDown className={MENU_ICON_CLASS} />
          <span>{foldersExpanded ? t('collapseAll') : t('expandAll')}</span>
        </button>
      ) : null}
      <button
        type='button'
        role='menuitem'
        className={MENU_ITEM_CLASS}
        onClick={() => {
          onClose();
          onRefresh();
        }}
      >
        <RefreshCw className={MENU_ICON_CLASS} />
        <span>{t('refresh')}</span>
      </button>
    </div>
  );

  if (typeof document === 'undefined') {
    return menu;
  }
  return createPortal(menu, document.body);
}
