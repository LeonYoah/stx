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

import {expect, test as base} from '@playwright/test';
import type {
  APIRequestContext,
  BrowserContext,
  Page,
  Route,
  WebSocketRoute,
} from '@playwright/test';

export type {APIRequestContext, Page};

export type OfflineBlockedRequest = {
  resourceType: string;
  url: string;
};

export function formatBlockedRequests(requests: readonly OfflineBlockedRequest[]): string {
  return requests.map(({resourceType, url}) => `${resourceType} ${url}`).join('\n');
}

const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '::1']);
const LOCAL_PROTOCOLS = new Set(['data:', 'blob:', 'about:']);
const NETWORK_PROTOCOLS = new Set(['http:', 'https:', 'ws:', 'wss:']);

function normalizedPort(url: URL): string {
  if (url.port) {
    return url.port;
  }
  return url.protocol === 'https:' || url.protocol === 'wss:' ? '443' : '80';
}

function isLoopback(url: URL): boolean {
  return LOOPBACK_HOSTS.has(url.hostname.toLowerCase().replace(/^\[|\]$/g, ''));
}

function isSameOrigin(url: URL, sameOrigin: URL | undefined): boolean {
  if (!sameOrigin) {
    return false;
  }
  return (
    url.hostname.toLowerCase() === sameOrigin.hostname.toLowerCase() &&
    normalizedPort(url) === normalizedPort(sameOrigin) &&
    (url.protocol === sameOrigin.protocol ||
      (url.protocol === 'ws:' && sameOrigin.protocol === 'http:') ||
      (url.protocol === 'wss:' && sameOrigin.protocol === 'https:'))
  );
}

function exactHostAllowed(hostname: string, allowlist: Set<string>): boolean {
  return allowlist.has(hostname.toLowerCase().replace(/^\[|\]$/g, ''));
}

export function classifyOfflineUrl(
  rawUrl: string,
  sameOrigin: string | undefined,
  tags: readonly string[] = [],
  allowedHosts: readonly string[] = [],
): 'allow' | 'block' | 'observe' {
  let url: URL;
  try {
    url = new URL(rawUrl);
  } catch {
    return 'block';
  }
  if (LOCAL_PROTOCOLS.has(url.protocol)) {
    return 'allow';
  }
  if (!NETWORK_PROTOCOLS.has(url.protocol)) {
    return 'observe';
  }
  let origin: URL | undefined;
  if (sameOrigin) {
    try {
      origin = new URL(sameOrigin);
    } catch {
      origin = undefined;
    }
  }
  if (isLoopback(url) || isSameOrigin(url, origin)) {
    return 'allow';
  }
  const allowlist = new Set(allowedHosts.map((host) => host.trim().toLowerCase()));
  if (
    tags.includes('@allow-external-network') &&
    exactHostAllowed(url.hostname, allowlist)
  ) {
    return 'allow';
  }
  return 'block';
}

function allowlistFromEnvironment(): string[] {
  return (process.env.E2E_ALLOW_EXTERNAL_HOSTS ?? '')
    .split(',')
    .map((host) => host.trim())
    .filter(Boolean);
}

function baseOrigin(
  context: BrowserContext,
  testInfo: {project: {use: {baseURL?: string}}},
): string | undefined {
  const configured = testInfo.project.use.baseURL;
  if (configured) {
    return new URL(configured).origin;
  }
  const pageUrl = context
    .pages()
    .find((page) => page.url() && page.url() !== 'about:blank')
    ?.url();
  return pageUrl ? new URL(pageUrl).origin : undefined;
}

function shouldBlock(
  rawUrl: string,
  sameOrigin: string | undefined,
  testInfo: {tags: readonly string[]},
): boolean {
  return (
    classifyOfflineUrl(
      rawUrl,
      sameOrigin,
      testInfo.tags,
      allowlistFromEnvironment(),
    ) === 'block'
  );
}

async function guardRoute(
  route: Route,
  blockedRequests: OfflineBlockedRequest[],
  sameOrigin: string | undefined,
  testInfo: {tags: readonly string[]},
): Promise<void> {
  if (shouldBlock(route.request().url(), sameOrigin, testInfo)) {
    blockedRequests.push({
      resourceType: route.request().resourceType(),
      url: route.request().url(),
    });
    await route.abort('blockedbyclient');
    return;
  }
  await route.continue();
}

async function guardWebSocket(
  socket: WebSocketRoute,
  blockedRequests: OfflineBlockedRequest[],
  sameOrigin: string | undefined,
  testInfo: {tags: readonly string[]},
): Promise<void> {
  if (shouldBlock(socket.url(), sameOrigin, testInfo)) {
    blockedRequests.push({resourceType: 'websocket', url: socket.url()});
    await socket.close();
    return;
  }
  await socket.connectToServer();
}

type OfflineFixtures = {
  offlineGuardContext: void;
};

export const test = base.extend<OfflineFixtures>({
  offlineGuardContext: [
    async ({context}, use, testInfo) => {
      const blockedRequests: OfflineBlockedRequest[] = [];
      const sameOrigin = baseOrigin(context, testInfo);
      await context.route('**/*', (route) =>
        guardRoute(route, blockedRequests, sameOrigin, testInfo),
      );
      await context.routeWebSocket('**/*', (socket) =>
        guardWebSocket(socket, blockedRequests, sameOrigin, testInfo),
      );
      try {
        await use();
      } finally {
        expect(
          blockedRequests,
          formatBlockedRequests(blockedRequests),
        ).toEqual([]);
      }
    },
    {auto: true},
  ],
});

export {expect};
