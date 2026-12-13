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

import React from 'react';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import {cleanup, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {
  AgentStatus,
  HostStatus,
  HostType,
  type HostInfo,
} from '@/lib/services/host/types';

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string, values?: Record<string, unknown>) =>
    values ? `${key}:${JSON.stringify(values)}` : key,
}));

vi.mock('@/lib/toast', () => ({
  toast: {message: vi.fn(), success: vi.fn(), error: vi.fn()},
}));

const {hostService} = vi.hoisted(() => ({
  hostService: {
    getInstallCommandSafe: vi.fn(),
    getHostSafe: vi.fn(),
    updateAgentEndpointSafe: vi.fn(),
  },
}));

vi.mock('@/lib/services', () => ({default: {host: hostService}}));

import {HostInstallGuideContent} from '../HostInstallGuideContent';

function sampleHost(): HostInfo {
  return {
    id: 7,
    name: 'vm-worker-1',
    host_type: HostType.BARE_METAL,
    description: '',
    status: HostStatus.PENDING,
    cpu_usage: 0,
    memory_usage: 0,
    disk_usage: 0,
    is_online: false,
    last_check: null,
    ip_address: '10.0.1.20',
    agent_status: AgentStatus.NOT_INSTALLED,
    created_at: '2026-11-30T00:00:00Z',
    updated_at: '2026-11-30T00:00:00Z',
  };
}

beforeEach(() => {
  Object.values(hostService).forEach((fn) => fn.mockReset());
  hostService.getHostSafe.mockResolvedValue({
    success: true,
    data: sampleHost(),
  });
  hostService.updateAgentEndpointSafe.mockResolvedValue({
    success: true,
    data: {},
  });
});

afterEach(cleanup);

describe('HostInstallGuideContent K8s endpoint onboarding', () => {
  it('stays clean with no K8s banner when control plane is not in Kubernetes', async () => {
    hostService.getInstallCommandSafe.mockResolvedValue({
      success: true,
      data: {
        command: 'curl -sSL http://10.0.0.5:17800/api/v1/agent/install.sh?host_id=7 | bash',
        endpoint: {
          http_url: 'http://10.0.0.5:17800',
          http_source: 'env',
          http_cluster_internal: false,
          grpc_addr: '10.0.0.5:17890',
          grpc_source: 'derived',
          grpc_exposed: true,
          in_kubernetes: false,
          override_http_url: '',
          override_grpc_addr: '',
          needs_setup: false,
        },
      },
    });

    render(<HostInstallGuideContent host={sampleHost()} />);
    await screen.findByText(/10\.0\.0\.5:17800/);
    expect(screen.queryByTestId('k8s-agent-endpoint-setup')).toBeNull();
    expect(screen.queryByTestId('k8s-agent-endpoint-ready')).toBeNull();
    expect(screen.getByText('host.installGuide.systemdUserHint')).not.toBeNull();
    expect(screen.getByText((content) => content.includes('host.installGuide.step1Text'))).not.toBeNull();
  });

  it('shows K8s setup banner, switches NodePort/LoadBalancer command, and saves manual override', async () => {
    hostService.getInstallCommandSafe
      .mockResolvedValueOnce({
        success: true,
        data: {
          command: 'curl -sSL http://stx-backend.ops.svc.cluster.local:17800/api/v1/agent/install.sh?host_id=7 | bash',
          endpoint: {
            http_url: 'http://stx-backend.ops.svc.cluster.local:17800',
            http_source: 'env',
            http_cluster_internal: true,
            grpc_addr: 'stx-backend.ops.svc.cluster.local:17890',
            grpc_source: 'cluster_ip',
            grpc_exposed: false,
            in_kubernetes: true,
            helm_release: 'stx',
            namespace: 'ops',
            override_http_url: '',
            override_grpc_addr: '',
            suggested_http_url: 'https://stx.example.com',
            needs_setup: true,
            expose_commands: {
              node_port:
                'helm upgrade stx oci://ghcr.io/leonyoah/charts/stx -n ops --reuse-values --set grpc.service.type=NodePort',
              load_balancer:
                'helm upgrade stx oci://ghcr.io/leonyoah/charts/stx -n ops --reuse-values --set grpc.service.type=LoadBalancer',
            },
          },
        },
      })
      .mockResolvedValueOnce({
        success: true,
        data: {
          command: 'curl -sSL https://stx.example.com/api/v1/agent/install.sh?host_id=7 | bash',
          endpoint: {
            http_url: 'https://stx.example.com',
            http_source: 'db',
            http_cluster_internal: false,
            grpc_addr: '10.0.0.10:30890',
            grpc_source: 'db',
            grpc_exposed: true,
            in_kubernetes: true,
            override_http_url: 'https://stx.example.com',
            override_grpc_addr: '10.0.0.10:30890',
            needs_setup: false,
          },
        },
      });

    render(<HostInstallGuideContent host={sampleHost()} />);
    await screen.findByTestId('k8s-agent-endpoint-setup');
    expect(screen.getByTestId('k8s-expose-command').textContent).toContain(
      'grpc.service.type=NodePort',
    );

    fireEvent.click(screen.getByTestId('k8s-expose-lb'));
    expect(screen.getByTestId('k8s-expose-command').textContent).toContain(
      'grpc.service.type=LoadBalancer',
    );

    fireEvent.click(screen.getByTestId('k8s-endpoint-manual-toggle'));
    fireEvent.change(screen.getByTestId('k8s-endpoint-http-input'), {
      target: {value: 'https://stx.example.com'},
    });
    fireEvent.change(screen.getByTestId('k8s-endpoint-grpc-input'), {
      target: {value: '10.0.0.10:30890'},
    });
    fireEvent.click(screen.getByTestId('k8s-endpoint-save'));

    await waitFor(() =>
      expect(hostService.updateAgentEndpointSafe).toHaveBeenCalledWith({
        external_url: 'https://stx.example.com',
        grpc_addr: '10.0.0.10:30890',
      }),
    );

    await screen.findByTestId('k8s-agent-endpoint-ready');
    expect(screen.getByTestId('host-install-command-text').textContent).toContain(
      'https://stx.example.com/api/v1/agent/install.sh?host_id=7',
    );
  });

  it('supports one-click applying suggested HTTP origin', async () => {
    hostService.getInstallCommandSafe.mockResolvedValue({
      success: true,
      data: {
        command: 'curl -sSL http://stx-backend.ops.svc.cluster.local:17800/api/v1/agent/install.sh?host_id=7 | bash',
        endpoint: {
          http_url: 'http://stx-backend.ops.svc.cluster.local:17800',
          http_source: 'env',
          http_cluster_internal: true,
          grpc_addr: '203.0.113.20:17890',
          grpc_source: 'k8s_loadbalancer',
          grpc_exposed: true,
          in_kubernetes: true,
          override_http_url: '',
          override_grpc_addr: '',
          suggested_http_url: 'https://stx.example.com',
          needs_setup: true,
        },
      },
    });

    render(<HostInstallGuideContent host={sampleHost()} />);
    const applyOriginBtn = await screen.findByTestId('k8s-endpoint-apply-origin');
    fireEvent.click(applyOriginBtn);

    await waitFor(() =>
      expect(hostService.updateAgentEndpointSafe).toHaveBeenCalledWith({
        external_url: 'https://stx.example.com',
        grpc_addr: '',
      }),
    );
  });

  it('shows loopback warning banner for non-K8s loopback endpoint and applies suggested origin', async () => {
    hostService.getInstallCommandSafe.mockResolvedValue({
      success: true,
      data: {
        command: 'curl -sSL http://localhost:17800/api/v1/agent/install.sh | bash',
        endpoint: {
          http_url: 'http://localhost:17800',
          http_source: 'default',
          http_loopback: true,
          http_cluster_internal: false,
          grpc_addr: 'localhost:17890',
          grpc_source: 'derived',
          grpc_exposed: true,
          in_kubernetes: false,
          override_http_url: '',
          override_grpc_addr: '',
          suggested_http_url: 'http://10.0.0.8:17880',
          needs_setup: true,
        },
      },
    });

    render(<HostInstallGuideContent host={sampleHost()} />);
    await screen.findByTestId('host-agent-endpoint-setup');
    const applyBtn = screen.getByTestId('host-endpoint-apply-origin');
    fireEvent.click(applyBtn);

    await waitFor(() => {
      expect(hostService.updateAgentEndpointSafe).toHaveBeenCalledWith({
        external_url: 'http://10.0.0.8:17880',
        grpc_addr: '',
      });
    });
  });

  it('shows compact confirm bar for non-K8s request-derived endpoint and saves on click', async () => {
    hostService.getInstallCommandSafe
      .mockResolvedValueOnce({
        success: true,
        data: {
          command: 'curl -sSL http://10.0.0.8:17880/api/v1/agent/install.sh | bash',
          endpoint: {
            http_url: 'http://10.0.0.8:17880',
            http_source: 'request',
            http_loopback: false,
            http_cluster_internal: false,
            grpc_addr: '10.0.0.8:17890',
            grpc_source: 'derived',
            grpc_exposed: true,
            in_kubernetes: false,
            override_http_url: '',
            override_grpc_addr: '',
            suggested_http_url: 'http://10.0.0.8:17880',
            needs_setup: false,
          },
        },
      })
      .mockResolvedValueOnce({
        success: true,
        data: {
          command: 'curl -sSL http://10.0.0.8:17880/api/v1/agent/install.sh | bash',
          endpoint: {
            http_url: 'http://10.0.0.8:17880',
            http_source: 'override',
            http_loopback: false,
            http_cluster_internal: false,
            grpc_addr: '10.0.0.8:17890',
            grpc_source: 'derived',
            grpc_exposed: true,
            in_kubernetes: false,
            override_http_url: 'http://10.0.0.8:17880',
            override_grpc_addr: '',
            needs_setup: false,
          },
        },
      });

    render(<HostInstallGuideContent host={sampleHost()} />);
    await screen.findByTestId('host-agent-endpoint-confirm');
    fireEvent.click(screen.getByTestId('host-endpoint-confirm-save'));

    await waitFor(() => {
      expect(hostService.updateAgentEndpointSafe).toHaveBeenCalledWith({
        external_url: 'http://10.0.0.8:17880',
        grpc_addr: '',
      });
    });
    await screen.findByTestId('host-agent-endpoint-ready');
  });

  it('preserves existing override_grpc_addr when confirming detected origin', async () => {
    hostService.getInstallCommandSafe.mockResolvedValue({
      success: true,
      data: {
        command: 'curl -sSL http://10.0.0.8:17880/api/v1/agent/install.sh | bash',
        endpoint: {
          http_url: 'http://10.0.0.8:17880',
          http_source: 'request',
          http_loopback: false,
          http_cluster_internal: false,
          grpc_addr: '10.0.0.8:30890',
          grpc_source: 'override',
          grpc_exposed: true,
          in_kubernetes: false,
          override_http_url: '',
          override_grpc_addr: '10.0.0.8:30890',
          suggested_http_url: 'http://10.0.0.8:17880',
          needs_setup: false,
        },
      },
    });

    render(<HostInstallGuideContent host={sampleHost()} />);
    await screen.findByTestId('host-agent-endpoint-confirm');
    fireEvent.click(screen.getByTestId('host-endpoint-confirm-save'));

    await waitFor(() => {
      expect(hostService.updateAgentEndpointSafe).toHaveBeenCalledWith({
        external_url: 'http://10.0.0.8:17880',
        grpc_addr: '10.0.0.8:30890',
      });
    });
  });
});
