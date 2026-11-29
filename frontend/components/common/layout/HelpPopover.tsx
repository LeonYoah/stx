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

import type {MouseEvent, ReactNode} from 'react';
import {HelpCircle} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/arc/popover/popover';
import {cn} from '@/lib/utils';

export interface HelpPopoverProps {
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

  const handleTriggerClick = (event: MouseEvent<HTMLButtonElement>) => {
    event.stopPropagation();
  };

  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type='button'
          aria-label={resolvedAriaLabel}
          data-testid={testId}
          onClick={handleTriggerClick}
          className={cn(
            'inline-flex size-4 shrink-0 items-center justify-center rounded-full text-muted-foreground/80 transition-colors hover:text-foreground',
            className,
          )}
        >
          <HelpCircle className={cn('size-3.5', iconClassName)} aria-hidden />
        </button>
      </PopoverTrigger>
      <PopoverContent
        side={side}
        align={align}
        sideOffset={6}
        collisionPadding={12}
        onClick={(event) => event.stopPropagation()}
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
