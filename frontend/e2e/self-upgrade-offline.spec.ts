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

import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import {expect, test} from './fixtures/offline-guard';

type UpgradeAsset = {
  role: string;
  path: string;
  kind: 'file' | 'dir';
  required: boolean;
  sha256?: string;
  size?: number;
};

function backendURL(pathname: string): string {
  const base = process.env.E2E_BACKEND_BASE_URL ?? 'http://localhost:17800';
  return new URL(pathname, base).toString();
}

function runtimeArchitecture(): string {
  if (process.arch === 'x64') {
    return 'amd64';
  }
  if (process.arch === 'arm64') {
    return 'arm64';
  }
  throw new Error(`unsupported test architecture: ${process.arch}`);
}

function writeExecutable(filePath: string, content: string): void {
  fs.writeFileSync(filePath, content, {mode: 0o755});
}

function fileAsset(
  role: string,
  root: string,
  relativePath: string,
): UpgradeAsset {
  const filePath = path.join(root, relativePath);
  const content = fs.readFileSync(filePath);
  const stat = fs.statSync(filePath);
  return {
    role,
    path: relativePath,
    kind: 'file',
    required: true,
    sha256: createHash('sha256').update(content).digest('hex'),
    size: stat.size,
  };
}

function createUpgradeArchive(workdir: string, version: string): string {
  const root = path.join(workdir, 'bundle');
  const arch = runtimeArchitecture();
  fs.mkdirSync(path.join(root, 'lib', 'agent'), {recursive: true});
  fs.mkdirSync(path.join(root, 'frontend'), {recursive: true});
  fs.mkdirSync(path.join(root, 'bin'), {recursive: true});
  fs.mkdirSync(path.join(root, 'scripts'), {recursive: true});

  fs.copyFileSync(process.execPath, path.join(root, 'stx'));
  fs.copyFileSync(
    process.execPath,
    path.join(root, 'lib', 'agent', `stx-agent-linux-${arch}`),
  );
  fs.writeFileSync(
    path.join(root, 'lib', 'stx-java-proxy-v2.jar'),
    'proxy fixture\n',
  );
  fs.writeFileSync(
    path.join(root, 'lib', 'stx-preview-sink-v2.jar'),
    'preview fixture\n',
  );
  fs.writeFileSync(
    path.join(root, 'frontend', 'server.js'),
    'console.log("offline upgrade fixture");\n',
  );
  for (const name of ['start.sh', 'stop.sh', 'status.sh']) {
    writeExecutable(path.join(root, 'bin', name), '#!/bin/sh\nexit 0\n');
  }
  writeExecutable(
    path.join(root, 'scripts', 'stx-java-proxy.sh'),
    '#!/bin/sh\nexit 0\n',
  );
  fs.writeFileSync(
    path.join(root, 'BUILD_INFO'),
    `version=${version}\narch=${arch}\ncreated_at=${new Date().toISOString()}\n`,
  );

  const assets: UpgradeAsset[] = [
    fileAsset('control_plane', root, 'stx'),
    fileAsset('agent', root, `lib/agent/stx-agent-linux-${arch}`),
    fileAsset('proxy', root, 'lib/stx-java-proxy-v2.jar'),
    fileAsset('preview_sink', root, 'lib/stx-preview-sink-v2.jar'),
    {role: 'frontend', path: 'frontend', kind: 'dir', required: true},
    fileAsset('bin_script', root, 'bin/start.sh'),
    fileAsset('bin_script', root, 'bin/stop.sh'),
    fileAsset('bin_script', root, 'bin/status.sh'),
    fileAsset('proxy_script', root, 'scripts/stx-java-proxy.sh'),
  ];
  fs.writeFileSync(
    path.join(root, 'UPGRADE_MANIFEST.json'),
    JSON.stringify(
      {
        schema_version: 1,
        bundle_kind: 'self-upgrade',
        version,
        os: 'linux',
        arch,
        min_upgrader_version: '',
        created_at: new Date().toISOString(),
        assets,
      },
      null,
      2,
    ),
  );

  const archive = path.join(
    workdir,
    `stx-upgrade-v${version}-linux-${arch}.tar.gz`,
  );
  execFileSync('tar', ['-czf', archive, '-C', root, '.']);
  return archive;
}

test('imports an offline upgrade when update check fails', async ({
  page,
}, testInfo) => {
  test.skip(
    process.env.E2E_API_MODE === 'mock',
    'Offline self-upgrade requires the real backend APIs',
  );
  const failedCheck = await page.request.post(
    backendURL('/api/v1/self-upgrade/check'),
    {
      data: {simulate_failure: 'check_fail'},
      headers: {'X-STX-Confirm': 'true'},
    },
  );
  expect([400, 502, 503]).toContain(failedCheck.status());

  const workdir = testInfo.outputPath('offline-upgrade');
  fs.mkdirSync(workdir, {recursive: true});
  const archive = createUpgradeArchive(workdir, '99.99.99');

  const response = await page.request.post(
    backendURL('/api/v1/self-upgrade/stage/import'),
    {
      multipart: {
        file: {
          name: path.basename(archive),
          mimeType: 'application/gzip',
          buffer: fs.readFileSync(archive),
        },
      },
      headers: {'X-STX-Confirm': 'true'},
    },
  );
  expect(response.ok()).toBeTruthy();
  const payload = await response.json();
  expect(payload.data.status).toBe('staged');
  expect(payload.data.target_version).toBe('99.99.99');

  await page.goto('/system-upgrade');
  await expect(page.getByRole('tab', {name: /离线|Offline/i})).toBeVisible();
  await page.getByRole('tab', {name: /离线|Offline/i}).click();
  await expect(page.getByTestId('self-upgrade-offline-upload')).toBeVisible();
});

test('scans a staged offline upgrade candidate', async ({page}, testInfo) => {
  test.skip(
    process.env.E2E_API_MODE === 'mock',
    'Offline self-upgrade requires the real backend APIs',
  );
  const workdir = testInfo.outputPath('offline-upgrade-scan');
  fs.mkdirSync(workdir, {recursive: true});
  const bundle = createUpgradeArchive(workdir, '99.99.98');

  const imported = await page.request.post(
    backendURL('/api/v1/self-upgrade/stage/import'),
    {
      multipart: {
        file: {
          name: path.basename(bundle),
          mimeType: 'application/gzip',
          buffer: fs.readFileSync(bundle),
        },
      },
      headers: {'X-STX-Confirm': 'true'},
    },
  );
  expect(imported.ok()).toBeTruthy();

  const status = await page.request.get(
    backendURL('/api/v1/self-upgrade/status'),
  );
  expect(status.ok()).toBeTruthy();
  const payload = await status.json();
  expect(payload.data.staging_dir).toBeTruthy();
  expect(payload.data.staged_candidates).toEqual(expect.any(Array));

  await page.goto('/system-upgrade');
  await page.getByRole('tab', {name: /离线|Offline/i}).click();
  await expect(page.getByText(/服务器候选包|Server candidates/i)).toBeVisible();
});
