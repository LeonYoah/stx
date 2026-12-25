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

import {readFileSync} from 'node:fs';
import {join} from 'node:path';
import {createElement} from 'react';
import {render} from '@testing-library/react';
import {describe, expect, it} from 'vitest';
import * as animatedIcons from '..';

const requiredExports = [
  'AnimatedSquareTerminalIcon',
  'AnimatedPanelBottomOpenIcon',
  'AnimatedPuzzleIcon',
  'AnimatedScanSearchIcon',
  'AnimatedTerminalIcon',
  'AnimatedKeyRoundIcon',
  'AnimatedServerIcon',
  'AnimatedSlidersHorizontalIcon',
  'AnimatedArrowUpRightIcon',
  'AnimatedArrowRightFromLineIcon',
  'AnimatedShuffleIcon',
  'AnimatedArrowRightToLineIcon',
  'AnimatedLogOutIcon',
];

const motionCss = readFileSync(
  join(process.cwd(), 'components/icons/animated/motion.module.css'),
  'utf8',
);

describe('animated icon contract', () => {
  it('exports the milestone icon set', () => {
    for (const exportName of requiredExports) {
      expect(animatedIcons).toHaveProperty(exportName);
    }
  });

  it('renders every exported animated icon as a static-svg shell', () => {
    const entries = Object.entries(animatedIcons).filter(
      ([exportName, value]) => exportName.startsWith('Animated') && typeof value === 'function',
    );

    expect(entries.length).toBeGreaterThanOrEqual(50);

    for (const [exportName, Component] of entries) {
      const {container, unmount} = render(
        createElement(Component as React.ComponentType),
      );
      const svg = container.querySelector('svg');

      expect(svg, exportName).not.toBeNull();
      expect(svg, exportName).toHaveAttribute('viewBox', '0 0 24 24');
      expect(svg, exportName).toHaveAttribute('aria-hidden', 'true');
      expect(svg?.getAttribute('class') ?? '', exportName).not.toContain('undefined');

      unmount();
    }
  });

  it('keeps hover triggers behind disabled-state guards', () => {
    const buttonTriggers = motionCss.match(/button[^{,]*:(?:hover|focus-visible)/g) ?? [];

    expect(buttonTriggers.length).toBeGreaterThan(0);
    for (const trigger of buttonTriggers) {
      expect(trigger).toContain(':not(:disabled)');
      expect(trigger).toContain(":not([aria-disabled='true'])");
      expect(trigger).toContain(':not([data-disabled])');
    }
  });

  it('guards every interactive operator trigger and removes the obsolete bug motion', () => {
    expect(motionCss).not.toContain('.bugBody');
    for (const part of ['operatorArrow', 'shuffleUp', 'shuffleDown']) {
      const triggers = motionCss.split('\n').filter((line) => line.startsWith(':global(') && line.includes(`.${part}`));
      expect(triggers.join(' ')).toContain(":is(button, a, [role='menuitem'], [data-icon-hover])");
      expect(triggers.join(' ')).toContain(':is(:hover, :focus-visible)');
      expect(triggers.join(' ')).toContain('[data-highlighted]');
      for (const trigger of triggers) {
        expect(trigger).toContain(":not(:disabled):not([aria-disabled='true']):not([data-disabled])");
      }
    }
  });

  it('keeps frame-constrained icon movement within 1.5 svg units', () => {
    const constrainedBlocks = [
      /\.operatorArrow[^{}]*\{[^}]*transform:\s*translateX\((-?\d+(?:\.\d+)?)px\)/,
      /\.shuffleUp[^{}]*\{[^}]*transform:\s*translateY\((-?\d+(?:\.\d+)?)px\)/,
      /\.shuffleDown[^{}]*\{[^}]*transform:\s*translateY\((-?\d+(?:\.\d+)?)px\)/,
      /\.terminalPrompt[^{}]*\{[^}]*transform:\s*translateX\((-?\d+(?:\.\d+)?)px\)/,
      /\.panelBottomArrow[^{}]*\{[^}]*transform:\s*translateY\((-?\d+(?:\.\d+)?)px\)/,
      /\.panelNudgeLeft[^{}]*\{[^}]*transform:\s*translateX\((-?\d+(?:\.\d+)?)px\)/,
      /\.panelNudgeRight[^{}]*\{[^}]*transform:\s*translateX\((-?\d+(?:\.\d+)?)px\)/,
      /\.arrowUpCircleArrow[^{}]*\{[^}]*transform:\s*translateY\((-?\d+(?:\.\d+)?)px\)/,
    ];

    for (const pattern of constrainedBlocks) {
      const match = motionCss.match(pattern);
      expect(match).not.toBeNull();
      expect(Math.abs(Number(match?.[1]))).toBeLessThanOrEqual(1.5);
    }
  });

  it('suppresses icon motion when reduced motion is requested', () => {
    expect(motionCss).toContain('@media (prefers-reduced-motion: reduce)');
    expect(motionCss).toContain('transition: none !important');
    expect(motionCss).toContain('transform: none !important');
    expect(motionCss).toContain('animation: none !important');
  });
});
