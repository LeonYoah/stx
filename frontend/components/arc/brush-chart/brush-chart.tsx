/*
 * MIT License
 *
 * Copyright (c) 2026 Elia Kuratli
 *
 * This file is from Arc UI (https://uiarc.dev), installed via the public
 * @uiarc shadcn registry (https://uiarc.dev/r/brush-chart.json). Upstream license:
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

import { useEffect, useId, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEvent, type PointerEvent, type Ref } from "react";
import { animate, motion, useInView, useMotionValue, useReducedMotion, useSpring } from "motion/react";
import {
  formatAxisTick as formatTimezoneAxisTick,
  formatDateTimeMinuteTz,
  formatDateTz,
  getZonedDateParts,
  isSameDayInZone,
  isSameYearInZone,
  isValidTimezone,
  resolveDisplayTimezone,
  zonedMidnightMs,
} from "@/lib/timezone";
import { motionTokens } from "../lib/motion-tokens";
import styles from "./brush-chart.module.css";

export interface BrushChartDatum {
  date: Date | number;
  value: number | null | undefined;
}

export interface BrushChartAnnotation {
  date: Date | number;
  label: string;
  description?: string;
}

export interface BrushChartProps {
  data: BrushChartDatum[];
  label: string;
  unit?: string;
  formatValue?: (value: number) => string;
  formatTick?: (value: number) => string;
  formatDate?: (date: Date) => string;
  formatTime?: (date: Date) => string;
  formatAxisTick?: (date: Date, spanMs: number) => string;
  timeZone?: string;
  domain?: [number, number];
  stepMs?: number;
  annotations?: BrushChartAnnotation[];
  range?: [number, number];
  defaultRange?: [number, number];
  onRangeChange?: (range: [number, number]) => void;
  minSpan?: number;
  height?: number;
  overviewHeight?: number;
  emptyLabel?: string;
  ref?: Ref<HTMLElement>;
  className?: string;
}

type Point = { t: number; value: number };
type SmoothPoint = { t: number; value: number; low: number; high: number };
type Drag = { mode: "start" | "end" | "pan" | "new"; pointerX: number; from: [number, number]; anchor: number; moved: boolean };

const DAY = 86_400_000;
const MINUTE = 60_000;
const HOUR = 3_600_000;
const { spring } = motionTokens;
const physical = ({ visualDuration, bounce }: { visualDuration: number; bounce: number }, restDelta = .001) => { const root = (2 * Math.PI) / (visualDuration * 1.2); return { type: "spring" as const, stiffness: root * root, damping: 2 * (1 - bounce) * root, restDelta, restSpeed: restDelta * 2 }; };
const settle = physical(spring.smooth);
const glide = physical(spring.snappy, .01);
const follow = { stiffness: glide.stiffness, damping: glide.damping, restDelta: .01 };
const draw = physical({ visualDuration: .9, bounce: 0 });
const TOP = 28; const GAP = 14; const GRIP = 14;
const compact = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
const grouped = new Intl.NumberFormat("en-US", { maximumFractionDigits: 1 });
const clamp = (value: number, low: number, high: number) => Math.min(high, Math.max(low, value));
const time = (date: Date | number) => typeof date === "number" ? date : date.getTime();
const clean = (value: number) => Number(value.toPrecision(12));

function niceTop(high: number) {
  const hi = Math.max(high, 1); const magnitude = 10 ** Math.floor(Math.log10(hi / 4));
  for (const factor of [1, 2, 2.5, 5, 10]) { const step = factor * magnitude; const top = Math.ceil(hi / step) * step; if (top / step <= 4 + 1e-9) {return { top: clean(top), step: clean(step) };} }
  return { top: hi, step: hi / 4 };
}

function addUtcDays(year: number, month: number, day: number, delta: number) {
  const d = new Date(Date.UTC(year, month - 1, day + delta));
  return { year: d.getUTCFullYear(), month: d.getUTCMonth() + 1, day: d.getUTCDate() };
}

export function buildBrushTimeTicks(
  start: number,
  end: number,
  width: number,
  options: {
    timeZone?: string;
    formatTime?: (date: Date) => string;
    formatAxisTick?: (date: Date, spanMs: number) => string;
  } = {},
) {
  const span = end - start;
  if (!width || !Number.isFinite(span) || span <= 0) {return [];}
  const zone = isValidTimezone(options.timeZone) ? options.timeZone : resolveDisplayTimezone();
  const sameDay = isSameDayInZone(start, end, zone);
  const crossYear = !isSameYearInZone(start, end, zone);
  const slotWidth = span < DAY && sameDay ? 76 : 96;
  const room = Math.max(2, Math.floor(width / slotWidth));
  const labelFor = (t: number) => {
    if (options.formatAxisTick) {return options.formatAxisTick(new Date(t), span);}
    if (span < DAY && sameDay && options.formatTime) {return options.formatTime(new Date(t));}
    return formatTimezoneAxisTick(t, span, { timeZone: zone, sameDay, crossYear });
  };

  if (span < DAY) {
    const steps = [MINUTE, 5 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR];
    const step = steps.find(size => span / size <= room) ?? steps[steps.length - 1]!;
    const ticks: { t: number; label: string }[] = [];
    const startParts = getZonedDateParts(start, zone);
    const origin = startParts && step >= 2 * HOUR
      ? zonedMidnightMs(startParts.year, startParts.month, startParts.day, zone)
      : 0;
    const firstK = Math.ceil((start - origin) / step);
    for (let k = firstK; ; k++) {
      const t = origin + k * step;
      if (t > end) {break;}
      if (t >= start) {ticks.push({ t, label: labelFor(t) });}
    }
    if (ticks.length) {return ticks;}
  }

  const startParts = getZonedDateParts(start, zone);
  if (!startParts) {return [];}

  for (const days of [1, 2, 7, 14]) {
    if (span / (days * DAY) > room) {continue;}
    const ticks: { t: number; label: string }[] = [];
    let cursor = { year: startParts.year, month: startParts.month, day: startParts.day };
    let t = zonedMidnightMs(cursor.year, cursor.month, cursor.day, zone);
    if (t < start) {
      cursor = addUtcDays(cursor.year, cursor.month, cursor.day, 1);
      t = zonedMidnightMs(cursor.year, cursor.month, cursor.day, zone);
    }
    if (days >= 7) {
      while (new Date(Date.UTC(cursor.year, cursor.month - 1, cursor.day)).getUTCDay() !== 1) {
        cursor = addUtcDays(cursor.year, cursor.month, cursor.day, 1);
        t = zonedMidnightMs(cursor.year, cursor.month, cursor.day, zone);
      }
    }
    while (t <= end) {
      ticks.push({ t, label: labelFor(t) });
      cursor = addUtcDays(cursor.year, cursor.month, cursor.day, days);
      t = zonedMidnightMs(cursor.year, cursor.month, cursor.day, zone);
    }
    return ticks;
  }

  for (const months of [1, 2, 3, 6, 12]) {
    if (span / (months * 30.44 * DAY) > room) {continue;}
    const ticks: { t: number; label: string }[] = [];
    let y = startParts.year;
    let m = startParts.month + (startParts.day > 1 || startParts.hour > 0 || startParts.minute > 0 ? 1 : 0);
    for (;;) {
      y += Math.floor((m - 1) / 12);
      m = ((m - 1) % 12) + 1;
      const t = zonedMidnightMs(y, m, 1, zone);
      if (t > end) {break;}
      if ((m - 1) % months === 0 && t >= start) {ticks.push({ t, label: labelFor(t) });}
      m += 1;
    }
    return ticks;
  }

  const ticks: { t: number; label: string }[] = [];
  for (let y = startParts.year + 1; ; y++) {
    const t = zonedMidnightMs(y, 1, 1, zone);
    if (t > end) {break;}
    if (t >= start) {ticks.push({ t, label: labelFor(t) });}
  }
  return ticks;
}

function lowerBound(points: Point[], t: number) {
  let low = 0; let high = points.length;
  while (low < high) { const middle = (low + high) >> 1; if (points[middle]!.t < t) {low = middle + 1;} else {high = middle;} }
  return low;
}

function splitIntoRuns(raw: BrushChartDatum[], stepMs?: number): { points: Point[]; runs: Point[][] } {
  const validWithBreaks: (Point | null)[] = raw.map(item => {
    const t = time(item.date);
    return Number.isFinite(t) && typeof item.value === "number" && Number.isFinite(item.value)
      ? { t, value: item.value }
      : null;
  });
  const points = validWithBreaks.filter((item): item is Point => item !== null);
  let gapThreshold = Infinity;
  if (stepMs && stepMs > 0) {
    gapThreshold = stepMs * 2.5;
  } else if (points.length >= 4) {
    const deltas: number[] = [];
    for (let i = 1; i < points.length; i++) {
      const d = points[i]!.t - points[i - 1]!.t;
      if (d > 0) {deltas.push(d);}
    }
    if (deltas.length > 0) {
      deltas.sort((a, b) => a - b);
      gapThreshold = deltas[Math.floor(deltas.length / 2)]! * 4;
    }
  }

  const runs: Point[][] = [];
  let current: Point[] = [];
  const flush = () => {
    if (current.length > 0) {
      runs.push(current);
      current = [];
    }
  };
  for (const item of validWithBreaks) {
    if (!item) {
      flush();
      continue;
    }
    if (current.length > 0 && item.t - current[current.length - 1]!.t > gapThreshold) {
      flush();
    }
    current.push(item);
  }
  flush();
  return { points, runs };
}

function smoothRun(run: Point[]): SmoothPoint[] {
  const around = <T,>(index: number, read: (at: number) => T) => {
    const out: T[] = [];
    for (let at = Math.max(0, index - 3); at <= Math.min(run.length - 1, index + 3); at++) {out.push(read(at));}
    return out;
  };
  const raw = run.map((_, index) => {
    const values = around(index, at => run[at]!.value);
    return { value: values.reduce((sum, value) => sum + value, 0) / values.length, low: Math.min(...values), high: Math.max(...values) };
  });
  return run.map((point, index) => {
    const near = around(index, (at): [number, number] => [raw[at]!.low, raw[at]!.high]);
    return {
      t: point.t,
      value: raw[index]!.value,
      low: near.reduce((sum, [low]) => sum + low, 0) / near.length,
      high: near.reduce((sum, [, high]) => sum + high, 0) / near.length,
    };
  });
}

function linePath(points: Point[], from: number, to: number, x: (t: number) => number, y: (value: number) => number, width: number) {
  const slice = points.slice(Math.max(0, from), Math.min(points.length, to));
  if (slice.length < 2) {return "";}
  const parts: string[] = [];
  if (slice.length <= width * 2) { for (const point of slice) {parts.push(`${x(point.t).toFixed(1)},${y(point.value).toFixed(1)}`);} }
  else {
    let column = -1; let low: Point | null = null; let high: Point | null = null;
    const flush = () => { if (!low || !high) {return;} const pair = low.t < high.t ? [low, high] : [high, low]; for (const point of pair) {parts.push(`${x(point.t).toFixed(1)},${y(point.value).toFixed(1)}`);} };
    for (const point of slice) {
      const at = Math.floor(x(point.t));
      if (at !== column) { flush(); column = at; low = high = point; continue; }
      if (point.value < low!.value) {low = point;}
      if (point.value > high!.value) {high = point;}
    }
    flush();
  }
  return `M${parts.join("L")}`;
}

function buildMultiRunPaths(
  runs: Point[][],
  start: number,
  end: number,
  x: (t: number) => number,
  y: (value: number) => number,
  width: number,
  bottomY: number,
) {
  const lineParts: string[] = [];
  const areaParts: string[] = [];
  const singlePoints: Point[] = [];
  for (const run of runs) {
    if (run.length === 0) {continue;}
    if (run.length === 1) {
      const pt = run[0]!;
      if (pt.t >= start && pt.t <= end) {singlePoints.push(pt);}
      continue;
    }
    if (run[run.length - 1]!.t < start || run[0]!.t > end) {continue;}
    const from = Math.max(0, lowerBound(run, start) - 1);
    const to = Math.min(run.length, lowerBound(run, end) + 1);
    const slice = run.slice(from, to);
    if (slice.length === 1) {
      const pt = slice[0]!;
      if (pt.t >= start && pt.t <= end) {singlePoints.push(pt);}
      continue;
    }
    const seg = linePath(run, from, to, x, y, width);
    if (seg) {
      lineParts.push(seg);
      areaParts.push(`${seg}L${x(slice[slice.length - 1]!.t).toFixed(1)},${bottomY}L${x(slice[0]!.t).toFixed(1)},${bottomY}Z`);
    }
  }
  return { line: lineParts.join(" "), area: areaParts.join(" "), singlePoints };
}

const subscribeNothing = () => () => {};
function useReducedMotionSafe() {
  const hydrated = useSyncExternalStore(subscribeNothing, () => true, () => false);
  return !!useReducedMotion() && hydrated;
}

function useWidth<T extends HTMLElement>() {
  const node = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const element = node.current;
    if (!element) {return;}
    setWidth(element.clientWidth);
    if (typeof ResizeObserver === "undefined") {return;}
    const observer = new ResizeObserver(() => setWidth(element.clientWidth));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return [node, width] as const;
}

export function BrushChart({ data, label, unit = "", formatValue = value => grouped.format(value), formatTick = value => compact.format(value), formatDate, formatTime, formatAxisTick, timeZone, domain, stepMs, annotations = [], range, defaultRange, onRangeChange, minSpan = 7 * DAY, height = 240, overviewHeight = 52, emptyLabel = "No data yet", ref, className }: BrushChartProps) {
  const reduced = useReducedMotionSafe();
  const uid = `brush${useId().replace(/[^a-zA-Z0-9_-]/g, "")}`;
  const figure = useRef<HTMLElement>(null);
  const tip = useRef<HTMLDivElement>(null);
  useImperativeHandle(ref, () => figure.current as HTMLElement);
  const inView = useInView(figure, { once: true, amount: .3 });
  const [plot, width] = useWidth<HTMLDivElement>();
  const [strip, stripWidth] = useWidth<HTMLDivElement>();

  const effectiveZone = isValidTimezone(timeZone) ? timeZone : resolveDisplayTimezone();
  const formatDateSafe = formatDate ?? ((date: Date) => formatDateTimeMinuteTz(date.getTime(), { timeZone: effectiveZone }));
  const formatShortDate = (ts: number) => formatDateTz(ts, { timeZone: effectiveZone });

  const { points, runs } = useMemo(() => splitIntoRuns(data, stepMs), [data, stepMs]);
  const smoothRuns = useMemo(() => runs.map(smoothRun), [runs]);
  const smooth = useMemo(() => smoothRuns.flat(), [smoothRuns]);
  const events = useMemo(() => annotations.map(item => ({ ...item, t: time(item.date) })).sort((a, b) => a.t - b.t), [annotations]);
  const empty = points.length === 0;

  const hasValidDomain = domain !== undefined && Number.isFinite(domain[0]) && Number.isFinite(domain[1]) && domain[1] > domain[0];
  let first = 0;
  let lastT = 1;
  if (hasValidDomain) {
    first = domain[0];
    lastT = domain[1];
  } else if (points.length >= 2) {
    first = points[0]!.t;
    lastT = points[points.length - 1]!.t;
    if (lastT <= first) {
      first -= MINUTE;
      lastT += MINUTE;
    }
  } else if (points.length === 1) {
    first = points[0]!.t - MINUTE;
    lastT = points[0]!.t + MINUTE;
  }
  const whole: [number, number] = [first, lastT];
  const fit = ([s0, e0]: [number, number]): [number, number] => {
    const spanLimit = Math.max(1, lastT - first);
    const span = clamp(e0 - s0, Math.min(minSpan, spanLimit), spanLimit);
    const s = clamp(s0, first, lastT - span);
    return [s, s + span];
  };

  const [view, setView] = useState<[number, number]>(() => range ?? defaultRange ?? whole);
  const viewRef = useRef(view);
  const prevWholeRef = useRef<[number, number]>(whole);
  const flight = useRef<{ stop: () => void } | null>(null);
  const place = (next: [number, number]) => { viewRef.current = next; setView(next); };
  const glideTo = (next: [number, number]) => {
    flight.current?.stop();
    const from = viewRef.current;
    if (reduced) { place(next); return; }
    flight.current = animate(0, 1, { ...settle, onUpdate: t => place([from[0] + (next[0] - from[0]) * t, from[1] + (next[1] - from[1]) * t]) });
  };
  const commit = (next: [number, number], smoothMove: boolean) => {
    const target = fit(next);
    if (smoothMove) {glideTo(target);} else { flight.current?.stop(); place(target); }
    onRangeChange?.(target);
  };
  const rangeKey = range ? `${range[0]}:${range[1]}` : "";
  useEffect(() => {
    if (!range || empty) {return;}
    const target = fit(range); const now = viewRef.current;
    if (Math.abs(target[0] - now[0]) + Math.abs(target[1] - now[1]) > 1000) {glideTo(target);}
  }, [rangeKey, empty]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (empty) {return;}
    const [prevFirst, prevLast] = prevWholeRef.current;
    if (prevFirst !== first || prevLast !== lastT) {
      prevWholeRef.current = [first, lastT];
      if (!range) {
        flight.current?.stop();
        place([first, lastT]);
        return;
      }
    }
    const target = fit(viewRef.current);
    if (target[0] !== viewRef.current[0] || target[1] !== viewRef.current[1]) {place(target);}
  }, [first, lastT, empty]); // eslint-disable-line react-hooks/exhaustive-deps

  const [start, end] = view;
  const span = Math.max(1, end - start);
  const from = lowerBound(points, start);
  const to = lowerBound(points, end + 1);
  let peak = 0;
  for (let index = Math.max(0, from - 1); index < Math.min(points.length, to + 1); index++) {
    peak = Math.max(peak, points[index]!.value);
  }
  const scale = niceTop(peak * 1.04);

  const [top, setTop] = useState(scale.top);
  const topFlight = useRef<{ stop: () => void } | null>(null);
  const aimed = useRef(scale.top);
  useEffect(() => {
    if (aimed.current === scale.top) {return;}
    aimed.current = scale.top;
    topFlight.current?.stop();
    if (reduced) {return;}
    topFlight.current = animate(top, scale.top, { ...settle, onUpdate: setTop });
  }, [reduced, scale.top]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => () => { flight.current?.stop(); topFlight.current?.stop(); }, []);

  const plotH = height;
  const x = (t: number) => ((t - start) / span) * width;
  const topNow = reduced ? scale.top : top;
  const y = (value: number) => TOP + (1 - value / (topNow || 1)) * (plotH - TOP);
  const plotPaths = !empty && width
    ? buildMultiRunPaths(runs, start, end, x, y, width, plotH)
    : { line: "", area: "", singlePoints: !empty ? runs.filter(r => r.length === 1).map(r => r[0]!).filter(pt => pt.t >= start && pt.t <= end) : [] };
  const trendPaths = !empty && width
    ? buildMultiRunPaths(smoothRuns.map(run => run.map(pt => ({ t: pt.t, value: pt.value }))), start, end, x, y, width * 4, plotH)
    : { line: "", area: "", singlePoints: [] };
  const band = useMemo(() => {
    if (!width || empty) {return "";}
    const parts: string[] = [];
    for (const run of smoothRuns) {
      if (run.length < 2 || run[run.length - 1]!.t < start || run[0]!.t > end) {continue;}
      const f = Math.max(0, lowerBound(run, start) - 1);
      const tEnd = Math.min(run.length, lowerBound(run, end) + 1);
      const upper = linePath(run.map(pt => ({ t: pt.t, value: pt.high })), f, tEnd, x, y, width * 4);
      const lower = linePath(run.map(pt => ({ t: pt.t, value: pt.low })), f, tEnd, x, y, width * 4);
      if (upper && lower) {
        parts.push(`${upper}L${lower.slice(1).split("L").reverse().join("L")}Z`);
      }
    }
    return parts.join(" ");
  }, [smoothRuns, start, end, width, empty, topNow]); // eslint-disable-line react-hooks/exhaustive-deps

  const pxPerPoint = empty || points.length < 2 ? width || 100 : (width * (lastT - first)) / (points.length - 1) / span;
  const detail = points.length < 2 ? 1 : clamp((pxPerPoint - 2.75) / 1.5, 0, 1);
  const ticks = scale.top > 0 ? Array.from({ length: Math.round(scale.top / scale.step) + 1 }, (_, index) => clean(index * scale.step)) : [];
  const xTicks = width && !empty
    ? buildBrushTimeTicks(start, end, width, { timeZone: effectiveZone, formatTime, formatAxisTick })
    : [];

  const ox = (t: number) => ((t - first) / (lastT - first || 1)) * stripWidth;
  const overview = useMemo(() => {
    if (!stripWidth || empty) {return { line: "", area: "", singlePoints: [] as { t: number; x: number; y: number }[], marks: [] as { t: number; x: number; y: number }[] };}
    const max = niceTop(smooth.reduce((m, point) => Math.max(m, point.value), 0)).top || 1;
    const oy = (value: number) => 4 + (1 - value / max) * (overviewHeight - 4);
    const built = buildMultiRunPaths(
      smoothRuns.map(run => run.map(pt => ({ t: pt.t, value: pt.value }))),
      first,
      lastT,
      ox,
      oy,
      stripWidth * 4,
      overviewHeight,
    );
    const singlePoints = built.singlePoints.map(pt => ({ t: pt.t, x: ox(pt.t), y: oy(pt.value) }));
    const marks = events.map(event => {
      const at = clamp(lowerBound(smooth, event.t), 0, Math.max(0, smooth.length - 1));
      return { t: event.t, x: ox(event.t), y: oy(smooth[at]?.value ?? 0) };
    });
    return { line: built.line, area: built.area, singlePoints, marks };
  }, [smooth, smoothRuns, events, stripWidth, overviewHeight, empty, first, lastT]); // eslint-disable-line react-hooks/exhaustive-deps
  const wx0 = ox(start); const wx1 = ox(end);

  const drawn = useMotionValue(0);
  const [reveal, setReveal] = useState(0);
  useEffect(() => {
    if (empty) {return;}
    if (reduced) { drawn.jump(1); return; }
    if (!inView || drawn.get() >= 1) {return;}
    const controls = animate(drawn, 1, { ...draw, onUpdate: setReveal });
    return () => controls.stop();
  }, [drawn, empty, inView, reduced]);

  const [active, setActive] = useState<number | null>(null);
  const [hoverEvent, setHoverEvent] = useState<number | null>(null);
  const hasVisiblePoints = to > from;
  const index = active !== null && hasVisiblePoints && active >= from && active < to ? active : null;
  const nearest = (clientX: number) => {
    const rect = plot.current?.getBoundingClientRect();
    if (!rect?.width || empty || !hasVisiblePoints) {return null;}
    if (points.length === 1) {return from < to ? 0 : null;}
    const t = start + ((clientX - rect.left) / rect.width) * span;
    const at = clamp(lowerBound(points, t), Math.max(1, from), to - 1);
    const prevIdx = Math.max(from, at - 1);
    return t - points[prevIdx]!.t < points[at]!.t - t ? prevIdx : at;
  };
  const cx = index === null ? 0 : x(points[index]!.t);
  const cy = index === null ? 0 : y(smooth[index]!.value + (points[index]!.value - smooth[index]!.value) * detail);
  const eventAt = index === null ? null : events.find(event => Math.abs(event.t - points[index]!.t) < DAY / 2) ?? null;
  const shownEvent = hoverEvent !== null ? events[hoverEvent] : null;
  const tipX = useMotionValue(0); const tipY = useMotionValue(0);
  const tipSpringX = useSpring(tipX, follow); const tipSpringY = useSpring(tipY, follow);
  const tipOn = index !== null || shownEvent !== null;
  const wasOn = useRef(false);
  useLayoutEffect(() => {
    const bubble = tip.current;
    if (!tipOn || !bubble || !width) { wasOn.current = false; return; }
    const ax = shownEvent ? x(shownEvent.t) : cx; const ay = shownEvent ? TOP : cy;
    const tw = bubble.offsetWidth; const th = bubble.offsetHeight;
    let left = ax + GAP;
    if (left + tw > width) {left = ax - GAP - tw;}
    let topY = ay - th - GAP;
    if (topY < 0) {topY = ay + GAP;}
    tipX.set(clamp(left, 0, Math.max(0, width - tw))); tipY.set(clamp(topY, 0, Math.max(0, plotH - th)));
    if (!wasOn.current || reduced) { tipSpringX.jump(tipX.get()); tipSpringY.jump(tipY.get()); }
    wasOn.current = true;
  });

  const onPlotMove = (event: PointerEvent<HTMLDivElement>) => { if (event.pointerType === "mouse" || event.buttons) {setActive(nearest(event.clientX));} };
  const onPlotKey = (event: KeyboardEvent<HTMLDivElement>) => {
    if (empty || !hasVisiblePoints) {return;}
    if (event.key === "Escape" && index !== null) { event.preventDefault(); setActive(null); return; }
    const current = index ?? to - 1; const page = Math.max(1, Math.round((to - from) / 8));
    const next = ({ ArrowLeft: current - 1, ArrowRight: index === null ? to - 1 : current + 1, PageDown: current - page, PageUp: current + page, Home: from, End: to - 1 } as Record<string, number>)[event.key];
    if (next === undefined) {return;}
    event.preventDefault();
    setActive(clamp(next, from, to - 1));
  };

  const drag = useRef<Drag | null>(null);
  const toTime = (clientX: number) => { const rect = strip.current?.getBoundingClientRect(); return rect?.width ? first + clamp((clientX - rect.left) / rect.width, 0, 1) * (lastT - first) : first; };
  const onStripDown = (event: PointerEvent<HTMLDivElement>) => {
    if (empty || event.button > 0) {return;}
    const rect = strip.current!.getBoundingClientRect(); const px = event.clientX - rect.left;
    const mode: Drag["mode"] = Math.abs(px - wx0) <= GRIP && px <= (wx0 + wx1) / 2 ? "start" : Math.abs(px - wx1) <= GRIP ? "end" : px > wx0 && px < wx1 ? "pan" : "new";
    drag.current = { mode, pointerX: event.clientX, from: viewRef.current, anchor: toTime(event.clientX), moved: false };
    event.currentTarget.setPointerCapture?.(event.pointerId);
    flight.current?.stop();
  };
  const onStripMove = (event: PointerEvent<HTMLDivElement>) => {
    const current = drag.current;
    if (!current) {return;}
    if (!current.moved && Math.abs(event.clientX - current.pointerX) < 3) {return;}
    current.moved = true;
    const t = toTime(event.clientX); const shift = t - current.anchor;
    const [s, e] = current.from; const least = Math.min(minSpan, lastT - first);
    const next: [number, number] = current.mode === "pan" ? [s + shift, e + shift]
      : current.mode === "start" ? [clamp(t, first, e - least), e]
      : current.mode === "end" ? [s, clamp(t, s + least, lastT)]
      : [Math.min(current.anchor, t), Math.max(current.anchor, t)];
    if (current.mode === "new" && next[1] - next[0] < least) { if (t >= current.anchor) {next[1] = next[0] + least;} else {next[0] = next[1] - least;} }
    commit(next, false);
  };
  const onStripUp = () => {
    const current = drag.current;
    drag.current = null;
    if (!current || current.moved || current.mode !== "new") {return;}
    const half = (viewRef.current[1] - viewRef.current[0]) / 2;
    commit([current.anchor - half, current.anchor + half], true);
  };
  const reset = () => commit(whole, true);

  const stepSize = Math.max(DAY, (lastT - first) / Math.max(1, points.length - 1));
  const onHandleKey = (event: KeyboardEvent<HTMLDivElement>, edge: "start" | "end" | "window") => {
    const [s, e] = viewRef.current; const win = e - s;
    const big = event.shiftKey || event.key.startsWith("Page");
    const delta = ({ ArrowLeft: -1, ArrowDown: -1, PageDown: -1, ArrowRight: 1, ArrowUp: 1, PageUp: 1 } as Record<string, number>)[event.key];
    let next: [number, number] | null = null;
    if (event.key === "Escape" || event.key === "0") {next = whole;}
    else if (edge === "window" && (event.key === "+" || event.key === "=")) {next = [s + win / 4, e - win / 4];}
    else if (edge === "window" && (event.key === "-" || event.key === "_")) {next = [s - win / 2, e + win / 2];}
    else if (event.key === "Home") {next = edge === "end" ? [s, s + Math.min(minSpan, lastT - first)] : [first, edge === "window" ? first + win : e];}
    else if (event.key === "End") {next = edge === "start" ? [e - Math.min(minSpan, lastT - first), e] : [edge === "window" ? lastT - win : s, lastT];}
    else if (delta) {
      const move = delta * (edge === "window" ? win * (big ? .5 : .1) : stepSize * (big ? 10 : 1));
      next = edge === "window" ? [s + move, e + move] : edge === "start" ? [Math.min(s + move, e - minSpan), e] : [s, Math.max(e + move, s + minSpan)];
    }
    if (!next) {return;}
    event.preventDefault();
    commit(next, false);
  };

  const format = (value: number) => `${formatValue(value)}${unit ? ` ${unit}` : ""}`;
  const reading = index === null ? null : points[index];
  const previous = index !== null && index >= 7 ? points[index - 7] : null;
  const change = reading && previous && previous.value ? (reading.value - previous.value) / previous.value : null;
  const windowText = `${formatShortDate(start)} to ${formatShortDate(end)}`;
  const inWindow = events.filter(event => event.t >= start && event.t <= end);
  const labelled = new Map<number, boolean>();
  let edge = -Infinity;
  inWindow.forEach((event, at) => {
    const px = x(event.t); const w = event.label.length * 6.2 + 4; const next = at + 1 < inWindow.length ? x(inWindow[at + 1]!.t) - 10 : width;
    if (px + 14 >= edge && px + 14 + w <= next) { labelled.set(event.t, false); edge = px + 14 + w + 8; return; }
    if (px - 14 - w >= Math.max(0, edge) && (at === 0 || px - 14 - w >= x(inWindow[at - 1]!.t) + 12)) { labelled.set(event.t, true); edge = px + 12; return; }
    edge = Math.max(edge, px + 12);
  });
  const announce = reading ? `${formatDateSafe(new Date(reading.t))}, ${format(reading.value)}${eventAt ? `. ${eventAt.label}` : ""}` : "";
  const summary = empty ? `${label}. ${emptyLabel}.` : `${label}, ${formatShortDate(first)} to ${formatShortDate(lastT)}. Showing ${windowText}.`;

  return <figure ref={figure} className={[styles.figure, className].filter(Boolean).join(" ")} aria-label={label}>
    <div className={styles.chart} data-active={tipOn || undefined}>
      <div ref={plot} className={styles.plot} style={{ height: plotH }} role="group" tabIndex={empty ? -1 : 0} aria-roledescription="chart" aria-label={`${label}, ${windowText}. Use left and right arrows to read values.`}
        onPointerMove={onPlotMove} onPointerDown={event => { if (event.pointerType !== "mouse") { event.currentTarget.setPointerCapture?.(event.pointerId); setActive(nearest(event.clientX)); } }}
        onPointerUp={event => { if (event.pointerType !== "mouse") {setActive(null);} }} onPointerCancel={() => setActive(null)} onPointerLeave={event => { if (event.pointerType === "mouse") {setActive(null);} }}
        onKeyDown={onPlotKey} onBlur={() => setActive(null)} onDoubleClick={reset} onFocus={event => { if (event.currentTarget.matches(":focus-visible") && !empty && hasVisiblePoints) {setActive(current => current ?? to - 1);} }}>
        <svg className={styles.svg} width="100%" height={plotH} aria-hidden="true" focusable="false">
          <defs><clipPath id={`${uid}-plot`}><rect x={0} y={-8} width={Math.max(0, width * (reduced ? 1 : reveal))} height={plotH + 16} /></clipPath></defs>
          {ticks.slice(1).map(value => <line key={value} className={styles.grid} x1={0} x2="100%" y1={Math.round(y(value)) + .5} y2={Math.round(y(value)) + .5} />)}
          <line className={styles.baseline} x1={0} x2="100%" y1={plotH - .5} y2={plotH - .5} />
          {inWindow.map(event => <line key={event.t} className={styles.eventRule} x1={Math.round(x(event.t)) + .5} x2={Math.round(x(event.t)) + .5} y1={TOP - 10} y2={plotH} data-active={shownEvent?.t === event.t || eventAt?.t === event.t || undefined} />)}
          <g clipPath={`url(#${uid}-plot)`}>
            <path className={styles.band} d={band} style={{ opacity: 1 - detail }} />
            <path className={styles.area} d={plotPaths.area} style={{ opacity: detail }} />
            <path className={styles.trend} d={trendPaths.line} style={{ opacity: 1 - detail }} />
            <path className={styles.line} d={plotPaths.line} style={{ opacity: detail }} />
            {plotPaths.singlePoints.map(pt => (
              <circle
                key={pt.t}
                className={styles.pointMarker}
                data-point-marker="true"
                cx={width ? x(pt.t).toFixed(1) : `${(((pt.t - start) / span) * 100).toFixed(1)}%`}
                cy={y(pt.value).toFixed(1)}
                r={3.5}
              />
            ))}
          </g>
          <line className={styles.crosshair} x1={Math.round(cx) + .5} x2={Math.round(cx) + .5} y1={TOP - 10} y2={plotH} />
          <circle className={styles.dot} cx={cx} cy={cy} r={4} />
        </svg>
        {inWindow.map(event => { const px = x(event.t); const i = events.indexOf(event); return <span key={event.t} className={styles.event} style={{ left: px }} data-labelled={labelled.has(event.t) || undefined} data-flip={labelled.get(event.t) || undefined} data-active={shownEvent?.t === event.t || eventAt?.t === event.t || undefined} aria-hidden="true"
          onPointerEnter={() => setHoverEvent(i)} onPointerLeave={() => setHoverEvent(null)} onPointerDown={event => event.stopPropagation()}>
          <span className={styles.eventDot} />
          <span className={styles.eventLabel}>{event.label}</span>
        </span>; })}
        <motion.div ref={tip} className={styles.tooltip} style={{ x: reduced ? tipX : tipSpringX, y: reduced ? tipY : tipSpringY }} aria-hidden="true">
          {shownEvent ? <>
            <p className={styles.tipTitle}>{formatDateSafe(new Date(shownEvent.t))}</p>
            <p className={styles.tipValue}>{shownEvent.label}</p>
            {shownEvent.description && <p className={styles.tipNote}>{shownEvent.description}</p>}
          </> : reading ? <>
            <p className={styles.tipTitle}>{formatDateSafe(new Date(reading.t))}</p>
            <p className={styles.tipValue}>{format(reading.value)}</p>
            {detail < 1 && index !== null && <p className={styles.tipNote}>{`${formatValue(Math.round(smooth[index]!.value))} seven day average`}</p>}
            {change !== null && <p className={styles.tipNote}>{`${change >= 0 ? "+" : "\u2212"}${Math.abs(change * 100).toFixed(1)}% vs a week earlier`}</p>}
            {eventAt && <p className={styles.tipEvent}><span className={styles.tipEventDot} />{eventAt.label}</p>}
          </> : null}
        </motion.div>
        {empty && <p className={styles.message}>{emptyLabel}</p>}
      </div>
      <div className={styles.gutter} aria-hidden="true">
        {ticks.map(value => <span key={value} className={styles.tick} style={{ top: y(value) }}>{formatTick(value)}</span>)}
      </div>
      <div className={styles.axis} aria-hidden="true">
        {xTicks.map(tick => { const px = x(tick.t); return <span key={tick.t} className={styles.axisLabel} style={{ left: px, translate: `${px < 24 ? 0 : px > width - 24 ? -100 : -50}% 0` }}>{tick.label}</span>; })}
      </div>
      <div ref={strip} className={styles.strip} style={{ height: overviewHeight }} onPointerDown={onStripDown} onPointerMove={onStripMove} onPointerUp={onStripUp} onPointerCancel={() => { drag.current = null; }} onDoubleClick={reset}>
        <svg className={styles.svg} width="100%" height={overviewHeight} aria-hidden="true" focusable="false">
          <defs><clipPath id={`${uid}-window`}><rect x={wx0} y={-2} width={Math.max(0, wx1 - wx0)} height={overviewHeight + 4} /></clipPath></defs>
          <path className={styles.overviewArea} d={overview.area} />
          <path className={styles.overviewLine} d={overview.line} />
          {overview.singlePoints.map(pt => <circle key={`ov-${pt.t}`} className={styles.overviewPoint} cx={pt.x.toFixed(1)} cy={pt.y.toFixed(1)} r={2} />)}
          <g clipPath={`url(#${uid}-window)`}>
            <path className={styles.overviewAreaIn} d={overview.area} />
            <path className={styles.overviewLineIn} d={overview.line} />
            {overview.singlePoints.map(pt => <circle key={`ovin-${pt.t}`} className={styles.overviewPointIn} cx={pt.x.toFixed(1)} cy={pt.y.toFixed(1)} r={2} />)}
          </g>
          {overview.marks.map(mark => <circle key={mark.t} className={styles.overviewEvent} cx={mark.x} cy={mark.y} r={2.5} />)}
        </svg>
        {!empty && <>
          <div className={styles.shade} data-edge="start" style={{ left: 0, width: Math.max(0, wx0) }} />
          <div className={styles.shade} data-edge="end" style={{ left: wx1, right: 0 }} />
          <div className={styles.window} style={{ left: wx0, width: Math.max(0, wx1 - wx0) }} role="slider" tabIndex={0} aria-label={`${label} window`} aria-roledescription="range window" aria-valuemin={first} aria-valuemax={lastT} aria-valuenow={Math.round(start)} aria-valuetext={windowText} onKeyDown={event => onHandleKey(event, "window")} />
          <div className={styles.handle} style={{ left: wx0 }} role="slider" tabIndex={0} aria-label="Window start" aria-valuemin={first} aria-valuemax={Math.round(end)} aria-valuenow={Math.round(start)} aria-valuetext={formatShortDate(start)} onKeyDown={event => onHandleKey(event, "start")}><span className={styles.grip} /></div>
          <div className={styles.handle} style={{ left: wx1 }} role="slider" tabIndex={0} aria-label="Window end" aria-valuemin={Math.round(start)} aria-valuemax={lastT} aria-valuenow={Math.round(end)} aria-valuetext={formatShortDate(end)} onKeyDown={event => onHandleKey(event, "end")}><span className={styles.grip} /></div>
        </>}
      </div>
    </div>
    <p className={styles.srOnly} aria-live="polite" aria-atomic="true">{announce}</p>
    <p className={styles.srOnly}>{summary}</p>
    {!empty && <div className={styles.srOnly}><table>
      <caption>{`${label}, ${windowText}`}</caption>
      <thead><tr><th scope="col">Date</th><th scope="col">{label}</th><th scope="col">Event</th></tr></thead>
      <tbody>{points.slice(lowerBound(points, start), lowerBound(points, end + 1)).map(point => { const event = events.find(item => Math.abs(item.t - point.t) < DAY / 2); return <tr key={point.t}><th scope="row">{formatDateSafe(new Date(point.t))}</th><td>{format(point.value)}</td><td>{event ? `${event.label}${event.description ? `. ${event.description}` : ""}` : ""}</td></tr>; })}</tbody>
    </table></div>}
  </figure>;
}

export default BrushChart;
