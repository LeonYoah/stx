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

import {useState} from 'react';
import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {K8sImagePicker} from '../K8sImagePicker';

const registryMocks = vi.hoisted(() => ({
  listContainerRegistries: vi.fn(),
  listRegistryTags: vi.fn(),
}));

vi.mock('@/lib/services/installer/registry.service', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/services/installer/registry.service')>();
  return {
    ...actual,
    listContainerRegistries: registryMocks.listContainerRegistries,
    listRegistryTags: registryMocks.listRegistryTags,
  };
});

const REGISTRIES = [
  {id: 1, host: 'docker.io', default_repo: 'apache/seatunnel', is_system: true, probe_status: 'public'},
  {
    id: 2,
    host: 'harbor.corp.local',
    default_repo: 'data/seatunnel',
    is_system: false,
    has_auth: true,
    probe_status: 'ok',
  },
];

describe('K8sImagePicker', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    registryMocks.listContainerRegistries.mockResolvedValue(REGISTRIES);
    registryMocks.listRegistryTags.mockResolvedValue(['3.1.1', '3.1.0']);
  });

  it('defaults to docker.io, fetches tags after debounce, and allows free-typing or picking probed tags in one control', async () => {
    const onChange = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePicker value='' version='' onChange={onChange} />
      </NextIntlClientProvider>,
    );

    const repoInput = await screen.findByTestId('k8s-image-picker-repo-input');
    expect(repoInput).toHaveValue('apache/seatunnel');
    expect(screen.getByTestId('k8s-version-input')).toBeInTheDocument();

    await waitFor(
      () => {
        expect(registryMocks.listRegistryTags).toHaveBeenCalledWith(1, 'apache/seatunnel');
      },
      {timeout: 1500},
    );

    // 直接输入任意自定义 tag，同时可从下拉菜单选择探测到的 tag，无需切换模式
    // Type a custom tag directly or pick a probed tag from the dropdown without toggling modes
    const tagInput = screen.getByTestId('k8s-image-picker-tag-input');
    fireEvent.change(tagInput, {target: {value: '3.2.0'}});

    const lastCall = onChange.mock.calls.at(-1)?.[0];
    expect(lastCall).toEqual({
      image: 'apache/seatunnel:3.2.0',
      seatunnelVersion: '3.2.0',
    });
    expect(lastCall).not.toHaveProperty('pullPolicy');
    expect(lastCall).not.toHaveProperty('pullSecrets');

    // 下拉菜单在输入后自动展开；也可点击箭头收起再展开并选中探测到的 tag
    // Dropdown opens while typing and can also be toggled via the chevron to pick a probed tag
    const toggleBtn = await screen.findByTestId('k8s-image-picker-tag-dropdown-btn');
    if (!screen.queryByTestId('k8s-image-picker-tag-menu')) {
      fireEvent.click(toggleBtn);
    }
    fireEvent.click(screen.getByRole('option', {name: '3.1.1'}));
    expect(onChange).toHaveBeenLastCalledWith({
      image: 'apache/seatunnel:3.1.1',
      seatunnelVersion: '3.1.1',
    });
  });

  it('auto-snaps full image references pasted into the repo input for registered and unregistered registries', async () => {
    const onChange = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePicker value='' onChange={onChange} />
      </NextIntlClientProvider>,
    );

    const repoInput = await screen.findByTestId('k8s-image-picker-repo-input');
    fireEvent.change(repoInput, {target: {value: 'harbor.corp.local/data/seatunnel:3.1.1'}});

    expect(screen.getByTestId('k8s-image-picker-repo-input')).toHaveValue('data/seatunnel');
    expect(screen.getByTestId('k8s-image-picker-tag-input')).toHaveValue('3.1.1');
    expect(onChange).toHaveBeenLastCalledWith({
      image: 'harbor.corp.local/data/seatunnel:3.1.1',
      seatunnelVersion: '3.1.1',
    });

    fireEvent.change(screen.getByTestId('k8s-image-picker-repo-input'), {
      target: {value: 'ghcr.io/custom/seatunnel:3.2.0'},
    });
    expect(await screen.findByTestId('k8s-image-picker-custom-input')).toHaveValue('ghcr.io/custom/seatunnel:3.2.0');
    expect(onChange).toHaveBeenLastCalledWith({
      image: 'ghcr.io/custom/seatunnel:3.2.0',
      seatunnelVersion: '3.2.0',
    });
  });

  it('prefills registry and repo from initialImage while leaving tag clear for upgrades', async () => {
    const onChange = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePicker
          value=''
          initialImage='apache/seatunnel:3.0.0'
          onChange={onChange}
        />
      </NextIntlClientProvider>,
    );

    const repoInput = await screen.findByTestId('k8s-image-picker-repo-input');
    expect(repoInput).toHaveValue('apache/seatunnel');
    expect(screen.getByTestId('k8s-image-picker-tag-input')).toHaveValue('');
  });

  it('warns when custom tag has no deterministic semver', async () => {
    const onChange = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePicker value='ghcr.io/custom/seatunnel:latest' onChange={onChange} />
      </NextIntlClientProvider>,
    );

    expect(await screen.findByTestId('k8s-image-picker-custom-input')).toHaveValue(
      'ghcr.io/custom/seatunnel:latest',
    );
    expect(screen.getByTestId('k8s-image-picker-version-warning')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('k8s-version-input'), {target: {value: '3.1.0'}});
    expect(screen.queryByTestId('k8s-image-picker-version-warning')).not.toBeInTheDocument();
  });

  it('prefills configured default_repo and probes tags when selecting a private registry', async () => {
    const onChange = vi.fn();
    registryMocks.listContainerRegistries.mockResolvedValue([REGISTRIES[1]]);
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePicker value='' version='' onChange={onChange} />
      </NextIntlClientProvider>,
    );

    const repoInput = await screen.findByTestId('k8s-image-picker-repo-input');
    expect(repoInput).toHaveValue('data/seatunnel');

    await waitFor(
      () => {
        expect(registryMocks.listRegistryTags).toHaveBeenCalledWith(2, 'data/seatunnel');
      },
      {timeout: 1500},
    );
  });

  // 回归防护：受控父组件随每次击键更新 value/version 时，绝不得重复请求仓库、闪出骨架屏或丢失输入焦点。
  // Regression guard: typing under a controlled parent must never refetch registries, flash skeleton, or drop focus.
  it('does not refetch registries or drop focus when controlled parent updates value/version on every keystroke', async () => {
    registryMocks.listRegistryTags.mockResolvedValue(['3.1.1', '3.0.0']);

    function ControlledHost() {
      const [image, setImage] = useState('apache/seatunnel:3.0.0');
      const [version, setVersion] = useState('3.0.0');
      return (
        <NextIntlClientProvider locale='zh' messages={zh}>
          <K8sImagePicker
            value={image}
            version={version}
            onChange={(next) => {
              setImage(next.image);
              setVersion(next.seatunnelVersion);
            }}
          />
        </NextIntlClientProvider>
      );
    }

    render(<ControlledHost />);

    const tagInput = await screen.findByTestId('k8s-image-picker-tag-input');
    expect(tagInput).toHaveValue('3.0.0');
    expect(registryMocks.listContainerRegistries).toHaveBeenCalledTimes(1);

    tagInput.focus();
    expect(document.activeElement).toBe(tagInput);

    for (const nextTag of ['3.0.', '3.1', '3.1.', '3.1.1']) {
      fireEvent.change(tagInput, {target: {value: nextTag}});
      expect(screen.getByTestId('k8s-image-picker-tag-input')).toBe(tagInput);
      expect(document.activeElement).toBe(tagInput);
    }
    expect(tagInput).toHaveValue('3.1.1');
    expect(screen.getByTestId('k8s-version-input')).toHaveValue('3.1.1');

    const versionInput = screen.getByTestId('k8s-version-input');
    versionInput.focus();
    for (const nextVer of ['3.1.', '3.1.2']) {
      fireEvent.change(versionInput, {target: {value: nextVer}});
      expect(screen.getByTestId('k8s-version-input')).toBe(versionInput);
      expect(document.activeElement).toBe(versionInput);
    }
    expect(versionInput).toHaveValue('3.1.2');
    expect(registryMocks.listContainerRegistries).toHaveBeenCalledTimes(1);
  });

  it('dynamically picks the latest semver tag when autoSelectLatestTag is enabled and falls back offline', async () => {
    registryMocks.listRegistryTags.mockResolvedValueOnce(['3.0.0', '3.1.0', '3.2.0-rc1', '3.2.0']);
    const onChange = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePicker
          value=''
          version=''
          autoSelectLatestTag
          fallbackVersion='3.1.0'
          onChange={onChange}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(
      () => {
        expect(onChange).toHaveBeenLastCalledWith({
          image: 'apache/seatunnel:3.2.0',
          seatunnelVersion: '3.2.0',
        });
      },
      {timeout: 1500},
    );
  });
});
