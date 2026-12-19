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

import {mkdirSync, writeFileSync} from 'node:fs';
import path from 'node:path';

export function resolveVersionMetadata(env = process.env) {
  return {
    version: (env.NEXT_PUBLIC_APP_VERSION || 'dev').trim(),
    git_commit: (
      env.NEXT_PUBLIC_APP_COMMIT ||
      env.GIT_COMMIT ||
      'unknown'
    ).trim(),
    build_time: (
      env.NEXT_PUBLIC_APP_BUILD_TIME ||
      env.BUILD_TIME ||
      new Date().toISOString()
    ).trim(),
  };
}

export function writeVersionMetadata(targetDir, metadata) {
  const publicDir = path.join(targetDir, 'public');
  mkdirSync(publicDir, {recursive: true});
  const outputPath = path.join(publicDir, 'version.json');
  writeFileSync(outputPath, `${JSON.stringify(metadata, null, 2)}\n`, 'utf8');
  return outputPath;
}
