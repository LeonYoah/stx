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

import {withAppBasePath} from '@/lib/app-path';
import {useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {FileCode, Lightbulb} from 'lucide-react';
import {
  AnimatedArrowUpRightIcon as ArrowUpRight,
  AnimatedServerIcon as Server,
} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Button as UIButton} from '@/components/ui/button';
import {Skeleton} from '@/components/ui/skeleton';
import {ExpandableTextPanel} from '@/components/common/layout';
import {
  TroubleshootingMemoryCard,
  SaveMemoryDialog,
} from '@/components/common/troubleshooting';
import services from '@/lib/services';
import type {
  DiagnosticsClusterOption,
  DiagnosticsErrorEvent,
  DiagnosticsErrorGroup,
} from '@/lib/services/diagnostics';
import {cn} from '@/lib/utils';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {SoftChip, TruncatedText} from '@/components/common/layout';
import layout from '@/components/common/layout/list-detail.module.css';
import {resolveClusterEnvironment} from '../diagnostics-env-utils';
import {
  formatErrorDateTime,
  formatNodeOrigin,
  occurrenceHeatTone,
  resolveGroupClusterLabel,
} from './error-utils';

const STACK_EVIDENCE_EMPHASIS =
  /\bERROR\b|\bCaused by\b|^[\w.$]+(?:Exception|Error|Throwable)\b/;

export interface ErrorGroupDetailProps {

  group: DiagnosticsErrorGroup | null;
  events: DiagnosticsErrorEvent[];
  loading: boolean;
  clusterOptions: DiagnosticsClusterOption[];

  memoriesVersion: number;
  onMemoriesChanged: () => void;
  onClose: () => void;
}

export function ErrorGroupDetail({
  group,
  events,
  loading,
  clusterOptions,
  memoriesVersion,
  onMemoriesChanged,
  onClose,
}: ErrorGroupDetailProps) {
  const t = useTranslations('diagnosticsCenter.errors');
  const tsT = useTranslations('troubleshooting');
  const [selectedEventId, setSelectedEventId] = useState<number | null>(null);
  const [memoryDialogOpen, setMemoryDialogOpen] = useState(false);

  const matchedMemories = useMemo(() => {
    if (!group) {
      return [];
    }
    return services.troubleshooting.findMatchingMemories({
      fingerprint: group.fingerprint,
      exception_class: group.exception_class,
      title: group.title,
      target_type: 'error',
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [group, memoriesVersion]);
  const primaryMemory = matchedMemories[0] || null;

  const selectedEvent =
    events.find((item) => item.id === selectedEventId) ?? events[0];

  const hasJobIds = events.some((event) => Boolean(event.job_id));

  const clusterLabel = group
    ? resolveGroupClusterLabel(group.last_cluster_id, clusterOptions)
    : '-';
  const groupEnvironment = group
    ? resolveClusterEnvironment(
        clusterOptions,
        group.last_cluster_id,
        group.cluster_environment,
      )
    : '';

  return (
    <div className={layout.detailCol} data-testid='error-group-detail'>
      <div className={layout.detailScroll}>
        {loading && !group ? (
          <div className='space-y-3'>
            <Skeleton className='h-16 w-full' />
            <Skeleton className='h-28 w-full' />
            <Skeleton className='h-40 w-full' />
          </div>
        ) : group ? (
          <>
            <TroubleshootingMemoryCard
              matchedMemory={primaryMemory}
              totalMatches={matchedMemories.length}
              onAddOrEdit={() => setMemoryDialogOpen(true)}
            />

            <div className='rounded-lg border p-3.5 space-y-2 bg-muted/15'>
              <div className='font-semibold text-foreground flex items-center gap-1.5 text-xs'>
                <Server className='h-3.5 w-3.5 text-primary' aria-hidden />
                <span>{t('affectedOriginTitle')}</span>
              </div>
              <div className='grid gap-1.5 text-xs text-muted-foreground sm:grid-cols-2'>
                <div className='flex items-center gap-1.5'>
                  <span className='text-foreground font-medium'>
                    {t('columns.occurrences')}:
                  </span>
                  <SoftChip tone={occurrenceHeatTone(group.occurrence_count)}>
                    {t('occurrencesShort', {count: group.occurrence_count})}
                  </SoftChip>
                </div>
                <div>
                  <span className='text-foreground font-medium'>
                    {t('firstSeenLabel')}:{' '}
                  </span>
                  {formatErrorDateTime(group.first_seen_at)}
                </div>
                <div>
                  <span className='text-foreground font-medium'>
                    {t('columns.lastSeen')}:{' '}
                  </span>
                  {formatErrorDateTime(group.last_seen_at)}
                </div>
                <div>
                  <span className='text-foreground font-medium'>
                    {t('columns.node')}:{' '}
                  </span>
                  {formatNodeOrigin({
                    nodeId: group.last_node_id,
                    hostId: group.last_host_id,
                    hostName: group.last_host_name,
                    hostIp: group.last_host_ip,
                  })}
                </div>
                <div className='flex flex-wrap items-center gap-1.5'>
                  <span className='text-foreground font-medium'>
                    {t('clusterLabel')}:{' '}
                  </span>
                  <span>{clusterLabel}</span>
                  {groupEnvironment || group.last_cluster_id > 0 ? (
                    <EnvironmentBadge environment={groupEnvironment} />
                  ) : null}
                </div>
              </div>
            </div>

            <div className='space-y-1.5'>
              <div className='font-semibold text-foreground flex items-center justify-between text-xs'>
                <span>{t('summaryTitle')}</span>
                <CopyButton
                  value={group.sample_message || group.title}
                  label={t('copySummary')}
                  variant='plain'
                  className='h-6 px-1.5 text-xs'
                  disabled={!group.sample_message && !group.title}
                />
              </div>
              <div className='rounded-md bg-muted/40 p-3 text-xs leading-relaxed text-foreground font-mono break-all'>
                {group.sample_message || t('noSampleMessage')}
              </div>
            </div>

            <div className='space-y-2 pt-1 border-t'>
              <div className='flex items-center justify-between'>
                <div className='font-semibold text-foreground text-xs'>
                  {t('recentEventsTitle')}
                </div>
                <span className='text-xs text-muted-foreground'>
                  {t('eventsCount', {count: events.length})}
                </span>
              </div>
              <div className='rounded-lg border overflow-hidden'>
                {events.length === 0 ? (
                  <div className='py-4 text-center text-muted-foreground text-xs'>
                    {t('noEvents')}
                  </div>
                ) : (
                  events.map((event) => (
                    <div
                      key={event.id}
                      role='button'
                      tabIndex={0}
                      onClick={() => setSelectedEventId(event.id)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault();
                          setSelectedEventId(event.id);
                        }
                      }}
                      className={cn(
                        'grid cursor-pointer items-center gap-2 px-2.5 py-1.5 text-xs transition-colors hover:bg-muted/40',
                        hasJobIds
                          ? 'grid-cols-[138px_minmax(0,1fr)_64px_minmax(0,1fr)]'
                          : 'grid-cols-[138px_minmax(0,1fr)_minmax(0,1fr)]',
                        selectedEvent?.id === event.id &&
                          'bg-primary/5 font-medium border-l-2 border-l-primary',
                      )}
                    >
                      <TruncatedText
                        text={formatErrorDateTime(event.occurred_at)}
                        mono
                        className='whitespace-nowrap text-muted-foreground'
                      />
                      <TruncatedText
                        text={formatNodeOrigin({
                          nodeId: event.node_id,
                          hostId: event.host_id,
                          hostName: event.host_name,
                          hostIp: event.host_ip,
                          role: event.role,
                        })}
                        className='text-muted-foreground'
                      />
                      {hasJobIds ? (
                        <span className='font-mono text-foreground truncate'>
                          {event.job_id || '-'}
                        </span>
                      ) : null}
                      <div className='flex min-w-0 items-center gap-1.5'>
                        <TruncatedText
                          text={event.source_file}
                          mode='path'
                          mono
                          className='min-w-0 flex-1 text-muted-foreground'
                        />
                        {event.cluster_environment ? (
                          <EnvironmentBadge
                            environment={event.cluster_environment}
                            className='shrink-0'
                          />
                        ) : null}
                      </div>
                    </div>
                  ))
                )}
              </div>
            </div>

            <div className='space-y-2 pt-1 border-t'>
              <div className='font-semibold text-foreground flex items-center gap-1.5 min-w-0 text-xs'>
                <FileCode
                  className='h-4 w-4 text-primary shrink-0'
                  aria-hidden
                />
                <span className='truncate'>{t('evidenceTitle')}</span>
              </div>
              <ExpandableTextPanel
                title={t('evidencePanelTitle')}
                subtitle={
                  selectedEvent?.source_file || t('evidenceDefaultSource')
                }
                content={selectedEvent?.evidence || ''}
                emptyLabel={t('noEvidence')}
                height={260}
                tone='plain'
                wrap
                emphasisPattern={STACK_EVIDENCE_EMPHASIS}
                expandLabel={t('expandEvidence')}
                copyLabel={t('copyEvidence')}
              />
            </div>
          </>
        ) : null}
      </div>

      {group ? (
        <div className={layout.detailFoot}>
          {group.last_cluster_id ? (
            <UIButton asChild variant='outline' size='sm'>
              <a
                href={withAppBasePath(`/clusters/${group.last_cluster_id}`)}
                target='_blank'
                rel='noreferrer'
              >
                <ArrowUpRight className='size-3.5' aria-hidden />
                {t('goToCluster')}
              </a>
            </UIButton>
          ) : null}
          <Button
            type='button'
            variant='secondary'
            size='sm'
            onClick={() => setMemoryDialogOpen(true)}
          >
            <Lightbulb className='size-3.5' aria-hidden />
            {primaryMemory ? tsT('updateSolution') : tsT('recordSolution')}
          </Button>
          <span className={layout.detailFootGrow} />
          <Button type='button' variant='ghost' size='sm' onClick={onClose}>
            {t('closeDetail')}
          </Button>
        </div>
      ) : null}

      <SaveMemoryDialog
        open={memoryDialogOpen}
        onOpenChange={setMemoryDialogOpen}
        initialData={
          group
            ? {
                id: primaryMemory?.id,
                target_type: 'error',
                fingerprint:
                  group.fingerprint || group.exception_class || group.title,
                title:
                  primaryMemory?.title ||
                  `${group.title || group.exception_class || t('defaultException')} ${tsT('defaultTitleSuffix')}`,
                error_summary: group.sample_message || group.title,
                root_cause: primaryMemory?.root_cause,
                solution: primaryMemory?.solution || '',
                preventive_tips: primaryMemory?.preventive_tips,
                tags:
                  primaryMemory?.tags ||
                  [
                    group.exception_class
                      ? group.exception_class.split('.').pop()?.toLowerCase() ||
                        ''
                      : '',
                  ].filter(Boolean),
                cluster_id: group.last_cluster_id || undefined,
                cluster_name: clusterLabel !== '-' ? clusterLabel : undefined,
                author: primaryMemory?.author,
              }
            : null
        }
        onSaved={onMemoriesChanged}
      />
    </div>
  );
}
