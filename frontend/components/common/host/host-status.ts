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

import {
  HostStatus,
  HostType,
  type HostInfo,
  type K8sAccessMode,
  type K8sConnectErrorCode,
  type K8sPermissionMode,
  type K8sRBACCheckItem,
} from '@/lib/services/host/types';

export function isLocalK8sHost(
  host: Pick<HostInfo, 'host_type' | 'k8s_auth_mode'> | null | undefined,
): boolean {
  return (
    host?.host_type === HostType.KUBERNETES &&
    host.k8s_auth_mode === 'in_cluster'
  );
}

export function isK8sCredentialExpired(
  host: Pick<HostInfo, 'host_type' | 'k8s_credential_expires_at'>,
): boolean {
  return (
    host.host_type === HostType.KUBERNETES &&
    getK8sCredentialExpiryState(host.k8s_credential_expires_at) === 'expired'
  );
}

export function getHostStatusBadgeVariant(
  host: Pick<HostInfo, 'host_type' | 'status' | 'k8s_credential_expires_at'>,
): 'default' | 'secondary' | 'destructive' | 'outline' {
  if (isK8sCredentialExpired(host)) {
    return 'destructive';
  }
  switch (host.status) {
    case HostStatus.CONNECTED:
      return 'default';
    case HostStatus.PENDING:
      return 'secondary';
    case HostStatus.OFFLINE:
      return 'outline';
    case HostStatus.ERROR:
      return 'destructive';
    default:
      return 'secondary';
  }
}

export function getHostStatusLabel(
  host: Pick<HostInfo, 'host_type' | 'status' | 'k8s_credential_expires_at'>,
  t: (key: string) => string,
): string {
  if (isK8sCredentialExpired(host)) {
    return t('host.statuses.credentialExpired');
  }
  if (
    host.status === HostStatus.PENDING &&
    host.host_type !== HostType.BARE_METAL
  ) {
    return t('host.statuses.pendingConnection');
  }
  // eslint-disable-next-line no-restricted-syntax
  return t(`host.statuses.${host.status}`);
}

export function getK8sPermissionModeLabel(
  mode: K8sPermissionMode | undefined,
  t: (key: string) => string,
): string {
  switch (mode) {
    case 'full':
      return t('host.k8sPermissionModeFull');
    case 'minimal':
      return t('host.k8sPermissionModeMinimal');
    case 'insufficient':
      return t('host.k8sPermissionModeInsufficient');
    default:
      return '-';
  }
}

export function getK8sConnectErrorHint(
  code: K8sConnectErrorCode | undefined,
  t: (key: string) => string,
): string {
  switch (code) {
    case 'timeout':
      return t('host.k8sGuide.errors.timeout');
    case 'tls_error':
      return t('host.k8sGuide.errors.tls_error');
    case 'unauthorized':
      return t('host.k8sGuide.errors.unauthorized');
    case 'unreachable':
      return t('host.k8sGuide.errors.unreachable');
    case 'invalid_config':
      return t('host.k8sGuide.errors.invalid_config');
    default:
      return t('host.k8sGuide.errors.unknown');
  }
}

export function getK8sAccessModeLabel(
  mode: K8sAccessMode | undefined,
  t: (key: string) => string,
): string {
  switch (mode) {
    case 'external':
      return t('host.k8sAccessModeExternal');
    case 'in_cluster':
    default:
      return t('host.k8sAccessModeInCluster');
  }
}

export function getK8sCredentialExpiryState(
  expiresAt?: string | null,
): 'expired' | 'expiring_soon' | 'valid' | 'unknown' {
  if (!expiresAt) {
    return 'unknown';
  }
  const ts = Date.parse(expiresAt);
  if (Number.isNaN(ts)) {
    return 'unknown';
  }
  const diff = ts - Date.now();
  if (diff <= 0) {
    return 'expired';
  }
  const thirtyDaysMs = 30 * 24 * 60 * 60 * 1000;
  if (diff <= thirtyDaysMs) {
    return 'expiring_soon';
  }
  return 'valid';
}

export function isK8sRbacRequired(item: Pick<K8sRBACCheckItem, 'scope'>): boolean {
  return !item.scope || item.scope === 'required';
}

export function getK8sRbacScopeLabel(
  scope: K8sRBACCheckItem['scope'],
  t: (key: string) => string,
): string {
  switch (scope) {
    case 'optional':
      return t('host.k8sRbacScopeOptional');
    case 'extended':
      return t('host.k8sRbacScopeExtended');
    case 'required':
    default:
      return t('host.k8sRbacScopeRequired');
  }
}
