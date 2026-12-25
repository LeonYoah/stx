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

import {mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import path from 'node:path';
import {afterEach, describe, expect, it} from 'vitest';
import {
  allSpecs,
  assertNoOrphanSpecs,
  findOrphanSpecs,
  selectSpecs,
  smokeExcludedSpecs,
} from '../select-e2e-specs.mjs';

const tempDirs: string[] = [];

afterEach(() => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop();
    if (dir) {
      rmSync(dir, {recursive: true, force: true});
    }
  }
});

describe('select-e2e-specs', () => {
  it('registers all k8s and diagnostics templates and excludes k8s-engine-real from smoke', () => {
    const expectedTemplates = [
      'e2e/k8s-host-onboarding-template.spec.ts',
      'e2e/k8s-cluster-app-isolation-template.spec.ts',
      'e2e/diagnostics-errors-template.spec.ts',
      'e2e/diagnostics-inspections-template.spec.ts',
      'e2e/diagnostics-policies-template.spec.ts',
    ];
    for (const spec of expectedTemplates) {
      expect(allSpecs).toContain(spec);
      expect(smokeExcludedSpecs.has(spec)).toBe(false);
    }
    expect(smokeExcludedSpecs.has('e2e/k8s-engine-real.spec.ts')).toBe(true);
    expect(allSpecs).not.toContain('e2e/k8s-engine-real.spec.ts');
  });

  it('matches k8s group for k8s/host/cluster-K8s/lib changes', () => {
    const k8sComponentPaths = [
      'frontend/components/common/k8s/K8sImagePicker.tsx',
      'frontend/components/common/host/HostMain.tsx',
      'frontend/components/common/cluster/K8sAppTemplateDialog.tsx',
      'frontend/lib/k8s-rbac-templates.ts',
      'frontend/e2e/k8s-host-onboarding-template.spec.ts',
      'frontend/e2e/k8s-cluster-app-isolation-template.spec.ts',
    ];

    for (const filePath of k8sComponentPaths) {
      const result = selectSpecs([filePath]);
      expect(result.mode).toBe('selected');
      expect(result.matchedGroups).toContain('k8s');
      expect(result.specs).toEqual(
        expect.arrayContaining([
          'e2e/k8s-host-onboarding-template.spec.ts',
          'e2e/k8s-cluster-app-isolation-template.spec.ts',
        ]),
      );
    }
  });

  it('matches diagnostics group for component, service, page, and template spec changes', () => {
    const diagnosticsPaths = [
      'frontend/components/common/diagnostics/DiagnosticsWorkspace.tsx',
      'frontend/lib/services/diagnostics/diagnostics.service.ts',
      'frontend/app/(main)/diagnostics/page.tsx',
      'frontend/e2e/diagnostics-errors-template.spec.ts',
      'frontend/e2e/diagnostics-inspections-template.spec.ts',
      'frontend/e2e/diagnostics-policies-template.spec.ts',
    ];

    for (const filePath of diagnosticsPaths) {
      const result = selectSpecs([filePath]);
      expect(result.mode).toBe('selected');
      expect(result.matchedGroups).toContain('diagnostics');
      expect(result.specs).toEqual(
        expect.arrayContaining([
          'e2e/diagnostics-errors-template.spec.ts',
          'e2e/diagnostics-inspections-template.spec.ts',
          'e2e/diagnostics-policies-template.spec.ts',
        ]),
      );
    }
  });

  it('returns none for non-matching files and ignores smoke-excluded real specs', () => {
    expect(selectSpecs(['internal/apps/sync/service.go'])).toEqual({
      mode: 'none',
      specs: [],
      matchedGroups: [],
    });
    expect(selectSpecs(['frontend/e2e/k8s-engine-real.spec.ts'])).toEqual({
      mode: 'none',
      specs: [],
      matchedGroups: [],
    });
  });

  it('leaves cross-version self-upgrade to the isolated Linux job', () => {
    const spec = 'e2e/self-upgrade-cross-version.spec.ts';
    expect(smokeExcludedSpecs.has(spec)).toBe(true);
    expect(allSpecs).not.toContain(spec);
    expect(selectSpecs([`frontend/${spec}`]).specs).not.toContain(spec);
  });

  it('passes orphan guard on disk and rejects unregistered .spec.ts files', () => {
    expect(findOrphanSpecs()).toEqual([]);
    expect(() => assertNoOrphanSpecs()).not.toThrow();

    const tempDir = mkdtempSync(path.join(tmpdir(), 'stx-e2e-orphan-'));
    tempDirs.push(tempDir);

    writeFileSync(path.join(tempDir, 'auth.setup.ts'), '');
    writeFileSync(path.join(tempDir, 'dashboard.spec.ts'), '');
    writeFileSync(
      path.join(tempDir, 'k8s-host-onboarding-template.spec.ts'),
      '',
    );
    expect(findOrphanSpecs(tempDir)).toEqual([]);
    expect(() => assertNoOrphanSpecs(tempDir)).not.toThrow();

    writeFileSync(path.join(tempDir, 'unregistered-orphan.spec.ts'), '');
    expect(findOrphanSpecs(tempDir)).toEqual([
      'e2e/unregistered-orphan.spec.ts',
    ]);
    expect(() => assertNoOrphanSpecs(tempDir)).toThrow(
      /e2e\/unregistered-orphan\.spec\.ts/,
    );
  });
});
