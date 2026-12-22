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

import {Fragment} from 'react';
import {ChevronRight} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {Badge} from '@/components/arc/badge/badge';
import {Button} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import type {ConfigFocus} from '@/lib/observability-links';
import type {ConfigCheck} from '@/lib/services/discovery/discovery.service';

function Snippet({
  value,
  command = false,
  title,
}: {
  value: string;
  command?: boolean;
  title?: string;
}) {
  const tRoot = useTranslations();
  const label =
    title ?? tRoot(command ? 'configCheck.command' : 'configCheck.snippet');
  const copy = (
    <CopyButton
      iconOnly
      value={value}
      label={`${tRoot('common.copy')} · ${label}`}
    />
  );
  const snippet = (
    <pre
      dir='ltr'
      className='mt-1 max-h-56 max-w-full overflow-auto rounded-md bg-muted p-2 font-mono text-xs leading-5 text-foreground'
    >
      {value.trimEnd()}
    </pre>
  );
  if (command) {
    return (
      <div className='min-w-0'>
        <div className='flex items-center justify-between gap-1 font-medium'>
          {label}
          {copy}
        </div>
        {snippet}
      </div>
    );
  }
  return (
    <details className='relative min-w-0'>
      <summary className='w-fit cursor-pointer py-1.5 pr-9 font-medium'>
        {label}
      </summary>
      <div className='absolute right-0 top-0'>{copy}</div>
      {snippet}
    </details>
  );
}

export type CheckRow = {label: string; checks?: ConfigCheck[]};

type CheckProps = {rows: CheckRow[]; kubernetes?: boolean};

function summarizeChecks(rows: CheckRow[]) {
  const incomplete =
    !rows.length ||
    rows.some(
      (row) =>
        row.checks?.length !== 2 ||
        !row.checks.some((c) => c.config_file === 'seatunnel.yaml') ||
        !row.checks.some(
          (c) => c.config_file && c.config_file !== 'seatunnel.yaml',
        ),
    );
  const problems = rows.flatMap((row) =>
    (row.checks ?? [])
      .filter((check) => check.status !== 'ok')
      .map((check) => ({...check, label: row.label})),
  );
  return {incomplete, problems};
}

export function RegistrationHint({rows, kubernetes}: CheckProps) {
  const t = useTranslations('configCheck');
  const {incomplete, problems} = summarizeChecks(rows);
  if (!rows.length || (!incomplete && !problems.length)) {
    return null;
  }
  const impacts = problems.flatMap((check) => check.impact ?? []);
  const risk = impacts.some((code) => code === 'metrics' || code === 'rest')
    ? 'metricsRisk'
    : impacts.some((code) =>
          [
            'http',
            'cluster_write',
            'data',
            'fixed_port',
            'dynamic_port',
          ].includes(code),
        )
      ? 'accessRisk'
      : 'unknownRisk';
  return (
    <p
      role='status'
      className='mr-auto min-w-0 flex-[1_1_18rem] text-pretty text-xs leading-5 text-muted-foreground'
    >
      <span className='font-medium text-foreground'>
        {t(kubernetes ? 'readOnly' : 'continue')}
      </span>{' '}
      {t(risk)}
    </p>
  );
}

export function ConfigChecks({rows, kubernetes = false}: CheckProps) {
  const t = useTranslations('configCheck');
  const {incomplete, problems} = summarizeChecks(rows);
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
            <p className='text-muted-foreground'>
              {check.status === 'unreadable'
                ? t(kubernetes ? 'k8sUnreadable' : 'unreadable')
                : (check.impact ?? [])
                    .map((code) => (t.has(code) ? t(code) : ''))
                    .join(' ')}
            </p>
            {(['missing', 'disabled', 'warning'] as const).map((key) => {
              const keys = check[`${key}_keys`];
              return keys?.length ? (
                <div key={key} className='my-1'>
                  <span className='font-medium'>{t(key)}</span>
                  {keys.map((value) => (
                    <code key={value} className='block'>
                      {value.split('.').map((part, index) => (
                        <Fragment key={index}>
                          {index > 0 && (
                            <>
                              .<wbr />
                            </>
                          )}
                          {part}
                        </Fragment>
                      ))}
                    </code>
                  ))}
                </div>
              ) : null;
            })}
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
  nodeId?: number;
  pod?: string;
  onConfigs?: (focus: ConfigFocus) => void;
}

export function MetricGuidance({
  reason,
  host,
  role,
  port,
  path,
  nodeId,
  pod,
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
  const configFile = engine || http ? 'seatunnel.yaml' : file;
  const url = `http://${address}:${actualPort}${endpoint}`;
  const command = engine
    ? `curl -fsS --max-time 5 '${url}' | grep -E '^node_state[ {]'`
    : `curl -sS --max-time 5 -o /dev/null -w 'HTTP %{http_code}\\n' '${url}'`;
  return (
    <section className='mt-2 min-w-0 space-y-1.5 text-xs leading-5 text-foreground [overflow-wrap:anywhere]'>
      <p>{t(knownHost ? 'runFromCollector' : 'replace')}</p>
      <Snippet command value={command} />
      <p>{t(engine ? 'expectState' : 'expectHttp')}</p>
      <p>{t(engine ? 'engine' : http ? 'httpEndpoint' : 'endpoint')}</p>
      {!engine && !http && <p>{t('active', {file})}</p>}
      <Snippet
        title={configFile}
        value={engine ? engineYaml : http ? httpYaml : restYaml}
      />
      {onConfigs && (
        <Button
          type='button'
          variant='secondary'
          size='sm'
          onClick={() =>
            onConfigs({
              file: configFile,
              nodeId,
              role,
              host: !nodeId && !pod ? knownHost : undefined,
              pod,
            })
          }
        >
          {t('view')}
        </Button>
      )}
    </section>
  );
}
