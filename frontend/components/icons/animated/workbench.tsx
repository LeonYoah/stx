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
