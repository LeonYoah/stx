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
  useRef,
  useState,
  type MouseEvent,
  type PointerEvent,
  type ReactNode,
} from 'react';
import {CircleHelp} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/arc/popover/popover';
import {cn} from '@/lib/utils';

const HOVER_OPEN_DELAY_MS = 120;
const HOVER_CLOSE_DELAY_MS = 160;
const TOUCH_GUARD_WINDOW_MS = 800;

export interface HelpPopoverProps {
  trigger?: ReactNode;
  content: string | readonly string[] | ReactNode;
  title?: ReactNode;
  ariaLabel?: string;
  label?: string;
  side?: 'top' | 'right' | 'bottom' | 'left';
  align?: 'start' | 'center' | 'end';
  className?: string;
  contentClassName?: string;
  iconClassName?: string;
  'data-testid'?: string;
}

function renderPopoverBody(
  content: string | readonly string[] | ReactNode,
): ReactNode {
  if (
    Array.isArray(content) &&
    content.every((item) => typeof item === 'string')
  ) {
    const paragraphs = content.map((item) => item.trim()).filter(Boolean);
    return (
      <div className='space-y-2'>
        {paragraphs.map((paragraph, index) => (
          <p
            key={index}
            className='text-xs leading-relaxed text-[var(--foreground)]'
          >
            {paragraph}
          </p>
        ))}
      </div>
    );
  }
  if (typeof content === 'string') {
    const paragraphs = content
      .split(/\n+/)
      .map((item) => item.trim())
      .filter(Boolean);
    if (paragraphs.length > 1) {
      return (
        <div className='space-y-2'>
          {paragraphs.map((paragraph, index) => (
            <p
              key={index}
              className='text-xs leading-relaxed text-[var(--foreground)]'
            >
              {paragraph}
            </p>
          ))}
        </div>
      );
    }
    return (
      <p className='text-xs leading-relaxed text-[var(--foreground)]'>
        {content}
      </p>
    );
  }
  return content;
}

export function HelpPopover({
  trigger,
  content,
  title,
  ariaLabel,
  label,
  side = 'top',
  align = 'center',
  className,
  contentClassName,
  iconClassName,
  'data-testid': testId,
}: HelpPopoverProps) {
  const t = useTranslations('common');
  const resolvedAriaLabel =
    ariaLabel || (label ? t('helpLabelFor', {label}) : t('helpLabel'));

  const [open, setOpen] = useState(false);
  const [pinned, setPinned] = useState(false);

  const openRef = useRef(false);
  const pinnedRef = useRef(false);
  const openTimerRef = useRef<number | null>(null);
  const closeTimerRef = useRef<number | null>(null);
  const lastTouchAtRef = useRef(0);
  const openedByHoverRef = useRef(false);
  const closingByHoverRef = useRef(false);

  const clearOpenTimer = useCallback(() => {
    if (openTimerRef.current !== null) {
      window.clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
  }, []);

  const clearCloseTimer = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const clearTimers = useCallback(() => {
    clearOpenTimer();
    clearCloseTimer();
  }, [clearCloseTimer, clearOpenTimer]);

  useEffect(() => clearTimers, [clearTimers]);

  const scheduleOpen = useCallback(() => {
    clearCloseTimer();
    if (openRef.current || openTimerRef.current !== null) {
      return;
    }
    openTimerRef.current = window.setTimeout(() => {
      openTimerRef.current = null;
      if (!openRef.current) {
        openedByHoverRef.current = true;
      }
      openRef.current = true;
      setOpen(true);
    }, HOVER_OPEN_DELAY_MS);
  }, [clearCloseTimer]);

  const scheduleClose = useCallback(() => {
    clearOpenTimer();
    if (pinnedRef.current || !openRef.current) {
      return;
    }
    clearCloseTimer();
    closeTimerRef.current = window.setTimeout(() => {
      closeTimerRef.current = null;
      if (!pinnedRef.current) {
        closingByHoverRef.current = true;
        openRef.current = false;
        setOpen(false);
      }
    }, HOVER_CLOSE_DELAY_MS);
  }, [clearCloseTimer, clearOpenTimer]);

  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) {
        clearTimers();
        pinnedRef.current = false;
        openRef.current = false;
        openedByHoverRef.current = false;
        setPinned(false);
        setOpen(false);
        return;
      }
      openRef.current = true;
      setOpen(true);
    },
    [clearTimers],
  );

  const handleTriggerClick = (event: MouseEvent<HTMLButtonElement>) => {
    event.stopPropagation();
    event.preventDefault();
    clearTimers();
    if (pinnedRef.current) {
      pinnedRef.current = false;
      openRef.current = false;
      openedByHoverRef.current = false;
      setPinned(false);
      setOpen(false);
    } else {
      pinnedRef.current = true;
      openRef.current = true;
      openedByHoverRef.current = false;
      setPinned(true);
      setOpen(true);
    }
  };

  const handlePointerEnter = (event: PointerEvent<HTMLElement>) => {
    if (event.pointerType === 'touch') {
      lastTouchAtRef.current = Date.now();
      return;
    }
    scheduleOpen();
  };

  const handleMouseEnter = () => {
    if (Date.now() - lastTouchAtRef.current < TOUCH_GUARD_WINDOW_MS) {
      return;
    }
    scheduleOpen();
  };

  const handlePointerLeave = (event: PointerEvent<HTMLElement>) => {
    if (event.pointerType === 'touch') {
      return;
    }
    scheduleClose();
  };

  const handleMouseLeave = () => {
    if (Date.now() - lastTouchAtRef.current < TOUCH_GUARD_WINDOW_MS) {
      return;
    }
    scheduleClose();
  };

  const handleContentPointerEnter = (event: PointerEvent<HTMLDivElement>) => {
    if (event.pointerType === 'touch') {
      return;
    }
    clearCloseTimer();
  };

  const handleContentMouseEnter = () => {
    if (Date.now() - lastTouchAtRef.current < TOUCH_GUARD_WINDOW_MS) {
      return;
    }
    clearCloseTimer();
  };

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          type='button'
          aria-label={resolvedAriaLabel}
          data-testid={testId}
          data-pinned={pinned ? 'true' : 'false'}
          onClick={handleTriggerClick}
          onPointerDown={(event) => {
            if (event.pointerType === 'touch') {
              lastTouchAtRef.current = Date.now();
            }
          }}
          onPointerEnter={handlePointerEnter}
          onMouseEnter={handleMouseEnter}
          onPointerLeave={handlePointerLeave}
          onMouseLeave={handleMouseLeave}
          className={cn(
            'inline-flex size-4 shrink-0 items-center justify-center rounded-full transition-colors',
            pinned
              ? 'text-foreground'
              : 'text-muted-foreground/80 hover:text-foreground',
            className,
          )}
        >
          {trigger ?? (
            <CircleHelp className={cn('size-3.5', iconClassName)} aria-hidden />
          )}
        </button>
      </PopoverTrigger>
      <PopoverContent
        side={side}
        align={align}
        sideOffset={6}
        collisionPadding={12}
        onClick={(event) => event.stopPropagation()}
        onPointerEnter={handleContentPointerEnter}
        onMouseEnter={handleContentMouseEnter}
        onPointerLeave={handlePointerLeave}
        onMouseLeave={handleMouseLeave}
        onOpenAutoFocus={(event) => {
          if (openedByHoverRef.current) {
            event.preventDefault();
          }
        }}
        onCloseAutoFocus={(event) => {
          if (closingByHoverRef.current) {
            closingByHoverRef.current = false;
            event.preventDefault();
          }
        }}
        className={cn(
          'arc-compact w-80! max-w-[min(90vw,360px)]! rounded-[var(--radius-popover)]! border-[0.5px]! border-border/80! bg-[var(--surface)]! p-3.5! text-xs leading-relaxed text-[var(--foreground)]!',
          contentClassName,
        )}
      >
        {title ? (
          <div className='mb-1.5 text-xs font-medium text-[var(--foreground)]'>
            {title}
          </div>
        ) : null}
        {renderPopoverBody(content)}
      </PopoverContent>
    </Popover>
  );
}
