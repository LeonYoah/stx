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

import {useEffect, useState} from 'react';
import type {SyncJobSummary} from '@/lib/services/sync';
import {JobDetailDialog} from '../job-detail/JobDetailDialog';
import type {JobDetailTab} from '../job-detail/types';
import {ConsolePanel, ExpandedJobLogsDialog} from '../ConsolePanel';
import {CheckpointWorkspacePanel} from '../CheckpointPanels';
import type {LogFilterMode} from '../sync-studio-utils';
import type {JobActorContext, JobRowAction} from './types';
import {useJobLogs} from './use-job-logs';
import {useJobCheckpoint} from './use-job-checkpoint';
import {useJobDetail} from './use-job-detail';

const JOB_DETAIL_POLL_MS = 5000;

export interface JobDetailHostProps {
  job: SyncJobSummary | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  tab: JobDetailTab;
  onTabChange: (tab: JobDetailTab) => void;
  actor: JobActorContext;
  onAction: (action: JobRowAction, job: SyncJobSummary) => void;
  monacoTheme: string;
}

export function JobDetailHost({
  job,
  open,
  onOpenChange,
  tab,
  onTabChange,
  actor,
  onAction,
  monacoTheme,
}: JobDetailHostProps) {
  const [selectedRun, setSelectedRun] = useState<SyncJobSummary | null>(null);
  useEffect(() => {
    setSelectedRun(null);
  }, [job?.id, open]);
  const liveJob = useJobDetail({job: selectedRun ?? job, enabled: open, activePollMs: JOB_DETAIL_POLL_MS});
  const jobId = liveJob?.id ?? null;

  const [logFilterMode, setLogFilterMode] = useState<LogFilterMode>('all');
  const [logKeyword, setLogKeyword] = useState('');
  const [logRole, setLogRole] = useState<'master' | 'worker'>('master');
  const [logPod, setLogPod] = useState('');
  const [logsDialogOpen, setLogsDialogOpen] = useState(false);

  useEffect(() => {
    setLogRole('master');
    setLogPod('');
    setLogKeyword('');
    setLogsDialogOpen(false);
  }, [jobId]);

  useEffect(() => {
    if (!open) {
      setLogsDialogOpen(false);
    }
  }, [open]);

  const isK8sAppJob =
    ((liveJob?.submit_spec ?? {}) as Record<string, unknown>)[
      'execution_backend'
    ] === 'kubernetes_application';

  const logsEnabled = open && tab === 'logs';
  const checkpointEnabled = open && tab === 'checkpoint';

  const logs = useJobLogs({
    jobId,
    enabled: logsEnabled,
    keyword: logKeyword,
    level: logFilterMode,
    role: isK8sAppJob ? logRole : undefined,
    pod: isK8sAppJob && logPod ? logPod : undefined,
  });

  const expandedLogs = useJobLogs({
    jobId,
    enabled: open && logsDialogOpen,
    keyword: logKeyword,
    level: logFilterMode,
    role: isK8sAppJob ? logRole : undefined,
    pod: isK8sAppJob && logPod ? logPod : undefined,
    expanded: true,
  });

  const checkpoint = useJobCheckpoint({job: liveJob, enabled: checkpointEnabled});

  const expandedResult = expandedLogs.result ?? logs.result;
  const expandedLoading = expandedLogs.result
    ? expandedLogs.loading
    : expandedLogs.loading || logs.loading;
  const expandedTailLines = expandedLogs.result
    ? expandedLogs.tailLines
    : logs.tailLines;
  const expandedHasMoreLogs = expandedLogs.result
    ? expandedLogs.hasMoreLogs
    : logs.hasMoreLogs;
  const expandedLoadingEarlier = expandedLogs.result
    ? expandedLogs.loadingEarlier
    : logs.loadingEarlier;
  const handleExpandedLoadEarlier = expandedLogs.result
    ? expandedLogs.loadEarlierLogs
    : logs.loadEarlierLogs;
  const handleExpandedTailLinesChange = expandedLogs.result
    ? expandedLogs.setTailLinesWindow
    : logs.setTailLinesWindow;

  return (
    <>
      <JobDetailDialog
        key={jobId}
        job={liveJob}
        onSelectRun={setSelectedRun}
        open={open}
        onOpenChange={onOpenChange}
        tab={tab}
        onTabChange={onTabChange}
        actionContext={actor}
        onRecover={() => {
          if (liveJob) {
            onAction('recover', liveJob);
          }
        }}
        onForceStop={(job) => onAction('forceStop', job)}
        showOpenInWorkbench
        onCancel={() => {
          if (liveJob) {
            onAction('stop', liveJob);
          }
        }}
        onSavepointStop={() => {
          if (liveJob) {
            onAction('savepointStop', liveJob);
          }
        }}
        monacoTheme={monacoTheme}
        logsSlot={
          <ConsolePanel
            job={liveJob}
            logsResult={logs.result}
            loading={logs.loading}
            filterMode={logFilterMode}
            onFilterChange={setLogFilterMode}
            logRole={logRole}
            onLogRoleChange={setLogRole}
            logPod={logPod}
            onLogPodChange={setLogPod}
            tailLines={logs.tailLines}
            onTailLinesChange={logs.setTailLinesWindow}
            hasMoreLogs={logs.hasMoreLogs}
            loadingEarlier={logs.loadingEarlier}
            onLoadEarlier={logs.loadEarlierLogs}
            onOpenK8sEvents={() => onTabChange('k8s-events')}
            onExpand={() => setLogsDialogOpen(true)}
          />
        }
        checkpointSlot={
          <CheckpointWorkspacePanel
            job={liveJob}
            checkpointSnapshot={checkpoint.snapshot}
            loading={checkpoint.loading}
            checkpointFiles={checkpoint.files}
            checkpointFilesLoading={checkpoint.filesLoading}
            onRefresh={checkpoint.reload}
          />
        }
      />
      <ExpandedJobLogsDialog
        open={open && logsDialogOpen}
        onOpenChange={setLogsDialogOpen}
        job={liveJob}
        logsResult={expandedResult}
        loading={expandedLoading}
        filterMode={logFilterMode}
        onFilterChange={setLogFilterMode}
        keyword={logKeyword}
        onKeywordChange={setLogKeyword}
        logRole={logRole}
        onLogRoleChange={setLogRole}
        logPod={logPod}
        onLogPodChange={setLogPod}
        tailLines={expandedTailLines}
        onTailLinesChange={handleExpandedTailLinesChange}
        hasMoreLogs={expandedHasMoreLogs}
        loadingEarlier={expandedLoadingEarlier}
        onLoadEarlier={handleExpandedLoadEarlier}
        onOpenK8sEvents={() => onTabChange('k8s-events')}
      />
    </>
  );
}
