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

import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  type ClusterInfo,
  type K8sSessionWorkloadSpec,
} from '@/lib/services/cluster/types';
import {EditClusterDialog} from '../EditClusterDialog';

const updateClusterSafe = vi.hoisted(() => vi.fn());
const getK8sWorkloadSpecSafe = vi.hoisted(() => vi.fn());
const updateK8sWorkloadSpecSafe = vi.hoisted(() => vi.fn());
const listK8sNamespaceObjects = vi.hoisted(() => vi.fn());
const getK8sNodeSchedulingSafe = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      updateClusterSafe,
      getK8sWorkloadSpecSafe,
      updateK8sWorkloadSpecSafe,
    },
    host: {
      listK8sNamespaceObjects,
      getK8sNodeSchedulingSafe,
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
  },
}));

function wrap(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      {ui}
    </NextIntlClientProvider>,
  );
}

const bareMetalCluster: ClusterInfo = {
  id: 10,
  name: 'vm-cluster',
  cluster_code: 'vm-cluster',
  description: 'standalone',
  version: '2.3.12',
  deployment_mode: DeploymentMode.SEPARATED,
  status: ClusterStatus.RUNNING,
  infra_type: 'bare_metal',
  install_dir: '/opt/seatunnel',
  config: {},
  node_count: 0,
  online_nodes: 0,
  created_at: '',
  updated_at: '',
};

const k8sSessionCluster: ClusterInfo = {
  id: 20,
  name: 'k8s-session-prod',
  cluster_code: 'k8s-session-prod',
  description: 'prod session',
  version: '3.1.0',
  deployment_mode: DeploymentMode.SEPARATED,
  status: ClusterStatus.RUNNING,
  infra_type: 'kubernetes_session',
  k8s_host_id: 7,
  install_dir: '',
  config: {},
  node_count: 3,
  online_nodes: 3,
  created_at: '',
  updated_at: '',
};

const stxDeployedSpec: K8sSessionWorkloadSpec = {
  host_id: 7,
  namespace: 'seatunnel',
  deployment_mode: 'separated',
  management_source: 'stx_deployed',
  service_account: 'default',
  jvm_editable: true,
  master: {
    workload_kind: 'StatefulSet',
    workload_name: 'k8s-session-prod-master',
    replicas: 1,
    cpu: '0.5',
    memory: '2048Mi',
    heap_mb: 0,
  },
  worker: {
    workload_kind: 'StatefulSet',
    workload_name: 'k8s-session-prod-worker',
    replicas: 2,
    cpu: '1',
    memory: '2048Mi',
    heap_mb: 0,
  },
  split_node_scheduling: false,
  node_selector: {pool: 'general'},
  tolerations: [],
};

describe('EditClusterDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    updateClusterSafe.mockResolvedValue({success: true, data: k8sSessionCluster});
    getK8sWorkloadSpecSafe.mockResolvedValue({success: true, data: stxDeployedSpec});
    updateK8sWorkloadSpecSafe.mockResolvedValue({success: true, data: stxDeployedSpec});
    listK8sNamespaceObjects.mockResolvedValue(['default', 'seatunnel-sa']);
    getK8sNodeSchedulingSafe.mockResolvedValue({
      success: true,
      data: {
        available: true,
        node_count: 2,
        labels: [
          {key: 'pool', value: 'general', pair: 'pool=general', node_count: 1},
          {key: 'pool', value: 'compute', pair: 'pool=compute', node_count: 1},
        ],
        taints: [],
        nodes: [
          {name: 'n1', ready: true, labels: {pool: 'general'}, taints: []},
          {name: 'n2', ready: true, labels: {pool: 'compute'}, taints: []},
        ],
      },
    });
  });

  it('keeps bare-metal cluster edit lightweight without workload spec fetch', async () => {
    const onSuccess = vi.fn();
    wrap(
      <EditClusterDialog
        open
        onOpenChange={vi.fn()}
        cluster={bareMetalCluster}
        onSuccess={onSuccess}
      />,
    );

    expect(getK8sWorkloadSpecSafe).not.toHaveBeenCalled();
    expect(screen.queryByTestId('edit-cluster-tab-workload')).toBeNull();

    fireEvent.change(screen.getByDisplayValue('vm-cluster'), {
      target: {value: 'vm-cluster-renamed'},
    });
    fireEvent.click(screen.getByTestId('edit-cluster-save'));

    await waitFor(() => {
      expect(updateClusterSafe).toHaveBeenCalledWith(10, {
        name: 'vm-cluster-renamed',
        description: 'standalone',
        version: '2.3.12',
      });
      expect(updateK8sWorkloadSpecSafe).not.toHaveBeenCalled();
      expect(onSuccess).toHaveBeenCalled();
    });
  });

  it('saves metadata-only edit on K8s session cluster without triggering workload spec update', async () => {
    const onSuccess = vi.fn();
    wrap(
      <EditClusterDialog
        open
        onOpenChange={vi.fn()}
        cluster={k8sSessionCluster}
        onSuccess={onSuccess}
      />,
    );

    await waitFor(() => {
      expect(getK8sWorkloadSpecSafe).toHaveBeenCalledWith(20);
    });

    fireEvent.change(screen.getByDisplayValue('k8s-session-prod'), {
      target: {value: 'k8s-session-renamed'},
    });
    fireEvent.click(screen.getByTestId('edit-cluster-save'));

    await waitFor(() => {
      expect(updateClusterSafe).toHaveBeenCalledWith(20, {
        name: 'k8s-session-renamed',
        description: 'prod session',
        version: '3.1.0',
      });
      expect(updateK8sWorkloadSpecSafe).not.toHaveBeenCalled();
      expect(onSuccess).toHaveBeenCalled();
    });
  });

  it('updates live sizing and node scheduling for K8s session cluster', async () => {
    const onSuccess = vi.fn();
    wrap(
      <EditClusterDialog
        open
        onOpenChange={vi.fn()}
        cluster={k8sSessionCluster}
        onSuccess={onSuccess}
      />,
    );

    await waitFor(() => {
      expect(getK8sWorkloadSpecSafe).toHaveBeenCalledWith(20);
    });

    const workloadTab = screen.getByTestId('edit-cluster-tab-workload');
    fireEvent.mouseDown(workloadTab);
    fireEvent.click(workloadTab);

    await waitFor(() => {
      expect(screen.getByTestId('edit-k8s-workload-panel')).toBeInTheDocument();
    });

    fireEvent.change(screen.getByTestId('edit-k8s-worker-replicas'), {
      target: {value: '4'},
    });
    fireEvent.change(screen.getByTestId('edit-k8s-worker-cpu'), {
      target: {value: '2'},
    });
    const selectorInput = screen.getByTestId('k8s-node-selector');
    fireEvent.change(selectorInput, {target: {value: 'pool=compute'}});
    fireEvent.keyDown(selectorInput, {key: 'Enter'});

    fireEvent.click(screen.getByTestId('edit-cluster-save'));

    await waitFor(() => {
      expect(updateClusterSafe).not.toHaveBeenCalled();
      expect(updateK8sWorkloadSpecSafe).toHaveBeenCalledWith(
        20,
        expect.objectContaining({
          worker: {replicas: 4, cpu: '2'},
          node_selector: {pool: 'compute'},
          master_node_selector: {},
          worker_node_selector: {},
        }),
      );
      expect(onSuccess).toHaveBeenCalled();
    });
  });

  it('supports adopted K8s session cluster when JVM options are not managed in ConfigMap', async () => {
    getK8sWorkloadSpecSafe.mockResolvedValueOnce({
      success: true,
      data: {
        ...stxDeployedSpec,
        management_source: 'adopted',
        jvm_editable: false,
      },
    });
    const onSuccess = vi.fn();
    wrap(
      <EditClusterDialog
        open
        onOpenChange={vi.fn()}
        cluster={k8sSessionCluster}
        onSuccess={onSuccess}
      />,
    );

    await waitFor(() => {
      expect(getK8sWorkloadSpecSafe).toHaveBeenCalledWith(20);
    });

    const workloadTab = screen.getByTestId('edit-cluster-tab-workload');
    fireEvent.mouseDown(workloadTab);
    fireEvent.click(workloadTab);

    await waitFor(() => {
      expect(screen.getByTestId('edit-k8s-workload-panel')).toBeInTheDocument();
    });

    expect(screen.queryByTestId('edit-k8s-master-heap')).toBeNull();
    expect(screen.queryByTestId('edit-k8s-worker-heap')).toBeNull();

    fireEvent.change(screen.getByTestId('edit-k8s-master-replicas'), {
      target: {value: '2'},
    });
    fireEvent.click(screen.getByTestId('edit-cluster-save'));

    await waitFor(() => {
      expect(updateK8sWorkloadSpecSafe).toHaveBeenCalledWith(20, {
        master: {replicas: 2},
      });
      expect(onSuccess).toHaveBeenCalled();
    });
  });
});
