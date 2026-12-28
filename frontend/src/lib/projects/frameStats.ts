// ── Frame-filter statistics ──────────────────────────────────────────────────
// Which subs the stacking form's "keep the best N%" filters leave out, and how
// the subs are spread, from the stacker's own measurements. The rules are
// eirin-stack's (stacker/src/register.rs: compute_wfwhm, quality_cuts), so the
// form shows the cut the stack will make. Frames are filtered per set: a
// nightly project filters each night on its own.

import type { FrameStat } from "$models/app";

/** Payload of the "framestats:progress" event (internal/app.FrameStatsProgress). */
export interface FrameStatsProgress {
  projectFolder: string;
  frames: FrameStat[];
}

export type Metric = "roundness" | "wfwhm" | "background" | "stars";
export const METRICS: readonly Metric[] = ["roundness", "wfwhm", "background", "stars"];

/** Metrics where a higher value is a better frame. */
const HIGH_IS_GOOD: Record<Metric, boolean> = {
  roundness: true,
  wfwhm: false,
  background: false,
  stars: true,
};

export type Keep = Record<Metric, number>;

export interface MeasuredFrame {
  set: string;
  values: Record<Metric, number>;
}

/** The frames with their wFWHM: the FWHM, up to doubled for frames with few stars. */
export function withWeightedFwhm(stats: readonly FrameStat[]): MeasuredFrame[] {
  const most: Record<string, number> = {};
  for (const f of stats) most[f.set] = Math.max(most[f.set] ?? 1, f.regStars);
  return stats.map((f) => {
    const share = Math.min(1, Math.max(0.05, f.regStars / most[f.set]));
    return {
      set: f.set,
      values: {
        roundness: f.roundness,
        wfwhm: f.fwhm * (2 - share),
        background: f.background,
        stars: f.stars,
      },
    };
  });
}

/** The worst value kept when keeping the best `pct`% of `values`; null = no filter. */
export function cutValue(values: readonly number[], pct: number, metric: Metric): number | null {
  if (!values.length || !(pct > 0 && pct < 100)) return null;
  const sorted = [...values].sort((a, b) => (HIGH_IS_GOOD[metric] ? b - a : a - b));
  // Multiplied in the stacker's order, so rounding falls the same way.
  const k = Math.ceil(sorted.length * (pct / 100));
  return sorted[Math.min(Math.max(k, 1), sorted.length) - 1];
}

function fails(value: number, cut: number | null, metric: Metric): boolean {
  if (cut === null) return false;
  return HIGH_IS_GOOD[metric] ? value < cut : value > cut;
}

export interface FilterResult {
  /** Per metric, whether each frame (by index) is left out by that filter. */
  out: Record<Metric, boolean[]>;
  /** The cut of each metric; null when it is off, or differs between sets. */
  cut: Record<Metric, number | null>;
  /** Frames that pass every filter. */
  kept: number;
}

/** Applies the filters, set by set. */
export function applyFilters(frames: readonly MeasuredFrame[], keep: Keep): FilterResult {
  const sets: Record<string, MeasuredFrame[]> = {};
  for (const f of frames) (sets[f.set] ??= []).push(f);
  const names = Object.keys(sets);
  const out = {} as FilterResult["out"];
  const cut = {} as FilterResult["cut"];
  for (const m of METRICS) {
    const cuts: Record<string, number | null> = {};
    for (const s of names) {
      cuts[s] = cutValue(
        sets[s].map((f) => f.values[m]),
        keep[m],
        m,
      );
    }
    out[m] = frames.map((f) => fails(f.values[m], cuts[f.set], m));
    cut[m] = names.length === 1 ? cuts[names[0]] : null;
  }
  const kept = frames.filter((_, i) => METRICS.every((m) => !out[m][i])).length;
  return { out, cut, kept };
}

export interface Bin {
  from: number;
  to: number;
  kept: number;
  out: number;
}

export interface Histogram {
  lo: number;
  hi: number;
  bins: Bin[];
  /** The tallest bin's count. */
  max: number;
  /** Frames beyond the axis, counted in the first / last bin. */
  below: number;
  above: number;
}

/** Robust spreads (MAD) shown on each side of the median. */
const AXIS_SIGMAS = 6;

function median(sorted: readonly number[]): number {
  const n = sorted.length;
  return n % 2 ? sorted[(n - 1) / 2] : (sorted[n / 2 - 1] + sorted[n / 2]) / 2;
}

/**
 * Histogram of `values`, each bin split into kept and left-out frames. The
 * axis follows the bulk of the frames (and always includes `cut`), so one
 * frame lost to a cloud doesn't squash all the others into one bar; frames
 * beyond it are counted in the end bins.
 */
export function histogram(
  values: readonly number[],
  out: readonly boolean[],
  cut: number | null,
  binCount: number,
): Histogram | null {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const min = sorted[0];
  const max = sorted[sorted.length - 1];
  const mid = median(sorted);
  const mad = median(values.map((v) => Math.abs(v - mid)).sort((a, b) => a - b));
  let lo = min;
  let hi = max;
  if (mad > 0) {
    const reach = AXIS_SIGMAS * 1.4826 * mad;
    lo = Math.max(min, Math.min(mid - reach, cut ?? Infinity));
    hi = Math.min(max, Math.max(mid + reach, cut ?? -Infinity));
  }
  if (!(hi > lo)) {
    // Every frame alike: one bar in the middle of a small axis.
    const pad = Math.abs(mid) * 0.05 || 0.5;
    lo = mid - pad;
    hi = mid + pad;
  }
  const step = (hi - lo) / binCount;
  const bins: Bin[] = Array.from({ length: binCount }, (_, i) => ({
    from: lo + i * step,
    to: lo + (i + 1) * step,
    kept: 0,
    out: 0,
  }));
  let below = 0;
  let above = 0;
  values.forEach((v, i) => {
    if (v < lo) below++;
    if (v > hi) above++;
    const b = bins[Math.min(binCount - 1, Math.max(0, Math.floor((v - lo) / step)))];
    if (out[i]) b.out++;
    else b.kept++;
  });
  return { lo, hi, bins, max: Math.max(...bins.map((b) => b.kept + b.out)), below, above };
}

/** A metric's value for people. The background is in 16-bit counts, as in the subs. */
export function formatMetric(m: Metric, v: number): string {
  switch (m) {
    case "roundness":
      return v.toFixed(2);
    case "wfwhm":
      return `${v.toFixed(2)} px`;
    case "background":
      return Math.round(v * 65535).toLocaleString();
    case "stars":
      return Math.round(v).toLocaleString();
  }
}
