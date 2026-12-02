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
import {HelpPopover} from '@/components/common/layout';
import services from '@/lib/services';
import {
  DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS,
  renderNamespaceGrantYAML,
} from '@/lib/k8s-rbac-templates';
import type {LocalClusterInfo} from '@/lib/services/host/types';
import layout from '@/components/common/layout/list-detail.module.css';

export function LocalClusterGrantSection() {
  const t = useTranslations();
  const targetNsInputId = useId();
  const [info, setInfo] = useState<LocalClusterInfo | null>(null);
  const [targetNs, setTargetNs] = useState('');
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
    let cancelled = false;
    void services.host
      .getLocalClusterSafe()
      .then((result) => {
        if (!cancelled) {
          setInfo(result);
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  const subjectNs = info?.namespace?.trim() || '';
  const subjectSA = info?.service_account?.trim() || '';
  if (!subjectNs || !subjectSA) {
    return null;
  }

  const yaml = renderNamespaceGrantYAML(targetNs, subjectNs, subjectSA, {
    includeDeleteRules,
    includeSecretRules,
    includeAppSubmitRules,
  });
  const kubectlCommand = `kubectl apply -f - <<'EOF'\n${yaml}EOF`;

  return (
    <section
      className={layout.detailSection}
      data-testid='local-cluster-grant-section'
    >
      <h3 className={layout.sectionTitle}>
        {t('host.localClusterGrantTitle')}
      </h3>
      <div className='space-y-3'>
        <p className='text-xs text-muted-foreground'>
          {t('host.localClusterGrantDesc', {sa: subjectSA, ns: subjectNs})}
        </p>
        <div className='space-y-1.5'>
          <label
            htmlFor={targetNsInputId}
            className='block text-sm font-medium leading-[var(--leading-body)] text-foreground'
          >
            {t('host.localClusterGrantTargetNs')}
          </label>
          <Input
            id={targetNsInputId}
            value={targetNs}
            onChange={(e) => setTargetNs(e.target.value)}
            placeholder='seatunnel'
            className='font-mono text-xs'
            data-testid='local-cluster-grant-target-ns'
          />
        </div>
        <div className='flex flex-wrap items-center gap-x-5 gap-y-2 rounded-[var(--radius-control)] bg-muted/40 px-3 py-2.5 dark:bg-muted/25'>
          <div className='inline-flex items-center gap-1.5'>
            <Checkbox
              checked={includeDeleteRules}
              onCheckedChange={(checked) =>
                setIncludeDeleteRules(checked === true)
              }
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
              onCheckedChange={(checked) =>
                setIncludeSecretRules(checked === true)
              }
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
        <div className='space-y-1.5'>
          <div className='flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground'>
            <span>{t('host.localClusterGrantYamlLabel')}</span>
            <div className='flex items-center gap-1'>
              <CopyButton
                value={yaml}
                label={t('host.localClusterGrantCopyYaml')}
                variant='plain'
                className='h-7 px-2 text-xs'
                data-testid='local-cluster-grant-copy-yaml'
              />
              <CopyButton
                value={kubectlCommand}
                label={t('host.localClusterGrantCopyKubectl')}
                variant='plain'
                className='h-7 px-2 text-xs'
                data-testid='local-cluster-grant-copy-kubectl'
              />
            </div>
          </div>
          <pre
            data-testid='local-cluster-grant-yaml'
            className='m-0 max-h-48 overflow-auto rounded-[var(--radius-control)] bg-muted/50 px-3 py-2.5 font-mono text-[11px] leading-relaxed text-foreground dark:bg-muted/30'
          >
            {yaml}
          </pre>
        </div>
      </div>
    </section>
  );
}
