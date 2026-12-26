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

import React, {useEffect, useMemo, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {AlertTriangle, EyeOff, ShieldCheck} from 'lucide-react';
import {
  EnvironmentBadge,
  environmentLabelKey,
  normalizeEnvironment,
  variableEnvironments,
} from '@/components/common/cluster/ClusterEnvironment';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import {
  AnimatedEyeIcon as Eye,
  AnimatedFileTextIcon as FileText,
  AnimatedLockIcon as Lock,
} from '@/components/icons/animated';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Label} from '@/components/ui/label';
import {Textarea} from '@/components/ui/textarea';
import {useAuth} from '@/hooks/use-auth';
import services from '@/lib/services';
import {
  ReplaceSharedVariableRequest,
  SyncGlobalVariable,
} from '@/lib/services/sync/types';
import {toast} from '@/lib/toast';
import {isReservedBuiltinVariableKey} from './builtin-time-variables';
import {VariableDialogForm} from './VariableDialogForm';

type VariableEnv = (typeof variableEnvironments)[number];
type ValueInputMode = 'same' | 'per-env';

const NON_ADMIN_ENVS: readonly VariableEnv[] = ['dev', 'test'];

function createEmptyEnvValues(): Record<VariableEnv, string> {
  return {dev: '', test: '', prod: ''};
}

function createSelectedEnvs(isAdmin: boolean): Record<VariableEnv, boolean> {
  return {dev: true, test: true, prod: isAdmin};
}

function AuthAdminBridge({
  onResolve,
}: {
  onResolve: (isAdmin: boolean) => void;
}) {
  const {user} = useAuth();
  useEffect(() => {
    onResolve(Boolean(user?.is_admin));
  }, [user?.is_admin, onResolve]);
  return null;
}

export interface GlobalVariableDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  variable: SyncGlobalVariable | null;
  isAdmin?: boolean;
  onSaved?: () => Promise<void> | void;
  onSave: (
    item: SyncGlobalVariable | null,
    payload: ReplaceSharedVariableRequest,
  ) => Promise<boolean | void>;
}

export function GlobalVariableDialog({
  open,
  onOpenChange,
  variable,
  isAdmin: isAdminProp,
  onSaved,
  onSave,
}: GlobalVariableDialogProps) {
  const t = useTranslations('workbenchStudio');
  const isEditing = variable !== null;

  const [resolvedAdmin, setResolvedAdmin] = useState(false);
  const effectiveIsAdmin = isAdminProp ?? resolvedAdmin;

  const existingRows = useMemo(
    () => variable?.rows ?? (variable ? [variable] : []),
    [variable],
  );

  const isLegacyVariable = useMemo(
    () =>
      Boolean(
        variable &&
          (variable.needs_resolution ||
            existingRows.some(
              (row) => row.needs_resolution || !normalizeEnvironment(row.env),
            )),
      ),
    [variable, existingRows],
  );

  const existingByEnv = useMemo(() => {
    const map = new Map<VariableEnv, SyncGlobalVariable>();
    for (const row of existingRows) {
      const env = normalizeEnvironment(row.env);
      if (env && !map.has(env)) {
        map.set(env, row);
      }
    }
    return map;
  }, [existingRows]);

  const hasExistingProd = existingByEnv.has('prod');
  const useSingleRowMutation =
    isEditing && !effectiveIsAdmin && hasExistingProd && !isLegacyVariable;
  const isReadOnlyLegacy = isEditing && !effectiveIsAdmin && isLegacyVariable;

  const [selectedEnvs, setSelectedEnvs] = useState<
    Record<VariableEnv, boolean>
  >(() => createSelectedEnvs(effectiveIsAdmin));
  const [valueMode, setValueMode] = useState<ValueInputMode>('same');
  const [sharedValue, setSharedValue] = useState('');
  const [envValues, setEnvValues] =
    useState<Record<VariableEnv, string>>(createEmptyEnvValues);
  const [revealedEnvs, setRevealedEnvs] = useState<Record<string, boolean>>({});
  const [confirmed, setConfirmed] = useState(false);
  const [valueType, setValueType] = useState<'string' | 'secret'>('string');
  const [key, setKey] = useState('');
  const [description, setDescription] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const envTouchedRef = useRef(false);

  useEffect(() => {
    if (!open) {
      return;
    }
    envTouchedRef.current = false;
    setConfirmed(false);
    setFormError(null);
    setShowPassword(false);
    setRevealedEnvs({});

    if (variable) {
      setKey(variable.key);
      const isSecret =
        variable.value_type === 'secret' || variable.value === '******';
      setValueType(isSecret ? 'secret' : 'string');
      setDescription(variable.description || '');

      if (isLegacyVariable) {
        const nextSelected: Record<VariableEnv, boolean> = {
          dev: existingByEnv.has('dev'),
          test: existingByEnv.has('test'),
          prod: effectiveIsAdmin && existingByEnv.has('prod'),
        };
        if (!nextSelected.dev && !nextSelected.test && !nextSelected.prod) {
          nextSelected.dev = true;
          nextSelected.test = true;
          nextSelected.prod = effectiveIsAdmin;
        }
        const legacyCommonRow = existingRows.find(
          (row) => !normalizeEnvironment(row.env),
        );
        const nextValues = createEmptyEnvValues();
        for (const env of variableEnvironments) {
          const row = existingByEnv.get(env);
          if (row && row.value_type !== 'secret' && row.value !== '******') {
            nextValues[env] = row.value || '';
          } else if (
            legacyCommonRow &&
            !isSecret &&
            legacyCommonRow.value !== '******'
          ) {
            nextValues[env] = legacyCommonRow.value || '';
          }
        }
        setSelectedEnvs(nextSelected);
        setEnvValues(nextValues);
        setSharedValue(
          !isSecret && legacyCommonRow && legacyCommonRow.value !== '******'
            ? legacyCommonRow.value || ''
            : '',
        );
        setValueMode(legacyCommonRow && !existingByEnv.size ? 'same' : 'per-env');
      } else {
        const nextSelected: Record<VariableEnv, boolean> = {
          dev: existingByEnv.has('dev'),
          test: existingByEnv.has('test'),
          prod: existingByEnv.has('prod'),
        };
        const nextValues = createEmptyEnvValues();
        for (const env of variableEnvironments) {
          const row = existingByEnv.get(env);
          if (row) {
            nextValues[env] =
              row.value_type === 'secret' || row.value === '******'
                ? ''
                : row.value || '';
          }
        }
        setSelectedEnvs(nextSelected);
        setEnvValues(nextValues);
        setSharedValue('');
        setValueMode('per-env');
      }
    } else {
      setKey('');
      setValueType('string');
      setDescription('');
      setSelectedEnvs(createSelectedEnvs(effectiveIsAdmin));
      setEnvValues(createEmptyEnvValues());
      setSharedValue('');
      setValueMode('same');
    }
  }, [open, variable, isLegacyVariable, existingByEnv, existingRows, effectiveIsAdmin]);

  useEffect(() => {
    if (!open || isEditing || envTouchedRef.current) {
      return;
    }
    setSelectedEnvs((prev) =>
      prev.prod === effectiveIsAdmin
        ? prev
        : {...prev, prod: effectiveIsAdmin},
    );
  }, [open, isEditing, effectiveIsAdmin]);

  const removing = useMemo(() => {
    if (!variable) {
      return false;
    }
    if (useSingleRowMutation) {
      return NON_ADMIN_ENVS.some(
        (env) => existingByEnv.has(env) && !selectedEnvs[env],
      );
    }
    return Boolean(
      isLegacyVariable ||
        variable.value_type !== valueType ||
        Array.from(existingByEnv.keys()).some((env) => !selectedEnvs[env]),
    );
  }, [
    variable,
    useSingleRowMutation,
    isLegacyVariable,
    valueType,
    existingByEnv,
    selectedEnvs,
  ]);

  const checkedEnvs = useMemo(
    () => variableEnvironments.filter((env) => selectedEnvs[env]),
    [selectedEnvs],
  );

  const editableCheckedEnvs = useMemo(
    () =>
      checkedEnvs.filter((env) => effectiveIsAdmin || env !== 'prod'),
    [checkedEnvs, effectiveIsAdmin],
  );

  const hasRetainableSecretForSameMode = useMemo(() => {
    if (!isEditing || isLegacyVariable || valueType !== 'secret') {
      return false;
    }
    return (
      editableCheckedEnvs.length > 0 &&
      editableCheckedEnvs.every(
        (env) => existingByEnv.get(env)?.value_type === 'secret',
      )
    );
  }, [
    isEditing,
    isLegacyVariable,
    valueType,
    editableCheckedEnvs,
    existingByEnv,
  ]);

  const handleToggleEnv = (env: VariableEnv, checked: boolean) => {
    if (isReadOnlyLegacy || (env === 'prod' && !effectiveIsAdmin)) {
      return;
    }
    envTouchedRef.current = true;
    setConfirmed(false);
    setFormError(null);
    setSelectedEnvs((prev) => ({...prev, [env]: checked}));
    if (checked && valueMode === 'per-env') {
      setEnvValues((prev) =>
        prev[env] || !sharedValue ? prev : {...prev, [env]: sharedValue},
      );
    }
  };

  const handleValueModeChange = (nextMode: ValueInputMode) => {
    if (nextMode === valueMode) {
      return;
    }
    setFormError(null);
    if (nextMode === 'per-env') {
      setEnvValues((prev) => {
        const next = {...prev};
        for (const env of editableCheckedEnvs) {
          if (!next[env] && sharedValue) {
            next[env] = sharedValue;
          }
        }
        return next;
      });
    } else {
      const nonEmpty = editableCheckedEnvs
        .map((env) => envValues[env])
        .filter((val) => Boolean(val));
      if (nonEmpty.length > 0 && new Set(nonEmpty).size === 1) {
        setSharedValue(nonEmpty[0]);
      }
    }
    setValueMode(nextMode);
  };

  const handleSubmit = async (event: React.FormEvent) => {
    event.preventDefault();
    setFormError(null);

    if (isReadOnlyLegacy) {
      setFormError(t('needsResolutionHint'));
      return;
    }

    const trimmedKey = key.trim();
    if (!trimmedKey) {
      setFormError(t('variableKeyRequired'));
      return;
    }

    if (isReservedBuiltinVariableKey(trimmedKey)) {
      setFormError(
        t('reservedBuiltinVariableKey', {key: `{{${trimmedKey}}}`}),
      );
      return;
    }

    if (removing && !confirmed) {
      setFormError(t('confirmValues'));
      return;
    }

    if (useSingleRowMutation) {
      for (const env of NON_ADMIN_ENVS) {
        if (!selectedEnvs[env]) {
          continue;
        }
        const text = valueMode === 'same' ? sharedValue : envValues[env];
        const existingRow = existingByEnv.get(env);
        const canRetainSecret =
          valueType === 'secret' && existingRow?.value_type === 'secret';
        if (valueType === 'secret' && !canRetainSecret && !text) {
          setFormError(t('secretValueCreatePlaceholder'));
          return;
        }
      }

      setSubmitting(true);
      try {
        const trimmedDescription = description.trim();
        for (const env of NON_ADMIN_ENVS) {
          const existingRow = existingByEnv.get(env);
          const isSelected = selectedEnvs[env];
          const text = valueMode === 'same' ? sharedValue : envValues[env];

          if (isSelected && !existingRow) {
            await services.sync.createGlobalVariable({
              env,
              key: trimmedKey,
              value: text,
              value_type: valueType,
              description: trimmedDescription,
            });
          } else if (isSelected && existingRow) {
            await services.sync.updateGlobalVariable(existingRow.id, {
              env,
              key: trimmedKey,
              ...(valueType === 'secret' && !text ? {} : {value: text}),
              value_type: valueType,
              description: trimmedDescription,
            });
          } else if (!isSelected && existingRow) {
            await services.sync.deleteGlobalVariable(existingRow.id);
          }
        }
        toast.success(t('globalVariableUpdated'));
        await onSaved?.();
        onOpenChange(false);
      } catch (error) {
        setFormError(
          error instanceof Error && error.message.trim()
            ? error.message
            : t('saveGlobalVariableFailed'),
        );
      } finally {
        setSubmitting(false);
      }
      return;
    }

    if (!editableCheckedEnvs.length) {
      setFormError(t('confirmValues'));
      return;
    }

    const hadAnySecret = existingRows.some(
      (row) => row.value_type === 'secret' || row.value === '******',
    );
    const values = editableCheckedEnvs.map((env) => {
      const text = valueMode === 'same' ? sharedValue : envValues[env];
      const existingRow = existingByEnv.get(env);
      const canRetainSecret =
        valueType === 'secret' &&
        !isLegacyVariable &&
        existingRow?.value_type === 'secret';
      if (canRetainSecret && !text) {
        return {env};
      }
      return {env, value: text};
    });

    if (
      valueType === 'secret' &&
      values.some((entry) => 'value' in entry && !entry.value)
    ) {
      setFormError(t('secretValueCreatePlaceholder'));
      return;
    }

    if (
      hadAnySecret &&
      valueType === 'string' &&
      values.some(
        (entry) => !entry.value?.trim() || entry.value.trim() === '******',
      )
    ) {
      setFormError(t('variableValuePlaceholder'));
      return;
    }

    setSubmitting(true);
    try {
      const saved = await onSave(variable, {
        revision: variable?.revision,
        convert: removing,
        key: trimmedKey,
        values,
        value_type: valueType,
        description: description.trim(),
      });
      if (saved !== false) {
        onOpenChange(false);
      }
    } catch (error) {
      setFormError(
        error instanceof Error && error.message.trim()
          ? error.message
          : t('saveGlobalVariableFailed'),
      );
    } finally {
      setSubmitting(false);
    }
  };

  const renderSecretVisibilityButton = (
    revealed: boolean,
    onToggle: () => void,
  ) => (
    <button
      type='button'
      onClick={onToggle}
      aria-label={revealed ? t('hideValue') : t('showValue')}
      className='absolute right-2.5 top-1/2 -translate-y-1/2 p-0.5 text-muted-foreground transition-colors hover:text-foreground'
    >
      {revealed ? (
        <EyeOff className='size-3.5' />
      ) : (
        <Eye className='size-3.5' />
      )}
    </button>
  );

  const envValueFields = (
    <div className='space-y-3'>
      {isLegacyVariable ? (
        <div
          role='alert'
          className='flex items-start gap-2 rounded-[var(--radius-control)] border border-amber-500/30 bg-amber-500/10 p-2.5 text-xs text-amber-700 dark:text-amber-300'
        >
          <AlertTriangle className='mt-0.5 size-4 shrink-0 text-amber-500' />
          <div className='min-w-0 space-y-1 [overflow-wrap:anywhere]'>
            <p>{t('needsResolutionHint')}</p>
            <p className='text-[11px] opacity-85'>
              {existingRows
                .map(
                  (row) =>
                    `${row.env || t('commonValue')} (${row.created_by_name || row.created_by})`,
                )
                .join(', ')}
            </p>
          </div>
        </div>
      ) : null}

      <div className='space-y-2'>
        <Label className='text-xs font-medium text-foreground/90'>
          {t('selectEnvsToSave')}
        </Label>
        <div className='grid grid-cols-3 gap-2'>
          {variableEnvironments.map((env) => {
            const lockedProd = env === 'prod' && !effectiveIsAdmin;
            const disabled = lockedProd || isReadOnlyLegacy;
            const checkbox = (
              <Checkbox
                label={t(environmentLabelKey(env))}
                checked={selectedEnvs[env]}
                disabled={disabled}
                onCheckedChange={(v) => handleToggleEnv(env, v === true)}
                containerClassName='rounded-[var(--radius-control)] border border-border/50 bg-muted/20 px-2.5 py-1.5'
              />
            );

            if (lockedProd) {
              return (
                <DisabledReasonTooltip
                  key={env}
                  reason={t('adminOnlyProdVar')}
                >
                  <div className='min-w-0' tabIndex={0}>
                    {checkbox}
                  </div>
                </DisabledReasonTooltip>
              );
            }

            return (
              <div key={env} className='min-w-0'>
                {checkbox}
              </div>
            );
          })}
        </div>

        {!effectiveIsAdmin ? (
          <p className='flex items-center gap-1.5 text-[11px] text-muted-foreground'>
            <Lock className='size-3.5 shrink-0 text-amber-500' />
            <span>{t('adminOnlyProdVar')}</span>
          </p>
        ) : selectedEnvs.prod ? (
          <div className='flex items-center gap-2 rounded-[var(--radius-control)] border border-amber-500/25 bg-amber-500/5 px-2.5 py-1.5 text-[11px] text-amber-700 dark:text-amber-300'>
            <EnvironmentBadge environment='prod' />
            <span>{t('prodVarWriteNotice')}</span>
          </div>
        ) : null}
      </div>

      {!isReadOnlyLegacy ? (
        <SegmentedControl
          className='w-full'
          label={t('variableValue')}
          value={valueMode}
          onValueChange={(next) =>
            handleValueModeChange(next as ValueInputMode)
          }
          options={[
            {value: 'same', label: t('sameValueForSelected')},
            {value: 'per-env', label: t('perEnvValues')},
          ]}
        />
      ) : null}

      {valueType === 'secret' && !isEditing ? (
        <div className='flex items-center gap-1.5 text-xs text-foreground/90'>
          <Label className='text-xs font-medium text-foreground/90'>
            {t('variableValue')} <span className='text-destructive'>*</span>
          </Label>
          <HelpPopover
            label={t('variableValue')}
            content={t('secretProtectionNotice')}
            data-testid='variable-value-secret-hint'
          />
        </div>
      ) : null}

      {valueType === 'secret' && isEditing && !isLegacyVariable ? (
        <div className='flex items-start gap-2 rounded-[var(--radius-control)] border border-amber-500/20 bg-amber-500/5 p-2.5 text-xs leading-relaxed text-amber-700 dark:text-amber-300/90'>
          <ShieldCheck className='mt-0.5 size-4 shrink-0 text-amber-500' />
          <div className='text-[11px]'>
            <span className='mb-0.5 block font-medium'>
              {t('secretMaskedLabel')}
            </span>
            {t('secretEditNotice')}
          </div>
        </div>
      ) : null}

      {valueMode === 'same' ? (
        <div className='space-y-2'>
          {valueType === 'secret' ? (
            <div className='relative [&_label]:sr-only'>
              <Input
                id='variable-shared-value'
                label={t('variableValue')}
                aria-label={t('variableValue')}
                disabled={isReadOnlyLegacy}
                type={showPassword ? 'text' : 'password'}
                value={sharedValue}
                onChange={(event) => {
                  setSharedValue(event.target.value);
                  setFormError(null);
                }}
                placeholder={
                  hasRetainableSecretForSameMode
                    ? t('secretValueEditPlaceholder')
                    : t('secretValueCreatePlaceholder')
                }
                className='pr-9 font-mono text-xs'
                autoComplete='new-password'
              />
              {renderSecretVisibilityButton(showPassword, () =>
                setShowPassword((prev) => !prev),
              )}
            </div>
          ) : (
            <Textarea
              id='variable-shared-value'
              aria-label={t('variableValue')}
              disabled={isReadOnlyLegacy}
              value={sharedValue}
              onChange={(event) => {
                setSharedValue(event.target.value);
                setFormError(null);
              }}
              placeholder={t('variableValuePlaceholder')}
              rows={2}
              className='resize-none rounded-[var(--radius-control)] font-mono text-xs'
            />
          )}

          {useSingleRowMutation ? (
            <div className='flex items-center justify-between gap-2 rounded-[var(--radius-control)] border border-border/50 bg-muted/30 px-2.5 py-2 text-xs text-muted-foreground'>
              <div className='flex items-center gap-1.5'>
                <EnvironmentBadge environment='prod' />
                <Lock className='size-3.5 text-amber-500' />
              </div>
              <span className='truncate text-[11px]'>
                {t('adminOnlyProdVar')}
              </span>
            </div>
          ) : null}
        </div>
      ) : (
        <div className='space-y-2'>
          {checkedEnvs.map((env) => {
            const lockedProd = env === 'prod' && !effectiveIsAdmin;
            const existingRow = existingByEnv.get(env);
            const canRetainSecret =
              valueType === 'secret' &&
              !isLegacyVariable &&
              existingRow?.value_type === 'secret';
            const revealed = Boolean(revealedEnvs[env]);

            return (
              <div key={env} className='flex items-center gap-2'>
                <div className='w-14 shrink-0'>
                  <EnvironmentBadge environment={env} />
                </div>
                {lockedProd ? (
                  <div className='flex min-w-0 flex-1 items-center gap-1.5 rounded-[var(--radius-control)] border border-border/50 bg-muted/30 px-2.5 py-1.5 text-xs text-muted-foreground'>
                    <Lock className='size-3.5 shrink-0 text-amber-500' />
                    <span className='truncate font-mono'>
                      {valueType === 'secret'
                        ? '••••••••'
                        : existingRow?.value || '-'}
                    </span>
                  </div>
                ) : (
                  <div className='relative min-w-0 flex-1 [&_label]:sr-only'>
                    <Input
                      id={`variable-env-${env}`}
                      label={t(environmentLabelKey(env))}
                      aria-label={t(environmentLabelKey(env))}
                      disabled={isReadOnlyLegacy}
                      type={
                        valueType === 'secret' && !revealed
                          ? 'password'
                          : 'text'
                      }
                      autoComplete='off'
                      value={envValues[env]}
                      placeholder={
                        valueType === 'secret'
                          ? t(
                              canRetainSecret
                                ? 'secretValueEditPlaceholder'
                                : 'secretValueCreatePlaceholder',
                            )
                          : t('variableValuePlaceholder')
                      }
                      className={
                        valueType === 'secret'
                          ? 'pr-9 font-mono text-xs'
                          : 'font-mono text-xs'
                      }
                      onChange={(event) => {
                        setEnvValues((prev) => ({
                          ...prev,
                          [env]: event.target.value,
                        }));
                        setFormError(null);
                      }}
                    />
                    {valueType === 'secret'
                      ? renderSecretVisibilityButton(revealed, () =>
                          setRevealedEnvs((prev) => ({
                            ...prev,
                            [env]: !prev[env],
                          })),
                        )
                      : null}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );

  const footerPrefix =
    (removing && !isReadOnlyLegacy) || formError ? (
      <>
        {removing && !isReadOnlyLegacy ? (
          <div className='rounded-[var(--radius-control)] border border-amber-500/30 bg-amber-500/5 px-3 py-2'>
            <Checkbox
              label={t('confirmReplace')}
              checked={confirmed}
              onCheckedChange={(v) => {
                setConfirmed(v === true);
                setFormError(null);
              }}
            />
          </div>
        ) : null}
        {formError ? (
          <div
            role='alert'
            className='rounded-[var(--radius-control)] border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive [overflow-wrap:anywhere]'
          >
            {formError}
          </div>
        ) : null}
      </>
    ) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!submitting) {
          onOpenChange(nextOpen);
        }
      }}
    >
      {isAdminProp === undefined && open ? (
        <AuthAdminBridge onResolve={setResolvedAdmin} />
      ) : null}
      <DialogContent
        className='arc-compact w-[min(calc(100vw-2rem),520px)]!'
        aria-describedby={undefined}
        title={
          <span className='flex items-center gap-2'>
            {valueType === 'secret' ? (
              <Lock className='size-4 text-amber-500' />
            ) : (
              <FileText className='size-4 text-primary' />
            )}
            <span>
              {isEditing ? t('editGlobalVariable') : t('newGlobalVariable')}
            </span>
          </span>
        }
      >
        <VariableDialogForm
          keyReadOnly={isEditing}
          valueTypeDisabled={useSingleRowMutation || isReadOnlyLegacy}
          submitDisabled={isReadOnlyLegacy}
          valueFields={envValueFields}
          footerPrefix={footerPrefix}
          idPrefix='variable'
          secretHintTestId='variable-value-secret-hint'
          isEditing={isEditing && !isLegacyVariable}
          submitting={submitting}
          variableKey={key}
          value={sharedValue}
          valueType={valueType}
          description={description}
          showPassword={showPassword}
          onKeyChange={(next) => {
            setKey(next);
            setFormError(null);
          }}
          onValueChange={(next) => {
            setSharedValue(next);
            setFormError(null);
          }}
          onValueTypeChange={(type) => {
            if (type !== valueType) {
              setSharedValue('');
              setEnvValues(createEmptyEnvValues());
              setConfirmed(false);
              setFormError(null);
              setValueType(type);
            }
          }}
          onDescriptionChange={(next) => {
            setDescription(next);
            setFormError(null);
          }}
          onTogglePassword={() => setShowPassword((prev) => !prev)}
          onCancel={() => {
            if (!submitting) {
              onOpenChange(false);
            }
          }}
          onSubmit={(e) => void handleSubmit(e)}
        />
      </DialogContent>
    </Dialog>
  );
}
