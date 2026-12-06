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

'use client';

import {
  memo,
  useState,
  useRef,
  useEffect,
  type MouseEvent,
  type DragEvent,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {
  Code2,
  Database,
  Eye,
  FileCode2,
  FileText,
  SquareTerminal,
} from 'lucide-react';
import {
  AnimatedBracesIcon as Braces,
  AnimatedFilePlus2Icon as FilePlus2,
  AnimatedFolderPlusIcon as FolderPlus,
} from '@/components/icons/animated';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {
  FileTree,
  FileTreeFile,
  FileTreeFolder,
} from '@/components/motion/file-tree';
import {cn} from '@/lib/utils';
import type {SyncTaskTreeNode} from '@/lib/services/sync';
import {findTreeNode} from './sync-studio-utils';

const CREATE_ROW_VALUE = '__creating__';

function TreeNodeName({name}: {name: string}) {
  const labelRef = useRef<HTMLSpanElement>(null);
  const [truncated, setTruncated] = useState(false);

  useEffect(() => {
    const node = labelRef.current;
    if (!node || typeof ResizeObserver === 'undefined') {
      return;
    }
    const update = () => {
      setTruncated(node.scrollWidth > node.clientWidth + 1);
    };
    update();
    const observer = new ResizeObserver(update);
    observer.observe(node);
    return () => observer.disconnect();
  }, [name]);

  return (
    <Tooltip delayDuration={400}>
      <TooltipTrigger asChild>
        <span
          ref={labelRef}
          data-slot='tree-node-name'
          className='block min-w-0 w-full truncate font-mono text-xs'
        >
          {name}
        </span>
      </TooltipTrigger>
      {truncated ? (
        <TooltipContent side='right' className='max-w-xs break-all font-mono text-xs'>
          {name}
        </TooltipContent>
      ) : null}
    </Tooltip>
  );
}

function getFileIcon(name: string) {
  const lower = name.toLowerCase();
  if (lower.endsWith('.conf') || lower.endsWith('.hocon')) {
    return <FileCode2 className='size-4 shrink-0 text-sky-500' />;
  }
  if (lower.endsWith('.json')) {
    return <Braces className='size-4 shrink-0 text-amber-500' />;
  }
  if (lower.endsWith('.sql')) {
    return <Database className='size-4 shrink-0 text-violet-500' />;
  }
  if (lower.endsWith('.yaml') || lower.endsWith('.yml')) {
    return <FileText className='size-4 shrink-0 text-emerald-500' />;
  }
  if (lower.endsWith('.xml')) {
    return <Code2 className='size-4 shrink-0 text-orange-500' />;
  }
  if (lower.endsWith('.sh') || lower.endsWith('.bash')) {
    return <SquareTerminal className='size-4 shrink-0 text-green-500' />;
  }
  if (lower.endsWith('.py')) {
    return <FileCode2 className='size-4 shrink-0 text-yellow-500' />;
  }
  if (lower.endsWith('.properties') || lower.endsWith('.env')) {
    return <FileText className='size-4 shrink-0 text-slate-400' />;
  }
  return <FileCode2 className='size-4 shrink-0 text-sky-500/80' />;
}

export interface TreeViewProps {
  nodes: SyncTaskTreeNode[];
  selectedNodeId: number | null;
  selectedFolderId: number | null;
  expandedFolderIds: number[];
  onSelect: (node: SyncTaskTreeNode) => void;
  onContextMenu: (
    event: MouseEvent,
    kind: 'folder' | 'file',
    node: SyncTaskTreeNode,
  ) => void;
  dirtyNodeIds?: number[];

  onExpandedChange?: (expandedIds: number[]) => void;

  renamingNodeId?: number | null;
  onRenameStart?: (node: SyncTaskTreeNode) => void;
  onRenameCommit?: (node: SyncTaskTreeNode, newName: string) => void | Promise<void>;
  onRenameCancel?: () => void;

  creatingNode?: {parentId: number | null; nodeType: 'file' | 'folder'} | null;
  onCreateCommit?: (name: string) => void | Promise<void>;
  onCreateCancel?: () => void;

  draggingNodeId?: number | null;
  dragOverFolderId?: number | null;
  onDragStart?: (node: SyncTaskTreeNode) => void;
  onDragOver?: (targetFolder: SyncTaskTreeNode) => void;
  onDragLeave?: (targetFolder: SyncTaskTreeNode) => void;
  onDrop?: (targetFolder: SyncTaskTreeNode) => void;
  onDragEnd?: () => void;
}

function TreeViewComponent({
  nodes,
  selectedNodeId,
  selectedFolderId,
  expandedFolderIds,
  onSelect,
  onContextMenu,
  dirtyNodeIds = [],
  onExpandedChange,
  renamingNodeId = null,
  onRenameStart,
  onRenameCommit,
  onRenameCancel,
  creatingNode = null,
  onCreateCommit,
  onCreateCancel,
  draggingNodeId = null,
  dragOverFolderId = null,
  onDragStart,
  onDragOver,
  onDragLeave,
  onDrop,
  onDragEnd,
}: TreeViewProps) {
  const t = useTranslations('workbenchStudio');
  const [renameValue, setRenameValue] = useState('');
  const renameInputRef = useRef<HTMLInputElement>(null);
  const createInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (renamingNodeId === null) {return;}
    const target = findTreeNode(nodes, renamingNodeId);
    if (!target) {return;}
    setRenameValue(target.name);
    setTimeout(() => {
      if (!renameInputRef.current) {return;}
      renameInputRef.current.focus();
      const dotIdx = target.name.lastIndexOf('.');
      if (dotIdx > 0 && target.node_type === 'file') {
        renameInputRef.current.setSelectionRange(0, dotIdx);
      } else {
        renameInputRef.current.select();
      }
    }, 30);
  }, [renamingNodeId, nodes]);

  useEffect(() => {
    if (creatingNode) {
      setTimeout(() => {
        createInputRef.current?.focus();
      }, 30);
    }
  }, [creatingNode]);

  const handleRenameKeyDown = (
    e: KeyboardEvent<HTMLInputElement>,
    node: SyncTaskTreeNode,
  ) => {
    e.stopPropagation();
    if (e.key === 'Enter') {
      e.preventDefault();
      const trimmed = renameValue.trim();
      if (trimmed && trimmed !== node.name) {
        onRenameCommit?.(node, trimmed);
      } else {
        onRenameCancel?.();
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      onRenameCancel?.();
    }
  };

  const handleCreateKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    e.stopPropagation();
    if (e.key === 'Enter') {
      e.preventDefault();
      const value = e.currentTarget.value.trim();
      if (value) {
        onCreateCommit?.(value);
      } else {
        onCreateCancel?.();
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      onCreateCancel?.();
    }
  };

  const handleValueChange = (value: string) => {
    if (value === CREATE_ROW_VALUE) {return;}
    const id = Number(value);
    if (!Number.isFinite(id)) {return;}
    const node = findTreeNode(nodes, id);
    if (node) {onSelect(node);}
  };

  const handleExpandedChange = (ids: string[]) => {
    onExpandedChange?.(
      ids
        .map((id) => Number(id))
        .filter((id) => Number.isFinite(id) && id > 0),
    );
  };

  const selectedValue =
    selectedNodeId != null
      ? String(selectedNodeId)
      : selectedFolderId != null
        ? String(selectedFolderId)
        : null;

  const renderCreateRow = (): ReactNode => {
    if (!creatingNode) {return null;}
    return (
      <FileTreeFile
        value={CREATE_ROW_VALUE}
        name=''
        selectable={false}
        draggable={false}
        className='border border-primary/40 bg-background/95'
        icon={
          creatingNode.nodeType === 'folder' ? (
            <FolderPlus className='size-4 text-amber-500/90' />
          ) : (
            <FilePlus2 className='size-4 text-sky-500/90' />
          )
        }
        label={
          <input
            ref={createInputRef}
            type='text'
            className='h-7 min-w-0 w-full rounded bg-transparent px-1 font-mono text-xs text-foreground outline-none ring-1 ring-primary/50'
            placeholder={
              creatingNode.nodeType === 'folder' ? t('newFolder') : t('newFile')
            }
            onClick={(e) => e.stopPropagation()}
            onKeyDown={handleCreateKeyDown}
            onBlur={(e) => {
              const value = e.currentTarget.value.trim();
              if (value) {onCreateCommit?.(value);}
              else {onCreateCancel?.();}
            }}
          />
        }
      />
    );
  };

  const renderTrailing = (node: SyncTaskTreeNode): ReactNode => {
    const isDirty = dirtyNodeIds.includes(node.id);

    return (
      <>
        {node.node_type === 'file' && isDirty ? (
          <span
            className='size-1.5 shrink-0 rounded-full bg-amber-500'
            title={t('unsavedChanges')}
          />
        ) : null}

        {node.node_type === 'file' && node.can_edit === false ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <Eye className='size-3.5 text-muted-foreground shrink-0' />
            </TooltipTrigger>
            <TooltipContent side='right'>{t('readOnlyViewOnly')}</TooltipContent>
          </Tooltip>
        ) : null}

        {node.node_type === 'file' ? (
          <span
            data-slot='tree-node-badge'
            className={cn(
              'inline-flex shrink-0 items-center whitespace-nowrap rounded border px-1 py-0 font-mono text-[10px] font-normal leading-4',
              node.current_version > 0
                ? 'border-border/60 bg-muted/40 text-muted-foreground'
                : 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400',
            )}
          >
            {node.current_version > 0 ? `v${node.current_version}` : t('draft')}
          </span>
        ) : null}
      </>
    );
  };

  const nodeRowClassName = (node: SyncTaskTreeNode) =>
    cn(
      draggingNodeId === node.id && 'opacity-35',
      node.node_type === 'folder' &&
        dragOverFolderId === node.id &&
        'bg-primary/15 ring-1 ring-primary/40',
    );

  const nodeDragHandlers = (node: SyncTaskTreeNode) => {
    const isRenaming = renamingNodeId === node.id;
    return {
      draggable: !isRenaming,
      onDragStart: (e: DragEvent<HTMLElement>) => {
        if (isRenaming) {
          e.preventDefault();
          return;
        }
        e.dataTransfer.setData('text/plain', String(node.id));
        e.dataTransfer.effectAllowed = 'move';
        onDragStart?.(node);
      },
      onDragOver: (e: DragEvent<HTMLElement>) => {
        if (node.node_type === 'folder') {
          e.preventDefault();
          e.dataTransfer.dropEffect = 'move';
          onDragOver?.(node);
        }
      },
      onDragLeave: () => {
        if (node.node_type === 'folder') {onDragLeave?.(node);}
      },
      onDrop: (e: DragEvent<HTMLElement>) => {
        e.preventDefault();
        if (node.node_type === 'folder') {onDrop?.(node);}
      },
      onDragEnd: () => {
        onDragEnd?.();
      },
    };
  };

  const renderRenameLabel = (node: SyncTaskTreeNode) => (
    <input
      ref={renameInputRef}
      type='text'
      value={renameValue}
      onChange={(e) => setRenameValue(e.target.value)}
      onKeyDown={(e) => handleRenameKeyDown(e, node)}
      onBlur={() => {
        const trimmed = renameValue.trim();
        if (trimmed && trimmed !== node.name) {
          onRenameCommit?.(node, trimmed);
        } else {
          onRenameCancel?.();
        }
      }}
      onClick={(e) => e.stopPropagation()}
      className='h-7 min-w-0 w-full rounded bg-background px-1 font-mono text-xs text-foreground outline-none ring-1 ring-primary'
    />
  );

  const renderNodes = (treeNodes: SyncTaskTreeNode[]): ReactNode =>
    treeNodes.map((node) => {
      const isRenaming = renamingNodeId === node.id;
      const shared = {
        value: String(node.id),
        name: node.name,
        className: nodeRowClassName(node),
        trailing: renderTrailing(node),
        label: isRenaming ? (
          renderRenameLabel(node)
        ) : (
          <TreeNodeName name={node.name} />
        ),
        onContextMenu: (event: MouseEvent<HTMLElement>) =>
          onContextMenu(event, node.node_type, node),
        onDoubleClick: (event: MouseEvent<HTMLElement>) => {
          event.stopPropagation();
          if (node.can_edit !== false) {onRenameStart?.(node);}
        },
        ...nodeDragHandlers(node),
      };

      if (node.node_type === 'folder') {
        return (
          <FileTreeFolder key={node.id} {...shared}>
            {creatingNode?.parentId === node.id ? renderCreateRow() : null}
            {node.children?.length ? renderNodes(node.children) : null}
          </FileTreeFolder>
        );
      }

      return (
        <FileTreeFile
          key={node.id}
          {...shared}
          icon={getFileIcon(node.name)}
        />
      );
    });

  return (
    <FileTree
      value={selectedValue}
      onValueChange={handleValueChange}
      expandedIds={expandedFolderIds.map(String)}
      onExpandedChange={handleExpandedChange}
      ariaLabel={t('resources')}
      labels={{label: t('resources')}}
      indent={14}
      className='min-w-0 w-full select-none'
    >
      {creatingNode?.parentId === null ? renderCreateRow() : null}
      {renderNodes(nodes)}
    </FileTree>
  );
}

function sameNumberSet(left: number[], right: number[]): boolean {
  if (left.length !== right.length) {
    return false;
  }
  const values = new Set(left);
  return right.every((value) => values.has(value));
}

function areTreeViewPropsEqual(prev: TreeViewProps, next: TreeViewProps): boolean {
  return (
    prev.nodes === next.nodes &&
    prev.selectedNodeId === next.selectedNodeId &&
    prev.selectedFolderId === next.selectedFolderId &&
    prev.expandedFolderIds === next.expandedFolderIds &&
    prev.onExpandedChange === next.onExpandedChange &&
    prev.onSelect === next.onSelect &&
    prev.onContextMenu === next.onContextMenu &&
    sameNumberSet(prev.dirtyNodeIds ?? [], next.dirtyNodeIds ?? []) &&
    prev.renamingNodeId === next.renamingNodeId &&
    prev.onRenameStart === next.onRenameStart &&
    prev.onRenameCommit === next.onRenameCommit &&
    prev.onRenameCancel === next.onRenameCancel &&
    prev.creatingNode === next.creatingNode &&
    prev.onCreateCommit === next.onCreateCommit &&
    prev.onCreateCancel === next.onCreateCancel &&
    prev.draggingNodeId === next.draggingNodeId &&
    prev.dragOverFolderId === next.dragOverFolderId &&
    prev.onDragStart === next.onDragStart &&
    prev.onDragOver === next.onDragOver &&
    prev.onDragLeave === next.onDragLeave &&
    prev.onDrop === next.onDrop &&
    prev.onDragEnd === next.onDragEnd
  );
}

export const TreeView = memo(TreeViewComponent, areTreeViewPropsEqual);
