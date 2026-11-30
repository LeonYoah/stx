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

import type {
  SyncPluginOptionDescriptor,
  SyncPluginType,
} from '@/lib/services/sync/types';
import {ENV_OPTION_METADATA, formatMetadataValue} from './sync-studio-utils';

export type OptionRuleAssistOption = {
  key: string;
  required_mode?: string;
  condition_expression?: string;
  description?: string;
  advanced?: boolean;
  origins?: string[];
  declared_classes?: string[];
};

export type OptionRuleAssistSchema = {
  options: OptionRuleAssistOption[];
  value_constraints?: Record<string, unknown>[];
  condition_rules?: Record<string, unknown>[];
};

export type PluginBlockAssignment = {
  key: string;
  rawValue: string;
  literal: string | null;
  lineNumber: number;
  startColumn: number;
  endColumn: number;
};

export type PluginBlockSnapshot = {
  pluginType: SyncPluginType;
  factoryIdentifier: string;
  startLine: number;
  endLine: number;
  assignments: PluginBlockAssignment[];
  values: Record<string, string | null>;
};

export type EnvBlockSnapshot = {
  startLine: number;
  endLine: number;
  assignments: PluginBlockAssignment[];
  values: Record<string, string | null>;
};

export type OptionRuleDiagnostic = {
  lineNumber: number;
  startColumn: number;
  endColumn: number;
  message: string;
  severity: 'error' | 'warning';
  optionKey: string;
};

export type OptionKeyCompletionRank = {
  key: string;
  description?: string;
  sortBucket: number;
  active: boolean;
  filterText?: string;
  defaultValue?: string | number | boolean;
  enumValues?: string[];
};

const TEMPLATE_VALUE_RE = /\{\{[^}]+\}\}/;
const ASSIGNMENT_RE = /^(\s*)([A-Za-z0-9_.-]+)\s*=\s*(.*?)\s*$/;

const ENV_ONLY_OPTION_KEYS = new Set<string>([
  'job.mode',
  'job.name',
  'job.retry.times',
  'job.retry.interval.seconds',
  'checkpoint.interval',
  'checkpoint.timeout',
  'min-pause',
  'checkpoint.retain-after-job-cancelled',
  'read_limit.rows_per_second',
  'read_limit.bytes_per_second',
  'savemode.execute.location',
  'multi_table.failure_policy',
  'sink.flush.interval',
  'jars',
  'custom_parameters',
  'tag_filter',
  'metalake_enabled',
  'metalake_type',
  'metalake_url',
]);

const SINK_ONLY_OPTION_KEYS = new Set<string>([
  'data_save_mode',
  'schema_save_mode',
  'custom_sql',
  'multi_table_sink_replica',
  'table_options',
  'plugin_input',
  'source_table_name',
]);

const SOURCE_ONLY_OPTION_KEYS = new Set<string>([
  'dag-parsing.mode',
  'plugin_output',
  'result_table_name',
]);

const STREAMING_PRIORITY_ENV_KEYS = new Set<string>([
  'checkpoint.interval',
  'checkpoint.timeout',
  'min-pause',
  'checkpoint.retain-after-job-cancelled',
]);

const CORE_ENV_KEYS = new Set<string>([
  'job.mode',
  'job.name',
  'parallelism',
  'checkpoint.interval',
  'checkpoint.timeout',
  'min-pause',
  'checkpoint.retain-after-job-cancelled',
  'job.retry.times',
  'job.retry.interval.seconds',
  'read_limit.rows_per_second',
  'read_limit.bytes_per_second',
  'savemode.execute.location',
  'multi_table.failure_policy',
  'sink.flush.interval',
]);

export function extractEnvBlockSnapshot(
  content: string,
): EnvBlockSnapshot | null {
  const lines = content.split('\n');
  let startLine = 0;
  let depth = 0;
  let inEnv = false;
  const assignments: PluginBlockAssignment[] = [];

  for (let i = 0; i < lines.length; i += 1) {
    const lineNumber = i + 1;
    const rawLine = lines[i];
    const line = rawLine.replace(/#.*$/, '').trim();
    if (!line) {
      continue;
    }
    const opens = (line.match(/\{/g) || []).length;
    const closes = (line.match(/\}/g) || []).length;

    if (!inEnv && depth === 0 && /^env\s*\{$/i.test(line)) {
      inEnv = true;
      startLine = lineNumber;
      depth = 1;
      assignments.length = 0;
      continue;
    }

    if (inEnv && depth === 1) {
      const assignment = parseAssignmentLine(rawLine, lineNumber);
      if (assignment) {
        assignments.push(assignment);
      }
    }

    if (depth > 0 || opens > 0 || closes > 0) {
      depth += opens - closes;
      if (depth < 0) {
        depth = 0;
      }
      if (inEnv && depth === 0) {
        const values: Record<string, string | null> = {};
        for (const item of assignments) {
          values[item.key] = item.literal;
        }
        return {
          startLine,
          endLine: lineNumber,
          assignments: [...assignments],
          values,
        };
      }
    }
  }

  if (inEnv) {
    const values: Record<string, string | null> = {};
    for (const item of assignments) {
      values[item.key] = item.literal;
    }
    return {
      startLine,
      endLine: lines.length,
      assignments: [...assignments],
      values,
    };
  }
  return null;
}

export function extractPluginBlockSnapshots(
  content: string,
): PluginBlockSnapshot[] {
  const lines = content.split('\n');
  const snapshots: PluginBlockSnapshot[] = [];
  let pluginType: SyncPluginType | null = null;
  let factoryIdentifier: string | null = null;
  let startLine = 0;
  let depth = 0;
  let inFactory = false;
  const assignments: PluginBlockAssignment[] = [];

  const flush = (endLine: number) => {
    if (!pluginType || !factoryIdentifier || !inFactory) {
      return;
    }
    const values: Record<string, string | null> = {};
    for (const item of assignments) {
      values[item.key] = item.literal;
    }
    snapshots.push({
      pluginType,
      factoryIdentifier,
      startLine,
      endLine,
      assignments: [...assignments],
      values,
    });
  };

  for (let i = 0; i < lines.length; i += 1) {
    const lineNumber = i + 1;
    const rawLine = lines[i];
    const line = rawLine.replace(/#.*$/, '').trim();
    if (!line) {
      continue;
    }
    const opens = (line.match(/\{/g) || []).length;
    const closes = (line.match(/\}/g) || []).length;

    const typeMatch = line.match(/^(source|transform|sink|catalog)\s*\{$/i);
    if (typeMatch && depth === 0) {
      pluginType = typeMatch[1].toLowerCase() as SyncPluginType;
      factoryIdentifier = null;
      inFactory = false;
      assignments.length = 0;
      depth = 1;
      continue;
    }

    if (pluginType && !inFactory && depth === 1 && opens > 0 && closes === 0) {
      const pluginMatch = line.match(/^([A-Za-z0-9_.-]+)\s*\{$/);
      if (pluginMatch) {
        factoryIdentifier = pluginMatch[1];
        startLine = lineNumber;
        inFactory = true;
        assignments.length = 0;
        depth += opens - closes;
        continue;
      }
    }

    if (inFactory && depth === 2) {
      const assignment = parseAssignmentLine(rawLine, lineNumber);
      if (assignment) {
        assignments.push(assignment);
      }
    }

    if (depth > 0) {
      depth += opens - closes;
      if (depth < 0) {
        depth = 0;
      }
      if (inFactory && depth <= 1) {
        flush(lineNumber);
        inFactory = false;
        factoryIdentifier = null;
        assignments.length = 0;
      }
      if (depth === 0) {
        pluginType = null;
      }
    }
  }

  if (inFactory) {
    flush(lines.length);
  }
  return snapshots;
}

export function parseAssignmentLine(
  rawLine: string,
  lineNumber: number,
): PluginBlockAssignment | null {
  const withoutComment = rawLine.replace(/(^|[^:])#.*$/, '$1');
  const match = withoutComment.match(ASSIGNMENT_RE);
  if (!match) {
    return null;
  }
  const rawValue = (match[3] || '').trim();
  if (
    !rawValue ||
    ((rawValue.startsWith('{') || rawValue.startsWith('[')) &&
      !rawValue.startsWith('{{'))
  ) {
    return null;
  }
  const key = match[2];
  const keyIndex = rawLine.indexOf(key);
  const equalsIndex = rawLine.indexOf('=', keyIndex);
  const startColumn = equalsIndex + 2;
  const endColumn = Math.max(
    startColumn + 1,
    withoutComment.replace(/\s+$/, '').length + 1,
  );
  return {
    key,
    rawValue,
    literal: normalizeLiteral(rawValue),
    lineNumber,
    startColumn,
    endColumn,
  };
}

function normalizeLiteral(rawValue: string): string | null {
  if (TEMPLATE_VALUE_RE.test(rawValue)) {
    return null;
  }
  const trimmed = rawValue.trim();
  if (
    (trimmed.startsWith('"') && trimmed.endsWith('"')) ||
    (trimmed.startsWith("'") && trimmed.endsWith("'"))
  ) {
    return trimmed.slice(1, -1);
  }
  return trimmed;
}

export function evaluateConditionNode(
  node: unknown,
  values: Record<string, string | null>,
  depth = 0,
): boolean {
  if (!node || typeof node !== 'object' || depth > 32) {
    return false;
  }
  const item = node as Record<string, unknown>;
  if (item.condition && typeof item.condition === 'object') {
    const head = evaluateConditionNode(item.condition, values, depth + 1);
    if (!item.next) {
      return head;
    }
    const next = evaluateConditionNode(item.next, values, depth + 1);
    if (item.and === false) {
      return head || next;
    }
    return head && next;
  }

  const optionKey = String(item.optionKey || item.option_key || '');
  if (!optionKey) {
    return false;
  }
  const actual = values[optionKey];
  if (actual == null) {
    return false;
  }
  const operator = String(item.operator || 'EQUAL').toUpperCase();
  const expectValue = item.expectValue ?? item.expect_value;
  const compareKey = String(
    item.compareOptionKey || item.compare_option_key || '',
  );
  const compareActual = compareKey ? values[compareKey] : null;
  const head = matchOperator(operator, actual, expectValue, compareActual);
  if (!item.next) {
    return head;
  }
  const next = evaluateConditionNode(item.next, values, depth + 1);
  if (item.and === false) {
    return head || next;
  }
  return head && next;
}

function matchOperator(
  operator: string,
  actual: string,
  expectValue: unknown,
  compareActual: string | null,
): boolean {
  const expect = expectValue == null ? '' : String(expectValue);
  const actualNum = Number(actual);
  const expectNum = Number(expect);
  const compareNum =
    compareActual == null || compareActual === ''
      ? Number.NaN
      : Number(compareActual);

  switch (operator) {
    case 'EQUAL':
      return actual === expect || actual.toUpperCase() === expect.toUpperCase();
    case 'NOT_EQUAL':
      return actual !== expect;
    case 'GREATER_THAN':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(expectNum) &&
        actualNum > expectNum
      );
    case 'GREATER_OR_EQUAL':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(expectNum) &&
        actualNum >= expectNum
      );
    case 'LESS_THAN':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(expectNum) &&
        actualNum < expectNum
      );
    case 'LESS_OR_EQUAL':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(expectNum) &&
        actualNum <= expectNum
      );
    case 'FIELD_GREATER_THAN':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(compareNum) &&
        actualNum > compareNum
      );
    case 'FIELD_GREATER_OR_EQUAL':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(compareNum) &&
        actualNum >= compareNum
      );
    case 'FIELD_LESS_THAN':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(compareNum) &&
        actualNum < compareNum
      );
    case 'FIELD_LESS_OR_EQUAL':
      return (
        !Number.isNaN(actualNum) &&
        !Number.isNaN(compareNum) &&
        actualNum <= compareNum
      );
    case 'NOT_BLANK':
      return actual.trim().length > 0;
    case 'NOT_EMPTY':
    case 'MAP_NOT_EMPTY':
      return actual.length > 0;
    case 'STARTS_WITH':
      return actual.startsWith(expect);
    case 'CONTAINS':
      return actual.includes(expect);
    case 'MATCHES':
      try {
        return new RegExp(expect).test(actual);
      } catch {
        return false;
      }
    case 'EXTENSION':
      return true;
    default:
      return false;
  }
}

function conditionRuleMatched(
  rule: Record<string, unknown>,
  values: Record<string, string | null>,
): boolean {
  const tree = rule.expressionTree || rule.expression_tree;
  if (tree) {
    return evaluateConditionNode(tree, values);
  }
  const expression = String(rule.expression || '');
  return evaluateConditionExpressionString(expression, values);
}

export function evaluateConditionExpressionString(
  expression: string,
  values: Record<string, string | null>,
): boolean {
  const text = expression.trim();
  if (!text) {
    return false;
  }
  const match = text.match(
    /^['"]?([A-Za-z0-9_.-]+)['"]?\s*(==|!=)\s*['"]?(.+?)['"]?\s*$/,
  );
  if (!match) {
    return false;
  }
  const key = match[1];
  const op = match[2];
  const expect = match[3].replace(/^['"]|['"]$/g, '');
  const actual = values[key];
  if (actual == null) {
    return false;
  }
  if (op === '==') {
    return actual === expect || actual.toUpperCase() === expect.toUpperCase();
  }
  return actual !== expect;
}

function collectConditionRuleOptionKeys(rule: Record<string, unknown>): string[] {
  const optionRule = (rule.optionRule || rule.option_rule || {}) as Record<
    string,
    unknown
  >;
  const keys = optionRule.optionKeys || optionRule.option_keys;
  if (Array.isArray(keys)) {
    return keys.map((item) => String(item)).filter(Boolean);
  }
  return [];
}

function resolveFactoryPackagePrefixes(className: string): string[] {
  const trimmed = className.trim();
  if (!trimmed) {
    return [];
  }
  const segments = trimmed.split('.');
  if (
    segments.length < 5 ||
    segments[0] !== 'org' ||
    segments[1] !== 'apache' ||
    segments[2] !== 'seatunnel'
  ) {
    return [];
  }
  if (segments[3] === 'connectors') {
    if (segments[4] === 'seatunnel' && segments.length >= 6) {
      return [`org.apache.seatunnel.connectors.seatunnel.${segments[5]}.`];
    }
    if (segments[4] === 'cdc' && segments.length >= 6) {
      return [
        `org.apache.seatunnel.connectors.cdc.${segments[5]}.`,
        'org.apache.seatunnel.connectors.cdc.base.',
      ];
    }
    return [`org.apache.seatunnel.connectors.${segments[4]}.`];
  }
  if (segments[3] === 'transform' && segments.length >= 5) {
    return [
      `org.apache.seatunnel.transform.${segments[4]}.`,
      'org.apache.seatunnel.transform.common.',
    ];
  }
  return [];
}

function hasOptionRuleOrigin(origins?: string[]): boolean {
  return (origins || []).some(
    (origin) => origin.trim().toUpperCase() === 'OPTION_RULE',
  );
}

function matchesPluginRoleClassName(
  pluginType: SyncPluginType,
  className: string,
): boolean {
  const lower = className.toLowerCase();
  const lastDot = lower.lastIndexOf('.');
  const simpleName = lastDot >= 0 ? lower.slice(lastDot + 1) : lower;
  switch (pluginType) {
    case 'source':
      return (
        !simpleName.includes('sink') &&
        !lower.includes('.sink.') &&
        !simpleName.includes('savemode') &&
        !simpleName.includes('transform') &&
        !lower.includes('.transform.') &&
        !lower.includes('.catalog.')
      );
    case 'sink':
      return (
        !simpleName.includes('source') &&
        !lower.includes('.source.') &&
        !simpleName.includes('transform') &&
        !lower.includes('.transform.') &&
        !lower.includes('.catalog.')
      );
    case 'transform':
      return (
        !simpleName.includes('source') &&
        !lower.includes('.source.') &&
        !simpleName.includes('sink') &&
        !lower.includes('.sink.') &&
        !simpleName.includes('savemode') &&
        !lower.includes('.catalog.')
      );
    case 'catalog':
      return (
        !simpleName.includes('source') &&
        !lower.includes('.source.') &&
        !simpleName.includes('sink') &&
        !lower.includes('.sink.')
      );
    default:
      return true;
  }
}

function isSharedCommonClassForPluginType(
  pluginType: SyncPluginType,
  className: string,
): boolean {
  if (className === 'org.apache.seatunnel.api.options.ConnectorCommonOptions') {
    return true;
  }
  if (
    pluginType === 'source' &&
    className === 'org.apache.seatunnel.api.options.SourceConnectorCommonOptions'
  ) {
    return true;
  }
  return (
    pluginType === 'sink' &&
    className === 'org.apache.seatunnel.api.options.SinkConnectorCommonOptions'
  );
}

function isSupplementalKeyDisallowedForPluginType(
  pluginType: SyncPluginType,
  key: string,
): boolean {
  const normalizedKey = key.trim().toLowerCase();
  if (!normalizedKey) {
    return false;
  }
  if (ENV_ONLY_OPTION_KEYS.has(normalizedKey)) {
    return true;
  }
  if (pluginType === 'source') {
    return SINK_ONLY_OPTION_KEYS.has(normalizedKey);
  }
  if (pluginType === 'sink') {
    return SOURCE_ONLY_OPTION_KEYS.has(normalizedKey);
  }
  if (pluginType === 'transform') {
    if (
      normalizedKey === 'plugin_input' ||
      normalizedKey === 'source_table_name' ||
      normalizedKey === 'plugin_output' ||
      normalizedKey === 'result_table_name'
    ) {
      return false;
    }
    return (
      SINK_ONLY_OPTION_KEYS.has(normalizedKey) ||
      SOURCE_ONLY_OPTION_KEYS.has(normalizedKey)
    );
  }
  return false;
}

export function filterScopedAssistOptions(
  options: OptionRuleAssistOption[],
  pluginType?: SyncPluginType | null,
): OptionRuleAssistOption[] {
  if (!pluginType || options.length === 0) {
    return options;
  }
  const prefixSet = new Set<string>();
  for (const option of options) {
    if (!hasOptionRuleOrigin(option.origins)) {
      continue;
    }
    for (const className of option.declared_classes || []) {
      for (const prefix of resolveFactoryPackagePrefixes(className)) {
        prefixSet.add(prefix);
      }
    }
  }
  const factoryPrefixes = Array.from(prefixSet);

  return options.filter((option) => {
    if (hasOptionRuleOrigin(option.origins)) {
      return true;
    }
    const isSupplemental =
      Boolean(option.advanced) ||
      (option.origins || []).some(
        (origin) => origin.trim().toUpperCase() === 'FIELD_SCAN',
      );
    if (!isSupplemental) {
      return true;
    }
    if (isSupplementalKeyDisallowedForPluginType(pluginType, option.key)) {
      return false;
    }
    const classes = option.declared_classes || [];
    if (classes.length === 0) {
      return true;
    }
    return classes.some((rawClass) => {
      const className = rawClass.trim();
      if (!className) {
        return false;
      }
      if (
        className.startsWith('org.apache.seatunnel.shade.') ||
        className.startsWith('org.apache.seatunnel.engine.') ||
        className === 'org.apache.seatunnel.api.options.EnvCommonOptions'
      ) {
        return false;
      }
      if (!matchesPluginRoleClassName(pluginType, className)) {
        return false;
      }
      if (isSharedCommonClassForPluginType(pluginType, className)) {
        return true;
      }
      if (factoryPrefixes.length > 0) {
        return factoryPrefixes.some((prefix) => className.startsWith(prefix));
      }
      return true;
    });
  });
}

export function rankEnvOptionKeyCompletions(
  catalogEnvOptions:
    | Record<string, SyncPluginOptionDescriptor>
    | undefined
    | null,
  envValues: Record<string, string | null>,
): OptionKeyCompletionRank[] {
  const merged = new Map<
    string,
    {
      description?: string;
      requiredMode?: string;
      defaultValue?: string | number | boolean;
      enumValues?: string[];
      keywords?: string[];
    }
  >();

  for (const [key, meta] of Object.entries(ENV_OPTION_METADATA)) {
    merged.set(key, {
      description: meta.description,
      requiredMode: meta.requiredMode,
      defaultValue: meta.defaultValue,
      enumValues: meta.enumValues,
      keywords: meta.keywords,
    });
  }

  if (catalogEnvOptions) {
    for (const [key, item] of Object.entries(catalogEnvOptions)) {
      const optionKey = String(item?.key || key).trim();
      if (!optionKey) {
        continue;
      }
      const existing = merged.get(optionKey);
      merged.set(optionKey, {
        description: existing?.description || item?.description || undefined,
        requiredMode: existing?.requiredMode || item?.required_mode || undefined,
        defaultValue:
          existing?.defaultValue !== undefined
            ? existing.defaultValue
            : (item?.default_value as string | number | boolean | undefined),
        enumValues:
          item?.enum_values && item.enum_values.length > 0
            ? item.enum_values
            : existing?.enumValues,
        keywords: existing?.keywords,
      });
    }
  }

  const isStreaming =
    String(envValues['job.mode'] || '').toUpperCase() === 'STREAMING';
  const ranks: OptionKeyCompletionRank[] = [];

  for (const [key, meta] of merged.entries()) {
    const alreadyConfigured = envValues[key] !== undefined;
    let sortBucket = 3;
    let active = true;
    if (isStreaming && STREAMING_PRIORITY_ENV_KEYS.has(key) && !alreadyConfigured) {
      sortBucket = 0;
      active = true;
    } else if (
      String(meta.requiredMode || '').toUpperCase() === 'REQUIRED' &&
      !alreadyConfigured
    ) {
      sortBucket = 1;
      active = true;
    } else if (alreadyConfigured) {
      sortBucket = 4;
      active = false;
    } else if (CORE_ENV_KEYS.has(key)) {
      sortBucket = 2;
      active = true;
    } else {
      sortBucket = 3;
      active = false;
    }
    const filterTokens = [key, ...(meta.keywords || [])].filter(Boolean);
    ranks.push({
      key,
      description: meta.description,
      sortBucket,
      active,
      filterText: filterTokens.join(' '),
      defaultValue: meta.defaultValue,
      enumValues: meta.enumValues,
    });
  }

  return ranks.sort((left, right) => {
    if (left.sortBucket !== right.sortBucket) {
      return left.sortBucket - right.sortBucket;
    }
    return left.key.localeCompare(right.key);
  });
}

export function rankOptionKeyCompletions(
  schema: OptionRuleAssistSchema,
  values: Record<string, string | null>,
): OptionKeyCompletionRank[] {
  const baseKeys = (schema.options || [])
    .map((item) => item.key)
    .filter(Boolean);
  const descriptions = new Map(
    (schema.options || []).map((item) => [item.key, item.description || '']),
  );
  const rules = Array.isArray(schema.condition_rules)
    ? schema.condition_rules
    : [];

  const matchedKeys = new Set<string>();
  const unmatchedOnlyKeys = new Set<string>();
  let anyMatched = false;

  for (const rule of rules) {
    if (!rule || typeof rule !== 'object') {
      continue;
    }
    const keys = collectConditionRuleOptionKeys(rule as Record<string, unknown>);
    const matched = conditionRuleMatched(
      rule as Record<string, unknown>,
      values,
    );
    if (matched) {
      anyMatched = true;
      for (const key of keys) {
        matchedKeys.add(key);
      }
    } else {
      for (const key of keys) {
        unmatchedOnlyKeys.add(key);
      }
    }
  }

  for (const key of matchedKeys) {
    unmatchedOnlyKeys.delete(key);
  }

  const conditionalBoost = new Set<string>();
  for (const option of schema.options || []) {
    if (
      String(option.required_mode || '').toUpperCase() === 'CONDITIONAL' &&
      option.condition_expression &&
      evaluateConditionExpressionString(option.condition_expression, values)
    ) {
      conditionalBoost.add(option.key);
    }
  }

  const optionsByKey = new Map(
    (schema.options || []).map((item) => [item.key, item]),
  );

  const allKeys = new Set<string>([...baseKeys, ...matchedKeys]);
  const ranks: OptionKeyCompletionRank[] = [];
  for (const key of allKeys) {
    let sortBucket = 2;
    let active = true;
    const opt = optionsByKey.get(key);
    const isRequired =
      String(opt?.required_mode || '').toUpperCase() === 'REQUIRED';
    const isAdvanced = Boolean(opt?.advanced);

    if (matchedKeys.has(key) || conditionalBoost.has(key)) {
      sortBucket = 0;
      active = true;
    } else if (isRequired) {
      sortBucket = 1;
      active = true;
    } else if (isAdvanced) {
      sortBucket = 4;
      active = false;
    } else if (anyMatched && unmatchedOnlyKeys.has(key)) {
      sortBucket = 5;
      active = false;
    } else if (!anyMatched && unmatchedOnlyKeys.has(key)) {
      sortBucket = 4;
      active = false;
    }
    ranks.push({
      key,
      description: descriptions.get(key),
      sortBucket,
      active,
    });
  }

  return ranks.sort((left, right) => {
    if (left.sortBucket !== right.sortBucket) {
      return left.sortBucket - right.sortBucket;
    }
    return left.key.localeCompare(right.key);
  });
}

export function buildOptionRuleDiagnostics(
  schema: OptionRuleAssistSchema,
  snapshot: PluginBlockSnapshot,
): OptionRuleDiagnostic[] {
  const diagnostics: OptionRuleDiagnostic[] = [];
  const values = snapshot.values;
  const assignmentByKey = new Map(
    snapshot.assignments.map((item) => [item.key, item]),
  );

  for (const root of schema.value_constraints || []) {
    collectValueConstraintDiagnostics(
      root,
      values,
      assignmentByKey,
      diagnostics,
    );
  }

  for (const rule of schema.condition_rules || []) {
    if (!rule || typeof rule !== 'object') {
      continue;
    }
    const record = rule as Record<string, unknown>;
    if (!conditionRuleMatched(record, values)) {
      continue;
    }
    const optionRule = (record.optionRule ||
      record.option_rule ||
      {}) as Record<string, unknown>;
    const nestedConstraints =
      optionRule.valueConstraints || optionRule.value_constraints;
    if (Array.isArray(nestedConstraints)) {
      for (const root of nestedConstraints) {
        collectValueConstraintDiagnostics(
          root,
          values,
          assignmentByKey,
          diagnostics,
        );
      }
    }
  }

  for (const option of schema.options || []) {
    const mode = String(option.required_mode || '').toUpperCase();
    if (mode !== 'CONDITIONAL' || !option.condition_expression) {
      continue;
    }
    if (
      !evaluateConditionExpressionString(option.condition_expression, values)
    ) {
      continue;
    }
    if (values[option.key] != null && String(values[option.key]).length > 0) {
      continue;
    }
    diagnostics.push({
      lineNumber: snapshot.startLine,
      startColumn: 1,
      endColumn: 2,
      message: `条件已满足（${option.condition_expression}），建议配置 \`${option.key}\``,
      severity: 'warning',
      optionKey: option.key,
    });
  }

  return diagnostics;
}

function collectValueConstraintDiagnostics(
  node: unknown,
  values: Record<string, string | null>,
  assignmentByKey: Map<string, PluginBlockAssignment>,
  diagnostics: OptionRuleDiagnostic[],
  depth = 0,
): void {
  if (!node || typeof node !== 'object' || depth > 32) {
    return;
  }
  let current: unknown = node;
  let currentDepth = depth;
  while (current && typeof current === 'object' && currentDepth <= 32) {
    const item = current as Record<string, unknown>;
    const optionKey = String(item.optionKey || item.option_key || '');
    if (optionKey) {
      const actual = values[optionKey];
      if (actual != null) {
        const operator = String(item.operator || 'EQUAL').toUpperCase();
        const expectValue = item.expectValue ?? item.expect_value;
        const compareKey = String(
          item.compareOptionKey || item.compare_option_key || '',
        );
        const compareActual = compareKey ? values[compareKey] : null;
        const ok = matchOperator(operator, actual, expectValue, compareActual);
        if (!ok) {
          const assignment = assignmentByKey.get(optionKey);
          const hints = describeFailedConstraint(item);
          if (assignment && hints) {
            const message = `\`${optionKey}\` ${hints}`;
            if (
              !diagnostics.some(
                (itemDiag) =>
                  itemDiag.lineNumber === assignment.lineNumber &&
                  itemDiag.message === message,
              )
            ) {
              diagnostics.push({
                lineNumber: assignment.lineNumber,
                startColumn: assignment.startColumn,
                endColumn: assignment.endColumn,
                message,
                severity: 'error',
                optionKey,
              });
            }
          }
        }
      }
    }
    if (item.and === false) {
      break;
    }
    current = item.next;
    currentDepth += 1;
  }
}

function describeFailedConstraint(item: Record<string, unknown>): string {
  const operator = String(item.operator || '').toUpperCase();
  const expectValue = item.expectValue ?? item.expect_value;
  const compareKey = String(
    item.compareOptionKey || item.compare_option_key || '',
  );
  switch (operator) {
    case 'GREATER_THAN':
      return compareKey
        ? `应 > ${compareKey}`
        : `应 > ${formatMetadataValue(expectValue)}`;
    case 'GREATER_OR_EQUAL':
      return compareKey
        ? `应 ≥ ${compareKey}`
        : `应 ≥ ${formatMetadataValue(expectValue)}`;
    case 'LESS_THAN':
    case 'FIELD_LESS_THAN':
      return compareKey
        ? `应 < ${compareKey}`
        : `应 < ${formatMetadataValue(expectValue)}`;
    case 'LESS_OR_EQUAL':
    case 'FIELD_LESS_OR_EQUAL':
      return compareKey
        ? `应 ≤ ${compareKey}`
        : `应 ≤ ${formatMetadataValue(expectValue)}`;
    case 'FIELD_GREATER_THAN':
      return compareKey ? `应 > ${compareKey}` : '值不满足约束';
    case 'FIELD_GREATER_OR_EQUAL':
      return compareKey ? `应 ≥ ${compareKey}` : '值不满足约束';
    case 'EQUAL':
      return `应为 ${formatMetadataValue(expectValue)}`;
    case 'NOT_EQUAL':
      return `不应为 ${formatMetadataValue(expectValue)}`;
    case 'NOT_BLANK':
      return '不能为空白';
    case 'NOT_EMPTY':
    case 'MAP_NOT_EMPTY':
      return '不能为空';
    case 'STARTS_WITH':
      return `应以 ${formatMetadataValue(expectValue)} 开头`;
    case 'CONTAINS':
      return `应包含 ${formatMetadataValue(expectValue)}`;
    case 'MATCHES':
      return `应匹配 ${formatMetadataValue(expectValue)}`;
    case 'EXTENSION':
      return String(
        item.extensionDescription ||
          item.extension_description ||
          '不满足自定义约束',
      );
    default:
      return '不满足值约束';
  }
}

function resolveBraceDepthBeforeLine(
  lines: string[],
  startLine: number,
  targetLineNumber: number,
  initialDepth: number,
): number {
  let depth = initialDepth;
  for (let lineNo = startLine + 1; lineNo < targetLineNumber; lineNo += 1) {
    const cleaned = (lines[lineNo - 1] || '').replace(/#.*$/, '');
    const opens = (cleaned.match(/\{/g) || []).length;
    const closes = (cleaned.match(/\}/g) || []).length;
    depth += opens - closes;
  }
  return depth;
}

export function resolveOptionKeyCompletionContext(
  content: string,
  lineNumber: number,
  column: number,
): {
  inKeyRegion: boolean;
  scope: 'env' | 'plugin' | null;
  prefix: string;
  snapshot: PluginBlockSnapshot | null;
  envSnapshot: EnvBlockSnapshot | null;
} {
  const lines = content.split('\n');
  const rawLine = lines[lineNumber - 1] || '';
  const line = rawLine.replace(/#.*$/, '');
  const trimmedLine = line.trim();
  const equalsIndex = line.indexOf('=');
  const before = line.slice(0, Math.max(0, column - 1));
  const prefixMatch = before.match(/(?:^|\s)([A-Za-z0-9_.-]*)$/);
  const prefix = prefixMatch?.[1] || '';

  const envSnapshot = extractEnvBlockSnapshot(content);
  if (
    envSnapshot &&
    lineNumber >= envSnapshot.startLine &&
    lineNumber <= envSnapshot.endLine
  ) {
    if (
      lineNumber === envSnapshot.startLine ||
      trimmedLine === '}' ||
      (equalsIndex >= 0 && column > equalsIndex + 1)
    ) {
      return {
        inKeyRegion: false,
        scope: 'env',
        prefix,
        snapshot: null,
        envSnapshot,
      };
    }
    const depthBeforeLine = resolveBraceDepthBeforeLine(
      lines,
      envSnapshot.startLine,
      lineNumber,
      1,
    );
    if (depthBeforeLine !== 1) {
      return {
        inKeyRegion: false,
        scope: 'env',
        prefix,
        snapshot: null,
        envSnapshot,
      };
    }
    return {
      inKeyRegion: true,
      scope: 'env',
      prefix,
      snapshot: null,
      envSnapshot,
    };
  }

  const snapshots = extractPluginBlockSnapshots(content);
  const snapshot =
    snapshots.find(
      (item) => lineNumber >= item.startLine && lineNumber <= item.endLine,
    ) || null;
  if (!snapshot) {
    return {
      inKeyRegion: false,
      scope: null,
      prefix: '',
      snapshot: null,
      envSnapshot: null,
    };
  }
  if (
    lineNumber === snapshot.startLine ||
    trimmedLine === '}' ||
    (equalsIndex >= 0 && column > equalsIndex + 1)
  ) {
    return {
      inKeyRegion: false,
      scope: 'plugin',
      prefix,
      snapshot,
      envSnapshot: null,
    };
  }
  const depthBeforeLine = resolveBraceDepthBeforeLine(
    lines,
    snapshot.startLine,
    lineNumber,
    2,
  );
  if (depthBeforeLine !== 2) {
    return {
      inKeyRegion: false,
      scope: 'plugin',
      prefix,
      snapshot,
      envSnapshot: null,
    };
  }
  return {
    inKeyRegion: true,
    scope: 'plugin',
    prefix,
    snapshot,
    envSnapshot: null,
  };
}

export function toOptionRuleAssistSchema(
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  cached: Record<string, any> | null | undefined,
  pluginType?: SyncPluginType | null,
): OptionRuleAssistSchema {
  if (!cached) {
    return {options: []};
  }
  const meta = cached.__schema_meta__ || {};
  const options: OptionRuleAssistOption[] = [];
  for (const [key, value] of Object.entries(cached)) {
    if (key === '__schema_meta__' || !value || typeof value !== 'object') {
      continue;
    }
    const item = value as Record<string, unknown>;
    const rawOrigins = item.origins;
    const rawDeclaredClasses = item.declared_classes || item.declaredClasses;
    options.push({
      key: String(item.key || key),
      required_mode: item.required_mode
        ? String(item.required_mode)
        : item.requiredMode
          ? String(item.requiredMode)
          : undefined,
      condition_expression: item.condition_expression
        ? String(item.condition_expression)
        : item.conditionExpression
          ? String(item.conditionExpression)
          : undefined,
      description: item.description ? String(item.description) : undefined,
      advanced: Boolean(item.advanced),
      origins: Array.isArray(rawOrigins)
        ? rawOrigins.map((entry) => String(entry))
        : undefined,
      declared_classes: Array.isArray(rawDeclaredClasses)
        ? rawDeclaredClasses.map((entry) => String(entry))
        : undefined,
    });
  }
  return {
    options: filterScopedAssistOptions(options, pluginType),
    value_constraints: Array.isArray(meta.value_constraints)
      ? meta.value_constraints
      : [],
    condition_rules: Array.isArray(meta.condition_rules)
      ? meta.condition_rules
      : [],
  };
}
