// ── Constellation figures: geometry ─────────────────────────────────────────
// The view is gnomonic, so a great-circle segment is a straight line on screen:
// only its ends are projected. What lies behind the view is cut off by a plane
// just outside the corners, which also keeps the coordinates small at any zoom.

import type { Vec3 } from "../universe/coords";
import { DEG, type Viewport } from "./projection";
import { cornerCos, galacticToEqVector, viewAxes } from "./skyVectors";

/** constellations.json: galactic l, b in degrees; rank 1 = best known … 3. */
export interface ConstellationData {
  lines: number[][];
  names: (string | number)[][];
}

export interface ConstellationName {
  text: string;
  v: Vec3;
  rank: number;
}

export interface Figures {
  /** Six numbers per segment: the unit vectors of its two ends. */
  segments: Float64Array;
  /** Three numbers per star the figures join. */
  stars: Float64Array;
  names: ConstellationName[];
}

export function buildFigures(data: ConstellationData): Figures {
  const segments: number[] = [];
  const stars = new Map<string, Vec3>();
  for (const line of data.lines) {
    let prev: Vec3 | null = null;
    for (let i = 0; i + 1 < line.length; i += 2) {
      const next = galacticToEqVector(line[i], line[i + 1]);
      stars.set(`${line[i]},${line[i + 1]}`, next);
      if (prev) segments.push(...prev, ...next);
      prev = next;
    }
  }
  const names = data.names.map(([text, l, b, rank]) => ({
    text: String(text).toUpperCase(),
    v: galacticToEqVector(Number(l), Number(b)),
    rank: Number(rank),
  }));
  return {
    segments: Float64Array.from(segments),
    stars: Float64Array.from([...stars.values()].flat()),
    names,
  };
}

/**
 * Traces the segments that can cross the view onto a canvas path. Segments are
 * cut where they leave the cone `cos(angle) = near`; the 0.9 leaves room for a
 * chord dipping below its arc (enough for segments up to 50° long).
 */
export function traceFigures(
  path: Pick<CanvasPath, "moveTo" | "lineTo">,
  vp: Viewport,
  segments: Float64Array,
): void {
  const { f, e, n } = viewAxes(vp);
  const [fx, fy, fz] = f;
  const [ex, ey] = e;
  const [nx, ny, nz] = n;
  const near = 0.9 * cornerCos(vp);
  const k = vp.ppd / DEG;
  const cx = vp.w / 2;
  const cy = vp.h / 2;
  for (let i = 0; i < segments.length; i += 6) {
    const ax = segments[i];
    const ay = segments[i + 1];
    const az = segments[i + 2];
    const bx = segments[i + 3];
    const by = segments[i + 4];
    const bz = segments[i + 5];
    let d0 = ax * fx + ay * fy + az * fz;
    let d1 = bx * fx + by * fy + bz * fz;
    if (d0 < near && d1 < near) continue;
    let e0 = ax * ex + ay * ey;
    let e1 = bx * ex + by * ey;
    let n0 = ax * nx + ay * ny + az * nz;
    let n1 = bx * nx + by * ny + bz * nz;
    if (d0 < near) {
      const t = (near - d0) / (d1 - d0);
      e0 += t * (e1 - e0);
      n0 += t * (n1 - n0);
      d0 = near;
    } else if (d1 < near) {
      const t = (near - d1) / (d0 - d1);
      e1 += t * (e0 - e1);
      n1 += t * (n0 - n1);
      d1 = near;
    }
    // East is to the left, North up.
    const x0 = cx - (k * e0) / d0;
    const y0 = cy - (k * n0) / d0;
    const x1 = cx - (k * e1) / d1;
    const y1 = cy - (k * n1) / d1;
    if ((x0 < 0 && x1 < 0) || (x0 > vp.w && x1 > vp.w)) continue;
    if ((y0 < 0 && y1 < 0) || (y0 > vp.h && y1 > vp.h)) continue;
    path.moveTo(x0, y0);
    path.lineTo(x1, y1);
  }
}

/** Zoomed out there is only room for the best-known names. */
export function nameRankFor(ppd: number): number {
  return ppd < 7 ? 1 : ppd < 13 ? 2 : 3;
}

/**
 * Projects single points: returns whether the vector is on screen, its place
 * then being in `at` (reused between calls).
 */
function pointProjector(vp: Viewport) {
  const { f, e, n } = viewAxes(vp);
  const near = 0.9 * cornerCos(vp);
  const k = vp.ppd / DEG;
  const at = { x: 0, y: 0 };
  const project = (x: number, y: number, z: number): boolean => {
    const d = x * f[0] + y * f[1] + z * f[2];
    if (d < near) return false;
    at.x = vp.w / 2 - (k * (x * e[0] + y * e[1])) / d;
    at.y = vp.h / 2 - (k * (x * n[0] + y * n[1] + z * n[2])) / d;
    return at.x >= 0 && at.x <= vp.w && at.y >= 0 && at.y <= vp.h;
  };
  return { at, project };
}

/** Adds a dot of radius `r` to a canvas path for each of the figures' stars in view. */
export function traceStars(
  path: Pick<CanvasPath, "moveTo" | "arc">,
  vp: Viewport,
  stars: Float64Array,
  r: number,
): void {
  const { at, project } = pointProjector(vp);
  for (let i = 0; i < stars.length; i += 3) {
    if (!project(stars[i], stars[i + 1], stars[i + 2])) continue;
    path.moveTo(at.x + r, at.y);
    path.arc(at.x, at.y, r, 0, Math.PI * 2);
  }
}

/** Calls `visit` with each name shown at this zoom and its place on screen. */
export function eachName(
  vp: Viewport,
  names: readonly ConstellationName[],
  visit: (text: string, x: number, y: number) => void,
): void {
  const { at, project } = pointProjector(vp);
  const maxRank = nameRankFor(vp.ppd);
  for (const { text, v, rank } of names) {
    if (rank <= maxRank && project(v[0], v[1], v[2])) visit(text, at.x, at.y);
  }
}
