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

import {forwardRef, useState, type ReactNode} from 'react';
import {
  AnimatePresence,
  motion,
  useIsPresent,
  useReducedMotion,
  type Variants,
} from 'motion/react';
import {motionTokens} from '@/components/arc/lib/motion-tokens';
import {cn} from '@/lib/utils';

export type SegmentedPanelDirection = 1 | -1;

export function resolveSegmentedPanelDirection(
  order: readonly string[],
  fromKey: string,
  toKey: string,
  fallback: SegmentedPanelDirection = 1,
): SegmentedPanelDirection {
  const from = order.indexOf(fromKey);
  const to = order.indexOf(toKey);
  if (from < 0 || to < 0 || from === to) {
    return fallback;
  }
  return to > from ? 1 : -1;
}

const panelMotion: Variants = {
  enter: (direction: number) => ({opacity: 0, x: direction * 8}),
  center: {
    opacity: 1,
    x: 0,
    transition: {
      opacity: {
        duration: motionTokens.duration.standard,
        ease: [...motionTokens.ease.enter],
      },
      x: motionTokens.spring.smooth,
    },
  },
  exit: (direction: number) => ({
    opacity: 0,
    x: direction * -6,
    transition: {
      duration: motionTokens.duration.instant,
      ease: [...motionTokens.ease.standard],
    },
  }),
};

const panelFade: Variants = {
  enter: {opacity: 0, x: 0},
  center: {
    opacity: 1,
    x: 0,
    transition: {duration: motionTokens.duration.instant},
  },
  exit: {
    opacity: 0,
    x: 0,
    transition: {duration: motionTokens.duration.instant},
  },
};

const SegmentedPanelFrame = forwardRef<
  HTMLDivElement,
  {
    panelKey: string;
    direction: SegmentedPanelDirection;
    reduced: boolean;
    className?: string;
    children: ReactNode;
  }
>(function SegmentedPanelFrame(
  {panelKey, direction, reduced, className, children},
  ref,
) {
  const isPresent = useIsPresent();

  return (
    <motion.div
      ref={ref}
      custom={direction}
      variants={reduced ? panelFade : panelMotion}
      initial='enter'
      animate='center'
      exit='exit'
      inert={!isPresent}
      aria-hidden={isPresent ? undefined : true}
      data-testid='segmented-panel-frame'
      data-panel-key={panelKey}
      data-panel-direction={String(direction)}
      data-panel-state={isPresent ? 'active' : 'exiting'}
      className={cn(
        'w-full min-w-0',
        !isPresent && 'pointer-events-none select-none',
        className,
      )}
    >
      {children}
    </motion.div>
  );
});

export interface SegmentedPanelTransitionProps {
  activeKey: string;
  order: readonly string[];
  className?: string;
  panelClassName?: string;
  children: ReactNode;
}

export function SegmentedPanelTransition({
  activeKey,
  order,
  className,
  panelClassName,
  children,
}: SegmentedPanelTransitionProps) {
  const reduced = useReducedMotion() ?? false;
  const [transitionState, setTransitionState] = useState<{
    key: string;
    direction: SegmentedPanelDirection;
  }>({key: activeKey, direction: 1});

  let direction = transitionState.direction;
  if (transitionState.key !== activeKey) {
    direction = resolveSegmentedPanelDirection(
      order,
      transitionState.key,
      activeKey,
      transitionState.direction,
    );
    setTransitionState({key: activeKey, direction});
  }

  return (
    <div
      className={cn('relative min-w-0 overflow-x-clip', className)}
      data-panel-transition-direction={String(direction)}
    >
      <AnimatePresence initial={false} mode='popLayout' custom={direction}>
        <SegmentedPanelFrame
          key={activeKey}
          panelKey={activeKey}
          direction={direction}
          reduced={reduced}
          className={panelClassName}
        >
          {children}
        </SegmentedPanelFrame>
      </AnimatePresence>
    </div>
  );
}
