/*
 * MIT License
 *
 * Copyright (c) 2026 Elia Kuratli
 *
 * This file is from Arc UI (https://uiarc.dev), installed via the public
 * @uiarc shadcn registry (https://uiarc.dev/r/line-chart.json). Upstream license:
 * https://uiarc.dev/license
 *
 * Local STX adaptations, if any, remain under the same MIT terms and do not
 * relicense the upstream Arc source as Apache-2.0.
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

"use client";

import { useCallback, useEffect, useId, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type KeyboardEvent, type PointerEvent, type Ref } from "react";
import { AnimatePresence, animate, motion, useInView, useMotionValue, useMotionValueEvent, useReducedMotion, useSpring, useTransform, type MotionValue } from "motion/react";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { motionTokens } from "../lib/motion-tokens";
import styles from "./line-chart.module.css";

export interface LineChartSeries {
  key: string;
  label: string;
  color?: string;
  dashed?: boolean;
  area?: boolean;
}

export interface LineChartDatum {
  key: string;
  label: string;
  axisLabel?: string;
  values: Record<string, number | null | undefined>;
}

export interface LineChartProps {
  data: LineChartDatum[];
  series: LineChartSeries[];
  label: string;
  unit?: string;
  height?: number;
  formatValue?: (value: number, series: LineChartSeries) => string;
  formatTick?: (value: number) => string;
  hiddenSeries?: string[];
  defaultHiddenSeries?: string[];
  onHiddenSeriesChange?: (hidden: string[]) => void;
  onActiveChange?: (index: number | null, datum: LineChartDatum | null) => void;
  loading?: boolean;
  emptyLabel?: string;
  legend?: boolean;
  legendPosition?: "top" | "bottom";
  maxLegendItems?: number;
  moreLabel?: (overflowCount: number) => string;
  emptySelectionLabel?: string;
  clearLabel?: string;
  resetLabel?: string;
  categoryLabel?: string;
  curve?: "smooth" | "linear";
  ref?: Ref<HTMLElement>;
  className?: string;
}

type Point = [x: number, value: number];
type Segment = Point[];
type Track = { segments: Segment[]; presence: number; fade: { stop: () => void } | null };

const { spring, duration, ease } = motionTokens;
const physical = ({ visualDuration, bounce }: { visualDuration: number; bounce: number }, restDelta = .001) => { const root = (2 * Math.PI) / (visualDuration * 1.2); return { type: "spring" as const, stiffness: root * root, damping: 2 * (1 - bounce) * root, restDelta, restSpeed: restDelta * 2 }; };
const settle = physical(spring.smooth);
const glide = physical(spring.snappy, .0001);
const follow = { stiffness: glide.stiffness, damping: glide.damping, restDelta: .01 };
const draw = { duration: duration.considered * 1.75, ease: [...ease.inOut] } as const;
const fadeFast = { duration: duration.instant, ease: [...ease.standard] } as const;

const TOP = 12; const GAP = 14;
export const MAX_SR_TABLE_ROWS = 24;
export const MAX_MORPH_SERIES = 4;
export const MAX_MORPH_POINTS = 120;
const PALETTE = ["var(--accent)", "color-mix(in oklab, var(--foreground) 46%, var(--surface))", "color-mix(in oklab, var(--foreground) 26%, var(--surface))"];
const grouped = new Intl.NumberFormat("en-US", { maximumFractionDigits: 1 });
const compact = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
const clamp = (value: number, low: number, high: number) => Math.min(high, Math.max(low, value));
const colorOf = (series: LineChartSeries, index: number) => series.color ?? PALETTE[Math.min(index, PALETTE.length - 1)];
const clean = (value: number) => Number(value.toPrecision(12));
const isValidNumber = (value: number | null | undefined): value is number => typeof value === "number" && Number.isFinite(value);

function niceScale(low: number, high: number) {
  const lo = Math.min(0, low); const hi = Math.max(high, lo + 1);
  const span = hi - lo; const magnitude = 10 ** Math.floor(Math.log10(span / 4));
  for (const factor of [1, 2, 2.5, 5, 10]) {
    const step = factor * magnitude; const bottom = Math.floor(lo / step) * step; const top = Math.ceil(hi / step) * step;
    if ((top - bottom) / step <= 4 + 1e-9) {
      const ticks: number[] = [];
      for (let value = bottom; value <= top + step / 2; value += step) {ticks.push(clean(value));}
      return { min: clean(bottom), max: clean(top), ticks };
    }
  }
  return { min: lo, max: hi, ticks: [lo, hi] };
}

function buildRunCurve(run: { index: number; value: number }[], total: number, smooth: boolean): Segment {
  const xOf = (index: number) => (total > 1 ? index / (total - 1) : 0.5);
  if (run.length === 0) {return [];}
  if (run.length === 1) {return [[xOf(run[0]!.index), run[0]!.value]];}
  const values = run.map(item => item.value);
  const last = values.length - 1;
  const step = 1 / Math.max(1, total - 1);
  if (!smooth) {return run.map(item => [xOf(item.index), item.value]);}
  const slopes = values.slice(1).map((value, index) => (value - values[index]!) / step);
  const tangents = values.map((_, index) => index === 0 || index === last ? 0 : (Math.sign(slopes[index - 1]!) + Math.sign(slopes[index]!)) * Math.min(Math.abs(slopes[index - 1]!), Math.abs(slopes[index]!), Math.abs(slopes[index - 1]! + slopes[index]!) / 4) || 0);
  if (last > 1) { tangents[0] = (3 * slopes[0]! - tangents[1]!) / 2; tangents[last] = (3 * slopes[last - 1]! - tangents[last - 1]!) / 2; }
  else { tangents[0] = slopes[0]!; tangents[1] = slopes[0]!; }
  const samples = Math.max(1, Math.min(16, Math.round(192 / Math.max(1, total - 1))));
  const points: Point[] = [];
  for (let index = 0; index < last; index++) {
    const low = Math.min(values[index]!, values[index + 1]!); const high = Math.max(values[index]!, values[index + 1]!);
    const startIndex = run[index]!.index;
    for (let sample = 0; sample < samples; sample++) {
      const t = sample / samples; const t2 = t * t; const t3 = t2 * t;
      const value = (2 * t3 - 3 * t2 + 1) * values[index]! + (t3 - 2 * t2 + t) * step * tangents[index]! + (3 * t2 - 2 * t3) * values[index + 1]! + (t3 - t2) * step * tangents[index + 1]!;
      points.push([(startIndex + t) * step, clamp(value, low, high)]);
    }
  }
  points.push([xOf(run[last]!.index), values[last]!]);
  return points;
}

export function segmentsFor(rawValues: (number | null | undefined)[], smooth: boolean): Segment[] {
  const total = rawValues.length;
  if (total === 0) {return [];}
  const segments: Segment[] = [];
  let run: { index: number; value: number }[] = [];
  const flush = () => {
    if (run.length > 0) {
      segments.push(buildRunCurve(run, total, smooth));
      run = [];
    }
  };
  for (let index = 0; index < total; index++) {
    const value = rawValues[index];
    if (isValidNumber(value)) {
      run.push({ index, value });
    } else {
      flush();
    }
  }
  flush();
  return segments;
}

function valueAt(shape: Point[], x: number) {
  if (!shape.length) {return 0;}
  let low = 0; let high = shape.length - 1;
  if (x <= shape[low]![0]) {return shape[low]![1];}
  if (x >= shape[high]![0]) {return shape[high]![1];}
  while (high - low > 1) { const middle = (low + high) >> 1; if (shape[middle]![0] < x) {low = middle;} else {high = middle;} }
  const [x0, y0] = shape[low]!; const [x1, y1] = shape[high]!;
  return x1 === x0 ? y1 : y0 + ((y1 - y0) * (x - x0)) / (x1 - x0);
}

function valueAtSegments(segments: Segment[], x: number): number | null {
  for (const seg of segments) {
    if (seg.length === 1) {
      if (Math.abs(x - seg[0]![0]) <= 1e-4) {return seg[0]![1];}
    } else if (seg.length >= 2) {
      if (x >= seg[0]![0] - 1e-6 && x <= seg[seg.length - 1]![0] + 1e-6) {
        return valueAt(seg, x);
      }
    }
  }
  return null;
}

function isFullSpanSingleSegment(segments: Segment[]): boolean {
  if (segments.length !== 1) {return false;}
  const seg = segments[0]!;
  return seg.length >= 2 && seg[0]![0] <= 1e-6 && seg[seg.length - 1]![0] >= 1 - 1e-6;
}

const update = (track: Track, patch: Partial<Track>) => Object.assign(track, patch);

const grid = Array.from({ length: 241 }, (_, index) => index / 240);

const subscribeNothing = () => () => {};
function useReducedMotionSafe() {
  const hydrated = useSyncExternalStore(subscribeNothing, () => true, () => false);
  return !!useReducedMotion() && hydrated;
}

type Scale = { min: MotionValue<number>; max: MotionValue<number> };
function useRowY(value: number, scale: Scale, height: number) {
  return useTransform(() => { const span = scale.max.get() - scale.min.get() || 1; return Math.round(TOP + (1 - (value - scale.min.get()) / span) * (height - TOP)) + .5; });
}

function Gridline({ value, scale, height }: { value: number; scale: Scale; height: number }) {
  const y = useRowY(value, scale, height);
  return <motion.line className={styles.grid} x1={0} x2="100%" y1={y} y2={y} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: fadeFast }} transition={{ duration: duration.standard, ease: [...ease.standard] }} />;
}

function TickLabel({ value, scale, height, format }: { value: number; scale: Scale; height: number; format: (value: number) => string }) {
  const y = useRowY(value, scale, height);
  return <motion.span className={styles.tick} style={{ y }} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: fadeFast }} transition={{ duration: duration.standard, ease: [...ease.standard] }}>
    <span className={styles.tickText}>{format(value)}</span>
  </motion.span>;
}

function axisPicks(data: LineChartDatum[], width: number) {
  const labeled = data.flatMap((item, index) => item.axisLabel ? [index] : []);
  if (!width || !labeled.length) {return [];}
  const maxLabelLen = data.reduce((max, item) => Math.max(max, item.axisLabel?.length ?? 0), 0);
  const slotWidth = maxLabelLen > 6 ? 96 : 76;
  const room = Math.max(2, Math.floor(width / slotWidth));
  const stride = Math.ceil(labeled.length / room);
  return labeled.reverse().filter((_, rank) => rank % stride === 0).reverse();
}

function latestValidValue(data: LineChartDatum[], key: string): number | null {
  for (let i = data.length - 1; i >= 0; i--) {
    const value = data[i]?.values[key];
    if (isValidNumber(value)) {return value;}
  }
  return null;
}

function downsampleTableRows(data: LineChartDatum[], maxRows = MAX_SR_TABLE_ROWS): LineChartDatum[] {
  if (maxRows < 2 || data.length <= maxRows) {return data;}
  const step = (data.length - 1) / (maxRows - 1);
  const out: LineChartDatum[] = [];
  let prev = -1;
  for (let i = 0; i < maxRows; i++) {
    const idx = i === maxRows - 1 ? data.length - 1 : Math.round(i * step);
    if (idx === prev) {continue;}
    prev = idx;
    out.push(data[idx]!);
  }
  return out;
}

export function LineChart({ data, series, label, unit = "", height = 220, formatValue, formatTick = value => compact.format(value), hiddenSeries, defaultHiddenSeries, onHiddenSeriesChange, onActiveChange, loading = false, emptyLabel = "No data for this range", legend, legendPosition = "top", maxLegendItems = 4, moreLabel, emptySelectionLabel = "Choose a series to show", clearLabel = "Clear", resetLabel = "Show all", categoryLabel = "Date", curve = "smooth", ref, className }: LineChartProps) {
  const reduced = useReducedMotionSafe();
  const figure = useRef<HTMLElement>(null);
  const plot = useRef<HTMLDivElement>(null);
  const tip = useRef<HTMLDivElement>(null);
  const clip = useRef<SVGRectElement>(null);
  const crosshair = useRef<SVGLineElement>(null);
  const lines = useRef(new Map<string, SVGPathElement>());
  const areas = useRef(new Map<string, SVGPathElement>());
  const dots = useRef(new Map<string, SVGCircleElement>());
  const markers = useRef(new Map<string, SVGCircleElement>());
  const groups = useRef(new Map<string, SVGGElement>());
  useImperativeHandle(ref, () => figure.current as HTMLElement);
  const inView = useInView(figure, { once: true, amount: .3 });
  const uid = `line${useId().replace(/[^a-zA-Z0-9_-]/g, "")}`;
  const last = data.length - 1;
  const empty = data.length === 0;

  const [ownHidden, setOwnHidden] = useState<string[]>(defaultHiddenSeries ?? []);
  const hidden = hiddenSeries ?? ownHidden;
  const applyHidden = (next: string[]) => {
    if (hiddenSeries === undefined) {setOwnHidden(next);}
    onHiddenSeriesChange?.(next);
  };
  const toggle = (key: string) => applyHidden(hidden.includes(key) ? hidden.filter(item => item !== key) : [...hidden, key]);
  const visible = useMemo(() => series.filter(item => !hidden.includes(item.key)), [series, hidden]);
  const showLegend = legend ?? (series.length > 1 || visible.length < series.length);

  const targets = useMemo(
    () => new Map(series.map(line => [line.key, segmentsFor(data.map(item => item.values[line.key]), curve === "smooth")])),
    [data, series, curve],
  );
  const singlePointsBySeries = useMemo(() => {
    const map = new Map<string, Point[]>();
    for (const [key, segs] of targets) {
      map.set(key, segs.filter(seg => seg.length === 1).map(seg => seg[0]!));
    }
    return map;
  }, [targets]);
  const range = useMemo(() => {
    let low = Infinity; let high = -Infinity;
    for (const line of visible) {
      for (const item of data) {
        const value = item.values[line.key];
        if (isValidNumber(value)) {
          low = Math.min(low, value);
          high = Math.max(high, value);
        }
      }
    }
    return Number.isFinite(low) ? niceScale(low, high) : null;
  }, [data, visible]);
  const [steady, setSteady] = useState(() => range ?? niceScale(0, 100));
  if (range && (range.min !== steady.min || range.max !== steady.max)) {setSteady(range);}
  const scale = { min: useMotionValue(steady.min), max: useMotionValue(steady.max) };

  const [active, setActive] = useState<number | null>(null);
  const [seenRangeKey, setSeenRangeKey] = useState(() => `${data.length}:${data[0]?.key ?? ""}:${data[last]?.key ?? ""}:${series.map(s => s.key).join(",")}`);
  const rangeKey = `${data.length}:${data[0]?.key ?? ""}:${data[last]?.key ?? ""}:${series.map(s => s.key).join(",")}`;
  if (seenRangeKey !== rangeKey) { setSeenRangeKey(rangeKey); setActive(null); }
  const index = active === null || empty ? null : Math.min(active, last);
  const scrubbing = index !== null;

  const width = useRef(0);
  const [plotWidth, setPlotWidth] = useState(0);
  const tipSize = useRef({ w: 0, h: 0 });
  const tracks = useRef(new Map<string, Track>());
  const drawn = useMotionValue(0);
  const cursor = useMotionValue(1);
  const tipTargetX = useMotionValue(0); const tipTargetY = useMotionValue(0);
  const tipSpringX = useSpring(tipTargetX, follow); const tipSpringY = useSpring(tipTargetY, follow);
  const live = useRef({ series, hidden, data, index });
  useLayoutEffect(() => { live.current = { series, hidden, data, index }; });

  const paint = useCallback(() => {
    const w = width.current;
    if (!w) {return;}
    const lo = scale.min.get(); const span = scale.max.get() - lo || 1;
    const toY = (value: number) => TOP + (1 - (value - lo) / span) * (height - TOP);
    const at = cursor.get();
    const activeIdx = live.current.index;
    const activeDatum = activeIdx !== null ? live.current.data[activeIdx] : null;
    const dotYs: number[] = [];
    for (const line of live.current.series) {
      const track = tracks.current.get(line.key);
      if (!track) {continue;}
      const p = track.presence;
      const y = (value: number) => toY(lo + (value - lo) * p);
      const lineParts: string[] = [];
      const areaParts: string[] = [];
      let singleIdx = 0;
      for (const seg of track.segments) {
        if (seg.length === 1) {
          const [px, pv] = seg[0]!;
          const marker = markers.current.get(`${line.key}::${singleIdx}`);
          if (marker) {
            marker.setAttribute("cx", (px * w).toFixed(1));
            marker.setAttribute("cy", y(pv).toFixed(1));
          }
          singleIdx += 1;
        } else if (seg.length >= 2) {
          const segPath = `M${seg.map(([x, value]) => `${(x * w).toFixed(1)},${y(value).toFixed(1)}`).join("L")}`;
          lineParts.push(segPath);
          const firstX = (seg[0]![0] * w).toFixed(1);
          const lastX = (seg[seg.length - 1]![0] * w).toFixed(1);
          areaParts.push(`${segPath}L${lastX},${height}L${firstX},${height}Z`);
        }
      }
      lines.current.get(line.key)?.setAttribute("d", lineParts.join(" "));
      areas.current.get(line.key)?.setAttribute("d", areaParts.join(" "));
      const group = groups.current.get(line.key);
      if (group) {group.style.opacity = String(p);}
      const dot = dots.current.get(line.key);
      if (dot) {
        const activeRaw = activeDatum ? activeDatum.values[line.key] : undefined;
        const sampledVal = activeDatum
          ? (isValidNumber(activeRaw) ? activeRaw : null)
          : valueAtSegments(track.segments, at);
        if (sampledVal === null) {
          dot.setAttribute("data-missing", "true");
        } else {
          dot.removeAttribute("data-missing");
          const cy = y(sampledVal);
          dot.setAttribute("cx", (at * w).toFixed(1));
          dot.setAttribute("cy", cy.toFixed(1));
          if (p > .5) {dotYs.push(cy);}
        }
      }
    }
    clip.current?.setAttribute("width", String(drawn.get() * (w + 16)));
    const cx = Math.round(at * w) + .5;
    crosshair.current?.setAttribute("x1", String(cx));
    crosshair.current?.setAttribute("x2", String(cx));
    const { w: tw, h: th } = tipSize.current;
    let x = cx + GAP;
    if (x + tw > w) {x = cx - GAP - tw;}
    tipTargetX.set(clamp(x, 0, Math.max(0, w - tw)));
    const middle = dotYs.length ? dotYs.reduce((sum, value) => sum + value, 0) / dotYs.length : height / 2;
    tipTargetY.set(clamp(middle - th / 2, 0, Math.max(0, height - th)));
  }, [cursor, drawn, height, scale.max, scale.min, tipTargetX, tipTargetY]);
  useMotionValueEvent(cursor, "change", paint);
  useMotionValueEvent(drawn, "change", paint);
  useMotionValueEvent(scale.min, "change", paint);
  useMotionValueEvent(scale.max, "change", paint);
  useLayoutEffect(paint);

  useLayoutEffect(() => {
    const node = plot.current; const bubble = tip.current;
    if (!node) {return;}
    const read = () => { width.current = node.clientWidth; setPlotWidth(node.clientWidth); if (bubble) {tipSize.current = { w: bubble.offsetWidth, h: bubble.offsetHeight };} paint(); };
    read();
    if (typeof ResizeObserver === "undefined") {return;}
    const observer = new ResizeObserver(read);
    observer.observe(node);
    if (bubble) {observer.observe(bubble);}
    return () => observer.disconnect();
  }, [paint]);

  const morph = useRef<{ stop: () => void } | null>(null);
  useEffect(() => {
    const visibleCount = live.current.series.filter(item => !live.current.hidden.includes(item.key)).length;
    const skipMorph = reduced || visibleCount > MAX_MORPH_SERIES || live.current.data.length > MAX_MORPH_POINTS;
    const moves: { track: Track; xs: number[]; from: number[]; to: number[]; target: Segment[] }[] = [];
    for (const [key, target] of targets) {
      const track = tracks.current.get(key);
      if (!track) { tracks.current.set(key, { segments: target, presence: live.current.hidden.includes(key) ? 0 : 1, fade: null }); continue; }
      if (skipMorph || !isFullSpanSingleSegment(track.segments) || !isFullSpanSingleSegment(target)) {
        update(track, { segments: target });
        continue;
      }
      const fromSeg = track.segments[0]!;
      const toSeg = target[0]!;
      const xs = [...new Set([...grid, ...toSeg.map(([x]) => x)])].sort((a, b) => a - b);
      moves.push({ track, xs, from: xs.map(x => valueAt(fromSeg, x)), to: xs.map(x => valueAt(toSeg, x)), target });
    }
    morph.current?.stop();
    if (!moves.length) { paint(); return; }
    morph.current = animate(0, 1, {
      ...settle,
      restDelta: .0005,
      onUpdate: progress => {
        for (const move of moves) {
          update(move.track, { segments: [move.xs.map((x, at): Point => [x, move.from[at]! + (move.to[at]! - move.from[at]!) * progress])] });
        }
        paint();
      },
      onComplete: () => {
        for (const move of moves) {update(move.track, { segments: move.target });}
        paint();
      },
    });
    return () => morph.current?.stop();
  }, [paint, reduced, targets]);

  const hiddenKey = hidden.join("|");
  useEffect(() => {
    for (const [key, track] of tracks.current) {
      const to = hidden.includes(key) ? 0 : 1;
      if (track.presence === to) {continue;}
      track.fade?.stop();
      if (reduced) { update(track, { presence: to }); continue; }
      update(track, { fade: animate(track.presence, to, { ...settle, onUpdate: value => { update(track, { presence: value }); paint(); } }) });
    }
    paint();
  }, [hiddenKey, paint, reduced]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (reduced) { scale.min.jump(steady.min); scale.max.jump(steady.max); return; }
    const controls = [animate(scale.min, steady.min, settle), animate(scale.max, steady.max, settle)];
    return () => controls.forEach(control => control.stop());
  }, [reduced, scale.max, scale.min, steady]);

  useEffect(() => {
    if (empty) {return;}
    if (reduced) { drawn.jump(1); return; }
    if (!inView || drawn.get() >= 1) {return;}
    const controls = animate(drawn, 1, draw);
    return () => controls.stop();
  }, [drawn, empty, inView, reduced]);

  const wasScrubbing = useRef(false);
  useEffect(() => {
    if (index === null) { wasScrubbing.current = false; return; }
    const to = last > 0 ? index / last : .5;
    if (reduced || !wasScrubbing.current) { cursor.jump(to); tipSpringX.jump(tipTargetX.get()); tipSpringY.jump(tipTargetY.get()); }
    wasScrubbing.current = true;
    if (reduced) {return;}
    const controls = animate(cursor, to, glide);
    return () => controls.stop();
  }, [cursor, index, last, reduced, tipSpringX, tipSpringY, tipTargetX, tipTargetY]);

  const onActive = useRef(onActiveChange);
  useLayoutEffect(() => { onActive.current = onActiveChange; });
  useEffect(() => { onActive.current?.(index, index === null ? null : data[index] ?? null); }, [index]); // eslint-disable-line react-hooks/exhaustive-deps

  const pointAt = (clientX: number) => {
    const rect = plot.current?.getBoundingClientRect();
    if (!rect?.width || last < 1) {return Math.max(0, last);}
    return clamp(Math.round(((clientX - rect.left) / rect.width) * last), 0, last);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape" && scrubbing) { event.preventDefault(); setActive(null); return; }
    const from = index ?? last + 1; const page = Math.max(1, Math.round(data.length / 6));
    const next = ({ ArrowLeft: from - 1, ArrowDown: from - 1, ArrowRight: index === null ? last : from + 1, ArrowUp: index === null ? last : from + 1, PageDown: from - page, PageUp: from + page, Home: 0, End: last } as Record<string, number>)[event.key];
    if (next === undefined || empty) {return;}
    event.preventDefault();
    setActive(clamp(next, 0, last));
  };
  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (empty) {return;}
    if (event.pointerType !== "mouse") {event.currentTarget.setPointerCapture?.(event.pointerId);}
    setActive(pointAt(event.clientX));
  };
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => { if (!empty && (event.pointerType === "mouse" || event.buttons)) {setActive(pointAt(event.clientX));} };

  const format = (value: number, line: LineChartSeries) => {
    const text = formatValue ? formatValue(value, line) : grouped.format(value);
    const trimmedUnit = unit.trim();
    if (!trimmedUnit || text.trimEnd().endsWith(trimmedUnit)) {
      return text;
    }
    return trimmedUnit === "%" ? `${text}%` : `${text} ${trimmedUnit}`;
  };
  const formatMaybe = (value: number | null | undefined, line: LineChartSeries) =>
    isValidNumber(value) ? format(value, line) : "-";

  const reading = index === null ? null : data[index];
  const activeDatum = reading ?? data[last];
  const valueText = reading ? `${reading.label}: ${visible.map(line => `${line.label} ${formatMaybe(reading.values[line.key], line)}`).join(", ")}` : empty ? emptyLabel : `${visible.length} of ${series.length} series shown`;
  const summary = empty ? `${label}. ${emptyLabel}.` : `${label}, ${data[0]!.label} to ${data[last]!.label}. ${visible.map(line => `${line.label}, latest ${formatMaybe(latestValidValue(data, line.key), line)}`).join(". ")}.`;
  const picks = useMemo(() => axisPicks(data, plotWidth), [data, plotWidth]);
  const srTableRows = useMemo(() => downsampleTableRows(data, MAX_SR_TABLE_ROWS), [data]);
  const allHidden = !empty && visible.length === 0;
  const tipX = reduced ? tipTargetX : tipSpringX; const tipY = reduced ? tipTargetY : tipSpringY;

  const steadySpan = steady.max - steady.min || 1;
  const fallbackY = (value: number) => TOP + (1 - (value - steady.min) / steadySpan) * (height - TOP);

  const collapsed = showLegend && Number.isFinite(maxLegendItems) && maxLegendItems >= 0 && series.length > maxLegendItems;
  const inlineSeries = collapsed ? series.slice(0, maxLegendItems) : series;
  const overflowCount = series.length - inlineSeries.length;
  const bulkSwitchButton = hidden.length === 0
    ? <button type="button" className={styles.reset} onClick={() => applyHidden(series.map(line => line.key))}>{clearLabel}</button>
    : <button type="button" className={styles.reset} onClick={() => applyHidden([])}>{resetLabel}</button>;
  const legendNode = showLegend ? <div className={styles.legend} role="group" aria-label={`${label} series`}>
    {inlineSeries.map((line) => {
      const at = series.indexOf(line);
      return <button key={line.key} type="button" className={styles.toggle} aria-pressed={!hidden.includes(line.key)} title={line.label} onClick={() => toggle(line.key)} style={{ "--series": colorOf(line, at) } as CSSProperties}>
        <span className={styles.swatch} data-dashed={line.dashed || undefined} aria-hidden="true" />
        <span className={styles.toggleLabel}>{line.label}</span>
      </button>;
    })}
    {collapsed && <Popover>
      <PopoverTrigger asChild>
        <button type="button" className={styles.moreBtn} data-testid="line-chart-legend-more">
          {moreLabel ? moreLabel(overflowCount) : `+${overflowCount}`}
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={6} className={`${styles.legendPopover} w-[280px] max-w-[calc(100vw-2rem)] p-2`}>
        <div className={styles.legendPopoverHeader}>
          <span>{`${visible.length}/${series.length}`}</span>
          {bulkSwitchButton}
        </div>
        <div className={styles.legendPopoverList}>
          {series.map((line, at) => <button key={line.key} type="button" className={styles.legendPopoverItem} aria-pressed={!hidden.includes(line.key)} title={line.label} onClick={() => toggle(line.key)} style={{ "--series": colorOf(line, at) } as CSSProperties}>
            <span className={styles.swatch} data-dashed={line.dashed || undefined} aria-hidden="true" />
            <span className={styles.legendPopoverLabel}>{line.label}</span>
          </button>)}
        </div>
      </PopoverContent>
    </Popover>}
    {bulkSwitchButton}
  </div> : null;

  return <figure ref={figure} className={[styles.figure, className].filter(Boolean).join(" ")} aria-label={label} aria-busy={loading || undefined}>
    {legendPosition !== "bottom" && legendNode}
    <div className={styles.chart} data-scrubbing={scrubbing || undefined} data-loading={loading || undefined}>
      <div ref={plot} className={styles.plot} style={{ height }} role="slider" tabIndex={empty ? -1 : 0} aria-label={`${label}, explore by ${categoryLabel.toLowerCase()}`} aria-orientation="horizontal" aria-valuemin={1} aria-valuemax={Math.max(1, data.length)} aria-valuenow={(index ?? last) + 1} aria-valuetext={valueText}
        onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={event => { if (event.pointerType !== "mouse") {setActive(null);} }} onPointerCancel={() => setActive(null)} onPointerLeave={event => { if (event.pointerType === "mouse") {setActive(null);} }} onKeyDown={onKeyDown} onBlur={() => setActive(null)}
        onFocus={event => { if (event.currentTarget.matches(":focus-visible") && !empty) {setActive(current => current ?? last);} }}>
        <svg className={styles.svg} width="100%" height={height} aria-hidden="true" focusable="false">
          <defs><clipPath id={`${uid}-draw`} clipPathUnits="userSpaceOnUse"><rect ref={clip} x={-8} y={-16} width={0} height={height + 32} /></clipPath></defs>
          <AnimatePresence initial={false}>{steady.ticks.slice(1).map(value => <Gridline key={value} value={value} scale={scale} height={height} />)}</AnimatePresence>
          <line className={styles.baseline} x1={0} x2="100%" y1={height - .5} y2={height - .5} />
          <line ref={crosshair} className={styles.crosshair} y1={TOP - 4} y2={height} />
          <g className={styles.series} clipPath={`url(#${uid}-draw)`}>
            {series.map((line, at) => {
              const singlePoints = singlePointsBySeries.get(line.key) ?? [];
              return <g key={line.key} ref={node => { if (node) {groups.current.set(line.key, node);} else {groups.current.delete(line.key);} }} style={{ "--series": colorOf(line, at) } as CSSProperties}>
                {(line.area ?? at === 0) && <path ref={node => { if (node) {areas.current.set(line.key, node);} else {areas.current.delete(line.key);} }} className={styles.area} data-series={line.key} />}
                <path ref={node => { if (node) {lines.current.set(line.key, node);} else {lines.current.delete(line.key);} }} className={styles.line} data-series={line.key} data-dashed={line.dashed || undefined} />
                {singlePoints.map(([px, pv], singleIdx) => <circle key={`${line.key}-pt-${singleIdx}`} ref={node => { const markerKey = `${line.key}::${singleIdx}`; if (node) {markers.current.set(markerKey, node);} else {markers.current.delete(markerKey);} }} className={styles.pointMarker} data-point-marker="true" data-series={line.key} r={3.5} cx={`${(px * 100).toFixed(1)}%`} cy={fallbackY(pv).toFixed(1)} />)}
              </g>;
            })}
          </g>
          {series.map((line, at) => {
            const missingAtReading = reading ? !isValidNumber(reading.values[line.key]) : false;
            return <circle key={line.key} ref={node => { if (node) {dots.current.set(line.key, node);} else {dots.current.delete(line.key);} }} className={styles.dot} r={4} data-hover-dot="true" data-series={line.key} data-hidden={hidden.includes(line.key) || undefined} data-missing={missingAtReading || undefined} style={{ "--series": colorOf(line, at) } as CSSProperties} />;
          })}
        </svg>
        <motion.div ref={tip} className={styles.tooltip} style={{ x: tipX, y: tipY }} aria-hidden="true">
          <p className={styles.tipTitle}>{activeDatum?.label ?? ""}</p>
          {visible.map(line => <p key={line.key} className={styles.tipRow} style={{ "--series": colorOf(line, series.indexOf(line)) } as CSSProperties}>
            <span className={styles.tipSwatch} data-dashed={line.dashed || undefined} />
            <span className={styles.tipName}>{line.label}</span>
            <span className={styles.tipValue}>{formatMaybe(activeDatum?.values[line.key], line)}</span>
          </p>)}
        </motion.div>
        <AnimatePresence initial={false}>
          {(empty || allHidden) && !loading && <motion.p key={empty ? "empty" : "hidden"} className={styles.message} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: fadeFast }}>{empty ? emptyLabel : emptySelectionLabel}</motion.p>}
          {loading && empty && <motion.span key="skeleton" className={styles.skeleton} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: fadeFast }} aria-hidden="true" />}
        </AnimatePresence>
      </div>
      <div className={styles.gutter} aria-hidden="true">
        <AnimatePresence initial={false}>{steady.ticks.map(value => <TickLabel key={value} value={value} scale={scale} height={height} format={formatTick} />)}</AnimatePresence>
      </div>
      <div className={styles.axis} aria-hidden="true">
        <AnimatePresence initial={false}>
          {picks.map(at => { const share = last > 0 ? at / last : .5; return <motion.span key={`${data[at]!.key}:${data[at]!.axisLabel}`} className={styles.axisLabel} style={{ left: `${share * 100}%`, translateX: `${-share * 100}%` }} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: fadeFast }} transition={{ duration: duration.standard, ease: [...ease.standard] }}>{data[at]!.axisLabel}</motion.span>; })}
        </AnimatePresence>
      </div>
    </div>
    {legendPosition === "bottom" && legendNode}
    <p className={styles.srOnly}>{summary}</p>
    {!empty && <div className={styles.srOnly}><table>
      <caption>{label}</caption>
      <thead><tr><th scope="col">{categoryLabel}</th>{series.map(line => <th key={line.key} scope="col">{line.label}</th>)}</tr></thead>
      <tbody>{srTableRows.map(item => <tr key={item.key}><th scope="row">{item.label}</th>{series.map(line => <td key={line.key}>{formatMaybe(item.values[line.key], line)}</td>)}</tr>)}</tbody>
    </table></div>}
    <p className={styles.srOnly} aria-live="polite" aria-atomic="true">{loading ? "Loading" : ""}</p>
  </figure>;
}

export default LineChart;
