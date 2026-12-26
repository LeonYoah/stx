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

import {useEffect, useMemo, useRef, useState, type RefObject} from 'react';
import {useTranslations} from 'next-intl';
import {Bot, BugPlay, CircleArrowUp} from 'lucide-react';
import {
  AnimatedHistoryIcon as History,
  AnimatedPackageIcon as Package,
  AnimatedPencilIcon as Pencil,
} from '@/components/icons/animated';
import {STXLogo, STXLogoDark} from '@/components/icons/brand';

const POSITION_EPSILON = 0.05;
const NORM_EPSILON = 0.0005;
const OVERFLOW_THRESHOLD_PX = 2;

function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(false);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
      return undefined;
    }

    const mediaQuery = window.matchMedia('(prefers-reduced-motion: reduce)');
    const syncPreference = () => setReduced(mediaQuery.matches);
    syncPreference();

    mediaQuery.addEventListener('change', syncPreference);
    return () => mediaQuery.removeEventListener('change', syncPreference);
  }, []);

  return reduced;
}

function useInteractivePanel(
  panelRef: RefObject<HTMLElement | null>,
  reducedMotion: boolean,
) {
  useEffect(() => {
    const panel = panelRef.current;
    if (!panel) {
      return undefined;
    }

    const resetCustomProperties = () => {
      panel.style.setProperty('--mouse-x', '50%');
      panel.style.setProperty('--mouse-y', '50%');
      panel.style.setProperty('--mouse-x-norm', '0');
      panel.style.setProperty('--mouse-y-norm', '0');
    };

    if (reducedMotion) {
      resetCustomProperties();
      return undefined;
    }

    let raf = 0;
    const current = {x: 50, y: 50, nx: 0, ny: 0};
    const target = {x: 50, y: 50, nx: 0, ny: 0};

    const clamp = (value: number, min: number, max: number) =>
      Math.min(max, Math.max(min, value));

    const applyValues = () => {
      panel.style.setProperty('--mouse-x', `${current.x}%`);
      panel.style.setProperty('--mouse-y', `${current.y}%`);
      panel.style.setProperty('--mouse-x-norm', String(current.nx));
      panel.style.setProperty('--mouse-y-norm', String(current.ny));
    };

    const render = () => {
      current.x += (target.x - current.x) * 0.08;
      current.y += (target.y - current.y) * 0.08;
      current.nx += (target.nx - current.nx) * 0.08;
      current.ny += (target.ny - current.ny) * 0.08;

      const settled =
        Math.abs(target.x - current.x) < POSITION_EPSILON &&
        Math.abs(target.y - current.y) < POSITION_EPSILON &&
        Math.abs(target.nx - current.nx) < NORM_EPSILON &&
        Math.abs(target.ny - current.ny) < NORM_EPSILON;

      if (settled) {
        current.x = target.x;
        current.y = target.y;
        current.nx = target.nx;
        current.ny = target.ny;
        applyValues();
        raf = 0;
        return;
      }

      applyValues();
      raf = window.requestAnimationFrame(render);
    };

    const scheduleRender = () => {
      if (raf === 0) {
        raf = window.requestAnimationFrame(render);
      }
    };

    const onMove = (event: PointerEvent) => {
      if (event.pointerType === 'touch') {
        return;
      }
      const rect = panel.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) {
        return;
      }
      const xPct = ((event.clientX - rect.left) / rect.width) * 100;
      const yPct = ((event.clientY - rect.top) / rect.height) * 100;
      const xNorm = xPct / 100 - 0.5;
      const yNorm = yPct / 100 - 0.5;

      target.x = clamp(xPct, 0, 100);
      target.y = clamp(yPct, 0, 100);
      target.nx = clamp(xNorm, -0.18, 0.18);
      target.ny = clamp(yNorm, -0.18, 0.18);
      scheduleRender();
    };

    const onLeave = () => {
      target.x = 50;
      target.y = 50;
      target.nx = 0;
      target.ny = 0;
      scheduleRender();
    };

    panel.addEventListener('pointermove', onMove, {passive: true});
    panel.addEventListener('pointerleave', onLeave, {passive: true});

    return () => {
      if (raf !== 0) {
        window.cancelAnimationFrame(raf);
      }
      panel.removeEventListener('pointermove', onMove);
      panel.removeEventListener('pointerleave', onLeave);
    };
  }, [panelRef, reducedMotion]);
}

function useHorizontalOverflowFade(rowRef: RefObject<HTMLDivElement | null>) {
  const [overflow, setOverflow] = useState({left: false, right: false});

  useEffect(() => {
    const row = rowRef.current;
    if (!row) {
      return undefined;
    }

    const updateOverflow = () => {
      const canScrollLeft = row.scrollLeft > OVERFLOW_THRESHOLD_PX;
      const canScrollRight =
        row.scrollLeft + row.clientWidth <
        row.scrollWidth - OVERFLOW_THRESHOLD_PX;

      setOverflow((prev) =>
        prev.left === canScrollLeft && prev.right === canScrollRight
          ? prev
          : {left: canScrollLeft, right: canScrollRight},
      );
    };

    updateOverflow();
    row.addEventListener('scroll', updateOverflow, {passive: true});
    window.addEventListener('resize', updateOverflow, {passive: true});

    let resizeObserver: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      resizeObserver = new ResizeObserver(updateOverflow);
      resizeObserver.observe(row);
    }

    return () => {
      row.removeEventListener('scroll', updateOverflow);
      window.removeEventListener('resize', updateOverflow);
      resizeObserver?.disconnect();
    };
  }, [rowRef]);

  return overflow;
}

function useTypewriter(
  words: string[],
  options: {
    typingSpeed?: number;
    deleteSpeed?: number;
    hold?: number;
    nextHold?: number;
    reducedMotion?: boolean;
  } = {},
) {
  const {
    typingSpeed = 110,
    deleteSpeed = 56,
    hold = 1000,
    nextHold = 180,
    reducedMotion = false,
  } = options;
  const [wordIndex, setWordIndex] = useState(0);
  const [display, setDisplay] = useState('');
  const [deleting, setDeleting] = useState(false);

  useEffect(() => {
    if (!words.length || reducedMotion) {
      return undefined;
    }
    const currentWord = words[wordIndex % words.length];

    let delay = deleting ? deleteSpeed : typingSpeed;
    if (!deleting && display === currentWord) {
      delay = hold;
    }
    if (deleting && display === '') {
      delay = nextHold;
    }

    const timer = window.setTimeout(() => {
      if (!deleting) {
        if (display.length < currentWord.length) {
          setDisplay(currentWord.slice(0, display.length + 1));
        } else {
          setDeleting(true);
        }
      } else if (display.length > 0) {
        setDisplay(currentWord.slice(0, display.length - 1));
      } else {
        setDeleting(false);
        setWordIndex((prev) => (prev + 1) % words.length);
      }
    }, delay);

    return () => window.clearTimeout(timer);
  }, [
    deleteSpeed,
    deleting,
    display,
    hold,
    nextHold,
    reducedMotion,
    typingSpeed,
    wordIndex,
    words,
  ]);

  if (reducedMotion) {
    return words[0] ?? '';
  }

  return display;
}

function SlideTunnel() {
  return (
    <div className='stx-bw-slide-tunnel' aria-hidden='true'>
      <div className='stx-bw-slide stx-bw-slide-1'>
        <div className='stx-bw-element' />
        <div className='stx-bw-element-dim' />
        <div className='stx-bw-element-border' />
      </div>

      <div className='stx-bw-slide stx-bw-slide-2'>
        <div className='stx-bw-element' />
        <div className='stx-bw-chart'>
          <div className='stx-bw-bar' />
          <div className='stx-bw-bar' />
          <div className='stx-bw-bar' />
          <div className='stx-bw-bar' />
        </div>
      </div>

      <div className='stx-bw-slide stx-bw-slide-3'>
        <div className='stx-bw-grid-box'>
          <div />
          <div />
          <div />
          <div />
          <div />
          <div />
        </div>
      </div>
    </div>
  );
}

export function LoginBrandPanel() {
  const t = useTranslations();
  const panelRef = useRef<HTMLElement>(null);
  const pillRowRef = useRef<HTMLDivElement>(null);
  const reducedMotion = usePrefersReducedMotion();

  useInteractivePanel(panelRef, reducedMotion);
  const pillOverflow = useHorizontalOverflowFade(pillRowRef);

  const capabilityWords = useMemo(
    () => [
      t('auth.brand.capabilityAgent'),
      t('auth.brand.capabilityCluster'),
      t('auth.brand.capabilityObserve'),
      t('auth.brand.capabilityRecover'),
      t('auth.brand.capabilityConnector'),
      t('auth.brand.capabilityCheckpoint'),
      t('auth.brand.capabilityDag'),
    ],
    [t],
  );
  const typed = useTypewriter(capabilityWords, {reducedMotion});

  const chips = [
    {icon: Package, label: t('auth.brand.chipInstall')},
    {icon: CircleArrowUp, label: t('auth.brand.chipUpgrade')},
    {icon: Pencil, label: t('auth.brand.chipMarketplace')},
    {icon: Bot, label: t('auth.brand.chipAgent')},
    {icon: History, label: t('auth.brand.chipCheckpoint')},
    {icon: BugPlay, label: t('auth.brand.chipDebugJob')},
  ] as const;

  return (
    <aside ref={panelRef} className='stx-brand-panel'>
      <div className='stx-bw-spotlight' />

      <div className='stx-bw-visual-bg' aria-hidden='true'>
        <div className='stx-bw-grid' />
        <div className='stx-bw-scanner' />
        <SlideTunnel />
      </div>

      <div className='stx-hero-scan-zone' aria-hidden='true'>
        <div className='stx-hero-scan-line' />
      </div>

      <div className='stx-brand-content'>
        <div className='stx-brand-top'>
          <STXLogo
            className='stx-brand-logo stx-brand-logo-light'
            priority
          />
          <STXLogoDark
            className='stx-brand-logo stx-brand-logo-dark'
            priority
          />
        </div>

        <div className='stx-brand-core'>
          <h1 className='stx-brand-title'>{t('auth.brand.headline')}</h1>
          <p className='stx-brand-subtitle'>{t('auth.brand.subtitle')}</p>

          <div
            ref={pillRowRef}
            className='stx-pill-row'
            aria-label={t('auth.brand.chipsLabel')}
            data-overflow-left={pillOverflow.left ? 'true' : undefined}
            data-overflow-right={pillOverflow.right ? 'true' : undefined}
          >
            {chips.map(({icon: Icon, label}) => (
              <span key={label} className='stx-pill'>
                <Icon className='stx-pill-icon' aria-hidden='true' />
                {label}
              </span>
            ))}
          </div>
        </div>

        <div className='stx-brand-corner stx-brand-corner--br'>
          <div
            className='stx-type-row'
            aria-live='polite'
            aria-label={t('auth.brand.capabilityLabel')}
          >
            <span className='stx-type-text'>{typed || '\u00A0'}</span>
            <span className='stx-type-caret' aria-hidden='true' />
          </div>
        </div>
      </div>
    </aside>
  );
}
