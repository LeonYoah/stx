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

import {RetentionToolbarButton} from '@/components/common/admin/retention/RetentionToolbarButton';
import {useState, useEffect, useCallback} from 'react';
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {
  EnvironmentFilterSelect,
  environmentFilterToParam,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {Separator} from '@/components/ui/separator';
import {toast} from '@/lib/toast';
import {Search} from 'lucide-react';
import {
  AnimatedRefreshCwIcon as RefreshCw,
} from '@/components/icons/animated';
import {motion} from 'motion/react';
import {easeOut} from 'motion';
import {WorkspaceHeader} from '@/components/common/layout';
import services from '@/lib/services';
import {
  CommandLogInfo,
  CommandStatus,
  ListCommandLogsRequest,
} from '@/lib/services/audit/types';
import {CommandTable} from './CommandTable';
import {CommandDetail} from './CommandDetail';

const DEFAULT_PAGE_SIZE = 10;
const ENV_FILTERS: readonly EnvironmentFilterValue[] = [
  'prod',
  'test',
  'dev',
  'unset',
];

function parseEnvironmentFilter(raw: string | null): EnvironmentFilterValue {
  const normalized = (raw ?? '').trim().toLowerCase();
  if ((ENV_FILTERS as readonly string[]).includes(normalized)) {
    return normalized as EnvironmentFilterValue;
  }
  return 'all';
}

export function CommandMain() {
  const t = useTranslations();
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();

  const [commands, setCommands] = useState<CommandLogInfo[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [currentPage, setCurrentPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);

  const [searchCommandId, setSearchCommandId] = useState('');
  const [filterEnvironment, setFilterEnvironment] =
    useState<EnvironmentFilterValue>(() =>
      parseEnvironmentFilter(searchParams.get('environment')),
    );
  const [filterStatus, setFilterStatus] = useState<string>('all');
  const [filterCommandType, setFilterCommandType] = useState<string>('all');

  const [isDetailOpen, setIsDetailOpen] = useState(false);
  const [selectedCommand, setSelectedCommand] = useState<CommandLogInfo | null>(
    null,
  );

  useEffect(() => {
    setFilterEnvironment(
      parseEnvironmentFilter(searchParams.get('environment')),
    );
  }, [searchParams]);

  const updateEnvironmentUrl = useCallback(
    (nextEnv: EnvironmentFilterValue) => {
      const next = new URLSearchParams(searchParams.toString());
      const param = environmentFilterToParam(nextEnv);
      if (param) {
        next.set('environment', param);
      } else {
        next.delete('environment');
      }
      const search = next.toString();
      router.replace(search ? `${pathname}?${search}` : pathname, {
        scroll: false,
      });
    },
    [pathname, router, searchParams],
  );

  const handleEnvironmentChange = useCallback(
    (nextEnv: EnvironmentFilterValue) => {
      setFilterEnvironment(nextEnv);
      setCurrentPage(1);
      updateEnvironmentUrl(nextEnv);
    },
    [updateEnvironmentUrl],
  );

  const loadCommands = useCallback(async () => {
    setLoading(true);
    try {
      const params: ListCommandLogsRequest = {
        current: currentPage,
        size: pageSize,
        lite: 1,
        command_id: searchCommandId || undefined,
        environment: environmentFilterToParam(filterEnvironment),
        status:
          filterStatus !== 'all' ? (filterStatus as CommandStatus) : undefined,
        command_type:
          filterCommandType !== 'all' ? filterCommandType : undefined,
      };

      const result = await services.audit.getCommandLogsSafe(params);

      if (result.success && result.data) {
        setCommands(result.data.commands || []);
        setTotal(result.data.total || 0);
      } else {
        toast.error(result.error || t('audit.loadCommandsError'));
        setCommands([]);
        setTotal(0);
      }
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('audit.loadCommandsError'),
      );
      setCommands([]);
      setTotal(0);
    } finally {
      setLoading(false);
    }
  }, [
    currentPage,
    pageSize,
    searchCommandId,
    filterEnvironment,
    filterStatus,
    filterCommandType,
    t,
  ]);

  useEffect(() => {
    loadCommands();
  }, [loadCommands]);

  const handleSearch = () => {
    setCurrentPage(1);
    loadCommands();
  };

  const handleRefresh = () => {
    loadCommands();
  };

  const handlePageChange = (page: number) => {
    setCurrentPage(page);
  };

  const handleViewDetail = (command: CommandLogInfo) => {
    setSelectedCommand(command);
    setIsDetailOpen(true);
    void services.audit.getCommandLogSafe(command.id).then((result) => {
      if (result.success && result.data) {
        setSelectedCommand((current) =>
          current?.id === command.id ? result.data! : current,
        );
      }
    });
  };

  const handleClearFilters = () => {
    setSearchCommandId('');
    setFilterEnvironment('all');
    setFilterStatus('all');
    setFilterCommandType('all');
    setCurrentPage(1);
    updateEnvironmentUrl('all');
  };

  const totalPages = Math.ceil(total / pageSize);

  const containerVariants = {
    hidden: {opacity: 0},
    visible: {
      opacity: 1,
      transition: {
        duration: 0.5,
        staggerChildren: 0.1,
        ease: easeOut,
      },
    },
  };

  const itemVariants = {
    hidden: {opacity: 0, y: 20},
    visible: {
      opacity: 1,
      y: 0,
      transition: {duration: 0.6, ease: easeOut},
    },
  };

  return (
    <motion.div
      className='space-y-6'
      initial='hidden'
      animate='visible'
      variants={containerVariants}
    >
      <motion.div variants={itemVariants}>
        <WorkspaceHeader
          iconKey='commands'
          title={t('audit.commandsTitle')}
          subtitle={t('audit.commandsDescription')}
          actions={
            <div className='flex gap-2'>
              <RetentionToolbarButton domain='command_logs' />
              <Button variant='outline' onClick={handleRefresh}>
                <RefreshCw className='h-4 w-4 mr-2' />
                {t('common.refresh')}
              </Button>
            </div>
          }
        />
      </motion.div>

      <Separator />

      <motion.div
        className='flex flex-wrap gap-4 items-end'
        variants={itemVariants}
      >
        <div className='flex-1 min-w-[200px] max-w-sm'>
          <Input
            placeholder={t('audit.searchCommandPlaceholder')}
            value={searchCommandId}
            onChange={(e) => setSearchCommandId(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && handleSearch()}
          />
        </div>

        <EnvironmentFilterSelect
          value={filterEnvironment}
          onValueChange={handleEnvironmentChange}
          ariaLabel={t('audit.envFilter')}
          dataTestId='command-env-filter'
        />

        <Select
          value={filterStatus}
          onValueChange={(value) => {
            setFilterStatus(value);
            setCurrentPage(1);
          }}
        >
          <SelectTrigger className='w-[150px]'>
            <SelectValue placeholder={t('audit.status')} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value='all'>{t('audit.allStatuses')}</SelectItem>
            <SelectItem value={CommandStatus.PENDING}>
              {t('audit.statuses.pending')}
            </SelectItem>
            <SelectItem value={CommandStatus.RUNNING}>
              {t('audit.statuses.running')}
            </SelectItem>
            <SelectItem value={CommandStatus.SUCCESS}>
              {t('audit.statuses.success')}
            </SelectItem>
            <SelectItem value={CommandStatus.FAILED}>
              {t('audit.statuses.failed')}
            </SelectItem>
            <SelectItem value={CommandStatus.CANCELLED}>
              {t('audit.statuses.cancelled')}
            </SelectItem>
          </SelectContent>
        </Select>

        <Select
          value={filterCommandType}
          onValueChange={(value) => {
            setFilterCommandType(value);
            setCurrentPage(1);
          }}
        >
          <SelectTrigger className='w-[150px]'>
            <SelectValue placeholder={t('audit.commandType')} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value='all'>{t('audit.allTypes')}</SelectItem>
            <SelectItem value='PRECHECK'>{t('audit.types.precheck')}</SelectItem>
            <SelectItem value='INSTALL'>{t('audit.types.install')}</SelectItem>
            <SelectItem value='UNINSTALL'>
              {t('audit.types.uninstall')}
            </SelectItem>
            <SelectItem value='START'>{t('audit.types.start')}</SelectItem>
            <SelectItem value='STOP'>{t('audit.types.stop')}</SelectItem>
            <SelectItem value='RESTART'>{t('audit.types.restart')}</SelectItem>
          </SelectContent>
        </Select>

        <Button variant='outline' onClick={handleSearch}>
          <Search className='h-4 w-4 mr-2' />
          {t('common.search')}
        </Button>

        <Button variant='ghost' onClick={handleClearFilters}>
          {t('common.clearFilters')}
        </Button>
      </motion.div>

      <motion.div variants={itemVariants}>
        <CommandTable
          commands={commands}
          loading={loading}
          hasEnvFilter={filterEnvironment !== 'all'}
          currentPage={currentPage}
          totalPages={totalPages}
          total={total}
          pageSize={pageSize}
          onPageChange={handlePageChange}
          onPageSizeChange={(size) => {
            setPageSize(size);
            setCurrentPage(1);
          }}
          onViewDetail={handleViewDetail}
        />
      </motion.div>

      {selectedCommand && (
        <CommandDetail
          open={isDetailOpen}
          onOpenChange={setIsDetailOpen}
          command={selectedCommand}
        />
      )}
    </motion.div>
  );
}
