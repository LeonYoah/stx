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

export type LogLevelFilter = 'all' | 'warn' | 'error';

export function splitLogLines(logs: string): string[] {
  let normalized = String(logs || '')
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n');
  if (!normalized.includes('\n') && normalized.includes('\\n')) {
    normalized = normalized.split('\\n').join('\n');
  }
  return normalized.split('\n').filter((line) => line.trim() !== '');
}

export function buildDisplayLogLines(logs: string, maxLines: number): string[] {
  const lines = splitLogLines(logs);
  if (lines.length <= maxLines) {
    return lines;
  }
  return lines.slice(lines.length - maxLines);
}

const ERROR_TOKEN_RE = /(?:^|[\s[("':,])(ERROR|FATAL)(?:$|[\s\])"':,])/i;
const WARN_TOKEN_RE = /(?:^|[\s[("':,])(WARN|WARNING)(?:$|[\s\])"':,])/i;
const INFO_TOKEN_RE = /(?:^|[\s[("':,])(INFO|DEBUG|TRACE)(?:$|[\s\])"':,])/i;
const STACK_CONTINUATION_RE = /^(?:\s+at\s+|\s*\.\.\.\s+\d+\s+more\b|Caused by:|Suppressed:|\t)/;

export function detectLogLineLevel(line: string): 'error' | 'warn' | 'info' | null {
  if (STACK_CONTINUATION_RE.test(line)) {
    return null;
  }
  if (ERROR_TOKEN_RE.test(line)) {
    return 'error';
  }
  if (WARN_TOKEN_RE.test(line)) {
    return 'warn';
  }
  if (INFO_TOKEN_RE.test(line)) {
    return 'info';
  }
  return null;
}

export function filterLogLines(
  lines: string[],
  options: {level?: LogLevelFilter; keyword?: string},
): string[] {
  const level = options.level ?? 'all';
  const normalizedKeyword = (options.keyword ?? '').trim().toLowerCase();

  let levelFiltered = lines;
  if (level !== 'all') {
    const matched: string[] = [];
    let inMatchedBlock = false;
    for (const line of lines) {
      const detected = detectLogLineLevel(line);
      if (detected === level) {
        matched.push(line);
        inMatchedBlock = true;
      } else if (detected === null && inMatchedBlock) {
        matched.push(line);
      } else {
        inMatchedBlock = false;
      }
    }
    levelFiltered = matched;
  }

  if (!normalizedKeyword) {
    return levelFiltered;
  }
  return levelFiltered.filter((line) =>
    line.toLowerCase().includes(normalizedKeyword),
  );
}

export function getLogLineClass(line: string): string {
  const upper = line.toUpperCase();
  if (upper.includes(' ERROR ') || upper.includes('ERROR')) {
    return 'text-red-600 dark:text-red-400';
  }
  if (upper.includes(' WARN ') || upper.includes('WARNING')) {
    return 'text-amber-600 dark:text-amber-400';
  }
  return 'text-muted-foreground';
}
