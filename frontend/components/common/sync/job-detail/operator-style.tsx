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

import {ArrowRightFromLine, ArrowRightToLine, Box, Shuffle} from 'lucide-react';
import {
  AnimatedArrowRightFromLineIcon,
  AnimatedArrowRightToLineIcon,
  AnimatedShuffleIcon,
} from '@/components/icons/animated';
import {cn} from '@/lib/utils';
import type {DagTheme} from './dag-model';

function operatorStyle(type: string) {
  switch (type.trim().toLowerCase()) {
    case 'source':
      return {
        icon: ArrowRightFromLine,
        animatedIcon: AnimatedArrowRightFromLineIcon,
        tint: 'text-blue-600 dark:text-blue-400',
        badge:
          'border-blue-500/30 bg-blue-500/10 text-blue-700 dark:text-blue-300',
        light: 'var(--color-blue-600)',
        dark: 'var(--color-blue-400)',
      };
    case 'transform':
      return {
        icon: Shuffle,
        animatedIcon: AnimatedShuffleIcon,
        tint: 'text-purple-600 dark:text-purple-400',
        badge:
          'border-purple-500/30 bg-purple-500/10 text-purple-700 dark:text-purple-300',
        light: 'var(--color-purple-600)',
        dark: 'var(--color-purple-400)',
      };
    case 'sink':
      return {
        icon: ArrowRightToLine,
        animatedIcon: AnimatedArrowRightToLineIcon,
        tint: 'text-cyan-700 dark:text-cyan-400',
        badge:
          'border-cyan-500/30 bg-cyan-500/10 text-cyan-800 dark:text-cyan-300',
        light: 'var(--color-cyan-700)',
        dark: 'var(--color-cyan-400)',
      };
    default:
      return {
        icon: Box,
        animatedIcon: Box,
        tint: 'text-muted-foreground',
        badge: 'border-border bg-muted text-muted-foreground',
        light: 'var(--muted-foreground)',
        dark: 'var(--muted-foreground)',
      };
  }
}

export function operatorBadgeTone(type: string) {
  return operatorStyle(type).badge;
}

export function operatorAccent(type: string, theme: DagTheme = 'light') {
  return operatorStyle(type)[theme];
}

export function OperatorIcon({
  type,
  className,
  animated = false,
}: {
  type: string;
  className?: string;
  animated?: boolean;
}) {
  const style = operatorStyle(type);
  const Icon = animated ? style.animatedIcon : style.icon;
  return (
    <Icon
      aria-hidden
      className={cn('size-3.5 shrink-0', style.tint, className)}
    />
  );
}
