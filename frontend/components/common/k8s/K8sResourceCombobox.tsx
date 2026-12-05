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
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {Check, ChevronDown} from 'lucide-react';
import {AnimatedPlusIcon as Plus, AnimatedXIcon as X} from '@/components/icons/animated';
import {cn} from '@/lib/utils';

export interface K8sResourceComboboxOption {
  value: string;
  label?: string;
}

export interface K8sResourceComboboxEmptyOption {
  value: string;
  label: string;
}

interface K8sResourceComboboxBaseProps {
  id?: string;
  label?: string;
  labelExtra?: ReactNode;
  'aria-label'?: string;
  description?: string;
  error?: string;
  options: ReadonlyArray<string | K8sResourceComboboxOption>;
  placeholder?: string;
  emptyMessage?: string;
  disabled?: boolean;
  required?: boolean;
  loading?: boolean;
  clearable?: boolean;
  className?: string;
  inputClassName?: string;
  'data-testid'?: string;
  'aria-invalid'?: boolean;
  emptyOption?: K8sResourceComboboxEmptyOption;
}

export interface K8sResourceComboboxSingleProps
  extends K8sResourceComboboxBaseProps {
  mode?: 'single';
  value: string;
  onChange: (value: string) => void;
}

export interface K8sResourceComboboxMultipleProps
  extends K8sResourceComboboxBaseProps {
  mode: 'multiple';
  value: string[];
  onChange: (value: string[]) => void;
}

export type K8sResourceComboboxProps =
  | K8sResourceComboboxSingleProps
  | K8sResourceComboboxMultipleProps;

interface NormalizedOption {
  value: string;
  label: string;
}

type MenuItem =
  | {kind: 'empty'; value: string; label: string}
  | {kind: 'option'; value: string; label: string}
  | {kind: 'custom'; value: string; label: string};

function normalizeOptions(
  options: ReadonlyArray<string | K8sResourceComboboxOption>,
): NormalizedOption[] {
  const seen = new Set<string>();
  const result: NormalizedOption[] = [];
  for (const item of options) {
    const rawValue = typeof item === 'string' ? item : item.value;
    const value = rawValue.trim();
    if (!value || seen.has(value)) {
      continue;
    }
    seen.add(value);
    const label =
      typeof item === 'string' ? value : item.label?.trim() || value;
    result.push({value, label});
  }
  return result;
}

function parseMultipleTokens(raw: string): string[] {
  const seen = new Set<string>();
  const tokens: string[] = [];
  for (const part of raw.split(/[\s,]+/)) {
    const trimmed = part.trim();
    if (trimmed && !seen.has(trimmed)) {
      seen.add(trimmed);
      tokens.push(trimmed);
    }
  }
  return tokens;
}

export function K8sResourceCombobox(props: K8sResourceComboboxProps) {
  const {
    id,
    label,
    labelExtra,
    'aria-label': ariaLabel,
    description,
    error,
    options,
    placeholder,
    emptyMessage,
    disabled = false,
    required = false,
    loading = false,
    clearable = true,
    className,
    inputClassName,
    'data-testid': testId,
    'aria-invalid': ariaInvalid,
    emptyOption,
  } = props;

  const isMultiple = props.mode === 'multiple';
  const t = useTranslations();
  const generatedId = useId();
  const controlId = id ?? generatedId;
  const listboxId = `${controlId}-listbox`;
  const descriptionId = description ? `${controlId}-description` : undefined;
  const errorId = error ? `${controlId}-error` : undefined;
  const describedBy =
    [descriptionId, errorId].filter(Boolean).join(' ') || undefined;

  const warnedRef = useRef(false);
  useEffect(() => {
    if (
      process.env.NODE_ENV !== 'production' &&
      !warnedRef.current &&
      !label &&
      !ariaLabel
    ) {
      warnedRef.current = true;
      console.warn(
        '[k8s/K8sResourceCombobox] Combobox without a visible `label` must pass `aria-label`.',
      );
    }
  }, [label, ariaLabel]);

  const rootRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const optionRefs = useRef<Record<string, HTMLButtonElement | null>>({});

  const [open, setOpen] = useState(false);
  const [isFiltering, setIsFiltering] = useState(false);
  const [draft, setDraft] = useState('');
  const [activeIndex, setActiveIndex] = useState(-1);

  const normalizedOptions = useMemo(() => normalizeOptions(options), [options]);
  const hasDropdown = normalizedOptions.length > 0;
  const optionLabelMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const option of normalizedOptions) {
      map.set(option.value, option.label);
    }
    return map;
  }, [normalizedOptions]);

  const singleValue = !isMultiple ? props.value : '';
  const multipleValues = useMemo(
    () => (isMultiple ? props.value : []),
    [isMultiple, props.value],
  );
  const selectedSet = useMemo(() => new Set(multipleValues), [multipleValues]);

  const menuItems = useMemo<MenuItem[]>(() => {
    if (!hasDropdown) {
      return [];
    }
    const rawQuery = isMultiple ? draft : isFiltering ? singleValue : '';
    const trimmedQuery = rawQuery.trim();
    const lowerQuery = trimmedQuery.toLowerCase();
    const items: MenuItem[] = [];

    if (!isMultiple && emptyOption) {
      if (
        !lowerQuery ||
        emptyOption.label.toLowerCase().includes(lowerQuery)
      ) {
        items.push({
          kind: 'empty',
          value: emptyOption.value,
          label: emptyOption.label,
        });
      }
    }

    for (const option of normalizedOptions) {
      if (
        !lowerQuery ||
        option.label.toLowerCase().includes(lowerQuery) ||
        option.value.toLowerCase().includes(lowerQuery)
      ) {
        items.push({
          kind: 'option',
          value: option.value,
          label: option.label,
        });
      }
    }

    if (
      trimmedQuery.length > 0 &&
      !normalizedOptions.some((option) => option.value === trimmedQuery) &&
      (isMultiple || emptyOption?.value !== trimmedQuery)
    ) {
      items.push({
        kind: 'custom',
        value: trimmedQuery,
        label: t('common.useCustomValue', {value: trimmedQuery}),
      });
    }

    return items;
  }, [
    draft,
    emptyOption,
    hasDropdown,
    isFiltering,
    isMultiple,
    normalizedOptions,
    singleValue,
    t,
  ]);

  useEffect(() => {
    const handlePointerDown = (event: PointerEvent) => {
      if (rootRef.current && !rootRef.current.contains(event.target as Node)) {
        setOpen(false);
        setIsFiltering(false);
        setActiveIndex(-1);
      }
    };
    document.addEventListener('pointerdown', handlePointerDown);
    return () => document.removeEventListener('pointerdown', handlePointerDown);
  }, []);

  useEffect(() => {
    if (!open || activeIndex < 0) {
      return;
    }
    const activeItem = menuItems[activeIndex];
    if (!activeItem) {
      return;
    }
    const key = `${activeItem.kind}:${activeItem.value}`;
    const element = optionRefs.current[key];
    const listbox = element?.parentElement;
    if (element && listbox) {
      const top = element.offsetTop;
      const bottom = top + element.offsetHeight;
      if (top < listbox.scrollTop) {
        listbox.scrollTop = top;
      } else if (bottom > listbox.scrollTop + listbox.clientHeight) {
        listbox.scrollTop = bottom - listbox.clientHeight;
      }
    }
  }, [activeIndex, menuItems, open]);

  const commitMultipleTokens = (raw: string) => {
    if (props.mode !== 'multiple') {
      return;
    }
    const tokens = parseMultipleTokens(raw);
    if (tokens.length === 0) {
      return;
    }
    const next = [...props.value];
    let changed = false;
    for (const token of tokens) {
      if (!selectedSet.has(token)) {
        next.push(token);
        changed = true;
      }
    }
    if (changed) {
      props.onChange(next);
    }
  };

  const toggleMultipleValue = (val: string) => {
    if (props.mode !== 'multiple') {
      return;
    }
    if (selectedSet.has(val)) {
      props.onChange(props.value.filter((item) => item !== val));
    } else {
      props.onChange([...props.value, val]);
    }
  };

  const selectMenuItem = (item: MenuItem) => {
    if (props.mode === 'multiple') {
      if (item.kind === 'custom') {
        commitMultipleTokens(item.value);
        setDraft('');
      } else {
        toggleMultipleValue(item.value);
        setDraft('');
      }
      setActiveIndex(-1);
      inputRef.current?.focus();
      return;
    }
    props.onChange(item.value);
    setOpen(false);
    setIsFiltering(false);
    setActiveIndex(-1);
  };

  const handleInputKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (disabled) {
      return;
    }
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      if (!hasDropdown) {
        return;
      }
      event.preventDefault();
      if (!open) {
        setOpen(true);
        setIsFiltering(false);
        setActiveIndex(0);
        return;
      }
      if (menuItems.length === 0) {
        return;
      }
      setActiveIndex((prev) =>
        event.key === 'ArrowDown'
          ? (prev + 1) % menuItems.length
          : (prev - 1 + menuItems.length) % menuItems.length,
      );
      return;
    }

    if (event.key === 'Enter') {
      if (props.mode === 'multiple') {
        if (open && activeIndex >= 0 && menuItems[activeIndex]) {
          event.preventDefault();
          selectMenuItem(menuItems[activeIndex]);
          return;
        }
        if (draft.trim()) {
          event.preventDefault();
          commitMultipleTokens(draft);
          setDraft('');
          setActiveIndex(-1);
          return;
        }
        if (open) {
          event.preventDefault();
          setOpen(false);
        }
        return;
      }

      if (open && activeIndex >= 0 && menuItems[activeIndex]) {
        event.preventDefault();
        selectMenuItem(menuItems[activeIndex]);
        return;
      }
      if (open) {
        event.preventDefault();
        setOpen(false);
        setIsFiltering(false);
        setActiveIndex(-1);
      }
      return;
    }

    if (
      event.key === 'Backspace' &&
      props.mode === 'multiple' &&
      draft === '' &&
      props.value.length > 0
    ) {
      props.onChange(props.value.slice(0, -1));
      return;
    }

    if (event.key === 'Escape' && (open || (isMultiple && draft))) {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      setIsFiltering(false);
      setActiveIndex(-1);
      if (isMultiple) {
        setDraft('');
      }
    }
  };

  const invalid = Boolean(error || ariaInvalid);
  const activeItem =
    open && activeIndex >= 0 ? menuItems[activeIndex] : undefined;
  const activeOptionId = activeItem
    ? `${controlId}-option-${activeItem.kind}-${activeItem.value}`
    : undefined;

  const accessibleName = label || ariaLabel || '';
  const showSingleClear =
    !isMultiple && clearable && !disabled && singleValue.length > 0;
  const showMultiClear =
    isMultiple && clearable && !disabled && multipleValues.length > 0;

  return (
    <div
      ref={rootRef}
      className={cn('relative grid min-w-0 content-start gap-2', className)}
    >
      {label ? (
        <div className='flex items-center gap-1.5'>
          <label
            htmlFor={controlId}
            className='text-sm font-medium leading-[var(--leading-body)] text-foreground'
          >
            {label}
          </label>
          {labelExtra}
        </div>
      ) : null}

      <div
        onClick={() => {
          if (!disabled) {
            inputRef.current?.focus();
          }
        }}
        className={cn(
          'relative flex min-h-[var(--control-height-md)] w-full items-center gap-1.5 rounded-[var(--radius-control)] border bg-[var(--surface)] text-sm text-[var(--foreground)] transition-colors',
          isMultiple ? 'flex-wrap px-2.5 py-1' : 'px-3',
          invalid
            ? 'border-[var(--danger)]'
            : open
              ? 'border-[var(--border-strong)] bg-[var(--surface-muted)]'
              : 'border-[var(--border)] hover:border-[var(--border-strong)] focus-within:border-[var(--foreground)]',
          disabled && 'cursor-default bg-[var(--surface-muted)] opacity-50',
        )}
      >
        {isMultiple
          ? multipleValues.map((item) => {
              const displayLabel = optionLabelMap.get(item) || item;
              return (
                <span
                  key={item}
                  data-testid={testId ? `${testId}-chip-${item}` : undefined}
                  className='inline-flex max-w-full items-center gap-1 rounded-full border-[0.5px] border-[var(--border)] bg-[var(--surface-muted)] px-2 py-0.5 font-mono text-xs text-[var(--foreground)]'
                >
                  <span className='truncate'>{displayLabel}</span>
                  {!disabled ? (
                    <button
                      type='button'
                      aria-label={t('common.removeItem', {item: displayLabel})}
                      data-testid={
                        testId ? `${testId}-remove-${item}` : undefined
                      }
                      onMouseDown={(event) => event.preventDefault()}
                      onClick={(event) => {
                        event.stopPropagation();
                        if (props.mode === 'multiple') {
                          props.onChange(
                            props.value.filter((entry) => entry !== item),
                          );
                        }
                      }}
                      className='inline-flex size-3.5 shrink-0 items-center justify-center rounded-full text-[var(--text-muted)] transition-colors hover:text-[var(--foreground)]'
                    >
                      <X className='size-3.5' aria-hidden />
                    </button>
                  ) : null}
                </span>
              );
            })
          : null}

        <input
          ref={inputRef}
          id={controlId}
          type='text'
          role={hasDropdown ? 'combobox' : undefined}
          required={required}
          disabled={disabled}
          value={isMultiple ? draft : singleValue}
          placeholder={
            isMultiple
              ? multipleValues.length === 0
                ? placeholder
                : undefined
              : placeholder
          }
          aria-label={label ? undefined : accessibleName}
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy}
          aria-expanded={hasDropdown ? open : undefined}
          aria-controls={hasDropdown && open ? listboxId : undefined}
          aria-autocomplete={hasDropdown ? 'list' : undefined}
          aria-activedescendant={hasDropdown ? activeOptionId : undefined}
          data-testid={testId}
          onFocus={() => {
            if (!disabled && hasDropdown) {
              setOpen(true);
              setIsFiltering(false);
              setActiveIndex(-1);
            }
          }}
          onClick={() => {
            if (!disabled && hasDropdown) {
              setOpen(true);
              setIsFiltering(false);
            }
          }}
          onChange={(event) => {
            if (props.mode === 'multiple') {
              setDraft(event.target.value);
              if (hasDropdown) {
                setOpen(true);
                setActiveIndex(-1);
              }
              return;
            }
            setIsFiltering(true);
            props.onChange(event.target.value);
            if (hasDropdown) {
              setOpen(true);
              setActiveIndex(-1);
            }
          }}
          onBlur={(event) => {
            if (rootRef.current?.contains(event.relatedTarget as Node | null)) {
              return;
            }
            if (props.mode === 'multiple' && draft.trim()) {
              commitMultipleTokens(draft);
              setDraft('');
            }
            setOpen(false);
            setIsFiltering(false);
            setActiveIndex(-1);
          }}
          onKeyDown={handleInputKeyDown}
          className={cn(
            'min-w-0 flex-1 border-0 bg-transparent p-0 text-sm leading-[var(--leading-body)] text-[var(--foreground)] outline-none placeholder:text-[var(--text-muted)] disabled:cursor-default',
            isMultiple ? 'min-w-[7rem] py-0.5' : 'h-full',
            inputClassName,
          )}
        />

        {showSingleClear || showMultiClear ? (
          <button
            type='button'
            aria-label={t('common.clearSelection')}
            data-testid={testId ? `${testId}-clear` : undefined}
            onMouseDown={(event) => event.preventDefault()}
            onClick={(event) => {
              event.preventDefault();
              event.stopPropagation();
              if (props.mode === 'multiple') {
                props.onChange([]);
                setDraft('');
              } else {
                props.onChange('');
                setIsFiltering(false);
              }
              inputRef.current?.focus();
              if (hasDropdown) {
                setOpen(true);
              }
            }}
            className='inline-flex size-5 shrink-0 items-center justify-center rounded-full text-[var(--text-muted)] transition-colors hover:bg-[var(--surface-muted)] hover:text-[var(--foreground)]'
          >
            <X className='size-3.5' aria-hidden />
          </button>
        ) : null}

        {hasDropdown && !disabled ? (
          <button
            type='button'
            tabIndex={-1}
            aria-label={accessibleName || t('common.pleaseSelect')}
            data-testid={testId ? `${testId}-toggle` : undefined}
            onMouseDown={(event) => event.preventDefault()}
            onClick={(event) => {
              event.stopPropagation();
              setOpen((prev) => {
                const next = !prev;
                if (next) {
                  setIsFiltering(false);
                  setActiveIndex(-1);
                  inputRef.current?.focus();
                }
                return next;
              });
            }}
            className='inline-flex size-5 shrink-0 items-center justify-center text-[var(--text-muted)] transition-transform'
          >
            <ChevronDown
              className={cn(
                'size-4 transition-transform duration-150',
                open && 'rotate-180',
              )}
              aria-hidden
            />
          </button>
        ) : null}
      </div>

      {hasDropdown && open ? (
        <div
          id={listboxId}
          role='listbox'
          aria-label={accessibleName || t('common.pleaseSelect')}
          aria-multiselectable={isMultiple || undefined}
          data-testid={testId ? `${testId}-listbox` : undefined}
          className='absolute left-0 right-0 top-[calc(100%+4px)] z-[80] max-h-60 overflow-y-auto overscroll-contain rounded-[var(--radius-popover)] border border-[var(--border)] bg-[var(--surface-raised)] p-1 text-[var(--foreground)] shadow-[var(--shadow-floating)]'
        >
          {menuItems.length > 0 ? (
            menuItems.map((item, index) => {
              const key = `${item.kind}:${item.value}`;
              const isSelected =
                item.kind === 'custom'
                  ? false
                  : isMultiple
                    ? selectedSet.has(item.value)
                    : singleValue === item.value;
              const isActive = index === activeIndex;
              return (
                <button
                  key={key}
                  ref={(element) => {
                    optionRefs.current[key] = element;
                  }}
                  id={`${controlId}-option-${item.kind}-${item.value}`}
                  type='button'
                  role='option'
                  aria-selected={isSelected}
                  data-active={isActive ? 'true' : undefined}
                  onMouseDown={(event) => event.preventDefault()}
                  onMouseEnter={() => setActiveIndex(index)}
                  onClick={() => selectMenuItem(item)}
                  className={cn(
                    'flex min-h-8 w-full items-center justify-between gap-2 rounded-[calc(var(--radius-popover)-4px)] px-2.5 py-1 text-left text-sm text-[var(--foreground)] transition-colors',
                    isActive && 'bg-[var(--surface-muted)]',
                  )}
                >
                  <span className='flex min-w-0 flex-1 items-center gap-1.5'>
                    {item.kind === 'custom' ? (
                      <Plus
                        className='size-3.5 shrink-0 text-[var(--text-secondary)]'
                        aria-hidden
                      />
                    ) : null}
                    <span
                      className={cn(
                        'truncate',
                        item.kind === 'option' && 'font-mono text-xs',
                      )}
                    >
                      {item.label}
                    </span>
                  </span>
                  {isSelected ? (
                    <Check
                      className='size-4 shrink-0 text-[var(--text-secondary)]'
                      aria-hidden
                    />
                  ) : null}
                </button>
              );
            })
          ) : (
            <div className='px-2.5 py-2 text-xs text-[var(--text-muted)]'>
              {loading
                ? t('common.loading')
                : emptyMessage || t('common.noMatchingData')}
            </div>
          )}
        </div>
      ) : null}

      {description ? (
        <span
          id={descriptionId}
          className='text-xs leading-[var(--leading-body)] text-[var(--text-muted)]'
        >
          {description}
        </span>
      ) : null}
      {error ? (
        <span
          id={errorId}
          role='alert'
          className='text-xs leading-[var(--leading-body)] text-[var(--danger)]'
        >
          {error}
        </span>
      ) : null}
    </div>
  );
}
