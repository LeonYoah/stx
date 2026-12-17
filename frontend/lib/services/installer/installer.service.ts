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

import apiClient from '../core/api-client';
import {downloadBlobFromEndpoint} from '../core/download';
import {createWebExecutionHeaders} from '../core/execution-headers';
import {localizeBackendText} from '@/lib/i18n/localize-text';
import {translateApiError} from '@/lib/i18n/api-error-text';
import type {
  AvailableVersions,
  PackageInfo,
  PrecheckRequest,
  PrecheckResult,
  InstallationRequest,
  InstallationStatus,
  ListPackagesResponse,
  GetPackageInfoResponse,
  UploadChunkResponse,
  DeletePackageResponse,
  PrecheckResponse,
  InstallResponse,
  DownloadTask,
  DownloadRequest,
  DownloadResponse,
  DownloadListResponse,
  MirrorSource,
  RuntimeStorageValidationRequest,
  RuntimeStorageValidationResponse,
  RuntimeStorageValidationResult,
  OfflineBundleInfo,
  OfflineBundleCreateRequest,
  OfflineBundleListResponse,
  OfflineBundleResponse,
} from './types';

const API_PREFIX = '';
const DEFAULT_UPLOAD_CHUNK_SIZE = 8 * 1024 * 1024;
const SOURCE_FETCH_TIMEOUT_MS = 10 * 60 * 1000;

export async function listPackages(): Promise<AvailableVersions> {
  const response = await apiClient.get<ListPackagesResponse>(
    `${API_PREFIX}/packages`,
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function getPackageInfo(version: string): Promise<PackageInfo> {
  const response = await apiClient.get<GetPackageInfoResponse>(
    `${API_PREFIX}/packages/${version}`,
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function uploadPackage(
  file: File,
  version: string,
  sourceFile?: File,
  onProgress?: (percent: number) => void,
): Promise<PackageInfo> {
  if (!file || file.size <= 0) {
    throw new Error(translateApiError('upload.fileEmpty', '上传文件不能为空'));
  }

  const totalSize = file.size;
  const totalChunks = Math.ceil(totalSize / DEFAULT_UPLOAD_CHUNK_SIZE);
  const uploadID = createChunkUploadID(version);
  let finalPackage: PackageInfo | null = null;

  onProgress?.(0);

  for (let chunkIndex = 0; chunkIndex < totalChunks; chunkIndex += 1) {
    const start = chunkIndex * DEFAULT_UPLOAD_CHUNK_SIZE;
    const end = Math.min(start + DEFAULT_UPLOAD_CHUNK_SIZE, totalSize);
    const chunkBlob = file.slice(start, end);

    const formData = new FormData();
    formData.append('file', chunkBlob, file.name);
    formData.append('version', version);
    formData.append('upload_id', uploadID);
    formData.append('chunk_index', String(chunkIndex));
    formData.append('total_chunks', String(totalChunks));
    formData.append('total_size', String(totalSize));
    formData.append('file_name', file.name);

    const response = await apiClient.post<UploadChunkResponse>(
      `${API_PREFIX}/packages/upload/chunk`,
      formData,
      {
        headers: {
          'Content-Type': 'multipart/form-data',
          ...createWebExecutionHeaders('package-upload-chunk', {
            idempotencyKey: `web-package-upload-${uploadID}-${chunkIndex}`,
          }).headers,
        },
        timeout: 0,
      },
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    const result = response.data.data;
    if (!result) {
      throw new Error(translateApiError('upload.chunkEmpty', '分片上传返回为空'));
    }

    const isLastChunk = chunkIndex === totalChunks - 1;
    if (isLastChunk && result.completed && result.package) {
      finalPackage = result.package;
      onProgress?.(100);
      continue;
    }

    const percent = Math.floor(((chunkIndex + 1) / totalChunks) * 100);
    onProgress?.(Math.min(99, percent));
  }

  if (!finalPackage) {
    throw new Error(translateApiError('upload.chunkIncomplete', '分片上传未完成，请重试'));
  }

  if (sourceFile) {
    finalPackage = await uploadSourcePackage(version, sourceFile);
  }

  return finalPackage;
}

function createChunkUploadID(version: string): string {
  const sanitizedVersion = version.replace(/[^0-9A-Za-z_-]/g, '_');
  const randomPart = Math.random().toString(36).slice(2, 10);
  return `upload_${Date.now()}_${sanitizedVersion}_${randomPart}`.slice(0, 120);
}

export async function deletePackage(version: string): Promise<void> {
  const {headers} = createWebExecutionHeaders('package-delete');
  const response = await apiClient.delete<DeletePackageResponse>(
    `${API_PREFIX}/packages/${version}`,
    {
      headers,
    },
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
}

export async function uploadSourcePackage(
  version: string,
  sourceFile: File,
): Promise<PackageInfo> {
  const formData = new FormData();
  formData.append('source_file', sourceFile, sourceFile.name);
  const {headers} = createWebExecutionHeaders('package-source-upload');
  const response = await apiClient.post<GetPackageInfoResponse>(
    `${API_PREFIX}/packages/${version}/source/upload`,
    formData,
    {
      headers: {
        'Content-Type': 'multipart/form-data',
        ...headers,
      },
      timeout: 0,
    },
  );
  if (response.data.error_msg || !response.data.data) {
    throw new Error(
      response.data.error_msg ||
        translateApiError('upload.sourceEmpty', '源码包上传返回为空'),
    );
  }
  return response.data.data;
}

export async function fetchSourcePackage(
  version: string,
  mirror: MirrorSource = 'apache',
): Promise<PackageInfo> {
  const {headers} = createWebExecutionHeaders('package-source-fetch');
  const response = await apiClient.post<GetPackageInfoResponse>(
    `${API_PREFIX}/packages/${version}/source/fetch`,
    {mirror},
    {headers, timeout: SOURCE_FETCH_TIMEOUT_MS},
  );
  if (response.data.error_msg || !response.data.data) {
    throw new Error(
      response.data.error_msg ||
        translateApiError('upload.sourceFetchEmpty', '源码包下载返回为空'),
    );
  }
  return response.data.data;
}

export async function downloadSourcePackage(version: string): Promise<void> {
  await downloadBlobFromEndpoint(
    `${API_PREFIX}/packages/${version}/source/download`,
    `apache-seatunnel-${version}-src.tar.gz`,
  );
}

export async function listOfflineBundles(): Promise<OfflineBundleInfo[]> {
  const response = await apiClient.get<OfflineBundleListResponse>(
    `${API_PREFIX}/packages/offline-bundles`,
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data ?? [];
}

export async function createOfflineBundle(
  request: OfflineBundleCreateRequest,
): Promise<OfflineBundleInfo> {
  const response = await apiClient.post<OfflineBundleResponse>(
    `${API_PREFIX}/packages/offline-bundles`,
    request,
    {timeout: 0},
  );
  if (response.data.error_msg || !response.data.data) {
    throw new Error(response.data.error_msg || 'create offline bundle failed');
  }
  return response.data.data;
}

export async function downloadOfflineBundle(
  fileName: string,
): Promise<void> {
  const name = fileName.replace(/\.tar\.gz$/i, '');
  const baseURL = apiClient.defaults.baseURL ?? '/api/v1';
  const normalizedBaseURL = baseURL.endsWith('/')
    ? baseURL.slice(0, -1)
    : baseURL;
  const anchor = document.createElement('a');
  anchor.href = `${normalizedBaseURL}/packages/offline-bundles/${encodeURIComponent(fileName)}/download`;
  anchor.download = fileName.endsWith('.tar.gz')
    ? fileName
    : `stx-seatunnel-offline-${name}.tar.gz`;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
}

export async function importLocalOfflineBundle(fileName: string): Promise<OfflineBundleInfo> {
  const response = await apiClient.post<OfflineBundleResponse>(
    `${API_PREFIX}/packages/offline-bundles/import-local`,
    {file_name: fileName},
    {timeout: 0},
  );
  if (response.data.error_msg || !response.data.data) {
    throw new Error(response.data.error_msg || 'import local offline bundle failed');
  }
  return response.data.data;
}

export async function importOfflineBundle(file: File): Promise<OfflineBundleInfo> {
  const form = new FormData();
  form.append('file', file);
  const response = await apiClient.post<OfflineBundleResponse>(
    `${API_PREFIX}/packages/offline-bundles/import`,
    form,
    {
      headers: {'Content-Type': 'multipart/form-data'},
      timeout: 0,
    },
  );
  if (response.data.error_msg || !response.data.data) {
    throw new Error(response.data.error_msg || 'import offline bundle failed');
  }
  return response.data.data;
}

export async function listJavaRuntimes(
  hostId: number | string,
): Promise<import('./types').JavaRuntimeCandidate[]> {
  const response = await apiClient.get<{
    error_msg?: string;
    data?: import('./types').JavaRuntimeCandidate[];
  }>(`${API_PREFIX}/hosts/${hostId}/java-runtimes`);
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data || [];
}

export async function runPrecheck(
  hostId: number | string,
  options?: PrecheckRequest,
): Promise<PrecheckResult> {
  const response = await apiClient.post<PrecheckResponse>(
    `${API_PREFIX}/hosts/${hostId}/precheck`,
    options || {},
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function validateRuntimeStorage(
  request: RuntimeStorageValidationRequest,
): Promise<RuntimeStorageValidationResult> {
  const response = await apiClient.post<RuntimeStorageValidationResponse>(
    `${API_PREFIX}/installer/runtime-storage/validate`,
    request,
  );
  if (response.data.error_msg) {
    throw new Error(localizeBackendText(response.data.error_msg));
  }
  const result = response.data.data!;
  return {
    ...result,
    warning: localizeBackendText(result.warning),
    hosts: Array.isArray(result.hosts)
      ? result.hosts.map((host) => ({
          ...host,
          message: localizeBackendText(host.message),
        }))
      : [],
  };
}

export async function startInstallation(
  hostId: number | string,
  request: Omit<InstallationRequest, 'host_id'>,
): Promise<InstallationStatus> {
  const response = await apiClient.post<InstallResponse>(
    `${API_PREFIX}/hosts/${hostId}/install`,
    request,
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function getInstallationStatus(
  hostId: number | string,
): Promise<InstallationStatus> {
  const response = await apiClient.get<InstallResponse>(
    `${API_PREFIX}/hosts/${hostId}/install/status`,
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function retryStep(
  hostId: number | string,
  step: string,
): Promise<InstallationStatus> {
  const response = await apiClient.post<InstallResponse>(
    `${API_PREFIX}/hosts/${hostId}/install/retry`,
    {step},
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function cancelInstallation(
  hostId: number | string,
): Promise<InstallationStatus> {
  const response = await apiClient.post<InstallResponse>(
    `${API_PREFIX}/hosts/${hostId}/install/cancel`,
    {},
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function startDownload(
  version: string,
  mirror?: MirrorSource,
  withSource = true,
  idempotencyKey = `web-download-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`,
): Promise<DownloadTask> {
  const request: DownloadRequest = {version, mirror, with_source: withSource};
  const {headers} = createWebExecutionHeaders('package-download-start', {
    idempotencyKey,
  });
  const response = await apiClient.post<DownloadResponse>(
    `${API_PREFIX}/packages/download`,
    request,
    {headers},
  );
  if (response.data.error_msg && !response.data.data) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function getDownloadStatus(
  version: string,
): Promise<DownloadTask> {
  const response = await apiClient.get<DownloadResponse>(
    `${API_PREFIX}/packages/download/${version}`,
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function cancelDownload(version: string): Promise<DownloadTask> {
  const {headers} = createWebExecutionHeaders('package-download-cancel');
  const response = await apiClient.post<DownloadResponse>(
    `${API_PREFIX}/packages/download/${version}/cancel`,
    {},
    {headers},
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data!;
}

export async function listDownloads(): Promise<DownloadTask[]> {
  const response = await apiClient.get<DownloadListResponse>(
    `${API_PREFIX}/packages/downloads`,
  );
  if (response.data.error_msg) {
    throw new Error(response.data.error_msg);
  }
  return response.data.data || [];
}

interface RefreshVersionsResponse {
  error_msg?: string;
  data: string[];
}

export async function refreshVersions(): Promise<{
  versions: string[];
  warning?: string;
}> {
  const response = await apiClient.post<RefreshVersionsResponse>(
    `${API_PREFIX}/packages/versions/refresh`,
    {},
  );
  return {
    versions: response.data.data || [],
    warning: response.data.error_msg,
  };
}

export const installerService = {
  listPackages,
  getPackageInfo,
  uploadPackage,
  deletePackage,
  uploadSourcePackage,
  fetchSourcePackage,
  downloadSourcePackage,
  listOfflineBundles,
  createOfflineBundle,
  downloadOfflineBundle,
  importOfflineBundle,
  importLocalOfflineBundle,
  startDownload,
  getDownloadStatus,
  cancelDownload,
  listDownloads,
  refreshVersions,
  listJavaRuntimes,
  runPrecheck,
  validateRuntimeStorage,
  startInstallation,
  getInstallationStatus,
  retryStep,
  cancelInstallation,
};
