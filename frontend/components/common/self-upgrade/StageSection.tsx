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

import {useState} from 'react';
import type {RefObject} from 'react';
import {useTranslations} from 'next-intl';
import {CircleCheck, CircleX, Loader2, Package, Upload} from 'lucide-react';
import {AnimatedPackageIcon} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {Tabs, TabsContent, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {TruncatedText} from '@/components/common/layout/TruncatedText';
import {OfflineManualGuide} from '@/components/common/layout/OfflineManualGuide';
import {FileUpload, type FileUploadHandle} from '@/components/ui/file-upload';
import {Progress} from '@/components/ui/progress';
import type {StageState, StatusResponse} from '@/lib/services/self-upgrade';
import {Input} from '@/components/ui/input';
import {cn} from '@/lib/utils';
import type {SelfUpgradeAction, SelfUpgradeTranslator} from './shared';

function assetStatusLabel(
  status: string,
  t: SelfUpgradeTranslator,
): string {
  switch (status) {
    case 'ready':
      return t('assetReady');
    case 'loading':
      return t('assetLoading');
    case 'failed':
      return t('assetFailed');
    default:
      return t('assetPending');
  }
}

export interface StageSectionProps {
  stageTab: 'online' | 'offline';
  onStageTabChange: (tab: 'online' | 'offline') => void;
  stage?: StageState;
  status?: StatusResponse;
  canStage: boolean;
  stageBlockedReason: string | null;
  offlineStageBlockedReason?: string | null;
  activeAction: SelfUpgradeAction;
  fileUploadRef: RefObject<FileUploadHandle | null>;
  onDownload: () => void | Promise<void>;
  onImport: (file: File, targetVersion?: string) => void | Promise<void>;
  onScan: (fileName?: string, targetVersion?: string) => void | Promise<void>;
  onRefreshCandidates: () => void | Promise<void>;
  onCancelStage: () => void | Promise<void>;
}

export function StageSection({
  stageTab,
  onStageTabChange,
  stage,
  status,
  canStage,
  stageBlockedReason,
  offlineStageBlockedReason = null,
  activeAction,
  fileUploadRef,
  onDownload,
  onImport,
  onScan,
  onRefreshCandidates,
  onCancelStage,
}: StageSectionProps) {
  const t = useTranslations('selfUpgrade');
  const downloadLoading = activeAction === 'download';
  const importLoading = activeAction === 'import';
  const cancelLoading = activeAction === 'cancel';
  const anyOtherBusy =
    activeAction !== null && !downloadLoading && !importLoading && !cancelLoading;
  const assets = stage?.assets ?? [];
  const stageBusy = activeAction !== null;
  const [targetVersion, setTargetVersion] = useState('');
  const fileVersion = (file: File) => {
    const patterns = [
      /^stx-upgrade-v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z._-]+)?)-(?:linux|darwin)(?:-[0-9A-Za-z._-]+)?\.(?:tar\.gz|tgz|zip)$/i,
      /^stx-upgrade-v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z._-]+)?)\.(?:tar\.gz|tgz|zip)$/i,
    ];
    for (const pattern of patterns) {
      const match = pattern.exec(file.name);
      if (match?.[1]) {
        return match[1];
      }
    }
    return '';
  };
  const uploadBlocked = Boolean(offlineStageBlockedReason) || stageBusy;

  const importTrigger = (
    <DisabledReasonTooltip reason={offlineStageBlockedReason}>
      <Button
        type='button'
        size='sm'
        variant='secondary'
        loading={importLoading}
        data-testid='self-upgrade-import'
        aria-disabled={offlineStageBlockedReason ? 'true' : undefined}
        disabled={!offlineStageBlockedReason && !importLoading && uploadBlocked}
        onClick={(e) => {
          e.stopPropagation();
          if (offlineStageBlockedReason || uploadBlocked) {
            return;
          }
          fileUploadRef.current?.open();
        }}
      >
        {t('import')}
      </Button>
    </DisabledReasonTooltip>
  );

  return (
    <section className='border-t-[0.5px] border-border/80 px-5 py-4 space-y-4'>
      <div className='text-sm font-semibold text-foreground'>
        {t('stageCard')}
      </div>

      <Tabs
        value={stageTab}
        onValueChange={(v) => onStageTabChange(v as 'online' | 'offline')}
        className='overflow-x-clip'
      >
        <TabsList>
          <TabsTrigger value='online'>{t('tabOnline')}</TabsTrigger>
          <TabsTrigger value='offline'>{t('tabOffline')}</TabsTrigger>
        </TabsList>
        <TabsContent value='online' className='mt-3! space-y-3'>
          <div className='flex flex-wrap items-center gap-2'>
            <DisabledReasonTooltip reason={stageBlockedReason}>
              <Button
                type='button'
                size='sm'
                variant='primary'
                loading={downloadLoading}
                data-testid='self-upgrade-download'
                aria-disabled={stageBlockedReason ? 'true' : undefined}
                disabled={!stageBlockedReason && !downloadLoading && (stageBusy || !canStage)}
                onClick={() => {
                  if (stageBlockedReason) {
                    return;
                  }
                  void onDownload();
                }}
              >
                <AnimatedPackageIcon className='size-3.5' />
                {t('download')}
              </Button>
            </DisabledReasonTooltip>
            {stage?.cancellable || stage?.status === 'failed' ? (
              <Button
                type='button'
                size='sm'
                variant='secondary'
                loading={cancelLoading}
                disabled={anyOtherBusy}
                onClick={() => void onCancelStage()}
              >
                {stage.cancellable ? t('cancel') : t('resetStage')}
              </Button>
            ) : null}
          </div>
        </TabsContent>
        <TabsContent value='offline' className='mt-3! space-y-3'>
          <OfflineManualGuide
            serverPath={status?.staging_dir}
            examples={['stx-upgrade-<version>-linux-<arch>.tar.gz']}
            cliCommand='stx self-upgrade stage scan --confirm'
          />
          {status?.staging_dir ? (
            <div className='space-y-2 rounded-lg border p-3'>
              <div className='flex items-center justify-between gap-2 text-xs font-medium'>
                <span className='min-w-0 truncate'>{t('serverCandidates')}</span>
                <Button type='button' size='sm' variant='ghost' onClick={() => void onRefreshCandidates()}>{t('refreshCandidates')}</Button>
              </div>
              {status.staged_candidates?.length ? status.staged_candidates.map((candidate) => (
                <div key={candidate.relative_path} className='flex flex-wrap items-center justify-between gap-2 text-xs'>
                  <span className='min-w-0 truncate font-mono'>{candidate.relative_path} · {candidate.inferred_version || t('versionUnknown')}</span>
                  <Button type='button' size='sm' variant='secondary' onClick={() => void onScan(candidate.relative_path, candidate.inferred_version)}>{t('stageCandidate')}</Button>
                </div>
              )) : (
                <div className='text-xs text-muted-foreground'>{t('noCandidates')}</div>
              )}
            </div>
          ) : null}
          {offlineStageBlockedReason ? (
            <div
              data-testid='self-upgrade-offline-upload'
              aria-disabled='true'
              className='rounded-lg bg-muted/35 px-5 py-5 text-center opacity-75'
            >
              <div className='flex flex-col items-center justify-center gap-2'>
                <Upload className='size-5 text-muted-foreground' aria-hidden />
                <div className='text-xs font-medium text-muted-foreground'>
                  {t('dropHint')}
                </div>
                <div className='mt-1'>{importTrigger}</div>
              </div>
            </div>
          ) : (
            <>
            <Input
              value={targetVersion}
              onChange={(event) => setTargetVersion(event.target.value)}
              placeholder={t('targetVersionPlaceholder')}
              aria-label={t('targetVersion')}
            />
            <FileUpload
              ref={fileUploadRef}
              variant='dropzone'
              accept='.tar.gz,.gz,.tgz,.zip,application/gzip'
              resetOnSelect
              showClear={false}
              disabled={uploadBlocked}
              data-testid='self-upgrade-offline-upload'
              onFileChange={(file) => {
                if (file && !uploadBlocked) {
                  const inferred = fileVersion(file);
                  const effectiveVersion = inferred || targetVersion.trim() || undefined;
                  if (inferred) {
                    setTargetVersion(inferred);
                  }
                  void onImport(file, effectiveVersion);
                }
              }}
              dropzoneContent={
                <div className='flex flex-col items-center justify-center gap-2'>
                  <Upload className='size-5 text-muted-foreground' aria-hidden />
                  <div className='text-xs font-medium text-foreground'>
                    {t('dropHint')}
                  </div>
                  <div className='mt-1'>{importTrigger}</div>
                </div>
              }
            />
            </>
          )}
        </TabsContent>
      </Tabs>

      {(stage?.progress ?? 0) > 0 && stage?.status !== 'idle' ? (
        <div className='space-y-1.5'>
          <div className='flex items-center justify-between gap-2 text-xs text-muted-foreground'>
            <TruncatedText
              text={stage?.message || t('staging')}
              className='min-w-0 flex-1'
            />
            <span className='font-mono tabular-nums shrink-0'>
              {stage?.progress}%
            </span>
          </div>
          <Progress value={stage?.progress || 0} />
        </div>
      ) : null}

      {assets.length > 0 ? (
        <div className='divide-y-[0.5px] divide-border/70 rounded-lg bg-muted/30'>
          {assets.map((asset) => {
            const subtext = asset.message
              ? `${asset.description} · ${asset.message}`
              : asset.description;
            return (
              <div
                key={asset.id}
                className='flex items-center gap-3 px-3 py-2.5 text-sm'
              >
                <div
                  className={cn(
                    'flex size-8 shrink-0 items-center justify-center rounded-md',
                    asset.status === 'ready' && 'bg-emerald-500/10',
                    asset.status === 'loading' && 'bg-amber-500/10',
                    asset.status === 'failed' && 'bg-destructive/10',
                    asset.status !== 'ready' &&
                      asset.status !== 'loading' &&
                      asset.status !== 'failed' &&
                      'bg-muted/60',
                  )}
                >
                  {asset.status === 'ready' ? (
                    <CircleCheck className='size-4 text-emerald-600 dark:text-emerald-400' aria-hidden />
                  ) : asset.status === 'loading' ? (
                    <Loader2 className='size-4 animate-spin motion-reduce:animate-none text-amber-600 dark:text-amber-400' aria-hidden />
                  ) : asset.status === 'failed' ? (
                    <CircleX className='size-4 text-destructive' aria-hidden />
                  ) : (
                    <Package className='size-4 text-muted-foreground' aria-hidden />
                  )}
                </div>
                <div className='min-w-0 flex-1 space-y-0.5'>
                  <TruncatedText
                    text={asset.name}
                    mono
                    className='text-xs font-medium text-foreground'
                  />
                  {subtext ? (
                    <TruncatedText
                      text={subtext}
                      className='text-xs text-muted-foreground'
                    />
                  ) : null}
                </div>
                <div className='text-xs text-muted-foreground shrink-0'>
                  {assetStatusLabel(asset.status, t)}
                </div>
              </div>
            );
          })}
        </div>
      ) : null}
    </section>
  );
}
