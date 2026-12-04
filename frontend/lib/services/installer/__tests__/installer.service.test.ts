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

import {afterEach, describe, expect, it, vi} from 'vitest';
import apiClient from '../../core/api-client';
import {
  cancelDownload,
  createOfflineBundle,
  deletePackage,
  downloadOfflineBundle,
  downloadSourcePackage,
  fetchSourcePackage,
  importOfflineBundle,
  uploadPackage,
  uploadSourcePackage,
} from '../installer.service';
import type {DownloadTask, OfflineBundleInfo, PackageInfo} from '../types';

const packageInfo: PackageInfo = {
  version: '2.3.13',
  file_name: 'apache-seatunnel-2.3.13-bin.tar.gz',
  file_size: 1024,
  download_urls: {
    apache: '',
    aliyun: '',
    huaweicloud: '',
  },
  is_local: true,
  has_source: true,
  source_download_urls: {
    apache: '',
    aliyun: '',
    huaweicloud: '',
  },
};

const downloadTask: DownloadTask = {
  id: 'download-1',
  version: '2.3.13',
  mirror: 'apache',
  download_url: '',
  status: 'cancelled',
  progress: 10,
  downloaded_bytes: 100,
  total_bytes: 1000,
  speed: 0,
  start_time: '2026-09-20T00:00:00Z',
  source_requested: true,
};

const offlineBundleInfo: OfflineBundleInfo = {
  name: 'stx-seatunnel-offline-3.1.0',
  file_name: 'stx-seatunnel-offline-3.1.0.tar.gz',
  seatunnel_version: '3.1.0',
  file_size: 1024,
  created_at: '2026-11-27T00:00:00Z',
  include_plugins: true,
  plugin_count: 1,
  download_path: '/api/v1/packages/offline-bundles/stx-seatunnel-offline-3.1.0.tar.gz/download',
};

function expectR1Headers(headers: unknown): void {
  expect(headers).toEqual(
    expect.objectContaining({
      'Idempotency-Key': expect.stringMatching(/^web-/),
      'X-STX-Confirm': 'true',
    }),
  );
}

describe('installer service shared execution headers', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('联网补充源码时发送幂等键和显式确认', async () => {
    const post = vi.spyOn(apiClient, 'post').mockResolvedValue({
      data: {error_msg: '', data: packageInfo},
    });

    await expect(fetchSourcePackage('2.3.13', 'apache')).resolves.toEqual(
      packageInfo,
    );

    const [, payload, config] = post.mock.calls[0];
    expect(payload).toEqual({mirror: 'apache'});
    expectR1Headers(config?.headers);
    expect(config?.timeout).toBe(10 * 60 * 1000);
  });

  it('上传源码和取消下载时发送公共执行请求头', async () => {
    const post = vi
      .spyOn(apiClient, 'post')
      .mockResolvedValueOnce({data: {error_msg: '', data: packageInfo}})
      .mockResolvedValueOnce({data: {error_msg: '', data: downloadTask}});

    await uploadSourcePackage(
      '2.3.13',
      new File(['source'], 'apache-seatunnel-2.3.13-src.tar.gz'),
    );
    await cancelDownload('2.3.13');

    expectR1Headers(post.mock.calls[0][2]?.headers);
    expect(post.mock.calls[0][2]?.headers).toEqual(
      expect.objectContaining({'Content-Type': 'multipart/form-data'}),
    );
    expectR1Headers(post.mock.calls[1][2]?.headers);
  });

  it('删除安装包时发送公共执行请求头', async () => {
    const remove = vi.spyOn(apiClient, 'delete').mockResolvedValue({
      data: {error_msg: '', data: null},
    });

    await deletePackage('2.3.13');

    expectR1Headers(remove.mock.calls[0][1]?.headers);
  });

  it('每个上传分片使用稳定且互不相同的幂等键', async () => {
    const post = vi
      .spyOn(apiClient, 'post')
      .mockResolvedValueOnce({
        data: {
          error_msg: '',
          data: {
            completed: false,
            received_chunks: 1,
            total_chunks: 2,
          },
        },
      })
      .mockResolvedValueOnce({
        data: {
          error_msg: '',
          data: {
            completed: true,
            received_chunks: 2,
            total_chunks: 2,
            package: packageInfo,
          },
        },
      });
    const content = new Uint8Array(8 * 1024 * 1024 + 1);

    await uploadPackage(
      new File([content], 'apache-seatunnel-2.3.13-bin.tar.gz'),
      '2.3.13',
    );

    const firstHeaders = post.mock.calls[0][2]?.headers as Record<
      string,
      string
    >;
    const secondHeaders = post.mock.calls[1][2]?.headers as Record<
      string,
      string
    >;
    expectR1Headers(firstHeaders);
    expectR1Headers(secondHeaders);
    expect(firstHeaders['Idempotency-Key']).toMatch(/-0$/);
    expect(secondHeaders['Idempotency-Key']).toMatch(/-1$/);
    expect(firstHeaders['Idempotency-Key']).not.toBe(
      secondHeaders['Idempotency-Key'],
    );
  });

  it('创建离线资产包时禁用默认请求超时', async () => {
    const post = vi.spyOn(apiClient, 'post').mockResolvedValue({
      data: {error_msg: '', data: offlineBundleInfo},
    });

    await expect(
      createOfflineBundle({version: '3.1.0', include_plugins: true}),
    ).resolves.toEqual(offlineBundleInfo);

    expect(post.mock.calls[0][2]?.timeout).toBe(0);
  });

  it('导入离线资产包时禁用默认请求超时', async () => {
    const post = vi.spyOn(apiClient, 'post').mockResolvedValue({
      data: {error_msg: '', data: offlineBundleInfo},
    });

    await expect(
      importOfflineBundle(
        new File(['bundle'], 'stx-seatunnel-offline-3.1.0.tar.gz'),
      ),
    ).resolves.toEqual(offlineBundleInfo);

    expect(post.mock.calls[0][2]?.timeout).toBe(0);
  });

  it('下载离线资产包走浏览器原生下载而不是 axios blob', async () => {
    const get = vi.spyOn(apiClient, 'get');
    let clickedHref = '';
    let clickedDownload = '';
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(
      function click(this: HTMLAnchorElement) {
        clickedHref = this.href;
        clickedDownload = this.download;
      },
    );

    await downloadOfflineBundle('stx-seatunnel-offline-3.1.0.tar.gz');

    expect(get).not.toHaveBeenCalled();
    expect(clickedHref).toContain(
      '/api/v1/packages/offline-bundles/stx-seatunnel-offline-3.1.0.tar.gz/download',
    );
    expect(clickedDownload).toBe('stx-seatunnel-offline-3.1.0.tar.gz');
    expect(document.querySelector('a')).toBeNull();
  });

  it('下载源码包复用流式解包并在服务端报错时透出 error_msg', async () => {
    const createObjectURL = vi.fn().mockReturnValue('blob:source-url');
    const revokeObjectURL = vi.fn();
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: createObjectURL,
    });
    Object.defineProperty(URL, 'revokeObjectURL', {
      configurable: true,
      writable: true,
      value: revokeObjectURL,
    });
    const clickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => {});

    const get = vi
      .spyOn(apiClient, 'get')
      .mockResolvedValueOnce({
        status: 200,
        headers: {
          'content-disposition':
            'attachment; filename="apache-seatunnel-2.3.13-src.tar.gz"',
        },
        data: new Blob(['source-bytes']),
      } as never)
      .mockResolvedValueOnce({
        status: 404,
        headers: {'x-request-id': 'req-src-404'},
        data: new Blob([JSON.stringify({error_msg: '源码包不存在'})], {
          type: 'application/json',
        }),
      } as never);

    await downloadSourcePackage('2.3.13');
    expect(get).toHaveBeenCalledWith('/packages/2.3.13/source/download', {
      params: undefined,
      responseType: 'blob',
      timeout: 0,
    });
    expect(clickSpy).toHaveBeenCalledTimes(1);

    await expect(downloadSourcePackage('2.3.13')).rejects.toMatchObject({
      message: '源码包不存在',
      status: 404,
      requestId: 'req-src-404',
    });
  });
});
