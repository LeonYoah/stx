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

import {withAppBasePath, withoutAppBasePath} from '@/lib/app-path';
import axios, {AxiosError, AxiosResponse} from 'axios';
import {ApiError, ApiResponse} from './types';
import {getCurrentLocale} from '@/lib/i18n/config';
import {translateApiError} from '@/lib/i18n/api-error-text';
import {resolveApiResponseError} from './api-error';

const apiClient = axios.create({
  baseURL: withAppBasePath('/api/v1'),
  timeout: 60000,
  withCredentials: true,
  headers: {
    'Content-Type': 'application/json',
  },
});

export function applyRequestLocale(config: {
  headers?: Record<string, unknown>;
}): void {
  const headers = (config.headers ??= {});
  if (headers['Accept-Language'] == null) {
    headers['Accept-Language'] = getCurrentLocale();
  }
}

apiClient.interceptors.request.use(
  (config) => {
    config.withCredentials = true;
    applyRequestLocale(config);
    return config;
  },
  (error) => Promise.reject(error),
);

function redirectToLogin(currentPath: string): Promise<never> {
  if (
    typeof window !== 'undefined' &&
    !currentPath.startsWith('/login') &&
    !currentPath.startsWith('/callback')
  ) {
    const redirect =
      currentPath === '/' || currentPath === ''
        ? '/login'
        : `/login?redirect=${encodeURIComponent(currentPath)}`;
    window.location.href = withAppBasePath(redirect);
  }

  return new Promise<never>(() => {});
}

apiClient.interceptors.response.use(
  (response: AxiosResponse<ApiResponse>) => response,
  async (error: AxiosError<ApiError | Blob | string>) => {
    const isPublicRequest =
      error.config?.url === '/version' ||
      error.config?.url?.includes('/auth/login');
    if (error.response?.status === 401 && !isPublicRequest) {
      const currentPath =
        typeof window !== 'undefined'
          ? withoutAppBasePath(window.location.pathname) +
            (window.location.search ?? '') +
            (window.location.hash ?? '')
          : '/';
      return redirectToLogin(currentPath);
    }

    if (error.code === 'ECONNABORTED') {
      return Promise.reject(
        new Error(translateApiError('network.timeout', '网络请求失败')),
      );
    }

    if (error.response) {
      const rejectedError = await resolveApiResponseError(
        error.response,
        error.message || translateApiError('network.failed', '网络请求失败'),
      );
      return Promise.reject(rejectedError);
    }

    return Promise.reject(
      new Error(
        error.message || translateApiError('network.failed', '网络请求失败'),
      ),
    );
  },
);

export default apiClient;
