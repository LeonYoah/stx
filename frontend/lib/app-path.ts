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

export function normalizeAppBasePath(value?: string): string {
  const path = (value ?? '').trim().replace(/\/+$/, '');
  if (!path) {
    return '';
  }
  const segments = path.replace(/^\//, '').split('/');
  if (
    segments.some(
      (s) => !/^[a-zA-Z0-9._~-]+$/.test(s) || s === '.' || s === '..',
    )
  ) {
    throw new Error('Invalid NEXT_PUBLIC_BASE_PATH');
  }
  return `/${segments.join('/')}`;
}

export function getAppBasePath(): string {
  return normalizeAppBasePath(process.env.NEXT_PUBLIC_BASE_PATH);
}

function hasAppBasePath(path: string, base: string): boolean {
  return (
    base !== '' &&
    path.startsWith(base) &&
    /^(?:[/?#]|$)/.test(path.slice(base.length))
  );
}

export function withoutAppBasePath(path: string): string {
  const base = getAppBasePath();
  if (!hasAppBasePath(path, base)) {
    return path;
  }
  const suffix = path.slice(base.length);
  return suffix.startsWith('/') ? suffix : `/${suffix}`;
}

export function withAppBasePath(path: string): string {
  if (!path.startsWith('/') || path.startsWith('//')) {
    return path;
  }
  const base = getAppBasePath();
  return hasAppBasePath(path, base) ? path : `${base}${path}`;
}

export function loginDestination(redirect: string): string {
  const path = withoutAppBasePath(redirect);
  if (!path.startsWith('/') || /^\/[/\\]/.test(path) || /[\r\n\t]/.test(path)) {
    return withAppBasePath('/dashboard');
  }
  const url = new URL(path, 'http://localhost');
  if (url.pathname.startsWith('//')) {
    return withAppBasePath('/dashboard');
  }
  return withAppBasePath(url.pathname + url.search + url.hash);
}
