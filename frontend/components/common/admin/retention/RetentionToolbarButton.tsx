/**
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

'use client';

import {useState} from 'react';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/arc/button/button';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {useAuth} from '@/hooks/use-auth';
import {MODULE_ICONS} from '@/components/icons/semantic';
import type {RetentionDomainKey} from '@/lib/services/admin/retention.service';
import {RetentionSettingsDialog} from './RetentionSettingsDialog';

export function RetentionToolbarButton({domain}: {domain: RetentionDomainKey}) {
  const t = useTranslations('admin.retention');
  const {user} = useAuth();
  const [open, setOpen] = useState(false);
  if (!user?.is_admin) {
    return null;
  }
  const title = t('toolbarTitle', {name: t(`domains.${domain}.label`)});
  const RetentionIcon = MODULE_ICONS.retention.animatedIcon;
  return (
    <>
      <Tooltip content={title}>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          iconOnly
          aria-label={title}
          onClick={() => setOpen(true)}
          data-testid={`retention-settings-${domain}`}
        >
          <RetentionIcon className='size-3.5' aria-hidden />
        </Button>
      </Tooltip>
      <RetentionSettingsDialog
        domain={domain}
        open={open}
        onOpenChange={setOpen}
      />
    </>
  );
}
