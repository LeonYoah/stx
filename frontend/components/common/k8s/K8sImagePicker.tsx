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

import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Check, ChevronDown} from 'lucide-react';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {Button} from '@/components/arc/button/button';
import {
  composeImageRef,
  extractVersionFromTag,
  listContainerRegistries,
  listRegistryTags,
  parseImageRef,
  type ContainerRegistry,
} from '@/lib/services/installer/registry.service';
import {compareSeatunnelVersions} from '@/lib/seatunnel-version';
import {cn} from '@/lib/utils';

export interface K8sImagePickerValue {
  image: string;
  seatunnelVersion: string;
}

interface K8sImagePickerProps {
  value: string;
  version?: string;
  initialImage?: string;
  autoSelectLatestTag?: boolean;
  fallbackVersion?: string;
  onChange: (value: K8sImagePickerValue) => void;
  id?: string;
  versionTestId?: string;
}

const DOCKER_HUB_HOST = 'docker.io';
const DOCKER_HUB_DEFAULT_REPO = 'apache/seatunnel';
const CUSTOM_REGISTRY_VALUE = '__custom__';
const TAG_DEBOUNCE_MS = 350;

function pickLatestSemverTag(tags: string[]): string {
  const candidates = tags
    .map((tag) => ({
      tag,
      ver: extractVersionFromTag(tag),
      isPlain: /^v?\d+\.\d+(?:\.\d+)?$/.test(tag.trim()),
    }))
    .filter((item) => item.ver !== '');
  if (candidates.length === 0) {
    return tags[0] || '';
  }
  candidates.sort((a, b) => {
    const cmp = compareSeatunnelVersions(b.ver, a.ver);
    if (cmp !== 0) {
      return cmp;
    }
    if (a.isPlain !== b.isPlain) {
      return a.isPlain ? -1 : 1;
    }
    return a.tag.localeCompare(b.tag);
  });
  return candidates[0].tag;
}

function defaultRepoForRegistry(reg: ContainerRegistry | null | undefined): string {
  if (!reg) {
    return '';
  }
  const configured = reg.default_repo?.trim();
  if (configured) {
    return configured;
  }
  return reg.host === DOCKER_HUB_HOST ? DOCKER_HUB_DEFAULT_REPO : '';
}

function looksLikeFullImageRef(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) {
    return false;
  }
  if (trimmed.includes(':')) {
    return true;
  }
  const firstSlash = trimmed.indexOf('/');
  if (firstSlash <= 0) {
    return false;
  }
  const firstSegment = trimmed.slice(0, firstSlash);
  return firstSegment.includes('.') || firstSegment === 'localhost';
}

export function K8sImagePicker({
  value,
  version: versionProp,
  initialImage,
  autoSelectLatestTag = false,
  fallbackVersion,
  onChange,
  id,
  versionTestId = 'k8s-version-input',
}: K8sImagePickerProps) {
  const t = useTranslations('k8s.imagePicker');
  const [registries, setRegistries] = useState<ContainerRegistry[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [registryValue, setRegistryValue] = useState('');
  const [repo, setRepo] = useState('');
  const [tag, setTag] = useState('');
  const [customImage, setCustomImage] = useState('');

  const [tags, setTags] = useState<string[]>([]);
  const [tagsLoading, setTagsLoading] = useState(false);
  const [tagsVerified, setTagsVerified] = useState(true);
  const [tagMenuOpen, setTagMenuOpen] = useState(false);

  const [localVersion, setLocalVersion] = useState(versionProp ?? '');
  const versionTouchedRef = useRef(false);
  const tagTouchedRef = useRef(false);
  const hydratedRef = useRef(false);
  const loadSeqRef = useRef(0);
  const lastEmittedImageRef = useRef<string | null>(null);
  const prevExternalValueRef = useRef(value);
  const tagBoxRef = useRef<HTMLDivElement | null>(null);
  const latestPropsRef = useRef({
    value,
    initialImage,
    versionProp,
    autoSelectLatestTag,
    fallbackVersion,
  });

  useEffect(() => {
    latestPropsRef.current = {
      value,
      initialImage,
      versionProp,
      autoSelectLatestTag,
      fallbackVersion,
    };
  }, [autoSelectLatestTag, fallbackVersion, initialImage, value, versionProp]);

  const isCustomMode = registryValue === CUSTOM_REGISTRY_VALUE;
  const currentVersion = versionProp !== undefined ? versionProp : localVersion;

  const updateVersionState = useCallback(
    (nextVersion: string) => {
      if (versionProp === undefined) {
        setLocalVersion(nextVersion);
      }
      return nextVersion;
    },
    [versionProp],
  );

  // 记录本次发出的 image，避免受控父组件回传同值时被误判为外部重置。
  // Record emitted image so controlled parent echoes are not treated as external resets.
  const emitChange = useCallback(
    (next: K8sImagePickerValue) => {
      lastEmittedImageRef.current = next.image;
      onChange(next);
    },
    [onChange],
  );

  const hydrateFromProps = useCallback(
    (
      items: ContainerRegistry[],
      targetValue: string,
      targetInitialImage: string,
      targetVersionProp: string | undefined,
    ) => {
      const trimmedValue = targetValue.trim();
      const trimmedInitial = targetInitialImage.trim();
      const findByHost = (host: string) =>
        items.find((item) => item.host.toLowerCase() === host.toLowerCase());

      if (trimmedValue) {
        const parsed = parseImageRef(trimmedValue);
        const matched = parsed ? findByHost(parsed.host) : undefined;
        if (parsed && matched) {
          setRegistryValue(String(matched.id));
          setRepo(parsed.repo);
          setTag(parsed.tag);
          if (!versionTouchedRef.current && !targetVersionProp) {
            setLocalVersion(extractVersionFromTag(parsed.tag));
          }
        } else {
          setRegistryValue(CUSTOM_REGISTRY_VALUE);
          setCustomImage(trimmedValue);
          if (!versionTouchedRef.current && !targetVersionProp && parsed) {
            setLocalVersion(extractVersionFromTag(parsed.tag));
          }
        }
        return;
      }

      if (trimmedInitial) {
        const parsed = parseImageRef(trimmedInitial);
        const matched = parsed ? findByHost(parsed.host) : undefined;
        if (parsed && matched) {
          setRegistryValue(String(matched.id));
          setRepo(parsed.repo);
          setTag('');
        } else {
          setRegistryValue(CUSTOM_REGISTRY_VALUE);
          setCustomImage(trimmedInitial);
        }
        return;
      }

      if (items.length > 0) {
        const sys = items.find((item) => item.is_system) || items[0];
        setRegistryValue(String(sys.id));
        setRepo(defaultRepoForRegistry(sys));
      } else {
        setRegistryValue(CUSTOM_REGISTRY_VALUE);
      }
    },
    [],
  );

  // 仅在挂载或手动重试时拉取仓库列表，绝不依赖受控 value/version，避免击键闪烁骨架屏丢失焦点。
  // Fetch registries only on mount or retry — never depend on controlled value/version so typing keeps focus.
  const load = useCallback(() => {
    const seq = ++loadSeqRef.current;
    setLoading(true);
    setLoadError(null);
    listContainerRegistries()
      .then((items) => {
        if (seq !== loadSeqRef.current) {
          return;
        }
        setRegistries(items);
        if (hydratedRef.current) {
          return;
        }
        hydratedRef.current = true;
        const snapshot = latestPropsRef.current;
        lastEmittedImageRef.current = snapshot.value;
        prevExternalValueRef.current = snapshot.value;
        hydrateFromProps(
          items,
          snapshot.value || '',
          snapshot.initialImage || '',
          snapshot.versionProp,
        );
      })
      .catch((err) => {
        if (seq !== loadSeqRef.current) {
          return;
        }
        setLoadError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (seq === loadSeqRef.current) {
          setLoading(false);
        }
      });
  }, [hydrateFromProps]);

  useEffect(() => {
    load();
    return () => {
      loadSeqRef.current += 1;
    };
  }, [load]);

  useEffect(() => {
    const prevValue = prevExternalValueRef.current;
    prevExternalValueRef.current = value;
    if (!hydratedRef.current || registries.length === 0) {
      return;
    }
    if (value === prevValue || value === lastEmittedImageRef.current) {
      return;
    }
    lastEmittedImageRef.current = value;
    hydrateFromProps(registries, value || '', initialImage || '', versionProp);
  }, [hydrateFromProps, initialImage, registries, value, versionProp]);

  useEffect(() => {
    if (!tagMenuOpen) {
      return;
    }
    const handlePointerDown = (event: PointerEvent) => {
      if (tagBoxRef.current && !tagBoxRef.current.contains(event.target as Node)) {
        setTagMenuOpen(false);
      }
    };
    document.addEventListener('pointerdown', handlePointerDown);
    return () => document.removeEventListener('pointerdown', handlePointerDown);
  }, [tagMenuOpen]);

  const registry = useMemo(
    () =>
      isCustomMode
        ? null
        : registries.find((item) => String(item.id) === registryValue) || null,
    [isCustomMode, registries, registryValue],
  );

  useEffect(() => {
    if (isCustomMode || !registry || !repo.trim()) {
      setTags([]);
      setTagsLoading(false);
      return;
    }
    let cancelled = false;
    setTagsLoading(true);
    const timer = setTimeout(() => {
      const applyAutoTag = (candidateTag: string) => {
        const snap = latestPropsRef.current;
        if (
          !snap.autoSelectLatestTag ||
          snap.initialImage?.trim() ||
          tagTouchedRef.current ||
          snap.value.trim()
        ) {
          return;
        }
        const trimmedTag = candidateTag.trim();
        if (!trimmedTag) {
          return;
        }
        const extracted = extractVersionFromTag(trimmedTag);
        const nextVer = versionTouchedRef.current ? currentVersion : extracted;
        setTag(trimmedTag);
        if (!versionTouchedRef.current) {
          updateVersionState(nextVer);
        }
        emitChange({
          image: composeImageRef(registry.host, repo.trim(), trimmedTag),
          seatunnelVersion: nextVer,
        });
      };

      listRegistryTags(registry.id, repo.trim())
        .then((items) => {
          if (!cancelled) {
            setTags(items);
            setTagsVerified(true);
            const best = pickLatestSemverTag(items);
            applyAutoTag(best || latestPropsRef.current.fallbackVersion || '');
          }
        })
        .catch(() => {
          if (!cancelled) {
            setTags([]);
            setTagsVerified(false);
            applyAutoTag(latestPropsRef.current.fallbackVersion || '');
          }
        })
        .finally(() => {
          if (!cancelled) {
            setTagsLoading(false);
          }
        });
    }, TAG_DEBOUNCE_MS);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isCustomMode, registry, repo]);

  const emitRegistry = useCallback(
    (nextHost: string, nextRepo: string, nextTag: string, nextVersion: string) => {
      emitChange({
        image: composeImageRef(nextHost, nextRepo, nextTag),
        seatunnelVersion: nextVersion,
      });
    },
    [emitChange],
  );

  const handleSelectRegistry = (nextVal: string) => {
    setTagMenuOpen(false);
    if (nextVal === CUSTOM_REGISTRY_VALUE) {
      const derived = registry ? composeImageRef(registry.host, repo, tag) : '';
      const nextCustom = customImage || derived;
      setRegistryValue(CUSTOM_REGISTRY_VALUE);
      setCustomImage(nextCustom);
      setTags([]);
      emitChange({
        image: nextCustom.trim(),
        seatunnelVersion: currentVersion,
      });
      return;
    }

    const nextReg = registries.find((item) => String(item.id) === nextVal) || null;
    if (isCustomMode && customImage.trim()) {
      const parsed = parseImageRef(customImage);
      if (parsed && nextReg && parsed.host.toLowerCase() === nextReg.host.toLowerCase()) {
        setRegistryValue(nextVal);
        setRepo(parsed.repo);
        setTag(parsed.tag);
        emitRegistry(nextReg.host, parsed.repo, parsed.tag, currentVersion);
        return;
      }
    }

    const nextRepo = defaultRepoForRegistry(nextReg);
    setRegistryValue(nextVal);
    setRepo(nextRepo);
    setTag('');
    setTags([]);
    setTagsVerified(true);
    if (!versionTouchedRef.current) {
      updateVersionState('');
    }
    emitChange({
      image: '',
      seatunnelVersion: versionTouchedRef.current ? currentVersion : '',
    });
  };

  const handleRepoChange = (raw: string) => {
    // 粘贴完整镜像引用时自动识别并吸附对应仓库与 Tag，省去单独的粘贴输入框。
    // Auto-parse full image references pasted into the repo field so no separate paste bar is needed.
    if (looksLikeFullImageRef(raw)) {
      const trimmed = raw.trim();
      const parsed = parseImageRef(trimmed);
      if (parsed) {
        const matched = registries.find(
          (item) => item.host.toLowerCase() === parsed.host.toLowerCase(),
        );
        const extracted = extractVersionFromTag(parsed.tag);
        const nextVersion = versionTouchedRef.current ? currentVersion : (extracted || '');
        if (!versionTouchedRef.current) {
          updateVersionState(nextVersion);
        }
        if (matched) {
          setRegistryValue(String(matched.id));
          setRepo(parsed.repo);
          setTag(parsed.tag);
          emitRegistry(matched.host, parsed.repo, parsed.tag, nextVersion);
          return;
        }
        setRegistryValue(CUSTOM_REGISTRY_VALUE);
        setCustomImage(trimmed);
        emitChange({
          image: trimmed,
          seatunnelVersion: nextVersion,
        });
        return;
      }
    }

    setRepo(raw);
    setTag('');
    if (registry) {
      emitRegistry(registry.host, raw, '', currentVersion);
    }
  };

  const pickTag = (nextTag: string) => {
    tagTouchedRef.current = true;
    setTag(nextTag);
    const extracted = extractVersionFromTag(nextTag);
    const nextVersion = versionTouchedRef.current ? currentVersion : (extracted || '');
    if (!versionTouchedRef.current) {
      updateVersionState(nextVersion);
    }
    if (registry) {
      emitRegistry(registry.host, repo, nextTag, nextVersion);
    }
  };

  const filteredTags = useMemo(() => {
    const q = tag.trim().toLowerCase();
    const list = tags.slice(0, 200);
    if (!q) {
      return list;
    }
    const matched = list.filter((item) => item.toLowerCase().includes(q));
    return matched.length > 0 ? matched : list;
  }, [tag, tags]);

  const registryOptions = useMemo(
    () => [
      ...registries.map((item) => ({
        value: String(item.id),
        label: item.is_system ? `${item.host} · ${t('officialBadge')}` : item.host,
      })),
      {value: CUSTOM_REGISTRY_VALUE, label: t('modeCustom')},
    ],
    [registries, t],
  );

  const derived = isCustomMode
    ? customImage.trim()
    : registry
      ? composeImageRef(registry.host, repo, tag)
      : '';

  const activeParsed = isCustomMode ? parseImageRef(customImage) : null;
  const activeTag = isCustomMode ? (activeParsed?.tag ?? '') : tag.trim();
  const extractedVersion = extractVersionFromTag(activeTag);
  const versionWarning =
    Boolean(activeTag) && extractedVersion === '' && currentVersion.trim() === '';

  if (loading) {
    return <Skeleton lines={2} className='h-9' label={t('registryLabel')} />;
  }
  if (loadError) {
    return (
      <div className='flex items-center gap-2'>
        <p className='min-w-0 flex-1 truncate text-xs text-destructive'>{loadError}</p>
        <Button type='button' variant='secondary' size='sm' onClick={load}>
          {t('retry')}
        </Button>
      </div>
    );
  }

  return (
    <div className='space-y-2.5' data-testid='k8s-image-picker'>
      <div className='grid grid-cols-1 gap-2.5 sm:grid-cols-2 sm:items-end'>
        <Select
          label={t('registryLabel')}
          value={registryValue}
          placeholder={t('registryPlaceholder')}
          options={registryOptions}
          onValueChange={handleSelectRegistry}
          data-testid='k8s-image-picker-registry'
        />
        {isCustomMode ? (
          <Input
            id={id}
            label={t('customImageLabel')}
            value={customImage}
            placeholder={t('customImagePlaceholder')}
            onChange={(event) => {
              const nextRaw = event.target.value;
              setCustomImage(nextRaw);
              const parsed = parseImageRef(nextRaw);
              const extracted = parsed ? extractVersionFromTag(parsed.tag) : '';
              const nextVersion = versionTouchedRef.current ? currentVersion : (extracted || '');
              if (!versionTouchedRef.current) {
                updateVersionState(nextVersion);
              }
              emitChange({
                image: nextRaw.trim(),
                seatunnelVersion: nextVersion,
              });
            }}
            data-testid='k8s-image-picker-custom-input'
          />
        ) : (
          <Input
            id={id}
            label={t('repoLabel')}
            value={repo}
            placeholder={defaultRepoForRegistry(registry) || DOCKER_HUB_DEFAULT_REPO}
            onChange={(event) => handleRepoChange(event.target.value)}
            data-testid='k8s-image-picker-repo-input'
          />
        )}
      </div>

      <div className='grid grid-cols-1 gap-2.5 sm:grid-cols-2 sm:items-start'>
        {!isCustomMode ? (
          <div ref={tagBoxRef} className='relative space-y-1'>
            <div className='relative'>
              <Input
                label={t('tagLabel')}
                value={tag}
                placeholder={tagsLoading ? t('tagsLoading') : fallbackVersion || t('tagPlaceholder')}
                onFocus={() => {
                  if (tags.length > 0) {
                    setTagMenuOpen(true);
                  }
                }}
                onChange={(event) => {
                  pickTag(event.target.value);
                  if (tags.length > 0) {
                    setTagMenuOpen(true);
                  }
                }}
                onKeyDown={(event) => {
                  if (event.key === 'Escape') {
                    setTagMenuOpen(false);
                  } else if (event.key === 'ArrowDown' && tags.length > 0) {
                    setTagMenuOpen(true);
                  }
                }}
                className={tags.length > 0 ? 'pr-7 font-mono tabular-nums' : 'font-mono tabular-nums'}
                data-testid='k8s-image-picker-tag-input'
              />
              {tags.length > 0 ? (
                <button
                  type='button'
                  tabIndex={-1}
                  aria-label={t('tagPlaceholder')}
                  className='absolute right-2 bottom-2 inline-flex size-5 items-center justify-center rounded text-muted-foreground hover:text-foreground'
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => setTagMenuOpen((open) => !open)}
                  data-testid='k8s-image-picker-tag-dropdown-btn'
                >
                  <ChevronDown className='size-3.5' aria-hidden />
                </button>
              ) : null}
            </div>
            {tagMenuOpen && filteredTags.length > 0 ? (
              <div
                role='listbox'
                aria-label={t('tagLabel')}
                className='absolute z-50 mt-1 max-h-48 w-full overflow-y-auto rounded-[var(--radius-control)] border border-border bg-popover p-1 shadow-md'
                data-testid='k8s-image-picker-tag-menu'
              >
                {filteredTags.map((item) => {
                  const selected = item === tag;
                  return (
                    <button
                      key={item}
                      type='button'
                      role='option'
                      aria-selected={selected}
                      className={cn(
                        'flex w-full items-center justify-between rounded-sm px-2.5 py-1.5 text-left font-mono text-xs tabular-nums transition-colors',
                        selected
                          ? 'bg-accent text-accent-foreground'
                          : 'text-popover-foreground hover:bg-accent/60',
                      )}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => {
                        pickTag(item);
                        setTagMenuOpen(false);
                      }}
                    >
                      <span className='truncate'>{item}</span>
                      {selected ? <Check className='size-3.5 shrink-0' aria-hidden /> : null}
                    </button>
                  );
                })}
              </div>
            ) : null}
            {!tagsLoading && repo.trim() && !tagsVerified ? (
              <p className='text-[11px] text-amber-600 dark:text-amber-400'>{t('tagUnverified')}</p>
            ) : null}
          </div>
        ) : null}

        <div className='space-y-1'>
          <Input
            label={t('versionLabel')}
            value={currentVersion}
            placeholder={fallbackVersion || '3.1.0'}
            onChange={(event) => {
              versionTouchedRef.current = true;
              const nextVersion = updateVersionState(event.target.value);
              emitChange({
                image: derived,
                seatunnelVersion: nextVersion,
              });
            }}
            className='font-mono tabular-nums'
            data-testid={versionTestId}
          />
          {versionWarning ? (
            <p
              className='text-[11px] text-amber-600 dark:text-amber-400'
              data-testid='k8s-image-picker-version-warning'
            >
              {t('versionUndetermined')}
            </p>
          ) : null}
        </div>
      </div>
    </div>
  );
}
