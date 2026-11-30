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
import type {
  ConfigMergeFile,
  ConfigMergePlan,
} from '@/lib/services/st-upgrade';
import {
  buildMergeEditorRows,
  getMergeFileKey,
  normalizeMergePlan,
  unifyConfigVariants,
} from '../utils';

function makeFile(overrides: Partial<ConfigMergeFile>): ConfigMergeFile {
  return {
    config_type: 'jvm_worker_options',
    target_path: 'config/jvm_worker_options',
    base_content: '',
    local_content: '-Xms1g\n-Xmx16g',
    target_content: '-Xms1g\n-Xmx32g',
    merged_content: '',
    conflict_count: 0,
    resolved: false,
    conflicts: [],
    ...overrides,
  };
}

function makePlan(files: ConfigMergeFile[]): ConfigMergePlan {
  return {
    ready: true,
    has_conflicts: false,
    conflict_count: 0,
    files,
    generated_at: '2026-01-01T00:00:00Z',
  };
}

describe('getMergeFileKey', () => {
  it('returns config_type for cluster-wide files and a composite key for variants', () => {
    expect(getMergeFileKey({config_type: 'jvm_options'})).toBe('jvm_options');
    expect(
      getMergeFileKey({config_type: 'jvm_options', variant_key: 'variant-2'}),
    ).toBe('jvm_options::variant-2');
    expect(
      getMergeFileKey({config_type: 'jvm_options', variant_key: 'default'}),
    ).toBe('jvm_options::default');
  });
});

describe('buildMergeEditorRows with variants', () => {
  it('produces non-colliding conflict ids across variants of one config type', () => {
    const defaultRows = buildMergeEditorRows(
      makeFile({variant_key: 'default', host_ids: [101]}),
    );
    const variant2Rows = buildMergeEditorRows(
      makeFile({variant_key: 'variant-2', host_ids: [102]}),
    );

    expect(defaultRows.map((row) => row.id)).toEqual([
      'visual:jvm_worker_options@default:0',
      'visual:jvm_worker_options@default:1',
    ]);
    expect(variant2Rows.map((row) => row.id)).toEqual([
      'visual:jvm_worker_options@variant-2:0',
      'visual:jvm_worker_options@variant-2:1',
    ]);
    const ids = new Set([
      ...defaultRows.map((row) => row.id),
      ...variant2Rows.map((row) => row.id),
    ]);
    expect(ids.size).toBe(defaultRows.length + variant2Rows.length);
  });

  it('keeps the legacy id format for cluster-wide files', () => {
    const rows = buildMergeEditorRows(makeFile({}));
    expect(rows[1].id).toBe('visual:jvm_worker_options:1');
  });
});

describe('normalizeMergePlan', () => {
  it('counts unresolved conflicts across all variants', () => {
    const plan = normalizeMergePlan(
      makePlan([
        makeFile({variant_key: 'default', host_ids: [101]}),
        makeFile({variant_key: 'variant-2', host_ids: [102]}),
        makeFile({config_type: 'seatunnel.yaml'}),
      ]),
    );

    expect(plan.conflict_count).toBe(3);
    expect(plan.ready).toBe(false);
    expect(plan.has_conflicts).toBe(true);
  });
});

describe('unifyConfigVariants', () => {
  it('collapses variants into one cluster-wide file and keeps resolved edits', () => {
    const source = makeFile({
      variant_key: 'variant-2',
      host_ids: [102],
      host_names: ['host-b'],
      resolved: true,
      conflicts: [
        {
          id: 'visual:jvm_worker_options@variant-2:1',
          config_type: 'jvm_worker_options',
          path: 'line 2',
          local_value: '-Xmx16g',
          target_value: '-Xmx32g',
          resolved_value: '-Xmx24g',
          status: 'resolved',
        },
      ],
    });
    const plan = makePlan([
      makeFile({variant_key: 'default', host_ids: [101]}),
      source,
      makeFile({config_type: 'seatunnel.yaml'}),
    ]);

    const unified = unifyConfigVariants(
      plan,
      'jvm_worker_options',
      'jvm_worker_options::variant-2',
    );

    const jvmFiles = unified.files.filter(
      (file) => file.config_type === 'jvm_worker_options',
    );
    expect(jvmFiles).toHaveLength(1);
    expect(jvmFiles[0].variant_key).toBeUndefined();
    expect(jvmFiles[0].host_ids).toBeUndefined();
    expect(jvmFiles[0].host_names).toBeUndefined();
    expect(jvmFiles[0].is_default).toBeUndefined();
    expect(jvmFiles[0].merged_content).toBe('-Xms1g\n-Xmx24g');
    expect(jvmFiles[0].conflicts[1].id).toBe('visual:jvm_worker_options:1');
    expect(jvmFiles[0].conflicts[1].resolved_value).toBe('-Xmx24g');

    expect(
      unified.files.filter((file) => file.config_type === 'seatunnel.yaml'),
    ).toHaveLength(1);
  });

  it('falls back to the first file of the config type when the source key misses', () => {
    const plan = makePlan([makeFile({variant_key: 'default'})]);
    const unified = unifyConfigVariants(plan, 'jvm_worker_options', 'missing');
    expect(unified.files).toHaveLength(1);
    expect(unified.files[0].variant_key).toBeUndefined();
    expect(unified.conflict_count).toBe(1);
  });
});
