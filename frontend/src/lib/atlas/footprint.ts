// ── Frame footprints ────────────────────────────────────────────────────────
// Maps image pixels to the sky using the frame's centre, pixel scale and
// rotation, so the outline and the preview image share ONE transform.
//
// Rotation convention: `rotation` is CROTA2 (the angle from North to the image
// +Y axis, measured N→W; see internal/fits extractWCS). With the standard
// CDELT1 < 0 parity, the CD matrix gives, for an image offset (u right, v down,
// in pixels, preview rows already flipped to top-down):
//   xi  = s·(−cosR·u + sinR·v)     (East positive)
//   eta = s·(−sinR·u − cosR·v)     (North positive)
// On our East-left / North-up canvas that is exactly ctx.rotate(+R).

import type * as app from "$models/app";
import type { Rect } from "../tiles/pyramid";
import { DEG, fromTangent, project, toTangent, unproject, type Viewport } from "./projection";

export interface FrameSize {
  width: number;
  height: number;
}

/** Fallback angular extent (degrees) for frames whose pixel size isn't known yet. */
export const UNKNOWN_EXTENT_DEG = 1.2;
/** Assumed long-side pixel count when estimating on-screen size before the real size is fetched. */
const ESTIMATE_PIXELS = 1600;

/** Sky position of image pixel offset (u, v) from the frame centre (pixels, v down). */
export function pixelToSky(
  entry: app.AtlasIndexEntry,
  rotationDeg: number,
  u: number,
  v: number,
): [number, number] {
  const s = entry.pixelScale / 3600;
  const r = rotationDeg * DEG;
  const xi = s * (-Math.cos(r) * u + Math.sin(r) * v);
  const eta = s * (-Math.sin(r) * u - Math.cos(r) * v);
  return fromTangent(entry.ra, entry.dec, xi, eta);
}

/** Image pixel offset (u, v) from the frame centre of a sky position; the inverse of pixelToSky. */
export function skyToPixel(
  entry: app.AtlasIndexEntry,
  rotationDeg: number,
  ra: number,
  dec: number,
): [number, number] | null {
  const t = toTangent(entry.ra, entry.dec, ra, dec);
  if (!t) return null;
  const s = entry.pixelScale / 3600;
  const r = rotationDeg * DEG;
  return [
    (-Math.cos(r) * t[0] - Math.sin(r) * t[1]) / s,
    (Math.sin(r) * t[0] - Math.cos(r) * t[1]) / s,
  ];
}

/**
 * Canvas position of any point of the image, given in fractions of its size
 * from the top left; null when it falls behind the projection plane.
 */
export type ImageMap = (fx: number, fy: number) => [number, number] | null;

export function imageMap(
  vp: Viewport,
  entry: app.AtlasIndexEntry,
  sz: FrameSize,
  rotationDeg: number,
): ImageMap {
  return (fx, fy) => {
    const [ra, dec] = pixelToSky(entry, rotationDeg, (fx - 0.5) * sz.width, (fy - 0.5) * sz.height);
    return project(vp, ra, dec);
  };
}

/** The part of the image in view, in fractions of its size (the whole when it can't be told). */
export function imageInView(
  vp: Viewport,
  entry: app.AtlasIndexEntry,
  sz: FrameSize,
  rotationDeg: number,
): Rect {
  const xs: number[] = [];
  const ys: number[] = [];
  // Straight lines stay straight between the two planes, so the view's
  // corners are the extremes.
  for (const [x, y] of [
    [0, 0],
    [vp.w, 0],
    [vp.w, vp.h],
    [0, vp.h],
  ]) {
    const p = skyToPixel(entry, rotationDeg, ...unproject(vp, x, y));
    if (!p) return { x: 0, y: 0, w: 1, h: 1 };
    xs.push(p[0] / sz.width + 0.5);
    ys.push(p[1] / sz.height + 0.5);
  }
  const x0 = Math.max(0, Math.min(...xs));
  const y0 = Math.max(0, Math.min(...ys));
  return {
    x: x0,
    y: y0,
    w: Math.max(0, Math.min(1, Math.max(...xs)) - x0),
    h: Math.max(0, Math.min(1, Math.max(...ys)) - y0),
  };
}

/** Most pieces per side a picture is drawn in. */
const MAX_PIECES = 64;

/**
 * How many pieces per side a picture must be drawn in for each to be placed
 * to within half a pixel. A flat drawing only fits the sky near the middle of
 * the view: a 15°×20° mosaic is off by 1° at its far corner. `pts` are the
 * footprint corners (TL, TR, BR, BL).
 */
export function piecesNeeded(pts: [number, number][]): number {
  const [tl, tr, br, bl] = pts;
  const off = Math.hypot(tr[0] + bl[0] - tl[0] - br[0], tr[1] + bl[1] - tl[1] - br[1]);
  return Math.min(MAX_PIECES, Math.max(1, Math.ceil(Math.sqrt(off / 0.5))));
}

/**
 * Canvas positions of the image corners in order TL, TR, BR, BL (image space).
 * Returns null if any corner falls behind the projection plane.
 */
export function footprintCorners(
  vp: Viewport,
  entry: app.AtlasIndexEntry,
  sz: FrameSize,
  rotationDeg: number,
): [number, number][] | null {
  const hw = sz.width / 2;
  const hh = sz.height / 2;
  const out: [number, number][] = [];
  for (const [u, v] of [
    [-hw, -hh],
    [hw, -hh],
    [hw, hh],
    [-hw, hh],
  ]) {
    const [ra, dec] = pixelToSky(entry, rotationDeg, u, v);
    const p = project(vp, ra, dec);
    if (!p) return null;
    out.push(p);
  }
  return out;
}

/** Angular size (degrees) of the frame's long side, using the real size when known. */
export function frameExtentDeg(entry: app.AtlasIndexEntry, sz: FrameSize | undefined): number {
  if (sz) return (Math.hypot(sz.width, sz.height) * entry.pixelScale) / 3600;
  if (entry.pixelScale > 0) return (ESTIMATE_PIXELS * entry.pixelScale) / 3600;
  return UNKNOWN_EXTENT_DEG;
}

/** [minX, minY, maxX, maxY] of a projected footprint. */
export function polygonBounds(pts: [number, number][]): [number, number, number, number] {
  let minX = Infinity;
  let maxX = -Infinity;
  let minY = Infinity;
  let maxY = -Infinity;
  for (const [x, y] of pts) {
    if (x < minX) minX = x;
    if (x > maxX) maxX = x;
    if (y < minY) minY = y;
    if (y > maxY) maxY = y;
  }
  return [minX, minY, maxX, maxY];
}

/** Longest side, in canvas pixels, of a projected footprint. */
export function polygonSpan(pts: [number, number][]): number {
  const [minX, minY, maxX, maxY] = polygonBounds(pts);
  return Math.max(maxX - minX, maxY - minY);
}

export function polygonArea(pts: [number, number][]): number {
  let a = 0;
  for (let i = 0, j = pts.length - 1; i < pts.length; j = i++) {
    a += (pts[j][0] + pts[i][0]) * (pts[j][1] - pts[i][1]);
  }
  return Math.abs(a / 2);
}

export function pointInPolygon(px: number, py: number, pts: [number, number][]): boolean {
  let inside = false;
  for (let i = 0, j = pts.length - 1; i < pts.length; j = i++) {
    const [xi, yi] = pts[i];
    const [xj, yj] = pts[j];
    if (yi > py !== yj > py && px < ((xj - xi) * (py - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
}

export function polygonOnScreen(pts: [number, number][], vp: Viewport, margin = 80): boolean {
  const [minX, minY, maxX, maxY] = polygonBounds(pts);
  return maxX >= -margin && minX <= vp.w + margin && maxY >= -margin && minY <= vp.h + margin;
}
