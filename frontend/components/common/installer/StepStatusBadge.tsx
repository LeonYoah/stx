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

import { cn } from '@/lib/utils';
import {
  CircleCheck,
  Circle,
  Loader2,
  CircleX,
  SkipForward,
} from 'lucide-react';
import type { StepStatus } from '@/lib/services/installer/types';

interface StepStatusBadgeProps {

  status: StepStatus;

  showLabel?: boolean;

  className?: string;

  size?: 'sm' | 'md' | 'lg';
}

const statusConfig: Record<
  StepStatus,
  {
    icon: React.ComponentType<{ className?: string }>;
    label: string;
    labelZh: string;
    bgColor: string;
    textColor: string;
    iconColor: string;
  }
> = {
  pending: {
    icon: Circle,
    label: 'Pending',
    labelZh: '等待中',
    bgColor: 'bg-muted',
    textColor: 'text-muted-foreground',
    iconColor: 'text-muted-foreground',
  },
  running: {
    icon: Loader2,
    label: 'Running',
    labelZh: '运行中',
    bgColor: 'bg-blue-100 dark:bg-blue-900/30',
    textColor: 'text-blue-700 dark:text-blue-300',
    iconColor: 'text-blue-500 animate-spin',
  },
  success: {
    icon: CircleCheck,
    label: 'Success',
    labelZh: '成功',
    bgColor: 'bg-green-100 dark:bg-green-900/30',
    textColor: 'text-green-700 dark:text-green-300',
    iconColor: 'text-green-500',
  },
  failed: {
    icon: CircleX,
    label: 'Failed',
    labelZh: '失败',
    bgColor: 'bg-red-100 dark:bg-red-900/30',
    textColor: 'text-red-700 dark:text-red-300',
    iconColor: 'text-red-500',
  },
  skipped: {
    icon: SkipForward,
    label: 'Skipped',
    labelZh: '已跳过',
    bgColor: 'bg-gray-100 dark:bg-gray-800',
    textColor: 'text-gray-600 dark:text-gray-400',
    iconColor: 'text-gray-400',
  },
};

const sizeConfig = {
  sm: {
    badge: 'px-1.5 py-0.5 text-xs',
    icon: 'size-3.5',
    gap: 'gap-1',
  },
  md: {
    badge: 'px-2 py-1 text-sm',
    icon: 'h-4 w-4',
    gap: 'gap-1.5',
  },
  lg: {
    badge: 'px-3 py-1.5 text-base',
    icon: 'h-5 w-5',
    gap: 'gap-2',
  },
};

export function StepStatusBadge({
  status,
  showLabel = true,
  className,
  size = 'md',
}: StepStatusBadgeProps) {
  const config = statusConfig[status];
  const sizeStyles = sizeConfig[size];
  const Icon = config.icon;

  return (
    <span
      className={cn(
        'inline-flex items-center rounded-full font-medium',
        sizeStyles.badge,
        sizeStyles.gap,
        config.bgColor,
        config.textColor,
        className
      )}
    >
      <Icon className={cn(sizeStyles.icon, config.iconColor)} />
      {showLabel && <span>{config.label}</span>}
    </span>
  );
}

export function StepStatusIcon({
  status,
  className,
  size = 'md',
}: Omit<StepStatusBadgeProps, 'showLabel'>) {
  const config = statusConfig[status];
  const sizeStyles = sizeConfig[size];
  const Icon = config.icon;

  return <Icon className={cn(sizeStyles.icon, config.iconColor, className)} />;
}

export default StepStatusBadge;
