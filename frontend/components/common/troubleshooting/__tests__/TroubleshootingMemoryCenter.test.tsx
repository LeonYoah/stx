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

import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {TroubleshootingMemoryCenter} from '../TroubleshootingMemoryCenter';

const fetchRemoteMemories = vi.hoisted(() => vi.fn());
const deleteRemoteMemory = vi.hoisted(() => vi.fn());
const toastError = vi.hoisted(() => vi.fn());

vi.mock('@/lib/i18n', () => ({
  useLocale: () => ({locale: 'zh'}),
}));

vi.mock('@/lib/services', () => ({
  default: {
    troubleshooting: {
      fetchRemoteMemories,
      deleteRemoteMemory,
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    error: toastError,
    success: vi.fn(),
    info: vi.fn(),
  },
}));

vi.mock('../SaveMemoryDialog', () => ({
  SaveMemoryDialog: () => null,
}));

describe('TroubleshootingMemoryCenter error handling', () => {
  beforeEach(() => {
    fetchRemoteMemories.mockReset();
    deleteRemoteMemory.mockReset();
    toastError.mockReset();
  });

  it('surfaces backend error message when loading memories fails', async () => {
    fetchRemoteMemories.mockRejectedValueOnce(new Error('memory store unavailable'));

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <TroubleshootingMemoryCenter />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(toastError).toHaveBeenCalledWith('memory store unavailable');
    });
  });

  it('surfaces backend error message when deleting memory fails', async () => {
    fetchRemoteMemories.mockResolvedValueOnce([
      {
        id: 11,
        target_type: 'error',
        fingerprint: 'fp-11',
        title: 'Custom Entry',
        error_summary: 'err',
        root_cause: 'cause',
        solution: 'fix',
        preventive_tips: 'tip',
        cluster_id: 0,
        cluster_name: '',
        tags: ['tag1'],
        author: 'admin',
        is_preset: false,
        updated_at: '2026-01-01T00:00:00Z',
      },
    ]);
    deleteRemoteMemory.mockRejectedValueOnce(new Error('forbidden delete'));

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <TroubleshootingMemoryCenter />
      </NextIntlClientProvider>,
    );

    const deleteTrigger = await screen.findByTitle(zh.troubleshooting.delete);
    fireEvent.click(deleteTrigger);

    const confirmBtn = await screen.findByRole('button', {
      name: zh.troubleshooting.confirmDelete,
    });
    fireEvent.click(confirmBtn);

    await waitFor(() => {
      expect(toastError).toHaveBeenCalledWith('forbidden delete');
    });
  });
});
