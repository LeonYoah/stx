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

/**
 * Cluster Configuration Step Component
 * 集群安装配置步骤组件
 *
 * High-density configuration form for package source, ports, JVM, and runtime storage.
 * 紧凑高密度的安装配置表单，涵盖安装包源、端口映射、JVM 堆内存与运行时存储。
 */

'use client';

import React from 'react';
import {useTranslations} from 'next-intl';
import {Input} from '@/components/arc/input/input';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Button} from '@/components/arc/button/button';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {NeutralChip, SoftChip} from '@/components/common/layout';
import {
  CheckCircle2,
  Download,
  ExternalLink,
  HardDrive,
  Sliders,
} from 'lucide-react';
import {DeploymentMode} from '@/lib/services/cluster/types';
import {RuntimeAdvancedConfigCard} from '@/components/common/installer/RuntimeAdvancedConfigCard';
import {JavaHomePicker} from '@/components/common/java/JavaHomePicker';
import type {
  MirrorSource,
  PackageInfo,
  SeaTunnelVersionCapabilities,
} from '@/lib/services/installer/types';
import {
  MAX_HEAP_MB,
  MIN_HEAP_MB,
  heapFieldErrorKey,
  validateHeapSizeMB,
} from '@/lib/services/installer/heap';
import {RuntimeStorageSections} from './RuntimeStorageFields';
import {ClusterDeployConfig, HostWithRole} from './types';

interface ClusterConfigStepProps {
  /** Deploy config / 部署配置 */
  config: ClusterDeployConfig;
  /** Update config callback / 更新配置回调 */
  updateConfig: (updates: Partial<ClusterDeployConfig>) => void;
  /** Selected hosts / 已选主机 */
  selectedHosts: HostWithRole[];
  /** Local packages list / 本地包列表 */
  localPackages: PackageInfo[];
  /** Version capabilities / 版本能力 */
  versionCapabilities?: SeaTunnelVersionCapabilities | null;
  /** HTTP service supported / 是否支持 HTTP 服务 */
  httpServiceSupported: boolean;
  /** Event channel supported (SeaTunnel 3.0+) / 是否支持事件通道（SeaTunnel 3.0+） */
  eventChannelSupported: boolean;
  /** Mark the event-channel checkbox as user-controlled / 标记事件通道勾选已被用户改过 */
  onEventChannelUserSet: () => void;
  onHttpServiceUserSet: () => void;
  /** Apply checkpoint config to IMAP / 同步检查点配置到 IMAP */
  applyCheckpointToImap: () => void;
  /** Update one host JDK (AC1) / 更新单个主机 JDK（AC1） */
  setHostJavaHome: (
    hostId: number,
    javaHome: string,
    isAutoPrefill?: boolean,
  ) => void;
  /** Fill all selected hosts with one JDK (AC1a) / 一键填到全部已选主机（AC1a） */
  fillAllJavaHome: (javaHome: string) => void;
}

export function ClusterConfigStep({
  config,
  updateConfig,
  selectedHosts,
  localPackages,
  versionCapabilities,
  httpServiceSupported,
  eventChannelSupported,
  onEventChannelUserSet,
  onHttpServiceUserSet,
  applyCheckpointToImap,
  setHostJavaHome,
  fillAllJavaHome,
}: ClusterConfigStepProps) {
  const t = useTranslations();

  // Check if current version package is available locally / 检查当前版本的安装包是否在本地可用
  const currentPackage = localPackages.find(
    (pkg) => pkg.version === config.version,
  );
  const isPackageLocal = !!currentPackage;

  const hostMemoryBytes = selectedHosts
    .map((h) => h.host.total_memory)
    .filter((v): v is number => typeof v === 'number' && v > 0);
  const minHostMemory =
    hostMemoryBytes.length > 0 ? Math.min(...hostMemoryBytes) : undefined;

  const heapFieldError = (value: number) => {
    const code = validateHeapSizeMB(value, minHostMemory);
    return code ? t(heapFieldErrorKey(code)) : undefined;
  };

  return (
    <div className='h-full flex flex-col overflow-hidden'>
      <div className='flex-1 min-h-0 overflow-y-auto pr-4'>
        <div className='max-w-4xl mx-auto py-1'>
          {/* 1. Package Status & Mirror / 安装包就绪与镜像源 */}
          <section className='pb-4 flex flex-wrap items-center justify-between gap-3'>
            <div className='flex items-center gap-2.5 min-w-0'>
              <Download className='h-4 w-4 shrink-0 text-muted-foreground' />
              <div className='min-w-0'>
                <div className='flex items-center gap-2'>
                  <span className='text-xs font-semibold'>
                    {t('cluster.wizard.packageDistribution')}
                  </span>
                  {isPackageLocal ? (
                    <SoftChip tone='emerald'>
                      <CheckCircle2 className='h-3 w-3' aria-hidden />
                      {t('cluster.wizard.localPackageReady')}
                    </SoftChip>
                  ) : (
                    <SoftChip tone='amber'>
                      {t('cluster.wizard.downloadOnDeploy')}
                    </SoftChip>
                  )}
                </div>
                <p className='text-[11px] text-muted-foreground font-mono mt-0.5 tabular-nums'>
                  {isPackageLocal
                    ? `${currentPackage.file_name} (${(currentPackage.file_size / 1024 / 1024).toFixed(1)} MB)`
                    : t('cluster.wizard.packagePullOnDeploy', {
                        version: config.version,
                      })}
                </p>
              </div>
            </div>

            <div className='flex items-center gap-3 shrink-0'>
              {!isPackageLocal && (
                <div className='flex items-center gap-1.5'>
                  <span className='text-xs text-muted-foreground'>
                    {t('cluster.wizard.mirrorSourceLabel')}
                  </span>
                  <SegmentedControl
                    label={t('cluster.wizard.mirrorSourceLabel')}
                    value={config.mirror}
                    onValueChange={(value) =>
                      updateConfig({mirror: value as MirrorSource})
                    }
                    options={[
                      {value: 'aliyun', label: t('installer.aliyun')},
                      {value: 'huaweicloud', label: t('installer.huaweicloud')},
                      {value: 'apache', label: t('installer.apache')},
                    ]}
                  />
                </div>
              )}
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => window.open('/packages', '_blank')}
              >
                {t('cluster.wizard.packageManage')}
                <ExternalLink className='size-3' aria-hidden />
              </Button>
            </div>
          </section>

          {/* JDK path per host (AC1 / AC1a / AC1b) / 每主机 JDK 路径 */}
          {selectedHosts.length > 0 && (
            <section
              className='border-t-[0.5px] border-border/80 py-4'
              data-testid='cluster-wizard-jdk-card'
            >
              <div className='flex items-center justify-between gap-2 pb-2.5'>
                <h3 className='text-xs font-semibold text-foreground'>
                  {t('javaHome.label')}
                </h3>
                {selectedHosts.length > 1 && (
                  <Button
                    type='button'
                    variant='secondary'
                    size='sm'
                    onClick={() => {
                      const first = selectedHosts[0]?.javaHome || '';
                      fillAllJavaHome(first);
                    }}
                    data-testid='cluster-wizard-jdk-fill-all'
                  >
                    {t('javaHome.fillAll')}
                  </Button>
                )}
              </div>
              <div className='divide-y-[0.5px] divide-border/80'>
                {selectedHosts.map((h) => (
                  <div key={h.host.id} className='py-2.5 space-y-2'>
                    <div className='text-xs font-medium flex items-center gap-2'>
                      <span>{h.host.name}</span>
                      {h.host.ip_address && (
                        <NeutralChip className='font-mono tabular-nums'>
                          {h.host.ip_address}
                        </NeutralChip>
                      )}
                    </div>
                    <JavaHomePicker
                      id={`jdk-host-${h.host.id}`}
                      hostId={h.host.id}
                      value={h.javaHome || ''}
                      seatunnelVersion={config.version}
                      versionCapabilities={versionCapabilities}
                      onChange={({javaHome, isAutoPrefill}) =>
                        setHostJavaHome(h.host.id, javaHome, isAutoPrefill)
                      }
                    />
                  </div>
                ))}
              </div>
            </section>
          )}

          {/* 2. Ports & JVM / 端口与 JVM 资源 */}
          <section className='border-t-[0.5px] border-border/80 py-4 grid grid-cols-1 md:grid-cols-2 gap-6'>
            {/* Ports Config / 端口配置 */}
            <div className='space-y-2.5'>
              <h3 className='text-xs font-semibold flex items-center gap-1.5 text-foreground'>
                <Sliders className='h-3.5 w-3.5 text-muted-foreground' />
                {t('cluster.wizard.portMapping')}
              </h3>
              <div className='grid grid-cols-2 gap-2.5'>
                <Input
                  label={t('cluster.wizard.clusterCommPort')}
                  type='number'
                  value={config.clusterPort}
                  onChange={(e) =>
                    updateConfig({
                      clusterPort: parseInt(e.target.value) || 5801,
                    })
                  }
                  min={1024}
                  max={65535}
                  placeholder='5801'
                  className='font-mono text-xs tabular-nums'
                />
                {config.deploymentMode === DeploymentMode.SEPARATED && (
                  <Input
                    label={t('cluster.wizard.workerPort')}
                    type='number'
                    value={config.workerPort}
                    onChange={(e) =>
                      updateConfig({
                        workerPort: parseInt(e.target.value) || 5802,
                      })
                    }
                    min={1024}
                    max={65535}
                    placeholder='5802'
                    className='font-mono text-xs tabular-nums'
                  />
                )}
              </div>

              {/* HTTP Port / HTTP 端口 */}
              <div className='space-y-1.5 pt-2 border-t-[0.5px] border-border/80'>
                <Checkbox
                  checked={httpServiceSupported && config.runtime.enable_http}
                  disabled={!httpServiceSupported}
                  onCheckedChange={(checked) => {
                    onHttpServiceUserSet();
                    updateConfig({
                      runtime: {
                        ...config.runtime,
                        enable_http: checked === true,
                      },
                    });
                  }}
                  label={t('cluster.wizard.enableRestService')}
                />
                <Input
                  label={t('cluster.wizard.masterWebUiPort')}
                  type='number'
                  value={config.httpPort}
                  onChange={(e) =>
                    updateConfig({
                      httpPort: parseInt(e.target.value) || 8080,
                    })
                  }
                  min={1024}
                  max={65535}
                  placeholder='8080'
                  disabled={!httpServiceSupported || !config.runtime.enable_http}
                  className='font-mono text-xs tabular-nums'
                />
              </div>

              {eventChannelSupported && (
                <div className='pt-2 border-t-[0.5px] border-border/80'>
                  <Checkbox
                    data-testid='cluster-wizard-event-channel'
                    checked={config.runtime.enable_event_channel}
                    onCheckedChange={(checked) => {
                      onEventChannelUserSet();
                      updateConfig({
                        runtime: {
                          ...config.runtime,
                          enable_event_channel: checked === true,
                        },
                      });
                    }}
                    label={t('cluster.wizard.enableEventChannel')}
                  />
                </div>
              )}

              {/* stx-java-proxy Port / stx-java-proxy 端口 */}
              <div className='space-y-1.5 pt-2 border-t-[0.5px] border-border/80'>
                <p
                  className='text-[11px] leading-4 text-muted-foreground'
                  data-testid='cluster-wizard-java-proxy-desc'
                >
                  {t('installer.javaProxy.description')}
                </p>
                <Input
                  label={t('cluster.wizard.javaProxyPort')}
                  type='number'
                  value={config.javaProxyPort}
                  onChange={(e) =>
                    updateConfig({
                      javaProxyPort: parseInt(e.target.value) || 18080,
                    })
                  }
                  min={1024}
                  max={65535}
                  placeholder='18080'
                  className='font-mono text-xs tabular-nums'
                />
              </div>
            </div>

            {/* JVM Heap / JVM 堆内存（单位 MB 写进 label） */}
            <div className='space-y-2.5'>
              <h3 className='text-xs font-semibold flex items-center gap-1.5 text-foreground'>
                <HardDrive className='h-3.5 w-3.5 text-muted-foreground' />
                {t('cluster.wizard.jvmHeapConfigMb')}
              </h3>
              {config.deploymentMode === DeploymentMode.HYBRID ? (
                <Input
                  label={t('cluster.wizard.hybridNodeHeap')}
                  type='number'
                  value={config.jvm.hybrid_heap_size || ''}
                  onChange={(e) =>
                    updateConfig({
                      jvm: {
                        ...config.jvm,
                        hybrid_heap_size: parseInt(e.target.value, 10) || 0,
                      },
                    })
                  }
                  min={MIN_HEAP_MB}
                  max={MAX_HEAP_MB}
                  step={64}
                  error={heapFieldError(config.jvm.hybrid_heap_size)}
                  className='font-mono text-xs tabular-nums'
                />
              ) : (
                <div className='grid grid-cols-2 gap-2.5'>
                  <Input
                    label={t('cluster.wizard.masterHeap')}
                    type='number'
                    value={config.jvm.master_heap_size || ''}
                    onChange={(e) =>
                      updateConfig({
                        jvm: {
                          ...config.jvm,
                          master_heap_size: parseInt(e.target.value, 10) || 0,
                        },
                      })
                    }
                    min={MIN_HEAP_MB}
                    max={MAX_HEAP_MB}
                    step={64}
                    error={heapFieldError(config.jvm.master_heap_size)}
                    className='font-mono text-xs tabular-nums'
                  />
                  <Input
                    label={t('cluster.wizard.workerHeap')}
                    type='number'
                    value={config.jvm.worker_heap_size || ''}
                    onChange={(e) =>
                      updateConfig({
                        jvm: {
                          ...config.jvm,
                          worker_heap_size: parseInt(e.target.value, 10) || 0,
                        },
                      })
                    }
                    min={MIN_HEAP_MB}
                    max={MAX_HEAP_MB}
                    step={64}
                    error={heapFieldError(config.jvm.worker_heap_size)}
                    className='font-mono text-xs tabular-nums'
                  />
                </div>
              )}
            </div>
          </section>

          {/* 3. Runtime Engine Settings / 运行时高级引擎配置（向导内默认折叠） */}
          <RuntimeAdvancedConfigCard
            compact
            defaultCollapsed
            version={config.version}
            capabilities={versionCapabilities}
            runtime={config.runtime}
            onChange={(updates) =>
              updateConfig({
                runtime: {...config.runtime, ...updates},
              })
            }
          />

          <RuntimeStorageSections
            checkpoint={config.checkpoint}
            imap={config.imap}
            onChangeCheckpoint={(next) => updateConfig({checkpoint: next})}
            onChangeImap={(next) => updateConfig({imap: next})}
            onApplyCheckpointToImap={applyCheckpointToImap}
            showLocalFileWarning={selectedHosts.length > 1}
          />
        </div>
      </div>
    </div>
  );
}

export default ClusterConfigStep;
