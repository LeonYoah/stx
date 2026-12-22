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

import {Fragment, type ReactElement} from 'react';
import {ChevronRight, CircleAlert, X} from 'lucide-react';
import {
  Popover,
  PopoverClose,
  PopoverContent,
  PopoverTrigger,
} from '@/components/arc/popover/popover';
import {useFormatter, useTranslations} from 'next-intl';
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

export type CheckRow = {label: string; role?: string; checks?: ConfigCheck[]};

type CheckProps = {rows: CheckRow[]; kubernetes?: boolean};

function checkFindings(rows: CheckRow[]) {
  return rows.flatMap(({label, role, checks: results}) => {
    const checks = results ?? [];
    const incomplete =
      checks.length !== 2 ||
      !checks.some((c) => c.config_file === 'seatunnel.yaml') ||
      !checks.some((c) => c.config_file && c.config_file !== 'seatunnel.yaml');
    const problems = checks.filter((c) => c.status !== 'ok');
    return incomplete || problems.length
      ? [{label, role, problems, incomplete}]
      : [];
  });
}

type Findings = ReturnType<typeof checkFindings>;

function supportsWebUI(role?: string) {
  return role === 'master' || role === 'hybrid' || role === 'master/worker';
}

function useCheckSummary(rows: CheckRow[]) {
  const t = useTranslations('configCheck');
  const format = useFormatter();
  const findings = checkFindings(rows);
  const problems = findings.flatMap(({problems}) => problems);
  const impacts = new Set(
    findings.flatMap(({role, problems}) =>
      problems.flatMap((check) =>
        (check.impact ?? []).map((code) =>
          code === 'http' && supportsWebUI(role) ? 'webUI' : code,
        ),
      ),
    ),
  );
  const features = [
    impacts.has('metrics') && t('featureMetrics'),
    impacts.has('webUI') && t('featureWebUI'),
    impacts.has('http') && t('featureHttp'),
    impacts.has('rest') && t('featureRest'),
    impacts.has('cluster_write') && t('featureManagement'),
    impacts.has('data') && t('featureData'),
  ].filter((name): name is string => Boolean(name));
  if (features.length) {
    const missing = problems.some((c) => c.missing_keys?.length);
    const disabled = problems.some((c) => c.disabled_keys?.length);
    const state =
      disabled && !missing
        ? 'notEnabled'
        : missing && !disabled
          ? 'notConfigured'
          : 'affected';
    const names = format.list(features, {type: 'conjunction'});
    const message = t(state, {features: names});
    return {
      findings,
      message:
        state === 'notEnabled' &&
        rows.length === 1 &&
        supportsWebUI(rows[0].role)
          ? t('clusterDisabled', {features: names})
          : message,
      badge:
        features.length > 1
          ? t('multipleFeatures', {count: features.length, state})
          : message,
      actionable: true,
    };
  }
  const ports = impacts.has('fixed_port') || impacts.has('dynamic_port');
  const message = ports
    ? t('portWarning')
    : problems.some((c) => c.status === 'unreadable')
      ? t('cannotRead')
      : impacts.has('unknown_version')
        ? t('unknownVersion')
        : t('unchecked');
  return {findings, message, badge: message, actionable: ports};
}

function Finding({
  check,
  role,
  kubernetes,
}: {
  check: ConfigCheck;
  role?: string;
  kubernetes?: boolean;
}) {
  const t = useTranslations('configCheck');
  return (
    <div className='min-w-0 space-y-1'>
      <code className='block font-medium'>{check.config_file}</code>
      {check.config_map && (
        <p className='font-mono text-muted-foreground'>
          ConfigMap {check.config_map}
          {check.config_key && ` / ${check.config_key}`}
        </p>
      )}
      <p className='text-muted-foreground'>
        {check.status === 'unreadable'
          ? t(kubernetes ? 'k8sUnreadable' : 'unreadable')
          : (check.impact ?? [])
              .map((code) => {
                if (code === 'http' && supportsWebUI(role)) {
                  return t('webUIImpact');
                }
                return t.has(code) ? t(code) : '';
              })
              .join(' ')}
      </p>
      {(['missing', 'disabled', 'warning'] as const).map((key) => {
        const keys = check[`${key}_keys`];
        return keys?.length ? (
          <div key={key} className='pt-1'>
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
    </div>
  );
}

function CheckDetails({
  findings,
  kubernetes,
  summary,
  children,
}: {
  findings: Findings;
  kubernetes?: boolean;
  summary?: boolean;
  children: ReactElement;
}) {
  const tRoot = useTranslations();
  const title = tRoot('configCheck.details');
  return (
    <Popover>
      <PopoverTrigger asChild onClick={(event) => event.stopPropagation()}>
        {children}
      </PopoverTrigger>
      <PopoverContent
        aria-label={title}
        side={summary ? 'top' : 'bottom'}
        onClick={(event) => event.stopPropagation()}
        className='arc-compact flex max-h-[min(65dvh,var(--radix-popover-content-available-height))] w-[min(28rem,calc(100vw-2rem))] max-w-none! flex-col overflow-hidden p-0! text-sm leading-5'
      >
        <div className='flex shrink-0 items-center justify-between border-b-[0.5px] border-border/80 py-2 pr-2 pl-4'>
          <h3 className='font-medium'>{title}</h3>
          <PopoverClose asChild>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              iconOnly
              aria-label={tRoot('common.close')}
            >
              <X aria-hidden className='size-4' />
            </Button>
          </PopoverClose>
        </div>
        <div className='min-h-0 divide-y-[0.5px] divide-border/80 overflow-y-auto overscroll-contain px-4 [overflow-wrap:anywhere]'>
          {!kubernetes && (
            <p className='py-2 text-muted-foreground'>
              {tRoot('configCheck.noChanges')}
            </p>
          )}
          {findings.map(({label, role, incomplete, problems}, index) => (
            <section key={index} className='space-y-2 py-3'>
              <h4 className='font-medium tabular-nums'>{label}</h4>
              {incomplete && (
                <p className='text-muted-foreground'>
                  {tRoot(
                    kubernetes
                      ? 'configCheck.k8sUnknown'
                      : 'configCheck.legacy',
                  )}
                </p>
              )}
              {problems.map((check, i) => (
                <Finding
                  key={i}
                  check={check}
                  role={role}
                  kubernetes={kubernetes}
                />
              ))}
            </section>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  );
}

export function RegistrationHint({
  rows,
  kubernetes,
  importing,
}: CheckProps & {importing?: boolean}) {
  const t = useTranslations('configCheck');
  const {findings, message, actionable} = useCheckSummary(rows);
  const tRoot = useTranslations();
  if (!findings.length) {
    return null;
  }
  return (
    <div
      role='status'
      className='mr-auto min-w-0 flex-[1_1_24rem] text-sm leading-5'
    >
      <CheckDetails findings={findings} kubernetes={kubernetes} summary>
        <button
          type='button'
          className='group/review flex w-full cursor-pointer items-start gap-2 rounded-sm text-left sm:w-fit sm:max-w-full'
        >
          <CircleAlert
            aria-hidden
            className='mt-0.5 size-4 shrink-0 text-(--warning)'
          />
          <span className='flex min-w-0 flex-1 items-start justify-between gap-x-2 font-medium text-foreground sm:justify-start'>
            <span className='min-w-0 text-balance [text-autospace:normal]'>
              {message}
            </span>
            <span className='inline-flex items-center whitespace-nowrap font-normal text-muted-foreground underline-offset-4 group-hover/review:underline group-focus-visible/review:underline'>
              <span className='max-sm:sr-only'>{t('showDetails')}</span>
              <ChevronRight aria-hidden className='size-5 sm:size-4' />
            </span>
          </span>
        </button>
      </CheckDetails>
      <div className='mt-1 pl-6 text-pretty text-muted-foreground'>
        {kubernetes ? (
          <p>
            {t('readOnly')}
            {actionable && ` ${t('manualK8s')}`}
          </p>
        ) : actionable ? (
          <>
            <p>
              {t(importing ? 'afterImport' : 'afterRegister', {
                tab: tRoot('cluster.detailTabs.configs'),
              })}
            </p>
            <p>{t('manual')}</p>
          </>
        ) : (
          <p>{t(importing ? 'continueImport' : 'continue')}</p>
        )}
      </div>
    </div>
  );
}

export function ConfigChecks({rows, kubernetes}: CheckProps) {
  const t = useTranslations('configCheck');
  const {findings, badge} = useCheckSummary(
    rows.length ? rows : [{label: t('unchecked')}],
  );
  if (!findings.length) {
    return (
      <Badge tone='success' dot>
        {t('passed')}
      </Badge>
    );
  }
  return (
    <CheckDetails findings={findings} kubernetes={kubernetes}>
      <button
        type='button'
        className='inline-flex min-h-7 max-w-full cursor-pointer items-center rounded-md align-middle'
      >
        <Badge tone='warning' dot>
          <span className='inline-flex items-center gap-0.5 [text-autospace:normal]'>
            {badge}
            <ChevronRight aria-hidden className='size-3.5' />
          </span>
        </Badge>
      </button>
    </CheckDetails>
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
