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

import React from 'react';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/ui/button';
import {Badge} from '@/components/ui/badge';
import {Label} from '@/components/ui/label';
import {HelpHint} from '@/components/common/HelpHint';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import {CustomVariableItem} from './CustomVariableDialog';
import {Code2, ShieldCheck} from 'lucide-react';
import {
  AnimatedCopyIcon as Copy,
  AnimatedKeyRoundIcon as KeyRound,
  AnimatedLockIcon as Lock,
  AnimatedPencilIcon as Pencil,
  AnimatedPlusIcon as Plus,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';

export interface CustomVariablesSectionProps {
  localConflicts?: string[];
  variables: CustomVariableItem[];
  onOpenCreate: () => void;
  onOpenEdit: (item: CustomVariableItem) => void;
  onDelete: (id: string) => void;
  onCopyReference: (key: string) => void;
  onCopyValue: (value: string) => void;

  embedded?: boolean;
}

export function CustomVariablesSection({
  localConflicts,
  variables,
  onOpenCreate,
  onOpenEdit,
  onDelete,
  onCopyReference,
  onCopyValue,
  embedded = false,
}: CustomVariablesSectionProps) {
  const t = useTranslations('workbenchStudio');

  return (
    <div
      className={
        embedded
          ? 'space-y-2.5'
          : 'space-y-2.5 rounded-lg border border-border/60 bg-muted/10 p-3'
      }
    >
      {embedded ? null : (
        <div className='flex items-center justify-between gap-2'>
          <div className='flex items-center gap-1.5'>
            <Label className='text-xs font-medium text-foreground'>
              {t('customVariables')}
            </Label>
            <Badge
              variant='secondary'
              className='h-4 px-1.5 text-[10px] font-normal text-muted-foreground'
            >
              {variables.length}
            </Badge>
            <HelpHint
              side='top'
              label={t('customVariables')}
              content={t('customVariablesDesc')}
              data-testid='custom-variables-hint'
            />
          </div>

          <Button
            type='button'
            size='sm'
            variant='outline'
            className='h-7 gap-1 px-2 text-xs'
            onClick={onOpenCreate}
          >
            <Plus className='size-3.5' />
            {t('add')}
          </Button>
        </div>
      )}

      <div className={variables.length > 0 ? 'divide-y divide-border/50 border-t border-border/50' : 'space-y-2'}>
        {variables.length === 0 ? (
          embedded ? (
            <p className='text-[11px] leading-5 text-muted-foreground'>
              {t('noCustomVariables')}
            </p>
          ) : (
            <div className='flex flex-col items-center justify-center rounded-lg border border-dashed border-border/60 bg-background/50 px-2 py-6 text-center'>
              <KeyRound className='mb-1.5 size-7 text-muted-foreground/40' />
              <p className='text-xs font-medium text-muted-foreground'>
                {t('noCustomVariables')}
              </p>
              <Button
                type='button'
                variant='outline'
                size='sm'
                className='mt-2.5 h-7 gap-1 text-xs'
                onClick={onOpenCreate}
              >
                <Plus className='size-3.5' />
                {t('addCustomVariable')}
              </Button>
            </div>
          )
        ) : (
          variables.map((item) => {
            const isSecret = item.type === 'secret';

            return (
              <div
                key={item.id}
                className='group relative space-y-1.5 py-2.5 transition-colors duration-150 hover:bg-muted/25'
              >
                {localConflicts?.includes(item.key.trim()) && (
                  <p className='text-xs text-amber-600 dark:text-amber-400 [overflow-wrap:anywhere]'>
                    {t('bundle_local_conflicts', {name: item.key})}
                  </p>
                )}
                <div className='flex min-w-0 items-center justify-between gap-1.5'>
                  <div className='flex min-w-0 flex-1 items-center gap-1.5'>
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <button
                          type='button'
                          onClick={() => onCopyReference(item.key)}
                          className='inline-flex min-w-0 max-w-full cursor-pointer items-center gap-1 rounded px-1 py-0.5 text-left font-mono text-xs font-medium text-foreground transition-colors hover:bg-primary/10 hover:text-primary'
                        >
                          <Code2 className='size-3.5 shrink-0 text-primary' />
                          <span className='min-w-0 truncate'>
                            {`{{${item.key}}}`}
                          </span>
                        </button>
                      </TooltipTrigger>
                      <TooltipContent side='top' className='text-xs'>
                        {t('copyReference')}: {`{{${item.key}}}`}
                      </TooltipContent>
                    </Tooltip>

                    {isSecret ? (
                      <Badge
                        variant='outline'
                        className='h-4 shrink-0 gap-0.5 border-amber-500/40 bg-amber-500/10 px-1.5 py-0 text-[10px] font-normal text-amber-600 dark:text-amber-400'
                      >
                        <Lock className='size-3' />
                        {t('secretMaskedBadge')}
                      </Badge>
                    ) : (
                      <Badge
                        variant='secondary'
                        className='h-4 shrink-0 px-1.5 py-0 text-[10px] font-normal text-muted-foreground'
                      >
                        {t('stringTypeBadge')}
                      </Badge>
                    )}
                  </div>

                  <div className='flex shrink-0 items-center gap-0.5 opacity-80 transition-opacity group-hover:opacity-100'>
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <Button
                          type='button'
                          aria-label={t('edit')}
                          size='icon'
                          variant='ghost'
                          className='size-6 text-muted-foreground hover:text-primary'
                          onClick={() => onOpenEdit(item)}
                        >
                          <Pencil className='size-3.5' />
                        </Button>
                      </TooltipTrigger>
                      <TooltipContent side='top' className='text-xs'>
                        {t('edit')}
                      </TooltipContent>
                    </Tooltip>

                    <Tooltip>
                      <TooltipTrigger asChild>
                        <Button
                          type='button'
                          aria-label={t('delete')}
                          size='icon'
                          variant='ghost'
                          className='size-6 text-muted-foreground hover:text-destructive'
                          onClick={() => onDelete(item.id)}
                        >
                          <Trash2 className='size-3.5' />
                        </Button>
                      </TooltipTrigger>
                      <TooltipContent side='top' className='text-xs'>
                        {t('delete')}
                      </TooltipContent>
                    </Tooltip>
                  </div>
                </div>

                {isSecret ? (
                  <div className='flex items-center gap-1.5 rounded bg-amber-500/5 px-2 py-1 font-mono text-xs text-muted-foreground select-none'>
                    <ShieldCheck className='size-3.5 shrink-0 text-amber-500' />
                    <span className='text-[11px] font-bold tracking-widest text-foreground/80'>
                      ••••••••
                    </span>
                    <span className='ml-auto text-[10px] text-muted-foreground/80'>
                      {t('secretMaskedLabel')}
                    </span>
                  </div>
                ) : (
                  <div className='flex min-w-0 items-center justify-between gap-1 rounded bg-muted/30 px-2 py-1 font-mono text-xs'>
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <span className='min-w-0 flex-1 truncate text-foreground/90'>
                          {item.value || '-'}
                        </span>
                      </TooltipTrigger>
                      <TooltipContent className='max-w-[320px] break-all font-mono text-xs'>
                        {item.value || '-'}
                      </TooltipContent>
                    </Tooltip>
                    {item.value ? (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <Button
                            type='button'
                            aria-label={t('copyValue')}
                            size='icon'
                            variant='ghost'
                            className='size-5 shrink-0 text-muted-foreground hover:text-foreground'
                            onClick={() => onCopyValue(item.value)}
                          >
                            <Copy className='size-3.5' />
                          </Button>
                        </TooltipTrigger>
                        <TooltipContent side='top' className='text-xs'>
                          {t('copyValue')}
                        </TooltipContent>
                      </Tooltip>
                    ) : null}
                  </div>
                )}

                {item.description ? (
                  <p className='truncate px-0.5 text-[11px] text-muted-foreground/80'>
                    {item.description}
                  </p>
                ) : null}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
