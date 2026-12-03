/*
 * MIT License
 *
 * Copyright (c) 2026 Saurabh Chauhan
 *
 * Vendored from beUI File Tree (https://beui.dev/components/motion/file-tree).
 * Registry: https://beui.dev/r/file-tree.json
 * Upstream: https://github.com/starc007/ui-components
 * License: https://github.com/starc007/ui-components/blob/main/LICENSE
 *
 * Shared hover/focus pill used by FileTree. Local STX adaptations remain under
 * the same MIT terms and are not relicensed as Apache-2.0.
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

'use client';

import {
  animate,
  type HTMLMotionProps,
  motion,
  useMotionValue,
  useReducedMotion,
} from 'motion/react';
import {
  Children,
  cloneElement,
  forwardRef,
  type HTMLAttributes,
  type FocusEvent,
  isValidElement,
  type MouseEvent,
  type ReactElement,
  type ReactNode,
  type Ref,
  useCallback,
  useLayoutEffect,
  useRef,
} from 'react';
import {cn} from '@/lib/utils';

export interface SharedLayoutBgProps
  extends Omit<HTMLAttributes<HTMLElement>, 'children'> {
  children: ReactNode;
  as?: 'div' | 'ul';
  pillClassName?: string;
  inset?: number;
  pillContainerClassName?: string;
}

const HOVER_PILL_SPRING = {
  type: 'spring',
  stiffness: 1100,
  damping: 38,
  mass: 0.22,
} as const;

export const SharedLayoutBg = forwardRef<HTMLElement, SharedLayoutBgProps>(
  function SharedLayoutBg(
    {
      children,
      as = 'div',
      className,
      onMouseLeave,
      onBlur,
      pillClassName,
      pillContainerClassName,
      inset = 20,
      ...props
    },
    forwardedRef,
  ) {
    const reduce = useReducedMotion() ?? false;
    const hovering = useRef(false);
    const visibleRef = useRef(false);
    const activeElRef = useRef<HTMLElement | null>(null);
    const pillRef = useRef<HTMLSpanElement | null>(null);

    const y = useMotionValue(0);
    const height = useMotionValue(0);
    const opacity = useMotionValue(0);

    const moveToRow = useCallback(
      (target: HTMLElement) => {
        activeElRef.current = target;
        const nextY = target.offsetTop;
        const nextHeight = target.offsetHeight;
        if (pillRef.current) {
          pillRef.current.dataset.active = 'true';
        }
        if (!visibleRef.current || reduce) {
          y.jump(nextY);
          height.jump(nextHeight);
          visibleRef.current = true;
          animate(opacity, 1, {duration: reduce ? 0 : 0.07});
          return;
        }
        animate(y, nextY, HOVER_PILL_SPRING);
        animate(height, nextHeight, HOVER_PILL_SPRING);
        animate(opacity, 1, {duration: 0.06});
      },
      [height, opacity, reduce, y],
    );

    const hidePill = useCallback(() => {
      visibleRef.current = false;
      activeElRef.current = null;
      if (pillRef.current) {
        pillRef.current.dataset.active = 'false';
      }
      animate(opacity, 0, {duration: reduce ? 0 : 0.08});
    }, [opacity, reduce]);

    useLayoutEffect(() => {
      if (!visibleRef.current) {
        return;
      }
      const el = activeElRef.current;
      if (!el || !el.isConnected) {
        hidePill();
        return;
      }
      y.jump(el.offsetTop);
      height.jump(el.offsetHeight);
    }, [children, height, hidePill, y]);

    const renderedChildren = Children.toArray(children)
      .filter(isValidElement)
      .map((child, index) => {
        const el = child as ReactElement<{
          'data-shared-layout-item'?: string;
          className?: string;
          onMouseEnter?: (event: MouseEvent<HTMLElement>) => void;
          onFocus?: (event: FocusEvent<HTMLElement>) => void;
          children?: ReactNode;
        }>;
        const childKey = el.key ? String(el.key) : `item-${index}`;
        return cloneElement(
          el,
          {
            key: childKey,
            'data-shared-layout-item': '',
            className: cn('relative z-10 min-w-0 w-full', el.props.className),
            onMouseEnter: (event: MouseEvent<HTMLElement>) => {
              el.props.onMouseEnter?.(event);
              hovering.current = true;
              moveToRow(event.currentTarget);
            },
            onFocus: (event: FocusEvent<HTMLElement>) => {
              el.props.onFocus?.(event);
              moveToRow(event.currentTarget);
            },
          },
          el.props.children,
        );
      });

    const handleMouseLeave = (event: MouseEvent<HTMLElement>) => {
      hovering.current = false;
      const focused = document.activeElement;
      if (
        focused instanceof HTMLElement &&
        event.currentTarget.contains(focused) &&
        focused.matches(':focus-visible')
      ) {
        const focusedRow = focused.closest<HTMLElement>(
          '[data-shared-layout-item]',
        );
        if (focusedRow) {
          moveToRow(focusedRow);
        }
      } else {
        hidePill();
      }
      onMouseLeave?.(event);
    };

    const handleBlur = (event: FocusEvent<HTMLElement>) => {
      const next = event.relatedTarget;
      if (
        !hovering.current &&
        !(next instanceof Node && event.currentTarget.contains(next))
      ) {
        hidePill();
      }
      onBlur?.(event);
    };

    const hoverPill = (
      <motion.span
        ref={pillRef}
        data-slot='shared-layout-pill'
        data-active='false'
        aria-hidden='true'
        className={cn(
          'pointer-events-none absolute top-0 z-0 rounded-lg bg-muted/55 will-change-transform',
          pillContainerClassName,
          pillClassName,
        )}
        style={{
          left: -inset,
          right: -inset,
          y,
          height,
          opacity,
        }}
      />
    );

    return as === 'ul' ? (
      <motion.ul
        {...(props as HTMLMotionProps<'ul'>)}
        ref={forwardedRef as Ref<HTMLUListElement>}
        onMouseLeave={handleMouseLeave}
        onBlur={handleBlur}
        className={cn('relative flex w-full flex-col', className)}
      >
        {hoverPill}
        {renderedChildren}
      </motion.ul>
    ) : (
      <motion.div
        {...(props as HTMLMotionProps<'div'>)}
        ref={forwardedRef as Ref<HTMLDivElement>}
        onMouseLeave={handleMouseLeave}
        onBlur={handleBlur}
        className={cn('relative flex w-full flex-col', className)}
      >
        {hoverPill}
        {renderedChildren}
      </motion.div>
    );
  },
);
