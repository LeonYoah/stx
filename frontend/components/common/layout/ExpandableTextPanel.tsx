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

import {Fragment, useCallback, useMemo, useState, type CSSProperties, type ReactNode} from 'react';
import {useTranslations} from 'next-intl';
import {
  AnimatedCopyIcon as Copy,
  AnimatedMaximize2Icon as Maximize2,
} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {Button} from '@/components/ui/button';
import {
  Dialog,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  WorkbenchDialogContent,
} from '@/components/ui/dialog';
import {writeClipboard} from '@/components/arc/lib/use-copy-feedback';
import {CopyButton} from '@/components/arc/copy-button/copy-button';

export type ExpandableTextPanelTone = 'dark' | 'plain';

export type ExpandableTextPanelProps = {

  title?: ReactNode;

  subtitle?: ReactNode;

  content?: string | null;
  emptyLabel?: string;

  height?: number | string;

  className?: string;

  bodyClassName?: string;
  tone?: ExpandableTextPanelTone;

  wrap?: boolean;

  emphasisPattern?: RegExp;
  showCopy?: boolean;
  showExpand?: boolean;

  showToolbar?: boolean;
  copyLabel?: string;
  expandLabel?: string;
  copiedLabel?: string;

  onCopy?: (text: string) => void;
  toolbarExtra?: ReactNode;
};

function resolveHeight(height: number | string | undefined): CSSProperties {
  if (height == null) {
    return {height: 260};
  }
  if (typeof height === 'number') {
    return {height};
  }

  if (height === 'flex' || height === 'auto') {
    return {};
  }
  return {height};
}

export function ExpandableTextPanel({
  title,
  subtitle,
  content,
  emptyLabel,
  height = 260,
  className,
  bodyClassName,
  tone = 'dark',
  wrap = false,
  emphasisPattern,
  showCopy = true,
  showExpand = true,
  showToolbar,
  copyLabel,
  expandLabel,
  copiedLabel,
  onCopy,
  toolbarExtra,
}: ExpandableTextPanelProps) {
  const t = useTranslations('common');
  const [expanded, setExpanded] = useState(false);

  const resolvedEmpty = emptyLabel ?? t('noContent');
  const resolvedCopyLabel = copyLabel ?? t('copyFullText');
  const resolvedExpandLabel = expandLabel ?? t('expandView');
  const displayText = useMemo(() => {
    const raw = typeof content === 'string' ? content : '';
    return raw.length > 0 ? raw : resolvedEmpty;
  }, [content, resolvedEmpty]);
  const hasContent = typeof content === 'string' && content.trim().length > 0;

  const renderedContent = useMemo(() => {
    if (!emphasisPattern) {
      return displayText;
    }
    const pattern = emphasisPattern.global
      ? new RegExp(
          emphasisPattern.source,
          emphasisPattern.flags.replace('g', ''),
        )
      : emphasisPattern;
    const emphasisClass =
      tone === 'dark'
        ? 'font-semibold text-zinc-50'
        : 'font-semibold text-foreground';
    return displayText.split('\n').map((line, index) => (
      <Fragment key={index}>
        {index > 0 ? '\n' : null}
        {pattern.test(line) ? (
          <span className={emphasisClass}>{line}</span>
        ) : (
          line
        )}
      </Fragment>
    ));
  }, [displayText, emphasisPattern, tone]);

  const toolbarVisible =
    showToolbar ??
    Boolean(title || subtitle || showCopy || showExpand || toolbarExtra);

  const handleCopy = useCallback(() => {
    if (!hasContent) {
      return;
    }
    const text = content as string;
    if (onCopy) {
      onCopy(text);
      return;
    }
    void writeClipboard(text).then(
      () => undefined,
      () => {
        toast.error(t('copyFailed'));
      },
    );
  }, [content, hasContent, onCopy, t]);

  const preClassName = cn(
    'p-3.5 font-mono text-[11px] leading-relaxed select-text',
    wrap
      ? 'whitespace-pre-wrap break-all'
      : 'whitespace-pre min-w-max',
    tone === 'dark' ? 'text-zinc-300' : 'text-foreground/90',
  );

  const shellClassName = cn(
    'relative overflow-hidden rounded-lg border shadow-inner',
    tone === 'dark'
      ? 'border-zinc-800 bg-zinc-950 text-zinc-200 dark:bg-zinc-900/95'
      : 'border-border/80 bg-background text-foreground',
    className,
  );

  const chromeClassName = cn(
    'flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1.5 text-[11px] font-mono',
    tone === 'dark'
      ? 'border-zinc-800/80 bg-zinc-900/70 text-zinc-400'
      : 'border-border/60 bg-muted/30 text-muted-foreground',
  );

  const heightStyle = resolveHeight(height);
  const isFlexHeight = height === 'flex' || height === 'auto';

  const scrollBody = (
    <div
      className={cn(
        'overflow-auto overscroll-contain',
        isFlexHeight ? 'min-h-0 flex-1' : undefined,
        bodyClassName,
      )}
      style={isFlexHeight ? undefined : heightStyle}
    >
      <pre className={preClassName}>{renderedContent}</pre>
    </div>
  );

  const actionButtons = (hasContent || toolbarExtra) && (
    <div className='ml-auto flex min-w-0 flex-wrap items-center justify-end gap-1.5'>
      {toolbarExtra}
      {showExpand && hasContent ? (
        <Button
          type='button'
          variant='outline'
          size='sm'
          className='h-7 text-xs gap-1'
          onClick={() => setExpanded(true)}
        >
          <Maximize2 className='h-3.5 w-3.5' />
          <span>{resolvedExpandLabel}</span>
        </Button>
      ) : null}
      {showCopy && hasContent ? (
        onCopy ? (
          <Button
            type='button'
            variant='outline'
            size='sm'
            className='h-7 text-xs gap-1'
            onClick={handleCopy}
          >
            <Copy className='h-3.5 w-3.5' />
            <span>{resolvedCopyLabel}</span>
          </Button>
        ) : (
          <CopyButton
            value={content as string}
            label={resolvedCopyLabel}
            {...(copiedLabel !== undefined ? {copiedLabel} : {})}
            variant='plain'
            className='h-7 px-2 text-xs border border-border'
          />
        )
      ) : null}
    </div>
  );

  return (
    <>
      <div
        className={cn(
          shellClassName,
          isFlexHeight && 'flex min-h-0 flex-1 flex-col',
        )}
      >
        {toolbarVisible ? (
          <div className={chromeClassName}>
            <div className='min-w-0 flex flex-col gap-0.5'>
              {title ? (
                <span className='truncate text-foreground/80 dark:text-zinc-300'>
                  {title}
                </span>
              ) : null}
              {subtitle ? (
                <span className='truncate max-w-[320px] opacity-80'>
                  {subtitle}
                </span>
              ) : null}
            </div>
            {actionButtons}
          </div>
        ) : null}
        {scrollBody}
      </div>

      {showExpand ? (
        <Dialog open={expanded} onOpenChange={setExpanded}>

          <WorkbenchDialogContent
            className='z-[70] gap-0 border border-border/80 p-0 shadow-2xl dark:border-border/60'
            overlayClassName='z-[70]'
          >
            <DialogHeader className='shrink-0 space-y-1 border-b px-4 py-3 pr-12 text-left'>
              <DialogTitle className='text-base'>
                {title || resolvedExpandLabel}
              </DialogTitle>
              {subtitle ? (
                <DialogDescription className='font-mono text-xs truncate'>
                  {subtitle}
                </DialogDescription>
              ) : (
                <DialogDescription className='sr-only'>
                  {resolvedExpandLabel}
                </DialogDescription>
              )}
            </DialogHeader>
            {(showCopy || toolbarExtra) && hasContent ? (
              <div className='flex shrink-0 items-center justify-end gap-2 border-b bg-muted/20 px-4 py-2'>
                {toolbarExtra}
                {showCopy ? (
                  onCopy ? (
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      className='h-7 text-xs gap-1'
                      onClick={handleCopy}
                    >
                      <Copy className='h-3.5 w-3.5' />
                      <span>{resolvedCopyLabel}</span>
                    </Button>
                  ) : (
                    <CopyButton
                      value={content as string}
                      label={resolvedCopyLabel}
                      {...(copiedLabel !== undefined ? {copiedLabel} : {})}
                      variant='plain'
                      className='h-7 px-2 text-xs border border-border'
                    />
                  )
                ) : null}
              </div>
            ) : null}
            <div
              className={cn(
                'min-h-0 flex-1 overflow-auto overscroll-contain',
                tone === 'dark' ? 'bg-zinc-950 text-zinc-200' : 'bg-background',
              )}
            >
              <pre
                className={cn(
                  preClassName,
                  'p-4 text-xs',
                  tone === 'dark' ? 'text-zinc-300' : undefined,
                )}
              >
                {renderedContent}
              </pre>
            </div>
          </WorkbenchDialogContent>
        </Dialog>
      ) : null}
    </>
  );
}
