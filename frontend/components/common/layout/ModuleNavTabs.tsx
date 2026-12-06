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

import React, {useEffect, useMemo, useState} from 'react';
import Link from 'next/link';
import {
  DndContext,
  closestCenter,
  PointerSensor,
  useSensor,
  useSensors,
  type DragEndEvent,
} from '@dnd-kit/core';
import {
  SortableContext,
  arrayMove,
  horizontalListSortingStrategy,
  useSortable,
} from '@dnd-kit/sortable';
import {CSS} from '@dnd-kit/utilities';
import {GripVertical} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {cn} from '@/lib/utils';
import {MODULE_ICONS, type ModuleIconKey} from '@/components/icons/semantic';

export interface ModuleNavTabItem {
  key: string;
  label: React.ReactNode;
  href: string;
  icon?: React.ReactNode;
  iconKey?: ModuleIconKey;
  badge?: React.ReactNode;
}

export interface ModuleNavTabsProps {
  items: ModuleNavTabItem[];
  activeKey: string;
  reorderGroupId?: string;
  reorderable?: boolean;
  className?: string;
}

const ORDER_STORAGE_PREFIX = 'stx.module-nav.order:';

function loadOrder(groupId: string, keys: string[]): string[] {
  if (typeof window === 'undefined') {
    return keys;
  }
  try {
    const raw = window.localStorage.getItem(`${ORDER_STORAGE_PREFIX}${groupId}`);
    if (!raw) {
      return keys;
    }
    const saved = JSON.parse(raw) as unknown;
    if (!Array.isArray(saved)) {
      return keys;
    }
    const known = new Set(keys);
    const ordered = saved.filter(
      (key): key is string => typeof key === 'string' && known.has(key),
    );
    for (const key of keys) {
      if (!ordered.includes(key)) {
        ordered.push(key);
      }
    }
    return ordered;
  } catch {
    return keys;
  }
}

function saveOrder(groupId: string, keys: string[]): void {
  if (typeof window === 'undefined') {
    return;
  }
  try {
    window.localStorage.setItem(
      `${ORDER_STORAGE_PREFIX}${groupId}`,
      JSON.stringify(keys),
    );
  } catch {
    return;
  }
}

function sortItemsByKeys(
  items: ModuleNavTabItem[],
  keys: string[],
): ModuleNavTabItem[] {
  const map = new Map(items.map((item) => [item.key, item]));
  const ordered: ModuleNavTabItem[] = [];
  for (const key of keys) {
    const item = map.get(key);
    if (item) {
      ordered.push(item);
      map.delete(key);
    }
  }
  for (const item of map.values()) {
    ordered.push(item);
  }
  return ordered;
}

function ModuleNavTabLink({
  item,
  isActive,
  withGripPadding = false,
}: {
  item: ModuleNavTabItem;
  isActive: boolean;
  withGripPadding?: boolean;
}) {
  const ResolvedIcon = item.iconKey
    ? MODULE_ICONS[item.iconKey].animatedIcon
    : null;

  return (
    <Link
      href={item.href}
      prefetch
      className={cn(
        'relative inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs transition-all duration-150 select-none whitespace-nowrap',
        withGripPadding && 'pl-4',
        isActive
          ? 'border border-transparent bg-[oklch(93.8%_0_0)] font-semibold text-foreground shadow-none dark:border-border/50 dark:bg-background dark:shadow-2xs'
          : 'font-medium text-muted-foreground hover:bg-muted/70 hover:text-foreground dark:hover:bg-background/40',
      )}
    >
      {item.icon || item.iconKey ? (
        <span
          className={cn(
            'shrink-0 transition-colors [&_svg]:size-3.5',
            isActive
              ? 'text-primary'
              : 'text-muted-foreground group-hover/tab:text-foreground',
          )}
        >
          {item.icon ?? (ResolvedIcon ? <ResolvedIcon /> : null)}
        </span>
      ) : null}
      <span>{item.label}</span>
      {item.badge ? <span className='ml-0.5 shrink-0'>{item.badge}</span> : null}
    </Link>
  );
}

function SortableModuleNavTab({
  item,
  isActive,
}: {
  item: ModuleNavTabItem;
  isActive: boolean;
}) {
  const t = useTranslations('common');
  const {
    attributes,
    listeners,
    setNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({id: item.key});

  return (
    <div
      ref={setNodeRef}
      style={{
        transform: CSS.Translate.toString(transform),
        transition,
      }}
      className={cn(
        'group/tab relative inline-flex items-center rounded-md transition-shadow',
        isDragging && 'z-20 opacity-90 shadow-md',
      )}
    >
      <button
        type='button'
        className={cn(
          'absolute left-0.5 top-1/2 z-10 inline-flex size-4 -translate-y-1/2 items-center justify-center rounded',
          'cursor-grab touch-none text-muted-foreground/50 opacity-0 transition-opacity',
          'hover:bg-muted hover:text-muted-foreground active:cursor-grabbing',
          'group-hover/tab:opacity-100 focus-visible:opacity-100',
          isActive && 'opacity-70',
          isDragging && 'opacity-100',
        )}
        aria-label={t('dragToReorder')}
        title={t('dragToReorder')}
        {...attributes}
        {...listeners}
        onClick={(event) => {
          event.preventDefault();
          event.stopPropagation();
        }}
      >
        <GripVertical className='size-3.5' />
      </button>

      <ModuleNavTabLink item={item} isActive={isActive} withGripPadding />
    </div>
  );
}

export function ModuleNavTabs({
  items,
  activeKey,
  reorderGroupId,
  reorderable: reorderableProp = true,
  className,
}: ModuleNavTabsProps) {
  const itemKeys = useMemo(() => items.map((item) => item.key), [items]);
  const itemKeysSignature = itemKeys.join('|');
  const effectiveGroupId = useMemo(
    () => reorderGroupId ?? [...itemKeys].sort().join('-'),
    [reorderGroupId, itemKeys],
  );
  const reorderable = reorderableProp && items.length > 1;
  const [orderKeys, setOrderKeys] = useState<string[]>(itemKeys);

  useEffect(() => {
    if (!reorderable) {
      setOrderKeys(itemKeys);
      return;
    }
    setOrderKeys(loadOrder(effectiveGroupId, itemKeys));
  }, [reorderable, effectiveGroupId, itemKeysSignature, itemKeys]);

  const orderedItems = useMemo(
    () => sortItemsByKeys(items, orderKeys),
    [items, orderKeys],
  );

  const sensors = useSensors(
    useSensor(PointerSensor, {
      activationConstraint: {distance: 6},
    }),
  );

  const handleDragEnd = (event: DragEndEvent) => {
    const {active, over} = event;
    if (!over || active.id === over.id || !reorderable) {
      return;
    }
    setOrderKeys((prev) => {
      const oldIndex = prev.indexOf(String(active.id));
      const newIndex = prev.indexOf(String(over.id));
      if (oldIndex < 0 || newIndex < 0) {
        return prev;
      }
      const next = arrayMove(prev, oldIndex, newIndex);
      saveOrder(effectiveGroupId, next);
      return next;
    });
  };

  return (
    <nav
      aria-label='Module navigation'
      className={cn(
        'inline-flex items-center gap-1 rounded-lg border border-transparent bg-transparent p-0.5 text-xs dark:border-border/40 dark:bg-muted/40 dark:backdrop-blur-xs',
        className,
      )}
    >
      {reorderable ? (
        <DndContext
          id={`module-nav-${effectiveGroupId}`}
          sensors={sensors}
          collisionDetection={closestCenter}
          onDragEnd={handleDragEnd}
        >
          <SortableContext
            items={orderedItems.map((item) => item.key)}
            strategy={horizontalListSortingStrategy}
          >
            {orderedItems.map((item) => (
              <SortableModuleNavTab
                key={item.key}
                item={item}
                isActive={item.key === activeKey}
              />
            ))}
          </SortableContext>
        </DndContext>
      ) : (
        orderedItems.map((item) => (
          <ModuleNavTabLink
            key={item.key}
            item={item}
            isActive={item.key === activeKey}
          />
        ))
      )}
    </nav>
  );
}
