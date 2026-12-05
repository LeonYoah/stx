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

import type {ComponentType, CSSProperties} from 'react';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {cn} from '@/lib/utils';

const COMPACT_SCOPE: CSSProperties = {
  ['--radius-control' as string]: '0.875rem',
  ['--control-height-sm' as string]: '1.875rem',
};

export interface ViewToggleOption {
  value: string;

  icon: ComponentType<{className?: string; 'aria-hidden'?: boolean | 'true' | 'false'}>;
  ariaLabel: string;
  testId?: string;
}

export function ViewToggle({
  label,
  value,
  onValueChange,
  options,
  className,
  testId,
}: {

  label: string;
  value: string;
  onValueChange: (value: string) => void;
  options: ViewToggleOption[];
  className?: string;
  testId?: string;
}) {
  return (
    <span
      className={cn('inline-flex', className)}
      style={COMPACT_SCOPE}
      data-testid={testId}
    >
      <SegmentedControl
        label={label}
        value={value}
        onValueChange={onValueChange}
        options={options.map((option) => {
          const Icon = option.icon;
          return {
            value: option.value,
            label: <Icon className='size-4' aria-hidden />,
            ariaLabel: option.ariaLabel,
            testId: option.testId,
          };
        })}
      />
    </span>
  );
}
