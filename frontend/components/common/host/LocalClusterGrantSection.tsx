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

import {useEffect, useId, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {HelpPopover} from '@/components/common/layout';
import services from '@/lib/services';
import {
  DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS,
  renderHelmControlPlaneGrantCommand,
  renderKubectlApplyHeredocCommand,
  renderNamespaceGrantYAML,
} from '@/lib/k8s-rbac-templates';
import type {LocalClusterInfo} from '@/lib/services/host/types';
import layout from '@/components/common/layout/list-detail.module.css';

export interface LocalClusterGrantSectionProps {
  defaultTargetNamespace?: string;
  defaultIncludeDelete?: boolean;
  defaultIncludeAppSubmit?: boolean;
  fallbackSubjectNamespace?: string;
  fallbackSubjectServiceAccount?: string;
  compact?: boolean;
  showTitle?: boolean;
}

type GrantMode = 'helm' | 'kubectl';

export function LocalClusterGrantSection({
  defaultTargetNamespace = '',
  defaultIncludeDelete = DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS.includeDeleteRules,
  defaultIncludeAppSubmit = DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS.includeAppSubmitRules,
  fallbackSubjectNamespace = '',
  fallbackSubjectServiceAccount = '',
  compact = false,
  showTitle = true,
}: LocalClusterGrantSectionProps) {
  const t = useTranslations();
  const targetNsInputId = useId();
  const [info, setInfo] = useState<LocalClusterInfo | null>(null);
  const [mode, setMode] = useState<GrantMode>('helm');
  const [targetNs, setTargetNs] = useState(defaultTargetNamespace);
  const [targetNsTouched, setTargetNsTouched] = useState(false);
  const [includeDeleteRules, setIncludeDeleteRules] = useState<boolean>(
    defaultIncludeDelete,
  );
  const [includeSecretRules, setIncludeSecretRules] = useState<boolean>(
    DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS.includeSecretRules,
  );
  const [includeAppSubmitRules, setIncludeAppSubmitRules] = useState<boolean>(
    defaultIncludeAppSubmit,
  );

  useEffect(() => {
    if (!targetNsTouched) {
      setTargetNs(defaultTargetNamespace);
    }
  }, [defaultTargetNamespace, targetNsTouched]);

  useEffect(() => {
    setIncludeAppSubmitRules(defaultIncludeAppSubmit);
  }, [defaultIncludeAppSubmit]);

  useEffect(() => {
    let cancelled = false;
    if (typeof services.host?.getLocalClusterSafe !== 'function') {
      return;
    }
    void services.host
      .getLocalClusterSafe()
      .then((result) => {
        if (!cancelled) {
          setInfo(result);
        }
      })
      .catch(() => {
        return;
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const subjectNs =
    info?.namespace?.trim() || fallbackSubjectNamespace.trim() || '';
  const subjectSA =
    info?.service_account?.trim() || fallbackSubjectServiceAccount.trim() || '';
  if (!subjectNs || !subjectSA) {
    return null;
  }

  const effectiveTargetNs = targetNs.trim() || defaultTargetNamespace.trim() || 'seatunnel';
  const helmCommand = renderHelmControlPlaneGrantCommand({
    releaseNamespace: subjectNs,
    targetNamespaces: [...(info?.target_namespaces || []), effectiveTargetNs],
    includeDeleteRules,
    includeSecretRules,
    includeAppSubmitRules,
  });
  const yaml = renderNamespaceGrantYAML(effectiveTargetNs, subjectNs, subjectSA, {
    includeDeleteRules,
    includeSecretRules,
    includeAppSubmitRules,
  });
  const kubectlCommand = renderKubectlApplyHeredocCommand(yaml);

  const body = (
    <div className='space-y-3'>
      <div
        className='flex flex-wrap items-center gap-1.5 rounded-[var(--radius-control)] bg-muted/40 px-3 py-2 text-xs text-foreground dark:bg-muted/25'
        data-testid='local-cluster-identity'
      >
        <span className='font-medium'>
          {t('host.localClusterIdentityBadge', {ns: subjectNs, sa: subjectSA})}
        </span>
      </div>

      {!compact ? (
        <p className='text-xs text-muted-foreground'>
          {t('host.localClusterGrantDesc', {sa: subjectSA, ns: subjectNs})}
        </p>
      ) : null}

      <div
        className={
          compact
            ? 'flex flex-wrap items-center justify-between gap-2'
            : 'grid grid-cols-1 gap-x-3 gap-y-2 sm:grid-cols-2 sm:grid-flow-col sm:grid-rows-[auto_auto] sm:items-center'
        }
      >
        {!compact ? (
          <>
            <label
              htmlFor={targetNsInputId}
              className='block text-sm font-medium leading-[var(--leading-body)] text-foreground'
            >
              {t('host.localClusterGrantTargetNs')}
            </label>
            <div className='mb-1 sm:mb-0'>
              <Input
                id={targetNsInputId}
                value={targetNs}
                onChange={(e) => {
                  setTargetNsTouched(true);
                  setTargetNs(e.target.value);
                }}
                placeholder='seatunnel'
                className='font-mono text-xs'
                data-testid='local-cluster-grant-target-ns'
              />
            </div>
          </>
        ) : null}

        <span
          className={
            compact
              ? 'text-xs font-medium text-muted-foreground'
              : 'block text-sm font-medium leading-[var(--leading-body)] text-foreground'
          }
        >
          {t('host.localClusterGrantModeLabel')}
        </span>
        <div>
          <SegmentedControl
            label={t('host.localClusterGrantModeLabel')}
            value={mode}
            onValueChange={(next) => setMode(next as GrantMode)}
            options={[
              {
                value: 'helm',
                label: t('host.localClusterGrantModeHelm'),
                testId: 'local-cluster-grant-mode-helm',
              },
              {
                value: 'kubectl',
                label: t('host.localClusterGrantModeKubectl'),
                testId: 'local-cluster-grant-mode-kubectl',
              },
            ]}
          />
        </div>
      </div>

      <div className='flex flex-wrap items-center gap-x-5 gap-y-2 rounded-[var(--radius-control)] bg-muted/40 px-3 py-2.5 dark:bg-muted/25'>
        <div className='inline-flex items-center gap-1.5'>
          <Checkbox
            checked={includeDeleteRules}
            onCheckedChange={(checked) => setIncludeDeleteRules(checked === true)}
            label={t('host.k8sRbacOptDelete')}
            data-testid='local-cluster-grant-opt-delete'
          />
          <HelpPopover
            content={t('host.k8sRbacOptDeleteDesc')}
            label={t('host.k8sRbacOptDelete')}
          />
        </div>
        <div className='inline-flex items-center gap-1.5'>
          <Checkbox
            checked={includeSecretRules}
            onCheckedChange={(checked) => setIncludeSecretRules(checked === true)}
            label={t('host.k8sRbacOptSecret')}
            data-testid='local-cluster-grant-opt-secret'
          />
          <HelpPopover
            content={t('host.k8sRbacOptSecretDesc')}
            label={t('host.k8sRbacOptSecret')}
          />
        </div>
        <div className='inline-flex items-center gap-1.5'>
          <Checkbox
            checked={includeAppSubmitRules}
            onCheckedChange={(checked) =>
              setIncludeAppSubmitRules(checked === true)
            }
            label={t('host.k8sRbacOptAppSubmit')}
            data-testid='local-cluster-grant-opt-app-submit'
          />
          <HelpPopover
            content={t('host.k8sRbacOptAppSubmitDesc')}
            label={t('host.k8sRbacOptAppSubmit')}
          />
        </div>
      </div>

      {mode === 'helm' ? (
        <div className='space-y-1.5'>
          <div className='flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground'>
            <span>{t('host.localClusterGrantHelmLabel')}</span>
            <CopyButton
              value={helmCommand}
              label={t('host.localClusterGrantCopyHelm')}
              variant='plain'
              className='h-7 px-2 text-xs'
              data-testid='local-cluster-grant-copy-helm'
            />
          </div>
          <pre
            data-testid='local-cluster-grant-helm-cmd'
            className='m-0 max-h-44 overflow-auto rounded-[var(--radius-control)] bg-muted/50 px-3 py-2.5 font-mono text-[11px] leading-relaxed text-foreground dark:bg-muted/30'
          >
            {helmCommand}
          </pre>
          <p className='text-[11px] text-muted-foreground'>
            {t('host.localClusterGrantHelmHint')}
          </p>
        </div>
      ) : (
        <div className='space-y-1.5'>
          <div className='flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground'>
            <span>{t('host.localClusterGrantYamlLabel')}</span>
            <div className='flex items-center gap-1'>
              <CopyButton
                value={kubectlCommand}
                label={t('host.localClusterGrantCopyKubectl')}
                variant='plain'
                className='h-7 px-2 text-xs'
                data-testid='local-cluster-grant-copy-kubectl'
              />
              <CopyButton
                value={yaml}
                label={t('host.localClusterGrantCopyYaml')}
                variant='plain'
                className='h-7 px-2 text-xs'
                data-testid='local-cluster-grant-copy-yaml'
              />
            </div>
          </div>
          <pre
            data-testid='local-cluster-grant-yaml'
            className='m-0 max-h-56 overflow-auto rounded-[var(--radius-control)] bg-muted/50 px-3 py-2.5 font-mono text-[11px] leading-relaxed text-foreground dark:bg-muted/30'
          >
            {yaml}
          </pre>
          <p className='text-[11px] text-muted-foreground'>
            {t('host.localClusterGrantKubectlHint')}
          </p>
        </div>
      )}
    </div>
  );

  if (compact) {
    return (
      <div data-testid='local-cluster-grant-section' className='space-y-3'>
        {showTitle ? (
          <h3 className={layout.sectionTitle}>
            {t('host.localClusterGrantTitle')}
          </h3>
        ) : null}
        {body}
      </div>
    );
  }

  return (
    <section
      className={layout.detailSection}
      data-testid='local-cluster-grant-section'
    >
      {showTitle ? (
        <h3 className={layout.sectionTitle}>
          {t('host.localClusterGrantTitle')}
        </h3>
      ) : null}
      {body}
    </section>
  );
}
