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

import type {NextConfig} from 'next';
import {PHASE_DEVELOPMENT_SERVER, PHASE_PRODUCTION_BUILD} from 'next/constants';
import {syncMonacoAssets} from './scripts/sync-monaco-assets.mjs';

import {
  resolveVersionMetadata,
  writeVersionMetadata,
} from './scripts/write-version-metadata.mjs';

const basePath =
  process.env.STX_STANDALONE_BUILD === '1' ? '/__stx_mount_8f91__' : '';
const metadata = resolveVersionMetadata();

const noStore = {
  key: 'Cache-Control',
  value: 'no-store, no-cache, must-revalidate',
};

export default function nextConfig(phase: string): NextConfig {
  if (phase === PHASE_DEVELOPMENT_SERVER || phase === PHASE_PRODUCTION_BUILD) {
    writeVersionMetadata(__dirname, metadata);
    syncMonacoAssets({
      frontendDir: __dirname,
      force: phase === PHASE_PRODUCTION_BUILD,
    });
  }

  return {
    output: 'standalone',
    basePath,
    env: {
      NEXT_PUBLIC_BASE_PATH: basePath,
      NEXT_PUBLIC_APP_VERSION: metadata.version,
    },
    images: {
      localPatterns: [
        {pathname: `${basePath}/brand/**`},
        {pathname: `${basePath}/favicon/**`},
        {pathname: `${basePath}/icons/**`},
      ],
    },
    experimental: {
      middlewareClientMaxBodySize: '1024mb',
      proxyTimeout: 300_000,
    },
    eslint: {
      ignoreDuringBuilds: true,
    },
    allowedDevOrigins: ['127.0.0.1', 'localhost'],
    async headers() {
      return [
        {
          source: '/api/:path*',
          headers: [
            {
              key: 'Access-Control-Allow-Credentials',
              value: 'true',
            },
            {
              key: 'Access-Control-Allow-Origin',
              value:
                process.env.NEXT_PUBLIC_FRONTEND_BASE_URL ||
                'http://38.55.133.202:80',
            },
            {
              key: 'Access-Control-Allow-Methods',
              value: 'GET, POST, PUT, DELETE, OPTIONS',
            },
            {
              key: 'Access-Control-Allow-Headers',
              value: 'Content-Type, Authorization, Cookie',
            },
          ],
        },
        {
          source: '/',
          headers: [noStore],
        },
        {
          source: '/version.json',
          headers: [noStore],
        },
        {
          source:
            '/((?!api|_next/static|_next/image|monaco|favicon|icons|brand).*)',
          headers: [noStore],
        },
      ];
    },
  };
}
