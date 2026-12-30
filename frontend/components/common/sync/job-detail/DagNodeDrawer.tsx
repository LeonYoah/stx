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

import {useEffect, useMemo, useState} from 'react';
import {ChevronsLeft, ChevronsRight} from 'lucide-react';
import {
  AnimatedChevronsUpDownIcon as ChevronsUpDown,
  AnimatedCopyIcon as Copy,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedXIcon as X,
} from '@/components/icons/animated';
import {useTranslations} from 'next-intl';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Command, CommandEmpty, CommandInput, CommandItem, CommandList} from '@/components/ui/command';
import {Input} from '@/components/ui/input';
import {Popover, PopoverContent, PopoverTrigger} from '@/components/ui/popover';
import {Table, TableBody, TableCell, TableHead, TableHeader, TableRow} from '@/components/ui/table';
import {Tabs, TabsContent, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
import {HelpPopover, TruncatedText} from '@/components/common/layout';
import {cn} from '@/lib/utils';
import type {SyncSinkSaveModePreviewTable} from '@/lib/services/sync';
import {
  backpressureTone,
  filterTables,
  formatBytes,
  formatCount,
  formatPercent,
  shortTablePath,
  type DagVertex,
  type MetricIndex,
  type RealtimeOverlay,
} from './dag-model';
import {useReason} from './SourceMetadataPanel';
import {displayCount, displayPaths, displaySchema} from './source-tables';
import type {useSourceTables} from './use-source-tables';
import {copyText} from './copy-text';
import type {DagMode} from './JobDagCanvas';
import {OperatorIcon, operatorBadgeTone} from './operator-style';
import {resolveSaveModePlan, summarizeTableSchema} from './table-schema';

const TABLE_RENDER_LIMIT = 200;

export interface PlanDagStatus {
  loading: boolean;
  available: boolean;
  reason?: string;
  message?: string;
  error?: string | null;
  onRefresh?: () => void;
}

type DrawerTab = 'overview' | 'schema' | 'plan' | 'metrics';

function SaveModePlanView({preview}: {preview: SyncSinkSaveModePreviewTable}) {
  const t = useTranslations('workbenchStudio.jobDetail');
  const actions = preview.actions || [];
  const warnings = preview.warnings || [];
  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap gap-2'>
        {preview.schemaSaveMode ? <Badge variant='outline'>Schema: {preview.schemaSaveMode}</Badge> : null}
        {preview.dataSaveMode ? <Badge variant='outline'>Data: {preview.dataSaveMode}</Badge> : null}
        {preview.completeness ? <Badge variant='secondary'>{preview.completeness}</Badge> : null}
      </div>
      {warnings.length > 0 ? (
        <ul className='space-y-1 text-xs text-amber-700 dark:text-amber-300'>
          {warnings.map((warning, index) => (
            <li key={`${warning}-${index}`}>{warning}</li>
          ))}
        </ul>
      ) : null}
      {actions.length > 0 ? (
        actions.map((action, index) => (
          <div key={`${action.actionType || 'action'}-${index}`} className='rounded-md border border-border/60 bg-muted/20 p-2'>
            <div className='flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground'>
              {action.phase ? <span>{action.phase}</span> : null}
              {action.actionType ? <span>{action.actionType}</span> : null}
              {action.resultType ? <span>{action.resultType}</span> : null}
            </div>
            {action.content ? (
              <pre className='mt-1 overflow-x-auto whitespace-pre font-mono text-xs text-foreground'>{action.content}</pre>
            ) : null}
          </div>
        ))
      ) : warnings.length === 0 ? (
        <p className='text-xs text-muted-foreground'>{t('noPlanActions')}</p>
      ) : null}
    </div>
  );
}

function TablePicker({tables, value, onChange}: {tables: string[]; value: string; onChange: (table: string) => void}) {
  const t = useTranslations('workbenchStudio.jobDetail');
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const matched = useMemo(() => filterTables(tables, query), [tables, query]);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button variant='outline' size='sm' className='h-8 w-full justify-between gap-2 font-mono text-xs'>
          <TruncatedText
            text={value || t('pickTable')}
            tooltip={value || undefined}
            className='min-w-0'
          />
          <ChevronsUpDown className='size-3.5 shrink-0 opacity-60' />
        </Button>
      </PopoverTrigger>
      <PopoverContent className='w-[var(--radix-popover-trigger-width)] p-0' align='start'>
        <Command shouldFilter={false}>
          <CommandInput value={query} onValueChange={setQuery} placeholder={t('searchTables')} />
          <CommandList>
            <CommandEmpty>{t('noMatchedTables')}</CommandEmpty>
            {matched.slice(0, TABLE_RENDER_LIMIT).map((table) => (
              <CommandItem
                key={table}
                value={table}
                onSelect={() => {
                  onChange(table);
                  setOpen(false);
                }}
                className='font-mono text-xs'
              >
                <span className='break-all'>{table}</span>
              </CommandItem>
            ))}
            {matched.length > TABLE_RENDER_LIMIT ? (
              <p className='px-2 py-1.5 text-[11px] text-muted-foreground'>
                {t('moreTablesHint', {shown: TABLE_RENDER_LIMIT, total: matched.length})}
              </p>
            ) : null}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}

function LogicalOutput({vertex}: {vertex: DagVertex}) {
  const t = useTranslations('workbenchStudio.jobDetail');
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState('');
  const path = vertex.tablePaths.includes(selected) ? selected : vertex.tablePaths[0];
  const schema = open ? summarizeTableSchema(vertex.tableSchemas?.[path]) : null;
  return (
    <details className='mt-4 min-w-0 border-t border-border/60 pt-2 text-xs text-muted-foreground' onToggle={event => setOpen(event.currentTarget.open)}>
      <summary className='cursor-pointer py-1'>{t('sourceInfo.advanced')}</summary>
      {open ? (
        <div className='min-w-0 space-y-1.5 py-2'>
          {vertex.tablePaths.length > 1 ? <TablePicker tables={vertex.tablePaths} value={path} onChange={setSelected} /> : (
            <div className='flex items-center gap-1 break-all font-mono'>
              {path}<CopyButton value={path} label={t('sourceInfo.copy')} iconOnly variant='plain' />
            </div>
          )}
          {schema ? schema.columns.map(column => (
            <div key={column.name} className='flex flex-wrap justify-between gap-x-2 break-all font-mono'>
              <span>{column.name}{column.primaryKey ? ' · PK' : ''}</span><span>{column.dataType}</span>
            </div>
          )) : <p className='break-all font-mono'>{vertex.tableColumns?.[path]?.join(', ') || t('sourceInfo.missingSchema')}</p>}
        </div>
      ) : null}
    </details>
  );
}

export function DagNodeDrawer({
  checkpoint,
  vertex,
  mode,
  metricIndex,
  overlay,
  plan,
  k8sAppTerminalSnapshot = false,
  full,
  onToggleFull,
  onClose,
}: {
  checkpoint?: ReturnType<typeof useSourceTables>;
  vertex: DagVertex;
  mode: DagMode;
  metricIndex?: MetricIndex;
  overlay?: RealtimeOverlay;
  plan?: PlanDagStatus;
  k8sAppTerminalSnapshot?: boolean;
  full: boolean;
  onToggleFull: () => void;
  onClose: () => void;
}) {
  const t = useTranslations('workbenchStudio.jobDetail');
  const tStudio = useTranslations('workbenchStudio');
  const [tab, setTab] = useState<DrawerTab>('overview');
  const [query, setQuery] = useState('');
  const [limit, setLimit] = useState(TABLE_RENDER_LIMIT);
  const paths = useMemo(() => displayPaths(vertex), [vertex]);
  const [selection, setTable] = useState('');
  const table = paths.includes(selection) ? selection : paths[0] ?? '';
  const [metricSort, setMetricSort] = useState<'count' | 'qps'>('count');
  const [metricQuery, setMetricQuery] = useState('');
  const reason = useReason();
  const source = vertex.sourceTables;
  const issue = checkpoint?.reason || source?.reason;
  const {schema, historical, fallback, detail} = useMemo(() => displaySchema(vertex, table), [vertex, table]);
  const showDefault = !source || schema?.columns.some(column => column.defaultValue !== '-');
  const showComment = !source || schema?.columns.some(column => column.comment);
  const scope = source?.checkpoint;
  const info = scope?.pipelineId && scope.checkpointId ? t('sourceInfo.checkpoint', {pipeline: scope.pipelineId, id: scope.checkpointId}) : '';
  const pattern = vertex.sourceMetadata?.configured?.['table-pattern'];
  const sourceStatus = (() => {
    if (!source) {return null;}
    if (source.count == null && paths.length) {return t('sourceInfo.partial', {count: paths.length});}
    if (scope?.scope === 'snapshotTracked') {return t('sourceInfo.snapshotTracked');}
    if (source.different) {return t('sourceInfo.different');}
    if (issue === 'plan_range' && paths.length) {return t('sourceInfo.incomplete');}
    if (checkpoint?.loading && !paths.length) {return t('sourceInfo.loading');}
    if (issue && (!paths.length || !['unsupported', 'no_checkpoint'].includes(issue))) {return reason(issue);}
    if (!paths.length && vertex.sourceMetadata?.reason) {return reason(vertex.sourceMetadata.reason);}
    return null;
  })();

  const isSink = vertex.type === 'sink';
  const runtime = mode === 'runtime';
  const schemaHint = historical ? info : runtime && plan?.available ? t('schemaLiveHint') : null;
  useEffect(() => {
    if ((tab === 'plan' && !isSink) || (tab === 'metrics' && !runtime)) {
      setTab('overview');
    }
  }, [tab, isSink, runtime]);

  const matchedTables = useMemo(() => filterTables(paths, query), [paths, query]);
  const columnNames = source?.topics ? [] : vertex.tableColumns?.[table] ?? [];
  const savePlan = table ? resolveSaveModePlan(vertex, table) : undefined;
  const busy = overlay?.busy.get(vertex.vertexId);
  const backpressured = overlay?.backpressured.get(vertex.vertexId);

  const tableMetrics = useMemo(() => {
    const byTable = vertex.metricPrefix ? metricIndex?.tables.get(vertex.metricPrefix) : undefined;
    const list = filterTables(vertex.tablePaths.length > 0 ? vertex.tablePaths : [...(byTable?.keys() ?? [])], metricQuery).map(
      (path) => {
        const stats = byTable?.get(path);
        return {
          path,
          count: isSink ? stats?.writeCount : stats?.readCount,
          bytes: isSink ? stats?.writeBytes : stats?.readBytes,
          qps: isSink ? stats?.writeQps : stats?.readQps,
          committed: stats?.committedCount,
        };
      },
    );
    return list.sort((left, right) =>
      metricSort === 'count' ? (right.count ?? -1) - (left.count ?? -1) : (right.qps ?? -1) - (left.qps ?? -1),
    );
  }, [vertex.metricPrefix, vertex.tablePaths, metricIndex, metricQuery, isSink, metricSort]);

  const planNotice = (() => {
    if (!runtime || !plan || source?.topics || (source && schema)) {
      return null;
    }
    if (plan.loading) {
      return t('planLoading');
    }
    if (plan.error) {
      return t('planLoadFailed', {error: plan.error});
    }
    if (!plan.available) {
      const key = `planReason.${plan.reason || 'inspect_failed'}`;
      const text = t.has(key) ? t(key) : plan.reason || '';
      return plan.message ? `${text}: ${plan.message}` : text;
    }
    if (vertex.planMatched === false) {
      return t('planUnmatched');
    }
    return null;
  })();

  const pickTable = (path: string) => {
    setTable(path);
    setTab('schema');
  };

  return (
    <div className='flex h-full min-h-0 min-w-0 flex-col overflow-hidden border-l border-border/60 bg-background' data-testid='dag-node-drawer'>
      <div className='flex items-start gap-2 border-b border-border/60 px-3 py-2.5'>
        <OperatorIcon type={vertex.type} className='mt-0.5' />
        <div className='min-w-0 flex-1'>
          <div className='flex items-center gap-1.5'>
            <Badge variant='outline' className={cn('rounded-sm px-1 py-0 text-[10px] uppercase', operatorBadgeTone(vertex.type))}>
              {vertex.type}
            </Badge>
            <span className='font-mono text-[11px] text-muted-foreground'>#{vertex.vertexId}</span>
            {vertex.pipeline ? <span className='font-mono text-[11px] text-muted-foreground'>P{vertex.pipeline}</span> : null}
          </div>
          <div className='mt-1 break-all text-sm font-semibold'>{vertex.displayName}</div>
        </div>
        <Button variant='ghost' size='icon' className='size-7' onClick={onToggleFull} aria-label={full ? t('drawerRestore') : t('drawerFull')} title={full ? t('drawerRestore') : t('drawerFull')}>
          {full ? <ChevronsRight className='size-4' /> : <ChevronsLeft className='size-4' />}
        </Button>
        <Button variant='ghost' size='icon' className='size-7' onClick={onClose} aria-label={t('drawerClose')} title={t('drawerClose')}>
          <X className='size-4' />
        </Button>
      </div>

      <Tabs value={tab} onValueChange={(value) => setTab(value as DrawerTab)} className='flex min-h-0 flex-1 flex-col'>
        <div className='px-3 pt-2'>
        <TabsList aria-label={vertex.displayName}>
          <TabsTrigger value='overview'>{t('tab.overview')}</TabsTrigger>
          <TabsTrigger value='schema' data-testid='dag-node-tab-schema'>{t('tab.schema')}</TabsTrigger>
          {isSink ? <TabsTrigger value='plan' data-testid='dag-node-tab-plan'>{t('tab.plan')}</TabsTrigger> : null}
          {runtime ? <TabsTrigger value='metrics'>{t('tab.metrics')}</TabsTrigger> : null}
        </TabsList>
        </div>

        <TabsContent value='overview' className='mt-0! h-full min-h-0 flex-1 overflow-auto px-3 py-3'>
          <dl className='grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-xs'>
            <dt className='text-muted-foreground'>{t('rawName')}</dt>
            <dd className='flex min-w-0 items-start gap-1'>
              <span className='break-all font-mono'>{vertex.rawName}</span>
              <CopyButton
                value={vertex.rawName}
                label={t('copy')}
                iconOnly
                variant='plain'
              />
            </dd>
            {vertex.metricPrefix ? (
              <>
                <dt className='text-muted-foreground'>{t('metricPrefix')}</dt>
                <dd className='font-mono'>{vertex.metricPrefix}</dd>
              </>
            ) : null}
            <dt className='text-muted-foreground'>{source?.topics ? t('sourceInfo.topic') : t('tableCount')}</dt>
            <dd className='font-sans tabular-nums' data-testid='dag-node-table-count'>{(source?.topics ? source.count : displayCount(vertex)) ?? '—'}</dd>
            {runtime ? (
              <>
                <dt className='text-muted-foreground'>{t('col.busy')}</dt>
                <dd className='font-sans tabular-nums'>{formatPercent(busy)}</dd>
                <dt className='text-muted-foreground'>{t('col.backpressured')}</dt>
                <dd className={cn('font-sans tabular-nums', backpressureTone(backpressured ?? 0))}>{formatPercent(backpressured)}</dd>
              </>
            ) : null}
          </dl>
          {vertex.saveModeWarnings?.length ? (
            <ul className='mt-3 space-y-1 text-xs text-amber-700 dark:text-amber-300'>
              {vertex.saveModeWarnings.map((warning, index) => (
                <li key={`${warning}-${index}`}>{warning}</li>
              ))}
            </ul>
          ) : null}

          <div className='mt-4 flex items-center gap-2'>
            <span className='shrink-0 text-xs font-medium'>{source?.topics ? t('sourceInfo.topic') : t('tables')}</span>
            <Input value={query} onChange={(event) => setQuery(event.target.value)} aria-label={t('searchTables')} placeholder={t('searchTables')} className='h-7 min-w-0 flex-1 text-xs' />
            {source && checkpoint?.refresh ? (
              <Button variant='ghost' size='icon' className='size-7 shrink-0' aria-label={t('sourceInfo.refresh')} title={info || t('sourceInfo.refresh')} disabled={checkpoint.loading} onClick={checkpoint.refresh}>
                <RefreshCw className='size-3.5' />
              </Button>
            ) : null}
          </div>
          {sourceStatus ? <p role='status' className='mt-2 break-words text-xs text-muted-foreground'>{sourceStatus}</p> : null}
          {!paths.length && pattern ? <p className='mt-2 break-all font-mono text-xs'>{t('sourceInfo.tablePattern')}: {pattern}</p> : null}
          <ul data-testid='dag-node-tables' className='mt-2 divide-y divide-border/50 rounded-md border border-border/60'>
            {matchedTables.slice(0, limit).map((path) => (
              <li key={path} className='group flex items-start gap-2 px-2 py-1.5 hover:bg-muted/40'>
                <button type='button' className='min-w-0 flex-1 break-all text-left font-mono text-xs hover:text-primary' onClick={() => pickTable(path)} title={t('viewSchema')}>
                  {path}
                </button>
                <button type='button' className='inline-flex size-6 shrink-0 items-center justify-center text-muted-foreground hover:text-foreground focus-visible:opacity-100 group-hover:opacity-100 [@media(hover:hover)]:opacity-0' onClick={() => copyText(path, t('copied'))} aria-label={t('copyTableName')}>
                  <Copy className='size-3.5' />
                </button>
              </li>
            ))}
            {matchedTables.length === 0 ? (
              <li className='px-2 py-2 text-xs text-muted-foreground'>{paths.length === 0 ? t('noTables') : t('noMatchedTables')}</li>
            ) : null}
          </ul>
          {matchedTables.length > limit ? (
            <Button variant='ghost' size='sm' className='mt-1 h-7 w-full text-xs' onClick={() => setLimit((value) => value + TABLE_RENDER_LIMIT)}>
              {t('showMoreTables', {shown: limit, total: matchedTables.length})}
            </Button>
          ) : null}
          {source?.logicalOutput ? <LogicalOutput vertex={vertex} /> : null}
        </TabsContent>

        <TabsContent value='schema' className='mt-0! h-full min-h-0 flex-1 overflow-auto px-3 py-3'>
          {paths.length > 0 || schemaHint ? (
            <div className={cn('flex items-center gap-2', paths.length === 0 && 'justify-end')}>
              {paths.length > 0 ? (
                <div className='min-w-0 flex-1'>
                  <TablePicker tables={paths} value={table} onChange={setTable} />
                </div>
              ) : null}
              {table ? (
                <CopyButton
                  value={table}
                  label={t('copyTableName')}
                  iconOnly
                  variant='plain'
                />
              ) : null}
              {schemaHint ? (
                <HelpPopover side='left' label={t('tab.schema')} content={schemaHint} data-testid='dag-node-schema-hint' />
              ) : null}
            </div>
          ) : null}
          {fallback || (scope && !historical && columnNames.length > 0) ? <p className='mt-2 text-xs text-muted-foreground'>{t('sourceInfo.currentSchema')}</p> : null}
          {detail && detail.coverage !== 'complete' ? <p className='mt-2 text-xs text-muted-foreground'>{t('sourceInfo.partialSchema')}</p> : null}
          {planNotice ? (
            <div className='mt-3 flex items-start gap-2 rounded-md border border-border/60 bg-muted/20 px-2.5 py-2 text-xs text-muted-foreground'>
              <span className='flex-1'>{planNotice}</span>
              {runtime && plan?.onRefresh && !plan.loading ? (
                <Button
                  variant='ghost'
                  size='icon'
                  className='size-6'
                  onClick={plan.onRefresh}
                  aria-label={t('refresh')}
                  data-testid='plan-dag-refresh'
                >
                  <RefreshCw className='size-3.5' />
                </Button>
              ) : null}
            </div>
          ) : runtime && !historical && plan?.onRefresh && !plan.loading ? (
            <div className='mt-3 flex justify-end'>
              <Button
                variant='ghost'
                size='icon'
                className='size-6'
                onClick={plan.onRefresh}
                aria-label={t('refresh')}
                data-testid='plan-dag-refresh'
              >
                <RefreshCw className='size-3.5' />
              </Button>
            </div>
          ) : null}
          {source?.topics ? (
            <div className='mt-3 space-y-2 text-xs'>
              {scope?.positions?.filter(pos => pos.object === table && pos.partition != null).map((pos, i) => (
                <p key={i} className='break-all font-mono'>{t('sourceInfo.partition', {partition: pos.partition ?? 0, offset: pos.startOffset ?? t('sourceInfo.unknown')})}</p>
              ))}
            </div>
          ) : schema ? (
            <div className='mt-3 space-y-3'>
              <dl className='grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs'>
                <dt className='text-muted-foreground'>{detail?.keyOrigin === 'configuration' ? t('sourceInfo.configuredKey') : t('primaryKey')}</dt>
                <dd className='break-all font-mono'>{detail?.primaryKey === null ? t('sourceInfo.unknown') : schema.primaryKey.join(', ') || '-'}</dd>
                {schema.partitionKeys.length > 0 ? (
                  <>
                    <dt className='text-muted-foreground'>{t('partitionKeys')}</dt>
                    <dd className='font-mono'>{schema.partitionKeys.join(', ')}</dd>
                  </>
                ) : null}
                {schema.comment ? (
                  <>
                    <dt className='text-muted-foreground'>{t('tableComment')}</dt>
                    <dd>{schema.comment}</dd>
                  </>
                ) : null}
              </dl>
              <div className='overflow-auto rounded-md border border-border/60'>
                <Table className='text-xs'>
                  <TableHeader className='sticky top-0 bg-background'>
                    <TableRow className='hover:bg-transparent'>
                      <TableHead className='h-8 px-2 text-xs'>{t('column.name')}</TableHead>
                      <TableHead className='h-8 px-2 text-xs'>{t('column.type')}</TableHead>
                      <TableHead className='h-8 px-2 text-xs'>{t('column.key')}</TableHead>
                      <TableHead className='h-8 px-2 text-xs'>{t('column.nullable')}</TableHead>
                      {showDefault ? <TableHead className='h-8 px-2 text-xs'>{t('column.default')}</TableHead> : null}
                      {showComment ? <TableHead className='h-8 px-2 text-xs'>{t('column.comment')}</TableHead> : null}
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {schema.columns.map((column) => (
                      <TableRow key={column.name}>
                        <TableCell className='whitespace-nowrap px-2 py-1.5 font-mono font-medium'>{column.name}</TableCell>
                        <TableCell className='whitespace-nowrap px-2 py-1.5 font-mono'>{column.dataType}</TableCell>
                        <TableCell className='px-2 py-1.5'>
                          {column.primaryKey ? <Badge className='px-1 py-0 text-[10px]'>PK</Badge> : null}
                          {column.uniqueKey ? <Badge variant='outline' className='px-1 py-0 text-[10px]'>UK</Badge> : null}
                        </TableCell>
                        <TableCell className='px-2 py-1.5'>
                          {column.nullable === null ? '-' : column.nullable ? t('yes') : t('no')}
                        </TableCell>
                        {showDefault ? <TableCell className='px-2 py-1.5 font-mono'>{column.defaultValue}</TableCell> : null}
                        {showComment ? <TableCell className='min-w-[120px] px-2 py-1.5 text-muted-foreground'>{column.comment || '-'}</TableCell> : null}
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            </div>
          ) : columnNames.length > 0 ? (
            <div className='mt-3 flex flex-wrap gap-1.5'>
              {columnNames.map((name) => (
                <Badge key={name} variant='secondary' className='font-mono text-[11px]'>
                  {name}
                </Badge>
              ))}
            </div>
          ) : !planNotice ? (
            <p className='mt-3 text-xs text-muted-foreground'>{t('noSchema')}</p>
          ) : null}
        </TabsContent>

        {isSink ? (
          <TabsContent value='plan' className='mt-0! h-full min-h-0 flex-1 overflow-auto px-3 py-3'>
            <div className={cn('flex items-center gap-2', vertex.tablePaths.length <= 1 && 'justify-end')}>
              {vertex.tablePaths.length > 1 ? (
                <div className='min-w-0 flex-1'>
                  <TablePicker tables={vertex.tablePaths} value={table} onChange={setTable} />
                </div>
              ) : null}
              <HelpPopover
                side='left'
                label={t('tab.plan')}
                content={runtime ? t('planReadonlyHint') : t('planPreviewHint')}
                data-testid='dag-node-plan-hint'
              />
            </div>
            {planNotice ? <p className='mt-2 text-xs text-muted-foreground'>{planNotice}</p> : null}
            <div className='mt-3'>
              {savePlan ? <SaveModePlanView preview={savePlan} /> : !planNotice ? <p className='text-xs text-muted-foreground'>{t('noPlanActions')}</p> : null}
            </div>
          </TabsContent>
        ) : null}

        {runtime ? (
          <TabsContent value='metrics' className='mt-0! h-full min-h-0 flex-1 overflow-auto px-3 py-3'>
            <div className='flex flex-wrap items-center gap-2'>
              <Input value={metricQuery} onChange={(event) => setMetricQuery(event.target.value)} placeholder={t('searchTables')} className='h-7 min-w-[100px] flex-1 text-xs' />
              <Button variant={metricSort === 'count' ? 'secondary' : 'ghost'} size='sm' className='h-7 text-xs' onClick={() => setMetricSort('count')}>
                {t('sortByCount')}
              </Button>
              <Button variant={metricSort === 'qps' ? 'secondary' : 'ghost'} size='sm' className='h-7 text-xs' onClick={() => setMetricSort('qps')}>
                {t('sortByQps')}
              </Button>
              {k8sAppTerminalSnapshot ? (
                <span
                  data-testid='dag-node-k8s-app-snapshot-hint'
                  className='inline-flex shrink-0 items-center gap-1 rounded-md border border-border/70 bg-muted/50 px-2 py-0.5 text-[11px] font-medium text-muted-foreground'
                >
                  <span>{t('k8sAppPreExitSnapshotBadge')}</span>
                  <HelpPopover
                    side='bottom'
                    align='end'
                    content={t('k8sAppTerminalSnapshotHint')}
                    label={t('k8sAppPreExitSnapshotBadge')}
                    data-testid='dag-node-k8s-app-snapshot-help'
                  />
                </span>
              ) : null}
            </div>
            {vertex.type === 'transform' ? (
              <p className='mt-3 text-xs text-muted-foreground'>{t('transformNoMetrics')}</p>
            ) : (
              <div className='mt-2 overflow-auto rounded-md border border-border/60'>
                <Table className='font-sans text-xs tabular-nums'>
                  <TableHeader className='sticky top-0 bg-background'>
                    <TableRow className='hover:bg-transparent'>
                      <TableHead className='h-8 px-2 text-xs'>{t('column.table')}</TableHead>
                      <TableHead className='h-8 px-2 text-xs'>{isSink ? t('col.writeCount') : t('col.readCount')}</TableHead>
                      <TableHead className='h-8 px-2 text-xs'>{isSink ? t('col.writeBytes') : t('col.readBytes')}</TableHead>
                      <TableHead className='h-8 px-2 text-xs'>{t('col.qps')}</TableHead>
                      {isSink ? <TableHead className='h-8 px-2 text-xs'>{t('col.committed')}</TableHead> : null}
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {tableMetrics.slice(0, limit).map((row) => (
                      <TableRow key={row.path}>
                        <TableCell className='max-w-[260px] overflow-hidden px-2 py-1.5 font-mono'>
                          {source && row.path === 'default.default.default' ? t('sourceInfo.aggregate') : <TruncatedText
                            text={shortTablePath(row.path, 36)}
                            tooltip={row.path}
                            alwaysTooltip={shortTablePath(row.path, 36) !== row.path}
                            mono
                          />}
                        </TableCell>
                        <TableCell className='px-2 py-1.5'>{formatCount(row.count)}</TableCell>
                        <TableCell className='px-2 py-1.5'>{formatBytes(row.bytes)}</TableCell>
                        <TableCell className='px-2 py-1.5'>
                          {typeof row.qps === 'number' && Number.isFinite(row.qps)
                            ? `${formatCount(row.qps)} ${tStudio('metricFlowRowsPerSecondUnit')}`
                            : '-'}
                        </TableCell>
                        {isSink ? <TableCell className='px-2 py-1.5'>{formatCount(row.committed)}</TableCell> : null}
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
            {tableMetrics.length > limit ? (
              <Button variant='ghost' size='sm' className='mt-1 h-7 w-full text-xs' onClick={() => setLimit((value) => value + TABLE_RENDER_LIMIT)}>
                {t('showMoreTables', {shown: limit, total: tableMetrics.length})}
              </Button>
            ) : null}
          </TabsContent>
        ) : null}
      </Tabs>
    </div>
  );
}
