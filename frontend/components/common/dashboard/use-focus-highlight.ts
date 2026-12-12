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

import {useEffect, useRef, useState} from 'react';
import type {DashboardFocusMetric} from '@/lib/observability-links';

const HIGHLIGHT_DURATION_MS = 2200;

export const FOCUS_HIGHLIGHT_CLASS =
  'ring-2 ring-primary/50 bg-primary/[0.03] transition-[box-shadow,background-color] duration-500';

export function useFocusPanelHighlight(
  focus: DashboardFocusMetric | '',
  ready: boolean,
  scopeKey: string,
): DashboardFocusMetric | '' {
  const [activeFocus, setActiveFocus] = useState<DashboardFocusMetric | ''>('');
  const handledKeyRef = useRef<string>('');

  useEffect(() => {
    if (!focus || !ready) {
      return;
    }
    const signature = `${scopeKey}:${focus}`;
    if (handledKeyRef.current === signature) {
      return;
    }
    handledKeyRef.current = signature;

    const target = document.querySelector<HTMLElement>(
      `[data-focus-metric="${focus}"]`,
    );
    if (target && typeof target.scrollIntoView === 'function') {
      const reducedMotion =
        typeof window !== 'undefined' &&
        typeof window.matchMedia === 'function' &&
        window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      target.scrollIntoView({
        behavior: reducedMotion ? 'auto' : 'smooth',
        block: 'center',
      });
    }

    setActiveFocus(focus);
    const timer = window.setTimeout(() => {
      setActiveFocus('');
    }, HIGHLIGHT_DURATION_MS);
    return () => window.clearTimeout(timer);
  }, [focus, ready, scopeKey]);

  return activeFocus;
}
