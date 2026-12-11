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

import {describe, expect, it} from 'vitest';
import {toK8sSessionStoragePayload} from '../RuntimeStorageFields';

describe('toK8sSessionStoragePayload', () => {
  it('passes explicit S3 path-style and SSL overrides into extra config', () => {
    const payload = toK8sSessionStoragePayload(
      {
        storage_type: 'S3',
        namespace: '/checkpoint/',
        storage_endpoint: 'http://minio:9000',
        storage_bucket: 'bucket',
        storage_access_key: 'ak',
        storage_secret_key: 'sk',
        s3_path_style_access: true,
        s3_ssl_enabled: false,
      },
      true,
    );
    expect(payload?.extra?.['fs.s3a.path.style.access']).toBe('true');
    expect(payload?.extra?.['fs.s3a.connection.ssl.enabled']).toBe('false');
  });

  it('omits S3 access-style overrides in auto mode', () => {
    const payload = toK8sSessionStoragePayload(
      {
        storage_type: 'S3',
        namespace: '/checkpoint/',
        storage_endpoint: 'http://minio:9000',
        storage_bucket: 'bucket',
      },
      true,
    );
    expect(payload?.extra?.['fs.s3a.path.style.access']).toBeUndefined();
    expect(payload?.extra?.['fs.s3a.connection.ssl.enabled']).toBeUndefined();
  });
});
