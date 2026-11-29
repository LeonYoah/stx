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

import {act, fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {afterEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {HelpPopover} from '../HelpPopover';

function wrap(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      {ui}
    </NextIntlClientProvider>,
  );
}

describe('HelpPopover', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('renders a focusable button closed at rest and opens dark surface popover on click', async () => {
    wrap(
      <HelpPopover
        label='临时端口'
        content='单段帮助文案'
        data-testid='help-trigger'
      />,
    );

    const trigger = screen.getByTestId('help-trigger');
    expect(trigger.tagName).toBe('BUTTON');
    expect(trigger).toHaveAttribute('aria-label', '临时端口 说明');
    expect(trigger).toHaveAttribute('data-pinned', 'false');
    expect(screen.queryByText('单段帮助文案')).toBeNull();

    trigger.focus();
    expect(trigger).toHaveFocus();

    fireEvent.click(trigger);
    const body = await screen.findByText('单段帮助文案');
    expect(trigger).toHaveAttribute('data-pinned', 'true');
    const dialog = body.closest('[role="dialog"]');
    expect(dialog).not.toBeNull();
    expect(dialog?.className).toContain('arc-compact');
    expect(dialog?.className).toContain('bg-[var(--surface)]!');
    expect(dialog?.className).toContain('w-80!');
    expect(dialog?.className).toContain('max-w-[min(90vw,360px)]!');

    fireEvent.keyDown(document, {key: 'Escape'});
    expect(screen.queryByText('单段帮助文案')).toBeNull();
    expect(trigger).toHaveAttribute('data-pinned', 'false');
  });

  it('supports multi-paragraph string arrays, newline strings, custom ariaLabel, and stops click propagation', async () => {
    const onParentClick = vi.fn();
    wrap(
      <div onClick={onParentClick}>
        <HelpPopover
          ariaLabel='自定义说明按钮'
          title='安全提示'
          content={['第一段说明内容', '第二段隔离说明']}
          side='bottom'
          align='end'
          data-testid='array-help'
        />
      </div>,
    );

    const trigger = screen.getByRole('button', {name: '自定义说明按钮'});
    fireEvent.click(trigger);
    expect(onParentClick).not.toHaveBeenCalled();

    expect(await screen.findByText('安全提示')).toBeInTheDocument();
    const p1 = screen.getByText('第一段说明内容');
    const p2 = screen.getByText('第二段隔离说明');
    expect(p1.tagName).toBe('P');
    expect(p2.tagName).toBe('P');

    fireEvent.click(p1);
    expect(onParentClick).not.toHaveBeenCalled();
  });

  it('splits newline-delimited strings into paragraphs and renders ReactNode content directly', async () => {
    const {rerender} = wrap(
      <HelpPopover
        content={'第一行\n第二行'}
        data-testid='multi-help'
      />,
    );

    fireEvent.click(screen.getByTestId('multi-help'));
    expect((await screen.findByText('第一行')).tagName).toBe('P');
    expect(screen.getByText('第二行').tagName).toBe('P');

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HelpPopover
          content={<div data-testid='custom-node'>自定义节点</div>}
          data-testid='multi-help'
        />
      </NextIntlClientProvider>,
    );
    expect(screen.getByTestId('custom-node')).toHaveTextContent('自定义节点');
  });

  it('opens after 120ms desktop hover, stays open when moving into PopoverContent, and closes 160ms after leave', () => {
    vi.useFakeTimers();
    wrap(
      <HelpPopover
        label='悬停说明'
        content='悬停展开内容'
        data-testid='hover-help'
      />,
    );

    const trigger = screen.getByTestId('hover-help');
    fireEvent.pointerEnter(trigger, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(119);
    });
    expect(screen.queryByText('悬停展开内容')).toBeNull();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    const contentNode = screen.getByText('悬停展开内容');
    expect(contentNode).toBeInTheDocument();
    expect(trigger).toHaveAttribute('data-pinned', 'false');

    const dialog = contentNode.closest('[role="dialog"]') as HTMLElement;
    fireEvent.pointerLeave(trigger, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(100);
    });
    fireEvent.pointerEnter(dialog, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(screen.getByText('悬停展开内容')).toBeInTheDocument();

    fireEvent.pointerLeave(dialog, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(159);
    });
    expect(screen.getByText('悬停展开内容')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.queryByText('悬停展开内容')).toBeNull();
  });

  it('cancels hover open if pointer leaves early and ignores touch hover', () => {
    vi.useFakeTimers();
    wrap(
      <HelpPopover
        label='触控与防抖'
        content='防抖说明'
        data-testid='debounce-help'
      />,
    );

    const trigger = screen.getByTestId('debounce-help');
    fireEvent.pointerEnter(trigger, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(80);
    });
    fireEvent.pointerLeave(trigger, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(screen.queryByText('防抖说明')).toBeNull();

    fireEvent.pointerEnter(trigger, {pointerType: 'touch'});
    fireEvent.mouseEnter(trigger);
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(screen.queryByText('防抖说明')).toBeNull();

    fireEvent.click(trigger);
    expect(screen.getByText('防抖说明')).toBeInTheDocument();
    expect(trigger).toHaveAttribute('data-pinned', 'true');
  });

  it('pins on click while hovered open, stays open on leave, and toggles closed on second click or outside click', () => {
    vi.useFakeTimers();
    wrap(
      <div>
        <HelpPopover
          label='固定说明'
          content='可固定内容'
          data-testid='pin-help'
        />
        <button type='button' data-testid='outside-btn'>
          外部区域
        </button>
      </div>,
    );

    const trigger = screen.getByTestId('pin-help');
    fireEvent.pointerEnter(trigger, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(120);
    });
    expect(screen.getByText('可固定内容')).toBeInTheDocument();

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('data-pinned', 'true');
    fireEvent.pointerLeave(trigger, {pointerType: 'mouse'});
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByText('可固定内容')).toBeInTheDocument();

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('data-pinned', 'false');
    expect(screen.queryByText('可固定内容')).toBeNull();

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('data-pinned', 'true');
    expect(screen.getByText('可固定内容')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(0);
    });
    fireEvent.pointerDown(screen.getByTestId('outside-btn'));
    expect(screen.queryByText('可固定内容')).toBeNull();
    expect(trigger).toHaveAttribute('data-pinned', 'false');

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('data-pinned', 'true');
    expect(screen.getByText('可固定内容')).toBeInTheDocument();
    fireEvent.keyDown(document, {key: 'Escape'});
    expect(screen.queryByText('可固定内容')).toBeNull();
    expect(trigger).toHaveAttribute('data-pinned', 'false');
  });

  it('clears pending hover timers on unmount', () => {
    vi.useFakeTimers();
    const clearTimeoutSpy = vi.spyOn(window, 'clearTimeout');
    const {unmount} = wrap(
      <HelpPopover
        label='卸载清理'
        content='卸载说明'
        data-testid='unmount-help'
      />,
    );

    fireEvent.pointerEnter(screen.getByTestId('unmount-help'), {
      pointerType: 'mouse',
    });
    unmount();
    expect(clearTimeoutSpy).toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(300);
    });
  });
});
