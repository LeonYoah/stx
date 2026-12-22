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
import {ConfigChecks, MetricGuidance} from '../ConfigChecks';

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
    fireEvent.click(screen.getByText(en.configCheck.review));
    expect(select).not.toHaveBeenCalled();
    expect(screen.getByText('enabled: true')).toBeVisible();
    expect(screen.getByText(en.configCheck.disabled)).toBeVisible();
    expect(screen.getByText(/kubectl auth/)).toBeVisible();
    expect(screen.getByText(en.configCheck.readOnly)).toBeVisible();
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
    expect(
      screen.getByText(/metrics respond without node_state/),
    ).toBeVisible();
    fireEvent.click(screen.getByText(en.configCheck.view));
    expect(view).toHaveBeenCalledOnce();
  });
});
