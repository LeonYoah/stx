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

import {useMemo} from 'react';
import {useTranslations} from 'next-intl';
import {Combobox} from '@/components/arc/combobox/combobox';
import {isSoleDefaultCluster} from '@/lib/cluster-preference';
import {getClusterCapabilities} from '@/lib/cluster-capabilities';
import type {DiagnosticsClusterOption} from '@/lib/services/diagnostics';
import {cn} from '@/lib/utils';
import layout from '@/components/common/layout/list-detail.module.css';

const ALL_VALUE = '__all__';

export interface DiagnosticsClusterFilterProps {
  value?: number;
  clusterOptions: DiagnosticsClusterOption[];
  onChange?: (clusterId: number | undefined) => void;
}

export function DiagnosticsClusterFilter({
  value,
  clusterOptions,
  onChange,
}: DiagnosticsClusterFilterProps) {
  const t = useTranslations('diagnosticsCenter.filters');
  const tCluster = useTranslations('cluster');

  const options = useMemo(
    () => [
      {value: ALL_VALUE, label: t('allClusters')},
      ...clusterOptions.map((cluster) => {
        const caps = cluster.infra_type
          ? getClusterCapabilities(cluster.infra_type)
          : null;
        const modeTag = caps
          ? caps.isK8sAppTemplate
            ? tCluster('k8s.deployModeShortApp')
            : caps.isK8sSession
              ? tCluster('k8s.deployModeShortSession')
              : caps.isBareMetal
                ? tCluster('k8s.deployModeShortBareMetal')
                : ''
          : '';
        const defaultTag = isSoleDefaultCluster(
          clusterOptions.map((item) => ({id: item.cluster_id})),
          cluster.cluster_id,
        )
          ? ` · ${tCluster('defaultBadge')}`
          : '';
        return {
          value: String(cluster.cluster_id),
          label: `${cluster.cluster_name}${modeTag ? ` · ${modeTag}` : ''}${defaultTag}`,
        };
      }),
    ],
    [clusterOptions, t, tCluster],
  );

  const selectedLabel = options.find((o) =>
    value ? o.value === String(value) : o.value === ALL_VALUE,
  )?.label;

  return (
    <div className={cn(layout.filterCtrl, layout.filterWmd)}>
      <Combobox
        label={t('cluster')}
        value={value ? String(value) : ALL_VALUE}
        onValueChange={(next) => {
          const parsed = Number.parseInt(next, 10);
          onChange?.(
            next === ALL_VALUE || !Number.isFinite(parsed) || parsed <= 0
              ? undefined
              : parsed,
          );
        }}
        displayValue={value ? undefined : t('cluster')}
        placeholder={t('cluster')}
        emptyMessage={t('noClusterMatch')}
        options={options}
        title={selectedLabel}
        data-testid='diagnostics-cluster-filter'
      />
    </div>
  );
}
