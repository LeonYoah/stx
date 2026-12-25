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
  environmentLabelKey,
  variableEnvironments,
} from '@/components/common/cluster/ClusterEnvironment';
import React, {useState, useEffect} from 'react';
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import {
  AnimatedFileTextIcon as FileText,
  AnimatedLockIcon as Lock,
} from '@/components/icons/animated';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {
  SyncGlobalVariable,
  ReplaceSharedVariableRequest,
} from '@/lib/services/sync/types';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {VariableDialogForm} from './VariableDialogForm';

export interface GlobalVariableDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  variable: SyncGlobalVariable | null;
  onSave: (
    item: SyncGlobalVariable | null,
    payload: ReplaceSharedVariableRequest,
  ) => Promise<boolean | void>;
}

export function GlobalVariableDialog({
  open,
  onOpenChange,
  variable,
  onSave,
}: GlobalVariableDialogProps) {
  const t = useTranslations('workbenchStudio');
  const isEditing = variable !== null;

  const [byEnv, setByEnv] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [confirmed, setConfirmed] = useState(false);
  const [valueType, setValueType] = useState<'string' | 'secret'>('string');
  const rows = variable?.rows ?? (variable ? [variable] : []);
  const removing = Boolean(
    variable?.needs_resolution ||
    (variable && variable.value_type !== valueType) ||
    rows.some((row) =>
      byEnv ? !row.env || !Object.hasOwn(fields, row.env) : row.env,
    ),
  );
  const [key, setKey] = useState('');
  const [value, setValue] = useState('');
  const [description, setDescription] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) {
      return;
    }
    const existing = variable?.rows ?? (variable ? [variable] : []);
    setByEnv(Boolean(variable?.env && !variable.needs_resolution));
    setConfirmed(false);
    setFields(
      variable?.needs_resolution
        ? {}
        : Object.fromEntries(
            existing
              .filter((row) => row.env)
              .map((row) => [
                row.env,
                row.value_type === 'secret' ? '' : row.value,
              ]),
          ),
    );
    if (variable) {
      setKey(variable.key);
      const isSecret =
        variable.value_type === 'secret' || variable.value === '******';
      setValueType(isSecret ? 'secret' : 'string');

      setValue(
        isSecret || variable.env || variable.needs_resolution
          ? ''
          : variable.value || '',
      );
      setDescription(variable.description || '');
      setShowPassword(false);
    } else {
      setKey('');
      setValue('');
      setValueType('string');
      setDescription('');
      setShowPassword(false);
    }
  }, [open, variable]);

  const handleSubmit = async (event: React.FormEvent) => {
    event.preventDefault();
    const trimmedKey = key.trim();
    if (!trimmedKey) {
      toast.error(t('variableKeyRequired'));
      return;
    }
    const values = Object.entries(byEnv ? fields : {'': value}).map(
      ([env, text]) => ({
        env,
        ...(valueType === 'secret' && !text ? {} : {value: text}),
      }),
    );
    if (!values.length || (removing && !confirmed)) {
      toast.error(t('confirmValues'));
      return;
    }
    if (
      valueType === 'secret' &&
      values.some(
        (v) =>
          !v.value &&
          (variable?.needs_resolution ||
            !rows.some(
              (row) => (row.env || '') === v.env && row.value_type === 'secret',
            )),
      )
    ) {
      toast.error(t('secretValueCreatePlaceholder'));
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
    } catch {
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className='arc-compact w-[min(calc(100vw-2rem),500px)]!'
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
        <div className='mb-4 space-y-2'>
          <Select
            label={t('variableEnv')}
            options={[
              {value: 'common', label: t('commonValue')},
              {value: 'env', label: t('envValues')},
            ]}
            value={byEnv ? 'env' : 'common'}
            onValueChange={(v) => {
              setByEnv(v === 'env');
              setConfirmed(false);
            }}
          />
          {variable?.needs_resolution && (
            <p className='text-xs text-amber-600 [overflow-wrap:anywhere]'>
              {t('resolveLegacy')}{' '}
              {rows
                .map(
                  (row) =>
                    `${row.env || t('commonValue')} (${row.created_by_name || row.created_by})`,
                )
                .join(', ')}
            </p>
          )}
          {removing && (
            <Checkbox
              label={t('confirmReplace')}
              checked={confirmed}
              onCheckedChange={(v) => setConfirmed(v === true)}
            />
          )}
        </div>
        <VariableDialogForm
          keyReadOnly={isEditing}
          valueFields={
            byEnv ? (
              <div className='space-y-2'>
                {variableEnvironments.map((env) => (
                  <div className='space-y-1' key={env}>
                    <Checkbox
                      label={t(environmentLabelKey(env))}
                      checked={Object.hasOwn(fields, env)}
                      onCheckedChange={(v) => {
                        setConfirmed(false);
                        const next = {...fields};
                        if (v) {
                          next[env] = '';
                        } else {
                          delete next[env];
                        }
                        setFields(next);
                      }}
                    />
                    {Object.hasOwn(fields, env) && (
                      <Input
                        label={t('variableValue')}
                        aria-label={t(environmentLabelKey(env))}
                        type={valueType === 'secret' ? 'password' : 'text'}
                        autoComplete='off'
                        value={fields[env]}
                        placeholder={
                          valueType === 'secret'
                            ? t(
                                !variable?.needs_resolution &&
                                  rows.some(
                                    (row) =>
                                      row.env === env &&
                                      row.value_type === 'secret',
                                  )
                                  ? 'secretValueEditPlaceholder'
                                  : 'secretValueCreatePlaceholder',
                              )
                            : t('variableValuePlaceholder')
                        }
                        onChange={(e) =>
                          setFields({...fields, [env]: e.target.value})
                        }
                      />
                    )}
                  </div>
                ))}
              </div>
            ) : undefined
          }
          idPrefix='variable'
          secretHintTestId='variable-value-secret-hint'
          isEditing={
            isEditing &&
            !variable?.needs_resolution &&
            !variable?.env &&
            variable?.value_type === valueType
          }
          submitting={submitting}
          variableKey={key}
          value={value}
          valueType={valueType}
          description={description}
          showPassword={showPassword}
          onKeyChange={setKey}
          onValueChange={setValue}
          onValueTypeChange={(type) => {
            if (type !== valueType) {
              setValue('');
              setFields({});
              setConfirmed(false);
              setValueType(type);
            }
          }}
          onDescriptionChange={setDescription}
          onTogglePassword={() => setShowPassword((prev) => !prev)}
          onCancel={() => onOpenChange(false)}
          onSubmit={(e) => void handleSubmit(e)}
        />
      </DialogContent>
    </Dialog>
  );
}
