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

import fs from 'node:fs';
import path from 'node:path';
import React from 'react';
import {afterEach, describe, expect, it, vi} from 'vitest';
import {cleanup, render, screen} from '@testing-library/react';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {ScrollArea} from '@/components/ui/scroll-area';
import {Select} from '@/components/arc/select/select';
import {SyncService} from '@/lib/services/sync/sync.service';
import apiClient from '@/lib/services/core/api-client';

const FRONTEND_ROOT = path.resolve(__dirname, '../../../..');

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('Wave B1b shared primitives and SyncService contracts', () => {
  it('mounts global Toaster at top-center above AlertDialog z-[70]', () => {
    const sonnerSrc = fs.readFileSync(
      path.join(FRONTEND_ROOT, 'components/ui/sonner.tsx'),
      'utf8',
    );
    expect(sonnerSrc).toContain("position='top-center'");

    const toastCss = fs.readFileSync(
      path.join(FRONTEND_ROOT, 'components/arc/toast-stack/toast-stack.module.css'),
      'utf8',
    );
    expect(toastCss).toContain('z-index: 80');
    expect(toastCss).toContain('.viewport.top-center');
    expect(toastCss).toContain(':popover-open');

    const layoutSrc = fs.readFileSync(
      path.join(FRONTEND_ROOT, 'app/layout.tsx'),
      'utf8',
    );
    expect(layoutSrc).toContain(
      '<TooltipProvider delayDuration={500} skipDelayDuration={400}>',
    );
  });

  it('uses block-level flex layout and anywhere wrapping on Arc Checkbox', () => {
    const checkboxCss = fs.readFileSync(
      path.join(FRONTEND_ROOT, 'components/arc/checkbox/checkbox.module.css'),
      'utf8',
    );
    expect(checkboxCss).toContain('.field { display: flex;');
    expect(checkboxCss).not.toContain('inline-flex');
    expect(checkboxCss).toContain('overflow-wrap: anywhere');

    const {container} = render(
      <Checkbox
        label='very/long/task/path/without/spaces'
        containerClassName='custom-checkbox-row'
      />,
    );
    expect(container.querySelector('.custom-checkbox-row')).toBeTruthy();
  });

  it('applies viewport width constraint only when ScrollArea constrainContent is enabled', () => {
    const {container, rerender} = render(
      <ScrollArea>
        <div>Body</div>
      </ScrollArea>,
    );
    const defaultViewport = container.querySelector(
      "[data-slot='scroll-area-viewport']",
    );
    expect(defaultViewport?.className).not.toContain('[&>div]:block!');

    rerender(
      <ScrollArea constrainContent>
        <div>Body</div>
      </ScrollArea>,
    );
    const constrainedViewport = container.querySelector(
      "[data-slot='scroll-area-viewport']",
    );
    expect(constrainedViewport?.className).toContain('[&>div]:block!');
    expect(constrainedViewport?.className).toContain('[&>div]:min-w-0!');
  });

  it('renders Select empty state when options list is empty and open', () => {
    render(
      <Select
        aria-label='Host selector'
        options={[]}
        defaultOpen
        empty='No matching hosts'
      />,
    );
    expect(screen.getByText('No matching hosts')).toBeInTheDocument();
  });

  it('distinguishes omitted vs empty environment filter in listSchedulerConnections and supports update/delete', async () => {
    const getSpy = vi.spyOn(apiClient, 'get').mockResolvedValue({
      data: {error_msg: '', data: {items: []}},
    } as never);
    const putSpy = vi.spyOn(apiClient, 'put').mockResolvedValue({
      data: {error_msg: '', data: {id: 7, name: 'ds', kind: 'dolphin', base_url: 'http://ds'}},
    } as never);
    const deleteSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue({
      data: {error_msg: '', data: {deleted: true}},
    } as never);

    await SyncService.listSchedulerConnections();
    expect(getSpy).toHaveBeenLastCalledWith('/sync/scheduler-connections', {
      params: undefined,
    });

    await SyncService.listSchedulerConnections({environment: ''});
    expect(getSpy).toHaveBeenLastCalledWith('/sync/scheduler-connections', {
      params: {environment: ''},
    });

    await SyncService.listSchedulerConnections({environment: 'prod'});
    expect(getSpy).toHaveBeenLastCalledWith('/sync/scheduler-connections', {
      params: {environment: 'prod'},
    });

    await SyncService.updateSchedulerConnection(7, {environment: 'test'});
    expect(putSpy).toHaveBeenCalledWith(
      '/sync/scheduler-connections/7',
      {environment: 'test'},
      expect.objectContaining({headers: expect.any(Object)}),
    );

    await SyncService.deleteSchedulerConnection(7);
    expect(deleteSpy).toHaveBeenCalledWith(
      '/sync/scheduler-connections/7',
      expect.objectContaining({headers: expect.any(Object)}),
    );
  });
});
