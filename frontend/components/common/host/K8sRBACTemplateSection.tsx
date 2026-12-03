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
import {ChevronRight} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Input} from '@/components/arc/input/input';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {CollapsiblePanel, HelpPopover} from '@/components/common/layout';
import {cn} from '@/lib/utils';
import {type K8sAuthMode} from '@/lib/services/host/types';
import {
  DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS,
  DEFAULT_STX_MANAGER_SA,
  renderControlPlaneK8sRbacYaml,
  renderK8sGenerateKubeconfigCommand,
  renderK8sTokenCommand,
  renderKubectlApplyHeredocCommand,
} from '@/lib/k8s-rbac-templates';

interface K8sRBACTemplateSectionProps {
  namespace: string;
  authMode?: K8sAuthMode;
  defaultOpen?: boolean;
  collapsible?: boolean;
}

const CONTEXT_CHECK_CMD = 'kubectl config current-context';

export function K8sRBACTemplateSection({
  namespace,
  authMode = 'kubeconfig',
  defaultOpen = false,
  collapsible = true,
}: K8sRBACTemplateSectionProps) {
  const t = useTranslations();
  const managerSaInputId = useId();
  const [open, setOpen] = useState(defaultOpen);
  const [managerSA, setManagerSA] = useState(DEFAULT_STX_MANAGER_SA);
  const [includeDeleteRules, setIncludeDeleteRules] = useState<boolean>(
    DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS.includeDeleteRules,
  );
  const [includeSecretRules, setIncludeSecretRules] = useState<boolean>(
    DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS.includeSecretRules,
  );
  const [includeAppSubmitRules, setIncludeAppSubmitRules] = useState<boolean>(
    DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS.includeAppSubmitRules,
  );

  useEffect(() => {
    setOpen(defaultOpen);
  }, [defaultOpen]);

  const effectiveNs = namespace.trim() || 'seatunnel';
  const effectiveManagerSA = managerSA.trim() || DEFAULT_STX_MANAGER_SA;
  const yaml = renderControlPlaneK8sRbacYaml(effectiveNs, effectiveManagerSA, {
    includeDeleteRules,
    includeSecretRules,
    includeAppSubmitRules,
  });
  const tokenCommand = renderK8sTokenCommand(effectiveNs, effectiveManagerSA);
  const kubeconfigCommand = renderK8sGenerateKubeconfigCommand(
    effectiveNs,
    effectiveManagerSA,
  );
  const applyHeredocCommand = renderKubectlApplyHeredocCommand(yaml);
  const isExpanded = !collapsible || open;

  return (
    <div className={collapsible ? 'border-t-[0.5px] border-border/80 pt-3.5' : ''}>
      {collapsible ? (
        <button
          type='button'
          className='inline-flex items-center gap-1.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground'
          onClick={() => setOpen((prev) => !prev)}
          aria-expanded={open}
          data-testid='k8s-rbac-template-toggle'
        >
          <ChevronRight
            className={cn(
              'size-3.5 transition-transform duration-150',
              open && 'rotate-90',
            )}
            aria-hidden
          />
          {t('host.k8sRbacTemplateTitle')}
        </button>
      ) : null}

      <CollapsiblePanel
        open={isExpanded}
        className={collapsible ? 'mt-3 space-y-3' : 'space-y-3'}
      >
        <div
          className='space-y-3'
          data-testid='k8s-rbac-template-panel'
        >
          <p
            className='text-xs text-muted-foreground'
            data-testid='k8s-rbac-template-scope-note'
          >
            {t('host.k8sRbacTemplateMinimalDesc')}
          </p>
          <div className='grid grid-cols-1 gap-x-3 gap-y-2 sm:grid-cols-2 sm:grid-flow-col sm:grid-rows-[auto_auto] sm:items-center'>
            <label
              htmlFor={managerSaInputId}
              className='block text-sm font-medium leading-[var(--leading-body)] text-foreground'
            >
              {t('host.k8sRbacTemplateManagerSa')}
            </label>
            <div className='mb-1 sm:mb-0'>
              <Input
                id={managerSaInputId}
                value={managerSA}
                onChange={(e) => setManagerSA(e.target.value)}
                placeholder={DEFAULT_STX_MANAGER_SA}
                className='font-mono text-xs'
                data-testid='k8s-rbac-template-manager-sa'
              />
            </div>
            <span className='block text-sm font-medium leading-[var(--leading-body)] text-foreground'>
              {t('host.k8sRbacContextConfirmLabel')}
            </span>
            <div className='flex min-h-[var(--control-height-md)] items-center justify-between gap-2 rounded-[var(--radius-control)] bg-muted/40 pl-3 pr-1 text-xs dark:bg-muted/25'>
              <code className='min-w-0 truncate font-mono text-foreground'>
                {CONTEXT_CHECK_CMD}
              </code>
              <CopyButton
                value={CONTEXT_CHECK_CMD}
                label={t('common.copy')}
                variant='plain'
                size='md'
                className='shrink-0'
              />
            </div>
          </div>

          <div className='flex flex-wrap items-center gap-x-5 gap-y-2 rounded-[var(--radius-control)] bg-muted/40 px-3 py-2.5 dark:bg-muted/25'>
            <div className='inline-flex items-center gap-1.5'>
              <Checkbox
                checked={includeDeleteRules}
                onCheckedChange={(checked) => setIncludeDeleteRules(checked === true)}
                label={t('host.k8sRbacOptDelete')}
                data-testid='k8s-rbac-opt-delete'
              />
              <HelpPopover
                content={t('host.k8sRbacOptDeleteDesc')}
                label={t('host.k8sRbacOptDelete')}
                data-testid='k8s-rbac-opt-delete-help'
              />
            </div>
            <div className='inline-flex items-center gap-1.5'>
              <Checkbox
                checked={includeSecretRules}
                onCheckedChange={(checked) => setIncludeSecretRules(checked === true)}
                label={t('host.k8sRbacOptSecret')}
                data-testid='k8s-rbac-opt-secret'
              />
              <HelpPopover
                content={t('host.k8sRbacOptSecretDesc')}
                label={t('host.k8sRbacOptSecret')}
                data-testid='k8s-rbac-opt-secret-help'
              />
            </div>
            <div className='inline-flex items-center gap-1.5'>
              <Checkbox
                checked={includeAppSubmitRules}
                onCheckedChange={(checked) => setIncludeAppSubmitRules(checked === true)}
                label={t('host.k8sRbacOptAppSubmit')}
                data-testid='k8s-rbac-opt-app-submit'
              />
              <HelpPopover
                content={t('host.k8sRbacOptAppSubmitDesc')}
                label={t('host.k8sRbacOptAppSubmit')}
                data-testid='k8s-rbac-opt-app-submit-help'
              />
            </div>
          </div>

          <div className='space-y-1.5'>
            <div className='flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground'>
              <span>{t('host.k8sRbacTemplateYamlLabel')}</span>
              <div className='flex items-center gap-1'>
                <CopyButton
                  value={applyHeredocCommand}
                  label={t('host.k8sRbacTemplateCopyApplyCmd')}
                  variant='plain'
                  className='h-7 px-2 text-xs'
                  data-testid='k8s-rbac-template-copy-apply'
                />
                <CopyButton
                  value={yaml}
                  label={t('host.k8sRbacTemplateCopyYaml')}
                  variant='plain'
                  className='h-7 px-2 text-xs'
                  data-testid='k8s-rbac-template-copy-yaml'
                />
              </div>
            </div>
            <pre
              data-testid='k8s-rbac-template-yaml'
              className='m-0 max-h-48 overflow-auto rounded-[var(--radius-control)] bg-muted/50 px-3 py-2.5 font-mono text-[11px] leading-relaxed text-foreground dark:bg-muted/30'
            >
              {yaml}
            </pre>
          </div>

          {authMode === 'kubeconfig' ? (
            <div className='space-y-1.5'>
              <div className='flex items-center justify-between gap-2 text-xs text-muted-foreground'>
                <span>
                  {t('host.k8sRbacTemplateKubeconfigLabel', {
                    sa: effectiveManagerSA,
                  })}
                </span>
                <CopyButton
                  value={kubeconfigCommand}
                  label={t('common.copy')}
                  variant='plain'
                  className='h-7 px-2 text-xs'
                />
              </div>
              <pre
                data-testid='k8s-rbac-template-kubeconfig-cmd'
                className='m-0 max-h-40 overflow-auto rounded-[var(--radius-control)] bg-muted/50 px-3 py-2 font-mono text-[11px] leading-relaxed text-foreground dark:bg-muted/30'
              >
                {kubeconfigCommand}
              </pre>
              <p className='text-[11px] text-muted-foreground'>
                {t('host.k8sRbacTemplateKubeconfigHint')}
              </p>
            </div>
          ) : (
            <div className='space-y-1.5'>
              <div className='flex items-center justify-between gap-2 text-xs text-muted-foreground'>
                <span>
                  {t('host.k8sRbacTemplateTokenLabel', {
                    sa: effectiveManagerSA,
                  })}
                </span>
                <CopyButton
                  value={tokenCommand}
                  label={t('common.copy')}
                  variant='plain'
                  className='h-7 px-2 text-xs'
                />
              </div>
              <pre
                data-testid='k8s-rbac-template-token'
                className='m-0 overflow-x-auto rounded-[var(--radius-control)] bg-muted/50 px-3 py-2 font-mono text-[11px] text-foreground dark:bg-muted/30'
              >
                {tokenCommand}
              </pre>
              <p className='text-[11px] text-muted-foreground'>
                {t('host.k8sRbacTemplateTokenHint')}
              </p>
            </div>
          )}
        </div>
      </CollapsiblePanel>
    </div>
  );
}
