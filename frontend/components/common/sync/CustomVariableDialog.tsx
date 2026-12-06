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

import React, {useState, useEffect} from 'react';
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import {
  AnimatedFileTextIcon as FileText,
  AnimatedLockIcon as Lock,
} from '@/components/icons/animated';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {VariableDialogForm} from './VariableDialogForm';
import {isReservedBuiltinVariableKey} from './builtin-time-variables';

export interface CustomVariableItem {
  id: string;
  key: string;
  value: string;
  type?: 'string' | 'secret';
  description?: string;
}

export interface CustomVariableDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  variable: CustomVariableItem | null;
  existingKeys?: string[];
  onSave: (payload: {
    key: string;
    value: string;
    type: 'string' | 'secret';
    description?: string;
  }) => void;
}

export {isReservedBuiltinVariableKey};

export function CustomVariableDialog({
  open,
  onOpenChange,
  variable,
  existingKeys = [],
  onSave,
}: CustomVariableDialogProps) {
  const t = useTranslations('workbenchStudio');
  const isEditing = variable !== null;

  const [key, setKey] = useState('');
  const [value, setValue] = useState('');
  const [valueType, setValueType] = useState<'string' | 'secret'>('string');
  const [description, setDescription] = useState('');
  const [showPassword, setShowPassword] = useState(false);

  useEffect(() => {
    if (!open) {
      return;
    }
    if (variable) {
      setKey(variable.key);
      const isSecret = variable.type === 'secret';
      setValueType(isSecret ? 'secret' : 'string');

      setValue(isSecret ? '' : variable.value || '');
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

  const handleSubmit = (event: React.FormEvent) => {
    event.preventDefault();
    const trimmedKey = key.trim();
    if (!trimmedKey) {
      toast.error(t('variableKeyRequired'));
      return;
    }

    if (!/^[a-zA-Z0-9_.-]+$/.test(trimmedKey)) {
      toast.error(t('variableKeyInvalid'));
      return;
    }

    if (isReservedBuiltinVariableKey(trimmedKey)) {
      toast.error(
        t('reservedBuiltinVariableKey', {key: `{{${trimmedKey}}}`}),
      );
      return;
    }

    const isDuplicate = existingKeys.some((existingKey) => {
      if (
        isEditing &&
        variable &&
        variable.key.trim().toLowerCase() === existingKey.trim().toLowerCase()
      ) {
        return false;
      }
      return existingKey.trim().toLowerCase() === trimmedKey.toLowerCase();
    });
    if (isDuplicate) {
      toast.error(t('duplicateCustomVariableKey'));
      return;
    }

    if (!isEditing && valueType === 'secret' && !value) {
      toast.error(t('secretValueCreatePlaceholder'));
      return;
    }

    const finalValue =
      isEditing && valueType === 'secret' && !value
        ? variable?.value || ''
        : value;

    onSave({
      key: trimmedKey,
      value: finalValue,
      type: valueType,
      description: description.trim(),
    });
    onOpenChange(false);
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
              {isEditing ? t('editCustomVariable') : t('newCustomVariable')}
            </span>
          </span>
        }
      >
        <VariableDialogForm
          idPrefix='custom-variable'
          secretHintTestId='custom-variable-value-secret-hint'
          isEditing={isEditing}
          variableKey={key}
          value={value}
          valueType={valueType}
          description={description}
          showPassword={showPassword}
          onKeyChange={setKey}
          onValueChange={setValue}
          onValueTypeChange={setValueType}
          onDescriptionChange={setDescription}
          onTogglePassword={() => setShowPassword((prev) => !prev)}
          onCancel={() => onOpenChange(false)}
          onSubmit={handleSubmit}
        />
      </DialogContent>
    </Dialog>
  );
}
