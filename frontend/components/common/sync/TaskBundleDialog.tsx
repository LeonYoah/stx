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
import {useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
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

type Props = {
  mode: 'import' | 'export';
  clusters: Pick<ClusterInfo, 'id' | 'name' | 'environment'>[];
  tree: SyncTaskTreeNode[];
  clusterId: string;
  initialId?: number;
  onClose: () => void;
  onImported: () => void;
};
function paths(
  nodes: SyncTaskTreeNode[],
  prefix = '',
): {id: number; label: string; folder: boolean}[] {
  return nodes.flatMap((node) => {
    const label = prefix + node.name;
    return [
      {id: node.id, label, folder: node.node_type === 'folder'},
      ...paths(node.children ?? [], label + '/'),
    ];
  });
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
  const items = useMemo(() => paths(tree), [tree]);
  const [ids, setIds] = useState<number[]>(initialId ? [initialId] : []);
  const [all, setAll] = useState(false);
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
  const [result, setResult] = useState<TaskBundleSummary>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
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
  useEffect(() => {
    if (!request) {
      return;
    }
    let current = true;
    setError('');
    void services.sync
      .preflightBundle(request)
      .then((data) => {
        if (current) {
          setPlan({request, summary: data});
        }
      })
      .catch(() => {
        if (current) {
          setError(t('bundleInvalid'));
        }
      });
    return () => {
      current = false;
    };
  }, [request, t]);
  const readFile = async (file?: File) => {
    setBundle(undefined);
    setPlan(undefined);
    setError('');
    if (!file) {
      return;
    }
    setBusy(true);
    try {
      if (file.size > 8388608) {
        throw new Error();
      }
      const data = JSON.parse(await file.text());
      if (!data || Array.isArray(data) || typeof data !== 'object') {
        throw new Error();
      }
      setBundle(data);
    } catch {
      setError(t('bundleInvalid'));
    } finally {
      setBusy(false);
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
        const data = await services.sync.exportBundle(all ? [] : ids);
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
    } catch {
      setError(t(importing ? 'bundleFailed' : 'bundleExportFailed'));
      setPlan(undefined);
    } finally {
      setBusy(false);
    }
  };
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
        className='arc-compact w-[min(calc(100vw-2rem),560px)]!'
        title={t(
          result ? 'bundleDone' : importing ? 'bundleImport' : 'bundleExport',
        )}
        description={t(importing ? 'bundleHint' : 'bundleExportHint')}
      >
        <div className='max-h-[62dvh] space-y-4 overflow-y-auto text-sm'>
          {!importing ? (
            <>
              <Checkbox
                checked={all}
                onCheckedChange={(v) => setAll(v === true)}
                label={t('bundleAll')}
              />
              {!all && (
                <div className='space-y-2 border-t pt-3'>
                  {items.map((item) => (
                    <Checkbox
                      className='[overflow-wrap:anywhere]'
                      key={item.id}
                      checked={ids.includes(item.id)}
                      onCheckedChange={(v) =>
                        setIds((prev) =>
                          v
                            ? [...prev, item.id]
                            : prev.filter((id) => id !== item.id),
                        )
                      }
                      label={item.label + (item.folder ? '/' : '')}
                    />
                  ))}
                </div>
              )}
            </>
          ) : (
            !result && (
              <>
                <label className='block space-y-2'>
                  {t('bundleFile')}
                  <input
                    className='block w-full truncate rounded-md border p-2 file:mr-2 file:font-medium'
                    type='file'
                    accept='.json,application/json'
                    disabled={busy}
                    onChange={(e) => void readFile(e.target.files?.[0])}
                  />
                </label>
                {bundle && (
                  <>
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
                    {target && (
                      <EnvironmentBadge
                        environment={
                          clusters.find((c) => String(c.id) === target)
                            ?.environment
                        }
                      />
                    )}
                    <Select
                      label={t('bundleFolder')}
                      value={folder}
                      onValueChange={setFolder}
                      disabled={busy}
                      options={[
                        {value: '0', label: t('bundleRoot')},
                        ...items
                          .filter((i) => i.folder)
                          .map((i) => ({value: String(i.id), label: i.label})),
                      ]}
                    />
                    <fieldset disabled={busy} className='space-y-1'>
                      <legend>{t('bundleConflict')}</legend>
                      <SegmentedControl
                        label={t('bundleConflict')}
                        value={conflict}
                        onValueChange={(v) =>
                          setConflict(v as TaskBundleRequest['conflict'])
                        }
                        options={(['skip', 'rename', 'overwrite'] as const).map(
                          (value) => ({value, label: t(`bundle_${value}`)}),
                        )}
                      />
                    </fieldset>
                    {request && !summary && !error && (
                      <p role='status'>{t('loading')}</p>
                    )}
                  </>
                )}
              </>
            )
          )}
          {summary && (
            <div
              aria-live='polite'
              className='space-y-2 border-t pt-3 font-sans tabular-nums [overflow-wrap:anywhere]'
            >
              <p>
                {t('bundleCounts', {
                  folders: summary.directory_count,
                  created: summary.created,
                  overwritten: summary.overwritten,
                  skipped: summary.skipped,
                })}
              </p>
              {!result &&
                (['directories', 'new_tasks', 'conflicts'] as const).map(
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
                )}
              {(
                ['local_conflicts', 'ambiguous', 'unset_environment'] as const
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
              {(['missing', 'missing_secrets'] as const).map(
                (key) =>
                  summary[key].length > 0 && (
                    <p key={key} className='text-destructive'>
                      {t(`bundle_${key}`, {names: summary[key].join(', ')})}
                    </p>
                  ),
              )}
            </div>
          )}
          {error && (
            <p role='alert' className='text-destructive'>
              {error}
            </p>
          )}
        </div>
        <div className='mt-4 flex flex-wrap justify-end gap-2'>
          <Button variant='secondary' disabled={busy} onClick={onClose}>
            {result ? t('bundleClose') : t('cancel')}
          </Button>
          {!result && (
            <Button
              disabled={
                busy || (importing ? !summary?.preflight : !all && !ids.length)
              }
              onClick={() => void submit()}
            >
              {t(
                importing
                  ? summary?.overwritten
                    ? 'bundleConfirmOverwrite'
                    : 'bundleConfirm'
                  : 'bundleExport',
              )}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
