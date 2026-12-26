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

import {useCallback, useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Loader2} from 'lucide-react';
import {AnimatedPlayIcon as Play} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {NumberField} from '@/components/arc/number-field/number-field';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {HelpHint} from '@/components/common/HelpHint';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import {isProduction} from '@/components/common/sync/environment';
import services from '@/lib/services';
import type {
  DiagnosticsClusterOption,
  DiagnosticsInspectionFinding,
  DiagnosticsInspectionReport,
  DiagnosticsResourceCode,
  DiagnosticsResourceParams,
  DiagnosticsTask,
} from '@/lib/services/diagnostics';
import {DiagnosticResourceSelector} from '../DiagnosticResourceSelector';
import {pruneResourceParams} from '../ResourceAdvancedFields';
import {
  formatStwRiskResourceLabels,
  getStwRiskResourceNames,
} from '../diagnostics-env-utils';
import {LOOKBACK_PRESET_MINUTES} from './inspection-utils';

export interface InspectionStartedResult {
  report: DiagnosticsInspectionReport;
  findings: DiagnosticsInspectionFinding[];
  task: DiagnosticsTask | null;
}

export interface StartInspectionDialogProps {
  clusterId?: number;
  clusterOption?: DiagnosticsClusterOption | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onStarted: (result: InspectionStartedResult) => void;
}

export function StartInspectionDialog({
  clusterId,
  clusterOption,
  open,
  onOpenChange,
  onStarted,
}: StartInspectionDialogProps) {
  const t = useTranslations('diagnosticsCenter.inspections');
  const tasksT = useTranslations('diagnosticsCenter.tasks');
  const commonT = useTranslations('common');
  const [lookbackMinutes, setLookbackMinutes] = useState(30);
  const [errorThreshold, setErrorThreshold] = useState(1);
  const [resources, setResources] = useState<DiagnosticsResourceCode[]>([]);
  const [resourceParams, setResourceParams] =
    useState<DiagnosticsResourceParams>({});
  const [submitting, setSubmitting] = useState(false);
  const [prodConfirmOpen, setProdConfirmOpen] = useState(false);
  const [prodStwAck, setProdStwAck] = useState(false);

  const isProdTarget = isProduction(clusterOption);
  const stwRiskResources = useMemo(
    () =>
      getStwRiskResourceNames(resources, {
        withThreadDump: Boolean(resourceParams.with_thread_dump),
      }),
    [resourceParams.with_thread_dump, resources],
  );
  const stwRiskResourceText = useMemo(
    () =>
      formatStwRiskResourceLabels(stwRiskResources, {
        thread_dump: tasksT('includeThreadDump'),
        jvm_dump: tasksT('includeJVMDump'),
      }),
    [stwRiskResources, tasksT],
  );
  const needsProdStwConfirm = isProdTarget && stwRiskResources.length > 0;
  const clusterDisplayName =
    clusterOption?.cluster_name || (clusterId ? `#${clusterId}` : '-');
  const submitDisabledReason = !clusterId
    ? t('selectClusterFirst')
    : resources.length === 0
      ? t('resourceRequired')
      : undefined;

  useEffect(() => {
    if (!open) {
      setLookbackMinutes(30);
      setErrorThreshold(1);
      setResources([]);
      setResourceParams({});
      setProdConfirmOpen(false);
      setProdStwAck(false);
      return;
    }
    setResources([]);
    setResourceParams({});
    setProdConfirmOpen(false);
    setProdStwAck(false);
  }, [clusterId, open]);

  const executeStart = useCallback(async () => {
    if (!clusterId || submitting) {
      return;
    }
    if (lookbackMinutes < 5 || lookbackMinutes > 1440) {
      toast.error(t('lookbackRangeError'));
      return;
    }
    if (errorThreshold < 1 || errorThreshold > 1000) {
      toast.error(t('errorThresholdRangeError'));
      return;
    }
    if (resources.length === 0) {
      toast.error(t('resourceRequired'));
      return;
    }
    setProdConfirmOpen(false);
    setSubmitting(true);
    try {
      const result = await services.diagnostics.startInspectionSafe({
        cluster_id: clusterId,
        trigger_source: 'diagnostics_workspace',
        lookback_minutes: lookbackMinutes,
        error_threshold: errorThreshold,
      });
      if (!result.success || !result.data?.report) {
        toast.error(result.error || t('startError'));
        return;
      }
      const report = result.data.report;
      const taskResult = await services.diagnostics.createTaskSafe({
        cluster_id: clusterId,
        trigger_source: 'inspection_finding',
        source_ref: {inspection_report_id: report.id},
        node_scope: 'all',
        options: {
          include_thread_dump: resources.includes('thread_dump'),
          include_jvm_dump: resources.includes('jvm_dump'),
          jvm_dump_min_free_mb: 2048,
          selected_resources: resources,
          resource_params: pruneResourceParams(resources, resourceParams),
        },
        lookback_minutes: lookbackMinutes,
        auto_start: true,
      });
      if (!taskResult.success) {
        toast.warning(
          t('resourceTaskError', {error: taskResult.error || t('startError')}),
        );
      } else {
        toast.success(t('startSuccess'));
      }
      onOpenChange(false);
      onStarted({
        report,
        findings: result.data.findings || [],
        task: taskResult.data ?? null,
      });
    } finally {
      setSubmitting(false);
    }
  }, [
    clusterId,
    errorThreshold,
    lookbackMinutes,
    onOpenChange,
    onStarted,
    resourceParams,
    resources,
    submitting,
    t,
  ]);

  const handleStart = useCallback(() => {
    if (!clusterId || submitting) {
      return;
    }
    if (lookbackMinutes < 5 || lookbackMinutes > 1440) {
      toast.error(t('lookbackRangeError'));
      return;
    }
    if (errorThreshold < 1 || errorThreshold > 1000) {
      toast.error(t('errorThresholdRangeError'));
      return;
    }
    if (resources.length === 0) {
      toast.error(t('resourceRequired'));
      return;
    }
    if (needsProdStwConfirm) {
      setProdStwAck(false);
      setProdConfirmOpen(true);
      return;
    }
    void executeStart();
  }, [
    clusterId,
    errorThreshold,
    executeStart,
    lookbackMinutes,
    needsProdStwConfirm,
    resources.length,
    submitting,
    t,
  ]);

  const submitButton = (
    <Button
      type='button'
      size='sm'
      onClick={handleStart}
      disabled={!clusterId || submitting || resources.length === 0}
      data-testid='inspection-start-submit'
    >
      {submitting ? (
        <Loader2 className='size-3.5 animate-spin' aria-hidden />
      ) : (
        <Play className='size-3.5 fill-current' aria-hidden />
      )}
      {t('startInspection')}
    </Button>
  );

  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent
          title={
            <span className='inline-flex flex-wrap items-center gap-2'>
              <span>{t('startInspection')}</span>
              {clusterOption || clusterId ? (
                <EnvironmentBadge environment={clusterOption?.environment} />
              ) : null}
            </span>
          }
          description={
            clusterOption || clusterId ? clusterDisplayName : undefined
          }
          className='w-[min(calc(100vw-2rem),680px)]!'
          bodyClassName='max-h-[min(70dvh,560px)] overflow-y-auto'
        >
          <div className='space-y-4 text-sm'>
            <NumberField
              label={t('lookbackField')}
              labelAddon={
                <HelpPopover
                  label={t('lookbackField')}
                  content={t('lookbackHint')}
                  data-testid='inspection-lookback-hint'
                />
              }
              value={lookbackMinutes}
              onValueChange={setLookbackMinutes}
              min={5}
              max={1440}
              step={5}
              suffix={t('minutesSuffix')}
              disabled={submitting}
            />
            <SegmentedControl
              label={t('lookbackPresetLabel')}
              value={
                LOOKBACK_PRESET_MINUTES.includes(
                  lookbackMinutes as (typeof LOOKBACK_PRESET_MINUTES)[number],
                )
                  ? String(lookbackMinutes)
                  : ''
              }
              onValueChange={(v) => setLookbackMinutes(Number(v))}
              options={LOOKBACK_PRESET_MINUTES.map((minutes) => ({
                value: String(minutes),
                label:
                  minutes >= 60
                    ? t('presetHours', {count: minutes / 60})
                    : t('presetMinutes', {count: minutes}),
              }))}
            />
            <NumberField
              label={t('errorThresholdLabel')}
              labelAddon={
                <HelpHint
                  label={t('errorThresholdLabel')}
                  content={t('errorThresholdTip')}
                  data-testid='inspection-error-threshold-hint'
                />
              }
              value={errorThreshold}
              onValueChange={setErrorThreshold}
              min={1}
              max={1000}
              disabled={submitting}
            />
            <div className='space-y-2 border-t border-border/70 pt-4'>
              <div className='text-xs font-medium text-foreground'>
                {t('resourcesLabel')}
              </div>
              <DiagnosticResourceSelector
                selectedResources={resources}
                onChange={setResources}
                resourceParams={resourceParams}
                onResourceParamsChange={setResourceParams}
                clusterOption={clusterOption}
                disabled={submitting}
              />
            </div>
            {needsProdStwConfirm ? (
              <div
                role='alert'
                className='rounded-lg border border-rose-300/80 bg-rose-50/70 px-3 py-2 text-xs text-rose-800 dark:border-rose-800/70 dark:bg-rose-950/30 dark:text-rose-200'
                data-testid='inspection-prod-stw-warning'
              >
                {t('prodStwConfirmDesc', {
                  cluster: clusterDisplayName,
                  resources: stwRiskResourceText,
                })}
              </div>
            ) : null}
          </div>
          <div className='mt-5 flex items-center justify-end gap-2 border-t border-border/70 pt-4'>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={() => onOpenChange(false)}
            >
              {commonT('cancel')}
            </Button>
            {submitDisabledReason ? (
              <DisabledReasonTooltip reason={submitDisabledReason}>
                <span className='inline-flex' tabIndex={0}>
                  {submitButton}
                </span>
              </DisabledReasonTooltip>
            ) : (
              submitButton
            )}
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={prodConfirmOpen}
        onOpenChange={(next) => {
          setProdConfirmOpen(next);
          if (!next) {
            setProdStwAck(false);
          }
        }}
        title={t('prodStwConfirmTitle')}
        description={t('prodStwConfirmDesc', {
          cluster: clusterDisplayName,
          resources: stwRiskResourceText,
        })}
        cancelLabel={commonT('cancel')}
        confirmLabel={t('startInspection')}
        confirmVariant='danger'
        loading={submitting}
        disabled={!prodStwAck}
        dialogTestId='prod-stw-confirm-dialog'
        confirmTestId='prod-stw-confirm-action'
        onConfirm={() => void executeStart()}
      >
        <Checkbox
          id='inspection-prod-stw-ack'
          label={t('prodStwAckLabel')}
          checked={prodStwAck}
          onCheckedChange={(checked) => setProdStwAck(checked === true)}
          data-testid='prod-stw-ack-checkbox'
        />
      </ConfirmDialog>
    </>
  );
}
