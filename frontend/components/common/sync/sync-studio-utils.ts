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

import type * as Monaco from 'monaco-editor';
import type {useTranslations} from 'next-intl';
import type {
  RuntimeStorageCheckpointInspectJobConfig,
  RuntimeStorageCheckpointInspectResult,
} from '@/lib/services/cluster/types';
import type {
  CreateSyncTaskRequest,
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
export type { SyncTaskTreeNode, SyncTask };

/** 顶栏草稿保存状态 / Top-bar draft save status */
export type DraftSaveStatus = 'idle' | 'saving' | 'saved' | 'error';
import type {CustomVariableItem} from './CustomVariableDialog';
import type {TaskScheduleValue} from './TaskScheduleSidebarPanel';
import {formatDateTimeTz} from '@/lib/timezone';
import {isReservedBuiltinVariableKey} from './builtin-time-variables';
import type {MetricTableAlignment} from './metric-table-alignment';

// ==========================================
// 状态与类型定义
// State and Type Definitions
// ==========================================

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
  // 能直接修复的错误给出一个跳转动作（如去插件市场安装连接器）。
  // Fixable errors carry one navigation action (e.g. install the connector from the plugin market).
  action?: {label: string; href: string};
}

// 引擎缺连接器的原始措辞（SeaTunnel API-06）；后端已归类的消息里也保留这段原文。
// The engine's raw "missing connector" wording (SeaTunnel API-06); backend-classified messages keep it verbatim.
const ENGINE_CONNECTOR_MISSING_PATTERN =
  /Unable to create a (source|sink|transform) for identifier '([^']+)'/i;

// 压平异常链的分层标记；有链时只认某一层确实报「找不到插件」的确定信号，否则深层原因
// （如 JDBC 连不通）被 API-06 外层措辞包成同一句，不能算缺连接器。
// Chain-layer markers for flattened exceptions; with a chain present, only a definitive
// "plugin absent" signal in some layer counts — otherwise a deeper cause (e.g. JDBC
// unreachable) wrapped in the same API-06 wording must not read as a missing connector.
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

/**
 * 从错误消息中识别「集群缺连接器」；后端 error_code 与消息原文任一命中即可。
 * Detect "cluster lacks a connector" from an error; either the backend error_code or the raw message is enough.
 */
export function parseConnectorMissingError(
  message: string,
  errorCode?: string,
): ConnectorMissingInfo | null {
  const match = ENGINE_CONNECTOR_MISSING_PATTERN.exec(message);
  if (match) {
    const segments = message.split(CAUSED_BY_SPLIT);
    if (
      segments.length > 1 &&
      !segments.some(segment =>
        PLUGIN_ABSENT_PATTERNS.some(pattern => pattern.test(segment)),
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

// 右侧属性边栏选项卡类型：设置 / 定时调度 / 版本历史 / 全局变量
// Right sidebar tab types: settings / schedule / versions / globals
export type RightSidebarTab =
  | 'settings'
  | 'templates'
  | 'schedule'
  | 'versions'
  | 'globals';
export type BottomConsoleTab = 'jobs' | 'logs' | 'preview' | 'checkpoint';
export type ExecutionMode = 'cluster' | 'local';
export type LogFilterMode = 'all' | 'warn' | 'error';
export type PendingActionKind = 'dag' | 'preview' | 'test_connections' | 'recover';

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

// ==========================================
// 常量定义
// Constants
// ==========================================

export const LOG_CHUNK_BASE_BYTES = 64 * 1024;
export const LOG_CHUNK_MAX_BYTES = 1024 * 1024;
export const EXPANDED_LOG_CHUNK_BASE_BYTES = 256 * 1024;
export const EXPANDED_LOG_CHUNK_MAX_BYTES = 2 * 1024 * 1024;
export const WORKSPACE_TABS_STORAGE_KEY = 'data-sync-studio:workspace-tabs';

/**
 * 工作台左右侧栏开合偏好（localStorage）。
 * 左右各自独立；无「一键两边都收 / 专注模式」入口（#110 AC3）。
 * Workbench left/right sidebar collapse prefs (localStorage).
 * Sides are independent; no one-click collapse-both / Focus Mode entry (#110 AC3).
 */
export const STUDIO_LAYOUT_STORAGE_KEY = 'stx_studio_layout_prefs';

export type StudioLayoutPrefs = {
  leftCollapsed: boolean;
  rightCollapsed: boolean;
  leftWidth: number;
  rightWidth: number;
  consoleHeight: number;
};

/** 资源栏宽度下限/上限（px）。 / Explorer width bounds in px. */
export const STUDIO_LEFT_WIDTH_MIN = 180;
export const STUDIO_LEFT_WIDTH_MAX = 420;
/** 右侧栏宽度下限/上限（px）。 / Right sidebar width bounds in px. */
export const STUDIO_RIGHT_WIDTH_MIN = 280;
export const STUDIO_RIGHT_WIDTH_MAX = 560;
/** 控制台高度下限/上限与两档预设（px）。 / Console height bounds and snap presets in px. */
export const STUDIO_CONSOLE_HEIGHT_MIN = 140;
export const STUDIO_CONSOLE_HEIGHT_MAX = 560;
export const STUDIO_CONSOLE_HEIGHT_COMPACT = 260;
export const STUDIO_CONSOLE_HEIGHT_EXPANDED = 390;
/**
 * 无 localStorage 记录时：左目录展开、右高级配置收起；之后记住上次开合与尺寸。
 * With no stored record: left explorer open, right advanced sidebar collapsed; then remember last state and sizes.
 */
export const DEFAULT_STUDIO_LAYOUT_PREFS: StudioLayoutPrefs = {
  leftCollapsed: false,
  rightCollapsed: true,
  leftWidth: 240,
  rightWidth: 360,
  consoleHeight: STUDIO_CONSOLE_HEIGHT_COMPACT,
};

export function clampStudioLeftWidth(value: number): number {
  return Math.min(STUDIO_LEFT_WIDTH_MAX, Math.max(STUDIO_LEFT_WIDTH_MIN, Math.round(value)));
}

export function clampStudioRightWidth(value: number): number {
  return Math.min(STUDIO_RIGHT_WIDTH_MAX, Math.max(STUDIO_RIGHT_WIDTH_MIN, Math.round(value)));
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
  return typeof value === 'number' && Number.isFinite(value) ? clamp(value) : fallback;
}

/**
 * 从 localStorage 读取工作台侧栏开合偏好；非法或缺失时回落默认值。
 * Read workbench sidebar collapse prefs from localStorage; fall back on invalid/missing data.
 */
export function readStudioLayoutPrefs(
  storage?: Pick<Storage, 'getItem'> | null,
): StudioLayoutPrefs {
  const store =
    storage ??
    (typeof window !== 'undefined' ? window.localStorage : null);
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

/**
 * 将工作台侧栏开合偏好写入 localStorage（忽略配额等写入失败）。
 * Persist workbench sidebar collapse prefs to localStorage (ignore write failures).
 */
export function writeStudioLayoutPrefs(
  prefs: StudioLayoutPrefs,
  storage?: Pick<Storage, 'setItem'> | null,
): void {
  const store =
    storage ??
    (typeof window !== 'undefined' ? window.localStorage : null);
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
  } catch {
    // 隐私模式 / 配额满时静默忽略，不影响本次会话布局。
    // Ignore private-mode / quota errors; in-session layout still works.
  }
}

/**
 * 按左右开合状态生成主网格列宽（收起列 0px 释放宽度；开关在顶栏两端，#110 AC11）。
 * Build main grid column widths (0px when collapsed frees width; toggles live on topbar ends, #110 AC11).
 *
 * 注意：主网格必须 column-gap:0，展开侧用侧栏自身 mr-2/ml-2 补间距，
 * 否则 0px 列旁的 gap 会留下细缝。
 * Note: the main grid must use column-gap:0 and open-side mr-2/ml-2 for spacing,
 * otherwise gap beside a 0px track leaves a hairline seam.
 */
export function buildStudioGridTemplateColumns(
  leftCollapsed: boolean,
  rightCollapsed: boolean,
  leftWidth: number = DEFAULT_STUDIO_LAYOUT_PREFS.leftWidth,
  rightWidth: number = DEFAULT_STUDIO_LAYOUT_PREFS.rightWidth,
): string {
  const left = leftCollapsed ? '0px' : `${clampStudioLeftWidth(leftWidth)}px`;
  const right = rightCollapsed
    ? '0px'
    : `${clampStudioRightWidth(rightWidth)}px`;
  return `${left} minmax(0,1fr) ${right}`;
}

/**
 * 编辑区与控制台的行高：最大化时控制台占满，分隔条叠在接缝上不占轨道。
 * Editor/console row heights: console fills the grid when maximized; the divider overlays the seam.
 */
export function buildStudioGridTemplateRows(
  consoleMaximized: boolean,
  consoleHeight: number = DEFAULT_STUDIO_LAYOUT_PREFS.consoleHeight,
): string {
  if (consoleMaximized) {
    return '0px minmax(0,1fr)';
  }
  return `minmax(0,1fr) ${clampStudioConsoleHeight(consoleHeight)}px`;
}

// ==========================================
// 响应式布局引擎（纯函数）
// Responsive layout engine (pure functions)
// ==========================================

/** 工作台主区宽度模式：宽屏三栏 / 中屏互斥单栏 / 窄屏浮层抽屉。
 *  Workbench width tier: wide three-column / medium single-docked / compact overlay drawers. */
export type StudioViewportMode = 'wide' | 'medium' | 'compact';

/** 顶栏紧凑档位：完整 / 紧凑图标 / 极窄折叠。
 *  Topbar density tier: full / compact icon actions / narrow folded inspect menu. */
export type StudioTopbarTier = 'wide' | 'medium' | 'compact';

/** 主区三档断点：≥1280 双侧常驻 / 960–1279 单侧停靠 / <960 浮层抽屉。
 *  Main-grid breakpoints: ≥1280 dual docked / 960–1279 single docked / <960 overlay drawers. */
export const STUDIO_WIDE_BREAKPOINT = 1280;
export const STUDIO_MEDIUM_BREAKPOINT = 960;
/** 顶栏三档断点：≥1200 全显 / 900–1199 图标化 / <900 探查动作并入主菜单。
 *  Topbar breakpoints: ≥1200 full / 900–1199 icon-only / <900 inspect actions fold into the menu. */
export const STUDIO_TOPBAR_WIDE_BREAKPOINT = 1200;
export const STUDIO_TOPBAR_MEDIUM_BREAKPOINT = 900;
/** 任何停靠组合下中栏编辑区必须保留的最小宽度（px）。
 *  Minimum center editor width preserved under any docked combination (px). */
export const STUDIO_CENTER_MIN_WIDTH = 420;
/** 控制台动态夹紧时编辑区保留的最小高度（px）。
 *  Minimum editor height preserved while the console height is dynamically clamped (px). */
export const STUDIO_EDITOR_MIN_HEIGHT = 180;

/**
 * 主区宽度模式：未测量首帧（<=0，含 SSR）一律回落 'wide'，与服务端默认布局一致，零水合差异。
 * Width tier: an unmeasured first frame (<=0, incl. SSR) falls back to 'wide', matching the
 * server-rendered default so hydration stays identical.
 */
export function resolveStudioViewportMode(
  containerWidth: number,
): StudioViewportMode {
  if (containerWidth <= 0 || containerWidth >= STUDIO_WIDE_BREAKPOINT) {
    return 'wide';
  }
  return containerWidth >= STUDIO_MEDIUM_BREAKPOINT ? 'medium' : 'compact';
}

/**
 * 顶栏紧凑档位：未测量首帧（<=0）回落 'wide'，与 SSR 输出一致。
 * Topbar tier: an unmeasured first frame (<=0) falls back to 'wide', matching SSR output.
 */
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
  /** 主工作区容器实测宽高；<=0 表示尚未测量（SSR 首帧）。
   *  Measured workspace size; <=0 means not measured yet (SSR first frame). */
  containerWidth: number;
  containerHeight: number;
  /** 用户侧的开合态（渲染态，不区分持久化来源）。
   *  Rendered collapse flags (user-facing state, regardless of persistence). */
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
  /** 是否以浮层抽屉承载左右侧栏。 / Whether sidebars render as overlay drawers. */
  overlaySidebars: boolean;
  /** 实际停靠在网格列中的开合态（窄屏均为收起，中屏双开时右栏暂收）。
   *  Docked-in-grid collapse flags (both collapsed in compact; medium tucks the right
   *  when both are open). */
  dockedLeftCollapsed: boolean;
  dockedRightCollapsed: boolean;
  /** 中栏 ≥420px 保护后的渲染宽度与当前拖拽上限。
   *  Render widths after the ≥420px center guard plus the live drag ceilings. */
  effectiveLeftWidth: number;
  effectiveRightWidth: number;
  maxLeftWidth: number;
  maxRightWidth: number;
  /** 矮容器保护编辑区后的渲染控制台高与拖拽上限。
   *  Render console height after the short-container guard plus its drag ceiling. */
  effectiveConsoleHeight: number;
  maxConsoleHeight: number;
  gridTemplateColumns: string;
  gridTemplateRows: string;
}

/**
 * 计算本次渲染的安全布局值：宽屏保护中栏、中屏单侧停靠、窄屏浮层抽屉、矮容器夹紧控制台。
 * 所有动态夹紧只作用于渲染值，绝不回写用户已保存的 localStorage 偏好。
 * Resolve safe render-time layout values: the wide tier guards the center column, medium
 * docks at most one sidebar, compact switches to overlay drawers, and short containers
 * clamp the console. Dynamic clamps never write back to persisted localStorage prefs.
 */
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
  // 中屏只允许单侧停靠：左栏开着时右栏一律按停靠收起（瞬态兜底，不碰存储值）。
  // Medium docks one side at most: while the left is open the right is treated as
  // docked-collapsed (a render-time fallback, persisted prefs untouched).
  const dockedRightCollapsed =
    overlaySidebars ||
    rightCollapsed ||
    (viewportMode === 'medium' && !leftCollapsed);

  let effectiveLeftWidth = clampStudioLeftWidth(leftWidth);
  let effectiveRightWidth = clampStudioRightWidth(rightWidth);
  let maxLeftWidth = STUDIO_LEFT_WIDTH_MAX;
  let maxRightWidth = STUDIO_RIGHT_WIDTH_MAX;

  if (containerWidth > 0 && (!dockedLeftCollapsed || !dockedRightCollapsed)) {
    // 侧栏预算 = 容器宽 - 中栏下限；停靠侧栏合计不得挤破中栏 420px。
    // Sidebar budget = container width minus the center floor; docked sidebars may not
    // squeeze the center under 420px.
    const budget = Math.max(0, containerWidth - STUDIO_CENTER_MIN_WIDTH);
    if (!dockedLeftCollapsed && !dockedRightCollapsed) {
      // 双侧停靠（仅宽屏可达）：总和超预算时先退到各自下限，剩余空间按超出占比分配。
      // Dual dock (only reachable in wide): shrink each toward its floor, then split the
      // leftover budget by overshoot share.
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
      // 拖拽上限联动：一侧越宽，另一侧能拖到的上限越小。
      // Drag ceilings interlock: the wider one side already is, the less the other may take.
      maxLeftWidth = Math.min(
        STUDIO_LEFT_WIDTH_MAX,
        Math.max(STUDIO_LEFT_WIDTH_MIN, budget - effectiveRightWidth),
      );
      maxRightWidth = Math.min(
        STUDIO_RIGHT_WIDTH_MAX,
        Math.max(STUDIO_RIGHT_WIDTH_MIN, budget - effectiveLeftWidth),
      );
    } else if (!dockedLeftCollapsed) {
      // 单侧停靠：预算不足下限时退到 160px 兜底，优先保住中栏而不是侧栏下限。
      // Single dock: below the floor budget it settles at a 160px fallback — the center
      // wins over the sidebar's own minimum.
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
    if (containerHeight - STUDIO_EDITOR_MIN_HEIGHT >= STUDIO_CONSOLE_HEIGHT_MIN) {
      // 常规高度：控制台高不超过「容器高 - 编辑区下限 180px」，但用户偏好本身不改。
      // Normal heights: console tops out at container minus the 180px editor floor,
      // while the stored preference itself stays untouched.
      maxConsoleHeight = Math.min(
        STUDIO_CONSOLE_HEIGHT_MAX,
        containerHeight - STUDIO_EDITOR_MIN_HEIGHT,
      );
    } else {
      // 极矮容器：编辑区与控制台都保不住下限，控制台按比例 45% 分配，编辑区吃剩余空间。
      // Extremely short container: neither floor holds, so the console takes ~45%
      // and the editor keeps the remainder.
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
    // 直接拼接动态夹紧后的列宽，不再经过 buildStudioGridTemplateColumns 二次夹回下限，
    // 确保网格轨道与有效宽及分隔条坐标严格一致。
    // Format columns directly from the dynamically clamped widths without re-clamping via
    // buildStudioGridTemplateColumns, keeping grid tracks and split handle positions aligned.
    gridTemplateColumns: `${dockedLeftCollapsed ? '0px' : `${effectiveLeftWidth}px`} minmax(0,1fr) ${dockedRightCollapsed ? '0px' : `${effectiveRightWidth}px`}`,
    // 动态夹紧值可能低于 STUDIO_CONSOLE_HEIGHT_MIN，不能再过 clampStudioConsoleHeight。
    // The dynamic clamp may dip below STUDIO_CONSOLE_HEIGHT_MIN, so it must not be
    // re-clamped by clampStudioConsoleHeight.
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

export const ENV_OPTION_METADATA: Record<
  string,
  {
    description: string;
    enumValues?: string[];
    defaultValue?: string | number;
    requiredMode?: string;
  }
> = {
  'job.mode': {
    description: 'SeaTunnel 作业模式',
    enumValues: ['BATCH', 'STREAMING'],
    defaultValue: 'BATCH',
    requiredMode: 'OPTIONAL',
  },
  'savemode.execute.location': {
    description: 'SaveMode 执行位置',
    enumValues: ['CLUSTER', 'ENGINE'],
    defaultValue: 'CLUSTER',
    requiredMode: 'OPTIONAL',
  },
  parallelism: {
    description: '作业并行度',
    defaultValue: 1,
    requiredMode: 'OPTIONAL',
  },
  'job.retry.times': {
    description: '失败重试次数',
    defaultValue: 0,
    requiredMode: 'OPTIONAL',
  },
  'job.retry.interval.seconds': {
    description: '重试间隔秒数',
    defaultValue: 3,
    requiredMode: 'OPTIONAL',
  },
  'min-pause': {
    description: 'Checkpoint 最小间隔',
    defaultValue: -1,
    requiredMode: 'OPTIONAL',
  },
  'checkpoint.interval': {
    description: 'Checkpoint 间隔毫秒',
    defaultValue: 10000,
    requiredMode: 'OPTIONAL',
  },
  'checkpoint.timeout': {
    description: 'Checkpoint 超时毫秒',
    defaultValue: 30000,
    requiredMode: 'OPTIONAL',
  },
};

// ==========================================
// Monaco / HOCON 语言辅助函数与变量智能补全
// Monaco / HOCON Language Helpers & Variable Autocompletion
// ==========================================

export interface BuiltinVariableSuggestion {
  key: string;
  name: string;
  description: string;
  category: 'system' | 'business' | 'datetime' | 'format' | 'offset' | 'calendar';
}

export const BUILTIN_VARIABLE_SUGGESTIONS: readonly BuiltinVariableSuggestion[] = [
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

  // 若在光标前已存在闭合的 '}}'，说明当前不在变量占位符内部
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
  const startColumn = lastOpenIndex + 2 + leadingSpaces.length + 1; // 1-based index

  // 检查光标后是否有闭合的 '}}' 或未完成的变量标识符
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

export function resolveVariableSuggestions(
  monaco: typeof Monaco,
  context: VariableCompletionContext,
  customVariables: VariableRow[],
  globalVariables: SyncGlobalVariable[],
  position: {lineNumber: number; column: number},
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

  // 1. 任务自定义变量（最高优先级：前缀 0_，确保模糊搜索与一键回显首选）
  for (const row of customVariables || []) {
    const key = row.key?.trim();
    if (!key || seenKeys.has(key)) {continue;}
    seenKeys.add(key);

    const valType = row.type || 'string';
    const isSecret = valType === 'secret';
    const displayVal = isSecret ? '******' : row.value || '(空)';
    suggestions.push({
      label: key,
      kind: monaco?.languages?.CompletionItemKind?.Variable ?? 4,
      detail: `[自定义变量] ${valType} = ${displayVal}`,
      documentation: {
        value: `**自定义变量**: \`${key}\`\n\n- **类型**: \`${valType}\`\n- **当前值**: \`${displayVal}\``,
      },
      insertText: `${key}${insertSuffix}`,
      range,
      sortText: `0_${key}`,
      filterText: key,
    });
  }

  // 2. 全局变量（次高优先级：前缀 1_）
  for (const gv of globalVariables || []) {
    const key = gv.key?.trim();
    if (!key || seenKeys.has(key)) {continue;}
    seenKeys.add(key);

    const isSecret = gv.value_type === 'secret' || gv.value === '******';
    const displayVal = isSecret ? '******' : gv.value || '(空)';
    suggestions.push({
      label: key,
      kind: monaco?.languages?.CompletionItemKind?.Constant ?? 14,
      detail: `[全局变量] ${gv.value_type || 'string'} = ${displayVal}`,
      documentation: {
        value: `**全局变量**: \`${key}\`\n\n- **类型**: \`${gv.value_type || 'string'}\`\n- **当前值**: \`${displayVal}\`${gv.description ? `\n- **说明**: ${gv.description}` : ''}`,
      },
      insertText: `${key}${insertSuffix}`,
      range,
      sortText: `1_${key}`,
      filterText: key,
    });
  }

  // 3. 平台内置系统变量（优先级：前缀 2_）
  for (const sys of BUILTIN_VARIABLE_SUGGESTIONS) {
    const key = sys.key;
    if (seenKeys.has(key)) {continue;}
    seenKeys.add(key);

    suggestions.push({
      label: key,
      kind: monaco?.languages?.CompletionItemKind?.Keyword ?? 17,
      detail: `[系统内置] ${sys.name}`,
      documentation: {
        value: `**系统内置变量**: \`${key}\` (${sys.name})\n\n${sys.description}`,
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
    if (!key || seenKeys.has(key)) {continue;}
    seenKeys.add(key);

    const valType = row.type || 'string';
    const isSecret = valType === 'secret';
    const displayVal = isSecret ? '******' : row.value || '(空)';
    suggestions.push({
      label: `{{${key}}}`,
      kind: monaco?.languages?.CompletionItemKind?.Variable ?? 4,
      detail: `[自定义变量] ${valType} = ${displayVal}`,
      documentation: {
        value: `**自定义变量**: \`${key}\`\n\n- **类型**: \`${valType}\`\n- **当前值**: \`${displayVal}\``,
      },
      insertText: `{{${key}}}`,
      range,
      sortText: `0_${key}`,
      filterText: key,
    });
  }

  for (const gv of globalVariables || []) {
    const key = gv.key?.trim();
    if (!key || seenKeys.has(key)) {continue;}
    seenKeys.add(key);

    const isSecret = gv.value_type === 'secret' || gv.value === '******';
    const displayVal = isSecret ? '******' : gv.value || '(空)';
    suggestions.push({
      label: `{{${key}}}`,
      kind: monaco?.languages?.CompletionItemKind?.Constant ?? 14,
      detail: `[全局变量] ${gv.value_type || 'string'} = ${displayVal}`,
      documentation: {
        value: `**全局变量**: \`${key}\`\n\n- **类型**: \`${gv.value_type || 'string'}\`\n- **当前值**: \`${displayVal}\`${gv.description ? `\n- **说明**: ${gv.description}` : ''}`,
      },
      insertText: `{{${key}}}`,
      range,
      sortText: `1_${key}`,
      filterText: key,
    });
  }

  for (const sys of BUILTIN_VARIABLE_SUGGESTIONS) {
    const key = sys.key;
    if (seenKeys.has(key)) {continue;}
    seenKeys.add(key);

    suggestions.push({
      label: `{{${key}}}`,
      kind: monaco?.languages?.CompletionItemKind?.Keyword ?? 17,
      detail: `[系统内置] ${sys.name}`,
      documentation: {
        value: `**系统内置变量**: \`${key}\` (${sys.name})\n\n${sys.description}`,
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

/**
 * 将 3.0 valueConstraints 链压成可读摘要（hover 用）。
 * Flatten 3.0 valueConstraints chains into short hover hints.
 */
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
  let values = Array.isArray(metadata?.enum_values)
    ? metadata.enum_values
    : [];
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

export function resolveEnumValueBounds(lineContent: string, _lineNumber: number) {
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

/**
 * 光标是否落在已写完的枚举值末尾（含引号外），此时 Enter 应换行而非再次采纳补全。
 * Whether the cursor sits at/after a finished enum value so Enter should insert a newline.
 */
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
  // 带引号：落在闭合引号上或之后视为写完。
  // Quoted: finished when cursor is on/after the closing quote.
  if (bounds.quoted) {
    return column >= bounds.endColumn;
  }
  // 无引号：光标在值末尾或之后视为写完（行尾按 Enter 换行）。
  // Unquoted: finished when cursor is at/after the value token end.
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

  // 注册高对比度暗色与亮色差异对比主题，彻底解决暗黑模式下差异行对比度过低、看不清的问题
  // Register high-contrast dark and light diff themes to resolve dim diff lines in dark mode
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

// ==========================================
// 通用与对比工具函数
// General and Comparison Utilities
// ==========================================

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

export function normalizeVariableRowsForCompare(rows: VariableRow[]): Record<string, unknown>[] {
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

// 顶栏保存段跟随草稿，而不是保存成功后的短暂确认。
// The toolbar save segment follows the draft instead of a short post-save confirmation.
export type StudioSaveSegment = 'pending' | 'save' | 'saved';

export function studioSaveSegment(input: {
  pending: boolean;
  hasFile: boolean;
  dirty: boolean;
}): StudioSaveSegment {
  if (input.pending) {
    return 'pending';
  }
  // 没有文件，或正文 / 右侧栏把草稿弄脏，都回到「保存」。
  // No file, or a dirty draft from the body or the right sidebar, returns to Save.
  if (!input.hasFile || input.dirty) {
    return 'save';
  }
  return 'saved';
}

/**
 * 从编辑器状态构建保存草稿 / 更新任务的请求体（纯函数，供手动保存与离开前批量落盘复用）。
 * Build create/update task payload from editor state (pure; reused by manual save and leave flush).
 */
export function buildTaskPayloadFromEditor(
  editor: EditorState,
  customVariableRows: VariableRow[],
): CreateSyncTaskRequest {
  const accessLevel = resolveTaskAccessLevel({
    access_level: editor.accessLevel,
    is_public: editor.isPublic,
    definition: editor.definition,
  });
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
      ...editor.definition,
      // 共享字段与后端双写约定保持一致：access_level 为准，is_public 由它推导。
      // Keep the backend dual-write contract: access_level is canonical and is_public is derived from it.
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
      preview_mode: 'source',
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
      preview_http_sink: {
        url:
          typeof toObject(toObject(editor.definition).preview_http_sink).url ===
          'string'
            ? String(
                toObject(toObject(editor.definition).preview_http_sink).url,
              )
            : resolveDefaultPreviewHTTPSinkURL(),
        array_mode: false,
      },
    },
  };
}

/**
 * 是否存在未落盘草稿风险（用于离开拦截 / beforeunload）。
 * Whether unsaved draft risk exists (for leave intercept / beforeunload).
 * 只读任务不计入；保存中或失败未恢复也算风险。
 * Read-only tasks are excluded; in-flight or unrecovered failed saves also count.
 */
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

/**
 * 判断站内导航目标是否会离开工作台路由。
 * Whether an in-app navigation target leaves the workbench route.
 */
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

// ==========================================
// Checkpoint 徽章与字段格式化
// Checkpoint Badges and Field Formatters
// ==========================================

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
    case 'test_connections':
      return t('testingConnections');
    default:
      return '';
  }
}

// ==========================================
// 树操作与过滤工具函数
// Tree Manipulation and Filtering Utilities
// ==========================================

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

/**
 * 获取树节点的面包屑路径分段列表
 * Retrieve breadcrumb path segments for a tree node
 */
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
        // 权限装饰字段也要同步：共享弹窗保存后树节点的只读/协作标记必须跟随最新权限。
        // Permission decoration must sync too: after saving the share popover the tree node's
        // read-only / collaboration markers have to track the latest permissions.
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

  // 「我的」按真实创建人判定：后端 is_owner 对管理员恒为 true（可管理语义），不能用作"我创建的"依据。
  // "Mine" keys off the real creator: backend is_owner is always true for admins (manage semantics), so it can't mean "created by me".
  const isMine =
    Boolean(currentUserId) && node.created_by === currentUserId;
  const isCollaborator = Boolean(node.is_collaborator);

  if (scope === 'only_mine') {
    return isMine;
  }

  if (scope === 'mine_and_public') {
    // 「我的」= 我创建 + 我协作；他人公开任务不归我，留在「全部」看（保留 scope 值兼容 localStorage 存档）。
    // "Mine" = created-by-me + collaborated; others' public tasks stay under "All" (scope key kept for localStorage compat).
    return isMine || isCollaborator;
  }

  return true;
}

export function filterTree(
  nodes: SyncTaskTreeNode[],
  keyword: string,
  filterScope: TreeFilterScope = 'all',
  currentUserId?: number,
): SyncTaskTreeNode[] {
  const trimmed = keyword.trim().toLowerCase();

  return nodes
    .map((node) => {
      const children = filterTree(
        node.children || [],
        keyword,
        filterScope,
        currentUserId,
      );

      if (node.node_type === 'folder') {
        const matchesKeyword = !trimmed || node.name.toLowerCase().includes(trimmed);
        // 有可见子节点时保留路径外壳；空目录按关键字与作用域判定，避免「我的/我的与公开」误藏自己的空文件夹。
        // Keep path shells when children remain visible; empty folders must still pass keyword + scope so owned empties stay in mine views.
        if (children.length > 0) {
          return {...node, children};
        }
        const matchesScope = isNodeMatchingScope(node, filterScope, currentUserId);
        if (matchesKeyword && matchesScope) {
          return {...node, children};
        }
        return null;
      }

      const matchesKeyword = !trimmed || node.name.toLowerCase().includes(trimmed);
      const matchesScope = isNodeMatchingScope(node, filterScope, currentUserId);

      if (matchesKeyword && matchesScope) {
        return {...node, children};
      }
      return null;
    })
    .filter(Boolean) as SyncTaskTreeNode[];
}

// ==========================================
// 变量与调度校验工具函数
// Variable and Schedule Validation Utilities
// ==========================================

export function detectVariables(content: string): string[] {
  const matches = [...content.matchAll(/\{\{\s*([^{}]+?)\s*\}\}/g)];
  return Array.from(
    new Set(
      matches.map((match) => match[1]?.trim()).filter(Boolean) as string[],
    ),
  ).sort();
}

// 单一实现移至 builtin-time-variables.ts（叶子模块，避免与 CustomVariableDialog 形成环）
// Canonical implementation moved to builtin-time-variables.ts (leaf module, avoids a cycle with CustomVariableDialog)
export {isReservedBuiltinVariableKey};

// 校验自定义变量列表的合法性（保留字与重名检查）
// Validate custom variable rows (check reserved keywords and duplicates)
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

export function extractTaskScheduleValue(definition: SyncJSON): TaskScheduleValue {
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

// 从 "submit job failed: status=NNN body={...}" 的 body JSON 中取出引擎返回的 message 字段
// Pull the engine-returned "message" field out of a "submit job failed ... body={...}" envelope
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
  } catch {
    // 非 JSON body（如纯文本错误）直接返回 null
    // Non-JSON body (plain-text errors) just returns null
  }
  return null;
}

// FQCN 类名缩写为简单名，提升错误可读性
// Shorten fully-qualified class names to simple names for readability
function shortenExceptionNames(text: string): string {
  return text.replace(/\b(?:[a-zA-Z_$][\w$]*\.){2,}([A-Z][\w$]*)/g, '$1');
}

// 堆栈区展示解码后的引擎堆栈（真实换行），信封行保留作上下文
// Stacktrace view shows the decoded engine stack (real newlines); the envelope line stays as context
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

// 提取堆栈中最深一层的 Caused by 内容；没有 caused-by 层时返回 null
// Extract the deepest "Caused by" payload from a stacktrace; null when absent
function extractDeepestCause(text: string): string | null {
  // 最后一次 "caused by" 才是最深层；单行 "a | caused by: A | caused by: B" 与 Java 多行堆栈同适用
  // The last "caused by" is the deepest; covers both single-line pipe form and multi-line Java stacks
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

// 把引擎堆栈压缩成 "外层错误描述 — 最深层原因" 的一句话摘要
// Condense an engine stacktrace into an "outer error — deepest cause" one-liner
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
  const rawMessage = error instanceof Error ? error.message : String(error || t('unknownError'));
  const errorCode =
    error && typeof error === 'object' && 'errorCode' in error
      ? String((error as {errorCode?: unknown}).errorCode ?? '')
      : '';

  // 清洗引擎或包装层的套娃前缀
  // Clean nested wrapper prefixes from engine or RPC layers
  const cleanMessage = rawMessage
    .replace(/^sync:\s*/, '')
    .replace(/^java\.lang\.RuntimeException:\s*/, '')
    .replace(/^org\.apache\.seatunnel\.common\.exception\.\w+:\s*/, '')
    .trim();

  // 0. 连接器已安装但引擎初始化失败：必须先于缺连接器判定——消息尾部仍带 "Unable to create"
  // 措辞，不挡掉会被当成缺插件误报；真实 cause 只在引擎 master 日志里。
  // 0. Installed-but-init-failed must precede the missing-connector check — the message tail
  // still carries "Unable to create" wording and would otherwise misread as a missing plugin;
  // the real cause only exists in the engine master log.
  if (
    errorCode === 'connector_init_failed' ||
    /is installed on the cluster but the engine failed to initialize/i.test(rawMessage)
  ) {
    return {
      title: t('connectorInitFailedTitle'),
      description: cleanMessage || rawMessage,
      category: 'runtime',
      suggestion: t('connectorInitFailedSuggestion'),
      raw: rawMessage,
    };
  }

  // 0.1 集群缺连接器：预览会注入 Http sink，用户没写过它，需要单独说明是预览本身依赖 HTTP 连接器。
  // 0.1 Cluster lacks a connector: preview injects an Http sink the user never wrote, so say preview itself needs it.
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
  // 1. 未发布版本检查（运行 / 恢复 / 定时等正式入口要求至少发布一次）
  // Unpublished gate: run / recover / schedule require at least one published version.
  if (rawMessage.includes('sync: task has not been published')) {
    return {
      title: t('saveRequiredTitle'),
      description: t('saveRequiredDescription'),
      category: 'general',
      suggestion: t('saveRequiredSuggestion'),
    };
  }

  // 1.1 上一次提交结果还在确认中（409）：提示作业和截止时间，避免用户反复点运行
  // 1.1 Previous submit still being confirmed (409): name the job and deadline so users stop clicking run again
  const pendingSubmit = parseSubmitOutcomePendingError(rawMessage);
  if (pendingSubmit) {
    return {
      title: t('submitOutcomePendingTitle'),
      description: t('submitOutcomePendingDescription', {
        jobId: pendingSubmit.jobId || '-',
        deadline: pendingSubmit.deadline ? formatDateTimeTz(pendingSubmit.deadline) : '-',
      }),
      category: 'general',
    };
  }

  // 1.2 未定义模板变量检查（仅匹配明确未定义信号，避免把含「{{变量}}」提示的普通 HOCON 语法错误误报为未定义变量）
  // Undefined template variable check — only match explicit undefined signals; do not treat ordinary HOCON
  // syntax errors whose humanized hint merely mentions "{{变量}}" as undefined-variable failures.
  if (
    /undefined template variable/i.test(cleanMessage) ||
    /未在任务自定义变量或全局变量中配置/i.test(cleanMessage)
  ) {
    return {
      title: t('undefinedVariableTitle') || '未定义的模板变量',
      description: cleanMessage,
      category: 'syntax',
      suggestion: '检测到任务配置中引用了未定义的 {{变量}}。请在右侧栏“自定义变量”或“全局变量”中配置该变量，或者在配置中为占位符加上双引号包裹。',
      raw: rawMessage.length > cleanMessage.length + 30 ? rawMessage : undefined,
    };
  }

  // 引擎返回的堆栈解包为 "外层简述 — 最深层 Caused by" 摘要；分类探测先走最深原因，
  // 中间层包装措辞（如 Failed connecting）不得盖过真实根因，没命中再退回整条消息保持原有匹配宽度。
  // Engine stacktraces unwrap to an "outer — deepest Caused-by" summary; classification probes
  // the deepest cause first so intermediate wrappers can't mask the real root cause, then falls
  // back to the whole message to preserve the original match breadth.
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
    // 2. 库表未找到或 Schema 映射失败（只认明确的表缺失措辞："resolution failed" 会误吞
    // tablePath 解析里的连接/驱动等深层失败，不再归为库表问题）
    // Table/schema mismatch — only explicit table-missing wording counts; "resolution failed"
    // would mislabel deeper tablePath failures (connect/driver) as schema problems.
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
        suggestion: '请核对任务配置中的 Source/Sink 库表名（database-names / table-names）是否拼写正确，并确认目标库中该表确实已创建。',
        raw,
      };
    }

    // 3. 网络连通性或超时
    if (
      /connection.*(?:refused|timed out|reset)/i.test(probe) ||
      /Communications link failure/i.test(probe) ||
      /failed connect/i.test(probe)
    ) {
      return {
        title: fallbackTitle,
        description,
        category: 'network',
        suggestion: '请检查目标数据源的主机地址（Host）和端口（Port）是否可正常连接，确认 SeaTunnel 节点与数据源之间未被安全组或防火墙拦截。',
        raw,
      };
    }

    // 4. 账号认证或权限（只认明确的认证失败信号；裸 "password" 会误吞配置/字段类报错）
    // Auth — only explicit auth-failure signals; a bare "password" would mislabel
    // config/field errors that merely mention the word.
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
        suggestion: '请检查数据源连接配置中的用户名与密码，确认该账号已被授予目标数据库的访问及数据读写权限。',
        raw,
      };
    }

    // 5. HOCON 语法结构错误（含后端 humanize 的「未加双引号的 {{变量}} 或未闭合括号」歧义提示，按语法错误展示）
    // HOCON syntax/structure errors — including the backend humanized ambiguous hint that mentions
    // unquoted "{{变量}}" OR unmatched braces; keep those as syntax errors, not undefined variables.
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
        suggestion: '请检查任务配置的语法结构，特别注意大括号、中括号成对匹配以及字符串引号闭合情况。',
        raw,
      };
    }
  }

  // 6. 默认通用/运行时错误
  return {
    title: fallbackTitle,
    description: description || t('unknownError'),
    category: 'runtime',
    raw,
  };
}

// 将 definition 中的 custom_variables 与 custom_variable_types 转换为表格行列表
// Convert custom_variables and custom_variable_types from task definition into variable rows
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

// 将自定义变量列表转换为任务定义中的键值映射
// Convert custom variable rows to key-value record for task definition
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

// 将自定义变量列表转换为任务定义中的类型映射
// Convert custom variable rows to type mapping record for task definition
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

export function getExecutionMode(definition: SyncJSON | undefined): ExecutionMode {
  const value = definition?.execution_mode;
  if (value === 'local') {
    return 'local';
  }
  return 'cluster';
}

/** 任务的实时可观测性设置 / Task realtime observability setting. */
export type ObservabilityMode = 'auto' | 'on' | 'off';

/**
 * 读取任务定义里的实时可观测性设置，缺省或非法值按 auto。
 * Read the realtime observability setting from the task definition; missing or invalid values mean auto.
 */
export function getObservabilityMode(definition: SyncJSON | undefined): ObservabilityMode {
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

/**
 * 作业的实时诊断入口信息。supported 由后端按集群版本判定后写入 submit_spec.observability，前端不比较版本。
 * Realtime insight entry info for a job. `supported` is decided by the backend from the cluster version and stored
 * in submit_spec.observability; the frontend never compares versions itself.
 */
export function getRealtimeEntry(job?: SyncJobSummary | null): {
  supported: boolean;
  injected: boolean;
  running: boolean;
  webuiPath: string;
} {
  const spec = (job?.submit_spec ?? {}) as Record<string, unknown>;
  const record = (spec.observability ?? {}) as Record<string, unknown>;
  const clusterId = Number(spec.cluster_id ?? 0);
  const engineJobId = String(job?.engine_job_id ?? '').trim();
  return {
    supported: record.supported === true,
    injected: record.injected === true,
    running: REALTIME_ENGINE_RUNNING_STATUSES.has(String(job?.status ?? '')),
    webuiPath:
      clusterId > 0 && engineJobId
        ? `/api/v1/clusters/${clusterId}/webui/#/jobs/${encodeURIComponent(engineJobId)}`
        : '',
  };
}

// ==========================================
// 预览与作业状态工具函数
// Preview and Job State Utilities
// ==========================================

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

export function getEngineAPIMode(job: SyncJobSummary | null): string {
  const mode = job?.submit_spec?.engine_api_mode;
  if (typeof mode === 'string' && mode.trim()) {
    return mode.trim().toLowerCase();
  }
  return 'v2';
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

/** 任务级超时覆盖的取值范围（分钟），与后端一致 / Task timeout override range in minutes, matching the backend. */
export const TASK_TIMEOUT_MIN_MINUTES = 1;
export const TASK_TIMEOUT_MAX_MINUTES = 120;

/** 任务定义里的超时覆盖键 / Timeout override keys in the task definition. */
export type TaskTimeoutKey = 'submit_timeout_minutes' | 'stop_timeout_minutes';

export const DEFAULT_TASK_JOB_CLEANUP: Required<SyncTaskJobCleanup> = {
  mode: 'custom',
  success_retention_days: 7,
  canceled_retention_days: 7,
  failed_retention_days: 30,
  max_instances_per_task: 200,
};

export function getTaskJobCleanup(definition: SyncJSON | undefined): SyncTaskJobCleanup {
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
    typeof value[key] === 'number' ? (value[key] as number) : 0;
  return {
    mode: 'custom',
    success_retention_days: num('success_retention_days'),
    canceled_retention_days: num('canceled_retention_days'),
    failed_retention_days: num('failed_retention_days'),
    max_instances_per_task: num('max_instances_per_task'),
  };
}

/**
 * 读取任务定义里的超时覆盖值（分钟），未设置返回空串，供输入框回显。
 * Read a timeout override (minutes) from the task definition; unset returns '' for the input.
 */
export function getTaskTimeoutMinutes(definition: SyncJSON | undefined, key: TaskTimeoutKey): string {
  const value = definition?.[key];
  if (value === undefined || value === null || String(value).trim() === '') {
    return '';
  }
  return String(value).trim();
}

/**
 * 解析超时输入：空串表示用全局默认（返回 null），合法整数返回分钟数，非法返回 undefined。
 * Parse a timeout input: '' means the global default (null), a valid whole number returns minutes, otherwise undefined.
 */
export function parseTaskTimeoutInput(raw: string): number | null | undefined {
  const trimmed = raw.trim();
  if (trimmed === '') {
    return null;
  }
  if (!/^\d+$/.test(trimmed)) {
    return undefined;
  }
  const minutes = Number(trimmed);
  if (minutes < TASK_TIMEOUT_MIN_MINUTES || minutes > TASK_TIMEOUT_MAX_MINUTES) {
    return undefined;
  }
  return minutes;
}

/**
 * 提交请求没拿到回复、仍在等引擎确认的作业。
 * A job whose submit got no reply and is still waiting for the engine to confirm it.
 */
export function isSubmitOutcomeUnknown(job?: SyncJobSummary | null): boolean {
  return (
    String(job?.status || '').toLowerCase() === 'pending' &&
    String(job?.submit_spec?.submit_outcome || '') === 'unknown'
  );
}

/**
 * 提交确认超时、已被判为失败的作业。
 * A job whose submit confirmation expired and was marked failed.
 */
export function isSubmitOutcomeExpired(job?: SyncJobSummary | null): boolean {
  return String(job?.submit_spec?.submit_outcome || '') === 'expired';
}

/** 提交确认截止时间（RFC3339）/ The submit confirmation deadline (RFC3339). */
export function getSubmitOutcomeDeadline(job?: SyncJobSummary | null): string | undefined {
  const value = String(job?.submit_spec?.submit_deadline || '').trim();
  return value || undefined;
}

/** 提交超时时长（分钟），用于提示文案 / The submit timeout in minutes, for hint text. */
export function getSubmitTimeoutMinutes(job?: SyncJobSummary | null): number {
  const seconds = Number(job?.submit_spec?.submit_timeout_seconds || 0);
  return seconds > 0 ? Math.max(1, Math.round(seconds / 60)) : 5;
}

/**
 * 停止请求没拿到回复、仍在等引擎确认的作业。
 * A job whose stop request got no reply and is still waiting for the engine to confirm it.
 */
export function isCancelOutcomeUnknown(job?: SyncJobSummary | null): boolean {
  return String(job?.result_preview?.cancel_outcome || '') === 'unknown';
}

/** 停止已超时仍未停下（后端派生）/ The stop is overdue and the job has not stopped (derived by the backend). */
export function isCancelOverdue(job?: SyncJobSummary | null): boolean {
  return job?.cancel_overdue === true;
}

/**
 * 停止请求越过截止时间后引擎仍报运行：对账已把作业回退为运行中并标记 reverted，提示可重新停止。
 * 仅在作业仍活跃时展示；作业终态或重新发起停止（后端会清掉 cancel_outcome）后不再提示。
 * The stop passed its deadline while the engine still reported the job live: reconciliation reverted
 * the job to running with cancel_outcome=reverted, meaning the stop can be issued again. Only shown
 * while the job is active — a terminal job or a fresh stop (which clears cancel_outcome) ends the hint.
 */
export function isCancelReverted(job?: SyncJobSummary | null): boolean {
  return (
    String(job?.result_preview?.cancel_outcome || '') === 'reverted' &&
    isJobLifecycleActive(getDisplayJobLifecycleStatus(job ?? null))
  );
}

/** 停止超时时长（分钟），用于提示文案 / The stop timeout in minutes, for hint text. */
export function getCancelTimeoutMinutes(job?: SyncJobSummary | null): number {
  const seconds = Number(job?.result_preview?.cancel_timeout_seconds || 0);
  return seconds > 0 ? Math.max(1, Math.round(seconds / 60)) : 5;
}

/**
 * 解析"上一次提交还在确认中"的 409 文案，取出作业 ID 和截止时间。
 * Parse the 409 "previous submit is still being confirmed" message for the job id and deadline.
 */
export function parseSubmitOutcomePendingError(message: string): { jobId: string; deadline: string } | null {
  if (!message.includes('previous submit outcome is still being confirmed')) {
    return null;
  }
  const matched = message.match(/job #(\d+) is still being confirmed until (\S+?);/);
  return { jobId: matched?.[1] || '', deadline: matched?.[2] || '' };
}

export function formatJobSyncLagHint(job: {
  sync_lag_ms?: number;
  sync_state?: string;
} | null): string | null {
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

export function getDisplayJobLifecycleStatus(job: SyncJobSummary | null): string {
  if (!job) {
    return '-';
  }
  const rawJobStatus = String(toObject(job.result_preview).job_status || '')
    .trim()
    .toUpperCase();
  if (rawJobStatus) {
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
  // Dolphin 触发必须排在内置 schedule 之前，因为外部调度同样把 run_type 写成 schedule。
  // Dolphin triggers must win over built-in schedule because both persist run_type=schedule.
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

// dolphinPushBlockedReason 未发布或没有新版本时禁止更新推送，与后端闸门一致。
// dolphinPushBlockedReason blocks push when unpublished or when no newer version exists, matching the server gate.
export function dolphinPushBlockedReason(
  status?: {
    published_version?: number;
    pushed_version?: number;
    binding?: unknown;
  } | null,
): 'unpublished' | 'no_new_version' | null {
  const published = Number(status?.published_version || 0);
  if (published <= 0) {
    return 'unpublished';
  }
  const pushed = Number(status?.pushed_version || 0);
  if (status?.binding && pushed > 0 && published <= pushed) {
    return 'no_new_version';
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

export function isJobLifecycleActive(status: string | null | undefined): boolean {
  switch (normalizeJobLifecycleStatus(status)) {
    case 'PENDING':
    case 'CREATED':
    case 'SCHEDULED':
    case 'STARTING':
    case 'SUBMITTED':
    case 'RECONCILING':
    case 'RUNNING':
    case 'DOING_SAVEPOINT':
    case 'CANCELING':
      return true;
    default:
      return false;
  }
}

export function isJobLifecycleTerminal(status: string | null | undefined): boolean {
  switch (normalizeJobLifecycleStatus(status)) {
    case 'SUCCESS':
    case 'FINISHED':
    case 'SAVEPOINT_DONE':
    case 'FAILED':
    case 'FAILING':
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

/**
 * 作业行与作业详情共用的操作可用性：恢复（非预览作业显示，终态且有权限时可用）、停止 / 保存点停止（活跃作业显示，
 * 管理员、任务所有者或发起人可用）。两处必须一致，所以只在这里判断。
 * Action availability shared by the job row and the job detail: recover (shown for non-preview jobs, enabled when
 * terminal and permitted) and stop / savepoint stop (shown for active jobs, enabled for admins, task owners or the
 * initiator). Both places must agree, so the rules live only here.
 */
const DELETABLE_JOB_STATUSES: SyncJobStatus[] = ['success', 'savepoint_done', 'failed', 'canceled'];

export function isJobDeletable(job: SyncJobSummary): boolean {
  return DELETABLE_JOB_STATUSES.includes(job.status);
}

export function getJobActionState(
  job: SyncJobSummary,
  ctx: {isAdmin: boolean; isOwner: boolean; canRun: boolean; currentUserId?: number; disableRecover: boolean},
): {
  showRecover: boolean;
  canRecover: boolean;
  showStop: boolean;
  canStop: boolean;
  showDelete: boolean;
  canDelete: boolean;
} {
  const showStop = isJobLifecycleActive(getDisplayJobLifecycleStatus(job));
  const external = job.source === 'external';
  // 后端返回的 can_stop / can_recover 是权威权限；旧接口未返回时退回本地推断。
  // can_stop / can_recover from the backend are authoritative; fall back to local inference for older responses.
  const permittedRecover = job.can_recover ?? ctx.canRun;
  const permittedStop =
    job.can_stop ??
    (ctx.isAdmin || ctx.isOwner || (ctx.currentUserId !== undefined && job.created_by === ctx.currentUserId));
  const permittedDelete =
    job.can_delete ??
    (ctx.isAdmin ||
      (!external &&
        (ctx.isOwner ||
          ctx.canRun ||
          (ctx.currentUserId !== undefined && job.created_by === ctx.currentUserId))));
  return {
    showRecover: job.run_type !== 'preview' && !external,
    canRecover: !external && !ctx.disableRecover && canRecoverFromJob(job) && permittedRecover,
    showStop,
    canStop: permittedStop,
    showDelete: isJobDeletable(job),
    canDelete: permittedDelete,
  };
}

// /sync/jobs 摘要行 result_preview 保留的白名单键（与后端 slimJobListRow 一致）。
// The allow-listed result_preview keys a /sync/jobs summary row keeps (mirrors the backend slimJobListRow).
const JOB_RESULT_PREVIEW_LIST_KEYS = new Set([
  'job_status',
  'cancel_outcome',
  'cancel_timeout_seconds',
]);

/**
 * 该行是否带完整记录的重字段：摘要行 result_preview 只留白名单键、submit_spec 无 submitted_content；
 * 任一重字段出现就说明来源是 getJob 全量（或等效记录），可直接采纳，不必再请求。
 * Whether the row carries full-record heavy fields: a summary row keeps only allow-listed result_preview
 * keys and no submit_spec.submitted_content; any heavy key present means the source is a getJob full
 * record (or equivalent) that can be adopted as-is without refetching.
 */
export function isFullJobRecord(job: SyncJobSummary | null | undefined): boolean {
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

/**
 * 把摘要行与已持有的完整记录做字段级合并（不整行替换）：行级字段（status / live / task_name /
 * updated_at 等）取较新一侧的值，result_preview / submit_spec 做键级合并——较新一侧的白名单 /
 * 元数据键覆盖旧值，全量独有的重字段（job_dag / metrics / submitted_content 等）始终保留。
 * Field-level merge of a summary row onto a held full record (never a wholesale replace): row-level
 * fields (status / live / task_name / updated_at ...) come from whichever side is newer, while
 * result_preview / submit_spec merge per-key — the newer side's allow-listed / metadata keys overwrite
 * stale values and the full record's heavy fields (job_dag / metrics / submitted_content ...) always
 * survive.
 */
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
  // 行不比全量旧（含同时刻：行带着 live / task_name 这类全量没有的展示字段）→ 轻字段取行的，
  // 否则全量整体较新、轻字段也取全量的；两侧的重字段始终由全量保留。
  // A row not older than the record (equal counts — rows carry live / task_name display fields the
  // record lacks) supplies light fields; otherwise the record is the newer whole and supplies them too.
  // Heavy fields always survive from the full record.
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
  // 行较新时，摘要携带的键集合是权威的：白名单键 / submit_spec 元数据键在行里缺失即表示已被后端清除
  // （如重试停止时 cancel_outcome 被清空），不能让全量里的旧值残留；只保留摘要按契约不带的重字段。
  // When the row is newer its key set is authoritative: an allow-listed result_preview key or submit_spec
  // metadata key missing from the row means the backend cleared it (e.g. cancel_outcome reset on a stop
  // retry), so stale full-record values must not linger; only the heavy fields summaries never carry survive.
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
  if (Array.isArray(normalized.targetTables) && normalized.targetTables.length > 0) {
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

export function summarizeCheckpointSubtaskMetrics(rows: CheckpointSubtaskViewRow[]) {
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

// 将表级指标值解析为数值映射表，用于聚合计算
// Parse table-level metric map to numerical values for aggregation computation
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

// 从 SeaTunnel 表级指标 key 去掉 Source[n]. / Sink[n]. 前缀，得到表路径。
// Strip Source[n]. / Sink[n]. prefix from SeaTunnel table metric keys.
export function extractMetricTablePath(metricKey: string): string {
  const match = String(metricKey || '').match(/^(Source|Sink)\[\d+\]\.(.+)$/i);
  return (match?.[2] || String(metricKey || '')).trim();
}

// 配对与多表判定用的逻辑表键（取末段表名，忽略 archive_ 前缀）。
// Logical table key for pairing / multi-table checks (leaf name, ignore archive_ prefix).
export function normalizePairingTableKey(tablePath: string): string {
  const path = extractMetricTablePath(tablePath);
  const leaf =
    path.split('.').pop()?.trim().toLowerCase() || path.trim().toLowerCase();
  return leaf.replace(/^archive_/, '');
}

// 按逻辑表去重计数：Source/Sink 两端同一表只算 1，不再把端点当多表。
// Count unique logical tables; Source/Sink endpoints of the same table count as one.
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

// 提取作业运行指标摘要，兼容单表全局指标与 SeaTunnel 3.0 表级细粒度聚合指标
// Extract job execution metric summary, compatible with single-table global metrics and SeaTunnel 3.0 table-level metrics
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

  // 解析 3.0 表级指标映射表，提取涉及的数据表集合
  // Parse 3.0 table-level metric maps and extract involved table set
  const tableSourceCountMap = toNumericMetricMap(metrics.TableSourceReceivedCount);
  const tableSinkCountMap = toNumericMetricMap(metrics.TableSinkWriteCount);
  const tableSinkCommittedMap = toNumericMetricMap(metrics.TableSinkCommittedCount);
  const tableSourceQpsMap = toNumericMetricMap(metrics.TableSourceReceivedQPS);
  const tableSinkQpsMap = toNumericMetricMap(metrics.TableSinkWriteQPS);

  const uniqueMetricKeys = new Set([
    ...Object.keys(tableSourceCountMap),
    ...Object.keys(tableSinkCountMap),
    ...Object.keys(tableSinkCommittedMap),
  ]);
  // 多表以逻辑表为准，避免 Source[0].t / Sink[0].t 被计成 2 张表。
  // Multi-table uses logical tables so Source[0].t / Sink[0].t count as one.
  const tableCount = countLogicalTables(uniqueMetricKeys);

  // 当全局读指标为空但存在表级指标时，汇总表级读取行数
  // When global read metrics are absent but table-level metrics exist, aggregate table read counts
  if (readCount === null && Object.keys(tableSourceCountMap).length > 0) {
    readCount = Object.values(tableSourceCountMap).reduce(
      (acc, val) => acc + val,
      0,
    );
  }

  // 当全局写指标为空但存在表级指标时，汇总表级写入行数
  // When global write metrics are absent but table-level metrics exist, aggregate table write counts
  if (writeCount === null) {
    const sinkMap =
      Object.keys(tableSinkCountMap).length > 0
        ? tableSinkCountMap
        : tableSinkCommittedMap;
    if (Object.keys(sinkMap).length > 0) {
      writeCount = Object.values(sinkMap).reduce(
        (acc, val) => acc + val,
        0,
      );
    }
  }

  // 当全局 QPS 为空时，尝试从表级 QPS 中汇总
  // When global QPS is absent, attempt to aggregate from per-table QPS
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

/**
 * 将指标值格式化为可读字符串；对象/数组（如 *PerVertex map）不再落到 [object Object]。
 * Format metric values for display; maps/arrays (e.g. *PerVertex) stay readable.
 */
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
    // *PerVertex 等扁平 map：vertexId → 标量 / Flat maps like *PerVertex: vertexId → scalar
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

/**
 * 速率类指标的展示值：数值最多保留 2 位小数（引擎给的是 1.9704569255360194 这类原始浮点），非数值原样返回；完整值放在悬停提示里。
 * Display value for rate metrics: numbers keep at most 2 decimals (the engine reports raw floats such as
 * 1.9704569255360194); non-numeric values pass through. The full value stays in the tooltip.
 */
export function formatRateDisplay(value: string | number | null | undefined): string {
  if (value === null || value === undefined || value === '') {
    return '-';
  }
  const numeric = typeof value === 'number' ? value : Number(String(value).trim());
  if (!Number.isFinite(numeric)) {
    return String(value);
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

export function buildDisplayLogLines(logs: string, maxLines: number): string[] {
  const lines = splitLogLines(logs);
  if (lines.length <= maxLines) {
    return lines;
  }
  return lines.slice(lines.length - maxLines);
}

export function splitLogLines(logs: string): string[] {
  let normalized = String(logs || '').replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  if (!normalized.includes('\n') && normalized.includes('\\n')) {
    normalized = normalized.split('\\n').join('\n');
  }
  return normalized.split('\n').filter((line) => line.trim() !== '');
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

// resolveTaskAccessLevel 是前端解析任务共享级别的唯一入口，语义与后端 Task.AccessLevel() 一致：
// 合法 access_level 优先（顶层字段先于 definition），无效值回退 is_public 推导，安全默认公开只读。
// resolveTaskAccessLevel is the single client-side resolver for the task sharing level, mirroring
// backend Task.AccessLevel(): a valid access_level wins (top-level before definition), invalid values
// fall back to the is_public derivation, and the safe default is public-read-only.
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
      (typeof rawPublic === 'string' &&
        rawPublic.toLowerCase() === 'false')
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

// 从任务定义中解析自定义变量列表
// Extract custom variable rows from task definition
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

export function resolveDefaultPreviewHTTPSinkURL(): string {
  if (typeof window !== 'undefined' && window.location?.origin) {
    return `${window.location.origin}/api/v1/sync/preview/collect`;
  }
  return 'http://127.0.0.1:17800/api/v1/sync/preview/collect';
}

export function buildDefaultContent(_format: SyncFormat): string {
  // 保留模板生成能力供插入/示例使用；新建文件默认不再自动填充。
  // Keep template generation for insert/demo use; new files no longer auto-fill.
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
  // formatMetricCompactValue 的 K / M / B 是数量级后缀，字节速率要并成 KB / MB / GB。
  // formatMetricCompactValue's K / M / B are magnitude suffixes; byte rates fold them into KB / MB / GB.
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

/** 将字节数拆为等宽数值与自适应单位，供 KPI 标题与图表共享。 / Split bytes into formatted number + adaptive binary unit for KPIs and charts. */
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

/** 将字节速率（B/s）拆为数值与自适应单位（B/s、KB/s、MB/s）。 / Split byte rate (B/s) into formatted number + adaptive rate unit. */
export function formatByteRateParts(bps: number): {value: string; unit: string} {
  const parts = formatByteParts(bps);
  if (!parts.unit) {
    return parts;
  }
  return {value: parts.value, unit: `${parts.unit}/s`};
}

/** 格式化紧凑字节展示（如 14.2 KB）。 / Format bytes compactly (e.g. 14.2 KB). */
export function formatBytesCompact(bytes: number): string {
  const parts = formatByteParts(bytes);
  return parts.unit ? `${parts.value} ${parts.unit}` : parts.value;
}

/** 格式化紧凑字节速率展示（如 1.2 MB/s）。 / Format byte rate compactly (e.g. 1.2 MB/s). */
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

/**
 * 汇总作业字节总量：优先读取全局字节指标，缺失时从表级字节映射累加兜底。
 * Resolve job-level byte totals: prefer global byte metrics and fall back to summing per-table maps when absent.
 */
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

/**
 * 判断快照是否具备可切换的字节体积指标；缺失时前端收敛隐藏「按体积」入口，避免空切。
 * Check whether snapshot metrics contain usable byte volume data so the UI hides the volume toggle when absent.
 */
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
  const sourceBps = toStringMetricMap(metrics.TableSourceReceivedBytesPerSeconds);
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
      const floor = (value: number | null, jobValue: unknown): number | null => {
        const jobNum = parseMetricNumber(jobValue);
        if (jobNum === null) {
          return value;
        }
        return Math.max(value ?? 0, jobNum);
      };
      const sourceCountNum = floor(sumMap(metrics.TableSourceReceivedCount, sourceKeys), metrics.SourceReceivedCount);
      const sinkCountNum = floor(sumMap(metrics.TableSinkWriteCount, sinkKeys), metrics.SinkWriteCount ?? metrics.SinkCommittedCount);
      const committedCountNum = floor(sumMap(metrics.TableSinkCommittedCount, sinkKeys), metrics.SinkCommittedCount);
      const sourceBytesNum = floor(sumMap(metrics.TableSourceReceivedBytes, sourceKeys), metrics.SourceReceivedBytes);
      const sinkBytesNum = floor(sumMap(metrics.TableSinkWriteBytes, sinkKeys), metrics.SinkWriteBytes);
      const committedBytesNum = floor(sumMap(metrics.TableSinkCommittedBytes, sinkKeys), metrics.SinkCommittedBytes);
      const sourceQpsNum = floor(sumMap(metrics.TableSourceReceivedQPS, sourceKeys), metrics.SourceReceivedQPS);
      const sinkQpsNum = floor(sumMap(metrics.TableSinkWriteQPS, sinkKeys), metrics.SinkWriteQPS);
      const sourceBpsNum = floor(sumMap(metrics.TableSourceReceivedBytesPerSeconds, sourceKeys), metrics.SourceReceivedBytesPerSeconds);
      const sinkBpsNum = floor(sumMap(metrics.TableSinkWriteBytesPerSeconds, sinkKeys), metrics.SinkWriteBytesPerSeconds);
      return [{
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
      }];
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
        // 解析数值以计算条数差额、行内占比条与字节口径指标 / Parse numbers for disparity, inline share bars, and byte mode
        const parseMetricNum = (v: string): number | null => {
          if (!v || v === '-') {return null;}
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

/** 一句话状态结论的一个分段（i18n key + 插值参数）。 / One segment of the single-line status conclusion (i18n key + params). */
export interface MetricFlowConclusionSegment {
  key: string;
  values?: Record<string, string | number>;
}

export interface MetricFlowSummary {
  readCount: number;
  writeCount: number;
  committedCount: number;
  /** 已写未提交 / written but not yet committed */
  pendingCommitCount: number;
  /** 已读未写 / read but not yet written */
  backlogCount: number;
  /** 写超读（引擎放大或多写）/ rows written beyond what was read */
  overWriteCount: number;
  countState: MetricFlowCountState;
  speedState: MetricFlowSpeedState;
  /** 写速 / 读速；两端都无流速时为 null。 / write/read byte-rate ratio; null when no flow data. */
  speedRatio: number | null;
  hasCommitMetric: boolean;
  tone: MetricFlowTone;
  segments: MetricFlowConclusionSegment[];
}

/**
 * 把作业累计读 / 写 / 提交汇总成统一流量快照：快照页的 KPI、结论句与分段条都从这里派生，
 * 口径与趋势页 toPipelineShare 的三段拆分保持一致。
 * Roll cumulative read / write / committed into one flow summary; the snapshot KPIs, conclusion
 * and segment bar all derive from it, staying consistent with the toPipelineShare three-way split.
 */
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
  // 提交量锚定写入侧：写超读时多写的行也算在已提交里，读侧不再截断。
  // 体积口径下若连接器未上报 SinkCommittedBytes，不伪造待提交告警（分段条退化为已写入 / 待写）。
  // Committed rows anchor on the write side so overshoot writes stay committed without being clipped by reads.
  // In byte mode, when SinkCommittedBytes is absent, avoid fabricating a pending-commit warning (the bar degrades to written / backlog).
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
  // 写速落后独立成段：数量已追平但速率仍落后时也要提示。
  // Lagging write speed is its own segment so it still warns when counts already caught up.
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
  /** 占总刻度份额（0–1）；总刻度是 max(读, 写)。 / Share of the bar scale (0–1); the scale is max(read, write). */
  share: number;
}

export interface MetricFlowBar {
  /** 条的总刻度：读取量；写超读时扩到写入量。 / Bar scale: the read count, extended to write when write overshoots. */
  total: number;
  segments: MetricFlowBarSegment[];
  /** 多写条数（写 > 读），只进图例不占段。 / Rows written beyond read; legend note only, never a segment. */
  overWriteCount: number;
}

/**
 * 分段条的数值：以读取量为总长，把写入拆成「已提交 / 待提交」两段、差额补「待写」段；
 * 写超读时总刻度扩到写入量。无提交指标（如部分连接器的字节指标）时退化为「已写入 / 待写」两段。
 * Segment values for the flow bar: the read count is the full scale, written rows split into
 * committed / pending-commit, and the read-vs-write gap becomes backlog; when write overshoots read
 * the scale extends to write. When commit metrics are unavailable (e.g. byte mode without committed bytes),
 * it degrades to a two-segment written / backlog bar.
 */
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
  // 与 summarizeMetricFlow 同口径：提交量锚定写入侧，多写的行不进待提交。
  // Same contract as summarizeMetricFlow: committed anchors on write; overshoot
  // rows are reported separately, never as pending commit.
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
  /** 表节点颜色：固定色，或按链路取色（源/目标共用一色，流向带宽按表区分）。
      / Table node color: a fixed color, or per-link resolver (source and sink share it so band hue follows the table). */
  table: string | ((pair: {srcLabel: string; sinkLabel: string}) => string);
  /** 已提交节点颜色。 / Committed node color. */
  outcome: string;
  /** 已写未提交节点颜色；缺省回退到 warning 以保持调用方兼容。 / Written-uncommitted node color; falls back to warning for caller compatibility. */
  pending?: string;
  /** 已读未写（积压）节点的异常提示色。 / Backlog (read, unwritten) node warning color. */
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
  /** 有流量的配对链路数（Top-N 归并前）；少于 2 时视图应隐藏本图。 / Pair links carrying flow, before the Top-N merge; the chart stays hidden below 2. */
  totalLinks: number;
  /** 超出 Top-N 后并入「其它」的链路数。 / Links folded into the "other" bucket past Top-N. */
  mergedLinks: number;
}

/**
 * 按表指标 → 桑基图「源表 → 目标表 → 提交状态」三段流向：源到目标的带宽是写入量，
 * 已读未写挂到「待写」，写入再分流到「已提交 / 待提交」。支持按行数或字节体积构图；
 * 字节口径缺失表级已提交字节时，写入侧归入「已写入」节点而非误判为待提交。
 * Per-table metrics to a "source table → sink table → commit state" Sankey: the source-to-sink
 * band is the write amount, read-but-unwritten goes to backlog, and writes split into committed /
 * pending-commit. Supports rows or bytes; in byte mode without per-table committed bytes, writes
 * land on a written outcome node instead of being misreported as pending.
 */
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
      const read = Math.max(0, isBytes ? row.sourceBytesNum : row.sourceCountNum);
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
        committed: Math.max(0, Math.min(committedRaw, Math.max(write, committedRaw))),
      };
    })
    .filter((link) => link.read > 0 || link.write > 0);
  // 读量大的链路排前面；排序稳定，读量相同保持配对顺序。
  // Largest reads first; the sort is stable so ties keep pairing order.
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
    const pending = byteCommitAvailable ? Math.max(0, pair.write - committed) : 0;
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
  // 结果节点放最后，保证列顺序是 源表 → 目标表 → 提交状态。
  // Outcome nodes go last so columns order as source tables → sink tables → commit state.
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

/**
 * 判断一个引擎指标值是否为 0：数字 / 数字字符串为 0，或按算子 / 按表的 map 里全是 0。全 0 的扩展指标默认折叠，给有数据的指标让位。
 * Whether an engine metric value is zero: a zero number / numeric string, or a per-vertex / per-table map of zeros.
 * All-zero extended metrics are collapsed by default to leave room for metrics with data.
 */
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
} {
  const lines = content.split('\n').slice(0, Math.max(lineNumber, 1));
  const blockStack: string[] = [];
  let pluginType: SyncPluginType | null = null;
  let factoryIdentifier: string | null = null;

  for (const rawLine of lines) {
    const line = rawLine.replace(/#.*$/, '').trim();
    if (!line) {
      continue;
    }
    const opens = (line.match(/\{/g) || []).length;
    const closes = (line.match(/\}/g) || []).length;
    const typeMatch = line.match(/^(source|transform|sink|catalog)\s*\{$/i);
    if (typeMatch) {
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
      if (popped && factoryIdentifier && popped === factoryIdentifier) {
        factoryIdentifier = null;
      } else if (popped && pluginType && popped === pluginType) {
        pluginType = null;
      }
    }
  }

  return {pluginType, factoryIdentifier};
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

/**
 * Normalize curated env seed into a single top-level `env { ... }` block.
 * 将精选 env 种子规范为单个顶层 `env { ... }` 块（种子可能含注释头）。
 */
function normalizeCuratedEnvBlock(block: string): string {
  const trimmed = block.trim();
  if (!trimmed) {
    return 'env {\n}';
  }
  // Seed files often start with comments before `env { ... }` — do not wrap again.
  // 种子常以注释开头再跟 env 块，禁止再次外包一层 env。
  if (/(^|\n)\s*env\s*\{/i.test(trimmed)) {
    return trimmed;
  }
  return `env {\n  ${trimmed.replace(/\n/g, '\n  ')}\n}`;
}

/**
 * Insert curated seed content by section.
 * 按分区插入精选种子正文。
 * - env/combo: content is a full top-level block or full job
 * - source/transform/sink: content is a single plugin block body
 */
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
  return buildInsertedTemplateContent(
    content,
    section,
    block,
  );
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

/**
 * 数字输入按 内部 id → platform_job_id → engine_job_id 的顺序精确匹配作业，
 * 顶栏快速打开的建议列表与 Enter 定位共用同一路由。`#` 前缀在此剥除，
 * 非数字输入直接返回空；`firstOnly` 时首个命中即短路后续查询。
 * Matches a numeric input exactly against internal id, platform_job_id, then
 * engine_job_id — shared by the top-bar quick open for remote suggestions and
 * Enter-to-locate. '#' prefixes are stripped here; non-numeric input returns
 * []. With `firstOnly` the first hit short-circuits the remaining lookups.
 */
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
