// ── One zoom number drives the whole view ───────────────────────────────────
// Scroll, pinch, the stop buttons and the distance ladder all change `z`.
// It sets how far the camera is from the point it orbits (D), the field of
// view, and how far the targets have unfolded from the sky globe to their
// true distances (t: 0 = all on the globe, 1 = true scale). Pure: no three.js.
//
//   z −1 … 0   at the Sun looking out (D = 0); the field narrows as z drops
//   z  0 … 1   pulls back out of the globe, to D = D_GLOBE
//   z  1 … 2   the targets unfold (t 0 → 1) while the camera drifts back
//   z  2 …     true scale: D grows ×10 per unit of z
//
// Once the camera has left the Sun (flying about, or orbiting a target) there
// is no globe to fold back into: the scale simply goes on below z = 2, down to
// a few dozen light years (freeState).

import { GC, LOCAL_GROUP, SUN, lerp3, type Vec3 } from "./coords";

export const Z_MIN = -1;
export const Z_MAX = 7.4;

/** Camera distance at the Globe stop, light years. */
export const D_GLOBE = 2600;
/** Camera distance where true scale begins (z = 2). */
export const D_TRUE = 4000;
/** Field of view (degrees, vertical) inside the sky at z = 0, and from the globe on. */
export const FOV_SKY = 70;
export const FOV_OUT = 50;

export interface ZoomState {
  /** Camera distance from its focus point, light years. */
  D: number;
  /** Vertical field of view, degrees. */
  fov: number;
  /** Unfold fraction: 0 = sky globe, 1 = true scale. */
  t: number;
}

export function clamp(x: number, lo: number, hi: number): number {
  return x < lo ? lo : x > hi ? hi : x;
}

export function smoothstep(e0: number, e1: number, x: number): number {
  const u = clamp((x - e0) / (e1 - e0), 0, 1);
  return u * u * (3 - 2 * u);
}

export function zoomState(z: number): ZoomState {
  z = clamp(z, Z_MIN, Z_MAX);
  if (z <= 0) {
    return { D: 0, fov: FOV_SKY * Math.pow(10, 0.55 * z), t: 0 };
  }
  if (z <= 1) {
    return { D: D_GLOBE * Math.pow(z, 1.5), fov: FOV_SKY + (FOV_OUT - FOV_SKY) * z, t: 0 };
  }
  if (z <= 2) {
    return {
      D: D_GLOBE * Math.pow(D_TRUE / D_GLOBE, z - 1),
      fov: FOV_OUT,
      t: smoothstep(1, 2, z),
    };
  }
  return { D: D_TRUE * Math.pow(10, z - 2), fov: FOV_OUT, t: 1 };
}

/** The view at z once the camera has left the Sun: true scale however close. */
export function freeState(z: number): ZoomState {
  return { D: D_TRUE * Math.pow(10, Math.min(z, Z_MAX) - 2), fov: FOV_OUT, t: 1 };
}

/** Closest camera distance at true scale, light years. */
const D_MIN = 60;

/**
 * The lowest z at a point `fromSun` light years away. Farther out it stays a
 * little higher: graphics cards place points with 24-bit numbers, so a close
 * view far from the Sun would tremble (and nothing out there is that small).
 */
export function zMinFree(fromSun: number): number {
  return 2 + Math.log10(Math.max(D_MIN, fromSun * 2e-4) / D_TRUE);
}

/** Half the view's height at the focus point, light years ("how big is what I see"). */
export function viewHalfHeight(s: ZoomState): number {
  return s.D * Math.tan((s.fov * Math.PI) / 360);
}

/**
 * The z (true scale) whose view is `halfHeight` light years tall on each side
 * of the focus, at least `lo` (below 2 only once the camera has left the Sun).
 */
export function zForHalfHeight(halfHeight: number, lo = 2): number {
  const D = halfHeight / Math.tan((FOV_OUT * Math.PI) / 360);
  return clamp(2 + Math.log10(D / D_TRUE), lo, Z_MAX);
}

/** Smallest half-height of a true-scale view. */
export const MIN_TRUE_HALF = viewHalfHeight(zoomState(2));

export type StopName = "sky" | "globe" | "universe";

/** The three named stops: inside the sky, outside the globe, the Milky Way to scale. */
export const STOPS: Record<StopName, number> = {
  sky: -0.25,
  globe: 1,
  universe: zForHalfHeight(60_000),
};

/** The stop the view is at (for highlighting its button); null between stops. */
export function nearestStop(z: number, within = 0.5): StopName | null {
  if (z <= STOPS.sky) return "sky";
  let best: StopName = "sky";
  for (const k of Object.keys(STOPS) as StopName[]) {
    if (Math.abs(STOPS[k] - z) < Math.abs(STOPS[best] - z)) best = k;
  }
  return Math.abs(STOPS[best] - z) <= within ? best : null;
}

/**
 * Where a target with distance `dist` sits when the view has unfolded by t:
 * geometric interpolation from the globe's radius to its distance, linear in
 * log-distance so near and far targets travel together.
 */
export function unfoldRadius(rGlobe: number, dist: number, t: number): number {
  if (!(dist > 0)) return rGlobe;
  return Math.pow(rGlobe, 1 - t) * Math.pow(dist, t);
}

/** smoothstep of log10(x) between log10(a) and log10(b). */
export function logStep(a: number, b: number, x: number): number {
  return smoothstep(Math.log10(a), Math.log10(b), Math.log10(Math.max(x, 1e-9)));
}

/**
 * Opacity of something shown between view sizes: fades in from `in0` to
 * `in1` and out from `out0` to `out1` (all half-heights, light years).
 */
export function band(x: number, in0: number, in1: number, out0: number, out1: number): number {
  return logStep(in0, in1, x) * (1 - logStep(out0, out1, x));
}

/** Half-height up to which autoFocus stays exactly on the Sun. */
export const HOME_HALF = 12_500;

/**
 * The point the camera orbits until the user moves it, from the view's
 * half-height: the Sun up close, the Galactic Center once the Milky Way fills
 * the view, then the Local Group.
 */
export function autoFocus(half: number): Vec3 {
  const width = 2 * half;
  const toGC = logStep(2 * HOME_HALF, 120_000, width);
  const toLG = logStep(1e6, 4e6, width);
  return lerp3(lerp3(SUN, GC, toGC), LOCAL_GROUP, toLG);
}

/** Exponential easing factor for a frame of dt seconds (k = 1 − e^(−rate·dt)). */
export function easeFactor(dt: number, rate = 7.5): number {
  return 1 - Math.exp(-rate * Math.max(0, dt));
}
