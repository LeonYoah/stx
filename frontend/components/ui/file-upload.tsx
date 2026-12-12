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

import * as React from 'react';
import {CircleAlert, File as FileIcon, Loader2} from 'lucide-react';
import {AnimatedUploadIcon as Upload, AnimatedXIcon as X} from '@/components/icons/animated';
import {useTranslations} from 'next-intl';

import {Button, buttonVariants} from '@/components/ui/button';
import {cn} from '@/lib/utils';
import type {VariantProps} from 'class-variance-authority';

function composeRefs<T>(
  ...refs: Array<React.Ref<T> | undefined | null>
): React.RefCallback<T> {
  return (node) => {
    for (const ref of refs) {
      if (!ref) {
        continue;
      }
      if (typeof ref === 'function') {
        ref(node);
      } else {
        (ref as React.MutableRefObject<T | null>).current = node;
      }
    }
  };
}

export type FileUploadVariant = 'dropzone' | 'button' | 'input' | 'menu-item';

export type FileUploadHandle = {

  open: () => void;

  clearInput: () => void;
};

export type FileUploadProps = {
  id?: string;
  accept?: string;
  disabled?: boolean;

  uploading?: boolean;

  value?: File | null;

  onFileChange?: (file: File | null) => void;

  resetOnSelect?: boolean;

  error?: string | null;
  variant?: FileUploadVariant;

  showSelectedFile?: boolean;

  showClear?: boolean;

  showFileSize?: boolean;

  emptyLabel?: React.ReactNode;

  emptyHint?: React.ReactNode;

  buttonLabel?: React.ReactNode;
  buttonVariant?: VariantProps<typeof buttonVariants>['variant'];
  buttonSize?: VariantProps<typeof buttonVariants>['size'];

  dropzoneContent?: React.ReactNode;

  children?: React.ReactNode;
  className?: string;
  inputClassName?: string;
  'data-testid'?: string;
};

function normalizeFileAccept(accept?: string): string | undefined {
  if (!accept) {
    return accept;
  }
  const tokens = accept
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean);
  const expanded: string[] = [];
  const pushUnique = (token: string) => {
    if (!expanded.includes(token)) {
      expanded.push(token);
    }
  };
  for (const token of tokens) {
    pushUnique(token);
    if (token.toLowerCase() === '.tar.gz') {
      pushUnique('.gz');
      pushUnique('application/gzip');
    }
  }
  return expanded.join(',');
}

function matchesFileAccept(file: File, accept?: string): boolean {
  if (!accept) {
    return true;
  }
  const tokens = accept
    .split(',')
    .map((item) => item.trim().toLowerCase())
    .filter(Boolean);
  if (tokens.length === 0) {
    return true;
  }
  const fileName = file.name.toLowerCase();
  const fileType = (file.type || '').toLowerCase();
  return tokens.some((token) => {
    if (token === '*' || token === '*/*') {
      return true;
    }
    if (token.startsWith('.')) {
      return fileName.endsWith(token);
    }
    if (token.endsWith('/*')) {
      return fileType.startsWith(token.slice(0, -1));
    }
    return fileType === token;
  });
}

export const FileUpload = React.forwardRef<FileUploadHandle, FileUploadProps>(
  function FileUpload(
    {
      id,
      accept,
      disabled = false,
      uploading = false,
      value,
      onFileChange,
      resetOnSelect = false,
      error = null,
      variant = 'button',
      showSelectedFile,
      showClear,
      showFileSize = true,
      emptyLabel,
      emptyHint,
      buttonLabel,
      buttonVariant = 'default',
      buttonSize = 'default',
      dropzoneContent,
      children,
      className,
      inputClassName,
      'data-testid': testId,
    },
    ref,
  ) {
    const t = useTranslations('common.fileUpload');
    const inputRef = React.useRef<HTMLInputElement>(null);
    const [dragActive, setDragActive] = React.useState(false);
    const [acceptError, setAcceptError] = React.useState<string | null>(null);
    const generatedId = React.useId();
    const inputId = id ?? generatedId;

    const isDisabled = disabled || uploading;
    const shouldShowSelected =
      showSelectedFile ?? (variant === 'dropzone' || variant === 'input');
    const shouldShowClear =
      showClear ?? (variant === 'dropzone' && value != null);

    const openPicker = React.useCallback(() => {
      if (isDisabled) {
        return;
      }
      inputRef.current?.click();
    }, [isDisabled]);

    const clearInput = React.useCallback(() => {
      if (inputRef.current) {
        inputRef.current.value = '';
      }
    }, []);

    const imperativeRef = variant === 'menu-item' ? null : ref;
    React.useImperativeHandle(
      imperativeRef,
      () => ({
        open: openPicker,
        clearInput,
      }),
      [openPicker, clearInput],
    );

    const resolvedAccept = React.useMemo(
      () => normalizeFileAccept(accept),
      [accept],
    );

    const emitFile = React.useCallback(
      (file: File | null) => {
        if (file && !matchesFileAccept(file, resolvedAccept)) {
          setAcceptError(t('invalidFileType', {accept: accept ?? resolvedAccept ?? ''}));
          clearInput();
          return;
        }
        setAcceptError(null);
        onFileChange?.(file);
        if (resetOnSelect || file == null) {
          clearInput();
        }
      },
      [accept, clearInput, onFileChange, resetOnSelect, resolvedAccept, t],
    );

    const handleInputChange = (event: React.ChangeEvent<HTMLInputElement>) => {
      const file = event.target.files?.[0] ?? null;
      if (file) {
        emitFile(file);
      } else if (!resetOnSelect) {

        clearInput();
      }
    };

    const handleClear = (event?: React.MouseEvent) => {
      event?.preventDefault();
      event?.stopPropagation();
      if (isDisabled) {
        return;
      }
      emitFile(null);
    };

    const handleDrag = (event: React.DragEvent) => {
      event.preventDefault();
      event.stopPropagation();
      if (isDisabled) {
        return;
      }
      if (event.type === 'dragenter' || event.type === 'dragover') {
        setDragActive(true);
      } else if (event.type === 'dragleave') {
        setDragActive(false);
      }
    };

    const handleDrop = (event: React.DragEvent) => {
      event.preventDefault();
      event.stopPropagation();
      setDragActive(false);
      if (isDisabled) {
        return;
      }
      const file = event.dataTransfer.files?.[0] ?? null;
      if (file) {
        emitFile(file);
      }
    };

    const effectiveError = error != null && error !== '' ? error : acceptError;

    const hiddenInput = (
      <input
        ref={inputRef}
        id={inputId}
        type='file'
        accept={resolvedAccept}
        disabled={isDisabled}
        className='sr-only'
        tabIndex={-1}
        aria-hidden={variant === 'input' ? undefined : true}
        data-testid={testId ? `${testId}-input` : undefined}
        onChange={handleInputChange}
      />
    );

    const errorBlock =
      effectiveError != null && effectiveError !== '' ? (
        <div
          role='alert'
          className='flex items-center gap-2 text-destructive text-sm'
          data-testid={testId ? `${testId}-error` : undefined}
        >
          <CircleAlert className='h-4 w-4 shrink-0' />
          <span className='min-w-0 break-words'>{effectiveError}</span>
        </div>
      ) : null;

    const selectedBanner =
      shouldShowSelected && value ? (
        <div
          className='rounded-md border bg-muted/20 px-3 py-2 text-xs text-muted-foreground'
          data-testid={testId ? `${testId}-selected` : undefined}
        >
          <span className='whitespace-nowrap'>{t('selectedFile')}: </span>
          <span className='font-medium text-foreground break-all'>
            {value.name}
          </span>
        </div>
      ) : null;

    if (variant === 'menu-item') {

      return (
        <label
          ref={composeRefs(ref as React.Ref<HTMLLabelElement>)}
          className={cn(
            'relative cursor-pointer',
            isDisabled && 'pointer-events-none opacity-50',
            className,
          )}
          data-testid={testId}
        >
          {children}
          {hiddenInput}
        </label>
      );
    }

    if (variant === 'input') {

      const emptyText =
        typeof emptyLabel === 'string' ? emptyLabel : t('noFileChosen');
      return (
        <div className={cn('space-y-2', className)} data-testid={testId}>
          {hiddenInput}
          <button
            type='button'
            disabled={isDisabled}
            data-slot='input'
            data-testid={testId ? `${testId}-trigger` : undefined}
            className={cn(
              'dark:bg-input/30 border-input flex h-9 w-full min-w-0 items-center gap-2 rounded-md border bg-transparent px-1.5 py-1 text-left text-base shadow-xs transition-[color,box-shadow] outline-none disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 md:text-sm',
              'focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]',

              error &&
                'border-destructive ring-destructive/20 dark:ring-destructive/40',
              inputClassName,
            )}
            onClick={openPicker}
          >
            <span className='inline-flex h-6 shrink-0 items-center gap-1.5 rounded-sm bg-muted px-2 text-xs font-medium text-foreground whitespace-nowrap'>
              {uploading ? (
                <Loader2 className='h-3.5 w-3.5 animate-spin' />
              ) : (
                <Upload className='h-3.5 w-3.5' />
              )}
              {t('chooseFile')}
            </span>
            <span
              className={cn(
                'min-w-0 truncate',
                value ? 'text-foreground' : 'text-muted-foreground',
              )}
              title={value?.name}
            >
              {value?.name ?? emptyText}
            </span>
          </button>
          {selectedBanner}
          {errorBlock}
        </div>
      );
    }

    if (variant === 'button') {
      return (
        <div className={cn('space-y-2', className)} data-testid={testId}>
          {hiddenInput}
          <Button
            type='button'
            variant={buttonVariant}
            size={buttonSize}
            disabled={isDisabled}
            className={cn(buttonSize === 'default' && 'w-full')}
            data-testid={testId ? `${testId}-trigger` : undefined}
            onClick={openPicker}
          >
            {uploading ? (
              <Loader2 className='h-4 w-4 animate-spin' />
            ) : (
              <Upload className='h-4 w-4' />
            )}
            {buttonLabel ?? t('chooseFile')}
          </Button>
          {selectedBanner}
          {errorBlock}
        </div>
      );
    }

    return (
      <div className={cn('space-y-2', className)} data-testid={testId}>
        <div
          role='button'
          tabIndex={isDisabled ? -1 : 0}
          aria-disabled={isDisabled || undefined}
          aria-label={
            typeof emptyLabel === 'string' ? emptyLabel : t('chooseFile')
          }
          className={cn(
            'relative rounded-lg border-2 border-dashed p-5 text-center transition-colors',
            dragActive
              ? 'border-primary bg-primary/5'
              : 'border-muted-foreground/25 hover:border-primary/50 hover:bg-muted/20',
            value ? 'bg-muted/50' : '',
            isDisabled
              ? 'pointer-events-none cursor-not-allowed opacity-50'
              : 'cursor-pointer',
          )}
          onClick={openPicker}
          onKeyDown={(event) => {
            if (event.key === 'Enter' || event.key === ' ') {
              event.preventDefault();
              openPicker();
            }
          }}
          onDragEnter={handleDrag}
          onDragLeave={handleDrag}
          onDragOver={handleDrag}
          onDrop={handleDrop}
        >
          {hiddenInput}
          {value ? (
            <div className='flex items-center justify-center gap-3'>
              <FileIcon className='h-8 w-8 shrink-0 text-primary' />
              <div className='min-w-0 text-left'>
                <p className='truncate font-medium' title={value.name}>
                  {value.name}
                </p>
                {showFileSize ? (
                  <p className='text-sm text-muted-foreground whitespace-nowrap'>
                    {(value.size / 1024 / 1024).toFixed(2)} MB
                  </p>
                ) : null}
              </div>
              {shouldShowClear ? (
                <Button
                  type='button'
                  variant='ghost'
                  size='icon'
                  aria-label={t('clearFile')}
                  disabled={isDisabled}
                  data-testid={testId ? `${testId}-clear` : undefined}
                  onClick={handleClear}
                >
                  <X className='h-4 w-4' />
                </Button>
              ) : null}
            </div>
          ) : dropzoneContent != null ? (
            dropzoneContent
          ) : (
            <div className='space-y-2'>
              <Upload className='mx-auto h-10 w-10 text-muted-foreground' />
              <p className='text-muted-foreground'>
                {emptyLabel ?? t('dragDropOrClick')}
              </p>
              {emptyHint ? (
                <p className='text-xs text-muted-foreground'>{emptyHint}</p>
              ) : null}
              {uploading ? (
                <p className='text-xs text-muted-foreground'>
                  {t('uploading')}
                </p>
              ) : null}
            </div>
          )}
        </div>
        {variant !== 'dropzone' || !value ? selectedBanner : null}
        {errorBlock}
      </div>
    );
  },
);

FileUpload.displayName = 'FileUpload';
