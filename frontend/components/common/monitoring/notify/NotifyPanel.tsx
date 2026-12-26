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
import {AnimatedPlusIcon as Plus} from '@/components/icons/animated';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {NeutralChip, SoftChip, TruncatedText} from '@/components/common/layout';
import {useAuth} from '@/hooks/use-auth';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Button} from '@/components/arc/button/button';
import {useDrawerItem} from '@/components/arc/drawer/drawer';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {MultiSelect} from '@/components/arc/multi-select/multi-select';
import {NumberField} from '@/components/arc/number-field/number-field';
import {SearchField} from '@/components/arc/search-field/search-field';
import {Select} from '@/components/arc/select/select';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {Switch} from '@/components/arc/switch/switch';
import {TableCard} from '@/components/common/layout/TableCard';
import services from '@/lib/services';
import type {
  NotificationChannel,
  NotificationRecipientUser,
} from '@/lib/services/monitoring';
import {cn} from '@/lib/utils';
import {ChannelDrawerBody} from './ChannelDrawerBody';
import {DeliveriesPanel, type NotifyView} from './DeliveriesPanel';
import {DirtyCloseDialog, useBeforeUnload} from '@/components/common/layout';
import {DetailHost, useDetailNarrow} from '@/components/common/layout';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import styles from '../monitoring.module.css';
import layout from '@/components/common/layout/list-detail.module.css';

const CHANNEL_TYPES = ['webhook', 'email', 'dingtalk', 'wecom', 'feishu'];
const PAGE_SIZE = 10;
const ALL_VALUE = '__all__';

export function NotifyPanel() {
  const t = useTranslations('monitoring');
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const defaultsLockReason = isAdmin ? undefined : t('adminOnlyNotifyDefaults');
  const channelsLockReason = isAdmin ? undefined : t('adminOnlyNotifyChannels');
  const narrow = useDetailNarrow();
  const [defaults, setDefaults] = useState<{
    channel_ids: number[];
    receiver_user_ids: number[];
    cooldown_minutes: number;
    send_recovery: boolean;
  }>({
    channel_ids: [],
    receiver_user_ids: [],
    cooldown_minutes: 30,
    send_recovery: true,
  });
  const [configured, setConfigured] = useState(false);

  const [savedDefaults, setSavedDefaults] = useState(defaults);
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [users, setUsers] = useState<NotificationRecipientUser[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [editKey, setEditKey] = useState<number | '__new__' | null>(null);

  const [testing, setTesting] = useState<Set<number>>(new Set());
  const [testResult, setTestResult] = useState<
    Record<number, {ok: boolean; detail?: string}>
  >({});
  const [defaultsStatus, setDefaultsStatus] = useState<
    'saving' | 'saved' | 'error' | null
  >(null);
  const [defaultsError, setDefaultsError] = useState<string | null>(null);
  const [channelDirty, setChannelDirty] = useState(false);
  const [query, setQuery] = useState('');
  const [typeFilter, setTypeFilter] = useState('');
  const [view, setView] = useState<NotifyView>('channels');
  const [discardTarget, setDiscardTarget] = useState<
    number | '__new__' | 'close' | NotifyView | null
  >(null);
  const searchRef = useRef<HTMLInputElement>(null);

  const flyOriginRef = useRef<HTMLElement | null>(null);
  useBeforeUnload(channelDirty && editKey !== null);

  const editingChannel = channels.find((c) => c.id === editKey) ?? null;
  const drawerOpen = editKey !== null && editKey !== '__new__';
  const drawerChannel = useDrawerItem(editingChannel);

  const requestEdit = useCallback(
    (key: number | '__new__' | null) => {
      if (key === editKey) {
        return;
      }
      if (channelDirty && editKey !== null) {
        setDiscardTarget(key ?? 'close');
        return;
      }
      setEditKey(key);
      setDiscardTarget(null);
    },
    [channelDirty, editKey],
  );

  const discardAndCommit = useCallback(() => {
    const target = discardTarget;
    setDiscardTarget(null);
    setChannelDirty(false);
    if (target === 'channels' || target === 'deliveries') {
      setEditKey(null);
      setView(target);
      return;
    }
    setEditKey(target && target !== 'close' ? target : null);
  }, [discardTarget]);

  const requestView = useCallback(
    (v: NotifyView) => {
      if (v === view) {
        return;
      }
      if (channelDirty && editKey !== null) {
        setDiscardTarget(v);
        return;
      }
      setEditKey(null);
      setView(v);
    },
    [view, channelDirty, editKey],
  );

  useEffect(() => {
    if (!channelDirty) {
      setDiscardTarget(null);
    }
  }, [channelDirty]);

  const load = useCallback(async () => {
    const [def, ch, us] = await Promise.all([
      services.monitoring.getAlertNotificationDefaults().catch(() => null),
      services.monitoring
        .listNotificationChannels()
        .catch(() => ({channels: []})),
      services.monitoring.listNotifiableUsers().catch(() => ({users: []})),
    ]);
    if (def?.configured) {
      const next = {
        channel_ids: def.channel_ids ?? [],
        receiver_user_ids: def.receiver_user_ids ?? [],
        cooldown_minutes: def.cooldown_minutes ?? 30,
        send_recovery: def.send_recovery ?? true,
      };
      setDefaults(next);
      setSavedDefaults(next);
      setConfigured(true);
    }
    setChannels(ch.channels ?? []);
    setUsers(us.users ?? []);
    setLoading(false);
  }, []);

  useEffect(() => {
    void load().catch((err) => {
      setError(err instanceof Error ? err.message : String(err));
      setLoading(false);
    });
  }, [load]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (
        e.key === '/' &&
        !el?.closest('input, textarea, select, [contenteditable="true"]')
      ) {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const saveDefaults = useCallback(async () => {
    setDefaultsStatus('saving');
    setDefaultsError(null);
    try {
      const saved =
        await services.monitoring.updateAlertNotificationDefaults(defaults);
      setConfigured(saved.configured);
      const next = {
        channel_ids: saved.channel_ids ?? [],
        receiver_user_ids: saved.receiver_user_ids ?? [],
        cooldown_minutes: saved.cooldown_minutes,
        send_recovery: saved.send_recovery,
      };
      setDefaults(next);
      setSavedDefaults(next);
      setDefaultsStatus('saved');
      setTimeout(
        () => setDefaultsStatus((s) => (s === 'saved' ? null : s)),
        2000,
      );
    } catch (err) {
      setDefaultsStatus('error');
      setDefaultsError(err instanceof Error ? err.message : String(err));
    }
  }, [defaults]);

  const toggleChannel = useCallback(
    async (channel: NotificationChannel, enabled: boolean) => {
      setChannels((cs) =>
        cs.map((c) => (c.id === channel.id ? {...c, enabled} : c)),
      );
      try {
        const updated = await services.monitoring.updateNotificationChannel(
          channel.id,
          {
            name: channel.name,
            type: channel.type,
            enabled,
            endpoint: channel.endpoint,
            secret: channel.secret,
            config: channel.config,
            description: channel.description,
          },
        );
        setChannels((cs) =>
          cs.map((c) => (c.id === channel.id ? {...c, ...updated} : c)),
        );
      } catch (err) {
        setChannels((cs) =>
          cs.map((c) => (c.id === channel.id ? {...c, enabled: !enabled} : c)),
        );
        setError(err instanceof Error ? err.message : String(err));
      }
    },
    [],
  );

  const testChannel = useCallback(async (channel: NotificationChannel) => {
    setTesting((s) => new Set(s).add(channel.id));
    setTestResult((prev) => {
      const next = {...prev};
      delete next[channel.id];
      return next;
    });
    try {
      const result = await services.monitoring.testNotificationChannel(
        channel.id,
        {},
      );
      const ok = result.status === 'sent' || result.status === 'success';
      setTestResult((prev) => ({
        ...prev,
        [channel.id]: {
          ok,
          detail: ok ? undefined : result.last_error || result.status,
        },
      }));
    } catch (err) {
      setTestResult((prev) => ({
        ...prev,
        [channel.id]: {
          ok: false,
          detail: err instanceof Error ? err.message : String(err),
        },
      }));
    } finally {
      setTesting((s) => {
        const next = new Set(s);
        next.delete(channel.id);
        return next;
      });
    }
  }, []);

  const deleteChannel = useCallback(async (id: number) => {
    try {
      await services.monitoring.deleteNotificationChannel(id);
      setChannels((cs) => cs.filter((c) => c.id !== id));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      throw err;
    }
  }, []);

  const channelOptions = useMemo(
    () => channels.map((c) => ({value: String(c.id), label: c.name})),
    [channels],
  );
  const userOptions = useMemo(
    () =>
      users.map((u) => ({
        value: String(u.id),
        label: u.nickname || u.username,
      })),
    [users],
  );
  const typeOptions = useMemo(
    () => [
      {value: ALL_VALUE, label: t('scopeAll')},
      ...CHANNEL_TYPES.map((type) => ({
        value: type,
        label: t(`channelType.${type}`),
      })),
    ],
    [t],
  );

  const defaultsDirty =
    JSON.stringify(defaults) !== JSON.stringify(savedDefaults);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return channels.filter((c) => {
      if (typeFilter && c.type !== typeFilter) {
        return false;
      }
      if (!q) {
        return true;
      }
      return (
        c.name.toLowerCase().includes(q) ||
        (c.endpoint ?? '').toLowerCase().includes(q)
      );
    });
  }, [channels, typeFilter, query]);
  const [page, setPage] = useState(1);

  useEffect(() => {
    setPage(1);
  }, [query, typeFilter]);
  const totalPages = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const pageItems = filtered.slice(
    (safePage - 1) * PAGE_SIZE,
    safePage * PAGE_SIZE,
  );

  const activeIndex = editingChannel
    ? pageItems.findIndex((c) => c.id === editingChannel.id)
    : -1;
  const detailNav =
    editingChannel && activeIndex >= 0
      ? {
          index: activeIndex,
          total: pageItems.length,
          onPrev: () =>
            activeIndex > 0 && requestEdit(pageItems[activeIndex - 1].id),
          onNext: () =>
            activeIndex < pageItems.length - 1 &&
            requestEdit(pageItems[activeIndex + 1].id),
        }
      : undefined;

  const onRowKeyDown = (e: React.KeyboardEvent<HTMLElement>, id: number) => {
    if (e.target !== e.currentTarget) {
      return;
    }
    const rows = Array.from(
      e.currentTarget.parentElement?.querySelectorAll<HTMLElement>(
        '[data-mrow]',
      ) ?? [],
    );
    const i = rows.indexOf(e.currentTarget);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      rows[i + (e.key === 'ArrowDown' ? 1 : -1)]?.focus();
    } else if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      if (editKey !== id) {
        flyOriginRef.current = e.currentTarget;
      }
      requestEdit(id);
    }
  };

  const retryLoad = useCallback(() => {
    setError(null);
    setLoading(true);
    void load().catch((err) => {
      setError(err instanceof Error ? err.message : String(err));
      setLoading(false);
    });
  }, [load]);

  return (
    <div className={cn(layout.page, layout.pageViewport)}>

      <section className={cn(styles.group, 'shrink-0')}>
        <div className={styles.groupHead}>
          <span className={styles.groupTitle}>
            {t('defaultNotify')}
            {!configured && !loading ? (
              <SoftChip tone='amber'>{t('unset')}</SoftChip>
            ) : null}
          </span>
          <span className='flex items-center gap-2'>
            {defaultsStatus === 'saved' ? (
              <span className={cn(layout.xsText, layout.muted)}>
                {t('saved')}
              </span>
            ) : null}
            {defaultsStatus === 'error' ? (
              <TruncatedText
                text={defaultsError}
                fallback=''
                className={cn(layout.xsText, layout.dangerText, 'max-w-56')}
              />
            ) : null}
            <DisabledReasonTooltip reason={defaultsLockReason}>
              <span
                className={cn(
                  'inline-flex',
                  defaultsLockReason && 'cursor-default',
                )}
                tabIndex={defaultsLockReason ? 0 : undefined}
              >
                <Button
                  type='button'
                  size='sm'
                  loading={!defaultsLockReason && defaultsStatus === 'saving'}
                  disabled={
                    Boolean(defaultsLockReason) || loading || !defaultsDirty
                  }
                  className={defaultsLockReason ? 'pointer-events-none' : undefined}
                  data-testid='notify-defaults-save'
                  onClick={
                    defaultsLockReason ? undefined : () => void saveDefaults()
                  }
                >
                  {t('save')}
                </Button>
              </span>
            </DisabledReasonTooltip>
          </span>
        </div>
        {loading ? (
          <>
            {[0, 1, 2].map((i) => (
              <div key={i} className={styles.groupRow}>
                <Skeleton className='h-5 w-1/2' lines={1} />
              </div>
            ))}
          </>
        ) : (
          <div className={cn(styles.groupRowGrid, 'tabular-nums')}>
            <div className={layout.field}>
              <MultiSelect
                label={t('channels')}
                disabled={!isAdmin}
                options={channelOptions}
                value={defaults.channel_ids.map(String)}
                onValueChange={(v) =>
                  setDefaults((d) => ({...d, channel_ids: v.map(Number)}))
                }
                placeholder={t('notifyChannelsPlaceholder')}
                emptyMessage={t('selectEmpty')}
                searchPlaceholder={t('selectSearchPlaceholder')}
                noMatchMessage={t('comboboxEmpty')}
              />
            </div>
            <div className={layout.field}>
              <MultiSelect
                label={t('recipients')}
                disabled={!isAdmin}
                options={userOptions}
                value={defaults.receiver_user_ids.map(String)}
                onValueChange={(v) =>
                  setDefaults((d) => ({
                    ...d,
                    receiver_user_ids: v.map(Number),
                  }))
                }
                placeholder={t('notifyReceiversPlaceholder')}
                emptyMessage={t('selectEmpty')}
                searchPlaceholder={t('selectSearchPlaceholder')}
                noMatchMessage={t('comboboxEmpty')}
              />
            </div>
            <div className={layout.field}>
              <NumberField
                label={t('cooldown')}
                disabled={!isAdmin}
                value={defaults.cooldown_minutes}
                onValueChange={(v) =>
                  setDefaults((d) => ({...d, cooldown_minutes: v}))
                }
                min={0}
                suffix={t('cooldownUnit')}
              />
            </div>
            <div className={layout.field}>
              <span className={layout.fieldLabel}>{t('recoveryNotify')}</span>
              <Switch
                checked={defaults.send_recovery}
                disabled={!isAdmin}
                onCheckedChange={(v) =>
                  setDefaults((d) => ({...d, send_recovery: v}))
                }
                aria-label={t('recoveryNotify')}
              />
            </div>
          </div>
        )}
      </section>

      <section className={layout.sectionStack} style={{flex: 1, minHeight: 0}}>
        {view === 'deliveries' ? (
          <DeliveriesPanel
            view={view}
            onViewChange={requestView}
            channels={channels}
          />
        ) : (
          <>
            <div className={layout.toolbar}>
              <SegmentedControl
                label={t('notifyViewLabel')}
                layoutGroup='notify-view'
                value={view}
                onValueChange={(v) => requestView(v as NotifyView)}
                options={[
                  {value: 'channels', label: t('channels')},
                  {value: 'deliveries', label: t('deliveries')},
                ]}
              />
              <div className={layout.toolbarSearch}>
                <SearchField
                  ref={searchRef}
                  label={t('channelsSearchLabel')}
                  value={query}
                  onValueChange={setQuery}
                  placeholder={t('channelSearchPlaceholder')}
                  clearLabel={t('searchClear')}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape' && query) {
                      setQuery('');
                    }
                  }}
                />
              </div>
              <div className={cn(layout.filterCtrl, styles.filterW)}>
                <Select
                  label={t('channelTypeLabel')}
                  value={typeFilter || ALL_VALUE}
                  onValueChange={(v) => setTypeFilter(v === ALL_VALUE ? '' : v)}
                  displayValue={!typeFilter ? t('channelTypeLabel') : undefined}
                  options={typeOptions}
                />
              </div>
              <div className={layout.toolbarRight}>
                <DisabledReasonTooltip reason={channelsLockReason}>
                  <span
                    className={cn(
                      'inline-flex',
                      channelsLockReason && 'cursor-default',
                    )}
                    tabIndex={channelsLockReason ? 0 : undefined}
                  >
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      disabled={Boolean(channelsLockReason)}
                      className={
                        channelsLockReason ? 'pointer-events-none' : undefined
                      }
                      data-testid='notify-new-channel'
                      onClick={
                        channelsLockReason
                          ? undefined
                          : () => requestEdit('__new__')
                      }
                    >
                      <Plus className='size-3.5' aria-hidden />
                      {t('newChannel')}
                    </Button>
                  </span>
                </DisabledReasonTooltip>
              </div>
            </div>

            <div className={layout.split}>
          <div className={layout.listCol} data-mcols='channels'>

            <TableCard
              loading={loading}
              hasData={filtered.length > 0}
              skeletonColumns={5}
              skeletonRows={5}
              error={error}
              onRetry={retryLoad}
              pagination={{
                currentPage: safePage,
                totalPages,
                pageSize: PAGE_SIZE,
                totalItems: filtered.length,
                onPageChange: setPage,
              }}
              empty={
                <EmptyState
                  title={
                    channels.length === 0
                      ? t('channelsEmpty')
                      : t('channelsFilteredEmpty')
                  }
                  description={
                    channels.length === 0
                      ? t('channelsEmptyDesc')
                      : t('emptyFilteredDesc')
                  }
                  action={
                    channels.length === 0 ? (
                      <DisabledReasonTooltip reason={channelsLockReason}>
                        <span
                          className={cn(
                            'inline-flex',
                            channelsLockReason && 'cursor-default',
                          )}
                          tabIndex={channelsLockReason ? 0 : undefined}
                        >
                          <Button
                            type='button'
                            size='sm'
                            disabled={Boolean(channelsLockReason)}
                            className={
                              channelsLockReason
                                ? 'pointer-events-none'
                                : undefined
                            }
                            onClick={
                              channelsLockReason
                                ? undefined
                                : () => requestEdit('__new__')
                            }
                          >
                            {t('newChannel')}
                          </Button>
                        </span>
                      </DisabledReasonTooltip>
                    ) : typeFilter || query ? (
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        onClick={() => {
                          setTypeFilter('');
                          setQuery('');
                        }}
                      >
                        {t('clearFilters')}
                      </Button>
                    ) : undefined
                  }
                />
              }
            >
              <div className={layout.rowHead} aria-hidden>
                <span>{t('channelName')}</span>
                <span>{t('channelTypeLabel')}</span>
                <span>{t('channelTarget')}</span>
                <span>{t('testChannel')}</span>
                <span className={layout.right}>{t('fieldEnabled')}</span>
              </div>
              <div className={layout.tableScroll}>
                {pageItems.map((c) => (
                  <div
                    key={c.id}
                    data-mrow={c.id}
                    data-testid={`channel-row-${c.id}`}
                    role='button'
                    tabIndex={0}
                    onClick={(e) => {
                      if (
                        (e.target as HTMLElement).closest(
                          'button, input, [role="switch"], [role="checkbox"]',
                        )
                      ) {
                        return;
                      }
                      if (editKey !== c.id) {
                        flyOriginRef.current = e.currentTarget;
                      }
                      requestEdit(c.id);
                    }}
                    onKeyDown={(e) => onRowKeyDown(e, c.id)}
                    className={cn(
                      layout.row,
                      editKey === c.id && layout.rowActive,
                      !c.enabled && layout.rowMuted,
                    )}
                  >
                    <div className={layout.rowName}>
                      <TruncatedText
                        text={c.name}
                        className={layout.name}
                        detailName
                      />
                    </div>
                    <NeutralChip>
                      {t(`channelType.${c.type}`)}
                    </NeutralChip>
                    <TruncatedText
                      text={c.endpoint || c.config?.email?.host}
                      fallback='—'
                      className={cn(layout.sub, styles.mono)}
                    />
                    <span
                      className={layout.rowActions}
                      style={{justifyContent: 'flex-start'}}
                    >
                      <Button
                        type='button'
                        variant='secondary'
                        size='sm'
                        loading={testing.has(c.id)}
                        onClick={() => void testChannel(c)}
                      >
                        {t('testChannel')}
                      </Button>
                      {testResult[c.id] ? (
                        <TruncatedText
                          text={
                            testResult[c.id].ok ? t('testOk') : t('testFailed')
                          }
                          tooltip={testResult[c.id].detail ?? t('testOk')}
                          alwaysTooltip={Boolean(testResult[c.id].detail)}
                          className={cn(
                            layout.xsText,
                            'max-w-28',
                            testResult[c.id].ok
                              ? layout.muted
                              : layout.dangerText,
                          )}
                        />
                      ) : null}
                    </span>
                    <div className={layout.rowActions}>
                      <DisabledReasonTooltip reason={channelsLockReason}>
                        <span
                          className={cn(
                            'inline-flex',
                            channelsLockReason && 'cursor-default',
                          )}
                          tabIndex={channelsLockReason ? 0 : undefined}
                          onClick={
                            channelsLockReason
                              ? (e) => e.stopPropagation()
                              : undefined
                          }
                        >
                          <Switch
                            checked={c.enabled}
                            disabled={Boolean(channelsLockReason)}
                            className={
                              channelsLockReason
                                ? 'pointer-events-none'
                                : undefined
                            }
                            onCheckedChange={
                              channelsLockReason
                                ? undefined
                                : (v) => void toggleChannel(c, v)
                            }
                            aria-label={t('fieldEnabled')}
                          />
                        </span>
                      </DisabledReasonTooltip>
                    </div>
                  </div>
                ))}
              </div>
            </TableCard>
          </div>

          {editKey === '__new__' ? (
            <Dialog open onOpenChange={(o) => !o && requestEdit(null)}>
              <DialogContent
                className='w-[min(calc(100vw-2rem),560px)]!'
                title={t('newChannel')}
                description={t('newChannelDesc')}
                bodyClassName='flex! min-h-0! flex-col! overflow-hidden! p-0! h-[min(80dvh,720px)]!'
              >
                <ChannelDrawerBody
                  key='__new__'
                  channel={null}
                  isAdmin={isAdmin}
                  onSaved={async () => {
                    setEditKey(null);
                    setChannelDirty(false);
                    await load().catch(() => undefined);
                  }}
                  onCancel={() => requestEdit(null)}
                  onDirtyChange={setChannelDirty}
                />
              </DialogContent>
            </Dialog>
          ) : (
            <DetailHost
              open={drawerOpen}
              hasContent={drawerChannel != null}
              onOpenChange={(o) => !o && requestEdit(null)}
              narrow={narrow}
              title={t('editChannel')}
              meta={editingChannel?.name}
              nav={detailNav}
              drawerWidth='w-[min(92vw,480px)]'
              flyOrigin={flyOriginRef}
              nameSlot='meta'
            >
              {drawerChannel ? (
                <ChannelDrawerBody
                  key={String(editKey)}
                  channel={editingChannel}
                  isAdmin={isAdmin}
                  onDelete={
                    editingChannel
                      ? async () => {
                          await deleteChannel(editingChannel.id);
                          setEditKey(null);
                          setChannelDirty(false);
                        }
                      : undefined
                  }
                  onSaved={async () => {
                    setEditKey(null);
                    setChannelDirty(false);
                    await load().catch(() => undefined);
                  }}
                  onCancel={() => requestEdit(null)}
                  onDirtyChange={setChannelDirty}
                />
              ) : null}
            </DetailHost>
          )}
          <DirtyCloseDialog
            open={discardTarget !== null}
            onDiscard={discardAndCommit}
            onKeepEditing={() => setDiscardTarget(null)}
          />
            </div>
          </>
        )}
      </section>
    </div>
  );
}
