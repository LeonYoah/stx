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

import type {SVGProps} from 'react';
import {cn} from '@/lib/utils';
import styles from './animated-icons.module.css';

type AnimatedIconProps = SVGProps<SVGSVGElement>;

const BASE_SVG_PROPS = {
  xmlns: 'http://www.w3.org/2000/svg',
  viewBox: '0 0 24 24',
  fill: 'none',
  stroke: 'currentColor',
  strokeWidth: 2,
  strokeLinecap: 'round' as const,
  strokeLinejoin: 'round' as const,
  'aria-hidden': true as const,
};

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

export function AnimatedBugPlayIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.bugBody)}>
        <path d='M14.12 3.88 16 2' />
        <path d='M18 11a4 4 0 0 0-4-4h-4a4 4 0 0 0-4 4v3a6.1 6.1 0 0 0 2 4.5' />
        <path d='M20.97 5c0 2.1-1.6 3.8-3.5 4' />
        <path d='M3 21c0-2.1 1.7-3.9 3.8-4' />
        <path d='M6 13H2' />
        <path d='M6.53 9C4.6 8.8 3 7.1 3 5' />
        <path d='m8 2 1.88 1.88' />
        <path d='M9 7.13v-1a3.003 3.003 0 1 1 6 0v1' />
      </g>
      <g className={cn(styles.part, styles.playTriangle)}>
        <path d='M12.765 21.522a.5.5 0 0 1-.765-.424v-8.196a.5.5 0 0 1 .765-.424l5.878 3.674a1 1 0 0 1 0 1.696z' />
      </g>
    </svg>
  );
}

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

export function AnimatedFileStackIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.stackBack}>
        <path d='M3 12v8.8c0 .3.2.6.4.8.2.2.5.4.8.4H11' />
      </g>
      <path d='M7 8v8.8c0 .3.2.6.4.8.2.2.5.4.8.4H15' />
      <g className={styles.stackFront}>
        <path d='M21 7h-3a2 2 0 0 1-2-2V2' />
        <path d='M21 6v6.5c0 .8-.7 1.5-1.5 1.5h-7c-.8 0-1.5-.7-1.5-1.5v-9c0-.8.7-1.5 1.5-1.5H17Z' />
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

export function AnimatedTagsIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.tagBack}>
        <path d='m15 5 6.3 6.3a2.4 2.4 0 0 1 0 3.4L17 19' />
      </g>
      <g className={styles.tagFront}>
        <path d='M9.586 5.586A2 2 0 0 0 8.172 5H3a1 1 0 0 0-1 1v5.172a2 2 0 0 0 .586 1.414L8.29 18.29a2.426 2.426 0 0 0 3.42 0l3.58-3.58a2.426 2.426 0 0 0 0-3.42z' />
        <circle cx='6.5' cy='9.5' r='.5' fill='currentColor' />
      </g>
    </svg>
  );
}

export function AnimatedBracesIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={styles.braceLeft}>
        <path d='M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5c0 1.1.9 2 2 2h1' />
      </g>
      <g className={styles.braceRight}>
        <path d='M16 21h1a2 2 0 0 0 2-2v-5c0-1.1.9-2 2-2a2 2 0 0 1-2-2V5a2 2 0 0 0-2-2h-1' />
      </g>
    </svg>
  );
}

export function AnimatedFolderPlusIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z' />
      <g className={styles.folderPlusMark}>
        <path d='M12 10v6' />
        <path d='M9 13h6' />
      </g>
    </svg>
  );
}

export function AnimatedFilePlus2Icon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M4 22h14a2 2 0 0 0 2-2V7l-5-5H6a2 2 0 0 0-2 2v4' />
      <path d='M14 2v4a2 2 0 0 0 2 2h4' />
      <g className={styles.filePlusMark}>
        <path d='M3 15h6' />
        <path d='M6 12v6' />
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

export function AnimatedRotateCcwIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.spinCcw)}>
        <path d='M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8' />
        <path d='M3 3v5h5' />
      </g>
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

export function AnimatedPlugZapIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.plugIn)}>
        <path d='M6.3 20.3a2.4 2.4 0 0 0 3.4 0L12 18l-6-6-2.3 2.3a2.4 2.4 0 0 0 0 3.4Z' />
        <path d='m2 22 3-3' />
        <path d='M7.5 13.5 10 11' />
        <path d='M10.5 16.5 13 14' />
      </g>
      <g className={cn(styles.part, styles.zapBolt)}>
        <path d='m18 3-4 4h6l-4 4' />
      </g>
    </svg>
  );
}

export function AnimatedUnplugIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.diagOutBL)}>
        <path d='m2 22 3-3' />
        <path d='M6.3 20.3a2.4 2.4 0 0 0 3.4 0L12 18l-6-6-2.3 2.3a2.4 2.4 0 0 0 0 3.4Z' />
        <path d='M7.5 13.5 10 11' />
        <path d='M10.5 16.5 13 14' />
      </g>
      <g className={cn(styles.part, styles.diagOutTR)}>
        <path d='m19 5 3-3' />
        <path d='m12 6 6 6 2.3-2.3a2.4 2.4 0 0 0 0-3.4l-2.6-2.6a2.4 2.4 0 0 0-3.4 0Z' />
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

export function AnimatedGitCompareArrowsIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <circle cx='5' cy='6' r='3' />
      <circle cx='19' cy='18' r='3' />
      <g className={cn(styles.part, styles.nudgeLeft)}>
        <path d='M12 6h5a2 2 0 0 1 2 2v7' />
        <path d='m15 9-3-3 3-3' />
      </g>
      <g className={cn(styles.part, styles.nudgeRight)}>
        <path d='M12 18H7a2 2 0 0 1-2-2V9' />
        <path d='m9 15 3 3-3 3' />
      </g>
    </svg>
  );
}

export function AnimatedColumns2Icon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <rect width='18' height='18' x='3' y='3' rx='2' />
      <g className={cn(styles.part, styles.nudgeRight)}>
        <path d='M12 3v18' />
      </g>
    </svg>
  );
}

export function AnimatedLayoutPanelTopIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.nudgeUp)}>
        <rect width='18' height='7' x='3' y='3' rx='1' />
      </g>
      <g className={cn(styles.part, styles.nudgeDown)}>
        <rect width='7' height='7' x='3' y='14' rx='1' />
        <rect width='7' height='7' x='14' y='14' rx='1' />
      </g>
    </svg>
  );
}

export function AnimatedMaximize2Icon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.diagOutTR)}>
        <path d='M15 3h6v6' />
        <path d='m21 3-7 7' />
      </g>
      <g className={cn(styles.part, styles.diagOutBL)}>
        <path d='m3 21 7-7' />
        <path d='M9 21H3v-6' />
      </g>
    </svg>
  );
}

export function AnimatedMinimize2Icon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.diagInTR)}>
        <path d='m14 10 7-7' />
        <path d='M20 10h-6V4' />
      </g>
      <g className={cn(styles.part, styles.diagInBL)}>
        <path d='m3 21 7-7' />
        <path d='M4 14h6v6' />
      </g>
    </svg>
  );
}

export function AnimatedPanelLeftCloseIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <rect width='18' height='18' x='3' y='3' rx='2' />
      <path d='M9 3v18' />
      <g className={cn(styles.part, styles.panelNudgeLeft)}>
        <path d='m16 15-3-3 3-3' />
      </g>
    </svg>
  );
}

export function AnimatedPanelLeftOpenIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <rect width='18' height='18' x='3' y='3' rx='2' />
      <path d='M9 3v18' />
      <g className={cn(styles.part, styles.panelNudgeRight)}>
        <path d='m14 9 3 3-3 3' />
      </g>
    </svg>
  );
}

export function AnimatedPanelRightCloseIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <rect width='18' height='18' x='3' y='3' rx='2' />
      <path d='M15 3v18' />
      <g className={cn(styles.part, styles.panelNudgeRight)}>
        <path d='m8 9 3 3-3 3' />
      </g>
    </svg>
  );
}

export function AnimatedPanelRightOpenIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <rect width='18' height='18' x='3' y='3' rx='2' />
      <path d='M15 3v18' />
      <g className={cn(styles.part, styles.panelNudgeLeft)}>
        <path d='m10 15-3-3 3-3' />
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

export function AnimatedSparklesIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <g className={cn(styles.part, styles.sparkleMain)}>
        <path d='M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z' />
      </g>
      <g className={styles.sparkleTop}>
        <path d='M20 3v4' />
        <path d='M22 5h-4' />
      </g>
      <g className={styles.sparkleBottom}>
        <path d='M4 17v2' />
        <path d='M5 18H3' />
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

export function AnimatedActivityIcon({className, ...props}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path
        pathLength={1}
        className={styles.activityLine}
        d='M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2'
      />
    </svg>
  );
}

export function AnimatedCloudUploadIcon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <path d='M4 14.899A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.5 8.242' />
      <g className={cn(styles.part, styles.nudgeUp)}>
        <path d='M12 13v8' />
        <path d='m8 17 4-4 4 4' />
      </g>
    </svg>
  );
}

export function AnimatedShare2Icon({
  className,
  ...props
}: AnimatedIconProps) {
  return (
    <svg {...BASE_SVG_PROPS} className={cn(styles.svg, className)} {...props}>
      <line
        pathLength={1}
        className={styles.dagLine}
        x1='8.59'
        x2='15.42'
        y1='13.51'
        y2='17.49'
      />
      <line
        pathLength={1}
        className={styles.dagLine}
        x1='15.41'
        x2='8.59'
        y1='6.51'
        y2='10.49'
      />
      <g className={styles.dagNodeLeft}>
        <circle cx='6' cy='12' r='3' />
      </g>
      <g className={styles.dagNodeTop}>
        <circle cx='18' cy='5' r='3' />
      </g>
      <g className={styles.dagNodeBottom}>
        <circle cx='18' cy='19' r='3' />
      </g>
    </svg>
  );
}
