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

import {getCurrentLocale} from '@/lib/i18n/config';
import {translateApiError} from '@/lib/i18n/api-error-text';

const MAX_ERROR_BLOB_BYTES = 1024 * 1024;
const BLOB_PREVIEW_BYTES = 64 * 1024;
const MAX_TEXT_ERROR_LENGTH = 300;
const ERROR_MESSAGE_KEYS = ['error_msg', 'error', 'message'] as const;

interface ParsedErrorPayload {
  message: string;
  data?: unknown;
  errorCode?: string;
  hasBackendMessage: boolean;
}

export interface ResponseLike {
  status: number;
  data?: unknown;
  headers?: unknown;
}

function readHeader(headers: unknown, headerName: string): string | undefined {
  if (!headers || typeof headers !== 'object') {
    return undefined;
  }
  const target = headerName.toLowerCase();
  if (
    'get' in headers &&
    typeof (headers as {get?: unknown}).get === 'function'
  ) {
    const value = (headers as {get: (name: string) => unknown}).get(headerName);
    if (typeof value === 'string' && value.trim() !== '') {
      return value.trim();
    }
  }
  for (const [key, value] of Object.entries(
    headers as Record<string, unknown>,
  )) {
    if (key.toLowerCase() !== target) {
      continue;
    }
    if (typeof value === 'string' && value.trim() !== '') {
      return value.trim();
    }
    if (Array.isArray(value)) {
      const first = value.find(
        (item) => typeof item === 'string' && item.trim() !== '',
      );
      if (typeof first === 'string') {
        return first.trim();
      }
    }
  }
  return undefined;
}

export function extractRequestId(headers: unknown): string | undefined {
  return readHeader(headers, 'x-request-id');
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function isBlobLike(value: unknown): value is Blob {
  if (typeof Blob !== 'undefined' && value instanceof Blob) {
    return true;
  }
  return (
    value !== null &&
    typeof value === 'object' &&
    typeof (value as Blob).text === 'function' &&
    typeof (value as Blob).size === 'number'
  );
}

async function readBlobText(blob: Blob): Promise<string> {
  if (blob.size === 0) {
    return '';
  }
  const target =
    blob.size > MAX_ERROR_BLOB_BYTES && typeof blob.slice === 'function'
      ? blob.slice(0, BLOB_PREVIEW_BYTES)
      : blob;
  try {
    if (typeof target.text === 'function') {
      return await target.text();
    }
    if (typeof FileReader !== 'undefined') {
      return await new Promise<string>((resolve) => {
        const reader = new FileReader();
        reader.onload = () =>
          resolve(typeof reader.result === 'string' ? reader.result : '');
        reader.onerror = () => resolve('');
        reader.readAsText(target);
      });
    }
  } catch {
    return '';
  }
  return '';
}

function isHtmlPayload(text: string, contentType?: string): boolean {
  const normalizedType = (contentType ?? '').toLowerCase();
  if (
    normalizedType.includes('text/html') ||
    normalizedType.includes('application/xhtml+xml')
  ) {
    return true;
  }
  const stripped = text.replace(/^(?:<!--[\s\S]*?-->\s*)*/, '').trim();
  return (
    /^(?:<!doctype\s+html\b|<\?xml\b|<(?:html|head|body)\b)/i.test(stripped) ||
    /<\/(?:html|head|body)>/i.test(stripped)
  );
}

function compactPlainText(text: string): string {
  const normalized = text.replace(/\s+/g, ' ').trim();
  if (!normalized || /\0/.test(normalized)) {
    return '';
  }
  return normalized.length > MAX_TEXT_ERROR_LENGTH
    ? `${normalized.slice(0, MAX_TEXT_ERROR_LENGTH)}...`
    : normalized;
}

function pickNonEmptyString(record: Record<string, unknown>): string {
  for (const key of ERROR_MESSAGE_KEYS) {
    const value = record[key];
    if (typeof value === 'string' && value.trim() !== '') {
      return value.trim();
    }
  }
  return '';
}

function parseObjectErrorPayload(
  record: Record<string, unknown>,
): ParsedErrorPayload {
  const message = pickNonEmptyString(record);
  const errorCode =
    typeof record.error_code === 'string' && record.error_code.trim() !== ''
      ? record.error_code.trim()
      : undefined;
  const data = 'data' in record ? record.data : undefined;
  return {
    message,
    data,
    errorCode,
    hasBackendMessage: message !== '',
  };
}

function parseTextErrorPayload(
  raw: string,
  contentType?: string,
): ParsedErrorPayload | null {
  const trimmed = raw.trim();
  if (!trimmed) {
    return null;
  }
  try {
    const parsed: unknown = JSON.parse(trimmed);
    if (isPlainRecord(parsed)) {
      return parseObjectErrorPayload(parsed);
    }
    if (typeof parsed === 'string') {
      if (isHtmlPayload(parsed, contentType)) {
        return null;
      }
      const compact = compactPlainText(parsed);
      return compact ? {message: compact, hasBackendMessage: true} : null;
    }
    return null;
  } catch {
    if (isHtmlPayload(trimmed, contentType)) {
      return null;
    }
    const compact = compactPlainText(trimmed);
    return compact ? {message: compact, hasBackendMessage: true} : null;
  }
}

function formatServerErrorMessage(requestId?: string): string {
  const baseMessage = translateApiError(
    'network.serverError',
    '服务器内部错误，请稍后重试',
  );
  if (!requestId) {
    return baseMessage;
  }
  if (getCurrentLocale() === 'en') {
    return `${baseMessage} (Request ID: ${requestId})`;
  }
  return `${baseMessage}（请求 ID: ${requestId}）`;
}

function attachErrorMeta(
  target: Error,
  meta: {
    status: number;
    data?: unknown;
    errorCode?: string;
    requestId?: string;
    isApiError?: boolean;
  },
): Error {
  if (meta.isApiError) {
    target.name = 'ApiError';
  }
  const extra: Record<string, unknown> = {
    status: meta.status,
  };
  if (meta.data !== undefined) {
    extra.data = meta.data;
  }
  if (meta.errorCode !== undefined) {
    extra.errorCode = meta.errorCode;
  }
  if (meta.requestId !== undefined) {
    extra.requestId = meta.requestId;
  }
  Object.assign(target, extra);
  return target;
}

export async function resolveApiResponseError(
  response: ResponseLike,
  fallbackMessage: string,
): Promise<Error> {
  const requestId = extractRequestId(response.headers);
  const contentType = readHeader(response.headers, 'content-type');

  let parsed: ParsedErrorPayload | null = null;
  if (isBlobLike(response.data)) {
    const raw = await readBlobText(response.data);
    parsed = parseTextErrorPayload(raw, contentType || response.data.type);
  } else if (typeof response.data === 'string') {
    parsed = parseTextErrorPayload(response.data, contentType);
  } else if (isPlainRecord(response.data)) {
    parsed = parseObjectErrorPayload(response.data);
  }

  if (parsed?.hasBackendMessage) {
    const apiError = new Error(
      translateApiError(parsed.errorCode, parsed.message),
    );
    return attachErrorMeta(apiError, {
      isApiError: true,
      status: response.status,
      data: parsed.data,
      errorCode: parsed.errorCode,
      requestId,
    });
  }

  let message = fallbackMessage;
  if (response.status === 403) {
    message = translateApiError('network.forbidden', '权限不足');
  } else if (response.status === 413) {
    message = translateApiError(
      'network.payloadTooLarge',
      '上传文件过大或被网关限制，请使用更小文件或改用服务器下载',
    );
  } else if (response.status >= 500) {
    message = formatServerErrorMessage(requestId);
  }

  return attachErrorMeta(new Error(message), {
    status: response.status,
    data: parsed?.data,
    errorCode: parsed?.errorCode,
    requestId,
  });
}
