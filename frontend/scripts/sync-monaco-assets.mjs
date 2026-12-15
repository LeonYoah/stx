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
  cpSync,
  existsSync,
  mkdtempSync,
  mkdirSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import {createRequire} from 'node:module';
import path from 'node:path';

const vsDir = path.join('public', 'monaco', 'vs');
export const MONACO_LOADER_RELATIVE_PATH = path.join(vsDir, 'loader.js');

export function assertMonacoLoaderPresent(rootDir) {
  const loaderPath = path.join(rootDir, MONACO_LOADER_RELATIVE_PATH);
  if (!existsSync(loaderPath)) {
    throw new Error(`Missing Monaco static asset: ${loaderPath}`);
  }
  return loaderPath;
}

export function syncMonacoAssets({frontendDir, force = false}) {
  const requireFromFrontend = createRequire(
    path.join(frontendDir, 'package.json'),
  );
  const pkgPath = requireFromFrontend.resolve('monaco-editor/package.json');
  const {version} = JSON.parse(readFileSync(pkgPath, 'utf8'));
  const source = path.join(path.dirname(pkgPath), 'min', 'vs');
  const target = path.join(frontendDir, vsDir);
  const marker = '.monaco-version';
  const current = () =>
    existsSync(path.join(target, 'loader.js')) &&
    existsSync(path.join(target, marker)) &&
    readFileSync(path.join(target, marker), 'utf8') === version;
  if (!force && current()) {
    return {synced: false};
  }

  mkdirSync(path.dirname(target), {recursive: true});
  const stage = mkdtempSync(`${target}-`);
  try {
    cpSync(source, stage, {recursive: true});
    if (!existsSync(path.join(stage, 'loader.js'))) {
      throw new Error(`Missing Monaco loader.js in ${source}`);
    }
    writeFileSync(path.join(stage, marker), version);
    rmSync(target, {recursive: true, force: true});
    try {
      renameSync(stage, target);
    } catch (error) {
      if (!current()) {
        throw error;
      }
    }
  } finally {
    rmSync(stage, {recursive: true, force: true});
  }
  return {synced: true};
}
