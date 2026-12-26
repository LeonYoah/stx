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

import {render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {
  HostEnvironmentSummary,
  inferredEnvironment,
} from '../HostEnvironment';

function renderWithIntl(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      {ui}
    </NextIntlClientProvider>,
  );
}

describe('HostEnvironmentSummary & inferredEnvironment', () => {
  it('warns when dev and prod hosts are mixed even when cluster environment is unset', () => {
    renderWithIntl(
      <HostEnvironmentSummary
        environment=''
        hosts={[
          {id: 1, name: 'dev-node', environment: 'dev'},
          {id: 2, name: 'prod-node', environment: 'production'},
        ]}
      />,
    );
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('dev-node');
    expect(alert).toHaveTextContent('prod-node');
  });

  it('normalizes prod aliases so prod host in production cluster emits no false warning', () => {
    renderWithIntl(
      <HostEnvironmentSummary
        environment='production'
        hosts={[{id: 1, name: 'prod-node', environment: 'prod'}]}
      />,
    );
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('warns when unset hosts are selected in a production cluster', () => {
    renderWithIntl(
      <HostEnvironmentSummary
        environment='prod'
        hosts={[
          {id: 1, name: 'prod-node', environment: 'prod'},
          {id: 2, name: 'unknown-node', environment: ''},
        ]}
      />,
    );
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('unknown-node');
  });

  it('normalizes aliases in inferredEnvironment', () => {
    expect(
      inferredEnvironment([
        {id: 1, name: 'a', environment: 'prod'},
        {id: 2, name: 'b', environment: 'production'},
      ]),
    ).toBe('prod');
    expect(
      inferredEnvironment([
        {id: 1, name: 'a', environment: 'dev'},
        {id: 2, name: 'b', environment: 'prod'},
      ]),
    ).toBe('');
  });
});
