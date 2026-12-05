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

export function AnimatedLayersIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.layerTop)}>
        <path d='M12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83z' />
      </g>
      <path d='M2 12a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 1.65 0l8.58-3.9A1 1 0 0 0 22 12' />
      <g className={cn(styles.part, styles.layerBottom)}>
        <path d='M2 17a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 1.65 0l8.58-3.9A1 1 0 0 0 22 17' />
      </g>
    </svg>
  );
}

export function AnimatedPackageIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.packageBody}>
        <path d='M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73z' />
        <path d='M12 22V12' />
        <polyline points='3.29 7 12 12 20.71 7' />
        <path d='m7.5 4.27 9 5.15' />
      </g>
    </svg>
  );
}

export function AnimatedBellRingIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.bellArcLeft}>
        <path d='M4 2C2.8 3.7 2 5.7 2 8' />
      </g>
      <g className={styles.bellArcRight}>
        <path d='M22 8c0-2.3-.8-4.3-2-6' />
      </g>
      <g className={styles.bellBody}>
        <path d='M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326' />
        <path d='M10.268 21a2 2 0 0 0 3.464 0' />
      </g>
    </svg>
  );
}

export function AnimatedScrollTextIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.scrollBody)}>
        <path d='M19 17V5a2 2 0 0 0-2-2H4' />
        <path d='M8 21h12a2 2 0 0 0 2-2v-1a1 1 0 0 0-1-1H11a1 1 0 0 0-1 1v1a2 2 0 1 1-4 0V5a2 2 0 1 0-4 0v2a1 1 0 0 0 1 1h3' />
      </g>
      <g className={cn(styles.part, styles.lineSlideA)}>
        <path d='M15 8h-5' />
      </g>
      <g className={cn(styles.part, styles.lineSlideB)}>
        <path d='M15 12h-5' />
      </g>
    </svg>
  );
}

export function AnimatedUsersIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.userPrimary)}>
        <path d='M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2' />
        <circle cx='9' cy='7' r='4' />
      </g>
      <g className={cn(styles.part, styles.userSecondary)}>
        <path d='M16 3.128a4 4 0 0 1 0 7.744' />
        <path d='M22 21v-2a4 4 0 0 0-3-3.87' />
      </g>
    </svg>
  );
}

export function AnimatedUserIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2' />
      <g className={cn(styles.part, styles.profileHead)}>
        <circle cx='12' cy='7' r='4' />
      </g>
    </svg>
  );
}

export function AnimatedSquareTerminalIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <rect width='18' height='18' x='3' y='3' rx='2' ry='2' />
      <g className={cn(styles.part, styles.terminalPrompt)}>
        <path d='m7 11 2-2-2-2' />
      </g>
      <path className={styles.terminalCursor} d='M11 13h4' />
    </svg>
  );
}

export function AnimatedPanelBottomOpenIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <rect width='18' height='18' x='3' y='3' rx='2' />
      <path d='M3 15h18' />
      <g className={cn(styles.part, styles.panelBottomArrow)}>
        <path d='m9 10 3-3 3 3' />
      </g>
    </svg>
  );
}

export function AnimatedPuzzleIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.puzzleBody)}>
        <path d='M15.39 4.39a1 1 0 0 0 1.68-.474 2.5 2.5 0 1 1 3.014 3.015 1 1 0 0 0-.474 1.68l1.683 1.682a2.414 2.414 0 0 1 0 3.414L19.61 15.39a1 1 0 0 1-1.68-.474 2.5 2.5 0 1 0-3.014 3.015 1 1 0 0 1 .474 1.68l-1.683 1.682a2.414 2.414 0 0 1-3.414 0L8.61 19.61a1 1 0 0 0-1.68.474 2.5 2.5 0 1 1-3.014-3.015 1 1 0 0 0 .474-1.68l-1.683-1.682a2.414 2.414 0 0 1 0-3.414L4.39 8.61a1 1 0 0 1 1.68.474 2.5 2.5 0 1 0 3.014-3.015 1 1 0 0 1-.474-1.68l1.683-1.682a2.414 2.414 0 0 1 3.414 0z' />
      </g>
    </svg>
  );
}

export function AnimatedScanSearchIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.scanCorners)}>
        <path d='M3 7V5a2 2 0 0 1 2-2h2' />
        <path d='M17 3h2a2 2 0 0 1 2 2v2' />
        <path d='M21 17v2a2 2 0 0 1-2 2h-2' />
        <path d='M7 21H5a2 2 0 0 1-2-2v-2' />
      </g>
      <g className={cn(styles.part, styles.scanLens)}>
        <circle cx='12' cy='12' r='3' />
        <path d='m16 16-1.9-1.9' />
      </g>
    </svg>
  );
}

export function AnimatedTerminalIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.terminalPrompt)}>
        <path d='m4 17 6-6-6-6' />
      </g>
      <path className={styles.terminalCursor} d='M12 19h8' />
    </svg>
  );
}

export function AnimatedKeyRoundIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.keyBody)}>
        <path d='M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z' />
        <circle cx='16.5' cy='7.5' r='.5' fill='currentColor' />
      </g>
    </svg>
  );
}

export function AnimatedServerIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.serverTop)}>
        <rect width='20' height='8' x='2' y='2' rx='2' ry='2' />
        <line x1='6' x2='6.01' y1='6' y2='6' />
      </g>
      <g className={cn(styles.part, styles.serverBottom)}>
        <rect width='20' height='8' x='2' y='14' rx='2' ry='2' />
        <line x1='6' x2='6.01' y1='18' y2='18' />
      </g>
    </svg>
  );
}

export function AnimatedArrowUpCircleIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <circle cx='12' cy='12' r='10' />
      <g className={cn(styles.part, styles.arrowUpCircleArrow)}>
        <path d='m16 12-4-4-4 4' />
        <path d='M12 16V8' />
      </g>
    </svg>
  );
}
