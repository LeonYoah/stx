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
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {AlertPayload, AlertsPanel} from '../alerts/AlertsPanel';

const mockPush = vi.hoisted(() => vi.fn());
const mockReplace = vi.hoisted(() => vi.fn());
let currentSearch = 'status=firing&severity=warning';

vi.mock('next/navigation', () => ({
  useRouter: () => ({replace: mockReplace, push: mockPush}),
  usePathname: () => '/monitoring',
  useSearchParams: () => new URLSearchParams(currentSearch),
}));

vi.mock('@/lib/i18n/provider', () => ({
  useLocale: () => 'zh',
}));

const getAlertInstances = vi.hoisted(() => vi.fn());
const getClusters = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    monitoring: {
      getAlertInstances,
      acknowledgeAlert: vi.fn(),
      silenceAlert: vi.fn(),
      closeAlert: vi.fn(),
      getAlertDetail: vi.fn(),
      getNotificationDeliveries: vi.fn(),
      getRuleDetail: vi.fn(),
    },
    cluster: {
      getClusters,
    },
    troubleshooting: {
      findMatchingMemories: () => [],
    },
  },
}));

vi.mock('@/components/common/troubleshooting/TroubleshootingMemoryCard', () => ({
  TroubleshootingMemoryCard: () => null,
}));

vi.mock('@/components/common/troubleshooting/SaveMemoryDialog', () => ({
  SaveMemoryDialog: () => null,
}));

describe('AlertsPanel firing count vs active filter hint', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    currentSearch = 'status=firing&severity=warning';
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: () => ({
        matches: false,
        media: '',
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
      }),
    });
    getClusters.mockResolvedValue({clusters: []});
    getAlertInstances.mockImplementation(async (params: {severity?: string}) => {
      if (params.severity === 'warning') {
        return {
          alerts: [],
          total: 0,
          stats: {firing: 0, acknowledged: 0, silenced: 0, resolved: 0, closed: 0},
        };
      }
      return {
        alerts: [],
        total: 1,
        stats: {firing: 1, acknowledged: 0, silenced: 0, resolved: 0, closed: 0},
      };
    });
  });

  it('surfaces total firing alert count when active filters return empty results', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertsPanel />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByText(
        zh.monitoring.emptyFilteredWithFiring.replace('{count}', '1'),
      ),
    ).toBeInTheDocument();
  });
});

describe('AlertPayload', () => {
  it('uses the Worker endpoint and links to the affected cluster', () => {
    const payload = (reason: string) => (
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertPayload
          text={JSON.stringify({
            reason,
            role: 'worker',
            pod_ip: '192.0.2.23',
            metrics_port: 5902,
            metrics_path: '/metrics',
          })}
          textClass=''
          clusterId={8}
        />
      </NextIntlClientProvider>
    );
    const {rerender} = render(payload('metrics_endpoint_down'));
    expect(screen.getByText(/curl .*192\.0\.2\.23:5902\/metrics/)).toBeVisible();
    fireEvent.click(screen.getByText(zh.configCheck.view));
    expect(mockPush).toHaveBeenCalledWith(
      '/clusters/8?tab=configs&configFile=seatunnel.yaml&configRole=worker&configPod=192.0.2.23',
    );
    rerender(payload('engine_not_ready'));
    expect(screen.getByText(zh.monitoringCenter.alerts.payloadReasons.engine_not_ready)).toBeVisible();
    expect(screen.getByText(zh.configCheck.engine)).toBeVisible();
    rerender(payload('process_stopped,metrics_endpoint_down'));
    expect(screen.queryByText(/curl /)).toBeNull();
  });
});
