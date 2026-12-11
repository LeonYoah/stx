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

import fs from 'node:fs';
import path from 'node:path';
import {describe, expect, it} from 'vitest';
import {
  DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS,
  DEFAULT_SEATUNNEL_APP_SA,
  looksTruncatedK8sToken,
  renderControlPlaneK8sRbacYaml,
  renderHelmControlPlaneGrantCommand,
  renderK8sCleanupCommand,
  renderK8sExportKubeconfigCommand,
  renderK8sGenerateKubeconfigCommand,
  renderK8sTokenCommand,
  renderKubectlApplyHeredocCommand,
  renderNamespaceGrantYAML,
  renderSeaTunnelAppRunnerK8sRbacYaml,
  renderSeaTunnelRunnerK8sRbacYaml,
  sanitizeK8sKubeconfig,
  sanitizeK8sToken,
} from '../k8s-rbac-templates';

describe('k8s-rbac-templates', () => {
  it('renderControlPlaneK8sRbacYaml emits pure single-namespace control-plane RBAC with zero runner SA, ClusterRole, or proxy rules', () => {
    const yaml = renderControlPlaneK8sRbacYaml('seatunnel-prod', 'ops-stx');
    expect(yaml).not.toContain('ClusterRole');
    expect(yaml).not.toContain('seatunnel-runner');
    expect(yaml).toContain('name: ops-stx');
    expect(yaml).toContain('name: ops-stx-role');
    expect(yaml).toContain('name: ops-stx-binding');
    expect(yaml).toContain('namespace: seatunnel-prod');
    expect(yaml).not.toContain('services/proxy');
    expect(yaml).not.toContain('pods/proxy');
    expect(yaml).not.toContain('"delete"');
    expect(yaml).not.toContain('resources: ["secrets"]');
    expect(yaml).not.toContain('resources: ["jobs"]');
    expect(yaml).not.toContain('resources: ["events"]');
  });

  it('renderControlPlaneK8sRbacYaml grants job/pod/service reclaim delete for appSubmit while gating workload/configmap/secret delete behind includeDeleteRules', () => {
    const appOnly = renderControlPlaneK8sRbacYaml('ns-a', 'stx-mgr', {
      includeAppSubmitRules: true,
    });
    expect(appOnly).toContain('verbs: ["get", "list", "create", "update", "patch"]');
    expect(appOnly).toContain('resources: ["replicasets"]');
    expect(appOnly).toContain('apiGroups: ["batch"]');
    expect(appOnly).toContain('resources: ["jobs"]');
    expect(appOnly).toContain('verbs: ["get", "list", "create", "patch", "delete"]');
    expect(appOnly).toContain('verbs: ["delete", "deletecollection"]');
    expect(appOnly).toContain('resources: ["services"]\n    verbs: ["delete"]');
    expect(appOnly).toContain('resources: ["events"]');
    expect(appOnly).toContain('resources: ["secrets"]');
    expect(appOnly).toContain('verbs: ["get", "create", "delete"]');
    expect(appOnly).not.toContain('persistentvolumeclaims');
    expect(appOnly).not.toContain('services/proxy');
    expect(appOnly).not.toContain('pods/proxy');
    expect(appOnly).not.toContain('resources: ["statefulsets", "deployments"]\n    verbs: ["delete"]');
    expect(appOnly).not.toContain('resources: ["services", "configmaps"]\n    verbs: ["delete"]');

    const expanded = renderControlPlaneK8sRbacYaml('ns-a', 'stx-mgr', {
      includeDeleteRules: true,
      includeSecretRules: true,
      includeAppSubmitRules: true,
    });
    expect(expanded).not.toContain('seatunnel-runner');
    expect(expanded).not.toContain('services/proxy');
    expect(expanded).not.toContain('pods/proxy');
    expect(expanded).toContain('verbs: ["delete"]');
    expect(expanded).toContain('verbs: ["delete", "deletecollection"]');
    expect(expanded).toContain('resources: ["secrets"]');
    expect(expanded).toContain('apiGroups: ["batch"]');
    expect(expanded).toContain('resources: ["jobs"]');
    expect(expanded).toContain('resources: ["events"]');
  });

  it('renderSeaTunnelAppRunnerK8sRbacYaml emits standalone Application runner RBAC with STIP-41 minimal permissions and zero proxy/ClusterRole rules', () => {
    const yaml = renderSeaTunnelAppRunnerK8sRbacYaml('app-ns', '');
    expect(yaml).toContain(`name: ${DEFAULT_SEATUNNEL_APP_SA}`);
    expect(yaml).toContain('namespace: app-ns');
    expect(yaml).toContain('resources: ["pods"]');
    expect(yaml).toContain('verbs: ["get", "list", "watch", "create", "delete", "deletecollection"]');
    expect(yaml).toContain('apiGroups: ["batch"]');
    expect(yaml).toContain('resources: ["jobs"]');
    expect(yaml).toContain('verbs: ["get"]');
    expect(yaml).not.toContain('ClusterRole');
    expect(yaml).not.toContain('services/proxy');
    expect(yaml).not.toContain('pods/proxy');
    expect(yaml).not.toContain('deployments');
  });

  it('stays 1:1 rule-aligned with backend internal/pkg/k8s/rbac_templates.go', () => {
    const goFile = path.resolve(
      process.cwd(),
      '../internal/pkg/k8s/rbac_templates.go',
    );
    const goSource = fs.readFileSync(goFile, 'utf8');
    const extractRules = (yamlText: string) =>
      yamlText
        .split('\n')
        .map((line) => line.trim())
        .filter(
          (line) =>
            line.startsWith('- apiGroups:') ||
            line.startsWith('resources:') ||
            line.startsWith('verbs:'),
        );

    const goFuncBody = (fnName: string) => {
      const start = goSource.indexOf(`func ${fnName}(`);
      expect(start).toBeGreaterThan(-1);
      const next = goSource.indexOf('\nfunc ', start + 1);
      return next > -1 ? goSource.slice(start, next) : goSource.slice(start);
    };

    const fullControlPlaneTs = renderControlPlaneK8sRbacYaml('ns-x', 'mgr-x', {
      includeDeleteRules: true,
      includeSecretRules: true,
      includeAppSubmitRules: true,
    });
    expect(extractRules(fullControlPlaneTs)).toEqual(
      extractRules(
        goFuncBody('RenderMinimalRBACYAMLWithOptions') +
          goFuncBody('writeManagerRoleRules'),
      ),
    );
    expect(extractRules(renderSeaTunnelRunnerK8sRbacYaml('ns-x', 'run-x'))).toEqual(
      extractRules(goFuncBody('RenderSeaTunnelRunnerRBACYAML')),
    );
    expect(extractRules(renderSeaTunnelAppRunnerK8sRbacYaml('ns-x', 'app-x'))).toEqual(
      extractRules(goFuncBody('RenderSeaTunnelAppRunnerRBACYAML')),
    );
  });

  it('keeps DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS aligned with deploy/helm/stx/values.yaml', () => {
    const valuesFile = path.resolve(
      process.cwd(),
      '../deploy/helm/stx/values.yaml',
    );
    const valuesSource = fs.readFileSync(valuesFile, 'utf8');
    const rbacBlockMatch = valuesSource.match(/^rbac:\n((?:  .*\n?)*)/m);
    expect(rbacBlockMatch).not.toBeNull();
    const rbacBlock = rbacBlockMatch![1];

    const readBool = (key: string) => {
      const m = rbacBlock.match(new RegExp(`^  ${key}:\\s*(true|false)\\s*$`, 'm'));
      expect(m, `missing rbac.${key} in values.yaml`).not.toBeNull();
      return m![1] === 'true';
    };

    expect(DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS).toEqual({
      includeDeleteRules: true,
      includeSecretRules: false,
      includeAppSubmitRules: false,
    });
    expect(DEFAULT_K8S_RBAC_TEMPLATE_OPTIONS).toEqual({
      includeDeleteRules: readBool('allowDelete'),
      includeSecretRules: readBool('allowSecrets'),
      includeAppSubmitRules: readBool('allowApplication'),
    });
  });

  it('renderNamespaceGrantYAML emits Role+RoleBinding only, no ServiceAccount doc, no proxy subresources, subject namespaced to the release namespace', () => {
    const yaml = renderNamespaceGrantYAML('seatunnel-prod', 'stx-system', 'stx', {
      includeDeleteRules: true,
      includeSecretRules: true,
      includeAppSubmitRules: true,
    });
    expect(yaml).not.toContain('\nkind: ServiceAccount\n');
    expect(yaml).not.toContain('pods/proxy');
    expect(yaml).not.toContain('services/proxy');
    expect(yaml).toContain('kind: Role\n');
    expect(yaml).toContain('kind: RoleBinding');
    expect(yaml).toContain('name: stx-role');
    expect(yaml).toContain('namespace: seatunnel-prod');
    expect(yaml).toContain('    name: stx\n    namespace: stx-system');
    expect(yaml).toContain('resources: ["secrets"]');
    expect(yaml).toContain('apiGroups: ["batch"]');

    const minimal = renderNamespaceGrantYAML('seatunnel-prod', 'stx-system', 'stx');
    expect(minimal).not.toContain('resources: ["secrets"]');
    expect(minimal).not.toContain('resources: ["jobs"]');
    expect(minimal).toContain('resources: ["replicasets"]');
  });

  it('renderNamespaceGrantYAML matches the Go RenderNamespaceGrantYAML snapshot byte for byte', () => {
    const expected = `apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: stx-role
  namespace: seatunnel-prod
rules:
  # --- Core runtime and deployment permissions ---
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: ["metrics.k8s.io"]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
  - apiGroups: [""]
    resources: ["services", "configmaps"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: [""]
    resources: ["serviceaccounts"]
    verbs: ["get", "list"]
  - apiGroups: ["apps"]
    resources: ["statefulsets", "deployments"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: ["apps"]
    resources: ["replicasets"]
    verbs: ["get", "list"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: stx-binding
  namespace: seatunnel-prod
subjects:
  - kind: ServiceAccount
    name: stx
    namespace: stx-system
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: stx-role
`;
    expect(
      renderNamespaceGrantYAML('seatunnel-prod', 'stx-system', 'stx'),
    ).toBe(expected);
  });

  it('renderSeaTunnelRunnerK8sRbacYaml emits standalone read-only runner RBAC isolated from control-plane rules', () => {
    const yaml = renderSeaTunnelRunnerK8sRbacYaml('seatunnel-prod', 'custom-runner');
    expect(yaml).not.toContain('ClusterRole');
    expect(yaml).not.toContain('stx-manager');
    expect(yaml).toContain('name: custom-runner');
    expect(yaml).toContain('name: custom-runner-role');
    expect(yaml).toContain('name: custom-runner-binding');
    expect(yaml).toContain('namespace: seatunnel-prod');
    expect(yaml).toContain('resources: ["endpoints", "pods", "services"]');
    expect(yaml).toContain('verbs: ["get", "list", "watch"]');
    expect(yaml).not.toContain('deployments');
    expect(yaml).not.toContain('statefulsets');
    expect(yaml).not.toContain('secrets');
    expect(yaml).not.toContain('"delete"');
  });

  it('defaults blank inputs to seatunnel, stx-manager, and seatunnel-runner', () => {
    const cpYaml = renderControlPlaneK8sRbacYaml('  ', ' ');
    expect(cpYaml).toContain('namespace: seatunnel');
    expect(cpYaml).toContain('name: stx-manager');
    const runnerYaml = renderSeaTunnelRunnerK8sRbacYaml('', '  ');
    expect(runnerYaml).toContain('namespace: seatunnel');
    expect(runnerYaml).toContain('name: seatunnel-runner');
  });

  it('renders token and kubeconfig commands with custom manager SA', () => {
    expect(renderK8sTokenCommand('ns-a', 'ops-stx')).toBe(
      'kubectl -n ns-a create token ops-stx --duration=87600h',
    );
    expect(renderK8sExportKubeconfigCommand()).toBe(
      'kubectl config view --raw --flatten --minify',
    );
    const kcCmd = renderK8sGenerateKubeconfigCommand('ns-a', 'ops-stx');
    expect(kcCmd).toContain('create token ops-stx --duration=87600h');
    expect(kcCmd).toContain('certificate-authority-data');
    expect(kcCmd).toContain('namespace: ns-a');
    expect(kcCmd).toContain('cat <<EOF > stx-kubeconfig.yaml');
  });

  it('sanitizes terminal-wrapped kubeconfig token and certificate-authority-data without altering clean YAML', () => {
    const validJwt = `${'a'.repeat(40)}.${'b'.repeat(80)}.${'c'.repeat(60)}`;
    const caData = 'LS0tLS1CRUdJTiBDRVJUSUZJQ0FURS0tLS0tCk1JSURDekNDQWZPZ0F3SUJBZ0lCQURBTkJna3Foa2lHOXcwQkFRc0ZBREFWTVJNd0VRWURWUVFERXdwcmRXSmw=';
    const wrapped = `apiVersion: v1\r\nkind: Config\r\nclusters:\r\n- name: stx\r\n  cluster:\r\n    server: https://10.0.0.1:6443\r\n    certificate-authority-data: ${caData.slice(0, 32)}\r\n${caData.slice(32, 70)}\r\n  ${caData.slice(70)}\r\nusers:\r\n- name: stx-manager\r\n  user:\r\n    token: ${validJwt.slice(0, 45)}\n${validJwt.slice(45, 110)}\n${validJwt.slice(110)}\n---\n`;
    const cleaned = sanitizeK8sKubeconfig(wrapped);
    expect(cleaned).toContain(`certificate-authority-data: ${caData}`);
    expect(cleaned).toContain(`token: ${validJwt}`);
    expect(cleaned).toContain('\n---\n');
  });

  it('renders heredoc kubectl apply and deduplicated Helm control-plane grant commands', () => {
    const applyCmd = renderKubectlApplyHeredocCommand('kind: Role\nmetadata:\n  name: demo');
    expect(applyCmd).toBe("kubectl apply -f - <<'EOF'\nkind: Role\nmetadata:\n  name: demo\nEOF");

    const helmCmd = renderHelmControlPlaneGrantCommand({
      releaseNamespace: 'stx-system',
      targetNamespaces: ['seatunnel-a', 'seatunnel-b', 'seatunnel-a'],
      includeDeleteRules: true,
      includeSecretRules: false,
      includeAppSubmitRules: true,
    });
    expect(helmCmd).toContain('helm upgrade stx oci://ghcr.io/leonyoah/charts/stx -n stx-system --reuse-values');
    expect(helmCmd).toContain('--set "rbac.targetNamespaces={seatunnel-a,seatunnel-b}"');
    expect(helmCmd).toContain('--set rbac.allowDelete=true');
    expect(helmCmd).not.toContain('allowSecrets=true');
    expect(helmCmd).toContain('--set rbac.allowApplication=true');
  });

  it('sanitizes wrapped tokens and flags truncated tokens', () => {
    const validJwt = `${'a'.repeat(40)}.${'b'.repeat(80)}.${'c'.repeat(60)}`;
    expect(sanitizeK8sToken(`  ${validJwt.slice(0, 50)}\n${validJwt.slice(50)}\r\n`)).toBe(
      validJwt,
    );
    expect(looksTruncatedK8sToken(validJwt)).toBe(false);
    expect(looksTruncatedK8sToken('only-signature-segment')).toBe(true);
    expect(looksTruncatedK8sToken('')).toBe(false);
  });

  it('renderK8sCleanupCommand omits runner SA by default and appends clusterrole or runner only when opted in', () => {
    const defaultCleanup = renderK8sCleanupCommand('seatunnel-min', 'stx-manager');
    expect(defaultCleanup).toContain('kubectl -n seatunnel-min delete rolebinding stx-manager-binding');
    expect(defaultCleanup).not.toContain('seatunnel-runner');
    expect(defaultCleanup).not.toContain('clusterrolebinding');

    const fullAndRunnerCleanup = renderK8sCleanupCommand('seatunnel-full', 'ops-stx', {
      includeClusterRole: true,
      runnerServiceAccount: 'custom-runner',
      includeRunner: true,
    });
    expect(fullAndRunnerCleanup).toContain('kubectl delete clusterrolebinding ops-stx-cluster-binding');
    expect(fullAndRunnerCleanup).toContain('kubectl delete clusterrole ops-stx-cluster-role');
    expect(fullAndRunnerCleanup).toContain('kubectl -n seatunnel-full delete serviceaccount custom-runner');
  });
});
