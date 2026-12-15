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

import {render, screen, waitFor} from '@testing-library/react';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import {KapaWidgetMount} from '../KapaWidgetMount';

vi.mock('next/image', () => ({
  default: ({src, alt}: {src: string; alt: string}) => (
    // eslint-disable-next-line @next/next/no-img-element
    <img src={src} alt={alt} />
  ),
}));

vi.mock('next/navigation', () => ({
  usePathname: () => '/plugins',
}));

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string) => key,
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    error: vi.fn(),
  },
}));

describe('KapaWidgetMount', () => {
  const originalEnvEnabled = process.env.NEXT_PUBLIC_KAPA_ENABLED;

  beforeEach(() => {
    document
      .querySelectorAll('#st-kapa-ai-widget-script, #st-kapa-ask-ai-trigger, #st-kapa-logo-fix')
      .forEach((el) => el.remove());
    delete (window as {Kapa?: unknown}).Kapa;
    delete process.env.NEXT_PUBLIC_KAPA_ENABLED;
  });

  afterEach(() => {
    if (originalEnvEnabled === undefined) {
      delete process.env.NEXT_PUBLIC_KAPA_ENABLED;
    } else {
      process.env.NEXT_PUBLIC_KAPA_ENABLED = originalEnvEnabled;
    }
  });

  it('hides entry and injects no external script by default on localhost', () => {
    render(<KapaWidgetMount />);

    expect(screen.queryByTestId('stx-ask-ai-fab')).toBeNull();
    expect(document.getElementById('st-kapa-ai-widget-script')).toBeNull();
  });

  it('hides entry and injects no external script when explicitly disabled', () => {
    process.env.NEXT_PUBLIC_KAPA_ENABLED = 'false';
    render(<KapaWidgetMount />);

    expect(screen.queryByTestId('stx-ask-ai-fab')).toBeNull();
    expect(document.getElementById('st-kapa-ai-widget-script')).toBeNull();
  });

  it('renders Ask AI entry when explicitly enabled on localhost', async () => {
    process.env.NEXT_PUBLIC_KAPA_ENABLED = 'true';
    (window as unknown as {Kapa: {open: () => void}}).Kapa = {open: vi.fn()};

    render(<KapaWidgetMount />);

    await waitFor(() => {
      expect(screen.getByTestId('stx-ask-ai-fab')).toBeInTheDocument();
    });
  });
});
