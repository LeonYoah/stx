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
import {useTranslations} from 'next-intl';
import {Select} from '@/components/arc/select/select';
import {SoftChip} from '@/components/common/layout';
import {isProduction} from '../sync/environment';

export const variableEnvironments = ['dev', 'test', 'prod'] as const;
export function environmentLabelKey(environment?: string) {
  if (isProduction({environment})) {
    return 'production';
  }
  return environment === 'dev'
    ? 'developmentEnv'
    : environment === 'test'
      ? 'testEnv'
      : 'unsetEnv';
}
export function EnvironmentPicker({
  value,
  onChange,
  host = false,
}: {
  host?: boolean;
  value?: string;
  onChange: (value: string) => void;
}) {
  const t = useTranslations('workbenchStudio');
  return (
    <Select
      label={host ? t('hostEnvironment') : t('clusterEnvironment')}
      options={['', ...variableEnvironments].map((env) => ({
        value: env || 'none',
        label: t(environmentLabelKey(env)),
      }))}
      value={value || 'none'}
      onValueChange={(v) => onChange(v === 'none' ? '' : v)}
    />
  );
}
export function EnvironmentBadge({environment}: {environment?: string}) {
  const t = useTranslations('workbenchStudio');
  return (
    <SoftChip
      tone={
        isProduction({environment}) ? 'rose' : environment ? 'blue' : 'muted'
      }
    >
      {t(environmentLabelKey(environment))}
    </SoftChip>
  );
}
