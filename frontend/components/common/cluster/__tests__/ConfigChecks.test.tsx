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

import {fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import en from '@/lib/i18n/locales/en.json';
import type {ConfigCheck} from '@/lib/services/discovery/discovery.service';
import {ConfigChecks, MetricGuidance, RegistrationHint} from '../ConfigChecks';

const ok: ConfigCheck = {
  config_file: 'seatunnel.yaml',
  status: 'ok',
  missing_keys: [],
  impact: [],
  suggested_yaml: '',
};

describe('config checks', () => {
  it('keeps unchecked and partial results distinct from passing', () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ConfigChecks rows={[{label: 'master'}]} />
        <ConfigChecks rows={[{label: 'worker', checks: [ok]}]} />
        <ConfigChecks
          rows={[
            {
              label: 'hybrid',
              checks: [ok, {...ok, config_file: 'hazelcast.yaml'}],
            },
          ]}
        />
      </NextIntlClientProvider>,
    );
    expect(screen.getAllByText(zh.configCheck.unchecked)).toHaveLength(2);
    expect(screen.getAllByText(zh.configCheck.passed)).toHaveLength(1);
  });
  it('distinguishes a missing setting from a disabled switch and an absent report', () => {
    const renderHint = (checks?: ConfigCheck[]) => (
      <NextIntlClientProvider locale='zh' messages={zh}>
        <RegistrationHint rows={[{label: 'worker', role: 'worker', checks}]} />
      </NextIntlClientProvider>
    );
    const other = {...ok, config_file: 'hazelcast-worker.yaml'};
    const {rerender} = render(renderHint([ok, other]));
    expect(screen.queryByRole('status')).toBeNull();
    const key = 'seatunnel.engine.telemetry.metric.enabled';
    const metrics = {...ok, status: 'missing' as const, impact: ['metrics']};
    rerender(renderHint([{...metrics, missing_keys: [key]}, other]));
    expect(screen.getByRole('status')).toHaveTextContent('指标采集可能未开启');
    expect(screen.getByRole('status')).toHaveTextContent('可继续注册');
    expect(screen.getByRole('status')).toHaveTextContent('集群详情的「配置」');
    expect(screen.getByRole('status')).toHaveTextContent(zh.configCheck.manual);
    rerender(renderHint([{...metrics, disabled_keys: [key]}, other]));
    expect(screen.getByRole('status')).toHaveTextContent('指标采集未开启');
    rerender(renderHint([ok, {...other, status: 'unreadable'}]));
    expect(screen.getByRole('status')).toHaveTextContent(
      zh.configCheck.cannotRead,
    );
    expect(screen.queryByText(zh.configCheck.manual)).toBeNull();
    rerender(
      renderHint([{...ok, status: 'warning', impact: ['fixed_port']}, other]),
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      zh.configCheck.portWarning,
    );
    rerender(
      renderHint([
        {...ok, status: 'warning', impact: ['unknown_version']},
        other,
      ]),
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      zh.configCheck.unknownVersion,
    );
    rerender(renderHint());
    expect(screen.getByRole('status')).toHaveTextContent(
      zh.configCheck.unchecked,
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      zh.configCheck.continue,
    );
  });
  it.each(['master', 'hybrid', 'master/worker', 'worker'])(
    'names the affected features for %s',
    (role) => {
      const checks: ConfigCheck[] = [
        {...ok, config_file: 'hazelcast.yaml'},
        {
          ...ok,
          status: 'missing',
          disabled_keys: [
            'seatunnel.engine.http.enable-http',
            'seatunnel.engine.telemetry.metric.enabled',
          ],
          impact: ['metrics', 'http'],
        },
      ];
      render(
        <NextIntlClientProvider locale='zh' messages={zh}>
          <RegistrationHint rows={[{label: 'compute-01', role, checks}]} />
        </NextIntlClientProvider>,
      );
      const summary = screen.getByRole('status');
      expect(summary).toHaveTextContent('指标采集');
      expect(summary).toHaveTextContent('未开启');
      if (role === 'worker') {
        expect(summary).toHaveTextContent(zh.configCheck.featureHttp);
        expect(summary).not.toHaveTextContent(zh.configCheck.featureWebUI);
      } else {
        expect(summary).toHaveTextContent(zh.configCheck.featureWebUI);
      }
      fireEvent.click(screen.getByText(zh.configCheck.showDetails));
      expect(screen.getByRole('dialog')).toHaveTextContent(
        role === 'worker' ? zh.configCheck.http : zh.configCheck.webUIImpact,
      );
    },
  );
  it('groups selected findings by node and keeps every affected feature visible', async () => {
    const other = {...ok, config_file: 'hazelcast-worker.yaml'};
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <RegistrationHint
          rows={[
            {label: 'passed', checks: [ok, other]},
            {
              label: 'worker-1',
              checks: [
                {...ok, status: 'missing', impact: ['metrics']},
                {...other, status: 'warning', impact: ['cluster_write']},
              ],
            },
            {label: 'worker-2'},
          ]}
        />
      </NextIntlClientProvider>,
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      /指标采集.*集群管理接口.*可能受影响/,
    );
    expect(screen.queryByRole('dialog')).toBeNull();
    fireEvent.click(screen.getByText(zh.configCheck.showDetails));
    const details = await screen.findByRole('dialog', {
      name: zh.configCheck.details,
    });
    expect(details).not.toHaveTextContent('passed');
    expect(screen.getAllByText('worker-1')).toHaveLength(1);
    expect(details).toHaveTextContent(zh.configCheck.metrics);
    expect(details).toHaveTextContent(zh.configCheck.cluster_write);
    expect(details).toHaveTextContent('worker-2');
    expect(details).toHaveTextContent(zh.configCheck.legacy);
    fireEvent.keyDown(details, {key: 'Escape'});
    expect(screen.queryByRole('dialog')).toBeNull();
  });
  it('opens details without toggling the process selection', () => {
    const select = vi.fn();
    render(
      <NextIntlClientProvider locale='en' messages={en}>
        <div onClick={select}>
          <ConfigChecks
            kubernetes
            rows={[
              {
                label: 'session-worker',
                checks: [
                  {
                    ...ok,
                    status: 'unreadable',
                    config_map: 'workload-cm',
                    command: 'kubectl auth can-i get configmaps',
                  },
                  {
                    ...ok,
                    config_file: 'hazelcast-worker.yaml',
                    status: 'missing',
                    disabled_keys: ['enabled'],
                    suggested_yaml: 'enabled: true',
                    impact: ['rest'],
                  },
                ],
              },
            ]}
          />
        </div>
      </NextIntlClientProvider>,
    );
    fireEvent.click(
      screen.getByRole('button', {name: /Hazelcast REST disabled/}),
    );
    expect(select).not.toHaveBeenCalled();
    expect(screen.getByText(en.configCheck.rest)).toBeVisible();
    expect(screen.getByText('enabled: true')).not.toBeVisible();
    fireEvent.click(screen.getByText(en.configCheck.snippet));
    expect(screen.getByText('enabled: true')).toBeVisible();
    expect(select).not.toHaveBeenCalled();
    expect(screen.getByText(en.configCheck.disabled)).toBeVisible();
    expect(screen.getByText(/kubectl auth/)).toBeVisible();
  });
  it('shows HTTP settings for a reachable V2 port instead of a Hazelcast patch', () => {
    render(
      <NextIntlClientProvider locale='en' messages={en}>
        <MetricGuidance
          reason='metrics_endpoint_down'
          role='master/worker'
          host='192.0.2.9'
          port={28080}
          path='/metrics'
        />
      </NextIntlClientProvider>,
    );
    expect(screen.getByText(en.configCheck.httpEndpoint)).toBeVisible();
    expect(screen.getByText(en.configCheck.runFromCollector)).toBeVisible();
    expect(screen.getByText(en.configCheck.expectHttp)).toBeVisible();
    expect(screen.getByText(/HTTP %\{http_code\}/)).toBeVisible();
    expect(screen.queryByText(/grep /)).toBeNull();
    expect(screen.getByText(/192.0.2.9:28080\/metrics/)).toBeVisible();
    fireEvent.click(screen.getByText('seatunnel.yaml'));
    expect(screen.getByText(/enable-http: true/)).toBeVisible();
    expect(screen.queryByText(/CLUSTER_WRITE/)).toBeNull();
  });
  it('uses actual ports and safe command arguments', () => {
    const view = vi.fn();
    render(
      <NextIntlClientProvider locale='en' messages={en}>
        <MetricGuidance
          reason='metrics_endpoint_down'
          role='worker'
          port={5912}
          host='192.0.2.2'
          onConfigs={view}
        />
        <MetricGuidance
          reason='engine_not_ready'
          role='master'
          host='invalid $(echo unsafe)'
        />
      </NextIntlClientProvider>,
    );
    expect(screen.getByText(/192.0.2.2:5912/)).toBeVisible();
    expect(screen.getByText(/127.0.0.1:5801/)).toBeVisible();
    expect(screen.queryByText(/unsafe/)).toBeNull();
    expect(screen.getByText('hazelcast-worker.yaml')).toBeVisible();
    expect(screen.getByText(en.configCheck.engine)).toBeVisible();
    expect(screen.getByText(en.configCheck.replace)).toBeVisible();
    expect(screen.getByText(en.configCheck.expectState)).toBeVisible();
    expect(screen.getByText(/grep .*node_state/)).toBeVisible();
    fireEvent.click(screen.getByText(en.configCheck.view));
    expect(view).toHaveBeenCalledWith(
      expect.objectContaining({
        file: 'hazelcast-worker.yaml',
        role: 'worker',
        host: '192.0.2.2',
      }),
    );
  });
});
