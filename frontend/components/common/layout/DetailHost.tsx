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

import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
  type RefObject,
} from 'react';
import {useTranslations} from 'next-intl';
import {ChevronDown, ChevronUp} from 'lucide-react';
import {AnimatedXIcon} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {Drawer, DrawerContent} from '@/components/arc/drawer/drawer';
import {cn} from '@/lib/utils';
import styles from './list-detail.module.css';

const NARROW_QUERY = '(max-width: 1079px)';

function subscribeNarrow(onChange: () => void) {
  const mq = window.matchMedia(NARROW_QUERY);
  mq.addEventListener('change', onChange);
  return () => mq.removeEventListener('change', onChange);
}

export function useDetailNarrow(): boolean {
  return useSyncExternalStore(
    subscribeNarrow,
    () => window.matchMedia(NARROW_QUERY).matches,

    () => true,
  );
}

export interface DetailNav {

  index: number;

  total: number;
  onPrev: () => void;
  onNext: () => void;
}

function NavControls({nav}: {nav: DetailNav}) {
  const t = useTranslations('common.detailNav');
  return (
    <span className={styles.detailNav} data-testid='detail-nav'>
      <Button
        type='button'
        variant='ghost'
        size='sm'
        iconOnly
        aria-label={t('prev')}
        disabled={nav.index <= 0}
        onClick={nav.onPrev}
      >
        <ChevronUp className='size-4' aria-hidden />
      </Button>
      <Button
        type='button'
        variant='ghost'
        size='sm'
        iconOnly
        aria-label={t('next')}
        disabled={nav.index >= nav.total - 1}
        onClick={nav.onNext}
      >
        <ChevronDown className='size-4' aria-hidden />
      </Button>
      <span className={styles.navIndex}>
        {nav.index + 1} / {nav.total}
      </span>
    </span>
  );
}

export type DetailNameSlot = 'title' | 'meta';

export function canFlyDetailName(params: {
  origin: HTMLElement | null | undefined;
  narrow: boolean;
  reducedMotion: boolean;
  nameSlot?: DetailNameSlot;
  sourceText: string;
  targetText: string;
}): boolean {
  const {origin, narrow, reducedMotion, nameSlot, sourceText, targetText} =
    params;
  return Boolean(
    origin &&
      origin.isConnected &&
      !narrow &&
      !reducedMotion &&
      nameSlot &&
      sourceText.trim() &&
      sourceText.trim() === targetText.trim(),
  );
}

export function DetailHost({
  open,
  hasContent,
  onOpenChange,
  narrow,
  title,
  meta,
  nav,
  wide,
  drawerWidth,
  flyOrigin,
  nameSlot,
  children,
}: {
  open: boolean;

  hasContent: boolean;

  onOpenChange: (open: boolean) => void;
  narrow: boolean;
  title: string;
  meta?: ReactNode;
  nav?: DetailNav;

  wide?: boolean;

  drawerWidth?: string;

  flyOrigin?: RefObject<HTMLElement | null>;

  nameSlot?: DetailNameSlot;
  children: ReactNode;
}) {

  const [present, setPresent] = useState(open);
  const [entered, setEntered] = useState(false);
  const railRef = useRef<HTMLElement | null>(null);

  if (open && !present) {
    setPresent(true);
  }

  const [motion, setMotion] = useState<'enter' | 'switch'>('enter');
  const prevRef = useRef<{open: boolean; title: string; metaKey: string}>({
    open: false,
    title: '',
    metaKey: '',
  });

  const flyRef = useRef<{
    ghost: HTMLElement;
    target: HTMLElement;
    anim: Animation;
  } | null>(null);

  const clearFly = useCallback(() => {
    const f = flyRef.current;
    if (!f) {
      return;
    }
    f.anim.cancel();
    f.ghost.remove();
    f.target.style.opacity = '';
    flyRef.current = null;
  }, []);

  useEffect(() => {
    if (!open) {
      setEntered(false);
      if (!present) {
        return;
      }
      const el = railRef.current;
      if (!el) {
        setPresent(false);
        return;
      }
      let done = false;
      const finish = () => {
        if (!done) {
          done = true;
          setPresent(false);
        }
      };
      const onEnd = (e: TransitionEvent) => {
        if (e.target === el && e.propertyName === 'width') {
          finish();
        }
      };
      const timer = window.setTimeout(finish, 600);
      el.addEventListener('transitionend', onEnd);
      return () => {
        window.clearTimeout(timer);
        el.removeEventListener('transitionend', onEnd);
      };
    }

    const raf =
      typeof requestAnimationFrame === 'function'
        ? requestAnimationFrame
        : (cb: FrameRequestCallback) =>
            window.setTimeout(cb, 0) as unknown as number;
    const caf =
      typeof cancelAnimationFrame === 'function'
        ? cancelAnimationFrame
        : (id: number) => window.clearTimeout(id);
    let raf2 = 0;
    const raf1 = raf(() => {
      raf2 = raf(() => setEntered(true));
    });
    return () => {
      caf(raf1);
      if (raf2) {
        caf(raf2);
      }
    };
  }, [open, present]);

  useEffect(() => {
    const metaKey =
      typeof meta === 'string' || typeof meta === 'number' ? String(meta) : '';
    if (open) {
      setMotion(
        prevRef.current.open &&
          (prevRef.current.title !== title ||
            prevRef.current.metaKey !== metaKey)
          ? 'switch'
          : 'enter',
      );
    }
    prevRef.current = {open, title, metaKey};
  }, [open, title, meta]);

  useLayoutEffect(() => {
    const rail = railRef.current;
    const origin = flyOrigin?.current;
    if (flyOrigin) {
      flyOrigin.current = null;
    }
    if (!open || !rail || !origin) {
      return clearFly;
    }
    const src = origin.querySelector<HTMLElement>('[data-detail-name]');
    const tgt = nameSlot
      ? rail.querySelector<HTMLElement>(`[data-detail-name-target='${nameSlot}']`)
      : null;
    const reduced =
      window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches ?? false;
    if (
      !canFlyDetailName({
        origin,
        narrow,
        reducedMotion: reduced,
        nameSlot,
        sourceText: src?.textContent ?? '',
        targetText: tgt?.textContent ?? '',
      }) ||
      !src ||
      !tgt
    ) {
      return clearFly;
    }
    const srcRect = src.getBoundingClientRect();
    const tgtRect = tgt.getBoundingClientRect();
    const railRect = rail.getBoundingClientRect();
    const splitRect = rail.parentElement?.getBoundingClientRect() ?? railRect;
    const cs = getComputedStyle(rail);
    const railW = parseFloat(cs.getPropertyValue('--rail-w')) || railRect.width;
    const maxPct = parseFloat(cs.maxWidth) / 100 || 1;

    const railLeft = splitRect.right - Math.min(railW, maxPct * splitRect.width);
    const dx = railLeft + (tgtRect.left - railRect.left) - srcRect.left;
    const dy = tgtRect.top - srcRect.top;
    const srcFont = parseFloat(getComputedStyle(src).fontSize);
    const scale = parseFloat(getComputedStyle(tgt).fontSize) / srcFont || 1;
    const ghost = src.cloneNode(true) as HTMLElement;
    ghost.removeAttribute('data-detail-name');
    Object.assign(ghost.style, {
      position: 'fixed',
      left: `${srcRect.left}px`,
      top: `${srcRect.top}px`,
      width: `${srcRect.width}px`,
      margin: '0',
      transformOrigin: '0 0',
      pointerEvents: 'none',
      zIndex: '60',
    });
    document.body.appendChild(ghost);
    tgt.style.opacity = '0';
    if (typeof ghost.animate !== 'function') {
      tgt.style.opacity = '';
      ghost.remove();
      return clearFly;
    }
    const anim = ghost.animate(
      [
        {transform: 'translate(0, 0) scale(1)'},
        {transform: `translate(${dx}px, ${dy}px) scale(${scale})`},
      ],
      {duration: 520, easing: 'cubic-bezier(.22,1,.36,1)', fill: 'forwards'},
    );
    anim.onfinish = () => {
      tgt.style.opacity = '';
      ghost.remove();
      flyRef.current = null;
    };
    flyRef.current = {ghost, target: tgt, anim};
    return clearFly;
  }, [open, narrow, title, meta, nameSlot, flyOrigin, clearFly]);

  useEffect(() => {
    if (!open || !nav) {
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (el?.closest('input, textarea, select, [contenteditable="true"]')) {
        return;
      }
      if (e.key === 'j' || e.key === 'J') {
        e.preventDefault();
        nav.onNext();
      } else if (e.key === 'k' || e.key === 'K') {
        e.preventDefault();
        nav.onPrev();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, nav]);

  if (narrow) {
    return (
      <Drawer open={open} onOpenChange={onOpenChange}>
        {hasContent ? (
          <DrawerContent
            side='right'
            title={title}
            description={typeof meta === 'string' ? meta : undefined}
            className={cn(

              'arc-compact',
              styles.drawerPanel,
              drawerWidth ?? 'w-[min(92vw,480px)]',
              '[&>div[class*=body]]:flex-1 [&>div[class*=body]]:p-0!',
            )}
          >
            <div className={styles.detailFill}>
              {nav ? (
                <div className={styles.drawerNav}>
                  <NavControls nav={nav} />
                </div>
              ) : null}
              {children}
            </div>
          </DrawerContent>
        ) : null}
      </Drawer>
    );
  }

  if (!present) {
    return null;
  }

  return (
    <aside
      ref={railRef}
      className={cn(styles.rail, wide && styles.railWide)}
      data-state={entered && open ? 'open' : 'closed'}
      data-motion={motion}
      data-testid='detail-rail'
    >
      <header className={styles.railHead}>
        <div className={styles.railTitles}>
          <div
            className={styles.railTitle}
            title={title}
            data-detail-name-target={nameSlot === 'title' ? 'title' : undefined}
          >
            {title}
          </div>
          {meta ? (
            <div
              className={styles.railMeta}
              data-detail-name-target={nameSlot === 'meta' ? 'meta' : undefined}
            >
              {meta}
            </div>
          ) : null}
        </div>
        {nav ? <NavControls nav={nav} /> : null}
        <Button
          type='button'
          variant='ghost'
          size='sm'
          iconOnly
          aria-label='Close'
          onClick={() => onOpenChange(false)}
        >
          <AnimatedXIcon className='size-4' aria-hidden />
        </Button>
      </header>
      <div className={styles.detailFill}>{children}</div>
    </aside>
  );
}
