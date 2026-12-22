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

import {ChevronRight} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {Badge} from '@/components/arc/badge/badge';
import {Button} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import type {ConfigCheck} from '@/lib/services/discovery/discovery.service';

function Snippet({value, command = false}: {value: string; command?: boolean}) {
  const tRoot = useTranslations();
  return (
    <div className='min-w-0 py-1'>
      <div className='flex flex-wrap items-center justify-between gap-1'>
        <span className='text-xs font-medium'>
          {tRoot(command ? 'configCheck.command' : 'configCheck.snippet')}
        </span>
        <CopyButton iconOnly value={value} label={tRoot('common.copy')} />
      </div>
      <pre
        dir='ltr'
        className='mt-1 max-h-56 max-w-full overflow-auto rounded-md bg-muted p-2 font-mono text-xs leading-5 text-foreground'
      >
        {value.trimEnd()}
      </pre>
    </div>
  );
}

type CheckRow = {label: string; checks?: ConfigCheck[]};

export function ConfigChecks({
  rows,
  kubernetes = false,
}: {
  rows: CheckRow[];
  kubernetes?: boolean;
}) {
  const t = useTranslations('configCheck');
  const incomplete =
    !rows.length ||
    rows.some(
      (row) =>
        row.checks?.length !== 2 ||
        !row.checks.some((c) => c.config_file === 'seatunnel.yaml'),
    );
  const problems = rows.flatMap((row) =>
    (row.checks ?? [])
      .filter((check) => check.status !== 'ok')
      .map((check) => ({...check, label: row.label})),
  );
  if (!incomplete && problems.length === 0) {
    return (
      <Badge tone='success' size='sm' dot>
        {t('passed')}
      </Badge>
    );
  }
  return (
    <details
      className='group/check my-1 min-w-0 cursor-auto text-xs text-foreground'
      onClick={(event) => event.stopPropagation()}
    >
      <summary className='flex w-fit cursor-pointer list-none items-center gap-1 rounded-sm focus-visible:outline-2'>
        <Badge tone='warning' size='sm' dot>
          {t(problems.length ? 'review' : 'unchecked')}
        </Badge>
        <ChevronRight
          aria-hidden
          className='size-3.5 group-open/check:rotate-90'
        />
      </summary>
      <div className='mt-2 space-y-2 leading-5 [overflow-wrap:anywhere]'>
        <p className='text-muted-foreground'>
          {t(kubernetes ? 'readOnly' : 'continue')}
        </p>
        {incomplete && <p>{t(kubernetes ? 'k8sUnknown' : 'legacy')}</p>}
        {problems.map((check, index) => (
          <section
            key={index}
            className='min-w-0 border-t-[0.5px] border-border/80 pt-2'
          >
            <h4 className='font-medium'>
              {check.label} · <code>{check.config_file}</code>
            </h4>
            {check.config_map && (
              <p className='font-mono text-muted-foreground'>
                ConfigMap {check.config_map} / {check.config_key}
              </p>
            )}
            {(['missing', 'disabled', 'warning'] as const).map((key) => {
              const keys = check[`${key}_keys`];
              return keys?.length ? (
                <div key={key} className='my-1'>
                  <span className='font-medium'>{t(key)}</span>
                  {keys.map((value) => (
                    <code key={value} className='block'>
                      {value}
                    </code>
                  ))}
                </div>
              ) : null;
            })}
            <p className='text-muted-foreground'>
              {check.status === 'unreadable'
                ? t(kubernetes ? 'k8sUnreadable' : 'unreadable')
                : (check.impact ?? [])
                    .map((code) => (t.has(code) ? t(code) : ''))
                    .join(' ')}
            </p>
            {check.suggested_yaml && <Snippet value={check.suggested_yaml} />}
            {check.command && <Snippet value={check.command} command />}
          </section>
        ))}
      </div>
    </details>
  );
}

const restYaml = `hazelcast:
  network:
    rest-api:
      enabled: true
      endpoint-groups:
        CLUSTER_WRITE:
          enabled: true
        DATA:
          enabled: true`;
const httpYaml = `seatunnel:
  engine:
    http:
      enable-http: true`;
const engineYaml = `seatunnel:
  engine:
    telemetry:
      metric:
        enabled: true`;

interface GuidanceProps {
  reason: string;
  host?: string;
  role?: string;
  port?: number;
  path?: string;
  onConfigs?: () => void;
}

export function MetricGuidance({
  reason,
  host,
  role,
  port,
  path,
  onConfigs,
}: GuidanceProps) {
  const t = useTranslations('configCheck');
  const engine = reason === 'engine_not_ready';
  const worker = role === 'worker';
  const file = worker
    ? 'hazelcast-worker.yaml'
    : role === 'master'
      ? 'hazelcast-master.yaml'
      : 'hazelcast.yaml';
  const knownHost = host && /^[\w.:-]+$/.test(host) ? host : '';
  const address = knownHost.includes(':')
    ? `[${knownHost}]`
    : knownHost || '127.0.0.1';
  const actualPort =
    port && Number.isInteger(port) && port > 0 && port <= 65535
      ? port
      : worker
        ? 5802
        : 5801;
  const endpoint =
    path && /^\/[\w./-]*$/.test(path)
      ? path
      : '/hazelcast/rest/instance/metrics';
  const http = endpoint === '/metrics';
  const command = `curl -fsS --max-time 5 'http://${address}:${actualPort}${endpoint}' | grep node_state`;
  return (
    <section className='mt-2 min-w-0 space-y-1.5 text-xs leading-5 text-foreground [overflow-wrap:anywhere]'>
      <p>{t(engine ? 'engine' : http ? 'httpEndpoint' : 'endpoint')}</p>
      {!engine && !http && <p>{t('active', {file})}</p>}
      {!knownHost && <p>{t('replace')}</p>}
      <Snippet command value={command} />
      <details>
        <summary className='cursor-pointer font-mono'>
          {engine || http ? 'seatunnel.yaml' : file}
        </summary>
        <Snippet value={engine ? engineYaml : http ? httpYaml : restYaml} />
      </details>
      {onConfigs && (
        <Button variant='secondary' size='sm' onClick={onConfigs}>
          {t('view')}
        </Button>
      )}
    </section>
  );
}
