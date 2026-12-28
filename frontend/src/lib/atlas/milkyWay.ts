// ── Milky Way: sampling the band ────────────────────────────────────────────
// The band is a soft greyscale map (the Universe view's milkyway.png,
// equirectangular in galactic coordinates). It is resampled once onto the six
// faces of a cube in equatorial axes, so that a view is painted by looking up
// straight rays: no trigonometry per pixel, no seam at RA 0h or the poles, and
// nothing to clip, however wide or narrow the field.

import { EQ_TO_GAL } from "../universe/coords";
import { DEG, type Viewport } from "./projection";
import { viewAxes } from "./skyVectors";

/** Texels along a face's edge (0.35° at the centre; the map is blurred to 0.7°). */
const FACE = 256;
/** A row is one texel wider on each side, so lookups at an edge need no neighbour. */
const ROW = FACE + 2;

/** Brightness 0–255: faces +x, −x, +y, −y, +z, −z, ROW × ROW each. */
export type SkyCube = Uint8Array;

/** An equirectangular map: l = 0 at the left edge, north galactic pole on top. */
export interface GalacticMap {
  data: ArrayLike<number>;
  w: number;
  h: number;
}

function sampleMap(map: GalacticMap, x: number, y: number, z: number): number {
  const g = EQ_TO_GAL;
  const r = Math.hypot(x, y, z);
  const l = Math.atan2(
    g[1][0] * x + g[1][1] * y + g[1][2] * z,
    g[0][0] * x + g[0][1] * y + g[0][2] * z,
  );
  const sinB = (g[2][0] * x + g[2][1] * y + g[2][2] * z) / r;
  const b = Math.asin(Math.max(-1, Math.min(1, sinB)));
  const { data, w, h } = map;
  const u = (l / (2 * Math.PI)) * w - 0.5;
  const v = Math.max(0, Math.min(h - 1, (0.5 - b / Math.PI) * h - 0.5));
  const u0 = Math.floor(u);
  const v0 = Math.min(h - 2, Math.floor(v));
  const fu = u - u0;
  const fv = v - v0;
  const a = ((u0 % w) + w) % w;
  const c = (a + 1) % w;
  const row = v0 * w;
  const top = data[row + a] * (1 - fu) + data[row + c] * fu;
  const bottom = data[row + w + a] * (1 - fu) + data[row + w + c] * fu;
  return top * (1 - fv) + bottom * fv;
}

export function buildSkyCube(map: GalacticMap): SkyCube {
  const cube = new Uint8Array(6 * ROW * ROW);
  let i = 0;
  for (let face = 0; face < 6; face++) {
    const m = face & 1 ? -1 : 1;
    const axis = face >> 1;
    for (let row = 0; row < ROW; row++) {
      const t = ((row - 0.5) / FACE) * 2 - 1;
      for (let col = 0; col < ROW; col++) {
        const s = ((col - 0.5) / FACE) * 2 - 1;
        cube[i++] = Math.round(
          axis === 0
            ? sampleMap(map, m, s, t)
            : axis === 1
              ? sampleMap(map, s, m, t)
              : sampleMap(map, s, t, m),
        );
      }
    }
  }
  return cube;
}

/** Brightness 0–255 along a direction (any length but zero). */
export function sampleCube(cube: SkyCube, x: number, y: number, z: number): number {
  const ax = x < 0 ? -x : x;
  const ay = y < 0 ? -y : y;
  const az = z < 0 ? -z : z;
  let face: number;
  let s: number;
  let t: number;
  if (ax >= ay && ax >= az) {
    face = x < 0 ? 1 : 0;
    s = y / ax;
    t = z / ax;
  } else if (ay >= az) {
    face = y < 0 ? 3 : 2;
    s = x / ay;
    t = z / ay;
  } else {
    face = z < 0 ? 5 : 4;
    s = x / az;
    t = y / az;
  }
  const u = (s + 1) * (FACE / 2) + 0.5;
  const v = (t + 1) * (FACE / 2) + 0.5;
  const u0 = u | 0;
  const v0 = v | 0;
  const fu = u - u0;
  const fv = v - v0;
  const i = (face * ROW + v0) * ROW + u0;
  const top = cube[i] + (cube[i + 1] - cube[i]) * fu;
  const bottom = cube[i + ROW] + (cube[i + ROW + 1] - cube[i + ROW]) * fu;
  return top + (bottom - top) * fv;
}

/** Canvas px per sample: the band is soft, so coarse, finer when zoomed out. */
export function sampleStep(ppd: number): number {
  return Math.max(3, Math.min(6, Math.floor(ppd * 0.7)));
}

/** How visible the band is: it fades out once a field is too narrow to show its shape. */
export function bandOpacity(ppd: number): number {
  const FULL = 40;
  const GONE = 120;
  return Math.max(0, Math.min(1, (GONE - ppd) / (GONE - FULL)));
}

/**
 * Writes the band as the alpha of a `cols` × `rows` RGBA image, one pixel per
 * `step` canvas px, and returns the largest value (0 = none of it in view).
 */
export function paintBand(
  rgba: Uint8ClampedArray,
  cols: number,
  rows: number,
  step: number,
  vp: Viewport,
  cube: SkyCube,
): number {
  const { f, e, n } = viewAxes(vp);
  const k = DEG / vp.ppd;
  const xi0 = (vp.w / 2 - step / 2) * k; // East is to the left
  const dx = -step * k * e[0];
  const dy = -step * k * e[1];
  let max = 0;
  let i = 3;
  for (let row = 0; row < rows; row++) {
    const eta = (vp.h / 2 - (row + 0.5) * step) * k;
    let x = f[0] + eta * n[0] + xi0 * e[0];
    let y = f[1] + eta * n[1] + xi0 * e[1];
    const z = f[2] + eta * n[2];
    for (let col = 0; col < cols; col++) {
      const a = sampleCube(cube, x, y, z);
      if (a > max) max = a;
      rgba[i] = a;
      i += 4;
      x += dx;
      y += dy;
    }
  }
  return max;
}
