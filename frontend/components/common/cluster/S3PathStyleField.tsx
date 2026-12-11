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
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';

export type S3PathStyleChoice = 'auto' | 'path' | 'virtual';

export function S3PathStyleField({
  value,
  onChange,
  testIdPrefix,
}: {
  value: S3PathStyleChoice;
  onChange: (value: S3PathStyleChoice) => void;
  testIdPrefix: string;
}) {
  const t = useTranslations();
  return (
    <div className='space-y-1'>
      <span className='block text-xs font-medium text-foreground'>
        {t('installer.s3PathStyleAccess')}
      </span>
      <SegmentedControl
        label={t('installer.s3PathStyleAccess')}
        value={value}
        onValueChange={(next) => onChange(next as S3PathStyleChoice)}
        options={[
          {value: 'auto', label: t('installer.s3PathStyleAuto'), testId: `${testIdPrefix}-auto`},
          {value: 'path', label: t('installer.s3PathStylePath'), testId: `${testIdPrefix}-path`},
          {value: 'virtual', label: t('installer.s3PathStyleVirtual'), testId: `${testIdPrefix}-virtual`},
        ]}
      />
      <p className='text-xs text-muted-foreground'>
        {t('installer.s3PathStyleHint')}
      </p>
    </div>
  );
}
