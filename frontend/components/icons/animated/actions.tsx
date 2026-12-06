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

export function AnimatedSettingsIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.gear}>
        <path d='M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z' />
        <circle cx='12' cy='12' r='3' />
      </g>
    </svg>
  );
}

export function AnimatedClock3Icon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <circle cx='12' cy='12' r='10' />
      <path className={styles.clockMinute} d='M12 6v6' />
      <path className={styles.clockHour} d='M12 12h4.5' />
    </svg>
  );
}

export function AnimatedChevronsUpDownIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.nudgeUp)}>
        <path d='m7 9 5-5 5 5' />
      </g>
      <g className={cn(styles.part, styles.nudgeDown)}>
        <path d='m7 15 5 5 5-5' />
      </g>
    </svg>
  );
}

export function AnimatedEyeIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.eyeBlink}>
        <path d='M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0' />
        <circle cx='12' cy='12' r='3' />
      </g>
    </svg>
  );
}

export function AnimatedSaveIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.saveClick}>
        <path d='M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z' />
        <path d='M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7' />
        <path d='M7 3v4a1 1 0 0 0 1 1h7' />
      </g>
    </svg>
  );
}

export function AnimatedUploadIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.nudgeUp)}>
        <path d='M12 3v12' />
        <path d='m17 8-5-5-5 5' />
      </g>
      <path d='M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4' />
    </svg>
  );
}

export function AnimatedDownloadIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.nudgeDown)}>
        <path d='M12 15V3' />
        <path d='m7 10 5 5 5-5' />
      </g>
      <path d='M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4' />
    </svg>
  );
}

export function AnimatedPlayIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.playTriangle)}>
        <polygon points='6 3 20 12 6 21 6 3' />
      </g>
    </svg>
  );
}

export function AnimatedSquareIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.stopPress)}>
        <rect width='18' height='18' x='3' y='3' rx='2' />
      </g>
    </svg>
  );
}

export function AnimatedPlusIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.spin90}>
        <path d='M5 12h14' />
        <path d='M12 5v14' />
      </g>
    </svg>
  );
}

export function AnimatedXIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.spin90}>
        <path d='M18 6 6 18' />
        <path d='m6 6 12 12' />
      </g>
    </svg>
  );
}

export function AnimatedPencilIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.pencilBody}>
        <path d='M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z' />
        <path d='m15 5 4 4' />
      </g>
    </svg>
  );
}

export function AnimatedTrash2Icon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.trashLid}>
        <path d='M3 6h18' />
        <path d='M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2' />
      </g>
      <path d='M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6' />
      <line x1='10' x2='10' y1='11' y2='17' />
      <line x1='14' x2='14' y1='11' y2='17' />
    </svg>
  );
}

export function AnimatedCopyIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2' />
      <g className={cn(styles.part, styles.copyFront)}>
        <rect width='14' height='14' x='8' y='8' rx='2' ry='2' />
      </g>
    </svg>
  );
}

export function AnimatedCopyPlusIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2' />
      <g className={cn(styles.part, styles.copyFront)}>
        <rect width='14' height='14' x='8' y='8' rx='2' ry='2' />
        <g className={styles.copyPlusMark}>
          <line x1='15' x2='15' y1='12' y2='18' />
          <line x1='12' x2='18' y1='15' y2='15' />
        </g>
      </g>
    </svg>
  );
}

export function AnimatedCalendarClockIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M21 7.5V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h3.5' />
      <path d='M16 2v4' />
      <path d='M8 2v4' />
      <path d='M3 10h5' />
      <circle cx='16' cy='16' r='6' />
      <path className={styles.calClockMinute} d='M16 14v2.3' />
      <path className={styles.calClockHour} d='M16 16.3l1.5 1.2' />
    </svg>
  );
}

export function AnimatedExternalLinkIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6' />
      <g className={cn(styles.part, styles.diagOutTR)}>
        <path d='M15 3h6v6' />
        <path d='M10 14 21 3' />
      </g>
    </svg>
  );
}

export function AnimatedSquareArrowOutUpRightIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M21 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h6' />
      <g className={cn(styles.part, styles.diagOutTR)}>
        <path d='m21 3-9 9' />
        <path d='M15 3h6v6' />
      </g>
    </svg>
  );
}

export function AnimatedHistoryIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.spinCcw)}>
        <path d='M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8' />
        <path d='M3 3v5h5' />
      </g>
      <path d='M12 7v5l4 2' />
    </svg>
  );
}

export function AnimatedFileTextIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z' />
      <path d='M14 2v4a2 2 0 0 0 2 2h4' />
      <g className={cn(styles.part, styles.lineSlideA)}>
        <path d='M10 9H8' />
        <path d='M16 13H8' />
      </g>
      <g className={cn(styles.part, styles.lineSlideB)}>
        <path d='M16 17H8' />
      </g>
    </svg>
  );
}

export function AnimatedMoreHorizontalIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.dot, styles.dotA)}>
        <circle cx='5' cy='12' r='1' />
      </g>
      <g className={cn(styles.dot, styles.dotB)}>
        <circle cx='12' cy='12' r='1' />
      </g>
      <g className={cn(styles.dot, styles.dotC)}>
        <circle cx='19' cy='12' r='1' />
      </g>
    </svg>
  );
}

export function AnimatedLockIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.lockShackle}>
        <path d='M7 11V7a5 5 0 0 1 10 0v4' />
      </g>
      <rect width='18' height='11' x='3' y='11' rx='2' ry='2' />
    </svg>
  );
}

export function AnimatedGlobeIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.globeSpin)}>
        <circle cx='12' cy='12' r='10' />
        <path d='M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20' />
        <path d='M2 12h20' />
      </g>
    </svg>
  );
}

export function AnimatedRefreshCwIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.spin180}>
        <path d='M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8' />
        <path d='M21 3v5h-5' />
        <path d='M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16' />
        <path d='M8 16H3v5' />
      </g>
    </svg>
  );
}

export function AnimatedSlidersHorizontalIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <line x1='21' x2='14' y1='4' y2='4' />
      <line x1='10' x2='3' y1='4' y2='4' />
      <line x1='21' x2='12' y1='12' y2='12' />
      <line x1='8' x2='3' y1='12' y2='12' />
      <line x1='21' x2='16' y1='20' y2='20' />
      <line x1='12' x2='3' y1='20' y2='20' />
      <g className={cn(styles.part, styles.sliderHandleA)}>
        <line x1='14' x2='14' y1='2' y2='6' />
      </g>
      <g className={cn(styles.part, styles.sliderHandleB)}>
        <line x1='8' x2='8' y1='10' y2='14' />
      </g>
      <g className={cn(styles.part, styles.sliderHandleC)}>
        <line x1='16' x2='16' y1='18' y2='22' />
      </g>
    </svg>
  );
}

export function AnimatedArrowUpRightIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.arrowUpRightMove)}>
        <path d='M7 7h10v10' />
        <path d='M7 17 17 7' />
      </g>
    </svg>
  );
}

export function AnimatedLogOutIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4' />
      <g className={cn(styles.part, styles.logoutArrow)}>
        <path d='m16 17 5-5-5-5' />
        <path d='M21 12H9' />
      </g>
    </svg>
  );
}

export function AnimatedTable2Icon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.viewTile)}>
        <path d='M9 3H5a2 2 0 0 0-2 2v4m6-6h10a2 2 0 0 1 2 2v4M9 3v18m0 0h10a2 2 0 0 0 2-2V9M9 21H5a2 2 0 0 1-2-2V9m0 0h18' />
      </g>
    </svg>
  );
}

export function AnimatedLayoutGridIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.viewTile)}>
        <rect width='7' height='7' x='3' y='3' rx='1' />
        <rect width='7' height='7' x='14' y='3' rx='1' />
        <rect width='7' height='7' x='14' y='14' rx='1' />
        <rect width='7' height='7' x='3' y='14' rx='1' />
      </g>
    </svg>
  );
}
