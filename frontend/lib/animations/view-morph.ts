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

import {useEffect, useMemo, useState} from 'react';
import {useReducedMotion, type Transition} from 'motion/react';

export const VIEW_MORPH_TRANSITION: Transition = {
  type: 'tween',
  duration: 0.2,
  ease: [0.22, 1, 0.36, 1],
};

export const VIEW_SWITCH_FADE_TRANSITION: Transition = {
  type: 'tween',
  duration: 0.16,
  ease: [0.22, 1, 0.36, 1],
};

export const VIEW_MORPH_SETTLE_MS = 240;

const VIEW_MORPH_INSTANT: Transition = {duration: 0.01};

export interface ViewMorph {
  id: (itemId: string, part?: string) => string | undefined;
  layout: boolean;
  positionLayout: 'position' | false;
  layoutDependency: string | undefined;
  transition: Transition;
  morphing: boolean;
  fadeInitial: {opacity: number; y?: number} | false;
  fadeAnimate: {opacity: number; y: number};
  fadeTransition: Transition;
}

export function useViewMorph(scope: string, viewKey?: string): ViewMorph {
  const reduceMotion = useReducedMotion() ?? false;
  const [prevViewKey, setPrevViewKey] = useState(viewKey);
  const [morphing, setMorphing] = useState(false);

  if (viewKey !== undefined && viewKey !== prevViewKey) {
    setPrevViewKey(viewKey);
    if (!reduceMotion) {
      setMorphing(true);
    }
  }

  useEffect(() => {
    if (!morphing) {
      return;
    }
    const timer = window.setTimeout(() => {
      setMorphing(false);
    }, VIEW_MORPH_SETTLE_MS);
    return () => window.clearTimeout(timer);
  }, [morphing, viewKey]);

  const activeMorphing = !reduceMotion && morphing;

  return useMemo(
    () => ({
      id: (itemId: string, part?: string) =>
        reduceMotion
          ? undefined
          : `${scope}-item-${itemId}${part ? `-${part}` : ''}`,
      layout: !reduceMotion,
      positionLayout: reduceMotion ? false : 'position',
      layoutDependency: viewKey,
      transition: reduceMotion ? VIEW_MORPH_INSTANT : VIEW_MORPH_TRANSITION,
      morphing: activeMorphing,
      fadeInitial: activeMorphing ? {opacity: 0, y: 4} : false,
      fadeAnimate: {opacity: 1, y: 0},
      fadeTransition: reduceMotion
        ? VIEW_MORPH_INSTANT
        : VIEW_SWITCH_FADE_TRANSITION,
    }),
    [activeMorphing, reduceMotion, scope, viewKey],
  );
}
