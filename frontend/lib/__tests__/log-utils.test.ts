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
import {detectLogLineLevel, filterLogLines} from '../log-utils';

describe('log-utils level filtering', () => {
  const sampleLines = [
    '2026-11-29 10:00:01 INFO [main] - starting engine',
    '2026-11-29 10:00:02 WARN [worker] - retrying connection',
    '2026-11-29 10:00:03 ERROR [worker] - java.lang.IllegalStateException: boom',
    '\tat org.apache.seatunnel.Engine.run(Engine.java:42)',
    'Caused by: java.io.IOException: broken pipe',
    '2026-11-29 10:00:04 INFO [main] - recovered',
  ];

  it('detects explicit log levels and keeps stack lines neutral', () => {
    expect(detectLogLineLevel(sampleLines[0])).toBe('info');
    expect(detectLogLineLevel(sampleLines[1])).toBe('warn');
    expect(detectLogLineLevel(sampleLines[2])).toBe('error');
    expect(detectLogLineLevel(sampleLines[3])).toBeNull();
    expect(detectLogLineLevel(sampleLines[4])).toBeNull();
  });

  it('filters ERROR lines while retaining attached Java stack traces', () => {
    const errors = filterLogLines(sampleLines, {level: 'error'});
    expect(errors).toEqual([
      sampleLines[2],
      sampleLines[3],
      sampleLines[4],
    ]);
  });

  it('filters WARN lines and combines with keyword filter', () => {
    expect(filterLogLines(sampleLines, {level: 'warn'})).toEqual([
      sampleLines[1],
    ]);
    expect(
      filterLogLines(sampleLines, {level: 'error', keyword: 'broken pipe'}),
    ).toEqual([sampleLines[4]]);
  });
});
