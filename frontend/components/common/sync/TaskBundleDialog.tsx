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

import {environmentLabelKey} from '@/components/common/cluster/ClusterEnvironment';
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type DragEvent,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {
  ChevronRight,
  Eye,
  EyeOff,
  FileCode2,
  FileJson2,
  Folder,
  Loader2,
  Lock,
  Search,
  TriangleAlert,
  Upload,
  X,
} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {TruncatedText} from '@/components/common/layout';
import services from '@/lib/services';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {
  SyncTaskTreeNode,
  TaskBundleImportSecrets,
  TaskBundleRequest,
  TaskBundleSummary,
} from '@/lib/services/sync/types';
import {cn} from '@/lib/utils';
import {isProduction} from './environment';

const MAX_BUNDLE_BYTES = 32 * 1024 * 1024;
const BUNDLE_ENVS = ['dev', 'test', 'prod'] as const;

type Props = {
  mode: 'import' | 'export';
  clusters: Pick<ClusterInfo, 'id' | 'name' | 'environment'>[];
  tree: SyncTaskTreeNode[];
  clusterId?: string;
  initialId?: number;
  initialIds?: number[];
  onClose: () => void;
  onImported: () => void;
  refreshing?: boolean;
  onViewTask?: (id: number) => void;
  onManageTasks?: () => void;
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
        if (
          leaves.length > 0 &&
          leaves.every((id) => selectedLeafIds.has(id))
        ) {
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

function formatFileSize(bytes: number): string {
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  if (bytes < 1024 * 1024) {
    return `${(bytes / 1024).toFixed(1)} KB`;
  }
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

function bundleHasVariableValues(bundle?: Record<string, unknown>): boolean {
  if (!bundle || !Array.isArray(bundle.variables)) {
    return false;
  }
  return bundle.variables.some((item) => {
    if (!item || typeof item !== 'object') {
      return false;
    }
    const candidate = item as {type?: unknown; values?: unknown};
    if (
      candidate.type !== 'string' ||
      !candidate.values ||
      typeof candidate.values !== 'object'
    ) {
      return false;
    }
    return Object.entries(candidate.values as Record<string, unknown>).some(
      ([env, val]) =>
        (env === 'dev' || env === 'test' || env === 'prod') &&
        typeof val === 'string' &&
        val.length > 0 &&
        !val.includes('******'),
    );
  });
}

function localSecretFieldKey(taskPath: string, key: string): string {
  return `${taskPath}\0${key}`;
}

export function TaskBundleDialog({
  mode,
  tree,
  clusters,
  initialId,
  initialIds,
  onClose,
  onImported,
  refreshing,
  onViewTask,
  onManageTasks,
}: Props) {
  const t = useTranslations('workbenchStudio');
  const importing = mode === 'import';
  const folderOptions = useMemo(() => collectFolders(tree), [tree]);
  const allLeafIds = useMemo(() => collectAllLeafIds(tree), [tree]);

  const [selectedLeafIds, setSelectedLeafIds] = useState<Set<number>>(() => {
    if (initialIds && initialIds.length > 0) {
      const next = new Set<number>();
      for (const id of initialIds) {
        const node = findNodeById(tree, id);
        if (!node) {
          next.add(id);
        } else {
          for (const leaf of collectLeafIds(node)) {
            next.add(leaf);
          }
        }
      }
      return next;
    }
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
  const [includeVariableValues, setIncludeVariableValues] = useState(false);
  const [exportRedactedTasks, setExportRedactedTasks] = useState<string[]>();

  const fileInputRef = useRef<HTMLInputElement>(null);
  const readSeqRef = useRef(0);
  const [selectedFileName, setSelectedFileName] = useState('');
  const [selectedFileSize, setSelectedFileSize] = useState(0);
  const [dragActive, setDragActive] = useState(false);
  const [bundle, setBundle] = useState<Record<string, unknown>>();
  const [target, setTarget] = useState('0');
  const [folder, setFolder] = useState(() =>
    importing && folderOptions.some((item) => item.id === initialId)
      ? String(initialId)
      : '0',
  );
  const [conflict, setConflict] =
    useState<TaskBundleRequest['conflict']>('skip');
  const [importVariableValues, setImportVariableValues] = useState(false);
  const [detailOpen, setDetailOpen] = useState(false);
  const [redactOpen, setRedactOpen] = useState(false);
  const [secretValues, setSecretValues] = useState<Record<string, string>>({});
  const [localSecretValues, setLocalSecretValues] = useState<
    Record<string, string>
  >({});
  const [revealedKeys, setRevealedKeys] = useState<Set<string>>(
    () => new Set(),
  );
  const [plan, setPlan] = useState<{
    request: TaskBundleRequest;
    summary: TaskBundleSummary;
  }>();
  const [preflightFailed, setPreflightFailed] = useState(false);
  const [result, setResult] = useState<TaskBundleSummary>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const selectedCluster = useMemo(
    () =>
      target === '0'
        ? undefined
        : clusters.find((c) => String(c.id) === target),
    [clusters, target],
  );
  const selectedFolder = useMemo(
    () =>
      folder === '0'
        ? undefined
        : folderOptions.find((f) => String(f.id) === folder),
    [folderOptions, folder],
  );
  const hasBundledVariableValues = useMemo(
    () => bundleHasVariableValues(bundle),
    [bundle],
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

  const request = useMemo<TaskBundleRequest | undefined>(() => {
    if (!bundle) {
      return undefined;
    }
    const base: TaskBundleRequest = {
      bundle,
      cluster_id: Number(target || '0'),
      parent_id: Number(folder),
      conflict,
    };
    if (importVariableValues && hasBundledVariableValues) {
      base.import_variable_values = true;
    }
    return base;
  }, [
    bundle,
    target,
    folder,
    conflict,
    importVariableValues,
    hasBundledVariableValues,
  ]);

  const summary =
    result ?? (plan?.request === request ? plan?.summary : undefined);

  const noWrites = Boolean(
    summary &&
    summary.created === 0 &&
    summary.overwritten === 0 &&
    !(result ? summary.created_variables : summary.planned_variables)?.length,
  );
  const isTargetProd = Boolean(
    summary?.target_environment === 'prod' || isProduction(selectedCluster),
  );
  const sharedSecretsLocked = Boolean(
    target !== '0' && isTargetProd && !summary?.can_fill_prod_secrets,
  );
  const showProdOverwriteWarning = Boolean(
    importing &&
    !result &&
    summary &&
    (summary.prod_overwrite_warning ||
      (isProduction(selectedCluster) && summary.overwritten > 0)),
  );

  const missingSharedSecrets = useMemo(
    () => (target !== '0' ? (summary?.missing_secrets ?? []) : []),
    [summary, target],
  );
  const missingLocalSecretItems = useMemo(
    () => summary?.missing_local_secret_items ?? [],
    [summary],
  );
  const showSecretFillSection = Boolean(
    importing &&
    !result &&
    summary &&
    (missingSharedSecrets.length > 0 || missingLocalSecretItems.length > 0),
  );

  const summaryLineParts = useMemo(() => {
    if (!summary) {
      return [];
    }
    const parts: string[] = [];
    if (result) {
      if (result.created > 0) {
        parts.push(t('bundleDoneCreate', {count: result.created}));
      }
      if (result.overwritten > 0) {
        parts.push(t('bundleDoneOverwrite', {count: result.overwritten}));
      }
      if (result.skipped > 0) {
        parts.push(t('bundleDoneSkip', {count: result.skipped}));
      }
      if (result.created_variables?.length) {
        parts.push(
          t('bundleDoneVars', {count: result.created_variables.length}),
        );
      }
    } else {
      if (summary.created > 0) {
        parts.push(t('bundleSummaryCreate', {count: summary.created}));
      }
      if (summary.overwritten > 0) {
        parts.push(t('bundleSummaryOverwrite', {count: summary.overwritten}));
      }
      if (summary.skipped > 0) {
        parts.push(t('bundleSummarySkip', {count: summary.skipped}));
      }
      if (summary.planned_variables?.length) {
        parts.push(
          t('bundleSummaryPlanVars', {count: summary.planned_variables.length}),
        );
      }
    }
    if ((!result && noWrites) || parts.length === 0) {
      parts.push(t('bundleSummaryNothing'));
    }
    return parts;
  }, [summary, result, noWrites, t]);

  const hasSummaryAttention = Boolean(
    summary &&
    (noWrites ||
      showProdOverwriteWarning ||
      (summary.redacted_content_tasks?.length ?? 0) > 0 ||
      summary.missing.length > 0 ||
      (summary.ambiguous?.length ?? 0) > 0 ||
      (summary.local_conflicts?.length ?? 0) > 0 ||
      (summary.unset_environment?.length ?? 0) > 0),
  );

  const detailMeta = useMemo(() => {
    if (!summary) {
      return {tasks: 0, vars: 0, skipped: 0, hasContent: false};
    }
    const totalPlannedTasks =
      summary.created + summary.overwritten + summary.skipped;
    const taskCount =
      totalPlannedTasks > 0
        ? totalPlannedTasks
        : Math.max(summary.new_tasks.length, summary.conflicts.length);
    const varKeys = new Set<string>();
    for (const item of summary.shared_variable_readiness ?? []) {
      varKeys.add(item.key);
    }
    for (const item of summary.planned_variables ?? []) {
      varKeys.add(item.key);
    }
    for (const item of summary.created_variables ?? []) {
      varKeys.add(item.key);
    }
    for (const item of summary.skipped_variables ?? []) {
      varKeys.add(item.key);
    }
    for (const k of summary.missing) {
      varKeys.add(k);
    }
    for (const k of summary.missing_secrets) {
      varKeys.add(k);
    }
    const skippedCount =
      summary.skipped + (summary.skipped_variables?.length ?? 0);
    const hasContent =
      summary.directories.length > 0 ||
      summary.new_tasks.length > 0 ||
      summary.conflicts.length > 0 ||
      skippedCount > 0 ||
      (summary.shared_variable_readiness?.length ?? 0) > 0;
    return {
      tasks: taskCount,
      vars: varKeys.size,
      skipped: skippedCount,
      hasContent,
    };
  }, [summary]);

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

  const toggleReveal = (id: string) => {
    setRevealedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  };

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

  const handleTargetChange = (nextTarget: string) => {
    setTarget(nextTarget);
    setSecretValues({});
  };

  const readFile = async (file?: File) => {
    const seq = ++readSeqRef.current;
    setBundle(undefined);
    setPlan(undefined);
    setPreflightFailed(false);
    setImportVariableValues(false);
    setConflict('skip');
    setDetailOpen(false);
    setRedactOpen(false);
    setSecretValues({});
    setLocalSecretValues({});
    setRevealedKeys(new Set());
    setError('');
    setSelectedFileName(file?.name ?? '');
    setSelectedFileSize(file?.size ?? 0);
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
      const parsed = data as Record<string, unknown>;
      setImportVariableValues(bundleHasVariableValues(parsed));
      setBundle(parsed);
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

  const handleDrop = (e: DragEvent<HTMLButtonElement>) => {
    e.preventDefault();
    setDragActive(false);
    if (busy) {
      return;
    }
    const file = e.dataTransfer.files?.[0];
    if (file) {
      void readFile(file);
    }
  };

  const buildSecretsPayload = (): TaskBundleImportSecrets | undefined => {
    const sharedOut: Record<string, string> = {};
    if (target !== '0' && !sharedSecretsLocked) {
      for (const key of missingSharedSecrets) {
        const val = secretValues[key];
        if (val) {
          sharedOut[key] = val;
        }
      }
    }
    const localOut: Record<string, Record<string, string>> = {};
    for (const item of missingLocalSecretItems) {
      const val =
        localSecretValues[localSecretFieldKey(item.task_path, item.key)];
      if (val) {
        if (!localOut[item.task_path]) {
          localOut[item.task_path] = {};
        }
        localOut[item.task_path][item.key] = val;
      }
    }
    const hasShared = Object.keys(sharedOut).length > 0;
    const hasLocal = Object.keys(localOut).length > 0;
    if (!hasShared && !hasLocal) {
      return undefined;
    }
    const out: TaskBundleImportSecrets = {};
    if (hasShared) {
      out.secret_values = sharedOut;
    }
    if (hasLocal) {
      out.local_secret_values = localOut;
    }
    return out;
  };

  const submit = async () => {
    setBusy(true);
    setError('');
    try {
      if (importing) {
        if (!request || !summary?.preflight || noWrites) {
          return;
        }
        const secretsPayload = buildSecretsPayload();
        const done = secretsPayload
          ? await services.sync.importBundle(
              request,
              summary.preflight,
              secretsPayload,
            )
          : await services.sync.importBundle(request, summary.preflight);
        setSecretValues({});
        setLocalSecretValues({});
        setRevealedKeys(new Set());
        setDetailOpen(false);
        setResult(done);
        onImported();
      } else {
        const exportIds = allTreeSelected
          ? []
          : resolveExportIds(tree, selectedLeafIds);
        const data = includeVariableValues
          ? await services.sync.exportBundle(exportIds, {
              includeVariableValues: true,
            })
          : await services.sync.exportBundle(exportIds);
        const url = URL.createObjectURL(
          new Blob([JSON.stringify(data)], {type: 'application/json'}),
        );
        const a = document.createElement('a');
        a.href = url;
        a.download = 'stx-tasks.json';
        a.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
        const redacted = Array.isArray(data?.redacted_content_tasks)
          ? data.redacted_content_tasks
          : [];
        if (redacted.length > 0) {
          setExportRedactedTasks(redacted);
        } else {
          onClose();
        }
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

  const firstTaskId = result?.first_task_id;
  const dialogTitle = result
    ? t(noWrites ? 'bundleNoneImported' : 'bundleDone')
    : exportRedactedTasks
      ? t('bundleExportDone')
      : t(importing ? 'bundleImport' : 'bundleExport');

  const dialogDescription = exportRedactedTasks
    ? t('bundleExportDownloadedWithRedactions')
    : undefined;

  const originalClusters = summary?.overwrite_cluster_ids ?? [];
  const clusterName = (id: number) =>
    id === 0
      ? t('unassignedCluster')
      : (clusters.find((cluster) => cluster.id === id)?.name ?? `#${id}`);
  const changedClusters = originalClusters.filter(
    (id) => id !== Number(target),
  );
  const bindingChange =
    selectedCluster && changedClusters.length
      ? `${changedClusters.map(clusterName).join(', ')} → ${selectedCluster.name}`
      : '';
  const destination = selectedCluster
    ? `${selectedCluster.name} · ${t(environmentLabelKey(selectedCluster.environment))}`
    : [...new Set([...(result?.created ? [0] : []), ...originalClusters])]
        .map(clusterName)
        .join(', ') || t('bundleKeepCluster');
  const folderShortLabel = selectedFolder
    ? `${selectedFolder.label}/`
    : t('bundleRoot');
  const importCtaLabel = noWrites
    ? t('bundleSummaryNothing')
    : summary?.created && summary?.overwritten
      ? t('bundleConfirmMixedCount', {
          total: summary.created + summary.overwritten,
          overwrite: summary.overwritten,
        })
      : summary?.overwritten
        ? t('bundleConfirmOverwriteCount', {count: summary.overwritten})
        : summary?.created
          ? t('bundleConfirmCount', {count: summary.created})
          : t('bundleConfirm');

  const exportCtaLabel =
    selectedCount > 0
      ? t('bundleExportCount', {count: selectedCount})
      : t('bundleExport');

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
        title={dialogTitle}
        description={dialogDescription}
      >
        {!importing ? (
          exportRedactedTasks ? (
            <>
              <div
                data-testid='bundle-export-redacted-summary'
                className='min-h-0 max-h-[60dvh] flex-1 space-y-3 overflow-y-auto overflow-x-hidden px-5 py-4 text-sm'
              >
                <div
                  role='alert'
                  className='space-y-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300'
                >
                  <div className='flex items-start gap-2'>
                    <TriangleAlert className='mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400' />
                    <div className='min-w-0 flex-1 space-y-1'>
                      <p className='font-medium'>
                        {t('bundleRedactedContentTitle')}
                      </p>
                      <p className='text-amber-700/90 dark:text-amber-300/90'>
                        {t('bundleExportRedactedHint')}
                      </p>
                    </div>
                  </div>
                  <ul className='space-y-1 pl-6 text-[11.5px]'>
                    {exportRedactedTasks.map((taskPath) => (
                      <li key={taskPath} className='min-w-0'>
                        <TruncatedText
                          text={taskPath}
                          mono
                          mode='path'
                          className='w-full'
                        />
                      </li>
                    ))}
                  </ul>
                </div>
              </div>
              <div className='flex shrink-0 justify-end gap-2 border-t-[0.5px] border-border/80 bg-muted/20 px-5 py-3'>
                <Button variant='primary' onClick={onClose}>
                  {t('bundleClose')}
                </Button>
              </div>
            </>
          ) : (
            <>
              <div className='shrink-0 space-y-2.5 border-b-[0.5px] border-border/80 px-5 py-3'>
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
                className='min-h-0 max-h-[46dvh] flex-1 overflow-y-auto overflow-x-hidden px-3 py-2'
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
                  <p
                    role='alert'
                    className='mt-2 px-2 text-xs text-destructive'
                  >
                    {error}
                  </p>
                ) : null}
              </div>
              <div className='flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-t-[0.5px] border-border/80 bg-muted/15 px-5 py-2.5'>
                <Checkbox
                  checked={includeVariableValues}
                  disabled={busy}
                  onCheckedChange={(v) => setIncludeVariableValues(v === true)}
                  label={t('bundleIncludeVariableValuesSlim')}
                  containerClassName='w-auto'
                />
                <span className='text-xs text-muted-foreground'>
                  {t('bundleSecretsNeverExported')}
                </span>
              </div>
              <div className='flex shrink-0 flex-wrap items-center justify-between gap-2 border-t-[0.5px] border-border/80 bg-muted/20 px-5 py-3'>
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
                    {exportCtaLabel}
                  </Button>
                </div>
              </div>
            </>
          )
        ) : (
          <>
            <div
              data-testid='bundle-import-scroll'
              className='min-h-0 max-h-[66dvh] flex-1 overflow-y-auto overflow-x-hidden px-5 py-4'
            >
              <div className='space-y-3 text-sm'>
                {!result ? (
                  <>
                    <input
                      ref={fileInputRef}
                      aria-label={t('bundleFile')}
                      className='sr-only'
                      type='file'
                      accept='.json,application/json'
                      disabled={busy}
                      onChange={(e) => {
                        const file = e.currentTarget.files?.[0];
                        e.currentTarget.value = '';
                        void readFile(file);
                      }}
                    />
                    {!bundle || preflightFailed ? (
                      <button
                        type='button'
                        data-testid='bundle-file-dropzone'
                        disabled={busy}
                        onClick={() => fileInputRef.current?.click()}
                        onDragOver={(e) => {
                          e.preventDefault();
                          if (!busy) {
                            setDragActive(true);
                          }
                        }}
                        onDragLeave={() => setDragActive(false)}
                        onDrop={handleDrop}
                        className={cn(
                          'flex w-full flex-col items-center justify-center gap-1.5 rounded-lg border border-dashed border-border/80 bg-muted/15 px-4 py-7 text-center transition-colors hover:border-foreground/30 hover:bg-muted/30 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60',
                          dragActive && 'border-primary bg-primary/5',
                        )}
                      >
                        <Upload
                          className='size-5 text-muted-foreground'
                          aria-hidden='true'
                        />
                        <span className='text-xs font-medium text-foreground'>
                          {t('bundleFileDropTitle')}
                        </span>
                        <span className='text-[11.5px] text-muted-foreground tabular-nums'>
                          {t('bundleFileDropHint')}
                        </span>
                      </button>
                    ) : (
                      <div
                        data-testid='bundle-file-chip'
                        className='flex items-center justify-between gap-2.5 rounded-lg border border-border/80 bg-background px-3 py-2'
                      >
                        <div className='flex min-w-0 flex-1 items-center gap-2'>
                          <span className='flex size-7 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground'>
                            <FileJson2
                              className='size-3.5'
                              aria-hidden='true'
                            />
                          </span>
                          <TruncatedText
                            text={selectedFileName || 'stx-tasks.json'}
                            mono
                            className='min-w-0 text-xs font-medium text-foreground'
                          />
                          {selectedFileSize > 0 ? (
                            <span className='shrink-0 text-[11px] text-muted-foreground tabular-nums'>
                              {formatFileSize(selectedFileSize)}
                            </span>
                          ) : null}
                        </div>
                        <button
                          type='button'
                          disabled={busy}
                          onClick={() => fileInputRef.current?.click()}
                          className='shrink-0 rounded px-2 py-1 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50'
                        >
                          {t('bundleFileChange')}
                        </button>
                      </div>
                    )}
                    {bundle && !preflightFailed ? (
                      <>
                        <div className='grid grid-cols-2 gap-2.5'>
                          <Select
                            label={t('bundleCluster')}
                            value={target}
                            onValueChange={handleTargetChange}
                            disabled={busy}
                            options={[
                              {
                                value: '0',
                                label: t('bundleClusterUnbound'),
                              },
                              ...clusters.map((c) => ({
                                value: String(c.id),
                                label:
                                  c.name +
                                  ` · ${t(environmentLabelKey(c.environment))}`,
                              })),
                            ]}
                          />
                          <Select
                            label={t('bundleFolder')}
                            value={folder}
                            onValueChange={(value) => {
                              setFolder(value);
                              setConflict('skip');
                              setLocalSecretValues({});
                            }}
                            disabled={busy}
                            options={[
                              {value: '0', label: t('bundleRoot')},
                              ...folderOptions.map((i) => ({
                                value: String(i.id),
                                label: i.label,
                              })),
                            ]}
                          />
                        </div>
                        {hasBundledVariableValues ? (
                          <Checkbox
                            checked={importVariableValues}
                            disabled={busy}
                            onCheckedChange={(v) =>
                              setImportVariableValues(v === true)
                            }
                            label={t('bundleImportVariableValuesCompact')}
                            containerClassName='w-auto'
                          />
                        ) : null}
                      </>
                    ) : null}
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

                {summary ? (
                  <div
                    aria-live='polite'
                    className='space-y-3 font-sans tabular-nums [overflow-wrap:anywhere]'
                  >
                    <div
                      data-testid='bundle-summary-line'
                      className='flex items-center gap-2 py-0.5 text-sm text-foreground'
                    >
                      <span
                        className={cn(
                          'size-2 shrink-0 rounded-full',
                          hasSummaryAttention
                            ? 'bg-amber-500'
                            : 'bg-emerald-500',
                        )}
                        aria-hidden='true'
                      />
                      <span className='flex min-w-0 flex-1 flex-wrap items-baseline gap-x-1 font-medium'>
                        <span>{summaryLineParts.join(' · ')}</span>
                        {result && result.created + result.overwritten > 0 ? (
                          <TruncatedText
                            className='text-xs font-normal text-muted-foreground'
                            text={`· ${destination} · ${folderShortLabel}`}
                          />
                        ) : null}
                      </span>
                    </div>

                    {!result && summary.conflicts.length > 0 ? (
                      <div
                        data-testid='bundle-conflict-bar'
                        className='flex flex-wrap items-center justify-between gap-2 rounded-lg bg-muted/45 px-3 py-2 text-xs'
                      >
                        <span className='font-medium text-foreground'>
                          {t('bundleConflictFound', {
                            count: summary.conflicts.length,
                          })}
                        </span>
                        <fieldset
                          disabled={busy}
                          className='min-w-0 border-0 p-0'
                        >
                          <SegmentedControl
                            label={t('bundleConflict')}
                            value={conflict}
                            onValueChange={(v) => {
                              setLocalSecretValues({});
                              setConflict(v as TaskBundleRequest['conflict']);
                            }}
                            options={(
                              ['skip', 'rename', 'overwrite'] as const
                            ).map((value) => ({
                              value,
                              label: t(`bundle_${value}`),
                            }))}
                          />
                        </fieldset>
                      </div>
                    ) : null}

                    {!result && summary.overwritten > 0 ? (
                      <div
                        role='alert'
                        data-testid={
                          showProdOverwriteWarning
                            ? 'bundle-prod-overwrite-warning'
                            : 'bundle-overwrite-warning'
                        }
                        className='flex items-start gap-1.5 text-xs text-destructive'
                      >
                        <TriangleAlert className='size-4 shrink-0' />
                        <span>
                          {[
                            showProdOverwriteWarning &&
                              t('bundleProductionRisk'),
                            bindingChange,
                            t('bundleOverwriteRisk', {
                              count: summary.overwritten,
                            }),
                          ]
                            .filter(Boolean)
                            .join(' · ')}
                        </span>
                      </div>
                    ) : null}

                    {summary.redacted_content_tasks?.length ? (
                      <div
                        role='alert'
                        data-testid='bundle-redacted-content-warning'
                        className='space-y-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300'
                      >
                        <div className='flex items-center justify-between gap-2'>
                          <div className='flex min-w-0 items-center gap-1.5 font-medium'>
                            <TriangleAlert className='size-3.5 shrink-0 text-amber-600 dark:text-amber-400' />
                            <span className='min-w-0'>
                              {t('bundleRedactedCompactTitle', {
                                count: summary.redacted_content_tasks.length,
                              })}
                            </span>
                          </div>
                          <button
                            type='button'
                            data-testid='bundle-redacted-toggle'
                            onClick={() => setRedactOpen((prev) => !prev)}
                            className='shrink-0 rounded px-1.5 py-0.5 text-xs font-medium text-amber-700 transition-colors hover:bg-amber-500/15 dark:text-amber-300'
                          >
                            {t(redactOpen ? 'bundleCollapse' : 'bundleView')}
                          </button>
                        </div>
                        {redactOpen ? (
                          <div className='space-y-1.5 pl-5'>
                            <ul className='space-y-0.5 text-[11.5px]'>
                              {summary.redacted_content_tasks.map(
                                (taskPath) => (
                                  <li key={taskPath} className='min-w-0'>
                                    <TruncatedText
                                      text={taskPath}
                                      mono
                                      mode='path'
                                      className='w-full'
                                    />
                                  </li>
                                ),
                              )}
                            </ul>
                            <p className='text-[11.5px] text-amber-700/90 dark:text-amber-300/90'>
                              {t('bundleRedactedContentHint')}
                            </p>
                          </div>
                        ) : null}
                      </div>
                    ) : null}

                    {result && summary.filled_shared_secrets?.length ? (
                      <p
                        data-testid='bundle-filled-shared-secrets'
                        className='text-xs text-emerald-700 dark:text-emerald-300'
                      >
                        {t('bundleFilledSharedSecrets', {
                          names: summary.filled_shared_secrets.join(', '),
                        })}
                      </p>
                    ) : null}
                    {result && summary.filled_local_secrets?.length ? (
                      <p
                        data-testid='bundle-filled-local-secrets'
                        className='text-xs text-emerald-700 dark:text-emerald-300'
                      >
                        {t('bundleFilledLocalSecrets', {
                          count: summary.filled_local_secrets.length,
                        })}
                      </p>
                    ) : null}

                    {(
                      [
                        'local_conflicts',
                        'ambiguous',
                        'unset_environment',
                      ] as const
                    ).map((key) =>
                      summary[key]?.map((name) => (
                        <p
                          className='text-xs text-amber-600 dark:text-amber-400'
                          key={key + name}
                        >
                          {t(`bundle_${key}`, {name})}
                        </p>
                      )),
                    )}
                    {summary.normalized_execution_modes?.length ? (
                      <p className='text-xs text-amber-600 dark:text-amber-400'>
                        {t('bundle_normalized_execution_modes', {
                          count: summary.normalized_execution_modes.length,
                        })}
                      </p>
                    ) : null}
                    {summary.dropped_k8s_overrides?.length ? (
                      <p className='text-xs text-amber-600 dark:text-amber-400'>
                        {t('bundle_dropped_k8s_overrides', {
                          count: summary.dropped_k8s_overrides.length,
                        })}
                      </p>
                    ) : null}
                    {summary.imported_schedule_tasks?.length ? (
                      <p
                        data-testid='bundle-imported-schedules'
                        className='text-xs text-sky-700 dark:text-sky-300'
                      >
                        {t('bundleImportedSchedulesHint', {
                          count: summary.imported_schedule_tasks.length,
                        })}
                      </p>
                    ) : null}
                    {summary.preserved_schedule_tasks?.length ? (
                      <p
                        data-testid='bundle-preserved-schedules'
                        className='text-xs text-muted-foreground'
                      >
                        {t('bundlePreservedSchedulesHint', {
                          count: summary.preserved_schedule_tasks.length,
                        })}
                      </p>
                    ) : null}
                    {summary.missing.length > 0 ? (
                      <p className='text-xs text-amber-600 dark:text-amber-400'>
                        {t('bundle_missing', {
                          names: summary.missing.join(', '),
                        })}
                      </p>
                    ) : null}
                    {result && summary.missing_secrets.length > 0 ? (
                      <p className='text-xs text-amber-600 dark:text-amber-400'>
                        {t('bundle_missing_secrets', {
                          names: summary.missing_secrets.join(', '),
                        })}
                      </p>
                    ) : null}
                    {summary.missing_local_secrets?.length &&
                    (result || missingLocalSecretItems.length === 0) ? (
                      <p className='text-xs text-amber-600 dark:text-amber-400'>
                        {t('bundle_missing_local_secrets', {
                          names: summary.missing_local_secrets.join(', '),
                        })}
                      </p>
                    ) : null}

                    {showSecretFillSection ? (
                      <div
                        data-testid='bundle-secret-fill-section'
                        className='space-y-2.5 border-t-[0.5px] border-border/80 pt-3'
                      >
                        <div className='flex items-center justify-between gap-2 text-xs'>
                          <span className='font-medium text-foreground'>
                            {t('bundleFillSecretsTitle')}
                          </span>
                          <span className='text-[11px] text-muted-foreground'>
                            {t('bundleFillSecretsShortHint')}
                          </span>
                        </div>
                        {missingSharedSecrets.length > 0 ? (
                          sharedSecretsLocked ? (
                            <div
                              data-testid='bundle-prod-secret-locked'
                              className='flex items-center gap-1.5 text-xs text-muted-foreground'
                            >
                              <Lock className='size-3.5 shrink-0' />
                              <span>
                                {t('bundleProdSecretAdminOnlyCompact', {
                                  count: missingSharedSecrets.length,
                                })}
                              </span>
                            </div>
                          ) : (
                            <div className='space-y-2'>
                              {missingSharedSecrets.map((key) => {
                                const fieldId = `shared:${key}`;
                                const revealed = revealedKeys.has(fieldId);
                                const envLabel = summary.target_environment
                                  ? t(
                                      environmentLabelKey(
                                        summary.target_environment,
                                      ),
                                    )
                                  : '';
                                return (
                                  <div key={key} className='space-y-1'>
                                    <label
                                      htmlFor={`bundle-secret-${key}`}
                                      className='flex min-w-0 items-center justify-between gap-2 text-xs'
                                    >
                                      <TruncatedText
                                        text={key}
                                        mono
                                        className='min-w-0 text-[11.5px] text-foreground'
                                      />
                                      <span className='shrink-0 text-[11px] text-muted-foreground'>
                                        {t('bundleSharedSecretTag', {
                                          env: envLabel,
                                        })}
                                      </span>
                                    </label>
                                    <div className='relative flex items-center'>
                                      <input
                                        id={`bundle-secret-${key}`}
                                        type={revealed ? 'text' : 'password'}
                                        autoComplete='new-password'
                                        disabled={busy}
                                        value={secretValues[key] ?? ''}
                                        placeholder={t(
                                          'bundleSecretOptionalPlaceholder',
                                        )}
                                        onChange={(e) => {
                                          const val = e.target.value;
                                          setSecretValues((prev) => ({
                                            ...prev,
                                            [key]: val,
                                          }));
                                        }}
                                        className='h-8 w-full rounded-[var(--radius-control)] border border-border/80 bg-background pl-2.5 pr-8 font-mono text-xs text-foreground placeholder:font-sans placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:bg-muted/60 disabled:opacity-65'
                                      />
                                      <button
                                        type='button'
                                        disabled={busy}
                                        aria-label={t(
                                          revealed
                                            ? 'bundleHideSecret'
                                            : 'bundleShowSecret',
                                        )}
                                        onClick={() => toggleReveal(fieldId)}
                                        className='absolute right-1.5 flex size-6 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:pointer-events-none disabled:opacity-50'
                                      >
                                        {revealed ? (
                                          <EyeOff className='size-3.5' />
                                        ) : (
                                          <Eye className='size-3.5' />
                                        )}
                                      </button>
                                    </div>
                                  </div>
                                );
                              })}
                            </div>
                          )
                        ) : null}
                        {missingLocalSecretItems.length > 0 ? (
                          <div className='space-y-2'>
                            {missingLocalSecretItems.map((item) => {
                              const fKey = localSecretFieldKey(
                                item.task_path,
                                item.key,
                              );
                              const fieldId = `local:${fKey}`;
                              const revealed = revealedKeys.has(fieldId);
                              const inputId = `bundle-local-secret-${item.task_path}-${item.key}`;
                              return (
                                <div key={fKey} className='space-y-1'>
                                  <label
                                    htmlFor={inputId}
                                    className='flex min-w-0 items-center justify-between gap-2 text-xs'
                                  >
                                    <TruncatedText
                                      text={item.key}
                                      mono
                                      className='min-w-0 text-[11.5px] text-foreground'
                                    />
                                    <TruncatedText
                                      text={item.task_path}
                                      mono
                                      mode='path'
                                      className='max-w-[55%] shrink-0 text-[11px] text-muted-foreground'
                                    />
                                  </label>
                                  <div className='relative flex items-center'>
                                    <input
                                      id={inputId}
                                      type={revealed ? 'text' : 'password'}
                                      autoComplete='new-password'
                                      disabled={busy}
                                      value={localSecretValues[fKey] ?? ''}
                                      placeholder={t(
                                        'bundleSecretOptionalPlaceholder',
                                      )}
                                      onChange={(e) => {
                                        const val = e.target.value;
                                        setLocalSecretValues((prev) => ({
                                          ...prev,
                                          [fKey]: val,
                                        }));
                                      }}
                                      className='h-8 w-full rounded-[var(--radius-control)] border border-border/80 bg-background pl-2.5 pr-8 font-mono text-xs text-foreground placeholder:font-sans placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:bg-muted/60 disabled:opacity-65'
                                    />
                                    <button
                                      type='button'
                                      disabled={busy}
                                      aria-label={t(
                                        revealed
                                          ? 'bundleHideSecret'
                                          : 'bundleShowSecret',
                                      )}
                                      onClick={() => toggleReveal(fieldId)}
                                      className='absolute right-1.5 flex size-6 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:pointer-events-none disabled:opacity-50'
                                    >
                                      {revealed ? (
                                        <EyeOff className='size-3.5' />
                                      ) : (
                                        <Eye className='size-3.5' />
                                      )}
                                    </button>
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                ) : null}

                {summary && detailMeta.hasContent ? (
                  <div className='border-t-[0.5px] border-border/80 pt-2.5 font-sans tabular-nums [overflow-wrap:anywhere]'>
                    <button
                      type='button'
                      data-testid='bundle-details-toggle'
                      aria-expanded={detailOpen}
                      onClick={() => setDetailOpen((prev) => !prev)}
                      className='flex w-full items-center justify-between gap-2 py-0.5 text-left text-xs text-muted-foreground transition-colors hover:text-foreground'
                    >
                      <span className='min-w-0 truncate tabular-nums'>
                        {detailMeta.skipped > 0
                          ? t('bundleDetailsSummaryWithSkipped', {
                              tasks: detailMeta.tasks,
                              vars: detailMeta.vars,
                              skipped: detailMeta.skipped,
                            })
                          : t('bundleDetailsSummary', {
                              tasks: detailMeta.tasks,
                              vars: detailMeta.vars,
                            })}
                      </span>
                      <span className='shrink-0 font-medium'>
                        {t(detailOpen ? 'bundleCollapse' : 'bundleExpand')}
                      </span>
                    </button>
                    {detailOpen ? (
                      <div
                        data-testid='bundle-details-panel'
                        className='mt-2.5 space-y-3 rounded-lg bg-muted/25 p-3 text-xs'
                      >
                        {(
                          ['directories', 'new_tasks', 'conflicts'] as const
                        ).map(
                          (key) =>
                            summary[key].length > 0 && (
                              <div key={key} className='space-y-1'>
                                <p className='text-[11px] font-medium text-muted-foreground'>
                                  {t(`bundle_${key}`)} ({summary[key].length})
                                </p>
                                <div className='space-y-0.5 text-[11.5px]'>
                                  {summary[key].map((p) => (
                                    <div key={p} className='min-w-0'>
                                      <TruncatedText
                                        text={p}
                                        mono
                                        mode='path'
                                        className='w-full text-foreground/90'
                                      />
                                    </div>
                                  ))}
                                </div>
                              </div>
                            ),
                        )}

                        {summary.skipped_variables?.length ? (
                          <div
                            data-testid='bundle-skipped-variables'
                            className='space-y-1 border-t-[0.5px] border-border/70 pt-2.5'
                          >
                            <p className='text-[11px] font-medium text-muted-foreground'>
                              {t('bundleSkippedVariables', {
                                count: summary.skipped_variables.length,
                              })}
                            </p>
                            <div className='space-y-1'>
                              {summary.skipped_variables.map((item) => (
                                <div
                                  key={`${item.key}:${item.env}:${item.reason ?? ''}`}
                                  className='flex flex-wrap items-center justify-between gap-2 text-[11.5px]'
                                >
                                  <span className='font-mono text-foreground'>
                                    {item.key}
                                    <span className='ml-1.5 font-sans text-muted-foreground'>
                                      {t(environmentLabelKey(item.env))}
                                    </span>
                                  </span>
                                  <span className='text-muted-foreground'>
                                    {item.reason
                                      ? t(`bundleVarSkip_${item.reason}`)
                                      : ''}
                                  </span>
                                </div>
                              ))}
                            </div>
                          </div>
                        ) : null}

                        {summary.shared_variable_readiness?.length ? (
                          <div
                            data-testid='bundle-shared-readiness'
                            className='space-y-1.5 border-t-[0.5px] border-border/70 pt-2.5'
                          >
                            <div className='divide-y-[0.5px] divide-border/60'>
                              {summary.shared_variable_readiness.map((item) => (
                                <div
                                  key={item.key}
                                  className='flex flex-wrap items-center justify-between gap-2 py-1.5'
                                >
                                  <div className='flex min-w-0 items-center gap-1.5'>
                                    <TruncatedText
                                      text={item.key}
                                      mono
                                      className='text-[11.5px] text-foreground'
                                    />
                                    <span className='shrink-0 text-[10.5px] text-muted-foreground'>
                                      {t(
                                        item.type === 'secret'
                                          ? 'bundleReadinessType_secret'
                                          : 'bundleReadinessType_string',
                                      )}
                                    </span>
                                  </div>
                                  <div className='flex shrink-0 items-center gap-2.5 text-[11px] text-muted-foreground'>
                                    {BUNDLE_ENVS.map((env) => {
                                      const isAvailable =
                                        item.available_envs.includes(env);
                                      const isMissing =
                                        item.missing_envs.includes(env);
                                      const isBundled =
                                        item.bundled_envs.includes(env);
                                      const dotClass = isAvailable
                                        ? 'bg-emerald-500'
                                        : !isMissing && isBundled
                                          ? 'bg-blue-500'
                                          : 'border-[1.5px] border-amber-500 bg-transparent';
                                      return (
                                        <span
                                          key={env}
                                          className='inline-flex items-center gap-1 whitespace-nowrap'
                                        >
                                          <span
                                            className={cn(
                                              'size-1.5 rounded-full',
                                              dotClass,
                                            )}
                                            aria-hidden='true'
                                          />
                                          <span>
                                            {t(environmentLabelKey(env))}
                                          </span>
                                        </span>
                                      );
                                    })}
                                  </div>
                                </div>
                              ))}
                            </div>
                            <p className='text-[10.5px] text-muted-foreground'>
                              {t('bundleReadinessLegend')}
                            </p>
                          </div>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                ) : null}

                {error ? (
                  <p role='alert' className='text-xs text-destructive'>
                    {error}
                  </p>
                ) : null}
              </div>
            </div>
            <div className='flex shrink-0 flex-wrap items-center justify-between gap-2 border-t-[0.5px] border-border/80 bg-muted/20 px-5 py-3'>
              {!result ? (
                <span className='text-xs text-muted-foreground'>
                  {t(noWrites ? 'bundleNoWritesHint' : 'bundleFooterDraftHint')}
                </span>
              ) : (
                <span />
              )}
              <div className='flex items-center gap-2'>
                <Button variant='secondary' disabled={busy} onClick={onClose}>
                  {result ? t('bundleClose') : t('cancel')}
                </Button>
                {!result ? (
                  <Button
                    variant={summary?.overwritten ? 'danger' : 'primary'}
                    disabled={busy || noWrites || !summary?.preflight}
                    loading={busy}
                    onClick={() => void submit()}
                  >
                    {importCtaLabel}
                  </Button>
                ) : (
                  <>
                    {!noWrites && onManageTasks ? (
                      <Button
                        variant='secondary'
                        disabled={refreshing}
                        data-testid='bundle-go-manage'
                        onClick={onManageTasks}
                      >
                        {t('bundleManageTasks')}
                      </Button>
                    ) : null}
                    {firstTaskId && onViewTask ? (
                      <Button
                        variant='primary'
                        disabled={refreshing}
                        onClick={() => onViewTask(firstTaskId)}
                      >
                        {t('bundleViewTasks')}
                      </Button>
                    ) : null}
                  </>
                )}
              </div>
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
