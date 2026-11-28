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
  defaultAppEnableHazelcastRestV1,
  nextEventChannelEnabled,
  supportsAppMasterHttpV2,
} from '@/lib/seatunnel-version';

describe('nextEventChannelEnabled', () => {
  it('defaults on for a supported version until the user changes it', () => {
    expect(nextEventChannelEnabled(true, false, false)).toBe(true);
    expect(nextEventChannelEnabled(true, true, false)).toBe(true);
  });

  it('keeps an explicit user choice on supported versions', () => {
    expect(nextEventChannelEnabled(true, false, true)).toBe(false);
    expect(nextEventChannelEnabled(true, true, true)).toBe(true);
  });

  it('turns the switch off when the version cannot use the channel', () => {
    expect(nextEventChannelEnabled(false, true, false)).toBe(false);
    expect(nextEventChannelEnabled(false, true, true)).toBe(false);
  });
});

describe('nextEventChannelEnabled 复用于 enable_http 版本切换', () => {
  it('切到不支持版本强制 false，切回支持版本且用户未手动改过时恢复默认 true', () => {
    const offIn238 = nextEventChannelEnabled(false, true, false);
    expect(offIn238).toBe(false);
    expect(nextEventChannelEnabled(true, offIn238, false)).toBe(true);
    expect(nextEventChannelEnabled(true, false, true)).toBe(false);
  });
});

describe('supportsAppMasterHttpV2', () => {
  it('returns true strictly for SeaTunnel versions greater than 3.1.0', () => {
    expect(supportsAppMasterHttpV2(undefined)).toBe(false);
    expect(supportsAppMasterHttpV2('')).toBe(false);
    expect(supportsAppMasterHttpV2('latest')).toBe(false);
    expect(supportsAppMasterHttpV2('2.3.13')).toBe(false);
    expect(supportsAppMasterHttpV2('3.0.0')).toBe(false);
    expect(supportsAppMasterHttpV2('3.1')).toBe(false);
    expect(supportsAppMasterHttpV2('3.1.0')).toBe(false);
    expect(supportsAppMasterHttpV2('v3.1.0')).toBe(false);
    expect(supportsAppMasterHttpV2('3.1.0-SNAPSHOT')).toBe(false);

    expect(supportsAppMasterHttpV2('3.1.1')).toBe(true);
    expect(supportsAppMasterHttpV2('v3.1.1')).toBe(true);
    expect(supportsAppMasterHttpV2('3.1.1-SNAPSHOT')).toBe(true);
    expect(supportsAppMasterHttpV2('3.1.9')).toBe(true);
    expect(supportsAppMasterHttpV2('3.2.0')).toBe(true);
    expect(supportsAppMasterHttpV2('4.0.0')).toBe(true);
  });
});

describe('defaultAppEnableHazelcastRestV1', () => {
  it('defaults true for 3.1.0 and older or empty versions and false above 3.1.0', () => {
    expect(defaultAppEnableHazelcastRestV1(undefined)).toBe(true);
    expect(defaultAppEnableHazelcastRestV1('')).toBe(true);
    expect(defaultAppEnableHazelcastRestV1('2.3.13')).toBe(true);
    expect(defaultAppEnableHazelcastRestV1('3.1.0')).toBe(true);
    expect(defaultAppEnableHazelcastRestV1('v3.1.0')).toBe(true);
    expect(defaultAppEnableHazelcastRestV1('3.1.1')).toBe(false);
    expect(defaultAppEnableHazelcastRestV1('3.2.0')).toBe(false);
    expect(defaultAppEnableHazelcastRestV1('4.0.0')).toBe(false);
  });
});
