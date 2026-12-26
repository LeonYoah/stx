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
  EnvironmentBadge,
  environmentLabelKey,
} from '@/components/common/cluster/ClusterEnvironment';
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {
  ChevronRight,
  FileCode2,
  Folder,
  Loader2,
  Search,
  TriangleAlert,
  X,
} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import services from '@/lib/services';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {
  SyncTaskTreeNode,
  TaskBundleRequest,
  TaskBundleSummary,
} from '@/lib/services/sync/types';
import {cn} from '@/lib/utils';
import {isProduction} from './environment';

const MAX_BUNDLE_BYTES = 8 * 1024 * 1024;

type Props = {
  mode: 'import' | 'export';
  clusters: Pick<ClusterInfo, 'id' | 'name' | 'environment'>[];
  tree: SyncTaskTreeNode[];
  clusterId: string;
  initialId?: number;
  onClose: () => void;
  onImported: () => void;
};

function collectFolders(
  nodes: SyncTaskTreeNode[],
  prefix = '',
): {id: number; label: string}[] {
  return nodes.flatMap((node) => {
    const label = prefix + node.name;
    if (node.node_type !== 'folder') {
      return [];
    }
    return [
      {id: node.id, label},
      ...collectFolders(node.children ?? [], `${label}/`),
    ];
  });
}

function collectAllFolderIds(nodes: SyncTaskTreeNode[]): number[] {
  const result: number[] = [];
  const walk = (list: SyncTaskTreeNode[]) => {
    for (const node of list) {
      if (node.node_type === 'folder') {
        result.push(node.id);
        if (node.children?.length) {
          walk(node.children);
        }
      }
    }
  };
  walk(nodes);
  return result;
}

function collectLeafIds(node: SyncTaskTreeNode): number[] {
  if (node.node_type !== 'folder') {
    return [node.id];
  }
  const children = node.children ?? [];
  if (children.length === 0) {
    return [node.id];
  }
  return children.flatMap(collectLeafIds);
}

function collectAllLeafIds(nodes: SyncTaskTreeNode[]): number[] {
  return nodes.flatMap(collectLeafIds);
}

function findNodeById(
  nodes: SyncTaskTreeNode[],
  id: number,
): SyncTaskTreeNode | null {
  for (const node of nodes) {
    if (node.id === id) {
      return node;
    }
    if (node.children?.length) {
      const hit = findNodeById(node.children, id);
      if (hit) {
        return hit;
      }
    }
  }
  return null;
}

function filterTreeNodes(
  nodes: SyncTaskTreeNode[],
  query: string,
  prefix = '',
): SyncTaskTreeNode[] {
  const trimmed = query.trim().toLowerCase();
  if (!trimmed) {
    return nodes;
  }
  const filtered: SyncTaskTreeNode[] = [];
  for (const node of nodes) {
    const fullPath = prefix ? `${prefix}/${node.name}` : node.name;
    const directMatch =
      node.name.toLowerCase().includes(trimmed) ||
      fullPath.toLowerCase().includes(trimmed);
    if (node.node_type === 'folder') {
      if (directMatch) {
        filtered.push(node);
        continue;
      }
      const matchedChildren = filterTreeNodes(
        node.children ?? [],
        trimmed,
        fullPath,
      );
      if (matchedChildren.length > 0) {
        filtered.push({...node, children: matchedChildren});
      }
    } else if (directMatch) {
      filtered.push(node);
    }
  }
  return filtered;
}

function resolveExportIds(
  nodes: SyncTaskTreeNode[],
  selectedLeafIds: Set<number>,
): number[] {
  const ids: number[] = [];
  const walk = (list: SyncTaskTreeNode[]) => {
    for (const node of list) {
      if (node.node_type === 'folder') {
        const leaves = collectLeafIds(node);
        if (leaves.length > 0 && leaves.every((id) => selectedLeafIds.has(id))) {
          ids.push(node.id);
        } else if (node.children?.length) {
          walk(node.children);
        }
      } else if (selectedLeafIds.has(node.id)) {
        ids.push(node.id);
      }
    }
  };
  walk(nodes);
  return ids;
}

function extractErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof Error && err.message.trim()) {
    return err.message.trim();
  }
  return fallback;
}

export function TaskBundleDialog({
  mode,
  tree,
  clusters,
  initialId,
  clusterId,
  onClose,
  onImported,
}: Props) {
  const t = useTranslations('workbenchStudio');
  const importing = mode === 'import';
  const folderOptions = useMemo(() => collectFolders(tree), [tree]);
  const allLeafIds = useMemo(() => collectAllLeafIds(tree), [tree]);

  const [selectedLeafIds, setSelectedLeafIds] = useState<Set<number>>(() => {
    if (!initialId) {
      return new Set<number>();
    }
    const targetNode = findNodeById(tree, initialId);
    if (!targetNode) {
      return new Set<number>([initialId]);
    }
    return new Set<number>(collectLeafIds(targetNode));
  });
  const [expandedFolderIds, setExpandedFolderIds] = useState<Set<number>>(
    () => new Set<number>(collectAllFolderIds(tree)),
  );
  const [searchQuery, setSearchQuery] = useState('');

  const fileInputRef = useRef<HTMLInputElement>(null);
  const readSeqRef = useRef(0);
  const [selectedFileName, setSelectedFileName] = useState('');
  const [bundle, setBundle] = useState<Record<string, unknown>>();
  const [target, setTarget] = useState(
    clusters.find((c) => String(c.id) === clusterId)
      ? clusterId
      : String(clusters[0]?.id ?? ''),
  );
  const [folder, setFolder] = useState('0');
  const [conflict, setConflict] =
    useState<TaskBundleRequest['conflict']>('skip');
  const [plan, setPlan] = useState<{
    request: TaskBundleRequest;
    summary: TaskBundleSummary;
  }>();
  const [preflightFailed, setPreflightFailed] = useState(false);
  const [result, setResult] = useState<TaskBundleSummary>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const selectedCluster = useMemo(
    () => clusters.find((c) => String(c.id) === target),
    [clusters, target],
  );

  const filteredTree = useMemo(
    () => filterTreeNodes(tree, searchQuery),
    [tree, searchQuery],
  );
  const visibleLeafIds = useMemo(
    () => collectAllLeafIds(filteredTree),
    [filteredTree],
  );
  const isSearching = searchQuery.trim().length > 0;

  const visibleSelectedCount = useMemo(
    () => visibleLeafIds.filter((id) => selectedLeafIds.has(id)).length,
    [visibleLeafIds, selectedLeafIds],
  );
  const selectAllState: boolean | 'indeterminate' =
    visibleLeafIds.length === 0 || visibleSelectedCount === 0
      ? false
      : visibleSelectedCount === visibleLeafIds.length
        ? true
        : 'indeterminate';

  const selectedCount = selectedLeafIds.size;
  const allTreeSelected =
    allLeafIds.length > 0 && allLeafIds.every((id) => selectedLeafIds.has(id));

  const request = useMemo<TaskBundleRequest | undefined>(
    () =>
      bundle && target
        ? {
            bundle,
            cluster_id: Number(target),
            parent_id: Number(folder),
            conflict,
          }
        : undefined,
    [bundle, target, folder, conflict],
  );
  const summary =
    result ?? (plan?.request === request ? plan?.summary : undefined);

  const showProdOverwriteWarning = Boolean(
    importing &&
      !result &&
      summary &&
      (summary.prod_overwrite_warning ||
        (isProduction(selectedCluster) && summary.overwritten > 0)),
  );

  useEffect(() => {
    if (!request) {
      return;
    }
    let current = true;
    setError('');
    setPreflightFailed(false);
    void services.sync
      .preflightBundle(request)
      .then((data) => {
        if (current) {
          setPreflightFailed(false);
          setPlan({request, summary: data});
        }
      })
      .catch((err: unknown) => {
        if (current) {
          setPlan(undefined);
          setPreflightFailed(true);
          setError(extractErrorMessage(err, t('bundleInvalid')));
        }
      });
    return () => {
      current = false;
    };
  }, [request, t]);

  const toggleNodeSelection = (
    node: SyncTaskTreeNode,
    nextChecked: boolean,
  ) => {
    const leaves = collectLeafIds(node);
    setSelectedLeafIds((prev) => {
      const next = new Set(prev);
      for (const leafId of leaves) {
        if (nextChecked) {
          next.add(leafId);
        } else {
          next.delete(leafId);
        }
      }
      return next;
    });
  };

  const toggleSelectAll = (nextChecked: boolean) => {
    setSelectedLeafIds((prev) => {
      const next = new Set(prev);
      for (const leafId of visibleLeafIds) {
        if (nextChecked) {
          next.add(leafId);
        } else {
          next.delete(leafId);
        }
      }
      return next;
    });
  };

  const toggleFolderExpand = (folderId: number) => {
    setExpandedFolderIds((prev) => {
      const next = new Set(prev);
      if (next.has(folderId)) {
        next.delete(folderId);
      } else {
        next.add(folderId);
      }
      return next;
    });
  };

  const readFile = async (file?: File) => {
    const seq = ++readSeqRef.current;
    setBundle(undefined);
    setPlan(undefined);
    setPreflightFailed(false);
    setError('');
    setSelectedFileName(file?.name ?? '');
    if (!file) {
      return;
    }
    setBusy(true);
    try {
      if (file.size > MAX_BUNDLE_BYTES) {
        setError(t('bundleFileTooLarge'));
        return;
      }
      const raw = await file.text();
      if (seq !== readSeqRef.current) {
        return;
      }
      let data: unknown;
      try {
        data = JSON.parse(raw);
      } catch {
        setError(t('bundleInvalidJson'));
        return;
      }
      if (!data || Array.isArray(data) || typeof data !== 'object') {
        setError(t('bundleInvalidJson'));
        return;
      }
      setBundle(data as Record<string, unknown>);
    } catch (err: unknown) {
      if (seq === readSeqRef.current) {
        setError(extractErrorMessage(err, t('bundleInvalidJson')));
      }
    } finally {
      if (fileInputRef.current) {
        fileInputRef.current.value = '';
      }
      if (seq === readSeqRef.current) {
        setBusy(false);
      }
    }
  };

  const submit = async () => {
    setBusy(true);
    setError('');
    try {
      if (importing) {
        if (!request || !summary?.preflight) {
          return;
        }
        const done = await services.sync.importBundle(
          request,
          summary.preflight,
        );
        setResult(done);
        onImported();
      } else {
        const exportIds = allTreeSelected
          ? []
          : resolveExportIds(tree, selectedLeafIds);
        const data = await services.sync.exportBundle(exportIds);
        const url = URL.createObjectURL(
          new Blob([JSON.stringify(data)], {type: 'application/json'}),
        );
        const a = document.createElement('a');
        a.href = url;
        a.download = 'stx-tasks.json';
        a.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
        onClose();
      }
    } catch (err: unknown) {
      setError(
        extractErrorMessage(
          err,
          t(importing ? 'bundleFailed' : 'bundleExportFailed'),
        ),
      );
      setPlan(undefined);
    } finally {
      setBusy(false);
    }
  };

  const renderExportTree = (
    nodes: SyncTaskTreeNode[],
    depth = 0,
    prefix = '',
  ): ReactNode =>
    nodes.map((node) => {
      const isFolder = node.node_type === 'folder';
      const children = node.children ?? [];
      const hasChildren = isFolder && children.length > 0;
      const isExpanded = isSearching || expandedFolderIds.has(node.id);
      const fullPath = prefix ? `${prefix}/${node.name}` : node.name;
      const leaves = collectLeafIds(node);
      const selectedLeaves = leaves.filter((id) => selectedLeafIds.has(id));
      const checkState: boolean | 'indeterminate' =
        selectedLeaves.length === 0
          ? false
          : selectedLeaves.length === leaves.length
            ? true
            : 'indeterminate';

      return (
        <div key={node.id} className='min-w-0'>
          <div
            className='flex min-w-0 items-center gap-1.5 rounded-md py-1 pr-2 text-sm transition-colors hover:bg-muted/50'
            style={{paddingLeft: `${depth * 18 + 8}px`}}
          >
            {hasChildren ? (
              <button
                type='button'
                aria-expanded={isExpanded}
                aria-label={node.name}
                className='flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground'
                onClick={() => toggleFolderExpand(node.id)}
              >
                <ChevronRight
                  className={cn(
                    'size-3.5 transition-transform duration-150',
                    isExpanded && 'rotate-90',
                  )}
                />
              </button>
            ) : (
              <span className='size-5 shrink-0' aria-hidden='true' />
            )}
            <Checkbox
              checked={checkState}
              aria-label={node.name}
              containerClassName='w-auto shrink-0'
              onCheckedChange={(checked) =>
                toggleNodeSelection(node, checked === true)
              }
            />
            <button
              type='button'
              className='flex min-w-0 flex-1 items-center gap-1.5 text-left text-foreground'
              title={fullPath}
              onClick={() => toggleNodeSelection(node, checkState !== true)}
            >
              {isFolder ? (
                <Folder className='size-3.5 shrink-0 text-muted-foreground' />
              ) : (
                <FileCode2 className='size-3.5 shrink-0 text-muted-foreground' />
              )}
              <span className='min-w-0 flex-1 truncate'>{node.name}</span>
            </button>
          </div>
          {hasChildren && isExpanded ? (
            <div className='min-w-0'>
              {renderExportTree(children, depth + 1, fullPath)}
            </div>
          ) : null}
        </div>
      );
    });

  return (
    <Dialog
      open
      onOpenChange={(v) => {
        if (!v && !busy) {
          onClose();
        }
      }}
    >
      <DialogContent
        className='arc-compact max-h-[85dvh]! w-[min(calc(100vw-2rem),560px)]!'
        bodyClassName='flex min-h-0 flex-1 flex-col p-0! overflow-hidden'
        title={t(
          result ? 'bundleDone' : importing ? 'bundleImport' : 'bundleExport',
        )}
        description={t(importing ? 'bundleHint' : 'bundleExportHint')}
      >
        {!importing ? (
          <>
            <div className='shrink-0 space-y-2.5 border-b border-border/60 px-5 py-3'>
              <div className='relative flex items-center'>
                <Search
                  className='pointer-events-none absolute left-2.5 size-3.5 text-muted-foreground'
                  aria-hidden='true'
                />
                <input
                  type='search'
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                  placeholder={t('bundleSearchPlaceholder')}
                  aria-label={t('bundleSearchPlaceholder')}
                  className='h-8 w-full rounded-[var(--radius-control)] border border-border/80 bg-background pl-8 pr-8 text-xs text-foreground placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
                />
                {searchQuery ? (
                  <button
                    type='button'
                    aria-label={t('clearSearch')}
                    className='absolute right-2 flex size-5 items-center justify-center rounded text-muted-foreground transition-colors hover:text-foreground'
                    onClick={() => setSearchQuery('')}
                  >
                    <X className='size-3.5' />
                  </button>
                ) : null}
              </div>
              <div className='flex items-center justify-between gap-2'>
                <Checkbox
                  checked={selectAllState}
                  disabled={visibleLeafIds.length === 0}
                  onCheckedChange={(v) => toggleSelectAll(v === true)}
                  label={t('bundleSelectAll')}
                  containerClassName='w-auto'
                />
              </div>
            </div>
            <div
              data-testid='bundle-export-scroll'
              className='min-h-0 max-h-[50dvh] flex-1 overflow-y-auto overflow-x-hidden px-3 py-2'
            >
              {filteredTree.length === 0 ? (
                <div className='flex min-h-[120px] items-center justify-center px-3 py-6 text-xs text-muted-foreground'>
                  {t('bundleNoMatchingItems')}
                </div>
              ) : (
                <div className='min-w-0 space-y-0.5'>
                  {renderExportTree(filteredTree)}
                </div>
              )}
              {error ? (
                <p role='alert' className='mt-2 px-2 text-xs text-destructive'>
                  {error}
                </p>
              ) : null}
            </div>
            <div className='flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border/60 bg-muted/20 px-5 py-3'>
              <div className='flex items-center gap-2 text-xs text-muted-foreground tabular-nums'>
                <span data-testid='bundle-selected-count'>
                  {t('bundleSelectedCount', {count: selectedCount})}
                </span>
                {selectedCount > 0 ? (
                  <button
                    type='button'
                    className='rounded px-1.5 py-0.5 text-xs text-primary transition-colors hover:bg-muted'
                    onClick={() => setSelectedLeafIds(new Set())}
                  >
                    {t('bundleClearSelection')}
                  </button>
                ) : null}
              </div>
              <div className='flex items-center gap-2'>
                <Button variant='secondary' disabled={busy} onClick={onClose}>
                  {t('cancel')}
                </Button>
                <Button
                  variant='primary'
                  disabled={busy || selectedCount === 0}
                  loading={busy}
                  onClick={() => void submit()}
                >
                  {t('bundleExport')}
                </Button>
              </div>
            </div>
          </>
        ) : (
          <>
            <div
              data-testid='bundle-import-scroll'
              className='min-h-0 max-h-[60dvh] flex-1 overflow-y-auto overflow-x-hidden px-5 py-4'
            >
              <div className='space-y-4 text-sm'>
                {!result ? (
                  <>
                    <label className='block space-y-2'>
                      <span className='block text-xs font-medium text-foreground'>
                        {t('bundleFile')}
                      </span>
                      <input
                        ref={fileInputRef}
                        className='block w-full truncate rounded-[var(--radius-control)] border border-border/80 bg-background p-2 text-xs file:mr-2 file:font-medium'
                        type='file'
                        accept='.json,application/json'
                        disabled={busy}
                        onChange={(e) => {
                          const file = e.currentTarget.files?.[0];
                          e.currentTarget.value = '';
                          void readFile(file);
                        }}
                      />
                    </label>
                    {selectedFileName && bundle && !preflightFailed ? (
                      <p className='truncate text-xs text-muted-foreground'>
                        {selectedFileName}
                      </p>
                    ) : null}
                    {bundle && !preflightFailed ? (
                      <>
                        <div className='flex items-end gap-2'>
                          <div className='min-w-0 flex-1'>
                            <Select
                              label={t('bundleCluster')}
                              value={target}
                              onValueChange={setTarget}
                              disabled={busy}
                              placeholder={t('selectClusterFirst')}
                              options={clusters.map((c) => ({
                                value: String(c.id),
                                label:
                                  c.name +
                                  ` · ${t(environmentLabelKey(c.environment))}`,
                              }))}
                            />
                          </div>
                          {target ? (
                            <div className='shrink-0 pb-1.5'>
                              <EnvironmentBadge
                                environment={selectedCluster?.environment}
                              />
                            </div>
                          ) : null}
                        </div>
                        <Select
                          label={t('bundleFolder')}
                          value={folder}
                          onValueChange={setFolder}
                          disabled={busy}
                          options={[
                            {value: '0', label: t('bundleRoot')},
                            ...folderOptions.map((i) => ({
                              value: String(i.id),
                              label: i.label,
                            })),
                          ]}
                        />
                        <fieldset
                          disabled={busy}
                          className='min-w-0 border-0 p-0'
                        >
                          <SegmentedControl
                            label={t('bundleConflict')}
                            value={conflict}
                            onValueChange={(v) =>
                              setConflict(v as TaskBundleRequest['conflict'])
                            }
                            options={(
                              ['skip', 'rename', 'overwrite'] as const
                            ).map((value) => ({
                              value,
                              label: t(`bundle_${value}`),
                            }))}
                          />
                        </fieldset>
                        {request && !summary && !error ? (
                          <div
                            role='status'
                            className='flex min-h-[24px] items-center gap-2 text-xs text-muted-foreground'
                          >
                            <Loader2 className='size-3.5 animate-spin' />
                            <span>{t('loading')}</span>
                          </div>
                        ) : null}
                      </>
                    ) : null}
                  </>
                ) : null}
                {summary ? (
                  <div
                    aria-live='polite'
                    className='space-y-2 border-t border-border/60 pt-3 font-sans tabular-nums [overflow-wrap:anywhere]'
                  >
                    {showProdOverwriteWarning ? (
                      <div
                        role='alert'
                        data-testid='bundle-prod-overwrite-warning'
                        className='flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300'
                      >
                        <TriangleAlert className='mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400' />
                        <span>
                          {t('bundleProdOverwriteWarning', {
                            cluster: selectedCluster?.name || target,
                            count: summary.overwritten,
                          })}
                        </span>
                      </div>
                    ) : null}
                    <p>
                      {t('bundleCounts', {
                        folders: summary.directory_count,
                        created: summary.created,
                        overwritten: summary.overwritten,
                        skipped: summary.skipped,
                      })}
                    </p>
                    {!result
                      ? (['directories', 'new_tasks', 'conflicts'] as const).map(
                          (key) =>
                            summary[key].length > 0 && (
                              <details key={key}>
                                <summary className='cursor-pointer'>
                                  {t(`bundle_${key}`)} ({summary[key].length})
                                </summary>
                                {summary[key].map((p) => (
                                  <div key={p}>{p}</div>
                                ))}
                              </details>
                            ),
                        )
                      : null}
                    {(
                      [
                        'local_conflicts',
                        'ambiguous',
                        'unset_environment',
                      ] as const
                    ).map((key) =>
                      summary[key]?.map((name) => (
                        <p
                          className='text-amber-600 dark:text-amber-400'
                          key={key + name}
                        >
                          {t(`bundle_${key}`, {name})}
                        </p>
                      )),
                    )}
                    {summary.normalized_execution_modes?.length ? (
                      <p className='text-amber-600 dark:text-amber-400'>
                        {t('bundle_normalized_execution_modes', {
                          count: summary.normalized_execution_modes.length,
                        })}
                      </p>
                    ) : null}
                    {summary.dropped_k8s_overrides?.length ? (
                      <p className='text-amber-600 dark:text-amber-400'>
                        {t('bundle_dropped_k8s_overrides', {
                          count: summary.dropped_k8s_overrides.length,
                        })}
                      </p>
                    ) : null}
                    {summary.missing_local_secrets?.length ? (
                      <p className='text-amber-600 dark:text-amber-400'>
                        {t('bundle_missing_local_secrets', {
                          names: summary.missing_local_secrets.join(', '),
                        })}
                      </p>
                    ) : null}
                    {(['missing', 'missing_secrets'] as const).map(
                      (key) =>
                        summary[key].length > 0 && (
                          <p key={key} className='text-destructive'>
                            {t(`bundle_${key}`, {
                              names: summary[key].join(', '),
                            })}
                          </p>
                        ),
                    )}
                  </div>
                ) : null}
                {error ? (
                  <p role='alert' className='text-xs text-destructive'>
                    {error}
                  </p>
                ) : null}
              </div>
            </div>
            <div className='flex shrink-0 flex-wrap justify-end gap-2 border-t border-border/60 bg-muted/20 px-5 py-3'>
              <Button variant='secondary' disabled={busy} onClick={onClose}>
                {result ? t('bundleClose') : t('cancel')}
              </Button>
              {!result ? (
                <Button
                  variant={showProdOverwriteWarning ? 'danger' : 'primary'}
                  disabled={busy || !summary?.preflight}
                  loading={busy}
                  onClick={() => void submit()}
                >
                  {t(
                    summary?.overwritten
                      ? 'bundleConfirmOverwrite'
                      : 'bundleConfirm',
                  )}
                </Button>
              ) : null}
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
