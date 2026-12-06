/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

'use client';

import {CircleAlert, TriangleAlert, Archive, BadgeCheck, CircleCheck, Info, VolumeX} from 'lucide-react';
import type {ReactNode} from 'react';
import {SoftChip} from '@/components/common/layout';

export function SeverityChip({severity, label, className}: {severity: string; label: ReactNode; className?: string}) {
  const normalized = severity.trim().toLowerCase();
  const icon = 'h-3.5 w-3.5';
  if (normalized === 'critical') {
    return <SoftChip tone='rose' className={className}><CircleAlert className={icon} aria-hidden />{label}</SoftChip>;
  }
  if (normalized === 'warning') {
    return <SoftChip tone='amber' className={className}><TriangleAlert className={icon} aria-hidden />{label}</SoftChip>;
  }
  return <SoftChip tone='blue' className={className}><Info className={icon} aria-hidden />{label}</SoftChip>;
}

export type AlertStatusChipStatus = 'firing' | 'acknowledged' | 'silenced' | 'resolved' | 'closed' | string;

export function AlertStatusChip({status, label, className}: {status: AlertStatusChipStatus; label: ReactNode; className?: string}) {
  const icon = 'h-3.5 w-3.5';
  switch (status) {
    case 'firing':
      return (
        <SoftChip tone='rose' className={className}>
          <span className='relative flex h-2 w-2'>
            <span className='motion-safe:animate-ping absolute inline-flex h-full w-full rounded-full bg-rose-400 opacity-75' />
            <span className='relative inline-flex h-2 w-2 rounded-full bg-rose-500' />
          </span>
          {label}
        </SoftChip>
      );
    case 'acknowledged':
      return <SoftChip tone='blue' className={className}><BadgeCheck className={icon} aria-hidden />{label}</SoftChip>;
    case 'silenced':
      return <SoftChip tone='amber' className={className}><VolumeX className={icon} aria-hidden />{label}</SoftChip>;
    case 'resolved':
      return <SoftChip tone='emerald' className={className}><CircleCheck className={icon} aria-hidden />{label}</SoftChip>;
    default:
      return <SoftChip tone='muted' className={className}><Archive className={icon} aria-hidden />{label}</SoftChip>;
  }
}

export function DeliveryChip({status, label, className}: {status: string; label: ReactNode; className?: string}) {
  const icon = 'h-3.5 w-3.5';
  if (status === 'sent') {
    return <SoftChip tone='emerald' className={className}><CircleCheck className={icon} aria-hidden />{label}</SoftChip>;
  }
  if (status === 'failed') {
    return <SoftChip tone='rose' className={className}><CircleAlert className={icon} aria-hidden />{label}</SoftChip>;
  }
  return <SoftChip tone='muted' className={className}>{label}</SoftChip>;
}
