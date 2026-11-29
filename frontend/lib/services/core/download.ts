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

import apiClient from './api-client';

export function parseDownloadFilename(disposition: string): string {
  if (!disposition) {
    return '';
  }
  const utf8Match = disposition.match(/filename\*\s*=\s*UTF-8''([^;]+)/i);
  if (utf8Match?.[1]) {
    try {
      return decodeURIComponent(utf8Match[1].trim()).replace(/[/\\]/g, '_');
    } catch {
      return utf8Match[1].trim().replace(/[/\\]/g, '_');
    }
  }
  const plainMatch = disposition.match(
    /filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;\s]+)/i,
  );
  const raw = plainMatch?.[1] || plainMatch?.[2] || '';
  return raw.trim().replace(/[/\\]/g, '_');
}

export async function downloadBlobFromEndpoint(
  endpoint: string,
  fallbackFilename: string,
  params?: Record<string, string | number>,
): Promise<string> {
  const response = await apiClient.get<Blob>(endpoint, {
    params,
    responseType: 'blob',
    timeout: 0,
    validateStatus: (status) =>
      (status >= 200 && status < 300) || status === 400 || status === 404,
  });
  if (response.status >= 400) {
    let message = '';
    if (response.data instanceof Blob) {
      try {
        const raw = await response.data.text();
        const parsed = JSON.parse(raw) as {error_msg?: string};
        message = parsed.error_msg || raw;
      } catch {
        message = '';
      }
    }
    throw new Error(message || `Download failed (${response.status})`);
  }
  const disposition =
    typeof response.headers?.['content-disposition'] === 'string'
      ? response.headers['content-disposition']
      : '';
  const filename = parseDownloadFilename(disposition) || fallbackFilename;
  const blob =
    response.data instanceof Blob
      ? response.data
      : new Blob([String(response.data ?? '')], {
          type: 'text/plain;charset=utf-8',
        });
  if (
    typeof document !== 'undefined' &&
    typeof URL !== 'undefined' &&
    typeof URL.createObjectURL === 'function'
  ) {
    const objectUrl = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = objectUrl;
    link.download = filename;
    link.style.display = 'none';
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
  }
  return filename;
}
