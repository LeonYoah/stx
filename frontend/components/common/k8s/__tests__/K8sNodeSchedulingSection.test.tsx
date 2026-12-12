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

import {useState} from 'react';
import {describe, it, expect, vi, beforeEach} from 'vitest';
import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import zhMessages from '@/lib/i18n/locales/zh.json';
import {
  K8sNodeSchedulingSection,
  type K8sNodeSchedulingValue,
} from '../K8sNodeSchedulingSection';
import {
  deduplicateNodeSelectorPairs,
  matchSchedulingNodes,
  parseNodeSelectorPairs,
} from '../k8s-node-scheduling-utils';
import {buildK8sCreatePayload} from '../../cluster/wizard/K8sWizardSteps';
import {INITIAL_K8S_WIZARD_FORM} from '../../cluster/wizard/types';
import type {K8sNodeSchedulingCatalog} from '@/lib/services/host/types';

const getK8sNodeSchedulingSafe = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    host: {
      getK8sNodeSchedulingSafe,
    },
  },
}));

function renderWithIntl(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zhMessages}>
      {ui}
    </NextIntlClientProvider>,
  );
}

const SAMPLE_CATALOG: K8sNodeSchedulingCatalog = {
  available: true,
  node_count: 3,
  labels: [
    {key: 'workload', value: 'seatunnel', pair: 'workload=seatunnel', node_count: 2},
    {key: 'pool', value: 'dedicated', pair: 'pool=dedicated', node_count: 1},
    {key: 'kubernetes.io/os', value: 'linux', pair: 'kubernetes.io/os=linux', node_count: 3, system: true},
  ],
  taints: [
    {key: 'dedicated', value: 'seatunnel', effect: 'NoSchedule', node_count: 1},
  ],
  nodes: [
    {
      name: 'node-1',
      ready: true,
      labels: {workload: 'seatunnel', 'kubernetes.io/os': 'linux'},
      taints: [],
    },
    {
      name: 'node-2',
      ready: true,
      labels: {workload: 'seatunnel', pool: 'dedicated', 'kubernetes.io/os': 'linux'},
      taints: [{key: 'dedicated', operator: 'Equal', value: 'seatunnel', effect: 'NoSchedule'}],
    },
    {
      name: 'node-3',
      ready: true,
      labels: {'kubernetes.io/os': 'linux'},
      taints: [],
    },
  ],
};

function Harness({
  separated = true,
  initial,
}: {
  separated?: boolean;
  initial?: Partial<K8sNodeSchedulingValue>;
}) {
  const [value, setValue] = useState<K8sNodeSchedulingValue>({
    split_node_scheduling: false,
    node_selector_pairs: [],
    master_node_selector_pairs: [],
    worker_node_selector_pairs: [],
    tolerations: [],
    master_tolerations: [],
    worker_tolerations: [],
    ...initial,
  });
  return (
    <K8sNodeSchedulingSection
      hostId={7}
      separated={separated}
      value={value}
      onChange={(patch) => setValue((prev) => ({...prev, ...patch}))}
    />
  );
}

describe('k8s node scheduling utils and section', () => {
  beforeEach(() => {
    getK8sNodeSchedulingSafe.mockReset();
  });

  it('parses, deduplicates, and matches node selectors and taints accurately', () => {
    expect(deduplicateNodeSelectorPairs(['pool=a', 'env=prod', 'pool=b'])).toEqual([
      'pool=b',
      'env=prod',
    ]);

    const parsed = parseNodeSelectorPairs(['workload=seatunnel', 'badtoken', 'bad key=1']);
    expect(parsed.map).toEqual({workload: 'seatunnel'});
    expect(parsed.invalid).toEqual(['badtoken', 'bad key=1']);

    const blocked = matchSchedulingNodes(SAMPLE_CATALOG.nodes, {pool: 'dedicated'}, []);
    expect(blocked.matchedSchedulable).toBe(0);
    expect(blocked.matchedBlockedByTaint).toBe(1);
    expect(blocked.untoleratedTaints).toEqual([
      {key: 'dedicated', operator: 'Equal', value: 'seatunnel', effect: 'NoSchedule'},
    ]);

    const matched = matchSchedulingNodes(
      SAMPLE_CATALOG.nodes,
      {pool: 'dedicated'},
      blocked.untoleratedTaints,
    );
    expect(matched.matchedSchedulable).toBe(1);
    expect(matched.matchedBlockedByTaint).toBe(0);
  });

  it('surfaces untolerated taint warning with one-click toleration add', async () => {
    getK8sNodeSchedulingSafe.mockResolvedValue(SAMPLE_CATALOG);
    renderWithIntl(
      <Harness initial={{node_selector_pairs: ['pool=dedicated']}} />,
    );

    const addBtn = await screen.findByTestId('k8s-node-match-add-taints');
    expect(screen.getByTestId('k8s-node-match')).toHaveTextContent('dedicated=seatunnel:NoSchedule');

    fireEvent.click(addBtn);

    await waitFor(() => {
      expect(screen.getByTestId('k8s-node-match')).toHaveTextContent('1 / 3');
    });
    expect(screen.getByTestId('k8s-tolerations-panel')).toBeInTheDocument();
    expect(screen.getByTestId('k8s-tolerations-key-0')).toHaveValue('dedicated');
  });

  it('supports splitting Master and Worker scheduling in separated mode', async () => {
    getK8sNodeSchedulingSafe.mockResolvedValue(SAMPLE_CATALOG);
    renderWithIntl(
      <Harness
        separated
        initial={{node_selector_pairs: ['workload=seatunnel']}}
      />,
    );

    await waitFor(() => expect(getK8sNodeSchedulingSafe).toHaveBeenCalledWith(7, expect.any(Object)));
    fireEvent.click(screen.getByTestId('k8s-split-node-scheduling-toggle'));

    expect(screen.getByTestId('k8s-master-node-selector')).toBeInTheDocument();
    expect(screen.getByTestId('k8s-worker-node-selector')).toBeInTheDocument();
  });

  it('degrades quietly to manual key=value entry when node list permission is forbidden', async () => {
    getK8sNodeSchedulingSafe.mockResolvedValue({
      available: false,
      reason: 'forbidden',
      node_count: 0,
      labels: [],
      taints: [],
      nodes: [],
    });
    renderWithIntl(<Harness />);

    await waitFor(() => {
      expect(screen.getByTestId('k8s-node-scheduling-section')).toHaveTextContent('key=value');
    });
  });

  it('serializes unified and split scheduling into create payload', () => {
    const unified = buildK8sCreatePayload({
      ...INITIAL_K8S_WIZARD_FORM,
      name: 'demo',
      host_id: 1,
      image: 'apache/seatunnel:2.3.13',
      node_selector_pairs: ['workload=seatunnel'],
      tolerations: [{key: 'dedicated', operator: 'Equal', value: 'st', effect: 'NoSchedule'}],
    });
    expect(unified.node_selector).toEqual({workload: 'seatunnel'});
    expect(unified.tolerations).toEqual([
      {key: 'dedicated', operator: 'Equal', value: 'st', effect: 'NoSchedule'},
    ]);
    expect(unified.master_node_selector).toBeUndefined();

    const split = buildK8sCreatePayload({
      ...INITIAL_K8S_WIZARD_FORM,
      name: 'demo-sep',
      host_id: 1,
      image: 'apache/seatunnel:2.3.13',
      deployment_mode: 'separated',
      split_node_scheduling: true,
      master_node_selector_pairs: ['pool=master'],
      worker_node_selector_pairs: ['pool=worker'],
      master_tolerations: [{key: 'm', operator: 'Exists', effect: 'NoSchedule'}],
      worker_tolerations: [{key: 'w', operator: 'Equal', value: '1', effect: 'NoExecute'}],
    });
    expect(split.node_selector).toBeUndefined();
    expect(split.master_node_selector).toEqual({pool: 'master'});
    expect(split.worker_node_selector).toEqual({pool: 'worker'});
    expect(split.master_tolerations).toEqual([
      {key: 'm', operator: 'Exists', effect: 'NoSchedule'},
    ]);
    expect(split.worker_tolerations).toEqual([
      {key: 'w', operator: 'Equal', value: '1', effect: 'NoExecute'},
    ]);
  });
});
