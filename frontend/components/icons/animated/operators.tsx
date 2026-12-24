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

import {cn} from '@/lib/utils';
import {BASE_SVG_PROPS, type AnimatedIconProps} from './base';
import styles from './motion.module.css';

export function AnimatedArrowRightFromLineIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M3 5v14' />
      <path
        className={cn(styles.part, styles.operatorArrow)}
        d='M7 12h14m-6-6 6 6-6 6'
      />
    </svg>
  );
}

export function AnimatedShuffleIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path
        className={cn(styles.part, styles.shuffleUp)}
        d='M2 18h2c5 0 7-12 12-12h6m-4-4 4 4-4 4'
      />
      <path
        className={cn(styles.part, styles.shuffleDown)}
        d='M2 6h2q2 0 4 2.5M12 15q2 3 4 3h6m-4-4 4 4-4 4'
      />
    </svg>
  );
}

export function AnimatedArrowRightToLineIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path
        className={cn(styles.part, styles.operatorArrow)}
        d='M3 12h14m-6-6 6 6-6 6'
      />
      <path d='M21 5v14' />
    </svg>
  );
}
