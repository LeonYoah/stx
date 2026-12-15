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

import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {ESLint} from 'eslint';
import {afterEach, describe, expect, it} from 'vitest';
import {
  assertMonacoLoaderPresent,
  MONACO_LOADER_RELATIVE_PATH,
  syncMonacoAssets,
} from '../scripts/sync-monaco-assets.mjs';

const frontendRoot = path.resolve(__dirname, '..');

describe('sync-monaco-assets script', () => {
  const tempDirs: string[] = [];

  afterEach(() => {
    for (const dir of tempDirs.splice(0)) {
      rmSync(dir, {recursive: true, force: true});
    }
  });

  it('syncs monaco-editor/min/vs into public/monaco/vs and checks loader.js', () => {
    const tempFrontend = mkdtempSync(
      path.join(os.tmpdir(), 'stx-monaco-sync-'),
    );
    tempDirs.push(tempFrontend);

    writeFileSync(
      path.join(tempFrontend, 'package.json'),
      JSON.stringify({name: 'temp-frontend', private: true}),
      'utf8',
    );
    mkdirSync(path.join(tempFrontend, 'node_modules'), {recursive: true});
    symlinkSync(
      path.join(frontendRoot, 'node_modules', 'monaco-editor'),
      path.join(tempFrontend, 'node_modules', 'monaco-editor'),
      'dir',
    );

    expect(() => assertMonacoLoaderPresent(tempFrontend)).toThrow(/loader\.js/);

    const first = syncMonacoAssets({frontendDir: tempFrontend});
    expect(first.synced).toBe(true);
    expect(
      existsSync(path.join(tempFrontend, MONACO_LOADER_RELATIVE_PATH)),
    ).toBe(true);
    expect(assertMonacoLoaderPresent(tempFrontend)).toBe(
      path.join(tempFrontend, MONACO_LOADER_RELATIVE_PATH),
    );

    const second = syncMonacoAssets({frontendDir: tempFrontend});
    expect(second.synced).toBe(false);

    rmSync(path.join(tempFrontend, MONACO_LOADER_RELATIVE_PATH));
    expect(() => assertMonacoLoaderPresent(tempFrontend)).toThrow(/loader\.js/);

    const repaired = syncMonacoAssets({frontendDir: tempFrontend});
    expect(repaired.synced).toBe(true);
    expect(
      existsSync(path.join(tempFrontend, MONACO_LOADER_RELATIVE_PATH)),
    ).toBe(true);
  });
});

describe('ESLint @monaco-editor/react restriction', () => {
  const eslint = new ESLint({
    cwd: frontendRoot,
    overrideConfigFile: path.join(frontendRoot, 'eslint.config.mjs'),
  });

  async function lintSnippet(code: string, relativePath: string) {
    const [result] = await eslint.lintText(code, {
      filePath: path.join(frontendRoot, relativePath),
    });
    return result.messages;
  }

  it('blocks static and dynamic @monaco-editor/react imports in business code', async () => {
    const staticMessages = await lintSnippet(
      `import Editor, {useMonaco} from '@monaco-editor/react';\nexport const x = [Editor, useMonaco];\n`,
      'components/common/sync/ForbiddenStatic.tsx',
    );
    expect(
      staticMessages.some((m) => m.ruleId === 'no-restricted-imports'),
    ).toBe(true);

    const dynamicMessages = await lintSnippet(
      `export const load = () => import('@monaco-editor/react');\n`,
      'components/common/sync/ForbiddenDynamic.tsx',
    );
    expect(
      dynamicMessages.some((m) => m.ruleId === 'no-restricted-syntax'),
    ).toBe(true);
  });

  it('preserves existing axios and alert-dialog import restrictions', async () => {
    const messages = await lintSnippet(
      `import axios from 'axios';\nimport {AlertDialog} from '@/components/ui/alert-dialog';\nexport const x = [axios, AlertDialog];\n`,
      'components/common/sync/ForbiddenExisting.tsx',
    );
    const importErrors = messages.filter(
      (m) => m.ruleId === 'no-restricted-imports',
    );
    expect(importErrors.length).toBeGreaterThanOrEqual(2);
  });

  it('allows shared wrapper imports in business code and @monaco-editor/react inside wrapper', async () => {
    const businessMessages = await lintSnippet(
      `import {MonacoEditor, MonacoDiffEditor, useMonaco} from '@/components/common/monaco';\nexport const x = [MonacoEditor, MonacoDiffEditor, useMonaco];\n`,
      'components/common/sync/AllowedUsage.tsx',
    );
    expect(businessMessages.filter((m) => m.severity === 2)).toEqual([]);

    const wrapperMessages = await lintSnippet(
      `import {loader} from '@monaco-editor/react';\nexport const cfg = () => loader.config({paths: {vs: '/monaco/vs'}});\n`,
      'components/common/monaco/monaco-client.tsx',
    );
    expect(wrapperMessages.filter((m) => m.severity === 2)).toEqual([]);
  });
});
