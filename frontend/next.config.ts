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

import {syncMonacoAssets} from './scripts/sync-monaco-assets.mjs';
import type {NextConfig} from 'next';
import {PHASE_DEVELOPMENT_SERVER, PHASE_PRODUCTION_BUILD} from 'next/constants';

export default function nextConfig(phase: string): NextConfig {
  if (phase === PHASE_DEVELOPMENT_SERVER || phase === PHASE_PRODUCTION_BUILD) {
    syncMonacoAssets({
      frontendDir: __dirname,
      force: phase === PHASE_PRODUCTION_BUILD,
    });
  }

  return {
    output: 'standalone',
    images: {
      localPatterns: [
        {pathname: '/brand/**'},
        {pathname: '/favicon/**'},
        {pathname: '/icons/**'},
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
      ];
    },
  };
}
