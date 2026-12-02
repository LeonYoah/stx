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

import {useState, type ReactNode} from 'react';
import {AnimatePresence, motion, useReducedMotion} from 'motion/react';

const EXPAND_TRANSITION = {
  type: 'tween' as const,
  duration: 0.18,
  ease: [0.22, 1, 0.36, 1] as const,
};

const COLLAPSE_TRANSITION = {
  type: 'tween' as const,
  duration: 0.14,
  ease: 'easeIn' as const,
};

const INSTANT_TRANSITION = {duration: 0.01};

export interface CollapsiblePanelProps {
  open: boolean;
  className?: string;
  children: ReactNode;
}

export function CollapsiblePanel({
  open,
  className,
  children,
}: CollapsiblePanelProps) {
  const reduceMotion = useReducedMotion() ?? false;
  const [settledOpen, setSettledOpen] = useState(open);
  const [prevOpen, setPrevOpen] = useState(open);

  if (open !== prevOpen) {
    setPrevOpen(open);
    if (!open || !reduceMotion) {
      setSettledOpen(false);
    } else {
      setSettledOpen(true);
    }
  }

  return (
    <AnimatePresence initial={false}>
      {open ? (
        <motion.div
          key='collapsible-panel'
          initial={reduceMotion ? {opacity: 0} : {height: 0, opacity: 0}}
          animate={
            reduceMotion
              ? {opacity: 1, transition: INSTANT_TRANSITION}
              : {height: 'auto', opacity: 1, transition: EXPAND_TRANSITION}
          }
          exit={
            reduceMotion
              ? {opacity: 0, transition: INSTANT_TRANSITION}
              : {height: 0, opacity: 0, transition: COLLAPSE_TRANSITION}
          }
          style={{overflow: settledOpen ? 'visible' : 'hidden'}}
          onAnimationComplete={() => {
            if (open) {
              setSettledOpen(true);
            }
          }}
        >
          <div className={className}>{children}</div>
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}
