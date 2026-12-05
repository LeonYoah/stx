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
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {Check} from 'lucide-react';
import {AnimatedCopyIcon as Copy} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {
  useOverflowTooltip,
  type OverflowTooltipSide,
} from './OverflowTooltip';
import {writeClipboard} from '@/components/arc/lib/use-copy-feedback';

export interface TruncatedTextProps {
  text?: string | null;
  fallback?: string;
  tooltip?: ReactNode;
  alwaysTooltip?: boolean;
  mode?: 'end' | 'path' | 'image';
  mono?: boolean;
  copyable?: boolean;
  detailName?: boolean;
  side?: OverflowTooltipSide;
  className?: string;
  textClassName?: string;
  'data-testid'?: string;
}

export function splitPathForMiddleEllipsis(
  value: string,
): [string, string] | null {
  if (!value.includes('/') || value.length < 28) {
    return null;
  }
  const hasLeadingSlash = value.startsWith('/');
  const segments = value.split('/').filter(Boolean);
  if (segments.length <= 2) {
    return null;
  }

  let tailCount = 1;
  let tailLen = segments[segments.length - 1].length;
  while (
    tailCount < 3 &&
    tailCount < segments.length - 1 &&
    tailLen < 18 &&
    tailLen + 1 + segments[segments.length - tailCount - 1].length <= 28
  ) {
    tailCount += 1;
    tailLen += 1 + segments[segments.length - tailCount].length;
  }

  const prefixParts = segments.slice(0, segments.length - tailCount);
  const tailParts = segments.slice(segments.length - tailCount);
  const prefix = `${hasLeadingSlash ? '/' : ''}${prefixParts.join('/')}`;
  const tail = `/${tailParts.join('/')}`;
  return [prefix, tail];
}

export function splitImageForMiddleEllipsis(
  value: string,
): [string, string] | null {
  const lastSlash = value.lastIndexOf('/');
  const colonIdx = value.lastIndexOf(':');
  if (colonIdx > lastSlash && colonIdx > 0) {
    const tail = value.slice(colonIdx);
    const prefix = value.slice(0, colonIdx);
    if (prefix.length > 0 && tail.length >= 2 && tail.length <= 24) {
      return [prefix, tail];
    }
  }
  return splitPathForMiddleEllipsis(value);
}

function CopyTextButton({value}: {value: string}) {
  const t = useTranslations('common');
  const [copied, setCopied] = useState(false);

  const handleCopy = useCallback(
    async (event: MouseEvent<HTMLButtonElement>) => {
      event.stopPropagation();
      event.preventDefault();
      try {
        await writeClipboard(value);
        setCopied(true);
        toast.success(t('copied'));
        window.setTimeout(() => setCopied(false), 1600);
      } catch {
        return;
      }
    },
    [t, value],
  );

  return (
    <button
      type='button'
      onClick={(e) => void handleCopy(e)}
      aria-label={t('copy')}
      className={cn(
        'shrink-0 rounded p-0.5 text-muted-foreground transition-opacity hover:text-foreground focus-visible:opacity-100',
        copied
          ? 'opacity-100 text-emerald-500'
          : 'opacity-0 group-hover/trunc:opacity-100',
      )}
    >
      {copied ? (
        <Check className='size-3.5 text-emerald-500' aria-hidden />
      ) : (
        <Copy className='size-3.5' aria-hidden />
      )}
    </button>
  );
}

export function TruncatedText({
  text,
  fallback = '-',
  tooltip,
  alwaysTooltip = false,
  mode = 'end',
  mono = false,
  copyable = false,
  detailName = false,
  side = 'top',
  className,
  textClassName,
  'data-testid': testId,
}: TruncatedTextProps) {
  const raw = text?.trim() ?? '';
  const hasValue = raw.length > 0;

  const prefixRef = useRef<HTMLSpanElement>(null);
  const tailRef = useRef<HTMLSpanElement>(null);
  const fullRef = useRef<HTMLSpanElement>(null);
  const anchorRef = useRef<HTMLSpanElement>(null);

  const splitParts = useMemo(() => {
    if (!hasValue) {
      return null;
    }
    if (mode === 'path') {
      return splitPathForMiddleEllipsis(raw);
    }
    if (mode === 'image') {
      return splitImageForMiddleEllipsis(raw);
    }
    return null;
  }, [mode, hasValue, raw]);

  const tooltipBody = useMemo(
    () =>
      !hasValue
        ? null
        : (tooltip ?? (
            <span className={cn('block', mono && 'font-mono')}>{raw}</span>
          )),
    [hasValue, mono, raw, tooltip],
  );

  const {triggerProps, portal} = useOverflowTooltip({
    targetRef: splitParts ? prefixRef : fullRef,
    secondaryTargetRef: splitParts ? tailRef : undefined,
    anchorRef: splitParts ? anchorRef : fullRef,
    content: tooltipBody,
    alwaysShow: alwaysTooltip,
    side,
    disabled: !hasValue,
  });

  if (!hasValue) {
    return (
      <span
        className={cn(
          'text-muted-foreground',
          mono && 'font-mono',
          className,
        )}
        data-testid={testId}
        data-detail-name={detailName ? '' : undefined}
      >
        {fallback}
      </span>
    );
  }

  const textElement = splitParts ? (
    <span
      ref={anchorRef}
      {...triggerProps}
      data-testid={copyable ? undefined : testId}
      data-detail-name={detailName ? '' : undefined}
      className={cn(
        'flex min-w-0 max-w-full items-baseline overflow-hidden whitespace-nowrap',
        mono && 'font-mono',
        !copyable && className,
        textClassName,
      )}
    >
      <span ref={prefixRef} className='min-w-0 truncate'>
        {splitParts[0]}
      </span>
      <span ref={tailRef} className='min-w-0 shrink-0 max-w-full truncate'>
        {splitParts[1]}
      </span>
    </span>
  ) : (
    <span
      ref={fullRef}
      {...triggerProps}
      data-testid={copyable ? undefined : testId}
      data-detail-name={detailName ? '' : undefined}
      className={cn(
        'block min-w-0 max-w-full truncate',
        mono && 'font-mono',
        !copyable && className,
        textClassName,
      )}
    >
      {raw}
    </span>
  );

  if (!copyable) {
    return (
      <>
        {textElement}
        {portal}
      </>
    );
  }

  return (
    <div
      className={cn(
        'group/trunc flex min-w-0 max-w-full items-center gap-1',
        className,
      )}
      data-testid={testId}
    >
      <span className='block min-w-0 flex-1 overflow-hidden'>{textElement}</span>
      {portal}
      <CopyTextButton value={raw} />
    </div>
  );
}
