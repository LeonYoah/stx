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
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FocusEvent,
  type PointerEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import {createPortal} from 'react-dom';
import {computePosition, flip, offset, shift} from '@floating-ui/dom';
import {cn} from '@/lib/utils';

export type OverflowTooltipSide = 'top' | 'bottom' | 'left' | 'right';

const DEFAULT_DELAY_MS = 180;
const WARM_SKIP_WINDOW_MS = 300;

let warmUntil = 0;

export function resetOverflowTooltipWarmth(): void {
  warmUntil = 0;
}

function isElementOverflowing(el: HTMLElement): boolean {
  return (
    el.scrollWidth > el.clientWidth + 1 ||
    el.scrollHeight > el.clientHeight + 2
  );
}

interface OverflowTooltipPortalProps {
  id: string;
  anchorEl: HTMLElement;
  side: OverflowTooltipSide;
  content: ReactNode;
  contentClassName?: string;
  onClose: () => void;
}

function OverflowTooltipPortal({
  id,
  anchorEl,
  side,
  content,
  contentClassName,
  onClose,
}: OverflowTooltipPortalProps) {
  const floatingRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const floatingEl = floatingRef.current;
    if (!floatingEl) {
      return;
    }

    let cancelled = false;
    void computePosition(anchorEl, floatingEl, {
      placement: side,
      strategy: 'fixed',
      middleware: [offset(6), flip({padding: 8}), shift({padding: 8})],
    }).then(({x, y, placement}) => {
      if (cancelled || !floatingRef.current) {
        return;
      }
      floatingRef.current.style.left = `${Math.round(x)}px`;
      floatingRef.current.style.top = `${Math.round(y)}px`;
      floatingRef.current.dataset.side = placement.split('-')[0];
    });

    return () => {
      cancelled = true;
    };
  }, [anchorEl, side, content]);

  useEffect(() => {
    const handleScroll = () => onClose();
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('scroll', handleScroll, {
      capture: true,
      passive: true,
    });
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      window.removeEventListener('scroll', handleScroll, {capture: true});
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [onClose]);

  if (typeof document === 'undefined') {
    return null;
  }

  return createPortal(
    <div
      ref={floatingRef}
      id={id}
      role='tooltip'
      data-slot='overflow-tooltip'
      data-side={side}
      className={cn(
        'pointer-events-none fixed left-0 top-0 z-[90] max-w-[min(90vw,480px)] rounded-[var(--radius-popover,8px)] border border-background/15 bg-foreground px-2.5 py-1.5 text-left text-xs leading-relaxed text-background shadow-md whitespace-pre-wrap [overflow-wrap:anywhere] animate-in fade-in-0 zoom-in-95 duration-100',
        contentClassName,
      )}
    >
      {content}
    </div>,
    document.body,
  );
}

export interface UseOverflowTooltipOptions {
  targetRef: RefObject<HTMLElement | null>;
  secondaryTargetRef?: RefObject<HTMLElement | null>;
  anchorRef?: RefObject<HTMLElement | null>;
  content: ReactNode;
  alwaysShow?: boolean;
  side?: OverflowTooltipSide;
  delayMs?: number;
  disabled?: boolean;
  contentClassName?: string;
}

export interface OverflowTooltipTriggerProps {
  onPointerEnter?: (event: PointerEvent<HTMLElement>) => void;
  onPointerLeave?: (event: PointerEvent<HTMLElement>) => void;
  onPointerDown?: (event: PointerEvent<HTMLElement>) => void;
  onFocus?: (event: FocusEvent<HTMLElement>) => void;
  onBlur?: (event: FocusEvent<HTMLElement>) => void;
  'aria-describedby'?: string;
}

export interface UseOverflowTooltipResult {
  open: boolean;
  triggerProps: OverflowTooltipTriggerProps;
  portal: ReactNode;
}

export function useOverflowTooltip({
  targetRef,
  secondaryTargetRef,
  anchorRef,
  content,
  alwaysShow = false,
  side = 'top',
  delayMs = DEFAULT_DELAY_MS,
  disabled = false,
  contentClassName,
}: UseOverflowTooltipOptions): UseOverflowTooltipResult {
  const tooltipId = useId();
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  const timerRef = useRef<number | null>(null);

  const hasContent =
    !disabled &&
    content !== null &&
    content !== undefined &&
    content !== false &&
    content !== '';

  const isTargetOverflowing = useCallback((): boolean => {
    const primary = targetRef.current;
    if (primary && isElementOverflowing(primary)) {
      return true;
    }
    const secondary = secondaryTargetRef?.current;
    if (secondary && isElementOverflowing(secondary)) {
      return true;
    }
    const anchor = anchorRef?.current;
    if (anchor && anchor !== primary && isElementOverflowing(anchor)) {
      return true;
    }
    return false;
  }, [anchorRef, secondaryTargetRef, targetRef]);

  const clearTimer = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const close = useCallback(() => {
    clearTimer();
    setAnchorEl((prev) => {
      if (prev !== null) {
        warmUntil = Date.now() + WARM_SKIP_WINDOW_MS;
      }
      return null;
    });
  }, [clearTimer]);

  const scheduleOpen = useCallback(
    (immediate: boolean) => {
      if (!hasContent) {
        return;
      }
      const target = targetRef.current;
      if (!target) {
        return;
      }
      if (!alwaysShow && !isTargetOverflowing()) {
        return;
      }
      const anchor = anchorRef?.current ?? target;
      clearTimer();

      const now = Date.now();
      if (immediate || delayMs <= 0 || now < warmUntil) {
        warmUntil = now + WARM_SKIP_WINDOW_MS;
        setAnchorEl(anchor);
        return;
      }

      timerRef.current = window.setTimeout(() => {
        timerRef.current = null;
        const currentTarget = targetRef.current;
        const currentAnchor = anchorRef?.current ?? currentTarget;
        if (
          !currentTarget ||
          !currentAnchor ||
          !currentAnchor.isConnected ||
          (!alwaysShow && !isTargetOverflowing())
        ) {
          return;
        }
        warmUntil = Date.now() + WARM_SKIP_WINDOW_MS;
        setAnchorEl(currentAnchor);
      }, delayMs);
    },
    [alwaysShow, anchorRef, clearTimer, delayMs, hasContent, isTargetOverflowing, targetRef],
  );

  useEffect(() => {
    return () => {
      clearTimer();
    };
  }, [clearTimer]);

  const handlePointerEnter = useCallback(
    (event: PointerEvent<HTMLElement>) => {
      if (event.pointerType === 'touch') {
        return;
      }
      scheduleOpen(false);
    },
    [scheduleOpen],
  );

  const handleFocus = useCallback(() => {
    scheduleOpen(true);
  }, [scheduleOpen]);

  const open = anchorEl !== null && hasContent;

  const triggerProps: OverflowTooltipTriggerProps = hasContent
    ? {
        onPointerEnter: handlePointerEnter,
        onPointerLeave: close,
        onPointerDown: close,
        onFocus: handleFocus,
        onBlur: close,
        'aria-describedby': open ? tooltipId : undefined,
      }
    : {};

  const portal = open ? (
    <OverflowTooltipPortal
      id={tooltipId}
      anchorEl={anchorEl}
      side={side}
      content={content}
      contentClassName={contentClassName}
      onClose={close}
    />
  ) : null;

  return {open, triggerProps, portal};
}
