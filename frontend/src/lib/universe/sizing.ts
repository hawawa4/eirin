// ── How big each target's marker and photo are on screen ────────────────────
// Pure: the overlay calls these every frame.

import { clamp, smoothstep } from "./zoom";

/** Ring radius (px) from integration time: more hours, a bigger ring. */
export function ringRadius(hours: number): number {
  return clamp(7 + 3.2 * Math.sqrt(Math.max(0, hours)), 8, 22);
}

/** Largest photo diameter (px). */
export const PHOTO_MAX = 150;
/** Photos fade in between these diameters (px). */
export const PHOTO_FADE_FROM = 40;
export const PHOTO_FADE_TO = 70;

/**
 * Photo diameter (px) for a target whose nearest neighbour on screen is
 * `nearestPx` away: a photo only gets the room there is.
 */
export function photoSize(nearestPx: number, max = PHOTO_MAX): number {
  return Math.min(max, 0.6 * nearestPx);
}

/** Photo opacity for a diameter: none when small, full once there's room. */
export function photoAlpha(size: number): number {
  return smoothstep(PHOTO_FADE_FROM, PHOTO_FADE_TO, size);
}

/**
 * Photos hide while the targets travel between the globe and their true
 * distances (t well inside 0…1): they would only smear across the screen.
 */
export function travelAlpha(t: number): number {
  return 1 - smoothstep(0.04, 0.12, t) * (1 - smoothstep(0.88, 0.96, t));
}

/**
 * Distance (px) from each point to its nearest neighbour; Infinity when
 * alone. Points are [x, y] in screen space. Uses a grid so a few hundred
 * targets stay cheap.
 */
export function nearestDistances(
  pts: readonly (readonly [number, number])[],
  cell = 160,
): number[] {
  const out = new Array<number>(pts.length).fill(Infinity);
  const grid = new Map<string, number[]>();
  const key = (cx: number, cy: number) => `${cx},${cy}`;
  pts.forEach(([x, y], i) => {
    const k = key(Math.floor(x / cell), Math.floor(y / cell));
    const list = grid.get(k);
    if (list) list.push(i);
    else grid.set(k, [i]);
  });
  pts.forEach(([x, y], i) => {
    const cx = Math.floor(x / cell);
    const cy = Math.floor(y / cell);
    for (let dx = -1; dx <= 1; dx++) {
      for (let dy = -1; dy <= 1; dy++) {
        for (const j of grid.get(key(cx + dx, cy + dy)) ?? []) {
          if (j === i) continue;
          const d = Math.hypot(pts[j][0] - x, pts[j][1] - y);
          if (d < out[i]) out[i] = d;
        }
      }
    }
    // Nothing within the 3×3 cells: farther than a cell, which is room enough.
    if (out[i] === Infinity && pts.length > 1) out[i] = cell * 1.5;
  });
  return out;
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export function overlaps(a: Rect, b: Rect, pad = 2): boolean {
  return (
    a.x < b.x + b.w + pad && b.x < a.x + a.w + pad && a.y < b.y + b.h + pad && b.y < a.y + a.h + pad
  );
}

/**
 * Where a chip for an off-screen point goes: the screen edge (inset by
 * `margin`) along the ray from the centre toward it. dx/dy point from the
 * centre toward the target (screen pixels, y down).
 */
export function edgePoint(
  w: number,
  h: number,
  dx: number,
  dy: number,
  margin: number,
): { x: number; y: number } {
  const hw = w / 2 - margin;
  const hh = h / 2 - margin;
  const k = Math.min(
    Math.abs(dx) > 1e-9 ? hw / Math.abs(dx) : Infinity,
    Math.abs(dy) > 1e-9 ? hh / Math.abs(dy) : Infinity,
  );
  return { x: w / 2 + dx * k, y: h / 2 + dy * k };
}
