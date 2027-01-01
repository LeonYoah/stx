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

import {withAppBasePath} from '@/lib/app-path';
import type * as Monaco from 'monaco-editor';
import type {useTranslations} from 'next-intl';
import type {
  RuntimeStorageCheckpointInspectJobConfig,
  RuntimeStorageCheckpointInspectResult,
} from '@/lib/services/cluster/types';
import type {
  CreateSyncTaskRequest,
  SyncCuratedTemplateView,
  SyncFormat,
  SyncGlobalVariable,
  SyncJobInstance,
  SyncJobListSubmitSpec,
  SyncJobSummary,
  SyncJobListParams,
  SyncJobStatus,
  SyncJSON,
  SyncTaskJobCleanup,
  SyncPluginFactoryInfo,
  SyncPluginType,
  SyncPreviewDataset,
  SyncTask,
  SyncTaskAccessLevel,
  SyncTaskTreeNode,
} from '@/lib/services/sync';
export type {SyncTaskTreeNode, SyncTask};

export type DraftSaveStatus = 'idle' | 'saving' | 'saved' | 'error';
import type {CustomVariableItem} from './CustomVariableDialog';
import type {TaskScheduleValue} from './TaskScheduleSidebarPanel';
import {formatDateTimeTz} from '@/lib/timezone';
import {supportsAppMasterHttpV2} from '@/lib/seatunnel-version';
import {isReservedBuiltinVariableKey} from './builtin-time-variables';
import type {MetricTableAlignment} from './metric-table-alignment';

export interface EditorState {
  id?: number;
  parentId?: number;
  name: string;
  description: string;
  clusterId: string;
  contentFormat: SyncFormat;
  content: string;
  definition: SyncJSON;
  currentVersion: number;
  unpublishedChanges?: boolean;
  status: string;
  createdBy?: number;
  canEdit?: boolean;
  canRun?: boolean;
  isOwner?: boolean;
  isCollaborator?: boolean;
  isPublic?: boolean;
  accessLevel?: SyncTaskAccessLevel;
}

export interface TreeContextMenuState {
  open: boolean;
  x: number;
  y: number;
  kind: 'root' | 'folder' | 'file';
  node: SyncTaskTreeNode | null;
}

export interface TreeDialogState {
  open: boolean;
  action: 'create-folder' | 'create-file' | 'rename' | 'move' | 'delete' | null;
  targetNode: SyncTaskTreeNode | null;
  name: string;
  targetParentId: number | null;
}

export interface OpenFileTab {
  id: number;
  name: string;
}

export interface EditorDraftState {
  editor: EditorState;
  customVariableRows: VariableRow[];
  dirty: boolean;
  baselineEditor: EditorState;
  baselineCustomVariableRows: VariableRow[];
}

export interface PersistedWorkspaceTabs {
  openTabIds: number[];
  activeTabId: number | null;
}

export type VariableRow = CustomVariableItem;

export interface VariableDraft {
  key: string;
  value: string;
}

export interface PreviewRunDialogState {
  open: boolean;
  rowLimit: string;
  timeoutMinutes: string;
}

export type ErrorCategory =
  | 'connector'
  | 'schema'
  | 'network'
  | 'auth'
  | 'syntax'
  | 'runtime'
  | 'general';

export interface UserFacingErrorState {
  title: string;
  description: string;
  category?: ErrorCategory;
  suggestion?: string;
  raw?: string;
  action?: {label: string; href: string};
}

const ENGINE_CONNECTOR_MISSING_PATTERN =
  /Unable to create a (source|sink|transform) for identifier '([^']+)'/i;

const CAUSED_BY_SPLIT = /\s*\|?\s*caused by:/i;
const PLUGIN_ABSENT_PATTERNS = [
  /could not find any factor/i,
  /no factory found for identifier/i,
  /pluginidentifier[^\n]*not found/i,
  /not found[^\n]*(?:factor|plugin)|(?:factor|plugin)[^\n]*not found/i,
  /连接器未安装/,
];

export interface ConnectorMissingInfo {
  pluginType: 'source' | 'sink' | 'transform';
  identifier: string;
}

export function parseConnectorMissingError(
  message: string,
  errorCode?: string,
): ConnectorMissingInfo | null {
  const match = ENGINE_CONNECTOR_MISSING_PATTERN.exec(message);
  if (match) {
    const segments = message.split(CAUSED_BY_SPLIT);
    if (
      segments.length > 1 &&
      !segments.some((segment) =>
        PLUGIN_ABSENT_PATTERNS.some((pattern) => pattern.test(segment)),
      )
    ) {
      return null;
    }
    return {
      pluginType: match[1].toLowerCase() as ConnectorMissingInfo['pluginType'],
      identifier: match[2],
    };
  }
  if (errorCode === 'connector_missing') {
    return {pluginType: 'sink', identifier: ''};
  }
  return null;
}

export type RightSidebarTab =
  | 'settings'
  | 'templates'
  | 'schedule'
  | 'versions'
  | 'globals';
export type BottomConsoleTab = 'jobs' | 'logs' | 'preview' | 'checkpoint';
export type ExecutionMode = 'cluster' | 'local';
export type LogFilterMode = 'all' | 'warn' | 'error';
export type AnalysisPendingKind = 'dag' | 'test_connections';

export type PendingActionKind =
  | 'dag'
  | 'preview'
  | 'test_connections'
  | 'run'
  | 'stop'
  | 'recover';

export interface TemplatePluginItem {
  value: string;
  label: string;
  origin?: string;
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any -- 选项元数据为后端动态 schema / dynamic backend schema
export type OptionMetadataMap = Record<string, any>;

export type PluginEnumCatalogMap = Partial<
  Record<SyncPluginType | 'env', Record<string, OptionMetadataMap>>
>;

export type MetricGroupKey =
  | 'read'
  | 'write'
  | 'throughput'
  | 'latency'
  | 'status'
  | 'other';

export const LOG_CHUNK_BASE_BYTES = 64 * 1024;
export const LOG_CHUNK_MAX_BYTES = 1024 * 1024;
export const EXPANDED_LOG_CHUNK_BASE_BYTES = 256 * 1024;
export const EXPANDED_LOG_CHUNK_MAX_BYTES = 2 * 1024 * 1024;
export const JOB_LOG_TAIL_PRESETS = [500, 1000, 2000, 5000, 10000] as const;
export const JOB_LOG_TAIL_STEPS = [2000, 5000, 10000] as const;
export const DEFAULT_JOB_LOG_TAIL_LINES = JOB_LOG_TAIL_STEPS[0];
export const MAX_JOB_LOG_TAIL_LINES =
  JOB_LOG_TAIL_STEPS[JOB_LOG_TAIL_STEPS.length - 1];
export const WORKSPACE_TABS_STORAGE_KEY = 'data-sync-studio:workspace-tabs';

export const STUDIO_LAYOUT_STORAGE_KEY = 'stx_studio_layout_prefs';

export type StudioLayoutPrefs = {
  leftCollapsed: boolean;
  rightCollapsed: boolean;
  leftWidth: number;
  rightWidth: number;
  consoleHeight: number;
};

export const STUDIO_LEFT_WIDTH_MIN = 180;
export const STUDIO_LEFT_WIDTH_MAX = 420;
export const STUDIO_RAIL_WIDTH = 40;
export const STUDIO_RIGHT_WIDTH_MIN = 280;
export const STUDIO_RIGHT_WIDTH_MAX = 560;
export const STUDIO_CONSOLE_HEIGHT_MIN = 140;
export const STUDIO_CONSOLE_HEIGHT_MAX = 560;
export const STUDIO_CONSOLE_HEIGHT_COMPACT = 260;
export const STUDIO_CONSOLE_HEIGHT_EXPANDED = 390;
export const DEFAULT_STUDIO_LAYOUT_PREFS: StudioLayoutPrefs = {
  leftCollapsed: false,
  rightCollapsed: true,
  leftWidth: 240,
  rightWidth: 360,
  consoleHeight: STUDIO_CONSOLE_HEIGHT_COMPACT,
};

export function clampStudioLeftWidth(value: number): number {
  return Math.min(
    STUDIO_LEFT_WIDTH_MAX,
    Math.max(STUDIO_LEFT_WIDTH_MIN, Math.round(value)),
  );
}

export function clampStudioRightWidth(value: number): number {
  return Math.min(
    STUDIO_RIGHT_WIDTH_MAX,
    Math.max(STUDIO_RIGHT_WIDTH_MIN, Math.round(value)),
  );
}

export function clampStudioConsoleHeight(value: number): number {
  return Math.min(
    STUDIO_CONSOLE_HEIGHT_MAX,
    Math.max(STUDIO_CONSOLE_HEIGHT_MIN, Math.round(value)),
  );
}

function readStoredSize(
  value: unknown,
  fallback: number,
  clamp: (next: number) => number,
): number {
  return typeof value === 'number' && Number.isFinite(value)
    ? clamp(value)
    : fallback;
}

export function readStudioLayoutPrefs(
  storage?: Pick<Storage, 'getItem'> | null,
): StudioLayoutPrefs {
  const store =
    storage ?? (typeof window !== 'undefined' ? window.localStorage : null);
  if (!store) {
    return {...DEFAULT_STUDIO_LAYOUT_PREFS};
  }
  try {
    const raw = store.getItem(STUDIO_LAYOUT_STORAGE_KEY);
    if (!raw) {
      return {...DEFAULT_STUDIO_LAYOUT_PREFS};
    }
    const parsed = JSON.parse(raw) as Partial<StudioLayoutPrefs>;
    return {
      leftCollapsed:
        typeof parsed.leftCollapsed === 'boolean'
          ? parsed.leftCollapsed
          : DEFAULT_STUDIO_LAYOUT_PREFS.leftCollapsed,
      rightCollapsed:
        typeof parsed.rightCollapsed === 'boolean'
          ? parsed.rightCollapsed
          : DEFAULT_STUDIO_LAYOUT_PREFS.rightCollapsed,
      leftWidth: readStoredSize(
        parsed.leftWidth,
        DEFAULT_STUDIO_LAYOUT_PREFS.leftWidth,
        clampStudioLeftWidth,
      ),
      rightWidth: readStoredSize(
        parsed.rightWidth,
        DEFAULT_STUDIO_LAYOUT_PREFS.rightWidth,
        clampStudioRightWidth,
      ),
      consoleHeight: readStoredSize(
        parsed.consoleHeight,
        DEFAULT_STUDIO_LAYOUT_PREFS.consoleHeight,
        clampStudioConsoleHeight,
      ),
    };
  } catch {
    return {...DEFAULT_STUDIO_LAYOUT_PREFS};
  }
}

export function writeStudioLayoutPrefs(
  prefs: StudioLayoutPrefs,
  storage?: Pick<Storage, 'setItem'> | null,
): void {
  const store =
    storage ?? (typeof window !== 'undefined' ? window.localStorage : null);
  if (!store) {
    return;
  }
  try {
    store.setItem(
      STUDIO_LAYOUT_STORAGE_KEY,
      JSON.stringify({
        leftCollapsed: Boolean(prefs.leftCollapsed),
        rightCollapsed: Boolean(prefs.rightCollapsed),
        leftWidth: clampStudioLeftWidth(prefs.leftWidth),
        rightWidth: clampStudioRightWidth(prefs.rightWidth),
        consoleHeight: clampStudioConsoleHeight(prefs.consoleHeight),
      } satisfies StudioLayoutPrefs),
    );
  } catch {}
}

export function buildStudioGridTemplateColumns(
  leftCollapsed: boolean,
  rightCollapsed: boolean,
  leftWidth: number = DEFAULT_STUDIO_LAYOUT_PREFS.leftWidth,
  rightWidth: number = DEFAULT_STUDIO_LAYOUT_PREFS.rightWidth,
): string {
  const left = leftCollapsed ? '0px' : `${clampStudioLeftWidth(leftWidth)}px`;
  const right = rightCollapsed
    ? `${STUDIO_RAIL_WIDTH}px`
    : `${clampStudioRightWidth(rightWidth)}px`;
  return `${left} minmax(0,1fr) ${right}`;
}

export function buildStudioGridTemplateRows(
  consoleMaximized: boolean,
  consoleHeight: number = DEFAULT_STUDIO_LAYOUT_PREFS.consoleHeight,
): string {
  if (consoleMaximized) {
    return '0px minmax(0,1fr)';
  }
  return `minmax(0,1fr) ${clampStudioConsoleHeight(consoleHeight)}px`;
}

export type StudioViewportMode = 'wide' | 'medium' | 'compact';

export type StudioTopbarTier = 'wide' | 'medium' | 'compact';

export const STUDIO_WIDE_BREAKPOINT = 1280;
export const STUDIO_MEDIUM_BREAKPOINT = 960;
export const STUDIO_TOPBAR_WIDE_BREAKPOINT = 1200;
export const STUDIO_TOPBAR_MEDIUM_BREAKPOINT = 900;
export const STUDIO_CENTER_MIN_WIDTH = 420;
export const STUDIO_EDITOR_MIN_HEIGHT = 180;

export function resolveStudioViewportMode(
  containerWidth: number,
): StudioViewportMode {
  if (containerWidth <= 0 || containerWidth >= STUDIO_WIDE_BREAKPOINT) {
    return 'wide';
  }
  return containerWidth >= STUDIO_MEDIUM_BREAKPOINT ? 'medium' : 'compact';
}

export function resolveStudioTopbarTier(
  containerWidth: number,
): StudioTopbarTier {
  if (containerWidth <= 0 || containerWidth >= STUDIO_TOPBAR_WIDE_BREAKPOINT) {
    return 'wide';
  }
  return containerWidth >= STUDIO_TOPBAR_MEDIUM_BREAKPOINT
    ? 'medium'
    : 'compact';
}

export interface StudioEffectiveLayoutInput {
  containerWidth: number;
  containerHeight: number;
  leftCollapsed: boolean;
  rightCollapsed: boolean;
  leftWidth: number;
  rightWidth: number;
  consoleHeight: number;
  consoleMaximized: boolean;
}

export interface StudioEffectiveLayout {
  viewportMode: StudioViewportMode;
  topbarTier: StudioTopbarTier;
  overlaySidebars: boolean;
  dockedLeftCollapsed: boolean;
  dockedRightCollapsed: boolean;
  effectiveLeftWidth: number;
  effectiveRightWidth: number;
  maxLeftWidth: number;
  maxRightWidth: number;
  effectiveConsoleHeight: number;
  maxConsoleHeight: number;
  gridTemplateColumns: string;
  gridTemplateRows: string;
}

export function resolveEffectiveStudioLayout(
  input: StudioEffectiveLayoutInput,
): StudioEffectiveLayout {
  const {
    containerWidth,
    containerHeight,
    leftCollapsed,
    rightCollapsed,
    leftWidth,
    rightWidth,
    consoleHeight,
    consoleMaximized,
  } = input;
  const viewportMode = resolveStudioViewportMode(containerWidth);
  const topbarTier = resolveStudioTopbarTier(containerWidth);
  const overlaySidebars = viewportMode === 'compact';

  const dockedLeftCollapsed = overlaySidebars ? true : leftCollapsed;
  const dockedRightCollapsed =
    overlaySidebars ||
    rightCollapsed ||
    (viewportMode === 'medium' && !leftCollapsed);

  let effectiveLeftWidth = clampStudioLeftWidth(leftWidth);
  let effectiveRightWidth = clampStudioRightWidth(rightWidth);
  let maxLeftWidth = STUDIO_LEFT_WIDTH_MAX;
  let maxRightWidth = STUDIO_RIGHT_WIDTH_MAX;

  if (containerWidth > 0 && (!dockedLeftCollapsed || !dockedRightCollapsed)) {
    const budget = Math.max(
      0,
      containerWidth - STUDIO_CENTER_MIN_WIDTH - (dockedRightCollapsed ? STUDIO_RAIL_WIDTH : 0),
    );
    if (!dockedLeftCollapsed && !dockedRightCollapsed) {
      const floorLeft = Math.min(STUDIO_LEFT_WIDTH_MIN, budget);
      const floorRight = Math.min(STUDIO_RIGHT_WIDTH_MIN, budget);
      const wantLeft = effectiveLeftWidth;
      const wantRight = effectiveRightWidth;
      if (wantLeft + wantRight > budget) {
        const slack = budget - floorLeft - floorRight;
        const overshoot = wantLeft - floorLeft + (wantRight - floorRight);
        if (slack <= 0 || overshoot <= 0) {
          effectiveLeftWidth = floorLeft;
          effectiveRightWidth = Math.max(0, budget - floorLeft);
        } else {
          effectiveLeftWidth = Math.round(
            floorLeft + ((wantLeft - floorLeft) * slack) / overshoot,
          );
          effectiveRightWidth = Math.round(
            floorRight + ((wantRight - floorRight) * slack) / overshoot,
          );
        }
      }
      maxLeftWidth = Math.min(
        STUDIO_LEFT_WIDTH_MAX,
        Math.max(STUDIO_LEFT_WIDTH_MIN, budget - effectiveRightWidth),
      );
      maxRightWidth = Math.min(
        STUDIO_RIGHT_WIDTH_MAX,
        Math.max(STUDIO_RIGHT_WIDTH_MIN, budget - effectiveLeftWidth),
      );
    } else if (!dockedLeftCollapsed) {
      maxLeftWidth =
        budget >= STUDIO_LEFT_WIDTH_MIN
          ? Math.min(STUDIO_LEFT_WIDTH_MAX, budget)
          : Math.max(160, budget);
      effectiveLeftWidth = Math.min(effectiveLeftWidth, maxLeftWidth);
    } else {
      maxRightWidth =
        budget >= STUDIO_RIGHT_WIDTH_MIN
          ? Math.min(STUDIO_RIGHT_WIDTH_MAX, budget)
          : Math.max(160, budget);
      effectiveRightWidth = Math.min(effectiveRightWidth, maxRightWidth);
    }
  }

  let maxConsoleHeight = STUDIO_CONSOLE_HEIGHT_MAX;
  let effectiveConsoleHeight = clampStudioConsoleHeight(consoleHeight);
  if (containerHeight > 0) {
    if (
      containerHeight - STUDIO_EDITOR_MIN_HEIGHT >=
      STUDIO_CONSOLE_HEIGHT_MIN
    ) {
      maxConsoleHeight = Math.min(
        STUDIO_CONSOLE_HEIGHT_MAX,
        containerHeight - STUDIO_EDITOR_MIN_HEIGHT,
      );
    } else {
      maxConsoleHeight = Math.max(110, Math.floor(containerHeight * 0.45));
    }
    effectiveConsoleHeight = Math.min(
      clampStudioConsoleHeight(consoleHeight),
      maxConsoleHeight,
    );
  }

  return {
    viewportMode,
    topbarTier,
    overlaySidebars,
    dockedLeftCollapsed,
    dockedRightCollapsed,
    effectiveLeftWidth,
    effectiveRightWidth,
    maxLeftWidth,
    maxRightWidth,
    effectiveConsoleHeight,
    maxConsoleHeight,
    gridTemplateColumns: `${dockedLeftCollapsed ? '0px' : `${effectiveLeftWidth}px`} minmax(0,1fr) ${overlaySidebars ? 0 : dockedRightCollapsed ? STUDIO_RAIL_WIDTH : effectiveRightWidth}px`,
    gridTemplateRows: consoleMaximized
      ? '0px minmax(0,1fr)'
      : `minmax(0,1fr) ${effectiveConsoleHeight}px`,
  };
}

export const EMPTY_EDITOR: EditorState = {
  name: '',
  description: '',
  clusterId: '',
  contentFormat: 'hocon',
  content: '',
  definition: {},
  currentVersion: 0,
  status: 'draft',
  canEdit: true,
  canRun: true,
  isOwner: true,
  isCollaborator: false,
  isPublic: true,
  accessLevel: 'public_readonly',
};

export const WORKSPACE_NAME_PATTERN = /^[\p{L}\p{N}._-]+$/u;

export type EnvOptionMetadataItem = {
  description: string;
  type?: string;
  enumValues?: string[];
  defaultValue?: string | number | boolean;
  requiredMode?: string;
  keywords?: string[];
};

export const ENV_OPTION_METADATA: Record<string, EnvOptionMetadataItem> = {
  'job.mode': {
    description: 'SeaTunnel 作业运行模式（BATCH 批处理 / STREAMING 流处理）',
    type: 'enum',
    enumValues: ['BATCH', 'STREAMING'],
    defaultValue: 'BATCH',
    requiredMode: 'REQUIRED',
  },
  'job.name': {
    description: '作业名称',
    type: 'string',
    defaultValue: 'SeaTunnel_Job',
    requiredMode: 'OPTIONAL',
  },
  parallelism: {
    description: '全局默认并行度，连接器未单独指定时生效',
    type: 'int',
    defaultValue: 1,
    requiredMode: 'OPTIONAL',
  },
  'checkpoint.interval': {
    description: 'Checkpoint 触发间隔（毫秒），流处理建议配置',
    type: 'long',
    requiredMode: 'OPTIONAL',
  },
  'checkpoint.timeout': {
    description: '单次 Checkpoint 超时时间（毫秒）',
    type: 'long',
    requiredMode: 'OPTIONAL',
  },
  'min-pause': {
    description: '相邻两次 Checkpoint 之间的最小停顿间隔（毫秒）',
    type: 'int',
    defaultValue: -1,
    requiredMode: 'OPTIONAL',
    keywords: ['checkpoint.min-pause', 'checkpoint'],
  },
  'checkpoint.retain-after-job-cancelled': {
    description:
      '作业取消后是否保留已完成的 Checkpoint 数据（覆盖集群默认配置）',
    type: 'boolean',
    enumValues: ['true', 'false'],
    requiredMode: 'OPTIONAL',
  },
  'job.retry.times': {
    description: '作业失败后的自动重试次数',
    type: 'int',
    defaultValue: 3,
    requiredMode: 'OPTIONAL',
  },
  'job.retry.interval.seconds': {
    description: '作业失败重试间隔（秒）',
    type: 'int',
    defaultValue: 3,
    requiredMode: 'OPTIONAL',
  },
  'read_limit.rows_per_second': {
    description: '每个并行度每秒从 Source 读取的最大行数',
    type: 'int',
    requiredMode: 'OPTIONAL',
  },
  'read_limit.bytes_per_second': {
    description: '每个并行度每秒从 Source 读取的最大字节数',
    type: 'int',
    requiredMode: 'OPTIONAL',
  },
  'savemode.execute.location': {
    description: 'SaveMode 建表/清表动作的执行位置',
    type: 'enum',
    enumValues: ['CLUSTER', 'CLIENT'],
    defaultValue: 'CLUSTER',
    requiredMode: 'OPTIONAL',
  },
  'multi_table.failure_policy': {
    description: '多表同步任务单表失败时的容错策略',
    type: 'enum',
    enumValues: ['FAIL_FAST', 'CONTINUE_OTHER_TABLES'],
    defaultValue: 'FAIL_FAST',
    requiredMode: 'OPTIONAL',
  },
  'sink.flush.interval': {
    description:
      '引擎向管道注入 FlushSignal 驱动 Sink 刷写的间隔（毫秒），0 表示关闭',
    type: 'long',
    defaultValue: 0,
    requiredMode: 'OPTIONAL',
  },
  jars: {
    description: '作业额外加载的第三方依赖 JAR 路径',
    type: 'string',
    requiredMode: 'OPTIONAL',
  },
  custom_parameters: {
    description: '透传给运行引擎的自定义参数映射',
    type: 'map',
    requiredMode: 'OPTIONAL',
  },
  tag_filter: {
    description: '按 Worker 节点标签筛选作业调度目标节点',
    type: 'map',
    requiredMode: 'OPTIONAL',
  },
  metalake_enabled: {
    description: '是否启用元数据湖（MetaLake）',
    type: 'boolean',
    enumValues: ['true', 'false'],
    defaultValue: false,
    requiredMode: 'OPTIONAL',
  },
  metalake_type: {
    description: '元数据湖类型',
    type: 'enum',
    enumValues: ['GRAVITINO'],
    defaultValue: 'GRAVITINO',
    requiredMode: 'OPTIONAL',
  },
  metalake_url: {
    description: '元数据湖服务 HTTP 地址',
    type: 'string',
    requiredMode: 'OPTIONAL',
  },
};

export interface BuiltinVariableSuggestion {
  key: string;
  name: string;
  description: string;
  category:
    | 'system'
    | 'business'
    | 'datetime'
    | 'format'
    | 'offset'
    | 'calendar';
}

export const BUILTIN_VARIABLE_SUGGESTIONS: readonly BuiltinVariableSuggestion[] =
  [
    {
      key: 'system.biz.date',
      name: '业务日期',
      description: '格式 yyyyMMdd，默认取系统前一天（昨天），离线批处理常用',
      category: 'business',
    },
    {
      key: 'system.biz.curdate',
      name: '业务当前日期',
      description: '格式 yyyyMMdd，取系统当前自然日',
      category: 'business',
    },
    {
      key: 'system.datetime',
      name: '系统当前时间戳',
      description: '格式 yyyyMMddHHmmss，精确到秒的当前系统时间',
      category: 'datetime',
    },
    {
      key: 'system.task.definition.name',
      name: '任务定义名称',
      description: '当前运行任务的定义名称',
      category: 'system',
    },
    {
      key: 'system.task.definition.code',
      name: '任务定义标识',
      description: '当前任务的定义 ID / 编号',
      category: 'system',
    },
    {
      key: 'system.task.instance.id',
      name: '任务实例编号',
      description: '当前任务执行生成的作业实例 ID',
      category: 'system',
    },
    {
      key: 'system.task.execute.path',
      name: '任务执行路径',
      description: '任务在节点上的运行路径或配置文件路径',
      category: 'system',
    },
    {
      key: 'system.project.name',
      name: '项目名称',
      description: '任务归属的项目名称',
      category: 'system',
    },
    {
      key: 'system.project.code',
      name: '项目编码',
      description: '任务归属的项目编码',
      category: 'system',
    },
    {
      key: 'system.workflow.definition.name',
      name: '工作流名称',
      description: '关联的工作流定义名称',
      category: 'system',
    },
    {
      key: 'yyyyMMdd',
      name: '年-月-日 (紧凑无分隔符)',
      description: '例如 20260921',
      category: 'format',
    },
    {
      key: 'yyyy-MM-dd',
      name: '年-月-日 (标准连字符)',
      description: '例如 2026-09-21',
      category: 'format',
    },
    {
      key: 'yyyyMMdd+1',
      name: '次日日期',
      description: '例如 20260922 (当天+1天)',
      category: 'offset',
    },
    {
      key: 'yyyyMMdd-1',
      name: '前日日期',
      description: '例如 20260920 (当天-1天)',
      category: 'offset',
    },
    {
      key: 'yyyy-MM-dd+1',
      name: '次日日期 (标准格式)',
      description: '例如 2026-09-22',
      category: 'offset',
    },
    {
      key: 'yyyy-MM-dd-1',
      name: '前日日期 (标准格式)',
      description: '例如 2026-09-20',
      category: 'offset',
    },
    {
      key: 'add_months(yyyyMMdd,-1)',
      name: '上月对应日',
      description: '增减月份计算函数',
      category: 'offset',
    },
    {
      key: 'month_first_day(yyyy-MM-dd,0)',
      name: '当月首日',
      description: '获取当月第 1 天',
      category: 'calendar',
    },
    {
      key: 'month_last_day(yyyy-MM-dd,0)',
      name: '当月末日',
      description: '获取当月最后一天',
      category: 'calendar',
    },
    {
      key: 'week_first_day(yyyy-MM-dd,0)',
      name: '本周周一',
      description: '获取本周星期一日期',
      category: 'calendar',
    },
    {
      key: 'week_last_day(yyyy-MM-dd,0)',
      name: '本周周日',
      description: '获取本周星期日日期',
      category: 'calendar',
    },
  ];

export interface VariableCompletionContext {
  inVariable: boolean;
  query: string;
  startColumn: number;
  endColumn: number;
  hasLeadingSpace: boolean;
  hasClosingBraces: boolean;
}

export function resolveVariableCompletionContext(
  lineContent: string,
  column: number,
): VariableCompletionContext {
  const textBefore = lineContent.slice(0, Math.max(0, column - 1));
  const textAfter = lineContent.slice(Math.max(0, column - 1));

  const lastOpenIndex = textBefore.lastIndexOf('{{');
  if (lastOpenIndex < 0) {
    return {
      inVariable: false,
      query: '',
      startColumn: column,
      endColumn: column,
      hasLeadingSpace: false,
      hasClosingBraces: false,
    };
  }

  const closeIndex = textBefore.indexOf('}}', lastOpenIndex + 2);
  if (closeIndex >= 0) {
    return {
      inVariable: false,
      query: '',
      startColumn: column,
      endColumn: column,
      hasLeadingSpace: false,
      hasClosingBraces: false,
    };
  }

  const rawInside = textBefore.slice(lastOpenIndex + 2);
  if (rawInside.includes('\n') || rawInside.includes('{')) {
    return {
      inVariable: false,
      query: '',
      startColumn: column,
      endColumn: column,
      hasLeadingSpace: false,
      hasClosingBraces: false,
    };
  }

  const leadingSpaces = rawInside.match(/^\s*/)?.[0] || '';
  const query = rawInside.slice(leadingSpaces.length);
  const startColumn = lastOpenIndex + 2 + leadingSpaces.length + 1;

  const closingMatch = textAfter.match(/^([a-zA-Z0-9_.-]*\s*\}\})/);
  let endColumn = column;
  let hasClosingBraces = false;

  if (closingMatch) {
    hasClosingBraces = true;
    endColumn = column + closingMatch[0].length;
  } else {
    const trailingIdentifierMatch = textAfter.match(/^[a-zA-Z0-9_.-]*/);
    if (trailingIdentifierMatch) {
      endColumn = column + trailingIdentifierMatch[0].length;
    }
  }

  return {
    inVariable: true,
    query,
    startColumn,
    endColumn,
    hasLeadingSpace: leadingSpaces.length > 0,
    hasClosingBraces,
  };
}

type VariableLabel = (
  key:
    | 'customVariables'
    | 'globalVariables'
    | 'builtinTimeVariables'
    | 'variableType'
    | 'variableValue'
    | 'optionalDescription',
) => string;

export function resolveVariableSuggestions(
  monaco: typeof Monaco,
  context: VariableCompletionContext,
  customVariables: VariableRow[],
  globalVariables: SyncGlobalVariable[],
  position: {lineNumber: number; column: number},
  t: VariableLabel,
): Monaco.languages.CompletionItem[] {
  const range = {
    startLineNumber: position.lineNumber,
    endLineNumber: position.lineNumber,
    startColumn: context.startColumn,
    endColumn: context.endColumn,
  };

  const insertSuffix = context.hasLeadingSpace ? ' }}' : '}}';
  const seenKeys = new Set<string>();
  const suggestions: Monaco.languages.CompletionItem[] = [];

  for (const row of customVariables || []) {
    const key = row.key?.trim();
    if (!key || seenKeys.has(key)) {
      continue;
    }
    seenKeys.add(key);

    const valType = row.type || 'string';
    const isSecret = valType === 'secret';
    const displayVal = isSecret ? '******' : row.value || '—';
    suggestions.push({
      label: key,
      kind: monaco?.languages?.CompletionItemKind?.Variable ?? 4,
      detail: `[${t('customVariables')}] ${valType} = ${displayVal}`,
      documentation: {
        value: `**${t('customVariables')}**: \`${key}\`\n\n- **${t('variableType')}**: \`${valType}\`\n- **${t('variableValue')}**: \`${displayVal}\``,
      },
      insertText: `${key}${insertSuffix}`,
      range,
      sortText: `0_${key}`,
      filterText: key,
    });
  }

  for (const gv of globalVariables || []) {
    const key = gv.key?.trim();
    if (!key || seenKeys.has(key)) {
      continue;
    }
    seenKeys.add(key);

    const isSecret = gv.value_type === 'secret' || gv.value === '******';
    const displayVal = isSecret ? '******' : gv.value || '—';
    suggestions.push({
      label: key,
      kind: monaco?.languages?.CompletionItemKind?.Constant ?? 14,
      detail: `[${t('globalVariables')}] ${gv.value_type || 'string'} = ${displayVal}`,
      documentation: {
        value: `**${t('globalVariables')}**: \`${key}\`\n\n- **${t('variableType')}**: \`${gv.value_type || 'string'}\`\n- **${t('variableValue')}**: \`${displayVal}\`${gv.description ? `\n- **${t('optionalDescription')}**: ${gv.description}` : ''}`,
      },
      insertText: `${key}${insertSuffix}`,
      range,
      sortText: `1_${key}`,
      filterText: key,
    });
  }

  for (const sys of BUILTIN_VARIABLE_SUGGESTIONS) {
    const key = sys.key;
    if (seenKeys.has(key)) {
      continue;
    }
    seenKeys.add(key);

    suggestions.push({
      label: key,
      kind: monaco?.languages?.CompletionItemKind?.Keyword ?? 17,
      detail: `[${t('builtinTimeVariables')}] ${sys.name}`,
      documentation: {
        value: `**${t('builtinTimeVariables')}**: \`${key}\` (${sys.name})\n\n${sys.description}`,
      },
      insertText: `${key}${insertSuffix}`,
      range,
      sortText: `2_${key}`,
      filterText: key,
    });
  }

  return suggestions;
}

export function resolveValueRegionVariableSuggestions(
  monaco: typeof Monaco,
  customVariables: VariableRow[],
  globalVariables: SyncGlobalVariable[],
  position: {lineNumber: number; column: number},
  t: VariableLabel,
): Monaco.languages.CompletionItem[] {
  const range = {
    startLineNumber: position.lineNumber,
    endLineNumber: position.lineNumber,
    startColumn: position.column,
    endColumn: position.column,
  };

  const seenKeys = new Set<string>();
  const suggestions: Monaco.languages.CompletionItem[] = [];

  for (const row of customVariables || []) {
    const key = row.key?.trim();
    if (!key || seenKeys.has(key)) {
      continue;
    }
    seenKeys.add(key);

    const valType = row.type || 'string';
    const isSecret = valType === 'secret';
    const displayVal = isSecret ? '******' : row.value || '—';
    suggestions.push({
      label: `{{${key}}}`,
      kind: monaco?.languages?.CompletionItemKind?.Variable ?? 4,
      detail: `[${t('customVariables')}] ${valType} = ${displayVal}`,
      documentation: {
        value: `**${t('customVariables')}**: \`${key}\`\n\n- **${t('variableType')}**: \`${valType}\`\n- **${t('variableValue')}**: \`${displayVal}\``,
      },
      insertText: `{{${key}}}`,
      range,
      sortText: `0_${key}`,
      filterText: key,
    });
  }

  for (const gv of globalVariables || []) {
    const key = gv.key?.trim();
    if (!key || seenKeys.has(key)) {
      continue;
    }
    seenKeys.add(key);

    const isSecret = gv.value_type === 'secret' || gv.value === '******';
    const displayVal = isSecret ? '******' : gv.value || '—';
    suggestions.push({
      label: `{{${key}}}`,
      kind: monaco?.languages?.CompletionItemKind?.Constant ?? 14,
      detail: `[${t('globalVariables')}] ${gv.value_type || 'string'} = ${displayVal}`,
      documentation: {
        value: `**${t('globalVariables')}**: \`${key}\`\n\n- **${t('variableType')}**: \`${gv.value_type || 'string'}\`\n- **${t('variableValue')}**: \`${displayVal}\`${gv.description ? `\n- **${t('optionalDescription')}**: ${gv.description}` : ''}`,
      },
      insertText: `{{${key}}}`,
      range,
      sortText: `1_${key}`,
      filterText: key,
    });
  }

  for (const sys of BUILTIN_VARIABLE_SUGGESTIONS) {
    const key = sys.key;
    if (seenKeys.has(key)) {
      continue;
    }
    seenKeys.add(key);

    suggestions.push({
      label: `{{${key}}}`,
      kind: monaco?.languages?.CompletionItemKind?.Keyword ?? 17,
      detail: `[${t('builtinTimeVariables')}] ${sys.name}`,
      documentation: {
        value: `**${t('builtinTimeVariables')}**: \`${key}\` (${sys.name})\n\n${sys.description}`,
      },
      insertText: `{{${key}}}`,
      range,
      sortText: `2_${key}`,
      filterText: key,
    });
  }

  return suggestions;
}

export function isCursorInsideValueRegion(
  lineContent: string,
  column: number,
): boolean {
  const equalsIndex = lineContent.indexOf('=');
  if (equalsIndex < 0) {
    return false;
  }
  const prefix = lineContent.slice(0, equalsIndex);
  if (!/^\s*(?:#+\s*)?[A-Za-z0-9_.-]+\s*$/.test(prefix)) {
    return false;
  }
  const commentIndex = lineContent.indexOf('#', equalsIndex);
  if (commentIndex >= 0 && column > commentIndex + 1) {
    return false;
  }
  return column >= equalsIndex + 2;
}

export function formatMetadataValue(value: unknown): string {
  if (value === undefined) {
    return '';
  }
  if (typeof value === 'string') {
    return JSON.stringify(value);
  }
  if (
    value === null ||
    typeof value === 'number' ||
    typeof value === 'boolean'
  ) {
    return String(value);
  }
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

export function formatValueConstraintHints(
  optionKey: string,
  constraints: unknown,
): string[] {
  if (!optionKey || !Array.isArray(constraints) || constraints.length === 0) {
    return [];
  }
  const hints: string[] = [];
  for (const root of constraints) {
    collectConstraintHints(optionKey, root, hints);
  }
  return hints;
}

function collectConstraintHints(
  optionKey: string,
  node: unknown,
  hints: string[],
  depth = 0,
): void {
  if (!node || typeof node !== 'object' || depth > 32) {
    return;
  }
  const item = node as Record<string, unknown>;
  const key = String(item.optionKey || item.option_key || '');
  if (key === optionKey) {
    const hint = describeConstraintNode(item);
    if (hint && !hints.includes(hint)) {
      hints.push(hint);
    }
  }
  if (item.next) {
    collectConstraintHints(optionKey, item.next, hints, depth + 1);
  }
}

function describeConstraintNode(item: Record<string, unknown>): string {
  const operator = String(item.operator || '').toUpperCase();
  const expectValue = item.expectValue ?? item.expect_value;
  const compareKey = String(
    item.compareOptionKey || item.compare_option_key || '',
  );
  const extension = String(
    item.extensionDescription || item.extension_description || '',
  );
  switch (operator) {
    case 'GREATER_THAN':
      return compareKey
        ? `> \`${compareKey}\``
        : `> ${formatMetadataValue(expectValue)}`;
    case 'GREATER_OR_EQUAL':
      return compareKey
        ? `≥ \`${compareKey}\``
        : `≥ ${formatMetadataValue(expectValue)}`;
    case 'LESS_THAN':
    case 'FIELD_LESS_THAN':
      return compareKey
        ? `< \`${compareKey}\``
        : `< ${formatMetadataValue(expectValue)}`;
    case 'LESS_OR_EQUAL':
    case 'FIELD_LESS_OR_EQUAL':
      return compareKey
        ? `≤ \`${compareKey}\``
        : `≤ ${formatMetadataValue(expectValue)}`;
    case 'FIELD_GREATER_THAN':
      return compareKey ? `> \`${compareKey}\`` : operator;
    case 'FIELD_GREATER_OR_EQUAL':
      return compareKey ? `≥ \`${compareKey}\`` : operator;
    case 'EQUAL':
      return `= ${formatMetadataValue(expectValue)}`;
    case 'NOT_EQUAL':
      return `≠ ${formatMetadataValue(expectValue)}`;
    case 'NOT_BLANK':
      return '非空白';
    case 'NOT_EMPTY':
    case 'MAP_NOT_EMPTY':
      return '非空';
    case 'STARTS_WITH':
      return `以 ${formatMetadataValue(expectValue)} 开头`;
    case 'CONTAINS':
      return `包含 ${formatMetadataValue(expectValue)}`;
    case 'MATCHES':
      return `匹配 ${formatMetadataValue(expectValue)}`;
    case 'EXTENSION':
      return extension || '自定义约束';
    default:
      if (!operator) {
        return '';
      }
      return expectValue !== undefined && expectValue !== null
        ? `${operator} ${formatMetadataValue(expectValue)}`
        : operator;
  }
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any -- 枚举元数据为动态 schema / dynamic enum metadata
export function resolveEnumSuggestionItems(metadata: any): Array<{
  label: string;
  value: string;
}> {
  let values = Array.isArray(metadata?.enum_values) ? metadata.enum_values : [];
  let displays = Array.isArray(metadata?.enum_display_values)
    ? metadata.enum_display_values
    : [];
  if (
    (!values || values.length === 0) &&
    (metadata?.type === 'boolean' ||
      metadata?.type === 'Boolean' ||
      typeof metadata?.defaultValue === 'boolean' ||
      typeof metadata?.default_value === 'boolean')
  ) {
    values = ['true', 'false'];
    displays = ['true', 'false'];
  }
  return values.map((value: string, index: number) => ({
    label: displays[index] || value,
    value,
  }));
}

export interface OptionAssignmentContext {
  isAssignment: boolean;
  optionKey: string | null;
  inValueRegion: boolean;
  bounds: {
    quoted: boolean;
    startColumn: number;
    endColumn: number;
    value: string;
  } | null;
}

export function resolveOptionAssignmentContext(
  lineContent: string,
  column: number,
): OptionAssignmentContext {
  const equalsIndex = lineContent.indexOf('=');
  if (equalsIndex < 0) {
    return {
      isAssignment: false,
      optionKey: null,
      inValueRegion: false,
      bounds: null,
    };
  }

  const leftSide = lineContent.slice(0, equalsIndex);
  const keyMatch = leftSide.match(/^\s*(?:#+\s*)?([A-Za-z0-9_.-]+)\s*$/);
  if (!keyMatch) {
    return {
      isAssignment: false,
      optionKey: null,
      inValueRegion: false,
      bounds: null,
    };
  }
  const optionKey = keyMatch[1];

  const commentIndex = lineContent.indexOf('#', equalsIndex);
  if (commentIndex >= 0 && column > commentIndex + 1) {
    return {
      isAssignment: true,
      optionKey,
      inValueRegion: false,
      bounds: null,
    };
  }

  const inValueRegion = column >= equalsIndex + 2;
  const bounds = resolveEnumValueBounds(lineContent, 0);

  let boundsWithValue: OptionAssignmentContext['bounds'] = null;
  if (bounds) {
    const rawSnippet = lineContent.slice(
      Math.max(0, bounds.startColumn - 1),
      Math.max(0, bounds.endColumn - 1),
    );
    boundsWithValue = {
      ...bounds,
      value: bounds.quoted ? rawSnippet : rawSnippet.trim(),
    };
  }

  return {
    isAssignment: true,
    optionKey,
    inValueRegion,
    bounds: boundsWithValue,
  };
}

export function resolveEnumValueBounds(
  lineContent: string,
  _lineNumber: number,
) {
  const assignmentMatch = lineContent.match(
    /^(\s*(?:#+\s*)?[A-Za-z0-9_.-]+\s*=\s*)(.*)$/,
  );
  if (!assignmentMatch) {
    return null;
  }
  const valueOffset = assignmentMatch[1].length + 1;
  const rawValue = assignmentMatch[2] || '';
  const quotedMatch = rawValue.match(/^"([^"]*)"?/);
  if (quotedMatch) {
    const content = quotedMatch[1] || '';
    return {
      quoted: true,
      startColumn: valueOffset + 1,
      endColumn: valueOffset + 1 + content.length,
    };
  }
  const unquotedEnd = rawValue.search(/\s|#/);
  const contentLength = unquotedEnd >= 0 ? unquotedEnd : rawValue.length;
  return {
    quoted: false,
    startColumn: valueOffset,
    endColumn: valueOffset + contentLength,
  };
}

export function resolveEnumSuggestRange(position: {
  lineNumber: number;
  column: number;
}) {
  return {
    startLineNumber: position.lineNumber,
    endLineNumber: position.lineNumber,
    startColumn: position.column,
    endColumn: position.column,
  };
}

export function isCursorAtFinishedEnumValue(
  bounds: OptionAssignmentContext['bounds'],
  column: number,
  enumValues: string[],
): boolean {
  if (!bounds || !enumValues.length) {
    return false;
  }
  const current = (bounds.value || '').trim();
  if (!current) {
    return false;
  }
  const matchesEnum = enumValues.some(
    (val) => val.toLowerCase() === current.toLowerCase(),
  );
  if (!matchesEnum) {
    return false;
  }
  if (bounds.quoted) {
    return column >= bounds.endColumn;
  }
  return column >= bounds.endColumn;
}

export function ensureSyncHoconLanguage(monaco: typeof Monaco) {
  const languageId = 'sync-hocon';
  const languages = monaco.languages.getLanguages?.() || [];
  if (!languages.some((item: {id: string}) => item.id === languageId)) {
    monaco.languages.register({id: languageId});
    monaco.languages.setMonarchTokensProvider(languageId, {
      tokenizer: {
        root: [
          [/^\s*#.*$/, 'comment'],
          [/^\s*(env)(?=\s*\{)/, 'keyword.env'],
          [/^\s*(source)(?=\s*\{)/, 'keyword.source'],
          [/^\s*(transform)(?=\s*\{)/, 'keyword.transform'],
          [/^\s*(sink)(?=\s*\{)/, 'keyword.sink'],
          [/[{}[\]]/, '@brackets'],
          [/[,:=]/, 'delimiter'],
          [/"(?:[^"\\]|\\.)*"/, 'string'],
          [/[A-Za-z_][\w.-]*/, 'identifier'],
          [/-?\d+(?:\.\d+)?/, 'number'],
        ],
      },
    });
    monaco.languages.setLanguageConfiguration(languageId, {
      comments: {lineComment: '#'},
      autoClosingPairs: [
        {open: '{', close: '}'},
        {open: '[', close: ']'},
        {open: '"', close: '"'},
      ],
      surroundingPairs: [
        {open: '{', close: '}'},
        {open: '[', close: ']'},
        {open: '"', close: '"'},
      ],
      brackets: [
        ['{', '}'],
        ['[', ']'],
      ],
    });
  }
  monaco.editor.defineTheme('sync-hocon-light', {
    base: 'vs',
    inherit: true,
    rules: [
      {token: 'keyword.env', foreground: '7c3aed', fontStyle: 'bold'},
      {token: 'keyword.source', foreground: '0f766e', fontStyle: 'bold'},
      {token: 'keyword.transform', foreground: 'b45309', fontStyle: 'bold'},
      {token: 'keyword.sink', foreground: '1d4ed8', fontStyle: 'bold'},
      {token: 'string', foreground: 'b91c1c'},
      {token: 'comment', foreground: '6b7280'},
    ],
    colors: {},
  });
  monaco.editor.defineTheme('sync-hocon-dark', {
    base: 'vs-dark',
    inherit: true,
    rules: [
      {token: 'keyword.env', foreground: 'c084fc', fontStyle: 'bold'},
      {token: 'keyword.source', foreground: '2dd4bf', fontStyle: 'bold'},
      {token: 'keyword.transform', foreground: 'fbbf24', fontStyle: 'bold'},
      {token: 'keyword.sink', foreground: '60a5fa', fontStyle: 'bold'},
      {token: 'string', foreground: 'fca5a5'},
      {token: 'comment', foreground: '9ca3af'},
    ],
    colors: {},
  });

  monaco.editor.defineTheme('sync-diff-dark', {
    base: 'vs-dark',
    inherit: true,
    rules: [
      {token: 'keyword.env', foreground: 'c084fc', fontStyle: 'bold'},
      {token: 'keyword.source', foreground: '2dd4bf', fontStyle: 'bold'},
      {token: 'keyword.transform', foreground: 'fbbf24', fontStyle: 'bold'},
      {token: 'keyword.sink', foreground: '60a5fa', fontStyle: 'bold'},
      {token: 'string', foreground: 'fca5a5'},
      {token: 'comment', foreground: '9ca3af'},
    ],
    colors: {
      'diffEditor.insertedLineBackground': '#10b98124',
      'diffEditor.insertedTextBackground': '#10b98144',
      'diffEditor.removedLineBackground': '#ef444424',
      'diffEditor.removedTextBackground': '#ef444444',
      'diffEditor.diagonalFill': '#27272a80',
      'diffEditorGutter.insertedLineBackground': '#10b9813b',
      'diffEditorGutter.removedLineBackground': '#ef44443b',
      'diffEditorOverview.insertedForeground': '#10b981cc',
      'diffEditorOverview.removedForeground': '#ef4444cc',
    },
  });

  monaco.editor.defineTheme('sync-diff-light', {
    base: 'vs',
    inherit: true,
    rules: [
      {token: 'keyword.env', foreground: '7c3aed', fontStyle: 'bold'},
      {token: 'keyword.source', foreground: '0f766e', fontStyle: 'bold'},
      {token: 'keyword.transform', foreground: 'b45309', fontStyle: 'bold'},
      {token: 'keyword.sink', foreground: '1d4ed8', fontStyle: 'bold'},
      {token: 'string', foreground: 'b91c1c'},
      {token: 'comment', foreground: '6b7280'},
    ],
    colors: {
      'diffEditor.insertedLineBackground': '#10b9811f',
      'diffEditor.insertedTextBackground': '#10b9813b',
      'diffEditor.removedLineBackground': '#ef44441f',
      'diffEditor.removedTextBackground': '#ef44443b',
      'diffEditor.diagonalFill': '#e4e4e780',
      'diffEditorGutter.insertedLineBackground': '#10b98133',
      'diffEditorGutter.removedLineBackground': '#ef444433',
      'diffEditorOverview.insertedForeground': '#10b981',
      'diffEditorOverview.removedForeground': '#ef4444',
    },
  });
}

export function getSyncJobClusterId(job: SyncJobSummary | null): number | null {
  const raw = job?.submit_spec?.cluster_id;
  if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
    return raw;
  }
  if (typeof raw === 'string' && raw.trim() !== '') {
    const parsed = Number(raw);
    if (Number.isFinite(parsed) && parsed > 0) {
      return parsed;
    }
  }
  return null;
}

export function formatSizeBytes(bytes?: number | null): string {
  if (!bytes || bytes <= 0) {
    return '-';
  }
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  return `${value >= 10 || index === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[index]}`;
}

export function normalizeVariableRowsForCompare(
  rows: VariableRow[],
): Record<string, unknown>[] {
  return rows.map((row) => ({
    key: row.key.trim(),
    value: row.value,
    type: row.type || 'string',
    description: row.description || '',
  }));
}

export function normalizeEditorForCompare(
  editor: EditorState,
): Record<string, unknown> {
  return {
    parentId: editor.parentId ?? null,
    name: editor.name.trim(),
    description: editor.description.trim(),
    clusterId: editor.clusterId,
    contentFormat: editor.contentFormat,
    content: editor.content,
    definition: editor.definition ?? {},
  };
}

export function isEditorDraftDirty(
  editor: EditorState,
  rows: VariableRow[],
  baselineEditor: EditorState,
  baselineRows: VariableRow[],
): boolean {
  return (
    JSON.stringify(normalizeEditorForCompare(editor)) !==
      JSON.stringify(normalizeEditorForCompare(baselineEditor)) ||
    JSON.stringify(normalizeVariableRowsForCompare(rows)) !==
      JSON.stringify(normalizeVariableRowsForCompare(baselineRows))
  );
}

export type StudioSaveSegment = 'pending' | 'save' | 'saved';

export function studioSaveSegment(input: {
  pending: boolean;
  hasFile: boolean;
  dirty: boolean;
}): StudioSaveSegment {
  if (input.pending) {
    return 'pending';
  }
  if (!input.hasFile || input.dirty) {
    return 'save';
  }
  return 'saved';
}

export function buildTaskPayloadFromEditor(
  editor: EditorState,
  customVariableRows: VariableRow[],
): CreateSyncTaskRequest {
  const accessLevel = resolveTaskAccessLevel({
    access_level: editor.accessLevel,
    is_public: editor.isPublic,
    definition: editor.definition,
  });
  const definition = {...editor.definition};
  const sink = toObject(definition.preview_http_sink);
  if (typeof sink.url === 'string') {
    const path = sink.url.trim().split(/[?#]/, 1)[0].replace(/\/+$/, '');
    if (!path || path.endsWith('/api/v1/sync/preview/collect')) {
      const options = {...sink};
      delete options.url;
      definition.preview_http_sink = options;
    }
  }
  return {
    parent_id: editor.parentId,
    node_type: 'file',
    name: editor.name.trim(),
    description: editor.description.trim(),
    cluster_id: editor.clusterId ? Number(editor.clusterId) : 0,
    content_format: 'hocon',
    content: editor.content,
    job_name: editor.name.trim(),
    definition: {
      ...definition,
      access_level: accessLevel,
      is_public: accessLevel !== 'private',
      collaborators: Array.isArray(editor.definition?.collaborators)
        ? editor.definition.collaborators
        : Array.isArray(editor.definition?.collaborator_ids)
          ? editor.definition.collaborator_ids
          : [],
      collaborator_ids: Array.isArray(editor.definition?.collaborator_ids)
        ? editor.definition.collaborator_ids
        : Array.isArray(editor.definition?.collaborators)
          ? editor.definition.collaborators
          : [],
      custom_variables: fromVariableRows(customVariableRows),
      custom_variable_types: fromVariableTypes(customVariableRows),
      execution_mode: getExecutionMode(editor.definition),
      observability: getObservabilityMode(editor.definition),
      preview_mode: 'unified',
      preview_output_format: 'hocon',
      preview_row_limit:
        Number(toObject(editor.definition).preview_row_limit) > 0
          ? Math.min(
              Number(toObject(editor.definition).preview_row_limit),
              10000,
            )
          : 100,
      preview_timeout_minutes:
        Number(toObject(editor.definition).preview_timeout_minutes) > 0
          ? Math.min(
              Number(toObject(editor.definition).preview_timeout_minutes),
              24 * 60,
            )
          : 10,
    },
  };
}

export function hasWorkbenchUnsavedRisk(options: {
  drafts: Record<number, EditorDraftState>;
  saveStatus: DraftSaveStatus;
}): boolean {
  const {drafts, saveStatus} = options;
  if (saveStatus === 'saving' || saveStatus === 'error') {
    return true;
  }
  return Object.values(drafts).some(
    (draft) => Boolean(draft?.dirty) && draft.editor.canEdit !== false,
  );
}

export function isLeavingWorkbenchPath(
  href: string,
  currentPathname: string,
): boolean {
  if (!href || href.startsWith('#') || href.startsWith('mailto:')) {
    return false;
  }
  let pathname = href;
  try {
    if (href.startsWith('http://') || href.startsWith('https://')) {
      const url = new URL(href);
      if (
        typeof window !== 'undefined' &&
        url.origin !== window.location.origin
      ) {
        return true;
      }
      pathname = url.pathname;
    } else {
      pathname = href.split('?')[0]?.split('#')[0] || href;
    }
  } catch {
    return false;
  }
  const onWorkbench =
    currentPathname === '/workbench' ||
    currentPathname.startsWith('/workbench/');
  if (!onWorkbench) {
    return false;
  }
  const stayingOnWorkbench =
    pathname === '/workbench' || pathname.startsWith('/workbench/');
  return !stayingOnWorkbench;
}

export function getCheckpointStatusBadgeClass(status?: string): string {
  switch ((status || '').toUpperCase()) {
    case 'COMPLETED':
      return 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400';
    case 'FAILED':
      return 'border-red-500/30 bg-red-500/10 text-red-600 dark:text-red-400';
    case 'CANCELED':
      return 'border-zinc-500/30 bg-zinc-500/10 text-zinc-600 dark:text-zinc-400';
    default:
      return 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400';
  }
}

export function getCheckpointEnumBadgeClass(
  value?: string | boolean | null,
  kind: 'status' | 'checkpointType' | 'boolean' = 'status',
): string {
  if (kind === 'boolean') {
    return value
      ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
      : 'border-zinc-500/30 bg-zinc-500/10 text-zinc-600 dark:text-zinc-400';
  }
  const normalized = String(value || '')
    .trim()
    .toUpperCase();
  if (kind === 'checkpointType') {
    switch (normalized) {
      case 'CHECKPOINT_TYPE':
        return 'border-sky-500/30 bg-sky-500/10 text-sky-600 dark:text-sky-400';
      case 'SAVEPOINT_TYPE':
        return 'border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-400';
      case 'COMPLETED_POINT_TYPE':
        return 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400';
      default:
        return 'border-border/60 bg-muted/50 text-muted-foreground';
    }
  }
  switch (normalized) {
    case 'COMPLETED':
    case 'FINISHED':
    case 'SAVEPOINT_DONE':
      return 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400';
    case 'RUNNING':
    case 'DOING_SAVEPOINT':
      return 'border-sky-500/30 bg-sky-500/10 text-sky-600 dark:text-sky-400';
    case 'FAILED':
      return 'border-red-500/30 bg-red-500/10 text-red-600 dark:text-red-400';
    case 'CANCELED':
      return 'border-zinc-500/30 bg-zinc-500/10 text-zinc-600 dark:text-zinc-400';
    case 'CREATED':
    case 'SCHEDULED':
    case 'DEPLOYING':
    case 'INITIALIZING':
    case 'PENDING':
      return 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400';
    default:
      return 'border-border/60 bg-muted/50 text-muted-foreground';
  }
}

export function formatCheckpointFieldValue(
  key: string,
  value: unknown,
): string | null {
  if (value === null || value === undefined || value === '') {
    return '-';
  }
  if (typeof value === 'number') {
    if (/timestamp/i.test(key)) {
      return value > 0 ? formatDateTimeTz(value) : '-';
    }
    if (/state(size|bytes)/i.test(key)) {
      return formatSizeBytes(value);
    }
    return String(value);
  }
  if (typeof value === 'boolean') {
    return value ? 'true' : 'false';
  }
  if (typeof value === 'object') {
    return JSON.stringify(value);
  }
  return String(value);
}

export function buildCheckpointInspectSummary(
  result: RuntimeStorageCheckpointInspectResult | null,
): Array<{label: string; key: string; value: unknown}> {
  const completed = result?.completed_checkpoint || {};
  const pipeline = result?.pipeline_state || {};
  return [
    {
      label: 'Checkpoint ID',
      key: 'checkpointId',
      value: completed.checkpointId,
    },
    {
      label: 'Checkpoint Type',
      key: 'checkpointType',
      value: completed.checkpointType,
    },
    {
      label: 'Pipeline',
      key: 'pipelineId',
      value: completed.pipelineId ?? pipeline.pipelineId,
    },
    {label: 'Job ID', key: 'jobId', value: completed.jobId ?? pipeline.jobId},
    {
      label: 'Triggered',
      key: 'triggerTimestamp',
      value: completed.triggerTimestamp,
    },
    {
      label: 'Completed',
      key: 'completedTimestamp',
      value: completed.completedTimestamp,
    },
    {label: 'State Size', key: 'stateBytes', value: pipeline.stateBytes},
    {
      label: 'Task States',
      key: 'taskStateCount',
      value: completed.taskStateCount,
    },
  ];
}

export function extractCheckpointFileIdentity(
  name?: string,
): {pipelineId: number; checkpointId: number} | null {
  if (!name) {
    return null;
  }
  const fileName = name.split('/').pop() || name;
  const baseName = fileName.replace(/\.[^.]+$/, '');
  const segments = baseName.split('-');
  if (segments.length < 4) {
    return null;
  }
  const pipelineId = Number(segments[segments.length - 2]);
  const checkpointId = Number(segments[segments.length - 1]);
  if (!Number.isInteger(pipelineId) || !Number.isInteger(checkpointId)) {
    return null;
  }
  return {pipelineId, checkpointId};
}

export function nextJobLogTailLines(current: number): number | null {
  for (const step of JOB_LOG_TAIL_STEPS) {
    if (current < step) {
      return step;
    }
  }
  return null;
}

export function nextLogChunkSize(
  current: number,
  logs: string,
  min: number,
  max: number,
): number {
  const actualBytes = new TextEncoder().encode(logs || '').length;
  if (actualBytes >= Math.floor(current * 0.8) && current < max) {
    return Math.min(max, current * 2);
  }
  if (
    actualBytes > 0 &&
    actualBytes <= Math.floor(current * 0.25) &&
    current > min
  ) {
    return Math.max(min, Math.floor(current / 2));
  }
  return current;
}

export function buildCopiedWorkspaceName(
  tree: SyncTaskTreeNode[],
  parentId: number | null,
  originalName: string,
) {
  const dotIndex = originalName.lastIndexOf('.');
  const hasExtension = dotIndex > 0 && dotIndex < originalName.length - 1;
  const base = hasExtension ? originalName.slice(0, dotIndex) : originalName;
  const ext = hasExtension ? originalName.slice(dotIndex) : '';
  let candidate = `${base}_copy${ext}`;
  let counter = 2;
  while (hasDuplicateWorkspaceName(tree, parentId, candidate)) {
    candidate = `${base}_copy_${counter}${ext}`;
    counter += 1;
  }
  return candidate;
}

export function getPendingActionLabel(
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
  actionPending: PendingActionKind | null,
) {
  switch (actionPending) {
    case 'dag':
      return t('buildingDag');
    case 'preview':
      return t('preparingPreview');
    case 'recover':
      return t('recoveringJob');
    case 'run':
      return t('submittingJob');
    case 'stop':
      return t('stoppingJob');
    case 'test_connections':
      return t('testingConnections');
    default:
      return '';
  }
}

export function toObject(value: unknown): Record<string, unknown> {
  if (value && typeof value === 'object' && !Array.isArray(value)) {
    return value as Record<string, unknown>;
  }
  return {};
}

export function flattenTree(nodes: SyncTaskTreeNode[]): SyncTaskTreeNode[] {
  return nodes.flatMap((node) => [node, ...flattenTree(node.children || [])]);
}

export function collectFolderIds(nodes: SyncTaskTreeNode[]): number[] {
  return flattenTree(nodes)
    .filter((node) => node.node_type === 'folder')
    .map((node) => node.id);
}

export function findTreeNode(
  nodes: SyncTaskTreeNode[],
  nodeId: number,
): SyncTaskTreeNode | null {
  for (const node of nodes) {
    if (node.id === nodeId) {
      return node;
    }
    const child = findTreeNode(node.children || [], nodeId);
    if (child) {
      return child;
    }
  }
  return null;
}

export function isTreeDescendant(
  nodes: SyncTaskTreeNode[],
  ancestorId: number,
  candidateId: number,
): boolean {
  const ancestor = findTreeNode(nodes, ancestorId);
  if (!ancestor) {
    return false;
  }
  return flattenTree(ancestor.children || []).some(
    (node) => node.id === candidateId,
  );
}

export function listMoveTargets(
  nodes: SyncTaskTreeNode[],
  source: SyncTaskTreeNode | null,
  rootLabel: string,
): Array<{label: string; value: number | null; depth: number}> {
  const buildPathLabel = (target: SyncTaskTreeNode): string => {
    const segments: string[] = [target.name];
    let cursor = target.parent_id
      ? findTreeNode(nodes, target.parent_id)
      : null;
    while (cursor) {
      segments.unshift(cursor.name);
      cursor = cursor.parent_id ? findTreeNode(nodes, cursor.parent_id) : null;
    }
    return `/${segments.join('/')}`;
  };
  const folders = flattenTree(nodes).filter(
    (node) => node.node_type === 'folder',
  );
  const options: Array<{label: string; value: number | null; depth: number}> =
    source?.node_type === 'file'
      ? []
      : [{label: rootLabel, value: null, depth: 0}];
  for (const folder of folders) {
    if (source) {
      if (folder.id === source.id) {
        continue;
      }
      if (
        source.node_type === 'folder' &&
        isTreeDescendant(nodes, source.id, folder.id)
      ) {
        continue;
      }
    }
    options.push({
      label: buildPathLabel(folder),
      value: folder.id,
      depth: buildPathLabel(folder).split('/').filter(Boolean).length,
    });
  }
  return options;
}

export function getNodeBreadcrumbSegments(
  nodes: SyncTaskTreeNode[],
  targetId: number | null,
): string[] {
  if (!targetId) {
    return [];
  }
  const target = findTreeNode(nodes, targetId);
  if (!target) {
    return [];
  }
  const segments: string[] = [target.name];
  let cursor = target.parent_id ? findTreeNode(nodes, target.parent_id) : null;
  while (cursor) {
    segments.unshift(cursor.name);
    cursor = cursor.parent_id ? findTreeNode(nodes, cursor.parent_id) : null;
  }
  return segments;
}

export function patchTreeNode(
  nodes: SyncTaskTreeNode[],
  task: SyncTask,
): SyncTaskTreeNode[] {
  return nodes.map((node) => {
    if (node.id === task.id) {
      return {
        ...node,
        parent_id: task.parent_id,
        node_type: task.node_type,
        name: task.name,
        description: task.description,
        cluster_id: task.cluster_id,
        content_format: task.content_format,
        content: task.content,
        definition: task.definition,
        current_version: task.current_version,
        status: task.status,
        job_name: task.job_name,
        can_edit: task.can_edit ?? node.can_edit,
        can_run: task.can_run ?? node.can_run,
        is_owner: task.is_owner ?? node.is_owner,
        is_collaborator: task.is_collaborator ?? node.is_collaborator,
        is_public: task.is_public ?? node.is_public,
        access_level: task.access_level ?? node.access_level,
      };
    }
    if (node.children && node.children.length > 0) {
      return {...node, children: patchTreeNode(node.children, task)};
    }
    return node;
  });
}

export type TreeFilterScope = 'all' | 'mine_and_public' | 'only_mine';

export function isNodeMatchingScope(
  node: SyncTaskTreeNode,
  scope: TreeFilterScope,
  currentUserId?: number,
): boolean {
  if (scope === 'all') {
    return true;
  }

  const isMine = Boolean(currentUserId) && node.created_by === currentUserId;
  const isCollaborator = Boolean(node.is_collaborator);

  if (scope === 'only_mine') {
    return isMine;
  }

  if (scope === 'mine_and_public') {
    return isMine || isCollaborator;
  }

  return true;
}

export function filterTree(
  nodes: SyncTaskTreeNode[],
  keyword: string,
  filterScope: TreeFilterScope = 'all',
  currentUserId?: number,
  clusterFilter = 'all',
): SyncTaskTreeNode[] {
  const trimmed = keyword.trim().toLowerCase();

  return nodes
    .map((node) => {
      const children = filterTree(
        node.children || [],
        keyword,
        filterScope,
        currentUserId,
        clusterFilter,
      );

      if (node.node_type === 'folder') {
        const matchesKeyword =
          !trimmed || node.name.toLowerCase().includes(trimmed);
        if (children.length > 0) {
          return {...node, children};
        }
        const matchesScope = isNodeMatchingScope(
          node,
          filterScope,
          currentUserId,
        );
        if (clusterFilter === 'all' && matchesKeyword && matchesScope) {
          return {...node, children};
        }
        return null;
      }

      if (clusterFilter !== 'all' && String(node.cluster_id ?? 0) !== clusterFilter) {
        return null;
      }
      const matchesKeyword =
        !trimmed || node.name.toLowerCase().includes(trimmed);
      const matchesScope = isNodeMatchingScope(
        node,
        filterScope,
        currentUserId,
      );

      if (matchesKeyword && matchesScope) {
        return {...node, children};
      }
      return null;
    })
    .filter(Boolean) as SyncTaskTreeNode[];
}

export function detectVariables(content: string): string[] {
  const matches = [...content.matchAll(/\{\{\s*([^{}]+?)\s*\}\}/g)];
  return Array.from(
    new Set(
      matches.map((match) => match[1]?.trim()).filter(Boolean) as string[],
    ),
  ).sort();
}

export {isReservedBuiltinVariableKey};

export function validateCustomVariableRows(
  rows: VariableRow[],
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
): string | null {
  const seenKeys = new Set<string>();
  for (const row of rows) {
    const key = row.key.trim();
    if (!key) {
      continue;
    }
    if (isReservedBuiltinVariableKey(key)) {
      return t('reservedBuiltinVariableKey', {key: `{{${key}}}`});
    }
    const lower = key.toLowerCase();
    if (seenKeys.has(lower)) {
      return t('duplicateCustomVariableKey');
    }
    seenKeys.add(lower);
  }
  return null;
}

export function extractTaskScheduleValue(
  definition: SyncJSON,
): TaskScheduleValue {
  const schedule = toObject(toObject(definition).schedule);
  return {
    enabled: Boolean(schedule.enabled),
    cron_expr:
      typeof schedule.cron_expr === 'string'
        ? String(schedule.cron_expr)
        : '0 0 * * *',
    timezone:
      typeof schedule.timezone === 'string' &&
      schedule.timezone.trim().length > 0
        ? String(schedule.timezone)
        : 'Asia/Shanghai',
  };
}

export function validateWorkspaceName(
  name: string,
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
): string | null {
  const trimmed = name.trim();
  if (!trimmed) {
    return t('nameRequired');
  }
  if (!WORKSPACE_NAME_PATTERN.test(trimmed)) {
    return t('workspaceNameInvalid');
  }
  return null;
}

export function listSiblingNames(
  tree: SyncTaskTreeNode[],
  parentId: number | null,
  excludeId?: number | null,
): string[] {
  const nodes =
    parentId == null ? tree : findTreeNode(tree, parentId)?.children || [];
  return nodes
    .filter((node) => node.id !== excludeId)
    .map((node) => node.name.trim().toLowerCase());
}

export function hasDuplicateWorkspaceName(
  tree: SyncTaskTreeNode[],
  parentId: number | null,
  name: string,
  excludeId?: number | null,
): boolean {
  const normalized = name.trim().toLowerCase();
  if (!normalized) {
    return false;
  }
  return listSiblingNames(tree, parentId, excludeId).includes(normalized);
}

function extractEngineBodyMessage(raw: string): string | null {
  const match = raw.match(/body=\s*(\{[\s\S]*\})\s*$/);
  if (!match) {
    return null;
  }
  try {
    const parsed: unknown = JSON.parse(match[1]);
    if (
      parsed &&
      typeof parsed === 'object' &&
      typeof (parsed as {message?: unknown}).message === 'string'
    ) {
      return (parsed as {message: string}).message;
    }
  } catch {}
  return null;
}

function shortenExceptionNames(text: string): string {
  return text.replace(/\b(?:[a-zA-Z_$][\w$]*\.){2,}([A-Z][\w$]*)/g, '$1');
}

function formatRawForDisplay(raw: string, engineMessage: string): string {
  if (!engineMessage) {
    return raw;
  }
  const head = raw
    .slice(0, Math.max(0, raw.indexOf('body=')))
    .replace(/[:=]\s*$/, '')
    .trim();
  return head ? `${head}\n\n${engineMessage}` : engineMessage;
}

function extractDeepestCause(text: string): string | null {
  const idx = text.toLowerCase().lastIndexOf('caused by:');
  if (idx < 0) {
    return null;
  }
  const value = text
    .slice(idx + 'caused by:'.length)
    .split(/\r?\n/, 1)[0]
    .trim();
  return value || null;
}

function summarizeEngineMessage(message: string, fallback: string): string {
  const lines = message
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith('at '));
  if (lines.length === 0) {
    return fallback;
  }
  const firstLine = shortenExceptionNames(lines[0]);
  const outer =
    firstLine.match(/ErrorDescription:\[([^\]]+)\]/)?.[1]?.trim() || firstLine;
  const deepest = extractDeepestCause(message);
  const deepestShort = deepest ? shortenExceptionNames(deepest) : '';
  return deepestShort && deepestShort !== outer
    ? `${outer} — ${deepestShort}`
    : outer;
}

export function formatSyncUserFacingError(
  error: unknown,
  fallbackTitle: string,
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
  options?: {preview?: boolean},
): UserFacingErrorState {
  const rawMessage =
    error instanceof Error ? error.message : String(error || t('unknownError'));
  const errorCode =
    error && typeof error === 'object' && 'errorCode' in error
      ? String((error as {errorCode?: unknown}).errorCode ?? '')
      : '';

  const cleanMessage = rawMessage
    .replace(/^sync:\s*/, '')
    .replace(/^java\.lang\.RuntimeException:\s*/, '')
    .replace(/^org\.apache\.seatunnel\.common\.exception\.\w+:\s*/, '')
    .trim();

  if (errorCode === 'restore_checkpoint_not_found') {
    return {
      title: t('restoreCheckpointNotFoundTitle'),
      description: cleanMessage || rawMessage,
      category: 'runtime',
      suggestion: t('restoreCheckpointNotFoundSuggestion'),
      raw: rawMessage,
    };
  }

  if (
    errorCode === 'preview_sink_incompatible' ||
    /PREVIEW_SINK_INCOMPATIBLE|preview sink jar is incompatible/i.test(rawMessage)
  ) {
    return {
      title: t('previewSinkIncompatibleTitle'),
      description: cleanMessage || rawMessage,
      category: 'runtime',
      suggestion: t('previewSinkIncompatibleSuggestion'),
      raw: rawMessage,
    };
  }

  if (
    errorCode === 'connector_init_failed' ||
    /is installed on the cluster but the engine failed to initialize/i.test(
      rawMessage,
    )
  ) {
    return {
      title: t('connectorInitFailedTitle'),
      description: cleanMessage || rawMessage,
      category: 'runtime',
      suggestion: t('connectorInitFailedSuggestion'),
      raw: rawMessage,
    };
  }

  const missingConnector = parseConnectorMissingError(rawMessage, errorCode);
  if (missingConnector) {
    const previewSink =
      Boolean(options?.preview) &&
      missingConnector.pluginType === 'sink' &&
      missingConnector.identifier.toLowerCase() === 'http';
    const identifier = missingConnector.identifier || '-';
    const searchKeyword = (missingConnector.identifier || 'http').toLowerCase();
    return {
      title: t('connectorMissingTitle'),
      description: previewSink
        ? t('connectorMissingPreviewDescription')
        : t('connectorMissingDescription', {
            type: t(`connectorType.${missingConnector.pluginType}`),
            identifier,
          }),
      category: 'connector',
      suggestion: t('connectorMissingSuggestion', {identifier}),
      raw: rawMessage,
      action: {
        label: t('connectorMissingAction'),
        href: `/plugins?q=${encodeURIComponent(searchKeyword)}`,
      },
    };
  }
  if (rawMessage.includes('sync: task has not been published')) {
    return {
      title: t('saveRequiredTitle'),
      description: t('saveRequiredDescription'),
      category: 'general',
      suggestion: t('saveRequiredSuggestion'),
    };
  }

  const pendingSubmit = parseSubmitOutcomePendingError(rawMessage);
  if (pendingSubmit) {
    return {
      title: t('submitOutcomePendingTitle'),
      description: t('submitOutcomePendingDescription', {
        jobId: pendingSubmit.jobId || '-',
        deadline: pendingSubmit.deadline
          ? formatDateTimeTz(pendingSubmit.deadline)
          : '-',
      }),
      category: 'general',
    };
  }

  if (
    /undefined template variable/i.test(cleanMessage) ||
    /未在任务自定义变量或全局变量中配置/i.test(cleanMessage)
  ) {
    return {
      title: t('undefinedVariableTitle') || '未定义的模板变量',
      description: cleanMessage,
      category: 'syntax',
      suggestion: t('undefinedVariableHelp'),
      raw:
        rawMessage.length > cleanMessage.length + 30 ? rawMessage : undefined,
    };
  }

  const engineBodyMessage = extractEngineBodyMessage(rawMessage) ?? '';
  const description = summarizeEngineMessage(
    engineBodyMessage || cleanMessage,
    cleanMessage,
  );
  const raw =
    rawMessage !== description
      ? formatRawForDisplay(rawMessage, engineBodyMessage)
      : undefined;
  const probes = [
    engineBodyMessage ? extractDeepestCause(engineBodyMessage) : null,
    cleanMessage,
  ].filter((probe): probe is string => Boolean(probe));

  for (const probe of probes) {
    if (
      /table[^\n]*(?:doesn't exist|does not exist)/i.test(probe) ||
      /unknown table/i.test(probe) ||
      /table\s+(?:or\s+view\s+)?not\s+found/i.test(probe) ||
      /schema.*not found/i.test(probe)
    ) {
      return {
        title: fallbackTitle,
        description,
        category: 'schema',
        suggestion:
          '请核对任务配置中的 Source/Sink 库表名（database-names / table-names）是否拼写正确，并确认目标库中该表确实已创建。',
        raw,
      };
    }

    if (
      /connection.*(?:refused|timed out|reset)/i.test(probe) ||
      /Communications link failure/i.test(probe) ||
      /failed connect/i.test(probe)
    ) {
      return {
        title: fallbackTitle,
        description,
        category: 'network',
        suggestion:
          '请检查目标数据源的主机地址（Host）和端口（Port）是否可正常连接，确认 SeaTunnel 节点与数据源之间未被安全组或防火墙拦截。',
        raw,
      };
    }

    if (
      /access denied/i.test(probe) ||
      /authentication failed/i.test(probe) ||
      /password\s+authentication/i.test(probe) ||
      /invalid\s+(?:password|credentials?)/i.test(probe) ||
      /incorrect\s+password/i.test(probe)
    ) {
      return {
        title: fallbackTitle,
        description,
        category: 'auth',
        suggestion:
          '请检查数据源连接配置中的用户名与密码，确认该账号已被授予目标数据库的访问及数据读写权限。',
        raw,
      };
    }

    if (
      /configparsefailed/i.test(probe) ||
      /配置解析失败/i.test(probe) ||
      /ConfigException/i.test(probe) ||
      /syntax error/i.test(probe) ||
      /expecting/i.test(probe)
    ) {
      return {
        title: t('configParseFailedTitle'),
        description,
        category: 'syntax',
        suggestion:
          '请检查任务配置的语法结构，特别注意大括号、中括号成对匹配以及字符串引号闭合情况。',
        raw,
      };
    }
  }

  return {
    title: fallbackTitle,
    description: description || t('unknownError'),
    category: 'runtime',
    raw,
  };
}

export function toVariableRows(
  value: unknown,
  typesValue?: unknown,
): VariableRow[] {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return [];
  }
  const typesMap =
    typesValue && typeof typesValue === 'object' && !Array.isArray(typesValue)
      ? (typesValue as Record<string, unknown>)
      : {};
  return Object.entries(value as Record<string, unknown>)
    .filter(([key]) => Boolean(key.trim()))
    .map(([key, item], index) => {
      const type = typesMap[key] === 'secret' ? 'secret' : 'string';
      return {
        id: `${key}-${index}`,
        key,
        value: typeof item === 'string' ? item : String(item ?? ''),
        type,
      };
    });
}

export function fromVariableRows(rows: VariableRow[]): Record<string, string> {
  const result: Record<string, string> = {};
  for (const row of rows) {
    const key = row.key.trim();
    if (!key) {
      continue;
    }
    result[key] = row.value;
  }
  return result;
}

export function fromVariableTypes(
  rows: VariableRow[],
): Record<string, 'string' | 'secret'> {
  const result: Record<string, 'string' | 'secret'> = {};
  for (const row of rows) {
    const key = row.key.trim();
    if (!key) {
      continue;
    }
    result[key] = row.type === 'secret' ? 'secret' : 'string';
  }
  return result;
}

export function getExecutionMode(
  definition: SyncJSON | undefined,
): ExecutionMode {
  const value = definition?.execution_mode;
  if (value === 'local') {
    return 'local';
  }
  return 'cluster';
}

export type ObservabilityMode = 'auto' | 'on' | 'off';

export function getObservabilityMode(
  definition: SyncJSON | undefined,
): ObservabilityMode {
  const value = String(definition?.observability ?? '').toLowerCase();
  if (value === 'on' || value === 'off') {
    return value;
  }
  return 'auto';
}

const REALTIME_ENGINE_RUNNING_STATUSES = new Set([
  'running',
  'cancel_requested',
  'cancelling',
  'doing_savepoint',
]);

export function getRealtimeEntry(job?: SyncJobSummary | null): {
  supported: boolean;
  injected: boolean;
  running: boolean;
  webuiPath: string;
} {
  const spec = (job?.submit_spec ?? {}) as Record<string, unknown>;
  const record = (spec.observability ?? {}) as Record<string, unknown>;
  const isK8sApp = spec.execution_backend === 'kubernetes_application';
  const external = job?.source === 'external';
  const clusterId = Number(spec.cluster_id ?? job?.cluster_id ?? 0);
  const engineJobId = String(job?.engine_job_id ?? '').trim();
  const nonLocal = submitSpecExecutionMode(job?.submit_spec) !== 'local';
  return {
    supported: !isK8sApp && Boolean(engineJobId) && (record.supported === true || (external && nonLocal)),
    injected: !isK8sApp && record.injected === true,
    running: REALTIME_ENGINE_RUNNING_STATUSES.has(String(job?.status ?? '')),
    webuiPath:
      !isK8sApp && clusterId > 0 && engineJobId
        ? withAppBasePath(
            `/api/v1/clusters/${clusterId}/webui/#/jobs/${encodeURIComponent(engineJobId)}`,
          )
        : '',
  };
}

export function extractPreviewRows(
  resultPreview: SyncJSON | undefined,
): Array<Record<string, unknown>> {
  const rows = resultPreview?.rows;
  if (!Array.isArray(rows)) {
    return [];
  }
  return rows.filter(
    (item) => item && typeof item === 'object' && !Array.isArray(item),
  ) as Array<Record<string, unknown>>;
}

export function extractPreviewDatasets(
  resultPreview: SyncJSON | undefined,
): SyncPreviewDataset[] {
  const datasets = resultPreview?.datasets;
  if (Array.isArray(datasets)) {
    return datasets
      .filter(
        (item) => item && typeof item === 'object' && !Array.isArray(item),
      )
      .map((item, index) => {
        const mapped = item as SyncJSON;
        const rows = Array.isArray(mapped.rows)
          ? (mapped.rows.filter(
              (row) => row && typeof row === 'object' && !Array.isArray(row),
            ) as SyncJSON[])
          : [];
        const explicitColumns = Array.isArray(mapped.columns)
          ? mapped.columns.map((column) => String(column))
          : rows.length > 0
            ? Object.keys(rows[0])
            : [];
        return {
          name:
            typeof mapped.name === 'string'
              ? mapped.name
              : `dataset-${index + 1}`,
          catalog: toObject(mapped.catalog),
          columns: explicitColumns,
          rows,
          page: typeof mapped.page === 'number' ? mapped.page : 1,
          page_size:
            typeof mapped.page_size === 'number'
              ? mapped.page_size
              : rows.length || 20,
          total: typeof mapped.total === 'number' ? mapped.total : rows.length,
          updated_at:
            typeof mapped.updated_at === 'string'
              ? mapped.updated_at
              : undefined,
        } satisfies SyncPreviewDataset;
      });
  }
  const rows = extractPreviewRows(resultPreview);
  const columns = extractPreviewColumns(rows, resultPreview);
  if (rows.length === 0 && columns.length === 0) {
    return [];
  }
  return [
    {
      name: 'preview_dataset',
      catalog: {},
      columns,
      rows,
      page: 1,
      page_size: rows.length || 20,
      total: rows.length,
    },
  ];
}

export function extractPreviewColumns(
  rows: Array<Record<string, unknown>>,
  resultPreview: SyncJSON | undefined,
): string[] {
  const explicit = resultPreview?.columns;
  if (Array.isArray(explicit)) {
    return explicit.map((item) => String(item));
  }
  if (rows.length > 0) {
    return Object.keys(rows[0]);
  }
  return [];
}

export function formatCellValue(value: unknown): string {
  if (value === null || value === undefined) {
    return '-';
  }
  if (typeof value === 'object') {
    return JSON.stringify(value);
  }
  return String(value);
}

export function getEngineAPIMode(
  job: {submit_spec?: SyncJSON | SyncJobListSubmitSpec} | null,
): string {
  const mode = job?.submit_spec?.engine_api_mode;
  if (typeof mode === 'string' && mode.trim()) {
    return mode.trim().toLowerCase();
  }
  return 'v2';
}

export function isK8sApplicationJob(
  spec: SyncJSON | SyncJobListSubmitSpec | undefined,
): boolean {
  return (
    typeof spec?.execution_backend === 'string' &&
    spec.execution_backend.trim().toLowerCase() === 'kubernetes_application'
  );
}

export function getK8sAppProtocolLabel(
  job: {submit_spec?: SyncJSON | SyncJobListSubmitSpec} | null,
): string | null {
  const spec = job?.submit_spec;
  if (!isK8sApplicationJob(spec)) {
    return null;
  }
  const rawMode =
    typeof spec?.engine_api_mode === 'string'
      ? spec.engine_api_mode.trim().toLowerCase()
      : '';
  if (rawMode === 'v2') {
    return 'REST V2 · 8080';
  }
  if (rawMode === 'v1') {
    return 'REST V1 · 5801';
  }
  if (rawMode === 'none') {
    return null;
  }
  const engineVersion =
    typeof spec?.engine_version === 'string' ? spec.engine_version.trim() : '';
  if (engineVersion && supportsAppMasterHttpV2(engineVersion)) {
    return 'REST V2 · 8080';
  }
  if (spec?.enable_hazelcast_rest_v1 === true) {
    return 'REST V1 · 5801';
  }
  return null;
}

export function getExecutionChannelLabel(
  job: {submit_spec?: SyncJSON | SyncJobListSubmitSpec} | null,
  variant: 'table' | 'console' | 'detail' = 'table',
): string {
  const spec = job?.submit_spec;
  if (isK8sApplicationJob(spec)) {
    const protocol = getK8sAppProtocolLabel(job);
    if (variant === 'table') {
      return 'K8s App';
    }
    if (variant === 'detail') {
      return protocol ? `K8s App (${protocol})` : 'K8s App';
    }
    if (protocol === 'REST V2 · 8080') {
      return 'K8s App · V2';
    }
    if (protocol === 'REST V1 · 5801') {
      return 'K8s App · V1';
    }
    return 'K8s App';
  }
  if (submitSpecExecutionMode(spec) === 'local') {
    return variant === 'console' ? 'Local Agent' : 'Local';
  }
  if (getEngineAPIMode(job) === 'v1') {
    return variant === 'console' ? 'Legacy REST V1' : 'V1';
  }
  return 'REST V2';
}

export function submitSpecExecutionMode(
  spec: SyncJSON | SyncJobListSubmitSpec | undefined,
): ExecutionMode {
  if (spec?.execution_mode === 'local') {
    return 'local';
  }
  return 'cluster';
}

export function getEngineEndpointLabel(job: SyncJobSummary | null): string {
  if (job && submitSpecExecutionMode(job.submit_spec) === 'local') {
    const installDir = job.submit_spec?.install_dir;
    return typeof installDir === 'string' && installDir.trim()
      ? installDir.trim()
      : 'local-agent';
  }
  const baseURL = job?.submit_spec?.engine_base_url;
  if (typeof baseURL === 'string' && baseURL.trim()) {
    return baseURL.trim();
  }
  return '-';
}

export const TASK_TIMEOUT_MIN_MINUTES = 1;
export const TASK_TIMEOUT_MAX_MINUTES = 120;

export type TaskTimeoutKey = 'submit_timeout_minutes' | 'stop_timeout_minutes';

export const DEFAULT_JOB_CLEANUP_MIN_KEEP = 10;

export const DEFAULT_TASK_JOB_CLEANUP: Required<SyncTaskJobCleanup> = {
  mode: 'custom',
  retention_days: 30,
  success_retention_days: null,
  canceled_retention_days: null,
  failed_retention_days: null,
  max_instances_per_task: 0,
  min_keep_per_task: DEFAULT_JOB_CLEANUP_MIN_KEEP,
};

export function getTaskJobCleanup(
  definition: SyncJSON | undefined,
): SyncTaskJobCleanup {
  const raw = definition?.job_cleanup;
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return {mode: 'inherit'};
  }
  const value = raw as Record<string, unknown>;
  if (value.mode === 'never') {
    return {mode: 'never'};
  }
  if (value.mode !== 'custom') {
    return {mode: 'inherit'};
  }
  const num = (key: keyof SyncTaskJobCleanup) =>
    typeof value[key] === 'number' ? (value[key] as number) : null;
  return {
    mode: 'custom',
    retention_days: num('retention_days') ?? 0,
    success_retention_days: num('success_retention_days'),
    canceled_retention_days: num('canceled_retention_days'),
    failed_retention_days: num('failed_retention_days'),
    max_instances_per_task: num('max_instances_per_task') ?? 0,
    min_keep_per_task: num('min_keep_per_task') ?? DEFAULT_JOB_CLEANUP_MIN_KEEP,
  };
}

export function getTaskTimeoutMinutes(
  definition: SyncJSON | undefined,
  key: TaskTimeoutKey,
): string {
  const value = definition?.[key];
  if (value === undefined || value === null || String(value).trim() === '') {
    return '';
  }
  return String(value).trim();
}

export function parseTaskTimeoutInput(raw: string): number | null | undefined {
  const trimmed = raw.trim();
  if (trimmed === '') {
    return null;
  }
  if (!/^\d+$/.test(trimmed)) {
    return undefined;
  }
  const minutes = Number(trimmed);
  if (
    minutes < TASK_TIMEOUT_MIN_MINUTES ||
    minutes > TASK_TIMEOUT_MAX_MINUTES
  ) {
    return undefined;
  }
  return minutes;
}

export function isSubmitOutcomeUnknown(job?: SyncJobSummary | null): boolean {
  return (
    String(job?.status || '').toLowerCase() === 'pending' &&
    String(job?.submit_spec?.submit_outcome || '') === 'unknown'
  );
}

export function isSubmitOutcomeExpired(job?: SyncJobSummary | null): boolean {
  return String(job?.submit_spec?.submit_outcome || '') === 'expired';
}

export function getSubmitOutcomeDeadline(
  job?: SyncJobSummary | null,
): string | undefined {
  const value = String(job?.submit_spec?.submit_deadline || '').trim();
  return value || undefined;
}

export function getSubmitTimeoutMinutes(job?: SyncJobSummary | null): number {
  const seconds = Number(job?.submit_spec?.submit_timeout_seconds || 0);
  return seconds > 0 ? Math.max(1, Math.round(seconds / 60)) : 5;
}

export function isCancelOutcomeUnknown(job?: SyncJobSummary | null): boolean {
  return String(job?.result_preview?.cancel_outcome || '') === 'unknown';
}

export function isCancelOverdue(job?: SyncJobSummary | null): boolean {
  return job?.cancel_overdue === true;
}

export function isCancelReverted(job?: SyncJobSummary | null): boolean {
  return (
    String(job?.result_preview?.cancel_outcome || '') === 'reverted' &&
    isJobLifecycleActive(getDisplayJobLifecycleStatus(job ?? null))
  );
}

export function getCancelTimeoutMinutes(job?: SyncJobSummary | null): number {
  const seconds = Number(job?.result_preview?.cancel_timeout_seconds || 0);
  return seconds > 0 ? Math.max(1, Math.round(seconds / 60)) : 5;
}

export function parseSubmitOutcomePendingError(
  message: string,
): {jobId: string; deadline: string} | null {
  if (!message.includes('previous submit outcome is still being confirmed')) {
    return null;
  }
  const matched = message.match(
    /job #(\d+) is still being confirmed until (\S+?);/,
  );
  return {jobId: matched?.[1] || '', deadline: matched?.[2] || ''};
}

export function formatJobSyncLagHint(
  job: {
    sync_lag_ms?: number;
    sync_state?: string;
  } | null,
): string | null {
  if (!job) {
    return null;
  }
  const state = String(job.sync_state || '').toLowerCase();
  const lagMs = Number(job.sync_lag_ms || 0);
  if (state !== 'degraded' && state !== 'stale' && lagMs < 20_000) {
    return null;
  }
  if (lagMs <= 0) {
    return state === 'stale' || state === 'degraded' ? 'sync delayed' : null;
  }
  if (lagMs < 1000) {
    return `${lagMs}ms ago`;
  }
  const seconds = Math.round(lagMs / 1000);
  if (seconds < 120) {
    return `${seconds}s ago`;
  }
  const minutes = Math.round(seconds / 60);
  return `${minutes}m ago`;
}

export function getJobStatusBadgeClass(status: string): string {
  switch (
    String(status || '')
      .trim()
      .toUpperCase()
  ) {
    case 'SUCCESS':
    case 'FINISHED':
    case 'SAVEPOINT_DONE':
      return 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400';
    case 'RUNNING':
      return 'border-sky-500/30 bg-sky-500/10 text-sky-600 dark:text-sky-400';
    case 'DOING_SAVEPOINT':
      return 'border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-400';
    case 'FAILED':
      return 'border-red-500/30 bg-red-500/10 text-red-600 dark:text-red-400';
    case 'FAILING':
      return 'border-orange-500/30 bg-orange-500/10 text-orange-600 dark:text-orange-400';
    case 'CANCELING':
      return 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400';
    case 'CANCELED':
    case 'CANCELLED':
      return 'border-zinc-500/30 bg-zinc-500/10 text-zinc-600 dark:text-zinc-400';
    case 'PENDING':
    case 'CREATED':
    case 'SCHEDULED':
    case 'DEPLOYING':
    case 'INITIALIZING':
    case 'STARTING':
    case 'SUBMITTED':
    case 'RECONCILING':
      return 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400';
    default:
      return 'border-border/60 bg-muted/50 text-muted-foreground';
  }
}

export function getJobStatusLabel(status: string): string {
  switch (
    String(status || '')
      .trim()
      .toUpperCase()
  ) {
    case 'SUCCESS':
    case 'FINISHED':
      return 'Success';
    case 'SAVEPOINT_DONE':
      return 'Savepoint Done';
    case 'RUNNING':
      return 'Running';
    case 'DOING_SAVEPOINT':
      return 'Doing Savepoint';
    case 'FAILED':
      return 'Failed';
    case 'FAILING':
      return 'Failing';
    case 'CANCELING':
      return 'Canceling';
    case 'CANCELED':
      return 'Canceled';
    case 'PENDING':
      return 'Pending';
    case 'CREATED':
      return 'Created';
    case 'SCHEDULED':
      return 'Scheduled';
    case 'DEPLOYING':
      return 'Deploying';
    case 'INITIALIZING':
      return 'Initializing';
    case 'STARTING':
      return 'Starting';
    case 'SUBMITTED':
      return 'Submitted';
    case 'RECONCILING':
      return 'Reconciling';
    default:
      return status || '-';
  }
}

export function getDisplayJobLifecycleStatus(
  job: SyncJobSummary | null,
): string {
  if (!job) {
    return '-';
  }
  if (job.source === 'external') {
    if (job.status === 'cancel_requested' || job.status === 'cancelling') {
      return 'CANCELING';
    }
    if (job.status === 'doing_savepoint' || isJobLifecycleTerminal(job.status)) {
      return normalizeJobLifecycleStatus(job.status);
    }
  }
  const rawJobStatus = String(toObject(job.result_preview).job_status || '')
    .trim()
    .toUpperCase();
  if (rawJobStatus) {
    if (
      isJobLifecycleTerminal(job.status) &&
      !isJobLifecycleTerminal(rawJobStatus)
    ) {
      return normalizeJobLifecycleStatus(job.status);
    }
    return rawJobStatus;
  }
  return String(job.status || '-');
}

export function formatJobDateTime(value: string | null | undefined): string {
  if (!value) {
    return '-';
  }
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return '-';
  }
  return formatDateTimeTz(date);
}

export function formatJobDuration(
  startedAt: string | null | undefined,
  finishedAt: string | null | undefined,
): string {
  if (!startedAt) {
    return '-';
  }
  const start = new Date(startedAt);
  if (Number.isNaN(start.getTime())) {
    return '-';
  }
  const end = finishedAt ? new Date(finishedAt) : new Date();
  if (Number.isNaN(end.getTime())) {
    return '-';
  }
  const durationMs = Math.max(0, end.getTime() - start.getTime());
  const seconds = Math.floor(durationMs / 1000);
  if (seconds < 60) {
    return `${seconds}s`;
  }
  const minutes = Math.floor(seconds / 60);
  const remainingSeconds = seconds % 60;
  if (minutes < 60) {
    return `${minutes}m ${String(remainingSeconds).padStart(2, '0')}s`;
  }
  const hours = Math.floor(minutes / 60);
  const remainingMinutes = minutes % 60;
  return `${hours}h ${String(remainingMinutes).padStart(2, '0')}m ${String(remainingSeconds).padStart(2, '0')}s`;
}

export function getRunModeLabel(
  job: SyncJobSummary,
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
): string {
  const runType = String(job.run_type || '')
    .trim()
    .toLowerCase();
  if (runType === 'preview') {
    return t('runModePreview');
  }
  if (runType === 'external' || job.source === 'external') {
    return t('runModeExternal');
  }
  const submitSpec = toObject(job.submit_spec);
  const triggerSource = String(
    submitSpec.trigger_source || submitSpec.trigger_mode || '',
  )
    .trim()
    .toLowerCase();
  const externalRef = String(job.external_ref || '')
    .trim()
    .toLowerCase();
  if (triggerSource === 'dolphin' || externalRef.startsWith('ds:')) {
    return t('runModeDolphin');
  }
  if (
    runType === 'schedule' ||
    runType === 'scheduled' ||
    triggerSource === 'schedule' ||
    triggerSource === 'scheduled'
  ) {
    return t('runModeSchedule');
  }
  return t('runModeManual');
}

export function dolphinPushBlockedReason(
  status?: {
    published_version?: number;
    pushed_version?: number;
    binding?: unknown;
  } | null,
): 'unpublished' | null {
  const published = Number(status?.published_version || 0);
  if (published <= 0) {
    return 'unpublished';
  }
  return null;
}

export function normalizeJobLifecycleStatus(
  status: string | null | undefined,
): string {
  return String(status || '')
    .trim()
    .toUpperCase();
}

export function isJobLifecycleActive(
  status: string | null | undefined,
): boolean {
  switch (normalizeJobLifecycleStatus(status)) {
    case 'PENDING':
    case 'CREATED':
    case 'SCHEDULED':
    case 'DEPLOYING':
    case 'INITIALIZING':
    case 'STARTING':
    case 'SUBMITTED':
    case 'RECONCILING':
    case 'RUNNING':
    case 'FAILING':
    case 'DOING_SAVEPOINT':
    case 'CANCELING':
      return true;
    default:
      return false;
  }
}

export function isJobLifecycleTerminal(
  status: string | null | undefined,
): boolean {
  switch (normalizeJobLifecycleStatus(status)) {
    case 'SUCCESS':
    case 'FINISHED':
    case 'SAVEPOINT_DONE':
    case 'FAILED':
    case 'ENDED_UNKNOWN':
    case 'CANCELED':
    case 'CANCELLED':
      return true;
    default:
      return false;
  }
}

export function canRecoverFromJob(job: SyncJobSummary | null): boolean {
  if (!job || job.run_type === 'preview') {
    return false;
  }
  if (submitSpecExecutionMode(job.submit_spec) === 'local') {
    return false;
  }
  if (!String(job.platform_job_id || '').trim()) {
    return false;
  }
  return isJobLifecycleTerminal(getDisplayJobLifecycleStatus(job));
}

const DELETABLE_JOB_STATUSES: SyncJobStatus[] = [
  'ended_unknown',
  'success',
  'savepoint_done',
  'failed',
  'canceled',
];

export function isJobDeletable(job: SyncJobSummary): boolean {
  return DELETABLE_JOB_STATUSES.includes(job.status);
}

const FORCE_STOPPABLE: SyncJobStatus[] = [
  'pending',
  'running',
  'cancel_requested',
  'cancelling',
  'doing_savepoint',
  'failing',
];

export function isForceStoppable(job: SyncJobSummary) {
  return FORCE_STOPPABLE.includes(job.status);
}

export function getJobActionState(
  job: SyncJobSummary,
  ctx: {
    isAdmin: boolean;
    isOwner: boolean;
    canRun: boolean;
    currentUserId?: number;
    disableRecover: boolean;
  },
): {
  showRecover: boolean;
  canRecover: boolean;
  showStop: boolean;
  canStop: boolean;
  showDelete: boolean;
  canDelete: boolean;
  showForceStop: boolean;
  canForceStop: boolean;
} {
  const showStop = isJobLifecycleActive(getDisplayJobLifecycleStatus(job));
  const external = job.source === 'external';
  const permittedRecover = job.can_recover ?? ctx.canRun;
  const permittedStop =
    job.can_stop ??
    (ctx.isAdmin ||
      ctx.isOwner ||
      (ctx.currentUserId !== undefined &&
        job.created_by === ctx.currentUserId));
  const permittedDelete =
    job.can_delete ??
    (ctx.isAdmin ||
      (!external &&
        (ctx.isOwner ||
          ctx.canRun ||
          (ctx.currentUserId !== undefined &&
            job.created_by === ctx.currentUserId))));
  return {
    showRecover: job.run_type !== 'preview' && !external,
    canRecover:
      !external &&
      !ctx.disableRecover &&
      canRecoverFromJob(job) &&
      permittedRecover,
    showStop,
    canStop: !job.external_run_pending && permittedStop,
    showDelete: isJobDeletable(job),
    canDelete: permittedDelete,
    showForceStop: isForceStoppable(job),
    canForceStop: !job.external_run_pending && (job.can_force_stop ?? permittedDelete),
  };
}

const JOB_RESULT_PREVIEW_LIST_KEYS = new Set([
  'job_status',
  'cancel_outcome',
  'cancel_timeout_seconds',
]);

export function isFullJobRecord(
  job: SyncJobSummary | null | undefined,
): boolean {
  if (!job) {
    return false;
  }
  if ('submitted_content' in toObject(job.submit_spec)) {
    return true;
  }
  return Object.keys(toObject(job.result_preview)).some(
    (key) => !JOB_RESULT_PREVIEW_LIST_KEYS.has(key),
  );
}

export function mergeJobSummaryWithFull(
  row: SyncJobSummary,
  full: SyncJobInstance | null,
): SyncJobInstance {
  const rowPreview = toObject(row.result_preview);
  const rowSpec = toObject(row.submit_spec);
  if (!full) {
    return {
      ...row,
      result_preview: {...rowPreview},
      submit_spec: {...rowSpec},
    } as SyncJobInstance;
  }
  const rowTs = Date.parse(row.updated_at || '');
  const fullTs = Date.parse(full.updated_at || '');
  const rowNewer =
    Number.isFinite(rowTs) && (!Number.isFinite(fullTs) || rowTs >= fullTs);
  if (!rowNewer) {
    return {
      ...row,
      ...full,
      result_preview: {...rowPreview, ...toObject(full.result_preview)},
      submit_spec: {...rowSpec, ...toObject(full.submit_spec)},
    } as SyncJobInstance;
  }
  const fullPreview = toObject(full.result_preview);
  const heavyPreview = Object.fromEntries(
    Object.entries(fullPreview).filter(
      ([key]) => !JOB_RESULT_PREVIEW_LIST_KEYS.has(key),
    ),
  );
  const fullSpec = toObject(full.submit_spec);
  return {
    ...full,
    ...row,
    ...(full.external_runs && {external_runs: full.external_runs}),
    result_preview: {...heavyPreview, ...rowPreview},
    submit_spec:
      'submitted_content' in fullSpec
        ? {...rowSpec, submitted_content: fullSpec.submitted_content}
        : {...rowSpec},
  } as SyncJobInstance;
}

export function getJobSubmittedScript(job: SyncJobInstance | null): {
  content: string;
  format: string;
} | null {
  if (!job) {
    return null;
  }
  const submitSpec = toObject(job.submit_spec);
  const submittedContent = normalizeStoredScriptContent(
    submitSpec.submitted_content,
  );
  if (submittedContent) {
    return {
      content: submittedContent,
      format: String(
        submitSpec.submitted_format || submitSpec.format || 'hocon',
      ),
    };
  }
  const previewContent = String(
    toObject(job.result_preview).preview_content || '',
  ).trim();
  if (previewContent) {
    return {
      content: previewContent,
      format: String(
        toObject(job.result_preview).content_format ||
          submitSpec.format ||
          'hocon',
      ),
    };
  }
  return null;
}

export function buildCheckpointInspectJobConfig(
  job: SyncJobInstance | null,
  editor: EditorState,
  customVariables: VariableRow[],
): RuntimeStorageCheckpointInspectJobConfig | undefined {
  const submittedScript = getJobSubmittedScript(job);
  if (submittedScript?.content?.trim()) {
    return {
      content: submittedScript.content,
      content_format: submittedScript.format || 'hocon',
      variables: {},
    };
  }
  if (!editor.content.trim()) {
    return undefined;
  }
  return {
    content: editor.content,
    content_format: editor.contentFormat || 'hocon',
    variables: fromVariableRows(customVariables),
  };
}

export function normalizeCheckpointActionIdentity(value: unknown): string {
  const raw = String(value || '').trim();
  if (!raw) {
    return '';
  }
  const bracketMatch = raw.match(/\[(.+)\]$/);
  return (bracketMatch?.[1] || raw).trim();
}

export type CheckpointActionViewModel = {
  key: string;
  actionName: string;
  actionState?: Record<string, unknown>;
  taskStatistics?: Record<string, unknown>;
  sourceState?: Record<string, unknown>;
  unsupportedSource?: Record<string, unknown>;
};

export function buildCheckpointActionViewModels(
  result: RuntimeStorageCheckpointInspectResult | null,
): CheckpointActionViewModel[] {
  const actionStates = Array.isArray(result?.action_states)
    ? result.action_states
    : [];
  const taskStatistics = Array.isArray(result?.task_statistics)
    ? result.task_statistics
    : [];
  const sourceStates = Array.isArray(result?.source_state_inspect?.sources)
    ? result.source_state_inspect.sources
    : [];
  const unsupportedSources = Array.isArray(
    result?.source_state_inspect?.unsupported_sources,
  )
    ? result.source_state_inspect.unsupported_sources
    : [];
  const actionMap = new Map<string, CheckpointActionViewModel>();

  const ensureEntry = (name: unknown): CheckpointActionViewModel => {
    const actionName = normalizeCheckpointActionIdentity(name);
    const key = actionName || `unknown-${actionMap.size}`;
    const existing = actionMap.get(key);
    if (existing) {
      return existing;
    }
    const created: CheckpointActionViewModel = {
      key,
      actionName,
    };
    actionMap.set(key, created);
    return created;
  };

  actionStates.forEach((item) => {
    const entry = ensureEntry(item.name);
    entry.actionState = item;
  });
  taskStatistics.forEach((item) => {
    const entry = ensureEntry(item.jobVertexId);
    entry.taskStatistics = item;
  });
  sourceStates.forEach((item) => {
    const entry = ensureEntry(item.actionName);
    entry.sourceState = item;
  });
  unsupportedSources.forEach((item) => {
    const entry = ensureEntry(item.actionName);
    entry.unsupportedSource = item;
  });

  return Array.from(actionMap.values()).sort((left, right) =>
    left.actionName.localeCompare(right.actionName),
  );
}

export type CheckpointSourceSummary = {
  target: string;
  offset: string;
  splitCount: number;
  progress: string;
};

export type CheckpointSubtaskViewRow = {
  subtaskIndex: number;
  splitCount: number;
  bytes: number;
  chunks: number;
  stateSize: number;
  status: string;
  ackTimestamp: unknown;
};

export function summarizeCheckpointSourceState(
  sourceState?: Record<string, unknown> | null,
): CheckpointSourceSummary {
  const subtasks = Array.isArray(sourceState?.subtasks)
    ? (sourceState?.subtasks as Record<string, unknown>[])
    : [];
  const firstSubtask = subtasks[0] || {};
  const firstSplits = Array.isArray(firstSubtask.splits)
    ? (firstSubtask.splits as Record<string, unknown>[])
    : [];
  const firstSplit = firstSplits[0] || {};
  const coordinator = toObject(sourceState?.coordinator);
  const snapshotPhase = toObject(coordinator.snapshotPhase);
  const incrementalPhase = toObject(coordinator.incrementalPhase);
  const startupOffset = toObject(firstSplit.startupOffset);
  const offsetValues = toObject(startupOffset.values);
  const tableIds = Array.isArray(firstSplit.tableIds)
    ? (firstSplit.tableIds as unknown[])
        .map((item) => String(item || '').trim())
        .filter(Boolean)
    : [];
  const processedTables = Array.isArray(snapshotPhase.alreadyProcessedTables)
    ? (snapshotPhase.alreadyProcessedTables as unknown[])
        .map((item) => String(item || '').trim())
        .filter(Boolean)
    : [];
  const pendingTables = Array.isArray(coordinator.pendingTables)
    ? (coordinator.pendingTables as unknown[])
        .map((item) => String(item || '').trim())
        .filter(Boolean)
    : [];
  const tableOffsets = toObject(coordinator.tableOffsets);

  let offset = '-';
  if (offsetValues.file || offsetValues.pos) {
    offset = `${String(offsetValues.file || '').trim()}:${String(
      offsetValues.pos || '',
    ).trim()}`.replace(/:$/, '');
  } else if (offsetValues.scn) {
    offset = `SCN ${String(offsetValues.scn)}`;
  } else if (offsetValues.lsn) {
    offset = `LSN ${String(offsetValues.lsn)}`;
  } else if (offsetValues.commit_lsn) {
    offset = `LSN ${String(offsetValues.commit_lsn)}`;
  } else if (offsetValues.resumeToken) {
    offset = `resumeToken ${String(offsetValues.resumeToken).slice(0, 24)}`;
  } else if (offsetValues.resolvedTs) {
    offset = `resolvedTs ${String(offsetValues.resolvedTs)}`;
  } else if (firstSplit.resolvedTs !== undefined) {
    offset = `resolvedTs ${String(firstSplit.resolvedTs)}`;
  } else if (firstSplit.latestConsumedId) {
    offset = String(firstSplit.latestConsumedId);
  } else if (firstSplit.startCursor) {
    offset = String(firstSplit.startCursor);
  } else if (firstSplit.currentOffset !== undefined) {
    offset = String(firstSplit.currentOffset);
  } else if (offsetValues.timestamp) {
    offset = String(offsetValues.timestamp);
  } else if (firstSplit.startOffset || firstSplit.currentOffset) {
    offset = String(firstSplit.currentOffset || firstSplit.startOffset);
  } else if (firstSplit.recordOffset !== undefined) {
    offset = `record ${String(firstSplit.recordOffset)}`;
  } else if (coordinator.currentSnapshotId !== undefined) {
    offset = `snapshot ${String(coordinator.currentSnapshotId)}`;
  } else if (coordinator.resolvedTs !== undefined) {
    offset = `resolvedTs ${String(coordinator.resolvedTs)}`;
  }

  let target = '-';
  if (tableIds.length > 0) {
    target = tableIds.join(', ');
  } else if (firstSplit.topic) {
    target = [
      String(firstSplit.topic),
      firstSplit.partition !== undefined
        ? `partition ${String(firstSplit.partition)}`
        : '',
    ]
      .filter(Boolean)
      .join(' / ');
  } else if (firstSplit.project || firstSplit.logStore) {
    target = [firstSplit.project, firstSplit.logStore, firstSplit.shardId]
      .filter(
        (item) => item !== undefined && item !== null && String(item) !== '',
      )
      .map((item) => String(item))
      .join(' / ');
  } else if (firstSplit.database || firstSplit.table) {
    target = [firstSplit.database, firstSplit.table]
      .filter(
        (item) => item !== undefined && item !== null && String(item) !== '',
      )
      .map((item) => String(item))
      .join('.');
  } else if (firstSplit.tableName) {
    target = String(firstSplit.tableName);
  } else if (firstSplit.tablePath) {
    target = String(firstSplit.tablePath);
  } else if (firstSplit.tableId) {
    target = String(firstSplit.tableId);
  } else if (processedTables.length > 0) {
    target = processedTables.join(', ');
  } else if (pendingTables.length > 0) {
    target = pendingTables.join(', ');
  } else if (firstSplit.splitId) {
    target = String(firstSplit.splitId);
  }

  let progress = '-';
  if (processedTables.length > 0) {
    progress = `${processedTables.length} tables`;
  } else if (pendingTables.length > 0) {
    progress = `${pendingTables.length} pending`;
  } else if (Object.keys(tableOffsets).length > 0) {
    progress = `${Object.keys(tableOffsets).length} table offsets`;
  } else if (coordinator.pendingSplitCount !== undefined) {
    progress = `${String(coordinator.pendingSplitCount)} pending splits`;
  } else if (coordinator.assignedSplitCount !== undefined) {
    progress = `${String(coordinator.assignedSplitCount)} assigned`;
  } else if (incrementalPhase.className) {
    progress = String(incrementalPhase.className).split('.').pop() || '-';
  }

  const normalized = toObject(sourceState?.normalizedProgress);
  if (normalized.primaryValue) {
    offset = String(normalized.primaryValue);
  }
  if (
    Array.isArray(normalized.targetTables) &&
    normalized.targetTables.length > 0
  ) {
    target = (normalized.targetTables as unknown[]).map(String).join(', ');
  }
  if (normalized.secondaryValue) {
    progress = String(normalized.secondaryValue);
  }

  return {
    target,
    offset,
    splitCount: subtasks.reduce(
      (sum, item) => sum + Number(item.splitCount || 0),
      0,
    ),
    progress,
  };
}

export function toCheckpointNumber(value: unknown): number {
  const numeric = Number(value);
  return Number.isFinite(numeric) ? numeric : 0;
}

export function buildCheckpointSubtaskRows(
  row: CheckpointActionViewModel,
): CheckpointSubtaskViewRow[] {
  const actionState = row.actionState || {};
  const statistics = row.taskStatistics || {};
  const sourceState = row.sourceState || {};
  const stateSubtasks = Array.isArray(actionState.subtasks)
    ? (actionState.subtasks as Record<string, unknown>[])
    : [];
  const statSubtasks = Array.isArray(statistics.subtasks)
    ? (statistics.subtasks as Record<string, unknown>[])
    : [];
  const sourceSubtasks = Array.isArray(sourceState.subtasks)
    ? (sourceState.subtasks as Record<string, unknown>[])
    : [];
  const rowMap = new Map<number, CheckpointSubtaskViewRow>();

  const ensureRow = (index: number): CheckpointSubtaskViewRow => {
    const normalized = Number.isFinite(index) ? index : rowMap.size;
    const existing = rowMap.get(normalized);
    if (existing) {
      return existing;
    }
    const created: CheckpointSubtaskViewRow = {
      subtaskIndex: normalized,
      splitCount: 0,
      bytes: 0,
      chunks: 0,
      stateSize: 0,
      status: '-',
      ackTimestamp: undefined,
    };
    rowMap.set(normalized, created);
    return created;
  };

  stateSubtasks.forEach((item, index) => {
    const rowItem = ensureRow(toCheckpointNumber(item.index ?? index));
    rowItem.bytes = toCheckpointNumber(item.bytes);
    rowItem.chunks = toCheckpointNumber(item.chunks);
  });
  statSubtasks.forEach((item, index) => {
    const rowItem = ensureRow(toCheckpointNumber(item.subtaskIndex ?? index));
    rowItem.stateSize = toCheckpointNumber(item.stateSize);
    rowItem.status = String(item.status || '-');
    rowItem.ackTimestamp = item.ackTimestamp;
  });
  sourceSubtasks.forEach((item, index) => {
    const rowItem = ensureRow(toCheckpointNumber(item.subtaskIndex ?? index));
    rowItem.splitCount = toCheckpointNumber(item.splitCount);
    rowItem.bytes = Math.max(rowItem.bytes, toCheckpointNumber(item.bytes));
  });

  return Array.from(rowMap.values()).sort(
    (left, right) => left.subtaskIndex - right.subtaskIndex,
  );
}

export function summarizeCheckpointSubtaskMetrics(
  rows: CheckpointSubtaskViewRow[],
) {
  const metrics: Array<{
    key: keyof Pick<
      CheckpointSubtaskViewRow,
      'splitCount' | 'bytes' | 'chunks' | 'stateSize'
    >;
    label: string;
  }> = [
    {key: 'splitCount', label: 'Splits'},
    {key: 'bytes', label: 'Bytes'},
    {key: 'chunks', label: 'Chunks'},
    {key: 'stateSize', label: 'State Size'},
  ];
  const aggregate = (mode: 'min' | 'avg' | 'max') => {
    const entry: Record<string, unknown> = {metric: mode};
    metrics.forEach(({key, label}) => {
      const values = rows.map((item) => Number(item[key] || 0));
      if (values.length === 0) {
        entry[label] = 0;
        return;
      }
      if (mode === 'min') {
        entry[label] = Math.min(...values);
        return;
      }
      if (mode === 'max') {
        entry[label] = Math.max(...values);
        return;
      }
      entry[label] = Math.round(
        values.reduce((sum, value) => sum + value, 0) / values.length,
      );
    });
    return entry;
  };
  return [aggregate('min'), aggregate('avg'), aggregate('max')];
}

export function normalizeStoredScriptContent(value: unknown): string {
  const raw = String(value || '').trim();
  if (!raw) {
    return '';
  }
  if (raw.includes('\n') || raw.includes('\r')) {
    return raw;
  }
  if (!/^[A-Za-z0-9+/=]+$/.test(raw) || raw.length % 4 !== 0) {
    return raw;
  }
  try {
    if (typeof window === 'undefined') {
      return raw;
    }
    const decoded = window.atob(raw);
    if (/[\x00-\x08\x0B\x0C\x0E-\x1F]/.test(decoded)) {
      return raw;
    }
    if (
      decoded.includes('env {') ||
      decoded.includes('source {') ||
      decoded.includes('sink {') ||
      decoded.includes('transform {')
    ) {
      return decoded;
    }
    return raw;
  } catch {
    return raw;
  }
}

export function parseMetricNumber(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value;
  }
  if (typeof value === 'string') {
    const cleaned = value.replace(/,/g, '').trim();
    const parsed = Number(cleaned);
    return Number.isFinite(parsed) ? parsed : null;
  }
  return null;
}

export function toNumericMetricMap(value: unknown): Record<string, number> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return {};
  }
  const result: Record<string, number> = {};
  for (const [key, item] of Object.entries(value as Record<string, unknown>)) {
    const num = parseMetricNumber(item);
    if (num !== null) {
      result[key] = num;
    }
  }
  return result;
}

export function extractMetricTablePath(metricKey: string): string {
  const match = String(metricKey || '').match(/^(Source|Sink)\[\d+\]\.(.+)$/i);
  return (match?.[2] || String(metricKey || '')).trim();
}

export function normalizePairingTableKey(tablePath: string): string {
  const path = extractMetricTablePath(tablePath);
  const leaf =
    path.split('.').pop()?.trim().toLowerCase() || path.trim().toLowerCase();
  return leaf.replace(/^archive_/, '');
}

export function countLogicalTables(metricKeys: Iterable<string>): number {
  const keys = new Set<string>();
  for (const raw of metricKeys) {
    const logical = normalizePairingTableKey(String(raw));
    if (logical) {
      keys.add(logical);
    }
  }
  return keys.size;
}

export function extractJobMetricSummary(job: SyncJobInstance): {
  readCount: number | null;
  writeCount: number | null;
  averageSpeed: number | null;
  metricCount: number;
  tableCount: number;
  isMultiTable: boolean;
} {
  const metrics = toObject(job.result_preview?.metrics);
  let readCount = parseMetricNumber(metrics.SourceReceivedCount);
  let writeCount =
    parseMetricNumber(metrics.SinkWriteCount) ??
    parseMetricNumber(metrics.SinkCommittedCount);
  let readQps = parseMetricNumber(metrics.SourceReceivedQPS);
  let writeQps =
    parseMetricNumber(metrics.SinkWriteQPS) ??
    parseMetricNumber(metrics.SinkCommittedQPS);

  const tableSourceCountMap = toNumericMetricMap(
    metrics.TableSourceReceivedCount,
  );
  const tableSinkCountMap = toNumericMetricMap(metrics.TableSinkWriteCount);
  const tableSinkCommittedMap = toNumericMetricMap(
    metrics.TableSinkCommittedCount,
  );
  const tableSourceQpsMap = toNumericMetricMap(metrics.TableSourceReceivedQPS);
  const tableSinkQpsMap = toNumericMetricMap(metrics.TableSinkWriteQPS);

  const uniqueMetricKeys = new Set([
    ...Object.keys(tableSourceCountMap),
    ...Object.keys(tableSinkCountMap),
    ...Object.keys(tableSinkCommittedMap),
  ]);
  const tableCount = countLogicalTables(uniqueMetricKeys);

  if (readCount === null && Object.keys(tableSourceCountMap).length > 0) {
    readCount = Object.values(tableSourceCountMap).reduce(
      (acc, val) => acc + val,
      0,
    );
  }

  if (writeCount === null) {
    const sinkMap =
      Object.keys(tableSinkCountMap).length > 0
        ? tableSinkCountMap
        : tableSinkCommittedMap;
    if (Object.keys(sinkMap).length > 0) {
      writeCount = Object.values(sinkMap).reduce((acc, val) => acc + val, 0);
    }
  }

  if (readQps === null && Object.keys(tableSourceQpsMap).length > 0) {
    readQps = Object.values(tableSourceQpsMap).reduce(
      (acc, val) => acc + val,
      0,
    );
  }
  if (writeQps === null && Object.keys(tableSinkQpsMap).length > 0) {
    writeQps = Object.values(tableSinkQpsMap).reduce(
      (acc, val) => acc + val,
      0,
    );
  }

  let averageSpeed: number | null = null;
  if (readQps !== null && writeQps !== null) {
    averageSpeed = (readQps + writeQps) / 2;
  } else if (readQps !== null) {
    averageSpeed = readQps;
  } else if (writeQps !== null) {
    averageSpeed = writeQps;
  }

  return {
    readCount,
    writeCount,
    averageSpeed,
    metricCount: Object.keys(metrics).length,
    tableCount,
    isMultiTable: tableCount > 1,
  };
}

export function formatMetricValue(value: number | null, digits = 0): string {
  if (value === null) {
    return '-';
  }
  return digits > 0 ? value.toFixed(digits) : String(Math.round(value));
}

export function formatMetricDisplayValue(value: unknown): string {
  if (value === null || value === undefined) {
    return '-';
  }
  if (typeof value === 'number') {
    return Number.isFinite(value) ? value.toLocaleString() : String(value);
  }
  if (typeof value === 'boolean') {
    return value ? 'true' : 'false';
  }
  if (typeof value === 'string') {
    return value;
  }
  if (Array.isArray(value)) {
    if (value.length === 0) {
      return '[]';
    }
    const allPrimitive = value.every(
      (item) =>
        item === null ||
        item === undefined ||
        typeof item === 'string' ||
        typeof item === 'number' ||
        typeof item === 'boolean',
    );
    if (allPrimitive) {
      return value.map((item) => formatMetricDisplayValue(item)).join(', ');
    }
    try {
      return JSON.stringify(value);
    } catch {
      return '[array]';
    }
  }
  if (typeof value === 'object') {
    const entries = Object.entries(value as Record<string, unknown>);
    if (entries.length === 0) {
      return '{}';
    }
    const allPrimitive = entries.every(
      ([, item]) =>
        item === null ||
        item === undefined ||
        typeof item === 'string' ||
        typeof item === 'number' ||
        typeof item === 'boolean',
    );
    if (allPrimitive) {
      return entries
        .map(([key, item]) => `${key}: ${formatMetricDisplayValue(item)}`)
        .join(', ');
    }
    try {
      return JSON.stringify(value);
    } catch {
      return '[object]';
    }
  }
  return String(value);
}

export function formatRateDisplay(
  value: string | number | null | undefined,
): string {
  if (value === null || value === undefined || value === '') {
    return '-';
  }
  const numeric =
    typeof value === 'number' ? value : Number(String(value).trim());
  if (!Number.isFinite(numeric)) {
    return '-';
  }
  return String(Math.round(numeric * 100) / 100);
}

export function formatMetricCompactValue(value: number): string {
  if (value >= 1_000_000_000) {
    return `${(value / 1_000_000_000).toFixed(2)} B`;
  }
  if (value >= 1_000_000) {
    return `${(value / 1_000_000).toFixed(2)} M`;
  }
  if (value >= 1_000) {
    return `${(value / 1_000).toFixed(2)} K`;
  }
  return String(Math.round(value));
}

export {
  buildDisplayLogLines,
  getLogLineClass,
  splitLogLines,
} from '@/lib/log-utils';

export function getPreviewRowKindBadgeClass(value: string): string {
  const normalized = value.trim().toUpperCase();
  switch (normalized) {
    case 'INSERT':
    case '+I':
      return 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400';
    case 'UPDATE':
    case 'UPDATE_AFTER':
    case '+U':
      return 'border-sky-500/30 bg-sky-500/10 text-sky-600 dark:text-sky-400';
    case 'DELETE':
    case 'UPDATE_BEFORE':
    case '-D':
    case '-U':
      return 'border-rose-500/30 bg-rose-500/10 text-rose-600 dark:text-rose-400';
    default:
      return 'border-border/60 bg-muted/50 text-muted-foreground';
  }
}

export function resolveTaskAccessLevel(
  task?: {
    access_level?: SyncTaskAccessLevel | string | null;
    is_public?: boolean | string | null;
    definition?: SyncJSON | null;
  } | null,
): SyncTaskAccessLevel {
  if (task) {
    const rawLevel = task.access_level ?? task.definition?.access_level;
    if (typeof rawLevel === 'string') {
      const normalized = rawLevel.trim().toLowerCase();
      if (
        normalized === 'private' ||
        normalized === 'public_readonly' ||
        normalized === 'public_editable'
      ) {
        return normalized;
      }
    }
    const rawPublic = task.is_public ?? task.definition?.is_public;
    if (
      rawPublic === false ||
      (typeof rawPublic === 'string' && rawPublic.toLowerCase() === 'false')
    ) {
      return 'private';
    }
  }
  return 'public_readonly';
}

export function extractEditorState(task?: SyncTask | null): EditorState {
  if (!task) {
    return EMPTY_EDITOR;
  }
  const accessLevel = resolveTaskAccessLevel(task);
  return {
    id: task.id,
    parentId: task.parent_id,
    name: task.name || '',
    description: task.description || '',
    clusterId: task.cluster_id ? String(task.cluster_id) : '',
    contentFormat: 'hocon',
    content: task.content || '',
    definition: task.definition || {},
    currentVersion: task.current_version || 0,
    unpublishedChanges: task.unpublished_changes,
    status: task.status || 'draft',
    createdBy: task.created_by,
    canEdit: task.can_edit ?? true,
    canRun: task.can_run ?? true,
    isOwner: task.is_owner ?? true,
    isCollaborator: task.is_collaborator ?? false,
    isPublic: accessLevel !== 'private',
    accessLevel,
  };
}

export function extractEditorStateFromTreeNode(
  task?: SyncTaskTreeNode | null,
): EditorState {
  if (!task) {
    return EMPTY_EDITOR;
  }
  const accessLevel = resolveTaskAccessLevel(task);
  return {
    id: task.id,
    parentId: task.parent_id,
    name: task.name,
    description: task.description || '',
    clusterId: task.cluster_id ? String(task.cluster_id) : '',
    contentFormat: 'hocon',
    content: task.content || '',
    definition: task.definition || {},
    currentVersion: task.current_version || 0,
    status: task.status || 'draft',
    createdBy: task.created_by,
    canEdit: task.can_edit ?? true,
    canRun: task.can_run ?? true,
    isOwner: task.is_owner ?? true,
    isCollaborator: task.is_collaborator ?? false,
    isPublic: accessLevel !== 'private',
    accessLevel,
  };
}

export function extractVariableRowsFromDefinition(
  definition: SyncJSON,
): VariableRow[] {
  return toVariableRows(
    definition?.custom_variables,
    definition?.custom_variable_types,
  );
}

export function resolveFolderParent(
  selectedNodeId: number | null,
  tree: SyncTaskTreeNode[],
): number | null {
  if (!selectedNodeId) {
    return null;
  }
  const node = flattenTree(tree).find((item) => item.id === selectedNodeId);
  if (!node) {
    return null;
  }
  return node.node_type === 'folder' ? node.id : node.parent_id || null;
}

export function buildDefaultContent(_format: SyncFormat): string {
  return (
    'env {\n' +
    '  job.mode = "BATCH"\n' +
    '  parallelism = 1\n' +
    '  job.retry.times = 0\n' +
    '  job.retry.interval.seconds = 3\n' +
    '  min-pause = -1\n' +
    '  savemode.execute.location = "CLUSTER"\n' +
    '  \n' +
    '  # Checkpoint configuration\n' +
    '  checkpoint.interval = 10000\n' +
    '  checkpoint.timeout = 30000\n' +
    '}\n' +
    '\n' +
    'source {\n' +
    '  FakeSource {\n' +
    '    result_table_name = "fake_source_table"\n' +
    '    row.num = 16\n' +
    '    schema = {\n' +
    '      fields {\n' +
    '        id = "bigint"\n' +
    '        name = "string"\n' +
    '        age = "int"\n' +
    '      }\n' +
    '    }\n' +
    '  }\n' +
    '}\n' +
    '\n' +
    'transform {\n' +
    '}\n' +
    '\n' +
    'sink {\n' +
    '  Console {\n' +
    '    source_table_name = "fake_source_table"\n' +
    '  }\n' +
    '}\n'
  );
}

export function formatMetricWithUnit(
  value: unknown,
  unit: 'rows' | 'qps' | 'bps',
): string {
  if (value === null || value === undefined || value === '') {
    return '-';
  }
  const raw =
    typeof value === 'string' || typeof value === 'number'
      ? Number(value)
      : Number.NaN;
  if (!Number.isFinite(raw)) {
    return formatMetricDisplayValue(value);
  }
  const compact = formatMetricCompactValue(raw);
  if (unit === 'rows') {
    return `${compact} rows`;
  }
  if (unit === 'qps') {
    return `${compact} QPS`;
  }
  const scaled = compact.match(/^(.*) ([KMB])$/);
  if (scaled) {
    return `${scaled[1]} ${{K: 'KB', M: 'MB', B: 'GB'}[scaled[2] as 'K' | 'M' | 'B']}/s`;
  }
  return `${compact} B/s`;
}

export function getMetricValue(
  metrics: Record<string, unknown>,
  key: string,
): unknown {
  return metrics[key];
}

export function buildMetricHighlights(
  metrics: Record<string, unknown>,
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
): Array<{key: string; label: string; value: string; raw: string}> {
  return [
    {
      key: 'sourceRows',
      label: t('metricHighlightSourceRows'),
      value: formatMetricWithUnit(
        getMetricValue(metrics, 'SourceReceivedCount'),
        'rows',
      ),
      raw: formatMetricDisplayValue(
        getMetricValue(metrics, 'SourceReceivedCount'),
      ),
    },
    {
      key: 'sinkRows',
      label: t('metricHighlightSinkRows'),
      value: formatMetricWithUnit(
        getMetricValue(metrics, 'SinkWriteCount'),
        'rows',
      ),
      raw: formatMetricDisplayValue(getMetricValue(metrics, 'SinkWriteCount')),
    },
    {
      key: 'committedRows',
      label: t('metricHighlightCommittedRows'),
      value: formatMetricWithUnit(
        getMetricValue(metrics, 'SinkCommittedCount'),
        'rows',
      ),
      raw: formatMetricDisplayValue(
        getMetricValue(metrics, 'SinkCommittedCount'),
      ),
    },
    {
      key: 'readSpeed',
      label: t('metricHighlightReadSpeed'),
      value: formatMetricWithUnit(
        getMetricValue(metrics, 'SourceReceivedBytesPerSeconds'),
        'bps',
      ),
      raw: formatMetricDisplayValue(
        getMetricValue(metrics, 'SourceReceivedBytesPerSeconds'),
      ),
    },
    {
      key: 'writeSpeed',
      label: t('metricHighlightWriteSpeed'),
      value: formatMetricWithUnit(
        getMetricValue(metrics, 'SinkWriteBytesPerSeconds'),
        'bps',
      ),
      raw: formatMetricDisplayValue(
        getMetricValue(metrics, 'SinkWriteBytesPerSeconds'),
      ),
    },
    {
      key: 'writeQps',
      label: t('metricHighlightWriteQps'),
      value: formatMetricWithUnit(
        getMetricValue(metrics, 'SinkWriteQPS'),
        'qps',
      ),
      raw: formatMetricDisplayValue(getMetricValue(metrics, 'SinkWriteQPS')),
    },
  ];
}

export function toStringMetricMap(value: unknown): Record<string, string> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return {};
  }
  return Object.fromEntries(
    Object.entries(value as Record<string, unknown>).map(([key, item]) => [
      key,
      formatMetricDisplayValue(item),
    ]),
  );
}

export type MetricUnitMode = 'rows' | 'bytes';

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const;

export function formatByteParts(bytes: number): {value: string; unit: string} {
  if (!Number.isFinite(bytes)) {
    return {value: '-', unit: ''};
  }
  const sign = bytes < 0 ? '-' : '';
  let size = Math.abs(bytes);
  let idx = 0;
  while (size >= 1024 && idx < BYTE_UNITS.length - 1) {
    size /= 1024;
    idx += 1;
  }
  const num = idx === 0 ? Math.round(size).toLocaleString() : size.toFixed(1);
  return {value: `${sign}${num}`, unit: BYTE_UNITS[idx]};
}

export function formatByteRateParts(bps: number): {
  value: string;
  unit: string;
} {
  const parts = formatByteParts(bps);
  if (!parts.unit) {
    return parts;
  }
  return {value: parts.value, unit: `${parts.unit}/s`};
}

export function formatBytesCompact(bytes: number): string {
  const parts = formatByteParts(bytes);
  return parts.unit ? `${parts.value} ${parts.unit}` : parts.value;
}

export function formatByteRateCompact(bps: number): string {
  const parts = formatByteRateParts(bps);
  return parts.unit ? `${parts.value} ${parts.unit}` : parts.value;
}

function sumNumericMetricMap(value: unknown): number | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return null;
  }
  let found = false;
  let total = 0;
  for (const item of Object.values(value as Record<string, unknown>)) {
    const parsed = parseMetricNumber(item);
    if (parsed !== null) {
      found = true;
      total += Math.max(0, parsed);
    }
  }
  return found ? total : null;
}

export function resolveMetricByteTotals(metrics: Record<string, unknown>): {
  readBytes: number | null;
  writeBytes: number | null;
  committedBytes: number | null;
  readBps: number | null;
  writeBps: number | null;
} {
  const readBytes =
    parseMetricNumber(metrics.SourceReceivedBytes) ??
    sumNumericMetricMap(metrics.TableSourceReceivedBytes);
  const writeBytes =
    parseMetricNumber(metrics.SinkWriteBytes) ??
    sumNumericMetricMap(metrics.TableSinkWriteBytes);
  const committedBytes =
    parseMetricNumber(metrics.SinkCommittedBytes) ??
    sumNumericMetricMap(metrics.TableSinkCommittedBytes);
  const readBps =
    parseMetricNumber(metrics.SourceReceivedBytesPerSeconds) ??
    sumNumericMetricMap(metrics.TableSourceReceivedBytesPerSeconds);
  const writeBps =
    parseMetricNumber(metrics.SinkWriteBytesPerSeconds) ??
    sumNumericMetricMap(metrics.TableSinkWriteBytesPerSeconds);
  return {readBytes, writeBytes, committedBytes, readBps, writeBps};
}

export function hasMetricByteData(metrics: Record<string, unknown>): boolean {
  const totals = resolveMetricByteTotals(metrics);
  return (
    totals.readBytes !== null ||
    totals.writeBytes !== null ||
    totals.committedBytes !== null
  );
}

export function buildPerTableMetricRows(metrics: Record<string, unknown>) {
  const sourceCount = toStringMetricMap(metrics.TableSourceReceivedCount);
  const sourceBytes = toStringMetricMap(metrics.TableSourceReceivedBytes);
  const sourceQps = toStringMetricMap(metrics.TableSourceReceivedQPS);
  const sourceBps = toStringMetricMap(
    metrics.TableSourceReceivedBytesPerSeconds,
  );
  const sinkCount = toStringMetricMap(metrics.TableSinkWriteCount);
  const sinkBytes = toStringMetricMap(metrics.TableSinkWriteBytes);
  const sinkQps = toStringMetricMap(metrics.TableSinkWriteQPS);
  const sinkBps = toStringMetricMap(metrics.TableSinkWriteBytesPerSeconds);
  const committedCount = toStringMetricMap(metrics.TableSinkCommittedCount);
  const committedBytes = toStringMetricMap(metrics.TableSinkCommittedBytes);

  const allTables = Array.from(
    new Set([
      ...Object.keys(sourceCount),
      ...Object.keys(sourceBytes),
      ...Object.keys(sourceQps),
      ...Object.keys(sourceBps),
      ...Object.keys(sinkCount),
      ...Object.keys(sinkBytes),
      ...Object.keys(sinkQps),
      ...Object.keys(sinkBps),
      ...Object.keys(committedCount),
      ...Object.keys(committedBytes),
    ]),
  ).sort();

  return allTables.map((table) => {
    const path = extractMetricTablePath(table);
    const match = table.match(/^(Source|Sink)\[(\d+)\]\.(.+)$/i);
    const nodeType = match?.[1]
      ? match[1][0].toUpperCase() + match[1].slice(1).toLowerCase()
      : 'Table';
    const nodeIndex = match?.[2] ? Number(match[2]) + 1 : null;
    const tablePath = path || table;
    return {
      rawTable: table,
      nodeLabel: nodeIndex !== null ? `${nodeType} #${nodeIndex}` : nodeType,
      rowTone:
        nodeType === 'Source'
          ? 'source'
          : nodeType === 'Sink'
            ? 'sink'
            : 'neutral',
      tablePath,
      sourceCount: sourceCount[table] || '-',
      sourceBytes: sourceBytes[table] || '-',
      sourceQps: sourceQps[table] || '-',
      sourceBps: sourceBps[table] || '-',
      sinkCount: sinkCount[table] || '-',
      sinkBytes: sinkBytes[table] || '-',
      sinkQps: sinkQps[table] || '-',
      sinkBps: sinkBps[table] || '-',
      committedCount: committedCount[table] || '-',
      committedBytes: committedBytes[table] || '-',
    };
  });
}

export function buildPairedMetricRows(
  metrics: Record<string, unknown>,
  alignment: MetricTableAlignment = {},
) {
  if (alignment.source && alignment.sink) {
    const sourceKeys = new Set([
      ...Object.keys(toObject(metrics.TableSourceReceivedCount)),
      ...Object.keys(toObject(metrics.TableSourceReceivedBytes)),
      ...Object.keys(toObject(metrics.TableSourceReceivedQPS)),
      ...Object.keys(toObject(metrics.TableSourceReceivedBytesPerSeconds)),
    ]);
    const sinkKeys = new Set([
      ...Object.keys(toObject(metrics.TableSinkWriteCount)),
      ...Object.keys(toObject(metrics.TableSinkWriteBytes)),
      ...Object.keys(toObject(metrics.TableSinkWriteQPS)),
      ...Object.keys(toObject(metrics.TableSinkWriteBytesPerSeconds)),
      ...Object.keys(toObject(metrics.TableSinkCommittedCount)),
      ...Object.keys(toObject(metrics.TableSinkCommittedBytes)),
    ]);
    if (sourceKeys.size > 0 || sinkKeys.size > 0) {
      const sumMap = (value: unknown, keys: Set<string>): number | null => {
        const map = toNumericMetricMap(value);
        let total = 0;
        let found = false;
        keys.forEach((key) => {
          if (map[key] !== undefined) {
            total += map[key];
            found = true;
          }
        });
        return found ? total : null;
      };
      const display = (value: number | null): string =>
        value === null ? '-' : formatMetricDisplayValue(value);
      const floor = (
        value: number | null,
        jobValue: unknown,
      ): number | null => {
        const jobNum = parseMetricNumber(jobValue);
        if (jobNum === null) {
          return value;
        }
        return Math.max(value ?? 0, jobNum);
      };
      const sourceCountNum = floor(
        sumMap(metrics.TableSourceReceivedCount, sourceKeys),
        metrics.SourceReceivedCount,
      );
      const sinkCountNum = floor(
        sumMap(metrics.TableSinkWriteCount, sinkKeys),
        metrics.SinkWriteCount ?? metrics.SinkCommittedCount,
      );
      const committedCountNum = floor(
        sumMap(metrics.TableSinkCommittedCount, sinkKeys),
        metrics.SinkCommittedCount,
      );
      const sourceBytesNum = floor(
        sumMap(metrics.TableSourceReceivedBytes, sourceKeys),
        metrics.SourceReceivedBytes,
      );
      const sinkBytesNum = floor(
        sumMap(metrics.TableSinkWriteBytes, sinkKeys),
        metrics.SinkWriteBytes,
      );
      const committedBytesNum = floor(
        sumMap(metrics.TableSinkCommittedBytes, sinkKeys),
        metrics.SinkCommittedBytes,
      );
      const sourceQpsNum = floor(
        sumMap(metrics.TableSourceReceivedQPS, sourceKeys),
        metrics.SourceReceivedQPS,
      );
      const sinkQpsNum = floor(
        sumMap(metrics.TableSinkWriteQPS, sinkKeys),
        metrics.SinkWriteQPS,
      );
      const sourceBpsNum = floor(
        sumMap(metrics.TableSourceReceivedBytesPerSeconds, sourceKeys),
        metrics.SourceReceivedBytesPerSeconds,
      );
      const sinkBpsNum = floor(
        sumMap(metrics.TableSinkWriteBytesPerSeconds, sinkKeys),
        metrics.SinkWriteBytesPerSeconds,
      );
      return [
        {
          key: 'link',
          sourceNode: alignment.source.nodeLabel,
          sourceTable: alignment.source.tablePath,
          sourceRawTables: Array.from(sourceKeys).sort(),
          sinkNode: alignment.sink.nodeLabel,
          sinkTable: alignment.sink.tablePath,
          sinkRawTables: Array.from(sinkKeys).sort(),
          sourceCount: display(sourceCountNum),
          sourceBytes: display(sourceBytesNum),
          sourceQps: display(sourceQpsNum),
          sourceBps: display(sourceBpsNum),
          sinkCount: display(sinkCountNum),
          sinkBytes: display(sinkBytesNum),
          sinkQps: display(sinkQpsNum),
          sinkBps: display(sinkBpsNum),
          countDiff:
            sourceCountNum !== null && sinkCountNum !== null
              ? sinkCountNum - sourceCountNum
              : null,
          committedCount: display(committedCountNum),
          committedBytes: display(committedBytesNum),
          sourceCountNum: sourceCountNum ?? 0,
          sinkCountNum: sinkCountNum ?? 0,
          committedCountNum: committedCountNum ?? 0,
          hasCommittedCount: committedCountNum !== null,
          sourceBytesNum: sourceBytesNum ?? 0,
          sinkBytesNum: sinkBytesNum ?? 0,
          committedBytesNum: committedBytesNum ?? 0,
          hasCommittedBytes: committedBytesNum !== null,
          sourceBpsNum,
          sinkBpsNum,
        },
      ];
    }
  }
  const perTableRows = buildPerTableMetricRows(metrics);
  const sourceBuckets = new Map<string, typeof perTableRows>();
  const sinkBuckets = new Map<string, typeof perTableRows>();
  for (const row of perTableRows) {
    const key = normalizePairingTableKey(row.tablePath);
    if (row.rowTone === 'source') {
      const current = sourceBuckets.get(key) || [];
      current.push(row);
      sourceBuckets.set(key, current);
    } else if (row.rowTone === 'sink') {
      const current = sinkBuckets.get(key) || [];
      current.push(row);
      sinkBuckets.set(key, current);
    }
  }
  const keys = Array.from(
    new Set([
      ...Array.from(sourceBuckets.keys()),
      ...Array.from(sinkBuckets.keys()),
    ]),
  ).sort();
  return keys
    .map((key) => {
      const sourceRows = sourceBuckets.get(key) || [];
      const sinkRows = sinkBuckets.get(key) || [];
      if (sourceRows.length === 1 && sinkRows.length === 1) {
        const source = sourceRows[0];
        const sink = sinkRows[0];
        const parseMetricNum = (v: string): number | null => {
          if (!v || v === '-') {
            return null;
          }
          const num = Number(v.replace(/,/g, ''));
          return isNaN(num) ? null : num;
        };
        const srcNum = parseMetricNum(source.sourceCount);
        const sinkNum = parseMetricNum(sink.sinkCount);
        const committedCountNum = parseMetricNum(sink.committedCount);
        const sourceBytesNum = parseMetricNum(source.sourceBytes);
        const sinkBytesNum = parseMetricNum(sink.sinkBytes);
        const committedBytesNum = parseMetricNum(sink.committedBytes);
        const sourceBpsNum = parseMetricNum(source.sourceBps);
        const sinkBpsNum = parseMetricNum(sink.sinkBps);
        const countDiff =
          srcNum !== null && sinkNum !== null ? sinkNum - srcNum : null;

        return {
          key,
          sourceNode: source.nodeLabel,
          sourceTable: source.tablePath,
          sinkNode: sink.nodeLabel,
          sinkTable: sink.tablePath,
          sourceCount: source.sourceCount,
          sourceBytes: source.sourceBytes,
          sourceQps: source.sourceQps,
          sourceBps: source.sourceBps,
          sinkCount: sink.sinkCount,
          sinkBytes: sink.sinkBytes,
          sinkQps: sink.sinkQps,
          sinkBps: sink.sinkBps,
          countDiff,
          committedCount: sink.committedCount,
          committedBytes: sink.committedBytes,
          sourceCountNum: srcNum ?? 0,
          sinkCountNum: sinkNum ?? 0,
          committedCountNum: committedCountNum ?? 0,
          hasCommittedCount: committedCountNum !== null,
          sourceBytesNum: sourceBytesNum ?? 0,
          sinkBytesNum: sinkBytesNum ?? 0,
          committedBytesNum: committedBytesNum ?? 0,
          hasCommittedBytes: committedBytesNum !== null,
          sourceBpsNum,
          sinkBpsNum,
        };
      }
      return null;
    })
    .filter((item): item is NonNullable<typeof item> => item !== null);
}

export type MetricFlowTone = 'neutral' | 'warning' | 'danger';
export type MetricFlowCountState =
  | 'empty'
  | 'balanced'
  | 'behind'
  | 'ahead'
  | 'writeZero';
export type MetricFlowSpeedState = 'idle' | 'balanced' | 'lag' | 'lead';

export interface MetricFlowConclusionSegment {
  key: string;
  values?: Record<string, string | number>;
}

export interface MetricFlowSummary {
  readCount: number;
  writeCount: number;
  committedCount: number;
  pendingCommitCount: number;
  backlogCount: number;
  overWriteCount: number;
  countState: MetricFlowCountState;
  speedState: MetricFlowSpeedState;
  speedRatio: number | null;
  hasCommitMetric: boolean;
  tone: MetricFlowTone;
  segments: MetricFlowConclusionSegment[];
}

export function summarizeMetricFlow(
  metrics: Record<string, unknown>,
  opts?: {failed?: boolean; unit?: MetricUnitMode},
): MetricFlowSummary {
  const unit: MetricUnitMode = opts?.unit ?? 'rows';
  const isBytes = unit === 'bytes';
  const byteTotals = isBytes ? resolveMetricByteTotals(metrics) : null;
  const readCount = Math.max(
    0,
    isBytes
      ? (byteTotals?.readBytes ?? 0)
      : (parseMetricNumber(metrics.SourceReceivedCount) ?? 0),
  );
  const writeCount = Math.max(
    0,
    isBytes
      ? (byteTotals?.writeBytes ?? 0)
      : (parseMetricNumber(metrics.SinkWriteCount) ?? 0),
  );
  const committedRaw = isBytes
    ? (byteTotals?.committedBytes ?? null)
    : parseMetricNumber(metrics.SinkCommittedCount);
  const hasCommitMetric = committedRaw !== null;
  const committedCount = hasCommitMetric
    ? Math.max(0, Math.min(committedRaw, writeCount))
    : 0;
  const pendingCommitCount =
    isBytes && !hasCommitMetric ? 0 : Math.max(0, writeCount - committedCount);
  const backlogCount = Math.max(0, readCount - writeCount);
  const overWriteCount = Math.max(0, writeCount - readCount);

  const countState: MetricFlowCountState =
    readCount === 0 && writeCount === 0
      ? 'empty'
      : readCount > 0 && writeCount === 0
        ? 'writeZero'
        : overWriteCount > 0
          ? 'ahead'
          : backlogCount > 0
            ? 'behind'
            : 'balanced';

  const srcBps = Math.max(
    0,
    parseMetricNumber(metrics.SourceReceivedBytesPerSeconds) ?? 0,
  );
  const sinkBps = Math.max(
    0,
    parseMetricNumber(metrics.SinkWriteBytesPerSeconds) ?? 0,
  );
  let speedState: MetricFlowSpeedState = 'idle';
  let speedRatio: number | null = null;
  if (srcBps > 0 && sinkBps > 0) {
    speedRatio = sinkBps / srcBps;
    speedState =
      speedRatio < 0.8 ? 'lag' : speedRatio > 1.25 ? 'lead' : 'balanced';
  } else if (srcBps > 0 && sinkBps === 0) {
    speedState = 'lag';
  } else if (srcBps === 0 && sinkBps > 0) {
    speedState = 'lead';
  }

  const segments: MetricFlowConclusionSegment[] = [];
  if (countState === 'empty') {
    segments.push({key: 'metricFlowEmpty'});
  } else if (countState === 'writeZero') {
    segments.push({key: 'metricFlowWriteZero'});
  } else if (countState === 'behind') {
    segments.push({
      key: 'metricFlowBehind',
      values: {percent: Math.round((writeCount / readCount) * 100)},
    });
  } else if (countState === 'ahead') {
    segments.push(
      isBytes
        ? {
            key: 'metricFlowExtraWriteBytes',
            values: {value: formatBytesCompact(overWriteCount)},
          }
        : {
            key: 'pipelineExtraWrite',
            values: {count: formatMetricCompactValue(overWriteCount)},
          },
    );
  } else {
    segments.push({
      key: isBytes ? 'metricFlowVolumeBalanced' : 'metricFlowBalanced',
    });
  }
  if (
    speedState === 'lag' &&
    countState !== 'empty' &&
    countState !== 'writeZero'
  ) {
    segments.push({
      key: 'pipelineSpeedLag',
      values: {
        percent: `${speedRatio !== null ? Math.round(speedRatio * 100) : 0}%`,
      },
    });
  }
  if (writeCount > 0) {
    if (pendingCommitCount > 0) {
      segments.push(
        isBytes
          ? {
              key: 'metricFlowPendingCommitBytes',
              values: {value: formatBytesCompact(pendingCommitCount)},
            }
          : {
              key: 'metricFlowPendingCommitCount',
              values: {count: formatMetricCompactValue(pendingCommitCount)},
            },
      );
    } else if (hasCommitMetric && committedCount >= writeCount) {
      segments.push({key: 'metricFlowAllCommitted'});
    }
  }

  const tone: MetricFlowTone = opts?.failed
    ? 'danger'
    : countState === 'behind' ||
        countState === 'writeZero' ||
        pendingCommitCount > 0 ||
        speedState === 'lag'
      ? 'warning'
      : 'neutral';

  return {
    readCount,
    writeCount,
    committedCount,
    pendingCommitCount,
    backlogCount,
    overWriteCount,
    countState,
    speedState,
    speedRatio,
    hasCommitMetric,
    tone,
    segments,
  };
}

export type MetricFlowBarSegmentKey =
  | 'committed'
  | 'written'
  | 'pendingCommit'
  | 'backlog';

export interface MetricFlowBarSegment {
  key: MetricFlowBarSegmentKey;
  value: number;
  share: number;
}

export interface MetricFlowBar {
  total: number;
  segments: MetricFlowBarSegment[];
  overWriteCount: number;
}

export function buildMetricFlowBar(
  readCount: number,
  writeCount: number,
  committedCount: number,
  opts?: {hasCommitMetric?: boolean},
): MetricFlowBar {
  const read = Math.max(0, readCount);
  const write = Math.max(0, writeCount);
  const backlog = Math.max(0, read - write);
  const overWrite = Math.max(0, write - read);
  const total = Math.max(read, write);
  const share = (value: number) => (total > 0 ? value / total : 0);
  if (opts?.hasCommitMetric === false) {
    return {
      total,
      segments: [
        {key: 'written', value: write, share: share(write)},
        {key: 'backlog', value: backlog, share: share(backlog)},
      ],
      overWriteCount: overWrite,
    };
  }
  const committed = Math.max(0, Math.min(committedCount, write));
  const pendingCommit = Math.max(0, write - committed);
  return {
    total,
    segments: [
      {key: 'committed', value: committed, share: share(committed)},
      {key: 'pendingCommit', value: pendingCommit, share: share(pendingCommit)},
      {key: 'backlog', value: backlog, share: share(backlog)},
    ],
    overWriteCount: overWrite,
  };
}

export interface MetricFlowSankeyLabels {
  committed: string;
  written?: string;
  pendingCommit: string;
  backlog: string;
  otherSources: (count: number) => string;
  otherSink: string;
}

export interface MetricFlowSankeyColors {
  table: string | ((pair: {srcLabel: string; sinkLabel: string}) => string);
  outcome: string;
  pending?: string;
  warning: string;
}

export interface MetricFlowSankeyNode {
  id: string;
  label: string;
  color?: string;
}

export interface MetricFlowSankeyLink {
  id?: string;
  source: string;
  target: string;
  value: number;
}

export interface MetricFlowSankey {
  nodes: MetricFlowSankeyNode[];
  links: MetricFlowSankeyLink[];
  totalLinks: number;
  mergedLinks: number;
}

export function buildMetricFlowSankey(
  metrics: Record<string, unknown>,
  opts: {
    labels: MetricFlowSankeyLabels;
    colors: MetricFlowSankeyColors;
    maxLinks?: number;
    unit?: MetricUnitMode;
  },
): MetricFlowSankey {
  const {labels, colors} = opts;
  const unit: MetricUnitMode = opts.unit ?? 'rows';
  const isBytes = unit === 'bytes';
  const maxLinks = Math.max(1, Math.floor(opts.maxLinks ?? 8));
  const paired = buildPairedMetricRows(metrics);
  const byteCommitAvailable =
    !isBytes || paired.some((row) => row.hasCommittedBytes);
  const numbered = paired
    .map((row) => {
      const read = Math.max(
        0,
        isBytes ? row.sourceBytesNum : row.sourceCountNum,
      );
      const write = Math.max(0, isBytes ? row.sinkBytesNum : row.sinkCountNum);
      const committedRaw = isBytes
        ? byteCommitAvailable
          ? row.committedBytesNum
          : write
        : row.committedCountNum;
      return {
        key: row.key,
        sourceTable: row.sourceTable || row.sourceNode,
        sinkTable: row.sinkTable || row.sinkNode,
        read,
        write,
        committed: Math.max(
          0,
          Math.min(committedRaw, Math.max(write, committedRaw)),
        ),
      };
    })
    .filter((link) => link.read > 0 || link.write > 0);
  numbered.sort((a, b) => b.read - a.read);
  const shown = numbered.slice(0, maxLinks);
  const rest = numbered.slice(maxLinks);

  interface FlowPair {
    srcId: string;
    srcLabel: string;
    sinkId: string;
    sinkLabel: string;
    read: number;
    write: number;
    committed: number;
  }
  const pairs: FlowPair[] = shown.map((link) => ({
    srcId: `s:${link.key}`,
    srcLabel: link.sourceTable,
    sinkId: `t:${link.key}`,
    sinkLabel: link.sinkTable,
    read: link.read,
    write: link.write,
    committed: link.committed,
  }));
  if (rest.length > 0) {
    pairs.push({
      srcId: 's:__other__',
      srcLabel: labels.otherSources(rest.length),
      sinkId: 't:__other__',
      sinkLabel: labels.otherSink,
      read: rest.reduce((sum, link) => sum + link.read, 0),
      write: rest.reduce((sum, link) => sum + link.write, 0),
      committed: rest.reduce((sum, link) => sum + link.committed, 0),
    });
  }

  const links: MetricFlowSankeyLink[] = [];
  const nodes: MetricFlowSankeyNode[] = [];
  const outcomeId = byteCommitAvailable ? 'o:committed' : 'o:written';
  const outcomeLabel = byteCommitAvailable
    ? labels.committed
    : (labels.written ?? labels.committed);
  let hasCommitted = false;
  let hasPending = false;
  let hasBacklog = false;
  for (const pair of pairs) {
    const committed = Math.min(pair.committed, pair.write);
    const pending = byteCommitAvailable
      ? Math.max(0, pair.write - committed)
      : 0;
    const backlog = Math.max(0, pair.read - pair.write);
    const pairColor =
      typeof colors.table === 'function'
        ? colors.table({srcLabel: pair.srcLabel, sinkLabel: pair.sinkLabel})
        : colors.table;
    nodes.push({id: pair.srcId, label: pair.srcLabel, color: pairColor});
    if (pair.write > 0) {
      nodes.push({id: pair.sinkId, label: pair.sinkLabel, color: pairColor});
      links.push({source: pair.srcId, target: pair.sinkId, value: pair.write});
      if (committed > 0) {
        links.push({source: pair.sinkId, target: outcomeId, value: committed});
        hasCommitted = true;
      }
      if (pending > 0) {
        links.push({source: pair.sinkId, target: 'o:pending', value: pending});
        hasPending = true;
      }
    }
    if (backlog > 0) {
      links.push({source: pair.srcId, target: 'o:backlog', value: backlog});
      hasBacklog = true;
    }
  }
  if (hasCommitted) {
    nodes.push({id: outcomeId, label: outcomeLabel, color: colors.outcome});
  }
  if (hasPending) {
    nodes.push({
      id: 'o:pending',
      label: labels.pendingCommit,
      color: colors.pending ?? colors.warning,
    });
  }
  if (hasBacklog) {
    nodes.push({id: 'o:backlog', label: labels.backlog, color: colors.warning});
  }
  return {nodes, links, totalLinks: numbered.length, mergedLinks: rest.length};
}

export function classifyMetricGroup(key: string): MetricGroupKey {
  const normalized = key.toLowerCase();
  if (
    normalized.includes('source') ||
    normalized.includes('read') ||
    normalized.includes('receive')
  ) {
    return 'read';
  }
  if (
    normalized.includes('sink') ||
    normalized.includes('write') ||
    normalized.includes('commit')
  ) {
    return 'write';
  }
  if (
    normalized.includes('qps') ||
    normalized.includes('tps') ||
    normalized.includes('speed') ||
    normalized.includes('rate') ||
    normalized.includes('throughput')
  ) {
    return 'throughput';
  }
  if (
    normalized.includes('latency') ||
    normalized.includes('delay') ||
    normalized.includes('duration') ||
    normalized.includes('cost')
  ) {
    return 'latency';
  }
  if (
    normalized.includes('status') ||
    normalized.includes('error') ||
    normalized.includes('fail') ||
    normalized.includes('retry')
  ) {
    return 'status';
  }
  return 'other';
}

export function isZeroMetricValue(value: unknown): boolean {
  if (typeof value === 'number') {
    return value === 0;
  }
  if (typeof value === 'string') {
    const trimmed = value.trim();
    return trimmed !== '' && Number(trimmed) === 0;
  }
  if (value && typeof value === 'object' && !Array.isArray(value)) {
    const values = Object.values(value as Record<string, unknown>);
    return values.length > 0 && values.every((item) => isZeroMetricValue(item));
  }
  return false;
}

export function buildMetricGroups(
  metrics: unknown,
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
): Array<{
  key: MetricGroupKey;
  title: string;
  items: Array<{key: string; value: unknown}>;
}> {
  const rawMetrics = Object.entries(toObject(metrics));
  const groups: Record<MetricGroupKey, Array<{key: string; value: unknown}>> = {
    read: [],
    write: [],
    throughput: [],
    latency: [],
    status: [],
    other: [],
  };
  for (const [key, value] of rawMetrics) {
    groups[classifyMetricGroup(key)].push({key, value});
  }
  const metadata: Array<{key: MetricGroupKey; title: string}> = [
    {key: 'read', title: t('metricGroupRead')},
    {key: 'write', title: t('metricGroupWrite')},
    {key: 'throughput', title: t('metricGroupThroughput')},
    {key: 'latency', title: t('metricGroupLatency')},
    {key: 'status', title: t('metricGroupStatus')},
    {key: 'other', title: t('metricGroupOther')},
  ];
  return metadata
    .map((item) => ({
      ...item,
      items: groups[item.key].sort((left, right) =>
        left.key.localeCompare(right.key),
      ),
    }))
    .filter((item) => item.items.length > 0);
}

export function normalizePluginIdentity(value?: string | null): string {
  return String(value || '')
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]/g, '');
}

export function buildTemplatePluginItems(
  plugins: SyncPluginFactoryInfo[],
): TemplatePluginItem[] {
  return (plugins || [])
    .map((item) => {
      return {
        value: item.factory_identifier,
        label: item.factory_identifier,
        origin: item.origin,
      };
    })
    .filter(
      (item) =>
        normalizePluginIdentity(item.value) !==
        normalizePluginIdentity('MultiTableSink'),
    )
    .sort((left, right) => left.label.localeCompare(right.label));
}

export function resolveEditorPluginContext(
  content: string,
  lineNumber: number,
): {
  pluginType: SyncPluginType | null;
  factoryIdentifier: string | null;
  inEnvBlock: boolean;
} {
  const lines = content.split('\n').slice(0, Math.max(lineNumber, 1));
  const blockStack: string[] = [];
  let pluginType: SyncPluginType | null = null;
  let factoryIdentifier: string | null = null;
  let inEnvBlock = false;

  for (const rawLine of lines) {
    const line = rawLine.replace(/#.*$/, '').trim();
    if (!line) {
      continue;
    }
    const opens = (line.match(/\{/g) || []).length;
    const closes = (line.match(/\}/g) || []).length;
    if (blockStack.length === 0 && /^env\s*\{$/i.test(line)) {
      inEnvBlock = true;
      blockStack.push('env');
      continue;
    }
    const typeMatch = line.match(/^(source|transform|sink|catalog)\s*\{$/i);
    if (typeMatch && blockStack.length === 0) {
      pluginType = typeMatch[1].toLowerCase() as SyncPluginType;
      blockStack.push(pluginType);
      continue;
    }
    if (
      pluginType &&
      !factoryIdentifier &&
      blockStack.length === 1 &&
      opens > 0 &&
      closes === 0
    ) {
      const pluginMatch = line.match(/^([A-Za-z0-9_.-]+)\s*\{$/);
      if (pluginMatch) {
        factoryIdentifier = pluginMatch[1];
        blockStack.push(factoryIdentifier);
        continue;
      }
    }
    for (let index = 0; index < opens; index += 1) {
      blockStack.push('{');
    }
    for (let index = 0; index < closes; index += 1) {
      const popped = blockStack.pop();
      if (popped === 'env') {
        inEnvBlock = false;
      } else if (popped && factoryIdentifier && popped === factoryIdentifier) {
        factoryIdentifier = null;
      } else if (popped && pluginType && popped === pluginType) {
        pluginType = null;
      }
    }
  }

  return {pluginType, factoryIdentifier, inEnvBlock};
}

export function findTopLevelBlockInsertOffset(
  content: string,
  pluginType: SyncPluginType,
): number | null {
  const lines = content.split('\n');
  let depth = 0;
  let insideTarget = false;
  let offset = 0;

  for (const rawLine of lines) {
    const line = rawLine.replace(/#.*$/, '').trim();
    const opens = (line.match(/\{/g) || []).length;
    const closes = (line.match(/\}/g) || []).length;
    if (!insideTarget && depth === 0 && line === `${pluginType} {`) {
      insideTarget = true;
      depth += opens - closes;
      offset += rawLine.length + 1;
      continue;
    }
    if (insideTarget && depth === 1 && closes > 0) {
      return offset;
    }
    depth += opens - closes;
    offset += rawLine.length + 1;
  }

  return null;
}

export function resolveOptionKeyFromLine(
  lineContent: string,
  column: number,
): {
  key: string | null;
  startColumn: number;
  endColumn: number;
} {
  const commentedMatch = lineContent.match(/^(\s*#+\s*)([A-Za-z0-9_.-]+)/);
  if (commentedMatch?.[2]) {
    const key = commentedMatch[2];
    const startColumn = commentedMatch[1].length + 1;
    const endColumn = startColumn + key.length;
    if (column >= startColumn && column <= endColumn) {
      return {key, startColumn, endColumn};
    }
    return {key: null, startColumn, endColumn};
  }

  const assignmentMatch = lineContent.match(/^(\s*)([A-Za-z0-9_.-]+)\s*=/);
  if (!assignmentMatch || !assignmentMatch[2]) {
    return {key: null, startColumn: column, endColumn: column};
  }
  const key = assignmentMatch[2];
  const startColumn = assignmentMatch[1].length + 1;
  const endColumn = startColumn + key.length;
  if (column < startColumn || column > endColumn) {
    return {key: null, startColumn, endColumn};
  }
  return {key, startColumn, endColumn};
}

export function buildInsertedTemplateContent(
  content: string,
  pluginType: SyncPluginType,
  pluginBlock: string,
): {
  nextContent: string;
  startOffset: number;
  endOffset: number;
} {
  const existingInsertOffset = findTopLevelBlockInsertOffset(
    content,
    pluginType,
  );
  if (existingInsertOffset !== null) {
    const insertText = `  ${pluginBlock.replace(/\n/g, '\n  ')}\n`;
    const nextContent =
      content.slice(0, existingInsertOffset) +
      insertText +
      content.slice(existingInsertOffset);
    return {
      nextContent,
      startOffset: existingInsertOffset,
      endOffset: existingInsertOffset + insertText.length - 1,
    };
  }

  const prefix = content.trim().length > 0 ? '\n\n' : '';
  const wrappedBlock = `${pluginType} {\n  ${pluginBlock.replace(
    /\n/g,
    '\n  ',
  )}\n}`;
  const nextContent = `${content}${prefix}${wrappedBlock}`;
  return {
    nextContent,
    startOffset: content.length + prefix.length,
    endOffset: nextContent.length,
  };
}

export function curatedTemplateRef(item: SyncCuratedTemplateView) {
  return item.origin === 'builtin'
    ? {builtin_id: item.builtin_id}
    : {id: item.id};
}

export function curatedTemplateKey(item: SyncCuratedTemplateView) {
  return item.origin === 'builtin' ? `builtin-${item.builtin_id}` : `user-${item.id}`;
}

function normalizeCuratedEnvBlock(block: string): string {
  const trimmed = block.trim();
  if (!trimmed) {
    return 'env {\n}';
  }
  if (/(^|\n)\s*env\s*\{/i.test(trimmed)) {
    return trimmed;
  }
  return `env {\n  ${trimmed.replace(/\n/g, '\n  ')}\n}`;
}

export function buildInsertedCuratedContent(
  content: string,
  section: 'env' | 'source' | 'transform' | 'sink' | 'combo',
  curatedContent: string,
): {
  nextContent: string;
  startOffset: number;
  endOffset: number;
  replacesAll?: boolean;
} {
  const block = curatedContent.trim();
  if (section === 'combo') {
    return {
      nextContent: block,
      startOffset: 0,
      endOffset: block.length,
      replacesAll: true,
    };
  }
  if (section === 'env') {
    const envBlock = normalizeCuratedEnvBlock(block);
    const match = content.match(/(^|\n)env\s*\{/);
    if (match && match.index !== undefined) {
      const start = match.index + (match[1] === '\n' ? 1 : 0);
      const brace = content.indexOf('{', start);
      const end = findMatchingBraceOffset(content, brace);
      if (end > brace) {
        const nextContent =
          content.slice(0, start) + envBlock + content.slice(end + 1);
        return {
          nextContent,
          startOffset: start,
          endOffset: start + envBlock.length,
        };
      }
    }
    const prefix = content.trim().length > 0 ? '\n\n' : '';
    const nextContent = `${envBlock}${prefix}${content}`;
    return {
      nextContent,
      startOffset: 0,
      endOffset: envBlock.length,
    };
  }
  return buildInsertedTemplateContent(content, section, block);
}

function findMatchingBraceOffset(content: string, openIdx: number): number {
  if (openIdx < 0 || content[openIdx] !== '{') {
    return -1;
  }
  let depth = 0;
  let inSingle = false;
  let inDouble = false;
  let escape = false;
  for (let i = openIdx; i < content.length; i++) {
    const ch = content[i];
    if (escape) {
      escape = false;
      continue;
    }
    if (ch === '\\' && (inSingle || inDouble)) {
      escape = true;
      continue;
    }
    if (!inDouble && ch === "'") {
      inSingle = !inSingle;
      continue;
    }
    if (!inSingle && ch === '"') {
      inDouble = !inDouble;
      continue;
    }
    if (inSingle || inDouble) {
      continue;
    }
    if (ch === '{') {
      depth++;
    } else if (ch === '}') {
      depth--;
      if (depth === 0) {
        return i;
      }
    }
  }
  return -1;
}

export async function findSyncJobsByIdInput(
  listJobs: (
    params: SyncJobListParams,
  ) => Promise<{items?: SyncJobSummary[] | null}>,
  input: string,
  options?: {firstOnly?: boolean},
): Promise<SyncJobSummary[]> {
  const raw = input.trim().replace(/^#+/, '');
  if (!/^\d+$/.test(raw)) {
    return [];
  }
  const found: SyncJobSummary[] = [];
  const seen = new Set<number>();
  const push = async (params: SyncJobListParams) => {
    if (options?.firstOnly && found.length) {
      return;
    }
    const data = await listJobs({current: 1, size: 1, ...params});
    const job = data.items?.[0];
    if (job && !seen.has(job.id)) {
      seen.add(job.id);
      found.push(job);
    }
  };
  if (raw.length <= 10) {
    await push({job_id: Number(raw)});
  }
  await push({platform_job_id: raw});
  await push({engine_job_id: raw});
  return found;
}
