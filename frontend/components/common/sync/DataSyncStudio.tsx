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

import {MonacoDiffEditor, MonacoEditor, useMonaco} from '@/components/common/monaco';
import type * as Monaco from 'monaco-editor';
import dynamic from 'next/dynamic';
import {useRouter, useSearchParams} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {
  fillPreferredClusterId,
  rememberPreferredClusterId,
} from '@/lib/cluster-preference';
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
} from 'react';
import {useTheme} from 'next-themes';
import {toast} from '@/lib/toast';
import {Check, ChevronRight, CircleHelp, Code2, Download, FileCode2, Folder, ListChecks, Loader2, Upload} from 'lucide-react';
import {
  AnimatedActivityIcon as Activity,
  AnimatedBracesIcon as CurlyBracketsIcon,
  AnimatedChevronsUpDownIcon as ChevronsUpDown,
  AnimatedClock3Icon as Clock3,
  AnimatedCloudUploadIcon as CloudUpload,
  AnimatedColumns2Icon as Columns2,
  AnimatedEyeIcon as Eye,
  AnimatedFilePlus2Icon as FilePlus2,
  AnimatedFileStackIcon as FileStack,
  AnimatedFolderPlusIcon as FolderPlus,
  AnimatedGitCompareArrowsIcon as GitCompareArrows,
  AnimatedLayoutPanelTopIcon as LayoutPanelTop,
  AnimatedMaximize2Icon as Maximize2,
  AnimatedMinimize2Icon as Minimize2,
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedPanelLeftCloseIcon as PanelLeftClose,
  AnimatedPanelLeftOpenIcon as PanelLeftOpen,
  AnimatedPanelRightCloseIcon as PanelRightClose,
  AnimatedPanelRightOpenIcon as PanelRightOpen,
  AnimatedPlayIcon as Play,
  AnimatedPlusIcon as Plus,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedSaveIcon as Save,
  AnimatedSettingsIcon as Settings,
  AnimatedShare2Icon as Share2,
  AnimatedSquareIcon as Square,
  AnimatedTagsIcon as Tags,
} from '@/components/icons/animated';
import './studio-chrome.css';
import {Button as ArcButton} from '@/components/arc/button/button';
import {
  ButtonGroup,
  type ButtonGroupMenuItem,
} from '@/components/arc/button-group/button-group';
import {
  Dialog as ArcDialog,
  DialogContent as ArcDialogContent,
} from '@/components/arc/dialog/dialog';
import {Input as ArcField} from '@/components/arc/input/input';
import {ExpandingButtonGroup} from '@/components/arc/expanding-button-group/expanding-button-group';
import {ExpandingSearch} from '@/components/arc/expanding-search/expanding-search';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {useAuth} from '@/hooks/use-auth';
import {useWorkbenchLeaveGuard} from '@/hooks/use-workbench-leave-guard';
import {useStableCallback} from '@/hooks/use-stable-callback';
import {getClusterCapabilitiesFromCluster} from '@/lib/cluster-capabilities';
import services from '@/lib/services';
import {cn} from '@/lib/utils';
import {useProductionConfirmation} from './use-production-confirmation';
import {Select as ArcSelect} from '@/components/arc/select/select';
import {environmentLabelKey} from '@/components/common/cluster/ClusterEnvironment';
import {TaskBundleDialog} from './TaskBundleDialog';
import {
  WorkbenchManagePanel,
  type WorkbenchManageTab,
} from './WorkbenchManagePanel';
import {clusterEnvironment, isProduction} from './environment';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {NotificationRecipientUser} from '@/lib/services/monitoring';
import type {
  RuntimeStorageCheckpointInspectResult,
} from '@/lib/services/cluster/types';
import type {
  CreateSyncTaskRequest,
  SyncCuratedSection,
  SyncCuratedTemplateView,
  SyncDagResult,
  SyncGlobalVariable,
  SyncJobSummary,
  SyncRestoreMode,
  SyncTaskJobCleanup,
  SyncPluginFactoryInfo,
  SyncPluginType,
  SyncPreviewSnapshot,
  SyncTask,
  SyncTaskAccessLevel,
  SyncTaskTimeoutDefaults,
  SyncTaskTreeNode,
  SyncTaskVersion,
  SyncValidateResult,
  SyncValidationCheck,
  SyncAnalysisSnapshot,
} from '@/lib/services/sync';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Card, CardContent, CardHeader, CardTitle} from '@/components/ui/card';

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import {HELP_HINT_DELAY_MS, HelpHint} from '@/components/common/HelpHint';
import {ScrollArea} from '@/components/ui/scroll-area';
import {
  Select,
  SelectContent,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';

import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {isEphemeralAppCluster} from '@/lib/infra';
import {JobDetailDialog} from '@/components/common/sync/job-detail/JobDetailDialog';
import type {JobDetailTab} from '@/components/common/sync/job-detail/types';
import {
  JobBulkPreviewSummary,
  JobDeleteConfirmDialog,
  JobRecoverConfirmDialog,
  JobTable,
  JobTableToolbar,
  buildRecoverRequest,
  canApplyJobBulkAction,
  mergeKnownJobs,
  retainedActiveJobIds,
  useJobCheckpoint,
  useJobDetail,
  DEFAULT_JOB_PAGE_SIZE,
  parseJobPageSize,
  useJobList,
  useJobLogs,
  useJobBulkActions,
  useJobSparklines,
  useJobTableQuery,
  type JobActorContext,
  type JobBulkRunOptions,
  type JobRowAction,
} from './job-table';
import {
  BatchBar,
  ConfirmDialog,
  TruncatedText,
  usePagedSelection,
} from '@/components/common/layout';
import {
  TaskScheduleSidebarPanel,
  type TaskScheduleValue,
} from '@/components/common/sync/TaskScheduleSidebarPanel';
import {GlobalVariableDialog} from './GlobalVariableDialog';
import {GlobalVariablesSidebarPanel} from './GlobalVariablesSidebarPanel';

import {
  CustomVariableDialog,
} from './CustomVariableDialog';
import type {ReplaceSharedVariableRequest} from '@/lib/services/sync';

const JobTopology = dynamic(() => import('@/components/common/sync/job-detail/JobTopology'), {
  ssr: false,
});

import {
  SidebarIconTab,
  StudioSidebarShell,
} from './StudioSidebarShell';
import {DraftSaveStatusBadge} from './DraftSaveStatusBadge';
import {StudioFileTabs} from './StudioFileTabs';
import {WorkbenchLeaveDialog} from './WorkbenchLeaveDialog';
import {SettingsSidebarPanel} from './SettingsSidebarPanel';
import {CuratedSectionOptions} from './CuratedSections';
import {CuratedTemplatesManagePanel} from './CuratedTemplatesManagePanel';
import {
  VersionSidebarPanel,
} from './VersionSidebarPanel';
import {
  ConsolePanel,
  ExpandedJobLogsDialog,
} from './ConsolePanel';
import {
  PreviewWorkspacePanel,
  CheckpointWorkspacePanel,
  CheckpointInspectDialog,
} from './CheckpointPanels';
import {
  ValidationResultPanel,
  StudioActionErrorDialog,
  StudioErrorDiagnosticsView,
} from './StudioDialogs';
import {findCheckEditorLine} from './validation-result-utils';
import {StudioAnalysisProgress} from './StudioAnalysisProgress';
import {
  TreeView,
} from './TreeView';
import {StudioSplitHandle} from './StudioSplitHandle';
import { StudioTreeContextMenu } from './StudioTreeContextMenu';
import {StudioAnalysisSettings} from './StudioAnalysisSettings';
import { StudioSharePopover } from './StudioSharePopover';
import { StudioQuickOpenDialog } from './StudioQuickOpenDialog';
import {
  type BottomConsoleTab,
  type EditorDraftState,
  type EditorState,
  type ExecutionMode,
  type LogFilterMode,
  type OpenFileTab,
  type AnalysisPendingKind,
  type PendingActionKind,
  type PersistedWorkspaceTabs,
  type PluginEnumCatalogMap,
  type PreviewRunDialogState,
  type RightSidebarTab,
  type TreeContextMenuState,
  type TreeDialogState,
  type TreeFilterScope,
  type UserFacingErrorState,
  type VariableRow,
  EMPTY_EDITOR,
  ENV_OPTION_METADATA,
  WORKSPACE_TABS_STORAGE_KEY,
  DEFAULT_STUDIO_LAYOUT_PREFS,
  STUDIO_CONSOLE_HEIGHT_COMPACT,
  STUDIO_CONSOLE_HEIGHT_EXPANDED,
  STUDIO_CONSOLE_HEIGHT_MIN,
  STUDIO_LEFT_WIDTH_MIN,
  STUDIO_RIGHT_WIDTH_MIN,
  clampStudioConsoleHeight,
  clampStudioLeftWidth,
  clampStudioRightWidth,
  readStudioLayoutPrefs,
  resolveEffectiveStudioLayout,
  resolveStudioTopbarTier,
  type StudioViewportMode,
  writeStudioLayoutPrefs,
  buildCheckpointInspectJobConfig,
  buildCopiedWorkspaceName,
  buildInsertedTemplateContent,
  buildInsertedCuratedContent,
  curatedTemplateRef,
  buildTaskPayloadFromEditor,
  hasWorkbenchUnsavedRisk,
  type DraftSaveStatus,
  buildTemplatePluginItems,
  canRecoverFromJob,
  collectFolderIds,
  detectVariables,
  ensureSyncHoconLanguage,
  extractEditorState,
  extractEditorStateFromTreeNode,
  extractTaskScheduleValue,
  extractVariableRowsFromDefinition,
  filterTree,
  findTreeNode,
  flattenTree,
  formatMetadataValue,
  formatValueConstraintHints,
  formatSyncUserFacingError,
  fromVariableRows,
  fromVariableTypes,
  getDisplayJobLifecycleStatus,
  getJobActionState,
  isForceStoppable,
  getExecutionMode,
  getObservabilityMode,
  getTaskTimeoutMinutes,
  isCancelOutcomeUnknown,
  isSubmitOutcomeUnknown,
  type ObservabilityMode,
  type TaskTimeoutKey,
  getTaskJobCleanup,
  getNodeBreadcrumbSegments,
  getPendingActionLabel,
  getSyncJobClusterId,
  hasDuplicateWorkspaceName,
  isCursorInsideValueRegion,
  isEditorDraftDirty,
  studioSaveSegment,
  isJobLifecycleActive,
  isReservedBuiltinVariableKey,
  isTreeDescendant,
  listMoveTargets,
  patchTreeNode,
  resolveEditorPluginContext,
  resolveEnumSuggestRange,
  resolveEnumSuggestionItems,
  resolveEnumValueBounds,
  resolveFolderParent,
  findSyncJobsByIdInput,
  isCursorAtFinishedEnumValue,
  resolveOptionAssignmentContext,
  resolveOptionKeyFromLine,
  resolveTaskAccessLevel,
  resolveVariableCompletionContext,
  resolveVariableSuggestions,
  toObject,
  toVariableRows,
  validateCustomVariableRows,
  validateWorkspaceName,
} from './sync-studio-utils';
import {parseJobDeepLink, type JobDeepLink} from './task-alert-utils';
import {
  buildOptionRuleDiagnostics,
  extractPluginBlockSnapshots,
  rankEnvOptionKeyCompletions,
  rankOptionKeyCompletions,
  resolveOptionKeyCompletionContext,
  toOptionRuleAssistSchema,
} from './sync-option-rule-assist';
import {writeClipboard} from '@/components/arc/lib/use-copy-feedback';

const OPTION_RULE_MARKER_OWNER = 'stx-option-rule';

const STUDIO_JOB_PAGE_SIZE = 20;
const STUDIO_JOB_POLL_MS = 30_000;
const STUDIO_JOB_ACTIVE_POLL_MS = 5_000;

const STUDIO_JOB_ACTIONS = ['stop', 'savepointStop', 'recover'] as const;
type StudioJobAction = (typeof STUDIO_JOB_ACTIONS)[number];
type PendingJobAction =
  | {
      scope: 'single';
      action: 'stop' | 'savepointStop';
      jobId: number;
      row?: SyncJobSummary;
    }
  | {scope: 'single' | 'draft'; action: 'recover'; job: SyncJobSummary}
  | {scope: 'bulk'; action: StudioJobAction; jobs: SyncJobSummary[]};

export function DataSyncStudio() {
  const t = useTranslations('workbenchStudio');
  const router = useRouter();
  const {resolvedTheme} = useTheme();
  const {user: currentUser} = useAuth();
  const tAlert = useTranslations('syncAlert');
  const searchParams = useSearchParams();
  const deepLinkRef = useRef<JobDeepLink | null>(parseJobDeepLink(searchParams));
  const appliedDeepLinkKeyRef = useRef<string>(
    (() => {
      const initial = parseJobDeepLink(searchParams);
      return initial ? `${initial.taskId}:${initial.jobId ?? 0}` : '';
    })(),
  );
  const selectNodeRef = useRef<((node: SyncTaskTreeNode) => void) | undefined>(undefined);
  const [workspaceUsers, setWorkspaceUsers] = useState<
    NotificationRecipientUser[]
  >([]);

  useEffect(() => {
    void services.monitoring
      .listNotifiableUsers()
      .then((data) => {
        if (Array.isArray(data.users)) {
          setWorkspaceUsers(data.users);
        }
      })
      .catch(() => {});
  }, []);

  const monacoFromHook = useMonaco();
  const editorInstanceRef = useRef<Monaco.editor.IStandaloneCodeEditor | null>(null);
  const monacoInstanceRef = useRef<typeof Monaco | null>(null);
  const completionDisposableRef = useRef<Monaco.IDisposable | null>(null);
  const hoverDisposableRef = useRef<Monaco.IDisposable | null>(null);
  const contentChangeDisposableRef = useRef<Monaco.IDisposable | null>(null);
  const modelContentDisposableRef = useRef<Monaco.IDisposable | null>(null);
  const optionRuleMarkersTimerRef = useRef<ReturnType<typeof setTimeout> | null>(
    null,
  );
  const cursorPositionChangeDisposableRef = useRef<Monaco.IDisposable | null>(null);
  const cursorSelectionChangeDisposableRef = useRef<Monaco.IDisposable | null>(null);
  const lastSuggestTriggerRef = useRef('');
  const enumCompletionCommandIdRef = useRef('sync.applyEnumCompletion');
  const enumCompletionCommandRegisteredRef = useRef(false);
  const monacoLanguageReadyRef = useRef(false);
  const currentClusterIdRef = useRef('');
  const pendingTemplateSelectionRef = useRef<{
    startOffset: number;
    endOffset: number;
  } | null>(null);
  // eslint-disable-next-line @typescript-eslint/no-explicit-any -- 插件 schema 为后端动态 JSON / dynamic plugin schema JSON
  const pluginSchemaCacheRef = useRef<Record<string, Record<string, any>>>({});
  const pluginListCacheRef = useRef<Record<string, SyncPluginFactoryInfo[]>>(
    {},
  );
  const templateCacheRef = useRef<Record<string, string>>({});
  const enumCatalogCacheRef = useRef<Record<string, PluginEnumCatalogMap>>({});
  const loadPluginEnumCatalogRef = useRef<
    (clusterId: number) => Promise<PluginEnumCatalogMap>
  >(async () => ({}));
  const ensurePluginSchemaRef = useRef<
    (
      pluginType: SyncPluginType,
      factoryIdentifier: string,
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- 动态 schema JSON / dynamic schema JSON
    ) => Promise<Record<string, any>>
  >(async () => ({}));
  const production = useProductionConfirmation();
  const [clusters, setClusters] = useState<ClusterInfo[]>([]);
  const [taskTimeoutDefaults, setTaskTimeoutDefaults] =
    useState<SyncTaskTimeoutDefaults | null>(null);
  const [bundleDialog, setBundleDialog] = useState<{
    mode: 'export' | 'import';
    initialId?: number;
    initialIds?: number[];
  }>();
  const [studioView, setStudioView] = useState<'develop' | 'manage'>(() =>
    searchParams.get('view') === 'manage' ? 'manage' : 'develop',
  );
  const [manageTab, setManageTab] = useState<WorkbenchManageTab>(() =>
    searchParams.get('tab') === 'runs' ? 'runs' : 'tasks',
  );
  const [managePageSize, setManagePageSize] = useState<number>(() =>
    parseJobPageSize(searchParams.get('page_size')),
  );
  const [manageRefreshToken, setManageRefreshToken] = useState(0);
  const syncWorkbenchUrl = useCallback(
    (
      nextView: 'develop' | 'manage',
      nextTab: WorkbenchManageTab,
      nextPageSize: number = managePageSize,
    ) => {
      const params = new URLSearchParams(searchParams.toString());
      if (nextView === 'manage') {
        params.set('view', 'manage');
        params.set('tab', nextTab);
        if (nextPageSize !== DEFAULT_JOB_PAGE_SIZE) {
          params.set('page_size', String(nextPageSize));
        } else {
          params.delete('page_size');
        }
      } else {
        params.delete('view');
        params.delete('tab');
        params.delete('page_size');
      }
      const query = params.toString();
      router.replace(query ? `/workbench?${query}` : '/workbench', {
        scroll: false,
      });
    },
    [managePageSize, router, searchParams],
  );
  const handleStudioViewChange = useCallback(
    (next: 'develop' | 'manage', targetTab?: WorkbenchManageTab) => {
      const resolvedTab = targetTab ?? manageTab;
      setStudioView(next);
      if (targetTab) {
        setManageTab(targetTab);
      }
      syncWorkbenchUrl(next, resolvedTab);
    },
    [manageTab, syncWorkbenchUrl],
  );
  const handleManageTabChange = useCallback(
    (nextTab: WorkbenchManageTab) => {
      setManageTab(nextTab);
      syncWorkbenchUrl('manage', nextTab);
    },
    [syncWorkbenchUrl],
  );
  const handleManagePageSizeChange = useCallback(
    (nextPageSize: number) => {
      const normalized = parseJobPageSize(nextPageSize);
      setManagePageSize(normalized);
      syncWorkbenchUrl('manage', manageTab, normalized);
    },
    [manageTab, syncWorkbenchUrl],
  );
  const [tree, setTree] = useState<SyncTaskTreeNode[]>([]);
  const [keyword, setKeyword] = useState('');
  const [treeCluster, setTreeCluster] = useState('all');
  const [treeFilterScope, setTreeFilterScope] =
    useState<TreeFilterScope>('mine_and_public');
  useEffect(() => {
    const saved = localStorage.getItem('stx_studio_tree_filter_scope');
    if (saved === 'all') {
      setTreeFilterScope('all');
    } else if (saved === 'only_mine') {
      try {
        localStorage.setItem(
          'stx_studio_tree_filter_scope',
          'mine_and_public',
        );
      } catch {}
    }
  }, []);
  const handleFilterScopeChange = useCallback((scope: TreeFilterScope) => {
    setTreeFilterScope(scope);
    try {
      localStorage.setItem('stx_studio_tree_filter_scope', scope);
    } catch {}
  }, []);
  const [quickOpenOpen, setQuickOpenOpen] = useState(false);
  const [selectedNodeId, setSelectedNodeId] = useState<number | null>(null);
  const [selectedTreeNodeId, setSelectedTreeNodeId] = useState<number | null>(null);
  const selectedFolder = useMemo(() => {
    const folderId = resolveFolderParent(selectedTreeNodeId, tree);
    return folderId ? findTreeNode(tree, folderId) : null;
  }, [selectedTreeNodeId, tree]);
  const [renamingNodeId, setRenamingNodeId] = useState<number | null>(null);
  const [creatingNode, setCreatingNode] = useState<{
    parentId: number | null;
    nodeType: 'file' | 'folder';
  } | null>(null);
  const skipExplorerMenuFocusRestoreRef = useRef(false);
  const [draggingNodeId, setDraggingNodeId] = useState<number | null>(null);
  const [dragOverFolderId, setDragOverFolderId] = useState<number | null>(null);
  const [editor, setEditor] = useState<EditorState>(EMPTY_EDITOR);
  const [dagResult, setDagResult] = useState<SyncDagResult | null>(null);
  const [dagError, setDagError] = useState<UserFacingErrorState | null>(null);
  const [dagOpen, setDagOpen] = useState(false);
  const [actionError, setActionError] = useState<UserFacingErrorState | null>(null);
  const [detailJobId, setDetailJobId] = useState<number | null>(null);
  const [detailTab, setDetailTab] = useState<JobDetailTab>('topology');
  const [validationOpen, setValidationOpen] = useState(false);
  const [validationTitle, setValidationTitle] = useState('');
  const [validationSource, setValidationSource] = useState<
    'connection_test' | 'validate'
  >('connection_test');
  const [validationResult, setValidationResult] =
    useState<SyncValidateResult | null>(null);
  const pendingLocateLineRef = useRef<number | null>(null);
  const selectedScheduleNode = useMemo(
    () => (editor.id ? findTreeNode(tree, editor.id) : null),
    [editor.id, tree],
  );

  const [versions, setVersions] = useState<SyncTaskVersion[]>([]);
  const [allVariables, setGlobalVariables] = useState<SyncGlobalVariable[]>(
    [],
  );
  const allGlobalVariablesRef = useRef<SyncGlobalVariable[]>([]);
  const [versionTotal, setVersionTotal] = useState(0);

  const [versionPage, setVersionPage] = useState(1);
  const [envFilter, setEnvFilter] = useState('*');
  const globalVariables = useMemo(() => {
    const grouped = new Map<string, SyncGlobalVariable[]>();
    for (const row of allVariables) {
      const group = grouped.get(row.key) ?? [];
      group.push(row);
      grouped.set(row.key, group);
    }
    return Array.from(grouped.values())
      .filter(
        (rows) =>
          envFilter === '*' ||
          rows.some((row) => (row.env || '@') === envFilter),
      )
      .map((rows) => ({...rows[0], rows}));
  }, [allVariables, envFilter]);
  const variableLoadId = useRef(0);
  const [globalVariablePage, setGlobalVariablePage] = useState(1);
  const [rightSidebarTab, setRightSidebarTab] =
    useState<RightSidebarTab>('settings');
  const [globalVariablesDefaultTab, setGlobalVariablesDefaultTab] =
    useState<'all' | 'string' | 'time' | 'secret'>('all');
  const [scheduleDialogOpen, setScheduleDialogOpen] = useState(false);
  const [scheduleDiscardConfirmOpen, setScheduleDiscardConfirmOpen] =
    useState(false);
  const [scheduleDraft, setScheduleDraft] = useState<TaskScheduleValue>(() =>
    extractTaskScheduleValue({}),
  );
  const [publishDialogOpen, setPublishDialogOpen] = useState(false);
  const [publishComment, setPublishComment] = useState('');
  const [publishing, setPublishing] = useState(false);
  const [bottomConsoleTab, setBottomConsoleTab] =
    useState<BottomConsoleTab>('jobs');
  const [versionPreview, setVersionPreview] = useState<SyncTaskVersion | null>(
    null,
  );
  const [compareVersion, setCompareVersion] = useState<SyncTaskVersion | null>(
    null,
  );
  const [jobs, setJobs] = useState<SyncJobSummary[]>([]);
  const [selectedJobId, setSelectedJobId] = useState<number | null>(null);
  const activeJobsPollInFlightRef = useRef(false);
  const [retainedJobs, setRetainedJobs] = useState<
    Map<number, SyncJobSummary>
  >(() => new Map());
  const [pinnedJobId, setPinnedJobId] = useState<number | null>(null);
  const [jobTableRefreshKey, setJobTableRefreshKey] = useState(0);
  const [saving, setSaving] = useState(false);
  const [saveAck, setSaveAck] = useState<'idle' | 'pending'>('idle');
  const [draftSaveStatus, setDraftSaveStatus] =
    useState<DraftSaveStatus>('idle');
  const [leaveActionBusy, setLeaveActionBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [actionPending, setActionPending] = useState<PendingActionKind | null>(
    null,
  );
  const [analysis, setAnalysis] = useState<SyncAnalysisSnapshot | null>(
    null,
  );
  const [analysisCancelRequested, setAnalysisCancelRequested] =
    useState(false);
  const [analysisSettingsOpen, setAnalysisSettingsOpen] = useState(false);
  const [analysisElapsed, setAnalysisElapsed] = useState(0);
  const analysisSourceRef = useRef<EventSource | null>(null);
  const analysisStartedAtRef = useRef(0);
  const analysisCancelRequestedRef = useRef(false);
  const analysisGenerationRef = useRef(0);
  const actionPendingRef = useRef<PendingActionKind | null>(null);
  actionPendingRef.current = actionPending;
  const actionLockRef = useRef<PendingActionKind | null>(null);
  const beginPendingAction = (kind: PendingActionKind): boolean => {
    if (actionLockRef.current !== null || actionPendingRef.current !== null) {
      return false;
    }
    actionLockRef.current = kind;
    setActionPending(kind);
    return true;
  };
  const endPendingAction = (kind: PendingActionKind) => {
    if (actionLockRef.current === kind) {
      actionLockRef.current = null;
    }
    setActionPending((current) => (current === kind ? null : current));
  };
  const analysisRunning =
    actionPending === 'test_connections' || actionPending === 'dag';
  useEffect(() => {
    if (!analysisRunning) {
      return;
    }
    const timer = window.setInterval(() => {
      setAnalysisElapsed(
        Math.floor((Date.now() - analysisStartedAtRef.current) / 1000),
      );
    }, 1000);
    return () => window.clearInterval(timer);
  }, [analysisRunning]);
  useEffect(
    () => () => {
      analysisSourceRef.current?.close();
      analysisSourceRef.current = null;
    },
    [],
  );
  const [previewRunDialog, setPreviewRunDialog] =
    useState<PreviewRunDialogState>({
      open: false,
      rowLimit: String(
        Math.min(
          Math.max(
            Number(toObject(EMPTY_EDITOR.definition).preview_row_limit) || 100,
            1,
          ),
          10000,
        ),
      ),
      timeoutMinutes: String(
        Math.min(
          Math.max(
            Number(toObject(EMPTY_EDITOR.definition).preview_timeout_minutes) ||
              10,
            1,
          ),
          24 * 60,
        ),
      ),
    });
  const [previewSnapshot, setPreviewSnapshot] =
    useState<SyncPreviewSnapshot | null>(null);
  const [previewSnapshotLoading, setPreviewSnapshotLoading] = useState(false);
  const [checkpointInspectDialogOpen, setCheckpointInspectDialogOpen] =
    useState(false);
  const [checkpointInspectDialogLoading, setCheckpointInspectDialogLoading] =
    useState<string | null>(null);
  const [checkpointInspectDialogResult, setCheckpointInspectDialogResult] =
    useState<RuntimeStorageCheckpointInspectResult | null>(null);
  const [previewDatasetName, setPreviewDatasetName] = useState('');
  const [openTabs, setOpenTabs] = useState<OpenFileTab[]>([]);
  const [editorDrafts, setEditorDrafts] = useState<
    Record<number, EditorDraftState>
  >({});
  const editorDraftsRef = useRef(editorDrafts);
  const [expandedFolderIds, setExpandedFolderIds] = useState<number[]>([]);

  const [isConsoleMaximized, setIsConsoleMaximized] = useState(false);

  const [isLeftSidebarCollapsed, setIsLeftSidebarCollapsed] = useState(
    DEFAULT_STUDIO_LAYOUT_PREFS.leftCollapsed,
  );
  const [isRightSidebarCollapsed, setIsRightSidebarCollapsed] = useState(
    DEFAULT_STUDIO_LAYOUT_PREFS.rightCollapsed,
  );
  const [leftSidebarWidth, setLeftSidebarWidth] = useState(
    DEFAULT_STUDIO_LAYOUT_PREFS.leftWidth,
  );
  const [rightSidebarWidth, setRightSidebarWidth] = useState(
    DEFAULT_STUDIO_LAYOUT_PREFS.rightWidth,
  );
  const [consoleHeight, setConsoleHeight] = useState(
    DEFAULT_STUDIO_LAYOUT_PREFS.consoleHeight,
  );
  const [isStudioLayoutResizing, setIsStudioLayoutResizing] = useState(false);
  const studioLayoutHydratedRef = useRef(false);
  const isConsoleExpanded =
    consoleHeight >= STUDIO_CONSOLE_HEIGHT_EXPANDED;

  const persistedCollapsedRef = useRef({
    left: DEFAULT_STUDIO_LAYOUT_PREFS.leftCollapsed,
    right: DEFAULT_STUDIO_LAYOUT_PREFS.rightCollapsed,
  });
  const studioRootRef = useRef<HTMLDivElement>(null);
  const studioWorkspaceRef = useRef<HTMLDivElement>(null);
  const [studioRootWidth, setStudioRootWidth] = useState(0);
  const [studioWorkspaceSize, setStudioWorkspaceSize] = useState({
    width: 0,
    height: 0,
  });

  useEffect(() => {
    if (!studioLayoutHydratedRef.current) {
      studioLayoutHydratedRef.current = true;
      const prefs = readStudioLayoutPrefs();
      persistedCollapsedRef.current = {
        left: prefs.leftCollapsed,
        right: prefs.rightCollapsed,
      };
      setIsLeftSidebarCollapsed(prefs.leftCollapsed);
      setIsRightSidebarCollapsed(prefs.rightCollapsed);
      setLeftSidebarWidth(prefs.leftWidth);
      setRightSidebarWidth(prefs.rightWidth);
      setConsoleHeight(prefs.consoleHeight);
      return;
    }
    if (isStudioLayoutResizing) {
      return;
    }
    writeStudioLayoutPrefs({
      leftCollapsed: persistedCollapsedRef.current.left,
      rightCollapsed: persistedCollapsedRef.current.right,
      leftWidth: leftSidebarWidth,
      rightWidth: rightSidebarWidth,
      consoleHeight,
    });
  }, [
    consoleHeight,
    isLeftSidebarCollapsed,
    isRightSidebarCollapsed,
    isStudioLayoutResizing,
    leftSidebarWidth,
    rightSidebarWidth,
  ]);

  useEffect(() => {
    const root = studioRootRef.current;
    const workspace = studioWorkspaceRef.current;
    if ((!root && !workspace) || typeof ResizeObserver === 'undefined') {
      return;
    }
    if (root) {
      const initialWidth = root.getBoundingClientRect().width;
      if (initialWidth > 0) {
        setStudioRootWidth((prev) =>
          Math.abs(prev - initialWidth) < 0.5 ? prev : initialWidth,
        );
      }
    }
    if (workspace) {
      const rect = workspace.getBoundingClientRect();
      if (rect.width > 0 || rect.height > 0) {
        setStudioWorkspaceSize((prev) =>
          Math.abs(prev.width - rect.width) < 0.5 &&
          Math.abs(prev.height - rect.height) < 0.5
            ? prev
            : {width: rect.width, height: rect.height},
        );
      }
    }
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const {width, height} = entry.contentRect;
        if (entry.target === root) {
          setStudioRootWidth((prev) =>
            Math.abs(prev - width) < 0.5 ? prev : width,
          );
        } else {
          setStudioWorkspaceSize((prev) =>
            Math.abs(prev.width - width) < 0.5 &&
            Math.abs(prev.height - height) < 0.5
              ? prev
              : {width, height},
          );
        }
      }
    });
    if (root) {
      observer.observe(root);
    }
    if (workspace) {
      observer.observe(workspace);
    }
    return () => observer.disconnect();
  }, [studioView]);

  const effectiveLayout = useMemo(
    () =>
      resolveEffectiveStudioLayout({
        containerWidth: studioWorkspaceSize.width,
        containerHeight: studioWorkspaceSize.height,
        leftCollapsed: isLeftSidebarCollapsed,
        rightCollapsed: isRightSidebarCollapsed,
        leftWidth: leftSidebarWidth,
        rightWidth: rightSidebarWidth,
        consoleHeight,
        consoleMaximized: isConsoleMaximized,
      }),
    [
      consoleHeight,
      isConsoleMaximized,
      isLeftSidebarCollapsed,
      isRightSidebarCollapsed,
      leftSidebarWidth,
      rightSidebarWidth,
      studioWorkspaceSize,
    ],
  );
  const studioViewportMode = effectiveLayout.viewportMode;
  const overlaySidebars = effectiveLayout.overlaySidebars;
  const studioTopbarTier = resolveStudioTopbarTier(studioRootWidth);

  const prevViewportModeRef = useRef<StudioViewportMode>(studioViewportMode);
  useEffect(() => {
    const prev = prevViewportModeRef.current;
    prevViewportModeRef.current = studioViewportMode;
    if (prev === studioViewportMode) {
      return;
    }
    if (studioViewportMode === 'compact') {
      setIsLeftSidebarCollapsed(true);
      setIsRightSidebarCollapsed(true);
      return;
    }
    const persisted = persistedCollapsedRef.current;
    setIsLeftSidebarCollapsed(persisted.left);
    setIsRightSidebarCollapsed(
      studioViewportMode === 'medium' && !persisted.left
        ? true
        : persisted.right,
    );
  }, [studioViewportMode]);

  useEffect(() => {
    if (!overlaySidebars) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) {
        return;
      }
      if (
        document.querySelector(
          '[role="dialog"], [role="menu"], [role="listbox"], [aria-modal="true"]',
        )
      ) {
        return;
      }
      setIsLeftSidebarCollapsed(true);
      setIsRightSidebarCollapsed(true);
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [overlaySidebars]);

  const handleToggleLeftSidebar = useCallback(() => {
    const next = !isLeftSidebarCollapsed;
    if (studioViewportMode !== 'compact') {
      persistedCollapsedRef.current.left = next;
      if (!next && studioViewportMode === 'medium') {
        persistedCollapsedRef.current.right = true;
      }
    }
    setIsLeftSidebarCollapsed(next);
    if (!next && studioViewportMode !== 'wide') {
      setIsRightSidebarCollapsed(true);
    }
  }, [isLeftSidebarCollapsed, studioViewportMode]);

  const handleToggleRightSidebar = useCallback(() => {
    const next = !isRightSidebarCollapsed;
    if (studioViewportMode !== 'compact') {
      persistedCollapsedRef.current.right = next;
      if (!next && studioViewportMode === 'medium') {
        persistedCollapsedRef.current.left = true;
      }
    }
    setIsRightSidebarCollapsed(next);
    if (!next && studioViewportMode !== 'wide') {
      setIsLeftSidebarCollapsed(true);
    }
  }, [isRightSidebarCollapsed, studioViewportMode]);

  const handleToggleConsoleHeight = useCallback(() => {
    setConsoleHeight((prev) =>
      prev >= STUDIO_CONSOLE_HEIGHT_EXPANDED
        ? STUDIO_CONSOLE_HEIGHT_COMPACT
        : STUDIO_CONSOLE_HEIGHT_EXPANDED,
    );
  }, []);

  const handleStudioLayoutDragStart = useCallback(() => {
    setIsStudioLayoutResizing(true);
  }, []);

  const handleStudioLayoutDragEnd = useCallback(() => {
    setIsStudioLayoutResizing(false);
  }, []);

  const activeTaskBreadcrumbs = useMemo(
    () => (editor.id ? getNodeBreadcrumbSegments(tree, editor.id) : []),
    [editor.id, tree],
  );

  const isCurrentDirty = Boolean(editor.id && editorDrafts[editor.id]?.dirty);
  const saveSegment = studioSaveSegment({
    pending: saveAck === 'pending' || draftSaveStatus === 'saving',
    hasFile: Boolean(editor.id),
    dirty: isCurrentDirty,
  });

  const savedScheduleValue = useMemo(() => {
    const draft = editor.id ? editorDrafts[editor.id] : undefined;
    const baseline = draft?.dirty
      ? draft.baselineEditor.definition
      : editor.definition;
    return extractTaskScheduleValue(baseline || {});
  }, [editor.id, editor.definition, editorDrafts]);
  const isScheduleUnsaved = (value: TaskScheduleValue) =>
    Boolean(editor.id) &&
    (value.enabled !== savedScheduleValue.enabled ||
      value.cron_expr !== savedScheduleValue.cron_expr ||
      value.timezone !== savedScheduleValue.timezone);
  const currentScheduleValue = useMemo(
    () => extractTaskScheduleValue(editor.definition || {}),
    [editor.definition],
  );
  const hasScheduleDraftDiff =
    scheduleDraft.enabled !== currentScheduleValue.enabled ||
    scheduleDraft.cron_expr !== currentScheduleValue.cron_expr ||
    scheduleDraft.timezone !== currentScheduleValue.timezone;

  const dirtyNodeIds = useMemo(
    () =>
      Object.entries(editorDrafts)
        .filter(([, draft]) => draft?.dirty)
        .map(([id]) => Number(id)),
    [editorDrafts],
  );

  const allFolderIds = useMemo(() => {
    return flattenTree(tree)
      .filter((n) => n.node_type === 'folder')
      .map((n) => n.id);
  }, [tree]);

  const handleToggleCollapseAll = useCallback(() => {
    setExpandedFolderIds((prev) => (prev.length > 0 ? [] : allFolderIds));
  }, [allFolderIds]);

  const [quickOpenQuery, setQuickOpenQuery] = useState('');
  const [remoteJobs, setRemoteJobs] = useState<SyncJobSummary[]>([]);
  useEffect(() => {
    if (!/^\d+$/.test(quickOpenQuery.trim().replace(/^#+/, ''))) {
      setRemoteJobs([]);
      return;
    }
    let cancelled = false;
    const timer = setTimeout(() => {
      findSyncJobsByIdInput(
        (params) => services.sync.listJobs(params),
        quickOpenQuery,
      )
        .then((items) => {
          if (!cancelled) {
            setRemoteJobs(items);
          }
        })
        .catch(() => {
          if (!cancelled) {
            setRemoteJobs([]);
          }
        });
    }, 250);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [quickOpenQuery]);

  const quickOpenItems = useMemo(() => {
    const files = flattenTree(tree)
      .filter((node) => node.node_type === 'file')
      .map((node) => ({
        id: `file-${node.id}`,
        title: node.name,
        meta: getNodeBreadcrumbSegments(tree, node.id).slice(0, -1).join(' / '),
        group: t('matchingFiles'),
        keywords: [String(node.id)],
      }));
    const toJobItem = (job: SyncJobSummary) => ({
      id: `job-${job.id}`,
      title: `#${job.id}`,
      meta: findTreeNode(tree, job.task_id)?.name || job.platform_job_id || '',
      group: t('matchingJobs'),
      keywords: [String(job.id), `#${job.id}`, job.platform_job_id || ''].filter(Boolean),
    });
    const jobItems = jobs.slice(0, 50).map(toJobItem);
    const remoteItems = remoteJobs
      .filter((job) => !jobs.some((loaded) => loaded.id === job.id))
      .map(toJobItem);
    return [...files, ...jobItems, ...remoteItems];
  }, [jobs, remoteJobs, t, tree]);

  const [customVariableRows, setCustomVariableRows] = useState<VariableRow[]>(
    [],
  );
  const [runtimeParameters, setRuntimeParameters] = useState<
    Record<string, string>
  >({});
  useEffect(() => {
    setRuntimeParameters({});
  }, [editor.id, editor.clusterId]);
  const localConflicts = customVariableRows
    .filter((row) =>
      allVariables.some((v) => v.env && v.key === row.key.trim()),
    )
    .map((row) => row.key.trim());
  const warnLocalConflicts = () => {
    for (const name of localConflicts) {
      toast.warning(t('bundle_local_conflicts', {name}));
    }
  };
  const [customVariableDialogOpen, setCustomVariableDialogOpen] =
    useState(false);
  const [editingCustomVariable, setEditingCustomVariable] =
    useState<VariableRow | null>(null);
  const [logsDialogOpen, setLogsDialogOpen] = useState(false);
  const [logFilterMode, setLogFilterMode] = useState<LogFilterMode>('all');
  const [logRole, setLogRole] = useState<'master' | 'worker'>('master');
  const [logPod, setLogPod] = useState('');
  const [logSearchTerm, setLogSearchTerm] = useState('');
  const [pluginPanelLoading, setPluginPanelLoading] = useState(false);
  const [pluginTemplateLoadingText, setPluginTemplateLoadingText] = useState<
    string | null
  >(null);
  const [pluginTemplatePendingType, setPluginTemplatePendingType] =
    useState<SyncPluginType | null>(null);
  const [pluginFactories, setPluginFactories] = useState<
    Record<'source' | 'transform' | 'sink', SyncPluginFactoryInfo[]>
  >({
    source: [],
    transform: [],
    sink: [],
  });
  const [treeMenu, setTreeMenu] = useState<TreeContextMenuState>({
    open: false,
    x: 0,
    y: 0,
    kind: 'root',
    node: null,
  });
  const [treeDialog, setTreeDialog] = useState<TreeDialogState>({
    open: false,
    action: null,
    targetNode: null,
    name: '',
    targetParentId: null,
  });
  const [globalVariableDialogOpen, setGlobalVariableDialogOpen] =
    useState(false);
  const [editingGlobalVariable, setEditingGlobalVariable] =
    useState<SyncGlobalVariable | null>(null);
  const [curatedSaveDialogOpen, setCuratedSaveDialogOpen] = useState(false);
  const [curatedSaveName, setCuratedSaveName] = useState('');
  const [curatedSaveDescription, setCuratedSaveDescription] = useState('');
  const [curatedSaveSection, setCuratedSaveSection] =
    useState<SyncCuratedSection>('combo');
  const [curatedSaveContent, setCuratedSaveContent] = useState('');
  const [curatedSaving, setCuratedSaving] = useState(false);
  const [curatedRefreshToken, setCuratedRefreshToken] = useState(0);
  const [curatedReplaceDialogOpen, setCuratedReplaceDialogOpen] =
    useState(false);
  const [pendingCuratedInsert, setPendingCuratedInsert] = useState<{
    item: SyncCuratedTemplateView;
    target: {
      taskId?: number;
      content: string;
      clusterId: string;
      switchSeq: number;
      externalContentSeq: number;
    };
  } | null>(null);
  const saveAsCuratedFromSelectionRef = useRef<() => void>(() => {});

  const restoredWorkspaceTabsRef = useRef<PersistedWorkspaceTabs | null>(null);
  const customVariableRowsRef = useRef<VariableRow[]>([]);

  if (
    restoredWorkspaceTabsRef.current === null &&
    typeof window !== 'undefined'
  ) {
    try {
      const raw = window.localStorage.getItem(WORKSPACE_TABS_STORAGE_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as Partial<PersistedWorkspaceTabs>;
        restoredWorkspaceTabsRef.current = {
          openTabIds: Array.isArray(parsed.openTabIds)
            ? parsed.openTabIds
                .map((value) => Number(value))
                .filter((value) => Number.isInteger(value) && value > 0)
            : [],
          activeTabId:
            typeof parsed.activeTabId === 'number' &&
            Number.isInteger(parsed.activeTabId) &&
            parsed.activeTabId > 0
              ? parsed.activeTabId
              : null,
        };
      } else {
        restoredWorkspaceTabsRef.current = {openTabIds: [], activeTabId: null};
      }
    } catch {
      restoredWorkspaceTabsRef.current = {openTabIds: [], activeTabId: null};
    }
  }

  const filteredTree = useMemo(
    () => filterTree(tree, keyword, treeFilterScope, currentUser?.id, treeCluster),
    [tree, keyword, treeFilterScope, currentUser?.id, treeCluster],
  );
  const detectedVariables = useMemo(
    () => detectVariables(editor.content),
    [editor.content],
  );
  const previewJob = useMemo(
    () => jobs.find((job) => job.run_type === 'preview') || null,
    [jobs],
  );
  const preferredRecoverSource = useMemo(
    () =>
      jobs.find(
        (job) =>
          (job.run_type === 'run' ||
            job.run_type === 'recover' ||
            job.run_type === 'schedule') &&
          job.source !== 'external' &&
          job.can_recover !== false &&
          canRecoverFromJob(job),
      ),
    [jobs],
  );
  const {
    query: jobTableQuery,
    patchQuery: patchJobTableQuery,
    resetQuery: resetJobTableQuery,
  } = useJobTableQuery();
  const jobTableList = useJobList({
    scope: {kind: 'task', taskId: selectedNodeId ?? 0},
    query: jobTableQuery,
    pageSize: STUDIO_JOB_PAGE_SIZE,
    pollMs: STUDIO_JOB_POLL_MS,
    activePollMs: STUDIO_JOB_ACTIVE_POLL_MS,
    refreshKey: jobTableRefreshKey,
    pinnedJobId: pinnedJobId ?? undefined,
    overlay: jobs,
    enabled: selectedNodeId !== null,
  });
  const jobTableSparklines = useJobSparklines(
    jobTableList.items,
    jobTableList.updatedAt,
  );
  const tJob = useTranslations('jobTable');
  const jobTablePageIds = useMemo(
    () => jobTableList.items.map((job) => job.id),
    [jobTableList.items],
  );
  const {ids: jobTableSelection, setIds: setJobTableSelection} =
    usePagedSelection(jobTablePageIds);
  const jobBulk = useJobBulkActions(jobTableList.reload);
  const [pendingJobAction, setPendingJobAction] =
    useState<PendingJobAction | null>(null);
  const [pendingJobDelete, setPendingJobDelete] = useState<
    SyncJobSummary[] | null
  >(null);
  const [pendingJobForceStop, setPendingJobForceStop] = useState<
    SyncJobSummary[] | null
  >(null);
  const [jobTableSeenJobs, setJobTableSeenJobs] = useState<
    Map<number, SyncJobSummary>
  >(() => new Map());
  useEffect(() => {
    setJobTableSelection(new Set());
    setJobTableSeenJobs(new Map());
    setPendingJobAction(null);
  }, [selectedNodeId, setJobTableSelection]);
  useEffect(() => {
    if (jobTableList.items.length === 0) {
      return;
    }
    setJobTableSeenJobs((prev) => {
      const next = new Map(prev);
      jobTableList.items.forEach((job) => next.set(job.id, job));
      return next;
    });
  }, [jobTableList.items]);

  const knownJobs = useMemo(
    () => mergeKnownJobs(jobs, jobTableList.items, retainedJobs),
    [jobs, jobTableList.items, retainedJobs],
  );
  const retainJob = useCallback((job: SyncJobSummary | null) => {
    if (!job) {
      return;
    }
    setRetainedJobs((prev) => {
      const next = new Map(prev);
      next.set(job.id, job);
      return next;
    });
  }, []);
  const selectedJob = useMemo(
    () =>
      (selectedJobId === null ? null : (knownJobs.get(selectedJobId) ?? null)) ??
      jobs[0] ??
      null,
    [knownJobs, jobs, selectedJobId],
  );
  const detailJobRow = useMemo(
    () =>
      detailJobId === null ? null : (knownJobs.get(detailJobId) ?? null),
    [knownJobs, detailJobId],
  );
  const detailJob = useJobDetail({
    job: detailJobRow,
    enabled: detailJobId !== null,
    activePollMs: 3000,
  });
  const logsVisible = bottomConsoleTab === 'logs' || (detailJob !== null && detailTab === 'logs');
  const checkpointVisible =
    bottomConsoleTab === 'checkpoint' || (detailJob !== null && detailTab === 'checkpoint');

  const isSelectedK8sAppJob =
    ((selectedJob?.submit_spec ?? {}) as Record<string, unknown>)[
      'execution_backend'
    ] === 'kubernetes_application';
  useEffect(() => {
    setLogRole('master');
    setLogPod('');
  }, [selectedJobId]);
  const {
    result: jobLogs,
    loading: logsLoading,
    tailLines: jobLogsTailLines,
    hasMoreLogs: jobLogsHasMore,
    loadingEarlier: jobLogsLoadingEarlier,
    loadEarlierLogs: loadEarlierJobLogs,
    setTailLinesWindow: setJobLogsTailLines,
  } = useJobLogs({
    jobId: selectedJobId,
    enabled: logsVisible,
    keyword: logSearchTerm,
    level: logFilterMode,
    role: isSelectedK8sAppJob ? logRole : undefined,
    pod: isSelectedK8sAppJob && logPod ? logPod : undefined,
  });
  const {
    result: expandedJobLogs,
    loading: expandedLogsLoading,
    tailLines: expandedLogsTailLines,
    hasMoreLogs: expandedLogsHasMore,
    loadingEarlier: expandedLogsLoadingEarlier,
    loadEarlierLogs: loadEarlierExpandedLogs,
    setTailLinesWindow: setExpandedJobLogsTailLines,
  } = useJobLogs({
    jobId: selectedJobId,
    enabled: logsDialogOpen,
    keyword: logSearchTerm,
    level: logFilterMode,
    role: isSelectedK8sAppJob ? logRole : undefined,
    pod: isSelectedK8sAppJob && logPod ? logPod : undefined,
    expanded: true,
  });
  const {
    snapshot: checkpointSnapshot,
    loading: checkpointLoading,
    files: checkpointFiles,
    filesLoading: checkpointFilesLoading,
    reload: reloadCheckpoint,
  } = useJobCheckpoint({job: selectedJob, enabled: checkpointVisible});

  const openJobDetail = useCallback((job: SyncJobSummary, tab: JobDetailTab = 'topology') => {
    retainJob(job);
    setSelectedJobId(job.id);
    setDetailJobId(job.id);
    setDetailTab(tab);
  }, [retainJob]);
  const previewDatasets = useMemo(
    () =>
      previewSnapshot
        ? previewSnapshot.tables.map((table) => ({
            name: table.table_path,
            columns: table.columns,
            rows:
              table.table_path === previewSnapshot.selected_table?.table_path
                ? previewSnapshot.selected_table.rows || []
                : [],
            total: table.row_count,
            schema_change_count: table.schema_change_count || 0,
            schema_mismatch_count: table.schema_mismatch_count || 0,
            schema_changes:
              table.schema_changes ||
              (table.table_path === previewSnapshot.selected_table?.table_path
                ? previewSnapshot.selected_table.schema_changes || []
                : []),
            page: 1,
            page_size: Math.max(
              previewSnapshot.selected_table?.rows?.length || 0,
              1,
            ),
          }))
        : [],
    [previewSnapshot],
  );
  const selectedPreviewDataset = useMemo(() => {
    if (previewDatasets.length === 0) {
      return null;
    }
    return (
      previewDatasets.find((dataset) => dataset.name === previewDatasetName) ||
      previewDatasets[0]
    );
  }, [previewDatasetName, previewDatasets]);
  const activeJobs = useMemo(
    () =>
      jobs.filter((job) => job.task_id === editor.id && isForceStoppable(job)),
    [jobs, editor.id],
  );
  const activeJob = activeJobs.find((job) => job.cancel_overdue) ?? activeJobs[0];
  const isMountedRef = useRef(true);
  const currentTask = useRef(editor.id);
  const currentEditorContentRef = useRef(editor.content);
  const taskSwitchSeqRef = useRef(0);
  const externalContentSeqRef = useRef(0);
  const curatedWrittenContentsRef = useRef<Set<string>>(new Set());
  const curatedInsertQueueRef = useRef<Promise<void>>(Promise.resolve());
  const pendingCuratedResolversRef = useRef<Set<(applied: boolean) => void>>(
    new Set(),
  );
  const pendingCuratedCommitsRef = useRef<
    Map<(applied: boolean) => void, (committedEditor: EditorState) => void>
  >(new Map());
  const activeCuratedToastsRef = useRef<Set<ReturnType<typeof toast.loading>>>(
    new Set(),
  );
  useEffect(() => {
    const taskChanged = currentTask.current !== editor.id;
    if (taskChanged) {
      taskSwitchSeqRef.current += 1;
      curatedWrittenContentsRef.current.clear();
    }
    const prevContent = currentEditorContentRef.current || '';
    const nextContent = editor.content || '';
    if (prevContent !== nextContent) {
      if (curatedWrittenContentsRef.current.has(nextContent)) {
        curatedWrittenContentsRef.current.delete(nextContent);
      } else {
        externalContentSeqRef.current += 1;
      }
    }
    currentTask.current = editor.id;
    currentEditorContentRef.current = editor.content;
    currentClusterIdRef.current = editor.clusterId;
  }, [editor.id, editor.content, editor.clusterId]);

  useEffect(() => {
    if (!isMountedRef.current || pendingCuratedCommitsRef.current.size === 0) {
      return;
    }
    const commits = Array.from(pendingCuratedCommitsRef.current.values());
    pendingCuratedCommitsRef.current.clear();
    commits.forEach((run) => run(editor));
  }, [editor]);

  useEffect(() => {
    isMountedRef.current = true;
    const pending = pendingCuratedResolversRef.current;
    const commits = pendingCuratedCommitsRef.current;
    const activeToasts = activeCuratedToastsRef.current;
    return () => {
      isMountedRef.current = false;
      commits.clear();
      activeToasts.forEach((id) => toast.dismiss(id));
      activeToasts.clear();
      pending.forEach((resolve) => resolve(false));
      pending.clear();
    };
  }, []);
  const hasActivePreview = activeJobs.some((job) => job.run_type === 'preview');
  const hasActiveRun = activeJobs.some(
    (job) =>
      job.run_type === 'run' ||
      job.run_type === 'recover' ||
      job.run_type === 'schedule',
  );
  const retainedPollJobIds = useMemo(
    () => retainedActiveJobIds(knownJobs, jobs, [selectedJobId, detailJobId]),
    [knownJobs, jobs, selectedJobId, detailJobId],
  );
  const jobTableActor = useMemo<JobActorContext>(
    () => ({
      isAdmin: currentUser?.is_admin ?? false,
      isOwner: editor.isOwner ?? true,
      canRun: editor.canRun ?? true,
      currentUserId: currentUser?.id,
      disableRecover: hasActiveRun || hasActivePreview || actionPending !== null,
    }),
    [
      currentUser?.is_admin,
      currentUser?.id,
      editor.isOwner,
      editor.canRun,
      hasActiveRun,
      hasActivePreview,
      actionPending,
    ],
  );
  const confirmJobDelete = () => {
    const targets = pendingJobDelete;
    setPendingJobDelete(null);
    if (!targets || targets.length === 0) {
      return;
    }
    void jobBulk.run('delete', targets).then((outcome) => {
      const deleted = new Set(outcome.deletedIds ?? []);
      if (deleted.size > 0) {
        setJobs((prev) => prev.filter((job) => !deleted.has(job.id)));
        setRetainedJobs((prev) => {
          const next = new Map(prev);
          deleted.forEach((id) => next.delete(id));
          return next;
        });
        setSelectedJobId((prev) => (prev !== null && deleted.has(prev) ? null : prev));
        setPinnedJobId((prev) => (prev !== null && deleted.has(prev) ? null : prev));
        setDetailJobId((prev) => (prev !== null && deleted.has(prev) ? null : prev));
      }
      setJobTableSelection(new Set());
      if (targets.length === 1) {
        const id = targets[0].id;
        if (deleted.has(id)) {
          toast.success(tJob('action.deleteOk', {id}));
        } else if (outcome.failures.length > 0) {
          toast.error(outcome.failures[0].message);
        } else {
          toast.warning(tJob('action.deleteSkipped', {id}));
        }
        jobBulk.clearResult();
      }
    });
  };
  const confirmJobForceStop = async () => {
    const targets = pendingJobForceStop;
    setPendingJobForceStop(null);
    if (!targets || targets.length === 0) {
      return;
    }
    if (!(await production.confirmJobs('forceStop', targets))) {
      return;
    }
    targets.forEach(retainJob);
    void jobBulk.run('forceStop', targets).then((outcome) => {
      for (const job of outcome.stopped ?? []) {
        retainJob(job);
        setJobs((prev) => prev.map((row) => row.id === job.id ? job : row));
      }
      if (currentTask.current === editor.id) {
        void loadJobs(editor.id || null);
      }
      setJobTableSelection(new Set());
      if (targets.length === 1) {
        if (outcome.ok > 0) {
          toast.success(tJob('action.forceStopOk', {id: targets[0].id}));
        } else if (outcome.failures.length > 0) {
          toast.error(outcome.failures[0].message);
        }
        jobBulk.clearResult();
      }
    });
  };
  const jobTableSelectedJobs = [...jobTableSelection]
    .map((id) => knownJobs.get(id) ?? jobTableSeenJobs.get(id))
    .filter((job): job is SyncJobSummary => job != null);
  const handleJobTableAction = (action: JobRowAction, job: SyncJobSummary) => {
    if (action === 'delete') {
      setPendingJobDelete([job]);
      return;
    }
    if (action === 'forceStop') {
      setPendingJobForceStop([job]);
      return;
    }
    if (action === 'recover') {
      setPendingJobAction({scope: 'single', action, job});
      return;
    }
    setPendingJobAction({scope: 'single', action, jobId: job.id, row: job});
  };
  const dagNodes = useMemo(
    () => (Array.isArray(dagResult?.nodes) ? dagResult?.nodes : []),
    [dagResult],
  );
  const dagEdges = useMemo(
    () => (Array.isArray(dagResult?.edges) ? dagResult?.edges : []),
    [dagResult],
  );
  const dagWarnings = useMemo(
    () => (Array.isArray(dagResult?.warnings) ? dagResult.warnings : []),
    [dagResult],
  );
  const dagWebUIJob = dagResult?.webui_job ?? null;
  const monacoTheme = resolvedTheme === 'light' ? 'vs' : 'vs-dark';
  const executionMode = useMemo(
    () => getExecutionMode(editor.definition),
    [editor.definition],
  );
  const currentCluster = useMemo(
    () => clusters.find((c) => c.id === Number(editor.clusterId)) || null,
    [clusters, editor.clusterId],
  );
  const clusterOptions = useMemo(
    () => [
      {value: '0', label: t('unassignedCluster')},
      ...clusters.map((cluster) => ({
        value: String(cluster.id),
        label: `${cluster.name} · ${t(environmentLabelKey(cluster.environment))}`,
      })),
    ],
    [clusters, t],
  );
  const suggestionEnv = useRef('');
  useEffect(() => {
    suggestionEnv.current = clusterEnvironment(currentCluster);
  }, [currentCluster]);
  const needsPublish =
    isCurrentDirty ||
    !!editor.unpublishedChanges ||
    editor.status !== 'published' ||
    !editor.currentVersion;
  const productionBlocked = isProduction(currentCluster) && needsPublish;
  const isRunEditorCurrent = useStableCallback(
    (snapshot: EditorState) => !loading && editor === snapshot,
  );
  const currentClusterCaps = useMemo(
    () => getClusterCapabilitiesFromCluster(currentCluster),
    [currentCluster],
  );
  const previewUnsupportedByCluster =
    executionMode === 'cluster' &&
    Boolean(currentCluster) &&
    !currentClusterCaps.supportsPreview;
  const fileCount = useMemo(
    () =>
      flattenTree(filteredTree).filter((node) => node.node_type === 'file').length,
    [filteredTree],
  );
  const moveTargetOptions = useMemo(
    () => listMoveTargets(tree, treeDialog.targetNode, t('rootFolder')),
    [tree, treeDialog.targetNode],
  );

  useEffect(() => {
    customVariableRowsRef.current = customVariableRows;
  }, [customVariableRows]);

  useEffect(() => {
    editorDraftsRef.current = editorDrafts;
  }, [editorDrafts]);

  useEffect(() => {
    currentClusterIdRef.current = editor.clusterId;
  }, [editor.clusterId]);

  useEffect(() => {
    if (draftSaveStatus !== 'saved') {
      return;
    }
    const timer = window.setTimeout(() => {
      setDraftSaveStatus((prev) => (prev === 'saved' ? 'idle' : prev));
    }, 2500);
    return () => window.clearTimeout(timer);
  }, [draftSaveStatus]);

  const markEditorDraft = useCallback(
    (
      taskId: number,
      nextEditor: EditorState,
      nextRows: VariableRow[],
      dirty: boolean,
    ) => {
      setEditorDrafts((current) => {
        const existing = current[taskId];
        const baselineEditor = dirty
          ? existing?.baselineEditor || nextEditor
          : nextEditor;
        const baselineRows = dirty
          ? existing?.baselineCustomVariableRows || nextRows
          : nextRows;
        const computedDirty = dirty
          ? isEditorDraftDirty(
              nextEditor,
              nextRows,
              baselineEditor,
              baselineRows,
            )
          : false;
        return {
          ...current,
          [taskId]: {
            editor: nextEditor,
            customVariableRows: nextRows,
            dirty: computedDirty,
            baselineEditor,
            baselineCustomVariableRows: baselineRows,
          },
        };
      });
    },
    [],
  );

  const applyDraftOrLoadedState = useCallback(
    (
      taskId: number,
      fallbackEditor: EditorState,
      fallbackRows: VariableRow[],
      source: 'tree' | 'task',
    ) => {
      const draft = editorDraftsRef.current[taskId];
      if (draft && (source === 'tree' || draft.dirty)) {
        setEditor(draft.editor);
        setCustomVariableRows(draft.customVariableRows);
        return true;
      }
      setEditor(fallbackEditor);
      setCustomVariableRows(fallbackRows);
      return false;
    },
    [],
  );

  const syncOpenTabs = useCallback((task: Pick<SyncTask, 'id' | 'name'>) => {
    setOpenTabs((current) => {
      const next = current.filter((tab) => tab.id !== task.id);
      return [...next, {id: task.id, name: task.name || `#${task.id}`}];
    });
  }, []);

  const loadWorkspace = useCallback(
    async (preferredFileId?: number | null) => {
      setLoading(true);
      try {
        const [clusterData, treeData] = await Promise.all([
          services.cluster.getClusters({current: 1, size: 100}),
          services.sync.getTree(),
        ]);
        const items = treeData.items || [];
        const loadedClusters = (clusterData.clusters || []).filter(
          (c) => !isEphemeralAppCluster(c),
        );
        setClusters(loadedClusters);
        setTree(items);

        const allFiles = flattenTree(items).filter(
          (node) => node.node_type === 'file',
        );
        const restoredTabs = (
          restoredWorkspaceTabsRef.current?.openTabIds || []
        )
          .map((id) => allFiles.find((node) => node.id === id))
          .filter((node): node is SyncTaskTreeNode => Boolean(node))
          .map((node) => ({id: node.id, name: node.name || `#${node.id}`}));
        const restoredActiveId =
          restoredWorkspaceTabsRef.current?.activeTabId ?? null;
        const nextSelected =
          preferredFileId &&
          allFiles.find((node) => node.id === preferredFileId)?.id
            ? preferredFileId
            : restoredActiveId &&
                allFiles.find((node) => node.id === restoredActiveId)?.id
              ? restoredActiveId
              : null;
        const pendingLink = deepLinkRef.current;
        if (pendingLink && pendingLink.taskId === preferredFileId && nextSelected !== preferredFileId) {
          deepLinkRef.current = null;
          toast.warning(tAlert('deepLinkTaskNotFound', {id: pendingLink.taskId}));
        }

        setOpenTabs(restoredTabs);
        setSelectedNodeId(nextSelected);
        if (nextSelected && nextSelected !== currentTask.current) {
          setSelectedTreeNodeId(nextSelected);
        }
        if (nextSelected) {
          const treeTask =
            allFiles.find((node) => node.id === nextSelected) || null;
          applyDraftOrLoadedState(
            nextSelected,
            extractEditorStateFromTreeNode(treeTask),
            extractVariableRowsFromDefinition(treeTask?.definition || {}),
            'tree',
          );
          setJobs([]);
          setSelectedJobId(null);
          if (treeTask) {
            syncOpenTabs(treeTask);
          }
          const task = await services.sync.getTask(nextSelected);
          setTaskTimeoutDefaults(task.timeout_defaults ?? null);
          const loadedEditor = extractEditorState(task);
          const loadedRows = extractVariableRowsFromDefinition(
            task.definition || {},
          );
          const usedDraft = applyDraftOrLoadedState(
            nextSelected,
            loadedEditor,
            loadedRows,
            'task',
          );
          if (!usedDraft) {
            markEditorDraft(nextSelected, loadedEditor, loadedRows, false);
          }
          syncOpenTabs(task);
        } else {
          setEditor(EMPTY_EDITOR);
          setCustomVariableRows(extractVariableRowsFromDefinition({}));
        }
      } catch (error) {
        toast.error(
          error instanceof Error ? error.message : t('loadStudioFailed'),
        );
      } finally {
        setLoading(false);
      }
    },
    [applyDraftOrLoadedState, markEditorDraft, syncOpenTabs, t, tAlert],
  );

  const loadPluginPanelData = useCallback(
    async (clusterId: number) => {
      const clusterKey = String(clusterId);
      setPluginPanelLoading(true);
      try {
        const fetchRuntime = (pluginType: SyncPluginType) => {
          const cacheKey = `${clusterKey}:${pluginType}`;
          if (pluginListCacheRef.current[cacheKey]) {
            return Promise.resolve(pluginListCacheRef.current[cacheKey]);
          }
          return services.sync
            .listPluginFactories({
              cluster_id: clusterId,
              plugin_type: pluginType,
            })
            .then((result) => {
              const items = result.plugins || [];
              pluginListCacheRef.current[cacheKey] = items;
              return items;
            });
        };
        const [sourceItems, transformItems, sinkItems] = await Promise.all([
          fetchRuntime('source'),
          fetchRuntime('transform'),
          fetchRuntime('sink'),
        ]);
        void loadPluginEnumCatalogRef.current(clusterId).catch((error) => {
          console.warn(
            '[sync] plugin enum preload skipped',
            error instanceof Error ? error.message : error,
          );
        });
        setPluginFactories({
          source: sourceItems || [],
          transform: transformItems || [],
          sink: sinkItems || [],
        });
      } catch (error) {
        toast.error(
          error instanceof Error
            ? error.message
            : t('loadPluginTemplatesFailed'),
        );
        setPluginFactories({source: [], transform: [], sink: []});
      } finally {
        setPluginPanelLoading(false);
      }
    },
    [t],
  );

  useEffect(() => {
    if (executionMode !== 'cluster' || !editor.clusterId) {
      setPluginFactories({source: [], transform: [], sink: []});
      return;
    }
    void loadPluginPanelData(Number(editor.clusterId));
  }, [editor.clusterId, executionMode, loadPluginPanelData]);

  const sourceTemplateItems = useMemo(
    () => buildTemplatePluginItems(pluginFactories.source),
    [pluginFactories.source],
  );
  const sinkTemplateItems = useMemo(
    () => buildTemplatePluginItems(pluginFactories.sink),
    [pluginFactories.sink],
  );
  const transformTemplateItems = useMemo(
    () =>
      (pluginFactories.transform || [])
        .map((item) => ({
          value: item.factory_identifier,
          label: item.factory_identifier,
          origin: item.origin,
        }))
        .sort((left, right) => left.label.localeCompare(right.label)),
    [pluginFactories.transform],
  );

  const ensurePluginSchema = useCallback(
    async (pluginType: SyncPluginType, factoryIdentifier: string) => {
      if (!editor.clusterId) {
        return {};
      }
      const cacheKey = `${editor.clusterId}:${pluginType}:${factoryIdentifier}`;
      if (pluginSchemaCacheRef.current[cacheKey]) {
        return pluginSchemaCacheRef.current[cacheKey];
      }
      const result = await services.sync.getPluginOptions({
        cluster_id: Number(editor.clusterId),
        plugin_type: pluginType,
        factory_identifier: factoryIdentifier,
        include_supplement: true,
      });
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- 插件选项为动态 schema JSON / dynamic schema JSON
      const mapped: Record<string, any> = Object.fromEntries(
        (result.options || []).map((item) => [item.key, item]),
      );
      mapped.__schema_meta__ = {
        value_constraints: result.value_constraints || [],
        condition_rules: result.condition_rules || [],
      };
      pluginSchemaCacheRef.current[cacheKey] = mapped;
      return mapped;
    },
    [editor.clusterId],
  );

  useEffect(() => {
    ensurePluginSchemaRef.current = ensurePluginSchema;
  }, [ensurePluginSchema]);

  const loadPluginEnumCatalog = useCallback(async (clusterId: number) => {
    const cacheKey = String(clusterId);
    if (enumCatalogCacheRef.current[cacheKey]) {
      return enumCatalogCacheRef.current[cacheKey];
    }
    const result = await services.sync.listPluginEnumCatalog({
      cluster_id: clusterId,
      include_supplement: true,
    });
    const mapped: PluginEnumCatalogMap = {};
    for (const plugin of result.plugins || []) {
      const pluginType = plugin.plugin_type;
      if (!mapped[pluginType]) {
        mapped[pluginType] = {};
      }
      mapped[pluginType]![plugin.factory_identifier] = Object.fromEntries(
        (plugin.options || []).map((item) => [item.key, item]),
      );
    }
    if ((result.env_options || []).length > 0) {
      mapped.env = {
        __env__: Object.fromEntries(
          (result.env_options || []).map((item) => [item.key, item]),
        ),
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- env 选项动态键控 / dynamic env options shape
      } as any;
    }
    enumCatalogCacheRef.current[cacheKey] = mapped;
    return mapped;
  }, []);

  useEffect(() => {
    loadPluginEnumCatalogRef.current = loadPluginEnumCatalog;
  }, [loadPluginEnumCatalog]);

  const loadJobs = useCallback(async (taskId: number | null) => {
    if (!taskId) {
      setJobs([]);
      setSelectedJobId(null);
      setPinnedJobId(null);
      setJobTableRefreshKey((key) => key + 1);
      return;
    }
    try {
      const data = await services.sync.listJobs({
        current: 1,
        size: 50,
        task_id: taskId,
      });
      let items = data.items || [];
      const link = deepLinkRef.current;
      let deepLinkedJobId: number | null = null;
      if (link && link.taskId === taskId) {
        deepLinkRef.current = null;
        setBottomConsoleTab('jobs');
        if (link.jobId) {
          let linkedJob = items.find((item) => item.id === link.jobId) ?? null;
          if (!linkedJob) {
            const job = await services.sync.getJob(link.jobId).catch(() => null);
            if (job && job.task_id === taskId) {
              items = [job, ...items];
              linkedJob = job;
            }
          }
          if (linkedJob) {
            deepLinkedJobId = link.jobId;
            retainJob(linkedJob);
          } else {
            toast.warning(tAlert('deepLinkJobNotFound', {id: link.jobId}));
          }
        }
        setPinnedJobId(deepLinkedJobId);
      }
      setJobs(items);
      setJobTableRefreshKey((key) => key + 1);
      if (deepLinkedJobId) {
        setDetailJobId(deepLinkedJobId);
        setDetailTab('topology');
      }
      setSelectedJobId((prev) => {
        if (deepLinkedJobId) {
          return deepLinkedJobId;
        }
        if (prev && items.some((item) => item.id === prev)) {
          return prev;
        }
        return items[0]?.id || null;
      });
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('loadRunsFailed'));
    }
  }, [t, tAlert, retainJob]);

  const loadPreviewSnapshot = useCallback(
    async (jobId: number | null, tablePath?: string, silent = false) => {
      if (!jobId) {
        setPreviewSnapshot(null);
        return;
      }
      if (!silent) {
        setPreviewSnapshotLoading(true);
      }
      try {
        const snapshot = await services.sync.getPreviewSnapshot(jobId, {
          table_path: tablePath || undefined,
        });
        setPreviewSnapshot(snapshot);
      } catch (error) {
        if (!silent) {
          console.warn(
            error instanceof Error ? error.message : t('noPreviewDataFallback'),
          );
        }
      } finally {
        if (!silent) {
          setPreviewSnapshotLoading(false);
        }
      }
    },
    [t],
  );

  const handleInspectCheckpointFile = useCallback(
    async (path: string) => {
      const clusterId = getSyncJobClusterId(selectedJob);
      if (!clusterId || !path || !selectedJob) {
        toast.error(t('checkpointInspectUnavailable'));
        return;
      }
      setCheckpointInspectDialogLoading(path);
      try {
        const fullJob = await services.sync.getJob(selectedJob.id);
        const jobConfig = buildCheckpointInspectJobConfig(
          fullJob,
          editor,
          customVariableRows,
        );
        const result =
          await services.cluster.inspectCheckpointRuntimeStorageSafe(
            clusterId,
            {
              path,
              job_config: jobConfig,
            },
          );
        if (!result.success || !result.data) {
          toast.error(result.error || t('checkpointInspectFailed'));
          return;
        }
        setCheckpointInspectDialogResult(result.data);
        setCheckpointInspectDialogOpen(true);
      } catch (error) {
        toast.error(
          error instanceof Error ? error.message : t('checkpointInspectFailed'),
        );
      } finally {
        setCheckpointInspectDialogLoading(null);
      }
    },
    [customVariableRows, editor, selectedJob, t],
  );

  const loadVersions = useCallback(
    async (taskId: number | null) => {
      if (!taskId) {
        setVersions([]);
        setVersionTotal(0);
        return;
      }
      try {
        const data = await services.sync.listVersions(taskId, {
          current: versionPage,
          size: 10,
        });
        setVersions(data.items || []);
        setVersionTotal(data.total || 0);
      } catch (error) {
        toast.error(
          error instanceof Error ? error.message : t('loadVersionsFailed'),
        );
      }
    },
    [versionPage],
  );

  const loadGlobalVariables = useCallback(async () => {
    const request = ++variableLoadId.current;
    try {
      const rows: SyncGlobalVariable[] = [];
      for (let current = 1; ; current++) {
        const data = await services.sync.listGlobalVariables({
          current,
          size: 1000,
        });
        if (request !== variableLoadId.current) {
          return;
        }
        rows.push(...(data.items ?? []));
        if (!data.items?.length || rows.length >= data.total || !data.total) {
          break;
        }
      }
      setGlobalVariables(rows);
      allGlobalVariablesRef.current = rows;
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('loadGlobalVariablesFailed'),
      );
    }
  }, [t]);

  const workspaceBootedRef = useRef(false);
  useEffect(() => {
    if (workspaceBootedRef.current) {
      return;
    }
    workspaceBootedRef.current = true;
    void loadWorkspace(deepLinkRef.current?.taskId ?? null);
  }, [loadWorkspace]);

  useEffect(() => {
    void loadGlobalVariables();
  }, [loadGlobalVariables]);

  useEffect(() => {
    const folderIds = new Set(collectFolderIds(tree));
    setExpandedFolderIds((current) =>
      current.filter((id) => folderIds.has(id)),
    );
  }, [tree]);

  useEffect(() => {
    if (typeof window === 'undefined') {
      return;
    }
    const payload: PersistedWorkspaceTabs = {
      openTabIds: openTabs.map((tab) => tab.id),
      activeTabId: selectedNodeId,
    };
    window.localStorage.setItem(
      WORKSPACE_TABS_STORAGE_KEY,
      JSON.stringify(payload),
    );
  }, [openTabs, selectedNodeId]);

  useEffect(() => {
    if (!editor.id) {
      return;
    }
    setOpenTabs((current) =>
      current.map((tab) =>
        tab.id === editor.id
          ? {id: tab.id, name: editor.name || tab.name}
          : tab,
      ),
    );
  }, [editor.id, editor.name]);

  useEffect(() => {
    if (selectedNodeId) {
      void loadJobs(selectedNodeId);
      void loadVersions(selectedNodeId);
    } else {
      setVersions([]);
      setVersionTotal(0);
    }
  }, [selectedNodeId, loadJobs, loadVersions]);

  useEffect(() => {
    setVersionPage(1);
  }, [selectedNodeId]);

  useEffect(() => {
    resetJobTableQuery();
    setPinnedJobId(null);
    setRetainedJobs(new Map());
    setDetailJobId(null);
  }, [selectedNodeId, resetJobTableQuery]);

  useEffect(() => {
    if (previewDatasets.length === 0) {
      setPreviewDatasetName('');
      return;
    }
    if (
      !previewDatasets.some((dataset) => dataset.name === previewDatasetName)
    ) {
      setPreviewDatasetName(previewDatasets[0]?.name || '');
    }
  }, [previewDatasetName, previewDatasets]);

  useEffect(() => {
    if (!previewJob) {
      setPreviewSnapshot(null);
      return;
    }
    void loadPreviewSnapshot(previewJob.id, previewDatasetName || undefined);
  }, [previewJob?.id, previewDatasetName, loadPreviewSnapshot]);

  useEffect(() => {
    const rows = toVariableRows(
      editor.definition?.custom_variables,
      editor.definition?.custom_variable_types,
    );
    setCustomVariableRows(rows);
  }, [selectedNodeId, editor.currentVersion]);

  useEffect(() => {
    setPreviewSnapshot(null);
  }, [selectedJobId, logFilterMode, logSearchTerm]);

  useEffect(() => {
    if (activeJobs.length === 0 && retainedPollJobIds.length === 0) {
      return;
    }
    const timer = window.setInterval(() => {
      if (activeJobsPollInFlightRef.current) {
        return;
      }
      activeJobsPollInFlightRef.current = true;
      void (async () => {
        try {
          const pollIds = new Set<number>([
            ...activeJobs.map((job) => job.id),
            ...retainedPollJobIds,
          ]);
          const refreshed = await Promise.all(
            [...pollIds].map((id) => services.sync.getJob(id)),
          );
          const freshById = new Map(refreshed.map((job) => [job.id, job]));
          setJobs((current) =>
            current.map((job) => freshById.get(job.id) || job),
          );
          const hasNewlyTerminal = refreshed.some(
            (job) => !isForceStoppable(job),
          );
          setRetainedJobs((prev) => {
            let changed = false;
            const next = new Map(prev);
            for (const job of refreshed) {
              if (prev.has(job.id) || retainedPollJobIds.includes(job.id)) {
                next.set(job.id, job);
                changed = true;
              }
            }
            return changed ? next : prev;
          });
          if (hasNewlyTerminal) {
            setJobTableRefreshKey((key) => key + 1);
          }
        } catch {
        } finally {
          activeJobsPollInFlightRef.current = false;
        }
      })();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [activeJobs, retainedPollJobIds]);

  useEffect(() => {
    if (
      !previewJob ||
      (previewJob.status !== 'pending' && previewJob.status !== 'running')
    ) {
      return;
    }
    const timer = window.setInterval(() => {
      void loadPreviewSnapshot(
        previewJob.id,
        previewDatasetName || undefined,
        true,
      );
    }, 1500);
    return () => window.clearInterval(timer);
  }, [
    previewDatasetName,
    previewJob?.id,
    previewJob?.status,
    loadPreviewSnapshot,
  ]);

  useEffect(() => {
    if (!treeMenu.open) {
      return;
    }
    const handleClose = () => {
      setTreeMenu((prev) => ({...prev, open: false}));
    };
    window.addEventListener('click', handleClose);
    window.addEventListener('scroll', handleClose, true);
    return () => {
      window.removeEventListener('click', handleClose);
      window.removeEventListener('scroll', handleClose, true);
    };
  }, [treeMenu.open]);

  const updateEditor = <K extends keyof EditorState>(
    key: K,
    value: EditorState[K],
  ) => {
    if (
      key === 'content' &&
      String(value || '') !== (currentEditorContentRef.current || '')
    ) {
      externalContentSeqRef.current += 1;
    }
    if (key === 'clusterId') {
      currentClusterIdRef.current = String(value || '');
    }
    setEditor((prev) => {
      const next = {...prev, [key]: value};
      if (next.id) {
        markEditorDraft(next.id, next, customVariableRowsRef.current, true);
      }
      return next;
    });
  };

  const insertPluginTemplate = useCallback(
    async (pluginType: SyncPluginType, factoryIdentifier: string) => {
      if (!editor.clusterId) {
        toast.error(t('selectClusterFirst'));
        return;
      }
      const clusterId = Number(editor.clusterId);
      const cacheKey = `${clusterId}:${pluginType}:${factoryIdentifier}`;
      setPluginTemplatePendingType(pluginType);
      setPluginTemplateLoadingText(factoryIdentifier);
      const loadingToastId = toast.loading(
        t('generatingPluginTemplate', {plugin: factoryIdentifier}),
      );
      try {
        await ensurePluginSchema(pluginType, factoryIdentifier);
        const template =
          templateCacheRef.current[cacheKey] ||
          (
            await services.sync.renderPluginTemplate({
              cluster_id: clusterId,
              plugin_type: pluginType,
              factory_identifier: factoryIdentifier,
              include_comments: false,
              include_advanced: false,
              include_supplement: true,
            })
          ).template;
        templateCacheRef.current[cacheKey] = template;
        setEditor((prev) => {
          const existing = prev.content || '';
          const inserted = buildInsertedTemplateContent(
            existing,
            pluginType,
            template,
          );
          pendingTemplateSelectionRef.current = {
            startOffset: inserted.startOffset,
            endOffset: inserted.endOffset,
          };
          const nextEditor = {...prev, content: inserted.nextContent};
          if (nextEditor.id) {
            markEditorDraft(
              nextEditor.id,
              nextEditor,
              customVariableRowsRef.current,
              true,
            );
          }
          return nextEditor;
        });
        toast.dismiss(loadingToastId);
      } catch (error) {
        toast.dismiss(loadingToastId);
        toast.error(
          error instanceof Error
            ? error.message
            : t('insertPluginTemplateFailed'),
        );
      } finally {
        setPluginTemplatePendingType(null);
        setPluginTemplateLoadingText(null);
      }
    },
    [editor.clusterId, ensurePluginSchema, markEditorDraft, t],
  );

  const performInsertCuratedTemplate = useCallback(
    (
      item: SyncCuratedTemplateView,
      target: {
        taskId?: number;
        content: string;
        clusterId: string;
        switchSeq: number;
        externalContentSeq: number;
      },
    ) => {
      const section = (item.section || 'combo') as SyncCuratedSection;
      const isTargetCurrent = (
        state: Pick<EditorState, 'id' | 'content' | 'clusterId'>,
      ) =>
        isMountedRef.current &&
        taskSwitchSeqRef.current === target.switchSeq &&
        externalContentSeqRef.current === target.externalContentSeq &&
        state.id === target.taskId &&
        state.clusterId === target.clusterId &&
        (section !== 'combo' || (state.content || '') === target.content);

      const task = curatedInsertQueueRef.current.then(async () => {
        if (
          !isTargetCurrent({
            id: currentTask.current,
            content: currentEditorContentRef.current,
            clusterId: currentClusterIdRef.current,
          })
        ) {
          return;
        }
        const loadingToastId = toast.loading(t('loadingCurated'));
        activeCuratedToastsRef.current.add(loadingToastId);
        const dismissLoadingToast = () => {
          activeCuratedToastsRef.current.delete(loadingToastId);
          toast.dismiss(loadingToastId);
        };
        try {
          const clusterIdNum = target.clusterId
            ? Number(target.clusterId)
            : undefined;
          const rendered = await services.sync.renderCuratedTemplate({
            ...curatedTemplateRef(item),
            cluster_id:
              clusterIdNum && Number.isFinite(clusterIdNum)
                ? clusterIdNum
                : undefined,
          });
          const curatedContent = (
            rendered.content ||
            item.content ||
            ''
          ).trim();
          if (!curatedContent) {
            throw new Error(t('curatedInsertFailed'));
          }
          if (
            !isTargetCurrent({
              id: currentTask.current,
              content: currentEditorContentRef.current,
              clusterId: currentClusterIdRef.current,
            })
          ) {
            dismissLoadingToast();
            return;
          }
          const applied = await new Promise<boolean>((resolve) => {
            if (!isMountedRef.current) {
              resolve(false);
              return;
            }
            let settled = false;
            const settle = (value: boolean) => {
              if (!settled) {
                settled = true;
                pendingCuratedResolversRef.current.delete(settle);
                pendingCuratedCommitsRef.current.delete(settle);
                resolve(value);
              }
            };
            pendingCuratedResolversRef.current.add(settle);
            setEditor((prev) => {
              if (!isTargetCurrent(prev)) {
                pendingCuratedCommitsRef.current.delete(settle);
                queueMicrotask(() => settle(false));
                return prev;
              }
              const inserted = buildInsertedCuratedContent(
                prev.content || '',
                section,
                curatedContent,
              );
              curatedWrittenContentsRef.current.add(inserted.nextContent);
              const nextEditor = {...prev, content: inserted.nextContent};
              pendingCuratedCommitsRef.current.set(settle, (committedEditor) => {
                if (
                  !isMountedRef.current ||
                  committedEditor.id !== nextEditor.id ||
                  committedEditor.clusterId !== nextEditor.clusterId ||
                  (committedEditor.content || '') !== (nextEditor.content || '')
                ) {
                  curatedWrittenContentsRef.current.delete(inserted.nextContent);
                  settle(false);
                  return;
                }
                pendingTemplateSelectionRef.current = {
                  startOffset: inserted.startOffset,
                  endOffset: inserted.endOffset,
                };
                if (committedEditor.id) {
                  markEditorDraft(
                    committedEditor.id,
                    committedEditor,
                    customVariableRowsRef.current,
                    true,
                  );
                }
                settle(true);
              });
              return nextEditor;
            });
          });
          dismissLoadingToast();
          if (applied && isMountedRef.current) {
            toast.success(t('curatedInserted'));
          }
        } catch (error) {
          dismissLoadingToast();
          if (
            isTargetCurrent({
              id: currentTask.current,
              content: currentEditorContentRef.current,
              clusterId: currentClusterIdRef.current,
            })
          ) {
            toast.error(
              error instanceof Error ? error.message : t('curatedInsertFailed'),
            );
          }
        }
      });

      curatedInsertQueueRef.current = task.catch(() => undefined);
      return task;
    },
    [markEditorDraft, t],
  );

  const insertCuratedTemplate = useCallback(
    async (item: SyncCuratedTemplateView) => {
      const target = {
        taskId: editor.id,
        content: editor.content || '',
        clusterId: editor.clusterId,
        switchSeq: taskSwitchSeqRef.current,
        externalContentSeq: externalContentSeqRef.current,
      };
      const section = (item.section || 'combo') as SyncCuratedSection;
      if (section === 'combo' && target.content.trim()) {
        setPendingCuratedInsert({item, target});
        setCuratedReplaceDialogOpen(true);
        return;
      }
      await performInsertCuratedTemplate(item, target);
    },
    [editor.clusterId, editor.content, editor.id, performInsertCuratedTemplate],
  );

  const handleConfirmCuratedReplace = useCallback(() => {
    const pending = pendingCuratedInsert;
    setCuratedReplaceDialogOpen(false);
    setPendingCuratedInsert(null);
    if (pending) {
      void performInsertCuratedTemplate(pending.item, pending.target);
    }
  }, [pendingCuratedInsert, performInsertCuratedTemplate]);

  const openSaveAsCuratedFromContent = useCallback(
    async (rawInput: string, nameHint?: string) => {
      const raw = rawInput || '';
      if (!raw.trim()) {
        toast.error(t('curatedSaveEmpty'));
        return;
      }
      try {
        const parsed = await services.sync.parseCuratedCombo({content: raw});
        const present = (parsed.present || []).filter(
          (s): s is SyncCuratedSection =>
            s === 'env' ||
            s === 'source' ||
            s === 'transform' ||
            s === 'sink',
        );
        const section: SyncCuratedSection =
          present.length >= 2
            ? 'combo'
            : present.length === 1
              ? present[0]
              : 'combo';
        const sectionFragments: Record<
          Exclude<SyncCuratedSection, 'combo'>,
          string
        > = {
          env: parsed.env || '',
          source: parsed.source || '',
          transform: parsed.transform || '',
          sink: parsed.sink || '',
        };
        const content =
          section === 'combo'
            ? (parsed.combined || raw).trim()
            : (sectionFragments[section] || raw).trim();
        setCuratedSaveContent(content);
        setCuratedSaveSection(section);
        const baseName = (nameHint || '').trim();
        setCuratedSaveName(
          baseName
            ? `${baseName} · curated`
            : `curated-${section === 'combo' ? 'script' : section}-${Date.now().toString(36)}`,
        );
        setCuratedSaveDescription('');
        setCuratedSaveDialogOpen(true);
      } catch (error) {
        toast.error(
          error instanceof Error ? error.message : t('curatedSaveFailed'),
        );
      }
    },
    [t],
  );

  const handleOpenSaveAsCuratedFromSelection = useCallback(async () => {
    const monacoEditor = editorInstanceRef.current;
    const model = monacoEditor?.getModel?.();
    const selection = monacoEditor?.getSelection?.();
    if (!model || !selection || selection.isEmpty?.()) {
      toast.error(t('curatedSaveNeedSelection'));
      return;
    }
    const raw = model.getValueInRange(selection) || '';
    await openSaveAsCuratedFromContent(raw, editor.name);
  }, [editor.name, openSaveAsCuratedFromContent, t]);

  saveAsCuratedFromSelectionRef.current = () => {
    void handleOpenSaveAsCuratedFromSelection();
  };

  const handleConfirmSaveAsCuratedTemplate = useCallback(async () => {
    const name = curatedSaveName.trim();
    const content = curatedSaveContent.trim();
    if (!name || !content) {
      toast.error(t('curatedSaveEmpty'));
      return;
    }
    setCuratedSaving(true);
    try {
      await services.sync.createCuratedTemplate({
        name,
        description: curatedSaveDescription.trim() || undefined,
        section: curatedSaveSection,
        content,
      });
      setCuratedSaveDialogOpen(false);
      setCuratedRefreshToken((n) => n + 1);
      toast.success(t('curatedSaved'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('curatedSaveFailed'),
      );
    } finally {
      setCuratedSaving(false);
    }
  }, [
    curatedSaveContent,
    curatedSaveDescription,
    curatedSaveName,
    curatedSaveSection,
    t,
  ]);

  useEffect(() => {
    if (!pendingTemplateSelectionRef.current || !editorInstanceRef.current) {
      return;
    }
    const model = editorInstanceRef.current.getModel?.();
    const monaco = monacoInstanceRef.current;
    if (!model || !monaco) {
      return;
    }
    const pending = pendingTemplateSelectionRef.current;
    pendingTemplateSelectionRef.current = null;
    const start = model.getPositionAt(pending.startOffset);
    const end = model.getPositionAt(pending.endOffset);
    editorInstanceRef.current.focus?.();
    editorInstanceRef.current.setSelection?.(
      new monaco.Selection(
        start.lineNumber,
        start.column,
        end.lineNumber,
        end.column,
      ),
    );
    editorInstanceRef.current.revealLineNearTop?.(start.lineNumber);
  }, [editor.content]);

  const refreshOptionRuleMarkers = useCallback(async () => {
    const monaco = monacoInstanceRef.current;
    const editor = editorInstanceRef.current;
    const model = editor?.getModel?.();
    if (!monaco || !model || !currentClusterIdRef.current) {
      return;
    }
    const content = model.getValue?.() || '';
    const snapshots = extractPluginBlockSnapshots(content);
    const markers: Monaco.editor.IMarkerData[] = [];
    for (const snapshot of snapshots) {
      try {
        const schemaMap = await ensurePluginSchemaRef.current(
          snapshot.pluginType,
          snapshot.factoryIdentifier,
        );
        const diagnostics = buildOptionRuleDiagnostics(
          toOptionRuleAssistSchema(schemaMap, snapshot.pluginType),
          snapshot,
        );
        for (const item of diagnostics) {
          markers.push({
            severity:
              item.severity === 'error'
                ? monaco.MarkerSeverity.Error
                : monaco.MarkerSeverity.Warning,
            message: item.message,
            startLineNumber: item.lineNumber,
            startColumn: item.startColumn,
            endLineNumber: item.lineNumber,
            endColumn: item.endColumn,
            source: 'option-rule',
          });
        }
      } catch {
      }
    }
    monaco.editor.setModelMarkers(model, OPTION_RULE_MARKER_OWNER, markers);
  }, []);

  const scheduleOptionRuleMarkersRefresh = useCallback(() => {
    if (optionRuleMarkersTimerRef.current) {
      clearTimeout(optionRuleMarkersTimerRef.current);
    }
    optionRuleMarkersTimerRef.current = setTimeout(() => {
      void refreshOptionRuleMarkers();
    }, 350);
  }, [refreshOptionRuleMarkers]);

  const registerEditorAssistProviders = useCallback((monaco: typeof Monaco) => {
    monacoInstanceRef.current = monaco;
    if (typeof window !== 'undefined') {
      (window as typeof window & {monaco?: typeof Monaco}).monaco = monaco;
    }
    if (!monacoLanguageReadyRef.current) {
      ensureSyncHoconLanguage(monaco);
      monacoLanguageReadyRef.current = true;
    }
    completionDisposableRef.current?.dispose?.();
    hoverDisposableRef.current?.dispose?.();
    if (!enumCompletionCommandRegisteredRef.current) {
      monaco.editor.registerCommand(
        enumCompletionCommandIdRef.current,
        (
          _accessor: unknown,
          payload?: {lineNumber?: number; value?: string},
        ) => {
          const editor = editorInstanceRef.current;
          const model = editor?.getModel?.();
          if (
            !editor ||
            !model ||
            !payload?.lineNumber ||
            payload.value == null
          ) {
            return;
          }
          const lineContent = model.getLineContent(payload.lineNumber);
          const bounds = resolveEnumValueBounds(
            lineContent,
            payload.lineNumber,
          );
          if (!bounds) {
            return;
          }
          const isBoolean =
            payload.value === 'true' || payload.value === 'false';
          let renderedValue = payload.value;
          if (bounds.quoted) {
            renderedValue = payload.value;
          } else if (isBoolean) {
            renderedValue = payload.value;
          } else {
            renderedValue = /^[A-Za-z0-9_.-]+$/.test(payload.value)
              ? payload.value
              : JSON.stringify(payload.value);
          }
          editor.executeEdits?.('sync-enum-completion', [
            {
              range: {
                startLineNumber: payload.lineNumber,
                endLineNumber: payload.lineNumber,
                startColumn: bounds.startColumn,
                endColumn: bounds.endColumn,
              },
              text: renderedValue,
            },
          ]);
          editor.setPosition?.({
            lineNumber: payload.lineNumber,
            column: bounds.startColumn + renderedValue.length,
          });
        },
      );
      enumCompletionCommandRegisteredRef.current = true;
    }
    const completionProvider = {
      triggerCharacters: ['=', ' ', '"', '{', '}', '.', '_', '-'],
      provideCompletionItems: async (
        model: Monaco.editor.ITextModel,
        position: {lineNumber: number; column: number},
      ) => {
        const lineContent = model.getLineContent(position.lineNumber);
        const fullContent = model.getValue();

        const varCtx = resolveVariableCompletionContext(
          lineContent,
          position.column,
        );
        if (varCtx.inVariable) {
          const suggestions = resolveVariableSuggestions(
            monaco,
            varCtx,
            customVariableRowsRef.current,
            allGlobalVariablesRef.current.filter(
              (variable) =>
                !variable.needs_resolution &&
                (!variable.env || variable.env === suggestionEnv.current),
            ),
            position,
            t,
          );
          return {suggestions};
        }

        const keyCtx = resolveOptionKeyCompletionContext(
          fullContent,
          position.lineNumber,
          position.column,
        );
        const hasEqualsOnLine = lineContent.replace(/#.*$/, '').includes('=');
        if (keyCtx.inKeyRegion && keyCtx.scope === 'env') {
          const enumCatalog =
            enumCatalogCacheRef.current[currentClusterIdRef.current] || {};
          const ranks = rankEnvOptionKeyCompletions(
            enumCatalog.env?.__env__,
            keyCtx.envSnapshot?.values || {},
          );
          const prefix = (keyCtx.prefix || '').toLowerCase();
          const normalizedPrefix = prefix.replace(/[-_.]/g, '');
          const range = {
            startLineNumber: position.lineNumber,
            endLineNumber: position.lineNumber,
            startColumn: Math.max(1, position.column - keyCtx.prefix.length),
            endColumn: position.column,
          };
          const suggestions = ranks
            .filter((item) => {
              if (!prefix) {
                return true;
              }
              const haystack = (item.filterText || item.key).toLowerCase();
              const haystackNormalized = haystack.replace(/[-_.]/g, '');
              return (
                item.key.toLowerCase().startsWith(prefix) ||
                haystack.includes(prefix) ||
                (normalizedPrefix.length > 0 &&
                  haystackNormalized.includes(normalizedPrefix))
              );
            })
            .map((item, index) => ({
              label: item.key,
              kind: monaco.languages.CompletionItemKind.Property,
              detail: item.description || 'env 公共参数',
              insertText: hasEqualsOnLine ? item.key : `${item.key} = `,
              filterText: item.filterText || item.key,
              sortText: `${item.sortBucket}-${String(index).padStart(4, '0')}-${item.key}`,
              range,
            }));
          if (suggestions.length > 0) {
            return {suggestions};
          }
        }
        if (
          keyCtx.inKeyRegion &&
          keyCtx.scope === 'plugin' &&
          keyCtx.snapshot &&
          currentClusterIdRef.current
        ) {
          try {
            const schemaMap = await ensurePluginSchemaRef.current(
              keyCtx.snapshot.pluginType,
              keyCtx.snapshot.factoryIdentifier,
            );
            const assistSchema = toOptionRuleAssistSchema(
              schemaMap,
              keyCtx.snapshot.pluginType,
            );
            const ranks = rankOptionKeyCompletions(
              assistSchema,
              keyCtx.snapshot.values,
            );
            const prefix = (keyCtx.prefix || '').toLowerCase();
            const normalizedPrefix = prefix.replace(/[-_.]/g, '');
            const range = {
              startLineNumber: position.lineNumber,
              endLineNumber: position.lineNumber,
              startColumn: Math.max(1, position.column - keyCtx.prefix.length),
              endColumn: position.column,
            };
            const suggestions = ranks
              .filter((item) => {
                if (!prefix) {
                  return true;
                }
                const keyLower = item.key.toLowerCase();
                const keyNormalized = keyLower.replace(/[-_.]/g, '');
                return (
                  keyLower.startsWith(prefix) ||
                  keyLower.includes(prefix) ||
                  (normalizedPrefix.length > 0 &&
                    keyNormalized.includes(normalizedPrefix))
                );
              })
              .slice(0, 80)
              .map((item, index) => ({
                label: item.key,
                kind: monaco.languages.CompletionItemKind.Property,
                detail: item.active
                  ? item.description || '当前模式相关'
                  : item.description || '其他可选字段',
                insertText: hasEqualsOnLine ? item.key : `${item.key} = `,
                filterText: item.key,
                sortText: `${item.sortBucket}-${String(index).padStart(4, '0')}-${item.key}`,
                range,
              }));
            if (suggestions.length > 0) {
              return {suggestions};
            }
          } catch {
          }
        }

        const assignmentCtx = resolveOptionAssignmentContext(
          lineContent,
          position.column,
        );
        if (!assignmentCtx.inValueRegion || !assignmentCtx.optionKey) {
          return {suggestions: []};
        }
        const optionKey = assignmentCtx.optionKey;
        const context = resolveEditorPluginContext(
          fullContent,
          position.lineNumber,
        );
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        let metadata: any = null;
        const enumCatalog =
          enumCatalogCacheRef.current[currentClusterIdRef.current] || {};
        if (context.inEnvBlock) {
          if (enumCatalog.env?.__env__?.[optionKey]?.enum_values?.length) {
            metadata = enumCatalog.env.__env__[optionKey];
          } else if (ENV_OPTION_METADATA[optionKey]?.enumValues?.length) {
            metadata = {
              enum_values: ENV_OPTION_METADATA[optionKey].enumValues || [],
              enum_display_values:
                ENV_OPTION_METADATA[optionKey].enumValues || [],
            };
          }
        } else if (context.pluginType && context.factoryIdentifier) {
          metadata =
            enumCatalog[context.pluginType]?.[context.factoryIdentifier]?.[
              optionKey
            ] || null;
          if (
            !(metadata?.enum_values || []).length &&
            currentClusterIdRef.current
          ) {
            try {
              const schema = await ensurePluginSchemaRef.current(
                context.pluginType,
                context.factoryIdentifier,
              );
              metadata = schema[optionKey] || null;
            } catch {
              metadata = null;
            }
          }
        }
        const enumItems = resolveEnumSuggestionItems(metadata);
        const enumValues = enumItems.map((item) => item.value);
        if (!enumValues?.length) {
          return {suggestions: []};
        }
        if (
          isCursorAtFinishedEnumValue(
            assignmentCtx.bounds,
            position.column,
            enumValues,
          )
        ) {
          return {suggestions: []};
        }
        const currentWord = model.getWordUntilPosition(position)?.word || '';
        const currentValue = assignmentCtx.bounds?.value || '';
        const isSittingOnEnumValue = enumValues.some(
          (val) => val.toLowerCase() === currentValue.toLowerCase(),
        );

        return {
          suggestions: enumItems.map((item, index) => {
            const filterText = isSittingOnEnumValue || !currentWord
              ? [currentWord, item.label, item.value].filter(Boolean).join(' ')
              : [item.label, item.value].filter(Boolean).join(' ');

            return {
              label: item.label,
              detail:
                item.label !== item.value ? `插入值: ${item.value}` : undefined,
              kind: monaco.languages.CompletionItemKind.EnumMember,
              insertText: '',
              filterText,
              sortText: String(index).padStart(4, '0'),
              range: resolveEnumSuggestRange(position),
              command: {
                id: enumCompletionCommandIdRef.current,
                title: 'Apply enum completion',
                arguments: [
                  {
                    lineNumber: position.lineNumber,
                    value: item.value,
                  },
                ],
              },
            };
          }),
        };
      },
    };

    const d1 = monaco.languages.registerCompletionItemProvider(
      'sync-hocon',
      completionProvider,
    );
    const d2 = monaco.languages.registerCompletionItemProvider(
      'json',
      completionProvider,
    );
    completionDisposableRef.current = {
      dispose: () => {
        d1?.dispose?.();
        d2?.dispose?.();
      },
    };
    hoverDisposableRef.current = monaco.languages.registerHoverProvider(
      'sync-hocon',
      {
        provideHover: async (
          model: Monaco.editor.ITextModel,
          position: {lineNumber: number; column: number},
        ) => {
          const lineContent = model.getLineContent(position.lineNumber);
          const optionKeyInfo = resolveOptionKeyFromLine(
            lineContent,
            position.column,
          );
          if (!optionKeyInfo.key) {
            return null;
          }
          const optionKey = optionKeyInfo.key;
          // eslint-disable-next-line @typescript-eslint/no-explicit-any
          let metadata: any = null;
          // eslint-disable-next-line @typescript-eslint/no-explicit-any
          let schemaMeta: any = null;
          const context = resolveEditorPluginContext(
            model.getValue(),
            position.lineNumber,
          );
          const enumCatalog =
            enumCatalogCacheRef.current[currentClusterIdRef.current] || {};
          if (context.inEnvBlock) {
            metadata =
              enumCatalog.env?.__env__?.[optionKey] ||
              ENV_OPTION_METADATA[optionKey] ||
              null;
          } else if (context.pluginType && context.factoryIdentifier) {
            metadata =
              enumCatalog[context.pluginType]?.[context.factoryIdentifier]?.[
                optionKey
              ] || null;
            if (currentClusterIdRef.current) {
              try {
                const schema = await ensurePluginSchemaRef.current(
                  context.pluginType,
                  context.factoryIdentifier,
                );
                schemaMeta = schema.__schema_meta__ || null;
                if (!metadata) {
                  metadata = schema[optionKey] || null;
                }
              } catch {
              }
            }
          }
          if (!metadata) {
            return null;
          }
          const lines = [`**${optionKey}**`];
          if (metadata.description) {
            lines.push('', String(metadata.description));
          }
          const defaultVal =
            metadata.default_value !== undefined
              ? metadata.default_value
              : metadata.defaultValue;
          if (defaultVal !== undefined) {
            lines.push('', `默认值：\`${formatMetadataValue(defaultVal)}\``);
          }
          const requiredMode = metadata.required_mode || metadata.requiredMode;
          if (requiredMode) {
            lines.push('', `必填模式：\`${String(requiredMode)}\``);
          }
          if (metadata.condition_expression || metadata.conditionExpression) {
            lines.push(
              '',
              `条件：\`${String(
                metadata.condition_expression || metadata.conditionExpression,
              )}\``,
            );
          }
          const constraintHints = formatValueConstraintHints(
            optionKey,
            schemaMeta?.value_constraints,
          );
          if (constraintHints.length > 0) {
            lines.push('', `值约束：${constraintHints.join('；')}`);
          }
          if (metadata.enum_values?.length || metadata.enumValues?.length) {
            const values = resolveEnumSuggestionItems({
              enum_values: metadata.enum_values || metadata.enumValues || [],
              enum_display_values:
                metadata.enum_display_values ||
                metadata.enumDisplayValues ||
                [],
            });
            lines.push(
              '',
              `枚举值：\`${values
                .map((item) =>
                  item.label !== item.value
                    ? `${item.label} => ${item.value}`
                    : item.value,
                )
                .join('`, `')}\``,
            );
          }
          return {
            range: new monaco.Range(
              position.lineNumber,
              optionKeyInfo.startColumn,
              position.lineNumber,
              optionKeyInfo.endColumn,
            ),
            contents: [{value: lines.join('\n')}],
          };
        },
      },
    );
  }, [t]);

  const handleEditorBeforeMount = useCallback(
    (monaco: typeof Monaco) => {
      registerEditorAssistProviders(monaco);
    },
    [registerEditorAssistProviders],
  );

  const handleEditorMount = useCallback(
    (instance: Monaco.editor.IStandaloneCodeEditor, monaco: typeof Monaco) => {
      editorInstanceRef.current = instance;
      registerEditorAssistProviders(monaco);
      try {
        instance.addAction?.({
          id: 'stx.sync.saveAsCurated',
          label: t('saveAsCurated'),
          precondition: 'editorHasSelection',
          contextMenuGroupId: '9_cutcopypaste',
          contextMenuOrder: 1.5,
          run: () => {
            saveAsCuratedFromSelectionRef.current();
          },
        });
      } catch {
      }
      contentChangeDisposableRef.current?.dispose?.();
      modelContentDisposableRef.current?.dispose?.();
      cursorPositionChangeDisposableRef.current?.dispose?.();
      cursorSelectionChangeDisposableRef.current?.dispose?.();
      const typingAwareInstance = instance as Monaco.editor.IStandaloneCodeEditor & {
        onDidType?: (listener: (typedText: string) => void) => Monaco.IDisposable;
      };
      contentChangeDisposableRef.current = typingAwareInstance.onDidType?.(
        (typedText: string) => {
          const position = instance.getPosition?.();
          const model = instance.getModel?.();
          if (!position || !model) {
            return;
          }
          const lineContent = model.getLineContent(position.lineNumber);
          const inValueRegion = isCursorInsideValueRegion(
            lineContent,
            position.column,
          );
          const keyCtx = resolveOptionKeyCompletionContext(
            model.getValue?.() || '',
            position.lineNumber,
            position.column,
          );
          if (!inValueRegion && !keyCtx.inKeyRegion) {
            return;
          }
          const shouldTrigger =
            ['=', ' ', '"', '.', '_'].includes(typedText) ||
            /^[A-Za-z0-9_.-]$/.test(typedText);
          if (!shouldTrigger) {
            return;
          }
          setTimeout(() => {
            instance.trigger?.(
              'sync-plugin-completion',
              'editor.action.triggerSuggest',
              {},
            );
          }, 0);
        },
      ) ?? null;
      modelContentDisposableRef.current = instance.onDidChangeModelContent?.(
        () => {
          scheduleOptionRuleMarkersRefresh();
        },
      );
      scheduleOptionRuleMarkersRefresh();
      cursorPositionChangeDisposableRef.current =
        instance.onDidChangeCursorPosition?.((event: Monaco.editor.ICursorPositionChangedEvent) => {
          const model = instance.getModel?.();
          const position = event?.position;
          if (!model || !position) {
            return;
          }
          const lineContent = model.getLineContent(position.lineNumber);
          if (!isCursorInsideValueRegion(lineContent, position.column)) {
            return;
          }
          const triggerKey = `${position.lineNumber}:${position.column}:${lineContent}`;
          if (lastSuggestTriggerRef.current === triggerKey) {
            return;
          }
          lastSuggestTriggerRef.current = triggerKey;
          setTimeout(() => {
            instance.trigger?.(
              'sync-plugin-cursor',
              'editor.action.triggerSuggest',
              {},
            );
          }, 0);
        });
      cursorSelectionChangeDisposableRef.current =
        instance.onDidChangeCursorSelection?.((event: Monaco.editor.ICursorSelectionChangedEvent) => {
          const model = instance.getModel?.();
          const position = event?.selection?.getPosition?.();
          if (!model || !position) {
            return;
          }
          const lineContent = model.getLineContent(position.lineNumber);
          if (!isCursorInsideValueRegion(lineContent, position.column)) {
            return;
          }
          const triggerKey = `selection:${position.lineNumber}:${position.column}:${lineContent}`;
          if (lastSuggestTriggerRef.current === triggerKey) {
            return;
          }
          lastSuggestTriggerRef.current = triggerKey;
          setTimeout(() => {
            instance.trigger?.(
              'sync-plugin-selection',
              'editor.action.triggerSuggest',
              {},
            );
          }, 0);
        });
    },
    [registerEditorAssistProviders, scheduleOptionRuleMarkersRefresh, t],
  );

  useEffect(() => {
    if (!monacoFromHook) {
      return;
    }
    registerEditorAssistProviders(monacoFromHook);
  }, [monacoFromHook, registerEditorAssistProviders]);

  useEffect(() => {
    return () => {
      completionDisposableRef.current?.dispose?.();
      hoverDisposableRef.current?.dispose?.();
      contentChangeDisposableRef.current?.dispose?.();
      modelContentDisposableRef.current?.dispose?.();
      cursorPositionChangeDisposableRef.current?.dispose?.();
      cursorSelectionChangeDisposableRef.current?.dispose?.();
      if (optionRuleMarkersTimerRef.current) {
        clearTimeout(optionRuleMarkersTimerRef.current);
      }
    };
  }, []);

  const buildTaskPayload = useCallback(
    (): CreateSyncTaskRequest =>
      buildTaskPayloadFromEditor(editor, customVariableRows),
    [customVariableRows, editor],
  );

  const persistCurrentFile = useCallback(
    async (publishAfterSave = false) => {
      if (!editor.name.trim()) {
        toast.error(t('fileNameRequired'));
        return null;
      }
      if (publishAfterSave && !editor.content.trim()) {
        toast.error(t('fileContentRequired'));
        return null;
      }
      const customVariableError = validateCustomVariableRows(
        customVariableRowsRef.current,
        t,
      );
      if (customVariableError) {
        toast.error(customVariableError);
        return null;
      }
      setSaving(true);
      setDraftSaveStatus('saving');
      try {
        const payload = buildTaskPayload();
        let task: SyncTask;
        if (editor.id) {
          task = await services.sync.updateTask(editor.id, payload);
        } else {
          task = await services.sync.createTask(payload);
        }
        const isNewTask = !editor.id;
        if (publishAfterSave) {
          await services.sync.publishTask(task.id, {
            comment: 'publish from data sync studio',
          });
          task = await services.sync.getTask(task.id);
        }
        const savedEditor = extractEditorState(task);
        const savedRows = extractVariableRowsFromDefinition(
          task.definition || {},
        );
        setEditor(savedEditor);
        setCustomVariableRows(savedRows);
        markEditorDraft(task.id, savedEditor, savedRows, false);
        syncOpenTabs(task);
        setSelectedNodeId(task.id);
        if (isNewTask) {
          await loadWorkspace(task.id);
        } else {
          setTree((current) => patchTreeNode(current, task));
        }
        setDraftSaveStatus('saved');
        return task;
      } catch (error) {
        setDraftSaveStatus('error');
        toast.error(
          error instanceof Error ? error.message : t('saveFileFailed'),
        );
        return null;
      } finally {
        setSaving(false);
      }
    },
    [buildTaskPayload, editor, loadWorkspace, markEditorDraft, syncOpenTabs, t],
  );

  const persistAllDirtyDrafts = useCallback(async (): Promise<boolean> => {
    const drafts = editorDraftsRef.current;
    const dirtyEntries = Object.entries(drafts).filter(
      ([, draft]) =>
        Boolean(draft?.dirty) && draft.editor.canEdit !== false,
    );
    if (editor.id && editor.canEdit !== false && isCurrentDirty) {
      const current = await persistCurrentFile(false);
      if (!current) {
        return false;
      }
    }
    for (const [idText, draft] of dirtyEntries) {
      const taskId = Number(idText);
      if (editor.id && taskId === editor.id) {
        continue;
      }
      if (!draft.editor.name.trim()) {
        toast.error(t('fileNameRequired'));
        setDraftSaveStatus('error');
        return false;
      }
      const customVariableError = validateCustomVariableRows(
        draft.customVariableRows,
        t,
      );
      if (customVariableError) {
        toast.error(customVariableError);
        setDraftSaveStatus('error');
        return false;
      }
      setDraftSaveStatus('saving');
      setSaving(true);
      try {
        const payload = buildTaskPayloadFromEditor(
          draft.editor,
          draft.customVariableRows,
        );
        const task = await services.sync.updateTask(taskId, payload);
        const savedEditor = extractEditorState(task);
        const savedRows = extractVariableRowsFromDefinition(
          task.definition || {},
        );
        markEditorDraft(taskId, savedEditor, savedRows, false);
        setTree((current) => patchTreeNode(current, task));
      } catch (error) {
        setDraftSaveStatus('error');
        toast.error(
          error instanceof Error ? error.message : t('saveFileFailed'),
        );
        return false;
      } finally {
        setSaving(false);
      }
    }
    setDraftSaveStatus('saved');
    return true;
  }, [
    editor.canEdit,
    editor.id,
    isCurrentDirty,
    markEditorDraft,
    persistCurrentFile,
    t,
  ]);

  const discardAllDirtyDrafts = useCallback(() => {
    setEditorDrafts({});
    setDraftSaveStatus('idle');
  }, []);

  const hasUnsavedRisk = useMemo(
    () =>
      hasWorkbenchUnsavedRisk({
        drafts: editorDrafts,
        saveStatus: draftSaveStatus,
      }),
    [draftSaveStatus, editorDrafts],
  );

  const leaveGuardEnabled = useMemo(() => {
    if (editor.canEdit === false) {
      return Object.values(editorDrafts).some(
        (draft) => Boolean(draft?.dirty) && draft.editor.canEdit !== false,
      );
    }
    return true;
  }, [editor.canEdit, editorDrafts]);

  const leaveGuard = useWorkbenchLeaveGuard({
    enabled: leaveGuardEnabled,
    hasUnsavedRisk,
  });

  const handleLeaveStay = useCallback(() => {
    leaveGuard.stay();
  }, [leaveGuard]);

  const handleLeaveSaveAndLeave = useCallback(async () => {
    if (leaveActionBusy) {
      return;
    }
    setLeaveActionBusy(true);
    try {
      const ok = await persistAllDirtyDrafts();
      if (!ok) {
        return;
      }
      leaveGuard.proceedToPending();
    } finally {
      setLeaveActionBusy(false);
    }
  }, [leaveActionBusy, leaveGuard, persistAllDirtyDrafts]);

  const handleLeaveDiscardAndLeave = useCallback(() => {
    if (leaveActionBusy) {
      return;
    }
    discardAllDirtyDrafts();
    leaveGuard.proceedToPending();
  }, [discardAllDirtyDrafts, leaveActionBusy, leaveGuard]);

  const openTreeDialog = useCallback(
    (
      action: TreeDialogState['action'],
      targetNode: SyncTaskTreeNode | null,
      initialName = '',
    ) => {
      const defaultParentId =
        action === 'move'
          ? targetNode?.parent_id || null
          : action === 'create-folder' || action === 'create-file'
            ? targetNode?.node_type === 'folder'
              ? targetNode.id
              : targetNode?.parent_id || null
            : null;
      setTreeMenu((prev) => ({...prev, open: false}));
      setTreeDialog({
        open: true,
        action,
        targetNode,
        name: initialName,
        targetParentId: defaultParentId,
      });
    },
    [],
  );

  const openTreeContextMenu = useCallback(
    (
      event: MouseEvent,
      kind: TreeContextMenuState['kind'],
      node: SyncTaskTreeNode | null,
    ) => {
      event.preventDefault();
      event.stopPropagation();
      setTreeMenu({
        open: true,
        x: event.clientX,
        y: event.clientY,
        kind,
        node,
      });
    },
    [],
  );

  const refreshTree = useCallback(async () => {
    setLoading(true);
    try {
      const {items} = await services.sync.getTree();
      setTree(items ?? []);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('loadStudioFailed'));
    } finally {
      setLoading(false);
    }
  }, [t]);

  const handleTreeDialogSubmit = async () => {
    const name = treeDialog.name.trim();
    if (treeDialog.action !== 'move') {
      const nameError = validateWorkspaceName(name, t);
      if (treeDialog.action !== 'delete' && nameError) {
        toast.error(nameError);
        return;
      }
    }
    try {
      if (treeDialog.action === 'create-folder') {
        const parentId = treeDialog.targetParentId || null;
        if (hasDuplicateWorkspaceName(tree, parentId, name)) {
          toast.error(t('duplicateWorkspaceName'));
          return;
        }
        await services.sync.createTask({
          parent_id: parentId || undefined,
          node_type: 'folder',
          name,
          content_format: 'hocon',
        });
        toast.success(t('folderCreated'));
        await refreshTree();
      } else if (treeDialog.action === 'create-file') {
        const parentId = treeDialog.targetParentId || null;
        if (!parentId) {
          toast.error(t('rootFileCreationBlocked'));
          return;
        }
        if (hasDuplicateWorkspaceName(tree, parentId, name)) {
          toast.error(t('duplicateWorkspaceName'));
          return;
        }
        const task = await services.sync.createTask({
          parent_id: parentId,
          node_type: 'file',
          name,
          cluster_id: Number(fillPreferredClusterId('', clusters)),
          content_format: 'hocon',
          content: '',
          definition: {},
        });
        toast.success(t('fileCreated'));
        syncOpenTabs(task);
        await loadWorkspace(task.id);
      } else if (treeDialog.action === 'rename' && treeDialog.targetNode) {
        const siblingParentId =
          treeDialog.targetNode.parent_id == null
            ? null
            : treeDialog.targetNode.parent_id;
        if (
          hasDuplicateWorkspaceName(
            tree,
            siblingParentId,
            name,
            treeDialog.targetNode.id,
          )
        ) {
          toast.error(t('duplicateWorkspaceName'));
          return;
        }
        const current = await services.sync.getTask(treeDialog.targetNode.id);
        await services.sync.updateTask(treeDialog.targetNode.id, {
          parent_id: current.parent_id,
          node_type: current.node_type,
          name,
          description: current.description,
          cluster_id: current.cluster_id,
          content_format: current.content_format,
          content: current.content,
          definition: current.definition,
        });
        toast.success(t('nameUpdated'));
        await loadWorkspace(treeDialog.targetNode.id);
      } else if (treeDialog.action === 'move' && treeDialog.targetNode) {
        const current = await services.sync.getTask(treeDialog.targetNode.id);
        await services.sync.updateTask(treeDialog.targetNode.id, {
          parent_id: treeDialog.targetParentId || undefined,
          node_type: current.node_type,
          name: current.name,
          description: current.description,
          cluster_id: current.cluster_id,
          content_format: current.content_format,
          content: current.content,
          definition: current.definition,
        });
        toast.success(t('moveCompleted'));
        await loadWorkspace(treeDialog.targetNode.id);
      } else if (treeDialog.action === 'delete' && treeDialog.targetNode) {
        if (name !== treeDialog.targetNode.name) {
          toast.error(t('deleteNameMismatch'));
          return;
        }
        await services.sync.deleteTask(treeDialog.targetNode.id);
        setEditorDrafts((current) => {
          const next = {...current};
          delete next[treeDialog.targetNode!.id];
          return next;
        });
        setOpenTabs((current) =>
          current.filter((tab) => tab.id !== treeDialog.targetNode?.id),
        );
        if (selectedNodeId === treeDialog.targetNode.id) {
          setSelectedNodeId(null);
          setEditor(EMPTY_EDITOR);
          setJobs([]);
          setSelectedJobId(null);
        }
        toast.success(
          treeDialog.targetNode.node_type === 'folder'
            ? t('folderDeleted')
            : t('fileDeleted'),
        );
        await loadWorkspace();
      }
      setTreeDialog({
        open: false,
        action: null,
        targetNode: null,
        name: '',
        targetParentId: null,
      });
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('operationFailed'),
      );
    }
  };

  const handleCopyFile = async (node: SyncTaskTreeNode | null) => {
    if (!node || node.node_type !== 'file') {
      return;
    }
    try {
      const current = await services.sync.getTask(node.id);
      const parentId = current.parent_id || undefined;
      const copiedName = buildCopiedWorkspaceName(
        tree,
        current.parent_id ?? null,
        current.name,
      );
      const copiedTask = await services.sync.createTask({
        parent_id: parentId,
        node_type: 'file',
        name: copiedName,
        description: current.description,
        cluster_id: current.cluster_id,
        content_format: current.content_format,
        content: current.content,
        definition: current.definition,
      });
      toast.success(t('fileCopied'));
      syncOpenTabs(copiedTask);
      await loadWorkspace(copiedTask.id);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('copyFileFailed'));
    }
  };

  const handleRenameStart = useCallback((node: SyncTaskTreeNode) => {
    setRenamingNodeId(node.id);
  }, []);

  const handleRenameCancel = useCallback(() => {
    setRenamingNodeId(null);
  }, []);

  const handleRenameCommit = useCallback(
    async (node: SyncTaskTreeNode, newName: string) => {
      const name = newName.trim();
      const nameError = validateWorkspaceName(name, t);
      if (nameError) {
        toast.error(nameError);
        return;
      }
      const siblingParentId = node.parent_id == null ? null : node.parent_id;
      if (hasDuplicateWorkspaceName(tree, siblingParentId, name, node.id)) {
        toast.error(t('duplicateWorkspaceName'));
        return;
      }
      try {
        const current = await services.sync.getTask(node.id);
        await services.sync.updateTask(node.id, {
          parent_id: current.parent_id,
          node_type: current.node_type,
          name,
          description: current.description,
          cluster_id: current.cluster_id,
          content_format: current.content_format,
          content: current.content,
          definition: current.definition,
        });
        toast.success(t('nameUpdated'));
        setRenamingNodeId(null);
        await loadWorkspace(node.id);
      } catch (error) {
        toast.error(
          error instanceof Error ? error.message : t('operationFailed'),
        );
      }
    },
    [loadWorkspace, t, tree],
  );

  const handleInlineCreateFile = useCallback((parentNode: SyncTaskTreeNode) => {
    setCreatingNode({ parentId: parentNode.id, nodeType: 'file' });
    setExpandedFolderIds((prev) =>
      prev.includes(parentNode.id) ? prev : [...prev, parentNode.id],
    );
  }, []);

  const handleInlineCreateFolder = useCallback(
    (parentNode: SyncTaskTreeNode | null) => {
      setCreatingNode({ parentId: parentNode?.id || null, nodeType: 'folder' });
      if (parentNode) {
        setExpandedFolderIds((prev) =>
          prev.includes(parentNode.id) ? prev : [...prev, parentNode.id],
        );
      }
    },
    [],
  );

  const handleInlineCreateCancel = useCallback(() => {
    setCreatingNode(null);
  }, []);

  const handleInlineCreateCommit = useCallback(
    async (name: string) => {
      if (!creatingNode) {return;}
      const trimmed = name.trim();
      const nameError = validateWorkspaceName(trimmed, t);
      if (nameError) {
        toast.error(nameError);
        return;
      }
      const parentId = creatingNode.parentId;
      if (creatingNode.nodeType === 'file' && !parentId) {
        toast.error(t('rootFileCreationBlocked'));
        return;
      }
      if (hasDuplicateWorkspaceName(tree, parentId, trimmed)) {
        toast.error(t('duplicateWorkspaceName'));
        return;
      }
      try {
        if (creatingNode.nodeType === 'folder') {
          await services.sync.createTask({
            parent_id: parentId || undefined,
            node_type: 'folder',
            name: trimmed,
            content_format: 'hocon',
          });
          toast.success(t('folderCreated'));
          setCreatingNode(null);
          await refreshTree();
        } else {
          const task = await services.sync.createTask({
            parent_id: parentId || undefined,
            node_type: 'file',
            name: trimmed,
            cluster_id: Number(fillPreferredClusterId('', clusters)),
            content_format: 'hocon',
            content: '',
            definition: {},
          });
          toast.success(t('fileCreated'));
          setCreatingNode(null);
          syncOpenTabs(task);
          await loadWorkspace(task.id);
        }
      } catch (error) {
        toast.error(
          error instanceof Error ? error.message : t('operationFailed'),
        );
      }
    },
    [creatingNode, clusters, loadWorkspace, refreshTree, syncOpenTabs, t, tree],
  );

  const handleDragStart = useCallback((node: SyncTaskTreeNode) => {
    setDraggingNodeId(node.id);
  }, []);

  const handleDragOver = useCallback(
    (targetFolder: SyncTaskTreeNode) => {
      if (!draggingNodeId || draggingNodeId === targetFolder.id) {return;}
      const draggedNode = findTreeNode(tree, draggingNodeId);
      if (!draggedNode) {return;}
      if (draggedNode.parent_id === targetFolder.id) {return;}
      if (
        draggedNode.node_type === 'folder' &&
        isTreeDescendant(tree, draggedNode.id, targetFolder.id)
      ) {
        return;
      }
      setDragOverFolderId(targetFolder.id);
    },
    [draggingNodeId, tree],
  );

  const handleDragLeave = useCallback(
    (targetFolder: SyncTaskTreeNode) => {
      if (dragOverFolderId === targetFolder.id) {
        setDragOverFolderId(null);
      }
    },
    [dragOverFolderId],
  );

  const handleDrop = useCallback(
    async (targetFolder: SyncTaskTreeNode) => {
      setDragOverFolderId(null);
      if (!draggingNodeId || draggingNodeId === targetFolder.id) {return;}
      const draggedNode = findTreeNode(tree, draggingNodeId);
      if (!draggedNode) {return;}
      if (draggedNode.parent_id === targetFolder.id) {return;}
      if (
        draggedNode.node_type === 'folder' &&
        isTreeDescendant(tree, draggedNode.id, targetFolder.id)
      ) {
        toast.error(t('cannotMoveToChild'));
        return;
      }
      if (hasDuplicateWorkspaceName(tree, targetFolder.id, draggedNode.name, draggedNode.id)) {
        toast.error(t('duplicateWorkspaceName'));
        return;
      }
      try {
        const current = await services.sync.getTask(draggedNode.id);
        await services.sync.updateTask(draggedNode.id, {
          parent_id: targetFolder.id,
          node_type: current.node_type,
          name: current.name,
          description: current.description,
          cluster_id: current.cluster_id,
          content_format: current.content_format,
          content: current.content,
          definition: current.definition,
        });
        toast.success(t('moveCompleted'));
        setDraggingNodeId(null);
        setExpandedFolderIds((prev) =>
          prev.includes(targetFolder.id) ? prev : [...prev, targetFolder.id],
        );
        await loadWorkspace(draggedNode.id);
      } catch (error) {
        toast.error(
          error instanceof Error ? error.message : t('operationFailed'),
        );
      } finally {
        setDraggingNodeId(null);
        setDragOverFolderId(null);
      }
    },
    [draggingNodeId, loadWorkspace, t, tree],
  );

  const handleDragEnd = useCallback(() => {
    setDraggingNodeId(null);
    setDragOverFolderId(null);
  }, []);

  const handleSelectNode = async (node: SyncTaskTreeNode) => {
    setSelectedTreeNodeId(node.id);
    if (node.node_type === 'folder') {
      return;
    }
    setSelectedNodeId(node.id);
    if (overlaySidebars) {
      setIsLeftSidebarCollapsed(true);
    }
    applyDraftOrLoadedState(
      node.id,
      extractEditorStateFromTreeNode(node),
      extractVariableRowsFromDefinition(node.definition || {}),
      'tree',
    );
    syncOpenTabs(node);
    setDagResult(null);
    setJobs([]);
    setSelectedJobId(null);
    setBottomConsoleTab('jobs');
    try {
      const task = await services.sync.getTask(node.id);
      const loadedEditor = extractEditorState(task);
      const loadedRows = extractVariableRowsFromDefinition(
        task.definition || {},
      );
      const usedDraft = applyDraftOrLoadedState(
        node.id,
        loadedEditor,
        loadedRows,
        'task',
      );
      if (!usedDraft) {
        markEditorDraft(node.id, loadedEditor, loadedRows, false);
      }
      syncOpenTabs(task);
      await loadJobs(node.id);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('loadFileFailed'));
    }
  };

  const handleSelectTab = async (taskId: number) => {
    setSelectedNodeId(taskId);
    setSelectedTreeNodeId(taskId);
    const treeTask = findTreeNode(tree, taskId);
    if (treeTask && treeTask.node_type === 'file') {
      applyDraftOrLoadedState(
        taskId,
        extractEditorStateFromTreeNode(treeTask),
        extractVariableRowsFromDefinition(treeTask.definition || {}),
        'tree',
      );
      setJobs([]);
      setSelectedJobId(null);
    }
    try {
      const task = await services.sync.getTask(taskId);
      const loadedEditor = extractEditorState(task);
      const loadedRows = extractVariableRowsFromDefinition(
        task.definition || {},
      );
      const usedDraft = applyDraftOrLoadedState(
        taskId,
        loadedEditor,
        loadedRows,
        'task',
      );
      if (!usedDraft) {
        markEditorDraft(taskId, loadedEditor, loadedRows, false);
      }
      await loadJobs(taskId);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('loadFileFailed'));
    }
  };

  useEffect(() => {
    selectNodeRef.current = handleSelectNode;
  });

  useEffect(() => {
    const link = parseJobDeepLink(searchParams);
    if (!link) {
      return;
    }
    const key = `${link.taskId}:${link.jobId ?? 0}`;
    if (appliedDeepLinkKeyRef.current === key) {
      return;
    }
    const node = findTreeNode(tree, link.taskId);
    if (!node || node.node_type !== 'file') {
      if (!loading) {
        appliedDeepLinkKeyRef.current = key;
        toast.warning(tAlert('deepLinkTaskNotFound', {id: link.taskId}));
      }
      return;
    }
    appliedDeepLinkKeyRef.current = key;
    deepLinkRef.current = link;
    void selectNodeRef.current?.(node);
  }, [searchParams, tree, loading, tAlert]);

  useEffect(() => {
    if (parseJobDeepLink(searchParams) || loading) {
      return;
    }
    const rawJob = searchParams.get('job')?.trim() ?? '';
    if (!/^\d+$/.test(rawJob)) {
      return;
    }
    const jobId = Number(rawJob);
    if (!Number.isSafeInteger(jobId) || jobId <= 0) {
      return;
    }
    const key = `job:${jobId}`;
    if (appliedDeepLinkKeyRef.current === key) {
      return;
    }
    appliedDeepLinkKeyRef.current = key;
    let cancelled = false;
    void (async () => {
      try {
        const job = await services.sync.getJob(jobId);
        if (cancelled) {
          return;
        }
        if (job?.source === 'external' || !job?.task_id) {
          router.replace(`/dashboard?tab=list&job=${jobId}`);
          return;
        }
        const node = findTreeNode(tree, job.task_id);
        if (!node || node.node_type !== 'file') {
          if (!cancelled) {
            toast.warning(tAlert('deepLinkTaskNotFound', {id: job.task_id}));
          }
          return;
        }
        const ancestorFolderIds: number[] = [];
        let cursor = node.parent_id ? findTreeNode(tree, node.parent_id) : null;
        while (cursor) {
          if (cursor.node_type === 'folder') {
            ancestorFolderIds.unshift(cursor.id);
          }
          cursor = cursor.parent_id
            ? findTreeNode(tree, cursor.parent_id)
            : null;
        }
        setExpandedFolderIds((current) =>
          Array.from(new Set([...current, ...ancestorFolderIds])),
        );
        deepLinkRef.current = {taskId: job.task_id, jobId: job.id};
        await selectNodeRef.current?.(node);
      } catch {
        if (!cancelled) {
          toast.warning(tAlert('deepLinkJobNotFound', {id: jobId}));
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [router, searchParams, tree, loading, tAlert]);

  const handleCloseTab = async (taskId: number) => {
    setOpenTabs((current) => current.filter((tab) => tab.id !== taskId));
    if (selectedNodeId !== taskId) {
      return;
    }
    const remaining = openTabs.filter((tab) => tab.id !== taskId);
    const nextTab = remaining[remaining.length - 1];
    if (nextTab) {
      await handleSelectTab(nextTab.id);
    } else {
      setSelectedNodeId(null);
      setSelectedTreeNodeId(selectedFolder?.id ?? null);
      setEditor(EMPTY_EDITOR);
      setCustomVariableRows(extractVariableRowsFromDefinition({}));
      setJobs([]);
      setSelectedJobId(null);
    }
  };

  const handleCloseOtherTabs = (keepTaskId: number) => {
    setOpenTabs((current) => current.filter((tab) => tab.id === keepTaskId));
    if (selectedNodeId !== keepTaskId) {
      void handleSelectTab(keepTaskId);
    }
  };

  const handleCloseAllTabs = () => {
    setOpenTabs([]);
    setSelectedNodeId(null);
    setSelectedTreeNodeId(selectedFolder?.id ?? null);
    setEditor(EMPTY_EDITOR);
    setCustomVariableRows(extractVariableRowsFromDefinition({}));
    setJobs([]);
    setSelectedJobId(null);
  };

  const handleSave = async () => {
    if (editor.id && !editor.canEdit) {
      toast.error(t('readOnlySaveTooltip'));
      throw new Error(t('readOnlySaveTooltip'));
    }
    await persistCurrentFile(false);
  };

  const handleToolbarSave = async () => {
    if (saveAck === 'pending' || draftSaveStatus === 'saving') {
      return;
    }
    setSaveAck('pending');
    try {
      await handleSave();
    } catch {
    } finally {
      setSaveAck('idle');
    }
  };

  const handleOpenPublishDialog = () => {
    warnLocalConflicts();
    if (editor.id && !editor.canEdit) {
      toast.error(t('readOnlySaveTooltip'));
      return;
    }
    if (!editor.name.trim()) {
      toast.error(t('fileNameRequired'));
      return;
    }
    setPublishComment('');
    setPublishDialogOpen(true);
  };

  const handleConfirmPublish = async () => {
    if (publishing) {
      return;
    }
    setPublishing(true);
    try {
      const task = await persistCurrentFile(false);
      if (!task) {
        return;
      }
      await services.sync.publishTask(task.id, {
        comment: publishComment.trim() || 'publish from data sync studio',
      });
      const refreshedTask = await services.sync.getTask(task.id);
      const savedEditor = extractEditorState(refreshedTask);
      setEditor(savedEditor);
      setTree((current) => patchTreeNode(current, refreshedTask));
      await loadVersions(task.id);
      setPublishDialogOpen(false);
      toast.success(t('publishVersionSuccess'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('publishVersionFailed'),
      );
    } finally {
      setPublishing(false);
    }
  };

  const runPreflightValidation = async (
    taskId: number,
    actionLabel: string,
    draft?: ReturnType<typeof buildTaskPayload>,
  ) => {
    const result = await services.sync.validateTask(
      taskId,
      draft ? {draft} : {},
    );
    if (!result.valid) {
      if (!analysisCancelRequestedRef.current) {
        setValidationSource('validate');
        setValidationTitle(
          t('preflightValidationTitle', {action: actionLabel}),
        );
        setValidationResult(result);
        setValidationOpen(true);
      }
      return false;
    }
    return true;
  };

  const ensureDraftActionContext = useCallback(
    (actionLabel: string) => {
      if (!editor.id) {
        toast.error(t('saveBeforeAction', {action: actionLabel}));
        return null;
      }
      const customVariableError = validateCustomVariableRows(
        customVariableRowsRef.current,
        t,
      );
      if (customVariableError) {
        toast.error(customVariableError);
        return null;
      }
      return {taskId: editor.id, draft: buildTaskPayload()};
    },
    [buildTaskPayload, editor.id, t],
  );

  const handleBuildDag = async () => {
    const actionContext = ensureDraftActionContext(t('dagActionLabel'));
    if (!actionContext) {
      return;
    }
    beginAnalysis('dag');
    try {
      const passed = await runPreflightValidation(
        actionContext.taskId,
        t('dagActionLabel'),
        actionContext.draft,
      );
      if (!passed) {
        endAnalysis();
        return;
      }
      await launchAnalysis(() =>
        services.sync.startDagAnalysis(actionContext.taskId, {
          draft: actionContext.draft,
        }),
      );
    } catch (error) {
      if (!analysisCancelRequestedRef.current) {
        showAnalysisError('dag', error);
      }
      endAnalysis();
    }
  };

  const handleTestConnections = async () => {
    if (editor.id && !editor.canEdit) {
      toast.error(t('readOnlyTestConnTooltip'));
      return;
    }
    const actionContext = ensureDraftActionContext(t('testConnections'));
    if (!actionContext) {
      return;
    }
    beginAnalysis('test_connections');
    try {
      await launchAnalysis(() =>
        services.sync.startConnectionTest(actionContext.taskId, {
          draft: actionContext.draft,
        }),
      );
    } catch (error) {
      if (!analysisCancelRequestedRef.current) {
        showAnalysisError('test_connections', error);
      }
      endAnalysis();
    }
  };

  const beginAnalysis = (kind: AnalysisPendingKind) => {
    analysisSourceRef.current?.close();
    analysisSourceRef.current = null;
    analysisCancelRequestedRef.current = false;
    analysisGenerationRef.current += 1;
    setAnalysisCancelRequested(false);
    setActionPending(kind);
    analysisStartedAtRef.current = Date.now();
    setAnalysisElapsed(0);
    setAnalysis(null);
  };

  const launchAnalysis = async (
    start: () => Promise<SyncAnalysisSnapshot>,
  ) => {
    const generation = analysisGenerationRef.current;
    const started = await start();
    if (generation !== analysisGenerationRef.current) {
      void services.sync.cancelAnalysis(started.analysis_id).catch(() => {});
      return;
    }
    setAnalysis(started);
    if (analysisCancelRequestedRef.current) {
      await requestAnalysisCancellation(started, true);
      return;
    }
    if (isAnalysisTerminal(started.status)) {
      finishAnalysis(started);
      return;
    }
    subscribeAnalysis(started.analysis_id);
  };

  const isAnalysisTerminal = (status: string) =>
    status === 'succeeded' || status === 'failed' || status === 'cancelled';

  const endAnalysis = () => {
    analysisSourceRef.current?.close();
    analysisSourceRef.current = null;
    analysisCancelRequestedRef.current = false;
    analysisGenerationRef.current += 1;
    setAnalysisCancelRequested(false);
    setAnalysis(null);
    setActionPending((current) =>
      current === 'test_connections' || current === 'dag' ? null : current,
    );
  };

  const showAnalysisError = (kind: AnalysisPendingKind, error: unknown) => {
    if (kind === 'dag') {
      setDagResult(null);
      setDagError(
        formatSyncUserFacingError(error, t('dagParseFailedTitle'), t),
      );
      setDagOpen(true);
      return;
    }
    const uiError = formatSyncUserFacingError(
      error,
      t('testConnectionsFailedTitle'),
      t,
    );
    setValidationSource('connection_test');
    setValidationTitle(uiError.title);
    setValidationResult({
      valid: false,
      errors: [uiError.description],
      warnings: [],
      summary: uiError.title,
    });
    setValidationOpen(true);
  };

  const finishAnalysis = (snapshot: SyncAnalysisSnapshot) => {
    endAnalysis();
    const kind: AnalysisPendingKind =
      snapshot.kind === 'dag' ? 'dag' : 'test_connections';
    if (snapshot.status === 'cancelled') {
      toast.info(
        kind === 'dag' ? t('dagAnalysisCancelled') : t('connectionTestCancelled'),
      );
      return;
    }
    if (kind === 'dag') {
      if (snapshot.status !== 'succeeded' || !snapshot.dag) {
        showAnalysisError(
          kind,
          new Error(snapshot.error || t('dagParseFailedTitle')),
        );
        return;
      }
      setDagResult(snapshot.dag);
      setDagError(null);
      setDagOpen(true);
      toast.success(t('dagGenerated'));
      return;
    }
    if (!snapshot.result) {
      showAnalysisError(
        kind,
        new Error(snapshot.error || t('testConnectionsFailedTitle')),
      );
      return;
    }
    setValidationSource('connection_test');
    setValidationTitle(t('testConnections'));
    setValidationResult(snapshot.result);
    setValidationOpen(true);
  };

  const resolveValidationCheckLine = useCallback(
    (check: SyncValidationCheck) => findCheckEditorLine(editor.content, check),
    [editor.content],
  );

  const focusEditorLine = useCallback((lineNumber: number) => {
    const editorInstance = editorInstanceRef.current;
    const monaco = monacoInstanceRef.current;
    if (!editorInstance || !monaco) {
      return;
    }
    const model = editorInstance.getModel?.();
    const maxColumn = model?.getLineMaxColumn?.(lineNumber) ?? 1;
    editorInstance.revealLineInCenter?.(lineNumber);
    editorInstance.setSelection?.(
      new monaco.Selection(lineNumber, 1, lineNumber, maxColumn),
    );
    editorInstance.focus?.();
  }, []);

  const handleLocateValidationCheck = useCallback(
    (_check: SyncValidationCheck, lineNumber: number) => {
      pendingLocateLineRef.current = lineNumber;
      setValidationOpen(false);
      window.requestAnimationFrame(() => {
        if (pendingLocateLineRef.current === lineNumber) {
          pendingLocateLineRef.current = null;
          focusEditorLine(lineNumber);
        }
      });
    },
    [focusEditorLine],
  );

  const subscribeAnalysis = (analysisId: string) => {
    analysisSourceRef.current?.close();
    const source = new EventSource(
      services.sync.getAnalysisEventsUrl(analysisId),
    );
    analysisSourceRef.current = source;
    source.addEventListener('snapshot', (event) => {
      const snapshot = JSON.parse(
        (event as MessageEvent<string>).data,
      ) as SyncAnalysisSnapshot;
      if (isAnalysisTerminal(snapshot.status)) {
        source.close();
        finishAnalysis(snapshot);
        return;
      }
      setAnalysis(snapshot);
    });
    source.onerror = () => {
      if (source.readyState !== EventSource.CLOSED) {
        return;
      }
      if (analysisSourceRef.current !== source) {
        return;
      }
      services.sync
        .getAnalysis(analysisId)
        .then((snapshot) => {
          if (isAnalysisTerminal(snapshot.status)) {
            finishAnalysis(snapshot);
            return;
          }
          subscribeAnalysis(analysisId);
        })
        .catch((error: unknown) => {
          showAnalysisError(
            actionPendingRef.current === 'dag' ? 'dag' : 'test_connections',
            error,
          );
          endAnalysis();
        });
    };
  };

  const requestAnalysisCancellation = async (
    current: SyncAnalysisSnapshot,
    subscribeAfterwards = false,
  ) => {
    const generation = analysisGenerationRef.current;
    try {
      const snapshot = await services.sync.cancelAnalysis(current.analysis_id);
      if (generation !== analysisGenerationRef.current) {
        return;
      }
      if (isAnalysisTerminal(snapshot.status)) {
        finishAnalysis(snapshot);
        return;
      }
      setAnalysis(snapshot);
      if (subscribeAfterwards) {
        subscribeAnalysis(snapshot.analysis_id);
      }
    } catch (error) {
      if (generation !== analysisGenerationRef.current) {
        return;
      }
      analysisCancelRequestedRef.current = false;
      setAnalysisCancelRequested(false);
      toast.error(
        formatSyncUserFacingError(
          error,
          current.kind === 'dag'
            ? t('dagParseFailedTitle')
            : t('testConnectionsFailedTitle'),
          t,
        ).description,
      );
      if (subscribeAfterwards) {
        subscribeAnalysis(current.analysis_id);
      }
    }
  };

  const handleCancelAnalysis = async () => {
    analysisCancelRequestedRef.current = true;
    setAnalysisCancelRequested(true);
    if (!analysis) {
      return;
    }
    await requestAnalysisCancellation(analysis);
  };

  const showBlockingJob = async (error: unknown, taskId: number) => {
    const {status, message} = toObject(error);
    if (status !== 409 || typeof message !== 'string' || !/task already has an active job/i.test(message)) {
      return false;
    }
    const jobId = Number(/job #(\d+)/i.exec(message)?.[1]);
    const matches = (job: SyncJobSummary) =>
      job.task_id === taskId && job.run_type !== 'preview' && isForceStoppable(job);
    const job = Number.isSafeInteger(jobId) && jobId > 0
      ? await services.sync.getJob(jobId).catch(() => null)
      : await services.sync.listJobs({task_id: taskId, current: 1, size: 50})
          .then(({items}) => items.find(matches)).catch(() => null);
    if (currentTask.current !== taskId || !job || !matches(job) || (jobId > 0 && job.id !== jobId)) {
      return false;
    }
    setJobs((prev) => [job, ...prev.filter((row) => row.id !== job.id)]);
    setSelectedJobId(job.id);
    setBottomConsoleTab('jobs');
    toast.warning(t('waitForActiveRun'));
    return true;
  };

  const handlePreview = async () => {
    if (previewUnsupportedByCluster) {
      toast.warning(t('previewUnsupportedAppTemplate'));
      return;
    }
    if (editor.id && !editor.canRun) {
      toast.error(t('readOnlyPreviewTooltip'));
      return;
    }
    if (hasActiveRun || hasActivePreview) {
      toast.error(t('waitForActiveRun'));
      return;
    }
    const currentLimit = Number(toObject(editor.definition).preview_row_limit);
    setPreviewRunDialog({
      open: true,
      rowLimit: String(currentLimit > 0 ? Math.min(currentLimit, 10000) : 100),
      timeoutMinutes: String(
        Number(toObject(editor.definition).preview_timeout_minutes) > 0
          ? Math.min(
              Number(toObject(editor.definition).preview_timeout_minutes),
              24 * 60,
            )
          : 10,
      ),
    });
  };

  const handleConfirmPreview = async () => {
    const parsedRowLimit = Number(previewRunDialog.rowLimit);
    const normalizedRowLimit =
      Number.isFinite(parsedRowLimit) && parsedRowLimit > 0
        ? Math.min(Math.floor(parsedRowLimit), 10000)
        : 100;
    const parsedTimeoutMinutes = Number(previewRunDialog.timeoutMinutes);
    const normalizedTimeoutMinutes =
      Number.isFinite(parsedTimeoutMinutes) && parsedTimeoutMinutes > 0
        ? Math.min(Math.floor(parsedTimeoutMinutes), 24 * 60)
        : 10;
    const nextDefinition = {
      ...editor.definition,
      preview_mode: 'unified',
      preview_row_limit: normalizedRowLimit,
      preview_timeout_minutes: normalizedTimeoutMinutes,
    };
    setEditor((prev) => ({...prev, definition: nextDefinition}));
    setPreviewRunDialog((current) => ({...current, open: false}));
    if (!editor.id) {
      toast.error(t('saveBeforeAction', {action: t('previewActionLabel')}));
      return;
    }
    const baseDraft = buildTaskPayload();
    const draft = {
      ...baseDraft,
      definition: {
        ...toObject(baseDraft.definition),
        preview_row_limit: normalizedRowLimit,
        preview_timeout_minutes: normalizedTimeoutMinutes,
      },
    };
    if (!beginPendingAction('preview')) {
      return;
    }
    try {
      const job = await services.sync.previewTask(editor.id, {
        row_limit: normalizedRowLimit,
        timeout_minutes: normalizedTimeoutMinutes,
        draft,
      });
      await loadJobs(editor.id);
      retainJob(job);
      setSelectedJobId(job.id);
      setBottomConsoleTab('preview');
      toast.success(t('previewSubmitted'));
    } catch (error) {
      if (await showBlockingJob(error, editor.id)) {
        return;
      }
      setActionError(
        formatSyncUserFacingError(error, t('previewFailed'), t, {preview: true}),
      );
    } finally {
      endPendingAction('preview');
    }
  };

  const handleRun = async (recovery?: {
    sourceJobId: number;
    restoreMode?: SyncRestoreMode;
  }) => {
    if (editor.id && !editor.canRun) {
      toast.error(t('readOnlyRunTooltip'));
      return;
    }
    if (hasActiveRun || hasActivePreview) {
      toast.error(t('waitForActiveRun'));
      return;
    }
    warnLocalConflicts();
    const actionLabel = recovery
      ? t('recoverActionLabel')
      : t('runActionLabel');
    const actionContext = ensureDraftActionContext(actionLabel);
    if (!actionContext) {
      return;
    }
    const pendingKind: PendingActionKind = recovery ? 'recover' : 'run';
    if (!beginPendingAction(pendingKind)) {
      return;
    }
    try {
      if (recovery && !recovery.sourceJobId) {
        throw new Error(t('noRecoverSource'));
      }
      let draft: typeof actionContext.draft | undefined = actionContext.draft;
      const saved = draft.cluster_id
        ? null
        : await services.sync.getTask(actionContext.taskId);
      const targetId = draft.cluster_id || saved?.cluster_id;
      const target = targetId
        ? await services.cluster.getCluster(targetId).catch(() => null)
        : null;
      if (
        !isRunEditorCurrent(editor) ||
        (targetId && (target?.id !== targetId || target.config_error))
      ) {
        toast.error(t('targetCheckFailed'));
        return;
      }
      if (target && isProduction(target)) {
        const task = saved ?? (await services.sync.getTask(actionContext.taskId));
        if (
          !isRunEditorCurrent(editor) ||
          needsPublish ||
          task.cluster_id !== target.id ||
          task.status !== 'published' ||
          task.unpublished_changes ||
          task.current_version !== editor.currentVersion
        ) {
          toast.error(t('publishBeforeRun'));
          return;
        }
        if (
          !(await production.confirm(recovery ? 'recover' : 'run', [
            {
              cluster: target.name,
              id: task.id,
              version: task.current_version,
            },
          ]))
        ) {
          return;
        }
        if (!isRunEditorCurrent(editor)) {
          toast.error(t('targetCheckFailed'));
          return;
        }
        draft = undefined;
      }
      const parameters = Object.fromEntries(
        Object.entries(runtimeParameters).filter(
          ([key]) =>
            detectedVariables.includes(key) &&
            !isReservedBuiltinVariableKey(key),
        ),
      );
      if (!recovery) {
        setRuntimeParameters({});
      }
      const job = recovery
        ? await services.sync.recoverJob(
            recovery.sourceJobId,
            buildRecoverRequest(recovery.restoreMode, draft),
          )
        : await services.sync.submitTask(actionContext.taskId, {
            draft,
            ...(Object.keys(parameters).length ? {variables: parameters} : {}),
          });
      await loadJobs(actionContext.taskId);
      retainJob(job);
      setSelectedJobId(job.id);
      setBottomConsoleTab('jobs');
      if (isSubmitOutcomeUnknown(job)) {
        toast.warning(
          recovery
            ? t('recoverOutcomeUnknownToast')
            : t('submitOutcomeUnknownToast'),
        );
      } else {
        toast.success(recovery ? t('recoverSubmitted') : t('runSubmitted'));
      }
    } catch (error) {
      if (!(await showBlockingJob(error, actionContext.taskId))) {
        setActionError(formatSyncUserFacingError(error, t('runFailed'), t));
      }
    } finally {
      endPendingAction(pendingKind);
    }
  };

  const handleCancelJob = async (jobId: number, stopWithSavepoint = false) => {
    if (!beginPendingAction('stop')) {
      return;
    }
    try {
      const cancelled = await services.sync.cancelJob(jobId, {
        stop_with_savepoint: stopWithSavepoint,
      });
      await loadJobs(editor.id || null);
      if (isCancelOutcomeUnknown(cancelled)) {
        toast.warning(t('cancelOutcomeUnknownToast'));
      } else {
        toast.success(
          stopWithSavepoint ? t('savepointStopTriggered') : t('taskStopped'),
        );
      }
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('cancelTaskFailed'),
      );
    } finally {
      endPendingAction('stop');
    }
  };

  const requestActiveJobStop = (action: 'stop' | 'savepointStop') => {
    const activeJob =
      selectedJob &&
      isJobLifecycleActive(getDisplayJobLifecycleStatus(selectedJob))
        ? selectedJob
        : activeJobs[0];
    if (!activeJob) {
      toast.error(t('noActiveJob'));
      return;
    }
    setPendingJobAction({scope: 'single', action, jobId: activeJob.id});
  };

  const handleRecoverFromHistory = (
    jobId: number,
    restoreMode?: SyncRestoreMode,
  ) => {
    if (!beginPendingAction('recover')) {
      return;
    }
    void (async () => {
      try {
        const job = await services.sync.recoverJob(
          jobId,
          buildRecoverRequest(restoreMode),
        );
        if (editor.id) {
          await loadJobs(editor.id);
        }
        retainJob(job);
        setSelectedJobId(job.id);
        setBottomConsoleTab('jobs');
        toast.success(t('recoverSubmitted'));
      } catch (error) {
        setActionError(
          formatSyncUserFacingError(error, t('recoverActionLabel'), t),
        );
      } finally {
        endPendingAction('recover');
      }
    })();
  };

  const confirmJobAction = async (options?: JobBulkRunOptions) => {
    const pending = pendingJobAction;
    setPendingJobAction(null);
    if (!pending) {
      return;
    }
    if (pending.scope !== 'draft') {
      const targets =
        pending.scope === 'bulk'
          ? pending.jobs.filter((job) =>
              canApplyJobBulkAction(pending.action, job, options),
            )
          : pending.action === 'recover'
            ? [pending.job]
            : [pending.row ?? knownJobs.get(pending.jobId)].filter(
                (row): row is SyncJobSummary => !!row,
              );
      if (
        !targets.length ||
        !(await production.confirmJobs(pending.action, targets))
      ) {
        return;
      }
    }
    if (pending.scope === 'bulk') {
      pending.jobs.forEach(retainJob);
      void jobBulk
        .run(pending.action, pending.jobs, options)
        .then((outcome) => {
          void loadJobs(editor.id || null);
          setJobTableSelection(new Set(outcome.failures.map(({id}) => id)));
        });
      return;
    }
    if (pending.action === 'recover') {
      if (pending.scope === 'draft') {
        void handleRun({
          sourceJobId: pending.job.id,
          restoreMode: options?.restoreMode,
        });
      } else {
        retainJob(pending.job);
        handleRecoverFromHistory(pending.job.id, options?.restoreMode);
      }
      return;
    }
    if (pending.row) {
      retainJob(pending.row);
    }
    void handleCancelJob(pending.jobId, pending.action === 'savepointStop');
  };

  const updateEditorDefinition = (
    updater: (prevDefinition: Record<string, unknown>) => Record<string, unknown>,
  ) => {
    setEditor((prev) => {
      const next = {
        ...prev,
        definition: updater(prev.definition || {}),
      };
      if (next.id) {
        markEditorDraft(next.id, next, customVariableRowsRef.current, true);
      }
      return next;
    });
  };

  const handleAnalysisParallelismChange = (value: number | null) => {
    updateEditorDefinition((def) => {
      const next = {...def};
      if (value === null) {
        delete next.analysis_parallelism;
      } else {
        next.analysis_parallelism = value;
      }
      return next;
    });
  };

  const handleExecutionModeChange = (value: ExecutionMode) => {
    updateEditorDefinition((def) => ({
      ...def,
      execution_mode: value,
    }));
  };

  const handleObservabilityModeChange = (value: ObservabilityMode) => {
    updateEditorDefinition((def) => ({
      ...def,
      observability: value,
    }));
  };

  const handleTaskTimeoutChange = (key: TaskTimeoutKey, minutes: number | null) => {
    updateEditorDefinition((def) => {
      const next = {...def};
      if (minutes === null) {
        delete next[key];
      } else {
        next[key] = minutes;
      }
      return next;
    });
  };

  const handleAppOverridesChange = (
    overrides: Record<string, unknown> | null,
  ) => {
    updateEditorDefinition((def) => {
      const next = {...def};
      if (!overrides || Object.keys(overrides).length === 0) {
        delete next['k8s_application'];
      } else {
        next['k8s_application'] = overrides;
      }
      return next;
    });
  };

  const handleClusterChange = (value: string) => {
    if (editor.id && !editor.canEdit) {
      return;
    }
    const next = value === '0' || value === '__empty__' ? '' : value;
    if (next) {
      rememberPreferredClusterId(next);
    }
    const target = clusters.find((cluster) => String(cluster.id) === next);
    if (!getClusterCapabilitiesFromCluster(target).isK8sAppTemplate) {
      handleAppOverridesChange(null);
    }
    updateEditor('clusterId', next);
  };

  const handleJobCleanupChange = (value: SyncTaskJobCleanup | null) => {
    const next = {...editor.definition};
    if (value === null) {
      delete next.job_cleanup;
    } else {
      next.job_cleanup = {...value};
    }
    updateEditor('definition', next);
  };

  const handleScheduleDraftChange = (value: TaskScheduleValue) => {
    setScheduleDraft(value);
  };

  const handleConfirmScheduleDialog = () => {
    handleScheduleChange(scheduleDraft);
    setScheduleDialogOpen(false);
  };

  const handleScheduleChange = (value: TaskScheduleValue) => {
    updateEditor('definition', {
      ...editor.definition,
      schedule: {
        enabled: value.enabled,
        cron_expr: value.cron_expr,
        timezone: value.timezone,
      },
    });
  };

  const syncCustomVariablesToEditor = useCallback(
    (rows: VariableRow[]) => {
      setCustomVariableRows(rows);
      customVariableRowsRef.current = rows;
      const nextDefinition = {
        ...editor.definition,
        custom_variables: fromVariableRows(rows),
        custom_variable_types: fromVariableTypes(rows),
      };
      const nextEditor = {...editor, definition: nextDefinition};
      setEditor(nextEditor);
      if (nextEditor.id) {
        markEditorDraft(nextEditor.id, nextEditor, rows, true);
      }
    },
    [editor, markEditorDraft],
  );

  const handleOpenCreateCustomVariable = useCallback(() => {
    setEditingCustomVariable(null);
    setCustomVariableDialogOpen(true);
  }, []);

  const handleOpenEditCustomVariable = useCallback((item: VariableRow) => {
    setEditingCustomVariable(item);
    setCustomVariableDialogOpen(true);
  }, []);

  const handleSaveCustomVariable = useCallback(
    async (payload: {
      key: string;
      value: string;
      type: 'string' | 'secret';
      description?: string;
    }) => {
      let nextRows: VariableRow[];
      const isEditing = Boolean(editingCustomVariable);
      if (editingCustomVariable) {
        nextRows = customVariableRows.map((row) =>
          row.id === editingCustomVariable.id
            ? {
                ...row,
                key: payload.key.trim(),
                value: payload.value,
                type: payload.type,
                description: payload.description,
              }
            : row,
        );
      } else {
        const newRow: VariableRow = {
          id: `custom-var-${Date.now()}`,
          key: payload.key.trim(),
          value: payload.value,
          type: payload.type,
          description: payload.description,
        };
        nextRows = [...customVariableRows, newRow];
      }
      syncCustomVariablesToEditor(nextRows);
      setCustomVariableDialogOpen(false);
      setEditingCustomVariable(null);

      if (editor.id) {
        try {
          const taskPayload = {
            ...buildTaskPayload(),
            definition: {
              ...editor.definition,
              custom_variables: fromVariableRows(nextRows),
              custom_variable_types: fromVariableTypes(nextRows),
            },
          };
          const updatedTask = await services.sync.updateTask(
            editor.id,
            taskPayload,
          );
          const savedEditor = extractEditorState(updatedTask);
          const savedRows = extractVariableRowsFromDefinition(
            updatedTask.definition || {},
          );
          setEditor(savedEditor);
          setCustomVariableRows(savedRows);
          customVariableRowsRef.current = savedRows;
          markEditorDraft(updatedTask.id, savedEditor, savedRows, false);
          setTree((current) => patchTreeNode(current, updatedTask));
          toast.success(
            isEditing ? t('customVariableUpdated') : t('customVariableCreated'),
          );
        } catch (err) {
          toast.error(err instanceof Error ? err.message : t('saveFileFailed'));
        }
      } else {
        toast.success(
          isEditing ? t('customVariableUpdated') : t('customVariableCreated'),
        );
      }
    },
    [
      buildTaskPayload,
      customVariableRows,
      editingCustomVariable,
      editor,
      markEditorDraft,
      syncCustomVariablesToEditor,
      t,
    ],
  );

  const handleDeleteCustomVariable = useCallback(
    async (rowId: string) => {
      const nextRows = customVariableRows.filter((row) => row.id !== rowId);
      syncCustomVariablesToEditor(nextRows);
      if (editingCustomVariable?.id === rowId) {
        setEditingCustomVariable(null);
        setCustomVariableDialogOpen(false);
      }

      if (editor.id) {
        try {
          const taskPayload = {
            ...buildTaskPayload(),
            definition: {
              ...editor.definition,
              custom_variables: fromVariableRows(nextRows),
              custom_variable_types: fromVariableTypes(nextRows),
            },
          };
          const updatedTask = await services.sync.updateTask(
            editor.id,
            taskPayload,
          );
          const savedEditor = extractEditorState(updatedTask);
          const savedRows = extractVariableRowsFromDefinition(
            updatedTask.definition || {},
          );
          setEditor(savedEditor);
          setCustomVariableRows(savedRows);
          customVariableRowsRef.current = savedRows;
          markEditorDraft(updatedTask.id, savedEditor, savedRows, false);
          setTree((current) => patchTreeNode(current, updatedTask));
          toast.success(t('customVariableDeleted'));
        } catch (err) {
          toast.error(err instanceof Error ? err.message : t('operationFailed'));
        }
      } else {
        toast.success(t('customVariableDeleted'));
      }
    },
    [
      buildTaskPayload,
      customVariableRows,
      editingCustomVariable,
      editor,
      markEditorDraft,
      syncCustomVariablesToEditor,
      t,
    ],
  );

  const handleSaveGlobalVariable = async (
    item: SyncGlobalVariable | null,
    payload: ReplaceSharedVariableRequest,
  ) => {
    try {
      if (isReservedBuiltinVariableKey(payload.key)) {
        throw new Error(
          t('reservedBuiltinVariableKey', {key: `{{${payload.key.trim()}}}`}),
        );
      }
      await services.sync.replaceSharedVariable(payload);
      toast.success(t(item ? 'globalVariableUpdated' : 'globalVariableCreated'));
      setGlobalVariableDialogOpen(false);
      setEditingGlobalVariable(null);
      await loadGlobalVariables();
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('saveGlobalVariableFailed'),
      );
      throw error;
    }
  };

  const handleOpenCreateGlobalVariable = useCallback(() => {
    setEditingGlobalVariable(null);
    setGlobalVariableDialogOpen(true);
  }, []);

  const handleOpenEditGlobalVariable = useCallback(
    (item: SyncGlobalVariable) => {
      setEditingGlobalVariable(item);
      setGlobalVariableDialogOpen(true);
    },
    [],
  );

  const handleCopyVariableReference = useCallback(
    (key: string) => {
      void copyToClipboard(
        `{{${key}}}`,
        t('referenceCopied', {key: `{{${key}}}`}),
      );
    },
    [t],
  );

  const handleDeleteGlobalVariable = async (id: number) => {
    try {
      await services.sync.deleteGlobalVariable(id);
      toast.success(t('globalVariableDeleted'));
      if (editingGlobalVariable?.id === id) {
        setEditingGlobalVariable(null);
        setGlobalVariableDialogOpen(false);
      }
      if (globalVariables.length === (globalVariablePage - 1) * 8 + 1 && globalVariablePage > 1) {
        setGlobalVariablePage((current) => Math.max(1, current - 1));
      }
      await loadGlobalVariables();
    } catch (error) {
      toast.error(
        error instanceof Error
          ? error.message
          : t('deleteGlobalVariableFailed'),
      );
    }
  };

  const copyToClipboard = async (value: string, successText: string) => {
    try {
      await writeClipboard(value);
      toast.success(successText);
    } catch {
      toast.error(t('copyFailed'));
    }
  };

  const handleRollbackVersion = async (versionId: number) => {
    if (!editor.id) {
      return;
    }
    try {
      const task = await services.sync.rollbackVersion(editor.id, versionId);
      const rolledEditor = extractEditorState(task);
      const rolledRows = extractVariableRowsFromDefinition(
        task.definition || {},
      );
      setEditor(rolledEditor);
      setCustomVariableRows(rolledRows);
      markEditorDraft(task.id, rolledEditor, rolledRows, false);
      setTree((current) => patchTreeNode(current, task));
      await loadVersions(task.id);
      toast.success(t('rollbackVersionSuccess'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('rollbackVersionFailed'),
      );
    }
  };

  const handleDeleteVersion = async (versionId: number) => {
    if (!editor.id) {
      return;
    }
    try {
      await services.sync.deleteVersion(editor.id, versionId);
      if (versions.length === 1 && versionPage > 1) {
        setVersionPage((current) => Math.max(1, current - 1));
        return;
      }
      await loadVersions(editor.id);
      toast.success(t('versionDeleted'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('deleteVersionFailed'),
      );
    }
  };

  const handleLocateJobId = async (customId?: string) => {
    const trimmed = (customId ?? '').trim();
    if (!trimmed) {
      return false;
    }
    try {
      const raw = trimmed.replace(/^#+/, '');
      let job = null;
      if (/^\d+$/.test(raw)) {
        job =
          (
            await findSyncJobsByIdInput(
              (params) => services.sync.listJobs(params),
              raw,
              {firstOnly: true},
            )
          )[0] ?? null;
      }
      if (!job && !/^\d+$/.test(raw)) {
        const byKeyword = await services.sync.listJobs({
          current: 1,
          size: 1,
          keyword: raw,
        });
        job = byKeyword.items?.[0] || null;
      }
      if (!job) {
        toast.error(t('jobIdNotFound'));
        return false;
      }
      const targetNode = findTreeNode(tree, job.task_id);
      if (!targetNode || targetNode.node_type !== 'file') {
        toast.error(t('loadFileFailed'));
        return false;
      }
      const ancestorFolderIds: number[] = [];
      let cursor = targetNode.parent_id
        ? findTreeNode(tree, targetNode.parent_id)
        : null;
      while (cursor) {
        if (cursor.node_type === 'folder') {
          ancestorFolderIds.unshift(cursor.id);
        }
        cursor = cursor.parent_id ? findTreeNode(tree, cursor.parent_id) : null;
      }
      setExpandedFolderIds((current) =>
        Array.from(new Set([...current, ...ancestorFolderIds])),
      );
      await handleSelectNode(targetNode);
      retainJob(job);
      setSelectedJobId(job.id);
      setBottomConsoleTab('jobs');
      toast.success(t('jobIdLocated'));
      return true;
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('loadRunsFailed'));
      return false;
    }
  };

  const handleQuickOpenFile = useCallback(
    async (node: SyncTaskTreeNode) => {
      const ancestorFolderIds: number[] = [];
      let cursor = node.parent_id ? findTreeNode(tree, node.parent_id) : null;
      while (cursor) {
        if (cursor.node_type === 'folder') {
          ancestorFolderIds.unshift(cursor.id);
        }
        cursor = cursor.parent_id ? findTreeNode(tree, cursor.parent_id) : null;
      }
      setExpandedFolderIds((current) =>
        Array.from(new Set([...current, ...ancestorFolderIds])),
      );
      await handleSelectNode(node);
    },
    [tree, handleSelectNode],
  );

  const handleUpdateSharing = useCallback(
    (accessLevel: SyncTaskAccessLevel, collaboratorIds: number[]) => {
      const nextDef = {
        ...editor.definition,
        access_level: accessLevel,
        is_public: accessLevel !== 'private',
        collaborator_ids: collaboratorIds,
        collaborators: collaboratorIds,
      };
      setEditor((prev) => ({
        ...prev,
        accessLevel,
        isPublic: accessLevel !== 'private',
        definition: nextDef,
      }));
    },
    [editor.definition],
  );

  const handleSavePermissions = useCallback(async () => {
    if (!editor.id) {
      return;
    }
    try {
      const currentTask = await services.sync.getTask(editor.id);
      const collaboratorIds = Array.isArray(editor.definition?.collaborator_ids)
        ? (editor.definition.collaborator_ids as number[])
        : Array.isArray(editor.definition?.collaborators)
          ? (editor.definition.collaborators as number[])
          : [];
      const accessLevel = resolveTaskAccessLevel({
        access_level: editor.accessLevel,
        is_public: editor.isPublic,
        definition: editor.definition,
      });
      const permissions = await services.sync.updateTaskPermissions(editor.id, {
        access_level: accessLevel,
        collaborator_ids: collaboratorIds,
      });
      const nextDefinition = {
        ...(currentTask.definition || {}),
        access_level: permissions.access_level,
        is_public: permissions.is_public,
        collaborator_ids: permissions.collaborator_ids,
        collaborators: permissions.collaborator_ids,
      };
      const updatedTask = {
        ...currentTask,
        access_level: permissions.access_level,
        is_public: permissions.is_public,
        can_edit: permissions.can_edit,
        can_run: permissions.can_edit,
        is_owner: permissions.is_owner,
        is_collaborator: permissions.is_collaborator,
        definition: nextDefinition,
      };
      setEditor((prev) => ({
        ...prev,
        accessLevel: permissions.access_level,
        isPublic: permissions.is_public,
        canEdit: permissions.can_edit,
        canRun: permissions.can_edit,
        isOwner: permissions.is_owner,
        isCollaborator: permissions.is_collaborator,
        definition: nextDefinition,
      }));
      setTree((current) => patchTreeNode(current, updatedTask));
      toast.success(t('savePermissionsSuccess'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('savePermissionsFailed'),
      );
    }
  }, [editor.id, editor.definition, editor.accessLevel, editor.isPublic, t]);

  const handleSidebarTab = (tab: RightSidebarTab) => {
    if (isRightSidebarCollapsed || tab === rightSidebarTab) {
      handleToggleRightSidebar();
    }
    setRightSidebarTab(tab);
  };

  const handleTreeSelect = useStableCallback(handleSelectNode);
  const handleTreeContextMenu = useStableCallback(openTreeContextMenu);
  const handleTreeRenameStart = useStableCallback(handleRenameStart);
  const handleTreeRenameCommit = useStableCallback(handleRenameCommit);
  const handleTreeRenameCancel = useStableCallback(handleRenameCancel);
  const handleTreeCreateCommit = useStableCallback(handleInlineCreateCommit);
  const handleTreeCreateCancel = useStableCallback(handleInlineCreateCancel);
  const handleTreeDragStart = useStableCallback(handleDragStart);
  const handleTreeDragOver = useStableCallback(handleDragOver);
  const handleTreeDragLeave = useStableCallback(handleDragLeave);
  const handleTreeDrop = useStableCallback(handleDrop);
  const handleTreeDragEnd = useStableCallback(handleDragEnd);

  const isRecoverDisabled =
    executionMode === 'local' ||
    hasActiveRun ||
    hasActivePreview ||
    actionPending !== null ||
    !preferredRecoverSource;

  return (
    <div
      ref={studioRootRef}
      className='arc-compact flex h-full min-h-0 w-full flex-1 flex-col gap-2 overflow-hidden bg-background/10'
    >
      <Card className='relative z-20 shrink-0 gap-0 border-border/60 bg-background/85 py-0 shadow-xs'>
        <CardContent className='studio-topbar relative flex min-h-12 min-w-0 flex-wrap items-center gap-2 overflow-visible px-2.5 py-1.5 sm:px-3'>
          <div className='shrink-0'>
            <SegmentedControl
              label={t('studioViewSwitch')}
              value={studioView}
              onValueChange={(value) =>
                handleStudioViewChange(value as 'develop' | 'manage')
              }
              options={[
                {
                  value: 'develop',
                  ariaLabel: t('studioViewDevelop'),
                  testId: 'workbench-view-develop',
                  label: (
                    <span className='inline-flex items-center gap-1.5'>
                      <Code2 className='size-3.5 shrink-0' aria-hidden='true' />
                      {studioTopbarTier !== 'compact' ? (
                        <span>{t('studioViewDevelop')}</span>
                      ) : null}
                    </span>
                  ),
                },
                {
                  value: 'manage',
                  ariaLabel: t('studioViewManage'),
                  testId: 'workbench-view-manage',
                  label: (
                    <span className='inline-flex items-center gap-1.5'>
                      <ListChecks
                        className='size-3.5 shrink-0'
                        aria-hidden='true'
                      />
                      {studioTopbarTier !== 'compact' ? (
                        <span>{t('studioViewManage')}</span>
                      ) : null}
                    </span>
                  ),
                },
              ]}
            />
          </div>
          {studioView === 'manage' ? (
            manageTab === 'tasks' ? (
              <div className='flex min-w-0 flex-1 flex-wrap items-center justify-end gap-2'>
                <ArcButton
                  type='button'
                  size='sm'
                  variant='secondary'
                  data-testid='workbench-manage-import'
                  onClick={() => setBundleDialog({mode: 'import'})}
                >
                  <Upload className='size-3.5' aria-hidden='true' />
                  {t('bundleImport')}
                </ArcButton>
                <ArcButton
                  type='button'
                  size='sm'
                  variant='secondary'
                  data-testid='workbench-manage-export'
                  onClick={() => setBundleDialog({mode: 'export'})}
                >
                  <Download className='size-3.5' aria-hidden='true' />
                  {t('bundleExport')}
                </ArcButton>
                <ArcButton
                  type='button'
                  size='sm'
                  variant='primary'
                  data-testid='workbench-manage-create'
                  onClick={() => {
                    const firstFolder = tree.find(
                      (node) => node.node_type === 'folder',
                    );
                    openTreeDialog(
                      firstFolder ? 'create-file' : 'create-folder',
                      firstFolder ?? null,
                    );
                  }}
                >
                  <Plus className='size-3.5' aria-hidden='true' />
                  {t('newFile')}
                </ArcButton>
              </div>
            ) : (
              <div className='flex min-w-0 flex-1' />
            )
          ) : (
          <>
          <div className='flex min-w-[min(100%,19rem)] flex-1 items-center gap-1.5 text-xs sm:gap-2'>
            {isLeftSidebarCollapsed ? (
              <Button
                size='sm'
                variant='ghost'
                aria-label={t('expandLeftSidebar')}
                data-testid='studio-toggle-left-sidebar'
                className='shrink-0 gap-1 px-2'
                onClick={handleToggleLeftSidebar}
              >
                <PanelLeftOpen className='size-3.5' />
                {t('directory')}
              </Button>
            ) : null}
            {activeTaskBreadcrumbs.length > 0 ? (
              <div className='flex min-w-0 items-center gap-1.5'>
                <TruncatedText
                  text={activeTaskBreadcrumbs[activeTaskBreadcrumbs.length - 1]}
                  tooltip={activeTaskBreadcrumbs.join(' / ')}
                  alwaysTooltip={activeTaskBreadcrumbs.length > 1}
                  className='min-w-0 font-semibold text-foreground'
                />
                {isProduction(currentCluster) && executionMode !== 'local' && (
                  <span className='shrink-0 whitespace-nowrap text-xs font-medium text-destructive'>
                    {productionBlocked ? t('productionDraft') : t('production')}
                  </span>
                )}
                {isCurrentDirty ? (
                  <span
                    className='size-2 shrink-0 rounded-full bg-amber-500'
                    title={t('unsavedChanges')}
                  />
                ) : null}

                {editor.id ? (
                  <div className='flex items-center gap-1.5 shrink-0'>
                    {studioTopbarTier !== 'compact' ? (
                      <span
                        className={cn(
                          'inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-normal leading-none',
                          editor.status === 'published'
                            ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                            : 'bg-muted/60 text-muted-foreground',
                        )}
                      >
                        <span
                          className={cn(
                            'size-1.5 rounded-full',
                            editor.status === 'published'
                              ? 'bg-emerald-500'
                              : 'bg-muted-foreground/50',
                          )}
                        />
                        <span className='font-mono'>
                          v{editor.currentVersion || 1}
                        </span>
                        ·
                        {editor.status === 'published' ? t('published') : t('draft')}
                      </span>
                    ) : null}

                    {!editor.canEdit && studioTopbarTier === 'wide' ? (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <span className='inline-flex items-center gap-1 rounded-full bg-muted/60 px-2 py-0.5 text-[10px] font-normal text-muted-foreground'>
                            <Eye className='size-3.5' />
                            {t('readOnly')}
                          </span>
                        </TooltipTrigger>
                        <TooltipContent>{t('readOnlyBannerText')}</TooltipContent>
                      </Tooltip>
                    ) : null}

                    <StudioSharePopover
                      isOwner={editor.isOwner ?? true}
                      isCollaborator={editor.isCollaborator ?? false}
                      canEdit={editor.canEdit ?? true}
                      isPublic={editor.isPublic ?? true}
                      accessLevel={editor.accessLevel}
                      createdBy={editor.createdBy}
                      collaboratorIds={
                        Array.isArray(editor.definition?.collaborator_ids)
                          ? (editor.definition.collaborator_ids as number[])
                          : Array.isArray(editor.definition?.collaborators)
                            ? (editor.definition.collaborators as number[])
                            : []
                      }
                      workspaceUsers={workspaceUsers}
                      isAdmin={currentUser?.is_admin ?? false}
                      onUpdateSharing={handleUpdateSharing}
                      onSavePermissions={handleSavePermissions}
                    />

                  </div>
                ) : null}
              </div>
            ) : (
              <span className='text-xs text-muted-foreground'>
                {t('noOpenFiles')}
              </span>
            )}
          </div>

          <div className='flex min-w-0 items-center gap-1.5 text-xs max-sm:w-full'>
            <span className='shrink-0 text-muted-foreground'>{t('executionCluster')}</span>
            <div className='w-48 min-w-0 max-sm:flex-1'>
              <ArcSelect
                aria-label={t('executionCluster')}
                data-testid='studio-execution-cluster'
                className={cn(
                  executionMode !== 'local' && isProduction(currentCluster) &&
                    'border-destructive/50! text-destructive!',
                )}
                disabled={!editor.id || !editor.canEdit || loading}
                value={executionMode === 'local' ? 'local' : editor.clusterId || '0'}
                displayValue={executionMode !== 'local' && editor.clusterId && !currentCluster ? `#${editor.clusterId}` : undefined}
                options={executionMode === 'local' ? [{value: 'local', label: t('localMode')}, ...clusterOptions] : clusterOptions}
                onValueChange={(value) => {
                  if (value !== 'local') {
                    if (executionMode === 'local') {
                      handleExecutionModeChange('cluster');
                    }
                    handleClusterChange(value);
                  }
                }}
              />
            </div>
          </div>
          <div className='ml-auto flex max-w-full flex-wrap items-center justify-end gap-1.5 sm:gap-2'>
            {studioTopbarTier !== 'compact' ? (
              <div className='flex items-center gap-1.5'>
                <ExpandingButtonGroup
                  size='sm'
                  label={t('inspectActions')}
                  defaultExpanded='test'
                  items={[
                    {
                      id: 'test',
                      label: t('inspectTest'),
                      icon: <Activity />,
                      disabled:
                        saving ||
                        !editor.name.trim() ||
                        actionPending !== null ||
                        !editor.canEdit,
                      onSelect: () => handleTestConnections(),
                    },
                    {
                      id: 'dag',
                      label: 'DAG',
                      icon: <Share2 />,
                      disabled:
                        saving || !editor.name.trim() || actionPending !== null,
                      onSelect: () => handleBuildDag(),
                    },
                    {
                      id: 'preview',
                      label: t('preview'),
                      icon: <Eye />,
                      disabled:
                        saving ||
                        hasActiveRun ||
                        hasActivePreview ||
                        actionPending !== null ||
                        previewUnsupportedByCluster ||
                        !editor.canRun,
                      onSelect: () => handlePreview(),
                    },
                  ]}
                />
                <StudioAnalysisSettings
                  disabled={saving || !editor.canEdit}
                  open={analysisSettingsOpen}
                  value={toObject(editor.definition).analysis_parallelism}
                  onChange={handleAnalysisParallelismChange}
                  onOpenChange={setAnalysisSettingsOpen}
                />
                {previewUnsupportedByCluster ? (
                  <Tooltip delayDuration={HELP_HINT_DELAY_MS}>
                    <TooltipTrigger asChild>
                      <span
                        tabIndex={0}
                        data-testid='sync-preview-unsupported-hint'
                        className='inline-flex items-center rounded-md border-[0.5px] border-border bg-muted/40 px-1.5 py-0.5 text-[11px] text-muted-foreground'
                      >
                        {t('previewUnsupportedBadge')}
                      </span>
                    </TooltipTrigger>
                    <TooltipContent>
                      {t('previewUnsupportedAppTemplate')}
                    </TooltipContent>
                  </Tooltip>
                ) : null}
              </div>
            ) : studioTopbarTier === 'compact' ? (
              <StudioAnalysisSettings
                compact
                disabled={saving || !editor.canEdit}
                open={analysisSettingsOpen}
                value={toObject(editor.definition).analysis_parallelism}
                onChange={handleAnalysisParallelismChange}
                onOpenChange={setAnalysisSettingsOpen}
              />
            ) : null}

            {draftSaveStatus === 'error' ? (
              <DraftSaveStatusBadge
                status={draftSaveStatus}
                onRetry={() => {
                  if (editor.id && !editor.canEdit) {
                    return;
                  }
                  void persistCurrentFile(false);
                }}
              />
            ) : null}

            <Tooltip delayDuration={HELP_HINT_DELAY_MS}>
              <TooltipTrigger asChild>
                <span>
                  <ButtonGroup
                    label={t('toolbarActions')}
                    size='md'
                    items={[
                      {
                        id: 'save',
                        label:
                          saveSegment === 'pending'
                            ? t('savePending')
                            : saveSegment === 'saved'
                              ? t('saveDone')
                              : t('save'),
                        reserve: [t('save'), t('savePending'), t('saveDone')],
                        icon: saveSegment === 'saved' ? <Check /> : <Save />,
                        iconOnly: studioTopbarTier !== 'wide',
                        disabled:
                          saving ||
                          saveAck === 'pending' ||
                          draftSaveStatus === 'saving' ||
                          !editor.name.trim() ||
                          !editor.canEdit,
                        onSelect: () => {
                          void handleToolbarSave();
                        },
                      },
                      {
                        id: 'publish',
                        label: t('publish'),
                        icon: <CloudUpload />,
                        iconOnly: studioTopbarTier !== 'wide',
                        disabled:
                          saving ||
                          publishing ||
                          saveAck === 'pending' ||
                          draftSaveStatus === 'saving' ||
                          !editor.name.trim() ||
                          !editor.canEdit,
                        onSelect: handleOpenPublishDialog,
                      },
                      {
                        id: 'run',
                        label: t('run'),
                        icon: <Play />,
                        iconOnly: studioTopbarTier !== 'wide',
                        disabled:
                          loading ||
                          productionBlocked ||
                          saving ||
                          hasActiveRun ||
                          hasActivePreview ||
                          actionPending !== null ||
                          !editor.canRun,
                        onSelect: () => {
                          void handleRun();
                        },
                      },
                      {
                        id: 'stop',
                        label: t('stop'),
                        icon: <Square />,
                        iconOnly: studioTopbarTier !== 'wide',
                        disabled:
                          activeJobs.length === 0 || actionPending !== null,
                        onSelect: () => {
                          requestActiveJobStop('stop');
                        },
                      },
                    ]}
                    menu={{
                      label: t('moreActions'),
                      items: [
                        ...(studioTopbarTier === 'compact'
                          ? ([
                              {
                                id: 'inspect-test',
                                label: t('inspectTest'),
                                icon: <Activity />,
                                disabled:
                                  saving ||
                                  !editor.name.trim() ||
                                  actionPending !== null ||
                                  !editor.canEdit,
                                onSelect: () => handleTestConnections(),
                              },
                              {
                                id: 'inspect-dag',
                                label: 'DAG',
                                icon: <Share2 />,
                                disabled:
                                  saving ||
                                  !editor.name.trim() ||
                                  actionPending !== null,
                                onSelect: () => handleBuildDag(),
                              },
                              {
                                id: 'inspect-analysis-settings',
                                label: t('analysisSettings'),
                                icon: <Settings />,
                                disabled: saving || !editor.canEdit,
                                onSelect: () => setAnalysisSettingsOpen(true),
                              },
                              {
                                id: 'inspect-preview',
                                label: t('preview'),
                                icon: <Eye />,
                                disabled:
                                  saving ||
                                  hasActiveRun ||
                                  hasActivePreview ||
                                  actionPending !== null ||
                                  previewUnsupportedByCluster ||
                                  !editor.canRun,
                                onSelect: () => handlePreview(),
                              },
                            ] satisfies ButtonGroupMenuItem[])
                          : []),
                        {
                          id: 'recover',
                          label: t('savepointRecover'),
                          disabled: isRecoverDisabled,
                          onSelect: () => {
                            if (preferredRecoverSource) {
                              setPendingJobAction({
                                scope: 'draft',
                                action: 'recover',
                                job: preferredRecoverSource,
                              });
                            }
                          },
                        },
                        {
                          id: 'savepoint-stop',
                          label: t('savepointStop'),
                          disabled:
                            executionMode === 'local' ||
                            activeJobs.length === 0 ||
                            actionPending !== null,
                          onSelect: () => {
                            requestActiveJobStop('savepointStop');
                          },
                        },
                      ],
                    }}
                  />
                </span>
              </TooltipTrigger>
              {!editor.canEdit ? (
                <TooltipContent>{t('readOnlySaveTooltip')}</TooltipContent>
              ) : !editor.canRun ? (
                <TooltipContent>{t('readOnlyRunTooltip')}</TooltipContent>
              ) : null}
            </Tooltip>

            <div className='relative z-30 h-9 w-9 shrink-0'>
              <div className='pointer-events-none absolute right-0 top-0 w-[min(280px,calc(100vw-4.5rem))]'>
                <ExpandingSearch
                  label={t('quickOpen')}
                  placeholder={t('searchFileOrJobId')}
                  items={quickOpenItems}
                  suggestions={quickOpenItems
                    .filter((item) => item.id.startsWith('job-'))
                    .slice(0, 6)}
                  suggestionsLabel={t('recentSuggestions')}
                  emptyHint={t('noMatchingFileOrJob')}
                  anchor='end'
                  expandedWidth={280}
                  maxResults={8}
                  onSelect={(item) => {
                    if (item.id.startsWith('job-')) {
                      void handleLocateJobId(item.id.slice(4));
                      return;
                    }
                    const node = findTreeNode(tree, Number(item.id.slice(5)));
                    if (node) {
                      void handleQuickOpenFile(node);
                    }
                  }}
                  onSubmit={(query) => {
                    void handleLocateJobId(query);
                  }}
                  onQueryChange={setQuickOpenQuery}
                />
              </div>
            </div>

            {overlaySidebars && isRightSidebarCollapsed ? (
              <Button
                size='sm'
                variant='ghost'
                aria-label={t('expandRightSidebar')}
                data-testid='studio-toggle-right-sidebar'
                className='shrink-0 gap-1 px-2'
                onClick={handleToggleRightSidebar}
              >
                <PanelRightOpen className='size-3.5' />
                {t('properties')}
              </Button>
            ) : null}
          </div>
          </>
          )}
        </CardContent>
      </Card>

      {analysisRunning ? (
        <StudioAnalysisProgress
          cancelRequested={analysisCancelRequested}
          elapsedSeconds={analysisElapsed}
          onCancel={() => void handleCancelAnalysis()}
          snapshot={analysis}
          title={
            actionPending === 'dag'
              ? t('dagAnalysisProgressTitle')
              : t('connectionTestProgressTitle')
          }
        />
      ) : actionPending ? (
        <div className='flex min-w-0 flex-wrap items-center gap-2 rounded-lg border border-primary/20 bg-primary/5 px-3 py-2 text-sm text-primary shadow-sm'>
          <Loader2 className='size-4 shrink-0 animate-spin' />
          <span className='min-w-0'>{getPendingActionLabel(t, actionPending)}</span>
          <span className='min-w-0 text-muted-foreground'>
            {t('actionPendingHint')}
          </span>
        </div>
      ) : null}

      {studioView === 'manage' ? (
        <WorkbenchManagePanel
          activeTab={manageTab}
          onTabChange={handleManageTabChange}
          pageSize={managePageSize}
          onPageSizeChange={handleManagePageSizeChange}
          clusters={clusters}
          tree={tree}
          refreshToken={manageRefreshToken}
          onOpenTask={(taskId) => {
            handleStudioViewChange('develop');
            const node = findTreeNode(tree, taskId);
            if (node) {
              void handleQuickOpenFile(node);
            } else {
              void loadWorkspace(taskId);
            }
          }}
          onExportTasks={(taskIds) =>
            setBundleDialog({mode: 'export', initialIds: taskIds})
          }
          onCreateTask={() => {
            const firstFolder = tree.find(
              (node) => node.node_type === 'folder',
            );
            openTreeDialog(
              firstFolder ? 'create-file' : 'create-folder',
              firstFolder ?? null,
            );
          }}
          onImportBundle={() => setBundleDialog({mode: 'import'})}
          onMutated={() => {
            void loadWorkspace(selectedNodeId);
          }}
        />
      ) : (
      <div
        ref={studioWorkspaceRef}
        className={cn(
          'relative grid min-h-0 min-w-0 flex-1',
          !isStudioLayoutResizing &&
            'transition-[grid-template-columns,grid-template-rows] duration-200',
        )}
        style={{
          gridTemplateColumns: effectiveLayout.gridTemplateColumns,
          gridTemplateRows: effectiveLayout.gridTemplateRows,
          columnGap: 0,
          rowGap: 0,
        }}
      >
        {overlaySidebars &&
        !(isLeftSidebarCollapsed && isRightSidebarCollapsed) ? (
          <div
            aria-hidden='true'
            data-testid='studio-drawer-backdrop'
            className='absolute inset-0 z-20 bg-background/50 backdrop-blur-[1px]'
            onClick={() => {
              setIsLeftSidebarCollapsed(true);
              setIsRightSidebarCollapsed(true);
            }}
          />
        ) : null}
        <Card
          data-studio-left-sidebar=''
          className={cn(
            'min-w-0 gap-0 overflow-hidden border-border/60 py-0',
            overlaySidebars
              ?
                'absolute inset-y-0 left-0 z-30 w-[min(320px,85vw)] bg-background/95 shadow-xl backdrop-blur-md transition-transform duration-200'
              : 'col-start-1 row-start-1 row-span-2 bg-background/85 shadow-xs',
            isLeftSidebarCollapsed
              ? overlaySidebars
                ? 'pointer-events-none -translate-x-full border-transparent opacity-0'
                : 'pointer-events-none border-transparent opacity-0'
              : null,
          )}
          aria-hidden={isLeftSidebarCollapsed || undefined}
          inert={isLeftSidebarCollapsed ? true : undefined}
        >
          <CardContent className='flex h-full min-h-0 min-w-0 flex-col p-0'>
            <div className='flex h-9 shrink-0 items-center justify-between gap-2 border-b border-border/60 bg-muted/15 px-2.5'>
              <div className='flex min-w-0 items-center gap-1.5 text-[11px] font-medium text-foreground/80'>
                <span className='truncate'>{t('resources')}</span>
                <span className='min-w-5 shrink-0 rounded-full bg-muted/60 px-1.5 text-center font-sans text-xs leading-5 font-normal text-foreground/80 tabular-nums'>
                  {fileCount}
                </span>
              </div>
              <div className='flex shrink-0 items-center gap-0.5'>
                <DropdownMenu modal={false}>
                  <DropdownMenuTrigger asChild>
                    <button
                      type='button'
                      aria-label={t('explorerActions')}
                      className='flex size-7 shrink-0 items-center justify-center rounded-[var(--radius-control)] text-muted-foreground transition-colors hover:bg-muted/80 hover:text-foreground'
                    >
                      <MoreHorizontal className='size-3.5' />
                    </button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent
                    align='start'
                    side='bottom'
                    className='min-w-48'
                    onCloseAutoFocus={(event) => {
                      if (skipExplorerMenuFocusRestoreRef.current) {
                        skipExplorerMenuFocusRestoreRef.current = false;
                        event.preventDefault();
                      }
                    }}
                  >
                    <DropdownMenuItem
                      onSelect={() => {
                        skipExplorerMenuFocusRestoreRef.current = true;
                        handleInlineCreateFolder(selectedFolder);
                      }}
                    >
                      <FolderPlus className='size-3.5' />
                      {t('newFolder')}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      onSelect={() => {
                        if (!selectedFolder) {
                          toast.error(t('selectFolderBeforeCreateFile'));
                          return;
                        }
                        skipExplorerMenuFocusRestoreRef.current = true;
                        handleInlineCreateFile(selectedFolder);
                      }}
                    >
                      <FilePlus2 className='size-3.5' />
                      {t('newFile')}
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem onSelect={handleToggleCollapseAll}>
                      <ChevronsUpDown className='size-3.5' />
                      {expandedFolderIds.length > 0
                        ? t('collapseAll')
                        : t('expandAll')}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      onSelect={() => {
                        void loadWorkspace(selectedNodeId);
                      }}
                    >
                      <RefreshCw
                        className={cn('size-3.5', loading && 'animate-spin')}
                      />
                      {t('refresh')}
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      onSelect={() => {
                        skipExplorerMenuFocusRestoreRef.current = true;
                        requestAnimationFrame(() =>
                          setBundleDialog({mode: 'import'}),
                        );
                      }}
                    >
                      <Upload className='size-3.5' />
                      {t('bundleImport')}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      onSelect={() => {
                        skipExplorerMenuFocusRestoreRef.current = true;
                        requestAnimationFrame(() =>
                          setBundleDialog({mode: 'export'}),
                        );
                      }}
                    >
                      <Download className='size-3.5' />
                      {t('bundleExport')}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
                <Tooltip delayDuration={HELP_HINT_DELAY_MS}>
                  <TooltipTrigger asChild>
                    <Button
                      size='sm'
                      variant='ghost'
                      aria-label={t('collapseLeftSidebar')}
                      data-testid={isLeftSidebarCollapsed ? undefined : 'studio-toggle-left-sidebar'}
                      className='size-7 px-0 text-muted-foreground'
                      onClick={handleToggleLeftSidebar}
                    >
                      <PanelLeftClose className='size-3.5' />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>{t('collapseLeftSidebar')}</TooltipContent>
                </Tooltip>
              </div>
            </div>
            <div className='studio-explorer-filter space-y-1.5 border-b border-border/60 bg-muted/10 px-2 py-1.5'>
              <ArcSelect
                aria-label={t('treeClusterFilter')}
                data-testid='studio-tree-cluster'
                value={treeCluster}
                onValueChange={setTreeCluster}
                options={[{value: 'all', label: t('allClusters')}, ...clusterOptions]}
              />
              <div className='studio-search-field'>
                <SearchField
                  label={t('filterFilesLabel')}
                  value={keyword}
                  onValueChange={setKeyword}
                  placeholder={t('filterFiles')}
                  clearLabel={t('clearSearch')}
                />
              </div>
              <SegmentedControl
                label={t('treeFilterMineAndPublicTooltip')}
                value={treeFilterScope}
                onValueChange={(value) =>
                  handleFilterScopeChange(value as TreeFilterScope)
                }
                options={[
                  {
                    value: 'mine_and_public',
                    label: t('treeFilterMineAndPublic'),
                  },
                  {value: 'all', label: t('treeFilterAll')},
                ]}
              />
            </div>

            <ScrollArea
              data-testid='studio-tree-area'
              className='min-h-0 min-w-0 flex-1 overflow-x-hidden'
              onClick={(event) => {
                const target = event.target;
                if (
                  event.button === 0 &&
                  target instanceof Element &&
                  target.closest('[data-slot="scroll-area-viewport"]') &&
                  !target.closest('[role="treeitem"], button, input')
                ) {
                  setSelectedTreeNodeId(null);
                }
              }}
              onContextMenu={(event) =>
                openTreeContextMenu(event, 'root', null)
              }
            >
              <div className='min-w-0 px-1 py-1.5'>
                {loading ? (
                  <div className='flex items-center gap-2 p-3 text-xs text-muted-foreground'>
                    <Loader2 className='size-3.5 animate-spin' />
                    <span>{t('loading')}</span>
                  </div>
                ) : filteredTree.length === 0 && !creatingNode ? (
                  <div className='flex flex-col items-start gap-2 p-3'>
                    <p className='text-xs text-muted-foreground'>
                      {t('emptyWorkspace')}
                    </p>
                    <button
                      type='button'
                      aria-label={t('newFolder')}
                      onClick={() => handleInlineCreateFolder(null)}
                      className='text-xs font-medium text-foreground/80 underline-offset-4 hover:underline'
                    >
                      {t('newFolder')}
                    </button>
                  </div>
                ) : (
                  <TreeView
                    nodes={filteredTree}
                    selectedNodeId={selectedTreeNodeId}
                    expandedFolderIds={expandedFolderIds}
                    onExpandedChange={setExpandedFolderIds}
                    onSelect={handleTreeSelect}
                    onContextMenu={handleTreeContextMenu}
                    dirtyNodeIds={dirtyNodeIds}
                    renamingNodeId={renamingNodeId}
                    onRenameStart={handleTreeRenameStart}
                    onRenameCommit={handleTreeRenameCommit}
                    onRenameCancel={handleTreeRenameCancel}
                    creatingNode={creatingNode}
                    onCreateCommit={handleTreeCreateCommit}
                    onCreateCancel={handleTreeCreateCancel}
                    draggingNodeId={draggingNodeId}
                    dragOverFolderId={dragOverFolderId}
                    onDragStart={handleTreeDragStart}
                    onDragOver={handleTreeDragOver}
                    onDragLeave={handleTreeDragLeave}
                    onDrop={handleTreeDrop}
                    onDragEnd={handleTreeDragEnd}
                  />
                )}
              </div>
            </ScrollArea>
          </CardContent>
        </Card>

        {!effectiveLayout.dockedLeftCollapsed ? (
          <StudioSplitHandle
            orientation='vertical'
            label={t('resizeExplorer')}
            value={effectiveLayout.effectiveLeftWidth}
            min={Math.min(STUDIO_LEFT_WIDTH_MIN, effectiveLayout.maxLeftWidth)}
            max={effectiveLayout.maxLeftWidth}
            onChange={(next) => setLeftSidebarWidth(clampStudioLeftWidth(next))}
            onDragStart={handleStudioLayoutDragStart}
            onDragEnd={handleStudioLayoutDragEnd}
            style={{left: effectiveLayout.effectiveLeftWidth}}
          />
        ) : null}

        <Card
          className={cn(
            'col-start-2 row-start-1 min-w-0 gap-0 overflow-hidden border-border/60 bg-background/85 py-0 shadow-xs',
            isConsoleMaximized && 'hidden',
          )}
        >
          <CardContent className='flex h-full min-h-0 min-w-0 flex-col p-0'>
            <StudioFileTabs
              tabs={openTabs.map((tab) => ({
                id: tab.id,
                name: tab.name,
                dirty: Boolean(editorDrafts[tab.id]?.dirty),
              }))}
              activeTabId={selectedNodeId}
              onSelectTab={(tabId) => void handleSelectTab(tabId)}
              onCloseTab={(tabId) => void handleCloseTab(tabId)}
              onCloseOtherTabs={handleCloseOtherTabs}
              onCloseAllTabs={handleCloseAllTabs}
            />
            {openTabs.length > 0 && activeTaskBreadcrumbs.length > 0 ? (
              <div className='flex h-6 shrink-0 items-center gap-1.5 border-b border-border/30 bg-background/50 px-3 text-[11px] text-muted-foreground overflow-x-auto scrollbar-none'>
                {activeTaskBreadcrumbs.slice(0, -1).map((segment, index) => (
                  <span key={index} className='flex items-center gap-1.5'>
                    <span className='max-w-[120px] truncate hover:text-foreground transition-colors cursor-default'>
                      {segment}
                    </span>
                    <ChevronRight className='size-3.5 shrink-0 text-muted-foreground/40' />
                  </span>
                ))}
                <span className='flex items-center gap-1 font-medium text-foreground max-w-[180px] truncate'>
                  <FileCode2 className='size-3.5 text-primary shrink-0' />
                  <span className='truncate'>
                    {activeTaskBreadcrumbs[activeTaskBreadcrumbs.length - 1]}
                  </span>
                </span>
                {isCurrentDirty ? (
                  <span
                    className='size-1.5 shrink-0 rounded-full bg-amber-500'
                    title={t('unsavedChanges')}
                  />
                ) : null}
              </div>
            ) : null}

            {editor.id && !editor.canEdit ? (
              <div className='flex min-w-0 shrink-0 flex-wrap items-center justify-between gap-x-2 border-b border-border/60 bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground'>
                <div className='flex min-w-0 items-center gap-2'>
                  <Eye className='size-3.5 shrink-0' />
                  <span className='min-w-0'>{t('readOnlyBannerText')}</span>
                </div>
                <Badge
                  variant='outline'
                  className='shrink-0 border-border/60 bg-muted/50 text-[10px] text-muted-foreground'
                >
                  {t('readOnly')}
                </Badge>
              </div>
            ) : null}

            <div className='min-h-0 flex-1 bg-background'>
              {openTabs.length === 0 ? (
                <div className='flex h-full min-h-0 select-none flex-col items-center justify-center gap-3 overflow-auto p-8 text-center'>
                  <div className='flex size-14 items-center justify-center rounded-2xl border border-dashed border-border/80 bg-muted/20 text-muted-foreground/70'>
                    <FileCode2 className='size-7' />
                  </div>
                  <div className='max-w-xs space-y-1'>
                    <h3 className='text-sm font-medium text-foreground'>
                      {t('noOpenFiles')}
                    </h3>
                    <p className='text-xs leading-relaxed text-muted-foreground/80'>
                      {t('noOpenFilesDesc')}
                    </p>
                  </div>
                  <Button
                    size='sm'
                    variant='outline'
                    className='mt-2 h-7 gap-1.5 border-dashed text-xs shadow-none'
                    onClick={() => {
                      if (selectedFolder) {
                        openTreeDialog('create-file', selectedFolder);
                        return;
                      }
                      const firstFolder = flattenTree(tree).find(
                        (n) => n.node_type === 'folder',
                      );
                      if (firstFolder) {
                        openTreeDialog('create-file', firstFolder);
                        return;
                      }
                      openTreeDialog('create-folder', null);
                    }}
                  >
                    <Plus className='size-3.5' />
                    {t('createTask')}
                  </Button>
                </div>
              ) : (
                <MonacoEditor
                  height='100%'
                  language={
                    editor.contentFormat === 'json' ? 'json' : 'sync-hocon'
                  }
                  theme={
                    editor.contentFormat === 'json'
                      ? monacoTheme
                      : resolvedTheme === 'light'
                        ? 'sync-hocon-light'
                        : 'sync-hocon-dark'
                  }
                  value={editor.content}
                  beforeMount={handleEditorBeforeMount}
                  onMount={handleEditorMount}
                  onChange={(value) => updateEditor('content', value || '')}
                  options={{
                    minimap: {enabled: true},
                    fontSize: 13,
                    wordWrap: 'on',
                    quickSuggestions: {
                      other: true,
                      comments: false,
                      strings: true,
                    },
                    suggestOnTriggerCharacters: true,
                    wordBasedSuggestions: 'off',
                    automaticLayout: true,
                    scrollBeyondLastLine: false,
                    smoothScrolling: true,
                    tabSize: 2,
                    renderLineHighlight: 'all',
                    padding: {top: 14, bottom: 14},
                    readOnly: Boolean(editor.id && !editor.canEdit),
                  }}
                />
              )}
            </div>
          </CardContent>
        </Card>

        {!effectiveLayout.dockedRightCollapsed ? (
          <StudioSplitHandle
            orientation='vertical'
            invert
            label={t('resizeAdvanced')}
            value={effectiveLayout.effectiveRightWidth}
            min={Math.min(STUDIO_RIGHT_WIDTH_MIN, effectiveLayout.maxRightWidth)}
            max={effectiveLayout.maxRightWidth}
            onChange={(next) =>
              setRightSidebarWidth(clampStudioRightWidth(next))
            }
            onDragStart={handleStudioLayoutDragStart}
            onDragEnd={handleStudioLayoutDragEnd}
            style={{right: effectiveLayout.effectiveRightWidth}}
          />
        ) : null}

        <StudioSidebarShell
          data-studio-right-sidebar=''
          className={cn(
            'min-w-0',
            overlaySidebars
              ?
                'absolute inset-y-0 right-0 z-30 w-[min(380px,90vw)] bg-background/95 shadow-xl backdrop-blur-md transition-transform duration-200'
              : 'col-start-3 row-start-1 row-span-2',
            overlaySidebars && isRightSidebarCollapsed &&
              'pointer-events-none translate-x-full border-transparent opacity-0',
            !overlaySidebars && isRightSidebarCollapsed && 'border-x-0',
          )}
          ariaHidden={overlaySidebars && isRightSidebarCollapsed}
          inert={overlaySidebars && isRightSidebarCollapsed}
          collapsed={isRightSidebarCollapsed}
          header={
            <div className='flex h-9 shrink-0 items-center justify-between gap-2 border-b border-border/60 bg-muted/15 px-2.5'>
              <span className='truncate text-xs font-medium'>{t('properties')}</span>
              <Tooltip delayDuration={HELP_HINT_DELAY_MS}>
                <TooltipTrigger asChild>
                  <Button
                    size='sm'
                    variant='ghost'
                    aria-label={t('collapseRightSidebar')}
                    className='size-7 shrink-0 px-0 text-muted-foreground'
                    onClick={handleToggleRightSidebar}
                  >
                    <PanelRightClose className='size-3.5' />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>{t('collapseRightSidebar')}</TooltipContent>
              </Tooltip>
            </div>
          }
          contentMode={
            rightSidebarTab === 'templates' || rightSidebarTab === 'settings'
              ? 'fill'
              : 'scroll'
          }
          flush={
            rightSidebarTab === 'settings' || rightSidebarTab === 'templates'
          }
          rail={
            <>
              <SidebarIconTab
                testId={overlaySidebars ? undefined : 'studio-toggle-right-sidebar'}
                active={!isRightSidebarCollapsed && rightSidebarTab === 'settings'}
                icon={<Settings className='size-4' />}
                label={t('settings')}
                onClick={() => handleSidebarTab('settings')}
              />
              <SidebarIconTab
                active={!isRightSidebarCollapsed && rightSidebarTab === 'templates'}
                icon={<FileStack className='size-4' />}
                label={t('curatedManage')}
                onClick={() => handleSidebarTab('templates')}
              />
              <SidebarIconTab
                active={!isRightSidebarCollapsed && rightSidebarTab === 'schedule'}
                icon={<Clock3 className='size-4' />}
                label={t('taskSchedule')}
                onClick={() => handleSidebarTab('schedule')}
              />
              <SidebarIconTab
                active={!isRightSidebarCollapsed && rightSidebarTab === 'versions'}
                icon={<Tags className='size-4' />}
                label={t('versionManagement')}
                onClick={() => handleSidebarTab('versions')}
              />
              <SidebarIconTab
                active={!isRightSidebarCollapsed && rightSidebarTab === 'globals'}
                icon={<CurlyBracketsIcon className='size-4' />}
                label={t('globalVariables')}
                onClick={() => {
                  setGlobalVariablesDefaultTab('all');
                  handleSidebarTab('globals');
                }}
              />
            </>
          }
        >
          {rightSidebarTab === 'settings' ? (
            <SettingsSidebarPanel
              executionMode={executionMode}
              observabilityMode={getObservabilityMode(editor.definition)}
              onObservabilityModeChange={handleObservabilityModeChange}
              submitTimeoutMinutes={getTaskTimeoutMinutes(editor.definition, 'submit_timeout_minutes')}
              stopTimeoutMinutes={getTaskTimeoutMinutes(editor.definition, 'stop_timeout_minutes')}
              timeoutDefaults={taskTimeoutDefaults}
              onTaskTimeoutChange={handleTaskTimeoutChange}
              jobCleanup={getTaskJobCleanup(editor.definition)}
              onJobCleanupChange={handleJobCleanupChange}
              appOverrides={
                (editor.definition?.['k8s_application'] as
                  | Record<string, unknown>
                  | undefined) ?? null
              }
              onAppOverridesChange={handleAppOverridesChange}
              alertTaskId={editor.id || null}
              alertTaskName={editor.name}
              alertCanEdit={editor.canEdit ?? true}
              clusterDisabled={Boolean(editor.id && !editor.canEdit) || loading}
              alertUsers={workspaceUsers}
              clusterId={editor.clusterId}
              clusters={clusters}
              detectedVariables={detectedVariables}
              localConflicts={localConflicts}
              runtimeKeys={detectedVariables.filter(
                (key) => !isReservedBuiltinVariableKey(key),
              )}
              runtimeParameters={runtimeParameters}
              setRuntimeParameters={setRuntimeParameters}
              customVariableRows={customVariableRows}
              onExecutionModeChange={handleExecutionModeChange}
              onClusterChange={handleClusterChange}
              onOpenCreateCustomVariable={handleOpenCreateCustomVariable}
              onOpenEditCustomVariable={handleOpenEditCustomVariable}
              onDeleteCustomVariable={handleDeleteCustomVariable}
              onCopyCustomVariableReference={handleCopyVariableReference}
              onCopyCustomVariableValue={(value) =>
                void copyToClipboard(value, t('variableValueCopied'))
              }
              onOpenTimeVariables={() => {
                setGlobalVariablesDefaultTab('time');
                setRightSidebarTab('globals');
              }}
            />
          ) : rightSidebarTab === 'templates' ? (
            <CuratedTemplatesManagePanel
              refreshToken={curatedRefreshToken}
              clusterId={editor.clusterId}
              onInsert={(item) => void insertCuratedTemplate(item)}
              pluginInsert={{
                executionMode,
                clusterId: editor.clusterId,
                loading: pluginPanelLoading,
                pendingType: pluginTemplatePendingType,
                loadingText: pluginTemplateLoadingText,
                sourceItems: sourceTemplateItems,
                transformItems: transformTemplateItems,
                sinkItems: sinkTemplateItems,
                onInsertPlugin: (pluginType, factoryIdentifier) =>
                  void insertPluginTemplate(pluginType, factoryIdentifier),
              }}
            />
          ) : rightSidebarTab === 'schedule' ? (
            <TaskScheduleSidebarPanel
              value={extractTaskScheduleValue(editor.definition || {})}
              lastTriggeredAt={
                selectedScheduleNode?.schedule_last_triggered_at
              }
              nextTriggeredAt={
                selectedScheduleNode?.schedule_next_triggered_at
              }
              onChange={handleScheduleChange}
              hasUnsavedChanges={isScheduleUnsaved(
                extractTaskScheduleValue(editor.definition || {}),
              )}
              taskId={editor.id}
              taskName={editor.name}
              taskClusterEnv={currentCluster?.environment}
              canEdit={editor.canEdit ?? true}
              onOpenAdvanced={() => {
                setScheduleDraft(
                  extractTaskScheduleValue(editor.definition || {}),
                );
                setScheduleDialogOpen(true);
              }}
            />
          ) : rightSidebarTab === 'versions' ? (
            <VersionSidebarPanel
              taskId={editor.id}
              canEdit={editor.canEdit ?? true}
              currentVersion={editor.currentVersion}
              versions={versions}
              total={versionTotal}
              page={versionPage}
              pageSize={10}
              onPageChange={setVersionPage}
              onPreview={setVersionPreview}
              onCompare={setCompareVersion}
              onRollback={(versionId) => void handleRollbackVersion(versionId)}
              onDelete={(versionId) => void handleDeleteVersion(versionId)}
              onPublish={handleOpenPublishDialog}
            />
          ) : (
            <GlobalVariablesSidebarPanel
              envFilter={envFilter}
              onEnvChange={(env) => {
                setEnvFilter(env);
                setGlobalVariablePage(1);
              }}
              variables={globalVariables}
              total={globalVariables.length}
              page={globalVariablePage}
              pageSize={8}
              isAdmin={currentUser?.is_admin ?? false}
              currentUserId={currentUser?.id}
              defaultTab={globalVariablesDefaultTab}
              onPageChange={setGlobalVariablePage}
              onOpenCreate={handleOpenCreateGlobalVariable}
              onOpenEdit={handleOpenEditGlobalVariable}
              onDelete={(id) => void handleDeleteGlobalVariable(id)}
              onCopyValue={(value) =>
                void copyToClipboard(value, t('variableValueCopied'))
              }
              onCopyReference={handleCopyVariableReference}
            />
          )}
        </StudioSidebarShell>

        {!isConsoleMaximized ? (
          <StudioSplitHandle
            orientation='horizontal'
            invert
            label={t('resizeConsole')}
            value={effectiveLayout.effectiveConsoleHeight}
            min={Math.min(
              STUDIO_CONSOLE_HEIGHT_MIN,
              effectiveLayout.maxConsoleHeight,
            )}
            max={effectiveLayout.maxConsoleHeight}
            onChange={(next) =>
              setConsoleHeight(clampStudioConsoleHeight(next))
            }
            onDragStart={handleStudioLayoutDragStart}
            onDragEnd={handleStudioLayoutDragEnd}
            style={{
              left: effectiveLayout.dockedLeftCollapsed
                ? 0
                : effectiveLayout.effectiveLeftWidth,
              right: effectiveLayout.dockedRightCollapsed
                ? 0
                : effectiveLayout.effectiveRightWidth,
              bottom: effectiveLayout.effectiveConsoleHeight,
            }}
          />
        ) : null}

        <Card
          className={cn(
            'col-start-2 min-w-0 gap-0 overflow-hidden border-border/60 bg-background/85 py-0 shadow-xs',
            isConsoleMaximized ? 'row-start-1 row-span-2' : 'row-start-2',
          )}
        >
          <CardContent className='flex h-full min-h-0 min-w-0 flex-col p-0'>
            <div className='studio-sidebar-chrome flex min-h-9 min-w-0 shrink-0 items-center justify-between gap-2 border-b border-border/60 bg-muted/20 px-2 py-1'>
              <div className='min-w-0 flex-1 overflow-x-auto scrollbar-none'>
                <SegmentedControl
                  className='w-max min-w-0'
                label={t('jobs')}
                value={bottomConsoleTab}
                onValueChange={(value) =>
                  setBottomConsoleTab(value as BottomConsoleTab)
                }
                options={[
                  {
                    value: 'jobs',
                    label: t('jobs'),
                    accessory:
                      activeJobs.length > 0 ? (
                        <span className='ml-1 inline-block size-1.5 rounded-full bg-emerald-500 animate-pulse' />
                      ) : undefined,
                  },
                  {value: 'logs', label: t('logs')},
                  {value: 'preview', label: t('preview')},
                  {value: 'checkpoint', label: t('checkpoint')},
                ]}
                />
              </div>

              <div className='flex shrink-0 items-center gap-1.5'>
                {activeJob ? (
                  <div className='flex items-center gap-1' data-testid='studio-active-job'>
                    <Button size='sm' variant='ghost' onClick={() => openJobDetail(activeJob)}>
                      {tJob('viewActiveJob', {id: activeJob.id})}
                    </Button>
                    {getJobActionState(activeJob, jobTableActor).canForceStop ? (
                      <Button size='sm' variant='ghost' className='text-destructive' disabled={Boolean(jobBulk.running)} onClick={() => handleJobTableAction('forceStop', activeJob)}>
                        {tJob('forceStop')}
                      </Button>
                    ) : null}
                  </div>
                ) : null}
                {!isConsoleMaximized ? (
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <Button
                        size='icon'
                        variant='ghost'
                        className={cn(
                          'size-7 rounded-[var(--radius-control)] text-muted-foreground hover:text-foreground',
                          isConsoleExpanded && 'text-primary bg-primary/10',
                        )}
                        onClick={handleToggleConsoleHeight}
                      >
                        <ChevronsUpDown className='size-3.5' />
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent side='left'>
                      {isConsoleExpanded
                        ? t('collapseConsoleHeight')
                        : t('expandConsoleHeight')}
                    </TooltipContent>
                  </Tooltip>
                ) : null}
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      size='icon'
                      variant='ghost'
                      className='size-7 rounded-[var(--radius-control)] text-muted-foreground hover:text-foreground'
                      onClick={() => setIsConsoleMaximized((prev) => !prev)}
                    >
                      {isConsoleMaximized ? (
                        <Minimize2 className='size-3.5' />
                      ) : (
                        <Maximize2 className='size-3.5' />
                      )}
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent side='left'>
                    {isConsoleMaximized
                      ? t('restoreConsole')
                      : t('maximizeConsole')}
                  </TooltipContent>
                </Tooltip>
              </div>
            </div>

            <div
              className={cn(
                'min-h-0 flex-1',
                bottomConsoleTab === 'jobs' || bottomConsoleTab === 'preview'
                  ? 'overflow-hidden'
                  : 'overflow-auto p-3',
              )}
            >
              {bottomConsoleTab === 'jobs' ? (
                <div className='flex h-full min-h-0 flex-col'>
                  <JobTableToolbar
                    preset='task'
                    query={jobTableQuery}
                    onQueryChange={patchJobTableQuery}
                    statusCounts={jobTableList.statusCounts}
                    testIdPrefix='studio-job'
                  />
                  <JobTable
                    preset='task'
                    data={jobTableList}
                    query={jobTableQuery}
                    onQueryChange={patchJobTableQuery}
                    pageSize={STUDIO_JOB_PAGE_SIZE}
                    sparklines={jobTableSparklines}
                    actor={jobTableActor}
                    initiatorUsers={workspaceUsers}
                    currentUserId={currentUser?.id}
                    currentUsername={
                      currentUser?.username || currentUser?.nickname
                    }
                    activeJobId={selectedJobId}
                    selection={{
                      ids: jobTableSelection,
                      onChange: setJobTableSelection,
                    }}
                    bulkBar={
                      <BatchBar
                        placement='center'
                        selectedCount={jobTableSelection.size}
                        selectedText={
                          <span className='whitespace-nowrap tabular-nums'>
                            {tJob('selected', {count: jobTableSelection.size})}
                          </span>
                        }
                        clearLabel={tJob('clearSelection')}
                        busy={Boolean(jobBulk.running)}
                        testId='studio-job-bulk'
                        result={
                          jobBulk.result ? (
                            <>
                              {tJob('bulk.result', {
                                ok: jobBulk.result.ok,
                                failed: jobBulk.result.failures.length,
                                skipped: jobBulk.result.skipped,
                              })}
                              {jobBulk.result.failures
                                .slice(0, 3)
                                .map((item) => (
                                  <span
                                    key={item.id}
                                    className='ml-2 text-destructive'
                                  >
                                    {tJob('bulk.itemFailed', {
                                      id: item.id,
                                      message: item.message,
                                    })}
                                  </span>
                                ))}
                            </>
                          ) : null
                        }
                        onClear={() => {
                          setJobTableSelection(new Set());
                          jobBulk.clearResult();
                        }}
                      >
                        <span className='flex flex-wrap items-center gap-1'>
                          {STUDIO_JOB_ACTIONS.map((action) => (
                            <ArcButton
                              key={action}
                              type='button'
                              size='sm'
                              variant='secondary'
                              disabled={
                                Boolean(jobBulk.running) ||
                                actionPending !== null ||
                                (action === 'recover' &&
                                  jobTableActor.disableRecover) ||
                                !jobTableSelectedJobs.some((job) =>
                                  canApplyJobBulkAction(action, job),
                                )
                              }
                              onClick={() =>
                                setPendingJobAction({
                                  scope: 'bulk',
                                  action,
                                  jobs: jobTableSelectedJobs,
                                })
                              }
                            >
                              {tJob(action)}
                            </ArcButton>
                          ))}
                          <Button
                            type='button'
                            size='sm'
                            variant='destructive'
                            disabled={Boolean(jobBulk.running)}
                            data-testid='studio-job-bulk-force-stop'
                            onClick={() =>
                              setPendingJobForceStop(jobTableSelectedJobs)
                            }
                          >
                            {tJob('forceStop')}
                          </Button>
                          <Button
                            type='button'
                            size='sm'
                            variant='destructive'
                            disabled={Boolean(jobBulk.running)}
                            data-testid='studio-job-bulk-delete'
                            onClick={() =>
                              setPendingJobDelete(jobTableSelectedJobs)
                            }
                          >
                            {tJob('delete')}
                          </Button>
                        </span>
                      </BatchBar>
                    }
                    onRowActivate={openJobDetail}
                    onOpenDetail={openJobDetail}
                    onAction={handleJobTableAction}
                    testIdPrefix='studio-job'
                  />
                </div>
              ) : bottomConsoleTab === 'logs' ? (
                <ConsolePanel
                  job={selectedJob}
                  logsResult={jobLogs}
                  loading={logsLoading}
                  filterMode={logFilterMode}
                  onFilterChange={setLogFilterMode}
                  logRole={logRole}
                  onLogRoleChange={setLogRole}
                  logPod={logPod}
                  onLogPodChange={setLogPod}
                  tailLines={jobLogsTailLines}
                  onTailLinesChange={setJobLogsTailLines}
                  hasMoreLogs={jobLogsHasMore}
                  loadingEarlier={jobLogsLoadingEarlier}
                  onLoadEarlier={loadEarlierJobLogs}
                  onExpand={() => {
                    setLogsDialogOpen(true);
                  }}
                />
              ) : bottomConsoleTab === 'preview' ? (
                <PreviewWorkspacePanel
                  job={previewJob}
                  previewSnapshot={previewSnapshot}
                  datasets={previewDatasets}
                  selectedDatasetName={selectedPreviewDataset?.name || ''}
                  loading={
                    actionPending === 'preview' || previewSnapshotLoading
                  }
                  monacoTheme={monacoTheme}
                  onSelectDataset={setPreviewDatasetName}
                />
              ) : (
                <CheckpointWorkspacePanel
                  job={selectedJob}
                  checkpointSnapshot={checkpointSnapshot}
                  loading={checkpointLoading}
                  checkpointFiles={checkpointFiles}
                  checkpointFilesLoading={checkpointFilesLoading}
                  onInspectCheckpointFile={handleInspectCheckpointFile}
                  inspectLoadingPath={checkpointInspectDialogLoading}
                  onRefresh={reloadCheckpoint}
                />
              )}
            </div>
          </CardContent>
        </Card>
      </div>
      )}

      <GlobalVariableDialog
        open={globalVariableDialogOpen}
        onOpenChange={(open) => {
          setGlobalVariableDialogOpen(open);
          if (!open) {
            setEditingGlobalVariable(null);
          }
        }}
        variable={editingGlobalVariable}
        isAdmin={currentUser?.is_admin ?? false}
        onSaved={loadGlobalVariables}
        onSave={handleSaveGlobalVariable}
      />

      <CustomVariableDialog
        open={customVariableDialogOpen}
        onOpenChange={(open) => {
          setCustomVariableDialogOpen(open);
          if (!open) {
            setEditingCustomVariable(null);
          }
        }}
        variable={editingCustomVariable}
        existingKeys={customVariableRows.map((item) => item.key)}
        onSave={handleSaveCustomVariable}
      />

      <ArcDialog
        open={scheduleDialogOpen}
        onOpenChange={(open) => {
          if (open) {
            setScheduleDraft(
              extractTaskScheduleValue(editor.definition || {}),
            );
            setScheduleDialogOpen(true);
            return;
          }
          if (hasScheduleDraftDiff) {
            setScheduleDiscardConfirmOpen(true);
            return;
          }
          setScheduleDialogOpen(false);
        }}
      >
        <ArcDialogContent
          className='arc-compact h-[90vh]! w-[min(96vw,1280px)]!'
          bodyClassName='flex min-h-0 flex-1 flex-col p-0! overflow-hidden'
          title={t('taskSchedule')}
        >
          <div className='min-h-0 flex-1 overflow-y-auto px-5 py-4'>
            <TaskScheduleSidebarPanel
              value={scheduleDraft}
              lastTriggeredAt={
                selectedScheduleNode?.schedule_last_triggered_at
              }
              nextTriggeredAt={
                selectedScheduleNode?.schedule_next_triggered_at
              }
              onChange={handleScheduleDraftChange}
              hasUnsavedChanges={isScheduleUnsaved(scheduleDraft)}
              taskId={editor.id}
              taskName={editor.name}
              taskClusterEnv={currentCluster?.environment}
              canEdit={editor.canEdit ?? true}
              className='mx-auto w-full max-w-6xl'
            />
          </div>
          <div className='flex items-center justify-end gap-2 border-t border-border/60 px-5 py-3.5'>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => {
                if (hasScheduleDraftDiff) {
                  setScheduleDiscardConfirmOpen(true);
                  return;
                }
                setScheduleDraft(
                  extractTaskScheduleValue(editor.definition || {}),
                );
                setScheduleDialogOpen(false);
              }}
            >
              {t('cancel')}
            </ArcButton>
            <ArcButton
              type='button'
              variant='primary'
              size='sm'
              onClick={handleConfirmScheduleDialog}
            >
              {t('confirm')}
            </ArcButton>
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <ConfirmDialog
        open={scheduleDiscardConfirmOpen}
        onOpenChange={setScheduleDiscardConfirmOpen}
        title={t('leaveUnsavedTitle')}
        description={t('scheduleUnsavedHint')}
        cancelLabel={t('leaveStay')}
        confirmLabel={t('leaveDiscardAndLeave')}
        confirmVariant='danger'
        dialogTestId='schedule-discard-confirm'
        onConfirm={() => {
          setScheduleDiscardConfirmOpen(false);
          setScheduleDraft(extractTaskScheduleValue(editor.definition || {}));
          setScheduleDialogOpen(false);
        }}
      />

      <ArcDialog
        open={curatedReplaceDialogOpen}
        onOpenChange={(open) => {
          setCuratedReplaceDialogOpen(open);
          if (!open) {
            setPendingCuratedInsert(null);
          }
        }}
      >
        <ArcDialogContent
          role='alertdialog'
          showCloseButton={false}
          className='arc-compact w-[min(calc(100vw-2rem),420px)]!'
          onPointerDownOutside={(event) => event.preventDefault()}
          title={t('curatedReplaceTitle')}
          description={t('curatedReplaceConfirm')}
        >
          <div className='flex flex-col-reverse gap-2 sm:flex-row sm:justify-end'>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => {
                setCuratedReplaceDialogOpen(false);
                setPendingCuratedInsert(null);
              }}
            >
              {t('cancel')}
            </ArcButton>
            <ArcButton
              type='button'
              variant='primary'
              size='sm'
              onClick={handleConfirmCuratedReplace}
            >
              {t('curatedReplaceConfirmAction')}
            </ArcButton>
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog
        open={curatedSaveDialogOpen}
        onOpenChange={(open) => {
          if (!curatedSaving) {
            setCuratedSaveDialogOpen(open);
          }
        }}
      >
        <ArcDialogContent
          className='arc-compact w-[min(calc(100vw-2rem),460px)]!'
          aria-describedby={undefined}
          title={t('saveAsCurated')}
        >
          <div className='grid gap-4'>
            <div className='grid gap-2'>
              <div className='flex items-center gap-2'>
                <Label htmlFor='curated-save-name'>
                  {t('curatedSaveName')}
                </Label>
                <HelpHint
                  label={t('saveAsCurated')}
                  content={t('curatedVarsHint')}
                  data-testid='curated-save-vars-hint'
                />
              </div>
              <Input
                id='curated-save-name'
                value={curatedSaveName}
                onChange={(e) => setCuratedSaveName(e.target.value)}
                disabled={curatedSaving}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    void handleConfirmSaveAsCuratedTemplate();
                  }
                }}
              />
            </div>
            <div className='grid gap-2'>
              <Label htmlFor='curated-save-desc'>
                {t('curatedSaveDescription')}
              </Label>
              <Input
                id='curated-save-desc'
                value={curatedSaveDescription}
                onChange={(e) => setCuratedSaveDescription(e.target.value)}
                disabled={curatedSaving}
                placeholder={t('curatedSaveDescriptionPlaceholder')}
              />
            </div>
            <div className='grid gap-2'>
              <Label htmlFor='curated-save-section'>
                {t('curatedSaveSection')}
              </Label>
              <Select
                value={curatedSaveSection}
                onValueChange={(value) =>
                  setCuratedSaveSection(value as SyncCuratedSection)
                }
                disabled={curatedSaving}
              >
                <SelectTrigger
                  id='curated-save-section'
                  className='h-9 w-full text-sm'
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <CuratedSectionOptions />
                </SelectContent>
              </Select>
            </div>
            <div className='flex items-center justify-end gap-2 border-t border-border/50 pt-4'>
              <ArcButton
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => setCuratedSaveDialogOpen(false)}
                disabled={curatedSaving}
              >
                {t('cancel')}
              </ArcButton>
              <ArcButton
                type='button'
                variant='primary'
                size='sm'
                loading={curatedSaving}
                onClick={() => void handleConfirmSaveAsCuratedTemplate()}
                disabled={curatedSaving || !curatedSaveName.trim()}
              >
                {t('confirm')}
              </ArcButton>
            </div>
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog
        open={publishDialogOpen}
        onOpenChange={(open) => {
          if (!publishing) {
            setPublishDialogOpen(open);
          }
        }}
      >
        <ArcDialogContent
          className='arc-compact w-[min(calc(100vw-2rem),440px)]!'
          aria-describedby={undefined}
          onOpenAutoFocus={(event) => {
            event.preventDefault();
            document.getElementById('publish-version-comment')?.focus();
          }}
          title={
            <span className='flex items-center gap-1.5'>
              <span>{t('publishNewVersion')}</span>
              <Tooltip>
                <TooltipTrigger asChild>
                  <button
                    type='button'
                    className='text-muted-foreground/60 hover:text-foreground'
                    aria-label={t('helpLabel')}
                  >
                    <CircleHelp className='size-3.5' />
                  </button>
                </TooltipTrigger>
                <TooltipContent
                  side='bottom'
                  className='max-w-[320px] text-xs font-normal leading-relaxed'
                >
                  {t('versionManagementDesc')}
                </TooltipContent>
              </Tooltip>
            </span>
          }
        >
          <div className='space-y-4'>
            <ArcField
              id='publish-version-comment'
              label={t('publishComment')}
              value={publishComment}
              onChange={(e) => setPublishComment(e.target.value)}
              placeholder={t('publishCommentPlaceholder')}
              disabled={publishing}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  void handleConfirmPublish();
                }
              }}
            />
            <div className='flex items-center justify-end gap-2 border-t border-border/50 pt-4'>
              <ArcButton
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => setPublishDialogOpen(false)}
                disabled={publishing}
              >
                {t('cancel')}
              </ArcButton>
              <ArcButton
                type='button'
                variant='primary'
                size='sm'
                loading={publishing}
                onClick={() => void handleConfirmPublish()}
              >
                {t('confirm')}
              </ArcButton>
            </div>
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <StudioActionErrorDialog
        error={actionError}
        onOpenChange={(open) => {
          if (!open) {
            setActionError(null);
          }
        }}
      />

      <ArcDialog open={validationOpen} onOpenChange={setValidationOpen}>
        <ArcDialogContent
          aria-describedby={undefined}
          data-testid='validation-result-dialog'
          title={validationTitle}
          className={cn(
            'arc-compact flex h-auto max-h-[85vh]! flex-col overflow-hidden',
            (validationResult?.checks?.length ?? 0) > 0
              ? 'w-[min(94vw,820px)]!'
              : 'w-[min(94vw,640px)]!',
          )}
          bodyClassName='flex min-h-0 flex-1 flex-col overflow-hidden p-0!'
          onCloseAutoFocus={(event) => {
            if (pendingLocateLineRef.current !== null) {
              const targetLine = pendingLocateLineRef.current;
              pendingLocateLineRef.current = null;
              event.preventDefault();
              focusEditorLine(targetLine);
            }
          }}
        >
          <ValidationResultPanel
            result={validationResult}
            retesting={actionPending === 'test_connections'}
            onRetest={
              validationSource === 'connection_test' &&
              (!editor.id || editor.canEdit)
                ? () => void handleTestConnections()
                : undefined
            }
            resolveEditorLine={resolveValidationCheckLine}
            onLocateCheck={handleLocateValidationCheck}
          />
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog
        open={previewRunDialog.open}
        onOpenChange={(open) =>
          setPreviewRunDialog((current) => ({...current, open}))
        }
      >
        <ArcDialogContent
          className='arc-compact w-[min(calc(100vw-2rem),448px)]!'
          title={t('previewSettings')}
          description={t('previewRowLimitDesc')}
        >
          <div className='grid gap-3'>
            <div className='grid gap-2'>
              <Label htmlFor='preview-row-limit'>{t('previewRowLimit')}</Label>
              <Input
                id='preview-row-limit'
                type='number'
                min={1}
                max={10000}
                value={previewRunDialog.rowLimit}
                onChange={(event) =>
                  setPreviewRunDialog((current) => ({
                    ...current,
                    rowLimit: event.target.value,
                  }))
                }
              />
              <div className='text-xs text-muted-foreground'>
                {t('previewRowLimitWarning')}
              </div>
            </div>
            <div className='grid gap-2'>
              <Label htmlFor='preview-timeout-minutes'>
                {t('previewTimeoutMinutes')}
              </Label>
              <Input
                id='preview-timeout-minutes'
                type='number'
                min={1}
                max={1440}
                value={previewRunDialog.timeoutMinutes}
                onChange={(event) =>
                  setPreviewRunDialog((current) => ({
                    ...current,
                    timeoutMinutes: event.target.value,
                  }))
                }
              />
              <div className='text-xs text-muted-foreground'>
                {t('previewTimeoutMinutesDesc')}
              </div>
            </div>
            <div className='flex justify-end gap-2 border-t border-border/50 pt-4'>
              <ArcButton
                type='button'
                variant='secondary'
                size='sm'
                onClick={() =>
                  setPreviewRunDialog((current) => ({...current, open: false}))
                }
              >
                {t('cancel')}
              </ArcButton>
              <ArcButton
                type='button'
                variant='primary'
                size='sm'
                onClick={() => void handleConfirmPreview()}
              >
                {t('startPreview')}
              </ArcButton>
            </div>
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog
        open={dagOpen}
        onOpenChange={(open) => {
          setDagOpen(open);
          if (!open) {
            setDagError(null);
          }
        }}
      >
        <ArcDialogContent
          className={cn(
            'arc-compact flex flex-col overflow-hidden',
            dagError
              ? 'h-auto max-h-[85vh]! w-[min(94vw,672px)]!'
              : 'h-[88vh]! w-[min(92vw,1400px)]!',
          )}
          bodyClassName={
            dagError
              ? 'flex min-h-0 flex-1 flex-col overflow-hidden'
              : 'flex min-h-0 flex-1 flex-col p-0! overflow-hidden'
          }
          title={dagError ? 'DAG 生成未通过' : t('dagPreview')}
          description={
            !dagError
              ? t('dagSummary', {
                  nodes: dagNodes.length,
                  edges: dagEdges.length,
                })
              : undefined
          }
        >
          {dagError ? (
            <div className='min-h-0 flex-1 overflow-auto pr-1'>
              <StudioErrorDiagnosticsView error={dagError} />
            </div>
          ) : dagWebUIJob ? (
            <div className='min-h-0 flex-1 px-5 pb-4 pt-3'>
              <JobTopology mode='plan' jobDag={dagWebUIJob.jobDag} warnings={dagWarnings} />
            </div>
          ) : (
            <div className='min-h-0 flex-1 overflow-auto p-5'>
              <Card>
                <CardHeader className='pb-3'>
                  <CardTitle className='text-sm'>{t('rawDagJson')}</CardTitle>
                </CardHeader>
                <CardContent>
                  <pre className='max-h-[560px] overflow-auto whitespace-pre-wrap break-all text-xs text-muted-foreground'>
                    {JSON.stringify(dagResult, null, 2)}
                  </pre>
                </CardContent>
              </Card>
            </div>
          )}
        </ArcDialogContent>
      </ArcDialog>

      <JobDetailDialog
        job={detailJob}
        onSelectRun={(next) => openJobDetail(next, detailTab)}
        open={detailJob !== null}
        onOpenChange={(open) => {
          if (!open) {
            setDetailJobId(null);
          }
        }}
        tab={detailTab}
        onTabChange={setDetailTab}
        actionContext={{
          isAdmin: currentUser?.is_admin ?? false,
          isOwner: editor.isOwner ?? true,
          canRun: editor.canRun ?? true,
          currentUserId: currentUser?.id,
          disableRecover:
            hasActiveRun || hasActivePreview || actionPending !== null,
        }}
        onRecover={() => {
          if (detailJob) {
            handleJobTableAction('recover', detailJob);
          }
        }}
        onForceStop={(job) => handleJobTableAction('forceStop', job)}
        onCancel={(jobId) =>
          setPendingJobAction({scope: 'single', action: 'stop', jobId})
        }
        onSavepointStop={(jobId) =>
          setPendingJobAction({scope: 'single', action: 'savepointStop', jobId})
        }
        monacoTheme={monacoTheme}
        logsSlot={
          <ConsolePanel
            job={detailJob}
            logsResult={jobLogs}
            loading={logsLoading}
            filterMode={logFilterMode}
            onFilterChange={setLogFilterMode}
            logRole={logRole}
            onLogRoleChange={setLogRole}
            logPod={logPod}
            onLogPodChange={setLogPod}
            tailLines={jobLogsTailLines}
            onTailLinesChange={setJobLogsTailLines}
            hasMoreLogs={jobLogsHasMore}
            loadingEarlier={jobLogsLoadingEarlier}
            onLoadEarlier={loadEarlierJobLogs}
            onOpenK8sEvents={() => setDetailTab('k8s-events')}
            onExpand={() => {
              setLogsDialogOpen(true);
            }}
          />
        }
        checkpointSlot={
          <CheckpointWorkspacePanel
            job={detailJob}
            checkpointSnapshot={checkpointSnapshot}
            loading={checkpointLoading}
            checkpointFiles={checkpointFiles}
            checkpointFilesLoading={checkpointFilesLoading}
            onInspectCheckpointFile={handleInspectCheckpointFile}
            inspectLoadingPath={checkpointInspectDialogLoading}
            onRefresh={reloadCheckpoint}
          />
        }
      />

      <ArcDialog
        open={Boolean(versionPreview)}
        onOpenChange={(open) => {
          if (!open) {
            setVersionPreview(null);
          }
        }}
      >
        <ArcDialogContent
          className='arc-compact w-[min(94vw,1024px)]!'
          title={`${t('versionPreview')}${versionPreview ? ` v${versionPreview.version}` : ''}`}
        >
          <pre className='max-h-[70vh] overflow-auto rounded-lg border p-4 text-xs text-muted-foreground'>
            {versionPreview
              ? versionPreview.content_snapshot
              : t('noVersionContent')}
          </pre>
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog
        open={Boolean(compareVersion)}
        onOpenChange={(open) => {
          if (!open) {
            setCompareVersion(null);
          }
        }}
      >
        <ArcDialogContent
          className='arc-compact h-[88vh]! w-[min(96vw,1320px)]!'
          bodyClassName='flex min-h-0 flex-1 flex-col p-0! overflow-hidden'
          title={`${t('versionCompare')}${compareVersion ? ` v${compareVersion.version}` : ''}`}
        >
          <div className='mx-5 mt-4 flex flex-wrap items-center justify-between gap-3 rounded-t-lg border border-b-0 border-border/60 bg-muted/20 px-3 py-2 text-xs text-muted-foreground'>
            <div className='flex items-center gap-2'>
              <GitCompareArrows className='size-4 text-primary' />
              <Badge variant='outline'>Diff</Badge>
              <Badge variant='outline'>{t('readOnly')}</Badge>
              <Badge variant='outline'>Side by Side</Badge>
            </div>
            <div className='flex flex-wrap items-center gap-2'>
              <div className='flex items-center gap-2 rounded-md border border-border/60 bg-background/70 px-2 py-1'>
                <LayoutPanelTop className='size-3.5' />
                <span>
                  v{compareVersion?.version || '-'} /{' '}
                  {compareVersion?.name_snapshot || t('historicalVersion')}
                </span>
              </div>
              <div className='flex items-center gap-2 rounded-md border border-border/60 bg-background/70 px-2 py-1'>
                <Columns2 className='size-3.5' />
                <span>
                  {t('currentEditing')} / {editor.name || t('unnamedFile')}
                </span>
              </div>
              <div className='flex items-center gap-1.5 text-xs ml-auto'>
                <span className='inline-flex items-center gap-1 rounded border border-emerald-500/30 bg-emerald-500/15 px-2 py-0.5 font-mono text-[11px] font-medium text-emerald-600 dark:text-emerald-400'>
                  + 新增
                </span>
                <span className='inline-flex items-center gap-1 rounded border border-red-500/30 bg-red-500/15 px-2 py-0.5 font-mono text-[11px] font-medium text-red-600 dark:text-red-400'>
                  - 删除
                </span>
              </div>
            </div>
          </div>
          <div className='mx-5 mb-5 min-h-0 flex-1 overflow-hidden rounded-lg border border-border/60'>
            <MonacoDiffEditor
              height='100%'
              theme={
                resolvedTheme === 'light'
                  ? 'sync-diff-light'
                  : 'sync-diff-dark'
              }
              language={
                (compareVersion?.content_format_snapshot ||
                  editor.contentFormat) === 'json'
                  ? 'json'
                  : 'sync-hocon'
              }
              original={compareVersion?.content_snapshot || ''}
              modified={editor.content || ''}
              options={{
                renderSideBySide: true,
                automaticLayout: true,
                readOnly: true,
                minimap: {enabled: false},
                fontSize: 13,
                scrollBeyondLastLine: false,
                diffAlgorithm: 'advanced',
                renderIndicators: true,
                ignoreTrimWhitespace: false,
              }}
            />
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <ExpandedJobLogsDialog
        open={logsDialogOpen}
        onOpenChange={setLogsDialogOpen}
        job={selectedJob}
        logsResult={expandedJobLogs ?? jobLogs}
        loading={
          expandedJobLogs
            ? expandedLogsLoading
            : expandedLogsLoading || logsLoading
        }
        filterMode={logFilterMode}
        onFilterChange={setLogFilterMode}
        keyword={logSearchTerm}
        onKeywordChange={setLogSearchTerm}
        logRole={logRole}
        onLogRoleChange={setLogRole}
        logPod={logPod}
        onLogPodChange={setLogPod}
        tailLines={expandedJobLogs ? expandedLogsTailLines : jobLogsTailLines}
        onTailLinesChange={
          expandedJobLogs ? setExpandedJobLogsTailLines : setJobLogsTailLines
        }
        hasMoreLogs={expandedJobLogs ? expandedLogsHasMore : jobLogsHasMore}
        loadingEarlier={
          expandedJobLogs ? expandedLogsLoadingEarlier : jobLogsLoadingEarlier
        }
        onLoadEarlier={
          expandedJobLogs ? loadEarlierExpandedLogs : loadEarlierJobLogs
        }
        onOpenK8sEvents={
          detailJob !== null ? () => setDetailTab('k8s-events') : undefined
        }
      />

      <CheckpointInspectDialog
        open={checkpointInspectDialogOpen}
        onOpenChange={setCheckpointInspectDialogOpen}
        result={checkpointInspectDialogResult}
        t={t}
        onResultUpdate={setCheckpointInspectDialogResult}
      />

      <ArcDialog
        open={treeDialog.open}
        onOpenChange={(open) => setTreeDialog((prev) => ({...prev, open}))}
      >
        <ArcDialogContent
          className='arc-compact w-[min(calc(100vw-2rem),448px)]!'
          title={
            treeDialog.action === 'create-folder'
              ? t('newFolder')
              : treeDialog.action === 'create-file'
                ? t('newFile')
                : treeDialog.action === 'move'
                  ? t('moveTo')
                  : treeDialog.action === 'delete'
                    ? t('deleteConfirm')
                    : t('rename')
          }
        >
          <div className='grid gap-3'>
            {treeDialog.action === 'delete' ? (
              <div className='grid gap-3'>
                <div className='rounded-lg border border-border/40 bg-muted/10 p-3 text-sm'>
                  {t('willDelete')}
                  {treeDialog.targetNode?.node_type === 'folder'
                    ? t('folder')
                    : t('file')}
                  <span className='mx-1 font-medium'>
                    {treeDialog.targetNode?.name}
                  </span>
                  {treeDialog.targetNode?.node_type === 'folder'
                    ? t('deleteFolderDesc')
                    : t('deleteFileDesc')}
                </div>
                <div className='grid gap-2'>
                  <Label htmlFor='tree-dialog-delete-name'>
                    {t('typeNameToDelete')}
                  </Label>
                  <Input
                    id='tree-dialog-delete-name'
                    value={treeDialog.name}
                    onChange={(event) =>
                      setTreeDialog((prev) => ({
                        ...prev,
                        name: event.target.value,
                      }))
                    }
                    placeholder={treeDialog.targetNode?.name || t('inputName')}
                  />
                </div>
              </div>
            ) : treeDialog.action === 'move' ? (
              <div className='grid gap-2'>
                <Label>{t('targetFolder')}</Label>
                <div className='max-h-[320px] overflow-auto rounded-md border border-border/60 bg-muted/10 p-2'>
                  <div className='space-y-1'>
                    {moveTargetOptions.map((option) => (
                      <button
                        key={option.value ?? 'root'}
                        type='button'
                        className={cn(
                          'flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-accent',
                          treeDialog.targetParentId === option.value
                            ? 'bg-accent text-accent-foreground'
                            : 'text-muted-foreground',
                        )}
                        style={{paddingLeft: `${8 + option.depth * 12}px`}}
                        onClick={() =>
                          setTreeDialog((prev) => ({
                            ...prev,
                            targetParentId: option.value,
                          }))
                        }
                      >
                        <Folder className='size-4 shrink-0' />
                        <span className='truncate'>{option.label}</span>
                      </button>
                    ))}
                  </div>
                </div>
              </div>
            ) : (
              <div className='grid gap-2'>
                <Label htmlFor='tree-dialog-name'>{t('name')}</Label>
                <Input
                  id='tree-dialog-name'
                  value={treeDialog.name}
                  onChange={(event) =>
                    setTreeDialog((prev) => ({
                      ...prev,
                      name: event.target.value,
                    }))
                  }
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') {
                      void handleTreeDialogSubmit();
                    }
                  }}
                  placeholder={t('workspaceNamePlaceholder')}
                />
              </div>
            )}
            <div className='flex justify-end gap-2 border-t border-border/50 pt-4'>
              <ArcButton
                type='button'
                variant='secondary'
                size='sm'
                onClick={() =>
                  setTreeDialog({
                    open: false,
                    action: null,
                    targetNode: null,
                    name: '',
                    targetParentId: null,
                  })
                }
              >
                {t('cancel')}
              </ArcButton>
              <ArcButton
                type='button'
                variant={treeDialog.action === 'delete' ? 'danger' : 'primary'}
                size='sm'
                onClick={() => void handleTreeDialogSubmit()}
              >
                {t('confirm')}
              </ArcButton>
            </div>
          </div>
        </ArcDialogContent>
      </ArcDialog>

      {production.dialog}
      {bundleDialog && (
        <TaskBundleDialog
          {...bundleDialog}
          clusters={clusters}
          tree={tree}
          clusterId={editor.clusterId}
          onImported={() => {
            void loadWorkspace(selectedNodeId);
            setManageRefreshToken((v) => v + 1);
          }}
          refreshing={loading}
          onManageTasks={() => {
            setBundleDialog(undefined);
            handleStudioViewChange('manage', 'tasks');
            setManageRefreshToken((v) => v + 1);
          }}
          onViewTask={(id) => {
            handleStudioViewChange('develop');
            const node = findTreeNode(tree, id);
            if (!node) {
              toast.warning(tAlert('deepLinkTaskNotFound', {id}));
              return;
            }
            if (!findTreeNode(filteredTree, id)) {
              setKeyword('');
              setTreeCluster('all');
              if (!findTreeNode(filterTree(tree, '', treeFilterScope, currentUser?.id), id)) {
                setTreeFilterScope('all');
              }
            }
            if (!overlaySidebars && isLeftSidebarCollapsed) {
              handleToggleLeftSidebar();
            }
            setBundleDialog(undefined);
            void handleQuickOpenFile(node);
          }}
          onClose={() => setBundleDialog(undefined)}
        />
      )}
      <StudioTreeContextMenu
        onImport={(initialId) => setBundleDialog({mode: 'import', initialId})}
        onExport={(initialId) => setBundleDialog({mode: 'export', initialId})}
        menuState={treeMenu}
        onClose={() => setTreeMenu((prev) => ({ ...prev, open: false }))}
        onCreateFile={(parent) => {
          if (parent) {
            handleInlineCreateFile(parent);
          }
        }}
        onCreateFolder={(parent) => {
          handleInlineCreateFolder(parent);
        }}
        onRename={(node) => {
          handleRenameStart(node);
        }}
        onMove={(node) => {
          openTreeDialog('move', node);
        }}
        onCopyFile={(node) => {
          void handleCopyFile(node);
        }}
        onDelete={(node) => {
          openTreeDialog('delete', node);
        }}
        onRefresh={() => {
          void loadWorkspace(selectedNodeId);
        }}
        onToggleCollapseAll={handleToggleCollapseAll}
        foldersExpanded={expandedFolderIds.length > 0}
      />

      <StudioQuickOpenDialog
        open={quickOpenOpen}
        onOpenChange={setQuickOpenOpen}
        tree={tree}
        recentJobs={jobs.map((j) => ({
          id: j.id,
          task_id: j.task_id,
          platform_job_id: j.platform_job_id,
          status: j.status,
          task_name: findTreeNode(tree, j.task_id)?.name || j.platform_job_id,
        }))}
        onSelectFile={handleQuickOpenFile}
        onSelectJob={async (jobId) => {
          await handleLocateJobId(String(jobId));
        }}
        onNewFile={() => {
          if (selectedFolder) {
            handleInlineCreateFile(selectedFolder);
          } else {
            toast.error(t('selectFolderBeforeCreateFile'));
          }
        }}
        onNewFolder={() => {
          handleInlineCreateFolder(selectedFolder);
        }}
      />

      {pendingJobAction?.action === 'recover' ? (
        <JobRecoverConfirmDialog
          open
          jobs={
            pendingJobAction.scope === 'bulk'
              ? pendingJobAction.jobs
              : [pendingJobAction.job]
          }
          bulk={pendingJobAction.scope === 'bulk'}
          draft={
            pendingJobAction.scope === 'draft'
              ? {cluster: currentCluster}
              : undefined
          }
          onOpenChange={(open) => !open && setPendingJobAction(null)}
          onConfirm={confirmJobAction}
          dialogTestId='studio-job-action-confirm'
        />
      ) : (
        <ConfirmDialog
          open={pendingJobAction !== null}
          onOpenChange={(open) => !open && setPendingJobAction(null)}
          title={
            pendingJobAction?.scope === 'bulk'
              ? tJob(`confirm.${pendingJobAction.action}Title`, {
                  count: pendingJobAction.jobs.length,
                })
              : pendingJobAction
                ? t(`jobConfirm.${pendingJobAction.action}Title`, {
                    id: pendingJobAction.jobId,
                  })
                : ''
          }
          description={
            pendingJobAction && t(`jobConfirm.${pendingJobAction.action}Desc`)
          }
          cancelLabel={tJob('confirm.cancel')}
          confirmLabel={
            pendingJobAction?.scope === 'bulk'
              ? tJob(`confirm.${pendingJobAction.action}Confirm`)
              : pendingJobAction
                ? t(`jobConfirm.${pendingJobAction.action}Confirm`)
                : ''
          }
          confirmVariant='danger'
          onConfirm={confirmJobAction}
          dialogTestId='studio-job-action-confirm'
        >
          {pendingJobAction?.scope === 'bulk' && (
            <JobBulkPreviewSummary
              action={pendingJobAction.action}
              jobs={pendingJobAction.jobs}
            />
          )}
        </ConfirmDialog>
      )}

      <JobDeleteConfirmDialog
        open={pendingJobDelete !== null}
        count={pendingJobDelete?.length ?? 0}
        onOpenChange={(open) => !open && setPendingJobDelete(null)}
        onConfirm={confirmJobDelete}
      />

      <ConfirmDialog
        open={pendingJobForceStop !== null}
        onOpenChange={(open) => !open && setPendingJobForceStop(null)}
        title={tJob('confirm.forceStopTitle', {
          count: pendingJobForceStop?.length ?? 0,
        })}
        description={tJob('confirm.forceStopDesc')}
        cancelLabel={tJob('confirm.cancel')}
        confirmLabel={tJob('confirm.forceStopConfirm')}
        confirmVariant='danger'
        onConfirm={confirmJobForceStop}
        dialogTestId='studio-job-force-stop-confirm'
      />

      <WorkbenchLeaveDialog
        open={leaveGuard.leaveDialogOpen}
        busy={leaveActionBusy || draftSaveStatus === 'saving'}
        onOpenChange={(open) => {
          if (!open) {
            handleLeaveStay();
          }
        }}
        onStay={handleLeaveStay}
        onSaveAndLeave={() => {
          void handleLeaveSaveAndLeave();
        }}
        onDiscardAndLeave={handleLeaveDiscardAndLeave}
      />
    </div>
  );
}
