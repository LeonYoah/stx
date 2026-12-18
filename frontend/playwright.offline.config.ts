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

import {defineConfig} from '@playwright/test';

const host = '127.0.0.1';
const baseURL = `http://${host}:18135`;
const backend = `http://${host}:18136`;

export default defineConfig({
  testDir: './e2e',
  testMatch: ['offline-runtime.check.ts', 'runtime-version.spec.ts'],
  timeout: 60000,
  expect: {timeout: 10000},
  use: {baseURL, serviceWorkers: 'block'},
  webServer: [
    {
      command: 'node scripts/e2e/mock-api-server.mjs',
      env: {MOCK_API_PORT: '18136'},
      url: `${backend}/api/v1/health`,
    },
    {
      command: 'node dist-standalone/server.js',
      env: {HOSTNAME: host, PORT: '18135', BACKEND_BASE_URL: backend},
      url: `${baseURL}/login`,
    },
  ],
});
