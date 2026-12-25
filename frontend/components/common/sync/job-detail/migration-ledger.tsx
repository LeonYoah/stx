/*
 * Adapted for STX from migration-ledger by CoDesign-Spa27 (skecher-ui).
 * https://skecher-ui.com/r/migration-ledger.json
 * SPDX-License-Identifier: Apache-2.0
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *    https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

'use client';

import type {Stage} from './JobFlowView';
import {motion} from 'motion/react';
import {TruncatedText} from '@/components/common/layout';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {useEffect, useRef, useState, type ReactNode} from 'react';

export const UP = '#10b981';
export const WARN = '#f59e0b';
export const FAIL = '#ef4444';
export const NEUTRAL = 'var(--muted-foreground)';
const DIGITS = ['0', '1', '2', '3', '4', '5', '6', '7', '8', '9'];
const KEYWORDS =
  /\b(CREATE|TABLE|ALTER|ADD|COLUMN|DROP|INDEX|CONCURRENTLY|ON|UPDATE|SET|WHERE|INSERT|INTO|VALUES|NOT|NULL|IS|DEFAULT|PRIMARY|KEY|REFERENCES|UNIQUE|IF|EXISTS|RENAME|TO|DELETE|FROM)\b/gi;
const glide = {type: 'spring', stiffness: 420, damping: 36} as const;
const roll = {type: 'spring', stiffness: 260, damping: 26} as const;
const instant = {duration: 0} as const;

function RollingDigit({
  value,
  reduceMotion,
}: {
  value: number;
  reduceMotion: boolean;
}) {
  return (
    <span className='relative inline-block h-[1.2em] w-[0.62em] overflow-hidden'>
      <motion.span
        animate={{y: `${-value * 1.2}em`}}
        className='absolute inset-x-0 top-0 flex flex-col'
        initial={false}
        transition={reduceMotion ? {duration: 0} : roll}
      >
        {DIGITS.map((digit) => (
          <span
            className='flex h-[1.2em] items-center justify-center'
            key={digit}
          >
            {digit}
          </span>
        ))}
      </motion.span>
    </span>
  );
}

export function RollingCount({text, moving}: {text: string; moving: boolean}) {
  return (
    <span
      className='inline-flex text-foreground font-mono leading-none font-normal tracking-tight tabular-nums'
      style={{
        fontSize: `min(32px, calc((100cqw - 96px) / ${Math.max(1, text.length * 0.62)}))`,
      }}
    >
      <span className='sr-only'>{text}</span>
      <span className='inline-flex items-center' aria-hidden>
        {text
          .split('')
          .map((digit, i) =>
            /[0-9]/.test(digit) ? (
              <RollingDigit
                key={text.length - i}
                value={Number(digit)}
                reduceMotion={!moving}
              />
            ) : (
              <span key={text.length - i}>{digit}</span>
            ),
          )}
      </span>
    </span>
  );
}
const CORNERS = [
  {x: 0, y: 0},
  {x: 3.5, y: 0},
  {x: 0, y: 3.5},
] as const;

export function HeadRing({
  tone,
  reduceMotion,
}: {
  tone: string;
  reduceMotion: boolean;
}) {
  return (
    <motion.span
      aria-hidden='true'
      className='absolute top-1/2 left-1/2 size-[21px] -translate-x-1/2 -translate-y-1/2'
      layoutId='migration-head'
      style={{filter: `drop-shadow(0 0 3px ${tone})`}}
      transition={reduceMotion ? instant : glide}
    >
      {[0, 90, 180, 270].map((turn) => (
        <span
          className='absolute inset-0'
          key={turn}
          style={{transform: `rotate(${turn}deg)`}}
        >
          {CORNERS.map((corner) => (
            <span
              className='absolute size-[2px] rounded-[0.5px]'
              key={`${corner.x}-${corner.y}`}
              style={{background: tone, left: corner.x, top: corner.y}}
            />
          ))}
        </span>
      ))}
    </motion.span>
  );
}

export const PLUS = [1, 3, 4, 5, 7];
export const CROSS = [0, 2, 4, 6, 8];
export const RING = [0, 1, 2, 5, 8, 7, 6, 3];

export function DotNode({
  lit,
  tone,
  chase,
  reduceMotion,
}: {
  lit: number[];
  tone: string;
  chase?: boolean;
  reduceMotion?: boolean;
}) {
  return (
    <span
      aria-hidden='true'
      className='grid grid-cols-3 gap-[1.5px] text-muted-foreground'
    >
      {Array.from({length: 9}, (_, index) => index).map((index) => {
        const on = lit.includes(index);
        const order = RING.indexOf(index);
        if (chase && order >= 0 && !reduceMotion) {
          return (
            <motion.span
              animate={{opacity: [0.2, 1, 0.2]}}
              className='size-[2.5px] rounded-[0.5px]'
              key={index}
              style={{background: tone}}
              transition={{
                delay: order * 0.09,
                duration: 0.72,
                ease: 'easeInOut',
                repeat: Number.POSITIVE_INFINITY,
              }}
            />
          );
        }
        return (
          <span
            className='size-[2.5px] rounded-[0.5px] transition-[background-color,opacity] duration-300'
            key={index}
            style={{
              background: on ? tone : 'currentColor',
              opacity: on ? 1 : 0.14,
            }}
          />
        );
      })}
    </span>
  );
}

export function Sql({text, dim}: {text: string; dim?: boolean}) {
  const parts = text.split(KEYWORDS);
  return (
    <>
      {parts.map((part, index) => (
        <span
          className={
            index % 2 === 1 && !dim
              ? 'text-foreground'
              : 'text-muted-foreground'
          }
          key={index}
        >
          {part}
        </span>
      ))}
    </>
  );
}
const PITCH = 3;
const CELL = 2;
const LEVELS = 12;
const SCENE_H = 248;
const HEADER_H = 76;
const BAR_CELLS = Array.from({length: 34}, (_, index) => index);
const BAYER = [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5].map(
  (v) => (v + 0.5) / 16,
);

type Geometry = ReturnType<typeof sceneGeometry>['nodes'][number];

type Body = {
  fill: number;
  slosh: number;
  sloshV: number;
  ripples: {x: number; age: number}[];
  bubbles: {u: number; y: number; speed: number; seed: number}[];
};
type Grid = {
  ink?: number;
  strength?: number;
  cols: number;
  rows: number;
  alpha: Float32Array;
  lit: Uint8Array;
  texture: number[];
};

function hash(a: number, b: number, c: number) {
  const v = Math.sin(a * 127.1 + b * 311.7 + c * 74.7) * 43758.5453;
  return v - Math.floor(v);
}

const rand = (min: number, max: number) => min + Math.random() * (max - min);

const smooth = (edge0: number, edge1: number, x: number) => {
  const t = Math.min(1, Math.max(0, (x - edge0) / (edge1 - edge0)));
  return t * t * (3 - 2 * t);
};

function sceneGeometry(width: number, sources: Stage[], sinks: Stage[]) {
  const compact = width < 850;
  const count = Math.max(sources.length, sinks.length);
  const vertical = width < 740 && count > 1;
  const span = vertical ? width * 0.58 : Math.min(480, width * 0.46);
  const step = Math.min(140, width * 0.146);
  const side = (items: Stage[], right: boolean) =>
    items.map((item, i) => {
      const multi = items.length > 1;
      const cw = multi
        ? Math.min(vertical ? 50 : 64, width * 0.16)
        : Math.min(104, width * 0.2);
      const ry = Math.min(11, cw * 0.12);
      const body = multi
        ? vertical
          ? 34
          : 46
        : Math.min(compact ? 62 : 74, cw * 0.8);
      const offset = i - (items.length - 1) / 2;
      const top = vertical
        ? 128 + ((count - 1) / 2 + offset) * 102
        : (compact ? 136 : 118) + (items.length - 1 - i) * 22;
      const x =
        width / 2 +
        (right ? 1 : -1) *
          (span / 2 + (vertical ? (i % 2) * 4 : offset * step));
      const labelWidth =
        multi && !vertical
          ? step
          : Math.min(
              vertical ? width * 0.37 : 272,
              2 * Math.min(x, width - x) - 12,
            );
      return {
        item,
        x,
        top,
        body,
        ry,
        cw,
        right,
        labelWidth,
        key: item.ids?.join(',') ?? item.type,
      };
    });
  const left = side(sources, false);
  const right = side(sinks, true);
  const nodes = [...left, ...right];
  const height = Math.max(
    SCENE_H,
    ...nodes.map(
      (g) =>
        g.top +
        g.body +
        g.ry +
        16 +
        (g.item.tableLabel
          ? 48
          : g.item.ids && (g.right ? sinks : sources).length > 1
            ? 16
            : 32) +
        12,
    ),
  );
  return {nodes, left, right, height};
}

function branchArch(
  left: Geometry,
  right: Geometry,
  width: number,
  index: number,
  multi: boolean,
) {
  const inset = (node: Geometry) => Math.min(12, node.cw * 0.22);
  const p0 = {x: left.x + left.cw / 2 - inset(left), y: left.top - 5};
  const p1 = {x: right.x - right.cw / 2 + inset(right), y: right.top - 5};
  const vertical = width < 740 && multi;
  const rise = vertical
    ? 34
    : (width < 850 ? 42 : 78) + (multi ? (index % 3) * 8 : 0);
  return {p0, p1, rise, vertical};
}
function archPoint(arch: ReturnType<typeof branchArch>, u: number) {
  const {p0, p1, rise, vertical} = arch;
  const k = 1 - u;
  const across = vertical ? (1 - k ** 5 + u ** 5) / 2 : u;
  const down = vertical ? smooth(0.23, 0.77, u) : u;
  return {
    x: p0.x + (p1.x - p0.x) * across,
    y: p0.y + (p1.y - p0.y) * down - 2 * k * u * rise,
  };
}

function put(grid: Grid, c: number, r: number, a: number, lit: boolean) {
  if (c < 0 || r < 0 || c >= grid.cols || r >= grid.rows || a <= 0) {
    return;
  }
  a *= grid.strength ?? 1;
  const i = r * grid.cols + c;
  if (a > grid.alpha[i] || (lit && !grid.lit[i] && a > grid.alpha[i] * 0.6)) {
    grid.alpha[i] = Math.min(1, Math.max(a, grid.alpha[i]));
    grid.lit[i] = lit ? (grid.ink ?? 1) : grid.lit[i];
  }
}

function splat(grid: Grid, x: number, y: number, a: number, lit: boolean) {
  const fx = x / PITCH;
  const fy = y / PITCH;
  const c = Math.floor(fx);
  const r = Math.floor(fy);
  const wx = fx - c;
  const wy = fy - r;
  put(grid, c, r, a * (1 - wx) * (1 - wy) * 1.6, lit);
  put(grid, c + 1, r, a * wx * (1 - wy) * 1.6, lit);
  put(grid, c, r + 1, a * (1 - wx) * wy * 1.6, lit);
  put(grid, c + 1, r + 1, a * wx * wy * 1.6, lit);
}

function drawGrid(
  ctx: CanvasRenderingContext2D,
  grid: Grid,
  lit: string,
  dim: string,
) {
  const buckets: number[][] = Array.from({length: LEVELS * 3}, () => []);
  for (let i = 0; i < grid.alpha.length; i++) {
    const level = Math.min(
      LEVELS - 1,
      Math.round(grid.alpha[i] * (LEVELS - 1)),
    );
    if (level > 0) {
      buckets[level + grid.lit[i] * LEVELS].push(i);
    }
  }
  buckets.forEach((cells, key) => {
    if (cells.length === 0) {
      return;
    }
    const level = key % LEVELS;
    ctx.fillStyle = key >= LEVELS * 2 ? FAIL : key >= LEVELS ? lit : dim;
    ctx.globalAlpha = level / (LEVELS - 1);
    ctx.beginPath();
    for (const i of cells) {
      ctx.rect(
        (i % grid.cols) * PITCH,
        Math.floor(i / grid.cols) * PITCH,
        CELL,
        CELL,
      );
    }
    ctx.fill();
  });
  ctx.globalAlpha = 1;
}

export function shouldAnimateFlow(input: {
  enabled: boolean;
  visible: boolean;
  reduced: boolean;
  qps: number;
}) {
  return input.enabled && input.visible && !input.reduced && input.qps > 0;
}

export function shouldRequestFlowFrame(input: {
  moving: boolean;
  failed: boolean;
  canceled: boolean;
  qps: number;
}) {
  return input.moving && !input.failed && !input.canceled && input.qps > 0;
}

export function useFlowMotion(enabled: boolean, qps: number) {
  const [allowed, setAllowed] = useState(false);
  useEffect(() => {
    if (!enabled || qps <= 0 || !window.matchMedia) {
      return;
    }
    const media = window.matchMedia('(prefers-reduced-motion: reduce)');
    const update = () =>
      setAllowed(
        shouldAnimateFlow({
          enabled,
          visible: document.visibilityState === 'visible',
          reduced: media.matches,
          qps,
        }),
      );
    update();
    media.addEventListener('change', update);
    document.addEventListener('visibilitychange', update);
    return () => {
      media.removeEventListener('change', update);
      document.removeEventListener('visibilitychange', update);
      setAllowed(false);
    };
  }, [enabled, qps]);
  return enabled && qps > 0 && allowed;
}

function makeBody(fill: number): Body {
  return {bubbles: [], fill, ripples: [], slosh: 0, sloshV: 0};
}

function settleSources(
  canvas: HTMLCanvasElement,
  wrapper: HTMLDivElement,
  sources: Stage[],
  sinks: Stage[],
  bodies: Map<string, Body>,
) {
  const dpr = canvas.width / wrapper.clientWidth;
  for (const source of sceneGeometry(wrapper.clientWidth, sources, sinks)
    .left) {
    const previous = bodies.get(source.key);
    if (!previous || previous.fill <= (source.item.fill ?? 0)) {
      continue;
    }
    const layer = document.createElement('canvas');
    const x = source.x - source.cw / 2;
    const top = source.top - source.ry;
    const height = source.body + source.ry * 2;
    const drop = source.body * (previous.fill - (source.item.fill ?? 0));
    layer.width = Math.round(source.cw * dpr);
    layer.height = Math.round(height * dpr);
    layer
      .getContext('2d')
      ?.drawImage(
        canvas,
        x * dpr,
        top * dpr,
        layer.width,
        layer.height,
        0,
        0,
        layer.width,
        layer.height,
      );
    layer.className = 'absolute pointer-events-none';
    Object.assign(layer.style, {
      top: `${top - HEADER_H}px`,
      left: `${x}px`,
      width: `${source.cw}px`,
      height: `${height}px`,
    });
    canvas.after(layer);
    const animation = layer.animate(
      [
        {transform: 'translateY(0)', opacity: 1, clipPath: 'inset(0)'},
        {
          transform: `translateY(${drop}px)`,
          opacity: 0,
          clipPath: `inset(0 0 ${drop}px)`,
        },
      ],
      {duration: 420, easing: 'ease-out'},
    );
    animation.onfinish = () => layer.remove();
    animation.oncancel = () => layer.remove();
  }
}

export function FlowScene({
  children,
  sources,
  sinks,
  branches,
  finished,
  transform,
  moving,
  failed,
  canceled,
  unlocatedFailure = false,
  qps,
}: {
  children: ReactNode;
  finished?: boolean;
  sources: Stage[];
  sinks: Stage[];
  branches: {from: number; to: number; failed: boolean}[];
  transform?: Stage;
  moving: boolean;
  failed: boolean;
  canceled: boolean;
  unlocatedFailure?: boolean;
  qps: number;
}) {
  const wrapperRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const [width, setWidth] = useState(0);
  const state = useRef({
    clock: 0,
    moving: false,
    bodies: new Map<string, Body>(),
  });
  const stopped = canceled || Boolean(unlocatedFailure);
  const tone = stopped ? NEUTRAL : UP;
  const layout = sceneGeometry(width, sources, sinks);
  useEffect(() => {
    const canvas = canvasRef.current;
    const wrapper = wrapperRef.current;
    const ctx = canvas?.getContext('2d');
    if (!canvas || !wrapper || !ctx) {
      return;
    }
    const scene = state.current;
    if (
      finished &&
      scene.moving &&
      wrapper.clientWidth > 0 &&
      typeof canvas.animate === 'function' &&
      document.visibilityState === 'visible' &&
      !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      settleSources(canvas, wrapper, sources, sinks, scene.bodies);
    }
    scene.moving = moving;
    const phases: number[] = [];
    let geometry = sceneGeometry(0, sources, sinks);
    let frame = 0;
    let last = 0;
    const speed = 0.3 + Math.min(2.5, Math.log10(1 + Math.max(qps, 0)) * 0.44);
    const nodes = [...sources, ...sinks];
    const bodies = new Map<string, Body>();
    for (const item of nodes) {
      const key = item.ids?.join(',') ?? item.type;
      const body = scene.bodies.get(key) ?? makeBody(item.fill ?? 0.42);
      if (!failed && !stopped && !item.failed && !moving) {
        body.fill = item.fill ?? 0.42;
      }
      bodies.set(key, body);
    }
    scene.bodies = bodies;
    let w = 0;
    let dim = '';
    let canvasTone = tone;
    let grid: Grid = {
      alpha: new Float32Array(0),
      cols: 0,
      lit: new Uint8Array(0),
      rows: 0,
      texture: [],
    };
    const resize = () => {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      w = wrapper.clientWidth;
      geometry = sceneGeometry(w, sources, sinks);
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(geometry.height * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      const cols = Math.ceil(w / PITCH) + 2;
      const rowCount = Math.ceil(geometry.height / PITCH) + 2;
      const texture: number[] = [];
      for (let r = 0; r < rowCount; r++) {
        for (let c = 0; c < cols; c++) {
          if (BAYER[(r % 4) * 4 + (c % 4)] < 0.25 && hash(c, r, 7) > 0.87) {
            texture.push(r * cols + c);
          }
        }
      }
      grid = {
        alpha: new Float32Array(cols * rowCount),
        cols,
        lit: new Uint8Array(cols * rowCount),
        rows: rowCount,
        texture,
      };
      const styles = getComputedStyle(wrapper);
      dim = styles.color;
      canvasTone = tone.startsWith('var(')
        ? styles.getPropertyValue('--muted-foreground').trim() || dim
        : tone;
      setWidth(w);
      draw(0);
    };
    const surfaceAt = (g: Geometry, body: Body) => {
      const floor = g.top + g.body;
      return floor + (g.top - floor) * Math.min(1, Math.max(0, body.fill));
    };

    const cylinder = (
      g: Geometry,
      cx: number,
      body: Body,
      lit: boolean,
      strength: number,
    ) => {
      const level = Math.min(1, Math.max(0, body.fill));
      if (level < 0.004) {
        return;
      }
      const radius = g.cw / 2;
      const half = radius - 1.5;
      const floor = g.top + g.body;
      const center = surfaceAt(g, body);
      const discRy = g.ry * 0.96;
      const c0 = Math.ceil((cx - half) / PITCH);
      const c1 = Math.floor((cx + half) / PITCH);

      for (let c = c0; c <= c1; c++) {
        const x = c * PITCH;
        const u = (x - cx) / radius;
        const arc = Math.sqrt(Math.max(0, 1 - u * u));
        const bottom = floor + g.ry * arc - 1.5;
        const wave =
          Math.sin(x * 0.21 + scene.clock * 2.4) * 0.55 +
          Math.sin(x * 0.09 - scene.clock * 1.5) * 0.45;
        const lift =
          center +
          body.slosh * u * 4 +
          wave * Math.min(1, level * 4) -
          (1 - arc) ** 2 * 1.8;
        const lidBack = g.top - g.ry * arc + 0.6;
        const back = Math.max(lidBack, lift - discRy * arc);
        const front = Math.min(bottom, lift + discRy * arc);
        const light = 0.82 - u * 0.2 - Math.max(0, Math.abs(u) - 0.7) * 0.5;
        const wall = Math.abs(u) > 0.88 ? 0.22 : 0;

        for (let r = Math.floor(back / PITCH); r * PITCH <= bottom; r++) {
          const y = r * PITCH;
          const cover = Math.min(1, Math.max(0, (y + PITCH - back) / PITCH));
          if (cover <= 0) {
            continue;
          }
          const threshold = BAYER[(r % 4) * 4 + (c % 4)];
          let a: number;

          if (y < front) {
            const across = (y - back) / Math.max(1, front - back);
            const rim =
              Math.max(1 - across / 0.3, (across - 0.7) / 0.3, 0) ** 0.8;
            let ring = 0;
            for (const ripple of body.ripples) {
              const k = ripple.age / 0.9;
              const dx = x - (cx + ripple.x);
              const dy = ((y - lift) * radius) / Math.max(1, discRy);
              const distance = Math.hypot(dx, dy);
              const reach = 3 + k * radius * 1.3;
              ring = Math.max(
                ring,
                (1 - k) * Math.max(0, 1 - Math.abs(distance - reach) / 3.2),
              );
            }
            const shimmer =
              Math.sin(x * 0.3 - y * 0.6 + scene.clock * 3) * 0.5 + 0.5;
            const sparse = (c + r) % 2 === 0 ? 0.34 + shimmer * 0.22 : 0.08;
            a = Math.max(rim, ring * 0.95, sparse) * light;
          } else {
            const depth = (y - front) / Math.max(1, bottom - front);
            const flow =
              Math.sin(c * 0.42 + r * 0.3 - scene.clock * 1.4) * 0.5 + 0.5;
            const density = (0.32 + flow * 0.32) * light + depth * 0.22 + wall;
            const on = smooth(threshold - 0.12, threshold + 0.12, density);
            const meniscus = y - front < PITCH * 1.5 ? 0.3 : 0;
            const floorGlow = bottom - y < PITCH * 1.2 ? 0.25 : 0;
            a = Math.min(
              1,
              0.12 + on * 0.62 + meniscus + floorGlow + wall * 0.6,
            );
          }

          put(grid, c, r, a * cover * strength, lit);
        }
      }

      for (const bubble of body.bubbles) {
        const x =
          cx +
          bubble.u * (half - 4) +
          Math.sin(scene.clock * 5 + bubble.seed * 9) * 1.2;
        splat(grid, x, bubble.y, 0.95 * strength, lit);
      }
    };

    const shadow = (g: Geometry, cx: number) => {
      const cy = g.top + g.body + g.ry + 5;
      const rx = g.cw * 0.62;
      for (
        let c = Math.floor((cx - rx) / PITCH);
        c <= Math.ceil((cx + rx) / PITCH);
        c++
      ) {
        for (
          let r = Math.floor((cy - 4) / PITCH);
          r <= Math.ceil((cy + 4) / PITCH);
          r++
        ) {
          const dx = (c * PITCH - cx) / rx;
          const dy = (r * PITCH - cy) / 4;
          const d = dx * dx + dy * dy;
          if (d > 1) {
            continue;
          }
          if (BAYER[(r % 4) * 4 + (c % 4)] > (1 - d) * 0.8) {
            continue;
          }
          put(grid, c, r, 0.22 * (1 - d), false);
        }
      }
    };

    const draw = (now: number) => {
      const dt = now && last ? Math.min(0.05, (now - last) / 1000) * speed : 0;
      if (now) {
        last = now;
      }
      scene.clock += dt;
      const {clock} = scene;
      if (w <= 0) {
        return;
      }

      grid.alpha.fill(0);
      grid.lit.fill(0);
      for (const i of grid.texture) {
        grid.alpha[i] = 0.05;
      }
      for (const g of geometry.nodes) {
        const {x: cx, item, right: isReceiving} = g;
        const body = bodies.get(g.key)!;
        grid.ink = item.failed ? 2 : 1;
        grid.strength = item.dimmed ? 0.32 : 1;
        const dtNode = item.failed ? 0 : dt;
        if (dtNode) {
          body.fill +=
            ((item.fill ?? 0.42) - body.fill) * (1 - Math.exp(-dtNode * 6));
          body.sloshV += (-38 * body.slosh - 1.6 * body.sloshV) * dtNode;
          body.slosh += body.sloshV * dtNode;
        }
        for (let i = body.ripples.length - 1; i >= 0; i--) {
          body.ripples[i].age += dtNode;
          if (body.ripples[i].age > 0.9) {
            body.ripples.splice(i, 1);
          }
        }
        const surface = surfaceAt(g, body);
        for (let i = body.bubbles.length - 1; i >= 0; i--) {
          const bubble = body.bubbles[i];
          bubble.y -= bubble.speed * dtNode;
          if (bubble.y < surface + 2) {
            body.bubbles.splice(i, 1);
          }
        }
        if (
          isReceiving &&
          dtNode &&
          body.fill > 0.12 &&
          Math.random() < dtNode * 7
        ) {
          body.bubbles.push({
            seed: Math.random(),
            speed: rand(10, 22),
            u: rand(-0.85, 0.85),
            y: g.top + g.body + g.ry * 0.4,
          });
        }
        shadow(g, cx);
        cylinder(
          g,
          cx,
          body,
          isReceiving || !!item.highlighted || !!item.failed,
          isReceiving || item.highlighted ? 1 : 0.65,
        );
      }
      const multi = geometry.nodes.length > 2;
      branches.forEach(({from, to, failed: broken}, index) => {
        const left = geometry.left[from];
        const right = geometry.right[to];
        const arch = branchArch(left, right, w, index, multi);
        const inlet = arch.p1.x - right.x;
        grid.ink = broken ? 2 : 1;
        grid.strength =
          left.item.highlighted || right.item.highlighted
            ? 1.5
            : left.item.dimmed || right.item.dimmed
              ? 0.25
              : 1;
        const samples = Math.ceil((right.x - left.x) / 1.2);
        for (let i = 0; i <= samples; i++) {
          const u = i / samples;
          const point = archPoint(arch, u);
          const ends = smooth(0, 0.06, u) * smooth(0, 0.06, 1 - u);
          let a = 0.16;
          let lit = !stopped;
          if (qps > 0 && !broken && !stopped) {
            const flow = Math.sin(u * 26 - clock * 7) * 0.5 + 0.5;
            a = 0.14 + flow * 0.5;
            lit = flow > 0.35;
          } else if (broken) {
            if (Math.abs(u - 0.5) < 0.075) {
              continue;
            }
            lit = true;
            a = 0.35 + hash(Math.round(point.x / PITCH), 0, 1) * 0.45;
          }
          splat(grid, point.x, point.y, a * ends, lit);
          splat(grid, point.x, point.y + PITCH * 0.9, a * 0.45 * ends, lit);
        }

        if (!broken && !stopped && qps > 0) {
          const target = bodies.get(right.key)!;
          const count = multi ? 4 : 7;
          for (let j = 0; j < count; j++) {
            const phase = (clock / 1.25 + j / count) % 1;
            if (
              phases[index * 7 + j] !== undefined &&
              phase < phases[index * 7 + j]
            ) {
              target.ripples.push({age: 0, x: inlet});
              target.sloshV += rand(0.5, 0.9);
            }
            phases[index * 7 + j] = phase;
            const u = phase;
            const fade = smooth(0, 0.08, phase) * smooth(0, 0.08, 1 - phase);
            const size = multi ? 1 : 2;
            for (let t = 0; t < 6; t++) {
              const point = archPoint(
                arch,
                Math.min(1, Math.max(0, u - t * 0.012)),
              );
              const a = fade * (1 - t / 6);
              for (let dx = -size; dx <= size; dx++) {
                splat(
                  grid,
                  point.x + dx * PITCH * 0.8,
                  point.y - PITCH,
                  a,
                  true,
                );
                if (t === 0) {
                  splat(
                    grid,
                    point.x + dx * PITCH * 0.8,
                    point.y - PITCH * 2,
                    a * 0.7,
                    true,
                  );
                }
              }
            }
          }
          const end = archPoint(arch, 1);
          const x = right.x + inlet;
          const surface = surfaceAt(right, target);
          for (let y = end.y; y < surface; y += PITCH * 0.5) {
            const flow = Math.sin(y * 0.55 - clock * 16) * 0.5 + 0.5;
            const reach = smooth(end.y, end.y + 8, y);
            splat(grid, x, y, (0.25 + flow * 0.6) * reach, true);
          }
        }
      });
      ctx.clearRect(0, 0, w, geometry.height);
      drawGrid(ctx, grid, canvasTone, dim);
    };
    const tick = (now: number) => {
      draw(now);
      frame = requestAnimationFrame(tick);
    };
    resize();
    const observer = new ResizeObserver(resize);
    observer.observe(wrapper);
    const theme = new MutationObserver(resize);
    theme.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['class', 'data-theme'],
    });
    if (shouldRequestFlowFrame({moving, failed, canceled, qps})) {
      frame = requestAnimationFrame(tick);
    }
    return () => {
      if (frame) {
        cancelAnimationFrame(frame);
      }
      observer.disconnect();
      theme.disconnect();
    };
  }, [
    moving,
    finished,
    failed,
    canceled,
    unlocatedFailure,
    qps,
    sources,
    sinks,
    branches,
    tone,
    stopped,
  ]);

  return (
    <div
      className='relative w-full shrink-0 border-b border-border/50'
      ref={wrapperRef}
    >
      {children}
      <div
        className='relative flex justify-center pb-3'
        style={{minHeight: layout.height - HEADER_H}}
      >
        <canvas
          ref={canvasRef}
          className='pointer-events-none absolute w-full'
          style={{height: layout.height, top: -HEADER_H}}
          aria-hidden
        />
        <svg
          aria-hidden
          className='pointer-events-none absolute w-full'
          style={{height: layout.height, top: -HEADER_H}}
        >
          {layout.nodes.map((g) => (
            <g
              key={g.key}
              transform={`translate(${g.x} 0)`}
              opacity={g.item.dimmed ? 0.35 : 1}
            >
              {g.item.stacked &&
                [12, 6].map((dx) => (
                  <g
                    key={dx}
                    transform={`translate(${g.right ? dx : -dx} ${-dx * 0.65})`}
                    opacity={0.32}
                  >
                    <Cylinder g={g} />
                  </g>
                ))}
              <Cylinder
                g={g}
                tone={
                  g.item.failed
                    ? FAIL
                    : g.right || g.item.highlighted
                      ? tone
                      : undefined
                }
              />
            </g>
          ))}
        </svg>
        {layout.nodes.map((g) => {
          const endpoint = g.item;
          const small = (g.right ? sinks : sources).length > 1;
          return (
            <button
              key={g.key}
              type='button'
              data-vertices={endpoint.ids?.join(',')}
              data-highlighted={!!endpoint.highlighted}
              data-failed={!!endpoint.failed}
              onClick={endpoint.onClick}
              title={small ? undefined : endpoint.label}
              className='absolute cursor-pointer rounded-lg px-1 text-center font-mono text-xs leading-4 transition-opacity hover:underline focus-visible:ring-2 focus-visible:ring-ring motion-reduce:transition-none'
              style={{
                top: g.top - g.ry - HEADER_H,
                left: g.x - g.labelWidth / 2,
                width: g.labelWidth,
                paddingTop: g.body + 2 * g.ry + 16,
                opacity: endpoint.dimmed ? 0.45 : 1,
                color: endpoint.failed
                  ? FAIL
                  : g.right && canceled
                    ? NEUTRAL
                    : undefined,
              }}
            >
              {small ? (
                <TruncatedText
                  text={endpoint.label}
                  tooltip={
                    <span className='whitespace-pre-line'>
                      {endpoint.tooltip}
                    </span>
                  }
                  alwaysTooltip
                  mono
                  className='block max-w-full'
                  textClassName='text-[11px] leading-4'
                />
              ) : (
                <span className='line-clamp-2 wrap-anywhere'>
                  {endpoint.label}
                </span>
              )}
              {endpoint.tableLabel && (
                <span aria-hidden='true' className='block max-w-full'>
                  <TruncatedText
                    text={endpoint.tableLabel}
                    tooltip={
                      <span className='whitespace-pre-line'>
                        {endpoint.tableTooltip}
                      </span>
                    }
                    alwaysTooltip
                    mono
                    className='block max-w-full'
                    textClassName='text-[10px] leading-4 text-muted-foreground/70'
                  />
                </span>
              )}
            </button>
          );
        })}
        {transform && (
          <Tooltip delayDuration={400}>
            <TooltipTrigger asChild>
              <button
                type='button'
                onClick={transform.onClick}
                className='absolute top-1 left-1/2 max-w-[48%] @[850px]:-top-8 @[850px]:max-w-[20%] -translate-x-1/2 cursor-pointer truncate rounded-full border border-border/70 bg-background px-2.5 py-1 font-mono text-xs hover:bg-muted'
              >
                <span
                  aria-hidden
                  className='mr-1.5 inline-block size-1 rounded-[1px] align-middle'
                  style={{background: failed && !unlocatedFailure ? FAIL : tone}}
                />
                {transform.label}
              </button>
            </TooltipTrigger>
            <TooltipContent
              className='max-w-[min(80vw,480px)] font-mono break-all whitespace-pre-wrap'
              sideOffset={6}
            >
              {transform.tooltip}
            </TooltipContent>
          </Tooltip>
        )}
      </div>
    </div>
  );
}
function Cylinder({g, tone}: {g: Geometry; tone?: string}) {
  const half = g.cw / 2;
  const floor = g.top + g.body;
  const stroke = tone ?? 'currentColor';
  const band = (y: number) =>
    `M${-half} ${y}a${half} ${g.ry} 0 0 0 ${half * 2} 0`;
  return (
    <g
      fill='none'
      stroke={stroke}
      strokeWidth='1.2'
      style={{transition: 'stroke 300ms'}}
    >
      <path
        d={`M${-half} ${g.top}V${floor}a${half} ${g.ry} 0 0 0 ${half * 2} 0V${g.top}`}
        strokeOpacity={tone ? 0.9 : 0.32}
      />
      <path
        d={band(g.top + g.body / 3)}
        strokeDasharray='1.5 3'
        strokeOpacity={tone ? 0.45 : 0.18}
      />
      <path
        d={band(g.top + (g.body * 2) / 3)}
        strokeDasharray='1.5 3'
        strokeOpacity={tone ? 0.45 : 0.18}
      />
      <ellipse
        cx={0}
        cy={g.top}
        fill={tone ?? 'currentColor'}
        fillOpacity={tone ? 0.1 : 0.03}
        rx={half}
        ry={g.ry}
        strokeOpacity={tone ? 0.95 : 0.4}
      />
      <ellipse
        cx={0}
        cy={g.top}
        rx={half * 0.55}
        ry={g.ry * 0.42}
        strokeOpacity={tone ? 0.35 : 0.12}
      />
      <path
        d={`M${-half + 6} ${g.top + 8}V${floor - 2}`}
        stroke='currentColor'
        strokeLinecap='round'
        strokeOpacity='0.1'
        strokeWidth='2.5'
      />
      <path
        d={`M${half - 7} ${g.top + 10}V${floor - 6}`}
        stroke='currentColor'
        strokeLinecap='round'
        strokeOpacity='0.05'
        strokeWidth='1.5'
      />
      <circle
        cx={half - 10}
        cy={floor - 2}
        fill={tone ?? 'currentColor'}
        fillOpacity={tone ? 0.9 : 0.25}
        r='1.6'
        stroke='none'
      />
    </g>
  );
}

export function DitherBar({value, tone}: {value: number; tone: string}) {
  const exact = value * BAR_CELLS.length;
  return (
    <span aria-hidden='true' className='flex flex-1 items-center gap-[1px]'>
      {BAR_CELLS.map((index) => {
        const amount = Math.min(1, Math.max(0, exact - index));
        const head = amount > 0 && exact - index < 2.5;
        const pattern = BAYER[(index % 4) * 4 + ((index >> 2) % 4)];
        return (
          <span className='flex flex-col gap-[1px]' key={index}>
            {[0, 1].map((row) => {
              const texture = (row ? pattern : 1 - pattern) > 0.35 ? 0.85 : 0.4;
              return (
                <span className='relative size-[2px]' key={row}>
                  <span className='absolute inset-0 rounded-[0.5px] bg-current opacity-[0.12]' />
                  <span
                    className='absolute inset-0 rounded-[0.5px]'
                    style={{
                      background: tone,
                      opacity: amount * (head ? 1 : texture),
                    }}
                  />
                </span>
              );
            })}
          </span>
        );
      })}
    </span>
  );
}

const GLYPHS = {
  done: ['.....', '....#', '...#.', '#.#..', '.#...'],
  canceled: ['.....', '#####', '#...#', '#####', '.....'],
  failed: ['#...#', '.#.#.', '..#..', '.#.#.', '#...#'],
  pending: ['.....', '.....', '#.#.#', '.....', '.....'],
  up: ['..#..', '.###.', '#.#.#', '..#..', '..#..'],
} as const;

type GlyphName = keyof typeof GLYPHS;

export function StatusGlyph({
  name,
  label,
  tone,
  reduceMotion,
}: {
  name: GlyphName;
  label: string;
  tone?: string;
  reduceMotion: boolean;
}) {
  const moving = name === 'up' && !reduceMotion;
  return (
    <span
      aria-label={label}
      className='pointer-events-auto grid shrink-0 grid-cols-5 gap-[2px] text-muted-foreground'
      role='img'
      title={label}
    >
      {GLYPHS[name].flatMap((row, r) =>
        row.split('').map((cell, c) => {
          const key = r * 5 + c;
          if (cell !== '#') {
            return (
              <span
                className='size-[3.5px] rounded-[1px] bg-current opacity-[0.13]'
                key={key}
              />
            );
          }
          const wave = name === 'up' ? 4 - r : r;
          return (
            <motion.span
              animate={moving ? {opacity: [0.35, 1, 0.35]} : {opacity: 1}}
              className='size-[3.5px] rounded-[1px]'
              initial={false}
              key={`${name}-${key}`}
              style={{background: tone ?? 'currentColor'}}
              transition={
                moving
                  ? {
                      delay: wave * 0.11,
                      duration: 0.9,
                      ease: 'easeInOut',
                      repeat: Number.POSITIVE_INFINITY,
                    }
                  : {duration: 0.2}
              }
            />
          );
        }),
      )}
    </span>
  );
}
