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

import {useCallback, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Select} from '@/components/arc/select/select';
import type {HostInfo} from '@/lib/services/host/types';
import {
  EnvironmentBadge,
  environmentLabelKey,
  normalizeEnvironment,
  variableEnvironments,
} from '../cluster/ClusterEnvironment';
import {isProduction} from '../sync/environment';

type Target = Pick<HostInfo, 'id' | 'name' | 'environment'>;

export function inferredEnvironment(hosts: (Target | undefined)[]) {
  const env = normalizeEnvironment(hosts[0]?.environment);
  return env && hosts.every((h) => normalizeEnvironment(h?.environment) === env)
    ? env
    : '';
}

export function HostEnvironmentFilter({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  const t = useTranslations('workbenchStudio');
  return (
    <Select
      label={t('hostEnvironment')}
      value={value}
      onValueChange={onChange}
      options={[
        {value: 'all', label: t('allHostEnvironments')},
        ...[...variableEnvironments]
          .reverse()
          .map((env) => ({value: env, label: t(environmentLabelKey(env))})),
        {value: 'none', label: t('unsetEnv')},
      ]}
    />
  );
}

export function useHostFilter() {
  const [filter, setFilter] = useState('all');
  const reset = useCallback(() => setFilter('all'), []);
  const t = useTranslations('workbenchStudio');
  const matches = (host: Target) =>
    filter === 'all' ||
    filter === (normalizeEnvironment(host.environment) || 'none');
  function select(
    hosts: HostInfo[],
    id: number,
    format: (host: HostInfo) => string,
  ) {
    const label = (host: HostInfo) =>
      `${t(environmentLabelKey(host.environment))} · ${format(host)}`;
    const current = hosts.find((host) => host.id === id);
    return {
      displayValue: current ? label(current) : undefined,
      options: hosts
        .filter(matches)
        .map((host) => ({value: String(host.id), label: label(host)})),
    };
  }
  return {
    control: <HostEnvironmentFilter value={filter} onChange={setFilter} />,
    matches,
    select,
    reset,
    empty: (
      <p className='px-3 py-2 text-center text-sm text-muted-foreground'>
        {t('noHostsInEnvironment')}
      </p>
    ),
  };
}

export function HostEnvironmentSummary({
  hosts,
  environment,
  badge = false,
}: {
  hosts: Target[];
  environment?: string;
  badge?: boolean;
}) {
  const t = useTranslations('workbenchStudio');
  const normCluster = normalizeEnvironment(environment);
  const formatHost = (h: Target) =>
    `${h.name} (${t(environmentLabelKey(h.environment))})`;

  const mismatched = normCluster
    ? hosts.filter((h) => {
        const normHost = normalizeEnvironment(h.environment);
        return Boolean(normHost) && normHost !== normCluster;
      })
    : [];

  const distinctHostEnvs = new Set(
    hosts.map((h) => normalizeEnvironment(h.environment)).filter(Boolean),
  );
  const crossHostMixed = !normCluster && distinctHostEnvs.size > 1;

  const unsetInProd =
    normCluster === 'prod'
      ? hosts.filter((h) => !normalizeEnvironment(h.environment))
      : [];

  return (
    <>
      {badge && hosts[0] ? (
        <EnvironmentBadge environment={hosts[0].environment} />
      ) : null}
      {mismatched.length ? (
        <p
          role='alert'
          className='max-h-28 overflow-y-auto text-sm font-medium text-amber-700 [overflow-wrap:anywhere] dark:text-amber-400'
        >
          {t('mixedEnvironments', {
            hosts: mismatched.map(formatHost).join(', '),
          })}
        </p>
      ) : null}
      {crossHostMixed ? (
        <p
          role='alert'
          className='max-h-28 overflow-y-auto text-sm font-medium text-amber-700 [overflow-wrap:anywhere] dark:text-amber-400'
        >
          {t('mixedHostEnvironments', {
            hosts: hosts
              .filter((h) => normalizeEnvironment(h.environment))
              .map(formatHost)
              .join(', '),
          })}
        </p>
      ) : null}
      {unsetInProd.length ? (
        <p
          role='alert'
          className='max-h-28 overflow-y-auto text-sm font-medium text-amber-700 [overflow-wrap:anywhere] dark:text-amber-400'
        >
          {t('unsetHostsInProdCluster', {
            hosts: unsetInProd.map((h) => h.name).join(', '),
          })}
        </p>
      ) : null}
    </>
  );
}

export function ProductionTLSWarning({
  environment,
  skip,
}: {
  environment?: string;
  skip?: boolean;
}) {
  const t = useTranslations('workbenchStudio');
  return skip && isProduction({environment}) ? (
    <p role='status' className='text-xs text-amber-600 dark:text-amber-400'>
      {t('prodSkipTLS')}
    </p>
  ) : null;
}

export function ProductionHosts({hosts}: {hosts: Target[]}) {
  const t = useTranslations('workbenchStudio');
  const targets = new Map(
    hosts
      .filter((h) => isProduction(h))
      .map((h) => [h.id, `${h.name} (#${h.id})`]),
  );
  if (!targets.size) {
    return null;
  }
  const names = [...targets.values()].join(', ');
  return (
    <span
      role='alert'
      className='block max-h-32 overflow-y-auto text-sm font-medium text-destructive [overflow-wrap:anywhere]'
    >
      {t('productionHosts', {hosts: names})}
    </span>
  );
}

export function ProductionNodes({
  nodes,
}: {
  nodes: {host_id: number; host_name: string; host_environment?: string}[];
}) {
  return (
    <ProductionHosts
      hosts={nodes.map((n) => ({
        id: n.host_id,
        name: n.host_name,
        environment: n.host_environment,
      }))}
    />
  );
}

export function ClusterProductionHosts({
  hosts,
}: {
  hosts?: Pick<Target, 'name' | 'id'>[];
}) {
  return (
    <ProductionHosts
      hosts={(hosts ?? []).map((h) => ({...h, environment: 'prod'}))}
    />
  );
}
