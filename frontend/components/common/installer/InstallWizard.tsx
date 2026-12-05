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

'use client';

import {useState, useCallback, useEffect} from 'react';
import {useTranslations} from 'next-intl';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {Button} from '@/components/ui/button';
import {Progress} from '@/components/ui/progress';
import {cn} from '@/lib/utils';
import {ChevronLeft, ChevronRight, CircleCheck, Loader2} from 'lucide-react';
import {AnimatedXIcon as X} from '@/components/icons/animated';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import services from '@/lib/services';
import {
  heapNextDisabledKey,
  validateHeapSizeMB,
} from '@/lib/services/installer/heap';
import {
  useInstallWizard,
  usePrecheck,
  useInstallation,
} from '@/hooks/use-installer';
import {PrecheckStep} from './PrecheckStep';
import {ConfigStep} from './ConfigStep';
import {PluginSelectStep} from './PluginSelectStep';
import {InstallStep} from './InstallStep';
import {CompleteStep} from './CompleteStep';
import type {
  PrecheckResult,
  InstallationStatus,
} from '@/lib/services/installer/types';
import {isSeatunnelVersionAtLeast} from '@/lib/seatunnel-version';

export type WizardStepType =
  | 'precheck'
  | 'config'
  | 'plugins'
  | 'install'
  | 'complete';

interface StepConfig {
  id: WizardStepType;
  titleKey: string;

  descKey?: string;
}

const WIZARD_STEPS: StepConfig[] = [
  {
    id: 'precheck',
    titleKey: 'installer.precheck',
    descKey: 'installer.precheckDesc',
  },
  {
    id: 'config',
    titleKey: 'installer.configuration',
    descKey: 'installer.configurationDesc',
  },
  {
    id: 'plugins',
    titleKey: 'installer.pluginSelection',
  },
  {
    id: 'install',
    titleKey: 'installer.installation',
    descKey: 'installer.installationDesc',
  },
  {
    id: 'complete',
    titleKey: 'installer.complete',
    descKey: 'installer.completeDesc',
  },
];

interface InstallWizardProps {

  open: boolean;

  onOpenChange: (open: boolean) => void;

  hostId: number | string;

  hostName?: string;

  clusterId?: number | string;

  onComplete?: (status: InstallationStatus) => void;

  initialVersion?: string;

  initialInstallDir?: string;

  initialClusterPort?: number;

  initialHttpPort?: number;
}

export function InstallWizard({
  open,
  onOpenChange,
  hostId,
  hostName,
  clusterId,
  onComplete,
  initialVersion,
  initialInstallDir,
  initialClusterPort,
  initialHttpPort,
}: InstallWizardProps) {
  const t = useTranslations();
  const [currentStepIndex, setCurrentStepIndex] = useState(0);
  const [precheckResult, setPrecheckResult] = useState<PrecheckResult | null>(
    null,
  );
  const [installationStarted, setInstallationStarted] = useState(false);
  const [hostMemoryBytes, setHostMemoryBytes] = useState<number | undefined>();

  const [hostMemoryLoading, setHostMemoryLoading] = useState(false);

  const {config, updateConfig, resetWizard, buildInstallRequest} =
    useInstallWizard();

  useEffect(() => {
    if (!open) {
      return;
    }
    let cancelled = false;
    const id = Number(hostId);
    if (!Number.isFinite(id) || id <= 0) {
      setHostMemoryBytes(undefined);
      setHostMemoryLoading(false);
      return;
    }
    setHostMemoryLoading(true);
    void services.host.getHostSafe(id).then((result) => {
      if (cancelled) {
        return;
      }
      if (result.success && result.data?.total_memory) {
        setHostMemoryBytes(result.data.total_memory);
      } else {
        setHostMemoryBytes(undefined);
      }
      setHostMemoryLoading(false);
    });
    return () => {
      cancelled = true;
    };
  }, [open, hostId]);

  const {
    result: precheckData,
    loading: precheckLoading,
    error: precheckError,
    runPrecheck,
    reset: resetPrecheck,
  } = usePrecheck(hostId);

  const {
    status: installStatus,
    loading: installLoading,
    error: installError,
    startInstallation,
    retryStep,
    cancelInstallation,
    refresh: refreshInstallStatus,
  } = useInstallation(hostId);

  useEffect(() => {
    if (initialVersion) {
      updateConfig({version: initialVersion});
    }
  }, [initialVersion, updateConfig]);

  useEffect(() => {
    if (initialInstallDir) {
      updateConfig({installDir: initialInstallDir});
    }
  }, [initialInstallDir, updateConfig]);

  useEffect(() => {
    if (initialHttpPort) {
      updateConfig({httpPort: initialHttpPort});
    }
  }, [initialHttpPort, updateConfig]);

  useEffect(() => {
    if (initialClusterPort) {
      updateConfig({clusterPort: initialClusterPort});
    }
  }, [initialClusterPort, updateConfig]);

  useEffect(() => {
    if (clusterId) {
      updateConfig({clusterId: String(clusterId)});
    }
  }, [clusterId, updateConfig]);

  useEffect(() => {
    if (precheckData) {
      setPrecheckResult(precheckData);
    }
  }, [precheckData]);

  useEffect(() => {
    if (installStatus?.status === 'success') {
      setCurrentStepIndex(4);
      onComplete?.(installStatus);
    }
  }, [installStatus?.status, installStatus, onComplete]);

  const currentStep = WIZARD_STEPS[currentStepIndex];

  const progress = ((currentStepIndex + 1) / WIZARD_STEPS.length) * 100;

  const proceedBlockReason = useCallback((): string | null => {
    const hasProfileSelectionIssue = (
      config.connector.selected_plugins || []
    ).some(
      (pluginName) =>
        pluginName === 'jdbc' &&
        (config.connector.selected_plugin_profiles?.[pluginName] || [])
          .length === 0,
    );

    switch (currentStep.id) {
      case 'precheck':
        return precheckResult?.overall_status === 'passed' ||
          precheckResult?.overall_status === 'warning'
          ? null
          : t('installer.precheckFailed');
      case 'config': {
        if (!config.version) {
          return t('installer.selectVersion');
        }
        if (config.installMode === 'offline' && !config.packagePath) {
          return t('installer.selectPackage');
        }
        const heapValues =
          config.deploymentMode === 'hybrid'
            ? [config.jvm.hybrid_heap_size]
            : [config.jvm.master_heap_size, config.jvm.worker_heap_size];
        for (const value of heapValues) {
          const heapCode = validateHeapSizeMB(value, hostMemoryBytes);
          if (heapCode) {
            return t(heapNextDisabledKey(heapCode));
          }
        }
        return null;
      }
      case 'plugins':
        return hasProfileSelectionIssue
          ? t('cluster.wizard.nextDisabledJdbc')
          : null;
      case 'install':
        return installStatus?.status === 'success' ? null : '';
      case 'complete':
        return null;
      default:
        return '';
    }
  }, [
    currentStep.id,
    precheckResult,
    config,
    installStatus,
    hostMemoryBytes,
    t,
  ]);

  const nextBusy =
    precheckLoading ||
    installLoading ||
    (currentStep.id === 'config' && hostMemoryLoading);
  const nextValidationReason = nextBusy ? null : proceedBlockReason();
  const nextValidationBlocked = nextValidationReason !== null;

  const handleNext = useCallback(async () => {
    if (currentStep.id === 'plugins') {
      try {
        const request = buildInstallRequest();
        await startInstallation(request);
        setCurrentStepIndex(3);
        setInstallationStarted(true);
      } catch (err) {
        console.error('Failed to start installation:', err);
      }
    } else if (currentStepIndex < WIZARD_STEPS.length - 1) {
      setCurrentStepIndex(currentStepIndex + 1);
    }
  }, [
    currentStep.id,
    currentStepIndex,
    buildInstallRequest,
    startInstallation,
  ]);

  const handlePrevious = useCallback(() => {
    if (
      currentStepIndex > 0 &&
      currentStep.id !== 'install' &&
      currentStep.id !== 'complete'
    ) {
      setCurrentStepIndex(currentStepIndex - 1);
    }
  }, [currentStepIndex, currentStep.id]);

  const handleClose = useCallback(() => {
    if (installationStarted && installStatus?.status === 'running') {

      if (!confirm(t('installer.confirmCancelInstallation'))) {
        return;
      }
      cancelInstallation();
    }
    resetWizard();
    resetPrecheck();
    setPrecheckResult(null);
    setCurrentStepIndex(0);
    setInstallationStarted(false);
    onOpenChange(false);
  }, [
    installationStarted,
    installStatus,
    t,
    cancelInstallation,
    resetWizard,
    resetPrecheck,
    onOpenChange,
  ]);

  const handleRunPrecheck = useCallback(async () => {
    const supportsHTTPService = isSeatunnelVersionAtLeast(
      config.version,
      '2.3.9',
    );
    const ports =
      supportsHTTPService && config.runtime.enable_http
        ? [config.clusterPort, config.httpPort, config.javaProxyPort]
        : [config.clusterPort, config.javaProxyPort];
    try {
      await runPrecheck({
        min_memory_mb: 2048,
        min_cpu_cores: 2,
        min_disk_space_mb: 5120,
        install_dir: config.installDir || undefined,
        ports,
        target_version: config.version || undefined,
      });
    } catch (err) {
      console.error('Precheck failed:', err);
    }
  }, [
    config.clusterPort,
    config.httpPort,
    config.javaProxyPort,
    config.installDir,
    config.runtime.enable_http,
    config.version,
    runPrecheck,
  ]);

  const renderStepContent = () => {
    switch (currentStep.id) {
      case 'precheck':
        return (
          <PrecheckStep
            result={precheckResult}
            loading={precheckLoading}
            error={precheckError}
            onRunPrecheck={handleRunPrecheck}
          />
        );
      case 'config':
        return (
          <ConfigStep
            config={config}
            onConfigChange={updateConfig}
            hostIds={[hostId]}
            hostMemoryBytes={hostMemoryBytes}
          />
        );
      case 'plugins':
        return (
          <div className='space-y-4'>
            {installError ? (
              <div
                className='rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive'
                data-testid='install-start-error'
              >
                {installError}
              </div>
            ) : null}
            <PluginSelectStep
              version={config.version}
              mirror={config.mirror}
              onMirrorChange={(mirror) => updateConfig({mirror})}
              selectedPlugins={config.connector.selected_plugins || []}
              selectedPluginProfiles={
                config.connector.selected_plugin_profiles || {}
              }
              onPluginsChange={(plugins: string[]) => {
                const selectedPluginSet = new Set(plugins);
                const nextProfiles = Object.fromEntries(
                  Object.entries(
                    config.connector.selected_plugin_profiles || {},
                  ).filter(([pluginName]) => selectedPluginSet.has(pluginName)),
                );
                updateConfig({
                  connector: {
                    ...config.connector,
                    install_connectors: plugins.length > 0,
                    selected_plugins: plugins,
                    selected_plugin_profiles: nextProfiles,
                  },
                });
              }}
              onPluginProfilesChange={(pluginName, profileKeys) =>
                updateConfig({
                  connector: {
                    ...config.connector,
                    selected_plugin_profiles: {
                      ...(config.connector.selected_plugin_profiles || {}),
                      [pluginName]: profileKeys,
                    },
                  },
                })
              }
            />
          </div>
        );
      case 'install':
        return (
          <InstallStep
            hostId={hostId}
            status={installStatus}
            loading={installLoading}
            error={installError}
            onRetry={retryStep}
            onCancel={cancelInstallation}
            onRefresh={refreshInstallStatus}
          />
        );
      case 'complete':
        return (
          <CompleteStep
            status={installStatus}
            hostId={hostId}
            hostName={hostName}
            clusterId={clusterId}
            selectedPlugins={config.connector.selected_plugins || []}
            onClose={handleClose}
          />
        );
      default:
        return null;
    }
  };

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent
        data-testid='install-wizard-dialog'
        className='sm:max-w-4xl max-h-[90vh] overflow-hidden flex flex-col'

        {...(currentStep.descKey ? {} : {'aria-describedby': undefined})}
      >
        <DialogHeader>
          <DialogTitle className='flex items-center gap-2'>
            {t('installer.installWizard')}
            {hostName && (
              <span className='text-muted-foreground font-normal'>
                - {hostName}
              </span>
            )}
          </DialogTitle>
          {currentStep.descKey ? (
            <DialogDescription>{t(currentStep.descKey)}</DialogDescription>
          ) : null}
        </DialogHeader>

        <div className='py-4'>
          <div className='flex items-center justify-between mb-2'>
            {WIZARD_STEPS.map((step, index) => (
              <div
                key={step.id}
                className={cn(
                  'flex items-center',
                  index < WIZARD_STEPS.length - 1 && 'flex-1',
                )}
              >

                <div
                  className={cn(
                    'flex items-center justify-center w-8 h-8 rounded-full border-2 transition-colors',
                    index < currentStepIndex &&
                      'bg-primary border-primary text-primary-foreground',
                    index === currentStepIndex && 'border-primary text-primary',
                    index > currentStepIndex &&
                      'border-muted-foreground/30 text-muted-foreground/50',
                  )}
                >
                  {index < currentStepIndex ? (
                    <CircleCheck className='h-5 w-5' />
                  ) : index === currentStepIndex &&
                    (installLoading || precheckLoading) ? (
                    <Loader2 className='h-4 w-4 animate-spin' />
                  ) : (
                    <span className='text-sm font-medium'>{index + 1}</span>
                  )}
                </div>

                <span
                  className={cn(

                    'ml-2 text-sm font-medium hidden sm:inline whitespace-nowrap',
                    index === currentStepIndex && 'text-primary',
                    index !== currentStepIndex && 'text-muted-foreground',
                  )}
                >
                  {t(step.titleKey)}
                </span>

                {index < WIZARD_STEPS.length - 1 && (
                  <div
                    className={cn(
                      'flex-1 h-0.5 mx-4',
                      index < currentStepIndex
                        ? 'bg-primary'
                        : 'bg-muted-foreground/30',
                    )}
                  />
                )}
              </div>
            ))}
          </div>
          <Progress value={progress} className='h-1' />
        </div>

        <div
          className='flex-1 overflow-y-auto min-h-[400px] py-4'
          data-testid={`install-wizard-step-${currentStep.id}`}
        >
          {renderStepContent()}
        </div>

        <div className='flex items-center justify-between pt-4 border-t'>
          <Button
            variant='outline'
            onClick={handlePrevious}
            data-testid='install-wizard-previous'
            disabled={
              currentStepIndex === 0 ||
              currentStep.id === 'install' ||
              currentStep.id === 'complete'
            }
          >
            <ChevronLeft className='h-4 w-4 mr-1' />
            {t('common.previous')}
          </Button>

          <div className='flex items-center gap-2'>
            {currentStep.id !== 'complete' && (
              <Button variant='ghost' onClick={handleClose}>
                <X className='h-4 w-4 mr-1' />
                {t('common.cancel')}
              </Button>
            )}

            {currentStep.id === 'complete' ? (
              <Button onClick={handleClose}>{t('common.close')}</Button>
            ) : currentStep.id === 'install' ? null : (
              <DisabledReasonTooltip reason={nextValidationReason}>
                <Button
                  onClick={() => {
                    if (nextBusy || nextValidationBlocked) {
                      return;
                    }
                    void handleNext();
                  }}
                  data-testid='install-wizard-next'
                  disabled={nextBusy}
                  aria-disabled={
                    !nextBusy && nextValidationBlocked ? 'true' : undefined
                  }
                  className={
                    !nextBusy && nextValidationBlocked
                      ? 'opacity-60'
                      : undefined
                  }
                >
                  {currentStep.id === 'plugins' ? (
                    <>
                      {t('installer.startInstallation')}
                      <ChevronRight className='h-4 w-4 ml-1' />
                    </>
                  ) : (
                    <>
                      {t('common.next')}
                      <ChevronRight className='h-4 w-4 ml-1' />
                    </>
                  )}
                </Button>
              </DisabledReasonTooltip>
            )}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

export default InstallWizard;
