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
import {
  buildOptionRuleDiagnostics,
  evaluateConditionExpressionString,
  extractEnvBlockSnapshot,
  extractPluginBlockSnapshots,
  rankEnvOptionKeyCompletions,
  rankOptionKeyCompletions,
  resolveOptionKeyCompletionContext,
  toOptionRuleAssistSchema,
} from '../sync-option-rule-assist';
import {resolveEditorPluginContext} from '../sync-studio-utils';

const SAMPLE = `
env {
  job.mode = "BATCH"
}
source {
  FakeSource {
    plugin_output = "fake"
    mode = TIMESTAMP
    port = 70000
    timeout = {{timeout}}
  }
}
sink {
  Console {
    plugin_input = ["fake"]
  }
}
`;

describe('sync-option-rule-assist', () => {
  it('extracts plugin block assignments and skips templates', () => {
    const snapshots = extractPluginBlockSnapshots(SAMPLE);
    expect(snapshots).toHaveLength(2);
    const source = snapshots[0];
    expect(source.factoryIdentifier).toBe('FakeSource');
    expect(source.values.mode).toBe('TIMESTAMP');
    expect(source.values.port).toBe('70000');
    expect(source.values.timeout).toBeNull();
  });

  it('builds value constraint diagnostics for failing nodes', () => {
    const snapshot = extractPluginBlockSnapshots(SAMPLE)[0];
    const diagnostics = buildOptionRuleDiagnostics(
      {
        options: [{key: 'port'}, {key: 'mode'}],
        value_constraints: [
          {
            optionKey: 'port',
            operator: 'GREATER_OR_EQUAL',
            expectValue: 1,
            and: true,
            next: {
              optionKey: 'port',
              operator: 'LESS_OR_EQUAL',
              expectValue: 65535,
            },
          },
        ],
      },
      snapshot,
    );
    expect(diagnostics.some((item) => item.message.includes('≤'))).toBe(true);
    expect(diagnostics.some((item) => item.message.includes('≥'))).toBe(false);
  });

  it('ranks conditionRules keys when mode matches', () => {
    const ranks = rankOptionKeyCompletions(
      {
        options: [
          {key: 'mode'},
          {key: 'plugin_output'},
          {key: 'timestamp'},
          {key: 'startup'},
        ],
        condition_rules: [
          {
            expression: "'mode' == TIMESTAMP",
            expressionTree: {
              condition: {
                optionKey: 'mode',
                operator: 'EQUAL',
                expectValue: 'TIMESTAMP',
              },
            },
            optionRule: {optionKeys: ['timestamp']},
          },
          {
            expression: "'mode' == EARLIEST",
            expressionTree: {
              condition: {
                optionKey: 'mode',
                operator: 'EQUAL',
                expectValue: 'EARLIEST',
              },
            },
            optionRule: {optionKeys: ['startup']},
          },
        ],
      },
      {mode: 'TIMESTAMP'},
    );
    const byKey = Object.fromEntries(ranks.map((item) => [item.key, item]));
    expect(byKey.timestamp.sortBucket).toBe(0);
    expect(byKey.startup.sortBucket).toBe(5);
    expect(byKey.plugin_output.sortBucket).toBe(2);
  });

  it('evaluates string condition expressions', () => {
    expect(
      evaluateConditionExpressionString("'mode' == TIMESTAMP", {
        mode: 'TIMESTAMP',
      }),
    ).toBe(true);
    expect(
      evaluateConditionExpressionString("'mode' == TIMESTAMP", {
        mode: 'EARLIEST',
      }),
    ).toBe(false);
  });

  it('detects option key completion region inside factory block', () => {
    const lines = SAMPLE.split('\n');
    const modeLine = lines.findIndex((line) => /^\s*mode\s*=/.test(line));
    const column = lines[modeLine].indexOf('mode') + 3;
    const ctx = resolveOptionKeyCompletionContext(
      SAMPLE,
      modeLine + 1,
      column,
    );
    expect(ctx.inKeyRegion).toBe(true);
    expect(ctx.scope).toBe('plugin');
    expect(ctx.snapshot?.factoryIdentifier).toBe('FakeSource');
    expect(ctx.prefix).toBe('mo');
  });

  it('detects env option key completion region and ranks checkpoint options for streaming', () => {
    const envDoc = [
      'env {',
      '  job.mode = "STREAMING"',
      '  checkpoint',
      '  tag_filter {',
      '    group = "a"',
      '  }',
      '}',
    ].join('\n');

    const envSnapshot = extractEnvBlockSnapshot(envDoc);
    expect(envSnapshot?.values['job.mode']).toBe('STREAMING');

    const ctx = resolveOptionKeyCompletionContext(envDoc, 3, 13);
    expect(ctx.inKeyRegion).toBe(true);
    expect(ctx.scope).toBe('env');
    expect(ctx.prefix).toBe('checkpoint');

    const nestedCtx = resolveOptionKeyCompletionContext(envDoc, 5, 8);
    expect(nestedCtx.inKeyRegion).toBe(false);

    const ranks = rankEnvOptionKeyCompletions(undefined, {
      'job.mode': 'STREAMING',
    });
    const matched = ranks.filter((item) =>
      (item.filterText || item.key).toLowerCase().includes('checkpoint'),
    );
    const matchedKeys = matched.map((item) => item.key);
    expect(matchedKeys).toContain('checkpoint.interval');
    expect(matchedKeys).toContain('checkpoint.timeout');
    expect(matchedKeys).toContain('checkpoint.retain-after-job-cancelled');
    expect(matchedKeys).toContain('min-pause');
    expect(matched.every((item) => item.sortBucket === 0)).toBe(true);
  });

  it('skips plugin key completion inside nested schema fields block', () => {
    const nestedDoc = [
      'source {',
      '  FakeSource {',
      '    row.num = 16',
      '    schema = {',
      '      fields {',
      '        data',
      '      }',
      '    }',
      '  }',
      '}',
    ].join('\n');

    expect(resolveOptionKeyCompletionContext(nestedDoc, 3, 8).inKeyRegion).toBe(
      true,
    );
    expect(
      resolveOptionKeyCompletionContext(nestedDoc, 6, 13).inKeyRegion,
    ).toBe(false);
  });

  it('filters out sink, env, and unrelated connector options from FakeSource schema', () => {
    const schema = toOptionRuleAssistSchema(
      {
        'row.num': {
          key: 'row.num',
          origins: ['OPTION_RULE'],
          declared_classes: [
            'org.apache.seatunnel.connectors.seatunnel.fake.source.FakeSourceFactory',
          ],
        },
        'split.read-interval': {
          key: 'split.read-interval',
          origins: ['FIELD_SCAN'],
          declared_classes: [
            'org.apache.seatunnel.connectors.seatunnel.fake.config.FakeSourceOptions',
          ],
          advanced: true,
        },
        data_save_mode: {
          key: 'data_save_mode',
          origins: ['FIELD_SCAN'],
          declared_classes: [
            'org.apache.seatunnel.connectors.seatunnel.jdbc.config.JdbcSinkOptions',
          ],
          advanced: true,
        },
        multi_table_sink_replica: {
          key: 'multi_table_sink_replica',
          origins: ['FIELD_SCAN'],
          declared_classes: [
            'org.apache.seatunnel.api.options.SinkConnectorCommonOptions',
          ],
          advanced: true,
        },
        'checkpoint.interval': {
          key: 'checkpoint.interval',
          origins: ['FIELD_SCAN'],
          declared_classes: ['org.apache.seatunnel.api.options.EnvCommonOptions'],
          advanced: true,
        },
        'json.fail_on_missing_field': {
          key: 'json.fail_on_missing_field',
          origins: ['FIELD_SCAN'],
          declared_classes: [
            'org.apache.seatunnel.format.json.JsonFormatOptions',
          ],
          advanced: true,
        },
      },
      'source',
    );

    const keys = schema.options.map((item) => item.key);
    expect(keys).toEqual(['row.num', 'split.read-interval']);
  });

  it('distinguishes env block from connector blocks in resolveEditorPluginContext', () => {
    expect(resolveEditorPluginContext(SAMPLE, 3)).toEqual({
      pluginType: null,
      factoryIdentifier: null,
      inEnvBlock: true,
    });
    expect(resolveEditorPluginContext(SAMPLE, 7)).toEqual({
      pluginType: 'source',
      factoryIdentifier: 'FakeSource',
      inEnvBlock: false,
    });
  });
});
