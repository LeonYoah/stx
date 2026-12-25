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
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import type {ReactNode} from 'react';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import en from '@/lib/i18n/locales/en.json';
import type {SyncEngineEvent, SyncJobInstance} from '@/lib/services/sync';
import {
  displayTableLabel,
  flowBranches,
  groupEndpoints,
  highlightedVertices,
  hasBackpressure,
  sourceFill,
  sinkFill,
} from '../flow-model';
import {normalizeJobDag, buildMetricIndex, type DagVertex} from '../dag-model';
import {
  flowStatusTone,
  isUnlocatedFlowFailure,
  summarizeFlowMetrics,
  type FlowContext,
  type Stage,
} from '../JobFlowView';
import JobTopology from '../JobTopology';
import {JobDetailDialog} from '../JobDetailDialog';
import {
  extractSchemaDdl,
  FlowTrack as Track,
  useFlowEvents,
  isFailedFlowEvent,
  isJobFailedFlowEvent,
  isOperatorFailedFlowEvent,
  resolveEventTrackTones,
  resolveFlowFallback,
  resolveFlowTrackMode,
} from '../FlowTrack';
import {
  FlowScene,
  NEUTRAL,
  WARN,
  shouldAnimateFlow,
  shouldRequestFlowFrame,
  useFlowMotion,
} from '../migration-ledger';
import {useJobEvents} from '../../use-job-events';
import {
  schemaChangeSummary,
  schemaEventLabelKey,
  buildTimelineRows,
  delaySampleRange,
  orderTimelineEvents,
} from '../../JobEventTimelineDialog';
import {
  delayMilliseconds,
  engineEventLabelKey,
  jobStatusLabelKey,
} from '../../event-copy';

const getEventChannel = vi.hoisted(() => vi.fn());
vi.mock('next/navigation', () => ({useRouter: () => ({push: vi.fn()})}));
vi.mock('@/lib/services', () => ({default: {sync: {getEventChannel}}}));
vi.mock('../JobDagCanvas', () => ({
  default: () => <div data-testid='topology-canvas' />,
}));
vi.mock('../../StudioDialogs', () => ({JobScriptDialogContent: () => null}));
vi.mock('../JobMetricsPanel', () => ({JobMetricsPanel: () => null}));
vi.mock('../../use-job-events', () => ({useJobEvents: vi.fn()}));

const mockedUseJobEvents = vi.mocked(useJobEvents);

const event = (
  id: number,
  eventType: string,
  extra: Partial<SyncEngineEvent> = {},
): SyncEngineEvent => ({
  id,
  cluster_id: 1,
  engine_job_id: '1001',
  event_type: eventType,
  event_time_ms: id * 1000,
  payload: {},
  received_at: '',
  ...extra,
});

const wrap = (node: ReactNode) => (
  <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
    {node}
  </NextIntlClientProvider>
);

const stages: Stage[] = [
  {type: 'source', label: 'Postgres', onClick: vi.fn(), count: 12},
  {type: 'sink', label: 'Jdbc-MultiTableSink', onClick: vi.fn(), count: 12},
];

function FlowTrack({
  jobId,
  running,
  ...props
}: {
  jobId: number;
  context: FlowContext;
  running: boolean;
  moving: boolean;
  failed: boolean;
  canceled: boolean;
  stages: Stage[];
}) {
  const data = useFlowEvents(jobId, props.context, running);
  return (
    <Track
      {...props}
      data={data}
      linkage={{targets: new Map(), highlight: vi.fn()}}
      clear={vi.fn()}
    />
  );
}
const transformName = 'TransformChain[Transform[0]-Sql]';
const vertices = [
  {vertexId: 1, type: 'source', connectorType: 'Source[0]-Postgres'},
  {vertexId: 2, type: 'transform', connectorType: transformName},
  {vertexId: 3, type: 'sink', connectorType: 'Sink[0]-Jdbc-MultiTableSink'},
];
const jobDag = {vertexInfoMap: vertices};
const metrics = {
  SourceReceivedCount: 150,
  SinkWriteCount: 120,
  SinkWriteQPS: 0,
};
const preference = 'stx.jobTopology.view';
const delay = {
  fresh: true,
  latest_ms: 53,
  max_1m_ms: 70,
  at: '2026-12-01T00:01:00Z',
};
const job: SyncJobInstance = {
  id: 7,
  task_id: 2,
  platform_job_id: 'stx-7',
  engine_job_id: '',
  error_message: '',
  created_by: 1,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:08:00Z',
  task_version: 1,
  run_type: 'run',
  source: 'external',
  status: 'success',
  started_at: '2026-12-01T00:00:00Z',
  finished_at: '2026-12-01T00:08:00Z',
  submit_spec: {},
  result_preview: {job_dag: jobDag, metrics},
};
const dialogProps = {
  job,
  open: true,
  onOpenChange: vi.fn(),
  tab: 'topology' as const,
  onTabChange: vi.fn(),
  actionContext: {
    isAdmin: false,
    isOwner: false,
    canRun: false,
    disableRecover: true,
  },
  onRecover: vi.fn(),
  onCancel: vi.fn(),
  onSavepointStop: vi.fn(),
  logsSlot: null,
  checkpointSlot: null,
  monacoTheme: 'light',
};
const flow = {
  active: true,
  eventsSupported: true,
  status: 'success',
  duration: '8m 00s',
};
const topologyProps = {
  mode: 'runtime' as const,
  jobId: 7,
  jobDag,
  metrics,
  flow,
  planDagEnabled: false,
};

beforeEach(() => {
  mockedUseJobEvents.mockReturnValue({
    jobId: 7,
    events: [],
    total: 0,
    loading: false,
    refreshing: false,
    error: null,
  });
  vi.stubGlobal('matchMedia', () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
  }));
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    setTransform: vi.fn(),
    clearRect: vi.fn(),
    rect: vi.fn(),
    beginPath: vi.fn(),
    fill: vi.fn(),
  } as unknown as CanvasRenderingContext2D);
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.removeItem(preference);
});

describe('流转视图状态', () => {
  it('默认拓扑图，在页签行切换并恢复本地偏好，离开流程图时隐藏切换控件', async () => {
    const first = render(wrap(<JobDetailDialog {...dialogProps} />));
    const tabs = screen.getByRole('tablist').closest('.studio-detail-tabs');
    expect(tabs).toContainElement(
      screen.getByRole('group', {name: '作业视图'}),
    );
    expect(screen.getByRole('button', {name: '拓扑图'})).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(await screen.findByTestId('topology-canvas')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: '流转视图'}));
    expect(localStorage.getItem(preference)).toBe('flow');
    const root = await screen.findByTestId('job-flow');
    expect(root).toHaveClass('w-full');
    expect(root.firstElementChild).toHaveClass('border-b');
    expect(root.firstElementChild).not.toHaveClass('rounded-[22px]');
    expect(
      root.querySelector('canvas')?.closest('[class*="rounded-"]'),
    ).toBeNull();
    expect(root.lastElementChild).toHaveClass('mx-auto', 'max-w-[720px]');
    expect(root).toHaveTextContent('已完成 · 8m 00s');
    first.unmount();
    const second = render(wrap(<JobDetailDialog {...dialogProps} />));
    expect(await screen.findByTestId('job-flow')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: '拓扑图'}));
    expect(localStorage.getItem(preference)).toBe('topology');
    second.rerender(wrap(<JobDetailDialog {...dialogProps} tab='logs' />));
    expect(screen.queryByRole('group', {name: '作业视图'})).toBeNull();
    second.rerender(
      wrap(
        <JobDetailDialog
          {...dialogProps}
          job={{
            ...job,
            result_preview: {job_dag: {vertexInfoMap: vertices.slice(0, 1)}},
          }}
        />,
      ),
    );
    expect(screen.queryByRole('group', {name: '作业视图'})).toBeNull();
  });

  it('存储读写受限仍可从拓扑图切换到流转视图', async () => {
    const unavailable = () => {
      throw new Error('storage unavailable');
    };
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(unavailable);
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(unavailable);
    render(wrap(<JobDetailDialog {...dialogProps} />));
    expect(screen.getByRole('button', {name: '拓扑图'})).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    fireEvent.click(screen.getByRole('button', {name: '流转视图'}));
    expect(await screen.findByTestId('job-flow')).toBeInTheDocument();
  });

  it('仅非工作台、非 external 且有 task_id 的详情显示在工作台打开', () => {
    const internal = {...job, source: 'stx' as const, task_id: 2};
    render(
      wrap(
        <JobDetailDialog
          {...dialogProps}
          job={internal}
          showOpenInWorkbench
        />,
      ),
    );
    expect(
      screen.getByRole('button', {name: '在工作台打开'}),
    ).toBeInTheDocument();
  });

  it('外部作业、无任务或工作台内部调用都不显示工作台入口', () => {
    const {rerender} = render(
      wrap(
        <JobDetailDialog
          {...dialogProps}
          job={{...job, source: 'external', task_id: 2}}
          showOpenInWorkbench
        />,
      ),
    );
    expect(screen.queryByRole('button', {name: '在工作台打开'})).toBeNull();
    rerender(
      wrap(
        <JobDetailDialog
          {...dialogProps}
          job={{...job, source: 'stx', task_id: 0}}
          showOpenInWorkbench
        />,
      ),
    );
    expect(screen.queryByRole('button', {name: '在工作台打开'})).toBeNull();
    rerender(
      wrap(<JobDetailDialog {...dialogProps} job={{...job, source: 'stx'}} />),
    );
    expect(screen.queryByRole('button', {name: '在工作台打开'})).toBeNull();
  });

  it.each([
    ['success', '已完成', '#10b981'],
    ['FINISHED', '已完成', '#10b981'],
    ['FAILED', '失败', '#ef4444'],
    ['CANCELED', '已取消', 'var(--muted-foreground)'],
    ['SAVEPOINT_DONE', '保存点已完成', '#10b981'],
    ['SAVEPOINT_FAILED', '保存点失败', '#ef4444'],
  ])('终态 %s 显示状态和耗时并清除速率与延迟', (status, label, tone) => {
    const {container} = render(
      wrap(
        <JobTopology
          {...topologyProps}
          running
          flow={{...flow, status, delay}}
        />,
      ),
    );
    const header = container.querySelector('header');
    expect(header).toHaveTextContent(`${label} · 8m 00s`);
    expect(header).not.toHaveTextContent(/行\/秒|53 ms/);
    expect(container.querySelector('svg > g:nth-child(2) > g')).toHaveAttribute(
      'stroke',
      tone,
    );
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('仅运行中展示真实吞吐和有效延迟', () => {
    const {container} = render(
      wrap(
        <JobTopology
          {...topologyProps}
          running
          metrics={{...metrics, SinkWriteQPS: 82}}
          flow={{...flow, status: 'RUNNING', delay}}
        />,
      ),
    );
    const header = container.querySelector('header');
    expect(header).toHaveTextContent('82 行/秒');
    expect(header).toHaveTextContent('53 ms');
    expect(header).not.toHaveTextContent('8m 00s');
  });

  it.each(['failed', 'canceled'])(
    '进入 %s 时保留最后一次绘制的液位',
    (status) => {
      vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(
        1000,
      );
      const dots: number[] = [];
      const ctx = {
        fillStyle: '',
        setTransform: vi.fn(),
        beginPath: vi.fn(),
        fill: vi.fn(),
        clearRect: () => {
          dots.length = 0;
        },
        rect: (x: number, y: number) => {
          if (
            x > 230 &&
            x < 310 &&
            y > 120 &&
            y < 192 &&
            ctx.globalAlpha > 0.1
          ) {
            dots.push(y);
          }
        },
        globalAlpha: 1,
      };
      vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue(
        ctx as unknown as CanvasRenderingContext2D,
      );
      const view = (fill: number, stopped: boolean) => (
        <FlowScene
          sources={[{...stages[0], fill}]}
          sinks={[{...stages[1], fill}]}
          branches={[{from: 0, to: 0, failed: stopped && status === 'failed'}]}
          qps={0}
          moving={false}
          failed={stopped && status === 'failed'}
          canceled={stopped && status === 'canceled'}
        >
          {null}
        </FlowScene>
      );
      const {rerender} = render(view(0.7, false));
      const previous = Math.min(...dots);
      expect(previous).toBeLessThan(150);
      rerender(view(0.1, true));
      expect(Math.min(...dots)).toBe(previous);
      rerender(view(0.24, false));
      expect(Math.min(...dots)).toBeGreaterThan(previous);
    },
  );

  it('失败画布的红色弧线在中央断开且不绘制跨越断点的粒子', () => {
    const red: number[] = [];
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
    const ctx = {
      fillStyle: '',
      setTransform: vi.fn(),
      clearRect: () => {
        red.length = 0;
      },
      beginPath: vi.fn(),
      fill: vi.fn(),
      rect: (x: number, y: number) => {
        if (ctx.fillStyle === '#ef4444' && y < 110) {
          red.push(x);
        }
      },
    };
    vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue(
      ctx as unknown as CanvasRenderingContext2D,
    );
    render(
      <FlowScene
        sources={[stages[0]]}
        sinks={[stages[1]]}
        branches={[{from: 0, to: 0, failed: true}]}
        qps={100}
        moving={false}
        failed
        canceled={false}
      >
        {null}
      </FlowScene>,
    );
    expect(red.some((x) => x < 460)).toBe(true);
    expect(red.some((x) => x > 540)).toBe(true);
    expect(red.some((x) => Math.abs(x - 500) < 20)).toBe(false);
  });

  it('多管道未定位失败时目标圆柱使用中性灰且不显示健康绿色', () => {
    const {container} = render(
      <FlowScene
        sources={[stages[0], {...stages[0], ids: [2], label: 'Postgres 2'}]}
        sinks={[stages[1], {...stages[1], ids: [4], label: 'Jdbc 2'}]}
        branches={[{from: 0, to: 0, failed: false}, {from: 1, to: 1, failed: false}]}
        qps={100}
        moving={false}
        failed
        canceled={false}
        unlocatedFailure
      >
        {null}
      </FlowScene>,
    );
    expect(container.querySelector('svg g[stroke="var(--muted-foreground)"]')).toBeTruthy();
    expect(container.querySelector('svg g[stroke="#10b981"]')).toBeNull();
  });

  it('单表显示淡灰表名，多表显示数量，模式串和缺失表信息不显示', async () => {
    const single = {
      vertexInfoMap: vertices.map((vertex) => ({
        ...vertex,
        tablePaths:
          vertex.vertexId === 1 || vertex.vertexId === 3 ? ['shop.orders'] : [],
      })),
    };
    const {unmount} = render(
      wrap(<JobTopology {...topologyProps} jobDag={single} />),
    );
    const tables = screen.getAllByText('orders');
    expect(tables).toHaveLength(2);
    fireEvent.pointerEnter(tables[0], {pointerType: 'mouse'});
    await waitFor(() =>
      expect(screen.getByRole('tooltip')).toHaveTextContent('shop.orders'),
    );
    unmount();

    const multiple = {
      vertexInfoMap: vertices.map((vertex) => ({
        ...vertex,
        tablePaths:
          vertex.vertexId === 1 || vertex.vertexId === 3
            ? ['shop.orders', 'shop.customers', 'shop.products']
            : [],
      })),
    };
    const multiView = render(
      wrap(<JobTopology {...topologyProps} jobDag={multiple} />),
    );
    expect(screen.getAllByText('3 张表')).toHaveLength(2);
    fireEvent.pointerEnter(screen.getAllByText('3 张表')[0], {
      pointerType: 'mouse',
    });
    await waitFor(() =>
      expect(screen.getByRole('tooltip')).toHaveTextContent(
        'shop.orders shop.customers shop.products',
      ),
    );
    multiView.unmount();

    const ignored = {
      vertexInfoMap: vertices.map((vertex) => ({
        ...vertex,
        tablePaths:
          vertex.vertexId === 1 || vertex.vertexId === 3
            ? ['shop.*', 'shop.orders[0-9]']
            : [],
      })),
    };
    render(wrap(<JobTopology {...topologyProps} jobDag={ignored} />));
    expect(screen.queryByText('0 张表')).toBeNull();
    expect(screen.queryByText('shop.*')).toBeNull();
    expect(screen.queryByText('shop.orders[0-9]')).toBeNull();
  });

  it('长表名优先显示短名，同名表退回完整路径', () => {
    expect(displayTableLabel('e2e_real_src.cdc_events', ['e2e_real_src.cdc_events'])).toBe(
      'cdc_events',
    );
    expect(
      displayTableLabel('db_a.orders', ['db_a.orders', 'db_b.orders']),
    ).toBe('db_a.orders');
    expect(
      displayTableLabel('db_b.orders', ['db_a.orders', 'db_b.orders']),
    ).toBe('db_b.orders');
    expect(displayTableLabel('orders', ['orders'])).toBe('orders');
  });

  it('英文终态使用真实耗时，缺少结束时间时不估算耗时', () => {
    const view = (duration?: string) => (
      <NextIntlClientProvider locale='en' messages={en} timeZone='UTC'>
        <JobTopology {...topologyProps} flow={{...flow, duration}} />
      </NextIntlClientProvider>
    );
    const {rerender} = render(view('8m 00s'));
    expect(screen.getByText('Finished · 8m 00s')).toBeVisible();
    rerender(view());
    expect(screen.getByText('Finished')).toBeVisible();
    expect(screen.queryByText(/8m 00s/)).toBeNull();
  });

  it('单来源和目标显示连接器名，转换按钮显示短名，浮层和抽屉保留原名', async () => {
    const {rerender} = render(wrap(<JobTopology {...topologyProps} />));
    expect(screen.getByRole('button', {name: 'Postgres'})).toBeVisible();
    expect(
      screen.getByRole('button', {name: 'Jdbc-MultiTableSink'}),
    ).toBeVisible();
    expect(screen.queryByTestId('dag-node-drawer')).toBeNull();
    const button = screen.getByRole('button', {name: 'SqlTransform'});
    act(() => button.focus());
    expect(await screen.findByRole('tooltip')).toHaveTextContent(transformName);
    fireEvent.click(button);
    const drawer = screen.getByTestId('dag-node-drawer');
    expect(drawer).toHaveTextContent(transformName);
    expect(drawer.parentElement).toHaveFocus();
    fireEvent.click(within(drawer).getByRole('button', {name: '关闭'}));
    await waitFor(() =>
      expect(screen.queryByTestId('dag-node-drawer')).toBeNull(),
    );
    expect(button).toHaveFocus();
    for (const [connectorType, label] of [
      ['TransformChain[Transform[0]-Copy]', 'Copy'],
      ['TransformChain[Transform[0]-Sql, Transform[1]-Copy]', '2 个转换'],
    ]) {
      rerender(
        wrap(
          <JobTopology
            {...topologyProps}
            jobDag={{
              vertexInfoMap: [
                vertices[0],
                {...vertices[1], connectorType},
                vertices[2],
              ],
            }}
          />,
        ),
      );
      expect(screen.getByRole('button', {name: label})).toBeVisible();
    }
  });

  it('按吞吐和累计量计算液位，数据积压时抬升来源，缺值时保持中性', () => {
    expect(sinkFill(4, null)).toBeLessThan(sinkFill(5000, null));
    expect(sinkFill(5000, null)).toBeLessThan(sinkFill(10000000, null));
    expect(sinkFill(10000000, null)).toBe(0.88);
    expect(sinkFill(100, 1000)).toBeLessThan(sinkFill(100, 100));
    expect(sinkFill(100, null, 200)).toBeCloseTo(0.49);
    expect(sourceFill(100000, true, false, 0.88)).toBe(0.24);
    expect(sourceFill(10, false, false, 0)).toBeLessThan(
      sourceFill(1000, false, false, 0),
    );
    expect(sourceFill(10, false, true, 0.88)).toBeGreaterThan(0.88);
    expect(hasBackpressure(10, 9, undefined)).toBe(true);
    expect(hasBackpressure(10, 10, {queue: '4'})).toBe(true);
    expect(hasBackpressure(10, null, undefined)).toBe(false);
    for (const invalid of [undefined, null, NaN, Infinity, '', -5]) {
      expect(sinkFill(invalid, null)).toBe(0.42);
      expect(sourceFill(invalid, false, false, 0)).toBe(0.42);
    }
    const {container} = render(
      wrap(
        <JobTopology
          {...topologyProps}
          running
          flow={{...flow, status: 'running'}}
        />,
      ),
    );
    expect(screen.getByText('写入积压')).toHaveClass('text-(--warning)');
    expect(container.querySelector('header')).not.toHaveTextContent(/%|NaN/);
  });

  function parallel(n: number) {
    return {
      vertexInfoMap: Array.from({length: n}, (_, i) => [
        {
          vertexId: i * 2 + 1,
          type: 'source',
          connectorType: `Source[${i}]-Postgres`,
          tablePaths: [`db.src${i}`],
        },
        {
          vertexId: i * 2 + 2,
          type: 'sink',
          connectorType: `Sink[${i}]-Jdbc`,
          tablePaths: [`db.out${i}`],
        },
      ]).flat(),
      pipelineEdges: {
        1: Array.from({length: n}, (_, i) => ({
          inputVertexId: i * 2 + 1,
          targetVertexId: i * 2 + 2,
        })),
      },
    };
  }
  it('转换事件只关联可到达的来源和目标，失败沿实际连线传播', () => {
    const graph = normalizeJobDag({
      ...jobDag,
      pipelineEdges: {
        1: [
          {inputVertexId: 1, targetVertexId: 2},
          {inputVertexId: 2, targetVertexId: 3},
        ],
      },
    });
    const [source, transform, sink] = graph.vertices;
    expect(highlightedVertices([2], [transform], graph.edges)).toEqual(
      new Set([1, 2, 3]),
    );
    expect(
      flowBranches([[source]], [[sink]], graph.edges, new Set([2])),
    ).toEqual([{from: 0, to: 0, failed: true}]);
  });

  it.each([2, 3])(
    '分开绘制 %s 对来源和目标，单条链路失败不影响其他分支',
    (n) => {
      const dag = parallel(n);
      const graph = normalizeJobDag(dag);
      const sides = ['source', 'sink'].map((type) =>
        graph.vertices.filter((v) => v.type === type).map((v) => [v]),
      );
      const branches = flowBranches(
        sides[0],
        sides[1],
        graph.edges,
        new Set([4]),
      );
      expect(branches).toHaveLength(n);
      expect(branches.filter((b) => b.failed)).toEqual([
        {from: 1, to: 1, failed: true},
      ]);
      const {container} = render(
        wrap(
          <JobTopology
            {...topologyProps}
            running
            flow={{...flow, status: 'running'}}
            jobDag={{
              ...dag,
              vertexInfoMap: dag.vertexInfoMap.map((v) => ({
                ...v,
                status: v.vertexId === 4 ? 'FAILED' : 'RUNNING',
              })),
            }}
          />,
        ),
      );
      expect(container.querySelectorAll('[data-vertices]')).toHaveLength(n * 2);
      expect(container.querySelectorAll('[data-failed=true]')).toHaveLength(1);
      expect(container.querySelector('[data-vertices="4"]')).toHaveAttribute(
        'data-failed',
        'true',
      );
      fireEvent.click(container.querySelector('[data-vertices="4"]')!);
      expect(screen.getByTestId('dag-node-drawer')).toHaveTextContent(
        'Sink[1]-Jdbc',
      );
      const operator = within(
        screen.getByTestId('job-flow').querySelector('ol')!,
      ).getByRole('button', {name: /src1/});
      fireEvent.mouseEnter(operator);
      expect(container.querySelector('[data-vertices="3"]')).toHaveAttribute(
        'data-highlighted',
        'true',
      );
      fireEvent.click(operator);
      expect(screen.getByTestId('dag-node-drawer')).toHaveTextContent(
        'Source[1]-Postgres',
      );
    },
  );
  it('单独显示失败算子及高吞吐算子，折叠其他节点，事件高亮和筛选保留全局状态', () => {
    const dag = parallel(5);
    const graph = normalizeJobDag(dag);
    const rates = {TableSinkWriteQPS: {'Sink[2].db.out2': 900}};
    const index = buildMetricIndex(rates, graph.vertices);
    expect(
      groupEndpoints(
        graph.vertices.filter((v) => v.type === 'sink'),
        index,
        new Set([10]),
      ).map((group) => group.map((v) => v.vertexId)),
    ).toEqual([[10], [6], [2, 4, 8]]);
    const events = [
      event(4, 'FAILED', {payload: {vertexId: 10}}),
      event(3, 'READER_MESSAGE_DELAYED', {payload: {tableName: 'db.out2'}}),
      event(2, 'READER_MESSAGE_DELAYED', {
        payload: {operatorName: 'Sink[0]-Jdbc'},
      }),
      event(1, 'JOB_STATUS', {job_status: 'RUNNING'}),
    ];
    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events,
      total: 4,
      loading: false,
      refreshing: false,
      error: null,
    });
    const {container} = render(
      wrap(
        <JobTopology
          {...topologyProps}
          jobDag={dag}
          metrics={rates}
          running
          flow={{...flow, status: 'running'}}
        />,
      ),
    );
    const stack = container.querySelector('[data-vertices="2,4,8"]')!;
    expect(stack).toHaveTextContent('+3 个目标');
    expect(screen.getByText('+3 个来源')).toBeVisible();
    const row = screen.getByRole('button', {name: /Sink\[0\]-Jdbc/});
    fireEvent.mouseEnter(row);
    expect(stack).toHaveAttribute('data-highlighted', 'true');
    fireEvent.mouseLeave(row);
    expect(stack).toHaveAttribute('data-highlighted', 'false');
    fireEvent.click(row);
    expect(stack).toHaveAttribute('data-highlighted', 'true');
    fireEvent.click(stack);
    expect(screen.getByTestId('dag-node-drawer')).toHaveTextContent(
      'Sink[0]-Jdbc',
    );
    const track = screen.getByTestId('job-flow').querySelector('ol')!;
    expect(track.children).toHaveLength(2);
    expect(track).toHaveTextContent('Sink[0]-Jdbc');
    fireEvent.click(screen.getByText(/查看全部/));
    expect(track.children).toHaveLength(3);
  });
  it('多转换聚合后仍可打开抽屉', () => {
    render(
      wrap(
        <JobTopology
          {...topologyProps}
          jobDag={{vertexInfoMap: [...vertices, {...vertices[1], vertexId: 4}]}}
        />,
      ),
    );
    fireEvent.click(screen.getByRole('button', {name: '2 个转换'}));
    expect(screen.getByTestId('dag-node-drawer')).toHaveTextContent(
      transformName,
    );
  });

  it.each([true, false])(
    '通道开启为 %s 且无事件时显示指标和配置入口',
    async (enabled) => {
      getEventChannel.mockResolvedValue({supported: true, enabled});
      render(
        wrap(<JobTopology {...topologyProps} flow={{...flow, clusterId: 9}} />),
      );
      if (enabled) {
        expect(screen.queryByRole('link')).toBeNull();
      } else {
        expect(await screen.findByRole('link')).toHaveAttribute(
          'href',
          '/clusters/9?tab=configs',
        );
      }
      await waitFor(() =>
        expect(
          screen.getByText(
            zh.workbenchStudio.jobDetail.flow[enabled ? 'empty' : 'disabled'],
          ),
        ).toBeVisible(),
      );
      expect(mockedUseJobEvents).toHaveBeenLastCalledWith(7, enabled, false);
    },
  );

  it('运行时随页面可见性、减少动效及吞吐变化启动和取消画布帧', () => {
    const media = Object.assign(new EventTarget(), {matches: false});
    vi.stubGlobal('matchMedia', () => media);
    const request = vi.fn().mockReturnValue(42);
    const cancel = vi.fn();
    vi.stubGlobal('requestAnimationFrame', request);
    vi.stubGlobal('cancelAnimationFrame', cancel);
    const visibility = vi
      .spyOn(document, 'visibilityState', 'get')
      .mockReturnValue('visible');
    function Scene({qps, failed = false}: {qps: number; failed?: boolean}) {
      const moving = useFlowMotion(true, qps);
      return (
        <FlowScene
          sources={[stages[0]]}
          sinks={[stages[1]]}
          branches={[{from: 0, to: 0, failed: true}]}
          qps={qps}
          moving={moving}
          failed={failed}
          canceled={false}
        >
          {null}
        </FlowScene>
      );
    }
    const {rerender} = render(<Scene qps={2} />);
    expect(request).toHaveBeenCalledTimes(1);
    visibility.mockReturnValue('hidden');
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(cancel).toHaveBeenCalledWith(42);
    visibility.mockReturnValue('visible');
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(request).toHaveBeenCalledTimes(2);
    media.matches = true;
    act(() => {
      media.dispatchEvent(new Event('change'));
    });
    expect(cancel).toHaveBeenCalledTimes(2);
    media.matches = false;
    act(() => {
      media.dispatchEvent(new Event('change'));
    });
    expect(request).toHaveBeenCalledTimes(3);
    rerender(<Scene qps={2} failed />);
    expect(cancel).toHaveBeenCalledTimes(3);
    rerender(<Scene qps={0} />);
    expect(request).toHaveBeenCalledTimes(3);
  });

  it('有事件时显示事件轨，无事件或读取失败时显示算子指标轨', () => {
    expect(
      resolveFlowTrackMode({
        enabled: true,
        eventCount: 2,
        loading: false,
        error: null,
      }),
    ).toBe('events');
    expect(
      resolveFlowTrackMode({
        enabled: true,
        eventCount: 0,
        loading: false,
        error: null,
      }),
    ).toBe('operators');
    expect(
      resolveFlowTrackMode({
        enabled: false,
        eventCount: 2,
        loading: false,
        error: null,
      }),
    ).toBe('operators');
    expect(
      resolveFlowTrackMode({
        enabled: true,
        eventCount: 2,
        loading: false,
        error: 'network',
      }),
    ).toBe('operators');
  });

  it('已启用且健康的事件通道暂无事件时不显示配置入口', async () => {
    getEventChannel.mockResolvedValue({
      cluster_id: 9,
      enabled: true,
      state: 'healthy',
      supported: true,
    });
    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events: [],
      total: 0,
      loading: false,
      refreshing: false,
      error: null,
    });
    render(
      wrap(
        <FlowTrack
          jobId={7}
          context={{
            active: true,
            eventsSupported: true,
            clusterId: 9,
            status: 'FINISHED',
          }}
          running={false}
          moving={false}
          failed={false}
          canceled={false}
          stages={stages}
        />,
      ),
    );
    await waitFor(() =>
      expect(
        screen.getByText(zh.workbenchStudio.jobDetail.flow.empty),
      ).toBeVisible(),
    );
    expect(screen.queryByRole('link')).toBeNull();
    expect(getEventChannel).toHaveBeenCalledWith(9);
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        channelSupported: true,
        disabled: false,
        error: null,
        clusterId: 9,
      }),
    ).toEqual({reason: 'empty', canConfigure: false});
  });

  it('底栏降级态按模式控制说明和配置入口', () => {
    expect(
      resolveFlowFallback({
        eventsSupported: false,
        disabled: false,
        error: null,
        clusterId: 9,
      }),
    ).toEqual({reason: 'unsupported', canConfigure: false});
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        disabled: true,
        error: null,
        clusterId: 9,
      }),
    ).toEqual({reason: 'disabled', canConfigure: true});
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        disabled: false,
        error: null,
      }),
    ).toEqual({reason: 'empty', canConfigure: false});
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        disabled: false,
        error: 'network',
        clusterId: 9,
      }),
    ).toEqual({reason: 'error', canConfigure: false});

    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events: [],
      total: 0,
      loading: false,
      refreshing: false,
      error: null,
    });
    const context: FlowContext = {
      active: true,
      eventsSupported: false,
      clusterId: 9,
      status: 'RUNNING',
    };
    render(
      wrap(
        <FlowTrack
          jobId={7}
          context={context}
          running={false}
          moving={false}
          failed={false}
          canceled={false}
          stages={stages}
        />,
      ),
    );
    expect(
      screen.getByText(zh.workbenchStudio.jobDetail.flow.unsupported),
    ).toBeTruthy();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('旧集群使用后端提示且不显示配置入口', async () => {
    getEventChannel.mockResolvedValue({
      supported: false,
      enabled: false,
      message: '引擎事件上报需要 SeaTunnel 2.3.12 或更高版本',
    });
    render(
      wrap(
        <JobTopology
          {...topologyProps}
          flow={{...flow, clusterId: 9}}
        />,
      ),
    );
    expect(
      await screen.findByText('引擎事件上报需要 SeaTunnel 2.3.12 或更高版本'),
    ).toBeVisible();
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.getByRole('button', {name: 'Postgres'})).toBeVisible();
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        channelSupported: false,
        unsupportedMessage: ' 后端版本提示 ',
        disabled: false,
        error: null,
        clusterId: 9,
      }),
    ).toEqual({
      reason: 'unsupported',
      canConfigure: false,
      message: '后端版本提示',
    });
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        channelSupported: false,
        unsupportedMessage: '  ',
        disabled: false,
        error: null,
        clusterId: 9,
      }),
    ).toEqual({reason: 'unsupported', canConfigure: false});
  });

  it('无实时指标时保留流转视图并用短横线表示 Transform 缺值', () => {
    const {container} = render(
      wrap(
        <JobTopology
          {...topologyProps}
          metrics={{SourceReceivedCount: 150, SinkWriteCount: 120}}
          realtimeEnabled={false}
        />,
      ),
    );
    expect(screen.getByRole('button', {name: 'Postgres'})).toBeVisible();
    expect(screen.getByRole('button', {name: 'SqlTransform'})).toBeVisible();
    expect(screen.getByRole('button', {name: 'Jdbc-MultiTableSink'})).toBeVisible();
    expect(container).not.toHaveTextContent('NaN');
    expect(
      screen.getByTestId('job-flow').querySelector('ol'),
    ).toHaveTextContent('–');
  });

  it('事件轨支持生命周期折叠、DDL 展开和失败详情展开', () => {
    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events: [
        event(1, 'JOB_STATUS', {job_status: 'RUNNING'}),
        event(2, 'LIFECYCLE_STARTED'),
        event(3, 'LIFECYCLE_RUNNING'),
        event(4, 'SCHEMA_CHANGE_ADD_COLUMN', {
          payload: {
            tableIdentifier: {databaseName: 'shop', tableName: 'orders'},
            statement: 'ALTER TABLE shop.orders ADD remark VARCHAR(64)',
          },
        }),
        event(5, 'FAILED', {payload: {message: 'source connection lost'}}),
      ],
      total: 5,
      loading: false,
      refreshing: false,
      error: null,
    });
    render(
      wrap(
        <FlowTrack
          jobId={7}
          context={{
            active: true,
            eventsSupported: true,
            status: 'RUNNING',
          }}
          running={false}
          moving={false}
          failed={false}
          canceled={false}
          stages={stages}
        />,
      ),
    );

    const lifecycle = screen.getByRole('button', {
      name: /2 条生命周期 ·/,
    });
    fireEvent.click(lifecycle);
    expect(screen.getAllByText(/生命周期变化 · 已开始/).length).toBeGreaterThan(0);
    const lifecycleDetail = screen
      .getAllByRole('button', {name: /生命周期变化 · 已开始/})
      .at(-1);
    expect(lifecycleDetail).toBeTruthy();
    fireEvent.click(lifecycleDetail as HTMLElement);
    expect(screen.getByText('引擎未附带详情')).toBeVisible();

    const schema = screen.getByText(/shop\.orders/).closest('button');
    expect(schema).toBeTruthy();
    fireEvent.click(schema as HTMLElement);
    expect(screen.getAllByText(/ALTER/).length).toBeGreaterThanOrEqual(2);

    fireEvent.click(
      screen.getByRole('button', {name: /算子失败 · 分支异常/}),
    );
    expect(screen.getByText('source connection lost')).toBeTruthy();
    const raw = screen.getByText(/"event_type": "FAILED"/);
    const toolbar = raw.parentElement?.previousElementSibling;
    expect(toolbar).toHaveClass('shrink-0');
    expect(toolbar).toHaveTextContent(zh.common.expandView);
    expect(toolbar).toHaveTextContent(zh.common.copyFullText);
    expect(toolbar).not.toContainElement(raw);
    expect(raw.textContent?.trimStart().startsWith('{')).toBe(true);
    fireEvent.click(
      screen.getByRole('button', {name: /算子失败 · 分支异常/}),
    );
    expect(raw).not.toBeInTheDocument();
  });

  it('按节点汇总多来源、多目标与 Transform 的运行指标', () => {
    const vertices: DagVertex[] = [
      {
        vertexId: 1,
        type: 'source',
        displayName: 'Source[0]-A',
        connector: 'A',
        rawName: 'Source[0]-A',
        metricPrefix: 'Source[0]',
        tablePaths: ['db.a'],
      },
      {
        vertexId: 2,
        type: 'source',
        displayName: 'Source[1]-B',
        connector: 'B',
        rawName: 'Source[1]-B',
        metricPrefix: 'Source[1]',
        tablePaths: ['db.b'],
      },
      {
        vertexId: 3,
        type: 'transform',
        displayName: 'Transform[0]-SQL',
        connector: 'SQL',
        rawName: 'Transform[0]-SQL',
        metricPrefix: 'Transform[0]',
        tablePaths: [],
      },
      {
        vertexId: 4,
        type: 'sink',
        displayName: 'Sink[0]-A',
        connector: 'A',
        rawName: 'Sink[0]-A',
        metricPrefix: 'Sink[0]',
        tablePaths: ['db.a'],
      },
      {
        vertexId: 5,
        type: 'sink',
        displayName: 'Sink[1]-B',
        connector: 'B',
        rawName: 'Sink[1]-B',
        metricPrefix: 'Sink[1]',
        tablePaths: ['db.b'],
      },
    ];
    const metrics = {
      TableSourceReceivedCount: {'Source[0].db.a': 10, 'Source[1].db.b': 12},
      TableSinkWriteCount: {'Sink[0].db.a': 8, 'Sink[1].db.b': 9},
      TableSinkWriteQPS: {'Sink[0].db.a': 2, 'Sink[1].db.b': 3},
    };
    const realtime = {
      available: true,
      vertices: [{vertex_id: 3, points: [{transformRecordsIn: 17}]}],
    } as never;
    const summary = summarizeFlowMetrics(
      metrics,
      buildMetricIndex(metrics, vertices),
      vertices,
      realtime,
    );
    expect(summary).toEqual({read: 22, written: 17, qps: 5, transform: 17});
  });

  it('按状态选择失败、完成和取消的颜色', () => {
    expect(flowStatusTone('FAILED')).toBe('#ef4444');
    expect(flowStatusTone('FINISHED')).toBe('#10b981');
    expect(flowStatusTone('CANCELED')).toBe('var(--muted-foreground)');
    expect(flowStatusTone('RUNNING')).toBeUndefined();
  });

  it('多管道整体失败且没有故障定位时使用中性静止态，单管道仍可标红', () => {
    expect(
      isUnlocatedFlowFailure({
        failed: true,
        sourceCount: 3,
        sinkCount: 3,
        failureCount: 0,
      }),
    ).toBe(true);
    expect(
      isUnlocatedFlowFailure({
        failed: true,
        sourceCount: 1,
        sinkCount: 1,
        failureCount: 0,
      }),
    ).toBe(false);
    expect(
      isUnlocatedFlowFailure({
        failed: true,
        sourceCount: 3,
        sinkCount: 3,
        failureCount: 1,
      }),
    ).toBe(false);
  });

  it('识别失败事件并提取 schema DDL', () => {
    expect(
      isFailedFlowEvent(event(1, 'JOB_STATUS', {job_status: 'FAILED'})),
    ).toBe(true);
    expect(isFailedFlowEvent(event(2, 'FAILED'))).toBe(true);
    expect(isFailedFlowEvent(event(3, 'JOB_FAILED'))).toBe(true);
    expect(
      isFailedFlowEvent(event(4, 'JOB_STATUS', {job_status: 'RUNNING'})),
    ).toBe(false);
    expect(isJobFailedFlowEvent(event(5, 'FAILED'))).toBe(false);
    expect(
      isJobFailedFlowEvent(event(6, 'JOB_STATUS', {job_status: 'FAILED'})),
    ).toBe(true);
    expect(isOperatorFailedFlowEvent(event(7, 'OPERATOR_FAILED'))).toBe(true);
    expect(isOperatorFailedFlowEvent(event(8, 'LIFECYCLE_FAILED'))).toBe(true);
    expect(
      extractSchemaDdl({
        statement: 'ALTER TABLE a ADD c INT',
        ddl: 'ALTER TABLE a DROP c',
      }),
    ).toBe('ALTER TABLE a ADD c INT');
    expect(extractSchemaDdl({ddl: '', sql: 'ALTER TABLE a DROP c'})).toBe(
      'ALTER TABLE a DROP c',
    );
    expect(extractSchemaDdl({ddlSql: 'ALTER TABLE a UPDATE c'})).toBe(
      'ALTER TABLE a UPDATE c',
    );
    expect(
      extractSchemaDdl({
        statement: '',
        events: [
          {statement: 'ALTER TABLE a ADD c INT'},
          {statement: 'ALTER TABLE a ADD c INT'},
          {ddl: 'ALTER TABLE a DROP c'},
        ],
      }),
    ).toBe('ALTER TABLE a ADD c INT\nALTER TABLE a DROP c');
  });

  it('按 UPDATE_COLUMNS 子事件解析统一动作标题', () => {
    expect(
      schemaEventLabelKey('SCHEMA_CHANGE_UPDATE_COLUMNS', {
        events: [{eventType: 'SCHEMA_CHANGE_ADD_COLUMN'}],
      }),
    ).toBe('schemaAdd');
    expect(
      schemaEventLabelKey('SCHEMA_CHANGE_UPDATE_COLUMNS', {
        events: [{eventType: 'schema_change_drop_column'}],
      }),
    ).toBe('schemaDrop');
    expect(
      schemaEventLabelKey('SCHEMA_CHANGE_UPDATE_COLUMNS', {
        events: [
          {eventType: 'SCHEMA_CHANGE_MODIFY_COLUMN'},
          {eventType: 'SCHEMA_CHANGE_MODIFY_COLUMN'},
        ],
      }),
    ).toBe('schemaUpdate');
    expect(
      schemaEventLabelKey('SCHEMA_CHANGE_UPDATE_COLUMNS', {
        events: [
          {eventType: 'SCHEMA_CHANGE_ADD_COLUMN'},
          {eventType: 'SCHEMA_CHANGE_DROP_COLUMN'},
        ],
      }),
    ).toBe('schemaUpdate');
    expect(
      schemaEventLabelKey('SCHEMA_CHANGE_UPDATE_COLUMNS', {
        events: [{columnName: 'remark'}],
      }),
    ).toBe('schemaUpdate');
  });

  it('识别 SeaTunnel 状态、算子生命周期和延迟数据', () => {
    expect(jobStatusLabelKey('SCHEDULED')).toBe('scheduled');
    expect(jobStatusLabelKey('FAILING')).toBe('failing');
    expect(jobStatusLabelKey('CANCEL_REQUESTED')).toBe('cancelRequested');
    expect(jobStatusLabelKey('CANCELLING')).toBe('cancelling');
    expect(jobStatusLabelKey('DOING_SAVEPOINT')).toBe('doingSavepoint');
    expect(jobStatusLabelKey('SAVEPOINT_DONE')).toBe('savepointDone');
    expect(jobStatusLabelKey('SAVEPOINT_FAILED')).toBe('savepointFailed');
    expect(engineEventLabelKey('LIFECYCLE_ENUMERATOR_OPEN')).toBe(
      'lifecycleEnumeratorOpen',
    );
    expect(engineEventLabelKey('LIFECYCLE_ENUMERATOR_CLOSE')).toBe(
      'lifecycleEnumeratorClose',
    );
    expect(engineEventLabelKey('LIFECYCLE_READER_OPEN')).toBe(
      'lifecycleReaderOpen',
    );
    expect(engineEventLabelKey('LIFECYCLE_READER_CLOSE')).toBe(
      'lifecycleReaderClose',
    );
    expect(engineEventLabelKey('LIFECYCLE_WRITER_CLOSE')).toBe(
      'lifecycleWriterClose',
    );
    expect(delayMilliseconds({delay_ms: '1400'})).toBe(1400);
  });

  it('修正整分钟延迟倒挂并折叠连续延迟采样', () => {
    const events = [
      event(1, 'JOB_STATUS', {
        job_status: 'PENDING',
        event_time_ms: 1798113874994,
      }),
      event(2, 'READER_MESSAGE_DELAYED', {
        event_time_ms: 1798113840000,
        payload: {delay_ms: 1300},
      }),
      event(3, 'READER_MESSAGE_DELAYED', {
        event_time_ms: 1798113900000,
        payload: {delay_ms: 1400},
      }),
      event(4, 'READER_MESSAGE_DELAYED', {
        event_time_ms: 1798113960000,
        payload: {delay_ms: 5000},
      }),
    ];
    const ordered = orderTimelineEvents(events);
    expect(ordered[0].event_type).toBe('JOB_STATUS');
    const rows = buildTimelineRows(ordered);
    expect(rows[0].kind).toBe('event');
    expect(rows[1].kind).toBe('delay');
    expect(rows).toHaveLength(2);
    expect(rows[1].kind === 'delay' ? rows[1].events : []).toHaveLength(3);
    expect(
      delaySampleRange(rows[1].kind === 'delay' ? rows[1].events : []),
    ).toEqual({min: 1300, max: 5000, count: 3});
  });

  it('不同量级的连续 CDC 延迟采样统一折叠并使用克制 warning 点', () => {
    const samples = [
      event(1, 'READER_MESSAGE_DELAYED', {payload: {delay_ms: 1400}}),
      event(2, 'READER_MESSAGE_DELAYED', {payload: {delay_ms: 8000}}),
      event(3, 'READER_MESSAGE_DELAYED', {payload: {delay_ms: 45000}}),
    ];
    const rows = buildTimelineRows(samples);
    expect(rows).toHaveLength(1);
    expect(rows[0].kind === 'delay' ? rows[0].events : []).toHaveLength(3);
    expect(delaySampleRange(samples)).toEqual({min: 1400, max: 45000, count: 3});
    expect(zh.workbenchStudio.jobEvents.delaySingle).toBe('CDC 延迟 {value}');
    expect(zh.workbenchStudio.jobEvents.delaySamplesSingle).toBe('CDC 延迟 {value} · {count} 次采样');
    expect(zh.workbenchStudio.jobEvents.delaySamplesRange).toBe('CDC 延迟 {min}–{max} · {count} 次采样');
    expect(en.workbenchStudio.jobEvents.delaySingle).toBe('CDC delay {value}');
    expect(en.workbenchStudio.jobEvents.delaySamplesSingle).toBe('CDC delay {value} · {count} samples');
    expect(en.workbenchStudio.jobEvents.delaySamplesRange).toBe('CDC delay {min}–{max} · {count} samples');
    expect(JSON.stringify(zh.workbenchStudio.jobEvents)).not.toContain('稳定');
    expect(JSON.stringify(en.workbenchStudio.jobEvents)).not.toContain('Stable');
    expect(WARN).toBe('#f59e0b');
    expect(NEUTRAL).toBe('var(--muted-foreground)');
    expect(resolveEventTrackTones(samples[0])).toEqual({
      tone: WARN,
      headTone: NEUTRAL,
    });
  });

  it('运行中的算子失败事件使用算子异常文案，整任务失败仍使用作业失败文案', () => {
    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events: [event(1, 'OPERATOR_FAILED', {payload: {message: 'branch stopped'}})],
      total: 1,
      loading: false,
      refreshing: false,
      error: null,
    });
    const view = (failed: boolean) => (
      <FlowTrack
        jobId={7}
        context={{active: true, eventsSupported: true, status: failed ? 'FAILED' : 'RUNNING'}}
        running={false}
        moving={false}
        failed={failed}
        canceled={false}
        stages={stages}
      />
    );
    const {rerender} = render(wrap(view(false)));
    expect(screen.getByRole('button', {name: /算子失败 · 分支异常/})).toBeVisible();
    rerender(wrap(view(true)));
    expect(screen.getByRole('button', {name: /作业失败/})).toBeVisible();
  });

  it('运行中的通用失败事件不误写作业失败', () => {
    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events: [event(1, 'FAILED', {payload: {message: 'checkpoint timeout'}})],
      total: 1,
      loading: false,
      refreshing: false,
      error: null,
    });
    render(
      wrap(
        <FlowTrack
          jobId={7}
          context={{active: true, eventsSupported: true, status: 'RUNNING'}}
          running={false}
          moving={false}
          failed={false}
          canceled={false}
          stages={stages}
        />,
      ),
    );
    expect(screen.getByRole('button', {name: /算子失败 · 分支异常/})).toBeVisible();
  });

  it('折叠连续生命周期事件并保留 schema 变更摘要', () => {
    const rows = buildTimelineRows([
      event(1, 'JOB_STATUS'),
      event(2, 'LIFECYCLE_STARTED'),
      event(3, 'LIFECYCLE_RUNNING'),
      event(4, 'SCHEMA_CHANGE_ADD_COLUMN'),
    ]);
    expect(rows).toHaveLength(3);
    expect(rows[1]).toMatchObject({kind: 'lifecycle'});
    expect(rows[1].kind === 'lifecycle' ? rows[1].events : []).toHaveLength(2);
    expect(
      schemaChangeSummary({
        tableIdentifier: {databaseName: 'shop', tableName: 'orders'},
        events: [
          {eventType: 'SCHEMA_CHANGE_ADD_COLUMN', column: 'remark'},
          {eventType: 'SCHEMA_CHANGE_DROP_COLUMN', columnName: 'old'},
        ],
      }),
    ).toBe('shop.orders · +remark, -old');
  });

  it('只在运行中、有吞吐、页面可见且用户未减少动效时运行动画', () => {
    expect(
      shouldAnimateFlow({enabled: true, visible: true, reduced: false, qps: 1}),
    ).toBe(true);
    expect(
      shouldAnimateFlow({
        enabled: false,
        visible: true,
        reduced: false,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldAnimateFlow({
        enabled: true,
        visible: false,
        reduced: false,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldAnimateFlow({enabled: true, visible: true, reduced: true, qps: 1}),
    ).toBe(false);
    expect(
      shouldAnimateFlow({enabled: true, visible: true, reduced: false, qps: 0}),
    ).toBe(false);
    expect(
      shouldRequestFlowFrame({
        moving: true,
        failed: false,
        canceled: false,
        qps: 1,
      }),
    ).toBe(true);
    expect(
      shouldRequestFlowFrame({
        moving: true,
        failed: true,
        canceled: false,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldRequestFlowFrame({
        moving: true,
        failed: false,
        canceled: true,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldRequestFlowFrame({
        moving: false,
        failed: false,
        canceled: false,
        qps: 1,
      }),
    ).toBe(false);
  });
});
